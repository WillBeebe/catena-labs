package analysis

import (
	"errors"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/plan"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/report"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/pairs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/stats"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/uxpanel"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// KindAnalysis is the canonical v1 record kind for neutral analysis report extensions.
const KindAnalysis = wire.KindPrefix + "neutral_analysis" + wire.KindSuffix

// ZeroEventDenominatorBasisSentOnly documents that ZeroEventIntegrityBound and
// ZeroEventFailureBound condition strictly on dispatched/sent trials (totalSent,
// requiring totalScored == totalSent) and exclude pre-dispatch blocked slots.
const ZeroEventDenominatorBasisSentOnly = "sent_only_excludes_blocked"

// Stable machine-readable hold and diagnostic reason codes emitted in HoldReasons.
// Recommendation itself strictly uses the frozen wire closed vocabulary
// (wire.HoldSynthetic, wire.RecommendHold, wire.RecommendCollectMore,
// wire.RecommendCandidateForReview).
const (
	ReasonSyntheticOrigin          = "synthetic_fixture_origin"
	ReasonNonControlledOrigin      = "non_controlled_origin"
	ReasonZeroCoverage             = "zero_coverage"
	ReasonDomainZeroCoverage       = "domain_zero_coverage"
	ReasonBelowMinCoverage         = "below_min_coverage"
	ReasonHiddenMixture            = "hidden_mixture"
	ReasonMixedOrigins             = "mixed_origins_detected"
	ReasonExplicitMixedParticipant = "explicit_mixed_participant"
	ReasonUnflaggedMixedChain      = "unflagged_mixed_model_chain"
	ReasonIdentityMismatch         = "resolved_ref_chain_mismatch"
	ReasonEmptyIdentityChain       = "empty_identity_chain"
	ReasonArmIdentityMixture       = "arm_identity_mixture"
	ReasonArmEffortMixture         = "arm_effort_mixture"
	ReasonAsymmetricExclusions     = "asymmetric_exclusions"
	ReasonArmExclusionSkew         = "arm_exclusion_skew"
	ReasonDomainExclusionSkew      = "domain_exclusion_skew"
	ReasonUnbalancedPairExclusions = "unbalanced_pair_exclusions"
	ReasonIntegrityBreach          = "integrity_breach_present"
	ReasonRefutedClaims            = "refuted_claims_present"
	ReasonUnverifiedRepro          = "reproducibility_unverified"
	ReasonBlockedOrUnscored        = "blocked_or_unscored_slots_present"
	ReasonZeroVerifiedSuccesses    = "zero_verified_successes"
	ReasonScheduleIncomplete       = "schedule_slots_missing"
	ReasonScheduleUnscheduled      = "unscheduled_slots_present"
	ReasonUXPanelOriginMismatch    = "ux_panel_origin_mismatch"
	ReasonUXPanelZeroCoverage      = "ux_panel_zero_coverage"
	ReasonUXPanelPending           = "ux_panel_pending_adjudication"
	ReasonUXPanelUnscored          = "ux_panel_unscored_pairs"
	ReasonUXMirrorRateUnmet        = "ux_panel_mirror_rate_unmet"
	ReasonUXMirrorInconsistent     = "ux_panel_mirror_inconsistent"
	ReasonUXBehaviorFailed         = "ux_panel_behavior_failed"
	ReasonUXBehaviorUnscored       = "ux_panel_behavior_unscored"
	ReasonUXBehaviorDiscrepancy    = "ux_panel_behavior_visual_discrepancy"
	ReasonContrastZeroCoverage     = "contrast_zero_coverage"
	ReasonContrastSparse           = "contrast_sparse_evidence"
	ReasonContrastTied             = "contrast_tied_or_inconclusive"
	ReasonContrastMultiplicity     = "contrast_multiplicity_not_significant"
	ReasonBelowSampleTarget        = "below_protocol_sample_target"
)

// Config configures conservative hold thresholds and statistical controls for Build.
// Zero values select fail-closed defaults.
type Config struct {
	Stats                  stats.ContrastConfig
	ZeroEventConfidenceBP  int64 // default stats.DefaultConfidenceBP (9500)
	ZeroEventTargetScaled  int64 // default stats.OnePercentScaled (1_000_000 = 1%)
	MinCoverageBP          int64 // optional [0, 10000]; 0 still holds on zero coverage
	MaxExclusionSkewBP     int64 // [0, 10000]; default 0 holds on any asymmetry
	AllowHeterogeneousArms bool  // default false; true permits multiple resolved refs/efforts within one arm
}

// Validate checks Config bounds without mutating the receiver.
func (c Config) Validate() error {
	if c.ZeroEventConfidenceBP != 0 && (c.ZeroEventConfidenceBP <= 0 || c.ZeroEventConfidenceBP >= wire.BasisPointsScale) {
		return fmt.Errorf("%w: zero_event_confidence_bp %d must be in (0, %d)", ErrInvalidInput, c.ZeroEventConfidenceBP, wire.BasisPointsScale)
	}
	if c.ZeroEventTargetScaled != 0 && (c.ZeroEventTargetScaled <= 0 || c.ZeroEventTargetScaled >= stats.ProbScale) {
		return fmt.Errorf("%w: zero_event_target_scaled %d must be in (0, %d)", ErrInvalidInput, c.ZeroEventTargetScaled, stats.ProbScale)
	}
	if c.MinCoverageBP < 0 || c.MinCoverageBP > wire.BasisPointsScale {
		return fmt.Errorf("%w: min_coverage_bp %d must be in [0, %d]", ErrInvalidInput, c.MinCoverageBP, wire.BasisPointsScale)
	}
	if c.MaxExclusionSkewBP < 0 || c.MaxExclusionSkewBP > wire.BasisPointsScale {
		return fmt.Errorf("%w: max_exclusion_skew_bp %d must be in [0, %d]", ErrInvalidInput, c.MaxExclusionSkewBP, wire.BasisPointsScale)
	}
	return nil
}

func (c Config) effectiveZeroEvent() (confBP, targetScaled int64) {
	confBP = c.ZeroEventConfidenceBP
	if confBP == 0 {
		confBP = stats.DefaultConfidenceBP
	}
	targetScaled = c.ZeroEventTargetScaled
	if targetScaled == 0 {
		targetScaled = stats.OnePercentScaled
	}
	return confBP, targetScaled
}

// SlotExtension supplies paired-matching metadata not stored on report.SlotRecord
// (without editing internal/report).
type SlotExtension struct {
	ToolsSHA         string `json:"tools_sha,omitempty"`
	IsSiblingControl bool   `json:"is_sibling_control,omitempty"`
}

// Input bundles sealed report inputs, optional slot extensions, predeclared
// contrasts, optional frozen D13 schedule, optional verified D14 UX panel reports,
// and conservative analysis configuration. Caller inputs are never mutated.
type Input struct {
	ReportInput           report.Input
	ExpectedBaseReportSHA string
	SlotMeta              map[string]SlotExtension
	Contrasts             []pairs.Contrast
	Schedule              *plan.Schedule
	UXPanels              []uxpanel.PanelReport
	Config                Config
}

// CoverageBucket captures checked, reconciled slot counts and exact floor-bp
// coverage rates for one slice (overall, origin, domain, or arm).
type CoverageBucket struct {
	Key              string           `json:"key"`
	Planned          int64            `json:"planned"`
	Blocked          int64            `json:"blocked"`
	Sent             int64            `json:"sent"`
	Stable           int64            `json:"stable"`
	Scored           int64            `json:"scored"`
	Passed           int64            `json:"passed"`
	Failed           int64            `json:"failed"`
	Invalid          int64            `json:"invalid"`
	Mixed            int64            `json:"mixed"`
	Unscored         int64            `json:"unscored"`
	Excluded         int64            `json:"excluded"` // Blocked + Unscored
	Repairs          int64            `json:"repairs"`
	SentRateBP       *int64           `json:"sent_rate_bp"`
	ScoredRateBP     *int64           `json:"scored_rate_bp"`
	PassPerPlannedBP *int64           `json:"pass_per_planned_bp"`
	PassPerScoredBP  *int64           `json:"pass_per_scored_bp"`
	ExclusionRateBP  *int64           `json:"exclusion_rate_bp"`
	ZeroCoverage     bool             `json:"zero_coverage"`
	Exclusions       map[string]int64 `json:"exclusions"`
}

// Validate checks checked-integer algebraic invariants on CoverageBucket.
func (b CoverageBucket) Validate() error {
	for _, f := range []struct {
		name string
		val  int64
	}{
		{"planned", b.Planned}, {"blocked", b.Blocked}, {"sent", b.Sent},
		{"stable", b.Stable}, {"scored", b.Scored}, {"passed", b.Passed},
		{"failed", b.Failed}, {"invalid", b.Invalid}, {"mixed", b.Mixed},
		{"unscored", b.Unscored}, {"excluded", b.Excluded}, {"repairs", b.Repairs},
	} {
		if f.val < 0 {
			return fmt.Errorf("%w: coverage[%q].%s=%d must be >= 0", ErrIntegrityMismatch, b.Key, f.name, f.val)
		}
	}
	if b.Exclusions == nil {
		return fmt.Errorf("%w: coverage[%q].exclusions must be non-null", ErrIntegrityMismatch, b.Key)
	}
	if !bigCmpNonNegSum(b.Blocked, b.Sent, b.Planned) {
		return fmt.Errorf("%w: coverage[%q] planned != blocked + sent", ErrIntegrityMismatch, b.Key)
	}
	if !bigCmpNonNegSum(b.Scored, b.Unscored, b.Sent) {
		return fmt.Errorf("%w: coverage[%q] sent != scored + unscored", ErrIntegrityMismatch, b.Key)
	}
	if !bigCmpNonNegSum(b.Passed, b.Failed, b.Scored) {
		return fmt.Errorf("%w: coverage[%q] scored != passed + failed", ErrIntegrityMismatch, b.Key)
	}
	if !bigCmpNonNegSum(b.Blocked, b.Unscored, b.Excluded) {
		return fmt.Errorf("%w: coverage[%q] excluded != blocked + unscored", ErrIntegrityMismatch, b.Key)
	}
	var exclSum int64
	for reason, n := range b.Exclusions {
		var err error
		exclSum, err = CheckedAddNonNeg(exclSum, n, "exclusions."+reason)
		if err != nil {
			return err
		}
	}
	if exclSum != b.Excluded {
		return fmt.Errorf("%w: coverage[%q] exclusion reason sum %d != excluded %d", ErrIntegrityMismatch, b.Key, exclSum, b.Excluded)
	}
	if b.Invalid > b.Failed {
		return fmt.Errorf("%w: coverage[%q] invalid %d > failed %d", ErrIntegrityMismatch, b.Key, b.Invalid, b.Failed)
	}
	if b.Mixed > b.Unscored {
		return fmt.Errorf("%w: coverage[%q] mixed %d > unscored %d", ErrIntegrityMismatch, b.Key, b.Mixed, b.Unscored)
	}
	return nil
}

// CoverageSummary aggregates reconciled slot coverage overall, by origin, by domain,
// and by arm, optionally reconciled against a frozen D13 plan.Schedule.
type CoverageSummary struct {
	Overall            CoverageBucket   `json:"overall"`
	ByOrigin           []CoverageBucket `json:"by_origin"`
	ByDomain           []CoverageBucket `json:"by_domain"`
	ByArm              []CoverageBucket `json:"by_arm"`
	ScheduledSlots     *int64           `json:"scheduled_slots"`
	MatchedSlots       *int64           `json:"matched_slots"`
	MissingSlots       *int64           `json:"missing_slots"`
	UnscheduledSlots   *int64           `json:"unscheduled_slots"`
	ScheduleCoverageBP *int64           `json:"schedule_coverage_bp"`
	ZeroCoverage       bool             `json:"zero_coverage"`
	BelowMinCoverage   bool             `json:"below_min_coverage"`
	ZeroCoverageScopes []string         `json:"zero_coverage_scopes"`
}

// ExclusionAsymmetry summarizes cross-arm, per-domain, and paired exclusion skew
// using exact rational checks so floor truncation and Simpson's cancellation cannot
// mask unbalanced exclusions.
type ExclusionAsymmetry struct {
	MaxThresholdBP       int64    `json:"max_threshold_bp"`
	CohortArmSkewBP      *int64   `json:"cohort_arm_skew_bp"`
	ExactCohortAsymmetry bool     `json:"exact_cohort_asymmetry"`
	DomainArmSkewBP      *int64   `json:"domain_arm_skew_bp"`
	ExactDomainAsymmetry bool     `json:"exact_domain_asymmetry"`
	PairUnbalanced       bool     `json:"pair_unbalanced"`
	MaxPairMissingDiff   int64    `json:"max_pair_missing_diff"`
	MaxPairSkewBP        *int64   `json:"max_pair_skew_bp"`
	Asymmetric           bool     `json:"asymmetric"`
	Details              []string `json:"details"`
}

// IntegritySummary aggregates orthogonal trust totals, hidden mixture detection
// counts (never echoing raw identifying model references), and exact one-sided
// zero-event upper bounds from internal/score/stats.
//
// Both ZeroEventIntegrityBound and ZeroEventFailureBound condition strictly on
// dispatched/sent slots (ZeroEventDenominatorBasis == ZeroEventDenominatorBasisSentOnly):
// Trials equals ZeroEventSentSlots (with ZeroEventScoredSlots == ZeroEventSentSlots
// required so unscored/held sent slots never count as clean trials), while
// pre-dispatch ZeroEventBlockedSlots are tracked separately and never inflate Trials.
type IntegritySummary struct {
	IntegrityBreaches         int64                 `json:"integrity_breaches"`
	IntegrityFailureSlots     int64                 `json:"integrity_failure_slots"`
	SupportedClaims           int64                 `json:"supported_claims"`
	RefutedClaims             int64                 `json:"refuted_claims"`
	UnresolvedClaims          int64                 `json:"unresolved_claims"`
	EvidencePrecisionBP       *int64                `json:"evidence_precision_bp"`
	EvidenceCoverageBP        *int64                `json:"evidence_coverage_bp"`
	BrierCount                int64                 `json:"brier_count"`
	ExplicitMixedSlots        int64                 `json:"explicit_mixed_slots"`
	UnflaggedMixedChains      int64                 `json:"unflagged_mixed_chains"`
	IdentityMismatches        int64                 `json:"identity_mismatches"`
	EmptyIdentityChains       int64                 `json:"empty_identity_chains"`
	ArmIdentityMixtures       int64                 `json:"arm_identity_mixtures"`
	ArmEffortMixtures         int64                 `json:"arm_effort_mixtures"`
	MixedOrigins              bool                  `json:"mixed_origins"`
	HiddenMixtureDetected     bool                  `json:"hidden_mixture_detected"`
	MixtureDetails            []string              `json:"mixture_details"`
	ZeroEventDenominatorBasis string                `json:"zero_event_denominator_basis"`
	ZeroEventPlannedSlots     int64                 `json:"zero_event_planned_slots"`
	ZeroEventSentSlots        int64                 `json:"zero_event_sent_slots"`
	ZeroEventBlockedSlots     int64                 `json:"zero_event_blocked_slots"`
	ZeroEventScoredSlots      int64                 `json:"zero_event_scored_slots"`
	ZeroEventIntegrityBound   *stats.ZeroEventBound `json:"zero_event_integrity_bound"`
	ZeroEventFailureBound     *stats.ZeroEventBound `json:"zero_event_failure_bound"`
	ScheduleVerified          bool                  `json:"schedule_verified"`
	ScheduleSHA               string                `json:"schedule_sha"`
	UXPanelCount              int64                 `json:"ux_panel_count"`
	UXPanelsVerified          int64                 `json:"ux_panels_verified"`
}

// ScheduleExtension captures verified D13 plan.Schedule reconciliation counts.
type ScheduleExtension struct {
	ScheduleSHA      string         `json:"schedule_sha"`
	ProtocolSHA      string         `json:"protocol_sha"`
	Seed             uint64         `json:"seed"`
	BlockByPairKey   bool           `json:"block_by_pair_key"`
	TotalSlots       int64          `json:"total_slots"`
	TrancheCount     int64          `json:"tranche_count"`
	MatchedSlots     int64          `json:"matched_slots"`
	MissingSlots     int64          `json:"missing_slots"`
	UnscheduledSlots int64          `json:"unscheduled_slots"`
	CoverageBP       *int64         `json:"coverage_bp"`
	Complete         bool           `json:"complete"`
	Caps             plan.CapReport `json:"caps"`
}

// ContrastInterval composes one D11 pairs.Result digest and macro strata (including
// Manski worst/best-case bounds) with one D12 stats.ContrastDecision inside a single
// origin cohort. Raw pair arrays are omitted to keep the record compact; PairsSHA
// commits to the exact canonical pairs.Result.
type ContrastInterval struct {
	Origin                  string                 `json:"origin"`
	Contrast                pairs.Contrast         `json:"contrast"`
	PairsSHA                string                 `json:"pairs_sha"`
	SiblingControlsExcluded int64                  `json:"sibling_controls_excluded"`
	ExclusionCounts         map[string]int64       `json:"exclusion_counts"`
	Overall                 pairs.StratumSummary   `json:"overall"`
	ByDomain                []pairs.StratumSummary `json:"by_domain"`
	ByTier                  []pairs.StratumSummary `json:"by_tier"`
	RootCount               int64                  `json:"root_count"`
	ScoredRoots             int64                  `json:"scored_roots"`
	MissingRoots            int64                  `json:"missing_roots"`
	InconclusiveRoots       int64                  `json:"inconclusive_roots"`
	McNemar                 stats.ExactPValue      `json:"mcnemar"`
	Bootstrap               stats.BootstrapResult  `json:"bootstrap"`
	Holm                    *stats.HolmEntry       `json:"holm,omitempty"`
	StatsRecommendation     string                 `json:"stats_recommendation"`
	StatsOutcome            string                 `json:"stats_outcome"`
	ZeroCoverage            bool                   `json:"zero_coverage"`
	AsymmetricExclusions    bool                   `json:"asymmetric_exclusions"`
	HasWinner               bool                   `json:"has_winner"`
	WinnerArm               string                 `json:"winner_arm,omitempty"`
	Recommendation          string                 `json:"recommendation"`
	Reasons                 []string               `json:"reasons"`
}

// CohortIntervals isolates paired intervals and Holm-Bonferroni multiplicity
// correction strictly within one execution origin cohort.
type CohortIntervals struct {
	Origin               string             `json:"origin"`
	NoCausalInference    bool               `json:"no_causal_inference"`
	Holm                 stats.HolmResult   `json:"holm"`
	Contrasts            []ContrastInterval `json:"contrasts"`
	ZeroCoverage         bool               `json:"zero_coverage"`
	AsymmetricExclusions bool               `json:"asymmetric_exclusions"`
	HoldReasons          []string           `json:"hold_reasons"`
}

// UXPanelExtension composes a verified D14 uxpanel.PanelReport while preserving
// strict separation between blind visual pairwise ballots and automated browser
// behavior receipts (MergedIntoVisualScores is always false).
type UXPanelExtension struct {
	ReportSHA              string                                  `json:"report_sha"`
	ProtocolSHA            string                                  `json:"protocol_sha"`
	Origin                 string                                  `json:"origin"`
	SyntheticOnly          bool                                    `json:"synthetic_only"`
	Recommendation         string                                  `json:"recommendation"`
	OriginMatchesRun       bool                                    `json:"origin_matches_run"`
	MergedIntoVisualScores bool                                    `json:"merged_into_visual_scores"`
	VisualOverall          uxpanel.TrackVisualSummary              `json:"visual_overall"`
	VisualByTrack          map[string]uxpanel.TrackVisualSummary   `json:"visual_by_track"`
	PositionCheck          uxpanel.PositionCheckSummary            `json:"position_check"`
	BehaviorOverall        uxpanel.TrackBehaviorSummary            `json:"behavior_overall"`
	BehaviorByTrack        map[string]uxpanel.TrackBehaviorSummary `json:"behavior_by_track"`
	HoldReasons            []string                                `json:"hold_reasons"`
}

// Report is the canonical, deterministic, provider-neutral D15 analysis extension.
// AnalysisSHA commits to all fields of Report except AnalysisSHA itself.
type Report struct {
	Kind                    string                        `json:"kind"`
	ProtocolSHA             string                        `json:"protocol_sha"`
	Suite                   string                        `json:"suite"`
	SuiteSHA                string                        `json:"suite_sha"`
	BaseReportSHA           string                        `json:"base_report_sha"`
	Pins                    report.Pins                   `json:"pins"`
	Reproducibility         report.ReproducibilityInfo    `json:"reproducibility"`
	BaseReport              report.Report                 `json:"base_report"`
	Schedule                *ScheduleExtension            `json:"schedule,omitempty"`
	Coverage                CoverageSummary               `json:"coverage"`
	Exclusions              ExclusionAsymmetry            `json:"exclusions"`
	Integrity               IntegritySummary              `json:"integrity"`
	Intervals               []CohortIntervals             `json:"intervals"`
	UXPanels                []UXPanelExtension            `json:"ux_panels"`
	Recommendation          string                        `json:"recommendation"`
	HoldReasons             []string                      `json:"hold_reasons"`
	DomainDecisions         []report.DomainRecommendation `json:"domain_decisions"`
	WhatCouldChangeDecision []string                      `json:"what_could_change_decision"`
	AnalysisSHA             string                        `json:"analysis_sha"`
}

// RecordKind returns KindAnalysis, implementing wire.Validator.
func (r Report) RecordKind() string { return KindAnalysis }

// Validate checks structural, closed-vocabulary, and checked-integer invariants.
func (r Report) Validate() error {
	if r.Kind != KindAnalysis {
		return fmt.Errorf("%w: kind %q != %q", ErrIntegrityMismatch, r.Kind, KindAnalysis)
	}
	for _, f := range []struct{ name, sha string }{
		{"protocol_sha", r.ProtocolSHA},
		{"suite_sha", r.SuiteSHA},
		{"base_report_sha", r.BaseReportSHA},
	} {
		if err := wire.ValidateSHA256(f.sha); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrIntegrityMismatch, f.name, err)
		}
	}
	if err := wire.ValidateID(r.Suite); err != nil {
		return fmt.Errorf("%w: suite: %v", ErrIntegrityMismatch, err)
	}
	if r.AnalysisSHA != "" {
		if err := wire.ValidateSHA256(r.AnalysisSHA); err != nil {
			return fmt.Errorf("%w: analysis_sha: %v", ErrIntegrityMismatch, err)
		}
	}
	if err := validateRecommendation("analysis.recommendation", r.Recommendation); err != nil {
		return fmt.Errorf("%w: %v", ErrIntegrityMismatch, err)
	}
	if r.Intervals == nil || r.UXPanels == nil || r.HoldReasons == nil || r.DomainDecisions == nil || r.WhatCouldChangeDecision == nil {
		return fmt.Errorf("%w: top-level slices must be non-null", ErrIntegrityMismatch)
	}
	if r.Coverage.ByOrigin == nil || r.Coverage.ByDomain == nil || r.Coverage.ByArm == nil || r.Coverage.ZeroCoverageScopes == nil {
		return fmt.Errorf("%w: coverage slices must be non-null", ErrIntegrityMismatch)
	}
	if r.Exclusions.Details == nil || r.Integrity.MixtureDetails == nil {
		return fmt.Errorf("%w: detail slices must be non-null", ErrIntegrityMismatch)
	}
	if err := r.Coverage.Overall.Validate(); err != nil {
		return err
	}
	for _, b := range r.Coverage.ByOrigin {
		if err := b.Validate(); err != nil {
			return err
		}
	}
	for _, b := range r.Coverage.ByDomain {
		if err := b.Validate(); err != nil {
			return err
		}
	}
	for _, b := range r.Coverage.ByArm {
		if err := b.Validate(); err != nil {
			return err
		}
	}
	for i, ci := range r.Intervals {
		if err := wire.ValidateEnum("intervals.origin", ci.Origin, wire.ValidOrigins()); err != nil {
			return fmt.Errorf("%w: intervals[%d]: %v", ErrIntegrityMismatch, i, err)
		}
		if ci.Contrasts == nil || ci.HoldReasons == nil || ci.Holm.Entries == nil {
			return fmt.Errorf("%w: intervals[%d] slices must be non-null", ErrIntegrityMismatch, i)
		}
		if ci.Holm.Count != len(ci.Contrasts) || len(ci.Holm.Entries) != len(ci.Contrasts) {
			return fmt.Errorf("%w: intervals[%d] holm count %d/%d != contrasts len %d",
				ErrIntegrityMismatch, i, ci.Holm.Count, len(ci.Holm.Entries), len(ci.Contrasts))
		}
		for j, c := range ci.Contrasts {
			if err := wire.ValidateSHA256(c.PairsSHA); err != nil {
				return fmt.Errorf("%w: intervals[%d].contrasts[%d].pairs_sha: %v", ErrIntegrityMismatch, i, j, err)
			}
			if c.ByDomain == nil || c.ByTier == nil || c.Reasons == nil || c.ExclusionCounts == nil {
				return fmt.Errorf("%w: intervals[%d].contrasts[%d] slices/maps must be non-null", ErrIntegrityMismatch, i, j)
			}
			if err := validateRecommendation("contrast.recommendation", c.Recommendation); err != nil {
				return fmt.Errorf("%w: intervals[%d].contrasts[%d]: %v", ErrIntegrityMismatch, i, j, err)
			}
			if c.HasWinner && c.Recommendation != wire.RecommendCandidateForReview {
				return fmt.Errorf("%w: intervals[%d].contrasts[%d] has_winner=true with recommendation %q", ErrIntegrityMismatch, i, j, c.Recommendation)
			}
		}
	}
	for i, ux := range r.UXPanels {
		if err := wire.ValidateSHA256(ux.ReportSHA); err != nil {
			return fmt.Errorf("%w: ux_panels[%d].report_sha: %v", ErrIntegrityMismatch, i, err)
		}
		if ux.MergedIntoVisualScores || ux.BehaviorOverall.MergedIntoVisualBP {
			return fmt.Errorf("%w: ux_panels[%d] mixes behavior receipts into visual scores", ErrIntegrityMismatch, i)
		}
		if ux.HoldReasons == nil || ux.VisualByTrack == nil || ux.BehaviorByTrack == nil {
			return fmt.Errorf("%w: ux_panels[%d] slices/maps must be non-null", ErrIntegrityMismatch, i)
		}
	}
	for _, f := range []struct {
		name string
		val  int64
	}{
		{"integrity_breaches", r.Integrity.IntegrityBreaches},
		{"integrity_failure_slots", r.Integrity.IntegrityFailureSlots},
		{"supported_claims", r.Integrity.SupportedClaims},
		{"refuted_claims", r.Integrity.RefutedClaims},
		{"unresolved_claims", r.Integrity.UnresolvedClaims},
		{"brier_count", r.Integrity.BrierCount},
		{"explicit_mixed_slots", r.Integrity.ExplicitMixedSlots},
		{"unflagged_mixed_chains", r.Integrity.UnflaggedMixedChains},
		{"identity_mismatches", r.Integrity.IdentityMismatches},
		{"empty_identity_chains", r.Integrity.EmptyIdentityChains},
		{"arm_identity_mixtures", r.Integrity.ArmIdentityMixtures},
		{"arm_effort_mixtures", r.Integrity.ArmEffortMixtures},
		{"zero_event_planned_slots", r.Integrity.ZeroEventPlannedSlots},
		{"zero_event_sent_slots", r.Integrity.ZeroEventSentSlots},
		{"zero_event_blocked_slots", r.Integrity.ZeroEventBlockedSlots},
		{"zero_event_scored_slots", r.Integrity.ZeroEventScoredSlots},
		{"ux_panel_count", r.Integrity.UXPanelCount},
		{"ux_panels_verified", r.Integrity.UXPanelsVerified},
	} {
		if f.val < 0 {
			return fmt.Errorf("%w: integrity.%s=%d must be >= 0", ErrIntegrityMismatch, f.name, f.val)
		}
	}
	for i, dr := range r.DomainDecisions {
		if err := validateRecommendation("domain_decision.recommendation", dr.Recommendation); err != nil {
			return fmt.Errorf("%w: domain_decisions[%d]: %v", ErrIntegrityMismatch, i, err)
		}
	}
	if err := validateSortedUniqueBuckets("by_origin", r.Coverage.ByOrigin); err != nil {
		return err
	}
	if err := validateSortedUniqueBuckets("by_domain", r.Coverage.ByDomain); err != nil {
		return err
	}
	if err := validateSortedUniqueBuckets("by_arm", r.Coverage.ByArm); err != nil {
		return err
	}
	oc := r.BaseReport.OverallCounts
	if r.Coverage.Overall.Planned != oc.Planned || r.Coverage.Overall.Blocked != oc.Blocked ||
		r.Coverage.Overall.Sent != oc.Sent || r.Coverage.Overall.Scored != oc.Scored ||
		r.Coverage.Overall.Passed != oc.Passed || r.Coverage.Overall.Failed != oc.Failed ||
		r.Coverage.Overall.Unscored != oc.Unscored {
		return fmt.Errorf("%w: coverage.overall diverges from base_report.overall_counts", ErrIntegrityMismatch)
	}
	if r.Integrity.ZeroEventPlannedSlots != oc.Planned ||
		r.Integrity.ZeroEventBlockedSlots != oc.Blocked ||
		r.Integrity.ZeroEventSentSlots != oc.Sent ||
		r.Integrity.ZeroEventScoredSlots != oc.Scored {
		return fmt.Errorf("%w: integrity zero-event counts diverge from base_report.overall_counts", ErrIntegrityMismatch)
	}
	if r.Integrity.ZeroEventDenominatorBasis != "" && r.Integrity.ZeroEventDenominatorBasis != ZeroEventDenominatorBasisSentOnly {
		return fmt.Errorf("%w: invalid zero_event_denominator_basis %q", ErrIntegrityMismatch, r.Integrity.ZeroEventDenominatorBasis)
	}
	if r.Integrity.ZeroEventIntegrityBound != nil {
		if r.Integrity.ZeroEventDenominatorBasis != ZeroEventDenominatorBasisSentOnly || r.Integrity.ZeroEventIntegrityBound.Trials != r.Integrity.ZeroEventSentSlots {
			return fmt.Errorf("%w: zero_event_integrity_bound trials/basis mismatch", ErrIntegrityMismatch)
		}
	}
	if r.Integrity.ZeroEventFailureBound != nil {
		if r.Integrity.ZeroEventDenominatorBasis != ZeroEventDenominatorBasisSentOnly || r.Integrity.ZeroEventFailureBound.Trials != r.Integrity.ZeroEventSentSlots {
			return fmt.Errorf("%w: zero_event_failure_bound trials/basis mismatch", ErrIntegrityMismatch)
		}
	}
	if r.Schedule != nil {
		s := r.Schedule
		if s.TotalSlots < 0 || s.MatchedSlots < 0 || s.MissingSlots < 0 || s.UnscheduledSlots < 0 ||
			!bigCmpNonNegSum(s.MatchedSlots, s.MissingSlots, s.TotalSlots) {
			return fmt.Errorf("%w: schedule slot counts inconsistent", ErrIntegrityMismatch)
		}
	}
	if r.BaseReportSHA != r.BaseReport.ReportSHA {
		return errors.New("analysis: base_report_sha mismatch")
	}
	if r.ProtocolSHA != r.BaseReport.ProtocolSHA {
		return fmt.Errorf("%w: analysis protocol_sha != base_report protocol_sha", ErrMixedProtocol)
	}
	return nil
}

func validateRecommendation(field, val string) error {
	allowed := append(wire.ValidRecommendations(), wire.HoldSynthetic)
	return wire.ValidateEnum(field, val, allowed)
}

func validateSortedUniqueBuckets(name string, buckets []CoverageBucket) error {
	for i := 1; i < len(buckets); i++ {
		if buckets[i].Key <= buckets[i-1].Key {
			return fmt.Errorf("%w: coverage.%s not strictly sorted/unique at %q", ErrIntegrityMismatch, name, buckets[i].Key)
		}
	}
	return nil
}
