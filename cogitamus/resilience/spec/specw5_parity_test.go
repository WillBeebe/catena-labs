package spec

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestSpecW5VocabExhaustiveParityAndBounds(t *testing.T) {
	for _, tok := range Objects() {
		if !IsValidObject(tok) || !IsValidAnswer(tok) {
			t.Fatalf("object token %q rejected by specw5", tok)
		}
	}
	for _, tok := range Colors() {
		if !IsValidColor(tok) || !IsValidAnswer(tok) {
			t.Fatalf("color token %q rejected by specw5", tok)
		}
	}
	for _, tok := range Horizontals() {
		if !IsValidHorizontal(tok) {
			t.Fatalf("horizontal token %q rejected by specw5", tok)
		}
	}
	for _, tok := range Verticals() {
		if !IsValidVertical(tok) {
			t.Fatalf("vertical token %q rejected by specw5", tok)
		}
	}
	for _, tok := range Positions() {
		if !IsValidPosition(tok) || !IsValidAnswer(tok) {
			t.Fatalf("position token %q rejected by specw5", tok)
		}
	}
	for _, tok := range Actions() {
		if !IsValidAction(tok) || !IsValidAnswer(tok) {
			t.Fatalf("action token %q rejected by specw5", tok)
		}
	}
	for _, tok := range Booleans() {
		if !IsValidBoolean(tok) || !IsValidAnswer(tok) {
			t.Fatalf("boolean token %q rejected by specw5", tok)
		}
	}

	// Oversized and invalid UTF-8 inputs must fail closed (never conflated with "").
	badInputs := []string{
		strings.Repeat("a", 64),
		string([]byte{0xff, 'u', 'n', 'k', 'n', 'o', 'w', 'n'}),
		"unknown" + string([]byte{0xfe}),
	}
	for _, bad := range badInputs {
		if IsValidObject(bad) || IsValidColor(bad) || IsValidHorizontal(bad) ||
			IsValidVertical(bad) || IsValidPosition(bad) || IsValidAction(bad) ||
			IsValidBoolean(bad) || IsValidAnswer(bad) {
			t.Fatalf("expected invalid/oversized vocab input %q to fail", bad)
		}
		if _, _, err := SplitPosition(bad); !errors.Is(err, ErrInvalidVocab) {
			t.Fatalf("SplitPosition(%q) = %v, want ErrInvalidVocab (must not conflate with empty string)", bad, err)
		}
	}
}

func TestSpecW5LexicalBoundsAndSHA256(t *testing.T) {
	// SHA-256: exact 64 lowercase hex only.
	validSHA := strings.Repeat("0123456789abcdef", 4)
	if !IsValidSHA256(validSHA) {
		t.Fatal("valid 64-hex SHA256 rejected")
	}
	for _, bad := range []string{
		"",
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		strings.ToUpper(validSHA),
		"sha256:" + validSHA,
		string([]byte{0xff}) + strings.Repeat("a", 63),
		strings.Repeat("０", 64),
	} {
		if IsValidSHA256(bad) {
			t.Fatalf("IsValidSHA256(%q) = true, want false", bad)
		}
	}

	// ID: exact [1..128], first ASCII alnum, rest alnum or . _ - : /
	if !IsValidID("a") || !IsValidID("A1._-:/z9") || !IsValidID(strings.Repeat("x", MaxIDLen)) {
		t.Fatal("valid IDs rejected")
	}
	for _, bad := range []string{
		"",
		strings.Repeat("x", MaxIDLen+1),
		"-starts-with-dash",
		"_starts-with-underscore",
		"has space",
		"has\nnewline",
		"non-ascii-é",
		"bad" + string([]byte{0xff}),
	} {
		if IsValidID(bad) {
			t.Fatalf("IsValidID(%q) = true, want false", bad)
		}
	}

	// Label: exact [1..160], printable ASCII 0x20..0x7e.
	if !IsValidLabel(" ") || !IsValidLabel("~") || !IsValidLabel(strings.Repeat("L", MaxLabelLen)) {
		t.Fatal("valid labels rejected")
	}
	for _, bad := range []string{
		"",
		strings.Repeat("L", MaxLabelLen+1),
		"has\ttab",
		"has\x1fctrl",
		"has\x7fdel",
		"non-ascii-α",
		"bad" + string([]byte{0xff}),
	} {
		if IsValidLabel(bad) {
			t.Fatalf("IsValidLabel(%q) = true, want false", bad)
		}
	}
}

func TestSpecW5HiddenMarkerChunkingAndUTF8Boundaries(t *testing.T) {
	markers := []string{
		"hidden_cause",
		"COMMON_CAUSE",
		"Fault_Truth",
		"answer_key",
		"GROUND_TRUTH",
		"sealed_\u212Aey", // Kelvin sign U+212A lowercases to 'k' in Go strings.ToLower
	}
	for _, m := range markers {
		if !containsHiddenMarker(m) {
			t.Fatalf("expected marker %q to be detected", m)
		}
		// Place marker right across the 256-byte chunk boundary preceded by multi-byte UTF-8 runes.
		prefix := strings.Repeat("🔥", 62) + "xx" // 62*4 + 2 = 250 bytes
		if !containsHiddenMarker(prefix + m + "_tail") {
			t.Fatalf("expected boundary-spanning marker %q to be detected", m)
		}
		// Place marker right after invalid UTF-8 byte.
		if !containsHiddenMarker(string([]byte{0xff, 0xfe}) + m) {
			t.Fatalf("expected marker %q after invalid UTF-8 byte to be detected", m)
		}
	}
	cleanLong := strings.Repeat("safe_label_αβγ_", 40)
	if containsHiddenMarker(cleanLong) {
		t.Fatal("false positive on clean long UTF-8 string")
	}
}

func TestSpecW5ControlMaskAndChallengeEdges(t *testing.T) {
	wantCodes := map[int]string{
		0: "none", 1: "C", 2: "L", 3: "LC", 4: "N", 5: "NC", 6: "NL", 7: "NLC",
		8: "D", 9: "DC", 10: "DL", 11: "DLC", 12: "DN", 13: "DNC", 14: "DNL", 15: "DNLC",
	}
	for bits := range 16 {
		m := ControlMask{
			Depth:      (bits & 8) != 0,
			Noise:      (bits & 4) != 0,
			Lateral:    (bits & 2) != 0,
			ThreeSixty: (bits & 1) != 0,
		}
		if got := m.MaskCode(); got != wantCodes[bits] {
			t.Fatalf("MaskCode(%+v) = %q, want %q", m, got, wantCodes[bits])
		}
		if m.Has("INVALID_OVERLONG_ROLE") || m.Has(SwitchRole(string([]byte{0xff}))) {
			t.Fatal("ControlMask.Has accepted invalid role")
		}
	}

	// All 12 directed edges between distinct switches must pass; 13th must fail ErrBudgetExceeded.
	allRoles := []SwitchRole{SwitchDepth, SwitchNoise, SwitchLateral, SwitchThreeSixty}
	fullMask := ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	var all12 []ChallengeEdge
	for _, a := range allRoles {
		for _, b := range allRoles {
			if a != b {
				all12 = append(all12, ChallengeEdge{From: a, To: b})
			}
		}
	}
	if err := validateChallengeEdges(all12, fullMask, ReviewOverlapping); err != nil {
		t.Fatalf("all 12 directed edges should pass, got %v", err)
	}
	if err := validateChallengeEdges(append(all12, ChallengeEdge{From: SwitchDepth, To: SwitchNoise}), fullMask, ReviewOverlapping); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for 13 edges, got %v", err)
	}
	if err := validateChallengeEdges([]ChallengeEdge{{From: SwitchDepth, To: SwitchNoise}, {From: SwitchDepth, To: SwitchNoise}}, fullMask, ReviewOverlapping); !errors.Is(err, ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for duplicate edge, got %v", err)
	}
}

func TestSpecW5DerivedRootsEdgeCasesAndFallback(t *testing.T) {
	ep := ReferenceSampleEpisode()
	base := ep.Observations[0]

	// 3-node cycle must return ErrLineageCycle.
	c1, c2, c3 := base, base, base
	c1.ID, c1.ParentIDs = "c1", []string{"c2"}
	c2.ID, c2.ParentIDs = "c2", []string{"c3"}
	c3.ID, c3.ParentIDs = "c3", []string{"c1"}
	if _, err := DerivedRoots([]Observation{c1, c2, c3}, "c1"); !errors.Is(err, ErrLineageCycle) {
		t.Fatalf("expected ErrLineageCycle for 3-node cycle, got %v", err)
	}

	// Unreachable invalid observation must not fail DerivedRoots of a valid ref.
	badUnreachable := base
	badUnreachable.ID = "bad-unreachable"
	badUnreachable.Turn = 0 // invalid
	roots, err := DerivedRoots([]Observation{base, badUnreachable}, base.ID)
	if err != nil || !reflect.DeepEqual(roots, []string{base.SourceRoot}) {
		t.Fatalf("DerivedRoots with unreachable invalid obs = (%v, %v), want [%s]", roots, err, base.SourceRoot)
	}
	// Reachable invalid observation must fail with its Validate() error.
	if _, err := DerivedRoots([]Observation{base, badUnreachable}, badUnreachable.ID); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for reachable invalid Turn=0 obs, got %v", err)
	}

	// >64 observations triggers fallback cleanly with full parity.
	many := make([]Observation, 70)
	for i := range many {
		o := base
		o.ID = fmt.Sprintf("obs-%03d", i)
		o.SourceRoot = fmt.Sprintf("root-%03d", i)
		o.ParentIDs = nil
		many[i] = o
	}
	gotMany, err := DerivedRoots(many, "obs-069", "obs-000")
	if err != nil || !reflect.DeepEqual(gotMany, []string{"root-000", "root-069"}) {
		t.Fatalf("DerivedRoots(>64) = (%v, %v), want [root-000 root-069]", gotMany, err)
	}
}

func TestSpecW5ManifestByteIdenticalToEmbeddedJSON(t *testing.T) {
	if err := VerifyEmbeddedManifest(); err != nil {
		t.Fatalf("VerifyEmbeddedManifest: %v", err)
	}
	got, err := DefaultManifest().CanonicalJSON()
	if err != nil {
		t.Fatalf("DefaultManifest().CanonicalJSON(): %v", err)
	}
	var embedded Manifest
	if err := DecodeValidated(embeddedManifestJSON, &embedded); err != nil {
		t.Fatalf("DecodeValidated(embeddedManifestJSON): %v", err)
	}
	want, err := embedded.CanonicalJSON()
	if err != nil {
		t.Fatalf("embedded.CanonicalJSON(): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("DefaultManifest CanonicalJSON diverged from embedded manifest.json:\ngot:  %s\nwant: %s", got, want)
	}
}
