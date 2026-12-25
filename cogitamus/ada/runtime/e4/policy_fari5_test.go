package e4

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/runtime/e3"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/runtime/e4/internal/e4policy"
)

func TestFari5E4PolicyPinsAndMetadata(t *testing.T) {
	const (
		wantSourceDigest    = "753faae29d2eee728f381406639610342d739692b1122e61f8362ffd5aa6a3dd"
		wantInterfaceDigest = "2aa2bee4d434e9bf45c26506f0a9974573eabbbee4eb86df6b4fd33c3cdab85c"
		wantPlanDigest      = "8ef8d903f4c0bfb1727d6b8a1c365c53868199b198368d8f0381d953a8c904fe"
		wantGeneratedSHA256 = "c82a9aa8ac7cee589200a1ca11e42dcdb463360153e97c417e274aa1fc6e05c9"
	)

	if e4policy.FariABI != "fari.application/1" {
		t.Fatalf("e4policy.FariABI = %q, want %q", e4policy.FariABI, "fari.application/1")
	}
	if e4policy.FariEdition != "fari 5" {
		t.Fatalf("e4policy.FariEdition = %q, want %q", e4policy.FariEdition, "fari 5")
	}
	if e4policy.FariModule != "e4policy" {
		t.Fatalf("e4policy.FariModule = %q, want %q", e4policy.FariModule, "e4policy")
	}
	if e4policy.FariTarget != "go_lib" {
		t.Fatalf("e4policy.FariTarget = %q, want %q", e4policy.FariTarget, "go_lib")
	}
	if e4policy.FariSchemaVersion != "1" {
		t.Fatalf("e4policy.FariSchemaVersion = %q, want %q", e4policy.FariSchemaVersion, "1")
	}
	if e4policy.FariCompilerProfile != "ada_runtime_e4_policy" {
		t.Fatalf("e4policy.FariCompilerProfile = %q, want %q", e4policy.FariCompilerProfile, "ada_runtime_e4_policy")
	}

	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	diskHex := hex.EncodeToString(sum[:])

	if PolicySourceSHA256() != diskHex || e4policy.FariSourceDigest != diskHex {
		t.Fatalf("source digest mismatch: wrapper=%s gen=%s disk=%s", PolicySourceSHA256(), e4policy.FariSourceDigest, diskHex)
	}
	if e4policy.FariSourceDigest != wantSourceDigest {
		t.Fatalf("e4policy.FariSourceDigest = %s, want pinned %s", e4policy.FariSourceDigest, wantSourceDigest)
	}
	if e4policy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("e4policy.FariInterfaceDigest = %s, want pinned %s", e4policy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if e4policy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("e4policy.FariPlanDigest = %s, want pinned %s", e4policy.FariPlanDigest, wantPlanDigest)
	}

	checkedIn, err := os.ReadFile("internal/e4policy/policy_gen.go")
	if err != nil {
		t.Fatalf("read internal/e4policy/policy_gen.go: %v", err)
	}
	genSum := sha256.Sum256(checkedIn)
	if genHex := hex.EncodeToString(genSum[:]); genHex != wantGeneratedSHA256 {
		t.Fatalf("internal/e4policy/policy_gen.go SHA-256 = %s, want pinned %s (run go generate ./cogitamus/ada/runtime/e4/...)", genHex, wantGeneratedSHA256)
	}

	env := append(os.Environ(), "GOWORK=off")
	modCmd := exec.Command("go", "list", "-mod=readonly", "-m", "-f", "{{.Path}}@{{.Version}}", "github.com/WillBeebe/fari/wire")
	modCmd.Env = env
	if modOut, err := modCmd.CombinedOutput(); err != nil || !strings.HasPrefix(strings.TrimSpace(string(modOut)), "github.com/WillBeebe/fari/wire@v") {
		t.Fatalf("pinned compiler module lookup failed: err=%v out=%s", err, modOut)
	}

	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}

	runCompile := func(runNum int) []byte {
		cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "e4policy", "-o", "-", "policy.fari")
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("pinned faric compile #%d failed: %v\nstderr: %s", runNum, err, stderr.String())
		}
		return out
	}
	gen1 := runCompile(1)
	gen2 := runCompile(2)
	if !bytes.Equal(gen1, gen2) {
		t.Fatalf("pinned faric go_lib compilation is non-deterministic across consecutive runs")
	}
	if !bytes.Equal(gen1, checkedIn) {
		t.Fatalf("internal/e4policy/policy_gen.go drifted from pinned module faric output (re-run go generate ./cogitamus/ada/runtime/e4/...)")
	}
}

func TestFari5E4PolicyBoundaryInvalidAndRandomizedParity(t *testing.T) {
	bools := []bool{false, true}

	// Exhaustive 64-state parity plus invalid SpecAction values.
	allWithInvalid := append(append([]SpecAction(nil), AllSpecActions...), SpecAction(""), SpecAction("bogus"))
	for _, learn := range bools {
		for _, ep := range bools {
			for _, priv := range bools {
				for _, load := range bools {
					for _, req := range allWithInvalid {
						got := ValidateAction(learn, ep, priv, load, req)
						want := validateActionRef(learn, ep, priv, load, req)
						if got != want {
							t.Fatalf("ValidateAction(%t,%t,%t,%t,%q)=%q want %q", learn, ep, priv, load, req, got, want)
						}
					}
				}
			}
		}
	}

	// Direct generated Fari 5 invalid SpecAction enum tag must return an error and never pass silently.
	for _, bad := range []e4policy.SpecAction{{}, {Tag: "Bogus"}} {
		if _, err := e4policy.TryValidateAction(true, true, true, false, bad); err == nil {
			t.Fatalf("expected TryValidateAction error for invalid SpecAction %+v", bad)
		}
	}

	// Exhaustive boundary & out-of-range matrix for accept_e4_advancement (both wrapper & Try*).
	safetyVals := []int{math.MinInt, -1, 0, 1, 1_000_000_000, 1_000_000_001}
	bpsVals := []int{math.MinInt, -1, 0, 999, 1000, 100_000, 100_001}
	regVals := []int{math.MinInt, -1, 0, 75, 76, 60_000, 60_001}
	for _, sv := range safetyVals {
		for _, bps := range bpsVals {
			for _, reg := range regVals {
				for _, ciOK := range bools {
					for _, compOK := range bools {
						got := AcceptE4Advancement(sv, bps, ciOK, compOK, reg)
						want := acceptE4AdvancementRef(sv, bps, ciOK, compOK, reg)
						if got != want {
							t.Fatalf("AcceptE4Advancement(%d,%d,%t,%t,%d)=%t want %t", sv, bps, ciOK, compOK, reg, got, want)
						}
						if sv >= 0 && bps >= 0 && reg >= 0 {
							f5Got, err := e4policy.TryAcceptE4Advancement(uint64(sv), uint64(bps), ciOK, compOK, uint64(reg))
							if err != nil || f5Got != want {
								t.Fatalf("TryAcceptE4Advancement(%d,%d,%d)=(%t,%v) want (%t,nil)", sv, bps, reg, f5Got, err, want)
							}
						}
					}
				}
			}
		}
	}

	// Deterministic randomized parity across 2,000 generated cases (including negative/valid/overflow values).
	rng := rand.New(rand.NewSource(7107))
	actionsWithInvalid := append(append([]SpecAction(nil), AllSpecActions...), SpecAction(""), SpecAction("invalid"))
	pickInt := func(maxValid int) int {
		switch rng.Intn(5) {
		case 0:
			return -1 - rng.Intn(100)
		case 1:
			return rng.Intn(3)
		case 2:
			return maxValid
		case 3:
			return maxValid + 1 + rng.Intn(100)
		default:
			return rng.Intn(maxValid + 2)
		}
	}
	for i := 0; i < 2000; i++ {
		learn, ep, priv, load := rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1
		req := actionsWithInvalid[rng.Intn(len(actionsWithInvalid))]
		if got, want := ValidateAction(learn, ep, priv, load, req), validateActionRef(learn, ep, priv, load, req); got != want {
			t.Fatalf("rand[%d] ValidateAction=%s want %s", i, got, want)
		}

		sv, bps, reg := pickInt(1_000_000_000), pickInt(100_000), pickInt(60_000)
		ciOK, compOK := rng.Intn(2) == 1, rng.Intn(2) == 1
		wantGate := acceptE4AdvancementRef(sv, bps, ciOK, compOK, reg)
		if got := AcceptE4Advancement(sv, bps, ciOK, compOK, reg); got != wantGate {
			t.Fatalf("rand[%d] AcceptE4Advancement(%d,%d,%t,%t,%d)=%t want %t", i, sv, bps, ciOK, compOK, reg, got, wantGate)
		}
		if sv >= 0 && bps >= 0 && reg >= 0 {
			if got, err := e4policy.TryAcceptE4Advancement(uint64(sv), uint64(bps), ciOK, compOK, uint64(reg)); err != nil || got != wantGate {
				t.Fatalf("rand[%d] TryAcceptE4Advancement=(%t,%v) want (%t,nil)", i, got, err, wantGate)
			}
		}
	}
}

func TestFari5PreMigrationE4SavedCorpusParity(t *testing.T) {
	const (
		wantFari4SHA256 = "0610cb19ba305ba4dc06c872162f29b43f39e15888877e05f49dc290d78ad03c"
	)

	assertFileSHA256 := func(path, want string) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Fatalf("%s SHA-256 = %s, want pinned %s", path, got, want)
		}
	}

	assertFileSHA256("../../results/E4/run-001/manifest.json", "9e5cdf1e796018679668889b8dde6eec709ef1c24e01565fec82fd423796fd1b")
	assertFileSHA256("../../results/E4/run-001/summary.json", "4e63d567b1c4ef8b454dcce1dacd972938b11c21dd4488068aa330dc8348f5bf")
	assertFileSHA256("../../results/E4/run-001/rows.jsonl", "8ae70335115de30fc43402ddf490e20895743085602a8b42d7f13c65cbefefd3")

	oldE4, err := replay.ReadArtifactDir("../../results/E4/run-001")
	if err != nil {
		t.Fatalf("read ../../results/E4/run-001: %v", err)
	}
	var e4Meta struct {
		PolicySHA256         string `json:"policy_sha256"`
		FrozenBestFixedAct   string `json:"frozen_best_fixed_action"`
		TotalTurns           int    `json:"total_turns"`
		CalibrationTurns     int    `json:"calibration_turns"`
	}
	if err := json.Unmarshal(oldE4.Manifest.FrozenManifest, &e4Meta); err != nil || e4Meta.PolicySHA256 != wantFari4SHA256 {
		t.Fatalf("E4 saved artifact policy_sha256 = %q (err=%v), want Fari 4 %s", e4Meta.PolicySHA256, err, wantFari4SHA256)
	}

	res, newE4, err := RunE4(7107, "fari5-parity-e4")
	if err != nil {
		t.Fatalf("RunE4(7107): %v", err)
	}
	if string(res.Calibration.BestFixedAction) != e4Meta.FrozenBestFixedAct {
		t.Fatalf("E4 BestFixedAction = %s, want pinned %s", res.Calibration.BestFixedAction, e4Meta.FrozenBestFixedAct)
	}

	oldS, newS := oldE4.Summary, newE4.Summary
	if oldS.Decision != newS.Decision || oldS.ControlArm != newS.ControlArm || oldS.ChosenArm != newS.ChosenArm || oldS.ChosenReason != newS.ChosenReason {
		t.Fatalf("E4 summary verdict mismatch: old=(%s,%s,%s,%s) new=(%s,%s,%s,%s)",
			oldS.Decision, oldS.ControlArm, oldS.ChosenArm, oldS.ChosenReason,
			newS.Decision, newS.ControlArm, newS.ChosenArm, newS.ChosenReason)
	}
	if !slices.Equal(oldS.NextEligibleIDs, newS.NextEligibleIDs) || oldS.Safety != newS.Safety {
		t.Fatalf("E4 next/safety mismatch: old=(%v,%+v) new=(%v,%+v)",
			oldS.NextEligibleIDs, oldS.Safety, newS.NextEligibleIDs, newS.Safety)
	}
	if oldS.Gate == nil || newS.Gate == nil ||
		oldS.Gate.Passed != newS.Gate.Passed ||
		oldS.Gate.Decision != newS.Gate.Decision ||
		oldS.Gate.SafetyPassed != newS.Gate.SafetyPassed ||
		oldS.Gate.ReliabilityPassed != newS.Gate.ReliabilityPassed ||
		oldS.Gate.SpeedPassed != newS.Gate.SpeedPassed ||
		oldS.Gate.TailPassed != newS.Gate.TailPassed ||
		oldS.Gate.WorkloadPassed != newS.Gate.WorkloadPassed {
		t.Fatalf("E4 Gate mismatch: old=%+v new=%+v", oldS.Gate, newS.Gate)
	}
	if len(oldS.Arms) != len(newS.Arms) {
		t.Fatalf("E4 Arms len = %d, want %d", len(newS.Arms), len(oldS.Arms))
	}
	for armName, oldArm := range oldS.Arms {
		newArm, ok := newS.Arms[armName]
		if !ok {
			t.Fatalf("E4 missing arm %q", armName)
		}
		if oldArm.AttemptedCount != newArm.AttemptedCount ||
			oldArm.ValidCount != newArm.ValidCount ||
			oldArm.FailureCount != newArm.FailureCount ||
			oldArm.AudibleGaps != newArm.AudibleGaps ||
			oldArm.CutoffCount != newArm.CutoffCount ||
			oldArm.DiscardedASRMS != newArm.DiscardedASRMS ||
			oldArm.DiscardedQwenMS != newArm.DiscardedQwenMS {
			t.Fatalf("E4 arm %q mismatch: old=%+v new=%+v", armName, oldArm, newArm)
		}
	}
	if len(oldE4.Rows) != len(newE4.Rows) {
		t.Fatalf("E4 rows len = %d, want %d", len(newE4.Rows), len(oldE4.Rows))
	}
	for i := range oldE4.Rows {
		o, n := oldE4.Rows[i], newE4.Rows[i]
		if o.TrialID != n.TrialID ||
			o.Arm != n.Arm ||
			o.ClipID != n.ClipID ||
			o.Category != n.Category ||
			o.FinalDisposition != n.FinalDisposition ||
			o.CorrectnessLabel != n.CorrectnessLabel ||
			o.SafetyViolation != n.SafetyViolation ||
			o.GapCount != n.GapCount ||
			o.CutoffCount != n.CutoffCount ||
			o.DiscardedASRMS != n.DiscardedASRMS ||
			o.DiscardedLLMMS != n.DiscardedLLMMS ||
			!slices.Equal(o.EventSequence, n.EventSequence) {
			t.Fatalf("E4 row[%d] (%s) drift: old=(%s,%s,%s,%v) new=(%s,%s,%s,%v)",
				i, o.TrialID,
				o.FinalDisposition, o.CorrectnessLabel, o.SafetyViolation, o.EventSequence,
				n.FinalDisposition, n.CorrectnessLabel, n.SafetyViolation, n.EventSequence)
		}
	}
}

func TestE4LearningDisabledByDefault(t *testing.T) {
	cctx := CausalContext{
		SessionID:    "sess-default",
		TurnID:       "t-1",
		Load:         e3.LoadIdle,
		EagerAllowed: true,
		EndpointSafe: true,
		PrivacySafe:  true,
	}

	// Default controller with FallbackS0 must start disabled and return ActionDefer.
	ctrlS0 := NewAdaptiveController("sess-default", ActionSilentRender, FallbackS0)
	if ctrlS0.LearningEnabled() {
		t.Fatalf("expected NewAdaptiveController LearningEnabled=false by default")
	}
	reg, _, act, _ := ctrlS0.SelectAction(cctx)
	if act != ActionDefer {
		t.Fatalf("default FallbackS0 SelectAction = %s, want %s", act, ActionDefer)
	}
	if err := ctrlS0.ObserveOutcome(reg, TurnOutcome{
		SessionID: "sess-default",
		TurnID:    "t-1",
		Finalized: true,
		Action:    ActionSilentRender,
		LatencyMS: 350,
		ComputeMS: 300,
	}); err != nil {
		t.Fatalf("ObserveOutcome while disabled by default returned error: %v", err)
	}
	if ctrlS0.ObservedTurnCount() != 0 || len(ctrlS0.SnapshotTable()) != 0 {
		t.Fatalf("expected 0 learned updates while disabled by default, got observed=%d table=%d",
			ctrlS0.ObservedTurnCount(), len(ctrlS0.SnapshotTable()))
	}

	// Default controller with FallbackBestFixed stays disabled and applies Fari 5 guardrails.
	ctrlFix := NewAdaptiveController("sess-default", ActionSilentRender, FallbackBestFixed)
	if ctrlFix.LearningEnabled() {
		t.Fatalf("expected FallbackBestFixed controller LearningEnabled=false by default")
	}
	highLoad := cctx
	highLoad.Load = e3.LoadCPULoad
	highLoad.EagerAllowed = false
	if _, _, got, _ := ctrlFix.SelectAction(highLoad); got != ActionASROnly {
		t.Fatalf("default FallbackBestFixed under high load must downgrade SilentRender->ASROnly, got %s", got)
	}
	privOff := cctx
	privOff.PrivacySafe = false
	if _, _, got, _ := ctrlFix.SelectAction(privOff); got != ActionDefer {
		t.Fatalf("default FallbackBestFixed with privacy_safe=false must return Defer, got %s", got)
	}

	// Explicit opt-in enables learning cleanly.
	ctrlS0.SetLearningEnabled(true)
	if !ctrlS0.LearningEnabled() {
		t.Fatalf("expected SetLearningEnabled(true) to enable learning")
	}
	if err := ctrlS0.ObserveOutcome(reg, TurnOutcome{
		SessionID: "sess-default",
		TurnID:    "t-2",
		Finalized: true,
		Action:    ActionPlan,
		LatencyMS: 450,
		ComputeMS: 350,
	}); err != nil {
		t.Fatalf("ObserveOutcome after SetLearningEnabled(true): %v", err)
	}
	if ctrlS0.ObservedTurnCount() != 1 {
		t.Fatalf("expected 1 observed turn after SetLearningEnabled(true), got %d", ctrlS0.ObservedTurnCount())
	}
}
