// Command miner finds commits whose own tests prove a fix.
//
// For every candidate commit it runs the commit's changed Go tests twice: once
// on the commit, and once with every other file put back to the parent. A
// commit is "proved" only if at least one test fails before and passes after,
// every time it is repeated. Execution is the only judge.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Verdicts. Only proved counts as a true fail-before, pass-after commit.
const (
	proved     = "proved"      // a test fails before and passes after
	newAPI     = "new-api"     // tests need code the commit adds, and no other test fails before
	noFailure  = "no-failure"  // the tests also pass before
	unstable   = "unstable"    // it looked proved, but a repeat disagreed
	failsAfter = "fails-after" // no changed test passes on the commit here
	unbuilt    = "unbuilt"     // the tests do not compile on the commit here
	noTests    = "no-tests"    // no runnable Go test in the changed files
)

var (
	keyword  = regexp.MustCompile(`(?i)\b(fix(es|ed)?|bugs?|regress\w*|repair\w*|hotfix|race|leaks?|crash\w*|deadlock\w*|wrong|broken|incorrect\w*)\b`)
	testFile = regexp.MustCompile(`(_test\.(go|exs|py|cjs)|\.test\.[jt]sx?|(^|/)test_[^/]*\.py|Tests?\.swift)$`)
	codeFile = regexp.MustCompile(`\.(go|exs?|erl|py|[jt]sx?|[cm]js|swift|fari|sql|sh|rs|c|html|css)$`)
)

type change struct{ status, name string }

type commit struct {
	Hash, Parent, Date, Subject string
	changes                     []change
}

type result struct {
	Repo    string   `json:"repo"`
	Commit  string   `json:"commit"`
	Date    string   `json:"date"`
	Subject string   `json:"subject"`
	Verdict string   `json:"verdict"`
	Proof   []string `json:"proof,omitempty"`  // tests that fail before and pass after
	NewAPI  []string `json:"newApi,omitempty"` // packages where some test does not compile before
	Tests   int      `json:"tests"`            // changed-file tests that pass after
	Hung    []string `json:"hung,omitempty"`   // tests skipped because they time out on the commit
	Detail  string   `json:"detail,omitempty"`
	Seconds float64  `json:"seconds"`
}

type miner struct {
	repo, name, work, wrap string
	cache, modules         string
	timeout                time.Duration
	repeat                 int
	cacheLimit             int64
	building               sync.RWMutex // held to write while the cache is emptied
}

func main() {
	repo := flag.String("repo", "", "git repository to mine (only read, apart from its worktree list)")
	work := flag.String("work", "", "scratch directory for checkouts and caches")
	out := flag.String("out", "", "JSON Lines results; finished commits are skipped on a rerun")
	jobs := flag.Int("j", 2, "commits to test at once")
	all := flag.Bool("all", false, "consider every commit that changes code and tests, not only ones described as fixes")
	list := flag.Bool("list", false, "list the candidates and stop")
	wrap := flag.String("wrap", "", "command placed before every test run, such as a sandbox")
	timeout := flag.Duration("timeout", time.Minute, "time limit for one test run")
	cacheLimit := flag.Int64("cache", 6<<30, "empty the build cache when it passes this many bytes")
	repeat := flag.Int("repeat", 2, "extra runs that must agree before a commit is proved")
	only := flag.String("only", "", "test just the commits whose hash starts with this")
	flag.Parse()
	if err := run(*repo, *work, *out, *wrap, *only, *jobs, *repeat, *cacheLimit, *timeout, *all, *list); err != nil {
		fmt.Fprintln(os.Stderr, "miner:", err)
		os.Exit(1)
	}
}

func run(repo, work, out, wrap, only string, jobs, repeat int, cacheLimit int64, timeout time.Duration, all, list bool) error {
	if repo == "" || !list && (work == "" || out == "") {
		return errors.New("-repo, -work and -out are required")
	}
	repo, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	commits, err := candidates(repo, all)
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(filepath.Base(repo), ".git")
	commits = slices.DeleteFunc(commits, func(c commit) bool { return !strings.HasPrefix(c.Hash, only) })
	if list {
		for _, c := range commits {
			fmt.Printf("%s %s %s\n", c.Hash[:12], c.Date, c.Subject)
		}
		return nil
	}
	if work, err = filepath.Abs(work); err != nil {
		return err
	}
	done, err := finished(out, name)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	m := &miner{repo: repo, name: name, work: work, wrap: wrap, timeout: timeout, repeat: repeat,
		cache: filepath.Join(work, name+"-cache"), cacheLimit: cacheLimit, modules: filepath.Join(work, "gomod")}
	queue, results, failures := make(chan commit), make(chan result), make(chan error, jobs)
	var workers sync.WaitGroup
	for i := range jobs {
		workers.Go(func() {
			if err := m.worker(i, queue, results); err != nil {
				failures <- err
				for range queue { // let the feeder finish
				}
			}
		})
	}
	go func() {
		for _, c := range commits {
			if !done[c.Hash] {
				queue <- c
			}
		}
		close(queue)
		workers.Wait()
		close(results)
	}()
	encoder := json.NewEncoder(file)
	encoder.SetEscapeHTML(false)
	var writeErr error
	for r := range results {
		writeErr = errors.Join(writeErr, encoder.Encode(r))
		fmt.Printf("%-18s %s %-11s %5.1fs %s\n", r.Repo, r.Commit[:10], r.Verdict, r.Seconds, r.Subject)
	}
	close(failures)
	for err := range failures {
		writeErr = errors.Join(writeErr, err)
	}
	return writeErr
}

func finished(name, repo string) (map[string]bool, error) {
	done := map[string]bool{}
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return done, nil
	}
	if err != nil {
		return nil, err
	}
	for line := range bytes.Lines(data) {
		var r result
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if r.Repo == repo {
			done[r.Commit] = true
		}
	}
	return done, nil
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

// candidates returns the non-merge commits that change code and tests together.
// Commits with the same patch are counted once, keeping the oldest.
func candidates(repo string, all bool) ([]commit, error) {
	log, err := git(repo, "log", "--reverse", "--no-merges", "--no-renames", "--name-status", "-z",
		"--date=short", "--format=%x01%H%x02%P%x02%ad%x02%s%x02%b%x02")
	if err != nil {
		return nil, err
	}
	var found []commit
	patches := map[string]bool{}
	for _, entry := range strings.Split(log, "\x01")[1:] {
		fields := strings.SplitN(entry, "\x02", 6)
		if len(fields) != 6 || fields[1] == "" {
			continue // a root commit has no earlier code to fail on
		}
		c := commit{Hash: fields[0], Parent: fields[1], Date: fields[2], Subject: fields[3]}
		if !all && !keyword.MatchString(fields[3]+"\n"+fields[4]) {
			continue
		}
		names := strings.Split(strings.Trim(fields[5], "\x00\n"), "\x00")
		tests, code := false, false
		for i := 0; i+1 < len(names); i += 2 {
			ch := change{strings.TrimSpace(names[i]), names[i+1]}
			c.changes = append(c.changes, ch)
			if isTest(ch.name) {
				tests = tests || ch.status != "D" && testFile.MatchString(ch.name)
			} else if codeFile.MatchString(ch.name) {
				code = true
			}
		}
		if !tests || !code {
			continue
		}
		id, err := patchID(repo, c.Hash)
		if err != nil {
			return nil, err
		}
		if patches[id] {
			continue
		}
		patches[id] = true
		found = append(found, c)
	}
	return found, nil
}

func patchID(repo, hash string) (string, error) {
	diff, err := git(repo, "diff-tree", "-p", hash)
	if err != nil {
		return "", err
	}
	command := exec.Command("git", "patch-id", "--stable")
	command.Stdin = strings.NewReader(diff)
	output, err := command.Output()
	if err != nil {
		return "", err
	}
	id, _, _ := strings.Cut(string(output), " ")
	if id == "" { // mode-only or binary changes
		id = hash
	}
	return id, nil
}

// isTest reports files that belong to the tests and so stay at the commit.
func isTest(name string) bool {
	return testFile.MatchString(name) || strings.Contains("/"+name, "/testdata/")
}

func (m *miner) worker(i int, queue <-chan commit, results chan<- result) (err error) {
	tree := filepath.Join(m.work, fmt.Sprintf("%s-%d", m.name, i))
	if _, err := git(m.repo, "worktree", "add", "--force", "--detach", tree, "HEAD"); err != nil {
		return err
	}
	defer func() {
		_, removeErr := git(m.repo, "worktree", "remove", "--force", tree)
		err = errors.Join(err, removeErr)
	}()
	for c := range queue {
		if err := m.trim(); err != nil {
			return err
		}
		start := time.Now()
		m.building.RLock()
		r, err := m.examine(tree, c)
		m.building.RUnlock()
		if err != nil {
			return fmt.Errorf("%s: %w", c.Hash[:12], err)
		}
		r.Seconds = time.Since(start).Round(100 * time.Millisecond).Seconds()
		results <- r
	}
	return nil
}

// trim empties the build cache between commits: old commits fill a disk quickly.
func (m *miner) trim() error {
	m.building.Lock()
	defer m.building.Unlock()
	var size int64
	err := filepath.WalkDir(m.cache, func(_ string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err == nil {
			size += info.Size()
		}
		return err
	})
	if errors.Is(err, os.ErrNotExist) || err == nil && size <= m.cacheLimit {
		return nil
	}
	return errors.Join(err, os.RemoveAll(m.cache))
}

type target struct {
	module string
	pkgs   []string
	run    string
	skip   []string // tests that hang here even on the commit
}

func (m *miner) examine(tree string, c commit) (result, error) {
	r := result{Repo: m.name, Commit: c.Hash, Date: c.Date, Subject: c.Subject}
	if err := checkout(tree, c.Hash); err != nil {
		return r, err
	}
	targets, err := findTargets(tree, c.changes)
	if err != nil {
		return r, err
	}
	if len(targets) == 0 {
		r.Verdict = noTests
		return r, nil
	}
	for _, t := range targets {
		m.download(filepath.Join(tree, t.module))
	}
	after, err := m.test(tree, targets)
	if err != nil {
		return r, err
	}
	// A hang stops the rest of its package, so skip the hung tests and go again.
	for round := 0; len(after.hung()) > 0 && round < 4; round++ {
		r.Hung = append(r.Hung, after.hung()...)
		for i := range targets {
			targets[i].skip = r.Hung
		}
		if after, err = m.test(tree, targets); err != nil {
			return r, err
		}
	}
	passed := after.with("pass")
	r.Tests = len(passed)
	if len(passed) == 0 {
		r.Verdict, r.Detail = failsAfter, after.detail()
		if len(after.unbuilt) > 0 {
			r.Verdict = unbuilt
		}
		return r, nil
	}
	if err := revert(tree, c); err != nil {
		return r, err
	}
	for _, t := range targets {
		m.download(filepath.Join(tree, t.module))
	}
	before, err := m.test(tree, targets)
	if err != nil {
		return r, err
	}
	r.NewAPI = before.unbuilt
	if len(before.unbuilt) > 0 {
		pruned, err := m.prune(tree, targets)
		if err != nil {
			return r, err
		}
		if pruned {
			if before, err = m.test(tree, targets); err != nil {
				return r, err
			}
		}
	}
	proof := intersect(before.with("fail"), passed)
	if absent := before.absent(c.changes); len(absent) > 0 {
		proof = slices.DeleteFunc(proof, func(name string) bool { return absent[name] })
		for name := range absent {
			r.NewAPI = append(r.NewAPI, before.origin[name].pkg)
		}
		slices.Sort(r.NewAPI)
		r.NewAPI = slices.Compact(r.NewAPI)
	}
	if len(proof) == 0 {
		r.Verdict = noFailure
		if len(r.NewAPI) > 0 {
			r.Verdict, r.Detail = newAPI, before.detail()
		}
		return r, nil
	}
	// A flaky test can look like a fix, so both sides must repeat.
	targets = before.narrow(targets, proof)
	for range m.repeat {
		again, err := m.test(tree, targets)
		if err != nil {
			return r, err
		}
		proof = intersect(proof, again.with("fail"))
	}
	if err := checkout(tree, c.Hash); err != nil {
		return r, err
	}
	for range m.repeat {
		again, err := m.test(tree, targets)
		if err != nil {
			return r, err
		}
		proof = intersect(proof, again.with("pass"))
	}
	r.Verdict, r.Proof = proved, proof
	r.Detail = before.why(proof)
	if len(proof) == 0 {
		r.Verdict = unstable
	}
	return r, nil
}

func checkout(tree, hash string) error {
	if _, err := git(tree, "checkout", "--quiet", "--force", "--detach", hash); err != nil {
		return err
	}
	_, err := git(tree, "clean", "-ffdxq")
	return err
}

// revert puts everything except the tests back to the parent commit.
func revert(tree string, c commit) error {
	var restore []string
	for _, ch := range c.changes {
		if isTest(ch.name) {
			continue
		}
		if ch.status != "A" {
			restore = append(restore, ch.name)
		} else if err := os.Remove(filepath.Join(tree, ch.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for chunk := range slices.Chunk(restore, 200) {
		if _, err := git(tree, append([]string{"--literal-pathspecs", "checkout", "--quiet", c.Parent, "--"}, chunk...)...); err != nil {
			return err
		}
	}
	return nil
}

// findTargets groups the changed Go test files by module, and selects the tests they declare.
func findTargets(tree string, changes []change) ([]target, error) {
	type group struct {
		pkgs, tests map[string]bool
	}
	modules := map[string]group{}
	for _, ch := range changes {
		if ch.status == "D" || !strings.HasSuffix(ch.name, "_test.go") || strings.Contains("/"+ch.name, "/testdata/") {
			continue
		}
		module, ok := moduleOf(tree, path.Dir(ch.name))
		if !ok {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(tree, ch.name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, d := range file.Decls {
			f, ok := d.(*ast.FuncDecl)
			if !ok || f.Recv != nil || f.Name.Name == "TestMain" || !strings.HasPrefix(f.Name.Name, "Test") {
				continue
			}
			g, ok := modules[module]
			if !ok {
				g = group{map[string]bool{}, map[string]bool{}}
				modules[module] = g
			}
			rel, err := filepath.Rel(filepath.FromSlash(module), filepath.FromSlash(path.Dir(ch.name)))
			if err != nil {
				return nil, err
			}
			g.pkgs["./"+filepath.ToSlash(rel)] = true
			g.tests[f.Name.Name] = true
		}
	}
	var targets []target
	for module, g := range modules {
		targets = append(targets, target{module: module, pkgs: sorted(g.pkgs), run: "^(" + strings.Join(sorted(g.tests), "|") + ")$"})
	}
	slices.SortFunc(targets, func(a, b target) int { return strings.Compare(a.module, b.module) })
	return targets, nil
}

// narrow keeps only the tests that look like proof, so repeats are quick. It
// may keep a package too many, never one too few.
func (o outcome) narrow(targets []target, proof []string) []target {
	tests := map[string]bool{}
	for _, name := range proof {
		tests[o.origin[name].test] = true
	}
	var narrowed []target
	for _, t := range targets {
		t.run = "^(" + strings.Join(sorted(tests), "|") + ")$"
		t.pkgs = slices.DeleteFunc(slices.Clone(t.pkgs), func(pkg string) bool {
			for _, name := range proof {
				if pkg == "./." || strings.HasSuffix(o.origin[name].pkg, strings.TrimPrefix(pkg, ".")) {
					return false
				}
			}
			return true
		})
		if len(t.pkgs) > 0 {
			narrowed = append(narrowed, t)
		}
	}
	return narrowed
}

func moduleOf(tree, dir string) (string, bool) {
	for {
		if _, err := os.Stat(filepath.Join(tree, dir, "go.mod")); err == nil {
			return dir, true
		}
		if dir == "." || dir == "/" {
			return "", false
		}
		dir = path.Dir(dir)
	}
}

func sorted(set map[string]bool) []string {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func intersect(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(name string) bool { return !slices.Contains(b, name) })
}

// download fetches modules outside the sandbox. It runs no repository code, and
// a failure shows up in the sandboxed build that follows.
func (m *miner) download(dir string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "go", "mod", "download")
	command.Dir = dir
	command.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=", "GOMODCACHE="+m.modules)
	_ = command.Run()
}

func newOutcome() outcome {
	return outcome{tests: map[string]string{}, origin: map[string]origin{}, output: map[string][]string{}, timeout: map[string]bool{}}
}

type origin struct{ pkg, test string } // test is the top-level one

type outcome struct {
	tests   map[string]string // "package.Test" to pass, fail or skip
	origin  map[string]origin
	output  map[string][]string
	timeout map[string]bool // packages stopped by the time limit
	unbuilt []string
	log     string
}

// hung lists the top-level tests that were running when a package timed out.
func (o outcome) hung() []string {
	names := map[string]bool{}
	for _, name := range o.with("fail") {
		if o.timeout[o.origin[name].pkg] {
			names[o.origin[name].test] = true
		}
	}
	return sorted(names)
}

// absent finds the tests that could not open a file the commit adds, and the
// tests around them. Like a call to a new function, that is not a bug.
func (o outcome) absent(changes []change) map[string]bool {
	names := map[string]bool{}
	for test, lines := range o.output {
		for _, line := range lines {
			if !strings.Contains(line, "no such file or directory") {
				continue
			}
			for _, ch := range changes {
				if ch.status == "A" && !isTest(ch.name) && strings.Contains(line, filepath.Base(ch.name)) {
					for name := test; name != ""; name = parentTest(name) {
						names[name] = true
					}
				}
			}
		}
	}
	return names
}

// parentTest turns example.com/pkg.TestA/case into example.com/pkg.TestA.
func parentTest(name string) string {
	slash := strings.LastIndex(name, "/")
	if slash < 0 || !strings.Contains(name[:slash], ".Test") {
		return ""
	}
	return name[:slash]
}

func (o outcome) with(action string) []string {
	var names []string
	for name, got := range o.tests {
		if got == action {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (o outcome) detail() string { return clip(o.log) }

// why returns the first useful line that a failing test printed.
func (o outcome) why(names []string) string {
	for _, name := range names {
		for _, line := range o.output[name] {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "===") && !strings.HasPrefix(line, "---") {
				return clip(line)
			}
		}
	}
	return ""
}

func clip(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 400 {
		text = string(runes[:400]) + "…"
	}
	return text
}

func (m *miner) test(tree string, targets []target) (outcome, error) {
	o := newOutcome()
	for _, t := range targets {
		if err := m.goTest(tree, t, &o); err != nil {
			return o, err
		}
	}
	slices.Sort(o.unbuilt)
	return o, nil
}

// prune asks the compiler for every error, without running anything, and removes
// the tests that cause them until the rest compile or an error cannot be removed.
func (m *miner) prune(tree string, targets []target) (bool, error) {
	any := false
	for _, t := range targets {
		t.run = "^$"
		for range 8 {
			o := newOutcome()
			if err := m.goTest(tree, t, &o, "-gcflags=-e"); err != nil {
				return false, err
			}
			if len(o.unbuilt) == 0 {
				break
			}
			pruned, err := prune(filepath.Join(tree, t.module), o.log)
			if err != nil {
				return false, err
			}
			if !pruned {
				break
			}
			any = true
		}
	}
	return any, nil
}

func (m *miner) goTest(tree string, t target, o *outcome, flags ...string) error {
	home, err := os.MkdirTemp(m.work, "h")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	args := append(strings.Fields(m.wrap), "go", "test", "-json", "-vet=off", "-count=1", "-p=2", "-parallel=4",
		"-timeout="+m.timeout.String(), "-run="+t.run)
	if len(t.skip) > 0 {
		args = append(args, "-skip=^("+strings.Join(t.skip, "|")+")$")
	}
	args = append(append(args, flags...), t.pkgs...)
	// The limit inside go test is per package; this one also covers a stuck build.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute+time.Duration(len(t.pkgs))*m.timeout)
	defer cancel()
	command := exec.CommandContext(ctx, args[0], args[1:]...)
	command.Dir = filepath.Join(tree, t.module)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = 5 * time.Second
	// Tests get no caller environment, so they cannot see credentials or services.
	command.Env = []string{
		"PATH=" + toolPath(), "HOME=" + home, "TMPDIR=" + home, "LANG=en_US.UTF-8",
		"GOCACHE=" + m.cache, "GOMODCACHE=" + m.modules, "GOPATH=" + filepath.Join(home, "go"),
		"GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly -buildvcs=false", "GOTELEMETRY=off",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=miner", "GIT_AUTHOR_EMAIL=miner@example.invalid",
		"GIT_COMMITTER_NAME=miner", "GIT_COMMITTER_EMAIL=miner@example.invalid",
	}
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err = command.Run()
	_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL) // anything a test left running
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		return err
	}
	o.read(t.module, &stdout)
	o.log += stderr.String()
	return nil
}

// toolPath is the caller's PATH. On a Mac the developer tools come first: Apple's
// /usr/bin/git is a launcher that writes a cache outside the sandbox, and its
// error for that ends up in the git output the tests read.
var toolPath = sync.OnceValue(func() string {
	path := os.Getenv("PATH")
	if runtime.GOOS != "darwin" {
		return path
	}
	git, err := exec.Command("/usr/bin/xcrun", "--find", "git").Output()
	if err != nil {
		return path
	}
	return filepath.Dir(strings.TrimSpace(string(git))) + string(os.PathListSeparator) + path
})

func (o *outcome) read(module string, stream *bytes.Buffer) {
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(nil, 64<<20)
	seen, running := false, map[string]bool{}
	for scanner.Scan() {
		var e struct{ Action, Package, Test, Output, FailedBuild string }
		if json.Unmarshal(scanner.Bytes(), &e) != nil {
			o.log += scanner.Text() + "\n"
			continue
		}
		seen = true
		name := e.Package + "." + e.Test
		switch e.Action {
		case "run":
			test, _, _ := strings.Cut(e.Test, "/")
			o.origin[name] = origin{e.Package, test}
			running[name] = true
		case "pause":
			delete(running, name)
		case "cont":
			running[name] = true
		case "pass", "fail", "skip":
			if e.Test != "" {
				o.tests[name] = e.Action
				delete(running, name)
				break
			}
			// A test that hangs or kills the process never reports its own failure.
			for name := range running {
				if o.origin[name].pkg == e.Package {
					o.tests[name] = "fail"
				}
			}
			if e.FailedBuild != "" {
				o.unbuilt = append(o.unbuilt, e.Package)
			}
		case "output":
			if strings.HasPrefix(e.Output, "panic: test timed out") {
				o.timeout[e.Package] = true
			}
			if e.Test != "" {
				o.output[name] = append(o.output[name], e.Output)
			} else {
				o.log += e.Output
			}
		case "build-output":
			o.log += e.Output
		}
	}
	if !seen { // go refused the whole run, for example over go.mod
		o.unbuilt = append(o.unbuilt, module)
	}
}
