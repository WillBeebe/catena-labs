package main

import (
	"math"
	"math/rand/v2"
)

// One shared GRU applied to each source. The four possible inputs encode
// whether that source was selected and the single observed reward.
const (
	H          = 4
	stride     = H + 4 // recurrent weights and four one-hot input weights per unit
	block      = H * stride
	parameters = 3*block + H + 1
	out        = 3 * block
)

type vector [H]float64
type weights [parameters]float64
type gate struct{ z, r, n vector }
type memory [K]vector

func sigmoid(v float64) float64 { return 1 / (1 + math.Exp(-v)) }
func token(i, action int, hit bool) int {
	x := 0
	if i == action {
		x = 2
	}
	if hit {
		x++
	}
	return x
}
func (w *weights) dot(k, x int, h *vector) float64 {
	v := w[k+H+x]
	for j := range H {
		v += w[k+j] * h[j]
	}
	return v
}
func (w *weights) forward(h *vector, x int, g *gate) (next vector) {
	var rh vector
	for j := range H {
		k := j * stride
		g.z[j] = sigmoid(w.dot(k, x, h))
		g.r[j] = sigmoid(w.dot(k+block, x, h))
		rh[j] = g.r[j] * h[j]
	}
	for j := range H {
		g.n[j] = math.Tanh(w.dot(2*block+j*stride, x, &rh))
		next[j] = h[j] + g.z[j]*(g.n[j]-h[j])
	}
	return
}
func (w *weights) score(h *vector) float64 {
	s := w[out+H]
	for j := range H {
		s += w[out+j] * h[j]
	}
	return s
}
func (w *weights) pick(h *memory) int {
	a := 0
	best := w.score(&h[0])
	for i := 1; i < K; i++ {
		if s := w.score(&h[i]); s > best {
			a, best = i, s
		}
	}
	return a
}
func (w *weights) step(h *memory, a int, hit bool) {
	var g gate
	for i := range K {
		h[i] = w.forward(&h[i], token(i, a, hit), &g)
	}
}

// Backpropagate through one transition. Error is the derivative at next.
func (w *weights) backward(h *vector, x int, g *gate, err vector, d *weights) (prev vector) {
	var drh vector
	for j := range H {
		prev[j] += err[j] * (1 - g.z[j])
		dn := err[j] * g.z[j] * (1 - g.n[j]*g.n[j])
		k := 2*block + j*stride
		d[k+H+x] += dn
		for b := range H {
			d[k+b] += dn * g.r[b] * h[b]
			drh[b] += dn * w[k+b]
		}
	}
	for j := range H {
		prev[j] += drh[j] * g.r[j]
		dz := err[j] * (g.n[j] - h[j]) * g.z[j] * (1 - g.z[j])
		dr := drh[j] * h[j] * g.r[j] * (1 - g.r[j])
		k := j * stride
		d[k+H+x] += dz
		d[k+block+H+x] += dr
		for b := range H {
			d[k+b] += dz * h[b]
			d[k+block+b] += dr * h[b]
			prev[b] += dz*w[k+b] + dr*w[k+block+b]
		}
	}
	return
}

type trial struct {
	a   int
	hit bool
}
type trace [T]trial
type tape struct {
	states [T + 1]memory
	gates  [T][K]gate
	obs    trace
}

// Collect trajectories under the current network. Fit the probability of
// the reward on the chosen source before that reward entered memory.
// Fixed traces are also used for numerical gradient tests.
func (w *weights) rollout(b *tape, world *world, explore *rand.Rand) {
	b.states[0] = memory{}
	for t := range T {
		h := &b.states[t]
		if world != nil {
			a := w.pick(h)
			if explore != nil && explore.Float64() < .05 {
				a = explore.IntN(K)
			}
			b.obs[t] = trial{a, world.reward(t, a)}
		}
		o := b.obs[t]
		for i := range K {
			b.states[t+1][i] = w.forward(&h[i], token(i, o.a, o.hit), &b.gates[t][i])
		}
	}
}
func (w *weights) loss(b *tape, d *weights) float64 {
	var err memory
	total := 0.
	for t := T - 1; t >= 0; t-- {
		o := b.obs[t]
		h := &b.states[t]
		p := sigmoid(w.score(&h[o.a]))
		e := p
		if o.hit {
			e--
			total -= math.Log(p)
		} else {
			total -= math.Log1p(-p)
		}
		if d == nil {
			continue
		}
		for i := range K {
			err[i] = w.backward(&h[i], token(i, o.a, o.hit), &b.gates[t][i], err[i], d)
		}
		for j := range H {
			d[out+j] += e * h[o.a][j]
			err[o.a][j] += e * w[out+j]
		}
		d[out+H] += e
	}
	return total
}

func initGRU(seed uint64) (w weights) {
	r := rand.New(rand.NewPCG(seed, 182))
	for i := range w {
		w[i] = .25 * r.NormFloat64()
	}
	for j := range H {
		for x := range 4 {
			w[j*stride+H+x] -= float64(j + 1)
		}
	}
	w[out+H] = 0
	return
}

func (w *world) best(t int) int {
	if t >= w.cut {
		return w.second
	}
	return w.first
}
func (w *world) reward(t, i int) bool {
	q := .4
	if i == w.best(t) {
		q = .6
	}
	return w.u[t][i] < q+w.offset
}
