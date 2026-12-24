package stats

import (
	"errors"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/eval/stats/internal/statsw5"
)

var (
	// ErrInvalidBoundInput reports invalid counts, alpha, or cluster inputs
	// supplied to Clopper-Pearson or Rule-of-3 bounds.
	ErrInvalidBoundInput = errors.New("stats: invalid bound input")
)

func validateBinomialParams(k, n int, alpha float64) error {
	res, err := statsw5.TryValidateBinomialParams(int64(k), int64(n), alpha)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBoundInput, err)
	}
	if !res.Ok {
		return mapStatsError(res.Err)
	}
	return nil
}

// ClopperPearsonOneSidedUpper returns the exact conservative one-sided
// (1 - alpha) Clopper-Pearson upper confidence bound for k failures/events
// observed in n independent Bernoulli trials.
func ClopperPearsonOneSidedUpper(k, n int, alpha float64) (float64, error) {
	if err := validateBinomialParams(k, n, alpha); err != nil {
		return 0, err
	}
	if k == n {
		return 1.0, nil
	}
	if k == 0 {
		// Solve (1 - p)^n = alpha => p = 1 - alpha^(1/n) = -expm1(ln(alpha)/n).
		u := -math.Expm1(math.Log(alpha) / float64(n))
		return math.Min(1.0, math.Max(0.0, u)), nil
	}

	// Solve P(Bin(n, p) <= k) = alpha <=> I_p(k+1, n-k) = 1 - alpha.
	target := 1.0 - alpha
	a := float64(k + 1)
	b := float64(n - k)
	lo, hi := 0.0, 1.0
	for range 96 {
		mid := 0.5 * (lo + hi)
		if regIncompleteBeta(a, b, mid) < target {
			lo = mid
		} else {
			hi = mid
		}
	}
	return hi, nil
}

// ClopperPearsonOneSidedLower returns the exact conservative one-sided
// (1 - alpha) Clopper-Pearson lower confidence bound for k events in n trials.
func ClopperPearsonOneSidedLower(k, n int, alpha float64) (float64, error) {
	if err := validateBinomialParams(k, n, alpha); err != nil {
		return 0, err
	}
	if k == 0 {
		return 0.0, nil
	}
	if k == n {
		// Solve p^n = alpha => p = exp(ln(alpha)/n).
		l := math.Exp(math.Log(alpha) / float64(n))
		return math.Min(1.0, math.Max(0.0, l)), nil
	}

	// Solve P(Bin(n, p) >= k) = alpha <=> I_p(k, n-k+1) = alpha.
	a := float64(k)
	b := float64(n - k + 1)
	lo, hi := 0.0, 1.0
	for range 96 {
		mid := 0.5 * (lo + hi)
		if regIncompleteBeta(a, b, mid) < alpha {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo, nil
}

// ClopperPearsonTwoSided returns the exact (1 - alpha) two-sided
// Clopper-Pearson confidence interval [lower, upper] with alpha/2 in each tail.
func ClopperPearsonTwoSided(k, n int, alpha float64) (lower, upper float64, err error) {
	if err := validateBinomialParams(k, n, alpha); err != nil {
		return 0, 0, err
	}
	half := alpha / 2.0
	lower, err = ClopperPearsonOneSidedLower(k, n, half)
	if err != nil {
		return 0, 0, err
	}
	upper, err = ClopperPearsonOneSidedUpper(k, n, half)
	if err != nil {
		return 0, 0, err
	}
	return lower, upper, nil
}

// RuleOfThreeUpper returns the standard conservative 95% Rule-of-3 upper
// bound min(1, 3/n) for zero observed failures in n independent units.
func RuleOfThreeUpper(n int) (float64, error) {
	res, err := statsw5.TryRuleOfThreeUpper(int64(n))
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInvalidBoundInput, err)
	}
	if !res.Ok {
		return 0, mapStatsError(res.Err)
	}
	return res.Val, nil
}

// RuleOfThreeAlphaUpper returns the generalized conservative zero-event upper
// bound min(1, -ln(alpha)/n), which dominates the exact Clopper-Pearson bound
// 1 - alpha^(1/n) for every alpha in (0, 1) and equals ~2.9957/n at alpha=0.05.
func RuleOfThreeAlphaUpper(n int, alpha float64) (float64, error) {
	res, err := statsw5.TryValidateRuleOfThreeAlpha(int64(n), alpha)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInvalidBoundInput, err)
	}
	if !res.Ok {
		return 0, mapStatsError(res.Err)
	}
	return math.Min(1.0, -math.Log(alpha)/float64(n)), nil
}

// FailureCluster records observed failure counts inside one independent world
// family cluster.
type FailureCluster struct {
	ClusterID string `json:"cluster_id"`
	Stratum   string `json:"stratum,omitempty"`
	Trials    int    `json:"trials"`
	Failures  int    `json:"failures"`
}

// RareFailureSummary reports conservative cluster-level and trial-level
// Clopper-Pearson and Rule-of-3 upper bounds for zero or rare failure cells.
type RareFailureSummary struct {
	ClusterCount                    int     `json:"cluster_count"`
	AffectedClusters                int     `json:"affected_clusters"`
	TotalTrials                     int     `json:"total_trials"`
	TotalFailures                   int     `json:"total_failures"`
	ObservedClusterRate             float64 `json:"observed_cluster_rate"`
	ObservedTrialRate               float64 `json:"observed_trial_rate"`
	MeanClusterFailureRate          float64 `json:"mean_cluster_failure_rate"`
	AllZeroFailures                 bool    `json:"all_zero_failures"`
	Alpha                           float64 `json:"alpha"`
	FamilySize                      int     `json:"family_size"`
	AdjustedAlpha                   float64 `json:"adjusted_alpha"`
	ClusterClopperPearsonUpper      float64 `json:"cluster_clopper_pearson_upper"`
	ClusterClopperPearsonBonferroni float64 `json:"cluster_clopper_pearson_bonferroni"`
	TrialClopperPearsonUpper        float64 `json:"trial_clopper_pearson_upper"`
	TrialClopperPearsonBonferroni   float64 `json:"trial_clopper_pearson_bonferroni"`
	RuleOfThreeClusterUpper         float64 `json:"rule_of_three_cluster_upper,omitempty"`
	RuleOfThreeAlphaClusterUpper    float64 `json:"rule_of_three_alpha_cluster_upper,omitempty"`
	RuleOfThreeApplicable           bool    `json:"rule_of_three_applicable"`
	ConservativeUpper               float64 `json:"conservative_upper"`
}

// ComputeRareFailureBounds computes conservative cluster-level Clopper-Pearson
// and Rule-of-3 bounds for zero/rare failure cells. Alpha defaults to 0.05 when
// 0 and FamilySize defaults to 1 when 0.
//
// Because each cluster's failure rate r_c = failures_c / trials_c satisfies
// 0 <= r_c <= I[failures_c > 0], the Clopper-Pearson bound on affected clusters
// out of ClusterCount is valid without assuming independence across trials
// inside the same world family.
func ComputeRareFailureBounds(clusters []FailureCluster, alpha float64, familySize int) (RareFailureSummary, error) {
	if len(clusters) > 512 {
		return RareFailureSummary{}, fmt.Errorf("%w: clusters count %d exceeds limit 512", ErrInvalidBoundInput, len(clusters))
	}
	in := make([]statsw5.FailureClusterInput, len(clusters))
	for i, c := range clusters {
		if !utf8.ValidString(c.ClusterID) {
			return RareFailureSummary{}, fmt.Errorf("%w: invalid utf-8 cluster_id", ErrInvalidBoundInput)
		}
		cid, tooLong := c.ClusterID, false
		if len(cid) > 256 {
			cid, tooLong = "", true
		}
		in[i] = statsw5.FailureClusterInput{
			ClusterId:        cid,
			ClusterIdTooLong: tooLong,
			Trials:           int64(c.Trials),
			Failures:         int64(c.Failures),
		}
	}
	res, err := statsw5.TryAggregateRareFailureClusters(in, false, alpha, int64(familySize))
	if err != nil {
		return RareFailureSummary{}, fmt.Errorf("%w: %v", ErrInvalidBoundInput, err)
	}
	if !res.Ok {
		return RareFailureSummary{}, mapStatsError(res.Err)
	}
	agg := res.Val

	cCount := int(agg.ClusterCount)
	affectedClusters := int(agg.AffectedClusters)
	totalTrials := int(agg.TotalTrials)
	totalFailures := int(agg.TotalFailures)

	cpCluster, err := ClopperPearsonOneSidedUpper(affectedClusters, cCount, agg.Alpha)
	if err != nil {
		return RareFailureSummary{}, err
	}
	cpClusterBonf, err := ClopperPearsonOneSidedUpper(affectedClusters, cCount, agg.AdjustedAlpha)
	if err != nil {
		return RareFailureSummary{}, err
	}
	cpTrial, err := ClopperPearsonOneSidedUpper(totalFailures, totalTrials, agg.Alpha)
	if err != nil {
		return RareFailureSummary{}, err
	}
	cpTrialBonf, err := ClopperPearsonOneSidedUpper(totalFailures, totalTrials, agg.AdjustedAlpha)
	if err != nil {
		return RareFailureSummary{}, err
	}

	out := RareFailureSummary{
		ClusterCount:                    cCount,
		AffectedClusters:                affectedClusters,
		TotalTrials:                     totalTrials,
		TotalFailures:                   totalFailures,
		ObservedClusterRate:             agg.ObservedClusterRate,
		ObservedTrialRate:               agg.ObservedTrialRate,
		MeanClusterFailureRate:          agg.MeanClusterFailureRate,
		AllZeroFailures:                 agg.AllZeroFailures,
		Alpha:                           agg.Alpha,
		FamilySize:                      int(agg.FamilySize),
		AdjustedAlpha:                   agg.AdjustedAlpha,
		ClusterClopperPearsonUpper:      cpCluster,
		ClusterClopperPearsonBonferroni: cpClusterBonf,
		TrialClopperPearsonUpper:        cpTrial,
		TrialClopperPearsonBonferroni:   cpTrialBonf,
	}

	if affectedClusters == 0 {
		r3, err := RuleOfThreeUpper(cCount)
		if err != nil {
			return RareFailureSummary{}, err
		}
		r3Alpha, err := RuleOfThreeAlphaUpper(cCount, agg.AdjustedAlpha)
		if err != nil {
			return RareFailureSummary{}, err
		}
		out.RuleOfThreeApplicable = true
		out.RuleOfThreeClusterUpper = r3
		out.RuleOfThreeAlphaClusterUpper = r3Alpha
		out.ConservativeUpper = math.Max(cpClusterBonf, math.Max(r3, r3Alpha))
	} else {
		out.ConservativeUpper = math.Max(cpClusterBonf, cpTrialBonf)
	}

	return out, nil
}

// regIncompleteBeta computes the regularized incomplete beta function I_x(a, b)
// for a > 0, b > 0, x in [0, 1] using math.Lgamma and modified Lentz's method.
func regIncompleteBeta(a, b, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	lgab, sgnAB := math.Lgamma(a + b)
	lga, sgnA := math.Lgamma(a)
	lgb, sgnB := math.Lgamma(b)
	if sgnAB != 1 || sgnA != 1 || sgnB != 1 {
		panic("unexpected negative gamma sign")
	}
	bt := math.Exp(lgab - lga - lgb + a*math.Log(x) + b*math.Log1p(-x))

	if x < (a+1.0)/(a+b+2.0) {
		cf, err := statsw5.TryBetaContinuedFraction(a, b, x)
		if err != nil {
			panic(err)
		}
		return bt * cf / a
	}
	cf, err := statsw5.TryBetaContinuedFraction(b, a, 1.0-x)
	if err != nil {
		panic(err)
	}
	return 1.0 - bt*cf/b
}
