package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/WillBeebe/catena-labs/nectere/cogito-continuum/lab/clips"
)

// The library belongs to one lab owner, independent of the temporary rooms.
// It exists only on hosts with an explicitly configured private directory.
type clipArchive struct {
	store      *clips.Store
	marker     string
	mu         sync.Mutex
	paused     bool
	generation uint64
}

type clipCapture struct {
	started      time.Time
	generation   uint64
	raw          []byte
	first        string
	firstAudioMS int
}

type clipStatus struct {
	Enabled    bool `json:"enabled"`
	Total      int  `json:"total"`
	Pending    int  `json:"pending"`
	Limit      int  `json:"limit"`
	SaveFailed bool `json:"saveFailed,omitempty"`
}

func openClipArchive(dir string) (*clipArchive, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("expected an absolute path for the clip library")
	}
	store, err := clips.Open(dir)
	if err != nil {
		return nil, err
	}
	a := &clipArchive{store: store, marker: filepath.Join(dir, ".paused")}
	_, err = os.Lstat(a.marker)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		store.Close()
		return nil, err
	}
	a.paused = err == nil
	return a, nil
}

func (a *clipArchive) begin() *clipCapture {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.paused {
		return nil
	}
	return &clipCapture{started: time.Now().UTC(), generation: a.generation}
}

// Only a completed microphone turn reaches here. A pause or clear from
// another tab also invalidates a recording that was already in progress.
func (a *clipArchive) finish(c *clipCapture, preview string, p update) *clipStatus {
	meta := clips.Clip{RecordedAt: c.started, Transcript: p.Transcript, Preview: preview, Recognizer: p.Recognizer,
		FirstPreview: c.first, FirstAudioMS: c.firstAudioMS,
		Reasons: reviewReasons(c.raw, p.Voiced, preview, p.Transcript)}
	// Both decoders can make the same mistake on a brief isolated word.
	if words := reviewWords(p.Transcript); len(meta.Reasons) == 0 && len(words) == 1 &&
		p.AudioMS-p.Quiet <= 650 && words[0] != "yes" && words[0] != "no" {
		meta.Reasons = append(meta.Reasons, "Very short utterance")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var err error
	if !a.paused && c.generation == a.generation {
		_, err = a.store.Save(meta, c.raw)
	}
	state := a.status(a.store.List())
	// Disk trouble must not turn an already completed fact into a retry.
	state.SaveFailed = err != nil
	return &state
}

func (a *clipArchive) status(list []clips.Clip) clipStatus {
	state := clipStatus{Enabled: !a.paused, Total: len(list), Limit: clips.Limit}
	for _, c := range list {
		if c.Status == "pending" && len(c.Reasons) > 0 {
			state.Pending++
		}
	}
	return state
}

func (a *clipArchive) setEnabled(enable bool) error {
	if enable == !a.paused {
		return nil
	}
	if enable {
		if err := os.Remove(a.marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		a.paused = false
		return nil
	}
	a.paused = true
	a.generation++
	f, err := os.OpenFile(a.marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func (a *clipArchive) register(mux *http.ServeMux) {
	for _, path := range []string{"/clips", "/clips/status", "/clips/audio", "/clips/label", "/clips/delete", "/clips/clear", "/clips/collection"} {
		mux.HandleFunc("POST "+path, a.serve)
	}
}

func (a *clipArchive) serve(w http.ResponseWriter, r *http.Request) {
	// The lab's host, identity, origin and custom-header checks run before
	// this handler. No audio files or transcripts are served as static assets.
	var req struct {
		ID, Status, Label string
		Enabled           *bool
		Confirm           bool
	}
	path := r.URL.Path
	if path != "/clips" && path != "/clips/status" {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Invalid clip request.", 400)
			return
		}
	}
	if path == "/clips/audio" {
		data, err := a.store.WAV(req.ID)
		if err != nil {
			clipFailure(w, err)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		w.Write(data)
		return
	}
	a.mu.Lock()
	var err error
	switch path {
	case "/clips/collection":
		if req.Enabled == nil {
			err = clips.ErrInvalid
		} else {
			err = a.setEnabled(*req.Enabled)
		}
	case "/clips/clear":
		if !req.Confirm {
			err = clips.ErrInvalid
		} else {
			a.generation++
			err = a.store.Clear()
		}
	case "/clips/delete":
		err = a.store.Delete(req.ID)
	case "/clips/label":
		_, err = a.store.Label(req.ID, req.Status, req.Label)
	}
	list := a.store.List()
	state := a.status(list)
	a.mu.Unlock()
	if err != nil {
		clipFailure(w, err)
		return
	}
	if path == "/clips/status" || path == "/clips/collection" {
		jsonReply(w, state)
		return
	}
	jsonReply(w, struct {
		clipStatus
		Clips []clips.Clip `json:"clips"`
	}{state, list})
}

func clipFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		http.Error(w, "This clip is no longer available.", 404)
	case errors.Is(err, clips.ErrInvalid):
		http.Error(w, "Check the label or clip selection.", 400)
	default:
		http.Error(w, "Could not update the private clip library. Check the storage settings.", 500)
	}
}
