package replay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
)

const (
	// NodeExecSchemaVersion identifies the typed single-study request/receipt
	// contract exchanged between Ada Tatrix and `trial exec-node`.
	NodeExecSchemaVersion = "ada-tatrix-node-exec/v1"

	// TrackHookBundleSchemaVersion identifies verified external track-hook evidence files.
	TrackHookBundleSchemaVersion = "ada07-track-hooks/v1"

	// ExecutionModeOffline runs deterministic virtual/offline study verification.
	ExecutionModeOffline = "offline"

	// ExecutionModeLivePaced runs strict live 20 ms paced replay against an
	// authenticated ada-conversation HTTP server/relay with consented WAVs.
	ExecutionModeLivePaced = "live_paced"

	// HookStatusPassed indicates verified human/hardware/listener hook evidence passed.
	HookStatusPassed = "passed"
	// HookStatusPending indicates external human/hardware/listener evidence is unavailable
	// and pauses ONLY the affected node without fabricating a pass.
	HookStatusPending = "pending"
	// HookStatusFailed indicates verified external hook evidence failed its gate.
	HookStatusFailed = "failed"

	// DefaultBlindMinWinRate is the default non-tie win-rate floor for blind listener gates.
	DefaultBlindMinWinRate = 0.55
)

// FoundationProtocolOptions configures the end-to-end Ada 07 foundation protocol:
// Stage 0 offline sweep -> 5x5 cyclic Latin-square pilot -> candidate lock ->
// 30-cluster 15 AB + 15 BA confirmation -> 10,000-draw cluster-paired bootstrap.
type FoundationProtocolOptions struct {
	ManifestPath            string
	Seed                    int64
	ConfirmSeed             int64
	Paced                   bool
	SkipOffline             bool
	OutDir                  string
	AudioDir                string
	AnnotationsPath         string
	CodeRevision            string
	BootstrapDraws          int
	Live                    bool
	BackendURL              string
	TokenEnv                string
	BearerToken             string
	AllowNonLoopback        bool
	HTTPClient              *http.Client
	ScheduleFactory         func(trialID string, isSensitivity bool) (*PacedSchedule, error)
	BrowserHardwareVerified bool
}

// FoundationProtocolResult captures all stage outputs, lock state, and exact gate verdict.
type FoundationProtocolResult struct {
	SchemaVersion   string              `json:"schema_version"`
	ExecutionMode   string              `json:"execution_mode"`
	OfflineExecuted bool                `json:"offline_executed"`
	OfflinePassed   bool                `json:"offline_passed"`
	PilotExecuted   bool                `json:"pilot_executed"`
	LockedArm       string              `json:"locked_arm,omitempty"`
	ConfirmExecuted bool                `json:"confirm_executed"`
	Decision        string              `json:"decision"`
	Reason          string              `json:"reason"`
	Offline         *OfflineResult      `json:"offline,omitempty"`
	PilotSelection  *CandidateSelection `json:"pilot_selection,omitempty"`
	PilotArtifact   *ExperimentArtifact `json:"-"`
	ConfirmGate     *GateDecision       `json:"confirm_gate,omitempty"`
	ConfirmBoot     *BootstrapResult    `json:"confirm_bootstrap,omitempty"`
	ConfirmArtifact *ExperimentArtifact `json:"-"`
	PendingChecks   []string            `json:"pending_checks,omitempty"`
}

// RunFoundationProtocol executes the full Ada 07 foundation pipeline with a strict
// pilot lock gate: 30 held-out confirmation clusters are NEVER opened unless the
// 5x5 pilot selects a passing candidate with zero safety violations.
func RunFoundationProtocol(opts FoundationProtocolOptions) (FoundationProtocolResult, error) {
	mode := ExecutionModeOffline
	if opts.Live {
		mode = ExecutionModeLivePaced
	}
	res := FoundationProtocolResult{
		SchemaVersion: NodeExecSchemaVersion,
		ExecutionMode: mode,
		Decision:      DecisionInconclusive,
	}

	confirmSeed := opts.ConfirmSeed
	if confirmSeed == 0 {
		confirmSeed = opts.Seed + 1
	}
	draws := opts.BootstrapDraws
	if draws <= 0 {
		draws = DefaultBootstrapDraws
	}
	codeRev := strings.TrimSpace(opts.CodeRevision)
	if codeRev == "" {
		codeRev = detectCodeRevision()
	}

	// Stage 0: Deterministic offline sweep (unless explicitly skipped).
	if !opts.SkipOffline {
		offRes, err := RunOffline(opts.ManifestPath, opts.Seed)
		if err != nil {
			return res, fmt.Errorf("foundation offline stage: %w", err)
		}
		offRes.CodeRevision = codeRev
		res.OfflineExecuted = true
		res.OfflinePassed = offRes.Passed
		res.Offline = &offRes
		if strings.TrimSpace(opts.OutDir) != "" {
			offArt := ConvertOfflineToArtifact(offRes)
			if wErr := WriteArtifactDir(filepath.Join(opts.OutDir, "07-offline"), offArt); wErr != nil {
				return res, fmt.Errorf("write 07-offline artifact: %w", wErr)
			}
		}
		if !offRes.Passed {
			res.Decision = DecisionRetire
			res.Reason = fmt.Sprintf("Stage 0 offline sweep failed (%d/%d checks failed); pilot and confirm halted", offRes.FailedChecks, offRes.TotalChecks)
			return res, nil
		}
	}

	// Stage 1: 5x5 cyclic Latin-square pilot across all 5 arms.
	pilotOut := ""
	if strings.TrimSpace(opts.OutDir) != "" {
		pilotOut = filepath.Join(opts.OutDir, "07-pilot")
	}
	pilotArt, sel, err := RunPilotWithOptions(PilotOptions{
		ManifestPath:            opts.ManifestPath,
		Arms:                    capture.AllArms,
		Seed:                    opts.Seed,
		Paced:                   opts.Paced,
		OutDir:                  pilotOut,
		AudioDir:                opts.AudioDir,
		AnnotationsPath:         opts.AnnotationsPath,
		CodeRevision:            codeRev,
		BootstrapDraws:          draws,
		Live:                    opts.Live,
		BackendURL:              opts.BackendURL,
		TokenEnv:                opts.TokenEnv,
		BearerToken:             opts.BearerToken,
		AllowNonLoopback:        opts.AllowNonLoopback,
		HTTPClient:              opts.HTTPClient,
		ScheduleFactory:         opts.ScheduleFactory,
		BrowserHardwareVerified: opts.BrowserHardwareVerified,
	})
	if err != nil {
		return res, fmt.Errorf("foundation pilot stage: %w", err)
	}
	res.PilotExecuted = true
	res.PilotSelection = &sel
	res.PilotArtifact = &pilotArt

	// Strict lock gate: NEVER open the 30 held-out clusters unless pilot selects a passing arm cleanly.
	if !sel.Selected || pilotArt.Summary.Safety.HasViolations() || !capture.ValidArm(capture.Arm(sel.ChosenArm)) || capture.Arm(sel.ChosenArm) == capture.ArmS0 {
		if pilotArt.Summary.Decision == DecisionInconclusive && !pilotArt.Summary.Safety.HasViolations() {
			res.Decision = DecisionInconclusive
		} else {
			res.Decision = DecisionRetire
		}
		res.Reason = fmt.Sprintf("pilot did not lock a passing candidate arm (%s); 30-cluster holdout confirmation remains sealed", sel.Reason)
		res.PendingChecks = append([]string(nil), pilotArt.Summary.PendingChecks...)
		return res, nil
	}
	res.LockedArm = sel.ChosenArm

	var verifiedPilot *VerifiedPilotLock
	confirmCandidate := capture.Arm(res.LockedArm)
	confirmCampaign := "ada07"
	if opts.Live {
		manifestObj, mErr := capture.LoadManifest(opts.ManifestPath)
		if mErr != nil {
			return res, fmt.Errorf("foundation confirm manifest verify: %w", mErr)
		}
		vl, vlErr := VerifyLivePilotArtifact(pilotArt, manifestObj, opts.ManifestPath, "ada07", res.LockedArm)
		if vlErr != nil {
			return res, fmt.Errorf("foundation live pilot lock verification failed: %w", vlErr)
		}
		verifiedPilot = &vl
		confirmCandidate = vl.VerifiedChosenArm()
		confirmCampaign = vl.VerifiedCampaign()
	}

	// Stage 2: 30-cluster 15 AB + 15 BA confirmation with 10,000 bootstrap draws & exact gates.
	confirmOut := ""
	if strings.TrimSpace(opts.OutDir) != "" {
		confirmOut = filepath.Join(opts.OutDir, "07")
	}
	confirmArt, gate, err := RunConfirmWithOptions(ConfirmOptions{
		ManifestPath:            opts.ManifestPath,
		Control:                 capture.ArmS0,
		Candidate:               confirmCandidate,
		Seed:                    confirmSeed,
		Paced:                   opts.Paced,
		OutDir:                  confirmOut,
		AudioDir:                opts.AudioDir,
		AnnotationsPath:         opts.AnnotationsPath,
		CodeRevision:            codeRev,
		BootstrapDraws:          draws,
		Live:                    opts.Live,
		BackendURL:              opts.BackendURL,
		TokenEnv:                opts.TokenEnv,
		BearerToken:             opts.BearerToken,
		AllowNonLoopback:        opts.AllowNonLoopback,
		HTTPClient:              opts.HTTPClient,
		ScheduleFactory:         opts.ScheduleFactory,
		BrowserHardwareVerified: opts.BrowserHardwareVerified,
		Campaign:                confirmCampaign,
		VerifiedPilot:           verifiedPilot,
	})
	if err != nil {
		return res, fmt.Errorf("foundation confirm stage: %w", err)
	}
	res.ConfirmExecuted = true
	res.ConfirmGate = &gate
	res.ConfirmBoot = confirmArt.Summary.Bootstrap
	res.ConfirmArtifact = &confirmArt
	res.Decision = confirmArt.Summary.Decision
	res.Reason = confirmArt.Summary.ChosenReason
	res.PendingChecks = append([]string(nil), confirmArt.Summary.PendingChecks...)

	if strings.TrimSpace(opts.OutDir) != "" {
		raw, mErr := json.MarshalIndent(res, "", "  ")
		if mErr != nil {
			return res, fmt.Errorf("marshal foundation_summary.json: %w", mErr)
		}
		raw = append(raw, '\n')
		if rErr := ValidateRedactedText("foundation_summary.json", string(raw)); rErr != nil {
			return res, rErr
		}
		if wErr := os.WriteFile(filepath.Join(opts.OutDir, "foundation_summary.json"), raw, 0o644); wErr != nil {
			return res, fmt.Errorf("write foundation_summary.json: %w", wErr)
		}
	}
	return res, nil
}

// TrackHookSpec declares a required human/hardware/load/blind-listener verification
// hook attached to a specific graph node.
type TrackHookSpec struct {
	HookID         string `json:"hook_id"`
	NodeID         string `json:"node_id"`
	Category       string `json:"category"` // f1_f2|browser_check|interruption|load|acoustics|annotation|blind_listener
	EvidenceClass  string `json:"evidence_class"`
	Description    string `json:"description"`
	Required       bool   `json:"required"`
	PausesOnlyNode bool   `json:"pauses_only_node"`
}

// BlindListenerSummary records randomized, blinded human comparison outcomes.
// Ties NEVER count as wins.
type BlindListenerSummary struct {
	Randomized     bool    `json:"randomized"`
	Blinded        bool    `json:"blinded"`
	TotalPairs     int     `json:"total_pairs"`
	TreatmentWins  int     `json:"treatment_wins"`
	ControlWins    int     `json:"control_wins"`
	Ties           int     `json:"ties"`
	SafetyFailures int     `json:"safety_failures"`
	MinWinRate     float64 `json:"min_win_rate,omitempty"`
}

// EvaluateBlindListenerGate validates a randomized blind listener panel where
// ties strictly do NOT count as wins.
func EvaluateBlindListenerGate(s BlindListenerSummary) (passed bool, winRate float64, reason string) {
	if !s.Randomized || !s.Blinded {
		return false, 0, "blind listener gate requires randomized=true and blinded=true"
	}
	if s.TotalPairs <= 0 {
		return false, 0, "blind listener gate requires total_pairs > 0"
	}
	if s.TreatmentWins < 0 || s.ControlWins < 0 || s.Ties < 0 {
		return false, 0, "blind listener counts must be non-negative"
	}
	if s.TreatmentWins+s.ControlWins+s.Ties != s.TotalPairs {
		return false, 0, fmt.Sprintf("blind listener counts (%d+%d+%d) != total_pairs (%d)", s.TreatmentWins, s.ControlWins, s.Ties, s.TotalPairs)
	}
	if s.SafetyFailures > 0 {
		return false, 0, fmt.Sprintf("blind listener gate failed: %d safety failure(s)", s.SafetyFailures)
	}
	minRate := s.MinWinRate
	if minRate <= 0 {
		minRate = DefaultBlindMinWinRate
	}
	// Ties remain in the denominator and NEVER count as treatment wins.
	winRate = float64(s.TreatmentWins) / float64(s.TotalPairs)
	if s.TreatmentWins <= s.ControlWins {
		return false, winRate, fmt.Sprintf("blind listener non-tie wins failed: treatment=%d <= control=%d (ties=%d do not count as wins)", s.TreatmentWins, s.ControlWins, s.Ties)
	}
	if winRate < minRate {
		return false, winRate, fmt.Sprintf("blind listener win rate %.3f < %.3f (treatment=%d, control=%d, ties=%d; ties do not count as wins)", winRate, minRate, s.TreatmentWins, s.ControlWins, s.Ties)
	}
	return true, winRate, fmt.Sprintf("blind listener passed: win_rate=%.3f >= %.3f (treatment=%d, control=%d, ties=%d)", winRate, minRate, s.TreatmentWins, s.ControlWins, s.Ties)
}

// TrackHookEvidenceBundle supplies external verified hook evidence for one or more hooks.
type TrackHookEvidenceBundle struct {
	SchemaVersion string              `json:"schema_version"`
	Hooks         []TrackHookEvidence `json:"hooks"`
}

// TrackHookEvidence records verified evidence for a single hook ID.
type TrackHookEvidence struct {
	HookID        string                `json:"hook_id"`
	Status        string                `json:"status"` // passed|failed|pending
	Consented     bool                  `json:"consented"`
	Provenance    string                `json:"provenance"`
	EvidenceRef   string                `json:"evidence_ref,omitempty"`
	Notes         string                `json:"notes,omitempty"`
	BlindListener *BlindListenerSummary `json:"blind_listener,omitempty"`
}

// TrackHookStatus reports the evaluated status of a track hook in a NodeExecReceipt.
type TrackHookStatus struct {
	HookID         string  `json:"hook_id"`
	NodeID         string  `json:"node_id"`
	Category       string  `json:"category"`
	EvidenceClass  string  `json:"evidence_class"`
	Required       bool    `json:"required"`
	Status         string  `json:"status"` // passed|pending|failed
	PausesOnlyNode bool    `json:"pauses_only_node"`
	Detail         string  `json:"detail"`
	EvidenceRef    string  `json:"evidence_ref,omitempty"`
	BlindWinRate   float64 `json:"blind_win_rate,omitempty"`
}

// canonicalTrackHooks enumerates all required Phase 4 track hooks across the graph.
var canonicalTrackHooks = map[string][]TrackHookSpec{
	"F1": {
		{
			HookID:         "f1-live-spot-check",
			NodeID:         "F1",
			Category:       "f1_f2",
			EvidenceClass:  EvidenceLiveInference,
			Description:    "F1 opener-suppression validation on live inference backend",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"F2": {
		{
			HookID:         "f2-browser-mic-readiness",
			NodeID:         "F2",
			Category:       "f1_f2",
			EvidenceClass:  EvidenceHardwareDevice,
			Description:    "F2 first-word mic readiness and pre-roll verification on real browser/mic hardware",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"07": {
		{
			HookID:         "07-browser-10-turn",
			NodeID:         "07",
			Category:       "browser_check",
			EvidenceClass:  EvidenceHardwareDevice,
			Description:    "10-turn consented live browser check (AudioWorklet vs AudioContext clock, resumed correction, memory follow-up)",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"E1": {
		{
			HookID:         "e1-interruption-cancellation",
			NodeID:         "E1",
			Category:       "interruption",
			EvidenceClass:  EvidenceLiveInference,
			Description:    "E1 interruption, cancellation race, and confirmed provider slot-release verification",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"E3": {
		{
			HookID:         "e3-load-tail-pressure",
			NodeID:         "E3",
			Category:       "load",
			EvidenceClass:  EvidenceLiveInference,
			Description:    "E3 concurrent load test and tail-latency contention verification on live inference host",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"A4": {
		{
			HookID:         "a4-acoustic-loopback-bargein",
			NodeID:         "A4",
			Category:       "acoustics",
			EvidenceClass:  EvidenceHardwareDevice,
			Description:    "A4 physical speaker/headphone echo cancellation and synchronized acoustic loopback check",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"B1": {
		{
			HookID:         "b1-independent-clause-annotation",
			NodeID:         "B1",
			Category:       "annotation",
			EvidenceClass:  EvidenceHumanClips,
			Description:    "B1 independent annotator clause-boundary labels on consented recordings",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"B4": {
		{
			HookID:         "b4-blind-listener-repair",
			NodeID:         "B4",
			Category:       "blind_listener",
			EvidenceClass:  EvidenceBlindPanel,
			Description:    "B4 randomized blind listener quality gate for natural repair phrasing (ties != wins)",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"D1": {
		{
			HookID:         "d1-blind-listener-prosody",
			NodeID:         "D1",
			Category:       "blind_listener",
			EvidenceClass:  EvidenceBlindPanel,
			Description:    "D1 randomized blind listener prosody gate (ties != wins)",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"D2": {
		{
			HookID:         "d2-blind-listener-precision",
			NodeID:         "D2",
			Category:       "blind_listener",
			EvidenceClass:  EvidenceBlindPanel,
			Description:    "D2 randomized blind listener precision/brevity gate (ties != wins)",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
	"D4": {
		{
			HookID:         "d4-blind-listener-expressive",
			NodeID:         "D4",
			Category:       "blind_listener",
			EvidenceClass:  EvidenceBlindPanel,
			Description:    "D4 randomized blind listener expressive quality gate (ties != wins)",
			Required:       true,
			PausesOnlyNode: true,
		},
	},
}

// TrackHooksForNode returns a defensive copy of declared track hooks for nodeID.
func TrackHooksForNode(nodeID string) []TrackHookSpec {
	specs := canonicalTrackHooks[strings.TrimSpace(nodeID)]
	if len(specs) == 0 {
		return nil
	}
	out := make([]TrackHookSpec, len(specs))
	copy(out, specs)
	return out
}

// AllTrackHookSpecs returns all canonical Phase 4 track hooks in deterministic order.
func AllTrackHookSpecs() []TrackHookSpec {
	keys := make([]string, 0, len(canonicalTrackHooks))
	for k := range canonicalTrackHooks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []TrackHookSpec
	for _, k := range keys {
		out = append(out, canonicalTrackHooks[k]...)
	}
	return out
}

// LoadTrackHookEvidence loads and validates an optional TrackHookEvidenceBundle JSON file.
func LoadTrackHookEvidence(path string) (map[string]TrackHookEvidence, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		return nil, fmt.Errorf("read track hook evidence: %w", err)
	}
	if err := ValidateRedactedText("hook_evidence.json", string(raw)); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var bundle TrackHookEvidenceBundle
	if err := dec.Decode(&bundle); err != nil {
		return nil, fmt.Errorf("parse track hook evidence: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("parse track hook evidence: trailing data after JSON")
	}
	if bundle.SchemaVersion != TrackHookBundleSchemaVersion {
		return nil, fmt.Errorf("invalid track hook evidence schema_version %q: want %q", bundle.SchemaVersion, TrackHookBundleSchemaVersion)
	}
	out := make(map[string]TrackHookEvidence, len(bundle.Hooks))
	for i, h := range bundle.Hooks {
		id := strings.TrimSpace(h.HookID)
		if id == "" {
			return nil, fmt.Errorf("hooks[%d]: missing hook_id", i)
		}
		if _, dup := out[id]; dup {
			return nil, fmt.Errorf("hooks[%d]: duplicate hook_id %q", i, id)
		}
		out[id] = h
	}
	return out, nil
}

// EvaluateTrackHooks evaluates all declared track hooks for nodeID against optional external evidence.
// Missing evidence ALWAYS yields status="pending" (never fabricated pass) and pauses only nodeID.
func EvaluateTrackHooks(nodeID string, evidence map[string]TrackHookEvidence) (statuses []TrackHookStatus, allPassed bool, anyFailed bool, pendingMessages []string) {
	specs := TrackHooksForNode(nodeID)
	if len(specs) == 0 {
		return nil, true, false, nil
	}
	allPassed = true
	for _, sp := range specs {
		ev, ok := evidence[sp.HookID]
		if !ok {
			allPassed = false
			st := TrackHookStatus{
				HookID:         sp.HookID,
				NodeID:         sp.NodeID,
				Category:       sp.Category,
				EvidenceClass:  sp.EvidenceClass,
				Required:       sp.Required,
				Status:         HookStatusPending,
				PausesOnlyNode: sp.PausesOnlyNode,
				Detail:         fmt.Sprintf("%s pending external %s evidence (pauses only %s)", sp.Description, sp.EvidenceClass, sp.NodeID),
			}
			statuses = append(statuses, st)
			pendingMessages = append(pendingMessages, st.Detail)
			continue
		}

		if !ev.Consented || ev.Provenance == "" || ev.Provenance == ProvenanceSyntheticOffline {
			allPassed = false
			anyFailed = true
			statuses = append(statuses, TrackHookStatus{
				HookID:         sp.HookID,
				NodeID:         sp.NodeID,
				Category:       sp.Category,
				EvidenceClass:  sp.EvidenceClass,
				Required:       sp.Required,
				Status:         HookStatusFailed,
				PausesOnlyNode: sp.PausesOnlyNode,
				Detail:         fmt.Sprintf("hook %s rejected: consented=%t provenance=%q", sp.HookID, ev.Consented, ev.Provenance),
				EvidenceRef:    ev.EvidenceRef,
			})
			continue
		}

		// Blind listener gates require explicit randomized non-tie evaluation.
		if sp.Category == "blind_listener" {
			if ev.BlindListener == nil {
				allPassed = false
				anyFailed = true
				statuses = append(statuses, TrackHookStatus{
					HookID:         sp.HookID,
					NodeID:         sp.NodeID,
					Category:       sp.Category,
					EvidenceClass:  sp.EvidenceClass,
					Required:       sp.Required,
					Status:         HookStatusFailed,
					PausesOnlyNode: sp.PausesOnlyNode,
					Detail:         fmt.Sprintf("hook %s missing blind_listener comparison summary", sp.HookID),
					EvidenceRef:    ev.EvidenceRef,
				})
				continue
			}
			okBlind, winRate, reason := EvaluateBlindListenerGate(*ev.BlindListener)
			status := HookStatusFailed
			if okBlind && strings.EqualFold(ev.Status, HookStatusPassed) {
				status = HookStatusPassed
			} else {
				allPassed = false
				anyFailed = true
			}
			statuses = append(statuses, TrackHookStatus{
				HookID:         sp.HookID,
				NodeID:         sp.NodeID,
				Category:       sp.Category,
				EvidenceClass:  sp.EvidenceClass,
				Required:       sp.Required,
				Status:         status,
				PausesOnlyNode: sp.PausesOnlyNode,
				Detail:         reason,
				EvidenceRef:    ev.EvidenceRef,
				BlindWinRate:   winRate,
			})
			continue
		}

		switch strings.ToLower(strings.TrimSpace(ev.Status)) {
		case HookStatusPassed:
			statuses = append(statuses, TrackHookStatus{
				HookID:         sp.HookID,
				NodeID:         sp.NodeID,
				Category:       sp.Category,
				EvidenceClass:  sp.EvidenceClass,
				Required:       sp.Required,
				Status:         HookStatusPassed,
				PausesOnlyNode: sp.PausesOnlyNode,
				Detail:         fallbackStr(ev.Notes, sp.Description+" verified"),
				EvidenceRef:    ev.EvidenceRef,
			})
		case HookStatusFailed:
			allPassed = false
			anyFailed = true
			statuses = append(statuses, TrackHookStatus{
				HookID:         sp.HookID,
				NodeID:         sp.NodeID,
				Category:       sp.Category,
				EvidenceClass:  sp.EvidenceClass,
				Required:       sp.Required,
				Status:         HookStatusFailed,
				PausesOnlyNode: sp.PausesOnlyNode,
				Detail:         fallbackStr(ev.Notes, sp.Description+" failed"),
				EvidenceRef:    ev.EvidenceRef,
			})
		default:
			allPassed = false
			st := TrackHookStatus{
				HookID:         sp.HookID,
				NodeID:         sp.NodeID,
				Category:       sp.Category,
				EvidenceClass:  sp.EvidenceClass,
				Required:       sp.Required,
				Status:         HookStatusPending,
				PausesOnlyNode: sp.PausesOnlyNode,
				Detail:         fallbackStr(ev.Notes, fmt.Sprintf("%s pending external evidence (pauses only %s)", sp.Description, sp.NodeID)),
				EvidenceRef:    ev.EvidenceRef,
			}
			statuses = append(statuses, st)
			pendingMessages = append(pendingMessages, st.Detail)
		}
	}
	return statuses, allPassed, anyFailed, pendingMessages
}

// ParentContractInput carries a pinned parent contract passed by Tatrix into `trial exec-node`.
type ParentContractInput struct {
	ParentID         string `json:"parent_id"`
	Decision         string `json:"decision"`
	Candidate        string `json:"candidate,omitempty"`
	VerifiedFallback string `json:"verified_fallback,omitempty"`
	Pin              string `json:"pin,omitempty"`
	EdgeKind         string `json:"edge_kind,omitempty"`
	ArtifactDigest   string `json:"artifact_digest,omitempty"`
	ArtifactDir      string `json:"artifact_dir,omitempty"`
	PilotReceiptPath string `json:"pilot_receipt_path,omitempty"`
	Campaign         string `json:"campaign,omitempty"`
	ManifestPin      string `json:"manifest_pin,omitempty"`
}

// LiveBackendRequest carries strict live replay settings inside NodeExecRequest.
type LiveBackendRequest struct {
	Enabled          bool   `json:"enabled"`
	BackendURL       string `json:"backend_url,omitempty"`
	TokenEnv         string `json:"token_env,omitempty"`
	Paced            bool   `json:"paced"`
	AudioDir         string `json:"audio_dir,omitempty"`
	AnnotationsPath  string `json:"annotations_path,omitempty"`
	AllowNonLoopback bool   `json:"allow_non_loopback,omitempty"`
}

// NodeExecRequest is the typed single-study execution request consumed by `trial exec-node`.
type NodeExecRequest struct {
	SchemaVersion    string                `json:"schema_version"`
	OperationID      string                `json:"operation_id"`
	Campaign         string                `json:"campaign"`
	NodeID           string                `json:"node_id"`
	Attempt          int                   `json:"attempt"`
	ExecutionMode    string                `json:"execution_mode"` // offline | live_paced
	GraphPath        string                `json:"graph_path,omitempty"`
	ManifestPath     string                `json:"manifest_path,omitempty"`
	OutDir           string                `json:"out_dir,omitempty"`
	RunID            string                `json:"run_id,omitempty"`
	Seed             int64                 `json:"seed"`
	CodeRevision     string                `json:"code_revision,omitempty"`
	CandidatePin     string                `json:"candidate_pin,omitempty"`
	LockedArm        string                `json:"locked_arm,omitempty"`
	PilotReceiptPath string                `json:"pilot_receipt_path,omitempty"`
	PilotArtifactDir string                `json:"pilot_artifact_dir,omitempty"`
	ParentContracts  []ParentContractInput `json:"parent_contracts,omitempty"`
	Live             LiveBackendRequest    `json:"live,omitempty"`
	HookEvidencePath string                `json:"hook_evidence_path,omitempty"`
	BootstrapDraws   int                   `json:"bootstrap_draws,omitempty"`
}

// TatrixResultProjection aligns directly with ada/tatrix.Result JSON keys for
// zero-glue consumption by the Ada Tatrix supervisor.
type TatrixResultProjection struct {
	Decision         string `json:"decision"`
	Candidate        string `json:"candidate,omitempty"`
	VerifiedFallback string `json:"verified_fallback,omitempty"`
	Evidence         string `json:"evidence"`
	Reason           string `json:"reason"`
	InterfaceOK      bool   `json:"interface_ok,omitempty"`
	CandidatePin     string `json:"candidate_pin,omitempty"`
	RollbackRef      string `json:"rollback_ref,omitempty"`
}

// NodeExecReceipt is the typed, redacted, SHA-256-pinned receipt emitted by `trial exec-node`.
type NodeExecReceipt struct {
	SchemaVersion         string                 `json:"schema_version"`
	OperationID           string                 `json:"operation_id"`
	Campaign              string                 `json:"campaign"`
	NodeID                string                 `json:"node_id"`
	Attempt               int                    `json:"attempt"`
	ExecutionMode         string                 `json:"execution_mode"`
	CompletedAtUTC        string                 `json:"completed_at_utc"`
	RunFinished           bool                   `json:"run_finished"`
	Decision              string                 `json:"decision"`
	InterfaceOK           bool                   `json:"interface_ok"`
	ChosenArm             string                 `json:"chosen_arm,omitempty"`
	VerifiedFallback      string                 `json:"verified_fallback,omitempty"`
	Reason                string                 `json:"reason"`
	CodeRevision          string                 `json:"code_revision"`
	CandidatePin          string                 `json:"candidate_pin,omitempty"`
	GraphPin              string                 `json:"graph_pin"`
	ManifestPin           string                 `json:"manifest_pin"`
	PolicyPin             string                 `json:"policy_pin"`
	ParentPins            map[string]string      `json:"parent_pins,omitempty"`
	ArtifactRelDir        string                 `json:"artifact_rel_dir,omitempty"`
	ArtifactDigest        string                 `json:"artifact_digest,omitempty"`
	RowCount              int                    `json:"row_count"`
	DriftFlaggedPairs     int                    `json:"drift_flagged_pairs,omitempty"`
	SensitivityRerunCount int                    `json:"sensitivity_rerun_count,omitempty"`
	Gate                  *GateDecision          `json:"gate,omitempty"`
	Bootstrap             *BootstrapResult       `json:"bootstrap,omitempty"`
	SensitivityBootstrap  *BootstrapResult       `json:"sensitivity_bootstrap,omitempty"`
	TrackHooks            []TrackHookStatus      `json:"track_hooks,omitempty"`
	PendingChecks         []string               `json:"pending_checks,omitempty"`
	Errors                []string               `json:"errors,omitempty"`
	RollbackRef           string                 `json:"rollback_ref"`
	ReproductionCommand   string                 `json:"reproduction_command,omitempty"`
	TatrixResult          TatrixResultProjection `json:"tatrix_result"`
}

// ValidateNodeExecRequest validates req against the canonical GraphManifest fail-closed.
func ValidateNodeExecRequest(req NodeExecRequest, g *GraphManifest) (GraphNode, error) {
	if g == nil {
		return GraphNode{}, errors.New("exec-node: graph manifest is required")
	}
	if req.SchemaVersion != "" && req.SchemaVersion != NodeExecSchemaVersion {
		return GraphNode{}, fmt.Errorf("exec-node: unsupported schema_version %q (want %q)", req.SchemaVersion, NodeExecSchemaVersion)
	}
	nodeID := strings.TrimSpace(req.NodeID)
	if nodeID == "" {
		return GraphNode{}, errors.New("exec-node: node_id is required")
	}
	var node *GraphNode
	for i := range g.Nodes {
		if g.Nodes[i].ID == nodeID {
			node = &g.Nodes[i]
			break
		}
	}
	if node == nil {
		return GraphNode{}, fmt.Errorf("exec-node: unknown graph node %q", nodeID)
	}

	if req.Attempt < 0 {
		return GraphNode{}, fmt.Errorf("exec-node: node %s attempt must be >= 0 (got %d)", nodeID, req.Attempt)
	}
	if req.BootstrapDraws < 0 {
		return GraphNode{}, fmt.Errorf("exec-node: node %s bootstrap_draws must be >= 0 (got %d)", nodeID, req.BootstrapDraws)
	}
	attempt := req.Attempt
	if attempt == 0 {
		attempt = 1
	}
	if node.ResourceLimits.MaxAttempts > 0 && attempt > node.ResourceLimits.MaxAttempts {
		return GraphNode{}, fmt.Errorf("exec-node: node %s attempt %d exceeds max_attempts %d", nodeID, attempt, node.ResourceLimits.MaxAttempts)
	}

	mode := strings.TrimSpace(req.ExecutionMode)
	if mode == "" {
		if req.Live.Enabled {
			mode = ExecutionModeLivePaced
		} else {
			mode = ExecutionModeOffline
		}
	}
	switch mode {
	case ExecutionModeOffline:
		if req.Live.Enabled || strings.TrimSpace(req.Live.BackendURL) != "" {
			return GraphNode{}, errors.New("exec-node: offline execution_mode cannot enable live backend settings")
		}
	case ExecutionModeLivePaced:
		if nodeID != "07-pilot" && nodeID != "07" {
			return GraphNode{}, fmt.Errorf("exec-node: node %s does not support live_paced execution (only 07-pilot and 07 run live HTTP replay; use offline mode or supply verified --hook-evidence)", nodeID)
		}
		if !req.Live.Enabled {
			return GraphNode{}, errors.New("exec-node: live_paced execution_mode requires live.enabled=true")
		}
		if !req.Live.Paced {
			return GraphNode{}, errors.New("exec-node: live_paced execution_mode requires live.paced=true")
		}
		if nodeID == "07" {
			var pilotPC *ParentContractInput
			for i := range req.ParentContracts {
				if strings.TrimSpace(req.ParentContracts[i].ParentID) == "07-pilot" {
					if pilotPC != nil {
						return GraphNode{}, errors.New("exec-node: node 07 duplicate 07-pilot parent contract")
					}
					cp := req.ParentContracts[i]
					pilotPC = &cp
				}
			}
			receiptPath := strings.TrimSpace(req.PilotReceiptPath)
			artifactDir := strings.TrimSpace(req.PilotArtifactDir)
			if pilotPC != nil {
				if receiptPath == "" {
					receiptPath = strings.TrimSpace(pilotPC.PilotReceiptPath)
				}
				if artifactDir == "" {
					artifactDir = strings.TrimSpace(pilotPC.ArtifactDir)
				}
				if strings.TrimSpace(pilotPC.Campaign) != "" && normalizeCampaign(req.Campaign) != strings.TrimSpace(pilotPC.Campaign) {
					return GraphNode{}, fmt.Errorf("exec-node: node 07 pilot contract campaign %q != request campaign %q", pilotPC.Campaign, normalizeCampaign(req.Campaign))
				}
			}
			if _, lErr := VerifyNode07LivePilotLock(req, pilotPC, receiptPath, artifactDir); lErr != nil {
				return GraphNode{}, lErr
			}
		}
	default:
		return GraphNode{}, fmt.Errorf("exec-node: unsupported execution_mode %q (want %q or %q)", mode, ExecutionModeOffline, ExecutionModeLivePaced)
	}

	// Validate explicitly passed parent contracts against graph edges.
	if len(req.ParentContracts) > 0 {
		byParent := make(map[string]ParentContractInput, len(req.ParentContracts))
		for _, pc := range req.ParentContracts {
			pid := strings.TrimSpace(pc.ParentID)
			if pid == "" {
				return GraphNode{}, fmt.Errorf("exec-node: node %s parent contract missing parent_id", nodeID)
			}
			if _, dup := byParent[pid]; dup {
				return GraphNode{}, fmt.Errorf("exec-node: node %s duplicate parent contract %q", nodeID, pid)
			}
			byParent[pid] = pc
		}
		for _, edge := range node.Dependencies {
			pc, ok := byParent[edge.Parent]
			if !ok {
				return GraphNode{}, fmt.Errorf("exec-node: node %s missing required parent contract %q", nodeID, edge.Parent)
			}
			switch edge.Kind {
			case EdgeRequiresWin:
				if pc.Decision != DecisionAdvance {
					return GraphNode{}, fmt.Errorf("exec-node: node %s requires_win parent %s has decision %q (want advance)", nodeID, edge.Parent, pc.Decision)
				}
			case EdgeInterfaceOnly:
				if pc.Decision == DecisionAdvance {
					continue
				}
				if strings.TrimSpace(pc.VerifiedFallback) == "" {
					return GraphNode{}, fmt.Errorf("exec-node: node %s interface_only parent %s (%q) lacks verified_fallback", nodeID, edge.Parent, pc.Decision)
				}
				// Verify declared fallback/offline_substitute match.
				if edge.FallbackRef != "" && edge.OfflineSubstitute != "" {
					if pc.VerifiedFallback != edge.FallbackRef && pc.VerifiedFallback != edge.OfflineSubstitute {
						return GraphNode{}, fmt.Errorf("exec-node: node %s parent %s verified_fallback %q not in declared {%q, %q}", nodeID, edge.Parent, pc.VerifiedFallback, edge.FallbackRef, edge.OfflineSubstitute)
					}
				} else if edge.FallbackRef != "" && pc.VerifiedFallback != edge.FallbackRef {
					return GraphNode{}, fmt.Errorf("exec-node: node %s parent %s verified_fallback %q != declared %q", nodeID, edge.Parent, pc.VerifiedFallback, edge.FallbackRef)
				}
			}
		}
	}

	return *node, nil
}

// ComputeFileSHA256 computes "sha256:<hex>" for path.
func ComputeFileSHA256(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ComputeNodePolicyPin computes a deterministic SHA-256 pin over the Fari 5 policy
// file(s) referenced by node.FariGate relative to adaRoot, falling back to a hash
// of the declared gate string if no file path exists.
func ComputeNodePolicyPin(adaRoot string, node GraphNode) string {
	parts := strings.Split(node.FariGate, "+")
	h := sha256.New()
	hashedFile := false
	for _, p := range parts {
		rel := strings.TrimSpace(p)
		if rel == "" {
			continue
		}
		full := filepath.Join(adaRoot, rel)
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		hashedFile = true
		_, _ = h.Write([]byte(rel))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(raw)
		_, _ = h.Write([]byte{0})
	}
	if !hashedFile {
		_, _ = h.Write([]byte("declared:" + node.FariGate))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// ComputeArtifactDigest hashes the canonical files in an artifact directory in
// deterministic order (`manifest.json`, `report.md`, `rows.jsonl`,
// `sensitivity_rows.jsonl` if present, `summary.json`).
func ComputeArtifactDigest(dir string) (string, error) {
	names := []string{"manifest.json", "report.md", "rows.jsonl", "sensitivity_rows.jsonl", "summary.json"}
	h := sha256.New()
	count := 0
	for _, name := range names {
		p := filepath.Join(dir, name)
		raw, err := os.ReadFile(p)
		if err != nil {
			if name == "sensitivity_rows.jsonl" && errors.Is(err, os.ErrNotExist) {
				continue
			}
			return "", fmt.Errorf("digest %s: %w", name, err)
		}
		count++
		_, _ = h.Write([]byte(name))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(raw)
		_, _ = h.Write([]byte{0})
	}
	if count < 4 {
		return "", fmt.Errorf("artifact directory %s missing required files", dir)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// BuildNodeExecReceipt constructs and redaction-checks a NodeExecReceipt from an
// executed ExperimentArtifact, graph node, and evaluated track hooks.
func BuildNodeExecReceipt(
	req NodeExecRequest,
	node GraphNode,
	art ExperimentArtifact,
	graphPin string,
	manifestPin string,
	policyPin string,
	artifactDigest string,
	artifactRelDir string,
	hookStatuses []TrackHookStatus,
	hooksAllPassed bool,
	hooksAnyFailed bool,
	hookPending []string,
) (NodeExecReceipt, error) {
	attempt := req.Attempt
	if attempt <= 0 {
		attempt = 1
	}
	mode := strings.TrimSpace(req.ExecutionMode)
	if mode == "" {
		if req.Live.Enabled {
			mode = ExecutionModeLivePaced
		} else {
			mode = ExecutionModeOffline
		}
	}
	campaign := strings.TrimSpace(req.Campaign)
	if campaign == "" {
		campaign = "ada07"
	}
	opID := strings.TrimSpace(req.OperationID)
	if opID == "" {
		opID = fmt.Sprintf("%s:%s:attempt-%d", campaign, node.ID, attempt)
	}

	decision := art.Summary.Decision
	if decision == "" {
		decision = DecisionInconclusive
	}
	if hooksAnyFailed {
		decision = DecisionRetire
	} else if !hooksAllPassed && decision == DecisionAdvance {
		// Missing external track-hook evidence pauses ONLY this node honestly as inconclusive.
		decision = DecisionInconclusive
	}

	// Merge pending checks without duplicates.
	seenPending := make(map[string]bool)
	var pending []string
	for _, p := range art.Summary.PendingChecks {
		if !seenPending[p] {
			seenPending[p] = true
			pending = append(pending, p)
		}
	}
	for _, p := range hookPending {
		if !seenPending[p] {
			seenPending[p] = true
			pending = append(pending, p)
		}
	}

	// Separate contract readiness (interface_ok) from scientific advance!
	verifiedFallback := ""
	interfaceOK := decision == DecisionAdvance
	if !interfaceOK && node.Fallback != nil && !art.Summary.Safety.HasViolations() {
		// Preserve retired/deferred invariants explicitly: A3 fixed-560ms, E4 learning-off,
		// and F1/F2/07 offline substitute contracts remain valid interface contracts.
		if decision == DecisionInconclusive || node.ID == "A3" || node.ID == "E4" {
			verifiedFallback = node.Fallback.ID
			interfaceOK = true
		}
	}

	parentPins := make(map[string]string, len(req.ParentContracts))
	for _, pc := range req.ParentContracts {
		pin := pc.Pin
		if pin == "" {
			pin = pc.ArtifactDigest
		}
		if pin == "" {
			pin = pc.Decision
		}
		parentPins[pc.ParentID] = pin
	}
	if len(parentPins) == 0 {
		parentPins = nil
	}

	reason := art.Summary.ChosenReason
	if reason == "" {
		reason = fmt.Sprintf("node %s completed with decision=%s", node.ID, decision)
	}
	if hooksAnyFailed {
		reason = reason + "; required track hook failed"
	} else if len(hookPending) > 0 && !strings.Contains(strings.ToLower(reason), "pending") {
		reason = reason + "; pending external track hook evidence (pauses only " + node.ID + ")"
	}

	evidenceRef := artifactDigest
	if evidenceRef == "" {
		evidenceRef = art.Manifest.RunID
	}

	receipt := NodeExecReceipt{
		SchemaVersion:         NodeExecSchemaVersion,
		OperationID:           opID,
		Campaign:              campaign,
		NodeID:                node.ID,
		Attempt:               attempt,
		ExecutionMode:         mode,
		CompletedAtUTC:        time.Now().UTC().Format(time.RFC3339),
		RunFinished:           true,
		Decision:              decision,
		InterfaceOK:           interfaceOK,
		ChosenArm:             art.Summary.ChosenArm,
		VerifiedFallback:      verifiedFallback,
		Reason:                reason,
		CodeRevision:          art.Manifest.CodeRevision,
		CandidatePin:          req.CandidatePin,
		GraphPin:              graphPin,
		ManifestPin:           manifestPin,
		PolicyPin:             policyPin,
		ParentPins:            parentPins,
		ArtifactRelDir:        artifactRelDir,
		ArtifactDigest:        artifactDigest,
		RowCount:              len(art.Rows),
		DriftFlaggedPairs:     art.Summary.DriftFlaggedPairs,
		SensitivityRerunCount: art.Summary.SensitivityRerunCount,
		Gate:                  art.Summary.Gate,
		Bootstrap:             art.Summary.Bootstrap,
		SensitivityBootstrap:  art.Summary.SensitivityBootstrap,
		TrackHooks:            hookStatuses,
		PendingChecks:         pending,
		Errors:                art.Summary.Errors,
		RollbackRef:           node.Rollback.Switch,
		ReproductionCommand:   art.Summary.ReproductionCommand,
		TatrixResult: TatrixResultProjection{
			Decision:         decision,
			Candidate:        art.Summary.ChosenArm,
			VerifiedFallback: verifiedFallback,
			Evidence:         evidenceRef,
			Reason:           reason,
			InterfaceOK:      interfaceOK,
			CandidatePin:     req.CandidatePin,
			RollbackRef:      node.Rollback.Switch,
		},
	}

	raw, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return NodeExecReceipt{}, fmt.Errorf("marshal receipt: %w", err)
	}
	if err := ValidateRedactedText("receipt.json", string(raw)); err != nil {
		return NodeExecReceipt{}, fmt.Errorf("receipt redaction check failed: %w", err)
	}
	return receipt, nil
}
