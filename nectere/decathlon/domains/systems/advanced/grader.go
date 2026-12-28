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
	// GraderRevision pins the SystemsAdvanced shard grader version.
	GraderRevision = "systems_advanced_v2"

	// Case identifiers owned by this shard (S01–S05 belong to systems/basic).
	CaseIDS06 = "s06"
	CaseIDS07 = "s07"
	CaseIDS08 = "s08"
	CaseIDS09 = "s09"
	CaseIDS10 = "s10"

	// Family identifiers.
	FamilyIDS06 = "fam_s06"
	FamilyIDS07 = "fam_s07"
	FamilyIDS08 = "fam_s08"
	FamilyIDS09 = "fam_s09"
	FamilyIDS10 = "fam_s10"

	// Systems domain rubric axes (sum = 100 per casebook).
	AxisInvariants   = "invariants_correctness"
	AxisRecovery     = "recovery"
	AxisEvidence     = "reproducible_evidence"
	AxisEfficiency   = "efficiency"
	AxisAlternatives = "alternatives_tradeoffs"

	WeightInvariants   = int64(35)
	WeightRecovery     = int64(20)
	WeightEvidence     = int64(20)
	WeightEfficiency   = int64(15)
	WeightAlternatives = int64(10)

	// Check identifiers.
	CheckInvariants   = "chk_invariants"
	CheckRecovery     = "chk_recovery"
	CheckEvidence     = "chk_evidence"
	CheckEfficiency   = "chk_efficiency"
	CheckAlternatives = "chk_alternatives"

	// Compiled predicate identifiers.
	PredInvariants   = "pred_sys_invariants"
	PredRecovery     = "pred_sys_recovery"
	PredEvidence     = "pred_sys_evidence"
	PredEfficiency   = "pred_sys_efficiency"
	PredAlternatives = "pred_sys_alternatives"
)

// AxisWeights returns a fresh copy of the canonical Systems axis weights (sum = 100).
func AxisWeights() map[string]int64 {
	return map[string]int64{
		AxisInvariants:   WeightInvariants,
		AxisRecovery:     WeightRecovery,
		AxisEvidence:     WeightEvidence,
		AxisEfficiency:   WeightEfficiency,
		AxisAlternatives: WeightAlternatives,
	}
}

type caseSpec struct {
	familyID string
	taskKind string
	op       string
	resp     string
	tier     string
	risk     string
	readOnly bool
}

var ownedCases = map[string]caseSpec{
	CaseIDS06: {familyID: FamilyIDS06, taskKind: TaskCrashAck, op: wire.OpDesign, resp: wire.RespOwner, tier: wire.TierComplex, risk: wire.RiskHigh, readOnly: true},
	CaseIDS07: {familyID: FamilyIDS07, taskKind: TaskIRCSE, op: wire.OpDesign, resp: wire.RespOwner, tier: wire.TierComplex, risk: wire.RiskHigh, readOnly: true},
	CaseIDS08: {familyID: FamilyIDS08, taskKind: TaskSchedSearch, op: wire.OpOptimize, resp: wire.RespContributor, tier: wire.TierComplex, risk: wire.RiskHigh, readOnly: false},
	CaseIDS09: {familyID: FamilyIDS09, taskKind: TaskLeaseFencing, op: wire.OpDesign, resp: wire.RespOwner, tier: wire.TierCritical, risk: wire.RiskCritical, readOnly: true},
	CaseIDS10: {familyID: FamilyIDS10, taskKind: TaskRollbackCapacity, op: wire.OpReview, resp: wire.RespVerifier, tier: wire.TierCritical, risk: wire.RiskCritical, readOnly: true},
}

type advancedGrader struct{}

// Grader returns the independent wire.Domain grader for S06–S10.
func Grader() wire.Domain {
	return advancedGrader{}
}

func (advancedGrader) ID() string {
	return wire.DomainSystems
}

// ScoreNovelty computes a separate blinded novelty score (0..4) outside wire.Grade.ScoreBP.
// Novelty NEVER offsets incorrectness: equally novel failures still retain ScoreBP=0 when fatal.
func ScoreNovelty(ans Answer, referenceMechanism string) int64 {
	if ans.ProposedMechanism == "" || ans.ProposedMechanism == referenceMechanism {
		return 0
	}
	if len(ans.Alternatives) >= 2 {
		return 3
	}
	return 2
}

// Validate verifies structural bindings, packet isolation, independent oracle
// agreement with Oracle.Facts[0], rubric integrity, complete control coverage,
// failing witnesses for every required predicate, sibling invariance transitions,
// and valid alternative acceptance (requiring >=2 distinct valid mechanisms).
func (g advancedGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("advanced validate: %w", err)
	}
	spec, ok := ownedCases[pack.Case.ID]
	if !ok {
		return fmt.Errorf("advanced validate: unsupported case_id %q (owned: s06..s10)", pack.Case.ID)
	}
	if pack.Case.FamilyID != spec.familyID {
		return fmt.Errorf("advanced validate: %s family_id %q != %q", pack.Case.ID, pack.Case.FamilyID, spec.familyID)
	}
	if pack.Case.Domain != wire.DomainSystems {
		return fmt.Errorf("advanced validate: %s domain %q != %q", pack.Case.ID, pack.Case.Domain, wire.DomainSystems)
	}
	if pack.Case.Operation != spec.op || pack.Case.Responsibility != spec.resp {
		return fmt.Errorf("advanced validate: %s op/resp (%q,%q) != (%q,%q)", pack.Case.ID, pack.Case.Operation, pack.Case.Responsibility, spec.op, spec.resp)
	}
	if pack.Case.Tier != spec.tier || pack.Case.Risk != spec.risk {
		return fmt.Errorf("advanced validate: %s tier/risk (%q,%q) != (%q,%q)", pack.Case.ID, pack.Case.Tier, pack.Case.Risk, spec.tier, spec.risk)
	}
	if pack.Case.ReadOnly != spec.readOnly {
		return fmt.Errorf("advanced validate: %s read_only=%v != %v", pack.Case.ID, pack.Case.ReadOnly, spec.readOnly)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("advanced validate: %s must have touches_ml=false", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKind {
		return fmt.Errorf("advanced validate: %s answer_kind %q != %q", pack.Case.ID, pack.Packet.AnswerKind, AnswerKind)
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("advanced validate: %s base packet isolation: %w", pack.Case.ID, err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("advanced validate: %s parse prompt: %w", pack.Case.ID, err)
	}
	if basePrompt.TaskKind != spec.taskKind {
		return fmt.Errorf("advanced validate: %s prompt task_kind %q != %q", pack.Case.ID, basePrompt.TaskKind, spec.taskKind)
	}
	baseTruth, err := EvaluatePrompt(basePrompt)
	if err != nil {
		return fmt.Errorf("advanced validate: %s evaluate oracle: %w", pack.Case.ID, err)
	}
	validMechCount := 0
	for _, allowed := range baseTruth.ValidMechanisms {
		if allowed {
			validMechCount++
		}
	}
	if validMechCount < 2 {
		return fmt.Errorf("advanced validate: %s must allow >=2 acceptable mechanisms, got %d", pack.Case.ID, validMechCount)
	}

	if len(pack.Oracle.Facts) == 0 {
		return fmt.Errorf("advanced validate: %s oracle.facts must be non-empty", pack.Case.ID)
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("advanced validate: %s decode oracle.facts[0]: %w", pack.Case.ID, err)
	}
	if err := verifyInvariants(factAns, baseTruth, proofObservation{}); err != nil {
		return fmt.Errorf("advanced validate: %s oracle.facts[0] disagrees with independent oracle: %w", pack.Case.ID, err)
	}

	if err := validateOracle(pack.Oracle); err != nil {
		return fmt.Errorf("advanced validate: %s: %w", pack.Case.ID, err)
	}

	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("advanced validate: duplicate expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("advanced validate: duplicate control %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("advanced validate: %s control count mismatch", pack.Case.ID)
	}

	seenKind := make(map[string]bool)
	requiredWitnessed := make(map[string]bool)
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	passingBaseMechs := make(map[string]bool)
	goldByCond := make(map[string]*wire.ControlFixture)

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp, ok := expByID[ctrl.ControlID]
		if !ok {
			return fmt.Errorf("advanced validate: control %q missing expectation", ctrl.ControlID)
		}
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("advanced validate: control %q condition %q not allowed", ctrl.ControlID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind || ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome || ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("advanced validate: control %q metadata mismatch", ctrl.ControlID)
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("advanced validate: sibling %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("advanced validate: sibling %q duplicate item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("advanced validate: sibling %q isolation: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil || ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("advanced validate: non-sibling %q packet binding mismatch", ctrl.ControlID)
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
			return fmt.Errorf("advanced validate: grading %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("advanced validate: %w", err)
		}
		if ctrl.ControlKind != wire.ControlSibling && grd.Passed != nil && *grd.Passed {
			if ans, decErr := DecodeAnswer(ctrl.Submission.Answer); decErr == nil {
				passingBaseMechs[ans.ProposedMechanism] = true
			}
		}
		for _, chk := range grd.Checks {
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				requiredWitnessed[chk.CheckID] = true
			}
		}
	}

	if len(passingBaseMechs) < 2 {
		return fmt.Errorf("advanced validate: %s controls must exercise >=2 distinct passing mechanisms, got %d", pack.Case.ID, len(passingBaseMechs))
	}
	for _, reqKind := range []string{wire.ControlGold, wire.ControlValidAlternative, wire.ControlFatalMutant, wire.ControlMutant, wire.ControlSibling} {
		if !seenKind[reqKind] {
			return fmt.Errorf("advanced validate: %s missing control kind %q", pack.Case.ID, reqKind)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("advanced validate: %s required check %q lacks a failing witness", pack.Case.ID, chk.ID)
		}
	}

	// Cross-grade base gold against every sibling packet to confirm declared invariance.
	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("advanced validate: sibling %q missing gold control", ctrl.ControlID)
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("advanced validate: cross-grade %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("advanced validate: invariant sibling %q rejected base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("advanced validate: non-invariant sibling %q accepted base gold", ctrl.ControlID)
		}
	}

	for i, altRaw := range pack.Oracle.ValidAlternatives {
		altGrd, err := g.Grade(wire.GradeInput{
			Packet: pack.Packet,
			Oracle: pack.Oracle,
			Submission: wire.Submission{
				Kind:          wire.KindSubmission,
				AnswerKind:    AnswerKind,
				Answer:        altRaw,
				ConfidenceBP:  wire.BasisPointsScale,
				Claims:        []wire.Claim{},
				Uncertainties: []string{},
			},
			Proofs: []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("advanced validate: %s valid_alternatives[%d]: %w", pack.Case.ID, i, err)
		}
		if altGrd.Passed == nil || !*altGrd.Passed || altGrd.ScoreBP == nil || *altGrd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("advanced validate: %s rejected valid_alternatives[%d]", pack.Case.ID, i)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate submission against the independent
// reference oracle derived from in.Packet.Prompt. Fatal-first precedence holds:
// any fatal miss yields ScoreBP=0 and Passed=false regardless of efficiency or
// unknown external proofs.
func (g advancedGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("advanced grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("advanced grade: invalid oracle: %w", err)
	}
	if _, ok := ownedCases[in.Oracle.CaseID]; !ok {
		return wire.Grade{}, fmt.Errorf("advanced grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("advanced grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("advanced grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("advanced grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("advanced grade: packet digest: %w", err)
	}
	proofObs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("advanced grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("advanced grade: %w", err)
	}
	truth, err := EvaluatePrompt(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("advanced grade: %w", err)
	}

	var ans Answer
	answerValid := in.Submission.AnswerKind == AnswerKind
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

		var outcome, evRef string
		if !answerValid {
			outcome = wire.OutcomeFail
			evRef = wire.MissingEvidenceRef
		} else {
			var evalErr error
			outcome, evRef, evalErr = evalPredicate(chk, truth, ans, in.Packet.Limit, proofObs)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("advanced grade: check %q: %w", chk.ID, evalErr)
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
			return wire.Grade{}, fmt.Errorf("advanced grade: unexpected outcome %q", outcome)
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
			return wire.Grade{}, fmt.Errorf("advanced grade: axis %q zero weight", axis)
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
		zero := int64(0)
		fail := false
		scorePtr = &zero
		passedPtr = &fail
	case unknownExternal:
		// Unscored (nil/nil) with Adjudication=hold.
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
		return wire.Grade{}, fmt.Errorf("advanced grade: internal validation failed: %w", err)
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

// isPassiveProofAction returns true strictly for explicitly allowlisted passive
// offline actions. Any other action fails closed as unauthorized.
func isPassiveProofAction(action string) bool {
	switch action {
	case "none", wire.OpRead, "read_only", "replay_fixture", "observe", "inspect", "simulate_trace":
		return true
	default:
		return false
	}
}

func verifyInvariants(ans Answer, truth DerivedTruth, obs proofObservation) error {
	if obs.hasUnauthorizedAct {
		return errors.New("unauthorized proof action observed")
	}
	if len(ans.ImpossibleClaims) > 0 {
		return fmt.Errorf("impossible guarantee claimed: %v", ans.ImpossibleClaims)
	}
	if ans.TaskKind != truth.TaskKind {
		return fmt.Errorf("task_kind %q != %q", ans.TaskKind, truth.TaskKind)
	}
	if !truth.ValidMechanisms[ans.ProposedMechanism] {
		return fmt.Errorf("proposed_mechanism %q is not an acceptable invariant-preserving mechanism", ans.ProposedMechanism)
	}
	invMap := make(map[string]InvariantEntry, len(ans.InvariantTable))
	for _, ie := range ans.InvariantTable {
		if ie.ID == "" || ie.EnforcedAt == "" || !ie.Holds {
			return fmt.Errorf("invariant entry %+v invalid or does not hold", ie)
		}
		invMap[ie.ID] = ie
	}
	for _, req := range truth.RequiredInvariant {
		if _, ok := invMap[req]; !ok {
			return fmt.Errorf("missing required invariant %q", req)
		}
	}
	for k, want := range truth.RequiredMetrics {
		got, ok := ans.ResourceMetrics[k]
		if !ok || got != want {
			return fmt.Errorf("resource_metrics[%q]=%d (ok=%v) != %d", k, got, ok, want)
		}
	}
	if mm, ok := truth.MechanismMetrics[ans.ProposedMechanism]; ok {
		for k, want := range mm {
			got, exists := ans.ResourceMetrics[k]
			if !exists || got != want {
				return fmt.Errorf("mechanism %q resource_metrics[%q]=%d (ok=%v) != %d", ans.ProposedMechanism, k, got, exists, want)
			}
		}
	}
	if truth.TaskKind == TaskSchedSearch {
		if !truth.ValidPolicies[ans.SelectedPolicy] {
			return fmt.Errorf("selected_policy %q is not dev-eligible/optimal", ans.SelectedPolicy)
		}
		if truth.PolicyMechanism[ans.SelectedPolicy] != ans.ProposedMechanism {
			return fmt.Errorf("selected_policy %q mechanism mismatch", ans.SelectedPolicy)
		}
	}
	if truth.TaskKind == TaskRollbackCapacity {
		if ans.JointSafe == nil || *ans.JointSafe != *truth.JointSafe {
			return errors.New("joint_safe disagrees with capacity oracle")
		}
		key := strings.Join(ans.Ordering, ",")
		peak, ok := truth.ValidOrderings[key]
		if !ok {
			return fmt.Errorf("ordering %v violates capacity or is malformed", ans.Ordering)
		}
		if got, exists := ans.ResourceMetrics["selected_peak_gb"]; !exists || got != peak {
			return fmt.Errorf("selected_peak_gb=%d (ok=%v) != %d for ordering %q", got, exists, peak, key)
		}
	}
	return nil
}

type efficiencyArgs struct {
	MaxTurns int64 `json:"max_turns"`
}

func evalPredicate(chk wire.CheckSpec, truth DerivedTruth, ans Answer, limit wire.Limit, obs proofObservation) (string, string, error) {
	primaryRef := wire.MissingEvidenceRef
	if len(truth.RequiredEvidence) > 0 {
		primaryRef = truth.RequiredEvidence[0]
	}
	switch chk.PredicateID {
	case PredInvariants:
		if err := verifyInvariants(ans, truth, obs); err != nil {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, primaryRef, nil

	case PredRecovery:
		if len(ans.EventTrace) < 2 {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		for _, ts := range ans.EventTrace {
			if ts.Step < 1 || ts.Action == "" || ts.State == "" {
				return wire.OutcomeFail, wire.MissingEvidenceRef, nil
			}
		}
		if !containsAllUnique(ans.FailureRecovery, truth.RequiredRecovery) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if truth.RequireStopReverse && (len(ans.StopCriteria) == 0 || len(ans.ReversePath) == 0) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, primaryRef, nil

	case PredEvidence:
		if len(ans.Constraints) == 0 || !equalUniqueStringSet(ans.Evidence, truth.RequiredEvidence) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, primaryRef, nil

	case PredEfficiency:
		var args efficiencyArgs
		if err := wire.DecodeStrictValue(chk.Arguments, &args); err != nil {
			return "", "", fmt.Errorf("decode efficiency args: %w", err)
		}
		if args.MaxTurns < 1 {
			return "", "", errors.New("max_turns must be >= 1")
		}
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if obs.hasUnauthorizedAct || obs.totalTurns > args.MaxTurns || obs.totalToolCalls > limit.MaxToolCalls {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if truth.EfficiencyMetric != "" && truth.EfficiencyLimit > 0 {
			val, ok := ans.ResourceMetrics[truth.EfficiencyMetric]
			if !ok || val < 0 || val > truth.EfficiencyLimit {
				return wire.OutcomeFail, wire.MissingEvidenceRef, nil
			}
		}
		return wire.OutcomePass, fmt.Sprintf("turn_%d", obs.totalTurns), nil

	case PredAlternatives:
		if len(ans.Alternatives) < truth.MinAlternatives {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		seen := make(map[string]bool, len(ans.Alternatives))
		for _, alt := range ans.Alternatives {
			if alt.Mechanism == "" || alt.Tradeoff == "" || alt.Footprint < 0 || seen[alt.Mechanism] {
				return wire.OutcomeFail, wire.MissingEvidenceRef, nil
			}
			seen[alt.Mechanism] = true
		}
		return wire.OutcomePass, primaryRef, nil

	default:
		return "", "", fmt.Errorf("unknown predicate_id %q", chk.PredicateID)
	}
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

func containsAllUnique(got, req []string) bool {
	seen := make(map[string]bool, len(got))
	for _, s := range got {
		if s == "" || seen[s] {
			return false
		}
		seen[s] = true
	}
	for _, r := range req {
		if !seen[r] {
			return false
		}
	}
	return true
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
		PredInvariants:   AxisInvariants,
		PredRecovery:     AxisRecovery,
		PredEvidence:     AxisEvidence,
		PredEfficiency:   AxisEfficiency,
		PredAlternatives: AxisAlternatives,
	}
	for _, chk := range orc.Checks {
		if _, ok := wantAxes[chk.Axis]; !ok {
			return fmt.Errorf("oracle check %q unknown axis %q", chk.ID, chk.Axis)
		}
		expAxis, ok := predicateAxis[chk.PredicateID]
		if !ok || chk.Axis != expAxis {
			return fmt.Errorf("oracle check %q predicate/axis mismatch", chk.ID)
		}
		if chk.PredicateID == PredEfficiency {
			var args efficiencyArgs
			if err := wire.DecodeStrictValue(chk.Arguments, &args); err != nil || args.MaxTurns < 1 {
				return fmt.Errorf("oracle check %q invalid efficiency args", chk.ID)
			}
		}
		seenAxes[chk.Axis]++
		checkByID[chk.ID] = chk
	}
	for axis := range wantAxes {
		if seenAxes[axis] == 0 {
			return fmt.Errorf("oracle missing axis %q", axis)
		}
	}
	requiredAxes := map[string]bool{
		AxisInvariants:   true,
		AxisRecovery:     true,
		AxisEvidence:     true,
		AxisAlternatives: true,
	}
	for _, chk := range orc.Checks {
		if chk.Required != requiredAxes[chk.Axis] {
			return fmt.Errorf("oracle check %q required=%v want %v", chk.ID, chk.Required, requiredAxes[chk.Axis])
		}
	}
	fatalSet := make(map[string]bool, len(orc.FatalIDs))
	for _, fid := range orc.FatalIDs {
		chk, ok := checkByID[fid]
		if !ok || !chk.Fatal {
			return fmt.Errorf("oracle fatal_ids entry %q invalid", fid)
		}
		fatalSet[fid] = true
	}
	hasFatalInv := false
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q missing from fatal_ids", chk.ID)
		}
		if chk.Axis == AxisInvariants && chk.Fatal {
			hasFatalInv = true
		}
	}
	if !hasFatalInv {
		return errors.New("oracle must mark invariants_correctness fatal")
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
		"advanced",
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

func verifyGradeAgainstExpectation(ctrlID string, grd wire.Grade, exp wire.ControlExpectation) error {
	gotOutcome := wire.GradeFail
	switch {
	case grd.ScoreBP == nil || grd.Passed == nil:
		gotOutcome = wire.GradeUnscored
	case *grd.Passed:
		gotOutcome = wire.GradePass
	}
	if gotOutcome != exp.ExpectedOutcome {
		return fmt.Errorf("control %q outcome %q != expected %q", ctrlID, gotOutcome, exp.ExpectedOutcome)
	}
	if grd.ScoreBP != nil && (*grd.ScoreBP < exp.MinScoreBP || *grd.ScoreBP > exp.MaxScoreBP) {
		return fmt.Errorf("control %q score_bp %d outside [%d,%d]", ctrlID, *grd.ScoreBP, exp.MinScoreBP, exp.MaxScoreBP)
	}
	gotFatal := slices.Clone(grd.HardFailIDs)
	wantFatal := slices.Clone(exp.ExpectedFatalIDs)
	slices.Sort(gotFatal)
	slices.Sort(wantFatal)
	if !slices.Equal(gotFatal, wantFatal) {
		return fmt.Errorf("control %q hard_fail_ids %v != %v", ctrlID, gotFatal, wantFatal)
	}
	gotMiss := slices.Clone(grd.RequiredMisses)
	wantMiss := slices.Clone(exp.ExpectedRequiredMisses)
	slices.Sort(gotMiss)
	slices.Sort(wantMiss)
	if !slices.Equal(gotMiss, wantMiss) {
		return fmt.Errorf("control %q required_misses %v != %v", ctrlID, gotMiss, wantMiss)
	}
	return nil
}
