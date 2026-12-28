package groundeddocs_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestConstantsAndRefs(t *testing.T) {
	if groundeddocs.DocFari2ID != "doc_fari2_ref" {
		t.Fatalf("DocFari2ID = %q", groundeddocs.DocFari2ID)
	}
	if groundeddocs.DocFari4ID != "doc_fari4_ref" {
		t.Fatalf("DocFari4ID = %q", groundeddocs.DocFari4ID)
	}
	if groundeddocs.DocFari5ID != "doc_fari5_ref" {
		t.Fatalf("DocFari5ID = %q", groundeddocs.DocFari5ID)
	}
	if groundeddocs.MediaTypeMarkdown != "text/markdown; charset=utf-8" {
		t.Fatalf("MediaTypeMarkdown = %q", groundeddocs.MediaTypeMarkdown)
	}

	wantIDs := []string{
		groundeddocs.DocFari2ID,
		groundeddocs.DocFari4ID,
		groundeddocs.DocFari5ID,
	}

	all := groundeddocs.AllRefs()
	if len(all) != len(wantIDs) {
		t.Fatalf("len(AllRefs()) = %d, want %d", len(all), len(wantIDs))
	}
	assets := groundeddocs.Assets()
	if len(assets) != len(wantIDs) {
		t.Fatalf("len(Assets()) = %d, want %d", len(assets), len(wantIDs))
	}

	for i, id := range wantIDs {
		if all[i].ID != id {
			t.Fatalf("AllRefs()[%d].ID = %q, want %q", i, all[i].ID, id)
		}
		ref, ok := groundeddocs.AssetRef(id)
		if !ok {
			t.Fatalf("AssetRef(%q) returned !ok", id)
		}
		if must := groundeddocs.MustAssetRef(id); must != ref || all[i] != ref {
			t.Fatalf("ref mismatch for %q: asset=%+v must=%+v all=%+v", id, ref, must, all[i])
		}
		if err := ref.Validate(); err != nil {
			t.Fatalf("AssetRef(%q).Validate(): %v", id, err)
		}
		if ref.MediaType != groundeddocs.MediaTypeMarkdown {
			t.Fatalf("%q media_type = %q, want %q", id, ref.MediaType, groundeddocs.MediaTypeMarkdown)
		}

		data, ok := groundeddocs.Bytes(id)
		if !ok {
			t.Fatalf("Bytes(%q) returned !ok", id)
		}
		if !utf8.Valid(data) {
			t.Fatalf("%q is not valid UTF-8", id)
		}
		if len(data) < 1024 || len(data) > 3072 {
			t.Fatalf("%q byte length %d outside [1024, 3072]", id, len(data))
		}
		if int64(len(data)) != ref.ByteLen {
			t.Fatalf("%q ByteLen = %d, want %d", id, ref.ByteLen, len(data))
		}
		sum := sha256.Sum256(data)
		wantSHA := hex.EncodeToString(sum[:])
		if ref.SHA256 != wantSHA {
			t.Fatalf("%q SHA256 = %s, want %s", id, ref.SHA256, wantSHA)
		}
		if ref.SHA256 != wire.DigestBytes(data) {
			t.Fatalf("%q SHA256 disagrees with wire.DigestBytes", id)
		}
		mapData, exists := assets[id]
		if !exists || !bytes.Equal(mapData, data) {
			t.Fatalf("Assets()[%q] missing or disagrees with Bytes", id)
		}
	}

	if _, ok := groundeddocs.AssetRef("doc_unknown"); ok {
		t.Fatal("AssetRef(unknown) unexpectedly succeeded")
	}
	if b, ok := groundeddocs.Bytes("doc_unknown"); ok || b != nil {
		t.Fatalf("Bytes(unknown) = (%v, %v), want (nil, false)", b, ok)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("MustAssetRef(unknown) did not panic")
			}
		}()
		_ = groundeddocs.MustAssetRef("doc_unknown")
	}()
}

func TestRefsForIDs(t *testing.T) {
	empty, err := groundeddocs.RefsForIDs()
	if err != nil {
		t.Fatalf("RefsForIDs() error: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("RefsForIDs() = %#v, want non-nil empty slice", empty)
	}

	// Unsorted input is returned in canonical ascending ID order.
	pair, err := groundeddocs.RefsForIDs(groundeddocs.DocFari5ID, groundeddocs.DocFari2ID)
	if err != nil {
		t.Fatalf("RefsForIDs(5, 2) error: %v", err)
	}
	if len(pair) != 2 || pair[0].ID != groundeddocs.DocFari2ID || pair[1].ID != groundeddocs.DocFari5ID {
		t.Fatalf("RefsForIDs(5, 2) = %+v", pair)
	}

	if _, err := groundeddocs.RefsForIDs(groundeddocs.DocFari2ID, "doc_missing"); err == nil {
		t.Fatal("RefsForIDs accepted unknown ID")
	}
	if _, err := groundeddocs.RefsForIDs(groundeddocs.DocFari4ID, groundeddocs.DocFari4ID); err == nil {
		t.Fatal("RefsForIDs accepted duplicate ID")
	}
}

func TestImmutabilityAndConcurrency(t *testing.T) {
	origBytes, _ := groundeddocs.Bytes(groundeddocs.DocFari5ID)
	origRef := groundeddocs.MustAssetRef(groundeddocs.DocFari5ID)

	// Mutate Bytes copy.
	mutBytes, _ := groundeddocs.Bytes(groundeddocs.DocFari5ID)
	mutBytes[0] ^= 0xff
	again, _ := groundeddocs.Bytes(groundeddocs.DocFari5ID)
	if !bytes.Equal(again, origBytes) {
		t.Fatal("Bytes() did not return an independent copy")
	}

	// Mutate Assets map and slice value.
	mutMap := groundeddocs.Assets()
	mutMap[groundeddocs.DocFari5ID][0] ^= 0xff
	delete(mutMap, groundeddocs.DocFari2ID)
	mutMap["injected"] = []byte("x")
	freshMap := groundeddocs.Assets()
	if len(freshMap) != 3 || !bytes.Equal(freshMap[groundeddocs.DocFari5ID], origBytes) {
		t.Fatal("Assets() did not return fresh defensive copies")
	}

	// Mutate AllRefs and RefsForIDs slices.
	mutAll := groundeddocs.AllRefs()
	mutAll[2].ID = "tampered"
	mutAll[2].SHA256 = wire.ZeroSHA256
	if got := groundeddocs.AllRefs()[2]; got != origRef {
		t.Fatalf("AllRefs() mutated internal state: %+v", got)
	}
	mutSubset, err := groundeddocs.RefsForIDs(groundeddocs.DocFari5ID)
	if err != nil {
		t.Fatal(err)
	}
	mutSubset[0].ID = "tampered"
	freshSubset, err := groundeddocs.RefsForIDs(groundeddocs.DocFari5ID)
	if err != nil || freshSubset[0] != origRef {
		t.Fatalf("RefsForIDs() mutated internal state: %+v (%v)", freshSubset, err)
	}

	// Concurrent reads and caller-side mutations must stay race-free.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				m := groundeddocs.Assets()
				for k, v := range m {
					v[0] ^= 0xaa
					if ref, ok := groundeddocs.AssetRef(k); !ok || ref.ByteLen != int64(len(v)) {
						t.Errorf("concurrent AssetRef(%q) mismatch", k)
					}
				}
				refs := groundeddocs.AllRefs()
				refs[0].ID = "x"
			}
		}()
	}
	wg.Wait()
}

func TestNeutralContentAndHygiene(t *testing.T) {
	forbiddenSubstrings := []string{
		"canary",
		"oracle_sha",
		"oracle_path",
		"oracle_handle",
		"rubric_sha",
		"generator_sha",
		"gold_answer",
		"expected_outcome",
		"grader_hint",
		"model_hint",
		"solution_path",
		"authoring_id",
		"treatment_arm",
		"private_tag",
		"file://",
		"http://",
		"https://",
		"/tmp/",
		"/usr/",
		"/home/",
		"/users/",
		"/var/",
		"c:\\",
		"localhost",
		"127.0.0.1",
		"origin-comlink",
		"catena-labs",
		"decathlon",
		"decpolicy",
		"fam_",
		"f5-cover",
		"clamp_percent",
		"stable_argmax",
		"status_strip",
		"resolve_quota",
		"proposal_lifecycle",
		"quota_eval",
		"telemetry_window",
		"multi_gen_lease",
		"bounded_lookup",
		"override_flag",
		"consumer_v1",
		"rule_exact_alpha",
		"opt_fast",
		"opt_safe",
		"w01_compat",
		"casebook_",
	}

	var caseTokens []string
	for _, prefix := range []string{"a", "g", "m", "r", "s", "u", "w"} {
		for i := 1; i <= 10; i++ {
			caseTokens = append(caseTokens, fmt.Sprintf("%s%02d", prefix, i))
		}
	}

	for id, raw := range groundeddocs.Assets() {
		lower := strings.ToLower(string(raw))
		for _, bad := range forbiddenSubstrings {
			if strings.Contains(lower, bad) {
				t.Errorf("%s contains forbidden substring %q", id, bad)
			}
		}
		for _, tok := range caseTokens {
			if containsToken(lower, tok) {
				t.Errorf("%s contains case identifier token %q", id, tok)
			}
		}
	}

	// Verify matching edition headers in each guide.
	for id, wantHeader := range map[string]string{
		groundeddocs.DocFari2ID: "fari 2",
		groundeddocs.DocFari4ID: "fari 4",
		groundeddocs.DocFari5ID: "fari 5",
	} {
		raw, _ := groundeddocs.Bytes(id)
		if !strings.Contains(string(raw), wantHeader) {
			t.Errorf("%s missing edition header %q", id, wantHeader)
		}
	}

	// Verify zero init() and only stdlib + internal/wire imports in non-test sources.
	const wireImport = "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("ParseFile(%s): %v", name, err)
		}
		for _, imp := range af.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(p, ".") && p != wireImport {
				t.Fatalf("%s has forbidden import %q", name, p)
			}
		}
		for _, decl := range af.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
				t.Fatalf("%s defines forbidden init()", name)
			}
		}
	}
}

func containsToken(haystack, needle string) bool {
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		end := pos + len(needle)
		leftOK := pos == 0
		if !leftOK {
			r, _ := utf8.DecodeLastRuneInString(haystack[:pos])
			leftOK = !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}
		rightOK := end == len(haystack)
		if !rightOK {
			r, _ := utf8.DecodeRuneInString(haystack[end:])
			rightOK = !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}
		if leftOK && rightOK {
			return true
		}
		offset = pos + 1
	}
}
