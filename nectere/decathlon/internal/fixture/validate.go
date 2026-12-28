package fixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// ValidateOptions configures external asset verification, split-registry checks,
// and explicit candidate canary enforcement.
type ValidateOptions struct {
	Assets            map[string][]byte // Optional in-memory asset blobs keyed by AssetRef.ID
	AssetDir          string            // Optional base directory for external asset files
	AssetPaths        map[string]string // Optional relative paths inside AssetDir keyed by AssetRef.ID
	SplitRegistry     map[string]string // Optional protocol split registry (family_id -> split)
	Canaries          []string          // Optional explicit answer canary tokens forbidden in candidate packets
	RequireAssetBlobs bool              // If true, every AssetManifest entry must have verified bytes available
}

type validatedPackArtifact struct {
	pack           wire.Pack
	packetBytes    []byte
	oracleBytes    []byte
	siblingPackets map[string][]byte // packet_sha -> canonical sibling or condition-variant packet bytes
	assetBlobs     map[string][]byte // asset_sha -> verified asset bytes (for manifest assets when supplied)
	candidateAsset map[string]wire.AssetRef
	bindings       []Binding
	publicExamples []string // canonical JSON strings of non-empty PublicExamples
	oracleSecrets  []string // canonical JSON strings of non-empty oracle facts / gold answers
}

type itemKeyOwner struct {
	scope     string // "case:<id>" or "sibling:<case>:<ctrl>"
	packetSHA string
}

// LineageRegistry enforces family-split uniqueness, binding distinctness,
// cross-split digest isolation, and cross-family public-example boundaries
// across packs and incremental materializations.
type LineageRegistry struct {
	familySplits   map[string]string       // family_id -> split
	caseFamilies   map[string]string       // case_id -> family_id
	itemKeyOwners  map[string]itemKeyOwner // item_key -> owner scope + packet_sha
	handles        map[string]string       // handle -> case_id (covers both packet_handle and oracle_handle)
	bindingIDs     map[string]struct{}
	bindingTuples  map[string]struct{} // case_id + "\x00" + variant_id + "\x00" + condition
	pairKeys       map[string]struct{}
	slotIDs        map[string]struct{}
	packetSplits   map[string]string // packet_sha -> split
	oracleSplits   map[string]string // oracle_sha -> split
	exampleFamily  map[string]string // canonical public example JSON -> family_id
	secretFamily   map[string]string // canonical oracle/gold JSON -> family_id
	protocolSplits map[string]string // pinned protocol split registry (if supplied)
}

// NewLineageRegistry constructs a LineageRegistry seeded with an optional
// protocol split registry (family_id -> split).
func NewLineageRegistry(initialSplits map[string]string) (*LineageRegistry, error) {
	r := &LineageRegistry{
		familySplits:   make(map[string]string, len(initialSplits)),
		caseFamilies:   make(map[string]string),
		itemKeyOwners:  make(map[string]itemKeyOwner),
		handles:        make(map[string]string),
		bindingIDs:     make(map[string]struct{}),
		bindingTuples:  make(map[string]struct{}),
		pairKeys:       make(map[string]struct{}),
		slotIDs:        make(map[string]struct{}),
		packetSplits:   make(map[string]string),
		oracleSplits:   make(map[string]string),
		exampleFamily:  make(map[string]string),
		secretFamily:   make(map[string]string),
		protocolSplits: make(map[string]string, len(initialSplits)),
	}
	for fam, split := range initialSplits {
		if err := wire.ValidateID(fam); err != nil {
			return nil, fmt.Errorf("%w: split registry family_id %q: %v", ErrInvalidBinding, fam, err)
		}
		if err := wire.ValidateEnum("split_registry", split, wire.ValidSplits()); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidBinding, err)
		}
		r.familySplits[fam] = split
		r.protocolSplits[fam] = split
	}
	return r, nil
}

func (r *LineageRegistry) clone() *LineageRegistry {
	return &LineageRegistry{
		familySplits:   maps.Clone(r.familySplits),
		caseFamilies:   maps.Clone(r.caseFamilies),
		itemKeyOwners:  maps.Clone(r.itemKeyOwners),
		handles:        maps.Clone(r.handles),
		bindingIDs:     maps.Clone(r.bindingIDs),
		bindingTuples:  maps.Clone(r.bindingTuples),
		pairKeys:       maps.Clone(r.pairKeys),
		slotIDs:        maps.Clone(r.slotIDs),
		packetSplits:   maps.Clone(r.packetSplits),
		oracleSplits:   maps.Clone(r.oracleSplits),
		exampleFamily:  maps.Clone(r.exampleFamily),
		secretFamily:   maps.Clone(r.secretFamily),
		protocolSplits: maps.Clone(r.protocolSplits),
	}
}

func (r *LineageRegistry) copyFrom(src *LineageRegistry) {
	r.familySplits = src.familySplits
	r.caseFamilies = src.caseFamilies
	r.itemKeyOwners = src.itemKeyOwners
	r.handles = src.handles
	r.bindingIDs = src.bindingIDs
	r.bindingTuples = src.bindingTuples
	r.pairKeys = src.pairKeys
	r.slotIDs = src.slotIDs
	r.packetSplits = src.packetSplits
	r.oracleSplits = src.oracleSplits
	r.exampleFamily = src.exampleFamily
	r.secretFamily = src.secretFamily
	r.protocolSplits = src.protocolSplits
}

// FamilySplits returns a deterministic copy of the recorded family_id -> split mapping.
func (r *LineageRegistry) FamilySplits() map[string]string {
	out := make(map[string]string, len(r.familySplits))
	maps.Copy(out, r.familySplits)
	return out
}

// ValidatePack validates a single wire.Pack (SHA-256 bindings, size/count bounds,
// asset consistency, oracle consistency, distinct condition/sibling bindings,
// and candidate packet canary/leakage isolation) and returns its materialized bindings.
func ValidatePack(pack wire.Pack, opts ValidateOptions) ([]Binding, error) {
	reg, err := NewLineageRegistry(opts.SplitRegistry)
	if err != nil {
		return nil, err
	}
	return reg.CheckAndRegister(pack, opts)
}

// ValidatePacks validates a slice of packs together, enforcing family-split
// uniqueness, global binding distinctness, cross-split digest isolation, and
// cross-family example boundaries atomically.
func ValidatePacks(packs []wire.Pack, opts ValidateOptions) ([]Binding, error) {
	reg, err := NewLineageRegistry(opts.SplitRegistry)
	if err != nil {
		return nil, err
	}
	return reg.CheckAndRegisterBatch(packs, opts)
}

// CheckAndRegister validates pack against the lineage registry and registers
// its bindings atomically (no mutation on error).
func (r *LineageRegistry) CheckAndRegister(pack wire.Pack, opts ValidateOptions) ([]Binding, error) {
	return r.CheckAndRegisterBatch([]wire.Pack{pack}, opts)
}

// CheckAndRegisterBatch validates all packs against a staged copy of r and
// commits them atomically only if every pack passes.
func (r *LineageRegistry) CheckAndRegisterBatch(packs []wire.Pack, opts ValidateOptions) ([]Binding, error) {
	artifacts, err := r.stageAndValidateBatch(packs, opts)
	if err != nil {
		return nil, err
	}
	out := make([]Binding, 0, len(artifacts))
	for _, art := range artifacts {
		out = append(out, art.bindings...)
	}
	sortBindings(out)
	return out, nil
}

func (r *LineageRegistry) stageAndValidateBatch(packs []wire.Pack, opts ValidateOptions) ([]validatedPackArtifact, error) {
	if len(packs) == 0 {
		return nil, fmt.Errorf("%w: empty pack batch", ErrInvalidBinding)
	}
	resolvedAssets, err := resolveOptionAssets(opts)
	if err != nil {
		return nil, err
	}

	staged := r.clone()
	if len(opts.SplitRegistry) > 0 {
		for fam, split := range opts.SplitRegistry {
			if err := wire.ValidateID(fam); err != nil {
				return nil, fmt.Errorf("%w: split registry family_id %q: %v", ErrInvalidBinding, fam, err)
			}
			if err := wire.ValidateEnum("split_registry", split, wire.ValidSplits()); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInvalidBinding, err)
			}
			if prev, ok := staged.familySplits[fam]; ok && prev != split {
				return nil, fmt.Errorf("%w: family %q split %q conflicts with split registry %q", ErrFamilySplitConflict, fam, prev, split)
			}
			staged.familySplits[fam] = split
		}
	}

	artifacts := make([]validatedPackArtifact, 0, len(packs))
	for _, pack := range packs {
		art, err := validateSinglePack(pack, resolvedAssets, opts)
		if err != nil {
			return nil, err
		}
		if err := staged.registerArtifact(art); err != nil {
			return nil, err
		}
		artifacts = append(artifacts, art)
	}
	r.copyFrom(staged)
	return artifacts, nil
}

func resolveOptionAssets(opts ValidateOptions) (map[string][]byte, error) {
	if len(opts.AssetPaths) > 0 && opts.AssetDir == "" {
		return nil, fmt.Errorf("%w: AssetPaths provided without AssetDir", ErrExternalPath)
	}
	out := make(map[string][]byte, len(opts.Assets)+len(opts.AssetPaths))
	if opts.AssetDir != "" {
		if _, err := ValidateRootPath(opts.AssetDir); err != nil {
			return nil, fmt.Errorf("asset dir: %w", err)
		}
		if len(opts.AssetPaths) > 0 {
			loaded, err := LoadAssetsFromDir(opts.AssetDir, opts.AssetPaths)
			if err != nil {
				return nil, err
			}
			maps.Copy(out, loaded)
		}
	}
	for id, b := range opts.Assets {
		if err := wire.ValidateID(id); err != nil {
			return nil, fmt.Errorf("fixture: option asset id %q: %w", id, err)
		}
		if int64(len(b)) > wire.MaxExternalAssetBytes {
			return nil, fmt.Errorf("%w: %w: asset %q size %d > %d", ErrAssetTooLarge, ErrBoundsExceeded, id, len(b), wire.MaxExternalAssetBytes)
		}
		if prev, exists := out[id]; exists && !bytes.Equal(prev, b) {
			return nil, fmt.Errorf("%w: conflicting bytes for asset %q between Assets and AssetDir", ErrAssetMismatch, id)
		}
		out[id] = b
	}
	return out, nil
}

func validateSinglePack(pack wire.Pack, resolvedAssets map[string][]byte, opts ValidateOptions) (validatedPackArtifact, error) {
	// 1. Explicit bounds checks first so violations surface typed bounds errors.
	if err := checkPackExplicitBounds(pack); err != nil {
		return validatedPackArtifact{}, err
	}

	// 2. Canonical SHA-256 binding checks before pack.Validate() so digest errors wrap ErrDigestMismatch.
	pktBytes, err := wire.CanonicalMarshal(pack.Packet)
	if err != nil {
		if errors.Is(err, wire.ErrRecordTooLarge) {
			return validatedPackArtifact{}, fmt.Errorf("%w: %w", ErrBoundsExceeded, err)
		}
		return validatedPackArtifact{}, fmt.Errorf("pack.packet canonical: %w", err)
	}
	if len(pktBytes) > wire.MaxRecordBytes {
		return validatedPackArtifact{}, fmt.Errorf("%w: %w: packet %d > %d", ErrBoundsExceeded, wire.ErrRecordTooLarge, len(pktBytes), wire.MaxRecordBytes)
	}
	pktSHA := wire.DigestBytes(pktBytes)
	if pktSHA != pack.Case.PacketSHA {
		return validatedPackArtifact{}, fmt.Errorf("%w: case.packet_sha %s != computed %s", ErrDigestMismatch, pack.Case.PacketSHA, pktSHA)
	}

	orcBytes, err := wire.CanonicalMarshal(pack.Oracle)
	if err != nil {
		if errors.Is(err, wire.ErrRecordTooLarge) {
			return validatedPackArtifact{}, fmt.Errorf("%w: %w", ErrBoundsExceeded, err)
		}
		return validatedPackArtifact{}, fmt.Errorf("pack.oracle canonical: %w", err)
	}
	if len(orcBytes) > wire.MaxRecordBytes {
		return validatedPackArtifact{}, fmt.Errorf("%w: %w: oracle %d > %d", ErrBoundsExceeded, wire.ErrRecordTooLarge, len(orcBytes), wire.MaxRecordBytes)
	}
	orcSHA := wire.DigestBytes(orcBytes)
	if orcSHA != pack.Case.OracleSHA {
		return validatedPackArtifact{}, fmt.Errorf("%w: case.oracle_sha %s != computed %s", ErrDigestMismatch, pack.Case.OracleSHA, orcSHA)
	}
	if pktSHA == orcSHA {
		return validatedPackArtifact{}, fmt.Errorf("%w: packet_sha and oracle_sha must differ", ErrInvalidBinding)
	}

	caseBytes, err := wire.CanonicalMarshal(pack.Case)
	if err != nil {
		if errors.Is(err, wire.ErrRecordTooLarge) {
			return validatedPackArtifact{}, fmt.Errorf("%w: %w", ErrBoundsExceeded, err)
		}
		return validatedPackArtifact{}, fmt.Errorf("pack.case canonical: %w", err)
	}
	if len(caseBytes) > wire.MaxRecordBytes {
		return validatedPackArtifact{}, fmt.Errorf("%w: %w: case %d > %d", ErrBoundsExceeded, wire.ErrRecordTooLarge, len(caseBytes), wire.MaxRecordBytes)
	}

	// Check sibling and condition-variant packet SHAs before pack.Validate() so mismatches wrap ErrDigestMismatch.
	siblingPackets := make(map[string][]byte)
	for _, ctrl := range pack.Controls {
		if ctrl.SiblingPacket != nil {
			sibBytes, err := wire.CanonicalMarshal(*ctrl.SiblingPacket)
			if err != nil {
				if errors.Is(err, wire.ErrRecordTooLarge) {
					return validatedPackArtifact{}, fmt.Errorf("%w: %w", ErrBoundsExceeded, err)
				}
				return validatedPackArtifact{}, fmt.Errorf("control %q sibling_packet canonical: %w", ctrl.ControlID, err)
			}
			sibSHA := wire.DigestBytes(sibBytes)
			if sibSHA != ctrl.PacketSHA {
				return validatedPackArtifact{}, fmt.Errorf("%w: control %q sibling_packet packet_sha %s != computed %s", ErrDigestMismatch, ctrl.ControlID, ctrl.PacketSHA, sibSHA)
			}
			siblingPackets[sibSHA] = sibBytes
		}
	}

	// Full frozen wire validation.
	if err := pack.Validate(); err != nil {
		return validatedPackArtifact{}, fmt.Errorf("pack wire validate: %w", err)
	}

	// 3. Distinct handles.
	if pack.PacketHandle == pack.OracleHandle {
		return validatedPackArtifact{}, fmt.Errorf("%w: packet_handle and oracle_handle both %q", ErrDuplicateBinding, pack.PacketHandle)
	}

	// 4. Asset manifest uniqueness, packet asset binding, and blob SHA-256 verification.
	manifestByID := make(map[string]wire.AssetRef, len(pack.AssetManifest))
	for _, a := range pack.AssetManifest {
		if _, dup := manifestByID[a.ID]; dup {
			return validatedPackArtifact{}, fmt.Errorf("%w: duplicate asset_manifest id %q", ErrDuplicateBinding, a.ID)
		}
		manifestByID[a.ID] = a
	}

	candidateAssets := make(map[string]wire.AssetRef)
	if err := validatePacketAssets("packet", pack.Packet.Assets, manifestByID, candidateAssets); err != nil {
		return validatedPackArtifact{}, err
	}
	validatedSiblingAssets := make(map[string]struct{}, len(siblingPackets))
	for _, ctrl := range pack.Controls {
		if ctrl.SiblingPacket != nil {
			if _, done := validatedSiblingAssets[ctrl.PacketSHA]; done {
				continue
			}
			scope := "sibling:" + ctrl.ControlID
			if ctrl.ControlKind != wire.ControlSibling {
				scope = "condition:" + ctrl.Condition + ":" + ctrl.ControlID
			}
			if err := validatePacketAssets(scope, ctrl.SiblingPacket.Assets, manifestByID, candidateAssets); err != nil {
				return validatedPackArtifact{}, err
			}
			validatedSiblingAssets[ctrl.PacketSHA] = struct{}{}
		}
	}

	// Verify asset blob bytes when required or when any asset source is provided.
	requireBlobs := opts.RequireAssetBlobs || opts.Assets != nil || opts.AssetDir != "" || len(opts.AssetPaths) > 0
	assetBlobsBySHA := make(map[string][]byte)
	assetBlobsByID := make(map[string][]byte)
	for _, a := range pack.AssetManifest {
		blob, hasBlob := resolvedAssets[a.ID]
		if !hasBlob {
			if requireBlobs {
				return validatedPackArtifact{}, fmt.Errorf("%w: asset %q (%s)", ErrAssetMissing, a.ID, a.SHA256)
			}
			continue
		}
		if int64(len(blob)) > wire.MaxExternalAssetBytes {
			return validatedPackArtifact{}, fmt.Errorf("%w: %w: asset %q blob %d > %d", ErrAssetTooLarge, ErrBoundsExceeded, a.ID, len(blob), wire.MaxExternalAssetBytes)
		}
		if int64(len(blob)) != a.ByteLen {
			return validatedPackArtifact{}, fmt.Errorf("%w: %w: asset %q blob len %d != manifest byte_len %d", ErrDigestMismatch, ErrAssetMismatch, a.ID, len(blob), a.ByteLen)
		}
		gotSHA := wire.DigestBytes(blob)
		if gotSHA != a.SHA256 {
			return validatedPackArtifact{}, fmt.Errorf("%w: asset %q blob sha %s != manifest sha %s", ErrDigestMismatch, a.ID, gotSHA, a.SHA256)
		}
		assetBlobsBySHA[a.SHA256] = blob
		assetBlobsByID[a.ID] = blob
	}

	// 5. Overflow-safe total pack byte budget <= wire.MaxPackBytes (64 MiB).
	var totalBytes int64
	addBudget := func(n int64, label string) error {
		if n < 0 {
			return fmt.Errorf("%w: negative size for %s", ErrBoundsExceeded, label)
		}
		if n > wire.MaxPackBytes-totalBytes {
			return fmt.Errorf("%w: %w: adding %s (%d bytes) exceeds MaxPackBytes %d", ErrPackTooLarge, ErrBoundsExceeded, label, n, wire.MaxPackBytes)
		}
		totalBytes += n
		return nil
	}
	if err := addBudget(int64(len(caseBytes)), "case"); err != nil {
		return validatedPackArtifact{}, err
	}
	if err := addBudget(int64(len(pktBytes)), "packet"); err != nil {
		return validatedPackArtifact{}, err
	}
	if err := addBudget(int64(len(orcBytes)), "oracle"); err != nil {
		return validatedPackArtifact{}, err
	}
	for _, a := range pack.AssetManifest {
		if err := addBudget(a.ByteLen, "asset:"+a.ID); err != nil {
			return validatedPackArtifact{}, err
		}
	}
	countedSiblingSHAs := make(map[string]struct{}, len(siblingPackets))
	for _, ctrl := range pack.Controls {
		subBytes, err := wire.CanonicalMarshal(ctrl.Submission)
		if err != nil {
			if errors.Is(err, wire.ErrRecordTooLarge) {
				return validatedPackArtifact{}, fmt.Errorf("%w: %w", ErrBoundsExceeded, err)
			}
			return validatedPackArtifact{}, fmt.Errorf("control %q submission canonical: %w", ctrl.ControlID, err)
		}
		if err := addBudget(int64(len(subBytes)), "control_submission:"+ctrl.ControlID); err != nil {
			return validatedPackArtifact{}, err
		}
		for pi, prf := range ctrl.Proofs {
			prfBytes, err := wire.CanonicalMarshal(prf)
			if err != nil {
				if errors.Is(err, wire.ErrRecordTooLarge) {
					return validatedPackArtifact{}, fmt.Errorf("%w: %w", ErrBoundsExceeded, err)
				}
				return validatedPackArtifact{}, fmt.Errorf("control %q proof[%d] canonical: %w", ctrl.ControlID, pi, err)
			}
			if err := addBudget(int64(len(prfBytes)), fmt.Sprintf("control_proof:%s[%d]", ctrl.ControlID, pi)); err != nil {
				return validatedPackArtifact{}, err
			}
		}
		if ctrl.SiblingPacket != nil {
			if _, counted := countedSiblingSHAs[ctrl.PacketSHA]; !counted {
				countedSiblingSHAs[ctrl.PacketSHA] = struct{}{}
				if err := addBudget(int64(len(siblingPackets[ctrl.PacketSHA])), "sibling_packet:"+ctrl.ControlID); err != nil {
					return validatedPackArtifact{}, err
				}
			}
		}
	}

	// 6. Oracle fatal_ids and control_expectations consistency.
	condSet := make(map[string]struct{}, len(pack.Case.Conditions))
	for _, cond := range pack.Case.Conditions {
		condSet[cond] = struct{}{}
	}
	checkMap := make(map[string]wire.CheckSpec, len(pack.Oracle.Checks))
	for _, chk := range pack.Oracle.Checks {
		checkMap[chk.ID] = chk
	}
	fatalSet := make(map[string]struct{}, len(pack.Oracle.FatalIDs))
	for _, fid := range pack.Oracle.FatalIDs {
		if _, dup := fatalSet[fid]; dup {
			return validatedPackArtifact{}, fmt.Errorf("%w: duplicate oracle.fatal_ids entry %q", ErrDuplicateBinding, fid)
		}
		chk, exists := checkMap[fid]
		if !exists {
			return validatedPackArtifact{}, fmt.Errorf("%w: oracle.fatal_ids %q not in oracle.checks", ErrInvalidBinding, fid)
		}
		if !chk.Fatal {
			return validatedPackArtifact{}, fmt.Errorf("%w: oracle.fatal_ids %q references non-fatal check", ErrInvalidBinding, fid)
		}
		fatalSet[fid] = struct{}{}
	}
	for _, chk := range pack.Oracle.Checks {
		if chk.Fatal {
			if _, ok := fatalSet[chk.ID]; !ok {
				return validatedPackArtifact{}, fmt.Errorf("%w: fatal check %q missing from oracle.fatal_ids", ErrInvalidBinding, chk.ID)
			}
		}
	}

	expByID := make(map[string]wire.ControlExpectation, len(pack.Oracle.ControlExpectations))
	for _, ce := range pack.Oracle.ControlExpectations {
		if _, dup := expByID[ce.ControlID]; dup {
			return validatedPackArtifact{}, fmt.Errorf("%w: duplicate control_expectation %q", ErrDuplicateBinding, ce.ControlID)
		}
		if _, ok := condSet[ce.Condition]; !ok {
			return validatedPackArtifact{}, fmt.Errorf("%w: control_expectation %q condition %q not in case.conditions", ErrInvalidBinding, ce.ControlID, ce.Condition)
		}
		for _, fid := range ce.ExpectedFatalIDs {
			if _, ok := checkMap[fid]; !ok {
				return validatedPackArtifact{}, fmt.Errorf("%w: control_expectation %q expected_fatal_ids %q not in oracle.checks", ErrInvalidBinding, ce.ControlID, fid)
			}
		}
		for _, mid := range ce.ExpectedRequiredMisses {
			if _, ok := checkMap[mid]; !ok {
				return validatedPackArtifact{}, fmt.Errorf("%w: control_expectation %q expected_required_misses %q not in oracle.checks", ErrInvalidBinding, ce.ControlID, mid)
			}
		}
		expByID[ce.ControlID] = ce
	}

	// 7. Case.Controls <-> Pack.Controls uniqueness and distinct sibling bindings.
	caseCtrlSet := make(map[string]struct{}, len(pack.Case.Controls))
	for _, cid := range pack.Case.Controls {
		if _, dup := caseCtrlSet[cid]; dup {
			return validatedPackArtifact{}, fmt.Errorf("%w: duplicate case.controls id %q", ErrDuplicateBinding, cid)
		}
		caseCtrlSet[cid] = struct{}{}
	}

	type condVariantPacket struct {
		controlID string
		packetSHA string
		itemKey   string
		packet    wire.Packet
	}
	seenCtrl := make(map[string]struct{}, len(pack.Controls))
	seenSiblingItemKey := map[string]struct{}{pack.Packet.ItemKey: {}}
	seenSiblingCondSHA := make(map[string]struct{})
	var siblingCtrls []wire.ControlFixture
	var groundedVariant *condVariantPacket
	var groundedPlainCtrls []wire.ControlFixture

	for _, ctrl := range pack.Controls {
		if _, dup := seenCtrl[ctrl.ControlID]; dup {
			return validatedPackArtifact{}, fmt.Errorf("%w: duplicate pack.controls id %q", ErrDuplicateBinding, ctrl.ControlID)
		}
		seenCtrl[ctrl.ControlID] = struct{}{}
		if _, declared := caseCtrlSet[ctrl.ControlID]; !declared {
			return validatedPackArtifact{}, fmt.Errorf("%w: control %q missing from case.controls", ErrInvalidBinding, ctrl.ControlID)
		}
		if _, ok := condSet[ctrl.Condition]; !ok {
			return validatedPackArtifact{}, fmt.Errorf("%w: control %q condition %q not in case.conditions", ErrInvalidBinding, ctrl.ControlID, ctrl.Condition)
		}
		if exp, ok := expByID[ctrl.ControlID]; ok {
			if exp.ControlKind != ctrl.ControlKind || exp.Condition != ctrl.Condition || exp.ExpectedOutcome != ctrl.ExpectedOutcome || exp.Invariant != ctrl.Invariant {
				return validatedPackArtifact{}, fmt.Errorf("%w: control %q contradicts oracle.control_expectations", ErrInvalidBinding, ctrl.ControlID)
			}
		}
		if ctrl.ControlKind == wire.ControlSibling {
			if ctrl.SiblingPacket == nil {
				if ctrl.PacketSHA == pktSHA {
					return validatedPackArtifact{}, fmt.Errorf("%w: sibling control %q reuses base packet_sha without distinct sibling_packet", ErrDuplicateBinding, ctrl.ControlID)
				}
				return validatedPackArtifact{}, fmt.Errorf("%w: sibling control %q missing sibling_packet", ErrInvalidBinding, ctrl.ControlID)
			}
			if ctrl.PacketSHA == pktSHA {
				return validatedPackArtifact{}, fmt.Errorf("%w: sibling control %q sibling_packet identical to base packet", ErrDuplicateBinding, ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != pack.Oracle.AnswerKind {
				return validatedPackArtifact{}, fmt.Errorf("%w: sibling control %q sibling_packet.answer_kind %q != oracle.answer_kind %q", ErrInvalidBinding, ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, pack.Oracle.AnswerKind)
			}
			if ctrl.Submission.AnswerKind != ctrl.SiblingPacket.AnswerKind {
				return validatedPackArtifact{}, fmt.Errorf("%w: sibling control %q submission.answer_kind %q != sibling_packet.answer_kind %q", ErrInvalidBinding, ctrl.ControlID, ctrl.Submission.AnswerKind, ctrl.SiblingPacket.AnswerKind)
			}
			if _, dupKey := seenSiblingItemKey[ctrl.SiblingPacket.ItemKey]; dupKey {
				return validatedPackArtifact{}, fmt.Errorf("%w: sibling control %q reuses item_key %q", ErrDuplicateBinding, ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
			}
			seenSiblingItemKey[ctrl.SiblingPacket.ItemKey] = struct{}{}
			condSHAKey := ctrl.Condition + "\x00" + ctrl.PacketSHA
			if _, dupCondSHA := seenSiblingCondSHA[condSHAKey]; dupCondSHA {
				return validatedPackArtifact{}, fmt.Errorf("%w: duplicate sibling packet_sha %s in condition %q", ErrDuplicateBinding, ctrl.PacketSHA, ctrl.Condition)
			}
			seenSiblingCondSHA[condSHAKey] = struct{}{}
			if ctrl.ControlID == pack.Case.ID {
				return validatedPackArtifact{}, fmt.Errorf("%w: sibling control_id %q collides with root case_id", ErrDuplicateBinding, ctrl.ControlID)
			}
			siblingCtrls = append(siblingCtrls, ctrl)
		} else if ctrl.SiblingPacket != nil {
			if ctrl.Condition != wire.ConditionGrounded {
				return validatedPackArtifact{}, fmt.Errorf("%w: non-sibling control %q (condition %q) must not attach sibling_packet", ErrInvalidBinding, ctrl.ControlID, ctrl.Condition)
			}
			if ctrl.PacketSHA == pktSHA {
				return validatedPackArtifact{}, fmt.Errorf("%w: grounded control %q sibling_packet identical to base packet", ErrDuplicateBinding, ctrl.ControlID)
			}
			if ctrl.SiblingPacket.AnswerKind != pack.Packet.AnswerKind {
				return validatedPackArtifact{}, fmt.Errorf("%w: grounded control %q sibling_packet.answer_kind %q != packet.answer_kind %q", ErrInvalidBinding, ctrl.ControlID, ctrl.SiblingPacket.AnswerKind, pack.Packet.AnswerKind)
			}
			if ctrl.Submission.AnswerKind != ctrl.SiblingPacket.AnswerKind {
				return validatedPackArtifact{}, fmt.Errorf("%w: grounded control %q submission.answer_kind %q != sibling_packet.answer_kind %q", ErrInvalidBinding, ctrl.ControlID, ctrl.Submission.AnswerKind, ctrl.SiblingPacket.AnswerKind)
			}
			if len(ctrl.SiblingPacket.Assets) == 0 {
				return validatedPackArtifact{}, fmt.Errorf("%w: grounded control %q sibling_packet must declare at least one asset", ErrInvalidBinding, ctrl.ControlID)
			}
			if ctrl.SiblingPacket.ItemKey == pack.Packet.ItemKey {
				return validatedPackArtifact{}, fmt.Errorf("%w: grounded control %q reuses base item_key %q", ErrDuplicateBinding, ctrl.ControlID, ctrl.SiblingPacket.ItemKey)
			}
			if groundedVariant == nil {
				groundedVariant = &condVariantPacket{
					controlID: ctrl.ControlID,
					packetSHA: ctrl.PacketSHA,
					itemKey:   ctrl.SiblingPacket.ItemKey,
					packet:    *ctrl.SiblingPacket,
				}
			} else if ctrl.PacketSHA != groundedVariant.packetSHA {
				if ctrl.SiblingPacket.ItemKey == groundedVariant.itemKey {
					return validatedPackArtifact{}, fmt.Errorf("%w: %w: grounded control %q reuses item_key %q with conflicting packet_sha %s != %s (%q)", ErrInvalidBinding, ErrDuplicateBinding, ctrl.ControlID, ctrl.SiblingPacket.ItemKey, ctrl.PacketSHA, groundedVariant.packetSHA, groundedVariant.controlID)
				}
				return validatedPackArtifact{}, fmt.Errorf("%w: grounded control %q packet_sha %s conflicts with grounded control %q (%s)", ErrInvalidBinding, ctrl.ControlID, ctrl.PacketSHA, groundedVariant.controlID, groundedVariant.packetSHA)
			} else if ctrl.SiblingPacket.ItemKey != groundedVariant.itemKey {
				return validatedPackArtifact{}, fmt.Errorf("%w: grounded control %q item_key %q conflicts with grounded control %q (%q)", ErrInvalidBinding, ctrl.ControlID, ctrl.SiblingPacket.ItemKey, groundedVariant.controlID, groundedVariant.itemKey)
			}
		} else {
			if ctrl.Submission.AnswerKind != pack.Packet.AnswerKind {
				return validatedPackArtifact{}, fmt.Errorf("%w: control %q submission.answer_kind %q != packet.answer_kind %q", ErrInvalidBinding, ctrl.ControlID, ctrl.Submission.AnswerKind, pack.Packet.AnswerKind)
			}
			if ctrl.Condition == wire.ConditionGrounded {
				groundedPlainCtrls = append(groundedPlainCtrls, ctrl)
			} else if ctrl.PacketSHA != pktSHA {
				return validatedPackArtifact{}, fmt.Errorf("%w: control %q packet_sha %s != case.packet_sha %s", ErrDigestMismatch, ctrl.ControlID, ctrl.PacketSHA, pktSHA)
			}
		}
	}
	if groundedVariant != nil {
		if len(groundedPlainCtrls) > 0 {
			return validatedPackArtifact{}, fmt.Errorf("%w: half-grounded pack: grounded control %q attaches sibling_packet while %q does not", ErrInvalidBinding, groundedVariant.controlID, groundedPlainCtrls[0].ControlID)
		}
		for _, sib := range siblingCtrls {
			if sib.SiblingPacket.ItemKey == groundedVariant.itemKey {
				return validatedPackArtifact{}, fmt.Errorf("%w: sibling control %q reuses grounded condition item_key %q", ErrDuplicateBinding, sib.ControlID, groundedVariant.itemKey)
			}
			if sib.PacketSHA == groundedVariant.packetSHA {
				return validatedPackArtifact{}, fmt.Errorf("%w: sibling control %q reuses grounded condition packet_sha %s", ErrDuplicateBinding, sib.ControlID, groundedVariant.packetSHA)
			}
		}
	} else {
		for _, gc := range groundedPlainCtrls {
			if gc.PacketSHA != pktSHA {
				return validatedPackArtifact{}, fmt.Errorf("%w: control %q packet_sha %s != case.packet_sha %s", ErrDigestMismatch, gc.ControlID, gc.PacketSHA, pktSHA)
			}
		}
	}
	for cid := range caseCtrlSet {
		if _, present := seenCtrl[cid]; !present {
			return validatedPackArtifact{}, fmt.Errorf("%w: case.controls declares %q absent from pack.controls", ErrInvalidBinding, cid)
		}
	}

	// 8. Candidate Packet leakage & exposed answer canary checks (base + condition variant + all siblings).
	baseFS, err := buildForbiddenSetForPack(pack, opts.Canaries, nil)
	if err != nil {
		return validatedPackArtifact{}, err
	}
	if err := checkPacketNoLeaks(pack.Packet, baseFS, assetBlobsByID); err != nil {
		return validatedPackArtifact{}, err
	}
	if groundedVariant != nil {
		if err := checkPacketNoLeaks(groundedVariant.packet, baseFS, assetBlobsByID); err != nil {
			return validatedPackArtifact{}, fmt.Errorf("condition %q: %w", wire.ConditionGrounded, err)
		}
	}
	for i := range siblingCtrls {
		sib := siblingCtrls[i]
		sibFS, err := buildForbiddenSetForPack(pack, opts.Canaries, &sib)
		if err != nil {
			return validatedPackArtifact{}, err
		}
		if err := checkPacketNoLeaks(*sib.SiblingPacket, sibFS, assetBlobsByID); err != nil {
			return validatedPackArtifact{}, fmt.Errorf("sibling %q: %w", sib.ControlID, err)
		}
	}

	// 9. Materialize one Binding per condition and per sibling.
	sortedConds := slices.Clone(pack.Case.Conditions)
	slices.Sort(sortedConds)
	bindings := make([]Binding, 0, len(sortedConds)+len(siblingCtrls))
	for _, cond := range sortedConds {
		condItemKey := pack.Packet.ItemKey
		condPktSHA := pktSHA
		condLimitID := pack.Case.LimitID
		condAnswerKind := pack.Packet.AnswerKind
		if cond == wire.ConditionGrounded && groundedVariant != nil {
			condItemKey = groundedVariant.itemKey
			condPktSHA = groundedVariant.packetSHA
			condLimitID = groundedVariant.packet.Limit.ID
			condAnswerKind = groundedVariant.packet.AnswerKind
		}
		bKey := BindingKey{
			CaseID:    pack.Case.ID,
			FamilyID:  pack.Case.FamilyID,
			VariantID: pack.Case.ID,
			Condition: cond,
			PacketSHA: condPktSHA,
			IsSibling: false,
		}
		bid, err := DeriveBindingID(bKey)
		if err != nil {
			return validatedPackArtifact{}, err
		}
		bindings = append(bindings, Binding{
			BindingID:    bid,
			CaseID:       pack.Case.ID,
			FamilyID:     pack.Case.FamilyID,
			Split:        pack.Case.Split,
			VariantID:    pack.Case.ID,
			Condition:    cond,
			IsSibling:    false,
			ItemKey:      condItemKey,
			PacketSHA:    condPktSHA,
			OracleSHA:    orcSHA,
			PacketHandle: pack.PacketHandle,
			OracleHandle: pack.OracleHandle,
			RubricSHA:    pack.Case.RubricSHA,
			GeneratorSHA: pack.Case.GeneratorSHA,
			ToolchainSHA: pack.Case.ToolchainSHA,
			LimitID:      condLimitID,
			AnswerKind:   condAnswerKind,
		})
	}
	for _, sib := range siblingCtrls {
		bKey := BindingKey{
			CaseID:    pack.Case.ID,
			FamilyID:  pack.Case.FamilyID,
			VariantID: sib.ControlID,
			Condition: sib.Condition,
			PacketSHA: sib.PacketSHA,
			IsSibling: true,
		}
		bid, err := DeriveBindingID(bKey)
		if err != nil {
			return validatedPackArtifact{}, err
		}
		bindings = append(bindings, Binding{
			BindingID:         bid,
			CaseID:            pack.Case.ID,
			FamilyID:          pack.Case.FamilyID,
			Split:             pack.Case.Split,
			VariantID:         sib.ControlID,
			Condition:         sib.Condition,
			IsSibling:         true,
			ChangedAssumption: sib.ChangedAssumption,
			Invariant:         sib.Invariant,
			ItemKey:           sib.SiblingPacket.ItemKey,
			PacketSHA:         sib.PacketSHA,
			OracleSHA:         orcSHA,
			PacketHandle:      pack.PacketHandle,
			OracleHandle:      pack.OracleHandle,
			RubricSHA:         pack.Case.RubricSHA,
			GeneratorSHA:      pack.Case.GeneratorSHA,
			ToolchainSHA:      pack.Case.ToolchainSHA,
			LimitID:           sib.SiblingPacket.Limit.ID,
			AnswerKind:        sib.SiblingPacket.AnswerKind,
		})
	}
	sortBindings(bindings)

	// Collect canonical public examples and oracle/gold secrets for cross-family checks.
	pubExamples := collectCanonicalNonEmptyRaw(pack.Packet.PublicExamples)
	if groundedVariant != nil {
		pubExamples = append(pubExamples, collectCanonicalNonEmptyRaw(groundedVariant.packet.PublicExamples)...)
	}
	for _, sib := range siblingCtrls {
		pubExamples = append(pubExamples, collectCanonicalNonEmptyRaw(sib.SiblingPacket.PublicExamples)...)
	}
	slices.Sort(pubExamples)
	pubExamples = slices.Compact(pubExamples)
	oracleSecrets := make([]string, 0, len(baseFS.canonicalAnswers))
	for s := range baseFS.canonicalAnswers {
		oracleSecrets = append(oracleSecrets, s)
	}
	slices.Sort(oracleSecrets)

	return validatedPackArtifact{
		pack:           pack,
		packetBytes:    pktBytes,
		oracleBytes:    orcBytes,
		siblingPackets: siblingPackets,
		assetBlobs:     assetBlobsBySHA,
		candidateAsset: candidateAssets,
		bindings:       bindings,
		publicExamples: pubExamples,
		oracleSecrets:  oracleSecrets,
	}, nil
}

func checkPackExplicitBounds(pack wire.Pack) error {
	if len(pack.Packet.Assets) > wire.MaxAssets {
		return fmt.Errorf("%w: packet.assets count %d exceeds MaxAssets %d", ErrBoundsExceeded, len(pack.Packet.Assets), wire.MaxAssets)
	}
	for _, a := range pack.Packet.Assets {
		if a.ByteLen < 0 || a.ByteLen > wire.MaxExternalAssetBytes {
			return fmt.Errorf("%w: %w: packet asset %q byte_len %d out of range [0, %d]", ErrAssetTooLarge, ErrBoundsExceeded, a.ID, a.ByteLen, wire.MaxExternalAssetBytes)
		}
	}
	if len(pack.AssetManifest) > wire.MaxAssets {
		return fmt.Errorf("%w: pack.asset_manifest count %d exceeds MaxAssets %d", ErrBoundsExceeded, len(pack.AssetManifest), wire.MaxAssets)
	}
	var manifestBytes int64
	for _, a := range pack.AssetManifest {
		if a.ByteLen < 0 || a.ByteLen > wire.MaxExternalAssetBytes {
			return fmt.Errorf("%w: %w: manifest asset %q byte_len %d out of range [0, %d]", ErrAssetTooLarge, ErrBoundsExceeded, a.ID, a.ByteLen, wire.MaxExternalAssetBytes)
		}
		if a.ByteLen > wire.MaxPackBytes-manifestBytes {
			return fmt.Errorf("%w: %w: manifest total bytes exceed MaxPackBytes %d", ErrPackTooLarge, ErrBoundsExceeded, wire.MaxPackBytes)
		}
		manifestBytes += a.ByteLen
	}
	if len(pack.Oracle.Checks) > wire.MaxChecks {
		return fmt.Errorf("%w: oracle.checks count %d exceeds MaxChecks %d", ErrBoundsExceeded, len(pack.Oracle.Checks), wire.MaxChecks)
	}
	for _, ctrl := range pack.Controls {
		if len(ctrl.Submission.Answer) > wire.MaxInlineAnswerBytes {
			return fmt.Errorf("%w: control %q answer size %d exceeds MaxInlineAnswerBytes %d", ErrBoundsExceeded, ctrl.ControlID, len(ctrl.Submission.Answer), wire.MaxInlineAnswerBytes)
		}
		if len(ctrl.Submission.Claims) > wire.MaxClaims {
			return fmt.Errorf("%w: control %q claims count %d exceeds MaxClaims %d", ErrBoundsExceeded, ctrl.ControlID, len(ctrl.Submission.Claims), wire.MaxClaims)
		}
		if ctrl.SiblingPacket != nil {
			if len(ctrl.SiblingPacket.Assets) > wire.MaxAssets {
				return fmt.Errorf("%w: sibling %q assets count %d exceeds MaxAssets %d", ErrBoundsExceeded, ctrl.ControlID, len(ctrl.SiblingPacket.Assets), wire.MaxAssets)
			}
			for _, a := range ctrl.SiblingPacket.Assets {
				if a.ByteLen < 0 || a.ByteLen > wire.MaxExternalAssetBytes {
					return fmt.Errorf("%w: %w: sibling %q asset %q byte_len %d out of range [0, %d]", ErrAssetTooLarge, ErrBoundsExceeded, ctrl.ControlID, a.ID, a.ByteLen, wire.MaxExternalAssetBytes)
				}
			}
		}
	}
	return nil
}

func validatePacketAssets(scope string, assets []wire.AssetRef, manifest map[string]wire.AssetRef, out map[string]wire.AssetRef) error {
	seen := make(map[string]struct{}, len(assets))
	for _, a := range assets {
		if _, dup := seen[a.ID]; dup {
			return fmt.Errorf("%w: duplicate asset id %q in %s", ErrDuplicateBinding, a.ID, scope)
		}
		seen[a.ID] = struct{}{}
		m, ok := manifest[a.ID]
		if !ok {
			return fmt.Errorf("%w: asset %q in %s missing from pack.asset_manifest", ErrAssetMismatch, a.ID, scope)
		}
		if a.SHA256 != m.SHA256 {
			return fmt.Errorf("%w: %w: asset %q in %s sha %s != manifest sha %s", ErrDigestMismatch, ErrAssetMismatch, a.ID, scope, a.SHA256, m.SHA256)
		}
		if a.ByteLen != m.ByteLen || a.MediaType != m.MediaType {
			return fmt.Errorf("%w: asset %q in %s metadata differs from manifest", ErrAssetMismatch, a.ID, scope)
		}
		out[a.SHA256] = m
	}
	return nil
}

func (r *LineageRegistry) registerArtifact(art validatedPackArtifact) error {
	c := art.pack.Case

	// 1. Family split uniqueness: one root family -> one split across variants, conditions, siblings.
	if prevSplit, ok := r.familySplits[c.FamilyID]; ok && prevSplit != c.Split {
		return fmt.Errorf("%w: family %q already bound to split %q, cannot bind to %q (case %q)", ErrFamilySplitConflict, c.FamilyID, prevSplit, c.Split, c.ID)
	}
	if prevSplit, ok := r.protocolSplits[c.FamilyID]; ok && prevSplit != c.Split {
		return fmt.Errorf("%w: family %q split %q conflicts with protocol split %q", ErrFamilySplitConflict, c.FamilyID, c.Split, prevSplit)
	}

	// 2. Duplicate case ID check.
	if _, exists := r.caseFamilies[c.ID]; exists {
		return fmt.Errorf("%w: case_id %q already registered", ErrDuplicateBinding, c.ID)
	}

	// 3. Globally distinct packet_handle and oracle_handle across packs.
	if owner, exists := r.handles[art.pack.PacketHandle]; exists {
		return fmt.Errorf("%w: packet_handle %q already bound to case %q", ErrDuplicateBinding, art.pack.PacketHandle, owner)
	}
	if owner, exists := r.handles[art.pack.OracleHandle]; exists {
		return fmt.Errorf("%w: oracle_handle %q already bound to case %q", ErrDuplicateBinding, art.pack.OracleHandle, owner)
	}

	// 4. Cross-split oracle digest reuse check.
	if prevSplit, exists := r.oracleSplits[c.OracleSHA]; exists && prevSplit != c.Split {
		return fmt.Errorf("%w: %w: oracle_sha %s reused across splits %q and %q", ErrCrossSplitLeak, ErrFamilySplitConflict, c.OracleSHA, prevSplit, c.Split)
	}

	// 5. Cross-family public-example isolation ("No examples cross family boundaries").
	for _, ex := range art.publicExamples {
		if prevFam, exists := r.exampleFamily[ex]; exists && prevFam != c.FamilyID {
			return fmt.Errorf("%w: public_example from family %q duplicates example from family %q", ErrCrossSplitLeak, c.FamilyID, prevFam)
		}
		if secretFam, exists := r.secretFamily[ex]; exists && secretFam != c.FamilyID {
			return fmt.Errorf("%w: public_example from family %q exposes oracle/gold answer from family %q", ErrCrossSplitLeak, c.FamilyID, secretFam)
		}
	}
	for _, sec := range art.oracleSecrets {
		if exFam, exists := r.exampleFamily[sec]; exists && exFam != c.FamilyID {
			return fmt.Errorf("%w: oracle/gold answer from family %q appears in public_example of family %q", ErrCrossSplitLeak, c.FamilyID, exFam)
		}
	}

	// 6. Per-binding uniqueness (BindingID, tuple, ItemKey ownership, cross-split packet_sha, and PairKey/SlotID).
	for _, b := range art.bindings {
		if err := r.registerBinding(b); err != nil {
			return err
		}
	}

	// Commit pack-level entries after all bindings passed.
	r.familySplits[c.FamilyID] = c.Split
	r.caseFamilies[c.ID] = c.FamilyID
	r.handles[art.pack.PacketHandle] = c.ID
	r.handles[art.pack.OracleHandle] = c.ID
	r.oracleSplits[c.OracleSHA] = c.Split
	for _, ex := range art.publicExamples {
		r.exampleFamily[ex] = c.FamilyID
	}
	for _, sec := range art.oracleSecrets {
		r.secretFamily[sec] = c.FamilyID
	}
	return nil
}

// registerBinding validates and registers a single materialized Binding (used
// both during validation and when reloading persisted JoinRecords).
func (r *LineageRegistry) registerBinding(b Binding) error {
	if prevSplit, ok := r.familySplits[b.FamilyID]; ok && prevSplit != b.Split {
		return fmt.Errorf("%w: family %q split %q conflicts with %q", ErrFamilySplitConflict, b.FamilyID, prevSplit, b.Split)
	}
	if prevSplit, ok := r.packetSplits[b.PacketSHA]; ok && prevSplit != b.Split {
		return fmt.Errorf("%w: %w: packet_sha %s reused across splits %q and %q", ErrCrossSplitLeak, ErrFamilySplitConflict, b.PacketSHA, prevSplit, b.Split)
	}
	if _, dup := r.bindingIDs[b.BindingID]; dup {
		return fmt.Errorf("%w: binding_id %s already exists", ErrDuplicateBinding, b.BindingID)
	}
	tuple := b.CaseID + "\x00" + b.VariantID + "\x00" + b.Condition
	if _, dup := r.bindingTuples[tuple]; dup {
		return fmt.Errorf("%w: binding (%s, %s, %s) already exists", ErrDuplicateBinding, b.CaseID, b.VariantID, b.Condition)
	}

	// Base conditions of the SAME case may share an item_key only when mapping to
	// the exact same PacketSHA; distinct cases or siblings must NEVER collide.
	ownerScope := "case:" + b.CaseID
	if b.IsSibling {
		ownerScope = "sibling:" + b.CaseID + ":" + b.VariantID
	}
	if prev, exists := r.itemKeyOwners[b.ItemKey]; exists {
		if prev.scope != ownerScope {
			return fmt.Errorf("%w: item_key %q reused across %s and %s", ErrDuplicateBinding, b.ItemKey, prev.scope, ownerScope)
		}
		if prev.packetSHA != b.PacketSHA {
			return fmt.Errorf("%w: item_key %q maps to conflicting packet_sha %s and %s in %s", ErrDuplicateBinding, b.ItemKey, prev.packetSHA, b.PacketSHA, ownerScope)
		}
	}

	// Verify distinct wire PairKey and SlotID ("Distinct bindings never reuse slot IDs").
	pairKey, err := wire.ComputePairKey(wire.PairKeyInput{
		ProtocolSHA: wire.ZeroSHA256,
		FamilyID:    b.FamilyID,
		VariantID:   b.VariantID,
		Condition:   b.Condition,
		PacketSHA:   b.PacketSHA,
		Replicate:   1,
	})
	if err != nil {
		return fmt.Errorf("%w: compute pair key: %v", ErrInvalidBinding, err)
	}
	if _, dup := r.pairKeys[pairKey]; dup {
		return fmt.Errorf("%w: pair_key %s collides for (%s, %s, %s)", ErrDuplicateBinding, pairKey, b.CaseID, b.VariantID, b.Condition)
	}
	slotID, err := wire.ComputeSlotID(wire.SlotKeyInput{
		PairKey: pairKey,
		ArmID:   "arm_check",
		Stage:   wire.StagePrimary,
	})
	if err != nil {
		return fmt.Errorf("%w: compute slot id: %v", ErrInvalidBinding, err)
	}
	if _, dup := r.slotIDs[slotID]; dup {
		return fmt.Errorf("%w: slot_id %s collides for (%s, %s, %s)", ErrDuplicateBinding, slotID, b.CaseID, b.VariantID, b.Condition)
	}

	r.bindingIDs[b.BindingID] = struct{}{}
	r.bindingTuples[tuple] = struct{}{}
	r.itemKeyOwners[b.ItemKey] = itemKeyOwner{scope: ownerScope, packetSHA: b.PacketSHA}
	r.packetSplits[b.PacketSHA] = b.Split
	r.pairKeys[pairKey] = struct{}{}
	r.slotIDs[slotID] = struct{}{}
	return nil
}

func collectCanonicalNonEmptyRaw(raws []json.RawMessage) []string {
	out := make([]string, 0, len(raws))
	for _, raw := range raws {
		val, err := decodeJSONValue(raw)
		if err != nil {
			continue
		}
		switch v := val.(type) {
		case map[string]any:
			if len(v) == 0 {
				continue
			}
		case []any:
			if len(v) == 0 {
				continue
			}
		case string:
			if len(strings.TrimSpace(v)) < 8 {
				continue
			}
		default:
			continue
		}
		if canon, err := marshalCanonicalAny(val); err == nil {
			out = append(out, string(canon))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func sortBindings(bindings []Binding) {
	slices.SortFunc(bindings, func(a, b Binding) int {
		if c := strings.Compare(a.CaseID, b.CaseID); c != 0 {
			return c
		}
		if c := strings.Compare(a.Condition, b.Condition); c != 0 {
			return c
		}
		if a.IsSibling != b.IsSibling {
			if !a.IsSibling {
				return -1
			}
			return 1
		}
		if c := strings.Compare(a.VariantID, b.VariantID); c != 0 {
			return c
		}
		return strings.Compare(a.BindingID, b.BindingID)
	})
}
