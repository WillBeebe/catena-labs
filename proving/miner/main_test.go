package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type history struct {
	t   *testing.T
	dir string
}

func (h history) commit(subject string, files map[string]string) {
	h.t.Helper()
	for name, body := range files {
		name = filepath.Join(h.dir, name)
		if body == "" {
			if err := os.Remove(name); err != nil {
				h.t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			h.t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			h.t.Fatal(err)
		}
	}
	h.git("add", "-A")
	h.git("commit", "-q", "-m", subject)
}

func (h history) git(args ...string) {
	h.t.Helper()
	command := exec.Command("git", append([]string{"-C", h.dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	if output, err := command.CombinedOutput(); err != nil {
		h.t.Fatalf("git %v: %v: %s", args, err, output)
	}
}

const header = "package a\n\nimport \"testing\"\n\n"

func TestVerdicts(t *testing.T) {
	h := history{t, t.TempDir()}
	h.git("init", "-q")
	h.commit("start", map[string]string{"go.mod": "module example.invalid/a\n\ngo 1.26\n", "a.go": "package a\n\nfunc Add(x, y int) int { return x - y }\n"})
	h.commit("fix Add", map[string]string{
		"a.go":      "package a\n\nfunc Add(x, y int) int { return x + y }\n",
		"a_test.go": header + "func TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal(\"wrong sum\")\n\t}\n}\n",
	})
	h.commit("add a wait that blocks", map[string]string{"wait.go": "package a\n\nfunc Wait(c chan int) int { return <-c }\n"})
	h.commit("fix nothing", map[string]string{
		"a.go":      "package a\n\n// Add adds.\nfunc Add(x, y int) int { return x + y }\n",
		"b_test.go": header + "func TestAgain(t *testing.T) {\n\tif Add(2, 2) != 4 {\n\t\tt.Fatal()\n\t}\n}\n",
	})
	h.commit("fix by adding Sub", map[string]string{
		"sub.go":      "package a\n\nfunc Sub(x, y int) int { return x - y }\n",
		"sub_test.go": header + "func TestSub(t *testing.T) {\n\tif Sub(2, 2) != 0 {\n\t\tt.Fatal()\n\t}\n}\n",
	})
	// The new function's test must not hide the real failure beside it.
	h.commit("fix Sub and add Neg", map[string]string{
		"sub.go":      "package a\n\nfunc Sub(x, y int) int {\n\tif x == 9 {\n\t\treturn 1\n\t}\n\treturn x - y\n}\n\nfunc Neg(x int) int { return -x }\n",
		"sub_test.go": "package a\n\nimport (\n\t\"strconv\"\n\t\"testing\"\n)\n\nfunc TestNeg(t *testing.T) {\n\tif strconv.Itoa(Neg(1)) != \"-1\" {\n\t\tt.Fatal()\n\t}\n}\n\nfunc TestSub(t *testing.T) {\n\tif Sub(9, 2) != 1 {\n\t\tt.Fatal(\"nine\")\n\t}\n}\n",
	})
	// A helper that needs new code cannot be emptied safely.
	h.commit("fix through a helper", map[string]string{
		"dbl.go":      "package a\n\nfunc Double(x int) int { return 2 * x }\n",
		"dbl_test.go": header + "func double(x int) int { return Double(x) }\n\nfunc TestDouble(t *testing.T) {\n\tif double(2) != 4 {\n\t\tt.Fatal()\n\t}\n}\n",
	})
	h.commit("fix with a broken test", map[string]string{
		"dbl.go":      "package a\n\n// Double doubles.\nfunc Double(x int) int { return 2 * x }\n",
		"bad_test.go": header + "func TestBad(t *testing.T) { t.Fatal(\"always\") }\n",
	})
	// A test that hangs on the commit must not hide the proof after it.
	h.commit("fix Double beside a hanging test", map[string]string{
		"dbl.go":       "package a\n\n// Double doubles.\nfunc Double(x int) int { return x + x + x*0 + max(0, x-99) }\n",
		"hang_test.go": header + "func TestAAHang(t *testing.T) { <-make(chan int) }\n\nfunc TestBig(t *testing.T) {\n\tif Double(100) != 201 {\n\t\tt.Fatal(\"small\")\n\t}\n}\n",
	})
	h.commit("fix a deadlock", map[string]string{
		"wait.go":      "package a\n\nfunc Wait(c chan int) int {\n\tselect {\n\tcase n := <-c:\n\t\treturn n\n\tdefault:\n\t\treturn 0\n\t}\n}\n",
		"hang_test.go": "",
		"bad_test.go":  "",
		"wait_test.go": header + "func TestWait(t *testing.T) {\n\tif Wait(make(chan int)) != 0 {\n\t\tt.Fatal()\n\t}\n}\n",
	})
	h.commit("fix a missing table", map[string]string{
		"table.txt": "one\n",
		"table.go":  "package a\n\nconst Table = \"table.txt\"\n",
		"file_test.go": "package a\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestTable(t *testing.T) {\n\tt.Run(\"open\", func(t *testing.T) {\n" +
			"\t\tif _, err := os.ReadFile(\"table.txt\"); err != nil {\n\t\t\tt.Fatal(err)\n\t\t}\n\t})\n}\n",
	})
	h.commit("add without the word", map[string]string{"c.go": "package a\n", "c_test.go": header + "func TestC(t *testing.T) {}\n"})

	work, out := t.TempDir(), filepath.Join(t.TempDir(), "out.jsonl")
	for range 2 { // the second run finds everything finished
		if err := run(h.dir, work, out, "", "", 2, 1, 1<<30, 3*time.Second, false, false); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	for subject, verdict := range map[string]string{
		"fix Add": proved, "fix nothing": noFailure, "fix by adding Sub": newAPI,
		"fix Sub and add Neg": proved, "fix through a helper": newAPI, "fix with a broken test": failsAfter, "fix Double beside a hanging test": proved, "fix a deadlock": proved, "fix a missing table": newAPI,
	} {
		want := `"subject":"` + subject + `","verdict":"` + verdict + `"`
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in\n%s", want, data)
		}
	}
	if got := strings.Count(string(data), "\n"); got != 9 {
		t.Errorf("%d results, want 9", got)
	}
	if !strings.Contains(string(data), `["example.invalid/a.TestSub"]`) {
		t.Errorf("the pruned file lost its proof:\n%s", data)
	}
}
