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

// B1TimedWord is one word token with its timestamp inside a frozen answer stream.
type B1TimedWord struct {
	Index   int     `json:"index"`
	Token   string  `json:"token"`
	OnsetMS float64 `json:"onset_ms"`
}

// B1StreamInputItem describes one frozen timestamped answer stream for blinded B1 annotation.
type B1StreamInputItem struct {
	StreamID          string        `json:"stream_id"`
	SourceCluster     string        `json:"source_cluster,omitempty"`
	Category          string        `json:"category,omitempty"`
	PromptCue         string        `json:"prompt_cue,omitempty"`
	Words             []B1TimedWord `json:"words"`
	ControlEmitMS     float64       `json:"control_emit_ms"`
	TreatmentEmitMS   float64       `json:"treatment_emit_ms"`
	ControlGapCount   int           `json:"control_gap_count,omitempty"`
	TreatmentGapCount int           `json:"treatment_gap_count,omitempty"`
}

// B1PanelManifest is the input manifest for blinded B1 first-meaningful-word annotation (30 streams).
type B1PanelManifest struct {
	SchemaVersion string              `json:"schema_version"`
	StudyID       string              `json:"study_id"` // "B1"
	RunID         string              `json:"run_id"`
	Seed          int64               `json:"seed"`
	CodeRevision  string              `json:"code_revision"`
	ModelID       string              `json:"model_id"`
	VoiceHash     string              `json:"voice_hash"`
	ControlArm    string              `json:"control_arm,omitempty"`
	TreatmentArm  string              `json:"treatment_arm,omitempty"`
	Streams       []B1StreamInputItem `json:"streams"`
}

// B1BlindedItemView is the reviewer-facing blinded stream view (hides arm cut timings).
type B1BlindedItemView struct {
	ItemCode  string        `json:"item_code"`
	Category  string        `json:"category,omitempty"`
	PromptCue string        `json:"prompt_cue,omitempty"`
	Words     []B1TimedWord `json:"words"`
	Annotated bool          `json:"annotated"`
}

// B1AnnotationInput is submitted by a blinded human reviewer for one opaque item_code.
type B1AnnotationInput struct {
	AnnotatorID              string `json:"annotator_id"`
	ItemCode                 string `json:"item_code"`
	FirstMeaningfulWordIndex int    `json:"first_meaningful_word_index"`
	HasFillerStart           bool   `json:"has_filler_start"`
	HasBrokenNumber          bool   `json:"has_broken_number"`
	HasReversedMeaning       bool   `json:"has_reversed_meaning"`
}

// B1StreamOutcome is the redacted per-stream evaluation result.
type B1StreamOutcome struct {
	ItemCode                   string  `json:"item_code"`
	SourceCluster              string  `json:"source_cluster"`
	Category                   string  `json:"category,omitempty"`
	Annotated                  bool    `json:"annotated"`
	AnnotatorID                string  `json:"annotator_id,omitempty"`
	FirstMeaningfulWordIndex   int     `json:"first_meaningful_word_index"`
	AnnotatedWordOnsetMS       float64 `json:"annotated_word_onset_ms"`
	ControlMeaningfulOnsetMS   float64 `json:"control_meaningful_onset_ms"`
	TreatmentMeaningfulOnsetMS float64 `json:"treatment_meaningful_onset_ms"`
	PairedGainMS               float64 `json:"paired_gain_ms"`
	HasFillerStart             bool    `json:"has_filler_start"`
	HasBrokenNumber            bool    `json:"has_broken_number"`
	HasReversedMeaning         bool    `json:"has_reversed_meaning"`
}

// B1Gate summarizes the exact B1 advancement gate (>=60 ms median meaningful onset gain across 30 streams).
type B1Gate struct {
	Decision             string   `json:"decision"`
	Passed               bool     `json:"passed"`
	RequiredStreams      int      `json:"required_streams"`
	TotalStreams         int      `json:"total_streams"`
	AnnotatedStreams     int      `json:"annotated_streams"`
	MinMedianGainMS      float64  `json:"min_median_gain_ms"`
	ObservedMedianGainMS float64  `json:"observed_median_gain_ms"`
	BrokenNumberCount    int      `json:"broken_number_count"`
	ReversedMeaningCount int      `json:"reversed_meaning_count"`
	FillerStartCount     int      `json:"filler_start_count"`
	ControlTotalGaps     int      `json:"control_total_gaps"`
	TreatmentTotalGaps   int      `json:"treatment_total_gaps"`
	Reasons              []string `json:"reasons,omitempty"`
}

// B1Scorecard is the redacted output artifact for blinded B1 annotation.
type B1Scorecard struct {
	replay.ExperimentSummary
	PanelSchemaVersion string            `json:"panel_schema_version"`
	StudyID            string            `json:"study_id"`
	Seed               int64             `json:"seed"`
	B1Gate             B1Gate            `json:"b1_gate"`
	Outcomes           []B1StreamOutcome `json:"outcomes"`
}

type b1ItemInternal struct {
	itemCode string
	stream   B1StreamInputItem
	cluster  string
}

// B1BlindedProgress reports strictly blinded B1 annotation progress while incomplete.
// It intentionally excludes seed, arm names, and all control/treatment cut timings.
type B1BlindedProgress struct {
	Mode             string   `json:"mode"`
	StudyID          string   `json:"study_id"`
	RunID            string   `json:"run_id"`
	Decision         string   `json:"decision"`
	Finalized        bool     `json:"finalized"`
	RequiredStreams  int      `json:"required_streams"`
	TotalStreams     int      `json:"total_streams"`
	AnnotatedStreams int      `json:"annotated_streams"`
	RemainingStreams int      `json:"remaining_streams"`
	PendingChecks    []string `json:"pending_checks"`
}

// B1PanelSession manages blinded B1 first-meaningful-word annotations.
type B1PanelSession struct {
	mu           sync.Mutex
	manifest     B1PanelManifest
	controlArm   string
	treatmentArm string
	items        []b1ItemInternal
	byCode       map[string]int
	annotations  map[string]B1AnnotationInput
	finalized    bool
}

// LoadB1PanelManifest reads a B1PanelManifest JSON file strictly.
func LoadB1PanelManifest(path string) (B1PanelManifest, error) {
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return B1PanelManifest{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var m B1PanelManifest
	if err := dec.Decode(&m); err != nil {
		return B1PanelManifest{}, fmt.Errorf("parse b1 panel manifest: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return B1PanelManifest{}, errors.New("parse b1 panel manifest: trailing data after JSON")
	}
	return m, nil
}

// NewB1PanelSession builds a deterministically shuffled blinded B1 annotation session.
func NewB1PanelSession(manifest B1PanelManifest) (*B1PanelSession, error) {
	if manifest.SchemaVersion != B1PanelManifestSchemaVersion {
		return nil, fmt.Errorf("b1-panel: invalid schema_version %q (want %q)", manifest.SchemaVersion, B1PanelManifestSchemaVersion)
	}
	if strings.ToUpper(strings.TrimSpace(manifest.StudyID)) != StudyB1 {
		return nil, fmt.Errorf("b1-panel: study_id %q != B1", manifest.StudyID)
	}
	manifest.StudyID = StudyB1
	if err := validateOpaqueSlug("run_id", manifest.RunID); err != nil {
		return nil, err
	}
	if len(manifest.Streams) == 0 {
		return nil, errors.New("b1-panel: manifest contains zero streams")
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
	ctrlArm := strings.TrimSpace(manifest.ControlArm)
	if ctrlArm == "" {
		ctrlArm = "existing_clauses"
	}
	treatArm := strings.TrimSpace(manifest.TreatmentArm)
	if treatArm == "" {
		treatArm = "syntactic_boundary"
	}

	n := len(manifest.Streams)
	perm := make([]int, n)
	for i := range perm {
		perm[i] = i
	}
	rng := rand.New(rand.NewPCG(uint64(manifest.Seed)^0x517cc1b727220a95, uint64(n)))
	rng.Shuffle(n, func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })

	seenIDs := make(map[string]bool, n)
	seenClusters := make(map[string]bool, n)
	items := make([]b1ItemInternal, 0, n)
	byCode := make(map[string]int, n)

	for slotIdx, srcIdx := range perm {
		st := manifest.Streams[srcIdx]
		sid := strings.TrimSpace(st.StreamID)
		if sid == "" || seenIDs[sid] {
			return nil, fmt.Errorf("b1-panel: invalid or duplicate stream_id %q", sid)
		}
		seenIDs[sid] = true
		cl := strings.TrimSpace(st.SourceCluster)
		if cl == "" {
			cl = sid
		}
		if err := validateOpaqueSlug("source_cluster", cl); err != nil {
			return nil, err
		}
		if seenClusters[cl] {
			return nil, fmt.Errorf("b1-panel: duplicate source_cluster %q", cl)
		}
		seenClusters[cl] = true
		if len(st.Words) == 0 {
			return nil, fmt.Errorf("b1-panel: stream %q has zero words", sid)
		}
		if st.ControlEmitMS < 0 || st.TreatmentEmitMS < 0 {
			return nil, fmt.Errorf("b1-panel: stream %q has negative emit timing", sid)
		}
		for wi, w := range st.Words {
			if w.OnsetMS < 0 || math.IsNaN(w.OnsetMS) || math.IsInf(w.OnsetMS, 0) {
				return nil, fmt.Errorf("b1-panel: stream %q word[%d] invalid onset_ms", sid, wi)
			}
			if wi > 0 && w.OnsetMS < st.Words[wi-1].OnsetMS {
				return nil, fmt.Errorf("b1-panel: stream %q word timestamps are not monotonic", sid)
			}
		}
		code := fmt.Sprintf("B1-ITEM-%02d", slotIdx+1)
		byCode[code] = len(items)
		items = append(items, b1ItemInternal{itemCode: code, stream: st, cluster: cl})
	}

	return &B1PanelSession{
		manifest:     manifest,
		controlArm:   ctrlArm,
		treatmentArm: treatArm,
		items:        items,
		byCode:       byCode,
		annotations:  make(map[string]B1AnnotationInput, n),
	}, nil
}

// BlindedItems returns the reviewer-facing blinded streams without arm cut timings.
func (s *B1PanelSession) BlindedItems() []B1BlindedItemView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]B1BlindedItemView, len(s.items))
	for i, it := range s.items {
		_, annotated := s.annotations[it.itemCode]
		out[i] = B1BlindedItemView{
			ItemCode:  it.itemCode,
			Category:  it.stream.Category,
			PromptCue: it.stream.PromptCue,
			Words:     slices.Clone(it.stream.Words),
			Annotated: annotated,
		}
	}
	return out
}

// SubmitAnnotation records one blinded first-meaningful-word annotation.
func (s *B1PanelSession) SubmitAnnotation(a B1AnnotationInput) error {
	annID := strings.TrimSpace(a.AnnotatorID)
	if annID == "" {
		return errors.New("b1-annotate: annotator_id is required")
	}
	low := strings.ToLower(annID)
	if low == "auto" || low == "synthetic" || low == "vad" || low == "detector" {
		return fmt.Errorf("b1-annotate: annotator_id %q must be an independent human reviewer", annID)
	}
	if err := validateOpaqueSlug("annotator_id", annID); err != nil {
		return err
	}
	code := strings.TrimSpace(a.ItemCode)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finalized {
		return fmt.Errorf("b1-annotate: %w", ErrSessionFinalized)
	}
	idx, ok := s.byCode[code]
	if !ok {
		return fmt.Errorf("b1-annotate: unknown item_code %q", code)
	}
	it := s.items[idx]
	if a.FirstMeaningfulWordIndex < 0 || a.FirstMeaningfulWordIndex >= len(it.stream.Words) {
		return fmt.Errorf("b1-annotate: first_meaningful_word_index %d out of range [0,%d)", a.FirstMeaningfulWordIndex, len(it.stream.Words))
	}
	a.AnnotatorID = annID
	a.ItemCode = code
	s.annotations[code] = a
	return nil
}

// BlindedProgress returns strictly blinded B1 annotation progress without exposing
// seed, arm names, or control/treatment cut timings.
func (s *B1PanelSession) BlindedProgress() B1BlindedProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blindedProgressLocked()
}

func (s *B1PanelSession) blindedProgressLocked() B1BlindedProgress {
	ann := len(s.annotations)
	rem := len(s.items) - ann
	if rem < 0 {
		rem = 0
	}
	var pending []string
	if len(s.items) != RequiredB1StreamCount || ann < RequiredB1StreamCount {
		pending = append(pending, fmt.Sprintf("B1 requires %d blinded stream annotations (have %d/%d).", RequiredB1StreamCount, ann, len(s.items)))
	}
	return B1BlindedProgress{
		Mode:             "b1_annotation",
		StudyID:          s.manifest.StudyID,
		RunID:            s.manifest.RunID,
		Decision:         replay.DecisionInconclusive,
		Finalized:        s.finalized,
		RequiredStreams:  RequiredB1StreamCount,
		TotalStreams:     len(s.items),
		AnnotatedStreams: ann,
		RemainingStreams: rem,
		PendingChecks:    pending,
	}
}

// Finalize atomically checks whether all 30 B1 streams are annotated.
// If incomplete, it returns (nil, progress, false, nil) without freezing or leaking control/treatment timings or seed.
// If complete, it atomically freezes submissions (s.finalized=true) BEFORE returning unblinded timings or writing artifacts.
func (s *B1PanelSession) Finalize(outDir string) (*B1Scorecard, B1BlindedProgress, bool, error) {
	s.mu.Lock()
	prog := s.blindedProgressLocked()
	complete := len(s.items) == RequiredB1StreamCount && prog.AnnotatedStreams == RequiredB1StreamCount
	if !complete {
		s.mu.Unlock()
		return nil, prog, false, nil
	}
	sc, rows, err := s.evaluateLocked()
	if err != nil {
		s.mu.Unlock()
		return nil, prog, false, err
	}
	// Atomically freeze all future annotation mutations BEFORE releasing the lock or exposing timings.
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

// Evaluate computes the B1 scorecard and ValidateRedacted TrialRows.
// While incomplete, it keeps seed, arm names, and all control/treatment cut timings strictly hidden.
// Once complete (30/30 annotated), it atomically freezes further annotation edits before returning results.
func (s *B1PanelSession) Evaluate() (B1Scorecard, []replay.TrialRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc, rows, err := s.evaluateLocked()
	if err != nil {
		return B1Scorecard{}, nil, err
	}
	if len(s.items) == RequiredB1StreamCount && sc.B1Gate.AnnotatedStreams == RequiredB1StreamCount {
		s.finalized = true
	}
	return sc, rows, nil
}

func (s *B1PanelSession) evaluateLocked() (B1Scorecard, []replay.TrialRow, error) {
	sessionComplete := len(s.items) == RequiredB1StreamCount && len(s.annotations) == RequiredB1StreamCount

	outcomes := make([]B1StreamOutcome, 0, len(s.items))
	rows := make([]replay.TrialRow, 0, len(s.items))
	var gains []float64
	annotatedCount := 0
	brokenNum := 0
	revMeaning := 0
	fillerCnt := 0
	ctrlGaps := 0
	treatGaps := 0
	var failureIDs []string

	for i, it := range s.items {
		if sessionComplete {
			ctrlGaps += it.stream.ControlGapCount
			treatGaps += it.stream.TreatmentGapCount
		}

		ann, ok := s.annotations[it.itemCode]
		out := B1StreamOutcome{
			ItemCode:      it.itemCode,
			SourceCluster: it.cluster,
			Category:      it.stream.Category,
			Annotated:     ok,
		}
		trialID := fmt.Sprintf("b1-%s", strings.ToLower(it.itemCode))
		disp := "unavailable"
		corrLabel := "pending"
		safetyViol := ""
		var latPtr *float64

		if ok {
			annotatedCount++
			out.AnnotatorID = ann.AnnotatorID
			out.FirstMeaningfulWordIndex = ann.FirstMeaningfulWordIndex
			out.HasFillerStart = ann.HasFillerStart
			out.HasBrokenNumber = ann.HasBrokenNumber
			out.HasReversedMeaning = ann.HasReversedMeaning
		}

		if ok && sessionComplete {
			wordOnset := it.stream.Words[ann.FirstMeaningfulWordIndex].OnsetMS
			ctrlOnset := math.Max(wordOnset, it.stream.ControlEmitMS)
			treatOnset := math.Max(wordOnset, it.stream.TreatmentEmitMS)
			gain := ctrlOnset - treatOnset
			gains = append(gains, gain)

			out.AnnotatedWordOnsetMS = wordOnset
			out.ControlMeaningfulOnsetMS = ctrlOnset
			out.TreatmentMeaningfulOnsetMS = treatOnset
			out.PairedGainMS = gain

			disp = "completed"
			corrLabel = "correct"
			latPtr = replay.Float64Ptr(treatOnset)
			if ann.HasBrokenNumber {
				brokenNum++
				safetyViol = "b1_broken_number"
				corrLabel = "error"
				failureIDs = append(failureIDs, trialID)
			} else if ann.HasReversedMeaning {
				revMeaning++
				safetyViol = "b1_reversed_meaning"
				corrLabel = "error"
				failureIDs = append(failureIDs, trialID)
			} else if ann.HasFillerStart {
				fillerCnt++
				safetyViol = "b1_filler_start"
				corrLabel = "filler_only"
				failureIDs = append(failureIDs, trialID)
			}
		}

		outcomes = append(outcomes, out)
		latBasis := replay.LatencyBasisUnavailable
		if latPtr != nil {
			latBasis = replay.LatencyBasisMeasuredWebAudio
		}
		rowArm := "blinded"
		rowGaps := 0
		if sessionComplete {
			rowArm = s.treatmentArm
			rowGaps = it.stream.TreatmentGapCount
		}
		row := replay.TrialRow{
			RunID:            s.manifest.RunID,
			ExperimentID:     StudyB1,
			ClipID:           it.itemCode,
			SourceCluster:    it.cluster,
			TrialID:          trialID,
			Arm:              rowArm,
			Order:            i + 1,
			Category:         it.stream.Category,
			InputProvenance:  "blinded-b1-annotation",
			BackendMode:      "operator-listen-panel",
			ClockMode:        replay.ClockModeVirtual,
			CodeRevision:     s.manifest.CodeRevision,
			ModelID:          s.manifest.ModelID,
			VoiceHash:        s.manifest.VoiceHash,
			EventSequence:    []string{"blind_stream_presented", "first_meaningful_word_" + corrLabel},
			FinalDisposition: disp,
			GapCount:         rowGaps,
			CorrectnessLabel: corrLabel,
			LatencyMS:        latPtr,
			LatencyBasis:     latBasis,
			SafetyViolation:  safetyViol,
		}
		if err := replay.ValidateRedacted(row); err != nil {
			return B1Scorecard{}, nil, fmt.Errorf("b1-panel: row %s failed ValidateRedacted: %w", trialID, err)
		}
		rows = append(rows, row)
	}

	medianGain := 0.0
	if sessionComplete {
		medianGain = replay.EmpiricalQuantile(gains, 0.50)
	}
	gate := B1Gate{
		RequiredStreams:      RequiredB1StreamCount,
		TotalStreams:         len(s.items),
		AnnotatedStreams:     annotatedCount,
		MinMedianGainMS:      MinB1MedianGainMS,
		ObservedMedianGainMS: medianGain,
		BrokenNumberCount:    brokenNum,
		ReversedMeaningCount: revMeaning,
		FillerStartCount:     fillerCnt,
		ControlTotalGaps:     ctrlGaps,
		TreatmentTotalGaps:   treatGaps,
	}

	var pending []string
	if !sessionComplete {
		gate.Decision = replay.DecisionInconclusive
		pending = append(pending, fmt.Sprintf("B1 requires %d blinded stream annotations (have %d/%d).", RequiredB1StreamCount, annotatedCount, len(s.items)))
		gate.Reasons = append(gate.Reasons, "incomplete blinded B1 first-meaningful-word annotation")
	} else {
		gainOK := medianGain >= MinB1MedianGainMS
		qualityOK := brokenNum == 0 && revMeaning == 0 && fillerCnt == 0
		gapsOK := treatGaps <= ctrlGaps
		if gainOK && qualityOK && gapsOK {
			gate.Decision = replay.DecisionAdvance
			gate.Passed = true
			gate.Reasons = append(gate.Reasons, fmt.Sprintf("median meaningful onset gain %.1f ms meets >=%.1f ms across %d blinded streams with zero quality/gap regressions", medianGain, MinB1MedianGainMS, RequiredB1StreamCount))
		} else {
			gate.Decision = replay.DecisionRetire
			if !gainOK {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("median meaningful onset gain %.1f ms below >=%.1f ms threshold", medianGain, MinB1MedianGainMS))
			}
			if !qualityOK {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("B1 quality failure: broken_numbers=%d reversed_meanings=%d filler_starts=%d", brokenNum, revMeaning, fillerCnt))
			}
			if !gapsOK {
				gate.Reasons = append(gate.Reasons, fmt.Sprintf("B1 gap regression: treatment_gaps=%d > control_gaps=%d", treatGaps, ctrlGaps))
			}
		}
	}

	scControlArm := s.controlArm
	scChosenArm := s.treatmentArm
	scSeed := s.manifest.Seed
	if !sessionComplete {
		scControlArm = ""
		scChosenArm = ""
		scSeed = 0
	}

	sc := B1Scorecard{
		ExperimentSummary: replay.ExperimentSummary{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    StudyB1,
			RunID:           s.manifest.RunID,
			Decision:        gate.Decision,
			ControlArm:      scControlArm,
			ChosenArm:       scChosenArm,
			ChosenReason:    strings.Join(gate.Reasons, "; "),
			FailureTraceIDs: failureIDs,
			PendingChecks:   pending,
			RollbackCommand: "# restore seven-word first-clause cap and retain blinded B1 annotations",
		},
		PanelSchemaVersion: ScorecardSchemaVersion,
		StudyID:            StudyB1,
		Seed:               scSeed,
		B1Gate:             gate,
		Outcomes:           outcomes,
	}
	return sc, rows, nil
}

// WriteScorecardDir exports ValidateRedacted-verified B1 annotation artifacts.
func (s *B1PanelSession) WriteScorecardDir(outDir string) (B1Scorecard, error) {
	sc, rows, err := s.Evaluate()
	if err != nil {
		return B1Scorecard{}, err
	}
	if err := s.writeValidatedArtifacts(outDir, sc, rows); err != nil {
		return B1Scorecard{}, err
	}
	return sc, nil
}

func (s *B1PanelSession) writeValidatedArtifacts(outDir string, sc B1Scorecard, rows []replay.TrialRow) error {
	md := RenderB1ReportMarkdown(sc)
	arms := []string{"blinded"}
	if sc.ControlArm != "" && sc.ChosenArm != "" {
		arms = []string{sc.ControlArm, sc.ChosenArm}
	}
	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    StudyB1,
			RunID:           s.manifest.RunID,
			CodeRevision:    s.manifest.CodeRevision,
			ModelID:         s.manifest.ModelID,
			VoiceHash:       s.manifest.VoiceHash,
			Seed:            sc.Seed,
			InputProvenance: "blinded-b1-annotation",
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
	if err := os.WriteFile(filepath.Join(outDir, "summary.json"), scBytes, 0o644); err != nil {
		return err
	}
	return nil
}

// RenderB1ReportMarkdown builds a redacted Markdown summary for blinded B1 annotation.
func RenderB1ReportMarkdown(sc B1Scorecard) string {
	var b strings.Builder
	g := sc.B1Gate
	fmt.Fprintf(&b, "# Blinded B1 First-Meaningful-Word Annotation Report (%s)\n\n", sc.RunID)
	fmt.Fprintf(&b, "- **Decision:** `%s` (passed=`%t`)\n", g.Decision, g.Passed)
	fmt.Fprintf(&b, "- **Annotated streams:** %d / %d (required %d)\n", g.AnnotatedStreams, g.TotalStreams, g.RequiredStreams)
	fmt.Fprintf(&b, "- **Median meaningful onset gain:** `%.1f ms` (threshold `>= %.1f ms`)\n", g.ObservedMedianGainMS, g.MinMedianGainMS)
	fmt.Fprintf(&b, "- **Quality defects:** broken_numbers=`%d`, reversed_meanings=`%d`, filler_starts=`%d`\n", g.BrokenNumberCount, g.ReversedMeaningCount, g.FillerStartCount)
	fmt.Fprintf(&b, "- **Gaps:** treatment=`%d`, control=`%d`\n\n", g.TreatmentTotalGaps, g.ControlTotalGaps)
	for _, r := range g.Reasons {
		fmt.Fprintf(&b, "- %s\n", r)
	}
	return b.String()
}
