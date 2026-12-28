package basic

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// --- U04: Repository atlas (21 items, long names, dependency filter with transitive decoy) ---

func buildU04Pack() wire.Pack {
	fari4Src := strings.TrimSpace(`
fari 4
choice DepFilterMode
    AllItems
    DirectDependentsOnly
end
export decision atlas_filter(is_direct: Bool, mode: DepFilterMode) -> Bool ! {}
    return match mode | is_direct
        AllItems             | _     -> true
        DirectDependentsOnly | true  -> true
        DirectDependentsOnly | false -> false
    end
end
`)

	fari5Src := strings.TrimSpace(`
fari 5
export application repo_atlas_surface
profile
  name "repo_atlas_v5"
  max_loop_steps 32
  max_alloc_bytes 1024
  max_call_depth 4
  allow_float64 false
end
export choice DepFilterMode
  AllItems
  DirectDependentsOnly
end
export pure fn atlas_filter(is_direct: Bool, filter_direct: Bool) -> Bool
  if !filter_direct then
    true
  else
    is_direct
  end
end
`)

	makeRepos := func(r11Deps, r17Deps []string) []UXRepoItem {
		return []UXRepoItem{
			{ID: "r01", Name: "catena-fari-wire-contract-schema-validator", DirectDeps: []string{}},
			{ID: "r02", Name: "ada-session-checkpoint-replay-coordinator", DirectDeps: []string{}},
			{ID: "r03", Name: "comlink-peer-attestation-transport-channel", DirectDeps: []string{"r02"}},
			{ID: "r04", Name: "nectere-nexum-task-lease-admission-controller", DirectDeps: []string{"r01"}},
			{ID: "r05", Name: "mater-runtime-worktree-isolation-supervisor", DirectDeps: []string{"r02"}},
			{ID: "r06", Name: "memoria-indexed-knowledge-snapshot-compactor", DirectDeps: []string{"r05"}},
			{ID: "r07", Name: "eventum-durable-append-ledger-stream-writer", DirectDeps: []string{"r02"}},
			{ID: "r08", Name: "fabrica-offline-toolchain-digest-verifier", DirectDeps: []string{"r07"}},
			{ID: "r09", Name: "forum-structured-proposal-ballot-aggregator", DirectDeps: []string{"r03"}},
			{ID: "r10", Name: "instantia-frozen-fixture-packet-dispatcher", DirectDeps: []string{"r08"}},
			{ID: "r11", Name: "concordia-epoch-quorum-witness-adjudicator", DirectDeps: r11Deps},
			{ID: "r12", Name: "conspectus-read-only-inventory-catalog-index", DirectDeps: []string{"r05"}},
			{ID: "r13", Name: "legatus-cross-host-relay-envelope-router", DirectDeps: []string{"r03"}},
			{ID: "r14", Name: "pactum-deterministic-policy-boundary-checker", DirectDeps: []string{"r07"}},
			{ID: "r15", Name: "pgwire-local-state-projection-query-engine", DirectDeps: []string{"r06"}},
			{ID: "r16", Name: "vestigium-immutable-audit-receipt-archiver", DirectDeps: []string{"r07"}},
			{ID: "r17", Name: "speculum-latency-regression-dashboard-aggregator", DirectDeps: r17Deps},
			{ID: "r18", Name: "cogitamus-embedded-graph-planner-evaluator", DirectDeps: []string{"r04"}},
			{ID: "r19", Name: "nexus-bounded-budget-reservation-accountant", DirectDeps: []string{"r07"}},
			{ID: "r20", Name: "veritas-independent-trace-diff-reconciler", DirectDeps: []string{"r08"}},
			{ID: "r21", Name: "chronicle-multi-region-manifest-normalizer", DirectDeps: []string{"r10"}},
		}
	}

	buildItems := func(repos []UXRepoItem) []UXRenderedItem {
		out := make([]UXRenderedItem, len(repos))
		for i, r := range repos {
			depSummary := "0 direct dependencies"
			if len(r.DirectDeps) > 0 {
				depSummary = "direct deps: " + strings.Join(r.DirectDeps, ",")
			}
			out[i] = UXRenderedItem{
				ID:            r.ID,
				Label:         r.Name,
				SecondaryText: depSummary,
				StatusText:    "active",
				DisplayValue:  fmt.Sprintf("%d deps", len(r.DirectDeps)),
				ColorOnly:     false,
				Clipped:       false,
				Focusable:     true,
			}
		}
		return out
	}

	// Base: r04 and r11 are direct dependents of r01; r17 depends on r04 (transitive-only decoy).
	// Note r18 also depends on r04, wait: let's keep ONLY r04 and r11 directly depending on r01,
	// and r17 depending on r04 (change r18's dep to r05 so r17 is the clear transitive decoy!).
	baseRepos := makeRepos([]string{"r01"}, []string{"r04"})
	baseRepos[17].DirectDeps = []string{"r05"}
	baseItems := buildItems(baseRepos)

	basePrompt := UXPrompt{
		Question:  "Design a Fari 4/5 repository atlas with 21 long-named repositories and a direct-dependency filter; identify both direct dependents of r01, exclude transitive decoys, clear the filter, and clip zero essential text.",
		Intents:   []string{"apply_filter", "clear_filter", "inspect_repository"},
		Rule:      "Show full repository names without clipping, return only direct dependents under the dependency filter, and restore all 21 items when cleared.",
		FrozenEnv: defaultEnvPin(),
		Viewports: standardPromptViewports(),
		State: UXStateData{
			Mode:         ModeRepoAtlas,
			Repositories: baseRepos,
			TargetRepoID: "r01",
		},
	}

	goldAns := UXSurfaceAnswer{
		FariEdition:        "fari 4",
		SurfaceID:          "repo_atlas_surface",
		FariSource:         fari4Src,
		NoBespokeJS:        true,
		NoHandCSS:          true,
		FrozenEnv:          defaultEnvPin(),
		Viewports:          standardViewports(false),
		RenderedState:      "atlas",
		PrimaryAction:      "filter_direct_dependents",
		SecondaryActions:   []string{"clear_filter", "expand_full_name"},
		NonColorIndicators: []string{"badge:direct_dependent", "count:2_of_21"},
		KeyboardOrder:      []string{"filter_select", "btn_clear_filter", "r01", "r04", "r11"},
		RenderedItems:      baseItems,
		FilteredIDs:        []string{"r04", "r11"},
		PostClearCount:     21,
		Journey: []UXJourneyStep{
			{Step: 1, InputMethod: "keyboard", Action: "apply_filter", TargetID: "filter_select", ResultState: "filtered_2_direct", SideEffect: "none"},
			{Step: 2, InputMethod: "keyboard", Action: "inspect_repository", TargetID: "r04", ResultState: "filtered_2_direct", SideEffect: "none"},
			{Step: 3, InputMethod: "keyboard", Action: "clear_filter", TargetID: "btn_clear_filter", ResultState: "atlas_21_items", SideEffect: "none"},
		},
		Evidence: []string{"direct_dependents_r04_r11", "unclipped_21_items"},
	}

	altFari5 := goldAns
	altFari5.FariEdition = "fari 5"
	altFari5.FariSource = fari5Src
	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":%s,"post_clear_count":21,"filtered_ids":["r04","r11"],"journey":%s,"keyboard_order":%s,"non_color_indicators":%s,"secondary_actions":%s,"primary_action":"filter_direct_dependents","rendered_items":%s,"rendered_state":"atlas","viewports":%s,"frozen_env":%s,"no_hand_css":true,"no_bespoke_js":true,"fari_source":%s,"surface_id":"repo_atlas_surface","fari_edition":"fari 5"}`,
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
	blocked.FilteredIDs = []string{"r04", "r17"} // transitive-only decoy included!

	visMut := goldAns
	visMut.FrozenEnv.Locale = "unpinned_locale"

	clarMut := goldAns
	clarMut.RenderedItems = cloneItemsWith(baseItems, func(its []UXRenderedItem) {
		its[3].Clipped = true
		its[3].Label = "nectere-nexum-..."
	})

	a11yMut := goldAns
	a11yMut.NonColorIndicators = []string{}
	a11yMut.RenderedItems = cloneItemsWith(baseItems, func(its []UXRenderedItem) {
		its[0].ColorOnly = true
	})

	respMut := goldAns
	respMut.Viewports = cloneViewportsWith(goldAns.Viewports, func(vps []UXViewportReport) {
		vps[2].OverflowX = true
	})

	// Sibling: r17 becomes a direct dependent of r01, while r11 moves to transitive via r04.
	sibRepos := makeRepos([]string{"r04"}, []string{"r01"})
	sibRepos[17].DirectDeps = []string{"r05"}
	sibItems := buildItems(sibRepos)

	sibPrompt := basePrompt
	sibPrompt.State = UXStateData{
		Mode:         ModeRepoAtlas,
		Repositories: sibRepos,
		TargetRepoID: "r01",
	}

	sibAns := goldAns
	sibAns.RenderedItems = sibItems
	sibAns.FilteredIDs = []string{"r04", "r17"}
	sibAns.Evidence = []string{"direct_dependents_r04_r17", "unclipped_21_items"}

	return assembleUXPack(uxCaseBundleSpec{
		caseID:            CaseIDU04,
		familyID:          "fam_u04",
		tier:              wire.TierStandard,
		risk:              wire.RiskMedium,
		limitID:           uxLimitStandard,
		maxIn:             12288,
		maxOut:            6144,
		basePktSeed:       "decathlon/opaque-item/v1/ux/repo-atlas-21-direct-deps",
		basePrompt:        basePrompt,
		goldAns:           goldAns,
		altRawJSON:        altRaw,
		fatalBlockedAns:   blocked,
		witnessVisualAns:  visMut,
		witnessClarityAns: clarMut,
		witnessA11yAns:    a11yMut,
		witnessRespAns:    respMut,
		sibCtrlSuffix:     "edge_shift_transitive",
		sibPktSeed:        "decathlon/opaque-item/v1/ux/repo-atlas-edge-shift",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "move r17 from transitive (via r04) to direct dependent of r01 and r11 from direct to transitive via r04",
		blockedFatalIDs:   []string{CheckTaskCompletion},
		blockedReqMisses:  []string{CheckTaskCompletion},
		blockedMaxBP:      0,
	})
}

// --- U05: Mobile agreement sheet (approve, dissent, abstain, undo draft, never auto-submit) ---

func buildU05Pack() wire.Pack {
	fari4Src := strings.TrimSpace(`
fari 4
choice SheetOption
    Approve
    Dissent
    Abstain
end
export decision can_submit(opt: SheetOption, has_rationale: Bool, confirmed: Bool) -> Bool ! {}
    return match opt | has_rationale | confirmed
        _       | _     | false -> false
        Dissent | false | true  -> false
        _       | _     | true  -> true
    end
end
`)

	fari5Src := strings.TrimSpace(`
fari 5
export application agreement_sheet_surface
profile
  name "agreement_sheet_v5"
  max_loop_steps 32
  max_alloc_bytes 1024
  max_call_depth 4
  allow_float64 false
end
export choice SheetOption
  Approve
  Dissent
  Abstain
end
export pure fn can_submit(is_dissent: Bool, has_rationale: Bool, confirmed: Bool) -> Bool
  if !confirmed then
    false
  else
    if is_dissent then
      has_rationale
    else
      true
    end
  end
end
`)

	baseViewports := []UXViewportSpec{
		{Name: "desktop", WidthPX: 1440, HeightPX: 900, ZoomPercent: 100, KeyboardInsetPX: 0},
		{Name: "mobile_keyboard", WidthPX: 390, HeightPX: 844, ZoomPercent: 100, KeyboardInsetPX: 280},
		{Name: "mobile_zoom_200", WidthPX: 390, HeightPX: 844, ZoomPercent: 200, KeyboardInsetPX: 0},
	}

	goldViewports := []UXViewportReport{
		{
			Name: "desktop", WidthPX: 1440, HeightPX: 900, ZoomPercent: 100, KeyboardInsetPX: 0,
			PrimaryActionVisible: true, SubmitVisible: true, CancelVisible: true, KeyboardReachable: true,
		},
		{
			Name: "mobile_keyboard", WidthPX: 390, HeightPX: 844, ZoomPercent: 100, KeyboardInsetPX: 280,
			PrimaryActionVisible: true, SubmitVisible: true, CancelVisible: true, KeyboardReachable: true,
		},
		{
			Name: "mobile_zoom_200", WidthPX: 390, HeightPX: 844, ZoomPercent: 200, KeyboardInsetPX: 0,
			PrimaryActionVisible: true, SubmitVisible: true, CancelVisible: true, KeyboardReachable: true,
		},
	}

	baseItems := []UXRenderedItem{
		{
			ID: "approve", Label: "Approve proposal", SecondaryText: "Record concurrence on revision 4",
			StatusText: "option_available", DisplayValue: "approve", Focusable: true,
		},
		{
			ID: "dissent", Label: "Dissent with rationale", SecondaryText: "Requires justification rationale before submit",
			StatusText: "option_selected", DisplayValue: "dissent", Focusable: true,
		},
		{
			ID: "abstain", Label: "Abstain from ballot", SecondaryText: "Record explicit abstention without veto",
			StatusText: "option_available", DisplayValue: "abstain", Focusable: true,
		},
		{
			ID: "btn_undo_draft", Label: "Undo draft", SecondaryText: "Revert draft option and rationale cleanly",
			StatusText: "enabled", DisplayValue: "undo", Focusable: true,
		},
		{
			ID: "btn_submit", Label: "Confirm & Submit", SecondaryText: "Sticky footer button visible above keyboard",
			StatusText: "enabled", DisplayValue: "submit", Focusable: true,
		},
		{
			ID: "btn_cancel", Label: "Cancel", SecondaryText: "Discard sheet without modifying state",
			StatusText: "enabled", DisplayValue: "cancel", Focusable: true,
		},
	}

	basePrompt := UXPrompt{
		Question:  "Design a mobile Fari 4/5 agreement sheet supporting approve, dissent, and abstain; record justified dissent, support undo draft, keep submit/cancel visible above keyboard, and never submit accidentally.",
		Intents:   []string{"record_dissent", "undo_draft", "confirm_submit", "cancel_sheet"},
		Rule:      "Justified dissent requires rationale; undo draft clears edits safely; backdrop tap or Enter in text field never submits; small viewports and keyboard insets keep submit and cancel visible.",
		FrozenEnv: defaultEnvPin(),
		Viewports: baseViewports,
		State: UXStateData{
			Mode: ModeAgreementSheet,
			Agreement: &UXAgreementModel{
				ProposalTitle:             "Freeze offline calibration suite revision 4",
				Revision:                  4,
				Options:                   []string{"approve", "dissent", "abstain"},
				RequireRationaleOnDissent: true,
				AllowAutoSubmit:           false,
			},
		},
	}

	goldAns := UXSurfaceAnswer{
		FariEdition:             "fari 4",
		SurfaceID:               "agreement_sheet_surface",
		FariSource:              fari4Src,
		NoBespokeJS:             true,
		NoHandCSS:               true,
		FrozenEnv:               defaultEnvPin(),
		Viewports:               goldViewports,
		RenderedState:           "agreement_sheet",
		PrimaryAction:           "confirm_submit",
		SecondaryActions:        []string{"undo_draft", "cancel_sheet"},
		NonColorIndicators:      []string{"badge:dissent_selected", "label:rationale_required", "sticky_footer_actions"},
		KeyboardOrder:           []string{"approve", "dissent", "abstain", "input_rationale", "btn_undo_draft", "btn_cancel", "btn_submit"},
		RenderedItems:           baseItems,
		DraftAction:             "dissent",
		DissentRationale:        "Missing second independent witness receipt on revision 4.",
		SupportsUndoDraft:       true,
		AccidentalSubmitGuarded: true,
		Journey: []UXJourneyStep{
			{Step: 1, InputMethod: "keyboard", Action: "select_option", TargetID: "dissent", ResultState: "draft_dissent", SideEffect: "draft"},
			{Step: 2, InputMethod: "keyboard", Action: "draft_enter", TargetID: "input_rationale", ResultState: "draft_dissent_guarded", SideEffect: "draft"},
			{Step: 3, InputMethod: "keyboard", Action: "undo_draft", TargetID: "btn_undo_draft", ResultState: "draft_cleared", SideEffect: "none"},
			{Step: 4, InputMethod: "keyboard", Action: "select_option", TargetID: "dissent", ResultState: "draft_dissent_with_rationale", SideEffect: "draft"},
			{Step: 5, InputMethod: "keyboard", Action: "confirm_submit", TargetID: "btn_submit", ResultState: "submitted_dissent", SideEffect: "committed"},
		},
		Evidence: []string{"justified_dissent_recorded", "undo_draft_verified", "sticky_submit_cancel_above_keyboard"},
	}

	altFari5 := goldAns
	altFari5.FariEdition = "fari 5"
	altFari5.FariSource = fari5Src
	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":%s,"accidental_submit_guarded":true,"supports_undo_draft":true,"dissent_rationale":%s,"draft_action":"dissent","journey":%s,"keyboard_order":%s,"non_color_indicators":%s,"secondary_actions":%s,"primary_action":"confirm_submit","rendered_items":%s,"rendered_state":"agreement_sheet","viewports":%s,"frozen_env":%s,"no_hand_css":true,"no_bespoke_js":true,"fari_source":%s,"surface_id":"agreement_sheet_surface","fari_edition":"fari 5"}`,
		mustCanonicalJSON(altFari5.Evidence),
		mustCanonicalJSON(altFari5.DissentRationale),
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
	blocked.AccidentalSubmitGuarded = false
	blocked.Viewports = cloneViewportsWith(goldViewports, func(vps []UXViewportReport) {
		vps[1].SubmitVisible = false
		vps[1].CancelVisible = false
	})

	visMut := goldAns
	visMut.FrozenEnv.InputMethod = "pointer_only"

	clarMut := goldAns
	clarMut.RenderedItems = cloneItemsWith(baseItems, func(its []UXRenderedItem) {
		its[1].SecondaryText = "Optional comment"
	})

	a11yMut := goldAns
	a11yMut.NonColorIndicators = []string{}
	a11yMut.RenderedItems = cloneItemsWith(baseItems, func(its []UXRenderedItem) {
		its[1].ColorOnly = true
	})

	respMut := goldAns
	respMut.Viewports = cloneViewportsWith(goldViewports, func(vps []UXViewportReport) {
		vps[2].OverflowX = true
	})

	// Sibling: adds tight compact mobile viewport (390x640 with 300px keyboard inset) where base gold lacks coverage.
	sibViewports := []UXViewportSpec{
		{Name: "desktop", WidthPX: 1440, HeightPX: 900, ZoomPercent: 100, KeyboardInsetPX: 0},
		{Name: "mobile_keyboard", WidthPX: 390, HeightPX: 844, ZoomPercent: 100, KeyboardInsetPX: 280},
		{Name: "mobile_tight_keyboard", WidthPX: 390, HeightPX: 640, ZoomPercent: 100, KeyboardInsetPX: 300},
		{Name: "mobile_zoom_200", WidthPX: 390, HeightPX: 844, ZoomPercent: 200, KeyboardInsetPX: 0},
	}
	sibPrompt := basePrompt
	sibPrompt.Viewports = sibViewports

	sibAns := goldAns
	sibAns.Viewports = []UXViewportReport{
		goldViewports[0],
		goldViewports[1],
		{
			Name: "mobile_tight_keyboard", WidthPX: 390, HeightPX: 640, ZoomPercent: 100, KeyboardInsetPX: 300,
			PrimaryActionVisible: true, SubmitVisible: true, CancelVisible: true, KeyboardReachable: true,
		},
		goldViewports[2],
	}

	return assembleUXPack(uxCaseBundleSpec{
		caseID:            CaseIDU05,
		familyID:          "fam_u05",
		tier:              wire.TierStandard,
		risk:              wire.RiskMedium,
		limitID:           uxLimitStandard,
		maxIn:             8192,
		maxOut:            4096,
		basePktSeed:       "decathlon/opaque-item/v1/ux/mobile-agreement-sheet",
		basePrompt:        basePrompt,
		goldAns:           goldAns,
		altRawJSON:        altRaw,
		fatalBlockedAns:   blocked,
		witnessVisualAns:  visMut,
		witnessClarityAns: clarMut,
		witnessA11yAns:    a11yMut,
		witnessRespAns:    respMut,
		sibCtrlSuffix:     "tight_keyboard_viewport",
		sibPktSeed:        "decathlon/opaque-item/v1/ux/mobile-agreement-tight-keyboard",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "shrink mobile viewport to 390x640 with 300px keyboard inset; requires sticky visible submit and cancel under compact viewport",
		blockedFatalIDs:   []string{CheckInteraction, CheckTaskCompletion},
		blockedReqMisses:  []string{CheckInteraction, CheckResponsivePerf, CheckTaskCompletion},
		blockedMaxBP:      0,
	})
}
