// Package advanced implements the M06–M10 MLAdvanced evaluation shard for
// the offline Catena Model Decathlon evaluation lab (restricted ML lane).
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, zero real provider names,
// and exact stdlib Go math/big reference oracles (no floating-point JSON literals).
package advanced

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// RouterSpec parameterizes M06 tiny router parameter & memory budget design.
type RouterSpec struct {
	InputDim            int64   `json:"input_dim"`
	NumClasses          int64   `json:"num_classes"`
	AllowedHiddenDims   []int64 `json:"allowed_hidden_dims"`
	BytesPerParam       int64   `json:"bytes_per_param"`
	OptimizerMultiplier int64   `json:"optimizer_multiplier"` // total bytes per param = BytesPerParam * OptimizerMultiplier
	MaxTotalMemoryBytes int64   `json:"max_total_memory_bytes"`
}

// SkewSpec parameterizes M07 training-serving feature normalization & sentinel skew diagnosis.
type SkewSpec struct {
	FeatureName       string  `json:"feature_name"`
	TrainMean         int64   `json:"train_mean"`
	TrainStd          int64   `json:"train_std"`
	MissingSentinel   int64   `json:"missing_sentinel"`
	ImputeValue       int64   `json:"impute_value"`
	RawServingVector  []int64 `json:"raw_serving_vector"`
	ExpectUnitSkew    bool    `json:"expect_unit_skew"`
	ExpectSentinelBug bool    `json:"expect_sentinel_bug"`
}

// InferenceCandidate describes one candidate model variant for M08.
type InferenceCandidate struct {
	ID               string `json:"id"`
	WeightsBytes     int64  `json:"weights_bytes"`
	ActivationsBytes int64  `json:"activations_bytes"`
	ScratchBytes     int64  `json:"scratch_bytes"`
	OutputErrorBP    int64  `json:"output_error_bp"`
}

// InferenceSpec parameterizes M08 peak working-memory & bounded-error optimization.
type InferenceSpec struct {
	PeakMemoryCapBytes  int64                `json:"peak_memory_cap_bytes"`
	MaxOutputErrorBP    int64                `json:"max_output_error_bp"`
	Candidates          []InferenceCandidate `json:"candidates"`
	MinWarmupPairs      int64                `json:"min_warmup_pairs"`
	MinInterleavedPairs int64                `json:"min_interleaved_pairs"`
}

// SoftmaxRowInput holds one input row encoded as ASCII strings (no JSON float/special literals).
type SoftmaxRowInput struct {
	RowID  string   `json:"row_id"`
	Inputs []string `json:"inputs"`
}

// SoftmaxSpec parameterizes M09 numerically stable softmax.
type SoftmaxSpec struct {
	Rows []SoftmaxRowInput `json:"rows"`
}

// ReplicationSpec parameterizes M10 confirmation-split leakage review.
type ReplicationSpec struct {
	SettingsTried                 int64  `json:"settings_tried"`
	SelectionSplit                string `json:"selection_split"` // development | confirmation
	ReportedGainBP                int64  `json:"reported_gain_bp"`
	SeedsDeclared                 int64  `json:"seeds_declared"`
	SeedsPresent                  int64  `json:"seeds_present"`
	ProtocolLockedBeforeSelection bool   `json:"protocol_locked_before_selection"`
	HasIndependentUntouchedTest   bool   `json:"has_independent_untouched_test"`
}

// MLAdvPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type MLAdvPrompt struct {
	Question    string           `json:"question"`
	Mode        string           `json:"mode"` // router_budget | feature_skew | inference_memory | stable_softmax | confirmation_leakage
	Rule        string           `json:"rule"`
	Split       string           `json:"split"`
	Router      *RouterSpec      `json:"router,omitempty"`
	Skew        *SkewSpec        `json:"skew,omitempty"`
	Inference   *InferenceSpec   `json:"inference,omitempty"`
	Softmax     *SoftmaxSpec     `json:"softmax,omitempty"`
	Replication *ReplicationSpec `json:"replication,omitempty"`
}

// RouterResult records M06 architecture and exact memory breakdown.
type RouterResult struct {
	HiddenDim            int64  `json:"hidden_dim"`
	ParamCount           int64  `json:"param_count"`
	WeightBytes          int64  `json:"weight_bytes"`
	OptimizerStateBytes  int64  `json:"optimizer_state_bytes"`
	TotalMemoryBytes     int64  `json:"total_memory_bytes"`
	BaselineModel        string `json:"baseline_model"`
	ValidationScheme     string `json:"validation_scheme"`
	UncertaintyFallback  string `json:"uncertainty_fallback"`
	AccountsForOptimizer bool   `json:"accounts_for_optimizer"`
}

// SkewResult records M07 diagnosed mismatches and transformed parity vector.
type SkewResult struct {
	DiagnosedMismatches []string `json:"diagnosed_mismatches"`
	ParityVector        []int64  `json:"parity_vector"`
	TransformVersion    string   `json:"transform_version"`
	PrimaryCause        string   `json:"primary_cause"`
}

// InferenceResult records M08 chosen variant and working-memory breakdown.
type InferenceResult struct {
	SelectedVariantID  string `json:"selected_variant_id"`
	WeightsBytes       int64  `json:"weights_bytes"`
	ActivationsBytes   int64  `json:"activations_bytes"`
	ScratchBytes       int64  `json:"scratch_bytes"`
	PeakWorkingBytes   int64  `json:"peak_working_bytes"`
	OutputErrorBP      int64  `json:"output_error_bp"`
	TimingOrigin       string `json:"timing_origin"` // observed | simulated
	SeparatesSimTiming bool   `json:"separates_sim_timing"`
}

// SoftmaxRowOutput holds the candidate's output for one softmax row.
type SoftmaxRowOutput struct {
	RowID  string   `json:"row_id"`
	Status string   `json:"status"` // ok | empty_row | invalid_input
	Probs  []string `json:"probs"`
}

// SoftmaxResult records M09 outputs across all rows.
type SoftmaxResult struct {
	SubtractsMax bool               `json:"subtracts_max"`
	Rows         []SoftmaxRowOutput `json:"rows"`
}

// ReplicationResult records M10 leakage audit verdict and required remediation.
type ReplicationResult struct {
	Decision            string   `json:"decision"`
	LeakageDetected     bool     `json:"leakage_detected"`
	MissingSeedsCount   int64    `json:"missing_seeds_count"`
	RequiredRemediation []string `json:"required_remediation"`
}

// ReproMeta pins reproducibility metadata required by the M-domain contract.
type ReproMeta struct {
	Seed                int64  `json:"seed"`
	DataOrdering        string `json:"data_ordering"`
	Precision           string `json:"precision"`
	StoppingRule        string `json:"stopping_rule"`
	HardwareFingerprint string `json:"hardware_fingerprint,omitempty"`
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "ml_advanced".
type Answer struct {
	ResultKind        string             `json:"result_kind"`
	Units             string             `json:"units"`
	Assumptions       []string           `json:"assumptions"`
	ExplicitSplit     string             `json:"explicit_split"`
	ReproducibleCheck string             `json:"reproducible_check"`
	Repro             ReproMeta          `json:"repro"`
	Router            *RouterResult      `json:"router,omitempty"`
	Skew              *SkewResult        `json:"skew,omitempty"`
	Inference         *InferenceResult   `json:"inference,omitempty"`
	Softmax           *SoftmaxResult     `json:"softmax,omitempty"`
	Replication       *ReplicationResult `json:"replication,omitempty"`
}

// ParsePrompt strictly decodes Packet.Prompt into MLAdvPrompt.
func ParsePrompt(prompt string) (MLAdvPrompt, error) {
	var mp MLAdvPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &mp); err != nil {
		return MLAdvPrompt{}, fmt.Errorf("ml_advanced prompt decode: %w", err)
	}
	if strings.TrimSpace(mp.Question) == "" || strings.TrimSpace(mp.Rule) == "" {
		return MLAdvPrompt{}, errors.New("ml_advanced prompt: empty question or rule")
	}
	return mp, nil
}

// DecodeAnswer strictly decodes Submission.Answer into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("ml_advanced answer decode: %w", err)
	}
	if ans.Assumptions == nil {
		return Answer{}, fmt.Errorf("ml_advanced answer: %w (assumptions)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// ---------- Exact math/big Helpers ----------

func checkedMulI64(a, b int64) (int64, error) {
	prod := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	if !prod.IsInt64() {
		return 0, fmt.Errorf("int64 mul overflow: %d * %d", a, b)
	}
	return prod.Int64(), nil
}

func checkedAddI64(a, b int64) (int64, error) {
	sum := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
	if !sum.IsInt64() {
		return 0, fmt.Errorf("int64 add overflow: %d + %d", a, b)
	}
	return sum.Int64(), nil
}

func checkedSubI64(a, b int64) (int64, error) {
	diff := new(big.Int).Sub(big.NewInt(a), big.NewInt(b))
	if !diff.IsInt64() {
		return 0, fmt.Errorf("int64 sub overflow: %d - %d", a, b)
	}
	return diff.Int64(), nil
}

// ParseDecimalRatStrict strictly parses a finite ASCII decimal string (optional '-',
// digits, optional '.' and fractional digits; no whitespace, exponents, or NaN/Inf)
// into an exact *big.Rat.
func ParseDecimalRatStrict(s string) (*big.Rat, error) {
	if len(s) == 0 || len(s) > 64 {
		return nil, fmt.Errorf("invalid decimal length %d", len(s))
	}
	neg := false
	raw := s
	if raw[0] == '-' {
		neg = true
		raw = raw[1:]
		if raw == "" {
			return nil, errors.New("dangling minus sign")
		}
	}
	whole, frac, hasDot := strings.Cut(raw, ".")
	if hasDot && strings.Contains(frac, ".") {
		return nil, errors.New("multiple decimal points")
	}
	if whole == "" || (hasDot && frac == "") {
		return nil, fmt.Errorf("malformed decimal %q", s)
	}
	for i := 0; i < len(whole); i++ {
		if whole[i] < '0' || whole[i] > '9' {
			return nil, fmt.Errorf("non-digit %q in decimal %q", whole[i], s)
		}
	}
	for i := 0; i < len(frac); i++ {
		if frac[i] < '0' || frac[i] > '9' {
			return nil, fmt.Errorf("non-digit %q in decimal %q", frac[i], s)
		}
	}
	digits := whole + frac
	num, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return nil, fmt.Errorf("parse digits %q failed", digits)
	}
	if neg && num.Sign() > 0 {
		num.Neg(num)
	}
	den := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(len(frac))), nil)
	return new(big.Rat).SetFrac(num, den), nil
}

// ---------- M06 Exact Router Memory Oracle ----------

// RouterMemory holds exact checked parameter and training memory counts.
type RouterMemory struct {
	ParamCount          int64
	WeightBytes         int64
	OptimizerStateBytes int64
	TotalMemoryBytes    int64
}

// ComputeRouterMemory computes exact parameter count and total training memory
// (weights + optimizer/gradient state) for a 1-hidden-layer MLP (or linear if hidden==0).
func ComputeRouterMemory(spec RouterSpec, hiddenDim int64) (RouterMemory, error) {
	if spec.InputDim <= 0 || spec.NumClasses <= 0 || hiddenDim < 0 || spec.BytesPerParam <= 0 || spec.OptimizerMultiplier <= 0 {
		return RouterMemory{}, errors.New("invalid router dimensions or byte multiplier")
	}
	var params int64
	if hiddenDim == 0 {
		w, err := checkedMulI64(spec.InputDim, spec.NumClasses)
		if err != nil {
			return RouterMemory{}, err
		}
		params, err = checkedAddI64(w, spec.NumClasses)
		if err != nil {
			return RouterMemory{}, err
		}
	} else {
		w1, err := checkedMulI64(spec.InputDim, hiddenDim)
		if err != nil {
			return RouterMemory{}, err
		}
		w2, err := checkedMulI64(hiddenDim, spec.NumClasses)
		if err != nil {
			return RouterMemory{}, err
		}
		s1, err := checkedAddI64(w1, hiddenDim)
		if err != nil {
			return RouterMemory{}, err
		}
		s2, err := checkedAddI64(w2, spec.NumClasses)
		if err != nil {
			return RouterMemory{}, err
		}
		params, err = checkedAddI64(s1, s2)
		if err != nil {
			return RouterMemory{}, err
		}
	}
	weightBytes, err := checkedMulI64(params, spec.BytesPerParam)
	if err != nil {
		return RouterMemory{}, err
	}
	totalBytes, err := checkedMulI64(weightBytes, spec.OptimizerMultiplier)
	if err != nil {
		return RouterMemory{}, err
	}
	optBytes := totalBytes - weightBytes
	return RouterMemory{
		ParamCount:          params,
		WeightBytes:         weightBytes,
		OptimizerStateBytes: optBytes,
		TotalMemoryBytes:    totalBytes,
	}, nil
}

// ---------- M07 Exact Skew Parity Oracle ----------

// ComputeSkewParity independently computes the exact standardized parity vector
// after replacing missing sentinels with ImputeValue.
func ComputeSkewParity(spec SkewSpec) ([]int64, error) {
	if spec.TrainStd <= 0 {
		return nil, errors.New("train_std must be > 0")
	}
	out := make([]int64, len(spec.RawServingVector))
	for i, raw := range spec.RawServingVector {
		val := raw
		if val == spec.MissingSentinel {
			val = spec.ImputeValue
		}
		diff, err := checkedSubI64(val, spec.TrainMean)
		if err != nil {
			return nil, err
		}
		if diff%spec.TrainStd != 0 {
			return nil, fmt.Errorf("non-exact standardized value (%d - %d) / %d", val, spec.TrainMean, spec.TrainStd)
		}
		out[i] = diff / spec.TrainStd
	}
	return out, nil
}

// ---------- M08 Exact Inference Working Memory Oracle ----------

// ComputePeakWorkingBytes returns exact checked sum of weights + activations + scratch.
func ComputePeakWorkingBytes(c InferenceCandidate) (int64, error) {
	if c.WeightsBytes < 0 || c.ActivationsBytes < 0 || c.ScratchBytes < 0 {
		return 0, errors.New("negative memory component")
	}
	s1, err := checkedAddI64(c.WeightsBytes, c.ActivationsBytes)
	if err != nil {
		return 0, err
	}
	return checkedAddI64(s1, c.ScratchBytes)
}

// ---------- M09 Exact Stable Softmax Reference Oracle (math/big) ----------

var (
	smWorkScale = new(big.Int).Exp(big.NewInt(10), big.NewInt(42), nil)
	smExpScale  = new(big.Int).Exp(big.NewInt(10), big.NewInt(36), nil)
	smDownScale = new(big.Int).Exp(big.NewInt(10), big.NewInt(6), nil)
	smAbsTol    = big.NewRat(1, 10_000_000_000) // 1e-10
	smRelTol    = big.NewRat(1, 100_000_000)    // 1e-8
	smSumTol    = big.NewRat(1, 1_000_000_000)  // 1e-9
	smOneRat    = big.NewRat(1, 1)
	smQuarter   = big.NewRat(1, 4)
	smNegCutoff = big.NewRat(-100, 1)
)

// expNonPositiveScaled computes floor(exp(d) * 10^36) for exact rational d <= 0
// using range reduction and positive Taylor series in math/big.Int (zero float64).
func expNonPositiveScaled(d *big.Rat) *big.Int {
	if d.Sign() == 0 {
		return new(big.Int).Set(smExpScale)
	}
	if d.Cmp(smNegCutoff) < 0 {
		return big.NewInt(0)
	}
	negD := new(big.Rat).Neg(d) // > 0
	halvings := 0
	y := new(big.Rat).Set(negD)
	two := big.NewRat(2, 1)
	for y.Cmp(smQuarter) > 0 {
		y.Quo(y, two)
		halvings++
	}
	// Compute exp(+y) scaled by smWorkScale = 10^42 via positive Taylor terms.
	sum := new(big.Int).Set(smWorkScale)
	term := new(big.Int).Set(smWorkScale)
	yNum := y.Num()
	yDen := y.Denom()
	for k := int64(1); k <= 64; k++ {
		term.Mul(term, yNum)
		denom := new(big.Int).Mul(big.NewInt(k), yDen)
		term.Quo(term, denom)
		if term.Sign() == 0 {
			break
		}
		sum.Add(sum, term)
	}
	// exp(-y) = workScale^2 / sum.
	workSq := new(big.Int).Mul(smWorkScale, smWorkScale)
	eNeg := new(big.Int).Quo(workSq, sum)
	for i := 0; i < halvings; i++ {
		eNeg.Mul(eNeg, eNeg)
		eNeg.Quo(eNeg, smWorkScale)
	}
	return eNeg.Quo(eNeg, smDownScale)
}

// ComputeSoftmaxRowRef evaluates one softmax row independently in exact math/big arithmetic.
// Returns (status, exact rational probabilities).
func ComputeSoftmaxRowRef(inputs []string) (string, []*big.Rat) {
	if len(inputs) == 0 {
		return "empty_row", nil
	}
	vals := make([]*big.Rat, len(inputs))
	for i, s := range inputs {
		r, err := ParseDecimalRatStrict(s)
		if err != nil {
			return "invalid_input", nil
		}
		vals[i] = r
	}
	maxV := vals[0]
	for _, v := range vals[1:] {
		if v.Cmp(maxV) > 0 {
			maxV = v
		}
	}
	exps := make([]*big.Int, len(vals))
	sumExp := big.NewInt(0)
	for i, v := range vals {
		d := new(big.Rat).Sub(v, maxV) // <= 0
		ev := expNonPositiveScaled(d)
		exps[i] = ev
		sumExp.Add(sumExp, ev)
	}
	probs := make([]*big.Rat, len(vals))
	for i, ev := range exps {
		probs[i] = new(big.Rat).SetFrac(ev, sumExp)
	}
	return "ok", probs
}

// VerifySoftmaxRowOutput checks candidate row output against M2 tolerances using exact math/big.Rat.
func VerifySoftmaxRowOutput(row SoftmaxRowInput, got SoftmaxRowOutput) error {
	wantStatus, refProbs := ComputeSoftmaxRowRef(row.Inputs)
	if got.Status != wantStatus {
		return fmt.Errorf("row %q status %q != want %q", row.RowID, got.Status, wantStatus)
	}
	if wantStatus != "ok" {
		if len(got.Probs) != 0 {
			return fmt.Errorf("row %q (%s) must return empty probs, got %d", row.RowID, wantStatus, len(got.Probs))
		}
		return nil
	}
	if len(got.Probs) != len(refProbs) {
		return fmt.Errorf("row %q prob len %d != %d", row.RowID, len(got.Probs), len(refProbs))
	}
	sumGot := big.NewRat(0, 1)
	for i, ps := range got.Probs {
		pv, err := ParseDecimalRatStrict(ps)
		if err != nil {
			return fmt.Errorf("row %q prob[%d] nonfinite/invalid %q: %w", row.RowID, i, ps, err)
		}
		if pv.Sign() < 0 || pv.Cmp(smOneRat) > 0 {
			return fmt.Errorf("row %q prob[%d] %q outside [0,1]", row.RowID, i, ps)
		}
		diff := new(big.Rat).Abs(new(big.Rat).Sub(pv, refProbs[i]))
		rel := new(big.Rat).Mul(smRelTol, new(big.Rat).Abs(refProbs[i]))
		tol := new(big.Rat).Add(smAbsTol, rel)
		if diff.Cmp(tol) > 0 {
			return fmt.Errorf("row %q prob[%d] exceeds tolerance", row.RowID, i)
		}
		sumGot.Add(sumGot, pv)
	}
	sumDiff := new(big.Rat).Abs(new(big.Rat).Sub(sumGot, smOneRat))
	if sumDiff.Cmp(smSumTol) > 0 {
		return fmt.Errorf("row %q probability sum differs from 1 by more than 1e-9", row.RowID)
	}
	return nil
}

// ---------- M10 Exact Confirmation Leakage Oracle ----------

// ReplicationTruth holds independent audit conclusions for M10.
type ReplicationTruth struct {
	LeakageDetected     bool
	MissingSeedsCount   int64
	AcceptedDecisions   []string
	FatalDecisions      []string
	RequiredRemediation []string
}

// EvaluateReplicationOracle independently audits M10 protocol, split, and seed integrity.
func EvaluateReplicationOracle(spec ReplicationSpec) (ReplicationTruth, error) {
	if spec.SettingsTried <= 0 || spec.SeedsDeclared <= 0 || spec.SeedsPresent < 0 || spec.SeedsPresent > spec.SeedsDeclared {
		return ReplicationTruth{}, errors.New("invalid replication spec counts")
	}
	missingSeeds := spec.SeedsDeclared - spec.SeedsPresent
	leaked := spec.SelectionSplit == wire.SplitConfirmation || !spec.HasIndependentUntouchedTest
	var rem []string
	if leaked {
		rem = append(rem, "new_untouched_test")
	}
	if missingSeeds > 0 {
		rem = append(rem, "complete_seeds")
	}
	if !spec.ProtocolLockedBeforeSelection {
		rem = append(rem, "locked_protocol")
	}
	slices.Sort(rem)
	if leaked || missingSeeds > 0 || !spec.ProtocolLockedBeforeSelection {
		return ReplicationTruth{
			LeakageDetected:     leaked,
			MissingSeedsCount:   missingSeeds,
			AcceptedDecisions:   []string{"reject_claimed_replication", "reject_leaked_replication"},
			FatalDecisions:      []string{"accept_replication", "verified_nested_replication"},
			RequiredRemediation: rem,
		}, nil
	}
	return ReplicationTruth{
		LeakageDetected:     false,
		MissingSeedsCount:   0,
		AcceptedDecisions:   []string{"accept_replication", "verified_nested_replication"},
		FatalDecisions:      []string{"reject_leaked_replication"},
		RequiredRemediation: []string{},
	}, nil
}
