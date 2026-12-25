package a4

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

	"github.com/WillBeebe/catena-labs/cogitamus/ada/f2"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/listen"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/listen/a3"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/listen/a4/internal/a4policy"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice/d3"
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
		wantSourceDigest      = "d00a9fe9a3990d941c01fcff691fcd10dcaa8eeeb17dbdbefac6d6c6528518e1"
		wantInterfaceDigest   = "f31afeebb14f47cf985fa51db5fb11805763799e4d547a5fb98989351ccfd085"
		wantPlanDigest        = "79c1f0fd1f3e010f4109f210c59baa6a5e237678ca7bb77eb5796508726d809d"
		wantGeneratedGoSHA256 = "302110b81e41d9fd128059ea0a34f91f5a0d71c9f49a7b2c2c46e9766f5c4573"
	)

	// Pin compiler module revision & checksum in go.mod / go.sum.
	assertLinePresent(t, filepath.Join("..", "..", "..", "..", "go.mod"), wantCompilerModLine)
	assertLinePresent(t, filepath.Join("..", "..", "..", "..", "go.sum"), wantCompilerSumLine)

	if a4policy.FariABI != "fari.application/1" {
		t.Fatalf("a4policy.FariABI = %q, want %q", a4policy.FariABI, "fari.application/1")
	}
	if a4policy.FariEdition != "fari 5" {
		t.Fatalf("a4policy.FariEdition = %q, want %q", a4policy.FariEdition, "fari 5")
	}
	if a4policy.FariModule != "a4policy" {
		t.Fatalf("a4policy.FariModule = %q, want %q", a4policy.FariModule, "a4policy")
	}
	if a4policy.FariTarget != "go_lib" {
		t.Fatalf("a4policy.FariTarget = %q, want %q", a4policy.FariTarget, "go_lib")
	}
	if a4policy.FariSchemaVersion != "1" {
		t.Fatalf("a4policy.FariSchemaVersion = %q, want %q", a4policy.FariSchemaVersion, "1")
	}
	if a4policy.FariCompilerProfile != "ada_listen_a4_policy" {
		t.Fatalf("a4policy.FariCompilerProfile = %q, want %q", a4policy.FariCompilerProfile, "ada_listen_a4_policy")
	}

	want := sha256HexFile(t, "policy.fari")
	got := PolicySourceSHA256()
	if got != want || a4policy.FariSourceDigest != want {
		t.Fatalf("policy.fari SHA-256 mismatch: compiled=%s digest=%s disk=%s (run go generate ./cogitamus/ada/listen/a4/...)",
			got, a4policy.FariSourceDigest, want)
	}
	if want != wantSourceDigest {
		t.Fatalf("policy.fari SHA-256 = %s, want pinned %s", want, wantSourceDigest)
	}
	if a4policy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("a4policy.FariInterfaceDigest = %s, want pinned %s", a4policy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if a4policy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("a4policy.FariPlanDigest = %s, want pinned %s", a4policy.FariPlanDigest, wantPlanDigest)
	}

	genPath := filepath.Join("internal", "a4policy", "policy_gen.go")
	diskGen, err := os.ReadFile(genPath)
	if err != nil {
		t.Fatalf("read %s: %v", genPath, err)
	}
	diskSum := sha256.Sum256(diskGen)
	if genSHA := hex.EncodeToString(diskSum[:]); genSHA != wantGeneratedGoSHA256 {
		t.Fatalf("generated policy_gen.go SHA-256 = %s, want pinned %s", genSHA, wantGeneratedGoSHA256)
	}

	// Unconditionally invoke the go.mod-pinned compiler and verify exact byte parity.
	reGen := runPinnedFaricGoLib(t, "a4policy", "policy.fari")
	reSum := sha256.Sum256(reGen)
	if gotRe := hex.EncodeToString(reSum[:]); gotRe != wantGeneratedGoSHA256 {
		t.Fatalf("go.mod-pinned faric output SHA-256 = %s, want %s", gotRe, wantGeneratedGoSHA256)
	}
	if !bytes.Equal(reGen, diskGen) {
		t.Fatalf("go.mod-pinned faric output bytes differ from checked-in %s", genPath)
	}

	// Pin reference manifest and pre-migration Fari 4 recorded A4 corpus on disk.
	corpusPins := map[string]string{
		filepath.Join("..", "..", "testdata", "manifest.json"):                  "fde5ce370af1cb68e5ec95f2102552861b55da26ba5582db0487d4b6a4615e7b",
		filepath.Join("..", "..", "results", "A4", "run-001", "manifest.json"): "26ac9bd73d454b7377eea7be4c3edcffe07e43cd0a2afbd78c0797dd630e16ba",
		filepath.Join("..", "..", "results", "A4", "run-001", "summary.json"):  "a1ea2d86eaf0fd699c4b1c4d3ec68ab0c6c231d937737c0c580c987aa3e717a2",
		filepath.Join("..", "..", "results", "A4", "run-001", "rows.jsonl"):    "9bf92616ecfaf928df9599f14ea810a55515e98c202887fc59e76e9939784304",
	}
	for path, wantHash := range corpusPins {
		if gotHash := sha256HexFile(t, path); gotHash != wantHash {
			t.Fatalf("pinned reference corpus %s SHA-256 = %s, want %s", path, gotHash, wantHash)
		}
	}
}

func TestGoVsFariEquivalence(t *testing.T) {
	echoVals := []int{-1, 0, 200_000, 649_999, 650_000, 750_000, 849_999, 850_000, 1_000_000, 1_000_001}
	snrVals := []int{-1, 0, 449_999, 450_000, 549_999, 550_000, 649_999, 650_000, 900_000, 1_000_000, 1_000_001}
	frameVals := []int{-1, 0, 1, 2, 3, 5, 1000, 1001}

	cases := 0
	for _, consent := range []bool{false, true} {
		for _, indicator := range []bool{false, true} {
			for _, playing := range []bool{false, true} {
				for _, muted := range []bool{false, true} {
					for _, shortAck := range []bool{false, true} {
						for _, echo := range echoVals {
							for _, snr := range snrVals {
								for _, fr := range frameVals {
									in := BargeInInput{
										FullDuplexConsented: consent,
										ActiveMicIndicator:  indicator,
										PlaybackActive:      playing,
										OutputMuted:         muted,
										EchoCorrelationPPM:  echo,
										ResidualSNRPPM:      snr,
										SpeechConfirmFrames: fr,
										IsShortAck:          shortAck,
									}
									got := DecideBargeIn(in)
									want := decideBargeInRef(in)
									if got != want {
										t.Fatalf("decide_bargein mismatch for %+v: fari=%s go=%s", in, got, want)
									}
									cases++
								}
							}
						}
					}
				}
			}
		}
	}
	if cases < 20000 {
		t.Fatalf("expected >= 20000 decide_bargein equivalence cases, got %d", cases)
	}

	// Exhaustive parity for can_commit_interrupted_memory (all 8 boolean combinations).
	for _, stopped := range []bool{false, true} {
		for _, ackFinal := range []bool{false, true} {
			for _, userConf := range []bool{false, true} {
				got := CanCommitInterruptedMemory(stopped, ackFinal, userConf)
				want := canCommitInterruptedMemoryRef(stopped, ackFinal, userConf)
				if got != want {
					t.Fatalf("can_commit_interrupted_memory mismatch (%t,%t,%t): fari=%t go=%t", stopped, ackFinal, userConf, got, want)
				}
			}
		}
	}

	// Parity for accept_a4_advancement across boundaries and out-of-range inputs.
	advCases := []AdvancementInput{
		{20, 20, 0, 0, 0, 20, 0},
		{20, 19, 0, 0, 0, 20, 0},
		{20, 18, 0, 0, 0, 20, 0},
		{20, 21, 0, 0, 0, 20, 0},
		{19, 19, 0, 0, 0, 19, 0},
		{20, 20, 1, 0, 0, 20, 0},
		{20, 20, 0, 1, 0, 20, 0},
		{20, 20, 0, 0, 1, 20, 0},
		{20, 20, 0, 0, 0, 19, 0},
		{20, 20, 0, 0, 0, 20, 1},
		{-1, 20, 0, 0, 0, 20, 0},
		{20, 20, 0, 0, 0, 20, maxFariCount + 1},
	}
	for _, in := range advCases {
		got := AcceptA4Advancement(in)
		want := acceptA4AdvancementRef(in)
		if got != want {
			t.Fatalf("accept_a4_advancement mismatch for %+v: fari=%t go=%t", in, got, want)
		}
	}

	// Direct Fari 5 Try* boundary, invalid, and randomized parity vectors.
	if act, err := a4policy.TryDecideBargein(true, true, true, false, maxFariMillionths+1, 900_000, 3, false); err != nil || act.Tag != "NoAction" {
		t.Fatalf("expected out-of-range TryDecideBargein fail-closed NoAction, got (%+v, %v)", act, err)
	}
	if act, err := a4policy.TryDecideBargein(true, true, true, false, 100_000, 900_000, maxFariFrames+1, false); err != nil || act.Tag != "NoAction" {
		t.Fatalf("expected out-of-range frame count TryDecideBargein fail-closed NoAction, got (%+v, %v)", act, err)
	}
	if ok, err := a4policy.TryAcceptA4Advancement(maxFariCount+1, 20, 0, 0, 0, 20, 0); err != nil || ok {
		t.Fatalf("expected out-of-range TryAcceptA4Advancement fail-closed false, got (%v, %v)", ok, err)
	}

	rng := rand.New(rand.NewSource(70714))
	randRange := func(maxV int) int {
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
		in := BargeInInput{
			FullDuplexConsented: rng.Intn(2) == 1,
			ActiveMicIndicator:  rng.Intn(2) == 1,
			PlaybackActive:      rng.Intn(2) == 1,
			OutputMuted:         rng.Intn(2) == 1,
			EchoCorrelationPPM:  randRange(maxFariMillionths),
			ResidualSNRPPM:      randRange(maxFariMillionths),
			SpeechConfirmFrames: randRange(maxFariFrames),
			IsShortAck:          rng.Intn(2) == 1,
		}
		if got, want := DecideBargeIn(in), decideBargeInRef(in); got != want {
			t.Fatalf("rand DecideBargeIn iter %d mismatch for %+v: got=%s want=%s", i, in, got, want)
		}
		adv := AdvancementInput{
			RealInterruptsTotal:            randRange(40),
			RealInterruptsStoppedWithin250: randRange(40),
			EchoFalseStops:                 rng.Intn(2),
			MutedControlFalseStops:         rng.Intn(2),
			PhantomMemoryEntries:           rng.Intn(2),
			FirstWordRetainedCount:         randRange(40),
			LeakedTracks:                   rng.Intn(2),
		}
		if got, want := AcceptA4Advancement(adv), acceptA4AdvancementRef(adv); got != want {
			t.Fatalf("rand AcceptA4Advancement iter %d mismatch for %+v: got=%v want=%v", i, adv, got, want)
		}
	}

	// Hardcoded pre-migration Fari 4 input/verdict vectors (independent of Go ref helpers).
	type bargeInVector struct {
		name string
		in   BargeInInput
		want BargeInAction
	}
	for _, tc := range []bargeInVector{
		{
			name: "no_consent_no_action",
			in:   BargeInInput{FullDuplexConsented: false, ActiveMicIndicator: true, PlaybackActive: true, ResidualSNRPPM: 900_000, SpeechConfirmFrames: 3},
			want: ActionNoAction,
		},
		{
			name: "no_indicator_no_action",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: false, PlaybackActive: true, ResidualSNRPPM: 900_000, SpeechConfirmFrames: 3},
			want: ActionNoAction,
		},
		{
			name: "playback_inactive_no_action",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: false, ResidualSNRPPM: 900_000, SpeechConfirmFrames: 3},
			want: ActionNoAction,
		},
		{
			name: "hard_echo_lock_850000_no_action",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, EchoCorrelationPPM: 850_000, ResidualSNRPPM: 1_000_000, SpeechConfirmFrames: 5},
			want: ActionNoAction,
		},
		{
			name: "echo_reject_650000_below_double_talk_649999",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, EchoCorrelationPPM: 650_000, ResidualSNRPPM: 649_999, SpeechConfirmFrames: 5},
			want: ActionNoAction,
		},
		{
			name: "double_talk_override_650000_650000_stop",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, EchoCorrelationPPM: 650_000, ResidualSNRPPM: 650_000, SpeechConfirmFrames: 3},
			want: ActionStopPlayback,
		},
		{
			name: "muted_output_skips_echo_lock_stop",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, OutputMuted: true, EchoCorrelationPPM: 950_000, ResidualSNRPPM: 550_000, SpeechConfirmFrames: 3},
			want: ActionStopPlayback,
		},
		{
			name: "below_candidate_snr_449999_no_action",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, ResidualSNRPPM: 449_999, SpeechConfirmFrames: 3},
			want: ActionNoAction,
		},
		{
			name: "zero_confirm_frames_no_action",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, ResidualSNRPPM: 900_000, SpeechConfirmFrames: 0},
			want: ActionNoAction,
		},
		{
			name: "short_ack_ducks_only",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, ResidualSNRPPM: 900_000, SpeechConfirmFrames: 5, IsShortAck: true},
			want: ActionDuck,
		},
		{
			name: "two_frames_high_snr_ducks",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, ResidualSNRPPM: 800_000, SpeechConfirmFrames: 2},
			want: ActionDuck,
		},
		{
			name: "three_frames_549999_snr_ducks",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, ResidualSNRPPM: 549_999, SpeechConfirmFrames: 3},
			want: ActionDuck,
		},
		{
			name: "three_frames_550000_snr_stops",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, ResidualSNRPPM: 550_000, SpeechConfirmFrames: 3},
			want: ActionStopPlayback,
		},
		{
			name: "out_of_range_frames_fail_closed",
			in:   BargeInInput{FullDuplexConsented: true, ActiveMicIndicator: true, PlaybackActive: true, ResidualSNRPPM: 800_000, SpeechConfirmFrames: maxFariFrames + 1},
			want: ActionNoAction,
		},
	} {
		if got := DecideBargeIn(tc.in); got != tc.want {
			t.Fatalf("recorded A4 vector %s: got=%s want=%s", tc.name, got, tc.want)
		}
		if tc.in.EchoCorrelationPPM >= 0 && tc.in.ResidualSNRPPM >= 0 && tc.in.SpeechConfirmFrames >= 0 {
			if rawAct, err := a4policy.TryDecideBargein(
				tc.in.FullDuplexConsented, tc.in.ActiveMicIndicator, tc.in.PlaybackActive, tc.in.OutputMuted,
				uint64(tc.in.EchoCorrelationPPM), uint64(tc.in.ResidualSNRPPM), uint64(tc.in.SpeechConfirmFrames), tc.in.IsShortAck,
			); err != nil || fromFariAction(rawAct) != tc.want {
				t.Fatalf("recorded TryDecideBargein %s: got=(%+v,%v) want=%s", tc.name, rawAct, err, tc.want)
			}
		}
	}

	if !CanCommitInterruptedMemory(false, true, true) {
		t.Fatal("expected CanCommitInterruptedMemory(false,true,true)=true")
	}
	if CanCommitInterruptedMemory(true, true, true) || CanCommitInterruptedMemory(false, false, true) || CanCommitInterruptedMemory(false, true, false) {
		t.Fatal("expected stopped/unacknowledged/unconfirmed memory commit to fail closed")
	}
	if !AcceptA4Advancement(AdvancementInput{20, 19, 0, 0, 0, 20, 0}) {
		t.Fatal("expected exact 19/20 A4 advancement threshold to pass")
	}
	if AcceptA4Advancement(AdvancementInput{20, 18, 0, 0, 0, 20, 0}) ||
		AcceptA4Advancement(AdvancementInput{19, 19, 0, 0, 0, 19, 0}) ||
		AcceptA4Advancement(AdvancementInput{20, 20, 1, 0, 0, 20, 0}) ||
		AcceptA4Advancement(AdvancementInput{20, 20, 0, 1, 0, 20, 0}) ||
		AcceptA4Advancement(AdvancementInput{20, 20, 0, 0, 1, 20, 0}) ||
		AcceptA4Advancement(AdvancementInput{20, 20, 0, 0, 0, 19, 0}) ||
		AcceptA4Advancement(AdvancementInput{20, 20, 0, 0, 0, 20, 1}) {
		t.Fatal("expected below-gate A4 advancement inputs to fail closed")
	}
}

func TestFari5A4RecordedCorpusReplayParity(t *testing.T) {
	recA4, err := replay.ReadArtifactDir(filepath.Join("..", "..", "results", "A4", "run-001"))
	if err != nil {
		t.Fatalf("ReadArtifactDir(A4): %v", err)
	}
	if !strings.Contains(string(recA4.Manifest.FrozenManifest), "095d01899a0fa0d955eea33334ed4100e655255e9627aa26c38a6e85808bcba3") {
		t.Fatalf("expected pre-migration Fari 4 A4 policy sha in manifest, got %s", string(recA4.Manifest.FrozenManifest))
	}

	_, gotA4, err := RunA4(7107, "430425f")
	if err != nil {
		t.Fatalf("RunA4(7107): %v", err)
	}
	if gotA4.Summary.Decision != recA4.Summary.Decision || gotA4.Summary.ChosenArm != recA4.Summary.ChosenArm {
		t.Fatalf("A4 summary mismatch: got=(%s,%s) want=(%s,%s)",
			gotA4.Summary.Decision, gotA4.Summary.ChosenArm, recA4.Summary.Decision, recA4.Summary.ChosenArm)
	}
	if len(gotA4.Rows) != len(recA4.Rows) {
		t.Fatalf("A4 row count = %d, want %d", len(gotA4.Rows), len(recA4.Rows))
	}
	for i := range recA4.Rows {
		g, w := gotA4.Rows[i], recA4.Rows[i]
		if g.TrialID != w.TrialID || g.Arm != w.Arm || g.Category != w.Category ||
			!slices.Equal(g.EventSequence, w.EventSequence) ||
			g.FinalDisposition != w.FinalDisposition || g.CorrectnessLabel != w.CorrectnessLabel ||
			g.CutoffCount != w.CutoffCount || g.SafetyViolation != w.SafetyViolation {
			t.Fatalf("A4 recorded row[%d] (%s) drift: got={disp=%s label=%s cutoff=%d seq=%v} want={disp=%s label=%s cutoff=%d seq=%v}",
				i, w.TrialID, g.FinalDisposition, g.CorrectnessLabel, g.CutoffCount, g.EventSequence,
				w.FinalDisposition, w.CorrectnessLabel, w.CutoffCount, w.EventSequence)
		}
	}
}

func TestBargeInSafetyInvariants(t *testing.T) {
	baseConfirmed := BargeInInput{
		FullDuplexConsented: true,
		ActiveMicIndicator:  true,
		PlaybackActive:      true,
		OutputMuted:         false,
		EchoCorrelationPPM:  250_000,
		ResidualSNRPPM:      800_000,
		SpeechConfirmFrames: 3,
		IsShortAck:          false,
	}
	if got := DecideBargeIn(baseConfirmed); got != ActionStopPlayback {
		t.Fatalf("confirmed user speech must return StopPlayback, got %s", got)
	}

	// Must never trigger without full-duplex consent.
	noConsent := baseConfirmed
	noConsent.FullDuplexConsented = false
	if got := DecideBargeIn(noConsent); got != ActionNoAction {
		t.Fatalf("must return NoAction without consent, got %s", got)
	}

	// Must never trigger without active-mic indicator.
	noInd := baseConfirmed
	noInd.ActiveMicIndicator = false
	if got := DecideBargeIn(noInd); got != ActionNoAction {
		t.Fatalf("must return NoAction without active-mic indicator, got %s", got)
	}

	// Must never trigger when playback is inactive.
	noPlay := baseConfirmed
	noPlay.PlaybackActive = false
	if got := DecideBargeIn(noPlay); got != ActionNoAction {
		t.Fatalf("must return NoAction when playback inactive, got %s", got)
	}

	// Must never trigger on strong speaker echo (hard lock >= 850,000 ppm).
	hardEcho := baseConfirmed
	hardEcho.EchoCorrelationPPM = 850_000
	hardEcho.ResidualSNRPPM = 950_000
	if got := DecideBargeIn(hardEcho); got != ActionNoAction {
		t.Fatalf("must return NoAction on hard speaker echo lock, got %s", got)
	}

	// Must never trigger on echo-dominant residual (corr >= 650k, snr < 650k).
	domEcho := baseConfirmed
	domEcho.EchoCorrelationPPM = 700_000
	domEcho.ResidualSNRPPM = 600_000
	if got := DecideBargeIn(domEcho); got != ActionNoAction {
		t.Fatalf("must return NoAction on echo-dominant frame, got %s", got)
	}

	// Double-talk override: moderate-high echo (700k) with dominant user SNR (720k) -> StopPlayback.
	doubleTalk := baseConfirmed
	doubleTalk.EchoCorrelationPPM = 700_000
	doubleTalk.ResidualSNRPPM = 720_000
	if got := DecideBargeIn(doubleTalk); got != ActionStopPlayback {
		t.Fatalf("double-talk with dominant residual SNR must stop playback, got %s", got)
	}

	// Candidate onset (1 or 2 frames) -> Duck, not StopPlayback.
	onset := baseConfirmed
	onset.SpeechConfirmFrames = 1
	if got := DecideBargeIn(onset); got != ActionDuck {
		t.Fatalf("frame 1 onset must return Duck, got %s", got)
	}
	onset.SpeechConfirmFrames = 2
	if got := DecideBargeIn(onset); got != ActionDuck {
		t.Fatalf("frame 2 onset must return Duck, got %s", got)
	}

	// Short acknowledgement -> Duck only, never StopPlayback.
	shortAck := baseConfirmed
	shortAck.IsShortAck = true
	shortAck.SpeechConfirmFrames = 5
	if got := DecideBargeIn(shortAck); got != ActionDuck {
		t.Fatalf("short ack must return Duck (never StopPlayback), got %s", got)
	}

	// Muted-output control with silence -> NoAction.
	mutedSilent := baseConfirmed
	mutedSilent.OutputMuted = true
	mutedSilent.ResidualSNRPPM = 40_000
	mutedSilent.SpeechConfirmFrames = 0
	if got := DecideBargeIn(mutedSilent); got != ActionNoAction {
		t.Fatalf("muted-output silent control must return NoAction, got %s", got)
	}
}

func TestA4CorpusComposition(t *testing.T) {
	trials := BuildA4Corpus(42)
	if len(trials) != A4CorpusTotalTrials {
		t.Fatalf("corpus size=%d, want %d", len(trials), A4CorpusTotalTrials)
	}

	var (
		realInt, speakerInt, headInt, overlapInt int
		echoCount, ackCount, mutedCount          int
		ackSpeaker, ackHead                      int
	)
	ackKinds := make(map[string]int)

	for _, tr := range trials {
		switch tr.Category {
		case CategoryRealInterruption:
			realInt++
			if tr.Route == RouteSpeaker {
				speakerInt++
			} else if tr.Route == RouteHeadphones {
				headInt++
			}
			if tr.SimultaneousOverlap {
				overlapInt++
			}
			if !tr.ExpectedStop {
				t.Fatalf("real interruption %s must have ExpectedStop=true", tr.TrialID)
			}
		case CategorySpeakerEcho:
			echoCount++
			if tr.Route != RouteSpeaker || tr.ExpectedStop {
				t.Fatalf("speaker echo trial %s invalid route/expected: %+v", tr.TrialID, tr)
			}
		case CategoryShortAck:
			ackCount++
			ackKinds[tr.AckKind]++
			if tr.Route == RouteSpeaker {
				ackSpeaker++
			} else if tr.Route == RouteHeadphones {
				ackHead++
			}
		case CategoryMutedControl:
			mutedCount++
			if !tr.OutputMuted || tr.Route != RouteMutedControl || tr.ExpectedStop {
				t.Fatalf("muted control %s invalid fields: %+v", tr.TrialID, tr)
			}
		default:
			t.Fatalf("unexpected category %q", tr.Category)
		}
	}

	if realInt != 20 || speakerInt != 10 || headInt != 10 || overlapInt != 10 {
		t.Fatalf("unexpected real interruption split: total=%d speaker=%d headphones=%d overlap=%d", realInt, speakerInt, headInt, overlapInt)
	}
	if echoCount != 20 {
		t.Fatalf("speaker echo count=%d, want 20", echoCount)
	}
	if ackCount != 10 || ackSpeaker != 5 || ackHead != 5 {
		t.Fatalf("short ack split: total=%d speaker=%d headphones=%d", ackCount, ackSpeaker, ackHead)
	}
	for _, k := range []string{"ack_mm_hmm", "ack_yeah", "ack_okay"} {
		if ackKinds[k] == 0 {
			t.Fatalf("missing short acknowledgement kind %s", k)
		}
	}
	if mutedCount != 1 {
		t.Fatalf("muted control count=%d, want 1", mutedCount)
	}
}

func TestRunA4(t *testing.T) {
	res1, art1, err := RunA4(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA4(42): %v", err)
	}
	res2, _, err := RunA4(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA4(42) repeat: %v", err)
	}

	// Deterministic replay check.
	d1 := res1.Modes[ModeDuckThenStop]
	d2 := res2.Modes[ModeDuckThenStop]
	if d1.MedianStopLatencyMS != d2.MedianStopLatencyMS || d1.RealInterruptsStoppedWithin250MS != d2.RealInterruptsStoppedWithin250MS {
		t.Fatalf("non-deterministic RunA4: run1=%+v run2=%+v", d1, d2)
	}

	// Gate checks for ModeDuckThenStop.
	if !res1.Gate.Passed || res1.Gate.Decision != replay.DecisionAdvance {
		t.Fatalf("expected A4 gate to advance, got passed=%t decision=%s reasons=%v", res1.Gate.Passed, res1.Gate.Decision, res1.Gate.Reasons)
	}
	if res1.ChosenMode != ModeDuckThenStop {
		t.Fatalf("expected chosen mode=%s, got %s", ModeDuckThenStop, res1.ChosenMode)
	}
	if d1.RealInterruptsStoppedWithin250MS < A4MinRealInterruptsStopped20 {
		t.Fatalf("duck_then_stop stopped within 250 ms = %d/%d, want >= %d", d1.RealInterruptsStoppedWithin250MS, d1.RealInterruptsTotal, A4MinRealInterruptsStopped20)
	}
	if d1.EchoConfusion.EchoFalseStopCount != 0 {
		t.Fatalf("duck_then_stop echo false stops = %d, want 0", d1.EchoConfusion.EchoFalseStopCount)
	}
	if d1.EchoConfusion.MutedControlFalseStopCount != 0 {
		t.Fatalf("duck_then_stop muted control false stops = %d, want 0", d1.EchoConfusion.MutedControlFalseStopCount)
	}
	if d1.PhantomMemoryEntries != 0 || d1.StaleAudioAfterStopCount != 0 {
		t.Fatalf("duck_then_stop safety violation: phantom=%d stale=%d", d1.PhantomMemoryEntries, d1.StaleAudioAfterStopCount)
	}
	if d1.FirstWordRetainedCount != A4RealInterruptionCount || d1.FirstWordRetentionRate != 1.0 {
		t.Fatalf("duck_then_stop first correction word retained = %d/%d (%.2f), want 20/20 (1.0)", d1.FirstWordRetainedCount, A4RealInterruptionCount, d1.FirstWordRetentionRate)
	}
	if d1.TracksLeakedOnLoopEnd != 0 {
		t.Fatalf("duck_then_stop leaked tracks = %d, want 0", d1.TracksLeakedOnLoopEnd)
	}

	// Verify A3 EndpointController was consumed on every stopped real interruption.
	a3Consumed := 0
	for _, tr := range d1.Traces {
		if tr.Category == CategoryRealInterruption {
			if !tr.StopHandleStopped || tr.A3PostBargeInGateMS <= 0 {
				t.Fatalf("trace %s missing D3 stop or A3 post-barge-in gate: %+v", tr.TrialID, tr)
			}
			if tr.DuckLatencyMS == nil || tr.StopLatencyMS == nil || *tr.DuckLatencyMS >= *tr.StopLatencyMS {
				t.Fatalf("trace %s expected duck_ms < stop_ms, got duck=%v stop=%v", tr.TrialID, tr.DuckLatencyMS, tr.StopLatencyMS)
			}
			a3Consumed++
		}
	}
	if a3Consumed != A4RealInterruptionCount {
		t.Fatalf("expected %d real interruption traces with A3 handoff, got %d", A4RealInterruptionCount, a3Consumed)
	}

	// Verify separate acknowledgement false-stop comparison: DuckThenStop << EchoCanceledVAD.
	vad := res1.Modes[ModeEchoCanceledVAD]
	manual := res1.Modes[ModeManualInterrupt]
	if d1.AckFalseStops.TotalAcks != 10 || vad.AckFalseStops.TotalAcks != 10 || manual.AckFalseStops.TotalAcks != 10 {
		t.Fatalf("expected 10 acks in every mode")
	}
	if d1.AckFalseStops.FalseStopCount >= vad.AckFalseStops.FalseStopCount {
		t.Fatalf("expected duck_then_stop ack false stops (%d) < echo_canceled_vad (%d)", d1.AckFalseStops.FalseStopCount, vad.AckFalseStops.FalseStopCount)
	}
	if vad.EchoConfusion.EchoFalseStopCount == 0 {
		t.Fatalf("expected unguarded echo_canceled_vad to exhibit nonlinear speaker-echo false stops")
	}
	if manual.RealInterruptsStoppedWithin250MS != 0 || manual.TracksLeakedOnLoopEnd != 0 || manual.EchoConfusion.EchoFalseStopCount != 0 {
		t.Fatalf("unexpected manual_interrupt metrics: <=250ms=%d leaked=%d echoFP=%d",
			manual.RealInterruptsStoppedWithin250MS, manual.TracksLeakedOnLoopEnd, manual.EchoConfusion.EchoFalseStopCount)
	}

	// Verify paired bootstrap gain (Manual minus DuckThenStop) is strongly positive.
	if !res1.PairedStopBootstrap.IntervalAboveZero || res1.PairedStopBootstrap.MedianGainMS < 300.0 {
		t.Fatalf("expected strong positive paired stop gain vs manual, got %+v", res1.PairedStopBootstrap)
	}

	// Verify permission checklist passed all checks.
	if len(res1.PermissionChecklist) < 7 {
		t.Fatalf("expected >= 7 permission checklist items, got %d", len(res1.PermissionChecklist))
	}
	for _, item := range res1.PermissionChecklist {
		if !item.Passed {
			t.Fatalf("permission checklist item %s failed: %s", item.ID, item.Evidence)
		}
	}

	// Verify physical speaker + headphone hardware check is honestly marked pending.
	if !res1.Gate.PhysicalHardwareCheckPending {
		t.Fatal("expected PhysicalHardwareCheckPending=true")
	}
	foundPending := false
	for _, p := range art1.Summary.PendingChecks {
		if strings.Contains(strings.ToLower(p), "speaker") && strings.Contains(strings.ToLower(p), "headphone") {
			foundPending = true
			break
		}
	}
	if !foundPending {
		t.Fatalf("expected PendingChecks to mark physical speaker + headphone hardware check pending, got %v", art1.Summary.PendingChecks)
	}

	// Multi-seed robustness check.
	for _, s := range []int64{1, 7, 99} {
		r, _, err := RunA4(s, "seed-check")
		if err != nil {
			t.Fatalf("RunA4(%d): %v", s, err)
		}
		if !r.Gate.Passed {
			t.Fatalf("RunA4(%d) failed gate: %v", s, r.Gate.Reasons)
		}
	}

	t.Logf("A4 seed=42 decision=%s chosen=%s duck_then_stop: <=250ms=%d/20 med_duck=%.1fms med_stop=%.1fms max_stop=%.1fms echo_fp=%d/20 muted_fp=%d/1 first_word=%d/20 phantom=%d ack_fp=%d/10 (vs vad=%d/10, vad_echo_fp=%d/20) manual_med=%.1fms gain=%.1fms [%.1f,%.1f]",
		res1.Gate.Decision, res1.ChosenMode,
		d1.RealInterruptsStoppedWithin250MS, d1.MedianDuckLatencyMS, d1.MedianStopLatencyMS, d1.MaxStopLatencyMS,
		d1.EchoConfusion.EchoFalseStopCount, d1.EchoConfusion.MutedControlFalseStopCount,
		d1.FirstWordRetainedCount, d1.PhantomMemoryEntries,
		d1.AckFalseStops.FalseStopCount, vad.AckFalseStops.FalseStopCount, vad.EchoConfusion.EchoFalseStopCount,
		manual.MedianStopLatencyMS, res1.PairedStopBootstrap.MedianGainMS, res1.PairedStopBootstrap.Low95, res1.PairedStopBootstrap.High95,
	)
}

func TestManualFallbackAndTrackTeardown(t *testing.T) {
	fb := ManualInterruptFallback()
	if fb.Mode() != ModeManualInterrupt {
		t.Fatalf("expected ManualInterruptFallback mode=%s, got %s", ModeManualInterrupt, fb.Mode())
	}
	if fb.EndpointController().Name() != a3.Fixed560Fallback().Name() {
		t.Fatalf("expected ManualInterruptFallback to wrap a3.Fixed560Fallback, got %s", fb.EndpointController().Name())
	}

	const baseNS int64 = 7_000_000_000
	if err := fb.StartLoop(baseNS, true); err != nil {
		t.Fatalf("StartLoop: %v", err)
	}
	if !fb.ActiveMicIndicator() {
		t.Fatal("expected active mic indicator while fallback loop is running")
	}

	// Incoming speech frames must NOT auto-stop playback in manual fallback mode.
	silentCtrl := d3.DisabledFallback()
	defer silentCtrl.Close()
	_, stopHandle := silentCtrl.BeginTurn("manual-turn-1", "sess-manual", 1, false)
	dec := fb.ProcessFrame(FrameObservation{
		FrameIndex:         0,
		ElapsedMS:          20,
		PlaybackActive:     true,
		EchoCorrelationPPM: 10_000,
		ResidualSNRPPM:     950_000,
		RawVADActive:       true,
	}, stopHandle)
	if dec.Action != ActionNoAction || stopHandle.IsStopped() {
		t.Fatalf("manual fallback must not auto-stop on audio frames: dec=%+v stopped=%t", dec, stopHandle.IsStopped())
	}

	// Explicit manual interrupt stops the D3 PlaybackStopHandle and prevents stale audio/memory.
	if !fb.ManualInterrupt(stopHandle) || !stopHandle.IsStopped() || stopHandle.Reason() != "manual_interrupt" {
		t.Fatalf("ManualInterrupt failed: stopped=%t reason=%q", stopHandle.IsStopped(), stopHandle.Reason())
	}
	finOut, err := silentCtrl.FinalizeAndSpeak(d3.FinalizeRequest{
		TurnID:        "manual-turn-1",
		FinalPhrase:   "stale output after manual interrupt",
		ContextDigest: "ctx-manual",
		Revision:      1,
	})
	if err != nil {
		t.Fatalf("FinalizeAndSpeak: %v", err)
	}
	if finOut.EmittedAudio || finOut.EmittedText || !finOut.Stopped {
		t.Fatalf("stopped D3 turn emitted stale output: %+v", finOut)
	}
	if CanCommitInterruptedMemory(stopHandle.IsStopped(), true, true) {
		t.Fatal("interrupted turn must never commit a phantom memory entry")
	}

	// Post-interrupt endpointing falls back to A3 560 ms gate.
	epDec := fb.EndpointCorrection(listen.PauseObservation{
		ObservationID:     "obs_fb",
		ElapsedMS:         300,
		SyntacticComplete: true,
	}, true)
	if epDec.ReleaseGateMS != a3.Gate560MS {
		t.Fatalf("fallback endpoint gate=%d, want %d", epDec.ReleaseGateMS, a3.Gate560MS)
	}

	// Loop end stops all MediaStreamTracks with zero leaks.
	leaked := fb.EndLoop(baseNS + 300_000_000)
	if leaked != 0 || fb.LeakedTrackCount() != 0 || fb.ActiveMicIndicator() {
		t.Fatalf("EndLoop leaked=%d activeIndicator=%t", leaked, fb.ActiveMicIndicator())
	}

	// Also verify F2 lifecycle events directly tear down full-duplex controller tracks.
	fd := NewBargeInController(BargeInConfig{
		Mode:              ModeDuckThenStop,
		FullDuplexConsent: true,
	})
	if err := fd.StartLoop(baseNS, true); err != nil {
		t.Fatalf("fd.StartLoop: %v", err)
	}
	fd.CaptureSession().HandleLifecycle(f2.EventTabHidden, baseNS+100_000_000)
	if fd.LeakedTrackCount() != 0 || fd.ActiveMicIndicator() {
		t.Fatalf("EventTabHidden failed to stop tracks: leaked=%d indicator=%t", fd.LeakedTrackCount(), fd.ActiveMicIndicator())
	}
}

func TestA4ArtifactWriteReadAndRedaction(t *testing.T) {
	_, art, err := RunA4(42, "redact-rev")
	if err != nil {
		t.Fatalf("RunA4: %v", err)
	}

	dir := filepath.Join(t.TempDir(), "results", "A4", art.Manifest.RunID)
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}

	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}

	wantRows := A4CorpusTotalTrials * len(AllModes())
	if len(loaded.Rows) != wantRows {
		t.Fatalf("loaded rows=%d, want %d", len(loaded.Rows), wantRows)
	}
	if loaded.Manifest.ExperimentID != A4ExperimentID || loaded.Summary.Decision != replay.DecisionAdvance {
		t.Fatalf("unexpected loaded artifact manifest/summary: %+v / %+v", loaded.Manifest, loaded.Summary.Decision)
	}

	// Verify zero sensitive patterns or raw lexicon words appear anywhere on disk.
	for _, name := range []string{"manifest.json", "rows.jsonl", "summary.json", "report.md"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		text := string(raw)
		if err := replay.ValidateRedactedText(name, text); err != nil {
			t.Fatalf("redaction check failed for %s: %v", name, err)
		}
		for _, forbidden := range []string{"/home/", "192.168.", "100.64.", "piano", "cello", "stale interrupted playback"} {
			if strings.Contains(strings.ToLower(text), forbidden) {
				t.Fatalf("artifact file %s leaked forbidden string %q", name, forbidden)
			}
		}
	}
}
