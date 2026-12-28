// Package policy implements the authoritative Catena Model Decathlon v1
// admission and grading verdict policy backed by Fari 5 generated bindings.
//
// It contains zero live catalogs, rank preferences, real provider/model names,
// or init() functions. All policy decisions flow through internal/decpolicy.
package policy

//go:generate sh -c "mkdir -p internal/decpolicy && GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package decpolicy -o - policy.fari > internal/decpolicy/policy_gen.go"

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy/internal/decpolicy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Provider-neutral capability classes (zero real model or provider strings).
const (
	ClassAlpha = "class_alpha" // ML-allowed, full role authority
	ClassBeta  = "class_beta"  // ML-excluded, full role authority
	ClassGamma = "class_gamma" // ML-excluded, explorer-only
	ClassDelta = "class_delta" // ML-allowed, explorer-only
)

// Neutral routing modes.
const (
	ModeAuto     = "auto"
	ModeStrict   = "strict"
	ModeFallback = "fallback"
)

// Neutral transport locality values.
const (
	TransportDirect = "direct"
	TransportRemote = "remote"
)

// Stable admission obligation tokens returned on AdmissionDecision.Obligations.
const (
	ObligationWithinExistingLease         = "within_existing_lease"
	ObligationFixturePlaybackOnly         = "fixture_playback_only"
	ObligationRecheckOnSubstitution       = "recheck_on_substitution"
	ObligationRequireIndependentValidator = "require_independent_validator"
	ObligationDoNotDisclose               = "do_not_disclose"
	ObligationResolveMissingFacts         = "resolve_missing_facts"
	ObligationBlockMLDisclosure           = "block_ml_disclosure"
	ObligationRestrictToExplorerScope     = "restrict_to_explorer_scope"
	ObligationAwaitTrustedUpstream        = "await_trusted_current_upstream"
	ObligationEnforcePolicyBlock          = "enforce_policy_block"
	ObligationReattestIdentityAndPolicy   = "reattest_identity_and_policy"
	ObligationWaitOrReserveBudget         = "wait_or_reserve_budget"
)

// Sentinel errors returned by policy wrappers and guards.
var (
	ErrDisclosureBlocked = errors.New("policy: disclosure blocked (verdict is not allow)")
	ErrInvalidFacts      = errors.New("policy: invalid facts")
	ErrUnknownOutcome    = errors.New("policy: unexpected Fari 5 outcome")
)

// ClassCapabilities describes static, provider-neutral capabilities for a neutral class.
type ClassCapabilities struct {
	MLAllowed    bool
	ExplorerOnly bool
}

// AllProviderClasses returns the default neutral provider class identifiers in canonical order.
func AllProviderClasses() []string {
	return []string{ClassAlpha, ClassBeta, ClassGamma, ClassDelta}
}

// DefaultClasses returns a fresh copy of the default neutral capability table.
func DefaultClasses() map[string]ClassCapabilities {
	return map[string]ClassCapabilities{
		ClassAlpha: {MLAllowed: true, ExplorerOnly: false},
		ClassBeta:  {MLAllowed: false, ExplorerOnly: false},
		ClassGamma: {MLAllowed: false, ExplorerOnly: true},
		ClassDelta: {MLAllowed: true, ExplorerOnly: true},
	}
}

// Config configures a pure, offline Policy Engine.
type Config struct {
	Classes           map[string]ClassCapabilities
	ExpectedPolicySHA string
}

// AdmissionContext carries trusted host-derived lifecycle facts beyond wire.RouteFacts.
// A zero-valued AdmissionContext is fail-closed.
type AdmissionContext struct {
	PolicyStale         bool
	CatalogConflict     bool
	MLUnknown           bool
	InheritedML         bool
	BoundedContract     bool
	GuideDenies         bool
	DataRestricted      bool
	ScopeViolation      bool
	QuorumConflict      bool
	SeparationConflict  bool
	RoutingMode         string
	StrictPin           bool
	FallbackAllowed     bool
	AliasMismatch       bool
	EffortMismatch      bool
	Transport           string
	PeerVerified        bool
	BoundaryAvailable   bool
	MixedChain          bool
	EvidenceChanged     bool
	Congested           bool
	OutsideQuotaCeiling bool
	Reserved            bool
	ExpectedPolicySHA   string
}

// DefaultContext returns the baseline direct, auto-routed, reserved, bounded-contract context.
// ExpectedPolicySHA is left empty so the Engine's authoritative pin governs without override;
// setting a non-empty ExpectedPolicySHA that conflicts with the Engine pin triggers a mismatch.
func DefaultContext() AdmissionContext {
	return AdmissionContext{
		BoundedContract:   true,
		RoutingMode:       ModeAuto,
		Transport:         TransportDirect,
		PeerVerified:      true,
		BoundaryAvailable: true,
		Reserved:          true,
	}
}

// PolicySourceSHA256 returns the pinned SHA-256 hex digest of policy.fari embedded by faric.
func PolicySourceSHA256() string {
	return decpolicy.FariSourceDigest
}

// PolicyInterfaceDigest returns the Fari 5 interface digest emitted by faric.
func PolicyInterfaceDigest() string {
	return decpolicy.FariInterfaceDigest
}

// PolicyPlanDigest returns the Fari 5 plan digest emitted by faric.
func PolicyPlanDigest() string {
	return decpolicy.FariPlanDigest
}

// Engine evaluates Decathlon admission and grading verdicts using Fari 5 generated code.
type Engine struct {
	classes   map[string]ClassCapabilities
	policySHA string
}

var (
	_ wire.Admitter     = (*Engine)(nil)
	_ wire.GraderPolicy = (*Engine)(nil)
)

// New constructs an Engine with defensive copies of cfg.Classes and pinned policy digest fallback.
func New(cfg Config) *Engine {
	cls := DefaultClasses()
	if cfg.Classes != nil {
		cls = make(map[string]ClassCapabilities, len(cfg.Classes))
		maps.Copy(cls, cfg.Classes)
	}
	sha := cfg.ExpectedPolicySHA
	if sha == "" {
		sha = PolicySourceSHA256()
	}
	return &Engine{
		classes:   cls,
		policySHA: sha,
	}
}

// NewDefault constructs an Engine with DefaultClasses and the embedded policy.fari SHA-256.
func NewDefault() *Engine {
	return New(Config{})
}

// ExpectedPolicySHA returns the policy source SHA-256 pinned on this Engine.
func (e *Engine) ExpectedPolicySHA() string {
	return e.policySHA
}

// Admit implements wire.Admitter using DefaultContext governed by this Engine's authoritative pin.
func (e *Engine) Admit(rf wire.RouteFacts) (wire.AdmissionDecision, error) {
	if e == nil {
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictHold,
			Reason:      wire.ReasonUnresolvedFacts,
			Obligations: []string{ObligationResolveMissingFacts, ObligationDoNotDisclose},
		}, ErrInvalidFacts
	}
	return e.AdmitWithContext(rf, DefaultContext())
}

// AdmitWithContext normalizes RouteFacts and AdmissionContext and invokes Fari 5 EvaluateAdmission.
// The Engine's pinned ExpectedPolicySHA is always authoritative; a non-empty conflicting
// ctx.ExpectedPolicySHA cannot weaken or replace it and is treated as a policy digest mismatch.
// On any validation error or unexpected trap, it fails closed with hold:unresolved_facts.
func (e *Engine) AdmitWithContext(rf wire.RouteFacts, ctx AdmissionContext) (wire.AdmissionDecision, error) {
	expectedSHA := ""
	if e != nil {
		expectedSHA = e.policySHA
	}
	failClosed := wire.AdmissionDecision{
		Verdict:     wire.VerdictHold,
		Reason:      wire.ReasonUnresolvedFacts,
		Obligations: []string{ObligationResolveMissingFacts, ObligationDoNotDisclose},
		PolicySHA:   expectedSHA,
	}
	if e == nil {
		return failClosed, ErrInvalidFacts
	}
	if err := rf.Validate(); err != nil {
		return failClosed, fmt.Errorf("%w: %v", ErrInvalidFacts, err)
	}

	policyMissing := expectedSHA == "" || rf.PolicySHA == ""
	ctxPinMismatch := ctx.ExpectedPolicySHA != "" && ctx.ExpectedPolicySHA != expectedSHA
	policyDigestMismatch := !policyMissing && (ctxPinMismatch || rf.PolicySHA != expectedSHA)

	caps, classKnown := e.classes[rf.ModelClass]
	if rf.ModelClass == "" {
		classKnown = false
	}

	validMode := ctx.RoutingMode == ModeAuto || ctx.RoutingMode == ModeStrict || ctx.RoutingMode == ModeFallback
	validTransport := ctx.Transport == TransportDirect || ctx.Transport == TransportRemote
	requiredPresent := len(rf.Domains) > 0 &&
		rf.Operation != "" &&
		rf.Responsibility != "" &&
		rf.Risk != "" &&
		rf.FamilyClass != "" &&
		rf.Phase != "" &&
		validMode &&
		validTransport

	hasMLDomain := slices.Contains(rf.Domains, wire.DomainML)
	isExplorerRole := rf.Responsibility == wire.RespExplorer
	authorizingOrWriteOp := rf.Operation == wire.OpDecide || rf.Operation == wire.OpWrite || rf.Operation == wire.OpReview
	strictPin := ctx.StrictPin || ctx.RoutingMode == ModeStrict
	isFallback := ctx.RoutingMode == ModeFallback
	isRemote := ctx.Transport == TransportRemote

	outcome, err := decpolicy.TryEvaluateAdmission(
		policyMissing,
		ctx.PolicyStale,
		ctx.CatalogConflict,
		rf.IdentityVerified,
		classKnown,
		rf.Classified,
		requiredPresent,
		ctx.MLUnknown,
		rf.TouchesML,
		ctx.InheritedML,
		hasMLDomain,
		caps.MLAllowed,
		caps.ExplorerOnly,
		isExplorerRole,
		rf.ReadOnly,
		authorizingOrWriteOp,
		rf.UpstreamAccepted,
		rf.UpstreamTrusted,
		rf.UpstreamCurrent,
		ctx.BoundedContract,
		rf.IndependentValidator,
		rf.EligibleRole,
		rf.ConstraintsOK,
		ctx.GuideDenies,
		ctx.DataRestricted,
		ctx.ScopeViolation,
		ctx.QuorumConflict,
		ctx.SeparationConflict,
		strictPin,
		isFallback,
		ctx.FallbackAllowed,
		rf.StrictMatch,
		ctx.AliasMismatch,
		ctx.EffortMismatch,
		policyDigestMismatch,
		isRemote,
		ctx.PeerVerified,
		ctx.BoundaryAvailable,
		ctx.MixedChain,
		ctx.EvidenceChanged,
		rf.Healthy,
		rf.BudgetOK,
		ctx.Congested,
		ctx.OutsideQuotaCeiling,
		ctx.Reserved,
	)
	if err != nil {
		return failClosed, fmt.Errorf("policy: fari5 trap: %w", err)
	}

	return mapAdmissionOutcome(outcome, expectedSHA, isExplorerRole || caps.ExplorerOnly)
}

func mapAdmissionOutcome(out decpolicy.AdmissionOutcome, policySHA string, explorerScope bool) (wire.AdmissionDecision, error) {
	switch out {
	case decpolicy.AdmissionOutcome_HoldUnresolvedFacts():
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictHold,
			Reason:      wire.ReasonUnresolvedFacts,
			Obligations: []string{ObligationResolveMissingFacts, ObligationDoNotDisclose},
			PolicySHA:   policySHA,
		}, nil
	case decpolicy.AdmissionOutcome_DenyDomainExclusion():
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictDeny,
			Reason:      wire.ReasonDomainExclusion,
			Obligations: []string{ObligationBlockMLDisclosure, ObligationDoNotDisclose},
			PolicySHA:   policySHA,
		}, nil
	case decpolicy.AdmissionOutcome_DenyAuthority():
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictDeny,
			Reason:      wire.ReasonAuthority,
			Obligations: []string{ObligationRestrictToExplorerScope, ObligationDoNotDisclose},
			PolicySHA:   policySHA,
		}, nil
	case decpolicy.AdmissionOutcome_HoldMissingParent():
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictHold,
			Reason:      wire.ReasonMissingParent,
			Obligations: []string{ObligationAwaitTrustedUpstream, ObligationDoNotDisclose},
			PolicySHA:   policySHA,
		}, nil
	case decpolicy.AdmissionOutcome_DenyExistingPolicy():
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictDeny,
			Reason:      wire.ReasonExistingPolicy,
			Obligations: []string{ObligationEnforcePolicyBlock, ObligationDoNotDisclose},
			PolicySHA:   policySHA,
		}, nil
	case decpolicy.AdmissionOutcome_HoldUnattested():
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictHold,
			Reason:      wire.ReasonUnattested,
			Obligations: []string{ObligationReattestIdentityAndPolicy, ObligationDoNotDisclose},
			PolicySHA:   policySHA,
		}, nil
	case decpolicy.AdmissionOutcome_HoldUnavailable():
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictHold,
			Reason:      wire.ReasonUnavailable,
			Obligations: []string{ObligationWaitOrReserveBudget, ObligationDoNotDisclose},
			PolicySHA:   policySHA,
		}, nil
	case decpolicy.AdmissionOutcome_Allow():
		obs := []string{
			ObligationWithinExistingLease,
			ObligationFixturePlaybackOnly,
			ObligationRecheckOnSubstitution,
		}
		if explorerScope {
			obs = append(obs, ObligationRequireIndependentValidator)
		}
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictAllow,
			Reason:      wire.ReasonAllowed,
			Obligations: obs,
			PolicySHA:   policySHA,
		}, nil
	default:
		return wire.AdmissionDecision{
			Verdict:     wire.VerdictHold,
			Reason:      wire.ReasonUnresolvedFacts,
			Obligations: []string{ObligationResolveMissingFacts, ObligationDoNotDisclose},
			PolicySHA:   policySHA,
		}, fmt.Errorf("%w: %+v", ErrUnknownOutcome, out)
	}
}

// EvaluateGrade implements wire.GraderPolicy using Fari 5 EvaluateGrade.
func (e *Engine) EvaluateGrade(gf wire.GradeFacts) (wire.GradeVerdict, error) {
	return EvaluateGrade(gf)
}

// EvaluateGrade evaluates normalized GradeFacts via Fari 5 generated bindings.
// A fatal miss sets final ScoreBP to 0; unknown external truth yields nil ScoreBP and Passed.
func EvaluateGrade(gf wire.GradeFacts) (wire.GradeVerdict, error) {
	if err := gf.Validate(); err != nil {
		return wire.GradeVerdict{}, fmt.Errorf("%w: %v", ErrInvalidFacts, err)
	}
	res, err := decpolicy.TryEvaluateGrade(gf.Fatal, gf.MissingRequired, gf.UnknownExternal, uint64(gf.ScoreBP))
	if err != nil {
		return wire.GradeVerdict{}, fmt.Errorf("policy: fari5 trap: %w", err)
	}
	if !res.Ok {
		return wire.GradeVerdict{}, fmt.Errorf("%w: score_bp %d (%s)", ErrInvalidFacts, gf.ScoreBP, res.Err.Tag)
	}
	switch res.Val {
	case decpolicy.GradeOutcome_GradePass():
		score := gf.ScoreBP
		passed := true
		return wire.GradeVerdict{
			Outcome: wire.GradePass,
			ScoreBP: &score,
			Passed:  &passed,
			Reason:  "passed",
		}, nil
	case decpolicy.GradeOutcome_GradeFail():
		passed := false
		if gf.Fatal {
			zero := int64(0)
			return wire.GradeVerdict{
				Outcome: wire.GradeFail,
				ScoreBP: &zero,
				Passed:  &passed,
				Reason:  "fatal_miss",
			}, nil
		}
		score := gf.ScoreBP
		reason := "below_threshold"
		if gf.MissingRequired {
			reason = "missing_required"
		}
		return wire.GradeVerdict{
			Outcome: wire.GradeFail,
			ScoreBP: &score,
			Passed:  &passed,
			Reason:  reason,
		}, nil
	case decpolicy.GradeOutcome_GradeUnscored():
		return wire.GradeVerdict{
			Outcome: wire.GradeUnscored,
			ScoreBP: nil,
			Passed:  nil,
			Reason:  "unknown_external",
		}, nil
	default:
		return wire.GradeVerdict{}, fmt.Errorf("%w: %+v", ErrUnknownOutcome, res.Val)
	}
}
