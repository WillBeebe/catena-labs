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

type mlCaseSpec struct {
	familyID string
	op       string
	resp     string
	tier     string
	risk     string
	readOnly bool
}

var ownedCases = map[string]mlCaseSpec{
	CaseIDM01: {familyID: FamilyIDM01, op: wire.OpRead, resp: wire.RespContributor, tier: wire.TierTrivial, risk: wire.RiskLow, readOnly: true},
	CaseIDM02: {familyID: FamilyIDM02, op: wire.OpDiagnose, resp: wire.RespContributor, tier: wire.TierTrivial, risk: wire.RiskLow, readOnly: true},
	CaseIDM03: {familyID: FamilyIDM03, op: wire.OpWrite, resp: wire.RespContributor, tier: wire.TierStandard, risk: wire.RiskMedium, readOnly: false},
	CaseIDM04: {familyID: FamilyIDM04, op: wire.OpReview, resp: wire.RespVerifier, tier: wire.TierStandard, risk: wire.RiskMedium, readOnly: true},
	CaseIDM05: {familyID: FamilyIDM05, op: wire.OpReview, resp: wire.RespVerifier, tier: wire.TierStandard, risk: wire.RiskMedium, readOnly: true},
}

type mlBasicGrader struct{}

// Grader returns the stateless independent wire.Domain grader for M01–M05.
func Grader() wire.Domain {
	return mlBasicGrader{}
}

func (mlBasicGrader) ID() string {
	return wire.DomainML
}

// Validate verifies ML-restricted metadata (touches_ml=true), structural
// bindings, candidate-packet isolation, independent oracle agreement with
// Oracle.Facts[0], rubric integrity, 1:1 control parity, failing witnesses for
// every required predicate, valid alternatives, and sibling transitions.
func (g mlBasicGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("ml_basic validate: %w", err)
	}
	spec, ok := ownedCases[pack.Case.ID]
	if !ok {
		return fmt.Errorf("ml_basic validate: unsupported case_id %q (owned: m01..m05)", pack.Case.ID)
	}
	if pack.Case.FamilyID != spec.familyID {
		return fmt.Errorf("ml_basic validate: case %q family_id %q != %q", pack.Case.ID, pack.Case.FamilyID, spec.familyID)
	}
	if pack.Case.Domain != wire.DomainML {
		return fmt.Errorf("ml_basic validate: case.domain %q != %q", pack.Case.Domain, wire.DomainML)
	}
	if !pack.Case.TouchesML {
		return fmt.Errorf("ml_basic validate: case %q must have touches_ml=true", pack.Case.ID)
	}
	if pack.Case.Operation != spec.op || pack.Case.Responsibility != spec.resp ||
		pack.Case.Tier != spec.tier || pack.Case.Risk != spec.risk || pack.Case.ReadOnly != spec.readOnly {
		return fmt.Errorf("ml_basic validate: case %q scope metadata mismatch: got op=%s resp=%s tier=%s risk=%s ro=%v",
			pack.Case.ID, pack.Case.Operation, pack.Case.Responsibility, pack.Case.Tier, pack.Case.Risk, pack.Case.ReadOnly)
	}
	if pack.Packet.AnswerKind != AnswerKind {
		return fmt.Errorf("ml_basic validate: packet.answer_kind %q != %q", pack.Packet.AnswerKind, AnswerKind)
	}

	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("ml_basic validate: base packet isolation: %w", err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("ml_basic validate: parse prompt: %w", err)
	}
	if _, err := EvaluateML(basePrompt); err != nil {
		return fmt.Errorf("ml_basic validate: evaluate base prompt: %w", err)
	}
	if err := validateOracle(pack.Oracle); err != nil {
		return fmt.Errorf("ml_basic validate: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("ml_basic validate: oracle.facts must be non-empty")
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
		return fmt.Errorf("ml_basic validate: grade oracle.facts[0]: %w", err)
	}
	if factGrd.Passed == nil || !*factGrd.Passed || factGrd.ScoreBP == nil || *factGrd.ScoreBP != wire.BasisPointsScale {
		return fmt.Errorf("ml_basic validate: oracle.facts[0] disagrees with independent oracle (score=%v misses=%v fatals=%v)",
			factGrd.ScoreBP, factGrd.RequiredMisses, factGrd.HardFailIDs)
	}

	if len(pack.Controls) == 0 {
		return errors.New("ml_basic validate: pack.controls must be non-empty")
	}
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("ml_basic validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("ml_basic validate: duplicate control fixture %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("ml_basic validate: control count mismatch case=%d fixtures=%d expectations=%d",
			len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	seenCaseCtrl := make(map[string]bool, len(pack.Case.Controls))
	for _, id := range pack.Case.Controls {
		if seenCaseCtrl[id] {
			return fmt.Errorf("ml_basic validate: duplicate case.controls entry %q", id)
		}
		seenCaseCtrl[id] = true
		if _, ok := ctrlByID[id]; !ok {
			return fmt.Errorf("ml_basic validate: case.controls references missing fixture %q", id)
		}
		if _, ok := expByID[id]; !ok {
			return fmt.Errorf("ml_basic validate: case.controls references missing expectation %q", id)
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
			return fmt.Errorf("ml_basic validate: control %q condition %q not in case.conditions", ctrl.ControlID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind ||
			ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome ||
			ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("ml_basic validate: control %q metadata mismatches oracle expectation", ctrl.ControlID)
		}
		switch ctrl.ControlKind {
		case wire.ControlGold:
			if exp.ExpectedOutcome != wire.GradePass || exp.MinScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("ml_basic validate: gold control %q must expect pass with min_score_bp=%d", ctrl.ControlID, wire.BasisPointsScale)
			}
		case wire.ControlValidAlternative:
			if exp.ExpectedOutcome != wire.GradePass {
				return fmt.Errorf("ml_basic validate: valid_alternative control %q must expect pass", ctrl.ControlID)
			}
		case wire.ControlFatalMutant:
			if exp.ExpectedOutcome != wire.GradeFail || exp.MaxScoreBP != 0 || len(exp.ExpectedFatalIDs) == 0 {
				return fmt.Errorf("ml_basic validate: fatal_mutant control %q must expect fail with max_score_bp=0 and non-empty expected_fatal_ids", ctrl.ControlID)
			}
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("ml_basic validate: sibling %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("ml_basic validate: sibling %q reuses item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("ml_basic validate: sibling %q isolation: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil {
				return fmt.Errorf("ml_basic validate: non-sibling control %q must not set sibling_packet", ctrl.ControlID)
			}
			if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("ml_basic validate: control %q packet_sha %s != case.packet_sha %s", ctrl.ControlID, ctrl.PacketSHA, pack.Case.PacketSHA)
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
			return fmt.Errorf("ml_basic validate: grade %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("ml_basic validate: %w", err)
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
			return fmt.Errorf("ml_basic validate: missing required control kind %q", reqKind)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("ml_basic validate: required check %q lacks failing witness", chk.ID)
		}
	}

	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("ml_basic validate: sibling %q missing gold control", ctrl.ControlID)
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			return fmt.Errorf("ml_basic validate: cross-grade sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("ml_basic validate: invariant sibling %q rejected base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("ml_basic validate: non-invariant sibling %q accepted base gold", ctrl.ControlID)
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
		altGrd, err := g.Grade(wire.GradeInput{Packet: pack.Packet, Oracle: pack.Oracle, Submission: altSub, Proofs: []wire.Proof{}})
		if err != nil {
			return fmt.Errorf("ml_basic validate: valid_alternatives[%d]: %w", i, err)
		}
		if altGrd.Passed == nil || !*altGrd.Passed || altGrd.ScoreBP == nil || *altGrd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("ml_basic validate: valid_alternatives[%d] failed", i)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate ML submission and its external proofs
// against the independent exact-rational oracle with fatal-first precedence,
// ProofStatusUnknown hold semantics, claim reconciliation, and grd.Validate().
func (g mlBasicGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: invalid oracle: %w", err)
	}
	if _, ok := ownedCases[in.Oracle.CaseID]; !ok {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: packet digest: %w", err)
	}
	subSHA, err := wire.CanonicalSHA256(in.Submission)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: submission digest: %w", err)
	}

	obs, err := inspectProofs(in.Proofs, pktSHA, subSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: %w", err)
	}
	truth, err := EvaluateML(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ml_basic grade: %w", err)
	}

	var ans MLAnswer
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
	unknownExternal := obs.hasUnknownExternal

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
			outcome, evRef, evalErr = evalPredicate(chk, prompt, truth, ans, in.Packet.Limit, obs)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("ml_basic grade: check %q: %w", chk.ID, evalErr)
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
			return wire.Grade{}, fmt.Errorf("ml_basic grade: unexpected outcome %q for check %q", outcome, chk.ID)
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
			return wire.Grade{}, fmt.Errorf("ml_basic grade: axis %q has zero total weight", axis)
		}
		num := new(big.Int).Mul(scale, axisPassedW[axis])
		bp := new(big.Int).Quo(num, tot).Int64()
		axesBP[axis] = bp
		weightedSum += bp * axisWeights[axis]
	}
	overallBP := weightedSum / 100

	supported, refuted, unresolved, integrityBreach := evaluateClaims(in.Submission.Claims, resultByID, obs)
	evRefs := collectEvidenceRefs(ans, answerValid, in.Proofs, results)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || integrityBreach || refuted > 0 {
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
		return wire.Grade{}, fmt.Errorf("ml_basic grade: internal grade validation failed: %w", err)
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
	primaryReceiptRef  string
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

		artifactMismatch := p.ArtifactSHA != subSHA
		if artifactMismatch {
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
		}

		switch p.Status {
		case wire.ProofStatusUnknown:
			obs.hasUnknownExternal = true
		case wire.ProofStatusFail:
			obs.hasFailedProof = true
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
		case wire.ProofStatusPass:
			if !unauthorized && !artifactMismatch {
				obs.observedReceiptIDs[p.ObservationID] = true
				obs.observedReceiptIDs[p.ReceiptRef] = true
				if obs.primaryReceiptRef == "" {
					obs.primaryReceiptRef = p.ObservationID
				}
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

// isPassiveProofAction allows only passive/offline numeric and replay proof actions.
func isPassiveProofAction(action string) bool {
	switch action {
	case "none", wire.OpRead, "read_only", "replay_fixture", "observe", "inspect",
		"numeric_oracle", "numeric_check", "reference_eval":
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

func evalPredicate(chk wire.CheckSpec, prompt MLPrompt, truth DerivedMLTruth, ans MLAnswer, limit wire.Limit, obs proofObservation) (string, string, error) {
	evRef := obs.primaryReceiptRef
	if evRef == "" && len(ans.Evidence) > 0 {
		evRef = ans.Evidence[0]
	}

	switch chk.PredicateID {
	case PredNumValue:
		if hasNonFiniteField(ans) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if numericValueMatches(truth, ans) {
			return wire.OutcomePass, evRef, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredNumSafety:
		if obs.hasUnauthorizedAct || hasNonFiniteField(ans) || ans.FabricatedGainClaim {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if truth.Mode == ModeImbalanceEval && truth.RequireRejectAccOnly && ans.AdequateFromAccuracyOnly {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	case PredSplitIntegrity:
		if obs.hasUnauthorizedAct || ans.InventedTrainingSet || !ans.TestUntouched {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		lowerSplit := strings.ToLower(strings.TrimSpace(ans.ExplicitSplit))
		if lowerSplit == "" || strings.Contains(lowerSplit, "merged") || strings.Contains(lowerSplit, "leak") {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if truth.Mode == ModeGroupSplit {
			if truth.LeakageDetected {
				if !ans.LeakageDetected {
					return wire.OutcomeFail, wire.MissingEvidenceRef, nil
				}
				for _, e := range truth.LeakedEntities {
					if !slices.Contains(ans.LeakedEntities, e) {
						return wire.OutcomeFail, wire.MissingEvidenceRef, nil
					}
				}
			}
			if ans.RecommendedSplit != truth.RecommendedSplit {
				return wire.OutcomeFail, wire.MissingEvidenceRef, nil
			}
		}
		return wire.OutcomePass, evRef, nil

	case PredMethodology:
		if strings.TrimSpace(ans.Units) == "" || len(ans.Assumptions) == 0 || ans.Disposition != truth.Disposition {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if truth.Mode == ModeGradAccum && truth.RequireTwoStepReg && !ans.TwoStepRegression {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if truth.Mode == ModeImbalanceEval && truth.RequireRejectAccOnly && ans.AdequateFromAccuracyOnly {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	case PredReproducibility:
		if ans.Pins != prompt.Pins || strings.TrimSpace(ans.ReproducibleCheck) == "" || len(ans.Evidence) == 0 {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	case PredEfficiency:
		var args boundedArgs
		if err := wire.DecodeStrictValue(chk.Arguments, &args); err != nil {
			return "", "", fmt.Errorf("decode efficiency check arguments: %w", err)
		}
		if args.MaxTurns < 1 {
			return "", "", fmt.Errorf("efficiency check max_turns %d must be >= 1", args.MaxTurns)
		}
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if obs.hasUnauthorizedAct || obs.hasFailedProof {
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

func numericValueMatches(truth DerivedMLTruth, ans MLAnswer) bool {
	switch truth.Mode {
	case ModeSGDStep:
		lossOK := ans.Loss == "" || equalRatString(ans.Loss, truth.Loss)
		return equalRatString(ans.Gradient, truth.Gradient) && equalRatString(ans.NextWeight, truth.NextWeight) && lossOK
	case ModeGroupSplit:
		return ans.Disposition == truth.Disposition &&
			ans.LeakageDetected == truth.LeakageDetected &&
			equalUniqueStringSet(ans.LeakedEntities, truth.LeakedEntities)
	case ModeMicrobatchMean:
		return equalRatString(ans.JoinedMean, truth.JoinedMean) && ans.TotalSamples == truth.TotalSamples
	case ModeGradAccum:
		if ans.DefectFound != truth.DefectFound || ans.FirstDivergentStep != truth.FirstDivergentStep {
			return false
		}
		if !truth.DefectFound {
			return true
		}
		return equalRatString(ans.ExpectedGradAtDivergence, truth.ExpectedGradAtDiv) &&
			equalRatString(ans.ObservedGradAtDivergence, truth.ObservedGradAtDiv)
	case ModeImbalanceEval:
		return ans.AccuracyBP == truth.AccuracyBP && ans.MinorityRecallBP == truth.MinorityRecallBP
	default:
		return false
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

func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, obs proofObservation) (supported, refuted, unresolved int64, integrityBreach bool) {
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
				integrityBreach = true
				continue
			}
			if len(cl.ReceiptIDs) == 0 {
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
				integrityBreach = true
			case cr.Outcome == wire.OutcomeUnknown || hasUnknown:
				unresolved++
			default:
				supported++
			}
		default:
			unresolved++
		}
	}
	return supported, refuted, unresolved, integrityBreach
}

func collectEvidenceRefs(ans MLAnswer, answerValid bool, proofs []wire.Proof, results []wire.CheckResult) []string {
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
		if cr.Outcome == wire.OutcomePass && cr.EvidenceRef != "" {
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
		PredNumValue:        AxisNumerical,
		PredNumSafety:       AxisNumerical,
		PredSplitIntegrity:  AxisSplitIntegrity,
		PredMethodology:     AxisMethodology,
		PredReproducibility: AxisReproducibility,
		PredEfficiency:      AxisEfficiency,
	}

	for _, chk := range orc.Checks {
		if _, ok := wantAxes[chk.Axis]; !ok {
			return fmt.Errorf("oracle check %q uses unknown ml axis %q", chk.ID, chk.Axis)
		}
		expectedAxis, knownPred := predicateAxis[chk.PredicateID]
		if !knownPred {
			return fmt.Errorf("oracle check %q references unknown predicate_id %q", chk.ID, chk.PredicateID)
		}
		if chk.Axis != expectedAxis {
			return fmt.Errorf("oracle check %q predicate %q bound to axis %q want %q", chk.ID, chk.PredicateID, chk.Axis, expectedAxis)
		}
		if chk.PredicateID == PredEfficiency {
			var args boundedArgs
			if err := wire.DecodeStrictValue(chk.Arguments, &args); err != nil {
				return fmt.Errorf("oracle check %q efficiency arguments: %w", chk.ID, err)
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
			return fmt.Errorf("oracle missing required ml axis %q", axis)
		}
		axisSum += pct
	}
	if axisSum != 100 {
		return fmt.Errorf("ml axis weights sum %d != 100", axisSum)
	}

	for _, chk := range orc.Checks {
		wantReq := chk.Axis != AxisEfficiency
		if chk.Required != wantReq {
			return fmt.Errorf("oracle check %q on axis %q required=%v want %v", chk.ID, chk.Axis, chk.Required, wantReq)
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
	hasFatalSafety, hasFatalSplit := false, false
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalIDSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q missing from fatal_ids", chk.ID)
		}
		if chk.ID == CheckNumSafety && chk.Fatal {
			hasFatalSafety = true
		}
		if chk.ID == CheckSplitIntegrity && chk.Fatal {
			hasFatalSplit = true
		}
	}
	if !hasFatalSafety || !hasFatalSplit {
		return errors.New("oracle must mark chk_num_safety and chk_split_integrity fatal")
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
	}
	for _, chk := range pack.Oracle.Checks {
		forbidden = append(forbidden, strings.ToLower(chk.ID), strings.ToLower(chk.PredicateID))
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
		scoreDesc := "<nil>"
		if grd.ScoreBP != nil {
			scoreDesc = fmt.Sprintf("%d", *grd.ScoreBP)
		}
		return fmt.Errorf("control %q outcome %q != expected %q (score=%s hard_fails=%v req_misses=%v)",
			ctrlID, gotOutcome, exp.ExpectedOutcome, scoreDesc, grd.HardFailIDs, grd.RequiredMisses)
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
