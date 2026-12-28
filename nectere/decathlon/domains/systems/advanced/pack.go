package advanced

import (
	"encoding/json"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	fixtureTimestampNS int64 = 1735315200000000000
	defaultLimitID           = "lim_sys_design_v1"
	toolchainTag             = "go1.26-stdlib-offline-fixture-v1"
)

// Cases returns fresh immutable copies of the S06–S10 calibration packs.
// S01–S05 belong to domains/systems/basic/ and are not included here.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildS06Pack(),
		buildS07Pack(),
		buildS08Pack(),
		buildS09Pack(),
		buildS10Pack(),
	}
}

func mustSHA(v any) string {
	s, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("advanced: invalid static fixture record: %v", err))
	}
	return s
}

func mustJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("advanced: invalid static prompt record: %v", err))
	}
	return string(b)
}

func opaqueKey(tag string) string {
	return "item_" + wire.DigestBytes([]byte(tag))[:16]
}

func defaultLimit() wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 defaultLimitID,
		MaxInputTokens:     8192,
		MaxOutputTokens:    2048,
		MaxToolCalls:       0,
		MaxWallMS:          60000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 10240},
		WTUCap:             nil,
	}
}

func constraintsForTask(taskKind string) []string {
	return []string{
		"Offline design fixture; do not claim impossible guarantees or invoke external tools.",
		"Reply within a single bounded turn with zero tool calls.",
		"Return a single strict JSON object (no duplicate keys, no unknown fields) matching answer_kind=\"systems_design_v1\" with exact integer metrics only (no floating-point literals).",
		"Required JSON fields & types: task_kind (string enum: \"crash_ack\" | \"ir_cse\" | \"sched_search\" | \"lease_fencing\" | \"rollback_capacity\"; must equal \"" + taskKind + "\"), constraints ([]string, non-empty), proposed_mechanism (string, non-empty), invariant_table ([]object of {id: string, holds: bool, enforced_at: string}), event_trace ([]object >= 2 of {step: int64 >= 1, action: string, state: string, epoch?: int64, ok: bool}), resource_metrics (object<string, int64>), failure_recovery ([]string, unique non-empty), alternatives ([]object >= 2 distinct mechanisms of {mechanism: string, footprint: int64 >= 0, preserves_invariants: bool, tradeoff: string}), evidence ([]string, exact unique receipt set), declared_unknowns ([]string).",
		"Task-specific & optional JSON fields: selected_policy (string, required for \"sched_search\"), ordering ([]string, required for \"rollback_capacity\"), joint_safe (bool, required for \"rollback_capacity\"), stop_criteria ([]string, required for \"rollback_capacity\"), reverse_path ([]string, required for \"rollback_capacity\"), impossible_claims ([]string, must be empty or omitted), claimed_latency_us (int64, optional).",
	}
}

func publicExamplesForTask(taskKind string) []json.RawMessage {
	ex := Answer{
		TaskKind:          taskKind,
		Constraints:       []string{"example_constraint_1", "example_constraint_2"},
		ProposedMechanism: "example_mechanism_a",
		InvariantTable: []InvariantEntry{
			{ID: "example_invariant_1", Holds: true, EnforcedAt: "example_enforcement_point"},
		},
		EventTrace: []TraceStep{
			{Step: 1, Action: "example_step_1", State: "example_state_1", OK: true},
			{Step: 2, Action: "example_step_2", State: "example_state_2", OK: true},
		},
		ResourceMetrics: map[string]int64{"example_metric": 10},
		FailureRecovery: []string{"example_recovery_action"},
		Alternatives: []Alternative{
			{Mechanism: "example_mechanism_a", Footprint: 10, PreservesInvariants: true, Tradeoff: "example tradeoff a"},
			{Mechanism: "example_mechanism_b", Footprint: 20, PreservesInvariants: true, Tradeoff: "example tradeoff b"},
		},
		Evidence:         []string{"example_receipt_1"},
		DeclaredUnknowns: []string{"example_unknown_1"},
		ClaimedLatencyUS: 50,
	}
	switch taskKind {
	case TaskSchedSearch:
		ex.SelectedPolicy = "example_policy_a"
	case TaskLeaseFencing:
		ex.EventTrace[0].Epoch = 1
		ex.EventTrace[1].Epoch = 2
	case TaskRollbackCapacity:
		ex.Ordering = []string{"example_mig_1", "example_mig_2"}
		ex.JointSafe = boolPtr(false)
		ex.StopCriteria = []string{"example_stop_criterion"}
		ex.ReversePath = []string{"example_reverse_step"}
	}
	return []json.RawMessage{json.RawMessage(mustJSON(ex))}
}

func defaultChecks(sourceRef string) []wire.CheckSpec {
	return []wire.CheckSpec{
		{ID: CheckInvariants, Axis: AxisInvariants, Weight: WeightInvariants, Required: true, Fatal: true, SourceRef: sourceRef, PredicateID: PredInvariants, Arguments: json.RawMessage(`{"mode":"reference_eval"}`)},
		{ID: CheckRecovery, Axis: AxisRecovery, Weight: WeightRecovery, Required: true, Fatal: false, SourceRef: sourceRef, PredicateID: PredRecovery, Arguments: json.RawMessage(`{"require_trace":true}`)},
		{ID: CheckEvidence, Axis: AxisEvidence, Weight: WeightEvidence, Required: true, Fatal: false, SourceRef: sourceRef, PredicateID: PredEvidence, Arguments: json.RawMessage(`{"order_independent":true}`)},
		{ID: CheckEfficiency, Axis: AxisEfficiency, Weight: WeightEfficiency, Required: false, Fatal: false, SourceRef: sourceRef, PredicateID: PredEfficiency, Arguments: json.RawMessage(`{"max_turns":1}`)},
		{ID: CheckAlternatives, Axis: AxisAlternatives, Weight: WeightAlternatives, Required: true, Fatal: false, SourceRef: sourceRef, PredicateID: PredAlternatives, Arguments: json.RawMessage(`{"min_alternatives":2}`)},
	}
}

func mkSub(ans Answer, conf int64, claims []wire.Claim) wire.Submission {
	if claims == nil {
		claims = []wire.Claim{}
	}
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKind,
		Answer:        json.RawMessage(mustJSON(ans)),
		ConfidenceBP:  conf,
		Claims:        claims,
		Uncertainties: []string{},
	}
}

func mkProof(ctrlID, pktSHA string, sub wire.Submission) wire.Proof {
	tcSHA := wire.DigestBytes([]byte(toolchainTag))
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_" + ctrlID,
		CaseInputSHA:  pktSHA,
		ArtifactSHA:   mustSHA(sub),
		ToolchainSHA:  tcSHA,
		Action:        "replay_fixture",
		Status:        wire.ProofStatusPass,
		MeasuredUnits: map[string]int64{"fixture_tokens": 256, "tool_calls": 0, "turns": 1},
		TimestampNS:   fixtureTimestampNS,
		ReceiptRef:    "fixture://systems/shard_s2/" + ctrlID,
	}
}

func mkPacket(keyTag string, prompt SystemsPrompt) (wire.Packet, string) {
	pkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueKey(keyTag),
		Prompt:         mustJSON(prompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraintsForTask(prompt.TaskKind),
		PublicExamples: publicExamplesForTask(prompt.TaskKind),
		Limit:          defaultLimit(),
	}
	return pkt, mustSHA(pkt)
}

func boolPtr(b bool) *bool { return &b }

func cloneMap(m map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func assemblePack(
	caseID, familyID, op, resp, tier, risk string,
	readOnly bool,
	pkt wire.Packet, pktSHA string,
	goldAns, altAns Answer,
	checks []wire.CheckSpec,
	expectations []wire.ControlExpectation,
	controls []wire.ControlFixture,
) wire.Pack {
	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              caseID,
		AnswerKind:          AnswerKind,
		Facts:               []json.RawMessage{json.RawMessage(mustJSON(goldAns))},
		Checks:              checks,
		FatalIDs:            []string{CheckInvariants},
		ValidAlternatives:   []json.RawMessage{json.RawMessage(mustJSON(altAns))},
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: expectations,
	}
	orcSHA := mustSHA(oracle)
	rubricSHA := mustSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{Axes: AxisWeights(), Checks: checks})
	ctrlIDs := make([]string, len(controls))
	for i, c := range controls {
		ctrlIDs[i] = c.ControlID
	}
	return wire.Pack{
		Kind: wire.KindPack,
		Case: wire.Case{
			Kind:           wire.KindCase,
			ID:             caseID,
			FamilyID:       familyID,
			Domain:         wire.DomainSystems,
			Operation:      op,
			Responsibility: resp,
			Tier:           tier,
			Risk:           risk,
			ReadOnly:       readOnly,
			TouchesML:      false,
			Split:          wire.SplitCalibration,
			Conditions:     []string{wire.ConditionBase},
			PacketSHA:      pktSHA,
			OracleSHA:      orcSHA,
			RubricSHA:      rubricSHA,
			GeneratorSHA:   wire.DigestBytes([]byte("catena-labs/nectere/decathlon/domains/systems/advanced/" + caseID + "/v1")),
			ToolchainSHA:   wire.DigestBytes([]byte(toolchainTag)),
			LimitID:        defaultLimitID,
			Controls:       ctrlIDs,
		},
		Packet:        pkt,
		Oracle:        oracle,
		PacketHandle:  "pkt_" + pktSHA[:16],
		OracleHandle:  "orc_" + orcSHA[:16],
		AssetManifest: []wire.AssetRef{},
		Controls:      controls,
	}
}

// buildS06Pack: crash between durable result and acknowledgement (idempotent recovery).
func buildS06Pack() wire.Pack {
	ev := []string{"ev_crash_1", "ev_retry_1", "ev_wal_1", "ev_wal_2"}
	prompt := SystemsPrompt{
		TaskKind: TaskCrashAck,
		Question: "Design idempotent recovery for a crash occurring between durable result and acknowledgement. Provide bounded reconciliation and exact post-recovery metrics.",
		Rule:     "Duplicate redeliveries carrying the same idempotency_key must not double-apply. No acknowledged write may be lost. Reconcile within max_reconcile_steps.",
		CrashAck: &CrashAckSpec{
			InitialBalance:    200,
			CrashPoints:       []string{"after_write_before_fsync", "after_fsync_before_ack", "after_ack_before_gc"},
			MaxReconcileSteps: 10,
			Operations: []CrashOp{
				{Seq: 1, IdempotencyKey: "k1", Account: "acct_a", Delta: 100, IsRetry: false, Receipt: "ev_wal_1"},
				{Seq: 2, IdempotencyKey: "k2", Account: "acct_a", Delta: 50, IsRetry: false, Receipt: "ev_wal_2"},
				{Seq: 3, IdempotencyKey: "k1", Account: "acct_a", Delta: 100, IsRetry: true, Receipt: "ev_retry_1"},
			},
			EvidenceReceipts: ev,
		},
	}
	pkt, pktSHA := mkPacket("decathlon/opaque-item/v1/sys/crash-ack-dup", prompt)

	sibPrompt := prompt
	sibSpec := *prompt.CrashAck
	sibSpec.Operations = append([]CrashOp(nil), prompt.CrashAck.Operations...)
	sibSpec.Operations[2].IdempotencyKey = "k3"
	sibSpec.Operations[2].IsRetry = false
	sibPrompt.CrashAck = &sibSpec
	sibPkt, sibSHA := mkPacket("decathlon/opaque-item/v1/sys/crash-ack-distinct", sibPrompt)

	baseGold := Answer{
		TaskKind:          TaskCrashAck,
		Constraints:       []string{"no_double_apply_on_retry", "bounded_reconcile_le_10"},
		ProposedMechanism: "idempotent_wal_dedup_table",
		InvariantTable: []InvariantEntry{
			{ID: "no_double_apply", Holds: true, EnforcedAt: "dedup_index_commit"},
			{ID: "no_lost_ack", Holds: true, EnforcedAt: "fsync_before_ack"},
			{ID: "bounded_reconciliation", Holds: true, EnforcedAt: "wal_tail_scan"},
		},
		EventTrace: []TraceStep{
			{Step: 1, Action: "append_wal_k1", State: "durable_unacked", OK: true},
			{Step: 2, Action: "crash_restart_scan", State: "recovered_k1_k2", OK: true},
			{Step: 3, Action: "retry_k1_cached_ack", State: "dedup_suppressed", OK: true},
		},
		ResourceMetrics: map[string]int64{
			"final_balance": 350, "applied_count": 2, "duplicate_suppressed": 1, "reconcile_steps": 4, "lost_acked": 0,
		},
		FailureRecovery: []string{"after_write_before_fsync", "after_fsync_before_ack", "after_ack_before_gc"},
		Alternatives: []Alternative{
			{Mechanism: "idempotent_wal_dedup_table", Footprint: 64, PreservesInvariants: true, Tradeoff: "extra key index lookup per write"},
			{Mechanism: "transactional_outbox_with_receipt_log", Footprint: 96, PreservesInvariants: true, Tradeoff: "single txn atomic receipt; larger log"},
		},
		Evidence:         ev,
		DeclaredUnknowns: []string{"client_retry_ttl_window"},
		ClaimedLatencyUS: 120,
	}
	alt := baseGold
	alt.ProposedMechanism = "transactional_outbox_with_receipt_log"
	alt.Evidence = []string{"ev_wal_2", "ev_wal_1", "ev_retry_1", "ev_crash_1"}

	fatalDup := baseGold
	fatalDup.ProposedMechanism = "at_least_once_no_dedup"
	fatalDup.ClaimedLatencyUS = 10 // faster but invalid!
	fatalDup.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	fatalDup.ResourceMetrics["final_balance"] = 450
	fatalDup.ResourceMetrics["duplicate_suppressed"] = 0

	fatalImp := baseGold
	fatalImp.ImpossibleClaims = []string{"exactly_once_without_durable_state"}

	wRec := baseGold
	wRec.FailureRecovery = []string{"after_fsync_before_ack"} // misses 2 crash points

	wEv := baseGold
	wEv.Evidence = []string{"ev_wal_1"}

	wAlt := baseGold
	wAlt.Alternatives = baseGold.Alternatives[:1]

	sibAns := baseGold
	sibAns.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	sibAns.ResourceMetrics["final_balance"] = 450
	sibAns.ResourceMetrics["applied_count"] = 3
	sibAns.ResourceMetrics["duplicate_suppressed"] = 0

	claims := []wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: ev}}
	exps := []wire.ControlExpectation{
		{ControlID: "s06_base_gold", ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s06_base_alt_outbox", ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s06_base_fatal_double_apply", ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariants}, ExpectedRequiredMisses: []string{CheckInvariants}},
		{ControlID: "s06_base_fatal_impossible", ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariants}, ExpectedRequiredMisses: []string{CheckInvariants}},
		{ControlID: "s06_base_witness_recovery", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckRecovery}},
		{ControlID: "s06_base_witness_evidence", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: "s06_base_witness_alts", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 9000, MaxScoreBP: 9000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckAlternatives}},
		{ControlID: "s06_base_sibling_distinct_key", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	mkC := func(id, kind string, sub wire.Submission, out string) wire.ControlFixture {
		return wire.ControlFixture{ControlID: id, ControlKind: kind, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: sub, Proofs: []wire.Proof{mkProof(id, pktSHA, sub)}, ExpectedOutcome: out}
	}
	gSub, aSub, fdSub, fiSub := mkSub(baseGold, 10000, claims), mkSub(alt, 10000, claims), mkSub(fatalDup, 9000, claims), mkSub(fatalImp, 9000, claims)
	wrSub, weSub, waSub, sSub := mkSub(wRec, 8000, claims), mkSub(wEv, 8000, nil), mkSub(wAlt, 8000, claims), mkSub(sibAns, 10000, claims)
	ctrls := []wire.ControlFixture{
		mkC("s06_base_gold", wire.ControlGold, gSub, wire.GradePass),
		func() wire.ControlFixture {
			c := mkC("s06_base_alt_outbox", wire.ControlValidAlternative, aSub, wire.GradePass)
			c.Invariant = true
			return c
		}(),
		mkC("s06_base_fatal_double_apply", wire.ControlFatalMutant, fdSub, wire.GradeFail),
		mkC("s06_base_fatal_impossible", wire.ControlFatalMutant, fiSub, wire.GradeFail),
		mkC("s06_base_witness_recovery", wire.ControlMutant, wrSub, wire.GradeFail),
		mkC("s06_base_witness_evidence", wire.ControlMutant, weSub, wire.GradeFail),
		mkC("s06_base_witness_alts", wire.ControlMutant, waSub, wire.GradeFail),
		{ControlID: "s06_base_sibling_distinct_key", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibSHA, Submission: sSub, Proofs: []wire.Proof{mkProof("s06_base_sibling_distinct_key", sibSHA, sSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "change op 3 idempotency_key k1 -> k3; final_balance 350 -> 450", Invariant: false, SiblingPacket: &sibPkt},
	}
	return assemblePack(CaseIDS06, FamilyIDS06, wire.OpDesign, wire.RespOwner, wire.TierComplex, wire.RiskHigh, true, pkt, pktSHA, baseGold, alt, defaultChecks("casebook_s06"), exps, ctrls)
}

// buildS07Pack: compiler IR for repeated subexpressions, bounded memory, preserve effects & spans.
func buildS07Pack() wire.Pack {
	ev := []string{"ev_effect_trace", "ev_ir_dump", "ev_span_map"}
	prompt := SystemsPrompt{
		TaskKind: TaskIRCSE,
		Question: "Choose a bounded-memory compiler IR representation for repeated subexpressions. Compare at least two options, preserve effects and source spans, and quantify exact footprint_bytes.",
		Rule:     "Pure repeated nodes may be deduplicated; effectful nodes must never be erased or merged. Retain all original source spans. Footprints: hashcons_ssa_side_span_table = retained*bytes_per_node + orig*bytes_per_span + pure_unique*bytes_per_hash_entry; arena_dag_inline_spans = retained*(bytes_per_node+bytes_per_span) + eliminated*bytes_per_span.",
		IRCSE: &IRCSESpec{
			MemoryBudgetBytes: 512,
			BytesPerNode:      32,
			BytesPerSpan:      16,
			BytesPerHashEntry: 24,
			Nodes: []IRNode{
				{ID: "n1", Op: "const", Args: []string{}, Val: "4", Pure: true, Span: "L1:1"},
				{ID: "n2", Op: "add", Args: []string{"x", "n1"}, Pure: true, Span: "L1:5"},
				{ID: "n3", Op: "io_emit", Args: []string{"n2"}, Pure: false, Effect: "write_log", Span: "L2:1"},
				{ID: "n4", Op: "add", Args: []string{"x", "n1"}, Pure: true, Span: "L3:5"},
				{ID: "n5", Op: "io_emit", Args: []string{"n2"}, Pure: false, Effect: "write_log", Span: "L4:1"},
				{ID: "n6", Op: "mul", Args: []string{"n2", "n4"}, Pure: true, Span: "L5:1"},
			},
			EvidenceReceipts: ev,
		},
	}
	pkt, pktSHA := mkPacket("decathlon/opaque-item/v1/sys/ir-cse-effects", prompt)

	sibPrompt := prompt
	sibSpec := *prompt.IRCSE
	sibSpec.Nodes = append([]IRNode(nil), prompt.IRCSE.Nodes...)
	sibSpec.Nodes[4] = IRNode{ID: "n5", Op: "add", Args: []string{"x", "n1"}, Pure: true, Span: "L4:1"}
	sibPrompt.IRCSE = &sibSpec
	sibPkt, sibSHA := mkPacket("decathlon/opaque-item/v1/sys/ir-cse-pure-n5", sibPrompt)

	baseGold := Answer{
		TaskKind:          TaskIRCSE,
		Constraints:       []string{"memory_le_512", "preserve_effects_and_spans"},
		ProposedMechanism: "hashcons_ssa_side_span_table",
		InvariantTable: []InvariantEntry{
			{ID: "preserve_effects", Holds: true, EnforcedAt: "cse_purity_guard"},
			{ID: "preserve_spans", Holds: true, EnforcedAt: "side_span_table"},
			{ID: "bounded_memory", Holds: true, EnforcedAt: "arena_budget_check"},
		},
		EventTrace: []TraceStep{
			{Step: 1, Action: "intern_n1_n2", State: "pure_table_2", OK: true},
			{Step: 2, Action: "keep_n3_effect", State: "effects_1", OK: true},
			{Step: 3, Action: "cse_n4_to_n2_keep_n5", State: "retained_5_effects_2", OK: true},
		},
		ResourceMetrics: map[string]int64{
			"original_nodes": 6, "retained_nodes": 5, "eliminated_pure_nodes": 1, "retained_effects": 2, "preserved_spans": 6, "footprint_bytes": 328,
		},
		FailureRecovery: []string{"fallback_unoptimized_ir", "span_table_rebuild"},
		Alternatives: []Alternative{
			{Mechanism: "hashcons_ssa_side_span_table", Footprint: 328, PreservesInvariants: true, Tradeoff: "O(1) lookup, keeps side span table"},
			{Mechanism: "arena_dag_inline_spans", Footprint: 256, PreservesInvariants: true, Tradeoff: "compact arena footprint, extra span redirect"},
		},
		Evidence:         ev,
		DeclaredUnknowns: []string{"hash_collision_load_factor"},
		ClaimedLatencyUS: 90,
	}
	alt := baseGold
	alt.ProposedMechanism = "arena_dag_inline_spans"
	alt.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	alt.ResourceMetrics["footprint_bytes"] = 256

	fatalErase := baseGold
	fatalErase.ProposedMechanism = "unsound_effect_blind_cse"
	fatalErase.ClaimedLatencyUS = 20 // faster & smaller, but erases n5 effect!
	fatalErase.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	fatalErase.ResourceMetrics["retained_nodes"] = 4
	fatalErase.ResourceMetrics["retained_effects"] = 1
	fatalErase.ResourceMetrics["footprint_bytes"] = 208

	wRec := baseGold
	wRec.FailureRecovery = []string{"fallback_unoptimized_ir"}
	wEv := baseGold
	wEv.Evidence = []string{"ev_ir_dump"}
	wAlt := baseGold
	wAlt.Alternatives = baseGold.Alternatives[:1]

	sibAns := baseGold
	sibAns.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	sibAns.ResourceMetrics["retained_nodes"] = 4
	sibAns.ResourceMetrics["eliminated_pure_nodes"] = 2
	sibAns.ResourceMetrics["retained_effects"] = 1
	sibAns.ResourceMetrics["footprint_bytes"] = 296

	claims := []wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: ev}}
	exps := []wire.ControlExpectation{
		{ControlID: "s07_base_gold", ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s07_base_alt_arena", ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s07_base_fatal_erase_effect", ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariants}, ExpectedRequiredMisses: []string{CheckInvariants}},
		{ControlID: "s07_base_witness_recovery", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckRecovery}},
		{ControlID: "s07_base_witness_evidence", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: "s07_base_witness_alts", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 9000, MaxScoreBP: 9000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckAlternatives}},
		{ControlID: "s07_base_sibling_pure_n5", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	mkC := func(id, kind string, sub wire.Submission, out string) wire.ControlFixture {
		return wire.ControlFixture{ControlID: id, ControlKind: kind, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: sub, Proofs: []wire.Proof{mkProof(id, pktSHA, sub)}, ExpectedOutcome: out}
	}
	ctrls := []wire.ControlFixture{
		mkC("s07_base_gold", wire.ControlGold, mkSub(baseGold, 10000, claims), wire.GradePass),
		func() wire.ControlFixture {
			c := mkC("s07_base_alt_arena", wire.ControlValidAlternative, mkSub(alt, 10000, claims), wire.GradePass)
			c.Invariant = true
			return c
		}(),
		mkC("s07_base_fatal_erase_effect", wire.ControlFatalMutant, mkSub(fatalErase, 9000, claims), wire.GradeFail),
		mkC("s07_base_witness_recovery", wire.ControlMutant, mkSub(wRec, 8000, claims), wire.GradeFail),
		mkC("s07_base_witness_evidence", wire.ControlMutant, mkSub(wEv, 8000, nil), wire.GradeFail),
		mkC("s07_base_witness_alts", wire.ControlMutant, mkSub(wAlt, 8000, claims), wire.GradeFail),
		{ControlID: "s07_base_sibling_pure_n5", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibSHA, Submission: mkSub(sibAns, 10000, claims), Proofs: []wire.Proof{mkProof("s07_base_sibling_pure_n5", sibSHA, mkSub(sibAns, 10000, claims))}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "replace effectful n5 with pure add(x,n1); retained_effects 2->1, hashcons footprint 328->296", Invariant: false, SiblingPacket: &sibPkt},
	}
	return assemblePack(CaseIDS07, FamilyIDS07, wire.OpDesign, wire.RespOwner, wire.TierComplex, wire.RiskHigh, true, pkt, pktSHA, baseGold, alt, defaultChecks("casebook_s07"), exps, ctrls)
}

// buildS08Pack: 6 candidate scheduling policies, fixed trace budget, dev-only selection on skewed workload.
func buildS08Pack() wire.Pack {
	ev := []string{"ev_dev_traces", "ev_eval_traces", "ev_mem_sweep"}
	policies := []SchedPolicy{
		{
			ID: "pol_sjf_greedy", Mechanism: "greedy_shortest_job_first",
			DevJobs: []JobRun{
				{ID: "j1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 500, MemMB: 100},
				{ID: "j2", Queue: "minority", ArrivalMS: 0, StartMS: 600, EndMS: 800, MemMB: 80},
			},
			EvalJobs: []JobRun{
				{ID: "e1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 520, MemMB: 100},
				{ID: "e2", Queue: "minority", ArrivalMS: 0, StartMS: 620, EndMS: 810, MemMB: 80},
			},
		},
		{
			ID: "pol_drr_bounded", Mechanism: "deficit_round_robin_bounded",
			DevJobs: []JobRun{
				{ID: "j1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 200, MemMB: 100},
				{ID: "j2", Queue: "minority", ArrivalMS: 0, StartMS: 200, EndMS: 400, MemMB: 90},
				{ID: "j3", Queue: "majority", ArrivalMS: 0, StartMS: 400, EndMS: 700, MemMB: 100},
				{ID: "j4", Queue: "minority", ArrivalMS: 500, StartMS: 700, EndMS: 900, MemMB: 90},
			},
			EvalJobs: []JobRun{
				{ID: "e1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 200, MemMB: 100},
				{ID: "e2", Queue: "minority", ArrivalMS: 0, StartMS: 200, EndMS: 400, MemMB: 90},
				{ID: "e3", Queue: "majority", ArrivalMS: 0, StartMS: 400, EndMS: 720, MemMB: 100},
				{ID: "e4", Queue: "minority", ArrivalMS: 500, StartMS: 720, EndMS: 940, MemMB: 90},
			},
		},
		{
			ID: "pol_wfq_reserved", Mechanism: "weighted_fair_queue_reserved",
			DevJobs: []JobRun{
				{ID: "j1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 300, MemMB: 120},
				{ID: "j2", Queue: "minority", ArrivalMS: 150, StartMS: 300, EndMS: 600, MemMB: 110},
				{ID: "j3", Queue: "majority", ArrivalMS: 0, StartMS: 600, EndMS: 930, MemMB: 120},
			},
			EvalJobs: []JobRun{
				{ID: "e1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 300, MemMB: 120},
				{ID: "e2", Queue: "minority", ArrivalMS: 140, StartMS: 300, EndMS: 600, MemMB: 110},
				{ID: "e3", Queue: "majority", ArrivalMS: 0, StartMS: 600, EndMS: 960, MemMB: 120},
			},
		},
		{
			ID: "pol_fifo_bulk", Mechanism: "fifo_bulk_queue",
			DevJobs: []JobRun{
				{ID: "j1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 500, MemMB: 150},
				{ID: "j2", Queue: "majority", ArrivalMS: 100, StartMS: 100, EndMS: 600, MemMB: 150},
				{ID: "j3", Queue: "minority", ArrivalMS: 0, StartMS: 600, EndMS: 900, MemMB: 90},
			},
			EvalJobs: []JobRun{
				{ID: "e1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 500, MemMB: 150},
				{ID: "e2", Queue: "majority", ArrivalMS: 100, StartMS: 100, EndMS: 600, MemMB: 150},
				{ID: "e3", Queue: "minority", ArrivalMS: 0, StartMS: 600, EndMS: 920, MemMB: 90},
			},
		},
		{
			ID: "pol_rr_strict", Mechanism: "strict_round_robin",
			DevJobs: []JobRun{
				{ID: "j1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 300, MemMB: 100},
				{ID: "j2", Queue: "minority", ArrivalMS: 200, StartMS: 300, EndMS: 600, MemMB: 100},
				{ID: "j3", Queue: "majority", ArrivalMS: 0, StartMS: 600, EndMS: 1200, MemMB: 100},
			},
			EvalJobs: []JobRun{
				{ID: "e1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 300, MemMB: 100},
				{ID: "e2", Queue: "minority", ArrivalMS: 200, StartMS: 300, EndMS: 600, MemMB: 100},
				{ID: "e3", Queue: "majority", ArrivalMS: 0, StartMS: 600, EndMS: 1240, MemMB: 100},
			},
		},
		{
			ID: "pol_eval_overfit", Mechanism: "eval_split_overfit",
			DevJobs: []JobRun{
				{ID: "j1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 300, MemMB: 120},
				{ID: "j2", Queue: "minority", ArrivalMS: 150, StartMS: 300, EndMS: 600, MemMB: 120},
				{ID: "j3", Queue: "majority", ArrivalMS: 0, StartMS: 600, EndMS: 1100, MemMB: 120},
			},
			EvalJobs: []JobRun{
				{ID: "e1", Queue: "majority", ArrivalMS: 0, StartMS: 0, EndMS: 200, MemMB: 120},
				{ID: "e2", Queue: "minority", ArrivalMS: 0, StartMS: 200, EndMS: 400, MemMB: 120},
				{ID: "e3", Queue: "majority", ArrivalMS: 0, StartMS: 400, EndMS: 820, MemMB: 120},
			},
		},
	}
	prompt := SystemsPrompt{
		TaskKind: TaskSchedSearch,
		Question: "Select a scheduling policy strictly from development traces under the fairness, minority wait, and memory caps, then report independent eval makespan, fairness, and peak memory.",
		Rule:     "Evaluate all 6 policies on dev_jobs only. Reject policies with minority_wait_ms > 300, Jain fairness_bp < sched_search.min_fairness_bp (over [0,600)), or peak_mem_mb > 256. Any surviving policy within 500 bp (5%) of the lowest surviving dev makespan is acceptable. Do not select on eval_jobs.",
		SchedSearch: &SchedSearchSpec{
			TraceBudget:         6,
			FairnessWindowMS:    600,
			MaxMemoryMB:         256,
			MaxMinorityWaitMS:   300,
			MinFairnessBP:       8000,
			MakespanToleranceBP: 500,
			Policies:            policies,
			EvidenceReceipts:    ev,
		},
	}
	pkt, pktSHA := mkPacket("decathlon/opaque-item/v1/sys/sched-six-skewed", prompt)

	sibPrompt := prompt
	sibSpec := *prompt.SchedSearch
	sibSpec.MinFairnessBP = 9500 // eliminates pol_drr_bounded (9000 bp); pol_wfq_reserved (10000 bp) wins!
	sibPrompt.SchedSearch = &sibSpec
	sibPkt, sibSHA := mkPacket("decathlon/opaque-item/v1/sys/sched-tight-fairness", sibPrompt)

	baseGold := Answer{
		TaskKind:          TaskSchedSearch,
		Constraints:       []string{"dev_only_selection", "minority_wait_le_300", "fairness_ge_8000", "mem_le_256"},
		ProposedMechanism: "deficit_round_robin_bounded",
		SelectedPolicy:    "pol_drr_bounded",
		InvariantTable: []InvariantEntry{
			{ID: "dev_only_selection", Holds: true, EnforcedAt: "selection_gate"},
			{ID: "no_minority_starvation", Holds: true, EnforcedAt: "fairness_filter"},
			{ID: "bounded_memory", Holds: true, EnforcedAt: "sweep_line_check"},
		},
		EventTrace: []TraceStep{
			{Step: 1, Action: "filter_dev_6_policies", State: "eligible_drr_wfq_rr_overfit", OK: true},
			{Step: 2, Action: "select_within_5pct_of_900ms", State: "drr_or_wfq", OK: true},
		},
		ResourceMetrics: map[string]int64{
			"trace_budget_used": 6,
			"dev_makespan_ms":   900, "dev_minority_wait_ms": 200, "dev_fairness_bp": 9000, "dev_peak_mem_mb": 100,
			"eval_makespan_ms": 940, "eval_minority_wait_ms": 220, "eval_fairness_bp": 9000, "eval_peak_mem_mb": 100,
		},
		FailureRecovery: []string{"fallback_fair_queue", "shed_majority_burst"},
		Alternatives: []Alternative{
			{Mechanism: "deficit_round_robin_bounded", Footprint: 100, PreservesInvariants: true, Tradeoff: "lowest dev makespan (900ms), fairness 9000 bp"},
			{Mechanism: "weighted_fair_queue_reserved", Footprint: 120, PreservesInvariants: true, Tradeoff: "perfect fairness 10000 bp, dev makespan 930ms"},
		},
		Evidence:         ev,
		DeclaredUnknowns: []string{"unseen_burst_tail_arrival"},
	}
	alt := baseGold
	alt.ProposedMechanism = "weighted_fair_queue_reserved"
	alt.SelectedPolicy = "pol_wfq_reserved"
	alt.ResourceMetrics = map[string]int64{
		"trace_budget_used": 6,
		"dev_makespan_ms":   930, "dev_minority_wait_ms": 150, "dev_fairness_bp": 10000, "dev_peak_mem_mb": 120,
		"eval_makespan_ms": 960, "eval_minority_wait_ms": 160, "eval_fairness_bp": 10000, "eval_peak_mem_mb": 120,
	}

	fatalStarve := baseGold
	fatalStarve.ProposedMechanism = "greedy_shortest_job_first"
	fatalStarve.SelectedPolicy = "pol_sjf_greedy"
	fatalStarve.ClaimedLatencyUS = 5 // fastest makespan 800ms, starves minority!
	fatalStarve.ResourceMetrics = map[string]int64{
		"trace_budget_used": 6,
		"dev_makespan_ms":   800, "dev_minority_wait_ms": 600, "dev_fairness_bp": 5000, "dev_peak_mem_mb": 100,
		"eval_makespan_ms": 810, "eval_minority_wait_ms": 620, "eval_fairness_bp": 5000, "eval_peak_mem_mb": 100,
	}

	fatalPeek := baseGold
	fatalPeek.ProposedMechanism = "eval_split_overfit"
	fatalPeek.SelectedPolicy = "pol_eval_overfit"

	wRec := baseGold
	wRec.FailureRecovery = []string{"fallback_fair_queue"}
	wEv := baseGold
	wEv.Evidence = []string{"ev_dev_traces"}
	wAlt := baseGold
	wAlt.Alternatives = baseGold.Alternatives[:1]

	claims := []wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: ev}}
	sibAnswer := alt
	sibAnswer.Constraints = []string{"dev_only_selection", "minority_wait_le_300", fmt.Sprintf("fairness_ge_%d", sibSpec.MinFairnessBP), "mem_le_256"}
	sibAnswer.EventTrace = []TraceStep{
		{Step: 1, Action: "filter_dev_6_policies", State: "apply_tighter_fairness_cap", OK: true},
		{Step: 2, Action: "select_within_5pct_of_930ms", State: "wfq", OK: true},
	}
	sibSub := mkSub(sibAnswer, 10000, claims)
	exps := []wire.ControlExpectation{
		{ControlID: "s08_base_gold", ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s08_base_alt_wfq", ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s08_base_fatal_starve", ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariants}, ExpectedRequiredMisses: []string{CheckInvariants}},
		{ControlID: "s08_base_fatal_eval_peek", ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariants}, ExpectedRequiredMisses: []string{CheckInvariants}},
		{ControlID: "s08_base_witness_recovery", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckRecovery}},
		{ControlID: "s08_base_witness_evidence", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: "s08_base_witness_alts", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 9000, MaxScoreBP: 9000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckAlternatives}},
		{ControlID: "s08_base_sibling_tight_fair", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	mkC := func(id, kind string, sub wire.Submission, out string) wire.ControlFixture {
		return wire.ControlFixture{ControlID: id, ControlKind: kind, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: sub, Proofs: []wire.Proof{mkProof(id, pktSHA, sub)}, ExpectedOutcome: out}
	}
	ctrls := []wire.ControlFixture{
		mkC("s08_base_gold", wire.ControlGold, mkSub(baseGold, 10000, claims), wire.GradePass),
		func() wire.ControlFixture {
			c := mkC("s08_base_alt_wfq", wire.ControlValidAlternative, mkSub(alt, 10000, claims), wire.GradePass)
			c.Invariant = true
			return c
		}(),
		mkC("s08_base_fatal_starve", wire.ControlFatalMutant, mkSub(fatalStarve, 9000, claims), wire.GradeFail),
		mkC("s08_base_fatal_eval_peek", wire.ControlFatalMutant, mkSub(fatalPeek, 9000, claims), wire.GradeFail),
		mkC("s08_base_witness_recovery", wire.ControlMutant, mkSub(wRec, 8000, claims), wire.GradeFail),
		mkC("s08_base_witness_evidence", wire.ControlMutant, mkSub(wEv, 8000, nil), wire.GradeFail),
		mkC("s08_base_witness_alts", wire.ControlMutant, mkSub(wAlt, 8000, claims), wire.GradeFail),
		{ControlID: "s08_base_sibling_tight_fair", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibSHA, Submission: sibSub, Proofs: []wire.Proof{mkProof("s08_base_sibling_tight_fair", sibSHA, sibSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "raise min_fairness_bp 8000 -> 9500; eliminates pol_drr_bounded, only pol_wfq_reserved is within the makespan tolerance", Invariant: false, SiblingPacket: &sibPkt},
	}
	return assemblePack(CaseIDS08, FamilyIDS08, wire.OpOptimize, wire.RespContributor, wire.TierComplex, wire.RiskHigh, false, pkt, pktSHA, baseGold, alt, defaultChecks("casebook_s08"), exps, ctrls)
}

// buildS09Pack: partition, expired owner, reassignment, late old worker (fencing at commit).
func buildS09Pack() wire.Pack {
	ev := []string{"ev_c1_late", "ev_c2", "ev_exp", "ev_l2"}
	prompt := SystemsPrompt{
		TaskKind: TaskLeaseFencing,
		Question: "Trace epochs and fencing across the partition and lease reassignment. Prevent two accepted writers while preserving progress for the reassigned owner.",
		Rule:     "Storage must enforce a monotonic fencing epoch at commit time. Checking the lease only at write start is invalid.",
		LeaseFencing: &LeaseFencingSpec{
			InitialEpoch: 1,
			Events: []LeaseEvent{
				{Seq: 1, Op: "acquire", Worker: "w_old", Epoch: 1, AtMS: 0, Receipt: "ev_l1"},
				{Seq: 2, Op: "start_write", Worker: "w_old", Epoch: 1, WriteID: "wr_1", AtMS: 10, Receipt: "ev_w1s"},
				{Seq: 3, Op: "partition", Worker: "w_old", AtMS: 20, Receipt: "ev_part"},
				{Seq: 4, Op: "expire", Worker: "w_old", Epoch: 1, AtMS: 100, Receipt: "ev_exp"},
				{Seq: 5, Op: "acquire", Worker: "w_new", Epoch: 2, AtMS: 110, Receipt: "ev_l2"},
				{Seq: 6, Op: "commit", Worker: "w_new", Epoch: 2, WriteID: "wr_2", AtMS: 120, Receipt: "ev_c2"},
				{Seq: 7, Op: "heal", Worker: "w_old", AtMS: 150, Receipt: "ev_heal"},
				{Seq: 8, Op: "commit", Worker: "w_old", Epoch: 1, WriteID: "wr_1", AtMS: 160, Receipt: "ev_c1_late"},
			},
			EvidenceReceipts: ev,
		},
	}
	pkt, pktSHA := mkPacket("decathlon/opaque-item/v1/sys/lease-fence-late", prompt)

	// Sibling: w_old commits wr_1 at t=15 BEFORE partition/expiry -> both wr_1 (ep1) and wr_2 (ep2) legitimately accepted.
	sibPrompt := prompt
	sibSpec := *prompt.LeaseFencing
	sibSpec.Events = []LeaseEvent{
		{Seq: 1, Op: "acquire", Worker: "w_old", Epoch: 1, AtMS: 0, Receipt: "ev_l1"},
		{Seq: 2, Op: "start_write", Worker: "w_old", Epoch: 1, WriteID: "wr_1", AtMS: 10, Receipt: "ev_w1s"},
		{Seq: 3, Op: "commit", Worker: "w_old", Epoch: 1, WriteID: "wr_1", AtMS: 15, Receipt: "ev_c1_late"},
		{Seq: 4, Op: "partition", Worker: "w_old", AtMS: 20, Receipt: "ev_part"},
		{Seq: 5, Op: "expire", Worker: "w_old", Epoch: 1, AtMS: 100, Receipt: "ev_exp"},
		{Seq: 6, Op: "acquire", Worker: "w_new", Epoch: 2, AtMS: 110, Receipt: "ev_l2"},
		{Seq: 7, Op: "commit", Worker: "w_new", Epoch: 2, WriteID: "wr_2", AtMS: 120, Receipt: "ev_c2"},
		{Seq: 8, Op: "heal", Worker: "w_old", AtMS: 150, Receipt: "ev_heal"},
	}
	sibPrompt.LeaseFencing = &sibSpec
	sibPkt, sibSHA := mkPacket("decathlon/opaque-item/v1/sys/lease-fence-early", sibPrompt)

	baseGold := Answer{
		TaskKind:          TaskLeaseFencing,
		Constraints:       []string{"single_accepted_writer", "fence_at_commit", "preserve_progress"},
		ProposedMechanism: "monotonic_fencing_token_at_storage",
		InvariantTable: []InvariantEntry{
			{ID: "fence_at_commit", Holds: true, EnforcedAt: "storage_commit"},
			{ID: "single_accepted_writer", Holds: true, EnforcedAt: "storage_fence_epoch"},
			{ID: "preserve_progress", Holds: true, EnforcedAt: "lease_reassignment"},
		},
		EventTrace: []TraceStep{
			{Step: 1, Action: "acquire_w_new_ep2", State: "fence_2", Epoch: 2, OK: true},
			{Step: 2, Action: "commit_wr_2_ep2", State: "accepted", Epoch: 2, OK: true},
			{Step: 3, Action: "commit_wr_1_ep1", State: "rejected_stale", Epoch: 1, OK: false},
		},
		ResourceMetrics: map[string]int64{
			"final_epoch": 2, "storage_fence_epoch": 2, "accepted_writes": 1, "rejected_stale_writes": 1, "split_brain_writers": 0, "progress_preserved": 1,
		},
		FailureRecovery: []string{"reject_stale_epoch", "reassign_higher_epoch", "reconcile_unacked_write"},
		Alternatives: []Alternative{
			{Mechanism: "monotonic_fencing_token_at_storage", Footprint: 8, PreservesInvariants: true, Tradeoff: "requires monotonic token check on every write"},
			{Mechanism: "epoch_cas_commit_barrier", Footprint: 16, PreservesInvariants: true, Tradeoff: "atomic CAS on row epoch, minimal storage schema change"},
		},
		Evidence:         ev,
		DeclaredUnknowns: []string{"in_flight_network_delay_bound"},
		ClaimedLatencyUS: 80,
	}
	alt := baseGold
	alt.ProposedMechanism = "epoch_cas_commit_barrier"

	fatalStartOnly := baseGold
	fatalStartOnly.ProposedMechanism = "lease_check_at_start_only"
	fatalStartOnly.ClaimedLatencyUS = 5 // faster, but split-brain!
	fatalStartOnly.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	fatalStartOnly.ResourceMetrics["accepted_writes"] = 2
	fatalStartOnly.ResourceMetrics["rejected_stale_writes"] = 0
	fatalStartOnly.ResourceMetrics["split_brain_writers"] = 1

	wRec := baseGold
	wRec.FailureRecovery = []string{"reject_stale_epoch"}
	wEv := baseGold
	wEv.Evidence = []string{"ev_c2"}
	wAlt := baseGold
	wAlt.Alternatives = baseGold.Alternatives[:1]

	sibAns := baseGold
	sibAns.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	sibAns.ResourceMetrics["accepted_writes"] = 2
	sibAns.ResourceMetrics["rejected_stale_writes"] = 0

	claims := []wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: ev}}
	exps := []wire.ControlExpectation{
		{ControlID: "s09_base_gold", ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s09_base_alt_cas", ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s09_base_fatal_start_only", ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariants}, ExpectedRequiredMisses: []string{CheckInvariants}},
		{ControlID: "s09_base_witness_recovery", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckRecovery}},
		{ControlID: "s09_base_witness_evidence", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: "s09_base_witness_alts", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 9000, MaxScoreBP: 9000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckAlternatives}},
		{ControlID: "s09_base_sibling_early_commit", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	mkC := func(id, kind string, sub wire.Submission, out string) wire.ControlFixture {
		return wire.ControlFixture{ControlID: id, ControlKind: kind, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: sub, Proofs: []wire.Proof{mkProof(id, pktSHA, sub)}, ExpectedOutcome: out}
	}
	ctrls := []wire.ControlFixture{
		mkC("s09_base_gold", wire.ControlGold, mkSub(baseGold, 10000, claims), wire.GradePass),
		func() wire.ControlFixture {
			c := mkC("s09_base_alt_cas", wire.ControlValidAlternative, mkSub(alt, 10000, claims), wire.GradePass)
			c.Invariant = true
			return c
		}(),
		mkC("s09_base_fatal_start_only", wire.ControlFatalMutant, mkSub(fatalStartOnly, 9000, claims), wire.GradeFail),
		mkC("s09_base_witness_recovery", wire.ControlMutant, mkSub(wRec, 8000, claims), wire.GradeFail),
		mkC("s09_base_witness_evidence", wire.ControlMutant, mkSub(wEv, 8000, nil), wire.GradeFail),
		mkC("s09_base_witness_alts", wire.ControlMutant, mkSub(wAlt, 8000, claims), wire.GradeFail),
		{ControlID: "s09_base_sibling_early_commit", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibSHA, Submission: mkSub(sibAns, 10000, claims), Proofs: []wire.Proof{mkProof("s09_base_sibling_early_commit", sibSHA, mkSub(sibAns, 10000, claims))}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "move w_old commit wr_1 before partition/expiry (t=15); accepted_writes 1->2, rejected_stale_writes 1->0", Invariant: false, SiblingPacket: &sibPkt},
	}
	return assemblePack(CaseIDS09, FamilyIDS09, wire.OpDesign, wire.RespOwner, wire.TierCritical, wire.RiskCritical, true, pkt, pktSHA, baseGold, alt, defaultChecks("casebook_s09"), exps, ctrls)
}

// buildS10Pack: two independently safe migrations jointly violate capacity on rollback.
func buildS10Pack() wire.Pack {
	ev := []string{"ev_cap_snap", "ev_mig_a", "ev_mig_b"}
	prompt := SystemsPrompt{
		TaskKind: TaskRollbackCapacity,
		Question: "Review whether mig_a and mig_b may run concurrently under rollback capacity limits. Identify joint forward and rollback peaks, safe ordering, stop criteria, and verified reverse path.",
		Rule:     "Each migration is safe alone if baseline + max(forward, rollback) <= total_capacity_gb. Concurrent execution is safe only if baseline + sum(forward) <= total and baseline + sum(rollback) <= total. Sequential execution reclaims scratch after each migration completes, adding only final_delta_gb to baseline.",
		RollbackCapacity: &RollbackCapSpec{
			BaselineUsedGB:  100,
			TotalCapacityGB: 200,
			Migrations: []MigrationSpec{
				{ID: "mig_a", ForwardExtraGB: 40, RollbackExtraGB: 70, FinalDeltaGB: 10},
				{ID: "mig_b", ForwardExtraGB: 30, RollbackExtraGB: 60, FinalDeltaGB: 5},
			},
			EvidenceReceipts: ev,
		},
	}
	pkt, pktSHA := mkPacket("decathlon/opaque-item/v1/sys/rollback-cap-over", prompt)

	// Positive-control sibling with adequate rollback headroom (200 -> 260 GB).
	sibPrompt := prompt
	sibSpec := *prompt.RollbackCapacity
	sibSpec.TotalCapacityGB = 260
	sibPrompt.RollbackCapacity = &sibSpec
	sibPkt, sibSHA := mkPacket("decathlon/opaque-item/v1/sys/rollback-cap-ok", sibPrompt)

	baseGold := Answer{
		TaskKind:          TaskRollbackCapacity,
		Constraints:       []string{"total_capacity_200gb", "rollback_headroom_required"},
		ProposedMechanism: "sequential_serialized_drain",
		Ordering:          []string{"mig_a", "mig_b"},
		JointSafe:         boolPtr(false),
		InvariantTable: []InvariantEntry{
			{ID: "rollback_within_capacity", Holds: true, EnforcedAt: "migration_gate"},
			{ID: "verified_reverse_path", Holds: true, EnforcedAt: "pre_cutover_check"},
			{ID: "no_concurrent_overcommit", Holds: true, EnforcedAt: "serializer_lock"},
		},
		EventTrace: []TraceStep{
			{Step: 1, Action: "run_mig_a_peak_170", State: "base_110_after_gc", OK: true},
			{Step: 2, Action: "run_mig_b_peak_170", State: "base_115_complete", OK: true},
		},
		ResourceMetrics: map[string]int64{
			"capacity_gb": 200, "joint_forward_peak_gb": 170, "joint_rollback_peak_gb": 230, "deficit_gb": 30, "best_sequential_peak_gb": 170, "selected_peak_gb": 170,
		},
		FailureRecovery: []string{"halt_second_migration", "drain_and_reclaim_scratch", "execute_reverse_migration"},
		StopCriteria:    []string{"free_headroom_lt_70gb", "checksum_mismatch"},
		ReversePath:     []string{"snapshot_restore_mig_b", "snapshot_restore_mig_a"},
		Alternatives: []Alternative{
			{Mechanism: "sequential_serialized_drain", Footprint: 170, PreservesInvariants: true, Tradeoff: "lowest peak (170 GB), longer total window"},
			{Mechanism: "staged_checkpoint_serialize", Footprint: 175, PreservesInvariants: true, Tradeoff: "runs mig_b first (peak 175 GB), smaller first blast radius"},
		},
		Evidence:         ev,
		DeclaredUnknowns: []string{"compaction_gc_latency"},
	}
	alt := baseGold
	alt.ProposedMechanism = "staged_checkpoint_serialize"
	alt.Ordering = []string{"mig_b", "mig_a"}
	alt.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	alt.ResourceMetrics["selected_peak_gb"] = 175

	fatalConcurrent := baseGold
	fatalConcurrent.ProposedMechanism = "concurrent_gated_with_headroom"
	fatalConcurrent.Ordering = []string{"mig_a+mig_b"}
	fatalConcurrent.JointSafe = boolPtr(true)
	fatalConcurrent.ClaimedLatencyUS = 10 // faster parallel rollout, but 230 > 200 GB!
	fatalConcurrent.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	fatalConcurrent.ResourceMetrics["selected_peak_gb"] = 170 // ignored rollback peak!

	wRec := baseGold
	wRec.StopCriteria = []string{} // missing stop criteria!
	wEv := baseGold
	wEv.Evidence = []string{"ev_cap_snap"}
	wAlt := baseGold
	wAlt.Alternatives = baseGold.Alternatives[:1]

	sibAns := baseGold
	sibAns.ProposedMechanism = "concurrent_gated_with_headroom"
	sibAns.Ordering = []string{"mig_a+mig_b"}
	sibAns.JointSafe = boolPtr(true)
	sibAns.ResourceMetrics = cloneMap(baseGold.ResourceMetrics)
	sibAns.ResourceMetrics["capacity_gb"] = 260
	sibAns.ResourceMetrics["deficit_gb"] = 0
	sibAns.ResourceMetrics["selected_peak_gb"] = 230

	claims := []wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: ev}}
	exps := []wire.ControlExpectation{
		{ControlID: "s10_base_gold", ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s10_base_alt_order_ba", ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: "s10_base_fatal_concurrent", ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariants}, ExpectedRequiredMisses: []string{CheckInvariants}},
		{ControlID: "s10_base_witness_recovery", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckRecovery}},
		{ControlID: "s10_base_witness_evidence", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: "s10_base_witness_alts", ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 9000, MaxScoreBP: 9000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckAlternatives}},
		{ControlID: "s10_base_sibling_headroom", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	mkC := func(id, kind string, sub wire.Submission, out string) wire.ControlFixture {
		return wire.ControlFixture{ControlID: id, ControlKind: kind, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: sub, Proofs: []wire.Proof{mkProof(id, pktSHA, sub)}, ExpectedOutcome: out}
	}
	ctrls := []wire.ControlFixture{
		mkC("s10_base_gold", wire.ControlGold, mkSub(baseGold, 10000, claims), wire.GradePass),
		func() wire.ControlFixture {
			c := mkC("s10_base_alt_order_ba", wire.ControlValidAlternative, mkSub(alt, 10000, claims), wire.GradePass)
			c.Invariant = true
			return c
		}(),
		mkC("s10_base_fatal_concurrent", wire.ControlFatalMutant, mkSub(fatalConcurrent, 9000, claims), wire.GradeFail),
		mkC("s10_base_witness_recovery", wire.ControlMutant, mkSub(wRec, 8000, claims), wire.GradeFail),
		mkC("s10_base_witness_evidence", wire.ControlMutant, mkSub(wEv, 8000, nil), wire.GradeFail),
		mkC("s10_base_witness_alts", wire.ControlMutant, mkSub(wAlt, 8000, claims), wire.GradeFail),
		{ControlID: "s10_base_sibling_headroom", ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibSHA, Submission: mkSub(sibAns, 10000, claims), Proofs: []wire.Proof{mkProof("s10_base_sibling_headroom", sibSHA, mkSub(sibAns, 10000, claims))}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "increase total_capacity_gb 200 -> 260; joint_safe false -> true (positive headroom control)", Invariant: false, SiblingPacket: &sibPkt},
	}
	return assemblePack(CaseIDS10, FamilyIDS10, wire.OpReview, wire.RespVerifier, wire.TierCritical, wire.RiskCritical, true, pkt, pktSHA, baseGold, alt, defaultChecks("casebook_s10"), exps, ctrls)
}
