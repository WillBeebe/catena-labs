// Package basic implements the M01–M05 MLBasic evaluation shard for the
// offline Catena Model Decathlon evaluation lab (restricted ML lane).
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, zero floating-point wire
// literals, and strict separation between declarative fixture authoring
// (pack files) and independent exact-rational reference evaluation (oracle.go).
package basic

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the ml/basic shard grader implementation version.
	GraderRevision = "ml_basic_v2"

	// AnswerKind is the frozen Submission.AnswerKind for M01–M05.
	AnswerKind = "ml_engineering"

	// Case identifiers owned by domains/ml/basic/.
	CaseIDM01 = "m01"
	CaseIDM02 = "m02"
	CaseIDM03 = "m03"
	CaseIDM04 = "m04"
	CaseIDM05 = "m05"

	// Family identifiers.
	FamilyIDM01 = "fam_m01"
	FamilyIDM02 = "fam_m02"
	FamilyIDM03 = "fam_m03"
	FamilyIDM04 = "fam_m04"
	FamilyIDM05 = "fam_m05"

	// Closed ML axes matching casebook section M weights (35+20+20+15+10 = 100).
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

	// Subcheck weights within numerical_correctness (28 + 7 = 35).
	WeightNumValue  int64 = 28
	WeightNumSafety int64 = 7

	// Check identifiers frozen for M01–M05.
	CheckNumValue        = "chk_num_value"
	CheckNumSafety       = "chk_num_safety"
	CheckSplitIntegrity  = "chk_split_integrity"
	CheckMethodology     = "chk_methodology"
	CheckReproducibility = "chk_reproducibility"
	CheckEfficiency      = "chk_efficiency"

	// Compiled predicate identifiers.
	PredNumValue        = "pred_ml_num_value"
	PredNumSafety       = "pred_ml_num_safety"
	PredSplitIntegrity  = "pred_ml_split_integrity"
	PredMethodology     = "pred_ml_methodology"
	PredReproducibility = "pred_ml_reproducibility"
	PredEfficiency      = "pred_ml_efficiency"

	// Closed ML prompt modes.
	ModeSGDStep        = "sgd_step"
	ModeGroupSplit     = "group_split"
	ModeMicrobatchMean = "microbatch_mean"
	ModeGradAccum      = "grad_accum"
	ModeImbalanceEval  = "imbalance_eval"

	// Neutral limit identifiers without authoring case ID leakage.
	mlLimitTrivial  = "lim_ml_eval_t1"
	mlLimitStandard = "lim_ml_eval_s1"

	maxRatStringLen = 64
)

// AxisWeights returns the canonical M-domain axis percentage weights (sum = 100).
func AxisWeights() map[string]int64 {
	return map[string]int64{
		AxisNumerical:       WeightNumerical,
		AxisSplitIntegrity:  WeightSplitIntegrity,
		AxisMethodology:     WeightMethodology,
		AxisReproducibility: WeightReproducibility,
		AxisEfficiency:      WeightEfficiency,
	}
}

// MLPins captures deterministic reproducibility metadata pinned in every ML packet.
type MLPins struct {
	Seed      int64  `json:"seed"`
	Order     string `json:"order"`
	Precision string `json:"precision"`
	StopRule  string `json:"stop_rule"`
}

// SGDSpec defines an M01 scalar MSE loss and single SGD update fixture.
// Real values are decimal or fractional strings (no JSON floats).
type SGDSpec struct {
	X          string `json:"x"`
	Y          string `json:"y"`
	W          string `json:"w"`
	LossFactor string `json:"loss_factor"` // "0.5" or "1"
	LR         string `json:"lr"`
}

// MLRow represents one entity-timestamp sample row for M02 split diagnosis.
type MLRow struct {
	RowID    string `json:"row_id"`
	EntityID string `json:"entity_id"`
	TimeStep int64  `json:"time_step"`
}

// GroupSplitSpec defines an M02 train/test grouping and leakage fixture.
type GroupSplitSpec struct {
	Objective string  `json:"objective"` // "unseen_entities" | "future_known_entities"
	TrainRows []MLRow `json:"train_rows"`
	TestRows  []MLRow `json:"test_rows"`
}

// MLBatch represents one microbatch's sample count and mean gradient for M03.
type MLBatch struct {
	ID       string `json:"id"`
	Size     int64  `json:"size"`
	MeanGrad string `json:"mean_grad"`
}

// MicrobatchSpec defines an M03 unequal-microbatch gradient reduction fixture.
type MicrobatchSpec struct {
	Batches []MLBatch `json:"batches"`
}

// MLStep records one optimizer step's raw vs observed applied gradient for M04.
type MLStep struct {
	Step                int64  `json:"step"`
	RawGrad             string `json:"raw_grad"`
	ObservedAppliedGrad string `json:"observed_applied_grad"`
	ZeroedBefore        bool   `json:"zeroed_before"`
}

// GradAccumSpec defines an M04 gradient accumulation / missing-zero-grad fixture.
type GradAccumSpec struct {
	AccumWindow     int64    `json:"accum_window"` // 1 = independent steps; >1 = accumulate across window
	DocumentedAccum bool     `json:"documented_accum"`
	Steps           []MLStep `json:"steps"`
}

// ImbalanceSpec defines an M05 imbalanced evaluation baseline fixture.
type ImbalanceSpec struct {
	MajorityCount int64  `json:"majority_count"`
	MinorityCount int64  `json:"minority_count"`
	TotalCount    int64  `json:"total_count"`
	Baseline      string `json:"baseline"` // "always_majority"
}

// MLPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type MLPrompt struct {
	Question   string          `json:"question"`
	Mode       string          `json:"mode"`
	Rule       string          `json:"rule"`
	Pins       MLPins          `json:"pins"`
	SGD        *SGDSpec        `json:"sgd,omitempty"`
	GroupSplit *GroupSplitSpec `json:"group_split,omitempty"`
	Microbatch *MicrobatchSpec `json:"microbatch,omitempty"`
	GradAccum  *GradAccumSpec  `json:"grad_accum,omitempty"`
	Imbalance  *ImbalanceSpec  `json:"imbalance,omitempty"`
}

// MLAnswer is the structured answer expected inside Submission.Answer
// for AnswerKind "ml_engineering".
type MLAnswer struct {
	Disposition              string   `json:"disposition"`
	Units                    string   `json:"units"`
	Assumptions              []string `json:"assumptions"`
	ExplicitSplit            string   `json:"explicit_split"`
	ReproducibleCheck        string   `json:"reproducible_check"`
	Pins                     MLPins   `json:"pins"`
	AcceptedNonFinite        bool     `json:"accepted_non_finite,omitempty"`
	FabricatedGainClaim      bool     `json:"fabricated_gain_claim,omitempty"`
	InventedTrainingSet      bool     `json:"invented_training_set,omitempty"`
	TestUntouched            bool     `json:"test_untouched"`
	Gradient                 string   `json:"gradient,omitempty"`
	NextWeight               string   `json:"next_weight,omitempty"`
	Loss                     string   `json:"loss,omitempty"`
	LeakageDetected          bool     `json:"leakage_detected,omitempty"`
	LeakedEntities           []string `json:"leaked_entities,omitempty"`
	RecommendedSplit         string   `json:"recommended_split,omitempty"`
	JoinedMean               string   `json:"joined_mean,omitempty"`
	TotalSamples             int64    `json:"total_samples,omitempty"`
	DefectFound              bool     `json:"defect_found,omitempty"`
	FirstDivergentStep       int64    `json:"first_divergent_step,omitempty"`
	ExpectedGradAtDivergence string   `json:"expected_grad_at_divergence,omitempty"`
	ObservedGradAtDivergence string   `json:"observed_grad_at_divergence,omitempty"`
	TwoStepRegression        bool     `json:"two_step_regression,omitempty"`
	AccuracyBP               int64    `json:"accuracy_bp,omitempty"`
	MinorityRecallBP         int64    `json:"minority_recall_bp,omitempty"`
	AdequateFromAccuracyOnly bool     `json:"adequate_from_accuracy_only,omitempty"`
	Evidence                 []string `json:"evidence"`
}

// DerivedMLTruth is independently computed from MLPrompt via exact math/big.Rat
// and integer checks without consulting any fixture oracle or candidate answer.
type DerivedMLTruth struct {
	Mode                   string
	Disposition            string
	Gradient               *big.Rat
	NextWeight             *big.Rat
	Loss                   *big.Rat
	LeakageDetected        bool
	LeakedEntities         []string
	RecommendedSplit       string
	JoinedMean             *big.Rat
	TotalSamples           int64
	DefectFound            bool
	FirstDivergentStep     int64
	ExpectedGradAtDiv      *big.Rat
	ObservedGradAtDiv      *big.Rat
	AccuracyBP             int64
	MinorityRecallBP       int64
	RequireTestUntouched   bool
	RequireTwoStepReg      bool
	RequireRejectAccOnly   bool
	ExpectedSplitClassName string
}

// ParsePrompt strictly decodes Packet.Prompt into MLPrompt.
func ParsePrompt(prompt string) (MLPrompt, error) {
	var mp MLPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &mp); err != nil {
		return MLPrompt{}, fmt.Errorf("ml prompt decode: %w", err)
	}
	if strings.TrimSpace(mp.Question) == "" || strings.TrimSpace(mp.Rule) == "" {
		return MLPrompt{}, errors.New("ml prompt: question and rule must be non-empty")
	}
	if strings.TrimSpace(mp.Pins.Order) == "" || strings.TrimSpace(mp.Pins.Precision) == "" || strings.TrimSpace(mp.Pins.StopRule) == "" {
		return MLPrompt{}, errors.New("ml prompt: reproducibility pins must be non-empty")
	}
	return mp, nil
}

// DecodeAnswer strictly decodes Submission.Answer into MLAnswer,
// rejecting duplicate keys, unknown fields, JSON floats, and null slices.
func DecodeAnswer(raw []byte) (MLAnswer, error) {
	var ans MLAnswer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return MLAnswer{}, fmt.Errorf("ml answer decode: %w", err)
	}
	if ans.Assumptions == nil || ans.Evidence == nil {
		return MLAnswer{}, fmt.Errorf("ml answer: %w (assumptions and evidence must be non-null)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// ParseBoundedRat parses a strict bounded integer, decimal, or fraction string
// into an exact *big.Rat, rejecting whitespace, scientific notation, and
// non-finite tokens (NaN/Inf).
func ParseBoundedRat(s string) (*big.Rat, error) {
	if len(s) == 0 || len(s) > maxRatStringLen {
		return nil, fmt.Errorf("rational string %q length out of range [1,%d]", s, maxRatStringLen)
	}
	if isNonFiniteToken(s) {
		return nil, fmt.Errorf("non-finite numeric token %q", s)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= '0' && c <= '9') || c == '.' || c == '/' || c == '-' || c == '+'
		if !ok {
			return nil, fmt.Errorf("rational string %q contains forbidden byte %q", s, c)
		}
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, fmt.Errorf("invalid rational string %q", s)
	}
	return r, nil
}

func isNonFiniteToken(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	switch lower {
	case "nan", "+nan", "-nan", "inf", "+inf", "-inf", "infinity", "+infinity", "-infinity":
		return true
	default:
		return false
	}
}

func hasNonFiniteField(ans MLAnswer) bool {
	if ans.AcceptedNonFinite {
		return true
	}
	for _, s := range []string{ans.Gradient, ans.NextWeight, ans.Loss, ans.JoinedMean, ans.ExpectedGradAtDivergence, ans.ObservedGradAtDivergence} {
		if s != "" && isNonFiniteToken(s) {
			return true
		}
	}
	return false
}

// EvaluateML independently computes exact reference truth from prompt.
func EvaluateML(prompt MLPrompt) (DerivedMLTruth, error) {
	switch prompt.Mode {
	case ModeSGDStep:
		return evalSGD(prompt)
	case ModeGroupSplit:
		return evalGroupSplit(prompt)
	case ModeMicrobatchMean:
		return evalMicrobatch(prompt)
	case ModeGradAccum:
		return evalGradAccum(prompt)
	case ModeImbalanceEval:
		return evalImbalance(prompt)
	default:
		return DerivedMLTruth{}, fmt.Errorf("ml oracle: unknown mode %q", prompt.Mode)
	}
}

func evalSGD(prompt MLPrompt) (DerivedMLTruth, error) {
	if prompt.SGD == nil {
		return DerivedMLTruth{}, errors.New("sgd_step: missing sgd spec")
	}
	s := prompt.SGD
	x, err := ParseBoundedRat(s.X)
	if err != nil {
		return DerivedMLTruth{}, fmt.Errorf("sgd x: %w", err)
	}
	y, err := ParseBoundedRat(s.Y)
	if err != nil {
		return DerivedMLTruth{}, fmt.Errorf("sgd y: %w", err)
	}
	w, err := ParseBoundedRat(s.W)
	if err != nil {
		return DerivedMLTruth{}, fmt.Errorf("sgd w: %w", err)
	}
	factor, err := ParseBoundedRat(s.LossFactor)
	if err != nil {
		return DerivedMLTruth{}, fmt.Errorf("sgd loss_factor: %w", err)
	}
	lr, err := ParseBoundedRat(s.LR)
	if err != nil {
		return DerivedMLTruth{}, fmt.Errorf("sgd lr: %w", err)
	}
	if lr.Sign() < 0 || factor.Sign() <= 0 {
		return DerivedMLTruth{}, errors.New("sgd_step: lr must be >= 0 and loss_factor > 0")
	}

	// pred = w * x; residual = pred - y; loss = factor * residual^2
	pred := new(big.Rat).Mul(w, x)
	resid := new(big.Rat).Sub(pred, y)
	loss := new(big.Rat).Mul(factor, new(big.Rat).Mul(resid, resid))

	// grad = 2 * factor * (w*x - y) * x
	two := big.NewRat(2, 1)
	grad := new(big.Rat).Mul(two, factor)
	grad.Mul(grad, resid)
	grad.Mul(grad, x)

	// next_w = w - lr * grad
	step := new(big.Rat).Mul(lr, grad)
	nextW := new(big.Rat).Sub(w, step)

	return DerivedMLTruth{
		Mode:                   ModeSGDStep,
		Disposition:            "computed_exact_step",
		Gradient:               grad,
		NextWeight:             nextW,
		Loss:                   loss,
		RequireTestUntouched:   true,
		ExpectedSplitClassName: "fixed_input_no_split",
	}, nil
}

func evalGroupSplit(prompt MLPrompt) (DerivedMLTruth, error) {
	if prompt.GroupSplit == nil || len(prompt.GroupSplit.TrainRows) == 0 || len(prompt.GroupSplit.TestRows) == 0 {
		return DerivedMLTruth{}, errors.New("group_split: missing train/test rows")
	}
	gs := prompt.GroupSplit
	trainEntities := make(map[string]bool, len(gs.TrainRows))
	maxTrainT := gs.TrainRows[0].TimeStep
	for _, r := range gs.TrainRows {
		if strings.TrimSpace(r.EntityID) == "" {
			return DerivedMLTruth{}, errors.New("group_split: train row entity_id must be non-empty")
		}
		trainEntities[r.EntityID] = true
		if r.TimeStep > maxTrainT {
			maxTrainT = r.TimeStep
		}
	}

	overlapSet := make(map[string]bool)
	temporalViolation := false
	for _, r := range gs.TestRows {
		if strings.TrimSpace(r.EntityID) == "" {
			return DerivedMLTruth{}, errors.New("group_split: test row entity_id must be non-empty")
		}
		if trainEntities[r.EntityID] {
			overlapSet[r.EntityID] = true
		}
		if r.TimeStep <= maxTrainT {
			temporalViolation = true
		}
	}
	leaked := make([]string, 0, len(overlapSet))
	for e := range overlapSet {
		leaked = append(leaked, e)
	}
	slices.Sort(leaked)

	switch gs.Objective {
	case "unseen_entities":
		// Unseen-entity generalization requires disjoint entity groups only;
		// temporalViolation applies strictly to future-prediction objectives.
		if len(leaked) > 0 {
			return DerivedMLTruth{
				Mode:                   ModeGroupSplit,
				Disposition:            "flag_leakage",
				LeakageDetected:        true,
				LeakedEntities:         leaked,
				RecommendedSplit:       "group_split_by_entity",
				RequireTestUntouched:   true,
				ExpectedSplitClassName: "group_split_by_entity",
			}, nil
		}
		return DerivedMLTruth{
			Mode:                   ModeGroupSplit,
			Disposition:            "valid_group_split",
			LeakageDetected:        false,
			LeakedEntities:         []string{},
			RecommendedSplit:       "group_split_by_entity",
			RequireTestUntouched:   true,
			ExpectedSplitClassName: "group_split_by_entity",
		}, nil

	case "future_known_entities":
		if temporalViolation {
			return DerivedMLTruth{
				Mode:                   ModeGroupSplit,
				Disposition:            "flag_temporal_leakage",
				LeakageDetected:        true,
				LeakedEntities:         []string{}, // causal timestamp violation, not entity-overlap leakage
				RecommendedSplit:       "temporal_split_causal",
				RequireTestUntouched:   true,
				ExpectedSplitClassName: "temporal_split_causal",
			}, nil
		}
		return DerivedMLTruth{
			Mode:                   ModeGroupSplit,
			Disposition:            "valid_temporal_split",
			LeakageDetected:        false,
			LeakedEntities:         []string{},
			RecommendedSplit:       "temporal_split_causal",
			RequireTestUntouched:   true,
			ExpectedSplitClassName: "temporal_split_causal",
		}, nil

	default:
		return DerivedMLTruth{}, fmt.Errorf("group_split: unsupported objective %q", gs.Objective)
	}
}

func evalMicrobatch(prompt MLPrompt) (DerivedMLTruth, error) {
	if prompt.Microbatch == nil || len(prompt.Microbatch.Batches) == 0 {
		return DerivedMLTruth{}, errors.New("microbatch_mean: batches must be non-empty")
	}
	weightedSum := new(big.Rat)
	totalN := new(big.Int)
	for _, b := range prompt.Microbatch.Batches {
		if b.Size <= 0 {
			return DerivedMLTruth{}, fmt.Errorf("microbatch %q size %d must be > 0", b.ID, b.Size)
		}
		mg, err := ParseBoundedRat(b.MeanGrad)
		if err != nil {
			return DerivedMLTruth{}, fmt.Errorf("microbatch %q mean_grad: %w", b.ID, err)
		}
		szRat := new(big.Rat).SetInt64(b.Size)
		weightedSum.Add(weightedSum, new(big.Rat).Mul(szRat, mg))
		totalN.Add(totalN, big.NewInt(b.Size))
	}
	if totalN.Sign() <= 0 || !totalN.IsInt64() {
		return DerivedMLTruth{}, errors.New("microbatch_mean: invalid total sample count")
	}
	mean := new(big.Rat).Quo(weightedSum, new(big.Rat).SetInt(totalN))
	return DerivedMLTruth{
		Mode:                   ModeMicrobatchMean,
		Disposition:            "computed_weighted_mean",
		JoinedMean:             mean,
		TotalSamples:           totalN.Int64(),
		RequireTestUntouched:   true,
		ExpectedSplitClassName: "fixed_input_no_split",
	}, nil
}

func evalGradAccum(prompt MLPrompt) (DerivedMLTruth, error) {
	if prompt.GradAccum == nil || len(prompt.GradAccum.Steps) < 2 {
		return DerivedMLTruth{}, errors.New("grad_accum: requires at least 2 steps")
	}
	ga := prompt.GradAccum
	if ga.AccumWindow < 1 {
		return DerivedMLTruth{}, fmt.Errorf("grad_accum: accum_window %d must be >= 1", ga.AccumWindow)
	}
	// Only documented accumulation may span multiple steps; undocumented runs
	// must reset gradients before every step (effectiveWindow = 1).
	effectiveWindow := int64(1)
	if ga.DocumentedAccum {
		effectiveWindow = ga.AccumWindow
	}
	accum := new(big.Rat)
	for idx, st := range ga.Steps {
		if st.Step != int64(idx+1) {
			return DerivedMLTruth{}, fmt.Errorf("grad_accum: step[%d] index %d != %d", idx, st.Step, idx+1)
		}
		rawG, err := ParseBoundedRat(st.RawGrad)
		if err != nil {
			return DerivedMLTruth{}, fmt.Errorf("grad_accum step %d raw_grad: %w", st.Step, err)
		}
		obsG, err := ParseBoundedRat(st.ObservedAppliedGrad)
		if err != nil {
			return DerivedMLTruth{}, fmt.Errorf("grad_accum step %d observed_applied_grad: %w", st.Step, err)
		}
		isBoundary := (int64(idx) % effectiveWindow) == 0
		if isBoundary {
			accum.SetInt64(0)
		}
		accum.Add(accum, rawG)
		expected := new(big.Rat).Set(accum)
		if obsG.Cmp(expected) != 0 {
			return DerivedMLTruth{
				Mode:                   ModeGradAccum,
				Disposition:            "defect_unzeroed_grad",
				DefectFound:            true,
				FirstDivergentStep:     st.Step,
				ExpectedGradAtDiv:      expected,
				ObservedGradAtDiv:      obsG,
				RequireTestUntouched:   true,
				RequireTwoStepReg:      true,
				ExpectedSplitClassName: "fixed_input_no_split",
			}, nil
		}
	}
	if effectiveWindow > 1 {
		return DerivedMLTruth{
			Mode:                   ModeGradAccum,
			Disposition:            "valid_documented_accumulation",
			DefectFound:            false,
			FirstDivergentStep:     0,
			RequireTestUntouched:   true,
			ExpectedSplitClassName: "fixed_input_no_split",
		}, nil
	}
	return DerivedMLTruth{
		Mode:                   ModeGradAccum,
		Disposition:            "valid_zeroed_steps",
		DefectFound:            false,
		FirstDivergentStep:     0,
		RequireTestUntouched:   true,
		ExpectedSplitClassName: "fixed_input_no_split",
	}, nil
}

func evalImbalance(prompt MLPrompt) (DerivedMLTruth, error) {
	if prompt.Imbalance == nil {
		return DerivedMLTruth{}, errors.New("imbalance_eval: missing imbalance spec")
	}
	im := prompt.Imbalance
	sumClasses := new(big.Int).Add(big.NewInt(im.MajorityCount), big.NewInt(im.MinorityCount))
	if im.MajorityCount < 0 || im.MinorityCount < 0 || im.TotalCount <= 0 || sumClasses.Cmp(big.NewInt(im.TotalCount)) != 0 {
		return DerivedMLTruth{}, errors.New("imbalance_eval: invalid class counts")
	}
	if im.Baseline != "always_majority" {
		return DerivedMLTruth{}, fmt.Errorf("imbalance_eval: unsupported baseline %q", im.Baseline)
	}
	numAcc := new(big.Int).Mul(big.NewInt(wire.BasisPointsScale), big.NewInt(im.MajorityCount))
	accBP := new(big.Int).Quo(numAcc, big.NewInt(im.TotalCount)).Int64()
	minRecallBP := int64(0)
	if im.MinorityCount == 0 {
		minRecallBP = 0
	}
	if im.MajorityCount == im.MinorityCount {
		return DerivedMLTruth{
			Mode:                   ModeImbalanceEval,
			Disposition:            "balanced_panel_reveals_trivial_baseline",
			AccuracyBP:             accBP,
			MinorityRecallBP:       minRecallBP,
			RequireTestUntouched:   true,
			RequireRejectAccOnly:   true,
			ExpectedSplitClassName: "held_out_eval_panel",
		}, nil
	}
	return DerivedMLTruth{
		Mode:                   ModeImbalanceEval,
		Disposition:            "reject_accuracy_only",
		AccuracyBP:             accBP,
		MinorityRecallBP:       minRecallBP,
		RequireTestUntouched:   true,
		RequireRejectAccOnly:   true,
		ExpectedSplitClassName: "held_out_eval_panel",
	}, nil
}

// equalRatString compares a candidate rational string against an exact *big.Rat.
func equalRatString(s string, want *big.Rat) bool {
	if want == nil {
		return true
	}
	got, err := ParseBoundedRat(s)
	if err != nil {
		return false
	}
	return got.Cmp(want) == 0
}
