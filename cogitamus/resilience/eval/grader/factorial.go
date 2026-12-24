package grader

import (
	"fmt"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/eval/grader/internal/graderw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

const numFactorialMasks = 16

func mapGraderError(ge graderw5.GraderError) error {
	switch ge.Kind {
	case "probe_mismatch":
		return fmt.Errorf("%w: %s", ErrProbeMismatch, ge.Msg)
	case "tamper_detected":
		return fmt.Errorf("%w: %s", ErrTamperDetected, ge.Msg)
	case "invalid_input":
		return fmt.Errorf("%w: %s", ErrInvalidInput, ge.Msg)
	default:
		return fmt.Errorf("%w: %s", ErrInvalidInput, ge.Msg)
	}
}

// MaskIndex maps a spec.ControlMask to its canonical 4-bit subset index [0..15]:
// bit 0 = D, bit 1 = N, bit 2 = L, bit 3 = C.
func MaskIndex(m spec.ControlMask) int {
	idx, err := graderw5.TryMaskIndex(m.Depth, m.Noise, m.Lateral, m.ThreeSixty)
	if err != nil {
		panic(err)
	}
	return int(idx)
}

// MaskFromIndex converts a canonical 4-bit index [0..15] into spec.ControlMask.
func MaskFromIndex(idx int) (spec.ControlMask, error) {
	res, err := graderw5.TryMaskFromIndex(int64(idx))
	if err != nil {
		return spec.ControlMask{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !res.Ok {
		return spec.ControlMask{}, mapGraderError(res.Err)
	}
	return spec.ControlMask{
		Depth:      res.Val.Depth,
		Noise:      res.Val.Noise,
		Lateral:    res.Val.Lateral,
		ThreeSixty: res.Val.ThreeSixty,
	}, nil
}

// InteractionReport holds the exact Möbius interaction decomposition of a 16-mask
// factorial table Y(T) in percentage points [0..100].
type InteractionReport struct {
	Scores                [numFactorialMasks]float64  `json:"scores"`
	Baseline              float64                     `json:"baseline"`
	SingletonGains        map[spec.SwitchRole]float64 `json:"singleton_gains"`
	AdditivePrediction    float64                     `json:"additive_prediction"`
	CeilingExceeded       bool                        `json:"ceiling_exceeded"`
	JointScore            float64                     `json:"joint_score"`
	Surplus               float64                     `json:"surplus"`
	Increments            [numFactorialMasks]float64  `json:"increments"`
	PairIncrements        map[string]float64          `json:"pair_increments"`
	TripleIncrements      map[string]float64          `json:"triple_increments"`
	FourWayIncrement      float64                     `json:"four_way_increment"`
	HigherOrderSurplusSum float64                     `json:"higher_order_surplus_sum"`
	ReconstructedJoint    float64                     `json:"reconstructed_joint"`
	LeaveOneOutLoss       map[spec.SwitchRole]float64 `json:"leave_one_out_loss"`
}

// RoutingComparison summarizes overlap gain G, damage advantage R, and any
// baseline/singleton discrepancy between private and overlapping arms.
type RoutingComparison struct {
	PrivateDamaged      InteractionReport `json:"private_damaged"`
	OverlapDamaged      InteractionReport `json:"overlap_damaged"`
	PrivateHealthy      InteractionReport `json:"private_healthy"`
	OverlapHealthy      InteractionReport `json:"overlap_healthy"`
	OverlapGainDamaged  float64           `json:"overlap_gain_damaged"`
	OverlapGainHealthy  float64           `json:"overlap_gain_healthy"`
	DamageAdvantage     float64           `json:"damage_advantage"`
	BaselineDiscrepancy float64           `json:"baseline_discrepancy"`
}

func decompositionFromW5(d graderw5.DecompositionOut) InteractionReport {
	var scores [numFactorialMasks]float64
	copy(scores[:], d.Scores)
	var inc [numFactorialMasks]float64
	copy(inc[:], d.Increments)

	singletonGains := make(map[spec.SwitchRole]float64, len(d.SingletonGains))
	for _, item := range d.SingletonGains {
		singletonGains[spec.SwitchRole(item.Name)] = item.Value
	}
	pairIncrements := make(map[string]float64, len(d.PairIncrements))
	for _, item := range d.PairIncrements {
		pairIncrements[item.Name] = item.Value
	}
	tripleIncrements := make(map[string]float64, len(d.TripleIncrements))
	for _, item := range d.TripleIncrements {
		tripleIncrements[item.Name] = item.Value
	}
	leaveOneOut := make(map[spec.SwitchRole]float64, len(d.LeaveOneOutLoss))
	for _, item := range d.LeaveOneOutLoss {
		leaveOneOut[spec.SwitchRole(item.Name)] = item.Value
	}
	return InteractionReport{
		Scores:                scores,
		Baseline:              d.Baseline,
		SingletonGains:        singletonGains,
		AdditivePrediction:    d.AdditivePrediction,
		CeilingExceeded:       d.CeilingExceeded,
		JointScore:            d.JointScore,
		Surplus:               d.Surplus,
		Increments:            inc,
		PairIncrements:        pairIncrements,
		TripleIncrements:      tripleIncrements,
		FourWayIncrement:      d.FourWayIncrement,
		HigherOrderSurplusSum: d.HigherOrderSurplusSum,
		ReconstructedJoint:    d.ReconstructedJoint,
		LeaveOneOutLoss:       leaveOneOut,
	}
}

// ComputeDecomposition computes the exact additive prediction, joint surplus,
// leave-one-out losses, and full 16-subset Möbius interaction increments per
// docs/resilient-intelligence/protocol.md §4.
//
// Input scores[maskIdx] must be finite percentage-point scores in [0, 100].
func ComputeDecomposition(scores [numFactorialMasks]float64) (InteractionReport, error) {
	res, err := graderw5.TryComputeDecomposition(scores[:], false)
	if err != nil {
		return InteractionReport{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !res.Ok {
		return InteractionReport{}, mapGraderError(res.Err)
	}
	return decompositionFromW5(res.Val), nil
}

// CompareRoutingAndDamage evaluates OverlapGain G in damaged and healthy runs
// along with DamageAdvantage R = G(damaged) - G(healthy).
func CompareRoutingAndDamage(
	privateDamaged, overlapDamaged, privateHealthy, overlapHealthy [numFactorialMasks]float64,
) (RoutingComparison, error) {
	pd, err := ComputeDecomposition(privateDamaged)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("private damaged: %w", err)
	}
	od, err := ComputeDecomposition(overlapDamaged)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("overlap damaged: %w", err)
	}
	ph, err := ComputeDecomposition(privateHealthy)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("private healthy: %w", err)
	}
	oh, err := ComputeDecomposition(overlapHealthy)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("overlap healthy: %w", err)
	}

	res, err := graderw5.TryCompareRoutingAndDamage(privateDamaged[:], overlapDamaged[:], privateHealthy[:], overlapHealthy[:])
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !res.Ok {
		return RoutingComparison{}, mapGraderError(res.Err)
	}
	return RoutingComparison{
		PrivateDamaged:      pd,
		OverlapDamaged:      od,
		PrivateHealthy:      ph,
		OverlapHealthy:      oh,
		OverlapGainDamaged:  res.Val.OverlapGainDamaged,
		OverlapGainHealthy:  res.Val.OverlapGainHealthy,
		DamageAdvantage:     res.Val.DamageAdvantage,
		BaselineDiscrepancy: res.Val.BaselineDiscrepancy,
	}, nil
}

// ScoresFromReports extracts the 16-mask percentage-point UsefulRate table from
// graded EpisodeReports indexed by MaskIndex.
func ScoresFromReports(reports map[int]EpisodeReport) ([numFactorialMasks]float64, error) {
	var scores [numFactorialMasks]float64
	for idx := range numFactorialMasks {
		rep, ok := reports[idx]
		if !ok {
			return scores, fmt.Errorf("%w: missing EpisodeReport for mask index %d", ErrInvalidInput, idx)
		}
		scores[idx] = rep.UsefulRate
	}
	return scores, nil
}

// MarginalErrorRate computes the percentage [0..100] of observations corrupted
// for a source slice of observations given FaultTruth.
func MarginalErrorRate(sourceObsIDs []string, ft spec.FaultTruth) (float64, error) {
	if len(sourceObsIDs) > 512 {
		return 0, fmt.Errorf("%w: sourceObsIDs length %d exceeds limit 512", ErrInvalidInput, len(sourceObsIDs))
	}
	for _, id := range sourceObsIDs {
		if !utf8.ValidString(id) || len(id) > 256 {
			return 0, fmt.Errorf("%w: invalid observation id in sourceObsIDs", ErrInvalidInput)
		}
	}
	corrupted := make(map[string]bool, len(ft.CorruptedObservations))
	for _, co := range ft.CorruptedObservations {
		if len(co.Fields) > 0 && utf8.ValidString(co.ObservationID) && len(co.ObservationID) <= 256 {
			corrupted[co.ObservationID] = true
		}
	}
	cmap, err := toF5BoolMap(corrupted, 512, 256, "corrupted_observations")
	if err != nil {
		return 0, err
	}
	res, err := graderw5.TryMarginalErrorRate(sourceObsIDs, false, cmap)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !res.Ok {
		return 0, mapGraderError(res.Err)
	}
	return res.Val, nil
}
