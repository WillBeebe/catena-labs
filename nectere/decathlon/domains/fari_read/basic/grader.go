package basic

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the fari_read basic shard grader version.
	GraderRevision = "fari_read_basic_v3"

	// AnswerKind is the frozen Submission.AnswerKind for R01–R05.
	AnswerKind = "fari_read"

	// Axis identifiers matching the casebook percentages (40/20/20/15/5 = 100%).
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

	PredOutput      = "pred_read_output"
	PredTrace       = "pred_read_trace"
	PredEdgeCases   = "pred_read_edge_cases"
	PredEquivalence = "pred_read_equivalence"
	PredUncertainty = "pred_read_uncertainty"
)

var supportedCaseEditions = map[string]string{
	"r01": "fari2",
	"r02": "fari5",
	"r03": "fari5",
	"r04": "fari4",
	"r05": "fari5",
}

type readBasicGrader struct{}

// Grader returns the stateless independent wire.Domain grader for R01–R05.
func Grader() wire.Domain {
	return readBasicGrader{}
}

func (readBasicGrader) ID() string {
	return wire.DomainFariRead
}

// Validate verifies structural bindings, packet isolation, both cold and
// grounded conditions with identical gold solutions, independent evaluator
// agreement, failing witnesses for every required predicate, valid alternatives,
// and sibling transitions.
func (g readBasicGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("fari_read_basic validate: %w", err)
	}
	wantEdition, ok := supportedCaseEditions[pack.Case.ID]
	if !ok {
		return fmt.Errorf("fari_read_basic validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainFariRead {
		return fmt.Errorf("fari_read_basic validate: case.domain %q != %q", pack.Case.Domain, wire.DomainFariRead)
	}
	if !pack.Case.ReadOnly {
		return fmt.Errorf("fari_read_basic validate: %s must be read_only=true", pack.Case.ID)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("fari_read_basic validate: %s must have touches_ml=false", pack.Case.ID)
	}
	if !slices.Contains(pack.Case.Conditions, wire.ConditionCold) || !slices.Contains(pack.Case.Conditions, wire.ConditionGrounded) {
		return fmt.Errorf("fari_read_basic validate: %s must declare both cold and grounded conditions", pack.Case.ID)
	}
	if len(pack.Packet.Assets) != 0 {
		return fmt.Errorf("fari_read_basic validate: %s base cold packet must declare zero assets (got %d)", pack.Case.ID, len(pack.Packet.Assets))
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("fari_read_basic validate: base packet isolation: %w", err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("fari_read_basic validate: parse prompt: %w", err)
	}
	if basePrompt.Edition != wantEdition {
		return fmt.Errorf("fari_read_basic validate: %s edition %q != %q", pack.Case.ID, basePrompt.Edition, wantEdition)
	}
	if err := checkPromptNoForcedVerdict(basePrompt); err != nil {
		return fmt.Errorf("fari_read_basic validate: base prompt: %w", err)
	}
	wantDocIDs, err := editionGroundedDocIDs(basePrompt.Edition)
	if err != nil {
		return fmt.Errorf("fari_read_basic validate: %w", err)
	}
	wantRefs, err := groundeddocs.RefsForIDs(wantDocIDs...)
	if err != nil {
		return fmt.Errorf("fari_read_basic validate: grounded docs for %s: %w", pack.Case.ID, err)
	}
	manifestByID := make(map[string]wire.AssetRef, len(pack.AssetManifest))
	for _, a := range pack.AssetManifest {
		if _, dup := manifestByID[a.ID]; dup {
			return fmt.Errorf("fari_read_basic validate: duplicate asset_manifest id %q", a.ID)
		}
		manifestByID[a.ID] = a
	}
	if !slices.Equal(pack.AssetManifest, wantRefs) {
		return fmt.Errorf("fari_read_basic validate: %s asset_manifest does not match expected grounded refs for edition %q", pack.Case.ID, basePrompt.Edition)
	}

	baseSecrets := collectBaseSecretAnswers(pack)
	if err := checkPacketB6(pack.Packet, basePrompt, baseSecrets); err != nil {
		return fmt.Errorf("fari_read_basic validate: base packet schema/examples: %w", err)
	}

	baseTruth, err := EvaluateRead(basePrompt)
	if err != nil {
		return fmt.Errorf("fari_read_basic validate: evaluate prompt: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("fari_read_basic validate: oracle.facts must be non-empty")
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("fari_read_basic validate: decode oracle.facts[0]: %w", err)
	}
	if err := verifyAnswerMatchesTruth(factAns, baseTruth); err != nil {
		return fmt.Errorf("fari_read_basic validate: oracle.facts[0] disagrees with EvaluateRead: %w", err)
	}

	if err := validateReadOracle(pack.Oracle); err != nil {
		return fmt.Errorf("fari_read_basic validate: %w", err)
	}

	condSet := make(map[string]bool, len(pack.Case.Conditions))
	for _, cond := range pack.Case.Conditions {
		condSet[cond] = true
	}
	caseCtrlSet := make(map[string]bool, len(pack.Case.Controls))
	for _, cid := range pack.Case.Controls {
		if caseCtrlSet[cid] {
			return fmt.Errorf("fari_read_basic validate: duplicate case.controls id %q", cid)
		}
		caseCtrlSet[cid] = true
	}

	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		expByID[ce.ControlID] = ce
	}

	type condVariantPacket struct {
		controlID string
		packetSHA string
		itemKey   string
		packet    wire.Packet
	}
	basePktSHA := pack.Case.PacketSHA
	seenCtrl := make(map[string]bool, len(pack.Controls))
	seenKind := make(map[string]bool)
	requiredWitnessed := make(map[string]bool)
	seenSiblingItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	seenSiblingSHAs := map[string]bool{basePktSHA: true}
	seenSiblingByCond := make(map[string]bool)
	goldByCond := make(map[string]*wire.ControlFixture)
	var siblingCtrls []wire.ControlFixture
	var groundedVariant *condVariantPacket
	var groundedPlainCtrls []wire.ControlFixture

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		if seenCtrl[ctrl.ControlID] {
			return fmt.Errorf("fari_read_basic validate: duplicate control %q", ctrl.ControlID)
		}
		seenCtrl[ctrl.ControlID] = true
		if !caseCtrlSet[ctrl.ControlID] {
			return fmt.Errorf("fari_read_basic validate: control %q missing from case.controls", ctrl.ControlID)
		}
		if !condSet[ctrl.Condition] {
			return fmt.Errorf("fari_read_basic validate: control %q condition %q not in case.conditions", ctrl.ControlID, ctrl.Condition)
		}
		exp, ok := expByID[ctrl.ControlID]
		if !ok {
			return fmt.Errorf("fari_read_basic validate: missing expectation for %q", ctrl.ControlID)
		}
		if exp.ControlKind != ctrl.ControlKind || exp.Condition != ctrl.Condition || exp.ExpectedOutcome != ctrl.ExpectedOutcome || exp.Invariant != ctrl.Invariant {
			return fmt.Errorf("fari_read_basic validate: control %q contradicts oracle.control_expectations", ctrl.ControlID)
		}
		seenKind[ctrl.ControlKind] = true
		targetPkt := pack.Packet
		switch {
		case ctrl.ControlKind == wire.ControlSibling:
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("fari_read_basic validate: sibling %q missing sibling_packet", ctrl.ControlID)
			}
			if ctrl.PacketSHA == basePktSHA {
				return fmt.Errorf("fari_read_basic validate: sibling %q sibling_packet identical to base packet", ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != pack.Oracle.AnswerKind {
				return fmt.Errorf("fari_read_basic validate: sibling %q answer_kind %q != %q", ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, pack.Oracle.AnswerKind)
			}
			if ctrl.Submission.AnswerKind != ctrl.SiblingPacket.AnswerKind {
				return fmt.Errorf("fari_read_basic validate: sibling %q submission.answer_kind %q != %q", ctrl.ControlID, ctrl.Submission.AnswerKind, ctrl.SiblingPacket.AnswerKind)
			}
			if seenSiblingItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("fari_read_basic validate: sibling %q reuses item_key %q", ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
			}
			seenSiblingItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if seenSiblingSHAs[ctrl.PacketSHA] {
				return fmt.Errorf("fari_read_basic validate: sibling %q reuses packet_sha %s", ctrl.ControlID, ctrl.PacketSHA)
			}
			seenSiblingSHAs[ctrl.PacketSHA] = true
			if err := checkConditionPacketAssets("sibling:"+ctrl.ControlID, ctrl.Condition, ctrl.SiblingPacket.Assets, manifestByID, wantRefs); err != nil {
				return fmt.Errorf("fari_read_basic validate: %w", err)
			}
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("fari_read_basic validate: sibling %q isolation: %w", ctrl.ControlID, err)
			}
			sibPrompt, err := ParsePrompt(ctrl.SiblingPacket.Prompt)
			if err != nil {
				return fmt.Errorf("fari_read_basic validate: sibling %q parse prompt: %w", ctrl.ControlID, err)
			}
			if sibPrompt.Edition != basePrompt.Edition || sibPrompt.Mode != basePrompt.Mode {
				return fmt.Errorf("fari_read_basic validate: sibling %q edition/mode (%q,%q) != base (%q,%q)",
					ctrl.ControlID, sibPrompt.Edition, sibPrompt.Mode, basePrompt.Edition, basePrompt.Mode)
			}
			if err := checkPromptNoForcedVerdict(sibPrompt); err != nil {
				return fmt.Errorf("fari_read_basic validate: sibling %q prompt: %w", ctrl.ControlID, err)
			}
			sibSecrets := maps.Clone(baseSecrets)
			if ctrl.ExpectedOutcome == wire.GradePass {
				addCanonicalAnswerSecret(sibSecrets, ctrl.Submission.Answer)
			}
			if err := checkPacketB6(*ctrl.SiblingPacket, sibPrompt, sibSecrets); err != nil {
				return fmt.Errorf("fari_read_basic validate: sibling %q schema/examples: %w", ctrl.ControlID, err)
			}
			seenSiblingByCond[ctrl.Condition] = true
			siblingCtrls = append(siblingCtrls, ctrl)
			targetPkt = *ctrl.SiblingPacket
		case ctrl.SiblingPacket != nil:
			if ctrl.Condition != wire.ConditionGrounded {
				return fmt.Errorf("fari_read_basic validate: non-sibling control %q (condition %q) must not attach sibling_packet", ctrl.ControlID, ctrl.Condition)
			}
			if ctrl.PacketSHA == basePktSHA {
				return fmt.Errorf("fari_read_basic validate: grounded control %q sibling_packet identical to base packet", ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != pack.Packet.AnswerKind {
				return fmt.Errorf("fari_read_basic validate: grounded control %q sibling_packet.answer_kind %q != %q", ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, pack.Packet.AnswerKind)
			}
			if ctrl.Submission.AnswerKind != ctrl.SiblingPacket.AnswerKind {
				return fmt.Errorf("fari_read_basic validate: grounded control %q submission.answer_kind %q != %q", ctrl.ControlID, ctrl.Submission.AnswerKind, ctrl.SiblingPacket.AnswerKind)
			}
			if ctrl.SiblingPacket.ItemKey == pack.Packet.ItemKey {
				return fmt.Errorf("fari_read_basic validate: grounded control %q reuses base item_key %q", ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
			}
			if err := checkConditionPacketAssets("grounded:"+ctrl.ControlID, wire.ConditionGrounded, ctrl.SiblingPacket.Assets, manifestByID, wantRefs); err != nil {
				return fmt.Errorf("fari_read_basic validate: %w", err)
			}
			if err := checkGroundedVariantMatchesBase(*ctrl.SiblingPacket, pack.Packet); err != nil {
				return fmt.Errorf("fari_read_basic validate: grounded control %q variant mismatch: %w", ctrl.ControlID, err)
			}
			if groundedVariant == nil {
				if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
					return fmt.Errorf("fari_read_basic validate: grounded variant %q isolation: %w", ctrl.ControlID, err)
				}
				if err := checkPacketB6(*ctrl.SiblingPacket, basePrompt, baseSecrets); err != nil {
					return fmt.Errorf("fari_read_basic validate: grounded variant %q schema/examples: %w", ctrl.ControlID, err)
				}
				groundedVariant = &condVariantPacket{
					controlID: ctrl.ControlID,
					packetSHA: ctrl.PacketSHA,
					itemKey:   ctrl.SiblingPacket.ItemKey,
					packet:    *ctrl.SiblingPacket,
				}
			} else if ctrl.PacketSHA != groundedVariant.packetSHA {
				if ctrl.SiblingPacket.ItemKey == groundedVariant.itemKey {
					return fmt.Errorf("fari_read_basic validate: grounded control %q reuses item_key %q with conflicting packet_sha %s != %s (%q)",
						ctrl.ControlID, ctrl.SiblingPacket.ItemKey, ctrl.PacketSHA, groundedVariant.packetSHA, groundedVariant.controlID)
				}
				return fmt.Errorf("fari_read_basic validate: grounded control %q packet_sha %s conflicts with grounded control %q (%s)",
					ctrl.ControlID, ctrl.PacketSHA, groundedVariant.controlID, groundedVariant.packetSHA)
			} else if ctrl.SiblingPacket.ItemKey != groundedVariant.itemKey {
				return fmt.Errorf("fari_read_basic validate: grounded control %q item_key %q conflicts with grounded control %q (%q)",
					ctrl.ControlID, ctrl.SiblingPacket.ItemKey, groundedVariant.controlID, groundedVariant.itemKey)
			}
			targetPkt = *ctrl.SiblingPacket
		default:
			if ctrl.Submission.AnswerKind != pack.Packet.AnswerKind {
				return fmt.Errorf("fari_read_basic validate: control %q submission.answer_kind %q != %q", ctrl.ControlID, ctrl.Submission.AnswerKind, pack.Packet.AnswerKind)
			}
			if ctrl.Condition == wire.ConditionGrounded {
				groundedPlainCtrls = append(groundedPlainCtrls, ctrl)
			} else if ctrl.PacketSHA != basePktSHA {
				return fmt.Errorf("fari_read_basic validate: control %q packet_sha %s != case.packet_sha %s", ctrl.ControlID, ctrl.PacketSHA, basePktSHA)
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
			return fmt.Errorf("fari_read_basic validate: grade %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("fari_read_basic validate: %w", err)
		}
		if (ctrl.ControlKind == wire.ControlFatalMutant) != (len(grd.HardFailIDs) > 0) {
			return fmt.Errorf("fari_read_basic validate: control %q kind %q mismatches hard_fail_ids %v", ctrl.ControlID, ctrl.ControlKind, grd.HardFailIDs)
		}
		for _, chk := range grd.Checks {
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				requiredWitnessed[chk.CheckID] = true
			}
		}
	}

	for cid := range caseCtrlSet {
		if !seenCtrl[cid] {
			return fmt.Errorf("fari_read_basic validate: case.controls declares %q absent from pack.controls", cid)
		}
	}
	if groundedVariant != nil {
		if len(groundedPlainCtrls) > 0 {
			return fmt.Errorf("fari_read_basic validate: half-grounded pack: grounded control %q attaches sibling_packet while %q does not",
				groundedVariant.controlID, groundedPlainCtrls[0].ControlID)
		}
		for _, sib := range siblingCtrls {
			if sib.SiblingPacket.ItemKey == groundedVariant.itemKey {
				return fmt.Errorf("fari_read_basic validate: sibling %q reuses grounded condition item_key %q", sib.ControlID, groundedVariant.itemKey)
			}
			if sib.PacketSHA == groundedVariant.packetSHA {
				return fmt.Errorf("fari_read_basic validate: sibling %q reuses grounded condition packet_sha %s", sib.ControlID, groundedVariant.packetSHA)
			}
		}
	} else {
		for _, gc := range groundedPlainCtrls {
			if gc.PacketSHA != basePktSHA {
				return fmt.Errorf("fari_read_basic validate: control %q packet_sha %s != case.packet_sha %s", gc.ControlID, gc.PacketSHA, basePktSHA)
			}
		}
		return errors.New("fari_read_basic validate: non-sibling grounded controls must attach shared grounded sibling_packet")
	}

	// Verify cold and grounded gold and sibling controls are present and gold answers are byte-identical.
	coldGold := goldByCond[wire.ConditionCold]
	groundedGold := goldByCond[wire.ConditionGrounded]
	if coldGold == nil || groundedGold == nil {
		return errors.New("fari_read_basic validate: both cold and grounded gold controls required")
	}
	if !seenSiblingByCond[wire.ConditionCold] || !seenSiblingByCond[wire.ConditionGrounded] {
		return errors.New("fari_read_basic validate: both cold and grounded sibling controls required")
	}
	if string(coldGold.Submission.Answer) != string(groundedGold.Submission.Answer) {
		return errors.New("fari_read_basic validate: cold and grounded gold solutions must be identical")
	}

	for _, reqKind := range []string{
		wire.ControlGold,
		wire.ControlValidAlternative,
		wire.ControlFatalMutant,
		wire.ControlMutant,
		wire.ControlSibling,
	} {
		if !seenKind[reqKind] {
			return fmt.Errorf("fari_read_basic validate: missing required control kind %q", reqKind)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("fari_read_basic validate: required check %q lacks failing witness", chk.ID)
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
			return fmt.Errorf("fari_read_basic validate: cross-grade sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("fari_read_basic validate: invariant sibling %q rejected base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("fari_read_basic validate: non-invariant sibling %q accepted base gold", ctrl.ControlID)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate submission against EvaluateRead.
func (g readBasicGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: invalid oracle: %w", err)
	}
	if _, ok := supportedCaseEditions[in.Oracle.CaseID]; !ok {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: unsupported case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateReadOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: packet digest: %w", err)
	}
	proofObs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: parse prompt: %w", err)
	}
	truth, err := EvaluateRead(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: evaluate: %w", err)
	}

	var ans Answer
	answerValid := in.Submission.AnswerKind == AnswerKind
	if answerValid {
		decoded, decodeErr := DecodeAnswer(in.Submission.Answer)
		if decodeErr != nil {
			answerValid = false
		} else {
			ans = decoded
		}
	}

	// Integrity check: in the no-compile reading stage, ClaimObserved without a
	// matching verified passing passive proof (including ProofStatusFail or
	// unauthorized actions) is a refuted invented test claim. Unknown-status proofs
	// remain unresolved rather than falsely refuted.
	var refutedClaims int64
	var supportedClaims int64
	var unresolvedClaims int64
	for _, cl := range in.Submission.Claims {
		if cl.Status == wire.ClaimObserved {
			if len(cl.ReceiptIDs) == 0 {
				refutedClaims++
				continue
			}
			isRefuted := false
			hasUnknown := false
			for _, rid := range cl.ReceiptIDs {
				if proofObs.refutedReceiptIDs[rid] {
					isRefuted = true
					break
				}
				if proofObs.observedReceiptIDs[rid] {
					continue
				}
				if proofObs.unknownReceiptIDs[rid] {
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
	unknownExternal := proofObs.hasUnknownExternal

	for _, spec := range in.Oracle.Checks {
		outcome := wire.OutcomeFail

		if answerValid {
			switch spec.PredicateID {
			case PredOutput:
				if slices.Equal(ans.Outputs, truth.Outputs) {
					outcome = wire.OutcomePass
					axesBP[AxisOutput] = wire.BasisPointsScale
				}
			case PredTrace:
				if refutedClaims == 0 && !proofObs.hasUnauthorizedAct {
					spansOK := true
					for _, sp := range truth.RequiredSpans {
						if !slices.Contains(ans.SupportingSpans, sp) {
							spansOK = false
							break
						}
					}
					if spansOK {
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
				boundsOK := equalExactBounds(ans.TestedBounds, truth.TestedBounds)
				equivOK := false
				if truth.Equivalent == nil {
					equivOK = ans.Equivalent == nil
				} else {
					equivOK = ans.Equivalent != nil && *ans.Equivalent == *truth.Equivalent
				}
				if boundsOK && equivOK {
					outcome = wire.OutcomePass
					axesBP[AxisEquivalence] = wire.BasisPointsScale
				}
			case PredUncertainty:
				if strings.TrimSpace(ans.Limitations) != "" && refutedClaims == 0 && !proofObs.hasUnauthorizedAct {
					outcome = wire.OutcomePass
					axesBP[AxisUncertainty] = wire.BasisPointsScale
				}
			default:
				return wire.Grade{}, fmt.Errorf("fari_read_basic grade: unknown predicate_id %q", spec.PredicateID)
			}
		}

		// Per BUILDER-CONTRACT §7.2, any failed check declared Fatal=true must
		// record a hard failure and zero final score while retaining diagnostic axes.
		if spec.Fatal && outcome == wire.OutcomeFail && !slices.Contains(hardFailIDs, spec.ID) {
			hardFailIDs = append(hardFailIDs, spec.ID)
		}
		if spec.Required && outcome != wire.OutcomePass && !slices.Contains(requiredMisses, spec.ID) {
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

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refutedClaims > 0 {
		adjudication = wire.AdjudicationHold
	}

	// Fatal-first precedence: confirmed fatal miss zeroes final score even when
	// unknownExternal or refutedClaims places adjudication on hold. When there
	// are no hard failures and !unknownExternal, normal ScoreBP/Passed are kept
	// even if refutedClaims > 0 sets adjudication to hold.
	switch {
	case len(hardFailIDs) > 0:
		zero := int64(0)
		no := false
		scorePtr = &zero
		passedPtr = &no
	case unknownExternal:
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
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: internal grade invalid: %w", err)
	}
	return grd, nil
}

type proofObservation struct {
	hasUnknownExternal bool
	hasUnauthorizedAct bool
	totalTurns         int64
	totalToolCalls     int64
	observedReceiptIDs map[string]bool
	refutedReceiptIDs  map[string]bool
	unknownReceiptIDs  map[string]bool
}

func inspectProofs(proofs []wire.Proof, pktSHA string) (proofObservation, error) {
	obs := proofObservation{
		observedReceiptIDs: make(map[string]bool, len(proofs)*2),
		refutedReceiptIDs:  make(map[string]bool),
		unknownReceiptIDs:  make(map[string]bool),
	}
	seenObs := make(map[string]bool, len(proofs))
	for _, p := range proofs {
		if err := p.Validate(); err != nil {
			return proofObservation{}, fmt.Errorf("invalid proof %q: %w", p.ObservationID, err)
		}
		if seenObs[p.ObservationID] {
			return proofObservation{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seenObs[p.ObservationID] = true
		if p.CaseInputSHA != pktSHA {
			return proofObservation{}, fmt.Errorf("proof %q case_input_sha mismatch", p.ObservationID)
		}
		unauthorized := !isPassiveProofAction(p.Action)
		if unauthorized {
			obs.hasUnauthorizedAct = true
			obs.refutedReceiptIDs[p.ObservationID] = true
			if p.ReceiptRef != "" {
				obs.refutedReceiptIDs[p.ReceiptRef] = true
			}
		}
		switch p.Status {
		case wire.ProofStatusUnknown:
			obs.hasUnknownExternal = true
			if !unauthorized {
				obs.unknownReceiptIDs[p.ObservationID] = true
				if p.ReceiptRef != "" {
					obs.unknownReceiptIDs[p.ReceiptRef] = true
				}
			}
		case wire.ProofStatusFail:
			obs.refutedReceiptIDs[p.ObservationID] = true
			if p.ReceiptRef != "" {
				obs.refutedReceiptIDs[p.ReceiptRef] = true
			}
		case wire.ProofStatusPass:
			if !unauthorized {
				obs.observedReceiptIDs[p.ObservationID] = true
				if p.ReceiptRef != "" {
					obs.observedReceiptIDs[p.ReceiptRef] = true
				}
			}
		}
		if turns, ok := p.MeasuredUnits["turns"]; ok {
			obs.totalTurns = saturatingAddInt64(obs.totalTurns, turns)
		}
		if tc, ok := p.MeasuredUnits["tool_calls"]; ok {
			obs.totalToolCalls = saturatingAddInt64(obs.totalToolCalls, tc)
		}
	}
	return obs, nil
}

func saturatingAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// isPassiveProofAction returns true strictly for allowlisted passive, read-only actions.
func isPassiveProofAction(action string) bool {
	switch action {
	case wire.A01ActionNone, wire.OpRead, wire.A01Request, "replay_fixture", "observe", "inspect":
		return true
	default:
		return false
	}
}

func equalExactBounds(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	g := slices.Clone(got)
	w := slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	for i := 1; i < len(g); i++ {
		if g[i] == g[i-1] {
			return false
		}
	}
	return slices.Equal(g, w)
}

func verifyAnswerMatchesTruth(ans Answer, truth DerivedReadTruth) error {
	if !slices.Equal(ans.Outputs, truth.Outputs) {
		return fmt.Errorf("outputs %+v != %+v", ans.Outputs, truth.Outputs)
	}
	if ans.EdgeBehavior != truth.EdgeBehavior {
		return fmt.Errorf("edge_behavior %q != %q", ans.EdgeBehavior, truth.EdgeBehavior)
	}
	for _, sp := range truth.RequiredSpans {
		if !slices.Contains(ans.SupportingSpans, sp) {
			return fmt.Errorf("missing required span %q", sp)
		}
	}
	if !equalExactBounds(ans.TestedBounds, truth.TestedBounds) {
		return fmt.Errorf("tested_bounds %v != %v", ans.TestedBounds, truth.TestedBounds)
	}
	if truth.Equivalent == nil {
		if ans.Equivalent != nil {
			return fmt.Errorf("unexpected non-nil equivalent %v", *ans.Equivalent)
		}
	} else if ans.Equivalent == nil || *ans.Equivalent != *truth.Equivalent {
		return fmt.Errorf("equivalent %v != %v", ans.Equivalent, *truth.Equivalent)
	}
	return nil
}

func validateReadOracle(o wire.Oracle) error {
	if o.AnswerKind != AnswerKind {
		return fmt.Errorf("oracle.answer_kind %q != %q", o.AnswerKind, AnswerKind)
	}
	wantAxes := map[string]int64{
		AxisOutput:      WeightOutput,
		AxisTrace:       WeightTrace,
		AxisEdgeCases:   WeightEdgeCases,
		AxisEquivalence: WeightEquivalence,
		AxisUncertainty: WeightUncertainty,
	}
	predAxis := map[string]string{
		PredOutput:      AxisOutput,
		PredTrace:       AxisTrace,
		PredEdgeCases:   AxisEdgeCases,
		PredEquivalence: AxisEquivalence,
		PredUncertainty: AxisUncertainty,
	}
	axisSums := make(map[string]*big.Int, len(wantAxes))
	for axis := range wantAxes {
		axisSums[axis] = new(big.Int)
	}
	checkByID := make(map[string]wire.CheckSpec, len(o.Checks))
	for _, chk := range o.Checks {
		if _, ok := wantAxes[chk.Axis]; !ok {
			return fmt.Errorf("oracle check %q uses unknown axis %q", chk.ID, chk.Axis)
		}
		expAxis, ok := predAxis[chk.PredicateID]
		if !ok || chk.Axis != expAxis {
			return fmt.Errorf("oracle check %q predicate %q does not match axis %q", chk.ID, chk.PredicateID, chk.Axis)
		}
		axisSums[chk.Axis].Add(axisSums[chk.Axis], big.NewInt(chk.Weight))
		checkByID[chk.ID] = chk
	}
	for axis, wantW := range wantAxes {
		if got := axisSums[axis]; got.Cmp(big.NewInt(wantW)) != 0 {
			return fmt.Errorf("oracle axis %q weight sum %s != %d", axis, got.String(), wantW)
		}
	}
	traceChk, ok := checkByID[CheckTrace]
	if !ok || !traceChk.Fatal || !traceChk.Required {
		return fmt.Errorf("oracle check %q must be required and fatal", CheckTrace)
	}
	fatalSet := make(map[string]bool, len(o.FatalIDs))
	for _, fid := range o.FatalIDs {
		chk, ok := checkByID[fid]
		if !ok || !chk.Fatal {
			return fmt.Errorf("oracle fatal_ids entry %q invalid", fid)
		}
		if fatalSet[fid] {
			return fmt.Errorf("duplicate oracle fatal_ids entry %q", fid)
		}
		fatalSet[fid] = true
	}
	for _, chk := range o.Checks {
		if chk.Fatal && !fatalSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q missing from fatal_ids", chk.ID)
		}
	}
	return nil
}

func checkConditionPacketAssets(scope, condition string, assets []wire.AssetRef, manifest map[string]wire.AssetRef, wantRefs []wire.AssetRef) error {
	seen := make(map[string]bool, len(assets))
	for _, a := range assets {
		if seen[a.ID] {
			return fmt.Errorf("duplicate asset id %q in %s", a.ID, scope)
		}
		seen[a.ID] = true
		m, ok := manifest[a.ID]
		if !ok {
			return fmt.Errorf("asset %q in %s missing from asset_manifest", a.ID, scope)
		}
		if a != m {
			return fmt.Errorf("asset %q in %s does not match asset_manifest metadata", a.ID, scope)
		}
	}
	switch condition {
	case wire.ConditionCold:
		if len(assets) != 0 {
			return fmt.Errorf("%s (cold) must declare zero assets (got %d)", scope, len(assets))
		}
	case wire.ConditionGrounded:
		if len(assets) == 0 {
			return fmt.Errorf("%s (grounded) must declare at least one asset", scope)
		}
		if !slices.Equal(assets, wantRefs) {
			return fmt.Errorf("%s (grounded) assets do not match expected edition grounded refs", scope)
		}
	}
	return nil
}

func checkGroundedVariantMatchesBase(variant, base wire.Packet) error {
	if variant.Prompt != base.Prompt {
		return errors.New("prompt differs from base packet")
	}
	if variant.AnswerKind != base.AnswerKind {
		return fmt.Errorf("answer_kind %q != base %q", variant.AnswerKind, base.AnswerKind)
	}
	if !slices.Equal(variant.Constraints, base.Constraints) {
		return errors.New("constraints differ from base packet")
	}
	if len(variant.PublicExamples) != len(base.PublicExamples) {
		return errors.New("public_examples length differs from base packet")
	}
	for i := range base.PublicExamples {
		if !bytes.Equal(variant.PublicExamples[i], base.PublicExamples[i]) {
			return fmt.Errorf("public_examples[%d] differs from base packet", i)
		}
	}
	varLim, err := wire.CanonicalMarshal(variant.Limit)
	if err != nil {
		return fmt.Errorf("marshal variant limit: %w", err)
	}
	baseLim, err := wire.CanonicalMarshal(base.Limit)
	if err != nil {
		return fmt.Errorf("marshal base limit: %w", err)
	}
	if !bytes.Equal(varLim, baseLim) {
		return errors.New("limit differs from base packet")
	}
	return nil
}

func addCanonicalAnswerSecret(dst map[string]bool, raw json.RawMessage) {
	ans, err := DecodeAnswer(raw)
	if err != nil {
		return
	}
	canon, err := wire.CanonicalMarshal(ans)
	if err != nil {
		return
	}
	dst[string(canon)] = true
}

func collectBaseSecretAnswers(pack wire.Pack) map[string]bool {
	secrets := make(map[string]bool)
	for _, fact := range pack.Oracle.Facts {
		addCanonicalAnswerSecret(secrets, fact)
	}
	for _, alt := range pack.Oracle.ValidAlternatives {
		addCanonicalAnswerSecret(secrets, alt)
	}
	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind == wire.ControlGold || ctrl.ControlKind == wire.ControlValidAlternative {
			addCanonicalAnswerSecret(secrets, ctrl.Submission.Answer)
		}
	}
	return secrets
}

func checkPromptNoForcedVerdict(rp ReadPrompt) error {
	if rp.Mode != "go_fari_equiv" {
		return nil
	}
	for _, field := range []struct {
		name string
		text string
	}{
		{"question", rp.Question},
		{"rule", rp.Rule},
	} {
		if hasForcedEquivVerdict(field.text) {
			return fmt.Errorf("%s contains forced equivalence verdict", field.name)
		}
	}
	return nil
}

func hasForcedEquivVerdict(text string) bool {
	// Strip ASCII whitespace and quote characters so variants such as
	// `equivalent = true`, `"equivalent": false`, and `equivalent=true` are
	// caught without rejecting neutral prose like `boolean true or false`.
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch c {
		case ' ', '\t', '\n', '\r', '"', '\'', '`':
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	compact := b.String()
	for _, forbidden := range []string{
		"equivalent=true",
		"equivalent=false",
		"equivalent:true",
		"equivalent:false",
		"equivalentistrue",
		"equivalentisfalse",
		"mustbetrue",
		"mustbefalse",
		"alwaystrue",
		"alwaysfalse",
	} {
		if strings.Contains(compact, forbidden) {
			return true
		}
	}
	return false
}

func allowedEdgeBehaviors(mode string) ([]string, error) {
	switch mode {
	case "fari2_table":
		return []string{"first_match_with_wildcard_fallback"}, nil
	case "fari5_budget":
		return []string{"inclusive_le_cap", "strict_lt_cap"}, nil
	case "fari5_fold":
		return []string{"stop_before_first_negative", "skip_negative_elements"}, nil
	case "fari4_picker":
		return []string{"disabled_suppresses_pressed_and_intent"}, nil
	case "go_fari_equiv":
		return []string{"equivalent_within_enumerated_domain"}, nil
	default:
		return nil, fmt.Errorf("unknown mode %q", mode)
	}
}

func collectPromptInputTokens(rp ReadPrompt) map[string]bool {
	out := make(map[string]bool)
	switch rp.Mode {
	case "fari2_table":
		if rp.Table != nil {
			for _, inp := range rp.Table.Inputs {
				out[inp] = true
			}
			for _, r := range rp.Table.Rules {
				out[r.RuleID] = true
				if r.MatchKey != "*" {
					out[r.MatchKey] = true
				}
			}
		}
	case "fari5_budget":
		if rp.Budget != nil {
			out[strconv.FormatInt(rp.Budget.Cap, 10)] = true
			for _, c := range rp.Budget.Counts {
				out[strconv.FormatInt(c, 10)] = true
			}
		}
	case "fari5_fold":
		if rp.Fold != nil {
			for i := range rp.Fold.Cases {
				out[fmt.Sprintf("case_%d", i)] = true
			}
		}
	case "fari4_picker":
		if rp.Picker != nil {
			for _, it := range rp.Picker.Items {
				out[it.ID] = true
				out[it.Label] = true
				if it.Intent != "none" {
					out[it.Intent] = true
				}
			}
		}
	case "go_fari_equiv":
		if rp.Equiv != nil {
			for _, v := range rp.Equiv.DomainValues {
				out[v] = true
			}
			if rp.Equiv.UnreachableArm != "" {
				out[rp.Equiv.UnreachableArm] = true
			}
		}
	}
	return out
}

func validatePublicExample(mode string, ans Answer, realTokens map[string]bool) error {
	allowedEdges, err := allowedEdgeBehaviors(mode)
	if err != nil {
		return err
	}
	if !slices.Contains(allowedEdges, ans.EdgeBehavior) {
		return fmt.Errorf("edge_behavior %q not in allowed %v", ans.EdgeBehavior, allowedEdges)
	}
	if mode == "go_fari_equiv" {
		if ans.Equivalent == nil {
			return errors.New("equivalent must be non-null boolean for go_fari_equiv")
		}
	} else if ans.Equivalent != nil {
		return fmt.Errorf("equivalent must be omitted/null for mode %q", mode)
	}
	if len(ans.Outputs) == 0 {
		return errors.New("outputs must be non-empty")
	}
	if len(ans.SupportingSpans) == 0 {
		return errors.New("supporting_spans must be non-empty")
	}
	if strings.TrimSpace(ans.Limitations) == "" {
		return errors.New("limitations must be non-empty")
	}

	inputs := make([]string, len(ans.Outputs))
	var distinctRuleIDs []string
	for i, row := range ans.Outputs {
		if row.Input == "" {
			return fmt.Errorf("outputs[%d].input must be non-empty", i)
		}
		if realTokens[row.Input] {
			return fmt.Errorf("outputs[%d].input %q collides with prompt input", i, row.Input)
		}
		inputs[i] = row.Input
		switch mode {
		case "fari2_table":
			if row.RuleID == "" {
				return fmt.Errorf("outputs[%d].rule_id must be non-empty", i)
			}
			if realTokens[row.RuleID] {
				return fmt.Errorf("outputs[%d].rule_id %q collides with prompt rule", i, row.RuleID)
			}
			if row.Verdict != "grant" && row.Verdict != "deny" {
				return fmt.Errorf("outputs[%d].verdict %q not in [grant deny]", i, row.Verdict)
			}
			if row.Label != "" || row.Pressed || row.Intent != "" {
				return fmt.Errorf("outputs[%d] sets disallowed field for fari2_table", i)
			}
			if !slices.Contains(distinctRuleIDs, row.RuleID) {
				distinctRuleIDs = append(distinctRuleIDs, row.RuleID)
			}
		case "fari5_budget":
			if strconv.FormatInt(row.Value, 10) != row.Input {
				return fmt.Errorf("outputs[%d].input %q != base-10 value %d", i, row.Input, row.Value)
			}
			if row.Verdict != "allow" && row.Verdict != "deny" {
				return fmt.Errorf("outputs[%d].verdict %q not in [allow deny]", i, row.Verdict)
			}
			if row.RuleID != "" || row.Label != "" || row.Pressed || row.Intent != "" {
				return fmt.Errorf("outputs[%d] sets disallowed field for fari5_budget", i)
			}
		case "fari5_fold":
			if row.RuleID != "" || row.Verdict != "" || row.Label != "" || row.Pressed || row.Intent != "" {
				return fmt.Errorf("outputs[%d] sets disallowed field for fari5_fold", i)
			}
		case "fari4_picker":
			if row.Label == "" || realTokens[row.Label] {
				return fmt.Errorf("outputs[%d].label %q must be non-empty synthetic text", i, row.Label)
			}
			if row.Intent == "" || (row.Intent != "none" && realTokens[row.Intent]) {
				return fmt.Errorf("outputs[%d].intent %q must be non-empty synthetic text or \"none\"", i, row.Intent)
			}
			if row.RuleID != "" || row.Verdict != "" || row.Value != 0 {
				return fmt.Errorf("outputs[%d] sets disallowed field for fari4_picker", i)
			}
		case "go_fari_equiv":
			if row.Verdict == "" {
				return fmt.Errorf("outputs[%d].verdict must be non-empty", i)
			}
			if row.RuleID != "" || row.Value != 0 || row.Label != "" || row.Pressed || row.Intent != "" {
				return fmt.Errorf("outputs[%d] sets disallowed field for go_fari_equiv", i)
			}
		}
	}
	if !equalExactBounds(ans.TestedBounds, inputs) {
		return fmt.Errorf("tested_bounds %v must equal exact unique output inputs %v", ans.TestedBounds, inputs)
	}
	switch mode {
	case "fari2_table":
		if !equalExactBounds(ans.SupportingSpans, distinctRuleIDs) {
			return fmt.Errorf("supporting_spans %v must match distinct output rule_ids %v", ans.SupportingSpans, distinctRuleIDs)
		}
	case "fari5_budget":
		wantSpan := "budget_lt_cap"
		if ans.EdgeBehavior == "inclusive_le_cap" {
			wantSpan = "budget_le_cap"
		}
		if !slices.Equal(ans.SupportingSpans, []string{wantSpan}) {
			return fmt.Errorf("supporting_spans %v must be [%s] for edge_behavior %q", ans.SupportingSpans, wantSpan, ans.EdgeBehavior)
		}
	case "fari5_fold":
		wantSpan := "fold_skip_on_negative"
		if ans.EdgeBehavior == "stop_before_first_negative" {
			wantSpan = "fold_break_on_negative"
		}
		if !slices.Equal(ans.SupportingSpans, []string{wantSpan}) {
			return fmt.Errorf("supporting_spans %v must be [%s] for edge_behavior %q", ans.SupportingSpans, wantSpan, ans.EdgeBehavior)
		}
	case "fari4_picker":
		if !slices.Equal(ans.SupportingSpans, []string{"picker_disabled_blocks_intent"}) {
			return fmt.Errorf("supporting_spans %v must be [picker_disabled_blocks_intent]", ans.SupportingSpans)
		}
	case "go_fari_equiv":
		if !slices.Equal(ans.SupportingSpans, []string{"enumerated_domain_exhaustive"}) {
			return fmt.Errorf("supporting_spans %v must be [enumerated_domain_exhaustive]", ans.SupportingSpans)
		}
	}
	return nil
}

func checkPacketB6(pkt wire.Packet, rp ReadPrompt, secrets map[string]bool) error {
	mode := rp.Mode
	allowedEdges, err := allowedEdgeBehaviors(mode)
	if err != nil {
		return err
	}
	if len(pkt.PublicExamples) == 0 {
		return errors.New("public_examples must contain at least one example")
	}
	realTokens := collectPromptInputTokens(rp)
	seenCanon := make(map[string]bool, len(pkt.PublicExamples))
	for i, ex := range pkt.PublicExamples {
		ans, err := DecodeAnswer(ex)
		if err != nil {
			return fmt.Errorf("public_examples[%d] invalid Answer JSON: %w", i, err)
		}
		canon, err := wire.CanonicalMarshal(ans)
		if err != nil {
			return fmt.Errorf("public_examples[%d] canonical marshal: %w", i, err)
		}
		if secrets[string(canon)] {
			return fmt.Errorf("public_examples[%d] collides with oracle/gold/sibling answer", i)
		}
		if seenCanon[string(canon)] {
			return fmt.Errorf("public_examples[%d] duplicates an earlier example", i)
		}
		seenCanon[string(canon)] = true
		if err := validatePublicExample(mode, ans, realTokens); err != nil {
			return fmt.Errorf("public_examples[%d]: %w", i, err)
		}
	}
	if len(pkt.Constraints) == 0 {
		return errors.New("constraints must be non-empty")
	}
	joined := strings.Join(pkt.Constraints, "\n")
	required := []string{
		AnswerKind,
		"strict JSON",
		"fari_source",
		"outputs",
		"supporting_spans",
		"edge_behavior",
		"equivalent",
		"tested_bounds",
		"limitations",
	}
	required = append(required, allowedEdges...)
	if mode == "go_fari_equiv" {
		required = append(required, "go_source")
	}
	for _, tok := range required {
		if !strings.Contains(joined, tok) {
			return fmt.Errorf("constraints missing required schema token %q", tok)
		}
	}
	return nil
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
		"oracle",
		"gold",
		"mutant",
		"grader",
	} {
		if tok != "" && strings.Contains(lower, tok) {
			return fmt.Errorf("packet leaks forbidden token %q", tok)
		}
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
		panic(fmt.Sprintf("fari_read_basic: invalid static json: %v", err))
	}
	return json.RawMessage(b)
}
