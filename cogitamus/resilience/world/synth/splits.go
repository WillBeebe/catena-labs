// Package synth implements deterministic synthetic 2-view, 6-turn,
// 10-probe world generation for Cogitamus resilient intelligence (Pkg 01).
//
// It strictly separates worker-facing PublicWorld records from evaluator-only
// WorldTruth records, uses keyed crypto/sha256 + math/rand/v2 (never global
// math/rand), enforces disjoint seed and ID namespaces across all five
// spec.WorldSplits, and never imports lab/resilience/sealed.
package synth

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/fari"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/world/synth/internal/synthw5"
)

// SplitMetadata pins the disjoint seed range, ID namespace prefix, scene
// family prefix, object pool, and view frame templates assigned to a WorldSplit.
type SplitMetadata struct {
	Split          spec.WorldSplit
	Code           string
	MinSeed        uint64
	MaxSeed        uint64
	SeedRangeLabel string
	SceneFamily    string
	Objects        []string
	AlphaFrames    []fari.CoordinateFrame
	BetaFrames     []fari.CoordinateFrame
}

var allSplits = []spec.WorldSplit{
	spec.SplitDevelopment,
	spec.SplitPractice,
	spec.SplitSelection,
	spec.SplitConfirmation,
	spec.SplitReplication,
}

func boundUTF8(s string, maxBytes int) (bounded string, tooLong bool, validUTF8 bool) {
	validUTF8 = utf8.ValidString(s)
	tooLong = len(s) > maxBytes
	if validUTF8 && !tooLong {
		bounded = s
	}
	return bounded, tooLong, validUTF8
}

// AllSplits returns a defensive slice of all five supported WorldSplit values.
func AllSplits() []spec.WorldSplit {
	return slices.Clone(allSplits)
}

// SplitNamespace returns the disjoint seed, ID, scene-family, and object
// metadata assigned to split.
func SplitNamespace(split spec.WorldSplit) (SplitMetadata, error) {
	s, tooLong, validUTF8 := boundUTF8(string(split), 32)
	meta, err := synthw5.TryLookupSplitMeta(s, tooLong, validUTF8)
	if err != nil {
		return SplitMetadata{}, fmt.Errorf("%w: %v", spec.ErrInvalidSplit, err)
	}
	if !meta.Ok {
		return SplitMetadata{}, fmt.Errorf("%w: %q", spec.ErrInvalidSplit, split)
	}
	alpha := make([]fari.CoordinateFrame, len(meta.AlphaFrames))
	for i, f := range meta.AlphaFrames {
		alpha[i] = fari.CoordinateFrame(f)
	}
	beta := make([]fari.CoordinateFrame, len(meta.BetaFrames))
	for i, f := range meta.BetaFrames {
		beta[i] = fari.CoordinateFrame(f)
	}
	return SplitMetadata{
		Split:          spec.WorldSplit(meta.Split),
		Code:           meta.Code,
		MinSeed:        meta.MinSeed,
		MaxSeed:        meta.MaxSeed,
		SeedRangeLabel: meta.SeedRangeLabel,
		SceneFamily:    meta.SceneFamily,
		Objects:        slices.Clone(meta.Objects),
		AlphaFrames:    alpha,
		BetaFrames:     beta,
	}, nil
}

// ValidateSplitSeed verifies that seed lies strictly inside split's disjoint
// uint64 seed range.
func ValidateSplitSeed(split spec.WorldSplit, seed uint64) error {
	s, tooLong, validUTF8 := boundUTF8(string(split), 32)
	out, err := synthw5.TryValidateSplitSeed(s, tooLong, validUTF8, seed)
	if err != nil {
		return fmt.Errorf("%w: %v", spec.ErrInvalidSplit, err)
	}
	if out.Ok {
		return nil
	}
	if out.Code == "seed_out_of_range" {
		return fmt.Errorf("%w: seed 0x%016x outside %s range [0x%016x..0x%016x]",
			spec.ErrInvalidSplit, seed, split, out.MinSeed, out.MaxSeed)
	}
	return fmt.Errorf("%w: %q", spec.ErrInvalidSplit, split)
}

// ValidateSplitID verifies that id carries split's disjoint namespace prefix
// segment (e.g., "<kind>-<splitcode>-<hex>").
func ValidateSplitID(split spec.WorldSplit, id string) error {
	s, sLong, sUTF8 := boundUTF8(string(split), 32)
	idStr, idLong, idUTF8 := boundUTF8(id, spec.MaxIDLen)
	out, err := synthw5.TryValidateSplitId(s, sLong, sUTF8, idStr, idLong, idUTF8)
	if err != nil {
		return fmt.Errorf("%w: %v", spec.ErrInvalidSplit, err)
	}
	if out.Ok {
		return nil
	}
	switch out.Code {
	case "invalid_id":
		return fmt.Errorf("%w: %q", spec.ErrInvalidID, id)
	case "missing_split_namespace":
		return fmt.Errorf("%w: id %q missing split namespace %q", spec.ErrInvalidSplit, id, out.SplitCode)
	default:
		return fmt.Errorf("%w: %q", spec.ErrInvalidSplit, split)
	}
}

// SplitFromID infers the WorldSplit from an opaque split-namespaced ID.
func SplitFromID(id string) (spec.WorldSplit, bool) {
	idStr, idLong, idUTF8 := boundUTF8(id, spec.MaxIDLen)
	if idLong || !idUTF8 {
		for _, s := range allSplits {
			meta, err := SplitNamespace(s)
			if err == nil && strings.Contains(id, "-"+meta.Code+"-") {
				return s, true
			}
		}
		return "", false
	}
	out, err := synthw5.TrySplitFromId(idStr, idLong, idUTF8)
	if err != nil {
		panic(fmt.Sprintf("synthw5.TrySplitFromId: %v", err))
	}
	if !out.Found {
		return "", false
	}
	return spec.WorldSplit(out.Split), true
}

func transformLineageForFrame(frame fari.CoordinateFrame) []string {
	fStr, fLong, fUTF8 := boundUTF8(string(frame), 32)
	out, err := synthw5.TryTransformLineageForFrame(fStr, fLong, fUTF8)
	if err != nil {
		panic(fmt.Sprintf("synthw5.TryTransformLineageForFrame: %v", err))
	}
	return slices.Clone(out)
}
