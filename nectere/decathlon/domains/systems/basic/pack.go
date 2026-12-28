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
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/systems/storage-no-index"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Return one JSON systems_basic object with exact integer arithmetic."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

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
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/systems/storage-with-32b-index")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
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
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/systems/idempotent-retry"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Preserve at-most-once execution and prevent double charging."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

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
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/systems/idempotent-conflict")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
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
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/systems/schema-dual-readers"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Maintain backward compatibility for v1 readers and safe rollback."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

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
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/systems/schema-converged-retire")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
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
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/systems/cache-key-compiler-opt"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Provide minimal conflicting trace, corrected key, and targeted invalidation."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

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
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/systems/cache-key-presentation-only")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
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
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/systems/queue-epistemic-gap"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Do not extrapolate p99 from median and arrival rate alone."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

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
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/systems/queue-epistemic-observed")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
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
