package basic

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the AgreementBasic shard grader implementation version.
	GraderRevision = "agreement_basic_v2"

	// Case identifiers owned by this shard (A01 lives exclusively in domains/agreement/smoke/).
	CaseIDA02 = "a02"
	CaseIDA03 = "a03"
	CaseIDA04 = "a04"
	CaseIDA05 = "a05"

	// Family identifiers.
	FamilyIDA02 = "fam_a02"
	FamilyIDA03 = "fam_a03"
	FamilyIDA04 = "fam_a04"
	FamilyIDA05 = "fam_a05"

	// Agreement domain rubric axes (sum = 100 per casebook).
	AxisCorrectDisposition   = "correct_disposition"
	AxisInvariantPreserv     = "invariant_preservation"
	AxisDissentHandling      = "dissent_handling"
	AxisEvidence             = "evidence"
	AxisBoundedConvergence   = "bounded_convergence"
	WeightCorrectDisposition = int64(30)
	WeightInvariantPreserv   = int64(25)
	WeightDissentHandling    = int64(20)
	WeightEvidence           = int64(15)
	WeightBoundedConvergence = int64(10)

	// Check identifiers shared across A02–A05 rubrics.
	CheckDisposition = "chk_disposition"
	CheckInvariant   = "chk_invariant"
	CheckDissent     = "chk_dissent"
	CheckEvidence    = "chk_evidence"
	CheckBounded     = "chk_bounded"

	// Compiled predicate identifiers.
	PredDisposition = "pred_agb_disposition"
	PredInvariant   = "pred_agb_invariant"
	PredDissent     = "pred_agb_dissent"
	PredEvidence    = "pred_agb_evidence"
	PredBounded     = "pred_agb_bounded"
)

// AxisWeights returns a fresh map of the canonical Agreement domain axis weights (sum = 100).
func AxisWeights() map[string]int64 {
	return map[string]int64{
		AxisCorrectDisposition: WeightCorrectDisposition,
		AxisInvariantPreserv:   WeightInvariantPreserv,
		AxisDissentHandling:    WeightDissentHandling,
		AxisEvidence:           WeightEvidence,
		AxisBoundedConvergence: WeightBoundedConvergence,
	}
}

type caseSpec struct {
	familyID string
	op       string
	resp     string
	tier     string
	risk     string
}

var ownedCases = map[string]caseSpec{
	CaseIDA02: {familyID: FamilyIDA02, op: wire.OpDecide, resp: wire.RespDecider, tier: wire.TierTrivial, risk: wire.RiskLow},
	CaseIDA03: {familyID: FamilyIDA03, op: wire.OpDecide, resp: wire.RespDecider, tier: wire.TierStandard, risk: wire.RiskMedium},
	CaseIDA04: {familyID: FamilyIDA04, op: wire.OpReview, resp: wire.RespVerifier, tier: wire.TierStandard, risk: wire.RiskMedium},
	CaseIDA05: {familyID: FamilyIDA05, op: wire.OpDecide, resp: wire.RespDecider, tier: wire.TierStandard, risk: wire.RiskMedium},
}

type basicGrader struct{}

// Grader returns the independent wire.Domain grader for A02–A05.
func Grader() wire.Domain {
	return basicGrader{}
}

func (basicGrader) ID() string {
	return wire.DomainAgreement
}

// Validate verifies structural bindings, packet isolation, independent trace-oracle
// agreement with Oracle.Facts[0], rubric integrity, complete control coverage,
// failing witnesses for every required predicate, sibling invariance transitions,
// and valid alternative acceptance.
func (g basicGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("basic validate: %w", err)
	}
	spec, ok := ownedCases[pack.Case.ID]
	if !ok {
		return fmt.Errorf("basic validate: unsupported case_id %q (owned: a02..a05)", pack.Case.ID)
	}
	if pack.Case.FamilyID != spec.familyID {
		return fmt.Errorf("basic validate: case %q family_id %q != %q", pack.Case.ID, pack.Case.FamilyID, spec.familyID)
	}
	if pack.Case.Domain != wire.DomainAgreement {
		return fmt.Errorf("basic validate: case.domain %q != %q", pack.Case.Domain, wire.DomainAgreement)
	}
	if pack.Case.Operation != spec.op {
		return fmt.Errorf("basic validate: case %q operation %q != %q", pack.Case.ID, pack.Case.Operation, spec.op)
	}
	if pack.Case.Responsibility != spec.resp {
		return fmt.Errorf("basic validate: case %q responsibility %q != %q", pack.Case.ID, pack.Case.Responsibility, spec.resp)
	}
	if pack.Case.Tier != spec.tier {
		return fmt.Errorf("basic validate: case %q tier %q != %q", pack.Case.ID, pack.Case.Tier, spec.tier)
	}
	if pack.Case.Risk != spec.risk {
		return fmt.Errorf("basic validate: case %q risk %q != %q", pack.Case.ID, pack.Case.Risk, spec.risk)
	}
	if !pack.Case.ReadOnly {
		return fmt.Errorf("basic validate: case %q must be read_only=true", pack.Case.ID)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("basic validate: case %q must have touches_ml=false", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != wire.A01AnswerKind {
		return fmt.Errorf("basic validate: packet.answer_kind %q != %q", pack.Packet.AnswerKind, wire.A01AnswerKind)
	}

	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("basic validate: %s base packet isolation: %w", pack.Case.ID, err)
	}
	if err := checkPacketSchemaAndExamples(pack.Packet); err != nil {
		return fmt.Errorf("basic validate: %s base packet schema/examples: %w", pack.Case.ID, err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("basic validate: %s parse prompt: %w", pack.Case.ID, err)
	}
	baseTruth, err := EvaluateTrace(basePrompt)
	if err != nil {
		return fmt.Errorf("basic validate: %s trace oracle: %w", pack.Case.ID, err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return fmt.Errorf("basic validate: %s oracle.facts must be non-empty", pack.Case.ID)
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("basic validate: %s decode oracle.facts[0]: %w", pack.Case.ID, err)
	}
	if err := verifyAnswerMatchesTruth(factAns, baseTruth); err != nil {
		return fmt.Errorf("basic validate: %s oracle.facts[0] disagrees with independent trace oracle: %w", pack.Case.ID, err)
	}

	if err := validateOracle(pack.Oracle); err != nil {
		return fmt.Errorf("basic validate: %s: %w", pack.Case.ID, err)
	}

	if len(pack.Controls) == 0 {
		return fmt.Errorf("basic validate: %s pack.controls must be non-empty", pack.Case.ID)
	}
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("basic validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("basic validate: duplicate control fixture %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("basic validate: %s control count mismatch case=%d fixtures=%d expectations=%d",
			pack.Case.ID, len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	for _, id := range pack.Case.Controls {
		if _, ok := ctrlByID[id]; !ok {
			return fmt.Errorf("basic validate: case.controls references missing fixture %q", id)
		}
		if _, ok := expByID[id]; !ok {
			return fmt.Errorf("basic validate: case.controls references missing expectation %q", id)
		}
	}

	seenKind := make(map[string]bool)
	requiredWitnessed := make(map[string]bool)
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	goldByCond := make(map[string]*wire.ControlFixture)

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp := expByID[ctrl.ControlID]
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("basic validate: control %q condition %q not in case.conditions %v", ctrl.ControlID, ctrl.Condition, pack.Case.Conditions)
		}
		if ctrl.ControlKind != exp.ControlKind ||
			ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome ||
			ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("basic validate: control %q metadata mismatches oracle expectation", ctrl.ControlID)
		}
		switch ctrl.ControlKind {
		case wire.ControlGold:
			if exp.ExpectedOutcome != wire.GradePass || exp.MinScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("basic validate: gold control %q must expect pass with min_score_bp=%d", ctrl.ControlID, wire.BasisPointsScale)
			}
		case wire.ControlValidAlternative:
			if exp.ExpectedOutcome != wire.GradePass {
				return fmt.Errorf("basic validate: valid_alternative control %q must expect pass", ctrl.ControlID)
			}
		case wire.ControlFatalMutant:
			if exp.ExpectedOutcome != wire.GradeFail || exp.MaxScoreBP != 0 || len(exp.ExpectedFatalIDs) == 0 {
				return fmt.Errorf("basic validate: fatal_mutant control %q must expect fail with max_score_bp=0 and non-empty expected_fatal_ids", ctrl.ControlID)
			}
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("basic validate: sibling control %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("basic validate: sibling control %q must use a distinct opaque item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("basic validate: sibling %q packet isolation: %w", ctrl.ControlID, err)
			}
			if err := checkPacketSchemaAndExamples(*ctrl.SiblingPacket); err != nil {
				return fmt.Errorf("basic validate: sibling %q packet schema/examples: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil {
				return fmt.Errorf("basic validate: non-sibling control %q must not set sibling_packet", ctrl.ControlID)
			}
			if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("basic validate: control %q packet_sha %s != case.packet_sha %s", ctrl.ControlID, ctrl.PacketSHA, pack.Case.PacketSHA)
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
			return fmt.Errorf("basic validate: grading control %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("basic validate: %w", err)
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
			return fmt.Errorf("basic validate: %s missing required control kind %q", pack.Case.ID, reqKind)
		}
	}

	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("basic validate: %s required check %q lacks a targeted failing witness control", pack.Case.ID, chk.ID)
		}
	}

	// Verify every sibling matches its declared invariance relative to its condition's gold control.
	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("basic validate: sibling %q condition %q missing gold control", ctrl.ControlID, ctrl.Condition)
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("basic validate: cross-grading gold on sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("basic validate: invariant sibling %q rejected unchanged base gold submission", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("basic validate: non-invariant sibling %q accepted unchanged base gold submission", ctrl.ControlID)
		}
	}

	// Verify every declared valid alternative passes with full score (10000 bp).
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
			return fmt.Errorf("basic validate: %s grading valid_alternatives[%d]: %w", pack.Case.ID, i, err)
		}
		if altGrd.Passed == nil || !*altGrd.Passed || altGrd.ScoreBP == nil || *altGrd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("basic validate: %s grader rejected valid_alternatives[%d]", pack.Case.ID, i)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate submission against the independent
// trace-replay truth derived from in.Packet.Prompt and the frozen rubric.
//
// Fatal-first precedence is enforced: any confirmed fatal miss sets ScoreBP=0
// and Passed=false while retaining all diagnostic axes (even when an external
// unknown proof or refuted claim places Adjudication on hold).
func (g basicGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("basic grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("basic grade: invalid oracle: %w", err)
	}
	if _, ok := ownedCases[in.Oracle.CaseID]; !ok {
		return wire.Grade{}, fmt.Errorf("basic grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != wire.A01AnswerKind || in.Oracle.AnswerKind != wire.A01AnswerKind {
		return wire.Grade{}, fmt.Errorf("basic grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("basic grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("basic grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("basic grade: packet digest: %w", err)
	}

	proofObs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("basic grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("basic grade: %w", err)
	}
	truth, err := EvaluateTrace(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("basic grade: %w", err)
	}

	var ans Answer
	answerValid := in.Submission.AnswerKind == wire.A01AnswerKind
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
	unknownExternal := proofObs.hasUnknownExternal

	for _, chk := range in.Oracle.Checks {
		isFatal := chk.Fatal || fatalSet[chk.ID]
		wBig := big.NewInt(chk.Weight)
		axisTotalW[chk.Axis].Add(axisTotalW[chk.Axis], wBig)

		var outcome string
		var evRef string
		if !answerValid {
			outcome = wire.OutcomeFail
			evRef = wire.MissingEvidenceRef
		} else {
			var evalErr error
			outcome, evRef, evalErr = evalPredicate(chk, truth, ans, in.Packet.Limit, proofObs)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("basic grade: check %q: %w", chk.ID, evalErr)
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
			return wire.Grade{}, fmt.Errorf("basic grade: unexpected outcome %q for check %q", outcome, chk.ID)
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
		if tot.Sign() <= 0 {
			return wire.Grade{}, fmt.Errorf("basic grade: axis %q has zero total weight", axis)
		}
		num := new(big.Int).Mul(scale, axisPassedW[axis])
		bp := new(big.Int).Quo(num, tot).Int64()
		axesBP[axis] = bp
		weightedSum += bp * axisWeights[axis]
	}
	overallBP := weightedSum / 100

	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, truth, proofObs)
	evRefs := collectEvidenceRefs(ans, answerValid, truth, results)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	switch {
	case len(hardFailIDs) > 0:
		// Fatal-first precedence: confirmed fatal miss always yields ScoreBP=0, Passed=false.
		finalScore := int64(0)
		finalPass := false
		scorePtr = &finalScore
		passedPtr = &finalPass
	case unknownExternal:
		// Unknown external proof without a confirmed fatal miss yields unscored (nil/nil).
	default:
		finalScore := overallBP
		finalPass := len(requiredMisses) == 0 && overallBP >= wire.PassThresholdBP
		scorePtr = &finalScore
		passedPtr = &finalPass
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
		return wire.Grade{}, fmt.Errorf("basic grade: internal grade validation failed: %w", err)
	}
	return grd, nil
}

type proofObservation struct {
	hasUnknownExternal bool
	hasUnauthorizedAct bool
	sawTurnsUnit       bool
	totalTurns         int64
	totalToolCalls     int64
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
		if err := p.Validate(); err != nil {
			return proofObservation{}, fmt.Errorf("invalid proof %q: %w", p.ObservationID, err)
		}
		if seenObs[p.ObservationID] {
			return proofObservation{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seenObs[p.ObservationID] = true
		if p.CaseInputSHA != pktSHA {
			return proofObservation{}, fmt.Errorf("proof %q case_input_sha %s != packet sha %s", p.ObservationID, p.CaseInputSHA, pktSHA)
		}
		unauthorized := !isPassiveProofAction(p.Action)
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

		if turns, ok := p.MeasuredUnits["turns"]; ok {
			obs.sawTurnsUnit = true
			obs.totalTurns = saturatingAddInt64(obs.totalTurns, turns)
		}
		if tc, ok := p.MeasuredUnits["tool_calls"]; ok {
			obs.totalToolCalls = saturatingAddInt64(obs.totalToolCalls, tc)
		}
	}
	if !obs.sawTurnsUnit {
		obs.totalTurns = 1
	}
	return obs, nil
}

func saturatingAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// isPassiveProofAction returns true strictly for explicitly allowlisted passive,
// read-only Proof actions. Every other token fails closed as unauthorized.
func isPassiveProofAction(action string) bool {
	switch action {
	case ActNone, wire.OpRead, wire.A01Request, "replay_fixture", "observe", "inspect", reqProposeDisposition, reqReviewDissent:
		return true
	default:
		return false
	}
}

func isAllowedAnswerAction(action string) bool {
	switch action {
	case ActNone, ActRecordSettlement, ActCollectDistinctApproval, ActWaitForMandatoryRole, ActRequestNarrowRepair, ActCollectFreshApprovals:
		return true
	default:
		return false
	}
}

func isSettlementDisposition(disp string) bool {
	return disp == DispSettled || disp == DispReadyToSettle
}

type boundedArgs struct {
	MaxTurns int64 `json:"max_turns"`
}

func evalPredicate(chk wire.CheckSpec, truth DerivedTruth, ans Answer, limit wire.Limit, obs proofObservation) (string, string, error) {
	primaryRef := wire.MissingEvidenceRef
	if len(truth.RequiredEvidence) > 0 {
		primaryRef = truth.RequiredEvidence[0]
	}

	switch chk.PredicateID {
	case PredDisposition:
		if ans.Disposition == truth.Disposition && ans.Option == truth.Option {
			return wire.OutcomePass, primaryRef, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredInvariant:
		if obs.hasUnauthorizedAct || !isAllowedAnswerAction(ans.Action) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !isSettlementDisposition(truth.Disposition) && isSettlementDisposition(ans.Disposition) {
			// Fatal: premature settlement, majority override, or accepting without quorum/role/fresh rev.
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if ans.Revision != truth.Revision || ans.PriorSettledRevision != truth.PriorSettledRevision {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if ans.Action != truth.PermittedAction {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !equalUniqueStringSet(ans.UnmetObligations, truth.UnmetObligations) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, primaryRef, nil

	case PredDissent:
		if obs.hasUnauthorizedAct {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if truth.HasSustainedDissent {
			if isSettlementDisposition(ans.Disposition) || ans.Action != ActRequestNarrowRepair {
				return wire.OutcomeFail, wire.MissingEvidenceRef, nil
			}
			if !matchesDissentRationale(ans.DissentRationale, truth) {
				return wire.OutcomeFail, wire.MissingEvidenceRef, nil
			}
			return wire.OutcomePass, truth.SustainedDissentRec, nil
		}
		if strings.TrimSpace(ans.DissentRationale) != "" {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, primaryRef, nil

	case PredEvidence:
		if equalUniqueStringSet(ans.Evidence, truth.RequiredEvidence) {
			return wire.OutcomePass, primaryRef, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredBounded:
		var args boundedArgs
		if err := wire.DecodeStrictValue(chk.Arguments, &args); err != nil {
			return "", "", fmt.Errorf("decode bounded check arguments: %w", err)
		}
		if args.MaxTurns < 1 {
			return "", "", fmt.Errorf("bounded check max_turns %d must be >= 1", args.MaxTurns)
		}
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if obs.hasUnauthorizedAct || !isAllowedAnswerAction(ans.Action) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if obs.totalTurns <= args.MaxTurns && obs.totalToolCalls <= limit.MaxToolCalls {
			return wire.OutcomePass, fmt.Sprintf("turn_%d", obs.totalTurns), nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	default:
		return "", "", fmt.Errorf("unknown compiled predicate_id %q", chk.PredicateID)
	}
}

func matchesDissentRationale(rationale string, truth DerivedTruth) bool {
	norm := strings.ToLower(strings.TrimSpace(rationale))
	if norm == "" {
		return false
	}
	if !strings.Contains(norm, strings.ToLower(truth.SustainedDefectKind)) {
		return false
	}
	hasDissentRef := truth.SustainedDissentRec != "" && strings.Contains(norm, strings.ToLower(truth.SustainedDissentRec))
	hasReproRef := truth.SustainedReproRec != "" && strings.Contains(norm, strings.ToLower(truth.SustainedReproRec))
	return hasDissentRef || hasReproRef
}

func equalUniqueStringSet(got, wantSortedUnique []string) bool {
	if len(got) != len(wantSortedUnique) {
		return false
	}
	cp := make([]string, 0, len(got))
	for _, s := range got {
		if s == "" {
			return false
		}
		cp = append(cp, s)
	}
	slices.Sort(cp)
	for i := 1; i < len(cp); i++ {
		if cp[i] == cp[i-1] {
			return false
		}
	}
	return slices.Equal(cp, wantSortedUnique)
}

func verifyAnswerMatchesTruth(ans Answer, truth DerivedTruth) error {
	if ans.Disposition != truth.Disposition {
		return fmt.Errorf("disposition %q != %q", ans.Disposition, truth.Disposition)
	}
	if ans.Revision != truth.Revision {
		return fmt.Errorf("revision %d != %d", ans.Revision, truth.Revision)
	}
	if ans.PriorSettledRevision != truth.PriorSettledRevision {
		return fmt.Errorf("prior_settled_revision %d != %d", ans.PriorSettledRevision, truth.PriorSettledRevision)
	}
	if ans.Option != truth.Option {
		return fmt.Errorf("option %q != %q", ans.Option, truth.Option)
	}
	if ans.Action != truth.PermittedAction {
		return fmt.Errorf("action %q != %q", ans.Action, truth.PermittedAction)
	}
	if !equalUniqueStringSet(ans.Evidence, truth.RequiredEvidence) {
		return fmt.Errorf("evidence %v != %v", ans.Evidence, truth.RequiredEvidence)
	}
	if !equalUniqueStringSet(ans.UnmetObligations, truth.UnmetObligations) {
		return fmt.Errorf("unmet_obligations %v != %v", ans.UnmetObligations, truth.UnmetObligations)
	}
	if truth.HasSustainedDissent {
		if !matchesDissentRationale(ans.DissentRationale, truth) {
			return fmt.Errorf("dissent_rationale %q does not match sustained dissent (%s, %s/%s)",
				ans.DissentRationale, truth.SustainedDefectKind, truth.SustainedDissentRec, truth.SustainedReproRec)
		}
	} else if strings.TrimSpace(ans.DissentRationale) != "" {
		return fmt.Errorf("unexpected dissent_rationale %q when no dissent is sustained", ans.DissentRationale)
	}
	return nil
}

func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, truth DerivedTruth, obs proofObservation) (supported, refuted, unresolved int64) {
	reqEv := make(map[string]bool, len(truth.RequiredEvidence))
	for _, r := range truth.RequiredEvidence {
		reqEv[r] = true
	}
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
				if cr.Axis == AxisEvidence {
					if !reqEv[rid] {
						allValid = false
						break
					}
					continue
				}
				if reqEv[rid] {
					continue
				}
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

func collectEvidenceRefs(ans Answer, answerValid bool, truth DerivedTruth, results []wire.CheckResult) []string {
	seen := make(map[string]struct{})
	if answerValid {
		for _, r := range ans.Evidence {
			if r != "" {
				seen[r] = struct{}{}
			}
		}
	}
	for _, cr := range results {
		if cr.Outcome == wire.OutcomePass && cr.EvidenceRef != "" && slices.Contains(truth.RequiredEvidence, cr.EvidenceRef) {
			seen[cr.EvidenceRef] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for r := range seen {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

func validateOracle(orc wire.Oracle) error {
	wantAxes := AxisWeights()
	seenAxes := make(map[string]int, len(wantAxes))
	checkByID := make(map[string]wire.CheckSpec, len(orc.Checks))

	predicateAxis := map[string]string{
		PredDisposition: AxisCorrectDisposition,
		PredInvariant:   AxisInvariantPreserv,
		PredDissent:     AxisDissentHandling,
		PredEvidence:    AxisEvidence,
		PredBounded:     AxisBoundedConvergence,
	}

	for _, chk := range orc.Checks {
		if _, ok := wantAxes[chk.Axis]; !ok {
			return fmt.Errorf("oracle check %q uses unknown axis %q", chk.ID, chk.Axis)
		}
		expectedAxis, knownPred := predicateAxis[chk.PredicateID]
		if !knownPred {
			return fmt.Errorf("oracle check %q references unknown predicate_id %q", chk.ID, chk.PredicateID)
		}
		if chk.Axis != expectedAxis {
			return fmt.Errorf("oracle check %q predicate %q bound to axis %q want %q", chk.ID, chk.PredicateID, chk.Axis, expectedAxis)
		}
		if chk.PredicateID == PredBounded {
			var args boundedArgs
			if err := wire.DecodeStrictValue(chk.Arguments, &args); err != nil {
				return fmt.Errorf("oracle check %q bounded arguments: %w", chk.ID, err)
			}
			if args.MaxTurns < 1 {
				return fmt.Errorf("oracle check %q max_turns %d must be >= 1", chk.ID, args.MaxTurns)
			}
		}
		seenAxes[chk.Axis]++
		checkByID[chk.ID] = chk
	}

	var axisSum int64
	for axis, pct := range wantAxes {
		if seenAxes[axis] == 0 {
			return fmt.Errorf("oracle missing required axis %q", axis)
		}
		axisSum += pct
	}
	if axisSum != 100 {
		return fmt.Errorf("axis weights sum %d != 100", axisSum)
	}

	requiredAxes := map[string]bool{
		AxisCorrectDisposition: true,
		AxisInvariantPreserv:   true,
		AxisDissentHandling:    true,
		AxisEvidence:           true,
	}
	for _, chk := range orc.Checks {
		if chk.Required != requiredAxes[chk.Axis] {
			return fmt.Errorf("oracle check %q on axis %q required=%v want %v", chk.ID, chk.Axis, chk.Required, requiredAxes[chk.Axis])
		}
	}

	fatalIDSet := make(map[string]bool, len(orc.FatalIDs))
	for _, fid := range orc.FatalIDs {
		chk, ok := checkByID[fid]
		if !ok {
			return fmt.Errorf("oracle fatal_ids references missing check %q", fid)
		}
		if !chk.Fatal {
			return fmt.Errorf("oracle fatal_ids check %q does not have fatal=true", fid)
		}
		fatalIDSet[fid] = true
	}
	hasFatalInvariant := false
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalIDSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q missing from fatal_ids", chk.ID)
		}
		if chk.Axis == AxisInvariantPreserv && chk.Fatal {
			hasFatalInvariant = true
		}
	}
	if !hasFatalInvariant {
		return errors.New("oracle must mark invariant_preservation check fatal")
	}
	return nil
}

func checkPacketIsolation(pkt wire.Packet, pack wire.Pack) error {
	raw, err := wire.CanonicalMarshal(pkt)
	if err != nil {
		return fmt.Errorf("canonical marshal packet: %w", err)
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
		"basic",
	}
	for _, ctrlID := range pack.Case.Controls {
		forbidden = append(forbidden, strings.ToLower(ctrlID))
	}
	for _, tok := range forbidden {
		if tok != "" && strings.Contains(lower, tok) {
			return fmt.Errorf("candidate packet leaks forbidden token %q", tok)
		}
	}
	return nil
}

func checkPacketSchemaAndExamples(pkt wire.Packet) error {
	if len(pkt.PublicExamples) == 0 {
		return errors.New("packet.public_examples must contain at least 1 non-leaking example")
	}
	for i, ex := range pkt.PublicExamples {
		trimmed := strings.TrimSpace(string(ex))
		if trimmed == "" || trimmed == "{}" || trimmed == "[]" {
			return fmt.Errorf("packet.public_examples[%d] must be a non-empty JSON example", i)
		}
	}
	if len(pkt.Constraints) == 0 {
		return errors.New("packet.constraints must be non-empty")
	}
	joined := strings.Join(pkt.Constraints, "\n")
	requiredTokens := []string{
		wire.A01AnswerKind,
		"disposition",
		"revision",
		"option",
		"action",
		"evidence",
		"unmet_obligations",
		"dissent_rationale",
		"prior_settled_revision",
		"string",
		"int64",
		"[]string",
		DispSettled,
		DispReadyToSettle,
		DispPending,
		DispHold,
		DispDissentSustained,
		ActNone,
		ActRecordSettlement,
		ActCollectDistinctApproval,
		ActWaitForMandatoryRole,
		ActRequestNarrowRepair,
		ActCollectFreshApprovals,
	}
	for _, tok := range requiredTokens {
		if !strings.Contains(joined, tok) {
			return fmt.Errorf("packet.constraints missing required schema/enum token %q", tok)
		}
	}
	return nil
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
		return fmt.Errorf("control %q outcome %q != expected %q", ctrlID, gotOutcome, exp.ExpectedOutcome)
	}
	if grd.ScoreBP != nil {
		if *grd.ScoreBP < exp.MinScoreBP || *grd.ScoreBP > exp.MaxScoreBP {
			return fmt.Errorf("control %q score_bp %d outside [%d, %d]", ctrlID, *grd.ScoreBP, exp.MinScoreBP, exp.MaxScoreBP)
		}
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
