package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/cogito-continuum/lab/clips"
	"github.com/WillBeebe/catena-labs/nectere/cogito-continuum/voice"
)

func recordingLab(t *testing.T) (*lab, client) {
	t.Helper()
	l, c := fresh()
	a, err := openClipArchive(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.store.Close() })
	l.archive = a
	c.handler = l.handler(testHost)
	c.open(t)
	c.input = "microphone"
	c.saveClip = true
	return l, c
}

func TestMicLibraryPreservesRawAudioAndSeparatesLabels(t *testing.T) {
	l, c := recordingLab(t)
	c.start(t, "atlas")
	raw := make([]byte, 640)
	for i := 0; i < len(raw); i += 2 {
		binary.LittleEndian.PutUint16(raw[i:], 1000)
	}
	c.speech.next = voice.Partial{Text: "Their keys are in the bag", Voiced: true}
	c.post(t, "/chunk", 0, raw, 200)
	if len(l.archive.store.List()) != 0 {
		t.Fatal("saved before finish")
	}
	packet := c.feed(t, "My keys are in the bag.", 1, 0, true)
	if packet.Clips == nil || packet.Clips.Pending != 1 || packet.Clips.SaveFailed || packet.Reactions[0].Count != 1 {
		t.Fatal(packet)
	}
	entry := l.archive.store.List()[0]
	if entry.Transcript != packet.Transcript || entry.Preview != "Their keys are in the bag" ||
		entry.FirstPreview != entry.Preview || entry.FirstAudioMS != 20 || entry.Status != "pending" {
		t.Fatal(entry)
	}
	body := []byte(`{"id":"` + entry.ID + `"}`)
	w := c.post(t, "/clips/audio", 0, body, 200)
	if w.Header().Get("Content-Type") != "audio/wav" || !bytes.Equal(w.Body.Bytes()[44:], raw) {
		t.Fatal("raw microphone samples changed")
	}
	c.post(t, "/clips/label", 0, []byte(`{"id":"`+entry.ID+`","status":"corrected","label":"My keys are in the box."}`), 200)
	entry = l.archive.store.List()[0]
	if entry.Label != "My keys are in the box." || entry.Transcript != packet.Transcript {
		t.Fatal(entry)
	}
	c.saveClip = false
	c.start(t, "atlas")
	got := c.feed(t, "Where are my keys?", 0, 1, true)
	if !strings.Contains(got.Reactions[0].Answer, "bag") {
		t.Fatal("label changed memory", got)
	}
	c.post(t, "/reset", 0, nil, 200)
	if len(l.archive.store.List()) != 1 {
		t.Fatal("reset changed library")
	}
	c.post(t, "/clips/delete", 0, body, 200)
	c.post(t, "/clips/audio", 0, body, 404)
}

func TestCollectionBoundaries(t *testing.T) {
	l, c := recordingLab(t)
	// A demo or file input is never collected, even with a stray save header.
	c.input = ""
	c.start(t, "atlas")
	c.feed(t, "test", 0, 1, true)
	c.input = "microphone"
	c.saveClip = false
	c.start(t, "atlas")
	c.saveClip = true
	c.feed(t, "test", 0, 1, true)
	c.start(t, "atlas")
	c.feed(t, "test", 0, 1, false)
	c.post(t, "/cancel", 0, nil, 200)
	c.start(t, "atlas")
	c.feed(t, "test", 0, 1, false)
	c.post(t, "/clips/collection", 0, []byte(`{"enabled":false}`), 200)
	c.post(t, "/clips/collection", 0, []byte(`{"enabled":true}`), 200)
	c.feed(t, "test", 1, 0, true)
	c.start(t, "atlas")
	c.post(t, "/clips/clear", 0, []byte(`{"confirm":true}`), 200)
	c.feed(t, "test", 0, 1, true)
	if len(l.archive.store.List()) != 0 {
		t.Fatal("unexpected retained audio")
	}
	// A complete turn with no recognized text can still be labeled.
	c.start(t, "atlas")
	c.speech.next = voice.Partial{}
	p := decode[update](t, c.post(t, "/finish", 0, make([]byte, 640), 200))
	if p.Clips == nil || p.Clips.Pending != 1 || len(p.Reactions) > 0 {
		t.Fatal(p)
	}
	c.post(t, "/clips/clear", 0, []byte(`{}`), 400)
	if len(l.archive.store.List()) != 1 {
		t.Fatal("cleared without confirm")
	}
	c.post(t, "/clips/clear", 0, []byte(`{"confirm":true}`), 200)
	if len(l.archive.store.List()) != 0 {
		t.Fatal("clip survived clear")
	}
}

func TestClipOwnerAndPause(t *testing.T) {
	l, c := recordingLab(t)
	c.post(t, "/clips/collection", 0, []byte(`{"enabled":false}`), 200)
	c.start(t, "atlas")
	c.feed(t, "test", 0, 1, true)
	if len(l.archive.store.List()) > 0 {
		t.Fatal("paused library saved a clip")
	}
	l.remote = &privateOrigin{"lab.example", "owner"}
	for _, path := range []string{"/clips", "/clips/audio", "/clips/collection", "/clips/clear"} {
		req := httptest.NewRequest(http.MethodPost, "https://lab.example"+path, nil)
		req.Header.Set("Origin", "https://lab.example")
		req.Header.Set("X-Continuum", "1")
		w := httptest.NewRecorder()
		c.handler.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatalf("missing identity on %s returned %d", path, w.Code)
		}
	}
	var state struct {
		Enabled bool
		Clips   []clips.Clip
	}
	l.remote = nil
	if err := json.Unmarshal(c.post(t, "/clips", 0, nil, 200).Body.Bytes(), &state); err != nil || state.Enabled || state.Clips == nil {
		t.Fatal(state, err)
	}
}

func TestClipPauseSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	a, err := openClipArchive(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.setEnabled(false); err != nil {
		t.Fatal(err)
	}
	a.store.Close()
	b, err := openClipArchive(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.store.Close()
	if b.begin() != nil {
		t.Fatal("resumed saving after restart")
	}
	if err = b.setEnabled(true); err != nil || b.begin() == nil {
		t.Fatal("failed to resume", err)
	}
}

func TestShortUncertainTurn(t *testing.T) {
	l, c := recordingLab(t)
	c.start(t, "atlas")
	raw := make([]byte, 640*20)
	for i := 0; i < len(raw); i += 2 {
		binary.LittleEndian.PutUint16(raw[i:], 1000)
	}
	c.speech.next = voice.Partial{Text: "ivan", Voiced: true}
	c.post(t, "/chunk", 0, raw, 200)
	c.feed(t, "Ivan.", 1, 0, true)
	got := l.archive.store.List()[0]
	if len(got.Reasons) != 1 || got.Reasons[0] != "Very short utterance" {
		t.Fatal(got)
	}
}
