// Package analysis implements D15 NeutralAnalysis for the offline Catena Model
// Decathlon evaluation lab.
//
// It composes deterministic, provider-neutral report extensions over the
// accepted internal/report, internal/score/grade, internal/score/pairs,
// internal/score/stats, internal/plan, internal/uxpanel, and internal/policy
// packages without mutating or editing any upstream package or caller input.
//
// All integer arithmetic is overflow-checked (no silent int64 wrap), all
// ratios use exact math/big.Int arithmetic, and zero floating-point types or
// literals appear in any wire DTO. Analysis always holds (never promotes) on
// synthetic fixture origin, non-controlled origin, zero coverage, hidden
// mixture, asymmetric exclusions, integrity breaches, or unverified replay.
//
// This package uses only the Go standard library and frozen/accepted internal
// Decathlon packages, with zero init(), zero network/os/exec imports, and zero
// real provider or model identifiers.
package analysis

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Sentinel errors returned by neutral analysis construction and verification.
var (
	ErrInvalidInput      = errors.New("analysis: invalid input")
	ErrIntegrityMismatch = errors.New("analysis: integrity or digest mismatch")
	ErrMixedProtocol     = errors.New("analysis: mixed protocol_sha across inputs")
	ErrDuplicateID       = errors.New("analysis: duplicate identifier")
	ErrOverflow          = errors.New("analysis: integer arithmetic overflow")
	ErrPrivateLeak       = errors.New("analysis: disallowed path pattern in neutral output")
)

var (
	bigZero      = big.NewInt(0)
	bigBPScale   = big.NewInt(wire.BasisPointsScale)
	disallowedFS = []string{"/Users/", "/home/", "/usr/local/", "C:\\", "D:\\"}
)

// CheckedAddInt64 returns a + b, failing closed on signed int64 overflow or underflow.
func CheckedAddInt64(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, fmt.Errorf("%w: %d + %d", ErrOverflow, a, b)
	}
	return a + b, nil
}

// CheckedAddNonNeg returns a + b, rejecting negative operands and int64 overflow.
func CheckedAddNonNeg(a, b int64, field string) (int64, error) {
	if a < 0 || b < 0 {
		return 0, fmt.Errorf("%w: negative %s (%d, %d)", ErrInvalidInput, field, a, b)
	}
	sum, err := CheckedAddInt64(a, b)
	if err != nil {
		return 0, fmt.Errorf("%w: %s (%d + %d)", ErrOverflow, field, a, b)
	}
	return sum, nil
}

// CheckedSubInt64 returns a - b, failing closed on signed int64 overflow or underflow.
func CheckedSubInt64(a, b int64) (int64, error) {
	if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) {
		return 0, fmt.Errorf("%w: %d - %d", ErrOverflow, a, b)
	}
	return a - b, nil
}

// CheckedMulInt64 returns a * b, failing closed on signed int64 overflow or underflow.
func CheckedMulInt64(a, b int64) (int64, error) {
	prod := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	if !prod.IsInt64() {
		return 0, fmt.Errorf("%w: %d * %d", ErrOverflow, a, b)
	}
	return prod.Int64(), nil
}

// CheckedAbsDiffInt64 returns |a - b| as a non-negative int64, rejecting overflow.
func CheckedAbsDiffInt64(a, b int64) (int64, error) {
	diff, err := CheckedSubInt64(a, b)
	if err != nil {
		return 0, err
	}
	if diff == math.MinInt64 {
		return 0, fmt.Errorf("%w: |%d - %d| exceeds MaxInt64", ErrOverflow, a, b)
	}
	if diff < 0 {
		return -diff, nil
	}
	return diff, nil
}

// RatioBPFloor computes floor(10000 * num / den) using arbitrary-precision math/big.Int.
// It returns (nil, nil) when den == 0 (never coercing 0/0 to 0) and rejects negative
// denominators or results outside int64.
func RatioBPFloor(num, den int64) (*int64, error) {
	if den < 0 {
		return nil, fmt.Errorf("%w: negative ratio denominator %d", ErrInvalidInput, den)
	}
	if den == 0 {
		return nil, nil
	}
	scaled := new(big.Int).Mul(big.NewInt(num), bigBPScale)
	q, rem := new(big.Int).QuoRem(scaled, big.NewInt(den), new(big.Int))
	if rem.Sign() != 0 && scaled.Sign() < 0 {
		q.Sub(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return nil, fmt.Errorf("%w: ratio floor(10000*%d/%d) exceeds int64", ErrOverflow, num, den)
	}
	v := q.Int64()
	return &v, nil
}

// RatiosEqualExact returns true iff numA/denA == numB/denB using exact math/big.Int
// cross-multiplication, avoiding integer-truncation aliasing. Requires denA, denB > 0.
func RatiosEqualExact(numA, denA, numB, denB int64) (bool, error) {
	if denA <= 0 || denB <= 0 {
		return false, fmt.Errorf("%w: denominators must be > 0 (%d, %d)", ErrInvalidInput, denA, denB)
	}
	lhs := new(big.Int).Mul(big.NewInt(numA), big.NewInt(denB))
	rhs := new(big.Int).Mul(big.NewInt(numB), big.NewInt(denA))
	return lhs.Cmp(rhs) == 0, nil
}

// checkNoDisallowedPath scans s for local filesystem path prefixes that must never
// appear in neutral canonical analysis outputs.
func checkNoDisallowedPath(label, s string) error {
	for _, pat := range disallowedFS {
		if strings.Contains(s, pat) {
			return fmt.Errorf("%w: %s contains disallowed path pattern %q", ErrPrivateLeak, label, pat)
		}
	}
	return nil
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func nonNilStringSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func bigCmpNonNegSum(a, b, target int64) bool {
	s := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
	return s.Cmp(bigZero) >= 0 && s.Cmp(big.NewInt(target)) == 0
}
