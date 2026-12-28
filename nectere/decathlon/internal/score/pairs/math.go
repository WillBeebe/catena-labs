package pairs

import (
	"fmt"
	"math"
	"math/big"
)

// CheckedAddInt64 returns a + b or ErrOverflow if the result wraps int64.
func CheckedAddInt64(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, fmt.Errorf("%w: %d + %d", ErrOverflow, a, b)
	}
	return a + b, nil
}

// CheckedSubInt64 returns a - b or ErrOverflow if the result wraps int64.
func CheckedSubInt64(a, b int64) (int64, error) {
	if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) {
		return 0, fmt.Errorf("%w: %d - %d", ErrOverflow, a, b)
	}
	return a - b, nil
}

// CheckedMulInt64 returns a * b or ErrOverflow if the result wraps int64.
func CheckedMulInt64(a, b int64) (int64, error) {
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a == math.MinInt64 && b == -1 || b == math.MinInt64 && a == -1 {
		return 0, fmt.Errorf("%w: %d * %d", ErrOverflow, a, b)
	}
	prod := a * b
	if prod/a != b {
		return 0, fmt.Errorf("%w: %d * %d", ErrOverflow, a, b)
	}
	return prod, nil
}

// ToExactRatio converts a non-nil reduced big.Rat into its base-10 string form.
func ToExactRatio(r *big.Rat) ExactRatio {
	if r == nil {
		return ExactRatio{Num: "0", Den: "1"}
	}
	return ExactRatio{
		Num: r.Num().String(),
		Den: r.Denom().String(),
	}
}

// RatRoundHalfAway rounds r to the nearest int64 with exact half-integers
// rounded away from zero. This operation is strictly antisymmetric:
// RatRoundHalfAway(-r) == -RatRoundHalfAway(r).
func RatRoundHalfAway(r *big.Rat) (int64, error) {
	if r == nil {
		return 0, fmt.Errorf("%w: nil rational", ErrOverflow)
	}
	sign := r.Sign()
	if sign == 0 {
		return 0, nil
	}
	absNum := new(big.Int).Abs(r.Num())
	den := r.Denom()
	q, rem := new(big.Int).QuoRem(absNum, den, new(big.Int))
	// Round up iff 2*rem >= den.
	twiceRem := new(big.Int).Lsh(rem, 1)
	if twiceRem.Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if sign < 0 {
		q.Neg(q)
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("%w: rational %s outside int64", ErrOverflow, r.RatString())
	}
	return q.Int64(), nil
}

// RatFloor returns the largest int64 <= r (rounding toward negative infinity).
func RatFloor(r *big.Rat) (int64, error) {
	if r == nil {
		return 0, fmt.Errorf("%w: nil rational", ErrOverflow)
	}
	q, rem := new(big.Int).QuoRem(new(big.Int).Set(r.Num()), r.Denom(), new(big.Int))
	if rem.Sign() < 0 {
		q.Sub(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("%w: floor(%s) outside int64", ErrOverflow, r.RatString())
	}
	return q.Int64(), nil
}

// RatCeil returns the smallest int64 >= r (rounding toward positive infinity).
func RatCeil(r *big.Rat) (int64, error) {
	if r == nil {
		return 0, fmt.Errorf("%w: nil rational", ErrOverflow)
	}
	q, rem := new(big.Int).QuoRem(new(big.Int).Set(r.Num()), r.Denom(), new(big.Int))
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("%w: ceil(%s) outside int64", ErrOverflow, r.RatString())
	}
	return q.Int64(), nil
}

func signToOutcome(sign int) string {
	switch {
	case sign > 0:
		return OutcomeWin
	case sign < 0:
		return OutcomeLoss
	default:
		return OutcomeTie
	}
}
