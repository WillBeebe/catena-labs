package stats

import (
	"fmt"
	"math/big"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	exactExpMaxN      int64 = 4096
	highPrecBits      uint  = 256
	maxZeroEventTrial int64 = 1_000_000_000_000 // 10^12 cap for clean binary search
)

// ZeroEventUpperBound computes the exact one-sided (confidenceBP/10000) upper
// limit 1 - alpha^(1/n) for observing 0 events in n independent trials, and
// compares it against targetRateScaled / ProbScale (e.g. OnePercentScaled for 1%).
//
// For n <= 4096 it uses exact big.Int exponentiation; for larger n it uses a
// 256-bit directed-rounding alternating Taylor bracket on 1 - exp(-(-ln alpha)/n).
// At 95% confidence and 1% target, n=298 is insufficient (>0.01) and n=299 is
// strictly below 0.01.
func ZeroEventUpperBound(trials, events, confidenceBP, targetRateScaled int64) (ZeroEventBound, error) {
	if events != 0 {
		return ZeroEventBound{}, fmt.Errorf("%w: got %d events in %d trials", ErrNonZeroEvents, events, trials)
	}
	if trials < 1 {
		return ZeroEventBound{}, fmt.Errorf("%w: trials %d must be >= 1", ErrInvalidInput, trials)
	}
	if confidenceBP <= 0 || confidenceBP >= wire.BasisPointsScale {
		return ZeroEventBound{}, fmt.Errorf("%w: confidence_bp %d must be in (0, %d)", ErrInvalidInput, confidenceBP, wire.BasisPointsScale)
	}
	if targetRateScaled <= 0 || targetRateScaled >= ProbScale {
		return ZeroEventBound{}, fmt.Errorf("%w: target_rate_scaled %d must be in (0, %d)", ErrInvalidInput, targetRateScaled, ProbScale)
	}

	alphaNum := wire.BasisPointsScale - confidenceBP
	alphaDen := wire.BasisPointsScale
	// Reduce alpha fraction for smaller big.Int powers.
	g := gcdInt64(alphaNum, alphaDen)
	alphaNum /= g
	alphaDen /= g

	upperScaled, err := zeroEventCeilScaled(trials, alphaNum, alphaDen)
	if err != nil {
		return ZeroEventBound{}, err
	}
	below, err := zeroEventStrictlyBelow(trials, alphaNum, alphaDen, targetRateScaled, ProbScale)
	if err != nil {
		return ZeroEventBound{}, err
	}
	minN, err := minTrialsForZeroEvent(alphaNum, alphaDen, targetRateScaled, ProbScale)
	if err != nil {
		return ZeroEventBound{}, err
	}

	status := ZeroEventStatusInsufficient
	if below {
		status = ZeroEventStatusBelowTarget
	}
	return ZeroEventBound{
		Trials:             trials,
		Events:             0,
		ConfidenceBP:       confidenceBP,
		UpperScaled1e8:     upperScaled,
		UpperDecimal:       FormatScaled(upperScaled),
		TargetScaled1e8:    targetRateScaled,
		TargetDecimal:      FormatScaled(targetRateScaled),
		BelowTarget:        below,
		MinTrialsForTarget: minN,
		Status:             status,
	}, nil
}

// zeroEventStrictlyBelow returns true iff 1 - (alphaNum/alphaDen)^(1/n) < targetNum/targetDen,
// equivalently alphaDen * (targetDen - targetNum)^n < alphaNum * targetDen^n.
func zeroEventStrictlyBelow(n, alphaNum, alphaDen, targetNum, targetDen int64) (bool, error) {
	if n <= exactExpMaxN {
		g := gcdInt64(targetNum, targetDen)
		tNum := targetNum / g
		tDen := targetDen / g

		exp := big.NewInt(n)
		lhs := new(big.Int).Exp(big.NewInt(tDen-tNum), exp, nil)
		lhs.Mul(lhs, big.NewInt(alphaDen))
		rhs := new(big.Int).Exp(big.NewInt(tDen), exp, nil)
		rhs.Mul(rhs, big.NewInt(alphaNum))
		return lhs.Cmp(rhs) < 0, nil
	}
	// For large n, use exact directed-rounding log comparison:
	// n * (-ln(1 - t)) > -ln(alpha).
	negLnAlphaLo, negLnAlphaHi, err := negLnRationalBracket(alphaNum, alphaDen)
	if err != nil {
		return false, err
	}
	negLnOneMinusTLo, negLnOneMinusTHi, err := negLnRationalBracket(targetDen-targetNum, targetDen)
	if err != nil {
		return false, err
	}
	nf := new(big.Float).SetPrec(highPrecBits).SetInt64(n)
	lhsLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Mul(nf, negLnOneMinusTLo)
	lhsHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Mul(nf, negLnOneMinusTHi)
	if lhsLo.Cmp(negLnAlphaHi) > 0 {
		return true, nil
	}
	if lhsHi.Cmp(negLnAlphaLo) <= 0 {
		return false, nil
	}
	return false, fmt.Errorf("%w: ambiguous boundary at n=%d", ErrOverflow, n)
}

// zeroEventCeilScaled returns ceil(ProbScale * (1 - (alphaNum/alphaDen)^(1/n))).
func zeroEventCeilScaled(n, alphaNum, alphaDen int64) (int64, error) {
	if n <= exactExpMaxN {
		exp := big.NewInt(n)
		rhs := new(big.Int).Exp(big.NewInt(ProbScale), exp, nil)
		rhs.Mul(rhs, big.NewInt(alphaNum))
		aDen := big.NewInt(alphaDen)

		lo, hi := int64(1), ProbScale
		for lo < hi {
			mid := lo + (hi-lo)/2
			lhs := new(big.Int).Exp(big.NewInt(ProbScale-mid), exp, nil)
			lhs.Mul(lhs, aDen)
			// Want smallest mid with alphaDen * (S - mid)^n <= alphaNum * S^n.
			if lhs.Cmp(rhs) <= 0 {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		return lo, nil
	}

	// For large n, compute a tight directed-rounding upper bound on
	// 1 - exp(-x) where x = -ln(alpha)/n.
	negLnLo, negLnHi, err := negLnRationalBracket(alphaNum, alphaDen)
	if err != nil {
		return 0, err
	}
	nf := new(big.Float).SetPrec(highPrecBits).SetInt64(n)
	xLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Quo(negLnLo, nf)
	xHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Quo(negLnHi, nf)
	oneF := new(big.Float).SetPrec(highPrecBits).SetInt64(1)
	oneMinusExpHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Set(xHi)
	if xHi.Cmp(oneF) < 0 {
		// For 0 < x < 1, 1 - exp(-x) = sum_{k>=1} (-1)^(k-1) x^k / k! alternates
		// with decreasing terms, so stopping at odd k yields a strict upper bound.
		// With n > 4096 and alpha >= 1e-4, x < 0.0023 and x^22/22! < 2^-260.
		const expTerms = 21
		powLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Set(xLo)
		powHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Set(xHi)
		fact := big.NewInt(1)
		sumHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf)
		for k := int64(1); k <= expTerms; k++ {
			if k > 1 {
				fact.Mul(fact, big.NewInt(k))
				powLo.Mul(powLo, xLo)
				powHi.Mul(powHi, xHi)
			}
			fLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).SetInt(fact)
			fHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).SetInt(fact)
			if k%2 == 1 {
				termHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Quo(powHi, fLo)
				sumHi.Add(sumHi, termHi)
			} else {
				termLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Quo(powLo, fHi)
				sumHi.Sub(sumHi, termLo)
			}
		}
		oneMinusExpHi.Set(sumHi)
	}
	if oneMinusExpHi.Cmp(oneF) > 0 {
		oneMinusExpHi.Set(oneF)
	}
	scaledHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Mul(oneMinusExpHi, new(big.Float).SetPrec(highPrecBits).SetInt64(ProbScale))
	intPart, acc := scaledHi.Int64()
	if acc == big.Below {
		intPart++
	}
	if intPart < 1 {
		intPart = 1
	}
	if intPart > ProbScale {
		intPart = ProbScale
	}
	return intPart, nil
}

func minTrialsForZeroEvent(alphaNum, alphaDen, targetNum, targetDen int64) (int64, error) {
	// Exponential search for upper bracket.
	hi := int64(1)
	for {
		ok, err := zeroEventStrictlyBelow(hi, alphaNum, alphaDen, targetNum, targetDen)
		if err != nil {
			return 0, err
		}
		if ok {
			break
		}
		if hi >= maxZeroEventTrial {
			return 0, fmt.Errorf("%w: min trials exceeds %d", ErrOverflow, maxZeroEventTrial)
		}
		hi *= 2
		if hi > maxZeroEventTrial {
			hi = maxZeroEventTrial
		}
	}
	lo := hi / 2
	if lo < 1 {
		lo = 1
	}
	for lo < hi {
		mid := lo + (hi-lo)/2
		ok, err := zeroEventStrictlyBelow(mid, alphaNum, alphaDen, targetNum, targetDen)
		if err != nil {
			return 0, err
		}
		if ok {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo, nil
}

// negLnRationalBracket returns a tight [lo, hi] interval enclosing -ln(num/den) = ln(den/num)
// for 0 < num < den using 256-bit directed-rounding big.Float arithmetic.
func negLnRationalBracket(num, den int64) (*big.Float, *big.Float, error) {
	if num <= 0 || den <= num {
		return nil, nil, fmt.Errorf("%w: expected 0 < num < den, got %d/%d", ErrInvalidInput, num, den)
	}
	// r = den/num > 1. Reduce r = 2^k * m with m in [1, 2) using repeated halving.
	rRat := big.NewRat(den, num)
	two := big.NewRat(2, 1)
	var k int64
	for rRat.Cmp(two) >= 0 {
		rRat.Quo(rRat, two)
		k++
	}
	lnMLo, lnMHi := lnReducedBracket(rRat)
	if k == 0 {
		return lnMLo, lnMHi, nil
	}
	ln2Lo, ln2Hi := lnReducedBracket(two)
	kf := new(big.Float).SetPrec(highPrecBits).SetInt64(k)
	lo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Add(lnMLo, new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Mul(kf, ln2Lo))
	hi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Add(lnMHi, new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Mul(kf, ln2Hi))
	return lo, hi, nil
}

// lnReducedBracket bounds ln(m) for rational m in [1, 2] using
// ln(m) = 2 * sum_{j=0..inf} z^(2j+1) / (2j+1), where z = (m-1)/(m+1) in [0, 1/3].
func lnReducedBracket(m *big.Rat) (*big.Float, *big.Float) {
	one := big.NewRat(1, 1)
	zNum := new(big.Rat).Sub(m, one)
	zDen := new(big.Rat).Add(m, one)
	zRat := new(big.Rat).Quo(zNum, zDen) // in [0, 1/3]
	if zRat.Sign() == 0 {
		return new(big.Float).SetPrec(highPrecBits), new(big.Float).SetPrec(highPrecBits)
	}
	zLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).SetRat(zRat)
	zHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).SetRat(zRat)
	z2Lo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Mul(zLo, zLo)
	z2Hi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Mul(zHi, zHi)

	sumLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf)
	sumHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf)
	powLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Set(zLo)
	powHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Set(zHi)

	const terms = 90 // (1/3)^180 < 2^-285
	for j := int64(0); j < terms; j++ {
		d := new(big.Float).SetPrec(highPrecBits).SetInt64(2*j + 1)
		tLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Quo(powLo, d)
		tHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Quo(powHi, d)
		sumLo.Add(sumLo, tLo)
		sumHi.Add(sumHi, tHi)
		powLo.Mul(powLo, z2Lo)
		powHi.Mul(powHi, z2Hi)
	}
	// Geometric tail upper bound: powHi / ((2*terms+1) * (1 - zHi^2)).
	oneF := new(big.Float).SetPrec(highPrecBits).SetInt64(1)
	oneMinusZ2Lo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Sub(oneF, z2Hi)
	tailDenLo := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToNegativeInf).Mul(
		new(big.Float).SetPrec(highPrecBits).SetInt64(2*terms+1),
		oneMinusZ2Lo,
	)
	tailHi := new(big.Float).SetPrec(highPrecBits).SetMode(big.ToPositiveInf).Quo(powHi, tailDenLo)
	sumHi.Add(sumHi, tailHi)

	twoF := new(big.Float).SetPrec(highPrecBits).SetInt64(2)
	sumLo.Mul(sumLo, twoF)
	sumHi.Mul(sumHi, twoF)
	return sumLo, sumHi
}

func gcdInt64(a, b int64) int64 {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	for b != 0 {
		a, b = b, a%b
	}
	if a == 0 {
		return 1
	}
	return a
}
