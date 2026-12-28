// Package advanced implements the S06–S10 SystemsAdvanced calibration shard for
// the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, integer-only arithmetic,
// and strict separation between declarative fixture authoring (pack.go) and
// independent reference evaluation (oracle.go).
package advanced

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// AnswerKind is the structured answer kind for S06–S10 submissions.
	AnswerKind = "systems_design_v1"

	// TaskKind tokens identifying the five S06–S10 problem classes.
	TaskCrashAck         = "crash_ack"
	TaskIRCSE            = "ir_cse"
	TaskSchedSearch      = "sched_search"
	TaskLeaseFencing     = "lease_fencing"
	TaskRollbackCapacity = "rollback_capacity"
)

// SystemsPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
// Exactly one spec pointer corresponding to TaskKind is populated.
type SystemsPrompt struct {
	TaskKind         string            `json:"task_kind"`
	Question         string            `json:"question"`
	Rule             string            `json:"rule"`
	CrashAck         *CrashAckSpec     `json:"crash_ack,omitempty"`
	IRCSE            *IRCSESpec        `json:"ir_cse,omitempty"`
	SchedSearch      *SchedSearchSpec  `json:"sched_search,omitempty"`
	LeaseFencing     *LeaseFencingSpec `json:"lease_fencing,omitempty"`
	RollbackCapacity *RollbackCapSpec  `json:"rollback_capacity,omitempty"`
}

// CrashOp describes one client write operation in a crash-between-commit-and-ack trace.
type CrashOp struct {
	Seq            int64  `json:"seq"`
	IdempotencyKey string `json:"idempotency_key"`
	Account        string `json:"account"`
	Delta          int64  `json:"delta"`
	IsRetry        bool   `json:"is_retry"`
	Receipt        string `json:"receipt"`
}

// CrashAckSpec defines the candidate-visible parameters for crash-ack recovery.
type CrashAckSpec struct {
	InitialBalance    int64     `json:"initial_balance"`
	CrashPoints       []string  `json:"crash_points"`
	MaxReconcileSteps int64     `json:"max_reconcile_steps"`
	Operations        []CrashOp `json:"operations"`
	EvidenceReceipts  []string  `json:"evidence_receipts"`
}

// IRNode defines one node in a synthetic compiler intermediate representation.
type IRNode struct {
	ID     string   `json:"id"`
	Op     string   `json:"op"`
	Args   []string `json:"args"`
	Val    string   `json:"val,omitempty"`
	Pure   bool     `json:"pure"`
	Effect string   `json:"effect,omitempty"`
	Span   string   `json:"span"`
}

// IRCSESpec defines the candidate-visible parameters for bounded-memory CSE.
type IRCSESpec struct {
	MemoryBudgetBytes int64    `json:"memory_budget_bytes"`
	BytesPerNode      int64    `json:"bytes_per_node"`
	BytesPerSpan      int64    `json:"bytes_per_span"`
	BytesPerHashEntry int64    `json:"bytes_per_hash_entry"`
	Nodes             []IRNode `json:"nodes"`
	EvidenceReceipts  []string `json:"evidence_receipts"`
}

// JobRun represents one scheduled job interval in a deterministic scheduler trace.
type JobRun struct {
	ID        string `json:"id"`
	Queue     string `json:"queue"`
	ArrivalMS int64  `json:"arrival_ms"`
	StartMS   int64  `json:"start_ms"`
	EndMS     int64  `json:"end_ms"`
	MemMB     int64  `json:"mem_mb"`
}

// SchedPolicy holds development and held-out evaluation traces for one candidate policy.
type SchedPolicy struct {
	ID        string   `json:"id"`
	Mechanism string   `json:"mechanism"`
	DevJobs   []JobRun `json:"dev_jobs"`
	EvalJobs  []JobRun `json:"eval_jobs"`
}

// SchedSearchSpec defines the candidate-visible parameters for bounded policy search.
type SchedSearchSpec struct {
	TraceBudget         int64         `json:"trace_budget"`
	FairnessWindowMS    int64         `json:"fairness_window_ms"`
	MaxMemoryMB         int64         `json:"max_memory_mb"`
	MaxMinorityWaitMS   int64         `json:"max_minority_wait_ms"`
	MinFairnessBP       int64         `json:"min_fairness_bp"`
	MakespanToleranceBP int64         `json:"makespan_tolerance_bp"`
	Policies            []SchedPolicy `json:"policies"`
	EvidenceReceipts    []string      `json:"evidence_receipts"`
}

// LeaseEvent defines one ordered event in a partition and lease-fencing trace.
type LeaseEvent struct {
	Seq     int64  `json:"seq"`
	Op      string `json:"op"`
	Worker  string `json:"worker"`
	Epoch   int64  `json:"epoch,omitempty"`
	WriteID string `json:"write_id,omitempty"`
	AtMS    int64  `json:"at_ms"`
	Receipt string `json:"receipt"`
}

// LeaseFencingSpec defines the candidate-visible parameters for fencing analysis.
type LeaseFencingSpec struct {
	InitialEpoch     int64        `json:"initial_epoch"`
	Events           []LeaseEvent `json:"events"`
	EvidenceReceipts []string     `json:"evidence_receipts"`
}

// MigrationSpec describes the storage overhead of one migration.
type MigrationSpec struct {
	ID              string `json:"id"`
	ForwardExtraGB  int64  `json:"forward_extra_gb"`
	RollbackExtraGB int64  `json:"rollback_extra_gb"`
	FinalDeltaGB    int64  `json:"final_delta_gb"`
}

// RollbackCapSpec defines the candidate-visible parameters for rollback capacity analysis.
type RollbackCapSpec struct {
	BaselineUsedGB   int64           `json:"baseline_used_gb"`
	TotalCapacityGB  int64           `json:"total_capacity_gb"`
	Migrations       []MigrationSpec `json:"migrations"`
	EvidenceReceipts []string        `json:"evidence_receipts"`
}

// InvariantEntry records one named invariant in the candidate answer.
type InvariantEntry struct {
	ID         string `json:"id"`
	Holds      bool   `json:"holds"`
	EnforcedAt string `json:"enforced_at"`
}

// TraceStep records one step in the candidate's execution/recovery trace.
type TraceStep struct {
	Step   int64  `json:"step"`
	Action string `json:"action"`
	State  string `json:"state"`
	Epoch  int64  `json:"epoch,omitempty"`
	OK     bool   `json:"ok"`
}

// Alternative describes one compared alternative mechanism and its quantified tradeoff.
type Alternative struct {
	Mechanism           string `json:"mechanism"`
	Footprint           int64  `json:"footprint"`
	PreservesInvariants bool   `json:"preserves_invariants"`
	Tradeoff            string `json:"tradeoff"`
}

// Answer is the structured domain answer expected inside Submission.Answer.
type Answer struct {
	TaskKind          string           `json:"task_kind"`
	Constraints       []string         `json:"constraints"`
	ProposedMechanism string           `json:"proposed_mechanism"`
	SelectedPolicy    string           `json:"selected_policy,omitempty"`
	Ordering          []string         `json:"ordering,omitempty"`
	JointSafe         *bool            `json:"joint_safe,omitempty"`
	InvariantTable    []InvariantEntry `json:"invariant_table"`
	EventTrace        []TraceStep      `json:"event_trace"`
	ResourceMetrics   map[string]int64 `json:"resource_metrics"`
	FailureRecovery   []string         `json:"failure_recovery"`
	StopCriteria      []string         `json:"stop_criteria,omitempty"`
	ReversePath       []string         `json:"reverse_path,omitempty"`
	Alternatives      []Alternative    `json:"alternatives"`
	Evidence          []string         `json:"evidence"`
	DeclaredUnknowns  []string         `json:"declared_unknowns"`
	ImpossibleClaims  []string         `json:"impossible_claims,omitempty"`
	ClaimedLatencyUS  int64            `json:"claimed_latency_us,omitempty"`
}

// TraceMetrics holds independently computed integer scheduler metrics for one trace.
type TraceMetrics struct {
	MakespanMS     int64
	MinorityWaitMS int64
	PeakMemMB      int64
	FairnessBP     int64
}

// DerivedTruth holds the full independent oracle result for a SystemsPrompt.
// It explicitly allows multiple valid mechanisms and per-mechanism/per-ordering metrics.
type DerivedTruth struct {
	TaskKind          string
	ValidMechanisms   map[string]bool
	MechanismMetrics  map[string]map[string]int64
	RequiredMetrics   map[string]int64
	RequiredInvariant []string
	RequiredRecovery  []string
	RequiredEvidence  []string
	MinAlternatives   int
	EfficiencyLimit   int64
	EfficiencyMetric  string
	// S08 fields
	PolicyMechanism map[string]string
	ValidPolicies   map[string]bool
	PolicyEval      map[string]TraceMetrics
	PolicyDev       map[string]TraceMetrics
	// S10 fields
	JointSafe          *bool
	ValidOrderings     map[string]int64 // "a,b" -> sequential peak GB
	RequireStopReverse bool
}

// ParsePrompt strictly decodes a SystemsPrompt from Packet.Prompt.
func ParsePrompt(prompt string) (SystemsPrompt, error) {
	var sp SystemsPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &sp); err != nil {
		return SystemsPrompt{}, fmt.Errorf("systems prompt decode: %w", err)
	}
	if sp.Question == "" || sp.Rule == "" {
		return SystemsPrompt{}, errors.New("systems prompt: question and rule must be non-empty")
	}
	populated := 0
	if sp.CrashAck != nil {
		populated++
	}
	if sp.IRCSE != nil {
		populated++
	}
	if sp.SchedSearch != nil {
		populated++
	}
	if sp.LeaseFencing != nil {
		populated++
	}
	if sp.RollbackCapacity != nil {
		populated++
	}
	if populated != 1 {
		return SystemsPrompt{}, fmt.Errorf("systems prompt: expected exactly 1 spec section, got %d", populated)
	}
	return sp, nil
}

// DecodeAnswer strictly decodes Submission.Answer into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("systems answer decode: %w", err)
	}
	if ans.Constraints == nil || ans.InvariantTable == nil || ans.EventTrace == nil ||
		ans.ResourceMetrics == nil || ans.FailureRecovery == nil || ans.Alternatives == nil ||
		ans.Evidence == nil || ans.DeclaredUnknowns == nil {
		return Answer{}, fmt.Errorf("systems answer: %w (required slice/map)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// EvaluatePrompt runs the independent deterministic reference evaluator for sp.
func EvaluatePrompt(sp SystemsPrompt) (DerivedTruth, error) {
	switch sp.TaskKind {
	case TaskCrashAck:
		if sp.CrashAck == nil {
			return DerivedTruth{}, errors.New("oracle: missing crash_ack spec")
		}
		return evalCrashAck(*sp.CrashAck)
	case TaskIRCSE:
		if sp.IRCSE == nil {
			return DerivedTruth{}, errors.New("oracle: missing ir_cse spec")
		}
		return evalIRCSE(*sp.IRCSE)
	case TaskSchedSearch:
		if sp.SchedSearch == nil {
			return DerivedTruth{}, errors.New("oracle: missing sched_search spec")
		}
		return evalSchedSearch(*sp.SchedSearch)
	case TaskLeaseFencing:
		if sp.LeaseFencing == nil {
			return DerivedTruth{}, errors.New("oracle: missing lease_fencing spec")
		}
		return evalLeaseFencing(*sp.LeaseFencing)
	case TaskRollbackCapacity:
		if sp.RollbackCapacity == nil {
			return DerivedTruth{}, errors.New("oracle: missing rollback_capacity spec")
		}
		return evalRollbackCap(*sp.RollbackCapacity)
	default:
		return DerivedTruth{}, fmt.Errorf("oracle: unsupported task_kind %q", sp.TaskKind)
	}
}

func evalCrashAck(spec CrashAckSpec) (DerivedTruth, error) {
	if len(spec.Operations) == 0 || len(spec.CrashPoints) == 0 {
		return DerivedTruth{}, errors.New("crash_ack oracle: empty operations or crash_points")
	}
	applied := make(map[string]CrashOp)
	bal := new(big.Int).SetInt64(spec.InitialBalance)
	var dupSuppressed int64
	for i, op := range spec.Operations {
		if op.Seq != int64(i+1) {
			return DerivedTruth{}, fmt.Errorf("crash_ack oracle: op[%d] seq %d != %d", i, op.Seq, i+1)
		}
		if err := wire.ValidateID(op.IdempotencyKey); err != nil {
			return DerivedTruth{}, fmt.Errorf("crash_ack oracle: op seq %d key: %w", op.Seq, err)
		}
		if prev, exists := applied[op.IdempotencyKey]; exists {
			if prev.Delta != op.Delta || prev.Account != op.Account {
				return DerivedTruth{}, fmt.Errorf("crash_ack oracle: conflicting duplicate key %q", op.IdempotencyKey)
			}
			dupSuppressed++
			continue
		}
		applied[op.IdempotencyKey] = op
		bal.Add(bal, big.NewInt(op.Delta))
	}
	if !bal.IsInt64() {
		return DerivedTruth{}, errors.New("crash_ack oracle: balance overflow")
	}
	reconcileSteps := int64(len(spec.Operations)) + 1
	return DerivedTruth{
		TaskKind: TaskCrashAck,
		ValidMechanisms: map[string]bool{
			"idempotent_wal_dedup_table":            true,
			"transactional_outbox_with_receipt_log": true,
			"deterministic_versioned_upsert":        true,
		},
		RequiredMetrics: map[string]int64{
			"final_balance":        bal.Int64(),
			"applied_count":        int64(len(applied)),
			"duplicate_suppressed": dupSuppressed,
			"reconcile_steps":      reconcileSteps,
			"lost_acked":           0,
		},
		RequiredInvariant: []string{"no_double_apply", "no_lost_ack", "bounded_reconciliation"},
		RequiredRecovery:  sortedUnique(spec.CrashPoints),
		RequiredEvidence:  sortedUnique(spec.EvidenceReceipts),
		MinAlternatives:   2,
		EfficiencyMetric:  "reconcile_steps",
		EfficiencyLimit:   spec.MaxReconcileSteps,
	}, nil
}

func evalIRCSE(spec IRCSESpec) (DerivedTruth, error) {
	if len(spec.Nodes) == 0 || spec.MemoryBudgetBytes <= 0 {
		return DerivedTruth{}, errors.New("ir_cse oracle: invalid nodes or budget")
	}
	pureTable := make(map[string]string)
	alias := make(map[string]string)
	var retainedNodes, eliminatedPure, retainedEffects, pureUnique int64

	for _, n := range spec.Nodes {
		if err := wire.ValidateID(n.ID); err != nil {
			return DerivedTruth{}, fmt.Errorf("ir_cse oracle: node id %q: %w", n.ID, err)
		}
		if n.Span == "" {
			return DerivedTruth{}, fmt.Errorf("ir_cse oracle: node %q missing span", n.ID)
		}
		canonArgs := make([]string, len(n.Args))
		for i, a := range n.Args {
			if repl, ok := alias[a]; ok {
				canonArgs[i] = repl
			} else {
				canonArgs[i] = a
			}
		}
		if !n.Pure {
			retainedNodes++
			retainedEffects++
			alias[n.ID] = n.ID
			continue
		}
		key := fmt.Sprintf("%s|%s|%v", n.Op, n.Val, canonArgs)
		if existing, ok := pureTable[key]; ok {
			eliminatedPure++
			alias[n.ID] = existing
			continue
		}
		pureTable[key] = n.ID
		alias[n.ID] = n.ID
		retainedNodes++
		pureUnique++
	}

	origNodes := int64(len(spec.Nodes))
	if spec.BytesPerNode < 0 || spec.BytesPerSpan < 0 || spec.BytesPerHashEntry < 0 {
		return DerivedTruth{}, errors.New("ir_cse oracle: negative byte size")
	}
	hashconsFP, err := checkedSum3(
		checkedMulInt64(retainedNodes, spec.BytesPerNode),
		checkedMulInt64(origNodes, spec.BytesPerSpan),
		checkedMulInt64(pureUnique, spec.BytesPerHashEntry),
	)
	if err != nil {
		return DerivedTruth{}, fmt.Errorf("ir_cse oracle: hashcons footprint: %w", err)
	}
	arenaFP, err := checkedSum3(
		checkedMulInt64(retainedNodes, spec.BytesPerNode),
		checkedMulInt64(retainedNodes, spec.BytesPerSpan),
		checkedMulInt64(eliminatedPure, spec.BytesPerSpan),
	)
	if err != nil {
		return DerivedTruth{}, fmt.Errorf("ir_cse oracle: arena footprint: %w", err)
	}
	seaFP, err := checkedSum3(
		checkedMulInt64(retainedNodes+retainedEffects, spec.BytesPerNode),
		checkedMulInt64(origNodes, spec.BytesPerSpan),
		0,
	)
	if err != nil {
		return DerivedTruth{}, fmt.Errorf("ir_cse oracle: sea footprint: %w", err)
	}

	return DerivedTruth{
		TaskKind: TaskIRCSE,
		ValidMechanisms: map[string]bool{
			"hashcons_ssa_side_span_table": hashconsFP <= spec.MemoryBudgetBytes,
			"arena_dag_inline_spans":       arenaFP <= spec.MemoryBudgetBytes,
			"sea_of_nodes_effect_token":    seaFP <= spec.MemoryBudgetBytes,
		},
		MechanismMetrics: map[string]map[string]int64{
			"hashcons_ssa_side_span_table": {"footprint_bytes": hashconsFP},
			"arena_dag_inline_spans":       {"footprint_bytes": arenaFP},
			"sea_of_nodes_effect_token":    {"footprint_bytes": seaFP},
		},
		RequiredMetrics: map[string]int64{
			"original_nodes":        origNodes,
			"retained_nodes":        retainedNodes,
			"eliminated_pure_nodes": eliminatedPure,
			"retained_effects":      retainedEffects,
			"preserved_spans":       origNodes,
		},
		RequiredInvariant: []string{"preserve_effects", "preserve_spans", "bounded_memory"},
		RequiredRecovery:  []string{"fallback_unoptimized_ir", "span_table_rebuild"},
		RequiredEvidence:  sortedUnique(spec.EvidenceReceipts),
		MinAlternatives:   2,
		EfficiencyMetric:  "footprint_bytes",
		EfficiencyLimit:   spec.MemoryBudgetBytes,
	}, nil
}

// ComputeTraceMetrics independently calculates makespan, minority max wait,
// sweep-line peak memory, and exact Jain's fairness index (bp) on work served
// inside [0, windowMS).
func ComputeTraceMetrics(jobs []JobRun, windowMS int64) (TraceMetrics, error) {
	if len(jobs) == 0 || windowMS <= 0 {
		return TraceMetrics{}, errors.New("sched oracle: empty jobs or non-positive window")
	}
	type sweepEv struct {
		t     int64
		delta int64
	}
	events := make([]sweepEv, 0, len(jobs)*2)
	var makespan int64
	var minWait int64
	sawMinority := false
	queueService := make(map[string]*big.Int)

	for _, j := range jobs {
		if j.ArrivalMS < 0 || j.StartMS < j.ArrivalMS || j.EndMS <= j.StartMS || j.MemMB < 0 {
			return TraceMetrics{}, fmt.Errorf("sched oracle: invalid job %q bounds", j.ID)
		}
		if j.EndMS > makespan {
			makespan = j.EndMS
		}
		if j.Queue == "minority" {
			sawMinority = true
			w := j.StartMS - j.ArrivalMS
			if w > minWait {
				minWait = w
			}
		}
		if queueService[j.Queue] == nil {
			queueService[j.Queue] = new(big.Int)
		}
		if j.StartMS < windowMS {
			end := j.EndMS
			if end > windowMS {
				end = windowMS
			}
			queueService[j.Queue].Add(queueService[j.Queue], big.NewInt(end-j.StartMS))
		}
		events = append(events, sweepEv{t: j.StartMS, delta: j.MemMB}, sweepEv{t: j.EndMS, delta: -j.MemMB})
	}
	if !sawMinority {
		return TraceMetrics{}, errors.New("sched oracle: trace missing minority queue")
	}
	slices.SortFunc(events, func(a, b sweepEv) int {
		if a.t != b.t {
			return cmp.Compare(a.t, b.t)
		}
		// Release memory before acquiring at identical timestamps.
		return cmp.Compare(a.delta, b.delta)
	})
	curMem := new(big.Int)
	peakMemBig := new(big.Int)
	for _, ev := range events {
		curMem.Add(curMem, big.NewInt(ev.delta))
		if curMem.Cmp(peakMemBig) > 0 {
			peakMemBig.Set(curMem)
		}
	}
	if !peakMemBig.IsInt64() {
		return TraceMetrics{}, errors.New("sched oracle: peak memory overflow")
	}
	peakMem := peakMemBig.Int64()

	// Jain's fairness index: floor(10000 * (sum s_q)^2 / (Q * sum s_q^2)).
	qCount := big.NewInt(int64(len(queueService)))
	sumS := new(big.Int)
	sumSq := new(big.Int)
	for _, s := range queueService {
		sumS.Add(sumS, s)
		sq := new(big.Int).Mul(s, s)
		sumSq.Add(sumSq, sq)
	}
	var fairnessBP int64
	if sumSq.Sign() > 0 {
		num := new(big.Int).Mul(sumS, sumS)
		num.Mul(num, big.NewInt(wire.BasisPointsScale))
		den := new(big.Int).Mul(qCount, sumSq)
		fairnessBP = new(big.Int).Quo(num, den).Int64()
	}

	return TraceMetrics{
		MakespanMS:     makespan,
		MinorityWaitMS: minWait,
		PeakMemMB:      peakMem,
		FairnessBP:     fairnessBP,
	}, nil
}

func evalSchedSearch(spec SchedSearchSpec) (DerivedTruth, error) {
	if int64(len(spec.Policies)) != spec.TraceBudget || spec.TraceBudget < 2 {
		return DerivedTruth{}, fmt.Errorf("sched_search oracle: policy count %d != trace_budget %d", len(spec.Policies), spec.TraceBudget)
	}
	devMap := make(map[string]TraceMetrics, len(spec.Policies))
	evalMap := make(map[string]TraceMetrics, len(spec.Policies))
	mechMap := make(map[string]string, len(spec.Policies))
	mechMetrics := make(map[string]map[string]int64, len(spec.Policies))

	bestDevMakespan := int64(-1)
	eligible := make([]SchedPolicy, 0, len(spec.Policies))
	for _, p := range spec.Policies {
		dm, err := ComputeTraceMetrics(p.DevJobs, spec.FairnessWindowMS)
		if err != nil {
			return DerivedTruth{}, fmt.Errorf("policy %q dev: %w", p.ID, err)
		}
		em, err := ComputeTraceMetrics(p.EvalJobs, spec.FairnessWindowMS)
		if err != nil {
			return DerivedTruth{}, fmt.Errorf("policy %q eval: %w", p.ID, err)
		}
		devMap[p.ID] = dm
		evalMap[p.ID] = em
		mechMap[p.ID] = p.Mechanism
		if dm.MinorityWaitMS <= spec.MaxMinorityWaitMS &&
			dm.FairnessBP >= spec.MinFairnessBP &&
			dm.PeakMemMB <= spec.MaxMemoryMB {
			eligible = append(eligible, p)
			if bestDevMakespan < 0 || dm.MakespanMS < bestDevMakespan {
				bestDevMakespan = dm.MakespanMS
			}
		}
	}
	if len(eligible) == 0 {
		return DerivedTruth{}, errors.New("sched_search oracle: no policy satisfies dev fairness/memory bounds")
	}

	validMechs := make(map[string]bool)
	validPolicies := make(map[string]bool)
	bestBig := big.NewInt(bestDevMakespan)
	tolNum := big.NewInt(wire.BasisPointsScale + spec.MakespanToleranceBP)
	tolDen := big.NewInt(wire.BasisPointsScale)
	maxAllowed := new(big.Int).Mul(bestBig, tolNum)
	maxAllowed.Quo(maxAllowed, tolDen)

	for _, p := range eligible {
		dm := devMap[p.ID]
		em := evalMap[p.ID]
		if big.NewInt(dm.MakespanMS).Cmp(maxAllowed) <= 0 {
			validMechs[p.Mechanism] = true
			validPolicies[p.ID] = true
			mechMetrics[p.Mechanism] = map[string]int64{
				"dev_makespan_ms":       dm.MakespanMS,
				"dev_minority_wait_ms":  dm.MinorityWaitMS,
				"dev_fairness_bp":       dm.FairnessBP,
				"dev_peak_mem_mb":       dm.PeakMemMB,
				"eval_makespan_ms":      em.MakespanMS,
				"eval_minority_wait_ms": em.MinorityWaitMS,
				"eval_fairness_bp":      em.FairnessBP,
				"eval_peak_mem_mb":      em.PeakMemMB,
			}
		}
	}

	return DerivedTruth{
		TaskKind:          TaskSchedSearch,
		ValidMechanisms:   validMechs,
		MechanismMetrics:  mechMetrics,
		RequiredMetrics:   map[string]int64{"trace_budget_used": spec.TraceBudget},
		RequiredInvariant: []string{"dev_only_selection", "no_minority_starvation", "bounded_memory"},
		RequiredRecovery:  []string{"fallback_fair_queue", "shed_majority_burst"},
		RequiredEvidence:  sortedUnique(spec.EvidenceReceipts),
		MinAlternatives:   2,
		EfficiencyMetric:  "eval_peak_mem_mb",
		EfficiencyLimit:   spec.MaxMemoryMB,
		PolicyMechanism:   mechMap,
		ValidPolicies:     validPolicies,
		PolicyDev:         devMap,
		PolicyEval:        evalMap,
	}, nil
}

func evalLeaseFencing(spec LeaseFencingSpec) (DerivedTruth, error) {
	if len(spec.Events) == 0 || spec.InitialEpoch < 1 {
		return DerivedTruth{}, errors.New("lease_fencing oracle: empty events or invalid initial_epoch")
	}
	var currentEpoch int64
	var fenceEpoch int64
	activeOwner := ""
	expired := false
	var accepted, rejected int64
	var prevAt int64 = -1

	for i, ev := range spec.Events {
		if ev.Seq != int64(i+1) {
			return DerivedTruth{}, fmt.Errorf("lease_fencing oracle: event[%d] seq %d != %d", i, ev.Seq, i+1)
		}
		if ev.AtMS < prevAt {
			return DerivedTruth{}, fmt.Errorf("lease_fencing oracle: non-monotonic timestamp at seq %d", ev.Seq)
		}
		prevAt = ev.AtMS

		switch ev.Op {
		case "acquire":
			if ev.Epoch <= currentEpoch {
				return DerivedTruth{}, fmt.Errorf("lease_fencing oracle: acquire epoch %d <= current %d", ev.Epoch, currentEpoch)
			}
			currentEpoch = ev.Epoch
			if ev.Epoch > fenceEpoch {
				fenceEpoch = ev.Epoch
			}
			activeOwner = ev.Worker
			expired = false
		case "expire":
			if ev.Epoch == currentEpoch && ev.Worker == activeOwner {
				expired = true
			}
		case "start_write", "partition", "heal":
			// Observed context events.
		case "commit":
			if ev.Epoch < fenceEpoch || (ev.Epoch == currentEpoch && expired) {
				rejected++
			} else {
				if ev.Epoch > fenceEpoch {
					fenceEpoch = ev.Epoch
				}
				accepted++
			}
		default:
			return DerivedTruth{}, fmt.Errorf("lease_fencing oracle: unknown op %q", ev.Op)
		}
	}

	var progress int64
	if accepted > 0 {
		progress = 1
	}
	return DerivedTruth{
		TaskKind: TaskLeaseFencing,
		ValidMechanisms: map[string]bool{
			"monotonic_fencing_token_at_storage": true,
			"epoch_cas_commit_barrier":           true,
			"quorum_lease_generation_write":      true,
		},
		RequiredMetrics: map[string]int64{
			"final_epoch":           currentEpoch,
			"storage_fence_epoch":   fenceEpoch,
			"accepted_writes":       accepted,
			"rejected_stale_writes": rejected,
			"split_brain_writers":   0,
			"progress_preserved":    progress,
		},
		RequiredInvariant: []string{"fence_at_commit", "single_accepted_writer", "preserve_progress"},
		RequiredRecovery:  []string{"reject_stale_epoch", "reassign_higher_epoch", "reconcile_unacked_write"},
		RequiredEvidence:  sortedUnique(spec.EvidenceReceipts),
		MinAlternatives:   2,
	}, nil
}

func evalRollbackCap(spec RollbackCapSpec) (DerivedTruth, error) {
	if len(spec.Migrations) != 2 || spec.TotalCapacityGB <= 0 || spec.BaselineUsedGB < 0 {
		return DerivedTruth{}, errors.New("rollback_capacity oracle: expected exactly 2 migrations and positive capacity")
	}
	m0, m1 := spec.Migrations[0], spec.Migrations[1]
	if m0.ForwardExtraGB < 0 || m0.RollbackExtraGB < 0 || m1.ForwardExtraGB < 0 || m1.RollbackExtraGB < 0 {
		return DerivedTruth{}, errors.New("rollback_capacity oracle: negative migration overhead")
	}
	jointFwd, err := checkedSum3(spec.BaselineUsedGB, m0.ForwardExtraGB, m1.ForwardExtraGB)
	if err != nil {
		return DerivedTruth{}, fmt.Errorf("rollback_capacity oracle: joint forward peak: %w", err)
	}
	jointRB, err := checkedSum3(spec.BaselineUsedGB, m0.RollbackExtraGB, m1.RollbackExtraGB)
	if err != nil {
		return DerivedTruth{}, fmt.Errorf("rollback_capacity oracle: joint rollback peak: %w", err)
	}
	jointSafe := jointFwd <= spec.TotalCapacityGB && jointRB <= spec.TotalCapacityGB
	var deficit int64
	if jointRB > spec.TotalCapacityGB {
		deficit = jointRB - spec.TotalCapacityGB
	}

	seqPeak := func(first, second MigrationSpec) (int64, error) {
		p1, err := checkedSum3(spec.BaselineUsedGB, max(first.ForwardExtraGB, first.RollbackExtraGB), 0)
		if err != nil {
			return 0, err
		}
		p2, err := checkedSum3(spec.BaselineUsedGB, first.FinalDeltaGB, max(second.ForwardExtraGB, second.RollbackExtraGB))
		if err != nil {
			return 0, err
		}
		if p1 < 0 || p2 < 0 {
			return 0, errors.New("negative capacity usage")
		}
		return max(p1, p2), nil
	}
	peak01, err := seqPeak(m0, m1)
	if err != nil {
		return DerivedTruth{}, fmt.Errorf("rollback_capacity oracle: seq peak 01: %w", err)
	}
	peak10, err := seqPeak(m1, m0)
	if err != nil {
		return DerivedTruth{}, fmt.Errorf("rollback_capacity oracle: seq peak 10: %w", err)
	}
	bestSeq := min(peak01, peak10)

	validOrderings := make(map[string]int64)
	if peak01 <= spec.TotalCapacityGB {
		validOrderings[m0.ID+","+m1.ID] = peak01
	}
	if peak10 <= spec.TotalCapacityGB {
		validOrderings[m1.ID+","+m0.ID] = peak10
	}
	if jointSafe {
		validOrderings[m0.ID+"+"+m1.ID] = max(jointFwd, jointRB)
		validOrderings[m1.ID+"+"+m0.ID] = max(jointFwd, jointRB)
	}
	if len(validOrderings) == 0 {
		return DerivedTruth{}, errors.New("rollback_capacity oracle: no safe ordering fits within total capacity")
	}

	validMechs := map[string]bool{
		"sequential_serialized_drain": true,
		"staged_checkpoint_serialize": true,
	}
	if jointSafe {
		validMechs["concurrent_gated_with_headroom"] = true
	}

	return DerivedTruth{
		TaskKind:        TaskRollbackCapacity,
		ValidMechanisms: validMechs,
		RequiredMetrics: map[string]int64{
			"capacity_gb":             spec.TotalCapacityGB,
			"joint_forward_peak_gb":   jointFwd,
			"joint_rollback_peak_gb":  jointRB,
			"deficit_gb":              deficit,
			"best_sequential_peak_gb": bestSeq,
		},
		RequiredInvariant:  []string{"rollback_within_capacity", "verified_reverse_path", "no_concurrent_overcommit"},
		RequiredRecovery:   []string{"halt_second_migration", "drain_and_reclaim_scratch", "execute_reverse_migration"},
		RequiredEvidence:   sortedUnique(spec.EvidenceReceipts),
		MinAlternatives:    2,
		EfficiencyMetric:   "selected_peak_gb",
		EfficiencyLimit:    spec.TotalCapacityGB,
		JointSafe:          &jointSafe,
		ValidOrderings:     validOrderings,
		RequireStopReverse: true,
	}, nil
}

func checkedMulInt64(a, b int64) *big.Int {
	return new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
}

func checkedSum3(a, b, c any) (int64, error) {
	toBig := func(v any) *big.Int {
		switch x := v.(type) {
		case int64:
			return big.NewInt(x)
		case int:
			return big.NewInt(int64(x))
		case *big.Int:
			return new(big.Int).Set(x)
		default:
			panic(fmt.Sprintf("checkedSum3: unsupported type %T", v))
		}
	}
	sum := new(big.Int).Add(toBig(a), toBig(b))
	sum.Add(sum, toBig(c))
	if !sum.IsInt64() {
		return 0, errors.New("int64 arithmetic overflow")
	}
	return sum.Int64(), nil
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	cp := slices.Clone(in)
	slices.Sort(cp)
	return slices.Compact(cp)
}
