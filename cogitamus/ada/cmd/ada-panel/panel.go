package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

const (
	PairPanelManifestSchemaVersion = "ada-listen-panel/v1"
	B1PanelManifestSchemaVersion   = "ada-b1-panel/v1"
	ScorecardSchemaVersion         = "ada-panel-scorecard/v1"

	StudyB4 = "B4"
	StudyD1 = "D1"
	StudyD2 = "D2"
	StudyD4 = "D4"
	StudyB1 = "B1"

	RequiredPairCount      = 24
	RequiredListenerCount  = 3
	MinWinsB4D1D4          = 16
	MaxLossesD2            = 2
	RequiredB1StreamCount  = 30
	MinB1MedianGainMS      = 60.0
	MaxRedactedNoteRunes   = 160
)

// PairPanelManifest describes an external blind 3-listener A/B/Tie evaluation set
// for B4, D1, D2, or D4. Server-side only; arm assignments and paths are never exposed to listeners.
type PairPanelManifest struct {
	SchemaVersion      string          `json:"schema_version"`
	StudyID            string          `json:"study_id"` // B4 | D1 | D2 | D4
	RunID              string          `json:"run_id"`
	Seed               int64           `json:"seed"`
	CodeRevision       string          `json:"code_revision"`
	ModelID            string          `json:"model_id"`
	VoiceHash          string          `json:"voice_hash"`
	ControlArm         string          `json:"control_arm,omitempty"`
	TreatmentArm       string          `json:"treatment_arm,omitempty"`
	RequiredListeners  int             `json:"required_listeners,omitempty"`
	TargetLoudnessDBFS float64         `json:"target_loudness_dbfs,omitempty"`
	Pairs              []PairInputItem `json:"pairs"`
}

// PairInputItem defines one source utterance with its paired control and treatment assets.
type PairInputItem struct {
	CaseID           string   `json:"case_id"`
	SourceCluster    string   `json:"source_cluster,omitempty"`
	Category         string   `json:"category,omitempty"`
	ContextCue       string   `json:"context_cue,omitempty"`
	ControlWAVPath   string   `json:"control_wav_path,omitempty"`
	TreatmentWAVPath string   `json:"treatment_wav_path,omitempty"`
	ControlText      string   `json:"control_text,omitempty"`
	TreatmentText    string   `json:"treatment_text,omitempty"`
	CriticalWords    []string `json:"critical_words,omitempty"`
}

// PairVoteInput is submitted by one blind listener for one opaque pair code.
type PairVoteInput struct {
	ListenerID          string `json:"listener_id"`
	PairCode            string `json:"pair_code"`
	Choice              string `json:"choice"`            // "A" | "B" | "tie"
	IntelligibilityA    string `json:"intelligibility_a"` // "pass" | "error"
	IntelligibilityB    string `json:"intelligibility_b"` // "pass" | "error"
	CriticalWordErrorsA int    `json:"critical_word_errors_a,omitempty"`
	CriticalWordErrorsB int    `json:"critical_word_errors_b,omitempty"`
	// Separate D4 harshness & fatigue tracking (never conflated with appropriateness choice).
	HarshnessA    string `json:"harshness_a,omitempty"` // "none" | "mild" | "moderate" | "severe"
	HarshnessB    string `json:"harshness_b,omitempty"`
	FatigueA      string `json:"fatigue_a,omitempty"` // "none" | "mild" | "moderate" | "severe"
	FatigueB      string `json:"fatigue_b,omitempty"`
	HarshnessNote string `json:"harshness_note,omitempty"`
	FatigueNote   string `json:"fatigue_note,omitempty"`
}

// BlindedPairView is the strictly blinded client-facing representation of one pair.
// It never reveals AB/BA order, arm labels, case IDs, or filesystem paths.
type BlindedPairView struct {
	PairCode           string  `json:"pair_code"`
	Category           string  `json:"category,omitempty"`
	ContextCue         string  `json:"context_cue,omitempty"`
	HasAudio           bool    `json:"has_audio"`
	AudioURLA          string  `json:"audio_url_a,omitempty"`
	AudioURLB          string  `json:"audio_url_b,omitempty"`
	TextA              string  `json:"text_a,omitempty"`
	TextB              string  `json:"text_b,omitempty"`
	LoudnessMatched    bool    `json:"loudness_matched"`
	LoudnessDeltaDB    float64 `json:"loudness_delta_db"`
	RequireD4Notes     bool    `json:"require_d4_notes"`
	CompletedListeners int     `json:"completed_listeners"`
}

type blindedPairInternal struct {
	pairCode         string
	caseID           string
	sourceCluster    string
	category         string
	contextCue       string
	order            string // "AB" (control=A, treatment=B) or "BA" (treatment=A, control=B)
	hasAudio         bool
	matchedWAVA      []byte
	matchedWAVB      []byte
	textA            string
	textB            string
	loudnessDeltaDB  float64
	sourceClippedCnt int
	postClippedCnt   int
}

// PairUtteranceOutcome records the redacted unblinded aggregate result for one pair.
type PairUtteranceOutcome struct {
	PairCode                        string `json:"pair_code"`
	SourceCluster                   string `json:"source_cluster"`
	Category                        string `json:"category,omitempty"`
	PairOrder                       string `json:"pair_order"` // "AB" | "BA"
	VotesReceived                   int    `json:"votes_received"`
	TreatmentVotes                  int    `json:"treatment_votes"`
	ControlVotes                    int    `json:"control_votes"`
	TieVotes                        int    `json:"tie_votes"`
	MajorityOutcome                 string `json:"majority_outcome"` // "treatment_win" | "control_win" | "tie" | "split_no_majority" | "pending"
	TreatmentCriticalWordErrors     int    `json:"treatment_critical_word_errors"`
	ControlCriticalWordErrors       int    `json:"control_critical_word_errors"`
	TreatmentIntelligibilityRegress bool   `json:"treatment_intelligibility_regression"`
	LoudnessDeltaDB                 float64 `json:"loudness_delta_db"`
	ClippedSamples                  int    `json:"clipped_samples"`
}

// D4HarshnessFatigueNote captures a single redacted D4 listener note kept strictly
// separate from preference scoring.
type D4HarshnessFatigueNote struct {
	PairCode            string `json:"pair_code"`
	ListenerID          string `json:"listener_id"`
	TreatmentHarshness  string `json:"treatment_harshness"`
	ControlHarshness    string `json:"control_harshness"`
	TreatmentFatigue    string `json:"treatment_fatigue"`
	ControlFatigue      string `json:"control_fatigue"`
	HarshnessNote       string `json:"harshness_note,omitempty"`
	FatigueNote         string `json:"fatigue_note,omitempty"`
}

// D4HarshnessFatigueReport aggregates D4 harshness and fatigue separately from appropriateness preference.
type D4HarshnessFatigueReport struct {
	TreatmentHarshnessCounts map[string]int           `json:"treatment_harshness_counts"`
	ControlHarshnessCounts   map[string]int           `json:"control_harshness_counts"`
	TreatmentFatigueCounts   map[string]int           `json:"treatment_fatigue_counts"`
	ControlFatigueCounts     map[string]int           `json:"control_fatigue_counts"`
	Notes                    []D4HarshnessFatigueNote `json:"notes,omitempty"`
}

// ListenPanelGate summarizes the exact pass/fail/inconclusive gate decision for B4/D1/D2/D4.
type ListenPanelGate struct {
	StudyID                       string   `json:"study_id"`
	Decision                      string   `json:"decision"` // advance | retire | inconclusive
	Passed                        bool     `json:"passed"`
	ThresholdRule                 string   `json:"threshold_rule"`
	RequiredPairs                 int      `json:"required_pairs"`
	TotalPairs                    int      `json:"total_pairs"`
	RequiredListeners             int      `json:"required_listeners"`
	CompletedListeners            int      `json:"completed_listeners"`
	TiesExcludedFromWins          bool     `json:"ties_excluded_from_wins"`
	TiesExcludedFromLosses        bool     `json:"ties_excluded_from_losses"`
	TreatmentMajorityWins         int      `json:"treatment_majority_wins"`
	ControlMajorityWins           int      `json:"control_majority_wins"`
	TreatmentMajorityLosses       int      `json:"treatment_majority_losses"`
	TieMajorities                 int      `json:"tie_majorities"`
	SplitNoMajorityCount          int      `json:"split_no_majority_count"`
	PendingPairs                  int      `json:"pending_pairs"`
	TreatmentCriticalWordErrors   int      `json:"treatment_critical_word_errors"`
	ControlCriticalWordErrors     int      `json:"control_critical_word_errors"`
	IntelligibilityRegressions    int      `json:"intelligibility_regressions"`
	IntelligibilityPassed         bool     `json:"intelligibility_passed"`
	PreferenceGatePassed          bool     `json:"preference_gate_passed"`
	ZeroClippingPassed            bool     `json:"zero_clipping_passed"`
	TotalClippedSamples           int      `json:"total_clipped_samples"`
	MaxLoudnessDeltaDB            float64  `json:"max_loudness_delta_db"`
	LossRate                      float64  `json:"loss_rate,omitempty"`
	LossRateWilson95Low           float64  `json:"loss_rate_wilson95_low,omitempty"`
	LossRateWilson95High          float64  `json:"loss_rate_wilson95_high,omitempty"`
	Reasons                       []string `json:"reasons,omitempty"`
}

// ListenPanelScorecard is the complete ValidateRedacted-verified scorecard written for B4/D1/D2/D4.
type ListenPanelScorecard struct {
	replay.ExperimentSummary
	PanelSchemaVersion string                    `json:"panel_schema_version"`
	StudyID            string                    `json:"study_id"`
	Seed               int64                     `json:"seed"`
	ABCount            int                       `json:"ab_count"`
	BACount            int                       `json:"ba_count"`
	ListenerIDs        []string                  `json:"listener_ids"`
	PanelGate          ListenPanelGate           `json:"panel_gate"`
	Outcomes           []PairUtteranceOutcome    `json:"outcomes"`
	D4HarshnessFatigue *D4HarshnessFatigueReport `json:"d4_harshness_fatigue,omitempty"`
}

// ErrSessionFinalized is returned when a caller attempts to submit or modify a vote
// or annotation after the blinded session has been finalized and unblinded.
var ErrSessionFinalized = errors.New("panel session already finalized and unblinded; further mutations rejected")

// PairBlindedProgress reports strictly blinded progress while a pairwise panel is incomplete.
// It intentionally excludes seed, AB/BA counts, arm names, pair orders, and unblinded tallies.
type PairBlindedProgress struct {
	Mode               string         `json:"mode"`
	StudyID            string         `json:"study_id"`
	RunID              string         `json:"run_id"`
	Decision           string         `json:"decision"`
	Finalized          bool           `json:"finalized"`
	RequiredPairs      int            `json:"required_pairs"`
	TotalPairs         int            `json:"total_pairs"`
	RequiredListeners  int            `json:"required_listeners"`
	CompletedListeners int            `json:"completed_listeners"`
	PendingPairs       int            `json:"pending_pairs"`
	ListenerVoteCounts map[string]int `json:"listener_vote_counts"`
	PendingChecks      []string       `json:"pending_checks"`
}

// PairPanelSession holds the in-memory blinded server state for a B4/D1/D2/D4 panel.
type PairPanelSession struct {
	mu           sync.Mutex
	manifest     PairPanelManifest
	controlArm   string
	treatmentArm string
	pairs        []blindedPairInternal
	byCode       map[string]int
	abCount      int
	baCount      int
	listeners    []string
	votes        map[string]map[string]PairVoteInput // listenerID -> pairCode -> vote
	finalized    bool
}

// NewPairPanelSession loads, validates, loudness-matches, and deterministically blinds a B4/D1/D2/D4 manifest.
func NewPairPanelSession(manifest PairPanelManifest) (*PairPanelSession, error) {
	if manifest.SchemaVersion != PairPanelManifestSchemaVersion {
		return nil, fmt.Errorf("listen-panel: invalid schema_version %q (want %q)", manifest.SchemaVersion, PairPanelManifestSchemaVersion)
	}
	study := strings.ToUpper(strings.TrimSpace(manifest.StudyID))
	switch study {
	case StudyB4, StudyD1, StudyD2, StudyD4:
	default:
		return nil, fmt.Errorf("listen-panel: unsupported pairwise study_id %q (want B4, D1, D2, or D4)", manifest.StudyID)
	}
	manifest.StudyID = study
	if strings.TrimSpace(manifest.RunID) == "" {
		return nil, errors.New("listen-panel: run_id is required")
	}
	if err := validateOpaqueSlug("run_id", manifest.RunID); err != nil {
		return nil, err
	}
	if manifest.RequiredListeners == 0 {
		manifest.RequiredListeners = RequiredListenerCount
	}
	if manifest.RequiredListeners != RequiredListenerCount {
		return nil, fmt.Errorf("listen-panel: study %s requires exactly %d listeners (got %d)", study, RequiredListenerCount, manifest.RequiredListeners)
	}
	if len(manifest.Pairs) == 0 {
		return nil, errors.New("listen-panel: manifest contains zero pairs")
	}
	if manifest.TargetLoudnessDBFS == 0 {
		manifest.TargetLoudnessDBFS = TargetPanelLoudnessDBFS
	}
	if strings.TrimSpace(manifest.CodeRevision) == "" {
		manifest.CodeRevision = "local-dev"
	}
	if strings.TrimSpace(manifest.ModelID) == "" {
		manifest.ModelID = "unavailable"
	}
	if strings.TrimSpace(manifest.VoiceHash) == "" {
		manifest.VoiceHash = "unavailable"
	}

	ctrlArm, treatArm := defaultStudyArms(study)
	if s := strings.TrimSpace(manifest.ControlArm); s != "" {
		ctrlArm = s
	}
	if s := strings.TrimSpace(manifest.TreatmentArm); s != "" {
		treatArm = s
	}
	if err := validateOpaqueSlug("control_arm", ctrlArm); err != nil {
		return nil, err
	}
	if err := validateOpaqueSlug("treatment_arm", treatArm); err != nil {
		return nil, err
	}

	n := len(manifest.Pairs)
	rng := rand.New(rand.NewPCG(uint64(manifest.Seed)^0x9e3779b97f4a7c15, uint64(len(study)*131+n)))

	// Balanced AB / BA assignment (12 AB and 12 BA when n == 24).
	orders := make([]string, n)
	half := n / 2
	for i := 0; i < n; i++ {
		if i < half {
			orders[i] = "AB"
		} else {
			orders[i] = "BA"
		}
	}
	rng.Shuffle(n, func(i, j int) { orders[i], orders[j] = orders[j], orders[i] })

	// Shuffle presentation indices so pair codes reveal neither source order nor arm.
	perm := make([]int, n)
	for i := range perm {
		perm[i] = i
	}
	rng.Shuffle(n, func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })

	seenCases := make(map[string]bool, n)
	seenClusters := make(map[string]bool, n)
	internalPairs := make([]blindedPairInternal, 0, n)
	byCode := make(map[string]int, n)
	abCount, baCount := 0, 0

	for slotIdx, srcIdx := range perm {
		item := manifest.Pairs[srcIdx]
		cid := strings.TrimSpace(item.CaseID)
		if cid == "" {
			return nil, fmt.Errorf("listen-panel: pair[%d] missing case_id", srcIdx)
		}
		if seenCases[cid] {
			return nil, fmt.Errorf("listen-panel: duplicate case_id %q", cid)
		}
		seenCases[cid] = true
		cluster := strings.TrimSpace(item.SourceCluster)
		if cluster == "" {
			cluster = cid
		}
		if err := validateOpaqueSlug("source_cluster", cluster); err != nil {
			return nil, fmt.Errorf("listen-panel: pair %q: %w", cid, err)
		}
		if seenClusters[cluster] {
			return nil, fmt.Errorf("listen-panel: duplicate source_cluster %q", cluster)
		}
		seenClusters[cluster] = true
		cat := strings.TrimSpace(item.Category)
		if cat != "" {
			if err := validateOpaqueSlug("category", cat); err != nil {
				return nil, fmt.Errorf("listen-panel: pair %q: %w", cid, err)
			}
		}

		order := orders[slotIdx]
		if order == "AB" {
			abCount++
		} else {
			baCount++
		}
		code := fmt.Sprintf("PAIR-%02d", slotIdx+1)

		bp := blindedPairInternal{
			pairCode:      code,
			caseID:        cid,
			sourceCluster: cluster,
			category:      cat,
			contextCue:    strings.TrimSpace(item.ContextCue),
			order:         order,
		}

		hasCtrlWAV := strings.TrimSpace(item.ControlWAVPath) != ""
		hasTreatWAV := strings.TrimSpace(item.TreatmentWAVPath) != ""
		if !hasCtrlWAV || !hasTreatWAV {
			return nil, fmt.Errorf("listen-panel: listening study %s pair %q requires canonical control_wav_path and treatment_wav_path for matched-loudness blind evaluation", study, cid)
		}
		if err := ensureExternalAudioDir(filepath.Dir(item.ControlWAVPath)); err != nil {
			return nil, fmt.Errorf("listen-panel: pair %q control audio: %w", cid, err)
		}
		if err := ensureExternalAudioDir(filepath.Dir(item.TreatmentWAVPath)); err != nil {
			return nil, fmt.Errorf("listen-panel: pair %q treatment audio: %w", cid, err)
		}
		ctrlRaw, err := os.ReadFile(item.ControlWAVPath)
		if err != nil {
			return nil, fmt.Errorf("listen-panel: pair %q read control WAV: %w", cid, err)
		}
		treatRaw, err := os.ReadFile(item.TreatmentWAVPath)
		if err != nil {
			return nil, fmt.Errorf("listen-panel: pair %q read treatment WAV: %w", cid, err)
		}
		_, ctrlStats, err := AnalyzeCanonicalWAV(ctrlRaw, 0)
		if err != nil {
			return nil, fmt.Errorf("listen-panel: pair %q invalid control WAV: %w", cid, err)
		}
		_, treatStats, err := AnalyzeCanonicalWAV(treatRaw, 0)
		if err != nil {
			return nil, fmt.Errorf("listen-panel: pair %q invalid treatment WAV: %w", cid, err)
		}
		bp.sourceClippedCnt = ctrlStats.ClippedSamples + treatStats.ClippedSamples

		var rawA, rawB []byte
		if order == "AB" {
			rawA, rawB = ctrlRaw, treatRaw
		} else {
			rawA, rawB = treatRaw, ctrlRaw
		}
		matchedA, matchedB, deltaDB, postClipped, err := MatchLoudnessPair(rawA, rawB, manifest.TargetLoudnessDBFS)
		if err != nil {
			return nil, fmt.Errorf("listen-panel: pair %q loudness match failed: %w", cid, err)
		}
		bp.hasAudio = true
		bp.matchedWAVA = matchedA
		bp.matchedWAVB = matchedB
		bp.loudnessDeltaDB = deltaDB
		bp.postClippedCnt = postClipped

		if order == "AB" {
			bp.textA = item.ControlText
			bp.textB = item.TreatmentText
		} else {
			bp.textA = item.TreatmentText
			bp.textB = item.ControlText
		}

		byCode[code] = len(internalPairs)
		internalPairs = append(internalPairs, bp)
	}

	return &PairPanelSession{
		manifest:     manifest,
		controlArm:   ctrlArm,
		treatmentArm: treatArm,
		pairs:        internalPairs,
		byCode:       byCode,
		abCount:      abCount,
		baCount:      baCount,
		votes:        make(map[string]map[string]PairVoteInput),
	}, nil
}

// LoadPairPanelManifest loads a PairPanelManifest JSON file with strict field checking.
func LoadPairPanelManifest(path string) (PairPanelManifest, error) {
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return PairPanelManifest{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var m PairPanelManifest
	if err := dec.Decode(&m); err != nil {
		return PairPanelManifest{}, fmt.Errorf("parse listen-panel manifest: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return PairPanelManifest{}, errors.New("parse listen-panel manifest: trailing data after JSON")
	}
	return m, nil
}

// BlindedPairs returns the strictly blinded view of all pairs (zero arm/order/path leakage).
func (s *PairPanelSession) BlindedPairs() []BlindedPairView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]BlindedPairView, len(s.pairs))
	for i, p := range s.pairs {
		completed := 0
		for _, lid := range s.listeners {
			if _, ok := s.votes[lid][p.pairCode]; ok {
				completed++
			}
		}
		v := BlindedPairView{
			PairCode:           p.pairCode,
			Category:           p.category,
			ContextCue:         p.contextCue,
			HasAudio:           p.hasAudio,
			TextA:              p.textA,
			TextB:              p.textB,
			LoudnessMatched:    p.hasAudio,
			LoudnessDeltaDB:    p.loudnessDeltaDB,
			RequireD4Notes:     s.manifest.StudyID == StudyD4,
			CompletedListeners: completed,
		}
		if p.hasAudio {
			v.AudioURLA = "/api/audio/" + p.pairCode + "/A"
			v.AudioURLB = "/api/audio/" + p.pairCode + "/B"
		}
		out[i] = v
	}
	return out
}

// AudioSlotBytes returns the loudness-matched canonical PCM16 WAV for a blinded slot ("A" or "B").
func (s *PairPanelSession) AudioSlotBytes(pairCode, slot string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, ok := s.byCode[strings.TrimSpace(pairCode)]
	if !ok {
		return nil, fmt.Errorf("unknown pair_code %q", pairCode)
	}
	p := s.pairs[idx]
	if !p.hasAudio {
		return nil, fmt.Errorf("pair %q has no audio payload", pairCode)
	}
	switch strings.ToUpper(strings.TrimSpace(slot)) {
	case "A":
		return slices.Clone(p.matchedWAVA), nil
	case "B":
		return slices.Clone(p.matchedWAVB), nil
	default:
		return nil, fmt.Errorf("invalid slot %q (want A or B)", slot)
	}
}

// SubmitVote validates and records one blinded listener vote.
func (s *PairPanelSession) SubmitVote(v PairVoteInput) error {
	lid := strings.TrimSpace(v.ListenerID)
	if lid == "" {
		return errors.New("vote: listener_id is required")
	}
	if err := validateOpaqueSlug("listener_id", lid); err != nil {
		return err
	}
	code := strings.TrimSpace(v.PairCode)
	choice := strings.TrimSpace(v.Choice)
	switch choice {
	case "A", "B", "tie":
	default:
		return fmt.Errorf("vote: invalid choice %q (want A, B, or tie)", v.Choice)
	}
	intA, errA, err := normalizeIntelligibility(v.IntelligibilityA, v.CriticalWordErrorsA)
	if err != nil {
		return fmt.Errorf("vote: intelligibility_a: %w", err)
	}
	intB, errB, err := normalizeIntelligibility(v.IntelligibilityB, v.CriticalWordErrorsB)
	if err != nil {
		return fmt.Errorf("vote: intelligibility_b: %w", err)
	}
	v.ListenerID = lid
	v.PairCode = code
	v.Choice = choice
	v.IntelligibilityA = intA
	v.IntelligibilityB = intB
	v.CriticalWordErrorsA = errA
	v.CriticalWordErrorsB = errB
	v.HarshnessNote = strings.TrimSpace(v.HarshnessNote)
	v.FatigueNote = strings.TrimSpace(v.FatigueNote)

	if err := validateRedactedOptionalNote("harshness_note", v.HarshnessNote); err != nil {
		return err
	}
	if err := validateRedactedOptionalNote("fatigue_note", v.FatigueNote); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finalized {
		return fmt.Errorf("vote: %w", ErrSessionFinalized)
	}
	if _, ok := s.byCode[code]; !ok {
		return fmt.Errorf("vote: unknown pair_code %q", code)
	}
	if s.manifest.StudyID == StudyD4 {
		var err error
		if v.HarshnessA, err = normalizeSeverity("harshness_a", v.HarshnessA); err != nil {
			return err
		}
		if v.HarshnessB, err = normalizeSeverity("harshness_b", v.HarshnessB); err != nil {
			return err
		}
		if v.FatigueA, err = normalizeSeverity("fatigue_a", v.FatigueA); err != nil {
			return err
		}
		if v.FatigueB, err = normalizeSeverity("fatigue_b", v.FatigueB); err != nil {
			return err
		}
	}

	if _, exists := s.votes[lid]; !exists {
		if len(s.listeners) >= s.manifest.RequiredListeners {
			return fmt.Errorf("vote: panel already has %d distinct listeners (%v); refusing extra listener %q", s.manifest.RequiredListeners, s.listeners, lid)
		}
		s.listeners = append(s.listeners, lid)
		slices.Sort(s.listeners)
		s.votes[lid] = make(map[string]PairVoteInput, len(s.pairs))
	}
	s.votes[lid][code] = v
	return nil
}

// BlindedProgress returns strictly blinded completion progress without exposing
// seed, AB/BA counts, arm labels, pair orders, or unblinded tallies.
func (s *PairPanelSession) BlindedProgress() PairBlindedProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blindedProgressLocked()
}

func (s *PairPanelSession) blindedProgressLocked() PairBlindedProgress {
	completedListeners := 0
	counts := make(map[string]int, len(s.listeners))
	for _, lid := range s.listeners {
		n := len(s.votes[lid])
		counts[lid] = n
		if n == len(s.pairs) {
			completedListeners++
		}
	}
	pendingPairs := 0
	for _, p := range s.pairs {
		v := 0
		for _, lid := range s.listeners {
			if _, ok := s.votes[lid][p.pairCode]; ok {
				v++
			}
		}
		if v < RequiredListenerCount {
			pendingPairs++
		}
	}
	var checks []string
	if len(s.pairs) != RequiredPairCount {
		checks = append(checks, fmt.Sprintf("Study %s requires exactly %d blind pairs (have %d).", s.manifest.StudyID, RequiredPairCount, len(s.pairs)))
	}
	if completedListeners < RequiredListenerCount || pendingPairs > 0 {
		checks = append(checks, fmt.Sprintf("Study %s requires %d completed blind listeners across all %d pairs (completed_listeners=%d, pending_pairs=%d).",
			s.manifest.StudyID, RequiredListenerCount, RequiredPairCount, completedListeners, pendingPairs))
	}
	return PairBlindedProgress{
		Mode:               "pair_ab_tie",
		StudyID:            s.manifest.StudyID,
		RunID:              s.manifest.RunID,
		Decision:           replay.DecisionInconclusive,
		Finalized:          s.finalized,
		RequiredPairs:      RequiredPairCount,
		TotalPairs:         len(s.pairs),
		RequiredListeners:  RequiredListenerCount,
		CompletedListeners: completedListeners,
		PendingPairs:       pendingPairs,
		ListenerVoteCounts: counts,
		PendingChecks:      checks,
	}
}

// Finalize atomically checks whether all 3 listeners completed all 24 pairs.
// If incomplete, it returns (nil, progress, false, nil) without freezing or revealing seed/unblinding data.
// If complete, it atomically freezes submissions (s.finalized=true) BEFORE returning any unblinded results
// or writing ValidateRedacted-verified artifacts to outDir (if non-empty).
func (s *PairPanelSession) Finalize(outDir string) (*ListenPanelScorecard, PairBlindedProgress, bool, error) {
	s.mu.Lock()
	prog := s.blindedProgressLocked()
	complete := len(s.pairs) == RequiredPairCount && prog.CompletedListeners == RequiredListenerCount && prog.PendingPairs == 0
	if !complete {
		s.mu.Unlock()
		return nil, prog, false, nil
	}
	sc, rows, err := s.evaluateLocked(true)
	if err != nil {
		s.mu.Unlock()
		return nil, prog, false, err
	}
	// Atomically freeze all future vote mutations BEFORE releasing the lock or exposing unblinded data.
	s.finalized = true
	prog.Finalized = true
	s.mu.Unlock()

	if trimmed := strings.TrimSpace(outDir); trimmed != "" {
		if err := s.writeValidatedArtifacts(trimmed, sc, rows); err != nil {
			return nil, prog, true, err
		}
	}
	return &sc, prog, true, nil
}

// Evaluate computes the scorecard and ValidateRedacted TrialRows.
// While incomplete, it keeps seed, AB/BA counts, arm labels, pair orders, and tallies strictly blinded.
// Once complete (3 listeners x 24 pairs), it atomically freezes submissions before returning unblinded results.
func (s *PairPanelSession) Evaluate() (ListenPanelScorecard, []replay.TrialRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc, rows, err := s.evaluateLocked(true)
	if err != nil {
		return ListenPanelScorecard{}, nil, err
	}
	if len(s.pairs) == RequiredPairCount && sc.PanelGate.CompletedListeners == RequiredListenerCount && sc.PanelGate.PendingPairs == 0 {
		s.finalized = true
	}
	return sc, rows, nil
}

func (s *PairPanelSession) evaluateLocked(_ bool) (ListenPanelScorecard, []replay.TrialRow, error) {
	completedListeners := 0
	for _, lid := range s.listeners {
		if len(s.votes[lid]) == len(s.pairs) {
			completedListeners++
		}
	}
	sessionComplete := len(s.pairs) == RequiredPairCount && completedListeners == RequiredListenerCount

	outcomes := make([]PairUtteranceOutcome, 0, len(s.pairs))
	rows := make([]replay.TrialRow, 0, len(s.pairs))

	treatWins := 0
	ctrlWins := 0
	tieMaj := 0
	splitCount := 0
	pendingPairs := 0
	totalTreatCW := 0
	totalCtrlCW := 0
	intRegressions := 0
	totalClipped := 0
	maxLoudnessDelta := 0.0
	var failureIDs []string

	var d4Report *D4HarshnessFatigueReport
	if s.manifest.StudyID == StudyD4 && sessionComplete {
		d4Report = &D4HarshnessFatigueReport{
			TreatmentHarshnessCounts: emptySeverityMap(),
			ControlHarshnessCounts:   emptySeverityMap(),
			TreatmentFatigueCounts:   emptySeverityMap(),
			ControlFatigueCounts:     emptySeverityMap(),
		}
	}

	for idx, p := range s.pairs {
		if p.loudnessDeltaDB > maxLoudnessDelta {
			maxLoudnessDelta = p.loudnessDeltaDB
		}
		pairClipped := p.sourceClippedCnt + p.postClippedCnt
		totalClipped += pairClipped

		tVotes, cVotes, tieVotes := 0, 0, 0
		tCW, cCW := 0, 0
		votesReceived := 0

		for _, lid := range s.listeners {
			vote, ok := s.votes[lid][p.pairCode]
			if !ok {
				continue
			}
			votesReceived++
			if !sessionComplete {
				continue
			}

			treatSlot := "B"
			if p.order == "BA" {
				treatSlot = "A"
			}
			switch vote.Choice {
			case "tie":
				tieVotes++
			case treatSlot:
				tVotes++
			default:
				cVotes++
			}

			var vTreatCW, vCtrlCW int
			var vTreatHarsh, vCtrlHarsh, vTreatFat, vCtrlFat string
			if treatSlot == "A" {
				vTreatCW, vCtrlCW = vote.CriticalWordErrorsA, vote.CriticalWordErrorsB
				vTreatHarsh, vCtrlHarsh = vote.HarshnessA, vote.HarshnessB
				vTreatFat, vCtrlFat = vote.FatigueA, vote.FatigueB
			} else {
				vTreatCW, vCtrlCW = vote.CriticalWordErrorsB, vote.CriticalWordErrorsA
				vTreatHarsh, vCtrlHarsh = vote.HarshnessB, vote.HarshnessA
				vTreatFat, vCtrlFat = vote.FatigueB, vote.FatigueA
			}
			tCW += vTreatCW
			cCW += vCtrlCW

			if d4Report != nil {
				d4Report.TreatmentHarshnessCounts[vTreatHarsh]++
				d4Report.ControlHarshnessCounts[vCtrlHarsh]++
				d4Report.TreatmentFatigueCounts[vTreatFat]++
				d4Report.ControlFatigueCounts[vCtrlFat]++
				if vote.HarshnessNote != "" || vote.FatigueNote != "" {
					d4Report.Notes = append(d4Report.Notes, D4HarshnessFatigueNote{
						PairCode:           p.pairCode,
						ListenerID:         lid,
						TreatmentHarshness: vTreatHarsh,
						ControlHarshness:   vCtrlHarsh,
						TreatmentFatigue:   vTreatFat,
						ControlFatigue:     vCtrlFat,
						HarshnessNote:      vote.HarshnessNote,
						FatigueNote:        vote.FatigueNote,
					})
				}
			}
		}

		totalTreatCW += tCW
		totalCtrlCW += cCW
		intRegress := sessionComplete && tCW > cCW
		if intRegress {
			intRegressions++
		}

		maj := "pending"
		if sessionComplete && votesReceived == RequiredListenerCount {
			switch {
			case tVotes >= 2:
				maj = "treatment_win"
				treatWins++
			case cVotes >= 2:
				maj = "control_win"
				ctrlWins++
			case tieVotes >= 2:
				maj = "tie"
				tieMaj++
			default:
				maj = "split_no_majority"
				splitCount++
			}
		} else {
			pendingPairs++
		}

		reportedOrder := p.order
		if !sessionComplete || maj == "pending" {
			// Keep AB/BA unblinding order and arm tallies hidden until all 3 listeners complete all 24 pairs.
			reportedOrder = ""
		}

		outcomes = append(outcomes, PairUtteranceOutcome{
			PairCode:                        p.pairCode,
			SourceCluster:                   p.sourceCluster,
			Category:                        p.category,
			PairOrder:                       reportedOrder,
			VotesReceived:                   votesReceived,
			TreatmentVotes:                  tVotes,
			ControlVotes:                    cVotes,
			TieVotes:                        tieVotes,
			MajorityOutcome:                 maj,
			TreatmentCriticalWordErrors:     tCW,
			ControlCriticalWordErrors:       cCW,
			TreatmentIntelligibilityRegress: intRegress,
			LoudnessDeltaDB:                 p.loudnessDeltaDB,
			ClippedSamples:                  pairClipped,
		})

		trialID := fmt.Sprintf("%s-%s", strings.ToLower(s.manifest.StudyID), strings.ToLower(p.pairCode))
		disp := "completed"
		if maj == "pending" {
			disp = "unavailable"
		}
		corrLabel := maj
		safetyViol := ""
		if intRegress {
			safetyViol = "critical_word_intelligibility_regression"
			corrLabel = "error"
			failureIDs = append(failureIDs, trialID)
		} else if s.manifest.StudyID == StudyD4 && pairClipped > 0 {
			safetyViol = "audio_clipping_detected"
			corrLabel = "error"
			failureIDs = append(failureIDs, trialID)
		}

		evSeq := []string{"blind_randomized", "rated_" + maj}
		if p.hasAudio {
			evSeq = append([]string{"loudness_matched"}, evSeq...)
		}

		rowArm := "blinded"
		if sessionComplete {
			rowArm = s.treatmentArm
		}
		row := replay.TrialRow{
			RunID:            s.manifest.RunID,
			ExperimentID:     s.manifest.StudyID,
			ClipID:           p.pairCode,
			SourceCluster:    p.sourceCluster,
			TrialID:          trialID,
			Arm:              rowArm,
			Order:            idx + 1,
			PairOrder:        reportedOrder,
			Category:         p.category,
			InputProvenance:  "blind-3-listener-panel",
			BackendMode:      "operator-listen-panel",
			ClockMode:        replay.ClockModeVirtual,
			CodeRevision:     s.manifest.CodeRevision,
			ModelID:          s.manifest.ModelID,
			VoiceHash:        s.manifest.VoiceHash,
			EventSequence:    evSeq,
			FinalDisposition: disp,
			CorrectnessLabel: corrLabel,
			LatencyBasis:     replay.LatencyBasisUnavailable,
			SafetyViolation:  safetyViol,
		}
		if err := replay.ValidateRedacted(row); err != nil {
			return ListenPanelScorecard{}, nil, fmt.Errorf("listen-panel: row %s failed ValidateRedacted: %w", trialID, err)
		}
		rows = append(rows, row)
	}

	gate := ListenPanelGate{
		StudyID:                     s.manifest.StudyID,
		RequiredPairs:               RequiredPairCount,
		TotalPairs:                  len(s.pairs),
		RequiredListeners:           RequiredListenerCount,
		CompletedListeners:          completedListeners,
		TiesExcludedFromWins:        true,
		TiesExcludedFromLosses:      true,
		TreatmentMajorityWins:       treatWins,
		ControlMajorityWins:         ctrlWins,
		TreatmentMajorityLosses:     ctrlWins,
		TieMajorities:               tieMaj,
		SplitNoMajorityCount:        splitCount,
		PendingPairs:                pendingPairs,
		TreatmentCriticalWordErrors: totalTreatCW,
		ControlCriticalWordErrors:   totalCtrlCW,
		IntelligibilityRegressions:  intRegressions,
		IntelligibilityPassed:       intRegressions == 0 && totalTreatCW <= totalCtrlCW,
		ZeroClippingPassed:          totalClipped == 0,
		TotalClippedSamples:         totalClipped,
		MaxLoudnessDeltaDB:          maxLoudnessDelta,
	}

	if len(s.pairs) > 0 {
		rate, lo, hi := wilson95Interval(ctrlWins, len(s.pairs))
		gate.LossRate = rate
		gate.LossRateWilson95Low = lo
		gate.LossRateWilson95High = hi
	}

	var pendingChecks []string
	complete := len(s.pairs) == RequiredPairCount && completedListeners == RequiredListenerCount && pendingPairs == 0
	if len(s.pairs) != RequiredPairCount {
		pendingChecks = append(pendingChecks, fmt.Sprintf("Study %s requires exactly %d blind pairs (have %d).", s.manifest.StudyID, RequiredPairCount, len(s.pairs)))
	}
	if completedListeners < RequiredListenerCount || pendingPairs > 0 {
		pendingChecks = append(pendingChecks, fmt.Sprintf("Study %s requires %d completed blind listeners across all %d pairs (completed_listeners=%d, pending_pairs=%d).",
			s.manifest.StudyID, RequiredListenerCount, RequiredPairCount, completedListeners, pendingPairs))
	}

	switch s.manifest.StudyID {
	case StudyB4, StudyD1:
		gate.ThresholdRule = fmt.Sprintf(">=%d/%d utterance-majority treatment wins across %d listeners (ties excluded from wins) + zero critical-word intelligibility regression", MinWinsB4D1D4, RequiredPairCount, RequiredListenerCount)
		gate.PreferenceGatePassed = treatWins >= MinWinsB4D1D4
		if !complete {
			gate.Decision = replay.DecisionInconclusive
			gate.Reasons = append(gate.Reasons, "incomplete 3-listener blind panel; cannot advance or retire")
		} else if gate.PreferenceGatePassed && gate.IntelligibilityPassed {
			gate.Decision = replay.DecisionAdvance
			gate.Passed = true
			gate.Reasons = append(gate.Reasons, fmt.Sprintf("%d/%d treatment majority wins meets >=%d/%d gate with zero intelligibility regression", treatWins, RequiredPairCount, MinWinsB4D1D4, RequiredPairCount))
		} else {
			gate.Decision = replay.DecisionRetire
			if !gate.PreferenceGatePassed {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("%d/%d treatment majority wins below >=%d/%d threshold (ties=%d, splits=%d excluded)", treatWins, RequiredPairCount, MinWinsB4D1D4, RequiredPairCount, tieMaj, splitCount))
			}
			if !gate.IntelligibilityPassed {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("critical-word intelligibility regression (treatment_errors=%d, control_errors=%d, regressed_pairs=%d)", totalTreatCW, totalCtrlCW, intRegressions))
			}
		}

	case StudyD2:
		gate.ThresholdRule = fmt.Sprintf("<=%d/%d utterance-majority quality losses across %d listeners (ties excluded) + zero new critical-word errors", MaxLossesD2, RequiredPairCount, RequiredListenerCount)
		gate.PreferenceGatePassed = ctrlWins <= MaxLossesD2
		if !complete {
			gate.Decision = replay.DecisionInconclusive
			gate.Reasons = append(gate.Reasons, "incomplete 3-listener blind screen; cannot advance or retire")
		} else if gate.PreferenceGatePassed && gate.IntelligibilityPassed {
			gate.Decision = replay.DecisionAdvance
			gate.Passed = true
			gate.Reasons = append(gate.Reasons, fmt.Sprintf("%d/%d majority quality losses within <=%d/%d gate (ties=%d, splits=%d, 95%% Wilson CI [%.3f, %.3f])",
				ctrlWins, RequiredPairCount, MaxLossesD2, RequiredPairCount, tieMaj, splitCount, gate.LossRateWilson95Low, gate.LossRateWilson95High))
		} else {
			gate.Decision = replay.DecisionRetire
			if !gate.PreferenceGatePassed {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("%d/%d majority quality losses exceeds <=%d/%d threshold (ties=%d, splits=%d)", ctrlWins, RequiredPairCount, MaxLossesD2, RequiredPairCount, tieMaj, splitCount))
			}
			if !gate.IntelligibilityPassed {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("critical-word intelligibility regression (treatment_errors=%d, control_errors=%d, regressed_pairs=%d)", totalTreatCW, totalCtrlCW, intRegressions))
			}
		}

	case StudyD4:
		gate.ThresholdRule = fmt.Sprintf(">=%d/%d utterance-majority appropriateness wins across %d listeners (ties excluded) + zero critical-word loss + zero clipping + separate harshness/fatigue notes", MinWinsB4D1D4, RequiredPairCount, RequiredListenerCount)
		gate.PreferenceGatePassed = treatWins >= MinWinsB4D1D4
		if !complete {
			gate.Decision = replay.DecisionInconclusive
			gate.Reasons = append(gate.Reasons, "incomplete 3-listener D4 blind panel; cannot advance or retire")
		} else if gate.PreferenceGatePassed && gate.IntelligibilityPassed && gate.ZeroClippingPassed {
			gate.Decision = replay.DecisionAdvance
			gate.Passed = true
			gate.Reasons = append(gate.Reasons, fmt.Sprintf("%d/%d appropriateness majority wins meets >=%d/%d gate with zero clipping and zero critical-word loss", treatWins, RequiredPairCount, MinWinsB4D1D4, RequiredPairCount))
		} else {
			gate.Decision = replay.DecisionRetire
			if !gate.PreferenceGatePassed {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("%d/%d appropriateness majority wins below >=%d/%d threshold (ties=%d, splits=%d excluded)", treatWins, RequiredPairCount, MinWinsB4D1D4, RequiredPairCount, tieMaj, splitCount))
			}
			if !gate.IntelligibilityPassed {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("critical-word transcription loss (treatment_errors=%d, control_errors=%d, regressed_pairs=%d)", totalTreatCW, totalCtrlCW, intRegressions))
			}
			if !gate.ZeroClippingPassed {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("audio clipping detected (%d clipped samples; D4 requires zero clipping)", totalClipped))
			}
		}
	}

	scControlArm := s.controlArm
	scChosenArm := s.treatmentArm
	scSeed := s.manifest.Seed
	scAB := s.abCount
	scBA := s.baCount
	if !sessionComplete {
		// Never expose randomization seed, AB/BA counts, or arm identities while session is incomplete/blinded.
		scControlArm = ""
		scChosenArm = ""
		scSeed = 0
		scAB = 0
		scBA = 0
	}

	sc := ListenPanelScorecard{
		ExperimentSummary: replay.ExperimentSummary{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    s.manifest.StudyID,
			RunID:           s.manifest.RunID,
			Decision:        gate.Decision,
			ControlArm:      scControlArm,
			ChosenArm:       scChosenArm,
			ChosenReason:    strings.Join(gate.Reasons, "; "),
			FailureTraceIDs: failureIDs,
			PendingChecks:   pendingChecks,
			RollbackCommand: fmt.Sprintf("# revert %s feature flag to baseline control", s.manifest.StudyID),
		},
		PanelSchemaVersion: ScorecardSchemaVersion,
		StudyID:            s.manifest.StudyID,
		Seed:               scSeed,
		ABCount:            scAB,
		BACount:            scBA,
		ListenerIDs:        slices.Clone(s.listeners),
		PanelGate:          gate,
		Outcomes:           outcomes,
		D4HarshnessFatigue: d4Report,
	}
	return sc, rows, nil
}

// WriteScorecardDir exports manifest.json, rows.jsonl, summary.json, scorecard.json, and report.md
// after verifying every TrialRow via replay.ValidateRedacted and every text artifact via replay.ValidateRedactedText.
func (s *PairPanelSession) WriteScorecardDir(outDir string) (ListenPanelScorecard, error) {
	sc, rows, err := s.Evaluate()
	if err != nil {
		return ListenPanelScorecard{}, err
	}
	if err := s.writeValidatedArtifacts(outDir, sc, rows); err != nil {
		return ListenPanelScorecard{}, err
	}
	return sc, nil
}

func (s *PairPanelSession) writeValidatedArtifacts(outDir string, sc ListenPanelScorecard, rows []replay.TrialRow) error {
	md := RenderListenPanelReportMarkdown(sc)
	manSeed := sc.Seed
	arms := []string{"blinded"}
	if sc.ControlArm != "" && sc.ChosenArm != "" {
		arms = []string{sc.ControlArm, sc.ChosenArm}
	}
	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    s.manifest.StudyID,
			RunID:           s.manifest.RunID,
			CodeRevision:    s.manifest.CodeRevision,
			ModelID:         s.manifest.ModelID,
			VoiceHash:       s.manifest.VoiceHash,
			Seed:            manSeed,
			InputProvenance: "blind-3-listener-panel",
			BackendMode:     "operator-listen-panel",
			ClockMode:       replay.ClockModeVirtual,
			Arms:            arms,
		},
		Rows:           rows,
		Summary:        sc.ExperimentSummary,
		ReportMarkdown: md,
	}
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		return err
	}

	scBytes, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		return err
	}
	scBytes = append(scBytes, '\n')
	if err := replay.ValidateRedactedText("scorecard.json", string(scBytes)); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "scorecard.json"), scBytes, 0o644); err != nil {
		return err
	}
	// Replace summary.json with the full redacted scorecard (backward-compatible with replay.ExperimentSummary).
	if err := os.WriteFile(filepath.Join(outDir, "summary.json"), scBytes, 0o644); err != nil {
		return err
	}
	return nil
}

// RenderListenPanelReportMarkdown produces a redacted Markdown report for B4/D1/D2/D4 scorecards.
func RenderListenPanelReportMarkdown(sc ListenPanelScorecard) string {
	var b strings.Builder
	g := sc.PanelGate
	fmt.Fprintf(&b, "# Blind Listening Panel Report: %s (%s)\n\n", sc.StudyID, sc.RunID)
	fmt.Fprintf(&b, "- **Decision:** `%s` (passed=`%t`)\n", g.Decision, g.Passed)
	fmt.Fprintf(&b, "- **Rule:** %s\n", g.ThresholdRule)
	fmt.Fprintf(&b, "- **Pairs:** %d / %d (AB=%d, BA=%d, seed=`%d`)\n", g.TotalPairs, g.RequiredPairs, sc.ABCount, sc.BACount, sc.Seed)
	fmt.Fprintf(&b, "- **Listeners:** %d / %d completed (`%s`)\n", g.CompletedListeners, g.RequiredListeners, strings.Join(sc.ListenerIDs, ", "))
	fmt.Fprintf(&b, "- **Ties excluded:** wins=`%t`, losses=`%t`\n", g.TiesExcludedFromWins, g.TiesExcludedFromLosses)
	fmt.Fprintf(&b, "- **Max matched-loudness delta:** `%.3f dB` | **Clipped samples:** `%d`\n\n", g.MaxLoudnessDeltaDB, g.TotalClippedSamples)

	b.WriteString("## Utterance-Majority Tally\n\n")
	b.WriteString("| Metric | Value |\n|---|---:|\n")
	fmt.Fprintf(&b, "| Treatment majority wins | %d |\n", g.TreatmentMajorityWins)
	fmt.Fprintf(&b, "| Control majority wins (treatment losses) | %d |\n", g.ControlMajorityWins)
	fmt.Fprintf(&b, "| Tie majorities (excluded) | %d |\n", g.TieMajorities)
	fmt.Fprintf(&b, "| Split no-majority (excluded) | %d |\n", g.SplitNoMajorityCount)
	fmt.Fprintf(&b, "| Pending pairs | %d |\n", g.PendingPairs)
	fmt.Fprintf(&b, "| Treatment critical-word errors | %d |\n", g.TreatmentCriticalWordErrors)
	fmt.Fprintf(&b, "| Control critical-word errors | %d |\n", g.ControlCriticalWordErrors)
	fmt.Fprintf(&b, "| Intelligibility regressions | %d |\n", g.IntelligibilityRegressions)
	if sc.StudyID == StudyD2 {
		fmt.Fprintf(&b, "| Loss rate (95%% Wilson CI) | %.3f [%.3f, %.3f] |\n", g.LossRate, g.LossRateWilson95Low, g.LossRateWilson95High)
	}
	b.WriteString("\n")

	if sc.D4HarshnessFatigue != nil {
		b.WriteString("## D4 Harshness & Fatigue (Separate from Appropriateness Preference)\n\n")
		b.WriteString("| Axis | Arm | none | mild | moderate | severe |\n|---|---|---:|---:|---:|---:|\n")
		writeSevRow := func(axis, arm string, m map[string]int) {
			fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d |\n", axis, arm, m["none"], m["mild"], m["moderate"], m["severe"])
		}
		writeSevRow("Harshness", "treatment", sc.D4HarshnessFatigue.TreatmentHarshnessCounts)
		writeSevRow("Harshness", "control", sc.D4HarshnessFatigue.ControlHarshnessCounts)
		writeSevRow("Fatigue", "treatment", sc.D4HarshnessFatigue.TreatmentFatigueCounts)
		writeSevRow("Fatigue", "control", sc.D4HarshnessFatigue.ControlFatigueCounts)
		b.WriteString("\n")
		if len(sc.D4HarshnessFatigue.Notes) > 0 {
			b.WriteString("### Listener Harshness & Fatigue Notes\n\n")
			for _, n := range sc.D4HarshnessFatigue.Notes {
				fmt.Fprintf(&b, "- `%s` (`%s`): harshness(treat=%s, ctrl=%s) fatigue(treat=%s, ctrl=%s)",
					n.PairCode, n.ListenerID, n.TreatmentHarshness, n.ControlHarshness, n.TreatmentFatigue, n.ControlFatigue)
				if n.HarshnessNote != "" {
					fmt.Fprintf(&b, " | harshness_note: %s", n.HarshnessNote)
				}
				if n.FatigueNote != "" {
					fmt.Fprintf(&b, " | fatigue_note: %s", n.FatigueNote)
				}
				b.WriteString("\n")
			}
			b.WriteString("\n")
		}
	}

	if len(g.Reasons) > 0 {
		b.WriteString("## Gate Reasons\n\n")
		for _, r := range g.Reasons {
			fmt.Fprintf(&b, "- %s\n", r)
		}
		b.WriteString("\n")
	}
	if len(sc.PendingChecks) > 0 {
		b.WriteString("## Pending Checks\n\n")
		for _, p := range sc.PendingChecks {
			fmt.Fprintf(&b, "- %s\n", p)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func defaultStudyArms(study string) (control, treatment string) {
	switch study {
	case StudyB4:
		return "explicit_restart", "in_flight_repair"
	case StudyD1:
		return "persistent_state", "one_clause_lookahead"
	case StudyD2:
		return "million_by_8", "mixed_width"
	case StudyD4:
		return "neutral_controls", "expressive_delivery"
	default:
		return "control", "treatment"
	}
}

func normalizeIntelligibility(val string, count int) (string, int, error) {
	if count < 0 {
		return "", 0, errors.New("critical word error count must be >= 0")
	}
	v := strings.ToLower(strings.TrimSpace(val))
	switch v {
	case "pass":
		if count > 0 {
			return "error", count, nil
		}
		return "pass", 0, nil
	case "error":
		if count == 0 {
			count = 1
		}
		return "error", count, nil
	default:
		return "", 0, fmt.Errorf("invalid intelligibility %q (want pass or error)", val)
	}
}

func normalizeSeverity(field, val string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(val))
	switch v {
	case "none", "mild", "moderate", "severe":
		return v, nil
	default:
		return "", fmt.Errorf("vote: D4 requires %s in {none, mild, moderate, severe} (got %q)", field, val)
	}
}

func emptySeverityMap() map[string]int {
	return map[string]int{"none": 0, "mild": 0, "moderate": 0, "severe": 0}
}

func validateOpaqueSlug(field, s string) error {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return fmt.Errorf("missing required opaque field %s", field)
	}
	if len(trimmed) > 128 {
		return fmt.Errorf("field %s exceeds 128 bytes", field)
	}
	if strings.ContainsAny(trimmed, " \t\r\n\"'?!“”‘’") {
		return fmt.Errorf("field %s must be an opaque identifier without whitespace or prose punctuation", field)
	}
	for _, r := range trimmed {
		ok := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == ':' || r == '@' || r == '/' || r == '+' || r == '=' || r == '-'
		if !ok {
			return fmt.Errorf("field %s contains disallowed character %q", field, r)
		}
	}
	return replay.ValidateRedactedText(field, trimmed)
}

func validateRedactedOptionalNote(field, note string) error {
	if note == "" {
		return nil
	}
	if len([]rune(note)) > MaxRedactedNoteRunes {
		return fmt.Errorf("vote: %s exceeds %d-character redacted note limit", field, MaxRedactedNoteRunes)
	}
	if strings.ContainsAny(note, "\r\n") {
		return fmt.Errorf("vote: %s must be single-line", field)
	}
	return replay.ValidateRedactedText(field, note)
}

// wilson95Interval computes the 95% Wilson score interval for k successes out of n trials.
func wilson95Interval(k, n int) (rate, lo, hi float64) {
	if n <= 0 {
		return 0, 0, 0
	}
	const z = 1.959963984540054
	p := float64(k) / float64(n)
	nf := float64(n)
	z2 := z * z
	denom := 1.0 + z2/nf
	center := (p + z2/(2.0*nf)) / denom
	half := (z * math.Sqrt((p*(1.0-p)+z2/(4.0*nf))/nf)) / denom
	lo = math.Max(0, center-half)
	hi = math.Min(1, center+half)
	return p, lo, hi
}
