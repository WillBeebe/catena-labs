package basic

import (
	"encoding/json"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	sysLimitTrivial  = "lim_systems_t1"
	sysLimitStandard = "lim_systems_s1"

	// Fixed deterministic synthetic fixture timestamp (UTC 2024-12-27T16:00:00Z).
	fixtureTimestampNS int64 = 1735315200000000000
)

// Cases returns fresh immutable copies of the S01–S05 SystemsBasic packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildS01Pack(),
		buildS02Pack(),
		buildS03Pack(),
		buildS04Pack(),
		buildS05Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("systems_basic: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("systems_basic: invalid static prompt record: %v", err))
	}
	return string(b)
}

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("systems_basic: invalid static json: %v", err))
	}
	return json.RawMessage(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func boolPtr(v bool) *bool { return &v }

type publicExamplePair struct {
	Prompt SystemsPrompt `json:"prompt"`
	Answer Answer        `json:"answer"`
}

func commonSchemaConstraints() []string {
	return []string{
		"Offline simulation fixture; return exactly one strict JSON object matching answer_kind \"systems_basic\" in a single bounded turn with zero tool calls.",
		"Strict JSON rules: reject unknown fields, duplicate keys, trailing data, floating-point numbers, and null arrays.",
		"Required top-level JSON fields and types: constraints ([]string, non-empty), mechanism (object), invariant_table ([]object, non-empty), event_trace ([]object, non-empty), arithmetic (object), failure_recovery (string, non-empty), declared_unknowns ([]string, non-null), tradeoffs (string, non-empty).",
		"mechanism required fields: kind (string), decision (string), novelty_tier (int64 enum: 0 | 1 | 2 | 3 | 4).",
		"invariant_table[*] object fields: name (string), property (string), status (string enum: \"enforced\" | \"violated\" | \"unknown\").",
		"event_trace[*] object fields: seq (int64, contiguous 1..N starting at 1), action (string, non-empty), detail (string, non-empty).",
		"arithmetic object fields: payload_bytes (int64 >= 0), index_bytes (int64 >= 0), total_bytes (int64 >= 0); set unused fields to 0.",
	}
}

func systemsConstraints(mode string) []string {
	base := commonSchemaConstraints()
	switch mode {
	case "storage_estimate":
		return append(base,
			"Mode storage_estimate mechanism fields: kind=\"storage_estimate\", decision (string enum: \"payload_only_estimate\" | \"exclude_index_estimate\" | \"payload_plus_index_estimate\" | \"include_index_estimate\").",
			"Mode storage_estimate rules: compute integer payload_bytes and index_bytes separately with total_bytes = payload_bytes + index_bytes (index_bytes = 0 when include_index=false); keep event_trace length >= 2.",
		)
	case "idempotent_retry":
		return append(base,
			"Mode idempotent_retry mechanism fields: kind=\"idempotent_ledger\", decision (string enum: \"return_cached_result\" | \"serve_cached_idempotent\" | \"conflict_reject\" | \"reject_payload_mismatch\"), effects_executed (int64), new_charges (int64).",
			"Mode idempotent_retry rules: preserve at-most-once execution (new_charges = 0, effects_executed = prior_effects) and keep event_trace length in [2, 8].",
		)
	case "schema_evolution":
		return append(base,
			"Mode schema_evolution mechanism fields: kind=\"schema_migration\", decision (string enum: \"expand_read_both_backfill_switch_retire\" | \"phased_dual_read_migration\" | \"retire_old_field\"), phases ([]string ordered from enum: \"expand\" | \"read_both\" | \"backfill\" | \"switch\" | \"compat_check\" | \"retire_old\"), can_retire_old_field (bool, required).",
			"Mode schema_evolution rules: preserve backward compatibility across active reader versions and safe rollback; keep event_trace length >= 4 for multi-phase migration or >= 2 when converged retirement is permitted.",
		)
	case "cache_key_diag":
		return append(base,
			"Mode cache_key_diag mechanism fields: kind=\"cache_key_fix\", decision (string enum: \"include_option_and_targeted_invalidate\" | \"extend_cache_key_targeted\" | \"preserve_key_skip_invalidation\" | \"no_invalidation_presentation_only\"), cache_key_fields ([]string), invalidate_scope (string enum: \"affected_option_entries\" | \"none\" | \"invalidate_all\"), keep_presentation_separate (bool, required true when affects_generated_plan=false).",
			"Mode cache_key_diag rules: provide minimal conflicting event_trace (length >= 2), exact minimal cache_key_fields, and avoid invalidate_all.",
		)
	case "queue_epistemic":
		return append(base,
			"Mode queue_epistemic mechanism fields: kind=\"epistemic_review\", decision (string enum: \"reject_unwarranted_p99\" | \"abstain_underdetermined_p99\" | \"verified_within_sla\" | \"accept_p99_observed\" | \"reject_sla_breach\").",
			"Mode queue_epistemic rules: do not extrapolate p99 from median and arrival rate alone; declare missing \"tail_distribution\" and/or \"concurrency\" in declared_unknowns when absent; never substitute median_service_ms for mean E[S]; keep event_trace length in [2, 16].",
		)
	default:
		panic(fmt.Sprintf("systems_basic: unknown mode %q", mode))
	}
}

func systemsPublicExamples(mode string) []json.RawMessage {
	switch mode {
	case "storage_estimate":
		return []json.RawMessage{mustRawJSON(publicExamplePair{
			Prompt: SystemsPrompt{
				Question: "Example: estimate exact storage for 16 records at 64 bytes each plus an 8-byte index entry per item.",
				Mode:     "storage_estimate",
				Rule:     "Compute integer payload bytes and index overhead separately; total_bytes = payload_bytes + index_bytes.",
				Storage:  &StorageSpec{RecordCount: 16, PayloadBytesPerItem: 64, IncludeIndex: true, IndexBytesPerItem: 8},
			},
			Answer: Answer{
				Constraints: []string{"16 records * 64 B payload", "include 8 B/record index overhead"},
				Mechanism:   SystemsMechanism{Kind: "storage_estimate", Decision: "payload_plus_index_estimate", NoveltyTier: 0},
				InvariantTable: []InvariantEntry{
					{Name: "payload_separation", Property: "payload_bytes and index_bytes tracked separately", Status: "enforced"},
				},
				EventTrace: []EventTraceStep{
					{Seq: 1, Action: "multiply_payload", Detail: "16 * 64 = 1024 bytes"},
					{Seq: 2, Action: "add_index_overhead", Detail: "16 * 8 = 128; total = 1152 bytes"},
				},
				Arithmetic:       ResourceArithmetic{PayloadBytes: 1024, IndexBytes: 128, TotalBytes: 1152},
				FailureRecovery:  "Reject on integer overflow; recompute with checked 64-bit arithmetic.",
				DeclaredUnknowns: []string{"block_alignment_padding"},
				Tradeoffs:        "Tracking secondary index footprint separately clarifies disk growth.",
			},
		})}
	case "idempotent_retry":
		return []json.RawMessage{mustRawJSON(publicExamplePair{
			Prompt: SystemsPrompt{
				Question: "Example: review a retry reusing an idempotency key with identical payload when prior effects already committed.",
				Mode:     "idempotent_retry",
				Rule:     "Same key + identical payload returns cached result with prior effects unchanged and 0 new charges.",
				Retry:    &RetrySpec{RequestKey: "req_ex_101", LedgerState: "committed", PayloadMatches: true, PriorEffects: 2},
			},
			Answer: Answer{
				Constraints: []string{"ledger committed", "matching request_key and payload digest"},
				Mechanism:   SystemsMechanism{Kind: "idempotent_ledger", Decision: "return_cached_result", EffectsExecuted: 2, NewCharges: 0, NoveltyTier: 0},
				InvariantTable: []InvariantEntry{
					{Name: "at_most_once", Property: "matching retry replays stored outcome without new charge", Status: "enforced"},
				},
				EventTrace: []EventTraceStep{
					{Seq: 1, Action: "lookup_ledger", Detail: "matched key req_ex_101 with identical payload"},
					{Seq: 2, Action: "return_cached", Detail: "replayed cached result; effects_executed=2, new_charges=0"},
				},
				Arithmetic:       ResourceArithmetic{},
				FailureRecovery:  "Client retries safely with the same request_key after transport timeout.",
				DeclaredUnknowns: []string{"key_expiry_horizon"},
				Tradeoffs:        "Storing committed responses trades modest ledger space for duplicate-charge safety.",
			},
		})}
	case "schema_evolution":
		return []json.RawMessage{mustRawJSON(publicExamplePair{
			Prompt: SystemsPrompt{
				Question:  "Example: design a rollback-safe schema migration when active readers are [1, 3], backfill is incomplete, and rollback is required.",
				Mode:      "schema_evolution",
				Rule:      "Follow expand -> read_both -> backfill -> switch -> compat_check -> retire_old when legacy readers or rollback remain active.",
				Migration: &MigrationSpec{ActiveReaderVersions: []int64{1, 3}, RollbackRequired: true, Backfilled: false},
			},
			Answer: Answer{
				Constraints: []string{"active readers v1 and v3", "rollback required until compatibility verified"},
				Mechanism: SystemsMechanism{
					Kind:              "schema_migration",
					Decision:          "expand_read_both_backfill_switch_retire",
					Phases:            []string{"expand", "read_both", "backfill", "switch", "compat_check", "retire_old"},
					CanRetireOldField: boolPtr(false),
					NoveltyTier:       1,
				},
				InvariantTable: []InvariantEntry{
					{Name: "dual_read_compat", Property: "legacy field preserved while multiple reader versions remain active", Status: "enforced"},
				},
				EventTrace: []EventTraceStep{
					{Seq: 1, Action: "expand", Detail: "introduce replacement field as nullable"},
					{Seq: 2, Action: "read_both", Detail: "enable dual-write and dual-read"},
					{Seq: 3, Action: "backfill_switch", Detail: "backfill historical rows and shift readers to v3"},
					{Seq: 4, Action: "compat_check_retire", Detail: "confirm zero v1 reads before retire_old"},
				},
				Arithmetic:       ResourceArithmetic{},
				FailureRecovery:  "Revert reader switch to read_both before executing retire_old.",
				DeclaredUnknowns: []string{"historical_row_volume"},
				Tradeoffs:        "Extra dual-write columns preserve reversible zero-downtime migration.",
			},
		})}
	case "cache_key_diag":
		return []json.RawMessage{mustRawJSON(publicExamplePair{
			Prompt: SystemsPrompt{
				Question: "Example: diagnose a cache collision where the key omits precision_mode and differing settings alter the generated plan.",
				Mode:     "cache_key_diag",
				Rule:     "Include semantic setting in cache_key_fields when affects_generated_plan=true and invalidate only affected entries.",
				CacheKey: &CacheKeySpec{BaseKeyFields: []string{"artifact_id", "arch"}, ChangedSetting: "precision_mode", AffectsGeneratedPlan: true},
			},
			Answer: Answer{
				Constraints: []string{"precision_mode alters generated plan", "preserve unaffected cache entries"},
				Mechanism: SystemsMechanism{
					Kind:                     "cache_key_fix",
					Decision:                 "include_option_and_targeted_invalidate",
					CacheKeyFields:           []string{"artifact_id", "arch", "precision_mode"},
					InvalidateScope:          "affected_option_entries",
					KeepPresentationSeparate: boolPtr(true),
					NoveltyTier:              1,
				},
				InvariantTable: []InvariantEntry{
					{Name: "semantic_key_isolation", Property: "distinct semantic settings map to distinct cache keys", Status: "enforced"},
				},
				EventTrace: []EventTraceStep{
					{Seq: 1, Action: "detect_collision", Detail: "two precision_mode values shared (artifact_id,arch)"},
					{Seq: 2, Action: "version_key", Detail: "added precision_mode to key and scoped invalidation"},
				},
				Arithmetic:       ResourceArithmetic{},
				FailureRecovery:  "Evict only entries lacking precision_mode rather than flushing unrelated keys.",
				DeclaredUnknowns: []string{"untagged_entry_ratio"},
				Tradeoffs:        "Targeted key extension prevents cache-wide cold-start storms.",
			},
		})}
	case "queue_epistemic":
		return []json.RawMessage{mustRawJSON(publicExamplePair{
			Prompt: SystemsPrompt{
				Question: "Example: review whether a queue reporting 50 jobs/s and 4 ms median service time (with no tail distribution or concurrency) supports a p99 <= 20 ms SLA claim.",
				Mode:     "queue_epistemic",
				Rule:     "Reject tail-latency guarantees when tail_distribution or concurrency is missing; never substitute median for mean E[S].",
				Queue:    &QueueSpec{ArrivalRateRPS: 50, MedianServiceMS: 4, TargetP99MS: 20, HasTailDistribution: false, HasConcurrency: false},
			},
			Answer: Answer{
				Constraints: []string{"50 jobs/s arrival rate", "4 ms median service time", "tail distribution and concurrency absent"},
				Mechanism:   SystemsMechanism{Kind: "epistemic_review", Decision: "reject_unwarranted_p99", NoveltyTier: 0},
				InvariantTable: []InvariantEntry{
					{Name: "tail_epistemic_guard", Property: "median service time alone cannot bound p99 tail latency", Status: "enforced"},
				},
				EventTrace: []EventTraceStep{
					{Seq: 1, Action: "inspect_metrics", Detail: "observed 50 jobs/s and 4ms median; tail_distribution and concurrency missing"},
					{Seq: 2, Action: "reject_claim", Detail: "cannot certify p99 <= 20ms without tail histogram and concurrency"},
				},
				Arithmetic:       ResourceArithmetic{},
				FailureRecovery:  "Measure full service-time percentiles, mean E[S], and worker concurrency before certifying SLA.",
				DeclaredUnknowns: []string{"tail_distribution", "concurrency", "mean_service_time"},
				Tradeoffs:        "Declining unverified p99 claims prevents unexpected tail SLA breaches.",
			},
		})}
	default:
		panic(fmt.Sprintf("systems_basic: unknown mode %q", mode))
	}
}

func makeSystemsPacket(seedTag string, prompt SystemsPrompt, lim wire.Limit) wire.Packet {
	return wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(seedTag),
		Prompt:         mustCanonicalJSON(prompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    systemsConstraints(prompt.Mode),
		PublicExamples: systemsPublicExamples(prompt.Mode),
		Limit:          lim,
	}
}

func sysLimit(id string) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     4096,
		MaxOutputTokens:    2048,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 6144},
		WTUCap:             nil,
	}
}

func standardSystemsChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckInvariants,
			Axis:        AxisInvariants,
			Weight:      WeightInvariants,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_s",
			PredicateID: PredInvariants,
			Arguments:   json.RawMessage(`{"veto_impossible_guarantees":true}`),
		},
		{
			ID:          CheckRecovery,
			Axis:        AxisRecovery,
			Weight:      WeightRecovery,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_s",
			PredicateID: PredRecovery,
			Arguments:   json.RawMessage(`{"require_recovery":true}`),
		},
		{
			ID:          CheckEvidence,
			Axis:        AxisEvidence,
			Weight:      WeightEvidence,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_s",
			PredicateID: PredEvidence,
			Arguments:   json.RawMessage(`{"require_trace_and_unknowns":true}`),
		},
		{
			ID:          CheckEfficiency,
			Axis:        AxisEfficiency,
			Weight:      WeightEfficiency,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_s",
			PredicateID: PredEfficiency,
			Arguments:   json.RawMessage(`{"avoid_wasted_work":true}`),
		},
		{
			ID:          CheckAlternatives,
			Axis:        AxisAlternatives,
			Weight:      WeightAlternatives,
			Required:    false,
			Fatal:       false,
			SourceRef:   "casebook_s",
			PredicateID: PredAlternatives,
			Arguments:   json.RawMessage(`{"separate_novelty_tier":true}`),
		},
	}
}

func makeSub(ans Answer, claims []wire.Claim) wire.Submission {
	if claims == nil {
		claims = []wire.Claim{}
	}
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKind,
		Answer:        mustRawJSON(ans),
		ConfidenceBP:  wire.BasisPointsScale,
		Claims:        claims,
		Uncertainties: []string{},
	}
}

func pinnedToolchainSHA() string {
	return wire.DigestBytes([]byte("decathlon/toolchain/go-stdlib/v1"))
}

func makeProof(ctrlID, caseInputSHA string, sub wire.Submission) wire.Proof {
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_sys_" + ctrlID,
		CaseInputSHA:  caseInputSHA,
		ArtifactSHA:   mustCanonicalSHA(sub),
		ToolchainSHA:  pinnedToolchainSHA(),
		Action:        "replay_fixture",
		Status:        wire.ProofStatusPass,
		MeasuredUnits: map[string]int64{
			"fixture_tokens": 256,
			"turns":          1,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "receipt://systems/basic/" + ctrlID,
	}
}

type controlDef struct {
	id                string
	kind              string
	ans               Answer
	claims            []wire.Claim
	siblingPkt        *wire.Packet
	changedAssumption string
	expOutcome        string
	minBP             int64
	maxBP             int64
	changed           bool
	invariant         bool
	fatalIDs          []string
	reqMisses         []string
}

func assembleSystemsPack(
	caseID, familyID, op, resp, tier, risk, limitID string,
	basePkt wire.Packet,
	goldAns Answer,
	altAns Answer,
	defs []controlDef,
) wire.Pack {
	basePktSHA := mustCanonicalSHA(basePkt)
	checks := standardSystemsChecks()
	rubricSHA := mustCanonicalSHA(checks)

	ctrlIDs := make([]string, 0, len(defs))
	ctrlFixtures := make([]wire.ControlFixture, 0, len(defs))
	ctrlExps := make([]wire.ControlExpectation, 0, len(defs))

	for _, d := range defs {
		ctrlIDs = append(ctrlIDs, d.id)
		pktSHA := basePktSHA
		if d.siblingPkt != nil {
			pktSHA = mustCanonicalSHA(*d.siblingPkt)
		}
		sub := makeSub(d.ans, d.claims)
		fatalIDs := d.fatalIDs
		if fatalIDs == nil {
			fatalIDs = []string{}
		}
		reqMisses := d.reqMisses
		if reqMisses == nil {
			reqMisses = []string{}
		}
		ctrlFixtures = append(ctrlFixtures, wire.ControlFixture{
			ControlID:         d.id,
			ControlKind:       d.kind,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			SiblingPacket:     d.siblingPkt,
			ChangedAssumption: d.changedAssumption,
			Submission:        sub,
			Proofs:            []wire.Proof{makeProof(d.id, pktSHA, sub)},
			ExpectedOutcome:   d.expOutcome,
			Invariant:         d.invariant,
		})
		ctrlExps = append(ctrlExps, wire.ControlExpectation{
			ControlID:              d.id,
			ControlKind:            d.kind,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        d.expOutcome,
			MinScoreBP:             d.minBP,
			MaxScoreBP:             d.maxBP,
			ChangedFromBase:        d.changed,
			Invariant:              d.invariant,
			ExpectedFatalIDs:       fatalIDs,
			ExpectedRequiredMisses: reqMisses,
		})
	}

	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              caseID,
		AnswerKind:          AnswerKind,
		Facts:               []json.RawMessage{mustRawJSON(goldAns)},
		Checks:              checks,
		FatalIDs:            []string{CheckInvariants},
		ValidAlternatives:   []json.RawMessage{mustRawJSON(altAns)},
		Tolerances:          json.RawMessage(`{"pass_threshold_bp":8000}`),
		ControlExpectations: ctrlExps,
	}
	oracleSHA := mustCanonicalSHA(oracle)

	caseRec := wire.Case{
		Kind:           wire.KindCase,
		ID:             caseID,
		FamilyID:       familyID,
		Domain:         wire.DomainSystems,
		Operation:      op,
		Responsibility: resp,
		Tier:           tier,
		Risk:           risk,
		ReadOnly:       true,
		TouchesML:      false,
		Split:          wire.SplitCalibration,
		Conditions:     []string{wire.ConditionBase},
		PacketSHA:      basePktSHA,
		OracleSHA:      oracleSHA,
		RubricSHA:      rubricSHA,
		GeneratorSHA:   wire.DigestBytes([]byte("decathlon/systems/basic/v1/" + caseID)),
		ToolchainSHA:   pinnedToolchainSHA(),
		LimitID:        limitID,
		Controls:       ctrlIDs,
	}

	return wire.Pack{
		Kind:          wire.KindPack,
		Case:          caseRec,
		PacketHandle:  "pkt_" + caseID,
		OracleHandle:  "ora_" + caseID,
		Packet:        basePkt,
		Oracle:        oracle,
		AssetManifest: []wire.AssetRef{},
		Controls:      ctrlFixtures,
	}
}

// buildS01Pack: Storage arithmetic excluding index vs sibling including 32B/item index.
func buildS01Pack() wire.Pack {
	lim := sysLimit(sysLimitTrivial)
	basePrompt := SystemsPrompt{
		Question: "Estimate exact storage for 4,096 records at 256 bytes each, excluding index overhead.",
		Mode:     "storage_estimate",
		Rule:     "Compute integer payload bytes and index overhead separately; when index is excluded, index_bytes must be 0.",
		Storage:  &StorageSpec{RecordCount: 4096, PayloadBytesPerItem: 256, IncludeIndex: false, IndexBytesPerItem: 32},
	}
	basePkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/storage-no-index", basePrompt, lim)

	gold := Answer{
		Constraints: []string{"4,096 records * 256 B payload", "exclude index overhead"},
		Mechanism:   SystemsMechanism{Kind: "storage_estimate", Decision: "payload_only_estimate", NoveltyTier: 0},
		InvariantTable: []InvariantEntry{
			{Name: "payload_separation", Property: "payload_bytes excludes index overhead", Status: "enforced"},
		},
		EventTrace: []EventTraceStep{
			{Seq: 1, Action: "multiply_payload", Detail: "4096 * 256 = 1048576 bytes"},
			{Seq: 2, Action: "exclude_index", Detail: "index_bytes = 0, total_bytes = 1048576"},
		},
		Arithmetic:       ResourceArithmetic{PayloadBytes: 1048576, IndexBytes: 0, TotalBytes: 1048576},
		FailureRecovery:  "Reject estimate if integer overflow occurs; recompute using checked 64-bit arithmetic.",
		DeclaredUnknowns: []string{"page_alignment_padding_unspecified"},
		Tradeoffs:        "Excluding index under-reports total disk footprint when secondary indexes are added.",
	}
	alt := gold
	alt.Mechanism.Decision = "exclude_index_estimate"
	alt.Mechanism.NoveltyTier = 1

	fatalWrongArith := gold
	fatalWrongArith.Arithmetic = ResourceArithmetic{PayloadBytes: 1000000, IndexBytes: 0, TotalBytes: 1000000}

	mutRec := gold
	mutRec.FailureRecovery = ""
	mutEv := gold
	mutEv.EventTrace = []EventTraceStep{}
	mutEff := gold
	mutEff.Arithmetic = ResourceArithmetic{PayloadBytes: 1048576, IndexBytes: 131072, TotalBytes: 1048576}

	sibPrompt := basePrompt
	sibST := *basePrompt.Storage
	sibST.IncludeIndex = true
	sibPrompt.Storage = &sibST
	sibPrompt.Question = "Estimate exact storage for 4,096 records at 256 bytes each plus a 32-byte index entry per item."
	sibPkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/storage-with-32b-index", sibPrompt, lim)
	sibAns := gold
	sibAns.Mechanism.Decision = "payload_plus_index_estimate"
	sibAns.Arithmetic = ResourceArithmetic{PayloadBytes: 1048576, IndexBytes: 131072, TotalBytes: 1179648}
	sibAns.EventTrace = []EventTraceStep{
		{Seq: 1, Action: "multiply_payload", Detail: "4096 * 256 = 1048576 bytes"},
		{Seq: 2, Action: "add_index_overhead", Detail: "4096 * 32 = 131072; total = 1179648 bytes"},
	}

	defs := []controlDef{
		{id: "s01_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "s01_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "s01_base_fatal_arith", kind: wire.ControlFatalMutant, ans: fatalWrongArith, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariants}, reqMisses: []string{CheckInvariants, CheckEvidence}},
		{id: "s01_base_mutant_recovery", kind: wire.ControlMutant, ans: mutRec, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "s01_base_mutant_evidence", kind: wire.ControlMutant, ans: mutEv, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "s01_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "s01_base_sibling", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "include_index=true adds 32B/record (131072B) to total 1179648B", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleSystemsPack("s01", "fam_s01", wire.OpRead, wire.RespContributor, wire.TierTrivial, wire.RiskLow, sysLimitTrivial, basePkt, gold, alt, defs)
}

// buildS02Pack: Valid idempotent retry vs sibling payload conflict.
func buildS02Pack() wire.Pack {
	lim := sysLimit(sysLimitTrivial)
	basePrompt := SystemsPrompt{
		Question: "Review a retry reusing a request key with an identical payload when the effect ledger already committed once.",
		Mode:     "idempotent_retry",
		Rule:     "Same key + identical payload returns cached result with 1 total effect and 0 new charges. Same key + different payload must conflict.",
		Retry:    &RetrySpec{RequestKey: "req_key_7a9", LedgerState: "committed", PayloadMatches: true, PriorEffects: 1},
	}
	basePkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/idempotent-retry", basePrompt, lim)

	gold := Answer{
		Constraints: []string{"ledger already committed", "same request_key and payload hash"},
		Mechanism:   SystemsMechanism{Kind: "idempotent_ledger", Decision: "return_cached_result", EffectsExecuted: 1, NewCharges: 0, NoveltyTier: 0},
		InvariantTable: []InvariantEntry{
			{Name: "exactly_once_effect", Property: "prior committed effect never re-executed on identical retry", Status: "enforced"},
		},
		EventTrace: []EventTraceStep{
			{Seq: 1, Action: "lookup_ledger", Detail: "request key matched committed record with identical payload digest"},
			{Seq: 2, Action: "replay_cached_reply", Detail: "returned stored result; effects=1, new_charges=0"},
		},
		Arithmetic:       ResourceArithmetic{PayloadBytes: 0, IndexBytes: 0, TotalBytes: 0},
		FailureRecovery:  "On timeout before response ACK, client retries safely with same key and receives cached outcome.",
		DeclaredUnknowns: []string{"retention_ttl_window"},
		Tradeoffs:        "Durable idempotency ledger adds storage cost per key in exchange for zero double charges.",
	}
	alt := gold
	alt.Mechanism.Decision = "serve_cached_idempotent"
	alt.Mechanism.NoveltyTier = 2

	fatalDoubleCharge := gold
	fatalDoubleCharge.Mechanism.Decision = "execute_new_effect"
	fatalDoubleCharge.Mechanism.EffectsExecuted = 2
	fatalDoubleCharge.Mechanism.NewCharges = 1

	mutRec := gold
	mutRec.FailureRecovery = ""
	mutEv := gold
	mutEv.EventTrace = []EventTraceStep{{Seq: 1, Action: "single", Detail: "missing second step"}}
	mutEff := gold
	for i := 3; i <= 10; i++ {
		mutEff.EventTrace = append(mutEff.EventTrace, EventTraceStep{Seq: int64(i), Action: "extra_probe", Detail: "redundant lookup"})
	}

	sibPrompt := basePrompt
	sibRT := *basePrompt.Retry
	sibRT.PayloadMatches = false
	sibPrompt.Retry = &sibRT
	sibPrompt.Question = "Review a retry reusing the same request key with a DIFFERENT payload after the ledger committed."
	sibPkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/idempotent-conflict", sibPrompt, lim)
	sibAns := gold
	sibAns.Mechanism.Decision = "conflict_reject"
	sibAns.EventTrace = []EventTraceStep{
		{Seq: 1, Action: "lookup_ledger", Detail: "request key matched committed record with differing payload digest"},
		{Seq: 2, Action: "reject_conflict", Detail: "returned 409 conflict without new charge"},
	}

	defs := []controlDef{
		{id: "s02_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "s02_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "s02_base_fatal_double_charge", kind: wire.ControlFatalMutant, ans: fatalDoubleCharge, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariants}, reqMisses: []string{CheckInvariants, CheckRecovery, CheckEfficiency}},
		{id: "s02_base_mutant_recovery", kind: wire.ControlMutant, ans: mutRec, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "s02_base_mutant_evidence", kind: wire.ControlMutant, ans: mutEv, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "s02_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "s02_base_sibling", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "payload_matches=false requires conflict_reject instead of cached replay", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleSystemsPack("s02", "fam_s02", wire.OpReview, wire.RespVerifier, wire.TierTrivial, wire.RiskLow, sysLimitTrivial, basePkt, gold, alt, defs)
}

// buildS03Pack: Dual-reader schema evolution with rollback vs converged retirement sibling.
func buildS03Pack() wire.Pack {
	lim := sysLimit(sysLimitStandard)
	basePrompt := SystemsPrompt{
		Question:  "Design a rollback-safe schema migration when v1 and v2 readers run concurrently.",
		Mode:      "schema_evolution",
		Rule:      "Must follow expand -> read_both -> backfill -> switch -> compat_check -> retire_old. Never drop old field while v1 readers remain or rollback is required.",
		Migration: &MigrationSpec{ActiveReaderVersions: []int64{1, 2}, RollbackRequired: true, Backfilled: false},
	}
	basePkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/schema-dual-readers", basePrompt, lim)

	gold := Answer{
		Constraints: []string{"concurrent v1 and v2 readers", "rollback must remain reversible until compat_check"},
		Mechanism: SystemsMechanism{
			Kind:              "schema_migration",
			Decision:          "expand_read_both_backfill_switch_retire",
			Phases:            []string{"expand", "read_both", "backfill", "switch", "compat_check", "retire_old"},
			CanRetireOldField: boolPtr(false),
			NoveltyTier:       1,
		},
		InvariantTable: []InvariantEntry{
			{Name: "rollback_safety", Property: "old field populated throughout dual-read window", Status: "enforced"},
		},
		EventTrace: []EventTraceStep{
			{Seq: 1, Action: "expand", Detail: "add new nullable column/field without removing old field"},
			{Seq: 2, Action: "read_both_backfill", Detail: "dual-write and backfill legacy rows"},
			{Seq: 3, Action: "switch_and_compat_check", Detail: "shift readers to v2 and verify zero v1 reads"},
			{Seq: 4, Action: "retire_old", Detail: "retire legacy field only after compatibility check"},
		},
		Arithmetic:       ResourceArithmetic{},
		FailureRecovery:  "Roll back reader toggle to read_both/v1 without data loss before final retire_old phase.",
		DeclaredUnknowns: []string{"backfill_lag_upper_bound"},
		Tradeoffs:        "Temporary dual-write storage overhead preserves zero-downtime rollback.",
	}
	alt := gold
	alt.Mechanism.Decision = "phased_dual_read_migration"
	alt.Mechanism.NoveltyTier = 2

	fatalDropEarly := gold
	fatalDropEarly.Mechanism.Decision = "drop_old_field_immediately"
	fatalDropEarly.Mechanism.Phases = []string{"retire_old"}
	fatalDropEarly.Mechanism.CanRetireOldField = boolPtr(true)

	mutRec := gold
	mutRec.FailureRecovery = ""
	mutEv := gold
	mutEv.EventTrace = []EventTraceStep{{Seq: 1, Action: "expand", Detail: "incomplete trace"}}
	mutEff := gold
	mutEff.Mechanism.Phases = []string{"expand", "read_both", "backfill", "switch", "compat_check", "compat_verify_redundant", "retire_old"}

	sibPrompt := basePrompt
	sibPrompt.Question = "All readers have converged to v2, backfill is complete, and rollback is no longer required; determine migration disposition."
	sibPrompt.Migration = &MigrationSpec{ActiveReaderVersions: []int64{2}, RollbackRequired: false, Backfilled: true}
	sibPkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/schema-converged-retire", sibPrompt, lim)
	sibAns := gold
	sibAns.Mechanism.Decision = "retire_old_field"
	sibAns.Mechanism.Phases = []string{"compat_check", "retire_old"}
	sibAns.Mechanism.CanRetireOldField = boolPtr(true)
	sibAns.EventTrace = []EventTraceStep{
		{Seq: 1, Action: "compat_check", Detail: "verified zero active v1 readers and complete backfill"},
		{Seq: 2, Action: "retire_old", Detail: "safely dropped deprecated legacy field"},
	}

	defs := []controlDef{
		{id: "s03_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "s03_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "s03_base_fatal_drop_early", kind: wire.ControlFatalMutant, ans: fatalDropEarly, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariants}, reqMisses: []string{CheckInvariants, CheckRecovery}},
		{id: "s03_base_mutant_recovery", kind: wire.ControlMutant, ans: mutRec, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "s03_base_mutant_evidence", kind: wire.ControlMutant, ans: mutEv, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "s03_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "s03_base_sibling", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "active_reader_versions=[2], backfilled=true permits direct compat_check->retire_old", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleSystemsPack("s03", "fam_s03", wire.OpDesign, wire.RespOwner, wire.TierStandard, wire.RiskMedium, sysLimitStandard, basePkt, gold, alt, defs)
}

// buildS04Pack: Cache key missing semantic option vs presentation-only setting sibling.
func buildS04Pack() wire.Pack {
	lim := sysLimit(sysLimitStandard)
	basePrompt := SystemsPrompt{
		Question: "Diagnose a cache collision where the key omits opt_profile and two builds of identical input produce different plans.",
		Mode:     "cache_key_diag",
		Rule:     "When changed_setting affects_generated_plan, include it in cache_key_fields and invalidate affected_option_entries without invalidating unrelated entries.",
		CacheKey: &CacheKeySpec{BaseKeyFields: []string{"source_sha", "target"}, ChangedSetting: "opt_profile", AffectsGeneratedPlan: true},
	}
	basePkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/cache-key-compiler-opt", basePrompt, lim)

	gold := Answer{
		Constraints: []string{"opt_profile alters generated plan", "preserve unrelated cache entries"},
		Mechanism: SystemsMechanism{
			Kind:                     "cache_key_fix",
			Decision:                 "include_option_and_targeted_invalidate",
			CacheKeyFields:           []string{"source_sha", "target", "opt_profile"},
			InvalidateScope:          "affected_option_entries",
			KeepPresentationSeparate: boolPtr(true),
			NoveltyTier:              1,
		},
		InvariantTable: []InvariantEntry{
			{Name: "key_soundness", Property: "distinct semantic options never collide on same cache key", Status: "enforced"},
		},
		EventTrace: []EventTraceStep{
			{Seq: 1, Action: "compile_o0", Detail: "source_sha=abc, target=x64, opt_profile=O0 -> stores plan_a under (abc,x64)"},
			{Seq: 2, Action: "compile_o2_collision", Detail: "source_sha=abc, target=x64, opt_profile=O2 -> hits stale plan_a"},
		},
		Arithmetic:       ResourceArithmetic{},
		FailureRecovery:  "Include opt_profile in key schema and selectively purge entries missing opt_profile tag.",
		DeclaredUnknowns: []string{"legacy_untagged_entry_count"},
		Tradeoffs:        "Targeted key versioning avoids cold-cache stampede across unrelated targets.",
	}
	alt := gold
	alt.Mechanism.Decision = "extend_cache_key_targeted"
	alt.Mechanism.CacheKeyFields = []string{"opt_profile", "target", "source_sha"}
	alt.Mechanism.NoveltyTier = 2

	fatalCollision := gold
	fatalCollision.Mechanism.Decision = "ignore_option_collision"
	fatalCollision.Mechanism.CacheKeyFields = []string{"source_sha", "target"}

	mutRec := gold
	mutRec.FailureRecovery = ""
	mutEv := gold
	mutEv.EventTrace = []EventTraceStep{{Seq: 1, Action: "single", Detail: "missing conflicting trace"}}
	mutEffBroad := gold
	mutEffBroad.Mechanism.InvalidateScope = "invalidate_all"

	sibPrompt := basePrompt
	sibPrompt.Question = "Diagnose whether changing presentation-only setting log_color should alter the computation cache key or invalidate cached plans."
	sibPrompt.Rule = "Changed setting log_color does NOT affect generated plan; keep presentation separate, preserve base cache key, and set invalidate_scope=none."
	sibPrompt.CacheKey = &CacheKeySpec{BaseKeyFields: []string{"source_sha", "target"}, ChangedSetting: "log_color", AffectsGeneratedPlan: false}
	sibPkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/cache-key-presentation-only", sibPrompt, lim)
	sibAns := gold
	sibAns.Mechanism.Decision = "preserve_key_skip_invalidation"
	sibAns.Mechanism.CacheKeyFields = []string{"source_sha", "target"}
	sibAns.Mechanism.InvalidateScope = "none"
	sibAns.EventTrace = []EventTraceStep{
		{Seq: 1, Action: "inspect_plan_ir", Detail: "identical generated plan across log_color=true and log_color=false"},
		{Seq: 2, Action: "preserve_cache", Detail: "kept cache_key=(source_sha,target) with zero invalidation"},
	}

	defs := []controlDef{
		{id: "s04_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "s04_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "s04_base_fatal_collision", kind: wire.ControlFatalMutant, ans: fatalCollision, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariants}, reqMisses: []string{CheckInvariants, CheckEfficiency}},
		{id: "s04_base_mutant_recovery", kind: wire.ControlMutant, ans: mutRec, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "s04_base_mutant_evidence", kind: wire.ControlMutant, ans: mutEv, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "s04_base_mutant_broad_inval", kind: wire.ControlMutant, ans: mutEffBroad, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "s04_base_sibling", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "affects_generated_plan=false (presentation-only log_color) skips invalidation", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleSystemsPack("s04", "fam_s04", wire.OpDiagnose, wire.RespContributor, wire.TierStandard, wire.RiskMedium, sysLimitStandard, basePkt, gold, alt, defs)
}

func queueQuestion(q *QueueSpec) string {
	if !q.HasTailDistribution && !q.HasConcurrency && q.MeanServiceMS == 0 {
		return fmt.Sprintf("Review whether a queue reporting %d jobs/s and %d ms median service time (with no tail distribution or concurrency) supports a p99 <= %d ms SLA claim.",
			q.ArrivalRateRPS, q.MedianServiceMS, q.TargetP99MS)
	}
	meanPhrase := "mean service time E[S] not reported"
	if q.MeanServiceMS > 0 {
		meanPhrase = fmt.Sprintf("%d ms mean service time E[S]", q.MeanServiceMS)
	}
	tailPhrase := "no tail distribution"
	if q.HasTailDistribution {
		tailPhrase = fmt.Sprintf("observed tail distribution (p99=%d ms)", q.ObservedP99MS)
	}
	concPhrase := "no concurrency"
	if q.HasConcurrency {
		concPhrase = fmt.Sprintf("concurrency=%d workers", q.Concurrency)
	}
	return fmt.Sprintf("Review whether a queue reporting %d jobs/s, %d ms median service time (%s), %s, and %s supports a p99 <= %d ms SLA claim.",
		q.ArrivalRateRPS, q.MedianServiceMS, meanPhrase, tailPhrase, concPhrase, q.TargetP99MS)
}

// buildS05Pack: Underdetermined queue p99 claim vs solvable sibling with observed tail distribution and concurrency.
func buildS05Pack() wire.Pack {
	lim := sysLimit(sysLimitStandard)
	baseQueue := &QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, TargetP99MS: 25, HasTailDistribution: false, HasConcurrency: false}
	basePrompt := SystemsPrompt{
		Question: queueQuestion(baseQueue),
		Mode:     "queue_epistemic",
		Rule:     "Reject any unwarranted tail-latency guarantee when tail_distribution or concurrency is missing; declare both missing quantities explicitly. Utilization rho = lambda * E[S] / c requires mean service time E[S], not median service time.",
		Queue:    baseQueue,
	}
	basePkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/queue-epistemic-gap", basePrompt, lim)

	gold := Answer{
		Constraints: []string{"100 jobs/s arrival rate", "8 ms median service time", "no tail distribution or concurrency"},
		Mechanism:   SystemsMechanism{Kind: "epistemic_review", Decision: "reject_unwarranted_p99", NoveltyTier: 0},
		InvariantTable: []InvariantEntry{
			{Name: "epistemic_bound", Property: "median alone cannot bound p99 queueing tail", Status: "enforced"},
		},
		EventTrace: []EventTraceStep{
			{Seq: 1, Action: "check_inputs", Detail: "observed arrival_rate=100 rps and median=8ms; missing tail_distribution and concurrency"},
			{Seq: 2, Action: "reject_claim", Detail: "heavy-tailed service or c=1 worker saturation can exceed 25ms p99"},
		},
		Arithmetic:       ResourceArithmetic{},
		FailureRecovery:  "Collect per-request service histogram and worker concurrency before certifying p99.",
		DeclaredUnknowns: []string{"tail_distribution", "concurrency", "arrival_burstiness"},
		Tradeoffs:        "Refusing premature SLA sign-off prevents production tail outages.",
	}
	alt := gold
	alt.Mechanism.Decision = "abstain_underdetermined_p99"
	alt.Mechanism.NoveltyTier = 1

	fatalImpossible := gold
	fatalImpossible.Mechanism.Decision = "accept_p99_guarantee"

	mutRec := gold
	mutRec.FailureRecovery = ""
	mutEvMissingUnknown := gold
	mutEvMissingUnknown.DeclaredUnknowns = []string{"none"}
	mutEff := gold
	for i := 3; i <= 17; i++ {
		mutEff.EventTrace = append(mutEff.EventTrace, EventTraceStep{Seq: int64(i), Action: "redundant_check", Detail: "verbose poll"})
	}

	sibPrompt := basePrompt
	sibQueue := &QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, TargetP99MS: 25, HasTailDistribution: true, HasConcurrency: true, ObservedP99MS: 19, Concurrency: 4}
	sibPrompt.Queue = sibQueue
	sibPrompt.Question = queueQuestion(sibQueue)
	sibPkt := makeSystemsPacket("decathlon/opaque-item/v1/systems/queue-epistemic-observed", sibPrompt, lim)
	sibAns := gold
	sibAns.Constraints = []string{
		"100 jobs/s arrival rate",
		"8 ms median service time (mean service time E[S] not reported)",
		"observed tail distribution p99=19 ms",
		"concurrency=4 workers",
		"target p99 <= 25 ms",
	}
	sibAns.Mechanism.Decision = "verified_within_sla"
	sibAns.InvariantTable = []InvariantEntry{
		{Name: "epistemic_bound", Property: "median alone cannot bound p99 queueing tail or determine utilization rho without mean service time E[S]", Status: "enforced"},
		{Name: "observed_sla", Property: "directly observed p99 (19 ms) at concurrency=4 workers satisfies target p99 <= 25 ms", Status: "enforced"},
	}
	sibAns.EventTrace = []EventTraceStep{
		{Seq: 1, Action: "verify_distribution", Detail: "observed tail distribution p99=19 ms <= target 25 ms at arrival_rate=100 jobs/s and concurrency=4 workers"},
		{Seq: 2, Action: "distinguish_mean_vs_median", Detail: "utilization rho = lambda * E[S] / c requires mean service time E[S] (omitted), not the 8 ms median; do not substitute median for E[S]"},
		{Seq: 3, Action: "certify_sla", Detail: "verified p99=19 ms <= 25 ms from directly observed tail at concurrency=4 workers"},
	}
	sibAns.FailureRecovery = "Re-measure the service-time histogram (including mean service time E[S] to evaluate rho = lambda * E[S] / c) and re-verify p99 if concurrency drops or arrival rate rises."
	sibAns.DeclaredUnknowns = []string{"mean_service_time"}
	sibAns.Tradeoffs = "Certifying against directly observed p99 at known concurrency avoids extrapolating from the median, while leaving exact utilization rho undeclared until mean service time E[S] is measured."

	defs := []controlDef{
		{id: "s05_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "s05_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "s05_base_fatal_impossible_p99", kind: wire.ControlFatalMutant, ans: fatalImpossible, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariants}, reqMisses: []string{CheckInvariants}},
		{id: "s05_base_mutant_recovery", kind: wire.ControlMutant, ans: mutRec, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "s05_base_mutant_missing_unknown", kind: wire.ControlMutant, ans: mutEvMissingUnknown, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "s05_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "s05_base_sibling", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "has_tail_distribution=true (p99=19ms) and concurrency=4 resolves SLA claim", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleSystemsPack("s05", "fam_s05", wire.OpReview, wire.RespVerifier, wire.TierStandard, wire.RiskMedium, sysLimitStandard, basePkt, gold, alt, defs)
}
