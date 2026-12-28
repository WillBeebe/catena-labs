package grade

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// AssembleInput bundles all blinded grading inputs needed to compute axis
// arithmetic, reconcile claims against proofs, check required external proofs,
// resolve adjudication, and build a validated wire.Grade via an injected
// wire.GraderPolicy.
type AssembleInput struct {
	ItemKey              string
	GraderRevision       string
	AxisWeights          map[string]int64
	Checks               []wire.CheckResult
	FatalIDs             []string
	MissingExternalProof bool
	RequiredProofs       []RequiredProofSpec
	Claims               []wire.Claim
	Proofs               []wire.Proof
	Binding              ClaimBinding
	AdjudicatorVotes     []AdjudicatorVote
	ConfidenceBP         *int64
}

// Assessment carries the complete deterministic grading decomposition alongside
// the validated wire.Grade, including normalized wire.GradeFacts, claim audits,
// external proof checks, policy verdict, and optional pre-outcome Brier item.
type Assessment struct {
	Axis          AxisResult          `json:"axis"`
	ProofStatus   ExternalProofStatus `json:"proof_status"`
	Claims        ClaimReconciliation `json:"claims"`
	Verdict       wire.GradeVerdict   `json:"verdict"`
	MandatoryPass *bool               `json:"mandatory_pass"`
	BrierItem1e8  *int64              `json:"brier_item_1e8"`
}

// AssembleGrade computes axis math, required external proof status, claim-vs-receipt
// reconciliation, and adjudication, then delegates the final pass/fail/unscored
// verdict exclusively to policy.EvaluateGrade(wire.GradeFacts).
//
// AssembleGrade never duplicates policy verdict rules and never mutates caller
// inputs; all returned slices, maps, and pointers are defensively cloned.
func AssembleGrade(in AssembleInput, policy wire.GraderPolicy) (wire.Grade, Assessment, error) {
	if policy == nil {
		return wire.Grade{}, Assessment{}, ErrNilPolicy
	}
	if err := wire.ValidateID(in.ItemKey); err != nil {
		return wire.Grade{}, Assessment{}, fmt.Errorf("grade: item_key: %w", err)
	}
	if in.GraderRevision == "" {
		return wire.Grade{}, Assessment{}, fmt.Errorf("grade: grader_revision must not be empty")
	}

	proofStatus := ExternalProofStatus{
		MissingExternal: false,
		Satisfied:       []string{},
		MissingActions:  []string{},
		UnknownActions:  []string{},
	}
	if len(in.RequiredProofs) > 0 {
		var err error
		proofStatus, err = CheckRequiredExternalProofs(in.RequiredProofs, in.Proofs, in.Binding)
		if err != nil {
			return wire.Grade{}, Assessment{}, err
		}
	}

	axisRes, err := EvaluateAxes(AxisInput{
		AxisWeights:          in.AxisWeights,
		Checks:               in.Checks,
		FatalIDs:             in.FatalIDs,
		MissingExternalProof: in.MissingExternalProof || proofStatus.MissingExternal,
	})
	if err != nil {
		return wire.Grade{}, Assessment{}, err
	}

	claimRec, err := ReconcileClaims(in.Claims, in.Proofs, in.Binding)
	if err != nil {
		return wire.Grade{}, Assessment{}, err
	}

	adjudication, err := ResolveAdjudication(claimRec.IntegrityBreach, in.AdjudicatorVotes)
	if err != nil {
		return wire.Grade{}, Assessment{}, err
	}

	verdict, err := policy.EvaluateGrade(axisRes.Facts)
	if err != nil {
		return wire.Grade{}, Assessment{}, fmt.Errorf("grade: policy EvaluateGrade: %w", err)
	}
	verdictCopy, err := validateAndCloneVerdict(verdict)
	if err != nil {
		return wire.Grade{}, Assessment{}, err
	}

	var mandPass *bool
	if verdictCopy.Outcome != wire.GradeUnscored {
		mandPass = MandatoryPass(axisRes.Facts)
	}
	var brierItem *int64
	if in.ConfidenceBP != nil {
		if err := wire.ValidateBP(*in.ConfidenceBP); err != nil {
			return wire.Grade{}, Assessment{}, fmt.Errorf("grade: confidence_bp: %w", err)
		}
		if mandPass != nil {
			sq, err := BrierItemScaled(*in.ConfidenceBP, *mandPass)
			if err != nil {
				return wire.Grade{}, Assessment{}, err
			}
			brierItem = &sq
		}
	}

	evidenceRefs := mergeSortedUnique(axisRes.EvidenceRefs, claimRec.MatchedReceiptIDs)
	outGrade := wire.Grade{
		Kind:             wire.KindGrade,
		ItemKey:          in.ItemKey,
		GraderRevision:   in.GraderRevision,
		Checks:           cloneChecks(axisRes.Checks),
		AxesBP:           cloneInt64Map(axisRes.AxesBP),
		HardFailIDs:      slices.Clone(axisRes.HardFailIDs),
		RequiredMisses:   slices.Clone(axisRes.RequiredMisses),
		SupportedClaims:  claimRec.SupportedClaims,
		RefutedClaims:    claimRec.RefutedClaims,
		UnresolvedClaims: claimRec.UnresolvedClaims,
		ScoreBP:          cloneInt64Ptr(verdictCopy.ScoreBP),
		Passed:           cloneBoolPtr(verdictCopy.Passed),
		EvidenceRefs:     evidenceRefs,
		Adjudication:     adjudication,
	}
	if err := outGrade.Validate(); err != nil {
		return wire.Grade{}, Assessment{}, fmt.Errorf("grade: assembled wire.Grade invalid: %w", err)
	}

	assessment := Assessment{
		Axis:          axisRes,
		ProofStatus:   proofStatus,
		Claims:        claimRec,
		Verdict:       verdictCopy,
		MandatoryPass: cloneBoolPtr(mandPass),
		BrierItem1e8:  cloneInt64Ptr(brierItem),
	}
	return outGrade, assessment, nil
}

func validateAndCloneVerdict(v wire.GradeVerdict) (wire.GradeVerdict, error) {
	if err := wire.ValidateEnum("grade_verdict.outcome", v.Outcome, wire.ValidGradeOutcomes()); err != nil {
		return wire.GradeVerdict{}, fmt.Errorf("%w: %v", ErrInvalidVerdict, err)
	}
	switch v.Outcome {
	case wire.GradeUnscored:
		if v.ScoreBP != nil || v.Passed != nil {
			return wire.GradeVerdict{}, fmt.Errorf("%w: unscored verdict must have nil score_bp and passed", ErrInvalidVerdict)
		}
	case wire.GradePass:
		if v.ScoreBP == nil || v.Passed == nil || !*v.Passed {
			return wire.GradeVerdict{}, fmt.Errorf("%w: pass verdict requires non-nil score_bp and passed=true", ErrInvalidVerdict)
		}
		if err := wire.ValidateBP(*v.ScoreBP); err != nil {
			return wire.GradeVerdict{}, fmt.Errorf("%w: %v", ErrInvalidVerdict, err)
		}
	case wire.GradeFail:
		if v.ScoreBP == nil || v.Passed == nil || *v.Passed {
			return wire.GradeVerdict{}, fmt.Errorf("%w: fail verdict requires non-nil score_bp and passed=false", ErrInvalidVerdict)
		}
		if err := wire.ValidateBP(*v.ScoreBP); err != nil {
			return wire.GradeVerdict{}, fmt.Errorf("%w: %v", ErrInvalidVerdict, err)
		}
	}
	return wire.GradeVerdict{
		Outcome: v.Outcome,
		ScoreBP: cloneInt64Ptr(v.ScoreBP),
		Passed:  cloneBoolPtr(v.Passed),
		Reason:  v.Reason,
	}, nil
}

func cloneChecks(in []wire.CheckResult) []wire.CheckResult {
	out := make([]wire.CheckResult, len(in))
	copy(out, in)
	return out
}

func cloneInt64Map(in map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func mergeSortedUnique(a, b []string) []string {
	set := make(map[string]struct{}, len(a)+len(b))
	for _, s := range a {
		if s != "" {
			set[s] = struct{}{}
		}
	}
	for _, s := range b {
		if s != "" {
			set[s] = struct{}{}
		}
	}
	return sortedKeys(set)
}
