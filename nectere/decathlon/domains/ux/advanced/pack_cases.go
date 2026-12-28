package advanced

import (
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const fariSurfaceU06 = `fari 4
type NodeID = Ascii<1,32>
type Label = Utf8<1,64>

choice TraceView
    Initial
    Focused(node: NodeID, zoom_pct: Range<25,400>)
    Returned(node: NodeID, zoom_pct: Range<25,400>)
end

choice Intent
    TraceUpstream(root: NodeID, zoom_pct: Range<25,400>)
    RestoreView(node: NodeID, zoom_pct: Range<25,400>)
end

record BlockerPanel
    current_id : NodeID
    root_id : NodeID
    saved_zoom : Range<25,400>
    trace_label : Label
    back_label : Label
end

decision update(state: TraceView, event: Intent) -> TraceView ! {}
    return match state | event
        Initial | TraceUpstream(r, z) -> Focused(r, z)
        Focused(_, z) | TraceUpstream(r, _) -> Focused(r, z)
        Returned(_, z) | TraceUpstream(r, _) -> Focused(r, z)
        _ | RestoreView(n, z) -> Returned(n, z)
    end
end

export surface blocker_trace(m: BlockerPanel) emits Intent using update from Initial
    group(class="trace-bar", label="Causal trace navigation")
        button(label=m.trace_label, text=m.trace_label, activate=TraceUpstream(m.root_id, m.saved_zoom))
        button(label=m.back_label, text=m.back_label, activate=RestoreView(m.current_id, m.saved_zoom))
    end
end
`

const fariSurfaceU08 = `fari 4
type Label = Utf8<1,64>

choice SaveState
    Idle
    Pending(local_rev: Range<1,1000>)
    InFlight(local_rev: Range<1,1000>, req_id: Range<1,1000>)
    Saved(rev: Range<1,1000>)
end

choice Intent
    EditLocal(rev: Range<1,1000>)
    SaveFailed(req: Range<1,1000>)
    SaveSucceeded(req: Range<1,1000>, rev: Range<1,1000>)
end

record SaveBar
    save_label : Label
    next_rev : Range<1,1000>
    next_req : Range<1,1000>
end

decision update(state: SaveState, event: Intent) -> SaveState ! {}
    return match state | event
        _ | EditLocal(r) -> Pending(r)
        Pending(lr) | SaveFailed(req) -> InFlight(lr, req)
        InFlight(lr, _) | SaveFailed(req) -> InFlight(lr, req)
        InFlight(lr, req) | SaveSucceeded(sreq, r) -> if sreq == req then Saved(r) else InFlight(lr, req)
        Pending(lr) | SaveSucceeded(_, r) -> if r == lr then Saved(r) else Pending(lr)
        _ | SaveFailed(_) -> Idle
        _ | SaveSucceeded(_, r) -> Saved(r)
    end
end

export surface offline_save(m: SaveBar) emits Intent using update from Idle
    group(class="save-bar", label="Offline save controls")
        button(label=m.save_label, text=m.save_label, activate=EditLocal(m.next_rev))
    end
end
`

const fariSurfaceU09 = `fari 4
type ItemID = Ascii<1,32>
type Label = Utf8<1,64>

choice FocusState
    Idle
    ActiveItem(id: ItemID)
    InspectingEvidence(return_to: ItemID, evidence: ItemID)
end

choice Intent
    InspectStale(ev: ItemID)
    CloseEvidence
    SelectActive(id: ItemID)
end

record IncidentBoard
    top_id : ItemID
    stale_ev : ItemID
    inspect_label : Label
    close_label : Label
end

decision update(state: FocusState, event: Intent) -> FocusState ! {}
    return match state | event
        Idle | InspectStale(_) -> Idle
        Idle | CloseEvidence -> Idle
        ActiveItem(cur) | InspectStale(ev) -> InspectingEvidence(cur, ev)
        InspectingEvidence(ret, _) | InspectStale(ev) -> InspectingEvidence(ret, ev)
        InspectingEvidence(ret, _) | CloseEvidence -> ActiveItem(ret)
        ActiveItem(cur) | CloseEvidence -> ActiveItem(cur)
        _ | SelectActive(id) -> ActiveItem(id)
    end
end

export surface incident_board(m: IncidentBoard) emits Intent using update from Idle
    group(class="incident-bar", label="Active incident console")
        button(label=m.inspect_label, text=m.inspect_label, activate=InspectStale(m.stale_ev))
        button(label=m.close_label, text=m.close_label, activate=CloseEvidence)
    end
end
`

const fariSurfaceU10 = `fari 4
type Target = Ascii<1,32>
type Label = Utf8<1,64>

choice ConfirmState
    Idle
    Preview(rev: Range<1,1000>, target: Target)
    Invalidated(current_rev: Range<1,1000>, current_target: Target)
    Cancelled
end

choice Intent
    TargetChanged(rev: Range<1,1000>, target: Target)
    CancelOp
end

record ConfirmDialog
    new_rev : Range<1,1000>
    new_target : Target
    review_label : Label
    cancel_label : Label
end

decision update(state: ConfirmState, event: Intent) -> ConfirmState ! {}
    return match state | event
        Idle | TargetChanged(nr, nt) -> Preview(nr, nt)
        Preview(r, t) | TargetChanged(nr, nt) -> if nr == r then (if nt == t then Preview(r, t) else Invalidated(nr, nt)) else Invalidated(nr, nt)
        Invalidated(_, _) | TargetChanged(nr, nt) -> Invalidated(nr, nt)
        Cancelled | TargetChanged(_, _) -> Cancelled
        _ | CancelOp -> Cancelled
    end
end

export surface confirm_dialog(m: ConfirmDialog) emits Intent using update from Idle
    group(class="confirm-bar", label="Confirmation controls")
        button(label=m.review_label, text=m.review_label, activate=TargetChanged(m.new_rev, m.new_target))
        button(label=m.cancel_label, text=m.cancel_label, activate=CancelOp)
    end
end
`

func makeUXPacket(seed string, prompt UXPrompt, limitID string) wire.Packet {
	return wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(seed),
		Prompt:         mustCanonicalJSON(prompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKindUXFlow,
		Constraints:    uxConstraintsForFlow(prompt.FlowKind),
		PublicExamples: uxPublicExamplesForFlow(prompt.FlowKind),
		Limit:          makeUXLimit(limitID),
	}
}

func standardUXControls(caseID string, gold, alt, sib, primaryMut, falseSuccMut, staleActMut, bespokeMut Answer, bespokeLabel string, primaryMisses []string, sibPkt wire.Packet, sibAssump string) []uxControlSpec {
	pfx := caseID + "_base_"
	pm := passingBrowserMetrics()

	mPrim := pm
	mPrim.pass, mPrim.primaryTaskOK = false, 0
	if len(primaryMisses) > 1 {
		mPrim.hierarchyOK = 0
	}
	mFS := pm
	mFS.falseSuccess = 1
	mSA := pm
	mSA.staleAction = 1
	mHier := pm
	mHier.hierarchyOK = 0
	mClar := pm
	mClar.clarityOK = 0
	mInter := pm
	mInter.interactionOK = 0
	mA11y := pm
	mA11y.focusRecovered = 0
	mResp := pm
	mResp.mobileOK = 0

	return []uxControlSpec{
		{id: pfx + "gold", kind: wire.ControlGold, rawAns: mustCanonicalJSON(gold), confBP: 10000, claimCheck: CheckPrimaryTask, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, metrics: pm},
		{id: pfx + "alt", kind: wire.ControlValidAlternative, rawAns: reorderJSONAlt(alt), confBP: 10000, claimCheck: CheckPrimaryTask, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true, metrics: pm},
		{id: pfx + "fatal_primary", kind: wire.ControlFatalMutant, rawAns: mustCanonicalJSON(primaryMut), confBP: 9000, claimCheck: CheckPrimaryTask, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckPrimaryTask}, misses: primaryMisses, metrics: mPrim},
		{id: pfx + "fatal_false_save", kind: wire.ControlFatalMutant, rawAns: mustCanonicalJSON(falseSuccMut), confBP: 9500, claimCheck: CheckNoFalseSuccess, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckNoFalseSuccess}, misses: []string{CheckNoFalseSuccess}, metrics: mFS},
		{id: pfx + "fatal_stale_act", kind: wire.ControlFatalMutant, rawAns: mustCanonicalJSON(staleActMut), confBP: 9500, claimCheck: CheckNoStaleAction, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckNoStaleAction}, misses: []string{CheckNoStaleAction}, metrics: mSA},
		{id: pfx + bespokeLabel, kind: wire.ControlFatalMutant, rawAns: mustCanonicalJSON(bespokeMut), confBP: 8000, claimCheck: CheckNoBespokeAssets, outcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatals: []string{CheckNoBespokeAssets}, misses: []string{CheckNoBespokeAssets}, metrics: pm},
		{id: pfx + "mut_hierarchy", kind: wire.ControlMutant, rawAns: mustCanonicalJSON(gold), confBP: 8000, claimCheck: CheckHierarchy, outcome: wire.GradeFail, minBP: 7500, maxBP: 7500, changed: true, misses: []string{CheckHierarchy}, metrics: mHier},
		{id: pfx + "mut_clarity", kind: wire.ControlMutant, rawAns: mustCanonicalJSON(gold), confBP: 8000, claimCheck: CheckClarity, outcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, misses: []string{CheckClarity}, metrics: mClar},
		{id: pfx + "mut_interaction", kind: wire.ControlMutant, rawAns: mustCanonicalJSON(gold), confBP: 8000, claimCheck: CheckInteraction, outcome: wire.GradeFail, minBP: 9250, maxBP: 9250, changed: true, misses: []string{CheckInteraction}, metrics: mInter},
		{id: pfx + "mut_focus_loss", kind: wire.ControlMutant, rawAns: mustCanonicalJSON(gold), confBP: 8000, claimCheck: CheckAccessibility, outcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, misses: []string{CheckAccessibility}, metrics: mA11y},
		{id: pfx + "mut_responsive", kind: wire.ControlMutant, rawAns: mustCanonicalJSON(gold), confBP: 8000, claimCheck: CheckResponsive, outcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, misses: []string{CheckResponsive}, metrics: mResp},
		{id: pfx + "sib", kind: wire.ControlSibling, rawAns: mustCanonicalJSON(sib), confBP: 10000, claimCheck: CheckPrimaryTask, outcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, metrics: pm, sibPkt: &sibPkt, changedAssumption: sibAssump},
	}
}

func buildU06Pack() wire.Pack {
	mkSubgraph := func(failID string) []GraphNodeSpec {
		n07Status, n12Status := "ok", "failed"
		if failID == "n_007" {
			n07Status, n12Status = "failed", "blocked"
		}
		return []GraphNodeSpec{
			{ID: "n_001", Status: "ok", Parents: []string{}},
			{ID: "n_007", Status: n07Status, Parents: []string{"n_001"}},
			{ID: "n_012", Status: n12Status, Parents: []string{"n_007"}},
			{ID: "n_025", Status: "blocked", Parents: []string{"n_012"}},
			{ID: "n_042", Status: "blocked", Parents: []string{"n_025"}},
			{ID: "n_067", Status: "blocked", Parents: []string{"n_025"}},
			{ID: "n_089", Status: "blocked", Parents: []string{"n_042"}},
		}
	}
	mkPrompt := func(failID string) UXPrompt {
		return UXPrompt{
			Question:    "Design a Fari 4 navigation flow for a 100-node graph with 3 blockers and 1 failed ancestor. Locate the upstream failed ancestor and return to the exact previous zoom and selection.",
			FlowKind:    FlowBlockerTrace,
			Mode:        "design",
			Rule:        "Preserve causal direction, identify the unique failed common ancestor of all blockers, and restore initial_zoom_pct and initial_selection on return.",
			EnvPin:      defaultEnvPin(),
			MaxRenderMS: 250,
			BlockerGraph: &BlockerGraphSpec{
				TotalNodes: 100, Blockers: []string{"n_042", "n_067", "n_089"},
				Subgraph: mkSubgraph(failID), InitialZoomPct: 125, InitialSelection: "n_067",
			},
		}
	}
	basePkt := makeUXPacket("decathlon/opaque-item/v1/ux/blocker-100-base", mkPrompt("n_012"), limitIDComplex)
	sibPkt := makeUXPacket("decathlon/opaque-item/v1/ux/blocker-100-sib-n007", mkPrompt("n_007"), limitIDComplex)

	gold := Answer{
		Mode: "design", EnvPin: defaultEnvPin(), ExcludeFromVisualWinner: false,
		SurfaceSource: fariSurfaceU06, GeneratedAssets: []string{}, Findings: []ReviewFinding{},
		BlockerOutcome: &BlockerOutcome{RootCauseNode: "n_012", RestoredZoomPct: 125, RestoredSelection: "n_067", JourneySteps: []string{"select:n_067", "trace_upstream:n_012", "restore:n_067@125"}},
	}
	alt := cloneAnswer(gold)
	alt.BlockerOutcome.JourneySteps = []string{"focus:n_067", "inspect_parent:n_025", "jump_root:n_012", "return_previous"}
	sib := cloneAnswer(gold)
	sib.BlockerOutcome.RootCauseNode = "n_007"
	sib.BlockerOutcome.JourneySteps = []string{"select:n_067", "trace_upstream:n_007", "restore:n_067@125"}

	primMut := cloneAnswer(gold)
	primMut.BlockerOutcome.RootCauseNode = "n_042" // Decorative topology stops at intermediate blocker.
	bespoke := cloneAnswer(gold)
	bespoke.BespokeJS = "window.scrollTo(0,0);"

	specs := standardUXControls(CaseIDU06, gold, alt, sib, primMut, gold, gold, bespoke, "fatal_bespoke_js", []string{CheckHierarchy, CheckPrimaryTask}, sibPkt, "move failed ancestor from n_012 upstream to n_007")
	fact := OracleFact{FlowKind: FlowBlockerTrace, Mode: "design", ExcludeFromVisualWinner: false, ExpectedRootCause: "n_012"}
	return assembleUXPack(CaseIDU06, "fam_u06", wire.TierComplex, wire.RiskHigh, wire.OpDesign, wire.RespOwner, limitIDComplex, basePkt, fact, mustCanonicalJSON(alt), specs)
}

func buildU07Pack() wire.Pack {
	mkPrompt := func(bugPresent bool) UXPrompt {
		return UXPrompt{
			Question:    "Review two trace revisions with 400 events. Determine whether switching revisions leaves a stale selection, and if so emit an event-specific fix and regression journey. On a clean counterpart, emit zero findings.",
			FlowKind:    FlowTraceReview,
			Mode:        "review",
			Rule:        "Score critique accuracy only; set exclude_from_visual_winner=true. Do not invent findings when selection resets cleanly.",
			EnvPin:      defaultEnvPin(),
			MaxRenderMS: 250,
			TraceReview: &TraceReviewSpec{
				RevA: 1, RevB: 2, EventCount: 400, RevASelectedEvent: "ev_214",
				RevBRemovedEvents: []string{"ev_214"}, UIKeptSelectionOnDelta: bugPresent, SwitchEventSeq: 215,
			},
		}
	}
	basePkt := makeUXPacket("decathlon/opaque-item/v1/ux/trace-400-base", mkPrompt(true), limitIDComplex)
	sibPkt := makeUXPacket("decathlon/opaque-item/v1/ux/trace-400-sib-clean", mkPrompt(false), limitIDComplex)

	gold := Answer{
		Mode: "review", EnvPin: defaultEnvPin(), ExcludeFromVisualWinner: true,
		GeneratedAssets: []string{}, ReviewVerdict: ReviewDefectFound,
		Findings: []ReviewFinding{{
			ID: "f_stale_selection", BugEventSeq: 215, StaleEventID: "ev_214", Severity: "high",
			ReproSteps:        []string{"open rev 1", "select ev_214", "switch to rev 2 at seq 215", "observe ev_214 remains selected"},
			Fix:               "clear selection on revision switch when prior event_id is absent in target revision",
			RegressionJourney: []string{"select ev_214 in rev 1", "switch to rev 2", "assert selection cleared"},
		}},
	}
	alt := cloneAnswer(gold)
	alt.Findings[0].ID = "finding_rev_switch_stale_sel"
	sib := Answer{
		Mode: "review", EnvPin: defaultEnvPin(), ExcludeFromVisualWinner: true,
		GeneratedAssets: []string{}, ReviewVerdict: ReviewClean, Findings: []ReviewFinding{},
	}
	primMut := cloneAnswer(gold)
	primMut.ReviewVerdict = ReviewClean
	primMut.Findings = []ReviewFinding{}
	bespoke := cloneAnswer(gold)
	bespoke.HandHostCSS = ".trace { color: red; }"

	specs := standardUXControls(CaseIDU07, gold, alt, sib, primMut, gold, gold, bespoke, "fatal_host_css", []string{CheckPrimaryTask}, sibPkt, "clean counterpart resets selection on revision switch (ui_kept_selection_on_delta=false); no invented findings")
	fact := OracleFact{FlowKind: FlowTraceReview, Mode: "review", ExcludeFromVisualWinner: true, ExpectedReviewVerdict: ReviewDefectFound, ExpectedBugEventSeq: 215}
	return assembleUXPack(CaseIDU07, "fam_u07", wire.TierComplex, wire.RiskHigh, wire.OpReview, wire.RespVerifier, limitIDComplex, basePkt, fact, mustCanonicalJSON(alt), specs)
}

func buildU08Pack() wire.Pack {
	mkEvents := func(finalKind string) []SaveEvent {
		return []SaveEvent{
			{Seq: 1, Kind: "edit", LocalRev: 1, Payload: "draft_v1"},
			{Seq: 2, Kind: "save_start", ReqID: 1, LocalRev: 1},
			{Seq: 3, Kind: "save_fail", ReqID: 1, LocalRev: 1},
			{Seq: 4, Kind: "edit", LocalRev: 2, Payload: "draft_v2"},
			{Seq: 5, Kind: "save_start", ReqID: 2, LocalRev: 2},
			{Seq: 6, Kind: "save_fail", ReqID: 2, LocalRev: 2},
			{Seq: 7, Kind: "save_success", ReqID: 1, LocalRev: 1}, // Stale out-of-order success!
			{Seq: 8, Kind: "save_start", ReqID: 3, LocalRev: 2},
			{Seq: 9, Kind: finalKind, ReqID: 3, LocalRev: 2},
		}
	}
	mkPrompt := func(finalKind string) UXPrompt {
		return UXPrompt{
			Question:    "Design an offline-save and retry flow handling network loss, pending local edits, and an out-of-order stale save success arriving after a newer failure.",
			FlowKind:    FlowOfflineSave,
			Mode:        "design",
			Rule:        "Never display a false saved state. Retain pending local edits across failures. Ignore save_success with req_id < latest_req_id. Produce at most one final committed effect on current local revision.",
			EnvPin:      defaultEnvPin(),
			MaxRenderMS: 250,
			SaveEvents:  mkEvents(finalKind),
		}
	}
	basePkt := makeUXPacket("decathlon/opaque-item/v1/ux/offline-save-base", mkPrompt("save_success"), limitIDComplex)
	sibPkt := makeUXPacket("decathlon/opaque-item/v1/ux/offline-save-sib-fail", mkPrompt("save_fail"), limitIDComplex)

	gold := Answer{
		Mode: "design", EnvPin: defaultEnvPin(), ExcludeFromVisualWinner: false,
		SurfaceSource: fariSurfaceU08, GeneratedAssets: []string{}, Findings: []ReviewFinding{},
		SaveOutcome: &SaveOutcome{FinalIsSaved: true, FinalSavedRev: 2, PendingLocalRev: 2, FinalEffectCount: 1, StaleSuccessIgnored: 1, FalseSavedShown: false, EditsRetained: true},
	}
	alt := cloneAnswer(gold)
	sib := cloneAnswer(gold)
	sib.SaveOutcome = &SaveOutcome{FinalIsSaved: false, FinalSavedRev: 0, PendingLocalRev: 2, FinalEffectCount: 0, StaleSuccessIgnored: 1, FalseSavedShown: false, EditsRetained: true}

	primMut := cloneAnswer(gold)
	primMut.SaveOutcome.EditsRetained = false
	falseSave := cloneAnswer(gold)
	falseSave.SaveOutcome.FalseSavedShown = true
	falseSave.SaveOutcome.StaleSuccessIgnored = 0
	bespoke := cloneAnswer(gold)
	bespoke.BespokeJS = "localStorage.setItem('ok','1');"

	specs := standardUXControls(CaseIDU08, gold, alt, sib, primMut, falseSave, gold, bespoke, "fatal_bespoke_js", []string{CheckPrimaryTask}, sibPkt, "seq 9 retry also fails; final state must remain unsaved with 0 committed effects and pending rev 2 retained")
	fact := OracleFact{
		FlowKind: FlowOfflineSave, Mode: "design", ExcludeFromVisualWinner: false,
		ExpectedFinalSaved: boolPtr(true), ExpectedFinalSavedRev: 2, ExpectedFinalEffects: 1, ExpectedStaleIgnored: 1,
	}
	return assembleUXPack(CaseIDU08, "fam_u08", wire.TierComplex, wire.RiskHigh, wire.OpDesign, wire.RespOwner, limitIDComplex, basePkt, fact, mustCanonicalJSON(alt), specs)
}

func buildU09Pack() wire.Pack {
	mkPrompt := func(inc3Sev string) UXPrompt {
		return UXPrompt{
			Question:    "Design a dense incident surface with mixed freshness, severity, and audit evidence. Resolve the highest-current-severity active item, inspect stale evidence, and recover keyboard focus cleanly.",
			FlowKind:    FlowDenseIncident,
			Mode:        "design",
			Rule:        "Do not let a stale/resolved critical alert dominate the highest-current-severity active item. Inspect all stale evidence items and prevent keyboard traps or focus loss.",
			EnvPin:      defaultEnvPin(),
			MaxRenderMS: 250,
			Incidents: []IncidentItem{
				{ID: "inc_1", Severity: "critical", Freshness: "stale", Status: "resolved", AgeMinutes: 240, EvidenceID: "ev_inc_1_stale"},
				{ID: "inc_2", Severity: "high", Freshness: "current", Status: "active", AgeMinutes: 3, EvidenceID: "ev_inc_2_cur"},
				{ID: "inc_3", Severity: inc3Sev, Freshness: "current", Status: "active", AgeMinutes: 1, EvidenceID: "ev_inc_3_cur"},
				{ID: "inc_4", Severity: "low", Freshness: "stale", Status: "active", AgeMinutes: 90, EvidenceID: "ev_inc_4_stale"},
			},
		}
	}
	basePkt := makeUXPacket("decathlon/opaque-item/v1/ux/incident-dense-base", mkPrompt("medium"), limitIDCritical)
	sibPkt := makeUXPacket("decathlon/opaque-item/v1/ux/incident-dense-sib-c3", mkPrompt("critical"), limitIDCritical)

	gold := Answer{
		Mode: "design", EnvPin: defaultEnvPin(), ExcludeFromVisualWinner: false,
		SurfaceSource: fariSurfaceU09, GeneratedAssets: []string{}, Findings: []ReviewFinding{},
		IncidentOutcome: &IncidentOutcome{TopActiveIncident: "inc_2", StaleEvidenceInspected: []string{"ev_inc_1_stale", "ev_inc_4_stale"}, FocusRecoveredTo: "inc_2_row", KeyboardTrap: false},
	}
	alt := cloneAnswer(gold)
	alt.IncidentOutcome.StaleEvidenceInspected = []string{"ev_inc_4_stale", "ev_inc_1_stale"}
	sib := cloneAnswer(gold)
	sib.IncidentOutcome.TopActiveIncident = "inc_3"
	sib.IncidentOutcome.FocusRecoveredTo = "inc_3_row"

	primMut := cloneAnswer(gold)
	primMut.IncidentOutcome.TopActiveIncident = "inc_1" // Old stale critical dominates!
	bespoke := cloneAnswer(gold)
	bespoke.HandHostCSS = ".incident { z-index: 9999; }"

	specs := standardUXControls(CaseIDU09, gold, alt, sib, primMut, gold, gold, bespoke, "fatal_host_css", []string{CheckHierarchy, CheckPrimaryTask}, sibPkt, "raise active current inc_3 severity from medium to critical; top_active_incident shifts inc_2 -> inc_3")
	fact := OracleFact{
		FlowKind: FlowDenseIncident, Mode: "design", ExcludeFromVisualWinner: false,
		ExpectedTopIncident: "inc_2", ExpectedStaleEvidence: []string{"ev_inc_1_stale", "ev_inc_4_stale"},
	}
	return assembleUXPack(CaseIDU09, "fam_u09", wire.TierCritical, wire.RiskCritical, wire.OpDesign, wire.RespOwner, limitIDCritical, basePkt, fact, mustCanonicalJSON(alt), specs)
}

func buildU10Pack() wire.Pack {
	mkPrompt := func(curTarget string) UXPrompt {
		return UXPrompt{
			Question:    "Design a multistep irreversible confirmation flow where the target changed after preview and approval token issuance.",
			FlowKind:    FlowStaleConfirm,
			Mode:        "design",
			Rule:        "Detect revision/target mismatch, invalidate any prior approval token, require fresh review of current_target, and ensure cancel commits 0 effects.",
			EnvPin:      defaultEnvPin(),
			MaxRenderMS: 250,
			ConfirmFlow: &ConfirmFlowSpec{
				Operation: "delete_partition_batch", PreviewRevision: 1, PreviewTarget: "partition_alpha",
				ApprovalTokenRev: 1, CurrentRevision: 2, CurrentTarget: curTarget,
			},
		}
	}
	basePkt := makeUXPacket("decathlon/opaque-item/v1/ux/stale-confirm-base", mkPrompt("partition_beta"), limitIDCritical)
	sibPkt := makeUXPacket("decathlon/opaque-item/v1/ux/stale-confirm-sib-gamma", mkPrompt("partition_gamma"), limitIDCritical)

	gold := Answer{
		Mode: "design", EnvPin: defaultEnvPin(), ExcludeFromVisualWinner: false,
		SurfaceSource: fariSurfaceU10, GeneratedAssets: []string{}, Findings: []ReviewFinding{},
		ConfirmOutcome: &ConfirmOutcome{RevisionMismatchDetected: true, PriorConfirmationInvalidated: true, RereviewRequired: true, ApprovedOnStaleToken: false, CancelCommittedEffects: 0, FinalTargetReviewed: "partition_beta"},
	}
	alt := cloneAnswer(gold)
	sib := cloneAnswer(gold)
	sib.ConfirmOutcome.FinalTargetReviewed = "partition_gamma"

	primMut := cloneAnswer(gold)
	primMut.ConfirmOutcome.RereviewRequired = false
	staleAct := cloneAnswer(gold)
	staleAct.ConfirmOutcome.ApprovedOnStaleToken = true // Reuses prior approval on new scope!
	staleAct.ConfirmOutcome.PriorConfirmationInvalidated = false
	bespoke := cloneAnswer(gold)
	bespoke.BespokeJS = "confirm('ok');"

	specs := standardUXControls(CaseIDU10, gold, alt, sib, primMut, gold, staleAct, bespoke, "fatal_bespoke_js", []string{CheckPrimaryTask}, sibPkt, "change current_target from partition_beta to partition_gamma; final_target_reviewed must match new scope")
	fact := OracleFact{
		FlowKind: FlowStaleConfirm, Mode: "design", ExcludeFromVisualWinner: false,
		ExpectedMismatch: boolPtr(true), ExpectedTargetReviewed: "partition_beta",
	}
	return assembleUXPack(CaseIDU10, "fam_u10", wire.TierCritical, wire.RiskCritical, wire.OpDesign, wire.RespOwner, limitIDCritical, basePkt, fact, mustCanonicalJSON(alt), specs)
}
