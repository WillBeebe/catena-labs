package stats

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"
)

// HolmInput represents one predeclared hypothesis p-value as an exact fraction PNum/PDen.
type HolmInput struct {
	ID   string
	PNum *big.Int
	PDen *big.Int
}

// HolmEntry is the deterministic Holm-Bonferroni adjusted result for one hypothesis.
type HolmEntry struct {
	ID               string `json:"id"`
	Rank             int    `json:"rank"`
	RawPScaled1e8    int64  `json:"raw_p_scaled_1e8"`
	RawPDecimal      string `json:"raw_p_decimal"`
	AdjustedPScaled  int64  `json:"adjusted_p_scaled_1e8"`
	AdjustedPDecimal string `json:"adjusted_p_decimal"`
	Rejected         bool   `json:"rejected"`
}

// HolmResult holds the full exact Holm-Bonferroni step-down adjustment at alpha.
type HolmResult struct {
	AlphaNum      int64       `json:"alpha_num"`
	AlphaDen      int64       `json:"alpha_den"`
	AlphaDecimal  string      `json:"alpha_decimal"`
	Count         int         `json:"count"`
	RejectedCount int         `json:"rejected_count"`
	Entries       []HolmEntry `json:"entries"`
}

// ScaledPInput is a convenience input using probabilities scaled by ProbScale (10^8).
type ScaledPInput struct {
	ID         string
	PScaled1e8 int64
}

// AdjustHolmScaled runs exact Holm-Bonferroni on ProbScale-scaled p-values.
func AdjustHolmScaled(inputs []ScaledPInput, alphaNum, alphaDen int64) (HolmResult, error) {
	exact := make([]HolmInput, len(inputs))
	den := big.NewInt(ProbScale)
	for i, in := range inputs {
		exact[i] = HolmInput{
			ID:   in.ID,
			PNum: big.NewInt(in.PScaled1e8),
			PDen: new(big.Int).Set(den),
		}
	}
	return AdjustHolm(exact, alphaNum, alphaDen)
}

// AdjustHolm performs exact rational Holm-Bonferroni step-down multiplicity
// correction at exact threshold alpha = alphaNum/alphaDen (e.g. 1/20 = 0.05).
// Input ordering does not affect ranks, adjusted p-values, or rejections; ties
// break deterministically by ascending ID. Output entries are sorted by ID.
func AdjustHolm(inputs []HolmInput, alphaNum, alphaDen int64) (HolmResult, error) {
	if alphaNum <= 0 || alphaDen <= alphaNum {
		return HolmResult{}, fmt.Errorf("%w: alpha %d/%d must lie in (0, 1)", ErrInvalidInput, alphaNum, alphaDen)
	}
	if len(inputs) == 0 {
		return HolmResult{
			AlphaNum:     alphaNum,
			AlphaDen:     alphaDen,
			AlphaDecimal: FormatScaled(ceilRatScaled(big.NewRat(alphaNum, alphaDen))),
			Entries:      []HolmEntry{},
		}, nil
	}

	type item struct {
		id string
		p  *big.Rat
	}
	seen := make(map[string]bool, len(inputs))
	items := make([]item, 0, len(inputs))
	one := big.NewRat(1, 1)
	for _, in := range inputs {
		if in.ID == "" {
			return HolmResult{}, fmt.Errorf("%w: empty hypothesis id", ErrInvalidInput)
		}
		if seen[in.ID] {
			return HolmResult{}, fmt.Errorf("%w: duplicate hypothesis id %q", ErrInvalidInput, in.ID)
		}
		if in.PNum == nil || in.PDen == nil || in.PDen.Sign() <= 0 || in.PNum.Sign() < 0 || in.PNum.Cmp(in.PDen) > 0 {
			return HolmResult{}, fmt.Errorf("%w: hypothesis %q p-value out of [0,1]", ErrInvalidInput, in.ID)
		}
		seen[in.ID] = true
		r := new(big.Rat).SetFrac(in.PNum, in.PDen)
		if r.Cmp(one) > 0 {
			r.Set(one)
		}
		items = append(items, item{id: in.ID, p: r})
	}

	slices.SortFunc(items, func(a, b item) int {
		if c := a.p.Cmp(b.p); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})

	alpha := big.NewRat(alphaNum, alphaDen)
	m := len(items)
	runningMax := new(big.Rat)
	stillRejecting := true
	rejectedCount := 0
	entries := make([]HolmEntry, m)

	for k, it := range items {
		mult := big.NewRat(int64(m-k), 1)
		adj := new(big.Rat).Mul(it.p, mult)
		if adj.Cmp(one) > 0 {
			adj.Set(one)
		}
		if k > 0 && adj.Cmp(runningMax) < 0 {
			adj.Set(runningMax)
		} else {
			runningMax.Set(adj)
		}

		rejected := false
		if stillRejecting {
			if adj.Cmp(alpha) <= 0 {
				rejected = true
				rejectedCount++
			} else {
				stillRejecting = false
			}
		}

		rawS := ceilRatScaled(it.p)
		adjS := ceilRatScaled(adj)
		entries[k] = HolmEntry{
			ID:               it.id,
			Rank:             k + 1,
			RawPScaled1e8:    rawS,
			RawPDecimal:      FormatScaled(rawS),
			AdjustedPScaled:  adjS,
			AdjustedPDecimal: FormatScaled(adjS),
			Rejected:         rejected,
		}
	}

	slices.SortFunc(entries, func(a, b HolmEntry) int {
		return cmp.Compare(a.ID, b.ID)
	})

	return HolmResult{
		AlphaNum:      alphaNum,
		AlphaDen:      alphaDen,
		AlphaDecimal:  FormatScaled(ceilRatScaled(alpha)),
		Count:         m,
		RejectedCount: rejectedCount,
		Entries:       entries,
	}, nil
}

// ceilRatScaled computes ceil(ProbScale * r) clamped to [0, ProbScale].
func ceilRatScaled(r *big.Rat) int64 {
	if r.Sign() <= 0 {
		return 0
	}
	num := new(big.Int).Mul(r.Num(), big.NewInt(ProbScale))
	den := r.Denom()
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() || q.Int64() > ProbScale {
		return ProbScale
	}
	return q.Int64()
}
