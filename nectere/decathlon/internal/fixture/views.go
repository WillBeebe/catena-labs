package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// CandidateView is an isolated read-only capability strictly confined to the
// Candidate root. It cannot access oracles, controls, or join metadata.
type CandidateView struct {
	root *os.Root
}

// OpenCandidateView opens a verified Candidate root (0700, no symlinks).
func OpenCandidateView(candidateRoot string) (*CandidateView, error) {
	r, err := openVerifiedRoot(candidateRoot, true)
	if err != nil {
		return nil, err
	}
	return &CandidateView{root: r}, nil
}

func (v *CandidateView) Close() error {
	if v.root == nil {
		return nil
	}
	return v.root.Close()
}

// Packet loads and verifies a candidate wire.Packet by its SHA-256 digest.
func (v *CandidateView) Packet(packetSHA string) (wire.Packet, error) {
	if err := wire.ValidateSHA256(packetSHA); err != nil {
		return wire.Packet{}, fmt.Errorf("%w: packet_sha: %v", ErrInvalidBinding, err)
	}
	raw, err := readFileBoundedFromRoot(v.root, "packets/"+packetSHA+".json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return wire.Packet{}, err
	}
	if got := wire.DigestBytes(raw); got != packetSHA {
		return wire.Packet{}, fmt.Errorf("%w: candidate packet blob %s hashed to %s", ErrDigestMismatch, packetSHA, got)
	}
	var pkt wire.Packet
	if err := wire.DecodeStrict(raw, &pkt); err != nil {
		return wire.Packet{}, err
	}
	canonSHA, err := wire.CanonicalSHA256(pkt)
	if err != nil {
		return wire.Packet{}, err
	}
	if canonSHA != packetSHA {
		return wire.Packet{}, fmt.Errorf("%w: candidate packet canonical sha %s != %s", ErrDigestMismatch, canonSHA, packetSHA)
	}
	return pkt, nil
}

// PacketByItemKey resolves an opaque item_key in the candidate index and loads its verified Packet.
func (v *CandidateView) PacketByItemKey(itemKey string) (wire.Packet, error) {
	if err := wire.ValidateID(itemKey); err != nil {
		return wire.Packet{}, fmt.Errorf("%w: item_key: %v", ErrInvalidBinding, err)
	}
	idx, err := v.Index()
	if err != nil {
		return wire.Packet{}, err
	}
	pktSHA, ok := idx.Items[itemKey]
	if !ok {
		return wire.Packet{}, fmt.Errorf("%w: item_key %q not found", fs.ErrNotExist, itemKey)
	}
	pkt, err := v.Packet(pktSHA)
	if err != nil {
		return wire.Packet{}, err
	}
	if pkt.ItemKey != itemKey {
		return wire.Packet{}, fmt.Errorf("%w: candidate packet item_key %q != index key %q", ErrDigestMismatch, pkt.ItemKey, itemKey)
	}
	return pkt, nil
}

// Asset loads and SHA-256-verifies an external candidate asset blob.
func (v *CandidateView) Asset(assetSHA string) ([]byte, error) {
	if err := wire.ValidateSHA256(assetSHA); err != nil {
		return nil, fmt.Errorf("%w: asset_sha: %v", ErrInvalidBinding, err)
	}
	data, err := readFileBoundedFromRoot(v.root, "assets/"+assetSHA, wire.MaxExternalAssetBytes, ErrAssetTooLarge, true)
	if err != nil {
		return nil, err
	}
	if got := wire.DigestBytes(data); got != assetSHA {
		return nil, fmt.Errorf("%w: candidate asset %s hashed to %s", ErrDigestMismatch, assetSHA, got)
	}
	return data, nil
}

// Index returns the strictly decoded CandidateIndex.
func (v *CandidateView) Index() (CandidateIndex, error) {
	raw, err := readFileBoundedFromRoot(v.root, "index.json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return CandidateIndex{}, err
	}
	var idx CandidateIndex
	if err := wire.DecodeStrictValue(raw, &idx); err != nil {
		return CandidateIndex{}, err
	}
	if idx.Kind != KindCandidateIndex {
		return CandidateIndex{}, fmt.Errorf("invalid candidate index kind %q", idx.Kind)
	}
	return idx, nil
}

// ListItemKeys returns all opaque item_keys in deterministic lexical order.
func (v *CandidateView) ListItemKeys() ([]string, error) {
	idx, err := v.Index()
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(idx.Items))
	for k := range idx.Items {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys, nil
}

// GraderView is an isolated read-only capability strictly confined to the Grader root.
type GraderView struct {
	root *os.Root
}

// OpenGraderView opens a verified Grader root (0700, no symlinks).
func OpenGraderView(graderRoot string) (*GraderView, error) {
	r, err := openVerifiedRoot(graderRoot, true)
	if err != nil {
		return nil, err
	}
	return &GraderView{root: r}, nil
}

func (v *GraderView) Close() error {
	if v.root == nil {
		return nil
	}
	return v.root.Close()
}

// Oracle loads and verifies a blinded wire.Oracle by its SHA-256 digest.
func (v *GraderView) Oracle(oracleSHA string) (wire.Oracle, error) {
	if err := wire.ValidateSHA256(oracleSHA); err != nil {
		return wire.Oracle{}, fmt.Errorf("%w: oracle_sha: %v", ErrInvalidBinding, err)
	}
	raw, err := readFileBoundedFromRoot(v.root, "oracles/"+oracleSHA+".json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return wire.Oracle{}, err
	}
	if got := wire.DigestBytes(raw); got != oracleSHA {
		return wire.Oracle{}, fmt.Errorf("%w: grader oracle blob %s hashed to %s", ErrDigestMismatch, oracleSHA, got)
	}
	var orc wire.Oracle
	if err := wire.DecodeStrict(raw, &orc); err != nil {
		return wire.Oracle{}, err
	}
	canonSHA, err := wire.CanonicalSHA256(orc)
	if err != nil {
		return wire.Oracle{}, err
	}
	if canonSHA != oracleSHA {
		return wire.Oracle{}, fmt.Errorf("%w: grader oracle canonical sha %s != %s", ErrDigestMismatch, canonSHA, oracleSHA)
	}
	return orc, nil
}

// Binding loads a single GraderBinding by binding_id.
func (v *GraderView) Binding(bindingID string) (GraderBinding, error) {
	if err := wire.ValidateSHA256(bindingID); err != nil {
		return GraderBinding{}, fmt.Errorf("%w: binding_id: %v", ErrInvalidBinding, err)
	}
	raw, err := readFileBoundedFromRoot(v.root, "bindings/"+bindingID+".json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return GraderBinding{}, err
	}
	var gb GraderBinding
	if err := wire.DecodeStrictValue(raw, &gb); err != nil {
		return GraderBinding{}, err
	}
	if gb.Kind != KindGraderBinding || gb.BindingID != bindingID {
		return GraderBinding{}, fmt.Errorf("%w: grader binding %s mismatch", ErrDigestMismatch, bindingID)
	}
	return gb, nil
}

// OracleByItemKey looks up the blinded oracle and entry for an opaque item_key.
func (v *GraderView) OracleByItemKey(itemKey string) (wire.Oracle, GraderItemEntry, error) {
	if err := wire.ValidateID(itemKey); err != nil {
		return wire.Oracle{}, GraderItemEntry{}, fmt.Errorf("%w: item_key: %v", ErrInvalidBinding, err)
	}
	raw, err := readFileBoundedFromRoot(v.root, "item_index.json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return wire.Oracle{}, GraderItemEntry{}, err
	}
	var idx GraderItemIndex
	if err := wire.DecodeStrictValue(raw, &idx); err != nil {
		return wire.Oracle{}, GraderItemEntry{}, err
	}
	if idx.Kind != KindGraderItemIndex {
		return wire.Oracle{}, GraderItemEntry{}, fmt.Errorf("invalid grader item_index kind %q", idx.Kind)
	}
	entry, ok := idx.Items[itemKey]
	if !ok {
		return wire.Oracle{}, GraderItemEntry{}, fmt.Errorf("%w: item_key %q not found", fs.ErrNotExist, itemKey)
	}
	orc, err := v.Oracle(entry.OracleSHA)
	if err != nil {
		return wire.Oracle{}, GraderItemEntry{}, err
	}
	return orc, entry, nil
}

// JoinView is an isolated read-only capability strictly confined to the Join root.
type JoinView struct {
	root *os.Root
}

// OpenJoinView opens a verified Join root (0700, no symlinks).
func OpenJoinView(joinRoot string) (*JoinView, error) {
	r, err := openVerifiedRoot(joinRoot, true)
	if err != nil {
		return nil, err
	}
	return &JoinView{root: r}, nil
}

func (v *JoinView) Close() error {
	if v.root == nil {
		return nil
	}
	return v.root.Close()
}

// Record loads a JoinRecord by binding_id.
func (v *JoinView) Record(bindingID string) (JoinRecord, error) {
	if err := wire.ValidateSHA256(bindingID); err != nil {
		return JoinRecord{}, fmt.Errorf("%w: binding_id: %v", ErrInvalidBinding, err)
	}
	raw, err := readFileBoundedFromRoot(v.root, "records/"+bindingID+".json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return JoinRecord{}, err
	}
	var rec JoinRecord
	if err := wire.DecodeStrictValue(raw, &rec); err != nil {
		return JoinRecord{}, err
	}
	if rec.Kind != KindJoinRecord || rec.BindingID != bindingID {
		return JoinRecord{}, fmt.Errorf("%w: join record %s mismatch", ErrDigestMismatch, bindingID)
	}
	expectedID, err := DeriveBindingID(BindingKey{
		CaseID:    rec.CaseID,
		FamilyID:  rec.FamilyID,
		VariantID: rec.VariantID,
		Condition: rec.Condition,
		PacketSHA: rec.PacketSHA,
		IsSibling: rec.IsSibling,
	})
	if err != nil {
		return JoinRecord{}, err
	}
	if expectedID != bindingID {
		return JoinRecord{}, fmt.Errorf("%w: join record binding_id %s != derived %s", ErrDigestMismatch, bindingID, expectedID)
	}
	return rec, nil
}

// Records returns all JoinRecords in deterministic sorted order.
func (v *JoinView) Records() ([]JoinRecord, error) {
	info, err := v.root.Lstat("records")
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: join/records is a symlink", ErrSymlinkPath)
	}
	if !info.IsDir() || info.Mode().Perm() != DirMode {
		return nil, fmt.Errorf("%w: join/records mode %04o != %04o", ErrInvalidPermissions, info.Mode().Perm(), DirMode)
	}
	entries, err := fs.ReadDir(v.root.FS(), "records")
	if err != nil {
		return nil, err
	}
	out := make([]JoinRecord, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			return nil, fmt.Errorf("%w: unexpected join/records entry %q", ErrInvalidBinding, name)
		}
		bid := strings.TrimSuffix(name, ".json")
		rec, err := v.Record(bid)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	slices.SortFunc(out, func(a, b JoinRecord) int {
		return strings.Compare(a.BindingID, b.BindingID)
	})
	return out, nil
}

// Controls loads the ControlBundle for a given case_id from the Join root.
func (v *JoinView) Controls(caseID string) (ControlBundle, error) {
	if err := wire.ValidateID(caseID); err != nil {
		return ControlBundle{}, fmt.Errorf("%w: case_id: %v", ErrInvalidBinding, err)
	}
	raw, err := readFileBoundedFromRoot(v.root, "controls/"+caseID+".json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return ControlBundle{}, err
	}
	var cb ControlBundle
	if err := wire.DecodeStrictValue(raw, &cb); err != nil {
		return ControlBundle{}, err
	}
	if cb.Kind != KindControlBundle || cb.CaseID != caseID {
		return ControlBundle{}, fmt.Errorf("%w: control bundle %q mismatch", ErrDigestMismatch, caseID)
	}
	for _, ctrl := range cb.Controls {
		if err := ctrl.Validate(); err != nil {
			return ControlBundle{}, err
		}
	}
	return cb, nil
}

// FamilySplits returns the persisted family_id -> split table from the Join root.
func (v *JoinView) FamilySplits() (map[string]string, error) {
	raw, err := readFileBoundedFromRoot(v.root, "family_splits.json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return nil, err
	}
	var tbl FamilySplitTable
	if err := wire.DecodeStrictValue(raw, &tbl); err != nil {
		return nil, err
	}
	if tbl.Kind != KindFamilySplits {
		return nil, fmt.Errorf("invalid family_splits kind %q", tbl.Kind)
	}
	out := make(map[string]string, len(tbl.Splits))
	maps.Copy(out, tbl.Splits)
	return out, nil
}

// VerifyIsolation independently audits all three on-disk roots, verifying:
//  1. Roots are strictly disjoint, real directories (no symlinks), and 0700.
//  2. Every subdirectory is 0700 and every file is regular 0600 with zero symlinks.
//  3. Every content-addressed blob hashes to its filename SHA-256 and no stray files exist.
//  4. Every JoinRecord links cleanly to Candidate and Grader roots with unique
//     bindings, family-split uniqueness, and distinct wire PairKey/SlotIDs.
//  5. ZERO oracle, join, control, authoring-ID, digest, or canary payloads appear
//     in any file under the Candidate root.
func VerifyIsolation(roots Roots, canaries ...string) error {
	clean, err := ValidateDisjointRoots(roots)
	if err != nil {
		return err
	}
	candFiles, err := auditRootTree(clean.Candidate)
	if err != nil {
		return fmt.Errorf("audit candidate root: %w", err)
	}
	gradFiles, err := auditRootTree(clean.Grader)
	if err != nil {
		return fmt.Errorf("audit grader root: %w", err)
	}
	joinFiles, err := auditRootTree(clean.Join)
	if err != nil {
		return fmt.Errorf("audit join root: %w", err)
	}

	cv, err := OpenCandidateView(clean.Candidate)
	if err != nil {
		return err
	}
	defer cv.Close()
	gv, err := OpenGraderView(clean.Grader)
	if err != nil {
		return err
	}
	defer gv.Close()
	jv, err := OpenJoinView(clean.Join)
	if err != nil {
		return err
	}
	defer jv.Close()

	// Verify strict path hygiene and digest integrity for every file in each root.
	for _, rel := range candFiles {
		switch {
		case rel == "index.json":
			if _, err := cv.Index(); err != nil {
				return fmt.Errorf("verify candidate index.json: %w", err)
			}
		case strings.HasPrefix(rel, "packets/") && strings.HasSuffix(rel, ".json") && !strings.Contains(strings.TrimPrefix(rel, "packets/"), "/"):
			sha := strings.TrimSuffix(strings.TrimPrefix(rel, "packets/"), ".json")
			if _, err := cv.Packet(sha); err != nil {
				return fmt.Errorf("verify candidate %s: %w", rel, err)
			}
		case strings.HasPrefix(rel, "assets/") && !strings.Contains(strings.TrimPrefix(rel, "assets/"), "/"):
			sha := strings.TrimPrefix(rel, "assets/")
			if _, err := cv.Asset(sha); err != nil {
				return fmt.Errorf("verify candidate %s: %w", rel, err)
			}
		default:
			return fmt.Errorf("%w: unexpected file %q in candidate root", ErrPacketLeak, rel)
		}
	}
	for _, rel := range gradFiles {
		switch {
		case rel == "item_index.json":
			raw, err := readFileBoundedFromRoot(gv.root, rel, wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
			if err != nil {
				return err
			}
			var idx GraderItemIndex
			if err := wire.DecodeStrictValue(raw, &idx); err != nil {
				return fmt.Errorf("verify grader item_index.json: %w", err)
			}
			if idx.Kind != KindGraderItemIndex {
				return fmt.Errorf("%w: invalid grader item_index kind %q", ErrInvalidBinding, idx.Kind)
			}
		case strings.HasPrefix(rel, "oracles/") && strings.HasSuffix(rel, ".json") && !strings.Contains(strings.TrimPrefix(rel, "oracles/"), "/"):
			sha := strings.TrimSuffix(strings.TrimPrefix(rel, "oracles/"), ".json")
			if _, err := gv.Oracle(sha); err != nil {
				return fmt.Errorf("verify grader %s: %w", rel, err)
			}
		case strings.HasPrefix(rel, "bindings/") && strings.HasSuffix(rel, ".json") && !strings.Contains(strings.TrimPrefix(rel, "bindings/"), "/"):
			bid := strings.TrimSuffix(strings.TrimPrefix(rel, "bindings/"), ".json")
			if _, err := gv.Binding(bid); err != nil {
				return fmt.Errorf("verify grader %s: %w", rel, err)
			}
		default:
			return fmt.Errorf("%w: unexpected file %q in grader root", ErrInvalidBinding, rel)
		}
	}
	for _, rel := range joinFiles {
		switch {
		case rel == "family_splits.json":
		case strings.HasPrefix(rel, "records/") && strings.HasSuffix(rel, ".json") && !strings.Contains(strings.TrimPrefix(rel, "records/"), "/"):
		case strings.HasPrefix(rel, "controls/") && strings.HasSuffix(rel, ".json") && !strings.Contains(strings.TrimPrefix(rel, "controls/"), "/"):
		default:
			return fmt.Errorf("%w: unexpected file %q in join root", ErrInvalidBinding, rel)
		}
	}

	candIdx, err := cv.Index()
	if err != nil {
		return err
	}
	splits, err := jv.FamilySplits()
	if err != nil {
		return err
	}
	lineage, err := NewLineageRegistry(splits)
	if err != nil {
		return err
	}
	records, err := jv.Records()
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return fmt.Errorf("%w: no join records found", ErrInvalidBinding)
	}

	globalForbidden := newForbiddenSet()
	for _, c := range canaries {
		globalForbidden.addExplicitCanary(c)
	}

	seenCases := make(map[string]struct{})
	expectedItemKeys := make(map[string]string, len(records))
	for _, rec := range records {
		b := joinRecordToBinding(rec)
		if err := lineage.registerBinding(b); err != nil {
			return err
		}
		if famSplit, ok := splits[rec.FamilyID]; !ok || famSplit != rec.Split {
			return fmt.Errorf("%w: join record family %q split %q disagrees with family_splits.json %q", ErrFamilySplitConflict, rec.FamilyID, rec.Split, famSplit)
		}
		if prevSHA, ok := expectedItemKeys[rec.ItemKey]; ok && prevSHA != rec.PacketSHA {
			return fmt.Errorf("%w: join records disagree on item_key %q", ErrDuplicateBinding, rec.ItemKey)
		}
		expectedItemKeys[rec.ItemKey] = rec.PacketSHA
		if idxSHA, ok := candIdx.Items[rec.ItemKey]; !ok || idxSHA != rec.PacketSHA {
			return fmt.Errorf("%w: candidate index missing or mismatched item_key %q", ErrDigestMismatch, rec.ItemKey)
		}

		// Verify candidate packet exists and hashes cleanly.
		pkt, err := cv.Packet(rec.PacketSHA)
		if err != nil {
			return fmt.Errorf("verify candidate packet %s: %w", rec.PacketSHA, err)
		}
		if pkt.ItemKey != rec.ItemKey {
			return fmt.Errorf("%w: candidate packet item_key %q != join record %q", ErrDigestMismatch, pkt.ItemKey, rec.ItemKey)
		}
		for _, a := range pkt.Assets {
			blob, err := cv.Asset(a.SHA256)
			if err != nil {
				return fmt.Errorf("verify candidate asset %s: %w", a.SHA256, err)
			}
			if int64(len(blob)) != a.ByteLen {
				return fmt.Errorf("%w: candidate asset %s len %d != %d", ErrAssetMismatch, a.SHA256, len(blob), a.ByteLen)
			}
		}

		// Verify grader binding and oracle exist and match.
		gb, err := gv.Binding(rec.BindingID)
		if err != nil {
			return fmt.Errorf("verify grader binding %s: %w", rec.BindingID, err)
		}
		if gb.ItemKey != rec.ItemKey || gb.PacketSHA != rec.PacketSHA || gb.OracleSHA != rec.OracleSHA {
			return fmt.Errorf("%w: grader binding %s disagrees with join record", ErrDigestMismatch, rec.BindingID)
		}
		orc, err := gv.Oracle(rec.OracleSHA)
		if err != nil {
			return fmt.Errorf("verify grader oracle %s: %w", rec.OracleSHA, err)
		}
		if _, entry, err := gv.OracleByItemKey(rec.ItemKey); err != nil {
			return fmt.Errorf("verify grader item_index %q: %w", rec.ItemKey, err)
		} else if entry.PacketSHA != rec.PacketSHA || entry.OracleSHA != rec.OracleSHA || !slices.Contains(entry.BindingIDs, rec.BindingID) {
			return fmt.Errorf("%w: grader item_index %q disagrees with join record", ErrDigestMismatch, rec.ItemKey)
		}

		// Accumulate all private secrets for whole-candidate-root leak scan.
		globalForbidden.addToken(rec.CaseID)
		globalForbidden.addToken(rec.FamilyID)
		globalForbidden.addToken(rec.OracleHandle)
		globalForbidden.addDigest(rec.OracleSHA)
		globalForbidden.addDigest(rec.RubricSHA)
		globalForbidden.addDigest(rec.GeneratorSHA)
		for _, cid := range rec.ControlIDs {
			globalForbidden.addToken(cid)
		}
		for _, chk := range orc.Checks {
			globalForbidden.addToken(chk.ID)
			globalForbidden.addToken(chk.PredicateID)
			globalForbidden.harvestValue(mustDecodeLoose(chk.Arguments), false)
		}
		for _, fact := range orc.Facts {
			globalForbidden.harvestRawAnswer(fact, 8)
		}
		for _, alt := range orc.ValidAlternatives {
			globalForbidden.harvestRawAnswer(alt, 8)
		}

		if _, done := seenCases[rec.CaseID]; !done {
			seenCases[rec.CaseID] = struct{}{}
			cb, err := jv.Controls(rec.CaseID)
			if err != nil {
				return fmt.Errorf("verify controls %q: %w", rec.CaseID, err)
			}
			for _, ctrl := range cb.Controls {
				globalForbidden.addToken(ctrl.ControlID)
				if subSHA, err := wire.CanonicalSHA256(ctrl.Submission); err == nil {
					globalForbidden.addDigest(subSHA)
				}
				if ctrl.ControlKind == wire.ControlGold || ctrl.ControlKind == wire.ControlValidAlternative ||
					(ctrl.ControlKind == wire.ControlSibling && ctrl.ExpectedOutcome == wire.GradePass) {
					globalForbidden.harvestRawAnswer(ctrl.Submission.Answer, 8)
				}
			}
		}
	}
	if len(candIdx.Items) != len(expectedItemKeys) {
		return fmt.Errorf("%w: candidate index has %d items, join records expect %d", ErrDigestMismatch, len(candIdx.Items), len(expectedItemKeys))
	}

	// Scan EVERY file inside Candidate root against globalForbidden.
	for _, rel := range candFiles {
		maxLen := int64(wire.MaxRecordBytes)
		sizeErr := wire.ErrRecordTooLarge
		if strings.HasPrefix(rel, "assets/") {
			maxLen = wire.MaxExternalAssetBytes
			sizeErr = ErrAssetTooLarge
		}
		data, err := readFileBoundedFromRoot(cv.root, rel, maxLen, sizeErr, true)
		if err != nil {
			return fmt.Errorf("scan candidate file %q: %w", rel, err)
		}
		if err := checkBytesPayload("candidate:"+rel, data, globalForbidden); err != nil {
			return err
		}
	}
	return nil
}

// RootDigest computes a deterministic SHA-256 digest over all relative file
// paths and file bytes in a verified private root (0700/0600, zero symlinks).
// It excludes absolute paths and filesystem timestamps.
func RootDigest(rootDir string) (string, error) {
	files, err := auditRootTree(rootDir)
	if err != nil {
		return "", err
	}
	r, err := openVerifiedRoot(rootDir, true)
	if err != nil {
		return "", err
	}
	defer r.Close()

	h := sha256.New()
	h.Write([]byte("decathlon/root_digest/v1\x00"))
	for _, rel := range files {
		maxLen := int64(wire.MaxRecordBytes)
		sizeErr := wire.ErrRecordTooLarge
		if strings.HasPrefix(rel, "assets/") {
			maxLen = wire.MaxExternalAssetBytes
			sizeErr = ErrAssetTooLarge
		}
		data, err := readFileBoundedFromRoot(r, rel, maxLen, sizeErr, true)
		if err != nil {
			return "", err
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write([]byte(wire.DigestBytes(data)))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// auditRootTree walks rootDir via Lstat (never following symlinks), enforcing
// exact 0700 directory permissions, exact 0600 regular-file permissions, and
// zero symlinks anywhere in the tree. Returns sorted slash-separated rel paths.
func auditRootTree(rootDir string) ([]string, error) {
	abs, err := ValidateRootPath(rootDir)
	if err != nil {
		return nil, err
	}
	rootInfo, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %q is a symlink", ErrSymlinkPath, abs)
	}
	if !rootInfo.IsDir() {
		return nil, fmt.Errorf("%w: %q is not a directory", ErrExternalPath, abs)
	}
	if rootInfo.Mode().Perm() != DirMode {
		return nil, fmt.Errorf("%w: %q has mode %04o, want %04o", ErrInvalidPermissions, abs, rootInfo.Mode().Perm(), DirMode)
	}

	var files []string
	var walk func(curAbs, curRel string) error
	walk = func(curAbs, curRel string) error {
		entries, err := os.ReadDir(curAbs)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			childAbs := filepath.Join(curAbs, name)
			childRel := name
			if curRel != "" {
				childRel = curRel + "/" + name
			}
			info, err := os.Lstat(childAbs)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: %q is a symlink", ErrSymlinkPath, childRel)
			}
			if info.IsDir() {
				if info.Mode().Perm() != DirMode {
					return fmt.Errorf("%w: dir %q has mode %04o, want %04o", ErrInvalidPermissions, childRel, info.Mode().Perm(), DirMode)
				}
				if err := walk(childAbs, childRel); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("%w: %q is not a regular file", ErrExternalPath, childRel)
			}
			if info.Mode().Perm() != FileMode {
				return fmt.Errorf("%w: file %q has mode %04o, want %04o", ErrInvalidPermissions, childRel, info.Mode().Perm(), FileMode)
			}
			files = append(files, childRel)
		}
		return nil
	}
	if err := walk(abs, ""); err != nil {
		return nil, err
	}
	slices.Sort(files)
	return files, nil
}
