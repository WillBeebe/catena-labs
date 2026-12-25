package f1

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/f1/internal/f1policy"
)

const (
	f1PinnedCompilerDep       = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2"
	f1PinnedFari4GitRev       = "091f2fba48e242e87b378597a6c646967b0fc758"
	f1PinnedFari4SourceSHA256 = "70e9756b67f2f07b45e4346b9669fe865bb42d7f059ed61e3f0c91bb5c69e5fe"
	f1PinnedFari4GenSHA256    = "1e77af59b10eba3dc3dd02ec00f9848e96306ab803c61d62611ed25b300605b1"

	f1PinnedFari5SourceDigest    = "0f06f98f021323c3abb949966ab06d9ec2c6c74e86cd047c9b91835fc421adc8"
	f1PinnedFari5InterfaceDigest = "e114e1a4b04f7a0be53f00f21cb9717811958739f7d3e0ec29f63ecaddf23541"
	f1PinnedFari5PlanDigest      = "7310916789fd5c3ba01b7fae3f23ec3f31ef661d92c7b952cd43bb211225e9e6"
	f1PinnedFari5GenSHA256       = "6b2ef02b63d7c7e549d4ea96efa10ec411c886af446e3ed3e5a3b20bfe8b0963"
	f1PinnedCorpusSHA256         = "5a4174a4b7b1cdb4b89b22290908e001fe1241234c6e7c637011d7d2a5652cc6"
)

type f1RefCorpus struct {
	SchemaVersion        string `json:"schema_version"`
	Package              string `json:"package"`
	Fari4GitRevision     string `json:"fari4_git_revision"`
	Fari4SourceSHA256    string `json:"fari4_source_sha256"`
	Fari4GeneratedSHA256 string `json:"fari4_generated_sha256"`
	OpenerEligible       []struct {
		EpochActive    bool `json:"epoch_active"`
		Asked          bool `json:"asked"`
		Reserved       bool `json:"reserved"`
		Presented      bool `json:"presented"`
		Suppressed     bool `json:"suppressed"`
		SessionLatched bool `json:"session_latched"`
		Want           bool `json:"want"`
		Fari4Err       bool `json:"fari4_err"`
	} `json:"opener_eligible"`
	ShouldBlockOpener []struct {
		Enabled       bool `json:"enabled"`
		Eligible      bool `json:"eligible"`
		IsControl     bool `json:"is_control"`
		MatchedOpener bool `json:"matched_opener"`
		IsAmbiguous   bool `json:"is_ambiguous"`
		Want          bool `json:"want"`
		Fari4Err      bool `json:"fari4_err"`
	} `json:"should_block_opener"`
	ShouldBlockFixtures []struct {
		FixtureID   string `json:"fixture_id"`
		Text        string `json:"text"`
		Eligible    bool   `json:"eligible"`
		WantFari    bool   `json:"want_fari"`
		WantWrapper bool   `json:"want_wrapper"`
	} `json:"should_block_fixtures"`
	DecideHoldback []struct {
		Enabled         bool   `json:"enabled"`
		Eligible        bool   `json:"eligible"`
		CandidatePrefix bool   `json:"candidate_prefix"`
		Resolved        bool   `json:"resolved"`
		HeldChars       uint64 `json:"held_chars"`
		MaxHoldback     uint64 `json:"max_holdback"`
		Want            string `json:"want"`
		Fari4Err        bool   `json:"fari4_err"`
	} `json:"decide_holdback"`
	DecideDelivery []struct {
		Enabled           bool   `json:"enabled"`
		Blocked           bool   `json:"blocked"`
		HasOtherContent   bool   `json:"has_other_content"`
		RetryAttempted    bool   `json:"retry_attempted"`
		RetrySucceeded    bool   `json:"retry_succeeded"`
		FallbackAvailable bool   `json:"fallback_available"`
		Want              string `json:"want"`
		Fari4Err          bool   `json:"fari4_err"`
	} `json:"decide_delivery"`
	DecideLatch []struct {
		FreshEpoch               bool   `json:"fresh_epoch"`
		IsDraft                  bool   `json:"is_draft"`
		EpochMatch               bool   `json:"epoch_match"`
		AlreadyPresented         bool   `json:"already_presented"`
		AlreadySuppressed        bool   `json:"already_suppressed"`
		AlreadyReservedOtherTurn bool   `json:"already_reserved_other_turn"`
		UnseenStopOrError        bool   `json:"unseen_stop_or_error"`
		AmbiguousDelivery        bool   `json:"ambiguous_delivery"`
		Want                     string `json:"want"`
		Fari4Err                 bool   `json:"fari4_err"`
	} `json:"decide_latch"`
	RecordPresented []struct {
		IsDraft          bool   `json:"is_draft"`
		EpochMatch       bool   `json:"epoch_match"`
		AlreadyPresented bool   `json:"already_presented"`
		Want             string `json:"want"`
		Fari4Err         bool   `json:"fari4_err"`
	} `json:"record_presented"`
	CommitAck []struct {
		IsDraft               bool   `json:"is_draft"`
		EpochMatch            bool   `json:"epoch_match"`
		ValidPending          bool   `json:"valid_pending"`
		StoppedBeforePlayback bool   `json:"stopped_before_playback"`
		AlreadyCommitted      bool   `json:"already_committed"`
		Want                  string `json:"want"`
		Fari4Err              bool   `json:"fari4_err"`
	} `json:"commit_ack"`
	ShouldEvictKey []struct {
		IsPinnedOpenTopic bool   `json:"is_pinned_open_topic"`
		NonPinnedCount    uint64 `json:"non_pinned_count"`
		MaxNonPinned      uint64 `json:"max_non_pinned"`
		Want              bool   `json:"want"`
		Fari4Err          bool   `json:"fari4_err"`
	} `json:"should_evict_key"`
}

func sha256HexFile(t *testing.T, path string) (string, []byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), raw
}

func TestFari5F1Pins(t *testing.T) {
	goModRaw, err := os.ReadFile("../../../go.mod")
	if err != nil {
		t.Fatalf("read pinned ../../../go.mod: %v", err)
	}
	if !strings.Contains(string(goModRaw), f1PinnedCompilerDep) {
		t.Fatalf("../../../go.mod missing pinned compiler requirement %q", f1PinnedCompilerDep)
	}
	if f1policy.FariABI != "fari.application/1" {
		t.Fatalf("FariABI=%q want fari.application/1", f1policy.FariABI)
	}
	if f1policy.FariEdition != "fari 5" {
		t.Fatalf("FariEdition=%q want fari 5", f1policy.FariEdition)
	}
	if f1policy.FariModule != "f1policy" {
		t.Fatalf("FariModule=%q want f1policy", f1policy.FariModule)
	}
	if f1policy.FariTarget != "go_lib" {
		t.Fatalf("FariTarget=%q want go_lib", f1policy.FariTarget)
	}
	if f1policy.FariSchemaVersion != "1" {
		t.Fatalf("FariSchemaVersion=%q want 1", f1policy.FariSchemaVersion)
	}
	if f1policy.FariCompilerProfile != "ada_f1_policy" {
		t.Fatalf("FariCompilerProfile=%q want ada_f1_policy", f1policy.FariCompilerProfile)
	}

	srcHash, srcRaw := sha256HexFile(t, "policy.fari")
	if !strings.HasPrefix(strings.TrimSpace(string(srcRaw)), "fari 5") {
		t.Fatalf("policy.fari must start with 'fari 5'")
	}
	if srcHash != f1PinnedFari5SourceDigest || f1policy.FariSourceDigest != f1PinnedFari5SourceDigest || PolicySourceSHA256() != f1PinnedFari5SourceDigest {
		t.Fatalf("source digest pin mismatch: disk=%s gen=%s wrapper=%s pinned=%s",
			srcHash, f1policy.FariSourceDigest, PolicySourceSHA256(), f1PinnedFari5SourceDigest)
	}
	if f1policy.FariInterfaceDigest != f1PinnedFari5InterfaceDigest {
		t.Fatalf("FariInterfaceDigest=%s want %s", f1policy.FariInterfaceDigest, f1PinnedFari5InterfaceDigest)
	}
	if f1policy.FariPlanDigest != f1PinnedFari5PlanDigest {
		t.Fatalf("FariPlanDigest=%s want %s", f1policy.FariPlanDigest, f1PinnedFari5PlanDigest)
	}
	genHash, committed := sha256HexFile(t, "internal/f1policy/policy_gen.go")
	if genHash != f1PinnedFari5GenSHA256 {
		t.Fatalf("policy_gen.go SHA-256=%s want pinned %s (run go generate ./cogitamus/ada/f1)", genHash, f1PinnedFari5GenSHA256)
	}

	env := append(os.Environ(), "GOWORK=off")
	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}
	cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "f1policy", "-o", "-", "policy.fari")
	cmd.Env = env
	regen, err := cmd.Output()
	if err != nil {
		t.Fatalf("pinned faric app deterministic regeneration failed: %v", err)
	}
	if !bytes.Equal(regen, committed) {
		t.Fatalf("internal/f1policy/policy_gen.go out of sync with policy.fari under pinned compiler (re-run go generate ./cogitamus/ada/f1)")
	}
}

func TestFari5F1ReplayHEADFari4Corpus(t *testing.T) {
	corpusHash, raw := sha256HexFile(t, "testdata/fari4_reference_vectors.json")
	if corpusHash != f1PinnedCorpusSHA256 {
		t.Fatalf("corpus SHA-256=%s want pinned %s", corpusHash, f1PinnedCorpusSHA256)
	}
	var c f1RefCorpus
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("unmarshal f1 corpus: %v", err)
	}
	if c.Fari4GitRevision != f1PinnedFari4GitRev || c.Fari4SourceSHA256 != f1PinnedFari4SourceSHA256 || c.Fari4GeneratedSHA256 != f1PinnedFari4GenSHA256 {
		t.Fatalf("HEAD Fari 4 corpus header mismatch: %+v", c.Fari4GitRevision)
	}

	for i, v := range c.OpenerEligible {
		got, err := f1policy.TryOpenerEligible(v.EpochActive, v.Asked, v.Reserved, v.Presented, v.Suppressed, v.SessionLatched)
		if err != nil || v.Fari4Err || got != v.Want {
			t.Fatalf("opener_eligible[%d]: got=(%v,%v) want=%v fari4_err=%v", i, got, err, v.Want, v.Fari4Err)
		}
	}
	for i, v := range c.ShouldBlockOpener {
		got, err := f1policy.TryShouldBlockOpener(v.Enabled, v.Eligible, v.IsControl, v.MatchedOpener, v.IsAmbiguous)
		if err != nil || v.Fari4Err || got != v.Want {
			t.Fatalf("should_block_opener[%d]: got=(%v,%v) want=%v", i, got, err, v.Want)
		}
	}
	for i, v := range c.ShouldBlockFixtures {
		res := MatchIntent(v.Text)
		isControl := res.Class == ClassControlAllow || res.Class == ClassNone
		matchedOpener := res.Class == ClassBlockOpener
		isAmbiguous := res.Class == ClassAmbiguous
		gotFari, err := f1policy.TryShouldBlockOpener(true, v.Eligible, isControl, matchedOpener, isAmbiguous)
		gotWrap := ShouldBlockMatch(true, v.Eligible, res)
		if err != nil || gotFari != v.WantFari || gotWrap != v.WantWrapper {
			t.Fatalf("fixture[%d] %s: fari=(%v,%v) wrap=%v want=(%v,%v)", i, v.FixtureID, gotFari, err, gotWrap, v.WantFari, v.WantWrapper)
		}
	}

	holdbackErrCount := 0
	for i, v := range c.DecideHoldback {
		got, err := f1policy.TryDecideHoldback(v.Enabled, v.Eligible, v.CandidatePrefix, v.Resolved, v.HeldChars, v.MaxHoldback)
		if err != nil {
			t.Fatalf("decide_holdback[%d]: unexpected trap %v", i, err)
		}
		if v.Fari4Err {
			holdbackErrCount++
			if got.Ok || got.Err != f1policy.RangeError_HoldbackLenOutOfRange() {
				t.Fatalf("decide_holdback[%d] (held=%d,max=%d): expected Err(HoldbackLenOutOfRange) for HEAD Fari 4 range error, got Ok=%v Val=%v Err=%v",
					i, v.HeldChars, v.MaxHoldback, got.Ok, got.Val, got.Err)
			}
			continue
		}
		if !got.Ok || got.Val.Tag != v.Want {
			t.Fatalf("decide_holdback[%d]: got=(Ok:%v,Tag:%q,Err:%v) want=%q", i, got.Ok, got.Val.Tag, got.Err, v.Want)
		}
	}
	if holdbackErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in decide_holdback corpus")
	}

	for i, v := range c.DecideDelivery {
		got, err := f1policy.TryDecideDelivery(v.Enabled, v.Blocked, v.HasOtherContent, v.RetryAttempted, v.RetrySucceeded, v.FallbackAvailable)
		if err != nil || v.Fari4Err || got.Tag != v.Want {
			t.Fatalf("decide_delivery[%d]: got=(%q,%v) want=%q", i, got.Tag, err, v.Want)
		}
	}

	freshDraftCount := 0
	for i, v := range c.DecideLatch {
		got, err := f1policy.TryDecideLatch(v.FreshEpoch, v.IsDraft, v.EpochMatch, v.AlreadyPresented, v.AlreadySuppressed, v.AlreadyReservedOtherTurn, v.UnseenStopOrError, v.AmbiguousDelivery)
		if err != nil || v.Fari4Err || got.Tag != v.Want {
			t.Fatalf("decide_latch[%d]: got=(%q,%v) want=%q", i, got.Tag, err, v.Want)
		}
		if v.FreshEpoch && v.IsDraft {
			freshDraftCount++
			if got != f1policy.LatchOutcome_ResetEpoch() || v.Want != "ResetEpoch" {
				t.Fatalf("decide_latch[%d] fresh_epoch=true,is_draft=true: got=%q want=ResetEpoch", i, got.Tag)
			}
		}
	}
	if freshDraftCount != 64 {
		t.Fatalf("expected 64 fresh_epoch=true,is_draft=true latch vectors, checked %d", freshDraftCount)
	}

	for i, v := range c.RecordPresented {
		got, err := f1policy.TryRecordPresented(v.IsDraft, v.EpochMatch, v.AlreadyPresented)
		if err != nil || v.Fari4Err || got.Tag != v.Want {
			t.Fatalf("record_presented[%d]: got=(%q,%v) want=%q", i, got.Tag, err, v.Want)
		}
	}
	for i, v := range c.CommitAck {
		got, err := f1policy.TryCommitAck(v.IsDraft, v.EpochMatch, v.ValidPending, v.StoppedBeforePlayback, v.AlreadyCommitted)
		if err != nil || v.Fari4Err || got.Tag != v.Want {
			t.Fatalf("commit_ack[%d]: got=(%q,%v) want=%q", i, got.Tag, err, v.Want)
		}
	}

	evictErrCount := 0
	for i, v := range c.ShouldEvictKey {
		got, err := f1policy.TryShouldEvictKey(v.IsPinnedOpenTopic, v.NonPinnedCount, v.MaxNonPinned)
		if err != nil {
			t.Fatalf("should_evict_key[%d]: unexpected trap %v", i, err)
		}
		if v.Fari4Err {
			evictErrCount++
			if got.Ok || got.Err != f1policy.RangeError_CountOutOfRange() {
				t.Fatalf("should_evict_key[%d] (cnt=%d,max=%d): expected Err(CountOutOfRange) for HEAD Fari 4 range error, got Ok=%v Val=%v Err=%v",
					i, v.NonPinnedCount, v.MaxNonPinned, got.Ok, got.Val, got.Err)
			}
			continue
		}
		if !got.Ok || got.Val != v.Want {
			t.Fatalf("should_evict_key[%d]: got=(Ok:%v,Val:%v,Err:%v) want=Ok(%v)", i, got.Ok, got.Val, got.Err, v.Want)
		}
	}
	if evictErrCount == 0 {
		t.Fatal("expected >0 HEAD Fari 4 range-error vectors in should_evict_key corpus")
	}

	// Explicit 3-state distinction: in-range Ok(false) vs out-of-range Err(CountOutOfRange).
	inRangeFalse, err := f1policy.TryShouldEvictKey(false, 32, 32)
	if err != nil || !inRangeFalse.Ok || inRangeFalse.Val {
		t.Fatalf("TryShouldEvictKey(false,32,32)=(%+v,%v) want Ok(false)", inRangeFalse, err)
	}
	outOfRangeErr, err := f1policy.TryShouldEvictKey(false, 1_000_001, 32)
	if err != nil || outOfRangeErr.Ok || outOfRangeErr.Err != f1policy.RangeError_CountOutOfRange() {
		t.Fatalf("TryShouldEvictKey(false,1000001,32)=(%+v,%v) want Err(CountOutOfRange)", outOfRangeErr, err)
	}
}

// TestF1FreshEpochDraftPrecedenceAndWrapperIsolation verifies that although the pure
// decide_latch rule preserves HEAD Fari 4 precedence (fresh_epoch=true -> ResetEpoch
// even when is_draft=true), the Go SessionMemory and StreamGuard wrappers enforce draft
// isolation and never allow a draft to reset an epoch or mutate memory state.
func TestF1FreshEpochDraftPrecedenceAndWrapperIsolation(t *testing.T) {
	// 1. Pure Fari 5 rule matches HEAD Fari 4 precedence for all 64 sub-combinations.
	for mask := 0; mask < (1 << 6); mask++ {
		b := func(i uint) bool { return (mask & (1 << i)) != 0 }
		got, err := f1policy.TryDecideLatch(true, true, b(0), b(1), b(2), b(3), b(4), b(5))
		if err != nil || got != f1policy.LatchOutcome_ResetEpoch() {
			t.Fatalf("TryDecideLatch(fresh=true,draft=true,mask=%06b)=(%v,%v) want ResetEpoch", mask, got, err)
		}
	}

	// 2. SessionMemory wrapper blocks draft mutations before and across fresh epochs.
	store := NewSessionStore()
	mem := store.GetOrCreate("u-draft", "s-draft")
	mem.SetModel("qwen-private")
	ep1 := mem.Epoch()
	if ep1 != 1 {
		t.Fatalf("initial epoch=%d want 1", ep1)
	}
	if ok, err := mem.Reserve(ep1, "turn-final-1", IntentOpenTopic, false); err != nil || !ok {
		t.Fatalf("final Reserve failed: ok=%v err=%v", ok, err)
	}
	before := mem.Snapshot()

	if ok, err := mem.Reserve(ep1, "turn-draft-1", IntentOpenTopic, true); !errors.Is(err, ErrDraftMutationForbidden) || ok {
		t.Fatalf("draft Reserve on active epoch: ok=%v err=%v want ErrDraftMutationForbidden", ok, err)
	}
	if ok, err := mem.MarkPresented(ep1, "turn-draft-1", IntentOpenTopic, true); !errors.Is(err, ErrDraftMutationForbidden) || ok {
		t.Fatalf("draft MarkPresented on active epoch: ok=%v err=%v want ErrDraftMutationForbidden", ok, err)
	}
	if err := mem.RecordPendingExchange(ep1, "turn-draft-1", IntentOpenTopic, "cello", true); !errors.Is(err, ErrDraftMutationForbidden) {
		t.Fatalf("draft RecordPendingExchange on active epoch: err=%v want ErrDraftMutationForbidden", err)
	}
	if ok, err := mem.AckTurn(ep1, "turn-draft-1", true); !errors.Is(err, ErrDraftMutationForbidden) || ok {
		t.Fatalf("draft AckTurn on active epoch: ok=%v err=%v want ErrDraftMutationForbidden", ok, err)
	}
	if !reflect.DeepEqual(before, mem.Snapshot()) {
		t.Fatalf("draft calls mutated SessionMemory snapshot on epoch 1: before=%+v after=%+v", before, mem.Snapshot())
	}

	// Advance to a fresh epoch via Clear() and verify drafts still cannot mutate or reset either epoch.
	ep2 := mem.Clear()
	if ep2 != ep1+1 {
		t.Fatalf("Clear epoch=%d want %d", ep2, ep1+1)
	}
	afterClear := mem.Snapshot()
	for _, targetEpoch := range []uint64{ep1, ep2, ep2 + 1} {
		if ok, err := mem.Reserve(targetEpoch, "draft-fresh", IntentOpenTopic, true); !errors.Is(err, ErrDraftMutationForbidden) || ok {
			t.Fatalf("draft Reserve(epoch=%d): ok=%v err=%v want ErrDraftMutationForbidden", targetEpoch, ok, err)
		}
		if ok, err := mem.MarkPresented(targetEpoch, "draft-fresh", IntentOpenTopic, true); !errors.Is(err, ErrDraftMutationForbidden) || ok {
			t.Fatalf("draft MarkPresented(epoch=%d): ok=%v err=%v want ErrDraftMutationForbidden", targetEpoch, ok, err)
		}
		if err := mem.RecordPendingExchange(targetEpoch, "draft-fresh", IntentOpenTopic, "cello", true); !errors.Is(err, ErrDraftMutationForbidden) {
			t.Fatalf("draft RecordPendingExchange(epoch=%d): err=%v want ErrDraftMutationForbidden", targetEpoch, err)
		}
		if ok, err := mem.AckTurn(targetEpoch, "draft-fresh", true); !errors.Is(err, ErrDraftMutationForbidden) || ok {
			t.Fatalf("draft AckTurn(epoch=%d): ok=%v err=%v want ErrDraftMutationForbidden", targetEpoch, ok, err)
		}
	}
	if !reflect.DeepEqual(afterClear, mem.Snapshot()) {
		t.Fatalf("draft calls mutated SessionMemory snapshot on fresh epoch 2: before=%+v after=%+v", afterClear, mem.Snapshot())
	}

	// 3. StreamGuard configured with IsDraft=true on a fresh-epoch snapshot never mutates SessionMemory.
	snap := mem.Snapshot()
	g := NewStreamGuard(GuardConfig{
		Enabled:  true,
		Session:  mem,
		Snapshot: &snap,
		Epoch:    ep2,
		TurnID:   "draft-guard-turn",
		IsDraft:  true,
	})
	_ = g.Push("What would you like to talk about today?")
	if _, err := g.Flush(); err != nil {
		t.Fatalf("draft StreamGuard Flush: %v", err)
	}
	if !reflect.DeepEqual(afterClear, mem.Snapshot()) {
		t.Fatalf("draft StreamGuard mutated SessionMemory on fresh epoch: before=%+v after=%+v", afterClear, mem.Snapshot())
	}
}
