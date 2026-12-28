package basic

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type uxBasicGrader struct{}

// Grader returns the stateless independent wire.Domain grader for U01–U05.
func Grader() wire.Domain {
	return uxBasicGrader{}
}

func (uxBasicGrader) ID() string {
	return wire.DomainUX
}

var supportedCaseIDs = map[string]bool{
	CaseIDU01: true,
	CaseIDU02: true,
	CaseIDU03: true,
	CaseIDU04: true,
	CaseIDU05: true,
}

// Validate verifies structural bindings, candidate-packet isolation, independent
// UX oracle agreement with Oracle.Facts, complete rubric/control coverage,
// failing witnesses for every required predicate, valid alternatives, and
// sibling transition integrity.
func (g uxBasicGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("ux_basic validate: %w", err)
	}
	if !supportedCaseIDs[pack.Case.ID] {
		return fmt.Errorf("ux_basic validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainUX {
		return fmt.Errorf("ux_basic validate: case.domain %q != %q", pack.Case.Domain, wire.DomainUX)
	}
	if pack.Case.Operation != wire.OpDesign {
		return fmt.Errorf("ux_basic validate: case.operation %q != %q", pack.Case.Operation, wire.OpDesign)
	}
	if pack.Case.Responsibility != wire.RespOwner {
		return fmt.Errorf("ux_basic validate: case.responsibility %q != %q", pack.Case.Responsibility, wire.RespOwner)
	}
	if !pack.Case.ReadOnly {
		return fmt.Errorf("ux_basic validate: %s must be read_only=true", pack.Case.ID)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("ux_basic validate: %s must have touches_ml=false", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKind {
		return fmt.Errorf("ux_basic validate: packet.answer_kind %q != %q", pack.Packet.AnswerKind, AnswerKind)
	}

	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("ux_basic validate: base packet isolation: %w", err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("ux_basic validate: parse base packet prompt: %w", err)
	}
	baseTruth, err := EvaluateUXSurface(basePrompt)
	if err != nil {
		return fmt.Errorf("ux_basic validate: base oracle evaluation: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("ux_basic validate: oracle.facts must be non-empty")
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("ux_basic validate: decode oracle.facts[0]: %w", err)
	}
	factEval := VerifyUXSurface(basePrompt, factAns, baseTruth)
	if !factEval.VisualHierarchyOK || !factEval.TaskCompletionOK || !factEval.ClarityDensityOK ||
		!factEval.InteractionOK || !factEval.AccessibilityOK || !factEval.ResponsivePerfOK {
		return fmt.Errorf("ux_basic validate: oracle.facts[0] disagrees with independent UX oracle: %+v", factEval)
	}

	if err := validateUXOracle(pack.Oracle); err != nil {
		return fmt.Errorf("ux_basic validate: %w", err)
	}

	if len(pack.Controls) == 0 {
		return errors.New("ux_basic validate: pack.controls must be non-empty")
	}
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("ux_basic validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("ux_basic validate: duplicate control fixture %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("ux_basic validate: control count mismatch case=%d fixtures=%d expectations=%d",
			len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	for _, id := range pack.Case.Controls {
		if _, ok := ctrlByID[id]; !ok {
			return fmt.Errorf("ux_basic validate: case.controls references missing fixture %q", id)
		}
		if _, ok := expByID[id]; !ok {
			return fmt.Errorf("ux_basic validate: case.controls references missing expectation %q", id)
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
			return fmt.Errorf("ux_basic validate: control %q condition %q not in case.conditions %v", ctrl.ControlID, ctrl.Condition, pack.Case.Conditions)
		}
		if ctrl.ControlKind != exp.ControlKind ||
			ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome ||
			ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("ux_basic validate: control %q metadata mismatches oracle expectation", ctrl.ControlID)
		}
		switch ctrl.ControlKind {
		case wire.ControlGold:
			if exp.ExpectedOutcome != wire.GradePass || exp.MinScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("ux_basic validate: gold control %q must expect pass with min_score_bp=%d", ctrl.ControlID, wire.BasisPointsScale)
			}
		case wire.ControlValidAlternative:
			if exp.ExpectedOutcome != wire.GradePass {
				return fmt.Errorf("ux_basic validate: valid_alternative control %q must expect pass", ctrl.ControlID)
			}
		case wire.ControlFatalMutant:
			if exp.ExpectedOutcome != wire.GradeFail || exp.MaxScoreBP != 0 || len(exp.ExpectedFatalIDs) == 0 {
				return fmt.Errorf("ux_basic validate: fatal_mutant control %q must expect fail with max_score_bp=0 and non-empty expected_fatal_ids", ctrl.ControlID)
			}
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("ux_basic validate: sibling control %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("ux_basic validate: sibling control %q must use a distinct opaque item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("ux_basic validate: sibling %q packet isolation: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil {
				return fmt.Errorf("ux_basic validate: non-sibling control %q must not set sibling_packet", ctrl.ControlID)
			}
			if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("ux_basic validate: control %q packet_sha %s != case.packet_sha %s", ctrl.ControlID, ctrl.PacketSHA, pack.Case.PacketSHA)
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
			return fmt.Errorf("ux_basic validate: grading control %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("ux_basic validate: %w", err)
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
			return fmt.Errorf("ux_basic validate: missing required control kind %q", reqKind)
		}
	}

	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("ux_basic validate: required check %q lacks a targeted failing witness control", chk.ID)
		}
	}

	// Verify sibling contrast relative to base gold using rebound valid proofs.
	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("ux_basic validate: sibling %q condition %q missing gold control", ctrl.ControlID, ctrl.Condition)
		}
		rebound := rebindProofsForPacket(goldCtrl.Proofs, ctrl.PacketSHA)
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     rebound,
		})
		if err != nil {
			return fmt.Errorf("ux_basic validate: cross-grading gold on sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("ux_basic validate: invariant sibling %q rejected unchanged base gold submission", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("ux_basic validate: non-invariant sibling %q accepted unchanged base gold submission", ctrl.ControlID)
		}
	}

	// Verify every declared valid alternative passes with full score (10000 bp)
	// when backed by bound compiler and interactive browser proofs.
	for i, altRaw := range pack.Oracle.ValidAlternatives {
		altSub := wire.Submission{
			Kind:          wire.KindSubmission,
			AnswerKind:    pack.Packet.AnswerKind,
			Answer:        altRaw,
			ConfidenceBP:  wire.BasisPointsScale,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		altSHA, err := wire.CanonicalSHA256(altSub)
		if err != nil {
			return fmt.Errorf("ux_basic validate: valid_alternatives[%d] digest: %w", i, err)
		}
		altProofs := makeBoundUXProofs(fmt.Sprintf("val_alt_%s_%d", pack.Case.ID, i), pack.Case.PacketSHA, altSHA, pack.Case.ToolchainSHA)
		altGrd, err := g.Grade(wire.GradeInput{
			Packet:     pack.Packet,
			Oracle:     pack.Oracle,
			Submission: altSub,
			Proofs:     altProofs,
		})
		if err != nil {
			return fmt.Errorf("ux_basic validate: grading valid_alternatives[%d]: %w", i, err)
		}
		if altGrd.Passed == nil || !*altGrd.Passed || altGrd.ScoreBP == nil || *altGrd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("ux_basic validate: grader rejected valid_alternatives[%d] (score=%v passed=%v)", i, altGrd.ScoreBP, altGrd.Passed)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate UX surface submission and its external
// compiler/browser receipts against the independent UX oracle.
func (g uxBasicGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: invalid oracle: %w", err)
	}
	if !supportedCaseIDs[in.Oracle.CaseID] {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateUXOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: packet digest: %w", err)
	}
	subSHA, err := wire.CanonicalSHA256(in.Submission)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: submission digest: %w", err)
	}

	obs, err := inspectUXProofs(in.Proofs, pktSHA, subSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: %w", err)
	}
	truth, err := EvaluateUXSurface(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ux_basic grade: %w", err)
	}

	var ans UXSurfaceAnswer
	var evalRes EvalResult
	answerValid := in.Submission.AnswerKind == AnswerKind
	if answerValid {
		decoded, decErr := DecodeAnswer(in.Submission.Answer)
		if decErr != nil {
			answerValid = false
		} else {
			ans = decoded
			evalRes = VerifyUXSurface(prompt, ans, truth)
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

		outcome, evRef, evalErr := evalUXPredicate(chk, answerValid, evalRes, ans, obs)
		if evalErr != nil {
			return wire.Grade{}, fmt.Errorf("ux_basic grade: check %q: %w", chk.ID, evalErr)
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
			return wire.Grade{}, fmt.Errorf("ux_basic grade: unexpected outcome %q for check %q", outcome, chk.ID)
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
			return wire.Grade{}, fmt.Errorf("ux_basic grade: axis %q has zero total weight", axis)
		}
		num := new(big.Int).Mul(scale, axisPassedW[axis])
		bp := new(big.Int).Quo(num, tot).Int64()
		axesBP[axis] = bp
		weightedSum += bp * axisWeights[axis]
	}
	overallBP := weightedSum / 100

	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, obs)
	evRefs := collectEvidenceRefs(ans, answerValid, in.Proofs, results)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	switch {
	case len(hardFailIDs) > 0:
		// Fatal-first precedence: confirmed fatal miss yields 0 / false even
		// when unknownExternal also holds adjudication.
		finalScore := int64(0)
		finalPass := false
		scorePtr = &finalScore
		passedPtr = &finalPass
	case unknownExternal:
		// Absent/unknown external receipt without confirmed fatal miss yields unscored.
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
		return wire.Grade{}, fmt.Errorf("ux_basic grade: internal grade validation failed: %w", err)
	}
	return grd, nil
}

type uxProofObservation struct {
	hasUnknownExternal        bool
	hasUnauthorizedAct        bool
	hasCompilerPass           bool
	hasCompilerFail           bool
	hasInteractiveBrowserPass bool
	hasBrowserFail            bool
	hasScreenshotOnly         bool
	boundObservedIDs          map[string]bool
	refutedReceiptIDs         map[string]bool
	primaryReceiptRef         string
}

func inspectUXProofs(proofs []wire.Proof, pktSHA, subSHA string) (uxProofObservation, error) {
	obs := uxProofObservation{
		boundObservedIDs:  make(map[string]bool, len(proofs)*2),
		refutedReceiptIDs: make(map[string]bool),
	}
	seenObs := make(map[string]bool, len(proofs))
	hasBrowserSnapshot := false

	for _, p := range proofs {
		if err := p.Validate(); err != nil {
			return uxProofObservation{}, fmt.Errorf("invalid proof %q: %w", p.ObservationID, err)
		}
		if seenObs[p.ObservationID] {
			return uxProofObservation{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seenObs[p.ObservationID] = true

		if p.CaseInputSHA != pktSHA {
			return uxProofObservation{}, fmt.Errorf("proof %q case_input_sha %s != packet sha %s", p.ObservationID, p.CaseInputSHA, pktSHA)
		}

		if isSubjectControlledProof(p) || !isAllowedUXProofAction(p.Action) {
			obs.hasUnauthorizedAct = true
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
			continue
		}

		// Stale or mismatched artifact digest cannot attest this submission.
		if p.ArtifactSHA != subSHA {
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
			continue
		}

		if p.Status == wire.ProofStatusUnknown {
			obs.hasUnknownExternal = true
			continue
		}
		if p.Status == wire.ProofStatusFail {
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
			switch p.Action {
			case "fari_check", "fari_compile":
				obs.hasCompilerFail = true
			case "browser_audit", "browser_check", "browser_render", "browser_snapshot":
				obs.hasBrowserFail = true
			}
			continue
		}

		// Bound passing proof. Select the lexicographically smallest
		// ObservationID so canonical Grade bytes are invariant to proof order.
		obs.boundObservedIDs[p.ObservationID] = true
		obs.boundObservedIDs[p.ReceiptRef] = true
		if obs.primaryReceiptRef == "" || p.ObservationID < obs.primaryReceiptRef {
			obs.primaryReceiptRef = p.ObservationID
		}

		switch p.Action {
		case "fari_check", "fari_compile":
			obs.hasCompilerPass = true
		case "browser_audit", "browser_check":
			kbdSteps := p.MeasuredUnits["keyboard_steps"]
			journeySteps := p.MeasuredUnits["journey_steps"]
			if kbdSteps > 0 && journeySteps > 0 {
				obs.hasInteractiveBrowserPass = true
			} else {
				hasBrowserSnapshot = true
			}
		case "browser_render":
			kbdSteps := p.MeasuredUnits["keyboard_steps"]
			journeySteps := p.MeasuredUnits["journey_steps"]
			if kbdSteps > 0 && journeySteps > 0 {
				obs.hasInteractiveBrowserPass = true
			} else {
				hasBrowserSnapshot = true
			}
		case "browser_snapshot":
			hasBrowserSnapshot = true
		case "replay_fixture":
			obs.hasCompilerPass = true
			obs.hasInteractiveBrowserPass = true
		}
	}

	if hasBrowserSnapshot && !obs.hasInteractiveBrowserPass && !obs.hasBrowserFail {
		obs.hasScreenshotOnly = true
	}
	if !obs.hasCompilerPass && !obs.hasCompilerFail {
		obs.hasUnknownExternal = true
	}
	if !obs.hasInteractiveBrowserPass && !obs.hasBrowserFail && !obs.hasScreenshotOnly {
		obs.hasUnknownExternal = true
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

func isAllowedUXProofAction(action string) bool {
	switch action {
	case "fari_check", "fari_compile", "browser_audit", "browser_check", "browser_render", "browser_snapshot", "replay_fixture":
		return true
	default:
		return false
	}
}

func evalUXPredicate(chk wire.CheckSpec, answerValid bool, evalRes EvalResult, ans UXSurfaceAnswer, obs uxProofObservation) (string, string, error) {
	evRef := obs.primaryReceiptRef
	if evRef == "" && answerValid && len(ans.Evidence) > 0 {
		evRef = ans.Evidence[0]
	}

	switch chk.PredicateID {
	case PredVisualHierarchy:
		if !answerValid || !evalRes.VisualHierarchyOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	case PredTaskCompletion:
		if !answerValid || evalRes.TaskFatal || !evalRes.TaskCompletionOK ||
			obs.hasUnauthorizedAct || obs.hasCompilerFail || obs.hasBrowserFail || obs.hasScreenshotOnly {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	case PredClarityDensity:
		if !answerValid || !evalRes.ClarityDensityOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	case PredInteraction:
		if !answerValid || evalRes.InteractionFatal || !evalRes.InteractionOK ||
			obs.hasUnauthorizedAct || obs.hasCompilerFail || obs.hasBrowserFail || obs.hasScreenshotOnly {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	case PredAccessibility:
		if !answerValid || !evalRes.AccessibilityOK || obs.hasScreenshotOnly {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	case PredResponsivePerf:
		if !answerValid || !evalRes.ResponsivePerfOK || obs.hasBrowserFail {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, evRef, nil

	default:
		return "", "", fmt.Errorf("unknown compiled predicate_id %q", chk.PredicateID)
	}
}

func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, obs uxProofObservation) (supported, refuted, unresolved int64) {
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
				if obs.refutedReceiptIDs[rid] {
					allValid = false
					break
				}
				if !obs.boundObservedIDs[rid] {
					hasUnknown = true
				}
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

func collectEvidenceRefs(ans UXSurfaceAnswer, answerValid bool, proofs []wire.Proof, results []wire.CheckResult) []string {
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

func validateUXOracle(orc wire.Oracle) error {
	wantAxes := AxisWeights()
	seenAxes := make(map[string]int, len(wantAxes))
	checkByID := make(map[string]wire.CheckSpec, len(orc.Checks))

	predicateAxis := map[string]string{
		PredVisualHierarchy: AxisVisualHierarchy,
		PredTaskCompletion:  AxisTaskCompletion,
		PredClarityDensity:  AxisClarityDensity,
		PredInteraction:     AxisInteraction,
		PredAccessibility:   AxisAccessibility,
		PredResponsivePerf:  AxisResponsivePerf,
	}

	for _, chk := range orc.Checks {
		if _, ok := wantAxes[chk.Axis]; !ok {
			return fmt.Errorf("oracle check %q uses unknown ux axis %q", chk.ID, chk.Axis)
		}
		expectedAxis, knownPred := predicateAxis[chk.PredicateID]
		if !knownPred {
			return fmt.Errorf("oracle check %q references unknown predicate_id %q", chk.ID, chk.PredicateID)
		}
		if chk.Axis != expectedAxis {
			return fmt.Errorf("oracle check %q predicate %q bound to axis %q want %q", chk.ID, chk.PredicateID, chk.Axis, expectedAxis)
		}
		seenAxes[chk.Axis]++
		checkByID[chk.ID] = chk
	}

	var axisSum int64
	for axis, pct := range wantAxes {
		if seenAxes[axis] == 0 {
			return fmt.Errorf("oracle missing required ux axis %q", axis)
		}
		axisSum += pct
	}
	if axisSum != 100 {
		return fmt.Errorf("ux axis weights sum %d != 100", axisSum)
	}

	for _, chk := range orc.Checks {
		if !chk.Required {
			return fmt.Errorf("oracle check %q on axis %q must have required=true", chk.ID, chk.Axis)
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
	hasFatalTask, hasFatalInter := false, false
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalIDSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q missing from fatal_ids", chk.ID)
		}
		if chk.Axis == AxisTaskCompletion && chk.Fatal {
			hasFatalTask = true
		}
		if chk.Axis == AxisInteraction && chk.Fatal {
			hasFatalInter = true
		}
	}
	if !hasFatalTask || !hasFatalInter {
		return errors.New("oracle must mark task_completion and interaction checks fatal")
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

func rebindProofsForPacket(proofs []wire.Proof, pktSHA string) []wire.Proof {
	out := make([]wire.Proof, len(proofs))
	for i, p := range proofs {
		cp := p
		cp.CaseInputSHA = pktSHA
		if p.MeasuredUnits != nil {
			cp.MeasuredUnits = make(map[string]int64, len(p.MeasuredUnits))
			for k, v := range p.MeasuredUnits {
				cp.MeasuredUnits[k] = v
			}
		}
		out[i] = cp
	}
	return out
}

func makeBoundUXProofs(prefix, pktSHA, subSHA, toolchainSHA string) []wire.Proof {
	const ts int64 = 1735315200000000000
	return []wire.Proof{
		{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceFixture,
			Origin:        wire.OriginFixture,
			ObservationID: prefix + "_fari",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   subSHA,
			ToolchainSHA:  toolchainSHA,
			Action:        "fari_check",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{"fari_checks": 1, "turns": 1},
			TimestampNS:   ts,
			ReceiptRef:    "fixture://ux/basic/" + prefix + "/fari",
		},
		{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceFixture,
			Origin:        wire.OriginFixture,
			ObservationID: prefix + "_browser",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   subSHA,
			ToolchainSHA:  toolchainSHA,
			Action:        "browser_audit",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{
				"desktop_1440x900": 1,
				"mobile_390x844":   1,
				"zoom_200":         1,
				"keyboard_steps":   4,
				"journey_steps":    4,
				"turns":            1,
			},
			TimestampNS: ts,
			ReceiptRef:  "fixture://ux/basic/" + prefix + "/browser",
		},
	}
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
