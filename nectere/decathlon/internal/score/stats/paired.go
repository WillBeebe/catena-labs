package stats

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	RootOutcomeWin          = "win"
	RootOutcomeLoss         = "loss"
	RootOutcomeTieBothPass  = "tie_both_pass"
	RootOutcomeTieBothFail  = "tie_both_fail"
	RootOutcomeInconclusive = "inconclusive"
	RootOutcomeMissing      = "missing"
)

type rootKey struct {
	domain   string
	familyID string
}

type pairDedupKey struct {
	domain   string
	familyID string
	pairKey  string
}

// SummarizePaired collapses raw paired observations into independent root
// families keyed by (Domain, FamilyID) and computes exact paired discordances
// by taking each arm's strict majority verdict (requiring at least 3 complete
// observations when opts.RequireMajorityOfThree is set) and comparing the pair
// of arm verdicts. Repeats and variants inside the same root family are NEVER
// treated as independent samples.
func SummarizePaired(observations []PairedObservation, opts PairedOptions) (PairedCounts, error) {
	validOrigins := wire.ValidOrigins()
	grouped := make(map[rootKey][]PairedObservation)
	seenPairs := make(map[pairDedupKey]bool, len(observations))
	originSet := make(map[string]bool)

	for i, obs := range observations {
		if obs.Domain == "" || obs.FamilyID == "" || obs.PairKey == "" {
			return PairedCounts{}, fmt.Errorf("%w: observation[%d] missing domain, family_id, or pair_key", ErrInvalidInput, i)
		}
		if !slices.Contains(validOrigins, obs.Origin) {
			return PairedCounts{}, fmt.Errorf("%w: observation[%d] invalid origin %q", ErrInvalidInput, i, obs.Origin)
		}
		if obs.TreatmentBP != nil && (*obs.TreatmentBP < 0 || *obs.TreatmentBP > wire.BasisPointsScale) {
			return PairedCounts{}, fmt.Errorf("%w: observation[%d] treatment_bp %d out of [0,%d]", ErrInvalidInput, i, *obs.TreatmentBP, wire.BasisPointsScale)
		}
		if obs.BaselineBP != nil && (*obs.BaselineBP < 0 || *obs.BaselineBP > wire.BasisPointsScale) {
			return PairedCounts{}, fmt.Errorf("%w: observation[%d] baseline_bp %d out of [0,%d]", ErrInvalidInput, i, *obs.BaselineBP, wire.BasisPointsScale)
		}
		dk := pairDedupKey{domain: obs.Domain, familyID: obs.FamilyID, pairKey: obs.PairKey}
		if seenPairs[dk] {
			return PairedCounts{}, fmt.Errorf("%w: (%s, %s, %s)", ErrDuplicatePair, obs.Domain, obs.FamilyID, obs.PairKey)
		}
		seenPairs[dk] = true
		originSet[obs.Origin] = true
		rk := rootKey{domain: obs.Domain, familyID: obs.FamilyID}
		grouped[rk] = append(grouped[rk], obs)
	}

	keys := make([]rootKey, 0, len(grouped))
	for k := range grouped {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b rootKey) int {
		if c := cmp.Compare(a.domain, b.domain); c != 0 {
			return c
		}
		return cmp.Compare(a.familyID, b.familyID)
	})

	origins := make([]string, 0, len(originSet))
	for o := range originSet {
		origins = append(origins, o)
	}
	slices.Sort(origins)

	counts := PairedCounts{
		Roots:        make([]RootSummary, 0, len(keys)),
		DomainCounts: make(map[string]int64),
		Origins:      origins,
		HasSynthetic: originSet[wire.OriginFixture],
		MixedOrigins: len(origins) > 1,
		RootCount:    int64(len(keys)),
	}

	for _, rk := range keys {
		list := grouped[rk]
		rs := RootSummary{
			Domain:            rk.domain,
			FamilyID:          rk.familyID,
			TotalObservations: int64(len(list)),
		}
		diffSumBig := new(big.Int)
		for _, obs := range list {
			counts.TotalObservations++
			hasBinary := obs.TreatmentPass != nil && obs.BaselinePass != nil
			hasBothBP := obs.TreatmentBP != nil && obs.BaselineBP != nil
			if !hasBinary || (obs.TreatmentBP == nil) != (obs.BaselineBP == nil) {
				rs.MissingObservations++
				counts.MissingObservations++
				continue
			}
			rs.CompleteObservations++
			counts.CompleteObservations++
			if *obs.TreatmentPass {
				rs.TreatmentPasses++
			}
			if *obs.BaselinePass {
				rs.BaselinePasses++
			}
			var diff int64
			if hasBothBP {
				diff = *obs.TreatmentBP - *obs.BaselineBP
			} else {
				var tb, bb int64
				if *obs.TreatmentPass {
					tb = wire.BasisPointsScale
				}
				if *obs.BaselinePass {
					bb = wire.BasisPointsScale
				}
				diff = tb - bb
			}
			diffSumBig.Add(diffSumBig, big.NewInt(diff))
			rs.DiffCount++
		}

		if rs.CompleteObservations == 0 {
			rs.Outcome = RootOutcomeMissing
			counts.MissingRoots++
			counts.Roots = append(counts.Roots, rs)
			continue
		}
		if !diffSumBig.IsInt64() {
			return PairedCounts{}, fmt.Errorf("%w: root (%s,%s) diff sum overflow", ErrOverflow, rk.domain, rk.familyID)
		}
		rs.DiffSumBP = diffSumBig.Int64()
		rs.MeanDiffBP = roundDivNearestInt64(rs.DiffSumBP, rs.DiffCount)
		rs.Scored = true
		counts.ScoredRoots++
		counts.DomainCounts[rk.domain]++

		k := rs.CompleteObservations
		if opts.RequireMajorityOfThree && k < 3 {
			rs.Outcome = RootOutcomeInconclusive
			counts.InconclusiveRoots++
			counts.Roots = append(counts.Roots, rs)
			continue
		}

		rs.TreatmentMajority = strictMajority(rs.TreatmentPasses, k)
		rs.BaselineMajority = strictMajority(rs.BaselinePasses, k)
		switch {
		case rs.TreatmentMajority == nil || rs.BaselineMajority == nil:
			rs.Outcome = RootOutcomeInconclusive
			counts.InconclusiveRoots++
		case *rs.TreatmentMajority && !*rs.BaselineMajority:
			rs.Outcome = RootOutcomeWin
			counts.Wins++
		case !*rs.TreatmentMajority && *rs.BaselineMajority:
			rs.Outcome = RootOutcomeLoss
			counts.Losses++
		case *rs.TreatmentMajority && *rs.BaselineMajority:
			rs.Outcome = RootOutcomeTieBothPass
			counts.TiesBothPass++
			counts.TiesTotal++
		default:
			rs.Outcome = RootOutcomeTieBothFail
			counts.TiesBothFail++
			counts.TiesTotal++
		}
		counts.Roots = append(counts.Roots, rs)
	}

	counts.Discordant = counts.Wins + counts.Losses
	return counts, nil
}

func strictMajority(passes, total int64) *bool {
	if total <= 0 {
		return nil
	}
	// Avoid overflow on 2*passes using big.Int only if needed (passes <= total).
	twice := new(big.Int).Mul(big.NewInt(2), big.NewInt(passes))
	tot := big.NewInt(total)
	c := twice.Cmp(tot)
	if c == 0 {
		return nil // exact even split (inconclusive)
	}
	res := c > 0
	return &res
}

// ExactMcNemar computes the exact two-sided paired binomial (McNemar / sign test)
// p-value for (wins, losses) under H0: P(win | discordant) = 1/2:
//
//	p = min(1, 2 * sum_{i=0..min(wins,losses)} C(d, i) / 2^d),  d = wins + losses.
//
// All arithmetic uses exact arbitrary-precision integers (math/big).
func ExactMcNemar(wins, losses int64) (ExactPValue, error) {
	if wins < 0 || losses < 0 {
		return ExactPValue{}, fmt.Errorf("%w: wins (%d) and losses (%d) must be >= 0", ErrInvalidInput, wins, losses)
	}
	dBig := new(big.Int).Add(big.NewInt(wins), big.NewInt(losses))
	if !dBig.IsInt64() || dBig.Int64() > MaxExactBinomialN {
		return ExactPValue{}, fmt.Errorf("%w: discordant count %s exceeds MaxExactBinomialN (%d)", ErrOverflow, dBig.String(), MaxExactBinomialN)
	}
	d := dBig.Int64()
	if d == 0 {
		return ExactPValue{
			Wins:       0,
			Losses:     0,
			Discordant: 0,
			Num:        "1",
			Den:        "1",
			Scaled1e8:  ProbScale,
			Decimal:    FormatScaled(ProbScale),
		}, nil
	}

	m := min(wins, losses)
	// Exact recurrence: C(d, i) = C(d, i-1) * (d - i + 1) / i.
	coeff := big.NewInt(1)
	tailSum := big.NewInt(1) // i = 0 term
	for i := int64(1); i <= m; i++ {
		coeff.Mul(coeff, big.NewInt(d-i+1))
		coeff.Quo(coeff, big.NewInt(i))
		tailSum.Add(tailSum, coeff)
	}
	// Two-sided: multiply by 2, cap at 2^d.
	num := new(big.Int).Lsh(tailSum, 1)
	den := new(big.Int).Lsh(big.NewInt(1), uint(d))
	if num.Cmp(den) > 0 {
		num.Set(den)
	}
	rat := new(big.Rat).SetFrac(num, den)
	scaled := ceilRatScaled(rat)
	return ExactPValue{
		Wins:       wins,
		Losses:     losses,
		Discordant: d,
		Num:        rat.Num().String(),
		Den:        rat.Denom().String(),
		Scaled1e8:  scaled,
		Decimal:    FormatScaled(scaled),
	}, nil
}

// roundDivNearestInt64 computes symmetric round-half-away-from-zero for num/den (den > 0).
func roundDivNearestInt64(num, den int64) int64 {
	return roundDivNearestBig(big.NewInt(num), big.NewInt(den))
}

func roundDivNearestBig(num, den *big.Int) int64 {
	v, _ := roundDivNearestBigChecked(num, den)
	return v
}

func roundDivNearestBigChecked(num, den *big.Int) (int64, bool) {
	if den == nil || den.Sign() <= 0 {
		return 0, false
	}
	neg := num.Sign() < 0
	absNum := new(big.Int).Abs(num)
	q, rem := new(big.Int).QuoRem(absNum, den, new(big.Int))
	twiceRem := new(big.Int).Lsh(rem, 1)
	if twiceRem.Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if neg && q.Sign() > 0 {
		q.Neg(q)
	}
	if !q.IsInt64() {
		return 0, false
	}
	return q.Int64(), true
}
