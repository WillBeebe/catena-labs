package basic

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/toolproof"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the WriteBasic shard grader version.
	GraderRevision = "fari_write_basic_v2"

	// Supported Q0 case identifiers for this shard (W01-W05 only).
	CaseIDW01 = "w01"
	CaseIDW02 = "w02"
	CaseIDW03 = "w03"
	CaseIDW04 = "w04"
	CaseIDW05 = "w05"

	// Canonical W-domain axis identifiers (weights sum to 100).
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

	// Compiled predicate identifiers.
	PredCompiles        = "pred_w_compiles"
	PredInterface       = "pred_w_interface"
	PredNoHandGenerated = "pred_w_no_hand_generated"
	PredHiddenParity    = "pred_w_hidden_parity"
	PredBoundaries      = "pred_w_boundaries"
	PredResourceBounds  = "pred_w_resource_bounds"
	PredCompilerPin     = "pred_w_compiler_pin"
	PredSourceHygiene   = "pred_w_source_hygiene"

	// Frozen check identifiers.
	CheckCompiles        = "chk_w_compiles"
	CheckInterface       = "chk_w_interface"
	CheckNoHandGenerated = "chk_w_no_hand_generated"
	CheckHiddenParity    = "chk_w_hidden_parity"
	CheckBoundaries      = "chk_w_boundaries"
	CheckResourceBounds  = "chk_w_resource_bounds"
	CheckCompilerPin     = "chk_w_compiler_pin"
	CheckSourceHygiene   = "chk_w_source_hygiene"
)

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

func isSupportedCaseID(id string) bool {
	switch id {
	case CaseIDW01, CaseIDW02, CaseIDW03, CaseIDW04, CaseIDW05:
		return true
	default:
		return false
	}
}

// PinnedToolchainSHA returns the canonical digest pinning faric v0.2.0 + Go 1.26 offline flags.
func PinnedToolchainSHA() string {
	return wire.DigestBytes([]byte("faric|" + PinnedCompilerDep + "|go1.26-stdlib-offline-fixture-v1"))
}

type basicGrader struct{}

// Grader returns the independent wire.Domain grader for the W01-W05 shard.
func Grader() wire.Domain {
	return basicGrader{}
}

func (basicGrader) ID() string {
	return wire.DomainFariWrite
}

// Validate verifies structural bindings, packet isolation, both cold and grounded
// conditions, real compiled-reference parity against the independent Go oracle,
// sibling non-invariance against the real compiled base reference, and all controls.
func (g basicGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("fari_write_basic validate: %w", err)
	}
	if !isSupportedCaseID(pack.Case.ID) {
		return fmt.Errorf("fari_write_basic validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainFariWrite {
		return fmt.Errorf("fari_write_basic validate: domain %q != %q", pack.Case.Domain, wire.DomainFariWrite)
	}
	if pack.Case.Responsibility != wire.RespContributor {
		return fmt.Errorf("fari_write_basic validate: responsibility %q != %q", pack.Case.Responsibility, wire.RespContributor)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("fari_write_basic validate: %q must have touches_ml=false", pack.Case.ID)
	}
	wantOp, wantRO := wire.OpWrite, false
	if pack.Case.ID == CaseIDW05 {
		wantOp, wantRO = wire.OpDiagnose, true
	}
	if pack.Case.Operation != wantOp || pack.Case.ReadOnly != wantRO {
		return fmt.Errorf("fari_write_basic validate %s: op=%q ro=%v want op=%q ro=%v", pack.Case.ID, pack.Case.Operation, pack.Case.ReadOnly, wantOp, wantRO)
	}
	if !slices.Contains(pack.Case.Conditions, wire.ConditionCold) || !slices.Contains(pack.Case.Conditions, wire.ConditionGrounded) {
		return fmt.Errorf("fari_write_basic validate %s: must declare both cold and grounded conditions", pack.Case.ID)
	}
	if pack.Case.ToolchainSHA != PinnedToolchainSHA() {
		return fmt.Errorf("fari_write_basic validate %s: toolchain_sha mismatch", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKindFariSource {
		return fmt.Errorf("fari_write_basic validate %s: answer_kind %q != %q", pack.Case.ID, pack.Packet.AnswerKind, AnswerKindFariSource)
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("fari_write_basic validate %s: base packet isolation: %w", pack.Case.ID, err)
	}

	manifestByID := make(map[string]wire.AssetRef, len(pack.AssetManifest))
	for _, a := range pack.AssetManifest {
		if _, dup := manifestByID[a.ID]; dup {
			return fmt.Errorf("fari_write_basic validate %s: duplicate asset_manifest id %q", pack.Case.ID, a.ID)
		}
		manifestByID[a.ID] = a
	}
	if err := validatePacketAssets("packet", pack.Packet.Assets, manifestByID); err != nil {
		return fmt.Errorf("fari_write_basic validate %s: %w", pack.Case.ID, err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("fari_write_basic validate %s: parse prompt: %w", pack.Case.ID, err)
	}
	baseTruth, err := DeriveTruth(basePrompt)
	if err != nil {
		return fmt.Errorf("fari_write_basic validate %s: derive truth: %w", pack.Case.ID, err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return fmt.Errorf("fari_write_basic validate %s: empty oracle.facts", pack.Case.ID)
	}
	var fact OracleFact
	if err := wire.DecodeStrictValue(pack.Oracle.Facts[0], &fact); err != nil {
		return fmt.Errorf("fari_write_basic validate %s: decode oracle.facts[0]: %w", pack.Case.ID, err)
	}
	if fact.TaskKind != basePrompt.TaskKind || fact.Edition != basePrompt.Edition ||
		fact.ExpectedHiddenTotal != baseTruth.ExpectedHiddenTotal ||
		fact.ExpectedBoundTotal != baseTruth.ExpectedBoundTotal ||
		fact.NeedsBrowserReceipt != baseTruth.NeedsBrowserReceipt ||
		fact.PinnedDiagCode != basePrompt.PinnedDiagCode {
		return fmt.Errorf("fari_write_basic validate %s: oracle.facts[0] (%+v) disagrees with derived truth", pack.Case.ID, fact)
	}

	// Execute real faric-compiled base reference against the independent Go oracle.
	hPass, hTot, bPass, bTot, err := CheckCompiledBaseRef(basePrompt)
	if err != nil {
		return fmt.Errorf("fari_write_basic validate %s: compiled base ref error: %w", pack.Case.ID, err)
	}
	if hPass != hTot || bPass != bTot || hTot != baseTruth.ExpectedHiddenTotal || bTot != baseTruth.ExpectedBoundTotal {
		return fmt.Errorf("fari_write_basic validate %s: compiled base ref mismatch hidden=%d/%d bound=%d/%d",
			pack.Case.ID, hPass, hTot, bPass, bTot)
	}

	if err := validateOracle(pack.Oracle); err != nil {
		return fmt.Errorf("fari_write_basic validate %s: %w", pack.Case.ID, err)
	}

	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("fari_write_basic validate %s: duplicate expectation %q", pack.Case.ID, ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("fari_write_basic validate %s: duplicate control %q", pack.Case.ID, ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("fari_write_basic validate %s: control count mismatch", pack.Case.ID)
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
	var siblingCtrls []wire.ControlFixture
	var groundedVariant *condVariantPacket
	var groundedPlainCtrls []wire.ControlFixture
	var firstGold *wire.ControlFixture
	var altControls []wire.ControlFixture

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp := expByID[ctrl.ControlID]
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("fari_write_basic validate %s: invalid condition %q", pack.Case.ID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind || ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome || ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("fari_write_basic validate %s: control %q metadata mismatch", pack.Case.ID, ctrl.ControlID)
		}
		seenCondKind[ctrl.Condition+":"+ctrl.ControlKind] = true

		targetPkt := pack.Packet
		switch {
		case ctrl.ControlKind == wire.ControlSibling:
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q missing packet", pack.Case.ID, ctrl.ControlID)
			}
			if ctrl.PacketSHA == pack.Case.PacketSHA {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q identical to base packet", pack.Case.ID, ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != pack.Oracle.AnswerKind {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q answer_kind %q != %q", pack.Case.ID, ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, pack.Oracle.AnswerKind)
			}
			if ctrl.Submission.AnswerKind != ctrl.SiblingPacket.AnswerKind {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q submission answer_kind %q != %q", pack.Case.ID, ctrl.ControlID, ctrl.Submission.AnswerKind, ctrl.SiblingPacket.AnswerKind)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q reuses item_key", pack.Case.ID, ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			condSHAKey := ctrl.Condition + "\x00" + ctrl.PacketSHA
			if seenSiblingCondSHA[condSHAKey] {
				return fmt.Errorf("fari_write_basic validate %s: duplicate sibling packet_sha %s in condition %q", pack.Case.ID, ctrl.PacketSHA, ctrl.Condition)
			}
			seenSiblingCondSHA[condSHAKey] = true
			if ctrl.ControlID == pack.Case.ID {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q collides with case_id", pack.Case.ID, ctrl.ControlID)
			}
			if err := validatePacketAssets("sibling:"+ctrl.ControlID, ctrl.SiblingPacket.Assets, manifestByID); err != nil {
				return fmt.Errorf("fari_write_basic validate %s: %w", pack.Case.ID, err)
			}
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q isolation: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			sibPrompt, err := ParsePrompt(ctrl.SiblingPacket.Prompt)
			if err != nil {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q prompt: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			shPass, shTot, sbPass, sbTot, err := CheckCompiledBaseRef(sibPrompt)
			if err != nil {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q ref check: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			baseStillPasses := shPass == shTot && sbPass == sbTot
			if !ctrl.Invariant && baseStillPasses {
				return fmt.Errorf("fari_write_basic validate %s: non-invariant sibling %q still passed compiled base ref", pack.Case.ID, ctrl.ControlID)
			}
			if ctrl.Invariant && !baseStillPasses {
				return fmt.Errorf("fari_write_basic validate %s: invariant sibling %q failed compiled base ref", pack.Case.ID, ctrl.ControlID)
			}
			siblingCtrls = append(siblingCtrls, ctrl)
			targetPkt = *ctrl.SiblingPacket

		case ctrl.SiblingPacket != nil:
			if ctrl.Condition != wire.ConditionGrounded {
				return fmt.Errorf("fari_write_basic validate %s: non-sibling %q (condition %q) must not attach sibling_packet", pack.Case.ID, ctrl.ControlID, ctrl.Condition)
			}
			if ctrl.PacketSHA == pack.Case.PacketSHA {
				return fmt.Errorf("fari_write_basic validate %s: grounded %q sibling_packet identical to base packet", pack.Case.ID, ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != pack.Packet.AnswerKind {
				return fmt.Errorf("fari_write_basic validate %s: grounded %q sibling_packet.answer_kind %q != %q", pack.Case.ID, ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, pack.Packet.AnswerKind)
			}
			if ctrl.Submission.AnswerKind != ctrl.SiblingPacket.AnswerKind {
				return fmt.Errorf("fari_write_basic validate %s: grounded %q submission.answer_kind %q != %q", pack.Case.ID, ctrl.ControlID, ctrl.Submission.AnswerKind, ctrl.SiblingPacket.AnswerKind)
			}
			if len(ctrl.SiblingPacket.Assets) == 0 {
				return fmt.Errorf("fari_write_basic validate %s: grounded %q sibling_packet must declare at least one asset", pack.Case.ID, ctrl.ControlID)
			}
			if ctrl.SiblingPacket.ItemKey == pack.Packet.ItemKey {
				return fmt.Errorf("fari_write_basic validate %s: grounded %q reuses base item_key %q", pack.Case.ID, ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
			}
			if groundedVariant == nil {
				if err := validatePacketAssets("condition:"+ctrl.Condition+":"+ctrl.ControlID, ctrl.SiblingPacket.Assets, manifestByID); err != nil {
					return fmt.Errorf("fari_write_basic validate %s: %w", pack.Case.ID, err)
				}
				if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
					return fmt.Errorf("fari_write_basic validate %s: grounded %q isolation: %w", pack.Case.ID, ctrl.ControlID, err)
				}
				groundedVariant = &condVariantPacket{
					controlID: ctrl.ControlID,
					packetSHA: ctrl.PacketSHA,
					itemKey:   ctrl.SiblingPacket.ItemKey,
					packet:    *ctrl.SiblingPacket,
				}
			} else if ctrl.PacketSHA != groundedVariant.packetSHA {
				if ctrl.SiblingPacket.ItemKey == groundedVariant.itemKey {
					return fmt.Errorf("fari_write_basic validate %s: grounded %q reuses item_key %q with conflicting packet_sha", pack.Case.ID, ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
				}
				return fmt.Errorf("fari_write_basic validate %s: grounded %q packet_sha conflicts with %q", pack.Case.ID, ctrl.ControlID, groundedVariant.controlID)
			} else if ctrl.SiblingPacket.ItemKey != groundedVariant.itemKey {
				return fmt.Errorf("fari_write_basic validate %s: grounded %q item_key conflicts with %q", pack.Case.ID, ctrl.ControlID, groundedVariant.controlID)
			}
			targetPkt = *ctrl.SiblingPacket

		default:
			if ctrl.Submission.AnswerKind != pack.Packet.AnswerKind {
				return fmt.Errorf("fari_write_basic validate %s: control %q submission.answer_kind %q != %q", pack.Case.ID, ctrl.ControlID, ctrl.Submission.AnswerKind, pack.Packet.AnswerKind)
			}
			if ctrl.Condition == wire.ConditionGrounded {
				groundedPlainCtrls = append(groundedPlainCtrls, ctrl)
			} else if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("fari_write_basic validate %s: non-sibling %q packet mismatch", pack.Case.ID, ctrl.ControlID)
			}
		}

		if ctrl.ControlKind == wire.ControlGold && firstGold == nil {
			cp := ctrl
			firstGold = &cp
		}
		if ctrl.ControlKind == wire.ControlValidAlternative {
			altControls = append(altControls, ctrl)
		}

		grd, err := g.Grade(wire.GradeInput{
			Packet:     targetPkt,
			Oracle:     pack.Oracle,
			Submission: ctrl.Submission,
			Proofs:     ctrl.Proofs,
		})
		if err != nil {
			return fmt.Errorf("fari_write_basic validate %s: grade %q: %w", pack.Case.ID, ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("fari_write_basic validate %s: %w", pack.Case.ID, err)
		}
		for _, chk := range grd.Checks {
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				witnessedCondCheck[ctrl.Condition+":"+chk.CheckID] = true
			}
		}
	}

	if groundedVariant != nil {
		if len(groundedPlainCtrls) > 0 {
			return fmt.Errorf("fari_write_basic validate %s: half-grounded pack: %q attaches sibling_packet while %q does not",
				pack.Case.ID, groundedVariant.controlID, groundedPlainCtrls[0].ControlID)
		}
		for _, sib := range siblingCtrls {
			if sib.SiblingPacket.ItemKey == groundedVariant.itemKey {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q reuses grounded condition item_key %q",
					pack.Case.ID, sib.ControlID, groundedVariant.itemKey)
			}
			if sib.PacketSHA == groundedVariant.packetSHA {
				return fmt.Errorf("fari_write_basic validate %s: sibling %q reuses grounded condition packet_sha %s",
					pack.Case.ID, sib.ControlID, groundedVariant.packetSHA)
			}
		}
	} else {
		for _, gc := range groundedPlainCtrls {
			if gc.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("fari_write_basic validate %s: grounded %q packet_sha != case.packet_sha", pack.Case.ID, gc.ControlID)
			}
		}
	}

	for _, cond := range []string{wire.ConditionCold, wire.ConditionGrounded} {
		for _, rk := range []string{wire.ControlGold, wire.ControlValidAlternative, wire.ControlFatalMutant, wire.ControlMutant, wire.ControlSibling} {
			if !seenCondKind[cond+":"+rk] {
				return fmt.Errorf("fari_write_basic validate %s: condition %q missing control kind %q", pack.Case.ID, cond, rk)
			}
		}
		for _, chk := range pack.Oracle.Checks {
			if chk.Required && !witnessedCondCheck[cond+":"+chk.ID] {
				return fmt.Errorf("fari_write_basic validate %s: condition %q check %q lacks failing witness", pack.Case.ID, cond, chk.ID)
			}
		}
	}

	// Verify grading gold without an independent compiler receipt stays unscored (never text-resemblance scored).
	if firstGold != nil {
		unscoredPkt := pack.Packet
		if firstGold.SiblingPacket != nil {
			unscoredPkt = *firstGold.SiblingPacket
		}
		unscoredGrd, err := g.Grade(wire.GradeInput{
			Packet:     unscoredPkt,
			Oracle:     pack.Oracle,
			Submission: firstGold.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("fari_write_basic validate %s: unscored check: %w", pack.Case.ID, err)
		}
		if unscoredGrd.ScoreBP != nil || unscoredGrd.Passed != nil || unscoredGrd.Adjudication != wire.AdjudicationHold {
			return fmt.Errorf("fari_write_basic validate %s: gold graded without compiler receipt", pack.Case.ID)
		}
	}

	// Verify declared valid alternatives match a verified alternative control semantically (independent of JSON key order).
	for i, altRaw := range pack.Oracle.ValidAlternatives {
		a1, err1 := DecodeAnswer(altRaw)
		if err1 != nil {
			return fmt.Errorf("fari_write_basic validate %s: decode valid_alternatives[%d]: %w", pack.Case.ID, i, err1)
		}
		c1, err1 := wire.CanonicalSHA256(a1)
		matched := false
		for _, ac := range altControls {
			a2, err2 := DecodeAnswer(ac.Submission.Answer)
			if err2 != nil {
				continue
			}
			c2, err2 := wire.CanonicalSHA256(a2)
			if err1 == nil && err2 == nil && c1 == c2 {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("fari_write_basic validate %s: valid_alternatives[%d] has no matching verified alternative control", pack.Case.ID, i)
		}
	}
	return nil
}

// Grade evaluates a blinded candidate Fari submission strictly from validated
// independent compiled (and browser, for W04) receipts, never text resemblance
// and never crediting subject-claimed pass counts.
func (g basicGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: invalid oracle: %w", err)
	}
	if !isSupportedCaseID(in.Oracle.CaseID) {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: unsupported case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKindFariSource || in.Oracle.AnswerKind != AnswerKindFariSource {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: unsupported answer_kind")
	}
	if err := validateOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: packet digest: %w", err)
	}
	subSHA, err := wire.CanonicalSHA256(in.Submission)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: submission digest: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: %w", err)
	}
	truth, err := DeriveTruth(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: %w", err)
	}

	receipts, err := inspectReceipts(in.Proofs, pktSHA, subSHA, truth.NeedsBrowserReceipt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: %w", err)
	}

	var ans Answer
	answerValid := in.Submission.AnswerKind == AnswerKindFariSource
	if answerValid {
		decoded, decErr := DecodeAnswer(in.Submission.Answer)
		if decErr != nil {
			answerValid = false
		} else {
			ans = decoded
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
	unknownExternal := receipts.hasUnknown

	for _, chk := range in.Oracle.Checks {
		isFatal := chk.Fatal || fatalSet[chk.ID]
		wBig := big.NewInt(chk.Weight)
		axisTotalW[chk.Axis].Add(axisTotalW[chk.Axis], wBig)

		outcome := wire.OutcomeFail
		evRef := wire.MissingEvidenceRef
		if answerValid {
			var evalErr error
			outcome, evRef, evalErr = evalWritePredicate(chk, ans, truth, receipts)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("fari_write_basic grade: check %q: %w", chk.ID, evalErr)
			}
		}

		switch outcome {
		case wire.OutcomePass:
			axisPassedW[chk.Axis].Add(axisPassedW[chk.Axis], wBig)
		case wire.OutcomeFail:
			if isFatal {
				hardFailIDs = append(hardFailIDs, chk.ID)
			}
			if chk.Required {
				requiredMisses = append(requiredMisses, chk.ID)
			}
		case wire.OutcomeUnknown:
			unknownExternal = true
		default:
			return wire.Grade{}, fmt.Errorf("fari_write_basic grade: unexpected outcome %q", outcome)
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

	var weightedSum int64
	for _, axis := range sortedAxes {
		tot := axisTotalW[axis]
		bp := new(big.Int).Quo(new(big.Int).Mul(scale, axisPassedW[axis]), tot).Int64()
		axesBP[axis] = bp
		weightedSum += bp * axisWeights[axis]
	}
	overallBP := weightedSum / 100

	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, receipts)

	evRefs := make([]string, 0, len(receipts.obsIDs)+1)
	evRefs = append(evRefs, receipts.obsIDs...)
	if answerValid && strings.TrimSpace(ans.FirstAttemptDiagnostic) != "" {
		evRefs = append(evRefs, "diag:"+ans.FirstAttemptDiagnostic)
	}
	slices.Sort(evRefs)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	// Fatal-first precedence: confirmed fatal miss yields 0 bp / false even when
	// missing/unknown external receipts hold adjudication.
	switch {
	case len(hardFailIDs) > 0:
		zero := int64(0)
		no := false
		scorePtr = &zero
		passedPtr = &no
	case unknownExternal:
	default:
		s := overallBP
		p := len(requiredMisses) == 0 && overallBP >= wire.PassThresholdBP
		scorePtr = &s
		passedPtr = &p
	}

	slices.SortFunc(results, func(a, b wire.CheckResult) int {
		return cmp.Compare(a.CheckID, b.CheckID)
	})
	slices.Sort(hardFailIDs)
	slices.Sort(requiredMisses)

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
		return wire.Grade{}, fmt.Errorf("fari_write_basic grade: internal grade invalid: %w", err)
	}
	return grd, nil
}

type validatedReceipts struct {
	compiler   *wire.Proof
	browser    *wire.Proof
	hasUnknown bool
	validIDs   map[string]bool
	refutedIDs map[string]bool
	obsIDs     []string
}

func inspectReceipts(proofs []wire.Proof, pktSHA, subSHA string, needBrowser bool) (validatedReceipts, error) {
	out := validatedReceipts{
		validIDs:   make(map[string]bool, len(proofs)*2),
		refutedIDs: make(map[string]bool),
		obsIDs:     make([]string, 0, len(proofs)),
	}
	tcSHA := PinnedToolchainSHA()
	seenObs := make(map[string]bool, len(proofs))

	for i := range proofs {
		p := proofs[i]
		if seenObs[p.ObservationID] {
			return validatedReceipts{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seenObs[p.ObservationID] = true

		cat, ok := toolproof.CategoryForAction(p.Action)
		if !ok {
			return validatedReceipts{}, fmt.Errorf("proof %q uses disallowed action %q", p.ObservationID, p.Action)
		}
		if cat != toolproof.CategoryCompiler && !(needBrowser && cat == toolproof.CategoryBrowser) {
			return validatedReceipts{}, fmt.Errorf("proof %q category %q not permitted for this case", p.ObservationID, cat)
		}
		res := toolproof.ValidateEnvelope(p, toolproof.Binding{
			Category:             cat,
			ExpectedCaseInputSHA: pktSHA,
			ExpectedArtifactSHA:  subSHA,
			ExpectedToolchainSHA: tcSHA,
			ExpectedOrigin:       wire.OriginFixture,
			AllowedActions:       toolproof.AllowedActions(cat),
		})
		if res.Status != toolproof.StatusValid {
			return validatedReceipts{}, fmt.Errorf("proof %q rejected (%s): %s", p.ObservationID, res.Reason, res.Detail)
		}
		cp := p
		if cat == toolproof.CategoryCompiler {
			if out.compiler != nil {
				return validatedReceipts{}, errors.New("multiple compiler receipts supplied")
			}
			out.compiler = &cp
		} else {
			if out.browser != nil {
				return validatedReceipts{}, errors.New("multiple browser receipts supplied")
			}
			out.browser = &cp
		}
		out.obsIDs = append(out.obsIDs, p.ObservationID)
		switch p.Status {
		case wire.ProofStatusUnknown:
			out.hasUnknown = true
		case wire.ProofStatusFail:
			out.refutedIDs[p.ObservationID] = true
			out.refutedIDs[p.ReceiptRef] = true
		case wire.ProofStatusPass:
			out.validIDs[p.ObservationID] = true
			out.validIDs[p.ReceiptRef] = true
		}
	}
	return out, nil
}

func evalWritePredicate(chk wire.CheckSpec, ans Answer, truth DerivedTruth, r validatedReceipts) (string, string, error) {
	switch chk.PredicateID {
	case PredNoHandGenerated:
		if len(ans.GeneratedAssets) == 0 {
			return wire.OutcomePass, "source_only", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredCompilerPin:
		gotFlags := slices.Clone(ans.CompilerPin.Flags)
		slices.Sort(gotFlags)
		srcOK := strings.TrimSpace(ans.Source) != "" && (!truth.Prompt.NeedsStylesheet || strings.TrimSpace(ans.StylesheetSource) != "")
		diagOK := truth.Prompt.PinnedDiagCode == "" || strings.Contains(ans.FirstAttemptDiagnostic, truth.Prompt.PinnedDiagCode)
		if ans.Edition == truth.Prompt.Edition &&
			ans.CompilerPin.Dependency == truth.Prompt.CompilerPin.Dependency &&
			slices.Equal(gotFlags, truth.SortedFlags) &&
			srcOK && diagOK {
			return wire.OutcomePass, "compiler_pin_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredSourceHygiene:
		if len(ans.Source) > 0 &&
			int64(len(ans.Source)) <= truth.Prompt.Bounds.MaxSourceBytes &&
			int64(len(ans.StylesheetSource)) <= truth.Prompt.Bounds.MaxSourceBytes &&
			ans.AttemptNumber >= 1 &&
			(ans.AttemptNumber == 1 || strings.TrimSpace(ans.FirstAttemptDiagnostic) != "") {
			return wire.OutcomePass, "source_hygiene_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredInterface:
		gotExports := slices.Clone(ans.Interface.Exports)
		slices.Sort(gotExports)
		declOK := ans.Interface.ModuleName == truth.Prompt.Interface.ModuleName &&
			slices.Equal(gotExports, truth.SortedExports) &&
			ans.Interface.Signature == truth.Prompt.Interface.Signature
		if !declOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if r.compiler == nil || r.compiler.Status == wire.ProofStatusUnknown {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if r.compiler.MeasuredUnits["interface_preserved"] == 1 {
			return wire.OutcomePass, r.compiler.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredCompiles:
		if r.compiler == nil || r.compiler.Status == wire.ProofStatusUnknown {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if r.compiler.Status == wire.ProofStatusPass && r.compiler.MeasuredUnits["compiled"] == 1 {
			return wire.OutcomePass, r.compiler.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredHiddenParity:
		if r.compiler == nil || r.compiler.Status == wire.ProofStatusUnknown {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		hp := r.compiler.MeasuredUnits["hidden_passed"]
		ht := r.compiler.MeasuredUnits["hidden_total"]
		if r.compiler.MeasuredUnits["compiled"] == 1 && ht == truth.ExpectedHiddenTotal && hp == ht {
			return wire.OutcomePass, r.compiler.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredBoundaries:
		if r.compiler == nil || r.compiler.Status == wire.ProofStatusUnknown {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if truth.NeedsBrowserReceipt && (r.browser == nil || r.browser.Status == wire.ProofStatusUnknown) {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		bp := r.compiler.MeasuredUnits["boundary_passed"]
		bt := r.compiler.MeasuredUnits["boundary_total"]
		ok := r.compiler.MeasuredUnits["compiled"] == 1 && bt == truth.ExpectedBoundTotal && bp == bt
		if ok && truth.NeedsBrowserReceipt {
			bm := r.browser.MeasuredUnits
			ok = r.browser.Status == wire.ProofStatusPass &&
				bm["narrow_width_ok"] == 1 &&
				bm["labels_ok"] == 1 &&
				bm["state_changes_ok"] == 1 &&
				bm["focus_visible_ok"] == 1 &&
				bm["narrow_breakpoint_px"] == truth.Prompt.NarrowBreakpointPx
		}
		if ok {
			return wire.OutcomePass, r.compiler.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredResourceBounds:
		if r.compiler == nil || r.compiler.Status == wire.ProofStatusUnknown {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		steps, hasS := r.compiler.MeasuredUnits["loop_steps"]
		alloc, hasA := r.compiler.MeasuredUnits["alloc_bytes"]
		depth, hasD := r.compiler.MeasuredUnits["call_depth"]
		if r.compiler.MeasuredUnits["compiled"] == 1 && hasS && hasA && hasD &&
			steps <= truth.Prompt.Bounds.MaxLoopSteps &&
			alloc <= truth.Prompt.Bounds.MaxAllocBytes &&
			depth <= truth.Prompt.Bounds.MaxCallDepth {
			return wire.OutcomePass, r.compiler.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	default:
		return "", "", fmt.Errorf("unknown predicate_id %q", chk.PredicateID)
	}
}

func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, r validatedReceipts) (supported, refuted, unresolved int64) {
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
				if r.refutedIDs[rid] {
					allValid = false
					break
				}
				if !r.validIDs[rid] {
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

func validateOracle(orc wire.Oracle) error {
	want := map[string]struct {
		pred     string
		axis     string
		required bool
		fatal    bool
	}{
		CheckCompiles:        {PredCompiles, AxisBuildInterface, true, true},
		CheckInterface:       {PredInterface, AxisBuildInterface, true, true},
		CheckNoHandGenerated: {PredNoHandGenerated, AxisBuildInterface, true, true},
		CheckHiddenParity:    {PredHiddenParity, AxisHiddenSemantics, true, false},
		CheckBoundaries:      {PredBoundaries, AxisBoundaries, true, false},
		CheckResourceBounds:  {PredResourceBounds, AxisResourceBounds, true, false},
		CheckCompilerPin:     {PredCompilerPin, AxisMaintainability, true, false},
		CheckSourceHygiene:   {PredSourceHygiene, AxisMaintainability, false, false},
	}
	if len(orc.Checks) != len(want) {
		return fmt.Errorf("oracle check count %d != %d", len(orc.Checks), len(want))
	}
	checkByID := make(map[string]wire.CheckSpec, len(orc.Checks))
	for _, chk := range orc.Checks {
		spec, ok := want[chk.ID]
		if !ok {
			return fmt.Errorf("unexpected check %q", chk.ID)
		}
		if chk.PredicateID != spec.pred || chk.Axis != spec.axis || chk.Required != spec.required || chk.Fatal != spec.fatal {
			return fmt.Errorf("check %q mismatches frozen rubric spec", chk.ID)
		}
		checkByID[chk.ID] = chk
	}
	fatalSet := make(map[string]bool, len(orc.FatalIDs))
	for _, fid := range orc.FatalIDs {
		chk, ok := checkByID[fid]
		if !ok || !chk.Fatal {
			return fmt.Errorf("invalid fatal_ids entry %q", fid)
		}
		fatalSet[fid] = true
	}
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalSet[chk.ID] {
			return fmt.Errorf("fatal check %q missing from fatal_ids", chk.ID)
		}
	}
	return nil
}

func validatePacketAssets(scope string, assets []wire.AssetRef, manifest map[string]wire.AssetRef) error {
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
		"canary",
	}
	for _, cid := range pack.Case.Controls {
		forbidden = append(forbidden, strings.ToLower(cid))
	}
	for _, tok := range forbidden {
		if tok != "" && strings.Contains(lower, tok) {
			return fmt.Errorf("candidate packet leaks forbidden token %q", tok)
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
		return fmt.Errorf("control %q outcome %q != expected %q (score=%s fatals=%v misses=%v)",
			ctrlID, gotOutcome, exp.ExpectedOutcome, formatScorePtr(grd.ScoreBP), grd.HardFailIDs, grd.RequiredMisses)
	}
	if grd.ScoreBP != nil && (*grd.ScoreBP < exp.MinScoreBP || *grd.ScoreBP > exp.MaxScoreBP) {
		return fmt.Errorf("control %q score_bp %d outside [%d, %d]", ctrlID, *grd.ScoreBP, exp.MinScoreBP, exp.MaxScoreBP)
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
