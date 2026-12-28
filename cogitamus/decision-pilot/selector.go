package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"sync"

	"github.com/WillBeebe/cogitamus/base"
)

// A selector has no world handle. Both minds learn the single observed bit.
type selector struct {
	b, a       *policy
	four, life *policy
	past       [T + 1][K]pair
	hits, n    int
}

func newSelector(m base.Model) *selector {
	return &selector{b: newPolicy("Base", m, 0), a: newPolicy("Adapt", m, 0),
		four: newPolicy("four", m, 0), life: newPolicy("lifetime", m, 0)}
}

func (s *selector) observe(i int, hit bool) {
	s.n++
	s.past[s.n] = s.past[s.n-1]
	if hit {
		s.past[s.n][i].win++
		s.hits++
	} else {
		s.past[s.n][i].loss++
	}
	for _, p := range [...]*policy{s.a, s.b, s.four, s.life} {
		p.update(i, s.n, hit)
	}
}

func (s *selector) proposals() (int, int) { return s.b.choose(s.n + 1), s.a.choose(s.n + 1) }
func (s *selector) center() float64       { return float64(s.hits+1) / float64(s.n+2) }
func (s *selector) lastFour(i int) float64 {
	return (1 + s.four.win[i]) / (2 + s.four.win[i] + s.four.loss[i])
}
func (s *selector) recent(b, a int) int {
	if s.lastFour(b) > s.lastFour(a) {
		return b
	}
	return a
}

var featureNames = [...]string{"intercept", "overall", "reliance", "base_margin", "adapt_margin", "age_base", "age_adapt", "last_four_gap",
	"rate_gap_16", "rate_gap_32", "rate_gap_64", "rate_gap_128", "rate_gap_all",
	"support_gap_16", "support_gap_32", "support_gap_64", "support_gap_128", "support_gap_all"}

type features [len(featureNames)]float64

func (s *selector) inputs(b, a int) features {
	turn := s.n + 1
	margin := func(p *policy) float64 {
		return p.mind.Forecast(opts[b].Role, turn) - p.mind.Forecast(opts[a].Role, turn)
	}
	age := func(i int) float64 { return math.Log1p(float64(s.n-s.life.last[i])) / 6 }
	x := features{1, s.center(), s.a.mind.Reliance(), margin(s.b), margin(s.a), age(b), age(a), s.lastFour(b) - s.lastFour(a)}
	for j, width := range [...]int{16, 32, 64, 128, T} {
		rate := func(i int) (float64, float64) {
			end, start := s.past[s.n][i], s.past[max(0, s.n-width)][i]
			w := end.win - start.win
			count := float64(w + end.loss - start.loss)
			// Shrink sparse evidence toward the pooled observed rate.
			return (float64(w) + 4*s.center()) / (count + 4), count / (count + 4)
		}
		rb, nb := rate(b)
		ra, na := rate(a)
		x[8+j], x[13+j] = rb-ra, nb-na
	}
	return x
}

type routingFit struct {
	Samples int
	Weights features
}
type routingModels struct {
	Names       [len(featureNames)]string
	Short, Long routingFit
}

func (f *routingFit) pick(b, a int, x features) int {
	var d float64
	for i, v := range x {
		d += f.Weights[i] * v
	}
	if d > 0 {
		return b
	}
	return a
}

type regression struct {
	count int
	gram  [len(featureNames)]features
	rhs   features
}

// With fair random assignment, E[2 sign(action) (reward - baseline) | x]
// equals the difference in expected rewards. The baseline precedes the coin.
func (r *regression) sample(x features, chosenBase, hit bool, baseline float64) {
	y := -baseline
	if hit {
		y++
	}
	if !chosenBase {
		y = -y
	}
	r.count++
	for j, v := range x {
		r.rhs[j] += v * 2 * y
		for k := 0; k <= j; k++ {
			r.gram[j][k] += v * x[k]
		}
	}
}

// Solve the small positive definite ridge system by Cholesky factorization.
func (r *regression) fit() routingFit {
	l, x := r.gram, r.rhs
	for i := range l {
		if i > 0 {
			l[i][i] += .0002 * float64(r.count)
		}
		for j := 0; j <= i; j++ {
			v := l[i][j]
			for k := 0; k < j; k++ {
				v -= l[i][k] * l[j][k]
			}
			if i == j {
				if !(v > 0) {
					panic("singular selector fit")
				}
				l[i][j] = math.Sqrt(v)
			} else {
				l[i][j] = v / l[j][j]
				x[i] -= l[i][j] * x[j]
			}
		}
		x[i] /= l[i][i]
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := i + 1; j < len(x); j++ {
			x[i] -= l[j][i] * x[j]
		}
		x[i] /= l[i][i]
	}
	return routingFit{r.count, x}
}

func fillUniform(s *selector, w *world, id uint64) {
	r := rand.New(rand.NewPCG(id, 177))
	for t := range 96 {
		i := r.IntN(K)
		s.observe(i, w.reward(t, i))
	}
}

func trainRouter(m base.Model, long bool) routingFit {
	start, n := 30_000_000, 262144
	if long {
		start, n = 31_000_000, 4096
	}
	// Reduce in shard order for deterministic replay independent of scheduling.
	var shards [16]regression
	var jobs sync.WaitGroup
	for j := range shards {
		jobs.Go(func() {
			for k := j * n / len(shards); k < (j+1)*n/len(shards); k++ {
				id := uint64(start + k)
				w := generate(id)
				w.offset = .4*rand.New(rand.NewPCG(id, 347)).Float64() - .2
				w.cut = T
				if k%2 == 1 {
					r := rand.New(rand.NewPCG(id, 97))
					if long {
						w.cut = 250 + r.IntN(501)
					} else {
						w.cut = 32 + r.IntN(49)
					}
				}
				s := newSelector(m)
				if !long {
					fillUniform(s, &w, id)
				}
				rng := rand.New(rand.NewPCG(id, 821))
				for t := s.n; t < T; t++ {
					b, a := s.proposals()
					i := a
					if b != a && rng.IntN(2) == 1 {
						i = b
					}
					hit := w.reward(t, i)
					if b != a {
						shards[j].sample(s.inputs(b, a), i == b, hit, s.center())
					}
					if !long {
						break
					}
					s.observe(i, hit)
				}
			}
		})
	}
	jobs.Wait()
	var total regression
	for _, r := range shards {
		total.count += r.count
		for i := range total.rhs {
			total.rhs[i] += r.rhs[i]
			for j := range total.rhs {
				total.gram[i][j] += r.gram[i][j]
			}
		}
	}
	return total.fit()
}

func fitSelectors() {
	m := lesson()
	fits := routingModels{featureNames, trainRouter(m, false), trainRouter(m, true)}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(fits); err != nil {
		panic(err)
	}
	fmt.Fprintln(os.Stderr, "Training disagreements", fits.Short.Samples, fits.Long.Samples)
}
