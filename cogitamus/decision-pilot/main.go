// Run with ./run.sh (or GOWORK=off go run -mod=readonly .).
package main

import (
	_ "embed"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"strconv"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/handoff"
	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

//go:embed testdata/lesson.json
var embeddedLesson []byte

const (
	K = 5
	T = 1000
	N = 2048
)

var methods = []string{"Thompson", "discounted_TS_0.99", "UCB1", "four", "lifetime", "Base", "Adapt", "Adapt_null", "changepoint_TS"}

func must[T any](x T, err error) T {
	if err != nil {
		panic(err)
	}
	return x
}
func lesson() base.Model {
	raw, err := os.ReadFile("lab/base/lesson.json")
	if err != nil {
		raw = embeddedLesson
	}
	return must(base.Decode(must(handoff.Open(raw))))
}
func options() (o [K]c.Option) {
	for i := range o {
		o[i] = c.Option{Role: strconv.Itoa(i), Names: []string{"a", "b"}}
	}
	return
}

var opts = options()

// Marsaglia and Tsang's gamma sampler for shapes >= 1. Two independent
// unit-scale gamma draws give a Beta sample via x/(x+y).
func gamma(r *rand.Rand, a float64) float64 {
	d := a - 1.0/3
	c := 1 / math.Sqrt(9*d)
	for {
		x := r.NormFloat64()
		v := 1 + c*x
		if v <= 0 {
			continue
		}
		v = v * v * v
		u := r.Float64()
		if u < 1-.0331*x*x*x*x || math.Log(u) < .5*x*x+d*(1-v+math.Log(v)) {
			return d * v
		}
	}
}

type policy struct {
	cp        *change
	mode      string
	mind      *base.Mind
	rng       *rand.Rand
	win, loss [K]float64
	last      [K]int
	recent    [K][4]bool
	count     [K]int
}

func newPolicy(mode string, m base.Model, seed uint64) *policy {
	p := &policy{mode: mode, rng: rand.New(rand.NewPCG(seed, 42))}
	switch mode {
	case "changepoint_TS":
		p.cp = &change{}
		p.cp.mass[0] = 1
	case "Base":
		p.mind = m.New()
	case "Adapt":
		p.mind = m.Adapt()
	case "Adapt_null":
		p.mind = base.Model{}.Adapt()
	}
	return p
}
func (p *policy) choose(turn int) int {
	if p.mind != nil {
		return p.mind.Ask(opts[:], turn)
	}
	if p.cp != nil {
		return p.cp.choose(p.rng, turn)
	}
	pick, best := 0, -1.
	for i := range K {
		var score float64
		switch p.mode {
		case "Thompson", "discounted_TS_0.99":
			x, y := gamma(p.rng, p.win[i]+1), gamma(p.rng, p.loss[i]+1)
			score = x / (x + y)
		case "UCB1":
			n := p.win[i] + p.loss[i]
			if n == 0 {
				return i
			}
			score = p.win[i]/n + math.Sqrt(2*math.Log(float64(turn))/n)
		case "four", "lifetime":
			score = (1 + p.win[i]) / (2 + p.win[i] + p.loss[i])
			if i == 0 || base.Prefer(score, best, turn-p.last[i], turn-p.last[pick]) {
				pick, best = i, score
			}
			continue
		default:
			panic(p.mode)
		}
		if score > best {
			pick, best = i, score
		}
	}
	return pick
}
func (p *policy) update(i, turn int, hit bool) {
	if p.cp != nil {
		p.cp.update(i, turn, hit)
		return
	}
	if p.mind != nil {
		if err := p.mind.Observe(opts[i].Role, turn, hit); err != nil {
			panic(err)
		}
		return
	}
	if p.mode == "discounted_TS_0.99" {
		for j := range K {
			p.win[j] *= .99
			p.loss[j] *= .99
		}
	}
	if p.mode == "four" {
		j := p.count[i] % 4
		if p.count[i] >= 4 {
			if p.recent[i][j] {
				p.win[i]--
			} else {
				p.loss[i]--
			}
		}
		p.recent[i][j] = hit
	}
	if hit {
		p.win[i]++
	} else {
		p.loss[i]++
	}
	p.count[i]++
	p.last[i] = turn
}

// Bayesian online change detection with a common reset for all sources.
// mass[s] is the probability of the current segment starting after s pulls.
// Conditioned on the segment, each arm has an independent Beta(1,1) prior.
// Store cumulative counts to recover any segment's sufficient statistics.
type pair struct{ win, loss int }
type change struct {
	mass   [T + 1]float64
	prefix [K][T + 1]pair
}

func (b *change) choose(r *rand.Rand, turn int) int {
	u := r.Float64()
	s := 0
	for s < turn-1 && u >= b.mass[s] {
		u -= b.mass[s]
		s++
	}
	pick, best := 0, -1.
	for i := range K {
		a, z := b.prefix[i][s], b.prefix[i][turn-1]
		x, y := gamma(r, 1+float64(z.win-a.win)), gamma(r, 1+float64(z.loss-a.loss))
		if q := x / (x + y); q > best {
			pick, best = i, q
		}
	}
	return pick
}
func (b *change) update(i, t int, hit bool) {
	const hazard = .001
	for j := range K {
		b.prefix[j][t] = b.prefix[j][t-1]
	}
	z := b.prefix[i][t-1]
	if hit {
		b.prefix[i][t].win++
	} else {
		b.prefix[i][t].loss++
	}
	total := 0.
	for s := range t {
		a := b.prefix[i][s]
		w, l := z.win-a.win, z.loss-a.loss
		n := w
		if !hit {
			n = l
		}
		b.mass[s] *= float64(1+n) / float64(2+w+l)
		total += b.mass[s]
	}
	scale := (1 - hazard) / total
	for s := range t {
		b.mass[s] *= scale
	}
	b.mass[t] = hazard
}

type world struct {
	first, second int
	cut           int
	offset        float64
	u             [T][K]float64
}

func generate(seed uint64) (w world) {
	r := rand.New(rand.NewPCG(seed, 71))
	w.first = r.IntN(K)
	w.second = (w.first + 1 + r.IntN(K-1)) % K
	for t := range T {
		for i := range K {
			w.u[t][i] = r.Float64()
		}
	}
	w.cut = T / 2
	return
}

type result struct{ missed, hits, earlyMiss, lateMiss int }

type agent interface {
	choose(turn int) int
	update(action, turn int, hit bool)
}

func run(w *world, shift bool, p agent) (s result) {
	for t := range T {
		i := p.choose(t + 1)
		best := w.first
		if shift && t >= w.cut {
			best = w.second
		}
		q := .6
		if i != best {
			q = .4
			s.missed++
			if t >= w.cut && t < w.cut+100 {
				s.earlyMiss++
			}
			if t >= w.cut {
				s.lateMiss++
			}
		}
		hit := w.u[t][i] < q+w.offset
		if hit {
			s.hits++
		}
		p.update(i, t+1, hit)
	}
	return
}

type paired struct{ sum, sq float64 }

func (a *paired) add(d float64) { a.sum += d; a.sq += d * d }
func (a paired) summary() (float64, float64) {
	d := a.sum / N
	h := 1.96 * math.Sqrt(max(0, a.sq/N-d*d)/(N-1))
	return d, h
}
func (a paired) print() {
	d, h := a.summary()
	fmt.Printf(",%.4f,%.4f,%.4f", d, d-h, d+h)
}

type stats struct {
	regret, reward, early, late float64
	ts, cp, earlyCP             paired
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "selector-short", "selector-online", "selector-repeat":
			evalSelectors(os.Args[1])
		case "selector-fit":
			fitSelectors()
		case "report":
			report()
		case "choices":
			if err := choiceRun(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		case "train":
			trainAll(false)
		case "broad":
			trainAll(true)
		case "neural":
			compare()
		default:
			panic("expected report, choices, train, broad, neural, selector-fit, selector-short, selector-online, selector-repeat or no arguments")
		}
		return
	}
	m := lesson()
	fmt.Fprintln(os.Stderr, "verified lesson", m)
	fmt.Println("panel,policy,worlds,mean_regret,mean_reward,regret_first100_after_cut,regret_after_cut,delta_vs_TS,ts95_lo,ts95_hi,delta_vs_changeTS,cp95_lo,cp95_hi,first100_delta_vs_changeTS,early95_lo,early95_hi")
	for _, panel := range []string{"stable", "switch", "random_switch"} {
		rows := make([]stats, len(methods))
		scores := make(map[string]result)
		for seed := range uint64(N) {
			id := seed
			if panel == "random_switch" {
				id += 1000000
			}
			w := generate(id)
			if panel == "random_switch" {
				w.cut = 250 + rand.New(rand.NewPCG(id, 97)).IntN(501)
			}
			for _, name := range methods {
				scores[name] = run(&w, panel != "stable", newPolicy(name, m, id))
			}
			for j, name := range methods {
				s := scores[name]
				a := &rows[j]
				a.regret += .2 * float64(s.missed)
				a.reward += float64(s.hits)
				a.early += .2 * float64(s.earlyMiss)
				a.late += .2 * float64(s.lateMiss)
				a.ts.add(.2 * float64(s.missed-scores["Thompson"].missed))
				a.cp.add(.2 * float64(s.missed-scores["changepoint_TS"].missed))
				a.earlyCP.add(.2 * float64(s.earlyMiss-scores["changepoint_TS"].earlyMiss))
			}
		}
		for j, a := range rows {
			fmt.Printf("%s,%s,%d,%.4f,%.4f,%.4f,%.4f", panel, methods[j], N, a.regret/N, a.reward/N, a.early/N, a.late/N)
			a.ts.print()
			a.cp.print()
			a.earlyCP.print()
			fmt.Println()
		}
	}
}
