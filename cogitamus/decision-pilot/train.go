package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"sync"
)

const (
	steps      = 600
	batch      = 8
	trainStart = 10_000_000
	valStart   = 20_000_000
	valN       = 64
)

var seeds = [...]uint64{109, 263, 587}

type check struct {
	Step                             int
	Loss, StableRegret, SwitchRegret float64
}
type fit struct {
	Seed     uint64
	Selected int
	Weights  weights
	History  []check
}
type fleet [len(seeds)]fit

func trainingWorld(id uint64, broad bool) world {
	w := generate(id)
	if broad {
		w.offset = .5*rand.New(rand.NewPCG(id, 347)).Float64() - .25
	}
	w.cut = T
	if id%2 == 1 {
		w.cut = 250 + rand.New(rand.NewPCG(id, 97)).IntN(501)
	}
	return w
}
func validate(w *weights, broad bool) (scores [2]float64) {
	for i := range valN * 2 {
		env := trainingWorld(valStart+uint64(i), broad)
		var h memory
		for t := range T {
			a := w.pick(&h)
			if a != env.best(t) {
				scores[i%2] += .2 / valN
			}
			w.step(&h, a, env.reward(t, a))
		}
	}
	return
}

type adam struct{ m, v weights }

func (a *adam) apply(w, d *weights, n int) {
	lr := .01
	if n > steps*3/4 {
		lr = .003
	}
	rate := lr * math.Sqrt(1-math.Pow(.999, float64(n))) / (1 - math.Pow(.9, float64(n)))
	for i, raw := range d {
		g := raw / (T * batch)
		a.m[i] = .9*a.m[i] + .1*g
		a.v[i] = .999*a.v[i] + .001*g*g
		w[i] -= rate * a.m[i] / (math.Sqrt(a.v[i]) + 1e-8)
	}
}
func train(seed uint64, broad bool) fit {
	w := initGRU(seed)
	f := fit{Seed: seed}
	best := math.Inf(1)
	buf := new(tape)
	var opt adam
	var total float64
	for n := 1; n <= steps; n++ {
		var d weights
		for j := range batch {
			id := uint64(trainStart + (n-1)*batch + j)
			world := trainingWorld(id, broad)
			var explore *rand.Rand
			if j%4 < 2 {
				explore = rand.New(rand.NewPCG(id, seed))
			}
			w.rollout(buf, &world, explore)
			total += w.loss(buf, &d)
		}
		opt.apply(&w, &d, n)
		if n%60 == 0 {
			v := validate(&w, broad)
			f.History = append(f.History, check{n, total / (60 * batch * T), v[0], v[1]})
			total = 0
			if v[0]+v[1] < best {
				best = v[0] + v[1]
				f.Weights = w
				f.Selected = n
			}
			fmt.Fprintf(os.Stderr, "seed %d step %d validation regret %.2f stable %.2f switch\n", seed, n, v[0], v[1])
		}
	}
	return f
}
func trainAll(broad bool) {
	var jobs sync.WaitGroup
	var fs fleet
	for i, s := range seeds {
		jobs.Go(func() { fs[i] = train(s, broad) })
	}
	jobs.Wait()
	if err := json.NewEncoder(os.Stdout).Encode(fs); err != nil {
		panic(err)
	}
}
