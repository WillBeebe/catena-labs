package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// outcome maps "import/path.TestName" to pass, fail or skip.
type outcome struct {
	tests  map[string]string
	output map[string][]string
	built  bool
	log    string // compiler output
}

// goTest runs tests in one module of an exported tree. overlay replaces files
// without touching the tree, so runs can share it. Empty contents delete a file.
func (l *lab) goTest(tree, module, run string, pkgs []string, overlay map[string]string) (outcome, error) {
	o := outcome{tests: map[string]string{}, output: map[string][]string{}, built: true}
	home, err := os.MkdirTemp(l.work, "h")
	if err != nil {
		return o, err
	}
	defer os.RemoveAll(home)
	replace := map[string]string{}
	i := 0
	for name, text := range overlay {
		target := filepath.Join(tree, name)
		if text == "" {
			replace[target] = ""
			continue
		}
		source := filepath.Join(home, "f"+string(rune('a'+i))+".go")
		i++
		if err := os.WriteFile(source, []byte(text), 0o600); err != nil {
			return o, err
		}
		replace[target] = source
	}
	if err := writeJSON(filepath.Join(home, "overlay.json"), map[string]any{"Replace": replace}); err != nil {
		return o, err
	}
	args := append(strings.Fields(l.wrap), "go", "test", "-json", "-vet=off", "-count=1", "-p=2", "-parallel=3",
		"-timeout=180s", "-overlay="+filepath.Join(home, "overlay.json"), "-run="+run)
	args = append(args, pkgs...)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, args[0], args[1:]...)
	command.Dir = filepath.Join(tree, module)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = 5 * time.Second
	// Model-written code gets no caller environment, so it cannot see credentials.
	command.Env = []string{
		"PATH=" + toolPath(), "HOME=" + home, "TMPDIR=" + home, "LANG=en_US.UTF-8",
		"GOCACHE=" + l.path("gocache"), "GOMODCACHE=" + l.path("gomod"), "GOPATH=" + filepath.Join(home, "go"),
		"GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly -buildvcs=false", "GOTELEMETRY=off",
		"GOMAXPROCS=3", // several of these run beside whatever else the computer is doing
		"GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=ladder", "GIT_AUTHOR_EMAIL=ladder@example.invalid",
		"GIT_COMMITTER_NAME=ladder", "GIT_COMMITTER_EMAIL=ladder@example.invalid",
	}
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err = command.Run()
	if command.Process != nil {
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL) // anything a test left running
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		return o, err
	}
	o.read(&stdout)
	o.log += stderr.String()
	if ctx.Err() != nil {
		o.built = false
		o.log += "\nstopped after eight minutes"
	}
	return o, nil
}

func (o *outcome) read(stream *bytes.Buffer) {
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(nil, 64<<20)
	seen, running := false, map[string]string{}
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
			running[name] = e.Package
		case "pass", "fail", "skip":
			if e.Test != "" {
				o.tests[name] = e.Action
				delete(running, name)
				break
			}
			if e.Action == "fail" { // a panic or a hang stops the process before it reports
				for name, pkg := range running {
					if pkg == e.Package {
						o.tests[name] = "fail"
					}
				}
			}
			if e.FailedBuild != "" {
				o.built = false
			}
		case "output":
			if e.Test != "" {
				o.output[name] = append(o.output[name], e.Output)
			} else {
				o.log += e.Output
			}
		case "build-output":
			o.log += e.Output
		}
	}
	if !seen { // go refused the whole run
		o.built = false
	}
}

// passes reports whether every named test passed.
func (o outcome) passes(names []string) bool {
	for _, name := range names {
		if o.tests[name] != "pass" {
			return false
		}
	}
	return o.built
}

func (o outcome) with(action string) []string {
	names := map[string]bool{}
	for name, got := range o.tests {
		if got == action {
			names[name] = true
		}
	}
	return sorted(names)
}

// toolPath is the caller's PATH with Apple's developer tools first on a Mac,
// because /usr/bin/git is a launcher that writes outside the sandbox.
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
