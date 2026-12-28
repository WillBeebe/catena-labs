package stats

import (
	"fmt"
	"math/big"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// ContrastSpec defines one predeclared contrast in a family evaluation.
type ContrastSpec struct {
	ContrastID   string
	Observations []PairedObservation
}

// ContrastConfig holds statistical decision thresholds for a contrast family.
type ContrastConfig struct {
	Paired    PairedOptions
	Bootstrap BootstrapConfig
	AlphaNum  int64 // default DefaultAlphaNum (1)
	AlphaDen  int64 // default DefaultAlphaDen (20)
}

// ContrastDecision bundles paired counts, exact McNemar p-value, deterministic
// bootstrap CI, Holm multiplicity adjustment, and an abstaining recommendation.
// Recommendation strictly uses the wire closed vocabulary (wire.HoldSynthetic,
// wire.RecommendHold, wire.RecommendCollectMore, wire.RecommendCandidateForReview);
// Outcome records the finer-grained hold reason code (OutcomeHold*).
// HasWinner is strictly false for fixture, non-controlled, mixed-origin, sparse,
// tied, direction-disagreeing, CI-straddling-zero, or Holm-non-significant contrasts.
type ContrastDecision struct {
	ContrastID     string          `json:"contrast_id"`
	Counts         PairedCounts    `json:"counts"`
	McNemar        ExactPValue     `json:"mcnemar"`
	Bootstrap      BootstrapResult `json:"bootstrap"`
	Holm           *HolmEntry      `json:"holm,omitempty"`
	Recommendation string          `json:"recommendation"`
	Outcome        string          `json:"outcome"`
	HasWinner      bool            `json:"has_winner"`
	WinnerArm      string          `json:"winner_arm,omitempty"`
	Reasons        []string        `json:"reasons"`
}

// EvaluateContrastFamily evaluates a family of predeclared contrasts together
// with exact Holm-Bonferroni correction at alpha (default 0.05 = 1/20).
func EvaluateContrastFamily(cfg ContrastConfig, specs []ContrastSpec) ([]ContrastDecision, HolmResult, error) {
	alphaNum, alphaDen := cfg.AlphaNum, cfg.AlphaDen
	if alphaNum == 0 && alphaDen == 0 {
		alphaNum, alphaDen = DefaultAlphaNum, DefaultAlphaDen
	}
	if alphaNum <= 0 || alphaDen <= alphaNum {
		return nil, HolmResult{}, fmt.Errorf("%w: alpha %d/%d must lie in (0, 1)", ErrInvalidInput, alphaNum, alphaDen)
	}

	decisions := make([]ContrastDecision, len(specs))
	holmInputs := make([]HolmInput, len(specs))
	for i, sp := range specs {
		if sp.ContrastID == "" {
			return nil, HolmResult{}, fmt.Errorf("%w: empty contrast_id", ErrInvalidInput)
		}
		counts, err := SummarizePaired(sp.Observations, cfg.Paired)
		if err != nil {
			return nil, HolmResult{}, fmt.Errorf("contrast %q paired: %w", sp.ContrastID, err)
		}
		mcn, err := ExactMcNemar(counts.Wins, counts.Losses)
		if err != nil {
			return nil, HolmResult{}, fmt.Errorf("contrast %q mcnemar: %w", sp.ContrastID, err)
		}
		boot, err := BootstrapPaired(counts.Roots, cfg.Bootstrap)
		if err != nil {
			return nil, HolmResult{}, fmt.Errorf("contrast %q bootstrap: %w", sp.ContrastID, err)
		}
		pNum, okNum := new(big.Int).SetString(mcn.Num, 10)
		pDen, okDen := new(big.Int).SetString(mcn.Den, 10)
		if !okNum || !okDen {
			return nil, HolmResult{}, fmt.Errorf("contrast %q: %w: invalid exact p-value %s/%s", sp.ContrastID, ErrInvalidInput, mcn.Num, mcn.Den)
		}
		holmInputs[i] = HolmInput{ID: sp.ContrastID, PNum: pNum, PDen: pDen}
		decisions[i] = ContrastDecision{
			ContrastID: sp.ContrastID,
			Counts:     counts,
			McNemar:    mcn,
			Bootstrap:  boot,
		}
	}

	holmRes, err := AdjustHolm(holmInputs, alphaNum, alphaDen)
	if err != nil {
		return nil, HolmResult{}, err
	}
	holmByID := make(map[string]HolmEntry, len(holmRes.Entries))
	for _, e := range holmRes.Entries {
		holmByID[e.ID] = e
	}

	for i := range decisions {
		d := &decisions[i]
		he := holmByID[d.ContrastID]
		heCopy := he
		d.Holm = &heCopy
		reasons := make([]string, 0)

		switch {
		case d.Counts.HasSynthetic:
			d.Recommendation = wire.HoldSynthetic
			d.Outcome = OutcomeHoldSynthetic
			reasons = append(reasons, "fixture evidence cannot authorize promotion")
		case d.Counts.MixedOrigins || !isAllControlled(d.Counts.Origins):
			d.Recommendation = wire.RecommendHold
			d.Outcome = OutcomeHoldUncontrolled
			reasons = append(reasons, fmt.Sprintf("non-controlled or mixed origins: %v", d.Counts.Origins))
		case d.Bootstrap.Insufficient || d.Counts.ScoredRoots == 0:
			d.Recommendation = wire.RecommendCollectMore
			d.Outcome = OutcomeHoldSparse
			reasons = append(reasons, fmt.Sprintf("insufficient independent roots: scored=%d", d.Counts.ScoredRoots))
		case d.Counts.Discordant == 0 || d.Bootstrap.StraddlesZero || d.Bootstrap.PointEffectBP == nil || *d.Bootstrap.PointEffectBP == 0 || d.Bootstrap.CILowBP == nil || d.Bootstrap.CIHighBP == nil:
			d.Recommendation = wire.RecommendHold
			d.Outcome = OutcomeHoldTied
			reasons = append(reasons, fmt.Sprintf("tied or CI straddles zero (discordant=%d)", d.Counts.Discordant))
		case (*d.Bootstrap.PointEffectBP > 0 && (*d.Bootstrap.CILowBP <= 0 || d.Counts.Wins <= d.Counts.Losses)) ||
			(*d.Bootstrap.PointEffectBP < 0 && (*d.Bootstrap.CIHighBP >= 0 || d.Counts.Losses <= d.Counts.Wins)):
			d.Recommendation = wire.RecommendHold
			d.Outcome = OutcomeHoldTied
			reasons = append(reasons, fmt.Sprintf("paired direction disagrees with bootstrap effect (point_bp=%d, wins=%d, losses=%d)", *d.Bootstrap.PointEffectBP, d.Counts.Wins, d.Counts.Losses))
		case !he.Rejected:
			d.Recommendation = wire.RecommendHold
			d.Outcome = OutcomeHoldMultiplicity
			reasons = append(reasons, fmt.Sprintf("Holm-Bonferroni adjusted p=%s exceeds alpha=%s", he.AdjustedPDecimal, holmRes.AlphaDecimal))
		default:
			d.Recommendation = wire.RecommendCandidateForReview
			d.Outcome = OutcomeCandidateForReview
			d.HasWinner = true
			if *d.Bootstrap.PointEffectBP > 0 {
				d.WinnerArm = "treatment"
			} else {
				d.WinnerArm = "baseline"
			}
			reasons = append(reasons, fmt.Sprintf("controlled paired evidence survived Holm at alpha=%s (roots=%d, wins=%d, losses=%d)",
				holmRes.AlphaDecimal, d.Counts.ScoredRoots, d.Counts.Wins, d.Counts.Losses))
		}
		d.Reasons = reasons
	}

	slices.SortFunc(decisions, func(a, b ContrastDecision) int {
		if a.ContrastID < b.ContrastID {
			return -1
		}
		if a.ContrastID > b.ContrastID {
			return 1
		}
		return 0
	})
	return decisions, holmRes, nil
}

func isAllControlled(origins []string) bool {
	if len(origins) == 0 {
		return false
	}
	for _, o := range origins {
		if o != wire.OriginControlled {
			return false
		}
	}
	return true
}
