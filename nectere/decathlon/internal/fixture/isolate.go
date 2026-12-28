package fixture

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Canonical kinds for separated root metadata files.
const (
	KindCandidateIndex  = "decathlon/candidate_index/v1"
	KindGraderBinding   = "decathlon/grader_binding/v1"
	KindGraderItemIndex = "decathlon/grader_item_index/v1"
	KindJoinRecord      = "decathlon/join_record/v1"
	KindControlBundle   = "decathlon/control_bundle/v1"
	KindFamilySplits    = "decathlon/family_splits/v1"
)

// Roots names the three strictly disjoint private root directories used to
// separate candidate, grader, and join views.
type Roots struct {
	Candidate string
	Grader    string
	Join      string
}

// CandidateAssetEntry records an opaque content-addressed candidate asset in CandidateIndex.
type CandidateAssetEntry struct {
	SHA256    string `json:"sha256"`
	ByteLen   int64  `json:"byte_len"`
	MediaType string `json:"media_type"`
}

// CandidateIndex is the candidate-only manifest stored inside the Candidate root.
// It contains zero authoring IDs, family IDs, splits, oracles, or controls.
type CandidateIndex struct {
	Kind   string                `json:"kind"`
	Items  map[string]string     `json:"items"`  // opaque item_key -> packet_sha
	Assets []CandidateAssetEntry `json:"assets"` // sorted by sha256
}

// GraderBinding binds a blinded item_key and packet_sha to an oracle_sha inside the Grader root.
type GraderBinding struct {
	Kind         string `json:"kind"`
	BindingID    string `json:"binding_id"`
	ItemKey      string `json:"item_key"`
	PacketSHA    string `json:"packet_sha"`
	OracleSHA    string `json:"oracle_sha"`
	RubricSHA    string `json:"rubric_sha"`
	ToolchainSHA string `json:"toolchain_sha"`
	AnswerKind   string `json:"answer_kind"`
	Condition    string `json:"condition"`
	IsSibling    bool   `json:"is_sibling"`
}

// GraderItemEntry maps an opaque item_key to its blinded packet and oracle digests.
type GraderItemEntry struct {
	ItemKey    string   `json:"item_key"`
	PacketSHA  string   `json:"packet_sha"`
	OracleSHA  string   `json:"oracle_sha"`
	BindingIDs []string `json:"binding_ids"`
}

// GraderItemIndex indexes blinded item_keys inside the Grader root.
type GraderItemIndex struct {
	Kind  string                     `json:"kind"`
	Items map[string]GraderItemEntry `json:"items"`
}

// JoinRecord is the private unblinding & lineage record stored exclusively in the Join root.
type JoinRecord struct {
	Kind              string   `json:"kind"`
	BindingID         string   `json:"binding_id"`
	CaseID            string   `json:"case_id"`
	FamilyID          string   `json:"family_id"`
	Split             string   `json:"split"`
	VariantID         string   `json:"variant_id"`
	Condition         string   `json:"condition"`
	IsSibling         bool     `json:"is_sibling"`
	ChangedAssumption string   `json:"changed_assumption"`
	Invariant         bool     `json:"invariant"`
	ItemKey           string   `json:"item_key"`
	PacketSHA         string   `json:"packet_sha"`
	OracleSHA         string   `json:"oracle_sha"`
	PacketHandle      string   `json:"packet_handle"`
	OracleHandle      string   `json:"oracle_handle"`
	RubricSHA         string   `json:"rubric_sha"`
	GeneratorSHA      string   `json:"generator_sha"`
	ToolchainSHA      string   `json:"toolchain_sha"`
	LimitID           string   `json:"limit_id"`
	AnswerKind        string   `json:"answer_kind"`
	ControlIDs        []string `json:"control_ids"`
}

// ControlBundle stores frozen control replay fixtures exclusively in the Join root.
type ControlBundle struct {
	Kind     string                `json:"kind"`
	CaseID   string                `json:"case_id"`
	FamilyID string                `json:"family_id"`
	Controls []wire.ControlFixture `json:"controls"`
}

// FamilySplitTable persists the authoritative family_id -> split mapping in the Join root.
type FamilySplitTable struct {
	Kind   string            `json:"kind"`
	Splits map[string]string `json:"splits"`
}

// MaterializeResult reports the bindings materialized for one author pack.
type MaterializeResult struct {
	CaseID    string
	FamilyID  string
	Split     string
	PacketSHA string
	OracleSHA string
	Bindings  []Binding
}

// Isolator validates author packs and materializes separated Candidate, Grader,
// and Join roots with owner-only 0700/0600 permissions and zero symlinks.
type Isolator struct {
	roots    Roots
	lineage  *LineageRegistry
	candRoot *os.Root
	gradRoot *os.Root
	joinRoot *os.Root
}

// NewIsolator initializes or opens three strictly disjoint private roots (0700),
// reloading any existing lineage state from the Join root so incremental
// materializations enforce family-split uniqueness and reject duplicate bindings.
func NewIsolator(roots Roots, splitRegistry map[string]string) (*Isolator, error) {
	cleanRoots, err := ValidateDisjointRoots(roots)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{cleanRoots.Candidate, cleanRoots.Grader, cleanRoots.Join} {
		if err := EnsurePrivateDir(dir); err != nil {
			return nil, err
		}
	}

	candRoot, err := openVerifiedRoot(cleanRoots.Candidate, true)
	if err != nil {
		return nil, err
	}
	gradRoot, err := openVerifiedRoot(cleanRoots.Grader, true)
	if err != nil {
		_ = candRoot.Close()
		return nil, err
	}
	joinRoot, err := openVerifiedRoot(cleanRoots.Join, true)
	if err != nil {
		_ = candRoot.Close()
		_ = gradRoot.Close()
		return nil, err
	}

	lineage, err := NewLineageRegistry(splitRegistry)
	if err != nil {
		_ = candRoot.Close()
		_ = gradRoot.Close()
		_ = joinRoot.Close()
		return nil, err
	}

	iso := &Isolator{
		roots:    cleanRoots,
		lineage:  lineage,
		candRoot: candRoot,
		gradRoot: gradRoot,
		joinRoot: joinRoot,
	}
	if err := iso.reloadExistingJoinState(); err != nil {
		_ = iso.Close()
		return nil, err
	}
	return iso, nil
}

// Close releases the underlying confined root descriptors.
func (iso *Isolator) Close() error {
	var errs []error
	if iso.candRoot != nil {
		errs = append(errs, iso.candRoot.Close())
	}
	if iso.gradRoot != nil {
		errs = append(errs, iso.gradRoot.Close())
	}
	if iso.joinRoot != nil {
		errs = append(errs, iso.joinRoot.Close())
	}
	return errors.Join(errs...)
}

// Roots returns the validated absolute root paths.
func (iso *Isolator) Roots() Roots {
	return iso.roots
}

func (iso *Isolator) reloadExistingJoinState() error {
	// Load family_splits.json if present.
	if _, err := iso.joinRoot.Lstat("family_splits.json"); err == nil {
		raw, err := readFileBoundedFromRoot(iso.joinRoot, "family_splits.json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
		if err != nil {
			return err
		}
		var tbl FamilySplitTable
		if err := wire.DecodeStrictValue(raw, &tbl); err != nil {
			return fmt.Errorf("fixture: decode existing family_splits.json: %w", err)
		}
		if tbl.Kind != KindFamilySplits {
			return fmt.Errorf("fixture: invalid family_splits kind %q", tbl.Kind)
		}
		for fam, split := range tbl.Splits {
			if err := wire.ValidateID(fam); err != nil {
				return fmt.Errorf("%w: existing family_id %q: %v", ErrInvalidBinding, fam, err)
			}
			if err := wire.ValidateEnum("family_splits", split, wire.ValidSplits()); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidBinding, err)
			}
			if prev, ok := iso.lineage.familySplits[fam]; ok && prev != split {
				return fmt.Errorf("%w: persisted family %q split %q conflicts with %q", ErrFamilySplitConflict, fam, split, prev)
			}
			iso.lineage.familySplits[fam] = split
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	// Load existing join records if records/ exists.
	if info, err := iso.joinRoot.Lstat("records"); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: join/records is a symlink", ErrSymlinkPath)
		}
		if !info.IsDir() || info.Mode().Perm() != DirMode {
			return fmt.Errorf("%w: join/records invalid dir or perms %04o", ErrInvalidPermissions, info.Mode().Perm())
		}
		entries, err := fs.ReadDir(iso.joinRoot.FS(), "records")
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".json") {
				return fmt.Errorf("%w: unexpected join/records entry %q", ErrInvalidBinding, name)
			}
			expectedNameID := strings.TrimSuffix(name, ".json")
			rel := "records/" + name
			raw, err := readFileBoundedFromRoot(iso.joinRoot, rel, wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
			if err != nil {
				return err
			}
			var rec JoinRecord
			if err := wire.DecodeStrictValue(raw, &rec); err != nil {
				return fmt.Errorf("fixture: decode existing join record %q: %w", rel, err)
			}
			if rec.Kind != KindJoinRecord || rec.BindingID != expectedNameID {
				return fmt.Errorf("%w: existing join record %q binding_id mismatch", ErrDigestMismatch, rel)
			}
			derivedID, err := DeriveBindingID(BindingKey{
				CaseID:    rec.CaseID,
				FamilyID:  rec.FamilyID,
				VariantID: rec.VariantID,
				Condition: rec.Condition,
				PacketSHA: rec.PacketSHA,
				IsSibling: rec.IsSibling,
			})
			if err != nil {
				return err
			}
			if derivedID != rec.BindingID {
				return fmt.Errorf("%w: existing join record %q derived id %s != %s", ErrDigestMismatch, rel, derivedID, rec.BindingID)
			}
			b := joinRecordToBinding(rec)
			if err := iso.lineage.registerBinding(b); err != nil {
				return err
			}
			if prev, ok := iso.lineage.handles[rec.PacketHandle]; ok && prev != rec.CaseID {
				return fmt.Errorf("%w: persisted packet_handle %q reused across %q and %q", ErrDuplicateBinding, rec.PacketHandle, prev, rec.CaseID)
			}
			if prev, ok := iso.lineage.handles[rec.OracleHandle]; ok && prev != rec.CaseID {
				return fmt.Errorf("%w: persisted oracle_handle %q reused across %q and %q", ErrDuplicateBinding, rec.OracleHandle, prev, rec.CaseID)
			}
			if prevSplit, ok := iso.lineage.oracleSplits[rec.OracleSHA]; ok && prevSplit != rec.Split {
				return fmt.Errorf("%w: %w: persisted oracle_sha %s spans splits %q and %q", ErrCrossSplitLeak, ErrFamilySplitConflict, rec.OracleSHA, prevSplit, rec.Split)
			}
			iso.lineage.familySplits[rec.FamilyID] = rec.Split
			iso.lineage.caseFamilies[rec.CaseID] = rec.FamilyID
			iso.lineage.handles[rec.PacketHandle] = rec.CaseID
			iso.lineage.handles[rec.OracleHandle] = rec.CaseID
			iso.lineage.oracleSplits[rec.OracleSHA] = rec.Split

			// Reload public examples and oracle facts to keep cross-family checks intact across sessions.
			if pktRaw, perr := readFileBoundedFromRoot(iso.candRoot, "packets/"+rec.PacketSHA+".json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true); perr == nil {
				var pkt wire.Packet
				if wire.DecodeStrict(pktRaw, &pkt) == nil {
					for _, ex := range collectCanonicalNonEmptyRaw(pkt.PublicExamples) {
						iso.lineage.exampleFamily[ex] = rec.FamilyID
					}
				}
			}
			if orcRaw, oerr := readFileBoundedFromRoot(iso.gradRoot, "oracles/"+rec.OracleSHA+".json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true); oerr == nil {
				var orc wire.Oracle
				if wire.DecodeStrict(orcRaw, &orc) == nil {
					fs := newForbiddenSet()
					for _, fact := range orc.Facts {
						fs.harvestRawAnswer(fact, 8)
					}
					for _, alt := range orc.ValidAlternatives {
						fs.harvestRawAnswer(alt, 8)
					}
					for sec := range fs.canonicalAnswers {
						iso.lineage.secretFamily[sec] = rec.FamilyID
					}
				}
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Materialize validates a single pack (requiring verified external asset bytes
// for every AssetManifest entry) and writes separated artifacts into the
// Candidate, Grader, and Join roots.
func (iso *Isolator) Materialize(pack wire.Pack, opts ValidateOptions) (MaterializeResult, error) {
	results, err := iso.MaterializeBatch([]wire.Pack{pack}, opts)
	if err != nil {
		return MaterializeResult{}, err
	}
	return results[0], nil
}

// MaterializeBatch validates every pack atomically before writing any files,
// then separates candidate packets/assets, blinded grader oracles/bindings,
// and private join records/controls/family-splits into their respective roots.
func (iso *Isolator) MaterializeBatch(packs []wire.Pack, opts ValidateOptions) ([]MaterializeResult, error) {
	opts.RequireAssetBlobs = true

	// Validate on a staged lineage copy so any disk error leaves iso.lineage clean.
	stagedLineage := iso.lineage.clone()
	artifacts, err := stagedLineage.stageAndValidateBatch(packs, opts)
	if err != nil {
		return nil, err
	}

	// Load existing mutable indexes (or initialize empty ones).
	candIdx, err := iso.loadCandidateIndex()
	if err != nil {
		return nil, err
	}
	gradIdx, err := iso.loadGraderItemIndex()
	if err != nil {
		return nil, err
	}

	assetMap := make(map[string]CandidateAssetEntry, len(candIdx.Assets))
	for _, a := range candIdx.Assets {
		assetMap[a.SHA256] = a
	}

	results := make([]MaterializeResult, 0, len(artifacts))
	for _, art := range artifacts {
		// 1. Write Candidate root blobs (packets + candidate-visible assets only).
		if err := writeFilePrivateInRoot(iso.candRoot, "packets/"+art.pack.Case.PacketSHA+".json", art.packetBytes, true); err != nil {
			return nil, fmt.Errorf("write candidate packet: %w", err)
		}
		sibSHAs := make([]string, 0, len(art.siblingPackets))
		for sibSHA := range art.siblingPackets {
			sibSHAs = append(sibSHAs, sibSHA)
		}
		slices.Sort(sibSHAs)
		for _, sibSHA := range sibSHAs {
			if err := writeFilePrivateInRoot(iso.candRoot, "packets/"+sibSHA+".json", art.siblingPackets[sibSHA], true); err != nil {
				return nil, fmt.Errorf("write candidate sibling packet: %w", err)
			}
		}
		candAssetSHAs := make([]string, 0, len(art.candidateAsset))
		for assetSHA := range art.candidateAsset {
			candAssetSHAs = append(candAssetSHAs, assetSHA)
		}
		slices.Sort(candAssetSHAs)
		for _, assetSHA := range candAssetSHAs {
			ref := art.candidateAsset[assetSHA]
			blob, ok := art.assetBlobs[assetSHA]
			if !ok {
				return nil, fmt.Errorf("%w: missing candidate asset blob %s", ErrAssetMissing, assetSHA)
			}
			if err := writeFilePrivateInRoot(iso.candRoot, "assets/"+assetSHA, blob, true); err != nil {
				return nil, fmt.Errorf("write candidate asset %s: %w", assetSHA, err)
			}
			assetMap[assetSHA] = CandidateAssetEntry{
				SHA256:    ref.SHA256,
				ByteLen:   ref.ByteLen,
				MediaType: ref.MediaType,
			}
		}

		// 2. Write Grader root oracle blob.
		if err := writeFilePrivateInRoot(iso.gradRoot, "oracles/"+art.pack.Case.OracleSHA+".json", art.oracleBytes, true); err != nil {
			return nil, fmt.Errorf("write grader oracle: %w", err)
		}

		// 3. Write per-binding GraderBinding and JoinRecord files.
		controlIDs := slices.Clone(art.pack.Case.Controls)
		slices.Sort(controlIDs)
		if controlIDs == nil {
			controlIDs = []string{}
		}

		for _, b := range art.bindings {
			// Update candidate index (opaque item_key -> packet_sha only).
			if prevSHA, exists := candIdx.Items[b.ItemKey]; exists && prevSHA != b.PacketSHA {
				return nil, fmt.Errorf("%w: candidate index item_key %q mapped to %s != %s", ErrDuplicateBinding, b.ItemKey, prevSHA, b.PacketSHA)
			}
			candIdx.Items[b.ItemKey] = b.PacketSHA

			// Write GraderBinding.
			gb := GraderBinding{
				Kind:         KindGraderBinding,
				BindingID:    b.BindingID,
				ItemKey:      b.ItemKey,
				PacketSHA:    b.PacketSHA,
				OracleSHA:    b.OracleSHA,
				RubricSHA:    b.RubricSHA,
				ToolchainSHA: b.ToolchainSHA,
				AnswerKind:   b.AnswerKind,
				Condition:    b.Condition,
				IsSibling:    b.IsSibling,
			}
			gbBytes, err := wire.CanonicalMarshal(gb)
			if err != nil {
				return nil, fmt.Errorf("marshal grader binding: %w", err)
			}
			if err := writeFilePrivateInRoot(iso.gradRoot, "bindings/"+b.BindingID+".json", gbBytes, true); err != nil {
				return nil, fmt.Errorf("write grader binding: %w", err)
			}

			// Update GraderItemIndex.
			entry, exists := gradIdx.Items[b.ItemKey]
			if exists {
				if entry.PacketSHA != b.PacketSHA || entry.OracleSHA != b.OracleSHA {
					return nil, fmt.Errorf("%w: grader index collision on item_key %q", ErrDuplicateBinding, b.ItemKey)
				}
			} else {
				entry = GraderItemEntry{
					ItemKey:    b.ItemKey,
					PacketSHA:  b.PacketSHA,
					OracleSHA:  b.OracleSHA,
					BindingIDs: []string{},
				}
			}
			if !slices.Contains(entry.BindingIDs, b.BindingID) {
				entry.BindingIDs = append(entry.BindingIDs, b.BindingID)
				slices.Sort(entry.BindingIDs)
			}
			gradIdx.Items[b.ItemKey] = entry

			// Write JoinRecord.
			jr := JoinRecord{
				Kind:              KindJoinRecord,
				BindingID:         b.BindingID,
				CaseID:            b.CaseID,
				FamilyID:          b.FamilyID,
				Split:             b.Split,
				VariantID:         b.VariantID,
				Condition:         b.Condition,
				IsSibling:         b.IsSibling,
				ChangedAssumption: b.ChangedAssumption,
				Invariant:         b.Invariant,
				ItemKey:           b.ItemKey,
				PacketSHA:         b.PacketSHA,
				OracleSHA:         b.OracleSHA,
				PacketHandle:      b.PacketHandle,
				OracleHandle:      b.OracleHandle,
				RubricSHA:         b.RubricSHA,
				GeneratorSHA:      b.GeneratorSHA,
				ToolchainSHA:      b.ToolchainSHA,
				LimitID:           b.LimitID,
				AnswerKind:        b.AnswerKind,
				ControlIDs:        controlIDs,
			}
			jrBytes, err := wire.CanonicalMarshal(jr)
			if err != nil {
				return nil, fmt.Errorf("marshal join record: %w", err)
			}
			if err := writeFilePrivateInRoot(iso.joinRoot, "records/"+b.BindingID+".json", jrBytes, true); err != nil {
				return nil, fmt.Errorf("write join record: %w", err)
			}
		}

		// 4. Write ControlBundle exclusively in Join root.
		ctrls := slices.Clone(art.pack.Controls)
		if ctrls == nil {
			ctrls = []wire.ControlFixture{}
		}
		slices.SortFunc(ctrls, func(a, b wire.ControlFixture) int {
			return strings.Compare(a.ControlID, b.ControlID)
		})
		cb := ControlBundle{
			Kind:     KindControlBundle,
			CaseID:   art.pack.Case.ID,
			FamilyID: art.pack.Case.FamilyID,
			Controls: ctrls,
		}
		cbBytes, err := wire.CanonicalMarshal(cb)
		if err != nil {
			return nil, fmt.Errorf("marshal control bundle: %w", err)
		}
		if err := writeFilePrivateInRoot(iso.joinRoot, "controls/"+art.pack.Case.ID+".json", cbBytes, true); err != nil {
			return nil, fmt.Errorf("write control bundle: %w", err)
		}

		results = append(results, MaterializeResult{
			CaseID:    art.pack.Case.ID,
			FamilyID:  art.pack.Case.FamilyID,
			Split:     art.pack.Case.Split,
			PacketSHA: art.pack.Case.PacketSHA,
			OracleSHA: art.pack.Case.OracleSHA,
			Bindings:  slices.Clone(art.bindings),
		})
	}

	// Persist sorted deterministic indexes across all three roots.
	candIdx.Assets = make([]CandidateAssetEntry, 0, len(assetMap))
	for _, a := range assetMap {
		candIdx.Assets = append(candIdx.Assets, a)
	}
	slices.SortFunc(candIdx.Assets, func(a, b CandidateAssetEntry) int {
		return strings.Compare(a.SHA256, b.SHA256)
	})
	candIdxBytes, err := wire.CanonicalMarshal(candIdx)
	if err != nil {
		return nil, fmt.Errorf("marshal candidate index: %w", err)
	}
	if err := writeFilePrivateInRoot(iso.candRoot, "index.json", candIdxBytes, false); err != nil {
		return nil, fmt.Errorf("write candidate index: %w", err)
	}

	gradIdxBytes, err := wire.CanonicalMarshal(gradIdx)
	if err != nil {
		return nil, fmt.Errorf("marshal grader index: %w", err)
	}
	if err := writeFilePrivateInRoot(iso.gradRoot, "item_index.json", gradIdxBytes, false); err != nil {
		return nil, fmt.Errorf("write grader index: %w", err)
	}

	splitsTbl := FamilySplitTable{
		Kind:   KindFamilySplits,
		Splits: stagedLineage.FamilySplits(),
	}
	splitsBytes, err := wire.CanonicalMarshal(splitsTbl)
	if err != nil {
		return nil, fmt.Errorf("marshal family_splits: %w", err)
	}
	if err := writeFilePrivateInRoot(iso.joinRoot, "family_splits.json", splitsBytes, false); err != nil {
		return nil, fmt.Errorf("write family_splits: %w", err)
	}

	iso.lineage.copyFrom(stagedLineage)
	return results, nil
}

func (iso *Isolator) loadCandidateIndex() (CandidateIndex, error) {
	if _, err := iso.candRoot.Lstat("index.json"); errors.Is(err, fs.ErrNotExist) {
		return CandidateIndex{
			Kind:   KindCandidateIndex,
			Items:  map[string]string{},
			Assets: []CandidateAssetEntry{},
		}, nil
	} else if err != nil {
		return CandidateIndex{}, err
	}
	raw, err := readFileBoundedFromRoot(iso.candRoot, "index.json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return CandidateIndex{}, err
	}
	var idx CandidateIndex
	if err := wire.DecodeStrictValue(raw, &idx); err != nil {
		return CandidateIndex{}, fmt.Errorf("decode candidate index: %w", err)
	}
	if idx.Kind != KindCandidateIndex {
		return CandidateIndex{}, fmt.Errorf("invalid candidate index kind %q", idx.Kind)
	}
	return idx, nil
}

func (iso *Isolator) loadGraderItemIndex() (GraderItemIndex, error) {
	if _, err := iso.gradRoot.Lstat("item_index.json"); errors.Is(err, fs.ErrNotExist) {
		return GraderItemIndex{
			Kind:  KindGraderItemIndex,
			Items: map[string]GraderItemEntry{},
		}, nil
	} else if err != nil {
		return GraderItemIndex{}, err
	}
	raw, err := readFileBoundedFromRoot(iso.gradRoot, "item_index.json", wire.MaxRecordBytes, wire.ErrRecordTooLarge, true)
	if err != nil {
		return GraderItemIndex{}, err
	}
	var idx GraderItemIndex
	if err := wire.DecodeStrictValue(raw, &idx); err != nil {
		return GraderItemIndex{}, fmt.Errorf("decode grader item_index: %w", err)
	}
	if idx.Kind != KindGraderItemIndex {
		return GraderItemIndex{}, fmt.Errorf("invalid grader item_index kind %q", idx.Kind)
	}
	return idx, nil
}

func joinRecordToBinding(rec JoinRecord) Binding {
	return Binding{
		BindingID:         rec.BindingID,
		CaseID:            rec.CaseID,
		FamilyID:          rec.FamilyID,
		Split:             rec.Split,
		VariantID:         rec.VariantID,
		Condition:         rec.Condition,
		IsSibling:         rec.IsSibling,
		ChangedAssumption: rec.ChangedAssumption,
		Invariant:         rec.Invariant,
		ItemKey:           rec.ItemKey,
		PacketSHA:         rec.PacketSHA,
		OracleSHA:         rec.OracleSHA,
		PacketHandle:      rec.PacketHandle,
		OracleHandle:      rec.OracleHandle,
		RubricSHA:         rec.RubricSHA,
		GeneratorSHA:      rec.GeneratorSHA,
		ToolchainSHA:      rec.ToolchainSHA,
		LimitID:           rec.LimitID,
		AnswerKind:        rec.AnswerKind,
	}
}
