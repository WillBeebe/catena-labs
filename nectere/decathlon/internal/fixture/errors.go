// Package fixture implements author-pack validation, candidate/grader/join
// root separation, family-split lineage enforcement, bounds checks, and
// candidate packet leakage/canary detection for the Catena Model Decathlon.
//
// This package imports only the Go standard library and internal/wire; it has
// no init() functions, no provider mapping, and no grading logic.
package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Owner-only filesystem permissions enforced across all isolated roots.
const (
	DirMode  fs.FileMode = 0o700
	FileMode fs.FileMode = 0o600
)

// Sentinel errors returned by fixture validation and isolation checks.
var (
	ErrDigestMismatch      = errors.New("fixture: sha256 digest mismatch")
	ErrFamilySplitConflict = errors.New("fixture: family reused in a different split")
	ErrDuplicateBinding    = errors.New("fixture: duplicate binding")
	ErrInvalidBinding      = errors.New("fixture: invalid binding")
	ErrBoundsExceeded      = errors.New("fixture: size or count bound exceeded")
	ErrPackTooLarge        = errors.New("fixture: total pack size exceeds MaxPackBytes")
	ErrAssetTooLarge       = errors.New("fixture: asset exceeds MaxExternalAssetBytes")
	ErrAssetMismatch       = errors.New("fixture: asset metadata mismatch")
	ErrAssetMissing        = errors.New("fixture: required external asset bytes missing")
	ErrCanaryLeak          = errors.New("fixture: exposed answer canary in candidate packet")
	ErrPacketLeak          = errors.New("fixture: forbidden private metadata in candidate packet")
	ErrSymlinkPath         = errors.New("fixture: symlink path forbidden")
	ErrExternalPath        = errors.New("fixture: external or absolute path forbidden")
	ErrPathTraversal       = errors.New("fixture: path traversal forbidden")
	ErrInvalidPermissions  = errors.New("fixture: directory or file permissions violate 0700/0600")
	ErrRootOverlap         = errors.New("fixture: candidate, grader, and join roots must be strictly disjoint")
	ErrCrossSplitLeak      = errors.New("fixture: cross-split or cross-family content leakage")
)

// BindingKey uniquely identifies one materialized evaluation binding (condition or sibling)
// derived from an author pack without string concatenation.
type BindingKey struct {
	CaseID    string `json:"case_id"`
	FamilyID  string `json:"family_id"`
	VariantID string `json:"variant_id"`
	Condition string `json:"condition"`
	PacketSHA string `json:"packet_sha"`
	IsSibling bool   `json:"is_sibling"`
}

// Validate verifies all fields of a BindingKey against frozen wire vocabularies.
func (k BindingKey) Validate() error {
	if err := wire.ValidateID(k.CaseID); err != nil {
		return fmt.Errorf("%w: binding_key.case_id: %v", ErrInvalidBinding, err)
	}
	if err := wire.ValidateID(k.FamilyID); err != nil {
		return fmt.Errorf("%w: binding_key.family_id: %v", ErrInvalidBinding, err)
	}
	if err := wire.ValidateID(k.VariantID); err != nil {
		return fmt.Errorf("%w: binding_key.variant_id: %v", ErrInvalidBinding, err)
	}
	if err := wire.ValidateEnum("binding_key.condition", k.Condition, wire.ValidConditions()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBinding, err)
	}
	if err := wire.ValidateSHA256(k.PacketSHA); err != nil {
		return fmt.Errorf("%w: binding_key.packet_sha: %v", ErrInvalidBinding, err)
	}
	return nil
}

// DeriveBindingID computes the canonical SHA-256 hex digest of a BindingKey.
func DeriveBindingID(key BindingKey) (string, error) {
	if err := key.Validate(); err != nil {
		return "", err
	}
	return wire.CanonicalSHA256(key)
}

// Binding is a validated, materialized condition or sibling binding produced from a wire.Pack.
type Binding struct {
	BindingID         string `json:"binding_id"`
	CaseID            string `json:"case_id"`
	FamilyID          string `json:"family_id"`
	Split             string `json:"split"`
	VariantID         string `json:"variant_id"`
	Condition         string `json:"condition"`
	IsSibling         bool   `json:"is_sibling"`
	ChangedAssumption string `json:"changed_assumption"`
	Invariant         bool   `json:"invariant"`
	ItemKey           string `json:"item_key"`
	PacketSHA         string `json:"packet_sha"`
	OracleSHA         string `json:"oracle_sha"`
	PacketHandle      string `json:"packet_handle"`
	OracleHandle      string `json:"oracle_handle"`
	RubricSHA         string `json:"rubric_sha"`
	GeneratorSHA      string `json:"generator_sha"`
	ToolchainSHA      string `json:"toolchain_sha"`
	LimitID           string `json:"limit_id"`
	AnswerKind        string `json:"answer_kind"`
}

// OpaqueItemKey deterministically derives an opaque wire-valid candidate item key
// ("item_<24-hex>") from a domain-separated SHA-256 hash so no authoring ID is exposed.
func OpaqueItemKey(seed uint64, familyID, variantID, condition string) (string, error) {
	if err := wire.ValidateID(familyID); err != nil {
		return "", fmt.Errorf("opaque item key family_id: %w", err)
	}
	if err := wire.ValidateID(variantID); err != nil {
		return "", fmt.Errorf("opaque item key variant_id: %w", err)
	}
	if err := wire.ValidateEnum("condition", condition, wire.ValidConditions()); err != nil {
		return "", fmt.Errorf("opaque item key: %w", err)
	}
	le := wire.EncodeSeedLE(seed)
	h := sha256.New()
	h.Write([]byte("decathlon/opaque_item_key/v1"))
	h.Write([]byte{0})
	h.Write(le[:])
	h.Write([]byte{0})
	h.Write([]byte(familyID))
	h.Write([]byte{0})
	h.Write([]byte(variantID))
	h.Write([]byte{0})
	h.Write([]byte(condition))
	sum := hex.EncodeToString(h.Sum(nil))
	return "item_" + sum[:24], nil
}
