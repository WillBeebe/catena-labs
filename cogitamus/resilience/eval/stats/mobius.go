// Package stats implements exact Mobius interaction decomposition,
// reproducible 113-graph enumeration, deterministic stratified cluster
// bootstrap inference, and conservative Clopper-Pearson/Rule-of-3 failure
// bounds for Cogitamus resilient intelligence evaluations (Pkg 03).
//
// Package stats imports only the Go standard library and lab/resilience/spec
// (plus sealed in tests for import-blinding checks) and never imports control/*
// or world/*.
package stats

import (
	"errors"
	"fmt"
	"math/bits"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/eval/stats/internal/statsw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

const (
	// MaskCount is the number of subsets of {D, N, L, C} (2^4 = 16).
	MaskCount = 16

	// DefaultReconstructionTolerance is the default floating-point tolerance
	// for verifying Y(T) = sum_{U<=T} m(U).
	DefaultReconstructionTolerance = 1e-9
)

var (
	// ErrInvalidScore reports a missing, NaN, or infinite score input.
	ErrInvalidScore = errors.New("stats: invalid score")
	// ErrReconstructionMismatch reports a violation of the Mobius identity.
	ErrReconstructionMismatch = errors.New("stats: mobius reconstruction identity mismatch")
)

var switchRoles = [4]spec.SwitchRole{
	spec.SwitchDepth,
	spec.SwitchNoise,
	spec.SwitchLateral,
	spec.SwitchThreeSixty,
}

// Canonical order of the 6 pairs and 4 triples matching protocol.md.
var (
	pairMaskIndices   = [6]int{0b0011, 0b0101, 0b1001, 0b0110, 0b1010, 0b1100} // DN, DL, DC, NL, NC, LC
	tripleMaskIndices = [4]int{0b0111, 0b1011, 0b1101, 0b1110}                 // DNL, DNC, DLC, NLC
)

func mapStatsError(se statsw5.StatsError) error {
	switch se.Kind {
	case "invalid_bound":
		return fmt.Errorf("%w: %s", ErrInvalidBoundInput, se.Msg)
	case "invalid_contract":
		return fmt.Errorf("%w: %s", spec.ErrInvalidContract, se.Msg)
	case "budget_exceeded":
		return fmt.Errorf("%w: %s", spec.ErrBudgetExceeded, se.Msg)
	case "invalid_score":
		return fmt.Errorf("%w: %s", ErrInvalidScore, se.Msg)
	case "reconstruction_mismatch":
		return fmt.Errorf("%w: %s", ErrReconstructionMismatch, se.Msg)
	case "invalid_bootstrap_cfg":
		return fmt.Errorf("%w: %s", ErrInvalidBootstrapConfig, se.Msg)
	case "invalid_cluster":
		return fmt.Errorf("%w: %s", ErrInvalidCluster, se.Msg)
	default:
		return fmt.Errorf("%w: %s", spec.ErrInvalidContract, se.Msg)
	}
}

func maskFromW5(f statsw5.ControlFlags) spec.ControlMask {
	return spec.ControlMask{
		Depth:      f.Depth,
		Noise:      f.Noise,
		Lateral:    f.Lateral,
		ThreeSixty: f.ThreeSixty,
	}
}

// AllSwitchRoles returns the four experimental switch roles in canonical
// bit order [D, N, L, C].
func AllSwitchRoles() [4]spec.SwitchRole {
	return switchRoles
}

func roleBit(r spec.SwitchRole) (int, error) {
	if !utf8.ValidString(string(r)) || len(r) > 16 {
		return 0, fmt.Errorf("%w: unknown switch role %q", spec.ErrInvalidContract, r)
	}
	res, err := statsw5.TryRoleBit(string(r))
	if err != nil {
		return 0, fmt.Errorf("%w: %v", spec.ErrInvalidContract, err)
	}
	if !res.Ok {
		return 0, mapStatsError(res.Err)
	}
	return int(res.Val), nil
}

// MaskIndex returns the canonical 4-bit index in [0, 15] for m
// (D=1, N=2, L=4, C=8).
func MaskIndex(m spec.ControlMask) int {
	idx, err := statsw5.TryMaskIndex(m.Depth, m.Noise, m.Lateral, m.ThreeSixty)
	if err != nil {
		panic(err)
	}
	return int(idx)
}

// MaskFromIndex decodes a canonical 4-bit index in [0, 15] into a ControlMask.
func MaskFromIndex(idx int) (spec.ControlMask, error) {
	res, err := statsw5.TryMaskFromIndex(int64(idx))
	if err != nil {
		return spec.ControlMask{}, fmt.Errorf("%w: %v", spec.ErrInvalidContract, err)
	}
	if !res.Ok {
		return spec.ControlMask{}, mapStatsError(res.Err)
	}
	return maskFromW5(res.Val), nil
}

// AllControlMasks returns all 16 subsets of {D, N, L, C} indexed 0..15.
func AllControlMasks() [MaskCount]spec.ControlMask {
	var out [MaskCount]spec.ControlMask
	for i := range MaskCount {
		m, err := MaskFromIndex(i)
		if err != nil {
			panic(err)
		}
		out[i] = m
	}
	return out
}

// ValidateScores checks that all 16 subset scores are finite numbers.
func ValidateScores(scores [MaskCount]float64) error {
	res, err := statsw5.TryValidateScores(scores[:], false)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidScore, err)
	}
	if !res.Ok {
		return mapStatsError(res.Err)
	}
	return nil
}

// ValidatePercentageScores checks that all 16 subset scores are finite and lie
// in [0, 100].
func ValidatePercentageScores(scores [MaskCount]float64) error {
	res, err := statsw5.TryValidatePercentageScores(scores[:], false)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidScore, err)
	}
	if !res.Ok {
		return mapStatsError(res.Err)
	}
	return nil
}

// ScoresFromMap converts a map covering all 16 ControlMasks into an indexed
// [16]float64 array, validating completeness and finiteness.
func ScoresFromMap(m map[spec.ControlMask]float64) ([MaskCount]float64, error) {
	var out [MaskCount]float64
	if len(m) != MaskCount {
		return out, fmt.Errorf("%w: expected %d masks, got %d", ErrInvalidScore, MaskCount, len(m))
	}
	for i := range MaskCount {
		mask, err := MaskFromIndex(i)
		if err != nil {
			return out, err
		}
		v, ok := m[mask]
		if !ok {
			return out, fmt.Errorf("%w: missing score for mask %s", ErrInvalidScore, mask.MaskCode())
		}
		out[i] = v
	}
	if err := ValidateScores(out); err != nil {
		return out, err
	}
	return out, nil
}

// InteractionTerm holds the observed score Y(T), Mobius increment m(T), and
// subset-sum reconstruction sum_{U<=T} m(U) for one subset T of {D, N, L, C}.
type InteractionTerm struct {
	Index         int              `json:"index"`
	Mask          spec.ControlMask `json:"mask"`
	Code          string           `json:"code"`
	Order         int              `json:"order"`
	Score         float64          `json:"score"`
	Effect        float64          `json:"effect"`
	Reconstructed float64          `json:"reconstructed"`
}

// MobiusDecomposition contains the complete exact Mobius transform across all
// 16 subsets of {D, N, L, C}, alongside additive prediction A(r), surplus S(r),
// ceiling check, and leave-one-out losses.
type MobiusDecomposition struct {
	Scores                  [MaskCount]float64         `json:"scores"`
	Effects                 [MaskCount]float64         `json:"effects"`
	Reconstructed           [MaskCount]float64         `json:"reconstructed"`
	Terms                   [MaskCount]InteractionTerm `json:"terms"`
	Baseline                float64                    `json:"baseline"`
	Singletons              [4]InteractionTerm         `json:"singletons"`
	Pairs                   [6]InteractionTerm         `json:"pairs"`
	Triples                 [4]InteractionTerm         `json:"triples"`
	FourWay                 InteractionTerm            `json:"four_way"`
	AdditivePrediction      float64                    `json:"additive_prediction"`
	AdditiveCeilingExceeded bool                       `json:"additive_ceiling_exceeded"`
	CeilingHeadroom         float64                    `json:"ceiling_headroom"`
	Surplus                 float64                    `json:"surplus"`
	HigherOrderSum          float64                    `json:"higher_order_sum"`
	LeaveOneOut             [4]float64                 `json:"leave_one_out"`
	MaxReconstructionError  float64                    `json:"max_reconstruction_error"`
}

func mobiusFromW5(d statsw5.MobiusDecompositionOut) MobiusDecomposition {
	var out MobiusDecomposition
	copy(out.Scores[:], d.Scores)
	copy(out.Effects[:], d.Effects)
	copy(out.Reconstructed[:], d.Reconstructed)
	copy(out.LeaveOneOut[:], d.LeaveOneOut)
	for i, t := range d.Terms {
		out.Terms[i] = InteractionTerm{
			Index:         int(t.Index),
			Mask:          maskFromW5(t.Mask),
			Code:          t.Code,
			Order:         int(t.Order),
			Score:         t.Score,
			Effect:        t.Effect,
			Reconstructed: t.Reconstructed,
		}
	}
	for i := range 4 {
		out.Singletons[i] = out.Terms[1<<i]
	}
	for i, idx := range pairMaskIndices {
		out.Pairs[i] = out.Terms[idx]
	}
	for i, idx := range tripleMaskIndices {
		out.Triples[i] = out.Terms[idx]
	}
	out.FourWay = out.Terms[0b1111]
	out.Baseline = d.Baseline
	out.AdditivePrediction = d.AdditivePrediction
	out.AdditiveCeilingExceeded = d.AdditiveCeilingExceeded
	out.CeilingHeadroom = d.CeilingHeadroom
	out.Surplus = d.Surplus
	out.HigherOrderSum = d.HigherOrderSum
	out.MaxReconstructionError = d.MaxReconstructionError
	return out
}

// DecomposeMobius computes the exact Mobius interaction decomposition over
// all 16 subsets of {D, N, L, C}, verifying Y(T) = sum_{U<=T} m(U).
func DecomposeMobius(scores [MaskCount]float64) (MobiusDecomposition, error) {
	res, err := statsw5.TryDecomposeMobius(scores[:], false)
	if err != nil {
		return MobiusDecomposition{}, fmt.Errorf("%w: %v", ErrInvalidScore, err)
	}
	if !res.Ok {
		return MobiusDecomposition{}, mapStatsError(res.Err)
	}
	return mobiusFromW5(res.Val), nil
}

// DecomposeMobiusMap converts a ControlMask-keyed score map and computes its
// exact Mobius interaction decomposition.
func DecomposeMobiusMap(scores map[spec.ControlMask]float64) (MobiusDecomposition, error) {
	arr, err := ScoresFromMap(scores)
	if err != nil {
		return MobiusDecomposition{}, err
	}
	return DecomposeMobius(arr)
}

// Term returns the InteractionTerm for mask.
func (d MobiusDecomposition) Term(mask spec.ControlMask) InteractionTerm {
	return d.Terms[MaskIndex(mask)]
}

// Reconstruct returns sum_{U <= mask} m(U).
func (d MobiusDecomposition) Reconstruct(mask spec.ControlMask) float64 {
	return d.Reconstructed[MaskIndex(mask)]
}

// LeaveOneOutLoss returns Y(DNLC) - Y(DNLC \ {r}) for switch role r.
func (d MobiusDecomposition) LeaveOneOutLoss(r spec.SwitchRole) (float64, error) {
	bit, err := roleBit(r)
	if err != nil {
		return 0, err
	}
	idx := bits.TrailingZeros(uint(bit))
	return d.LeaveOneOut[idx], nil
}

// VerifyReconstruction checks that max_T |Y(T) - sum_{U<=T} m(U)| <= tol
// and that the sum of higher-order Mobius terms matches S(r) within tol.
func (d MobiusDecomposition) VerifyReconstruction(tol float64) error {
	res, err := statsw5.TryVerifyReconstruction(d.MaxReconstructionError, d.Surplus, d.HigherOrderSum, tol)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidScore, err)
	}
	if !res.Ok {
		return mapStatsError(res.Err)
	}
	return nil
}

// RoutingComparison compares private and overlapping review modes across all
// 16 masks, computing overlap gain G = Y(overlap, DNLC) - Y(private, DNLC) and
// baseline/singleton discrepancies.
type RoutingComparison struct {
	Private                  MobiusDecomposition `json:"private"`
	Overlap                  MobiusDecomposition `json:"overlap"`
	OverlapGain              float64             `json:"overlap_gain"`
	BaselineDiscrepancy      float64             `json:"baseline_discrepancy"`
	SingletonDiscrepancies   [4]float64          `json:"singleton_discrepancies"`
	AdditiveDiscrepancy      float64             `json:"additive_discrepancy"`
	SurplusDifference        float64             `json:"surplus_difference"`
	SurplusVsGainDiscrepancy float64             `json:"surplus_vs_gain_discrepancy"`
	MaskDifferences          [MaskCount]float64  `json:"mask_differences"`
	EffectDifferences        [MaskCount]float64  `json:"effect_differences"`
}

// CompareRouting computes Mobius decompositions for private and overlapping
// modes along with G and any baseline/singleton discrepancies.
func CompareRouting(privateScores, overlapScores [MaskCount]float64) (RoutingComparison, error) {
	res, err := statsw5.TryCompareRouting(privateScores[:], overlapScores[:])
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("%w: %v", ErrInvalidScore, err)
	}
	if !res.Ok {
		// Re-run individual score checks to preserve exact error context.
		if _, pErr := DecomposeMobius(privateScores); pErr != nil {
			return RoutingComparison{}, fmt.Errorf("private scores: %w", pErr)
		}
		if _, oErr := DecomposeMobius(overlapScores); oErr != nil {
			return RoutingComparison{}, fmt.Errorf("overlap scores: %w", oErr)
		}
		return RoutingComparison{}, mapStatsError(res.Err)
	}
	rc := res.Val
	out := RoutingComparison{
		Private:                  mobiusFromW5(rc.Priv),
		Overlap:                  mobiusFromW5(rc.Ovl),
		OverlapGain:              rc.OverlapGain,
		BaselineDiscrepancy:      rc.BaselineDiscrepancy,
		AdditiveDiscrepancy:      rc.AdditiveDiscrepancy,
		SurplusDifference:        rc.SurplusDifference,
		SurplusVsGainDiscrepancy: rc.SurplusVsGainDiscrepancy,
	}
	copy(out.SingletonDiscrepancies[:], rc.SingletonDiscrepancies)
	copy(out.MaskDifferences[:], rc.MaskDifferences)
	copy(out.EffectDifferences[:], rc.EffectDifferences)
	return out, nil
}

// CompareRoutingMaps converts ControlMask maps for private and overlapping modes
// and delegates to CompareRouting.
func CompareRoutingMaps(privateScores, overlapScores map[spec.ControlMask]float64) (RoutingComparison, error) {
	priv, err := ScoresFromMap(privateScores)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("private scores: %w", err)
	}
	ovl, err := ScoresFromMap(overlapScores)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("overlap scores: %w", err)
	}
	return CompareRouting(priv, ovl)
}

// DamageComparison captures the damage advantage R = G(damaged) - G(clean)
// from paired clean/healthy and damaged routing comparisons.
type DamageComparison struct {
	Clean              RoutingComparison `json:"clean"`
	Damaged            RoutingComparison `json:"damaged"`
	OverlapGainClean   float64           `json:"overlap_gain_clean"`
	OverlapGainDamaged float64           `json:"overlap_gain_damaged"`
	DamageAdvantage    float64           `json:"damage_advantage"`
}

// CompareCleanAndDamaged computes R = G(damaged) - G(clean) from paired
// clean/healthy and damaged routing comparisons.
func CompareCleanAndDamaged(clean, damaged RoutingComparison) DamageComparison {
	return DamageComparison{
		Clean:              clean,
		Damaged:            damaged,
		OverlapGainClean:   clean.OverlapGain,
		OverlapGainDamaged: damaged.OverlapGain,
		DamageAdvantage:    damaged.OverlapGain - clean.OverlapGain,
	}
}
