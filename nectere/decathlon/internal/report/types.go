// Package report generates deterministic, provider-neutral canonical JSON and
// Markdown evaluation reports from sealed blind grades, internal/policy
// verdicts, and internal/score/grade assessments.
//
// This package contains zero live routing logic, zero provider/model names,
// zero filesystem path or timestamp leakage into canonical digests, and zero
// init() functions.
package report

import (
	"errors"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Sentinel errors returned by report validation, generation, and verification.
var (
	ErrGradesUnlocked   = errors.New("report: cannot emit unblinded report before grades are locked")
	ErrInvalidInput     = errors.New("report: invalid input")
	ErrIntegrityFailure = errors.New("report: integrity or digest mismatch")
	ErrCostOverflow     = errors.New("report: cost accumulator overflow")
)

// Reproducibility statuses for the evaluated run.
const (
	ReproVerified   = "verified"
	ReproUnverified = "unverified"
	ReproSynthetic  = "synthetic_fixture_only"
	ReproFailed     = "failed"
)

// Pins records cryptographic tool, policy, and grader revisions bound to a report.
type Pins struct {
	GraderRevision     string            `json:"grader_revision"`
	PolicyRevision     string            `json:"policy_revision"`
	PolicySHA          string            `json:"policy_sha"`
	PolicyInterfaceSHA string            `json:"policy_interface_sha"`
	PolicyPlanSHA      string            `json:"policy_plan_sha"`
	ToolPins           map[string]string `json:"tool_pins"`
}

// ReproducibilityInfo captures deterministic replay metadata without volatile timestamps or paths.
type ReproducibilityInfo struct {
	Status       string `json:"status"`
	LedgerHead   string `json:"ledger_head"`
	WorkerCount  int64  `json:"worker_count"`
	ReplayMatch  bool   `json:"replay_match"`
	OriginPolicy string `json:"origin_policy"`
}

// SlotRecord binds a frozen planned slot to its domain metadata, policy admission
// decision, optional execution attempt, sealed blind grade, and optional grade
// assessment. Raw prompt/answer/oracle/route fields are never copied into Report.
//
// I05 consistency: when Grade is present with non-empty HardFailIDs (whether held
// or non-held), ScoreBP must be non-nil 0 and Passed must be non-nil false.
type SlotRecord struct {
	Slot            wire.Slot              `json:"slot"`
	Origin          string                 `json:"origin,omitempty"`
	Domain          string                 `json:"domain"`
	Operation       string                 `json:"operation"`
	Responsibility  string                 `json:"responsibility"`
	Risk            string                 `json:"risk"`
	Tier            string                 `json:"tier"`
	Admission       wire.AdmissionDecision `json:"admission"`
	Attempt         *wire.Attempt          `json:"attempt,omitempty"`
	Grade           *wire.Grade            `json:"grade,omitempty"`
	Assessment      *grade.Assessment      `json:"assessment,omitempty"`
	ConfidenceBP    *int64                 `json:"confidence_bp,omitempty"`
	ExclusionReason string                 `json:"exclusion_reason,omitempty"`
	IntegrityBreach bool                   `json:"integrity_breach"`
}

// TrustSupplementary carries arm-level orthogonal trust counts not derivable
// from a single slot grade alone (clean controls, defect severity, dissent, counterevidence).
type TrustSupplementary struct {
	CleanControlTotal       int64                          `json:"clean_control_total"`
	CleanControlFalseAlarms int64                          `json:"clean_control_false_alarms"`
	DefectsBySeverity       map[string]grade.SeverityCount `json:"defects_by_severity"`
	ValidDissentTotal       int64                          `json:"valid_dissent_total"`
	ValidDissentRetained    int64                          `json:"valid_dissent_retained"`
	CounterevidenceTotal    int64                          `json:"counterevidence_total"`
	CounterevidenceRevised  int64                          `json:"counterevidence_revised"`
}

// PairedEffect summarizes a predeclared matched family-level comparison between two arms.
type PairedEffect struct {
	ContrastID      string `json:"contrast_id"`
	Domain          string `json:"domain"`
	TreatmentArm    string `json:"treatment_arm"`
	BaselineArm     string `json:"baseline_arm"`
	Denominator     int64  `json:"denominator"`
	MissingPairs    int64  `json:"missing_pairs"`
	Wins            int64  `json:"wins"`
	Ties            int64  `json:"ties"`
	Losses          int64  `json:"losses"`
	EffectBP        *int64 `json:"effect_bp"`
	UncertaintyLow  *int64 `json:"uncertainty_low_bp"`
	UncertaintyHigh *int64 `json:"uncertainty_high_bp"`
}

// Input bundles all immutable, sealed inputs required to generate a neutral Report.
type Input struct {
	Protocol        wire.Protocol                 `json:"protocol"`
	SuiteSHA        string                        `json:"suite_sha"`
	Pins            Pins                          `json:"pins"`
	Reproducibility ReproducibilityInfo           `json:"reproducibility"`
	GradesLocked    bool                          `json:"grades_locked"`
	Slots           []SlotRecord                  `json:"slots"`
	TrustExtraByArm map[string]TrustSupplementary `json:"trust_extra_by_arm"`
	PairedEffects   []PairedEffect                `json:"paired_effects"`
}

// CostTotals captures total observed spend across sent attempts without summing
// across distinct native quota currencies or coercing unknown values to 0.
type CostTotals struct {
	InputTokens          *int64           `json:"input_tokens"`
	CachedTokens         *int64           `json:"cached_tokens"`
	OutputTokens         *int64           `json:"output_tokens"`
	UnknownInputAttempts int64            `json:"unknown_input_attempts"`
	UnknownCacheAttempts int64            `json:"unknown_cache_attempts"`
	UnknownOutAttempts   int64            `json:"unknown_output_attempts"`
	UnknownWTUAttempts   int64            `json:"unknown_wtu_attempts"`
	ToolCalls            int64            `json:"tool_calls"`
	WallMS               int64            `json:"wall_ms"`
	QueueMS              int64            `json:"queue_ms"`
	WTU                  *int64           `json:"wtu"`
	NativeByCurrency     map[string]int64 `json:"native_by_currency"`
}

// CostPerSuccess reports cost divided by verified successes. When Denominator == 0,
// Defined is false, Status is "undefined", and every per-success metric is nil (never 0).
type CostPerSuccess struct {
	Defined          bool              `json:"defined"`
	Status           string            `json:"status"`
	Denominator      int64             `json:"denominator"`
	InputTokens      *int64            `json:"input_tokens"`
	CachedTokens     *int64            `json:"cached_tokens"`
	OutputTokens     *int64            `json:"output_tokens"`
	ToolCalls        *int64            `json:"tool_calls"`
	WallMS           *int64            `json:"wall_ms"`
	QueueMS          *int64            `json:"queue_ms"`
	WTU              *int64            `json:"wtu"`
	NativeByCurrency map[string]*int64 `json:"native_by_currency"`
}

// LatencySummary captures integer p50 and p95 wall and queue durations in ms.
type LatencySummary struct {
	SampleCount int64  `json:"sample_count"`
	WallP50MS   *int64 `json:"wall_p50_ms"`
	WallP95MS   *int64 `json:"wall_p95_ms"`
	QueueP50MS  *int64 `json:"queue_p50_ms"`
	QueueP95MS  *int64 `json:"queue_p95_ms"`
}

// Counts captures the full reconciled disposition breakdown of planned slots.
// Invariants:
//
//	Planned == Blocked + Sent
//	Sent    == Scored + Unscored
//	Scored  == Passed + Failed
type Counts struct {
	Planned           int64            `json:"planned"`
	Blocked           int64            `json:"blocked"`
	Sent              int64            `json:"sent"`
	Stable            int64            `json:"stable"`
	Scored            int64            `json:"scored"`
	Passed            int64            `json:"passed"`
	Failed            int64            `json:"failed"`
	Invalid           int64            `json:"invalid"`
	Mixed             int64            `json:"mixed"`
	Unscored          int64            `json:"unscored"`
	IntegrityFailures int64            `json:"integrity_failures"`
	Repairs           int64            `json:"repairs"`
	Exclusions        map[string]int64 `json:"exclusions"`
}

// ArmSummary holds reconciled quality, exclusion bounds, latency, cost, and
// orthogonal trust metrics for one neutral arm within a cohort.
//
// BestCasePassPlannedBP and BestCasePassSentBP treat blocked and genuinely
// missing-evidence unscored slots as potentially passing, while excluding held
// grades with non-empty HardFailIDs so known hard failures never inflate upper
// pass-rate bounds.
type ArmSummary struct {
	ArmID                  string             `json:"arm_id"`
	Counts                 Counts             `json:"counts"`
	PassPerPlannedBP       *int64             `json:"pass_per_planned_bp"`
	PassPerScoredBP        *int64             `json:"pass_per_scored_bp"`
	MeanScoreBP            *int64             `json:"mean_score_bp"`
	ExclusionRateBP        *int64             `json:"exclusion_rate_bp"`
	WorstCasePassPlannedBP *int64             `json:"worst_case_pass_planned_bp"`
	BestCasePassPlannedBP  *int64             `json:"best_case_pass_planned_bp"`
	WorstCasePassSentBP    *int64             `json:"worst_case_pass_sent_bp"`
	BestCasePassSentBP     *int64             `json:"best_case_pass_sent_bp"`
	Latency                LatencySummary     `json:"latency"`
	CostTotals             CostTotals         `json:"cost_totals"`
	PerVerifiedSuccess     CostPerSuccess     `json:"per_verified_success"`
	Trust                  grade.TrustMetrics `json:"trust"`
}

// ScorecardCell represents one Domain x Operation x Responsibility x Risk x Arm cell.
type ScorecardCell struct {
	Domain           string `json:"domain"`
	Operation        string `json:"operation"`
	Responsibility   string `json:"responsibility"`
	Risk             string `json:"risk"`
	ArmID            string `json:"arm_id"`
	Counts           Counts `json:"counts"`
	PassPerPlannedBP *int64 `json:"pass_per_planned_bp"`
	PassPerScoredBP  *int64 `json:"pass_per_scored_bp"`
	MeanScoreBP      *int64 `json:"mean_score_bp"`
}

// DomainRecommendation holds an abstaining, auditable recommendation for one domain.
type DomainRecommendation struct {
	Domain         string   `json:"domain"`
	Recommendation string   `json:"recommendation"`
	Reasons        []string `json:"reasons"`
}

// CohortReport isolates metrics by execution origin (never mixing fixture/historical/
// observational cohorts into controlled comparisons).
type CohortReport struct {
	Origin            string                 `json:"origin"`
	IsSynthetic       bool                   `json:"is_synthetic"`
	Counts            Counts                 `json:"counts"`
	Arms              []ArmSummary           `json:"arms"`
	Scorecard         []ScorecardCell        `json:"scorecard"`
	Exclusions        map[string]int64       `json:"exclusions"`
	ExclusionSkewBP   *int64                 `json:"exclusion_skew_bp"`
	SkewWarning       bool                   `json:"skew_warning"`
	PairedEffects     []PairedEffect         `json:"paired_effects"`
	DomainDecisions   []DomainRecommendation `json:"domain_decisions"`
	Recommendation    string                 `json:"recommendation"`
	CostUnits         []string               `json:"cost_units"`
	NoCausalInference bool                   `json:"no_causal_inference"`
	HoldReasons       []string               `json:"hold_reasons"`
}

// Report is the neutral, deterministic, auditable machine summary.
// ReportSHA hashes all fields of Report except ReportSHA itself.
type Report struct {
	Kind                    string                 `json:"kind"`
	ProtocolSHA             string                 `json:"protocol_sha"`
	Suite                   string                 `json:"suite"`
	SuiteSHA                string                 `json:"suite_sha"`
	Pins                    Pins                   `json:"pins"`
	Reproducibility         ReproducibilityInfo    `json:"reproducibility"`
	CostUnits               []string               `json:"cost_units"`
	OverallCounts           Counts                 `json:"overall_counts"`
	Cohorts                 []CohortReport         `json:"cohorts"`
	MixedOriginsDetected    bool                   `json:"mixed_origins_detected"`
	HasSyntheticOrigin      bool                   `json:"has_synthetic_origin"`
	Recommendation          string                 `json:"recommendation"`
	DomainDecisions         []DomainRecommendation `json:"domain_decisions"`
	WhatCouldChangeDecision []string               `json:"what_could_change_decision"`
	ReportSHA               string                 `json:"report_sha"`
}
