package e3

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
	"github.com/WillBeebe/catena-labs/cogitamus/ada/runtime/e3/internal/e3policy"
)

func TestFari5E3PolicyPinsAndMetadata(t *testing.T) {
	const (
		wantSourceDigest    = "26219ee30d199c2855e2bac379a20bf573a1c0ccbbdb4cb791a44cc0e55543b4"
		wantInterfaceDigest = "30b8788c9b427126e5c21cbabc7e1c45cd994501c840604d8085ae06447467bf"
		wantPlanDigest      = "ecfba597f13631ea03495d98d0069f24b294999f5944cc07cdacf534c9d32cfb"
		wantGeneratedSHA256 = "ee087fbca2a497249ae0b011043f98d9bc086832d05351a8aa9659d95816e00c"
	)

	if e3policy.FariABI != "fari.application/1" {
		t.Fatalf("e3policy.FariABI = %q, want %q", e3policy.FariABI, "fari.application/1")
	}
	if e3policy.FariEdition != "fari 5" {
		t.Fatalf("e3policy.FariEdition = %q, want %q", e3policy.FariEdition, "fari 5")
	}
	if e3policy.FariModule != "e3policy" {
		t.Fatalf("e3policy.FariModule = %q, want %q", e3policy.FariModule, "e3policy")
	}
	if e3policy.FariTarget != "go_lib" {
		t.Fatalf("e3policy.FariTarget = %q, want %q", e3policy.FariTarget, "go_lib")
	}
	if e3policy.FariSchemaVersion != "1" {
		t.Fatalf("e3policy.FariSchemaVersion = %q, want %q", e3policy.FariSchemaVersion, "1")
	}
	if e3policy.FariCompilerProfile != "ada_runtime_e3_policy" {
		t.Fatalf("e3policy.FariCompilerProfile = %q, want %q", e3policy.FariCompilerProfile, "ada_runtime_e3_policy")
	}

	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	diskHex := hex.EncodeToString(sum[:])

	if PolicySourceSHA256() != diskHex || e3policy.FariSourceDigest != diskHex {
		t.Fatalf("source digest mismatch: wrapper=%s gen=%s disk=%s", PolicySourceSHA256(), e3policy.FariSourceDigest, diskHex)
	}
	if e3policy.FariSourceDigest != wantSourceDigest {
		t.Fatalf("e3policy.FariSourceDigest = %s, want pinned %s", e3policy.FariSourceDigest, wantSourceDigest)
	}
	if e3policy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("e3policy.FariInterfaceDigest = %s, want pinned %s", e3policy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if e3policy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("e3policy.FariPlanDigest = %s, want pinned %s", e3policy.FariPlanDigest, wantPlanDigest)
	}

	checkedIn, err := os.ReadFile("internal/e3policy/policy_gen.go")
	if err != nil {
		t.Fatalf("read internal/e3policy/policy_gen.go: %v", err)
	}
	genSum := sha256.Sum256(checkedIn)
	if genHex := hex.EncodeToString(genSum[:]); genHex != wantGeneratedSHA256 {
		t.Fatalf("internal/e3policy/policy_gen.go SHA-256 = %s, want pinned %s (run go generate ./cogitamus/ada/runtime/e3/...)", genHex, wantGeneratedSHA256)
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
		cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "e3policy", "-o", "-", "policy.fari")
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
		t.Fatalf("internal/e3policy/policy_gen.go drifted from pinned module faric output (re-run go generate ./cogitamus/ada/runtime/e3/...)")
	}
}

func TestFari5E3PolicyBoundaryAndRandomizedParity(t *testing.T) {
	bools := []bool{false, true}

	// Exhaustive 64-case parity comparing TrySelectNextTask, SelectNextTask, and selectNextTaskRef.
	for _, capReady := range bools {
		for _, canReady := range bools {
			for _, audUrgent := range bools {
				for _, planReady := range bools {
					for _, uiReady := range bools {
						for _, loadHigh := range bools {
							want := selectNextTaskRef(capReady, canReady, audUrgent, planReady, uiReady, loadHigh)
							got := SelectNextTask(capReady, canReady, audUrgent, planReady, uiReady, loadHigh)
							if got != want {
								t.Fatalf("SelectNextTask(%t,%t,%t,%t,%t,%t)=%s want %s",
									capReady, canReady, audUrgent, planReady, uiReady, loadHigh, got, want)
							}
							ch, err := e3policy.TrySelectNextTask(capReady, canReady, audUrgent, planReady, uiReady, loadHigh)
							if err != nil || ch.Tag == "" {
								t.Fatalf("TrySelectNextTask error=%v ch=%+v", err, ch)
							}
						}
					}
				}
			}
		}
	}

	// Boundary & out-of-range parity for AdmitQueueItem and generated TryAdmitQueueItem.
	depths := []int{math.MinInt, -1, 0, 1, 2, 999_999_999, 1_000_000_000, 1_000_000_001, math.MaxInt}
	caps := []int{math.MinInt, -1, 0, 1, 2, 1_000_000_000, 1_000_000_001}
	for _, d := range depths {
		for _, c := range caps {
			for _, isCap := range bools {
				for _, underLoad := range bools {
					for _, isEager := range bools {
						want := admitQueueItemRef(d, c, isCap, underLoad, isEager)
						got := AdmitQueueItem(d, c, isCap, underLoad, isEager)
						if got != want {
							t.Fatalf("AdmitQueueItem(%d,%d,%t,%t,%t)=%t want %t",
								d, c, isCap, underLoad, isEager, got, want)
						}
						if d >= 0 && c >= 0 {
							f5Got, err := e3policy.TryAdmitQueueItem(uint64(d), uint64(c), isCap, underLoad, isEager)
							if err != nil || f5Got != want {
								t.Fatalf("TryAdmitQueueItem(%d,%d)=(%t,%v) want (%t,nil)", d, c, f5Got, err, want)
							}
						}
					}
				}
			}
		}
	}

	// Deterministic randomized parity across 2,000 generated inputs.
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
		c1, c2, c3, c4, c5, c6 := rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1
		if got, want := SelectNextTask(c1, c2, c3, c4, c5, c6), selectNextTaskRef(c1, c2, c3, c4, c5, c6); got != want {
			t.Fatalf("rand[%d] SelectNextTask=%s want %s", i, got, want)
		}
		qd, qc := randCount(), randCount()
		isCap, underLoad, isEager := rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1
		wantAdmit := admitQueueItemRef(qd, qc, isCap, underLoad, isEager)
		if got := AdmitQueueItem(qd, qc, isCap, underLoad, isEager); got != wantAdmit {
			t.Fatalf("rand[%d] AdmitQueueItem(%d,%d,%t,%t,%t)=%t want %t", i, qd, qc, isCap, underLoad, isEager, got, wantAdmit)
		}
		if qd >= 0 && qc >= 0 {
			if got, err := e3policy.TryAdmitQueueItem(uint64(qd), uint64(qc), isCap, underLoad, isEager); err != nil || got != wantAdmit {
				t.Fatalf("rand[%d] TryAdmitQueueItem=(%t,%v) want (%t,nil)", i, got, err, wantAdmit)
			}
		}
	}
}

func TestFari5PreMigrationE3SavedCorpusParity(t *testing.T) {
	const wantFari4SHA256 = "31414fdf522a41520ec93f2389793c94f087dbe95055cfc65a58c4ad021b72ff"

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

	assertFileSHA256("../../results/E3/run-001/manifest.json", "0615d6c722468dc2e600bcfe041e2c95c8f6c4b446d0eb23125fe6df483cd0ee")
	assertFileSHA256("../../results/E3/run-001/summary.json", "a5c637cb2eb5b3f5f1f8afcadcedd6751aacb6ba6c05cc5fe6920ba6dd149cf7")
	assertFileSHA256("../../results/E3/run-001/rows.jsonl", "8792ef6ac969295f617df8a7b7481f164c12011ff841a0dd3ed451c6190d8d2e")

	oldE3, err := replay.ReadArtifactDir("../../results/E3/run-001")
	if err != nil {
		t.Fatalf("read ../../results/E3/run-001: %v", err)
	}
	var e3Meta struct {
		PolicySHA256 string `json:"policy_sha256"`
	}
	if err := json.Unmarshal(oldE3.Manifest.FrozenManifest, &e3Meta); err != nil || e3Meta.PolicySHA256 != wantFari4SHA256 {
		t.Fatalf("E3 saved artifact policy_sha256 = %q (err=%v), want Fari 4 %s", e3Meta.PolicySHA256, err, wantFari4SHA256)
	}

	_, newE3, err := RunE3(7107, "fari5-parity-e3")
	if err != nil {
		t.Fatalf("RunE3(7107): %v", err)
	}

	oldS, newS := oldE3.Summary, newE3.Summary
	if oldS.Decision != newS.Decision || oldS.ControlArm != newS.ControlArm || oldS.ChosenArm != newS.ChosenArm || oldS.ChosenReason != newS.ChosenReason {
		t.Fatalf("E3 summary verdict mismatch: old=(%s,%s,%s) new=(%s,%s,%s)",
			oldS.Decision, oldS.ControlArm, oldS.ChosenArm, newS.Decision, newS.ControlArm, newS.ChosenArm)
	}
	if !slices.Equal(oldS.NextEligibleIDs, newS.NextEligibleIDs) || oldS.Safety != newS.Safety {
		t.Fatalf("E3 next/safety mismatch: old=(%v,%+v) new=(%v,%+v)",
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
		t.Fatalf("E3 Gate mismatch: old=%+v new=%+v", oldS.Gate, newS.Gate)
	}
	if len(oldS.Arms) != len(newS.Arms) {
		t.Fatalf("E3 Arms len = %d, want %d", len(newS.Arms), len(oldS.Arms))
	}
	for armName, oldArm := range oldS.Arms {
		newArm, ok := newS.Arms[armName]
		if !ok {
			t.Fatalf("E3 missing arm %q", armName)
		}
		if oldArm.AttemptedCount != newArm.AttemptedCount ||
			oldArm.ValidCount != newArm.ValidCount ||
			oldArm.FailureCount != newArm.FailureCount ||
			oldArm.AudibleGaps != newArm.AudibleGaps ||
			oldArm.CutoffCount != newArm.CutoffCount {
			t.Fatalf("E3 arm %q mismatch: old=%+v new=%+v", armName, oldArm, newArm)
		}
	}
	if len(oldE3.Rows) != len(newE3.Rows) {
		t.Fatalf("E3 rows len = %d, want %d", len(newE3.Rows), len(oldE3.Rows))
	}
	for i := range oldE3.Rows {
		o, n := oldE3.Rows[i], newE3.Rows[i]
		if o.TrialID != n.TrialID ||
			o.Arm != n.Arm ||
			o.ClipID != n.ClipID ||
			o.Category != n.Category ||
			o.FinalDisposition != n.FinalDisposition ||
			o.CorrectnessLabel != n.CorrectnessLabel ||
			o.SafetyViolation != n.SafetyViolation ||
			o.GapCount != n.GapCount ||
			o.CutoffCount != n.CutoffCount ||
			!slices.Equal(o.EventSequence, n.EventSequence) {
			t.Fatalf("E3 row[%d] (%s) drift: old=(%s,%s,%s,%v) new=(%s,%s,%s,%v)",
				i, o.TrialID,
				o.FinalDisposition, o.CorrectnessLabel, o.SafetyViolation, o.EventSequence,
				n.FinalDisposition, n.CorrectnessLabel, n.SafetyViolation, n.EventSequence)
		}
	}
}
