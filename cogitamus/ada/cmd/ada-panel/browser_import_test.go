package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	adabrowser "github.com/WillBeebe/ada-conversation/browser"
	adacap "github.com/WillBeebe/ada-conversation/capture"
	adaf2 "github.com/WillBeebe/ada-conversation/f2"
	"github.com/WillBeebe/ada-conversation/features"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/f2"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func makeF2Record(id string, cat f2.StartupCategory, baseNS, feedbackDelayMS, verifyDelayMS, readyDelayMS int64) F2BrowserTraceRecord {
	const ms = int64(1_000_000)
	return F2BrowserTraceRecord{
		TraceID:        id,
		SessionID:      "sess-f2-01",
		SourceCluster:  "cl-" + id,
		Consented:      true,
		RouteKind:      "wired_mic",
		OnsetWordClass: "plosive",
		Trace: f2.Trace{
			Category:             cat,
			Mode:                 f2.ModeF2,
			Processor:            f2.ProcessorAudioWorklet,
			SampleRate:           48000,
			Epoch:                1,
			TurnID:               1,
			UserGestureNS:        f2.Timestamp(baseNS),
			TapFeedbackNS:        f2.Timestamp(baseNS + feedbackDelayMS*ms),
			FirstInputCallbackNS: f2.Timestamp(baseNS + (verifyDelayMS-10)*ms),
			FirstVerifiedFrameNS: f2.Timestamp(baseNS + verifyDelayMS*ms),
			VisualReadyCueNS:     f2.Timestamp(baseNS + (verifyDelayMS+readyDelayMS)*ms),
		},
	}
}

func makePassingF2Bundle(coldCount, warmCount int, warmVerifyMS int64) F2BrowserTraceBundle {
	traces := make([]F2BrowserTraceRecord, 0, coldCount+warmCount)
	base := int64(5_000_000_000)
	for i := 0; i < coldCount; i++ {
		cat := f2.StartupAlreadyGranted
		if i < 3 {
			cat = f2.StartupFirstPermission
		}
		traces = append(traces, makeF2Record(fmt.Sprintf("f2-cold-%02d", i+1), cat, base+int64(i)*1_000_000_000, 15, 220, 20))
	}
	for i := 0; i < warmCount; i++ {
		traces = append(traces, makeF2Record(fmt.Sprintf("f2-warm-%02d", i+1), f2.StartupWarmRepeat, base+int64(coldCount+i)*1_000_000_000, 12, warmVerifyMS, 18))
	}
	return F2BrowserTraceBundle{
		SchemaVersion: F2BrowserTraceSchemaVersion,
		RunID:         "f2-browser-001",
		CodeRevision:  "revtest01",
		ModelID:       "qwen3-1.7b",
		VoiceHash:     "voice-v1",
		Traces:        traces,
	}
}

func makeAda07TurnRecord(idx int, kind string, baseNS int64, onsetOffsetMS int64) Ada07BrowserTurnRecord {
	const ms = int64(1_000_000)
	speechEnd := baseNS + 1200*ms
	tel := adabrowser.RedactedTelemetry{
		SchemaVersion:      "ada-browser-telemetry/v1",
		ProtocolVersion:    adabrowser.ProtocolVersion,
		SessionID:          "sess-ada07-01",
		TurnID:             fmt.Sprintf("turn-%02d", idx),
		Epoch:              1,
		Arm:                adacap.ArmP300,
		CaptureMode:        adacap.CaptureModeWorklet,
		SpeculationEnabled: true,
		Consented:          true,
		A3EndpointMS:       features.FixedA3EndpointMS,
		E4LearningEnabled:  false,
		F2Trace: adaf2.Trace{
			Category:             adaf2.StartupWarmRepeat,
			Mode:                 adaf2.ModeF2,
			Processor:            adaf2.ProcessorAudioWorklet,
			SampleRate:           48000,
			Epoch:                1,
			TurnID:               uint64(idx),
			UserGestureNS:        adaf2.Timestamp(baseNS),
			TapFeedbackNS:        adaf2.Timestamp(baseNS + 10*ms),
			FirstInputCallbackNS: adaf2.Timestamp(baseNS + 70*ms),
			FirstVerifiedFrameNS: adaf2.Timestamp(baseNS + 80*ms),
			VisualReadyCueNS:     adaf2.Timestamp(baseNS + 95*ms),
		},
		TapNS:           replay.Int64Ptr(baseNS),
		UsableFrameNS:   replay.Int64Ptr(baseNS + 80*ms),
		FinalSendNS:     replay.Int64Ptr(speechEnd + 560*ms),
		FirstHeardNS:    replay.Int64Ptr(speechEnd + 610*ms),
		FirstClauseNS:   replay.Int64Ptr(speechEnd + 680*ms),
		DetectedOnsetNS: replay.Int64Ptr(speechEnd + onsetOffsetMS*ms),
		PlaybackEndNS:   replay.Int64Ptr(speechEnd + (onsetOffsetMS+400)*ms),
		AckNS:           replay.Int64Ptr(speechEnd + (onsetOffsetMS+420)*ms),
		PreviewAttempts: 1,
		InputWAVBytes:   32044,
	}
	if kind == "resumed_correction" {
		tel.SpeculativeTriggerNS = replay.Int64Ptr(baseNS + 600*ms)
		tel.ResumeNS = replay.Int64Ptr(baseNS + 720*ms)
		tel.RevokeSentNS = replay.Int64Ptr(baseNS + 725*ms)
		tel.PreviewRevoked = 1
	}
	return Ada07BrowserTurnRecord{
		TurnKind:             kind,
		SourceCluster:        fmt.Sprintf("ada07-turn-cl-%02d", idx),
		AnnotatedSpeechEndNS: replay.Int64Ptr(speechEnd),
		CorrectnessLabel:     "correct",
		Telemetry:            tel,
	}
}

func makePassingAda07Bundle(turnCount int) Ada07BrowserTraceBundle {
	turns := make([]Ada07BrowserTurnRecord, 0, turnCount)
	for i := 1; i <= turnCount; i++ {
		kind := "normal"
		if i == 4 {
			kind = "resumed_correction"
		} else if i == 5 {
			kind = "memory_follow_up"
		}
		turns = append(turns, makeAda07TurnRecord(i, kind, int64(i)*10_000_000_000, 740))
	}
	return Ada07BrowserTraceBundle{
		SchemaVersion: Ada07BrowserTraceSchemaVersion,
		RunID:         "ada07-browser-001",
		CodeRevision:  "revtest01",
		ModelID:       "qwen3-1.7b",
		VoiceHash:     "voice-v1",
		Turns:         turns,
	}
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestBrowserImport_F2_10Cold20Warm_GatesAndRedaction(t *testing.T) {
	tmp := t.TempDir()

	// 1. Passing 10 cold + 20 warm -> advance + ValidateRedacted artifact round-trip.
	passPath := filepath.Join(tmp, "f2_pass.json")
	writeJSONFile(t, passPath, makePassingF2Bundle(10, 20, 120))
	outPass := filepath.Join(tmp, "f2_out_pass")
	sum, err := RunBrowserImport(BrowserImportOptions{F2TracesPath: passPath, OutDir: outPass})
	if err != nil {
		t.Fatalf("RunBrowserImport F2 pass: %v", err)
	}
	if sum.Decision != replay.DecisionAdvance || sum.F2Browser == nil || !sum.F2Browser.Passed {
		t.Fatalf("F2 10 cold / 20 warm expected advance, got %+v", sum.F2Browser)
	}
	if sum.F2Browser.ObservedColdStarts != 10 || sum.F2Browser.ObservedWarmStarts != 20 {
		t.Fatalf("unexpected cold/warm counts: %d/%d", sum.F2Browser.ObservedColdStarts, sum.F2Browser.ObservedWarmStarts)
	}
	art, err := replay.ReadArtifactDir(outPass)
	if err != nil {
		t.Fatalf("replay.ReadArtifactDir(f2_out_pass): %v", err)
	}
	if len(art.Rows) != 30 || art.Summary.Decision != replay.DecisionAdvance {
		t.Fatalf("F2 artifact mismatch: rows=%d decision=%s", len(art.Rows), art.Summary.Decision)
	}

	// 2. Incomplete counts (9 cold / 20 warm) -> inconclusive with pending check.
	incPath := filepath.Join(tmp, "f2_inc.json")
	writeJSONFile(t, incPath, makePassingF2Bundle(9, 20, 120))
	sumInc, err := RunBrowserImport(BrowserImportOptions{F2TracesPath: incPath, OutDir: filepath.Join(tmp, "f2_out_inc")})
	if err != nil {
		t.Fatalf("RunBrowserImport F2 inc: %v", err)
	}
	if sumInc.Decision != replay.DecisionInconclusive || len(sumInc.PendingChecks) == 0 {
		t.Fatalf("F2 9 cold must be inconclusive with pending checks, got %s pending=%v", sumInc.Decision, sumInc.PendingChecks)
	}

	// 3. Warm tap-to-ready p95 >= 300ms -> retire (honest hardware delay miss).
	slowPath := filepath.Join(tmp, "f2_slow.json")
	writeJSONFile(t, slowPath, makePassingF2Bundle(10, 20, 320))
	sumSlow, err := RunBrowserImport(BrowserImportOptions{F2TracesPath: slowPath, OutDir: filepath.Join(tmp, "f2_out_slow")})
	if err != nil {
		t.Fatalf("RunBrowserImport F2 slow: %v", err)
	}
	if sumSlow.Decision != replay.DecisionRetire || sumSlow.F2Browser.LatencyTargetsMet {
		t.Fatalf("F2 slow warm p95 expected retire, got %s", sumSlow.Decision)
	}

	// 4. Premature listening detected from timestamps (VisualReadyCueNS < FirstVerifiedFrameNS) -> retire!
	premBundle := makePassingF2Bundle(10, 20, 120)
	premBundle.Traces[0].Trace.VisualReadyCueNS = f2.Timestamp(*premBundle.Traces[0].Trace.FirstVerifiedFrameNS - 5_000_000)
	premPath := filepath.Join(tmp, "f2_prem.json")
	writeJSONFile(t, premPath, premBundle)
	sumPrem, err := RunBrowserImport(BrowserImportOptions{F2TracesPath: premPath, OutDir: filepath.Join(tmp, "f2_out_prem")})
	if err != nil {
		t.Fatalf("RunBrowserImport F2 premature: %v", err)
	}
	if sumPrem.Decision != replay.DecisionRetire || sumPrem.F2Browser.PrematureListeningCount != 1 {
		t.Fatalf("F2 premature listening must retire, got decision=%s premature=%d", sumPrem.Decision, sumPrem.F2Browser.PrematureListeningCount)
	}

	// 5. Reject zero-mapped timestamp (*ts == 0).
	zeroBundle := makePassingF2Bundle(10, 20, 120)
	zeroBundle.Traces[0].Trace.TapFeedbackNS = f2.Timestamp(0)
	zeroPath := filepath.Join(tmp, "f2_zero.json")
	writeJSONFile(t, zeroPath, zeroBundle)
	if _, err := RunBrowserImport(BrowserImportOptions{F2TracesPath: zeroPath, OutDir: filepath.Join(tmp, "f2_out_zero")}); err == nil {
		t.Fatalf("expected rejection for timestamp mapped to 0")
	}

	// 6. Reject forbidden raw transcript / audio_hash / private URL / home path keys!
	for name, payload := range map[string]string{
		"transcript": `{"schema_version":"ada-f2-browser-traces/v1","run_id":"r1","transcript":"secret speech","traces":[]}`,
		"audio_hash": `{"schema_version":"ada-f2-browser-traces/v1","run_id":"r1","audio_hash":"abc123","traces":[]}`,
		"private_ip": `{"schema_version":"ada-f2-browser-traces/v1","run_id":"r1","code_revision":"100.64.0.9","traces":[]}`,
		"home_path":  `{"schema_version":"ada-f2-browser-traces/v1","run_id":"r1","code_revision":"/home/operator/x","traces":[]}`,
	} {
		leakPath := filepath.Join(tmp, "f2_leak_"+name+".json")
		_ = os.WriteFile(leakPath, []byte(payload), 0o644)
		if _, err := RunBrowserImport(BrowserImportOptions{F2TracesPath: leakPath, OutDir: filepath.Join(tmp, "f2_out_leak_"+name)}); err == nil {
			t.Fatalf("expected redaction rejection for %s payload", name)
		}
	}

	// 7. Ingest raw JSONL stream of ada-conversation/browser RedactedTelemetry records!
	var jsonl bytes.Buffer
	const ms = int64(1_000_000)
	for i := 0; i < 30; i++ {
		cat := adaf2.StartupWarmRepeat
		verifyMS := int64(110)
		if i < 10 {
			cat = adaf2.StartupAlreadyGranted
			verifyMS = 210
		}
		base := int64(2_000_000_000) + int64(i)*1_000_000_000
		tel := adabrowser.RedactedTelemetry{
			SchemaVersion:     "ada-browser-telemetry/v1",
			ProtocolVersion:   adabrowser.ProtocolVersion,
			SessionID:         "sess-jsonl-f2",
			TurnID:            fmt.Sprintf("turn-f2-%02d", i+1),
			Arm:               adacap.ArmS0,
			CaptureMode:       adacap.CaptureModeWorklet,
			Consented:         true,
			A3EndpointMS:      features.FixedA3EndpointMS,
			E4LearningEnabled: false,
			F2Trace: adaf2.Trace{
				Category:             cat,
				Mode:                 adaf2.ModeF2,
				Processor:            adaf2.ProcessorAudioWorklet,
				SampleRate:           48000,
				Epoch:                1,
				TurnID:               uint64(i + 1),
				UserGestureNS:        adaf2.Timestamp(base),
				TapFeedbackNS:        adaf2.Timestamp(base + 10*ms),
				FirstInputCallbackNS: adaf2.Timestamp(base + (verifyMS-10)*ms),
				FirstVerifiedFrameNS: adaf2.Timestamp(base + verifyMS*ms),
				VisualReadyCueNS:     adaf2.Timestamp(base + (verifyMS+15)*ms),
			},
		}
		rawLine, err := tel.ValidateAndExportJSON()
		if err != nil {
			t.Fatalf("ValidateAndExportJSON[%d]: %v", i, err)
		}
		jsonl.Write(rawLine)
		jsonl.WriteByte('\n')
	}
	jsonlPath := filepath.Join(tmp, "f2_stream.jsonl")
	_ = os.WriteFile(jsonlPath, jsonl.Bytes(), 0o644)
	sumJSONL, err := RunBrowserImport(BrowserImportOptions{F2TracesPath: jsonlPath, OutDir: filepath.Join(tmp, "f2_out_jsonl")})
	if err != nil || sumJSONL.Decision != replay.DecisionAdvance {
		t.Fatalf("raw RedactedTelemetry JSONL F2 import expected advance, got %s err=%v", sumJSONL.Decision, err)
	}
}

func TestBrowserImport_Ada07_10Turn_GatesAndRedaction(t *testing.T) {
	tmp := t.TempDir()

	// 1. Passing 10-turn check (with resumed_correction + memory_follow_up + consented acoustic loopback).
	passBundle := makePassingAda07Bundle(10)
	passBundle.Turns[0].DirectAcousticLoopbackConsented = true
	passBundle.Turns[0].PhysicalSpeakerOnsetNS = replay.Int64Ptr(*passBundle.Turns[0].AnnotatedSpeechEndNS + 790_000_000)
	passBundle.Turns[1].Telemetry.D3Isolated = &adabrowser.D3IsolatedTelemetry{Enabled: true, AdmittedBuffers: 1, PromotedBuffers: 1}
	passPath := filepath.Join(tmp, "ada07_pass.json")
	writeJSONFile(t, passPath, passBundle)

	outPass := filepath.Join(tmp, "ada07_out_pass")
	sum, err := RunBrowserImport(BrowserImportOptions{Ada07TracesPath: passPath, OutDir: outPass})
	if err != nil {
		t.Fatalf("RunBrowserImport Ada07 pass: %v", err)
	}
	if sum.Decision != replay.DecisionAdvance || sum.Ada07Browser == nil || !sum.Ada07Browser.Passed {
		t.Fatalf("Ada 07 10-turn expected advance, got %+v", sum.Ada07Browser)
	}
	if sum.Ada07Browser.A3EndpointMSVerified != 560 || !sum.Ada07Browser.E4LearningDisabledVerified {
		t.Fatalf("locked A3/E4 invariants not verified: %+v", sum.Ada07Browser)
	}
	if sum.Ada07Browser.DirectAcousticMeasuredTurns != 1 || sum.Ada07Browser.D3IsolatedObservedTurns != 1 {
		t.Fatalf("expected 1 direct acoustic turn and 1 isolated D3 turn, got %+v", sum.Ada07Browser)
	}
	art, err := replay.ReadArtifactDir(outPass)
	if err != nil {
		t.Fatalf("replay.ReadArtifactDir(ada07_out_pass): %v", err)
	}
	if len(art.Rows) != 10 {
		t.Fatalf("expected 10 validated TrialRows, got %d", len(art.Rows))
	}

	// 2. Unconsented direct acoustic claim rejected!
	unconsBundle := makePassingAda07Bundle(10)
	unconsBundle.Turns[0].DirectAcousticLoopbackConsented = false
	unconsBundle.Turns[0].PhysicalSpeakerOnsetNS = replay.Int64Ptr(*unconsBundle.Turns[0].AnnotatedSpeechEndNS + 790_000_000)
	unconsPath := filepath.Join(tmp, "ada07_uncons_acoustic.json")
	writeJSONFile(t, unconsPath, unconsBundle)
	if _, err := RunBrowserImport(BrowserImportOptions{Ada07TracesPath: unconsPath, OutDir: filepath.Join(tmp, "out_uncons")}); err == nil {
		t.Fatalf("expected rejection for unconsented physical_speaker_onset_ns")
	}

	// 3. Premature speech before annotated speech end -> false_final safety violation (retire, NEVER latency win!).
	falseFinBundle := makePassingAda07Bundle(10)
	falseFinBundle.Turns[2].Telemetry.DetectedOnsetNS = replay.Int64Ptr(*falseFinBundle.Turns[2].AnnotatedSpeechEndNS - 50_000_000)
	falseFinPath := filepath.Join(tmp, "ada07_false_final.json")
	writeJSONFile(t, falseFinPath, falseFinBundle)
	sumFF, err := RunBrowserImport(BrowserImportOptions{Ada07TracesPath: falseFinPath, OutDir: filepath.Join(tmp, "out_ff")})
	if err != nil {
		t.Fatalf("RunBrowserImport false final: %v", err)
	}
	if sumFF.Decision != replay.DecisionRetire || sumFF.Ada07Browser.SafetyViolationCount != 1 {
		t.Fatalf("premature speech before annotated end must retire as false_final, got decision=%s safety=%d", sumFF.Decision, sumFF.Ada07Browser.SafetyViolationCount)
	}

	// 4. < 10 turns -> inconclusive!
	shortPath := filepath.Join(tmp, "ada07_short.json")
	writeJSONFile(t, shortPath, makePassingAda07Bundle(9))
	sumShort, err := RunBrowserImport(BrowserImportOptions{Ada07TracesPath: shortPath, OutDir: filepath.Join(tmp, "out_short")})
	if err != nil || sumShort.Decision != replay.DecisionInconclusive {
		t.Fatalf("9 turns must be inconclusive, got decision=%s err=%v", sumShort.Decision, err)
	}

	// 5. Locked A3 != 560 or E4 == true -> rejected!
	badA3 := makePassingAda07Bundle(10)
	badA3.Turns[0].Telemetry.A3EndpointMS = 400
	badA3Path := filepath.Join(tmp, "ada07_bad_a3.json")
	writeJSONFile(t, badA3Path, badA3)
	if _, err := RunBrowserImport(BrowserImportOptions{Ada07TracesPath: badA3Path, OutDir: filepath.Join(tmp, "out_a3")}); err == nil {
		t.Fatalf("expected rejection when A3EndpointMS != 560")
	}

	badE4 := makePassingAda07Bundle(10)
	badE4.Turns[0].Telemetry.E4LearningEnabled = true
	badE4Path := filepath.Join(tmp, "ada07_bad_e4.json")
	writeJSONFile(t, badE4Path, badE4)
	if _, err := RunBrowserImport(BrowserImportOptions{Ada07TracesPath: badE4Path, OutDir: filepath.Join(tmp, "out_e4")}); err == nil {
		t.Fatalf("expected rejection when E4LearningEnabled == true")
	}

	// 6. Combined CLI smoke test (F2 + Ada 07 together).
	f2Path := filepath.Join(tmp, "f2_comb.json")
	writeJSONFile(t, f2Path, makePassingF2Bundle(10, 20, 120))
	combOut := filepath.Join(tmp, "combined_out")
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"browser-import", "--f2-traces", f2Path, "--ada07-traces", passPath, "--out", combOut}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("CLI browser-import combined exit=%d stderr=%s", code, stderr.String())
	}
	combArt, err := replay.ReadArtifactDir(combOut)
	if err != nil {
		t.Fatalf("replay.ReadArtifactDir(combined_out): %v", err)
	}
	if combArt.Summary.Decision != replay.DecisionAdvance || len(combArt.Rows) != 40 {
		t.Fatalf("combined artifact mismatch: decision=%s rows=%d", combArt.Summary.Decision, len(combArt.Rows))
	}
	mdBytes, _ := os.ReadFile(filepath.Join(combOut, "report.md"))
	if !strings.Contains(string(mdBytes), "F2 Real-Browser Startup Check") || !strings.Contains(string(mdBytes), "Ada 07 10-Turn Browser Check") {
		t.Fatalf("combined report.md missing expected sections")
	}
}
