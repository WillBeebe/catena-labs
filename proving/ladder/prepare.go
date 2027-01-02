package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	codeBudget = 24000 // bytes of code shown to a model
	testBudget = 10000 // bytes of failing tests shown on r2
	hintBudget = 5000  // bytes of existing tests shown on r1
)

// task is one proved commit, cut down to what the models see and what judges them.
type task struct {
	ID      string            `json:"id"`
	Repo    string            `json:"repo"`
	Commit  string            `json:"commit"`
	Date    string            `json:"date"`
	Subject string            `json:"subject"`
	HeldOut bool              `json:"held_out"`
	Lines   int               `json:"lines"`
	Module  string            `json:"module"`
	Pkgs    []string          `json:"pkgs"`
	Proof   []string          `json:"proof"`   // top-level tests that fail before and pass after
	Keep    []string          `json:"keep"`    // other tests in those packages that pass with the fix
	Old     map[string]string `json:"old"`     // code before the fix
	Tests   map[string]string `json:"tests"`   // the commit's test files as they were before it
	TestDir string            `json:"testDir"` // where an r1 test goes
	R1      string            `json:"r1,omitempty"`
	R2      string            `json:"r2"`
	Skip    string            `json:"skip,omitempty"` // why the task cannot be used
}

type proved struct {
	Repo, Commit, Date, Subject, Verdict string
	Proof                                []string
}

func git(dir string, args ...string) (string, error) {
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(output), nil
}

func (l *lab) prepare(repos string, inputs []string, maxFiles, maxLines int, hold float64, retry bool) error {
	latest := map[string]proved{} // later files correct earlier ones
	for _, name := range inputs {
		rows, err := readLines[proved](name)
		if err != nil {
			return err
		}
		for _, r := range rows {
			latest[r.Commit] = r
		}
	}
	var tasks []*task
	for _, r := range latest {
		if r.Verdict != "proved" {
			continue
		}
		t, err := newTask(filepath.Join(repos, r.Repo+".git"), r, maxFiles, maxLines)
		if err != nil {
			return fmt.Errorf("%s %s: %w", r.Repo, r.Commit[:8], err)
		}
		if t != nil {
			tasks = append(tasks, t)
		}
	}
	slices.SortFunc(tasks, func(a, b *task) int { return strings.Compare(a.Date+a.ID, b.Date+b.ID) })
	if err := os.MkdirAll(l.path("tasks"), 0o700); err != nil {
		return err
	}
	var group sync.WaitGroup
	slots := make(chan bool, l.jobs)
	failures := make([]error, len(tasks))
	for i, t := range tasks {
		group.Go(func() {
			slots <- true
			defer func() { <-slots }()
			saved := l.path("tasks", t.ID+".json") // an interrupted run keeps what it finished
			if readJSON(saved, t) != nil || t.Skip != "" && retry {
				t.Skip = ""
				if failures[i] = l.check(filepath.Join(repos, t.Repo+".git"), t); failures[i] == nil {
					failures[i] = writeJSON(saved, t)
				}
			}
			fmt.Printf("%-28s %-40.40s %s\n", t.ID, t.Subject, cmpOr(t.Skip, "ok"))
		})
	}
	group.Wait()
	if err := errors.Join(failures...); err != nil {
		return err
	}
	usable := 0
	for _, t := range tasks {
		if t.Skip == "" {
			usable++
		}
	}
	// The newest tasks are held out. No prompt may be tuned on them.
	seen := 0
	for _, t := range tasks {
		if t.Skip == "" {
			seen++
			t.HeldOut = seen > usable-int(float64(usable)*hold)
		}
	}
	fmt.Printf("%d of %d tasks usable\n", usable, len(tasks))
	return writeJSON(l.path("tasks.json"), tasks)
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func testName(name string) bool {
	return strings.HasSuffix(name, "_test.go") || strings.Contains("/"+name, "/testdata/")
}

// newTask returns nil if the commit is out of scope: it must change a few
// existing Go files, by a few lines.
func newTask(repo string, r proved, maxFiles, maxLines int) (*task, error) {
	out, err := git(repo, "diff-tree", "-r", "--no-commit-id", "--name-status", "--no-renames", r.Commit)
	if err != nil {
		return nil, err
	}
	t := &task{ID: r.Repo + "-" + r.Commit[:8], Repo: r.Repo, Commit: r.Commit, Date: r.Date, Subject: r.Subject,
		Old: map[string]string{}, Tests: map[string]string{}}
	tests := map[string]bool{}
	for _, name := range r.Proof { // import/path.TestName/case
		if _, test, ok := strings.Cut(name, ".Test"); ok {
			top, _, _ := strings.Cut("Test"+test, "/")
			tests[top] = true
		}
	}
	t.Proof = sorted(tests)
	for line := range strings.Lines(out) {
		status, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if !strings.HasSuffix(name, ".go") || strings.Contains("/"+name, "/testdata/") {
			continue
		}
		old := ""
		if status != "A" {
			if old, err = git(repo, "show", r.Commit+"^:"+name); err != nil {
				return nil, err
			}
		}
		if testName(name) {
			t.Tests[name] = old
			continue
		}
		if status != "M" {
			return nil, nil
		}
		t.Old[name] = old
	}
	if len(t.Old) == 0 || len(t.Old) > maxFiles {
		return nil, nil
	}
	stat, err := git(repo, append([]string{"diff", "--numstat", r.Commit + "^", r.Commit, "--"}, sorted(t.Old)...)...)
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(stat) {
		var add, del int
		if _, err := fmt.Sscan(line, &add, &del); err != nil {
			return nil, err
		}
		t.Lines += add + del
	}
	if t.Lines > maxLines {
		return nil, nil
	}
	return t, nil
}

// check exports the commit and makes sure the proof still holds when only the
// Go code goes back. It then writes the prompts.
func (l *lab) check(repo string, t *task) error {
	tree := l.path("trees", t.ID)
	if _, err := os.Stat(tree + ".done"); err != nil {
		if err := export(repo, t.Commit, tree); err != nil {
			return err
		}
		if err := os.WriteFile(tree+".done", nil, 0o600); err != nil {
			return err
		}
	}
	if err := l.place(tree, t); err != nil || t.Skip != "" {
		return err
	}
	download(filepath.Join(tree, t.Module), l.path("gomod"))
	after, err := l.goTest(tree, t.Module, ".", t.Pkgs, nil)
	if err != nil {
		return err
	}
	proof := t.full(after)
	if len(proof) < len(t.Proof) {
		t.Skip = "the proof does not run here: " + clip(after.log, 200)
		return nil
	}
	before, err := l.goTest(tree, t.Module, t.proofOnly(), t.Pkgs, t.Old)
	if err != nil {
		return err
	}
	if !before.built {
		t.Skip = "the proof does not build without the fix: " + clip(before.log, 200)
		return nil
	}
	for _, name := range proof {
		if after.tests[name] != "pass" || before.tests[name] != "fail" {
			t.Skip = "the Go code alone does not show the failure"
			return nil
		}
	}
	again, err := l.goTest(tree, t.Module, ".", t.Pkgs, nil) // drops flaky tests
	if err != nil {
		return err
	}
	for _, name := range after.with("pass") {
		if again.tests[name] == "pass" && !slices.Contains(proof, name) {
			t.Keep = append(t.Keep, name)
		}
	}
	code, err := t.excerpt(repo)
	if err != nil {
		return err
	}
	if code == "" {
		t.Skip = "the changed code is too large to show"
		return nil
	}
	if t.R2, err = t.promptR2(tree, code, before, proof); err != nil {
		return err
	}
	return l.describe(repo, tree, t, code)
}

// describe writes the r1 prompt, if the commit says what was wrong and the old
// tests compile against both versions of the code.
func (l *lab) describe(repo, tree string, t *task, code string) error {
	message, err := git(repo, "log", "-1", "--format=%B", t.Commit)
	if err != nil {
		return err
	}
	message = strings.TrimSpace(regexp.MustCompile(`(?mi)^(co-authored-by|signed-off-by|generated with|🤖).*$`).ReplaceAllString(message, ""))
	if len(message) < 100 {
		return nil
	}
	for _, code := range []map[string]string{nil, t.Old} {
		o, err := l.goTest(tree, t.Module, "^$", []string{t.pkgOf(t.TestDir)}, merge(t.Tests, code))
		if err != nil {
			return err
		}
		if !o.built {
			return nil
		}
	}
	t.R1, err = t.promptR1(tree, code, clip(message, 2500))
	return err
}

func export(repo, commit, tree string) error {
	if err := os.MkdirAll(tree, 0o755); err != nil {
		return err
	}
	archive := exec.Command("git", "-C", repo, "archive", commit)
	extract := exec.Command("tar", "-x", "-C", tree)
	pipe, err := archive.StdoutPipe()
	if err != nil {
		return err
	}
	extract.Stdin = pipe
	if err := extract.Start(); err != nil {
		return err
	}
	return errors.Join(archive.Run(), extract.Wait())
}

// place finds the module and the packages that declare the proof.
func (l *lab) place(tree string, t *task) error {
	pkgs := map[string]bool{}
	for name := range t.Tests {
		text, err := os.ReadFile(filepath.Join(tree, name))
		if errors.Is(err, os.ErrNotExist) { // the commit deletes it
			continue
		}
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, text, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(t.Proof, func(test string) bool { return findFunc(file, test) != nil }) {
			continue
		}
		dir := path.Dir(name)
		module := dir
		for {
			if _, err := os.Stat(filepath.Join(tree, module, "go.mod")); err == nil {
				break
			}
			if module == "." {
				t.Skip = "no Go module"
				return nil
			}
			module = path.Dir(module)
		}
		if t.Module != "" && t.Module != module {
			t.Skip = "tests in two modules"
			return nil
		}
		t.Module = module
		pkgs[t.pkgOf(dir)] = true
		if t.TestDir == "" || dir < t.TestDir {
			t.TestDir = dir
		}
	}
	if len(pkgs) == 0 {
		t.Skip = "the proof is not in a changed test file"
	}
	t.Pkgs = sorted(pkgs)
	return nil
}

func (t *task) pkgOf(dir string) string {
	rel, err := filepath.Rel(filepath.FromSlash(t.Module), filepath.FromSlash(dir))
	if err != nil || rel == "." {
		return "."
	}
	return "./" + filepath.ToSlash(rel)
}

func (t *task) proofOnly() string { return "^(" + strings.Join(t.Proof, "|") + ")$" }

// full gives the proof its import paths, as a run reports them.
func (t *task) full(o outcome) []string {
	names := map[string]bool{}
	for name := range o.tests {
		for _, test := range t.Proof {
			if strings.HasSuffix(name, "."+test) {
				names[name] = true
			}
		}
	}
	return sorted(names)
}

// download fetches modules outside the sandbox. It runs no repository code, and
// a failure shows up in the sandboxed build that follows.
func download(dir, modules string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "go", "mod", "download")
	command.Dir = dir
	command.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=", "GOMODCACHE="+modules)
	_ = command.Run()
}

var hunk = regexp.MustCompile(`(?m)^@@ -(\d+)(?:,(\d+))? `)

// excerpt shows the old code: the declarations the fix touches, then as many
// others as fit, nearest first, and only the first line of the rest.
func (t *task) excerpt(repo string) (string, error) {
	type piece struct {
		file         string
		text, short  string
		order, far   int
		touched, all bool
	}
	var pieces []*piece
	budget := codeBudget
	for _, name := range sorted(t.Old) {
		source := t.Old[name]
		diff, err := git(repo, "diff", "-U0", t.Commit+"^", t.Commit, "--", name)
		if err != nil {
			return "", err
		}
		var spans [][2]int
		for _, m := range hunk.FindAllStringSubmatch(diff, -1) {
			from, _ := strconv.Atoi(m[1])
			count := 1
			if m[2] != "" {
				count, _ = strconv.Atoi(m[2])
			}
			spans = append(spans, [2]int{from, from + max(count, 1) - 1})
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "", source, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return "", err
		}
		at := func(p token.Pos) token.Position { return fset.Position(p) }
		var mine []*piece
		for _, d := range file.Decls {
			from := d.Pos()
			short := ""
			switch d := d.(type) {
			case *ast.FuncDecl:
				from = start(d, d.Doc)
				if d.Body != nil {
					short = source[at(d.Pos()).Offset:at(d.Body.Pos()).Offset] + "{ … }"
				}
			case *ast.GenDecl:
				from = start(d, d.Doc)
				short = "// " + d.Tok.String() + " " + strings.Join(genNames(d), ", ") + " …"
			}
			p := &piece{file: name, text: source[at(from).Offset:at(d.End()).Offset], short: short, order: len(mine)}
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.IMPORT {
				p.touched = true
			}
			for _, s := range spans {
				if s[0] <= at(d.End()).Line && s[1] >= at(from).Line {
					p.touched = true
				}
			}
			mine = append(mine, p)
		}
		for _, p := range mine {
			p.far = len(mine)
			for _, q := range mine {
				if q.touched && q.order > 0 {
					p.far = min(p.far, max(p.order-q.order, q.order-p.order))
				}
			}
			budget -= len(p.short) + 2
			if p.touched {
				p.all = true
				budget -= len(p.text)
			}
		}
		pieces = append(pieces, mine...)
	}
	if budget < 0 {
		return "", nil
	}
	near := slices.Clone(pieces)
	slices.SortStableFunc(near, func(a, b *piece) int { return a.far - b.far })
	for _, p := range near {
		if !p.all && len(p.text) <= budget {
			p.all = true
			budget -= len(p.text)
		}
	}
	var b strings.Builder
	last := ""
	for _, p := range pieces {
		if p.file != last {
			if last != "" {
				b.WriteString("```\n\n")
			}
			pkg := regexp.MustCompile(`(?m)^package\s+\w+`).FindString(t.Old[p.file])
			fmt.Fprintf(&b, "```go\n// file: %s\n%s\n\n", p.file, pkg)
			last = p.file
		}
		text := p.short
		if p.all {
			text = p.text
		}
		b.WriteString(text + "\n\n")
	}
	b.WriteString("```\n")
	return b.String(), nil
}

func (t *task) promptR2(tree, code string, before outcome, proof []string) (string, error) {
	var tests strings.Builder
	for _, name := range sorted(t.Tests) {
		text, err := os.ReadFile(filepath.Join(tree, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		for _, test := range t.Proof {
			if body := declaration(string(text), test); body != "" {
				tests.WriteString(body + "\n\n")
			}
		}
	}
	var output strings.Builder
	for _, name := range proof {
		for _, key := range sorted(before.output) {
			if (key == name || strings.HasPrefix(key, name+"/")) && before.tests[key] == "fail" {
				output.WriteString(strings.Join(before.output[key], ""))
			}
		}
	}
	return "A Go test fails because of a bug in the code below. Fix the code so that the test passes and nothing else breaks.\n\n" +
		"Code (bodies shown as { … } exist but are left out):\n\n" + code +
		"\nFailing test:\n\n```go\n" + clip(tests.String(), testBudget) + "\n```\n\nTest output:\n\n```\n" + clip(output.String(), 2000) + "\n```\n\n" +
		"Reply with the code you change and nothing else. Use one ```go block per file, with `// file: <path>` as its first line. " +
		"In it, write every function or declaration that you change or add, complete, from its first line to its last. " +
		"They replace the ones with the same name. Do not repeat declarations that stay the same. " +
		"If you need another import, add an import line. Do not write tests, and do not special-case the test's values.", nil
}

func (t *task) promptR1(tree, code, message string) (string, error) {
	// Tests that were there before the fix show how this package is tested.
	entries, err := os.ReadDir(filepath.Join(tree, t.TestDir))
	if err != nil {
		return "", err
	}
	hint, pkg := "", ""
	for _, e := range entries {
		name := path.Join(t.TestDir, e.Name())
		if !strings.HasSuffix(name, "_test.go") {
			continue
		}
		text, changed := t.Tests[name]
		if !changed {
			data, err := os.ReadFile(filepath.Join(tree, name))
			if err != nil {
				return "", err
			}
			text = string(data)
		}
		if text != "" && (hint == "" || changed && !strings.Contains(hint, "// changed")) {
			hint = text
			if changed {
				hint += "// changed"
			}
		}
	}
	if m := regexp.MustCompile(`(?m)^package\s+\w+`).FindString(hint); m != "" {
		pkg = m
	} else {
		for name, text := range t.Old {
			if path.Dir(name) == t.TestDir {
				pkg = regexp.MustCompile(`(?m)^package\s+\w+`).FindString(text)
			}
		}
	}
	if pkg == "" {
		return "", nil
	}
	prompt := "The Go code below has a bug. This is the description of its fix:\n\n" + quote(message) +
		"\n\nCode before the fix (bodies shown as { … } exist but are left out):\n\n" + code
	if hint != "" {
		prompt += "\nThe start of an existing test file in the package:\n\n```go\n" + clip(strings.TrimSuffix(hint, "// changed"), hintBudget) + "\n```\n"
	}
	return prompt + "\nWrite a test that fails on this code because of the bug, and passes once it is fixed as described. " +
		"Use only functions and types that exist in the code above. " +
		"Reply with one ```go block holding a complete new test file and nothing else. It goes in " + t.TestDir +
		", starts with `" + pkg + "`, has its own imports, and contains one test function named TestLadder. Do not declare anything else that the package may already have.", nil
}

func quote(text string) string { return "> " + strings.ReplaceAll(text, "\n", "\n> ") }

// declaration returns the source of one top-level function, or "".
func declaration(source, name string) string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", source, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return ""
	}
	f := findFunc(file, name)
	if f == nil {
		return ""
	}
	return source[fset.Position(start(f, f.Doc)).Offset:fset.Position(f.End()).Offset]
}

// clip keeps the start of a text, cut at a line.
func clip(text string, limit int) string {
	if len(text) <= limit {
		return strings.TrimRight(text, "\n")
	}
	text = text[:limit]
	if i := strings.LastIndexByte(text, '\n'); i > 0 {
		text = text[:i]
	}
	return strings.ToValidUTF8(text, "") + "\n… (cut)"
}

func merge(a, b map[string]string) map[string]string {
	all := map[string]string{}
	for k, v := range a {
		all[k] = v
	}
	for k, v := range b {
		all[k] = v
	}
	return all
}

func sorted[V any](set map[string]V) []string {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
