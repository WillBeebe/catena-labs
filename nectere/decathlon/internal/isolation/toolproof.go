package isolation

import (
	"errors"
	"fmt"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Contract identifiers and closed origin vocabulary for attested toolproofs.
const (
	SchemaAttestedToolProofV1 = "decathlon/attested-toolproof/v1"

	OriginFixture         = "fixture"
	OriginAttestedSandbox = "attested_sandbox"
)

// AttestedToolProof binds a tool execution proof envelope to a verified
// host-captured isolation Receipt without claiming live execution occurred.
type AttestedToolProof struct {
	Schema              string `json:"schema"`
	Origin              string `json:"origin"`
	ProducerID          string `json:"producer_id"`
	ToolName            string `json:"tool_name"`
	CaseInputSHA256     string `json:"case_input_sha256"`
	OutputSHA256        string `json:"output_sha256"`
	ExitCode            int64  `json:"exit_code"`
	ReceiptStdoutSHA256 string `json:"receipt_stdout_sha256"`
	CommandSHA256       string `json:"command_sha256"`
	SelfAsserted        bool   `json:"self_asserted"`
	AttestationKind     string `json:"attestation_kind"`
}

// ToolProofRequirements configures origin enforcement for VerifyAttestedToolProof.
type ToolProofRequirements struct {
	RejectFixtureOrigin bool
}

// VerifyAttestedToolProof checks that proof is well-formed, non-self-asserted,
// originates from a permitted closed-vocabulary origin, and matches the given
// verified isolation Receipt.
func VerifyAttestedToolProof(receipt *Receipt, proof AttestedToolProof, req ToolProofRequirements) error {
	if err := VerifyReceipt(receipt, VerifyRequirements{}); err != nil {
		return fmt.Errorf("isolation: toolproof receipt invalid: %w", err)
	}
	if proof.Schema != SchemaAttestedToolProofV1 {
		return fmt.Errorf("isolation: invalid toolproof schema %q (want %q)", proof.Schema, SchemaAttestedToolProofV1)
	}
	if proof.SelfAsserted {
		return errors.New("isolation: toolproof self_asserted must be false")
	}
	if strings.TrimSpace(proof.ProducerID) == "" {
		return errors.New("isolation: toolproof producer_id must not be empty")
	}
	if strings.TrimSpace(proof.ToolName) == "" {
		return errors.New("isolation: toolproof tool_name must not be empty")
	}
	switch proof.Origin {
	case OriginAttestedSandbox:
	case OriginFixture:
		if req.RejectFixtureOrigin {
			return errors.New("isolation: toolproof origin \"fixture\" rejected")
		}
	default:
		return fmt.Errorf("isolation: unknown toolproof origin %q", proof.Origin)
	}

	shaFields := []struct {
		name string
		val  string
	}{
		{"case_input_sha256", proof.CaseInputSHA256},
		{"output_sha256", proof.OutputSHA256},
		{"receipt_stdout_sha256", proof.ReceiptStdoutSHA256},
		{"command_sha256", proof.CommandSHA256},
	}
	for _, f := range shaFields {
		if err := wire.ValidateSHA256(f.val); err != nil {
			return fmt.Errorf("isolation: toolproof %s: %w", f.name, err)
		}
	}
	if proof.ReceiptStdoutSHA256 != receipt.StdoutSHA256 {
		return fmt.Errorf("isolation: toolproof receipt_stdout_sha256 mismatch: got %s, want %s", proof.ReceiptStdoutSHA256, receipt.StdoutSHA256)
	}
	if proof.CommandSHA256 != receipt.CommandSHA256 {
		return fmt.Errorf("isolation: toolproof command_sha256 mismatch: got %s, want %s", proof.CommandSHA256, receipt.CommandSHA256)
	}
	if proof.ExitCode != receipt.ExitCode {
		return fmt.Errorf("isolation: toolproof exit_code mismatch: got %d, want %d", proof.ExitCode, receipt.ExitCode)
	}
	return nil
}
