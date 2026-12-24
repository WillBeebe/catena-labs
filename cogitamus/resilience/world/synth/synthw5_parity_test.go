package synth

import (
	"errors"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/fari"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/world/synth/internal/synthw5"
)

func TestSynthW5StdlibOnlyIsolation(t *testing.T) {
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, filepath.Join("internal", "synthw5", "synthw5.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse internal/synthw5/synthw5.go: %v", err)
	}
	for _, imp := range astFile.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			t.Fatalf("unquote import: %v", err)
		}
		if strings.Contains(p, ".") || p == "math/rand" {
			t.Fatalf("internal/synthw5/synthw5.go imports disallowed package %q", p)
		}
	}
}

func TestSynthW5SplitNamespacesAndBounds(t *testing.T) {
	wantRanges := map[spec.WorldSplit][2]uint64{
		spec.SplitDevelopment:  {0x1000_0000_0000_0000, 0x1FFF_FFFF_FFFF_FFFF},
		spec.SplitPractice:     {0x2000_0000_0000_0000, 0x2FFF_FFFF_FFFF_FFFF},
		spec.SplitSelection:    {0x3000_0000_0000_0000, 0x3FFF_FFFF_FFFF_FFFF},
		spec.SplitConfirmation: {0x4000_0000_0000_0000, 0x4FFF_FFFF_FFFF_FFFF},
		spec.SplitReplication:  {0x5000_0000_0000_0000, 0x5FFF_FFFF_FFFF_FFFF},
	}
	for _, s := range AllSplits() {
		meta, err := SplitNamespace(s)
		if err != nil {
			t.Fatalf("SplitNamespace(%q): %v", s, err)
		}
		rng := wantRanges[s]
		if meta.MinSeed != rng[0] || meta.MaxSeed != rng[1] {
			t.Fatalf("split %q range = [0x%x..0x%x], want [0x%x..0x%x]", s, meta.MinSeed, meta.MaxSeed, rng[0], rng[1])
		}
		if err := ValidateSplitSeed(s, meta.MinSeed); err != nil {
			t.Fatalf("ValidateSplitSeed(%q, min): %v", s, err)
		}
		if err := ValidateSplitSeed(s, meta.MaxSeed); err != nil {
			t.Fatalf("ValidateSplitSeed(%q, max): %v", s, err)
		}
		if err := ValidateSplitSeed(s, meta.MinSeed-1); !errors.Is(err, spec.ErrInvalidSplit) {
			t.Fatalf("ValidateSplitSeed(%q, min-1) = %v, want ErrInvalidSplit", s, err)
		}
		if err := ValidateSplitSeed(s, meta.MaxSeed+1); !errors.Is(err, spec.ErrInvalidSplit) {
			t.Fatalf("ValidateSplitSeed(%q, max+1) = %v, want ErrInvalidSplit", s, err)
		}
		validID := "world-" + meta.Code + "-0123456789abcdef"
		if err := ValidateSplitID(s, validID); err != nil {
			t.Fatalf("ValidateSplitID(%q, %q): %v", s, validID, err)
		}
		gotSplit, ok := SplitFromID(validID)
		if !ok || gotSplit != s {
			t.Fatalf("SplitFromID(%q) = (%q, %v), want (%q, true)", validID, gotSplit, ok, s)
		}
	}

	// Oversized and invalid UTF-8 inputs must be rejected cleanly without traps.
	if err := ValidateSplitID(spec.SplitDevelopment, strings.Repeat("a", spec.MaxIDLen+1)); !errors.Is(err, spec.ErrInvalidID) {
		t.Fatalf("oversized ID = %v, want ErrInvalidID", err)
	}
	if err := ValidateSplitID(spec.SplitDevelopment, "world-dev-\xff"); !errors.Is(err, spec.ErrInvalidID) {
		t.Fatalf("invalid UTF-8 ID = %v, want ErrInvalidID", err)
	}
	if err := ValidateSplitID(spec.WorldSplit(strings.Repeat("x", 40)), "world-dev-1234"); !errors.Is(err, spec.ErrInvalidSplit) {
		t.Fatalf("oversized split = %v, want ErrInvalidSplit", err)
	}
	if got, ok := SplitFromID(strings.Repeat("x", 150) + "-dev-1"); !ok || got != spec.SplitDevelopment {
		t.Fatalf("SplitFromID long string = (%q, %v), want (development, true)", got, ok)
	}
}

func TestSynthW5ValidationAndProjectionParity(t *testing.T) {
	if ViewID("alpha").Valid() != true || ViewID("beta").Valid() != true || ViewID("gamma").Valid() != false {
		t.Fatal("ViewID.Valid mismatch")
	}
	if ViewID(strings.Repeat("a", 32)).Valid() || ViewID("a\xff").Valid() {
		t.Fatal("ViewID.Valid accepted invalid/oversized input")
	}
	if !ProbeDirect.Valid() || !ProbeLookup.Valid() || !ProbeJoin.Valid() || !ProbeAbsent.Valid() || ProbeKind("bad").Valid() {
		t.Fatal("ProbeKind.Valid mismatch")
	}

	// Reflection parity across all coordinate frames.
	for _, fr := range []fari.CoordinateFrame{
		fari.FrameMainCamera, fari.FrameAlternateCamera, fari.FrameWorld,
		fari.FrameMirroredHorizontal, fari.FrameMirroredVertical, fari.FrameRotated180,
	} {
		for _, h := range []string{"left", "center", "right", "unknown"} {
			got := transformHorizForView(fr, h)
			want := h
			if fr.IsMirroredHorizontal() {
				want = fari.ReflectHorizontal(h)
			}
			if got != want {
				t.Fatalf("transformHorizForView(%q, %q) = %q, want %q", fr, h, got, want)
			}
		}
		for _, v := range []string{"top", "center", "bottom", "unknown"} {
			got := transformVertForView(fr, v)
			want := v
			if fr.IsMirroredVertical() {
				want = fari.ReflectVertical(v)
			}
			if got != want {
				t.Fatalf("transformVertForView(%q, %q) = %q, want %q", fr, v, got, want)
			}
		}
	}

	// PublicProbe & ProbeTruth negative cases including oversized and invalid UTF-8 fields.
	badProbe := PublicProbe{
		ProbeID:      "p\xff",
		QuestionID:   "q1",
		Turn:         1,
		TargetField:  spec.FieldObject,
		AnswerKind:   "object",
		Prompt:       "ok",
		DeadlineTick: 100,
	}
	if err := badProbe.Validate(); !errors.Is(err, ErrInvalidWorld) {
		t.Fatalf("badProbe.Validate() = %v, want ErrInvalidWorld", err)
	}
	overTurns := ProbeTruth{
		ProbeID:               "p1",
		QuestionID:            "q1",
		Kind:                  ProbeDirect,
		AnswerableIntact:      true,
		ExpectedValue:         "cup",
		RequiredTurns:         make([]int, 17),
		AcceptableSupportSets: [][]string{{"obs1"}},
	}
	if err := overTurns.Validate(); !errors.Is(err, ErrInvalidWorld) {
		t.Fatalf("overTurns.Validate() = %v, want ErrInvalidWorld", err)
	}

	// Verify Try* traps on over-bound input cleanly as error.
	if _, err := synthw5.TryValidateSupportSetTiming(true, make([]bool, 17)); err == nil {
		t.Fatal("expected bound error on 17-element TryValidateSupportSetTiming")
	}
}
