package policy

import (
	"context"
	"errors"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// PropagateScope computes the monotonic union of protected scope attributes from parent into child.
// A caller may narrow authority, never expand it: ML flags and domains can only grow, ReadOnly can
// only tighten to true, Classified remains true only if both are classified, and Risk takes the max.
func PropagateScope(parent, child wire.RouteFacts) wire.RouteFacts {
	out := child
	domainSet := make(map[string]struct{}, len(parent.Domains)+len(child.Domains))
	for _, d := range parent.Domains {
		domainSet[d] = struct{}{}
	}
	for _, d := range child.Domains {
		domainSet[d] = struct{}{}
	}
	merged := make([]string, 0, len(domainSet))
	for d := range domainSet {
		merged = append(merged, d)
	}
	slices.Sort(merged)
	out.Domains = merged
	out.TouchesML = parent.TouchesML || child.TouchesML || slices.Contains(merged, wire.DomainML)
	out.Classified = parent.Classified && child.Classified
	out.ReadOnly = parent.ReadOnly || child.ReadOnly
	out.Risk = maxRisk(parent.Risk, child.Risk)
	return out
}

func maxRisk(a, b string) string {
	if a == "" || b == "" {
		return ""
	}
	rank := func(r string) int {
		switch r {
		case wire.RiskLow:
			return 1
		case wire.RiskMedium:
			return 2
		case wire.RiskHigh:
			return 3
		case wire.RiskCritical:
			return 4
		default:
			return 0
		}
	}
	ra, rb := rank(a), rank(b)
	if ra == 0 || rb == 0 {
		return ""
	}
	if ra >= rb {
		return a
	}
	return b
}

// IsMixedModelChain reports whether chain contains more than one distinct participant reference
// (including a multistep switch-away-and-back such as ["ref_a", "ref_b", "ref_a"]) or an empty ref.
func IsMixedModelChain(chain []string) bool {
	first := ""
	for _, ref := range chain {
		if ref == "" {
			return true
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

// DispatchGate enforces fail-closed admission before invoking an inner wire.Runner.
// On any deny, hold, or evaluation error, zero calls and zero packet bytes reach inner.
type DispatchGate struct {
	engine *Engine
	inner  wire.Runner
}

// NewDispatchGate constructs a DispatchGate guarding inner with engine.
func NewDispatchGate(engine *Engine, inner wire.Runner) *DispatchGate {
	return &DispatchGate{engine: engine, inner: inner}
}

// Run evaluates admission before passing pkt to inner.Run.
// If the verdict is not allow, it returns a blocked Execution and ErrDisclosureBlocked without calling inner.
func (g *DispatchGate) Run(
	ctx context.Context,
	pkt wire.Packet,
	lim wire.Limit,
	rf wire.RouteFacts,
	actx AdmissionContext,
) (wire.Execution, wire.AdmissionDecision, error) {
	if g == nil || g.engine == nil || g.inner == nil {
		return blockedExecution(wire.TermPolicyBlock), wire.AdmissionDecision{
			Verdict:     wire.VerdictHold,
			Reason:      wire.ReasonUnresolvedFacts,
			Obligations: []string{ObligationResolveMissingFacts, ObligationDoNotDisclose},
		}, errors.New("policy: dispatch gate requires non-nil engine and runner")
	}
	dec, err := g.engine.AdmitWithContext(rf, actx)
	if err != nil {
		return blockedExecution(terminationForDecision(dec)), dec, err
	}
	if dec.Verdict != wire.VerdictAllow {
		return blockedExecution(terminationForDecision(dec)), dec, ErrDisclosureBlocked
	}
	exec, runErr := g.inner.Run(ctx, pkt, lim)
	return exec, dec, runErr
}

// Recheck re-evaluates admission at claim, review, substitution, resume, write, or approval gates.
func (g *DispatchGate) Recheck(rf wire.RouteFacts, actx AdmissionContext) (wire.AdmissionDecision, error) {
	if g == nil || g.engine == nil {
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictHold,
			Reason:      wire.ReasonUnresolvedFacts,
			Obligations: []string{ObligationResolveMissingFacts, ObligationDoNotDisclose},
		}, errors.New("policy: dispatch gate requires non-nil engine")
	}
	dec, err := g.engine.AdmitWithContext(rf, actx)
	if err != nil {
		return dec, err
	}
	if dec.Verdict != wire.VerdictAllow {
		return dec, ErrDisclosureBlocked
	}
	return dec, nil
}

func blockedExecution(term string) wire.Execution {
	return wire.Execution{
		Termination: term,
		Proofs:      []wire.Proof{},
		Cost: wire.CostRecord{
			NativeUnits: map[string]int64{},
		},
		ObservedModelChain: []string{},
	}
}

func terminationForDecision(dec wire.AdmissionDecision) string {
	if dec.Reason == wire.ReasonUnavailable {
		return wire.TermBudgetBlock
	}
	if dec.Reason == wire.ReasonUnattested || dec.Reason == wire.ReasonUnresolvedFacts {
		return wire.TermIdentityUnknown
	}
	return wire.TermPolicyBlock
}
