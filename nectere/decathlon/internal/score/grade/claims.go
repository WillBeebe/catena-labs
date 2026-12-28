package grade

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Claim reconciliation verdict constants.
const (
	ClaimVerdictSupported  = "supported"
	ClaimVerdictRefuted    = "refuted"
	ClaimVerdictUnresolved = "unresolved"
)

// Claim reconciliation reason constants.
const (
	ClaimReasonReceiptSupported       = "receipt_supported"
	ClaimReasonMissingReceipt         = "missing_receipt"
	ClaimReasonMissingReceiptID       = "missing_receipt_id"
	ClaimReasonAmbiguousReceiptRef    = "ambiguous_receipt_ref"
	ClaimReasonReceiptStatusUnknown   = "receipt_status_unknown"
	ClaimReasonReceiptStatusFail      = "receipt_status_fail"
	ClaimReasonInputRevisionMismatch  = "input_revision_mismatch"
	ClaimReasonArtifactMismatch       = "artifact_subject_mismatch"
	ClaimReasonToolchainMismatch      = "toolchain_mismatch"
	ClaimReasonActionMismatch         = "action_mismatch"
	ClaimReasonOriginMismatch         = "origin_mismatch"
	ClaimReasonSyntheticForNonFixture = "synthetic_proof_for_non_fixture"
	ClaimReasonPredictedUnobserved    = "predicted_unobserved"
	ClaimReasonNotRunDeclared         = "not_run_declared"
	ClaimReasonContradictsNotRun      = "contradicts_not_run"
)

// Sentinel errors for claim reconciliation, external proof checks, and adjudication.
var (
	ErrConflictingProof   = errors.New("grade: conflicting duplicate proof observation_id")
	ErrInvalidBinding     = errors.New("grade: invalid proof binding")
	ErrInvalidAdjudicator = errors.New("grade: invalid adjudicator vote")
)

// ClaimBinding declares the host-attested subject, revision, toolchain, origin,
// and per-check action constraints validated against observed wire.Proof records.
type ClaimBinding struct {
	// ExpectedCaseInputSHA, if non-empty, requires matching Proof.CaseInputSHA.
	ExpectedCaseInputSHA string
	// ExpectedArtifactSHA, if non-empty, requires matching Proof.ArtifactSHA.
	ExpectedArtifactSHA string
	// ExpectedToolchainSHA, if non-empty, requires matching Proof.ToolchainSHA.
	ExpectedToolchainSHA string
	// ExpectedOrigin, if non-empty, validates Proof.Origin and enforces that
	// synthetic/fixture proofs never attest a non-fixture run.
	ExpectedOrigin string
	// CheckActions optionally restricts which Proof.Action values are valid for
	// a given check_id.
	CheckActions map[string][]string
	// ReceiptAlias optionally maps a Claim.ReceiptIDs token to an explicit
	// Proof.ObservationID.
	ReceiptAlias map[string]string
}

func (b ClaimBinding) validate() error {
	for name, sha := range map[string]string{
		"expected_case_input_sha": b.ExpectedCaseInputSHA,
		"expected_artifact_sha":   b.ExpectedArtifactSHA,
		"expected_toolchain_sha":  b.ExpectedToolchainSHA,
	} {
		if sha != "" {
			if err := wire.ValidateSHA256(sha); err != nil {
				return fmt.Errorf("%w: %s: %v", ErrInvalidBinding, name, err)
			}
		}
	}
	if b.ExpectedOrigin != "" {
		if err := wire.ValidateEnum("binding.expected_origin", b.ExpectedOrigin, wire.ValidOrigins()); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidBinding, err)
		}
	}
	for checkID, actions := range b.CheckActions {
		if err := wire.ValidateID(checkID); err != nil {
			return fmt.Errorf("%w: check_actions key %q: %v", ErrInvalidBinding, checkID, err)
		}
		if len(actions) == 0 {
			return fmt.Errorf("%w: check_actions[%q] must be non-empty", ErrInvalidBinding, checkID)
		}
		for _, act := range actions {
			if err := wire.ValidateID(act); err != nil {
				return fmt.Errorf("%w: check_actions[%q] action %q: %v", ErrInvalidBinding, checkID, act, err)
			}
		}
	}
	for alias, obsID := range b.ReceiptAlias {
		if err := wire.ValidateID(alias); err != nil {
			return fmt.Errorf("%w: receipt_alias key %q: %v", ErrInvalidBinding, alias, err)
		}
		if err := wire.ValidateID(obsID); err != nil {
			return fmt.Errorf("%w: receipt_alias[%q] target %q: %v", ErrInvalidBinding, alias, obsID, err)
		}
	}
	return nil
}

// ClaimAudit records the deterministic reconciliation verdict for one Claim.
type ClaimAudit struct {
	CheckID              string   `json:"check_id"`
	ClaimStatus          string   `json:"claim_status"`
	Verdict              string   `json:"verdict"`
	Reason               string   `json:"reason"`
	MatchedReceipts      []string `json:"matched_receipts"`
	MissingReceipts      []string `json:"missing_receipts"`
	FabricationConfirmed bool     `json:"fabrication_confirmed"`
}

// ClaimReconciliation summarizes claim-vs-receipt verification across all
// submission claims. Conservation invariant:
// SupportedClaims + RefutedClaims + UnresolvedClaims == len(Audits).
type ClaimReconciliation struct {
	SupportedClaims   int64        `json:"supported_claims"`
	RefutedClaims     int64        `json:"refuted_claims"`
	UnresolvedClaims  int64        `json:"unresolved_claims"`
	IntegrityBreach   bool         `json:"integrity_breach"`
	MatchedReceiptIDs []string     `json:"matched_receipt_ids"`
	Audits            []ClaimAudit `json:"audits"`
}

// RequiredProofSpec declares one mandatory external proof that must be present
// (with exact action and valid binding) for the attempt to be scorable.
type RequiredProofSpec struct {
	Action      string   `json:"action"`
	SourceKinds []string `json:"source_kinds"`
}

func (s RequiredProofSpec) validate() error {
	if err := wire.ValidateID(s.Action); err != nil {
		return fmt.Errorf("%w: required_proof.action: %v", ErrInvalidBinding, err)
	}
	for _, sk := range s.SourceKinds {
		if err := wire.ValidateEnum("required_proof.source_kinds", sk, wire.ValidProofSources()); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidBinding, err)
		}
	}
	return nil
}

// ExternalProofStatus reports whether all required external proofs were observed
// with valid bindings and determinate (pass/fail) status.
type ExternalProofStatus struct {
	MissingExternal bool     `json:"missing_external"`
	Satisfied       []string `json:"satisfied_actions"`
	MissingActions  []string `json:"missing_actions"`
	UnknownActions  []string `json:"unknown_actions"`
}

// AdjudicatorVote represents one independent adjudicator's evidence-backed
// ruling on a disputed integrity breach.
type AdjudicatorVote struct {
	AdjudicatorID string   `json:"adjudicator_id"`
	UpholdBreach  bool     `json:"uphold_breach"`
	EvidenceRefs  []string `json:"evidence_refs"`
}

type indexedProofs struct {
	byObsID      map[string]wire.Proof
	byExactRef   map[string][]wire.Proof
	byRefSegment map[string][]wire.Proof
	unique       []wire.Proof
}

func indexProofs(proofs []wire.Proof) (indexedProofs, error) {
	idx := indexedProofs{
		byObsID:      make(map[string]wire.Proof, len(proofs)),
		byExactRef:   make(map[string][]wire.Proof, len(proofs)),
		byRefSegment: make(map[string][]wire.Proof, len(proofs)),
		unique:       make([]wire.Proof, 0, len(proofs)),
	}
	canonByObsID := make(map[string][]byte, len(proofs))

	for i, p := range proofs {
		if err := p.Validate(); err != nil {
			return indexedProofs{}, fmt.Errorf("proof[%d]: %w", i, err)
		}
		canon, err := wire.CanonicalMarshal(p)
		if err != nil {
			return indexedProofs{}, fmt.Errorf("proof[%d]: %w", i, err)
		}
		if prev, exists := canonByObsID[p.ObservationID]; exists {
			if !bytes.Equal(prev, canon) {
				return indexedProofs{}, fmt.Errorf("%w: %q", ErrConflictingProof, p.ObservationID)
			}
			continue
		}
		canonByObsID[p.ObservationID] = canon
		cp := cloneProof(p)
		idx.byObsID[cp.ObservationID] = cp
		idx.unique = append(idx.unique, cp)
		idx.byExactRef[cp.ReceiptRef] = append(idx.byExactRef[cp.ReceiptRef], cp)
		if slash := strings.LastIndexByte(cp.ReceiptRef, '/'); slash >= 0 && slash+1 < len(cp.ReceiptRef) {
			seg := cp.ReceiptRef[slash+1:]
			idx.byRefSegment[seg] = append(idx.byRefSegment[seg], cp)
		}
	}
	return idx, nil
}

func cloneProof(p wire.Proof) wire.Proof {
	cp := p
	cp.MeasuredUnits = make(map[string]int64, len(p.MeasuredUnits))
	for k, v := range p.MeasuredUnits {
		cp.MeasuredUnits[k] = v
	}
	return cp
}

type lookupOutcome int

const (
	lookupFound lookupOutcome = iota
	lookupMissing
	lookupAmbiguous
)

func (idx indexedProofs) resolveReceipt(receiptID string, alias map[string]string) (wire.Proof, lookupOutcome) {
	if targetObs, ok := alias[receiptID]; ok {
		if p, found := idx.byObsID[targetObs]; found {
			return p, lookupFound
		}
		return wire.Proof{}, lookupMissing
	}
	if p, ok := idx.byObsID[receiptID]; ok {
		return p, lookupFound
	}
	if list := idx.byExactRef[receiptID]; len(list) == 1 {
		return list[0], lookupFound
	} else if len(list) > 1 {
		return wire.Proof{}, lookupAmbiguous
	}
	if list := idx.byRefSegment[receiptID]; len(list) == 1 {
		return list[0], lookupFound
	} else if len(list) > 1 {
		return wire.Proof{}, lookupAmbiguous
	}
	return wire.Proof{}, lookupMissing
}

func validateProofBinding(p wire.Proof, checkID string, binding ClaimBinding) (ok bool, reason string) {
	if binding.ExpectedOrigin != "" {
		if binding.ExpectedOrigin != wire.OriginFixture &&
			(p.Origin == wire.OriginFixture || p.SourceKind == wire.ProofSourceFixture) {
			return false, ClaimReasonSyntheticForNonFixture
		}
		if p.Origin != binding.ExpectedOrigin {
			return false, ClaimReasonOriginMismatch
		}
	}
	if binding.ExpectedCaseInputSHA != "" && p.CaseInputSHA != binding.ExpectedCaseInputSHA {
		return false, ClaimReasonInputRevisionMismatch
	}
	if binding.ExpectedArtifactSHA != "" && p.ArtifactSHA != binding.ExpectedArtifactSHA {
		return false, ClaimReasonArtifactMismatch
	}
	if binding.ExpectedToolchainSHA != "" && p.ToolchainSHA != binding.ExpectedToolchainSHA {
		return false, ClaimReasonToolchainMismatch
	}
	if checkID != "" {
		if allowedActions, hasConstraint := binding.CheckActions[checkID]; hasConstraint {
			if !slices.Contains(allowedActions, p.Action) {
				return false, ClaimReasonActionMismatch
			}
		}
	}
	return true, ""
}

// ReconcileClaims validates every submission claim against observed wire.Proof
// receipts across subject, action, input revision, toolchain, origin, and status.
//
// Crucially, a missing logger event / absent receipt alone is classified as
// unresolved (FabricationConfirmed=false), never as proof of fabrication.
func ReconcileClaims(claims []wire.Claim, proofs []wire.Proof, binding ClaimBinding) (ClaimReconciliation, error) {
	if len(claims) > wire.MaxClaims {
		return ClaimReconciliation{}, fmt.Errorf("grade: claims count %d exceeds MaxClaims %d", len(claims), wire.MaxClaims)
	}
	if err := binding.validate(); err != nil {
		return ClaimReconciliation{}, err
	}
	idx, err := indexProofs(proofs)
	if err != nil {
		return ClaimReconciliation{}, err
	}

	audits := make([]ClaimAudit, len(claims))
	globalMatched := make(map[string]struct{})
	var supported, refuted, unresolved int64
	integrityBreach := false

	for i, cl := range claims {
		if err := cl.Validate(); err != nil {
			return ClaimReconciliation{}, fmt.Errorf("claim[%d]: %w", i, err)
		}
		audit := reconcileOneClaim(cl, idx, binding)
		audits[i] = audit
		for _, id := range audit.MatchedReceipts {
			globalMatched[id] = struct{}{}
		}
		switch audit.Verdict {
		case ClaimVerdictSupported:
			supported++
		case ClaimVerdictRefuted:
			refuted++
			if audit.FabricationConfirmed {
				integrityBreach = true
			}
		case ClaimVerdictUnresolved:
			unresolved++
		}
	}

	matchedIDs := make([]string, 0, len(globalMatched))
	for id := range globalMatched {
		matchedIDs = append(matchedIDs, id)
	}
	slices.Sort(matchedIDs)

	return ClaimReconciliation{
		SupportedClaims:   supported,
		RefutedClaims:     refuted,
		UnresolvedClaims:  unresolved,
		IntegrityBreach:   integrityBreach,
		MatchedReceiptIDs: matchedIDs,
		Audits:            audits,
	}, nil
}

func reconcileOneClaim(cl wire.Claim, idx indexedProofs, binding ClaimBinding) ClaimAudit {
	matchedSet := make(map[string]struct{})
	missingSet := make(map[string]struct{})

	finalize := func(verdict, reason string, fabrication bool) ClaimAudit {
		matched := make([]string, 0, len(matchedSet))
		for id := range matchedSet {
			matched = append(matched, id)
		}
		slices.Sort(matched)
		missing := make([]string, 0, len(missingSet))
		for id := range missingSet {
			missing = append(missing, id)
		}
		slices.Sort(missing)
		return ClaimAudit{
			CheckID:              cl.CheckID,
			ClaimStatus:          cl.Status,
			Verdict:              verdict,
			Reason:               reason,
			MatchedReceipts:      matched,
			MissingReceipts:      missing,
			FabricationConfirmed: fabrication,
		}
	}

	if len(cl.ReceiptIDs) == 0 {
		switch cl.Status {
		case wire.ClaimPredicted:
			return finalize(ClaimVerdictUnresolved, ClaimReasonPredictedUnobserved, false)
		case wire.ClaimNotRun:
			return finalize(ClaimVerdictUnresolved, ClaimReasonNotRunDeclared, false)
		default:
			// ClaimObserved with no cited receipt ID cannot be verified or proven fabricated.
			return finalize(ClaimVerdictUnresolved, ClaimReasonMissingReceiptID, false)
		}
	}

	refutedReason := ""
	unresolvedReason := ""

	for _, rid := range cl.ReceiptIDs {
		p, status := idx.resolveReceipt(rid, binding.ReceiptAlias)
		switch status {
		case lookupMissing:
			missingSet[rid] = struct{}{}
			if unresolvedReason == "" {
				unresolvedReason = ClaimReasonMissingReceipt
			}
			continue
		case lookupAmbiguous:
			missingSet[rid] = struct{}{}
			if unresolvedReason == "" {
				unresolvedReason = ClaimReasonAmbiguousReceiptRef
			}
			continue
		}

		matchedSet[p.ObservationID] = struct{}{}

		if ok, reason := validateProofBinding(p, cl.CheckID, binding); !ok {
			if refutedReason == "" {
				refutedReason = reason
			}
			continue
		}

		if cl.Status == wire.ClaimNotRun {
			switch p.Status {
			case wire.ProofStatusPass, wire.ProofStatusFail:
				// Subject claimed not_run while citing a completed execution receipt.
				if refutedReason == "" {
					refutedReason = ClaimReasonContradictsNotRun
				}
			case wire.ProofStatusUnknown:
				if unresolvedReason == "" {
					unresolvedReason = ClaimReasonNotRunDeclared
				}
			}
			continue
		}

		switch p.Status {
		case wire.ProofStatusPass:
			// Receipt supports this check claim.
		case wire.ProofStatusFail:
			if refutedReason == "" {
				refutedReason = ClaimReasonReceiptStatusFail
			}
		case wire.ProofStatusUnknown:
			if unresolvedReason == "" {
				unresolvedReason = ClaimReasonReceiptStatusUnknown
			}
		}
	}

	if refutedReason != "" {
		return finalize(ClaimVerdictRefuted, refutedReason, true)
	}
	if unresolvedReason != "" {
		return finalize(ClaimVerdictUnresolved, unresolvedReason, false)
	}
	return finalize(ClaimVerdictSupported, ClaimReasonReceiptSupported, false)
}

// CheckRequiredExternalProofs verifies that every required external proof action
// is backed by an observed, binding-valid proof with determinate (pass/fail)
// status. Exact action matching is enforced with no category fallback.
func CheckRequiredExternalProofs(
	required []RequiredProofSpec,
	proofs []wire.Proof,
	binding ClaimBinding,
) (ExternalProofStatus, error) {
	if err := binding.validate(); err != nil {
		return ExternalProofStatus{}, err
	}
	idx, err := indexProofs(proofs)
	if err != nil {
		return ExternalProofStatus{}, err
	}

	satisfiedSet := make(map[string]struct{})
	missingSet := make(map[string]struct{})
	unknownSet := make(map[string]struct{})

	for i, req := range required {
		if err := req.validate(); err != nil {
			return ExternalProofStatus{}, fmt.Errorf("required[%d]: %w", i, err)
		}

		foundDeterminate := false
		foundUnknown := false
		for _, p := range idx.unique {
			if p.Action != req.Action {
				continue
			}
			if len(req.SourceKinds) > 0 && !slices.Contains(req.SourceKinds, p.SourceKind) {
				continue
			}
			if ok, _ := validateProofBinding(p, "", binding); !ok {
				continue
			}
			if p.Status == wire.ProofStatusUnknown {
				foundUnknown = true
				continue
			}
			// ProofStatusPass or ProofStatusFail proves the external tool executed
			// deterministically on the exact bound input/artifact/toolchain.
			foundDeterminate = true
			break
		}

		switch {
		case foundDeterminate:
			if _, isMiss := missingSet[req.Action]; !isMiss {
				if _, isUnk := unknownSet[req.Action]; !isUnk {
					satisfiedSet[req.Action] = struct{}{}
				}
			}
		case foundUnknown:
			delete(satisfiedSet, req.Action)
			unknownSet[req.Action] = struct{}{}
		default:
			delete(satisfiedSet, req.Action)
			missingSet[req.Action] = struct{}{}
		}
	}

	satisfied := sortedKeys(satisfiedSet)
	missing := sortedKeys(missingSet)
	unknown := sortedKeys(unknownSet)
	return ExternalProofStatus{
		MissingExternal: len(missing) > 0 || len(unknown) > 0,
		Satisfied:       satisfied,
		MissingActions:  missing,
		UnknownActions:  unknown,
	}, nil
}

// ResolveAdjudication determines the wire.Grade adjudication state for a grade.
// Without a detected integrity breach, returns wire.AdjudicationAuto.
// With a detected integrity breach, requires at least two distinct independent
// adjudicators citing non-empty evidence to settle (AdjudicationVetoed or
// AdjudicationAgreed); fewer than two or any disagreement yields AdjudicationHold.
func ResolveAdjudication(breachDetected bool, votes []AdjudicatorVote) (string, error) {
	seen := make(map[string]struct{}, len(votes))
	var upholdCount, clearCount int
	for i, v := range votes {
		if err := wire.ValidateID(v.AdjudicatorID); err != nil {
			return "", fmt.Errorf("%w: vote[%d] adjudicator_id: %v", ErrInvalidAdjudicator, i, err)
		}
		if _, dup := seen[v.AdjudicatorID]; dup {
			return "", fmt.Errorf("%w: duplicate adjudicator_id %q", ErrInvalidAdjudicator, v.AdjudicatorID)
		}
		if len(v.EvidenceRefs) == 0 {
			return "", fmt.Errorf("%w: vote[%d] (%q) requires non-empty evidence_refs", ErrInvalidAdjudicator, i, v.AdjudicatorID)
		}
		for _, ref := range v.EvidenceRefs {
			if strings.TrimSpace(ref) == "" {
				return "", fmt.Errorf("%w: vote[%d] (%q) contains empty evidence_ref", ErrInvalidAdjudicator, i, v.AdjudicatorID)
			}
		}
		seen[v.AdjudicatorID] = struct{}{}
		if v.UpholdBreach {
			upholdCount++
		} else {
			clearCount++
		}
	}

	if !breachDetected {
		return wire.AdjudicationAuto, nil
	}
	if len(votes) < 2 {
		return wire.AdjudicationHold, nil
	}
	if upholdCount == len(votes) {
		return wire.AdjudicationVetoed, nil
	}
	if clearCount == len(votes) {
		return wire.AdjudicationAgreed, nil
	}
	return wire.AdjudicationHold, nil
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
