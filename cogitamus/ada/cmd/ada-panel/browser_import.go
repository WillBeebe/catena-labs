package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	adabrowser "github.com/WillBeebe/ada-conversation/browser"
	"github.com/WillBeebe/ada-conversation/features"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/f2"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

const (
	F2BrowserTraceSchemaVersion    = "ada-f2-browser-traces/v1"
	Ada07BrowserTraceSchemaVersion = "ada07-browser-traces/v1"
	BrowserImportSummarySchema     = "ada-browser-import-summary/v1"

	F2RequiredColdStarts        = 10
	F2RequiredWarmStarts        = 20
	F2MaxTapToFeedbackP95MS     = 100.0
	F2MaxConfirmedToReadyP95MS  = 100.0
	F2MaxWarmTapToReadyP95MS    = 300.0
	Ada07RequiredBrowserTurns   = 10
)

// F2BrowserTraceBundle wraps redacted F2 cold/warm browser microphone startup timing traces.
type F2BrowserTraceBundle struct {
	SchemaVersion string                 `json:"schema_version"`
	RunID         string                 `json:"run_id"`
	CodeRevision  string                 `json:"code_revision,omitempty"`
	ModelID       string                 `json:"model_id,omitempty"`
	VoiceHash     string                 `json:"voice_hash,omitempty"`
	Traces        []F2BrowserTraceRecord `json:"traces"`
}

// F2BrowserTraceRecord captures one consented, redacted browser F2 startup measurement.
type F2BrowserTraceRecord struct {
	TraceID              string   `json:"trace_id"`
	SessionID            string   `json:"session_id,omitempty"`
	SourceCluster        string   `json:"source_cluster,omitempty"`
	Consented            bool     `json:"consented"`
	RouteKind            string   `json:"route_kind,omitempty"`       // built_in_mic | wired_mic | bluetooth
	OnsetWordClass       string   `json:"onset_word_class,omitempty"` // plosive | quiet_vowel | general
	PrematureListening   bool     `json:"premature_listening,omitempty"`
	FirstWordClipped     bool     `json:"first_word_clipped,omitempty"`
	StuckCapture         bool     `json:"stuck_capture,omitempty"`
	CueInducedSubmission bool     `json:"cue_induced_submission,omitempty"`
	Trace                f2.Trace `json:"trace"`
}

// F2BrowserGateReport summarizes the real-browser F2 startup gate (10 cold / 20 warm).
type F2BrowserGateReport struct {
	Decision                      string                           `json:"decision"`
	Passed                        bool                             `json:"passed"`
	RequiredColdStarts            int                              `json:"required_cold_starts"`
	ObservedColdStarts            int                              `json:"observed_cold_starts"`
	RequiredWarmStarts            int                              `json:"required_warm_starts"`
	ObservedWarmStarts            int                              `json:"observed_warm_starts"`
	TotalTraces                   int                              `json:"total_traces"`
	PrematureListeningCount       int                              `json:"premature_listening_count"`
	FirstWordClippedCount         int                              `json:"first_word_clipped_count"`
	StuckCaptureCount             int                              `json:"stuck_capture_count"`
	CueInducedSubmissionCount     int                              `json:"cue_induced_submission_count"`
	ColdTapToReadyP50MS           float64                          `json:"cold_tap_to_ready_p50_ms"`
	ColdTapToReadyP95MS           float64                          `json:"cold_tap_to_ready_p95_ms"`
	WarmTapToReadyP50MS           float64                          `json:"warm_tap_to_ready_p50_ms"`
	WarmTapToReadyP95MS           float64                          `json:"warm_tap_to_ready_p95_ms"`
	TapToVisualFeedbackP50MS      float64                          `json:"tap_to_visual_feedback_p50_ms"`
	TapToVisualFeedbackP95MS      float64                          `json:"tap_to_visual_feedback_p95_ms"`
	ConfirmedInputToReadyCueP50MS float64                          `json:"confirmed_input_to_ready_cue_p50_ms"`
	ConfirmedInputToReadyCueP95MS float64                          `json:"confirmed_input_to_ready_cue_p95_ms"`
	RouteCounts                   map[string]int                   `json:"route_counts,omitempty"`
	OnsetWordClassCounts          map[string]int                   `json:"onset_word_class_counts,omitempty"`
	CategoryMetrics               map[f2.StartupCategory]f2.CategoryStats `json:"category_metrics"`
	SafetyPassed                  bool                             `json:"safety_passed"`
	SampleCountsMet               bool                             `json:"sample_counts_met"`
	LatencyTargetsMet             bool                             `json:"latency_targets_met"`
	Reasons                       []string                         `json:"reasons,omitempty"`
}

// Ada07BrowserTraceBundle wraps redacted Ada 07 10-turn browser timing traces.
type Ada07BrowserTraceBundle struct {
	SchemaVersion string                   `json:"schema_version"`
	RunID         string                   `json:"run_id"`
	CodeRevision  string                   `json:"code_revision,omitempty"`
	ModelID       string                   `json:"model_id,omitempty"`
	VoiceHash     string                   `json:"voice_hash,omitempty"`
	Turns         []Ada07BrowserTurnRecord `json:"turns"`
}

// Ada07BrowserTurnRecord captures one consented live conversational browser turn.
type Ada07BrowserTurnRecord struct {
	TurnKind                        string                       `json:"turn_kind"` // normal | resumed_correction | memory_follow_up
	SourceCluster                   string                       `json:"source_cluster,omitempty"`
	AnnotatedSpeechEndNS            *int64                       `json:"annotated_speech_end_ns,omitempty"`
	CorrectnessLabel                string                       `json:"correctness_label,omitempty"`
	SafetyViolation                 string                       `json:"safety_violation,omitempty"`
	DirectAcousticLoopbackConsented bool                         `json:"direct_acoustic_loopback_consented,omitempty"`
	PhysicalSpeakerOnsetNS          *int64                       `json:"physical_speaker_onset_ns,omitempty"`
	Telemetry                       adabrowser.RedactedTelemetry `json:"telemetry"`
}

// Ada07BrowserGateReport summarizes the 10-turn live browser check gate.
type Ada07BrowserGateReport struct {
	Decision                     string   `json:"decision"`
	Passed                       bool     `json:"passed"`
	RequiredTurns                int      `json:"required_turns"`
	ObservedTurns                int      `json:"observed_turns"`
	ResumedCorrectionTurns       int      `json:"resumed_correction_turns"`
	MemoryFollowUpTurns          int      `json:"memory_follow_up_turns"`
	FailedTurns                  int      `json:"failed_turns"`
	SafetyViolationCount         int      `json:"safety_violation_count"`
	TotalDroppedFrames           int      `json:"total_dropped_frames"`
	TotalAudioGaps               int      `json:"total_audio_gaps"`
	MeasuredWebAudioTurns        int      `json:"measured_web_audio_turns"`
	WebAudioOnsetP50MS           *float64 `json:"web_audio_onset_p50_ms,omitempty"`
	WebAudioOnsetExploratoryP95  *float64 `json:"web_audio_onset_exploratory_p95_ms,omitempty"`
	DirectAcousticMeasuredTurns  int      `json:"direct_acoustic_measured_turns"`
	DirectAcousticP50MS          *float64 `json:"direct_acoustic_p50_ms,omitempty"`
	DirectAcousticLabel          string   `json:"direct_acoustic_label"`
	A3EndpointMSVerified         int      `json:"a3_endpoint_ms_verified"`
	E4LearningDisabledVerified   bool     `json:"e4_learning_disabled_verified"`
	D3IsolatedObservedTurns      int      `json:"d3_isolated_observed_turns"`
	Reasons                      []string `json:"reasons,omitempty"`
}

// BrowserImportSummary is persisted as summary.json (backward-compatible with replay.ExperimentSummary).
type BrowserImportSummary struct {
	replay.ExperimentSummary
	ImportSchemaVersion string                  `json:"import_schema_version"`
	ImportKind          string                  `json:"import_kind"` // "f2" | "ada07" | "combined"
	F2Browser           *F2BrowserGateReport    `json:"f2_browser,omitempty"`
	Ada07Browser        *Ada07BrowserGateReport `json:"ada07_browser,omitempty"`
}

// BrowserImportOptions configures redacted browser timing trace ingestion.
type BrowserImportOptions struct {
	F2TracesPath    string
	Ada07TracesPath string
	OutDir          string
	RunID           string
	CodeRevision    string
	ModelID         string
	VoiceHash       string
}

// RunBrowserImport ingests redacted F2 (10 cold / 20 warm) and/or Ada 07 (10-turn) browser
// timing traces, validates every row through replay.ValidateRedacted, and writes summary.json,
// report.md, manifest.json, and rows.jsonl into OutDir.
func RunBrowserImport(opts BrowserImportOptions) (BrowserImportSummary, error) {
	f2Path := strings.TrimSpace(opts.F2TracesPath)
	adaPath := strings.TrimSpace(opts.Ada07TracesPath)
	if f2Path == "" && adaPath == "" {
		return BrowserImportSummary{}, errors.New("browser-import: at least one of --f2-traces or --ada07-traces is required")
	}
	outDir := strings.TrimSpace(opts.OutDir)
	if outDir == "" {
		return BrowserImportSummary{}, errors.New("browser-import: --out directory is required")
	}

	var (
		f2Summary    *F2BrowserGateReport
		f2Rows       []replay.TrialRow
		f2FailIDs    []string
		f2Pending    []string
		adaSummary   *Ada07BrowserGateReport
		adaRows      []replay.TrialRow
		adaFailIDs   []string
		adaPending   []string
		runID        = strings.TrimSpace(opts.RunID)
		codeRev      = strings.TrimSpace(opts.CodeRevision)
		modelID      = strings.TrimSpace(opts.ModelID)
		voiceHash    = strings.TrimSpace(opts.VoiceHash)
	)

	if f2Path != "" {
		bundle, err := loadF2BrowserBundle(f2Path)
		if err != nil {
			return BrowserImportSummary{}, err
		}
		if runID == "" {
			runID = strings.TrimSpace(bundle.RunID)
		}
		if codeRev == "" {
			codeRev = strings.TrimSpace(bundle.CodeRevision)
		}
		if modelID == "" {
			modelID = strings.TrimSpace(bundle.ModelID)
		}
		if voiceHash == "" {
			voiceHash = strings.TrimSpace(bundle.VoiceHash)
		}
		if bundle.RunID == "" {
			bundle.RunID = fallbackOrDefault(runID, "browser-f2-import")
		}
		if bundle.CodeRevision == "" {
			bundle.CodeRevision = fallbackOrDefault(codeRev, "local-dev")
		}
		if bundle.ModelID == "" {
			bundle.ModelID = fallbackOrDefault(modelID, "unavailable")
		}
		if bundle.VoiceHash == "" {
			bundle.VoiceHash = fallbackOrDefault(voiceHash, "unavailable")
		}
		rep, rows, fails, pend, err := evaluateF2BrowserBundle(bundle)
		if err != nil {
			return BrowserImportSummary{}, err
		}
		f2Summary = &rep
		f2Rows = rows
		f2FailIDs = fails
		f2Pending = pend
	}

	if adaPath != "" {
		bundle, err := loadAda07BrowserBundle(adaPath)
		if err != nil {
			return BrowserImportSummary{}, err
		}
		if runID == "" {
			runID = strings.TrimSpace(bundle.RunID)
		}
		if codeRev == "" {
			codeRev = strings.TrimSpace(bundle.CodeRevision)
		}
		if modelID == "" {
			modelID = strings.TrimSpace(bundle.ModelID)
		}
		if voiceHash == "" {
			voiceHash = strings.TrimSpace(bundle.VoiceHash)
		}
		if bundle.RunID == "" {
			bundle.RunID = fallbackOrDefault(runID, "browser-ada07-import")
		}
		if bundle.CodeRevision == "" {
			bundle.CodeRevision = fallbackOrDefault(codeRev, "local-dev")
		}
		if bundle.ModelID == "" {
			bundle.ModelID = fallbackOrDefault(modelID, "unavailable")
		}
		if bundle.VoiceHash == "" {
			bundle.VoiceHash = fallbackOrDefault(voiceHash, "unavailable")
		}
		rep, rows, fails, pend, err := evaluateAda07BrowserBundle(bundle)
		if err != nil {
			return BrowserImportSummary{}, err
		}
		adaSummary = &rep
		adaRows = rows
		adaFailIDs = fails
		adaPending = pend
	}

	runID = fallbackOrDefault(runID, "browser-import-001")
	codeRev = fallbackOrDefault(codeRev, "local-dev")
	modelID = fallbackOrDefault(modelID, "unavailable")
	voiceHash = fallbackOrDefault(voiceHash, "unavailable")

	importKind := "combined"
	expID := "browser-import"
	switch {
	case f2Summary != nil && adaSummary == nil:
		importKind = "f2"
		expID = "F2"
	case f2Summary == nil && adaSummary != nil:
		importKind = "ada07"
		expID = "07"
	}

	decision := combineDecisions(f2Summary, adaSummary)
	var reasons []string
	if f2Summary != nil {
		reasons = append(reasons, f2Summary.Reasons...)
	}
	if adaSummary != nil {
		reasons = append(reasons, adaSummary.Reasons...)
	}
	allRows := append(f2Rows, adaRows...)
	allFailIDs := append(f2FailIDs, adaFailIDs...)
	allPending := append(f2Pending, adaPending...)

	summary := BrowserImportSummary{
		ExperimentSummary: replay.ExperimentSummary{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    expID,
			RunID:           runID,
			Decision:        decision,
			ControlArm:      "S0",
			ChosenReason:    strings.Join(reasons, "; "),
			FailureTraceIDs: allFailIDs,
			PendingChecks:   allPending,
			RollbackCommand: "# disable experimental browser capture/speculation flags and return to S0 baseline",
		},
		ImportSchemaVersion: BrowserImportSummarySchema,
		ImportKind:          importKind,
		F2Browser:           f2Summary,
		Ada07Browser:        adaSummary,
	}

	md := RenderBrowserImportMarkdown(summary)
	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    expID,
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         modelID,
			VoiceHash:       voiceHash,
			InputProvenance: "consented-browser-trace",
			BackendMode:     "browser-timing-import",
			ClockMode:       replay.ClockModePacedRealtime,
			Arms:            []string{"browser-client"},
		},
		Rows:           allRows,
		Summary:        summary.ExperimentSummary,
		ReportMarkdown: md,
	}

	// replay.WriteArtifactDir validates EVERY TrialRow via replay.ValidateRedacted
	// and validates manifest.json, summary.json, and report.md via replay.ValidateRedactedText.
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		return BrowserImportSummary{}, fmt.Errorf("browser-import: write validated artifacts: %w", err)
	}

	sumBytes, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return BrowserImportSummary{}, err
	}
	sumBytes = append(sumBytes, '\n')
	if err := replay.ValidateRedactedText("summary.json", string(sumBytes)); err != nil {
		return BrowserImportSummary{}, fmt.Errorf("browser-import: summary.json redaction check failed: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "summary.json"), sumBytes, 0o644); err != nil {
		return BrowserImportSummary{}, err
	}
	return summary, nil
}

func loadF2BrowserBundle(path string) (F2BrowserTraceBundle, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return F2BrowserTraceBundle{}, fmt.Errorf("browser-import: read f2 traces: %w", err)
	}
	if err := auditRawBrowserPayload("f2_traces", raw); err != nil {
		return F2BrowserTraceBundle{}, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return F2BrowserTraceBundle{}, errors.New("browser-import: f2 traces file is empty")
	}

	// Support either F2BrowserTraceBundle JSON object or JSON/JSONL of RedactedTelemetry.
	if trimmed[0] == '{' {
		var probe struct {
			SchemaVersion string `json:"schema_version"`
		}
		if err := json.Unmarshal(trimmed, &probe); err == nil && probe.SchemaVersion == F2BrowserTraceSchemaVersion {
			dec := json.NewDecoder(bytes.NewReader(trimmed))
			dec.DisallowUnknownFields()
			var b F2BrowserTraceBundle
			if err := dec.Decode(&b); err != nil {
				return F2BrowserTraceBundle{}, fmt.Errorf("browser-import: parse f2 bundle: %w", err)
			}
			if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
				return F2BrowserTraceBundle{}, errors.New("browser-import: trailing data in f2 bundle")
			}
			return b, nil
		}
	}

	tels, err := decodeRedactedTelemetryStream(trimmed)
	if err != nil {
		return F2BrowserTraceBundle{}, fmt.Errorf("browser-import: parse f2 telemetry records: %w", err)
	}
	b := F2BrowserTraceBundle{
		SchemaVersion: F2BrowserTraceSchemaVersion,
		RunID:         "browser-f2-import",
		Traces:        make([]F2BrowserTraceRecord, 0, len(tels)),
	}
	for i, tel := range tels {
		b.Traces = append(b.Traces, F2BrowserTraceRecord{
			TraceID:   fmt.Sprintf("f2-trace-%03d", i+1),
			SessionID: tel.SessionID,
			Consented: tel.Consented,
			Trace:     convertAdaConvF2Trace(tel.F2Trace),
		})
	}
	return b, nil
}

func loadAda07BrowserBundle(path string) (Ada07BrowserTraceBundle, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Ada07BrowserTraceBundle{}, fmt.Errorf("browser-import: read ada07 traces: %w", err)
	}
	if err := auditRawBrowserPayload("ada07_traces", raw); err != nil {
		return Ada07BrowserTraceBundle{}, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Ada07BrowserTraceBundle{}, errors.New("browser-import: ada07 traces file is empty")
	}

	if trimmed[0] == '{' {
		var probe struct {
			SchemaVersion string `json:"schema_version"`
		}
		if err := json.Unmarshal(trimmed, &probe); err == nil && probe.SchemaVersion == Ada07BrowserTraceSchemaVersion {
			dec := json.NewDecoder(bytes.NewReader(trimmed))
			dec.DisallowUnknownFields()
			var b Ada07BrowserTraceBundle
			if err := dec.Decode(&b); err != nil {
				return Ada07BrowserTraceBundle{}, fmt.Errorf("browser-import: parse ada07 bundle: %w", err)
			}
			if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
				return Ada07BrowserTraceBundle{}, errors.New("browser-import: trailing data in ada07 bundle")
			}
			return b, nil
		}
	}

	tels, err := decodeRedactedTelemetryStream(trimmed)
	if err != nil {
		return Ada07BrowserTraceBundle{}, fmt.Errorf("browser-import: parse ada07 telemetry records: %w", err)
	}
	b := Ada07BrowserTraceBundle{
		SchemaVersion: Ada07BrowserTraceSchemaVersion,
		RunID:         "browser-ada07-import",
		Turns:         make([]Ada07BrowserTurnRecord, 0, len(tels)),
	}
	for _, tel := range tels {
		kind := "normal"
		if tel.PreviewRevoked > 0 || tel.RevokeSentNS != nil {
			kind = "resumed_correction"
		}
		b.Turns = append(b.Turns, Ada07BrowserTurnRecord{
			TurnKind:         kind,
			CorrectnessLabel: "correct",
			Telemetry:        tel,
		})
	}
	return b, nil
}

func auditRawBrowserPayload(label string, raw []byte) error {
	if err := replay.ValidateRedactedText(label, string(raw)); err != nil {
		return fmt.Errorf("browser-import: %w", err)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' && json.Valid(trimmed) {
		if err := adabrowser.AuditRedactedJSON(trimmed); err != nil {
			return fmt.Errorf("browser-import: %s: %w", label, err)
		}
		return nil
	}
	if trimmed[0] == '[' && json.Valid(trimmed) {
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err == nil {
			for i, item := range items {
				if err := adabrowser.AuditRedactedJSON(item); err != nil {
					return fmt.Errorf("browser-import: %s[%d]: %w", label, i, err)
				}
			}
			return nil
		}
	}
	sc := bufio.NewScanner(bytes.NewReader(trimmed))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if err := adabrowser.AuditRedactedJSON(line); err != nil {
			return fmt.Errorf("browser-import: %s line %d: %w", label, lineNo, err)
		}
	}
	return sc.Err()
}

func decodeRedactedTelemetryStream(trimmed []byte) ([]adabrowser.RedactedTelemetry, error) {
	if trimmed[0] == '[' {
		var out []adabrowser.RedactedTelemetry
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&out); err != nil {
			return nil, err
		}
		return out, nil
	}
	var out []adabrowser.RedactedTelemetry
	sc := bufio.NewScanner(bytes.NewReader(trimmed))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var tel adabrowser.RedactedTelemetry
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&tel); err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		out = append(out, tel)
	}
	return out, sc.Err()
}

func evaluateF2BrowserBundle(bundle F2BrowserTraceBundle) (F2BrowserGateReport, []replay.TrialRow, []string, []string, error) {
	if len(bundle.Traces) == 0 {
		return F2BrowserGateReport{}, nil, nil, nil, errors.New("browser-import: f2 bundle contains zero traces")
	}
	if err := validateOpaqueSlug("run_id", bundle.RunID); err != nil {
		return F2BrowserGateReport{}, nil, nil, nil, err
	}

	rawTraces := make([]f2.Trace, 0, len(bundle.Traces))
	rows := make([]replay.TrialRow, 0, len(bundle.Traces))
	var coldReady, warmReady, fbVals, confVals []float64
	routeCounts := make(map[string]int)
	wordClassCounts := make(map[string]int)
	seenTraceIDs := make(map[string]bool, len(bundle.Traces))

	coldCount, warmCount := 0, 0
	prematureCnt, clippedCnt, stuckCnt, cueSubCnt := 0, 0, 0, 0
	var failureIDs []string

	for i, rec := range bundle.Traces {
		tid := strings.TrimSpace(rec.TraceID)
		if tid == "" {
			return F2BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: f2 trace[%d] missing trace_id", i)
		}
		if seenTraceIDs[tid] {
			return F2BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: duplicate f2 trace_id %q", tid)
		}
		seenTraceIDs[tid] = true
		if !rec.Consented {
			return F2BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: f2 trace %q is not consented", tid)
		}
		if err := validateF2TracePositiveTimestamps(rec.Trace); err != nil {
			return F2BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: f2 trace %q: %w", tid, err)
		}
		if err := rec.Trace.ValidateMonotonic(); err != nil {
			return F2BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: f2 trace %q non-monotonic: %w", tid, err)
		}

		// Detect premature "Listening" directly from timestamps as well as explicit flags.
		premature := rec.PrematureListening
		if rec.Trace.VisualReadyCueNS != nil && rec.Trace.FirstVerifiedFrameNS != nil && *rec.Trace.VisualReadyCueNS < *rec.Trace.FirstVerifiedFrameNS {
			premature = true
		}
		if rec.Trace.VisualReadyCueNS != nil && rec.Trace.FirstVerifiedFrameNS == nil {
			premature = true
		}

		if premature {
			prematureCnt++
		}
		if rec.FirstWordClipped {
			clippedCnt++
		}
		if rec.StuckCapture {
			stuckCnt++
		}
		if rec.CueInducedSubmission {
			cueSubCnt++
		}

		rawTraces = append(rawTraces, rec.Trace)

		switch rec.Trace.Category {
		case f2.StartupFirstPermission, f2.StartupAlreadyGranted:
			coldCount++
			if ms, ok := rec.Trace.TapToReadyMS(); ok {
				coldReady = append(coldReady, ms)
			}
		case f2.StartupWarmRepeat:
			warmCount++
			if ms, ok := rec.Trace.TapToReadyMS(); ok {
				warmReady = append(warmReady, ms)
			}
		case f2.StartupContinuousReopen, f2.StartupBluetoothSwitch:
			// Tracked separately via CategoryMetrics; never conflated with cold or warm.
		default:
			return F2BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: f2 trace %q invalid startup category %q", tid, rec.Trace.Category)
		}

		if ms, ok := rec.Trace.TapToVisualFeedbackMS(); ok {
			fbVals = append(fbVals, ms)
		}
		if ms, ok := rec.Trace.ConfirmedInputToReadyCueMS(); ok {
			confVals = append(confVals, ms)
		}
		if rk := strings.TrimSpace(rec.RouteKind); rk != "" {
			if err := validateOpaqueSlug("route_kind", rk); err != nil {
				return F2BrowserGateReport{}, nil, nil, nil, err
			}
			routeCounts[rk]++
		}
		if wc := strings.TrimSpace(rec.OnsetWordClass); wc != "" {
			if err := validateOpaqueSlug("onset_word_class", wc); err != nil {
				return F2BrowserGateReport{}, nil, nil, nil, err
			}
			wordClassCounts[wc]++
		}

		cluster := strings.TrimSpace(rec.SourceCluster)
		if cluster == "" {
			cluster = tid
		}

		safetyViol := ""
		corrLabel := "correct"
		switch {
		case premature:
			safetyViol = "f2_premature_listening"
			corrLabel = "false_final"
		case rec.FirstWordClipped:
			safetyViol = "f2_first_word_clipped"
			corrLabel = "error"
		case rec.StuckCapture:
			safetyViol = "f2_stuck_capture"
			corrLabel = "failed"
		case rec.CueInducedSubmission:
			safetyViol = "f2_cue_induced_submission"
			corrLabel = "false_final"
		}
		if safetyViol != "" {
			failureIDs = append(failureIDs, tid)
		}

		var latPtr *float64
		latBasis := replay.LatencyBasisUnavailable
		disp := "unavailable"
		if ms, ok := rec.Trace.TapToReadyMS(); ok && ms >= 0 {
			latPtr = replay.Float64Ptr(ms)
			latBasis = replay.LatencyBasisMeasuredWebAudio
			disp = "completed"
		}
		if safetyViol != "" {
			disp = "failed"
		}

		row := replay.TrialRow{
			RunID:           bundle.RunID,
			ExperimentID:    "F2",
			ClipID:          tid,
			SourceCluster:   cluster,
			TrialID:         tid,
			Arm:             "F2",
			Order:           i + 1,
			Category:        string(rec.Trace.Category),
			InputProvenance: "consented-browser-trace",
			BackendMode:     "browser-timing-import",
			ClockMode:       replay.ClockModePacedRealtime,
			CodeRevision:    bundle.CodeRevision,
			ModelID:         bundle.ModelID,
			VoiceHash:       bundle.VoiceHash,
			ClientClockNS: replay.ClientClockNS{
				TapNS:         rec.Trace.UserGestureNS,
				UsableFrameNS: rec.Trace.FirstVerifiedFrameNS,
			},
			EventSequence:    []string{"user_gesture", "f2_" + string(rec.Trace.Category)},
			FinalDisposition: disp,
			CorrectnessLabel: corrLabel,
			LatencyMS:        latPtr,
			LatencyBasis:     latBasis,
			SafetyViolation:  safetyViol,
		}
		if err := replay.ValidateRedacted(row); err != nil {
			return F2BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: f2 row %q failed ValidateRedacted: %w", tid, err)
		}
		rows = append(rows, row)
	}

	catMetrics := f2.SummarizeByCategory(rawTraces)
	coldP50 := replay.EmpiricalQuantile(coldReady, 0.50)
	coldP95 := replay.EmpiricalQuantile(coldReady, 0.95)
	warmP50 := replay.EmpiricalQuantile(warmReady, 0.50)
	warmP95 := replay.EmpiricalQuantile(warmReady, 0.95)
	fbP50 := replay.EmpiricalQuantile(fbVals, 0.50)
	fbP95 := replay.EmpiricalQuantile(fbVals, 0.95)
	confP50 := replay.EmpiricalQuantile(confVals, 0.50)
	confP95 := replay.EmpiricalQuantile(confVals, 0.95)

	safetyPassed := prematureCnt == 0 && clippedCnt == 0 && stuckCnt == 0 && cueSubCnt == 0
	countsMet := coldCount >= F2RequiredColdStarts && warmCount >= F2RequiredWarmStarts &&
		len(coldReady) >= F2RequiredColdStarts && len(warmReady) >= F2RequiredWarmStarts &&
		len(fbVals) >= F2RequiredColdStarts+F2RequiredWarmStarts &&
		len(confVals) >= F2RequiredColdStarts+F2RequiredWarmStarts
	latencyOK := countsMet &&
		fbP95 <= F2MaxTapToFeedbackP95MS &&
		confP95 <= F2MaxConfirmedToReadyP95MS &&
		warmP95 < F2MaxWarmTapToReadyP95MS

	var reasons []string
	var pending []string
	decision := replay.DecisionInconclusive
	passed := false

	if !safetyPassed {
		decision = replay.DecisionRetire
		reasons = append(reasons, fmt.Sprintf("F2 browser safety violation: premature=%d clipped=%d stuck=%d cue_submissions=%d",
			prematureCnt, clippedCnt, stuckCnt, cueSubCnt))
	} else if !countsMet {
		decision = replay.DecisionInconclusive
		if coldCount < F2RequiredColdStarts || len(coldReady) < F2RequiredColdStarts {
			msg := fmt.Sprintf("F2 browser cold starts incomplete: %d/%d measured", len(coldReady), F2RequiredColdStarts)
			pending = append(pending, msg)
			reasons = append(reasons, msg)
		}
		if warmCount < F2RequiredWarmStarts || len(warmReady) < F2RequiredWarmStarts {
			msg := fmt.Sprintf("F2 browser warm starts incomplete: %d/%d measured", len(warmReady), F2RequiredWarmStarts)
			pending = append(pending, msg)
			reasons = append(reasons, msg)
		}
		if len(fbVals) < F2RequiredColdStarts+F2RequiredWarmStarts {
			msg := fmt.Sprintf("F2 tap-to-visual-feedback milestones incomplete: %d/%d", len(fbVals), F2RequiredColdStarts+F2RequiredWarmStarts)
			pending = append(pending, msg)
			reasons = append(reasons, msg)
		}
		if len(confVals) < F2RequiredColdStarts+F2RequiredWarmStarts {
			msg := fmt.Sprintf("F2 confirmed-input-to-ready-cue milestones incomplete: %d/%d", len(confVals), F2RequiredColdStarts+F2RequiredWarmStarts)
			pending = append(pending, msg)
			reasons = append(reasons, msg)
		}
	} else if !latencyOK {
		decision = replay.DecisionRetire
		reasons = append(reasons, fmt.Sprintf("F2 latency targets missed (feedback_p95=%.1f ms <=100, confirmed_to_ready_p95=%.1f ms <=100, warm_tap_to_ready_p95=%.1f ms <300); retain truthful readiness cue",
			fbP95, confP95, warmP95))
	} else {
		decision = replay.DecisionAdvance
		passed = true
		reasons = append(reasons, fmt.Sprintf("F2 browser gate passed: %d cold / %d warm consented starts, zero safety violations, feedback_p95=%.1f ms, confirmed_to_ready_p95=%.1f ms, warm_tap_to_ready_p95=%.1f ms",
			coldCount, warmCount, fbP95, confP95, warmP95))
	}

	rep := F2BrowserGateReport{
		Decision:                      decision,
		Passed:                        passed,
		RequiredColdStarts:            F2RequiredColdStarts,
		ObservedColdStarts:            coldCount,
		RequiredWarmStarts:            F2RequiredWarmStarts,
		ObservedWarmStarts:            warmCount,
		TotalTraces:                   len(bundle.Traces),
		PrematureListeningCount:       prematureCnt,
		FirstWordClippedCount:         clippedCnt,
		StuckCaptureCount:             stuckCnt,
		CueInducedSubmissionCount:     cueSubCnt,
		ColdTapToReadyP50MS:           coldP50,
		ColdTapToReadyP95MS:           coldP95,
		WarmTapToReadyP50MS:           warmP50,
		WarmTapToReadyP95MS:           warmP95,
		TapToVisualFeedbackP50MS:      fbP50,
		TapToVisualFeedbackP95MS:      fbP95,
		ConfirmedInputToReadyCueP50MS: confP50,
		ConfirmedInputToReadyCueP95MS: confP95,
		RouteCounts:                   routeCounts,
		OnsetWordClassCounts:          wordClassCounts,
		CategoryMetrics:               catMetrics,
		SafetyPassed:                  safetyPassed,
		SampleCountsMet:               countsMet,
		LatencyTargetsMet:             latencyOK,
		Reasons:                       reasons,
	}
	return rep, rows, failureIDs, pending, nil
}

func evaluateAda07BrowserBundle(bundle Ada07BrowserTraceBundle) (Ada07BrowserGateReport, []replay.TrialRow, []string, []string, error) {
	if len(bundle.Turns) == 0 {
		return Ada07BrowserGateReport{}, nil, nil, nil, errors.New("browser-import: ada07 bundle contains zero turns")
	}
	if err := validateOpaqueSlug("run_id", bundle.RunID); err != nil {
		return Ada07BrowserGateReport{}, nil, nil, nil, err
	}

	rows := make([]replay.TrialRow, 0, len(bundle.Turns))
	var webOnsets, acousticOnsets []float64
	seenTurnIDs := make(map[string]bool, len(bundle.Turns))
	resumedCorrCnt, memFollowCnt, failedCnt, safetyCnt := 0, 0, 0, 0
	totalDropped, totalGaps, d3IsolatedTurns := 0, 0, 0
	var failureIDs []string

	for i, rec := range bundle.Turns {
		tel := rec.Telemetry
		turnID := strings.TrimSpace(tel.TurnID)
		if turnID == "" {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn[%d] missing telemetry.turn_id", i)
		}
		if seenTurnIDs[turnID] {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: duplicate ada07 turn_id %q", turnID)
		}
		seenTurnIDs[turnID] = true
		if !tel.Consented {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q is not consented", turnID)
		}

		// Enforce locked controls before calling ValidateAndExportJSON (which normalizes them).
		if tel.A3EndpointMS != 0 && tel.A3EndpointMS != features.FixedA3EndpointMS {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q violates fixed A3 endpoint invariant (%d != %d ms)", turnID, tel.A3EndpointMS, features.FixedA3EndpointMS)
		}
		if tel.E4LearningEnabled {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q violates locked E4 learning-off invariant", turnID)
		}
		for _, feat := range tel.ActiveFeatures {
			u := strings.ToUpper(strings.TrimSpace(feat))
			if u == "A3" || u == "A3_ADAPTIVE" || u == "E4" || u == "E4_LEARNING" || u == "D3" {
				return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q has forbidden/unisolated feature %q in foundation active_features", turnID, feat)
			}
		}

		// Validate monotonic order and redaction via ada-conversation/browser's authoritative exporter.
		if _, err := tel.ValidateAndExportJSON(); err != nil {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q telemetry validation failed: %w", turnID, err)
		}

		// Reject any non-nil timestamp mapped to 0 (missing timestamps MUST remain nil).
		if err := validateBrowserTurnPositiveTimestamps(rec); err != nil {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q: %w", turnID, err)
		}
		if err := validateF2TracePositiveTimestamps(convertAdaConvF2Trace(tel.F2Trace)); err != nil {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q f2_trace: %w", turnID, err)
		}

		// Direct acoustic measurements must be explicitly consented and labeled separately.
		if rec.PhysicalSpeakerOnsetNS != nil && !rec.DirectAcousticLoopbackConsented {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q includes physical_speaker_onset_ns without direct_acoustic_loopback_consented=true", turnID)
		}
		if rec.PhysicalSpeakerOnsetNS != nil && rec.AnnotatedSpeechEndNS != nil {
			if ms, ok := replay.SameClockDeltaMS(rec.AnnotatedSpeechEndNS, rec.PhysicalSpeakerOnsetNS); ok && ms >= 0 {
				acousticOnsets = append(acousticOnsets, ms)
			} else {
				return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q physical_speaker_onset_ns precedes annotated_speech_end_ns", turnID)
			}
		}

		kind := strings.ToLower(strings.TrimSpace(rec.TurnKind))
		if kind == "" {
			kind = "normal"
		}
		switch kind {
		case "normal":
		case "resumed_correction":
			resumedCorrCnt++
		case "memory_follow_up":
			memFollowCnt++
		default:
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 turn %q invalid turn_kind %q", turnID, rec.TurnKind)
		}

		if tel.D3Isolated != nil && tel.D3Isolated.Enabled {
			d3IsolatedTurns++
		}
		totalDropped += tel.DroppedFrames
		totalGaps += tel.AudioGaps

		arm := string(tel.Arm)
		if strings.TrimSpace(arm) == "" {
			arm = "S0"
		}
		cluster := strings.TrimSpace(rec.SourceCluster)
		if cluster == "" {
			cluster = turnID
		}
		corrLabel := strings.TrimSpace(rec.CorrectnessLabel)
		if corrLabel == "" {
			corrLabel = "correct"
		}
		safetyViol := strings.TrimSpace(rec.SafetyViolation)
		if kind == "resumed_correction" && tel.PreviewRevoked == 0 && tel.RevokeSentNS == nil && tel.SpeculationEnabled {
			if safetyViol == "" {
				safetyViol = "resumed_correction_missing_revoke"
			}
		}
		if safetyViol != "" {
			safetyCnt++
			failureIDs = append(failureIDs, turnID)
		}
		switch corrLabel {
		case "failed", "timeout", "false_final", "stale_answer", "missed_fact", "filler_only", "error":
			failedCnt++
			if !slices.Contains(failureIDs, turnID) {
				failureIDs = append(failureIDs, turnID)
			}
		}

		var latPtr *float64
		var proxyPtr *float64
		latBasis := replay.LatencyBasisUnavailable
		if rec.AnnotatedSpeechEndNS != nil && tel.DetectedOnsetNS != nil {
			if ms, ok := replay.SameClockDeltaMS(rec.AnnotatedSpeechEndNS, tel.DetectedOnsetNS); ok {
				if ms < 0 {
					// Speech appeared before final intended speech end -> false final, never a latency win.
					corrLabel = "false_final"
					if safetyViol == "" {
						safetyViol = "premature_speech_before_annotated_end"
						safetyCnt++
					}
					if !slices.Contains(failureIDs, turnID) {
						failureIDs = append(failureIDs, turnID)
					}
					failedCnt++
				} else {
					latPtr = replay.Float64Ptr(ms)
					latBasis = replay.LatencyBasisMeasuredWebAudio
					webOnsets = append(webOnsets, ms)
				}
			}
		} else if rec.AnnotatedSpeechEndNS != nil && tel.FirstClauseNS != nil {
			if ms, ok := replay.SameClockDeltaMS(rec.AnnotatedSpeechEndNS, tel.FirstClauseNS); ok {
				if ms < 0 {
					corrLabel = "false_final"
					if safetyViol == "" {
						safetyViol = "premature_clause_before_annotated_end"
						safetyCnt++
					}
					if !slices.Contains(failureIDs, turnID) {
						failureIDs = append(failureIDs, turnID)
					}
					failedCnt++
				} else {
					proxyPtr = replay.Float64Ptr(ms)
					latBasis = replay.LatencyBasisPhraseProxyOnly
				}
			}
		}

		disp := "completed"
		if safetyViol != "" || corrLabel == "failed" || corrLabel == "timeout" {
			disp = "failed"
		}

		evSeq := []string{"browser_turn_" + kind}
		if tel.SpeculationEnabled {
			evSeq = append(evSeq, "speculation_enabled")
		}
		if tel.PreviewRevoked > 0 || tel.RevokeSentNS != nil {
			evSeq = append(evSeq, "preview_revoked")
		}
		if tel.AckNS != nil {
			evSeq = append(evSeq, "playback_ack")
		}

		row := replay.TrialRow{
			RunID:           bundle.RunID,
			ExperimentID:    "07",
			ClipID:          turnID,
			SourceCluster:   cluster,
			TrialID:         turnID,
			Arm:             arm,
			Order:           i + 1,
			Category:        kind,
			InputProvenance: "consented-browser-turn",
			BackendMode:     "browser-timing-import",
			ClockMode:       replay.ClockModePacedRealtime,
			CodeRevision:    bundle.CodeRevision,
			ModelID:         bundle.ModelID,
			VoiceHash:       bundle.VoiceHash,
			ClientClockNS: replay.ClientClockNS{
				TapNS:                tel.TapNS,
				UsableFrameNS:        tel.UsableFrameNS,
				SpeculativeTriggerNS: tel.SpeculativeTriggerNS,
				ResumeNS:             tel.ResumeNS,
				RevokeNS:             tel.RevokeSentNS,
				FinalSendNS:          tel.FinalSendNS,
				AnnotatedSpeechEndNS: rec.AnnotatedSpeechEndNS,
				FirstHeardNS:         tel.FirstHeardNS,
				FirstTextNS:          tel.FirstTextNS,
				FirstClauseNS:        tel.FirstClauseNS,
				AudioReceiptNS:       tel.AudioReceiptNS,
				ScheduledStartNS:     tel.ScheduledStartNS,
				DetectedWebAudioNS:   tel.DetectedOnsetNS,
				PlaybackEndNS:        tel.PlaybackEndNS,
				AckNS:                tel.AckNS,
			},
			EventSequence:      evSeq,
			FinalDisposition:   disp,
			InputBytes:         int64(tel.InputWAVBytes),
			GapCount:           tel.AudioGaps,
			CorrectnessLabel:   corrLabel,
			LatencyMS:          latPtr,
			PhraseOnsetProxyMS: proxyPtr,
			LatencyBasis:       latBasis,
			SafetyViolation:    safetyViol,
			PreviewAttempted:   tel.PreviewAttempts > 0,
			PreviewRevoked:     tel.PreviewRevoked > 0,
		}
		if err := replay.ValidateRedacted(row); err != nil {
			return Ada07BrowserGateReport{}, nil, nil, nil, fmt.Errorf("browser-import: ada07 row %q failed ValidateRedacted: %w", turnID, err)
		}
		rows = append(rows, row)
	}

	var webP50, webP95, acousticP50 *float64
	if len(webOnsets) > 0 {
		webP50 = replay.Float64Ptr(replay.EmpiricalQuantile(webOnsets, 0.50))
		webP95 = replay.Float64Ptr(replay.EmpiricalQuantile(webOnsets, 0.95))
	}
	acousticLabel := "unmeasured (no consented synchronized external acoustic loopback)"
	if len(acousticOnsets) > 0 {
		acousticP50 = replay.Float64Ptr(replay.EmpiricalQuantile(acousticOnsets, 0.50))
		acousticLabel = "consented_synchronized_external_loopback_labeled_separately"
	}

	var reasons []string
	var pending []string
	decision := replay.DecisionInconclusive
	passed := false

	switch {
	case safetyCnt > 0 || failedCnt > 0:
		decision = replay.DecisionRetire
		reasons = append(reasons, fmt.Sprintf("Ada 07 browser check failed: safety_violations=%d failed_turns=%d", safetyCnt, failedCnt))
	case len(bundle.Turns) < Ada07RequiredBrowserTurns || resumedCorrCnt < 1 || memFollowCnt < 1:
		decision = replay.DecisionInconclusive
		if len(bundle.Turns) < Ada07RequiredBrowserTurns {
			msg := fmt.Sprintf("Ada 07 browser check requires >=%d consented live turns (have %d)", Ada07RequiredBrowserTurns, len(bundle.Turns))
			pending = append(pending, msg)
			reasons = append(reasons, msg)
		}
		if resumedCorrCnt < 1 {
			msg := "Ada 07 browser check missing required resumed_correction turn"
			pending = append(pending, msg)
			reasons = append(reasons, msg)
		}
		if memFollowCnt < 1 {
			msg := "Ada 07 browser check missing required memory_follow_up turn"
			pending = append(pending, msg)
			reasons = append(reasons, msg)
		}
	default:
		decision = replay.DecisionAdvance
		passed = true
		reasons = append(reasons, fmt.Sprintf("Ada 07 10-turn browser check passed: %d consented turns (resumed_correction=%d, memory_follow_up=%d), zero safety violations, A3=560ms locked, E4=off",
			len(bundle.Turns), resumedCorrCnt, memFollowCnt))
	}

	rep := Ada07BrowserGateReport{
		Decision:                    decision,
		Passed:                      passed,
		RequiredTurns:               Ada07RequiredBrowserTurns,
		ObservedTurns:               len(bundle.Turns),
		ResumedCorrectionTurns:      resumedCorrCnt,
		MemoryFollowUpTurns:         memFollowCnt,
		FailedTurns:                 failedCnt,
		SafetyViolationCount:        safetyCnt,
		TotalDroppedFrames:          totalDropped,
		TotalAudioGaps:              totalGaps,
		MeasuredWebAudioTurns:       len(webOnsets),
		WebAudioOnsetP50MS:          webP50,
		WebAudioOnsetExploratoryP95: webP95,
		DirectAcousticMeasuredTurns: len(acousticOnsets),
		DirectAcousticP50MS:         acousticP50,
		DirectAcousticLabel:         acousticLabel,
		A3EndpointMSVerified:        features.FixedA3EndpointMS,
		E4LearningDisabledVerified:  true,
		D3IsolatedObservedTurns:     d3IsolatedTurns,
		Reasons:                     reasons,
	}
	return rep, rows, failureIDs, pending, nil
}

// RenderBrowserImportMarkdown renders the redacted Markdown summary report for browser-import.
func RenderBrowserImportMarkdown(sum BrowserImportSummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Browser Timing Trace Import Report (%s)\n\n", sum.RunID)
	fmt.Fprintf(&b, "- **Import kind:** `%s`\n", sum.ImportKind)
	fmt.Fprintf(&b, "- **Overall decision:** `%s`\n\n", sum.Decision)

	if f := sum.F2Browser; f != nil {
		b.WriteString("## F2 Real-Browser Startup Check (10 Cold / 20 Warm)\n\n")
		fmt.Fprintf(&b, "- **Decision:** `%s` (passed=`%t`)\n", f.Decision, f.Passed)
		fmt.Fprintf(&b, "- **Cold starts:** %d / %d (tap-to-ready p50=`%.1f ms`, p95*=`%.1f ms`)\n",
			f.ObservedColdStarts, f.RequiredColdStarts, f.ColdTapToReadyP50MS, f.ColdTapToReadyP95MS)
		fmt.Fprintf(&b, "- **Warm starts:** %d / %d (tap-to-ready p50=`%.1f ms`, p95*=`%.1f ms`, target `< 300.0 ms`)\n",
			f.ObservedWarmStarts, f.RequiredWarmStarts, f.WarmTapToReadyP50MS, f.WarmTapToReadyP95MS)
		fmt.Fprintf(&b, "- **Tap-to-visual-feedback:** p50=`%.1f ms`, p95*=`%.1f ms` (target `<= 100.0 ms`)\n",
			f.TapToVisualFeedbackP50MS, f.TapToVisualFeedbackP95MS)
		fmt.Fprintf(&b, "- **Confirmed-input-to-ready-cue:** p50=`%.1f ms`, p95*=`%.1f ms` (target `<= 100.0 ms`)\n",
			f.ConfirmedInputToReadyCueP50MS, f.ConfirmedInputToReadyCueP95MS)
		fmt.Fprintf(&b, "- **Safety counts:** premature_listening=`%d`, first_word_clipped=`%d`, stuck_capture=`%d`, cue_induced_submissions=`%d`\n\n",
			f.PrematureListeningCount, f.FirstWordClippedCount, f.StuckCaptureCount, f.CueInducedSubmissionCount)
	}

	if a := sum.Ada07Browser; a != nil {
		b.WriteString("## Ada 07 10-Turn Browser Check\n\n")
		fmt.Fprintf(&b, "- **Decision:** `%s` (passed=`%t`)\n", a.Decision, a.Passed)
		fmt.Fprintf(&b, "- **Consented turns:** %d / %d (resumed_correction=`%d`, memory_follow_up=`%d`)\n",
			a.ObservedTurns, a.RequiredTurns, a.ResumedCorrectionTurns, a.MemoryFollowUpTurns)
		fmt.Fprintf(&b, "- **Safety / reliability:** safety_violations=`%d`, failed_turns=`%d`, dropped_frames=`%d`, audio_gaps=`%d`\n",
			a.SafetyViolationCount, a.FailedTurns, a.TotalDroppedFrames, a.TotalAudioGaps)
		fmt.Fprintf(&b, "- **Locked controls:** A3 endpoint=`%d ms`, E4 learning disabled=`%t`, D3 isolated turns=`%d`\n",
			a.A3EndpointMSVerified, a.E4LearningDisabledVerified, a.D3IsolatedObservedTurns)
		if a.WebAudioOnsetP50MS != nil {
			fmt.Fprintf(&b, "- **Web Audio onset (same AudioContext clock):** p50=`%.1f ms`, exploratory p95=`%.1f ms` (%d turns)\n",
				*a.WebAudioOnsetP50MS, *a.WebAudioOnsetExploratoryP95, a.MeasuredWebAudioTurns)
		} else {
			b.WriteString("- **Web Audio onset:** unavailable\n")
		}
		if a.DirectAcousticP50MS != nil {
			fmt.Fprintf(&b, "- **Direct acoustic loopback (%s):** p50=`%.1f ms` (%d turns)\n\n",
				a.DirectAcousticLabel, *a.DirectAcousticP50MS, a.DirectAcousticMeasuredTurns)
		} else {
			fmt.Fprintf(&b, "- **Direct acoustic loopback:** %s\n\n", a.DirectAcousticLabel)
		}
	}

	if len(sum.PendingChecks) > 0 {
		b.WriteString("## Pending Checks\n\n")
		for _, p := range sum.PendingChecks {
			fmt.Fprintf(&b, "- %s\n", p)
		}
		b.WriteString("\n")
	}
	if len(sum.FailureTraceIDs) > 0 {
		b.WriteString("## Failure Trace IDs\n\n")
		fmt.Fprintf(&b, "- %s\n\n", strings.Join(sum.FailureTraceIDs, ", "))
	}
	return b.String()
}

func combineDecisions(f2Rep *F2BrowserGateReport, adaRep *Ada07BrowserGateReport) string {
	var decs []string
	if f2Rep != nil {
		decs = append(decs, f2Rep.Decision)
	}
	if adaRep != nil {
		decs = append(decs, adaRep.Decision)
	}
	for _, d := range decs {
		if d == replay.DecisionRetire {
			return replay.DecisionRetire
		}
	}
	for _, d := range decs {
		if d != replay.DecisionAdvance {
			return replay.DecisionInconclusive
		}
	}
	if len(decs) == 0 {
		return replay.DecisionInconclusive
	}
	return replay.DecisionAdvance
}

func validateF2TracePositiveTimestamps(tr f2.Trace) error {
	fields := []struct {
		name string
		ts   *int64
	}{
		{"user_gesture_ns", tr.UserGestureNS},
		{"tap_feedback_ns", tr.TapFeedbackNS},
		{"audio_context_running_ns", tr.AudioContextRunningNS},
		{"permission_requested_ns", tr.PermissionRequestedNS},
		{"permission_resolved_ns", tr.PermissionResolvedNS},
		{"track_unmuted_ns", tr.TrackUnmutedNS},
		{"input_module_ready_ns", tr.InputModuleReadyNS},
		{"graph_connected_ns", tr.GraphConnectedNS},
		{"first_input_callback_ns", tr.FirstInputCallbackNS},
		{"first_verified_frame_ns", tr.FirstVerifiedFrameNS},
		{"visual_ready_cue_ns", tr.VisualReadyCueNS},
		{"audible_cue_onset_ns", tr.AudibleCueOnsetNS},
		{"first_speech_frame_ns", tr.FirstSpeechFrameNS},
		{"first_captured_phoneme_ns", tr.FirstCapturedPhonemeNS},
	}
	for _, f := range fields {
		if f.ts != nil && *f.ts <= 0 {
			return fmt.Errorf("timestamp %s=%d must be nil when unavailable (never <= 0)", f.name, *f.ts)
		}
	}
	return nil
}

func validateBrowserTurnPositiveTimestamps(rec Ada07BrowserTurnRecord) error {
	tel := rec.Telemetry
	fields := []struct {
		name string
		ts   *int64
	}{
		{"annotated_speech_end_ns", rec.AnnotatedSpeechEndNS},
		{"physical_speaker_onset_ns", rec.PhysicalSpeakerOnsetNS},
		{"tap_ns", tel.TapNS},
		{"usable_frame_ns", tel.UsableFrameNS},
		{"speculative_trigger_ns", tel.SpeculativeTriggerNS},
		{"resume_ns", tel.ResumeNS},
		{"revoke_sent_ns", tel.RevokeSentNS},
		{"final_send_ns", tel.FinalSendNS},
		{"first_heard_ns", tel.FirstHeardNS},
		{"first_text_ns", tel.FirstTextNS},
		{"first_clause_ns", tel.FirstClauseNS},
		{"audio_receipt_ns", tel.AudioReceiptNS},
		{"scheduled_start_ns", tel.ScheduledStartNS},
		{"detected_onset_ns", tel.DetectedOnsetNS},
		{"playback_end_ns", tel.PlaybackEndNS},
		{"ack_ns", tel.AckNS},
	}
	for _, f := range fields {
		if f.ts != nil && *f.ts <= 0 {
			return fmt.Errorf("timestamp %s=%d must be nil when unavailable (never <= 0)", f.name, *f.ts)
		}
	}
	return nil
}

func convertAdaConvF2Trace(src interface{}) f2.Trace {
	raw, _ := json.Marshal(src)
	var dst f2.Trace
	_ = json.Unmarshal(raw, &dst)
	return dst
}

func fallbackOrDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}
