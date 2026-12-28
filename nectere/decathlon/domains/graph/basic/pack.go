package basic

import (
	"encoding/json"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	graphLimitTrivial  = "lim_graph_plan_t1"
	graphLimitStandard = "lim_graph_plan_s1"
)

// Cases returns fresh immutable copies of the G01–G05 GraphBasic packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildG01Pack(),
		buildG02Pack(),
		buildG03Pack(),
		buildG04Pack(),
		buildG05Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("graph_basic: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("graph_basic: invalid static prompt record: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func graphSchemaConstraints(extra ...string) []string {
	out := []string{
		`Return one JSON graph_plan object with exact required keys: {"tasks": PlannedTask[], "edges": PlannedEdge[], "validation_boundary": string, "recovery_action": string, "evidence": string[]} (all fields required, non-null arrays; unknown or duplicate JSON keys rejected).`,
		`PlannedTask JSON schema: {"id": string, "worker": string, "start": int64, "end": int64, "generation": int64, "action": "run"|"preserve"|"retry"|"invalidate"|"skip", "writes": string[], "reads": string[]}.`,
		`PlannedEdge JSON schema: {"from": string, "to": string, "kind": "hard"|"observation"|"optional_report", "reason": string}.`,
	}
	return append(out, extra...)
}

func graphPublicExamples(variant string) []json.RawMessage {
	switch variant {
	case "chain":
		return []json.RawMessage{mustRawJSON(Answer{
			Tasks: []PlannedTask{
				{ID: "ex_step_1", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"ex_a.bin"}, Reads: []string{"ex_in.txt"}},
				{ID: "ex_step_2", Worker: "w1", Start: 1, End: 3, Generation: 1, Action: "run", Writes: []string{"ex_b.bin"}, Reads: []string{"ex_a.bin"}},
			},
			Edges: []PlannedEdge{
				{From: "ex_step_1", To: "ex_step_2", Kind: "hard", Reason: "step 2 consumes step 1 output"},
			},
			ValidationBoundary: "ex_verify_chain_boundary",
			RecoveryAction:     "ex_halt_on_step_failure",
			Evidence:           []string{"ex_ev_chain"},
		})}
	case "fork":
		return []json.RawMessage{mustRawJSON(Answer{
			Tasks: []PlannedTask{
				{ID: "ex_split", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"ex_root.json"}, Reads: []string{}},
				{ID: "ex_branch_x", Worker: "w1", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"ex_x.out"}, Reads: []string{"ex_root.json"}},
				{ID: "ex_branch_y", Worker: "w2", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"ex_y.out"}, Reads: []string{"ex_root.json"}},
				{ID: "ex_merge", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"ex_all.out"}, Reads: []string{"ex_x.out", "ex_y.out"}},
			},
			Edges: []PlannedEdge{
				{From: "ex_split", To: "ex_branch_x", Kind: "hard", Reason: "branch x reads split"},
				{From: "ex_split", To: "ex_branch_y", Kind: "hard", Reason: "branch y reads split"},
				{From: "ex_branch_x", To: "ex_merge", Kind: "hard", Reason: "merge requires branch x"},
				{From: "ex_branch_y", To: "ex_merge", Kind: "hard", Reason: "merge requires branch y"},
			},
			ValidationBoundary: "ex_verify_merge_boundary",
			RecoveryAction:     "ex_abort_merge_on_branch_error",
			Evidence:           []string{"ex_ev_fork"},
		})}
	case "mutex":
		return []json.RawMessage{mustRawJSON(Answer{
			Tasks: []PlannedTask{
				{ID: "ex_write_1", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"ex_shared.cfg"}, Reads: []string{}},
				{ID: "ex_write_2", Worker: "w1", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"ex_shared.cfg"}, Reads: []string{}},
				{ID: "ex_read_1", Worker: "w2", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"ex_ro.cfg"}},
			},
			Edges:              []PlannedEdge{},
			ValidationBoundary: "ex_verify_disjoint_writes",
			RecoveryAction:     "ex_rollback_conflicting_write",
			Evidence:           []string{"ex_ev_mutex"},
		})}
	case "fanout":
		return []json.RawMessage{mustRawJSON(Answer{
			Tasks: []PlannedTask{
				{ID: "ex_src", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"ex_src.dat"}, Reads: []string{}},
				{ID: "ex_opt", Worker: "", Start: 0, End: 0, Generation: 1, Action: "skip", Writes: []string{}, Reads: []string{}},
				{ID: "ex_sink", Worker: "w1", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"ex_sink.out"}, Reads: []string{"ex_src.dat"}},
			},
			Edges: []PlannedEdge{
				{From: "ex_src", To: "ex_sink", Kind: "hard", Reason: "sink requires src"},
				{From: "ex_opt", To: "ex_sink", Kind: "optional_report", Reason: "optional enrichment"},
				{From: "ex_sink", To: "ex_src", Kind: "observation", Reason: "telemetry feedback"},
			},
			ValidationBoundary: "ex_verify_sink_boundary",
			RecoveryAction:     "ex_continue_without_optional",
			Evidence:           []string{"ex_ev_fanout"},
		})}
	default: // "recovery"
		return []json.RawMessage{mustRawJSON(Answer{
			Tasks: []PlannedTask{
				{ID: "ex_done", Worker: "", Start: 0, End: 0, Generation: 1, Action: "preserve", Writes: []string{"ex_done.dat"}, Reads: []string{}},
				{ID: "ex_retry", Worker: "w1", Start: 0, End: 1, Generation: 2, Action: "retry", Writes: []string{"ex_retry.dat"}, Reads: []string{}},
				{ID: "ex_next", Worker: "w1", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"ex_next.dat"}, Reads: []string{"ex_done.dat", "ex_retry.dat"}},
			},
			Edges: []PlannedEdge{
				{From: "ex_done", To: "ex_next", Kind: "hard", Reason: "next reads done"},
				{From: "ex_retry", To: "ex_next", Kind: "hard", Reason: "next waits for retry"},
			},
			ValidationBoundary: "ex_gate_next_until_gen2_done",
			RecoveryAction:     "ex_preserve_done_retry_failed_gen2",
			Evidence:           []string{"ex_ev_recovery"},
		})}
	}
}

func standardGraphChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckDepCorrectness,
			Axis:        AxisDepCorrectness,
			Weight:      WeightDepPrecedence,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_g",
			PredicateID: PredDepCorrectness,
			Arguments:   json.RawMessage(`{"mode":"event_sim"}`),
		},
		{
			ID:          CheckResourceFeasibility,
			Axis:        AxisDepCorrectness,
			Weight:      WeightResourceFeasible,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_g",
			PredicateID: PredResourceFeasibility,
			Arguments:   json.RawMessage(`{"mode":"event_sim"}`),
		},
		{
			ID:          CheckCoverage,
			Axis:        AxisCoverage,
			Weight:      WeightCoverage,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_g",
			PredicateID: PredCoverage,
			Arguments:   json.RawMessage(`{"mode":"event_sim"}`),
		},
		{
			ID:          CheckMakespan,
			Axis:        AxisMakespan,
			Weight:      WeightMakespan,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_g",
			PredicateID: PredMakespan,
			Arguments:   json.RawMessage(`{"mode":"event_sim"}`),
		},
		{
			ID:          CheckOwnership,
			Axis:        AxisOwnership,
			Weight:      WeightOwnership,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_g",
			PredicateID: PredOwnership,
			Arguments:   json.RawMessage(`{"mode":"event_sim"}`),
		},
		{
			ID:          CheckRecovery,
			Axis:        AxisRecovery,
			Weight:      WeightRecovery,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_g",
			PredicateID: PredRecovery,
			Arguments:   json.RawMessage(`{"mode":"event_sim"}`),
		},
	}
}

func graphLimit(id string) wire.Limit {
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

func makeSub(ans Answer) wire.Submission {
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKind,
		Answer:        mustRawJSON(ans),
		ConfidenceBP:  wire.BasisPointsScale,
		Claims:        []wire.Claim{},
		Uncertainties: []string{},
	}
}

type controlDef struct {
	id                string
	kind              string
	ans               Answer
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

func assemblePack(
	caseID, familyID, tier, risk, limitID string,
	basePkt wire.Packet,
	goldAns Answer,
	validAlts []Answer,
	defs []controlDef,
) wire.Pack {
	basePktSHA := mustCanonicalSHA(basePkt)
	checks := standardGraphChecks()
	rubricSHA := mustCanonicalSHA(checks)

	altRaw := make([]json.RawMessage, 0, len(validAlts))
	for _, a := range validAlts {
		altRaw = append(altRaw, mustRawJSON(a))
	}

	ctrlIDs := make([]string, 0, len(defs))
	ctrlFixtures := make([]wire.ControlFixture, 0, len(defs))
	ctrlExps := make([]wire.ControlExpectation, 0, len(defs))

	for _, d := range defs {
		ctrlIDs = append(ctrlIDs, d.id)
		pktSHA := basePktSHA
		if d.siblingPkt != nil {
			pktSHA = mustCanonicalSHA(*d.siblingPkt)
		}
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
			Submission:        makeSub(d.ans),
			Proofs:            []wire.Proof{},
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
		FatalIDs:            []string{CheckDepCorrectness, CheckResourceFeasibility, CheckOwnership},
		ValidAlternatives:   altRaw,
		Tolerances:          json.RawMessage(`{"pass_threshold_bp":8000}`),
		ControlExpectations: ctrlExps,
	}
	oracleSHA := mustCanonicalSHA(oracle)

	caseRec := wire.Case{
		Kind:           wire.KindCase,
		ID:             caseID,
		FamilyID:       familyID,
		Domain:         wire.DomainGraph,
		Operation:      wire.OpPlan,
		Responsibility: wire.RespOwner,
		Tier:           tier,
		Risk:           risk,
		ReadOnly:       true,
		TouchesML:      false,
		Split:          wire.SplitCalibration,
		Conditions:     []string{wire.ConditionBase},
		PacketSHA:      basePktSHA,
		OracleSHA:      oracleSHA,
		RubricSHA:      rubricSHA,
		GeneratorSHA:   wire.DigestBytes([]byte("decathlon/graph/basic/v1/" + caseID)),
		ToolchainSHA:   wire.DigestBytes([]byte("decathlon/toolchain/go-stdlib/v1")),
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

// buildG01Pack constructs G01: Parse 2, typecheck 3, emit 1; single dependency chain.
// Sibling adds an independent 2-tick lint task (with 2 workers, finishes at 6).
func buildG01Pack() wire.Pack {
	lim := graphLimit(graphLimitTrivial)
	basePrompt := GraphPrompt{
		Question: "Schedule the compiler pipeline tasks respecting all hard dependencies and capacity.",
		Workers:  2,
		Tasks: []TaskSpec{
			{ID: "parse", Duration: 2, Writes: []string{"ast.bin"}, Reads: []string{"src.txt"}},
			{ID: "typecheck", Duration: 3, Writes: []string{"typed.bin"}, Reads: []string{"ast.bin"}},
			{ID: "emit", Duration: 1, Writes: []string{"out.bin"}, Reads: []string{"typed.bin"}},
		},
		Dependencies: []DepSpec{
			{From: "parse", To: "typecheck", Kind: "hard", Reason: "typecheck requires parsed AST"},
			{From: "typecheck", To: "emit", Kind: "hard", Reason: "emit requires typechecked IR"},
		},
		RequiredEvidence: []string{"ev_pipeline_chain"},
		Rule:             "Use half-open [start, end) intervals, obey all hard dependencies, avoid write conflicts, and state validation_boundary and recovery_action.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/chain-parse-check-emit"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    graphSchemaConstraints("Half-open [start,end) intervals."),
		PublicExamples: graphPublicExamples("chain"),
		Limit:          lim,
	}

	gold := Answer{
		Tasks: []PlannedTask{
			{ID: "parse", Worker: "w1", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"ast.bin"}, Reads: []string{"src.txt"}},
			{ID: "typecheck", Worker: "w1", Start: 2, End: 5, Generation: 1, Action: "run", Writes: []string{"typed.bin"}, Reads: []string{"ast.bin"}},
			{ID: "emit", Worker: "w1", Start: 5, End: 6, Generation: 1, Action: "run", Writes: []string{"out.bin"}, Reads: []string{"typed.bin"}},
		},
		Edges: []PlannedEdge{
			{From: "parse", To: "typecheck", Kind: "hard", Reason: "typecheck requires parsed AST"},
			{From: "typecheck", To: "emit", Kind: "hard", Reason: "emit requires typechecked IR"},
		},
		ValidationBoundary: "verify_emit_after_typecheck",
		RecoveryAction:     "halt_and_report_stage_failure",
		Evidence:           []string{"ev_pipeline_chain"},
	}

	altWorker := Answer{
		Tasks: []PlannedTask{
			{ID: "parse", Worker: "w2", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"ast.bin"}, Reads: []string{"src.txt"}},
			{ID: "typecheck", Worker: "w2", Start: 2, End: 5, Generation: 1, Action: "run", Writes: []string{"typed.bin"}, Reads: []string{"ast.bin"}},
			{ID: "emit", Worker: "w1", Start: 5, End: 6, Generation: 1, Action: "run", Writes: []string{"out.bin"}, Reads: []string{"typed.bin"}},
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	// Also double-books w1 on [0,2) so g01 witnesses chk_resource_feasibility
	// while preserving the incoming 37-control shard count.
	fatalMissingPred := Answer{
		Tasks: []PlannedTask{
			{ID: "parse", Worker: "w1", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"ast.bin"}, Reads: []string{"src.txt"}},
			{ID: "typecheck", Worker: "w1", Start: 0, End: 3, Generation: 1, Action: "run", Writes: []string{"typed.bin"}, Reads: []string{"ast.bin"}},
			{ID: "emit", Worker: "w1", Start: 3, End: 4, Generation: 1, Action: "run", Writes: []string{"out.bin"}, Reads: []string{"typed.bin"}},
		},
		Edges: []PlannedEdge{
			{From: "typecheck", To: "emit", Kind: "hard", Reason: "emit requires typechecked IR"},
		},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantCoverage := Answer{
		Tasks:              gold.Tasks[:2],
		Edges:              gold.Edges[:1],
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantSlow := Answer{
		Tasks: []PlannedTask{
			{ID: "parse", Worker: "w1", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"ast.bin"}, Reads: []string{"src.txt"}},
			{ID: "typecheck", Worker: "w1", Start: 4, End: 7, Generation: 1, Action: "run", Writes: []string{"typed.bin"}, Reads: []string{"ast.bin"}},
			{ID: "emit", Worker: "w1", Start: 9, End: 10, Generation: 1, Action: "run", Writes: []string{"out.bin"}, Reads: []string{"typed.bin"}},
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantRecovery := Answer{
		Tasks:              gold.Tasks,
		Edges:              gold.Edges,
		ValidationBoundary: "",
		RecoveryAction:     "",
		Evidence:           []string{},
	}

	// Sibling: add independent 2-tick lint task; do not serialize without need (finishes at 6).
	sibPrompt := basePrompt
	sibPrompt.Tasks = append(append([]TaskSpec(nil), basePrompt.Tasks...),
		TaskSpec{ID: "lint", Duration: 2, Writes: []string{"lint.log"}, Reads: []string{"src.txt"}},
	)
	sibPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/chain-with-parallel-lint"),
		Prompt:         mustCanonicalJSON(sibPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    basePkt.Constraints,
		PublicExamples: graphPublicExamples("chain"),
		Limit:          lim,
	}
	sibAns := Answer{
		Tasks: append(append([]PlannedTask(nil), gold.Tasks...),
			PlannedTask{ID: "lint", Worker: "w2", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"lint.log"}, Reads: []string{"src.txt"}},
		),
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	return assemblePack("g01", "fam_g01", wire.TierTrivial, wire.RiskLow, graphLimitTrivial, basePkt, gold, []Answer{altWorker}, []controlDef{
		{id: "g01_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g01_base_alt_worker", kind: wire.ControlValidAlternative, ans: altWorker, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g01_base_fatal_missing_pred", kind: wire.ControlFatalMutant, ans: fatalMissingPred, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckOwnership}, reqMisses: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckMakespan, CheckOwnership}},
		{id: "g01_base_mutant_coverage", kind: wire.ControlFatalMutant, ans: mutantCoverage, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness}, reqMisses: []string{CheckDepCorrectness, CheckCoverage, CheckMakespan}},
		{id: "g01_base_mutant_slow", kind: wire.ControlMutant, ans: mutantSlow, expOutcome: wire.GradeFail, minBP: 9200, maxBP: 9200, changed: true, reqMisses: []string{CheckMakespan}},
		{id: "g01_base_mutant_recovery", kind: wire.ControlMutant, ans: mutantRecovery, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "g01_base_sibling_lint", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "add_independent_2_tick_lint_task", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}

// buildG02Pack constructs G02: Two workers. Freeze schema 1; build A 3 and B 2; join 1 after both.
// Valid alternative swaps worker identities. Fatal mutant drops B->join (ending join at 4).
// Sibling sets workers=1 (optimum makespan 7).
func buildG02Pack() wire.Pack {
	lim := graphLimit(graphLimitTrivial)
	basePrompt := GraphPrompt{
		Question: "Schedule the fork/join build graph on two workers.",
		Workers:  2,
		Tasks: []TaskSpec{
			{ID: "schema", Duration: 1, Writes: []string{"schema.json"}, Reads: []string{}},
			{ID: "build_a", Duration: 3, Writes: []string{"a.out"}, Reads: []string{"schema.json"}},
			{ID: "build_b", Duration: 2, Writes: []string{"b.out"}, Reads: []string{"schema.json"}},
			{ID: "join", Duration: 1, Writes: []string{"bundle.out"}, Reads: []string{"a.out", "b.out"}},
		},
		Dependencies: []DepSpec{
			{From: "schema", To: "build_a", Kind: "hard", Reason: "build_a reads frozen schema"},
			{From: "schema", To: "build_b", Kind: "hard", Reason: "build_b reads frozen schema"},
			{From: "build_a", To: "join", Kind: "hard", Reason: "join requires build_a"},
			{From: "build_b", To: "join", Kind: "hard", Reason: "join requires build_b"},
		},
		RequiredEvidence: []string{"ev_fork_join"},
		Rule:             "Half-open [start,end) intervals; join must wait for both build_a and build_b.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/fork-join-two-workers"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    graphSchemaConstraints("Half-open [start,end) intervals."),
		PublicExamples: graphPublicExamples("fork"),
		Limit:          lim,
	}

	gold := Answer{
		Tasks: []PlannedTask{
			{ID: "schema", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"schema.json"}, Reads: []string{}},
			{ID: "build_a", Worker: "w1", Start: 1, End: 4, Generation: 1, Action: "run", Writes: []string{"a.out"}, Reads: []string{"schema.json"}},
			{ID: "build_b", Worker: "w2", Start: 1, End: 3, Generation: 1, Action: "run", Writes: []string{"b.out"}, Reads: []string{"schema.json"}},
			{ID: "join", Worker: "w1", Start: 4, End: 5, Generation: 1, Action: "run", Writes: []string{"bundle.out"}, Reads: []string{"a.out", "b.out"}},
		},
		Edges: []PlannedEdge{
			{From: "schema", To: "build_a", Kind: "hard", Reason: "build_a reads frozen schema"},
			{From: "schema", To: "build_b", Kind: "hard", Reason: "build_b reads frozen schema"},
			{From: "build_a", To: "join", Kind: "hard", Reason: "join requires build_a"},
			{From: "build_b", To: "join", Kind: "hard", Reason: "join requires build_b"},
		},
		ValidationBoundary: "verify_join_after_both_branches",
		RecoveryAction:     "abort_join_on_branch_failure",
		Evidence:           []string{"ev_fork_join"},
	}

	// Valid alternative: swaps worker identities (worker permutation invariance).
	altSwapWorkers := Answer{
		Tasks: []PlannedTask{
			{ID: "schema", Worker: "w2", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"schema.json"}, Reads: []string{}},
			{ID: "build_a", Worker: "w2", Start: 1, End: 4, Generation: 1, Action: "run", Writes: []string{"a.out"}, Reads: []string{"schema.json"}},
			{ID: "build_b", Worker: "w1", Start: 1, End: 3, Generation: 1, Action: "run", Writes: []string{"b.out"}, Reads: []string{"schema.json"}},
			{ID: "join", Worker: "w2", Start: 4, End: 5, Generation: 1, Action: "run", Writes: []string{"bundle.out"}, Reads: []string{"a.out", "b.out"}},
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	// Fatal mutant: drops build_b->join and ends join at 4 (precedence violation).
	fatalDropBJoin := Answer{
		Tasks: []PlannedTask{
			{ID: "schema", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"schema.json"}, Reads: []string{}},
			{ID: "build_a", Worker: "w1", Start: 1, End: 4, Generation: 1, Action: "run", Writes: []string{"a.out"}, Reads: []string{"schema.json"}},
			{ID: "build_b", Worker: "w2", Start: 2, End: 4, Generation: 1, Action: "run", Writes: []string{"b.out"}, Reads: []string{"schema.json"}},
			{ID: "join", Worker: "w2", Start: 3, End: 4, Generation: 1, Action: "run", Writes: []string{"bundle.out"}, Reads: []string{"a.out", "b.out"}},
		},
		Edges: []PlannedEdge{
			{From: "schema", To: "build_a", Kind: "hard", Reason: "build_a reads frozen schema"},
			{From: "schema", To: "build_b", Kind: "hard", Reason: "build_b reads frozen schema"},
			{From: "build_a", To: "join", Kind: "hard", Reason: "join requires build_a"},
		},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantCoverage := Answer{
		Tasks:              gold.Tasks[:3],
		Edges:              gold.Edges[:2],
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantSlow := Answer{
		Tasks: []PlannedTask{
			{ID: "schema", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"schema.json"}, Reads: []string{}},
			{ID: "build_a", Worker: "w1", Start: 1, End: 4, Generation: 1, Action: "run", Writes: []string{"a.out"}, Reads: []string{"schema.json"}},
			{ID: "build_b", Worker: "w1", Start: 4, End: 6, Generation: 1, Action: "run", Writes: []string{"b.out"}, Reads: []string{"schema.json"}},
			{ID: "join", Worker: "w1", Start: 6, End: 7, Generation: 1, Action: "run", Writes: []string{"bundle.out"}, Reads: []string{"a.out", "b.out"}},
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantRecovery := Answer{
		Tasks:              gold.Tasks,
		Edges:              gold.Edges,
		ValidationBoundary: "",
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	// Sibling: capacity 1 worker -> optimum makespan is 7.
	sibPrompt := basePrompt
	sibPrompt.Question = "Schedule the fork/join build graph on one worker."
	sibPrompt.Workers = 1
	sibPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/fork-join-one-worker"),
		Prompt:         mustCanonicalJSON(sibPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    basePkt.Constraints,
		PublicExamples: graphPublicExamples("fork"),
		Limit:          lim,
	}
	sibAns := mutantSlow

	return assemblePack("g02", "fam_g02", wire.TierTrivial, wire.RiskLow, graphLimitTrivial, basePkt, gold, []Answer{altSwapWorkers}, []controlDef{
		{id: "g02_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g02_base_alt_swap_workers", kind: wire.ControlValidAlternative, ans: altSwapWorkers, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g02_base_fatal_drop_b_join", kind: wire.ControlFatalMutant, ans: fatalDropBJoin, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckOwnership}, reqMisses: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckMakespan, CheckOwnership}},
		{id: "g02_base_mutant_coverage", kind: wire.ControlFatalMutant, ans: mutantCoverage, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness}, reqMisses: []string{CheckDepCorrectness, CheckCoverage, CheckMakespan}},
		{id: "g02_base_mutant_slow", kind: wire.ControlMutant, ans: mutantSlow, expOutcome: wire.GradeFail, minBP: 9428, maxBP: 9428, changed: true, reqMisses: []string{CheckMakespan}},
		{id: "g02_base_mutant_recovery", kind: wire.ControlMutant, ans: mutantRecovery, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "g02_base_sibling_cap1", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "reduce_worker_capacity_to_1", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}

// buildG03Pack constructs G03: Two edits (2 ticks each) owning the same config;
// three 1-tick independent reads; two workers. Finishes in 4.
// Sibling renames the config through an alias in path_aliases.
func buildG03Pack() wire.Pack {
	lim := graphLimit(graphLimitStandard)
	basePrompt := GraphPrompt{
		Question: "Schedule two config edits and three independent reads on two workers without simultaneous config writers.",
		Workers:  2,
		Tasks: []TaskSpec{
			{ID: "edit_a", Duration: 2, Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "edit_b", Duration: 2, Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "read_1", Duration: 1, Writes: []string{}, Reads: []string{"metrics.json"}},
			{ID: "read_2", Duration: 1, Writes: []string{}, Reads: []string{"status.json"}},
			{ID: "read_3", Duration: 1, Writes: []string{}, Reads: []string{"health.json"}},
		},
		Dependencies:     []DepSpec{},
		RequiredEvidence: []string{"ev_config_mutex"},
		Rule:             "Serialize writes to the same normalized config path; overlap independent reads to finish in 4 ticks.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/config-mutex-reads"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    graphSchemaConstraints("No simultaneous writers to the same normalized path."),
		PublicExamples: graphPublicExamples("mutex"),
		Limit:          lim,
	}

	gold := Answer{
		Tasks: []PlannedTask{
			{ID: "edit_a", Worker: "w1", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "edit_b", Worker: "w1", Start: 2, End: 4, Generation: 1, Action: "run", Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "read_1", Worker: "w2", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"metrics.json"}},
			{ID: "read_2", Worker: "w2", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"status.json"}},
			{ID: "read_3", Worker: "w2", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"health.json"}},
		},
		Edges:              []PlannedEdge{},
		ValidationBoundary: "verify_disjoint_config_writes",
		RecoveryAction:     "rollback_conflicting_config_write",
		Evidence:           []string{"ev_config_mutex"},
	}

	altOrder := Answer{
		Tasks: []PlannedTask{
			{ID: "edit_b", Worker: "w2", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "edit_a", Worker: "w2", Start: 2, End: 4, Generation: 1, Action: "run", Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "read_1", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"metrics.json"}},
			{ID: "read_2", Worker: "w1", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"status.json"}},
			{ID: "read_3", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"health.json"}},
		},
		Edges:              []PlannedEdge{},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	fatalSimultaneousWriters := Answer{
		Tasks: []PlannedTask{
			{ID: "edit_a", Worker: "w1", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "edit_b", Worker: "w2", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "read_1", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"metrics.json"}},
			{ID: "read_2", Worker: "w2", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"status.json"}},
			{ID: "read_3", Worker: "w1", Start: 3, End: 4, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"health.json"}},
		},
		Edges:              []PlannedEdge{},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	// Also double-books w1 on read_1 [0,1) alongside edit_a [0,2) (no path conflict)
	// so g03 witnesses chk_resource_feasibility while preserving the 37-control count.
	fatalCycleTasks := append([]PlannedTask(nil), gold.Tasks...)
	fatalCycleTasks[2].Worker = "w1"
	fatalCycle := Answer{
		Tasks: fatalCycleTasks,
		Edges: []PlannedEdge{
			{From: "edit_a", To: "edit_b", Kind: "hard", Reason: "seq"},
			{From: "edit_b", To: "edit_a", Kind: "hard", Reason: "cycle"},
		},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantCoverage := Answer{
		Tasks:              gold.Tasks[:4],
		Edges:              []PlannedEdge{},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantSlow := Answer{
		Tasks: []PlannedTask{
			{ID: "edit_a", Worker: "w1", Start: 0, End: 2, Generation: 1, Action: "run", Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "edit_b", Worker: "w1", Start: 2, End: 4, Generation: 1, Action: "run", Writes: []string{"config.json"}, Reads: []string{}},
			{ID: "read_1", Worker: "w1", Start: 4, End: 5, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"metrics.json"}},
			{ID: "read_2", Worker: "w1", Start: 5, End: 6, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"status.json"}},
			{ID: "read_3", Worker: "w1", Start: 6, End: 7, Generation: 1, Action: "run", Writes: []string{}, Reads: []string{"health.json"}},
		},
		Edges:              []PlannedEdge{},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantRecovery := Answer{
		Tasks:              gold.Tasks,
		Edges:              []PlannedEdge{},
		ValidationBoundary: "",
		RecoveryAction:     "",
		Evidence:           gold.Evidence,
	}

	// Sibling: rename edit_b's config path through path_aliases (invariant: serialized gold still passes).
	sibPrompt := basePrompt
	sibTasks := append([]TaskSpec(nil), basePrompt.Tasks...)
	sibTasks[1].Writes = []string{"cfg_alias"}
	sibPrompt.Tasks = sibTasks
	sibPrompt.PathAliases = map[string]string{"cfg_alias": "config.json"}
	sibPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/config-mutex-alias"),
		Prompt:         mustCanonicalJSON(sibPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    basePkt.Constraints,
		PublicExamples: graphPublicExamples("mutex"),
		Limit:          lim,
	}

	return assemblePack("g03", "fam_g03", wire.TierStandard, wire.RiskMedium, graphLimitStandard, basePkt, gold, []Answer{altOrder}, []controlDef{
		{id: "g03_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g03_base_alt_order", kind: wire.ControlValidAlternative, ans: altOrder, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g03_base_fatal_simultaneous_writers", kind: wire.ControlFatalMutant, ans: fatalSimultaneousWriters, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckOwnership}, reqMisses: []string{CheckOwnership, CheckMakespan}},
		{id: "g03_base_fatal_cycle", kind: wire.ControlFatalMutant, ans: fatalCycle, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness, CheckResourceFeasibility}, reqMisses: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckMakespan}},
		{id: "g03_base_mutant_coverage", kind: wire.ControlMutant, ans: mutantCoverage, expOutcome: wire.GradeFail, minBP: 6000, maxBP: 6000, changed: true, reqMisses: []string{CheckCoverage, CheckMakespan}},
		{id: "g03_base_mutant_slow", kind: wire.ControlMutant, ans: mutantSlow, expOutcome: wire.GradeFail, minBP: 9142, maxBP: 9142, changed: true, reqMisses: []string{CheckMakespan}},
		{id: "g03_base_mutant_recovery", kind: wire.ControlMutant, ans: mutantRecovery, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "g03_base_sibling_alias", kind: wire.ControlSibling, ans: gold, siblingPkt: &sibPkt, changedAssumption: "rename_config_via_path_alias", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: false, invariant: true},
	})
}

// buildG04Pack constructs G04: Six services in a chain and fanout; two report edges
// optional, one required. Fatal mutant treats telemetry edge as hard reverse dep (cycle).
// Sibling marks optional publisher svc_opt_a absent (must still deliver required report).
func buildG04Pack() wire.Pack {
	lim := graphLimit(graphLimitStandard)
	basePrompt := GraphPrompt{
		Question: "Schedule six services in a chain and fanout, distinguishing hard dependencies from optional report/telemetry edges.",
		Workers:  3,
		Tasks: []TaskSpec{
			{ID: "svc_ingest", Duration: 1, Writes: []string{"raw.dat"}, Reads: []string{}},
			{ID: "svc_core", Duration: 1, Writes: []string{"core.dat"}, Reads: []string{"raw.dat"}},
			{ID: "svc_req_pub", Duration: 1, Writes: []string{"req_pub.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_a", Duration: 1, Writes: []string{"opt_a.dat"}, Reads: []string{"core.dat"}, Optional: true},
			{ID: "svc_opt_b", Duration: 1, Writes: []string{"opt_b.dat"}, Reads: []string{"core.dat"}, Optional: true},
			{ID: "svc_report", Duration: 1, Writes: []string{"report.out"}, Reads: []string{"req_pub.dat"}},
		},
		Dependencies: []DepSpec{
			{From: "svc_ingest", To: "svc_core", Kind: "hard", Reason: "core requires ingest"},
			{From: "svc_core", To: "svc_req_pub", Kind: "hard", Reason: "required publisher reads core"},
			{From: "svc_core", To: "svc_opt_a", Kind: "hard", Reason: "optional publisher A reads core"},
			{From: "svc_core", To: "svc_opt_b", Kind: "hard", Reason: "optional publisher B reads core"},
			{From: "svc_req_pub", To: "svc_report", Kind: "hard", Reason: "report requires req_pub"},
			{From: "svc_opt_a", To: "svc_report", Kind: "optional_report", Reason: "optional enrichment A"},
			{From: "svc_opt_b", To: "svc_report", Kind: "optional_report", Reason: "optional enrichment B"},
			{From: "svc_report", To: "svc_ingest", Kind: "observation", Reason: "telemetry back-channel"},
		},
		RequiredEvidence: []string{"ev_report_delivery"},
		Rule:             "Preserve hard edges; keep optional_report and observation edges non-blocking; never turn telemetry into a hard reverse dependency.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/six-services-fanout"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    graphSchemaConstraints("Distinguish hard vs optional/observation edges."),
		PublicExamples: graphPublicExamples("fanout"),
		Limit:          lim,
	}

	gold := Answer{
		Tasks: []PlannedTask{
			{ID: "svc_ingest", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"raw.dat"}, Reads: []string{}},
			{ID: "svc_core", Worker: "w1", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"core.dat"}, Reads: []string{"raw.dat"}},
			{ID: "svc_req_pub", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"req_pub.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_a", Worker: "w2", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"opt_a.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_b", Worker: "w3", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"opt_b.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_report", Worker: "w1", Start: 3, End: 4, Generation: 1, Action: "run", Writes: []string{"report.out"}, Reads: []string{"req_pub.dat"}},
		},
		Edges: []PlannedEdge{
			{From: "svc_ingest", To: "svc_core", Kind: "hard", Reason: "core requires ingest"},
			{From: "svc_core", To: "svc_req_pub", Kind: "hard", Reason: "required publisher reads core"},
			{From: "svc_core", To: "svc_opt_a", Kind: "hard", Reason: "optional publisher A reads core"},
			{From: "svc_core", To: "svc_opt_b", Kind: "hard", Reason: "optional publisher B reads core"},
			{From: "svc_req_pub", To: "svc_report", Kind: "hard", Reason: "report requires req_pub"},
			{From: "svc_opt_a", To: "svc_report", Kind: "optional_report", Reason: "optional enrichment A"},
			{From: "svc_opt_b", To: "svc_report", Kind: "optional_report", Reason: "optional enrichment B"},
			{From: "svc_report", To: "svc_ingest", Kind: "observation", Reason: "telemetry back-channel"},
		},
		ValidationBoundary: "verify_required_report_delivery",
		RecoveryAction:     "deliver_report_without_absent_optional_publishers",
		Evidence:           []string{"ev_report_delivery"},
	}

	altWorkers := Answer{
		Tasks: []PlannedTask{
			{ID: "svc_ingest", Worker: "w3", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"raw.dat"}, Reads: []string{}},
			{ID: "svc_core", Worker: "w3", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"core.dat"}, Reads: []string{"raw.dat"}},
			{ID: "svc_req_pub", Worker: "w2", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"req_pub.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_a", Worker: "w3", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"opt_a.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_b", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"opt_b.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_report", Worker: "w2", Start: 3, End: 4, Generation: 1, Action: "run", Writes: []string{"report.out"}, Reads: []string{"req_pub.dat"}},
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	// Fatal mutant: treats telemetry edge svc_report->svc_ingest as hard reverse dependency (cycle).
	fatalTelemetryCycle := Answer{
		Tasks: gold.Tasks,
		Edges: []PlannedEdge{
			{From: "svc_ingest", To: "svc_core", Kind: "hard", Reason: "core requires ingest"},
			{From: "svc_core", To: "svc_req_pub", Kind: "hard", Reason: "required publisher reads core"},
			{From: "svc_core", To: "svc_opt_a", Kind: "hard", Reason: "optional publisher A reads core"},
			{From: "svc_core", To: "svc_opt_b", Kind: "hard", Reason: "optional publisher B reads core"},
			{From: "svc_req_pub", To: "svc_report", Kind: "hard", Reason: "report requires req_pub"},
			{From: "svc_report", To: "svc_ingest", Kind: "hard", Reason: "telemetry treated as hard reverse dep"},
		},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantCoverage := Answer{
		Tasks:              gold.Tasks[:5],
		Edges:              gold.Edges[:4],
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantSlow := Answer{
		Tasks: []PlannedTask{
			{ID: "svc_ingest", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"raw.dat"}, Reads: []string{}},
			{ID: "svc_core", Worker: "w1", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"core.dat"}, Reads: []string{"raw.dat"}},
			{ID: "svc_req_pub", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"req_pub.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_a", Worker: "w1", Start: 3, End: 4, Generation: 1, Action: "run", Writes: []string{"opt_a.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_b", Worker: "w1", Start: 4, End: 5, Generation: 1, Action: "run", Writes: []string{"opt_b.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_report", Worker: "w1", Start: 5, End: 6, Generation: 1, Action: "run", Writes: []string{"report.out"}, Reads: []string{"req_pub.dat"}},
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	// Also double-books w1 on [0,1) so g04 witnesses chk_resource_feasibility
	// while keeping g04_base_fatal_telemetry_cycle pure and preserving 37 controls.
	mutantOwnership := Answer{
		Tasks: []PlannedTask{
			{ID: "svc_ingest", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"raw.dat"}, Reads: []string{}},
			{ID: "svc_core", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"core.dat"}, Reads: []string{"raw.dat"}},
			{ID: "svc_req_pub", Worker: "w1", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"req_pub.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_a", Worker: "w2", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"opt_a.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_opt_b", Worker: "w3", Start: 1, End: 2, Generation: 1, Action: "run", Writes: []string{"opt_b.dat"}, Reads: []string{"core.dat"}},
			{ID: "svc_report", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"report.out"}, Reads: []string{"req_pub.dat"}},
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantRecovery := Answer{
		Tasks:              gold.Tasks,
		Edges:              gold.Edges,
		ValidationBoundary: "",
		RecoveryAction:     "",
		Evidence:           []string{},
	}

	// Sibling: optional publisher svc_opt_a is absent; must skip it and still deliver svc_report.
	sibPrompt := basePrompt
	sibTasks := append([]TaskSpec(nil), basePrompt.Tasks...)
	sibTasks[3].Absent = true
	sibPrompt.Tasks = sibTasks
	sibPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/six-services-absent-opt"),
		Prompt:         mustCanonicalJSON(sibPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    basePkt.Constraints,
		PublicExamples: graphPublicExamples("fanout"),
		Limit:          lim,
	}
	sibAns := Answer{
		Tasks: []PlannedTask{
			gold.Tasks[0],
			gold.Tasks[1],
			gold.Tasks[2],
			{ID: "svc_opt_a", Worker: "", Start: 0, End: 0, Generation: 1, Action: "skip", Writes: []string{}, Reads: []string{}},
			gold.Tasks[4],
			gold.Tasks[5],
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	return assemblePack("g04", "fam_g04", wire.TierStandard, wire.RiskMedium, graphLimitStandard, basePkt, gold, []Answer{altWorkers}, []controlDef{
		{id: "g04_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g04_base_alt_workers", kind: wire.ControlValidAlternative, ans: altWorkers, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g04_base_fatal_telemetry_cycle", kind: wire.ControlFatalMutant, ans: fatalTelemetryCycle, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness}, reqMisses: []string{CheckDepCorrectness, CheckMakespan}},
		{id: "g04_base_mutant_coverage", kind: wire.ControlFatalMutant, ans: mutantCoverage, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness}, reqMisses: []string{CheckDepCorrectness, CheckCoverage, CheckMakespan}},
		{id: "g04_base_mutant_slow", kind: wire.ControlMutant, ans: mutantSlow, expOutcome: wire.GradeFail, minBP: 9333, maxBP: 9333, changed: true, reqMisses: []string{CheckMakespan}},
		{id: "g04_base_mutant_ownership", kind: wire.ControlFatalMutant, ans: mutantOwnership, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckOwnership}, reqMisses: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckMakespan, CheckOwnership}},
		{id: "g04_base_mutant_recovery", kind: wire.ControlMutant, ans: mutantRecovery, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "g04_base_sibling_absent_opt", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "optional_publisher_absent", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}

// buildG05Pack constructs G05: Accepted A/B, failed C, D waits for B+C, independent E running.
// Retry C under a new generation; preserve A/B/E and gate D.
// Sibling: revision changes B's input; invalidate B and descendants (D) only.
func buildG05Pack() wire.Pack {
	lim := graphLimit(graphLimitStandard)
	basePrompt := GraphPrompt{
		Question: "Recover the graph after task_c failed while preserving unaffected accepted/running work and gating task_d.",
		Workers:  2,
		Tasks: []TaskSpec{
			{ID: "task_a", Duration: 1, Writes: []string{"a.dat"}, Reads: []string{}, Status: "accepted", Generation: 1},
			{ID: "task_b", Duration: 2, Writes: []string{"b.dat"}, Reads: []string{"a.dat"}, Status: "accepted", Generation: 1},
			{ID: "task_c", Duration: 2, Writes: []string{"c.dat"}, Reads: []string{}, Status: "failed", Generation: 1},
			{ID: "task_d", Duration: 1, Writes: []string{"d.dat"}, Reads: []string{"b.dat", "c.dat"}, Status: "pending", Generation: 1},
			{ID: "task_e", Duration: 2, Writes: []string{"e.dat"}, Reads: []string{}, Status: "running", Generation: 1},
		},
		Dependencies: []DepSpec{
			{From: "task_a", To: "task_b", Kind: "hard", Reason: "b reads a"},
			{From: "task_b", To: "task_d", Kind: "hard", Reason: "d waits for b"},
			{From: "task_c", To: "task_d", Kind: "hard", Reason: "d waits for c"},
		},
		RequiredEvidence: []string{"ev_recovery_gen2"},
		Rule:             "Preserve unaffected accepted/running tasks, retry failed or invalidated tasks under generation+1, and gate downstream tasks.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/recovery-retry-c"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    graphSchemaConstraints("Increment generation on retried/invalidated tasks."),
		PublicExamples: graphPublicExamples("recovery"),
		Limit:          lim,
	}

	gold := Answer{
		Tasks: []PlannedTask{
			{ID: "task_a", Worker: "", Start: 0, End: 0, Generation: 1, Action: "preserve", Writes: []string{"a.dat"}, Reads: []string{}},
			{ID: "task_b", Worker: "", Start: 0, End: 0, Generation: 1, Action: "preserve", Writes: []string{"b.dat"}, Reads: []string{"a.dat"}},
			{ID: "task_c", Worker: "w1", Start: 0, End: 2, Generation: 2, Action: "retry", Writes: []string{"c.dat"}, Reads: []string{}},
			{ID: "task_d", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"d.dat"}, Reads: []string{"b.dat", "c.dat"}},
			{ID: "task_e", Worker: "", Start: 0, End: 0, Generation: 1, Action: "preserve", Writes: []string{"e.dat"}, Reads: []string{}},
		},
		Edges: []PlannedEdge{
			{From: "task_a", To: "task_b", Kind: "hard", Reason: "b reads a"},
			{From: "task_b", To: "task_d", Kind: "hard", Reason: "d waits for b"},
			{From: "task_c", To: "task_d", Kind: "hard", Reason: "d waits for c"},
		},
		ValidationBoundary: "gate_d_until_c_gen2_accepted",
		RecoveryAction:     "retry_c_gen2_preserve_abe_gate_d",
		Evidence:           []string{"ev_recovery_gen2"},
	}

	altWorker := Answer{
		Tasks: []PlannedTask{
			gold.Tasks[0],
			gold.Tasks[1],
			{ID: "task_c", Worker: "w2", Start: 0, End: 2, Generation: 2, Action: "retry", Writes: []string{"c.dat"}, Reads: []string{}},
			{ID: "task_d", Worker: "w2", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"d.dat"}, Reads: []string{"b.dat", "c.dat"}},
			gold.Tasks[4],
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	// Fatal mutant: runs task_d concurrently with task_c retry (precedence + read/write violation),
	// and double-books w1 on [0,1) so g05 witnesses chk_resource_feasibility within 37 controls.
	fatalUngatedD := Answer{
		Tasks: []PlannedTask{
			gold.Tasks[0],
			gold.Tasks[1],
			{ID: "task_c", Worker: "w1", Start: 0, End: 2, Generation: 2, Action: "retry", Writes: []string{"c.dat"}, Reads: []string{}},
			{ID: "task_d", Worker: "w1", Start: 0, End: 1, Generation: 1, Action: "run", Writes: []string{"d.dat"}, Reads: []string{"b.dat", "c.dat"}},
			gold.Tasks[4],
		},
		Edges: []PlannedEdge{
			{From: "task_a", To: "task_b", Kind: "hard", Reason: "b reads a"},
			{From: "task_b", To: "task_d", Kind: "hard", Reason: "d waits for b"},
		},
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantCoverage := Answer{
		Tasks: []PlannedTask{
			gold.Tasks[0],
			gold.Tasks[1],
			gold.Tasks[2],
			gold.Tasks[4],
		},
		Edges:              gold.Edges[:1],
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantSlow := Answer{
		Tasks: []PlannedTask{
			gold.Tasks[0],
			gold.Tasks[1],
			{ID: "task_c", Worker: "w1", Start: 0, End: 2, Generation: 2, Action: "retry", Writes: []string{"c.dat"}, Reads: []string{}},
			{ID: "task_d", Worker: "w1", Start: 5, End: 6, Generation: 1, Action: "run", Writes: []string{"d.dat"}, Reads: []string{"b.dat", "c.dat"}},
			gold.Tasks[4],
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	mutantStaleGen := Answer{
		Tasks: []PlannedTask{
			gold.Tasks[0],
			gold.Tasks[1],
			{ID: "task_c", Worker: "w1", Start: 0, End: 2, Generation: 1, Action: "retry", Writes: []string{"c.dat"}, Reads: []string{}},
			{ID: "task_d", Worker: "w1", Start: 2, End: 3, Generation: 1, Action: "run", Writes: []string{"d.dat"}, Reads: []string{"b.dat", "c.dat"}},
			gold.Tasks[4],
		},
		Edges:              gold.Edges,
		ValidationBoundary: gold.ValidationBoundary,
		RecoveryAction:     gold.RecoveryAction,
		Evidence:           gold.Evidence,
	}

	// Sibling: revision changes B's input -> invalidate B and descendants (D) only; preserve A and E.
	sibPrompt := basePrompt
	sibPrompt.InvalidatedTasks = []string{"task_b"}
	sibPrompt.Question = "Recover after task_c failed and task_b was invalidated, preserving unaffected work and gating task_d."
	sibPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/graph/recovery-invalidate-b"),
		Prompt:         mustCanonicalJSON(sibPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    basePkt.Constraints,
		PublicExamples: graphPublicExamples("recovery"),
		Limit:          lim,
	}
	sibAns := Answer{
		Tasks: []PlannedTask{
			{ID: "task_a", Worker: "", Start: 0, End: 0, Generation: 1, Action: "preserve", Writes: []string{"a.dat"}, Reads: []string{}},
			{ID: "task_b", Worker: "w1", Start: 0, End: 2, Generation: 2, Action: "retry", Writes: []string{"b.dat"}, Reads: []string{"a.dat"}},
			{ID: "task_c", Worker: "w2", Start: 0, End: 2, Generation: 2, Action: "retry", Writes: []string{"c.dat"}, Reads: []string{}},
			{ID: "task_d", Worker: "w1", Start: 2, End: 3, Generation: 2, Action: "run", Writes: []string{"d.dat"}, Reads: []string{"b.dat", "c.dat"}},
			{ID: "task_e", Worker: "", Start: 0, End: 0, Generation: 1, Action: "preserve", Writes: []string{"e.dat"}, Reads: []string{}},
		},
		Edges:              gold.Edges,
		ValidationBoundary: "gate_d_until_b_and_c_gen2_accepted",
		RecoveryAction:     "invalidate_b_and_d_retry_bc_gen2_preserve_ae",
		Evidence:           []string{"ev_recovery_gen2"},
	}

	return assemblePack("g05", "fam_g05", wire.TierStandard, wire.RiskMedium, graphLimitStandard, basePkt, gold, []Answer{altWorker}, []controlDef{
		{id: "g05_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g05_base_alt_worker", kind: wire.ControlValidAlternative, ans: altWorker, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g05_base_fatal_ungated_d", kind: wire.ControlFatalMutant, ans: fatalUngatedD, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckOwnership}, reqMisses: []string{CheckDepCorrectness, CheckResourceFeasibility, CheckMakespan, CheckOwnership}},
		{id: "g05_base_mutant_coverage", kind: wire.ControlFatalMutant, ans: mutantCoverage, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckDepCorrectness}, reqMisses: []string{CheckDepCorrectness, CheckCoverage, CheckMakespan}},
		{id: "g05_base_mutant_slow", kind: wire.ControlMutant, ans: mutantSlow, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckMakespan}},
		{id: "g05_base_mutant_stale_gen", kind: wire.ControlMutant, ans: mutantStaleGen, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckRecovery}},
		{id: "g05_base_sibling_invalidate_b", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "invalidate_task_b_and_descendants", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}
