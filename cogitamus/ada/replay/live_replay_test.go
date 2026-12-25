package replay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	adacap "github.com/WillBeebe/ada-conversation/capture"
	adarelay "github.com/WillBeebe/ada-conversation/relay"
	adaturn "github.com/WillBeebe/ada-conversation/turn"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
)

// offsetServerClock simulates a remote inference host whose monotonic clock is
// offset by +500 seconds from the client's monotonic clock, proving client and
// server clocks are never subtracted across hosts.
type offsetServerClock struct {
	anchor   time.Time
	offsetNS int64
}

func newOffsetServerClock(offsetNS int64) *offsetServerClock {
	return &offsetServerClock{anchor: time.Now(), offsetNS: offsetNS}
}

func (c *offsetServerClock) NowNS() int64 {
	elapsed := time.Since(c.anchor).Nanoseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	return c.offsetNS + elapsed
}

func (c *offsetServerClock) SleepNS(ctx context.Context, ns int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ns <= 0 {
		return nil
	}
	t := time.NewTimer(time.Duration(ns))
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// wavMappedASR is a deterministic test ASRProvider that transcribes canonical
// 16 kHz PCM16 WAV payloads by content digest (or falls back to expected text
// without using req.Hint), exercising real WAV transport in live HTTP replay.
type wavMappedASR struct {
	mu           sync.RWMutex
	byWAVHash    map[string]string
	defaultText  string
	calls        atomic.Int64
	previewDelay time.Duration
	finalDelay   time.Duration
}

func (a *wavMappedASR) ModelID() string { return "wav-mapped-test-asr" }

func (a *wavMappedASR) Recognize(ctx context.Context, req adaturn.ASRRequest) (adaturn.ASRResult, error) {
	a.calls.Add(1)
	delay := a.finalDelay
	if req.IsDraft {
		delay = a.previewDelay
	}
	if delay > 0 {
		t := time.NewTimer(delay)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return adaturn.ASRResult{}, ctx.Err()
		}
	}
	sum := sha256.Sum256(req.WAV)
	key := hex.EncodeToString(sum[:])
	a.mu.RLock()
	txt, ok := a.byWAVHash[key]
	if !ok {
		txt = a.defaultText
	}
	a.mu.RUnlock()
	return adaturn.ASRResult{Transcript: txt, BusyNS: int64(delay)}, nil
}

// writeConsentedClipBundle creates valid canonical 16 kHz mono PCM16 WAV files
// and an independent annotations.json bundle for the given manifest cases, and
// registers the detector-produced final WAV hashes in asrMap so a live test server
// can transcribe the exact audio without synthetic fallback or hints.
func writeConsentedClipBundle(t *testing.T, cases []capture.ManifestCase) (audioDir, annPath string, wavHashText map[string]string) {
	t.Helper()
	audioDir = t.TempDir()
	wavHashText = make(map[string]string, len(cases)*2)

	var anns []SpeechEndAnnotation
	for _, c := range cases {
		// Create deterministic recorded-fixture audio (canonical 16 kHz mono PCM16 WAV)
		// with >=640 ms trailing silence so the real detector endpoints naturally.
		wf, err := buildCaseWaveform(c, adacap.CanonicalSampleRate, "")
		if err != nil {
			t.Fatalf("build fixture audio for %s: %v", c.ID, err)
		}
		wavBytes, err := adacap.EncodeWAVPCM16(wf.Samples, adacap.CanonicalSampleRate)
		if err != nil {
			t.Fatalf("encode canonical wav for %s: %v", c.ID, err)
		}
		if err := os.WriteFile(filepath.Join(audioDir, c.ID+".wav"), wavBytes, 0o644); err != nil {
			t.Fatalf("write wav %s: %v", c.ID, err)
		}

		// Record the exact canonical final/preview WAV hashes emitted by adacap.Detector
		// so our test server ASR maps real WAV payloads to clean utterance text.
		finalText := strings.ReplaceAll(c.Utterance, "[pause]", " ")
		if evs, dErr := runDetectorEvents(wf.Samples, adacap.CanonicalSampleRate, adacap.ArmP300, adacap.CaptureModeWorklet, 0, true); dErr == nil {
			for _, ev := range evs {
				if len(ev.WAV) > 0 {
					h := sha256.Sum256(ev.WAV)
					if ev.Kind == adacap.EventFinal {
						wavHashText[hex.EncodeToString(h[:])] = finalText
					} else if ev.Kind == adacap.EventPreview {
						wavHashText[hex.EncodeToString(h[:])] = wf.spokenPrefixAt(ev.TimeMS)
					}
				}
			}
		}

		anns = append(anns, SpeechEndAnnotation{
			ClipID:               c.ID,
			SourceCluster:        c.SourceCluster,
			Consented:            true,
			AnnotatorID:          "annotator-01",
			Provenance:           "consented-human-recording",
			AnnotatedSpeechEndMS: wf.AnnotatedSpeechEndMS,
		})
	}

	bundle := AnnotationBundle{
		SchemaVersion: AnnotationsSchemaVersion,
		Annotations:   anns,
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		t.Fatalf("marshal annotations: %v", err)
	}
	annPath = filepath.Join(audioDir, "annotations.json")
	if err := os.WriteFile(annPath, raw, 0o644); err != nil {
		t.Fatalf("write annotations.json: %v", err)
	}
	return audioDir, annPath, wavHashText
}

// startLiveAdaConversationStack spins up an authenticated ada-conversation turn.Server
// fronted by ada-conversation's production relay.HTTPRelay and BearerAuthMiddleware.
func startLiveAdaConversationStack(t *testing.T, specEnabled bool, token string, wavMap map[string]string, serverOffsetNS int64) (relayURL string, asr *wavMappedASR, cleanup func()) {
	t.Helper()
	srvClock := newOffsetServerClock(serverOffsetNS)
	asr = &wavMappedASR{
		byWAVHash:    wavMap,
		defaultText:  "What is your name?",
		previewDelay: 5 * time.Millisecond,
		finalDelay:   8 * time.Millisecond,
	}
	llm := adaturn.NewFakeQwen(srvClock)

	cfg := adaturn.DefaultEngineConfig()
	cfg.F2Enabled = false // Allow live HTTP sessions to exercise 202 /preview admission & /revoke over relay.
	cfg.SpeculationEnabled = specEnabled
	cfg.Arm = adacap.ArmP300
	cfg.Clock = srvClock
	cfg.ASR = asr
	cfg.LLM = llm

	eng := adaturn.NewEngine(cfg)
	turnSrv := adaturn.NewServer(eng)
	authBackend := adarelay.BearerAuthMiddleware(token, turnSrv)
	backendHTTP := httptest.NewServer(authBackend)

	relayCfg := adarelay.DefaultConfig(backendHTTP.URL)
	relayCfg.UpstreamBearerToken = token
	relayCfg.ClientBearerToken = token
	httpRelay, err := adarelay.NewHTTPRelay(relayCfg)
	if err != nil {
		backendHTTP.Close()
		t.Fatalf("NewHTTPRelay: %v", err)
	}
	relayHTTP := httptest.NewServer(httpRelay)

	return relayHTTP.URL, asr, func() {
		relayHTTP.Close()
		backendHTTP.Close()
		eng.Close()
	}
}

// fastPacedScheduleFactory produces a deterministic ClockModePacedRealtime schedule
// that runs frames without multi-second wall-clock sleeps while faithfully computing
// absolute targets and optional >40 ms drift injection.
func fastPacedScheduleFactory(baseNS int64, driftTrialPrefix string, driftMS int64, driftSensitivityToo bool) func(trialID string, isSensitivity bool) (*PacedSchedule, error) {
	return func(trialID string, isSensitivity bool) (*PacedSchedule, error) {
		nowNS := baseNS
		frameCalls := 0
		inject := driftMS > 0 && strings.Contains(trialID, driftTrialPrefix) && (!isSensitivity || driftSensitivityToo)
		return NewCustomPacedSchedule(
			ClockModePacedRealtime,
			FrameInterval,
			func() int64 { return nowNS },
			func(_ context.Context, d time.Duration) error {
				frameCalls++
				nowNS += d.Nanoseconds()
				if inject && frameCalls == 3 {
					nowNS += driftMS * int64(time.Millisecond)
				}
				return nil
			},
		)
	}
}

func TestLiveReplay_FailClosedRejections_ZeroSyntheticFallback(t *testing.T) {
	manifestPath := testManifestPath(t)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	var pilotCases []capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.Split == "pilot" && c.Scored {
			pilotCases = append(pilotCases, c)
		}
	}

	audioDir, annPath, wavMap := writeConsentedClipBundle(t, pilotCases)
	const secretToken = "test-live-bearer-token-9f2a"
	relayURL, asr, cleanup := startLiveAdaConversationStack(t, true, secretToken, wavMap, 500_000_000_000)
	defer cleanup()

	t.Setenv("TEST_LIVE_TOKEN", secretToken)

	t.Run("backend_url_without_live_rejected", func(t *testing.T) {
		_, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath: manifestPath,
			Arms:         capture.AllArms,
			Seed:         7107,
			Paced:        true,
			Live:         false,
			BackendURL:   relayURL,
		})
		if err == nil || !strings.Contains(err.Error(), "--live=true") {
			t.Fatalf("expected --backend-url without --live to fail closed, got %v", err)
		}
	})

	t.Run("live_with_paced_false_rejected", func(t *testing.T) {
		_, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           false,
			Live:            true,
			BackendURL:      relayURL,
			TokenEnv:        "TEST_LIVE_TOKEN",
			AudioDir:        audioDir,
			AnnotationsPath: annPath,
		})
		if err == nil || !strings.Contains(err.Error(), "--paced=true") {
			t.Fatalf("expected live with paced=false to fail closed, got %v", err)
		}
	})

	t.Run("live_non_loopback_rejected", func(t *testing.T) {
		_, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      "http://remote-host.example:8090",
			TokenEnv:        "TEST_LIVE_TOKEN",
			AudioDir:        audioDir,
			AnnotationsPath: annPath,
		})
		if err == nil || !strings.Contains(err.Error(), "not loopback") {
			t.Fatalf("expected non-loopback live backend to fail closed, got %v", err)
		}
	})

	t.Run("live_missing_token_env_rejected", func(t *testing.T) {
		_, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      relayURL,
			TokenEnv:        "UNSET_TEST_ADA_TOKEN_XYZ",
			AudioDir:        audioDir,
			AnnotationsPath: annPath,
		})
		if err == nil || !strings.Contains(err.Error(), "Bearer token") {
			t.Fatalf("expected missing bearer token to fail closed, got %v", err)
		}
	})

	t.Run("live_wrong_token_rejected_at_health_before_trials", func(t *testing.T) {
		callsBefore := asr.calls.Load()
		_, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      relayURL,
			BearerToken:     "wrong-token-value",
			AudioDir:        audioDir,
			AnnotationsPath: annPath,
		})
		if err == nil || !strings.Contains(err.Error(), "authentication rejected") {
			t.Fatalf("expected 401/403 health auth rejection, got %v", err)
		}
		if asr.calls.Load() != callsBefore {
			t.Fatalf("expected zero ASR calls on auth failure, got %d", asr.calls.Load()-callsBefore)
		}
	})

	t.Run("live_missing_wav_forbids_synthetic_fallback", func(t *testing.T) {
		partialDir, partialAnn, _ := writeConsentedClipBundle(t, pilotCases)
		if err := os.Remove(filepath.Join(partialDir, "P5.wav")); err != nil {
			t.Fatal(err)
		}
		_, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      relayURL,
			TokenEnv:        "TEST_LIVE_TOKEN",
			AudioDir:        partialDir,
			AnnotationsPath: partialAnn,
		})
		if err == nil || !strings.Contains(err.Error(), "synthetic fallback forbidden") {
			t.Fatalf("expected missing WAV to fail closed without synthetic fallback, got %v", err)
		}
	})

	t.Run("live_corrupt_wav_rejected", func(t *testing.T) {
		badDir, badAnn, _ := writeConsentedClipBundle(t, pilotCases)
		if err := os.WriteFile(filepath.Join(badDir, "P1.wav"), []byte("not-a-wav"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      relayURL,
			TokenEnv:        "TEST_LIVE_TOKEN",
			AudioDir:        badDir,
			AnnotationsPath: badAnn,
		})
		if err == nil || !strings.Contains(err.Error(), "invalid canonical WAV") {
			t.Fatalf("expected corrupt WAV to fail closed, got %v", err)
		}
	})

	t.Run("live_missing_or_invalid_annotations_rejected", func(t *testing.T) {
		// 1. Missing annotations file
		noAnnDir, noAnnPath, _ := writeConsentedClipBundle(t, pilotCases)
		if err := os.Remove(noAnnPath); err != nil {
			t.Fatal(err)
		}
		if _, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath: manifestPath,
			Arms:         capture.AllArms,
			Seed:         7107,
			Paced:        true,
			Live:         true,
			BackendURL:   relayURL,
			TokenEnv:     "TEST_LIVE_TOKEN",
			AudioDir:     noAnnDir,
		}); err == nil {
			t.Fatalf("expected missing annotations.json to fail closed")
		}

		// 2. Unconsented annotation
		unconsDir, unconsAnn, _ := writeConsentedClipBundle(t, pilotCases)
		raw, _ := os.ReadFile(unconsAnn)
		var b AnnotationBundle
		_ = json.Unmarshal(raw, &b)
		b.Annotations[0].Consented = false
		mut, _ := json.Marshal(b)
		_ = os.WriteFile(unconsAnn, mut, 0o644)
		if _, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      relayURL,
			TokenEnv:        "TEST_LIVE_TOKEN",
			AudioDir:        unconsDir,
			AnnotationsPath: unconsAnn,
		}); err == nil || !strings.Contains(err.Error(), "consented") {
			t.Fatalf("expected unconsented annotation to fail closed, got %v", err)
		}

		// 3. VAD-derived annotator rejected
		b.Annotations[0].Consented = true
		b.Annotations[0].AnnotatorID = "vad"
		mut, _ = json.Marshal(b)
		_ = os.WriteFile(unconsAnn, mut, 0o644)
		if _, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      relayURL,
			TokenEnv:        "TEST_LIVE_TOKEN",
			AudioDir:        unconsDir,
			AnnotationsPath: unconsAnn,
		}); err == nil || !strings.Contains(err.Error(), "independent") {
			t.Fatalf("expected vad annotator_id to fail closed, got %v", err)
		}

		// 4. Synthetic provenance rejected
		b.Annotations[0].AnnotatorID = "annotator-01"
		b.Annotations[0].Provenance = ProvenanceSyntheticOffline
		mut, _ = json.Marshal(b)
		_ = os.WriteFile(unconsAnn, mut, 0o644)
		if _, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      relayURL,
			TokenEnv:        "TEST_LIVE_TOKEN",
			AudioDir:        unconsDir,
			AnnotationsPath: unconsAnn,
		}); err == nil || !strings.Contains(err.Error(), "synthetic provenance forbidden") {
			t.Fatalf("expected synthetic provenance to fail closed, got %v", err)
		}
	})

	t.Run("live_server_without_speculation_rejects_speculative_arms", func(t *testing.T) {
		noSpecURL, _, stopNoSpec := startLiveAdaConversationStack(t, false, secretToken, wavMap, 500_000_000_000)
		defer stopNoSpec()
		_, _, err := RunPilotWithOptions(PilotOptions{
			ManifestPath:    manifestPath,
			Arms:            capture.AllArms,
			Seed:            7107,
			Paced:           true,
			Live:            true,
			BackendURL:      noSpecURL,
			TokenEnv:        "TEST_LIVE_TOKEN",
			AudioDir:        audioDir,
			AnnotationsPath: annPath,
		})
		if err == nil || !strings.Contains(err.Error(), "speculation=false") {
			t.Fatalf("expected speculation=false server to fail closed on speculative arms, got %v", err)
		}
	})
}

func TestLiveReplay_EndToEndSeparateClocksAndDriftSensitivityRetention(t *testing.T) {
	manifestPath := testManifestPath(t)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	var pilotCases []capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.Split == "pilot" && c.Scored {
			pilotCases = append(pilotCases, c)
		}
	}

	audioDir, annPath, wavMap := writeConsentedClipBundle(t, pilotCases)
	const secretToken = "live-token-for-e2e-replay-a7c3"
	// Offset server monotonic clock by +500 seconds from client monotonic clock!
	const serverOffsetNS int64 = 500_000_000_000
	const clientBaseNS int64 = 2_000_000_000
	relayURL, asr, cleanup := startLiveAdaConversationStack(t, true, secretToken, wavMap, serverOffsetNS)
	defer cleanup()

	t.Setenv("TEST_LIVE_E2E_TOKEN", secretToken)
	outDir := t.TempDir()

	// Inject 55 ms drift (>40 ms threshold) on clip P1 S0 trial, and ALSO inject drift
	// on sensitivity rerun to verify strictly ONE sensitivity rerun (never infinite/double).
	art, _, err := RunPilotWithOptions(PilotOptions{
		ManifestPath:    manifestPath,
		Arms:            capture.AllArms,
		Seed:            7107,
		Paced:           true,
		Live:            true,
		BackendURL:      relayURL,
		TokenEnv:        "TEST_LIVE_E2E_TOKEN",
		AudioDir:        audioDir,
		AnnotationsPath: annPath,
		OutDir:          outDir,
		BootstrapDraws:  500,
		ScheduleFactory: fastPacedScheduleFactory(clientBaseNS, "P1-S0", 55, true),
	})
	if err != nil {
		t.Fatalf("live RunPilotWithOptions failed: %v", err)
	}

	if asr.calls.Load() == 0 {
		t.Fatalf("expected live HTTP backend ASR calls > 0")
	}
	if art.Manifest.BackendMode != BackendModeLiveHTTP {
		t.Errorf("backend_mode=%q want %q", art.Manifest.BackendMode, BackendModeLiveHTTP)
	}
	if art.Manifest.ClockMode != ClockModePacedRealtime {
		t.Errorf("clock_mode=%q want %q", art.Manifest.ClockMode, ClockModePacedRealtime)
	}
	if art.Manifest.InputProvenance != "consented-human-recording" {
		t.Errorf("input_provenance=%q want consented-human-recording", art.Manifest.InputProvenance)
	}

	// Original 25 rows MUST be retained untouched; P1-S0 original row MUST stay drift_flagged=true.
	if len(art.Rows) != 25 {
		t.Fatalf("expected 25 original pilot rows retained, got %d", len(art.Rows))
	}
	driftedOrigCount := 0
	for _, r := range art.Rows {
		if r.DriftFlagged {
			driftedOrigCount++
			if r.MaxDriftMS <= DriftThresholdMS {
				t.Errorf("drift-flagged row %s has MaxDriftMS=%.1f <= 40", r.TrialID, r.MaxDriftMS)
			}
		}
		// Verify strict clock separation: ClientClockNS stays near 2s base while ServerClockNS
		// reported timestamps are >= 500s offset, and unreported ServerClockNS fields are nil (null)!
		if r.ClientClockNS.TapNS == nil || *r.ClientClockNS.TapNS >= serverOffsetNS {
			t.Errorf("row %s client tap_ns=%v contaminated by server clock", r.TrialID, r.ClientClockNS.TapNS)
		}
		if r.ServerClockNS.ASREndNS != nil && *r.ServerClockNS.ASREndNS < serverOffsetNS {
			t.Errorf("row %s server asr_end_ns=%d contaminated by client clock", r.TrialID, *r.ServerClockNS.ASREndNS)
		}
		// Unreported remote server timestamps MUST be nil (unavailable), NEVER 0!
		if r.ServerClockNS.ArrivalNS != nil || r.ServerClockNS.QueueEnterNS != nil || r.ServerClockNS.ASRStartNS != nil || r.ServerClockNS.SlotReleaseNS != nil {
			t.Errorf("row %s expected unreported server timestamps to be nil, got %+v", r.TrialID, r.ServerClockNS)
		}
		// Unobserved Web Audio playback timestamps MUST remain nil in text-only /ask HTTP replay.
		if r.ClientClockNS.AudioReceiptNS != nil || r.ClientClockNS.ScheduledStartNS != nil || r.ClientClockNS.DetectedWebAudioNS != nil || r.ClientClockNS.PlaybackEndNS != nil {
			t.Errorf("row %s expected unobserved Web Audio timestamps to be nil, got %+v", r.TrialID, r.ClientClockNS)
		}
		if r.LatencyMS != nil {
			t.Errorf("row %s expected text-only HTTP LatencyMS=nil (never scored as measured playback), got %v", r.TrialID, *r.LatencyMS)
		}
		// Separate phrase-onset proxy must stay strictly on client monotonic clock (~500-2000ms), never contaminated by server clock!
		if r.LatencyBasis != LatencyBasisPhraseProxyOnly || r.PhraseOnsetProxyMS == nil || *r.PhraseOnsetProxyMS < 0 || *r.PhraseOnsetProxyMS > 10_000 {
			t.Errorf("row %s invalid client-clock PhraseOnsetProxyMS=%v basis=%q", r.TrialID, r.PhraseOnsetProxyMS, r.LatencyBasis)
		}
		if r.ClientClockNS.FirstRelevantPhraseProxyNS == nil || *r.ClientClockNS.FirstRelevantPhraseProxyNS >= serverOffsetNS {
			t.Errorf("row %s invalid FirstRelevantPhraseProxyNS=%v", r.TrialID, r.ClientClockNS.FirstRelevantPhraseProxyNS)
		}
		if r.Arm != string(capture.ArmS0) && r.FinalDisposition != "unavailable" {
			t.Errorf("row %s without server confirmation header expected FinalDisposition=unavailable, got %q", r.TrialID, r.FinalDisposition)
		}
		if r.PreviewHit {
			t.Errorf("row %s without server-confirmed promotion must keep PreviewHit=false", r.TrialID)
		}
		// Verify JSON serialization emits null for missing server and Web Audio timestamps, never 0.
		rowJSON, _ := json.Marshal(r)
		for _, wantNull := range []string{`"arrival_ns":null`, `"audio_receipt_ns":null`, `"scheduled_start_ns":null`, `"detected_web_audio_ns":null`, `"playback_end_ns":null`, `"latency_ms":null`} {
			if !strings.Contains(string(rowJSON), wantNull) {
				t.Errorf("row %s missing %s in JSON: %s", r.TrialID, wantNull, string(rowJSON))
			}
		}
		if strings.Contains(string(rowJSON), secretToken) || strings.Contains(string(rowJSON), "127.0.0.1") {
			t.Fatalf("row %s leaked secret or loopback IP in JSON!", r.TrialID)
		}
	}
	if driftedOrigCount != 1 {
		t.Errorf("expected exactly 1 drift-flagged original row, got %d", driftedOrigCount)
	}

	// 4. Text-only stream without measured Web Audio playback must remain inconclusive and NEVER lock an arm.
	if art.Summary.Decision != DecisionInconclusive || art.Summary.ChosenArm != "" || art.Summary.Bootstrap != nil {
		t.Errorf("live text-only pilot without measured playback must stay inconclusive without Bootstrap lock: decision=%q arm=%q boot=%+v",
			art.Summary.Decision, art.Summary.ChosenArm, art.Summary.Bootstrap)
	}
	if art.Summary.PhraseOnsetProxyBootstrap == nil {
		t.Errorf("expected separate PhraseOnsetProxyBootstrap populated on live text-only pilot")
	}

	// Verify strictly ONE sensitivity rerun (5 arms for P1) was executed and retained!
	if art.Summary.DriftFlaggedPairs != 1 || art.Summary.SensitivityRerunCount != 1 {
		t.Errorf("expected drift_flagged_pairs=1 sensitivity_rerun_count=1, got pairs=%d reruns=%d",
			art.Summary.DriftFlaggedPairs, art.Summary.SensitivityRerunCount)
	}
	if len(art.SensitivityRows) != 5 {
		t.Fatalf("expected 5 sensitivity rerun rows (1 clip x 5 arms), got %d", len(art.SensitivityRows))
	}

	// Verify disk persistence and round-trip reload of rows.jsonl + sensitivity_rows.jsonl + redaction.
	if _, err := os.Stat(filepath.Join(outDir, "sensitivity_rows.jsonl")); err != nil {
		t.Fatalf("expected sensitivity_rows.jsonl on disk: %v", err)
	}
	reloaded, err := ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(live pilot): %v", err)
	}
	if len(reloaded.Rows) != 25 || len(reloaded.SensitivityRows) != 5 {
		t.Fatalf("reloaded rows=%d sensRows=%d want 25/5", len(reloaded.Rows), len(reloaded.SensitivityRows))
	}
	if strings.Contains(reloaded.ReportMarkdown, secretToken) || strings.Contains(reloaded.ReportMarkdown, "127.0.0.1") {
		t.Fatalf("report.md leaked bearer token or loopback IP!")
	}
	if !strings.Contains(reloaded.ReportMarkdown, "Drift Sensitivity Rerun") {
		t.Errorf("expected report.md to include Drift Sensitivity Rerun section")
	}
}

func TestConfirm_DriftOver40msRetainsOriginal60RowsAndSingleSensitivityRerun(t *testing.T) {
	manifestPath := testManifestPath(t)
	outDir := t.TempDir()

	// Inject 60 ms drift on the very first confirm pair ("confirm-01-") ONLY.
	// Even if sensitivity rerun also drifts, confirm must run strictly ONE sensitivity rerun (2 rows).
	art, _, err := RunConfirmWithOptions(ConfirmOptions{
		ManifestPath:    manifestPath,
		Control:         capture.ArmS0,
		Candidate:       capture.ArmP300,
		Seed:            7108,
		Paced:           true,
		OutDir:          outDir,
		BootstrapDraws:  500,
		ScheduleFactory: fastPacedScheduleFactory(3_000_000_000, "confirm-01-", 60, true),
	})
	if err != nil {
		t.Fatalf("RunConfirmWithOptions(drift) failed: %v", err)
	}

	if len(art.Rows) != 60 {
		t.Fatalf("expected all 60 original confirm rows preserved, got %d", len(art.Rows))
	}
	if art.Summary.DriftFlaggedPairs != 1 || art.Summary.SensitivityRerunCount != 1 {
		t.Fatalf("expected 1 drift-flagged pair and 1 sensitivity rerun, got pairs=%d reruns=%d",
			art.Summary.DriftFlaggedPairs, art.Summary.SensitivityRerunCount)
	}
	if len(art.SensitivityRows) != 2 {
		t.Fatalf("expected 2 sensitivity rows (single pair rerun), got %d", len(art.SensitivityRows))
	}
	if art.Summary.SensitivityBootstrap == nil || art.Summary.SensitivityBootstrap.PairCount != 30 {
		t.Fatalf("expected 30-pair SensitivityBootstrap, got %+v", art.Summary.SensitivityBootstrap)
	}

	reloaded, err := ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	if len(reloaded.Rows) != 60 || len(reloaded.SensitivityRows) != 2 {
		t.Fatalf("reloaded confirm rows=%d sens=%d want 60/2", len(reloaded.Rows), len(reloaded.SensitivityRows))
	}
}

func TestFoundationProtocol_10000DrawsAndTrackHooksAndBlindListenerGate(t *testing.T) {
	manifestPath := testManifestPath(t)
	outDir := t.TempDir()

	res, err := RunFoundationProtocol(FoundationProtocolOptions{
		ManifestPath:   manifestPath,
		Seed:           7107,
		ConfirmSeed:    7108,
		Paced:          false,
		OutDir:         outDir,
		BootstrapDraws: DefaultBootstrapDraws, // 10,000 draws
	})
	if err != nil {
		t.Fatalf("RunFoundationProtocol failed: %v", err)
	}
	if !res.OfflineExecuted || !res.OfflinePassed {
		t.Fatalf("expected Stage 0 offline to pass: %+v", res)
	}
	if !res.PilotExecuted || res.LockedArm != string(capture.ArmP300) {
		t.Fatalf("expected Stage 1 pilot to lock P300, got executed=%t arm=%q", res.PilotExecuted, res.LockedArm)
	}
	if !res.ConfirmExecuted || res.ConfirmGate == nil || !res.ConfirmGate.Passed {
		t.Fatalf("expected Stage 2 confirm gate to pass, got %+v", res.ConfirmGate)
	}
	if res.ConfirmBoot == nil || res.ConfirmBoot.Draws != 10000 || res.ConfirmBoot.PairCount != 30 || res.ConfirmBoot.ClusterCount != 30 {
		t.Fatalf("expected 10,000 bootstrap draws over 30 clusters, got %+v", res.ConfirmBoot)
	}
	for _, sub := range []string{"07-offline", "07-pilot", "07", "foundation_summary.json"} {
		if _, err := os.Stat(filepath.Join(outDir, sub)); err != nil {
			t.Errorf("expected foundation output %s: %v", sub, err)
		}
	}

	// Verify all required track hooks are registered (F1/F2, 07, E1, E3, A4, B1, B4, D1, D2, D4).
	for _, nid := range []string{"F1", "F2", "07", "E1", "E3", "A4", "B1", "B4", "D1", "D2", "D4"} {
		specs := TrackHooksForNode(nid)
		if len(specs) == 0 {
			t.Errorf("expected track hook registered for node %s", nid)
		}
		statuses, allPassed, anyFailed, pending := EvaluateTrackHooks(nid, nil)
		if allPassed || anyFailed || len(pending) == 0 || len(statuses) == 0 || statuses[0].Status != HookStatusPending || !statuses[0].PausesOnlyNode {
			t.Errorf("node %s missing hook evidence should pause only node as pending (never fabricated pass): statuses=%+v all=%t fail=%t", nid, statuses, allPassed, anyFailed)
		}
	}

	// Verify blind listener gate: ties MUST NOT count as wins!
	passed, rate, reason := EvaluateBlindListenerGate(BlindListenerSummary{
		Randomized:    true,
		Blinded:       true,
		TotalPairs:    30,
		TreatmentWins: 12,
		ControlWins:   6,
		Ties:          12,
	})
	if passed {
		t.Fatalf("ties must not count as wins: 12/30=%.3f should fail >=0.55 gate (reason=%s)", rate, reason)
	}

	passed2, rate2, reason2 := EvaluateBlindListenerGate(BlindListenerSummary{
		Randomized:    true,
		Blinded:       true,
		TotalPairs:    30,
		TreatmentWins: 18,
		ControlWins:   5,
		Ties:          7,
	})
	if !passed2 || rate2 < 0.59 {
		t.Fatalf("expected 18/30 blinded randomized panel to pass, got passed=%t rate=%.3f reason=%s", passed2, rate2, reason2)
	}

	// Unblinded panel must fail closed even with high win rate.
	if ok, _, _ := EvaluateBlindListenerGate(BlindListenerSummary{
		Randomized:    true,
		Blinded:       false,
		TotalPairs:    20,
		TreatmentWins: 18,
		ControlWins:   2,
	}); ok {
		t.Fatalf("unblinded panel must fail closed")
	}
}

func TestLiveReplay_FIFOControlOrderCredentialsAndRemoteErrorFrames(t *testing.T) {
	manifestPath := testManifestPath(t)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	var p3Case capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.ID == "P3" {
			p3Case = c
			break
		}
	}
	if p3Case.ID == "" {
		t.Fatal("manifest missing P3 case")
	}

	audioDir, annPath, _ := writeConsentedClipBundle(t, []capture.ManifestCase{p3Case})
	wfs, _, err := loadStrictLiveWaveforms([]capture.ManifestCase{p3Case}, audioDir, annPath)
	if err != nil {
		t.Fatalf("loadStrictLiveWaveforms: %v", err)
	}
	wf := wfs["P3"]

	// 1. Embedded credentials and CR/LF Bearer tokens must fail closed.
	if _, err := NewLiveHTTPBackendClient(context.Background(), LiveReplayConfig{
		Enabled:     true,
		BackendURL:  "http://user:pass@127.0.0.1:8090",
		BearerToken: "ok-token",
	}, capture.AllArms); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("expected embedded URL credentials to fail closed, got %v", err)
	}
	if _, err := NewLiveHTTPBackendClient(context.Background(), LiveReplayConfig{
		Enabled:     true,
		BackendURL:  "http://127.0.0.1:8090",
		BearerToken: "bad\r\ntoken",
	}, capture.AllArms); err == nil || !strings.Contains(err.Error(), "forbidden header") {
		t.Fatalf("expected CR/LF bearer token to fail closed, got %v", err)
	}

	// 2. Verify strict FIFO control-plane ordering (/preview before /revoke before /ask)
	// AND verify remote EventError / truncated streams never score as passed or report 0 timestamps.
	const tok = "fifo-test-token-99"
	var (
		mu       sync.Mutex
		paths    []string
		askMode  atomic.Int32 // 0=ok, 1=EventError(timeout), 2=truncated without EventEnd
	)

	srv := httptest.NewServer(adarelay.BearerAuthMiddleware(tok, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()

		switch r.URL.Path {
		case "/health":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.HealthResponse{
				Status:          "ok",
				ProtocolVersion: adaturn.ProtocolVersion,
				Arms:            adacap.AllArms,
				F1:              true,
				F2:              true,
				Speculation:     true,
				Model:           adaturn.DefaultQwenModelID,
			})
		case "/clear":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.ClearResponse{Epoch: 1, Generation: 1})
		case "/preview":
			// Slight delay on /preview verifies /revoke waits in FIFO order and never overtakes /preview!
			time.Sleep(15 * time.Millisecond)
			w.WriteHeader(http.StatusAccepted)
		case "/revoke":
			w.WriteHeader(http.StatusNoContent)
		case "/ack":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.AckResponse{Committed: true})
		case "/ask":
			var reqBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			sess, _ := reqBody["session"].(string)
			tid, _ := reqBody["id"].(string)
			w.Header().Set("Content-Type", "application/x-ndjson")
			flusher, _ := w.(http.Flusher)
			writeEv := func(ev adaturn.StreamEvent) {
				b, _ := json.Marshal(ev)
				_, _ = w.Write(append(b, '\n'))
				flusher.Flush()
			}
			switch askMode.Load() {
			case 0:
				writeEv(adaturn.StreamEvent{Seq: 1, Type: adaturn.EventHeard, SessionID: sess, TurnID: tid, Text: "Play piano.", TimestampNS: 900_000_000_001})
				writeEv(adaturn.StreamEvent{Seq: 2, Type: adaturn.EventDelta, SessionID: sess, TurnID: tid, Text: "Sure, piano.", TimestampNS: 900_000_000_002})
				writeEv(adaturn.StreamEvent{Seq: 3, Type: adaturn.EventPhrase, SessionID: sess, TurnID: tid, Text: "Sure, piano.", TimestampNS: 900_000_000_003})
				writeEv(adaturn.StreamEvent{Seq: 4, Type: adaturn.EventEnd, SessionID: sess, TurnID: tid, TimestampNS: 900_000_000_004})
			case 1:
				writeEv(adaturn.StreamEvent{Seq: 1, Type: adaturn.EventError, SessionID: sess, TurnID: tid, Code: "asr_timeout", Error: "upstream timeout"})
			case 2:
				writeEv(adaturn.StreamEvent{Seq: 1, Type: adaturn.EventHeard, SessionID: sess, TurnID: tid, Text: "partial only", TimestampNS: 0})
			}
		default:
			http.NotFound(w, r)
		}
	})))
	defer srv.Close()

	client, err := NewLiveHTTPBackendClient(context.Background(), LiveReplayConfig{
		Enabled:     true,
		BackendURL:  srv.URL,
		BearerToken: tok,
	}, capture.AllArms)
	if err != nil {
		t.Fatalf("NewLiveHTTPBackendClient: %v", err)
	}

	// Mode 0: P3 correction (420 ms pause) with P300 -> must deliver /preview BEFORE /revoke BEFORE /ask.
	mu.Lock()
	paths = nil
	mu.Unlock()
	resOK, err := executeLiveTrial(client, trialRunParams{
		RunID:           "fifo-run",
		ExperimentID:    "07-pilot",
		TrialID:         "fifo-p3-ok",
		Case:            p3Case,
		Waveform:        wf,
		Arm:             capture.ArmP300,
		Order:           1,
		CodeRevision:    "test-rev",
		Paced:           true,
		SeedInitialHx:   false,
		ScheduleFactory: fastPacedScheduleFactory(2_000_000_000, "", 0, false),
	})
	if err != nil {
		t.Fatalf("executeLiveTrial(ok): %v", err)
	}
	if !resOK.Row.PreviewAttempted || !resOK.Row.PreviewRevoked {
		t.Fatalf("expected preview attempted and revoked on P3 P300, got %+v", resOK.Row)
	}
	mu.Lock()
	gotPaths := append([]string(nil), paths...)
	mu.Unlock()
	prevIdx, revIdx, askIdx := -1, -1, -1
	for i, p := range gotPaths {
		switch p {
		case "/preview":
			if prevIdx < 0 {
				prevIdx = i
			}
		case "/revoke":
			if revIdx < 0 {
				revIdx = i
			}
		case "/ask":
			if askIdx < 0 {
				askIdx = i
			}
		}
	}
	if prevIdx < 0 || revIdx < 0 || askIdx < 0 || !(prevIdx < revIdx && revIdx < askIdx) {
		t.Fatalf("expected strict FIFO order /preview < /revoke < /ask, got paths=%v", gotPaths)
	}

	// Mode 1: Remote EventError(asr_timeout) -> must classify as timeout, invalid outcome, nil timestamps.
	askMode.Store(1)
	resTimeout, err := executeLiveTrial(client, trialRunParams{
		RunID:           "fifo-run",
		ExperimentID:    "07-pilot",
		TrialID:         "fifo-p3-timeout",
		Case:            p3Case,
		Waveform:        wf,
		Arm:             capture.ArmS0,
		Order:           2,
		CodeRevision:    "test-rev",
		Paced:           true,
		SeedInitialHx:   false,
		ScheduleFactory: fastPacedScheduleFactory(2_000_000_000, "", 0, false),
	})
	if err != nil {
		t.Fatalf("executeLiveTrial(timeout): %v", err)
	}
	if resTimeout.Row.FinalDisposition != "timeout" || resTimeout.Row.CorrectnessLabel != "timeout" || resTimeout.Row.IsValidOutcome() {
		t.Fatalf("expected timeout failure classification, got disp=%s label=%s", resTimeout.Row.FinalDisposition, resTimeout.Row.CorrectnessLabel)
	}
	if resTimeout.Row.LatencyMS != nil || resTimeout.Row.ClientClockNS.PlaybackEndNS != nil || resTimeout.Row.ClientClockNS.AckNS != nil || resTimeout.Row.ServerClockNS.ASREndNS != nil {
		t.Fatalf("missing timestamps on error must be nil (unavailable), got row=%+v", resTimeout.Row)
	}

	// Mode 2: Truncated stream (no EventEnd, server TimestampNS=0) -> error classification and server asr_end_ns=nil (never 0).
	askMode.Store(2)
	resTrunc, err := executeLiveTrial(client, trialRunParams{
		RunID:           "fifo-run",
		ExperimentID:    "07-pilot",
		TrialID:         "fifo-p3-trunc",
		Case:            p3Case,
		Waveform:        wf,
		Arm:             capture.ArmS0,
		Order:           3,
		CodeRevision:    "test-rev",
		Paced:           true,
		SeedInitialHx:   false,
		ScheduleFactory: fastPacedScheduleFactory(2_000_000_000, "", 0, false),
	})
	if err != nil {
		t.Fatalf("executeLiveTrial(trunc): %v", err)
	}
	if resTrunc.Row.FinalDisposition != "error" || resTrunc.Row.CorrectnessLabel != "failed" || resTrunc.Row.IsValidOutcome() {
		t.Fatalf("expected error classification on truncated stream, got disp=%s label=%s", resTrunc.Row.FinalDisposition, resTrunc.Row.CorrectnessLabel)
	}
	if resTrunc.Row.ServerClockNS.ASREndNS != nil || resTrunc.Row.ClientClockNS.PlaybackEndNS != nil || resTrunc.Row.ClientClockNS.AckNS != nil {
		t.Fatalf("zero/missing timestamps must serialize as nil (unavailable), got client=%+v server=%+v", resTrunc.Row.ClientClockNS, resTrunc.Row.ServerClockNS)
	}
}

func TestLiveReplay_FillerPhraseRealACKAndServerConfirmedPromotion(t *testing.T) {
	manifestPath := testManifestPath(t)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	var p1Case, p3Case capture.ManifestCase
	for _, c := range manifest.Cases {
		switch c.ID {
		case "P1":
			p1Case = c
		case "P3":
			p3Case = c
		}
	}
	if p1Case.ID == "" || p3Case.ID == "" {
		t.Fatal("manifest missing P1 or P3")
	}

	audioDir, annPath, _ := writeConsentedClipBundle(t, []capture.ManifestCase{p1Case, p3Case})
	wfs, _, err := loadStrictLiveWaveforms([]capture.ManifestCase{p1Case, p3Case}, audioDir, annPath)
	if err != nil {
		t.Fatalf("loadStrictLiveWaveforms: %v", err)
	}

	const tok = "measured-proxy-promo-tok"
	var (
		modeMu          sync.Mutex
		scenario        string // "sure_then_piano" | "filler_only" | "revoked_fresh" | "revoked_bogus_promo_rev0" | "confirmed_promo_rev0"
		clockNowNS      atomic.Int64
		skipNextPreview atomic.Bool
		askReadMu       sync.Mutex
		askReadCh       chan struct{}
	)

	const clientBaseNS = int64(2_000_000_000)

	srv := httptest.NewServer(adarelay.BearerAuthMiddleware(tok, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.HealthResponse{
				Status:          "ok",
				ProtocolVersion: adaturn.ProtocolVersion,
				Arms:            adacap.AllArms,
				F1:              true,
				F2:              true,
				Speculation:     true,
				Model:           adaturn.DefaultQwenModelID,
			})
		case "/clear":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.ClearResponse{Epoch: 1, Generation: 1})
		case "/preview":
			if skipNextPreview.Swap(false) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		case "/revoke":
			w.WriteHeader(http.StatusNoContent)
		case "/ack":
			// Advance client mock clock by strictly 7 ms (NOT >=41 ms) to verify real ACK time is preserved!
			clockNowNS.Add(7 * int64(time.Millisecond))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.AckResponse{Committed: true})
		case "/ask":
			var reqBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			sess, _ := reqBody["session"].(string)
			tid, _ := reqBody["id"].(string)
			rev := 0
			if rFloat, ok := reqBody["revision"].(float64); ok {
				rev = int(rFloat)
			}

			modeMu.Lock()
			curScenario := scenario
			modeMu.Unlock()

			switch curScenario {
			case "revoked_fresh":
				w.Header().Set("X-Ada-Disposition", "fresh")
			case "revoked_bogus_promo_rev0":
				w.Header().Set("X-Ada-Disposition", "promoted_qwen")
				w.Header().Set("X-Ada-Promoted-Revision", "0")
			case "confirmed_promo_rev0":
				w.Header().Set("X-Ada-Disposition", "promoted_qwen")
				w.Header().Set("X-Ada-Promoted-Revision", "0")
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			flusher, _ := w.(http.Flusher)
			writeEv := func(ev adaturn.StreamEvent) {
				b, _ := json.Marshal(ev)
				_, _ = w.Write(append(b, '\n'))
				flusher.Flush()
			}

			switch curScenario {
			case "sure_then_piano":
				ch := make(chan struct{}, 16)
				askReadMu.Lock()
				askReadCh = ch
				askReadMu.Unlock()
				defer func() {
					askReadMu.Lock()
					askReadCh = nil
					askReadMu.Unlock()
				}()
				waitClientEvent := func() {
					select {
					case <-ch:
					case <-r.Context().Done():
					}
				}
				writeEv(adaturn.StreamEvent{Seq: 1, Type: adaturn.EventHeard, SessionID: sess, TurnID: tid, Revision: rev, Text: "Actually make it piano.", TimestampNS: 900_000_000_001})
				waitClientEvent()
				clockNowNS.Add(20 * int64(time.Millisecond))
				writeEv(adaturn.StreamEvent{Seq: 2, Type: adaturn.EventDelta, SessionID: sess, TurnID: tid, Revision: rev, Text: "Sure. ", TimestampNS: 900_000_000_002})
				waitClientEvent()
				writeEv(adaturn.StreamEvent{Seq: 3, Type: adaturn.EventPhrase, SessionID: sess, TurnID: tid, Revision: rev, Text: "Sure.", TimestampNS: 900_000_000_003})
				waitClientEvent()
				// 90 ms gap before substantive phrase addressing "piano"!
				clockNowNS.Add(90 * int64(time.Millisecond))
				writeEv(adaturn.StreamEvent{Seq: 4, Type: adaturn.EventDelta, SessionID: sess, TurnID: tid, Revision: rev, Text: "Here is a piano melody.", TimestampNS: 900_000_000_004})
				waitClientEvent()
				writeEv(adaturn.StreamEvent{Seq: 5, Type: adaturn.EventPhrase, SessionID: sess, TurnID: tid, Revision: rev, Text: "Here is a piano melody.", TimestampNS: 900_000_000_005})
				waitClientEvent()
				clockNowNS.Add(10 * int64(time.Millisecond))
				writeEv(adaturn.StreamEvent{Seq: 6, Type: adaturn.EventEnd, SessionID: sess, TurnID: tid, Revision: rev, TimestampNS: 900_000_000_006})
				waitClientEvent()
			case "filler_only":
				writeEv(adaturn.StreamEvent{Seq: 1, Type: adaturn.EventHeard, SessionID: sess, TurnID: tid, Revision: rev, Text: "What is your name?", TimestampNS: 900_000_000_001})
				clockNowNS.Add(15 * int64(time.Millisecond))
				writeEv(adaturn.StreamEvent{Seq: 2, Type: adaturn.EventDelta, SessionID: sess, TurnID: tid, Revision: rev, Text: "Sure, okay!", TimestampNS: 900_000_000_002})
				writeEv(adaturn.StreamEvent{Seq: 3, Type: adaturn.EventPhrase, SessionID: sess, TurnID: tid, Revision: rev, Text: "Sure, okay!", TimestampNS: 900_000_000_003})
				writeEv(adaturn.StreamEvent{Seq: 4, Type: adaturn.EventEnd, SessionID: sess, TurnID: tid, Revision: rev, TimestampNS: 900_000_000_004})
			default:
				textResp := "My name is Ada."
				if rev >= 0 && curScenario != "confirmed_promo_rev0" {
					textResp = "Try a gentle melody for piano."
				}
				writeEv(adaturn.StreamEvent{Seq: 1, Type: adaturn.EventHeard, SessionID: sess, TurnID: tid, Revision: rev, Text: "Turn input.", TimestampNS: 900_000_000_001})
				clockNowNS.Add(25 * int64(time.Millisecond))
				writeEv(adaturn.StreamEvent{Seq: 2, Type: adaturn.EventDelta, SessionID: sess, TurnID: tid, Revision: rev, Text: textResp, TimestampNS: 900_000_000_002})
				writeEv(adaturn.StreamEvent{Seq: 3, Type: adaturn.EventPhrase, SessionID: sess, TurnID: tid, Revision: rev, Text: textResp, TimestampNS: 900_000_000_003})
				writeEv(adaturn.StreamEvent{Seq: 4, Type: adaturn.EventEnd, SessionID: sess, TurnID: tid, Revision: rev, TimestampNS: 900_000_000_004})
			}
		default:
			http.NotFound(w, r)
		}
	})))
	defer srv.Close()

	client, err := NewLiveHTTPBackendClient(context.Background(), LiveReplayConfig{
		Enabled:     true,
		BackendURL:  srv.URL,
		BearerToken: tok,
	}, capture.AllArms)
	if err != nil {
		t.Fatalf("NewLiveHTTPBackendClient: %v", err)
	}

	makeSched := func(trialID string, _ bool) (*PacedSchedule, error) {
		clockNowNS.Store(clientBaseNS)
		return NewCustomPacedSchedule(
			ClockModePacedRealtime,
			FrameInterval,
			func() int64 {
				v := clockNowNS.Load()
				askReadMu.Lock()
				ch := askReadCh
				askReadMu.Unlock()
				if ch != nil {
					select {
					case ch <- struct{}{}:
					default:
					}
				}
				return v
			},
			func(_ context.Context, d time.Duration) error {
				clockNowNS.Add(d.Nanoseconds())
				return nil
			},
		)
	}

	// Subtest 1: "Sure." filler followed 90 ms later by "Here is a piano melody.", real +7 ms ACK.
	t.Run("filler_then_relevant_phrase_leaves_playback_nil_and_preserves_real_ack", func(t *testing.T) {
		modeMu.Lock()
		scenario = "sure_then_piano"
		modeMu.Unlock()

		res, err := executeLiveTrial(client, trialRunParams{
			RunID:           "proxy-test",
			ExperimentID:    "07-pilot",
			TrialID:         "t-sure-piano",
			Case:            p3Case,
			Waveform:        wfs["P3"],
			Arm:             capture.ArmS0,
			Order:           1,
			CodeRevision:    "test-rev",
			Paced:           true,
			ScheduleFactory: makeSched,
		})
		if err != nil {
			t.Fatalf("executeLiveTrial(sure_then_piano): %v", err)
		}
		cc := res.Row.ClientClockNS
		if cc.AudioReceiptNS != nil || cc.ScheduledStartNS != nil || cc.DetectedWebAudioNS != nil || cc.PlaybackEndNS != nil {
			t.Fatalf("expected all unobserved Web Audio/playback timestamps nil, got %+v", cc)
		}
		if res.Row.LatencyMS != nil {
			t.Fatalf("expected text-only live trial LatencyMS=nil, got %v", *res.Row.LatencyMS)
		}
		if cc.FirstClauseNS == nil || cc.FirstRelevantPhraseProxyNS == nil {
			t.Fatalf("expected both FirstClauseNS and FirstRelevantPhraseProxyNS set, got %+v", cc)
		}
		// Relevant phrase arrived 90 ms AFTER filler "Sure."!
		if diffMS := float64(*cc.FirstRelevantPhraseProxyNS-*cc.FirstClauseNS) / float64(time.Millisecond); diffMS < 89.0 {
			t.Fatalf("expected FirstRelevantPhraseProxyNS >= 90ms after filler FirstClauseNS, got delta=%.2fms", diffMS)
		}
		wantProxyMS, ok := SameClockDeltaMS(cc.AnnotatedSpeechEndNS, cc.FirstRelevantPhraseProxyNS)
		if !ok || res.Row.PhraseOnsetProxyMS == nil || *res.Row.PhraseOnsetProxyMS != wantProxyMS {
			t.Fatalf("PhraseOnsetProxyMS=%v want=%v (ok=%t)", res.Row.PhraseOnsetProxyMS, wantProxyMS, ok)
		}
		if res.Row.LatencyBasis != LatencyBasisPhraseProxyOnly || !res.Row.IsValidOutcome() {
			t.Fatalf("unexpected LatencyBasis=%q valid=%t", res.Row.LatencyBasis, res.Row.IsValidOutcome())
		}
		// Real ACK advanced +7 ms after stream end (which occurred 10 ms after FirstRelevantPhraseProxyNS),
		// proving ACK was NOT shifted +41 ms forward!
		if cc.AckNS == nil {
			t.Fatalf("expected non-nil AckNS")
		}
		ackLagAfterProxyMS := float64(*cc.AckNS-*cc.FirstRelevantPhraseProxyNS) / float64(time.Millisecond)
		if ackLagAfterProxyMS < 16.5 || ackLagAfterProxyMS > 20.0 {
			t.Fatalf("real ACK lag should be ~17ms (10ms stream tail + 7ms ACK), not shifted +41ms: got %.2fms", ackLagAfterProxyMS)
		}
	})

	// Subtest 2: Filler-only first phrase (even when no specific expected_fact is required!) NEVER scores proxy or playback.
	t.Run("filler_only_first_phrase_rejected_even_without_expected_fact", func(t *testing.T) {
		modeMu.Lock()
		scenario = "filler_only"
		modeMu.Unlock()

		noFactCase := p1Case
		noFactCase.ExpectedFact = ""
		res, err := executeLiveTrial(client, trialRunParams{
			RunID:           "proxy-test",
			ExperimentID:    "07-pilot",
			TrialID:         "t-filler-only",
			Case:            noFactCase,
			Waveform:        wfs["P1"],
			Arm:             capture.ArmS0,
			Order:           2,
			CodeRevision:    "test-rev",
			Paced:           true,
			ScheduleFactory: makeSched,
		})
		if err != nil {
			t.Fatalf("executeLiveTrial(filler_only): %v", err)
		}
		cc := res.Row.ClientClockNS
		if cc.FirstClauseNS == nil {
			t.Fatalf("expected FirstClauseNS captured for filler phrase")
		}
		if cc.FirstRelevantPhraseProxyNS != nil || cc.AudioReceiptNS != nil || cc.ScheduledStartNS != nil || cc.DetectedWebAudioNS != nil || cc.PlaybackEndNS != nil {
			t.Fatalf("filler-only stream must leave FirstRelevantPhraseProxyNS and Web Audio timestamps nil, got %+v", cc)
		}
		if res.Row.LatencyMS != nil || res.Row.PhraseOnsetProxyMS != nil || res.Row.CorrectnessLabel != "filler_only" || res.Row.IsValidOutcome() {
			t.Fatalf("filler-only stream must fail scoring cleanly: label=%q lat=%v proxy=%v valid=%t",
				res.Row.CorrectnessLabel, res.Row.LatencyMS, res.Row.PhraseOnsetProxyMS, res.Row.IsValidOutcome())
		}
	})

	// Subtest 3: Revoked preview then fresh final (rev0 admitted 202 -> revoked -> server confirms fresh) MUST NOT claim promoted/PreviewHit!
	t.Run("revoked_preview_then_fresh_final_never_claims_promoted", func(t *testing.T) {
		modeMu.Lock()
		scenario = "revoked_fresh"
		modeMu.Unlock()

		res, err := executeLiveTrial(client, trialRunParams{
			RunID:           "proxy-test",
			ExperimentID:    "07-pilot",
			TrialID:         "t-revoked-fresh",
			Case:            p3Case,
			Waveform:        wfs["P3"],
			Arm:             capture.ArmP300,
			Order:           3,
			CodeRevision:    "test-rev",
			Paced:           true,
			ScheduleFactory: makeSched,
		})
		if err != nil {
			t.Fatalf("executeLiveTrial(revoked_fresh): %v", err)
		}
		if !res.Row.PreviewAttempted || !res.Row.PreviewRevoked {
			t.Fatalf("expected preview attempted & revoked, got %+v", res.Row)
		}
		if res.Row.FinalDisposition != "fresh_final" || res.Row.PreviewHit {
			t.Fatalf("revoked preview then fresh final must report fresh_final and PreviewHit=false, got disp=%q hit=%t",
				res.Row.FinalDisposition, res.Row.PreviewHit)
		}
	})

	// Subtest 4: Revoked rev0 + server falsely claiming promoted rev0 when eligible rev is 1 -> mismatch rejected (unavailable, PreviewHit=false).
	t.Run("mismatched_or_revoked_server_promotion_revision_rejected", func(t *testing.T) {
		modeMu.Lock()
		scenario = "revoked_bogus_promo_rev0"
		modeMu.Unlock()

		res, err := executeLiveTrial(client, trialRunParams{
			RunID:           "proxy-test",
			ExperimentID:    "07-pilot",
			TrialID:         "t-revoked-mismatch",
			Case:            p3Case,
			Waveform:        wfs["P3"],
			Arm:             capture.ArmP300,
			Order:           4,
			CodeRevision:    "test-rev",
			Paced:           true,
			ScheduleFactory: makeSched,
		})
		if err != nil {
			t.Fatalf("executeLiveTrial(revoked_mismatch): %v", err)
		}
		if res.Row.PreviewHit || res.Row.FinalDisposition == "promoted" {
			t.Fatalf("must NEVER accept promotion claiming revoked revision 0 when final expected rev 1: disp=%q hit=%t",
				res.Row.FinalDisposition, res.Row.PreviewHit)
		}
	})

	// Subtest 5: Admitted unrevoked rev0 + matching server confirmation -> promoted & PreviewHit=true.
	t.Run("server_confirmed_matching_unrevoked_revision_accepted", func(t *testing.T) {
		modeMu.Lock()
		scenario = "confirmed_promo_rev0"
		modeMu.Unlock()

		res, err := executeLiveTrial(client, trialRunParams{
			RunID:           "proxy-test",
			ExperimentID:    "07-pilot",
			TrialID:         "t-promo-ok",
			Case:            p1Case,
			Waveform:        wfs["P1"],
			Arm:             capture.ArmP300,
			Order:           5,
			CodeRevision:    "test-rev",
			Paced:           true,
			ScheduleFactory: makeSched,
		})
		if err != nil {
			t.Fatalf("executeLiveTrial(confirmed_promo): %v", err)
		}
		if res.Row.FinalDisposition != "promoted" || !res.Row.PreviewHit || res.Row.PreviewRevoked {
			t.Fatalf("expected server-confirmed matching rev0 -> promoted + PreviewHit=true, got %+v", res.Row)
		}
	})
}

func TestRunConfirmWithOptions_LiveGateEvaluatesReliabilityWithoutMeasuredPlayback(t *testing.T) {
	manifestPath := testManifestPath(t)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	var confirmCases []capture.ManifestCase
	factByID := make(map[string]string, 30)
	for _, c := range manifest.Cases {
		if c.Split == "confirm" && c.Scored {
			confirmCases = append(confirmCases, c)
			factByID[c.ID] = strings.TrimSpace(c.ExpectedFact)
		}
	}
	if len(confirmCases) != 30 {
		t.Fatalf("expected 30 confirm cases, got %d", len(confirmCases))
	}

	audioDir, annPath, _ := writeConsentedClipBundle(t, confirmCases)
	pilotFixture := writeValidatedLivePilotLockFixture(t, manifestPath)
	const tok = "live-confirm-gate-regression-tok"
	t.Setenv("TEST_LIVE_CONFIRM_GATE_TOK", tok)

	var (
		failFirstN    atomic.Int32
		candCallCount atomic.Int32
		healthCalls   atomic.Int32
	)

	srv := httptest.NewServer(adarelay.BearerAuthMiddleware(tok, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			healthCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.HealthResponse{
				Status:          "ok",
				ProtocolVersion: adaturn.ProtocolVersion,
				Arms:            adacap.AllArms,
				F1:              true,
				F2:              true,
				Speculation:     true,
				Model:           adaturn.DefaultQwenModelID,
			})
		case "/clear":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.ClearResponse{Epoch: 1, Generation: 1})
		case "/preview":
			w.WriteHeader(http.StatusAccepted)
		case "/revoke", "/ack":
			if r.URL.Path == "/revoke" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(adaturn.AckResponse{Committed: true})
		case "/ask":
			var reqBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			sess, _ := reqBody["session"].(string)
			tid, _ := reqBody["id"].(string)
			arm, _ := reqBody["arm"].(string)
			rev := 0
			if rFloat, ok := reqBody["revision"].(float64); ok {
				rev = int(rFloat)
			}

			answerText := "Confirmed response recorded."
			if after, ok := strings.CutPrefix(tid, "turn-confirm-"); ok && len(after) > 3 {
				if idx := strings.Index(after[3:], "-"+arm+"-"); idx >= 0 {
					clipID := after[3 : 3+idx]
					if fact := factByID[clipID]; fact != "" && !strings.EqualFold(fact, "diagnostic") {
						answerText = "Answer: " + fact + "."
					}
				}
			}
			if arm != string(capture.ArmS0) {
				n := candCallCount.Add(1)
				if n <= failFirstN.Load() {
					answerText = "Sure."
				}
			}

			w.Header().Set("Content-Type", "application/x-ndjson")
			flusher, _ := w.(http.Flusher)
			writeEv := func(ev adaturn.StreamEvent) {
				b, _ := json.Marshal(ev)
				_, _ = w.Write(append(b, '\n'))
				flusher.Flush()
			}
			writeEv(adaturn.StreamEvent{Seq: 1, Type: adaturn.EventHeard, SessionID: sess, TurnID: tid, Revision: rev, Text: "Prompt.", TimestampNS: 800_000_000_001})
			writeEv(adaturn.StreamEvent{Seq: 2, Type: adaturn.EventDelta, SessionID: sess, TurnID: tid, Revision: rev, Text: answerText, TimestampNS: 800_000_000_002})
			writeEv(adaturn.StreamEvent{Seq: 3, Type: adaturn.EventPhrase, SessionID: sess, TurnID: tid, Revision: rev, Text: answerText, TimestampNS: 800_000_000_003})
			writeEv(adaturn.StreamEvent{Seq: 4, Type: adaturn.EventEnd, SessionID: sess, TurnID: tid, Revision: rev, TimestampNS: 800_000_000_004})
		default:
			http.NotFound(w, r)
		}
	})))
	defer srv.Close()

	t.Run("bare_candidate_without_verified_pilot_lock_rejected_before_backend_calls", func(t *testing.T) {
		before := healthCalls.Load()
		_, _, err := RunConfirmWithOptions(ConfirmOptions{
			ManifestPath:    manifestPath,
			Control:         capture.ArmS0,
			Candidate:       capture.ArmP300,
			Seed:            7108,
			Paced:           true,
			Live:            true,
			BackendURL:      srv.URL,
			TokenEnv:        "TEST_LIVE_CONFIRM_GATE_TOK",
			AudioDir:        audioDir,
			AnnotationsPath: annPath,
			BootstrapDraws:  200,
			ScheduleFactory: fastPacedScheduleFactory(2_000_000_000, "", 0, false),
		})
		if err == nil {
			t.Fatalf("expected bare Candidate in live RunConfirmWithOptions without pilot lock to be rejected")
		}
		if after := healthCalls.Load(); after != before {
			t.Fatalf("live confirm without pilot lock MUST fail before /health call (calls=%d->%d)", before, after)
		}
	})

	t.Run("zero_regressions_stays_inconclusive_without_measured_playback", func(t *testing.T) {
		failFirstN.Store(0)
		candCallCount.Store(0)

		art, dec, err := RunConfirmWithOptions(ConfirmOptions{
			ManifestPath:     manifestPath,
			Control:          capture.ArmS0,
			Candidate:        capture.ArmP300,
			Seed:             7108,
			Paced:            true,
			Live:             true,
			BackendURL:       srv.URL,
			TokenEnv:         "TEST_LIVE_CONFIRM_GATE_TOK",
			AudioDir:         audioDir,
			AnnotationsPath:  annPath,
			BootstrapDraws:   200,
			ScheduleFactory:  fastPacedScheduleFactory(2_000_000_000, "", 0, false),
			PilotReceiptPath: pilotFixture.receiptPath,
			Campaign:         "ada07",
		})
		if err != nil {
			t.Fatalf("RunConfirmWithOptions(zero regressions): %v", err)
		}
		if art.Summary.Bootstrap != nil {
			t.Fatalf("expected nil measured Bootstrap when playback is unmeasured, got %+v", art.Summary.Bootstrap)
		}
		if dec.Decision != DecisionInconclusive || art.Summary.Decision != DecisionInconclusive || dec.Passed || !dec.ReliabilityPassed {
			t.Fatalf("expected inconclusive with ReliabilityPassed=true when S0/P300 both succeed without measured playback: dec=%+v", dec)
		}
	})

	t.Run("candidate_filler_only_failure_regression_retires_live_confirm", func(t *testing.T) {
		failFirstN.Store(15)
		candCallCount.Store(0)

		art, dec, err := RunConfirmWithOptions(ConfirmOptions{
			ManifestPath:     manifestPath,
			Control:          capture.ArmS0,
			Candidate:        capture.ArmP300,
			Seed:             7108,
			Paced:            true,
			Live:             true,
			BackendURL:       srv.URL,
			TokenEnv:         "TEST_LIVE_CONFIRM_GATE_TOK",
			AudioDir:         audioDir,
			AnnotationsPath:  annPath,
			BootstrapDraws:   200,
			ScheduleFactory:  fastPacedScheduleFactory(2_000_000_000, "", 0, false),
			PilotReceiptPath: pilotFixture.receiptPath,
			Campaign:         "ada07",
		})
		if err != nil {
			t.Fatalf("RunConfirmWithOptions(filler failures): %v", err)
		}
		if art.Summary.Bootstrap != nil {
			t.Fatalf("expected nil measured Bootstrap when playback is unmeasured, got %+v", art.Summary.Bootstrap)
		}
		if s0 := art.Summary.Arms[string(capture.ArmS0)]; s0.MeasuredPlaybackCount != 0 || s0.FailureCount != 0 {
			t.Fatalf("expected S0 measured=0 failure=0, got %+v", s0)
		}
		if p300 := art.Summary.Arms[string(capture.ArmP300)]; p300.MeasuredPlaybackCount != 0 || p300.FailureCount != 15 {
			t.Fatalf("expected P300 measured=0 failure=15, got %+v", p300)
		}
		if dec.Decision != DecisionRetire || art.Summary.Decision != DecisionRetire || dec.Passed || dec.ReliabilityPassed {
			t.Fatalf("expected DecisionRetire and ReliabilityPassed=false on 15 live failures (never hidden as inconclusive): dec=%+v summaryDecision=%s",
				dec, art.Summary.Decision)
		}
		joined := strings.Join(dec.Reasons, " | ")
		if !strings.Contains(joined, "missing measured Web Audio playback onset") || !strings.Contains(joined, "reliability regression") {
			t.Fatalf("expected missing-measured-Web-Audio + reliability regression reasons, got %v", dec.Reasons)
		}
	})
}

type validatedLivePilotLockFixture struct {
	receiptPath string
	artifactDir string
}

func writeValidatedLivePilotLockFixture(t *testing.T, manifestPath string) validatedLivePilotLockFixture {
	t.Helper()
	m, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	rawManBytes, _ := json.Marshal(m)
	var pilotCases []capture.ManifestCase
	for _, c := range m.Cases {
		if c.Split == "pilot" && c.Scored {
			pilotCases = append(pilotCases, c)
		}
	}
	if len(pilotCases) != 5 {
		t.Fatalf("expected 5 pilot cases, got %d", len(pilotCases))
	}

	outRoot := t.TempDir()
	runLeaf := "run-live-pilot-fixture"
	artifactDir := filepath.Join(outRoot, "07-pilot", runLeaf)
	relDir := filepath.ToSlash(filepath.Join("07-pilot", runLeaf))

	latByArm := map[capture.Arm]float64{
		capture.ArmS0:   940,
		capture.ArmR300: 760,
		capture.ArmR400: 810,
		capture.ArmP300: 640,
		capture.ArmP400: 700,
	}
	var (
		allRows []TrialRow
		armRows = make(map[string][]TrialRow, len(capture.AllArms))
		pairs   []ClusterPair
	)
	const (
		baseClientNS = int64(2_000_000_000)
		baseServerNS = int64(500_000_000_000)
	)
	for rIdx, c := range pilotCases {
		for pos, arm := range capture.AllArms {
			latMS := latByArm[arm]
			annNS := baseClientNS + int64(rIdx*10+pos)*int64(time.Second)
			detNS := annNS + int64(latMS)*int64(time.Millisecond)
			endNS := detNS + 80*int64(time.Millisecond)
			ackNS := endNS + 10*int64(time.Millisecond)
			disp := "completed"
			prevAttempt, prevHit, lead := false, false, 0.0
			if arm != capture.ArmS0 {
				disp, prevAttempt, prevHit, lead = "promoted", true, true, 140
			}
			latCopy := latMS
			row := TrialRow{
				RunID:           runLeaf,
				ExperimentID:    "07-pilot",
				ClipID:          c.ID,
				SourceCluster:   c.SourceCluster,
				TrialID:         fmt.Sprintf("pilot-%s-%s-pos%d", c.ID, arm, pos+1),
				Arm:             string(arm),
				Order:           pos + 1,
				Category:        "short_question",
				InputProvenance: ProvenanceConsentedExternalWAV,
				BackendMode:     BackendModeLiveHTTP,
				ClockMode:       ClockModePacedRealtime,
				CodeRevision:    "test-rev",
				ModelID:         adaturn.DefaultQwenModelID,
				VoiceHash:       DefaultVoiceHash,
				ClientClockNS: ClientClockNS{
					TapNS:                Int64Ptr(annNS - 400*int64(time.Millisecond)),
					UsableFrameNS:        Int64Ptr(annNS - 380*int64(time.Millisecond)),
					AnnotatedSpeechEndNS: Int64Ptr(annNS),
					FinalSendNS:          Int64Ptr(annNS + 560*int64(time.Millisecond)),
					AudioReceiptNS:       Int64Ptr(detNS - 10*int64(time.Millisecond)),
					ScheduledStartNS:     Int64Ptr(detNS - 5*int64(time.Millisecond)),
					DetectedWebAudioNS:   Int64Ptr(detNS),
					PlaybackEndNS:        Int64Ptr(endNS),
					AckNS:                Int64Ptr(ackNS),
				},
				ServerClockNS: ServerClockNS{
					ArrivalNS:   Int64Ptr(baseServerNS + 10_000_000),
					ASRStartNS:  Int64Ptr(baseServerNS + 15_000_000),
					ASREndNS:    Int64Ptr(baseServerNS + 40_000_000),
					FirstQwenNS: Int64Ptr(baseServerNS + 80_000_000),
				},
				EventSequence:    []string{"tap", "usable_frame", "final_rev0", "heard", "detected_webaudio", "ack"},
				FinalDisposition: disp,
				ASRBusyMS:        90,
				LLMBusyMS:        160,
				CorrectnessLabel: "passed",
				LatencyMS:        &latCopy,
				LatencyBasis:     LatencyBasisMeasuredWebAudio,
				PreviewAttempted: prevAttempt,
				PreviewHit:       prevHit,
				UsefulQwenLeadMS: lead,
			}
			allRows = append(allRows, row)
			armRows[string(arm)] = append(armRows[string(arm)], row)
		}
		pairs = append(pairs, ClusterPair{
			ClipID:         c.ID,
			SourceCluster:  c.SourceCluster,
			Category:       "short_question",
			ControlMS:      latByArm[capture.ArmS0],
			TreatmentMS:    latByArm[capture.ArmP300],
			ControlValid:   true,
			TreatmentValid: true,
		})
	}
	s0Sum := SummarizeArm(string(capture.ArmS0), armRows[string(capture.ArmS0)], 0)
	s0Sum.CombinedBusyRatioVsS0 = 1.0
	armSums := map[string]ArmSummary{string(capture.ArmS0): s0Sum}
	var cands []PilotCandidate
	for _, a := range capture.AllArms {
		if a == capture.ArmS0 {
			continue
		}
		sm := SummarizeArm(string(a), armRows[string(a)], s0Sum.MedianCombinedBusyMS)
		armSums[string(a)] = sm
		cands = append(cands, PilotCandidate{
			Arm:                string(a),
			MedianPairedGainMS: latByArm[capture.ArmS0] - latByArm[a],
			AheadOfFinalWork:   true,
		})
	}
	sel := SelectPilotCandidate(cands)
	boot := ClusterPairedBootstrapCI(pairs, 500, 7107)
	armNames := make([]string, len(capture.AllArms))
	for i, a := range capture.AllArms {
		armNames[i] = string(a)
	}
	art := ExperimentArtifact{
		Manifest: ArtifactManifest{
			SchemaVersion:   ArtifactSchemaVersion,
			ExperimentID:    "07-pilot",
			RunID:           runLeaf,
			CodeRevision:    "test-rev",
			ModelID:         adaturn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			Seed:            7107,
			InputProvenance: ProvenanceConsentedExternalWAV,
			BackendMode:     BackendModeLiveHTTP,
			ClockMode:       ClockModePacedRealtime,
			Condition:       "5x5-cyclic-latin-square",
			Arms:            armNames,
			CreatedAtUTC:    time.Now().UTC().Format(time.RFC3339),
			FrozenManifest:  rawManBytes,
		},
		Rows: allRows,
		Summary: ExperimentSummary{
			SchemaVersion:      ArtifactSchemaVersion,
			ExperimentID:       "07-pilot",
			RunID:              runLeaf,
			Decision:           DecisionAdvance,
			ControlArm:         string(capture.ArmS0),
			ChosenArm:          sel.ChosenArm,
			ChosenReason:       sel.Reason,
			Arms:               armSums,
			Bootstrap:          &boot,
			CandidateSelection: &sel,
		},
	}
	art.ReportMarkdown = RenderReportMarkdown(art)
	if err := WriteArtifactDir(artifactDir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	digest, err := ComputeArtifactDigest(artifactDir)
	if err != nil {
		t.Fatalf("ComputeArtifactDigest: %v", err)
	}
	manPin, err := ComputeFileSHA256(manifestPath)
	if err != nil {
		t.Fatalf("ComputeFileSHA256(manifest): %v", err)
	}
	node := GraphNode{ID: "07-pilot", FariGate: "turn/policy.fari"}
	pilotReq := NodeExecRequest{
		SchemaVersion: NodeExecSchemaVersion,
		Campaign:      "ada07",
		NodeID:        "07-pilot",
		Attempt:       1,
		ExecutionMode: ExecutionModeLivePaced,
		OutDir:        outRoot,
		RunID:         runLeaf,
		Seed:          7107,
		Live:          LiveBackendRequest{Enabled: true, Paced: true},
	}
	rec, err := BuildNodeExecReceipt(pilotReq, node, art, "sha256:"+strings.Repeat("0", 64), manPin, "sha256:"+strings.Repeat("1", 64), digest, relDir, nil, true, false, nil)
	if err != nil {
		t.Fatalf("BuildNodeExecReceipt: %v", err)
	}
	rb, _ := json.MarshalIndent(rec, "", "  ")
	recPath := filepath.Join(artifactDir, "receipt.json")
	if err := os.WriteFile(recPath, append(rb, '\n'), 0o644); err != nil {
		t.Fatalf("WriteFile(receipt.json): %v", err)
	}
	return validatedLivePilotLockFixture{receiptPath: recPath, artifactDir: artifactDir}
}
