// Package pairs implements deterministic matched-root paired comparison
// aggregation for the offline Catena Model Decathlon evaluation lab (D11).
//
// Matching is performed strictly on canonical wire.Slot pair keys
// (protocol, family, variant, condition, packet digest, and replicate),
// additionally checking matching budget (limit_id), tools digest, and—when
// configured for fixed-artifact reviewer comparisons—stage input digest.
// Repeats, variants, and conditions within a root family are averaged first
// using exact rational arithmetic (math/big.Rat) so repeated seeds never earn
// independent credit; scored root families are then macro-averaged equally
// overall and by domain, tier, and domain/tier.
//
// Zero floating-point fields appear in any DTO, all int64 operations are
// overflow-checked, and this package contains no init() functions, network
// code, or provider-specific logic.
package pairs

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// KindMatchedPairs identifies the canonical v1 matched-pairs summary record.
	KindMatchedPairs = "decathlon/matched_pairs/v1"

	// DirectionHigherIsBetter treats positive (treatment - baseline) as a win.
	DirectionHigherIsBetter = "higher_is_better"
	// DirectionLowerIsBetter treats positive (baseline - treatment) as a win.
	DirectionLowerIsBetter = "lower_is_better"

	// MetricScoreBP compares Grade.ScoreBP in basis points [0, 10000].
	MetricScoreBP = "score_bp"
	// MetricPassBP compares binary pass status mapped to {0, 10000} bp.
	MetricPassBP = "pass_bp"

	// Pair/family comparison outcomes (derived from exact unrounded sign).
	OutcomeWin     = "win"
	OutcomeTie     = "tie"
	OutcomeLoss    = "loss"
	OutcomeMissing = "missing"

	// Reason codes for excluded pairs and sibling controls.
	ExcludeMissingTreatment   = "missing_treatment"
	ExcludeMissingBaseline    = "missing_baseline"
	ExcludeTreatmentUnscored  = "treatment_unscored"
	ExcludeBaselineUnscored   = "baseline_unscored"
	ExcludeBothUnscored       = "both_unscored"
	ExcludeStageInputMismatch = "stage_input_mismatch"
	ExcludeLimitMismatch      = "limit_mismatch"
	ExcludeToolsMismatch      = "tools_mismatch"
	ExcludeSiblingControl     = "sibling_control"
)

// Sentinel errors returned by Match and checked arithmetic helpers.
var (
	ErrInvalidContrast    = errors.New("pairs: invalid contrast")
	ErrInvalidObservation = errors.New("pairs: invalid observation")
	ErrDuplicateSlot      = errors.New("pairs: duplicate slot_id")
	ErrMixedProtocol      = errors.New("pairs: mixed protocol_sha across observations")
	ErrMixedOrigin        = errors.New("pairs: mixed origin cohort across observations")
	ErrConflictingMeta    = errors.New("pairs: conflicting family metadata")
	ErrOverflow           = errors.New("pairs: integer overflow")
)

// ExactRatio encodes a reduced signed rational number Num/Den (Den > 0) as
// base-10 integer strings, preserving full exactness with zero JSON floats.
type ExactRatio struct {
	Num string `json:"num"`
	Den string `json:"den"`
}

// Contrast declares one predeclared pairwise arm comparison.
type Contrast struct {
	ID                     string `json:"id"`
	TreatmentArm           string `json:"treatment_arm"`
	BaselineArm            string `json:"baseline_arm"`
	Stage                  string `json:"stage"`
	Direction              string `json:"direction"`
	Metric                 string `json:"metric"`
	RequireStageInputMatch bool   `json:"require_stage_input_match"`
}

// Validate checks all Contrast invariants against closed vocabularies.
func (c Contrast) Validate() error {
	if err := wire.ValidateID(c.ID); err != nil {
		return fmt.Errorf("%w: id: %v", ErrInvalidContrast, err)
	}
	if err := wire.ValidateID(c.TreatmentArm); err != nil {
		return fmt.Errorf("%w: treatment_arm: %v", ErrInvalidContrast, err)
	}
	if err := wire.ValidateID(c.BaselineArm); err != nil {
		return fmt.Errorf("%w: baseline_arm: %v", ErrInvalidContrast, err)
	}
	if c.TreatmentArm == c.BaselineArm {
		return fmt.Errorf("%w: treatment_arm %q must differ from baseline_arm", ErrInvalidContrast, c.TreatmentArm)
	}
	if err := wire.ValidateEnum("contrast.stage", c.Stage, wire.ValidStages()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContrast, err)
	}
	if err := wire.ValidateEnum("contrast.direction", c.Direction, []string{DirectionHigherIsBetter, DirectionLowerIsBetter}); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContrast, err)
	}
	if err := wire.ValidateEnum("contrast.metric", c.Metric, []string{MetricScoreBP, MetricPassBP}); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContrast, err)
	}
	return nil
}

// Observation binds one final wire.Slot disposition with its cohort metadata,
// termination/stability facts, optional blinded wire.Grade, and tools digest.
// Each SlotID may appear at most once (retries collapse to one final disposition
// prior to calling Match).
type Observation struct {
	Slot             wire.Slot   `json:"slot"`
	Domain           string      `json:"domain"`
	Tier             string      `json:"tier"`
	Origin           string      `json:"origin"`
	ToolsSHA         string      `json:"tools_sha"`
	AttemptNo        int64       `json:"attempt_no"`
	Termination      string      `json:"termination"`
	Mixed            bool        `json:"mixed"`
	IsSiblingControl bool        `json:"is_sibling_control"`
	Grade            *wire.Grade `json:"grade"`
}

// Validate checks structural and closed-vocabulary invariants on Observation.
func (o Observation) Validate() error {
	if err := o.Slot.Validate(); err != nil {
		return fmt.Errorf("%w: slot: %v", ErrInvalidObservation, err)
	}
	if err := wire.ValidateEnum("observation.domain", o.Domain, wire.ValidDomains()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidObservation, err)
	}
	if err := wire.ValidateEnum("observation.tier", o.Tier, wire.ValidTiers()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidObservation, err)
	}
	if err := wire.ValidateEnum("observation.origin", o.Origin, wire.ValidOrigins()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidObservation, err)
	}
	if o.ToolsSHA != "" {
		if err := wire.ValidateSHA256(o.ToolsSHA); err != nil {
			return fmt.Errorf("%w: tools_sha: %v", ErrInvalidObservation, err)
		}
	}
	if o.AttemptNo < 1 {
		return fmt.Errorf("%w: attempt_no %d must be >= 1", ErrInvalidObservation, o.AttemptNo)
	}
	if err := wire.ValidateEnum("observation.termination", o.Termination, wire.ValidTerminations()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidObservation, err)
	}
	if o.Grade != nil {
		if err := o.Grade.Validate(); err != nil {
			return fmt.Errorf("%w: grade: %v", ErrInvalidObservation, err)
		}
		// Enforce I05 fatal-first consistency: non-empty HardFailIDs must carry
		// explicit ScoreBP=0 and Passed=false (for both held and non-held grades).
		if len(o.Grade.HardFailIDs) > 0 {
			if o.Grade.ScoreBP == nil || o.Grade.Passed == nil {
				return fmt.Errorf("%w: grade with hard_fail_ids %v requires non-nil score_bp=0 and passed=false",
					ErrInvalidObservation, o.Grade.HardFailIDs)
			}
			if *o.Grade.ScoreBP != 0 || *o.Grade.Passed {
				return fmt.Errorf("%w: grade with hard_fail_ids %v must have score_bp=0 and passed=false (got score_bp=%d, passed=%t)",
					ErrInvalidObservation, o.Grade.HardFailIDs, *o.Grade.ScoreBP, *o.Grade.Passed)
			}
		}
		// Per BUILDER-CONTRACT §6, invalid_response and subject_timeout are
		// included as 0 and fail when scored; reject contradictory non-zero/pass or held grades.
		if (o.Termination == wire.TermInvalidResponse || o.Termination == wire.TermSubjectTimeout) && !o.Mixed {
			if o.Grade.Adjudication == wire.AdjudicationHold {
				return fmt.Errorf("%w: termination %q cannot carry adjudication %q", ErrInvalidObservation, o.Termination, wire.AdjudicationHold)
			}
			if o.Grade.ScoreBP != nil && *o.Grade.ScoreBP != 0 {
				return fmt.Errorf("%w: termination %q cannot carry non-zero score_bp %d", ErrInvalidObservation, o.Termination, *o.Grade.ScoreBP)
			}
			if o.Grade.Passed != nil && *o.Grade.Passed {
				return fmt.Errorf("%w: termination %q cannot carry passed=true", ErrInvalidObservation, o.Termination)
			}
		}
	}
	return nil
}

// MatchedPair records one paired, scorable (treatment, baseline) comparison
// sharing protocol, family, variant, condition, packet digest, replicate,
// limit, tools digest, and (when required) stage input digest.
type MatchedPair struct {
	PairKey               string `json:"pair_key"`
	FamilyID              string `json:"family_id"`
	CaseID                string `json:"case_id"`
	VariantID             string `json:"variant_id"`
	Condition             string `json:"condition"`
	Domain                string `json:"domain"`
	Tier                  string `json:"tier"`
	Replicate             int64  `json:"replicate"`
	Stage                 string `json:"stage"`
	PacketSHA             string `json:"packet_sha"`
	StageInputSHA         string `json:"stage_input_sha"`
	BaselineStageInputSHA string `json:"baseline_stage_input_sha"`
	LimitID               string `json:"limit_id"`
	ToolsSHA              string `json:"tools_sha"`
	TreatmentSlotID       string `json:"treatment_slot_id"`
	BaselineSlotID        string `json:"baseline_slot_id"`
	TreatmentValueBP      int64  `json:"treatment_value_bp"`
	BaselineValueBP       int64  `json:"baseline_value_bp"`
	DeltaBP               int64  `json:"delta_bp"`
	Outcome               string `json:"outcome"`
	TreatmentPassed       bool   `json:"treatment_passed"`
	BaselinePassed        bool   `json:"baseline_passed"`
	PassDeltaBP           int64  `json:"pass_delta_bp"`
	PassOutcome           string `json:"pass_outcome"`
}

// ExcludedPair records one pair key that could not enter the matched denominator
// together with its deterministic exclusion reason and underlying terminations.
// Every ExcludedPair—including completed attempts held under AdjudicationHold
// with or without HardFailIDs—receives symmetric [-10000, +10000] bp Manski
// sensitivity bounds rather than a point-clamped delta, preserving exact
// arm-swap and direction-reversal antisymmetry (distinct from confirmed scored
// hard failures, which enter MatchedPairs directly at their observed delta).
type ExcludedPair struct {
	PairKey              string `json:"pair_key"`
	FamilyID             string `json:"family_id"`
	VariantID            string `json:"variant_id"`
	Condition            string `json:"condition"`
	Domain               string `json:"domain"`
	Tier                 string `json:"tier"`
	Replicate            int64  `json:"replicate"`
	Reason               string `json:"reason"`
	TreatmentSlotID      string `json:"treatment_slot_id"`
	BaselineSlotID       string `json:"baseline_slot_id"`
	TreatmentTermination string `json:"treatment_termination"`
	BaselineTermination  string `json:"baseline_termination"`
}

// FamilySummary averages all matched pairs within one root family so repeated
// seeds, variants, and conditions receive exactly one root-family weight in
// macro-averages. Outcome is computed strictly from the exact unrounded sign
// of ExactMeanDeltaBP.
//
// WorstCaseDeltaBP and BestCaseDeltaBP apply symmetric [-10000, +10000] bp
// Manski bounds to every ExcludedCount pair (including AdjudicationHold pairs
// with HardFailIDs), whereas confirmed non-held hard failures are scored in
// MatchedCount at their exact observed paired delta.
type FamilySummary struct {
	FamilyID             string      `json:"family_id"`
	Domain               string      `json:"domain"`
	Tier                 string      `json:"tier"`
	MatchedCount         int64       `json:"matched_count"`
	ExcludedCount        int64       `json:"excluded_count"`
	Replicates           []int64     `json:"replicates"`
	Conditions           []string    `json:"conditions"`
	Variants             []string    `json:"variants"`
	PairWins             int64       `json:"pair_wins"`
	PairTies             int64       `json:"pair_ties"`
	PairLosses           int64       `json:"pair_losses"`
	Scored               bool        `json:"scored"`
	MeanDeltaBP          *int64      `json:"mean_delta_bp"`
	ExactMeanDeltaBP     *ExactRatio `json:"exact_mean_delta_bp"`
	MeanTreatmentBP      *int64      `json:"mean_treatment_bp"`
	MeanBaselineBP       *int64      `json:"mean_baseline_bp"`
	MeanPassDeltaBP      *int64      `json:"mean_pass_delta_bp"`
	ExactMeanPassDeltaBP *ExactRatio `json:"exact_mean_pass_delta_bp"`
	Outcome              string      `json:"outcome"`
	PassOutcome          string      `json:"pass_outcome"`
	WorstCaseDeltaBP     int64       `json:"worst_case_delta_bp"`
	BestCaseDeltaBP      int64       `json:"best_case_delta_bp"`
}

// StratumSummary reports unweighted family-level macro-averages and
// sensitivity bounds for one reporting slice (overall, domain, tier, or
// domain/tier). Denominator is strictly the count of scored root families
// (Wins + Ties + Losses == Denominator), distinct from MatchedPairs.
//
// WorstCaseMacroDeltaBP and BestCaseMacroDeltaBP propagate each family's
// symmetric [-10000, +10000] bp Manski bounds across all TotalFamilies, keeping
// excluded/held pair uncertainty symmetric under arm-swap and direction reversal.
type StratumSummary struct {
	Key                   string      `json:"key"`
	Domain                string      `json:"domain"`
	Tier                  string      `json:"tier"`
	TotalFamilies         int64       `json:"total_families"`
	Denominator           int64       `json:"denominator"`
	MissingFamilies       int64       `json:"missing_families"`
	MatchedPairs          int64       `json:"matched_pairs"`
	MissingPairs          int64       `json:"missing_pairs"`
	MissingTreatmentOnly  int64       `json:"missing_treatment_only"`
	MissingBaselineOnly   int64       `json:"missing_baseline_only"`
	UnbalancedExclusions  bool        `json:"unbalanced_exclusions"`
	Wins                  int64       `json:"wins"`
	Ties                  int64       `json:"ties"`
	Losses                int64       `json:"losses"`
	PairWins              int64       `json:"pair_wins"`
	PairTies              int64       `json:"pair_ties"`
	PairLosses            int64       `json:"pair_losses"`
	MacroDeltaBP          *int64      `json:"macro_delta_bp"`
	ExactMacroDeltaBP     *ExactRatio `json:"exact_macro_delta_bp"`
	MacroPassDeltaBP      *int64      `json:"macro_pass_delta_bp"`
	ExactMacroPassDeltaBP *ExactRatio `json:"exact_macro_pass_delta_bp"`
	WorstCaseMacroDeltaBP *int64      `json:"worst_case_macro_delta_bp"`
	BestCaseMacroDeltaBP  *int64      `json:"best_case_macro_delta_bp"`
}

// Result is the complete canonical output of Match for a single Contrast and
// single (ProtocolSHA, Origin) cohort.
type Result struct {
	Kind                    string           `json:"kind"`
	ProtocolSHA             string           `json:"protocol_sha"`
	Origin                  string           `json:"origin"`
	Contrast                Contrast         `json:"contrast"`
	Overall                 StratumSummary   `json:"overall"`
	ByDomain                []StratumSummary `json:"by_domain"`
	ByTier                  []StratumSummary `json:"by_tier"`
	ByDomainTier            []StratumSummary `json:"by_domain_tier"`
	Families                []FamilySummary  `json:"families"`
	Pairs                   []MatchedPair    `json:"pairs"`
	Excluded                []ExcludedPair   `json:"excluded"`
	SiblingControlsExcluded int64            `json:"sibling_controls_excluded"`
	ExclusionCounts         map[string]int64 `json:"exclusion_counts"`
}

// CanonicalDigest computes the canonical SHA-256 hex digest of Result.
func (r Result) CanonicalDigest() (string, error) {
	return wire.CanonicalSHA256(r)
}

// Validate checks internal structural invariants on Result (used by wire.CanonicalMarshal).
func (r Result) Validate() error {
	if r.Kind != KindMatchedPairs {
		return fmt.Errorf("pairs: result kind %q != %q", r.Kind, KindMatchedPairs)
	}
	if err := r.Contrast.Validate(); err != nil {
		return err
	}
	if r.ProtocolSHA != "" || r.Overall.TotalFamilies > 0 || r.SiblingControlsExcluded > 0 {
		if err := wire.ValidateSHA256(r.ProtocolSHA); err != nil {
			return fmt.Errorf("pairs: result protocol_sha: %w", err)
		}
		if err := wire.ValidateEnum("result.origin", r.Origin, wire.ValidOrigins()); err != nil {
			return err
		}
	}
	if r.ByDomain == nil || r.ByTier == nil || r.ByDomainTier == nil || r.Families == nil || r.Pairs == nil || r.Excluded == nil || r.ExclusionCounts == nil {
		return errors.New("pairs: result slices and maps must be non-null")
	}
	if err := validateStratum(r.Overall); err != nil {
		return fmt.Errorf("pairs: overall: %w", err)
	}
	for i, ss := range r.ByDomain {
		if err := validateStratum(ss); err != nil {
			return fmt.Errorf("pairs: by_domain[%d]: %w", i, err)
		}
	}
	for i, ss := range r.ByTier {
		if err := validateStratum(ss); err != nil {
			return fmt.Errorf("pairs: by_tier[%d]: %w", i, err)
		}
	}
	for i, ss := range r.ByDomainTier {
		if err := validateStratum(ss); err != nil {
			return fmt.Errorf("pairs: by_domain_tier[%d]: %w", i, err)
		}
	}
	for i, fs := range r.Families {
		if fs.Replicates == nil || fs.Conditions == nil || fs.Variants == nil {
			return fmt.Errorf("pairs: families[%d] slices must be non-null", i)
		}
		if fs.WorstCaseDeltaBP > fs.BestCaseDeltaBP {
			return fmt.Errorf("pairs: families[%d] worst_case > best_case", i)
		}
	}
	return nil
}

func validateStratum(ss StratumSummary) error {
	if ss.TotalFamilies < 0 || ss.Denominator < 0 || ss.MissingFamilies < 0 ||
		ss.MatchedPairs < 0 || ss.MissingPairs < 0 ||
		ss.Wins < 0 || ss.Ties < 0 || ss.Losses < 0 ||
		ss.PairWins < 0 || ss.PairTies < 0 || ss.PairLosses < 0 {
		return errors.New("negative count")
	}
	wt, err := CheckedAddInt64(ss.Wins, ss.Ties)
	if err != nil {
		return err
	}
	wtl, err := CheckedAddInt64(wt, ss.Losses)
	if err != nil {
		return err
	}
	if wtl != ss.Denominator {
		return errors.New("wins+ties+losses != denominator")
	}
	tot, err := CheckedAddInt64(ss.Denominator, ss.MissingFamilies)
	if err != nil {
		return err
	}
	if tot != ss.TotalFamilies {
		return errors.New("denominator+missing_families != total_families")
	}
	pwt, err := CheckedAddInt64(ss.PairWins, ss.PairTies)
	if err != nil {
		return err
	}
	pwtl, err := CheckedAddInt64(pwt, ss.PairLosses)
	if err != nil {
		return err
	}
	if pwtl != ss.MatchedPairs {
		return errors.New("pair W/T/L != matched_pairs")
	}
	if ss.Denominator == 0 && (ss.MacroDeltaBP != nil || ss.ExactMacroDeltaBP != nil) {
		return errors.New("zero denominator requires nil macro delta")
	}
	if ss.TotalFamilies == 0 && (ss.WorstCaseMacroDeltaBP != nil || ss.BestCaseMacroDeltaBP != nil) {
		return errors.New("zero total_families requires nil sensitivity bounds")
	}
	if ss.Denominator > 0 && ss.WorstCaseMacroDeltaBP != nil && ss.BestCaseMacroDeltaBP != nil && ss.MacroDeltaBP != nil {
		if *ss.WorstCaseMacroDeltaBP > *ss.MacroDeltaBP || *ss.MacroDeltaBP > *ss.BestCaseMacroDeltaBP {
			return errors.New("macro delta outside [worst_case, best_case]")
		}
	}
	return nil
}

// familyExact holds unrounded big.Rat values during aggregation so macro-averages
// and sensitivity bounds accumulate zero intermediate rounding drift.
type familyExact struct {
	summary    FamilySummary
	meanDelta  *big.Rat
	meanPass   *big.Rat
	worstDelta *big.Rat
	bestDelta  *big.Rat
}
