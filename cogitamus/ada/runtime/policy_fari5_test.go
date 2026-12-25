package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/runtime/internal/rtpolicy"
)

func TestFari5RuntimePolicyPinsAndMetadata(t *testing.T) {
	const (
		wantSourceDigest    = "8f986f3def558e96314913f69ae01349c9d8c517358644ca845bf6527bfb8851"
		wantInterfaceDigest = "57f44f7c677737157ae75c4623a031dcb607e37559f6c832fbce52a7fa887e2f"
		wantPlanDigest      = "428cd2ad97b45e81b9c9ff255686afa290ede38e8f47af85ea07caf87f456af2"
		wantGeneratedSHA256 = "082e4d180c68e246e6b36657d988c7d96514daed4f63bbffd021936d99bcd695"
	)

	if rtpolicy.FariABI != "fari.application/1" {
		t.Fatalf("rtpolicy.FariABI = %q, want %q", rtpolicy.FariABI, "fari.application/1")
	}
	if rtpolicy.FariEdition != "fari 5" {
		t.Fatalf("rtpolicy.FariEdition = %q, want %q", rtpolicy.FariEdition, "fari 5")
	}
	if rtpolicy.FariModule != "rtpolicy" {
		t.Fatalf("rtpolicy.FariModule = %q, want %q", rtpolicy.FariModule, "rtpolicy")
	}
	if rtpolicy.FariTarget != "go_lib" {
		t.Fatalf("rtpolicy.FariTarget = %q, want %q", rtpolicy.FariTarget, "go_lib")
	}
	if rtpolicy.FariSchemaVersion != "1" {
		t.Fatalf("rtpolicy.FariSchemaVersion = %q, want %q", rtpolicy.FariSchemaVersion, "1")
	}
	if rtpolicy.FariCompilerProfile != "ada_runtime_policy" {
		t.Fatalf("rtpolicy.FariCompilerProfile = %q, want %q", rtpolicy.FariCompilerProfile, "ada_runtime_policy")
	}

	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	diskHex := hex.EncodeToString(sum[:])

	if PolicySourceSHA256() != diskHex || rtpolicy.FariSourceDigest != diskHex {
		t.Fatalf("source digest mismatch: wrapper=%s gen=%s disk=%s", PolicySourceSHA256(), rtpolicy.FariSourceDigest, diskHex)
	}
	if rtpolicy.FariSourceDigest != wantSourceDigest {
		t.Fatalf("rtpolicy.FariSourceDigest = %s, want pinned %s", rtpolicy.FariSourceDigest, wantSourceDigest)
	}
	if rtpolicy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("rtpolicy.FariInterfaceDigest = %s, want pinned %s", rtpolicy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if rtpolicy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("rtpolicy.FariPlanDigest = %s, want pinned %s", rtpolicy.FariPlanDigest, wantPlanDigest)
	}

	// Enforce exact checked-in generated file SHA-256 and deterministic module-pinned compilation.
	checkedIn, err := os.ReadFile("internal/rtpolicy/policy_gen.go")
	if err != nil {
		t.Fatalf("read internal/rtpolicy/policy_gen.go: %v", err)
	}
	genSum := sha256.Sum256(checkedIn)
	if genHex := hex.EncodeToString(genSum[:]); genHex != wantGeneratedSHA256 {
		t.Fatalf("internal/rtpolicy/policy_gen.go SHA-256 = %s, want pinned %s (run go generate ./cogitamus/ada/runtime/...)", genHex, wantGeneratedSHA256)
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
		cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "rtpolicy", "-o", "-", "policy.fari")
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
		t.Fatalf("internal/rtpolicy/policy_gen.go drifted from pinned module faric output (re-run go generate ./cogitamus/ada/runtime/...)")
	}
}

func TestFari5RuntimePolicyBoundaryAndRandomizedParity(t *testing.T) {
	bools := []bool{false, true}
	boundaryCounts := []int{math.MinInt, -1, 0, 1, 2, 999_999_999, 1_000_000_000, 1_000_000_001, math.MaxInt}

	// Exhaustive boolean + boundary matrix for admit_speculative_job (wrapper & raw Fari 5 Try*).
	for _, specEnabled := range bools {
		for _, finalWaiting := range bools {
			for _, slotUncertain := range bools {
				for _, reclaimPending := range bools {
					for _, slotBusy := range bools {
						for _, depth := range boundaryCounts {
							for _, limit := range []int{-1, 0, 1, 2, 1_000_000_000, 1_000_000_001} {
								got := AdmitSpeculativeJob(specEnabled, finalWaiting, depth, limit, slotUncertain, reclaimPending, slotBusy)
								want := admitSpeculativeJobRef(specEnabled, finalWaiting, depth, limit, slotUncertain, reclaimPending, slotBusy)
								if got != want {
									t.Fatalf("AdmitSpeculativeJob(%v,%v,%d,%d,%v,%v,%v)=%v want %v",
										specEnabled, finalWaiting, depth, limit, slotUncertain, reclaimPending, slotBusy, got, want)
								}
								if depth >= 0 && limit >= 0 {
									f5Got, err := rtpolicy.TryAdmitSpeculativeJob(specEnabled, finalWaiting, uint64(depth), uint64(limit), slotUncertain, reclaimPending, slotBusy)
									if err != nil || f5Got != want {
										t.Fatalf("TryAdmitSpeculativeJob(%d,%d)=(%v,%v) want (%v,nil)", depth, limit, f5Got, err, want)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// Direct generated Fari 5 ceiling rejection (without Go pre-clamp).
	if ok, err := rtpolicy.TryAdmitSpeculativeJob(true, false, 1_000_000_001, 1_000_000_002, false, false, false); err != nil || ok {
		t.Fatalf("expected Fari 5 in_count_range to fail closed above 1e9, got ok=%v err=%v", ok, err)
	}
	if ok, err := rtpolicy.TryAdmitSpeculativeJob(true, false, 0, 1_000_000_001, false, false, false); err != nil || ok {
		t.Fatalf("expected Fari 5 in_count_range to reject limit > 1e9, got ok=%v err=%v", ok, err)
	}

	// Exhaustive should_skip_preview & should_request_full_wav_once on Try* and wrappers.
	for _, fw := range bools {
		for _, cu := range bools {
			for _, rp := range bools {
				want := shouldSkipPreviewRef(fw, cu, rp)
				if got := ShouldSkipPreview(fw, cu, rp); got != want {
					t.Fatalf("ShouldSkipPreview(%v,%v,%v)=%v want %v", fw, cu, rp, got, want)
				}
				if got, err := rtpolicy.TryShouldSkipPreview(fw, cu, rp); err != nil || got != want {
					t.Fatalf("TryShouldSkipPreview(%v,%v,%v)=(%v,%v) want (%v,nil)", fw, cu, rp, got, err, want)
				}
			}
		}
	}
	for _, reuse := range bools {
		for _, requested := range bools {
			want := shouldRequestFullWAVOnceRef(reuse, requested)
			if got := ShouldRequestFullWAVOnce(reuse, requested); got != want {
				t.Fatalf("ShouldRequestFullWAVOnce(%v,%v)=%v want %v", reuse, requested, got, want)
			}
			if got, err := rtpolicy.TryShouldRequestFullWavOnce(reuse, requested); err != nil || got != want {
				t.Fatalf("TryShouldRequestFullWavOnce(%v,%v)=(%v,%v) want (%v,nil)", reuse, requested, got, err, want)
			}
		}
	}

	// Exhaustive decide_audio_reuse boundaries & direct TryDecideAudioReuse ceiling check.
	for _, prefixOK := range bools {
		for _, wavExact := range bools {
			for _, resOK := range bools {
				for _, wavValid := range bools {
					for _, missing := range []int{math.MinInt, -1, 0, 1, 1_000_000_000, 1_000_000_001} {
						for _, trunc := range []int{-1, 0, 1, 1_000_000_001} {
							got := DecideAudioReuse(prefixOK, wavExact, missing, trunc, resOK, wavValid)
							want := decideAudioReuseRef(prefixOK, wavExact, missing, trunc, resOK, wavValid)
							if got != want {
								t.Fatalf("DecideAudioReuse(%v,%v,%d,%d,%v,%v)=%v want %v",
									prefixOK, wavExact, missing, trunc, resOK, wavValid, got, want)
							}
							if missing >= 0 && trunc >= 0 {
								f5Got, err := rtpolicy.TryDecideAudioReuse(prefixOK, wavExact, uint64(missing), uint64(trunc), resOK, wavValid)
								if err != nil || f5Got != want {
									t.Fatalf("TryDecideAudioReuse(%d,%d)=(%v,%v) want (%v,nil)", missing, trunc, f5Got, err, want)
								}
							}
						}
					}
				}
			}
		}
	}

	// Deterministic randomized parity across 2,000 generated cases (including negative/valid/overflow values).
	rng := rand.New(rand.NewSource(7107))
	randCount := func() int {
		switch rng.Intn(5) {
		case 0:
			return -1 - rng.Intn(100)
		case 1:
			return rng.Intn(8)
		case 2:
			return 1_000_000_000 - rng.Intn(3)
		case 3:
			return 1_000_000_001 + rng.Intn(100)
		default:
			return rng.Intn(1_000_000_002)
		}
	}
	for i := 0; i < 2000; i++ {
		se, fw, su, rp, sb := rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1
		qd, ql := randCount(), randCount()
		wantAdmit := admitSpeculativeJobRef(se, fw, qd, ql, su, rp, sb)
		if got := AdmitSpeculativeJob(se, fw, qd, ql, su, rp, sb); got != wantAdmit {
			t.Fatalf("rand[%d] AdmitSpeculativeJob(%v,%v,%d,%d,%v,%v,%v)=%v want %v", i, se, fw, qd, ql, su, rp, sb, got, wantAdmit)
		}
		if qd >= 0 && ql >= 0 {
			if got, err := rtpolicy.TryAdmitSpeculativeJob(se, fw, uint64(qd), uint64(ql), su, rp, sb); err != nil || got != wantAdmit {
				t.Fatalf("rand[%d] TryAdmitSpeculativeJob=(%v,%v) want (%v,nil)", i, got, err, wantAdmit)
			}
		}

		pm, wm, rc, wv := rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1
		mc, tc := randCount(), randCount()
		wantReuse := decideAudioReuseRef(pm, wm, mc, tc, rc, wv)
		if got := DecideAudioReuse(pm, wm, mc, tc, rc, wv); got != wantReuse {
			t.Fatalf("rand[%d] DecideAudioReuse(%v,%v,%d,%d,%v,%v)=%v want %v", i, pm, wm, mc, tc, rc, wv, got, wantReuse)
		}
		if mc >= 0 && tc >= 0 {
			if got, err := rtpolicy.TryDecideAudioReuse(pm, wm, uint64(mc), uint64(tc), rc, wv); err != nil || got != wantReuse {
				t.Fatalf("rand[%d] TryDecideAudioReuse=(%v,%v) want (%v,nil)", i, got, err, wantReuse)
			}
		}
	}
}

func TestFari5PreMigrationE1AndE2SavedCorpusParity(t *testing.T) {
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

	assertSummaryAndRows := func(label string, oldS, newS replay.ExperimentSummary, oldRows, newRows []replay.TrialRow) {
		t.Helper()
		if oldS.Decision != newS.Decision || oldS.ControlArm != newS.ControlArm || oldS.ChosenArm != newS.ChosenArm || oldS.ChosenReason != newS.ChosenReason {
			t.Fatalf("%s summary verdict mismatch: old=(%s,%s,%s,%s) new=(%s,%s,%s,%s)",
				label, oldS.Decision, oldS.ControlArm, oldS.ChosenArm, oldS.ChosenReason,
				newS.Decision, newS.ControlArm, newS.ChosenArm, newS.ChosenReason)
		}
		if !slices.Equal(oldS.NextEligibleIDs, newS.NextEligibleIDs) || oldS.Safety != newS.Safety {
			t.Fatalf("%s next/safety mismatch: old=(%v,%+v) new=(%v,%+v)",
				label, oldS.NextEligibleIDs, oldS.Safety, newS.NextEligibleIDs, newS.Safety)
		}
		if oldS.Gate == nil || newS.Gate == nil ||
			oldS.Gate.Passed != newS.Gate.Passed ||
			oldS.Gate.Decision != newS.Gate.Decision ||
			oldS.Gate.SafetyPassed != newS.Gate.SafetyPassed ||
			oldS.Gate.ReliabilityPassed != newS.Gate.ReliabilityPassed ||
			oldS.Gate.SpeedPassed != newS.Gate.SpeedPassed ||
			oldS.Gate.TailPassed != newS.Gate.TailPassed ||
			oldS.Gate.WorkloadPassed != newS.Gate.WorkloadPassed {
			t.Fatalf("%s Gate mismatch: old=%+v new=%+v", label, oldS.Gate, newS.Gate)
		}
		if len(oldS.Arms) != len(newS.Arms) {
			t.Fatalf("%s Arms len = %d, want %d", label, len(newS.Arms), len(oldS.Arms))
		}
		for armName, oldArm := range oldS.Arms {
			newArm, ok := newS.Arms[armName]
			if !ok {
				t.Fatalf("%s missing arm %q", label, armName)
			}
			if oldArm.AttemptedCount != newArm.AttemptedCount ||
				oldArm.ValidCount != newArm.ValidCount ||
				oldArm.FailureCount != newArm.FailureCount ||
				oldArm.AudibleGaps != newArm.AudibleGaps ||
				oldArm.CutoffCount != newArm.CutoffCount ||
				oldArm.DiscardedASRMS != newArm.DiscardedASRMS ||
				oldArm.DiscardedQwenMS != newArm.DiscardedQwenMS ||
				oldArm.InputBytes != newArm.InputBytes {
				t.Fatalf("%s arm %q mismatch: old=%+v new=%+v", label, armName, oldArm, newArm)
			}
		}
		if len(oldRows) != len(newRows) {
			t.Fatalf("%s rows len = %d, want %d", label, len(newRows), len(oldRows))
		}
		for i := range oldRows {
			o, n := oldRows[i], newRows[i]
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
				o.InputBytes != n.InputBytes ||
				!slices.Equal(o.EventSequence, n.EventSequence) {
				t.Fatalf("%s row[%d] (%s) drift: old=(%s,%s,%s,%v) new=(%s,%s,%s,%v)",
					label, i, o.TrialID,
					o.FinalDisposition, o.CorrectnessLabel, o.SafetyViolation, o.EventSequence,
					n.FinalDisposition, n.CorrectnessLabel, n.SafetyViolation, n.EventSequence)
			}
		}
	}

	// E1 saved Fari 4 corpus (seed=7107, 224 rows).
	assertFileSHA256("../results/E1/run-001/summary.json", "293ad0c6b00cccd7577bfd18d076754a0f9da023b761a673648b859d727fc4e0")
	assertFileSHA256("../results/E1/run-001/rows.jsonl", "9dbae704299aaf6111ec4ef0eb070f027173849a0715193f7cde97132a6d8f88")
	oldE1, err := replay.ReadArtifactDir("../results/E1/run-001")
	if err != nil {
		t.Fatalf("read ../results/E1/run-001: %v", err)
	}
	_, newE1, err := RunE1(7107, "fari5-parity-e1")
	if err != nil {
		t.Fatalf("RunE1(7107): %v", err)
	}
	assertSummaryAndRows("E1", oldE1.Summary, newE1.Summary, oldE1.Rows, newE1.Rows)

	// E2 saved Fari 4 corpus (seed=7107, 240 rows).
	assertFileSHA256("../results/E2/run-001/summary.json", "5723077c88a7302465d166bcb6c985ca7e376909f94cfb8d46e6dfca97c4dfd3")
	assertFileSHA256("../results/E2/run-001/rows.jsonl", "101c48740cedb8064e98649d59a624334ed03d55e5b2e98c71653d6a0f07544f")
	oldE2, err := replay.ReadArtifactDir("../results/E2/run-001")
	if err != nil {
		t.Fatalf("read ../results/E2/run-001: %v", err)
	}
	_, newE2, err := RunE2(7107, "fari5-parity-e2")
	if err != nil {
		t.Fatalf("RunE2(7107): %v", err)
	}
	assertSummaryAndRows("E2", oldE2.Summary, newE2.Summary, oldE2.Rows, newE2.Rows)
}
