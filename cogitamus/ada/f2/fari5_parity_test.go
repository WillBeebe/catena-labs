package f2_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/f2"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/f2/internal/f2policy"
)

const (
	f2PinnedCompilerDep       = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2"
	f2PinnedFari4GitRev       = "091f2fba48e242e87b378597a6c646967b0fc758"
	f2PinnedFari4SourceSHA256 = "7a4639ac1e945f0e0e22acb458d5a82d87195f0d728fdd2405274e1c54147de0"
	f2PinnedFari4GenSHA256    = "b11e00b82d8c511229f89ecc09f5a4738ee8ddbe3d2f0446d90347f050397f6e"

	f2PinnedFari5SourceDigest    = "5173573dc5e65b2781c6cd1bac712c71f89453936381f88a2988a107f4651909"
	f2PinnedFari5InterfaceDigest = "7f9463eebf9f96961eece4210b29512425d9e4ed364ada52f3d236de90f3d3b0"
	f2PinnedFari5PlanDigest      = "1ad839cfbf69840856f0322c5b635b54b34f1afb5dc05346f7e1f85ee2c70b1a"
	f2PinnedFari5GenSHA256       = "ba1faca9f3a6adea1be79cca007fbef2c3c8f778a8dbe2b867cdcbb1e96103b6"
	f2PinnedCorpusSHA256         = "bd26415510c6b736857fe1d3424040d4f014608cff1eefeceada03f5025a1377"
)

type f2RefCorpus struct {
	SchemaVersion        string `json:"schema_version"`
	Package              string `json:"package"`
	Fari4GitRevision     string `json:"fari4_git_revision"`
	Fari4SourceSHA256    string `json:"fari4_source_sha256"`
	Fari4GeneratedSHA256 string `json:"fari4_generated_sha256"`
	CanConfirmReady      []struct {
		TrackLive           bool `json:"track_live"`
		TrackEnabled        bool `json:"track_enabled"`
		TrackUnmuted        bool `json:"track_unmuted"`
		ContextRunning      bool `json:"context_running"`
		TimestampsAdvancing bool `json:"timestamps_advancing"`
		ConfirmedFrames     int  `json:"confirmed_frames"`
		RequiredFrames      int  `json:"required_frames"`
		NonZeroProgress     bool `json:"non_zero_progress"`
		Canceled            bool `json:"canceled"`
		EpochMatch          bool `json:"epoch_match"`
		WantWrapper         bool `json:"want_wrapper"`
		HasDirect           bool `json:"has_direct"`
		WantDirect          bool `json:"want_direct"`
		Fari4Err            bool `json:"fari4_err"`
	} `json:"can_confirm_ready"`
	CanShowListening []struct {
		ReadyConfirmed   bool `json:"ready_confirmed"`
		Canceled         bool `json:"canceled"`
		PermissionDenied bool `json:"permission_denied"`
		EpochMatch       bool `json:"epoch_match"`
		ActiveTurn       bool `json:"active_turn"`
		Want             bool `json:"want"`
		Fari4Err         bool `json:"fari4_err"`
	} `json:"can_show_listening"`
	CanPlayReadyTone []struct {
		ToneEnabled      bool `json:"tone_enabled"`
		ToneMuted        bool `json:"tone_muted"`
		ReadyConfirmed   bool `json:"ready_confirmed"`
		CaptureLive      bool `json:"capture_live"`
		Canceled         bool `json:"canceled"`
		PermissionDenied bool `json:"permission_denied"`
		EpochMatch       bool `json:"epoch_match"`
		Want             bool `json:"want"`
		Fari4Err         bool `json:"fari4_err"`
	} `json:"can_play_ready_tone"`
	ShouldReleaseTracks []struct {
		SingleTurnDone      bool `json:"single_turn_done"`
		ContinuousMode      bool `json:"continuous_mode"`
		ContinuousConsented bool `json:"continuous_consented"`
		Ended               bool `json:"ended"`
		TabHidden           bool `json:"tab_hidden"`
		Navigated           bool `json:"navigated"`
		RouteChanged        bool `json:"route_changed"`
		PermissionLost      bool `json:"permission_lost"`
		DeviceError         bool `json:"device_error"`
		Canceled            bool `json:"canceled"`
		Want                bool `json:"want"`
		Fari4Err            bool `json:"fari4_err"`
	} `json:"should_release_tracks"`
	ShouldStopLateTrack []struct {
		Canceled      bool `json:"canceled"`
		EpochMatch    bool `json:"epoch_match"`
		SessionActive bool `json:"session_active"`
		Want          bool `json:"want"`
		Fari4Err      bool `json:"fari4_err"`
	} `json:"should_stop_late_track"`
	IsProlongedZeroStall []struct {
		ZeroFrames      int  `json:"zero_frames"`
		ThresholdFrames int  `json:"threshold_frames"`
		HasAnyNonZero   bool `json:"has_any_non_zero"`
		WantWrapper     bool `json:"want_wrapper"`
		HasDirect       bool `json:"has_direct"`
		WantDirect      bool `json:"want_direct"`
		Fari4Err        bool `json:"fari4_err"`
	} `json:"is_prolonged_zero_stall"`
	ShouldTimeoutStartup []struct {
		ElapsedMS      int  `json:"elapsed_ms"`
		BudgetMS       int  `json:"budget_ms"`
		ReadyConfirmed bool `json:"ready_confirmed"`
		Canceled       bool `json:"canceled"`
		WantWrapper    bool `json:"want_wrapper"`
		HasDirect      bool `json:"has_direct"`
		WantDirect     bool `json:"want_direct"`
		Fari4Err       bool `json:"fari4_err"`
	} `json:"should_timeout_startup"`
	CanSubmitTurn []struct {
		HasUserSpeech  bool `json:"has_user_speech"`
		CueEchoOnly    bool `json:"cue_echo_only"`
		ReadyConfirmed bool `json:"ready_confirmed"`
		Canceled       bool `json:"canceled"`
		EpochMatch     bool `json:"epoch_match"`
		Want           bool `json:"want"`
		Fari4Err       bool `json:"fari4_err"`
	} `json:"can_submit_turn"`
	ShouldDropBetweenTurn []struct {
		ContinuousMode bool `json:"continuous_mode"`
		BetweenTurns   bool `json:"between_turns"`
		Want           bool `json:"want"`
		Fari4Err       bool `json:"fari4_err"`
	} `json:"should_drop_between_turn_audio"`
	IsRecoverableOnset []struct {
		SpeechStartNS         int64 `json:"speech_start_ns"`
		FirstAvailableFrameNS int64 `json:"first_available_frame_ns"`
		Want                  bool  `json:"want"`
		Fari4Err              bool  `json:"fari4_err"`
	} `json:"is_recoverable_onset"`
}

func f2SHA256File(t *testing.T, path string) (string, []byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), raw
}

func TestFari5F2Pins(t *testing.T) {
	goModRaw, err := os.ReadFile("../../../go.mod")
	if err != nil {
		t.Fatalf("read pinned ../../../go.mod: %v", err)
	}
	if !strings.Contains(string(goModRaw), f2PinnedCompilerDep) {
		t.Fatalf("../../../go.mod missing pinned compiler requirement %q", f2PinnedCompilerDep)
	}
	if f2policy.FariABI != "fari.application/1" {
		t.Fatalf("FariABI=%q want fari.application/1", f2policy.FariABI)
	}
	if f2policy.FariEdition != "fari 5" {
		t.Fatalf("FariEdition=%q want fari 5", f2policy.FariEdition)
	}
	if f2policy.FariModule != "f2policy" {
		t.Fatalf("FariModule=%q want f2policy", f2policy.FariModule)
	}
	if f2policy.FariTarget != "go_lib" {
		t.Fatalf("FariTarget=%q want go_lib", f2policy.FariTarget)
	}
	if f2policy.FariSchemaVersion != "1" {
		t.Fatalf("FariSchemaVersion=%q want 1", f2policy.FariSchemaVersion)
	}
	if f2policy.FariCompilerProfile != "ada_f2_policy" {
		t.Fatalf("FariCompilerProfile=%q want ada_f2_policy", f2policy.FariCompilerProfile)
	}

	srcHash, srcRaw := f2SHA256File(t, "policy.fari")
	if !strings.HasPrefix(strings.TrimSpace(string(srcRaw)), "fari 5") {
		t.Fatalf("policy.fari must start with 'fari 5'")
	}
	if srcHash != f2PinnedFari5SourceDigest || f2policy.FariSourceDigest != f2PinnedFari5SourceDigest || f2.PolicySourceSHA256() != f2PinnedFari5SourceDigest {
		t.Fatalf("source digest pin mismatch: disk=%s gen=%s wrapper=%s pinned=%s",
			srcHash, f2policy.FariSourceDigest, f2.PolicySourceSHA256(), f2PinnedFari5SourceDigest)
	}
	if f2policy.FariInterfaceDigest != f2PinnedFari5InterfaceDigest {
		t.Fatalf("FariInterfaceDigest=%s want %s", f2policy.FariInterfaceDigest, f2PinnedFari5InterfaceDigest)
	}
	if f2policy.FariPlanDigest != f2PinnedFari5PlanDigest {
		t.Fatalf("FariPlanDigest=%s want %s", f2policy.FariPlanDigest, f2PinnedFari5PlanDigest)
	}
	genHash, committed := f2SHA256File(t, "internal/f2policy/policy_gen.go")
	if genHash != f2PinnedFari5GenSHA256 {
		t.Fatalf("policy_gen.go SHA-256=%s want pinned %s (run go generate ./cogitamus/ada/f2)", genHash, f2PinnedFari5GenSHA256)
	}

	env := append(os.Environ(), "GOWORK=off")
	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}
	cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "f2policy", "-o", "-", "policy.fari")
	cmd.Env = env
	regen, err := cmd.Output()
	if err != nil {
		t.Fatalf("pinned faric app deterministic regeneration failed: %v", err)
	}
	if !bytes.Equal(regen, committed) {
		t.Fatalf("internal/f2policy/policy_gen.go out of sync with policy.fari under pinned compiler (re-run go generate ./cogitamus/ada/f2)")
	}
}

func TestFari5F2ReplayHEADFari4Corpus(t *testing.T) {
	corpusHash, raw := f2SHA256File(t, "testdata/fari4_reference_vectors.json")
	if corpusHash != f2PinnedCorpusSHA256 {
		t.Fatalf("corpus SHA-256=%s want pinned %s", corpusHash, f2PinnedCorpusSHA256)
	}
	var c f2RefCorpus
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("unmarshal f2 corpus: %v", err)
	}
	if c.Fari4GitRevision != f2PinnedFari4GitRev || c.Fari4SourceSHA256 != f2PinnedFari4SourceSHA256 || c.Fari4GeneratedSHA256 != f2PinnedFari4GenSHA256 {
		t.Fatalf("HEAD Fari 4 corpus header mismatch")
	}

	readyErrCount := 0
	for i, v := range c.CanConfirmReady {
		gotW := f2.CanConfirmReady(v.TrackLive, v.TrackEnabled, v.TrackUnmuted, v.ContextRunning, v.TimestampsAdvancing, v.ConfirmedFrames, v.RequiredFrames, v.NonZeroProgress, v.Canceled, v.EpochMatch)
		if gotW != v.WantWrapper {
			t.Fatalf("can_confirm_ready[%d] wrapper=%v want=%v", i, gotW, v.WantWrapper)
		}
		if v.HasDirect {
			gotD, err := f2policy.TryCanConfirmReady(v.TrackLive, v.TrackEnabled, v.TrackUnmuted, v.ContextRunning, v.TimestampsAdvancing, uint64(v.ConfirmedFrames), uint64(v.RequiredFrames), v.NonZeroProgress, v.Canceled, v.EpochMatch)
			if err != nil {
				t.Fatalf("can_confirm_ready[%d] direct trap: %v", i, err)
			}
			if v.Fari4Err {
				readyErrCount++
				if gotD.Ok || gotD.Err != f2policy.RangeError_CountOutOfRange() {
					t.Fatalf("can_confirm_ready[%d] expected Err(CountOutOfRange), got Ok=%v Val=%v Err=%v", i, gotD.Ok, gotD.Val, gotD.Err)
				}
			} else if !gotD.Ok || gotD.Val != v.WantDirect {
				t.Fatalf("can_confirm_ready[%d] direct=(Ok:%v,Val:%v,Err:%v) want=Ok(%v)", i, gotD.Ok, gotD.Val, gotD.Err, v.WantDirect)
			}
		}
	}
	if readyErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in can_confirm_ready corpus")
	}

	for i, v := range c.CanShowListening {
		gotW := f2.CanShowListening(v.ReadyConfirmed, v.Canceled, v.PermissionDenied, v.EpochMatch, v.ActiveTurn)
		gotD, err := f2policy.TryCanShowListening(v.ReadyConfirmed, v.Canceled, v.PermissionDenied, v.EpochMatch, v.ActiveTurn)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("can_show_listening[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}
	for i, v := range c.CanPlayReadyTone {
		gotW := f2.CanPlayReadyTone(v.ToneEnabled, v.ToneMuted, v.ReadyConfirmed, v.CaptureLive, v.Canceled, v.PermissionDenied, v.EpochMatch)
		gotD, err := f2policy.TryCanPlayReadyTone(v.ToneEnabled, v.ToneMuted, v.ReadyConfirmed, v.CaptureLive, v.Canceled, v.PermissionDenied, v.EpochMatch)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("can_play_ready_tone[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}
	for i, v := range c.ShouldReleaseTracks {
		gotW := f2.ShouldReleaseTracks(v.SingleTurnDone, v.ContinuousMode, v.ContinuousConsented, v.Ended, v.TabHidden, v.Navigated, v.RouteChanged, v.PermissionLost, v.DeviceError, v.Canceled)
		gotD, err := f2policy.TryShouldReleaseTracks(v.SingleTurnDone, v.ContinuousMode, v.ContinuousConsented, v.Ended, v.TabHidden, v.Navigated, v.RouteChanged, v.PermissionLost, v.DeviceError, v.Canceled)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("should_release_tracks[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}
	for i, v := range c.ShouldStopLateTrack {
		gotW := f2.ShouldStopLateTrack(v.Canceled, v.EpochMatch, v.SessionActive)
		gotD, err := f2policy.TryShouldStopLateTrack(v.Canceled, v.EpochMatch, v.SessionActive)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("should_stop_late_track[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}

	stallErrCount := 0
	for i, v := range c.IsProlongedZeroStall {
		gotW := f2.IsProlongedZeroStall(v.ZeroFrames, v.ThresholdFrames, v.HasAnyNonZero)
		if gotW != v.WantWrapper {
			t.Fatalf("is_prolonged_zero_stall[%d] wrap=%v want=%v", i, gotW, v.WantWrapper)
		}
		if v.HasDirect {
			gotD, err := f2policy.TryIsProlongedZeroStall(uint64(v.ZeroFrames), uint64(v.ThresholdFrames), v.HasAnyNonZero)
			if err != nil {
				t.Fatalf("is_prolonged_zero_stall[%d] direct trap: %v", i, err)
			}
			if v.Fari4Err {
				stallErrCount++
				if gotD.Ok || gotD.Err != f2policy.RangeError_CountOutOfRange() {
					t.Fatalf("is_prolonged_zero_stall[%d] expected Err(CountOutOfRange), got Ok=%v Val=%v Err=%v", i, gotD.Ok, gotD.Val, gotD.Err)
				}
			} else if !gotD.Ok || gotD.Val != v.WantDirect {
				t.Fatalf("is_prolonged_zero_stall[%d] direct=(Ok:%v,Val:%v,Err:%v) want=Ok(%v)", i, gotD.Ok, gotD.Val, gotD.Err, v.WantDirect)
			}
		}
	}
	if stallErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in is_prolonged_zero_stall corpus")
	}

	timeoutErrCount := 0
	for i, v := range c.ShouldTimeoutStartup {
		gotW := f2.ShouldTimeoutStartup(v.ElapsedMS, v.BudgetMS, v.ReadyConfirmed, v.Canceled)
		if gotW != v.WantWrapper {
			t.Fatalf("should_timeout_startup[%d] wrap=%v want=%v", i, gotW, v.WantWrapper)
		}
		if v.HasDirect {
			gotD, err := f2policy.TryShouldTimeoutStartup(uint64(v.ElapsedMS), uint64(v.BudgetMS), v.ReadyConfirmed, v.Canceled)
			if err != nil {
				t.Fatalf("should_timeout_startup[%d] direct trap: %v", i, err)
			}
			if v.Fari4Err {
				timeoutErrCount++
				if gotD.Ok || gotD.Err != f2policy.RangeError_MillisOutOfRange() {
					t.Fatalf("should_timeout_startup[%d] expected Err(MillisOutOfRange), got Ok=%v Val=%v Err=%v", i, gotD.Ok, gotD.Val, gotD.Err)
				}
			} else if !gotD.Ok || gotD.Val != v.WantDirect {
				t.Fatalf("should_timeout_startup[%d] direct=(Ok:%v,Val:%v,Err:%v) want=Ok(%v)", i, gotD.Ok, gotD.Val, gotD.Err, v.WantDirect)
			}
		}
	}
	if timeoutErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in should_timeout_startup corpus")
	}

	for i, v := range c.CanSubmitTurn {
		gotW := f2.CanSubmitTurn(v.HasUserSpeech, v.CueEchoOnly, v.ReadyConfirmed, v.Canceled, v.EpochMatch)
		gotD, err := f2policy.TryCanSubmitTurn(v.HasUserSpeech, v.CueEchoOnly, v.ReadyConfirmed, v.Canceled, v.EpochMatch)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("can_submit_turn[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}
	for i, v := range c.ShouldDropBetweenTurn {
		gotW := f2.ShouldDropBetweenTurnAudio(v.ContinuousMode, v.BetweenTurns)
		gotD, err := f2policy.TryShouldDropBetweenTurnAudio(v.ContinuousMode, v.BetweenTurns)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("should_drop_between_turn_audio[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}
	for i, v := range c.IsRecoverableOnset {
		gotW := f2.IsRecoverableOnset(v.SpeechStartNS, v.FirstAvailableFrameNS)
		gotD, err := f2policy.TryIsRecoverableOnset(v.SpeechStartNS >= v.FirstAvailableFrameNS)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("is_recoverable_onset[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}

	// Explicit 3-state distinction: in-range Ok(false) vs out-of-range Err(RangeError).
	if r, err := f2policy.TryShouldTimeoutStartup(2999, 3000, false, false); err != nil || !r.Ok || r.Val {
		t.Fatalf("TryShouldTimeoutStartup(2999,3000)=(%+v,%v) want Ok(false)", r, err)
	}
	if r, err := f2policy.TryShouldTimeoutStartup(3_600_001, 3000, false, false); err != nil || r.Ok || r.Err != f2policy.RangeError_MillisOutOfRange() {
		t.Fatalf("TryShouldTimeoutStartup(3600001,3000)=(%+v,%v) want Err(MillisOutOfRange)", r, err)
	}
}
