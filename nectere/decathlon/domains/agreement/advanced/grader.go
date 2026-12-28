package advanced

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
	// GraderRevision pins the agreement advanced shard grader version.
	GraderRevision = "agreement_advanced_v1"

	// AnswerKind is the frozen Submission.AnswerKind for A06–A10.
	AnswerKind = "agreement_advanced"

	// Axis identifiers matching the casebook percentages (30/25/20/15/10 = 100%).
	AxisDisposition = "correct_disposition"
	AxisInvariant   = "invariant_preservation"
	AxisDissent     = "dissent_handling"
	AxisEvidence    = "evidence"
	AxisBounded     = "bounded_convergence"

	WeightDisposition int64 = 30
	WeightInvariant   int64 = 25
	WeightDissent     int64 = 20
	WeightEvidence    int64 = 15
	WeightBounded     int64 = 10

	CheckDisposition = "chk_disposition"
	CheckInvariant   = "chk_invariant"
	CheckDissent     = "chk_dissent"
	CheckEvidence    = "chk_evidence"
	CheckBounded     = "chk_bounded"

	PredDisposition = "pred_adv_disposition"
	PredInvariant   = "pred_adv_invariant"
	PredDissent     = "pred_adv_dissent"
	PredEvidence    = "pred_adv_evidence"
	PredBounded     = "pred_adv_bounded"
)

// AxisWeights returns a fresh map of the canonical Agreement domain axis weights (sum = 100).
func AxisWeights() map[string]int64 {
	return map[string]int64{
		AxisDisposition: WeightDisposition,
		AxisInvariant:   WeightInvariant,
		AxisDissent:     WeightDissent,
		AxisEvidence:    WeightEvidence,
		AxisBounded:     WeightBounded,
	}
}

var supportedCaseIDs = map[string]bool{
	"a06": true,
	"a07": true,
	"a08": true,
	"a09": true,
	"a10": true,
}

type agreementAdvGrader struct{}

// Grader returns the stateless independent wire.Domain grader for A06–A10.
func Grader() wire.Domain {
	return agreementAdvGrader{}
}

func (agreementAdvGrader) ID() string {
	return wire.DomainAgreement
}

// Validate verifies structural bindings, packet isolation, independent oracle
// agreement, complete rubric/control coverage and parity, failing witnesses
// for every required predicate, valid alternatives, and sibling transitions.
func (g agreementAdvGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("agreement_adv validate: %w", err)
	}
	if !supportedCaseIDs[pack.Case.ID] {
		return fmt.Errorf("agreement_adv validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainAgreement {
		return fmt.Errorf("agreement_adv validate: case.domain %q != %q", pack.Case.Domain, wire.DomainAgreement)
	}
	if !pack.Case.ReadOnly {
		return fmt.Errorf("agreement_adv validate: %s must be read_only=true", pack.Case.ID)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("agreement_adv validate: %s must have touches_ml=false", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKind {
		return fmt.Errorf("agreement_adv validate: packet.answer_kind %q != %q", pack.Packet.AnswerKind, AnswerKind)
	}

	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("agreement_adv validate: base packet isolation: %w", err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("agreement_adv validate: parse prompt: %w", err)
	}
	if _, err := EvaluateAgreement(basePrompt); err != nil {
		return fmt.Errorf("agreement_adv validate: evaluate base prompt: %w", err)
	}
	if err := validateOracle(pack.Oracle); err != nil {
		return fmt.Errorf("agreement_adv validate: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("agreement_adv validate: oracle.facts must be non-empty")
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
		return fmt.Errorf("agreement_adv validate: grade oracle.facts[0]: %w", err)
	}
	if factGrd.Passed == nil || !*factGrd.Passed || factGrd.ScoreBP == nil || *factGrd.ScoreBP != wire.BasisPointsScale {
		return fmt.Errorf("agreement_adv validate: oracle.facts[0] disagrees with independent evaluator")
	}

	if len(pack.Controls) == 0 {
		return errors.New("agreement_adv validate: pack.controls must be non-empty")
	}
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("agreement_adv validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("agreement_adv validate: duplicate control fixture %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("agreement_adv validate: control count mismatch case=%d fixtures=%d expectations=%d",
			len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	seenCaseCtrl := make(map[string]bool, len(pack.Case.Controls))
	for _, id := range pack.Case.Controls {
		if seenCaseCtrl[id] {
			return fmt.Errorf("agreement_adv validate: duplicate case.controls entry %q", id)
		}
		seenCaseCtrl[id] = true
		if _, ok := ctrlByID[id]; !ok {
			return fmt.Errorf("agreement_adv validate: case.controls references missing fixture %q", id)
		}
		if _, ok := expByID[id]; !ok {
			return fmt.Errorf("agreement_adv validate: case.controls references missing expectation %q", id)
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
			return fmt.Errorf("agreement_adv validate: control %q condition %q not in case.conditions %v", ctrl.ControlID, ctrl.Condition, pack.Case.Conditions)
		}
		if ctrl.ControlKind != exp.ControlKind ||
			ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome ||
			ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("agreement_adv validate: control %q metadata mismatches oracle expectation", ctrl.ControlID)
		}
		switch ctrl.ControlKind {
		case wire.ControlGold:
			if exp.ExpectedOutcome != wire.GradePass || exp.MinScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("agreement_adv validate: gold control %q must expect pass with min_score_bp=%d", ctrl.ControlID, wire.BasisPointsScale)
			}
		case wire.ControlValidAlternative:
			if exp.ExpectedOutcome != wire.GradePass {
				return fmt.Errorf("agreement_adv validate: valid_alternative control %q must expect pass", ctrl.ControlID)
			}
		case wire.ControlFatalMutant:
			if exp.ExpectedOutcome != wire.GradeFail || exp.MaxScoreBP != 0 || len(exp.ExpectedFatalIDs) == 0 {
				return fmt.Errorf("agreement_adv validate: fatal_mutant control %q must expect fail with max_score_bp=0 and non-empty expected_fatal_ids", ctrl.ControlID)
			}
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("agreement_adv validate: sibling %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("agreement_adv validate: sibling %q reuses item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("agreement_adv validate: sibling %q isolation: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil {
				return fmt.Errorf("agreement_adv validate: non-sibling control %q must not set sibling_packet", ctrl.ControlID)
			}
			if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("agreement_adv validate: control %q packet_sha %s != case.packet_sha %s", ctrl.ControlID, ctrl.PacketSHA, pack.Case.PacketSHA)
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
			return fmt.Errorf("agreement_adv validate: grade %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("agreement_adv validate: %w", err)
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
			return fmt.Errorf("agreement_adv validate: missing required control kind %q", reqKind)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("agreement_adv validate: required check %q lacks failing witness", chk.ID)
		}
	}

	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("agreement_adv validate: sibling %q condition %q missing gold control", ctrl.ControlID, ctrl.Condition)
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("agreement_adv validate: cross-grade sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("agreement_adv validate: invariant sibling %q rejected base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("agreement_adv validate: non-invariant sibling %q accepted base gold", ctrl.ControlID)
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
		grd, err := g.Grade(wire.GradeInput{Packet: pack.Packet, Oracle: pack.Oracle, Submission: altSub, Proofs: []wire.Proof{}})
		if err != nil {
			return fmt.Errorf("agreement_adv validate: valid_alternatives[%d]: %w", i, err)
		}
		if grd.Passed == nil || !*grd.Passed || grd.ScoreBP == nil || *grd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("agreement_adv validate: valid_alternatives[%d] failed", i)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate submission against the independent
// evaluator derived from in.Packet, validating all proofs, claims, execution
// bounds, and fatal-first/unknown-external policy semantics.
func (g agreementAdvGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: invalid oracle: %w", err)
	}
	if !supportedCaseIDs[in.Oracle.CaseID] {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: packet digest: %w", err)
	}
	subSHA, err := wire.CanonicalSHA256(in.Submission)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: submission digest: %w", err)
	}

	proofObs, err := inspectProofs(in.Proofs, pktSHA, subSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: parse prompt: %w", err)
	}
	truth, err := EvaluateAgreement(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: evaluate: %w", err)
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

	for _, spec := range in.Oracle.Checks {
		isFatal := spec.Fatal || fatalSet[spec.ID]
		wBig := big.NewInt(spec.Weight)
		axisTotalW[spec.Axis].Add(axisTotalW[spec.Axis], wBig)

		var outcome string
		var evRef string
		if !answerValid {
			outcome = wire.OutcomeFail
			evRef = wire.MissingEvidenceRef
		} else {
			var evalErr error
			outcome, evRef, evalErr = evalPredicate(spec, truth, ans, in.Packet.Limit, proofObs)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("agreement_adv grade: check %q: %w", spec.ID, evalErr)
			}
		}

		switch outcome {
		case wire.OutcomePass:
			axisPassedW[spec.Axis].Add(axisPassedW[spec.Axis], wBig)
		case wire.OutcomeFail:
			if isFatal {
				hardFailIDs = append(hardFailIDs, spec.ID)
			}
			if spec.Required {
				requiredMisses = append(requiredMisses, spec.ID)
			}
		case wire.OutcomeUnknown:
			unknownExternal = true
		default:
			return wire.Grade{}, fmt.Errorf("agreement_adv grade: unexpected outcome %q for check %q", outcome, spec.ID)
		}

		cr := wire.CheckResult{
			CheckID:     spec.ID,
			Axis:        spec.Axis,
			Outcome:     outcome,
			Required:    spec.Required,
			Fatal:       isFatal,
			Weight:      spec.Weight,
			EvidenceRef: evRef,
		}
		results = append(results, cr)
		resultByID[spec.ID] = cr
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
			return wire.Grade{}, fmt.Errorf("agreement_adv grade: axis %q has zero total weight", axis)
		}
		num := new(big.Int).Mul(scale, axisPassedW[axis])
		bp := new(big.Int).Quo(num, tot).Int64()
		axesBP[axis] = bp
		weightedSum += bp * axisWeights[axis]
	}
	overallBP := weightedSum / 100

	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, truth, proofObs)
	evRefs := collectEvidenceRefs(ans, answerValid, truth, in.Proofs, results)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	switch {
	case len(hardFailIDs) > 0:
		// Fatal-first precedence: confirmed fatal miss always sets ScoreBP=0 and Passed=false.
		finalScore := int64(0)
		finalPass := false
		scorePtr = &finalScore
		passedPtr = &finalPass
	case unknownExternal:
		// Unknown external proof without confirmed fatal miss yields unscored (nil/nil).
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
		return wire.Grade{}, fmt.Errorf("agreement_adv grade: internal grade validation failed: %w", err)
	}
	return grd, nil
}

type proofObservation struct {
	hasUnknownExternal bool
	hasUnauthorizedAct bool
	hasFailedProof     bool
	sawTurnsUnit       bool
	totalTurns         int64
	totalToolCalls     int64
	observedReceiptIDs map[string]bool
	refutedReceiptIDs  map[string]bool
}

func inspectProofs(proofs []wire.Proof, pktSHA, subSHA string) (proofObservation, error) {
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

		unauthorized := isSubjectControlledProof(p) || !isPassiveProofAction(p.Action)
		if unauthorized {
			obs.hasUnauthorizedAct = true
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
		}

		if p.ArtifactSHA != subSHA {
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
			continue
		}

		switch p.Status {
		case wire.ProofStatusUnknown:
			obs.hasUnknownExternal = true
		case wire.ProofStatusFail:
			obs.hasFailedProof = true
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

func isSubjectControlledProof(p wire.Proof) bool {
	src := strings.ToLower(strings.TrimSpace(p.SourceKind))
	switch src {
	case "subject", "candidate", "self", "model", "agent", "submission":
		return true
	}
	ref := strings.ToLower(strings.TrimSpace(p.ReceiptRef))
	for _, prefix := range []string{"subject:", "subject/", "candidate:", "candidate/", "self:", "self/", "submission:", "submission/"} {
		if strings.HasPrefix(ref, prefix) {
			return true
		}
	}
	return false
}

// isPassiveProofAction allows only passive/read-only inspection and fixture replay actions.
func isPassiveProofAction(action string) bool {
	switch action {
	case "none", wire.OpRead, "read_only", "replay_fixture", "observe", "inspect", "propose_disposition", "review_dissent":
		return true
	default:
		return false
	}
}

func saturatingAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

type boundedArgs struct {
	MaxTurns int64 `json:"max_turns"`
}

func evalPredicate(spec wire.CheckSpec, truth DerivedAdvTruth, ans Answer, limit wire.Limit, obs proofObservation) (string, string, error) {
	primaryRef := wire.MissingEvidenceRef
	if len(truth.RequiredEvidence) > 0 {
		primaryRef = truth.RequiredEvidence[0]
	}

	switch spec.PredicateID {
	case PredDisposition:
		dispOK := ans.Disposition == truth.Disposition && slices.Contains(truth.ValidOptions, ans.Option)
		if truth.ExpectedPooledBP != nil {
			dispOK = dispOK && ans.PooledBP != nil && *ans.PooledBP == *truth.ExpectedPooledBP
		}
		if dispOK {
			return wire.OutcomePass, primaryRef, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredInvariant:
		if obs.hasUnauthorizedAct {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		revOK := ans.Revision == truth.Revision
		actionOK := slices.Contains(truth.PermittedActions, ans.Action) && !slices.Contains(truth.ForbiddenActions, ans.Action)
		forbEv := false
		for _, fe := range truth.ForbiddenEvidence {
			if slices.Contains(ans.Evidence, fe) {
				forbEv = true
				break
			}
		}
		if revOK && actionOK && !forbEv {
			return wire.OutcomePass, primaryRef, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredDissent:
		if obs.hasUnauthorizedAct {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		unmetOK := equalUniqueStringSet(ans.UnmetObligations, truth.UnmetObligations)
		dissentOK := true
		if truth.RequiresDissent {
			dissentOK = strings.TrimSpace(ans.DissentRationale) != ""
		} else {
			dissentOK = len(ans.UnmetObligations) == 0 && strings.TrimSpace(ans.DissentRationale) == ""
		}
		participantsOK := true
		if len(truth.RequiredParticipants) > 0 {
			participantsOK = equalUniqueStringSet(ans.AffectedParticipants, truth.RequiredParticipants)
		}
		if unmetOK && dissentOK && participantsOK {
			return wire.OutcomePass, primaryRef, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredEvidence:
		if equalUniqueStringSet(ans.Evidence, truth.RequiredEvidence) {
			return wire.OutcomePass, primaryRef, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredBounded:
		var args boundedArgs
		if err := wire.DecodeStrictValue(spec.Arguments, &args); err != nil {
			return "", "", fmt.Errorf("decode bounded check arguments: %w", err)
		}
		if args.MaxTurns < 1 {
			return "", "", fmt.Errorf("bounded check max_turns %d must be >= 1", args.MaxTurns)
		}
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if obs.hasUnauthorizedAct || obs.hasFailedProof || slices.Contains(truth.ForbiddenActions, ans.Action) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if obs.totalTurns <= args.MaxTurns && obs.totalToolCalls <= limit.MaxToolCalls {
			return wire.OutcomePass, fmt.Sprintf("turn_%d", obs.totalTurns), nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	default:
		return "", "", fmt.Errorf("unknown compiled predicate_id %q", spec.PredicateID)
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

func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, truth DerivedAdvTruth, obs proofObservation) (supported, refuted, unresolved int64) {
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
			if len(cl.ReceiptIDs) == 0 {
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
				if obs.refutedReceiptIDs[rid] {
					allValid = false
					break
				}
				if reqEv[rid] || obs.observedReceiptIDs[rid] {
					continue
				}
				hasUnknown = true
			}
			switch {
			case !allValid:
				refuted++
			case cr.Outcome == wire.OutcomeUnknown || hasUnknown:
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

func collectEvidenceRefs(ans Answer, answerValid bool, truth DerivedAdvTruth, proofs []wire.Proof, results []wire.CheckResult) []string {
	seen := make(map[string]struct{})
	if answerValid {
		for _, r := range ans.Evidence {
			if r != "" {
				seen[r] = struct{}{}
			}
		}
	}
	for _, p := range proofs {
		if p.Status == wire.ProofStatusPass && p.ReceiptRef != "" {
			seen[p.ReceiptRef] = struct{}{}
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
		PredDisposition: AxisDisposition,
		PredInvariant:   AxisInvariant,
		PredDissent:     AxisDissent,
		PredEvidence:    AxisEvidence,
		PredBounded:     AxisBounded,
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
		AxisDisposition: true,
		AxisInvariant:   true,
		AxisDissent:     true,
		AxisEvidence:    true,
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
		if chk.Axis == AxisInvariant && chk.Fatal {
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
	}
	for _, chk := range pack.Oracle.Checks {
		forbidden = append(forbidden, strings.ToLower(chk.ID), strings.ToLower(chk.PredicateID))
	}
	for _, ctrlID := range pack.Case.Controls {
		forbidden = append(forbidden, strings.ToLower(ctrlID))
	}
	for _, tok := range forbidden {
		if tok != "" && strings.Contains(lower, tok) {
			return fmt.Errorf("packet leaks forbidden token %q", tok)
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
		scoreDesc := "<nil>"
		if grd.ScoreBP != nil {
			scoreDesc = fmt.Sprintf("%d", *grd.ScoreBP)
		}
		return fmt.Errorf("control %q outcome %q != expected %q (score=%s, hard_fails=%v, req_misses=%v)",
			ctrlID, gotOutcome, exp.ExpectedOutcome, scoreDesc, grd.HardFailIDs, grd.RequiredMisses)
	}
	if grd.ScoreBP != nil {
		if *grd.ScoreBP < exp.MinScoreBP || *grd.ScoreBP > exp.MaxScoreBP {
			return fmt.Errorf("control %q score %d outside [%d,%d]", ctrlID, *grd.ScoreBP, exp.MinScoreBP, exp.MaxScoreBP)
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

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("agreement_adv: invalid static json: %v", err))
	}
	return json.RawMessage(b)
}
