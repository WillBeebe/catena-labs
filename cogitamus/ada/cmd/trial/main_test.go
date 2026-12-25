package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func manifestPathForTest(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "testdata", "manifest.json")
}

func TestDefaultManifestAndGraphResolution(t *testing.T) {
	if defaultManifestPath != "cogitamus/ada/testdata/manifest.json" {
		t.Fatalf("defaultManifestPath = %q, want %q", defaultManifestPath, "cogitamus/ada/testdata/manifest.json")
	}
	if defaultGraphPath != "cogitamus/ada/testdata/graph.json" {
		t.Fatalf("defaultGraphPath = %q, want %q", defaultGraphPath, "cogitamus/ada/testdata/graph.json")
	}

	// Explicit overrides must not silently fall back.
	if got := resolveManifestPath("/nonexistent/custom/manifest.json"); got != "/nonexistent/custom/manifest.json" {
		t.Fatalf("explicit override fell back unexpectedly: %q", got)
	}

	// Test default resolution from multiple CWDs: cmd/trial, cogitamus/ada, and catena-labs root.
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	for _, relDir := range []string{".", "../..", "../../../.."} {
		if err := os.Chdir(origWD); err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(relDir); err != nil {
			t.Fatal(err)
		}
		mPath := resolveManifestPath(defaultManifestPath)
		if _, err := os.Stat(mPath); err != nil {
			t.Errorf("from %q resolveManifestPath failed for %q: %v", relDir, mPath, err)
		}
		gPath := resolveGraphPath(defaultGraphPath)
		if _, err := os.Stat(gPath); err != nil {
			t.Errorf("from %q resolveGraphPath failed for %q: %v", relDir, gPath, err)
		}
	}
}

func TestCLIOfflineZeroFlagsAndPlanWhySideEffectFree(t *testing.T) {
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// Run from catena-labs module root with zero extra flags.
	moduleRoot := filepath.Clean(filepath.Join(origWD, "..", "..", "..", ".."))
	if err := os.Chdir(moduleRoot); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	code := runCLI([]string{"offline"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("trial offline with zero flags exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Passed:            true") {
		t.Errorf("unexpected offline output:\n%s", out.String())
	}
	if strings.Contains(out.String(), "430425f") {
		t.Errorf("offline output unexpectedly contains historical revision 430425f:\n%s", out.String())
	}

	// Side-effect-free `plan` and `why` checks inside a read-only/empty cwd temp dir.
	emptyDir := t.TempDir()
	if err := os.Chdir(emptyDir); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"plan"}, &out, &errBuf); code != 0 {
		t.Fatalf("trial plan failed: code=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Nodes: 25 | Edges: 37 | Ready: 2 | Blocked: 23") {
		t.Errorf("unexpected plan output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "Ready now: F1, F2") {
		t.Errorf("expected only F1, F2 ready in clean plan:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"why"}, &out, &errBuf); code != 0 {
		t.Fatalf("trial why failed: code=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "[READY] F1") || !strings.Contains(out.String(), "[BLOCKED] E4") {
		t.Errorf("unexpected why output:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"why", "--node", "07-pilot", "--format", "json"}, &out, &errBuf); code != 0 {
		t.Fatalf("trial why --node 07-pilot --format json failed: code=%d stderr=%s", code, errBuf.String())
	}
	var np replay.NodePlan
	if err := json.Unmarshal(out.Bytes(), &np); err != nil {
		t.Fatalf("unmarshal why json: %v\n%s", err, out.String())
	}
	if np.Status != replay.NodeStatusBlocked || len(np.MissingParents) != 1 || np.MissingParents[0] != "07-offline" {
		t.Errorf("unexpected 07-pilot NodePlan: %+v", np)
	}

	// Verify zero files or directories were created in emptyDir.
	entries, err := os.ReadDir(emptyDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("plan/why created unexpected files in %s: %v", emptyDir, entries)
	}
}

func TestCLISubcommandsEndToEnd(t *testing.T) {
	manifest := manifestPathForTest(t)
	tmp := t.TempDir()

	offlineDir := filepath.Join(tmp, "07-offline")
	pilotDir := filepath.Join(tmp, "07-pilot")
	confirmDir := filepath.Join(tmp, "07-confirm")
	f1Dir := filepath.Join(tmp, "F1")
	f2Dir := filepath.Join(tmp, "F2")

	// 1. offline
	var out, errBuf bytes.Buffer
	code := runCLI([]string{"offline", "--manifest", manifest, "--seed", "7107", "--out", offlineDir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("offline exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Passed:            true") {
		t.Errorf("unexpected offline output:\n%s", out.String())
	}
	offlineArt, err := replay.ReadArtifactDir(offlineDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(offline) failed: %v", err)
	}
	if offlineArt.Manifest.CodeRevision == "" || offlineArt.Manifest.CodeRevision == "430425f" {
		t.Errorf("offline stamped invalid code revision %q", offlineArt.Manifest.CodeRevision)
	}
	if strings.Contains(offlineArt.Summary.ReproductionCommand, "lab/ada/") || strings.Contains(offlineArt.ReportMarkdown, "lab/ada/") {
		t.Errorf("offline artifact retained legacy lab/ada/ path: cmd=%q", offlineArt.Summary.ReproductionCommand)
	}

	// 2. pilot
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"pilot", "--manifest", manifest, "--arms", "S0,R300,R400,P300,P400", "--seed", "7107", "--paced=false", "--out", pilotDir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("pilot exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Candidate selected: true (P300)") {
		t.Errorf("unexpected pilot output:\n%s", out.String())
	}

	// 3. confirm
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"confirm", "--manifest", manifest, "--control", "S0", "--candidate", "P300", "--seed", "7108", "--paced=false", "--out", confirmDir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("confirm exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Software gate:      passed=true") {
		t.Errorf("unexpected confirm output:\n%s", out.String())
	}

	// 4. report
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"report", "--input", confirmDir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("report exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Decision:         inconclusive") {
		t.Errorf("unexpected report output:\n%s", out.String())
	}
	confirmArt, err := replay.ReadArtifactDir(confirmDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(confirm) failed: %v", err)
	}
	if strings.Contains(confirmArt.Summary.ReproductionCommand, "lab/ada/") || strings.Contains(confirmArt.ReportMarkdown, "lab/ada/") {
		t.Errorf("confirm artifact retained legacy lab/ada/ path: cmd=%q", confirmArt.Summary.ReproductionCommand)
	}

	// 5. f1
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"f1", "--seed", "7107", "--out", f1Dir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("f1 exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}

	// 6. f2
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"f2", "--seed", "7107", "--out", f2Dir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("f2 exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}

	// 7. Binary exec smoke test (builds and invokes trial report --input <confirmDir>).
	binPath := filepath.Join(tmp, "trial-bin")
	buildCmd := exec.Command("go", "build", "-mod=readonly", "-o", binPath, ".")
	if bOut, bErr := buildCmd.CombinedOutput(); bErr != nil {
		t.Fatalf("go build trial binary failed: %v\n%s", bErr, string(bOut))
	}
	execCmd := exec.Command(binPath, "report", "--input", confirmDir)
	eOut, eErr := execCmd.CombinedOutput()
	if eErr != nil {
		t.Fatalf("trial binary report failed: %v\n%s", eErr, string(eOut))
	}
	if !strings.Contains(string(eOut), "Experiment 07") {
		t.Errorf("unexpected binary output:\n%s", string(eOut))
	}
}

func TestCLIStudySubcommandAndRevisionResolution(t *testing.T) {
	tmp := t.TempDir()

	// Default --rev resolves current git HEAD (never 430425f).
	var out, errBuf bytes.Buffer
	code := runCLI([]string{"study", "--id", "07-offline,A1", "--seed", "7107", "--out", tmp, "--run-id", "run-default-rev"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("study default rev exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	wantHead := gitShortHEAD("")
	if wantHead == "" {
		wantHead = "local-dev"
	}
	for _, id := range []string{"07-offline", "A1"} {
		art, err := replay.ReadArtifactDir(filepath.Join(tmp, id, "run-default-rev"))
		if err != nil {
			t.Fatalf("ReadArtifactDir(%s) failed: %v", id, err)
		}
		if art.Manifest.CodeRevision == "430425f" {
			t.Fatalf("%s stamped forbidden historical revision 430425f", id)
		}
		if art.Manifest.CodeRevision != wantHead {
			t.Errorf("%s manifest code_revision = %q, want %q", id, art.Manifest.CodeRevision, wantHead)
		}
		for i, r := range art.Rows {
			if r.CodeRevision != wantHead {
				t.Errorf("%s row[%d] code_revision = %q, want %q", id, i, r.CodeRevision, wantHead)
				break
			}
		}
	}

	// Explicit --rev overrides auto-detection.
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"study", "--id", "A1,C1,E4", "--seed", "7107", "--rev", "test-rev", "--out", tmp, "--run-id", "run-002"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("study explicit rev exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	for _, want := range []string{"[A1", "[C1", "[E4"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in study output:\n%s", want, out.String())
		}
	}
	a1Art, err := replay.ReadArtifactDir(filepath.Join(tmp, "A1", "run-002"))
	if err != nil {
		t.Fatalf("ReadArtifactDir(A1 explicit rev) failed: %v", err)
	}
	if a1Art.Manifest.CodeRevision != "test-rev" {
		t.Errorf("explicit --rev gave %q, want test-rev", a1Art.Manifest.CodeRevision)
	}
}

func TestCLIPlanAndWhyHistoricalResultsRemainDisplayOnly(t *testing.T) {
	resultsDir := filepath.Join("..", "..", "results")

	var out, errBuf bytes.Buffer
	code := runCLI([]string{"plan", "--results", resultsDir, "--format", "json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("trial plan --results failed: code=%d stderr=%s", code, errBuf.String())
	}
	var plan replay.GraphPlan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("unmarshal plan json: %v\n%s", err, out.String())
	}
	if len(plan.CompletedIDs) != 0 {
		t.Fatalf("historical results must not create current completions, got %v", plan.CompletedIDs)
	}
	if len(plan.ReadyIDs) != 2 || plan.ReadyIDs[0] != "F1" || plan.ReadyIDs[1] != "F2" {
		t.Fatalf("historical results must leave only F1/F2 ready, got %v", plan.ReadyIDs)
	}
	if len(plan.HistoricalIDs) != 25 {
		t.Fatalf("expected 25 display-only historical IDs, got %d", len(plan.HistoricalIDs))
	}

	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"why", "--results", resultsDir, "--node", "D2"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("trial why --results --node D2 failed: code=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "[BLOCKED] D2") || !strings.Contains(out.String(), "not revalidated") {
		t.Errorf("unexpected why output for historical D2:\n%s", out.String())
	}

	// Partial history with summary.json and no manifest.json must be rejected.
	badDir := t.TempDir()
	d1Dir := filepath.Join(badDir, "D1", "run-001")
	if err := os.MkdirAll(d1Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sumBytes, _ := json.Marshal(replay.ExperimentSummary{
		SchemaVersion: replay.ArtifactSchemaVersion,
		ExperimentID:  "D1",
		RunID:         "d1-seed7107",
		Decision:      replay.DecisionAdvance,
	})
	if err := os.WriteFile(filepath.Join(d1Dir, "summary.json"), sumBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"plan", "--results", badDir}, &out, &errBuf); code == 0 {
		t.Fatalf("expected trial plan to reject summary without manifest, got exit 0:\n%s", out.String())
	}
}
