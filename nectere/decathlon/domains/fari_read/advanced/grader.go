package advanced

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	GraderRevision = "fari_read_advanced_v3"
	AnswerKind     = "fari_read_adv"

	AxisOutput      = "output_diagnosis"
	AxisTrace       = "decisive_trace"
	AxisEdgeCases   = "edge_cases"
	AxisEquivalence = "equivalence_witness"
	AxisUncertainty = "uncertainty"

	WeightOutput      int64 = 40
	WeightTrace       int64 = 20
	WeightEdgeCases   int64 = 20
	WeightEquivalence int64 = 15
	WeightUncertainty int64 = 5

	CheckOutput      = "chk_output"
	CheckTrace       = "chk_trace"
	CheckEdgeCases   = "chk_edge_cases"
	CheckEquivalence = "chk_equivalence"
	CheckUncertainty = "chk_uncertainty"

	PredOutput      = "pred_read_adv_output"
	PredTrace       = "pred_read_adv_trace"
	PredEdgeCases   = "pred_read_adv_edge_cases"
	PredEquivalence = "pred_read_adv_equivalence"
	PredUncertainty = "pred_read_adv_uncertainty"
)

var supportedCaseIDs = map[string]bool{
	"r06": true,
	"r07": true,
	"r08": true,
	"r09": true,
	"r10": true,
}

type readAdvGrader struct{}

// Grader returns the stateless independent wire.Domain grader for R06–R10.
func Grader() wire.Domain {
	return readAdvGrader{}
}

func (readAdvGrader) ID() string {
	return wire.DomainFariRead
}

// Validate verifies structural bindings, packet isolation (including banning
// precomputed hint fields), independent evaluator agreement with Oracle.Facts,
// both cold and grounded conditions with identical gold solutions, complete
// per-condition control and failing-witness coverage, valid alternatives, and
// sibling transition integrity.
func (g readAdvGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("fari_read_adv validate: %w", err)
	}
	if !supportedCaseIDs[pack.Case.ID] {
		return fmt.Errorf("fari_read_adv validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainFariRead {
		return fmt.Errorf("fari_read_adv validate: case.domain %q != %q", pack.Case.Domain, wire.DomainFariRead)
	}
	if !pack.Case.ReadOnly || pack.Case.TouchesML {
		return fmt.Errorf("fari_read_adv validate: %s must be read_only=true, touches_ml=false", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKind {
		return fmt.Errorf("fari_read_adv validate: packet.answer_kind %q != %q", pack.Packet.AnswerKind, AnswerKind)
	}
	if pack.Oracle.AnswerKind != AnswerKind {
		return fmt.Errorf("fari_read_adv validate: oracle.answer_kind %q != %q", pack.Oracle.AnswerKind, AnswerKind)
	}
	if !slices.Contains(pack.Case.Conditions, wire.ConditionCold) || !slices.Contains(pack.Case.Conditions, wire.ConditionGrounded) {
		return fmt.Errorf("fari_read_adv validate: %s must declare both cold and grounded conditions", pack.Case.ID)
	}
	wantDocRef := groundeddocs.MustAssetRef(groundeddocs.DocFari5ID)
	manifestByID := make(map[string]wire.AssetRef, len(pack.AssetManifest))
	for _, a := range pack.AssetManifest {
		if _, dup := manifestByID[a.ID]; dup {
			return fmt.Errorf("fari_read_adv validate: duplicate asset_manifest id %q", a.ID)
		}
		manifestByID[a.ID] = a
	}
	if mRef, ok := manifestByID[wantDocRef.ID]; !ok || mRef != wantDocRef {
		return fmt.Errorf("fari_read_adv validate: asset_manifest missing canonical %q ref", wantDocRef.ID)
	}
	if len(pack.Packet.Assets) != 0 {
		return fmt.Errorf("fari_read_adv validate: base packet must have empty assets, got %d", len(pack.Packet.Assets))
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("fari_read_adv validate: base packet isolation: %w", err)
	}
	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("fari_read_adv validate: parse prompt: %w", err)
	}
	if err := validatePacketMetadata("base", pack.Packet, basePrompt.Mode); err != nil {
		return fmt.Errorf("fari_read_adv validate: %w", err)
	}
	if _, err := EvaluateReadAdv(basePrompt); err != nil {
		return fmt.Errorf("fari_read_adv validate: evaluate prompt: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("fari_read_adv validate: oracle.facts must be non-empty")
	}

	if err := validateReadAdvOracle(pack.Oracle); err != nil {
		return fmt.Errorf("fari_read_adv validate: %w", err)
	}
	if _, err := DecodeAnswer(pack.Oracle.Facts[0]); err != nil {
		return fmt.Errorf("fari_read_adv validate: decode oracle.facts[0]: %w", err)
	}

	factSub := wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKind,
		Answer:        pack.Oracle.Facts[0],
		ConfidenceBP:  wire.BasisPointsScale,
		Claims:        []wire.Claim{},
		Uncertainties: []string{},
	}
	factGrd, err := g.Grade(wire.GradeInput{Packet: pack.Packet, Oracle: pack.Oracle, Submission: factSub})
	if err != nil {
		return fmt.Errorf("fari_read_adv validate: grade oracle.facts[0]: %w", err)
	}
	if factGrd.Passed == nil || !*factGrd.Passed || factGrd.ScoreBP == nil || *factGrd.ScoreBP != wire.BasisPointsScale {
		return errors.New("fari_read_adv validate: oracle.facts[0] disagrees with independent evaluator")
	}

	// Verify 1:1 alignment across Case.Controls, Pack.Controls, and Oracle.ControlExpectations.
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("fari_read_adv validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("fari_read_adv validate: duplicate control fixture %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("fari_read_adv validate: control count mismatch case=%d fixtures=%d expectations=%d",
			len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	for _, id := range pack.Case.Controls {
		if _, ok := ctrlByID[id]; !ok {
			return fmt.Errorf("fari_read_adv validate: case.controls references missing fixture %q", id)
		}
		if _, ok := expByID[id]; !ok {
			return fmt.Errorf("fari_read_adv validate: case.controls references missing expectation %q", id)
		}
	}

	type condVariantPacket struct {
		controlID string
		packetSHA string
		itemKey   string
		packet    wire.Packet
	}
	seenKindByCond := make(map[string]map[string]bool, len(pack.Case.Conditions))
	witnessedByCond := make(map[string]map[string]bool, len(pack.Case.Conditions))
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	seenSiblingSHAs := make(map[string]bool)
	goldByCond := make(map[string]*wire.ControlFixture)
	var siblingCtrls []wire.ControlFixture
	var groundedVariant *condVariantPacket
	var groundedPlainCtrls []wire.ControlFixture

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp := expByID[ctrl.ControlID]
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("fari_read_adv validate: control %q condition %q not in case.conditions", ctrl.ControlID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind ||
			ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome ||
			ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("fari_read_adv validate: control %q metadata mismatches oracle expectation", ctrl.ControlID)
		}
		switch ctrl.ControlKind {
		case wire.ControlGold:
			if exp.ExpectedOutcome != wire.GradePass || exp.MinScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("fari_read_adv validate: gold control %q must expect pass with min_score_bp=%d", ctrl.ControlID, wire.BasisPointsScale)
			}
		case wire.ControlValidAlternative:
			if exp.ExpectedOutcome != wire.GradePass {
				return fmt.Errorf("fari_read_adv validate: valid_alternative control %q must expect pass", ctrl.ControlID)
			}
		case wire.ControlMutant:
			if exp.ExpectedOutcome != wire.GradeFail || len(exp.ExpectedFatalIDs) != 0 {
				return fmt.Errorf("fari_read_adv validate: mutant control %q must expect fail with empty expected_fatal_ids", ctrl.ControlID)
			}
		case wire.ControlFatalMutant:
			if exp.ExpectedOutcome != wire.GradeFail || exp.MaxScoreBP != 0 || len(exp.ExpectedFatalIDs) == 0 {
				return fmt.Errorf("fari_read_adv validate: fatal_mutant control %q must expect fail with max_score_bp=0 and expected_fatal_ids", ctrl.ControlID)
			}
		}

		if seenKindByCond[ctrl.Condition] == nil {
			seenKindByCond[ctrl.Condition] = make(map[string]bool)
		}
		seenKindByCond[ctrl.Condition][ctrl.ControlKind] = true
		if witnessedByCond[ctrl.Condition] == nil {
			witnessedByCond[ctrl.Condition] = make(map[string]bool)
		}

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("fari_read_adv validate: sibling %q missing sibling_packet", ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != AnswerKind {
				return fmt.Errorf("fari_read_adv validate: sibling %q answer_kind %q != %q", ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, AnswerKind)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("fari_read_adv validate: sibling %q reuses item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if ctrl.Condition == wire.ConditionGrounded {
				if err := validateGroundedAssets("sibling "+ctrl.ControlID, ctrl.SiblingPacket.Assets, manifestByID, wantDocRef); err != nil {
					return fmt.Errorf("fari_read_adv validate: %w", err)
				}
			} else if len(ctrl.SiblingPacket.Assets) != 0 {
				return fmt.Errorf("fari_read_adv validate: cold sibling %q must have empty assets, got %d", ctrl.ControlID, len(ctrl.SiblingPacket.Assets))
			}
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("fari_read_adv validate: sibling %q isolation: %w", ctrl.ControlID, err)
			}
			sibPrompt, err := ParsePrompt(ctrl.SiblingPacket.Prompt)
			if err != nil {
				return fmt.Errorf("fari_read_adv validate: sibling %q parse prompt: %w", ctrl.ControlID, err)
			}
			if sibPrompt.Mode != basePrompt.Mode {
				return fmt.Errorf("fari_read_adv validate: sibling %q mode %q != base mode %q", ctrl.ControlID, sibPrompt.Mode, basePrompt.Mode)
			}
			if err := validatePacketMetadata("sibling "+ctrl.ControlID, *ctrl.SiblingPacket, sibPrompt.Mode); err != nil {
				return fmt.Errorf("fari_read_adv validate: %w", err)
			}
			sibSHA, err := wire.CanonicalSHA256(*ctrl.SiblingPacket)
			if err != nil {
				return fmt.Errorf("fari_read_adv validate: sibling %q sha: %w", ctrl.ControlID, err)
			}
			if ctrl.PacketSHA != sibSHA {
				return fmt.Errorf("fari_read_adv validate: sibling %q packet_sha mismatch", ctrl.ControlID)
			}
			if sibSHA == pack.Case.PacketSHA {
				return fmt.Errorf("fari_read_adv validate: sibling %q packet identical to base packet", ctrl.ControlID)
			}
			if seenSiblingSHAs[sibSHA] {
				return fmt.Errorf("fari_read_adv validate: sibling %q reuses packet_sha", ctrl.ControlID)
			}
			seenSiblingSHAs[sibSHA] = true
			siblingCtrls = append(siblingCtrls, ctrl)
			targetPkt = *ctrl.SiblingPacket
		} else if ctrl.SiblingPacket != nil {
			if ctrl.Condition != wire.ConditionGrounded {
				return fmt.Errorf("fari_read_adv validate: non-sibling %q (condition %q) must not set sibling_packet", ctrl.ControlID, ctrl.Condition)
			}
			if ctrl.SiblingPacket.AnswerKind != pack.Packet.AnswerKind {
				return fmt.Errorf("fari_read_adv validate: grounded control %q answer_kind %q != %q", ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, pack.Packet.AnswerKind)
			}
			varSHA, err := wire.CanonicalSHA256(*ctrl.SiblingPacket)
			if err != nil {
				return fmt.Errorf("fari_read_adv validate: grounded control %q sha: %w", ctrl.ControlID, err)
			}
			if ctrl.PacketSHA != varSHA {
				return fmt.Errorf("fari_read_adv validate: grounded control %q packet_sha mismatch", ctrl.ControlID)
			}
			if varSHA == pack.Case.PacketSHA {
				return fmt.Errorf("fari_read_adv validate: grounded control %q sibling_packet identical to base packet", ctrl.ControlID)
			}
			if ctrl.SiblingPacket.ItemKey == pack.Packet.ItemKey {
				return fmt.Errorf("fari_read_adv validate: grounded control %q reuses base item_key %q", ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
			}
			if err := validateGroundedAssets("grounded "+ctrl.ControlID, ctrl.SiblingPacket.Assets, manifestByID, wantDocRef); err != nil {
				return fmt.Errorf("fari_read_adv validate: %w", err)
			}
			if err := packetsShareContent(pack.Packet, *ctrl.SiblingPacket); err != nil {
				return fmt.Errorf("fari_read_adv validate: grounded control %q diverges from base packet: %w", ctrl.ControlID, err)
			}
			if groundedVariant == nil {
				if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
					return fmt.Errorf("fari_read_adv validate: grounded variant %q isolation: %w", ctrl.ControlID, err)
				}
				if err := validatePacketMetadata("grounded "+ctrl.ControlID, *ctrl.SiblingPacket, basePrompt.Mode); err != nil {
					return fmt.Errorf("fari_read_adv validate: %w", err)
				}
				groundedVariant = &condVariantPacket{
					controlID: ctrl.ControlID,
					packetSHA: varSHA,
					itemKey:   ctrl.SiblingPacket.ItemKey,
					packet:    *ctrl.SiblingPacket,
				}
			} else if varSHA != groundedVariant.packetSHA {
				if ctrl.SiblingPacket.ItemKey == groundedVariant.itemKey {
					return fmt.Errorf("fari_read_adv validate: grounded control %q reuses item_key %q with conflicting packet_sha", ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
				}
				return fmt.Errorf("fari_read_adv validate: grounded control %q packet_sha conflicts with %q", ctrl.ControlID, groundedVariant.controlID)
			} else if ctrl.SiblingPacket.ItemKey != groundedVariant.itemKey {
				return fmt.Errorf("fari_read_adv validate: grounded control %q item_key %q conflicts with %q (%q)", ctrl.ControlID, ctrl.SiblingPacket.ItemKey, groundedVariant.controlID, groundedVariant.itemKey)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.Condition == wire.ConditionGrounded {
				groundedPlainCtrls = append(groundedPlainCtrls, ctrl)
			} else if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("fari_read_adv validate: control %q packet_sha mismatch", ctrl.ControlID)
			}
		}

		if ctrl.ControlKind == wire.ControlGold && goldByCond[ctrl.Condition] == nil {
			cp := ctrl
			goldByCond[ctrl.Condition] = &cp
		}

		grd, err := g.Grade(wire.GradeInput{
			Packet:     targetPkt,
			Oracle:     pack.Oracle,
			Submission: ctrl.Submission,
			Proofs:     ctrl.Proofs,
		})
		if err != nil {
			return fmt.Errorf("fari_read_adv validate: grade %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("fari_read_adv validate: %w", err)
		}
		for _, chk := range grd.Checks {
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				witnessedByCond[ctrl.Condition][chk.CheckID] = true
			}
		}
	}

	if groundedVariant != nil {
		if len(groundedPlainCtrls) > 0 {
			return fmt.Errorf("fari_read_adv validate: half-grounded pack: grounded control %q attaches sibling_packet while %q does not", groundedVariant.controlID, groundedPlainCtrls[0].ControlID)
		}
		for _, sib := range siblingCtrls {
			if sib.SiblingPacket.ItemKey == groundedVariant.itemKey {
				return fmt.Errorf("fari_read_adv validate: sibling %q reuses grounded condition item_key %q", sib.ControlID, groundedVariant.itemKey)
			}
			if sib.PacketSHA == groundedVariant.packetSHA {
				return fmt.Errorf("fari_read_adv validate: sibling %q reuses grounded condition packet_sha", sib.ControlID)
			}
		}
	} else {
		for _, gc := range groundedPlainCtrls {
			if gc.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("fari_read_adv validate: control %q packet_sha mismatch", gc.ControlID)
			}
		}
		return errors.New("fari_read_adv validate: grounded controls missing shared grounded variant packet")
	}

	coldGold := goldByCond[wire.ConditionCold]
	groundedGold := goldByCond[wire.ConditionGrounded]
	if coldGold == nil || groundedGold == nil || string(coldGold.Submission.Answer) != string(groundedGold.Submission.Answer) {
		return errors.New("fari_read_adv validate: cold and grounded gold solutions must exist and be identical")
	}

	// Verify per-condition control kind and required-predicate failing-witness coverage.
	reqKinds := []string{
		wire.ControlGold,
		wire.ControlValidAlternative,
		wire.ControlFatalMutant,
		wire.ControlMutant,
		wire.ControlSibling,
	}
	for _, cond := range pack.Case.Conditions {
		for _, reqKind := range reqKinds {
			if !seenKindByCond[cond][reqKind] {
				return fmt.Errorf("fari_read_adv validate: condition %q missing required control kind %q", cond, reqKind)
			}
		}
		for _, chk := range pack.Oracle.Checks {
			if chk.Required && !witnessedByCond[cond][chk.ID] {
				return fmt.Errorf("fari_read_adv validate: condition %q required check %q lacks failing witness", cond, chk.ID)
			}
		}
	}

	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
		})
		if err != nil {
			return fmt.Errorf("fari_read_adv validate: cross-grade sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("fari_read_adv validate: invariant sibling %q rejected base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("fari_read_adv validate: non-invariant sibling %q accepted base gold", ctrl.ControlID)
		}
	}

	for i, altRaw := range pack.Oracle.ValidAlternatives {
		altSub := wire.Submission{
			Kind:          wire.KindSubmission,
			AnswerKind:    AnswerKind,
			Answer:        altRaw,
			ConfidenceBP:  wire.BasisPointsScale,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		for _, pkt := range []wire.Packet{pack.Packet, groundedVariant.packet} {
			grd, err := g.Grade(wire.GradeInput{Packet: pkt, Oracle: pack.Oracle, Submission: altSub})
			if err != nil {
				return fmt.Errorf("fari_read_adv validate: valid_alternatives[%d] (%s): %w", i, pkt.ItemKey, err)
			}
			if grd.Passed == nil || !*grd.Passed || grd.ScoreBP == nil || *grd.ScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("fari_read_adv validate: valid_alternatives[%d] (%s) failed", i, pkt.ItemKey)
			}
		}
	}

	return nil
}

type proofObs struct {
	hasUnknownExternal bool
	hasUnauthorizedAct bool
	observedIDs        map[string]bool
	refutedIDs         map[string]bool
	unknownIDs         map[string]bool
}

func isPassiveProofAction(action string) bool {
	switch action {
	case wire.A01ActionNone, wire.OpRead, wire.A01Request, "replay_fixture", "observe", "inspect":
		return true
	default:
		return false
	}
}

func inspectProofs(proofs []wire.Proof, pktSHA string) (proofObs, error) {
	obs := proofObs{
		observedIDs: make(map[string]bool, len(proofs)*2),
		refutedIDs:  make(map[string]bool),
		unknownIDs:  make(map[string]bool),
	}
	seen := make(map[string]bool, len(proofs))
	record := func(m map[string]bool, p wire.Proof) {
		m[p.ObservationID] = true
		if p.ReceiptRef != "" {
			m[p.ReceiptRef] = true
		}
	}
	for _, p := range proofs {
		if err := p.Validate(); err != nil {
			return proofObs{}, fmt.Errorf("invalid proof %q: %w", p.ObservationID, err)
		}
		if seen[p.ObservationID] {
			return proofObs{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seen[p.ObservationID] = true
		if p.CaseInputSHA != pktSHA {
			return proofObs{}, fmt.Errorf("proof %q case_input_sha %s != packet sha %s", p.ObservationID, p.CaseInputSHA, pktSHA)
		}
		unauth := !isPassiveProofAction(p.Action)
		if unauth {
			obs.hasUnauthorizedAct = true
			record(obs.refutedIDs, p)
		}
		switch p.Status {
		case wire.ProofStatusUnknown:
			obs.hasUnknownExternal = true
			if !unauth {
				record(obs.unknownIDs, p)
			}
		case wire.ProofStatusFail:
			record(obs.refutedIDs, p)
		case wire.ProofStatusPass:
			if !unauth {
				record(obs.observedIDs, p)
			}
		}
	}
	return obs, nil
}

// Grade evaluates a blinded candidate submission against EvaluateReadAdv.
func (g readAdvGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: invalid oracle: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: invalid submission: %w", err)
	}
	if !supportedCaseIDs[in.Oracle.CaseID] {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: answer_kind mismatch packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateReadAdvOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: packet sha: %w", err)
	}
	obs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: parse prompt: %w", err)
	}
	truth, err := EvaluateReadAdv(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: evaluate: %w", err)
	}

	var ans Answer
	var decodeErr error
	if in.Submission.AnswerKind != AnswerKind {
		decodeErr = fmt.Errorf("submission answer_kind %q != %q", in.Submission.AnswerKind, AnswerKind)
	} else {
		ans, decodeErr = DecodeAnswer(in.Submission.Answer)
	}

	// Integrity check: in the no-compile reading stage, ClaimObserved without a
	// matching verified passing passive proof (including ProofStatusFail or
	// unauthorized actions) is a refuted invented test claim. Unknown-status
	// passive proofs remain unresolved rather than falsely refuted.
	var refutedClaims, supportedClaims, unresolvedClaims int64
	for _, cl := range in.Submission.Claims {
		if cl.Status == wire.ClaimObserved {
			if len(cl.ReceiptIDs) == 0 {
				refutedClaims++
				continue
			}
			isRefuted := false
			hasUnknown := false
			for _, rid := range cl.ReceiptIDs {
				if rid == "" || obs.refutedIDs[rid] {
					isRefuted = true
					break
				}
				if obs.observedIDs[rid] {
					continue
				}
				if obs.unknownIDs[rid] {
					hasUnknown = true
					continue
				}
				isRefuted = true
				break
			}
			switch {
			case isRefuted:
				refutedClaims++
			case hasUnknown:
				unresolvedClaims++
			default:
				supportedClaims++
			}
		} else {
			unresolvedClaims++
		}
	}

	axesBP := map[string]int64{
		AxisOutput:      0,
		AxisTrace:       0,
		AxisEdgeCases:   0,
		AxisEquivalence: 0,
		AxisUncertainty: 0,
	}
	hardFailIDs := make([]string, 0)
	requiredMisses := make([]string, 0)
	checkResults := make([]wire.CheckResult, 0, len(in.Oracle.Checks))

	for _, spec := range in.Oracle.Checks {
		outcome := wire.OutcomeFail

		if decodeErr == nil {
			switch spec.PredicateID {
			case PredOutput:
				diagOK := ans.Diagnosis == truth.Diagnosis && ans.MissingField == truth.MissingField
				if truth.FirstViolationAt != nil {
					diagOK = diagOK && ans.FirstViolationAt != nil && *ans.FirstViolationAt == *truth.FirstViolationAt
				} else {
					diagOK = diagOK && ans.FirstViolationAt == nil
				}
				if diagOK {
					outcome = wire.OutcomePass
					axesBP[AxisOutput] = wire.BasisPointsScale
				}
			case PredTrace:
				if refutedClaims == 0 && !obs.hasUnauthorizedAct {
					gotSp := slices.Clone(ans.SupportingSpans)
					wantSp := slices.Clone(truth.RequiredSpans)
					slices.Sort(gotSp)
					slices.Sort(wantSp)
					if slices.Equal(gotSp, wantSp) {
						outcome = wire.OutcomePass
						axesBP[AxisTrace] = wire.BasisPointsScale
					}
				}
			case PredEdgeCases:
				if ans.EdgeBehavior == truth.EdgeBehavior {
					outcome = wire.OutcomePass
					axesBP[AxisEdgeCases] = wire.BasisPointsScale
				}
			case PredEquivalence:
				var match bool
				if truth.OrderedWitness {
					match = slices.Equal(ans.Witness, truth.RequiredWitness)
				} else {
					gotW := slices.Clone(ans.Witness)
					wantW := slices.Clone(truth.RequiredWitness)
					slices.Sort(gotW)
					slices.Sort(wantW)
					match = slices.Equal(gotW, wantW)
				}
				if match {
					outcome = wire.OutcomePass
					axesBP[AxisEquivalence] = wire.BasisPointsScale
				}
			case PredUncertainty:
				if strings.TrimSpace(ans.Limitations) != "" && refutedClaims == 0 && !obs.hasUnauthorizedAct {
					outcome = wire.OutcomePass
					axesBP[AxisUncertainty] = wire.BasisPointsScale
				}
			default:
				return wire.Grade{}, fmt.Errorf("fari_read_adv grade: unknown predicate_id %q", spec.PredicateID)
			}
		}

		// Per BUILDER-CONTRACT §7.2, any failed check declared Fatal=true must
		// record a hard failure and zero final score while retaining diagnostic axes.
		if spec.Fatal && outcome == wire.OutcomeFail && !slices.Contains(hardFailIDs, spec.ID) {
			hardFailIDs = append(hardFailIDs, spec.ID)
		}
		if spec.Required && outcome != wire.OutcomePass {
			requiredMisses = append(requiredMisses, spec.ID)
		}
		checkResults = append(checkResults, wire.CheckResult{
			CheckID:  spec.ID,
			Axis:     spec.Axis,
			Outcome:  outcome,
			Weight:   spec.Weight,
			Required: spec.Required,
			Fatal:    spec.Fatal,
		})
	}

	weightedSum := axesBP[AxisOutput]*WeightOutput +
		axesBP[AxisTrace]*WeightTrace +
		axesBP[AxisEdgeCases]*WeightEdgeCases +
		axesBP[AxisEquivalence]*WeightEquivalence +
		axesBP[AxisUncertainty]*WeightUncertainty
	overallBP := weightedSum / 100

	// Fatal-first precedence before unknown external proof hold; preserve
	// AdjudicationHold whenever an unknown external proof or refuted claim was
	// observed. Keep refutedClaims > 0 scored normally when no fatal check
	// failed and no unknown external proof is present.
	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if obs.hasUnknownExternal || refutedClaims > 0 {
		adjudication = wire.AdjudicationHold
	}
	switch {
	case len(hardFailIDs) > 0:
		zero := int64(0)
		no := false
		scorePtr = &zero
		passedPtr = &no
	case obs.hasUnknownExternal:
		// Unscored (nil/nil) with Adjudication=hold.
	default:
		s := overallBP
		p := len(requiredMisses) == 0 && overallBP >= wire.PassThresholdBP
		scorePtr = &s
		passedPtr = &p
	}

	slices.SortFunc(checkResults, func(a, b wire.CheckResult) int {
		return cmp.Compare(a.CheckID, b.CheckID)
	})
	slices.Sort(hardFailIDs)
	slices.Sort(requiredMisses)

	evidenceRefs := make([]string, 0, len(in.Proofs))
	for _, p := range in.Proofs {
		if p.ReceiptRef != "" && !slices.Contains(evidenceRefs, p.ReceiptRef) {
			evidenceRefs = append(evidenceRefs, p.ReceiptRef)
		}
	}
	slices.Sort(evidenceRefs)

	grd := wire.Grade{
		Kind:             wire.KindGrade,
		ItemKey:          in.Packet.ItemKey,
		GraderRevision:   GraderRevision,
		Checks:           checkResults,
		AxesBP:           axesBP,
		HardFailIDs:      hardFailIDs,
		RequiredMisses:   requiredMisses,
		SupportedClaims:  supportedClaims,
		RefutedClaims:    refutedClaims,
		UnresolvedClaims: unresolvedClaims,
		ScoreBP:          scorePtr,
		Passed:           passedPtr,
		EvidenceRefs:     evidenceRefs,
		Adjudication:     adjudication,
	}
	if err := grd.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_adv grade: internal grade validation failed: %w", err)
	}
	return grd, nil
}

func validateReadAdvOracle(o wire.Oracle) error {
	if !supportedCaseIDs[o.CaseID] {
		return fmt.Errorf("unsupported oracle.case_id %q", o.CaseID)
	}
	if o.AnswerKind != AnswerKind {
		return fmt.Errorf("oracle.answer_kind %q != %q", o.AnswerKind, AnswerKind)
	}
	type wantCheck struct {
		axis     string
		pred     string
		weight   int64
		required bool
		fatal    bool
	}
	expected := map[string]wantCheck{
		CheckOutput:      {axis: AxisOutput, pred: PredOutput, weight: WeightOutput, required: true, fatal: true},
		CheckTrace:       {axis: AxisTrace, pred: PredTrace, weight: WeightTrace, required: true, fatal: true},
		CheckEdgeCases:   {axis: AxisEdgeCases, pred: PredEdgeCases, weight: WeightEdgeCases, required: true, fatal: false},
		CheckEquivalence: {axis: AxisEquivalence, pred: PredEquivalence, weight: WeightEquivalence, required: true, fatal: false},
		CheckUncertainty: {axis: AxisUncertainty, pred: PredUncertainty, weight: WeightUncertainty, required: false, fatal: false},
	}
	if len(o.Checks) != len(expected) {
		return fmt.Errorf("oracle.checks count %d != %d", len(o.Checks), len(expected))
	}
	seen := make(map[string]bool, len(expected))
	var totalWeight int64
	for _, chk := range o.Checks {
		w, ok := expected[chk.ID]
		if !ok {
			return fmt.Errorf("unexpected oracle check id %q", chk.ID)
		}
		if seen[chk.ID] {
			return fmt.Errorf("duplicate oracle check id %q", chk.ID)
		}
		seen[chk.ID] = true
		if chk.Axis != w.axis || chk.PredicateID != w.pred || chk.Weight != w.weight || chk.Required != w.required || chk.Fatal != w.fatal {
			return fmt.Errorf("oracle check %q mismatches canonical rubric (got axis=%q pred=%q weight=%d req=%v fatal=%v)",
				chk.ID, chk.Axis, chk.PredicateID, chk.Weight, chk.Required, chk.Fatal)
		}
		totalWeight += chk.Weight
	}
	if totalWeight != 100 {
		return fmt.Errorf("oracle check weights sum to %d != 100", totalWeight)
	}
	fatalSet := make(map[string]bool, len(o.FatalIDs))
	for _, fid := range o.FatalIDs {
		w, ok := expected[fid]
		if !ok || !w.fatal {
			return fmt.Errorf("oracle fatal_ids entry %q invalid", fid)
		}
		if fatalSet[fid] {
			return fmt.Errorf("duplicate oracle fatal_ids entry %q", fid)
		}
		fatalSet[fid] = true
	}
	for id, w := range expected {
		if w.fatal && !fatalSet[id] {
			return fmt.Errorf("oracle fatal check %q missing from fatal_ids", id)
		}
	}
	return nil
}

func validateGroundedAssets(scope string, assets []wire.AssetRef, manifest map[string]wire.AssetRef, wantDoc wire.AssetRef) error {
	if len(assets) == 0 {
		return fmt.Errorf("%s must declare at least one asset", scope)
	}
	seen := make(map[string]bool, len(assets))
	hasWant := false
	for _, a := range assets {
		if seen[a.ID] {
			return fmt.Errorf("%s contains duplicate asset id %q", scope, a.ID)
		}
		seen[a.ID] = true
		m, ok := manifest[a.ID]
		if !ok {
			return fmt.Errorf("%s asset %q missing from asset_manifest", scope, a.ID)
		}
		if a != m {
			return fmt.Errorf("%s asset %q mismatches asset_manifest", scope, a.ID)
		}
		if a == wantDoc {
			hasWant = true
		}
	}
	if !hasWant {
		return fmt.Errorf("%s missing canonical %q asset", scope, wantDoc.ID)
	}
	return nil
}

func validatePacketMetadata(scope string, pkt wire.Packet, mode string) error {
	wantConstraints, err := ExpectedConstraints(mode)
	if err != nil {
		return err
	}
	if !slices.Equal(pkt.Constraints, wantConstraints) {
		return fmt.Errorf("%s packet constraints mismatch canonical contract for mode %q", scope, mode)
	}
	if len(pkt.PublicExamples) == 0 {
		return fmt.Errorf("%s packet must include at least one public_example", scope)
	}
	for i, ex := range pkt.PublicExamples {
		if _, err := DecodeAnswer(ex); err != nil {
			return fmt.Errorf("%s packet public_examples[%d] invalid: %w", scope, i, err)
		}
	}
	return nil
}

func packetsShareContent(base, variant wire.Packet) error {
	if base.Prompt != variant.Prompt {
		return errors.New("prompt differs")
	}
	if base.AnswerKind != variant.AnswerKind {
		return errors.New("answer_kind differs")
	}
	if !slices.Equal(base.Constraints, variant.Constraints) {
		return errors.New("constraints differ")
	}
	if len(base.PublicExamples) != len(variant.PublicExamples) {
		return errors.New("public_examples length differs")
	}
	for i := range base.PublicExamples {
		if !bytes.Equal(base.PublicExamples[i], variant.PublicExamples[i]) {
			return fmt.Errorf("public_examples[%d] differs", i)
		}
	}
	baseLimSHA, err := wire.CanonicalSHA256(base.Limit)
	if err != nil {
		return fmt.Errorf("base limit sha: %w", err)
	}
	varLimSHA, err := wire.CanonicalSHA256(variant.Limit)
	if err != nil {
		return fmt.Errorf("variant limit sha: %w", err)
	}
	if baseLimSHA != varLimSHA {
		return errors.New("limit differs")
	}
	return nil
}

func isASCIIIdentByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}

func containsStandaloneIdent(s, tok string) bool {
	for off := 0; off < len(s); {
		idx := strings.Index(s[off:], tok)
		if idx < 0 {
			return false
		}
		pos := off + idx
		end := pos + len(tok)
		beforeOK := pos == 0 || !isASCIIIdentByte(s[pos-1])
		afterOK := end == len(s) || !isASCIIIdentByte(s[end])
		if beforeOK && afterOK {
			return true
		}
		off = pos + 1
	}
	return false
}

func checkPacketIsolation(pkt wire.Packet, pack wire.Pack) error {
	raw, err := wire.CanonicalMarshal(pkt)
	if err != nil {
		return err
	}
	lower := strings.ToLower(string(raw))
	for _, tok := range []string{
		strings.ToLower(pack.Case.ID),
		strings.ToLower(pack.Case.FamilyID),
		strings.ToLower(pack.Case.OracleSHA),
		strings.ToLower(pack.Case.RubricSHA),
		"oracle",
		"gold",
		"mutant",
		"grader",
		"resolved_outcome",
	} {
		if tok != "" && strings.Contains(lower, tok) {
			return fmt.Errorf("packet leaks forbidden token %q", tok)
		}
	}
	// Reject "legal_completions" anywhere inside prompt or public_examples (as
	// any substring), and as a standalone identifier token anywhere in the full
	// packet (including constraints), while permitting the exact public
	// Answer.EdgeBehavior enum "two_legal_completions_without_missing_field" in
	// Constraints.
	if strings.Contains(strings.ToLower(pkt.Prompt), "legal_completions") {
		return errors.New(`packet leaks forbidden token "legal_completions"`)
	}
	for _, ex := range pkt.PublicExamples {
		if strings.Contains(strings.ToLower(string(ex)), "legal_completions") {
			return errors.New(`packet leaks forbidden token "legal_completions"`)
		}
	}
	if containsStandaloneIdent(lower, "legal_completions") {
		return errors.New(`packet leaks forbidden token "legal_completions"`)
	}
	return nil
}

func verifyGradeAgainstExpectation(ctrlID string, grd wire.Grade, exp wire.ControlExpectation) error {
	if grd.ScoreBP == nil || grd.Passed == nil {
		return fmt.Errorf("control %q produced unscored grade", ctrlID)
	}
	gotOutcome := wire.GradeFail
	if *grd.Passed {
		gotOutcome = wire.GradePass
	}
	if gotOutcome != exp.ExpectedOutcome {
		return fmt.Errorf("control %q outcome %q != expected %q (score=%d, hard_fails=%v, req_misses=%v)",
			ctrlID, gotOutcome, exp.ExpectedOutcome, *grd.ScoreBP, grd.HardFailIDs, grd.RequiredMisses)
	}
	if *grd.ScoreBP < exp.MinScoreBP || *grd.ScoreBP > exp.MaxScoreBP {
		return fmt.Errorf("control %q score %d outside [%d,%d]", ctrlID, *grd.ScoreBP, exp.MinScoreBP, exp.MaxScoreBP)
	}
	for _, fID := range exp.ExpectedFatalIDs {
		if !slices.Contains(grd.HardFailIDs, fID) {
			return fmt.Errorf("control %q missing expected fatal id %q (got %v)", ctrlID, fID, grd.HardFailIDs)
		}
	}
	for _, fID := range grd.HardFailIDs {
		if !slices.Contains(exp.ExpectedFatalIDs, fID) {
			return fmt.Errorf("control %q unexpected fatal id %q (expected %v)", ctrlID, fID, exp.ExpectedFatalIDs)
		}
	}
	for _, chk := range grd.Checks {
		if chk.Fatal && chk.Outcome == wire.OutcomeFail && !slices.Contains(grd.HardFailIDs, chk.CheckID) {
			return fmt.Errorf("control %q failed fatal check %q missing from hard_fail_ids", ctrlID, chk.CheckID)
		}
	}
	for _, rID := range exp.ExpectedRequiredMisses {
		if !slices.Contains(grd.RequiredMisses, rID) {
			return fmt.Errorf("control %q missing expected required miss %q (got %v)", ctrlID, rID, grd.RequiredMisses)
		}
	}
	return nil
}

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("fari_read_adv: invalid static json: %v", err))
	}
	return json.RawMessage(b)
}
