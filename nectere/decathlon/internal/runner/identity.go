package runner

import (
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// IdentityAssessment summarizes participant identity stability over an attempt.
type IdentityAssessment struct {
	Stable          bool
	Mixed           bool
	IdentityUnknown bool
	Termination     string
	DistinctRefs    []string
}

// IsMixedChain reports whether chain contains more than one distinct participant
// reference — including an away-and-back switch such as ["a", "b", "a"] even
// when the first and final labels match.
func IsMixedChain(chain []string) bool {
	if len(chain) == 0 {
		return false
	}
	first := ""
	for _, ref := range chain {
		if ref == "" {
			continue
		}
		if first == "" {
			first = ref
			continue
		}
		if ref != first {
			return true
		}
	}
	return false
}

// AnalyzeIdentityChain evaluates requestedRef, resolvedRef, and the full
// observed model chain for identity stability.
//
// Rules:
//   - An empty observedChain, any empty entry in observedChain, or an empty
//     resolvedRef marks the attempt as identity_unknown.
//   - Any chain with more than one distinct participant reference — including
//     away-and-back switches like ["ref_a", "ref_b", "ref_a"] where the final
//     label matches the initial/requested label — marks the attempt as mixed.
//   - If resolvedRef disagrees with the single observed reference, the attempt
//     is also marked as mixed.
func AnalyzeIdentityChain(requestedRef, resolvedRef string, observedChain []string) IdentityAssessment {
	if len(observedChain) == 0 || resolvedRef == "" {
		return IdentityAssessment{
			IdentityUnknown: true,
			Termination:     wire.TermIdentityUnknown,
			DistinctRefs:    []string{},
		}
	}

	distinct := make([]string, 0, len(observedChain))
	for _, ref := range observedChain {
		if ref == "" {
			return IdentityAssessment{
				IdentityUnknown: true,
				Termination:     wire.TermIdentityUnknown,
				DistinctRefs:    distinct,
			}
		}
		if !slices.Contains(distinct, ref) {
			distinct = append(distinct, ref)
		}
	}

	if len(distinct) > 1 {
		return IdentityAssessment{
			Mixed:        true,
			Termination:  wire.TermMixed,
			DistinctRefs: distinct,
		}
	}

	// Single distinct observed ref, but resolvedRef disagrees with it.
	if resolvedRef != distinct[0] {
		if !slices.Contains(distinct, resolvedRef) {
			distinct = append(distinct, resolvedRef)
		}
		return IdentityAssessment{
			Mixed:        true,
			Termination:  wire.TermMixed,
			DistinctRefs: distinct,
		}
	}

	_ = requestedRef
	return IdentityAssessment{
		Stable:       true,
		Termination:  wire.TermCompleted,
		DistinctRefs: distinct,
	}
}
