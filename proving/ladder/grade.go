package main

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
)

// What happened to a reply. Only solved counts.
const (
	solved   = "solved"
	noCode   = "no-code"  // nothing usable in the reply
	noBuild  = "no-build" // the code does not compile
	noEffect = "no-fail"  // r1: the test passes on the old code
	wrong    = "wrong"    // r1: the test also fails on the fixed code. r2: the test still fails
	breaks   = "breaks"   // r2: the test passes, but another one stops passing
)

type grade struct {
	Task   string `json:"task"`
	Rung   string `json:"rung"`
	Model  string `json:"model"`
	Sample int    `json:"sample"`
	Result string `json:"result"`
	// Red means the test fails on the old code: all that a sandbox can check on
	// r1 before a fix exists.
	Red    bool   `json:"red,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func (g grade) key() string {
	return reply{Task: g.Task, Rung: g.Rung, Model: g.Model, Sample: g.Sample}.key()
}

// accepted reports whether the sandbox would take this reply. On r2 the failing
// test decides. On r1 there is no fix yet, so a test that fails has to do.
func (g grade) accepted() bool { return g.Result == solved || g.Rung == "r1" && g.Red }

func (l *lab) grade() error {
	tasks, err := l.usable()
	if err != nil {
		return err
	}
	byID := map[string]*task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	replies, err := readLines[reply](l.path("replies.jsonl"))
	if err != nil {
		return err
	}
	past, err := readLines[grade](l.path("grades.jsonl"))
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, g := range past {
		done[g.key()] = true
	}
	out, err := openJournal(l.path("grades.jsonl"))
	if err != nil {
		return err
	}
	defer out.file.Close()
	queue := make(chan reply)
	var group sync.WaitGroup
	var mu sync.Mutex
	var failure error
	for range l.jobs {
		group.Go(func() {
			for r := range queue {
				g := grade{Task: r.Task, Rung: r.Rung, Model: r.Model, Sample: r.Sample}
				judge := l.judgeR2
				if r.Rung == "r1" {
					judge = l.judgeR1
				}
				err := judge(byID[r.Task], r.Text, &g)
				if err == nil {
					err = out.add(g)
				}
				if err != nil {
					mu.Lock()
					failure = errors.Join(failure, fmt.Errorf("%s: %w", r.key(), err))
					mu.Unlock()
				}
			}
		})
	}
	for _, r := range replies {
		if !done[r.key()] && byID[r.Task] != nil {
			queue <- r
		}
	}
	close(queue)
	group.Wait()
	return failure
}

func (l *lab) judgeR2(t *task, text string, g *grade) error {
	edited, err := edit(text, t.Old)
	if err != nil {
		g.Result, g.Detail = noCode, err.Error()
		if !errors.Is(err, errNoCode) {
			g.Result = noBuild
		}
		return nil
	}
	tree, code := l.path("trees", t.ID), merge(t.Old, edited)
	o, err := l.goTest(tree, t.Module, t.proofOnly(), t.Pkgs, code)
	if err != nil {
		return err
	}
	if !o.built {
		g.Result, g.Detail = noBuild, clip(o.log, 400)
		return nil
	}
	if !o.passes(t.full(o)) || len(t.full(o)) < len(t.Proof) {
		g.Result, g.Detail = wrong, clip(strings.Join(failures(o), ""), 400)
		return nil
	}
	// The whole package, which also repeats the failing test.
	o, err = l.goTest(tree, t.Module, ".", t.Pkgs, code)
	if err != nil {
		return err
	}
	if !o.passes(t.full(o)) {
		g.Result, g.Detail = wrong, "passed once, then failed"
		return nil
	}
	if lost := slices.DeleteFunc(slices.Clone(t.Keep), func(name string) bool { return o.tests[name] == "pass" }); len(lost) > 0 {
		g.Result, g.Detail = breaks, clip(strings.Join(lost, " "), 400)
		return nil
	}
	g.Result = solved
	return nil
}

func (l *lab) judgeR1(t *task, text string, g *grade) error {
	blocks := codeBlocks(text)
	if len(blocks) == 0 {
		g.Result = noCode
		return nil
	}
	test := slices.MaxFunc(blocks, func(a, b string) int { return len(a) - len(b) })
	file, err := parser.ParseFile(token.NewFileSet(), "", test, parser.SkipObjectResolution)
	if err != nil {
		g.Result, g.Detail = noBuild, err.Error()
		return nil
	}
	if findFunc(file, "TestLadder") == nil {
		g.Result, g.Detail = noCode, "no TestLadder"
		return nil
	}
	if fixed, err := fixImports(test, nil); err == nil {
		test = fixed
	}
	tree, pkg := l.path("trees", t.ID), []string{t.pkgOf(t.TestDir)}
	files := merge(t.Tests, map[string]string{path.Join(t.TestDir, "zz_ladder_test.go"): test})
	run := func(code map[string]string) (outcome, string, error) {
		o, err := l.goTest(tree, t.Module, "^TestLadder$", pkg, merge(files, code))
		for name, got := range o.tests {
			if strings.HasSuffix(name, ".TestLadder") {
				return o, got, err
			}
		}
		return o, "", err
	}
	old, before, err := run(t.Old)
	if err != nil {
		return err
	}
	if !old.built {
		g.Result, g.Detail = noBuild, clip(old.log, 400)
		return nil
	}
	if before != "fail" {
		g.Result = noEffect
		return nil
	}
	g.Red = true
	// Three runs on each side, as the miner does.
	for i := range 3 {
		o, after, err := run(nil)
		if err != nil {
			return err
		}
		if !o.built || after != "pass" {
			g.Result, g.Detail = wrong, clip(strings.Join(failures(o), "")+o.log, 400)
			return nil
		}
		if i == 2 {
			break
		}
		if _, before, err = run(t.Old); err != nil {
			return err
		}
		if before != "fail" {
			g.Result, g.Detail = noEffect, "failed once, then passed"
			return nil
		}
	}
	g.Result = solved
	return nil
}

func failures(o outcome) []string {
	var lines []string
	for _, name := range o.with("fail") {
		for _, line := range o.output[name] {
			if !strings.HasPrefix(line, "===") && !strings.HasPrefix(strings.TrimSpace(line), "---") {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

// score counts tasks, not replies.
type score struct{ tasks, first, best int }

func (l *lab) report(w io.Writer) error {
	tasks, err := l.usable()
	if err != nil {
		return err
	}
	replies, err := readLines[reply](l.path("replies.jsonl"))
	if err != nil {
		return err
	}
	grades, err := readLines[grade](l.path("grades.jsonl"))
	if err != nil {
		return err
	}
	type line struct{ model, rung string }
	byKey, labels := map[string]grade{}, map[line]int{}
	results := map[line]map[string]int{}
	for _, g := range grades {
		byKey[g.key()] = g
		k := line{g.Model, g.Rung}
		labels[k] = max(labels[k], g.Sample+1)
		if results[k] == nil {
			results[k] = map[string]int{}
		}
		results[k][g.Result]++
	}
	cost := map[line][3]int64{}
	for _, r := range replies {
		c := cost[line{r.Model, r.Rung}]
		cost[line{r.Model, r.Rung}] = [3]int64{c[0] + 1, c[1] + int64(r.Output), c[2] + r.Millis}
	}
	keys := make([]line, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b line) int { return strings.Compare(a.rung+a.model, b.rung+b.model) })
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "rung\tmodel\ttasks\tone try\tbest of n\tn\ttokens\tseconds\tresults")
	for _, held := range []bool{false, true} {
		fmt.Fprintf(table, "held out: %v\n", held)
		for _, k := range keys {
			var s score
			for _, t := range tasks {
				if t.HeldOut != held {
					continue
				}
				if _, ok := byKey[reply{Task: t.ID, Rung: k.rung, Model: k.model}.key()]; !ok {
					continue
				}
				s.tasks++
				chosen := false
				for i := range labels[k] {
					g, ok := byKey[reply{Task: t.ID, Rung: k.rung, Model: k.model, Sample: i}.key()]
					if !ok {
						continue
					}
					win := g.Result == solved
					if i == 0 && win {
						s.first++
					}
					if !chosen && g.accepted() {
						chosen = true
						if win {
							s.best++
						}
					}
				}
			}
			c := cost[k]
			fmt.Fprintf(table, "%s\t%s\t%d\t%d\t%d\t%d\t%d\t%.0f\t%v\n", k.rung, k.model, s.tasks, s.first, s.best, labels[k],
				c[1]/max(c[0], 1), float64(c[2])/1000/float64(max(c[0], 1)), results[k])
		}
	}
	return table.Flush()
}
