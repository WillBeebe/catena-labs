// Package toolproof validates pinned independent compiler, numeric, and browser
// receipt envelopes (wire.Proof) bound to case input, submitted artifact,
// toolchain/environment digests, and execution origin.
//
// This package is pure Go stdlib + internal/wire: it never executes
// subject-selected commands or arbitrary binaries, never accesses the network,
// and contains no init() functions.
package toolproof

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Closed vocabulary: supported independent receipt categories.
const (
	CategoryCompiler = "compiler"
	CategoryNumeric  = "numeric"
	CategoryBrowser  = "browser"
)

// Closed vocabulary: envelope validation statuses.
const (
	StatusValid    = "valid"
	StatusRejected = "rejected"
	StatusAbsent   = "absent"
)

// Closed vocabulary: stable reason codes for validation outcomes.
const (
	ReasonOK                     = "ok"
	ReasonAbsentRequired         = "absent_required_receipt"
	ReasonInvalidBinding         = "invalid_binding"
	ReasonInvalidEnvelope        = "invalid_envelope"
	ReasonSubjectControlled      = "subject_controlled_source"
	ReasonMissingToolchainDigest = "missing_toolchain_digest"
	ReasonCaseInputMismatch      = "case_input_digest_mismatch"
	ReasonArtifactMismatch       = "artifact_digest_mismatch"
	ReasonToolchainMismatch      = "toolchain_digest_mismatch"
	ReasonSyntheticMasquerade    = "synthetic_proof_masquerade"
	ReasonOriginMismatch         = "origin_mismatch"
	ReasonDisallowedAction       = "disallowed_action"
	ReasonInvalidReceiptRef      = "invalid_receipt_ref"
)

const maxReceiptRefLen = 256

// ValidCategories returns all supported receipt categories in canonical order.
func ValidCategories() []string {
	return []string{CategoryCompiler, CategoryNumeric, CategoryBrowser}
}

// AllowedActions returns the pinned, closed allowlist of action tokens for a category.
func AllowedActions(category string) []string {
	switch category {
	case CategoryCompiler:
		return []string{"fari_check", "fari_compile", "go_test", "go_vet", "compiler_check"}
	case CategoryNumeric:
		return []string{"numeric_oracle", "numeric_check", "reference_eval"}
	case CategoryBrowser:
		return []string{"browser_render", "browser_audit", "browser_snapshot", "browser_check"}
	default:
		return nil
	}
}

// CategoryForAction maps a pinned action token back to its receipt category.
func CategoryForAction(action string) (string, bool) {
	for _, cat := range ValidCategories() {
		if slices.Contains(AllowedActions(cat), action) {
			return cat, true
		}
	}
	return "", false
}

// Binding defines the expected cryptographic and origin invariants for a receipt envelope.
type Binding struct {
	Category             string   `json:"category"`
	ExpectedCaseInputSHA string   `json:"expected_case_input_sha"`
	ExpectedArtifactSHA  string   `json:"expected_artifact_sha"`
	ExpectedToolchainSHA string   `json:"expected_toolchain_sha"`
	ExpectedOrigin       string   `json:"expected_origin"`
	AllowedActions       []string `json:"allowed_actions"`
}

// Validate checks that the Binding itself is well-formed and non-zero.
func (b Binding) Validate() error {
	if err := wire.ValidateEnum("binding.category", b.Category, ValidCategories()); err != nil {
		return err
	}
	for name, sha := range map[string]string{
		"expected_case_input_sha": b.ExpectedCaseInputSHA,
		"expected_artifact_sha":   b.ExpectedArtifactSHA,
		"expected_toolchain_sha":  b.ExpectedToolchainSHA,
	} {
		if err := validateNonZeroSHA256(sha); err != nil {
			return fmt.Errorf("binding.%s: %w", name, err)
		}
	}
	if err := wire.ValidateEnum("binding.expected_origin", b.ExpectedOrigin, wire.ValidOrigins()); err != nil {
		return err
	}
	categoryActions := AllowedActions(b.Category)
	for _, act := range b.AllowedActions {
		if !slices.Contains(categoryActions, act) {
			return fmt.Errorf("binding.allowed_actions: action %q not pinned for category %q", act, b.Category)
		}
	}
	return nil
}

func (b Binding) effectiveActions() []string {
	if len(b.AllowedActions) > 0 {
		return b.AllowedActions
	}
	return AllowedActions(b.Category)
}

// Result records the deterministic outcome of validating a single receipt envelope.
type Result struct {
	Category      string `json:"category"`
	Status        string `json:"status"`
	Unscored      bool   `json:"unscored"`
	GradeOutcome  string `json:"grade_outcome"`
	Reason        string `json:"reason"`
	Detail        string `json:"detail"`
	ObservationID string `json:"observation_id"`
	ProofStatus   string `json:"proof_status"`
	ProofSHA      string `json:"proof_sha"`
}

// Requirement declares a single expected receipt binding for a case/attempt.
type Requirement struct {
	Binding  Binding `json:"binding"`
	Required bool    `json:"required"`
}

// SetResult summarizes validation across a set of required/optional receipts.
type SetResult struct {
	Results           []Result     `json:"results"`
	ValidProofs       []wire.Proof `json:"valid_proofs"`
	HasRejected       bool         `json:"has_rejected"`
	HasAbsentRequired bool         `json:"has_absent_required"`
	Unscored          bool         `json:"unscored"`
	GradeOutcome      string       `json:"grade_outcome"`
}

// ValidateEnvelope validates a wire.Proof receipt against a pinned Binding.
func ValidateEnvelope(proof wire.Proof, binding Binding) Result {
	if err := binding.Validate(); err != nil {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonInvalidBinding,
			Detail:        err.Error(),
			ObservationID: proof.ObservationID,
		}
	}

	// 1. Reject subject-controlled sources before generic enum checks.
	if reason, detail := checkSubjectControlled(proof); reason != "" {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        reason,
			Detail:        detail,
			ObservationID: proof.ObservationID,
		}
	}

	// 2. Reject missing, malformed, or all-zero toolchain digest explicitly.
	if err := validateNonZeroSHA256(proof.ToolchainSHA); err != nil {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonMissingToolchainDigest,
			Detail:        fmt.Sprintf("proof.toolchain_sha: %v", err),
			ObservationID: proof.ObservationID,
		}
	}

	// 3. Reject synthetic proof masquerading as controlled/real.
	if proof.SourceKind == wire.ProofSourceFixture && proof.Origin != wire.OriginFixture {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonSyntheticMasquerade,
			Detail:        fmt.Sprintf("fixture source_kind cannot carry non-fixture origin %q", proof.Origin),
			ObservationID: proof.ObservationID,
		}
	}
	if binding.ExpectedOrigin != wire.OriginFixture &&
		(proof.Origin == wire.OriginFixture || proof.SourceKind == wire.ProofSourceFixture) {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonSyntheticMasquerade,
			Detail:        fmt.Sprintf("synthetic fixture proof (source_kind=%q, origin=%q) cannot attest %q run", proof.SourceKind, proof.Origin, binding.ExpectedOrigin),
			ObservationID: proof.ObservationID,
		}
	}

	// 4. Validate core wire.Proof schema invariants.
	if err := proof.Validate(); err != nil {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonInvalidEnvelope,
			Detail:        err.Error(),
			ObservationID: proof.ObservationID,
		}
	}

	// 5. Enforce origin match.
	if proof.Origin != binding.ExpectedOrigin {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonOriginMismatch,
			Detail:        fmt.Sprintf("proof.origin %q != expected %q", proof.Origin, binding.ExpectedOrigin),
			ObservationID: proof.ObservationID,
		}
	}

	// 6. Enforce cryptographic bindings (case input, submitted artifact, toolchain).
	if proof.CaseInputSHA != binding.ExpectedCaseInputSHA {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonCaseInputMismatch,
			Detail:        fmt.Sprintf("proof.case_input_sha %q != expected %q", proof.CaseInputSHA, binding.ExpectedCaseInputSHA),
			ObservationID: proof.ObservationID,
		}
	}
	if proof.ArtifactSHA != binding.ExpectedArtifactSHA {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonArtifactMismatch,
			Detail:        fmt.Sprintf("proof.artifact_sha %q != expected %q", proof.ArtifactSHA, binding.ExpectedArtifactSHA),
			ObservationID: proof.ObservationID,
		}
	}
	if proof.ToolchainSHA != binding.ExpectedToolchainSHA {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonToolchainMismatch,
			Detail:        fmt.Sprintf("proof.toolchain_sha %q != expected %q", proof.ToolchainSHA, binding.ExpectedToolchainSHA),
			ObservationID: proof.ObservationID,
		}
	}

	// 7. Enforce pinned action allowlist (zero arbitrary/subject-selected commands).
	allowed := binding.effectiveActions()
	if !slices.Contains(allowed, proof.Action) {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonDisallowedAction,
			Detail:        fmt.Sprintf("proof.action %q is not in pinned %s actions [%s]", proof.Action, binding.Category, strings.Join(allowed, ", ")),
			ObservationID: proof.ObservationID,
		}
	}

	// 8. Enforce safe receipt reference (no shell metacharacters, whitespace, or path traversal).
	if err := validateReceiptRef(proof.ReceiptRef); err != nil {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonInvalidReceiptRef,
			Detail:        err.Error(),
			ObservationID: proof.ObservationID,
		}
	}

	sha, err := wire.CanonicalSHA256(proof)
	if err != nil {
		return Result{
			Category:      binding.Category,
			Status:        StatusRejected,
			Reason:        ReasonInvalidEnvelope,
			Detail:        fmt.Sprintf("canonical digest: %v", err),
			ObservationID: proof.ObservationID,
		}
	}

	return Result{
		Category:      binding.Category,
		Status:        StatusValid,
		Unscored:      false,
		Reason:        ReasonOK,
		ObservationID: proof.ObservationID,
		ProofStatus:   proof.Status,
		ProofSHA:      sha,
	}
}

// ValidateEnvelopeJSON strictly decodes raw JSON bytes into a wire.Proof and
// validates it against binding.
func ValidateEnvelopeJSON(raw []byte, binding Binding) Result {
	var proof wire.Proof
	if err := wire.DecodeStrictValue(raw, &proof); err != nil {
		return Result{
			Category: binding.Category,
			Status:   StatusRejected,
			Reason:   ReasonInvalidEnvelope,
			Detail:   err.Error(),
		}
	}
	return ValidateEnvelope(proof, binding)
}

// ValidateRequired validates a slice of proofs against a list of Requirements.
// Matching is performed strictly against each requirement's effective pinned
// actions (never by broad category fallback), and valid fulfillment is tracked
// per requirement separately from rejected envelopes. Missing or unfulfilled
// required receipts (such as an absent browser or external receipt) yield
// explicit StatusAbsent + Unscored=true + GradeOutcome=wire.GradeUnscored,
// never silently passing or failing as a wrong answer.
func ValidateRequired(proofs []wire.Proof, reqs []Requirement) SetResult {
	out := SetResult{
		Results:     make([]Result, 0, len(reqs)),
		ValidProofs: make([]wire.Proof, 0, len(proofs)),
	}
	seenValidProofSHAs := make(map[string]struct{}, len(proofs))

	for _, req := range reqs {
		if err := req.Binding.Validate(); err != nil {
			out.HasRejected = true
			out.Results = append(out.Results, Result{
				Category: req.Binding.Category,
				Status:   StatusRejected,
				Reason:   ReasonInvalidBinding,
				Detail:   err.Error(),
			})
			if req.Required {
				out.HasAbsentRequired = true
				out.Unscored = true
				out.GradeOutcome = wire.GradeUnscored
			}
			continue
		}

		fulfilled := false
		for _, p := range proofs {
			if !matchesEffectiveAction(p, req.Binding) {
				continue
			}
			res := ValidateEnvelope(p, req.Binding)
			out.Results = append(out.Results, res)
			if res.Status == StatusValid {
				fulfilled = true
				if _, seen := seenValidProofSHAs[res.ProofSHA]; !seen {
					seenValidProofSHAs[res.ProofSHA] = struct{}{}
					out.ValidProofs = append(out.ValidProofs, p)
				}
			} else {
				out.HasRejected = true
			}
		}
		if !fulfilled && req.Required {
			out.HasAbsentRequired = true
			out.Unscored = true
			out.GradeOutcome = wire.GradeUnscored
			out.Results = append(out.Results, Result{
				Category:     req.Binding.Category,
				Status:       StatusAbsent,
				Unscored:     true,
				GradeOutcome: wire.GradeUnscored,
				Reason:       ReasonAbsentRequired,
				Detail:       fmt.Sprintf("required %s receipt is absent; slot must remain unscored", req.Binding.Category),
			})
		}
	}

	return out
}

func matchesEffectiveAction(p wire.Proof, b Binding) bool {
	return slices.Contains(b.effectiveActions(), p.Action)
}

func validateNonZeroSHA256(s string) error {
	if err := wire.ValidateSHA256(s); err != nil {
		return err
	}
	if s == wire.ZeroSHA256 {
		return fmt.Errorf("digest must not be all-zero genesis hash")
	}
	return nil
}

func checkSubjectControlled(p wire.Proof) (string, string) {
	src := strings.ToLower(strings.TrimSpace(p.SourceKind))
	switch src {
	case "subject", "candidate", "self", "model", "agent", "submission":
		return ReasonSubjectControlled, fmt.Sprintf("proof.source_kind %q is subject-controlled", p.SourceKind)
	}
	ref := strings.ToLower(strings.TrimSpace(p.ReceiptRef))
	for _, prefix := range []string{"subject:", "subject/", "candidate:", "candidate/", "self:", "self/", "submission:", "submission/"} {
		if strings.HasPrefix(ref, prefix) {
			return ReasonSubjectControlled, fmt.Sprintf("proof.receipt_ref %q indicates subject-controlled origin", p.ReceiptRef)
		}
	}
	return "", ""
}

func validateReceiptRef(ref string) error {
	if ref == "" {
		return fmt.Errorf("receipt_ref must not be empty")
	}
	if len(ref) > maxReceiptRefLen {
		return fmt.Errorf("receipt_ref length %d exceeds max %d", len(ref), maxReceiptRefLen)
	}
	if strings.Contains(ref, "..") {
		return fmt.Errorf("receipt_ref %q must not contain path traversal", ref)
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c <= 0x20 || c >= 0x7f {
			return fmt.Errorf("receipt_ref contains forbidden whitespace or control byte 0x%02x", c)
		}
		switch c {
		case ';', '|', '&', '$', '`', '<', '>', '\'', '"', '\\':
			return fmt.Errorf("receipt_ref contains forbidden shell metacharacter %q", c)
		}
	}
	return nil
}
