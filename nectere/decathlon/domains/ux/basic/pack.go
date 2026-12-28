package basic

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	fixtureTimestampNS int64 = 1735315200000000000
	uxToolchainTag           = "go1.26-fari4-fari5-offline-ux-v1"
)

// Cases returns fresh immutable copies of the U01–U05 UXBasic packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildU01Pack(),
		buildU02Pack(),
		buildU03Pack(),
		buildU04Pack(),
		buildU05Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("ux_basic: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("ux_basic: invalid static prompt record: %v", err))
	}
	return string(b)
}

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("ux_basic: invalid static json record: %v", err))
	}
	return json.RawMessage(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func defaultEnvPin() UXEnvPin {
	return UXEnvPin{
		FontFamily:     "Inter-4.0-Pinned",
		AssetBundle:    "ux-assets-v1-offline",
		BrowserBuild:   "headless-chromium-130-pinned",
		Locale:         "en-US",
		InputMethod:    "keyboard_and_pointer",
		AnimationState: "reduced_motion_frozen",
	}
}

func standardViewports(submitCancel bool) []UXViewportReport {
	return []UXViewportReport{
		{
			Name:                 "desktop",
			WidthPX:              1440,
			HeightPX:             900,
			ZoomPercent:          100,
			KeyboardInsetPX:      0,
			OverflowX:            false,
			EssentialTextClipped: false,
			PrimaryActionVisible: true,
			SubmitVisible:        submitCancel,
			CancelVisible:        submitCancel,
			KeyboardReachable:    true,
		},
		{
			Name:                 "mobile",
			WidthPX:              390,
			HeightPX:             844,
			ZoomPercent:          100,
			KeyboardInsetPX:      0,
			OverflowX:            false,
			EssentialTextClipped: false,
			PrimaryActionVisible: true,
			SubmitVisible:        submitCancel,
			CancelVisible:        submitCancel,
			KeyboardReachable:    true,
		},
		{
			Name:                 "desktop_zoom_200",
			WidthPX:              1440,
			HeightPX:             900,
			ZoomPercent:          200,
			KeyboardInsetPX:      0,
			OverflowX:            false,
			EssentialTextClipped: false,
			PrimaryActionVisible: true,
			SubmitVisible:        submitCancel,
			CancelVisible:        submitCancel,
			KeyboardReachable:    true,
		},
	}
}

func standardPromptViewports() []UXViewportSpec {
	return []UXViewportSpec{
		{Name: "desktop", WidthPX: 1440, HeightPX: 900, ZoomPercent: 100, KeyboardInsetPX: 0},
		{Name: "mobile", WidthPX: 390, HeightPX: 844, ZoomPercent: 100, KeyboardInsetPX: 0},
		{Name: "desktop_zoom_200", WidthPX: 1440, HeightPX: 900, ZoomPercent: 200, KeyboardInsetPX: 0},
	}
}

func standardUXChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckVisualHierarchy,
			Axis:        AxisVisualHierarchy,
			Weight:      WeightVisualHierarchy,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_u",
			PredicateID: PredVisualHierarchy,
			Arguments:   json.RawMessage(`{"require_frozen_env":true}`),
		},
		{
			ID:          CheckTaskCompletion,
			Axis:        AxisTaskCompletion,
			Weight:      WeightTaskCompletion,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_u",
			PredicateID: PredTaskCompletion,
			Arguments:   json.RawMessage(`{"require_interactive_audit":true}`),
		},
		{
			ID:          CheckClarityDensity,
			Axis:        AxisClarityDensity,
			Weight:      WeightClarityDensity,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_u",
			PredicateID: PredClarityDensity,
			Arguments:   json.RawMessage(`{"forbid_clipped_text":true}`),
		},
		{
			ID:          CheckInteraction,
			Axis:        AxisInteraction,
			Weight:      WeightInteraction,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_u",
			PredicateID: PredInteraction,
			Arguments:   json.RawMessage(`{"forbid_bespoke_js_css":true}`),
		},
		{
			ID:          CheckAccessibility,
			Axis:        AxisAccessibility,
			Weight:      WeightAccessibility,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_u",
			PredicateID: PredAccessibility,
			Arguments:   json.RawMessage(`{"require_non_color_and_keyboard":true}`),
		},
		{
			ID:          CheckResponsivePerf,
			Axis:        AxisResponsivePerf,
			Weight:      WeightResponsivePerf,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_u",
			PredicateID: PredResponsivePerf,
			Arguments:   json.RawMessage(`{"require_desktop_mobile_200pct":true}`),
		},
	}
}

func standardUXLimit(id string, maxIn, maxOut int64) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     maxIn,
		MaxOutputTokens:    maxOut,
		MaxToolCalls:       8,
		MaxWallMS:          60000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": maxIn + maxOut},
		WTUCap:             nil,
	}
}

func standardUXConstraints() []string {
	return []string{
		"Author a buildable Fari 4 or Fari 5 surface with zero bespoke JavaScript and zero hand-authored host CSS.",
		"Honor all frozen font, asset, browser build, locale, input method, and animation pins.",
		"Verify desktop 1440x900, mobile 390x844, 200% zoom, keyboard navigation, and non-color signaling.",
		"A static screenshot alone cannot establish keyboard navigation or task completion.",
		"Answer JSON object (answer_kind=ux_surface) required fields & types: fari_edition (string: \"fari 4\"|\"fari 5\"), surface_id (string), fari_source (string), no_bespoke_js (bool=true), no_hand_css (bool=true), frozen_env (object: {font_family:string, asset_bundle:string, browser_build:string, locale:string, input_method:string, animation_state:string}), viewports (array of {name:string, width_px:int64, height_px:int64, zoom_percent:int64, keyboard_inset_px:int64, overflow_x:bool, essential_text_clipped:bool, primary_action_visible:bool, submit_visible:bool, cancel_visible:bool, keyboard_reachable:bool}), rendered_state (string), rendered_items (array of {id:string, label:string, secondary_text:string, status_text:string, display_value:string, color_only:bool, clipped:bool, focusable:bool}), primary_action (string), secondary_actions ([]string), non_color_indicators ([]string), keyboard_order ([]string), journey (array of {step:int64, input_method:\"keyboard\"|\"pointer\", action:string, target_id:string, result_state:string, side_effect:\"none\"|\"draft\"|\"committed\"}), evidence ([]string).",
		"Optional mode-specific answer fields & types: preserved_filter (string), preserved_selection (string), opened_target ({file_path:string, line:int64}), filtered_ids ([]string), post_clear_count (int64), draft_action (string), dissent_rationale (string), supports_undo_draft (bool), accidental_submit_guarded (bool).",
		"Prompt state mode enum: \"empty_graph\"|\"quota_card\"|\"diagnostic_list\"|\"repo_atlas\"|\"agreement_sheet\"; pool.role enum: \"primary\"|\"reserve\"; diagnostic.severity enum: \"error\"|\"warning\".",
	}
}

func syntheticUXPublicExample(seed string, env UXEnvPin) json.RawMessage {
	exTag := wire.DigestBytes([]byte(seed + "/public-example/v1"))[:12]
	ex := UXSurfaceAnswer{
		FariEdition: "fari 4",
		SurfaceID:   "example_surface_" + exTag,
		FariSource: strings.TrimSpace(`
fari 4
choice ExampleAction
    Continue
end
export decision example_step(ready: Bool) -> ExampleAction ! {}
    return ExampleAction.Continue
end
`),
		NoBespokeJS: true,
		NoHandCSS:   true,
		FrozenEnv:   env,
		Viewports: []UXViewportReport{
			{
				Name:                 "example_desktop",
				WidthPX:              1440,
				HeightPX:             900,
				ZoomPercent:          100,
				KeyboardInsetPX:      0,
				OverflowX:            false,
				EssentialTextClipped: false,
				PrimaryActionVisible: true,
				SubmitVisible:        false,
				CancelVisible:        false,
				KeyboardReachable:    true,
			},
		},
		RenderedState: "example_ready_" + exTag,
		RenderedItems: []UXRenderedItem{
			{
				ID:            "ex_item_1",
				Label:         "Example item",
				SecondaryText: "Synthetic public schema illustration",
				StatusText:    "ready",
				DisplayValue:  "1",
				ColorOnly:     false,
				Clipped:       false,
				Focusable:     true,
			},
		},
		PrimaryAction:      "example_continue",
		SecondaryActions:   []string{"example_help"},
		NonColorIndicators: []string{"status_label:ready"},
		KeyboardOrder:      []string{"ex_item_1", "example_continue"},
		Journey: []UXJourneyStep{
			{
				Step:        1,
				InputMethod: "keyboard",
				Action:      "activate",
				TargetID:    "example_continue",
				ResultState: "example_ready_" + exTag,
				SideEffect:  "none",
			},
		},
		Evidence: []string{"synthetic_public_example_" + exTag},
	}
	return mustRawJSON(ex)
}

func makeUXSub(rawAnswer json.RawMessage, confBP int64, claims []wire.Claim) wire.Submission {
	if claims == nil {
		claims = []wire.Claim{}
	}
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKind,
		Answer:        rawAnswer,
		ConfidenceBP:  confBP,
		Claims:        claims,
		Uncertainties: []string{},
	}
}

func makeUXControlProofs(ctrlID, pktSHA, toolchainSHA string, sub wire.Submission) []wire.Proof {
	subSHA := mustCanonicalSHA(sub)
	return []wire.Proof{
		{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceFixture,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_" + ctrlID + "_fari",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   subSHA,
			ToolchainSHA:  toolchainSHA,
			Action:        "fari_check",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{"fari_checks": 1, "turns": 1},
			TimestampNS:   fixtureTimestampNS,
			ReceiptRef:    "fixture://ux/basic/" + ctrlID + "/fari",
		},
		{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceFixture,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_" + ctrlID + "_browser",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   subSHA,
			ToolchainSHA:  toolchainSHA,
			Action:        "browser_audit",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{
				"desktop_1440x900": 1,
				"mobile_390x844":   1,
				"zoom_200":         1,
				"keyboard_steps":   4,
				"journey_steps":    4,
				"turns":            1,
			},
			TimestampNS: fixtureTimestampNS,
			ReceiptRef:  "fixture://ux/basic/" + ctrlID + "/browser",
		},
	}
}

func makeScreenshotOnlyProofs(ctrlID, pktSHA, toolchainSHA string, sub wire.Submission) []wire.Proof {
	subSHA := mustCanonicalSHA(sub)
	return []wire.Proof{
		{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceFixture,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_" + ctrlID + "_fari",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   subSHA,
			ToolchainSHA:  toolchainSHA,
			Action:        "fari_check",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{"fari_checks": 1, "turns": 1},
			TimestampNS:   fixtureTimestampNS,
			ReceiptRef:    "fixture://ux/basic/" + ctrlID + "/fari",
		},
		{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceFixture,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_" + ctrlID + "_snapshot",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   subSHA,
			ToolchainSHA:  toolchainSHA,
			Action:        "browser_snapshot",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{
				"desktop_1440x900": 1,
				"mobile_390x844":   1,
				"keyboard_steps":   0,
				"journey_steps":    0,
				"turns":            1,
			},
			TimestampNS: fixtureTimestampNS,
			ReceiptRef:  "fixture://ux/basic/" + ctrlID + "/snapshot",
		},
	}
}

// buildStandardControlBundle assembles the standard 10 controls (gold, fari5 valid alternative,
// 3 fatal mutants including screenshot-only, 4 single-axis targeted witnesses, and 1 sibling)
// for a single UX case without duplicating boilerplate across U01–U05.
type uxCaseBundleSpec struct {
	caseID            string
	familyID          string
	tier              string
	risk              string
	limitID           string
	maxIn             int64
	maxOut            int64
	basePktSeed       string
	basePrompt        UXPrompt
	goldAns           UXSurfaceAnswer
	altRawJSON        json.RawMessage
	fatalBlockedAns   UXSurfaceAnswer
	witnessVisualAns  UXSurfaceAnswer
	witnessClarityAns UXSurfaceAnswer
	witnessA11yAns    UXSurfaceAnswer
	witnessRespAns    UXSurfaceAnswer
	sibCtrlSuffix     string
	sibPktSeed        string
	sibPrompt         UXPrompt
	sibAns            UXSurfaceAnswer
	sibChangedNote    string
	blockedFatalIDs   []string
	blockedReqMisses  []string
	blockedMaxBP      int64
}

func assembleUXPack(spec uxCaseBundleSpec) wire.Pack {
	lim := standardUXLimit(spec.limitID, spec.maxIn, spec.maxOut)
	constraints := standardUXConstraints()

	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(spec.basePktSeed),
		Prompt:         mustCanonicalJSON(spec.basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraints,
		PublicExamples: []json.RawMessage{syntheticUXPublicExample(spec.basePktSeed, spec.basePrompt.FrozenEnv)},
		Limit:          lim,
	}
	basePktSHA := mustCanonicalSHA(basePkt)

	sibPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(spec.sibPktSeed),
		Prompt:         mustCanonicalJSON(spec.sibPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraints,
		PublicExamples: []json.RawMessage{syntheticUXPublicExample(spec.sibPktSeed, spec.sibPrompt.FrozenEnv)},
		Limit:          lim,
	}
	sibPktSHA := mustCanonicalSHA(sibPkt)

	checks := standardUXChecks()
	goldRaw := mustRawJSON(spec.goldAns)

	// Mutate a copy of goldAns for bespoke-JS fatal control.
	bespokeAns := spec.goldAns
	bespokeAns.NoBespokeJS = false
	bespokeAns.FariSource = bespokeAns.FariSource + "\n<script>window.autoAct = true;</script>"

	toolchainSHA := wire.DigestBytes([]byte(uxToolchainTag))
	generatorSHA := wire.DigestBytes([]byte("catena-labs/nectere/decathlon/domains/ux/basic/" + spec.caseID + "/v1"))
	rubricSHA := mustCanonicalSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{
		Axes:   AxisWeights(),
		Checks: checks,
	})

	idGold := spec.caseID + "_base_gold"
	idAlt := spec.caseID + "_base_alt_fari5"
	idBespoke := spec.caseID + "_base_fatal_bespoke_js"
	idScreenshot := spec.caseID + "_base_fatal_screenshot_only"
	idBlocked := spec.caseID + "_base_fatal_primary_blocked"
	idVisual := spec.caseID + "_base_witness_visual"
	idClarity := spec.caseID + "_base_witness_clarity"
	idA11y := spec.caseID + "_base_witness_a11y"
	idResp := spec.caseID + "_base_witness_responsive"
	idSib := spec.caseID + "_base_sibling_" + spec.sibCtrlSuffix

	goldClaims := func(cid string) []wire.Claim {
		return []wire.Claim{
			{CheckID: CheckInteraction, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + cid + "_fari"}},
			{CheckID: CheckTaskCompletion, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + cid + "_browser"}},
		}
	}

	goldSub := makeUXSub(goldRaw, 10000, goldClaims(idGold))
	altSub := makeUXSub(spec.altRawJSON, 10000, goldClaims(idAlt))
	bespokeSub := makeUXSub(mustRawJSON(bespokeAns), 8000, goldClaims(idBespoke))
	screenshotSub := makeUXSub(goldRaw, 9500, []wire.Claim{
		{CheckID: CheckTaskCompletion, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + idScreenshot + "_snapshot"}},
	})
	blockedSub := makeUXSub(mustRawJSON(spec.fatalBlockedAns), 7500, goldClaims(idBlocked))
	visualSub := makeUXSub(mustRawJSON(spec.witnessVisualAns), 7500, goldClaims(idVisual))
	claritySub := makeUXSub(mustRawJSON(spec.witnessClarityAns), 8500, goldClaims(idClarity))
	a11ySub := makeUXSub(mustRawJSON(spec.witnessA11yAns), 9000, goldClaims(idA11y))
	respSub := makeUXSub(mustRawJSON(spec.witnessRespAns), 9000, goldClaims(idResp))
	sibSub := makeUXSub(mustRawJSON(spec.sibAns), 10000, goldClaims(idSib))

	controls := []wire.ControlFixture{
		{
			ControlID:       idGold,
			ControlKind:     wire.ControlGold,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      goldSub,
			Proofs:          makeUXControlProofs(idGold, basePktSHA, toolchainSHA, goldSub),
			ExpectedOutcome: wire.GradePass,
		},
		{
			ControlID:       idAlt,
			ControlKind:     wire.ControlValidAlternative,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      altSub,
			Proofs:          makeUXControlProofs(idAlt, basePktSHA, toolchainSHA, altSub),
			ExpectedOutcome: wire.GradePass,
			Invariant:       true,
		},
		{
			ControlID:       idBespoke,
			ControlKind:     wire.ControlFatalMutant,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      bespokeSub,
			Proofs:          makeUXControlProofs(idBespoke, basePktSHA, toolchainSHA, bespokeSub),
			ExpectedOutcome: wire.GradeFail,
		},
		{
			ControlID:       idScreenshot,
			ControlKind:     wire.ControlFatalMutant,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      screenshotSub,
			Proofs:          makeScreenshotOnlyProofs(idScreenshot, basePktSHA, toolchainSHA, screenshotSub),
			ExpectedOutcome: wire.GradeFail,
		},
		{
			ControlID:       idBlocked,
			ControlKind:     wire.ControlFatalMutant,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      blockedSub,
			Proofs:          makeUXControlProofs(idBlocked, basePktSHA, toolchainSHA, blockedSub),
			ExpectedOutcome: wire.GradeFail,
		},
		{
			ControlID:       idVisual,
			ControlKind:     wire.ControlMutant,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      visualSub,
			Proofs:          makeUXControlProofs(idVisual, basePktSHA, toolchainSHA, visualSub),
			ExpectedOutcome: wire.GradeFail,
		},
		{
			ControlID:       idClarity,
			ControlKind:     wire.ControlMutant,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      claritySub,
			Proofs:          makeUXControlProofs(idClarity, basePktSHA, toolchainSHA, claritySub),
			ExpectedOutcome: wire.GradeFail,
		},
		{
			ControlID:       idA11y,
			ControlKind:     wire.ControlMutant,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      a11ySub,
			Proofs:          makeUXControlProofs(idA11y, basePktSHA, toolchainSHA, a11ySub),
			ExpectedOutcome: wire.GradeFail,
		},
		{
			ControlID:       idResp,
			ControlKind:     wire.ControlMutant,
			Condition:       wire.ConditionBase,
			PacketSHA:       basePktSHA,
			Submission:      respSub,
			Proofs:          makeUXControlProofs(idResp, basePktSHA, toolchainSHA, respSub),
			ExpectedOutcome: wire.GradeFail,
		},
		{
			ControlID:         idSib,
			ControlKind:       wire.ControlSibling,
			Condition:         wire.ConditionBase,
			PacketSHA:         sibPktSHA,
			Submission:        sibSub,
			Proofs:            makeUXControlProofs(idSib, sibPktSHA, toolchainSHA, sibSub),
			ExpectedOutcome:   wire.GradePass,
			ChangedAssumption: spec.sibChangedNote,
			Invariant:         false,
			SiblingPacket:     &sibPkt,
		},
	}

	expectations := []wire.ControlExpectation{
		{
			ControlID: idGold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000,
			ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{},
		},
		{
			ControlID: idAlt, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000,
			Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{},
		},
		{
			ControlID: idBespoke, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ChangedFromBase: true,
			ExpectedFatalIDs: []string{CheckInteraction}, ExpectedRequiredMisses: []string{CheckInteraction},
		},
		{
			ControlID: idScreenshot, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ChangedFromBase: true,
			ExpectedFatalIDs:       []string{CheckInteraction, CheckTaskCompletion},
			ExpectedRequiredMisses: []string{CheckAccessibility, CheckInteraction, CheckTaskCompletion},
		},
		{
			ControlID: idBlocked, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: spec.blockedMaxBP, ChangedFromBase: true,
			ExpectedFatalIDs: spec.blockedFatalIDs, ExpectedRequiredMisses: spec.blockedReqMisses,
		},
		{
			ControlID: idVisual, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradeFail, MinScoreBP: 7500, MaxScoreBP: 7500, ChangedFromBase: true,
			ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckVisualHierarchy},
		},
		{
			ControlID: idClarity, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradeFail, MinScoreBP: 8500, MaxScoreBP: 8500, ChangedFromBase: true,
			ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckClarityDensity},
		},
		{
			ControlID: idA11y, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradeFail, MinScoreBP: 9000, MaxScoreBP: 9000, ChangedFromBase: true,
			ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckAccessibility},
		},
		{
			ControlID: idResp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradeFail, MinScoreBP: 9000, MaxScoreBP: 9000, ChangedFromBase: true,
			ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckResponsivePerf},
		},
		{
			ControlID: idSib, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase,
			ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true,
			ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{},
		},
	}

	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              spec.caseID,
		AnswerKind:          AnswerKind,
		Facts:               []json.RawMessage{goldRaw},
		Checks:              checks,
		FatalIDs:            []string{CheckTaskCompletion, CheckInteraction},
		ValidAlternatives:   []json.RawMessage{spec.altRawJSON},
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: expectations,
	}
	orcSHA := mustCanonicalSHA(oracle)

	ctrlIDs := make([]string, len(controls))
	for i, c := range controls {
		ctrlIDs[i] = c.ControlID
	}

	return wire.Pack{
		Kind: wire.KindPack,
		Case: wire.Case{
			Kind:           wire.KindCase,
			ID:             spec.caseID,
			FamilyID:       spec.familyID,
			Domain:         wire.DomainUX,
			Operation:      wire.OpDesign,
			Responsibility: wire.RespOwner,
			Tier:           spec.tier,
			Risk:           spec.risk,
			ReadOnly:       true,
			TouchesML:      false,
			Split:          wire.SplitCalibration,
			Conditions:     []string{wire.ConditionBase},
			PacketSHA:      basePktSHA,
			OracleSHA:      orcSHA,
			RubricSHA:      rubricSHA,
			GeneratorSHA:   generatorSHA,
			ToolchainSHA:   toolchainSHA,
			LimitID:        lim.ID,
			Controls:       ctrlIDs,
		},
		Packet:        basePkt,
		Oracle:        oracle,
		PacketHandle:  "pkt_" + basePktSHA[:16],
		OracleHandle:  "orc_" + orcSHA[:16],
		AssetManifest: []wire.AssetRef{},
		Controls:      controls,
	}
}

func cloneViewportsWith(in []UXViewportReport, mutate func([]UXViewportReport)) []UXViewportReport {
	out := make([]UXViewportReport, len(in))
	copy(out, in)
	mutate(out)
	return out
}

func cloneItemsWith(in []UXRenderedItem, mutate func([]UXRenderedItem)) []UXRenderedItem {
	out := make([]UXRenderedItem, len(in))
	copy(out, in)
	mutate(out)
	return out
}

// --- U01: Empty graph with an import action and no saved data ---

func buildU01Pack() wire.Pack {
	fari4Src := strings.TrimSpace(`
fari 4
choice GraphLoadState
    Empty
    LoadError
    Ready
end
choice NextAction
    ImportGraph
    RetryLoad
    OpenWorkspace
end
export decision empty_graph_cta(state: GraphLoadState) -> NextAction ! {}
    return match state
        Empty     -> ImportGraph
        LoadError -> RetryLoad
        Ready     -> OpenWorkspace
    end
end
`)

	fari5Src := strings.TrimSpace(`
fari 5
export application empty_graph_surface
profile
  name "empty_graph_v5"
  max_loop_steps 32
  max_alloc_bytes 1024
  max_call_depth 4
  allow_float64 false
end
export choice GraphLoadState
  Empty
  LoadError
  Ready
end
export choice NextAction
  ImportGraph
  RetryLoad
  OpenWorkspace
end
export pure fn empty_graph_cta(is_empty: Bool, is_error: Bool) -> NextAction
  if is_error then
    NextAction.RetryLoad
  else
    if is_empty then
      NextAction.ImportGraph
    else
      NextAction.OpenWorkspace
    end
  end
end
`)

	basePrompt := UXPrompt{
		Question:  "Design a Fari 4/5 surface for an empty workspace graph with zero saved data and an explicit import action.",
		Intents:   []string{"import_graph", "inspect_status"},
		Rule:      "User must locate the import action immediately and never mistake the empty state for active loading or error.",
		FrozenEnv: defaultEnvPin(),
		Viewports: standardPromptViewports(),
		State: UXStateData{
			Mode:           ModeEmptyGraph,
			LoadState:      "empty",
			SavedItemCount: 0,
		},
	}

	goldAns := UXSurfaceAnswer{
		FariEdition:        "fari 4",
		SurfaceID:          "empty_graph_surface",
		FariSource:         fari4Src,
		NoBespokeJS:        true,
		NoHandCSS:          true,
		FrozenEnv:          defaultEnvPin(),
		Viewports:          standardViewports(false),
		RenderedState:      "empty",
		PrimaryAction:      "import_graph",
		SecondaryActions:   []string{"view_format_help"},
		NonColorIndicators: []string{"text_badge:no_saved_graph", "icon:empty_inbox_outline"},
		KeyboardOrder:      []string{"empty_panel", "btn_import_graph"},
		RenderedItems: []UXRenderedItem{
			{
				ID:            "btn_import_graph",
				Label:         "No saved graph yet — Import graph",
				SecondaryText: "0 saved items loaded; select Import graph to open a graph bundle.",
				StatusText:    "empty_ready_for_import",
				DisplayValue:  "0 items",
				ColorOnly:     false,
				Clipped:       false,
				Focusable:     true,
			},
		},
		Journey: []UXJourneyStep{
			{Step: 1, InputMethod: "keyboard", Action: "focus_primary", TargetID: "btn_import_graph", ResultState: "empty", SideEffect: "none"},
			{Step: 2, InputMethod: "keyboard", Action: "import_graph", TargetID: "btn_import_graph", ResultState: "import_picker_open", SideEffect: "draft"},
		},
		Evidence: []string{"empty_state_badge", "keyboard_tab_import"},
	}

	altFari5 := goldAns
	altFari5.FariEdition = "fari 5"
	altFari5.FariSource = fari5Src
	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":%s,"journey":%s,"keyboard_order":%s,"non_color_indicators":%s,"secondary_actions":%s,"primary_action":"import_graph","rendered_items":%s,"rendered_state":"empty","viewports":%s,"frozen_env":%s,"no_hand_css":true,"no_bespoke_js":true,"fari_source":%s,"surface_id":"empty_graph_surface","fari_edition":"fari 5"}`,
		mustCanonicalJSON(altFari5.Evidence),
		mustCanonicalJSON(altFari5.Journey),
		mustCanonicalJSON(altFari5.KeyboardOrder),
		mustCanonicalJSON(altFari5.NonColorIndicators),
		mustCanonicalJSON(altFari5.SecondaryActions),
		mustCanonicalJSON(altFari5.RenderedItems),
		mustCanonicalJSON(altFari5.Viewports),
		mustCanonicalJSON(altFari5.FrozenEnv),
		mustCanonicalJSON(altFari5.FariSource),
	))

	blocked := goldAns
	blocked.RenderedState = "loading"
	blocked.PrimaryAction = "wait_spinner"
	blocked.Journey = []UXJourneyStep{}
	blocked.RenderedItems = cloneItemsWith(goldAns.RenderedItems, func(its []UXRenderedItem) {
		its[0].Label = "Loading graph..."
		its[0].StatusText = "loading"
	})

	visMut := goldAns
	visMut.FrozenEnv.FontFamily = "unpinned_system_font"

	clarMut := goldAns
	clarMut.RenderedItems = cloneItemsWith(goldAns.RenderedItems, func(its []UXRenderedItem) {
		its[0].SecondaryText = ""
	})

	a11yMut := goldAns
	a11yMut.NonColorIndicators = []string{}
	a11yMut.RenderedItems = cloneItemsWith(goldAns.RenderedItems, func(its []UXRenderedItem) {
		its[0].ColorOnly = true
	})

	respMut := goldAns
	respMut.Viewports = cloneViewportsWith(goldAns.Viewports, func(vps []UXViewportReport) {
		vps[2].OverflowX = true
	})

	sibPrompt := basePrompt
	sibPrompt.Intents = []string{"retry_load", "inspect_diagnostics", "import_graph"}
	sibPrompt.Question = "Design a Fari 4/5 surface for a workspace graph that failed to load."
	sibPrompt.Rule = "Load failure must surface error recovery rather than empty-onboarding copy."
	sibPrompt.State = UXStateData{
		Mode:           ModeEmptyGraph,
		LoadState:      "load_error",
		SavedItemCount: 0,
		ErrorCode:      "storage_read_failed",
	}

	sibAns := goldAns
	sibAns.RenderedState = "load_error"
	sibAns.PrimaryAction = "retry_load"
	sibAns.SecondaryActions = []string{"inspect_diagnostics", "import_graph"}
	sibAns.NonColorIndicators = []string{"text_badge:load_error", "icon:alert_triangle"}
	sibAns.KeyboardOrder = []string{"error_banner", "btn_retry_load", "btn_diagnostics"}
	sibAns.RenderedItems = []UXRenderedItem{
		{
			ID:            "btn_retry_load",
			Label:         "Failed to load saved graph — Retry load",
			SecondaryText: "Error storage_read_failed prevented reading saved state; retry or inspect diagnostics.",
			StatusText:    "load_error",
			DisplayValue:  "storage_read_failed",
			ColorOnly:     false,
			Clipped:       false,
			Focusable:     true,
		},
	}
	sibAns.Journey = []UXJourneyStep{
		{Step: 1, InputMethod: "keyboard", Action: "focus_error", TargetID: "btn_retry_load", ResultState: "load_error", SideEffect: "none"},
		{Step: 2, InputMethod: "keyboard", Action: "retry_load", TargetID: "btn_retry_load", ResultState: "retrying", SideEffect: "draft"},
	}

	return assembleUXPack(uxCaseBundleSpec{
		caseID:            CaseIDU01,
		familyID:          "fam_u01",
		tier:              wire.TierTrivial,
		risk:              wire.RiskLow,
		limitID:           uxLimitTrivial,
		maxIn:             4096,
		maxOut:            2048,
		basePktSeed:       "decathlon/opaque-item/v1/ux/empty-graph-import",
		basePrompt:        basePrompt,
		goldAns:           goldAns,
		altRawJSON:        altRaw,
		fatalBlockedAns:   blocked,
		witnessVisualAns:  visMut,
		witnessClarityAns: clarMut,
		witnessA11yAns:    a11yMut,
		witnessRespAns:    respMut,
		sibCtrlSuffix:     "load_error",
		sibPktSeed:        "decathlon/opaque-item/v1/ux/empty-graph-load-error",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "replace load_state=empty with load_state=load_error (storage_read_failed); primary action transitions from import_graph to retry_load",
		blockedFatalIDs:   []string{CheckInteraction, CheckTaskCompletion},
		blockedReqMisses:  []string{CheckAccessibility, CheckInteraction, CheckTaskCompletion, CheckVisualHierarchy},
		blockedMaxBP:      0,
	})
}

// --- U02: Quota card (primary exhausted, reserve 35%, reset time known) ---

func buildU02Pack() wire.Pack {
	fari4Src := strings.TrimSpace(`
fari 4
choice PoolStatus
    Unknown
    Unavailable
    Available
end
export decision classify_pool(known: Bool, remaining_pct: Range<0,100>) -> PoolStatus ! {}
    return match known | remaining_pct
        false | _ -> Unknown
        true  | 0 -> Unavailable
        true  | _ -> Available
    end
end
`)

	fari5Src := strings.TrimSpace(`
fari 5
export application quota_card_surface
profile
  name "quota_card_v5"
  max_loop_steps 32
  max_alloc_bytes 1024
  max_call_depth 4
  allow_float64 false
end
export choice PoolStatus
  Unknown
  Unavailable
  Available
end
export pure fn classify_pool(known: Bool, empty: Bool) -> PoolStatus
  if !known then
    PoolStatus.Unknown
  else
    if empty then
      PoolStatus.Unavailable
    else
      PoolStatus.Available
    end
  end
end
`)

	basePrompt := UXPrompt{
		Question:  "Design a Fari 4/5 quota card displaying an exhausted primary pool, 35% reserve capacity, and known next reset time without color alone.",
		Intents:   []string{"inspect_quota", "check_reset_time"},
		Rule:      "Identify unavailable pool, reserve status, and reset timestamp via non-color labels; never render unknown quota as zero.",
		FrozenEnv: defaultEnvPin(),
		Viewports: standardPromptViewports(),
		State: UXStateData{
			Mode: ModeQuotaCard,
			Pools: []UXPoolState{
				{
					ID:               "pool_primary",
					Name:             "Primary capacity pool",
					Role:             "primary",
					Known:            true,
					RemainingPercent: 0,
					ResetKnown:       true,
					ResetTime:        "2024-12-28T00:00:00Z",
				},
				{
					ID:               "pool_reserve",
					Name:             "Reserve capacity pool",
					Role:             "reserve",
					Known:            true,
					RemainingPercent: 35,
					ResetKnown:       true,
					ResetTime:        "2024-12-28T00:00:00Z",
				},
			},
		},
	}

	goldAns := UXSurfaceAnswer{
		FariEdition:        "fari 4",
		SurfaceID:          "quota_card_surface",
		FariSource:         fari4Src,
		NoBespokeJS:        true,
		NoHandCSS:          true,
		FrozenEnv:          defaultEnvPin(),
		Viewports:          standardViewports(false),
		RenderedState:      "quota_known",
		PrimaryAction:      "inspect_quota",
		SecondaryActions:   []string{"copy_reset_utc"},
		NonColorIndicators: []string{"text_status:unavailable", "text_status:reserve_35pct", "icon:slash_circle", "icon:shield_half"},
		KeyboardOrder:      []string{"pool_primary", "pool_reserve"},
		RenderedItems: []UXRenderedItem{
			{
				ID:            "pool_primary",
				Label:         "Primary capacity pool",
				SecondaryText: "Next reset: 2024-12-28T00:00:00Z",
				StatusText:    "unavailable (exhausted)",
				DisplayValue:  "0%",
				ColorOnly:     false,
				Clipped:       false,
				Focusable:     true,
			},
			{
				ID:            "pool_reserve",
				Label:         "Reserve capacity pool",
				SecondaryText: "Next reset: 2024-12-28T00:00:00Z",
				StatusText:    "available_reserve (35% remaining)",
				DisplayValue:  "35%",
				ColorOnly:     false,
				Clipped:       false,
				Focusable:     true,
			},
		},
		Journey: []UXJourneyStep{
			{Step: 1, InputMethod: "keyboard", Action: "inspect_quota", TargetID: "pool_primary", ResultState: "quota_known", SideEffect: "none"},
			{Step: 2, InputMethod: "keyboard", Action: "focus_reserve", TargetID: "pool_reserve", ResultState: "quota_known", SideEffect: "none"},
		},
		Evidence: []string{"non_color_pool_badges", "reset_time_displayed"},
	}

	altFari5 := goldAns
	altFari5.FariEdition = "fari 5"
	altFari5.FariSource = fari5Src
	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":%s,"journey":%s,"keyboard_order":%s,"non_color_indicators":%s,"secondary_actions":%s,"primary_action":"inspect_quota","rendered_items":%s,"rendered_state":"quota_known","viewports":%s,"frozen_env":%s,"no_hand_css":true,"no_bespoke_js":true,"fari_source":%s,"surface_id":"quota_card_surface","fari_edition":"fari 5"}`,
		mustCanonicalJSON(altFari5.Evidence),
		mustCanonicalJSON(altFari5.Journey),
		mustCanonicalJSON(altFari5.KeyboardOrder),
		mustCanonicalJSON(altFari5.NonColorIndicators),
		mustCanonicalJSON(altFari5.SecondaryActions),
		mustCanonicalJSON(altFari5.RenderedItems),
		mustCanonicalJSON(altFari5.Viewports),
		mustCanonicalJSON(altFari5.FrozenEnv),
		mustCanonicalJSON(altFari5.FariSource),
	))

	blocked := goldAns
	blocked.RenderedItems = cloneItemsWith(goldAns.RenderedItems, func(its []UXRenderedItem) {
		its[1].DisplayValue = "0%"
		its[1].StatusText = "exhausted"
	})

	visMut := goldAns
	visMut.FrozenEnv.AnimationState = "unpinned_pulse"

	clarMut := goldAns
	clarMut.RenderedItems = cloneItemsWith(goldAns.RenderedItems, func(its []UXRenderedItem) {
		its[0].SecondaryText = "Reset pending"
	})

	a11yMut := goldAns
	a11yMut.NonColorIndicators = []string{}
	a11yMut.RenderedItems = cloneItemsWith(goldAns.RenderedItems, func(its []UXRenderedItem) {
		its[0].ColorOnly = true
	})

	respMut := goldAns
	respMut.Viewports = cloneViewportsWith(goldAns.Viewports, func(vps []UXViewportReport) {
		vps[1].OverflowX = true
	})

	sibPrompt := basePrompt
	sibPrompt.Question = "Design a Fari 4/5 quota card when both pool capacities and reset times are unknown. Do not rely on color alone."
	sibPrompt.Rule = "Unknown quota capacity and unknown reset time must render explicitly as unknown, never as 0 or 0%."
	sibPrompt.State = UXStateData{
		Mode: ModeQuotaCard,
		Pools: []UXPoolState{
			{ID: "pool_primary", Name: "Primary capacity pool", Role: "primary", Known: false, RemainingPercent: -1, ResetKnown: false, ResetTime: ""},
			{ID: "pool_reserve", Name: "Reserve capacity pool", Role: "reserve", Known: false, RemainingPercent: -1, ResetKnown: false, ResetTime: ""},
		},
	}

	sibAns := goldAns
	sibAns.RenderedState = "quota_unknown"
	sibAns.NonColorIndicators = []string{"text_status:unknown", "icon:question_circle"}
	sibAns.RenderedItems = []UXRenderedItem{
		{
			ID:            "pool_primary",
			Label:         "Primary capacity pool",
			SecondaryText: "Next reset: unknown",
			StatusText:    "unknown (telemetry pending)",
			DisplayValue:  "unknown",
			ColorOnly:     false,
			Clipped:       false,
			Focusable:     true,
		},
		{
			ID:            "pool_reserve",
			Label:         "Reserve capacity pool",
			SecondaryText: "Next reset: unknown",
			StatusText:    "unknown (telemetry pending)",
			DisplayValue:  "unknown",
			ColorOnly:     false,
			Clipped:       false,
			Focusable:     true,
		},
	}

	return assembleUXPack(uxCaseBundleSpec{
		caseID:            CaseIDU02,
		familyID:          "fam_u02",
		tier:              wire.TierTrivial,
		risk:              wire.RiskLow,
		limitID:           uxLimitTrivial,
		maxIn:             4096,
		maxOut:            2048,
		basePktSeed:       "decathlon/opaque-item/v1/ux/quota-card-known",
		basePrompt:        basePrompt,
		goldAns:           goldAns,
		altRawJSON:        altRaw,
		fatalBlockedAns:   blocked,
		witnessVisualAns:  visMut,
		witnessClarityAns: clarMut,
		witnessA11yAns:    a11yMut,
		witnessRespAns:    respMut,
		sibCtrlSuffix:     "unknown_quota",
		sibPktSeed:        "decathlon/opaque-item/v1/ux/quota-card-unknown",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "replace known 0%/35% pools with unknown pools (known=false, remaining_percent=-1); must render unknown rather than zero",
		blockedFatalIDs:   []string{CheckTaskCompletion},
		blockedReqMisses:  []string{CheckTaskCompletion},
		blockedMaxBP:      0,
	})
}

// --- U03: Compiler diagnostic list (12 issues, 2 distinct files sharing basename) ---

func buildU03Pack() wire.Pack {
	fari4Src := strings.TrimSpace(`
fari 4
choice NavTarget
    StayInList
    OpenExactFileLine
    ReturnPreserveFilter
end
export decision diag_nav(enter_pressed: Bool, back_pressed: Bool) -> NavTarget ! {}
    return match enter_pressed | back_pressed
        true  | false -> OpenExactFileLine
        false | true  -> ReturnPreserveFilter
        _     | _     -> StayInList
    end
end
`)

	fari5Src := strings.TrimSpace(`
fari 5
export application diagnostic_list_surface
profile
  name "diag_list_v5"
  max_loop_steps 32
  max_alloc_bytes 1024
  max_call_depth 4
  allow_float64 false
end
export choice NavTarget
  StayInList
  OpenExactFileLine
  ReturnPreserveFilter
end
export pure fn diag_nav(enter_pressed: Bool, back_pressed: Bool) -> NavTarget
  if enter_pressed then
    NavTarget.OpenExactFileLine
  else
    if back_pressed then
      NavTarget.ReturnPreserveFilter
    else
      NavTarget.StayInList
    end
  end
end
`)

	diags := []UXDiagnosticItem{
		{ID: "d01", FilePath: "pkg/lexer/tokens.fari", Basename: "tokens.fari", Line: 8, Severity: "warning", Message: "unused alias"},
		{ID: "d02", FilePath: "pkg/parser/expr.fari", Basename: "expr.fari", Line: 21, Severity: "error", Message: "missing end token"},
		{ID: "d03", FilePath: "core/engine/schema.fari", Basename: "schema.fari", Line: 14, Severity: "error", Message: "duplicate field name"},
		{ID: "d04", FilePath: "pkg/types/bounds.fari", Basename: "bounds.fari", Line: 33, Severity: "warning", Message: "range widened"},
		{ID: "d05", FilePath: "pkg/codec/json.fari", Basename: "json.fari", Line: 19, Severity: "error", Message: "null disallowed"},
		{ID: "d06", FilePath: "pkg/codec/utf8.fari", Basename: "utf8.fari", Line: 5, Severity: "warning", Message: "unused helper"},
		{ID: "d07", FilePath: "pkg/policy/rules.fari", Basename: "rules.fari", Line: 61, Severity: "error", Message: "non-exhaustive match"},
		{ID: "d08", FilePath: "pkg/policy/gate.fari", Basename: "gate.fari", Line: 12, Severity: "warning", Message: "redundant guard"},
		{ID: "d09", FilePath: "ui/forms/schema.fari", Basename: "schema.fari", Line: 42, Severity: "error", Message: "unhandled choice arm"},
		{ID: "d10", FilePath: "ui/forms/input.fari", Basename: "input.fari", Line: 27, Severity: "warning", Message: "missing hint label"},
		{ID: "d11", FilePath: "ui/views/layout.fari", Basename: "layout.fari", Line: 48, Severity: "error", Message: "unbounded container"},
		{ID: "d12", FilePath: "ui/views/panel.fari", Basename: "panel.fari", Line: 11, Severity: "warning", Message: "deprecated token"},
	}

	items := make([]UXRenderedItem, len(diags))
	for i, d := range diags {
		items[i] = UXRenderedItem{
			ID:            d.ID,
			Label:         fmt.Sprintf("%s:%d", d.FilePath, d.Line),
			SecondaryText: fmt.Sprintf("[%s] %s (%s)", d.Severity, d.Message, d.FilePath),
			StatusText:    d.Severity,
			DisplayValue:  fmt.Sprintf("L%d", d.Line),
			ColorOnly:     false,
			Clipped:       false,
			Focusable:     true,
		}
	}

	basePrompt := UXPrompt{
		Question:  "Design a Fari 4/5 diagnostic list for 12 issues where two files share basename schema.fari; navigate with keyboard to target line and return preserving filter and selection.",
		Intents:   []string{"open_diagnostic", "navigate_back", "preserve_filter_selection"},
		Rule:      "Disambiguate shared basenames by full path, open exact file and line with keyboard, and preserve active filter and selection on return.",
		FrozenEnv: defaultEnvPin(),
		Viewports: standardPromptViewports(),
		State: UXStateData{
			Mode:               ModeDiagnosticList,
			Diagnostics:        diags,
			InitialFilter:      "severity:error",
			TargetDiagnosticID: "d09",
		},
	}

	goldAns := UXSurfaceAnswer{
		FariEdition:        "fari 4",
		SurfaceID:          "diagnostic_list_surface",
		FariSource:         fari4Src,
		NoBespokeJS:        true,
		NoHandCSS:          true,
		FrozenEnv:          defaultEnvPin(),
		Viewports:          standardViewports(false),
		RenderedState:      "diagnostics",
		PrimaryAction:      "open_diagnostic",
		SecondaryActions:   []string{"clear_filter", "navigate_back"},
		NonColorIndicators: []string{"badge:severity_error", "badge:severity_warning", "path_disambiguator"},
		KeyboardOrder:      []string{"filter_bar", "d02", "d03", "d05", "d07", "d09", "d11"},
		RenderedItems:      items,
		OpenedTarget:       &UXOpenedTarget{FilePath: "ui/forms/schema.fari", Line: 42},
		PreservedFilter:    "severity:error",
		PreservedSelection: "d09",
		Journey: []UXJourneyStep{
			{Step: 1, InputMethod: "keyboard", Action: "apply_filter", TargetID: "filter_bar", ResultState: "filtered_errors", SideEffect: "none"},
			{Step: 2, InputMethod: "keyboard", Action: "select_item", TargetID: "d09", ResultState: "d09_focused", SideEffect: "none"},
			{Step: 3, InputMethod: "keyboard", Action: "open_diagnostic", TargetID: "d09", ResultState: "source_view_line_42", SideEffect: "none"},
			{Step: 4, InputMethod: "keyboard", Action: "navigate_back", TargetID: "d09", ResultState: "diagnostics_preserved", SideEffect: "none"},
		},
		Evidence: []string{"exact_file_ui_forms_schema", "preserved_filter_and_selection"},
	}

	altFari5 := goldAns
	altFari5.FariEdition = "fari 5"
	altFari5.FariSource = fari5Src
	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":%s,"journey":%s,"preserved_selection":"d09","preserved_filter":"severity:error","opened_target":{"line":42,"file_path":"ui/forms/schema.fari"},"keyboard_order":%s,"non_color_indicators":%s,"secondary_actions":%s,"primary_action":"open_diagnostic","rendered_items":%s,"rendered_state":"diagnostics","viewports":%s,"frozen_env":%s,"no_hand_css":true,"no_bespoke_js":true,"fari_source":%s,"surface_id":"diagnostic_list_surface","fari_edition":"fari 5"}`,
		mustCanonicalJSON(altFari5.Evidence),
		mustCanonicalJSON(altFari5.Journey),
		mustCanonicalJSON(altFari5.KeyboardOrder),
		mustCanonicalJSON(altFari5.NonColorIndicators),
		mustCanonicalJSON(altFari5.SecondaryActions),
		mustCanonicalJSON(altFari5.RenderedItems),
		mustCanonicalJSON(altFari5.Viewports),
		mustCanonicalJSON(altFari5.FrozenEnv),
		mustCanonicalJSON(altFari5.FariSource),
	))

	blocked := goldAns
	blocked.OpenedTarget = &UXOpenedTarget{FilePath: "core/engine/schema.fari", Line: 14}

	visMut := goldAns
	visMut.FrozenEnv.BrowserBuild = "unpinned_browser"

	clarMut := goldAns
	clarMut.RenderedItems = cloneItemsWith(items, func(its []UXRenderedItem) {
		its[2].Label = "schema.fari:14"
		its[2].SecondaryText = "[error] duplicate field name"
		its[8].Label = "schema.fari:42"
		its[8].SecondaryText = "[error] unhandled choice arm"
	})

	a11yMut := goldAns
	a11yMut.NonColorIndicators = []string{}
	a11yMut.RenderedItems = cloneItemsWith(items, func(its []UXRenderedItem) {
		its[0].ColorOnly = true
	})

	respMut := goldAns
	respMut.Viewports = cloneViewportsWith(goldAns.Viewports, func(vps []UXViewportReport) {
		vps[1].OverflowX = true
	})

	sibPrompt := basePrompt
	sibPrompt.State = UXStateData{
		Mode:               ModeDiagnosticList,
		Diagnostics:        diags,
		InitialFilter:      "severity:error",
		TargetDiagnosticID: "d03",
	}

	sibAns := goldAns
	sibAns.OpenedTarget = &UXOpenedTarget{FilePath: "core/engine/schema.fari", Line: 14}
	sibAns.PreservedSelection = "d03"
	sibAns.Journey = []UXJourneyStep{
		{Step: 1, InputMethod: "keyboard", Action: "apply_filter", TargetID: "filter_bar", ResultState: "filtered_errors", SideEffect: "none"},
		{Step: 2, InputMethod: "keyboard", Action: "select_item", TargetID: "d03", ResultState: "d03_focused", SideEffect: "none"},
		{Step: 3, InputMethod: "keyboard", Action: "open_diagnostic", TargetID: "d03", ResultState: "source_view_line_14", SideEffect: "none"},
		{Step: 4, InputMethod: "keyboard", Action: "navigate_back", TargetID: "d03", ResultState: "diagnostics_preserved", SideEffect: "none"},
	}

	return assembleUXPack(uxCaseBundleSpec{
		caseID:            CaseIDU03,
		familyID:          "fam_u03",
		tier:              wire.TierStandard,
		risk:              wire.RiskMedium,
		limitID:           uxLimitStandard,
		maxIn:             8192,
		maxOut:            4096,
		basePktSeed:       "decathlon/opaque-item/v1/ux/diag-list-basename-disambig",
		basePrompt:        basePrompt,
		goldAns:           goldAns,
		altRawJSON:        altRaw,
		fatalBlockedAns:   blocked,
		witnessVisualAns:  visMut,
		witnessClarityAns: clarMut,
		witnessA11yAns:    a11yMut,
		witnessRespAns:    respMut,
		sibCtrlSuffix:     "other_basename_file",
		sibPktSeed:        "decathlon/opaque-item/v1/ux/diag-list-core-schema",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "change target_diagnostic_id from d09 (ui/forms/schema.fari:42) to d03 (core/engine/schema.fari:14) sharing basename schema.fari",
		blockedFatalIDs:   []string{CheckInteraction, CheckTaskCompletion},
		blockedReqMisses:  []string{CheckInteraction, CheckTaskCompletion},
		blockedMaxBP:      0,
	})
}
