// Package isolation defines the offline verifier for I05 sandbox isolation
// receipts (decathlon/isolation-receipt/v1) and attested toolproof envelopes
// (decathlon/attested-toolproof/v1).
//
// This package is strictly offline and non-executing: it uses only the Go
// standard library and internal/wire, performs zero network or subprocess I/O,
// and defines no init() functions.
package isolation

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Contract identifiers for I05 isolation receipts.
const (
	SchemaIsolationReceiptV1       = "decathlon/isolation-receipt/v1"
	VerificationMethodSystemdBwrap = "cgroup_v2_systemd_bwrap"
	emptyAllowlistSHA256           = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

var disallowedShellBinaries = map[string]struct{}{
	"/bin/sh":       {},
	"/bin/bash":     {},
	"/bin/dash":     {},
	"/bin/zsh":      {},
	"/bin/env":      {},
	"/usr/bin/sh":   {},
	"/usr/bin/bash": {},
	"/usr/bin/dash": {},
	"/usr/bin/zsh":  {},
	"/usr/bin/env":  {},
}

// Receipt mirrors the canonical decathlon/isolation-receipt/v1 schema.
// All numeric fields are int64 (no floating-point values are permitted).
type Receipt struct {
	Schema                  string `json:"schema"`
	RunID                   string `json:"run_id"`
	VerificationMethod      string `json:"verification_method"`
	UnshareNet              bool   `json:"unshare_net"`
	SeccompSocketFilter     bool   `json:"seccomp_socket_filter"`
	Clearenv                bool   `json:"clearenv"`
	GoProxyOff              bool   `json:"goproxy_off"`
	ProviderCalls           int64  `json:"provider_calls"`
	LiveTrafficEnabled      bool   `json:"live_traffic_enabled"`
	SelfAsserted            bool   `json:"self_asserted"`
	CandidateRootSHA256     string `json:"candidate_root_sha256"`
	ReviewerRootSHA256      string `json:"reviewer_root_sha256"`
	JoinRootSHA256          string `json:"join_root_sha256"`
	RootsMode0700           bool   `json:"roots_mode_0700"`
	RootsDistinct           bool   `json:"roots_distinct"`
	AllowlistDigest         string `json:"allowlist_digest"`
	CommandSHA256           string `json:"command_sha256"`
	StdoutSHA256            string `json:"stdout_sha256"`
	ExitCode                int64  `json:"exit_code"`
	TimedOut                bool   `json:"timed_out"`
	DurationMs              int64  `json:"duration_ms"`
	IdentityBeforeSHA256    string `json:"identity_before_sha256"`
	IdentityAfterSHA256     string `json:"identity_after_sha256"`
	IdentityStable          bool   `json:"identity_stable"`
	ExternalEffectsObserved int64  `json:"external_effects_observed"`
	ScopeUnit               string `json:"scope_unit"`
	NetworkProbeBlocked     bool   `json:"network_probe_blocked"`
}

// VerifyRequirements specifies optional caller expectations enforced by
// ParseAndVerifyReceipt and VerifyReceipt in addition to unconditional
// fail-closed isolation invariants.
type VerifyRequirements struct {
	ExpectedAllowlistDigest string
	ExpectedCommandSHA256   string
	ExpectedStdoutSHA256    string
	MaxDurationMs           int64
	RequireNetworkProbe     bool
	RequireSuccess          bool
	AllowEmptyScopeUnit     bool
}

// ComputeAllowlistDigest returns the lowercase 64-hex SHA-256 digest of the
// sorted unique allowed executable paths joined by "\n" with a trailing "\n".
// It rejects empty allowlists, invalid UTF-8, empty/relative/non-canonical/NUL
// paths, and disallowed shell or env wrapper binaries.
func ComputeAllowlistDigest(paths []string) (string, error) {
	if len(paths) == 0 {
		return "", errors.New("isolation: allowlist must not be empty")
	}
	canonical := make([]string, 0, len(paths))
	for i, p := range paths {
		if p == "" {
			return "", fmt.Errorf("isolation: allowlist[%d] must not be empty", i)
		}
		if strings.ContainsRune(p, 0) {
			return "", fmt.Errorf("isolation: allowlist[%d] contains NUL byte", i)
		}
		if strings.ContainsAny(p, "\r\n") {
			return "", fmt.Errorf("isolation: allowlist[%d] contains newline or carriage return", i)
		}
		if !utf8.ValidString(p) {
			return "", fmt.Errorf("isolation: allowlist[%d] is not valid UTF-8", i)
		}
		if !strings.HasPrefix(p, "/") {
			return "", fmt.Errorf("isolation: allowlist[%d] %q must be an absolute path", i, p)
		}
		cleaned := path.Clean(p)
		if _, blocked := disallowedShellBinaries[cleaned]; blocked {
			return "", fmt.Errorf("isolation: allowlist[%d] %q is a disallowed shell binary", i, p)
		}
		if cleaned != p {
			return "", fmt.Errorf("isolation: allowlist[%d] %q must be canonical (clean: %q)", i, p, cleaned)
		}
		canonical = append(canonical, p)
	}
	slices.Sort(canonical)
	canonical = slices.Compact(canonical)
	joined := strings.Join(canonical, "\n") + "\n"
	return wire.DigestBytes([]byte(joined)), nil
}

// ComputeCommandDigest returns the lowercase 64-hex SHA-256 digest of the
// canonical UTF-8 argv elements joined by "\x00". It rejects an empty slice,
// empty elements, invalid UTF-8, and any element containing "\x00".
func ComputeCommandDigest(argv []string) (string, error) {
	if len(argv) == 0 {
		return "", errors.New("isolation: command argv must not be empty")
	}
	for i, arg := range argv {
		if arg == "" {
			return "", fmt.Errorf("isolation: command argv[%d] must not be empty", i)
		}
		if strings.ContainsRune(arg, 0) {
			return "", fmt.Errorf("isolation: command argv[%d] contains NUL byte", i)
		}
		if !utf8.ValidString(arg) {
			return "", fmt.Errorf("isolation: command argv[%d] is not valid UTF-8", i)
		}
	}
	return wire.DigestBytes([]byte(strings.Join(argv, "\x00"))), nil
}

// ParseAndVerifyReceipt strictly decodes raw JSON into a Receipt and enforces
// all fail-closed I05 isolation invariants and caller requirements.
//
// Strict decoding delegates to wire.DecodeStrictValue, which uses json.Decoder
// with UseNumber and recursively rejects duplicate keys, unknown fields,
// missing required fields, null values, floating-point or scientific-notation
// numbers, invalid UTF-8, oversized payloads, and trailing JSON tokens.
func ParseAndVerifyReceipt(raw []byte, req VerifyRequirements) (*Receipt, error) {
	var r Receipt
	if err := wire.DecodeStrictValue(raw, &r); err != nil {
		return nil, fmt.Errorf("isolation: decode receipt: %w", err)
	}
	if err := VerifyReceipt(&r, req); err != nil {
		return nil, err
	}
	return &r, nil
}

// VerifyReceipt enforces all fail-closed I05 isolation invariants and caller
// requirements on an already-decoded Receipt.
func VerifyReceipt(r *Receipt, req VerifyRequirements) error {
	if r == nil {
		return errors.New("isolation: receipt is nil")
	}
	if r.Schema != SchemaIsolationReceiptV1 {
		return fmt.Errorf("isolation: invalid schema %q (want %q)", r.Schema, SchemaIsolationReceiptV1)
	}
	if strings.TrimSpace(r.RunID) == "" {
		return errors.New("isolation: run_id must not be empty")
	}
	if r.VerificationMethod != VerificationMethodSystemdBwrap {
		return fmt.Errorf("isolation: invalid verification_method %q (want %q)", r.VerificationMethod, VerificationMethodSystemdBwrap)
	}
	if !r.UnshareNet {
		return errors.New("isolation: unshare_net must be true")
	}
	if !r.SeccompSocketFilter {
		return errors.New("isolation: seccomp_socket_filter must be true")
	}
	if !r.Clearenv {
		return errors.New("isolation: clearenv must be true")
	}
	if !r.GoProxyOff {
		return errors.New("isolation: goproxy_off must be true")
	}
	if r.ProviderCalls != 0 {
		return fmt.Errorf("isolation: provider_calls must be 0, got %d", r.ProviderCalls)
	}
	if r.LiveTrafficEnabled {
		return errors.New("isolation: live_traffic_enabled must be false")
	}
	if r.SelfAsserted {
		return errors.New("isolation: self_asserted must be false")
	}
	if !r.RootsMode0700 {
		return errors.New("isolation: roots_mode_0700 must be true")
	}
	if !r.RootsDistinct {
		return errors.New("isolation: roots_distinct must be true")
	}

	shaFields := []struct {
		name string
		val  string
	}{
		{"candidate_root_sha256", r.CandidateRootSHA256},
		{"reviewer_root_sha256", r.ReviewerRootSHA256},
		{"join_root_sha256", r.JoinRootSHA256},
		{"allowlist_digest", r.AllowlistDigest},
		{"command_sha256", r.CommandSHA256},
		{"stdout_sha256", r.StdoutSHA256},
		{"identity_before_sha256", r.IdentityBeforeSHA256},
		{"identity_after_sha256", r.IdentityAfterSHA256},
	}
	for _, f := range shaFields {
		if err := wire.ValidateSHA256(f.val); err != nil {
			return fmt.Errorf("isolation: %s: %w", f.name, err)
		}
	}
	if r.CandidateRootSHA256 == r.ReviewerRootSHA256 ||
		r.CandidateRootSHA256 == r.JoinRootSHA256 ||
		r.ReviewerRootSHA256 == r.JoinRootSHA256 {
		return errors.New("isolation: candidate, reviewer, and join root digests must be pairwise distinct")
	}

	if r.AllowlistDigest == emptyAllowlistSHA256 {
		return errors.New("isolation: allowlist_digest must not match empty allowlist")
	}
	if !req.AllowEmptyScopeUnit && strings.TrimSpace(r.ScopeUnit) == "" {
		return errors.New("isolation: scope_unit must not be empty")
	}
	if req.ExpectedAllowlistDigest != "" && r.AllowlistDigest != req.ExpectedAllowlistDigest {
		return fmt.Errorf("isolation: allowlist_digest mismatch: got %s, want %s", r.AllowlistDigest, req.ExpectedAllowlistDigest)
	}
	if req.ExpectedCommandSHA256 != "" && r.CommandSHA256 != req.ExpectedCommandSHA256 {
		return fmt.Errorf("isolation: command_sha256 mismatch: got %s, want %s", r.CommandSHA256, req.ExpectedCommandSHA256)
	}
	if req.ExpectedStdoutSHA256 != "" && r.StdoutSHA256 != req.ExpectedStdoutSHA256 {
		return fmt.Errorf("isolation: stdout_sha256 mismatch: got %s, want %s", r.StdoutSHA256, req.ExpectedStdoutSHA256)
	}

	if !r.IdentityStable || r.IdentityBeforeSHA256 != r.IdentityAfterSHA256 {
		return errors.New("isolation: execution identity must be stable with matching before/after digests")
	}
	if r.ExternalEffectsObserved != 0 {
		return fmt.Errorf("isolation: external_effects_observed must be 0, got %d", r.ExternalEffectsObserved)
	}
	if req.RequireNetworkProbe && !r.NetworkProbeBlocked {
		return errors.New("isolation: network_probe_blocked must be true")
	}
	if r.DurationMs < 0 {
		return fmt.Errorf("isolation: duration_ms must be non-negative, got %d", r.DurationMs)
	}
	if req.MaxDurationMs < 0 {
		return fmt.Errorf("isolation: req.MaxDurationMs must be non-negative, got %d", req.MaxDurationMs)
	}
	if req.MaxDurationMs > 0 && r.DurationMs > req.MaxDurationMs {
		return fmt.Errorf("isolation: duration_ms %d exceeds max %d", r.DurationMs, req.MaxDurationMs)
	}
	if req.RequireSuccess && (r.TimedOut || r.ExitCode != 0) {
		return fmt.Errorf("isolation: execution did not succeed (timed_out=%t, exit_code=%d)", r.TimedOut, r.ExitCode)
	}
	return nil
}
