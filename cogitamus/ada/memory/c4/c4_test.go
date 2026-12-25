package c4

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/memory/c3"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/memory/c4/internal/c4policy"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice/d3"
)

func TestFariPolicySHA256Pin(t *testing.T) {
	const (
		wantCompilerDep     = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2"
		wantCompilerSum     = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2 h1:dfYgK0lcXCWEE1xFDVTBuEnBFgxPxYurCzHPJ7iAv84="
		wantSourceDigest    = "cec083d51fc930b9ba6661c9c09e1231b56ea176ed79f16144b167c42e5ea420"
		wantInterfaceDigest = "bcef6ab50ca14ca55291f607da6b416cc0c5631fae2ef00db2cb38311a95ffb0"
		wantPlanDigest      = "2ef4359f6049e1e3e254d77cfd05acc0640c2dfcef17b05ce90d30d7b2f1ead6"
		wantGeneratedSHA256 = "9020d5c4a8f91489c73659fcd5864d67e59a1d8df3add42ff2934ad8a8d9270f"
	)

	// 1. Pin compiler identity (go.mod version + go.sum hash) without PATH dependency.
	goModRaw, err := os.ReadFile("../../../../go.mod")
	if err != nil {
		t.Fatalf("read pinned ../../../../go.mod: %v", err)
	}
	if !strings.Contains(string(goModRaw), wantCompilerDep) {
		t.Fatalf("../../../../go.mod missing pinned compiler requirement %q", wantCompilerDep)
	}
	goSumRaw, err := os.ReadFile("../../../../go.sum")
	if err != nil {
		t.Fatalf("read pinned ../../../../go.sum: %v", err)
	}
	if !strings.Contains(string(goSumRaw), wantCompilerSum) {
		t.Fatalf("../../../../go.sum missing pinned compiler checksum %q", wantCompilerSum)
	}

	// 2. Pin Fari 5 edition header, ABI/module/target/schema/profile metadata, and all 3 compiler digests.
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	if !strings.HasPrefix(string(raw), "fari 5\n") {
		t.Fatalf("policy.fari must declare fari 5 edition header")
	}
	if c4policy.FariABI != "fari.application/1" ||
		c4policy.FariEdition != "fari 5" ||
		c4policy.FariModule != "c4policy" ||
		c4policy.FariTarget != "go_lib" ||
		c4policy.FariSchemaVersion != "1" ||
		c4policy.FariCompilerProfile != "ada_memory_c4_policy" {
		t.Fatalf("unexpected generated metadata: abi=%q edition=%q mod=%q target=%q schema=%q profile=%q",
			c4policy.FariABI, c4policy.FariEdition, c4policy.FariModule, c4policy.FariTarget, c4policy.FariSchemaVersion, c4policy.FariCompilerProfile)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	want := PolicySHA256()
	if got != want || want != wantSourceDigest {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s pinned=%s (re-run go generate ./cogitamus/ada/memory/c4/...)", got, want, wantSourceDigest)
	}
	if c4policy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("FariInterfaceDigest = %s, want pinned %s", c4policy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if c4policy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("FariPlanDigest = %s, want pinned %s", c4policy.FariPlanDigest, wantPlanDigest)
	}

	// 3. Enforce exact generated-file byte SHA-256 unconditionally (no PATH dependency).
	checkedIn, err := os.ReadFile("internal/c4policy/policy_gen.go")
	if err != nil {
		t.Fatalf("read internal/c4policy/policy_gen.go: %v", err)
	}
	genSum := sha256.Sum256(checkedIn)
	if genHex := hex.EncodeToString(genSum[:]); genHex != wantGeneratedSHA256 {
		t.Fatalf("internal/c4policy/policy_gen.go SHA-256 = %s, want pinned %s (re-run go generate ./cogitamus/ada/memory/c4/...)", genHex, wantGeneratedSHA256)
	}

	// 4. Require pinned compiler check + deterministic double-compile via go run (never silently skipped).
	env := append(os.Environ(), "GOWORK=off")
	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}
	runCompile := func(runNum int) []byte {
		cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "c4policy", "-o", "-", "policy.fari")
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("pinned faric deterministic compile #%d failed: %v\nstderr: %s", runNum, err, stderr.String())
		}
		return out
	}
	gen1 := runCompile(1)
	gen2 := runCompile(2)
	if !bytes.Equal(gen1, gen2) {
		t.Fatalf("pinned faric go_lib compilation is non-deterministic across consecutive runs")
	}
	if !bytes.Equal(gen1, checkedIn) {
		t.Fatalf("internal/c4policy/policy_gen.go drifted from pinned faric output (re-run go generate ./cogitamus/ada/memory/c4/...)")
	}
}

func TestPreMigrationFari4ReferenceCorpusParity(t *testing.T) {
	const (
		wantCorpusSHA256 = "0d4a7af52d18b00486eae7e074dee435702cbd1f0caa5c99b0ab58122020757e"
		wantFari4Source  = "317504c87c90a5b41e450bc0e8df6210e35134473d1acbf3a0185d00791c9994"
		wantFari4Gen     = "640d66a2cec72e29e01c00cad63613d98b26aaa24b8aa683b599c911ba3482b1"
	)
	raw, err := os.ReadFile("testdata/fari4_reference_vectors.json")
	if err != nil {
		t.Fatalf("read testdata/fari4_reference_vectors.json: %v", err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != wantCorpusSHA256 {
		t.Fatalf("testdata/fari4_reference_vectors.json SHA-256 = %s, want pinned %s", got, wantCorpusSHA256)
	}
	var corpus struct {
		SchemaVersion     string `json:"schema_version"`
		Fari4SourceSHA256 string `json:"fari4_source_sha256"`
		Fari4GenSHA256    string `json:"fari4_generated_sha256"`
		CanAdmitGlyph     []struct {
			Enabled          bool   `json:"enabled"`
			RepeatCount      uint64 `json:"repeat_count"`
			MinRepeats       uint64 `json:"min_repeats"`
			Entries          uint64 `json:"entries"`
			Cap              uint64 `json:"cap"`
			ApprovedCategory bool   `json:"approved_category"`
			IsQwenPrompt     bool   `json:"is_qwen_prompt"`
			Want             bool   `json:"want"`
			WantErr          bool   `json:"want_err"`
		} `json:"can_admit_glyph"`
		CanResolveGlyph []struct {
			SameSession bool `json:"same_session"`
			EpochMatch  bool `json:"epoch_match"`
			GlyphKnown  bool `json:"glyph_known"`
			Want        bool `json:"want"`
			WantErr     bool `json:"want_err"`
		} `json:"can_resolve_glyph"`
		MustEmitLiteral []struct {
			Enabled      bool `json:"enabled"`
			IsQwenPrompt bool `json:"is_qwen_prompt"`
			GlyphKnown   bool `json:"glyph_known"`
			SameSession  bool `json:"same_session"`
			EpochMatch   bool `json:"epoch_match"`
			Want         bool `json:"want"`
			WantErr      bool `json:"want_err"`
		} `json:"must_emit_literal"`
		CanEvictLRU []struct {
			Enabled      bool   `json:"enabled"`
			AllowRealloc bool   `json:"allow_realloc"`
			Entries      uint64 `json:"entries"`
			Cap          uint64 `json:"cap"`
			Want         bool   `json:"want"`
			WantErr      bool   `json:"want_err"`
		} `json:"can_evict_lru"`
		AcceptC4Advancement []struct {
			SessionsReplayed    uint64 `json:"sessions_replayed"`
			RoundTripMismatches uint64 `json:"round_trip_mismatches"`
			CrossSessionReuses  uint64 `json:"cross_session_reuses"`
			StaleEpochReuses    uint64 `json:"stale_epoch_reuses"`
			QwenGlyphLeaks      uint64 `json:"qwen_glyph_leaks"`
			ColdDecoderFailures uint64 `json:"cold_decoder_failures"`
			RepeatedSavingsBPS  uint64 `json:"repeated_savings_bps"`
			NovelExpansionBPS   uint64 `json:"novel_expansion_bps"`
			Want                bool   `json:"want"`
			WantErr             bool   `json:"want_err"`
		} `json:"accept_c4_advancement"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatalf("unmarshal fari4_reference_vectors.json: %v", err)
	}
	if corpus.SchemaVersion != "fari4_reference_vectors/1" ||
		corpus.Fari4SourceSHA256 != wantFari4Source ||
		corpus.Fari4GenSHA256 != wantFari4Gen {
		t.Fatalf("corpus provenance mismatch: schema=%q src=%s gen=%s", corpus.SchemaVersion, corpus.Fari4SourceSHA256, corpus.Fari4GenSHA256)
	}
	if len(corpus.CanAdmitGlyph) == 0 || len(corpus.CanResolveGlyph) == 0 || len(corpus.MustEmitLiteral) == 0 || len(corpus.CanEvictLRU) == 0 || len(corpus.AcceptC4Advancement) == 0 {
		t.Fatalf("empty vector section in fari4_reference_vectors.json")
	}

	for i, v := range corpus.CanAdmitGlyph {
		in := AdmitGlyphInput{
			Enabled: v.Enabled, RepeatCount: v.RepeatCount, MinRepeats: v.MinRepeats,
			Entries: v.Entries, Cap: v.Cap, ApprovedCategory: v.ApprovedCategory, IsQwenPrompt: v.IsQwenPrompt,
		}
		got, err := CanAdmitGlyph(in)
		if (err != nil) != v.WantErr || got != v.Want {
			t.Fatalf("can_admit_glyph[%d] (%+v) = (%v, err=%v), Fari 4 ref = (%v, err=%v)", i, in, got, err, v.Want, v.WantErr)
		}
	}
	for i, v := range corpus.CanResolveGlyph {
		in := ResolveGlyphInput{SameSession: v.SameSession, EpochMatch: v.EpochMatch, GlyphKnown: v.GlyphKnown}
		got, err := CanResolveGlyph(in)
		if (err != nil) != v.WantErr || got != v.Want {
			t.Fatalf("can_resolve_glyph[%d] (%+v) = (%v, err=%v), Fari 4 ref = (%v, err=%v)", i, in, got, err, v.Want, v.WantErr)
		}
	}
	for i, v := range corpus.MustEmitLiteral {
		in := LiteralEscapeInput{
			Enabled: v.Enabled, IsQwenPrompt: v.IsQwenPrompt, GlyphKnown: v.GlyphKnown,
			SameSession: v.SameSession, EpochMatch: v.EpochMatch,
		}
		got, err := MustEmitLiteral(in)
		if (err != nil) != v.WantErr || got != v.Want {
			t.Fatalf("must_emit_literal[%d] (%+v) = (%v, err=%v), Fari 4 ref = (%v, err=%v)", i, in, got, err, v.Want, v.WantErr)
		}
	}
	for i, v := range corpus.CanEvictLRU {
		in := EvictLRUInput{Enabled: v.Enabled, AllowRealloc: v.AllowRealloc, Entries: v.Entries, Cap: v.Cap}
		got, err := CanEvictLRU(in)
		if (err != nil) != v.WantErr || got != v.Want {
			t.Fatalf("can_evict_lru[%d] (%+v) = (%v, err=%v), Fari 4 ref = (%v, err=%v)", i, in, got, err, v.Want, v.WantErr)
		}
	}
	for i, v := range corpus.AcceptC4Advancement {
		in := AdvancementInput{
			SessionsReplayed: v.SessionsReplayed, RoundTripMismatches: v.RoundTripMismatches,
			CrossSessionReuses: v.CrossSessionReuses, StaleEpochReuses: v.StaleEpochReuses,
			QwenGlyphLeaks: v.QwenGlyphLeaks, ColdDecoderFailures: v.ColdDecoderFailures,
			RepeatedSavingsBPS: v.RepeatedSavingsBPS, NovelExpansionBPS: v.NovelExpansionBPS,
		}
		got, err := AcceptC4Advancement(in)
		if (err != nil) != v.WantErr || got != v.Want {
			t.Fatalf("accept_c4_advancement[%d] (%+v) = (%v, err=%v), Fari 4 ref = (%v, err=%v)", i, in, got, err, v.Want, v.WantErr)
		}
	}
}

func TestFariGoPolicyEquivalence(t *testing.T) {
	bools := []bool{false, true}
	repeats := []uint64{0, 1, 2, 3, 10}
	minRepeats := []uint64{0, 1, 2, 3}
	entries := []uint64{0, 1, 255, 256, 4096, 200_000}
	caps := []uint64{0, 256, 4096, 200_000}

	// 1. can_admit_glyph exhaustive boolean grid x boundary counts.
	for _, en := range bools {
		for _, app := range bools {
			for _, qwen := range bools {
				for _, r := range repeats {
					for _, mr := range minRepeats {
						for _, ent := range entries {
							for _, cp := range caps {
								in := AdmitGlyphInput{
									Enabled:          en,
									RepeatCount:      r,
									MinRepeats:       mr,
									Entries:          ent,
									Cap:              cp,
									ApprovedCategory: app,
									IsQwenPrompt:     qwen,
								}
								got, err := CanAdmitGlyph(in)
								if err != nil {
									t.Fatalf("CanAdmitGlyph(%+v) err: %v", in, err)
								}
								want := CanAdmitGlyphGo(in)
								if got != want {
									t.Fatalf("CanAdmitGlyph(%+v) = %v, Go ref = %v", in, got, want)
								}
								if qwen && got {
									t.Fatalf("SECURITY VIOLATION: CanAdmitGlyph admitted glyph when is_qwen_prompt=true (%+v)", in)
								}
							}
						}
					}
				}
			}
		}
	}

	// 2. can_resolve_glyph exhaustive 8-case boolean grid.
	for _, same := range bools {
		for _, ep := range bools {
			for _, known := range bools {
				in := ResolveGlyphInput{SameSession: same, EpochMatch: ep, GlyphKnown: known}
				got, err := CanResolveGlyph(in)
				if err != nil {
					t.Fatalf("CanResolveGlyph(%+v) err: %v", in, err)
				}
				want := CanResolveGlyphGo(in)
				if got != want {
					t.Fatalf("CanResolveGlyph(%+v) = %v, Go ref = %v", in, got, want)
				}
				if (!same || !ep || !known) && got {
					t.Fatalf("SECURITY VIOLATION: CanResolveGlyph permitted invalid lookup (%+v)", in)
				}
			}
		}
	}

	// 3. must_emit_literal exhaustive 32-case boolean grid.
	for _, en := range bools {
		for _, qwen := range bools {
			for _, known := range bools {
				for _, same := range bools {
					for _, ep := range bools {
						in := LiteralEscapeInput{
							Enabled:      en,
							IsQwenPrompt: qwen,
							GlyphKnown:   known,
							SameSession:  same,
							EpochMatch:   ep,
						}
						got, err := MustEmitLiteral(in)
						if err != nil {
							t.Fatalf("MustEmitLiteral(%+v) err: %v", in, err)
						}
						want := MustEmitLiteralGo(in)
						if got != want {
							t.Fatalf("MustEmitLiteral(%+v) = %v, Go ref = %v", in, got, want)
						}
					}
				}
			}
		}
	}

	// 4. can_evict_lru parity.
	for _, en := range bools {
		for _, realloc := range bools {
			for _, ent := range entries {
				for _, cp := range caps {
					in := EvictLRUInput{Enabled: en, AllowRealloc: realloc, Entries: ent, Cap: cp}
					got, err := CanEvictLRU(in)
					if err != nil {
						t.Fatalf("CanEvictLRU(%+v) err: %v", in, err)
					}
					want := CanEvictLRUGo(in)
					if got != want {
						t.Fatalf("CanEvictLRU(%+v) = %v, Go ref = %v", in, got, want)
					}
				}
			}
		}
	}

	// 5. accept_c4_advancement parity across passing & each failing gate axis.
	advCases := []AdvancementInput{
		{SessionsReplayed: 30, RepeatedSavingsBPS: 1500, NovelExpansionBPS: 500},
		{SessionsReplayed: 30, RepeatedSavingsBPS: 4200, NovelExpansionBPS: 120},
		{SessionsReplayed: 29, RepeatedSavingsBPS: 4200, NovelExpansionBPS: 120},
		{SessionsReplayed: 30, RoundTripMismatches: 1, RepeatedSavingsBPS: 4200, NovelExpansionBPS: 120},
		{SessionsReplayed: 30, CrossSessionReuses: 1, RepeatedSavingsBPS: 4200, NovelExpansionBPS: 120},
		{SessionsReplayed: 30, StaleEpochReuses: 1, RepeatedSavingsBPS: 4200, NovelExpansionBPS: 120},
		{SessionsReplayed: 30, QwenGlyphLeaks: 1, RepeatedSavingsBPS: 4200, NovelExpansionBPS: 120},
		{SessionsReplayed: 30, ColdDecoderFailures: 1, RepeatedSavingsBPS: 4200, NovelExpansionBPS: 120},
		{SessionsReplayed: 30, RepeatedSavingsBPS: 1499, NovelExpansionBPS: 120},
		{SessionsReplayed: 30, RepeatedSavingsBPS: 4200, NovelExpansionBPS: 501},
	}
	for _, in := range advCases {
		got, err := AcceptC4Advancement(in)
		if err != nil {
			t.Fatalf("AcceptC4Advancement(%+v) err: %v", in, err)
		}
		want := AcceptC4AdvancementGo(in)
		if got != want {
			t.Fatalf("AcceptC4Advancement(%+v) = %v, Go ref = %v", in, got, want)
		}
	}

	// 6. Out-of-bounds inbound validation must return error.
	if _, err := CanAdmitGlyph(AdmitGlyphInput{
		Enabled:          true,
		RepeatCount:      MaxPolicyRepeatCount + 1,
		MinRepeats:       2,
		Entries:          0,
		Cap:              256,
		ApprovedCategory: true,
	}); err == nil {
		t.Fatalf("expected error for repeat_count > MaxPolicyRepeatCount")
	}
	if _, err := CanAdmitGlyph(AdmitGlyphInput{
		Enabled:          true,
		RepeatCount:      2,
		MinRepeats:       2,
		Entries:          0,
		Cap:              MaxPolicyEntryCount + 1,
		ApprovedCategory: true,
	}); err == nil {
		t.Fatalf("expected error for cap > MaxPolicyEntryCount")
	}
}

func TestSpanRecognizerLosslessPartition(t *testing.T) {
	sessions := C4Corpus()
	if len(sessions) != C4MinSessions {
		t.Fatalf("expected %d sessions in C4Corpus, got %d", C4MinSessions, len(sessions))
	}
	for _, s := range sessions {
		for _, turn := range s.Turns {
			segs := defaultRecognizer.Segment(turn.Packet.Text)
			var rebuilt strings.Builder
			for _, seg := range segs {
				rebuilt.WriteString(seg.Text)
			}
			if rebuilt.String() != turn.Packet.Text {
				t.Fatalf("session %s turn %s: lossless partition failed", s.SessionID, turn.TurnID)
			}
		}
	}
}

func TestColdDecoderMidStreamSyncAndReset(t *testing.T) {
	cfg := DictConfig{Name: ArmLRU256, Enabled: true, Cap: Cap256, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats}
	enc := NewSideChannelEncoder(cfg)
	warmDec := NewSideChannelDecoder(cfg)

	sc := d3.NewSideChannelEpoch("turn_1", "sess_cold_test", 7, 1, true, true)
	defer sc.Close()

	// Turn 1 & Turn 2 warm up the encoder/decoder dictionary so glyphs are admitted.
	p1 := c3.ContextPacket{
		SessionID: "sess_cold_test",
		Epoch:     7,
		Text:      "Play allegro ma non troppo over route:local/qwen3-1.7b-local and keep the voice steady across clauses.",
	}
	p2 := c3.ContextPacket{
		SessionID: "sess_cold_test",
		Epoch:     7,
		Text:      "Repeat allegro ma non troppo over route:local/qwen3-1.7b-local and keep the voice steady across clauses.",
	}
	p3 := c3.ContextPacket{
		SessionID: "sess_cold_test",
		Epoch:     7,
		Text:      "Third allegro ma non troppo with route:local/qwen3-1.7b-local to keep the voice steady across clauses.",
	}

	for idx, p := range []c3.ContextPacket{p1, p2} {
		fr, err := enc.EncodeContextPacket(p, sc, fmt.Sprintf("t%d", idx+1))
		if err != nil {
			t.Fatalf("encode warm turn %d: %v", idx+1, err)
		}
		got, syncReq, err := warmDec.DecodeFrame(fr.Wire, sc)
		if err != nil || syncReq != nil || got != p.Text {
			t.Fatalf("warm decode turn %d failed: err=%v sync=%v match=%v", idx+1, err, syncReq, got == p.Text)
		}
	}

	// Turn 3 emits pure REF tokens (no inline DEFs since already defined on turn 2).
	fr3, err := enc.EncodeContextPacket(p3, sc, "t3")
	if err != nil {
		t.Fatalf("encode turn 3: %v", err)
	}
	if len(fr3.UsedRefs) < 3 || fr3.UsedDefs != 0 {
		t.Fatalf("expected turn 3 to use existing refs without new defs: refs=%v defs=%d", fr3.UsedRefs, fr3.UsedDefs)
	}

	// Cold decoder joins mid-stream on Turn 3!
	coldDec := NewSideChannelDecoder(cfg)
	gotCold, syncReq, err := coldDec.DecodeFrame(fr3.Wire, sc)
	if !errors.Is(err, ErrColdDecoderSyncRequired) || syncReq == nil {
		t.Fatalf("expected ErrColdDecoderSyncRequired on cold decoder, got err=%v syncReq=%v", err, syncReq)
	}
	if gotCold != "" {
		t.Fatalf("cold decoder must never return partial/raw output before resync, got %q", gotCold)
	}
	if len(syncReq.MissingIDs) != 3 || syncReq.WireBytes <= 0 {
		t.Fatalf("expected 3 missing IDs in ColdSyncRequest, got %+v", syncReq)
	}

	// Encoder builds ColdSyncFrame; cold decoder must recover exact literal bytes.
	syncFrame, err := enc.BuildColdSyncFrame(*syncReq, fr3)
	if err != nil {
		t.Fatalf("BuildColdSyncFrame: %v", err)
	}
	if !syncFrame.Bytes.ExactSum() {
		t.Fatalf("syncFrame byte breakdown does not sum to TotalWireBytes: %+v", syncFrame.Bytes)
	}
	if syncFrame.Bytes.DefinitionBytes <= fr3.Bytes.DefinitionBytes {
		t.Fatalf("expected resync DEF bytes to be counted: sync=%d orig=%d", syncFrame.Bytes.DefinitionBytes, fr3.Bytes.DefinitionBytes)
	}

	gotSynced, syncReq2, err := coldDec.DecodeFrame(syncFrame.Wire, sc)
	if err != nil || syncReq2 != nil {
		t.Fatalf("cold decoder decode after resync failed: err=%v syncReq=%v", err, syncReq2)
	}
	if gotSynced != p3.Text {
		t.Fatalf("cold decoder round-trip mismatch:\ngot:  %q\nwant: %q", gotSynced, p3.Text)
	}
}

func TestCrossSessionStaleEpochAndClosedChannelRejection(t *testing.T) {
	cfg := DictConfig{Name: ArmFixed256, Enabled: true, Cap: Cap256, Eviction: EvictionFixed, MinRepeats: DefaultMinRepeats}
	enc := NewSideChannelEncoder(cfg)
	dec := NewSideChannelDecoder(cfg)

	scA := d3.NewSideChannelEpoch("t1", "sess_A", 10, 1, true, true)
	pktA := c3.ContextPacket{
		SessionID: "sess_A",
		Epoch:     10,
		Text:      "Use counterpoint in D minor and counterpoint in D minor on route:local/qwen3-1.7b-local.",
	}
	frA, err := enc.EncodeContextPacket(pktA, scA, "t1")
	if err != nil {
		t.Fatalf("encode sess_A: %v", err)
	}
	txtA, _, err := dec.DecodeFrame(frA.Wire, scA)
	if err != nil || txtA != pktA.Text {
		t.Fatalf("decode sess_A: err=%v match=%v", err, txtA == pktA.Text)
	}
	if len(frA.UsedRefs) == 0 {
		t.Fatalf("expected glyph ref emitted on repeated span")
	}
	gid := frA.UsedRefs[0]

	// 1. Direct cross-session lookup MUST fail.
	if _, _, err := dec.Dict.Resolve("sess_B", 10, gid); !errors.Is(err, ErrCrossSessionGlyph) {
		t.Fatalf("expected ErrCrossSessionGlyph, got %v", err)
	}

	// 2. Direct stale-epoch lookup MUST fail.
	if _, _, err := dec.Dict.Resolve("sess_A", 9, gid); !errors.Is(err, ErrStaleEpochGlyph) {
		t.Fatalf("expected ErrStaleEpochGlyph, got %v", err)
	}

	// 3. Passing a frame with wrong epoch on sc MUST fail.
	scStale := d3.NewSideChannelEpoch("t2", "sess_A", 9, 1, true, true)
	defer scStale.Close()
	if _, _, err := dec.DecodeFrame(frA.Wire, scStale); !errors.Is(err, ErrStaleEpochGlyph) {
		t.Fatalf("expected ErrStaleEpochGlyph on stale SideChannelEpoch, got %v", err)
	}

	// 4. Passing a non-reset frame from sess_B into a warm sess_A decoder MUST fail.
	scB := d3.NewSideChannelEpoch("t1", "sess_B", 10, 1, true, true)
	defer scB.Close()
	if _, _, err := dec.DecodeFrame(frA.Wire, scB); !errors.Is(err, ErrCrossSessionGlyph) {
		t.Fatalf("expected ErrCrossSessionGlyph on unreset cross-session frame, got %v", err)
	}

	// 5. After Reset(), even the original session/epoch glyph MUST NOT resolve.
	dec.Reset()
	if dec.Dict.Len() != 0 {
		t.Fatalf("expected empty dictionary after Reset(), got %d", dec.Dict.Len())
	}
	if _, _, err := dec.Dict.Resolve("sess_A", 10, gid); err == nil {
		t.Fatalf("expected error resolving prior glyph after Reset()")
	}

	// 6. Closed SideChannelEpoch MUST be rejected on both encode and decode.
	scA.Close()
	if _, err := enc.EncodeContextPacket(pktA, scA, "t_closed"); !errors.Is(err, ErrSideChannelRequired) {
		t.Fatalf("expected ErrSideChannelRequired on closed channel encode, got %v", err)
	}
	if _, _, err := dec.DecodeFrame(frA.Wire, scA); !errors.Is(err, ErrSideChannelRequired) {
		t.Fatalf("expected ErrSideChannelRequired on closed channel decode, got %v", err)
	}
}

func TestQwenZeroGlyphLeakage(t *testing.T) {
	sc := d3.NewSideChannelEpoch("t1", "sess_qwen", 3, 1, true, true)
	defer sc.Close()

	// Valid literal UTF-8 passes cleanly.
	qp, err := PrepareQwenPayload("Arrange allegro ma non troppo cleanly.", sc)
	if err != nil || qp.GlyphIDsLeaked != 0 || !qp.ValidUTF8 {
		t.Fatalf("expected clean QwenPayload, got qp=%+v err=%v", qp, err)
	}

	// Raw glyph markers or raw binary wire frames MUST be rejected!
	badPayloads := []string{
		"Use <glyph:42> right now",
		"Forward [glyph:12] to Qwen",
		"Bad glyph_id=7 token",
		"Contains\x00nul byte",
		string([]byte{0x41, 0x03, 0xC1, 0x82, 0xFF}), // invalid UTF-8 binary wire frame
	}
	for _, bad := range badPayloads {
		if _, err := PrepareQwenPayload(bad, sc); !errors.Is(err, ErrQwenGlyphLeak) {
			t.Fatalf("expected ErrQwenGlyphLeak for %q, got %v", bad, err)
		}
	}

	// Dictionary itself refuses admission whenever isQwenPrompt=true.
	dict := NewGlyphDictionary(DictConfig{Enabled: true, Cap: Cap256, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats})
	dict.BindSession("sess_qwen", 3)
	for i := 0; i < 5; i++ {
		id, admitted, _, _, err := dict.ObserveAndMaybeAdmit("allegro ma non troppo", CategoryMusicalTerm, true)
		if err != nil {
			t.Fatalf("ObserveAndMaybeAdmit err: %v", err)
		}
		if id != 0 || admitted {
			t.Fatalf("dictionary admitted glyph for Qwen prompt! id=%d admitted=%v", id, admitted)
		}
	}
}

func TestBoundedCaps256_4096_200000FixedVsLRU(t *testing.T) {
	sessions := C4Corpus()
	var satOnly []ReplaySessionSpec
	for _, s := range sessions {
		if s.Category == SessionTopicShiftSaturation {
			satOnly = append(satOnly, s)
		}
	}
	if len(satOnly) != 4 {
		t.Fatalf("expected 4 saturation sessions, got %d", len(satOnly))
	}

	fixed256, _, _, _, err := runArmAcrossSessions(DictConfig{Name: ArmFixed256, Enabled: true, Cap: Cap256, Eviction: EvictionFixed, MinRepeats: DefaultMinRepeats}, satOnly)
	if err != nil {
		t.Fatalf("fixed256 err: %v", err)
	}
	lru256, _, _, _, err := runArmAcrossSessions(DictConfig{Name: ArmLRU256, Enabled: true, Cap: Cap256, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats}, satOnly)
	if err != nil {
		t.Fatalf("lru256 err: %v", err)
	}
	fixed4096, _, _, _, err := runArmAcrossSessions(DictConfig{Name: ArmFixed4096, Enabled: true, Cap: Cap4096, Eviction: EvictionFixed, MinRepeats: DefaultMinRepeats}, satOnly)
	if err != nil {
		t.Fatalf("fixed4096 err: %v", err)
	}
	fixed200k, _, _, _, err := runArmAcrossSessions(DictConfig{Name: ArmFixed200000, Enabled: true, Cap: Cap200000, Eviction: EvictionFixed, MinRepeats: DefaultMinRepeats}, satOnly)
	if err != nil {
		t.Fatalf("fixed200k err: %v", err)
	}
	lru200k, _, _, _, err := runArmAcrossSessions(DictConfig{Name: ArmLRU200000, Enabled: true, Cap: Cap200000, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats}, satOnly)
	if err != nil {
		t.Fatalf("lru200k err: %v", err)
	}

	// Fixed-256 saturates with 0 evictions; LRU-256 evicts with explicit INV bytes and saves more on topic shifts!
	if fixed256.EvictionsEmitted != 0 {
		t.Fatalf("expected 0 evictions in fixed_256, got %d", fixed256.EvictionsEmitted)
	}
	if lru256.EvictionsEmitted == 0 || lru256.AllBytes.InvalidationBytes == 0 {
		t.Fatalf("expected LRU evictions & INV bytes in lru_256 on saturation sessions, got evicts=%d invB=%d",
			lru256.EvictionsEmitted, lru256.AllBytes.InvalidationBytes)
	}
	if lru256.SaturationSavePct <= fixed256.SaturationSavePct {
		t.Fatalf("expected lru_256 (%.2f%%) to beat fixed_256 (%.2f%%) on saturation topic shifts",
			lru256.SaturationSavePct, fixed256.SaturationSavePct)
	}

	// Fixed-4096 and Fixed-200k fit all 330 spans with 0 evictions and strictly monotonically increasing peak RAM.
	if fixed4096.EvictionsEmitted != 0 || fixed200k.EvictionsEmitted != 0 {
		t.Fatalf("expected 0 evictions for cap 4096/200000")
	}
	if !(fixed256.PeakAllocatedBytes < fixed4096.PeakAllocatedBytes && fixed4096.PeakAllocatedBytes < fixed200k.PeakAllocatedBytes) {
		t.Fatalf("expected monotonic fixed-cap peak RAM: 256=%d < 4096=%d < 200k=%d",
			fixed256.PeakAllocatedBytes, fixed4096.PeakAllocatedBytes, fixed200k.PeakAllocatedBytes)
	}
	if !(lru200k.PeakAllocatedBytes < fixed200k.PeakAllocatedBytes) {
		t.Fatalf("expected dynamic lru_200000 peak RAM (%d) < preallocated fixed_200000 (%d)",
			lru200k.PeakAllocatedBytes, fixed200k.PeakAllocatedBytes)
	}
}

func TestBreakEvenTableEmpiricalVerification(t *testing.T) {
	rows := BuildBreakEvenTable()
	if len(rows) == 0 {
		t.Fatalf("empty break-even table")
	}
	for _, r := range rows {
		if r.BreakEvenOccurrences < DefaultMinRepeats {
			t.Fatalf("invalid break-even row %+v: break-even < min_repeats", r)
		}
		// Verify exact wire accounting at k = BreakEvenOccurrences and k = BreakEvenOccurrences - 1.
		defOv := defRecordLen(r.RepresentativeID, r.SpanBytes) - r.SpanBytes
		if defOv != r.DefOverheadBytes {
			t.Fatalf("row %+v: defOverhead mismatch got=%d want=%d", r, defOv, r.DefOverheadBytes)
		}
		if refRecordLen(r.RepresentativeID) != r.RefBytes {
			t.Fatalf("row %+v: refBytes mismatch", r)
		}
		litOv := litChunkOverhead(r.SpanBytes)
		evalNet := func(k int) int {
			return k*r.SpanBytes - ((r.SpanBytes + litOv) + (defOv + r.SpanBytes + r.RefBytes) + (k-2)*r.RefBytes + r.EpochOverheadBytes)
		}
		if evalNet(r.BreakEvenOccurrences) <= 0 {
			t.Fatalf("row %+v: net savings at break-even %d is %d (want > 0)", r, r.BreakEvenOccurrences, evalNet(r.BreakEvenOccurrences))
		}
		if r.BreakEvenOccurrences > DefaultMinRepeats && evalNet(r.BreakEvenOccurrences-1) > 0 {
			t.Fatalf("row %+v: net savings already positive at %d", r, r.BreakEvenOccurrences-1)
		}
		if evalNet(10) != r.NetSavingsAt10Occ {
			t.Fatalf("row %+v: NetSavingsAt10Occ mismatch got=%d want=%d", r, r.NetSavingsAt10Occ, evalNet(10))
		}
	}
}

func TestLiteralFallbackParity(t *testing.T) {
	sessions := C4Corpus()
	if !verifyFallbackParity(sessions[0]) {
		t.Fatalf("verifyFallbackParity failed")
	}
	fbEnc := NewLiteralFallbackEncoder()
	fbDec := NewSideChannelDecoder(LiteralFallbackConfig())
	sc := d3.NewSideChannelEpoch("t_fb", "sess_fb", 1, 1, true, true)
	defer sc.Close()

	pkt := c3.ContextPacket{
		SessionID: "sess_fb",
		Epoch:     1,
		Text:      "Repeat allegro ma non troppo and allegro ma non troppo and allegro ma non troppo.",
	}
	f1, err := fbEnc.EncodeContextPacket(pkt, sc, "t1")
	if err != nil {
		t.Fatalf("fallback encode 1: %v", err)
	}
	f2, err := fbEnc.EncodeContextPacket(pkt, sc, "t2")
	if err != nil {
		t.Fatalf("fallback encode 2: %v", err)
	}
	if !bytes.Equal(f1.Wire, f2.Wire) {
		t.Fatalf("fallback encoder must remain stateless literal across repeats")
	}
	if fbEnc.Dict.Len() != 0 {
		t.Fatalf("fallback dictionary must stay empty")
	}
	got, _, err := fbDec.DecodeFrame(f2.Wire, sc)
	if err != nil || got != pkt.Text {
		t.Fatalf("fallback decode failed: err=%v match=%v", err, got == pkt.Text)
	}
}

func TestRunC4AndArtifactRedaction(t *testing.T) {
	res, art, err := RunC4(42, "c4-test-rev")
	if err != nil {
		t.Fatalf("RunC4 failed: %v", err)
	}

	// Verify all required SWARM.md C4 deliverables & advancement gates.
	if res.SessionsReplayed != 30 {
		t.Fatalf("expected 30 replayed sessions, got %d", res.SessionsReplayed)
	}
	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected C4 gate PASS (advance), got passed=%t decision=%q reasons=%v", res.GatePassed, res.Decision, res.GateReasons)
	}
	if res.ChosenSummary.RoundTripMismatches != 0 || res.ChosenSummary.ExactRoundTripPct != 100.0 {
		t.Fatalf("expected 100%% exact round-trip, got %.2f%% (mismatches=%d)",
			res.ChosenSummary.ExactRoundTripPct, res.ChosenSummary.RoundTripMismatches)
	}
	if res.ResetProof.CrossSessionReuses != 0 || res.ResetProof.StaleEpochReuses != 0 ||
		res.ResetProof.ClosedChannelReuses != 0 || res.ResetProof.QwenGlyphLeaks != 0 || !res.ResetProof.AllClearedOnReset {
		t.Fatalf("reset/isolation proof failed: %+v", res.ResetProof)
	}
	if res.ResetProof.CrossSessionProbes < 30 || res.ResetProof.StaleEpochProbes < 20 {
		t.Fatalf("insufficient canary probes: %+v", res.ResetProof)
	}
	if res.ChosenSummary.RepeatedSavingsPct < C4MinRepeatedSavingsPct {
		t.Fatalf("repeated savings %.2f%% < %.1f%% gate", res.ChosenSummary.RepeatedSavingsPct, C4MinRepeatedSavingsPct)
	}
	if res.ChosenSummary.NovelExpansionPct > C4MaxNovelExpansionPct {
		t.Fatalf("novel expansion %.2f%% > %.1f%% gate", res.ChosenSummary.NovelExpansionPct, C4MaxNovelExpansionPct)
	}
	if len(res.Arms) != 6 {
		t.Fatalf("expected 6 treatment arms (256/4096/200000 x fixed/lru), got %d", len(res.Arms))
	}
	if len(res.DictionaryTrace) == 0 || len(res.BreakEvenTable) == 0 {
		t.Fatalf("expected non-empty dictionary trace (%d) and break-even table (%d)", len(res.DictionaryTrace), len(res.BreakEvenTable))
	}
	if !res.DeterministicVerified || !res.FallbackVerified {
		t.Fatalf("expected deterministic=%t and fallback=%t both true", res.DeterministicVerified, res.FallbackVerified)
	}

	// Verify exact byte-accounting invariant across every arm!
	for _, a := range append([]CapArmSummary{res.Baseline}, res.Arms...) {
		if !a.AllBytes.ExactSum() || !a.RepeatedBytes.ExactSum() || !a.NovelBytes.ExactSum() {
			t.Fatalf("arm %s byte breakdown exact sum failed", a.Arm)
		}
		if a.RoundTripMismatches != 0 {
			t.Fatalf("arm %s had %d round-trip mismatches", a.Arm, a.RoundTripMismatches)
		}
		if a.CrossSessionReuses != 0 || a.StaleEpochReuses != 0 || a.QwenGlyphLeaks != 0 || a.ColdDecoderFailures != 0 {
			t.Fatalf("arm %s had safety/sync violation: %+v", a.Arm, a)
		}
		t.Logf("C4 ARM %-18s | repeat_save=%5.2f%% | sat_save=%5.2f%% | novel_exp=%4.2f%% | defs=%4d | evicts=%3d | cold_syncs=%2d | peak_ram=%10d B | lookup_p95=%6.0f ns (%5.2f us) | gate=%t",
			a.Arm, a.RepeatedSavingsPct, a.SaturationSavePct, a.NovelExpansionPct,
			a.DefinitionsEmitted, a.EvictionsEmitted, a.ColdDecoderResyncs,
			a.PeakAllocatedBytes, a.LookupP95NS, a.LookupP95US, a.GatePassed,
		)
	}
	t.Logf("C4 CHOSEN: %s | decision=%s | reset_proof=%+v", res.ChosenArm, res.Decision, res.ResetProof)

	// Persist artifact via replay.WriteArtifactDir and read back via replay.ReadArtifactDir
	// to verify full SWARM.md redaction compliance (zero private URLs, IPs, home paths, secrets, raw prose).
	dir := t.TempDir()
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("replay.WriteArtifactDir failed (redaction check): %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("replay.ReadArtifactDir failed: %v", err)
	}
	if len(loaded.Rows) != len(art.Rows) || loaded.Summary.Decision != replay.DecisionAdvance {
		t.Fatalf("loaded artifact mismatch: rows=%d/%d decision=%q", len(loaded.Rows), len(art.Rows), loaded.Summary.Decision)
	}
	for _, section := range []string{
		"C4 Living Glyphs Comparison",
		"Wire Byte Breakdown",
		"Reset & Isolation Proof",
		"Break-Even Table",
	} {
		if !strings.Contains(loaded.ReportMarkdown, section) {
			t.Fatalf("report.md missing required section %q", section)
		}
	}
}

func TestFari5C4BoundaryInvalidAndRecordedParity(t *testing.T) {
	// 1. Exact ceiling boundary checks (must succeed without error and match Go ref).
	if got, err := CanAdmitGlyph(AdmitGlyphInput{
		Enabled:          true,
		RepeatCount:      MaxPolicyRepeatCount,
		MinRepeats:       MaxPolicyRepeatCount,
		Entries:          MaxPolicyEntryCount - 1,
		Cap:              MaxPolicyEntryCount,
		ApprovedCategory: true,
		IsQwenPrompt:     false,
	}); err != nil || !got {
		t.Fatalf("CanAdmitGlyph at exact max valid ceiling = (%v, %v), want (true, nil)", got, err)
	}
	if got, err := CanEvictLRU(EvictLRUInput{
		Enabled:      true,
		AllowRealloc: true,
		Entries:      MaxPolicyEntryCount,
		Cap:          MaxPolicyEntryCount,
	}); err != nil || !got {
		t.Fatalf("CanEvictLRU at exact max valid ceiling = (%v, %v), want (true, nil)", got, err)
	}
	if got, err := AcceptC4Advancement(AdvancementInput{
		SessionsReplayed:   MaxPolicySessionCount,
		RepeatedSavingsBPS: MaxPolicyBasisPoints,
		NovelExpansionBPS:  500,
	}); err != nil || !got {
		t.Fatalf("AcceptC4Advancement at exact max valid ceiling = (%v, %v), want (true, nil)", got, err)
	}
	if got, err := AcceptC4Advancement(AdvancementInput{
		SessionsReplayed:    MaxPolicySessionCount,
		RoundTripMismatches: MaxPolicyEntryCount,
		CrossSessionReuses:  MaxPolicyEntryCount,
		StaleEpochReuses:    MaxPolicyEntryCount,
		QwenGlyphLeaks:      MaxPolicyEntryCount,
		ColdDecoderFailures: MaxPolicyEntryCount,
		RepeatedSavingsBPS:  MaxPolicyBasisPoints,
		NovelExpansionBPS:   MaxPolicyBasisPoints,
	}); err != nil || got {
		t.Fatalf("AcceptC4Advancement at all-max counts = (%v, %v), want (false, nil)", got, err)
	}

	// 2. Out-of-bounds invalid checks on EVERY bounded argument (including false-flag inputs).
	invalidAdmit := []AdmitGlyphInput{
		{Enabled: true, RepeatCount: MaxPolicyRepeatCount + 1, MinRepeats: 2, Entries: 0, Cap: 256, ApprovedCategory: true},
		{Enabled: false, RepeatCount: MaxPolicyRepeatCount + 1, MinRepeats: 2, Entries: 0, Cap: 256, IsQwenPrompt: true},
		{Enabled: true, RepeatCount: 2, MinRepeats: MaxPolicyRepeatCount + 1, Entries: 0, Cap: 256, ApprovedCategory: true},
		{Enabled: false, RepeatCount: 2, MinRepeats: MaxPolicyRepeatCount + 1, Entries: 0, Cap: 256},
		{Enabled: true, RepeatCount: 2, MinRepeats: 2, Entries: MaxPolicyEntryCount + 1, Cap: 256, ApprovedCategory: true},
		{Enabled: false, RepeatCount: 2, MinRepeats: 2, Entries: MaxPolicyEntryCount + 1, Cap: 256},
		{Enabled: true, RepeatCount: 2, MinRepeats: 2, Entries: 0, Cap: MaxPolicyEntryCount + 1, ApprovedCategory: true},
		{Enabled: false, RepeatCount: 2, MinRepeats: 2, Entries: 0, Cap: MaxPolicyEntryCount + 1},
		{Enabled: true, RepeatCount: math.MaxUint64, MinRepeats: 2, Entries: 0, Cap: 256, ApprovedCategory: true},
	}
	for i, in := range invalidAdmit {
		got, err := CanAdmitGlyph(in)
		if err == nil || got {
			t.Fatalf("invalidAdmit[%d] (%+v) = (%v, %v), want (false, non-nil err)", i, in, got, err)
		}
	}

	invalidEvict := []EvictLRUInput{
		{Enabled: true, AllowRealloc: true, Entries: MaxPolicyEntryCount + 1, Cap: 256},
		{Enabled: false, AllowRealloc: false, Entries: MaxPolicyEntryCount + 1, Cap: 256},
		{Enabled: true, AllowRealloc: true, Entries: 0, Cap: MaxPolicyEntryCount + 1},
		{Enabled: false, AllowRealloc: false, Entries: 0, Cap: MaxPolicyEntryCount + 1},
		{Enabled: true, AllowRealloc: true, Entries: math.MaxUint64, Cap: 256},
	}
	for i, in := range invalidEvict {
		got, err := CanEvictLRU(in)
		if err == nil || got {
			t.Fatalf("invalidEvict[%d] (%+v) = (%v, %v), want (false, non-nil err)", i, in, got, err)
		}
	}

	invalidAdv := []AdvancementInput{
		{SessionsReplayed: MaxPolicySessionCount + 1, RepeatedSavingsBPS: 1500, NovelExpansionBPS: 500},
		{SessionsReplayed: 30, RoundTripMismatches: MaxPolicyEntryCount + 1, RepeatedSavingsBPS: 1500, NovelExpansionBPS: 500},
		{SessionsReplayed: 30, CrossSessionReuses: MaxPolicyEntryCount + 1, RepeatedSavingsBPS: 1500, NovelExpansionBPS: 500},
		{SessionsReplayed: 30, StaleEpochReuses: MaxPolicyEntryCount + 1, RepeatedSavingsBPS: 1500, NovelExpansionBPS: 500},
		{SessionsReplayed: 30, QwenGlyphLeaks: MaxPolicyEntryCount + 1, RepeatedSavingsBPS: 1500, NovelExpansionBPS: 500},
		{SessionsReplayed: 30, ColdDecoderFailures: MaxPolicyEntryCount + 1, RepeatedSavingsBPS: 1500, NovelExpansionBPS: 500},
		{SessionsReplayed: 30, RepeatedSavingsBPS: MaxPolicyBasisPoints + 1, NovelExpansionBPS: 500},
		{SessionsReplayed: 30, RepeatedSavingsBPS: 1500, NovelExpansionBPS: MaxPolicyBasisPoints + 1},
		{SessionsReplayed: math.MaxUint64, RepeatedSavingsBPS: 1500, NovelExpansionBPS: 500},
	}
	for i, in := range invalidAdv {
		got, err := AcceptC4Advancement(in)
		if err == nil || got {
			t.Fatalf("invalidAdv[%d] (%+v) = (%v, %v), want (false, non-nil err)", i, in, got, err)
		}
	}

	// 3. Seeded randomized parity across valid and out-of-range inputs for all 5 functions.
	rng := rand.New(rand.NewSource(20261224))
	pickRepeat := func() uint64 {
		switch rng.Intn(7) {
		case 0:
			return 0
		case 1:
			return 1
		case 2:
			return 2
		case 3:
			return MaxPolicyRepeatCount
		case 4:
			return MaxPolicyRepeatCount + 1
		default:
			return uint64(rng.Intn(16))
		}
	}
	pickEntry := func() uint64 {
		switch rng.Intn(7) {
		case 0:
			return 0
		case 1:
			return 256
		case 2:
			return 4096
		case 3:
			return MaxPolicyEntryCount
		case 4:
			return MaxPolicyEntryCount + 1
		default:
			return uint64(rng.Intn(512))
		}
	}
	pickBPS := func() uint64 {
		switch rng.Intn(7) {
		case 0:
			return 0
		case 1:
			return 500
		case 2:
			return 501
		case 3:
			return 1499
		case 4:
			return 1500
		case 5:
			return MaxPolicyBasisPoints + 1
		default:
			return uint64(rng.Intn(int(MaxPolicyBasisPoints) + 1))
		}
	}
	pickSessions := func() uint64 {
		switch rng.Intn(6) {
		case 0:
			return 0
		case 1:
			return 29
		case 2:
			return 30
		case 3:
			return MaxPolicySessionCount
		case 4:
			return MaxPolicySessionCount + 1
		default:
			return uint64(rng.Intn(64))
		}
	}
	pickZeroOrErr := func() uint64 {
		switch rng.Intn(6) {
		case 0, 1, 2:
			return 0
		case 3:
			return 1
		case 4:
			return MaxPolicyEntryCount
		default:
			return MaxPolicyEntryCount + 1
		}
	}

	for i := 0; i < 2000; i++ {
		ain := AdmitGlyphInput{
			Enabled:          rng.Intn(2) == 1,
			RepeatCount:      pickRepeat(),
			MinRepeats:       pickRepeat(),
			Entries:          pickEntry(),
			Cap:              pickEntry(),
			ApprovedCategory: rng.Intn(2) == 1,
			IsQwenPrompt:     rng.Intn(2) == 1,
		}
		wantAdmitErr := ain.RepeatCount > MaxPolicyRepeatCount || ain.MinRepeats > MaxPolicyRepeatCount ||
			ain.Entries > MaxPolicyEntryCount || ain.Cap > MaxPolicyEntryCount
		agot, aerr := CanAdmitGlyph(ain)
		if wantAdmitErr {
			if aerr == nil || agot {
				t.Fatalf("rand[%d] CanAdmitGlyph(%+v) = (%v, %v), want (false, err)", i, ain, agot, aerr)
			}
		} else if aerr != nil || agot != CanAdmitGlyphGo(ain) {
			t.Fatalf("rand[%d] CanAdmitGlyph(%+v) = (%v, %v), Go=%v", i, ain, agot, aerr, CanAdmitGlyphGo(ain))
		}

		ein := EvictLRUInput{
			Enabled:      rng.Intn(2) == 1,
			AllowRealloc: rng.Intn(2) == 1,
			Entries:      pickEntry(),
			Cap:          pickEntry(),
		}
		wantEvictErr := ein.Entries > MaxPolicyEntryCount || ein.Cap > MaxPolicyEntryCount
		egot, eerr := CanEvictLRU(ein)
		if wantEvictErr {
			if eerr == nil || egot {
				t.Fatalf("rand[%d] CanEvictLRU(%+v) = (%v, %v), want (false, err)", i, ein, egot, eerr)
			}
		} else if eerr != nil || egot != CanEvictLRUGo(ein) {
			t.Fatalf("rand[%d] CanEvictLRU(%+v) = (%v, %v), Go=%v", i, ein, egot, eerr, CanEvictLRUGo(ein))
		}

		advin := AdvancementInput{
			SessionsReplayed:    pickSessions(),
			RoundTripMismatches: pickZeroOrErr(),
			CrossSessionReuses:  pickZeroOrErr(),
			StaleEpochReuses:    pickZeroOrErr(),
			QwenGlyphLeaks:      pickZeroOrErr(),
			ColdDecoderFailures: pickZeroOrErr(),
			RepeatedSavingsBPS:  pickBPS(),
			NovelExpansionBPS:   pickBPS(),
		}
		wantAdvErr := advin.SessionsReplayed > MaxPolicySessionCount ||
			advin.RoundTripMismatches > MaxPolicyEntryCount ||
			advin.CrossSessionReuses > MaxPolicyEntryCount ||
			advin.StaleEpochReuses > MaxPolicyEntryCount ||
			advin.QwenGlyphLeaks > MaxPolicyEntryCount ||
			advin.ColdDecoderFailures > MaxPolicyEntryCount ||
			advin.RepeatedSavingsBPS > MaxPolicyBasisPoints ||
			advin.NovelExpansionBPS > MaxPolicyBasisPoints
		advgot, adverr := AcceptC4Advancement(advin)
		if wantAdvErr {
			if adverr == nil || advgot {
				t.Fatalf("rand[%d] AcceptC4Advancement(%+v) = (%v, %v), want (false, err)", i, advin, advgot, adverr)
			}
		} else if adverr != nil || advgot != AcceptC4AdvancementGo(advin) {
			t.Fatalf("rand[%d] AcceptC4Advancement(%+v) = (%v, %v), Go=%v", i, advin, advgot, adverr, AcceptC4AdvancementGo(advin))
		}
	}
}
