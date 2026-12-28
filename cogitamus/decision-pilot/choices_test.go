package main

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestIdenticalEvidence(t *testing.T) {
	hs := histories()
	if len(hs) != 384 {
		t.Fatal(len(hs))
	}
	for j := 0; j < len(hs); j += 2 {
		a, b := hs[j], hs[j+1]
		if a.key == b.key || !reflect.DeepEqual(a.obs[:64], b.obs[:64]) {
			t.Fatal(a.id)
		}
	}
	for _, c := range hs {
		rows := strings.Split(strings.TrimSpace(c.state), "\n")
		if len(c.obs) != 96 || len(rows) != 97 {
			t.Fatal(c.id)
		}
		for i, o := range c.obs {
			if int(rows[i+1][0]-'0') != o.a || (rows[i+1][2] == '1') != o.hit {
				t.Fatal(c.id)
			}
		}
	}
}
func TestPayloadIsolation(t *testing.T) {
	ts := tickets()
	if len(ts) != 300 {
		t.Fatal(len(ts))
	}
	for _, c := range append(ts, histories()...) {
		if c.q.Criteria[c.key] == "" {
			t.Fatal(c.id)
		}
		for name, p := range services {
			req := p.request(c, "test-key")
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			req.Body.Close()
			if len(body) != 3 || body["model"] != p.model || body["state"] != c.state {
				t.Fatal("unexpected fields")
			}
			want := must(json.Marshal(map[string]question{"q": c.q}))
			var canonical any
			if err := json.Unmarshal(want, &canonical); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(canonical, body["questions"]) {
				t.Fatal("wrong question")
			}
			if req.Header.Get("Authorization") != "Bearer test-key" {
				t.Fatal(name)
			}
		}
	}
}
func TestChoiceResponse(t *testing.T) {
	c := item{q: question{Criteria: map[string]string{"a": "one", "b": "two"}}}
	good := `{"answers":{"q":{"type":"choice","choice":"a","confidence":0.7,"probabilities":{"a":0.7,"b":0.3}}}}`
	a, err := decodeAnswer(strings.NewReader(good), c)
	if err != nil || a.Choice != "a" || math.Abs(a.Probabilities["a"]-.7) > 1e-6 {
		t.Fatal(a, err)
	}
	for _, bad := range []string{"{}", strings.Replace(good, "0.3", "0.5", 1), strings.Replace(good, `"a"`, `"b"`, 1), strings.Replace(good, `"b"`, `"c"`, 1)} {
		if _, err := decodeAnswer(strings.NewReader(bad), c); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestAdaReceiptAndCache(t *testing.T) {
	t.Setenv("DECISION_CACHE", t.TempDir())
	t.Setenv("ADA_API_KEY", "  mock-credential\n")
	probes := 0
	var reply string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "ada.containerlabs.io" || r.Header.Get("Authorization") != "Bearer mock-credential" || r.URL.Path != "/v1/decisions" {
			t.Error("unexpected Ada request")
		}
		probes++
		io.WriteString(w, reply)
	}))
	defer server.Close()
	p := provider{"test", server.URL + "/v1/decisions"}
	c := item{id: "mock", state: "test", q: question{Criteria: map[string]string{"a": "example"}}}
	reply = `{"model":"test","answers":{"q":{"choice":"a","probabilities":{"a":1}}},"usage":{"cost_usd":0,"cost_written_off_usd":0.0001}}`
	for _, s := range []string{strings.Replace(reply, "test", "other", 1), strings.Replace(reply, "cost_usd", "other", 1)} {
		old := reply
		reply = s
		if _, err := p.read(c, adaKey()); err == nil {
			t.Error("accepted invalid receipt")
		}
		reply = old
	}
	first := must(p.read(c, adaKey()))
	dir := os.Getenv("DECISION_CACHE")
	entries := must(os.ReadDir(dir))
	lock := filepath.Join(dir, entries[0].Name()+".inflight")
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := p.read(c, adaKey()); err == nil {
		t.Fatal("overlapping request accepted")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	cached := must(p.read(c, adaKey()))
	if probes != 3 || !reflect.DeepEqual(first, cached) || first.Answer.Written != .0001 {
		t.Fatal("wrong cache or receipt")
	}
	c.state = "different"
	must(p.read(c, adaKey()))
	if probes != 4 {
		t.Error("changed request reused old answer")
	}
}

func TestPairedAccuracy(t *testing.T) {
	a, b := map[string]judgment{}, map[string]judgment{}
	cases := histories()
	for i, c := range cases {
		if i%6 < 3 {
			a[c.id] = judgment{right: 1}
		}
	}
	d, lo, hi := pairedAccuracy(a, b, cases)
	if d != 50 || lo != 50 || hi != 50 {
		t.Fatal("paired bootstrapping must retain all six variants", d, lo, hi)
	}
}
