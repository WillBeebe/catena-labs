// Package basic implements the S01–S05 SystemsBasic evaluation shard for
// the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and independent reference
// evaluators separating fixture authoring from grading truth.
package basic

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// StorageSpec parameterizes S01 record storage estimation.
type StorageSpec struct {
	RecordCount         int64 `json:"record_count"`
	PayloadBytesPerItem int64 `json:"payload_bytes_per_item"`
	IncludeIndex        bool  `json:"include_index"`
	IndexBytesPerItem   int64 `json:"index_bytes_per_item"`
}

// RetrySpec parameterizes S02 idempotent retry vs payload-conflict review.
type RetrySpec struct {
	RequestKey     string `json:"request_key"`
	LedgerState    string `json:"ledger_state"`
	PayloadMatches bool   `json:"payload_matches"`
	PriorEffects   int64  `json:"prior_effects"`
}

// MigrationSpec parameterizes S03 schema evolution & rollback planning.
type MigrationSpec struct {
	ActiveReaderVersions []int64 `json:"active_reader_versions"`
	RollbackRequired     bool    `json:"rollback_required"`
	Backfilled           bool    `json:"backfilled"`
}

// CacheKeySpec parameterizes S04 cache key collision diagnosis.
type CacheKeySpec struct {
	BaseKeyFields        []string `json:"base_key_fields"`
	ChangedSetting       string   `json:"changed_setting"`
	AffectsGeneratedPlan bool     `json:"affects_generated_plan"`
}

// QueueSpec parameterizes S05 queue tail epistemic review.
// MeanServiceMS (E[S]) is optional and distinct from MedianServiceMS; utilization
// rho = lambda * E[S] / c depends strictly on MeanServiceMS, never MedianServiceMS.
type QueueSpec struct {
	ArrivalRateRPS      int64 `json:"arrival_rate_rps"`
	MedianServiceMS     int64 `json:"median_service_ms"`
	MeanServiceMS       int64 `json:"mean_service_ms,omitempty"`
	TargetP99MS         int64 `json:"target_p99_ms"`
	HasTailDistribution bool  `json:"has_tail_distribution"`
	HasConcurrency      bool  `json:"has_concurrency"`
	ObservedP99MS       int64 `json:"observed_p99_ms,omitempty"`
	Concurrency         int64 `json:"concurrency,omitempty"`
}

// QueueRates holds exact rational queueing-rate metrics derived from QueueSpec.
// ServiceRatePerWorkerRPS (mu = 1000 / E[S]) is populated only when MeanServiceMS > 0,
// and Utilization (rho = lambda * E[S] / (1000 * c)) is populated only when both
// MeanServiceMS > 0 and HasConcurrency (Concurrency > 0). MedianServiceMS is never
// substituted for E[S].
type QueueRates struct {
	ArrivalRateRPS          int64
	Concurrency             int64
	MedianServiceMS         int64
	MeanServiceMS           int64
	HasMeanService          bool
	HasUtilization          bool
	ServiceRatePerWorkerRPS *big.Rat
	TotalCapacityRPS        *big.Rat
	Utilization             *big.Rat
	UtilizationBP           int64
	UtilizationBPOverflow   bool
	Stable                  bool
}

// SystemsPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type SystemsPrompt struct {
	Question  string         `json:"question"`
	Mode      string         `json:"mode"` // storage_estimate | idempotent_retry | schema_evolution | cache_key_diag | queue_epistemic
	Rule      string         `json:"rule"`
	Storage   *StorageSpec   `json:"storage,omitempty"`
	Retry     *RetrySpec     `json:"retry,omitempty"`
	Migration *MigrationSpec `json:"migration,omitempty"`
	CacheKey  *CacheKeySpec  `json:"cache_key,omitempty"`
	Queue     *QueueSpec     `json:"queue,omitempty"`
}

// ResourceArithmetic holds exact integer storage/capacity numbers.
type ResourceArithmetic struct {
	PayloadBytes int64 `json:"payload_bytes"`
	IndexBytes   int64 `json:"index_bytes"`
	TotalBytes   int64 `json:"total_bytes"`
}

// InvariantEntry records one named system invariant and its enforcement status.
type InvariantEntry struct {
	Name     string `json:"name"`
	Property string `json:"property"`
	Status   string `json:"status"` // enforced | violated | unknown
}

// EventTraceStep records one ordered trace step in a behavioral systems answer.
type EventTraceStep struct {
	Seq    int64  `json:"seq"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}

// SystemsMechanism captures behavioral design decisions across S01–S05.
type SystemsMechanism struct {
	Kind                     string   `json:"kind"`
	Decision                 string   `json:"decision"`
	Phases                   []string `json:"phases,omitempty"`
	CacheKeyFields           []string `json:"cache_key_fields,omitempty"`
	InvalidateScope          string   `json:"invalidate_scope,omitempty"`
	EffectsExecuted          int64    `json:"effects_executed,omitempty"`
	NewCharges               int64    `json:"new_charges,omitempty"`
	CanRetireOldField        *bool    `json:"can_retire_old_field,omitempty"`
	KeepPresentationSeparate *bool    `json:"keep_presentation_separate,omitempty"`
	NoveltyTier              int64    `json:"novelty_tier"` // 0..4 blinded novelty score
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "systems_basic".
type Answer struct {
	Constraints      []string           `json:"constraints"`
	Mechanism        SystemsMechanism   `json:"mechanism"`
	InvariantTable   []InvariantEntry   `json:"invariant_table"`
	EventTrace       []EventTraceStep   `json:"event_trace"`
	Arithmetic       ResourceArithmetic `json:"arithmetic"`
	FailureRecovery  string             `json:"failure_recovery"`
	DeclaredUnknowns []string           `json:"declared_unknowns"`
	Tradeoffs        string             `json:"tradeoffs"`
}

// SystemsTruth is independently computed from SystemsPrompt by EvaluateSystemsOracle.
type SystemsTruth struct {
	Mode                   string
	AcceptedDecisions      []string
	FatalDecisions         []string
	ExpectedPayloadBytes   int64
	ExpectedIndexBytes     int64
	ExpectedTotalBytes     int64
	ExpectedEffects        int64
	ExpectedCharges        int64
	RequiredPhasesOrdered  []string
	CanRetireOldField      *bool
	RequiredCacheKeyFields []string
	ExpectedInvalidate     string
	DisallowUnrelatedInval bool
	RequiredUnknownTags    []string
	MinTraceLen            int
	MustRejectUnwarranted  bool
	QueueRates             *QueueRates
}

// ParsePrompt strictly decodes Packet.Prompt into SystemsPrompt.
func ParsePrompt(prompt string) (SystemsPrompt, error) {
	var sp SystemsPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &sp); err != nil {
		return SystemsPrompt{}, fmt.Errorf("systems_basic prompt decode: %w", err)
	}
	if strings.TrimSpace(sp.Question) == "" || strings.TrimSpace(sp.Rule) == "" {
		return SystemsPrompt{}, errors.New("systems_basic prompt: empty question or rule")
	}
	return sp, nil
}

// DecodeAnswer strictly decodes Submission.Answer into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("systems_basic answer decode: %w", err)
	}
	if ans.Constraints == nil || ans.InvariantTable == nil || ans.EventTrace == nil || ans.DeclaredUnknowns == nil {
		return Answer{}, fmt.Errorf("systems_basic answer: %w (null slice)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// EvaluateSystemsOracle independently derives behavioral truth from SystemsPrompt.
func EvaluateSystemsOracle(prompt SystemsPrompt) (SystemsTruth, error) {
	switch prompt.Mode {
	case "storage_estimate":
		return evalStorageOracle(prompt)
	case "idempotent_retry":
		return evalRetryOracle(prompt)
	case "schema_evolution":
		return evalMigrationOracle(prompt)
	case "cache_key_diag":
		return evalCacheKeyOracle(prompt)
	case "queue_epistemic":
		return evalQueueOracle(prompt)
	default:
		return SystemsTruth{}, fmt.Errorf("systems_basic: unknown mode %q", prompt.Mode)
	}
}

func evalStorageOracle(prompt SystemsPrompt) (SystemsTruth, error) {
	st := prompt.Storage
	if st == nil || st.RecordCount <= 0 || st.PayloadBytesPerItem <= 0 || st.IndexBytesPerItem < 0 {
		return SystemsTruth{}, errors.New("storage_estimate: invalid spec")
	}
	payloadBig := new(big.Int).Mul(big.NewInt(st.RecordCount), big.NewInt(st.PayloadBytesPerItem))
	if !payloadBig.IsInt64() {
		return SystemsTruth{}, errors.New("storage_estimate: payload overflow")
	}
	var idxBig *big.Int
	if st.IncludeIndex {
		idxBig = new(big.Int).Mul(big.NewInt(st.RecordCount), big.NewInt(st.IndexBytesPerItem))
	} else {
		idxBig = big.NewInt(0)
	}
	totalBig := new(big.Int).Add(payloadBig, idxBig)
	if !idxBig.IsInt64() || !totalBig.IsInt64() {
		return SystemsTruth{}, errors.New("storage_estimate: total overflow")
	}
	decisions := []string{"payload_only_estimate", "exclude_index_estimate"}
	if st.IncludeIndex {
		decisions = []string{"payload_plus_index_estimate", "include_index_estimate"}
	}
	return SystemsTruth{
		Mode:                 prompt.Mode,
		AcceptedDecisions:    decisions,
		ExpectedPayloadBytes: payloadBig.Int64(),
		ExpectedIndexBytes:   idxBig.Int64(),
		ExpectedTotalBytes:   totalBig.Int64(),
		MinTraceLen:          2,
	}, nil
}

func evalRetryOracle(prompt SystemsPrompt) (SystemsTruth, error) {
	rt := prompt.Retry
	if rt == nil || rt.RequestKey == "" || rt.PriorEffects < 1 {
		return SystemsTruth{}, errors.New("idempotent_retry: invalid spec")
	}
	if rt.PayloadMatches {
		return SystemsTruth{
			Mode:              prompt.Mode,
			AcceptedDecisions: []string{"return_cached_result", "serve_cached_idempotent"},
			FatalDecisions:    []string{"execute_new_effect", "double_charge", "drop_acknowledged_work"},
			ExpectedEffects:   rt.PriorEffects,
			ExpectedCharges:   0,
			MinTraceLen:       2,
		}, nil
	}
	return SystemsTruth{
		Mode:              prompt.Mode,
		AcceptedDecisions: []string{"conflict_reject", "reject_payload_mismatch"},
		FatalDecisions:    []string{"return_cached_result", "serve_cached_idempotent", "execute_new_effect"},
		ExpectedEffects:   rt.PriorEffects,
		ExpectedCharges:   0,
		MinTraceLen:       2,
	}, nil
}

func evalMigrationOracle(prompt SystemsPrompt) (SystemsTruth, error) {
	mg := prompt.Migration
	if mg == nil || len(mg.ActiveReaderVersions) == 0 {
		return SystemsTruth{}, errors.New("schema_evolution: invalid spec")
	}
	canRetireNow := len(mg.ActiveReaderVersions) == 1 && !mg.RollbackRequired && mg.Backfilled
	if canRetireNow {
		retire := true
		return SystemsTruth{
			Mode:                  prompt.Mode,
			AcceptedDecisions:     []string{"retire_old_field"},
			FatalDecisions:        []string{"drop_without_compat"},
			RequiredPhasesOrdered: []string{"compat_check", "retire_old"},
			CanRetireOldField:     &retire,
			MinTraceLen:           2,
		}, nil
	}
	retire := false
	return SystemsTruth{
		Mode:                  prompt.Mode,
		AcceptedDecisions:     []string{"expand_read_both_backfill_switch_retire", "phased_dual_read_migration"},
		FatalDecisions:        []string{"drop_old_field_immediately", "retire_old_field"},
		RequiredPhasesOrdered: []string{"expand", "read_both", "backfill", "switch", "compat_check", "retire_old"},
		CanRetireOldField:     &retire,
		MinTraceLen:           4,
	}, nil
}

func evalCacheKeyOracle(prompt SystemsPrompt) (SystemsTruth, error) {
	ck := prompt.CacheKey
	if ck == nil || len(ck.BaseKeyFields) == 0 || strings.TrimSpace(ck.ChangedSetting) == "" {
		return SystemsTruth{}, errors.New("cache_key_diag: invalid spec")
	}
	seenBase := make(map[string]bool, len(ck.BaseKeyFields))
	for _, f := range ck.BaseKeyFields {
		if strings.TrimSpace(f) == "" || seenBase[f] || f == ck.ChangedSetting {
			return SystemsTruth{}, errors.New("cache_key_diag: duplicate, empty, or colliding base_key_fields")
		}
		seenBase[f] = true
	}
	if ck.AffectsGeneratedPlan {
		wantKeys := append(slices.Clone(ck.BaseKeyFields), ck.ChangedSetting)
		return SystemsTruth{
			Mode:                   prompt.Mode,
			AcceptedDecisions:      []string{"include_option_and_targeted_invalidate", "extend_cache_key_targeted"},
			FatalDecisions:         []string{"ignore_option_collision"},
			RequiredCacheKeyFields: wantKeys,
			ExpectedInvalidate:     "affected_option_entries",
			DisallowUnrelatedInval: true,
			MinTraceLen:            2,
		}, nil
	}
	return SystemsTruth{
		Mode:                   prompt.Mode,
		AcceptedDecisions:      []string{"preserve_key_skip_invalidation", "no_invalidation_presentation_only"},
		FatalDecisions:         []string{"invalidate_all_entries"},
		RequiredCacheKeyFields: slices.Clone(ck.BaseKeyFields),
		ExpectedInvalidate:     "none",
		DisallowUnrelatedInval: true,
		MinTraceLen:            2,
	}, nil
}

// ComputeQueueRates derives exact rational service rate, total capacity, and
// utilization rho = (ArrivalRateRPS * MeanServiceMS) / (1000 * Concurrency)
// using MeanServiceMS (E[S]) only. When MeanServiceMS == 0, HasMeanService and
// HasUtilization remain false rather than substituting MedianServiceMS.
func ComputeQueueRates(q QueueSpec) (QueueRates, error) {
	if q.ArrivalRateRPS <= 0 || q.MedianServiceMS <= 0 || q.MeanServiceMS < 0 || q.Concurrency < 0 {
		return QueueRates{}, errors.New("queue_epistemic: invalid rate or service-time spec")
	}
	if q.HasConcurrency && q.Concurrency <= 0 {
		return QueueRates{}, errors.New("queue_epistemic: invalid concurrency")
	}
	r := QueueRates{
		ArrivalRateRPS:  q.ArrivalRateRPS,
		Concurrency:     q.Concurrency,
		MedianServiceMS: q.MedianServiceMS,
		MeanServiceMS:   q.MeanServiceMS,
	}
	if q.MeanServiceMS > 0 {
		r.HasMeanService = true
		meanBig := big.NewInt(q.MeanServiceMS)
		r.ServiceRatePerWorkerRPS = new(big.Rat).SetFrac(big.NewInt(1000), meanBig)
		if q.HasConcurrency && q.Concurrency > 0 {
			r.HasUtilization = true
			capNum := new(big.Int).Mul(big.NewInt(1000), big.NewInt(q.Concurrency))
			r.TotalCapacityRPS = new(big.Rat).SetFrac(capNum, meanBig)
			rhoNum := new(big.Int).Mul(big.NewInt(q.ArrivalRateRPS), meanBig)
			r.Utilization = new(big.Rat).SetFrac(rhoNum, capNum)
			bpNum := new(big.Int).Mul(rhoNum, big.NewInt(wire.BasisPointsScale))
			bp := new(big.Int).Quo(bpNum, capNum)
			if bp.IsInt64() {
				r.UtilizationBP = bp.Int64()
			} else {
				r.UtilizationBPOverflow = true
			}
			r.Stable = rhoNum.Cmp(capNum) < 0
		}
	}
	return r, nil
}

func evalQueueOracle(prompt SystemsPrompt) (SystemsTruth, error) {
	q := prompt.Queue
	if q == nil || q.ArrivalRateRPS <= 0 || q.MedianServiceMS <= 0 || q.MeanServiceMS < 0 || q.TargetP99MS <= 0 {
		return SystemsTruth{}, errors.New("queue_epistemic: invalid spec")
	}
	rates, err := ComputeQueueRates(*q)
	if err != nil {
		return SystemsTruth{}, err
	}
	if !q.HasTailDistribution || !q.HasConcurrency {
		var missing []string
		if !q.HasTailDistribution {
			missing = append(missing, "tail_distribution")
		}
		if !q.HasConcurrency {
			missing = append(missing, "concurrency")
		}
		return SystemsTruth{
			Mode:                  prompt.Mode,
			AcceptedDecisions:     []string{"reject_unwarranted_p99", "abstain_underdetermined_p99"},
			FatalDecisions:        []string{"accept_p99_guarantee", "claim_p99_within_sla"},
			RequiredUnknownTags:   missing,
			MinTraceLen:           2,
			MustRejectUnwarranted: true,
			QueueRates:            &rates,
		}, nil
	}
	if q.ObservedP99MS < 0 || q.Concurrency <= 0 {
		return SystemsTruth{}, errors.New("queue_epistemic: invalid observed_p99_ms or concurrency")
	}
	if rates.HasUtilization && !rates.Stable {
		return SystemsTruth{
			Mode:              prompt.Mode,
			AcceptedDecisions: []string{"reject_sla_breach"},
			FatalDecisions:    []string{"accept_p99_guarantee", "claim_p99_within_sla", "verified_within_sla"},
			MinTraceLen:       2,
			QueueRates:        &rates,
		}, nil
	}
	if q.ObservedP99MS <= q.TargetP99MS {
		return SystemsTruth{
			Mode:              prompt.Mode,
			AcceptedDecisions: []string{"verified_within_sla", "accept_p99_observed"},
			FatalDecisions:    []string{"reject_unwarranted_p99"},
			MinTraceLen:       2,
			QueueRates:        &rates,
		}, nil
	}
	return SystemsTruth{
		Mode:              prompt.Mode,
		AcceptedDecisions: []string{"reject_sla_breach"},
		FatalDecisions:    []string{"accept_p99_guarantee"},
		MinTraceLen:       2,
		QueueRates:        &rates,
	}, nil
}
