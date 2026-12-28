package main

import (
	"github.com/WillBeebe/cogitamus/base"
	"math"
	"math/rand/v2"
	"testing"
)

func TestBeta(t *testing.T) {
	r := rand.New(rand.NewPCG(55555, 11))
	const n = 100000
	for _, ab := range [][2]float64{{1, 1}, {3, 7}, {1.01, 3.6}, {600, 400}} {
		a, b := ab[0], ab[1]
		sum, sq := 0., 0.
		for range n {
			x, y := gamma(r, a), gamma(r, b)
			p := x / (x + y)
			sum += p
			sq += p * p
		}
		if math.Abs(sum/n-a/(a+b)) > .004 || math.Abs(sq/n-a*(a+1)/((a+b)*(a+b+1))) > .004 {
			t.Fatal(ab, sum/n, sq/n)
		}
	}
}
func TestChange(t *testing.T) {
	b := newPolicy("changepoint_TS", base.Model{}, 1).cp
	b.update(0, 1, true)
	b.update(0, 2, true)
	want := .999 * (.999 * 2 / 3) / (.999*2/3 + .001*.5)
	if math.Abs(b.mass[0]-want) > 1e-12 || b.mass[2] != .001 {
		t.Fatal(b.mass[:3])
	}
	for i := 3; i <= T; i++ {
		b.update(i%K, i, i%7 == 0)
		sum := 0.
		for _, w := range b.mass[:i+1] {
			sum += w
		}
		if math.Abs(sum-1) > 1e-10 {
			t.Fatal(i, sum)
		}
	}
}
func TestWindows(t *testing.T) {
	p := newPolicy("four", base.Model{}, 42)
	for j := range 8 {
		p.update(0, j+1, j < 4)
	}
	if p.win[0] != 0 || p.loss[0] != 4 {
		t.Fatal(p.win, p.loss)
	}
}
func TestScoring(t *testing.T) {
	// A certain success at every pull keeps a greedy reader on source zero.
	w := world{first: 0, second: 1, cut: T / 2}
	for _, shift := range []bool{false, true} {
		s := run(&w, shift, newPolicy("lifetime", base.Model{}, 5))
		want := result{hits: T}
		if shift {
			want.missed = T / 2
			want.lateMiss = T / 2
			want.earlyMiss = 100
		}
		if s != want {
			t.Fatal(s, want)
		}
	}
}
func TestReplay(t *testing.T) {
	m := lesson()
	if m.Contrast != .69481 || m.Persistence != .980004 {
		t.Fatal(m)
	}
	for seed := range uint64(6) {
		w := generate(seed)
		if w.first == w.second {
			t.Fatal("no switch")
		}
		for _, mode := range methods {
			a := run(&w, false, newPolicy(mode, m, seed))
			b := run(&w, true, newPolicy(mode, m, seed))
			if a.missed-a.lateMiss != b.missed-b.lateMiss {
				t.Fatal("prefix mismatch", mode, seed)
			}
			if run(&w, true, newPolicy(mode, m, seed)) != b {
				t.Fatal("failed replay", mode, seed)
			}
		}
	}
}
