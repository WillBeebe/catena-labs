package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"sync"

	"github.com/WillBeebe/cogitamus/base"
)

type comparison struct {
	panel string
	start uint64
	seeds int
}

var heldout = []comparison{{"fixed", 40_000_000, 8192}, {"variable", 41_000_000, 8192}, {"bridge", 4_000_000, 64}}
var sequential = comparison{"online", 42_000_000, 2048}

func boundary(panel string, seed uint64) int {
	r := rand.New(rand.NewPCG(seed, 97))
	switch panel {
	case "online", "repeat":
		return 250 + r.IntN(501)
	case "variable":
		return 24 + r.IntN(65)
	case "fixed", "bridge":
		return 64
	default:
		panic(panel)
	}
}

func (s *selector) route(mode string, f *routingModels, coin *rand.Rand, b, a int) int {
	if b == a {
		return a
	}
	switch mode {
	case "Short":
		return f.Short.pick(b, a, s.inputs(b, a))
	case "Long":
		return f.Long.pick(b, a, s.inputs(b, a))
	case "Recent":
		return s.recent(b, a)
	case "Blind10":
		if coin.IntN(10) == 0 {
			return b
		}
		return a
	case "Coin":
		if coin.IntN(2) == 1 {
			return b
		}
		return a
	default:
		panic(mode)
	}
}

func shortRow(out *strings.Builder, m base.Model, f *routingModels, w *world, id uint64) {
	s := newSelector(m)
	fillUniform(s, w, id)
	b, a := s.proposals()
	fmt.Fprintf(out, ",%d,%d,%d,%d", w.first, w.best(96), b, a)
	coin := rand.New(rand.NewPCG(id, 863))
	for _, mode := range []string{"Short", "Recent", "Coin"} {
		fmt.Fprintf(out, ",%d", s.route(mode, f, coin, b, a))
	}
	fmt.Fprintf(out, ",%d,%d\n", s.four.choose(97), s.life.choose(97))
}

// Only the evaluator sees the reference boundary. In stable twins w.cut=T.
type onlineStats struct {
	misses, hits, early, after, oldBefore, oldAfter int
	disagree, basePicks, earlyDisagree, earlyBase   int
}

func onlineRun(m base.Model, f *routingModels, w *world, id uint64, ref int, mode string) (z onlineStats) {
	var p *policy
	var s *selector
	switch mode {
	case "Adapt", "Base", "four", "lifetime":
		p = newPolicy(mode, m, id)
	default:
		s = newSelector(m)
	}
	coin := rand.New(rand.NewPCG(id, 863))
	for t := range T {
		var i int
		early := t >= ref && t < ref+100
		if s != nil {
			b, a := s.proposals()
			i = s.route(mode, f, coin, b, a)
			if b != a {
				z.disagree++
				if i == b {
					z.basePicks++
				}
				if early {
					z.earlyDisagree++
					if i == b {
						z.earlyBase++
					}
				}
			}
		} else {
			i = p.choose(t + 1)
		}
		hit := w.reward(t, i)
		if s != nil {
			s.observe(i, hit)
		} else {
			p.update(i, t+1, hit)
		}
		if hit {
			z.hits++
		}
		if i != w.best(t) {
			z.misses++
			if early {
				z.early++
			}
			if t >= ref {
				z.after++
			}
		}
		if i == w.first {
			if t >= ref-100 && t < ref {
				z.oldBefore++
			}
			if early {
				z.oldAfter++
			}
		}
	}
	return
}

var onlineNames = []string{"Base", "Adapt", "Long", "Short", "Recent", "Coin", "four", "lifetime"}

func pairedRows(m base.Model, f *routingModels, p comparison, id uint64) string {
	var out strings.Builder
	w := generate(id)
	ref := boundary(p.panel, id)
	for level, offset := range []float64{-.2, 0, .2} {
		w.offset = offset
		for shift := range 2 {
			w.cut = T
			if shift == 1 {
				w.cut = ref
			}
			prefix := fmt.Sprintf("%s,%d,%s,%d,%d", p.panel, id, []string{"low", "center", "high"}[level], shift, ref)
			if p.panel != "online" && p.panel != "repeat" {
				out.WriteString(prefix)
				shortRow(&out, m, f, &w, id)
				continue
			}
			names := onlineNames
			if p.panel == "repeat" {
				names = append(names, "Blind10")
			}
			for _, name := range names {
				z := onlineRun(m, f, &w, id, ref, name)
				fmt.Fprintf(&out, "%s,%s,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d\n", prefix, name, z.misses, z.hits, z.early, z.after, z.oldBefore, z.oldAfter, z.disagree, z.basePicks, z.earlyDisagree, z.earlyBase)
			}
		}
	}
	return out.String()
}

func evalSelectors(mode string) {
	var f routingModels
	if err := json.NewDecoder(os.Stdin).Decode(&f); err != nil {
		panic(err)
	}
	if f.Names != featureNames || f.Short.Samples <= 0 || f.Long.Samples <= 0 {
		panic("invalid selector checkpoint")
	}
	out := bufio.NewWriter(os.Stdout)
	tests := heldout
	header := "panel,seed,rate,shift,ref,"
	if mode != "selector-short" {
		tests = []comparison{sequential}
		if mode == "selector-repeat" {
			tests = []comparison{{"repeat", 43_000_000, 2048}}
		}
		header += "policy,misses,hits,early_misses,after_misses,old_before,old_after,disagree,base_picks,early_disagree,early_base"
	} else {
		header += "first,best,Base,Adapt,Short,Recent,Coin,four,lifetime"
	}
	fmt.Fprintln(out, header)
	m := lesson()
	for _, p := range tests {
		rows := make([]string, p.seeds)
		var jobs sync.WaitGroup
		for j := range 16 {
			jobs.Go(func() {
				for i := j; i < p.seeds; i += 16 {
					rows[i] = pairedRows(m, &f, p, p.start+uint64(i))
				}
			})
		}
		jobs.Wait()
		for _, row := range rows {
			out.WriteString(row)
		}
	}
	if err := out.Flush(); err != nil {
		panic(err)
	}
}
