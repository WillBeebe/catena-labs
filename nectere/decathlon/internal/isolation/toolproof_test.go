package isolation

import (
	"strings"
	"testing"
)

func validProofForReceipt(r *Receipt, origin string) AttestedToolProof {
	return AttestedToolProof{
		Schema:              SchemaAttestedToolProofV1,
		Origin:              origin,
		ProducerID:          "producer-compiler-1",
		ToolName:            "faric-check",
		CaseInputSHA256:     shaHex("case-input"),
		OutputSHA256:        shaHex("tool-output"),
		ExitCode:            r.ExitCode,
		ReceiptStdoutSHA256: r.StdoutSHA256,
		CommandSHA256:       r.CommandSHA256,
		SelfAsserted:        false,
		AttestationKind:     "systemd_bwrap_receipt",
	}
}

func TestVerifyAttestedToolProof(t *testing.T) {
	receipt, err := ParseAndVerifyReceipt(mustMarshalMap(t, validReceiptMap()), VerifyRequirements{})
	if err != nil {
		t.Fatalf("ParseAndVerifyReceipt: %v", err)
	}

	// Positive cases.
	attested := validProofForReceipt(receipt, OriginAttestedSandbox)
	if err := VerifyAttestedToolProof(receipt, attested, ToolProofRequirements{RejectFixtureOrigin: true}); err != nil {
		t.Fatalf("attested_sandbox should pass with RejectFixtureOrigin=true: %v", err)
	}
	if err := VerifyAttestedToolProof(receipt, attested, ToolProofRequirements{RejectFixtureOrigin: false}); err != nil {
		t.Fatalf("attested_sandbox should pass with RejectFixtureOrigin=false: %v", err)
	}

	fixture := validProofForReceipt(receipt, OriginFixture)
	if err := VerifyAttestedToolProof(receipt, fixture, ToolProofRequirements{RejectFixtureOrigin: false}); err != nil {
		t.Fatalf("fixture should pass with RejectFixtureOrigin=false: %v", err)
	}

	// Negative cases.
	t.Run("fixture_rejected_when_required", func(t *testing.T) {
		if err := VerifyAttestedToolProof(receipt, fixture, ToolProofRequirements{RejectFixtureOrigin: true}); err == nil {
			t.Fatalf("expected error rejecting fixture origin")
		}
	})
	t.Run("nil_receipt", func(t *testing.T) {
		if err := VerifyAttestedToolProof(nil, attested, ToolProofRequirements{}); err == nil {
			t.Fatalf("expected error for nil receipt")
		}
	})
	t.Run("tampered_unverified_receipt", func(t *testing.T) {
		bad := *receipt
		bad.SelfAsserted = true
		if err := VerifyAttestedToolProof(&bad, attested, ToolProofRequirements{}); err == nil {
			t.Fatalf("expected error for unverified/tampered receipt")
		}
	})

	cases := []struct {
		name   string
		mutate func(*AttestedToolProof)
		req    ToolProofRequirements
	}{
		{"wrong_schema", func(p *AttestedToolProof) { p.Schema = "decathlon/other/v1" }, ToolProofRequirements{}},
		{"self_asserted", func(p *AttestedToolProof) { p.SelfAsserted = true }, ToolProofRequirements{}},
		{"empty_producer_id", func(p *AttestedToolProof) { p.ProducerID = " " }, ToolProofRequirements{}},
		{"empty_tool_name", func(p *AttestedToolProof) { p.ToolName = "" }, ToolProofRequirements{}},
		{"unknown_origin_strict", func(p *AttestedToolProof) { p.Origin = "live" }, ToolProofRequirements{RejectFixtureOrigin: true}},
		{"unknown_origin_permissive", func(p *AttestedToolProof) { p.Origin = "unknown" }, ToolProofRequirements{RejectFixtureOrigin: false}},
		{"empty_origin", func(p *AttestedToolProof) { p.Origin = "" }, ToolProofRequirements{RejectFixtureOrigin: false}},
		{"bad_case_input_sha", func(p *AttestedToolProof) { p.CaseInputSHA256 = "xyz" }, ToolProofRequirements{}},
		{"bad_output_sha", func(p *AttestedToolProof) { p.OutputSHA256 = strings.ToUpper(p.OutputSHA256) }, ToolProofRequirements{}},
		{"bad_receipt_stdout_sha", func(p *AttestedToolProof) { p.ReceiptStdoutSHA256 = "00" }, ToolProofRequirements{}},
		{"bad_command_sha", func(p *AttestedToolProof) { p.CommandSHA256 = "00" }, ToolProofRequirements{}},
		{"stdout_mismatch", func(p *AttestedToolProof) { p.ReceiptStdoutSHA256 = shaHex("other-stdout") }, ToolProofRequirements{}},
		{"command_mismatch", func(p *AttestedToolProof) { p.CommandSHA256 = shaHex("other-cmd") }, ToolProofRequirements{}},
		{"exit_code_mismatch", func(p *AttestedToolProof) { p.ExitCode = 7 }, ToolProofRequirements{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := validProofForReceipt(receipt, OriginAttestedSandbox)
			tc.mutate(&p)
			if err := VerifyAttestedToolProof(receipt, p, tc.req); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
