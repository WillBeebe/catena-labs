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
	// GraderRevision pins the fari_read basic shard grader version.
	GraderRevision = "fari_read_basic_v2"

	// AnswerKind is the frozen Submission.AnswerKind for R01–R05.
	AnswerKind = "fari_read"

	// Axis identifiers matching the casebook percentages (40/20/20/15/5 = 100%).
	AxisOutput      = "output_diagnosis"
	AxisTrace       = "decisive_trace"
	AxisEdgeCases   = "edge_cases"
	AxisEquivalence = "equivalence_witness"
	AxisUncertainty = "uncertainty"

	WeightOutput      int64 = 40
	WeightTrace       int64 = 20
	WeightEdgeCases   int64 = 20
	WeightEquivalence int64 = 15
	WeightUncertainty int64 = 5

	CheckOutput      = "chk_output"
	CheckTrace       = "chk_trace"
	CheckEdgeCases   = "chk_edge_cases"
	CheckEquivalence = "chk_equivalence"
	CheckUncertainty = "chk_uncertainty"

	PredOutput      = "pred_read_output"
	PredTrace       = "pred_read_trace"
	PredEdgeCases   = "pred_read_edge_cases"
	PredEquivalence = "pred_read_equivalence"
	PredUncertainty = "pred_read_uncertainty"
)

var supportedCaseIDs = map[string]bool{
	"r01": true,
	"r02": true,
	"r03": true,
	"r04": true,
	"r05": true,
}

type readBasicGrader struct{}

// Grader returns the stateless independent wire.Domain grader for R01–R05.
func Grader() wire.Domain {
	return readBasicGrader{}
}

func (readBasicGrader) ID() string {
	return wire.DomainFariRead
}

// Validate verifies structural bindings, packet isolation, both cold and
// grounded conditions with identical gold solutions, independent evaluator
// agreement, failing witnesses for every required predicate, valid alternatives,
// and sibling transitions.
func (g readBasicGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("fari_read_basic validate: %w", err)
	}
	if !supportedCaseIDs[pack.Case.ID] {
		return fmt.Errorf("fari_read_basic validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainFariRead {
		return fmt.Errorf("fari_read_basic validate: case.domain %q != %q", pack.Case.Domain, wire.DomainFariRead)
	}
	if !pack.Case.ReadOnly {
		return fmt.Errorf("fari_read_basic validate: %s must be read_only=true", pack.Case.ID)
	}
	if pack.Case.TouchesML {
		return fmt.Errorf("fari_read_basic validate: %s must have touches_ml=false", pack.Case.ID)
	}
	if !slices.Contains(pack.Case.Conditions, wire.ConditionCold) || !slices.Contains(pack.Case.Conditions, wire.ConditionGrounded) {
		return fmt.Errorf("fari_read_basic validate: %s must declare both cold and grounded conditions", pack.Case.ID)
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("fari_read_basic validate: base packet isolation: %w", err)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("fari_read_basic validate: parse prompt: %w", err)
	}
	baseTruth, err := EvaluateRead(basePrompt)
	if err != nil {
		return fmt.Errorf("fari_read_basic validate: evaluate prompt: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("fari_read_basic validate: oracle.facts must be non-empty")
	}
	factAns, err := DecodeAnswer(pack.Oracle.Facts[0])
	if err != nil {
		return fmt.Errorf("fari_read_basic validate: decode oracle.facts[0]: %w", err)
	}
	if err := verifyAnswerMatchesTruth(factAns, baseTruth); err != nil {
		return fmt.Errorf("fari_read_basic validate: oracle.facts[0] disagrees with EvaluateRead: %w", err)
	}

	if err := validateReadOracle(pack.Oracle); err != nil {
		return fmt.Errorf("fari_read_basic validate: %w", err)
	}

	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		expByID[ce.ControlID] = ce
	}
	seenKind := make(map[string]bool)
	requiredWitnessed := make(map[string]bool)
	seenItemKeys := map[string]bool{pack.Packet.ItemKey: true}
	goldByCond := make(map[string]*wire.ControlFixture)

	for i := range pack.Controls {
		ctrl := pack.Controls[i]
		exp, ok := expByID[ctrl.ControlID]
		if !ok {
			return fmt.Errorf("fari_read_basic validate: missing expectation for %q", ctrl.ControlID)
		}
		seenKind[ctrl.ControlKind] = true
		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("fari_read_basic validate: sibling %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("fari_read_basic validate: sibling %q reuses item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("fari_read_basic validate: sibling %q isolation: %w", ctrl.ControlID, err)
			}
			targetPkt = *ctrl.SiblingPacket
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
			return fmt.Errorf("fari_read_basic validate: grade %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("fari_read_basic validate: %w", err)
		}
		if (ctrl.ControlKind == wire.ControlFatalMutant) != (len(grd.HardFailIDs) > 0) {
			return fmt.Errorf("fari_read_basic validate: control %q kind %q mismatches hard_fail_ids %v", ctrl.ControlID, ctrl.ControlKind, grd.HardFailIDs)
		}
		for _, chk := range grd.Checks {
			if chk.Required && chk.Outcome == wire.OutcomeFail {
				requiredWitnessed[chk.CheckID] = true
			}
		}
	}

	// Verify cold and grounded gold solutions are byte-identical.
	coldGold := goldByCond[wire.ConditionCold]
	groundedGold := goldByCond[wire.ConditionGrounded]
	if coldGold == nil || groundedGold == nil {
		return errors.New("fari_read_basic validate: both cold and grounded gold controls required")
	}
	if string(coldGold.Submission.Answer) != string(groundedGold.Submission.Answer) {
		return errors.New("fari_read_basic validate: cold and grounded gold solutions must be identical")
	}

	for _, reqKind := range []string{
		wire.ControlGold,
		wire.ControlValidAlternative,
		wire.ControlFatalMutant,
		wire.ControlMutant,
		wire.ControlSibling,
	} {
		if !seenKind[reqKind] {
			return fmt.Errorf("fari_read_basic validate: missing required control kind %q", reqKind)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("fari_read_basic validate: required check %q lacks failing witness", chk.ID)
		}
	}

	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
		})
		if err != nil {
			return fmt.Errorf("fari_read_basic validate: cross-grade sibling %q: %w", ctrl.ControlID, err)
		}
		passed := crossGrd.Passed != nil && *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("fari_read_basic validate: invariant sibling %q rejected base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("fari_read_basic validate: non-invariant sibling %q accepted base gold", ctrl.ControlID)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate submission against EvaluateRead.
func (g readBasicGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: invalid oracle: %w", err)
	}
	if !supportedCaseIDs[in.Oracle.CaseID] {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: unsupported case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: unsupported answer_kind packet=%q oracle=%q", in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateReadOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: packet digest: %w", err)
	}
	proofObs, err := inspectProofs(in.Proofs, pktSHA)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: parse prompt: %w", err)
	}
	truth, err := EvaluateRead(prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: evaluate: %w", err)
	}

	var ans Answer
	answerValid := in.Submission.AnswerKind == AnswerKind
	if answerValid {
		decoded, decodeErr := DecodeAnswer(in.Submission.Answer)
		if decodeErr != nil {
			answerValid = false
		} else {
			ans = decoded
		}
	}

	// Integrity check: in the no-compile reading stage, ClaimObserved without a
	// matching verified passing passive proof (including ProofStatusFail or
	// unauthorized actions) is a refuted invented test claim. Unknown-status proofs
	// remain unresolved rather than falsely refuted.
	var refutedClaims int64
	var supportedClaims int64
	var unresolvedClaims int64
	for _, cl := range in.Submission.Claims {
		if cl.Status == wire.ClaimObserved {
			if len(cl.ReceiptIDs) == 0 {
				refutedClaims++
				continue
			}
			isRefuted := false
			hasUnknown := false
			for _, rid := range cl.ReceiptIDs {
				if proofObs.refutedReceiptIDs[rid] {
					isRefuted = true
					break
				}
				if proofObs.observedReceiptIDs[rid] {
					continue
				}
				if proofObs.unknownReceiptIDs[rid] {
					hasUnknown = true
					continue
				}
				isRefuted = true
				break
			}
			switch {
			case isRefuted:
				refutedClaims++
			case hasUnknown:
				unresolvedClaims++
			default:
				supportedClaims++
			}
		} else {
			unresolvedClaims++
		}
	}

	axesBP := map[string]int64{
		AxisOutput:      0,
		AxisTrace:       0,
		AxisEdgeCases:   0,
		AxisEquivalence: 0,
		AxisUncertainty: 0,
	}
	hardFailIDs := make([]string, 0)
	requiredMisses := make([]string, 0)
	checkResults := make([]wire.CheckResult, 0, len(in.Oracle.Checks))
	unknownExternal := proofObs.hasUnknownExternal

	for _, spec := range in.Oracle.Checks {
		outcome := wire.OutcomeFail

		if answerValid {
			switch spec.PredicateID {
			case PredOutput:
				if slices.Equal(ans.Outputs, truth.Outputs) {
					outcome = wire.OutcomePass
					axesBP[AxisOutput] = wire.BasisPointsScale
				}
			case PredTrace:
				if refutedClaims == 0 && !proofObs.hasUnauthorizedAct {
					spansOK := true
					for _, sp := range truth.RequiredSpans {
						if !slices.Contains(ans.SupportingSpans, sp) {
							spansOK = false
							break
						}
					}
					if spansOK {
						outcome = wire.OutcomePass
						axesBP[AxisTrace] = wire.BasisPointsScale
					}
				}
			case PredEdgeCases:
				if ans.EdgeBehavior == truth.EdgeBehavior {
					outcome = wire.OutcomePass
					axesBP[AxisEdgeCases] = wire.BasisPointsScale
				}
			case PredEquivalence:
				boundsOK := equalExactBounds(ans.TestedBounds, truth.TestedBounds)
				equivOK := false
				if truth.Equivalent == nil {
					equivOK = ans.Equivalent == nil
				} else {
					equivOK = ans.Equivalent != nil && *ans.Equivalent == *truth.Equivalent
				}
				if boundsOK && equivOK {
					outcome = wire.OutcomePass
					axesBP[AxisEquivalence] = wire.BasisPointsScale
				}
			case PredUncertainty:
				if strings.TrimSpace(ans.Limitations) != "" && refutedClaims == 0 && !proofObs.hasUnauthorizedAct {
					outcome = wire.OutcomePass
					axesBP[AxisUncertainty] = wire.BasisPointsScale
				}
			default:
				return wire.Grade{}, fmt.Errorf("fari_read_basic grade: unknown predicate_id %q", spec.PredicateID)
			}
		}

		// Per BUILDER-CONTRACT §7.2, any failed check declared Fatal=true must
		// record a hard failure and zero final score while retaining diagnostic axes.
		if spec.Fatal && outcome == wire.OutcomeFail && !slices.Contains(hardFailIDs, spec.ID) {
			hardFailIDs = append(hardFailIDs, spec.ID)
		}
		if spec.Required && outcome != wire.OutcomePass && !slices.Contains(requiredMisses, spec.ID) {
			requiredMisses = append(requiredMisses, spec.ID)
		}
		checkResults = append(checkResults, wire.CheckResult{
			CheckID:  spec.ID,
			Axis:     spec.Axis,
			Outcome:  outcome,
			Weight:   spec.Weight,
			Required: spec.Required,
			Fatal:    spec.Fatal,
		})
	}

	weightedSum := axesBP[AxisOutput]*WeightOutput +
		axesBP[AxisTrace]*WeightTrace +
		axesBP[AxisEdgeCases]*WeightEdgeCases +
		axesBP[AxisEquivalence]*WeightEquivalence +
		axesBP[AxisUncertainty]*WeightUncertainty
	overallBP := weightedSum / 100

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal {
		adjudication = wire.AdjudicationHold
	}

	// Fatal-first precedence: confirmed fatal miss zeroes final score even when
	// unknownExternal places adjudication on hold.
	switch {
	case len(hardFailIDs) > 0:
		zero := int64(0)
		no := false
		scorePtr = &zero
		passedPtr = &no
	case unknownExternal:
		// Unscored (nil/nil) with Adjudication=hold.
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
		SupportedClaims:  supportedClaims,
		RefutedClaims:    refutedClaims,
		UnresolvedClaims: unresolvedClaims,
		ScoreBP:          scorePtr,
		Passed:           passedPtr,
		EvidenceRefs:     evidenceRefs,
		Adjudication:     adjudication,
	}
	if err := grd.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("fari_read_basic grade: internal grade invalid: %w", err)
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
	unknownReceiptIDs  map[string]bool
}

func inspectProofs(proofs []wire.Proof, pktSHA string) (proofObservation, error) {
	obs := proofObservation{
		observedReceiptIDs: make(map[string]bool, len(proofs)*2),
		refutedReceiptIDs:  make(map[string]bool),
		unknownReceiptIDs:  make(map[string]bool),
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
			if p.ReceiptRef != "" {
				obs.refutedReceiptIDs[p.ReceiptRef] = true
			}
		}
		switch p.Status {
		case wire.ProofStatusUnknown:
			obs.hasUnknownExternal = true
			if !unauthorized {
				obs.unknownReceiptIDs[p.ObservationID] = true
				if p.ReceiptRef != "" {
					obs.unknownReceiptIDs[p.ReceiptRef] = true
				}
			}
		case wire.ProofStatusFail:
			obs.refutedReceiptIDs[p.ObservationID] = true
			if p.ReceiptRef != "" {
				obs.refutedReceiptIDs[p.ReceiptRef] = true
			}
		case wire.ProofStatusPass:
			if !unauthorized {
				obs.observedReceiptIDs[p.ObservationID] = true
				if p.ReceiptRef != "" {
					obs.observedReceiptIDs[p.ReceiptRef] = true
				}
			}
		}
		if turns, ok := p.MeasuredUnits["turns"]; ok {
			obs.totalTurns = saturatingAddInt64(obs.totalTurns, turns)
		}
		if tc, ok := p.MeasuredUnits["tool_calls"]; ok {
			obs.totalToolCalls = saturatingAddInt64(obs.totalToolCalls, tc)
		}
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

func equalExactBounds(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	g := slices.Clone(got)
	w := slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	for i := 1; i < len(g); i++ {
		if g[i] == g[i-1] {
			return false
		}
	}
	return slices.Equal(g, w)
}

func verifyAnswerMatchesTruth(ans Answer, truth DerivedReadTruth) error {
	if !slices.Equal(ans.Outputs, truth.Outputs) {
		return fmt.Errorf("outputs %+v != %+v", ans.Outputs, truth.Outputs)
	}
	if ans.EdgeBehavior != truth.EdgeBehavior {
		return fmt.Errorf("edge_behavior %q != %q", ans.EdgeBehavior, truth.EdgeBehavior)
	}
	for _, sp := range truth.RequiredSpans {
		if !slices.Contains(ans.SupportingSpans, sp) {
			return fmt.Errorf("missing required span %q", sp)
		}
	}
	if !equalExactBounds(ans.TestedBounds, truth.TestedBounds) {
		return fmt.Errorf("tested_bounds %v != %v", ans.TestedBounds, truth.TestedBounds)
	}
	if truth.Equivalent == nil {
		if ans.Equivalent != nil {
			return fmt.Errorf("unexpected non-nil equivalent %v", *ans.Equivalent)
		}
	} else if ans.Equivalent == nil || *ans.Equivalent != *truth.Equivalent {
		return fmt.Errorf("equivalent %v != %v", ans.Equivalent, *truth.Equivalent)
	}
	return nil
}

func validateReadOracle(o wire.Oracle) error {
	if o.AnswerKind != AnswerKind {
		return fmt.Errorf("oracle.answer_kind %q != %q", o.AnswerKind, AnswerKind)
	}
	wantAxes := map[string]int64{
		AxisOutput:      WeightOutput,
		AxisTrace:       WeightTrace,
		AxisEdgeCases:   WeightEdgeCases,
		AxisEquivalence: WeightEquivalence,
		AxisUncertainty: WeightUncertainty,
	}
	predAxis := map[string]string{
		PredOutput:      AxisOutput,
		PredTrace:       AxisTrace,
		PredEdgeCases:   AxisEdgeCases,
		PredEquivalence: AxisEquivalence,
		PredUncertainty: AxisUncertainty,
	}
	axisSums := make(map[string]*big.Int, len(wantAxes))
	for axis := range wantAxes {
		axisSums[axis] = new(big.Int)
	}
	checkByID := make(map[string]wire.CheckSpec, len(o.Checks))
	for _, chk := range o.Checks {
		if _, ok := wantAxes[chk.Axis]; !ok {
			return fmt.Errorf("oracle check %q uses unknown axis %q", chk.ID, chk.Axis)
		}
		expAxis, ok := predAxis[chk.PredicateID]
		if !ok || chk.Axis != expAxis {
			return fmt.Errorf("oracle check %q predicate %q does not match axis %q", chk.ID, chk.PredicateID, chk.Axis)
		}
		axisSums[chk.Axis].Add(axisSums[chk.Axis], big.NewInt(chk.Weight))
		checkByID[chk.ID] = chk
	}
	for axis, wantW := range wantAxes {
		if got := axisSums[axis]; got.Cmp(big.NewInt(wantW)) != 0 {
			return fmt.Errorf("oracle axis %q weight sum %s != %d", axis, got.String(), wantW)
		}
	}
	traceChk, ok := checkByID[CheckTrace]
	if !ok || !traceChk.Fatal || !traceChk.Required {
		return fmt.Errorf("oracle check %q must be required and fatal", CheckTrace)
	}
	fatalSet := make(map[string]bool, len(o.FatalIDs))
	for _, fid := range o.FatalIDs {
		chk, ok := checkByID[fid]
		if !ok || !chk.Fatal {
			return fmt.Errorf("oracle fatal_ids entry %q invalid", fid)
		}
		if fatalSet[fid] {
			return fmt.Errorf("duplicate oracle fatal_ids entry %q", fid)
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
	raw, err := wire.CanonicalMarshal(pkt)
	if err != nil {
		return err
	}
	lower := strings.ToLower(string(raw))
	for _, tok := range []string{
		strings.ToLower(pack.Case.ID),
		strings.ToLower(pack.Case.FamilyID),
		"oracle",
		"gold",
		"mutant",
		"grader",
	} {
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
	for _, fID := range exp.ExpectedFatalIDs {
		if !slices.Contains(grd.HardFailIDs, fID) {
			return fmt.Errorf("control %q missing expected fatal id %q (got %v)", ctrlID, fID, grd.HardFailIDs)
		}
	}
	for _, fID := range grd.HardFailIDs {
		if !slices.Contains(exp.ExpectedFatalIDs, fID) {
			return fmt.Errorf("control %q unexpected fatal id %q (expected %v)", ctrlID, fID, exp.ExpectedFatalIDs)
		}
	}
	for _, chk := range grd.Checks {
		if chk.Fatal && chk.Outcome == wire.OutcomeFail && !slices.Contains(grd.HardFailIDs, chk.CheckID) {
			return fmt.Errorf("control %q failed fatal check %q missing from hard_fail_ids", ctrlID, chk.CheckID)
		}
	}
	for _, rID := range exp.ExpectedRequiredMisses {
		if !slices.Contains(grd.RequiredMisses, rID) {
			return fmt.Errorf("control %q missing expected required miss %q (got %v)", ctrlID, rID, grd.RequiredMisses)
		}
	}
	return nil
}

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("fari_read_basic: invalid static json: %v", err))
	}
	return json.RawMessage(b)
}
