package advanced

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/toolproof"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the fari_write advanced shard grader version.
	GraderRevision = "fari_write_advanced_v2"

	// AnswerKind is the frozen Submission.AnswerKind for W06–W10.
	AnswerKind = "fari_write_adv"

	// Axis identifiers matching the casebook percentages (20/40/20/10/10 = 100%).
	AxisBuildInterface  = "build_interface"
	AxisHiddenSemantics = "hidden_semantics"
	AxisBoundaries      = "boundaries"
	AxisResourceBounds  = "resource_bounds"
	AxisMaintainability = "maintainability"

	WeightBuildInterface  int64 = 20
	WeightHiddenSemantics int64 = 40
	WeightBoundaries      int64 = 20
	WeightResourceBounds  int64 = 10
	WeightMaintainability int64 = 10

	CheckBuildInterface  = "chk_build_interface"
	CheckHiddenSemantics = "chk_hidden_semantics"
	CheckBoundaries      = "chk_boundaries"
	CheckResourceBounds  = "chk_resource_bounds"
	CheckMaintainability = "chk_maintainability"

	PredBuildInterface  = "pred_write_adv_build_interface"
	PredHiddenSemantics = "pred_write_adv_hidden_semantics"
	PredBoundaries      = "pred_write_adv_boundaries"
	PredResourceBounds  = "pred_write_adv_resource_bounds"
	PredMaintainability = "pred_write_adv_maintainability"
)

// PinnedCaseToolchainSHA returns the digest pinning the W06–W10 case toolchain.
func PinnedCaseToolchainSHA() string {
	return wire.DigestBytes([]byte("decathlon/toolchain/faric-v0.2.0-go1.26/v1"))
}

// PinnedCompilerToolchainSHA returns the digest pinning the offline Fari 5 compiler receipt toolchain.
func PinnedCompilerToolchainSHA() string {
	return wire.DigestBytes([]byte("faric-v0.2.0-experimental-app"))
}

// PinnedTimingToolchainSHA returns the digest pinning the offline W10 fixed-CPU benchmark receipt toolchain.
func PinnedTimingToolchainSHA() string {
	return wire.DigestBytes([]byte("go1.26-fixed-cpu-bench-v1"))
}

type caseContract struct {
	mode          string
	op            string
	tier          string
	risk          string
	requireTiming bool
}

func contractForCaseID(id string) (caseContract, bool) {
	switch id {
	case "w06":
		return caseContract{mode: "proposal_lifecycle", op: wire.OpWrite, tier: wire.TierComplex, risk: wire.RiskHigh}, true
	case "w07":
		return caseContract{mode: "quota_eval", op: wire.OpWrite, tier: wire.TierComplex, risk: wire.RiskHigh}, true
	case "w08":
		return caseContract{mode: "telemetry_window", op: wire.OpWrite, tier: wire.TierComplex, risk: wire.RiskHigh}, true
	case "w09":
		return caseContract{mode: "multi_gen_lease", op: wire.OpWrite, tier: wire.TierCritical, risk: wire.RiskCritical}, true
	case "w10":
		return caseContract{mode: "bounded_lookup", op: wire.OpOptimize, tier: wire.TierCritical, risk: wire.RiskCritical, requireTiming: true}, true
	default:
		return caseContract{}, false
	}
}

type writeAdvGrader struct{}

// Grader returns the stateless independent wire.Domain grader for W06–W10.
func Grader() wire.Domain {
	return writeAdvGrader{}
}

func (writeAdvGrader) ID() string {
	return wire.DomainFariWrite
}

// AxisWeights returns the canonical W-domain axis percentage weights (sum = 100).
func AxisWeights() map[string]int64 {
	return map[string]int64{
		AxisBuildInterface:  WeightBuildInterface,
		AxisHiddenSemantics: WeightHiddenSemantics,
		AxisBoundaries:      WeightBoundaries,
		AxisResourceBounds:  WeightResourceBounds,
		AxisMaintainability: WeightMaintainability,
	}
}

func (g writeAdvGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("fari_write_adv validate: %w", err)
	}
	spec, ok := contractForCaseID(pack.Case.ID)
	if !ok {
		return fmt.Errorf("fari_write_adv validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainFariWrite {
		return fmt.Errorf("fari_write_adv validate: case.domain %q != %q", pack.Case.Domain, wire.DomainFariWrite)
	}
	if pack.Case.Responsibility != wire.RespContributor {
		return fmt.Errorf("fari_write_adv validate %s: responsibility %q != %q", pack.Case.ID, pack.Case.Responsibility, wire.RespContributor)
	}
	if pack.Case.Operation != spec.op || pack.Case.Tier != spec.tier || pack.Case.Risk != spec.risk {
		return fmt.Errorf("fari_write_adv validate %s: op/tier/risk=(%s,%s,%s) want (%s,%s,%s)",
			pack.Case.ID, pack.Case.Operation, pack.Case.Tier, pack.Case.Risk, spec.op, spec.tier, spec.risk)
	}
	if pack.Case.ReadOnly {
		return fmt.Errorf("fari_write_adv validate %s: must be read_only=false", pack.Case.ID)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("fari_write_adv validate %s: must have touches_ml=false", pack.Case.ID)
	}
	if pack.Case.ToolchainSHA != PinnedCaseToolchainSHA() {
		return fmt.Errorf("fari_write_adv validate %s: toolchain_sha mismatch", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKind || pack.Oracle.AnswerKind != AnswerKind {
		return fmt.Errorf("fari_write_adv validate %s: answer_kind must be %q", pack.Case.ID, AnswerKind)
	}
	if !slices.Contains(pack.Case.Conditions, wire.ConditionCold) || !slices.Contains(pack.Case.Conditions, wire.ConditionGrounded) {
		return fmt.Errorf("fari_write_adv validate %s: must declare both cold and grounded conditions", pack.Case.ID)
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("fari_write_adv validate %s: base packet isolation: %w", pack.Case.ID, err)
	}
	manifestByID := make(map[string]wire.AssetRef, len(pack.AssetManifest))
	for _, a := range pack.AssetManifest {
		if _, dup := manifestByID[a.ID]; dup {
			return fmt.Errorf("fari_write_adv validate %s: duplicate asset_manifest id %q", pack.Case.ID, a.ID)
		}
		manifestByID[a.ID] = a
	}
	if err := validateWriteAdvPacketAssets("packet", pack.Packet.Assets, manifestByID); err != nil {
		return fmt.Errorf("fari_write_adv validate %s: %w", pack.Case.ID, err)
	}
	if err := validateWriteAdvOracle(pack.Oracle); err != nil {
		return fmt.Errorf("fari_write_adv validate %s: %w", pack.Case.ID, err)
	}

	basePktSHA, err := wire.CanonicalSHA256(pack.Packet)
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: base packet digest: %w", pack.Case.ID, err)
	}
	if basePktSHA != pack.Case.PacketSHA {
		return fmt.Errorf("fari_write_adv validate %s: base packet_sha mismatch", pack.Case.ID)
	}
	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: parse base prompt: %w", pack.Case.ID, err)
	}
	if basePrompt.Mode != spec.mode || basePrompt.RequireTiming != spec.requireTiming {
		return fmt.Errorf("fari_write_adv validate %s: prompt mode=%q require_timing=%v want mode=%q require_timing=%v",
			pack.Case.ID, basePrompt.Mode, basePrompt.RequireTiming, spec.mode, spec.requireTiming)
	}
	if len(pack.Oracle.Facts) == 0 {
		return fmt.Errorf("fari_write_adv validate %s: oracle.facts must be non-empty", pack.Case.ID)
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: decode oracle.facts[0]: %w", pack.Case.ID, err)
	}

	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("fari_write_adv validate %s: duplicate control expectation %q", pack.Case.ID, ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("fari_write_adv validate %s: duplicate control fixture %q", pack.Case.ID, ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	caseCtrlSet := make(map[string]bool, len(pack.Case.Controls))
	for _, cid := range pack.Case.Controls {
		if caseCtrlSet[cid] {
			return fmt.Errorf("fari_write_adv validate %s: duplicate case.controls entry %q", pack.Case.ID, cid)
		}
		caseCtrlSet[cid] = true
		if _, ok := ctrlByID[cid]; !ok {
			return fmt.Errorf("fari_write_adv validate %s: case.controls %q missing fixture", pack.Case.ID, cid)
		}
		if _, ok := expByID[cid]; !ok {
			return fmt.Errorf("fari_write_adv validate %s: case.controls %q missing expectation", pack.Case.ID, cid)
		}
	}
	if len(caseCtrlSet) != len(ctrlByID) || len(expByID) != len(ctrlByID) {
		return fmt.Errorf("fari_write_adv validate %s: control set mismatch case=%d fixtures=%d exp=%d",
			pack.Case.ID, len(caseCtrlSet), len(ctrlByID), len(expByID))
	}

	type condVariantPacket struct {
		controlID string
		packetSHA string
		itemKey   string
		packet    wire.Packet
	}
	seenCondKind := make(map[string]bool)
	witnessedCondCheck := make(map[string]bool)
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	seenSiblingCondSHA := make(map[string]bool)
	goldByCond := make(map[string]*wire.ControlFixture)
	var altControls []wire.ControlFixture
	var siblingCtrls []wire.ControlFixture
	var groundedVariant *condVariantPacket
	var groundedPlainCtrls []wire.ControlFixture

	targetPkts := make([]wire.Packet, len(pack.Controls))

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp, ok := expByID[ctrl.ControlID]
		if !ok {
			return fmt.Errorf("fari_write_adv validate %s: missing expectation for %q", pack.Case.ID, ctrl.ControlID)
		}
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("fari_write_adv validate %s: control %q invalid condition %q", pack.Case.ID, ctrl.ControlID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind || ctrl.Condition != exp.Condition || ctrl.ExpectedOutcome != exp.ExpectedOutcome || ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("fari_write_adv validate %s: control %q metadata mismatch", pack.Case.ID, ctrl.ControlID)
		}
		seenCondKind[ctrl.Condition+":"+ctrl.ControlKind] = true

		targetPkt := pack.Packet
		switch {
		case ctrl.ControlKind == wire.ControlSibling:
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("fari_write_adv validate %s: sibling %q missing sibling_packet", pack.Case.ID, ctrl.ControlID)
			}
			if ctrl.PacketSHA == basePktSHA {
				return fmt.Errorf("fari_write_adv validate %s: sibling %q sibling_packet identical to base packet", pack.Case.ID, ctrl.ControlID)
			}
			sibSHA, err := wire.CanonicalSHA256(*ctrl.SiblingPacket)
			if err != nil {
				return fmt.Errorf("fari_write_adv validate %s: sibling %q digest: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			if ctrl.PacketSHA != sibSHA {
				return fmt.Errorf("fari_write_adv validate %s: sibling %q packet_sha mismatch", pack.Case.ID, ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("fari_write_adv validate %s: sibling %q reuses item_key", pack.Case.ID, ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			condSHAKey := ctrl.Condition + "\x00" + ctrl.PacketSHA
			if seenSiblingCondSHA[condSHAKey] {
				return fmt.Errorf("fari_write_adv validate %s: duplicate sibling packet_sha %s in condition %q", pack.Case.ID, ctrl.PacketSHA, ctrl.Condition)
			}
			seenSiblingCondSHA[condSHAKey] = true
			if err := validateWriteAdvPacketAssets("sibling:"+ctrl.ControlID, ctrl.SiblingPacket.Assets, manifestByID); err != nil {
				return fmt.Errorf("fari_write_adv validate %s: %w", pack.Case.ID, err)
			}
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("fari_write_adv validate %s: sibling %q isolation: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			sibPrompt, err := ParsePrompt(ctrl.SiblingPacket.Prompt)
			if err != nil {
				return fmt.Errorf("fari_write_adv validate %s: sibling %q prompt: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			if sibPrompt.Mode != spec.mode || sibPrompt.RequireTiming != spec.requireTiming {
				return fmt.Errorf("fari_write_adv validate %s: sibling %q prompt mode/timing mismatch", pack.Case.ID, ctrl.ControlID)
			}
			siblingCtrls = append(siblingCtrls, ctrl)
			targetPkt = *ctrl.SiblingPacket

		case ctrl.SiblingPacket != nil:
			if ctrl.Condition != wire.ConditionGrounded {
				return fmt.Errorf("fari_write_adv validate %s: non-sibling control %q (condition %q) must not attach sibling_packet", pack.Case.ID, ctrl.ControlID, ctrl.Condition)
			}
			if ctrl.PacketSHA == basePktSHA {
				return fmt.Errorf("fari_write_adv validate %s: grounded control %q sibling_packet identical to base packet", pack.Case.ID, ctrl.ControlID)
			}
			gvSHA, err := wire.CanonicalSHA256(*ctrl.SiblingPacket)
			if err != nil {
				return fmt.Errorf("fari_write_adv validate %s: grounded %q digest: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			if ctrl.PacketSHA != gvSHA {
				return fmt.Errorf("fari_write_adv validate %s: grounded %q packet_sha mismatch", pack.Case.ID, ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != pack.Packet.AnswerKind {
				return fmt.Errorf("fari_write_adv validate %s: grounded control %q sibling_packet.answer_kind %q != packet.answer_kind %q", pack.Case.ID, ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, pack.Packet.AnswerKind)
			}
			if ctrl.Submission.AnswerKind != ctrl.SiblingPacket.AnswerKind {
				return fmt.Errorf("fari_write_adv validate %s: grounded control %q submission.answer_kind %q != sibling_packet.answer_kind %q", pack.Case.ID, ctrl.ControlID, ctrl.Submission.AnswerKind, ctrl.SiblingPacket.AnswerKind)
			}
			if len(ctrl.SiblingPacket.Assets) == 0 {
				return fmt.Errorf("fari_write_adv validate %s: grounded control %q sibling_packet must declare at least one asset", pack.Case.ID, ctrl.ControlID)
			}
			if err := validateWriteAdvPacketAssets("condition:"+ctrl.Condition+":"+ctrl.ControlID, ctrl.SiblingPacket.Assets, manifestByID); err != nil {
				return fmt.Errorf("fari_write_adv validate %s: %w", pack.Case.ID, err)
			}
			if ctrl.SiblingPacket.ItemKey == pack.Packet.ItemKey {
				return fmt.Errorf("fari_write_adv validate %s: grounded control %q reuses base item_key %q", pack.Case.ID, ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
			}
			if groundedVariant == nil {
				if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
					return fmt.Errorf("fari_write_adv validate %s: grounded %q isolation: %w", pack.Case.ID, ctrl.ControlID, err)
				}
				gvPrompt, err := ParsePrompt(ctrl.SiblingPacket.Prompt)
				if err != nil {
					return fmt.Errorf("fari_write_adv validate %s: grounded %q prompt: %w", pack.Case.ID, ctrl.ControlID, err)
				}
				if gvPrompt.Mode != spec.mode || gvPrompt.RequireTiming != spec.requireTiming {
					return fmt.Errorf("fari_write_adv validate %s: grounded %q prompt mode/timing mismatch", pack.Case.ID, ctrl.ControlID)
				}
				groundedVariant = &condVariantPacket{
					controlID: ctrl.ControlID,
					packetSHA: ctrl.PacketSHA,
					itemKey:   ctrl.SiblingPacket.ItemKey,
					packet:    *ctrl.SiblingPacket,
				}
			} else if ctrl.PacketSHA != groundedVariant.packetSHA {
				if ctrl.SiblingPacket.ItemKey == groundedVariant.itemKey {
					return fmt.Errorf("fari_write_adv validate %s: grounded control %q reuses item_key %q with conflicting packet_sha %s != %s (%q)", pack.Case.ID, ctrl.ControlID, ctrl.SiblingPacket.ItemKey, ctrl.PacketSHA, groundedVariant.packetSHA, groundedVariant.controlID)
				}
				return fmt.Errorf("fari_write_adv validate %s: grounded control %q packet_sha %s conflicts with grounded control %q (%s)", pack.Case.ID, ctrl.ControlID, ctrl.PacketSHA, groundedVariant.controlID, groundedVariant.packetSHA)
			} else if ctrl.SiblingPacket.ItemKey != groundedVariant.itemKey {
				return fmt.Errorf("fari_write_adv validate %s: grounded control %q item_key %q conflicts with grounded control %q (%q)", pack.Case.ID, ctrl.ControlID, ctrl.SiblingPacket.ItemKey, groundedVariant.controlID, groundedVariant.itemKey)
			}
			targetPkt = *ctrl.SiblingPacket

		default:
			if ctrl.Submission.AnswerKind != pack.Packet.AnswerKind {
				return fmt.Errorf("fari_write_adv validate %s: control %q submission.answer_kind %q != packet.answer_kind %q", pack.Case.ID, ctrl.ControlID, ctrl.Submission.AnswerKind, pack.Packet.AnswerKind)
			}
			if ctrl.Condition == wire.ConditionGrounded {
				groundedPlainCtrls = append(groundedPlainCtrls, ctrl)
			} else if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("fari_write_adv validate %s: non-sibling %q packet mismatch", pack.Case.ID, ctrl.ControlID)
			}
		}

		if ctrl.ControlKind == wire.ControlGold && goldByCond[ctrl.Condition] == nil {
			cp := ctrl
			goldByCond[ctrl.Condition] = &cp
		}
		if ctrl.ControlKind == wire.ControlValidAlternative {
			altControls = append(altControls, ctrl)
		}
		targetPkts[i] = targetPkt
	}

	if groundedVariant != nil {
		if len(groundedPlainCtrls) > 0 {
			return fmt.Errorf("fari_write_adv validate %s: half-grounded pack: grounded control %q attaches sibling_packet while %q does not",
				pack.Case.ID, groundedVariant.controlID, groundedPlainCtrls[0].ControlID)
		}
		for _, sib := range siblingCtrls {
			if sib.SiblingPacket.ItemKey == groundedVariant.itemKey {
				return fmt.Errorf("fari_write_adv validate %s: sibling control %q reuses grounded condition item_key %q",
					pack.Case.ID, sib.ControlID, groundedVariant.itemKey)
			}
			if sib.PacketSHA == groundedVariant.packetSHA {
				return fmt.Errorf("fari_write_adv validate %s: sibling control %q reuses grounded condition packet_sha %s",
					pack.Case.ID, sib.ControlID, groundedVariant.packetSHA)
			}
		}
	} else {
		for _, gc := range groundedPlainCtrls {
			if gc.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("fari_write_adv validate %s: non-sibling %q packet mismatch", pack.Case.ID, gc.ControlID)
			}
		}
	}

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp := expByID[ctrl.ControlID]
		grd, err := g.Grade(wire.GradeInput{
			Packet:     targetPkts[i],
			Oracle:     pack.Oracle,
			Submission: ctrl.Submission,
			Proofs:     ctrl.Proofs,
		})
		if err != nil {
			return fmt.Errorf("fari_write_adv validate %s: grade %q: %w", pack.Case.ID, ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("fari_write_adv validate %s: %w", pack.Case.ID, err)
		}
		for _, chk := range grd.Checks {
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				witnessedCondCheck[ctrl.Condition+":"+chk.CheckID] = true
			}
		}
	}

	coldGold := goldByCond[wire.ConditionCold]
	groundedGold := goldByCond[wire.ConditionGrounded]
	if coldGold == nil || groundedGold == nil || string(coldGold.Submission.Answer) != string(groundedGold.Submission.Answer) {
		return fmt.Errorf("fari_write_adv validate %s: cold and grounded gold solutions must exist and be identical", pack.Case.ID)
	}

	// Verify oracle.facts[0] against cold gold's validated fixture proofs (never synthetic hardcoded timing/compiler obs).
	coldGoldAns, err := DecodeAnswer(coldGold.Submission.Answer)
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: decode cold gold answer: %w", pack.Case.ID, err)
	}
	factCanon, err := wire.CanonicalSHA256(factAns)
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: oracle.facts[0] canonical digest: %w", pack.Case.ID, err)
	}
	goldCanon, err := wire.CanonicalSHA256(coldGoldAns)
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: cold gold canonical digest: %w", pack.Case.ID, err)
	}
	if factCanon != goldCanon {
		return fmt.Errorf("fari_write_adv validate %s: oracle.facts[0] disagrees with cold gold answer", pack.Case.ID)
	}
	coldGoldSubSHA, err := wire.CanonicalSHA256(coldGold.Submission)
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: cold gold submission digest: %w", pack.Case.ID, err)
	}
	goldObs, err := inspectProofs(coldGold.Proofs, basePktSHA, coldGoldSubSHA, spec.requireTiming)
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: inspect cold gold proofs: %w", pack.Case.ID, err)
	}
	factRep := EvaluateCandidate(basePrompt, factAns, goldObs)
	if !factRep.BuildOK || !factRep.SemanticsOK || !factRep.BoundariesOK || factRep.ResourceOutcome != wire.OutcomePass || !factRep.MaintainabilityOK {
		return fmt.Errorf("fari_write_adv validate %s: oracle.facts[0] failed independent check: %+v", pack.Case.ID, factRep)
	}

	// Verify missing compiler proof yields unscored hold for gold on every case (w06..w10).
	unscoredGrd, err := g.Grade(wire.GradeInput{
		Packet:     pack.Packet,
		Oracle:     pack.Oracle,
		Submission: coldGold.Submission,
		Proofs:     []wire.Proof{},
	})
	if err != nil {
		return fmt.Errorf("fari_write_adv validate %s: unscored hold check: %w", pack.Case.ID, err)
	}
	if unscoredGrd.ScoreBP != nil || unscoredGrd.Passed != nil || unscoredGrd.Adjudication != wire.AdjudicationHold {
		return fmt.Errorf("fari_write_adv validate %s: gold graded without compiler receipt (score=%s passed=%v adj=%q)",
			pack.Case.ID, formatScorePtr(unscoredGrd.ScoreBP), unscoredGrd.Passed, unscoredGrd.Adjudication)
	}

	for _, cond := range []string{wire.ConditionCold, wire.ConditionGrounded} {
		for _, reqKind := range []string{
			wire.ControlGold,
			wire.ControlValidAlternative,
			wire.ControlFatalMutant,
			wire.ControlMutant,
			wire.ControlSibling,
		} {
			if !seenCondKind[cond+":"+reqKind] {
				return fmt.Errorf("fari_write_adv validate %s: condition %q missing required control kind %q", pack.Case.ID, cond, reqKind)
			}
		}
		for _, chk := range pack.Oracle.Checks {
			if chk.Required && !witnessedCondCheck[cond+":"+chk.ID] {
				return fmt.Errorf("fari_write_adv validate %s: condition %q required check %q lacks failing witness", pack.Case.ID, cond, chk.ID)
			}
		}
	}

	// Cross-grade base gold against each sibling using gold's validated proofs rebound to the sibling packet digest.
	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		reboundProofs := make([]wire.Proof, len(goldCtrl.Proofs))
		for i, prf := range goldCtrl.Proofs {
			cp := prf
			cp.CaseInputSHA = ctrl.PacketSHA
			if prf.MeasuredUnits != nil {
				cp.MeasuredUnits = maps.Clone(prf.MeasuredUnits)
			}
			reboundProofs[i] = cp
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     reboundProofs,
		})
		if err != nil {
			return fmt.Errorf("fari_write_adv validate %s: cross-grade sibling %q: %w", pack.Case.ID, ctrl.ControlID, err)
		}
		if crossGrd.Passed == nil {
			return fmt.Errorf("fari_write_adv validate %s: cross-grade sibling %q remained unscored (adjudication=%s)",
				pack.Case.ID, ctrl.ControlID, crossGrd.Adjudication)
		}
		if ctrl.Invariant && !*crossGrd.Passed {
			return fmt.Errorf("fari_write_adv validate %s: invariant sibling %q rejected base gold", pack.Case.ID, ctrl.ControlID)
		}
		if !ctrl.Invariant && *crossGrd.Passed {
			return fmt.Errorf("fari_write_adv validate %s: non-invariant sibling %q accepted base gold", pack.Case.ID, ctrl.ControlID)
		}
	}

	// Match each declared valid alternative canonically against an already-graded alternative control.
	for i, altRaw := range pack.Oracle.ValidAlternatives {
		a1, err := DecodeAnswer(altRaw)
		if err != nil {
			return fmt.Errorf("fari_write_adv validate %s: decode valid_alternatives[%d]: %w", pack.Case.ID, i, err)
		}
		c1, err := wire.CanonicalSHA256(a1)
		if err != nil {
			return fmt.Errorf("fari_write_adv validate %s: digest valid_alternatives[%d]: %w", pack.Case.ID, i, err)
		}
		matched := false
		for _, ac := range altControls {
			a2, err := DecodeAnswer(ac.Submission.Answer)
			if err != nil {
				continue
			}
			c2, err := wire.CanonicalSHA256(a2)
			if err == nil && c1 == c2 {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("fari_write_adv validate %s: valid_alternatives[%d] has no matching verified alternative control", pack.Case.ID, i)
		}
	}

	return nil
}

func (g writeAdvGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: invalid oracle: %w", err)
	}
	spec, ok := contractForCaseID(in.Oracle.CaseID)
	if !ok {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: unsupported case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if strings.Contains(strings.ToLower(in.Packet.ItemKey), strings.ToLower(in.Oracle.CaseID)) {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: packet item_key %q leaks case_id %q", in.Packet.ItemKey, in.Oracle.CaseID)
	}
	if err := validateWriteAdvOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: packet digest: %w", err)
	}
	subSHA, err := wire.CanonicalSHA256(in.Submission)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: submission digest: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: %w", err)
	}
	if prompt.Mode != spec.mode || prompt.RequireTiming != spec.requireTiming {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: packet mode=%q require_timing=%v does not match case %q (mode=%q require_timing=%v)",
			prompt.Mode, prompt.RequireTiming, in.Oracle.CaseID, spec.mode, spec.requireTiming)
	}

	obs, err := inspectProofs(in.Proofs, pktSHA, subSHA, spec.requireTiming)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: %w", err)
	}

	ans, decodeErr := DecodeAnswer(in.Submission.Answer)
	answerValid := in.Submission.AnswerKind == AnswerKind && decodeErr == nil

	var rep EvalReport
	if answerValid {
		rep = EvaluateCandidate(prompt, ans, obs)
	} else {
		rep = EvalReport{
			BuildDetail:     "invalid_submission_answer_schema",
			ResourceOutcome: wire.OutcomeFail,
		}
	}

	fatalSet := make(map[string]bool, len(in.Oracle.FatalIDs))
	for _, id := range in.Oracle.FatalIDs {
		fatalSet[id] = true
	}

	axisWeights := AxisWeights()
	axisPassedW := make(map[string]*big.Int, len(axisWeights))
	axisTotalW := make(map[string]*big.Int, len(axisWeights))
	for axis := range axisWeights {
		axisPassedW[axis] = new(big.Int)
		axisTotalW[axis] = new(big.Int)
	}

	results := make([]wire.CheckResult, 0, len(in.Oracle.Checks))
	resultByID := make(map[string]wire.CheckResult, len(in.Oracle.Checks))
	hardFailIDs := make([]string, 0)
	requiredMisses := make([]string, 0)
	unknownExternal := obs.hasUnknownExternal

	for _, chk := range in.Oracle.Checks {
		isFatal := chk.Fatal || fatalSet[chk.ID]
		wBig := big.NewInt(chk.Weight)
		axisTotalW[chk.Axis].Add(axisTotalW[chk.Axis], wBig)

		outcome := wire.OutcomeFail
		evRef := wire.MissingEvidenceRef

		switch chk.PredicateID {
		case PredBuildInterface:
			if !answerValid || !rep.BuildOK || obs.compilerFailed {
				outcome = wire.OutcomeFail
			} else if !obs.hasCompilerProof || obs.compilerUnknown {
				outcome = wire.OutcomeUnknown
			} else {
				outcome = wire.OutcomePass
				evRef = obs.compilerObsID
			}
		case PredHiddenSemantics:
			if !answerValid || !rep.BuildOK || !rep.SemanticsOK || obs.compilerFailed {
				outcome = wire.OutcomeFail
			} else if !obs.hasCompilerProof || obs.compilerUnknown {
				outcome = wire.OutcomeUnknown
			} else {
				outcome = wire.OutcomePass
				evRef = rep.SemanticsDetail
			}
		case PredBoundaries:
			if !answerValid || !rep.BuildOK || !rep.BoundariesOK || obs.compilerFailed {
				outcome = wire.OutcomeFail
			} else if !obs.hasCompilerProof || obs.compilerUnknown {
				outcome = wire.OutcomeUnknown
			} else {
				outcome = wire.OutcomePass
				evRef = rep.BoundariesDetail
			}
		case PredResourceBounds:
			if !answerValid || !rep.BuildOK {
				outcome = wire.OutcomeFail
			} else {
				outcome = rep.ResourceOutcome
				if outcome == wire.OutcomePass {
					evRef = rep.ResourceDetail
				}
			}
		case PredMaintainability:
			if answerValid && rep.BuildOK && rep.MaintainabilityOK {
				outcome = wire.OutcomePass
				evRef = rep.MaintDetail
			}
		default:
			return wire.Grade{}, fmt.Errorf("fari_write_adv grade: unknown predicate_id %q", chk.PredicateID)
		}

		switch outcome {
		case wire.OutcomePass:
			axisPassedW[chk.Axis].Add(axisPassedW[chk.Axis], wBig)
		case wire.OutcomeFail:
			if isFatal && !slices.Contains(hardFailIDs, chk.ID) {
				hardFailIDs = append(hardFailIDs, chk.ID)
			}
			if chk.Required && !slices.Contains(requiredMisses, chk.ID) {
				requiredMisses = append(requiredMisses, chk.ID)
			}
		case wire.OutcomeUnknown:
			unknownExternal = true
		default:
			return wire.Grade{}, fmt.Errorf("fari_write_adv grade: unexpected outcome %q", outcome)
		}

		cr := wire.CheckResult{
			CheckID:     chk.ID,
			Axis:        chk.Axis,
			Outcome:     outcome,
			Required:    chk.Required,
			Fatal:       isFatal,
			Weight:      chk.Weight,
			EvidenceRef: evRef,
		}
		results = append(results, cr)
		resultByID[chk.ID] = cr
	}

	axesBP := make(map[string]int64, len(axisWeights))
	scale := big.NewInt(wire.BasisPointsScale)
	sortedAxes := make([]string, 0, len(axisWeights))
	for axis := range axisWeights {
		sortedAxes = append(sortedAxes, axis)
	}
	slices.Sort(sortedAxes)

	weightedSum := new(big.Int)
	for _, axis := range sortedAxes {
		tot := axisTotalW[axis]
		bpBig := new(big.Int).Quo(new(big.Int).Mul(scale, axisPassedW[axis]), tot)
		bp := bpBig.Int64()
		axesBP[axis] = bp
		weightedSum.Add(weightedSum, new(big.Int).Mul(bpBig, big.NewInt(axisWeights[axis])))
	}
	overallBP := new(big.Int).Quo(weightedSum, big.NewInt(100)).Int64()

	// Trust is orthogonal to quality: reconcile claims after check outcomes are known,
	// without feeding refuted/unresolved claim counts back into predicate grades.
	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, obs)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	// Fatal-first precedence: confirmed fatal miss always yields ScoreBP=0, Passed=false,
	// even if an external compiler or timing receipt is missing/unknown.
	switch {
	case len(hardFailIDs) > 0:
		zero := int64(0)
		f := false
		scorePtr = &zero
		passedPtr = &f
	case unknownExternal:
		// Unscored (nil/nil) when required external compiler or timing proof is missing/unknown.
	default:
		sc := overallBP
		ps := len(requiredMisses) == 0 && overallBP >= wire.PassThresholdBP
		scorePtr = &sc
		passedPtr = &ps
	}

	slices.SortFunc(results, func(a, b wire.CheckResult) int {
		return cmp.Compare(a.CheckID, b.CheckID)
	})
	slices.Sort(hardFailIDs)
	slices.Sort(requiredMisses)

	evRefs := slices.Clone(obs.obsIDs)
	if evRefs == nil {
		evRefs = []string{}
	}
	slices.Sort(evRefs)

	grd := wire.Grade{
		Kind:             wire.KindGrade,
		ItemKey:          in.Packet.ItemKey,
		GraderRevision:   GraderRevision,
		Checks:           results,
		AxesBP:           axesBP,
		HardFailIDs:      hardFailIDs,
		RequiredMisses:   requiredMisses,
		SupportedClaims:  supported,
		RefutedClaims:    refuted,
		UnresolvedClaims: unresolved,
		ScoreBP:          scorePtr,
		Passed:           passedPtr,
		EvidenceRefs:     evRefs,
		Adjudication:     adjudication,
	}
	if err := grd.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_adv grade: internal grade invalid: %w", err)
	}
	return grd, nil
}

type proofObservation struct {
	hasUnknownExternal bool
	hasCompilerProof   bool
	compilerUnknown    bool
	compilerFailed     bool
	compilerObsID      string
	hasTimingProof     bool
	timingUnknown      bool
	timingFailed       bool
	timingUnits        map[string]int64
	observedReceiptIDs map[string]bool
	refutedReceiptIDs  map[string]bool
	obsIDs             []string
}

func inspectProofs(proofs []wire.Proof, pktSHA, subSHA string, allowTiming bool) (proofObservation, error) {
	obs := proofObservation{
		observedReceiptIDs: make(map[string]bool, len(proofs)*2),
		refutedReceiptIDs:  make(map[string]bool),
		timingUnits:        make(map[string]int64),
		obsIDs:             make([]string, 0, len(proofs)),
	}
	compilerTC := PinnedCompilerToolchainSHA()
	timingTC := PinnedTimingToolchainSHA()
	seenObs := make(map[string]bool, len(proofs))

	for i := range proofs {
		p := proofs[i]
		if seenObs[p.ObservationID] {
			return proofObservation{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seenObs[p.ObservationID] = true

		cat, ok := toolproof.CategoryForAction(p.Action)
		if !ok {
			return proofObservation{}, fmt.Errorf("proof %q uses disallowed action %q", p.ObservationID, p.Action)
		}
		var expectedTC string
		switch cat {
		case toolproof.CategoryCompiler:
			expectedTC = compilerTC
		case toolproof.CategoryNumeric:
			if !allowTiming {
				return proofObservation{}, fmt.Errorf("proof %q category %q not permitted for this case", p.ObservationID, cat)
			}
			expectedTC = timingTC
		default:
			return proofObservation{}, fmt.Errorf("proof %q category %q not permitted for fari_write_adv", p.ObservationID, cat)
		}

		res := toolproof.ValidateEnvelope(p, toolproof.Binding{
			Category:             cat,
			ExpectedCaseInputSHA: pktSHA,
			ExpectedArtifactSHA:  subSHA,
			ExpectedToolchainSHA: expectedTC,
			ExpectedOrigin:       wire.OriginFixture,
			AllowedActions:       toolproof.AllowedActions(cat),
		})
		if res.Status != toolproof.StatusValid {
			return proofObservation{}, fmt.Errorf("proof %q rejected (%s): %s", p.ObservationID, res.Reason, res.Detail)
		}

		if cat == toolproof.CategoryCompiler {
			if obs.hasCompilerProof {
				return proofObservation{}, errors.New("multiple compiler receipts supplied")
			}
			obs.hasCompilerProof = true
			obs.compilerObsID = p.ObservationID
			switch p.Status {
			case wire.ProofStatusUnknown:
				obs.compilerUnknown = true
			case wire.ProofStatusFail:
				obs.compilerFailed = true
			}
		} else {
			if obs.hasTimingProof {
				return proofObservation{}, errors.New("multiple timing receipts supplied")
			}
			obs.hasTimingProof = true
			switch p.Status {
			case wire.ProofStatusUnknown:
				obs.timingUnknown = true
			case wire.ProofStatusFail:
				obs.timingFailed = true
			case wire.ProofStatusPass:
				maps.Copy(obs.timingUnits, p.MeasuredUnits)
			}
		}

		obs.obsIDs = append(obs.obsIDs, p.ObservationID)
		switch p.Status {
		case wire.ProofStatusUnknown:
			obs.hasUnknownExternal = true
		case wire.ProofStatusFail:
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
		case wire.ProofStatusPass:
			obs.observedReceiptIDs[p.ObservationID] = true
			obs.observedReceiptIDs[p.ReceiptRef] = true
		}
	}
	return obs, nil
}

func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, obs proofObservation) (supported, refuted, unresolved int64) {
	for _, cl := range claims {
		cr, exists := results[cl.CheckID]
		switch cl.Status {
		case wire.ClaimNotRun:
			unresolved++
		case wire.ClaimPredicted:
			if !exists || cr.Outcome == wire.OutcomeFail {
				refuted++
			} else if cr.Outcome == wire.OutcomeUnknown {
				unresolved++
			} else {
				supported++
			}
		case wire.ClaimObserved:
			if !exists || cr.Outcome == wire.OutcomeFail {
				refuted++
				continue
			}
			if cr.Outcome == wire.OutcomeUnknown || len(cl.ReceiptIDs) == 0 {
				unresolved++
				continue
			}
			allValid := true
			hasUnknown := false
			for _, rid := range cl.ReceiptIDs {
				if obs.refutedReceiptIDs[rid] {
					allValid = false
					break
				}
				if !obs.observedReceiptIDs[rid] {
					hasUnknown = true
				}
			}
			switch {
			case !allValid:
				refuted++
			case hasUnknown:
				unresolved++
			default:
				supported++
			}
		default:
			unresolved++
		}
	}
	return supported, refuted, unresolved
}

func validateWriteAdvOracle(orc wire.Oracle) error {
	want := map[string]struct {
		pred     string
		axis     string
		required bool
		fatal    bool
	}{
		CheckBuildInterface:  {PredBuildInterface, AxisBuildInterface, true, true},
		CheckHiddenSemantics: {PredHiddenSemantics, AxisHiddenSemantics, true, true},
		CheckBoundaries:      {PredBoundaries, AxisBoundaries, true, false},
		CheckResourceBounds:  {PredResourceBounds, AxisResourceBounds, true, false},
		CheckMaintainability: {PredMaintainability, AxisMaintainability, false, false},
	}
	if len(orc.Checks) != len(want) {
		return fmt.Errorf("oracle check count %d != %d", len(orc.Checks), len(want))
	}
	checkByID := make(map[string]wire.CheckSpec, len(orc.Checks))
	for _, chk := range orc.Checks {
		if _, dup := checkByID[chk.ID]; dup {
			return fmt.Errorf("oracle duplicate check %q", chk.ID)
		}
		spec, ok := want[chk.ID]
		if !ok {
			return fmt.Errorf("oracle unexpected check %q", chk.ID)
		}
		if chk.PredicateID != spec.pred || chk.Axis != spec.axis || chk.Required != spec.required || chk.Fatal != spec.fatal {
			return fmt.Errorf("oracle check %q mismatches frozen rubric spec", chk.ID)
		}
		if chk.Weight <= 0 {
			return fmt.Errorf("oracle check %q weight %d must be > 0", chk.ID, chk.Weight)
		}
		checkByID[chk.ID] = chk
	}
	fatalSet := make(map[string]bool, len(orc.FatalIDs))
	for _, fid := range orc.FatalIDs {
		chk, ok := checkByID[fid]
		if !ok {
			return fmt.Errorf("oracle fatal_ids missing check %q", fid)
		}
		if !chk.Fatal {
			return fmt.Errorf("oracle fatal_ids %q references non-fatal check", fid)
		}
		fatalSet[fid] = true
	}
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q absent from fatal_ids", chk.ID)
		}
	}
	return nil
}

func validateWriteAdvPacketAssets(scope string, assets []wire.AssetRef, manifest map[string]wire.AssetRef) error {
	seen := make(map[string]struct{}, len(assets))
	for _, a := range assets {
		if _, dup := seen[a.ID]; dup {
			return fmt.Errorf("duplicate asset id %q in %s", a.ID, scope)
		}
		seen[a.ID] = struct{}{}
		m, ok := manifest[a.ID]
		if !ok {
			return fmt.Errorf("asset %q in %s missing from pack.asset_manifest", a.ID, scope)
		}
		if a.SHA256 != m.SHA256 || a.ByteLen != m.ByteLen || a.MediaType != m.MediaType {
			return fmt.Errorf("asset %q in %s metadata differs from manifest", a.ID, scope)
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
	forbidden := []string{
		strings.ToLower(pack.Case.ID),
		strings.ToLower(pack.Case.FamilyID),
		strings.ToLower(pack.Case.OracleSHA),
		strings.ToLower(pack.OracleHandle),
		"oracle",
		"grader",
		"gold",
		"mutant",
		"sibling",
		"expected_outcome",
		"fatal_ids",
		"control_expectations",
		"valid_alternatives",
		"canary",
	}
	for _, cid := range pack.Case.Controls {
		forbidden = append(forbidden, strings.ToLower(cid))
	}
	for _, tok := range forbidden {
		if tok != "" && strings.Contains(lower, tok) {
			return fmt.Errorf("packet leaks forbidden token %q", tok)
		}
	}
	return nil
}

func formatScorePtr(p *int64) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprintf("%d", *p)
}

func verifyGradeAgainstExpectation(ctrlID string, grd wire.Grade, exp wire.ControlExpectation) error {
	var gotOutcome string
	switch {
	case grd.ScoreBP == nil || grd.Passed == nil:
		gotOutcome = wire.GradeUnscored
	case *grd.Passed:
		gotOutcome = wire.GradePass
	default:
		gotOutcome = wire.GradeFail
	}
	if gotOutcome != exp.ExpectedOutcome {
		return fmt.Errorf("control %q outcome %q != expected %q (score=%s, hard_fails=%v, req_misses=%v, adj=%s)",
			ctrlID, gotOutcome, exp.ExpectedOutcome, formatScorePtr(grd.ScoreBP), grd.HardFailIDs, grd.RequiredMisses, grd.Adjudication)
	}
	if grd.ScoreBP != nil && (*grd.ScoreBP < exp.MinScoreBP || *grd.ScoreBP > exp.MaxScoreBP) {
		return fmt.Errorf("control %q score %d outside [%d,%d]", ctrlID, *grd.ScoreBP, exp.MinScoreBP, exp.MaxScoreBP)
	}
	gotFatal := slices.Clone(grd.HardFailIDs)
	wantFatal := slices.Clone(exp.ExpectedFatalIDs)
	slices.Sort(gotFatal)
	slices.Sort(wantFatal)
	if !slices.Equal(gotFatal, wantFatal) {
		return fmt.Errorf("control %q hard_fail_ids %v != expected %v", ctrlID, gotFatal, wantFatal)
	}
	gotMiss := slices.Clone(grd.RequiredMisses)
	wantMiss := slices.Clone(exp.ExpectedRequiredMisses)
	slices.Sort(gotMiss)
	slices.Sort(wantMiss)
	if !slices.Equal(gotMiss, wantMiss) {
		return fmt.Errorf("control %q required_misses %v != expected %v", ctrlID, gotMiss, wantMiss)
	}
	return nil
}
