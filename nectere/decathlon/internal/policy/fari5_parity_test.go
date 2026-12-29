package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy/internal/decpolicy"
)

const (
	pinnedCompilerDep          = "github.com/WillBeebe/fari/wire v0.4.0"
	pinnedFari5SourceDigest    = "4a166b2beeae75e1b71a334f50be3a186776a5af944c26ec6a0859e62ee5c20e"
	pinnedFari5InterfaceDigest = "06660dd7b970b4b60f5a1b43b4bcd75b946a1e16f5f63398ceb9d293127c0215"
	pinnedFari5PlanDigest      = "d1b6be2a26c8fa77a34dc77640a1656bc607755be591249aa10913922ba4d316"
	pinnedFari5GenSHA256       = "2eb5954e23f53ed2a2ccc51e653cf419201c72bb285174293312314b3e246ced"
)

func sha256File(t *testing.T, path string) (string, []byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), raw
}

func TestFari5PolicyPins(t *testing.T) {
	goModRaw, err := os.ReadFile("../../../../go.mod")
	if err != nil {
		t.Fatalf("read pinned ../../../../go.mod: %v", err)
	}
	if !strings.Contains(string(goModRaw), pinnedCompilerDep) {
		t.Fatalf("go.mod missing pinned compiler requirement %q", pinnedCompilerDep)
	}
	if decpolicy.FariABI != "fari.application/1" {
		t.Fatalf("FariABI=%q want fari.application/1", decpolicy.FariABI)
	}
	if decpolicy.FariEdition != "fari 5" {
		t.Fatalf("FariEdition=%q want fari 5", decpolicy.FariEdition)
	}
	if decpolicy.FariModule != "decpolicy" {
		t.Fatalf("FariModule=%q want decpolicy", decpolicy.FariModule)
	}
	if decpolicy.FariTarget != "go_lib" {
		t.Fatalf("FariTarget=%q want go_lib", decpolicy.FariTarget)
	}
	if decpolicy.FariSchemaVersion != "1" {
		t.Fatalf("FariSchemaVersion=%q want 1", decpolicy.FariSchemaVersion)
	}
	if decpolicy.FariCompilerProfile != "decathlon_policy_v1" {
		t.Fatalf("FariCompilerProfile=%q want decathlon_policy_v1", decpolicy.FariCompilerProfile)
	}

	srcHash, srcRaw := sha256File(t, "policy.fari")
	if !strings.HasPrefix(strings.TrimSpace(string(srcRaw)), "fari 5") {
		t.Fatal("policy.fari must start with 'fari 5'")
	}
	if !strings.Contains(string(srcRaw), "allow_float64 false") {
		t.Fatal("policy.fari profile must declare allow_float64 false")
	}
	if srcHash != pinnedFari5SourceDigest || decpolicy.FariSourceDigest != pinnedFari5SourceDigest || PolicySourceSHA256() != pinnedFari5SourceDigest {
		t.Fatalf("source digest mismatch: disk=%s gen=%s wrapper=%s pinned=%s",
			srcHash, decpolicy.FariSourceDigest, PolicySourceSHA256(), pinnedFari5SourceDigest)
	}
	if decpolicy.FariInterfaceDigest != pinnedFari5InterfaceDigest || PolicyInterfaceDigest() != pinnedFari5InterfaceDigest {
		t.Fatalf("FariInterfaceDigest=%s want %s", decpolicy.FariInterfaceDigest, pinnedFari5InterfaceDigest)
	}
	if decpolicy.FariPlanDigest != pinnedFari5PlanDigest || PolicyPlanDigest() != pinnedFari5PlanDigest {
		t.Fatalf("FariPlanDigest=%s want %s", decpolicy.FariPlanDigest, pinnedFari5PlanDigest)
	}

	genHash, committed := sha256File(t, "internal/decpolicy/policy_gen.go")
	if genHash != pinnedFari5GenSHA256 {
		t.Fatalf("policy_gen.go SHA-256=%s want pinned %s", genHash, pinnedFari5GenSHA256)
	}
	if strings.Contains(string(committed), "float64") {
		t.Fatal("generated policy_gen.go must not contain float64 under allow_float64 false profile")
	}

	// Direct Fari 5 range-error check for EvaluateGrade (score_bp > 10000).
	if r, err := decpolicy.TryEvaluateGrade(false, false, false, 10001); err != nil || r.Ok || r.Err != decpolicy.PolicyError_ScoreOutOfRange() {
		t.Fatalf("TryEvaluateGrade(..., 10001) = (%+v, %v), want Err(ScoreOutOfRange)", r, err)
	}

	// Verify zero init() and bounded imports in non-test policy sources.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fileAST, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range fileAST.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(p, ".") &&
				p != "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire" &&
				p != "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy/internal/decpolicy" {
				t.Fatalf("file %s has disallowed import %q", name, p)
			}
		}
		for _, decl := range fileAST.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
				t.Fatalf("file %s defines forbidden init()", name)
			}
		}
	}
}

func TestFari5PolicyRegeneration(t *testing.T) {
	_, committed := sha256File(t, "internal/decpolicy/policy_gen.go")

	env := append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}

	regenCmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "decpolicy", "-o", "-", "policy.fari")
	regenCmd.Env = env
	regen, err := regenCmd.Output()
	if err != nil {
		t.Fatalf("pinned faric app deterministic regeneration failed: %v", err)
	}
	if !bytes.Equal(regen, committed) {
		t.Fatal("internal/decpolicy/policy_gen.go differs from deterministic faric regeneration")
	}
}
