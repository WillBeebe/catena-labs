package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const adaURL = "https://ada.containerlabs.io/v1/decisions"

type provider struct{ model, url string }

var services = map[string]provider{
	"gemini": {"gemini-decision-2", adaURL},
	"jev":    {"typesafe/jev-1.16.0", adaURL},
}

func adaKey() string {
	if k := strings.TrimSpace(os.Getenv("ADA_API_KEY")); k != "" {
		return k
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(home, ".config", "opencode", "ada-key"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func (p provider) payload(c item) []byte {
	return must(json.Marshal(map[string]any{"model": p.model, "state": c.state, "questions": map[string]question{"q": c.q}}))
}
func (p provider) request(c item, key string) *http.Request {
	req := must(http.NewRequest(http.MethodPost, p.url, bytes.NewReader(p.payload(c))))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Host = "ada.containerlabs.io"
	return req
}

var client = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (p provider) ask(c item, key string) (answer, error) {
	res, err := client.Do(p.request(c, key))
	if err != nil {
		return answer{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return answer{}, err
	}
	var v struct {
		Model string
		Usage struct {
			Cost    *float64 `json:"cost_usd"`
			Written float64  `json:"cost_written_off_usd"`
		}
		Error struct{ Code string }
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return answer{}, fmt.Errorf("HTTP %d invalid reply", res.StatusCode)
	}
	if res.StatusCode != 200 || v.Error.Code != "" {
		return answer{}, fmt.Errorf("HTTP %d %s", res.StatusCode, v.Error.Code)
	}
	if v.Model != p.model || v.Usage.Cost == nil {
		return answer{}, fmt.Errorf("unexpected model or missing cost")
	}
	if p.url == adaURL && res.Header.Get("X-Ada-Decision-Enforced") != "accounting-privacy-v1" {
		return answer{}, fmt.Errorf("missing Ada decision receipt header")
	}
	a, err := decodeAnswer(bytes.NewReader(body), c)
	a.Cost = *v.Usage.Cost
	a.Written = v.Usage.Written
	return a, err
}

type observation struct {
	Answer  answer
	Elapsed time.Duration
}

func (p provider) read(c item, key string) (o observation, err error) {
	dir := os.Getenv("DECISION_CACHE")
	var file string
	if dir != "" {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return
		}
		file = filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256(append([]byte(p.url+"\n"+c.id+"\n"), p.payload(c)...))))
		// Claim the request before checking the cache. Two processes collecting
		// overlapping ranges must not both pay for the same missing entry.
		lock := file + ".inflight"
		if err = os.Mkdir(lock, 0700); err != nil {
			return o, fmt.Errorf("cannot claim request %s: %w", c.id, err)
		}
		defer os.Remove(lock)
		if data, e := os.ReadFile(file); e == nil {
			if err = json.Unmarshal(data, &o); err != nil {
				return o, err
			}
			_, err = validateChoice(o.Answer, c)
			return o, err
		} else if !os.IsNotExist(e) {
			return o, e
		}
	}
	start := time.Now()
	o.Answer, err = p.ask(c, key)
	o.Elapsed = time.Since(start)
	if err == nil && file != "" {
		if err = os.WriteFile(file+".tmp", must(json.Marshal(o)), 0600); err == nil {
			err = os.Rename(file+".tmp", file)
		}
	}
	return
}
func collect(cases []item, p provider, key string, record func(item, string, answer, time.Duration) error) error {
	// Optional loopback port override for a verified local Ada deployment only.
	if p.model == "gemini-decision-2" {
		switch port := os.Getenv("ADA_LOCAL_API_PORT"); port {
		case "":
		case "18080", "18081":
			p.url = "http://127.0.0.1:" + port + "/v1/decisions"
		default:
			return fmt.Errorf("invalid local Ada API port")
		}
	}
	if raw := os.Getenv("DECISION_START"); raw != "" {
		start, err := strconv.Atoi(raw)
		if err != nil || start < 0 || start >= len(cases) {
			return fmt.Errorf("invalid first case")
		}
		cases = cases[start:]
	}
	const width = 5
	for len(cases) > 0 {
		batch := cases[:min(width, len(cases))]
		var jobs sync.WaitGroup
		var results [width]observation
		var errs [width]error
		for j, c := range batch {
			jobs.Go(func() { results[j], errs[j] = p.read(c, key) })
		}
		jobs.Wait()
		for j, c := range batch {
			if errs[j] != nil {
				return fmt.Errorf("stopped at %s: %w", c.id, errs[j])
			}
			if err := record(c, p.model, results[j].Answer, results[j].Elapsed); err != nil {
				return err
			}
		}
		cases = cases[len(batch):]
	}
	return nil
}
