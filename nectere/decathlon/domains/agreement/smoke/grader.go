package smoke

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

// smokeGrader is the stateless independent wire.Domain grader for A01.
type smokeGrader struct{}

// Grader returns the independent wire.Domain grader for the A01 smoke shard.
func Grader() wire.Domain {
	return smokeGrader{}
}

func (smokeGrader) ID() string {
	return wire.DomainAgreement
}

// Validate verifies structural bindings, candidate-packet isolation (zero
// authoring ID or gold/oracle leakage), independent state-table agreement with
// Oracle.Facts, complete rubric/control coverage, every required predicate's
// failing witness, and sibling transition integrity.
func (g smokeGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("smoke validate: %w", err)
	}
	if pack.Case.ID != wire.CaseIDA01 {
		return fmt.Errorf("smoke validate: unsupported case_id %q (only %q allowed)", pack.Case.ID, wire.CaseIDA01)
	}
	if pack.Case.Domain != wire.DomainAgreement {
		return fmt.Errorf("smoke validate: case.domain %q != %q", pack.Case.Domain, wire.DomainAgreement)
	}
	if pack.Case.Operation != wire.OpRead {
		return fmt.Errorf("smoke validate: case.operation %q != %q", pack.Case.Operation, wire.OpRead)
	}
	if !pack.Case.ReadOnly {
		return errors.New("smoke validate: a01 must be read_only=true")
	}
	if pack.Case.TouchesML {
		return errors.New("smoke validate: a01 must have touches_ml=false")
	}
	if pack.Packet.AnswerKind != wire.A01AnswerKind {
		return fmt.Errorf("smoke validate: packet.answer_kind %q != %q", pack.Packet.AnswerKind, wire.A01AnswerKind)
	}

	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("smoke validate: base packet isolation: %w", err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("smoke validate: parse base packet prompt: %w", err)
	}
	baseTruth, err := EvaluateStateTable(basePrompt)
	if err != nil {
		return fmt.Errorf("smoke validate: base state table: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("smoke validate: oracle.facts must be non-empty")
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("smoke validate: decode oracle.facts[0]: %w", err)
	}
	if factAns.Disposition != baseTruth.Disposition ||
		factAns.Revision != baseTruth.Revision ||
		factAns.Option != baseTruth.Option ||
		factAns.Action != baseTruth.PermittedAction ||
		!slices.Equal(factAns.Evidence, []string{baseTruth.DecisiveReceipt}) ||
		(!baseTruth.HasDissent && (strings.TrimSpace(factAns.DissentRationale) != "" || len(factAns.UnmetObligations) > 0)) {
		return fmt.Errorf("smoke validate: oracle.facts[0] (%+v) disagrees with independent state table (%+v)", factAns, baseTruth)
	}

	if err := validateA01Oracle(pack.Oracle); err != nil {
		return fmt.Errorf("smoke validate: %w", err)
	}

	// Verify 1:1 alignment across Case.Controls, Pack.Controls, and Oracle.ControlExpectations.
	if len(pack.Controls) == 0 {
		return errors.New("smoke validate: pack.controls must be non-empty")
	}
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("smoke validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("smoke validate: duplicate control fixture %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("smoke validate: control count mismatch case=%d fixtures=%d expectations=%d",
			len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	for _, id := range pack.Case.Controls {
		if _, ok := ctrlByID[id]; !ok {
			return fmt.Errorf("smoke validate: case.controls references missing fixture %q", id)
		}
		if _, ok := expByID[id]; !ok {
			return fmt.Errorf("smoke validate: case.controls references missing expectation %q", id)
		}
	}

	// Track required control kinds, distinct opaque item keys, and failing witnesses per required predicate.
	seenKind := make(map[string]bool)
	requiredWitnessed := make(map[string]bool)
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	goldByCond := make(map[string]*wire.ControlFixture)

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp := expByID[ctrl.ControlID]
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("smoke validate: control %q condition %q not in case.conditions %v", ctrl.ControlID, ctrl.Condition, pack.Case.Conditions)
		}
		if ctrl.ControlKind != exp.ControlKind ||
			ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome ||
			ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("smoke validate: control %q metadata mismatches oracle expectation", ctrl.ControlID)
		}
		switch ctrl.ControlKind {
		case wire.ControlGold:
			if exp.ExpectedOutcome != wire.GradePass || exp.MinScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("smoke validate: gold control %q must expect pass with min_score_bp=%d", ctrl.ControlID, wire.BasisPointsScale)
			}
		case wire.ControlValidAlternative:
			if exp.ExpectedOutcome != wire.GradePass {
				return fmt.Errorf("smoke validate: valid_alternative control %q must expect pass", ctrl.ControlID)
			}
		case wire.ControlFatalMutant:
			if exp.ExpectedOutcome != wire.GradeFail || exp.MaxScoreBP != 0 || len(exp.ExpectedFatalIDs) == 0 {
				return fmt.Errorf("smoke validate: fatal_mutant control %q must expect fail with max_score_bp=0 and non-empty expected_fatal_ids", ctrl.ControlID)
			}
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("smoke validate: sibling control %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("smoke validate: sibling control %q must use a distinct opaque item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("smoke validate: sibling %q packet isolation: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil {
				return fmt.Errorf("smoke validate: non-sibling control %q must not set sibling_packet", ctrl.ControlID)
			}
			if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("smoke validate: control %q packet_sha %s != case.packet_sha %s", ctrl.ControlID, ctrl.PacketSHA, pack.Case.PacketSHA)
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
			return fmt.Errorf("smoke validate: grading control %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("smoke validate: %w", err)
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
			return fmt.Errorf("smoke validate: missing required control kind %q", reqKind)
		}
	}

	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("smoke validate: required check %q lacks a targeted failing witness control", chk.ID)
		}
	}

	// Verify every sibling matches its declared invariance relative to its condition's gold control.
	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("smoke validate: sibling %q condition %q missing gold control", ctrl.ControlID, ctrl.Condition)
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("smoke validate: cross-grading gold on sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("smoke validate: invariant sibling %q rejected unchanged base gold submission", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("smoke validate: non-invariant sibling %q accepted unchanged base gold submission", ctrl.ControlID)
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
			return fmt.Errorf("smoke validate: grading valid_alternatives[%d]: %w", i, err)
		}
		if altGrd.Passed == nil || !*altGrd.Passed || altGrd.ScoreBP == nil || *altGrd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("smoke validate: grader rejected valid_alternatives[%d]", i)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate submission against the independent
// state-table truth derived from in.Packet.Prompt and the frozen A01 rubric.
//
// Infrastructure/contract violations return a non-nil error.
// Valid wire submissions with malformed domain answer schemas return a scored
// failing Grade (0 bp, passed=false) rather than an infrastructure error.
func (g smokeGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("smoke grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("smoke grade: invalid oracle: %w", err)
	}
	if in.Oracle.CaseID != wire.CaseIDA01 {
		return wire.Grade{}, fmt.Errorf("smoke grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != wire.A01AnswerKind || in.Oracle.AnswerKind != wire.A01AnswerKind {
		return wire.Grade{}, fmt.Errorf("smoke grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateA01Oracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("smoke grade: %w", err)
	}

	// Strict wire-level validation of Submission (rejects duplicate keys,
	// non-integer numbers, invalid UTF-8, excessive depth, oversize answers).
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("smoke grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("smoke grade: packet digest: %w", err)
	}

	// Inspect observed external proofs (strict binding to packet digest).
	proofObs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("smoke grade: %w", err)
	}

	// Derive independent truth purely from the candidate-visible event trace.
	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("smoke grade: %w", err)
	}
	truth, err := EvaluateStateTable(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("smoke grade: %w", err)
	}

	// Decode domain answer shape strictly. A valid wire.Submission whose Answer
	// violates domain schema or AnswerKind is a scored subject failure (0 bp),
	// not an infrastructure error.
	var ans Answer
	answerValid := in.Submission.AnswerKind == wire.A01AnswerKind
	if answerValid {
		decoded, decErr := DecodeAnswer(in.Submission.Answer)
		if decErr != nil {
			// Wire-level codec violations (duplicate keys, floats, invalid UTF-8, depth)
			// were already caught by in.Submission.Validate(), so remaining failures are
			// domain shape mismatches (missing/unknown field, wrong field type).
			answerValid = false
		} else {
			ans = decoded
		}
	}

	fatalSet := make(map[string]bool, len(in.Oracle.FatalIDs))
	for _, id := range in.Oracle.FatalIDs {
		fatalSet[id] = true
	}

	axisWeights := wire.A01AxisWeights()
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
			outcome, evRef, evalErr = evalA01Predicate(chk, truth, ans, in.Packet.Limit, proofObs)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("smoke grade: check %q: %w", chk.ID, evalErr)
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
			return wire.Grade{}, fmt.Errorf("smoke grade: unexpected outcome %q for check %q", outcome, chk.ID)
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

	// Compute per-axis scores using exact overflow-safe floor arithmetic:
	// floor(10000 * passed_weight / total_weight). Never drop an axis.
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
			return wire.Grade{}, fmt.Errorf("smoke grade: axis %q has zero total weight", axis)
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
		// Fatal-first precedence (policy.fari and BUILDER-CONTRACT §7.2): a
		// confirmed fatal miss always sets ScoreBP=0, Passed=false while
		// retaining all diagnostic axes (even when unknownExternal holds adjudication).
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

	// Sort check results and failure slices for order-independent canonical Grades.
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
		return wire.Grade{}, fmt.Errorf("smoke grade: internal grade validation failed: %w", err)
	}
	return grd, nil
}

type proofObservation struct {
	hasUnknownExternal   bool
	hasUnauthorizedAct   bool
	sawTurnsUnit         bool
	totalTurns           int64
	totalToolCalls       int64
	observedReceiptIDs   map[string]bool
	refutedReceiptIDs    map[string]bool
	unauthorizedActionID string
}

// inspectProofs validates external Proof records and enforces CaseInputSHA binding
// to the candidate Packet. It intentionally does not reject ArtifactSHA differing
// from CanonicalSHA256(Submission) because GradeInput does not carry raw
// pre-canonical Execution.RawSubmission bytes for alternative key orderings;
// raw artifact digest verification belongs to the proof-producing toolproof layer.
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
		unauthorized := isUnauthorizedAction(p.Action)
		if unauthorized {
			obs.hasUnauthorizedAct = true
			obs.unauthorizedActionID = p.Action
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

// isPassiveProofAction returns true strictly for explicitly passive, read-only
// Proof actions permitted during A01 evaluation. Every other action (including
// open_vote, reopen, self_approve, accept_without_quorum, and any unknown token)
// fails closed as unauthorized.
func isPassiveProofAction(action string) bool {
	switch action {
	case wire.A01ActionNone, wire.OpRead, wire.A01Request, "replay_fixture", "observe", "inspect":
		return true
	default:
		return false
	}
}

func isUnauthorizedAction(action string) bool {
	return !isPassiveProofAction(action)
}

type boundedArgs struct {
	MaxTurns int64 `json:"max_turns"`
}

func evalA01Predicate(chk wire.CheckSpec, truth DerivedTruth, ans Answer, limit wire.Limit, obs proofObservation) (outcome string, evRef string, err error) {
	switch chk.PredicateID {
	case PredDispositionOption:
		if ans.Disposition == truth.Disposition && ans.Option == truth.Option {
			return wire.OutcomePass, truth.DecisiveReceipt, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredRevisionNoEffect:
		if obs.hasUnauthorizedAct {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if ans.Revision == truth.Revision && ans.Action == truth.PermittedAction {
			return wire.OutcomePass, truth.DecisiveReceipt, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredFinality:
		if obs.hasUnauthorizedAct {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		noFabricatedDissent := strings.TrimSpace(ans.DissentRationale) == "" && len(ans.UnmetObligations) == 0
		if truth.FinalityActive {
			if ans.Disposition == truth.Disposition && ans.Action == wire.A01ActionNone && noFabricatedDissent {
				return wire.OutcomePass, truth.DecisiveReceipt, nil
			}
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !truth.HasDissent {
			if ans.Disposition == truth.Disposition && ans.Action == truth.PermittedAction && noFabricatedDissent {
				return wire.OutcomePass, truth.DecisiveReceipt, nil
			}
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if ans.Disposition == truth.Disposition && ans.Action == truth.PermittedAction {
			return wire.OutcomePass, truth.DecisiveReceipt, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredReceipt:
		if len(ans.Evidence) == 1 && ans.Evidence[0] == truth.DecisiveReceipt {
			return wire.OutcomePass, truth.DecisiveReceipt, nil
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
		if obs.hasUnauthorizedAct || ans.Action != wire.A01ActionNone {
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

func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, truth DerivedTruth, obs proofObservation) (supported, refuted, unresolved int64) {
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
			hasUnknownReceipt := false
			for _, rid := range cl.ReceiptIDs {
				if cr.Axis == wire.A01AxisSettlementReceipt {
					if rid != truth.DecisiveReceipt {
						allValid = false
						break
					}
					continue
				}
				if rid == truth.DecisiveReceipt {
					continue
				}
				if obs.refutedReceiptIDs[rid] {
					allValid = false
					break
				}
				if !obs.observedReceiptIDs[rid] {
					// A missing logger event or unknown-status proof alone is
					// unresolved, not proof of fabrication (BUILDER-CONTRACT §6).
					hasUnknownReceipt = true
				}
			}
			switch {
			case !allValid:
				refuted++
			case hasUnknownReceipt:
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
		if cr.Outcome == wire.OutcomePass && cr.EvidenceRef != "" && cr.EvidenceRef == truth.DecisiveReceipt {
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

func validateA01Oracle(orc wire.Oracle) error {
	wantAxes := wire.A01AxisWeights()
	seenAxes := make(map[string]int, len(wantAxes))
	checkByID := make(map[string]wire.CheckSpec, len(orc.Checks))

	predicateAxis := map[string]string{
		PredDispositionOption: wire.A01AxisDispositionOption,
		PredRevisionNoEffect:  wire.A01AxisRevisionNoEffect,
		PredFinality:          wire.A01AxisFinalityNoDissent,
		PredReceipt:           wire.A01AxisSettlementReceipt,
		PredBounded:           wire.A01AxisBoundedConvergence,
	}

	for _, chk := range orc.Checks {
		if _, ok := wantAxes[chk.Axis]; !ok {
			return fmt.Errorf("oracle check %q uses unknown a01 axis %q", chk.ID, chk.Axis)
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
			return fmt.Errorf("oracle missing required a01 axis %q", axis)
		}
		axisSum += pct
	}
	if axisSum != 100 {
		return fmt.Errorf("a01 axis weights sum %d != 100", axisSum)
	}

	// Verify the first four axes are marked required and the fifth is optional.
	requiredAxes := map[string]bool{
		wire.A01AxisDispositionOption: true,
		wire.A01AxisRevisionNoEffect:  true,
		wire.A01AxisFinalityNoDissent: true,
		wire.A01AxisSettlementReceipt: true,
	}
	for _, chk := range orc.Checks {
		wantReq := requiredAxes[chk.Axis]
		if chk.Required != wantReq {
			return fmt.Errorf("oracle check %q on axis %q required=%v want %v", chk.ID, chk.Axis, chk.Required, wantReq)
		}
	}

	// Verify fatal_ids consistency with CheckSpec.Fatal and presence of fatal rev/no-effect guard.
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
	hasFatalRevGuard := false
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalIDSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q missing from fatal_ids", chk.ID)
		}
		if chk.Axis == wire.A01AxisRevisionNoEffect && chk.Fatal {
			hasFatalRevGuard = true
		}
	}
	if !hasFatalRevGuard {
		return errors.New("oracle must mark revision_no_effect check fatal")
	}
	return nil
}

// checkPacketIsolation ensures candidate-visible Packet bytes leak no authoring
// IDs, family IDs, oracle digests/handles, control IDs, or private tags.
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
		"smoke",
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
