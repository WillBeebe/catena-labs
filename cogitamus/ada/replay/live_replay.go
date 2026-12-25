package replay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	adacap "github.com/WillBeebe/ada-conversation/capture"
	adarelay "github.com/WillBeebe/ada-conversation/relay"
	adaturn "github.com/WillBeebe/ada-conversation/turn"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
)

const (
	// BackendModeLiveHTTP identifies live paced replay against an authenticated
	// ada-conversation HTTP server or relay (zero synthetic inference).
	BackendModeLiveHTTP = "live-http-backend"

	// AnnotationsSchemaVersion is the schema_version for independent speech-end annotations.
	AnnotationsSchemaVersion = "ada07-annotations/v1"

	// DefaultLiveTokenEnv is the default environment variable holding the Bearer token
	// for authenticated loopback live replay against ada-server / ada-relay.
	DefaultLiveTokenEnv = "ADA_BEARER_TOKEN"
)

// LiveReplayConfig configures strict live 20 ms paced replay against a running
// ada-conversation HTTP server or relay.
type LiveReplayConfig struct {
	Enabled          bool
	BackendURL       string
	TokenEnv         string
	BearerToken      string
	AllowNonLoopback bool
	AudioDir         string
	AnnotationsPath  string
	HTTPClient       *http.Client
	Timeout          time.Duration
}

// AnnotationBundle stores independent, consented speech-end annotations for live clips.
// Live replay requires a valid AnnotationBundle covering every clip in the split and
// NEVER falls back to VAD estimation or synthetic waveform generation.
type AnnotationBundle struct {
	SchemaVersion string                `json:"schema_version"`
	Annotations   []SpeechEndAnnotation `json:"annotations"`
}

// SpeechEndAnnotation records an independent human/reviewed speech-end timestamp for one clip.
type SpeechEndAnnotation struct {
	ClipID               string `json:"clip_id"`
	SourceCluster        string `json:"source_cluster,omitempty"`
	Consented            bool   `json:"consented"`
	AnnotatorID          string `json:"annotator_id"`
	Provenance           string `json:"provenance"`
	AnnotatedSpeechEndMS int    `json:"annotated_speech_end_ms"`
	ExpectedFact         string `json:"expected_fact,omitempty"`
}

// LoadLiveAnnotations loads and strictly validates an independent speech-end annotation bundle.
func LoadLiveAnnotations(path string) (map[string]SpeechEndAnnotation, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, errors.New("live replay requires independent speech-end annotations file (--annotations or <audio-dir>/annotations.json)")
	}
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		return nil, fmt.Errorf("read live speech-end annotations: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var bundle AnnotationBundle
	if err := dec.Decode(&bundle); err != nil {
		return nil, fmt.Errorf("parse live speech-end annotations: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("parse live speech-end annotations: trailing data after JSON")
	}
	if bundle.SchemaVersion != AnnotationsSchemaVersion {
		return nil, fmt.Errorf("invalid annotations schema_version %q: want %q", bundle.SchemaVersion, AnnotationsSchemaVersion)
	}
	if len(bundle.Annotations) == 0 {
		return nil, errors.New("live speech-end annotations bundle contains zero entries")
	}

	out := make(map[string]SpeechEndAnnotation, len(bundle.Annotations))
	for i, a := range bundle.Annotations {
		cid := strings.TrimSpace(a.ClipID)
		if cid == "" {
			return nil, fmt.Errorf("annotations[%d]: missing clip_id", i)
		}
		if _, dup := out[cid]; dup {
			return nil, fmt.Errorf("annotations[%d]: duplicate clip_id %q", i, cid)
		}
		if !a.Consented {
			return nil, fmt.Errorf("annotation %q: consented must be true for live replay", cid)
		}
		annID := strings.TrimSpace(a.AnnotatorID)
		if annID == "" {
			return nil, fmt.Errorf("annotation %q: independent annotator_id is required", cid)
		}
		lowAnn := strings.ToLower(annID)
		if lowAnn == "vad" || lowAnn == "auto" || lowAnn == "synthetic" || lowAnn == "detector" {
			return nil, fmt.Errorf("annotation %q: annotator_id %q is not an independent speech-end annotation", cid, annID)
		}
		if err := validateOpaqueIdentifier("annotation.annotator_id", annID); err != nil {
			return nil, fmt.Errorf("annotation %q: %w", cid, err)
		}
		prov := strings.TrimSpace(a.Provenance)
		if prov == "" || prov == ProvenanceSyntheticOffline {
			return nil, fmt.Errorf("annotation %q: invalid live provenance %q (synthetic provenance forbidden)", cid, prov)
		}
		if err := validateOpaqueIdentifier("annotation.provenance", prov); err != nil {
			return nil, fmt.Errorf("annotation %q: %w", cid, err)
		}
		if a.AnnotatedSpeechEndMS <= 0 {
			return nil, fmt.Errorf("annotation %q: annotated_speech_end_ms must be > 0 (got %d)", cid, a.AnnotatedSpeechEndMS)
		}
		a.ClipID = cid
		a.AnnotatorID = annID
		a.Provenance = prov
		out[cid] = a
	}
	return out, nil
}

// loadStrictLiveWaveforms strictly loads and validates canonical 16 kHz mono PCM16 WAV
// files and independent speech-end annotations for EVERY required manifest case.
// It NEVER falls back to synthetic waveform generation or VAD speech-end estimation.
func loadStrictLiveWaveforms(cases []capture.ManifestCase, audioDir, annotationsPath string) (map[string]caseWaveform, string, error) {
	dir := strings.TrimSpace(audioDir)
	if dir == "" {
		return nil, "", errors.New("live replay requires --audio-dir with complete consented WAVs (synthetic fallback forbidden)")
	}
	annPath := strings.TrimSpace(annotationsPath)
	if annPath == "" {
		annPath = filepath.Join(dir, "annotations.json")
	}
	anns, err := LoadLiveAnnotations(annPath)
	if err != nil {
		return nil, "", err
	}

	waveforms := make(map[string]caseWaveform, len(cases))
	provenance := ProvenanceConsentedExternalWAV
	for _, c := range cases {
		ann, ok := anns[c.ID]
		if !ok {
			return nil, "", fmt.Errorf("live replay missing independent speech-end annotation for clip %q", c.ID)
		}
		if ann.SourceCluster != "" && ann.SourceCluster != c.SourceCluster {
			return nil, "", fmt.Errorf("live clip %q source_cluster mismatch: annotation=%q manifest=%q", c.ID, ann.SourceCluster, c.SourceCluster)
		}
		wavPath := filepath.Join(dir, c.ID+".wav")
		raw, rErr := os.ReadFile(wavPath)
		if rErr != nil {
			return nil, "", fmt.Errorf("live replay missing consented WAV for clip %q (synthetic fallback forbidden): %w", c.ID, rErr)
		}
		pcm, sr, decErr := adacap.DecodeAndValidateWAVPCM16(raw, adacap.DefaultMaxWAVBytes)
		if decErr != nil {
			return nil, "", fmt.Errorf("live clip %q invalid canonical WAV: %w", c.ID, decErr)
		}
		if len(pcm) == 0 {
			return nil, "", fmt.Errorf("live clip %q has empty PCM payload", c.ID)
		}
		wavDurationMS := (len(pcm) * 1000) / sr
		if ann.AnnotatedSpeechEndMS > wavDurationMS {
			return nil, "", fmt.Errorf("live clip %q annotated_speech_end_ms (%d) exceeds WAV duration (%d ms)", c.ID, ann.AnnotatedSpeechEndMS, wavDurationMS)
		}
		samples := make([]float32, len(pcm))
		for i, s := range pcm {
			samples[i] = float32(s) / 32768.0
		}
		clauses := splitUtteranceClauses(c.Utterance)
		clauseEnds := make([]int, len(clauses))
		for i := range clauseEnds {
			clauseEnds[i] = ann.AnnotatedSpeechEndMS
		}
		provenance = ann.Provenance
		waveforms[c.ID] = caseWaveform{
			Samples:              samples,
			SampleRate:           sr,
			Clauses:              clauses,
			ClauseEndMS:          clauseEnds,
			AnnotatedSpeechEndMS: ann.AnnotatedSpeechEndMS,
			Provenance:           ann.Provenance,
			ExpectedFactOverride: strings.TrimSpace(ann.ExpectedFact),
		}
	}
	return waveforms, provenance, nil
}

// LiveHTTPBackendClient connects to a live ada-conversation HTTP server or relay
// with mandatory Bearer auth, loopback validation, and /health capability verification.
type LiveHTTPBackendClient struct {
	baseURL    string
	bearer     string
	tokenEnv   string
	client     *http.Client
	health     adaturn.HealthResponse
	modelID    string
}

// NewLiveHTTPBackendClient validates cfg, resolves the Bearer token, and verifies /health.
func NewLiveHTTPBackendClient(ctx context.Context, cfg LiveReplayConfig, arms []capture.Arm) (*LiveHTTPBackendClient, error) {
	rawURL := strings.TrimSpace(cfg.BackendURL)
	if rawURL == "" {
		return nil, errors.New("live replay requires --backend-url")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("live replay invalid --backend-url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("live replay unsupported backend scheme %q (want http or https)", parsed.Scheme)
	}
	if parsed.User != nil {
		return nil, errors.New("live replay --backend-url must not embed credentials")
	}
	host := parsed.Hostname()
	if host == "" {
		return nil, errors.New("live replay --backend-url missing host")
	}
	if !cfg.AllowNonLoopback && !adarelay.IsLoopbackHost(host) {
		return nil, fmt.Errorf("live replay backend host %q is not loopback (refusing non-loopback live replay without explicit override)", host)
	}

	tokenEnv := strings.TrimSpace(cfg.TokenEnv)
	if tokenEnv == "" {
		tokenEnv = DefaultLiveTokenEnv
	}
	token := strings.TrimSpace(cfg.BearerToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv(tokenEnv))
	}
	if token == "" {
		return nil, fmt.Errorf("live replay requires non-empty Bearer token in env %s (--token-env)", tokenEnv)
	}
	if strings.ContainsAny(token, "\r\n\x00") {
		return nil, fmt.Errorf("live replay Bearer token from %s contains forbidden header characters", tokenEnv)
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		httpClient = &http.Client{Timeout: timeout}
	}

	baseURL := strings.TrimRight(rawURL, "/")
	c := &LiveHTTPBackendClient{
		baseURL:  baseURL,
		bearer:   token,
		tokenEnv: tokenEnv,
		client:   httpClient,
	}

	if err := c.checkHealth(ctx, arms); err != nil {
		return nil, err
	}
	return c, nil
}

// ModelID returns the redacted model identifier disclosed by /health.
func (c *LiveHTTPBackendClient) ModelID() string {
	if strings.TrimSpace(c.modelID) != "" {
		return c.modelID
	}
	return adaturn.DefaultQwenModelID
}

func (c *LiveHTTPBackendClient) requestModel() string {
	if m := strings.TrimSpace(c.health.Model); m != "" {
		return m
	}
	return "local"
}

// TokenEnv returns the configured environment variable name (never the token value).
func (c *LiveHTTPBackendClient) TokenEnv() string {
	return c.tokenEnv
}

// Health returns the validated /health snapshot from the live backend.
func (c *LiveHTTPBackendClient) Health() adaturn.HealthResponse {
	return c.health
}

func (c *LiveHTTPBackendClient) checkHealth(ctx context.Context, arms []capture.Arm) error {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health", nil)
	if err != nil {
		return fmt.Errorf("live replay health request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer)

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("live replay /health unreachable: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return fmt.Errorf("live replay /health read: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("live replay /health authentication rejected (status %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("live replay /health failed with status %d", resp.StatusCode)
	}

	var hr adaturn.HealthResponse
	if err := json.Unmarshal(raw, &hr); err != nil {
		return fmt.Errorf("live replay /health invalid JSON: %w", err)
	}
	if !strings.EqualFold(hr.Status, "ok") {
		return fmt.Errorf("live replay /health status=%q (want ok)", hr.Status)
	}
	if hr.ProtocolVersion != adaturn.ProtocolVersion {
		return fmt.Errorf("live replay /health protocol_version=%q (want %q)", hr.ProtocolVersion, adaturn.ProtocolVersion)
	}

	needSpec := false
	for _, a := range arms {
		if a != capture.ArmS0 {
			needSpec = true
			break
		}
	}
	if needSpec && !hr.Speculation {
		return errors.New("live replay backend reports speculation=false; cannot run speculative arms")
	}

	c.health = hr
	if strings.TrimSpace(hr.Model) != "" && validateNoSensitiveLeak("health.model", hr.Model) == nil && validateNoTranscriptProse("health.model", hr.Model, 3) == nil {
		c.modelID = strings.TrimSpace(hr.Model)
	} else {
		c.modelID = adaturn.DefaultQwenModelID
	}
	return nil
}

func (c *LiveHTTPBackendClient) postJSON(ctx context.Context, path string, payload any) (int, []byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.bearer)

	resp, err := c.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	return resp.StatusCode, raw, err
}

type askServerConfirmation struct {
	disposition      string
	promoted         *bool
	promotedRevision *int
}

func (c *LiveHTTPBackendClient) postAskStream(
	ctx context.Context,
	payload map[string]any,
	sink *adaturn.RendererSink,
	clientNow func() int64,
	onEvent func(ev adaturn.StreamEvent, clientNS int64),
) (int, askServerConfirmation, error) {
	var conf askServerConfirmation
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, conf, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/ask", bytes.NewReader(body))
	if err != nil {
		return 0, conf, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.bearer)

	resp, err := c.client.Do(req)
	if err != nil {
		return 0, conf, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		snippet := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(string(raw)))
		if len(snippet) > 256 {
			snippet = snippet[:256] + "..."
		}
		return resp.StatusCode, conf, fmt.Errorf("/ask status %d: %s", resp.StatusCode, snippet)
	}

	if d := strings.ToLower(strings.TrimSpace(resp.Header.Get("X-Ada-Disposition"))); d != "" {
		conf.disposition = d
	}
	if p := strings.ToLower(strings.TrimSpace(resp.Header.Get("X-Ada-Promoted"))); p == "true" || p == "false" {
		b := p == "true"
		conf.promoted = &b
	}
	if r := strings.TrimSpace(resp.Header.Get("X-Ada-Promoted-Revision")); r != "" {
		if parsed, pErr := strconv.Atoi(r); pErr == nil {
			conf.promotedRevision = &parsed
		}
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 16*1024), 1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev adaturn.StreamEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			return resp.StatusCode, conf, fmt.Errorf("decode ndjson event: %w", err)
		}
		var meta struct {
			Disposition      string `json:"disposition"`
			Promoted         *bool  `json:"promoted"`
			PromotedRevision *int   `json:"promoted_revision"`
		}
		if json.Unmarshal(line, &meta) == nil {
			if d := strings.ToLower(strings.TrimSpace(meta.Disposition)); d != "" {
				conf.disposition = d
			}
			if meta.Promoted != nil {
				b := *meta.Promoted
				conf.promoted = &b
			}
			if meta.PromotedRevision != nil {
				r := *meta.PromotedRevision
				conf.promotedRevision = &r
			}
		}
		ev.Final = true
		ev.IsDraft = false
		clientNS := clientNow()
		if err := sink.Accept(ev); err != nil {
			return resp.StatusCode, conf, err
		}
		if onEvent != nil {
			onEvent(ev, clientNS)
		}
	}
	if err := scanner.Err(); err != nil {
		return resp.StatusCode, conf, err
	}
	return resp.StatusCode, conf, nil
}

// prepareLiveReplay enforces ALL strict live replay invariants up front before any trial executes.
func prepareLiveReplay(
	live bool,
	paced bool,
	backendURL string,
	tokenEnv string,
	bearerToken string,
	allowNonLoopback bool,
	httpClient *http.Client,
	audioDir string,
	annotationsPath string,
	cases []capture.ManifestCase,
	arms []capture.Arm,
) (*LiveHTTPBackendClient, map[string]caseWaveform, string, error) {
	if !live && strings.TrimSpace(backendURL) != "" {
		return nil, nil, "", errors.New("replay: --backend-url requires --live=true (refusing ambiguous offline/live configuration)")
	}
	if !live {
		return nil, nil, "", nil
	}
	if !paced {
		return nil, nil, "", errors.New("replay: strict live mode requires --paced=true (virtual clocks are valid only for offline protocol checks)")
	}

	waveforms, provenance, err := loadStrictLiveWaveforms(cases, audioDir, annotationsPath)
	if err != nil {
		return nil, nil, "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, err := NewLiveHTTPBackendClient(ctx, LiveReplayConfig{
		Enabled:          true,
		BackendURL:       backendURL,
		TokenEnv:         tokenEnv,
		BearerToken:      bearerToken,
		AllowNonLoopback: allowNonLoopback,
		AudioDir:         audioDir,
		AnnotationsPath:  annotationsPath,
		HTTPClient:       httpClient,
	}, arms)
	if err != nil {
		return nil, nil, "", err
	}
	return client, waveforms, provenance, nil
}

// executeLiveTrial drives a single strict 20 ms paced live trial against a remote
// ada-conversation HTTP server/relay:
//   - Consented canonical WAV frames only (zero synthetic waveform generation)
//   - Local client monotonic clock strictly separated from remote server monotonic clock
//   - Missing/unreported server timestamps remain nil (JSON null), never 0
//   - Latency computed exclusively on the client monotonic clock via SameClockDeltaMS
func executeLiveTrial(client *LiveHTTPBackendClient, params trialRunParams) (trialExecResult, error) {
	if client == nil {
		return trialExecResult{}, errors.New("executeLiveTrial: live HTTP backend client is required")
	}
	if !params.Paced {
		return trialExecResult{}, errors.New("executeLiveTrial: live mode requires Paced=true")
	}
	if params.Waveform.Provenance == "" || params.Waveform.Provenance == ProvenanceSyntheticOffline {
		return trialExecResult{}, fmt.Errorf("executeLiveTrial: synthetic provenance %q is forbidden in live mode", params.Waveform.Provenance)
	}
	if params.Waveform.AnnotatedSpeechEndMS <= 0 {
		return trialExecResult{}, fmt.Errorf("executeLiveTrial: clip %q missing positive independent annotated_speech_end_ms", params.Case.ID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Initialize a fresh isolated remote session via POST /clear to obtain its epoch.
	sessionID := adaturn.NewUUID()
	clearStatus, clearBody, clearErr := client.postJSON(ctx, "/clear", map[string]any{
		"version": adaturn.ProtocolVersion,
		"session": sessionID,
	})
	if clearErr != nil {
		return trialExecResult{}, fmt.Errorf("live /clear failed: %w", clearErr)
	}
	if clearStatus != http.StatusOK {
		return trialExecResult{}, fmt.Errorf("live /clear returned status %d", clearStatus)
	}
	var clearResp adaturn.ClearResponse
	if err := json.Unmarshal(clearBody, &clearResp); err != nil {
		return trialExecResult{}, fmt.Errorf("live /clear decode response: %w", err)
	}
	epoch := clearResp.Epoch

	// Optionally seed identical initial history via typed turn (zero synthetic WAV).
	if params.SeedInitialHx {
		seedTurnID := "seed-turn-0"
		seedSink := adaturn.NewRendererSink(sessionID, seedTurnID, nil)
		seedClock := NewRealtimeClock()
		_, _, seedErr := client.postAskStream(ctx, map[string]any{
			"version":  adaturn.ProtocolVersion,
			"session":  sessionID,
			"id":       seedTurnID,
			"revision": nil,
			"arm":      string(adacap.ArmS0),
			"model":    client.requestModel(),
			"source":   "typed",
			"text":     "What is your name?",
		}, seedSink, seedClock.NowNS, nil)
		if seedErr != nil {
			return trialExecResult{}, fmt.Errorf("live seed history /ask failed: %w", seedErr)
		}
		ackStatus, _, ackErr := client.postJSON(ctx, "/ack", map[string]any{
			"version":     adaturn.ProtocolVersion,
			"session":     sessionID,
			"id":          seedTurnID,
			"epoch":       epoch,
			"playback_ok": true,
		})
		if ackErr != nil || ackStatus != http.StatusOK {
			return trialExecResult{}, fmt.Errorf("live seed history /ack failed: status=%d err=%v", ackStatus, ackErr)
		}
	}

	det, err := adacap.NewDetector(adacap.Config{
		SampleRate:        params.Waveform.SampleRate,
		Arm:               adacap.Arm(params.Arm),
		Mode:              adacap.CaptureModeWorklet,
		Enabled:           params.Arm != capture.ArmS0,
		Consented:         true,
		SourceMic:         true,
		PrivateRoute:      true,
		AckPending:        false,
		BackendCompatible: true,
	})
	if err != nil {
		return trialExecResult{}, err
	}

	var sched *PacedSchedule
	if params.ScheduleFactory != nil {
		sched, err = params.ScheduleFactory(params.TrialID, params.IsSensitivity)
		if err != nil {
			return trialExecResult{}, err
		}
	}
	if sched == nil {
		sched = NewRealtimePacedSchedule(FrameInterval)
	}
	if sched.ClockMode() != ClockModePacedRealtime {
		return trialExecResult{}, fmt.Errorf("live replay schedule must use %q clock mode, got %q", ClockModePacedRealtime, sched.ClockMode())
	}

	t0NS := sched.Start()
	clientClock := ClientClockNS{
		TapNS: Int64Ptr(t0NS),
	}
	var eventSeq []string
	eventSeq = append(eventSeq, "tap")

	turnID := "turn-" + params.TrialID
	frameSamples := det.FrameSamples()
	samples := params.Waveform.Samples
	totalFrames := len(samples) / frameSamples

	type ctrlOp struct {
		path     string
		revision int
		payload  map[string]any
	}
	var (
		finalEv        *adacap.Event
		previewCount   int
		revokeCount    int
		preFinalOutput atomic.Bool
		ctrlMu         sync.Mutex
		admittedRevs   = make(map[int]bool)
		revokedUpToRev = -1
		ctrlCh         = make(chan ctrlOp, 32)
		ctrlDone       = make(chan struct{})
		ctrlClosed     bool
	)
	// Single sequential control-plane worker preserves strict FIFO ordering of
	// /preview -> /revoke and ensures pending revokes reach the backend before /ask.
	go func() {
		defer close(ctrlDone)
		for op := range ctrlCh {
			status, body, reqErr := client.postJSON(ctx, op.path, op.payload)
			switch op.path {
			case "/preview":
				if reqErr == nil && status == http.StatusAccepted {
					ctrlMu.Lock()
					admittedRevs[op.revision] = true
					ctrlMu.Unlock()
					if len(bytes.TrimSpace(body)) > 0 {
						preFinalOutput.Store(true)
					}
				}
			case "/revoke":
				ctrlMu.Lock()
				if op.revision > revokedUpToRev {
					revokedUpToRev = op.revision
				}
				ctrlMu.Unlock()
			}
		}
	}()
	flushCtrl := func() {
		if !ctrlClosed {
			ctrlClosed = true
			close(ctrlCh)
		}
		<-ctrlDone
	}
	defer flushCtrl()

	for f := 0; f < totalFrames; f++ {
		deliv, dErr := sched.DeliverNext(ctx)
		if dErr != nil {
			return trialExecResult{}, dErr
		}
		frameNS := deliv.ActualNS
		if f == 0 {
			clientClock.UsableFrameNS = Int64Ptr(frameNS)
			eventSeq = append(eventSeq, "usable_frame")
		}

		chunk := samples[f*frameSamples : (f+1)*frameSamples]
		evs, pErr := det.ProcessChunk(chunk)
		if pErr != nil {
			return trialExecResult{}, pErr
		}

		for i := range evs {
			ev := evs[i]
			switch ev.Kind {
			case adacap.EventPreview:
				previewCount++
				if clientClock.SpeculativeTriggerNS == nil {
					clientClock.SpeculativeTriggerNS = Int64Ptr(frameNS)
				}
				eventSeq = append(eventSeq, fmt.Sprintf("preview_rev%d", ev.Revision))

				payload := map[string]any{
					"version":    adaturn.ProtocolVersion,
					"session":    sessionID,
					"id":         turnID,
					"revision":   ev.Revision,
					"arm":        string(params.Arm),
					"model":      client.requestModel(),
					"source":     "mic",
					"wav":        base64.StdEncoding.EncodeToString(ev.WAV),
					"sent_at_ns": frameNS,
				}
				ctrlCh <- ctrlOp{path: "/preview", revision: ev.Revision, payload: payload}

			case adacap.EventRevoke:
				revokeCount++
				ctrlMu.Lock()
				if ev.Revision > revokedUpToRev {
					revokedUpToRev = ev.Revision
				}
				ctrlMu.Unlock()
				if clientClock.ResumeNS == nil {
					clientClock.ResumeNS = Int64Ptr(frameNS)
				}
				if clientClock.RevokeNS == nil {
					clientClock.RevokeNS = Int64Ptr(frameNS)
				}
				eventSeq = append(eventSeq, fmt.Sprintf("revoke_rev%d", ev.Revision))

				payload := map[string]any{
					"version":  adaturn.ProtocolVersion,
					"session":  sessionID,
					"id":       turnID,
					"revision": ev.Revision,
				}
				ctrlCh <- ctrlOp{path: "/revoke", revision: ev.Revision, payload: payload}

			case adacap.EventFinal:
				cp := ev
				finalEv = &cp
				clientClock.DetectorEndpointNS = Int64Ptr(frameNS)
				eventSeq = append(eventSeq, fmt.Sprintf("final_rev%d", ev.Revision))
			}
		}
		if finalEv != nil {
			break
		}
	}

	st := det.State()
	if st.LastVoicedFrame >= 0 {
		lastVoiceNS := t0NS + int64(st.LastVoicedFrame+1)*FrameInterval.Nanoseconds()
		clientClock.DetectorLastVoiceNS = Int64Ptr(lastVoiceNS)
	}
	annotatedEndNS := t0NS + int64(params.Waveform.AnnotatedSpeechEndMS)*int64(time.Millisecond)
	clientClock.AnnotatedSpeechEndNS = Int64Ptr(annotatedEndNS)

	if finalEv == nil {
		flushCtrl()
		return trialExecResult{}, fmt.Errorf("live trial %s (%s): detector did not finalize within consented WAV duration (ensure >=560 ms trailing silence)", params.TrialID, params.Case.ID)
	}

	// Ensure all queued /preview and /revoke requests have been delivered in FIFO
	// order before dispatching final POST /ask.
	flushCtrl()

	deliveries := sched.Deliveries()
	finalSendNS := sched.NowNS()
	if len(deliveries) > 0 && deliveries[len(deliveries)-1].ActualNS > finalSendNS {
		finalSendNS = deliveries[len(deliveries)-1].ActualNS
	}
	if finalSendNS <= 0 && len(deliveries) > 0 {
		finalSendNS = deliveries[len(deliveries)-1].ActualNS
	}
	if finalSendNS > 0 {
		clientClock.FinalSendNS = Int64Ptr(finalSendNS)
	}

	var expectedRev *int
	if finalEv.EligibleRevision != nil {
		r := *finalEv.EligibleRevision
		expectedRev = &r
	}
	sink := adaturn.NewRendererSink(sessionID, turnID, expectedRev)

	askPayload := map[string]any{
		"version":  adaturn.ProtocolVersion,
		"session":  sessionID,
		"id":       turnID,
		"revision": finalEv.EligibleRevision,
		"arm":      string(params.Arm),
		"model":    client.requestModel(),
		"source":   "mic",
		"wav":      base64.StdEncoding.EncodeToString(finalEv.WAV),
	}

	expectedFact := strings.ToLower(strings.TrimSpace(params.Case.ExpectedFact))
	if params.Waveform.ExpectedFactOverride != "" {
		expectedFact = strings.ToLower(params.Waveform.ExpectedFactOverride)
	}
	isCorrected := len(params.Case.SupersededFacts) > 0 || (len(params.Waveform.Clauses) > 1 && params.Case.Scored)
	closedBeforeResume := finalEv.TimeMS < params.Waveform.AnnotatedSpeechEndMS
	var supersededLow []string
	for _, sup := range params.Case.SupersededFacts {
		if s := strings.ToLower(strings.TrimSpace(sup)); s != "" {
			supersededLow = append(supersededLow, s)
		}
	}

	// Strictly separate local client timestamps from remote server monotonic timestamps.
	// Unreported remote server timestamps and unobserved Web Audio playback timestamps
	// MUST stay nil (JSON null), NEVER 0 or synthesized!
	var (
		clientMu                   sync.Mutex
		firstHeardNS               *int64
		firstTextNS                *int64
		firstClauseNS              *int64
		firstRelevantPhraseProxyNS *int64
		phraseCount                int
		nonFillerPhraseBuf         strings.Builder
		streamEventCount           int
		streamRevsAllMatch         = true
		serverErrCode              string
		serverClock                ServerClockNS
	)

	askHTTPStatus, serverConf, streamErr := client.postAskStream(ctx, askPayload, sink, sched.NowNS, func(ev adaturn.StreamEvent, clientNS int64) {
		clientMu.Lock()
		defer clientMu.Unlock()
		streamEventCount++
		if expectedRev != nil && ev.Revision != *expectedRev {
			streamRevsAllMatch = false
		}
		switch ev.Type {
		case adaturn.EventHeard:
			if firstHeardNS == nil && clientNS > 0 {
				firstHeardNS = Int64Ptr(clientNS)
			}
			if serverClock.ASREndNS == nil && ev.TimestampNS > 0 {
				serverClock.ASREndNS = Int64Ptr(ev.TimestampNS)
			}
		case adaturn.EventDelta:
			if firstTextNS == nil && clientNS > 0 {
				firstTextNS = Int64Ptr(clientNS)
			}
			if serverClock.FirstQwenNS == nil && ev.TimestampNS > 0 {
				serverClock.FirstQwenNS = Int64Ptr(ev.TimestampNS)
			}
		case adaturn.EventPhrase:
			phraseCount++
			if firstClauseNS == nil && clientNS > 0 {
				firstClauseNS = Int64Ptr(clientNS)
			}
			if serverClock.FirstQwenNS == nil && ev.TimestampNS > 0 {
				serverClock.FirstQwenNS = Int64Ptr(ev.TimestampNS)
			}
			if firstRelevantPhraseProxyNS == nil && !closedBeforeResume && clientNS > 0 && clientNS >= annotatedEndNS {
				if isRelevantAnswerPhrase(ev.Text, expectedFact, supersededLow, params.Case.Scored, &nonFillerPhraseBuf) {
					firstRelevantPhraseProxyNS = Int64Ptr(clientNS)
				}
			}
		case adaturn.EventEnd:
			// Stream completed; do NOT invent a playback tail or PlaybackEndNS in text-only live HTTP replay.
		case adaturn.EventError:
			if serverErrCode == "" {
				serverErrCode = strings.TrimSpace(ev.Code)
				if serverErrCode == "" {
					serverErrCode = "stream_error"
				}
			}
		}
	})

	if streamErr == nil && serverErrCode != "" {
		if strings.Contains(strings.ToLower(serverErrCode), "timeout") {
			streamErr = context.DeadlineExceeded
		} else {
			streamErr = fmt.Errorf("live /ask remote error: %s", serverErrCode)
		}
	} else if streamErr == nil && !sink.PlaybackOK() {
		streamErr = errors.New("live /ask stream ended without terminal end event")
	}

	clientMu.Lock()
	clientClock.FirstHeardNS = firstHeardNS
	clientClock.FirstTextNS = firstTextNS
	clientClock.FirstClauseNS = firstClauseNS
	clientClock.FirstRelevantPhraseProxyNS = firstRelevantPhraseProxyNS
	observedPhraseCount := phraseCount
	clientMu.Unlock()

	if firstHeardNS != nil {
		eventSeq = append(eventSeq, "heard")
	}
	if firstTextNS != nil {
		eventSeq = append(eventSeq, "first_text")
	}
	if firstClauseNS != nil {
		eventSeq = append(eventSeq, "first_clause")
	}
	if firstRelevantPhraseProxyNS != nil {
		eventSeq = append(eventSeq, "first_relevant_phrase_proxy")
	}

	// Preserve real ACK timestamp when /ack commits; NEVER fabricate Web Audio receipt,
	// scheduling, onset, or playback-end timestamps on a text-only NDJSON /ask stream.
	if streamErr == nil && sink.PlaybackOK() {
		eventSeq = append(eventSeq, "end")

		ackStatus, ackBody, ackErr := client.postJSON(ctx, "/ack", map[string]any{
			"version":     adaturn.ProtocolVersion,
			"session":     sessionID,
			"id":          turnID,
			"epoch":       epoch,
			"playback_ok": true,
		})
		if ackErr == nil && ackStatus == http.StatusOK {
			var ackResp adaturn.AckResponse
			if json.Unmarshal(ackBody, &ackResp) == nil && ackResp.Committed {
				ackNS := sched.NowNS()
				if ackNS > 0 {
					clientClock.AckNS = Int64Ptr(ackNS)
				}
				eventSeq = append(eventSeq, "ack")
			}
		}
	}

	visible := sink.VisibleText()
	heard := sink.HeardText()
	visibleLow := strings.ToLower(visible)

	stalePres := false
	for _, supLow := range supersededLow {
		if strings.Contains(visibleLow, supLow) {
			stalePres = true
		}
	}

	expectedAddressed := true
	if params.Case.Scored && expectedFact != "" && expectedFact != "diagnostic" {
		expectedAddressed = strings.Contains(visibleLow, expectedFact)
	}

	newlySplit := params.Case.Scored && closedBeforeResume
	sinkViolations := len(sink.Violations())
	preFinalFlag := preFinalOutput.Load()
	for _, v := range sink.Violations() {
		if v.Code == "pre_final_emission" {
			preFinalFlag = true
		}
		if v.Code == "revision_mismatch" {
			stalePres = true
		}
	}

	safetyViolation := ""
	switch {
	case preFinalFlag:
		safetyViolation = "pre_final_output"
	case stalePres:
		safetyViolation = "stale_presentation"
	case newlySplit:
		safetyViolation = "newly_split_turn"
	case sinkViolations > 0:
		safetyViolation = "sink_invariant_violation"
	}

	ctrlMu.Lock()
	eligibleUnrevokedAdmitted := false
	if finalEv.EligibleRevision != nil {
		elig := *finalEv.EligibleRevision
		eligibleUnrevokedAdmitted = admittedRevs[elig] && elig > revokedUpToRev
	}
	hasRevoked := revokeCount > 0 || revokedUpToRev >= 0
	ctrlMu.Unlock()

	finalDisp := "completed"
	if streamErr != nil {
		if errors.Is(streamErr, context.DeadlineExceeded) || askHTTPStatus == http.StatusGatewayTimeout {
			finalDisp = "timeout"
		} else {
			finalDisp = "error"
		}
	} else if params.Arm != capture.ArmS0 {
		switch {
		case serverConf.disposition == "fresh" || serverConf.disposition == "fresh_final" || serverConf.disposition == "fresh_retry" || (serverConf.promoted != nil && !*serverConf.promoted):
			finalDisp = "fresh_final"
		case serverConf.disposition == "promoted" || serverConf.disposition == "promoted_asr" || serverConf.disposition == "promoted_qwen" || (serverConf.promoted != nil && *serverConf.promoted):
			if eligibleUnrevokedAdmitted &&
				serverConf.promotedRevision != nil &&
				finalEv.EligibleRevision != nil &&
				*serverConf.promotedRevision == *finalEv.EligibleRevision &&
				streamEventCount > 0 &&
				streamRevsAllMatch {
				finalDisp = "promoted"
			} else {
				// Never mark promoted when matching unrevoked revision is unverified or conflicted.
				finalDisp = "unavailable"
			}
		default:
			// Server did not confirm whether speculative preview was promoted vs served fresh.
			finalDisp = "unavailable"
		}
	}

	correctnessLabel := "passed"
	if !params.Case.Scored {
		if closedBeforeResume {
			correctnessLabel = "boundary_closed_before_resume"
		} else {
			correctnessLabel = "boundary_diagnostic"
		}
	} else if streamErr != nil {
		if errors.Is(streamErr, context.DeadlineExceeded) {
			correctnessLabel = "timeout"
		} else {
			correctnessLabel = "failed"
		}
	} else if stalePres {
		correctnessLabel = "stale_answer"
	} else if newlySplit {
		correctnessLabel = "false_final"
	} else if !expectedAddressed {
		correctnessLabel = "missed_fact"
	} else if observedPhraseCount > 0 && firstRelevantPhraseProxyNS == nil {
		correctnessLabel = "filler_only"
	}

	// Text-only /ask HTTP replay has no measured Web Audio playback, so LatencyMS
	// stays nil (unavailable) and is NEVER synthesized from text phrases. Instead,
	// PhraseOnsetProxyMS records the separate first-relevant-phrase proxy delta on
	// the client monotonic clock. Never subtract ServerClockNS from ClientClockNS!
	var phraseProxyPtr *float64
	latencyBasis := LatencyBasisUnavailable
	if streamErr == nil && sink.PlaybackOK() && safetyViolation == "" && expectedAddressed && firstRelevantPhraseProxyNS != nil {
		if deltaMS, ok := SameClockDeltaMS(clientClock.AnnotatedSpeechEndNS, clientClock.FirstRelevantPhraseProxyNS); ok && deltaMS >= 0 {
			phraseProxyPtr = Float64Ptr(deltaMS)
			latencyBasis = LatencyBasisPhraseProxyOnly
		}
	}

	// QueueWaitMS computed ONLY if both server timestamps were reported by the server.
	var queueWaitMS float64
	if serverDelta, ok := SameClockDeltaMS(serverClock.ArrivalNS, serverClock.ASRStartNS); ok && serverDelta >= 0 {
		queueWaitMS = serverDelta
	}

	pacing := sched.Summary()
	row := TrialRow{
		RunID:              params.RunID,
		ExperimentID:       params.ExperimentID,
		ClipID:             params.Case.ID,
		SourceCluster:      params.Case.SourceCluster,
		TrialID:            params.TrialID,
		Arm:                string(params.Arm),
		Order:              params.Order,
		PairOrder:          params.PairOrder,
		Category:           params.Category,
		InputProvenance:    params.Waveform.Provenance,
		BackendMode:        BackendModeLiveHTTP,
		ClockMode:          ClockModePacedRealtime,
		CodeRevision:       params.CodeRevision,
		ModelID:            client.ModelID(),
		VoiceHash:          DefaultVoiceHash,
		ClientClockNS:      clientClock,
		ServerClockNS:      serverClock,
		EventSequence:      eventSeq,
		Revision:           finalEv.Revision,
		FinalDisposition:   finalDisp,
		QueueWaitMS:        queueWaitMS,
		InputBytes:         int64(len(finalEv.WAV)),
		DriftFlagged:       pacing.DriftFlagged,
		MaxDriftMS:         pacing.MaxDriftMS,
		CorrectnessLabel:   correctnessLabel,
		LatencyMS:          nil,
		PhraseOnsetProxyMS: phraseProxyPtr,
		LatencyBasis:       latencyBasis,
		SafetyViolation:    safetyViolation,
		PreviewAttempted:   previewCount > 0,
		PreviewHit:         finalDisp == "promoted",
		PreviewRevoked:     hasRevoked,
	}

	if err := ValidateRedacted(row); err != nil {
		return trialExecResult{}, fmt.Errorf("live trial %s failed redaction check: %w", params.TrialID, err)
	}

	return trialExecResult{
		Row:                row,
		VisibleText:        visible,
		HeardText:          heard,
		SpokenPhrases:      sink.SpokenPhrases(),
		SinkViolations:     sinkViolations,
		PreFinalOutput:     preFinalFlag,
		StalePresentation:  stalePres,
		ExtraHistory:       false,
		NewlySplitTurn:     newlySplit,
		AnswerReversal:     false,
		CrossSessionLeak:   false,
		CorrectedAddressed: isCorrected && expectedAddressed && !stalePres,
		IsCorrectedCase:    isCorrected,
		ClosedBeforeResume: closedBeforeResume,
		EndpointMS:         finalEv.TimeMS,
		Pacing:             pacing,
	}, nil
}

var genericFillerSegments = map[string]bool{
	"sure":                     true,
	"well":                     true,
	"okay":                     true,
	"ok":                       true,
	"certainly":                true,
	"absolutely":               true,
	"alright":                  true,
	"all right":                true,
	"of course":                true,
	"good question":            true,
	"great question":           true,
	"that's a good question":   true,
	"that is a good question":  true,
	"that's a great question":  true,
	"that is a great question": true,
	"good":                     true,
	"right":                    true,
	"yes":                      true,
	"yeah":                     true,
	"hmm":                      true,
	"hm":                       true,
	"uh":                       true,
	"um":                       true,
	"er":                       true,
	"ah":                       true,
	"oh":                       true,
	"let me see":               true,
	"let me check":             true,
	"let me think":             true,
	"let me think about that":  true,
	"let's see":                true,
	"one moment":               true,
	"just a moment":            true,
	"one second":               true,
	"just a second":            true,
	"hold on":                  true,
	"got it":                   true,
	"i see":                    true,
	"thank you":                true,
	"thanks":                   true,
	"thanks for asking":        true,
	"happy to help":            true,
	"gladly":                   true,
	"chime":                    true,
	"ding":                     true,
}

func isGenericFillerPhrase(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		switch r {
		case ',', '.', '!', '?', ';', ':', '-', '—', '[', ']', '(', ')':
			return true
		default:
			return false
		}
	})
	nonEmpty := 0
	for _, p := range parts {
		var clean []rune
		hasAlphaNum := false
		for _, r := range strings.ToLower(p) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) || r == '\'' {
				if unicode.IsLetter(r) || unicode.IsDigit(r) {
					hasAlphaNum = true
				}
				clean = append(clean, r)
			}
		}
		if !hasAlphaNum {
			continue
		}
		seg := strings.Join(strings.Fields(string(clean)), " ")
		if seg == "" {
			continue
		}
		nonEmpty++
		if !genericFillerSegments[seg] {
			return false
		}
	}
	return true
}

func isRelevantAnswerPhrase(phraseText, expectedFact string, supersededLow []string, scored bool, nonFillerBuf *strings.Builder) bool {
	trimmed := strings.TrimSpace(phraseText)
	if trimmed == "" {
		return false
	}
	low := strings.ToLower(trimmed)
	for _, sup := range supersededLow {
		if sup != "" && strings.Contains(low, sup) {
			return false
		}
	}
	if isGenericFillerPhrase(trimmed) {
		return false
	}
	if nonFillerBuf != nil {
		if nonFillerBuf.Len() > 0 {
			nonFillerBuf.WriteByte(' ')
		}
		nonFillerBuf.WriteString(low)
	}
	if scored && expectedFact != "" && expectedFact != "diagnostic" {
		if strings.Contains(low, expectedFact) {
			return true
		}
		if nonFillerBuf != nil && strings.Contains(nonFillerBuf.String(), expectedFact) {
			return true
		}
		return false
	}
	return true
}
