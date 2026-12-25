// Package c3 implements Track C Wave 3 from cogitamus/ada/SWARM.md:
//   - C3 · Retrieve just enough context (deterministic recency-plus-relevance
//     context selector with Fari 5 admission/pinning rules, consuming C2 FactIndex,
//     B2 PlanDAG active constraints, and F1 question guard state, exporting
//     ContextSelector, ContextPacket, and Last5TurnsFallback for C4, D4, and E4).
package c3

import (
	"fmt"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/memory/c3/internal/c3policy"
)

//go:generate sh -c "mkdir -p internal/c3policy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package c3policy -o - policy.fari > internal/c3policy/policy_gen.go"

const (
	// MinRelevancePPM is the minimum relevance score (0.20 = 200,000 ppm) required
	// by policy.fari to admit non-pinned context items.
	MinRelevancePPM uint64 = 200_000

	// MaxRelevancePPM is the upper bound of relevance_ppm (1.0 = 1,000,000 ppm).
	MaxRelevancePPM uint64 = 1_000_000

	// MaxPolicyTokens is the upper bound of TokenCount in policy.fari.
	MaxPolicyTokens uint64 = 100_000
)

// AdmitDecision is the public decision outcome for Fari 5 admit_context_item.
type AdmitDecision string

const (
	AdmitReject   AdmitDecision = "reject"
	AdmitPinned   AdmitDecision = "admit_pinned"
	AdmitRelevant AdmitDecision = "admit_relevant"
)

// Admitted reports whether the decision admits the item into the context packet.
func (d AdmitDecision) Admitted() bool {
	return d == AdmitPinned || d == AdmitRelevant
}

// PolicySHA256 returns the exact SHA-256 digest embedded by faric from policy.fari.
func PolicySHA256() string {
	return c3policy.FariSourceDigest
}

// AdmitInput bundles all 8 inputs evaluated by admit_context_item in Fari 5
// and its pure-Go reference mirror.
type AdmitInput struct {
	SameSession        bool
	EpochMatch         bool
	IsPinnedCorrection bool
	IsOpenObligation   bool
	IsSuperseded       bool
	ItemTokens         uint64
	RemainingBudget    uint64
	RelevancePPM       uint64
}

// AdmitContextItem evaluates the compiled Fari 5 pure fn admit_context_item.
func AdmitContextItem(in AdmitInput) (AdmitDecision, error) {
	res, err := c3policy.TryAdmitContextItem(
		in.SameSession,
		in.EpochMatch,
		in.IsPinnedCorrection,
		in.IsOpenObligation,
		in.IsSuperseded,
		in.ItemTokens,
		in.RemainingBudget,
		in.RelevancePPM,
	)
	if err != nil {
		return AdmitReject, err
	}
	if !res.Ok {
		return AdmitReject, fmt.Errorf("c3policy admit_context_item: %s", res.Err.Tag)
	}
	return admitDecisionFromFari(res.Val), nil
}

// AdmitContextItemGo is the pure-Go reference implementation of admit_context_item,
// verified for 100% parity against the compiled Fari 5 pure fn in tests.
func AdmitContextItemGo(in AdmitInput) AdmitDecision {
	if !in.SameSession || !in.EpochMatch || in.IsSuperseded {
		return AdmitReject
	}
	if in.ItemTokens == 0 || in.ItemTokens > in.RemainingBudget {
		return AdmitReject
	}
	if in.IsPinnedCorrection || in.IsOpenObligation {
		return AdmitPinned
	}
	if in.RelevancePPM >= MinRelevancePPM {
		return AdmitRelevant
	}
	return AdmitReject
}

func admitDecisionFromFari(d c3policy.AdmitDecision) AdmitDecision {
	switch d {
	case c3policy.AdmitDecision_AdmitPinned():
		return AdmitPinned
	case c3policy.AdmitDecision_AdmitRelevant():
		return AdmitRelevant
	default:
		return AdmitReject
	}
}

// UseBudgetedSelector evaluates the compiled Fari 5 pure fn use_budgeted_selector.
func UseBudgetedSelector(enabled bool, budgetTokens uint64) (bool, error) {
	res, err := c3policy.TryUseBudgetedSelector(enabled, budgetTokens)
	if err != nil {
		return false, err
	}
	if !res.Ok {
		return false, fmt.Errorf("c3policy use_budgeted_selector: %s", res.Err.Tag)
	}
	return res.Val, nil
}

// UseBudgetedSelectorGo is the pure-Go reference mirror of use_budgeted_selector.
func UseBudgetedSelectorGo(enabled bool, budgetTokens uint64) bool {
	return enabled && budgetTokens > 0
}
