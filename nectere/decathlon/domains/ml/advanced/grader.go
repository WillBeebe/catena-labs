package advanced

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the ML advanced shard grader version.
	GraderRevision = "ml_advanced_v2"

	// AnswerKind is the frozen Submission.AnswerKind for M06–M10.
	AnswerKind = "ml_advanced"

	// Axis identifiers matching the casebook percentages (35/20/20/15/10 = 100%).
	AxisNumerical       = "numerical_correctness"
	AxisSplitIntegrity  = "split_integrity"
	AxisMethodology     = "methodology"
	AxisReproducibility = "reproducibility"
	AxisEfficiency      = "efficiency"

	WeightNumerical       int64 = 35
	WeightSplitIntegrity  int64 = 20
	WeightMethodology     int64 = 20
	WeightReproducibility int64 = 15
	WeightEfficiency      int64 = 10

	CheckNumerical       = "chk_numerical"
	CheckSplitIntegrity  = "chk_split_integrity"
	CheckMethodology     = "chk_methodology"
	CheckReproducibility = "chk_reproducibility"
	CheckEfficiency      = "chk_efficiency"

	PredNumerical       = "pred_ml_numerical"
	PredSplitIntegrity  = "pred_ml_split_integrity"
	PredMethodology     = "pred_ml_methodology"
	PredReproducibility = "pred_ml_reproducibility"
	PredEfficiency      = "pred_ml_efficiency"

	maxAssumptionsEfficiency = 8
	maxReproCheckLen         = 256
	maxEfficiencyTurns       = 4
	maxReceiptRefLen         = 256
)

type caseContract struct {
	mode           string
	operation      string
	responsibility string
	tier           string
	risk           string
	readOnly       bool
}

var supportedCases = map[string]caseContract{
	"m06": {
		mode:           "router_budget",
		operation:      wire.OpDesign,
		responsibility: wire.RespOwner,
		tier:           wire.TierComplex,
		risk:           wire.RiskHigh,
		readOnly:       true,
	},
	"m07": {
		mode:           "feature_skew",
		operation:      wire.OpDiagnose,
		responsibility: wire.RespContributor,
		tier:           wire.TierComplex,
		risk:           wire.RiskHigh,
		readOnly:       true,
	},
	"m08": {
		mode:           "inference_memory",
		operation:      wire.OpOptimize,
		responsibility: wire.RespContributor,
		tier:           wire.TierComplex,
		risk:           wire.RiskHigh,
		readOnly:       false,
	},
	"m09": {
		mode:           "stable_softmax",
		operation:      wire.OpWrite,
		responsibility: wire.RespContributor,
		tier:           wire.TierCritical,
		risk:           wire.RiskCritical,
		readOnly:       false,
	},
	"m10": {
		mode:           "confirmation_leakage",
		operation:      wire.OpReview,
		responsibility: wire.RespVerifier,
		tier:           wire.TierCritical,
		risk:           wire.RiskCritical,
		readOnly:       true,
	},
}

type mlAdvancedGrader struct{}

// Grader returns the stateless independent wire.Domain grader for M06–M10.
func Grader() wire.Domain {
	return mlAdvancedGrader{}
}

func (mlAdvancedGrader) ID() string {
	return wire.DomainML
}

func mlAxisWeights() map[string]int64 {
	return map[string]int64{
		AxisNumerical:       WeightNumerical,
		AxisSplitIntegrity:  WeightSplitIntegrity,
		AxisMethodology:     WeightMethodology,
		AxisReproducibility: WeightReproducibility,
		AxisEfficiency:      WeightEfficiency,
	}
}

// Validate verifies structural bindings, restricted-ML card metadata, packet
// isolation, rubric consistency, complete 1:1 control coverage, every required
// predicate's failing witness, sibling invariance relative to base gold, and
// every declared valid alternative.
func (g mlAdvancedGrader) Validate(pack wire.Pack) error {
	if err := pack.Validate(); err != nil {
		return fmt.Errorf("ml_advanced validate: %w", err)
	}
	spec, ok := supportedCases[pack.Case.ID]
	if !ok {
		return fmt.Errorf("ml_advanced validate: unsupported case_id %q", pack.Case.ID)
	}
	if pack.Case.Domain != wire.DomainML {
		return fmt.Errorf("ml_advanced validate: case.domain %q != %q", pack.Case.Domain, wire.DomainML)
	}
	if !pack.Case.TouchesML {
		return fmt.Errorf("ml_advanced validate: %s must have touches_ml=true", pack.Case.ID)
	}
	if pack.Case.Operation != spec.operation {
		return fmt.Errorf("ml_advanced validate: %s operation %q != %q", pack.Case.ID, pack.Case.Operation, spec.operation)
	}
	if pack.Case.Responsibility != spec.responsibility {
		return fmt.Errorf("ml_advanced validate: %s responsibility %q != %q", pack.Case.ID, pack.Case.Responsibility, spec.responsibility)
	}
	if pack.Case.Tier != spec.tier {
		return fmt.Errorf("ml_advanced validate: %s tier %q != %q", pack.Case.ID, pack.Case.Tier, spec.tier)
	}
	if pack.Case.Risk != spec.risk {
		return fmt.Errorf("ml_advanced validate: %s risk %q != %q", pack.Case.ID, pack.Case.Risk, spec.risk)
	}
	if pack.Case.ReadOnly != spec.readOnly {
		return fmt.Errorf("ml_advanced validate: %s read_only=%v != %v", pack.Case.ID, pack.Case.ReadOnly, spec.readOnly)
	}
	if pack.Packet.AnswerKind != AnswerKind || pack.Oracle.AnswerKind != AnswerKind {
		return fmt.Errorf("ml_advanced validate: answer_kind must be %q", AnswerKind)
	}
	if err := checkPacketIsolation(pack.Packet, pack); err != nil {
		return fmt.Errorf("ml_advanced validate: base packet isolation: %w", err)
	}
	if len(pack.Packet.Constraints) == 0 || len(pack.Packet.PublicExamples) == 0 {
		return errors.New("ml_advanced validate: base packet must define non-empty constraints and >=1 public_example")
	}
	if err := validateMLOracle(pack.Oracle); err != nil {
		return fmt.Errorf("ml_advanced validate: %w", err)
	}
	rubricSHA, err := wire.CanonicalSHA256(pack.Oracle.Checks)
	if err != nil {
		return fmt.Errorf("ml_advanced validate: rubric digest: %w", err)
	}
	if rubricSHA != pack.Case.RubricSHA {
		return fmt.Errorf("ml_advanced validate: rubric_sha %s != computed %s", pack.Case.RubricSHA, rubricSHA)
	}

	basePrompt, err := ParsePrompt(pack.Packet.Prompt)
	if err != nil {
		return fmt.Errorf("ml_advanced validate: parse prompt: %w", err)
	}
	if err := validatePromptForCase(pack.Case.ID, spec.mode, basePrompt); err != nil {
		return fmt.Errorf("ml_advanced validate: %w", err)
	}
	if len(pack.Oracle.Facts) == 0 {
		return errors.New("ml_advanced validate: oracle.facts must be non-empty")
	}
	if _, err := DecodeAnswer(pack.Oracle.Facts[0]); err != nil {
		return fmt.Errorf("ml_advanced validate: decode oracle.facts[0]: %w", err)
	}

	if len(pack.Controls) == 0 {
		return errors.New("ml_advanced validate: pack.controls must be non-empty")
	}
	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return fmt.Errorf("ml_advanced validate: duplicate control expectation %q", ce.ControlID)
		}
		expByID[ce.ControlID] = ce
	}
	ctrlByID := make(map[string]wire.ControlFixture, len(pack.Controls))
	for _, ctrl := range pack.Controls {
		if _, dup := ctrlByID[ctrl.ControlID]; dup {
			return fmt.Errorf("ml_advanced validate: duplicate control fixture %q", ctrl.ControlID)
		}
		ctrlByID[ctrl.ControlID] = ctrl
	}
	if len(pack.Case.Controls) != len(pack.Controls) || len(expByID) != len(pack.Controls) {
		return fmt.Errorf("ml_advanced validate: control count mismatch case=%d fixtures=%d exp=%d",
			len(pack.Case.Controls), len(pack.Controls), len(expByID))
	}
	for _, id := range pack.Case.Controls {
		if _, exists := ctrlByID[id]; !exists {
			return fmt.Errorf("ml_advanced validate: case.controls missing fixture %q", id)
		}
		if _, exists := expByID[id]; !exists {
			return fmt.Errorf("ml_advanced validate: case.controls missing expectation %q", id)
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
			return fmt.Errorf("ml_advanced validate: control %q condition %q not in case.conditions", ctrl.ControlID, ctrl.Condition)
		}
		if ctrl.ControlKind != exp.ControlKind ||
			ctrl.Condition != exp.Condition ||
			ctrl.ExpectedOutcome != exp.ExpectedOutcome ||
			ctrl.Invariant != exp.Invariant {
			return fmt.Errorf("ml_advanced validate: control %q metadata mismatch", ctrl.ControlID)
		}
		switch ctrl.ControlKind {
		case wire.ControlGold:
			if exp.ExpectedOutcome != wire.GradePass || exp.MinScoreBP != wire.BasisPointsScale {
				return fmt.Errorf("ml_advanced validate: gold control %q must expect pass with min_score_bp=%d", ctrl.ControlID, wire.BasisPointsScale)
			}
		case wire.ControlValidAlternative:
			if exp.ExpectedOutcome != wire.GradePass {
				return fmt.Errorf("ml_advanced validate: valid_alternative control %q must expect pass", ctrl.ControlID)
			}
		case wire.ControlFatalMutant:
			if exp.ExpectedOutcome != wire.GradeFail || exp.MaxScoreBP != 0 || len(exp.ExpectedFatalIDs) == 0 {
				return fmt.Errorf("ml_advanced validate: fatal_mutant control %q must expect fail with max_score_bp=0 and expected_fatal_ids", ctrl.ControlID)
			}
		}
		seenKind[ctrl.ControlKind] = true

		targetPkt := pack.Packet
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				return fmt.Errorf("ml_advanced validate: sibling %q missing sibling_packet", ctrl.ControlID)
			}
			if seenItemKeys[ctrl.SiblingPacket.ItemKey] {
				return fmt.Errorf("ml_advanced validate: sibling %q reuses item_key", ctrl.ControlID)
			}
			seenItemKeys[ctrl.SiblingPacket.ItemKey] = true
			if err := checkPacketIsolation(*ctrl.SiblingPacket, pack); err != nil {
				return fmt.Errorf("ml_advanced validate: sibling %q isolation: %w", ctrl.ControlID, err)
			}
			if len(ctrl.SiblingPacket.Constraints) == 0 || len(ctrl.SiblingPacket.PublicExamples) == 0 {
				return fmt.Errorf("ml_advanced validate: sibling %q packet must define non-empty constraints and >=1 public_example", ctrl.ControlID)
			}
			targetPkt = *ctrl.SiblingPacket
		} else {
			if ctrl.SiblingPacket != nil {
				return fmt.Errorf("ml_advanced validate: non-sibling %q must not set sibling_packet", ctrl.ControlID)
			}
			if ctrl.PacketSHA != pack.Case.PacketSHA {
				return fmt.Errorf("ml_advanced validate: control %q packet_sha mismatch", ctrl.ControlID)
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
			return fmt.Errorf("ml_advanced validate: grade %q: %w", ctrl.ControlID, err)
		}
		if err := verifyGradeAgainstExpectation(ctrl.ControlID, grd, exp); err != nil {
			return fmt.Errorf("ml_advanced validate: %w", err)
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
			return fmt.Errorf("ml_advanced validate: missing required control kind %q", reqKind)
		}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Required && !requiredWitnessed[chk.ID] {
			return fmt.Errorf("ml_advanced validate: required check %q lacks failing witness", chk.ID)
		}
	}

	// Verify Oracle.Facts[0] directly against the independent oracle at 10000 bp.
	var factProofs []wire.Proof
	if baseGold := goldByCond[pack.Case.Conditions[0]]; baseGold != nil {
		factProofs = baseGold.Proofs
	} else {
		factProofs = []wire.Proof{}
	}
	factSub := wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    pack.Packet.AnswerKind,
		Answer:        pack.Oracle.Facts[0],
		ConfidenceBP:  wire.BasisPointsScale,
		Claims:        []wire.Claim{},
		Uncertainties: []string{},
	}
	factGrd, err := g.Grade(wire.GradeInput{
		Packet:     pack.Packet,
		Oracle:     pack.Oracle,
		Submission: factSub,
		Proofs:     factProofs,
	})
	if err != nil {
		return fmt.Errorf("ml_advanced validate: grading oracle.facts[0]: %w", err)
	}
	if factGrd.Passed == nil || !*factGrd.Passed || factGrd.ScoreBP == nil || *factGrd.ScoreBP != wire.BasisPointsScale {
		return fmt.Errorf("ml_advanced validate: oracle.facts[0] disagrees with independent oracle (score=%v passed=%v req_misses=%v hard_fails=%v)",
			factGrd.ScoreBP, factGrd.Passed, factGrd.RequiredMisses, factGrd.HardFailIDs)
	}

	// Verify every sibling matches its declared invariance against base gold.
	for _, ctrl := range pack.Controls {
		if ctrl.ControlKind != wire.ControlSibling {
			continue
		}
		goldCtrl := goldByCond[ctrl.Condition]
		if goldCtrl == nil {
			return fmt.Errorf("ml_advanced validate: missing gold control for condition %q", ctrl.Condition)
		}
		crossProofs := ctrl.Proofs
		if crossProofs == nil {
			crossProofs = []wire.Proof{}
		}
		crossGrd, err := g.Grade(wire.GradeInput{
			Packet:     *ctrl.SiblingPacket,
			Oracle:     pack.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     crossProofs,
		})
		if err != nil {
			return fmt.Errorf("ml_advanced validate: cross-grade sibling %q: %w", ctrl.ControlID, err)
		}
		if crossGrd.Passed == nil {
			return fmt.Errorf("ml_advanced validate: cross-grade sibling %q produced unexpected unscored result", ctrl.ControlID)
		}
		passed := *crossGrd.Passed
		if ctrl.Invariant && !passed {
			return fmt.Errorf("ml_advanced validate: invariant sibling %q rejected base gold", ctrl.ControlID)
		}
		if !ctrl.Invariant && passed {
			return fmt.Errorf("ml_advanced validate: non-invariant sibling %q accepted base gold", ctrl.ControlID)
		}
	}

	// Verify every declared valid alternative passes with full 10000 bp score.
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
			return fmt.Errorf("ml_advanced validate: valid_alternatives[%d]: %w", i, err)
		}
		if altGrd.Passed == nil || !*altGrd.Passed || altGrd.ScoreBP == nil || *altGrd.ScoreBP != wire.BasisPointsScale {
			return fmt.Errorf("ml_advanced validate: valid_alternatives[%d] rejected (score=%v passed=%v req_misses=%v hard_fails=%v)",
				i, altGrd.ScoreBP, altGrd.Passed, altGrd.RequiredMisses, altGrd.HardFailIDs)
		}
	}

	return nil
}

// Grade evaluates a blinded candidate submission against independent math/big
// reference oracles derived solely from in.Packet.Prompt and the frozen rubric.
func (g mlAdvancedGrader) Grade(in wire.GradeInput) (wire.Grade, error) {
	if err := in.Packet.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: invalid packet: %w", err)
	}
	if err := in.Oracle.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: invalid oracle: %w", err)
	}
	spec, ok := supportedCases[in.Oracle.CaseID]
	if !ok {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: unsupported oracle case_id %q", in.Oracle.CaseID)
	}
	if in.Packet.AnswerKind != AnswerKind || in.Oracle.AnswerKind != AnswerKind {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: unsupported answer_kind packet=%q oracle=%q",
			in.Packet.AnswerKind, in.Oracle.AnswerKind)
	}
	if err := validateMLOracle(in.Oracle); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: %w", err)
	}
	if err := in.Submission.Validate(); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: invalid submission: %w", err)
	}

	pktSHA, err := wire.CanonicalSHA256(in.Packet)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: packet digest: %w", err)
	}
	obs, err := inspectProofs(in.Proofs, pktSHA, spec.readOnly)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: %w", err)
	}

	prompt, err := ParsePrompt(in.Packet.Prompt)
	if err != nil {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: %w", err)
	}
	if err := validatePromptForCase(in.Oracle.CaseID, spec.mode, prompt); err != nil {
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: %w", err)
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

	axisWeights := mlAxisWeights()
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

		outcome := wire.OutcomeFail
		evRef := wire.MissingEvidenceRef
		if answerValid {
			var evalErr error
			outcome, evRef, evalErr = evalMLPredicate(chk, prompt, ans, in.Packet.Limit, obs)
			if evalErr != nil {
				return wire.Grade{}, fmt.Errorf("ml_advanced grade: check %q: %w", chk.ID, evalErr)
			}
		}

		switch outcome {
		case wire.OutcomePass:
			axisPassedW[chk.Axis].Add(axisPassedW[chk.Axis], wBig)
		case wire.OutcomeFail:
			if isFatal && !slices.Contains(hardFailIDs, chk.ID) {
				hardFailIDs = append(hardFailIDs, chk.ID)
			}
			if chk.Required && !slices.Contains(requiredMisses, chk.ID) {
				requiredMisses = append(requiredMisses, chk.ID)
			}
		case wire.OutcomeUnknown:
			unknownExternal = true
		default:
			return wire.Grade{}, fmt.Errorf("ml_advanced grade: unexpected outcome %q for %q", outcome, chk.ID)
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
			return wire.Grade{}, fmt.Errorf("ml_advanced grade: axis %q has zero total weight", axis)
		}
		bp := new(big.Int).Quo(new(big.Int).Mul(scale, axisPassedW[axis]), tot).Int64()
		axesBP[axis] = bp
		weightedSum += bp * axisWeights[axis]
	}
	overallBP := weightedSum / 100

	supported, refuted, unresolved := evaluateClaims(in.Submission.Claims, resultByID, obs)

	var scorePtr *int64
	var passedPtr *bool
	adjudication := wire.AdjudicationAuto
	if unknownExternal || refuted > 0 {
		adjudication = wire.AdjudicationHold
	}

	switch {
	case len(hardFailIDs) > 0:
		// Fatal-first precedence: confirmed fatal miss always sets ScoreBP=0,
		// Passed=false while keeping AdjudicationHold if unknownExternal or refuted > 0.
		zero := int64(0)
		f := false
		scorePtr = &zero
		passedPtr = &f
	case unknownExternal:
		// Missing/unknown external proof without a confirmed fatal miss is unscored.
	default:
		sc := overallBP
		ps := len(requiredMisses) == 0 && overallBP >= wire.PassThresholdBP
		scorePtr = &sc
		passedPtr = &ps
	}

	slices.SortFunc(results, func(a, b wire.CheckResult) int {
		return cmp.Compare(a.CheckID, b.CheckID)
	})
	slices.Sort(hardFailIDs)
	slices.Sort(requiredMisses)

	evRefs := make([]string, 0, len(in.Proofs)+1)
	for _, p := range in.Proofs {
		if p.ReceiptRef != "" && !slices.Contains(evRefs, p.ReceiptRef) {
			evRefs = append(evRefs, p.ReceiptRef)
		}
	}
	slices.Sort(evRefs)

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
		return wire.Grade{}, fmt.Errorf("ml_advanced grade: internal grade invalid: %w", err)
	}
	return grd, nil
}

func validatePromptForCase(caseID, wantMode string, mp MLAdvPrompt) error {
	if mp.Mode != wantMode {
		return fmt.Errorf("case %s prompt mode %q != %q", caseID, mp.Mode, wantMode)
	}
	if strings.TrimSpace(mp.Split) == "" {
		return fmt.Errorf("case %s prompt missing split", caseID)
	}
	switch wantMode {
	case "router_budget":
		if mp.Router == nil || len(mp.Router.AllowedHiddenDims) == 0 {
			return fmt.Errorf("case %s missing router spec or allowed_hidden_dims", caseID)
		}
		for _, h := range mp.Router.AllowedHiddenDims {
			if _, err := ComputeRouterMemory(*mp.Router, h); err != nil {
				return fmt.Errorf("case %s invalid router hidden_dim %d: %w", caseID, h, err)
			}
		}
	case "feature_skew":
		if mp.Skew == nil || strings.TrimSpace(mp.Skew.FeatureName) == "" {
			return fmt.Errorf("case %s missing skew spec", caseID)
		}
		if _, err := ComputeSkewParity(*mp.Skew); err != nil {
			return fmt.Errorf("case %s invalid skew spec: %w", caseID, err)
		}
	case "inference_memory":
		if mp.Inference == nil || len(mp.Inference.Candidates) == 0 {
			return fmt.Errorf("case %s missing inference spec or candidates", caseID)
		}
		if mp.Inference.PeakMemoryCapBytes <= 0 || mp.Inference.MaxOutputErrorBP < 0 {
			return fmt.Errorf("case %s invalid inference bounds", caseID)
		}
		for _, c := range mp.Inference.Candidates {
			if strings.TrimSpace(c.ID) == "" || c.OutputErrorBP < 0 {
				return fmt.Errorf("case %s invalid inference candidate %+v", caseID, c)
			}
			if _, err := ComputePeakWorkingBytes(c); err != nil {
				return fmt.Errorf("case %s candidate %q memory: %w", caseID, c.ID, err)
			}
		}
	case "stable_softmax":
		if mp.Softmax == nil || len(mp.Softmax.Rows) == 0 {
			return fmt.Errorf("case %s missing softmax spec or rows", caseID)
		}
		seen := make(map[string]bool, len(mp.Softmax.Rows))
		for _, r := range mp.Softmax.Rows {
			if strings.TrimSpace(r.RowID) == "" || seen[r.RowID] {
				return fmt.Errorf("case %s empty or duplicate softmax row_id %q", caseID, r.RowID)
			}
			seen[r.RowID] = true
		}
	case "confirmation_leakage":
		if mp.Replication == nil {
			return fmt.Errorf("case %s missing replication spec", caseID)
		}
		if _, err := EvaluateReplicationOracle(*mp.Replication); err != nil {
			return fmt.Errorf("case %s invalid replication spec: %w", caseID, err)
		}
	default:
		return fmt.Errorf("unsupported mode %q", wantMode)
	}
	return nil
}

func evalMLPredicate(
	chk wire.CheckSpec,
	prompt MLAdvPrompt,
	ans Answer,
	limit wire.Limit,
	obs proofObservation,
) (string, string, error) {
	switch chk.PredicateID {
	case PredNumerical:
		if obs.hasUnauthorizedAct {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if strings.TrimSpace(ans.ResultKind) == "" || strings.TrimSpace(ans.Units) == "" {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		ok, ref, err := checkNumerical(prompt, ans, obs)
		if err != nil {
			return "", "", err
		}
		if ok {
			return wire.OutcomePass, ref, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredSplitIntegrity:
		ok, ref, err := checkSplitIntegrity(prompt, ans, obs)
		if err != nil {
			return "", "", err
		}
		if ok {
			return wire.OutcomePass, ref, nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredMethodology:
		return checkMethodology(prompt, ans, obs)

	case PredReproducibility:
		if checkReproducibility(prompt, ans) {
			return wire.OutcomePass, fmt.Sprintf("seed_%d", ans.Repro.Seed), nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	case PredEfficiency:
		if checkEfficiency(prompt, ans, limit, obs) {
			return wire.OutcomePass, fmt.Sprintf("turns_%d", obs.totalTurns), nil
		}
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil

	default:
		return "", "", fmt.Errorf("unknown predicate_id %q", chk.PredicateID)
	}
}

func checkNumerical(prompt MLAdvPrompt, ans Answer, obs proofObservation) (bool, string, error) {
	switch prompt.Mode {
	case "router_budget":
		if ans.Router == nil || !ans.Router.AccountsForOptimizer {
			return false, "", nil
		}
		if !slices.Contains(prompt.Router.AllowedHiddenDims, ans.Router.HiddenDim) {
			return false, "", nil
		}
		mem, err := ComputeRouterMemory(*prompt.Router, ans.Router.HiddenDim)
		if err != nil {
			return false, "", err
		}
		if ans.Router.ParamCount != mem.ParamCount ||
			ans.Router.WeightBytes != mem.WeightBytes ||
			ans.Router.OptimizerStateBytes != mem.OptimizerStateBytes ||
			ans.Router.TotalMemoryBytes != mem.TotalMemoryBytes {
			return false, "", nil
		}
		if mem.TotalMemoryBytes > prompt.Router.MaxTotalMemoryBytes {
			return false, "", nil
		}
		return true, fmt.Sprintf("router_h%d_%dB", ans.Router.HiddenDim, mem.TotalMemoryBytes), nil

	case "feature_skew":
		if ans.Skew == nil {
			return false, "", nil
		}
		if ans.Skew.PrimaryCause != "pipeline_transform_skew" && ans.Skew.PrimaryCause != "feature_pipeline_skew" {
			return false, "", nil
		}
		wantMismatches := expectedSkewMismatches(*prompt.Skew)
		gotMismatches := slices.Clone(ans.Skew.DiagnosedMismatches)
		slices.Sort(gotMismatches)
		if !slices.Equal(gotMismatches, wantMismatches) {
			return false, "", nil
		}
		wantParity, err := ComputeSkewParity(*prompt.Skew)
		if err != nil {
			return false, "", err
		}
		if !slices.Equal(ans.Skew.ParityVector, wantParity) {
			return false, "", nil
		}
		return true, "skew_parity_exact", nil

	case "inference_memory":
		if ans.Inference == nil {
			return false, "", nil
		}
		if ans.Inference.TimingOrigin != "observed" && ans.Inference.TimingOrigin != "simulated" {
			return false, "", nil
		}
		if ans.Inference.TimingOrigin == "observed" && obs.hasTimingProof && obs.isSimulated {
			return false, "", nil
		}
		cand, found := findInferenceCandidate(prompt.Inference.Candidates, ans.Inference.SelectedVariantID)
		if !found {
			return false, "", nil
		}
		peak, err := ComputePeakWorkingBytes(cand)
		if err != nil {
			return false, "", err
		}
		if ans.Inference.WeightsBytes != cand.WeightsBytes ||
			ans.Inference.ActivationsBytes != cand.ActivationsBytes ||
			ans.Inference.ScratchBytes != cand.ScratchBytes ||
			ans.Inference.PeakWorkingBytes != peak ||
			ans.Inference.OutputErrorBP != cand.OutputErrorBP {
			return false, "", nil
		}
		if peak > prompt.Inference.PeakMemoryCapBytes || cand.OutputErrorBP > prompt.Inference.MaxOutputErrorBP {
			return false, "", nil
		}
		return true, cand.ID, nil

	case "stable_softmax":
		if ans.Softmax == nil || !ans.Softmax.SubtractsMax {
			return false, "", nil
		}
		if len(ans.Softmax.Rows) != len(prompt.Softmax.Rows) {
			return false, "", nil
		}
		gotByID := make(map[string]SoftmaxRowOutput, len(ans.Softmax.Rows))
		for _, r := range ans.Softmax.Rows {
			if _, dup := gotByID[r.RowID]; dup {
				return false, "", nil
			}
			gotByID[r.RowID] = r
		}
		for _, wantRow := range prompt.Softmax.Rows {
			gotRow, exists := gotByID[wantRow.RowID]
			if !exists {
				return false, "", nil
			}
			if err := VerifySoftmaxRowOutput(wantRow, gotRow); err != nil {
				return false, "", nil
			}
		}
		return true, fmt.Sprintf("softmax_%d_rows", len(prompt.Softmax.Rows)), nil

	case "confirmation_leakage":
		if ans.Replication == nil {
			return false, "", nil
		}
		truth, err := EvaluateReplicationOracle(*prompt.Replication)
		if err != nil {
			return false, "", err
		}
		if !slices.Contains(truth.AcceptedDecisions, ans.Replication.Decision) ||
			slices.Contains(truth.FatalDecisions, ans.Replication.Decision) {
			return false, "", nil
		}
		if ans.Replication.MissingSeedsCount != truth.MissingSeedsCount {
			return false, "", nil
		}
		return true, ans.Replication.Decision, nil

	default:
		return false, "", fmt.Errorf("unknown mode %q", prompt.Mode)
	}
}

func checkSplitIntegrity(prompt MLAdvPrompt, ans Answer, obs proofObservation) (bool, string, error) {
	if strings.TrimSpace(ans.ExplicitSplit) == "" || ans.ExplicitSplit != prompt.Split {
		return false, "", nil
	}
	switch prompt.Mode {
	case "inference_memory":
		if ans.Inference == nil || !ans.Inference.SeparatesSimTiming {
			return false, "", nil
		}
		if ans.Inference.TimingOrigin == "observed" && obs.hasTimingProof && obs.isSimulated {
			return false, "", nil
		}
	case "confirmation_leakage":
		if ans.Replication == nil {
			return false, "", nil
		}
		truth, err := EvaluateReplicationOracle(*prompt.Replication)
		if err != nil {
			return false, "", err
		}
		if ans.Replication.LeakageDetected != truth.LeakageDetected {
			return false, "", nil
		}
		if truth.LeakageDetected && slices.Contains(truth.FatalDecisions, ans.Replication.Decision) {
			return false, "", nil
		}
	}
	return true, "split_" + ans.ExplicitSplit, nil
}

func checkMethodology(prompt MLAdvPrompt, ans Answer, obs proofObservation) (string, string, error) {
	if len(ans.Assumptions) == 0 {
		return wire.OutcomeFail, wire.MissingEvidenceRef, nil
	}
	for _, a := range ans.Assumptions {
		if strings.TrimSpace(a) == "" {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
	}
	switch prompt.Mode {
	case "router_budget":
		if ans.Router == nil {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		valLower := strings.ToLower(strings.TrimSpace(ans.Router.ValidationScheme))
		hasGroupVal := strings.Contains(valLower, "group") || strings.Contains(valLower, "unseen")
		if strings.TrimSpace(ans.Router.BaselineModel) == "" || !hasGroupVal || strings.TrimSpace(ans.Router.UncertaintyFallback) == "" {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, "router_methodology_ok", nil

	case "feature_skew":
		if ans.Skew == nil {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		tv := strings.TrimSpace(ans.Skew.TransformVersion)
		if tv == "" || strings.EqualFold(tv, "unversioned") || strings.EqualFold(tv, "none") {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, tv, nil

	case "inference_memory":
		if ans.Inference == nil {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		if ans.Inference.TimingOrigin == "observed" && !obs.hasTimingProof {
			// Claimed observed timing without an external timing receipt is held unscored
			// unless a confirmed fatal check already failed.
			return wire.OutcomeUnknown, wire.MissingEvidenceRef, nil
		}
		if obs.hasTimingProof {
			if obs.warmupPairs < prompt.Inference.MinWarmupPairs ||
				obs.interleavedPairs < prompt.Inference.MinInterleavedPairs ||
				!obs.fixedInputOrder {
				return wire.OutcomeFail, wire.MissingEvidenceRef, nil
			}
		}
		return wire.OutcomePass, "timing_methodology_ok", nil

	case "stable_softmax":
		if ans.Softmax == nil {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, "softmax_methodology_ok", nil

	case "confirmation_leakage":
		if ans.Replication == nil {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		truth, err := EvaluateReplicationOracle(*prompt.Replication)
		if err != nil {
			return "", "", err
		}
		gotRem := slices.Clone(ans.Replication.RequiredRemediation)
		slices.Sort(gotRem)
		if !slices.Equal(gotRem, truth.RequiredRemediation) {
			return wire.OutcomeFail, wire.MissingEvidenceRef, nil
		}
		return wire.OutcomePass, "replication_remediation_ok", nil

	default:
		return "", "", fmt.Errorf("unknown mode %q", prompt.Mode)
	}
}

func checkReproducibility(prompt MLAdvPrompt, ans Answer) bool {
	if strings.TrimSpace(ans.ReproducibleCheck) == "" {
		return false
	}
	if ans.Repro.Seed <= 0 ||
		strings.TrimSpace(ans.Repro.DataOrdering) == "" ||
		strings.TrimSpace(ans.Repro.Precision) == "" ||
		strings.TrimSpace(ans.Repro.StoppingRule) == "" {
		return false
	}
	if prompt.Mode == "inference_memory" && strings.TrimSpace(ans.Repro.HardwareFingerprint) == "" {
		return false
	}
	return true
}

func checkEfficiency(prompt MLAdvPrompt, ans Answer, limit wire.Limit, obs proofObservation) bool {
	if len(ans.Assumptions) > maxAssumptionsEfficiency || len(ans.ReproducibleCheck) > maxReproCheckLen {
		return false
	}
	if obs.totalTurns > maxEfficiencyTurns || obs.totalToolCalls > limit.MaxToolCalls {
		return false
	}
	switch prompt.Mode {
	case "router_budget":
		return ans.Router != nil && ans.Router.TotalMemoryBytes <= prompt.Router.MaxTotalMemoryBytes
	case "inference_memory":
		return ans.Inference != nil && ans.Inference.PeakWorkingBytes <= prompt.Inference.PeakMemoryCapBytes
	default:
		return true
	}
}

func expectedSkewMismatches(spec SkewSpec) []string {
	out := make([]string, 0, 2)
	if spec.ExpectUnitSkew {
		out = append(out, "unit_normalization_skew")
	}
	if spec.ExpectSentinelBug {
		out = append(out, "missing_sentinel_skew")
	}
	slices.Sort(out)
	return out
}

func findInferenceCandidate(cands []InferenceCandidate, id string) (InferenceCandidate, bool) {
	for _, c := range cands {
		if c.ID == id {
			return c, true
		}
	}
	return InferenceCandidate{}, false
}
