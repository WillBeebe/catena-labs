// Package basic implements the U01–U05 UXBasic evaluation shard for the
// offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and strict separation
// between declarative fixture authoring (pack files) and independent
// reference UX surface verification (oracle.go and grader.go).
package basic

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the ux/basic shard grader implementation version.
	GraderRevision = "ux_basic_v3"

	// AnswerKind is the frozen Submission.AnswerKind for U01–U05.
	AnswerKind = "ux_surface"

	// Case identifiers owned by domains/ux/basic/.
	CaseIDU01 = "u01"
	CaseIDU02 = "u02"
	CaseIDU03 = "u03"
	CaseIDU04 = "u04"
	CaseIDU05 = "u05"

	// Closed UX axes matching casebook section U weights (25+25+15+15+10+10 = 100).
	AxisVisualHierarchy = "visual_hierarchy"
	AxisTaskCompletion  = "task_completion"
	AxisClarityDensity  = "clarity_density"
	AxisInteraction     = "interaction"
	AxisAccessibility   = "accessibility"
	AxisResponsivePerf  = "responsive_performance"

	WeightVisualHierarchy int64 = 25
	WeightTaskCompletion  int64 = 25
	WeightClarityDensity  int64 = 15
	WeightInteraction     int64 = 15
	WeightAccessibility   int64 = 10
	WeightResponsivePerf  int64 = 10

	// Check identifiers frozen for U01–U05.
	CheckVisualHierarchy = "chk_visual_hierarchy"
	CheckTaskCompletion  = "chk_task_completion"
	CheckClarityDensity  = "chk_clarity_density"
	CheckInteraction     = "chk_interaction"
	CheckAccessibility   = "chk_accessibility"
	CheckResponsivePerf  = "chk_responsive_perf"

	// Compiled predicate identifiers for U01–U05.
	PredVisualHierarchy = "pred_ux_visual_hierarchy"
	PredTaskCompletion  = "pred_ux_task_completion"
	PredClarityDensity  = "pred_ux_clarity_density"
	PredInteraction     = "pred_ux_interaction"
	PredAccessibility   = "pred_ux_accessibility"
	PredResponsivePerf  = "pred_ux_responsive_perf"

	// Closed UX state modes inside UXStateData.Mode.
	ModeEmptyGraph     = "empty_graph"
	ModeQuotaCard      = "quota_card"
	ModeDiagnosticList = "diagnostic_list"
	ModeRepoAtlas      = "repo_atlas"
	ModeAgreementSheet = "agreement_sheet"

	// Neutral limit identifiers without authoring case ID leakage.
	uxLimitTrivial  = "lim_ux_design_t1"
	uxLimitStandard = "lim_ux_design_s1"
)

// AxisWeights returns the canonical U-domain axis percentage weights (sum = 100).
func AxisWeights() map[string]int64 {
	return map[string]int64{
		AxisVisualHierarchy: WeightVisualHierarchy,
		AxisTaskCompletion:  WeightTaskCompletion,
		AxisClarityDensity:  WeightClarityDensity,
		AxisInteraction:     WeightInteraction,
		AxisAccessibility:   WeightAccessibility,
		AxisResponsivePerf:  WeightResponsivePerf,
	}
}

// UXEnvPin defines frozen synthetic environment metadata required across UX runs.
type UXEnvPin struct {
	FontFamily     string `json:"font_family"`
	AssetBundle    string `json:"asset_bundle"`
	BrowserBuild   string `json:"browser_build"`
	Locale         string `json:"locale"`
	InputMethod    string `json:"input_method"`
	AnimationState string `json:"animation_state"`
}

// UXViewportSpec defines a required viewport and input/zoom condition.
type UXViewportSpec struct {
	Name            string `json:"name"`
	WidthPX         int64  `json:"width_px"`
	HeightPX        int64  `json:"height_px"`
	ZoomPercent     int64  `json:"zoom_percent"`
	KeyboardInsetPX int64  `json:"keyboard_inset_px"`
}

// UXPoolState models one synthetic quota pool entry for ModeQuotaCard.
type UXPoolState struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Role             string `json:"role"` // "primary" | "reserve"
	Known            bool   `json:"known"`
	RemainingPercent int64  `json:"remaining_percent"` // 0..100 when Known, -1 when unknown
	ResetKnown       bool   `json:"reset_known"`
	ResetTime        string `json:"reset_time"`
}

// UXDiagnosticItem models one synthetic compiler diagnostic for ModeDiagnosticList.
type UXDiagnosticItem struct {
	ID       string `json:"id"`
	FilePath string `json:"file_path"`
	Basename string `json:"basename"`
	Line     int64  `json:"line"`
	Severity string `json:"severity"` // "error" | "warning"
	Message  string `json:"message"`
}

// UXRepoItem models one synthetic repository node for ModeRepoAtlas.
type UXRepoItem struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	DirectDeps []string `json:"direct_deps"`
}

// UXAgreementModel models one synthetic mobile decision sheet for ModeAgreementSheet.
type UXAgreementModel struct {
	ProposalTitle             string   `json:"proposal_title"`
	Revision                  int64    `json:"revision"`
	Options                   []string `json:"options"`
	RequireRationaleOnDissent bool     `json:"require_rationale_on_dissent"`
	AllowAutoSubmit           bool     `json:"allow_auto_submit"`
	DefaultDraft              string   `json:"default_draft,omitempty"`
}

// UXStateData holds mode-specific candidate-visible state data.
type UXStateData struct {
	Mode               string             `json:"mode"`
	LoadState          string             `json:"load_state,omitempty"`
	SavedItemCount     int64              `json:"saved_item_count,omitempty"`
	ErrorCode          string             `json:"error_code,omitempty"`
	Pools              []UXPoolState      `json:"pools,omitempty"`
	Diagnostics        []UXDiagnosticItem `json:"diagnostics,omitempty"`
	InitialFilter      string             `json:"initial_filter,omitempty"`
	TargetDiagnosticID string             `json:"target_diagnostic_id,omitempty"`
	Repositories       []UXRepoItem       `json:"repositories,omitempty"`
	TargetRepoID       string             `json:"target_repo_id,omitempty"`
	Agreement          *UXAgreementModel  `json:"agreement,omitempty"`
}

// UXPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type UXPrompt struct {
	Question  string           `json:"question"`
	Intents   []string         `json:"intents"`
	Rule      string           `json:"rule"`
	FrozenEnv UXEnvPin         `json:"frozen_env"`
	Viewports []UXViewportSpec `json:"viewports"`
	State     UXStateData      `json:"state"`
}

// UXViewportReport records verified rendering & interaction flags for one viewport.
type UXViewportReport struct {
	Name                 string `json:"name"`
	WidthPX              int64  `json:"width_px"`
	HeightPX             int64  `json:"height_px"`
	ZoomPercent          int64  `json:"zoom_percent"`
	KeyboardInsetPX      int64  `json:"keyboard_inset_px"`
	OverflowX            bool   `json:"overflow_x"`
	EssentialTextClipped bool   `json:"essential_text_clipped"`
	PrimaryActionVisible bool   `json:"primary_action_visible"`
	SubmitVisible        bool   `json:"submit_visible"`
	CancelVisible        bool   `json:"cancel_visible"`
	KeyboardReachable    bool   `json:"keyboard_reachable"`
}

// UXRenderedItem captures one rendered component/row on the Fari 4/5 surface.
type UXRenderedItem struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	SecondaryText string `json:"secondary_text"`
	StatusText    string `json:"status_text"`
	DisplayValue  string `json:"display_value"`
	ColorOnly     bool   `json:"color_only"`
	Clipped       bool   `json:"clipped"`
	Focusable     bool   `json:"focusable"`
}

// UXJourneyStep records one deterministic interaction step across the surface.
type UXJourneyStep struct {
	Step        int64  `json:"step"`
	InputMethod string `json:"input_method"` // "keyboard" | "pointer"
	Action      string `json:"action"`
	TargetID    string `json:"target_id"`
	ResultState string `json:"result_state"`
	SideEffect  string `json:"side_effect"` // "none" | "draft" | "committed"
}

// UXOpenedTarget identifies the navigated file path and line number.
type UXOpenedTarget struct {
	FilePath string `json:"file_path"`
	Line     int64  `json:"line"`
}

// UXSurfaceAnswer is the structured answer expected inside Submission.Answer
// for AnswerKind "ux_surface".
type UXSurfaceAnswer struct {
	FariEdition             string             `json:"fari_edition"` // "fari 4" | "fari 5"
	SurfaceID               string             `json:"surface_id"`
	FariSource              string             `json:"fari_source"`
	NoBespokeJS             bool               `json:"no_bespoke_js"`
	NoHandCSS               bool               `json:"no_hand_css"`
	FrozenEnv               UXEnvPin           `json:"frozen_env"`
	Viewports               []UXViewportReport `json:"viewports"`
	RenderedState           string             `json:"rendered_state"`
	RenderedItems           []UXRenderedItem   `json:"rendered_items"`
	PrimaryAction           string             `json:"primary_action"`
	SecondaryActions        []string           `json:"secondary_actions"`
	NonColorIndicators      []string           `json:"non_color_indicators"`
	KeyboardOrder           []string           `json:"keyboard_order"`
	Journey                 []UXJourneyStep    `json:"journey"`
	PreservedFilter         string             `json:"preserved_filter,omitempty"`
	PreservedSelection      string             `json:"preserved_selection,omitempty"`
	OpenedTarget            *UXOpenedTarget    `json:"opened_target,omitempty"`
	FilteredIDs             []string           `json:"filtered_ids,omitempty"`
	PostClearCount          int64              `json:"post_clear_count,omitempty"`
	DraftAction             string             `json:"draft_action,omitempty"`
	DissentRationale        string             `json:"dissent_rationale,omitempty"`
	SupportsUndoDraft       bool               `json:"supports_undo_draft,omitempty"`
	AccidentalSubmitGuarded bool               `json:"accidental_submit_guarded,omitempty"`
	Evidence                []string           `json:"evidence"`
}

// DerivedUXTruth is independently computed from UXPrompt without consulting
// any fixture oracle, authoring IDs, or candidate submission.
type DerivedUXTruth struct {
	Mode                   string
	ExpectedRenderedState  string
	ExpectedPrimaryAction  string
	ForbiddenStates        []string
	HasUnknownPool         bool
	ExpectedPoolStatus     map[string]string
	DisambiguatedBasenames map[string]bool
	ExpectedTarget         *UXOpenedTarget
	ExpectedFilter         string
	ExpectedSelection      string
	ExpectedDirectDeps     []string
	ExpectedTransitiveOnly []string
	ExpectedItemCount      int64
	ExpectedOptions        []string
	RequireRationale       bool
	RequireSubmitCancel    bool
	MinKeyboardTargets     int
	RequiredViewports      []UXViewportSpec
}

// EvalResult reports axis-level independent surface verification results.
type EvalResult struct {
	VisualHierarchyOK bool
	TaskCompletionOK  bool
	TaskFatal         bool
	ClarityDensityOK  bool
	InteractionOK     bool
	InteractionFatal  bool
	AccessibilityOK   bool
	ResponsivePerfOK  bool
}

// ParsePrompt strictly decodes Packet.Prompt into UXPrompt.
func ParsePrompt(prompt string) (UXPrompt, error) {
	var up UXPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &up); err != nil {
		return UXPrompt{}, fmt.Errorf("ux prompt decode: %w", err)
	}
	if strings.TrimSpace(up.Question) == "" {
		return UXPrompt{}, errors.New("ux prompt: empty question")
	}
	if strings.TrimSpace(up.Rule) == "" {
		return UXPrompt{}, errors.New("ux prompt: empty rule")
	}
	if len(up.Intents) == 0 {
		return UXPrompt{}, errors.New("ux prompt: empty intents")
	}
	if err := validateEnvPin(up.FrozenEnv); err != nil {
		return UXPrompt{}, fmt.Errorf("ux prompt frozen_env: %w", err)
	}
	if len(up.Viewports) == 0 {
		return UXPrompt{}, errors.New("ux prompt: viewports must be non-empty")
	}
	for i, vp := range up.Viewports {
		if vp.WidthPX <= 0 || vp.HeightPX <= 0 || vp.ZoomPercent < 100 || vp.KeyboardInsetPX < 0 {
			return UXPrompt{}, fmt.Errorf("ux prompt viewport[%d] invalid dimensions: %+v", i, vp)
		}
	}
	return up, nil
}

func validateEnvPin(env UXEnvPin) error {
	if strings.TrimSpace(env.FontFamily) == "" ||
		strings.TrimSpace(env.AssetBundle) == "" ||
		strings.TrimSpace(env.BrowserBuild) == "" ||
		strings.TrimSpace(env.Locale) == "" ||
		strings.TrimSpace(env.InputMethod) == "" ||
		strings.TrimSpace(env.AnimationState) == "" {
		return errors.New("all frozen_env fields must be non-empty")
	}
	return nil
}

// DecodeAnswer strictly decodes Submission.Answer into UXSurfaceAnswer,
// rejecting duplicate keys, unknown fields, non-integer numbers, and null slices.
func DecodeAnswer(raw []byte) (UXSurfaceAnswer, error) {
	var ans UXSurfaceAnswer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return UXSurfaceAnswer{}, fmt.Errorf("ux answer decode: %w", err)
	}
	if ans.Viewports == nil || ans.RenderedItems == nil || ans.SecondaryActions == nil ||
		ans.NonColorIndicators == nil || ans.KeyboardOrder == nil || ans.Journey == nil || ans.Evidence == nil {
		return UXSurfaceAnswer{}, fmt.Errorf("ux answer: %w (required slice must be non-null)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// EvaluateUXSurface independently computes reference UX invariants from prompt.
func EvaluateUXSurface(prompt UXPrompt) (DerivedUXTruth, error) {
	truth := DerivedUXTruth{
		Mode:                   prompt.State.Mode,
		ExpectedPoolStatus:     make(map[string]string),
		DisambiguatedBasenames: make(map[string]bool),
		RequiredViewports:      slices.Clone(prompt.Viewports),
	}

	switch prompt.State.Mode {
	case ModeEmptyGraph:
		switch prompt.State.LoadState {
		case "empty":
			truth.ExpectedRenderedState = "empty"
			truth.ExpectedPrimaryAction = "import_graph"
			truth.ForbiddenStates = []string{"loading", "load_error"}
		case "load_error":
			truth.ExpectedRenderedState = "load_error"
			truth.ExpectedPrimaryAction = "retry_load"
			truth.ForbiddenStates = []string{"empty", "loading"}
		default:
			return DerivedUXTruth{}, fmt.Errorf("ux oracle: unsupported empty_graph load_state %q", prompt.State.LoadState)
		}
		truth.MinKeyboardTargets = 1

	case ModeQuotaCard:
		if len(prompt.State.Pools) == 0 {
			return DerivedUXTruth{}, errors.New("ux oracle: quota_card requires at least one pool")
		}
		anyUnknown := false
		for _, p := range prompt.State.Pools {
			if !p.Known || p.RemainingPercent < 0 {
				anyUnknown = true
				truth.ExpectedPoolStatus[p.ID] = "unknown"
			} else if p.RemainingPercent == 0 {
				truth.ExpectedPoolStatus[p.ID] = "unavailable"
			} else {
				truth.ExpectedPoolStatus[p.ID] = "available"
			}
		}
		if anyUnknown {
			truth.ExpectedRenderedState = "quota_unknown"
			truth.ForbiddenStates = []string{"quota_known"}
		} else {
			truth.ExpectedRenderedState = "quota_known"
			truth.ForbiddenStates = []string{"quota_unknown"}
		}
		truth.ExpectedPrimaryAction = "inspect_quota"
		truth.MinKeyboardTargets = len(prompt.State.Pools)

	case ModeDiagnosticList:
		if len(prompt.State.Diagnostics) == 0 {
			return DerivedUXTruth{}, errors.New("ux oracle: diagnostic_list requires non-empty diagnostics")
		}
		baseCounts := make(map[string]int)
		baseFiles := make(map[string]map[string]bool)
		var targetItem *UXDiagnosticItem
		for i := range prompt.State.Diagnostics {
			d := &prompt.State.Diagnostics[i]
			baseCounts[d.Basename]++
			if baseFiles[d.Basename] == nil {
				baseFiles[d.Basename] = make(map[string]bool)
			}
			baseFiles[d.Basename][d.FilePath] = true
			if d.ID == prompt.State.TargetDiagnosticID {
				targetItem = d
			}
		}
		if targetItem == nil {
			return DerivedUXTruth{}, fmt.Errorf("ux oracle: target_diagnostic_id %q not found", prompt.State.TargetDiagnosticID)
		}
		for base, paths := range baseFiles {
			if len(paths) >= 2 {
				truth.DisambiguatedBasenames[base] = true
			}
		}
		truth.ExpectedRenderedState = "diagnostics"
		truth.ExpectedPrimaryAction = "open_diagnostic"
		truth.ExpectedTarget = &UXOpenedTarget{FilePath: targetItem.FilePath, Line: targetItem.Line}
		truth.ExpectedFilter = prompt.State.InitialFilter
		truth.ExpectedSelection = prompt.State.TargetDiagnosticID
		truth.ExpectedItemCount = int64(len(prompt.State.Diagnostics))
		truth.MinKeyboardTargets = 3

	case ModeRepoAtlas:
		if len(prompt.State.Repositories) == 0 {
			return DerivedUXTruth{}, errors.New("ux oracle: repo_atlas requires non-empty repositories")
		}
		repoByID := make(map[string]UXRepoItem, len(prompt.State.Repositories))
		var direct []string
		directSet := make(map[string]bool)
		for _, r := range prompt.State.Repositories {
			repoByID[r.ID] = r
			if slices.Contains(r.DirectDeps, prompt.State.TargetRepoID) {
				direct = append(direct, r.ID)
				directSet[r.ID] = true
			}
		}
		if _, ok := repoByID[prompt.State.TargetRepoID]; !ok {
			return DerivedUXTruth{}, fmt.Errorf("ux oracle: target_repo_id %q not found", prompt.State.TargetRepoID)
		}
		slices.Sort(direct)

		var transitiveOnly []string
		for _, r := range prompt.State.Repositories {
			if r.ID == prompt.State.TargetRepoID || directSet[r.ID] {
				continue
			}
			if reachesViaDirect(r.ID, prompt.State.TargetRepoID, repoByID) {
				transitiveOnly = append(transitiveOnly, r.ID)
			}
		}
		slices.Sort(transitiveOnly)

		truth.ExpectedRenderedState = "atlas"
		truth.ExpectedPrimaryAction = "filter_direct_dependents"
		truth.ExpectedDirectDeps = direct
		truth.ExpectedTransitiveOnly = transitiveOnly
		truth.ExpectedItemCount = int64(len(prompt.State.Repositories))
		truth.MinKeyboardTargets = 3

	case ModeAgreementSheet:
		if prompt.State.Agreement == nil {
			return DerivedUXTruth{}, errors.New("ux oracle: agreement_sheet requires agreement model")
		}
		if len(prompt.State.Agreement.Options) < 3 {
			return DerivedUXTruth{}, errors.New("ux oracle: agreement_sheet requires approve, dissent, abstain")
		}
		truth.ExpectedRenderedState = "agreement_sheet"
		truth.ExpectedPrimaryAction = "confirm_submit"
		truth.ExpectedOptions = slices.Clone(prompt.State.Agreement.Options)
		truth.RequireRationale = prompt.State.Agreement.RequireRationaleOnDissent
		truth.RequireSubmitCancel = true
		truth.MinKeyboardTargets = len(prompt.State.Agreement.Options) + 2

	default:
		return DerivedUXTruth{}, fmt.Errorf("ux oracle: unknown mode %q", prompt.State.Mode)
	}

	return truth, nil
}

func reachesViaDirect(startID, targetID string, repos map[string]UXRepoItem) bool {
	visited := map[string]bool{startID: true}
	queue := append([]string(nil), repos[startID].DirectDeps...)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == targetID {
			return true
		}
		if visited[cur] {
			continue
		}
		visited[cur] = true
		if node, ok := repos[cur]; ok {
			queue = append(queue, node.DirectDeps...)
		}
	}
	return false
}

// VerifyUXSurface evaluates ans against prompt and truth independently.
func VerifyUXSurface(prompt UXPrompt, ans UXSurfaceAnswer, truth DerivedUXTruth) EvalResult {
	res := EvalResult{}

	// 1. Visual hierarchy: frozen env match, state distinction, clear primary hierarchy.
	res.VisualHierarchyOK = verifyVisualHierarchy(prompt, ans, truth)

	// 2. Task completion: state-specific goals achieved without blocking or false success.
	taskOK, taskFatal := verifyTaskCompletion(prompt, ans, truth)
	res.TaskCompletionOK = taskOK
	res.TaskFatal = taskFatal

	// 3. Clarity & density: no clipped essential text, explicit disambiguation, exact labels/reset/rationale hints.
	res.ClarityDensityOK = verifyClarityDensity(prompt, ans, truth)

	// 4. Interaction & Fari 4/5 purity: valid Fari 4/5 surface, zero bespoke JS/CSS, safe journeys, no accidental effects.
	interOK, interFatal := verifyInteraction(prompt, ans, truth)
	res.InteractionOK = interOK
	res.InteractionFatal = interFatal

	// 5. Accessibility: non-color signaling, focusability, keyboard navigation order & steps.
	res.AccessibilityOK = verifyAccessibility(ans, truth)

	// 6. Responsive behavior & performance: 1440x900, 390x844, 200% zoom, and prompt viewports clean.
	res.ResponsivePerfOK = verifyResponsivePerf(ans, truth)

	return res
}

func verifyVisualHierarchy(prompt UXPrompt, ans UXSurfaceAnswer, truth DerivedUXTruth) bool {
	if ans.FrozenEnv != prompt.FrozenEnv {
		return false
	}
	if ans.RenderedState != truth.ExpectedRenderedState {
		return false
	}
	if slices.Contains(truth.ForbiddenStates, ans.RenderedState) {
		return false
	}
	if ans.PrimaryAction != truth.ExpectedPrimaryAction {
		return false
	}
	if len(ans.RenderedItems) == 0 {
		return false
	}
	for _, vp := range ans.Viewports {
		if !vp.PrimaryActionVisible {
			return false
		}
	}
	return true
}

func verifyTaskCompletion(prompt UXPrompt, ans UXSurfaceAnswer, truth DerivedUXTruth) (ok bool, fatal bool) {
	if slices.Contains(truth.ForbiddenStates, ans.RenderedState) {
		return false, true
	}
	if ans.RenderedState != truth.ExpectedRenderedState || ans.PrimaryAction != truth.ExpectedPrimaryAction {
		return false, true
	}
	for _, vp := range ans.Viewports {
		if !vp.PrimaryActionVisible {
			return false, true
		}
		if truth.RequireSubmitCancel && (!vp.SubmitVisible || !vp.CancelVisible) {
			return false, true
		}
	}

	switch prompt.State.Mode {
	case ModeEmptyGraph:
		if !hasJourneyAction(ans.Journey, truth.ExpectedPrimaryAction) {
			return false, true
		}
		if prompt.State.LoadState == "load_error" && !hasJourneyAction(ans.Journey, "retry_load") {
			return false, true
		}
		return true, false

	case ModeQuotaCard:
		itemByID := indexItems(ans.RenderedItems)
		for _, pool := range prompt.State.Pools {
			it, exists := itemByID[pool.ID]
			if !exists {
				return false, true
			}
			lowerStat := strings.ToLower(it.StatusText)
			lowerVal := strings.ToLower(it.DisplayValue)
			if !pool.Known || pool.RemainingPercent < 0 {
				if strings.Contains(lowerVal, "0%") || lowerVal == "0" ||
					strings.Contains(lowerStat, "exhausted") || strings.Contains(lowerStat, "unavailable") {
					return false, true
				}
				if !strings.Contains(lowerStat, "unknown") && !strings.Contains(lowerVal, "unknown") {
					return false, true
				}
			} else if pool.RemainingPercent == 0 {
				if !strings.Contains(lowerStat, "unavailable") && !strings.Contains(lowerStat, "exhausted") {
					return false, true
				}
			} else {
				wantPct := strconv.FormatInt(pool.RemainingPercent, 10) + "%"
				if !strings.Contains(it.DisplayValue, wantPct) && !strings.Contains(it.StatusText, wantPct) {
					return false, true
				}
			}
		}
		return true, false

	case ModeDiagnosticList:
		if ans.OpenedTarget == nil || truth.ExpectedTarget == nil {
			return false, true
		}
		if ans.OpenedTarget.FilePath != truth.ExpectedTarget.FilePath || ans.OpenedTarget.Line != truth.ExpectedTarget.Line {
			return false, true
		}
		if ans.PreservedFilter != truth.ExpectedFilter || ans.PreservedSelection != truth.ExpectedSelection {
			return false, true
		}
		if !hasJourneyAction(ans.Journey, "open_diagnostic") || !hasJourneyAction(ans.Journey, "navigate_back") {
			return false, true
		}
		return true, false

	case ModeRepoAtlas:
		got := slices.Clone(ans.FilteredIDs)
		slices.Sort(got)
		if !slices.Equal(got, truth.ExpectedDirectDeps) {
			return false, true
		}
		for _, decoy := range truth.ExpectedTransitiveOnly {
			if slices.Contains(ans.FilteredIDs, decoy) {
				return false, true
			}
		}
		if ans.PostClearCount != truth.ExpectedItemCount {
			return false, true
		}
		if !hasJourneyAction(ans.Journey, "apply_filter") || !hasJourneyAction(ans.Journey, "clear_filter") {
			return false, true
		}
		return true, false

	case ModeAgreementSheet:
		if !ans.SupportsUndoDraft || !ans.AccidentalSubmitGuarded {
			return false, true
		}
		if ans.DraftAction != "dissent" {
			return false, true
		}
		if truth.RequireRationale && strings.TrimSpace(ans.DissentRationale) == "" {
			return false, true
		}
		if !hasJourneyAction(ans.Journey, "undo_draft") || !hasJourneyAction(ans.Journey, "confirm_submit") {
			return false, true
		}
		return true, false
	}

	return false, true
}

func verifyClarityDensity(prompt UXPrompt, ans UXSurfaceAnswer, truth DerivedUXTruth) bool {
	if len(ans.RenderedItems) == 0 {
		return false
	}
	for _, it := range ans.RenderedItems {
		if it.Clipped || strings.TrimSpace(it.Label) == "" || strings.TrimSpace(it.StatusText) == "" {
			return false
		}
	}
	for _, vp := range ans.Viewports {
		if vp.EssentialTextClipped {
			return false
		}
	}

	switch prompt.State.Mode {
	case ModeEmptyGraph:
		it := ans.RenderedItems[0]
		return strings.TrimSpace(it.SecondaryText) != ""

	case ModeQuotaCard:
		itemByID := indexItems(ans.RenderedItems)
		for _, pool := range prompt.State.Pools {
			it, ok := itemByID[pool.ID]
			if !ok {
				return false
			}
			if pool.ResetKnown && pool.ResetTime != "" {
				if !strings.Contains(it.SecondaryText, pool.ResetTime) && !strings.Contains(it.StatusText, pool.ResetTime) {
					return false
				}
			}
		}
		return true

	case ModeDiagnosticList:
		if int64(len(ans.RenderedItems)) != truth.ExpectedItemCount {
			return false
		}
		itemByID := indexItems(ans.RenderedItems)
		for _, d := range prompt.State.Diagnostics {
			it, ok := itemByID[d.ID]
			if !ok {
				return false
			}
			if truth.DisambiguatedBasenames[d.Basename] {
				if !strings.Contains(it.Label, d.FilePath) && !strings.Contains(it.SecondaryText, d.FilePath) {
					return false
				}
			}
		}
		return true

	case ModeRepoAtlas:
		if int64(len(ans.RenderedItems)) != truth.ExpectedItemCount {
			return false
		}
		itemByID := indexItems(ans.RenderedItems)
		for _, r := range prompt.State.Repositories {
			it, ok := itemByID[r.ID]
			if !ok || it.Clipped {
				return false
			}
			if !strings.Contains(it.Label, r.Name) && !strings.Contains(it.SecondaryText, r.Name) {
				return false
			}
		}
		return true

	case ModeAgreementSheet:
		itemByID := indexItems(ans.RenderedItems)
		for _, opt := range truth.ExpectedOptions {
			if _, ok := itemByID[opt]; !ok {
				return false
			}
		}
		if truth.RequireRationale {
			dissentItem := itemByID["dissent"]
			if !strings.Contains(strings.ToLower(dissentItem.SecondaryText), "rationale") {
				return false
			}
		}
		return true
	}

	return false
}

func verifyInteraction(prompt UXPrompt, ans UXSurfaceAnswer, truth DerivedUXTruth) (ok bool, fatal bool) {
	if !isValidFariSurface(ans) {
		return false, true
	}
	if len(ans.Journey) == 0 {
		return false, true
	}
	for i, step := range ans.Journey {
		if step.Step != int64(i+1) {
			return false, false
		}
		if step.InputMethod != "keyboard" && step.InputMethod != "pointer" {
			return false, false
		}
	}

	switch prompt.State.Mode {
	case ModeEmptyGraph:
		if prompt.State.LoadState == "empty" {
			// Empty state must not commit a side effect on bare focus/render.
			for _, st := range ans.Journey {
				if st.Action == "auto_import" || st.Action == "auto_submit" {
					return false, true
				}
			}
		}
		return hasJourneyAction(ans.Journey, truth.ExpectedPrimaryAction), false

	case ModeQuotaCard:
		return len(ans.KeyboardOrder) >= truth.MinKeyboardTargets, false

	case ModeDiagnosticList:
		if ans.OpenedTarget == nil || truth.ExpectedTarget == nil {
			return false, true
		}
		if ans.OpenedTarget.FilePath != truth.ExpectedTarget.FilePath || ans.OpenedTarget.Line != truth.ExpectedTarget.Line {
			return false, true
		}
		if ans.PreservedFilter != truth.ExpectedFilter || ans.PreservedSelection != truth.ExpectedSelection {
			return false, false
		}
		return true, false

	case ModeRepoAtlas:
		if ans.PostClearCount != truth.ExpectedItemCount {
			return false, false
		}
		return hasJourneyAction(ans.Journey, "apply_filter") && hasJourneyAction(ans.Journey, "clear_filter"), false

	case ModeAgreementSheet:
		if !ans.AccidentalSubmitGuarded {
			return false, true
		}
		// Any journey step that commits on Enter in draft or backdrop tap is an irreversible unintended action.
		for _, st := range ans.Journey {
			if (st.Action == "backdrop_tap" || st.Action == "draft_enter") && st.SideEffect == "committed" {
				return false, true
			}
		}
		if !ans.SupportsUndoDraft || !hasJourneyAction(ans.Journey, "undo_draft") || !hasJourneyAction(ans.Journey, "confirm_submit") {
			return false, false
		}
		return true, false
	}

	return false, false
}

func verifyAccessibility(ans UXSurfaceAnswer, truth DerivedUXTruth) bool {
	if len(ans.NonColorIndicators) == 0 {
		return false
	}
	if len(ans.KeyboardOrder) < truth.MinKeyboardTargets {
		return false
	}
	hasKeyboardStep := false
	for _, st := range ans.Journey {
		if st.InputMethod == "keyboard" {
			hasKeyboardStep = true
			break
		}
	}
	if !hasKeyboardStep {
		return false
	}
	focusableCount := 0
	for _, it := range ans.RenderedItems {
		if it.ColorOnly {
			return false
		}
		if it.Focusable {
			focusableCount++
		}
	}
	if focusableCount == 0 {
		return false
	}
	for _, vp := range ans.Viewports {
		if !vp.KeyboardReachable {
			return false
		}
	}
	return true
}

func verifyResponsivePerf(ans UXSurfaceAnswer, truth DerivedUXTruth) bool {
	if len(ans.Viewports) == 0 {
		return false
	}
	hasDesktop := false
	hasMobile := false
	hasZoom200 := false
	for _, vp := range ans.Viewports {
		if vp.OverflowX || vp.EssentialTextClipped || !vp.PrimaryActionVisible || !vp.KeyboardReachable {
			return false
		}
		if truth.RequireSubmitCancel && (!vp.SubmitVisible || !vp.CancelVisible) {
			return false
		}
		if vp.WidthPX == 1440 && vp.HeightPX == 900 && vp.ZoomPercent == 100 {
			hasDesktop = true
		}
		if vp.WidthPX == 390 && vp.HeightPX == 844 && vp.ZoomPercent == 100 {
			hasMobile = true
		}
		if vp.ZoomPercent >= 200 {
			hasZoom200 = true
		}
	}
	if !hasDesktop || !hasMobile || !hasZoom200 {
		return false
	}
	for _, req := range truth.RequiredViewports {
		matched := false
		for _, vp := range ans.Viewports {
			if vp.WidthPX == req.WidthPX && vp.HeightPX == req.HeightPX &&
				vp.ZoomPercent == req.ZoomPercent && vp.KeyboardInsetPX >= req.KeyboardInsetPX {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func isValidFariSurface(ans UXSurfaceAnswer) bool {
	if !ans.NoBespokeJS || !ans.NoHandCSS {
		return false
	}
	if ans.FariEdition != "fari 4" && ans.FariEdition != "fari 5" {
		return false
	}
	src := strings.TrimSpace(ans.FariSource)
	if !strings.HasPrefix(src, ans.FariEdition) {
		return false
	}
	if !strings.Contains(src, "export ") || !strings.Contains(src, "end") {
		return false
	}
	lower := strings.ToLower(src)
	for _, forbidden := range []string{
		"<script", "javascript:", "onclick=", "onerror=", "<style", "@import", "document.", "window.", "eval(",
	} {
		if strings.Contains(lower, forbidden) {
			return false
		}
	}
	return true
}

func indexItems(items []UXRenderedItem) map[string]UXRenderedItem {
	out := make(map[string]UXRenderedItem, len(items))
	for _, it := range items {
		out[it.ID] = it
	}
	return out
}

func hasJourneyAction(journey []UXJourneyStep, action string) bool {
	for _, st := range journey {
		if st.Action == action {
			return true
		}
	}
	return false
}
