package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	buggy = "package calc\n\n// Add adds.\nfunc Add(a, b int) int { return a - b }\n\nfunc Double(a int) int { return 2 * a }\n"
	tests = "package calc\n\nimport \"testing\"\n\nfunc TestDouble(t *testing.T) {\n\tif Double(2) != 4 {\n\t\tt.Error(\"Double\")\n\t}\n}\n"
	proof = "\nfunc TestAdd(t *testing.T) {\n\tif got := Add(1, 2); got != 3 {\n\t\tt.Errorf(\"Add = %d\", got)\n\t}\n}\n"

	goodTest  = "```go\npackage calc\n\nimport \"testing\"\n\nfunc TestLadder(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Error(\"Add\")\n\t}\n}\n```"
	weakTest  = "```go\npackage calc\n\nimport \"testing\"\n\nfunc TestLadder(t *testing.T) { _ = Add(2, 3) }\n```"
	wrongTest = "```go\npackage calc\n\nimport \"testing\"\n\nfunc TestLadder(t *testing.T) { t.Error(Add(2, 3)) }\n```"
	goodFix   = "The sign is wrong.\n```go\n// file: calc.go\nfunc Add(a, b int) int { return a + b }\n```"
	badFix    = "```go\nfunc Add(a, b int) int { return b - a }\n```"
	breaking  = "```go\nfunc Add(a, b int) int { return a + b }\n\nfunc Double(a int) int { return a }\n```"
	noCompile = "```go\nfunc Add(a, b int) int { return a + c }\n```"
)

// One fix goes through every command, with a server that answers like Ollama.
func TestLadder(t *testing.T) {
	repos := t.TempDir()
	repo := filepath.Join(repos, "calc.git")
	run := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		out, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	run("init", "-q")
	write("go.mod", "module example.org/calc\n\ngo 1.25\n")
	write("calc.go", buggy)
	write("calc_test.go", tests)
	run("add", "-A")
	run("commit", "-qm", "Start")
	write("calc.go", strings.Replace(buggy, "a - b", "a + b", 1))
	write("calc_test.go", tests+proof)
	run("commit", "-qam", "Fix Add\n\nAdd returned the difference of its two arguments. It has to return their sum, for every pair of numbers.")
	commit := run("rev-parse", "HEAD")

	dir := t.TempDir()
	save := func(name string, v any) string {
		t.Helper()
		name = filepath.Join(dir, name)
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	input := save("mined.jsonl", map[string]any{"repo": "calc", "commit": commit, "date": "2027-01-01", "subject": "Fix Add",
		"verdict": "proved", "proof": []string{"example.org/calc.TestAdd"}})
	work := filepath.Join(dir, "work")
	if err := run2("prepare", "-work", work, "-repos", repos, "-hold", "0", input); err != nil {
		t.Fatal(err)
	}
	var all []*task
	if err := readJSON(filepath.Join(work, "tasks.json"), &all); err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Skip != "" || all[0].R1 == "" || len(all[0].Keep) != 1 || all[0].HeldOut {
		t.Fatalf("%+v", all[0])
	}
	for rung, prompt := range all[0].prompts() {
		if !strings.Contains(prompt, "return a - b") || strings.Contains(prompt, "return a + b") {
			t.Errorf("%s does not show the old code, or shows the fix:\n%s", rung, prompt)
		}
	}
	if strings.Contains(all[0].R1, "func TestAdd") || !strings.Contains(all[0].R2, "func TestAdd") {
		t.Error("the failing test belongs in r2 only")
	}

	// Each model answers by rung and sample.
	replies := map[string][]string{
		"good r1": {goodTest}, "good r2": {goodFix},
		"late r1": {weakTest, goodTest, goodTest}, "late r2": {badFix, noCompile, goodFix},
		"bad r1": {wrongTest}, "bad r2": {breaking},
	}
	asked := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Model    string
			Messages []struct{ Content string }
			Options  struct{ Seed int }
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		rung := "r1"
		if q.Messages[1].Content == all[0].R2 {
			rung = "r2"
		}
		asked[q.Model]++
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": replies[q.Model+" "+rung][q.Options.Seed-713]},
			"done": true, "done_reason": "stop", "eval_count": 5})
	}))
	defer server.Close()
	models := func(samples int) string {
		return save("models.json", []map[string]any{{"label": "good", "name": "good", "samples": samples},
			{"label": "late", "name": "late", "samples": samples}, {"label": "bad", "name": "bad", "samples": 1}})
	}
	for _, samples := range []int{1, 2, 3} {
		for _, args := range [][]string{{"ask", "-work", work, "-server", server.URL, "-models", models(samples)}, {"grade", "-work", work}} {
			if err := run2(args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Nothing is asked twice, or again once the sandbox accepts a reply.
	if asked["good"] != 2 || asked["late"] != 5 || asked["bad"] != 2 {
		t.Error(asked)
	}

	grades, err := readLines[grade](filepath.Join(work, "grades.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, g := range grades {
		got[g.Model+" "+g.Rung] += g.Result + " "
	}
	for key, want := range map[string]string{"good r1": "solved ", "good r2": "solved ", "late r1": "no-fail solved ",
		"late r2": "wrong no-build solved ", "bad r1": "wrong ", "bad r2": "breaks "} {
		if got[key] != want {
			t.Errorf("%s: %q, want %q", key, got[key], want)
		}
	}
	var table strings.Builder
	if err := (&lab{work: work}).report(&table); err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for line := range strings.Lines(table.String()) {
		if f := strings.Fields(line); len(f) > 6 && f[2] == "1" {
			rows[f[1]+" "+f[0]] = strings.Join(f[3:6], " ")
		}
	}
	for key, want := range map[string]string{"good r2": "1 1 1", "late r1": "0 1 2", "late r2": "0 1 3", "bad r1": "0 0 1", "bad r2": "0 0 1"} {
		if rows[key] != want {
			t.Errorf("%s: %q, want %q\n%s", key, rows[key], want, table.String())
		}
	}
}

func run2(args ...string) error { return run(args[0], args[1:]) }

func TestEdit(t *testing.T) {
	files := map[string]string{"a/x.go": "package a\n\nimport \"os\"\n\nconst (\n\tone = 1\n\ttwo = 2\n)\n\n// Old says so.\nfunc Old() string { return os.Args[0] }\n"}
	edited, err := edit("```go\n// file: x.go\nimport \"strings\"\n\nconst two = 3\n\nfunc Old() string { return strings.ToUpper(\"x\") }\n\nfunc added(sort struct{ By int }) { time.Sleep(time.Duration(sort.By)) }\n```", files)
	if err != nil {
		t.Fatal(err)
	}
	got := edited["a/x.go"]
	for _, want := range []string{"one = 1", "two = 3", "// Old says so.\nfunc Old() string { return strings.ToUpper(\"x\") }", "func added(", `"strings"`, `"time"`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, `"os"`) || strings.Contains(got, `"sort"`) || strings.Contains(got, "two = 2") {
		t.Errorf("kept what the reply replaced:\n%s", got)
	}
	for reply, want := range map[string]string{
		"I would change Old.":                                           errNoCode.Error(),
		"```go\n// file: other.go\nfunc Old() {}\n```":                  errNoCode.Error(),
		"```go\nfunc Old( {}\n```":                                      "does not parse",
		"```go\nfunc Old() {}\n\nfunc Old() {}\n```":                    "twice",
		"```go\n// file: a/x.go\nfunc Old() string { return 1 +\n```\n": "does not parse",
	} {
		if _, err := edit(reply, files); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", reply, err, want)
		}
	}
}
