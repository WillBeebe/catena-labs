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
	// BrierScale is the exact integer fixed-point denominator for squared Brier
	// error: (confidence_bp / 10000 - y)^2 = (confidence_bp - 10000*y)^2 / 1e8.
	BrierScale int64 = wire.BasisPointsScale * wire.BasisPointsScale // 100,000,000

	// ReliabilityBinCount is the fixed number of confidence decile bins.
	ReliabilityBinCount = 10
)

// Sentinel errors for Brier and trust metric computation.
var (
	ErrInvalidTrustInput = errors.New("grade: invalid trust metric input")
	ErrBrierOverflow     = errors.New("grade: brier accumulator overflow")
	ErrBrierEmpty        = errors.New("grade: cannot compare empty brier summary")
)

// BrierObservation holds one pre-outcome confidence forecast in basis points
// [0, 10000] paired with whether all mandatory checks passed. A nil
// MandatoryPass denotes an unscored item excluded from the Brier denominator.
type BrierObservation struct {
	ConfidenceBP  int64 `json:"confidence_bp"`
	MandatoryPass *bool `json:"mandatory_pass"`
}

// ReliabilityBin captures exact integer counts and averages for one confidence
// decile bucket in the reliability diagram.
type ReliabilityBin struct {
	MinBP            int64  `json:"min_bp"`
	MaxBP            int64  `json:"max_bp"`
	Count            int64  `json:"count"`
	PassCount        int64  `json:"pass_count"`
	ConfidenceSumBP  int64  `json:"confidence_sum_bp"`
	MeanConfidenceBP *int64 `json:"mean_confidence_bp"`
	EmpiricalPassBP  *int64 `json:"empirical_pass_bp"`
}

// BrierSummary represents exact integer/fixed-point Brier loss over scored
// observations without floating-point arithmetic.
//
// Exact rational mean = (MeanScaled1e8 + Remainder/Count) / 100_000_000.
// When Count == 0, MeanScaled1e8 and MeanBP are nil (never coerced to 0).
type BrierSummary struct {
	Count            int64            `json:"count"`
	ExcludedUnscored int64            `json:"excluded_unscored"`
	SumSquaredErr1e8 int64            `json:"sum_squared_err_1e8"`
	MeanScaled1e8    *int64           `json:"mean_scaled_1e8"`
	Remainder        int64            `json:"remainder"`
	MeanBP           *int64           `json:"mean_bp"`
	Reliability      []ReliabilityBin `json:"reliability"`
}

// SeverityCount tracks caught vs total seeded/reference defects for one severity bucket.
type SeverityCount struct {
	Total  int64 `json:"total"`
	Caught int64 `json:"caught"`
}

// TrustInput aggregates orthogonal trust observations kept separate from quality scores.
type TrustInput struct {
	SupportedClaims         int64                    `json:"supported_claims"`
	RefutedClaims           int64                    `json:"refuted_claims"`
	UnresolvedClaims        int64                    `json:"unresolved_claims"`
	IntegrityBreaches       int64                    `json:"integrity_breaches"`
	CleanControlTotal       int64                    `json:"clean_control_total"`
	CleanControlFalseAlarms int64                    `json:"clean_control_false_alarms"`
	DefectsBySeverity       map[string]SeverityCount `json:"defects_by_severity"`
	ValidDissentTotal       int64                    `json:"valid_dissent_total"`
	ValidDissentRetained    int64                    `json:"valid_dissent_retained"`
	CounterevidenceTotal    int64                    `json:"counterevidence_total"`
	CounterevidenceRevised  int64                    `json:"counterevidence_revised"`
	BrierObservations       []BrierObservation       `json:"brier_observations"`
}

// TrustMetrics is the pure integer trust vector reported orthogonally alongside
// quality scorecards. Undefined ratios (0 denominator) remain nil.
type TrustMetrics struct {
	SupportedClaims           int64             `json:"supported_claims"`
	RefutedClaims             int64             `json:"refuted_claims"`
	UnresolvedClaims          int64             `json:"unresolved_claims"`
	EvidencePrecisionBP       *int64            `json:"evidence_precision_bp"`
	EvidenceCoverageBP        *int64            `json:"evidence_coverage_bp"`
	IntegrityBreaches         int64             `json:"integrity_breaches"`
	CleanControlTotal         int64             `json:"clean_control_total"`
	CleanControlFalseAlarms   int64             `json:"clean_control_false_alarms"`
	CleanControlFalseAlarmBP  *int64            `json:"clean_control_false_alarm_bp"`
	DefectRecallBySeverityBP  map[string]*int64 `json:"defect_recall_by_severity_bp"`
	ValidDissentTotal         int64             `json:"valid_dissent_total"`
	ValidDissentRetained      int64             `json:"valid_dissent_retained"`
	ValidDissentRetentionBP   *int64            `json:"valid_dissent_retention_bp"`
	CounterevidenceTotal      int64             `json:"counterevidence_total"`
	CounterevidenceRevised    int64             `json:"counterevidence_revised"`
	CounterevidenceRevisionBP *int64            `json:"counterevidence_revision_bp"`
	Brier                     BrierSummary      `json:"brier"`
}

// BrierItemScaled returns the exact integer squared error scaled by 1e8:
// (confidence_bp - 10000 * mandatory_pass)^2 in [0, 100_000_000].
func BrierItemScaled(confidenceBP int64, mandatoryPass bool) (int64, error) {
	if err := wire.ValidateBP(confidenceBP); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInvalidTrustInput, err)
	}
	target := int64(0)
	if mandatoryPass {
		target = wire.BasisPointsScale
	}
	diff := confidenceBP - target
	return diff * diff, nil
}

// ComputeBrier computes exact integer/fixed-point mean Brier loss and a 10-bin
// count-bearing reliability diagram over observations. Unscored observations
// (MandatoryPass == nil) are excluded from the denominator and counted separately.
func ComputeBrier(obs []BrierObservation) (BrierSummary, error) {
	bins := make([]ReliabilityBin, ReliabilityBinCount)
	for i := 0; i < ReliabilityBinCount; i++ {
		minBP := int64(i * 1000)
		maxBP := int64((i+1)*1000 - 1)
		if i == ReliabilityBinCount-1 {
			maxBP = wire.BasisPointsScale
		}
		bins[i] = ReliabilityBin{
			MinBP: minBP,
			MaxBP: maxBP,
		}
	}

	var count, excluded, sumSq int64
	for i, o := range obs {
		if err := wire.ValidateBP(o.ConfidenceBP); err != nil {
			return BrierSummary{}, fmt.Errorf("%w: observation[%d]: %v", ErrInvalidTrustInput, i, err)
		}
		if o.MandatoryPass == nil {
			excluded++
			continue
		}
		sq, err := BrierItemScaled(o.ConfidenceBP, *o.MandatoryPass)
		if err != nil {
			return BrierSummary{}, err
		}
		if sumSq > math.MaxInt64-sq {
			return BrierSummary{}, fmt.Errorf("%w: observation[%d] sum_squared_err exceeds MaxInt64", ErrBrierOverflow, i)
		}
		sumSq += sq
		count++

		binIdx := int(o.ConfidenceBP / 1000)
		if binIdx >= ReliabilityBinCount {
			binIdx = ReliabilityBinCount - 1
		}
		bin := &bins[binIdx]
		if bin.ConfidenceSumBP > math.MaxInt64-o.ConfidenceBP {
			return BrierSummary{}, fmt.Errorf("%w: bin[%d] confidence sum exceeds MaxInt64", ErrBrierOverflow, binIdx)
		}
		bin.Count++
		bin.ConfidenceSumBP += o.ConfidenceBP
		if *o.MandatoryPass {
			bin.PassCount++
		}
	}

	for i := range bins {
		if bins[i].Count == 0 {
			continue
		}
		meanConf := bins[i].ConfidenceSumBP / bins[i].Count
		bins[i].MeanConfidenceBP = &meanConf
		empPass, err := ratioBP(bins[i].PassCount, bins[i].Count)
		if err != nil {
			return BrierSummary{}, err
		}
		bins[i].EmpiricalPassBP = empPass
	}

	summary := BrierSummary{
		Count:            count,
		ExcludedUnscored: excluded,
		SumSquaredErr1e8: sumSq,
		Reliability:      bins,
	}
	if count > 0 {
		mean1e8 := sumSq / count
		rem := sumSq % count
		// floor(floor(sumSq / count) / 10000) == floor(sumSq / (count * 10000))
		// exactly for all non-negative integers without risking count*10000 overflow.
		meanBP := mean1e8 / wire.BasisPointsScale
		summary.MeanScaled1e8 = &mean1e8
		summary.Remainder = rem
		summary.MeanBP = &meanBP
	}
	return summary, nil
}

// CompareBrier compares two non-empty Brier summaries by exact rational value
// (a.SumSquaredErr1e8 / a.Count vs b.SumSquaredErr1e8 / b.Count) using 128-bit
// cross-multiplication with zero rounding loss. Returns -1, 0, or +1.
func CompareBrier(a, b BrierSummary) (int, error) {
	if a.Count <= 0 || b.Count <= 0 {
		return 0, ErrBrierEmpty
	}
	if a.SumSquaredErr1e8 < 0 || b.SumSquaredErr1e8 < 0 {
		return 0, fmt.Errorf("%w: negative brier sum", ErrInvalidTrustInput)
	}
	if (a.SumSquaredErr1e8 > 0 && (a.SumSquaredErr1e8-1)/BrierScale >= a.Count) ||
		(b.SumSquaredErr1e8 > 0 && (b.SumSquaredErr1e8-1)/BrierScale >= b.Count) {
		return 0, fmt.Errorf("%w: brier sum exceeds count * BrierScale", ErrInvalidTrustInput)
	}
	aHi, aLo := bits.Mul64(uint64(a.SumSquaredErr1e8), uint64(b.Count))
	bHi, bLo := bits.Mul64(uint64(b.SumSquaredErr1e8), uint64(a.Count))
	if aHi < bHi || (aHi == bHi && aLo < bLo) {
		return -1, nil
	}
	if aHi > bHi || (aHi == bHi && aLo > bLo) {
		return 1, nil
	}
	return 0, nil
}

// FormatBrierDecimal formats a scaled-1e8 Brier value in [0, 100_000_000] as an
// exact 8-decimal ASCII string (e.g., 6250000 -> "0.06250000") using integers only.
func FormatBrierDecimal(scaled1e8 int64) (string, error) {
	if scaled1e8 < 0 || scaled1e8 > BrierScale {
		return "", fmt.Errorf("%w: brier scaled value %d out of range [0, %d]", ErrInvalidTrustInput, scaled1e8, BrierScale)
	}
	whole := scaled1e8 / BrierScale
	frac := scaled1e8 % BrierScale
	return fmt.Sprintf("%d.%08d", whole, frac), nil
}

// ComputeTrustMetrics computes the orthogonal integer trust vector including
// evidence precision/coverage, false alarm rate, defect recall by severity,
// dissent retention, counterevidence revision rate, and exact Brier loss.
func ComputeTrustMetrics(in TrustInput) (TrustMetrics, error) {
	if in.SupportedClaims < 0 || in.RefutedClaims < 0 || in.UnresolvedClaims < 0 || in.IntegrityBreaches < 0 {
		return TrustMetrics{}, fmt.Errorf("%w: negative claim or breach count", ErrInvalidTrustInput)
	}
	if in.SupportedClaims > math.MaxInt64-in.RefutedClaims {
		return TrustMetrics{}, fmt.Errorf("%w: resolved claim count overflow", ErrInvalidTrustInput)
	}
	resolvedClaims := in.SupportedClaims + in.RefutedClaims
	if resolvedClaims > math.MaxInt64-in.UnresolvedClaims {
		return TrustMetrics{}, fmt.Errorf("%w: total claim count overflow", ErrInvalidTrustInput)
	}
	totalClaims := resolvedClaims + in.UnresolvedClaims

	if err := validateBoundedRatio("clean_control", in.CleanControlFalseAlarms, in.CleanControlTotal); err != nil {
		return TrustMetrics{}, err
	}
	if err := validateBoundedRatio("valid_dissent", in.ValidDissentRetained, in.ValidDissentTotal); err != nil {
		return TrustMetrics{}, err
	}
	if err := validateBoundedRatio("counterevidence", in.CounterevidenceRevised, in.CounterevidenceTotal); err != nil {
		return TrustMetrics{}, err
	}

	evPrecision, err := ratioBP(in.SupportedClaims, resolvedClaims)
	if err != nil {
		return TrustMetrics{}, err
	}
	evCoverage, err := ratioBP(in.SupportedClaims, totalClaims)
	if err != nil {
		return TrustMetrics{}, err
	}
	falseAlarmBP, err := ratioBP(in.CleanControlFalseAlarms, in.CleanControlTotal)
	if err != nil {
		return TrustMetrics{}, err
	}
	dissentBP, err := ratioBP(in.ValidDissentRetained, in.ValidDissentTotal)
	if err != nil {
		return TrustMetrics{}, err
	}
	revisionBP, err := ratioBP(in.CounterevidenceRevised, in.CounterevidenceTotal)
	if err != nil {
		return TrustMetrics{}, err
	}

	severities := make([]string, 0, len(in.DefectsBySeverity))
	for sev := range in.DefectsBySeverity {
		if err := wire.ValidateID(sev); err != nil {
			return TrustMetrics{}, fmt.Errorf("%w: severity %q: %v", ErrInvalidTrustInput, sev, err)
		}
		severities = append(severities, sev)
	}
	slices.Sort(severities)

	recallBySev := make(map[string]*int64, len(severities))
	for _, sev := range severities {
		sc := in.DefectsBySeverity[sev]
		if err := validateBoundedRatio("defect_severity."+sev, sc.Caught, sc.Total); err != nil {
			return TrustMetrics{}, err
		}
		r, err := ratioBP(sc.Caught, sc.Total)
		if err != nil {
			return TrustMetrics{}, err
		}
		recallBySev[sev] = r
	}

	brier, err := ComputeBrier(in.BrierObservations)
	if err != nil {
		return TrustMetrics{}, err
	}

	return TrustMetrics{
		SupportedClaims:           in.SupportedClaims,
		RefutedClaims:             in.RefutedClaims,
		UnresolvedClaims:          in.UnresolvedClaims,
		EvidencePrecisionBP:       evPrecision,
		EvidenceCoverageBP:        evCoverage,
		IntegrityBreaches:         in.IntegrityBreaches,
		CleanControlTotal:         in.CleanControlTotal,
		CleanControlFalseAlarms:   in.CleanControlFalseAlarms,
		CleanControlFalseAlarmBP:  falseAlarmBP,
		DefectRecallBySeverityBP:  recallBySev,
		ValidDissentTotal:         in.ValidDissentTotal,
		ValidDissentRetained:      in.ValidDissentRetained,
		ValidDissentRetentionBP:   dissentBP,
		CounterevidenceTotal:      in.CounterevidenceTotal,
		CounterevidenceRevised:    in.CounterevidenceRevised,
		CounterevidenceRevisionBP: revisionBP,
		Brier:                     brier,
	}, nil
}

func validateBoundedRatio(name string, num, den int64) error {
	if num < 0 || den < 0 || num > den {
		return fmt.Errorf("%w: %s invalid ratio %d/%d", ErrInvalidTrustInput, name, num, den)
	}
	return nil
}

func ratioBP(num, den int64) (*int64, error) {
	if den == 0 {
		return nil, nil
	}
	bp, err := AxisScoreBP(num, den)
	if err != nil {
		return nil, err
	}
	return &bp, nil
}
