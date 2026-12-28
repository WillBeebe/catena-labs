package stats

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const bootstrapDomainSep = "decathlon/stats/bootstrap/v1"

// subBPScale represents 10^-4 bp (10^-8 probability) to keep per-root averages
// exact across bootstrap sums without floating-point rounding.
const subBPScale int64 = wire.BasisPointsScale // 10,000

// BootstrapPaired runs a deterministic seeded paired root bootstrap over the
// scored roots in roots. By default it uses 10,000 resamples stratified by root
// within domain (resampling n_d roots with replacement per domain, then
// macro-averaging all N resampled roots).
//
// Input ordering does not affect the output; roots are sorted canonically by
// (Domain, FamilyID) before drawing from a SHA-256-seeded ChaCha8 stream.
func BootstrapPaired(roots []RootSummary, cfg BootstrapConfig) (BootstrapResult, error) {
	resamples := cfg.Resamples
	if resamples == 0 {
		resamples = DefaultBootstrapResamples
	}
	if resamples < 1 || resamples > MaxBootstrapResamples {
		return BootstrapResult{}, fmt.Errorf("%w: resamples %d must be in [1, %d]", ErrInvalidInput, resamples, MaxBootstrapResamples)
	}
	confBP := cfg.ConfidenceBP
	if confBP == 0 {
		confBP = DefaultConfidenceBP
	}
	if confBP <= 0 || confBP >= wire.BasisPointsScale {
		return BootstrapResult{}, fmt.Errorf("%w: confidence_bp %d must be in (0, %d)", ErrInvalidInput, confBP, wire.BasisPointsScale)
	}
	minRoots := cfg.MinRoots
	if minRoots == 0 {
		minRoots = DefaultMinRoots
	}
	if minRoots < 1 {
		return BootstrapResult{}, fmt.Errorf("%w: min_roots %d must be >= 1", ErrInvalidInput, minRoots)
	}
	stratify := true
	if cfg.StratifyByDomain != nil {
		stratify = *cfg.StratifyByDomain
	}

	scored := make([]RootSummary, 0, len(roots))
	seenRoots := make(map[rootKey]bool, len(roots))
	maxDiffPerObs := big.NewInt(wire.BasisPointsScale)
	for i, r := range roots {
		if !r.Scored {
			continue
		}
		if r.Domain == "" || r.FamilyID == "" {
			return BootstrapResult{}, fmt.Errorf("%w: scored root[%d] missing domain or family_id", ErrInvalidInput, i)
		}
		if r.DiffCount <= 0 {
			return BootstrapResult{}, fmt.Errorf("%w: scored root (%s,%s) diff_count %d must be > 0", ErrInvalidInput, r.Domain, r.FamilyID, r.DiffCount)
		}
		absSum := new(big.Int).Abs(big.NewInt(r.DiffSumBP))
		maxSum := new(big.Int).Mul(big.NewInt(r.DiffCount), maxDiffPerObs)
		if absSum.Cmp(maxSum) > 0 {
			return BootstrapResult{}, fmt.Errorf("%w: scored root (%s,%s) |diff_sum_bp| %d exceeds diff_count*%d", ErrInvalidInput, r.Domain, r.FamilyID, r.DiffSumBP, wire.BasisPointsScale)
		}
		rk := rootKey{domain: r.Domain, familyID: r.FamilyID}
		if seenRoots[rk] {
			return BootstrapResult{}, fmt.Errorf("%w: duplicate scored root (%s,%s)", ErrInvalidInput, r.Domain, r.FamilyID)
		}
		seenRoots[rk] = true
		scored = append(scored, r)
	}
	slices.SortFunc(scored, func(a, b RootSummary) int {
		if c := cmp.Compare(a.Domain, b.Domain); c != 0 {
			return c
		}
		return cmp.Compare(a.FamilyID, b.FamilyID)
	})

	domainCounts := make(map[string]int64)
	byDomain := make(map[string][]int64)
	pooled := make([]int64, len(scored))
	exactPointSum := new(big.Rat)
	subScaleBig := big.NewInt(subBPScale)

	for i, r := range scored {
		domainCounts[r.Domain]++
		rat := big.NewRat(r.DiffSumBP, r.DiffCount)
		exactPointSum.Add(exactPointSum, rat)
		scaledNum := new(big.Int).Mul(big.NewInt(r.DiffSumBP), subScaleBig)
		subVal, ok := roundDivNearestBigChecked(scaledNum, big.NewInt(r.DiffCount))
		if !ok {
			return BootstrapResult{}, fmt.Errorf("%w: scaled root diff overflow for (%s,%s)", ErrOverflow, r.Domain, r.FamilyID)
		}
		pooled[i] = subVal
		byDomain[r.Domain] = append(byDomain[r.Domain], subVal)
	}

	n := int64(len(scored))
	if n == 0 {
		return BootstrapResult{
			Resamples:          resamples,
			Seed:               cfg.Seed,
			ConfidenceBP:       confBP,
			StratifiedByDomain: stratify,
			RootCount:          0,
			DomainCounts:       domainCounts,
			StraddlesZero:      true,
			Insufficient:       true,
		}, nil
	}

	exactPointMean := new(big.Rat).Quo(exactPointSum, big.NewRat(n, 1))
	pointBP, ok := roundDivNearestBigChecked(exactPointMean.Num(), exactPointMean.Denom())
	if !ok {
		return BootstrapResult{}, fmt.Errorf("%w: point effect overflow", ErrOverflow)
	}

	domains := make([]string, 0, len(byDomain))
	for d := range byDomain {
		domains = append(domains, d)
	}
	slices.Sort(domains)
	strata := make([][]int64, len(domains))
	for i, d := range domains {
		strata[i] = byDomain[d]
	}

	seedBytes := deriveBootstrapSeed(cfg.Seed, cfg.ProtocolSHA)
	rng := rand.New(rand.NewChaCha8(seedBytes))

	denom := new(big.Int).Mul(big.NewInt(n), subScaleBig)
	useBigSum := n > 1_000_000
	samples := make([]int64, resamples)
	nInt := int(n)
	denomInt64 := n * subBPScale

	for b := range resamples {
		if !useBigSum {
			var sum int64
			if stratify {
				for _, s := range strata {
					m := len(s)
					for range m {
						sum += s[rng.IntN(m)]
					}
				}
			} else {
				for range nInt {
					sum += pooled[rng.IntN(nInt)]
				}
			}
			samples[b] = roundDivNearestFast(sum, denomInt64)
		} else {
			sum := new(big.Int)
			if stratify {
				for _, s := range strata {
					m := len(s)
					for range m {
						sum.Add(sum, big.NewInt(s[rng.IntN(m)]))
					}
				}
			} else {
				for range nInt {
					sum.Add(sum, big.NewInt(pooled[rng.IntN(nInt)]))
				}
			}
			v, ok := roundDivNearestBigChecked(sum, denom)
			if !ok {
				return BootstrapResult{}, fmt.Errorf("%w: bootstrap sample mean overflow", ErrOverflow)
			}
			samples[b] = v
		}
	}

	slices.Sort(samples)
	// Conservative symmetric percentile indices for two-sided ConfidenceBP.
	alphaBP := wire.BasisPointsScale - confBP
	rMinus1 := int64(resamples - 1)
	lowIdx := int((rMinus1 * alphaBP) / (2 * wire.BasisPointsScale))
	highIdx := (resamples - 1) - lowIdx
	ciLow := samples[lowIdx]
	ciHigh := samples[highIdx]

	return BootstrapResult{
		Resamples:          resamples,
		Seed:               cfg.Seed,
		ConfidenceBP:       confBP,
		StratifiedByDomain: stratify,
		RootCount:          n,
		DomainCounts:       domainCounts,
		PointEffectBP:      &pointBP,
		CILowBP:            &ciLow,
		CIHighBP:           &ciHigh,
		StraddlesZero:      ciLow <= 0 && ciHigh >= 0,
		Insufficient:       n < int64(minRoots),
	}, nil
}

func deriveBootstrapSeed(seed uint64, protocolSHA string) [32]byte {
	le := wire.EncodeSeedLE(seed)
	h := sha256.New()
	h.Write([]byte(bootstrapDomainSep))
	h.Write([]byte{0})
	h.Write(le[:])
	h.Write([]byte(protocolSHA))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func roundDivNearestFast(num, den int64) int64 {
	if num >= 0 {
		return (num + den/2) / den
	}
	return -((-num + den/2) / den)
}
