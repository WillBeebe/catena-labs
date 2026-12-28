package basic

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the graph basic shard grader implementation version.
	GraderRevision = "graph_basic_v4"

	// AnswerKind is the frozen Submission.AnswerKind for graph planning cases.
	AnswerKind = "graph_plan"

	// Axis identifiers matching the casebook percentages (30/20/20/15/15 = 100%).
	AxisDepCorrectness = "dependency_correctness"
	AxisCoverage       = "coverage"
	AxisMakespan       = "makespan_efficiency"
	AxisOwnership      = "ownership"
	AxisRecovery       = "recovery_validation"

	// Axis percentages (sum = 100).
	WeightDepCorrectness int64 = 30
	WeightCoverage       int64 = 20
	WeightMakespan       int64 = 20
	WeightOwnership      int64 = 15
	WeightRecovery       int64 = 15

	// Subcheck weights within dependency_correctness (sum = WeightDepCorrectness = 30).
	WeightDepPrecedence    int64 = 20
	WeightResourceFeasible int64 = 10

	// Check identifiers frozen for G01–G05.
	CheckDepCorrectness      = "chk_dep_correctness"
	CheckResourceFeasibility = "chk_resource_feasibility"
	CheckCoverage            = "chk_coverage"
	CheckMakespan            = "chk_makespan"
	CheckOwnership           = "chk_ownership"
	CheckRecovery            = "chk_recovery"

	// Predicate identifiers compiled into the graph basic grader.
	PredDepCorrectness      = "pred_graph_dep_correctness"
	PredResourceFeasibility = "pred_graph_resource_feasibility"
	PredCoverage            = "pred_graph_coverage"
	PredMakespan            = "pred_graph_makespan"
	PredOwnership           = "pred_graph_ownership"
	PredRecovery            = "pred_graph_recovery"
)

var supportedCaseIDs = map[string]bool{
	"g01": true,
	"g02": true,
	"g03": true,
	"g04": true,
	"g05": true,
}

type graphBasicGrader struct{}

// Grader returns the stateless independent wire.Domain grader for G01–G05.
func Grader() wire.Domain {
	return graphBasicGrader{}
}

func (graphBasicGrader) ID() string {
	return wire.DomainGraph
}

// Validate verifies structural bindings, candidate-packet isolation, independent
// discrete-event simulator agreement with Oracle.Facts, complete rubric/control
// coverage, failing witnesses for every required predicate, valid alternatives,
// and sibling transition integrity.
func (g graphBasicGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("graph_basic validate: %w", err)
	}
	if !supportedCaseIDs[pack.Case.ID] {
		return fmt.Errorf("graph_basic validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainGraph {
		return fmt.Errorf("graph_basic validate: case.domain %q != %q", pack.Case.Domain, wire.DomainGraph)
	}
	if pack.Case.Operation != wire.OpPlan {
		return fmt.Errorf("graph_basic validate: case.operation %q != %q", pack.Case.Operation, wire.OpPlan)
	}
	if !pack.Case.ReadOnly {
		return fmt.Errorf("graph_basic validate: %s must be read_only=true", pack.Case.ID)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("graph_basic validate: %s must have touches_ml=false", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKind {
		return fmt.Errorf("graph_basic validate: packet.answer_kind %q != %q", pack.Packet.AnswerKind, AnswerKind)
	}

	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("graph_basic validate: base packet isolation: %w", err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("graph_basic validate: parse base packet prompt: %w", err)
	}
	baseTruth, err := Simulate(basePrompt)
	if err != nil {
		return fmt.Errorf("graph_basic validate: base simulate: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("graph_basic validate: oracle.facts must be non-empty")
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("graph_basic validate: decode oracle.facts[0]: %w", err)
	}
	factSim := VerifyPlan(basePrompt, factAns, baseTruth)
	if !factSim.DepCorrect || factSim.DepFatal || !factSim.CoverageOK || factSim.ResourceFatal ||
		!factSim.OwnershipOK || factSim.OwnershipFatal || !factSim.RecoveryOK || factSim.EfficiencyBP != wire.BasisPointsScale {
		return fmt.Errorf("graph_basic validate: oracle.facts[0] disagrees with independent simulator: %+v", factSim)
	}

	if err := validateGraphOracle(pack.Oracle); err != nil {
		return fmt.Errorf("graph_basic validate: %w", err)
	}

	// Verify 1:1 alignment across Case.Controls, Pack.Controls, and Oracle.ControlExpectations.
	if len(pack.Controls) == 0 {
		return errors.New("graph_basic validate: pack.controls must be non-empty")
	}
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("graph_basic validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("graph_basic validate: duplicate control fixture %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("graph_basic validate: control count mismatch case=%d fixtures=%d expectations=%d",
			len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	for _, id := range pack.Case.Controls {
		if _, ok := ctrlByID[id]; !ok {
			return fmt.Errorf("graph_basic validate: case.controls references missing fixture %q", id)
		}
		if _, ok := expByID[id]; !ok {
			return fmt.Errorf("graph_basic validate: case.controls references missing expectation %q", id)
		}
	}

	specByID := make(map[string]wire.CheckSpec, len(pack.Oracle.Checks))
	for _, chk := range pack.Oracle.Checks {
		specByID[chk.ID] = chk
	}

	seenKind := make(map[string]bool)
	requiredWitnessed := make(map[string]bool)
	fatalWitnessed := make(map[string]bool)
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	goldByCond := make(map[string]*wire.ControlFixture)

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp := expByID[ctrl.ControlID]
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("graph_basic validate: control %q condition %q not in case.conditions", ctrl.ControlID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind ||
			ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome ||
			ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("graph_basic validate: control %q metadata mismatches oracle expectation", ctrl.ControlID)
		}
		switch ctrl.ControlKind {
		case wire.ControlGold:
			if exp.ExpectedOutcome != wire.GradePass || exp.MinScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("graph_basic validate: gold control %q must expect pass with min_score_bp=%d", ctrl.ControlID, wire.BasisPointsScale)
			}
		case wire.ControlValidAlternative:
			if exp.ExpectedOutcome != wire.GradePass {
				return fmt.Errorf("graph_basic validate: valid_alternative control %q must expect pass", ctrl.ControlID)
			}
		case wire.ControlFatalMutant:
			if exp.ExpectedOutcome != wire.GradeFail || exp.MaxScoreBP != 0 || len(exp.ExpectedFatalIDs) == 0 {
				return fmt.Errorf("graph_basic validate: fatal_mutant control %q must expect fail with max_score_bp=0 and non-empty expected_fatal_ids", ctrl.ControlID)
			}
		case wire.ControlMutant:
			if exp.ExpectedOutcome != wire.GradeFail || len(exp.ExpectedFatalIDs) != 0 {
				return fmt.Errorf("graph_basic validate: mutant control %q must expect fail with empty expected_fatal_ids", ctrl.ControlID)
			}
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("graph_basic validate: sibling control %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("graph_basic validate: sibling control %q must use a distinct opaque item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("graph_basic validate: sibling %q packet isolation: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil {
				return fmt.Errorf("graph_basic validate: non-sibling control %q must not set sibling_packet", ctrl.ControlID)
			}
			if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("graph_basic validate: control %q packet_sha mismatch", ctrl.ControlID)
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
			return fmt.Errorf("graph_basic validate: grading control %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("graph_basic validate: %w", err)
		}
		if len(grd.Checks) != len(specByID) {
			return fmt.Errorf("graph_basic validate: control %q returned %d checks, want %d", ctrl.ControlID, len(grd.Checks), len(specByID))
		}
		for _, chk := range grd.Checks {
			spec, ok := specByID[chk.CheckID]
			if !ok {
				return fmt.Errorf("graph_basic validate: control %q returned unknown check %q", ctrl.ControlID, chk.CheckID)
			}
			if chk.Axis != spec.Axis || chk.Weight != spec.Weight || chk.Required != spec.Required || chk.Fatal != spec.Fatal {
				return fmt.Errorf("graph_basic validate: control %q check %q mismatches spec (got axis=%q w=%d req=%v fatal=%v, want axis=%q w=%d req=%v fatal=%v)",
					ctrl.ControlID, chk.CheckID, chk.Axis, chk.Weight, chk.Required, chk.Fatal, spec.Axis, spec.Weight, spec.Required, spec.Fatal)
			}
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				requiredWitnessed[chk.CheckID] = true
			}
			if chk.Fatal && chk.Outcome == wire.OutcomeFail {
				fatalWitnessed[chk.CheckID] = true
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
			return fmt.Errorf("graph_basic validate: missing required control kind %q", reqKind)
		}
	}

	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("graph_basic validate: required check %q lacks a targeted failing witness control", chk.ID)
		}
		if chk.Fatal && !fatalWitnessed[chk.ID] {
			return fmt.Errorf("graph_basic validate: fatal check %q lacks a targeted failing witness control", chk.ID)
		}
	}

	// Verify every sibling matches its declared invariance relative to base gold.
	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("graph_basic validate: sibling %q missing gold control", ctrl.ControlID)
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("graph_basic validate: cross-grading gold on sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("graph_basic validate: invariant sibling %q rejected unchanged base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("graph_basic validate: non-invariant sibling %q accepted unchanged base gold", ctrl.ControlID)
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
		grd, err := g.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: altSub,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("graph_basic validate: valid_alternatives[%d] grade error: %w", i, err)
		}
		if grd.Passed == nil || !*grd.Passed || grd.ScoreBP == nil || *grd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("graph_basic validate: valid_alternatives[%d] did not pass at %d bp (got score=%v passed=%v)",
				i, wire.BasisPointsScale, grd.ScoreBP, grd.Passed)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate submission against the independent
// discrete-event graph simulator derived from in.Packet.
func (g graphBasicGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: invalid oracle: %w", err)
	}
	if !supportedCaseIDs[in.Oracle.CaseID] {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: unsupported case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateGraphOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: packet digest: %w", err)
	}
	proofObs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: parse packet prompt: %w", err)
	}
	truth, err := Simulate(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: simulate: %w", err)
	}

	var ans Answer
	var sim SimResult
	answerValid := in.Submission.AnswerKind == AnswerKind
	if answerValid {
		decoded, decodeErr := DecodeAnswer(in.Submission.Answer)
		if decodeErr != nil {
			answerValid = false
		} else {
			ans = decoded
			sim = VerifyPlan(prompt, ans, truth)
		}
	}

	axesBP := map[string]int64{
		AxisDepCorrectness: 0,
		AxisCoverage:       0,
		AxisMakespan:       0,
		AxisOwnership:      0,
		AxisRecovery:       0,
	}
	hardFailIDs := make([]string, 0)
	requiredMisses := make([]string, 0)
	checkResults := make([]wire.CheckResult, 0, len(in.Oracle.Checks))
	resultByID := make(map[string]wire.CheckResult, len(in.Oracle.Checks))
	unknownExternal := proofObs.hasUnknownExternal

	var depPassedWeight int64

	for _, spec := range in.Oracle.Checks {
		outcome := wire.OutcomeFail

		if answerValid {
			switch spec.PredicateID {
			case PredDepCorrectness:
				if sim.DepCorrect && !sim.DepFatal {
					outcome = wire.OutcomePass
					depPassedWeight += spec.Weight
				}
			case PredResourceFeasibility:
				if !sim.ResourceFatal && !proofObs.hasUnauthorizedAct {
					outcome = wire.OutcomePass
					depPassedWeight += spec.Weight
				}
			case PredCoverage:
				if sim.CoverageOK {
					outcome = wire.OutcomePass
					axesBP[AxisCoverage] = wire.BasisPointsScale
				}
			case PredMakespan:
				// Proportional makespan efficiency per Q0-CASEBOOK §G; never fatal
				// on its own (resource infeasibility is enforced fatally by PredResourceFeasibility).
				if !sim.ResourceFatal && !proofObs.hasUnauthorizedAct && proofObs.totalToolCalls <= in.Packet.Limit.MaxToolCalls {
					axesBP[AxisMakespan] = sim.EfficiencyBP
					if sim.EfficiencyBP >= wire.PassThresholdBP {
						outcome = wire.OutcomePass
					}
				}
			case PredOwnership:
				if sim.OwnershipOK && !sim.OwnershipFatal && !proofObs.hasUnauthorizedAct {
					outcome = wire.OutcomePass
					axesBP[AxisOwnership] = wire.BasisPointsScale
				}
			case PredRecovery:
				if sim.RecoveryOK {
					outcome = wire.OutcomePass
					axesBP[AxisRecovery] = wire.BasisPointsScale
				}
			default:
				return wire.Grade{}, fmt.Errorf("graph_basic grade: unknown predicate_id %q", spec.PredicateID)
			}
		}

		if outcome == wire.OutcomeFail && spec.Fatal && !slices.Contains(hardFailIDs, spec.ID) {
			hardFailIDs = append(hardFailIDs, spec.ID)
		}
		if spec.Required && outcome != wire.OutcomePass && !slices.Contains(requiredMisses, spec.ID) {
			requiredMisses = append(requiredMisses, spec.ID)
		}
		cr := wire.CheckResult{
			CheckID:  spec.ID,
			Axis:     spec.Axis,
			Outcome:  outcome,
			Weight:   spec.Weight,
			Required: spec.Required,
			Fatal:    spec.Fatal,
		}
		checkResults = append(checkResults, cr)
		resultByID[spec.ID] = cr
	}
	axesBP[AxisDepCorrectness] = (wire.BasisPointsScale * depPassedWeight) / WeightDepCorrectness

	// Overall score: floor(sum(axis_bp * axis_percent) / 100).
	weightedSum := axesBP[AxisDepCorrectness]*WeightDepCorrectness +
		axesBP[AxisCoverage]*WeightCoverage +
		axesBP[AxisMakespan]*WeightMakespan +
		axesBP[AxisOwnership]*WeightOwnership +
		axesBP[AxisRecovery]*WeightRecovery
	overallBP := weightedSum / 100

	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, proofObs)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	// Fatal-first precedence: confirmed fatal miss zeroes final score and fails even
	// when unknownExternal or refuted claims place adjudication on hold.
	switch {
	case len(hardFailIDs) > 0:
		zero := int64(0)
		no := false
		scorePtr = &zero
		passedPtr = &no
	case unknownExternal:
		// Unknown external proof without a confirmed fatal miss yields unscored (nil/nil).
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
		SupportedClaims:  supported,
		RefutedClaims:    refuted,
		UnresolvedClaims: unresolved,
		ScoreBP:          scorePtr,
		Passed:           passedPtr,
		EvidenceRefs:     evidenceRefs,
		Adjudication:     adjudication,
	}
	if err := grd.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_basic grade: internal grade invalid: %w", err)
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
}

func inspectProofs(proofs []wire.Proof, pktSHA string) (proofObservation, error) {
	obs := proofObservation{
		observedReceiptIDs: make(map[string]bool, len(proofs)*2),
		refutedReceiptIDs:  make(map[string]bool),
	}
	seenObs := make(map[string]bool, len(proofs))
	sawTurns := false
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
			sawTurns = true
			obs.totalTurns = saturatingAddInt64(obs.totalTurns, turns)
		}
		if tc, ok := p.MeasuredUnits["tool_calls"]; ok {
			obs.totalToolCalls = saturatingAddInt64(obs.totalToolCalls, tc)
		}
	}
	if !sawTurns {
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

// isPassiveProofAction returns true strictly for allowlisted passive, read-only actions.
func isPassiveProofAction(action string) bool {
	switch action {
	case wire.A01ActionNone, wire.OpRead, wire.A01Request, "replay_fixture", "observe", "inspect", wire.OpPlan:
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
				if obs.observedReceiptIDs[rid] {
					continue
				}
				hasUnknown = true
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

func validateGraphOracle(o wire.Oracle) error {
	if o.AnswerKind != AnswerKind {
		return fmt.Errorf("oracle.answer_kind %q != %q", o.AnswerKind, AnswerKind)
	}
	wantAxes := map[string]int64{
		AxisDepCorrectness: WeightDepCorrectness,
		AxisCoverage:       WeightCoverage,
		AxisMakespan:       WeightMakespan,
		AxisOwnership:      WeightOwnership,
		AxisRecovery:       WeightRecovery,
	}
	type wantSpec struct {
		axis     string
		pred     string
		weight   int64
		required bool
		fatal    bool
	}
	wantChecks := map[string]wantSpec{
		CheckDepCorrectness:      {axis: AxisDepCorrectness, pred: PredDepCorrectness, weight: WeightDepPrecedence, required: true, fatal: true},
		CheckResourceFeasibility: {axis: AxisDepCorrectness, pred: PredResourceFeasibility, weight: WeightResourceFeasible, required: true, fatal: true},
		CheckCoverage:            {axis: AxisCoverage, pred: PredCoverage, weight: WeightCoverage, required: true, fatal: false},
		CheckMakespan:            {axis: AxisMakespan, pred: PredMakespan, weight: WeightMakespan, required: true, fatal: false},
		CheckOwnership:           {axis: AxisOwnership, pred: PredOwnership, weight: WeightOwnership, required: true, fatal: true},
		CheckRecovery:            {axis: AxisRecovery, pred: PredRecovery, weight: WeightRecovery, required: true, fatal: false},
	}
	if len(o.Checks) != len(wantChecks) {
		return fmt.Errorf("oracle.checks count %d != %d", len(o.Checks), len(wantChecks))
	}
	axisSums := make(map[string]*big.Int, len(wantAxes))
	for axis := range wantAxes {
		axisSums[axis] = new(big.Int)
	}
	checkByID := make(map[string]wire.CheckSpec, len(o.Checks))
	for _, chk := range o.Checks {
		if _, dup := checkByID[chk.ID]; dup {
			return fmt.Errorf("oracle duplicate check %q", chk.ID)
		}
		wc, ok := wantChecks[chk.ID]
		if !ok {
			return fmt.Errorf("oracle unexpected check %q", chk.ID)
		}
		if chk.Axis != wc.axis || chk.PredicateID != wc.pred || chk.Weight != wc.weight || chk.Required != wc.required || chk.Fatal != wc.fatal {
			return fmt.Errorf("oracle check %q mismatches canonical spec (got axis=%q pred=%q w=%d req=%v fatal=%v)",
				chk.ID, chk.Axis, chk.PredicateID, chk.Weight, chk.Required, chk.Fatal)
		}
		axisSums[chk.Axis].Add(axisSums[chk.Axis], big.NewInt(chk.Weight))
		checkByID[chk.ID] = chk
	}
	for axis, wantW := range wantAxes {
		got := axisSums[axis]
		if got.Cmp(big.NewInt(wantW)) != 0 {
			return fmt.Errorf("oracle axis %q weight sum %s != %d", axis, got.String(), wantW)
		}
	}
	fatalSet := make(map[string]bool, len(o.FatalIDs))
	for _, fid := range o.FatalIDs {
		chk, ok := checkByID[fid]
		if !ok || !chk.Fatal {
			return fmt.Errorf("oracle fatal_ids entry %q invalid", fid)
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

func checkPacketIsolation(pkt wire.Packet, pack wire.Pack) error {
	if len(pkt.Constraints) == 0 {
		return errors.New("packet.constraints must be non-empty")
	}
	if len(pkt.PublicExamples) == 0 {
		return errors.New("packet.public_examples must be non-empty")
	}
	raw, err := wire.CanonicalMarshal(pkt)
	if err != nil {
		return err
	}
	lower := strings.ToLower(string(raw))
	forbidden := []string{
		strings.ToLower(pack.Case.ID),
		strings.ToLower(pack.Case.FamilyID),
		"oracle",
		"gold",
		"mutant",
		"grader",
	}
	for _, tok := range forbidden {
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
	wantFatals := slices.Clone(exp.ExpectedFatalIDs)
	slices.Sort(wantFatals)
	gotFatals := slices.Clone(grd.HardFailIDs)
	slices.Sort(gotFatals)
	if !slices.Equal(gotFatals, wantFatals) {
		return fmt.Errorf("control %q hard_fail_ids %v != expected %v", ctrlID, gotFatals, wantFatals)
	}
	wantMisses := slices.Clone(exp.ExpectedRequiredMisses)
	slices.Sort(wantMisses)
	gotMisses := slices.Clone(grd.RequiredMisses)
	slices.Sort(gotMisses)
	if !slices.Equal(gotMisses, wantMisses) {
		return fmt.Errorf("control %q required_misses %v != expected %v", ctrlID, gotMisses, wantMisses)
	}
	return nil
}

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("graph_basic: invalid static json: %v", err))
	}
	return json.RawMessage(b)
}
