package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"time"
)

type question struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}
type item struct {
	id, group, state, key string
	q                     question
	obs                   []trial
}

func tickets() []item {
	raw := must(os.ReadFile("tickets/items.jsonl.gz"))
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != "709400d0a3d224772f449f55904bd5973e82a48150a7c9aa7c67a9665d2b9ed0" {
		panic("unexpected ticket file")
	}
	z := must(gzip.NewReader(bytes.NewReader(raw)))
	defer z.Close()
	sc := bufio.NewScanner(z)
	var cases []item
	for sc.Scan() {
		var v struct {
			ID        string
			State     json.RawMessage
			Questions struct{ Q json.RawMessage }
			Labels    struct{ Q json.RawMessage }
		}
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			panic(err)
		}
		var typ struct{ Type string }
		if err := json.Unmarshal(v.Questions.Q, &typ); err != nil {
			panic(err)
		}
		if typ.Type != "choice" {
			continue
		}
		c := item{id: v.ID, group: "tickets", state: string(v.State)}
		if err := json.Unmarshal(v.Questions.Q, &c.q); err != nil {
			panic(err)
		}
		if err := json.Unmarshal(v.Labels.Q, &c.key); err != nil {
			panic(err)
		}
		cases = append(cases, c)
	}
	if sc.Err() != nil || len(cases) != 300 {
		panic("incomplete ticket data")
	}
	return cases
}
func histories() []item {
	q := question{"choice", "Choose the source most likely to have the highest success probability on the next turn. The history lists observations in chronological order, one sampled source per turn, with 1 for success and 0 for failure. Sampling was uniform. Source reliability can change without warning.", map[string]string{}}
	for j := range K {
		q.Criteria[strconv.Itoa(j)] = "Source " + strconv.Itoa(j)
	}
	var cases []item
	for s := range uint64(64) {
		seed := 4_000_000 + s
		w := generate(seed)
		for j, off := range []float64{-.2, 0, .2} {
			for _, shift := range []bool{false, true} {
				w.cut = T
				regime := "stable"
				if shift {
					w.cut = 64
					regime = "switch"
				}
				w.offset = off
				group := []string{"low", "center", "high"}[j] + "_" + regime
				c := item{id: fmt.Sprintf("h%03d-%s", s, group), group: group, q: q, key: strconv.Itoa(w.best(96))}
				r := rand.New(rand.NewPCG(seed, 177))
				var buf strings.Builder
				buf.WriteString("source,result\n")
				for t := range 96 {
					a := r.IntN(K)
					hit := w.reward(t, a)
					c.obs = append(c.obs, trial{a, hit})
					fmt.Fprintf(&buf, "%d,%s\n", a, map[bool]string{false: "0", true: "1"}[hit])
				}
				c.state = buf.String()
				cases = append(cases, c)
			}
		}
	}
	return cases
}

type answer struct {
	Cost, Written float64
	Choice        string
	Probabilities map[string]float64
}

func decodeAnswer(r io.Reader, c item) (answer, error) {
	var resp struct{ Answers map[string]answer }
	if err := json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&resp); err != nil {
		return answer{}, err
	}
	return validateChoice(resp.Answers["q"], c)
}

func validateChoice(a answer, c item) (answer, error) {
	bad := errors.New("invalid choice or probability distribution")
	if _, ok := c.q.Criteria[a.Choice]; !ok || len(a.Probabilities) != len(c.q.Criteria) {
		return answer{}, bad
	}
	sum := 0.
	for k := range c.q.Criteria {
		v, ok := a.Probabilities[k]
		if !ok || v < 0 || v > 1 || v > a.Probabilities[a.Choice]+.0001 {
			return answer{}, bad
		}
		sum += v
	}
	if math.Abs(sum-1) > .01 {
		return answer{}, bad
	}
	return a, nil
}

func localChoice(p agent, c item) answer {
	for t, o := range c.obs {
		p.update(o.a, t+1, o.hit)
	}
	return answer{Choice: strconv.Itoa(p.choose(len(c.obs) + 1))}
}

func choiceRun(args []string) error {
	if len(args) != 3 {
		return errors.New("usage: choices local|gemini|jev history|tickets count")
	}
	name, suite := args[0], args[1]
	p, ok := services[name]
	if !ok && name != "local" {
		return errors.New("unknown provider")
	}
	var cases []item
	switch suite {
	case "history":
		cases = histories()
	case "tickets":
		if name == "local" {
			return errors.New("Cogitamus Base has no ticket text classifier")
		}
		cases = tickets()
	default:
		return errors.New("unknown suite")
	}
	n, err := strconv.Atoi(args[2])
	if err != nil || n < 1 || n > len(cases) {
		return fmt.Errorf("count must be 1 to %d", len(cases))
	}
	var key string
	var f fleet
	if name != "local" {
		key = adaKey()
		if key == "" {
			return errors.New("missing Ada credential")
		}
	} else {
		f = loadFleet("weights.json")
	}
	out := csv.NewWriter(os.Stdout)
	out.Write([]string{"id", "group", "model", "choice", "label", "correct", "top_probability", "top_brier", "latency_us", "probabilities", "cost_usd", "written_off_usd"})
	record := func(c item, model string, a answer, elapsed time.Duration) error {
		right := "0"
		truth := 0.
		if a.Choice == c.key {
			right = "1"
			truth = 1
		}
		conf, brier, dist := "", "", ""
		if a.Probabilities != nil {
			v := a.Probabilities[a.Choice]
			conf = fmt.Sprint(v)
			brier = fmt.Sprint((v - truth) * (v - truth))
			dist = string(must(json.Marshal(a.Probabilities)))
		}
		out.Write([]string{c.id, c.group, model, a.Choice, c.key, right, conf, brier, fmt.Sprint(elapsed.Microseconds()), dist, fmt.Sprint(a.Cost), fmt.Sprint(a.Written)})
		out.Flush()
		return out.Error()
	}
	if name == "local" {
		m := lesson()
		for i, c := range cases[:n] {
			for _, mode := range []string{"Base", "Adapt", "lifetime", "four"} {
				policy := newPolicy(mode, m, uint64(i))
				start := time.Now()
				a := localChoice(policy, c)
				if err := record(c, mode, a, time.Since(start)); err != nil {
					return err
				}
			}
			for j := range f {
				start := time.Now()
				a := localChoice(&neural{w: &f[j].Weights}, c)
				elapsed := time.Since(start)
				if err := record(c, fmt.Sprintf("GRU_%d", f[j].Seed), a, elapsed); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return collect(cases[:n], p, key, record)
}
