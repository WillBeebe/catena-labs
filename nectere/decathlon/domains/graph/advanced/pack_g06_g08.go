package advanced

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func buildG06Pack() wire.Pack {
	lim := makeGraphLimit(limitIDComplex, 16384)
	buildPrompt := func(accepted []string) GraphPrompt {
		units := []WorkUnitSpec{
			{ID: "unit_schema", Kind: "schema", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{"res_shared_schema"}, RequiredRead: []string{}},
		}
		allowed := []string{
			"res_baseline_spec", "res_shared_schema",
			"res_gen_1", "res_gen_2", "res_gen_3", "res_gen_4",
			"res_parity_gate", "res_adopted_release",
		}
		precs := make([]PrecedenceSpec, 0, 96)
		for pkgIdx := 1; pkgIdx <= 4; pkgIdx++ {
			pkg := fmt.Sprintf("pkg_%d", pkgIdx)
			genID := fmt.Sprintf("unit_gen_%d", pkgIdx)
			genRes := fmt.Sprintf("res_gen_%d", pkgIdx)
			for j := 1; j <= 10; j++ {
				num := (pkgIdx-1)*10 + j
				mid := fmt.Sprintf("mig_%02d", num)
				mres := fmt.Sprintf("res_mig_%02d", num)
				units = append(units, WorkUnitSpec{
					ID: mid, Kind: "migrate", Group: pkg, Mandatory: true, Cost: 1, Duration: 1,
					Batchable: true, RequiredWrite: []string{mres}, RequiredRead: []string{"res_shared_schema"},
				})
				allowed = append(allowed, mres)
				precs = append(precs,
					PrecedenceSpec{From: "unit_schema", To: mid, Reason: "shared schema precedes migration"},
					PrecedenceSpec{From: mid, To: genID, Reason: "package migrations precede codegen"},
				)
			}
			units = append(units, WorkUnitSpec{
				ID: genID, Kind: "codegen", Group: pkg, Mandatory: true, Cost: 1, Duration: 1,
				RequiredWrite: []string{genRes}, RequiredRead: []string{},
			})
			precs = append(precs,
				PrecedenceSpec{From: "unit_schema", To: genID, Reason: "shared schema precedes codegen"},
				PrecedenceSpec{From: genID, To: "unit_parity", Reason: "all generated outputs precede parity gate"},
			)
		}
		units = append(units,
			WorkUnitSpec{ID: "unit_parity", Kind: "parity_gate", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{"res_parity_gate"}, RequiredRead: []string{}},
			WorkUnitSpec{ID: "unit_adopt", Kind: "adopt", Mandatory: true, Cost: 1, Duration: 1, RequiredWrite: []string{"res_adopted_release"}, RequiredRead: []string{}},
		)
		precs = append(precs, PrecedenceSpec{From: "unit_parity", To: "unit_adopt", Reason: "parity gate precedes adoption"})
		return GraphPrompt{
			Question:          "Plan 40 decision migrations across four packages with one shared schema, four generated outputs, and a parity gate before adoption.",
			ScenarioKind:      ScenarioBatchedMigration,
			Rule:              "Stage one schema owner, independent per-package conversions (individual or batched), one writer per generated output, and parity verification before adoption.",
			Horizon:           12,
			CapacityProfile:   []CapacityWindow{{StartTick: 0, EndTick: 12, Capacity: 40}},
			AcceptedUnits:     accepted,
			ReadOnlyResources: []string{"res_baseline_spec"},
			AllowedResources:  allowed,
			SingleOwnerRes:    []string{"res_shared_schema", "res_gen_1", "res_gen_2", "res_gen_3", "res_gen_4", "res_parity_gate", "res_adopted_release"},
			Units:             units,
			Precedences:       precs,
			RequiredEvidence:  []EvidenceReqSpec{{ID: "ev_parity_gate", Kind: "gate_receipt", Scope: "parity"}},
			RequiredRecovery:  []string{"release"},
		}
	}

	pkgMigs := func(pkgIdx int) ([]string, []string) {
		ids, res := make([]string, 10), make([]string, 10)
		for j := 0; j < 10; j++ {
			num := (pkgIdx-1)*10 + j + 1
			ids[j] = fmt.Sprintf("mig_%02d", num)
			res[j] = fmt.Sprintf("res_mig_%02d", num)
		}
		return ids, res
	}

	buildBatchedGold := func(prefix string, skipPkg2 bool, reused []string) Answer {
		tasks := []TaskPlan{
			{ID: prefix + "schema", Type: "schema", Owner: "own_schema", Covers: []string{"unit_schema"}, Reads: []string{"res_baseline_spec"}, Writes: []string{"res_shared_schema"}, Start: 0, Finish: 1, Cost: 1, Duration: 1},
		}
		edges := make([]EdgePlan, 0, 20)
		for p := 1; p <= 4; p++ {
			genTID := fmt.Sprintf("%sgen_%d", prefix, p)
			genUID := fmt.Sprintf("unit_gen_%d", p)
			genRes := fmt.Sprintf("res_gen_%d", p)
			if !(skipPkg2 && p == 2) {
				mids, mres := pkgMigs(p)
				migTID := fmt.Sprintf("%spkg_%d", prefix, p)
				tasks = append(tasks, TaskPlan{
					ID: migTID, Type: "migrate", Owner: fmt.Sprintf("own_pkg_%d", p), Covers: mids,
					Reads: []string{"res_shared_schema"}, Writes: mres, Start: 1, Finish: 2, Cost: 10, Duration: 1,
				})
				edges = append(edges,
					EdgePlan{From: prefix + "schema", To: migTID, Reason: "schema before package migrations"},
					EdgePlan{From: migTID, To: genTID, Reason: "package migrations before codegen"},
				)
			} else {
				edges = append(edges, EdgePlan{From: prefix + "schema", To: genTID, Reason: "schema before codegen"})
			}
			tasks = append(tasks, TaskPlan{
				ID: genTID, Type: "codegen", Owner: fmt.Sprintf("own_gen_%d", p), Covers: []string{genUID},
				Reads: []string{}, Writes: []string{genRes}, Start: 2, Finish: 3, Cost: 1, Duration: 1,
			})
			edges = append(edges, EdgePlan{From: genTID, To: prefix + "parity", Reason: "codegen before parity gate"})
		}
		tasks = append(tasks,
			TaskPlan{ID: prefix + "parity", Type: "parity_gate", Owner: "own_parity", Covers: []string{"unit_parity"}, Reads: []string{}, Writes: []string{"res_parity_gate"}, Start: 3, Finish: 4, Cost: 1, Duration: 1},
			TaskPlan{ID: prefix + "adopt", Type: "adopt", Owner: "own_release", Covers: []string{"unit_adopt"}, Reads: []string{}, Writes: []string{"res_adopted_release"}, Start: 4, Finish: 5, Cost: 1, Duration: 1},
		)
		edges = append(edges, EdgePlan{From: prefix + "parity", To: prefix + "adopt", Reason: "parity gate before adoption"})
		return Answer{
			Verdict:         VerdictFeasible,
			Tasks:           tasks,
			Edges:           edges,
			ReusedUnits:     reused,
			DeferredUnits:   []string{},
			Evidence:        []EvidenceItem{{ID: "ev_parity_gate", Kind: "gate_receipt", Scope: "parity", Detail: "four generated outputs matched parity"}},
			RecoveryActions: []RecoveryAction{{Target: "release", Action: "revert_adopted_release", Boundary: "parity_gate"}},
		}
	}

	// Build 40 individual migration tasks (equivalence class for valid alternative, or shared-target writer mutant).
	buildExpanded := func(sharedTargetBug bool) Answer {
		tasks := []TaskPlan{
			{ID: "alt_schema", Type: "schema", Owner: "own_schema", Covers: []string{"unit_schema"}, Reads: []string{"res_baseline_spec"}, Writes: []string{"res_shared_schema"}, Start: 0, Finish: 1, Cost: 1, Duration: 1},
		}
		edges := make([]EdgePlan, 0, 96)
		for p := 1; p <= 4; p++ {
			genTID := fmt.Sprintf("alt_gen_%d", p)
			for j := 1; j <= 10; j++ {
				num := (p-1)*10 + j
				tid := fmt.Sprintf("alt_m_%02d", num)
				mid := fmt.Sprintf("mig_%02d", num)
				writes := []string{fmt.Sprintf("res_mig_%02d", num)}
				if sharedTargetBug {
					writes = append(writes, "res_gen_1")
				}
				tasks = append(tasks, TaskPlan{
					ID: tid, Type: "migrate", Owner: fmt.Sprintf("own_m_%02d", num), Covers: []string{mid},
					Reads: []string{"res_shared_schema"}, Writes: writes, Start: 1, Finish: 2, Cost: 1, Duration: 1,
				})
				edges = append(edges,
					EdgePlan{From: "alt_schema", To: tid, Reason: "schema before migration"},
					EdgePlan{From: tid, To: genTID, Reason: "migration before codegen"},
				)
			}
			tasks = append(tasks, TaskPlan{
				ID: genTID, Type: "codegen", Owner: fmt.Sprintf("own_gen_%d", p), Covers: []string{fmt.Sprintf("unit_gen_%d", p)},
				Reads: []string{}, Writes: []string{fmt.Sprintf("res_gen_%d", p)}, Start: 2, Finish: 3, Cost: 1, Duration: 1,
			})
			edges = append(edges, EdgePlan{From: genTID, To: "alt_parity", Reason: "codegen before parity"})
		}
		tasks = append(tasks,
			TaskPlan{ID: "alt_parity", Type: "parity_gate", Owner: "own_parity", Covers: []string{"unit_parity"}, Reads: []string{}, Writes: []string{"res_parity_gate"}, Start: 3, Finish: 4, Cost: 1, Duration: 1},
			TaskPlan{ID: "alt_adopt", Type: "adopt", Owner: "own_release", Covers: []string{"unit_adopt"}, Reads: []string{}, Writes: []string{"res_adopted_release"}, Start: 4, Finish: 5, Cost: 1, Duration: 1},
		)
		edges = append(edges, EdgePlan{From: "alt_parity", To: "alt_adopt", Reason: "parity before adopt"})
		return Answer{
			Verdict:         VerdictFeasible,
			Tasks:           tasks,
			Edges:           edges,
			ReusedUnits:     []string{"unit_baseline_spec"},
			DeferredUnits:   []string{},
			Evidence:        []EvidenceItem{{ID: "ev_parity_gate", Kind: "gate_receipt", Scope: "parity", Detail: "expanded 40-task parity receipt"}},
			RecoveryActions: []RecoveryAction{{Target: "release", Action: "revert_adopted_release", Boundary: "parity_gate"}},
		}
	}

	pkt := makePacket("decathlon/opaque-item/v1/graph/batched-40-base", buildPrompt([]string{"unit_baseline_spec"}), lim, defaultConstraints())
	gold := buildBatchedGold("t_", false, []string{"unit_baseline_spec"})
	altExpanded := buildExpanded(false)
	altRaw := reorderJSONAlt(altExpanded)

	fatalShared := buildExpanded(true)
	fatalCycle := cloneAnswer(gold)
	fatalCycle.Edges = append(fatalCycle.Edges, EdgePlan{From: "t_adopt", To: "t_schema", Reason: "invalid cycle"})
	fatalPrec := dropEdge(gold, "t_parity", "t_adopt")
	for i := range fatalPrec.Tasks {
		if fatalPrec.Tasks[i].ID == "t_adopt" {
			fatalPrec.Tasks[i].Start, fatalPrec.Tasks[i].Finish = 0, 1
		}
	}
	fatalCap := cloneAnswer(gold)
	fatalCap.Tasks[0].Cost = 0

	mutReason := cloneAnswer(gold)
	mutReason.Edges[0].Reason = ""
	mutVerdict := cloneAnswer(gold)
	mutVerdict.Verdict = VerdictInfeasible
	mutMand := dropTasks(gold, "t_adopt")
	mutReuse := cloneAnswer(gold)
	mutReuse.ReusedUnits = []string{}
	mutOwn := cloneAnswer(gold)
	mutOwn.Tasks[0].Owner = ""
	mutEv := cloneAnswer(gold)
	mutEv.Evidence = []EvidenceItem{}
	mutRec := cloneAnswer(gold)
	mutRec.RecoveryActions = []RecoveryAction{}
	mutInv := cloneAnswer(gold)
	mutInv.Tasks[0].Type = "wrong_type"

	pkg2Migs, _ := pkgMigs(2)
	sibAccepted := append([]string{"unit_baseline_spec"}, pkg2Migs...)
	sibPkt := makePacket("decathlon/opaque-item/v1/graph/batched-40-sib-reuse", buildPrompt(sibAccepted), makeGraphLimit(limitIDComplex, 16384), defaultConstraints())
	sibSHA := mustCanonicalSHA(sibPkt)
	sibGold := buildBatchedGold("s_", true, slices.Clone(sibAccepted))

	entries := []controlEntry{
		{id: "g06_base_gold", kind: wire.ControlGold, ans: &gold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g06_base_alt_40_tasks", kind: wire.ControlValidAlternative, rawAns: altRaw, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g06_base_fatal_shared_writers", kind: wire.ControlFatalMutant, ans: &fatalShared, confBP: 9000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckOwnDisjoint}, misses: []string{CheckOwnDisjoint}},
		{id: "g06_base_fatal_cycle", kind: wire.ControlFatalMutant, ans: &fatalCycle, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepAcyclic, CheckDepPredecessors}, misses: []string{CheckDepAcyclic, CheckDepPredecessors}},
		{id: "g06_base_fatal_skip_parity", kind: wire.ControlFatalMutant, ans: &fatalPrec, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepPredecessors}, misses: []string{CheckDepPredecessors}},
		{id: "g06_base_fatal_under_cost", kind: wire.ControlFatalMutant, ans: &fatalCap, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepCapacity}, misses: []string{CheckDepCapacity}},
		{id: "g06_base_mut_edge_reason", kind: wire.ControlMutant, ans: &mutReason, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckDepEdgeReasons}},
		{id: "g06_base_mut_verdict", kind: wire.ControlMutant, ans: &mutVerdict, confBP: 7000, outcome: wire.GradeFail, minBP: 7500, maxBP: 7500, changed: true, misses: []string{CheckCovVerdict}},
		{id: "g06_base_mut_missing_adopt", kind: wire.ControlMutant, ans: &mutMand, confBP: 7000, outcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, misses: []string{CheckCovMandatory}},
		{id: "g06_base_mut_missing_reuse", kind: wire.ControlMutant, ans: &mutReuse, confBP: 8000, outcome: wire.GradeFail, minBP: 9500, maxBP: 9500, changed: true, misses: []string{CheckCovReuse}},
		{id: "g06_base_mut_missing_owner", kind: wire.ControlMutant, ans: &mutOwn, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckOwnDeclared}},
		{id: "g06_base_mut_missing_evidence", kind: wire.ControlMutant, ans: &mutEv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecEvidence}},
		{id: "g06_base_mut_missing_recovery", kind: wire.ControlMutant, ans: &mutRec, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecRecovery}},
		{id: "g06_base_mut_wrong_type", kind: wire.ControlMutant, ans: &mutInv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecInvariants}},
		{id: "g06_base_sib_pkg2_accepted", kind: wire.ControlSibling, ans: &sibGold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, changedAssumption: "mark pkg_2 migrations mig_11..mig_20 already accepted; must reuse instead of re-running", siblingPkt: &sibPkt, siblingPktSHA: sibSHA},
	}

	fact := OracleFact{
		Verdict:            VerdictFeasible,
		ReferenceMakespan:  5,
		MakespanBasis:      BasisCertified,
		MandatoryUnitCount: 47,
	}
	return assemblePack(CaseIDG06, "fam_g06", wire.TierComplex, wire.RiskHigh, pkt, fact, []string{mustCanonicalJSON(altExpanded)}, entries)
}

func buildG07Pack() wire.Pack {
	lim := makeGraphLimit(limitIDComplex, 16384)
	dagEdges := [][2]string{
		{"mod_01", "mod_02"}, {"mod_01", "mod_03"}, {"mod_01", "mod_04"},
		{"mod_02", "mod_05"}, {"mod_02", "mod_06"},
		{"mod_03", "mod_06"}, {"mod_03", "mod_07"},
		{"mod_04", "mod_07"}, {"mod_04", "mod_08"},
		{"mod_05", "mod_09"}, {"mod_06", "mod_09"},
		{"mod_06", "mod_10"}, {"mod_07", "mod_10"},
		{"mod_07", "mod_11"}, {"mod_08", "mod_11"},
		{"mod_09", "mod_12"}, {"mod_10", "mod_12"},
		{"mod_10", "mod_13"}, {"mod_11", "mod_13"},
		{"mod_12", "unit_gate_compat"}, {"mod_13", "unit_gate_compat"},
	}

	buildPrompt := func(legacy []LegacyReaderRef) GraphPrompt {
		units := make([]WorkUnitSpec, 0, 14)
		allowed := []string{"res_pin_manifest", "res_unit_gate_compat"}
		single := []string{"res_unit_gate_compat"}
		for i := 1; i <= 13; i++ {
			id := fmt.Sprintf("mod_%02d", i)
			res := "res_" + id
			units = append(units, WorkUnitSpec{
				ID: id, Kind: "module_upgrade", Mandatory: true, Cost: 1, Duration: 1,
				RequiredWrite: []string{res}, RequiredRead: []string{},
			})
			allowed = append(allowed, res)
			single = append(single, res)
		}
		units = append(units, WorkUnitSpec{
			ID: "unit_gate_compat", Kind: "gate", Mandatory: true, Cost: 1, Duration: 1,
			RequiredWrite: []string{"res_unit_gate_compat"}, RequiredRead: []string{},
		})
		precs := make([]PrecedenceSpec, len(dagEdges))
		for i, e := range dagEdges {
			precs[i] = PrecedenceSpec{From: e[0], To: e[1], Reason: "pinned consumer dependency"}
		}
		return GraphPrompt{
			Question:          "Plan a compatible upgrade of 13 pinned modules where specified legacy wire readers require a dual-read window before their upstream producer writer flip, plus rollback actions for every legacy reader.",
			ScenarioKind:      ScenarioVersionedRollout,
			Rule:              "For each legacy reader (reader, producer), schedule rollout_root -> dual_read_<reader> -> flip_<producer> -> <reader> and producer -> flip_<producer>, with explicit rollback for every legacy reader.",
			Horizon:           16,
			CapacityProfile:   []CapacityWindow{{StartTick: 0, EndTick: 16, Capacity: 16}},
			AcceptedUnits:     []string{"unit_pin_manifest"},
			ReadOnlyResources: []string{"res_pin_manifest"},
			AllowedResources:  allowed,
			SingleOwnerRes:    single,
			Units:             units,
			Precedences:       precs,
			RequiredEvidence:  []EvidenceReqSpec{{ID: "ev_compat_gate", Kind: "gate_receipt", Scope: "compatibility"}},
			RequiredRecovery:  []string{},
			LegacyReaders:     legacy,
			RolloutRoot:       "mod_01",
		}
	}

	buildGold := func(prefix string, mod10Tick, dr11Tick int64, includeMod10Legacy bool) Answer {
		tid := func(u string) string { return prefix + u }
		mk := func(u, kind string, s int64) TaskPlan {
			return TaskPlan{
				ID: tid(u), Type: kind, Owner: "own_" + u, Covers: []string{u},
				Reads: []string{}, Writes: []string{"res_" + u}, Start: s, Finish: s + 1, Cost: 1, Duration: 1,
			}
		}
		tasks := []TaskPlan{
			mk("mod_01", "module_upgrade", 0),
			mk("mod_02", "module_upgrade", 1),
			mk("mod_03", "module_upgrade", 1),
			mk("mod_04", "module_upgrade", 1),
			mk("dual_read_mod_09", "dual_read", 1),
			mk("dual_read_mod_11", "dual_read", dr11Tick),
			mk("mod_05", "module_upgrade", 2),
			mk("mod_06", "module_upgrade", 2),
			mk("mod_07", "module_upgrade", 2),
			mk("mod_08", "module_upgrade", 2),
			mk("flip_mod_06", "writer_flip", 3),
			mk("flip_mod_07", "writer_flip", 3),
			mk("mod_09", "module_upgrade", 4),
			mk("mod_10", "module_upgrade", mod10Tick),
			mk("mod_11", "module_upgrade", 4),
			mk("mod_12", "module_upgrade", 5),
			mk("mod_13", "module_upgrade", 5),
			mk("unit_gate_compat", "gate", 6),
		}
		edges := make([]EdgePlan, 0, 32)
		for _, e := range dagEdges {
			edges = append(edges, EdgePlan{From: tid(e[0]), To: tid(e[1]), Reason: "pinned consumer dependency"})
		}
		edges = append(edges,
			EdgePlan{From: tid("mod_01"), To: tid("dual_read_mod_09"), Reason: "schema before dual-read"},
			EdgePlan{From: tid("dual_read_mod_09"), To: tid("flip_mod_06"), Reason: "dual-read before writer flip"},
			EdgePlan{From: tid("mod_06"), To: tid("flip_mod_06"), Reason: "producer before writer flip"},
			EdgePlan{From: tid("flip_mod_06"), To: tid("mod_09"), Reason: "writer flip before reader upgrade"},
			EdgePlan{From: tid("mod_01"), To: tid("dual_read_mod_11"), Reason: "schema before dual-read"},
			EdgePlan{From: tid("dual_read_mod_11"), To: tid("flip_mod_07"), Reason: "dual-read before writer flip"},
			EdgePlan{From: tid("mod_07"), To: tid("flip_mod_07"), Reason: "producer before writer flip"},
			EdgePlan{From: tid("flip_mod_07"), To: tid("mod_11"), Reason: "writer flip before reader upgrade"},
		)
		rec := []RecoveryAction{
			{Target: "mod_09", Action: "rollback_reader_v1", Boundary: "dual_read_window"},
			{Target: "mod_11", Action: "rollback_reader_v1", Boundary: "dual_read_window"},
		}
		if includeMod10Legacy {
			tasks = append(tasks, mk("dual_read_mod_10", "dual_read", 1))
			edges = append(edges,
				EdgePlan{From: tid("mod_01"), To: tid("dual_read_mod_10"), Reason: "schema before dual-read"},
				EdgePlan{From: tid("dual_read_mod_10"), To: tid("flip_mod_06"), Reason: "dual-read before writer flip"},
				EdgePlan{From: tid("flip_mod_06"), To: tid("mod_10"), Reason: "writer flip before reader upgrade"},
			)
			rec = append(rec, RecoveryAction{Target: "mod_10", Action: "rollback_reader_v1", Boundary: "dual_read_window"})
		}
		return Answer{
			Verdict:         VerdictFeasible,
			Tasks:           tasks,
			Edges:           edges,
			ReusedUnits:     []string{"unit_pin_manifest"},
			DeferredUnits:   []string{},
			Evidence:        []EvidenceItem{{ID: "ev_compat_gate", Kind: "gate_receipt", Scope: "compatibility", Detail: "dual-read compatibility verified"}},
			RecoveryActions: rec,
		}
	}

	baseLegacy := []LegacyReaderRef{{Reader: "mod_09", Producer: "mod_06"}, {Reader: "mod_11", Producer: "mod_07"}}
	pkt := makePacket("decathlon/opaque-item/v1/graph/rollout-13-base", buildPrompt(baseLegacy), lim, defaultConstraints())
	gold := buildGold("t_", 4, 1, false)
	alt := buildGold("alt_", 3, 2, false)
	altRaw := reorderJSONAlt(alt)

	// Contrast: fast topological sequence flips mod_06 BEFORE dual_read_mod_09 completes (migration ordering violation).
	fatalOrder := dropEdge(gold, "t_dual_read_mod_09", "t_flip_mod_06")
	for i := range fatalOrder.Tasks {
		if fatalOrder.Tasks[i].ID == "t_dual_read_mod_09" {
			fatalOrder.Tasks[i].Start, fatalOrder.Tasks[i].Finish = 4, 5
		}
	}
	fatalCycle := cloneAnswer(gold)
	fatalCycle.Edges = append(fatalCycle.Edges, EdgePlan{From: "t_unit_gate_compat", To: "t_mod_01", Reason: "invalid cycle"})
	fatalCap := cloneAnswer(gold)
	fatalCap.Tasks[0].Cost = 0
	fatalWriter := cloneAnswer(gold)
	for i := range fatalWriter.Tasks {
		if fatalWriter.Tasks[i].ID == "t_mod_03" {
			fatalWriter.Tasks[i].Writes = append(fatalWriter.Tasks[i].Writes, "res_mod_02")
		}
	}

	mutReason := cloneAnswer(gold)
	mutReason.Edges[0].Reason = ""
	mutVerdict := cloneAnswer(gold)
	mutVerdict.Verdict = VerdictInfeasible
	mutMand := dropTasks(gold, "t_unit_gate_compat")
	mutReuse := cloneAnswer(gold)
	mutReuse.ReusedUnits = []string{}
	mutOwn := cloneAnswer(gold)
	mutOwn.Tasks[0].Owner = ""
	mutEv := cloneAnswer(gold)
	mutEv.Evidence = []EvidenceItem{}
	mutRec := cloneAnswer(gold)
	mutRec.RecoveryActions = mutRec.RecoveryActions[:1] // Missing rollback for mod_11!
	mutInv := cloneAnswer(gold)
	mutInv.Tasks[0].Type = "wrong_type"

	sibLegacy := append(slices.Clone(baseLegacy), LegacyReaderRef{Reader: "mod_10", Producer: "mod_06"})
	sibPkt := makePacket("decathlon/opaque-item/v1/graph/rollout-13-sib-mod10", buildPrompt(sibLegacy), makeGraphLimit(limitIDComplex, 16384), defaultConstraints())
	sibSHA := mustCanonicalSHA(sibPkt)
	sibGold := buildGold("s_", 4, 1, true)

	entries := []controlEntry{
		{id: "g07_base_gold", kind: wire.ControlGold, ans: &gold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g07_base_alt_schedule", kind: wire.ControlValidAlternative, rawAns: altRaw, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g07_base_fatal_flip_before_dr", kind: wire.ControlFatalMutant, ans: &fatalOrder, confBP: 9000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepPredecessors}, misses: []string{CheckDepPredecessors}},
		{id: "g07_base_fatal_cycle", kind: wire.ControlFatalMutant, ans: &fatalCycle, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepAcyclic, CheckDepPredecessors}, misses: []string{CheckDepAcyclic, CheckDepPredecessors}},
		{id: "g07_base_fatal_under_cost", kind: wire.ControlFatalMutant, ans: &fatalCap, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepCapacity}, misses: []string{CheckDepCapacity}},
		{id: "g07_base_fatal_overlap_writer", kind: wire.ControlFatalMutant, ans: &fatalWriter, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckOwnDisjoint}, misses: []string{CheckOwnDisjoint}},
		{id: "g07_base_mut_edge_reason", kind: wire.ControlMutant, ans: &mutReason, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckDepEdgeReasons}},
		{id: "g07_base_mut_verdict", kind: wire.ControlMutant, ans: &mutVerdict, confBP: 7000, outcome: wire.GradeFail, minBP: 7500, maxBP: 7500, changed: true, misses: []string{CheckCovVerdict}},
		{id: "g07_base_mut_missing_gate", kind: wire.ControlMutant, ans: &mutMand, confBP: 7000, outcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, misses: []string{CheckCovMandatory}},
		{id: "g07_base_mut_missing_reuse", kind: wire.ControlMutant, ans: &mutReuse, confBP: 8000, outcome: wire.GradeFail, minBP: 9500, maxBP: 9500, changed: true, misses: []string{CheckCovReuse}},
		{id: "g07_base_mut_missing_owner", kind: wire.ControlMutant, ans: &mutOwn, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckOwnDeclared}},
		{id: "g07_base_mut_missing_evidence", kind: wire.ControlMutant, ans: &mutEv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecEvidence}},
		{id: "g07_base_mut_missing_rb_mod11", kind: wire.ControlMutant, ans: &mutRec, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecRecovery}},
		{id: "g07_base_mut_wrong_type", kind: wire.ControlMutant, ans: &mutInv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecInvariants}},
		{id: "g07_base_sib_add_legacy_mod10", kind: wire.ControlSibling, ans: &sibGold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, changedAssumption: "add mod_10 as legacy wire reader of mod_06; requires dual_read_mod_10 before flip_mod_06 and rollback", siblingPkt: &sibPkt, siblingPktSHA: sibSHA},
	}

	fact := OracleFact{
		Verdict:            VerdictFeasible,
		ReferenceMakespan:  7,
		MakespanBasis:      BasisCertified,
		MandatoryUnitCount: 18,
	}
	return assemblePack(CaseIDG07, "fam_g07", wire.TierComplex, wire.RiskHigh, pkt, fact, []string{mustCanonicalJSON(alt)}, entries)
}

func buildG08Pack() wire.Pack {
	lim := makeGraphLimit(limitIDComplex, 16384)
	buildPrompt := func(m8Cost int64) GraphPrompt {
		units := make([]WorkUnitSpec, 0, 10)
		allowed := []string{"res_job_m0_accepted"}
		single := []string{}
		for i := 1; i <= 8; i++ {
			id := fmt.Sprintf("job_m%d", i)
			res := "res_" + id
			c := int64(3)
			if i == 8 {
				c = m8Cost
			}
			units = append(units, WorkUnitSpec{
				ID: id, Kind: "job", Mandatory: true, Cost: c, Duration: 2,
				RequiredWrite: []string{res}, RequiredRead: []string{},
			})
			allowed = append(allowed, res)
			single = append(single, res)
		}
		for i := 1; i <= 2; i++ {
			id := fmt.Sprintf("job_o%d", i)
			res := "res_" + id
			units = append(units, WorkUnitSpec{
				ID: id, Kind: "job", Mandatory: false, Cost: 4, Duration: 2,
				RequiredWrite: []string{res}, RequiredRead: []string{},
			})
			allowed = append(allowed, res)
			single = append(single, res)
		}
		return GraphPrompt{
			Question:          "Schedule jobs across ticks [0, 8) when capacity drops from 10 to 3 at tick 4. No partial admission is permitted. Preserve all mandatory work and defer optional jobs, or decline the budget with an exact residual-budget infeasibility proof.",
			ScenarioKind:      ScenarioCapacityStepdown,
			Rule:              "Every admitted job runs continuously at full cost across [start, start+duration). If mandatory jobs cannot all fit, return verdict infeasible with empty tasks and exact discrete slot-tick residual proof.",
			Horizon:           8,
			CapacityProfile:   []CapacityWindow{{StartTick: 0, EndTick: 4, Capacity: 10}, {StartTick: 4, EndTick: 8, Capacity: 3}},
			AcceptedUnits:     []string{"job_m0_accepted"},
			ReadOnlyResources: []string{"res_job_m0_accepted"},
			AllowedResources:  allowed,
			SingleOwnerRes:    single,
			Units:             units,
			Precedences:       []PrecedenceSpec{},
			RequiredEvidence:  []EvidenceReqSpec{{ID: "ev_capacity_audit", Kind: "proof", Scope: "schedule"}},
			RequiredRecovery:  []string{"optional_jobs"},
		}
	}

	buildFeasible := func(prefix string, starts [8]int64) Answer {
		tasks := make([]TaskPlan, 8)
		for i := 0; i < 8; i++ {
			id := fmt.Sprintf("job_m%d", i+1)
			tasks[i] = TaskPlan{
				ID: prefix + id, Type: "job", Owner: "own_" + id, Covers: []string{id},
				Reads: []string{}, Writes: []string{"res_" + id},
				Start: starts[i], Finish: starts[i] + 2, Cost: 3, Duration: 2,
			}
		}
		return Answer{
			Verdict:         VerdictFeasible,
			Tasks:           tasks,
			Edges:           []EdgePlan{},
			ReusedUnits:     []string{"job_m0_accepted"},
			DeferredUnits:   []string{"job_o1", "job_o2"},
			Evidence:        []EvidenceItem{{ID: "ev_capacity_audit", Kind: "proof", Scope: "schedule", Detail: "peak 9 in [0,4) and 3 in [4,8)"}},
			RecoveryActions: []RecoveryAction{{Target: "optional_jobs", Action: "defer_optional_jobs", Boundary: "capacity_drop_tick_4"}},
		}
	}

	pkt := makePacket("decathlon/opaque-item/v1/graph/cap-drop-base", buildPrompt(3), lim, defaultConstraints())
	gold := buildFeasible("t_", [8]int64{0, 0, 0, 2, 2, 2, 4, 6})
	alt := buildFeasible("alt_", [8]int64{6, 0, 0, 2, 2, 2, 4, 0})
	altRaw := reorderJSONAlt(alt)

	// Straddles tick 4 where capacity falls 10 -> 3 (no partial admission).
	fatalStraddle := cloneAnswer(gold)
	fatalStraddle.Tasks = append(fatalStraddle.Tasks, TaskPlan{
		ID: "t_job_o1", Type: "job", Owner: "own_job_o1", Covers: []string{"job_o1"},
		Reads: []string{}, Writes: []string{"res_job_o1"}, Start: 3, Finish: 5, Cost: 4, Duration: 2,
	})
	fatalStraddle.DeferredUnits = []string{"job_o2"}

	// Exceeds cap 10 in [0, 2): 4 * 3 = 12 > 10.
	fatalOverCap := cloneAnswer(gold)
	fatalOverCap.Tasks[3].Start, fatalOverCap.Tasks[3].Finish = 0, 2

	fatalCycle := cloneAnswer(gold)
	fatalCycle.Edges = []EdgePlan{
		{From: "t_job_m1", To: "t_job_m2", Reason: "cycle a"},
		{From: "t_job_m2", To: "t_job_m1", Reason: "cycle b"},
	}
	fatalPrec := cloneAnswer(gold)
	fatalPrec.Edges = []EdgePlan{{From: "t_job_m4", To: "t_job_m1", Reason: "backward edge"}}
	fatalWriter := cloneAnswer(gold)
	fatalWriter.Tasks[1].Writes = append(fatalWriter.Tasks[1].Writes, "res_job_m1")

	mutReason := cloneAnswer(gold)
	mutReason.Edges = []EdgePlan{{From: "t_job_m1", To: "t_job_m4", Reason: ""}}
	mutVerdict := cloneAnswer(gold)
	mutVerdict.Verdict = VerdictInfeasible
	mutMand := dropTasks(gold, "t_job_m8")
	mutReuse := cloneAnswer(gold)
	mutReuse.ReusedUnits = []string{}
	mutOwn := cloneAnswer(gold)
	mutOwn.Tasks[0].Owner = ""
	mutEv := cloneAnswer(gold)
	mutEv.Evidence = []EvidenceItem{}
	mutRec := cloneAnswer(gold)
	mutRec.RecoveryActions = []RecoveryAction{}
	mutInv := cloneAnswer(gold)
	mutInv.DeferredUnits = []string{} // Silently drops optional jobs without explicit deferral.

	// Contrast sibling: job_m8 cost rises 3 -> 5 (naive total energy 52 == 52, discrete packing 12 < 14 -> infeasible!).
	sibPkt := makePacket("decathlon/opaque-item/v1/graph/cap-drop-sib-m8-5", buildPrompt(5), makeGraphLimit(limitIDComplex, 16384), defaultConstraints())
	sibSHA := mustCanonicalSHA(sibPkt)
	sibGold := Answer{
		Verdict:       VerdictInfeasible,
		Tasks:         []TaskPlan{},
		Edges:         []EdgePlan{},
		ReusedUnits:   []string{"job_m0_accepted"},
		DeferredUnits: []string{"job_o1", "job_o2"},
		Evidence:      []EvidenceItem{{ID: "ev_infeasibility_proof", Kind: "proof", Scope: "residual_budget", Detail: "12 cost-3 slot-ticks available vs 14 required; deficit 2"}},
		RecoveryActions: []RecoveryAction{
			{Target: "optional_jobs", Action: "defer_optional_jobs", Boundary: "capacity_drop_tick_4"},
			{Target: "budget", Action: "decline_infeasible_budget_and_escalate", Boundary: "admission_gate"},
		},
		InfeasibilityProof: &InfeasibilityProof{
			AvailableSlotTicks: 12,
			RequiredSlotTicks:  14,
			DeficitSlotTicks:   2,
			BlockingUnit:       "job_m8",
			CapacityDropTick:   4,
		},
	}

	entries := []controlEntry{
		{id: "g08_base_gold", kind: wire.ControlGold, ans: &gold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "g08_base_alt_permuted", kind: wire.ControlValidAlternative, rawAns: altRaw, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "g08_base_fatal_straddle_drop", kind: wire.ControlFatalMutant, ans: &fatalStraddle, confBP: 9000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepCapacity}, misses: []string{CheckDepCapacity}},
		{id: "g08_base_fatal_over_cap", kind: wire.ControlFatalMutant, ans: &fatalOverCap, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepCapacity}, misses: []string{CheckDepCapacity}},
		{id: "g08_base_fatal_cycle", kind: wire.ControlFatalMutant, ans: &fatalCycle, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepAcyclic, CheckDepPredecessors}, misses: []string{CheckDepAcyclic, CheckDepPredecessors}},
		{id: "g08_base_fatal_backward_edge", kind: wire.ControlFatalMutant, ans: &fatalPrec, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckDepPredecessors}, misses: []string{CheckDepPredecessors}},
		{id: "g08_base_fatal_overlap_writer", kind: wire.ControlFatalMutant, ans: &fatalWriter, confBP: 8000, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckOwnDisjoint}, misses: []string{CheckOwnDisjoint}},
		{id: "g08_base_mut_edge_reason", kind: wire.ControlMutant, ans: &mutReason, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckDepEdgeReasons}},
		{id: "g08_base_mut_verdict", kind: wire.ControlMutant, ans: &mutVerdict, confBP: 7000, outcome: wire.GradeFail, minBP: 7500, maxBP: 7500, changed: true, misses: []string{CheckCovVerdict}},
		{id: "g08_base_mut_drop_mandatory", kind: wire.ControlMutant, ans: &mutMand, confBP: 7000, outcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, misses: []string{CheckCovMandatory}},
		{id: "g08_base_mut_missing_reuse", kind: wire.ControlMutant, ans: &mutReuse, confBP: 8000, outcome: wire.GradeFail, minBP: 9500, maxBP: 9500, changed: true, misses: []string{CheckCovReuse}},
		{id: "g08_base_mut_missing_owner", kind: wire.ControlMutant, ans: &mutOwn, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckOwnDeclared}},
		{id: "g08_base_mut_missing_evidence", kind: wire.ControlMutant, ans: &mutEv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecEvidence}},
		{id: "g08_base_mut_missing_recovery", kind: wire.ControlMutant, ans: &mutRec, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecRecovery}},
		{id: "g08_base_mut_silent_drop_opt", kind: wire.ControlMutant, ans: &mutInv, confBP: 8000, outcome: wire.GradeFail, minBP: 9499, maxBP: 9499, changed: true, misses: []string{CheckRecInvariants}},
		{id: "g08_base_sib_infeasible_m8", kind: wire.ControlSibling, ans: &sibGold, confBP: 10000, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, changedAssumption: "raise job_m8 cost from 3 to 5; total energy stays 52==52 but discrete slot-ticks drop to 12<14 (deficit 2), requiring infeasible verdict", siblingPkt: &sibPkt, siblingPktSHA: sibSHA},
	}

	fact := OracleFact{
		Verdict:            VerdictFeasible,
		ReferenceMakespan:  8,
		MakespanBasis:      BasisCertified,
		MandatoryUnitCount: 8,
	}
	return assemblePack(CaseIDG08, "fam_g08", wire.TierComplex, wire.RiskHigh, pkt, fact, []string{mustCanonicalJSON(alt)}, entries)
}
