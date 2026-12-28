package main

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestGradients(t *testing.T) {
	w := initGRU(4)
	var d weights
	b := new(tape)
	r := rand.New(rand.NewPCG(18, 23))
	for i := range b.obs {
		b.obs[i] = trial{r.IntN(K), r.IntN(2) > 0}
	}
	w.rollout(b, nil, nil)
	w.loss(b, &d)
	const eps = 1e-5
	for j, v := range w {
		w[j] = v + eps
		w.rollout(b, nil, nil)
		hi := w.loss(b, nil)
		w[j] = v - eps
		w.rollout(b, nil, nil)
		lo := w.loss(b, nil)
		w[j] = v
		num := (hi - lo) / (2 * eps)
		if math.IsNaN(num+d[j]) || math.Abs(num-d[j]) > 1e-5*(1+math.Abs(num)) {
			t.Fatalf("parameter %d numerical %g analytic %g", j, num, d[j])
		}
	}
}
func TestSplits(t *testing.T) {
	if trainStart+batch*steps > valStart {
		t.Fatal("training and validation overlap")
	}
	for _, p := range panels {
		if p.start+N > trainStart {
			t.Fatal("evaluation in training range")
		}
	}
}
func TestChosenFeedbackAndReplay(t *testing.T) {
	for _, file := range []string{"weights.json", "broad.json"} {
		f := loadFleet(file)
		for _, v := range f {
			best := math.Inf(1)
			step := 0
			for _, c := range v.History {
				if s := c.StableRegret + c.SwitchRegret; s < best {
					step, best = c.Step, s
				}
			}
			if step != v.Selected {
				t.Fatal("checkpoint selection", file)
			}
			buf := new(tape)
			env := trainingWorld(valStart+1, file == "broad.json")
			v.Weights.rollout(buf, &env, nil)
			n := neural{w: &v.Weights}
			for i, o := range buf.obs {
				if n.h != buf.states[i] || n.choose(i+1) != o.a {
					t.Fatal("replay diverged", i)
				}
				n.update(o.a, i+1, o.hit)
				for j := range K {
					if o.a != j {
						env.u[i][j] = 1 - env.u[i][j]
					}
				}
			}
			other := new(tape)
			v.Weights.rollout(other, &env, nil)
			if buf.obs != other.obs || buf.states != other.states {
				t.Fatal("unselected rewards visible")
			}
		}
	}
}
func TestPrior(t *testing.T) {
	b := prior()
	b.update(0, 1, true)
	if math.Abs(b.pre[0]-.6/2.2) > 1e-10 {
		t.Fatal(b)
	}
	for i := 2; i <= T; i++ {
		b.update(i%K, i, i%3 == 1)
		var total float64
		for j := range K {
			if i < 250 && b.post[j] != 0 {
				t.Fatal("early transition")
			}
			total += b.pre[j] + b.post[j]
		}
		if math.Abs(total-1) > 1e-10 {
			t.Fatal("mass", total)
		}
	}
}
