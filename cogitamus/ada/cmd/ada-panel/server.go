package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	adarelay "github.com/WillBeebe/ada-conversation/relay"
)

const maxPanelBodyBytes = 64 * 1024

// PanelServerConfig configures the loopback-only operator listen-panel HTTP server.
type PanelServerConfig struct {
	PairSession *PairPanelSession
	B1Session   *B1PanelSession
	OutDir      string
}

// ValidateLoopbackAddr verifies that addr resolves strictly to a loopback host
// (127.0.0.1, localhost, or ::1) and refuses wildcard or non-loopback bindings.
func ValidateLoopbackAddr(addr string) (string, error) {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return "", errors.New("listen-panel: --addr is required (loopback only, e.g. 127.0.0.1:8788)")
	}
	host, port, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", fmt.Errorf("listen-panel: invalid --addr %q: %w", trimmed, err)
	}
	if host == "" {
		return "", fmt.Errorf("listen-panel: refusing wildcard bind %q (loopback host required)", trimmed)
	}
	if !adarelay.IsLoopbackHost(host) {
		return "", fmt.Errorf("listen-panel: refusing non-loopback bind host %q (loopback-only policy)", host)
	}
	if strings.TrimSpace(port) == "" {
		return "", fmt.Errorf("listen-panel: missing port in --addr %q", trimmed)
	}
	return net.JoinHostPort(host, port), nil
}

// ListenLoopback binds a TCP listener strictly on a loopback address.
func ListenLoopback(addr string) (net.Listener, error) {
	norm, err := ValidateLoopbackAddr(addr)
	if err != nil {
		return nil, err
	}
	return net.Listen("tcp", norm)
}

// NewPanelHandler builds the pure-Go loopback HTTP handler serving the Fari-styled
// blind listening panel UI, B1 annotation UI, and strictly blinded JSON/audio APIs.
func NewPanelHandler(cfg PanelServerConfig) (http.Handler, error) {
	if cfg.PairSession == nil && cfg.B1Session == nil {
		return nil, errors.New("listen-panel: either PairSession or B1Session is required")
	}
	if cfg.PairSession != nil && cfg.B1Session != nil {
		return nil, errors.New("listen-panel: configure either PairSession or B1Session per server instance")
	}
	mux := http.NewServeMux()
	h := &panelHTTPHandler{cfg: cfg}
	mux.HandleFunc("GET /", h.handleIndex)
	mux.HandleFunc("GET /style.css", h.handleStyleCSS)
	mux.HandleFunc("GET /api/session", h.handleSession)
	mux.HandleFunc("GET /api/audio/{pair_code}/{slot}", h.handleAudio)
	mux.HandleFunc("POST /api/vote", h.handleVote)
	mux.HandleFunc("POST /api/b1/annotate", h.handleB1Annotate)
	mux.HandleFunc("POST /api/finalize", h.handleFinalize)
	return loopbackGuardMiddleware(mux), nil
}

type panelHTTPHandler struct {
	cfg PanelServerConfig
}

func loopbackGuardMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self' 'unsafe-inline'; media-src 'self'")

		if r.Host != "" {
			host := r.Host
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
			if !adarelay.IsLoopbackHost(host) {
				http.Error(w, "loopback host required", http.StatusForbidden)
				return
			}
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !adarelay.IsLoopbackHost(u.Hostname()) {
				http.Error(w, "loopback origin required", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (h *panelHTTPHandler) handleStyleCSS(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = io.WriteString(w, panelStyleCSS)
}

func (h *panelHTTPHandler) handleSession(w http.ResponseWriter, _ *http.Request) {
	if h.cfg.PairSession != nil {
		resp := struct {
			Mode              string            `json:"mode"`
			StudyID           string            `json:"study_id"`
			RunID             string            `json:"run_id"`
			RequiredListeners int               `json:"required_listeners"`
			TiesExcluded      bool              `json:"ties_excluded"`
			RequireD4Notes    bool              `json:"require_d4_notes"`
			Pairs             []BlindedPairView `json:"pairs"`
		}{
			Mode:              "pair_ab_tie",
			StudyID:           h.cfg.PairSession.manifest.StudyID,
			RunID:             h.cfg.PairSession.manifest.RunID,
			RequiredListeners: h.cfg.PairSession.manifest.RequiredListeners,
			TiesExcluded:      true,
			RequireD4Notes:    h.cfg.PairSession.manifest.StudyID == StudyD4,
			Pairs:             h.cfg.PairSession.BlindedPairs(),
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	resp := struct {
		Mode    string              `json:"mode"`
		StudyID string              `json:"study_id"`
		RunID   string              `json:"run_id"`
		Items   []B1BlindedItemView `json:"items"`
	}{
		Mode:    "b1_annotation",
		StudyID: h.cfg.B1Session.manifest.StudyID,
		RunID:   h.cfg.B1Session.manifest.RunID,
		Items:   h.cfg.B1Session.BlindedItems(),
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *panelHTTPHandler) handleAudio(w http.ResponseWriter, r *http.Request) {
	if h.cfg.PairSession == nil {
		http.Error(w, "audio endpoint available only for pairwise listening studies", http.StatusNotFound)
		return
	}
	pairCode := r.PathValue("pair_code")
	slot := r.PathValue("slot")
	wav, err := h.cfg.PairSession.AudioSlotBytes(pairCode, slot)
	if err != nil {
		http.Error(w, "audio slot unavailable", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=\"%s-%s.wav\"", sanitizeHeaderToken(pairCode), sanitizeHeaderToken(strings.ToUpper(slot))))
	_, _ = w.Write(wav)
}

func (h *panelHTTPHandler) handleVote(w http.ResponseWriter, r *http.Request) {
	if h.cfg.PairSession == nil {
		http.Error(w, "vote endpoint available only for pairwise listening studies", http.StatusBadRequest)
		return
	}
	var input PairVoteInput
	if err := decodeStrictJSON(r.Body, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := h.cfg.PairSession.SubmitVote(input); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrSessionFinalized) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "recorded",
		"pair_code": input.PairCode,
	})
}

func (h *panelHTTPHandler) handleB1Annotate(w http.ResponseWriter, r *http.Request) {
	if h.cfg.B1Session == nil {
		http.Error(w, "b1 annotate endpoint available only for B1 annotation sessions", http.StatusBadRequest)
		return
	}
	var input B1AnnotationInput
	if err := decodeStrictJSON(r.Body, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := h.cfg.B1Session.SubmitAnnotation(input); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrSessionFinalized) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "recorded",
		"item_code": input.ItemCode,
	})
}

func (h *panelHTTPHandler) handleFinalize(w http.ResponseWriter, _ *http.Request) {
	outDir := strings.TrimSpace(h.cfg.OutDir)

	if h.cfg.PairSession != nil {
		sc, prog, complete, err := h.cfg.PairSession.Finalize(outDir)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if !complete {
			// Strictly blinded progress only while incomplete; never expose seed, arms, or tallies.
			writeJSON(w, http.StatusConflict, prog)
			return
		}
		writeJSON(w, http.StatusOK, sc)
		return
	}

	sc, prog, complete, err := h.cfg.B1Session.Finalize(outDir)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !complete {
		// Strictly blinded progress only while incomplete; never expose seed, arms, or cut timings.
		writeJSON(w, http.StatusConflict, prog)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (h *panelHTTPHandler) handleIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if h.cfg.PairSession != nil {
		data := struct {
			StudyID        string
			RunID          string
			RequireD4Notes bool
			PairCount      int
		}{
			StudyID:        h.cfg.PairSession.manifest.StudyID,
			RunID:          h.cfg.PairSession.manifest.RunID,
			RequireD4Notes: h.cfg.PairSession.manifest.StudyID == StudyD4,
			PairCount:      len(h.cfg.PairSession.pairs),
		}
		var buf bytes.Buffer
		if err := pairPanelHTMLTmpl.Execute(&buf, data); err != nil {
			http.Error(w, "render error", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(buf.Bytes())
		return
	}

	data := struct {
		StudyID   string
		RunID     string
		ItemCount int
	}{
		StudyID:   h.cfg.B1Session.manifest.StudyID,
		RunID:     h.cfg.B1Session.manifest.RunID,
		ItemCount: len(h.cfg.B1Session.items),
	}
	var buf bytes.Buffer
	if err := b1PanelHTMLTmpl.Execute(&buf, data); err != nil {
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(buf.Bytes())
}

func decodeStrictJSON(r io.Reader, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r, maxPanelBodyBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxPanelBodyBytes {
		return errors.New("request body too large")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON body")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "encode error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func sanitizeHeaderToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "slot"
	}
	return b.String()
}

var pairPanelHTMLTmpl = template.Must(template.New("pair_panel").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Ada Operator Blind Panel · {{.StudyID}}</title>
  <link rel="stylesheet" href="/style.css">
</head>
<body>
  <main class="panel-shell">
    <header class="panel-header">
      <div>
        <h1 class="panel-title">Ada Blind Listening Panel · {{.StudyID}}</h1>
        <p class="panel-subtitle">Loopback-only 3-listener matched-loudness randomized A/B/Tie evaluation (ties excluded from wins)</p>
      </div>
      <div class="panel-badges">
        <span class="panel-badge is-ok">Run {{.RunID}}</span>
        <span class="panel-badge">{{.PairCount}} Pairs</span>
        <span class="panel-badge is-warn">Blinded · A/B/Tie</span>
      </div>
    </header>
    <section class="panel-card">
      <div class="panel-field">
        <label for="listenerId">Opaque Listener ID (e.g. L1, L2, L3 — no personal names)</label>
        <input id="listenerId" class="panel-input" type="text" value="L1" autocomplete="off">
      </div>
      <div id="pairContainer"></div>
      <div class="panel-controls">
        <button id="prevBtn" class="panel-btn" type="button">Previous</button>
        <button id="nextBtn" class="panel-btn" type="button">Next</button>
        <button id="saveBtn" class="panel-btn is-primary" type="button">Save Rating</button>
        <button id="finalizeBtn" class="panel-btn" type="button">Compute &amp; Save Redacted Scorecard</button>
        <span id="statusText" class="panel-status">Loading blinded session...</span>
      </div>
    </section>
  </main>
  <script>
  (function() {
    let pairs = [];
    let idx = 0;
    let requireD4 = {{if .RequireD4Notes}}true{{else}}false{{end}};
    const container = document.getElementById("pairContainer");
    const statusText = document.getElementById("statusText");

    function render() {
      if (!pairs.length) { container.textContent = "No pairs loaded."; return; }
      const p = pairs[idx];
      container.innerHTML = "";
      const head = document.createElement("h2");
      head.textContent = p.pair_code + " (" + (idx + 1) + " / " + pairs.length + ")";
      container.appendChild(head);

      const grid = document.createElement("div");
      grid.className = "panel-grid";
      ["A", "B"].forEach(function(slot) {
        const box = document.createElement("div");
        box.className = "panel-slot";
        const lbl = document.createElement("div");
        lbl.className = "panel-slot-label";
        lbl.textContent = "Sample " + slot;
        box.appendChild(lbl);
        if (p.has_audio) {
          const aud = document.createElement("audio");
          aud.className = "panel-audio";
          aud.controls = true;
          aud.src = slot === "A" ? p.audio_url_a : p.audio_url_b;
          box.appendChild(aud);
        }
        const txt = slot === "A" ? p.text_a : p.text_b;
        if (txt) {
          const pre = document.createElement("div");
          pre.textContent = txt;
          box.appendChild(pre);
        }
        const sel = document.createElement("select");
        sel.id = "int_" + slot;
        sel.className = "panel-select";
        sel.innerHTML = '<option value="pass">Critical-word intelligibility: Pass</option><option value="error">Critical-word intelligibility: Error</option>';
        box.appendChild(sel);

        if (requireD4) {
          const hSel = document.createElement("select");
          hSel.id = "harsh_" + slot;
          hSel.className = "panel-select";
          hSel.innerHTML = '<option value="none">Harshness: None</option><option value="mild">Harshness: Mild</option><option value="moderate">Harshness: Moderate</option><option value="severe">Harshness: Severe</option>';
          box.appendChild(hSel);
          const fSel = document.createElement("select");
          fSel.id = "fatigue_" + slot;
          fSel.className = "panel-select";
          fSel.innerHTML = '<option value="none">Fatigue: None</option><option value="mild">Fatigue: Mild</option><option value="moderate">Fatigue: Moderate</option><option value="severe">Fatigue: Severe</option>';
          box.appendChild(fSel);
        }
        grid.appendChild(box);
      });
      container.appendChild(grid);

      const pref = document.createElement("div");
      pref.className = "panel-field";
      pref.innerHTML = '<label for="choiceSel">Blinded Preference (ties excluded from wins)</label><select id="choiceSel" class="panel-select"><option value="A">Prefer Sample A</option><option value="B">Prefer Sample B</option><option value="tie">Tie (no clear preference)</option></select>';
      container.appendChild(pref);

      if (requireD4) {
        const notes = document.createElement("div");
        notes.className = "panel-grid";
        notes.innerHTML = '<div class="panel-field"><label for="harshNote">Separate D4 Harshness Note (redacted, optional)</label><input id="harshNote" class="panel-input" type="text" maxlength="160"></div><div class="panel-field"><label for="fatigueNote">Separate D4 Fatigue Note (redacted, optional)</label><input id="fatigueNote" class="panel-input" type="text" maxlength="160"></div>';
        container.appendChild(notes);
      }
    }

    fetch("/api/session").then(r => r.json()).then(data => {
      pairs = data.pairs || [];
      statusText.textContent = "Loaded " + pairs.length + " blinded pairs.";
      render();
    });

    document.getElementById("prevBtn").onclick = function() { if (idx > 0) { idx--; render(); } };
    document.getElementById("nextBtn").onclick = function() { if (idx + 1 < pairs.length) { idx++; render(); } };
    document.getElementById("saveBtn").onclick = function() {
      const p = pairs[idx];
      const payload = {
        listener_id: document.getElementById("listenerId").value.trim(),
        pair_code: p.pair_code,
        choice: document.getElementById("choiceSel").value,
        intelligibility_a: document.getElementById("int_A").value,
        intelligibility_b: document.getElementById("int_B").value
      };
      if (requireD4) {
        payload.harshness_a = document.getElementById("harsh_A").value;
        payload.harshness_b = document.getElementById("harsh_B").value;
        payload.fatigue_a = document.getElementById("fatigue_A").value;
        payload.fatigue_b = document.getElementById("fatigue_B").value;
        payload.harshness_note = document.getElementById("harshNote").value.trim();
        payload.fatigue_note = document.getElementById("fatigueNote").value.trim();
      }
      fetch("/api/vote", { method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(payload) })
        .then(r => r.json()).then(res => { statusText.textContent = res.error ? "Error: " + res.error : "Saved " + p.pair_code; });
    };
    document.getElementById("finalizeBtn").onclick = function() {
      fetch("/api/finalize", { method: "POST" })
        .then(r => r.json()).then(res => { statusText.textContent = res.error ? "Error: " + res.error : "Decision: " + res.decision; });
    };
  })();
  </script>
</body>
</html>
`))

var b1PanelHTMLTmpl = template.Must(template.New("b1_panel").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Ada Blinded B1 Annotation · {{.StudyID}}</title>
  <link rel="stylesheet" href="/style.css">
</head>
<body>
  <main class="panel-shell">
    <header class="panel-header">
      <div>
        <h1 class="panel-title">Ada Blinded B1 First-Meaningful-Word Annotation</h1>
        <p class="panel-subtitle">Mark the first word answering the question without seeing clause-splitter arms</p>
      </div>
      <div class="panel-badges">
        <span class="panel-badge is-ok">Run {{.RunID}}</span>
        <span class="panel-badge">{{.ItemCount}} Streams</span>
      </div>
    </header>
    <section class="panel-card">
      <div class="panel-field">
        <label for="annotatorId">Opaque Reviewer ID (e.g. R1)</label>
        <input id="annotatorId" class="panel-input" type="text" value="R1" autocomplete="off">
      </div>
      <div id="b1Container"></div>
      <div class="panel-controls">
        <button id="prevBtn" class="panel-btn" type="button">Previous</button>
        <button id="nextBtn" class="panel-btn" type="button">Next</button>
        <button id="saveBtn" class="panel-btn is-primary" type="button">Save Annotation</button>
        <button id="finalizeBtn" class="panel-btn" type="button">Compute B1 Verdict</button>
        <span id="statusText" class="panel-status">Loading blinded streams...</span>
      </div>
    </section>
  </main>
  <script>
  (function() {
    let items = [];
    let idx = 0;
    let selectedWord = 0;
    const container = document.getElementById("b1Container");
    const statusText = document.getElementById("statusText");

    function render() {
      if (!items.length) { container.textContent = "No streams loaded."; return; }
      const it = items[idx];
      selectedWord = 0;
      container.innerHTML = "";
      const head = document.createElement("h2");
      head.textContent = it.item_code + " (" + (idx + 1) + " / " + items.length + ")";
      container.appendChild(head);
      const tokens = document.createElement("div");
      tokens.className = "panel-tokens";
      (it.words || []).forEach(function(w, wi) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "panel-word-btn" + (wi === selectedWord ? " is-marked" : "");
        btn.textContent = w.token;
        btn.onclick = function() {
          selectedWord = wi;
          Array.from(tokens.children).forEach((el, k) => el.className = "panel-word-btn" + (k === wi ? " is-marked" : ""));
        };
        tokens.appendChild(btn);
      });
      container.appendChild(tokens);
      const flags = document.createElement("div");
      flags.className = "panel-controls";
      flags.innerHTML = '<label><input id="fillerChk" type="checkbox"> Filler start</label><label><input id="brokenChk" type="checkbox"> Broken number</label><label><input id="revChk" type="checkbox"> Reversed meaning</label>';
      container.appendChild(flags);
    }

    fetch("/api/session").then(r => r.json()).then(data => {
      items = data.items || [];
      statusText.textContent = "Loaded " + items.length + " blinded B1 streams.";
      render();
    });
    document.getElementById("prevBtn").onclick = function() { if (idx > 0) { idx--; render(); } };
    document.getElementById("nextBtn").onclick = function() { if (idx + 1 < items.length) { idx++; render(); } };
    document.getElementById("saveBtn").onclick = function() {
      const it = items[idx];
      fetch("/api/b1/annotate", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({
          annotator_id: document.getElementById("annotatorId").value.trim(),
          item_code: it.item_code,
          first_meaningful_word_index: selectedWord,
          has_filler_start: document.getElementById("fillerChk").checked,
          has_broken_number: document.getElementById("brokenChk").checked,
          has_reversed_meaning: document.getElementById("revChk").checked
        })
      }).then(r => r.json()).then(res => { statusText.textContent = res.error ? "Error: " + res.error : "Annotated " + it.item_code; });
    };
    document.getElementById("finalizeBtn").onclick = function() {
      fetch("/api/finalize", { method: "POST" }).then(r => r.json()).then(res => { statusText.textContent = res.error ? "Error: " + res.error : "Decision: " + res.decision; });
    };
  })();
  </script>
</body>
</html>
`))
