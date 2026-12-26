package replay

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	adacap "github.com/WillBeebe/ada-conversation/capture"
	adaf1 "github.com/WillBeebe/ada-conversation/f1"
	adaf2 "github.com/WillBeebe/ada-conversation/f2"
	adarelay "github.com/WillBeebe/ada-conversation/relay"
	adaturn "github.com/WillBeebe/ada-conversation/turn"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/f1"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/f2"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/turn"
)

type v02NormalizedEvent struct {
	Seq      int               `json:"seq"`
	Type     adaturn.EventType `json:"type"`
	Revision int               `json:"revision"`
	Text     string            `json:"text,omitempty"`
	Code     string            `json:"code,omitempty"`
	Final    bool              `json:"final"`
	IsDraft  bool              `json:"is_draft"`
}

type v02NormalizedOutcome struct {
	Events         []v02NormalizedEvent `json:"events"`
	FinalType      adaturn.EventType    `json:"final_type,omitempty"`
	FinalText      string               `json:"final_text,omitempty"`
	HistoryLen     int                  `json:"history_len"`
	TelDisposition string               `json:"tel_disposition"`
	TelErrorCode   string               `json:"tel_error_code,omitempty"`
}

type v02BlockingCancelLLM struct {
	started chan struct{}
	once    sync.Once
}

func (l *v02BlockingCancelLLM) ModelID() string { return adaturn.DefaultQwenModelID }

func (l *v02BlockingCancelLLM) Stream(ctx context.Context, req adaturn.LLMRequest, emit func(string) error) (adaturn.LLMResult, error) {
	l.once.Do(func() { close(l.started) })
	<-ctx.Done()
	return adaturn.LLMResult{}, ctx.Err()
}

func normalizeV02Events(in []adaturn.StreamEvent) ([]v02NormalizedEvent, adaturn.EventType, string) {
	out := make([]v02NormalizedEvent, 0, len(in))
	var finalType adaturn.EventType
	var text string
	for _, ev := range in {
		out = append(out, v02NormalizedEvent{
			Seq:      ev.Seq,
			Type:     ev.Type,
			Revision: ev.Revision,
			Text:     ev.Text,
			Code:     ev.Code,
			Final:    ev.Final,
			IsDraft:  ev.IsDraft,
		})
		if ev.Type == adaturn.EventPhrase || ev.Type == adaturn.EventDelta {
			text += ev.Text
		}
		finalType = ev.Type
	}
	return out, finalType, text
}

func TestV02BindingsAndLabReplayParityAndCancellation(t *testing.T) {
	// 1. Verify Labs bindings mirror exact frozen ada-conversation policy digests.
	if capture.PolicySourceSHA256() != adacap.PolicySourceSHA256() {
		t.Fatalf("capture PolicySourceSHA256 mismatch: labs=%s ref=%s", capture.PolicySourceSHA256(), adacap.PolicySourceSHA256())
	}
	if f1.PolicySourceSHA256() != adaf1.PolicySourceSHA256() {
		t.Fatalf("f1 PolicySourceSHA256 mismatch: labs=%s ref=%s", f1.PolicySourceSHA256(), adaf1.PolicySourceSHA256())
	}
	if f2.PolicySourceSHA256() != adaf2.PolicySourceSHA256() {
		t.Fatalf("f2 PolicySourceSHA256 mismatch: labs=%s ref=%s", f2.PolicySourceSHA256(), adaf2.PolicySourceSHA256())
	}
	if turn.PolicySourceSHA256() != adaturn.PolicySourceSHA256() {
		t.Fatalf("turn PolicySourceSHA256 mismatch: labs=%s ref=%s", turn.PolicySourceSHA256(), adaturn.PolicySourceSHA256())
	}

	tag := "v02-parity-turn"
	wav := adaturn.MakeSyntheticWAV(tag, 420)
	turnID := "00000000-0000-4000-8000-000000000101"

	// 2. Reference ada-conversation runtime.
	refClk := adaturn.NewVirtualClock(1_000_000_000)
	refCfg := adaturn.DefaultEngineConfig()
	refCfg.Clock = refClk
	refCfg.ASR = adaturn.NewFakeWhisper(refClk)
	refCfg.LLM = adaturn.NewFakeQwen(refClk)
	refEng, err := adaturn.NewEngineChecked(refCfg)
	if err != nil {
		t.Fatalf("ref NewEngineChecked: %v", err)
	}
	defer refEng.Close()
	refSID, refEpoch, _ := refEng.NewSession("parity-user")
	refEng.SetF2Readiness(refSID, true, nil)

	var refEvents []adaturn.StreamEvent
	refTel, err := refEng.Ask(t.Context(), adaturn.AskRequest{
		Version:   adaturn.ProtocolVersion,
		UserID:    "parity-user",
		SessionID: refSID,
		TurnID:    turnID,
		Source:    "mic",
		WAV:       wav,
		Hint:      tag,
	}, func(ev adaturn.StreamEvent) error {
		refEvents = append(refEvents, ev)
		return nil
	})
	if err != nil {
		t.Fatalf("ref Ask: %v", err)
	}
	if _, err := refEng.MarkPresented(adaturn.PresentedRequest{
		Version:   adaturn.ProtocolVersion,
		SessionID: refSID,
		TurnID:    turnID,
		Epoch:     refEpoch,
	}); err != nil {
		t.Fatalf("ref MarkPresented: %v", err)
	}
	if _, err := refEng.Ack(adaturn.AckRequest{
		Version:    adaturn.ProtocolVersion,
		SessionID:  refSID,
		TurnID:     turnID,
		Epoch:      refEpoch,
		PlaybackOK: true,
	}); err != nil {
		t.Fatalf("ref Ack: %v", err)
	}
	refNormEv, refFinal, refText := normalizeV02Events(refEvents)
	refOutcome := v02NormalizedOutcome{
		Events:         refNormEv,
		FinalType:      refFinal,
		FinalText:      refText,
		HistoryLen:     len(refEng.History(refSID)),
		TelDisposition: refTel.Disposition,
		TelErrorCode:   refTel.ErrorCode,
	}

	// 3. Labs bound runtime (cogitamus/ada/turn Engine + replay.LiveHTTPBackendClient).
	labClk := turn.NewVirtualClock(1_000_000_000)
	labCfg := turn.DefaultEngineConfig()
	labCfg.F2Enabled = false // Allow HTTP /clear session setup matching live_replay flow.
	labCfg.Clock = labClk
	labCfg.ASR = turn.NewFakeWhisper(labClk)
	labCfg.LLM = turn.NewFakeQwen(labClk)
	labEng, err := turn.NewEngineChecked(labCfg)
	if err != nil {
		t.Fatalf("labs NewEngineChecked: %v", err)
	}
	defer labEng.Close()

	const tok = "labs-v02-parity-token"
	srv := turn.NewServer(labEng)
	authHandler := adarelay.BearerAuthMiddleware(tok, srv)
	ts := httptest.NewServer(authHandler)
	defer ts.Close()

	client, err := NewLiveHTTPBackendClient(t.Context(), LiveReplayConfig{
		Enabled:     true,
		BackendURL:  ts.URL,
		BearerToken: tok,
	}, []capture.Arm{capture.ArmS0})
	if err != nil {
		t.Fatalf("NewLiveHTTPBackendClient: %v", err)
	}

	labSID := turn.NewUUID()
	clearStatus, clearRaw, err := client.postJSON(t.Context(), "/clear", map[string]any{
		"version": turn.ProtocolVersion,
		"session": labSID,
	})
	if err != nil || clearStatus != http.StatusOK {
		t.Fatalf("labs /clear status=%d err=%v body=%s", clearStatus, err, clearRaw)
	}

	var labEvents []adaturn.StreamEvent
	sink := turn.NewRendererSink(labSID, turnID, nil)
	askStatus, _, err := client.postAskStream(t.Context(), map[string]any{
		"version": turn.ProtocolVersion,
		"session": labSID,
		"id":      turnID,
		"arm":     string(capture.ArmS0),
		"model":   turn.DefaultQwenModelID,
		"source":  "mic",
		"wav":     base64.StdEncoding.EncodeToString(wav),
		"hint":    tag,
	}, sink, labClk.NowNS, func(ev adaturn.StreamEvent, _ int64) {
		labEvents = append(labEvents, ev)
	})
	if err != nil || askStatus != http.StatusOK {
		t.Fatalf("labs postAskStream status=%d err=%v", askStatus, err)
	}
	info, _ := labEng.SessionInfo(labSID)
	presStatus, _, err := client.postJSON(t.Context(), "/presented", map[string]any{
		"version": turn.ProtocolVersion,
		"session": labSID,
		"id":      turnID,
		"epoch":   info.Epoch,
		"intent":  "",
	})
	if err != nil || presStatus != http.StatusNoContent {
		t.Fatalf("labs /presented status=%d err=%v", presStatus, err)
	}
	ackStatus, _, err := client.postJSON(t.Context(), "/ack", map[string]any{
		"version":     turn.ProtocolVersion,
		"session":     labSID,
		"id":          turnID,
		"epoch":       info.Epoch,
		"playback_ok": true,
	})
	if err != nil || ackStatus != http.StatusOK {
		t.Fatalf("labs /ack status=%d err=%v", ackStatus, err)
	}
	labTel, ok := labEng.LastTelemetry(labSID, turnID)
	if !ok {
		t.Fatal("missing labs telemetry")
	}
	if err := turn.AuditTurnTelemetry(labTel, tok); err != nil {
		t.Fatalf("labs AuditTurnTelemetry: %v", err)
	}
	labNormEv, labFinal, labText := normalizeV02Events(labEvents)
	labOutcome := v02NormalizedOutcome{
		Events:         labNormEv,
		FinalType:      labFinal,
		FinalText:      labText,
		HistoryLen:     len(labEng.History(labSID)),
		TelDisposition: labTel.Disposition,
		TelErrorCode:   labTel.ErrorCode,
	}
	if !reflect.DeepEqual(labOutcome, refOutcome) {
		t.Fatalf("Labs bound replay diverged from reference runtime:\nlabs=%+v\nref=%+v", labOutcome, refOutcome)
	}

	// 4. Cancellation parity: Reference Engine vs Labs bound Engine + replay client.
	cancelTag := "v02-cancel-parity"
	cancelWAV := adaturn.MakeSyntheticWAV(cancelTag, 380)
	cancelTurnID := "00000000-0000-4000-8000-000000000202"

	refCancelLLM := &v02BlockingCancelLLM{started: make(chan struct{})}
	refCCfg := adaturn.DefaultEngineConfig()
	refCCfg.Clock = adaturn.NewRealClock()
	refCCfg.ASR = adaturn.NewFakeWhisper(refCCfg.Clock)
	refCCfg.LLM = refCancelLLM
	refCEng, _ := adaturn.NewEngineChecked(refCCfg)
	defer refCEng.Close()
	refCSID, _, _ := refCEng.NewSession("cancel-user")
	refCEng.SetF2Readiness(refCSID, true, nil)

	rCtx, rCancel := context.WithCancel(t.Context())
	rResCh := make(chan struct {
		tel adaturn.TurnTelemetry
		err error
	}, 1)
	go func() {
		tel, err := refCEng.Ask(rCtx, adaturn.AskRequest{
			Version:   adaturn.ProtocolVersion,
			SessionID: refCSID,
			TurnID:    cancelTurnID,
			Source:    "mic",
			WAV:       cancelWAV,
			Hint:      cancelTag,
		}, func(adaturn.StreamEvent) error { return nil })
		rResCh <- struct {
			tel adaturn.TurnTelemetry
			err error
		}{tel, err}
	}()
	<-refCancelLLM.started
	rCancel()
	rRes := <-rResCh

	labCancelLLM := &v02BlockingCancelLLM{started: make(chan struct{})}
	labCCfg := turn.DefaultEngineConfig()
	labCCfg.Clock = turn.NewRealClock()
	labCCfg.ASR = turn.NewFakeWhisper(labCCfg.Clock)
	labCCfg.LLM = labCancelLLM
	labCEng, _ := turn.NewEngineChecked(labCCfg)
	defer labCEng.Close()
	labCSID, _, _ := labCEng.NewSession("cancel-user")
	labCEng.SetF2Readiness(labCSID, true, nil)

	lCtx, lCancel := context.WithCancel(t.Context())
	lResCh := make(chan struct {
		tel turn.TurnTelemetry
		err error
	}, 1)
	go func() {
		tel, err := labCEng.Ask(lCtx, turn.AskRequest{
			Version:   turn.ProtocolVersion,
			SessionID: labCSID,
			TurnID:    cancelTurnID,
			Source:    "mic",
			WAV:       cancelWAV,
			Hint:      cancelTag,
		}, func(turn.StreamEvent) error { return nil })
		lResCh <- struct {
			tel turn.TurnTelemetry
			err error
		}{tel, err}
	}()
	<-labCancelLLM.started
	lCancel()
	lRes := <-lResCh

	if !errors.Is(rRes.err, context.Canceled) || !errors.Is(lRes.err, context.Canceled) {
		t.Fatalf("cancellation error mismatch: ref=%v labs=%v", rRes.err, lRes.err)
	}
	if len(refCEng.History(refCSID)) != 0 || len(labCEng.History(labCSID)) != 0 {
		t.Fatal("canceled turn must not commit to session history")
	}
	if rRes.tel.Disposition != lRes.tel.Disposition || rRes.tel.ErrorCode != lRes.tel.ErrorCode {
		t.Fatalf("cancellation telemetry mismatch: ref=(%s,%s) labs=(%s,%s)",
			rRes.tel.Disposition, rRes.tel.ErrorCode, lRes.tel.Disposition, lRes.tel.ErrorCode)
	}
}
