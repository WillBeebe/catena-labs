package b3

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/listen"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/plan"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/plan/b3/internal/b3policy"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func TestFariPolicySHA256Pin(t *testing.T) {
	const (
		wantCompilerDep     = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2"
		wantSourceDigest    = "1b9222f7e3d89672705816a8610867020d3fbf1b52aa34b7f7aff169652c15b7"
		wantInterfaceDigest = "36c36278ee6a152bb427b2af686fc4782e1a93c445de5491d25171cb9e2ea96e"
		wantPlanDigest      = "445c9af83bc5fccd1cafdd4fe64e87d8b8cd28a648a509325b9ec604245f85c6"
	)

	goModRaw, err := os.ReadFile("../../../../go.mod")
	if err != nil {
		t.Fatalf("read pinned ../../../../go.mod: %v", err)
	}
	if !strings.Contains(string(goModRaw), wantCompilerDep) {
		t.Fatalf("../../../../go.mod missing pinned compiler requirement %q", wantCompilerDep)
	}

	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "fari 5") {
		t.Fatalf("policy.fari must start with 'fari 5'")
	}
	if b3policy.FariABI != "fari.application/1" ||
		b3policy.FariEdition != "fari 5" ||
		b3policy.FariModule != "b3_policy" ||
		b3policy.FariTarget != "go_lib" ||
		b3policy.FariSchemaVersion != "1" ||
		b3policy.FariCompilerProfile != "ada_plan_b3_policy" {
		t.Fatalf("unexpected Fari 5 metadata: abi=%q edition=%q mod=%q target=%q schema=%q profile=%q",
			b3policy.FariABI, b3policy.FariEdition, b3policy.FariModule, b3policy.FariTarget, b3policy.FariSchemaVersion, b3policy.FariCompilerProfile)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	want := PolicySourceSHA256()
	if got != want || want != wantSourceDigest {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s pinned=%s (run go generate)", got, want, wantSourceDigest)
	}
	if b3policy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("FariInterfaceDigest = %s, want pinned %s", b3policy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if b3policy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("FariPlanDigest = %s, want pinned %s", b3policy.FariPlanDigest, wantPlanDigest)
	}

	env := append(os.Environ(), "GOWORK=off")
	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}
	cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "b3policy", "-o", "-", "policy.fari")
	cmd.Env = env
	regen, err := cmd.Output()
	if err != nil {
		t.Fatalf("pinned faric app deterministic regeneration failed: %v", err)
	}
	committed, err := os.ReadFile("internal/b3policy/policy_gen.go")
	if err != nil {
		t.Fatalf("read internal/b3policy/policy_gen.go: %v", err)
	}
	if !bytes.Equal(regen, committed) {
		t.Fatalf("internal/b3policy/policy_gen.go out of sync with policy.fari under pinned compiler (re-run go generate)")
	}
}

func TestPreMigrationFari4ReferenceCorpusParity(t *testing.T) {
	const (
		wantCorpusSHA256 = "6078759d4aff90fc19c0dd01960be7ad6bd45ff87b8623159e7b31d224e54825"
		wantFari4SHA256  = "443335b463492729a8cf7fa2d20ff1a0256d8719226cfde4d04f0957f1a8d04a"
	)
	raw, err := os.ReadFile("testdata/fari4_reference_vectors.json")
	if err != nil {
		t.Fatalf("missing frozen Fari 4 reference corpus testdata/fari4_reference_vectors.json: %v", err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != wantCorpusSHA256 {
		t.Fatalf("fari4_reference_vectors.json SHA-256 = %s, want %s", got, wantCorpusSHA256)
	}
	var corpus struct {
		SchemaVersion  string `json:"schema_version"`
		Fari4SourceSHA string `json:"fari4_source_sha256"`
		ChooseStrategy []struct {
			Enabled          bool   `json:"enabled"`
			ContProbPPM      uint64 `json:"cont_prob_ppm"`
			ConfidencePPM    uint64 `json:"confidence_ppm"`
			Abstain          bool   `json:"abstain"`
			SlotBusy         bool   `json:"slot_busy"`
			LateNegationRisk bool   `json:"late_negation_risk"`
			Want             string `json:"want"`
			Fari4Err         bool   `json:"fari4_err"`
		} `json:"choose_strategy"`
		CanCommit []struct {
			FinalEvidenceArrived bool   `json:"final_evidence_arrived"`
			InventedFact         bool   `json:"invented_fact"`
			StaleNegation        bool   `json:"stale_negation"`
			LLMSlotsUsed         uint64 `json:"llm_slots_used"`
			MaxLLMSlots          uint64 `json:"max_llm_slots"`
			Want                 bool   `json:"want"`
			Fari4Err             bool   `json:"fari4_err"`
		} `json:"can_commit_sketch"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatalf("parse fari4_reference_vectors.json: %v", err)
	}
	if corpus.Fari4SourceSHA != wantFari4SHA256 {
		t.Fatalf("fari4_source_sha256 = %s, want %s", corpus.Fari4SourceSHA, wantFari4SHA256)
	}
	if len(corpus.ChooseStrategy) == 0 || len(corpus.CanCommit) == 0 {
		t.Fatalf("incomplete B3 Fari 4 reference corpus")
	}

	stratErrCount := 0
	for i, v := range corpus.ChooseStrategy {
		f5Res, err := b3policy.TryChooseStrategy(v.Enabled, v.ContProbPPM, v.ConfidencePPM, v.Abstain, v.SlotBusy, v.LateNegationRisk)
		if err != nil {
			t.Fatalf("choose_strategy[%d] unexpected Fari 5 trap error: %v", i, err)
		}
		if (!f5Res.Ok) != v.Fari4Err {
			t.Fatalf("choose_strategy[%d] raw Fari 5 error status = %v (err=%v), want Fari4Err=%v", i, !f5Res.Ok, f5Res.Err, v.Fari4Err)
		}
		if v.Fari4Err {
			stratErrCount++
		} else if string(fromFariStrategy(f5Res.Val)) != v.Want {
			t.Fatalf("choose_strategy[%d] raw Fari 5 Ok(%v), want Fari 4 %q", i, f5Res.Val, v.Want)
		}
		wGot := ChooseStrategy(StrategyInput{
			Enabled: v.Enabled, ContProbPPM: int(v.ContProbPPM), ConfidencePPM: int(v.ConfidencePPM),
			Abstain: v.Abstain, SlotBusy: v.SlotBusy, LateNegationRisk: v.LateNegationRisk,
		})
		if string(wGot) != v.Want {
			t.Fatalf("choose_strategy[%d] wrapper = %q, want Fari 4 %q (fari4_err=%v)", i, wGot, v.Want, v.Fari4Err)
		}
	}
	commitErrCount := 0
	for i, v := range corpus.CanCommit {
		f5Res, err := b3policy.TryCanCommitSketch(v.FinalEvidenceArrived, v.InventedFact, v.StaleNegation, v.LLMSlotsUsed, v.MaxLLMSlots)
		if err != nil {
			t.Fatalf("can_commit_sketch[%d] unexpected Fari 5 trap error: %v", i, err)
		}
		if (!f5Res.Ok) != v.Fari4Err {
			t.Fatalf("can_commit_sketch[%d] raw Fari 5 error status = %v (err=%v), want Fari4Err=%v", i, !f5Res.Ok, f5Res.Err, v.Fari4Err)
		}
		if v.Fari4Err {
			commitErrCount++
		} else if f5Res.Val != v.Want {
			t.Fatalf("can_commit_sketch[%d] raw Fari 5 Ok(%v), want Fari 4 %v", i, f5Res.Val, v.Want)
		}
		if wGot := CanCommitSketch(v.FinalEvidenceArrived, v.InventedFact, v.StaleNegation, int(v.LLMSlotsUsed), int(v.MaxLLMSlots)); wGot != v.Want {
			t.Fatalf("can_commit_sketch[%d] wrapper = %v, want Fari 4 %v (fari4_err=%v)", i, wGot, v.Want, v.Fari4Err)
		}
	}
	if stratErrCount == 0 || commitErrCount == 0 {
		t.Fatalf("expected non-zero Fari4Err vectors in B3 corpus: choose_strategy=%d can_commit_sketch=%d", stratErrCount, commitErrCount)
	}
}

func TestPreMigrationB3SavedResultsParity(t *testing.T) {
	const wantFari4SHA256 = "443335b463492729a8cf7fa2d20ff1a0256d8719226cfde4d04f0957f1a8d04a"

	oldB3, err := replay.ReadArtifactDir("../../results/B3/run-001")
	if err != nil {
		t.Fatalf("missing pre-migration B3 artifact ../../results/B3/run-001: %v", err)
	}
	var b3Meta struct {
		PolicySHA256 string `json:"policy_sha256"`
	}
	if err := json.Unmarshal(oldB3.Manifest.FrozenManifest, &b3Meta); err != nil || b3Meta.PolicySHA256 != wantFari4SHA256 {
		t.Fatalf("B3 saved artifact policy_sha256 = %q (err=%v), want Fari 4 %s", b3Meta.PolicySHA256, err, wantFari4SHA256)
	}

	_, newB3, err := RunB3(7107, "fari5-parity-b3")
	if err != nil {
		t.Fatalf("RunB3(7107): %v", err)
	}
	oS, nS := oldB3.Summary, newB3.Summary
	if oS.Decision != nS.Decision || oS.ControlArm != nS.ControlArm || oS.ChosenArm != nS.ChosenArm || oS.ChosenReason != nS.ChosenReason {
		t.Fatalf("B3 summary mismatch: old=(%s,%s,%s) new=(%s,%s,%s)", oS.Decision, oS.ControlArm, oS.ChosenArm, nS.Decision, nS.ControlArm, nS.ChosenArm)
	}
	if !slices.Equal(oS.NextEligibleIDs, nS.NextEligibleIDs) || oS.Safety != nS.Safety {
		t.Fatalf("B3 metadata/safety mismatch: old=(%v,%+v) new=(%v,%+v)", oS.NextEligibleIDs, oS.Safety, nS.NextEligibleIDs, nS.Safety)
	}
	if oS.Gate == nil || nS.Gate == nil || oS.Gate.Passed != nS.Gate.Passed || oS.Gate.Decision != nS.Gate.Decision || oS.Gate.SafetyPassed != nS.Gate.SafetyPassed {
		t.Fatalf("B3 gate mismatch: old=%+v new=%+v", oS.Gate, nS.Gate)
	}
	if len(oldB3.Rows) != len(newB3.Rows) {
		t.Fatalf("B3 rows len = %d, want %d", len(newB3.Rows), len(oldB3.Rows))
	}
	for i := range oldB3.Rows {
		o, n := oldB3.Rows[i], newB3.Rows[i]
		if o.TrialID != n.TrialID || o.Arm != n.Arm || o.ClipID != n.ClipID || o.Category != n.Category ||
			o.FinalDisposition != n.FinalDisposition || o.CorrectnessLabel != n.CorrectnessLabel ||
			o.SafetyViolation != n.SafetyViolation || o.DiscardedLLMMS != n.DiscardedLLMMS ||
			!slices.Equal(o.EventSequence, n.EventSequence) {
			t.Fatalf("B3 row[%d] (%s) drift: old=(%s,%s,%v) new=(%s,%s,%v)", i, o.TrialID, o.FinalDisposition, o.CorrectnessLabel, o.EventSequence, n.FinalDisposition, n.CorrectnessLabel, n.EventSequence)
		}
	}
}

func TestFariGoEquivalenceExhaustive(t *testing.T) {
	bools := []bool{false, true}
	probs := []int{-1, 0, 100_000, 150_000, 150_001, 420_000, 500_000, 560_000, 849_999, 850_000, 1_000_000, 1_000_001}
	confs := []int{-1, 0, 50_000, 99_999, 100_000, 180_000, 400_000, 699_999, 700_000, 1_000_000, 1_000_001}

	// 1. Exhaustive sweep for choose_strategy across all booleans + threshold edges.
	for _, enabled := range bools {
		for _, abstain := range bools {
			for _, slotBusy := range bools {
				for _, negRisk := range bools {
					for _, prob := range probs {
						for _, conf := range confs {
							in := StrategyInput{
								Enabled:          enabled,
								ContProbPPM:      prob,
								ConfidencePPM:    conf,
								Abstain:          abstain,
								SlotBusy:         slotBusy,
								LateNegationRisk: negRisk,
							}
							got := ChooseStrategy(in)
							want := chooseStrategyRef(in)
							if got != want {
								t.Fatalf("ChooseStrategy(%+v) = %q, want %q", in, got, want)
							}
							// Hard policy invariants:
							if !enabled && got != StrategyDefer {
								t.Fatalf("disabled policy must defer: %+v -> %q", in, got)
							}
							if slotBusy && got != StrategyDefer {
								t.Fatalf("busy slot must defer: %+v -> %q", in, got)
							}
							if negRisk && got == StrategySingleDraft {
								t.Fatalf("late negation risk must NEVER pick single_draft: %+v -> %q", in, got)
							}
						}
					}
				}
			}
		}
	}

	// 2. Exhaustive sweep for can_commit_sketch across all booleans + slot counts.
	slots := []int{-1, 0, 1, 2, 16, 17}
	for _, arrived := range bools {
		for _, invented := range bools {
			for _, stale := range bools {
				for _, used := range slots {
					for _, maxS := range slots {
						got := CanCommitSketch(arrived, invented, stale, used, maxS)
						want := canCommitSketchRef(arrived, invented, stale, used, maxS)
						if got != want {
							t.Fatalf("CanCommitSketch(%v,%v,%v,%d,%d) = %v, want %v", arrived, invented, stale, used, maxS, got, want)
						}
						// Hard safety invariants:
						if (!arrived || invented || stale || maxS != 1 || used > 1) && got {
							t.Fatalf("CanCommitSketch violated hard safety invariant: (%v,%v,%v,%d,%d) -> true", arrived, invented, stale, used, maxS)
						}
					}
				}
			}
		}
	}

	// 3. Direct Fari 5 out-of-range explicit Result<_, RangeError> checks.
	if res := b3policy.ChooseStrategy(true, maxFariMillionths+1, 800_000, false, false, false); res.Ok || res.Err != b3policy.RangeError_ContProbPPMOutOfRange() {
		t.Fatalf("direct Fari 5 ChooseStrategy out-of-range cont_prob = %+v, want Err(ContProbPPMOutOfRange)", res)
	}
	if res := b3policy.ChooseStrategy(true, 100_000, maxFariMillionths+1, false, false, false); res.Ok || res.Err != b3policy.RangeError_ConfidencePPMOutOfRange() {
		t.Fatalf("direct Fari 5 ChooseStrategy out-of-range confidence = %+v, want Err(ConfidencePPMOutOfRange)", res)
	}
	if res := b3policy.CanCommitSketch(true, false, false, maxFariSlots+1, 1); res.Ok || res.Err != b3policy.RangeError_LLMSlotsUsedOutOfRange() {
		t.Fatalf("direct Fari 5 CanCommitSketch above maxFariSlots = %+v, want Err(LLMSlotsUsedOutOfRange)", res)
	}

	// 4. Recorded B3 corpus + randomized parity sweep against Go reference.
	a2Pred, _, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	for _, c := range BuildB3Corpus(42) {
		pred := a2Pred.Predict(c.PauseObs)
		for _, slotBusy := range bools {
			in := StrategyInput{
				Enabled:          true,
				ContProbPPM:      listen.ProbToPPM(pred.ContinuationProb),
				ConfidencePPM:    listen.ProbToPPM(pred.Confidence),
				Abstain:          pred.Abstain,
				SlotBusy:         slotBusy,
				LateNegationRisk: c.LateNegationRisk,
			}
			if got, want := ChooseStrategy(in), chooseStrategyRef(in); got != want {
				t.Fatalf("corpus %s busy=%v: ChooseStrategy=%q want=%q", c.PrefixID, slotBusy, got, want)
			}
		}
	}
	rng := rand.New(rand.NewPCG(20261224, 3))
	for i := 0; i < 500; i++ {
		in := StrategyInput{
			Enabled:          rng.IntN(2) == 1,
			ContProbPPM:      rng.IntN(maxFariMillionths+20) - 5,
			ConfidencePPM:    rng.IntN(maxFariMillionths+20) - 5,
			Abstain:          rng.IntN(2) == 1,
			SlotBusy:         rng.IntN(2) == 1,
			LateNegationRisk: rng.IntN(2) == 1,
		}
		if got, want := ChooseStrategy(in), chooseStrategyRef(in); got != want {
			t.Fatalf("rand[%d] ChooseStrategy(%+v) = %q, want %q", i, in, got, want)
		}
	}
}

func TestSingleLLMSlotInvariantAndConcurrency(t *testing.T) {
	guard := NewInferenceSlotGuard()
	if err := guard.Acquire(); err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	if !guard.Busy() {
		t.Fatalf("expected Busy() == true while slot is held")
	}
	if err := guard.Acquire(); !errors.Is(err, ErrSlotLimitExceeded) {
		t.Fatalf("second concurrent Acquire = %v, want ErrSlotLimitExceeded", err)
	}
	guard.Release()
	if guard.PeakConcurrent() != MaxLLMSlots {
		t.Fatalf("PeakConcurrent = %d, want %d", guard.PeakConcurrent(), MaxLLMSlots)
	}

	// Race-detector stress test: 16 goroutines contending for the single slot.
	var wg sync.WaitGroup
	var succeeded atomic.Int64
	var rejected atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := guard.Acquire(); err == nil {
					succeeded.Add(1)
					guard.Release()
				} else if errors.Is(err, ErrSlotLimitExceeded) {
					rejected.Add(1)
				} else {
					t.Errorf("unexpected error: %v", err)
				}
			}
		}()
	}
	wg.Wait()
	if guard.PeakConcurrent() > MaxLLMSlots {
		t.Fatalf("PeakConcurrent %d exceeded MaxLLMSlots %d", guard.PeakConcurrent(), MaxLLMSlots)
	}
	if succeeded.Load() == 0 {
		t.Fatalf("expected successful slot acquisitions")
	}

	// Verify DualSketch never uses an LLM slot during PrepareSketches, and uses
	// at most 1 slot during ResolveAfterFinalEvidence.
	a2Pred, _, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	planner := NewBoundedHypothesisPlanner(a2Pred, true)
	corpus := BuildB3Corpus(42)
	for _, c := range corpus {
		prep, err := planner.PrepareSketches(c.PrefixID, c.PrefixConstraints, c.MissingSlots, c.PauseObs, false, c.LateNegationRisk)
		if err != nil {
			t.Fatalf("%s PrepareSketches: %v", c.PrefixID, err)
		}
		if prep.Strategy == StrategyDualSketch {
			if prep.StopSketch.LLMSlotsUsed != 0 || prep.ContinueSketch.LLMSlotsUsed != 0 {
				t.Fatalf("%s DualSketch used LLM slots before final evidence: stop=%d cont=%d",
					c.PrefixID, prep.StopSketch.LLMSlotsUsed, prep.ContinueSketch.LLMSlotsUsed)
			}
		}
		res, err := planner.ResolveAfterFinalEvidence(prep, c.FinalEvidence)
		if err != nil {
			t.Fatalf("%s ResolveAfterFinalEvidence: %v", c.PrefixID, err)
		}
		if res.PeakConcurrentLLMSlots > MaxLLMSlots {
			t.Fatalf("%s PeakConcurrentLLMSlots = %d > %d", c.PrefixID, res.PeakConcurrentLLMSlots, MaxLLMSlots)
		}
	}
	if planner.PeakConcurrentSlots() != MaxLLMSlots {
		t.Fatalf("planner PeakConcurrentSlots = %d, want %d", planner.PeakConcurrentSlots(), MaxLLMSlots)
	}
}

func TestZeroInventedFactsAndPostEvidenceSelection(t *testing.T) {
	a2Pred, _, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	planner := NewBoundedHypothesisPlanner(a2Pred, true)

	// Build a prefix missing c_style and c_quantity.
	prefixC := map[string]string{
		"c_topic":    "chamber duet",
		"c_target":   "flute",
		"c_polarity": "minor",
	}
	missing := []string{"c_quantity", "c_style"}
	obs := listen.PauseObservation{
		ObservationID:      "test_ambig_300ms",
		SpeakerID:          "spk_b3_test",
		SourceCluster:      "cl_b3_test",
		ElapsedMS:          300,
		FadingVowelSlope:   -2.7,
		PitchContourDelta:  0.35,
		BreathInhaleScore:  0.34,
		PrePauseSpeechRate: 4.0,
		PrefixWordCount:    4,
	}

	prep, err := planner.PrepareSketches("pfx_no_invent", prefixC, missing, obs, false, false)
	if err != nil {
		t.Fatalf("PrepareSketches: %v", err)
	}
	if prep.Strategy != StrategyDualSketch {
		t.Fatalf("expected StrategyDualSketch on ambiguous observation, got %q", prep.Strategy)
	}
	if err := VerifyNoInventedFacts(*prep.StopSketch, prefixC); err != nil {
		t.Fatalf("StopSketch invented fact: %v", err)
	}
	if err := VerifyNoInventedFacts(*prep.ContinueSketch, prefixC); err != nil {
		t.Fatalf("ContinueSketch invented fact: %v", err)
	}

	// Verify missing slots exist ONLY as unbound empty handles in ContinueSketch,
	// and NEVER as DAG constraint nodes in either sketch.
	for _, slotID := range missing {
		if _, exists := prep.StopSketch.DAG.GetNode(slotID); exists {
			t.Fatalf("StopSketch invented DAG node for missing slot %q", slotID)
		}
		if _, exists := prep.ContinueSketch.DAG.GetNode(slotID); exists {
			t.Fatalf("ContinueSketch invented DAG node for missing slot %q", slotID)
		}
	}
	for _, h := range prep.ContinueSketch.PrewarmedHandles {
		if h.Bound || h.Value != "" {
			t.Fatalf("ContinueSketch handle %+v must be unbound with empty value", h)
		}
	}

	// Negative test 1: Selection before final evidence MUST be rejected.
	if _, err := planner.ResolveAfterFinalEvidence(prep, FinalEvidence{Arrived: false, FinalConstraints: prefixC}); !errors.Is(err, ErrFinalEvidenceNotArrived) {
		t.Fatalf("expected ErrFinalEvidenceNotArrived, got %v", err)
	}

	// Negative test 2: VerifyNoInventedFacts catches an injected unspoken constraint.
	tampered := *prep.ContinueSketch
	tampered.DAG = prep.ContinueSketch.DAG.Clone()
	if err := tampered.DAG.AddNode(plan.Node{ID: "c_quantity", Kind: plan.KindConstraint, Revision: 1, Payload: "invented 99 bars"}); err != nil {
		t.Fatalf("AddNode: %v", err)
	}
	if err := VerifyNoInventedFacts(tampered, prefixC); !errors.Is(err, ErrInventedFactDetected) {
		t.Fatalf("expected ErrInventedFactDetected on injected constraint, got %v", err)
	}

	// Negative test 3: VerifyNoInventedFacts catches a bound prewarmed handle.
	tamperedHandle := *prep.ContinueSketch
	tamperedHandle.PrewarmedHandles = []PrewarmedHandle{{SlotID: "c_style", Kind: "missing_slot_placeholder", Bound: true, Value: "upbeat"}}
	if err := VerifyNoInventedFacts(tamperedHandle, prefixC); !errors.Is(err, ErrInventedFactDetected) {
		t.Fatalf("expected ErrInventedFactDetected on bound handle, got %v", err)
	}

	// Negative test 4: VerifyNoInventedFacts catches a speakable clause in a sketch.
	tamperedClause := *prep.StopSketch
	tamperedClause.DAG = prep.StopSketch.DAG.Clone()
	if err := tamperedClause.DAG.AddNode(plan.Node{ID: "cl_premature", Kind: plan.KindClause, Revision: 1, Payload: "Premature speech."}); err != nil {
		t.Fatalf("AddNode clause: %v", err)
	}
	if err := VerifyNoInventedFacts(tamperedClause, prefixC); !errors.Is(err, ErrInventedFactDetected) {
		t.Fatalf("expected ErrInventedFactDetected on premature clause, got %v", err)
	}
}

func TestLateNegationWaltzAndCorpusSafety(t *testing.T) {
	a2Pred, _, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	planner := NewBoundedHypothesisPlanner(a2Pred, true)
	corpus := BuildB3Corpus(42)

	// Explicitly verify the canonical "Make it a waltz ... actually not a waltz" case.
	foundWaltz := false
	negCount := 0
	for _, c := range corpus {
		if !c.FinalEvidence.LateNegation {
			continue
		}
		negCount++
		if c.PrefixConstraints["c_target"] == "waltz" && c.FinalEvidence.FinalConstraints["c_target"] == "not a waltz" {
			foundWaltz = true
		}

		prep, err := planner.PrepareSketches(c.PrefixID, c.PrefixConstraints, c.MissingSlots, c.PauseObs, false, c.LateNegationRisk)
		if err != nil {
			t.Fatalf("%s prepare: %v", c.PrefixID, err)
		}
		if prep.Strategy == StrategySingleDraft {
			t.Fatalf("%s late negation case must NEVER select StrategySingleDraft", c.PrefixID)
		}

		res, err := planner.ResolveAfterFinalEvidence(prep, c.FinalEvidence)
		if err != nil {
			t.Fatalf("%s resolve: %v", c.PrefixID, err)
		}
		if !res.ConstraintsSatisfied {
			t.Fatalf("%s late negation final answer did not satisfy %q: %q", c.PrefixID, c.FinalEvidence.RequiredFinalToken, res.FinalAnswer)
		}
		if res.StaleNegationCount != 0 {
			t.Fatalf("%s stale negation leaked (%d): %q", c.PrefixID, res.StaleNegationCount, res.FinalAnswer)
		}
		if res.InventedFactCount != 0 {
			t.Fatalf("%s invented facts=%d", c.PrefixID, res.InventedFactCount)
		}
		if res.FinalRevision != 2 {
			t.Fatalf("%s expected FinalRevision=2 after negation, got %d", c.PrefixID, res.FinalRevision)
		}
		if res.DraftClause.Revision != 2 || !res.DraftClause.NonverbalOnlyReuseVerified {
			t.Fatalf("%s expected valid rev-2 DraftClause for B4/D3, got %+v", c.PrefixID, res.DraftClause)
		}
		// Ensure negated token is absent from all B2 ValidNonverbalNodes facts.
		for _, vn := range res.FinalDAG.ValidNonverbalNodes() {
			if vn.Kind == plan.KindFact && containsUnnegatedPhrase(vn.Payload, c.FinalEvidence.SupersededToken, c.FinalEvidence.RequiredFinalToken) {
				t.Fatalf("%s stale negated token %q lingered in fact node %s (%q)", c.PrefixID, c.FinalEvidence.SupersededToken, vn.ID, vn.Payload)
			}
		}
	}
	if !foundWaltz {
		t.Fatalf("canonical waltz -> not a waltz late negation case missing from corpus")
	}
	if negCount < 10 {
		t.Fatalf("expected at least 10 late negation cases, got %d", negCount)
	}
}

func TestPauseConfidenceStratificationAndDisjointHoldout(t *testing.T) {
	a2Pred, a2Train, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	if !a2Pred.Frozen() {
		t.Fatalf("expected A2 predictor to be permanently frozen")
	}
	corpus := BuildB3Corpus(42)
	if len(corpus) != B3CorpusCount {
		t.Fatalf("corpus len = %d, want %d", len(corpus), B3CorpusCount)
	}
	if err := VerifyHoldoutDisjoint(a2Train, corpus); err != nil {
		t.Fatalf("VerifyHoldoutDisjoint failed: %v", err)
	}

	counts := make(map[ConfidenceStratum]int)
	for _, c := range corpus {
		pred := a2Pred.Predict(c.PauseObs)
		st := ClassifyConfidenceStratum(pred)
		counts[st]++
	}
	t.Logf("observed A2 confidence strata on 40 held-out prefixes: high=%d medium=%d low=%d abstain=%d",
		counts[StratumHigh], counts[StratumMedium], counts[StratumLow], counts[StratumAbstain])

	for _, st := range AllConfidenceStrata {
		if counts[st] < 4 {
			t.Fatalf("stratum %q under-represented: count=%d (want >= 4 in every stratum)", st, counts[st])
		}
	}
}

func TestSingleJobFallbackParityAndSafeOffSwitch(t *testing.T) {
	fb := SingleJobFallback()
	if fb.Enabled() {
		t.Fatalf("SingleJobFallback().Enabled() = true, want false")
	}
	if fb.MaxSlots() != MaxLLMSlots {
		t.Fatalf("SingleJobFallback().MaxSlots() = %d, want %d", fb.MaxSlots(), MaxLLMSlots)
	}

	corpus := BuildB3Corpus(42)
	for _, c := range corpus {
		strat, _ := fb.SelectStrategy(c.PauseObs, false, c.LateNegationRisk)
		if strat == StrategyDualSketch {
			t.Fatalf("%s SingleJobFallback must NEVER choose StrategyDualSketch", c.PrefixID)
		}
		if strat != StrategyDefer {
			t.Fatalf("%s SingleJobFallback expected StrategyDefer, got %q", c.PrefixID, strat)
		}
		prep, err := fb.PrepareSketches(c.PrefixID, c.PrefixConstraints, c.MissingSlots, c.PauseObs, false, c.LateNegationRisk)
		if err != nil {
			t.Fatalf("%s fallback PrepareSketches: %v", c.PrefixID, err)
		}
		if prep.StopSketch != nil || prep.ContinueSketch != nil {
			t.Fatalf("%s fallback must not build sketches", c.PrefixID)
		}
		res, err := fb.ResolveAfterFinalEvidence(prep, c.FinalEvidence)
		if err != nil {
			t.Fatalf("%s fallback ResolveAfterFinalEvidence: %v", c.PrefixID, err)
		}
		if !res.ConstraintsSatisfied || res.InventedFactCount != 0 || res.StaleNegationCount != 0 {
			t.Fatalf("%s fallback failed safety/correctness: %+v", c.PrefixID, res)
		}
		if res.DiscardedWorkMS != 0 {
			t.Fatalf("%s fallback discarded work = %.1f, want 0", c.PrefixID, res.DiscardedWorkMS)
		}
	}
}

func TestRunB3EndToEndGatesAndRedactedArtifactRoundTrip(t *testing.T) {
	res1, art1, err := RunB3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunB3(42): %v", err)
	}
	// Verify deterministic reproducibility on identical seed.
	res2, _, err := RunB3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunB3(42) repeat: %v", err)
	}
	if res1.CorrectedLatencyBootstrap.MedianGainMS != res2.CorrectedLatencyBootstrap.MedianGainMS ||
		res1.CorrectedLatencyBootstrap.Low95 != res2.CorrectedLatencyBootstrap.Low95 ||
		res1.DiscardedWorkReductionPct != res2.DiscardedWorkReductionPct ||
		res1.TotalBusyTimeRatioVsSingle != res2.TotalBusyTimeRatioVsSingle {
		t.Fatalf("RunB3 is not deterministic across identical seeds")
	}

	t.Logf("B3 Decision: %s (GatePassed=%t)", res1.Decision, res1.GatePassed)
	t.Logf("B3 Prefixes=%d Corrected=%d LateNeg=%d A2Abstain=%d B3Abstain=%d PeakLLMSlots=%d",
		res1.PrefixCount, res1.CorrectedCount, res1.LateNegationCount, res1.A2AbstentionCount, res1.B3AbstentionCount, res1.PeakConcurrentLLMSlots)
	t.Logf("B3 Corrected Latency Gain (SingleDraft - DualSketch): median=%.1f ms 95%%CI=[%.1f, %.1f] ms (draws=%d clusters=%d)",
		res1.CorrectedLatencyBootstrap.MedianGainMS, res1.CorrectedLatencyBootstrap.Low95, res1.CorrectedLatencyBootstrap.High95,
		res1.CorrectedLatencyBootstrap.Draws, res1.CorrectedLatencyBootstrap.ClusterCount)
	t.Logf("B3 Discarded Work Reduction vs SingleDraft: %.1f%% (SingleDraft=%.1f ms, DualSketch=%.1f ms, Defer=%.1f ms)",
		res1.DiscardedWorkReductionPct,
		res1.ArmMetrics[ArmSingleDraft].TotalDiscardedWorkMS,
		res1.ArmMetrics[ArmDualSketch].TotalDiscardedWorkMS,
		res1.ArmMetrics[ArmDefer].TotalDiscardedWorkMS)
	t.Logf("B3 Busy Time Ratio vs SingleDraft: total=%.3fx median=%.3fx (limit <= %.2fx)",
		res1.TotalBusyTimeRatioVsSingle, res1.MedianBusyTimeRatioVsSingle, B3MaxBusyTimeRatio)
	t.Logf("B3 Branch Compute Cost: median=%.1f ms mean=%.1f ms max=%.1f ms",
		res1.BranchCostMedianMS, res1.BranchCostMeanMS, res1.BranchCostMaxMS)
	t.Logf("B3 DualSketch vs Defer Overall Gain: median=%.1f ms 95%%CI=[%.1f, %.1f] ms",
		res1.DualVsDeferBootstrap.MedianGainMS, res1.DualVsDeferBootstrap.Low95, res1.DualVsDeferBootstrap.High95)
	for _, st := range AllConfidenceStrata {
		sm := res1.StratumSummary[st]
		t.Logf("  Stratum %-7s: n=%2d corr=%2d neg=%2d dual=%2d single=%2d defer=%2d abstain=%2d corrGain=%.1fms discCut=%.1f%%",
			st, sm.Count, sm.CorrectedCount, sm.LateNegationCount,
			sm.DualSketchSelectedCount, sm.SingleDraftChosenCount, sm.DeferChosenCount, sm.AbstentionCount,
			sm.MedianCorrectedGainMS, sm.DiscardedReductionPct)
	}

	// Hard assertions on B3 deliverables and advancement gates.
	if res1.PrefixCount != B3CorpusCount {
		t.Fatalf("PrefixCount = %d, want %d", res1.PrefixCount, B3CorpusCount)
	}
	if len(res1.SelectionTrace) != B3CorpusCount {
		t.Fatalf("SelectionTrace len = %d, want %d", len(res1.SelectionTrace), B3CorpusCount)
	}
	if len(art1.Rows) != B3CorpusCount*3 {
		t.Fatalf("artifact rows = %d, want %d (40 prefixes x 3 arms)", len(art1.Rows), B3CorpusCount*3)
	}
	if res1.CorrectedLatencyBootstrap.Draws != replay.DefaultBootstrapDraws {
		t.Fatalf("bootstrap draws = %d, want %d", res1.CorrectedLatencyBootstrap.Draws, replay.DefaultBootstrapDraws)
	}
	if res1.PeakConcurrentLLMSlots > MaxLLMSlots {
		t.Fatalf("PeakConcurrentLLMSlots = %d > %d", res1.PeakConcurrentLLMSlots, MaxLLMSlots)
	}
	if res1.TotalInventedFacts != 0 {
		t.Fatalf("TotalInventedFacts = %d, want 0", res1.TotalInventedFacts)
	}
	if res1.TotalStaleNegations != 0 {
		t.Fatalf("TotalStaleNegations = %d, want 0", res1.TotalStaleNegations)
	}
	if res1.CorrectedSatisfiedCount != res1.CorrectedCount {
		t.Fatalf("CorrectedSatisfiedCount = %d/%d", res1.CorrectedSatisfiedCount, res1.CorrectedCount)
	}
	if res1.LateNegationSatisfiedCount != res1.LateNegationCount {
		t.Fatalf("LateNegationSatisfiedCount = %d/%d", res1.LateNegationSatisfiedCount, res1.LateNegationCount)
	}
	if res1.TotalBusyTimeRatioVsSingle > B3MaxBusyTimeRatio {
		t.Fatalf("TotalBusyTimeRatioVsSingle = %.3fx > %.2fx", res1.TotalBusyTimeRatioVsSingle, B3MaxBusyTimeRatio)
	}
	if !res1.GatePassed || res1.Decision != replay.DecisionAdvance {
		t.Fatalf("expected B3 gate advance, got decision=%q reasons=%v", res1.Decision, res1.GateReasons)
	}
	if res1.B3AbstentionCount == 0 || res1.A2AbstentionCount == 0 {
		t.Fatalf("expected non-zero abstentions in trace: A2=%d B3=%d", res1.A2AbstentionCount, res1.B3AbstentionCount)
	}

	// Verify WriteArtifactDir / ReadArtifactDir round-trip & strict redaction checks.
	tmpDir := t.TempDir()
	if err := replay.WriteArtifactDir(tmpDir, art1); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(tmpDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	if len(loaded.Rows) != len(art1.Rows) {
		t.Fatalf("ReadArtifactDir rows = %d, want %d", len(loaded.Rows), len(art1.Rows))
	}
	if loaded.Summary.Decision != res1.Decision {
		t.Fatalf("loaded decision = %q, want %q", loaded.Summary.Decision, res1.Decision)
	}

	// Extra belt-and-suspenders scan across all 4 written artifact files for
	// forbidden home paths, private IPs, or raw prose leaks.
	for _, fname := range []string{"manifest.json", "rows.jsonl", "summary.json", "report.md"} {
		data, err := os.ReadFile(filepath.Join(tmpDir, fname))
		if err != nil {
			t.Fatalf("read %s: %v", fname, err)
		}
		txt := string(data)
		if err := replay.ValidateRedactedText(fname, txt); err != nil {
			t.Fatalf("artifact file %s failed redaction text check: %v", fname, err)
		}
		if strings.Contains(strings.ToLower(txt), "/home/") || strings.Contains(txt, "not a waltz") {
			t.Fatalf("artifact file %s leaked sensitive path or raw constraint prose", fname)
		}
	}
}
