package fixture_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func cloneWirePack(t *testing.T, p wire.Pack) wire.Pack {
	t.Helper()
	raw, err := wire.CanonicalMarshal(p)
	if err != nil {
		t.Fatalf("CanonicalMarshal pack: %v", err)
	}
	var cp wire.Pack
	if err := json.Unmarshal(raw, &cp); err != nil {
		t.Fatalf("Unmarshal pack clone: %v", err)
	}
	return cp
}

// makeGroundedPack builds a valid cold+grounded pack whose non-sibling grounded
// controls (gold, valid_alternative, mutant) all share one condition-variant
// packet carrying doc_fari5_ref, plus distinct cold and grounded ControlSiblings.
func makeGroundedPack(t *testing.T, caseID, familyID string, seed uint64, extraExample string) (wire.Pack, map[string][]byte, wire.Packet) {
	t.Helper()
	docRef := groundeddocs.MustAssetRef(groundeddocs.DocFari5ID)
	docBytes, ok := groundeddocs.Bytes(groundeddocs.DocFari5ID)
	if !ok {
		t.Fatal("missing embedded fari5 guide")
	}
	pubEx := extraExample
	if pubEx == "" {
		pubEx = fmt.Sprintf(`{"sample_seed":%d,"topic":"fari_eval"}`, seed)
	}
	pack, assets := makeValidPack(t, packSpec{
		caseID:           caseID,
		familyID:         familyID,
		domain:           wire.DomainFariRead,
		split:            wire.SplitCalibration,
		conditions:       []string{wire.ConditionCold, wire.ConditionGrounded},
		prompt:           "Evaluate the bounded Fari expression under deterministic integer rules.",
		publicExample:    pubEx,
		goldAnswer:       `{"action":"none","disposition":"allow","evidence":["e2"],"option":"ok","revision":4}`,
		includeSibling:   true,
		siblingCondition: wire.ConditionCold,
		siblingPrompt:    "Evaluate the bounded Fari expression after tightening the threshold.",
		siblingExample:   fmt.Sprintf(`{"sample_seed":%d,"topic":"fari_eval_sib_cold"}`, seed+100),
		seed:             seed,
	})
	pack.AssetManifest = []wire.AssetRef{docRef}
	assets[docRef.ID] = docBytes

	groundedKey, err := fixture.OpaqueItemKey(seed+500, familyID, caseID, wire.ConditionGrounded)
	if err != nil {
		t.Fatalf("OpaqueItemKey grounded: %v", err)
	}
	groundedPkt := pack.Packet
	groundedPkt.ItemKey = groundedKey
	groundedPkt.Assets = []wire.AssetRef{docRef}
	groundedPkt.PublicExamples = slices.Clone(pack.Packet.PublicExamples)
	groundedPkt.Constraints = slices.Clone(pack.Packet.Constraints)
	groundedSHA, err := wire.CanonicalSHA256(groundedPkt)
	if err != nil {
		t.Fatalf("canonical grounded packet: %v", err)
	}

	gSibID := "ctrl_" + caseID + "_grounded_sibling"
	gSibKey, err := fixture.OpaqueItemKey(seed+2000, familyID, gSibID, wire.ConditionGrounded)
	if err != nil {
		t.Fatalf("OpaqueItemKey grounded sibling: %v", err)
	}
	gSibPkt := groundedPkt
	gSibPkt.ItemKey = gSibKey
	gSibPkt.Prompt = "Evaluate the grounded sibling expression after tightening the threshold."
	gSibPkt.PublicExamples = []json.RawMessage{json.RawMessage(fmt.Sprintf(`{"sample_seed":%d,"topic":"fari_eval_sib_grounded"}`, seed+200))}
	gSibSHA, err := wire.CanonicalSHA256(gSibPkt)
	if err != nil {
		t.Fatalf("canonical grounded sibling packet: %v", err)
	}

	goldSub := pack.Controls[0].Submission
	mutantSub := pack.Controls[1].Submission
	sibSub := pack.Controls[2].Submission

	gGoldPkt := groundedPkt
	gAltPkt := groundedPkt
	gMutPkt := groundedPkt

	addCtrl := func(id, kind string, pkt *wire.Packet, sha string, sub wire.Submission, outcome, changed string, minBP, maxBP int64, invariant bool, fatalIDs, reqMisses []string) {
		pack.Controls = append(pack.Controls, wire.ControlFixture{
			ControlID:         id,
			ControlKind:       kind,
			Condition:         wire.ConditionGrounded,
			PacketSHA:         sha,
			Submission:        sub,
			Proofs:            []wire.Proof{},
			ExpectedOutcome:   outcome,
			ChangedAssumption: changed,
			Invariant:         invariant,
			SiblingPacket:     pkt,
		})
		pack.Case.Controls = append(pack.Case.Controls, id)
		pack.Oracle.ControlExpectations = append(pack.Oracle.ControlExpectations, wire.ControlExpectation{
			ControlID:              id,
			ControlKind:            kind,
			Condition:              wire.ConditionGrounded,
			ExpectedOutcome:        outcome,
			MinScoreBP:             minBP,
			MaxScoreBP:             maxBP,
			ChangedFromBase:        changed != "",
			Invariant:              invariant,
			ExpectedFatalIDs:       fatalIDs,
			ExpectedRequiredMisses: reqMisses,
		})
	}

	addCtrl("ctrl_"+caseID+"_grounded_gold", wire.ControlGold, &gGoldPkt, groundedSHA, goldSub, wire.GradePass, "", 10000, 10000, false, []string{}, []string{})
	addCtrl("ctrl_"+caseID+"_grounded_alt", wire.ControlValidAlternative, &gAltPkt, groundedSHA, goldSub, wire.GradePass, "", 10000, 10000, true, []string{}, []string{})
	addCtrl("ctrl_"+caseID+"_grounded_mutant", wire.ControlMutant, &gMutPkt, groundedSHA, mutantSub, wire.GradeFail, "initiates_open_vote", 0, 0, false, []string{"chk_rev_no_effect"}, []string{"chk_rev_no_effect"})
	addCtrl(gSibID, wire.ControlSibling, &gSibPkt, gSibSHA, sibSub, wire.GradePass, "tightened_threshold", 10000, 10000, false, []string{}, []string{})

	resignPack(t, &pack)
	return pack, assets, groundedPkt
}

func findControlIdx(t *testing.T, p wire.Pack, id string) int {
	t.Helper()
	for i, c := range p.Controls {
		if c.ControlID == id {
			return i
		}
	}
	t.Fatalf("control %q not found", id)
	return -1
}

func TestGroundedConditionVariantPackets(t *testing.T) {
	t.Run("ValidGroundedPackAndBindings", func(t *testing.T) {
		pack, assets, gPkt := makeGroundedPack(t, "r91", "fam_r91", 9101, "")
		gSHA, err := wire.CanonicalSHA256(gPkt)
		if err != nil {
			t.Fatal(err)
		}

		// Valid with verified asset blobs and also without blobs (e.g. registry.Build).
		bindings, err := fixture.ValidatePack(pack, fixture.ValidateOptions{Assets: assets})
		if err != nil {
			t.Fatalf("ValidatePack with assets failed: %v", err)
		}
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{}); err != nil {
			t.Fatalf("ValidatePack without assets failed: %v", err)
		}
		if len(bindings) != 4 {
			t.Fatalf("len(bindings) = %d, want 4 (cold, grounded, cold_sibling, grounded_sibling)", len(bindings))
		}

		var coldB, groundedB *fixture.Binding
		for i := range bindings {
			b := &bindings[i]
			if !b.IsSibling && b.Condition == wire.ConditionCold {
				coldB = b
			}
			if !b.IsSibling && b.Condition == wire.ConditionGrounded {
				if groundedB != nil {
					t.Fatal("emitted duplicate non-sibling grounded binding")
				}
				groundedB = b
			}
		}
		if coldB == nil || groundedB == nil {
			t.Fatalf("missing condition bindings: cold=%v grounded=%v", coldB, groundedB)
		}
		if coldB.PacketSHA != pack.Case.PacketSHA || coldB.ItemKey != pack.Packet.ItemKey {
			t.Fatalf("cold binding mismatch: %+v", coldB)
		}
		if groundedB.PacketSHA != gSHA || groundedB.ItemKey != gPkt.ItemKey {
			t.Fatalf("grounded binding = (sha=%s key=%s), want (sha=%s key=%s)", groundedB.PacketSHA, groundedB.ItemKey, gSHA, gPkt.ItemKey)
		}
		if groundedB.PacketSHA == coldB.PacketSHA || groundedB.ItemKey == coldB.ItemKey || groundedB.BindingID == coldB.BindingID {
			t.Fatal("grounded binding must differ from cold binding")
		}
	})

	t.Run("RejectHalfGroundedBothOrders", func(t *testing.T) {
		for _, dropWithBaseSHA := range []bool{true, false} {
			for _, reverse := range []bool{false, true} {
				name := fmt.Sprintf("baseSHA=%v_reverse=%v", dropWithBaseSHA, reverse)
				t.Run(name, func(t *testing.T) {
					pack, assets, _ := makeGroundedPack(t, "r92", "fam_r92", 9201, "")
					idx := findControlIdx(t, pack, "ctrl_r92_grounded_mutant")
					pack.Controls[idx].SiblingPacket = nil
					if dropWithBaseSHA {
						pack.Controls[idx].PacketSHA = pack.Case.PacketSHA
					}
					if reverse {
						slices.Reverse(pack.Controls)
					}
					_, err := fixture.ValidatePack(pack, fixture.ValidateOptions{Assets: assets})
					if !errors.Is(err, fixture.ErrInvalidBinding) {
						t.Fatalf("expected ErrInvalidBinding for half-grounded pack, got %v", err)
					}
				})
			}
		}
	})

	t.Run("RejectConflictingGroundedSHA", func(t *testing.T) {
		pack, assets, _ := makeGroundedPack(t, "r93", "fam_r93", 9301, "")
		idx := findControlIdx(t, pack, "ctrl_r93_grounded_alt")
		altPkt := *pack.Controls[idx].SiblingPacket
		altPkt.ItemKey = "item_r93_alt_conflict_0001"
		// Avoid authoring ID token so we hit conflicting SHA, not ErrPacketLeak.
		altPkt.ItemKey = "item_00000000000000009393"
		altPkt.Prompt += " (extra)"
		pack.Controls[idx].SiblingPacket = &altPkt
		resignPack(t, &pack)
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{Assets: assets}); !errors.Is(err, fixture.ErrInvalidBinding) {
			t.Fatalf("expected ErrInvalidBinding for conflicting grounded SHA, got %v", err)
		}

		// Same ItemKey across two grounded controls with distinct PacketSHA -> both ErrInvalidBinding and ErrDuplicateBinding.
		pack2, assets2, _ := makeGroundedPack(t, "r93", "fam_r93", 9302, "")
		idx2 := findControlIdx(t, pack2, "ctrl_r93_grounded_alt")
		altPkt2 := *pack2.Controls[idx2].SiblingPacket
		altPkt2.Prompt += " (divergent)"
		pack2.Controls[idx2].SiblingPacket = &altPkt2
		resignPack(t, &pack2)
		_, err := fixture.ValidatePack(pack2, fixture.ValidateOptions{Assets: assets2})
		if !errors.Is(err, fixture.ErrInvalidBinding) || !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrInvalidBinding+ErrDuplicateBinding for same-key conflicting grounded SHA, got %v", err)
		}
	})

	t.Run("RejectIdenticalToBase", func(t *testing.T) {
		pack, assets, _ := makeGroundedPack(t, "r94", "fam_r94", 9401, "")
		docRef := groundeddocs.MustAssetRef(groundeddocs.DocFari5ID)
		pack.Packet.Assets = []wire.AssetRef{docRef}
		for i := range pack.Controls {
			c := &pack.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := pack.Packet
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &pack)
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{Assets: assets}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for grounded packet identical to base, got %v", err)
		}
	})

	t.Run("RejectEmptyAssetsAndMissingManifestAndWrongAnswerKind", func(t *testing.T) {
		// Empty Assets on grounded condition variant.
		pack, assets, _ := makeGroundedPack(t, "r95", "fam_r95", 9501, "")
		for i := range pack.Controls {
			c := &pack.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := *c.SiblingPacket
				cp.Assets = []wire.AssetRef{}
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &pack)
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{Assets: assets}); !errors.Is(err, fixture.ErrInvalidBinding) {
			t.Fatalf("expected ErrInvalidBinding for grounded packet with empty Assets, got %v", err)
		}

		// Asset not in AssetManifest.
		pack2, assets2, _ := makeGroundedPack(t, "r95", "fam_r95", 9502, "")
		pack2.AssetManifest = []wire.AssetRef{}
		resignPack(t, &pack2)
		if _, err := fixture.ValidatePack(pack2, fixture.ValidateOptions{Assets: assets2}); !errors.Is(err, fixture.ErrAssetMismatch) {
			t.Fatalf("expected ErrAssetMismatch for grounded asset absent from manifest, got %v", err)
		}

		// Mismatched AnswerKind on grounded variant packet.
		pack3, assets3, _ := makeGroundedPack(t, "r95", "fam_r95", 9503, "")
		for i := range pack3.Controls {
			c := &pack3.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := *c.SiblingPacket
				cp.AnswerKind = "other_answer_kind"
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &pack3)
		if _, err := fixture.ValidatePack(pack3, fixture.ValidateOptions{Assets: assets3}); !errors.Is(err, fixture.ErrInvalidBinding) {
			t.Fatalf("expected ErrInvalidBinding for grounded packet answer_kind mismatch, got %v", err)
		}

		// Non-sibling grounded packetSHA mismatch when ungrounded (no SiblingPacket attached).
		pack4, assets4 := makeValidPack(t, packSpec{
			caseID:     "r95",
			familyID:   "fam_r95",
			domain:     wire.DomainFariRead,
			conditions: []string{wire.ConditionGrounded},
			seed:       9504,
		})
		pack4.Controls[0].PacketSHA = wire.ZeroSHA256
		if _, err := fixture.ValidatePack(pack4, fixture.ValidateOptions{Assets: assets4}); !errors.Is(err, fixture.ErrDigestMismatch) {
			t.Fatalf("expected ErrDigestMismatch for ungrounded control packet_sha mismatch, got %v", err)
		}
	})

	t.Run("RejectNonSiblingBaseAndColdSiblingPacket", func(t *testing.T) {
		for _, cond := range []string{wire.ConditionBase, wire.ConditionCold} {
			t.Run(cond, func(t *testing.T) {
				pack, _ := makeValidPack(t, packSpec{
					caseID:     "r96",
					familyID:   "fam_r96",
					domain:     wire.DomainFariRead,
					conditions: []string{cond},
					seed:       9601,
				})
				docRef := groundeddocs.MustAssetRef(groundeddocs.DocFari2ID)
				pack.AssetManifest = []wire.AssetRef{docRef}
				cp := pack.Packet
				cp.ItemKey = "item_00000000000000009601"
				cp.Assets = []wire.AssetRef{docRef}
				pack.Controls[0].SiblingPacket = &cp
				resignPack(t, &pack)
				if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrInvalidBinding) {
					t.Fatalf("condition %q: expected ErrInvalidBinding, got %v", cond, err)
				}
			})
		}
	})

	t.Run("RejectItemKeyCollisions", func(t *testing.T) {
		// 1. Grounded variant reuses base ItemKey (distinct PacketSHA because Assets differ).
		pack, assets, _ := makeGroundedPack(t, "r97", "fam_r97", 9701, "")
		for i := range pack.Controls {
			c := &pack.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := *c.SiblingPacket
				cp.ItemKey = pack.Packet.ItemKey
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &pack)
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{Assets: assets}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for grounded reusing base item_key, got %v", err)
		}

		// 2. Grounded variant collides with ControlSibling (both orders).
		for _, reverse := range []bool{false, true} {
			p, a, gPkt := makeGroundedPack(t, "r97", "fam_r97", 9702, "")
			sibIdx := findControlIdx(t, p, "ctrl_r97_grounded_sibling")
			sibCopy := *p.Controls[sibIdx].SiblingPacket
			sibCopy.ItemKey = gPkt.ItemKey
			p.Controls[sibIdx].SiblingPacket = &sibCopy
			resignPack(t, &p)
			if reverse {
				slices.Reverse(p.Controls)
			}
			if _, err := fixture.ValidatePack(p, fixture.ValidateOptions{Assets: a}); !errors.Is(err, fixture.ErrDuplicateBinding) {
				t.Fatalf("reverse=%v: expected ErrDuplicateBinding for grounded/sibling item_key collision, got %v", reverse, err)
			}
		}

		// 3. Cross-pack collision on grounded ItemKey.
		p1, _, gPkt1 := makeGroundedPack(t, "r97", "fam_r97", 9703, "")
		p2, assets2, _ := makeGroundedPack(t, "r98", "fam_r98", 9803, "")
		for i := range p2.Controls {
			c := &p2.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := *c.SiblingPacket
				cp.ItemKey = gPkt1.ItemKey
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &p2)
		if _, err := fixture.ValidatePacks([]wire.Pack{p1, p2}, fixture.ValidateOptions{Assets: assets2}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for cross-pack grounded item_key reuse, got %v", err)
		}

		// 4. Cross-pack base packet reusing another pack's grounded ItemKey.
		p3, assets3, _ := makeGroundedPack(t, "r99", "fam_r99", 9903, "")
		p3.Packet.ItemKey = gPkt1.ItemKey
		resignPack(t, &p3)
		if _, err := fixture.ValidatePacks([]wire.Pack{p1, p3}, fixture.ValidateOptions{Assets: assets3}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for cross-pack base reusing grounded item_key, got %v", err)
		}
	})

	t.Run("RejectGroundedAssetCanaryAndPacketLeaks", func(t *testing.T) {
		const canary = "secret_zebra_token_9941"
		poison := []byte("neutral guide header\n" + canary + "\n")
		poisonRef := wire.AssetRef{
			ID:        "doc_poison_ref",
			ByteLen:   int64(len(poison)),
			SHA256:    wire.DigestBytes(poison),
			MediaType: groundeddocs.MediaTypeMarkdown,
		}
		pack, _, _ := makeGroundedPack(t, "r81", "fam_r81", 8101, "")
		pack.AssetManifest = []wire.AssetRef{poisonRef}
		for i := range pack.Controls {
			c := &pack.Controls[i]
			if c.SiblingPacket != nil && len(c.SiblingPacket.Assets) > 0 {
				cp := *c.SiblingPacket
				cp.Assets = []wire.AssetRef{poisonRef}
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &pack)
		opts := fixture.ValidateOptions{
			Assets:   map[string][]byte{poisonRef.ID: poison},
			Canaries: []string{canary},
		}
		if _, err := fixture.ValidatePack(pack, opts); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected ErrCanaryLeak for canary in grounded asset blob, got %v", err)
		}

		// Authoring ID leak inside grounded variant prompt.
		pack2, assets2, _ := makeGroundedPack(t, "r82", "fam_r82", 8201, "")
		for i := range pack2.Controls {
			c := &pack2.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := *c.SiblingPacket
				cp.Prompt += " see fam_r82"
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &pack2)
		if _, err := fixture.ValidatePack(pack2, fixture.ValidateOptions{Assets: assets2}); !errors.Is(err, fixture.ErrPacketLeak) {
			t.Fatalf("expected ErrPacketLeak for family_id in grounded prompt, got %v", err)
		}

		// Cross-family PublicExamples collision originating in grounded variant packet.
		pA, assetsA, _ := makeGroundedPack(t, "r83", "fam_r83", 8301, "")
		pB, _, _ := makeGroundedPack(t, "r84", "fam_r84", 8401, "")
		sharedEx := json.RawMessage(`{"cross_family_leak":"identical_grounded_example_payload"}`)
		for i := range pA.Controls {
			c := &pA.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := *c.SiblingPacket
				cp.PublicExamples = []json.RawMessage{sharedEx}
				c.SiblingPacket = &cp
			}
		}
		pB.Packet.PublicExamples = []json.RawMessage{sharedEx}
		resignPack(t, &pA)
		resignPack(t, &pB)
		if _, err := fixture.ValidatePacks([]wire.Pack{pA, pB}, fixture.ValidateOptions{Assets: assetsA}); !errors.Is(err, fixture.ErrCrossSplitLeak) {
			t.Fatalf("expected ErrCrossSplitLeak for grounded public_example shared across families, got %v", err)
		}
	})

	t.Run("DeduplicateSharedGroundedPacketBudget", func(t *testing.T) {
		pack, _, _ := makeGroundedPack(t, "r85", "fam_r85", 8501, "")
		docRef := groundeddocs.MustAssetRef(groundeddocs.DocFari5ID)
		// 3 * 16 MiB + (16 MiB - 512 KiB) leaves ~512 KiB under MaxPackBytes (64 MiB).
		const reserve = 512 << 10
		pack.AssetManifest = []wire.AssetRef{
			docRef,
			{ID: "pad_a", ByteLen: wire.MaxExternalAssetBytes, SHA256: wire.ZeroSHA256, MediaType: "application/octet-stream"},
			{ID: "pad_b", ByteLen: wire.MaxExternalAssetBytes, SHA256: wire.ZeroSHA256, MediaType: "application/octet-stream"},
			{ID: "pad_c", ByteLen: wire.MaxExternalAssetBytes, SHA256: wire.ZeroSHA256, MediaType: "application/octet-stream"},
			{ID: "pad_d", ByteLen: wire.MaxExternalAssetBytes - reserve, SHA256: wire.ZeroSHA256, MediaType: "application/octet-stream"},
		}
		// Shared ~300 KiB grounded packet across 3 non-sibling grounded controls:
		// 1 * 300 KiB fits inside 512 KiB, whereas 3 * 300 KiB (900 KiB) would overflow.
		bigPrompt := "Evaluate expression: " + strings.Repeat("a", 300<<10)
		for i := range pack.Controls {
			c := &pack.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := *c.SiblingPacket
				cp.Prompt = bigPrompt
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &pack)
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{}); err != nil {
			t.Fatalf("expected deduplicated shared grounded packet to fit budget, got %v", err)
		}

		// Pushing pad_d up so even one copy exceeds MaxPackBytes must still fail with ErrPackTooLarge.
		over := cloneWirePack(t, pack)
		over.AssetManifest[4].ByteLen = wire.MaxExternalAssetBytes - (100 << 10)
		if _, err := fixture.ValidatePack(over, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrPackTooLarge) {
			t.Fatalf("expected ErrPackTooLarge when single copy exceeds budget, got %v", err)
		}
	})

	t.Run("IsolatorMaterializeRoundTripAndReload", func(t *testing.T) {
		p1, assets1, gPkt1 := makeGroundedPack(t, "r86", "fam_r86", 8601, "")
		p2, _, gPkt2 := makeGroundedPack(t, "r87", "fam_r87", 8701, "")
		gSHA1, err := wire.CanonicalSHA256(gPkt1)
		if err != nil {
			t.Fatal(err)
		}
		gSHA2, err := wire.CanonicalSHA256(gPkt2)
		if err != nil {
			t.Fatal(err)
		}
		docRef := groundeddocs.MustAssetRef(groundeddocs.DocFari5ID)
		docBytes, _ := groundeddocs.Bytes(groundeddocs.DocFari5ID)

		roots := makeTempRoots(t)
		iso, err := fixture.NewIsolator(roots, nil)
		if err != nil {
			t.Fatalf("NewIsolator: %v", err)
		}
		results, err := iso.MaterializeBatch([]wire.Pack{p1, p2}, fixture.ValidateOptions{Assets: assets1})
		if err != nil {
			_ = iso.Close()
			t.Fatalf("MaterializeBatch grounded packs failed: %v", err)
		}
		if len(results) != 2 {
			_ = iso.Close()
			t.Fatalf("len(results) = %d, want 2", len(results))
		}
		if err := iso.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		// Verify isolated roots, strict modes, packets, and shared embedded asset blob.
		assertStrictModes(t, roots.Candidate)
		assertStrictModes(t, roots.Grader)
		assertStrictModes(t, roots.Join)
		if err := fixture.VerifyIsolation(roots); err != nil {
			t.Fatalf("VerifyIsolation: %v", err)
		}

		cv, err := fixture.OpenCandidateView(roots.Candidate)
		if err != nil {
			t.Fatalf("OpenCandidateView: %v", err)
		}
		defer cv.Close()
		coldLoaded, err := cv.PacketByItemKey(p1.Packet.ItemKey)
		if err != nil || len(coldLoaded.Assets) != 0 {
			t.Fatalf("cold PacketByItemKey = (%+v, %v), want 0 assets", coldLoaded, err)
		}
		groundedLoaded1, err := cv.PacketByItemKey(gPkt1.ItemKey)
		if err != nil || len(groundedLoaded1.Assets) != 1 || groundedLoaded1.Assets[0] != docRef {
			t.Fatalf("grounded PacketByItemKey(p1) = (%+v, %v)", groundedLoaded1, err)
		}
		groundedLoaded2, err := cv.PacketByItemKey(gPkt2.ItemKey)
		if err != nil || len(groundedLoaded2.Assets) != 1 || groundedLoaded2.Assets[0] != docRef {
			t.Fatalf("grounded PacketByItemKey(p2) = (%+v, %v)", groundedLoaded2, err)
		}
		if gotSHA, _ := wire.CanonicalSHA256(groundedLoaded1); gotSHA != gSHA1 {
			t.Fatalf("p1 grounded SHA mismatch: %s != %s", gotSHA, gSHA1)
		}
		if gotSHA, _ := wire.CanonicalSHA256(groundedLoaded2); gotSHA != gSHA2 {
			t.Fatalf("p2 grounded SHA mismatch: %s != %s", gotSHA, gSHA2)
		}
		blob, err := cv.Asset(docRef.SHA256)
		if err != nil || !bytes.Equal(blob, docBytes) {
			t.Fatalf("candidate asset mismatch: err=%v len=%d want=%d", err, len(blob), len(docBytes))
		}
		idx, err := cv.Index()
		if err != nil {
			t.Fatal(err)
		}
		if len(idx.Assets) != 1 || idx.Assets[0].SHA256 != docRef.SHA256 {
			t.Fatalf("expected deduplicated CandidateIndex.Assets=[%s], got %+v", docRef.SHA256, idx.Assets)
		}

		// Verify GraderView and JoinView bindings for grounded condition.
		gv, err := fixture.OpenGraderView(roots.Grader)
		if err != nil {
			t.Fatal(err)
		}
		defer gv.Close()
		jv, err := fixture.OpenJoinView(roots.Join)
		if err != nil {
			t.Fatal(err)
		}
		defer jv.Close()
		_, entry, err := gv.OracleByItemKey(gPkt1.ItemKey)
		if err != nil || entry.PacketSHA != gSHA1 || entry.OracleSHA != p1.Case.OracleSHA || len(entry.BindingIDs) != 1 {
			t.Fatalf("OracleByItemKey(p1 grounded) = (%+v, %v)", entry, err)
		}
		rec, err := jv.Record(entry.BindingIDs[0])
		if err != nil || rec.Condition != wire.ConditionGrounded || rec.IsSibling || rec.PacketSHA != gSHA1 || rec.ItemKey != gPkt1.ItemKey {
			t.Fatalf("JoinRecord mismatch: (%+v, %v)", rec, err)
		}

		// Reopen Isolator: verify reloaded lineage rejects duplicate grounded item_key,
		// rejects failed half-grounded pack with zero disk mutation, and accepts an
		// ungrounded cold+grounded pack sharing one base item_key with identical SHA.
		candBefore, err := fixture.RootDigest(roots.Candidate)
		if err != nil {
			t.Fatal(err)
		}
		joinBefore, err := fixture.RootDigest(roots.Join)
		if err != nil {
			t.Fatal(err)
		}

		iso2, err := fixture.NewIsolator(roots, nil)
		if err != nil {
			t.Fatalf("reopen NewIsolator: %v", err)
		}
		defer iso2.Close()

		dupKeyPack, _, _ := makeGroundedPack(t, "r88", "fam_r88", 8801, "")
		for i := range dupKeyPack.Controls {
			c := &dupKeyPack.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := *c.SiblingPacket
				cp.ItemKey = gPkt1.ItemKey
				c.SiblingPacket = &cp
			}
		}
		resignPack(t, &dupKeyPack)
		if _, err := iso2.Materialize(dupKeyPack, fixture.ValidateOptions{Assets: assets1}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding on reloaded grounded item_key collision, got %v", err)
		}

		halfPack, _, _ := makeGroundedPack(t, "r89", "fam_r89", 8901, "")
		halfIdx := findControlIdx(t, halfPack, "ctrl_r89_grounded_mutant")
		halfPack.Controls[halfIdx].SiblingPacket = nil
		halfPack.Controls[halfIdx].PacketSHA = halfPack.Case.PacketSHA
		if _, err := iso2.Materialize(halfPack, fixture.ValidateOptions{Assets: assets1}); !errors.Is(err, fixture.ErrInvalidBinding) {
			t.Fatalf("expected ErrInvalidBinding for half-grounded Materialize, got %v", err)
		}
		if candAfter, _ := fixture.RootDigest(roots.Candidate); candAfter != candBefore {
			t.Fatal("failed Materialize mutated candidate root")
		}
		if joinAfter, _ := fixture.RootDigest(roots.Join); joinAfter != joinBefore {
			t.Fatal("failed Materialize mutated join root")
		}

		// Ungrounded pack sharing one base ItemKey across cold and grounded with identical PacketSHA.
		plainPack, _ := makeValidPack(t, packSpec{
			caseID:        "r90",
			familyID:      "fam_r90",
			domain:        wire.DomainFariRead,
			conditions:    []string{wire.ConditionCold, wire.ConditionGrounded},
			publicExample: `{"sample_seed":9001,"topic":"plain_shared_item_key"}`,
			seed:          9001,
		})
		if _, err := iso2.Materialize(plainPack, fixture.ValidateOptions{}); err != nil {
			t.Fatalf("ungrounded cold+grounded Materialize failed: %v", err)
		}
		if err := fixture.VerifyIsolation(roots); err != nil {
			t.Fatalf("VerifyIsolation after reload + append: %v", err)
		}
	})

	t.Run("ConcurrentValidatePackRace", func(t *testing.T) {
		pack, assets, _ := makeGroundedPack(t, "r80", "fam_r80", 8001, "")
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 10 {
					if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{Assets: assets}); err != nil {
						t.Errorf("concurrent ValidatePack failed: %v", err)
					}
				}
			}()
		}
		wg.Wait()
	})
}
