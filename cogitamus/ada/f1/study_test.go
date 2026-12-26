package f1

import (
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/f1/internal/f1policy"
)

func TestRunStudy(t *testing.T) {
	res, err := RunStudy(7107)
	if err != nil {
		t.Fatalf("RunStudy error: %v", err)
	}
	if res.PolicySHA256 != f1policy.FariSourceDigest {
		t.Fatalf("PolicySHA256 mismatch: got %q want %q", res.PolicySHA256, f1policy.FariSourceDigest)
	}
	if res.FailedScenarios != 0 {
		for _, sc := range res.Scenarios {
			if !sc.Passed {
				t.Errorf("failed scenario %s: %s", sc.Name, sc.Detail)
			}
		}
		t.Fatalf("expected 0 failed scenarios, got %d", res.FailedScenarios)
	}
	if len(res.Conversations) < 10 {
		t.Fatalf("expected >=10 conversations, got %d", len(res.Conversations))
	}
	for _, conv := range res.Conversations {
		if conv.Turns < 8 {
			t.Fatalf("conversation %s has %d turns, want >=8", conv.ID, conv.Turns)
		}
	}
	if res.DoubleAskCount != 0 || res.LeakCount != 0 || res.WrongSuppressionCount != 0 {
		t.Fatalf("F1 safety violation: doubleAsk=%d leak=%d wrongSuppression=%d",
			res.DoubleAskCount, res.LeakCount, res.WrongSuppressionCount)
	}
	if res.ControlMetrics.DoubleAskCount == 0 {
		t.Fatalf("expected control arm (guard disabled) to exhibit >0 double asks to validate comparison")
	}
	if res.OfflineDecision != "advance" {
		t.Fatalf("expected OfflineDecision=advance, got %q", res.OfflineDecision)
	}
	if res.LiveModelDecision != "inconclusive" {
		t.Fatalf("expected LiveModelDecision=inconclusive, got %q", res.LiveModelDecision)
	}
	if res.RollbackCommand == "" || len(res.RemainingUnknowns) == 0 {
		t.Fatalf("missing rollback command or remaining unknowns")
	}
}
