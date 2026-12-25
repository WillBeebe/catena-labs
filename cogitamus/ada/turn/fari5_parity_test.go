package turn

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/turn/internal/turnpolicy"
)

const (
	turnPinnedCompilerDep       = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2"
	turnPinnedFari4GitRev       = "091f2fba48e242e87b378597a6c646967b0fc758"
	turnPinnedFari4SourceSHA256 = "c6fa58803722463810764a5c62732d6da8923ff942cd0c176505a0715c3cc9db"
	turnPinnedFari4GenSHA256    = "599ff47ec7be9d7e69559e4e008c69c413c7c137c9f18b17e9012c22b701de9d"

	turnPinnedFari5SourceDigest    = "b047990b715a9be72468b9014a351b61820cb2797117198dc897c036016db0ff"
	turnPinnedFari5InterfaceDigest = "d45dd99898165b40abab0785622418ed126cceb74ff8861bd6cfc04757043b7e"
	turnPinnedFari5PlanDigest      = "d870f54b292c1fb2a38b1643653a4028976a0aa754591c7966b15d901050129d"
	turnPinnedFari5GenSHA256       = "33e99bda3d9a73628883c84af6bc76ccc137ee4a4b0a03b2b52c5bd48dfd8c27"
	turnPinnedCorpusSHA256         = "acd67edd87aac7f2c473ff0605430e6db3570694e2daf7e62d59c53f70b45d77"
)

type turnRefCorpus struct {
	SchemaVersion        string `json:"schema_version"`
	Package              string `json:"package"`
	Fari4GitRevision     string `json:"fari4_git_revision"`
	Fari4SourceSHA256    string `json:"fari4_source_sha256"`
	Fari4GeneratedSHA256 string `json:"fari4_generated_sha256"`
	AdmitPreview         []struct {
		SpecEnabled       bool `json:"spec_enabled"`
		ActiveDrafts      int  `json:"active_drafts"`
		MaxDrafts         int  `json:"max_drafts"`
		Attempts          int  `json:"attempts"`
		MaxAttempts       int  `json:"max_attempts"`
		FinalOrAckPending bool `json:"final_or_ack_pending"`
		Fenced            bool `json:"fenced"`
		Expired           bool `json:"expired"`
		WavValid          bool `json:"wav_valid"`
		WantWrapper       bool `json:"want_wrapper"`
		HasDirect         bool `json:"has_direct"`
		WantDirect        bool `json:"want_direct"`
		Fari4Err          bool `json:"fari4_err"`
	} `json:"admit_preview"`
	CanPromote []struct {
		DraftPresent    bool `json:"draft_present"`
		RevisionMatch   bool `json:"revision_match"`
		GenMatch        bool `json:"gen_match"`
		ContextMatch    bool `json:"context_match"`
		ModelMatch      bool `json:"model_match"`
		PromptMatch     bool `json:"prompt_match"`
		WavExactMatch   bool `json:"wav_exact_match"`
		Fenced          bool `json:"fenced"`
		Expired         bool `json:"expired"`
		AlreadyPromoted bool `json:"already_promoted"`
		Want            bool `json:"want"`
		Fari4Err        bool `json:"fari4_err"`
	} `json:"can_promote"`
	CanCommitAck []struct {
		TurnFinished bool `json:"turn_finished"`
		PlaybackOK   bool `json:"playback_ok"`
		AlreadyAcked bool `json:"already_acked"`
		Stopped      bool `json:"stopped"`
		Cleared      bool `json:"cleared"`
		EpochMatch   bool `json:"epoch_match"`
		Want         bool `json:"want"`
		Fari4Err     bool `json:"fari4_err"`
	} `json:"can_commit_ack"`
	CanAcceptPresented []struct {
		IsDraft    bool `json:"is_draft"`
		EpochMatch bool `json:"epoch_match"`
		TurnValid  bool `json:"turn_valid"`
		Want       bool `json:"want"`
		Fari4Err   bool `json:"fari4_err"`
	} `json:"can_accept_presented"`
	CanRetryAdopted []struct {
		FirstEventEmitted bool `json:"first_event_emitted"`
		RetriesUsed       int  `json:"retries_used"`
		WantWrapper       bool `json:"want_wrapper"`
		HasDirect         bool `json:"has_direct"`
		WantDirect        bool `json:"want_direct"`
		Fari4Err          bool `json:"fari4_err"`
	} `json:"can_retry_adopted"`
}

func turnSHA256File(t *testing.T, path string) (string, []byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), raw
}

func TestFari5TurnPins(t *testing.T) {
	goModRaw, err := os.ReadFile("../../../go.mod")
	if err != nil {
		t.Fatalf("read pinned ../../../go.mod: %v", err)
	}
	if !strings.Contains(string(goModRaw), turnPinnedCompilerDep) {
		t.Fatalf("../../../go.mod missing pinned compiler requirement %q", turnPinnedCompilerDep)
	}
	if turnpolicy.FariABI != "fari.application/1" {
		t.Fatalf("FariABI=%q want fari.application/1", turnpolicy.FariABI)
	}
	if turnpolicy.FariEdition != "fari 5" {
		t.Fatalf("FariEdition=%q want fari 5", turnpolicy.FariEdition)
	}
	if turnpolicy.FariModule != "turnpolicy" {
		t.Fatalf("FariModule=%q want turnpolicy", turnpolicy.FariModule)
	}
	if turnpolicy.FariTarget != "go_lib" {
		t.Fatalf("FariTarget=%q want go_lib", turnpolicy.FariTarget)
	}
	if turnpolicy.FariSchemaVersion != "1" {
		t.Fatalf("FariSchemaVersion=%q want 1", turnpolicy.FariSchemaVersion)
	}
	if turnpolicy.FariCompilerProfile != "ada_turn_policy" {
		t.Fatalf("FariCompilerProfile=%q want ada_turn_policy", turnpolicy.FariCompilerProfile)
	}

	srcHash, srcRaw := turnSHA256File(t, "policy.fari")
	if !strings.HasPrefix(strings.TrimSpace(string(srcRaw)), "fari 5") {
		t.Fatalf("policy.fari must start with 'fari 5'")
	}
	if srcHash != turnPinnedFari5SourceDigest || turnpolicy.FariSourceDigest != turnPinnedFari5SourceDigest || PolicySourceSHA256() != turnPinnedFari5SourceDigest {
		t.Fatalf("source digest pin mismatch: disk=%s gen=%s wrapper=%s pinned=%s",
			srcHash, turnpolicy.FariSourceDigest, PolicySourceSHA256(), turnPinnedFari5SourceDigest)
	}
	if turnpolicy.FariInterfaceDigest != turnPinnedFari5InterfaceDigest {
		t.Fatalf("FariInterfaceDigest=%s want %s", turnpolicy.FariInterfaceDigest, turnPinnedFari5InterfaceDigest)
	}
	if turnpolicy.FariPlanDigest != turnPinnedFari5PlanDigest {
		t.Fatalf("FariPlanDigest=%s want %s", turnpolicy.FariPlanDigest, turnPinnedFari5PlanDigest)
	}
	genHash, committed := turnSHA256File(t, "internal/turnpolicy/policy_gen.go")
	if genHash != turnPinnedFari5GenSHA256 {
		t.Fatalf("policy_gen.go SHA-256=%s want pinned %s (run go generate ./cogitamus/ada/turn)", genHash, turnPinnedFari5GenSHA256)
	}

	env := append(os.Environ(), "GOWORK=off")
	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}
	cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "turnpolicy", "-o", "-", "policy.fari")
	cmd.Env = env
	regen, err := cmd.Output()
	if err != nil {
		t.Fatalf("pinned faric app deterministic regeneration failed: %v", err)
	}
	if !bytes.Equal(regen, committed) {
		t.Fatalf("internal/turnpolicy/policy_gen.go out of sync with policy.fari under pinned compiler (re-run go generate ./cogitamus/ada/turn)")
	}
}

func TestFari5TurnReplayHEADFari4Corpus(t *testing.T) {
	corpusHash, raw := turnSHA256File(t, "testdata/fari4_reference_vectors.json")
	if corpusHash != turnPinnedCorpusSHA256 {
		t.Fatalf("corpus SHA-256=%s want pinned %s", corpusHash, turnPinnedCorpusSHA256)
	}
	var c turnRefCorpus
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("unmarshal turn corpus: %v", err)
	}
	if c.Fari4GitRevision != turnPinnedFari4GitRev || c.Fari4SourceSHA256 != turnPinnedFari4SourceSHA256 || c.Fari4GeneratedSHA256 != turnPinnedFari4GenSHA256 {
		t.Fatalf("HEAD Fari 4 corpus header mismatch")
	}

	admitErrCount := 0
	for i, v := range c.AdmitPreview {
		gotW := AdmitPreview(v.SpecEnabled, v.ActiveDrafts, v.MaxDrafts, v.Attempts, v.MaxAttempts, v.FinalOrAckPending, v.Fenced, v.Expired, v.WavValid)
		if gotW != v.WantWrapper {
			t.Fatalf("admit_preview[%d] wrap=%v want=%v", i, gotW, v.WantWrapper)
		}
		if v.HasDirect {
			gotD, err := turnpolicy.TryAdmitPreview(v.SpecEnabled, uint64(v.ActiveDrafts), uint64(v.MaxDrafts), uint64(v.Attempts), uint64(v.MaxAttempts), v.FinalOrAckPending, v.Fenced, v.Expired, v.WavValid)
			if err != nil {
				t.Fatalf("admit_preview[%d] direct trap: %v", i, err)
			}
			if v.Fari4Err {
				admitErrCount++
				if gotD.Ok || gotD.Err != turnpolicy.RangeError_CountOutOfRange() {
					t.Fatalf("admit_preview[%d] expected Err(CountOutOfRange), got Ok=%v Val=%v Err=%v", i, gotD.Ok, gotD.Val, gotD.Err)
				}
			} else if !gotD.Ok || gotD.Val != v.WantDirect {
				t.Fatalf("admit_preview[%d] direct=(Ok:%v,Val:%v,Err:%v) want=Ok(%v)", i, gotD.Ok, gotD.Val, gotD.Err, v.WantDirect)
			}
		}
	}
	if admitErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in admit_preview corpus")
	}

	for i, v := range c.CanPromote {
		gotW := CanPromote(v.DraftPresent, v.RevisionMatch, v.GenMatch, v.ContextMatch, v.ModelMatch, v.PromptMatch, v.WavExactMatch, v.Fenced, v.Expired, v.AlreadyPromoted)
		gotD, err := turnpolicy.TryCanPromote(v.DraftPresent, v.RevisionMatch, v.GenMatch, v.ContextMatch, v.ModelMatch, v.PromptMatch, v.WavExactMatch, v.Fenced, v.Expired, v.AlreadyPromoted)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("can_promote[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}
	for i, v := range c.CanCommitAck {
		gotW := CanCommitAck(v.TurnFinished, v.PlaybackOK, v.AlreadyAcked, v.Stopped, v.Cleared, v.EpochMatch)
		gotD, err := turnpolicy.TryCanCommitAck(v.TurnFinished, v.PlaybackOK, v.AlreadyAcked, v.Stopped, v.Cleared, v.EpochMatch)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("can_commit_ack[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}
	for i, v := range c.CanAcceptPresented {
		gotW := CanAcceptPresented(v.IsDraft, v.EpochMatch, v.TurnValid)
		gotD, err := turnpolicy.TryCanAcceptPresented(v.IsDraft, v.EpochMatch, v.TurnValid)
		if err != nil || v.Fari4Err || gotW != v.Want || gotD != v.Want {
			t.Fatalf("can_accept_presented[%d] wrap=%v direct=(%v,%v) want=%v", i, gotW, gotD, err, v.Want)
		}
	}

	retryErrCount := 0
	for i, v := range c.CanRetryAdopted {
		gotW := CanRetryAdopted(v.FirstEventEmitted, v.RetriesUsed)
		if gotW != v.WantWrapper {
			t.Fatalf("can_retry_adopted[%d] wrap=%v want=%v", i, gotW, v.WantWrapper)
		}
		if v.HasDirect {
			gotD, err := turnpolicy.TryCanRetryAdopted(v.FirstEventEmitted, uint64(v.RetriesUsed))
			if err != nil {
				t.Fatalf("can_retry_adopted[%d] direct trap: %v", i, err)
			}
			if v.Fari4Err {
				retryErrCount++
				if gotD.Ok || gotD.Err != turnpolicy.RangeError_CountOutOfRange() {
					t.Fatalf("can_retry_adopted[%d] (retries=%d) expected Err(CountOutOfRange), got Ok=%v Val=%v Err=%v", i, v.RetriesUsed, gotD.Ok, gotD.Val, gotD.Err)
				}
			} else if !gotD.Ok || gotD.Val != v.WantDirect {
				t.Fatalf("can_retry_adopted[%d] (retries=%d) direct=(Ok:%v,Val:%v,Err:%v) want=Ok(%v)", i, v.RetriesUsed, gotD.Ok, gotD.Val, gotD.Err, v.WantDirect)
			}
		}
	}
	if retryErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in can_retry_adopted corpus")
	}

	// Explicit 3-state distinction: retries=1 is in-range Ok(false), retries=1000000001 is Err(CountOutOfRange),
	// while the public Go wrapper fails closed to false on both.
	if r, err := turnpolicy.TryCanRetryAdopted(false, 1); err != nil || !r.Ok || r.Val {
		t.Fatalf("TryCanRetryAdopted(false,1)=(%+v,%v) want Ok(false)", r, err)
	}
	if r, err := turnpolicy.TryCanRetryAdopted(false, 1_000_000_001); err != nil || r.Ok || r.Err != turnpolicy.RangeError_CountOutOfRange() {
		t.Fatalf("TryCanRetryAdopted(false,1000000001)=(%+v,%v) want Err(CountOutOfRange)", r, err)
	}
	if CanRetryAdopted(false, 1) || CanRetryAdopted(false, 1_000_000_001) {
		t.Fatal("public CanRetryAdopted wrapper must fail closed on retries=1 and retries=1000000001")
	}
}
