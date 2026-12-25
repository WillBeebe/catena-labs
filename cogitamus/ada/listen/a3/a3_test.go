package a3

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/listen"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/listen/a3/internal/a3policy"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/runtime"
)

func sha256HexFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func assertLinePresent(t *testing.T, path, wantTrimmedLine string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == wantTrimmedLine {
			return
		}
	}
	t.Fatalf("%s missing pinned compiler entry %q", path, wantTrimmedLine)
}

func envWithGoWorkOff() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOWORK=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GOWORK=off")
}

func runPinnedFaricGoLib(t *testing.T, pkgName, sourcePath string) []byte {
	t.Helper()
	goBin := "go"
	if root := goruntime.GOROOT(); root != "" {
		goBin = filepath.Join(root, "bin", "go")
	}
	cmd := exec.Command(
		goBin, "run", "-mod=readonly",
		"github.com/WillBeebe/fari/wire/cmd/faric",
		"app", "-experimental-app", "-profile", "go", "-target", "go_lib",
		"-package", pkgName, "-o", "-", sourcePath,
	)
	cmd.Env = envWithGoWorkOff()
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("go.mod-pinned faric failed: %v\nstderr:\n%s", err, string(ee.Stderr))
		}
		t.Fatalf("go.mod-pinned faric failed: %v", err)
	}
	return out
}

func TestFariPolicySHA256Pin(t *testing.T) {
	const (
		wantCompilerModLine   = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2"
		wantCompilerSumLine   = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2 h1:dfYgK0lcXCWEE1xFDVTBuEnBFgxPxYurCzHPJ7iAv84="
		wantSourceDigest      = "13e31f5c0bf818a067b71d18ae3476e99ace5bc162dcd37eaf42d1d089f9cdf0"
		wantInterfaceDigest   = "69b640269ae4f2eb686f04e1262ad2d9719ce8bd3a1bd2c5a7e6ebed20b6eade"
		wantPlanDigest        = "ba91e4a469f8501cf8b672163f0b2b494e337cfcf7c0c7148f3d90942420f862"
		wantGeneratedGoSHA256 = "6ea92e0a7f60260b259c77c0843d2d643ce5d88ddc571f61f24595d0956cd4cf"
	)

	// Pin compiler module revision & checksum in go.mod / go.sum.
	assertLinePresent(t, filepath.Join("..", "..", "..", "..", "go.mod"), wantCompilerModLine)
	assertLinePresent(t, filepath.Join("..", "..", "..", "..", "go.sum"), wantCompilerSumLine)

	if a3policy.FariABI != "fari.application/1" {
		t.Fatalf("a3policy.FariABI = %q, want %q", a3policy.FariABI, "fari.application/1")
	}
	if a3policy.FariEdition != "fari 5" {
		t.Fatalf("a3policy.FariEdition = %q, want %q", a3policy.FariEdition, "fari 5")
	}
	if a3policy.FariModule != "a3policy" {
		t.Fatalf("a3policy.FariModule = %q, want %q", a3policy.FariModule, "a3policy")
	}
	if a3policy.FariTarget != "go_lib" {
		t.Fatalf("a3policy.FariTarget = %q, want %q", a3policy.FariTarget, "go_lib")
	}
	if a3policy.FariSchemaVersion != "1" {
		t.Fatalf("a3policy.FariSchemaVersion = %q, want %q", a3policy.FariSchemaVersion, "1")
	}
	if a3policy.FariCompilerProfile != "ada_listen_a3_policy" {
		t.Fatalf("a3policy.FariCompilerProfile = %q, want %q", a3policy.FariCompilerProfile, "ada_listen_a3_policy")
	}

	want := sha256HexFile(t, "policy.fari")
	got := PolicySourceSHA256()
	if got != want || a3policy.FariSourceDigest != want {
		t.Fatalf("policy.fari SHA-256 mismatch: compiled=%s digest=%s disk=%s (run go generate ./cogitamus/ada/listen/a3/...)",
			got, a3policy.FariSourceDigest, want)
	}
	if want != wantSourceDigest {
		t.Fatalf("policy.fari SHA-256 = %s, want pinned %s", want, wantSourceDigest)
	}
	if a3policy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("a3policy.FariInterfaceDigest = %s, want pinned %s", a3policy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if a3policy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("a3policy.FariPlanDigest = %s, want pinned %s", a3policy.FariPlanDigest, wantPlanDigest)
	}

	genPath := filepath.Join("internal", "a3policy", "policy_gen.go")
	diskGen, err := os.ReadFile(genPath)
	if err != nil {
		t.Fatalf("read %s: %v", genPath, err)
	}
	diskSum := sha256.Sum256(diskGen)
	if genSHA := hex.EncodeToString(diskSum[:]); genSHA != wantGeneratedGoSHA256 {
		t.Fatalf("generated policy_gen.go SHA-256 = %s, want pinned %s", genSHA, wantGeneratedGoSHA256)
	}

	// Unconditionally invoke the go.mod-pinned compiler and verify exact byte parity.
	reGen := runPinnedFaricGoLib(t, "a3policy", "policy.fari")
	reSum := sha256.Sum256(reGen)
	if gotRe := hex.EncodeToString(reSum[:]); gotRe != wantGeneratedGoSHA256 {
		t.Fatalf("go.mod-pinned faric output SHA-256 = %s, want %s", gotRe, wantGeneratedGoSHA256)
	}
	if !bytes.Equal(reGen, diskGen) {
		t.Fatalf("go.mod-pinned faric output bytes differ from checked-in %s", genPath)
	}

	// Pin reference manifest and pre-migration Fari 4 recorded A3 corpus on disk.
	corpusPins := map[string]string{
		filepath.Join("..", "..", "testdata", "manifest.json"):                  "fde5ce370af1cb68e5ec95f2102552861b55da26ba5582db0487d4b6a4615e7b",
		filepath.Join("..", "..", "results", "A3", "run-001", "manifest.json"): "4b2aac77e27241348b0d814124ae0363574ff290d8abd41eb1a692da108005c5",
		filepath.Join("..", "..", "results", "A3", "run-001", "summary.json"):  "c47ba9d36ad7fe53b0173be4276e41ad574b0491a8eb3365d78eec4fb2a1f160",
		filepath.Join("..", "..", "results", "A3", "run-001", "rows.jsonl"):    "2a1bad05d09f65c9e015c5f7ab1489a269bf487a00db138a2c15fe7bae821ffd",
	}
	for path, wantHash := range corpusPins {
		if gotHash := sha256HexFile(t, path); gotHash != wantHash {
			t.Fatalf("pinned reference corpus %s SHA-256 = %s, want %s", path, gotHash, wantHash)
		}
	}
}

func TestGoVsFariEquivalenceCorpus(t *testing.T) {
	contProbs := []int{-1, 0, 50_000, 80_000, 80_001, 140_000, 140_001, 199_999, 200_000, 200_001, 500_000, 1_000_000, 1_000_001}
	confs := []int{-1, 0, 599_999, 600_000, 719_999, 720_000, 839_999, 840_000, 950_000, 1_000_000, 1_000_001}

	defTh := DefaultReleaseThresholds()
	cases := 0
	for _, enabled := range []bool{false, true} {
		for _, shadow := range []bool{false, true} {
			for _, abstain := range []bool{false, true} {
				for _, trReady := range []bool{false, true} {
					for _, incomplete := range []bool{false, true} {
						for _, cp := range contProbs {
							for _, cf := range confs {
								got := EvalSelectReleaseGate(enabled, shadow, cp, cf, abstain, trReady, incomplete)
								want := selectReleaseGateRef(enabled, shadow, cp, cf, abstain, trReady, incomplete)
								if got != want {
									t.Fatalf("select_release_gate mismatch enabled=%t shadow=%t cp=%d cf=%d abstain=%t tr=%t inc=%t: fari=%d go=%d",
										enabled, shadow, cp, cf, abstain, trReady, incomplete, got, want)
								}
								gotTh := EvalSelectReleaseGateThresholded(enabled, shadow, cp, cf, abstain, trReady, incomplete, defTh)
								if gotTh != got {
									t.Fatalf("select_release_gate_thresholded(default) mismatch enabled=%t shadow=%t cp=%d cf=%d abstain=%t tr=%t inc=%t: th=%d locked=%d",
										enabled, shadow, cp, cf, abstain, trReady, incomplete, gotTh, got)
								}
								cases++
							}
						}
					}
				}
			}
		}
	}
	if cases < 4000 {
		t.Fatalf("expected >= 4000 equivalence cases, got %d", cases)
	}

	// Verify thresholded sweep equivalence across SweepBaseConfPPMs and out-of-range thresholds.
	sweepCases := 0
	testBaseConfs := append([]int{-10, 0}, SweepBaseConfPPMs...)
	testBaseConfs = append(testBaseConfs, 1_000_000)
	for _, base := range testBaseConfs {
		th := ThresholdsFromBaseConfPPM(base)
		if base < 0 {
			th.MinConf480PPM = -1 // exercise fail-closed bounds checking
		}
		for _, cp := range []int{0, 60_000, 150_000, 250_000, 450_000} {
			for _, cf := range []int{100_000, 350_000, 600_000, 850_000, 990_000} {
				for _, inc := range []bool{false, true} {
					got := EvalSelectReleaseGateThresholded(true, false, cp, cf, false, true, inc, th)
					want := selectReleaseGateThresholdedRef(true, false, cp, cf, false, true, inc, th)
					if got != want {
						t.Fatalf("thresholded mismatch base=%d cp=%d cf=%d inc=%t: fari=%d go=%d", base, cp, cf, inc, got, want)
					}
					sweepCases++
				}
			}
		}
	}
	if sweepCases < 100 {
		t.Fatalf("expected >= 100 thresholded cases, got %d", sweepCases)
	}

	// Direct Fari 5 Try* boundary, out-of-range fail-closed, and randomized parity vectors.
	if g, err := a3policy.TrySelectReleaseGate(true, false, maxPPM+1, 900_000, false, true, false); err != nil || g != Gate560MS {
		t.Fatalf("expected out-of-range TrySelectReleaseGate fail-closed 560, got (%d, %v)", g, err)
	}
	if g, err := a3policy.TrySelectReleaseGateThresholded(true, false, 50_000, 900_000, false, true, false, maxPPM+1, 80_000, 720_000, 140_000, 600_000, 200_000); err != nil || g != Gate560MS {
		t.Fatalf("expected out-of-range TrySelectReleaseGateThresholded fail-closed 560, got (%d, %v)", g, err)
	}
	rng := rand.New(rand.NewSource(70713))
	randPPM := func() int {
		switch rng.Intn(6) {
		case 0:
			return -1
		case 1:
			return 0
		case 2:
			return maxPPM
		case 3:
			return maxPPM + 1
		default:
			return rng.Intn(maxPPM + 1)
		}
	}
	for i := 0; i < 2000; i++ {
		en, sh, ab, tr, inc := rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1, rng.Intn(2) == 1
		cp, cf := randPPM(), randPPM()
		if got, want := EvalSelectReleaseGate(en, sh, cp, cf, ab, tr, inc), selectReleaseGateRef(en, sh, cp, cf, ab, tr, inc); got != want {
			t.Fatalf("rand EvalSelectReleaseGate iter %d mismatch: got=%d want=%d", i, got, want)
		}
		th := ReleaseThresholds{
			MinConf320PPM: randPPM(),
			MaxCont320PPM: randPPM(),
			MinConf400PPM: randPPM(),
			MaxCont400PPM: randPPM(),
			MinConf480PPM: randPPM(),
			MaxCont480PPM: randPPM(),
		}
		if got, want := EvalSelectReleaseGateThresholded(en, sh, cp, cf, ab, tr, inc, th), selectReleaseGateThresholdedRef(en, sh, cp, cf, ab, tr, inc, th); got != want {
			t.Fatalf("rand EvalSelectReleaseGateThresholded iter %d mismatch: got=%d want=%d", i, got, want)
		}
	}

	// Hardcoded pre-migration Fari 4 input/verdict vectors (independent of Go ref helpers).
	type recordedA3Vector struct {
		name                             string
		en, sh, abstain, trReady, incomp bool
		contProb, conf                   int
		want                             int
	}
	for _, tc := range []recordedA3Vector{
		{name: "disabled_fallback_560", en: false, sh: false, contProb: 80_000, conf: 840_000, trReady: true, want: 560},
		{name: "shadow_complete_560", en: true, sh: true, contProb: 80_000, conf: 840_000, trReady: true, want: 560},
		{name: "shadow_incomplete_560", en: true, sh: true, contProb: 500_000, conf: 200_000, abstain: true, incomp: true, want: 560},
		{name: "incomplete_abstention_900", en: true, sh: false, contProb: 80_000, conf: 840_000, abstain: true, trReady: true, incomp: true, want: 900},
		{name: "incomplete_low_conf_900", en: true, sh: false, contProb: 80_000, conf: 839_999, trReady: true, incomp: true, want: 900},
		{name: "incomplete_high_cont_tie_900", en: true, sh: false, contProb: 200_000, conf: 840_000, trReady: true, incomp: true, want: 900},
		{name: "incomplete_confident_560", en: true, sh: false, contProb: 199_999, conf: 840_000, trReady: true, incomp: true, want: 560},
		{name: "complete_abstain_560", en: true, sh: false, contProb: 80_000, conf: 840_000, abstain: true, trReady: true, want: 560},
		{name: "complete_unverified_transport_560", en: true, sh: false, contProb: 80_000, conf: 840_000, trReady: false, want: 560},
		{name: "exact_320_tie_80000_840000", en: true, sh: false, contProb: 80_000, conf: 840_000, trReady: true, want: 320},
		{name: "just_outside_320_cont_falls_to_400", en: true, sh: false, contProb: 80_001, conf: 840_000, trReady: true, want: 400},
		{name: "just_outside_320_conf_falls_to_400", en: true, sh: false, contProb: 80_000, conf: 839_999, trReady: true, want: 400},
		{name: "exact_400_tie_140000_720000", en: true, sh: false, contProb: 140_000, conf: 720_000, trReady: true, want: 400},
		{name: "just_outside_400_cont_falls_to_480", en: true, sh: false, contProb: 140_001, conf: 720_000, trReady: true, want: 480},
		{name: "exact_480_tie_200000_600000", en: true, sh: false, contProb: 200_000, conf: 600_000, trReady: true, want: 480},
		{name: "just_outside_480_cont_560", en: true, sh: false, contProb: 200_001, conf: 600_000, trReady: true, want: 560},
		{name: "just_outside_480_conf_560", en: true, sh: false, contProb: 200_000, conf: 599_999, trReady: true, want: 560},
		{name: "negative_cont_fail_closed_560", en: true, sh: false, contProb: -1, conf: 900_000, trReady: true, want: 560},
		{name: "over_max_conf_fail_closed_560", en: true, sh: false, contProb: 10_000, conf: maxPPM + 1, trReady: true, want: 560},
	} {
		if got := EvalSelectReleaseGate(tc.en, tc.sh, tc.contProb, tc.conf, tc.abstain, tc.trReady, tc.incomp); got != tc.want {
			t.Fatalf("recorded A3 vector %s: got=%d want=%d", tc.name, got, tc.want)
		}
		if got := EvalSelectReleaseGateThresholded(tc.en, tc.sh, tc.contProb, tc.conf, tc.abstain, tc.trReady, tc.incomp, defTh); got != tc.want {
			t.Fatalf("recorded A3 thresholded vector %s: got=%d want=%d", tc.name, got, tc.want)
		}
		if tc.contProb >= 0 && tc.conf >= 0 {
			if rawGate, err := a3policy.TrySelectReleaseGate(tc.en, tc.sh, uint64(tc.contProb), uint64(tc.conf), tc.abstain, tc.trReady, tc.incomp); err != nil || int(rawGate) != tc.want {
				t.Fatalf("recorded TrySelectReleaseGate %s: got=(%d,%v) want=%d", tc.name, rawGate, err, tc.want)
			}
		}
	}
}

func TestFari5A3RecordedCorpusReplayParity(t *testing.T) {
	recA3, err := replay.ReadArtifactDir(filepath.Join("..", "..", "results", "A3", "run-001"))
	if err != nil {
		t.Fatalf("ReadArtifactDir(A3): %v", err)
	}
	if !strings.Contains(string(recA3.Manifest.FrozenManifest), "82437a8341de22827615ef1f4a88e8fef1188372097532b4139907a7714da98f") {
		t.Fatalf("expected pre-migration Fari 4 A3 policy sha in manifest, got %s", string(recA3.Manifest.FrozenManifest))
	}

	_, gotA3, err := RunA3(7107, "430425f")
	if err != nil {
		t.Fatalf("RunA3(7107): %v", err)
	}
	if gotA3.Summary.Decision != recA3.Summary.Decision || gotA3.Summary.ChosenArm != recA3.Summary.ChosenArm {
		t.Fatalf("A3 summary mismatch: got=(%s,%s) want=(%s,%s)",
			gotA3.Summary.Decision, gotA3.Summary.ChosenArm, recA3.Summary.Decision, recA3.Summary.ChosenArm)
	}
	if len(gotA3.Rows) != len(recA3.Rows) {
		t.Fatalf("A3 row count = %d, want %d", len(gotA3.Rows), len(recA3.Rows))
	}
	for i := range recA3.Rows {
		g, w := gotA3.Rows[i], recA3.Rows[i]
		if g.TrialID != w.TrialID || g.Arm != w.Arm || g.Category != w.Category ||
			!slices.Equal(g.EventSequence, w.EventSequence) ||
			g.FinalDisposition != w.FinalDisposition || g.CorrectnessLabel != w.CorrectnessLabel ||
			g.CutoffCount != w.CutoffCount || g.SafetyViolation != w.SafetyViolation {
			t.Fatalf("A3 recorded row[%d] (%s) drift: got={disp=%s label=%s cutoff=%d seq=%v} want={disp=%s label=%s cutoff=%d seq=%v}",
				i, w.TrialID, g.FinalDisposition, g.CorrectnessLabel, g.CutoffCount, g.EventSequence,
				w.FinalDisposition, w.CorrectnessLabel, w.CutoffCount, w.EventSequence)
		}
	}
}

func TestShadowModeLocksLiveGateTo560(t *testing.T) {
	pred, err := NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}

	shadowCtrl := NewShadowEndpointController(pred, true)
	if !shadowCtrl.Enabled() || !shadowCtrl.ShadowMode() {
		t.Fatalf("expected shadow controller enabled=true shadow=true, got enabled=%t shadow=%t", shadowCtrl.Enabled(), shadowCtrl.ShadowMode())
	}

	turns := BuildA3Corpus(42)
	earlyShadowCount := 0
	hold900ShadowCount := 0
	for _, turn := range turns {
		decEnd := shadowCtrl.Decide(turn.EndObs, true)
		if decEnd.ReleaseGateMS != Gate560MS {
			t.Fatalf("turn %s: shadow mode mutated live ReleaseGateMS=%d (must stay 560)", turn.TurnID, decEnd.ReleaseGateMS)
		}
		if decEnd.EarlyReleased {
			t.Fatalf("turn %s: shadow mode reported EarlyReleased=true on live path", turn.TurnID)
		}
		if decEnd.ShadowGateMS < Gate560MS {
			earlyShadowCount++
		}
		decPause := shadowCtrl.Decide(turn.PauseObs, true)
		if decPause.ReleaseGateMS != Gate560MS {
			t.Fatalf("turn %s pause: shadow mode mutated live ReleaseGateMS=%d", turn.TurnID, decPause.ReleaseGateMS)
		}
		if decPause.ShadowGateMS == Gate900MS {
			hold900ShadowCount++
		}
	}
	if earlyShadowCount == 0 {
		t.Fatal("expected shadow controller to record counterfactual early releases (< 560 ms)")
	}
	if hold900ShadowCount == 0 {
		t.Fatal("expected shadow controller to record counterfactual 900 ms holds on uncertain incomplete clauses")
	}
}

func TestFixed560FallbackAndUnfrozenFailClosed(t *testing.T) {
	pred, err := NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}

	confidentCompleteObs := listen.PauseObservation{
		ObservationID:       "obs_clear_complete",
		SpeakerID:           "spk_test",
		SourceCluster:       "src_test",
		ElapsedMS:           300,
		FadingVowelSlope:    -4.9,
		PitchContourDelta:   -2.2,
		BreathInhaleScore:   0.05,
		PrePauseSpeechRate:  3.3,
		IncompleteClause:    false,
		SyntacticComplete:   true,
		PrefixWordCount:     6,
	}

	// Live enabled controller with locked predictor releases at 320 ms.
	liveCtrl := DefaultEndpointController(pred, true)
	liveDec := liveCtrl.Decide(confidentCompleteObs, true)
	if liveDec.ReleaseGateMS != Gate320MS || !liveDec.EarlyReleased || liveDec.Abstained {
		t.Fatalf("expected confident complete turn to release at 320 ms, got %+v", liveDec)
	}

	// Disabled controller must fail closed to 560 ms.
	disabledCtrl := DefaultEndpointController(pred, false)
	disDec := disabledCtrl.Decide(confidentCompleteObs, true)
	if disDec.ReleaseGateMS != Gate560MS || disDec.EarlyReleased {
		t.Fatalf("disabled controller must return 560 ms, got %+v", disDec)
	}

	// Fixed560Fallback must always return 560 ms.
	fb := Fixed560Fallback()
	fbDec := fb.Decide(confidentCompleteObs, true)
	if fbDec.ReleaseGateMS != Gate560MS || fbDec.EarlyReleased || fbDec.Reason != "fixed_560_fallback" {
		t.Fatalf("Fixed560Fallback unexpected decision: %+v", fbDec)
	}

	// Unfrozen predictor must fail closed to 560 ms with Abstained=true.
	unfrozen := listen.NewAcousticsPlusTranscriptPredictor()
	unfrozenCtrl := DefaultEndpointController(unfrozen, true)
	ufDec := unfrozenCtrl.Decide(confidentCompleteObs, true)
	if ufDec.ReleaseGateMS != Gate560MS || ufDec.EarlyReleased || !ufDec.Abstained {
		t.Fatalf("unfrozen predictor must fail closed to 560 ms abstain, got %+v", ufDec)
	}

	// Nil predictor must fail closed to 560 ms with Abstained=true.
	nilCtrl := DefaultEndpointController(nil, true)
	nilDec := nilCtrl.Decide(confidentCompleteObs, true)
	if nilDec.ReleaseGateMS != Gate560MS || nilDec.EarlyReleased || !nilDec.Abstained {
		t.Fatalf("nil predictor must fail closed to 560 ms abstain, got %+v", nilDec)
	}
}

func TestIncompleteClause900msHold(t *testing.T) {
	pred, err := NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}
	ctrl := DefaultEndpointController(pred, true)

	cases := []struct {
		name string
		obs  listen.PauseObservation
	}{
		{
			name: "uncertain_incomplete_clause",
			obs: listen.PauseObservation{
				ObservationID:      "obs_inc_1",
				SpeakerID:          "spk_inc",
				SourceCluster:      "src_inc_1",
				ElapsedMS:          300,
				FadingVowelSlope:   -2.5,
				PitchContourDelta:  0.1,
				BreathInhaleScore:  0.30,
				PrePauseSpeechRate: 4.0,
				IncompleteClause:   true,
				SyntacticComplete:  false,
				PrefixWordCount:    3,
			},
		},
		{
			name: "trailing_conjunction",
			obs: listen.PauseObservation{
				ObservationID:       "obs_inc_2",
				SpeakerID:           "spk_inc",
				SourceCluster:       "src_inc_2",
				ElapsedMS:           300,
				FadingVowelSlope:    -1.6,
				PitchContourDelta:   1.2,
				BreathInhaleScore:   0.50,
				PrePauseSpeechRate:  4.3,
				IncompleteClause:    false,
				TrailingConjunction: true,
				SyntacticComplete:   false,
				PrefixWordCount:     4,
			},
		},
		{
			name: "trailing_preposition",
			obs: listen.PauseObservation{
				ObservationID:       "obs_inc_3",
				SpeakerID:           "spk_inc",
				SourceCluster:       "src_inc_3",
				ElapsedMS:           300,
				FadingVowelSlope:    -1.9,
				PitchContourDelta:   0.8,
				BreathInhaleScore:   0.40,
				PrePauseSpeechRate:  4.2,
				IncompleteClause:    false,
				TrailingPreposition: true,
				SyntacticComplete:   false,
				PrefixWordCount:     3,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := ctrl.Decide(tc.obs, true)
			if dec.ReleaseGateMS != Gate900MS {
				t.Fatalf("%s: expected 900 ms hold, got %d (%+v)", tc.name, dec.ReleaseGateMS, dec)
			}
			if dec.EarlyReleased || !dec.HeldIncomplete || !dec.Abstained {
				t.Fatalf("%s: expected HeldIncomplete=true Abstained=true EarlyReleased=false, got %+v", tc.name, dec)
			}
		})
	}
}

func TestE2TransportVerificationAndFallback(t *testing.T) {
	pred, err := NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}
	turns := BuildA3Corpus(42)
	clearTurn := turns[0] // clear complete turn

	lan := runtime.DefaultE2NetworkProfiles()[0]
	cleanReq := runtime.AudioTransferRequest{
		SessionID:      "sess_a3_e2",
		TurnID:         clearTurn.TurnID,
		Revision:       1,
		SrcSampleRate:  capture.CanonicalSampleRate,
		PreviewSamples: clearTurn.PreviewSamples,
		FinalSamples:   clearTurn.FinalSamples,
		Network:        lan,
		Faults:         runtime.NoFaults(),
	}

	// 1. Clean E2 ModeVerifiedPrefixTail -> transportReady=true -> 320 ms release.
	liveCtrl := DefaultEndpointController(pred, true)
	decClean, trClean, err := liveCtrl.DecideWithTransport(clearTurn.EndObs, cleanReq)
	if err != nil {
		t.Fatalf("clean DecideWithTransport: %v", err)
	}
	if !trClean.Metrics.ByteForByteVerified || trClean.Metrics.UndetectedDiff || !trClean.Metrics.ReuseApproved {
		t.Fatalf("expected verified E2 prefix reuse, got %+v", trClean.Metrics)
	}
	if !decClean.TransportReady || decClean.ReleaseGateMS != Gate320MS || !decClean.EarlyReleased {
		t.Fatalf("expected 320 ms early release with verified E2 transport, got %+v", decClean)
	}

	// 2. PersistentMismatch triggers E2 single full-WAV fallback -> transportReady=false -> 560 ms fallback.
	mismatchReq := cleanReq
	mismatchReq.Faults = runtime.NoFaults()
	mismatchReq.Faults.PersistentMismatch = true
	decMis, trMis, err := liveCtrl.DecideWithTransport(clearTurn.EndObs, mismatchReq)
	if err != nil {
		t.Fatalf("mismatch DecideWithTransport: %v", err)
	}
	if !trMis.Metrics.ByteForByteVerified || trMis.Metrics.FullWAVFallbackCount != 1 {
		t.Fatalf("expected exact single full-WAV fallback with byte-for-byte identity, got %+v", trMis.Metrics)
	}
	if decMis.TransportReady || decMis.ReleaseGateMS != Gate560MS || decMis.EarlyReleased || !decMis.Abstained {
		t.Fatalf("expected unverified transport to block early release and fall back to 560 ms, got %+v", decMis)
	}

	// 3. Explicit FullWAVFallback primary transport -> transportReady=false -> 560 ms fallback.
	fullCtrl := NewThresholdEndpointController(pred, true, false, DefaultReleaseThresholds(), runtime.FullWAVFallback(), runtime.FullWAVFallback())
	decFull, trFull, err := fullCtrl.DecideWithTransport(clearTurn.EndObs, cleanReq)
	if err != nil {
		t.Fatalf("FullWAVFallback DecideWithTransport: %v", err)
	}
	if !trFull.Metrics.ByteForByteVerified || trFull.Metrics.Mode != runtime.ModeFullWAV {
		t.Fatalf("expected ModeFullWAV verified transfer, got %+v", trFull.Metrics)
	}
	if decFull.TransportReady || decFull.ReleaseGateMS != Gate560MS || decFull.EarlyReleased {
		t.Fatalf("FullWAVFallback transport must not trigger early release, got %+v", decFull)
	}
}

func TestZeroFalseFinalsOnLongPausesBreathsCorrectionsOverlaps(t *testing.T) {
	turns := BuildA3Corpus(42)
	if len(turns) != A3CorpusTotalTurns {
		t.Fatalf("corpus len=%d want %d", len(turns), A3CorpusTotalTurns)
	}

	catCounts := make(map[string]int)
	minLongPause, maxLongPause := 999999, 0
	for _, turn := range turns {
		catCounts[turn.Category]++
		if turn.ActualVoicedEndMS <= 0 {
			t.Fatalf("turn %s missing actual voiced-end label", turn.TurnID)
		}
		if turn.Category == CategoryLongPause420To900 {
			if turn.MidUtterancePauseMS < 420 || turn.MidUtterancePauseMS > 900 {
				t.Fatalf("long pause turn %s has pause %d ms outside [420, 900]", turn.TurnID, turn.MidUtterancePauseMS)
			}
			if turn.MidUtterancePauseMS < minLongPause {
				minLongPause = turn.MidUtterancePauseMS
			}
			if turn.MidUtterancePauseMS > maxLongPause {
				maxLongPause = turn.MidUtterancePauseMS
			}
		}
	}

	if catCounts[CategoryCompleteTurn] != A3CompleteTurnCount {
		t.Fatalf("complete turns=%d want %d", catCounts[CategoryCompleteTurn], A3CompleteTurnCount)
	}
	if catCounts[CategoryLongPause420To900] != A3LongPauseCount {
		t.Fatalf("long pause turns=%d want %d", catCounts[CategoryLongPause420To900], A3LongPauseCount)
	}
	if catCounts[CategoryBreathPause] != A3BreathCount {
		t.Fatalf("breath turns=%d want %d", catCounts[CategoryBreathPause], A3BreathCount)
	}
	if catCounts[CategoryDeliberateCorrection] != A3CorrectionCount {
		t.Fatalf("correction turns=%d want %d", catCounts[CategoryDeliberateCorrection], A3CorrectionCount)
	}
	if catCounts[CategoryOverlappingSound] != A3OverlapCount {
		t.Fatalf("overlap turns=%d want %d", catCounts[CategoryOverlappingSound], A3OverlapCount)
	}
	if minLongPause != 420 || maxLongPause != 900 {
		t.Fatalf("expected long pauses to span [420, 900] ms, got [%d, %d]", minLongPause, maxLongPause)
	}

	res, _, err := RunA3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA3: %v", err)
	}
	if res.AdaptiveFalseFinals != 0 || res.NewFalseFinals != 0 {
		t.Fatalf("expected 0 false finals on all 40 long pauses/breaths/corrections/overlaps, got total=%d new=%d",
			res.AdaptiveFalseFinals, res.NewFalseFinals)
	}
	if res.AdaptiveClippedWords != 0 || res.NewClippedWords != 0 {
		t.Fatalf("expected 0 clipped words, got total=%d new=%d", res.AdaptiveClippedWords, res.NewClippedWords)
	}
	if res.ControlFalseFinals == 0 {
		t.Fatal("expected fixed 560 ms baseline to incur false finals on >560 ms incomplete-clause pauses (which 900 ms hold prevents)")
	}
}

func TestRiskVsDelayCurveMonotonicity(t *testing.T) {
	res, _, err := RunA3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA3: %v", err)
	}
	curve := res.RiskDelayCurve
	if len(curve) != len(SweepBaseConfPPMs) {
		t.Fatalf("curve length=%d want %d", len(curve), len(SweepBaseConfPPMs))
	}

	// Verify permissive low threshold exhibits real risk (non-degenerate curve).
	if curve[0].NewFalseFinals == 0 && curve[0].ClippedWords == 0 {
		t.Fatalf("expected permissive threshold %d ppm to expose nonzero risk, got %+v", curve[0].BaseMinConfPPM, curve[0])
	}

	for i := 1; i < len(curve); i++ {
		prev := curve[i-1]
		curr := curve[i]
		if curr.BaseMinConfPPM <= prev.BaseMinConfPPM {
			t.Fatalf("curve thresholds not strictly increasing at %d: %d <= %d", i, curr.BaseMinConfPPM, prev.BaseMinConfPPM)
		}
		if curr.FalseFinals > prev.FalseFinals {
			t.Fatalf("FalseFinals not monotonically non-increasing at %d (%d ppm): %d > %d", i, curr.BaseMinConfPPM, curr.FalseFinals, prev.FalseFinals)
		}
		if curr.NewFalseFinals > prev.NewFalseFinals {
			t.Fatalf("NewFalseFinals not monotonically non-increasing at %d (%d ppm): %d > %d", i, curr.BaseMinConfPPM, curr.NewFalseFinals, prev.NewFalseFinals)
		}
		if curr.ClippedWords > prev.ClippedWords {
			t.Fatalf("ClippedWords not monotonically non-increasing at %d (%d ppm): %d > %d", i, curr.BaseMinConfPPM, curr.ClippedWords, prev.ClippedWords)
		}
		if curr.EarlyReleaseCount > prev.EarlyReleaseCount {
			t.Fatalf("EarlyReleaseCount not monotonically non-increasing at %d (%d ppm): %d > %d", i, curr.BaseMinConfPPM, curr.EarlyReleaseCount, prev.EarlyReleaseCount)
		}
		if curr.MeanReleaseGateMS+1e-9 < prev.MeanReleaseGateMS {
			t.Fatalf("MeanReleaseGateMS not monotonically non-decreasing at %d (%d ppm): %.3f < %.3f", i, curr.BaseMinConfPPM, curr.MeanReleaseGateMS, prev.MeanReleaseGateMS)
		}
		if curr.CompleteMedianDelayMS+1e-9 < prev.CompleteMedianDelayMS {
			t.Fatalf("CompleteMedianDelayMS not monotonically non-decreasing at %d (%d ppm): %.3f < %.3f", i, curr.BaseMinConfPPM, curr.CompleteMedianDelayMS, prev.CompleteMedianDelayMS)
		}
	}

	// Verify accepted threshold point meets the shadow gate.
	foundAccepted := false
	for _, pt := range curve {
		if pt.BaseMinConfPPM == AcceptedMinConf480PPM {
			foundAccepted = true
			if !pt.MeetsShadowGate || pt.NewFalseFinals != 0 || pt.ClippedWords != 0 {
				t.Fatalf("accepted threshold point %+v failed shadow gate", pt)
			}
		}
	}
	if !foundAccepted {
		t.Fatalf("accepted threshold %d ppm missing from risk-vs-delay curve", AcceptedMinConf480PPM)
	}
}

func TestRunA3AndArtifactRedaction(t *testing.T) {
	res, art, err := RunA3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA3: %v", err)
	}

	t.Logf("A3 Measurements: decision=%s policy_sha=%s control_ff=%d adaptive_ff=%d new_ff=%d clipped=%d complete_med_gain=%.1fms (95%% CI [%.1f, %.1f], %d draws) p95_delta=%.1fms valid_p95_delta=%.1fms sub500_valid=%d (control=%d) abstentions=%d e2_verified=%d e2_fallback=%d",
		res.Gate.Decision, res.PolicySHA256[:16],
		res.ControlFalseFinals, res.AdaptiveFalseFinals, res.NewFalseFinals, res.AdaptiveClippedWords,
		res.CompleteBootstrap.MedianGainMS, res.CompleteBootstrap.Low95, res.CompleteBootstrap.High95, res.CompleteBootstrap.Draws,
		res.OverallP95DeltaMS, res.ValidOverallP95DeltaMS,
		res.AdaptiveValidTurnsBelow500, res.ControlValidTurnsBelow500,
		len(res.AbstentionCases), res.TransportVerifiedTurns, res.TransportFallbackTurns,
	)
	for _, pt := range res.RiskDelayCurve {
		t.Logf("  curve conf=%dppm: ff=%d new_ff=%d clipped=%d gates(320=%d,400=%d,480=%d,560=%d,900=%d) <500ms=%d med_gain=%.1fms mean_gate=%.1fms valid_p95_delta=%.1fms pass=%t",
			pt.BaseMinConfPPM, pt.FalseFinals, pt.NewFalseFinals, pt.ClippedWords,
			pt.Gate320Count, pt.Gate400Count, pt.Gate480Count, pt.Gate560Count, pt.Gate900Count,
			pt.ValidTurnsBelow500MS, pt.CompleteMedianGainMS, pt.MeanReleaseGateMS, pt.ValidOverallP95DeltaMS, pt.MeetsShadowGate)
	}

	if !res.Gate.Passed || res.Gate.Decision != replay.DecisionAdvance {
		t.Fatalf("expected A3 shadow gate to pass, got %+v", res.Gate)
	}
	if !res.ShadowModeEnforced || !res.WeightsFrozenDuringEval || !res.AllActualVoicedEndLabeled {
		t.Fatalf("hygiene invariant failed: shadow=%t frozen=%t labeled=%t",
			res.ShadowModeEnforced, res.WeightsFrozenDuringEval, res.AllActualVoicedEndLabeled)
	}
	if res.CompleteBootstrap.Draws != replay.DefaultBootstrapDraws {
		t.Fatalf("expected %d bootstrap draws, got %d", replay.DefaultBootstrapDraws, res.CompleteBootstrap.Draws)
	}
	if res.CompleteBootstrap.MedianGainMS < A3MinCompleteMedianGainMS || !res.CompleteBootstrap.IntervalAboveZero {
		t.Fatalf("complete-turn median gain failed gate: %+v", res.CompleteBootstrap)
	}
	if res.OverallP95DeltaMS > A3MaxOverallP95RegressionMS || res.ValidOverallP95DeltaMS > A3MaxOverallP95RegressionMS {
		t.Fatalf("overall p95 regressed beyond 100 ms: penalized=%.1f valid=%.1f", res.OverallP95DeltaMS, res.ValidOverallP95DeltaMS)
	}
	if res.AdaptiveValidTurnsBelow500 <= 0 {
		t.Fatalf("expected valid turns below 500 ms with adaptive release, got %d", res.AdaptiveValidTurnsBelow500)
	}
	if res.ControlValidTurnsBelow500 != 0 {
		t.Fatalf("expected 0 valid turns below 500 ms on fixed 560 ms control, got %d", res.ControlValidTurnsBelow500)
	}
	if len(res.AbstentionCases) == 0 {
		t.Fatal("expected explicit abstention cases to be recorded")
	}
	if res.TransportFallbackTurns == 0 || res.TransportVerifiedTurns == 0 || res.UndetectedAudioDiffs != 0 {
		t.Fatalf("unexpected E2 transport summary: verified=%d fallback=%d undetected=%d",
			res.TransportVerifiedTurns, res.TransportFallbackTurns, res.UndetectedAudioDiffs)
	}
	if !res.Gate.LiveTrialPending || res.Gate.NextStepAdvisory != LiveTrialAdvisory {
		t.Fatalf("expected honest live supervised private trial advisory, got %+v", res.Gate)
	}
	if !strings.Contains(art.ReportMarkdown, LiveTrialAdvisory) {
		t.Fatalf("report.md must explicitly state %q", LiveTrialAdvisory)
	}

	// Verify replay.WriteArtifactDir / replay.ReadArtifactDir round-trip & strict redaction.
	dir := filepath.Join(t.TempDir(), "results", "A3", res.RunID)
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	if len(loaded.Rows) != 2*A3CorpusTotalTurns {
		t.Fatalf("loaded rows=%d want %d", len(loaded.Rows), 2*A3CorpusTotalTurns)
	}
	if loaded.Manifest.ExperimentID != A3ExperimentID || loaded.Summary.Decision != res.Gate.Decision {
		t.Fatalf("loaded artifact metadata mismatch: manifest=%+v summary=%+v", loaded.Manifest, loaded.Summary)
	}
	if err := replay.ValidateRedactedText("loaded.report.md", loaded.ReportMarkdown); err != nil {
		t.Fatalf("loaded report redaction check failed: %v", err)
	}
}
