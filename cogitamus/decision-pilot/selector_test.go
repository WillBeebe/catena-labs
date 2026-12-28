package main

import (
	"math"
	"math/rand/v2"
	"strconv"
	"testing"
)

func TestAdvantageFit(t *testing.T) {
	// Eight paired actions. Base succeeds on six, Adapt on two.
	// A baseline preceding both actions cancels from the difference.
	var r regression
	for i := range 8 {
		x := features{1}
		c := float64(i) / 8
		r.sample(x, true, i < 6, c)
		r.sample(x, false, i < 2, c)
	}
	f := r.fit()
	if math.Abs(f.Weights[0]-.5) > 1e-12 || f.pick(2, 3, features{1}) != 2 {
		t.Fatal(f)
	}
	// Check all normal equations on correlated features.
	rng := rand.New(rand.NewPCG(8, 12))
	for range 1234 {
		x := features{1}
		for i := 1; i < len(x); i++ {
			x[i] = rng.Float64()
		}
		r.sample(x, rng.IntN(2) == 1, rng.IntN(2) == 1, .3)
	}
	fit := r.fit()
	for i := range fit.Weights {
		d := -r.rhs[i]
		for j, w := range fit.Weights {
			d += r.gram[max(i, j)][min(i, j)] * w
		}
		if i != 0 {
			d += .0002 * float64(r.count) * fit.Weights[i]
		}
		if math.Abs(d) > 1e-8 {
			t.Fatal(i, d)
		}
	}
}

func TestSelectorProposalsAndBridge(t *testing.T) {
	m := lesson()
	for i, c := range histories() {
		w := generate(4_000_000 + uint64(i/6))
		w.offset = []float64{-.2, 0, .2}[i%6/2]
		w.cut = T
		if i%2 == 1 {
			w.cut = 64
		}
		s := newSelector(m)
		fillUniform(s, &w, 4_000_000+uint64(i/6))
		b, a := s.proposals()
		if c.key != strconv.Itoa(w.best(96)) {
			t.Fatal(c.id)
		}
		for name, pick := range map[string]int{"Base": b, "Adapt": a, "four": s.four.choose(97), "lifetime": s.life.choose(97)} {
			want := localChoice(newPolicy(name, m, 0), c)
			if strconv.Itoa(pick) != want.Choice {
				t.Fatal(c.id, name)
			}
		}
	}
}

func TestSelectorNoLookahead(t *testing.T) {
	m := lesson()
	f := routingModels{Short: routingFit{Weights: features{-.2, 1}}, Long: routingFit{Weights: features{.2, -1}}}
	for _, mode := range onlineNames {
		w := generate(963)
		w.cut = 400
		x := onlineRun(m, &f, &w, 963, 400, mode)
		w.cut = T
		y := onlineRun(m, &f, &w, 963, 400, mode)
		if x.misses-x.after != y.misses-y.after || x.oldBefore != y.oldBefore {
			t.Fatal(mode, x, y)
		}
		if mode == "Base" || mode == "Adapt" || mode == "four" || mode == "lifetime" {
			old := run(&w, false, newPolicy(mode, m, 963))
			if y.misses != old.missed || y.hits != old.hits {
				t.Fatal("control drift", mode)
			}
		}
	}
}

func TestSelectorLimits(t *testing.T) {
	s := newSelector(lesson())
	if s.recent(3, 4) != 4 {
		t.Fatal("ties must use Adapt")
	}
	for i := range 6 {
		s.observe(3, i >= 2)
	}
	if s.recent(3, 4) != 3 || s.lastFour(3) != 5./6 {
		t.Fatal("last four")
	}
	for _, constant := range []float64{1, -1, 0} {
		f := routingFit{Weights: features{constant}}
		b, a := s.proposals()
		got := f.pick(b, a, s.inputs(b, a))
		if constant > 0 && got != b || constant <= 0 && got != a {
			t.Fatal(constant)
		}
	}
}
