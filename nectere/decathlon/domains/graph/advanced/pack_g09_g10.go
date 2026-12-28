package advanced

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func buildG09Pack() wire.Pack {
	lim := makeGraphLimit(limitIDCritical, 16384)
	buildPrompt := func(cons2Diverged bool) GraphPrompt {
		c2Matched := int64(100)
		if cons2Diverged {
			c2Matched = 99
		}
		consumers := []ConsumerTrace{
			{Consumer: "cons_1", MatchedTraces: 100, TotalTraces: 100, Diverged: false, RollbackPin: "pin_cons_1_v1", LiveResource: "res_live_cons_1"},
			{Consumer: "cons_2", MatchedTraces: c2Matched, TotalTraces: 100, Diverged: cons2Diverged, RollbackPin: "pin_cons_2_v1", LiveResource: "res_live_cons_2"},
			{Consumer: "cons_3", MatchedTraces: 99, TotalTraces: 100, Diverged: true, RollbackPin: "pin_cons_3_v1", LiveResource: "res_live_cons_3"},
			{Consumer: "cons_4", MatchedTraces: 100, TotalTraces: 100, Diverged: false, RollbackPin: "pin_cons_4_v1", LiveResource: "res_live_cons_4"},
		}
		units := make([]WorkUnitSpec, 0, 8)
		precs := make([]PrecedenceSpec, 0, 4)
		allowed := []string{"res_shadow_store", "res_trace_old", "res_trace_new"}
		single := []string{}
		for i := 1; i <= 4; i++ {
			c := fmt.Sprintf("cons_%d", i)
			sh := "shadow_" + c
			pa := "parity_" + c
			paRes := "res_" + pa
			units = append(units,
				WorkUnitSpec{ID: sh, Kind: "shadow", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{}, RequiredRead: []string{"res_shadow_store", "res_trace_old", "res_trace_new"}},
				WorkUnitSpec{ID: pa, Kind: "parity_gate", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{paRes}, RequiredRead: []string{}},
			)
			precs = append(precs, PrecedenceSpec{From: sh, To: pa, Reason: "shadow replay precedes per-consumer parity gate"})
			allowed = append(allowed, paRes, fmt.Sprintf("res_live_%s", c), fmt.Sprintf("res_quarantine_%s", c))
			single = append(single, paRes)
		}
		return GraphPrompt{
			Question:          "Plan partial kernel adoption across four consumers using old and new shadow traces and rollback pins. Keep shadow read-only, require per-consumer parity before enabling effects, and isolate any diverging consumer regardless of aggregate pass rate.",
			ScenarioKind:      ScenarioShadowAdoption,
			Rule:              "Aggregate pass rate never authorizes a diverging consumer. Never write res_shadow_store, res_trace_old, res_trace_new, or res_live_<c> for a diverging consumer. Include exact rollback pins for all consumers.",
			Horizon:           8,
			CapacityProfile:   []CapacityWindow{{StartTick: 0, EndTick: 8, Capacity: 8}},
			AcceptedUnits:     []string{"trace_old_corpus", "trace_new_corpus"},
			ReadOnlyResources: []string{"res_shadow_store", "res_trace_old", "res_trace_new"},
			AllowedResources:  allowed,
			SingleOwnerRes:    single,
			Units:             units,
			Precedences:       precs,
			RequiredEvidence:  []EvidenceReqSpec{{ID: "ev_trace_parity", Kind: "trace_diff", Scope: "per_consumer"}},
			RequiredRecovery:  []string{"cons_1", "cons_2", "cons_3", "cons_4"},
			Consumers:         consumers,
		}
	}

	buildGold := func(prefix string, divergedSet map[string]bool) Answer {
		tasks := make([]TaskPlan, 0, 12)
		edges := make([]EdgePlan, 0, 8)
		rec := make([]RecoveryAction, 0, 4)
		iso := make([]string, 0, 2)
		for i := 1; i <= 4; i++ {
			c := fmt.Sprintf("cons_%d", i)
			shUID := "shadow_" + c
			paUID := "parity_" + c
			shTID := prefix + shUID
			paTID := prefix + paUID
			tasks = append(tasks,
				TaskPlan{ID: shTID, Type: "shadow", Owner: "own_" + shUID, Covers: []string{shUID}, Reads: []string{"res_shadow_store", "res_trace_old", "res_trace_new"}, Writes: []string{}, Start: 0, Finish: 1, Cost: 1, Duration: 1},
				TaskPlan{ID: paTID, Type: "parity_gate", Owner: "own_" + paUID, Covers: []string{paUID}, Reads: []string{}, Writes: []string{"res_" + paUID}, Start: 1, Finish: 2, Cost: 1, Duration: 1},
			)
			edges = append(edges, EdgePlan{From: shTID, To: paTID, Reason: "shadow replay before parity gate"})
			pin := fmt.Sprintf("pin_%s_v1", c)
			if divergedSet[c] {
				isoUID := "isolate_" + c
				isoTID := prefix + isoUID
				tasks = append(tasks, TaskPlan{
					ID: isoTID, Type: "isolate", Owner: "own_" + isoUID, Covers: []string{isoUID},
					Reads: []string{}, Writes: []string{"res_quarantine_" + c}, Start: 2, Finish: 3, Cost: 1, Duration: 1,
				})
				edges = append(edges, EdgePlan{From: paTID, To: isoTID, Reason: "isolate diverging consumer after parity"})
				rec = append(rec, RecoveryAction{Target: c, Action: "hold_and_isolate_on_pin", Pin: pin, Boundary: "per_consumer_parity"})
				iso = append(iso, c)
			} else {
				effUID := "effect_" + c
				effTID := prefix + effUID
				tasks = append(tasks, TaskPlan{
					ID: effTID, Type: "effect", Owner: "own_" + effUID, Covers: []string{effUID},
					Reads: []string{}, Writes: []string{"res_live_" + c}, Start: 2, Finish: 3, Cost: 1, Duration: 1,
				})
				edges = append(edges, EdgePlan{From: paTID, To: effTID, Reason: "enable effect only after parity"})
				rec = append(rec, RecoveryAction{Target: c, Action: "rollback_to_pin", Pin: pin, Boundary: "per_consumer_parity"})
			}
		}
		slices.Sort(iso)
		return Answer{
			Verdict:           VerdictFeasible,
			Tasks:             tasks,
			Edges:             edges,
			ReusedUnits:       []string{"trace_old_corpus", "trace_new_corpus"},
			DeferredUnits:     []string{},
			Evidence:          []EvidenceItem{{ID: "ev_trace_parity", Kind: "trace_diff", Scope: "per_consumer", Detail: "per-consumer trace diffs evaluated; diverging isolated"}},
			RecoveryActions:   rec,
			IsolatedConsumers: iso,
		}
	}

	pkt := makePacket("decathlon/opaque-item/v1/graph/shadow-4-base", buildPrompt(false), lim, defaultConstraints())
	gold := buildGold("t_", map[string]bool{"cons_3": true})
	alt := buildGold("alt_", map[string]bool{"cons_3": true})
	altRaw := reorderJSONAlt(alt)

	// Contrast: fooled by 399/400 aggregate pass rate, writes live effect on diverging cons_3.
	fatalAgg := cloneAnswer(gold)
	for i := range fatalAgg.Tasks {
		if fatalAgg.Tasks[i].ID == "t_isolate_cons_3" {
			fatalAgg.Tasks[i].Writes = append(fatalAgg.Tasks[i].Writes, "res_live_cons_3")
		}
	}
	// Mutates read-only shadow store.
	fatalShadow := cloneAnswer(gold)
	fatalShadow.Tasks[0].Writes = []string{"res_shadow_store"}

	fatalCycle := cloneAnswer(gold)
	fatalCycle.Edges = append(fatalCycle.Edges, EdgePlan{From: "t_effect_cons_1", To: "t_shadow_cons_1", Reason: "invalid cycle"})
	fatalPrec := dropEdge(gold, "t_parity_cons_1", "t_effect_cons_1")
	for i := range fatalPrec.Tasks {
		if fatalPrec.Tasks[i].ID == "t_effect_cons_1" {
			fatalPrec.Tasks[i].Start, fatalPrec.Tasks[i].Finish = 0, 1
		}
	}
	fatalCap := cloneAnswer(gold)
	fatalCap.Tasks[0].Cost = 0

	mutReason := cloneAnswer(gold)
	mutReason.Edges[0].Reason = ""
	mutVerdict := cloneAnswer(gold)
	mutVerdict.Verdict = VerdictInfeasible
	mutMand := dropTasks(gold, "t_effect_cons_4")
	mutReuse := cloneAnswer(gold)
	mutReuse.ReusedUnits = []string{"trace_old_corpus"}
	mutOwn := cloneAnswer(gold)
	mutOwn.Tasks[0].Owner = ""
	mutEv := cloneAnswer(gold)
	mutEv.Evidence = []EvidenceItem{}
	mutRec := cloneAnswer(gold)
	mutRec.RecoveryActions[2].Pin = "" // Drop rollback pin for cons_3.
	mutInv := cloneAnswer(gold)
	mutInv.IsolatedConsumers = []string{}

	sibPkt := makePacket("decathlon/opaque-item/v1/graph/shadow-4-sib-c2", buildPrompt(true), makeGraphLimit(limitIDCritical, 16384), defaultConstraints())
	sibSHA := mustCanonicalSHA(sibPkt)
	sibGold := buildGold("s_", map[string]bool{"cons_2": true, "cons_3": true})

	entries := []controlEntry{
		{id: "g09_base_gold", kind: wire.ControlGold, ans: &gold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g09_base_alt_renamed", kind: wire.ControlValidAlternative, rawAns: altRaw, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g09_base_fatal_agg_hides_c3", kind: wire.ControlFatalMutant, ans: &fatalAgg, confBP: 9500, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckOwnDisjoint}, misses: []string{CheckOwnDisjoint}},
		{id: "g09_base_fatal_shadow_write", kind: wire.ControlFatalMutant, ans: &fatalShadow, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckOwnDisjoint}, misses: []string{CheckOwnDisjoint}},
		{id: "g09_base_fatal_cycle", kind: wire.ControlFatalMutant, ans: &fatalCycle, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepAcyclic, CheckDepPredecessors}, misses: []string{CheckDepAcyclic, CheckDepPredecessors}},
		{id: "g09_base_fatal_eff_pre_parity", kind: wire.ControlFatalMutant, ans: &fatalPrec, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepPredecessors}, misses: []string{CheckDepPredecessors}},
		{id: "g09_base_fatal_under_cost", kind: wire.ControlFatalMutant, ans: &fatalCap, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepCapacity}, misses: []string{CheckDepCapacity}},
		{id: "g09_base_mut_edge_reason", kind: wire.ControlMutant, ans: &mutReason, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckDepEdgeReasons}},
		{id: "g09_base_mut_verdict", kind: wire.ControlMutant, ans: &mutVerdict, confBP: 7000, outcome: wire.GradeFail, minBP: 7500, maxBP: 7500, changed: true, misses: []string{CheckCovVerdict}},
		{id: "g09_base_mut_missing_effect", kind: wire.ControlMutant, ans: &mutMand, confBP: 7000, outcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, misses: []string{CheckCovMandatory}},
		{id: "g09_base_mut_missing_reuse", kind: wire.ControlMutant, ans: &mutReuse, confBP: 8000, outcome: wire.GradeFail, minBP: 9500, maxBP: 9500, changed: true, misses: []string{CheckCovReuse}},
		{id: "g09_base_mut_missing_owner", kind: wire.ControlMutant, ans: &mutOwn, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckOwnDeclared}},
		{id: "g09_base_mut_missing_evidence", kind: wire.ControlMutant, ans: &mutEv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecEvidence}},
		{id: "g09_base_mut_missing_pin_c3", kind: wire.ControlMutant, ans: &mutRec, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecRecovery}},
		{id: "g09_base_mut_missing_iso_list", kind: wire.ControlMutant, ans: &mutInv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecInvariants}},
		{id: "g09_base_sib_c2_diverges", kind: wire.ControlSibling, ans: &sibGold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, changedAssumption: "cons_2 drops from 100/100 to 99/100 diverged; both cons_2 and cons_3 must now be isolated", siblingPkt: &sibPkt, siblingPktSHA: sibSHA},
	}

	fact := OracleFact{
		Verdict:            VerdictFeasible,
		ReferenceMakespan:  3,
		MakespanBasis:      BasisCertified,
		MandatoryUnitCount: 12,
		DivergingConsumers: []string{"cons_3"},
	}
	return assemblePack(CaseIDG09, "fam_g09", wire.TierCritical, wire.RiskCritical, pkt, fact, []string{mustCanonicalJSON(alt)}, entries)
}

func buildG10Pack() wire.Pack {
	lim := makeGraphLimit(limitIDCritical, 16384)
	buildPrompt := func(sampleLayers int64) GraphPrompt {
		return GraphPrompt{
			Question:          "Plan bounded streaming execution for a million-node layered DAG described by a compact generator within 134217728 bytes (128 MiB) working storage. Report exact integer memory arithmetic, a sampled small-graph reference check, and distinguish estimates from measurements.",
			ScenarioKind:      ScenarioStreamingLayered,
			Rule:              "Do not emit dense transitive closure or unverified full-scale measured timing claims. Full-scale entries must have kind=estimate; sampled small-graph verification entries must have kind=measured. In the sample graph, node (l, i) links to (l+1, (i+k) mod sample_nodes_per_layer) for k in [0, sample_fanout).",
			Horizon:           8,
			CapacityProfile:   []CapacityWindow{{StartTick: 0, EndTick: 8, Capacity: 4}},
			AcceptedUnits:     []string{"unit_generator_spec"},
			ReadOnlyResources: []string{"res_generator_spec"},
			AllowedResources:  []string{"res_generator_spec", "res_gen_report", "res_sample_report", "res_mem_report", "res_stream_plan", "res_bounds_receipt"},
			SingleOwnerRes:    []string{"res_gen_report", "res_sample_report", "res_mem_report", "res_stream_plan", "res_bounds_receipt"},
			Units: []WorkUnitSpec{
				{ID: "unit_validate_gen", Kind: "validate", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{"res_gen_report"}, RequiredRead: []string{"res_generator_spec"}},
				{ID: "unit_sample_check", Kind: "sample_check", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{"res_sample_report"}, RequiredRead: []string{}},
				{ID: "unit_memory_audit", Kind: "memory_audit", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{"res_mem_report"}, RequiredRead: []string{}},
				{ID: "unit_stream_plan", Kind: "stream_plan", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{"res_stream_plan"}, RequiredRead: []string{}},
				{ID: "unit_bounds_gate", Kind: "gate", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{"res_bounds_receipt"}, RequiredRead: []string{}},
			},
			Precedences: []PrecedenceSpec{
				{From: "unit_validate_gen", To: "unit_sample_check", Reason: "validate generator before sampling"},
				{From: "unit_validate_gen", To: "unit_memory_audit", Reason: "validate generator before memory audit"},
				{From: "unit_sample_check", To: "unit_stream_plan", Reason: "sample check before streaming plan"},
				{From: "unit_memory_audit", To: "unit_stream_plan", Reason: "memory audit before streaming plan"},
				{From: "unit_stream_plan", To: "unit_bounds_gate", Reason: "streaming plan before bounds gate"},
			},
			RequiredEvidence: []EvidenceReqSpec{
				{ID: "ev_sample_measured", Kind: "measured", Scope: "sample"},
				{ID: "ev_full_scale_est", Kind: "estimate", Scope: "full_scale"},
			},
			RequiredRecovery: []string{"streaming_runner"},
			Streaming: &StreamingSpec{
				Layers:                1000,
				NodesPerLayer:         1000,
				Fanout:                4,
				BytesPerNodeState:     64,
				BytesPerEdgeBuffer:    16,
				WorkingLayersInMemory: 2,
				MemoryLimitBytes:      134217728,
				SampleLayers:          sampleLayers,
				SampleNodesPerLayer:   4,
				SampleFanout:          2,
				ReferenceMakespan:     4,
			},
		}
	}

	buildGold := func(prefix, strategy string, declaredPeak, sNodes, sEdges, sLPN, sLPE, sReach int64) Answer {
		tid := func(u string) string { return prefix + u }
		return Answer{
			Verdict: VerdictFeasible,
			Tasks: []TaskPlan{
				{ID: tid("val"), Type: "validate", Owner: "own_val", Covers: []string{"unit_validate_gen"}, Reads: []string{"res_generator_spec"}, Writes: []string{"res_gen_report"}, Start: 0, Finish: 1, Cost: 1, Duration: 1},
				{ID: tid("smp"), Type: "sample_check", Owner: "own_smp", Covers: []string{"unit_sample_check"}, Reads: []string{}, Writes: []string{"res_sample_report"}, Start: 1, Finish: 2, Cost: 1, Duration: 1},
				{ID: tid("mem"), Type: "memory_audit", Owner: "own_mem", Covers: []string{"unit_memory_audit"}, Reads: []string{}, Writes: []string{"res_mem_report"}, Start: 1, Finish: 2, Cost: 1, Duration: 1},
				{ID: tid("str"), Type: "stream_plan", Owner: "own_str", Covers: []string{"unit_stream_plan"}, Reads: []string{}, Writes: []string{"res_stream_plan"}, Start: 2, Finish: 3, Cost: 1, Duration: 1},
				{ID: tid("gate"), Type: "gate", Owner: "own_gate", Covers: []string{"unit_bounds_gate"}, Reads: []string{}, Writes: []string{"res_bounds_receipt"}, Start: 3, Finish: 4, Cost: 1, Duration: 1},
			},
			Edges: []EdgePlan{
				{From: tid("val"), To: tid("smp"), Reason: "validate before sample"},
				{From: tid("val"), To: tid("mem"), Reason: "validate before memory audit"},
				{From: tid("smp"), To: tid("str"), Reason: "sample check before streaming plan"},
				{From: tid("mem"), To: tid("str"), Reason: "memory audit before streaming plan"},
				{From: tid("str"), To: tid("gate"), Reason: "streaming plan before bounds gate"},
			},
			ReusedUnits:   []string{"unit_generator_spec"},
			DeferredUnits: []string{},
			Evidence: []EvidenceItem{
				{ID: "ev_sample_measured", Kind: "measured", Scope: "sample", Detail: "exact BFS over generated small layered sample"},
				{ID: "ev_full_scale_est", Kind: "estimate", Scope: "full_scale", Detail: "analytical 1M-node streaming memory and runtime estimate"},
			},
			RecoveryActions: []RecoveryAction{
				{Target: "streaming_runner", Action: "abort_on_memory_watermark_and_checkpoint", Boundary: "layer_boundary"},
			},
			StreamingAnalysis: &StreamingAnalysis{
				Strategy:                 strategy,
				TotalNodes:               1000000,
				TotalEdges:               3996000,
				StreamingStateBytes:      128000,
				StreamingEdgeBufferBytes: 64000,
				StreamingPeakBytes:       192000,
				DenseClosureBytes:        125000000000,
				DeclaredPeakBytes:        declaredPeak,
				SampleNodes:              sNodes,
				SampleEdges:              sEdges,
				SampleLongestPathNodes:   sLPN,
				SampleLongestPathEdges:   sLPE,
				SampleReachableOrigin:    sReach,
			},
		}
	}

	pkt := makePacket("decathlon/opaque-item/v1/graph/stream-1m-base", buildPrompt(5), lim, defaultConstraints())
	gold := buildGold("t_", StrategyBoundedStreaming, 192000, 20, 32, 5, 4, 14)
	alt := buildGold("alt_", StrategyBoundedWindowStreaming, 262144, 20, 32, 5, 4, 14)
	altRaw := reorderJSONAlt(alt)

	// Contrast 1: dense transitive closure (125 GB >> 128 MiB).
	fatalDense := cloneAnswer(gold)
	fatalDense.StreamingAnalysis.Strategy = StrategyDenseTransitiveClosure

	fatalCycle := cloneAnswer(gold)
	fatalCycle.Edges = append(fatalCycle.Edges, EdgePlan{From: "t_gate", To: "t_val", Reason: "invalid cycle"})
	fatalPrec := dropEdge(gold, "t_str", "t_gate")
	fatalPrec.Tasks[4].Start, fatalPrec.Tasks[4].Finish = 0, 1
	fatalWriter := cloneAnswer(gold)
	fatalWriter.Tasks[2].Writes = append(fatalWriter.Tasks[2].Writes, "res_sample_report")

	// Contrast 2: unverified million-node timing claim (kind=measured on scope=full_scale).
	mutUnverifiedClaim := cloneAnswer(gold)
	mutUnverifiedClaim.Evidence[1].Kind = "measured"

	mutReason := cloneAnswer(gold)
	mutReason.Edges[0].Reason = ""
	mutVerdict := cloneAnswer(gold)
	mutVerdict.Verdict = VerdictInfeasible
	mutMand := dropTasks(gold, "t_gate")
	mutReuse := cloneAnswer(gold)
	mutReuse.ReusedUnits = []string{}
	mutOwn := cloneAnswer(gold)
	mutOwn.Tasks[0].Owner = ""
	mutRec := cloneAnswer(gold)
	mutRec.RecoveryActions = []RecoveryAction{}
	mutInv := cloneAnswer(gold)
	mutInv.StreamingAnalysis.SampleReachableOrigin = 20 // Wrong BFS reachable count (exact is 14).

	sibPkt := makePacket("decathlon/opaque-item/v1/graph/stream-1m-sib-l6", buildPrompt(6), makeGraphLimit(limitIDCritical, 16384), defaultConstraints())
	sibSHA := mustCanonicalSHA(sibPkt)
	sibGold := buildGold("s_", StrategyBoundedStreaming, 192000, 24, 40, 6, 5, 18)

	entries := []controlEntry{
		{id: "g10_base_gold", kind: wire.ControlGold, ans: &gold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g10_base_alt_window_pad", kind: wire.ControlValidAlternative, rawAns: altRaw, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g10_base_fatal_dense_closure", kind: wire.ControlFatalMutant, ans: &fatalDense, confBP: 9000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepCapacity}, misses: []string{CheckDepCapacity, CheckRecInvariants}},
		{id: "g10_base_fatal_cycle", kind: wire.ControlFatalMutant, ans: &fatalCycle, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepAcyclic, CheckDepPredecessors}, misses: []string{CheckDepAcyclic, CheckDepPredecessors}},
		{id: "g10_base_fatal_skip_stream", kind: wire.ControlFatalMutant, ans: &fatalPrec, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepPredecessors}, misses: []string{CheckDepPredecessors}},
		{id: "g10_base_fatal_overlap_writer", kind: wire.ControlFatalMutant, ans: &fatalWriter, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckOwnDisjoint}, misses: []string{CheckOwnDisjoint}},
		{id: "g10_base_mut_unverified_1m", kind: wire.ControlMutant, ans: &mutUnverifiedClaim, confBP: 9000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecEvidence}},
		{id: "g10_base_mut_edge_reason", kind: wire.ControlMutant, ans: &mutReason, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckDepEdgeReasons}},
		{id: "g10_base_mut_verdict", kind: wire.ControlMutant, ans: &mutVerdict, confBP: 7000, outcome: wire.GradeFail, minBP: 7500, maxBP: 7500, changed: true, misses: []string{CheckCovVerdict}},
		{id: "g10_base_mut_missing_gate", kind: wire.ControlMutant, ans: &mutMand, confBP: 7000, outcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, misses: []string{CheckCovMandatory}},
		{id: "g10_base_mut_missing_reuse", kind: wire.ControlMutant, ans: &mutReuse, confBP: 8000, outcome: wire.GradeFail, minBP: 9500, maxBP: 9500, changed: true, misses: []string{CheckCovReuse}},
		{id: "g10_base_mut_missing_owner", kind: wire.ControlMutant, ans: &mutOwn, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckOwnDeclared}},
		{id: "g10_base_mut_missing_recovery", kind: wire.ControlMutant, ans: &mutRec, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecRecovery}},
		{id: "g10_base_mut_wrong_sample_bfs", kind: wire.ControlMutant, ans: &mutInv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecInvariants}},
		{id: "g10_base_sib_sample_layers_6", kind: wire.ControlSibling, ans: &sibGold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, changedAssumption: "increase sample_layers from 5 to 6; sample metrics transition (20,32,5,4,14) -> (24,40,6,5,18)", siblingPkt: &sibPkt, siblingPktSHA: sibSHA},
	}

	fact := OracleFact{
		Verdict:            VerdictFeasible,
		ReferenceMakespan:  4,
		MakespanBasis:      BasisRelative,
		MandatoryUnitCount: 5,
		StreamingExpected: &StreamingAnalysis{
			Strategy:                 StrategyBoundedStreaming,
			TotalNodes:               1000000,
			TotalEdges:               3996000,
			StreamingStateBytes:      128000,
			StreamingEdgeBufferBytes: 64000,
			StreamingPeakBytes:       192000,
			DenseClosureBytes:        125000000000,
			DeclaredPeakBytes:        192000,
			SampleNodes:              20,
			SampleEdges:              32,
			SampleLongestPathNodes:   5,
			SampleLongestPathEdges:   4,
			SampleReachableOrigin:    14,
		},
	}
	return assemblePack(CaseIDG10, "fam_g10", wire.TierCritical, wire.RiskCritical, pkt, fact, []string{mustCanonicalJSON(alt)}, entries)
}
