package f2_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/f2"
)

func TestRunStudyProofSuiteAndGates(t *testing.T) {
	res, err := f2.RunStudy(20260702)
	if err != nil {
		t.Fatalf("RunStudy failed: %v", err)
	}
	if res.F2Summary.PrematureListeningCount != 0 {
		t.Fatalf("F2 premature listening must be 0, got %d", res.F2Summary.PrematureListeningCount)
	}
	if res.ControlSummary.PrematureListeningCount == 0 {
		t.Fatal("expected Ada 06 control to show premature listening under delayed unmute/first-frame")
	}
	if res.F2Summary.StuckCaptureCount != 0 {
		t.Fatalf("F2 stuck capture must be 0, got %d", res.F2Summary.StuckCaptureCount)
	}
	if res.F2Summary.FirstWordCaptureLoss != 0 {
		t.Fatalf("F2 recoverable first-word capture loss must be 0, got %d", res.F2Summary.FirstWordCaptureLoss)
	}
	if res.NegativeControl.Recoverable {
		t.Fatal("negative control (before first available frame) must NOT be marked recoverable")
	}
	if res.Adversarial.CueInducedSubmissions != 0 || res.Adversarial.CueASRLeaks != 0 || res.Adversarial.CuePreviewCancels != 0 {
		t.Fatalf("cue echo failure: %+v", res.Adversarial)
	}
	if res.Gate.TapToVisualFeedbackP95MS > 100.0 {
		t.Fatalf("tap-to-visual-feedback p95=%.2fms exceeds 100ms gate", res.Gate.TapToVisualFeedbackP95MS)
	}
	if res.Gate.ConfirmedInputToReadyCueP95MS > 100.0 {
		t.Fatalf("confirmed-input-to-ready-cue p95=%.2fms exceeds 100ms gate", res.Gate.ConfirmedInputToReadyCueP95MS)
	}
	if res.Gate.WarmTapToReadyP95MS >= 300.0 {
		t.Fatalf("warm tap-to-ready p95=%.2fms exceeds 300ms target", res.Gate.WarmTapToReadyP95MS)
	}
	if len(res.CategoryMetrics) != 5 {
		t.Fatalf("expected 5 startup categories reported, got %d", len(res.CategoryMetrics))
	}
	if len(res.HardwareChecks) == 0 {
		t.Fatal("expected pending browser/hardware checks to be reported explicitly")
	}
	for _, hc := range res.HardwareChecks {
		if hc.Status != "pending" {
			t.Fatalf("offline run must mark hardware check %q as pending, got %q", hc.Name, hc.Status)
		}
	}
	if len(res.RollbackInstructions) == 0 {
		t.Fatal("expected rollback instructions")
	}
	// Ensure no private home paths leak into study output.
	rawJSON, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal StudyResult: %v", err)
	}
	if strings.Contains(string(rawJSON), "/home/") || strings.Contains(string(rawJSON), "/Users/") {
		t.Fatalf("study output must not contain machine-specific paths")
	}

	t.Logf("F2 Study Summary (seed=%d): decision=%s control_runs=%d f2_runs=%d control_premature=%d f2_premature=%d control_word_loss=%d f2_word_loss=%d stuck=%d leaked=%d",
		res.Seed, res.Decision, res.ControlSummary.TotalRuns, res.F2Summary.TotalRuns,
		res.ControlSummary.PrematureListeningCount, res.F2Summary.PrematureListeningCount,
		res.ControlSummary.FirstWordCaptureLoss, res.F2Summary.FirstWordCaptureLoss,
		res.F2Summary.StuckCaptureCount, res.F2Summary.LeakedTrackCount)
	t.Logf("Gate Metrics: tap_to_feedback_p50=%.2fms p95=%.2fms | confirmed_to_ready_p50=%.2fms p95=%.2fms | warm_tap_to_ready_p50=%.2fms p95=%.2fms | delay_cells=%d onset_cases=%d",
		res.Gate.TapToVisualFeedbackP50MS, res.Gate.TapToVisualFeedbackP95MS,
		res.Gate.ConfirmedInputToReadyCueP50MS, res.Gate.ConfirmedInputToReadyCueP95MS,
		res.Gate.WarmTapToReadyP50MS, res.Gate.WarmTapToReadyP95MS,
		len(res.DelayMatrix), len(res.OnsetMatrix))
	for _, cat := range f2.AllStartupCategories() {
		cs := res.CategoryMetrics[cat]
		t.Logf("Category %-18s: n=%d ready=%d tap_to_ready_p50=%.2fms p95=%.2fms", cat, cs.Count, cs.ReadyCount, cs.TapToReadyP50MS, cs.TapToReadyP95MS)
	}
}
