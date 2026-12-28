// Package stats implements deterministic, overflow-safe statistical controls
// for the offline Catena Model Decathlon evaluation lab (D12).
//
// It provides root-collapsed paired majority-of-three discordance counts,
// exact two-sided McNemar sign tests, deterministic seeded paired root
// bootstrapping stratified within domain (10,000 resamples default), exact
// Holm-Bonferroni multiplicity correction at alpha=0.05, and exact one-sided
// zero-event upper bounds (1 - alpha^(1/n)).
//
// This package imports only the Go standard library and internal/wire; it has
// zero init() functions, zero floating-point wire literals, zero provider
// priors, and never promotes from fixture or non-controlled evidence.
package stats

import (
	"errors"
	"fmt"
	"math"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// ProbScale is the exact integer fixed-point denominator for probabilities
	// and rates (10^8, matching grade.BrierScale; 1% = 1_000_000, 1 bp = 10_000).
	ProbScale int64 = wire.BasisPointsScale * wire.BasisPointsScale // 100,000,000

	// DefaultBootstrapResamples is the required default number of paired resamples.
	DefaultBootstrapResamples = 10_000

	// MaxBootstrapResamples bounds bootstrap memory and index arithmetic.
	MaxBootstrapResamples = 1_000_000

	// DefaultConfidenceBP is the 95% confidence level in basis points.
	DefaultConfidenceBP int64 = 9500

	// DefaultAlphaNum and DefaultAlphaDen encode exact alpha = 0.05 = 1/20.
	DefaultAlphaNum int64 = 1
	DefaultAlphaDen int64 = 20

	// DefaultAlphaScaled is alpha = 0.05 at ProbScale (10^8).
	DefaultAlphaScaled int64 = 5_000_000

	// OnePercentScaled is 0.01 (1%) at ProbScale (10^8).
	OnePercentScaled int64 = 1_000_000

	// DefaultMinRoots is the minimum number of scored independent root families
	// required before declaring a candidate for review (at n=5, minimum two-sided
	// exact sign-test p-value is 2/32 = 0.0625 > 0.05).
	DefaultMinRoots = 6

	// MaxExactBinomialN bounds the exact big.Int binomial sum denominator 2^d.
	MaxExactBinomialN = 10_000

	// Conservative recommendation codes (never automatic promotion).
	OutcomeHoldSynthetic        = wire.HoldSynthetic
	OutcomeHoldUncontrolled     = "hold:non_controlled_origin"
	OutcomeHoldSparse           = "hold:sparse_evidence"
	OutcomeHoldTied             = "hold:tied_or_inconclusive"
	OutcomeHoldMultiplicity     = "hold:multiplicity_not_significant"
	OutcomeCandidateForReview   = wire.RecommendCandidateForReview
	ZeroEventStatusBelowTarget  = "below_target"
	ZeroEventStatusInsufficient = "insufficient"
)

// Sentinel errors returned when statistical control inputs are invalid.
var (
	ErrInvalidInput  = errors.New("stats: invalid input")
	ErrDuplicatePair = errors.New("stats: duplicate pair observation in root family")
	ErrNonZeroEvents = errors.New("stats: zero-event upper bound requires events == 0")
	ErrOverflow      = errors.New("stats: integer arithmetic overflow")
)

// PairedObservation is one raw matched pair (treatment vs baseline) belonging to
// a root family (Domain, FamilyID). Multiple variants/conditions/replicates with
// the same (Domain, FamilyID) are collapsed before inference and are NEVER
// treated as independent samples.
type PairedObservation struct {
	Domain        string `json:"domain"`
	FamilyID      string `json:"family_id"`
	VariantID     string `json:"variant_id"`
	Condition     string `json:"condition"`
	Replicate     int64  `json:"replicate"`
	PairKey       string `json:"pair_key"`
	Origin        string `json:"origin"`
	TreatmentPass *bool  `json:"treatment_pass"`
	BaselinePass  *bool  `json:"baseline_pass"`
	TreatmentBP   *int64 `json:"treatment_bp,omitempty"`
	BaselineBP    *int64 `json:"baseline_bp,omitempty"`
}

// RootSummary is the single independent unit produced by collapsing all paired
// observations for one (Domain, FamilyID) root family.
type RootSummary struct {
	Domain               string `json:"domain"`
	FamilyID             string `json:"family_id"`
	TotalObservations    int64  `json:"total_observations"`
	CompleteObservations int64  `json:"complete_observations"`
	MissingObservations  int64  `json:"missing_observations"`
	TreatmentPasses      int64  `json:"treatment_passes"`
	BaselinePasses       int64  `json:"baseline_passes"`
	TreatmentMajority    *bool  `json:"treatment_majority"`
	BaselineMajority     *bool  `json:"baseline_majority"`
	// DiffSumBP and DiffCount hold the exact unrounded rational root difference
	// (DiffSumBP / DiffCount) in basis points across complete observations.
	DiffSumBP  int64  `json:"diff_sum_bp"`
	DiffCount  int64  `json:"diff_count"`
	MeanDiffBP int64  `json:"mean_diff_bp"`
	Scored     bool   `json:"scored"`
	Outcome    string `json:"outcome"` // win | loss | tie_both_pass | tie_both_fail | inconclusive | missing
}

// PairedOptions controls how observations within each root family are collapsed.
type PairedOptions struct {
	// RequireMajorityOfThree marks a root's binary paired outcome as inconclusive
	// whenever it has fewer than 3 complete paired observations.
	RequireMajorityOfThree bool
}

// PairedCounts reports exact root-level and observation-level paired counts.
type PairedCounts struct {
	Roots                []RootSummary    `json:"roots"`
	DomainCounts         map[string]int64 `json:"domain_counts"`
	Origins              []string         `json:"origins"`
	HasSynthetic         bool             `json:"has_synthetic"`
	MixedOrigins         bool             `json:"mixed_origins"`
	RootCount            int64            `json:"root_count"`
	ScoredRoots          int64            `json:"scored_roots"`
	MissingRoots         int64            `json:"missing_roots"`
	InconclusiveRoots    int64            `json:"inconclusive_roots"`
	TotalObservations    int64            `json:"total_observations"`
	CompleteObservations int64            `json:"complete_observations"`
	MissingObservations  int64            `json:"missing_observations"`
	Wins                 int64            `json:"wins"`
	Losses               int64            `json:"losses"`
	TiesBothPass         int64            `json:"ties_both_pass"`
	TiesBothFail         int64            `json:"ties_both_fail"`
	// TiesTotal equals TiesBothPass + TiesBothFail; InconclusiveRoots are tracked
	// separately so Wins + Losses + TiesTotal + InconclusiveRoots == ScoredRoots.
	TiesTotal  int64 `json:"ties_total"`
	Discordant int64 `json:"discordant"`
}

// ExactPValue stores an exact reduced rational p-value (as decimal strings to
// avoid int64 overflow for large binomial denominators) plus a conservative
// ceiling at ProbScale (10^8).
type ExactPValue struct {
	Wins       int64  `json:"wins"`
	Losses     int64  `json:"losses"`
	Discordant int64  `json:"discordant"`
	Num        string `json:"num"`
	Den        string `json:"den"`
	Scaled1e8  int64  `json:"scaled_1e8"`
	Decimal    string `json:"decimal"`
}

// BootstrapConfig configures the deterministic paired root bootstrap.
type BootstrapConfig struct {
	Seed             uint64
	ProtocolSHA      string
	Resamples        int   // default DefaultBootstrapResamples (10,000)
	ConfidenceBP     int64 // default DefaultConfidenceBP (9500)
	MinRoots         int   // default DefaultMinRoots (6)
	StratifyByDomain *bool // default true (resample by root within domain)
}

// BootstrapResult holds deterministic percentile CI outputs in basis points.
type BootstrapResult struct {
	Resamples          int              `json:"resamples"`
	Seed               uint64           `json:"seed"`
	ConfidenceBP       int64            `json:"confidence_bp"`
	StratifiedByDomain bool             `json:"stratified_by_domain"`
	RootCount          int64            `json:"root_count"`
	DomainCounts       map[string]int64 `json:"domain_counts"`
	PointEffectBP      *int64           `json:"point_effect_bp"`
	CILowBP            *int64           `json:"ci_low_bp"`
	CIHighBP           *int64           `json:"ci_high_bp"`
	StraddlesZero      bool             `json:"straddles_zero"`
	Insufficient       bool             `json:"insufficient"`
}

// ZeroEventBound holds the exact one-sided upper limit 1 - alpha^(1/n) for 0 events.
type ZeroEventBound struct {
	Trials             int64  `json:"trials"`
	Events             int64  `json:"events"`
	ConfidenceBP       int64  `json:"confidence_bp"`
	UpperScaled1e8     int64  `json:"upper_scaled_1e8"`
	UpperDecimal       string `json:"upper_decimal"`
	TargetScaled1e8    int64  `json:"target_scaled_1e8"`
	TargetDecimal      string `json:"target_decimal"`
	BelowTarget        bool   `json:"below_target"`
	MinTrialsForTarget int64  `json:"min_trials_for_target"`
	Status             string `json:"status"`
}

// FormatScaled formats an integer scaled by ProbScale (10^8) as a fixed
// 8-decimal-place string without floating-point conversion or MinInt64 overflow.
func FormatScaled(v int64) string {
	neg := v < 0
	var mag uint64
	if v == math.MinInt64 {
		mag = uint64(1) << 63
	} else if neg {
		mag = uint64(-v)
	} else {
		mag = uint64(v)
	}
	scale := uint64(ProbScale)
	whole := mag / scale
	frac := mag % scale
	if neg {
		return fmt.Sprintf("-%d.%08d", whole, frac)
	}
	return fmt.Sprintf("%d.%08d", whole, frac)
}
