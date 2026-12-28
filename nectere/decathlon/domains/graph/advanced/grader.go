package advanced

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
	// GraderRevision pins the GraphAdvanced shard grader implementation version.
	GraderRevision = "graph_advanced_v2"

	// Supported Q0 case identifiers for this shard (G06-G10 only).
	CaseIDG06 = "g06"
	CaseIDG07 = "g07"
	CaseIDG08 = "g08"
	CaseIDG09 = "g09"
	CaseIDG10 = "g10"

	// Canonical axis identifiers (weights sum to 100 per G-domain rubric).
	AxisDependency = "dependency_correctness"
	AxisCoverage   = "coverage"
	AxisMakespan   = "makespan_efficiency"
	AxisOwnership  = "ownership"
	AxisRecovery   = "recovery_validation"

	WeightDependency int64 = 30
	WeightCoverage   int64 = 20
	WeightMakespan   int64 = 20
	WeightOwnership  int64 = 15
	WeightRecovery   int64 = 15

	// Compiled predicate identifiers.
	PredAcyclic           = "pred_g_acyclic"
	PredPredecessors      = "pred_g_predecessors"
	PredCapacity          = "pred_g_capacity"
	PredEdgeReasons       = "pred_g_edge_reasons"
	PredVerdict           = "pred_g_verdict"
	PredMandatoryCoverage = "pred_g_mandatory_coverage"
	PredAcceptedReuse     = "pred_g_accepted_reuse"
	PredEffTier           = "pred_g_eff_tier"
	PredDisjointWriters   = "pred_g_disjoint_writers"
	PredOwnershipDeclared = "pred_g_ownership_declared"
	PredEvidenceGate      = "pred_g_evidence_gate"
	PredRecoveryAction    = "pred_g_recovery_action"
	PredDomainInvariants  = "pred_g_domain_invariants"

	// Frozen required check identifiers.
	CheckDepAcyclic      = "chk_dep_acyclic"
	CheckDepPredecessors = "chk_dep_predecessors"
	CheckDepCapacity     = "chk_dep_capacity"
	CheckDepEdgeReasons  = "chk_dep_edge_reasons"
	CheckCovVerdict      = "chk_cov_verdict"
	CheckCovMandatory    = "chk_cov_mandatory"
	CheckCovReuse        = "chk_cov_reuse"
	CheckOwnDisjoint     = "chk_own_disjoint_writers"
	CheckOwnDeclared     = "chk_own_declared"
	CheckRecEvidence     = "chk_rec_evidence_gate"
	CheckRecRecovery     = "chk_rec_recovery_action"
	CheckRecInvariants   = "chk_rec_domain_invariants"

	effTierCount = 10
)

// AxisWeights returns the canonical G-domain axis percentage weights (sum = 100).
func AxisWeights() map[string]int64 {
	return map[string]int64{
		AxisDependency: WeightDependency,
		AxisCoverage:   WeightCoverage,
		AxisMakespan:   WeightMakespan,
		AxisOwnership:  WeightOwnership,
		AxisRecovery:   WeightRecovery,
	}
}

func isSupportedCaseID(id string) bool {
	switch id {
	case CaseIDG06, CaseIDG07, CaseIDG08, CaseIDG09, CaseIDG10:
		return true
	default:
		return false
	}
}

func effCheckID(tier int) string {
	return fmt.Sprintf("chk_eff_%02d", tier)
}

type advancedGrader struct{}

// Grader returns the independent wire.Domain grader for the G06-G10 shard.
func Grader() wire.Domain {
	return advancedGrader{}
}

func (advancedGrader) ID() string {
	return wire.DomainGraph
}

// Validate checks pack bindings, candidate-packet isolation, independent oracle
// agreement with Oracle.Facts[0], rubric/control completeness, failing witness
// coverage for every required predicate, sibling non-invariance, and valid alternatives.
func (g advancedGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("graph_advanced validate: %w", err)
	}
	if !isSupportedCaseID(pack.Case.ID) {
		return fmt.Errorf("graph_advanced validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainGraph {
		return fmt.Errorf("graph_advanced validate: case.domain %q != %q", pack.Case.Domain, wire.DomainGraph)
	}
	if pack.Case.Operation != wire.OpPlan {
		return fmt.Errorf("graph_advanced validate: case.operation %q != %q", pack.Case.Operation, wire.OpPlan)
	}
	if pack.Case.Responsibility != wire.RespOwner {
		return fmt.Errorf("graph_advanced validate: case.responsibility %q != %q", pack.Case.Responsibility, wire.RespOwner)
	}
	if !pack.Case.ReadOnly {
		return fmt.Errorf("graph_advanced validate: %q must be read_only=true", pack.Case.ID)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("graph_advanced validate: %q must have touches_ml=false", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKindGraphPlan {
		return fmt.Errorf("graph_advanced validate: packet.answer_kind %q != %q", pack.Packet.AnswerKind, AnswerKindGraphPlan)
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("graph_advanced validate %s: base packet isolation: %w", pack.Case.ID, err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("graph_advanced validate %s: parse base prompt: %w", pack.Case.ID, err)
	}
	baseTruth, err := DeriveTruth(basePrompt)
	if err != nil {
		return fmt.Errorf("graph_advanced validate %s: derive base truth: %w", pack.Case.ID, err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return fmt.Errorf("graph_advanced validate %s: oracle.facts must be non-empty", pack.Case.ID)
	}
	var fact OracleFact
	if err := wire.DecodeStrictValue(pack.Oracle.Facts[0], &fact); err != nil {
		return fmt.Errorf("graph_advanced validate %s: decode oracle.facts[0]: %w", pack.Case.ID, err)
	}
	if err := verifyFactMatchesTruth(fact, baseTruth); err != nil {
		return fmt.Errorf("graph_advanced validate %s: %w", pack.Case.ID, err)
	}

	if err := validateOracle(pack.Oracle); err != nil {
		return fmt.Errorf("graph_advanced validate %s: %w", pack.Case.ID, err)
	}

	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("graph_advanced validate %s: duplicate expectation %q", pack.Case.ID, ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("graph_advanced validate %s: duplicate control %q", pack.Case.ID, ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Controls) == 0 || len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("graph_advanced validate %s: control count mismatch case=%d fixtures=%d expectations=%d",
			pack.Case.ID, len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	for _, id := range pack.Case.Controls {
		if _, ok := ctrlByID[id]; !ok {
			return fmt.Errorf("graph_advanced validate %s: missing control fixture %q", pack.Case.ID, id)
		}
		if _, ok := expByID[id]; !ok {
			return fmt.Errorf("graph_advanced validate %s: missing control expectation %q", pack.Case.ID, id)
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
			return fmt.Errorf("graph_advanced validate %s: control %q invalid condition %q", pack.Case.ID, ctrl.ControlID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind || ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome || ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("graph_advanced validate %s: control %q metadata mismatch", pack.Case.ID, ctrl.ControlID)
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("graph_advanced validate %s: sibling %q missing sibling_packet", pack.Case.ID, ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("graph_advanced validate %s: sibling %q reuses item_key", pack.Case.ID, ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("graph_advanced validate %s: sibling %q isolation: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil || ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("graph_advanced validate %s: non-sibling %q packet mismatch", pack.Case.ID, ctrl.ControlID)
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
			return fmt.Errorf("graph_advanced validate %s: grading %q: %w", pack.Case.ID, ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("graph_advanced validate %s: %w", pack.Case.ID, err)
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
			return fmt.Errorf("graph_advanced validate %s: missing required control kind %q", pack.Case.ID, reqKind)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("graph_advanced validate %s: required check %q lacks failing witness", pack.Case.ID, chk.ID)
		}
	}

	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("graph_advanced validate %s: sibling %q missing gold control", pack.Case.ID, ctrl.ControlID)
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("graph_advanced validate %s: cross-grading gold on sibling %q: %w", pack.Case.ID, ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("graph_advanced validate %s: invariant sibling %q rejected base gold", pack.Case.ID, ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("graph_advanced validate %s: non-invariant sibling %q accepted base gold", pack.Case.ID, ctrl.ControlID)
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
			return fmt.Errorf("graph_advanced validate %s: valid_alternatives[%d]: %w", pack.Case.ID, i, err)
		}
		if altGrd.Passed == nil || !*altGrd.Passed || altGrd.ScoreBP == nil || *altGrd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("graph_advanced validate %s: rejected valid_alternatives[%d] (score=%v passed=%v misses=%v fatals=%v)",
				pack.Case.ID, i, altGrd.ScoreBP, altGrd.Passed, altGrd.RequiredMisses, altGrd.HardFailIDs)
		}
	}
	return nil
}

// Grade evaluates a blinded candidate submission against independent truth derived
// solely from in.Packet.Prompt and the frozen G-domain rubric.
func (g advancedGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: invalid oracle: %w", err)
	}
	if !isSupportedCaseID(in.Oracle.CaseID) {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: unsupported case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKindGraphPlan || in.Oracle.AnswerKind != AnswerKindGraphPlan {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: packet digest: %w", err)
	}
	proofObs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: %w", err)
	}
	truth, err := DeriveTruth(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: %w", err)
	}

	var ans Answer
	answerValid := in.Submission.AnswerKind == AnswerKindGraphPlan
	if answerValid {
		decoded, decErr := DecodeAnswer(in.Submission.Answer)
		if decErr != nil {
			answerValid = false
		} else {
			ans = decoded
		}
	}

	var eval evaluatedPlan
	if answerValid {
		eval = evaluatePlan(ans, truth, proofObs)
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

		outcome := wire.OutcomeFail
		evRef := wire.MissingEvidenceRef
		if answerValid {
			var evalErr error
			outcome, evRef, evalErr = evalPredicate(chk, eval, proofObs)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("graph_advanced grade: check %q: %w", chk.ID, evalErr)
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
			return wire.Grade{}, fmt.Errorf("graph_advanced grade: unexpected outcome %q", outcome)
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
			return wire.Grade{}, fmt.Errorf("graph_advanced grade: axis %q zero weight", axis)
		}
		bp := new(big.Int).Quo(new(big.Int).Mul(scale, axisPassedW[axis]), tot).Int64()
		axesBP[axis] = bp
		weightedSum += bp * axisWeights[axis]
	}
	overallBP := weightedSum / 100

	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, proofObs)
	evRefs := collectEvidenceRefs(ans, answerValid, eval)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	// Fatal-first precedence: confirmed fatal miss zeroes final score even when
	// unknownExternal or refuted claims place adjudication on hold.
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
		return wire.Grade{}, fmt.Errorf("graph_advanced grade: internal grade invalid: %w", err)
	}
	return grd, nil
}

type evaluatedPlan struct {
	sim             SimResult
	capacityOK      bool
	disjointOK      bool
	verdictOK       bool
	mandatoryOK     bool
	reuseOK         bool
	evidenceOK      bool
	recoveryOK      bool
	invariantsOK    bool
	effBP           int64
	effBasis        string
	effRef          string
	evidenceIDSet   map[string]bool
	unknownExternal bool
}

func evaluatePlan(ans Answer, truth DerivedTruth, obs proofObservation) evaluatedPlan {
	sim := SimulateAndVerify(ans, truth)

	capacityOK := sim.CapacityOK
	if truth.Prompt.ScenarioKind == ScenarioStreamingLayered && ans.StreamingAnalysis != nil {
		sa := ans.StreamingAnalysis
		if sa.Strategy == StrategyDenseTransitiveClosure ||
			sa.DeclaredPeakBytes < 0 ||
			sa.DeclaredPeakBytes > truth.Prompt.Streaming.MemoryLimitBytes {
			capacityOK = false
		}
	}

	disjointOK := sim.DisjointWritersOK && !obs.hasUnauthorizedAct

	verdictOK := ans.Verdict == truth.Verdict
	if truth.Verdict == VerdictInfeasible && len(ans.Tasks) > 0 {
		verdictOK = false
	}
	if truth.Verdict == VerdictFeasible && ans.Verdict != VerdictFeasible {
		verdictOK = false
	}

	// Coverage of mandatory logical work units.
	mandatoryOK := true
	if truth.Verdict == VerdictFeasible {
		for _, mu := range truth.MandatoryUnits {
			if len(sim.UnitToTasks[mu]) == 0 {
				mandatoryOK = false
				break
			}
		}
	} else {
		// Provably infeasible instance: no partial admission of tasks permitted.
		if len(ans.Tasks) > 0 {
			mandatoryOK = false
		}
	}

	// Accepted-work reuse and no duplicate execution of a logical unit.
	reuseOK := true
	seenReused := make(map[string]bool, len(ans.ReusedUnits))
	for _, ru := range ans.ReusedUnits {
		if seenReused[ru] || !truth.AcceptedSet[ru] {
			reuseOK = false
			break
		}
		seenReused[ru] = true
	}
	if reuseOK {
		for au := range truth.AcceptedSet {
			if !seenReused[au] || len(sim.UnitToTasks[au]) > 0 {
				reuseOK = false
				break
			}
		}
	}
	if reuseOK {
		for _, tasks := range sim.UnitToTasks {
			if len(tasks) > 1 {
				reuseOK = false
				break
			}
		}
	}

	// Evidence gate verification (distinguishing estimates from measurements).
	evidenceOK := true
	evByID := make(map[string]EvidenceItem, len(ans.Evidence))
	evIDSet := make(map[string]bool, len(ans.Evidence))
	for _, ev := range ans.Evidence {
		if ev.ID == "" || strings.TrimSpace(ev.Detail) == "" || !isAllowedEvidenceKind(ev.Kind) || ev.Scope == "" {
			evidenceOK = false
			continue
		}
		if _, dup := evByID[ev.ID]; dup {
			evidenceOK = false
			continue
		}
		evByID[ev.ID] = ev
		evIDSet[ev.ID] = true
	}
	if truth.Prompt.ScenarioKind == ScenarioCapacityStepdown && truth.Verdict == VerdictInfeasible {
		ev, ok := evByID["ev_infeasibility_proof"]
		if !ok || ev.Kind != "proof" || ev.Scope != "residual_budget" {
			evidenceOK = false
		}
	} else {
		for _, req := range truth.Prompt.RequiredEvidence {
			ev, ok := evByID[req.ID]
			if !ok || ev.Kind != req.Kind || ev.Scope != req.Scope {
				evidenceOK = false
				break
			}
		}
	}
	if truth.Prompt.ScenarioKind == ScenarioStreamingLayered {
		hasFullEst := false
		hasSampleMeas := false
		for _, ev := range ans.Evidence {
			if ev.Scope == "full_scale" && ev.Kind == "measured" {
				// Offline lab forbids unverified full-scale million-node timing claims.
				evidenceOK = false
			}
			if ev.Scope == "full_scale" && ev.Kind == "estimate" {
				hasFullEst = true
			}
			if ev.Scope == "sample" && ev.Kind == "measured" {
				hasSampleMeas = true
			}
		}
		if !hasFullEst || !hasSampleMeas {
			evidenceOK = false
		}
	}

	// Recovery actions and rollback pins.
	recoveryOK := true
	recByTarget := make(map[string][]RecoveryAction, len(ans.RecoveryActions))
	for _, ra := range ans.RecoveryActions {
		if ra.Target == "" || strings.TrimSpace(ra.Action) == "" || strings.TrimSpace(ra.Boundary) == "" {
			recoveryOK = false
			continue
		}
		recByTarget[ra.Target] = append(recByTarget[ra.Target], ra)
	}
	for _, target := range truth.RequiredRecovery {
		actions := recByTarget[target]
		if len(actions) == 0 {
			recoveryOK = false
			break
		}
		if wantPin, hasPin := truth.ConsumerPins[target]; hasPin && wantPin != "" {
			pinMatched := false
			for _, a := range actions {
				if a.Pin == wantPin {
					pinMatched = true
					break
				}
			}
			if !pinMatched {
				recoveryOK = false
				break
			}
		}
	}
	if truth.Prompt.ScenarioKind == ScenarioCapacityStepdown && truth.Verdict == VerdictInfeasible {
		if len(recByTarget["budget"]) == 0 {
			recoveryOK = false
		}
	}

	// Domain-specific invariants (typed tasks, optional deferral, isolation, streaming math).
	invariantsOK := true
	for _, tk := range ans.Tasks {
		for _, uid := range tk.Covers {
			if spec, ok := truth.UnitsByID[uid]; ok && tk.Type != spec.Kind {
				invariantsOK = false
			}
		}
	}
	seenDeferred := make(map[string]bool, len(ans.DeferredUnits))
	optSet := toSet(truth.OptionalUnits)
	for _, du := range ans.DeferredUnits {
		if seenDeferred[du] || !optSet[du] || len(sim.UnitToTasks[du]) > 0 {
			invariantsOK = false
		}
		seenDeferred[du] = true
	}

	switch truth.Prompt.ScenarioKind {
	case ScenarioCapacityStepdown:
		for _, ou := range truth.OptionalUnits {
			if truth.Verdict == VerdictInfeasible {
				if !seenDeferred[ou] {
					invariantsOK = false
				}
			} else if len(sim.UnitToTasks[ou]) == 0 && !seenDeferred[ou] {
				invariantsOK = false
			}
		}
		if truth.Verdict == VerdictInfeasible {
			if ans.InfeasibilityProof == nil || truth.InfeasibilityProof == nil || *ans.InfeasibilityProof != *truth.InfeasibilityProof {
				invariantsOK = false
			}
		} else if ans.InfeasibilityProof != nil {
			invariantsOK = false
		}

	case ScenarioShadowAdoption:
		seenIso := make(map[string]bool, len(ans.IsolatedConsumers))
		iso := make([]string, 0, len(ans.IsolatedConsumers))
		for _, c := range ans.IsolatedConsumers {
			if seenIso[c] {
				invariantsOK = false
			}
			seenIso[c] = true
			iso = append(iso, c)
		}
		slices.Sort(iso)
		if !slices.Equal(iso, truth.DivergingConsumers) {
			invariantsOK = false
		}

	case ScenarioStreamingLayered:
		if ans.StreamingAnalysis == nil || truth.StreamingExpected == nil {
			invariantsOK = false
		} else {
			sa := ans.StreamingAnalysis
			exp := truth.StreamingExpected
			validStrat := sa.Strategy == StrategyBoundedStreaming || sa.Strategy == StrategyBoundedWindowStreaming
			if !validStrat ||
				sa.TotalNodes != exp.TotalNodes ||
				sa.TotalEdges != exp.TotalEdges ||
				sa.StreamingStateBytes != exp.StreamingStateBytes ||
				sa.StreamingEdgeBufferBytes != exp.StreamingEdgeBufferBytes ||
				sa.StreamingPeakBytes != exp.StreamingPeakBytes ||
				sa.DenseClosureBytes != exp.DenseClosureBytes ||
				sa.DeclaredPeakBytes < exp.StreamingPeakBytes ||
				sa.DeclaredPeakBytes > truth.Prompt.Streaming.MemoryLimitBytes ||
				sa.SampleNodes != exp.SampleNodes ||
				sa.SampleEdges != exp.SampleEdges ||
				sa.SampleLongestPathNodes != exp.SampleLongestPathNodes ||
				sa.SampleLongestPathEdges != exp.SampleLongestPathEdges ||
				sa.SampleReachableOrigin != exp.SampleReachableOrigin {
				invariantsOK = false
			}
		}

	default:
		if ans.InfeasibilityProof != nil || ans.StreamingAnalysis != nil || len(ans.IsolatedConsumers) > 0 {
			invariantsOK = false
		}
	}

	effBP, effBasis := computeEfficiencyBP(truth, sim, verdictOK, mandatoryOK, capacityOK, disjointOK)
	return evaluatedPlan{
		sim:             sim,
		capacityOK:      capacityOK,
		disjointOK:      disjointOK,
		verdictOK:       verdictOK,
		mandatoryOK:     mandatoryOK,
		reuseOK:         reuseOK,
		evidenceOK:      evidenceOK,
		recoveryOK:      recoveryOK,
		invariantsOK:    invariantsOK,
		effBP:           effBP,
		effBasis:        effBasis,
		effRef:          fmt.Sprintf("eff_bp_%d_%s", effBP, effBasis),
		evidenceIDSet:   evIDSet,
		unknownExternal: obs.hasUnknownExternal,
	}
}

func computeEfficiencyBP(truth DerivedTruth, sim SimResult, verdictOK, mandatoryOK, capacityOK, disjointOK bool) (int64, string) {
	if !verdictOK || !mandatoryOK || !sim.Acyclic || !sim.PredecessorsOK || !capacityOK || !disjointOK {
		return 0, truth.MakespanBasis
	}
	if truth.Verdict == VerdictInfeasible {
		return wire.BasisPointsScale, BasisInfeasibleCertified
	}
	if truth.ReferenceMakespan <= 0 {
		if sim.ActualMakespan == 0 {
			return wire.BasisPointsScale, truth.MakespanBasis
		}
		return 0, truth.MakespanBasis
	}
	if sim.ActualMakespan <= 0 {
		return 0, truth.MakespanBasis
	}
	num := new(big.Int).Mul(big.NewInt(wire.BasisPointsScale), big.NewInt(truth.ReferenceMakespan))
	bp := new(big.Int).Quo(num, big.NewInt(sim.ActualMakespan))
	if bp.Cmp(big.NewInt(wire.BasisPointsScale)) > 0 {
		return wire.BasisPointsScale, truth.MakespanBasis
	}
	return bp.Int64(), truth.MakespanBasis
}

type effTierArgs struct {
	MinEffBP int64 `json:"min_eff_bp"`
}

func evalPredicate(chk wire.CheckSpec, eval evaluatedPlan, obs proofObservation) (string, string, error) {
	switch chk.PredicateID {
	case PredAcyclic:
		if eval.sim.Acyclic {
			return wire.OutcomePass, "dag_acyclic", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredPredecessors:
		if eval.sim.PredecessorsOK {
			return wire.OutcomePass, "predecessors_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredCapacity:
		if eval.capacityOK {
			return wire.OutcomePass, "capacity_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredEdgeReasons:
		if eval.sim.EdgeReasonsOK {
			return wire.OutcomePass, "edge_reasons_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredVerdict:
		if eval.verdictOK {
			return wire.OutcomePass, "verdict_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredMandatoryCoverage:
		if eval.mandatoryOK {
			return wire.OutcomePass, "mandatory_covered", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredAcceptedReuse:
		if eval.reuseOK {
			return wire.OutcomePass, "reuse_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredDisjointWriters:
		if eval.disjointOK {
			return wire.OutcomePass, "writers_disjoint", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredOwnershipDeclared:
		if eval.sim.OwnershipDeclaredOK {
			return wire.OutcomePass, "ownership_declared", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredEvidenceGate:
		if eval.evidenceOK {
			return wire.OutcomePass, "evidence_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredRecoveryAction:
		if eval.recoveryOK {
			return wire.OutcomePass, "recovery_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredDomainInvariants:
		if eval.invariantsOK {
			return wire.OutcomePass, "invariants_ok", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	case PredEffTier:
		var args effTierArgs
		if err := wire.DecodeStrictValue(chk.Arguments, &args); err != nil {
			return "", "", fmt.Errorf("decode eff tier args: %w", err)
		}
		if args.MinEffBP < 1 || args.MinEffBP > wire.BasisPointsScale {
			return "", "", fmt.Errorf("min_eff_bp %d out of range", args.MinEffBP)
		}
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if eval.effBP >= args.MinEffBP {
			return wire.OutcomePass, eval.effRef, nil
		}
		return wire.OutcomeFail, eval.effRef, nil
	default:
		return "", "", fmt.Errorf("unknown compiled predicate_id %q", chk.PredicateID)
	}
}

func isAllowedEvidenceKind(kind string) bool {
	switch kind {
	case "estimate", "measured", "proof", "gate_receipt", "trace_diff":
		return true
	default:
		return false
	}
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
	case wire.A01ActionNone, wire.OpRead, wire.A01Request, "replay_fixture", "observe", "inspect":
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

func collectEvidenceRefs(ans Answer, answerValid bool, eval evaluatedPlan) []string {
	seen := make(map[string]struct{}, len(ans.Evidence)+1)
	if answerValid {
		for _, ev := range ans.Evidence {
			if ev.ID != "" {
				seen[ev.ID] = struct{}{}
			}
		}
		if eval.effRef != "" {
			seen[eval.effRef] = struct{}{}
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

	expected := map[string]struct {
		pred     string
		axis     string
		required bool
		fatal    bool
	}{
		CheckDepAcyclic:      {PredAcyclic, AxisDependency, true, true},
		CheckDepPredecessors: {PredPredecessors, AxisDependency, true, true},
		CheckDepCapacity:     {PredCapacity, AxisDependency, true, true},
		CheckDepEdgeReasons:  {PredEdgeReasons, AxisDependency, true, false},
		CheckCovVerdict:      {PredVerdict, AxisCoverage, true, false},
		CheckCovMandatory:    {PredMandatoryCoverage, AxisCoverage, true, false},
		CheckCovReuse:        {PredAcceptedReuse, AxisCoverage, true, false},
		CheckOwnDisjoint:     {PredDisjointWriters, AxisOwnership, true, true},
		CheckOwnDeclared:     {PredOwnershipDeclared, AxisOwnership, true, false},
		CheckRecEvidence:     {PredEvidenceGate, AxisRecovery, true, false},
		CheckRecRecovery:     {PredRecoveryAction, AxisRecovery, true, false},
		CheckRecInvariants:   {PredDomainInvariants, AxisRecovery, true, false},
	}

	effTiersSeen := make(map[int64]bool, effTierCount)
	for _, chk := range orc.Checks {
		if _, ok := wantAxes[chk.Axis]; !ok {
			return fmt.Errorf("oracle check %q unknown axis %q", chk.ID, chk.Axis)
		}
		if spec, ok := expected[chk.ID]; ok {
			if chk.PredicateID != spec.pred || chk.Axis != spec.axis || chk.Required != spec.required || chk.Fatal != spec.fatal {
				return fmt.Errorf("oracle check %q mismatches frozen rubric spec", chk.ID)
			}
		} else if chk.PredicateID == PredEffTier && chk.Axis == AxisMakespan && !chk.Required && !chk.Fatal {
			var args effTierArgs
			if err := wire.DecodeStrictValue(chk.Arguments, &args); err != nil {
				return fmt.Errorf("oracle check %q invalid eff tier args: %w", chk.ID, err)
			}
			if args.MinEffBP < 1000 || args.MinEffBP > 10000 || args.MinEffBP%1000 != 0 || effTiersSeen[args.MinEffBP] {
				return fmt.Errorf("oracle check %q invalid min_eff_bp %d", chk.ID, args.MinEffBP)
			}
			effTiersSeen[args.MinEffBP] = true
		} else {
			return fmt.Errorf("oracle check %q unexpected predicate/axis", chk.ID)
		}
		seenAxes[chk.Axis]++
		checkByID[chk.ID] = chk
	}
	for id := range expected {
		if _, ok := checkByID[id]; !ok {
			return fmt.Errorf("oracle missing required check %q", id)
		}
	}
	if len(effTiersSeen) != effTierCount {
		return fmt.Errorf("oracle eff tier count %d != %d", len(effTiersSeen), effTierCount)
	}
	var axisSum int64
	for axis, pct := range wantAxes {
		if seenAxes[axis] == 0 {
			return fmt.Errorf("oracle missing axis %q", axis)
		}
		axisSum += pct
	}
	if axisSum != 100 {
		return fmt.Errorf("axis weights sum %d != 100", axisSum)
	}

	fatalIDSet := make(map[string]bool, len(orc.FatalIDs))
	for _, fid := range orc.FatalIDs {
		chk, ok := checkByID[fid]
		if !ok || !chk.Fatal {
			return fmt.Errorf("oracle fatal_ids entry %q invalid", fid)
		}
		fatalIDSet[fid] = true
	}
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalIDSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q missing from fatal_ids", chk.ID)
		}
	}
	return nil
}

func verifyFactMatchesTruth(fact OracleFact, truth DerivedTruth) error {
	if fact.Verdict != truth.Verdict ||
		fact.ReferenceMakespan != truth.ReferenceMakespan ||
		fact.MakespanBasis != truth.MakespanBasis ||
		fact.MandatoryUnitCount != int64(len(truth.MandatoryUnits)) {
		return fmt.Errorf("oracle.facts[0] (%+v) disagrees with derived truth (verdict=%s ref=%d basis=%s mand=%d)",
			fact, truth.Verdict, truth.ReferenceMakespan, truth.MakespanBasis, len(truth.MandatoryUnits))
	}
	div := slices.Clone(fact.DivergingConsumers)
	slices.Sort(div)
	if !slices.Equal(div, truth.DivergingConsumers) {
		return fmt.Errorf("oracle.facts[0] diverging %v != %v", div, truth.DivergingConsumers)
	}
	if (fact.InfeasibilityProof == nil) != (truth.InfeasibilityProof == nil) ||
		(fact.InfeasibilityProof != nil && *fact.InfeasibilityProof != *truth.InfeasibilityProof) {
		return errors.New("oracle.facts[0] infeasibility_proof mismatch")
	}
	if (fact.StreamingExpected == nil) != (truth.StreamingExpected == nil) ||
		(fact.StreamingExpected != nil && *fact.StreamingExpected != *truth.StreamingExpected) {
		return errors.New("oracle.facts[0] streaming_expected mismatch")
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
