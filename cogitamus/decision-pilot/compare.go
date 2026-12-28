package main

import (
	"encoding/json"
	"fmt"
	"github.com/WillBeebe/cogitamus/base"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
)

type neural struct {
	w *weights
	h memory
}

func (n *neural) choose(_ int) int          { return n.w.pick(&n.h) }
func (n *neural) update(i, _ int, hit bool) { n.w.step(&n.h, i, hit) }

// Give a model-based comparator the exact training distribution, including
// the probability of no switch. Its greedy choice need not be Bayes optimal.
type informed struct{ pre, post [K]float64 }

func prior() *informed {
	p := new(informed)
	for j := range K {
		p.pre[j] = 1. / K
	}
	return p
}
func (p *informed) choose(_ int) int {
	a := 0
	for j := 1; j < K; j++ {
		if p.pre[j]+p.post[j] > p.pre[a]+p.post[a] {
			a = j
		}
	}
	return a
}
func (p *informed) update(a, t int, hit bool) {
	total, left := 0., 0.
	for j := range K {
		l := .4
		if (a == j) == hit {
			l = .6
		}
		p.pre[j] *= l
		p.post[j] *= l
		left += p.pre[j]
		total += p.pre[j] + p.post[j]
	}
	hazard := 0.
	if t >= 250 && t <= 750 {
		hazard = 1 / float64(2*501-(t-250))
	}
	for j := range K {
		p.post[j] = (p.post[j] + hazard*(left-p.pre[j])/(K-1)) / total
		p.pre[j] *= (1 - hazard) / total
	}
}

type panel struct {
	label         string
	start         uint64
	random, shift bool
	offset        float64
}

var panels = []panel{
	{"stable", 0, false, false, 0},
	{"switch", 0, false, true, 0},
	{"random_switch", 1000000, true, true, 0},
	{"fresh_switch", 2000000, true, true, 0},
	{"low_switch", 2000000, true, true, -.2},
	{"high_switch", 2000000, true, true, .2},
	{"rep_low", 3000000, true, true, -.2},
	{"rep_center", 3000000, true, true, 0},
	{"rep_high", 3000000, true, true, .2},
}

func (p panel) env(seed uint64) world {
	w := generate(seed)
	if p.random {
		w.cut = 250 + rand.New(rand.NewPCG(seed, 97)).IntN(501)
	}
	w.offset = p.offset
	return w
}
func loadFleet(file string) fleet {
	var f fleet
	if err := json.Unmarshal(must(os.ReadFile(file)), &f); err != nil {
		panic(err)
	}
	for i, m := range f {
		if m.Seed != seeds[i] || m.Selected <= 0 || len(m.History) != steps/60 {
			panic("invalid GRU checkpoint")
		}
	}
	return f
}

type measures struct{ missed, hits, early, late float64 }

func summarize(s result) measures {
	return measures{float64(s.missed) * .2, float64(s.hits), float64(s.earlyMiss) * .2, float64(s.lateMiss) * .2}
}
func (m *measures) add(s measures, k float64) {
	m.missed += s.missed * k
	m.hits += s.hits * k
	m.early += s.early * k
	m.late += s.late * k
}
func (p panel) evaluate(f, b *fleet, m base.Model) string {
	names := []string{"Base", "Adapt", "Thompson", "changepoint_TS", "informed_Bayes"}
	for _, v := range f {
		names = append(names, fmt.Sprintf("GRU_%d", v.Seed))
	}
	names = append(names, "GRU_mean")
	for _, v := range b {
		names = append(names, fmt.Sprintf("broad_%d", v.Seed))
	}
	names = append(names, "broad_mean")
	type stats struct {
		sum                             measures
		delta, early, broad, broadEarly paired
	}
	rows := make([]stats, len(names))
	for s := range uint64(N) {
		id := s + p.start
		w := p.env(id)
		var avg measures
		scores := make([]measures, len(names))
		for j, name := range names[:4] {
			scores[j] = summarize(run(&w, p.shift, newPolicy(name, m, id)))
		}
		scores[4] = summarize(run(&w, p.shift, prior()))
		for j := range f {
			scores[5+j] = summarize(run(&w, p.shift, &neural{w: &f[j].Weights}))
			avg.add(scores[5+j], 1./float64(len(f)))
		}
		scores[5+len(f)] = avg
		var wide measures
		for j := range b {
			k := 6 + len(f) + j
			scores[k] = summarize(run(&w, p.shift, &neural{w: &b[j].Weights}))
			wide.add(scores[k], 1./float64(len(b)))
		}
		scores[len(names)-1] = wide
		for j, v := range scores {
			a := &rows[j]
			a.sum.add(v, 1./N)
			a.delta.add(v.missed - avg.missed)
			a.early.add(v.early - avg.early)
			a.broad.add(v.missed - wide.missed)
			a.broadEarly.add(v.early - wide.early)
		}
	}
	var buf strings.Builder
	for j, a := range rows {
		v := a.sum
		fmt.Fprintf(&buf, "%s,%s,%d,%.4f,%.4f,%.4f,%.4f", p.label, names[j], N, v.missed, v.hits, v.early, v.late)
		for _, pair := range []paired{a.delta, a.early, a.broad, a.broadEarly} {
			d, h := pair.summary()
			fmt.Fprintf(&buf, ",%.4f,%.4f,%.4f", d, d-h, d+h)
		}
		buf.WriteByte('\n')
	}
	return buf.String()
}
func compare() {
	f, b := loadFleet("weights.json"), loadFleet("broad.json")
	m := lesson()
	reports := make([]string, len(panels))
	var jobs sync.WaitGroup
	for i, p := range panels {
		jobs.Go(func() { reports[i] = p.evaluate(&f, &b, m) })
	}
	jobs.Wait()
	fmt.Println("panel,policy,worlds,mean_regret,mean_reward,regret_first100_after_cut,regret_after_cut,delta_vs_GRU_mean,lo95,hi95,first100_delta_vs_GRU_mean,early_lo95,early_hi95,delta_vs_broad_mean,broad_lo95,broad_hi95,first100_delta_vs_broad_mean,broad_early_lo95,broad_early_hi95")
	for _, s := range reports {
		fmt.Print(s)
	}
}
