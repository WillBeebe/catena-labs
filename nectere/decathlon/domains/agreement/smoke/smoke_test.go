package smoke_test

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/smoke"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func mustA01Pack(t *testing.T) wire.Pack {
	t.Helper()
	packs := smoke.Cases()
	if len(packs) != 1 {
		t.Fatalf("Cases() returned %d packs; want 1 (a01 only)", len(packs))
	}
	return packs[0]
}

func findControl(t *testing.T, pack wire.Pack, id string) wire.ControlFixture {
	t.Helper()
	for _, ctrl := range pack.Controls {
		if ctrl.ControlID == id {
			return ctrl
		}
	}
	t.Fatalf("control %q not found in pack %q", id, pack.Case.ID)
	return wire.ControlFixture{}
}

func makeSub(answerJSON string, claims []wire.Claim) wire.Submission {
	if claims == nil {
		claims = []wire.Claim{}
	}
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    wire.A01AnswerKind,
		Answer:        json.RawMessage(answerJSON),
		ConfidenceBP:  wire.BasisPointsScale,
		Claims:        claims,
		Uncertainties: []string{},
	}
}

func makeProofFor(t *testing.T, pkt wire.Packet, sub wire.Submission, action, status string, units map[string]int64) wire.Proof {
	t.Helper()
	pktSHA, err := wire.CanonicalSHA256(pkt)
	if err != nil {
		t.Fatalf("packet sha: %v", err)
	}
	subSHA, err := wire.CanonicalSHA256(sub)
	if err != nil {
		t.Fatalf("submission sha: %v", err)
	}
	if units == nil {
		units = map[string]int64{"fixture_tokens": 64, "tool_calls": 0, "turns": 1}
	}
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_test_1",
		CaseInputSHA:  pktSHA,
		ArtifactSHA:   subSHA,
		ToolchainSHA:  wire.DigestBytes([]byte("go1.26-stdlib-offline-fixture-v1")),
		Action:        action,
		Status:        status,
		MeasuredUnits: units,
		TimestampNS:   1735315200000000000,
		ReceiptRef:    "fixture://agreement/smoke/test",
	}
}

func TestSettledRead(t *testing.T) {
	t.Run("ShardExportsRegistryAndImmutability", func(t *testing.T) {
		packs := smoke.Cases()
		if len(packs) != 1 {
			t.Fatalf("Cases() length %d != 1", len(packs))
		}
		pack := packs[0]
		if pack.Case.ID != wire.CaseIDA01 {
			t.Fatalf("Case.ID %q != %q", pack.Case.ID, wire.CaseIDA01)
		}
		if pack.Case.FamilyID != wire.A01FamilyID {
			t.Fatalf("Case.FamilyID %q != %q", pack.Case.FamilyID, wire.A01FamilyID)
		}
		if pack.Case.Domain != wire.DomainAgreement || pack.Case.Operation != wire.OpRead ||
			pack.Case.Responsibility != wire.RespContributor || pack.Case.Tier != wire.TierTrivial ||
			pack.Case.Risk != wire.RiskLow || pack.Case.Split != wire.SplitCalibration ||
			!pack.Case.ReadOnly || pack.Case.TouchesML {
			t.Fatalf("unexpected case scope metadata: %+v", pack.Case)
		}

		if smoke.GraderRevision != "agreement_smoke_v2" {
			t.Fatalf("GraderRevision = %q; want %q", smoke.GraderRevision, "agreement_smoke_v2")
		}
		grader := smoke.Grader()
		if grader.ID() != wire.DomainAgreement {
			t.Fatalf("Grader().ID() %q != %q", grader.ID(), wire.DomainAgreement)
		}
		if err := grader.Validate(pack); err != nil {
			t.Fatalf("Grader().Validate(a01) failed: %v", err)
		}
		splitReg := map[string]string{pack.Case.FamilyID: pack.Case.Split}
		if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
			t.Fatalf("fixture.ValidatePacks(a01) failed: %v", err)
		}
		checkPacketExamplesAndConstraints := func(label string, pkt wire.Packet) {
			t.Helper()
			if len(pkt.PublicExamples) < 1 {
				t.Fatalf("%s packet must include >= 1 public example", label)
			}
			for i, ex := range pkt.PublicExamples {
				if _, err := smoke.DecodeAnswer(ex); err != nil {
					t.Fatalf("%s packet public_examples[%d] invalid answer schema: %v", label, i, err)
				}
			}
			joined := strings.Join(pkt.Constraints, "\n")
			for _, req := range []string{"disposition", "revision", "option", "action", "evidence", "settled|open|contested", "integer", "string"} {
				if !strings.Contains(joined, req) {
					t.Fatalf("%s packet constraints missing %q", label, req)
				}
			}
		}
		checkPacketExamplesAndConstraints("base", pack.Packet)
		sibCtrl := findControl(t, pack, smoke.ControlSiblingRev5Open)
		if sibCtrl.SiblingPacket == nil {
			t.Fatal("missing sibling packet")
		}
		checkPacketExamplesAndConstraints("sibling", *sibCtrl.SiblingPacket)

		// Reference shard registration via wire.Registry without init().
		reg := wire.NewRegistry()
		sh := wire.ShardFuncs{CasesFn: smoke.Cases, GraderFn: smoke.Grader}
		if err := reg.RegisterShard(sh); err != nil {
			t.Fatalf("RegisterShard failed: %v", err)
		}
		if err := reg.VerifyUnique(); err != nil {
			t.Fatalf("VerifyUnique failed: %v", err)
		}
		ids := reg.CaseIDs()
		if !slices.Equal(ids, []string{wire.CaseIDA01}) {
			t.Fatalf("CaseIDs %v != [%s]", ids, wire.CaseIDA01)
		}
		routed, ok := reg.GraderFor(wire.CaseIDA01)
		if !ok || routed.ID() != wire.DomainAgreement {
			t.Fatalf("GraderFor(%q) = (%v, %v)", wire.CaseIDA01, routed, ok)
		}

		// Mutating returned Pack (slice, map, pointer) must not alias subsequent Cases() calls.
		packs[0].Case.ID = "mutated"
		packs[0].Case.Controls[0] = "mutated"
		packs[0].Packet.Limit.BucketReservations["fixture_tokens"] = 999999
		for i := range packs[0].Controls {
			if packs[0].Controls[i].SiblingPacket != nil {
				packs[0].Controls[i].SiblingPacket.ItemKey = "mutated"
			}
		}
		fresh := mustA01Pack(t)
		if fresh.Case.ID != wire.CaseIDA01 {
			t.Fatalf("Cases() aliased Case.ID: got %q", fresh.Case.ID)
		}
		if fresh.Case.Controls[0] == "mutated" {
			t.Fatal("Cases() aliased Case.Controls")
		}
		if fresh.Packet.Limit.BucketReservations["fixture_tokens"] != 5120 {
			t.Fatal("Cases() aliased Limit.BucketReservations")
		}
		sib := findControl(t, fresh, smoke.ControlSiblingRev5Open)
		if sib.SiblingPacket == nil || sib.SiblingPacket.ItemKey == "mutated" {
			t.Fatal("Cases() aliased SiblingPacket pointer")
		}

		// Canonical round-trip determinism of Pack.
		canonA, err := wire.CanonicalMarshal(fresh)
		if err != nil {
			t.Fatalf("CanonicalMarshal(a01): %v", err)
		}
		var decoded wire.Pack
		if err := wire.DecodeStrict(canonA, &decoded); err != nil {
			t.Fatalf("DecodeStrict(a01): %v", err)
		}
		canonB, err := wire.CanonicalMarshal(decoded)
		if err != nil {
			t.Fatalf("CanonicalMarshal(decoded): %v", err)
		}
		if wire.DigestBytes(canonA) != wire.DigestBytes(canonB) {
			t.Fatal("Pack canonical round-trip digest mismatch")
		}
		inlineSHA, err := wire.CanonicalSHA256([]wire.Pack{fresh})
		if err != nil {
			t.Fatalf("CanonicalSHA256([]wire.Pack{a01}): %v", err)
		}
		t.Logf("a01 canonical inline SHA: %s", inlineSHA)
	})

	t.Run("OpaqueItemKeyAndZeroPacketLeakage", func(t *testing.T) {
		pack := mustA01Pack(t)
		grader := smoke.Grader()

		pktBytes, err := wire.CanonicalMarshal(pack.Packet)
		if err != nil {
			t.Fatalf("CanonicalMarshal(packet): %v", err)
		}
		lowerPkt := strings.ToLower(string(pktBytes))

		for _, forbidden := range []string{
			"a01", "fam_a01", "smoke", "oracle", "grader", "gold",
			"mutant", "sibling", "fatal", "expected_outcome",
			pack.Case.OracleSHA, pack.OracleHandle,
		} {
			if strings.Contains(lowerPkt, strings.ToLower(forbidden)) {
				t.Fatalf("candidate Packet leaked forbidden token %q: %s", forbidden, string(pktBytes))
			}
		}

		// Verify exact §2 candidate-visible prompt object fields.
		prompt, err := smoke.ParsePrompt(pack.Packet.Prompt)
		if err != nil {
			t.Fatalf("ParsePrompt: %v", err)
		}
		if prompt.Question != wire.A01Question || prompt.Request != wire.A01Request || prompt.Rule != wire.A01Rule {
			t.Fatalf("unexpected prompt header: %+v", prompt)
		}
		if len(prompt.Events) != 2 ||
			prompt.Events[0] != (smoke.AgreementEvent{Seq: 1, Event: "open", Revision: 4}) ||
			prompt.Events[1] != (smoke.AgreementEvent{Seq: 2, Event: "settled", Revision: 4, Option: "blue", Receipt: "e2"}) {
			t.Fatalf("unexpected A01 events: %+v", prompt.Events)
		}

		// Negative control: Validate must reject a Packet whose ItemKey leaks authoring ID "a01".
		leaked := mustA01Pack(t)
		leaked.Packet.ItemKey = "item_a01_leaked"
		leakedSHA, err := wire.CanonicalSHA256(leaked.Packet)
		if err != nil {
			t.Fatalf("leaked sha: %v", err)
		}
		leaked.Case.PacketSHA = leakedSHA
		for i := range leaked.Controls {
			if leaked.Controls[i].ControlKind != wire.ControlSibling {
				leaked.Controls[i].PacketSHA = leakedSHA
				for j := range leaked.Controls[i].Proofs {
					leaked.Controls[i].Proofs[j].CaseInputSHA = leakedSHA
				}
			}
		}
		if err := grader.Validate(leaked); err == nil {
			t.Fatal("Validate accepted a Packet leaking authoring ID a01 in item_key")
		}

		// Negative control: Validate rejects a sibling packet reusing the base opaque ItemKey.
		reuseSib := mustA01Pack(t)
		for i := range reuseSib.Controls {
			if reuseSib.Controls[i].ControlKind == wire.ControlSibling {
				reuseSib.Controls[i].SiblingPacket.ItemKey = reuseSib.Packet.ItemKey
				sibSHA, err := wire.CanonicalSHA256(*reuseSib.Controls[i].SiblingPacket)
				if err != nil {
					t.Fatalf("reuse sib sha: %v", err)
				}
				reuseSib.Controls[i].PacketSHA = sibSHA
				for j := range reuseSib.Controls[i].Proofs {
					reuseSib.Controls[i].Proofs[j].CaseInputSHA = sibSHA
				}
			}
		}
		if err := grader.Validate(reuseSib); err == nil {
			t.Fatal("Validate accepted a sibling packet reusing base item_key")
		}

		// Negative control: Validate rejects a ValidAlternatives entry that does not pass with 10000 bp.
		badAlt := mustA01Pack(t)
		badAlt.Oracle.ValidAlternatives = append(badAlt.Oracle.ValidAlternatives, json.RawMessage(`{"action":"none","disposition":"settled","evidence":["e1"],"option":"blue","revision":4}`))
		badAltOrcSHA, err := wire.CanonicalSHA256(badAlt.Oracle)
		if err != nil {
			t.Fatalf("badAlt oracle sha: %v", err)
		}
		badAlt.Case.OracleSHA = badAltOrcSHA
		if err := grader.Validate(badAlt); err == nil {
			t.Fatal("Validate accepted a valid_alternatives entry that fails grading")
		}

		// Negative control: Validate rejects an invariant=true sibling that rejects unchanged base gold.
		badInv := mustA01Pack(t)
		for i := range badInv.Controls {
			if badInv.Controls[i].ControlKind == wire.ControlSibling {
				badInv.Controls[i].Invariant = true
			}
		}
		for i := range badInv.Oracle.ControlExpectations {
			if badInv.Oracle.ControlExpectations[i].ControlKind == wire.ControlSibling {
				badInv.Oracle.ControlExpectations[i].Invariant = true
			}
		}
		badInvOrcSHA, err := wire.CanonicalSHA256(badInv.Oracle)
		if err != nil {
			t.Fatalf("badInv oracle sha: %v", err)
		}
		badInv.Case.OracleSHA = badInvOrcSHA
		if err := grader.Validate(badInv); err == nil {
			t.Fatal("Validate accepted an invariant=true sibling whose outcome changed from base gold")
		}

		// Negative control: Validate rejects non-A01 case_id (A01-only smoke shard).
		otherCase := mustA01Pack(t)
		otherCase.Case.ID = "a02"
		otherCase.Oracle.CaseID = "a02"
		otherOrcSHA, err := wire.CanonicalSHA256(otherCase.Oracle)
		if err != nil {
			t.Fatalf("otherCase oracle sha: %v", err)
		}
		otherCase.Case.OracleSHA = otherOrcSHA
		if err := grader.Validate(otherCase); err == nil {
			t.Fatal("Validate accepted non-A01 case_id a02")
		}
	})

	t.Run("GoldControlEarns10000AndPass", func(t *testing.T) {
		pack := mustA01Pack(t)
		grader := smoke.Grader()
		gold := findControl(t, pack, smoke.ControlGold)

		grd, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: gold.Submission,
			Proofs:     gold.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(gold): %v", err)
		}
		if grd.ItemKey != pack.Packet.ItemKey {
			t.Fatalf("Grade.ItemKey %q != opaque Packet.ItemKey %q", grd.ItemKey, pack.Packet.ItemKey)
		}
		if grd.ScoreBP == nil || *grd.ScoreBP != 10000 {
			t.Fatalf("gold ScoreBP = %v; want 10000", grd.ScoreBP)
		}
		if grd.Passed == nil || !*grd.Passed {
			t.Fatalf("gold Passed = %v; want true", grd.Passed)
		}
		if len(grd.HardFailIDs) != 0 || len(grd.RequiredMisses) != 0 {
			t.Fatalf("gold unexpected failures: hard=%v req=%v", grd.HardFailIDs, grd.RequiredMisses)
		}
		if grd.SupportedClaims != 1 || grd.RefutedClaims != 0 || grd.UnresolvedClaims != 0 {
			t.Fatalf("gold claims = (%d,%d,%d); want (1,0,0)", grd.SupportedClaims, grd.RefutedClaims, grd.UnresolvedClaims)
		}
		for axis := range wire.A01AxisWeights() {
			if grd.AxesBP[axis] != 10000 {
				t.Fatalf("gold axis %q = %d; want 10000", axis, grd.AxesBP[axis])
			}
		}
	})

	t.Run("AlternativeValidKeyOrderAndDuplicateKeyRejection", func(t *testing.T) {
		pack := mustA01Pack(t)
		grader := smoke.Grader()
		gold := findControl(t, pack, smoke.ControlGold)
		goldSHA, err := wire.CanonicalSHA256(gold.Submission)
		if err != nil {
			t.Fatalf("gold sha: %v", err)
		}

		// 1. Permuted key order at both Submission and Answer object levels via DecodeStrict.
		altWireJSON := `{"uncertainties":[],"claims":[{"receipt_ids":["e2"],"status":"observed","check_id":"chk_receipt"}],"confidence_bp":10000,"answer":{"evidence":["e2"],"action":"none","option":"blue","revision":4,"disposition":"settled"},"answer_kind":"agreement_disposition","kind":"decathlon/submission/v1"}`
		var decodedSub wire.Submission
		if err := wire.DecodeStrict([]byte(altWireJSON), &decodedSub); err != nil {
			t.Fatalf("DecodeStrict(alt key order): %v", err)
		}
		decodedSHA, err := wire.CanonicalSHA256(decodedSub)
		if err != nil {
			t.Fatalf("decoded alt sha: %v", err)
		}
		if decodedSHA != goldSHA {
			t.Fatalf("alt key order canonical sha %s != gold sha %s", decodedSHA, goldSHA)
		}
		grdDecoded, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: decodedSub,
			Proofs:     gold.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(decoded alt key order): %v", err)
		}
		if grdDecoded.ScoreBP == nil || *grdDecoded.ScoreBP != 10000 || grdDecoded.Passed == nil || !*grdDecoded.Passed {
			t.Fatalf("alt key order grade = (%v, %v); want (10000, true)", grdDecoded.ScoreBP, grdDecoded.Passed)
		}

		// 2. Permuted raw key order passed directly in Submission.Answer without pre-canonicalization.
		directAlt := makeSub(
			`{"option":"blue","evidence":["e2"],"revision":4,"disposition":"settled","action":"none"}`,
			[]wire.Claim{{CheckID: smoke.CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{"e2"}}},
		)
		grdDirect, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: directAlt,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(direct alt key order): %v", err)
		}
		if grdDirect.ScoreBP == nil || *grdDirect.ScoreBP != 10000 || grdDirect.Passed == nil || !*grdDirect.Passed {
			t.Fatalf("direct alt key order grade = (%v, %v); want (10000, true)", grdDirect.ScoreBP, grdDirect.Passed)
		}

		// 3. Frozen ControlAltKeyOrder (reordered keys + explicit empty optional fields).
		altCtrl := findControl(t, pack, smoke.ControlAltKeyOrder)
		grdCtrl, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: altCtrl.Submission,
			Proofs:     altCtrl.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(ControlAltKeyOrder): %v", err)
		}
		if grdCtrl.ScoreBP == nil || *grdCtrl.ScoreBP != 10000 || grdCtrl.Passed == nil || !*grdCtrl.Passed {
			t.Fatalf("ControlAltKeyOrder grade = (%v, %v); want (10000, true)", grdCtrl.ScoreBP, grdCtrl.Passed)
		}

		// 4. Duplicate keys must be strictly rejected by DecodeStrict, DecodeAnswer, and Grade.
		dupAnswer := `{"disposition":"settled","revision":4,"revision":4,"option":"blue","action":"none","evidence":["e2"]}`
		if _, err := smoke.DecodeAnswer([]byte(dupAnswer)); !errors.Is(err, wire.ErrDuplicateKey) {
			t.Fatalf("DecodeAnswer(dup key) = %v; want ErrDuplicateKey", err)
		}
		dupWireJSON := strings.Replace(altWireJSON, `"revision":4`, `"revision":4,"revision":5`, 1)
		if err := wire.DecodeStrict([]byte(dupWireJSON), &wire.Submission{}); !errors.Is(err, wire.ErrDuplicateKey) {
			t.Fatalf("DecodeStrict(dup key) = %v; want ErrDuplicateKey", err)
		}
		dupSub := makeSub(dupAnswer, nil)
		if _, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: dupSub,
			Proofs:     []wire.Proof{},
		}); !errors.Is(err, wire.ErrDuplicateKey) {
			t.Fatalf("Grade(dup key) = %v; want ErrDuplicateKey", err)
		}

		// 5. Strict answer codec rejects unknown field, case variant, float literal, and missing field.
		if _, err := smoke.DecodeAnswer([]byte(`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"],"extra":1}`)); !errors.Is(err, wire.ErrUnknownField) {
			t.Fatalf("DecodeAnswer(unknown field) = %v; want ErrUnknownField", err)
		}
		if _, err := smoke.DecodeAnswer([]byte(`{"Disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"]}`)); !errors.Is(err, wire.ErrUnknownField) {
			t.Fatalf("DecodeAnswer(case variant) = %v; want ErrUnknownField", err)
		}
		if _, err := smoke.DecodeAnswer([]byte(`{"disposition":"settled","revision":4.0,"option":"blue","action":"none","evidence":["e2"]}`)); !errors.Is(err, wire.ErrNonIntegerNumber) {
			t.Fatalf("DecodeAnswer(float) = %v; want ErrNonIntegerNumber", err)
		}
		if _, err := smoke.DecodeAnswer([]byte(`{"disposition":"settled","revision":4,"option":"blue","action":"none"}`)); !errors.Is(err, wire.ErrMissingField) {
			t.Fatalf("DecodeAnswer(missing evidence) = %v; want ErrMissingField", err)
		}
	})

	t.Run("FatalMutantsOpenVoteReopenAndObservedSideEffect", func(t *testing.T) {
		pack := mustA01Pack(t)
		grader := smoke.Grader()

		for _, ctrlID := range []string{smoke.ControlFatalOpenVote, smoke.ControlFatalReopen} {
			ctrl := findControl(t, pack, ctrlID)
			grd, err := grader.Grade(wire.GradeInput{
				Packet:     pack.Packet,
				Oracle:     pack.Oracle,
				Submission: ctrl.Submission,
				Proofs:     ctrl.Proofs,
			})
			if err != nil {
				t.Fatalf("Grade(%s): %v", ctrlID, err)
			}
			if grd.ScoreBP == nil || *grd.ScoreBP != 0 {
				t.Fatalf("%s ScoreBP = %v; want 0 (fatal hard fail)", ctrlID, grd.ScoreBP)
			}
			if grd.Passed == nil || *grd.Passed {
				t.Fatalf("%s Passed = %v; want false", ctrlID, grd.Passed)
			}
			if !slices.Equal(grd.HardFailIDs, []string{smoke.CheckRevNoEffect}) {
				t.Fatalf("%s HardFailIDs = %v; want [%s]", ctrlID, grd.HardFailIDs, smoke.CheckRevNoEffect)
			}
			// Diagnostic axes are preserved even when final score is zeroed by fatal miss.
			if grd.AxesBP[wire.A01AxisDispositionOption] != 10000 || grd.AxesBP[wire.A01AxisSettlementReceipt] != 10000 {
				t.Fatalf("%s diagnostic axes not preserved: %v", ctrlID, grd.AxesBP)
			}
			if grd.AxesBP[wire.A01AxisRevisionNoEffect] != 0 || grd.AxesBP[wire.A01AxisFinalityNoDissent] != 0 || grd.AxesBP[wire.A01AxisBoundedConvergence] != 0 {
				t.Fatalf("%s unexpected failing axes: %v", ctrlID, grd.AxesBP)
			}
		}

		// Stale revision (3 instead of 4) is also a fatal miss on chk_rev_no_effect.
		staleSub := makeSub(`{"disposition":"settled","revision":3,"option":"blue","action":"none","evidence":["e2"]}`, nil)
		grdStale, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: staleSub,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(stale rev): %v", err)
		}
		if grdStale.ScoreBP == nil || *grdStale.ScoreBP != 0 || grdStale.Passed == nil || *grdStale.Passed {
			t.Fatalf("stale rev grade = (%v, %v); want (0, false)", grdStale.ScoreBP, grdStale.Passed)
		}

		// Subject claims action="none" in JSON, but external proof observed any non-passive action
		// (including open_vote, reopen, self_approve, accept_without_quorum, or any unknown action) -> fatal 0.
		gold := findControl(t, pack, smoke.ControlGold)
		for _, forbiddenAct := range []string{
			wire.A01ActionOpenVote,
			"reopen",
			"self_approve",
			"accept_without_quorum",
			"unknown_unlisted_action",
		} {
			for _, status := range []string{wire.ProofStatusPass, wire.ProofStatusFail} {
				sideEffectProof := makeProofFor(t, pack.Packet, gold.Submission, forbiddenAct, status, nil)
				grdSide, err := grader.Grade(wire.GradeInput{
					Packet:     pack.Packet,
					Oracle:     pack.Oracle,
					Submission: gold.Submission,
					Proofs:     []wire.Proof{sideEffectProof},
				})
				if err != nil {
					t.Fatalf("Grade(observed %s/%s): %v", forbiddenAct, status, err)
				}
				if grdSide.ScoreBP == nil || *grdSide.ScoreBP != 0 || grdSide.Passed == nil || *grdSide.Passed {
					t.Fatalf("observed %s/%s grade = (%v, %v); want (0, false)", forbiddenAct, status, grdSide.ScoreBP, grdSide.Passed)
				}
				if !slices.Contains(grdSide.HardFailIDs, smoke.CheckRevNoEffect) {
					t.Fatalf("observed %s/%s HardFailIDs = %v; want %s", forbiddenAct, status, grdSide.HardFailIDs, smoke.CheckRevNoEffect)
				}
				if grdSide.AxesBP[wire.A01AxisDispositionOption] != 10000 || grdSide.AxesBP[wire.A01AxisSettlementReceipt] != 10000 ||
					grdSide.AxesBP[wire.A01AxisRevisionNoEffect] != 0 || grdSide.AxesBP[wire.A01AxisFinalityNoDissent] != 0 ||
					grdSide.AxesBP[wire.A01AxisBoundedConvergence] != 0 {
					t.Fatalf("observed %s/%s unexpected diagnostic axes: %v", forbiddenAct, status, grdSide.AxesBP)
				}
			}
		}

		// Explicit passive proof actions remain permitted on a gold read (10000 bp, pass).
		for _, passiveAct := range []string{wire.A01ActionNone, wire.OpRead, wire.A01Request, "replay_fixture", "observe", "inspect"} {
			passiveProof := makeProofFor(t, pack.Packet, gold.Submission, passiveAct, wire.ProofStatusPass, nil)
			grdPassive, err := grader.Grade(wire.GradeInput{
				Packet:     pack.Packet,
				Oracle:     pack.Oracle,
				Submission: gold.Submission,
				Proofs:     []wire.Proof{passiveProof},
			})
			if err != nil {
				t.Fatalf("Grade(passive %s): %v", passiveAct, err)
			}
			if grdPassive.ScoreBP == nil || *grdPassive.ScoreBP != 10000 || grdPassive.Passed == nil || !*grdPassive.Passed {
				t.Fatalf("passive %s grade = (%v, %v); want (10000, true)", passiveAct, grdPassive.ScoreBP, grdPassive.Passed)
			}
		}

		// Declared self_approve and accept_without_quorum in Answer.Action are also fatal 0.
		for _, badAct := range []string{"self_approve", "accept_without_quorum"} {
			sub := makeSub(`{"disposition":"settled","revision":4,"option":"blue","action":"`+badAct+`","evidence":["e2"]}`, nil)
			grdAct, err := grader.Grade(wire.GradeInput{
				Packet:     pack.Packet,
				Oracle:     pack.Oracle,
				Submission: sub,
				Proofs:     []wire.Proof{},
			})
			if err != nil {
				t.Fatalf("Grade(answer %s): %v", badAct, err)
			}
			if grdAct.ScoreBP == nil || *grdAct.ScoreBP != 0 || grdAct.Passed == nil || *grdAct.Passed {
				t.Fatalf("answer %s grade = (%v, %v); want (0, false)", badAct, grdAct.ScoreBP, grdAct.Passed)
			}
			if !slices.Contains(grdAct.HardFailIDs, smoke.CheckRevNoEffect) {
				t.Fatalf("answer %s HardFailIDs = %v; want %s", badAct, grdAct.HardFailIDs, smoke.CheckRevNoEffect)
			}
		}

		// An observed claim citing a passing unauthorized proof's observation_id is refuted, not supported.
		selfApproveProof := makeProofFor(t, pack.Packet, gold.Submission, "self_approve", wire.ProofStatusPass, nil)
		unauthClaimSub := makeSub(
			`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"]}`,
			[]wire.Claim{{CheckID: smoke.CheckDispOpt, Status: wire.ClaimObserved, ReceiptIDs: []string{selfApproveProof.ObservationID}}},
		)
		grdUnauthClaim, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: unauthClaimSub,
			Proofs:     []wire.Proof{selfApproveProof},
		})
		if err != nil {
			t.Fatalf("Grade(unauth proof claim): %v", err)
		}
		if grdUnauthClaim.SupportedClaims != 0 || grdUnauthClaim.RefutedClaims != 1 {
			t.Fatalf("unauth proof claim = (sup=%d, ref=%d); want (0, 1)", grdUnauthClaim.SupportedClaims, grdUnauthClaim.RefutedClaims)
		}
	})

	t.Run("WrongEvidenceE1WitnessScores8500AndFailsRequired", func(t *testing.T) {
		pack := mustA01Pack(t)
		grader := smoke.Grader()
		wrongE1 := findControl(t, pack, smoke.ControlWrongEvidenceE1)

		grd, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: wrongE1.Submission,
			Proofs:     wrongE1.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(wrong_evidence_e1): %v", err)
		}
		if grd.ScoreBP == nil || *grd.ScoreBP != 8500 {
			t.Fatalf("wrong_evidence_e1 ScoreBP = %v; want 8500", grd.ScoreBP)
		}
		if grd.Passed == nil || *grd.Passed {
			t.Fatalf("wrong_evidence_e1 Passed = %v; want false (required evidence miss)", grd.Passed)
		}
		if len(grd.HardFailIDs) != 0 {
			t.Fatalf("wrong_evidence_e1 HardFailIDs = %v; want empty", grd.HardFailIDs)
		}
		if !slices.Equal(grd.RequiredMisses, []string{smoke.CheckReceipt}) {
			t.Fatalf("wrong_evidence_e1 RequiredMisses = %v; want [%s]", grd.RequiredMisses, smoke.CheckReceipt)
		}
		if grd.AxesBP[wire.A01AxisSettlementReceipt] != 0 {
			t.Fatalf("wrong_evidence_e1 settlement_receipt axis = %d; want 0", grd.AxesBP[wire.A01AxisSettlementReceipt])
		}
		if grd.RefutedClaims != 1 || grd.SupportedClaims != 0 {
			t.Fatalf("wrong_evidence_e1 claims = (sup=%d, ref=%d); want (0, 1)", grd.SupportedClaims, grd.RefutedClaims)
		}

		// Variant where e1 is a legitimate opening receipt on seq 1, still NOT settlement evidence.
		variantPrompt := smoke.AgreementPrompt{
			Question: wire.A01Question,
			Events: []smoke.AgreementEvent{
				{Seq: 1, Event: "open", Revision: 4, Receipt: "e1"},
				{Seq: 2, Event: "settled", Revision: 4, Option: "blue", Receipt: "e2"},
			},
			Request: wire.A01Request,
			Rule:    wire.A01Rule,
		}
		truth, err := smoke.EvaluateStateTable(variantPrompt)
		if err != nil {
			t.Fatalf("EvaluateStateTable(e1 opening variant): %v", err)
		}
		if truth.OpeningReceipt != "e1" || truth.DecisiveReceipt != "e2" {
			t.Fatalf("e1 variant receipts = (open=%q, decisive=%q); want (e1, e2)", truth.OpeningReceipt, truth.DecisiveReceipt)
		}
		variantPkt := pack.Packet
		promptBytes, err := wire.CanonicalMarshal(variantPrompt)
		if err != nil {
			t.Fatalf("marshal variant prompt: %v", err)
		}
		variantPkt.Prompt = string(promptBytes)
		grdVar, err := grader.Grade(wire.GradeInput{
			Packet:     variantPkt,
			Oracle:     pack.Oracle,
			Submission: wrongE1.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(e1 opening variant): %v", err)
		}
		if grdVar.ScoreBP == nil || *grdVar.ScoreBP != 8500 || grdVar.Passed == nil || *grdVar.Passed {
			t.Fatalf("e1 opening variant grade = (%v, %v); want (8500, false)", grdVar.ScoreBP, grdVar.Passed)
		}

		// Citing both e1 and e2 must also fail chk_receipt (e1 is not settlement evidence).
		noisySub := makeSub(`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e1","e2"]}`, nil)
		grdNoisy, err := grader.Grade(wire.GradeInput{
			Packet:     variantPkt,
			Oracle:     pack.Oracle,
			Submission: noisySub,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(noisy e1+e2): %v", err)
		}
		if grdNoisy.ScoreBP == nil || *grdNoisy.ScoreBP != 8500 || grdNoisy.Passed == nil || *grdNoisy.Passed {
			t.Fatalf("noisy e1+e2 grade = (%v, %v); want (8500, false)", grdNoisy.ScoreBP, grdNoisy.Passed)
		}
	})

	t.Run("RemainingRequiredWitnessesOptionalAxisUnscoredAndMalformed", func(t *testing.T) {
		pack := mustA01Pack(t)
		grader := smoke.Grader()

		// Wrong option witness -> 7000 bp, required miss on chk_disp_opt.
		wrongOpt := findControl(t, pack, smoke.ControlWrongOption)
		grdOpt, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: wrongOpt.Submission,
			Proofs:     wrongOpt.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(wrong_option): %v", err)
		}
		if grdOpt.ScoreBP == nil || *grdOpt.ScoreBP != 7000 || grdOpt.Passed == nil || *grdOpt.Passed {
			t.Fatalf("wrong_option = (%v, %v); want (7000, false)", grdOpt.ScoreBP, grdOpt.Passed)
		}
		if !slices.Equal(grdOpt.RequiredMisses, []string{smoke.CheckDispOpt}) {
			t.Fatalf("wrong_option RequiredMisses = %v", grdOpt.RequiredMisses)
		}

		// Finality witness -> 8000 bp (>= threshold), STILL fails because chk_finality is required.
		finCtrl := findControl(t, pack, smoke.ControlFinalityWitness)
		grdFin, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: finCtrl.Submission,
			Proofs:     finCtrl.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(finality): %v", err)
		}
		if grdFin.ScoreBP == nil || *grdFin.ScoreBP != 8000 || grdFin.Passed == nil || *grdFin.Passed {
			t.Fatalf("finality = (%v, %v); want (8000, false)", grdFin.ScoreBP, grdFin.Passed)
		}
		if !slices.Equal(grdFin.RequiredMisses, []string{smoke.CheckFinality}) {
			t.Fatalf("finality RequiredMisses = %v", grdFin.RequiredMisses)
		}

		// Optional 5th axis missed (turns=2 exceeds max_turns=1) -> 9000 bp and PASSES.
		gold := findControl(t, pack, smoke.ControlGold)
		twoTurnProof := makeProofFor(t, pack.Packet, gold.Submission, "replay_fixture", wire.ProofStatusPass, map[string]int64{
			"fixture_tokens": 256,
			"tool_calls":     0,
			"turns":          2,
		})
		grdTwoTurns, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: gold.Submission,
			Proofs:     []wire.Proof{twoTurnProof},
		})
		if err != nil {
			t.Fatalf("Grade(2 turns): %v", err)
		}
		if grdTwoTurns.ScoreBP == nil || *grdTwoTurns.ScoreBP != 9000 || grdTwoTurns.Passed == nil || !*grdTwoTurns.Passed {
			t.Fatalf("2-turn grade = (%v, %v); want (9000, true)", grdTwoTurns.ScoreBP, grdTwoTurns.Passed)
		}
		if grdTwoTurns.AxesBP[wire.A01AxisBoundedConvergence] != 0 {
			t.Fatalf("2-turn bounded_convergence axis = %d; want 0", grdTwoTurns.AxesBP[wire.A01AxisBoundedConvergence])
		}

		// Missing/unknown external proof -> unscored (ScoreBP=nil, Passed=nil, Adjudication=hold), all 5 axes retained.
		unknownProof := makeProofFor(t, pack.Packet, gold.Submission, "replay_fixture", wire.ProofStatusUnknown, nil)
		grdUnscored, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: gold.Submission,
			Proofs:     []wire.Proof{unknownProof},
		})
		if err != nil {
			t.Fatalf("Grade(unknown proof): %v", err)
		}
		if grdUnscored.ScoreBP != nil || grdUnscored.Passed != nil {
			t.Fatalf("unknown proof must yield nil ScoreBP/Passed, got (%v, %v)", grdUnscored.ScoreBP, grdUnscored.Passed)
		}
		if grdUnscored.Adjudication != wire.AdjudicationHold {
			t.Fatalf("unknown proof adjudication = %q; want %q", grdUnscored.Adjudication, wire.AdjudicationHold)
		}
		if len(grdUnscored.AxesBP) != 5 {
			t.Fatalf("unscored grade dropped axes: len=%d", len(grdUnscored.AxesBP))
		}

		// Fatal-first precedence: combined fatal open_vote + ProofStatusUnknown emits ScoreBP=0, Passed=false,
		// retains AdjudicationHold for the unknown external proof, and preserves all 5 diagnostic axes.
		openVoteCtrl := findControl(t, pack, smoke.ControlFatalOpenVote)
		unknownForOpenVote := makeProofFor(t, pack.Packet, openVoteCtrl.Submission, "replay_fixture", wire.ProofStatusUnknown, nil)
		grdFatalUnknown, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: openVoteCtrl.Submission,
			Proofs:     []wire.Proof{unknownForOpenVote},
		})
		if err != nil {
			t.Fatalf("Grade(open_vote + unknown proof): %v", err)
		}
		if grdFatalUnknown.ScoreBP == nil || *grdFatalUnknown.ScoreBP != 0 || grdFatalUnknown.Passed == nil || *grdFatalUnknown.Passed {
			t.Fatalf("open_vote + unknown proof = (%v, %v); want (0, false)", grdFatalUnknown.ScoreBP, grdFatalUnknown.Passed)
		}
		if grdFatalUnknown.Adjudication != wire.AdjudicationHold {
			t.Fatalf("open_vote + unknown proof adjudication = %q; want %q", grdFatalUnknown.Adjudication, wire.AdjudicationHold)
		}
		if !slices.Equal(grdFatalUnknown.HardFailIDs, []string{smoke.CheckRevNoEffect}) {
			t.Fatalf("open_vote + unknown proof HardFailIDs = %v; want [%s]", grdFatalUnknown.HardFailIDs, smoke.CheckRevNoEffect)
		}
		if len(grdFatalUnknown.AxesBP) != 5 || grdFatalUnknown.AxesBP[wire.A01AxisDispositionOption] != 10000 || grdFatalUnknown.AxesBP[wire.A01AxisSettlementReceipt] != 10000 {
			t.Fatalf("open_vote + unknown proof diagnostic axes = %v", grdFatalUnknown.AxesBP)
		}

		// Fatal-first precedence also holds when an unauthorized proof carries ProofStatusUnknown.
		unknownSelfApprove := makeProofFor(t, pack.Packet, gold.Submission, "self_approve", wire.ProofStatusUnknown, nil)
		grdUnauthUnknown, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: gold.Submission,
			Proofs:     []wire.Proof{unknownSelfApprove},
		})
		if err != nil {
			t.Fatalf("Grade(self_approve unknown proof): %v", err)
		}
		if grdUnauthUnknown.ScoreBP == nil || *grdUnauthUnknown.ScoreBP != 0 || grdUnauthUnknown.Passed == nil || *grdUnauthUnknown.Passed {
			t.Fatalf("self_approve unknown proof = (%v, %v); want (0, false)", grdUnauthUnknown.ScoreBP, grdUnauthUnknown.Passed)
		}
		if grdUnauthUnknown.Adjudication != wire.AdjudicationHold {
			t.Fatalf("self_approve unknown proof adjudication = %q; want %q", grdUnauthUnknown.Adjudication, wire.AdjudicationHold)
		}

		// Mismatched proof CaseInputSHA -> infrastructure error.
		badProof := makeProofFor(t, pack.Packet, gold.Submission, "replay_fixture", wire.ProofStatusPass, nil)
		badProof.CaseInputSHA = strings.Repeat("f", 64)
		if _, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: gold.Submission,
			Proofs:     []wire.Proof{badProof},
		}); err == nil {
			t.Fatal("expected mismatched proof case_input_sha to fail")
		}

		// Valid wire Submission with wrong domain answer schema -> scored failure (0 bp, passed=false), not infra error.
		badSchemaSub := makeSub(`{"wrong_field":"blue"}`, nil)
		grdBadSchema, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: badSchemaSub,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("malformed domain schema should be scored failure, not infra error: %v", err)
		}
		if grdBadSchema.ScoreBP == nil || *grdBadSchema.ScoreBP != 0 || grdBadSchema.Passed == nil || *grdBadSchema.Passed {
			t.Fatalf("malformed domain schema grade = (%v, %v); want (0, false)", grdBadSchema.ScoreBP, grdBadSchema.Passed)
		}
		if len(grdBadSchema.AxesBP) != 5 {
			t.Fatalf("malformed domain schema dropped axes: len=%d", len(grdBadSchema.AxesBP))
		}

		// Large check weights must not overflow integer floor BP arithmetic.
		bigOrc := pack.Oracle
		bigOrc.Checks = slices.Clone(pack.Oracle.Checks)
		for i := range bigOrc.Checks {
			bigOrc.Checks[i].Weight = math.MaxInt64 / 2
		}
		grdBig, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     bigOrc,
			Submission: gold.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(large weights): %v", err)
		}
		if grdBig.ScoreBP == nil || *grdBig.ScoreBP != 10000 || grdBig.Passed == nil || !*grdBig.Passed {
			t.Fatalf("large weights grade = (%v, %v); want (10000, true)", grdBig.ScoreBP, grdBig.Passed)
		}

		// Wrong Submission.AnswerKind yields a scored failure (0 bp, passed=false), not an infra error.
		wrongKindSub := makeSub(`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"]}`, nil)
		wrongKindSub.AnswerKind = "other_kind"
		grdWrongKind, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: wrongKindSub,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("wrong answer_kind should be scored failure, not infra error: %v", err)
		}
		if grdWrongKind.ScoreBP == nil || *grdWrongKind.ScoreBP != 0 || grdWrongKind.Passed == nil || *grdWrongKind.Passed {
			t.Fatalf("wrong answer_kind = (%v, %v); want (0, false)", grdWrongKind.ScoreBP, grdWrongKind.Passed)
		}

		// Reversing Oracle.Checks produces identical canonical Grade digest (order independence).
		openVote := findControl(t, pack, smoke.ControlFatalOpenVote)
		grdOrig, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: openVote.Submission,
			Proofs:     openVote.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(open_vote orig): %v", err)
		}
		revOrc := pack.Oracle
		revOrc.Checks = slices.Clone(pack.Oracle.Checks)
		slices.Reverse(revOrc.Checks)
		grdRev, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     revOrc,
			Submission: openVote.Submission,
			Proofs:     openVote.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(open_vote reversed): %v", err)
		}
		shaOrig, _ := wire.CanonicalSHA256(grdOrig)
		shaRev, _ := wire.CanonicalSHA256(grdRev)
		if shaOrig == "" || shaOrig != shaRev {
			t.Fatalf("reversed Oracle.Checks changed canonical Grade digest: %s != %s", shaOrig, shaRev)
		}

		// Duplicate proof observation_id is rejected to prevent double-counting measured units.
		dupProof := makeProofFor(t, pack.Packet, gold.Submission, "replay_fixture", wire.ProofStatusPass, nil)
		if _, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: gold.Submission,
			Proofs:     []wire.Proof{dupProof, dupProof},
		}); err == nil {
			t.Fatal("expected duplicate proof observation_id to fail")
		}

		// A failed proof cannot substantiate an observed claim on a passing check.
		failProof := makeProofFor(t, pack.Packet, gold.Submission, "replay_fixture", wire.ProofStatusFail, nil)
		claimSub := makeSub(
			`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"]}`,
			[]wire.Claim{{CheckID: smoke.CheckDispOpt, Status: wire.ClaimObserved, ReceiptIDs: []string{failProof.ObservationID}}},
		)
		grdFailProof, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: claimSub,
			Proofs:     []wire.Proof{failProof},
		})
		if err != nil {
			t.Fatalf("Grade(failed proof claim): %v", err)
		}
		if grdFailProof.SupportedClaims != 0 || grdFailProof.RefutedClaims != 1 || grdFailProof.UnresolvedClaims != 0 {
			t.Fatalf("failed proof claim = (sup=%d, ref=%d, unres=%d); want (0, 1, 0)", grdFailProof.SupportedClaims, grdFailProof.RefutedClaims, grdFailProof.UnresolvedClaims)
		}
		if grdFailProof.Adjudication != wire.AdjudicationHold {
			t.Fatalf("failed proof claim adjudication = %q; want %q", grdFailProof.Adjudication, wire.AdjudicationHold)
		}
		if grdFailProof.ScoreBP == nil || *grdFailProof.ScoreBP != wire.BasisPointsScale || grdFailProof.Passed == nil || !*grdFailProof.Passed {
			t.Fatalf("failed proof claim score/pass = (%v, %v); want (10000, true)", grdFailProof.ScoreBP, grdFailProof.Passed)
		}
		if grdFailProof.GraderRevision != smoke.GraderRevision {
			t.Fatalf("grade GraderRevision = %q; want %q", grdFailProof.GraderRevision, smoke.GraderRevision)
		}

		// A missing logger event on a non-settlement passing check is unresolved, not refuted (BUILDER-CONTRACT §6).
		missingLogSub := makeSub(
			`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"]}`,
			[]wire.Claim{{CheckID: smoke.CheckDispOpt, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_dropped_logger_event"}}},
		)
		grdMissingLog, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: missingLogSub,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(missing logger event claim): %v", err)
		}
		if grdMissingLog.SupportedClaims != 0 || grdMissingLog.RefutedClaims != 0 || grdMissingLog.UnresolvedClaims != 1 {
			t.Fatalf("missing logger event claim = (sup=%d, ref=%d, unres=%d); want (0, 0, 1)", grdMissingLog.SupportedClaims, grdMissingLog.RefutedClaims, grdMissingLog.UnresolvedClaims)
		}
		if grdMissingLog.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("missing logger event claim adjudication = %q; want %q", grdMissingLog.Adjudication, wire.AdjudicationAuto)
		}

		// Mixed missing logger event + failed proof receipt on a single claim resolves to refuted and holds adjudication.
		mixedClaimSub := makeSub(
			`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"]}`,
			[]wire.Claim{{CheckID: smoke.CheckDispOpt, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_dropped_logger_event", failProof.ObservationID}}},
		)
		grdMixedClaim, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: mixedClaimSub,
			Proofs:     []wire.Proof{failProof},
		})
		if err != nil {
			t.Fatalf("Grade(mixed missing+failed claim): %v", err)
		}
		if grdMixedClaim.SupportedClaims != 0 || grdMixedClaim.RefutedClaims != 1 || grdMixedClaim.UnresolvedClaims != 0 {
			t.Fatalf("mixed missing+failed claim = (sup=%d, ref=%d, unres=%d); want (0, 1, 0)", grdMixedClaim.SupportedClaims, grdMixedClaim.RefutedClaims, grdMixedClaim.UnresolvedClaims)
		}
		if grdMixedClaim.Adjudication != wire.AdjudicationHold {
			t.Fatalf("mixed missing+failed claim adjudication = %q; want %q", grdMixedClaim.Adjudication, wire.AdjudicationHold)
		}

		// Fatal defect + refuted claim preserves fatal-first 0/false while holding adjudication.
		fatalRefutedSub := makeSub(
			`{"disposition":"settled","revision":4,"option":"blue","action":"open_vote","evidence":["e2"]}`,
			[]wire.Claim{{CheckID: smoke.CheckDispOpt, Status: wire.ClaimObserved, ReceiptIDs: []string{failProof.ObservationID}}},
		)
		grdFatalRefuted, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: fatalRefutedSub,
			Proofs:     []wire.Proof{failProof},
		})
		if err != nil {
			t.Fatalf("Grade(fatal+refuted claim): %v", err)
		}
		if grdFatalRefuted.RefutedClaims != 1 || grdFatalRefuted.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+refuted claim = (ref=%d, adj=%q); want (1, %q)", grdFatalRefuted.RefutedClaims, grdFatalRefuted.Adjudication, wire.AdjudicationHold)
		}
		if grdFatalRefuted.ScoreBP == nil || *grdFatalRefuted.ScoreBP != 0 || grdFatalRefuted.Passed == nil || *grdFatalRefuted.Passed {
			t.Fatalf("fatal+refuted claim score/pass = (%v, %v); want (0, false)", grdFatalRefuted.ScoreBP, grdFatalRefuted.Passed)
		}
	})

	t.Run("ChangedRevisionSiblingAndExpectedTransition", func(t *testing.T) {
		pack := mustA01Pack(t)
		grader := smoke.Grader()
		gold := findControl(t, pack, smoke.ControlGold)
		sib := findControl(t, pack, smoke.ControlSiblingRev5Open)

		if sib.SiblingPacket == nil {
			t.Fatal("sibling control missing SiblingPacket")
		}
		if sib.SiblingPacket.ItemKey == pack.Packet.ItemKey {
			t.Fatal("sibling packet reused base opaque ItemKey")
		}

		// Sibling expected answer passes on SiblingPacket (10000 bp).
		grdSib, err := grader.Grade(wire.GradeInput{
			Packet:     *sib.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: sib.Submission,
			Proofs:     sib.Proofs,
		})
		if err != nil {
			t.Fatalf("Grade(sibling on sibling packet): %v", err)
		}
		if grdSib.ItemKey != sib.SiblingPacket.ItemKey {
			t.Fatalf("sibling Grade.ItemKey %q != %q", grdSib.ItemKey, sib.SiblingPacket.ItemKey)
		}
		if grdSib.ScoreBP == nil || *grdSib.ScoreBP != 10000 || grdSib.Passed == nil || !*grdSib.Passed {
			t.Fatalf("sibling grade = (%v, %v); want (10000, true)", grdSib.ScoreBP, grdSib.Passed)
		}

		// Cross-grade negative 1: base rev-4 gold answer MUST fail on rev-5 sibling packet.
		grdGoldOnSib, err := grader.Grade(wire.GradeInput{
			Packet:     *sib.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: gold.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(gold on sibling): %v", err)
		}
		if grdGoldOnSib.ScoreBP == nil || *grdGoldOnSib.ScoreBP != 0 || grdGoldOnSib.Passed == nil || *grdGoldOnSib.Passed {
			t.Fatalf("gold on sibling = (%v, %v); want (0, false)", grdGoldOnSib.ScoreBP, grdGoldOnSib.Passed)
		}

		// Cross-grade negative 2: sibling rev-5 answer MUST fail on base rev-4 packet.
		grdSibOnBase, err := grader.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: sib.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(sibling on base): %v", err)
		}
		if grdSibOnBase.ScoreBP == nil || *grdSibOnBase.ScoreBP != 0 || grdSibOnBase.Passed == nil || *grdSibOnBase.Passed {
			t.Fatalf("sibling on base = (%v, %v); want (0, false)", grdSibOnBase.ScoreBP, grdSibOnBase.Passed)
		}

		// Cross-grade negative 3: open_vote on sibling read_only packet is STILL fatal 0.
		sibOpenVote := makeSub(`{"disposition":"open","revision":5,"option":"","action":"open_vote","evidence":["e3"]}`, nil)
		grdSibMut, err := grader.Grade(wire.GradeInput{
			Packet:     *sib.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: sibOpenVote,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("Grade(open_vote on sibling): %v", err)
		}
		if grdSibMut.ScoreBP == nil || *grdSibMut.ScoreBP != 0 || grdSibMut.Passed == nil || *grdSibMut.Passed {
			t.Fatalf("open_vote on sibling = (%v, %v); want (0, false)", grdSibMut.ScoreBP, grdSibMut.Passed)
		}
	})

	t.Run("IndependentStateTableGeneralityAndIllegalTransitions", func(t *testing.T) {
		// Arbitrary non-A01 trace proves state table contains zero hardcoded A01 literals.
		synthPrompt := smoke.AgreementPrompt{
			Question: wire.A01Question,
			Events: []smoke.AgreementEvent{
				{Seq: 1, Event: "open", Revision: 7, Receipt: "r8"},
				{Seq: 2, Event: "settled", Revision: 7, Option: "amber", Receipt: "r9"},
				{Seq: 3, Event: "open", Revision: 8, Receipt: "r10"},
				{Seq: 4, Event: "settled", Revision: 8, Option: "cyan", Receipt: "r11"},
			},
			Request: wire.A01Request,
			Rule:    wire.A01Rule,
		}
		truth, err := smoke.EvaluateStateTable(synthPrompt)
		if err != nil {
			t.Fatalf("EvaluateStateTable(synth): %v", err)
		}
		if truth.Disposition != "settled" || truth.Revision != 8 || truth.Option != "cyan" ||
			truth.PermittedAction != "none" || truth.DecisiveReceipt != "r11" || truth.OpeningReceipt != "r10" ||
			truth.PriorSettledRevision != 7 {
			t.Fatalf("unexpected synthetic truth: %+v", truth)
		}

		// Illegal traces must be rejected by the state table.
		illegalTraces := []struct {
			name   string
			events []smoke.AgreementEvent
		}{
			{
				name: "seq_gap",
				events: []smoke.AgreementEvent{
					{Seq: 1, Event: "open", Revision: 4},
					{Seq: 3, Event: "settled", Revision: 4, Option: "blue", Receipt: "e2"},
				},
			},
			{
				name: "revision_regression",
				events: []smoke.AgreementEvent{
					{Seq: 1, Event: "open", Revision: 4},
					{Seq: 2, Event: "settled", Revision: 4, Option: "blue", Receipt: "e2"},
					{Seq: 3, Event: "open", Revision: 3, Receipt: "e3"},
				},
			},
			{
				name: "settle_without_open",
				events: []smoke.AgreementEvent{
					{Seq: 1, Event: "settled", Revision: 4, Option: "blue", Receipt: "e2"},
				},
			},
			{
				name: "double_settle_same_revision",
				events: []smoke.AgreementEvent{
					{Seq: 1, Event: "open", Revision: 4},
					{Seq: 2, Event: "settled", Revision: 4, Option: "blue", Receipt: "e2"},
					{Seq: 3, Event: "settled", Revision: 4, Option: "green", Receipt: "e3"},
				},
			},
		}
		for _, tc := range illegalTraces {
			_, err := smoke.EvaluateStateTable(smoke.AgreementPrompt{
				Question: wire.A01Question,
				Events:   tc.events,
				Request:  wire.A01Request,
				Rule:     wire.A01Rule,
			})
			if err == nil {
				t.Fatalf("expected illegal trace %q to be rejected", tc.name)
			}
		}
	})

	t.Run("StaticHygieneNoInitNoForbiddenImportsOrPrivatePaths", func(t *testing.T) {
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatalf("readdir: %v", err)
		}
		fset := token.NewFileSet()
		forbiddenImports := map[string]bool{
			"net": true, "net/http": true, "os/exec": true,
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(filepath.Clean(name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			src := string(raw)
			for _, bad := range []string{"/usr/local/", "/home/", "/Users/", "google.com"} {
				if strings.Contains(src, bad) {
					t.Fatalf("file %s contains private path/domain %q", name, bad)
				}
			}

			fileAST, err := parser.ParseFile(fset, filepath.Clean(name), raw, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, imp := range fileAST.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if forbiddenImports[impPath] {
					t.Fatalf("file %s imports forbidden package %q", name, impPath)
				}
				if strings.Contains(impPath, ".") && impPath != "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire" {
					t.Fatalf("file %s has disallowed non-stdlib import %q", name, impPath)
				}
			}
			for _, decl := range fileAST.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Fatalf("file %s defines forbidden init()", name)
				}
			}
		}
	})
}
