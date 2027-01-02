package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// model is one contestant. Samples after the first use a higher temperature, so
// that several attempts differ.
type model struct {
	Label      string `json:"label"`
	Name       string `json:"name"`
	Digest     string `json:"digest"` // recorded only; pin it where the models live
	Think      *bool  `json:"think,omitempty"`
	NumCtx     int    `json:"num_ctx"`
	NumPredict int    `json:"num_predict"`
	Samples    int    `json:"samples"`
}

type reply struct {
	Task    string `json:"task"`
	Rung    string `json:"rung"`
	Model   string `json:"model"`
	Digest  string `json:"digest"`
	Sample  int    `json:"sample"`
	Text    string `json:"text"`
	Stopped string `json:"stopped"` // "stop", or "length" when it ran out of tokens
	Prompt  int    `json:"prompt_tokens"`
	Output  int    `json:"output_tokens"`
	Millis  int64  `json:"millis"`
}

func (r reply) key() string { return fmt.Sprintf("%s/%s/%s/%d", r.Task, r.Rung, r.Model, r.Sample) }

// ask goes model by model, because loading one costs more than a reply. It takes
// no further samples of a task once grade has found one that the sandbox accepts.
func (l *lab) ask(server, models, part string, limit int) error {
	var list []model
	if err := readJSON(models, &list); err != nil {
		return err
	}
	tasks, err := l.usable()
	if err != nil {
		return err
	}
	if part != "all" {
		tasks = slices.DeleteFunc(tasks, func(t *task) bool { return t.HeldOut != (part == "held") })
	}
	if limit > 0 {
		tasks = tasks[:min(limit, len(tasks))] // oldest first, so never held out
	}
	past, err := readLines[reply](l.path("replies.jsonl"))
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, r := range past {
		done[r.key()] = true
	}
	out, err := openJournal(l.path("replies.jsonl"))
	if err != nil {
		return err
	}
	defer out.file.Close()
	for _, m := range list {
		start, count := time.Now(), 0
		for sample := range max(m.Samples, 1) {
			accepted, err := l.accepted()
			if err != nil {
				return err
			}
			for _, t := range tasks {
				for rung, prompt := range t.prompts() {
					r := reply{Task: t.ID, Rung: rung, Model: m.Label, Digest: m.Digest, Sample: sample}
					if done[r.key()] || accepted[reply{Task: t.ID, Rung: rung, Model: m.Label}.key()] {
						continue
					}
					if err := consult(server, m, prompt, &r); err != nil {
						return fmt.Errorf("%s: %w", r.key(), err)
					}
					if err := out.add(r); err != nil {
						return err
					}
					count++
				}
			}
		}
		fmt.Printf("%s: %d replies in %s\n", m.Label, count, time.Since(start).Round(time.Second))
	}
	return nil
}

// accepted holds the first key of every task and model with a reply that the
// sandbox would take.
func (l *lab) accepted() (map[string]bool, error) {
	grades, err := readLines[grade](l.path("grades.jsonl"))
	if err != nil {
		return nil, err
	}
	all := map[string]bool{}
	for _, g := range grades {
		if g.accepted() {
			g.Sample = 0
			all[g.key()] = true
		}
	}
	return all, nil
}

func (l *lab) usable() ([]*task, error) {
	var all, tasks []*task
	if err := readJSON(l.path("tasks.json"), &all); err != nil {
		return nil, err
	}
	for _, t := range all {
		if t.Skip == "" {
			tasks = append(tasks, t)
		}
	}
	return tasks, nil
}

func (t *task) prompts() map[string]string {
	all := map[string]string{"r2": t.R2}
	if t.R1 != "" {
		all["r1"] = t.R1
	}
	return all
}

func consult(server string, m model, prompt string, r *reply) error {
	options := map[string]any{"temperature": 0.2, "top_p": 0.95, "seed": 713, "num_ctx": m.NumCtx, "num_predict": m.NumPredict}
	if r.Sample > 0 {
		options["temperature"], options["seed"] = 0.8, 713+r.Sample
	}
	body := map[string]any{"model": m.Name, "stream": false, "keep_alive": "60s", "options": options,
		"messages": []map[string]string{{"role": "system", "content": "You are a careful Go engineer."}, {"role": "user", "content": prompt}}}
	if m.Think != nil {
		body["think"] = *m.Think
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(server, "/")+"/api/chat", bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	start := time.Now()
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", response.Status, clip(string(answer), 300))
	}
	var got struct {
		Message struct{ Content string }
		Done    bool
		Reason  string `json:"done_reason"`
		Prompt  int    `json:"prompt_eval_count"`
		Output  int    `json:"eval_count"`
	}
	if err := json.Unmarshal(answer, &got); err != nil {
		return err
	}
	if !got.Done {
		return errors.New("the reply is not complete")
	}
	r.Text, r.Stopped, r.Prompt, r.Output, r.Millis = got.Message.Content, got.Reason, got.Prompt, got.Output, time.Since(start).Milliseconds()
	if _, after, ok := strings.Cut(r.Text, "</think>"); ok {
		r.Text = after
	}
	return nil
}
