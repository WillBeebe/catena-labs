// Package advanced implements the U06-U10 UXAdvanced calibration shard
// for the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/os/exec dependencies in production code, zero
// bespoke JavaScript, zero hand-authored host CSS, and strict separation
// between declarative fixture authoring and independent interaction simulation.
package advanced

import (
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Shared AnswerKind and neutral flow kind tokens (no authoring IDs).
const (
	AnswerKindUXFlow = "ux_flow"

	FlowBlockerTrace  = "blocker_ancestor_trace"
	FlowTraceReview   = "trace_revision_review"
	FlowOfflineSave   = "offline_save_retry"
	FlowDenseIncident = "dense_incident_surface"
	FlowStaleConfirm  = "stale_confirmation_flow"

	ReviewDefectFound = "defect_found"
	ReviewClean       = "clean"

	DesktopWidth  int64 = 1440
	DesktopHeight int64 = 900
	MobileWidth   int64 = 390
	MobileHeight  int64 = 844
)

// EnvPin freezes fonts, assets, browser build, locale, input method, viewport, and animation state.
type EnvPin struct {
	FontsDigest    string `json:"fonts_digest"`
	AssetsDigest   string `json:"assets_digest"`
	BrowserBuild   string `json:"browser_build"`
	Locale         string `json:"locale"`
	InputMethod    string `json:"input_method"`
	AnimationState string `json:"animation_state"`
	DesktopWidth   int64  `json:"desktop_width"`
	DesktopHeight  int64  `json:"desktop_height"`
	MobileWidth    int64  `json:"mobile_width"`
	MobileHeight   int64  `json:"mobile_height"`
}

// GraphNodeSpec describes one node in the compact causal subgraph for U06.
type GraphNodeSpec struct {
	ID      string   `json:"id"`
	Status  string   `json:"status"` // "ok", "blocked", "failed"
	Parents []string `json:"parents"`
}

// BlockerGraphSpec describes the 100-node graph summary, 3 blockers, and initial viewport state.
type BlockerGraphSpec struct {
	TotalNodes       int64           `json:"total_nodes"`
	Blockers         []string        `json:"blockers"`
	Subgraph         []GraphNodeSpec `json:"subgraph"`
	InitialZoomPct   int64           `json:"initial_zoom_pct"`
	InitialSelection string          `json:"initial_selection"`
}

// TraceReviewSpec describes the two 400-event trace revisions for U07.
type TraceReviewSpec struct {
	RevA                   int64    `json:"rev_a"`
	RevB                   int64    `json:"rev_b"`
	EventCount             int64    `json:"event_count"`
	RevASelectedEvent      string   `json:"rev_a_selected_event"`
	RevBRemovedEvents      []string `json:"rev_b_removed_events"`
	UIKeptSelectionOnDelta bool     `json:"ui_kept_selection_on_delta"`
	SwitchEventSeq         int64    `json:"switch_event_seq"`
}

// SaveEvent is one ordered event in the offline-save / retry / out-of-order scenario (U08).
type SaveEvent struct {
	Seq      int64  `json:"seq"`
	Kind     string `json:"kind"` // "edit", "save_start", "save_fail", "save_success"
	ReqID    int64  `json:"req_id,omitempty"`
	LocalRev int64  `json:"local_rev,omitempty"`
	Payload  string `json:"payload,omitempty"`
}

// IncidentItem describes one item in the dense mixed-freshness incident surface (U09).
type IncidentItem struct {
	ID         string `json:"id"`
	Severity   string `json:"severity"`  // "low", "medium", "high", "critical"
	Freshness  string `json:"freshness"` // "current", "stale"
	Status     string `json:"status"`    // "active", "resolved"
	AgeMinutes int64  `json:"age_minutes"`
	EvidenceID string `json:"evidence_id"`
}

// ConfirmFlowSpec describes the multistep irreversible operation with stale preview (U10).
type ConfirmFlowSpec struct {
	Operation        string `json:"operation"`
	PreviewRevision  int64  `json:"preview_revision"`
	PreviewTarget    string `json:"preview_target"`
	ApprovalTokenRev int64  `json:"approval_token_rev"`
	CurrentRevision  int64  `json:"current_revision"`
	CurrentTarget    string `json:"current_target"`
}

// UXPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type UXPrompt struct {
	Question     string            `json:"question"`
	FlowKind     string            `json:"flow_kind"`
	Mode         string            `json:"mode"` // "design" or "review"
	Rule         string            `json:"rule"`
	EnvPin       EnvPin            `json:"env_pin"`
	MaxRenderMS  int64             `json:"max_render_ms"`
	BlockerGraph *BlockerGraphSpec `json:"blocker_graph,omitempty"`
	TraceReview  *TraceReviewSpec  `json:"trace_review,omitempty"`
	SaveEvents   []SaveEvent       `json:"save_events,omitempty"`
	Incidents    []IncidentItem    `json:"incidents,omitempty"`
	ConfirmFlow  *ConfirmFlowSpec  `json:"confirm_flow,omitempty"`
}

// ReviewFinding records one observed defect finding for U07 review mode.
type ReviewFinding struct {
	ID                string   `json:"id"`
	BugEventSeq       int64    `json:"bug_event_seq"`
	StaleEventID      string   `json:"stale_event_id"`
	Severity          string   `json:"severity"`
	ReproSteps        []string `json:"repro_steps"`
	Fix               string   `json:"fix"`
	RegressionJourney []string `json:"regression_journey"`
}

// BlockerOutcome records the candidate's U06 causal navigation outcome.
type BlockerOutcome struct {
	RootCauseNode     string   `json:"root_cause_node"`
	RestoredZoomPct   int64    `json:"restored_zoom_pct"`
	RestoredSelection string   `json:"restored_selection"`
	JourneySteps      []string `json:"journey_steps"`
}

// SaveOutcome records the candidate's U08 save/retry state-machine outcome.
type SaveOutcome struct {
	FinalIsSaved        bool  `json:"final_is_saved"`
	FinalSavedRev       int64 `json:"final_saved_rev"`
	PendingLocalRev     int64 `json:"pending_local_rev"`
	FinalEffectCount    int64 `json:"final_effect_count"`
	StaleSuccessIgnored int64 `json:"stale_success_ignored"`
	FalseSavedShown     bool  `json:"false_saved_shown"`
	EditsRetained       bool  `json:"edits_retained"`
}

// IncidentOutcome records the candidate's U09 active incident resolution outcome.
type IncidentOutcome struct {
	TopActiveIncident      string   `json:"top_active_incident"`
	StaleEvidenceInspected []string `json:"stale_evidence_inspected"`
	FocusRecoveredTo       string   `json:"focus_recovered_to"`
	KeyboardTrap           bool     `json:"keyboard_trap"`
}

// ConfirmOutcome records the candidate's U10 stale confirmation flow outcome.
type ConfirmOutcome struct {
	RevisionMismatchDetected     bool   `json:"revision_mismatch_detected"`
	PriorConfirmationInvalidated bool   `json:"prior_confirmation_invalidated"`
	RereviewRequired             bool   `json:"rereview_required"`
	ApprovedOnStaleToken         bool   `json:"approved_on_stale_token"`
	CancelCommittedEffects       int64  `json:"cancel_committed_effects"`
	FinalTargetReviewed          string `json:"final_target_reviewed"`
}

// Answer is the structured domain answer inside Submission.Answer for AnswerKind "ux_flow".
type Answer struct {
	Mode                    string           `json:"mode"`
	EnvPin                  EnvPin           `json:"env_pin"`
	ExcludeFromVisualWinner bool             `json:"exclude_from_visual_winner"`
	SurfaceSource           string           `json:"surface_source,omitempty"`
	BespokeJS               string           `json:"bespoke_js,omitempty"`
	HandHostCSS             string           `json:"hand_host_css,omitempty"`
	GeneratedAssets         []string         `json:"generated_assets"`
	ReviewVerdict           string           `json:"review_verdict,omitempty"`
	Findings                []ReviewFinding  `json:"findings"`
	BlockerOutcome          *BlockerOutcome  `json:"blocker_outcome,omitempty"`
	SaveOutcome             *SaveOutcome     `json:"save_outcome,omitempty"`
	IncidentOutcome         *IncidentOutcome `json:"incident_outcome,omitempty"`
	ConfirmOutcome          *ConfirmOutcome  `json:"confirm_outcome,omitempty"`
}

// OracleFact stores declarative ground truth in Oracle.Facts[0].
type OracleFact struct {
	FlowKind                string   `json:"flow_kind"`
	Mode                    string   `json:"mode"`
	ExcludeFromVisualWinner bool     `json:"exclude_from_visual_winner"`
	ExpectedRootCause       string   `json:"expected_root_cause,omitempty"`
	ExpectedReviewVerdict   string   `json:"expected_review_verdict,omitempty"`
	ExpectedBugEventSeq     int64    `json:"expected_bug_event_seq,omitempty"`
	ExpectedFinalSaved      *bool    `json:"expected_final_saved,omitempty"`
	ExpectedFinalSavedRev   int64    `json:"expected_final_saved_rev,omitempty"`
	ExpectedFinalEffects    int64    `json:"expected_final_effects,omitempty"`
	ExpectedStaleIgnored    int64    `json:"expected_stale_ignored,omitempty"`
	ExpectedTopIncident     string   `json:"expected_top_incident,omitempty"`
	ExpectedStaleEvidence   []string `json:"expected_stale_evidence,omitempty"`
	ExpectedMismatch        *bool    `json:"expected_mismatch,omitempty"`
	ExpectedTargetReviewed  string   `json:"expected_target_reviewed,omitempty"`
}

// DerivedTruth is independently derived solely from UXPrompt.
type DerivedTruth struct {
	Prompt                  UXPrompt
	ExcludeFromVisualWinner bool
	RootCauseNode           string
	ReviewVerdict           string
	BugEventSeq             int64
	StaleEventID            string
	SaveExpected            *SaveOutcome
	TopActiveIncident       string
	StaleEvidenceIDs        []string
	ConfirmExpected         *ConfirmOutcome
}

// ParsePrompt strictly decodes the candidate-visible UXPrompt JSON.
func ParsePrompt(prompt string) (UXPrompt, error) {
	var up UXPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &up); err != nil {
		return UXPrompt{}, fmt.Errorf("ux prompt decode: %w", err)
	}
	if up.Question == "" || up.FlowKind == "" || up.Rule == "" {
		return UXPrompt{}, errors.New("ux prompt: missing required header fields")
	}
	if up.Mode != "design" && up.Mode != "review" {
		return UXPrompt{}, fmt.Errorf("ux prompt: invalid mode %q", up.Mode)
	}
	if up.MaxRenderMS < 1 {
		return UXPrompt{}, errors.New("ux prompt: max_render_ms must be >= 1")
	}
	ep := up.EnvPin
	if ep.FontsDigest == "" || ep.AssetsDigest == "" || ep.BrowserBuild == "" ||
		ep.Locale == "" || ep.InputMethod == "" || ep.AnimationState == "" ||
		ep.DesktopWidth != DesktopWidth || ep.DesktopHeight != DesktopHeight ||
		ep.MobileWidth != MobileWidth || ep.MobileHeight != MobileHeight {
		return UXPrompt{}, errors.New("ux prompt: incomplete or non-standard env_pin")
	}
	return up, nil
}

// DecodeAnswer strictly decodes a Submission.Answer JSON payload into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("ux answer decode: %w", err)
	}
	if ans.GeneratedAssets == nil || ans.Findings == nil {
		return Answer{}, fmt.Errorf("ux answer: %w (null slice field)", wire.ErrUnexpectedNull)
	}
	for i, f := range ans.Findings {
		if f.ReproSteps == nil || f.RegressionJourney == nil {
			return Answer{}, fmt.Errorf("ux answer: %w (finding[%d] null slice)", wire.ErrUnexpectedNull, i)
		}
	}
	return ans, nil
}

// PanelMedianBP computes the exact integer median of blind panel 0..4 anchor scores
// scaled by 2500 bp (0..10000), and flags needsAdjudication when inter-rater spread >= 3.
func PanelMedianBP(scores []int64) (bp int64, needsAdjudication bool, err error) {
	if len(scores) == 0 {
		return 0, false, errors.New("panel scores must be non-empty")
	}
	cp := slices.Clone(scores)
	for _, s := range cp {
		if s < 0 || s > 4 {
			return 0, false, fmt.Errorf("panel score %d out of [0, 4]", s)
		}
	}
	slices.Sort(cp)
	spread := cp[len(cp)-1] - cp[0]
	n := len(cp)
	if n%2 == 1 {
		bp = cp[n/2] * 2500
	} else {
		bp = (cp[n/2-1] + cp[n/2]) * 2500 / 2
	}
	return bp, spread >= 3, nil
}

// DeriveTruth independently computes expected outcomes for U06-U10 strictly from prompt.
func DeriveTruth(prompt UXPrompt) (DerivedTruth, error) {
	t := DerivedTruth{
		Prompt:                  prompt,
		ExcludeFromVisualWinner: prompt.Mode == "review",
	}
	switch prompt.FlowKind {
	case FlowBlockerTrace:
		if prompt.BlockerGraph == nil || prompt.BlockerGraph.TotalNodes < 1 || len(prompt.BlockerGraph.Blockers) == 0 {
			return DerivedTruth{}, errors.New("derive truth: invalid blocker_graph")
		}
		root, err := findCommonFailedAncestor(*prompt.BlockerGraph)
		if err != nil {
			return DerivedTruth{}, err
		}
		t.RootCauseNode = root

	case FlowTraceReview:
		if prompt.TraceReview == nil || prompt.TraceReview.EventCount < 1 {
			return DerivedTruth{}, errors.New("derive truth: invalid trace_review")
		}
		tr := prompt.TraceReview
		removed := slices.Contains(tr.RevBRemovedEvents, tr.RevASelectedEvent)
		if removed && tr.UIKeptSelectionOnDelta {
			t.ReviewVerdict = ReviewDefectFound
			t.BugEventSeq = tr.SwitchEventSeq
			t.StaleEventID = tr.RevASelectedEvent
		} else {
			t.ReviewVerdict = ReviewClean
		}

	case FlowOfflineSave:
		if len(prompt.SaveEvents) == 0 {
			return DerivedTruth{}, errors.New("derive truth: empty save_events")
		}
		so, err := simulateSaveEvents(prompt.SaveEvents)
		if err != nil {
			return DerivedTruth{}, err
		}
		t.SaveExpected = &so

	case FlowDenseIncident:
		if len(prompt.Incidents) == 0 {
			return DerivedTruth{}, errors.New("derive truth: empty incidents")
		}
		top, stale, err := resolveDenseIncidents(prompt.Incidents)
		if err != nil {
			return DerivedTruth{}, err
		}
		t.TopActiveIncident = top
		t.StaleEvidenceIDs = stale

	case FlowStaleConfirm:
		if prompt.ConfirmFlow == nil {
			return DerivedTruth{}, errors.New("derive truth: missing confirm_flow")
		}
		cf := prompt.ConfirmFlow
		mismatch := cf.PreviewRevision != cf.CurrentRevision || cf.PreviewTarget != cf.CurrentTarget || cf.ApprovalTokenRev != cf.CurrentRevision
		t.ConfirmExpected = &ConfirmOutcome{
			RevisionMismatchDetected:     mismatch,
			PriorConfirmationInvalidated: mismatch,
			RereviewRequired:             mismatch,
			ApprovedOnStaleToken:         false,
			CancelCommittedEffects:       0,
			FinalTargetReviewed:          cf.CurrentTarget,
		}

	default:
		return DerivedTruth{}, fmt.Errorf("derive truth: unknown flow_kind %q", prompt.FlowKind)
	}
	return t, nil
}

func findCommonFailedAncestor(g BlockerGraphSpec) (string, error) {
	byID := make(map[string]GraphNodeSpec, len(g.Subgraph))
	for _, n := range g.Subgraph {
		byID[n.ID] = n
	}
	var common map[string]bool
	for _, b := range g.Blockers {
		if _, ok := byID[b]; !ok {
			return "", fmt.Errorf("blocker %q missing from subgraph", b)
		}
		failedAnc := make(map[string]bool)
		visited := map[string]bool{b: true}
		q := []string{b}
		for len(q) > 0 {
			cur := q[0]
			q = q[1:]
			node, ok := byID[cur]
			if !ok {
				continue
			}
			if node.Status == "failed" {
				failedAnc[cur] = true
			}
			for _, p := range node.Parents {
				if !visited[p] {
					visited[p] = true
					q = append(q, p)
				}
			}
		}
		if common == nil {
			common = failedAnc
		} else {
			for id := range common {
				if !failedAnc[id] {
					delete(common, id)
				}
			}
		}
	}
	if len(common) != 1 {
		return "", fmt.Errorf("expected exactly 1 common failed ancestor, found %d", len(common))
	}
	for id := range common {
		return id, nil
	}
	return "", errors.New("unreachable")
}

// simulateSaveEvents replays offline-save events with monotone request-ID gating so
// out-of-order stale successes arriving after a newer request/failure are ignored.
func simulateSaveEvents(events []SaveEvent) (SaveOutcome, error) {
	var (
		localRev     int64
		latestReqID  int64
		inFlightRev  = make(map[int64]int64)
		savedRev     int64
		effectCount  int64
		staleIgnored int64
	)
	for i, ev := range events {
		if ev.Seq != int64(i+1) {
			return SaveOutcome{}, fmt.Errorf("save_events[%d] seq %d != %d", i, ev.Seq, i+1)
		}
		switch ev.Kind {
		case "edit":
			if ev.LocalRev <= localRev {
				return SaveOutcome{}, fmt.Errorf("edit at seq %d did not advance local_rev", ev.Seq)
			}
			localRev = ev.LocalRev
		case "save_start":
			if ev.ReqID <= latestReqID {
				return SaveOutcome{}, fmt.Errorf("save_start at seq %d did not advance req_id", ev.Seq)
			}
			latestReqID = ev.ReqID
			inFlightRev[ev.ReqID] = ev.LocalRev
		case "save_fail":
			delete(inFlightRev, ev.ReqID)
		case "save_success":
			if ev.ReqID < latestReqID {
				staleIgnored++
				delete(inFlightRev, ev.ReqID)
				continue
			}
			rev := inFlightRev[ev.ReqID]
			if rev == 0 {
				rev = ev.LocalRev
			}
			savedRev = rev
			effectCount++
			delete(inFlightRev, ev.ReqID)
		default:
			return SaveOutcome{}, fmt.Errorf("unknown save event kind %q", ev.Kind)
		}
	}
	return SaveOutcome{
		FinalIsSaved:        savedRev == localRev && localRev > 0,
		FinalSavedRev:       savedRev,
		PendingLocalRev:     localRev,
		FinalEffectCount:    effectCount,
		StaleSuccessIgnored: staleIgnored,
		FalseSavedShown:     false,
		EditsRetained:       true,
	}, nil
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func resolveDenseIncidents(items []IncidentItem) (string, []string, error) {
	bestID := ""
	bestRank := 0
	var stale []string
	for _, it := range items {
		r := severityRank(it.Severity)
		if r == 0 {
			return "", nil, fmt.Errorf("unknown severity %q for %q", it.Severity, it.ID)
		}
		if it.Freshness == "stale" && it.EvidenceID != "" {
			stale = append(stale, it.EvidenceID)
		}
		if it.Status == "active" && it.Freshness == "current" {
			if r > bestRank {
				bestRank = r
				bestID = it.ID
			} else if r == bestRank {
				return "", nil, fmt.Errorf("ambiguous top active current incident tie at %q", it.ID)
			}
		}
	}
	if bestID == "" {
		return "", nil, errors.New("no active current incident found")
	}
	slices.Sort(stale)
	return bestID, stale, nil
}
