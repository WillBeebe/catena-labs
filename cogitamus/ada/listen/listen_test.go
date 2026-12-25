package listen

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/listen/internal/listenpolicy"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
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
		wantSourceDigest      = "f61e230043dd2de6449c99beb8104e32ea11e62de7c99778d1e5b05bca058dd0"
		wantInterfaceDigest   = "715c2302eef6cc83e7e1a1ea2f081f3d0bfa94200b2ee7f0214b5cda33b0b967"
		wantPlanDigest        = "f5f700de1ca26f3d183feae893c0085ff9b98516e9627b4b99506e27b08a1fbd"
		wantGeneratedGoSHA256 = "45ca4396293eb59114dc03da366f289fa352bb0ece72a3bf833f93872455e087"
	)

	// Pin compiler module revision & checksum in go.mod / go.sum.
	assertLinePresent(t, filepath.Join("..", "..", "..", "go.mod"), wantCompilerModLine)
	assertLinePresent(t, filepath.Join("..", "..", "..", "go.sum"), wantCompilerSumLine)

	if listenpolicy.FariABI != "fari.application/1" {
		t.Fatalf("listenpolicy.FariABI = %q, want %q", listenpolicy.FariABI, "fari.application/1")
	}
	if listenpolicy.FariEdition != "fari 5" {
		t.Fatalf("listenpolicy.FariEdition = %q, want %q", listenpolicy.FariEdition, "fari 5")
	}
	if listenpolicy.FariModule != "listenpolicy" {
		t.Fatalf("listenpolicy.FariModule = %q, want %q", listenpolicy.FariModule, "listenpolicy")
	}
	if listenpolicy.FariTarget != "go_lib" {
		t.Fatalf("listenpolicy.FariTarget = %q, want %q", listenpolicy.FariTarget, "go_lib")
	}
	if listenpolicy.FariSchemaVersion != "1" {
		t.Fatalf("listenpolicy.FariSchemaVersion = %q, want %q", listenpolicy.FariSchemaVersion, "1")
	}
	if listenpolicy.FariCompilerProfile != "ada_listen_policy" {
		t.Fatalf("listenpolicy.FariCompilerProfile = %q, want %q", listenpolicy.FariCompilerProfile, "ada_listen_policy")
	}

	want := sha256HexFile(t, "policy.fari")
	got := PolicySourceSHA256()
	if got != want || listenpolicy.FariSourceDigest != want {
		t.Fatalf("policy.fari SHA-256 mismatch: compiled=%s digest=%s disk=%s (run go generate ./cogitamus/ada/listen/...)",
			got, listenpolicy.FariSourceDigest, want)
	}
	if want != wantSourceDigest {
		t.Fatalf("policy.fari SHA-256 = %s, want pinned %s", want, wantSourceDigest)
	}
	if listenpolicy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("listenpolicy.FariInterfaceDigest = %s, want pinned %s", listenpolicy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if listenpolicy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("listenpolicy.FariPlanDigest = %s, want pinned %s", listenpolicy.FariPlanDigest, wantPlanDigest)
	}

	genPath := filepath.Join("internal", "listenpolicy", "policy_gen.go")
	diskGen, err := os.ReadFile(genPath)
	if err != nil {
		t.Fatalf("read %s: %v", genPath, err)
	}
	diskSum := sha256.Sum256(diskGen)
	if genSHA := hex.EncodeToString(diskSum[:]); genSHA != wantGeneratedGoSHA256 {
		t.Fatalf("generated policy_gen.go SHA-256 = %s, want pinned %s", genSHA, wantGeneratedGoSHA256)
	}

	// Unconditionally invoke the go.mod-pinned compiler and verify exact byte parity.
	reGen := runPinnedFaricGoLib(t, "listenpolicy", "policy.fari")
	reSum := sha256.Sum256(reGen)
	if gotRe := hex.EncodeToString(reSum[:]); gotRe != wantGeneratedGoSHA256 {
		t.Fatalf("go.mod-pinned faric output SHA-256 = %s, want %s", gotRe, wantGeneratedGoSHA256)
	}
	if !bytes.Equal(reGen, diskGen) {
		t.Fatalf("go.mod-pinned faric output bytes differ from checked-in %s", genPath)
	}

	// Pin reference manifest and pre-migration Fari 4 recorded A1/A2 corpora on disk.
	corpusPins := map[string]string{
		filepath.Join("..", "testdata", "manifest.json"):               "fde5ce370af1cb68e5ec95f2102552861b55da26ba5582db0487d4b6a4615e7b",
		filepath.Join("..", "results", "A1", "run-001", "manifest.json"): "579e1060cb2d0134085b7615aa77eefc74e4d38e851d8ae9b3bc6686902c3f06",
		filepath.Join("..", "results", "A1", "run-001", "summary.json"):  "7ba95dbb2eb7306b550caf4571054bc16b6836ed69889b0a906abb3559b67dfa",
		filepath.Join("..", "results", "A1", "run-001", "rows.jsonl"):    "63ce5c08976e66066ba56d12f3c00a7782bb90b7a3af833cd64ac848d0f8413a",
		filepath.Join("..", "results", "A2", "run-001", "manifest.json"): "c9f8aef9523ddd4cfc89846313060f276062789a6075386e93a6cb33725e4cbb",
		filepath.Join("..", "results", "A2", "run-001", "summary.json"):  "b305e341cc51c8e5f9b5248606e27a5c92242d31a5757e044b4a141a35b6f7d8",
		filepath.Join("..", "results", "A2", "run-001", "rows.jsonl"):    "ae077be780fe8e7933fd49d53465420288ed7b863283aaae36e2bd901e135459",
	}
	for path, wantHash := range corpusPins {
		if gotHash := sha256HexFile(t, path); gotHash != wantHash {
			t.Fatalf("pinned reference corpus %s SHA-256 = %s, want %s", path, gotHash, wantHash)
		}
	}
}

func TestGoVsFariEquivalenceCorpus(t *testing.T) {
	// 1. Exhaustive A1 frame_state equivalence across all VoiceStates, SNR values,
	// thresholds, hang counts, and fail-closed invalid inputs.
	states := []VoiceState{VoiceStateSilence, VoiceStateOnset, VoiceStateActive, VoiceStateHold, VoiceState("invalid")}
	snrs := []int{-10, 0, 999, 1000, 1499, 1500, 2000, 2599, 2600, 5000, 1_000_000, 1_500_000}
	highs := []int{-1, 2000, 2600, 3200}
	lows := []int{-1, 1200, 1500, 1800}
	hangs := []int{-1, 0, 1, 2, 3, 4}
	maxHangs := []int{-1, 0, 2, 3}

	casesA1 := 0
	for _, prev := range states {
		for _, snr := range snrs {
			for _, hi := range highs {
				for _, lo := range lows {
					for _, h := range hangs {
						for _, mh := range maxHangs {
							got := EvalFrameState(prev, snr, hi, lo, h, mh)
							want := frameStateRef(prev, snr, hi, lo, h, mh)
							if got != want {
								t.Fatalf("frame_state mismatch for prev=%q snr=%d hi=%d lo=%d h=%d mh=%d: fari=%q go=%q",
									prev, snr, hi, lo, h, mh, got, want)
							}
							casesA1++
						}
					}
				}
			}
		}
	}
	if casesA1 < 1000 {
		t.Fatalf("expected broad A1 equivalence corpus, got %d cases", casesA1)
	}

	// 2. Exhaustive A2 decide_pause_action equivalence across enabled, probabilities,
	// confidence band, elapsed ms, and out-of-range fail-closed values.
	probs := []int{-1, 0, 200_000, 419_999, 420_000, 420_001, 500_000, 559_999, 560_000, 560_001, 900_000, 1_000_000, 1_000_001}
	confs := []int{-1, 0, 179_999, 180_000, 500_000, 1_000_000, 1_000_001}
	elapseds := []int{-1, 0, 199, 200, 300, 400, 560, 1_000_001}
	waitT := 560_000
	specT := 420_000
	minConf := 180_000
	minEl := 200

	casesA2 := 0
	for _, enabled := range []bool{false, true} {
		for _, prob := range probs {
			for _, conf := range confs {
				for _, el := range elapseds {
					got := EvalPauseAction(enabled, prob, waitT, specT, conf, minConf, el, minEl)
					want := decidePauseActionRef(enabled, prob, waitT, specT, conf, minConf, el, minEl)
					if got != want {
						t.Fatalf("decide_pause_action mismatch for enabled=%t prob=%d conf=%d el=%d: fari=%q go=%q",
							enabled, prob, conf, el, got, want)
					}
					casesA2++
				}
			}
		}
	}
	if casesA2 < 1000 {
		t.Fatalf("expected broad A2 equivalence corpus, got %d cases", casesA2)
	}

	// 3. Direct Fari 5 Try* boundary, invalid, and randomized parity checks.
	if _, err := listenpolicy.TryFrameState(listenpolicy.VoiceState{Tag: "Invalid"}, 2000, 2600, 1500, 0, 2); err == nil {
		t.Fatal("expected error for invalid VoiceState tag")
	}
	if res, err := listenpolicy.TryFrameState(listenpolicy.VoiceState_Active(), maxFariRange+1, 2600, 1500, 0, 2); err != nil || res.Tag != "Silence" {
		t.Fatalf("expected out-of-range TryFrameState fail-closed Silence, got (%+v, %v)", res, err)
	}
	if res, err := listenpolicy.TryDecidePauseAction(true, maxFariRange+1, uint64(waitT), uint64(specT), 500_000, uint64(minConf), 300, uint64(minEl)); err != nil || res.Tag != "Abstain" {
		t.Fatalf("expected out-of-range TryDecidePauseAction fail-closed Abstain, got (%+v, %v)", res, err)
	}

	rng := rand.New(rand.NewSource(70711))
	allStates := []VoiceState{VoiceStateSilence, VoiceStateOnset, VoiceStateActive, VoiceStateHold, VoiceState("invalid")}
	randBound := func(maxV int) int {
		switch rng.Intn(6) {
		case 0:
			return -1
		case 1:
			return 0
		case 2:
			return maxV
		case 3:
			return maxV + 1
		default:
			return rng.Intn(maxV + 1)
		}
	}
	for i := 0; i < 2000; i++ {
		st := allStates[rng.Intn(len(allStates))]
		snr, hi, lo := randBound(maxFariRange), randBound(maxFariRange), randBound(maxFariRange)
		h, mh := randBound(10), randBound(10)
		if got, want := EvalFrameState(st, snr, hi, lo, h, mh), frameStateRef(st, snr, hi, lo, h, mh); got != want {
			t.Fatalf("rand EvalFrameState iter %d mismatch: got=%q want=%q", i, got, want)
		}
		en := rng.Intn(2) == 1
		p, wt, stP := randBound(maxFariRange), randBound(maxFariRange), randBound(maxFariRange)
		cf, mc := randBound(maxFariRange), randBound(maxFariRange)
		el, mel := randBound(1000), randBound(1000)
		if got, want := EvalPauseAction(en, p, wt, stP, cf, mc, el, mel), decidePauseActionRef(en, p, wt, stP, cf, mc, el, mel); got != want {
			t.Fatalf("rand EvalPauseAction iter %d mismatch: got=%q want=%q", i, got, want)
		}
	}

	// Hardcoded pre-migration Fari 4 input/verdict vectors (independent of Go ref helpers).
	type frameVector struct {
		name          string
		prev          VoiceState
		snr, hi, lo   int
		hang, maxHang int
		want          VoiceState
	}
	for _, tc := range []frameVector{
		{name: "silence_exact_high_tie_onset", prev: VoiceStateSilence, snr: 2600, hi: 2600, lo: 1500, hang: 0, maxHang: 3, want: VoiceStateOnset},
		{name: "silence_below_high_stays_silence", prev: VoiceStateSilence, snr: 2599, hi: 2600, lo: 1500, hang: 0, maxHang: 3, want: VoiceStateSilence},
		{name: "onset_exact_low_tie_active", prev: VoiceStateOnset, snr: 1500, hi: 2600, lo: 1500, hang: 0, maxHang: 3, want: VoiceStateActive},
		{name: "active_below_low_enters_hold", prev: VoiceStateActive, snr: 1499, hi: 2600, lo: 1500, hang: 0, maxHang: 3, want: VoiceStateHold},
		{name: "hold_hang_lt_max_stays_hold", prev: VoiceStateHold, snr: 1000, hi: 2600, lo: 1500, hang: 2, maxHang: 3, want: VoiceStateHold},
		{name: "hold_hang_eq_max_silence", prev: VoiceStateHold, snr: 1000, hi: 2600, lo: 1500, hang: 3, maxHang: 3, want: VoiceStateSilence},
		{name: "invalid_state_fail_closed", prev: VoiceState("invalid"), snr: 5000, hi: 2600, lo: 1500, hang: 0, maxHang: 3, want: VoiceStateSilence},
		{name: "negative_snr_fail_closed", prev: VoiceStateActive, snr: -1, hi: 2600, lo: 1500, hang: 0, maxHang: 3, want: VoiceStateSilence},
		{name: "clamped_high_snr_active", prev: VoiceStateActive, snr: maxFariRange + 50, hi: 2600, lo: 1500, hang: 0, maxHang: 3, want: VoiceStateActive},
	} {
		if got := EvalFrameState(tc.prev, tc.snr, tc.hi, tc.lo, tc.hang, tc.maxHang); got != tc.want {
			t.Fatalf("recorded frame vector %s: got=%q want=%q", tc.name, got, tc.want)
		}
		if fp, ok := toFariVoiceState(tc.prev); ok && tc.snr >= 0 && tc.snr <= maxFariRange {
			if rawOut, err := listenpolicy.TryFrameState(fp, uint64(tc.snr), uint64(tc.hi), uint64(tc.lo), uint64(tc.hang), uint64(tc.maxHang)); err != nil || fromFariVoiceState(rawOut) != tc.want {
				t.Fatalf("recorded TryFrameState %s: got=(%+v,%v) want=%q", tc.name, rawOut, err, tc.want)
			}
		}
	}

	type pauseVector struct {
		name    string
		enabled bool
		prob    int
		conf    int
		elapsed int
		want    PauseAction
	}
	for _, tc := range []pauseVector{
		{name: "disabled_abstain", enabled: false, prob: 100_000, conf: 900_000, elapsed: 400, want: PauseActionAbstain},
		{name: "below_min_elapsed_continue_wait", enabled: true, prob: 100_000, conf: 900_000, elapsed: 199, want: PauseActionContinueWait},
		{name: "exact_min_elapsed_low_conf_abstain", enabled: true, prob: 100_000, conf: 179_999, elapsed: 200, want: PauseActionAbstain},
		{name: "exact_wait_tie", enabled: true, prob: 560_000, conf: 180_000, elapsed: 200, want: PauseActionContinueWait},
		{name: "exact_speculate_tie", enabled: true, prob: 420_000, conf: 180_000, elapsed: 200, want: PauseActionSpeculate},
		{name: "uncertainty_band_abstain", enabled: true, prob: 500_000, conf: 500_000, elapsed: 300, want: PauseActionAbstain},
		{name: "over_max_prob_abstain", enabled: true, prob: maxFariRange + 1, conf: 900_000, elapsed: 400, want: PauseActionAbstain},
	} {
		if got := EvalPauseAction(tc.enabled, tc.prob, waitT, specT, tc.conf, minConf, tc.elapsed, minEl); got != tc.want {
			t.Fatalf("recorded pause vector %s: got=%q want=%q", tc.name, got, tc.want)
		}
		if tc.prob >= 0 && tc.conf >= 0 && tc.elapsed >= 0 {
			if rawOut, err := listenpolicy.TryDecidePauseAction(tc.enabled, uint64(tc.prob), uint64(waitT), uint64(specT), uint64(tc.conf), uint64(minConf), uint64(tc.elapsed), uint64(minEl)); err != nil || fromFariPauseAction(rawOut) != tc.want {
				t.Fatalf("recorded TryDecidePauseAction %s: got=(%+v,%v) want=%q", tc.name, rawOut, err, tc.want)
			}
		}
	}
}

func TestFari5ListenRecordedCorpusReplayParity(t *testing.T) {
	// Replay pre-migration Fari 4 recorded A1 (seed 7107) and verify zero verdict drift.
	recA1, err := replay.ReadArtifactDir(filepath.Join("..", "results", "A1", "run-001"))
	if err != nil {
		t.Fatalf("ReadArtifactDir(A1): %v", err)
	}
	if !strings.Contains(string(recA1.Manifest.FrozenManifest), "7441797eb7a595a4942060e063c4cc9dd95840a53be8d041929beac4789ec8c6") {
		t.Fatalf("expected pre-migration Fari 4 policy sha in A1 manifest, got %s", string(recA1.Manifest.FrozenManifest))
	}
	_, gotA1, err := RunA1(7107, "430425f")
	if err != nil {
		t.Fatalf("RunA1(7107): %v", err)
	}
	if gotA1.Summary.Decision != recA1.Summary.Decision || gotA1.Summary.ChosenArm != recA1.Summary.ChosenArm {
		t.Fatalf("A1 summary mismatch: got=(%s,%s) want=(%s,%s)",
			gotA1.Summary.Decision, gotA1.Summary.ChosenArm, recA1.Summary.Decision, recA1.Summary.ChosenArm)
	}
	if len(gotA1.Rows) != len(recA1.Rows) {
		t.Fatalf("A1 row count = %d, want %d", len(gotA1.Rows), len(recA1.Rows))
	}
	for i := range recA1.Rows {
		g, w := gotA1.Rows[i], recA1.Rows[i]
		if g.TrialID != w.TrialID || g.Arm != w.Arm || g.Category != w.Category ||
			!slices.Equal(g.EventSequence, w.EventSequence) ||
			g.FinalDisposition != w.FinalDisposition || g.CorrectnessLabel != w.CorrectnessLabel ||
			g.CutoffCount != w.CutoffCount || g.SafetyViolation != w.SafetyViolation {
			t.Fatalf("A1 recorded row[%d] (%s) drift: got={disp=%s label=%s cutoff=%d seq=%v} want={disp=%s label=%s cutoff=%d seq=%v}",
				i, w.TrialID, g.FinalDisposition, g.CorrectnessLabel, g.CutoffCount, g.EventSequence,
				w.FinalDisposition, w.CorrectnessLabel, w.CutoffCount, w.EventSequence)
		}
	}

	// Replay pre-migration Fari 4 recorded A2 (seed 7107) and verify zero verdict drift.
	recA2, err := replay.ReadArtifactDir(filepath.Join("..", "results", "A2", "run-001"))
	if err != nil {
		t.Fatalf("ReadArtifactDir(A2): %v", err)
	}
	_, gotA2, err := RunA2(7107, "430425f")
	if err != nil {
		t.Fatalf("RunA2(7107): %v", err)
	}
	if gotA2.Summary.Decision != recA2.Summary.Decision || gotA2.Summary.ChosenArm != recA2.Summary.ChosenArm {
		t.Fatalf("A2 summary mismatch: got=(%s,%s) want=(%s,%s)",
			gotA2.Summary.Decision, gotA2.Summary.ChosenArm, recA2.Summary.Decision, recA2.Summary.ChosenArm)
	}
	if len(gotA2.Rows) != len(recA2.Rows) {
		t.Fatalf("A2 row count = %d, want %d", len(gotA2.Rows), len(recA2.Rows))
	}
	for i := range recA2.Rows {
		g, w := gotA2.Rows[i], recA2.Rows[i]
		if g.TrialID != w.TrialID || g.Arm != w.Arm || g.Category != w.Category ||
			!slices.Equal(g.EventSequence, w.EventSequence) ||
			g.FinalDisposition != w.FinalDisposition || g.CorrectnessLabel != w.CorrectnessLabel ||
			g.PreviewAttempted != w.PreviewAttempted || g.PreviewHit != w.PreviewHit ||
			g.PreviewRevoked != w.PreviewRevoked || g.SafetyViolation != w.SafetyViolation {
			t.Fatalf("A2 recorded row[%d] (%s) drift: got={disp=%s label=%s att=%t hit=%t rev=%t seq=%v} want={disp=%s label=%s att=%t hit=%t rev=%t seq=%v}",
				i, w.TrialID, g.FinalDisposition, g.CorrectnessLabel, g.PreviewAttempted, g.PreviewHit, g.PreviewRevoked, g.EventSequence,
				w.FinalDisposition, w.CorrectnessLabel, w.PreviewAttempted, w.PreviewHit, w.PreviewRevoked, w.EventSequence)
		}
	}
}

func TestA1FallbackAndOffSwitchParity(t *testing.T) {
	corpus := BuildA1Corpus()
	clip := corpus[10] // final fricative utterance
	pcm := SynthesizeA1Clip(clip, NoiseLevelMedium, 7)

	baseCfg := capture.Config{
		SampleRate:        capture.CanonicalSampleRate,
		Arm:               capture.ArmS0,
		Mode:              capture.CaptureModeWorklet,
		Consented:         true,
		SourceMic:         true,
		PrivateRoute:      true,
		BackendCompatible: true,
		VoiceThreshold:    capture.DefaultVoiceThreshold,
		EndpointGateMS:    capture.EndpointGateMS,
	}

	fb, err := FallbackDetector(baseCfg)
	if err != nil {
		t.Fatalf("FallbackDetector: %v", err)
	}
	disabledAdapt, err := NewAdaptiveTwoThresholdDetector(AdaptiveConfig{
		Base:    baseCfg,
		Enabled: false,
		Params:  DefaultAdaptiveParams(),
	})
	if err != nil {
		t.Fatalf("NewAdaptiveTwoThresholdDetector(disabled): %v", err)
	}
	if disabledAdapt.Enabled() {
		t.Fatal("expected disabled adaptive detector to report Enabled()==false")
	}

	frameSamples := (capture.FrameMS * capture.CanonicalSampleRate) / 1000
	var fbEvents, disEvents []capture.Event
	for off := 0; off < len(pcm); off += frameSamples {
		end := off + frameSamples
		if end > len(pcm) {
			end = len(pcm)
		}
		ev1, err := fb.ProcessChunk(pcm[off:end])
		if err != nil {
			t.Fatalf("fallback ProcessChunk: %v", err)
		}
		ev2, err := disabledAdapt.ProcessChunk(pcm[off:end])
		if err != nil {
			t.Fatalf("disabled ProcessChunk: %v", err)
		}
		fbEvents = append(fbEvents, ev1...)
		disEvents = append(disEvents, ev2...)
	}

	if len(fbEvents) != len(disEvents) || len(fbEvents) == 0 {
		t.Fatalf("event count mismatch: fallback=%d disabled=%d", len(fbEvents), len(disEvents))
	}
	for i := range fbEvents {
		if fbEvents[i].Kind != disEvents[i].Kind || fbEvents[i].Frame != disEvents[i].Frame || !bytes.Equal(fbEvents[i].WAV, disEvents[i].WAV) {
			t.Fatalf("event[%d] mismatch between FallbackDetector and disabled AdaptiveTwoThresholdDetector", i)
		}
	}
	if fb.State() != disabledAdapt.State() {
		t.Fatalf("state mismatch: fallback=%+v disabled=%+v", fb.State(), disabledAdapt.State())
	}
	if !slices.Equal(fb.FrameLabels(), disabledAdapt.FrameLabels()) {
		t.Fatal("frame labels mismatch between FallbackDetector and disabled AdaptiveTwoThresholdDetector")
	}
}

func TestRunA1GateAndArtifacts(t *testing.T) {
	res, art, err := RunA1(202607, "testrev")
	if err != nil {
		t.Fatalf("RunA1: %v", err)
	}

	t.Logf("A1 result: decision=%s baseline_clipped=%d adaptive_clipped=%d recovered=%d (%.1f%%) new_first_word_loss=%d extra_noise=%d median_endpoint_move=%.1fms p95_move=%.1fms",
		res.Decision, res.BaselineClippedEndings, res.AdaptiveClippedEndings,
		res.RecoveredClippedEndings, res.RecoveryRate*100,
		res.NewFirstWordLoss, res.ExtraNoiseFalseSubmits,
		res.MedianEndpointMovementMS, res.P95EndpointMovementMS)

	// Corpus shape assertions.
	if res.SpeechUtteranceCount != 24 {
		t.Fatalf("expected 24 speech utterances, got %d", res.SpeechUtteranceCount)
	}
	if res.NoiseClipCount != 12 {
		t.Fatalf("expected 12 noise-only clips, got %d", res.NoiseClipCount)
	}
	if res.NoiseLevelCount != 3 {
		t.Fatalf("expected 3 noise levels, got %d", res.NoiseLevelCount)
	}
	if res.SpeechTrialCount != 72 || res.NoiseTrialCount != 36 {
		t.Fatalf("unexpected trial counts: speech=%d noise=%d", res.SpeechTrialCount, res.NoiseTrialCount)
	}
	if res.SourceClusterCount != 36 {
		t.Fatalf("expected 36 distinct source clusters (24 speech + 12 noise), got %d", res.SourceClusterCount)
	}

	// Verify A1 gate assertions.
	if res.BaselineClippedEndings == 0 {
		t.Fatal("expected non-zero baseline clipped endings on weak-ending corpus")
	}
	if res.RecoveryRate < A1MinRecoveryRate {
		t.Fatalf("expected clipped ending recovery >= %.2f, got %.3f (%d/%d)",
			A1MinRecoveryRate, res.RecoveryRate, res.RecoveredClippedEndings, res.BaselineClippedEndings)
	}
	if res.NewFirstWordLoss != 0 {
		t.Fatalf("expected 0 new first-word loss, got %d", res.NewFirstWordLoss)
	}
	if res.BaselineNoiseFalseSubmits != 0 || res.AdaptiveNoiseFalseSubmits != 0 || res.ExtraNoiseFalseSubmits != 0 {
		t.Fatalf("expected 0 noise false submissions, got base=%d adapt=%d extra=%d",
			res.BaselineNoiseFalseSubmits, res.AdaptiveNoiseFalseSubmits, res.ExtraNoiseFalseSubmits)
	}
	if res.MedianEndpointMovementMS >= A1MaxMedianEndpointMovementMS {
		t.Fatalf("expected median endpoint movement < %.1f ms, got %.1f ms",
			A1MaxMedianEndpointMovementMS, res.MedianEndpointMovementMS)
	}
	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected A1 gate to advance, got passed=%t decision=%s reasons=%v", res.GatePassed, res.Decision, res.Reasons)
	}

	// Deterministic mic.js fixture export & JSON round-trip.
	if res.MicJSFixture.SchemaVersion != MicJSFixtureSchemaVersion {
		t.Fatalf("unexpected mic.js fixture schema: %s", res.MicJSFixture.SchemaVersion)
	}
	if len(res.MicJSFixture.Cases) < 36 {
		t.Fatalf("expected at least 36 mic.js fixture cases, got %d", len(res.MicJSFixture.Cases))
	}
	raw1, err := json.Marshal(res.MicJSFixture)
	if err != nil {
		t.Fatalf("marshal MicJSDetectorFixture: %v", err)
	}
	res2, _, err := RunA1(202607, "testrev")
	if err != nil {
		t.Fatalf("RunA1 second run: %v", err)
	}
	raw2, err := json.Marshal(res2.MicJSFixture)
	if err != nil {
		t.Fatalf("marshal second MicJSDetectorFixture: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatal("MicJSDetectorFixture is not deterministic across identical seeds")
	}

	// Write & reload artifact directory to verify strict redaction compliance.
	outDir := filepath.Join(t.TempDir(), "results", "A1", res.RunID)
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(A1): %v", err)
	}
	reloaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(A1): %v", err)
	}
	if len(reloaded.Rows) != 216 {
		t.Fatalf("expected 216 redacted A1 trial rows (108 pairs x 2 arms), got %d", len(reloaded.Rows))
	}
}

func TestA2TrainHoldoutDisjointnessAndLeakageRejection(t *testing.T) {
	train, holdout := BuildA2Corpus(202607)
	if len(train) != A2TrainCount || len(holdout) != A2HoldoutCount {
		t.Fatalf("expected 60 train / 40 holdout, got %d / %d", len(train), len(holdout))
	}
	if err := VerifyDisjointSplits(train, holdout); err != nil {
		t.Fatalf("VerifyDisjointSplits failed on clean corpus: %v", err)
	}

	// Inject speaker overlap and verify rejection.
	badHoldout := make([]LabeledPauseExample, len(holdout))
	copy(badHoldout, holdout)
	badHoldout[0].SpeakerID = train[0].SpeakerID
	if err := VerifyDisjointSplits(train, badHoldout); err == nil {
		t.Fatal("expected VerifyDisjointSplits to reject speaker overlap")
	}

	// Inject source cluster overlap and verify rejection.
	copy(badHoldout, holdout)
	badHoldout[1].SourceCluster = train[2].SourceCluster
	if err := VerifyDisjointSplits(train, badHoldout); err == nil {
		t.Fatal("expected VerifyDisjointSplits to reject source cluster overlap")
	}
}

func TestA2FrozenModelImmutabilityAndZeroSuffixLeakage(t *testing.T) {
	train, holdout := BuildA2Corpus(99)

	sPred := NewSilenceOnlyPredictor()
	aPred := NewAcousticsOnlyPredictor()
	tPred := NewAcousticsPlusTranscriptPredictor()

	for _, ex := range train {
		for _, ms := range A2CheckpointsMS {
			obs := ex.Observations[ms]
			if err := sPred.TrainOnline(obs, ex.WillContinue); err != nil {
				t.Fatalf("silence train: %v", err)
			}
			if err := aPred.TrainOnline(obs, ex.WillContinue); err != nil {
				t.Fatalf("acoustics train: %v", err)
			}
			if err := tPred.TrainOnline(obs, ex.WillContinue); err != nil {
				t.Fatalf("acoustics+tx train: %v", err)
			}
		}
	}

	sPred.Freeze()
	aPred.Freeze()
	tPred.Freeze()

	if !sPred.Frozen() || !aPred.Frozen() || !tPred.Frozen() {
		t.Fatal("expected all predictors to report Frozen()==true after Freeze()")
	}

	aWeightsBefore := aPred.Weights()
	tWeightsBefore := tPred.Weights()

	// Attempting to train after Freeze() MUST return ErrModelFrozen and leave weights untouched.
	sampleObs := holdout[0].Observations[300]
	if err := sPred.TrainOnline(sampleObs, true); !errors.Is(err, ErrModelFrozen) {
		t.Fatalf("expected ErrModelFrozen on SilenceOnlyPredictor, got %v", err)
	}
	if err := aPred.TrainOnline(sampleObs, true); !errors.Is(err, ErrModelFrozen) {
		t.Fatalf("expected ErrModelFrozen on AcousticsOnlyPredictor, got %v", err)
	}
	if err := tPred.TrainOnline(sampleObs, true); !errors.Is(err, ErrModelFrozen) {
		t.Fatalf("expected ErrModelFrozen on AcousticsPlusTranscriptPredictor, got %v", err)
	}
	if !slices.Equal(aWeightsBefore, aPred.Weights()) {
		t.Fatal("AcousticsOnlyPredictor weights mutated after Freeze()")
	}
	if !slices.Equal(tWeightsBefore, tPred.Weights()) {
		t.Fatal("AcousticsPlusTranscriptPredictor weights mutated after Freeze()")
	}

	// Zero future-suffix leakage: mutating EventualSuffixTag and future PauseDurationMS
	// outside PauseObservation must yield bit-for-bit identical predictions.
	exA := holdout[3]
	exB := holdout[3]
	exB.EventualSuffixTag = "completely_different_future_suffix_text"
	exB.PauseDurationMS = 900
	exB.WillContinue = !exA.WillContinue

	predictors := []PausePredictor{sPred, aPred, tPred, NewFixedTriggerFallback(400)}
	for _, pred := range predictors {
		for _, ms := range A2CheckpointsMS {
			p1 := pred.Predict(exA.Observations[ms])
			p2 := pred.Predict(exB.Observations[ms])
			if p1 != p2 {
				t.Fatalf("suffix leakage detected in %s at %dms: %+v != %+v", pred.Name(), ms, p1, p2)
			}
		}
	}

	// Explicit off-switch on AcousticsPlusTranscriptPredictor fails closed to Abstain.
	tPred.Enabled = false
	offPred := tPred.Predict(sampleObs)
	if !offPred.Abstain || offPred.Action != PauseActionAbstain {
		t.Fatalf("expected disabled predictor to abstain, got %+v", offPred)
	}

	// Safe FixedTriggerFallback triggers at 400 ms and waits before 400 ms.
	fb := NewFixedTriggerFallback(400)
	if !fb.Frozen() {
		t.Fatal("expected FixedTriggerFallback to be frozen")
	}
	if got := fb.Predict(holdout[0].Observations[300]).Action; got != PauseActionContinueWait {
		t.Fatalf("fallback at 300ms: want continue_wait, got %s", got)
	}
	if got := fb.Predict(holdout[0].Observations[400]).Action; got != PauseActionSpeculate {
		t.Fatalf("fallback at 400ms: want speculate, got %s", got)
	}
}

func TestCalibrationTableAndBrierSanity(t *testing.T) {
	probs := []float64{0.1, 0.15, 0.5, 0.85, 0.9}
	outcomes := []bool{false, false, true, true, true}
	cal := buildCalibrationTable("unit", probs, outcomes, 5)
	if cal.TotalSamples != 5 || len(cal.Bins) != 5 {
		t.Fatalf("unexpected calibration table shape: total=%d bins=%d", cal.TotalSamples, len(cal.Bins))
	}
	if cal.Bins[0].Count != 2 || math.Abs(cal.Bins[0].MeanPredictedProb-0.125) > 1e-6 || cal.Bins[0].ObservedContinuationRate != 0 {
		t.Fatalf("unexpected bin 0 calibration: %+v", cal.Bins[0])
	}
	if cal.Bins[4].Count != 2 || math.Abs(cal.Bins[4].MeanPredictedProb-0.875) > 1e-6 || cal.Bins[4].ObservedContinuationRate != 1.0 {
		t.Fatalf("unexpected bin 4 calibration: %+v", cal.Bins[4])
	}
	if cal.ECE < 0 || cal.ECE > 1 {
		t.Fatalf("invalid ECE: %f", cal.ECE)
	}
}

func TestRunA2GateAndArtifacts(t *testing.T) {
	res, art, err := RunA2(202607, "testrev")
	if err != nil {
		t.Fatalf("RunA2: %v", err)
	}

	sil := res.Predictors[A2ArmSilence]
	ac := res.Predictors[A2ArmAcoustics]
	tx := res.Predictors[A2ArmAcousticsTranscript]

	t.Logf("A2 Silence:      Brier=%.4f wasted=%d med_lead=%.1fms abstain=%.1f%%",
		sil.BrierScore, sil.WastedDrafts, sil.MedianUsefulLeadMS, sil.AbstainRate*100)
	t.Logf("A2 Acoustics:    Brier=%.4f (-%.1f%%) wasted=%d (-%.1f%%) med_lead=%.1fms (change=%+.1fms, loss=%.1fms) abstain=%.1f%% ECE=%.4f",
		ac.BrierScore, ac.BrierReductionPct, ac.WastedDrafts, ac.WastedDraftsReduction,
		ac.MedianUsefulLeadMS, ac.MedianUsefulLeadChangeMS, ac.MedianUsefulLeadLossMS, ac.AbstainRate*100, ac.Calibration.ECE)
	t.Logf("A2 Acoustics+Tx: Brier=%.4f (-%.1f%%) wasted=%d (-%.1f%%) med_lead=%.1fms (change=%+.1fms, loss=%.1fms) abstain=%.1f%% ECE=%.4f",
		tx.BrierScore, tx.BrierReductionPct, tx.WastedDrafts, tx.WastedDraftsReduction,
		tx.MedianUsefulLeadMS, tx.MedianUsefulLeadChangeMS, tx.MedianUsefulLeadLossMS, tx.AbstainRate*100, tx.Calibration.ECE)

	if !res.TrainHoldoutDisjoint || !res.WeightsFrozenDuringEval || !res.ZeroSuffixLeakage || !res.EarlyPlaybackDisabled {
		t.Fatalf("hygiene flags must all be true: %+v", res)
	}
	if tx.BrierReductionPct < A2MinBrierReductionPct {
		t.Fatalf("Brier reduction %.1f%% < %.1f%%", tx.BrierReductionPct, A2MinBrierReductionPct)
	}
	if tx.WastedDraftsReduction < A2MinWastedDraftReductionPct {
		t.Fatalf("Wasted drafts reduction %.1f%% < %.1f%%", tx.WastedDraftsReduction, A2MinWastedDraftReductionPct)
	}
	if tx.MedianUsefulLeadLossMS > A2MaxMedianUsefulLeadLossMS {
		t.Fatalf("Median useful lead loss %.1f ms > %.1f ms", tx.MedianUsefulLeadLossMS, A2MaxMedianUsefulLeadLossMS)
	}
	if tx.AbstainCount == 0 {
		t.Fatal("expected explicit Abstain state to trigger on uncertain holdout observations")
	}
	if len(tx.Trace) != A2HoldoutCount*len(A2CheckpointsMS) {
		t.Fatalf("expected %d trace entries, got %d", A2HoldoutCount*len(A2CheckpointsMS), len(tx.Trace))
	}
	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected A2 gate to advance, got passed=%t decision=%s reasons=%v", res.GatePassed, res.Decision, res.Reasons)
	}
	if !slices.Equal(art.Summary.NextEligibleIDs, []string{"A3", "B3"}) {
		t.Fatalf("expected NextEligibleIDs [A3 B3], got %v", art.Summary.NextEligibleIDs)
	}

	// Verify strict redaction via WriteArtifactDir + ReadArtifactDir round-trip.
	outDir := filepath.Join(t.TempDir(), "results", "A2", res.RunID)
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(A2): %v", err)
	}
	reloaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(A2): %v", err)
	}
	if len(reloaded.Rows) != A2HoldoutCount*3 {
		t.Fatalf("expected %d redacted A2 trial rows, got %d", A2HoldoutCount*3, len(reloaded.Rows))
	}
}
