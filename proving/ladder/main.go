// Command ladder scores local models on fixes that the miner proved.
//
//	ladder prepare  export each commit and check that its proof holds here
//	ladder ask      put every task to every model and keep the replies
//	ladder grade    run what the models wrote and record what happened
//	ladder report   print the scores
//
// On rung r1 a model gets the description of a bug and must write a test that
// fails on the old code and passes on the fixed code. On rung r2 it gets the
// failing test and must fix the code. Execution is the only judge: no model
// grades another, and a model never sees the real fix or the git history.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ladder prepare|ask|grade|report [flags]")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "ladder:", err)
		os.Exit(1)
	}
}

func run(command string, args []string) error {
	flags := flag.NewFlagSet("ladder "+command, flag.ContinueOnError)
	work := flags.String("work", "", "directory for the exported code, replies and results")
	repos := flags.String("repos", "", "prepare: directory of NAME.git repositories")
	wrap := flags.String("wrap", "", "prepare, grade: command placed before every test run, such as a sandbox")
	jobs := flags.Int("j", 2, "prepare, grade: test runs at once")
	files := flags.Int("files", 3, "prepare: most code files a fix may change")
	lines := flags.Int("lines", 80, "prepare: most lines a fix may change")
	hold := flags.Float64("hold", 0.25, "prepare: share of tasks, the newest, to hold out")
	retry := flags.Bool("retry", false, "prepare: check again the tasks that were skipped before")
	models := flags.String("models", "", "ask: JSON list of models")
	server := flags.String("server", "http://127.0.0.1:11434", "ask: Ollama address")
	part := flags.String("part", "all", "ask: all, held (the held-out tasks) or rest")
	limit := flags.Int("limit", 0, "ask: only the first tasks that are not held out, for a trial")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *work == "" {
		return errors.New("-work is required")
	}
	dir, err := filepath.Abs(*work)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The sandbox and the overlay compare real paths.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	l := &lab{work: dir, wrap: *wrap, jobs: max(*jobs, 1)}
	switch command {
	case "prepare":
		if *repos == "" || flags.NArg() == 0 {
			return errors.New("usage: ladder prepare -work DIR -repos DIR miner.jsonl...")
		}
		return l.prepare(*repos, flags.Args(), *files, *lines, *hold, *retry)
	case "ask":
		if *part != "all" && *part != "held" && *part != "rest" {
			return fmt.Errorf("unknown part %q", *part)
		}
		return l.ask(*server, *models, *part, *limit)
	case "grade":
		return l.grade()
	case "report":
		return l.report(os.Stdout)
	}
	return fmt.Errorf("unknown command %q", command)
}

type lab struct {
	work, wrap string
	jobs       int
}

func (l *lab) path(names ...string) string {
	return filepath.Join(append([]string{l.work}, names...)...)
}

func readJSON(name string, v any) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func writeJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(name, append(data, '\n'), 0o600)
}

// readLines reads JSON Lines. A missing file has no lines.
func readLines[T any](name string) ([]T, error) {
	file, err := os.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var all []T
	scanner := bufio.NewScanner(file)
	scanner.Buffer(nil, 64<<20)
	for scanner.Scan() {
		var v T
		if err := json.Unmarshal(scanner.Bytes(), &v); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		all = append(all, v)
	}
	return all, scanner.Err()
}

// journal appends JSON Lines, so an interrupted run keeps what it finished.
type journal struct {
	mu   sync.Mutex
	file *os.File
}

func openJournal(name string) (*journal, error) {
	file, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	return &journal{file: file}, err
}

func (j *journal) add(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	_, err = j.file.Write(append(data, '\n'))
	return err
}
