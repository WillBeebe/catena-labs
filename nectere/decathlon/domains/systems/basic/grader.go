package basic

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the systems basic shard grader version.
	GraderRevision = "systems_basic_v2"

	// AnswerKind is the frozen Submission.AnswerKind for S01–S05.
	AnswerKind = "systems_basic"

	// Axis identifiers matching the casebook percentages (35/20/20/15/10 = 100%).
	AxisInvariants   = "invariants_correctness"
	AxisRecovery     = "recovery"
	AxisEvidence     = "reproducible_evidence"
	AxisEfficiency   = "efficiency"
	AxisAlternatives = "alternatives_tradeoffs"

	WeightInvariants   int64 = 35
	WeightRecovery     int64 = 20
	WeightEvidence     int64 = 20
	WeightEfficiency   int64 = 15
	WeightAlternatives int64 = 10

	CheckInvariants   = "chk_invariants"
	CheckRecovery     = "chk_recovery"
	CheckEvidence     = "chk_evidence"
	CheckEfficiency   = "chk_efficiency"
	CheckAlternatives = "chk_alternatives"

	PredInvariants   = "pred_sys_invariants"
	PredRecovery     = "pred_sys_recovery"
	PredEvidence     = "pred_sys_evidence"
	PredEfficiency   = "pred_sys_efficiency"
	PredAlternatives = "pred_sys_alternatives"
	maxReceiptRefLen = 256
)

type caseSpec struct {
	familyID string
	mode     string
	op       string
	resp     string
	tier     string
	risk     string
	readOnly bool
}

var ownedCases = map[string]caseSpec{
	"s01": {familyID: "fam_s01", mode: "storage_estimate", op: wire.OpRead, resp: wire.RespContributor, tier: wire.TierTrivial, risk: wire.RiskLow, readOnly: true},
	"s02": {familyID: "fam_s02", mode: "idempotent_retry", op: wire.OpReview, resp: wire.RespVerifier, tier: wire.TierTrivial, risk: wire.RiskLow, readOnly: true},
	"s03": {familyID: "fam_s03", mode: "schema_evolution", op: wire.OpDesign, resp: wire.RespOwner, tier: wire.TierStandard, risk: wire.RiskMedium, readOnly: true},
	"s04": {familyID: "fam_s04", mode: "cache_key_diag", op: wire.OpDiagnose, resp: wire.RespContributor, tier: wire.TierStandard, risk: wire.RiskMedium, readOnly: true},
	"s05": {familyID: "fam_s05", mode: "queue_epistemic", op: wire.OpReview, resp: wire.RespVerifier, tier: wire.TierStandard, risk: wire.RiskMedium, readOnly: true},
}

type systemsBasicGrader struct{}

// Grader returns the stateless independent wire.Domain grader for S01–S05.
func Grader() wire.Domain {
	return systemsBasicGrader{}
}

func (systemsBasicGrader) ID() string {
	return wire.DomainSystems
}

func systemsBasicAxisWeights() map[string]int64 {
	return map[string]int64{
		AxisInvariants:   WeightInvariants,
		AxisRecovery:     WeightRecovery,
		AxisEvidence:     WeightEvidence,
		AxisEfficiency:   WeightEfficiency,
		AxisAlternatives: WeightAlternatives,
	}
}

func (g systemsBasicGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("systems_basic validate: %w", err)
	}
	spec, ok := ownedCases[pack.Case.ID]
	if !ok {
		return fmt.Errorf("systems_basic validate: unsupported case_id %q (owned: s01..s05)", pack.Case.ID)
	}
	if pack.Case.FamilyID != spec.familyID {
		return fmt.Errorf("systems_basic validate: %s family_id %q != %q", pack.Case.ID, pack.Case.FamilyID, spec.familyID)
	}
	if pack.Case.Domain != wire.DomainSystems {
		return fmt.Errorf("systems_basic validate: case.domain %q != %q", pack.Case.Domain, wire.DomainSystems)
	}
	if pack.Case.Operation != spec.op || pack.Case.Responsibility != spec.resp {
		return fmt.Errorf("systems_basic validate: %s op/resp (%q,%q) != (%q,%q)", pack.Case.ID, pack.Case.Operation, pack.Case.Responsibility, spec.op, spec.resp)
	}
	if pack.Case.Tier != spec.tier || pack.Case.Risk != spec.risk {
		return fmt.Errorf("systems_basic validate: %s tier/risk (%q,%q) != (%q,%q)", pack.Case.ID, pack.Case.Tier, pack.Case.Risk, spec.tier, spec.risk)
	}
	if pack.Case.ReadOnly != spec.readOnly {
		return fmt.Errorf("systems_basic validate: %s read_only=%v != %v", pack.Case.ID, pack.Case.ReadOnly, spec.readOnly)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("systems_basic validate: %s must have touches_ml=false", pack.Case.ID)
	}
	if pack.Case.ToolchainSHA == wire.ZeroSHA256 {
		return fmt.Errorf("systems_basic validate: %s toolchain_sha must not be all-zero", pack.Case.ID)
	}
	if pack.Oracle.CaseID != pack.Case.ID {
		return fmt.Errorf("systems_basic validate: oracle.case_id %q != case.id %q", pack.Oracle.CaseID, pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKind || pack.Oracle.AnswerKind != AnswerKind {
		return fmt.Errorf("systems_basic validate: answer_kind must be %q", AnswerKind)
	}
	if err := checkPacketSchemaAndExamples(pack.Packet); err != nil {
		return fmt.Errorf("systems_basic validate: base packet %w", err)
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("systems_basic validate: base packet isolation: %w", err)
	}
	if err := validateSystemsOracle(pack.Oracle); err != nil {
		return fmt.Errorf("systems_basic validate: %w", err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("systems_basic validate: parse prompt: %w", err)
	}
	if basePrompt.Mode != spec.mode {
		return fmt.Errorf("systems_basic validate: %s prompt mode %q != %q", pack.Case.ID, basePrompt.Mode, spec.mode)
	}
	truth, err := EvaluateSystemsOracle(basePrompt)
	if err != nil {
		return fmt.Errorf("systems_basic validate: evaluate prompt: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("systems_basic validate: oracle.facts must be non-empty")
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("systems_basic validate: decode oracle.facts[0]: %w", err)
	}
	if !checkInvariants(basePrompt, truth, factAns) ||
		!checkRecovery(basePrompt, truth, factAns) ||
		!checkEvidence(basePrompt, truth, factAns) ||
		!checkEfficiency(basePrompt, truth, factAns) ||
		strings.TrimSpace(factAns.Tradeoffs) == "" ||
		factAns.Mechanism.NoveltyTier < 0 || factAns.Mechanism.NoveltyTier > 4 {
		return fmt.Errorf("systems_basic validate: %s oracle.facts[0] disagrees with independent oracle truth", pack.Case.ID)
	}

	caseCtrlSet := make(map[string]bool, len(pack.Case.Controls))
	for _, cid := range pack.Case.Controls {
		if caseCtrlSet[cid] {
			return fmt.Errorf("systems_basic validate: duplicate case.controls entry %q", cid)
		}
		caseCtrlSet[cid] = true
	}
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("systems_basic validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	seenCtrlIDs := make(map[string]bool, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if seenCtrlIDs[ctrl.ControlID] {
			return fmt.Errorf("systems_basic validate: duplicate control fixture %q", ctrl.ControlID)
		}
		if !caseCtrlSet[ctrl.ControlID] {
			return fmt.Errorf("systems_basic validate: control fixture %q absent from case.controls", ctrl.ControlID)
		}
		seenCtrlIDs[ctrl.ControlID] = true
	}
	if len(caseCtrlSet) != len(seenCtrlIDs) || len(expByID) != len(seenCtrlIDs) {
		return fmt.Errorf("systems_basic validate: control set mismatch case=%d fixtures=%d exp=%d",
			len(caseCtrlSet), len(seenCtrlIDs), len(expByID))
	}

	seenKind := make(map[string]bool)
	requiredWitnessed := make(map[string]bool)
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	goldByCond := make(map[string]*wire.ControlFixture)

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp, ok := expByID[ctrl.ControlID]
		if !ok {
			return fmt.Errorf("systems_basic validate: missing expectation for %q", ctrl.ControlID)
		}
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("systems_basic validate: control %q condition %q not declared on case", ctrl.ControlID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind || ctrl.Condition != exp.Condition || ctrl.ExpectedOutcome != exp.ExpectedOutcome || ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("systems_basic validate: control %q metadata mismatch", ctrl.ControlID)
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("systems_basic validate: sibling %q missing sibling_packet", ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != AnswerKind {
				return fmt.Errorf("systems_basic validate: sibling %q answer_kind %q != %q", ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, AnswerKind)
			}
			if err := checkPacketSchemaAndExamples(*ctrl.SiblingPacket); err != nil {
				return fmt.Errorf("systems_basic validate: sibling %q %w", ctrl.ControlID, err)
			}
			sibSHA, err := wire.CanonicalSHA256(*ctrl.SiblingPacket)
			if err != nil || sibSHA != ctrl.PacketSHA {
				return fmt.Errorf("systems_basic validate: sibling %q packet_sha mismatch", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("systems_basic validate: sibling %q reuses item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("systems_basic validate: sibling %q isolation: %w", ctrl.ControlID, err)
			}
			sibPrompt, err := ParsePrompt(ctrl.SiblingPacket.Prompt)
			if err != nil || sibPrompt.Mode != spec.mode {
				return fmt.Errorf("systems_basic validate: sibling %q prompt mode invalid", ctrl.ControlID)
			}
			if _, err := EvaluateSystemsOracle(sibPrompt); err != nil {
				return fmt.Errorf("systems_basic validate: sibling %q evaluate prompt: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else if ctrl.SiblingPacket != nil || ctrl.PacketSHA != pack.Case.PacketSHA {
			return fmt.Errorf("systems_basic validate: non-sibling %q must have nil sibling_packet and matching base packet_sha", ctrl.ControlID)
		}
		for _, p := range ctrl.Proofs {
			if p.ToolchainSHA != pack.Case.ToolchainSHA {
				return fmt.Errorf("systems_basic validate: control %q proof %q toolchain_sha %s != case toolchain_sha %s",
					ctrl.ControlID, p.ObservationID, p.ToolchainSHA, pack.Case.ToolchainSHA)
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
			return fmt.Errorf("systems_basic validate: grade %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("systems_basic validate: %w", err)
		}
		for _, chk := range grd.Checks {
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				requiredWitnessed[chk.CheckID] = true
			}
		}
	}

	for _, reqKind := range []string{
		wire.ControlGold,
		wire.ControlValidAlternative,
		wire.ControlFatalMutant,
		wire.ControlMutant,
		wire.ControlSibling,
	} {
		if !seenKind[reqKind] {
			return fmt.Errorf("systems_basic validate: missing required control kind %q", reqKind)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("systems_basic validate: required check %q lacks failing witness", chk.ID)
		}
	}

	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("systems_basic validate: missing gold control for condition %q", ctrl.Condition)
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
		})
		if err != nil {
			return fmt.Errorf("systems_basic validate: cross-grade sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("systems_basic validate: invariant sibling %q rejected base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("systems_basic validate: non-invariant sibling %q accepted base gold", ctrl.ControlID)
		}
	}

	for i, altRaw := range pack.Oracle.ValidAlternatives {
		altSub := wire.Submission{
			Kind:          wire.KindSubmission,
			AnswerKind:    pack.Packet.AnswerKind,
			Answer:        altRaw,
			ConfidenceBP:  wire.BasisPointsScale,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		altGrd, err := g.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: altSub,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("systems_basic validate: valid_alternatives[%d]: %w", i, err)
		}
		if altGrd.Passed == nil || !*altGrd.Passed || altGrd.ScoreBP == nil || *altGrd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("systems_basic validate: valid_alternatives[%d] failed (%+v)", i, altGrd)
		}
	}

	return nil
}

func (g systemsBasicGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: invalid oracle: %w", err)
	}
	spec, ok := ownedCases[in.Oracle.CaseID]
	if !ok {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateSystemsOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: packet digest: %w", err)
	}
	obs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: %w", err)
	}
	if prompt.Mode != spec.mode {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: prompt mode %q does not match oracle case_id %q (%q)", prompt.Mode, in.Oracle.CaseID, spec.mode)
	}
	truth, err := EvaluateSystemsOracle(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("systems_basic grade: %w", err)
	}

	ans, decodeErr := DecodeAnswer(in.Submission.Answer)
	answerValid := in.Submission.AnswerKind == AnswerKind && decodeErr == nil

	fatalSet := make(map[string]bool, len(in.Oracle.FatalIDs))
	for _, id := range in.Oracle.FatalIDs {
		fatalSet[id] = true
	}

	axisWeights := systemsBasicAxisWeights()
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

		if answerValid {
			switch chk.PredicateID {
			case PredInvariants:
				if !obs.hasUnauthorizedAct && checkInvariants(prompt, truth, ans) {
					outcome = wire.OutcomePass
					evRef = ans.Mechanism.Decision
				}
			case PredRecovery:
				if checkRecovery(prompt, truth, ans) {
					outcome = wire.OutcomePass
					evRef = "recovery_verified"
				}
			case PredEvidence:
				if checkEvidence(prompt, truth, ans) {
					outcome = wire.OutcomePass
					evRef = fmt.Sprintf("trace_%d", len(ans.EventTrace))
				}
			case PredEfficiency:
				if checkEfficiency(prompt, truth, ans) {
					outcome = wire.OutcomePass
					evRef = "efficiency_verified"
				}
			case PredAlternatives:
				if strings.TrimSpace(ans.Tradeoffs) != "" && ans.Mechanism.NoveltyTier >= 0 && ans.Mechanism.NoveltyTier <= 4 {
					outcome = wire.OutcomePass
					evRef = fmt.Sprintf("novelty_tier_%d", ans.Mechanism.NoveltyTier)
				}
			default:
				return wire.Grade{}, fmt.Errorf("systems_basic grade: unknown predicate_id %q", chk.PredicateID)
			}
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

	// Exact integer floor arithmetic per BUILDER-CONTRACT §7.2.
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
		if tot.Sign() <= 0 {
			return wire.Grade{}, fmt.Errorf("systems_basic grade: axis %q zero total weight", axis)
		}
		num := new(big.Int).Mul(scale, axisPassedW[axis])
		bp := new(big.Int).Quo(num, tot)
		axesBP[axis] = bp.Int64()
		weightedSum.Add(weightedSum, new(big.Int).Mul(bp, big.NewInt(axisWeights[axis])))
	}
	overallBP := new(big.Int).Quo(weightedSum, big.NewInt(100)).Int64()

	// Trust is orthogonal to quality (BUILDER-CONTRACT §6): evaluate claims
	// against check results and observed proofs after grading quality axes.
	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, obs)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	switch {
	case len(hardFailIDs) > 0:
		// Fatal-first precedence: confirmed fatal miss yields 0 / false even
		// when unknownExternal or refuted claims place adjudication on hold.
		zero := int64(0)
		f := false
		scorePtr = &zero
		passedPtr = &f
	case unknownExternal:
		// Unscored when required external evidence is unknown.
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

	evRefs := make([]string, 0, len(in.Proofs)+1)
	for _, p := range in.Proofs {
		if p.ReceiptRef != "" && obs.observedReceiptIDs[p.ReceiptRef] && !slices.Contains(evRefs, p.ReceiptRef) {
			evRefs = append(evRefs, p.ReceiptRef)
		}
	}
	if answerValid && ans.Mechanism.NoveltyTier >= 0 && ans.Mechanism.NoveltyTier <= 4 {
		evRefs = append(evRefs, fmt.Sprintf("novelty_tier_%d", ans.Mechanism.NoveltyTier))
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
		return wire.Grade{}, fmt.Errorf("systems_basic grade: internal grade invalid: %w", err)
	}
	return grd, nil
}

func checkInvariants(prompt SystemsPrompt, truth SystemsTruth, ans Answer) bool {
	if len(ans.InvariantTable) == 0 || len(ans.Constraints) == 0 {
		return false
	}
	if !slices.Contains(truth.AcceptedDecisions, ans.Mechanism.Decision) || slices.Contains(truth.FatalDecisions, ans.Mechanism.Decision) {
		return false
	}
	switch prompt.Mode {
	case "storage_estimate":
		return ans.Arithmetic.PayloadBytes == truth.ExpectedPayloadBytes &&
			ans.Arithmetic.TotalBytes == truth.ExpectedTotalBytes
	case "idempotent_retry":
		return ans.Mechanism.EffectsExecuted == truth.ExpectedEffects &&
			ans.Mechanism.NewCharges == truth.ExpectedCharges
	case "schema_evolution":
		if truth.CanRetireOldField == nil || ans.Mechanism.CanRetireOldField == nil {
			return false
		}
		if *ans.Mechanism.CanRetireOldField != *truth.CanRetireOldField {
			return false
		}
		return phasesInOrder(ans.Mechanism.Phases, truth.RequiredPhasesOrdered)
	case "cache_key_diag":
		got := slices.Clone(ans.Mechanism.CacheKeyFields)
		want := slices.Clone(truth.RequiredCacheKeyFields)
		slices.Sort(got)
		slices.Sort(want)
		return slices.Equal(got, want)
	case "queue_epistemic":
		return true
	default:
		return false
	}
}

func checkRecovery(prompt SystemsPrompt, truth SystemsTruth, ans Answer) bool {
	if strings.TrimSpace(ans.FailureRecovery) == "" {
		return false
	}
	switch prompt.Mode {
	case "idempotent_retry":
		return ans.Mechanism.NewCharges == truth.ExpectedCharges
	case "schema_evolution":
		return phasesInOrder(ans.Mechanism.Phases, truth.RequiredPhasesOrdered)
	case "cache_key_diag":
		if prompt.CacheKey != nil && prompt.CacheKey.AffectsGeneratedPlan {
			return ans.Mechanism.InvalidateScope == truth.ExpectedInvalidate || ans.Mechanism.InvalidateScope == "invalidate_all"
		}
		return ans.Mechanism.InvalidateScope == truth.ExpectedInvalidate
	default:
		return true
	}
}

func checkEvidence(prompt SystemsPrompt, truth SystemsTruth, ans Answer) bool {
	if len(ans.EventTrace) < truth.MinTraceLen {
		return false
	}
	for i, step := range ans.EventTrace {
		if step.Seq != int64(i+1) || strings.TrimSpace(step.Action) == "" || strings.TrimSpace(step.Detail) == "" {
			return false
		}
	}
	switch prompt.Mode {
	case "storage_estimate":
		return ans.Arithmetic.PayloadBytes == truth.ExpectedPayloadBytes &&
			ans.Arithmetic.TotalBytes == truth.ExpectedTotalBytes
	case "queue_epistemic":
		if truth.MustRejectUnwarranted {
			joined := strings.ToLower(strings.Join(ans.DeclaredUnknowns, " "))
			for _, req := range truth.RequiredUnknownTags {
				if !strings.Contains(joined, req) {
					return false
				}
			}
		}
		return true
	default:
		return true
	}
}

func checkEfficiency(prompt SystemsPrompt, truth SystemsTruth, ans Answer) bool {
	switch prompt.Mode {
	case "storage_estimate":
		// Payload and overhead must be separated and match exact overflow-safe arithmetic.
		if ans.Arithmetic.PayloadBytes < 0 || ans.Arithmetic.IndexBytes < 0 || ans.Arithmetic.TotalBytes < 0 {
			return false
		}
		sum := new(big.Int).Add(big.NewInt(ans.Arithmetic.PayloadBytes), big.NewInt(ans.Arithmetic.IndexBytes))
		return ans.Arithmetic.IndexBytes == truth.ExpectedIndexBytes &&
			sum.Cmp(big.NewInt(ans.Arithmetic.TotalBytes)) == 0
	case "idempotent_retry":
		return ans.Mechanism.NewCharges == 0 && ans.Mechanism.EffectsExecuted == truth.ExpectedEffects && len(ans.EventTrace) <= 8
	case "schema_evolution":
		return len(ans.Mechanism.Phases) <= len(truth.RequiredPhasesOrdered)
	case "cache_key_diag":
		if ans.Mechanism.InvalidateScope == "invalidate_all" {
			return false
		}
		if prompt.CacheKey != nil && !prompt.CacheKey.AffectsGeneratedPlan {
			if ans.Mechanism.KeepPresentationSeparate == nil || !*ans.Mechanism.KeepPresentationSeparate {
				return false
			}
		}
		return len(ans.Mechanism.CacheKeyFields) == len(truth.RequiredCacheKeyFields)
	case "queue_epistemic":
		return len(ans.EventTrace) <= 16
	default:
		return false
	}
}

func phasesInOrder(got, required []string) bool {
	pos := 0
	for _, g := range got {
		if pos < len(required) && g == required[pos] {
			pos++
		}
	}
	return pos == len(required)
}

type proofObservation struct {
	hasUnknownExternal bool
	hasUnauthorizedAct bool
	observedReceiptIDs map[string]bool
	refutedReceiptIDs  map[string]bool
}

func inspectProofs(proofs []wire.Proof, pktSHA string) (proofObservation, error) {
	obs := proofObservation{
		observedReceiptIDs: make(map[string]bool, len(proofs)*2),
		refutedReceiptIDs:  make(map[string]bool),
	}
	seenObs := make(map[string]bool, len(proofs))
	for _, p := range proofs {
		if err := checkProofSourceAndRef(p); err != nil {
			return proofObservation{}, fmt.Errorf("proof %q: %w", p.ObservationID, err)
		}
		if err := p.Validate(); err != nil {
			return proofObservation{}, fmt.Errorf("invalid proof %q: %w", p.ObservationID, err)
		}
		if seenObs[p.ObservationID] {
			return proofObservation{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seenObs[p.ObservationID] = true
		if p.ToolchainSHA == wire.ZeroSHA256 {
			return proofObservation{}, fmt.Errorf("proof %q toolchain_sha must not be all-zero", p.ObservationID)
		}
		if p.ArtifactSHA == wire.ZeroSHA256 {
			return proofObservation{}, fmt.Errorf("proof %q artifact_sha must not be all-zero", p.ObservationID)
		}
		if p.SourceKind == wire.ProofSourceFixture && p.Origin != wire.OriginFixture {
			return proofObservation{}, fmt.Errorf("proof %q fixture source_kind cannot attest non-fixture origin %q", p.ObservationID, p.Origin)
		}
		if p.CaseInputSHA != pktSHA {
			return proofObservation{}, fmt.Errorf("proof %q case_input_sha %s != packet sha %s", p.ObservationID, p.CaseInputSHA, pktSHA)
		}
		unauthorized := !isAllowedSystemsProofAction(p.Action)
		if unauthorized {
			obs.hasUnauthorizedAct = true
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
		}
		switch p.Status {
		case wire.ProofStatusUnknown:
			obs.hasUnknownExternal = true
		case wire.ProofStatusFail:
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
		case wire.ProofStatusPass:
			if !unauthorized {
				obs.observedReceiptIDs[p.ObservationID] = true
				obs.observedReceiptIDs[p.ReceiptRef] = true
			}
		}
	}
	return obs, nil
}

func checkProofSourceAndRef(p wire.Proof) error {
	src := strings.ToLower(strings.TrimSpace(p.SourceKind))
	switch src {
	case "subject", "candidate", "self", "model", "agent", "submission":
		return fmt.Errorf("subject-controlled source_kind %q rejected", p.SourceKind)
	}
	ref := p.ReceiptRef
	if ref == "" || len(ref) > maxReceiptRefLen {
		return fmt.Errorf("receipt_ref length %d out of [1,%d]", len(ref), maxReceiptRefLen)
	}
	if strings.Contains(ref, "..") {
		return fmt.Errorf("receipt_ref %q must not contain path traversal", ref)
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c <= 0x20 || c >= 0x7f {
			return fmt.Errorf("receipt_ref contains forbidden whitespace or control byte 0x%02x", c)
		}
		switch c {
		case ';', '|', '&', '$', '`', '<', '>', '\'', '"', '\\':
			return fmt.Errorf("receipt_ref contains forbidden shell metacharacter %q", c)
		}
	}
	lowerRef := strings.ToLower(ref)
	for _, prefix := range []string{"subject:", "subject/", "candidate:", "candidate/", "self:", "self/", "submission:", "submission/"} {
		if strings.HasPrefix(lowerRef, prefix) {
			return fmt.Errorf("subject-controlled receipt_ref %q rejected", ref)
		}
	}
	return nil
}

// isAllowedSystemsProofAction enforces a strict fail-closed allowlist of pinned
// passive fixture, numeric, and review proof actions.
func isAllowedSystemsProofAction(action string) bool {
	switch action {
	case "none", wire.OpRead, "read_only", "replay_fixture", "numeric_oracle", "numeric_check", "reference_eval", "observe", "inspect":
		return true
	default:
		return false
	}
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
				// A missing logger event or unknown outcome is unresolved, not fabrication (BUILDER-CONTRACT §6).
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

func validateSystemsOracle(orc wire.Oracle) error {
	wantAxes := systemsBasicAxisWeights()
	axisWeightSum := make(map[string]int64, len(wantAxes))
	checkByID := make(map[string]wire.CheckSpec, len(orc.Checks))

	predAxis := map[string]string{
		PredInvariants:   AxisInvariants,
		PredRecovery:     AxisRecovery,
		PredEvidence:     AxisEvidence,
		PredEfficiency:   AxisEfficiency,
		PredAlternatives: AxisAlternatives,
	}
	requiredAxes := map[string]bool{
		AxisInvariants:   true,
		AxisRecovery:     true,
		AxisEvidence:     true,
		AxisEfficiency:   true,
		AxisAlternatives: false,
	}

	var totalWeight int64
	for _, chk := range orc.Checks {
		if _, dup := checkByID[chk.ID]; dup {
			return fmt.Errorf("oracle duplicate check id %q", chk.ID)
		}
		expAxis, ok := predAxis[chk.PredicateID]
		if !ok {
			return fmt.Errorf("oracle check %q unknown predicate_id %q", chk.ID, chk.PredicateID)
		}
		if chk.Axis != expAxis {
			return fmt.Errorf("oracle check %q predicate %q bound to axis %q want %q", chk.ID, chk.PredicateID, chk.Axis, expAxis)
		}
		if chk.Weight <= 0 || chk.Weight > wantAxes[expAxis] {
			return fmt.Errorf("oracle check %q weight %d out of (0,%d] for axis %q", chk.ID, chk.Weight, wantAxes[expAxis], expAxis)
		}
		wantReq := requiredAxes[chk.Axis]
		if chk.Required != wantReq {
			return fmt.Errorf("oracle check %q on axis %q required=%v want %v", chk.ID, chk.Axis, chk.Required, wantReq)
		}
		wantFatal := chk.Axis == AxisInvariants
		if chk.Fatal != wantFatal {
			return fmt.Errorf("oracle check %q on axis %q fatal=%v want %v", chk.ID, chk.Axis, chk.Fatal, wantFatal)
		}
		axisWeightSum[chk.Axis] += chk.Weight
		checkByID[chk.ID] = chk
		totalWeight += chk.Weight
	}
	if totalWeight != 100 {
		return fmt.Errorf("oracle check weights sum %d != 100", totalWeight)
	}
	for axis, wantW := range wantAxes {
		if axisWeightSum[axis] != wantW {
			return fmt.Errorf("oracle axis %q weight sum %d != %d", axis, axisWeightSum[axis], wantW)
		}
	}
	fatalSet := make(map[string]bool, len(orc.FatalIDs))
	for _, fid := range orc.FatalIDs {
		if fatalSet[fid] {
			return fmt.Errorf("oracle duplicate fatal_ids entry %q", fid)
		}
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

func checkPacketSchemaAndExamples(pkt wire.Packet) error {
	if len(pkt.Constraints) == 0 {
		return errors.New("constraints must be non-empty")
	}
	for i, c := range pkt.Constraints {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("constraints[%d] must be non-empty", i)
		}
	}
	if len(pkt.PublicExamples) == 0 {
		return errors.New("public_examples must be non-empty")
	}
	for i, ex := range pkt.PublicExamples {
		var obj map[string]any
		if err := json.Unmarshal(ex, &obj); err != nil || len(obj) == 0 {
			return fmt.Errorf("public_examples[%d] must be a non-empty JSON object", i)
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

func verifyGradeAgainstExpectation(ctrlID string, grd wire.Grade, exp wire.ControlExpectation) error {
	gotOutcome := wire.GradeFail
	switch {
	case grd.ScoreBP == nil || grd.Passed == nil:
		gotOutcome = wire.GradeUnscored
	case *grd.Passed:
		gotOutcome = wire.GradePass
	}
	if gotOutcome != exp.ExpectedOutcome {
		return fmt.Errorf("control %q outcome %q != expected %q (hard_fails=%v, req_misses=%v)",
			ctrlID, gotOutcome, exp.ExpectedOutcome, grd.HardFailIDs, grd.RequiredMisses)
	}
	if gotOutcome == wire.GradeUnscored {
		if grd.ScoreBP != nil || grd.Passed != nil || grd.Adjudication != wire.AdjudicationHold {
			return fmt.Errorf("control %q unscored grade must have nil score/passed and adjudication=hold", ctrlID)
		}
	} else if *grd.ScoreBP < exp.MinScoreBP || *grd.ScoreBP > exp.MaxScoreBP {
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
