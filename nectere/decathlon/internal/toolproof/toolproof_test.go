package toolproof

import (
	"go/parser"
	"go/token"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func testSHA(label string) string {
	return wire.DigestBytes([]byte(label))
}

func makeValidProof(category, action, sourceKind, origin string, caseSHA, artSHA, toolSHA string) wire.Proof {
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    sourceKind,
		Origin:        origin,
		ObservationID: "obs_" + category + "_01",
		CaseInputSHA:  caseSHA,
		ArtifactSHA:   artSHA,
		ToolchainSHA:  toolSHA,
		Action:        action,
		Status:        wire.ProofStatusPass,
		MeasuredUnits: map[string]int64{"wall_ms": 42},
		TimestampNS:   1700000000000000000,
		ReceiptRef:    "receipt://" + category + "/01",
	}
}

// TestProofBinding is the D04 gate test validating independent compiler, numeric,
// and browser receipt envelopes, negative controls, absent-receipt unscored
// semantics, and zero command execution.
func TestProofBinding(t *testing.T) {
	caseSHA := testSHA("case-input-rev1")
	artSHA := testSHA("artifact-rev1")
	toolSHA := testSHA("toolchain-pin-v1")

	t.Run("positive_compiler_numeric_browser_controlled", func(t *testing.T) {
		cases := []struct {
			category string
			action   string
			source   string
		}{
			{CategoryCompiler, "fari_check", wire.ProofSourceTool},
			{CategoryNumeric, "numeric_oracle", wire.ProofSourceTool},
			{CategoryBrowser, "browser_audit", wire.ProofSourceHuman},
		}
		for _, tc := range cases {
			binding := Binding{
				Category:             tc.category,
				ExpectedCaseInputSHA: caseSHA,
				ExpectedArtifactSHA:  artSHA,
				ExpectedToolchainSHA: toolSHA,
				ExpectedOrigin:       wire.OriginControlled,
			}
			proof := makeValidProof(tc.category, tc.action, tc.source, wire.OriginControlled, caseSHA, artSHA, toolSHA)
			res := ValidateEnvelope(proof, binding)
			if res.Status != StatusValid || res.Reason != ReasonOK || res.Unscored {
				t.Fatalf("%s: expected valid, got %+v", tc.category, res)
			}
			if res.ProofStatus != wire.ProofStatusPass {
				t.Fatalf("%s: expected proof_status pass, got %q", tc.category, res.ProofStatus)
			}
			if err := wire.ValidateSHA256(res.ProofSHA); err != nil {
				t.Fatalf("%s: invalid proof_sha %q: %v", tc.category, res.ProofSHA, err)
			}
		}
	})

	t.Run("positive_fixture_origin_with_fixture_source", func(t *testing.T) {
		binding := Binding{
			Category:             CategoryCompiler,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginFixture,
		}
		proof := makeValidProof(CategoryCompiler, "go_test", wire.ProofSourceFixture, wire.OriginFixture, caseSHA, artSHA, toolSHA)
		res := ValidateEnvelope(proof, binding)
		if res.Status != StatusValid || res.Reason != ReasonOK {
			t.Fatalf("expected valid fixture proof, got %+v", res)
		}
	})

	t.Run("reject_passing_receipt_for_another_revision_or_digest", func(t *testing.T) {
		binding := Binding{
			Category:             CategoryCompiler,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
		}

		// Wrong artifact digest (passing receipt from another revision).
		otherArt := makeValidProof(CategoryCompiler, "fari_compile", wire.ProofSourceTool, wire.OriginControlled, caseSHA, testSHA("artifact-rev2"), toolSHA)
		if res := ValidateEnvelope(otherArt, binding); res.Status != StatusRejected || res.Reason != ReasonArtifactMismatch {
			t.Fatalf("expected artifact mismatch rejection, got %+v", res)
		}

		// Wrong case input digest.
		otherCase := makeValidProof(CategoryCompiler, "fari_compile", wire.ProofSourceTool, wire.OriginControlled, testSHA("case-input-rev2"), artSHA, toolSHA)
		if res := ValidateEnvelope(otherCase, binding); res.Status != StatusRejected || res.Reason != ReasonCaseInputMismatch {
			t.Fatalf("expected case_input mismatch rejection, got %+v", res)
		}

		// Wrong toolchain digest.
		otherTool := makeValidProof(CategoryCompiler, "fari_compile", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, testSHA("toolchain-pin-v2"))
		if res := ValidateEnvelope(otherTool, binding); res.Status != StatusRejected || res.Reason != ReasonToolchainMismatch {
			t.Fatalf("expected toolchain mismatch rejection, got %+v", res)
		}
	})

	t.Run("reject_subject_controlled_source", func(t *testing.T) {
		binding := Binding{
			Category:             CategoryNumeric,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
		}

		for _, badSource := range []string{"subject", "candidate", "self", "model"} {
			p := makeValidProof(CategoryNumeric, "numeric_oracle", badSource, wire.OriginControlled, caseSHA, artSHA, toolSHA)
			if res := ValidateEnvelope(p, binding); res.Status != StatusRejected || res.Reason != ReasonSubjectControlled {
				t.Fatalf("source %q: expected subject_controlled rejection, got %+v", badSource, res)
			}
		}

		pRef := makeValidProof(CategoryNumeric, "numeric_oracle", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, toolSHA)
		pRef.ReceiptRef = "subject://self-attested/1"
		if res := ValidateEnvelope(pRef, binding); res.Status != StatusRejected || res.Reason != ReasonSubjectControlled {
			t.Fatalf("subject receipt_ref: expected subject_controlled rejection, got %+v", res)
		}
	})

	t.Run("reject_missing_or_zero_toolchain_digest", func(t *testing.T) {
		binding := Binding{
			Category:             CategoryBrowser,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
		}

		for _, badTool := range []string{"", wire.ZeroSHA256, "not-a-sha"} {
			p := makeValidProof(CategoryBrowser, "browser_render", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, badTool)
			if res := ValidateEnvelope(p, binding); res.Status != StatusRejected || res.Reason != ReasonMissingToolchainDigest {
				t.Fatalf("toolchain %q: expected missing_toolchain_digest rejection, got %+v", badTool, res)
			}
		}
	})

	t.Run("reject_synthetic_proof_masquerading_as_controlled", func(t *testing.T) {
		controlledBinding := Binding{
			Category:             CategoryCompiler,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
		}

		// Fixture origin presented for controlled run.
		p1 := makeValidProof(CategoryCompiler, "go_vet", wire.ProofSourceFixture, wire.OriginFixture, caseSHA, artSHA, toolSHA)
		if res := ValidateEnvelope(p1, controlledBinding); res.Status != StatusRejected || res.Reason != ReasonSyntheticMasquerade {
			t.Fatalf("fixture proof for controlled run: expected synthetic_proof_masquerade, got %+v", res)
		}

		// Fixture source_kind claiming controlled origin.
		p2 := makeValidProof(CategoryCompiler, "go_vet", wire.ProofSourceFixture, wire.OriginControlled, caseSHA, artSHA, toolSHA)
		if res := ValidateEnvelope(p2, controlledBinding); res.Status != StatusRejected || res.Reason != ReasonSyntheticMasquerade {
			t.Fatalf("fixture source claiming controlled origin: expected synthetic_proof_masquerade, got %+v", res)
		}
	})

	t.Run("reject_disallowed_action_and_unsafe_receipt_ref", func(t *testing.T) {
		binding := Binding{
			Category:             CategoryCompiler,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
		}

		pCmd := makeValidProof(CategoryCompiler, "custom_exec", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, toolSHA)
		if res := ValidateEnvelope(pCmd, binding); res.Status != StatusRejected || res.Reason != ReasonDisallowedAction {
			t.Fatalf("disallowed action: expected rejection, got %+v", res)
		}

		pRef := makeValidProof(CategoryCompiler, "go_test", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, toolSHA)
		pRef.ReceiptRef = "receipt://compiler/01;rm"
		if res := ValidateEnvelope(pRef, binding); res.Status != StatusRejected || res.Reason != ReasonInvalidReceiptRef {
			t.Fatalf("unsafe receipt_ref: expected rejection, got %+v", res)
		}
	})

	t.Run("missing_required_browser_receipt_yields_absent_unscored", func(t *testing.T) {
		compilerBinding := Binding{
			Category:             CategoryCompiler,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
		}
		browserBinding := Binding{
			Category:             CategoryBrowser,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
		}

		compilerProof := makeValidProof(CategoryCompiler, "fari_check", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, toolSHA)
		setRes := ValidateRequired(
			[]wire.Proof{compilerProof},
			[]Requirement{
				{Binding: compilerBinding, Required: true},
				{Binding: browserBinding, Required: true},
			},
		)

		if !setRes.HasAbsentRequired || !setRes.Unscored || setRes.GradeOutcome != wire.GradeUnscored {
			t.Fatalf("expected absent required browser receipt to yield unscored, got %+v", setRes)
		}
		if setRes.HasRejected {
			t.Fatalf("absent receipt must not be marked rejected, got %+v", setRes)
		}
		if len(setRes.ValidProofs) != 1 {
			t.Fatalf("expected 1 valid compiler proof, got %d", len(setRes.ValidProofs))
		}
		var foundAbsent bool
		for _, r := range setRes.Results {
			if r.Category == CategoryBrowser {
				foundAbsent = true
				if r.Status != StatusAbsent || !r.Unscored || r.GradeOutcome != wire.GradeUnscored || r.Reason != ReasonAbsentRequired {
					t.Fatalf("unexpected browser result: %+v", r)
				}
			}
		}
		if !foundAbsent {
			t.Fatalf("missing browser result in %+v", setRes.Results)
		}
	})

	t.Run("require_browser_audit_only_supply_browser_snapshot_only", func(t *testing.T) {
		auditBinding := Binding{
			Category:             CategoryBrowser,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
			AllowedActions:       []string{"browser_audit"},
		}
		snapshotProof := makeValidProof(CategoryBrowser, "browser_snapshot", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, toolSHA)

		setRes := ValidateRequired(
			[]wire.Proof{snapshotProof},
			[]Requirement{{Binding: auditBinding, Required: true}},
		)
		if !setRes.HasAbsentRequired || !setRes.Unscored || setRes.GradeOutcome != wire.GradeUnscored {
			t.Fatalf("expected missing browser_audit to yield absent/unscored, got %+v", setRes)
		}
		if setRes.HasRejected {
			t.Fatalf("unmatched browser_snapshot must not be falsely rejected against browser_audit requirement, got %+v", setRes)
		}
		if len(setRes.ValidProofs) != 0 {
			t.Fatalf("expected 0 valid proofs for audit requirement, got %d", len(setRes.ValidProofs))
		}
		if len(setRes.Results) != 1 || setRes.Results[0].Status != StatusAbsent || setRes.Results[0].Reason != ReasonAbsentRequired {
			t.Fatalf("expected single absent result, got %+v", setRes.Results)
		}
	})

	t.Run("require_both_browser_actions_separately_and_supply_both", func(t *testing.T) {
		auditBinding := Binding{
			Category:             CategoryBrowser,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
			AllowedActions:       []string{"browser_audit"},
		}
		snapshotBinding := Binding{
			Category:             CategoryBrowser,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
			AllowedActions:       []string{"browser_snapshot"},
		}
		auditProof := makeValidProof(CategoryBrowser, "browser_audit", wire.ProofSourceHuman, wire.OriginControlled, caseSHA, artSHA, toolSHA)
		snapshotProof := makeValidProof(CategoryBrowser, "browser_snapshot", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, toolSHA)

		setRes := ValidateRequired(
			[]wire.Proof{auditProof, snapshotProof},
			[]Requirement{
				{Binding: auditBinding, Required: true},
				{Binding: snapshotBinding, Required: true},
			},
		)
		if setRes.HasRejected || setRes.HasAbsentRequired || setRes.Unscored || setRes.GradeOutcome != "" {
			t.Fatalf("expected both browser requirements satisfied without rejection or absent, got %+v", setRes)
		}
		if len(setRes.ValidProofs) != 2 {
			t.Fatalf("expected 2 valid proofs, got %d", len(setRes.ValidProofs))
		}
		if len(setRes.Results) != 2 {
			t.Fatalf("expected 2 results (one per requirement), got %d: %+v", len(setRes.Results), setRes.Results)
		}
		for i, res := range setRes.Results {
			if res.Status != StatusValid || res.Reason != ReasonOK {
				t.Fatalf("result[%d] expected valid, got %+v", i, res)
			}
		}
	})

	t.Run("rejected_required_receipt_still_marks_unfulfilled_absent_unless_valid_exists", func(t *testing.T) {
		auditBinding := Binding{
			Category:             CategoryBrowser,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
			AllowedActions:       []string{"browser_audit"},
		}
		staleAudit := makeValidProof(CategoryBrowser, "browser_audit", wire.ProofSourceHuman, wire.OriginControlled, caseSHA, testSHA("artifact-rev2"), toolSHA)

		setRes := ValidateRequired(
			[]wire.Proof{staleAudit},
			[]Requirement{{Binding: auditBinding, Required: true}},
		)
		if !setRes.HasRejected || !setRes.HasAbsentRequired || !setRes.Unscored || setRes.GradeOutcome != wire.GradeUnscored {
			t.Fatalf("expected rejected required receipt with no valid match to stay unfulfilled/unscored, got %+v", setRes)
		}
		if len(setRes.ValidProofs) != 0 {
			t.Fatalf("expected 0 valid proofs, got %d", len(setRes.ValidProofs))
		}

		// When a valid proof also exists alongside the rejected one, the requirement is fulfilled.
		validAudit := makeValidProof(CategoryBrowser, "browser_audit", wire.ProofSourceHuman, wire.OriginControlled, caseSHA, artSHA, toolSHA)
		fulfilledRes := ValidateRequired(
			[]wire.Proof{staleAudit, validAudit},
			[]Requirement{{Binding: auditBinding, Required: true}},
		)
		if !fulfilledRes.HasRejected || fulfilledRes.HasAbsentRequired || fulfilledRes.Unscored {
			t.Fatalf("expected valid proof to fulfill requirement while preserving HasRejected, got %+v", fulfilledRes)
		}
		if len(fulfilledRes.ValidProofs) != 1 {
			t.Fatalf("expected 1 valid proof, got %d", len(fulfilledRes.ValidProofs))
		}
	})

	t.Run("strict_json_envelope_validation", func(t *testing.T) {
		binding := Binding{
			Category:             CategoryNumeric,
			ExpectedCaseInputSHA: caseSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: toolSHA,
			ExpectedOrigin:       wire.OriginControlled,
		}
		proof := makeValidProof(CategoryNumeric, "numeric_check", wire.ProofSourceTool, wire.OriginControlled, caseSHA, artSHA, toolSHA)
		raw, err := wire.CanonicalMarshal(proof)
		if err != nil {
			t.Fatalf("CanonicalMarshal: %v", err)
		}
		res := ValidateEnvelopeJSON(raw, binding)
		if res.Status != StatusValid || res.Reason != ReasonOK {
			t.Fatalf("ValidateEnvelopeJSON valid: got %+v", res)
		}

		dupKey := []byte(`{"kind":"decathlon/proof/v1","kind":"decathlon/proof/v1"}`)
		if res := ValidateEnvelopeJSON(dupKey, binding); res.Status != StatusRejected || res.Reason != ReasonInvalidEnvelope {
			t.Fatalf("ValidateEnvelopeJSON dup key: expected invalid_envelope, got %+v", res)
		}
	})

	t.Run("no_os_exec_import", func(t *testing.T) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "toolproof.go", nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse toolproof.go: %v", err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"os/exec"` {
				t.Fatalf("toolproof.go must never import os/exec")
			}
		}
	})
}
