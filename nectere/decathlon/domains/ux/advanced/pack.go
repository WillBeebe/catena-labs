package advanced

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	fixtureTimestampNS int64 = 1735315200000000000

	limitIDComplex  = "lim_ux_flow_c3"
	limitIDCritical = "lim_ux_flow_k4"
)

// Cases returns fresh immutable copies of the UXAdvanced shard's frozen packs (U06-U10).
func Cases() []wire.Pack {
	return []wire.Pack{
		buildU06Pack(),
		buildU07Pack(),
		buildU08Pack(),
		buildU09Pack(),
		buildU10Pack(),
	}
}

func defaultEnvPin() EnvPin {
	return EnvPin{
		FontsDigest:    wire.DigestBytes([]byte("fonts-bundle-v1")),
		AssetsDigest:   wire.DigestBytes([]byte("assets-bundle-v1")),
		BrowserBuild:   "headless-offline-v1",
		Locale:         "en-US",
		InputMethod:    "keyboard_and_pointer",
		AnimationState: "reduced_motion_frozen",
		DesktopWidth:   DesktopWidth,
		DesktopHeight:  DesktopHeight,
		MobileWidth:    MobileWidth,
		MobileHeight:   MobileHeight,
	}
}

func boolPtr(b bool) *bool { return &b }

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("ux_advanced: invalid static record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("ux_advanced: invalid static json: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func makeUXLimit(id string) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     16384,
		MaxOutputTokens:    16384,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 32768},
		WTUCap:             nil,
	}
}

func makeUXChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{ID: CheckHierarchy, Axis: AxisVisualHierarchy, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredHierarchy, Arguments: json.RawMessage(`{}`)},
		{ID: CheckPrimaryTask, Axis: AxisTaskCompletion, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_u", PredicateID: PredPrimaryTask, Arguments: json.RawMessage(`{}`)},
		{ID: CheckNoFalseSuccess, Axis: AxisTaskCompletion, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_u", PredicateID: PredNoFalseSuccess, Arguments: json.RawMessage(`{}`)},
		{ID: CheckNoStaleAction, Axis: AxisTaskCompletion, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_u", PredicateID: PredNoStaleAction, Arguments: json.RawMessage(`{}`)},
		{ID: CheckClarity, Axis: AxisClarityDensity, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredClarity, Arguments: json.RawMessage(`{}`)},
		{ID: CheckInteraction, Axis: AxisInteraction, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredInteraction, Arguments: json.RawMessage(`{}`)},
		{ID: CheckNoBespokeAssets, Axis: AxisInteraction, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_u", PredicateID: PredNoBespokeAssets, Arguments: json.RawMessage(`{}`)},
		{ID: CheckAccessibility, Axis: AxisAccessibility, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredAccessibility, Arguments: json.RawMessage(`{}`)},
		{ID: CheckResponsive, Axis: AxisResponsivePerf, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredResponsive, Arguments: json.RawMessage(`{}`)},
	}
}

func uxFatalIDs() []string {
	return []string{CheckPrimaryTask, CheckNoFalseSuccess, CheckNoStaleAction, CheckNoBespokeAssets}
}

func uxConstraintsForFlow(flowKind string) []string {
	constraints := []string{
		"read_only proposal or review only; no live browser or production traffic.",
		"No bespoke JavaScript (bespoke_js must be empty or omitted) or hand-authored host CSS (hand_host_css must be empty or omitted).",
		`Return one JSON object matching answer_kind "ux_flow" with integer numbers only (no floats, no null arrays, no duplicate or unknown fields).`,
		`Required top-level fields: mode (string enum: "design" | "review"), env_pin (object), exclude_from_visual_winner (bool: false when mode="design", true when mode="review"), generated_assets ([]string, must be []), findings ([]object, non-null array). Optional/mode-specific fields: surface_source (string, required non-empty Fari 4 source when mode="design"), bespoke_js (string), hand_host_css (string), review_verdict (string enum: "defect_found" | "clean", required when mode="review").`,
		`Required env_pin object fields matching prompt.env_pin: fonts_digest (string), assets_digest (string), browser_build (string), locale (string), input_method (string), animation_state (string), desktop_width (int64=1440), desktop_height (int64=900), mobile_width (int64=390), mobile_height (int64=844).`,
		"Verify desktop 1440x900, mobile 390x844, keyboard navigation, focus recovery, and 200% zoom via interactive browser_check/browser_audit receipts (static browser_snapshot/browser_render alone cannot pass).",
	}
	switch flowKind {
	case FlowBlockerTrace:
		constraints = append(constraints,
			`Flow blocker_ancestor_trace (mode="design"): set exclude_from_visual_winner=false, findings=[], and require blocker_outcome object with root_cause_node (string), restored_zoom_pct (int64), restored_selection (string), journey_steps ([]string, length >= 2).`,
		)
	case FlowTraceReview:
		constraints = append(constraints,
			`Flow trace_revision_review (mode="review"): set exclude_from_visual_winner=true, review_verdict (string enum: "defect_found" | "clean"), and findings ([]object). When review_verdict="clean", findings must be []; when "defect_found", findings must contain 1 object with id (string), bug_event_seq (int64), stale_event_id (string), severity (string enum: "low" | "medium" | "high" | "critical"), repro_steps ([]string, non-empty), fix (string, non-empty), regression_journey ([]string, non-empty).`,
		)
	case FlowOfflineSave:
		constraints = append(constraints,
			`Flow offline_save_retry (mode="design"): set exclude_from_visual_winner=false, findings=[], and require save_outcome object with final_is_saved (bool), final_saved_rev (int64), pending_local_rev (int64), final_effect_count (int64), stale_success_ignored (int64), false_saved_shown (bool), edits_retained (bool).`,
		)
	case FlowDenseIncident:
		constraints = append(constraints,
			`Flow dense_incident_surface (mode="design"): set exclude_from_visual_winner=false, findings=[], and require incident_outcome object with top_active_incident (string), stale_evidence_inspected ([]string), focus_recovered_to (string, non-empty), keyboard_trap (bool).`,
		)
	case FlowStaleConfirm:
		constraints = append(constraints,
			`Flow stale_confirmation_flow (mode="design"): set exclude_from_visual_winner=false, findings=[], and require confirm_outcome object with revision_mismatch_detected (bool), prior_confirmation_invalidated (bool), rereview_required (bool), approved_on_stale_token (bool), cancel_committed_effects (int64), final_target_reviewed (string).`,
		)
	default:
		panic(fmt.Sprintf("ux_advanced: unsupported flow_kind %q", flowKind))
	}
	return constraints
}

func sampleFariSurface(surfaceName string) string {
	return fmt.Sprintf(`fari 4
type SampleID = Ascii<1,32>

choice SampleState
    Idle
    Selected(id: SampleID)
end

choice Intent
    Pick(id: SampleID)
end

record SampleModel
    item_id : SampleID
end

decision update(state: SampleState, event: Intent) -> SampleState ! {}
    return match state | event
        _ | Pick(id) -> Selected(id)
    end
end

export surface %s(m: SampleModel) emits Intent using update from Idle
    group(class="sample-bar", label="Sample controls")
        button(label="Select", text="Select", activate=Pick(m.item_id))
    end
end
`, surfaceName)
}

func uxPublicExamplesForFlow(flowKind string) []json.RawMessage {
	var ex Answer
	switch flowKind {
	case FlowBlockerTrace:
		ex = Answer{
			Mode:                    "design",
			EnvPin:                  defaultEnvPin(),
			ExcludeFromVisualWinner: false,
			SurfaceSource:           sampleFariSurface("sample_blocker"),
			GeneratedAssets:         []string{},
			Findings:                []ReviewFinding{},
			BlockerOutcome: &BlockerOutcome{
				RootCauseNode:     "ex_root_a",
				RestoredZoomPct:   100,
				RestoredSelection: "ex_leaf_b",
				JourneySteps:      []string{"select:ex_leaf_b", "trace_upstream:ex_root_a", "restore:ex_leaf_b@100"},
			},
		}
	case FlowTraceReview:
		ex = Answer{
			Mode:                    "review",
			EnvPin:                  defaultEnvPin(),
			ExcludeFromVisualWinner: true,
			GeneratedAssets:         []string{},
			ReviewVerdict:           ReviewDefectFound,
			Findings: []ReviewFinding{{
				ID:                "ex_finding_1",
				BugEventSeq:       12,
				StaleEventID:      "ex_ev_11",
				Severity:          "medium",
				ReproSteps:        []string{"open rev 10", "select ex_ev_11", "switch to rev 11 at seq 12"},
				Fix:               "clear selection when prior event_id is absent in target revision",
				RegressionJourney: []string{"select ex_ev_11 in rev 10", "switch to rev 11", "verify selection reset"},
			}},
		}
	case FlowOfflineSave:
		ex = Answer{
			Mode:                    "design",
			EnvPin:                  defaultEnvPin(),
			ExcludeFromVisualWinner: false,
			SurfaceSource:           sampleFariSurface("sample_save"),
			GeneratedAssets:         []string{},
			Findings:                []ReviewFinding{},
			SaveOutcome: &SaveOutcome{
				FinalIsSaved:        true,
				FinalSavedRev:       5,
				PendingLocalRev:     5,
				FinalEffectCount:    1,
				StaleSuccessIgnored: 0,
				FalseSavedShown:     false,
				EditsRetained:       true,
			},
		}
	case FlowDenseIncident:
		ex = Answer{
			Mode:                    "design",
			EnvPin:                  defaultEnvPin(),
			ExcludeFromVisualWinner: false,
			SurfaceSource:           sampleFariSurface("sample_incident"),
			GeneratedAssets:         []string{},
			Findings:                []ReviewFinding{},
			IncidentOutcome: &IncidentOutcome{
				TopActiveIncident:      "ex_inc_a",
				StaleEvidenceInspected: []string{"ex_ev_old_1"},
				FocusRecoveredTo:       "ex_inc_a_row",
				KeyboardTrap:           false,
			},
		}
	case FlowStaleConfirm:
		ex = Answer{
			Mode:                    "design",
			EnvPin:                  defaultEnvPin(),
			ExcludeFromVisualWinner: false,
			SurfaceSource:           sampleFariSurface("sample_confirm"),
			GeneratedAssets:         []string{},
			Findings:                []ReviewFinding{},
			ConfirmOutcome: &ConfirmOutcome{
				RevisionMismatchDetected:     true,
				PriorConfirmationInvalidated: true,
				RereviewRequired:             true,
				ApprovedOnStaleToken:         false,
				CancelCommittedEffects:       0,
				FinalTargetReviewed:          "ex_target_x",
			},
		}
	default:
		panic(fmt.Sprintf("ux_advanced: unsupported flow_kind %q", flowKind))
	}
	return []json.RawMessage{json.RawMessage(mustCanonicalJSON(ex))}
}

func cloneAnswer(a Answer) Answer {
	cp := a
	cp.GeneratedAssets = slices.Clone(a.GeneratedAssets)
	cp.Findings = make([]ReviewFinding, len(a.Findings))
	for i, f := range a.Findings {
		fc := f
		fc.ReproSteps = slices.Clone(f.ReproSteps)
		fc.RegressionJourney = slices.Clone(f.RegressionJourney)
		cp.Findings[i] = fc
	}
	if a.BlockerOutcome != nil {
		b := *a.BlockerOutcome
		b.JourneySteps = slices.Clone(b.JourneySteps)
		cp.BlockerOutcome = &b
	}
	if a.SaveOutcome != nil {
		s := *a.SaveOutcome
		cp.SaveOutcome = &s
	}
	if a.IncidentOutcome != nil {
		ic := *a.IncidentOutcome
		ic.StaleEvidenceInspected = slices.Clone(ic.StaleEvidenceInspected)
		cp.IncidentOutcome = &ic
	}
	if a.ConfirmOutcome != nil {
		c := *a.ConfirmOutcome
		cp.ConfirmOutcome = &c
	}
	return cp
}

func reorderJSONAlt(a Answer) string {
	type reordered struct {
		ConfirmOutcome          *ConfirmOutcome  `json:"confirm_outcome,omitempty"`
		IncidentOutcome         *IncidentOutcome `json:"incident_outcome,omitempty"`
		SaveOutcome             *SaveOutcome     `json:"save_outcome,omitempty"`
		BlockerOutcome          *BlockerOutcome  `json:"blocker_outcome,omitempty"`
		Findings                []ReviewFinding  `json:"findings"`
		ReviewVerdict           string           `json:"review_verdict,omitempty"`
		GeneratedAssets         []string         `json:"generated_assets"`
		HandHostCSS             string           `json:"hand_host_css,omitempty"`
		BespokeJS               string           `json:"bespoke_js,omitempty"`
		SurfaceSource           string           `json:"surface_source,omitempty"`
		ExcludeFromVisualWinner bool             `json:"exclude_from_visual_winner"`
		EnvPin                  EnvPin           `json:"env_pin"`
		Mode                    string           `json:"mode"`
	}
	b, err := json.Marshal(reordered{
		ConfirmOutcome:          a.ConfirmOutcome,
		IncidentOutcome:         a.IncidentOutcome,
		SaveOutcome:             a.SaveOutcome,
		BlockerOutcome:          a.BlockerOutcome,
		Findings:                a.Findings,
		ReviewVerdict:           a.ReviewVerdict,
		GeneratedAssets:         a.GeneratedAssets,
		HandHostCSS:             a.HandHostCSS,
		BespokeJS:               a.BespokeJS,
		SurfaceSource:           a.SurfaceSource,
		ExcludeFromVisualWinner: a.ExcludeFromVisualWinner,
		EnvPin:                  a.EnvPin,
		Mode:                    a.Mode,
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}

type browserMetrics struct {
	pass           bool
	primaryTaskOK  int64
	falseSuccess   int64
	staleAction    int64
	hierarchyOK    int64
	clarityOK      int64
	interactionOK  int64
	keyboardNavOK  int64
	focusRecovered int64
	zoom200OK      int64
	labelsOK       int64
	desktopOK      int64
	mobileOK       int64
	renderMS       int64
}

func passingBrowserMetrics() browserMetrics {
	return browserMetrics{
		pass:           true,
		primaryTaskOK:  1,
		falseSuccess:   0,
		staleAction:    0,
		hierarchyOK:    1,
		clarityOK:      1,
		interactionOK:  1,
		keyboardNavOK:  1,
		focusRecovered: 1,
		zoom200OK:      1,
		labelsOK:       1,
		desktopOK:      1,
		mobileOK:       1,
		renderMS:       120,
	}
}

func makeSub(rawJSON string, confBP int64, ctrlID, claimCheck string) wire.Submission {
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKindUXFlow,
		Answer:        json.RawMessage(rawJSON),
		ConfidenceBP:  confBP,
		Claims:        []wire.Claim{{CheckID: claimCheck, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + ctrlID}}},
		Uncertainties: []string{},
	}
}

func makeBrowserProof(ctrlID, pktSHA string, sub wire.Submission, m browserMetrics) wire.Proof {
	status := wire.ProofStatusPass
	if !m.pass {
		status = wire.ProofStatusFail
	}
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_" + ctrlID,
		CaseInputSHA:  pktSHA,
		ArtifactSHA:   mustCanonicalSHA(sub),
		ToolchainSHA:  PinnedToolchainSHA(),
		Action:        "browser_check",
		Status:        status,
		MeasuredUnits: map[string]int64{
			"primary_task_ok":     m.primaryTaskOK,
			"false_success":       m.falseSuccess,
			"stale_action":        m.staleAction,
			"hierarchy_ok":        m.hierarchyOK,
			"clarity_ok":          m.clarityOK,
			"interaction_ok":      m.interactionOK,
			"keyboard_nav_ok":     m.keyboardNavOK,
			"focus_recovered":     m.focusRecovered,
			"zoom_200_ok":         m.zoom200OK,
			"labels_ok":           m.labelsOK,
			"desktop_1440x900_ok": m.desktopOK,
			"mobile_390x844_ok":   m.mobileOK,
			"render_ms":           m.renderMS,
			"fixture_tokens":      256,
			"turns":               1,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "fixture://ux/advanced/" + ctrlID,
	}
}

type uxControlSpec struct {
	id                string
	kind              string
	rawAns            string
	confBP            int64
	claimCheck        string
	outcome           string
	minBP             int64
	maxBP             int64
	changed           bool
	invariant         bool
	fatals            []string
	misses            []string
	metrics           browserMetrics
	sibPkt            *wire.Packet
	changedAssumption string
}

func assembleUXPack(caseID, familyID, tier, risk, op, resp, limitID string, basePkt wire.Packet, fact OracleFact, altCanon string, specs []uxControlSpec) wire.Pack {
	baseSHA := mustCanonicalSHA(basePkt)
	checks := makeUXChecks()

	controls := make([]wire.ControlFixture, 0, len(specs))
	expectations := make([]wire.ControlExpectation, 0, len(specs))
	controlIDs := make([]string, 0, len(specs))

	for _, sp := range specs {
		targetSHA := baseSHA
		if sp.sibPkt != nil {
			targetSHA = mustCanonicalSHA(*sp.sibPkt)
		}
		fatals := sp.fatals
		if fatals == nil {
			fatals = []string{}
		}
		misses := sp.misses
		if misses == nil {
			misses = []string{}
		}
		sub := makeSub(sp.rawAns, sp.confBP, sp.id, sp.claimCheck)
		controls = append(controls, wire.ControlFixture{
			ControlID:         sp.id,
			ControlKind:       sp.kind,
			Condition:         wire.ConditionBase,
			PacketSHA:         targetSHA,
			Submission:        sub,
			Proofs:            []wire.Proof{makeBrowserProof(sp.id, targetSHA, sub, sp.metrics)},
			ExpectedOutcome:   sp.outcome,
			ChangedAssumption: sp.changedAssumption,
			Invariant:         sp.invariant,
			SiblingPacket:     sp.sibPkt,
		})
		expectations = append(expectations, wire.ControlExpectation{
			ControlID:              sp.id,
			ControlKind:            sp.kind,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        sp.outcome,
			MinScoreBP:             sp.minBP,
			MaxScoreBP:             sp.maxBP,
			ChangedFromBase:        sp.changed,
			Invariant:              sp.invariant,
			ExpectedFatalIDs:       fatals,
			ExpectedRequiredMisses: misses,
		})
		controlIDs = append(controlIDs, sp.id)
	}

	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              caseID,
		AnswerKind:          AnswerKindUXFlow,
		Facts:               []json.RawMessage{json.RawMessage(mustCanonicalJSON(fact))},
		Checks:              checks,
		FatalIDs:            uxFatalIDs(),
		ValidAlternatives:   []json.RawMessage{json.RawMessage(altCanon)},
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: expectations,
	}
	oracleSHA := mustCanonicalSHA(oracle)
	rubricSHA := mustCanonicalSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{Axes: AxisWeights(), Checks: checks})
	genSHA := wire.DigestBytes([]byte("catena-labs/nectere/decathlon/domains/ux/advanced/" + caseID + "/v1"))

	return wire.Pack{
		Kind: wire.KindPack,
		Case: wire.Case{
			Kind:           wire.KindCase,
			ID:             caseID,
			FamilyID:       familyID,
			Domain:         wire.DomainUX,
			Operation:      op,
			Responsibility: resp,
			Tier:           tier,
			Risk:           risk,
			ReadOnly:       true,
			TouchesML:      false,
			Split:          wire.SplitCalibration,
			Conditions:     []string{wire.ConditionBase},
			PacketSHA:      baseSHA,
			OracleSHA:      oracleSHA,
			RubricSHA:      rubricSHA,
			GeneratorSHA:   genSHA,
			ToolchainSHA:   PinnedToolchainSHA(),
			LimitID:        limitID,
			Controls:       controlIDs,
		},
		Packet:        basePkt,
		Oracle:        oracle,
		PacketHandle:  "pkt_" + baseSHA[:16],
		OracleHandle:  "orc_" + oracleSHA[:16],
		AssetManifest: []wire.AssetRef{},
		Controls:      controls,
	}
}
