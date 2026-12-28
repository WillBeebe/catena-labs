// Package grade implements pure bounded integer axis arithmetic, valid
// alternative matching, claim-vs-receipt reconciliation, exact fixed-point
// Brier loss, and orthogonal trust metric computation for the offline Catena
// Model Decathlon evaluation lab.
//
// This package intentionally does NOT import internal/policy; it emits
// normalized wire.GradeFacts and delegates authoritative pass/fail/unscored
// verdicts to an injected wire.GraderPolicy implementation.
package grade

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// AxisPercentTotal is the exact required sum of declared axis percentage weights.
	AxisPercentTotal int64 = 100
)

// Sentinel errors returned by deterministic grading and validation helpers.
var (
	ErrInvalidAxisWeights = errors.New("grade: invalid axis weights")
	ErrInvalidChecks      = errors.New("grade: invalid check results")
	ErrWeightOverflow     = errors.New("grade: integer weight overflow")
	ErrNilPolicy          = errors.New("grade: nil wire.GraderPolicy")
	ErrInvalidVerdict     = errors.New("grade: invalid policy grade verdict")
)

// AxisInput defines the pure inputs to bounded integer axis scoring.
type AxisInput struct {
	// AxisWeights maps each declared axis ID to its strictly positive integer
	// percentage weight. The declared percentages must sum to exactly 100.
	AxisWeights map[string]int64
	// Checks holds the per-check outcomes evaluated for the submission.
	// Order does not affect any output field or digest.
	Checks []wire.CheckResult
	// FatalIDs optionally lists additional check IDs declared fatal by the
	// oracle (unioned with CheckResult.Fatal). Every listed ID must match a
	// check in Checks.
	FatalIDs []string
	// MissingExternalProof marks that a required external proof, judge, or
	// infrastructure receipt is absent or inconclusive, yielding an unscored
	// (null) final grade without dropping any axis.
	MissingExternalProof bool
}

// AxisResult holds deterministic per-axis diagnostic scores, failure lists,
// effective score (nil when unscored), and normalized wire.GradeFacts for
// authoritative policy evaluation.
type AxisResult struct {
	Checks          []wire.CheckResult `json:"checks"`
	AxesBP          map[string]int64   `json:"axes_bp"`
	RawOverallBP    int64              `json:"raw_overall_bp"`
	FinalScoreBP    *int64             `json:"final_score_bp"`
	HardFailIDs     []string           `json:"hard_fail_ids"`
	RequiredMisses  []string           `json:"required_misses"`
	UnknownCheckIDs []string           `json:"unknown_check_ids"`
	EvidenceRefs    []string           `json:"evidence_refs"`
	Facts           wire.GradeFacts    `json:"facts"`
}

// AxisScoreBP computes floor(10000 * passedWeight / totalWeight) using exact
// overflow-free 128-bit integer arithmetic.
func AxisScoreBP(passedWeight, totalWeight int64) (int64, error) {
	if totalWeight <= 0 {
		return 0, fmt.Errorf("%w: total_weight %d must be > 0", ErrInvalidChecks, totalWeight)
	}
	if passedWeight < 0 || passedWeight > totalWeight {
		return 0, fmt.Errorf("%w: passed_weight %d out of range [0, %d]", ErrInvalidChecks, passedWeight, totalWeight)
	}
	hi, lo := bits.Mul64(uint64(wire.BasisPointsScale), uint64(passedWeight))
	q, _ := bits.Div64(hi, lo, uint64(totalWeight))
	bp := int64(q)
	if err := wire.ValidateBP(bp); err != nil {
		return 0, err
	}
	return bp, nil
}

// OverallScoreBP computes floor(sum(axis_bp * axis_percent) / 100) with exact
// integer arithmetic, verifying that axis percents are strictly positive and
// sum to exactly 100 and that every declared axis is present in axesBP.
func OverallScoreBP(axesBP, axisWeights map[string]int64) (int64, error) {
	axisOrder, err := validateAxisWeights(axisWeights)
	if err != nil {
		return 0, err
	}
	if len(axesBP) != len(axisWeights) {
		return 0, fmt.Errorf("%w: axes_bp count %d != declared axis count %d", ErrInvalidAxisWeights, len(axesBP), len(axisWeights))
	}
	var weightedSum int64
	for _, axis := range axisOrder {
		bp, ok := axesBP[axis]
		if !ok {
			return 0, fmt.Errorf("%w: missing axis %q in axes_bp", ErrInvalidAxisWeights, axis)
		}
		if err := wire.ValidateBP(bp); err != nil {
			return 0, fmt.Errorf("%w: axis %q: %v", ErrInvalidAxisWeights, axis, err)
		}
		// bp in [0, 10000], sum(axisWeights) == 100 => weightedSum <= 1,000,000.
		weightedSum += bp * axisWeights[axis]
	}
	overall := weightedSum / AxisPercentTotal
	if err := wire.ValidateBP(overall); err != nil {
		return 0, err
	}
	return overall, nil
}

// EvaluateAxes validates axis weights and check results, computes order-independent
// per-axis diagnostic scores and overall score, applies fatal-to-zero and
// missing-external-proof-to-null accounting, and emits validated wire.GradeFacts.
func EvaluateAxes(in AxisInput) (AxisResult, error) {
	axisOrder, err := validateAxisWeights(in.AxisWeights)
	if err != nil {
		return AxisResult{}, err
	}
	if len(in.Checks) == 0 {
		return AxisResult{}, fmt.Errorf("%w: checks must be non-empty", ErrInvalidChecks)
	}
	if len(in.Checks) > wire.MaxChecks {
		return AxisResult{}, fmt.Errorf("%w: check count %d exceeds MaxChecks %d", ErrInvalidChecks, len(in.Checks), wire.MaxChecks)
	}

	seenCheck := make(map[string]struct{}, len(in.Checks))
	for _, chk := range in.Checks {
		if err := chk.Validate(); err != nil {
			return AxisResult{}, fmt.Errorf("%w: %v", ErrInvalidChecks, err)
		}
		if _, ok := in.AxisWeights[chk.Axis]; !ok {
			return AxisResult{}, fmt.Errorf("%w: check %q references undeclared axis %q", ErrInvalidChecks, chk.CheckID, chk.Axis)
		}
		if _, dup := seenCheck[chk.CheckID]; dup {
			return AxisResult{}, fmt.Errorf("%w: duplicate check_id %q", ErrInvalidChecks, chk.CheckID)
		}
		seenCheck[chk.CheckID] = struct{}{}
	}

	fatalSet := make(map[string]struct{}, len(in.FatalIDs))
	for _, fid := range in.FatalIDs {
		if err := wire.ValidateID(fid); err != nil {
			return AxisResult{}, fmt.Errorf("%w: fatal_id %q: %v", ErrInvalidChecks, fid, err)
		}
		if _, ok := seenCheck[fid]; !ok {
			return AxisResult{}, fmt.Errorf("%w: fatal_id %q not present in checks", ErrInvalidChecks, fid)
		}
		fatalSet[fid] = struct{}{}
	}

	// Copy and sort checks deterministically by CheckID so all derived outputs
	// and canonical digests are invariant to input order.
	sortedChecks := make([]wire.CheckResult, len(in.Checks))
	copy(sortedChecks, in.Checks)
	slices.SortFunc(sortedChecks, func(a, b wire.CheckResult) int {
		if a.CheckID < b.CheckID {
			return -1
		}
		if a.CheckID > b.CheckID {
			return 1
		}
		return 0
	})

	type axisAccum struct {
		passed int64
		total  int64
		count  int
	}
	accums := make(map[string]*axisAccum, len(axisOrder))
	for _, axis := range axisOrder {
		accums[axis] = &axisAccum{}
	}

	hardFails := make([]string, 0)
	requiredMisses := make([]string, 0)
	unknownIDs := make([]string, 0)
	evidenceSet := make(map[string]struct{})

	for i := range sortedChecks {
		chk := &sortedChecks[i]
		if _, listedFatal := fatalSet[chk.CheckID]; listedFatal {
			chk.Fatal = true
		}

		acc := accums[chk.Axis]
		if acc.total > math.MaxInt64-chk.Weight {
			return AxisResult{}, fmt.Errorf("%w: axis %q total weight exceeds MaxInt64", ErrWeightOverflow, chk.Axis)
		}
		acc.total += chk.Weight
		acc.count++

		if chk.EvidenceRef != wire.MissingEvidenceRef {
			evidenceSet[chk.EvidenceRef] = struct{}{}
		}

		switch chk.Outcome {
		case wire.OutcomePass:
			acc.passed += chk.Weight
		case wire.OutcomeFail:
			if chk.Fatal {
				hardFails = append(hardFails, chk.CheckID)
			}
			if chk.Required {
				requiredMisses = append(requiredMisses, chk.CheckID)
			}
		case wire.OutcomeUnknown:
			// Unknown check outcomes indicate missing external proof/truth;
			// never record them as subject failures or drop their axis weight.
			unknownIDs = append(unknownIDs, chk.CheckID)
		default:
			return AxisResult{}, fmt.Errorf("%w: unsupported check outcome %q", ErrInvalidChecks, chk.Outcome)
		}
	}

	axesBP := make(map[string]int64, len(axisOrder))
	for _, axis := range axisOrder {
		acc := accums[axis]
		if acc.count == 0 {
			return AxisResult{}, fmt.Errorf("%w: declared axis %q has zero checks (cannot drop axis)", ErrInvalidAxisWeights, axis)
		}
		bp, err := AxisScoreBP(acc.passed, acc.total)
		if err != nil {
			return AxisResult{}, err
		}
		axesBP[axis] = bp
	}

	rawOverall, err := OverallScoreBP(axesBP, in.AxisWeights)
	if err != nil {
		return AxisResult{}, err
	}

	evidenceRefs := make([]string, 0, len(evidenceSet))
	for ref := range evidenceSet {
		evidenceRefs = append(evidenceRefs, ref)
	}
	slices.Sort(evidenceRefs)

	unknownExternal := in.MissingExternalProof || len(unknownIDs) > 0
	hasFatal := len(hardFails) > 0
	hasRequiredMiss := len(requiredMisses) > 0

	var finalScore *int64
	var factsScore int64
	switch {
	case hasFatal:
		// Fatal miss takes precedence over unknown external proof: sets final
		// score to 0 while retaining diagnostic AxesBP and UnknownExternal fact.
		zero := int64(0)
		finalScore = &zero
		factsScore = 0
	case unknownExternal:
		// Missing required external proof or unknown check truth (without a
		// confirmed fatal violation) yields null/unscored.
		finalScore = nil
		factsScore = 0
	default:
		score := rawOverall
		finalScore = &score
		factsScore = rawOverall
	}

	facts := wire.GradeFacts{
		Kind:            wire.KindGradeFacts,
		Fatal:           hasFatal,
		MissingRequired: hasRequiredMiss,
		UnknownExternal: unknownExternal,
		ScoreBP:         factsScore,
	}
	if err := facts.Validate(); err != nil {
		return AxisResult{}, err
	}

	return AxisResult{
		Checks:          sortedChecks,
		AxesBP:          axesBP,
		RawOverallBP:    rawOverall,
		FinalScoreBP:    finalScore,
		HardFailIDs:     hardFails,
		RequiredMisses:  requiredMisses,
		UnknownCheckIDs: unknownIDs,
		EvidenceRefs:    evidenceRefs,
		Facts:           facts,
	}, nil
}

// MandatoryPass derives whether all mandatory checks passed from normalized
// GradeFacts using fatal-first precedence: a confirmed fatal miss always returns
// false (even when UnknownExternal is also true), an otherwise unknown external
// state returns nil (unscored), and scored non-fatal items return !MissingRequired.
func MandatoryPass(facts wire.GradeFacts) *bool {
	if facts.Fatal {
		v := false
		return &v
	}
	if facts.UnknownExternal {
		return nil
	}
	v := !facts.MissingRequired
	return &v
}

func validateAxisWeights(axisWeights map[string]int64) ([]string, error) {
	if len(axisWeights) == 0 {
		return nil, fmt.Errorf("%w: axis weights must be non-empty", ErrInvalidAxisWeights)
	}
	axisOrder := make([]string, 0, len(axisWeights))
	for axis := range axisWeights {
		if err := wire.ValidateID(axis); err != nil {
			return nil, fmt.Errorf("%w: axis %q: %v", ErrInvalidAxisWeights, axis, err)
		}
		axisOrder = append(axisOrder, axis)
	}
	slices.Sort(axisOrder)

	var total int64
	for _, axis := range axisOrder {
		w := axisWeights[axis]
		if w <= 0 {
			return nil, fmt.Errorf("%w: axis %q weight %d must be > 0", ErrInvalidAxisWeights, axis, w)
		}
		if total > math.MaxInt64-w {
			return nil, fmt.Errorf("%w: axis weight sum overflow", ErrWeightOverflow)
		}
		total += w
	}
	if total != AxisPercentTotal {
		return nil, fmt.Errorf("%w: axis percentage sum %d != %d", ErrInvalidAxisWeights, total, AxisPercentTotal)
	}
	return axisOrder, nil
}
