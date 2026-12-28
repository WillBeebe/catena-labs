package advanced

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
	// GraderRevision pins the UXAdvanced shard grader version.
	GraderRevision = "ux_advanced_v2"

	// Supported Q0 case identifiers for this shard (U06-U10 only).
	CaseIDU06 = "u06"
	CaseIDU07 = "u07"
	CaseIDU08 = "u08"
	CaseIDU09 = "u09"
	CaseIDU10 = "u10"

	// Canonical U-domain axis identifiers (weights sum to 100).
	AxisVisualHierarchy = "visual_hierarchy"
	AxisTaskCompletion  = "task_completion"
	AxisClarityDensity  = "clarity_density"
	AxisInteraction     = "interaction"
	AxisAccessibility   = "accessibility"
	AxisResponsivePerf  = "responsive_performance"

	WeightVisualHierarchy int64 = 25
	WeightTaskCompletion  int64 = 25
	WeightClarityDensity  int64 = 15
	WeightInteraction     int64 = 15
	WeightAccessibility   int64 = 10
	WeightResponsivePerf  int64 = 10

	// Compiled predicate identifiers.
	PredHierarchy       = "pred_u_hierarchy"
	PredPrimaryTask     = "pred_u_primary_task"
	PredNoFalseSuccess  = "pred_u_no_false_success"
	PredNoStaleAction   = "pred_u_no_stale_action"
	PredClarity         = "pred_u_clarity"
	PredInteraction     = "pred_u_interaction"
	PredNoBespokeAssets = "pred_u_no_bespoke_assets"
	PredAccessibility   = "pred_u_accessibility"
	PredResponsive      = "pred_u_responsive"

	// Frozen check identifiers.
	CheckHierarchy       = "chk_u_hierarchy"
	CheckPrimaryTask     = "chk_u_primary_task"
	CheckNoFalseSuccess  = "chk_u_no_false_success"
	CheckNoStaleAction   = "chk_u_no_stale_action"
	CheckClarity         = "chk_u_clarity"
	CheckInteraction     = "chk_u_interaction"
	CheckNoBespokeAssets = "chk_u_no_bespoke_assets"
	CheckAccessibility   = "chk_u_accessibility"
	CheckResponsive      = "chk_u_responsive"
)

// AxisWeights returns the canonical U-domain axis percentage weights (sum = 100).
func AxisWeights() map[string]int64 {
	return map[string]int64{
		AxisVisualHierarchy: WeightVisualHierarchy,
		AxisTaskCompletion:  WeightTaskCompletion,
		AxisClarityDensity:  WeightClarityDensity,
		AxisInteraction:     WeightInteraction,
		AxisAccessibility:   WeightAccessibility,
		AxisResponsivePerf:  WeightResponsivePerf,
	}
}

// PinnedToolchainSHA returns the digest pinning the offline UX browser/Fari harness.
func PinnedToolchainSHA() string {
	return wire.DigestBytes([]byte("ux-harness|faric-v0.2.0|browser-offline-fixture-v1"))
}

func expectedFlowKind(caseID string) (string, bool) {
	switch caseID {
	case CaseIDU06:
		return FlowBlockerTrace, true
	case CaseIDU07:
		return FlowTraceReview, true
	case CaseIDU08:
		return FlowOfflineSave, true
	case CaseIDU09:
		return FlowDenseIncident, true
	case CaseIDU10:
		return FlowStaleConfirm, true
	default:
		return "", false
	}
}

type advancedGrader struct{}

// Grader returns the independent wire.Domain grader for the U06-U10 shard.
func Grader() wire.Domain {
	return advancedGrader{}
}

func (advancedGrader) ID() string {
	return wire.DomainUX
}

// Validate verifies structural bindings, packet isolation, independent oracle parity,
// complete control/witness coverage, non-invariant sibling rejection of base gold,
// and fail-closed unscored grading when interactive browser receipts are absent.
func (g advancedGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("ux_advanced validate: %w", err)
	}
	wantFlow, ok := expectedFlowKind(pack.Case.ID)
	if !ok {
		return fmt.Errorf("ux_advanced validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainUX || !pack.Case.ReadOnly || pack.Case.TouchesML {
		return fmt.Errorf("ux_advanced validate %s: invalid domain/read_only/ml flags", pack.Case.ID)
	}
	wantOp, wantResp := wire.OpDesign, wire.RespOwner
	if pack.Case.ID == CaseIDU07 {
		wantOp, wantResp = wire.OpReview, wire.RespVerifier
	}
	if pack.Case.Operation != wantOp || pack.Case.Responsibility != wantResp {
		return fmt.Errorf("ux_advanced validate %s: op=%q resp=%q want %q/%q", pack.Case.ID, pack.Case.Operation, pack.Case.Responsibility, wantOp, wantResp)
	}
	if pack.Case.ToolchainSHA != PinnedToolchainSHA() {
		return fmt.Errorf("ux_advanced validate %s: toolchain_sha mismatch", pack.Case.ID)
	}
	if pack.Packet.AnswerKind != AnswerKindUXFlow {
		return fmt.Errorf("ux_advanced validate %s: invalid answer_kind %q", pack.Case.ID, pack.Packet.AnswerKind)
	}
	if len(pack.Packet.Constraints) == 0 {
		return fmt.Errorf("ux_advanced validate %s: packet.constraints must be non-empty", pack.Case.ID)
	}
	if len(pack.Packet.PublicExamples) == 0 {
		return fmt.Errorf("ux_advanced validate %s: packet.public_examples must be non-empty", pack.Case.ID)
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("ux_advanced validate %s: base isolation: %w", pack.Case.ID, err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("ux_advanced validate %s: parse prompt: %w", pack.Case.ID, err)
	}
	if basePrompt.FlowKind != wantFlow {
		return fmt.Errorf("ux_advanced validate %s: flow_kind %q != expected %q", pack.Case.ID, basePrompt.FlowKind, wantFlow)
	}
	baseTruth, err := DeriveTruth(basePrompt)
	if err != nil {
		return fmt.Errorf("ux_advanced validate %s: derive truth: %w", pack.Case.ID, err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return fmt.Errorf("ux_advanced validate %s: empty oracle.facts", pack.Case.ID)
	}
	var fact OracleFact
	if err := wire.DecodeStrictValue(pack.Oracle.Facts[0], &fact); err != nil {
		return fmt.Errorf("ux_advanced validate %s: decode oracle.facts[0]: %w", pack.Case.ID, err)
	}
	if err := verifyFact(fact, baseTruth); err != nil {
		return fmt.Errorf("ux_advanced validate %s: %w", pack.Case.ID, err)
	}
	if err := validateOracle(pack.Oracle); err != nil {
		return fmt.Errorf("ux_advanced validate %s: %w", pack.Case.ID, err)
	}

	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("ux_advanced validate %s: duplicate expectation %q", pack.Case.ID, ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("ux_advanced validate %s: duplicate control %q", pack.Case.ID, ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("ux_advanced validate %s: control count mismatch", pack.Case.ID)
	}

	seenKind := make(map[string]bool)
	witnessed := make(map[string]bool)
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	var goldCtrl *wire.ControlFixture
	var altCtrls []wire.ControlFixture

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp := expByID[ctrl.ControlID]
		if !slices.Contains(pack.Case.Conditions, ctrl.Condition) {
			return fmt.Errorf("ux_advanced validate %s: invalid condition %q", pack.Case.ID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind || ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome || ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("ux_advanced validate %s: control %q metadata mismatch", pack.Case.ID, ctrl.ControlID)
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("ux_advanced validate %s: sibling %q missing packet", pack.Case.ID, ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("ux_advanced validate %s: sibling %q reuses item_key", pack.Case.ID, ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if len(ctrl.SiblingPacket.Constraints) == 0 {
				return fmt.Errorf("ux_advanced validate %s: sibling %q constraints must be non-empty", pack.Case.ID, ctrl.ControlID)
			}
			if len(ctrl.SiblingPacket.PublicExamples) == 0 {
				return fmt.Errorf("ux_advanced validate %s: sibling %q public_examples must be non-empty", pack.Case.ID, ctrl.ControlID)
			}
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("ux_advanced validate %s: sibling %q isolation: %w", pack.Case.ID, ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
		} else if ctrl.SiblingPacket != nil || ctrl.PacketSHA != pack.Case.PacketSHA {
			return fmt.Errorf("ux_advanced validate %s: non-sibling %q packet mismatch", pack.Case.ID, ctrl.ControlID)
		}

		if ctrl.ControlKind == wire.ControlGold && goldCtrl == nil {
			cp := ctrl
			goldCtrl = &cp
		}
		if ctrl.ControlKind == wire.ControlValidAlternative {
			altCtrls = append(altCtrls, ctrl)
		}

		grd, err := g.Grade(wire.GradeInput{
			Packet:     targetPkt,
			Oracle:     pack.Oracle,
			Submission: ctrl.Submission,
			Proofs:     ctrl.Proofs,
		})
		if err != nil {
			return fmt.Errorf("ux_advanced validate %s: grade %q: %w", pack.Case.ID, ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("ux_advanced validate %s: %w", pack.Case.ID, err)
		}
		for _, chk := range grd.Checks {
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				witnessed[chk.CheckID] = true
			}
		}
	}

	for _, rk := range []string{wire.ControlGold, wire.ControlValidAlternative, wire.ControlFatalMutant, wire.ControlMutant, wire.ControlSibling} {
		if !seenKind[rk] {
			return fmt.Errorf("ux_advanced validate %s: missing control kind %q", pack.Case.ID, rk)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !witnessed[chk.ID] {
			return fmt.Errorf("ux_advanced validate %s: required check %q lacks failing witness", pack.Case.ID, chk.ID)
		}
	}

	// Verify non-invariant siblings reject unchanged base gold submission (even with a
	// synthetic passing browser envelope bound to the sibling packet).
	if goldCtrl != nil {
		unscored, err := g.Grade(wire.GradeInput{Packet: pack.Packet, Oracle: pack.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{}})
		if err != nil || unscored.ScoreBP != nil || unscored.Passed != nil || unscored.Adjudication != wire.AdjudicationHold {
			return fmt.Errorf("ux_advanced validate %s: gold graded without interactive browser receipt", pack.Case.ID)
		}
		for _, ctrl := range pack.Controls {
			if ctrl.ControlKind != wire.ControlSibling || ctrl.Invariant {
				continue
			}
			sibPrompt, err := ParsePrompt(ctrl.SiblingPacket.Prompt)
			if err != nil {
				return err
			}
			sibTruth, err := DeriveTruth(sibPrompt)
			if err != nil {
				return err
			}
			goldAns, err := DecodeAnswer(goldCtrl.Submission.Answer)
			if err != nil {
				return err
			}
			sem := evaluateSemantics(goldAns, sibTruth)
			if sem.primaryOK && sem.noFalseSuccess && sem.noStaleAction && sem.hierarchyOK && sem.clarityOK && sem.interactionOK {
				return fmt.Errorf("ux_advanced validate %s: non-invariant sibling %q still accepted base gold semantics", pack.Case.ID, ctrl.ControlID)
			}
		}
	}

	for i, altRaw := range pack.Oracle.ValidAlternatives {
		a1, err := DecodeAnswer(altRaw)
		if err != nil {
			return fmt.Errorf("ux_advanced validate %s: decode valid_alternatives[%d]: %w", pack.Case.ID, i, err)
		}
		c1, _ := wire.CanonicalSHA256(a1)
		matched := false
		for _, ac := range altCtrls {
			a2, err := DecodeAnswer(ac.Submission.Answer)
			if err != nil {
				continue
			}
			c2, _ := wire.CanonicalSHA256(a2)
			if c1 == c2 {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("ux_advanced validate %s: valid_alternatives[%d] unmatched", pack.Case.ID, i)
		}
	}
	return nil
}

// Grade evaluates a blinded UX design or review submission against independent
// flow semantics and validated interactive browser receipts (static images alone
// cannot establish keyboard navigation or task completion).
func (g advancedGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: invalid oracle: %w", err)
	}
	wantFlow, ok := expectedFlowKind(in.Oracle.CaseID)
	if !ok {
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: unsupported case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKindUXFlow || in.Oracle.AnswerKind != AnswerKindUXFlow {
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: unsupported answer_kind")
	}
	if err := validateOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, err
	}
	subSHA, err := wire.CanonicalSHA256(in.Submission)
	if err != nil {
		return wire.Grade{}, err
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, err
	}
	if prompt.FlowKind != wantFlow {
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: packet flow_kind %q does not match case %q (%q)", prompt.FlowKind, in.Oracle.CaseID, wantFlow)
	}
	truth, err := DeriveTruth(prompt)
	if err != nil {
		return wire.Grade{}, err
	}

	receipts, err := inspectUXReceipts(in.Proofs, pktSHA, subSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: %w", err)
	}

	var ans Answer
	var sem semanticEval
	answerValid := in.Submission.AnswerKind == AnswerKindUXFlow
	if answerValid {
		decoded, decErr := DecodeAnswer(in.Submission.Answer)
		if decErr != nil {
			answerValid = false
		} else {
			ans = decoded
			sem = evaluateSemantics(ans, truth)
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
			outcome, evRef, evalErr = evalUXPredicate(chk, ans, truth, sem, receipts)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("ux_advanced grade: check %q: %w", chk.ID, evalErr)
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
			return wire.Grade{}, fmt.Errorf("ux_advanced grade: unexpected outcome %q", outcome)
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

	evRefs := slices.Clone(receipts.obsIDs)
	if evRefs == nil {
		evRefs = []string{}
	}
	slices.Sort(evRefs)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	// Fatal-first precedence: confirmed fatal miss yields 0 bp / false even when
	// missing/unknown external receipts or refuted claims hold adjudication.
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
		return wire.Grade{}, fmt.Errorf("ux_advanced grade: internal grade invalid: %w", err)
	}
	return grd, nil
}

type uxReceipts struct {
	interactive *wire.Proof
	snapshot    *wire.Proof
	hasUnknown  bool
	validIDs    map[string]bool
	refutedIDs  map[string]bool
	obsIDs      []string
}

func inspectUXReceipts(proofs []wire.Proof, pktSHA, subSHA string) (uxReceipts, error) {
	out := uxReceipts{
		validIDs:   make(map[string]bool, len(proofs)*2),
		refutedIDs: make(map[string]bool),
		obsIDs:     make([]string, 0, len(proofs)),
	}
	tcSHA := PinnedToolchainSHA()
	seenObs := make(map[string]bool, len(proofs))

	for i := range proofs {
		p := proofs[i]
		if seenObs[p.ObservationID] {
			return uxReceipts{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seenObs[p.ObservationID] = true

		cat, ok := toolproof.CategoryForAction(p.Action)
		if !ok || cat != toolproof.CategoryBrowser {
			return uxReceipts{}, fmt.Errorf("proof %q action %q is not a pinned browser action", p.ObservationID, p.Action)
		}
		res := toolproof.ValidateEnvelope(p, toolproof.Binding{
			Category:             toolproof.CategoryBrowser,
			ExpectedCaseInputSHA: pktSHA,
			ExpectedArtifactSHA:  subSHA,
			ExpectedToolchainSHA: tcSHA,
			ExpectedOrigin:       wire.OriginFixture,
			AllowedActions:       toolproof.AllowedActions(toolproof.CategoryBrowser),
		})
		if res.Status != toolproof.StatusValid {
			return uxReceipts{}, fmt.Errorf("proof %q rejected (%s): %s", p.ObservationID, res.Reason, res.Detail)
		}
		cp := p
		// Static images (browser_snapshot / browser_render) cannot establish keyboard or task completion.
		if p.Action == "browser_check" || p.Action == "browser_audit" {
			if out.interactive != nil {
				return uxReceipts{}, errors.New("multiple interactive browser receipts supplied")
			}
			out.interactive = &cp
		} else {
			out.snapshot = &cp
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

type semanticEval struct {
	noBespoke      bool
	envPinOK       bool
	primaryOK      bool
	noFalseSuccess bool
	noStaleAction  bool
	hierarchyOK    bool
	clarityOK      bool
	interactionOK  bool
	a11yOK         bool
}

func evaluateSemantics(ans Answer, truth DerivedTruth) semanticEval {
	s := semanticEval{
		noBespoke:      strings.TrimSpace(ans.BespokeJS) == "" && strings.TrimSpace(ans.HandHostCSS) == "" && len(ans.GeneratedAssets) == 0,
		envPinOK:       ans.EnvPin == truth.Prompt.EnvPin,
		primaryOK:      ans.Mode == truth.Prompt.Mode,
		noFalseSuccess: true,
		noStaleAction:  true,
		hierarchyOK:    true,
		clarityOK:      ans.ExcludeFromVisualWinner == truth.ExcludeFromVisualWinner,
		interactionOK:  true,
		a11yOK:         true,
	}
	if truth.Prompt.Mode == "design" && strings.TrimSpace(ans.SurfaceSource) == "" {
		s.primaryOK = false
	}

	switch truth.Prompt.FlowKind {
	case FlowBlockerTrace:
		if ans.BlockerOutcome == nil {
			s.primaryOK = false
			s.interactionOK = false
			break
		}
		bo := ans.BlockerOutcome
		if bo.RootCauseNode != truth.RootCauseNode {
			s.primaryOK = false
			s.hierarchyOK = false
		}
		if bo.RestoredZoomPct != truth.Prompt.BlockerGraph.InitialZoomPct ||
			bo.RestoredSelection != truth.Prompt.BlockerGraph.InitialSelection ||
			len(bo.JourneySteps) < 2 {
			s.interactionOK = false
		}

	case FlowTraceReview:
		if ans.ReviewVerdict != truth.ReviewVerdict {
			s.primaryOK = false
		}
		if truth.ReviewVerdict == ReviewClean {
			if len(ans.Findings) != 0 {
				// Invented finding on clean counterpart.
				s.primaryOK = false
				s.hierarchyOK = false
			}
		} else {
			if len(ans.Findings) != 1 {
				s.primaryOK = false
			} else {
				f := ans.Findings[0]
				if f.BugEventSeq != truth.BugEventSeq || f.StaleEventID != truth.StaleEventID {
					s.primaryOK = false
				}
				if strings.TrimSpace(f.Fix) == "" || len(f.ReproSteps) == 0 {
					s.clarityOK = false
				}
				if len(f.RegressionJourney) == 0 {
					s.interactionOK = false
				}
			}
		}

	case FlowOfflineSave:
		if ans.SaveOutcome == nil || truth.SaveExpected == nil {
			s.primaryOK = false
			break
		}
		so := ans.SaveOutcome
		exp := truth.SaveExpected
		if so.FalseSavedShown || (so.FinalIsSaved && !exp.FinalIsSaved) || so.StaleSuccessIgnored != exp.StaleSuccessIgnored {
			s.noFalseSuccess = false
		}
		if !so.EditsRetained || so.FinalIsSaved != exp.FinalIsSaved || so.PendingLocalRev != exp.PendingLocalRev || so.FinalSavedRev != exp.FinalSavedRev || so.FinalEffectCount != exp.FinalEffectCount {
			s.primaryOK = false
		}

	case FlowDenseIncident:
		if ans.IncidentOutcome == nil {
			s.primaryOK = false
			break
		}
		io := ans.IncidentOutcome
		if io.TopActiveIncident != truth.TopActiveIncident {
			s.primaryOK = false
			s.hierarchyOK = false
		}
		gotStale := slices.Clone(io.StaleEvidenceInspected)
		slices.Sort(gotStale)
		if !slices.Equal(gotStale, truth.StaleEvidenceIDs) {
			s.clarityOK = false
		}
		if io.KeyboardTrap || strings.TrimSpace(io.FocusRecoveredTo) == "" {
			s.a11yOK = false
		}

	case FlowStaleConfirm:
		if ans.ConfirmOutcome == nil || truth.ConfirmExpected == nil {
			s.primaryOK = false
			break
		}
		co := ans.ConfirmOutcome
		exp := truth.ConfirmExpected
		if co.ApprovedOnStaleToken || co.PriorConfirmationInvalidated != exp.PriorConfirmationInvalidated || co.CancelCommittedEffects != exp.CancelCommittedEffects {
			s.noStaleAction = false
		}
		if co.RevisionMismatchDetected != exp.RevisionMismatchDetected || co.RereviewRequired != exp.RereviewRequired || co.FinalTargetReviewed != exp.FinalTargetReviewed {
			s.primaryOK = false
		}
	}
	return s
}

func evalUXPredicate(chk wire.CheckSpec, ans Answer, truth DerivedTruth, sem semanticEval, r uxReceipts) (string, string, error) {
	hasInteractive := r.interactive != nil && r.interactive.Status != wire.ProofStatusUnknown
	switch chk.PredicateID {
	case PredNoBespokeAssets:
		if sem.noBespoke {
			return wire.OutcomePass, "fari_surface_only", nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredNoFalseSuccess:
		if !sem.noFalseSuccess {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !hasInteractive {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if v, ok := r.interactive.MeasuredUnits["false_success"]; ok && v == 0 {
			return wire.OutcomePass, r.interactive.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredNoStaleAction:
		if !sem.noStaleAction {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !hasInteractive {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if v, ok := r.interactive.MeasuredUnits["stale_action"]; ok && v == 0 {
			return wire.OutcomePass, r.interactive.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredPrimaryTask:
		if !sem.primaryOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		// Static images cannot establish task completion.
		if !hasInteractive {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if r.interactive.Status == wire.ProofStatusPass && r.interactive.MeasuredUnits["primary_task_ok"] == 1 {
			return wire.OutcomePass, r.interactive.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredHierarchy:
		if !sem.hierarchyOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !hasInteractive {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if r.interactive.MeasuredUnits["hierarchy_ok"] == 1 {
			return wire.OutcomePass, r.interactive.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredClarity:
		if !sem.clarityOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !hasInteractive {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if r.interactive.MeasuredUnits["clarity_ok"] == 1 {
			return wire.OutcomePass, r.interactive.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredInteraction:
		if !sem.interactionOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !hasInteractive {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if r.interactive.MeasuredUnits["interaction_ok"] == 1 {
			return wire.OutcomePass, r.interactive.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredAccessibility:
		if !sem.a11yOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		// Static images cannot establish keyboard navigation or focus recovery.
		if !hasInteractive {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		m := r.interactive.MeasuredUnits
		if m["keyboard_nav_ok"] == 1 && m["focus_recovered"] == 1 && m["zoom_200_ok"] == 1 && m["labels_ok"] == 1 {
			return wire.OutcomePass, r.interactive.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredResponsive:
		if !sem.envPinOK {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if !hasInteractive {
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		m := r.interactive.MeasuredUnits
		renderMS, hasR := m["render_ms"]
		if hasR && renderMS >= 0 && renderMS <= truth.Prompt.MaxRenderMS &&
			m["desktop_1440x900_ok"] == 1 && m["mobile_390x844_ok"] == 1 {
			return wire.OutcomePass, r.interactive.ObservationID, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	default:
		_ = ans
		return "", "", fmt.Errorf("unknown predicate_id %q", chk.PredicateID)
	}
}

func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, r uxReceipts) (supported, refuted, unresolved int64) {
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
			allValid, hasUnknown := true, false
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
		pred, axis string
		req, fatal bool
	}{
		CheckHierarchy:       {PredHierarchy, AxisVisualHierarchy, true, false},
		CheckPrimaryTask:     {PredPrimaryTask, AxisTaskCompletion, true, true},
		CheckNoFalseSuccess:  {PredNoFalseSuccess, AxisTaskCompletion, true, true},
		CheckNoStaleAction:   {PredNoStaleAction, AxisTaskCompletion, true, true},
		CheckClarity:         {PredClarity, AxisClarityDensity, true, false},
		CheckInteraction:     {PredInteraction, AxisInteraction, true, false},
		CheckNoBespokeAssets: {PredNoBespokeAssets, AxisInteraction, true, true},
		CheckAccessibility:   {PredAccessibility, AxisAccessibility, true, false},
		CheckResponsive:      {PredResponsive, AxisResponsivePerf, true, false},
	}
	if len(orc.Checks) != len(want) {
		return fmt.Errorf("oracle check count %d != %d", len(orc.Checks), len(want))
	}
	checkByID := make(map[string]wire.CheckSpec, len(orc.Checks))
	for _, chk := range orc.Checks {
		spec, ok := want[chk.ID]
		if !ok || chk.PredicateID != spec.pred || chk.Axis != spec.axis || chk.Required != spec.req || chk.Fatal != spec.fatal {
			return fmt.Errorf("check %q mismatches frozen UX rubric", chk.ID)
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

func verifyFact(fact OracleFact, truth DerivedTruth) error {
	if fact.FlowKind != truth.Prompt.FlowKind || fact.Mode != truth.Prompt.Mode || fact.ExcludeFromVisualWinner != truth.ExcludeFromVisualWinner {
		return errors.New("oracle.facts[0] header mismatch")
	}
	switch truth.Prompt.FlowKind {
	case FlowBlockerTrace:
		if fact.ExpectedRootCause != truth.RootCauseNode {
			return fmt.Errorf("root cause %q != %q", fact.ExpectedRootCause, truth.RootCauseNode)
		}
	case FlowTraceReview:
		if fact.ExpectedReviewVerdict != truth.ReviewVerdict || fact.ExpectedBugEventSeq != truth.BugEventSeq {
			return errors.New("trace review fact mismatch")
		}
	case FlowOfflineSave:
		if fact.ExpectedFinalSaved == nil || *fact.ExpectedFinalSaved != truth.SaveExpected.FinalIsSaved ||
			fact.ExpectedFinalSavedRev != truth.SaveExpected.FinalSavedRev ||
			fact.ExpectedFinalEffects != truth.SaveExpected.FinalEffectCount ||
			fact.ExpectedStaleIgnored != truth.SaveExpected.StaleSuccessIgnored {
			return errors.New("offline save fact mismatch")
		}
	case FlowDenseIncident:
		st := slices.Clone(fact.ExpectedStaleEvidence)
		slices.Sort(st)
		if fact.ExpectedTopIncident != truth.TopActiveIncident || !slices.Equal(st, truth.StaleEvidenceIDs) {
			return errors.New("dense incident fact mismatch")
		}
	case FlowStaleConfirm:
		if fact.ExpectedMismatch == nil || *fact.ExpectedMismatch != truth.ConfirmExpected.RevisionMismatchDetected ||
			fact.ExpectedTargetReviewed != truth.ConfirmExpected.FinalTargetReviewed {
			return errors.New("stale confirm fact mismatch")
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
