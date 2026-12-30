package isolation

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func validReceiptMap() map[string]any {
	allowDigest, err := ComputeAllowlistDigest([]string{"/usr/bin/go", "/usr/bin/true"})
	if err != nil {
		panic(err)
	}
	cmdDigest, err := ComputeCommandDigest([]string{"/usr/bin/true", "--offline"})
	if err != nil {
		panic(err)
	}
	idDigest := shaHex("identity-v1")
	return map[string]any{
		"schema":                    SchemaIsolationReceiptV1,
		"run_id":                    "run-001",
		"verification_method":       VerificationMethodSystemdBwrap,
		"unshare_net":               true,
		"seccomp_socket_filter":     true,
		"clearenv":                  true,
		"goproxy_off":               true,
		"provider_calls":            int64(0),
		"live_traffic_enabled":      false,
		"self_asserted":             false,
		"candidate_root_sha256":     shaHex("root-candidate"),
		"reviewer_root_sha256":      shaHex("root-reviewer"),
		"join_root_sha256":          shaHex("root-join"),
		"roots_mode_0700":           true,
		"roots_distinct":            true,
		"allowlist_digest":          allowDigest,
		"command_sha256":            cmdDigest,
		"stdout_sha256":             shaHex("ok\n"),
		"exit_code":                 int64(0),
		"timed_out":                 false,
		"duration_ms":               int64(42),
		"identity_before_sha256":    idDigest,
		"identity_after_sha256":     idDigest,
		"identity_stable":           true,
		"external_effects_observed": int64(0),
		"scope_unit":                "decathlon-iso-run-001.scope",
		"network_probe_blocked":     true,
	}
}

func mustMarshalMap(t *testing.T, m map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func TestComputeAllowlistDigest(t *testing.T) {
	want := shaHex("/usr/bin/go\n/usr/bin/true\n")
	got, err := ComputeAllowlistDigest([]string{"/usr/bin/true", "/usr/bin/go", "/usr/bin/true"})
	if err != nil {
		t.Fatalf("ComputeAllowlistDigest valid: %v", err)
	}
	if got != want {
		t.Fatalf("allowlist digest mismatch: got %s, want %s", got, want)
	}

	invalid := []struct {
		name  string
		paths []string
	}{
		{"nil", nil},
		{"empty_slice", []string{}},
		{"empty_path", []string{""}},
		{"relative_path", []string{"usr/bin/go"}},
		{"nul_byte", []string{"/usr/bin/go\x00x"}},
		{"lf_byte", []string{"/usr/bin/go\n/usr/bin/true"}},
		{"cr_byte", []string{"/usr/bin/go\r/usr/bin/true"}},
		{"invalid_utf8", []string{"/usr/bin/\xff"}},
		{"non_canonical_double_slash", []string{"/usr/bin//go"}},
		{"non_canonical_dot", []string{"/bin/./true"}},
		{"shell_bin_sh", []string{"/bin/sh"}},
		{"shell_bin_bash", []string{"/bin/bash"}},
		{"shell_usr_bin_sh", []string{"/usr/bin/sh"}},
		{"shell_usr_bin_bash", []string{"/usr/bin/bash"}},
		{"shell_bin_dash", []string{"/bin/dash"}},
		{"shell_usr_bin_dash", []string{"/usr/bin/dash"}},
		{"shell_bin_zsh", []string{"/bin/zsh"}},
		{"shell_usr_bin_zsh", []string{"/usr/bin/zsh"}},
		{"shell_usr_bin_env", []string{"/usr/bin/env"}},
		{"shell_bin_env", []string{"/bin/env"}},
		{"shell_traversal", []string{"/usr/bin/../bin/sh"}},
		{"shell_dot_prefix", []string{"/bin/./bash"}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ComputeAllowlistDigest(tc.paths); err == nil {
				t.Fatalf("expected error for %v, got nil", tc.paths)
			}
		})
	}
}

func TestComputeCommandDigest(t *testing.T) {
	want := shaHex("/usr/bin/go\x00version")
	got, err := ComputeCommandDigest([]string{"/usr/bin/go", "version"})
	if err != nil {
		t.Fatalf("ComputeCommandDigest valid: %v", err)
	}
	if got != want {
		t.Fatalf("command digest mismatch: got %s, want %s", got, want)
	}

	invalid := []struct {
		name string
		argv []string
	}{
		{"nil", nil},
		{"empty_slice", []string{}},
		{"empty_first", []string{""}},
		{"empty_second", []string{"/usr/bin/true", ""}},
		{"nul_byte", []string{"/usr/bin/true", "a\x00b"}},
		{"invalid_utf8", []string{"/usr/bin/true", "\xff"}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ComputeCommandDigest(tc.argv); err == nil {
				t.Fatalf("expected error for %v, got nil", tc.argv)
			}
		})
	}
}

func TestParseAndVerifyReceiptGolden(t *testing.T) {
	m := validReceiptMap()
	raw := mustMarshalMap(t, m)

	req := VerifyRequirements{
		ExpectedAllowlistDigest: m["allowlist_digest"].(string),
		ExpectedCommandSHA256:   m["command_sha256"].(string),
		ExpectedStdoutSHA256:    m["stdout_sha256"].(string),
		MaxDurationMs:           1000,
		RequireNetworkProbe:     true,
		RequireSuccess:          true,
	}
	r, err := ParseAndVerifyReceipt(raw, req)
	if err != nil {
		t.Fatalf("ParseAndVerifyReceipt golden failed: %v", err)
	}
	if r.RunID != "run-001" || r.DurationMs != 42 || r.ScopeUnit == "" {
		t.Fatalf("unexpected decoded receipt: %+v", r)
	}

	// Empty scope_unit fails by default and is permitted only with AllowEmptyScopeUnit.
	m["scope_unit"] = ""
	if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{}); err == nil {
		t.Fatalf("empty scope_unit must be rejected by default")
	}
	if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{AllowEmptyScopeUnit: true}); err != nil {
		t.Fatalf("empty scope_unit should be accepted with AllowEmptyScopeUnit: %v", err)
	}
	m["scope_unit"] = "decathlon-iso-run-001.scope"

	// Non-zero exit and timed_out allowed when RequireSuccess is false, rejected when true.
	m["exit_code"] = int64(2)
	m["timed_out"] = true
	if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{RequireSuccess: false}); err != nil {
		t.Fatalf("non-success receipt should pass when RequireSuccess=false: %v", err)
	}
	if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{RequireSuccess: true}); err == nil {
		t.Fatalf("non-success receipt must fail when RequireSuccess=true")
	}

	// network_probe_blocked=false allowed only when RequireNetworkProbe=false.
	m["exit_code"] = int64(0)
	m["timed_out"] = false
	m["network_probe_blocked"] = false
	if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{RequireNetworkProbe: false}); err != nil {
		t.Fatalf("network_probe_blocked=false should pass when RequireNetworkProbe=false: %v", err)
	}
	if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{RequireNetworkProbe: true}); err == nil {
		t.Fatalf("network_probe_blocked=false must fail when RequireNetworkProbe=true")
	}
}

func TestParseAndVerifyReceiptRejectsMalformedJSON(t *testing.T) {
	base := mustMarshalMap(t, validReceiptMap())

	cases := []struct {
		name string
		raw  []byte
	}{
		{
			name: "duplicate_key",
			raw:  bytes.Replace(base, []byte(`"run_id":"run-001"`), []byte(`"run_id":"run-001","run_id":"run-002"`), 1),
		},
		{
			name: "unknown_field",
			raw:  bytes.Replace(base, []byte(`"run_id":"run-001"`), []byte(`"run_id":"run-001","extra":true`), 1),
		},
		{
			name: "float_duration_ms",
			raw:  bytes.Replace(base, []byte(`"duration_ms":42`), []byte(`"duration_ms":0.0`), 1),
		},
		{
			name: "float_provider_calls",
			raw:  bytes.Replace(base, []byte(`"provider_calls":0`), []byte(`"provider_calls":0.0`), 1),
		},
		{
			name: "scientific_notation",
			raw:  bytes.Replace(base, []byte(`"duration_ms":42`), []byte(`"duration_ms":1e2`), 1),
		},
		{
			name: "trailing_token",
			raw:  append(append([]byte{}, base...), []byte(" {}")...),
		},
		{
			name: "null_required_string",
			raw:  bytes.Replace(base, []byte(`"run_id":"run-001"`), []byte(`"run_id":null`), 1),
		},
		{
			name: "null_required_int",
			raw:  bytes.Replace(base, []byte(`"exit_code":0`), []byte(`"exit_code":null`), 1),
		},
		{
			name: "empty_input",
			raw:  nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseAndVerifyReceipt(tc.raw, VerifyRequirements{}); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	for _, missing := range []string{"schema", "run_id", "scope_unit", "network_probe_blocked", "allowlist_digest"} {
		t.Run("missing_"+missing, func(t *testing.T) {
			m := validReceiptMap()
			delete(m, missing)
			if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{}); err == nil {
				t.Fatalf("expected error when field %q is missing", missing)
			}
		})
	}
}

func TestParseAndVerifyReceiptNegativeInvariants(t *testing.T) {
	if err := VerifyReceipt(nil, VerifyRequirements{}); err == nil {
		t.Fatalf("VerifyReceipt(nil) must fail")
	}

	mutators := []struct {
		name   string
		mutate func(map[string]any)
		req    VerifyRequirements
	}{
		{"wrong_schema", func(m map[string]any) { m["schema"] = "decathlon/other/v1" }, VerifyRequirements{}},
		{"empty_run_id", func(m map[string]any) { m["run_id"] = "   " }, VerifyRequirements{}},
		{"wrong_method", func(m map[string]any) { m["verification_method"] = "unshare_only" }, VerifyRequirements{}},
		{"unshare_net_false", func(m map[string]any) { m["unshare_net"] = false }, VerifyRequirements{}},
		{"seccomp_false", func(m map[string]any) { m["seccomp_socket_filter"] = false }, VerifyRequirements{}},
		{"clearenv_false", func(m map[string]any) { m["clearenv"] = false }, VerifyRequirements{}},
		{"goproxy_off_false", func(m map[string]any) { m["goproxy_off"] = false }, VerifyRequirements{}},
		{"provider_calls_nonzero", func(m map[string]any) { m["provider_calls"] = int64(1) }, VerifyRequirements{}},
		{"live_traffic_true", func(m map[string]any) { m["live_traffic_enabled"] = true }, VerifyRequirements{}},
		{"self_asserted_true", func(m map[string]any) { m["self_asserted"] = true }, VerifyRequirements{}},
		{"roots_mode_false", func(m map[string]any) { m["roots_mode_0700"] = false }, VerifyRequirements{}},
		{"roots_distinct_false", func(m map[string]any) { m["roots_distinct"] = false }, VerifyRequirements{}},
		{"dup_candidate_reviewer", func(m map[string]any) { m["reviewer_root_sha256"] = m["candidate_root_sha256"] }, VerifyRequirements{}},
		{"dup_candidate_join", func(m map[string]any) { m["join_root_sha256"] = m["candidate_root_sha256"] }, VerifyRequirements{}},
		{"dup_reviewer_join", func(m map[string]any) { m["join_root_sha256"] = m["reviewer_root_sha256"] }, VerifyRequirements{}},
		{"identity_unstable", func(m map[string]any) { m["identity_stable"] = false }, VerifyRequirements{}},
		{"identity_drift", func(m map[string]any) { m["identity_after_sha256"] = shaHex("identity-v2") }, VerifyRequirements{}},
		{"external_effects_nonzero", func(m map[string]any) { m["external_effects_observed"] = int64(1) }, VerifyRequirements{}},
		{"empty_allowlist_digest", func(m map[string]any) { m["allowlist_digest"] = emptyAllowlistSHA256 }, VerifyRequirements{}},
		{"empty_scope_unit", func(m map[string]any) { m["scope_unit"] = "" }, VerifyRequirements{}},
		{"whitespace_scope_unit", func(m map[string]any) { m["scope_unit"] = "   " }, VerifyRequirements{}},
		{"negative_duration", func(m map[string]any) { m["duration_ms"] = int64(-1) }, VerifyRequirements{}},
		{"duration_exceeds_max", func(m map[string]any) { m["duration_ms"] = int64(101) }, VerifyRequirements{MaxDurationMs: 100}},
		{"negative_max_duration", func(m map[string]any) {}, VerifyRequirements{MaxDurationMs: -1}},
		{"timed_out_require_success", func(m map[string]any) { m["timed_out"] = true }, VerifyRequirements{RequireSuccess: true}},
		{"nonzero_exit_require_success", func(m map[string]any) { m["exit_code"] = int64(1) }, VerifyRequirements{RequireSuccess: true}},
		{"allowlist_mismatch", func(m map[string]any) {}, VerifyRequirements{ExpectedAllowlistDigest: shaHex("other")}},
		{"command_mismatch", func(m map[string]any) {}, VerifyRequirements{ExpectedCommandSHA256: shaHex("other")}},
		{"stdout_mismatch", func(m map[string]any) {}, VerifyRequirements{ExpectedStdoutSHA256: shaHex("other")}},
	}
	for _, tc := range mutators {
		t.Run(tc.name, func(t *testing.T) {
			m := validReceiptMap()
			tc.mutate(m)
			if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), tc.req); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	shaFields := []string{
		"candidate_root_sha256",
		"reviewer_root_sha256",
		"join_root_sha256",
		"allowlist_digest",
		"command_sha256",
		"stdout_sha256",
		"identity_before_sha256",
		"identity_after_sha256",
	}
	for _, field := range shaFields {
		t.Run("bad_hex_"+field, func(t *testing.T) {
			m := validReceiptMap()
			m[field] = strings.ToUpper(m[field].(string))
			if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{}); err == nil {
				t.Fatalf("expected error for uppercase hex in %s", field)
			}
			m[field] = "abcd"
			if _, err := ParseAndVerifyReceipt(mustMarshalMap(t, m), VerifyRequirements{}); err == nil {
				t.Fatalf("expected error for short hex in %s", field)
			}
		})
	}
}

func TestPackageImportAndInitInvariants(t *testing.T) {
	const allowedInternal = "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("os.ReadDir: %v", err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range file.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if p == "net" || strings.HasPrefix(p, "net/") {
				t.Errorf("%s imports disallowed package %q", name, p)
			}
			if p == "os/exec" {
				t.Errorf("%s imports disallowed package %q", name, p)
			}
			first := p
			if idx := strings.IndexByte(p, '/'); idx >= 0 {
				first = p[:idx]
			}
			if strings.ContainsRune(first, '.') && p != allowedInternal {
				t.Errorf("%s imports disallowed external package %q", name, p)
			}
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Recv == nil && fn.Name.Name == "init" {
				t.Errorf("%s defines disallowed init() function", name)
			}
		}
	}
	if checked == 0 {
		t.Fatalf("no non-test Go files inspected")
	}
}
