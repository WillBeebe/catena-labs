package capture

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture/internal/capolicy"
)

const (
	capPinnedCompilerDep       = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2"
	capPinnedFari4GitRev       = "091f2fba48e242e87b378597a6c646967b0fc758"
	capPinnedFari4SourceSHA256 = "74d2175fb41c5fea2402da79c6e25f48751aac919c96d265b2427687ea1a7ec0"
	capPinnedFari4GenSHA256    = "550507e7dee5bbf9f95f039deb2e47fc2eba568ea6b3ee61a26a3549968c38d0"

	capPinnedFari5SourceDigest    = "8f26643edbee6ee7a9d88fb8bb6e3c23f630d1d5da436ea43190fca471a23ccc"
	capPinnedFari5InterfaceDigest = "98a9d73ebbc61240ed59f4a3902b60dc520a4b413d36e00c202a6730c9d58d56"
	capPinnedFari5PlanDigest      = "72ffe512864d533ea0b2d19d03da5c38f874485f259a3cc7b21f56af52e7a864"
	capPinnedFari5GenSHA256       = "09507de886c2d1804865c7098fc7aa5757f0e861fb09ac04fc97cdf5b5abab3c"
	capPinnedCorpusSHA256         = "1c07f68afcfcc1f6faccf126846b9d191928e7712a584eb05d580e8ab49bc088"
)

type captureRefCorpus struct {
	SchemaVersion        string `json:"schema_version"`
	Package              string `json:"package"`
	Fari4GitRevision     string `json:"fari4_git_revision"`
	Fari4SourceSHA256    string `json:"fari4_source_sha256"`
	Fari4GeneratedSHA256 string `json:"fari4_generated_sha256"`
	CanPreview           []struct {
		Enabled       bool `json:"enabled"`
		Consented     bool `json:"consented"`
		SpeechActive  bool `json:"speech_active"`
		VoicedFrames  int  `json:"voiced_frames"`
		SilenceMS     int  `json:"silence_ms"`
		TriggerMS     int  `json:"trigger_ms"`
		Attempts      int  `json:"attempts"`
		MaxAttempts   int  `json:"max_attempts"`
		PreviewActive bool `json:"preview_active"`
		AckPending    bool `json:"ack_pending"`
		WantWrapper   bool `json:"want_wrapper"`
		HasDirect     bool `json:"has_direct"`
		WantDirect    bool `json:"want_direct"`
		Fari4Err      bool `json:"fari4_err"`
	} `json:"can_preview"`
	ShouldRevoke []struct {
		PreviewActive bool `json:"preview_active"`
		FrameVoiced   bool `json:"frame_voiced"`
		Want          bool `json:"want"`
		Fari4Err      bool `json:"fari4_err"`
	} `json:"should_revoke"`
	EndpointReached []struct {
		SpeechActive bool `json:"speech_active"`
		SilenceMS    int  `json:"silence_ms"`
		GateMS       int  `json:"gate_ms"`
		WantWrapper  bool `json:"want_wrapper"`
		HasDirect    bool `json:"has_direct"`
		WantDirect   bool `json:"want_direct"`
		Fari4Err     bool `json:"fari4_err"`
	} `json:"endpoint_reached"`
	IsEligibleForSpec []struct {
		SourceMic         bool `json:"source_mic"`
		PrivateRoute      bool `json:"private_route"`
		AckPending        bool `json:"ack_pending"`
		BackendCompatible bool `json:"backend_compatible"`
		Want              bool `json:"want"`
		Fari4Err          bool `json:"fari4_err"`
	} `json:"is_eligible_for_speculation"`
}

func capSHA256File(t *testing.T, path string) (string, []byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), raw
}

func TestFari5CapturePins(t *testing.T) {
	goModRaw, err := os.ReadFile("../../../go.mod")
	if err != nil {
		t.Fatalf("read pinned ../../../go.mod: %v", err)
	}
	if !strings.Contains(string(goModRaw), capPinnedCompilerDep) {
		t.Fatalf("../../../go.mod missing pinned compiler requirement %q", capPinnedCompilerDep)
	}
	if capolicy.FariABI != "fari.application/1" {
		t.Fatalf("FariABI=%q want fari.application/1", capolicy.FariABI)
	}
	if capolicy.FariEdition != "fari 5" {
		t.Fatalf("FariEdition=%q want fari 5", capolicy.FariEdition)
	}
	if capolicy.FariModule != "capolicy" {
		t.Fatalf("FariModule=%q want capolicy", capolicy.FariModule)
	}
	if capolicy.FariTarget != "go_lib" {
		t.Fatalf("FariTarget=%q want go_lib", capolicy.FariTarget)
	}
	if capolicy.FariSchemaVersion != "1" {
		t.Fatalf("FariSchemaVersion=%q want 1", capolicy.FariSchemaVersion)
	}
	if capolicy.FariCompilerProfile != "ada_capture_policy" {
		t.Fatalf("FariCompilerProfile=%q want ada_capture_policy", capolicy.FariCompilerProfile)
	}

	srcHash, srcRaw := capSHA256File(t, "policy.fari")
	if !strings.HasPrefix(strings.TrimSpace(string(srcRaw)), "fari 5") {
		t.Fatalf("policy.fari must start with 'fari 5'")
	}
	if srcHash != capPinnedFari5SourceDigest || capolicy.FariSourceDigest != capPinnedFari5SourceDigest || PolicySourceSHA256() != capPinnedFari5SourceDigest {
		t.Fatalf("source digest pin mismatch: disk=%s gen=%s wrapper=%s pinned=%s",
			srcHash, capolicy.FariSourceDigest, PolicySourceSHA256(), capPinnedFari5SourceDigest)
	}
	if capolicy.FariInterfaceDigest != capPinnedFari5InterfaceDigest {
		t.Fatalf("FariInterfaceDigest=%s want %s", capolicy.FariInterfaceDigest, capPinnedFari5InterfaceDigest)
	}
	if capolicy.FariPlanDigest != capPinnedFari5PlanDigest {
		t.Fatalf("FariPlanDigest=%s want %s", capolicy.FariPlanDigest, capPinnedFari5PlanDigest)
	}
	genHash, committed := capSHA256File(t, "internal/capolicy/policy_gen.go")
	if genHash != capPinnedFari5GenSHA256 {
		t.Fatalf("policy_gen.go SHA-256=%s want pinned %s (run go generate ./cogitamus/ada/capture)", genHash, capPinnedFari5GenSHA256)
	}

	env := append(os.Environ(), "GOWORK=off")
	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}
	cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "capolicy", "-o", "-", "policy.fari")
	cmd.Env = env
	regen, err := cmd.Output()
	if err != nil {
		t.Fatalf("pinned faric app deterministic regeneration failed: %v", err)
	}
	if !bytes.Equal(regen, committed) {
		t.Fatalf("internal/capolicy/policy_gen.go out of sync with policy.fari under pinned compiler (re-run go generate ./cogitamus/ada/capture)")
	}
}

func TestFari5CaptureReplayHEADFari4Corpus(t *testing.T) {
	corpusHash, raw := capSHA256File(t, "testdata/fari4_reference_vectors.json")
	if corpusHash != capPinnedCorpusSHA256 {
		t.Fatalf("corpus SHA-256=%s want pinned %s", corpusHash, capPinnedCorpusSHA256)
	}
	var c captureRefCorpus
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("unmarshal capture corpus: %v", err)
	}
	if c.Fari4GitRevision != capPinnedFari4GitRev || c.Fari4SourceSHA256 != capPinnedFari4SourceSHA256 || c.Fari4GeneratedSHA256 != capPinnedFari4GenSHA256 {
		t.Fatalf("HEAD Fari 4 corpus header mismatch")
	}

	previewErrCount := 0
	for i, v := range c.CanPreview {
		gotW := CanPreview(v.Enabled, v.Consented, v.SpeechActive, v.VoicedFrames, v.SilenceMS, v.TriggerMS, v.Attempts, v.MaxAttempts, v.PreviewActive, v.AckPending)
		if gotW != v.WantWrapper {
			t.Fatalf("can_preview[%d] wrap=%v want=%v", i, gotW, v.WantWrapper)
		}
		if v.HasDirect {
			gotD, err := capolicy.TryCanPreview(v.Enabled, v.Consented, v.SpeechActive, uint64(v.VoicedFrames), uint64(v.SilenceMS), uint64(v.TriggerMS), uint64(v.Attempts), uint64(v.MaxAttempts), v.PreviewActive, v.AckPending)
			if err != nil {
				t.Fatalf("can_preview[%d] direct trap: %v", i, err)
			}
			if v.Fari4Err {
				previewErrCount++
				if gotD.Ok || (gotD.Err != capolicy.RangeError_CountOutOfRange() && gotD.Err != capolicy.RangeError_MillisOutOfRange()) {
					t.Fatalf("can_preview[%d] expected Err(RangeError), got Ok=%v Val=%v Err=%v", i, gotD.Ok, gotD.Val, gotD.Err)
				}
			} else if !gotD.Ok || gotD.Val != v.WantDirect {
				t.Fatalf("can_preview[%d] direct=(Ok:%v,Val:%v,Err:%v) want=Ok(%v)", i, gotD.Ok, gotD.Val, gotD.Err, v.WantDirect)
			}
		}
	}
	if previewErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in can_preview corpus")
	}

	for i, v := range c.ShouldRevoke {
		gotW := ShouldRevoke(v.PreviewActive, v.FrameVoiced)
		gotD, err := capolicy.TryShouldRevoke(v.PreviewActive, v.FrameVoiced)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("should_revoke[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}

	endpointErrCount := 0
	for i, v := range c.EndpointReached {
		gotW := EndpointReached(v.SpeechActive, v.SilenceMS, v.GateMS)
		if gotW != v.WantWrapper {
			t.Fatalf("endpoint_reached[%d] wrap=%v want=%v", i, gotW, v.WantWrapper)
		}
		if v.HasDirect {
			gotD, err := capolicy.TryEndpointReached(v.SpeechActive, uint64(v.SilenceMS), uint64(v.GateMS))
			if err != nil {
				t.Fatalf("endpoint_reached[%d] direct trap: %v", i, err)
			}
			if v.Fari4Err {
				endpointErrCount++
				if gotD.Ok || gotD.Err != capolicy.RangeError_MillisOutOfRange() {
					t.Fatalf("endpoint_reached[%d] expected Err(MillisOutOfRange), got Ok=%v Val=%v Err=%v", i, gotD.Ok, gotD.Val, gotD.Err)
				}
			} else if !gotD.Ok || gotD.Val != v.WantDirect {
				t.Fatalf("endpoint_reached[%d] direct=(Ok:%v,Val:%v,Err:%v) want=Ok(%v)", i, gotD.Ok, gotD.Val, gotD.Err, v.WantDirect)
			}
		}
	}
	if endpointErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in endpoint_reached corpus")
	}

	for i, v := range c.IsEligibleForSpec {
		gotW := IsEligibleForSpeculation(v.SourceMic, v.PrivateRoute, v.AckPending, v.BackendCompatible)
		gotD, err := capolicy.TryIsEligibleForSpeculation(v.SourceMic, v.PrivateRoute, v.AckPending, v.BackendCompatible)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("is_eligible_for_speculation[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}

	// Explicit 3-state distinction: in-range Ok(false) vs out-of-range Err(RangeError).
	if r, err := capolicy.TryEndpointReached(true, 540, 550); err != nil || !r.Ok || r.Val {
		t.Fatalf("TryEndpointReached(true,540,550)=(%+v,%v) want Ok(false)", r, err)
	}
	if r, err := capolicy.TryEndpointReached(true, 1_000_000_001, 550); err != nil || r.Ok || r.Err != capolicy.RangeError_MillisOutOfRange() {
		t.Fatalf("TryEndpointReached(true,1000000001,550)=(%+v,%v) want Err(MillisOutOfRange)", r, err)
	}
}
