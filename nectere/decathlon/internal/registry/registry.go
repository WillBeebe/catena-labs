// Package registry provides the explicit, init-free suite and shard registry
// for the offline Catena Model Decathlon evaluation lab (D16 · Coverage70).
//
// No domain shard self-registers via init(). Callers obtain the frozen D06/D10
// smoke suite (A01) or the full 70-root Q0 calibration suite (15 explicit
// shards across 7 domains) through NewSmoke, NewQ0, or Build.
package registry

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	agreeadv "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/advanced"
	agreebasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/basic"
	agreesmoke "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/smoke"
	readadv "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_read/advanced"
	readbasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_read/basic"
	writeadv "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/advanced"
	writebasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic"
	graphadv "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/graph/advanced"
	graphbasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/graph/basic"
	mladv "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/ml/advanced"
	mlbasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/ml/basic"
	sysadv "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/systems/advanced"
	sysbasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/systems/basic"
	uxadv "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/ux/advanced"
	uxbasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/ux/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// SuiteSmoke is the frozen D06/D10 A01-only calibration smoke suite.
	SuiteSmoke = "smoke"

	// SuiteQ0 is the full 70-root Q0 calibration suite (D06 smoke + 14 shards).
	SuiteQ0 = "q0"

	// SmokeShardID identifies the frozen D06/D10 agreement smoke shard.
	SmokeShardID = "d06_agreement_smoke"

	// SmokeCaseID is the frozen A01 smoke root included in both smoke and q0.
	SmokeCaseID = "a01"

	// FrozenD10SmokeInlineSHA is the pinned D10 inline canonical SHA-256 of the
	// B6+B7 hardened single-pack A01 smoke slice.
	FrozenD10SmokeInlineSHA = "3c5f848ffc95e00c9005a323a07f51704d7ff0d59b965c1d8c0a6a2fc312851d"

	// ExpectedQ0ShardCount is the exact number of explicit shards in SuiteQ0 (1 smoke + 14 Wave 5).
	ExpectedQ0ShardCount = 15

	// ExpectedQ0Roots is the exact number of independent root families in SuiteQ0.
	ExpectedQ0Roots = 70

	// ExpectedQ0CaseConditions is the exact number of (case, condition) bindings in SuiteQ0
	// (5 domains x 10 x 1 base + 2 Fari domains x 10 x 2 cold/grounded = 90).
	ExpectedQ0CaseConditions = 90

	// MinQ0ConditionControls is the minimum total condition-level control runs (90 x 3 = 270).
	MinQ0ConditionControls = 270

	// MinControlsPerCondition is the minimum control runs per (case, condition) binding.
	MinControlsPerCondition = 3
)

// Sentinel errors returned when registry construction or coverage verification fails.
var (
	ErrInvalidShard     = errors.New("registry: invalid shard specification")
	ErrDuplicateShard   = errors.New("registry: duplicate shard id")
	ErrDuplicateFamily  = errors.New("registry: duplicate family id")
	ErrDuplicateCase    = errors.New("registry: duplicate case id")
	ErrDuplicateBinding = errors.New("registry: duplicate handle, item_key, or control id")
	ErrMissingFamily    = errors.New("registry: missing required case or family")
	ErrUnexpectedCase   = errors.New("registry: unexpected case id")
	ErrCoverageMismatch = errors.New("registry: coverage invariant mismatch")
	ErrUnknownSuite     = errors.New("registry: unknown suite")
)

// ShardSpec binds an explicit shard identifier, expected domain, pinned grader
// revision, and wire.Shard constructor with zero init() self-registration.
type ShardSpec struct {
	ID             string
	Domain         string
	GraderRevision string
	Shard          wire.Shard
}

// ShardSummary records deterministic provenance for one registered shard.
type ShardSummary struct {
	ID             string   `json:"id"`
	Domain         string   `json:"domain"`
	GraderRevision string   `json:"grader_revision"`
	CaseIDs        []string `json:"case_ids"`
	CaseCount      int      `json:"case_count"`
}

// Catalog holds an explicit validated wire.Registry alongside shard metadata.
type Catalog struct {
	Suite           string
	Registry        *wire.Registry
	shards          []ShardSummary
	shardByCase     map[string]string
	graderRevByCase map[string]string
	suiteSHA        string
}

// SmokeShards returns a fresh slice containing the frozen D06/D10 smoke shard (A01).
func SmokeShards() []ShardSpec {
	return []ShardSpec{
		{
			ID:             SmokeShardID,
			Domain:         wire.DomainAgreement,
			GraderRevision: agreesmoke.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: agreesmoke.Cases, GraderFn: agreesmoke.Grader},
		},
	}
}

// Q0Shards returns a fresh slice containing all 15 explicit Q0 calibration shards:
// D06/D10 agreement/smoke plus all 14 basic/advanced shards (G1–G2, A1–A2, R1–R2,
// W1–W2, U1–U2, S1–S2, M1–M2).
func Q0Shards() []ShardSpec {
	return []ShardSpec{
		{
			ID:             SmokeShardID,
			Domain:         wire.DomainAgreement,
			GraderRevision: agreesmoke.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: agreesmoke.Cases, GraderFn: agreesmoke.Grader},
		},
		{
			ID:             "a1_agreement_basic",
			Domain:         wire.DomainAgreement,
			GraderRevision: agreebasic.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: agreebasic.Cases, GraderFn: agreebasic.Grader},
		},
		{
			ID:             "a2_agreement_advanced",
			Domain:         wire.DomainAgreement,
			GraderRevision: agreeadv.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: agreeadv.Cases, GraderFn: agreeadv.Grader},
		},
		{
			ID:             "g1_graph_basic",
			Domain:         wire.DomainGraph,
			GraderRevision: graphbasic.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: graphbasic.Cases, GraderFn: graphbasic.Grader},
		},
		{
			ID:             "g2_graph_advanced",
			Domain:         wire.DomainGraph,
			GraderRevision: graphadv.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: graphadv.Cases, GraderFn: graphadv.Grader},
		},
		{
			ID:             "m1_ml_basic",
			Domain:         wire.DomainML,
			GraderRevision: mlbasic.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: mlbasic.Cases, GraderFn: mlbasic.Grader},
		},
		{
			ID:             "m2_ml_advanced",
			Domain:         wire.DomainML,
			GraderRevision: mladv.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: mladv.Cases, GraderFn: mladv.Grader},
		},
		{
			ID:             "r1_fari_read_basic",
			Domain:         wire.DomainFariRead,
			GraderRevision: readbasic.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: readbasic.Cases, GraderFn: readbasic.Grader},
		},
		{
			ID:             "r2_fari_read_advanced",
			Domain:         wire.DomainFariRead,
			GraderRevision: readadv.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: readadv.Cases, GraderFn: readadv.Grader},
		},
		{
			ID:             "s1_systems_basic",
			Domain:         wire.DomainSystems,
			GraderRevision: sysbasic.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: sysbasic.Cases, GraderFn: sysbasic.Grader},
		},
		{
			ID:             "s2_systems_advanced",
			Domain:         wire.DomainSystems,
			GraderRevision: sysadv.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: sysadv.Cases, GraderFn: sysadv.Grader},
		},
		{
			ID:             "u1_ux_basic",
			Domain:         wire.DomainUX,
			GraderRevision: uxbasic.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: uxbasic.Cases, GraderFn: uxbasic.Grader},
		},
		{
			ID:             "u2_ux_advanced",
			Domain:         wire.DomainUX,
			GraderRevision: uxadv.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: uxadv.Cases, GraderFn: uxadv.Grader},
		},
		{
			ID:             "w1_fari_write_basic",
			Domain:         wire.DomainFariWrite,
			GraderRevision: writebasic.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: writebasic.Cases, GraderFn: writebasic.Grader},
		},
		{
			ID:             "w2_fari_write_advanced",
			Domain:         wire.DomainFariWrite,
			GraderRevision: writeadv.GraderRevision,
			Shard:          wire.ShardFuncs{CasesFn: writeadv.Cases, GraderFn: writeadv.Grader},
		},
	}
}

// NewSuite constructs and validates the named suite ("smoke" or "q0").
func NewSuite(suite string) (*Catalog, error) {
	switch suite {
	case SuiteSmoke:
		return NewSmoke()
	case SuiteQ0:
		cat, _, err := NewQ0()
		return cat, err
	default:
		return nil, fmt.Errorf("%w: %q (supported: %s, %s)", ErrUnknownSuite, suite, SuiteSmoke, SuiteQ0)
	}
}

// SuiteNames returns the sorted list of supported named suites.
func SuiteNames() []string {
	return []string{SuiteQ0, SuiteSmoke}
}

// NewSmoke constructs and validates the frozen D06/D10 smoke suite (A01 only),
// enforcing groundeddocs external asset availability when referenced.
func NewSmoke() (*Catalog, error) {
	cat, err := buildWithOptions(SuiteSmoke, SmokeShards(), fixture.ValidateOptions{
		Assets:            groundeddocs.Assets(),
		RequireAssetBlobs: true,
	})
	if err != nil {
		return nil, err
	}
	a01, ok := cat.Registry.Case(SmokeCaseID)
	if !ok || len(cat.Registry.CaseIDs()) != 1 {
		return nil, fmt.Errorf("%w: smoke suite must contain only %q, got %v", ErrCoverageMismatch, SmokeCaseID, cat.Registry.CaseIDs())
	}
	if err := verifyFrozenSmokeA01(a01); err != nil {
		return nil, err
	}
	return cat, nil
}

// NewQ0 constructs, cross-validates, and verifies the full 70-root Q0 suite,
// including the frozen D06/D10 A01 smoke pack, all 14 Wave 5 shards, and
// embedded groundeddocs asset verification.
func NewQ0() (*Catalog, CoverageReport, error) {
	specs := Q0Shards()
	if len(specs) != ExpectedQ0ShardCount {
		return nil, CoverageReport{}, fmt.Errorf("%w: expected %d Q0 shards, got %d", ErrCoverageMismatch, ExpectedQ0ShardCount, len(specs))
	}
	cat, err := buildWithOptions(SuiteQ0, specs, fixture.ValidateOptions{
		Assets:            groundeddocs.Assets(),
		RequireAssetBlobs: true,
	})
	if err != nil {
		return nil, CoverageReport{}, err
	}
	if cat.ShardIDFor(SmokeCaseID) != SmokeShardID {
		return nil, CoverageReport{}, fmt.Errorf("%w: %q must be owned by %q, got %q", ErrCoverageMismatch, SmokeCaseID, SmokeShardID, cat.ShardIDFor(SmokeCaseID))
	}
	if cat.GraderRevisionFor(SmokeCaseID) != agreesmoke.GraderRevision {
		return nil, CoverageReport{}, fmt.Errorf("%w: %q grader revision %q != %q", ErrCoverageMismatch, SmokeCaseID, cat.GraderRevisionFor(SmokeCaseID), agreesmoke.GraderRevision)
	}
	report, err := VerifyCoverage(cat.Registry, DefaultQ0CoverageOptions())
	if err != nil {
		return nil, CoverageReport{}, err
	}
	a01, _ := cat.Registry.Case(SmokeCaseID)
	if err := verifyFrozenSmokeA01(a01); err != nil {
		return nil, CoverageReport{}, err
	}
	return cat, report, nil
}

func verifyFrozenSmokeA01(a01 wire.Pack) error {
	if a01.Case.FamilyID != wire.A01FamilyID {
		return fmt.Errorf("%w: smoke case %q family_id %q != %q", ErrMissingFamily, SmokeCaseID, a01.Case.FamilyID, wire.A01FamilyID)
	}
	inlineSHA, err := wire.CanonicalSHA256([]wire.Pack{a01})
	if err != nil {
		return fmt.Errorf("registry smoke digest: %w", err)
	}
	if inlineSHA != FrozenD10SmokeInlineSHA {
		return fmt.Errorf("%w: frozen D10 smoke digest %s != %s", ErrCoverageMismatch, inlineSHA, FrozenD10SmokeInlineSHA)
	}
	return nil
}

// Build validates and explicitly registers the provided shard specs into a fresh
// wire.Registry, enforcing unique shard IDs, domain agreement, unique case and
// family IDs, and cross-pack fixture/lineage invariants via fixture.ValidatePacks.
func Build(suite string, specs []ShardSpec) (*Catalog, error) {
	return buildWithOptions(suite, specs, fixture.ValidateOptions{})
}

func buildWithOptions(suite string, specs []ShardSpec, opts fixture.ValidateOptions) (*Catalog, error) {
	if strings.TrimSpace(suite) == "" {
		return nil, fmt.Errorf("%w: empty suite name", ErrInvalidShard)
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("%w: no shards supplied for suite %q", ErrInvalidShard, suite)
	}

	validDomains := wire.ValidDomains()
	reg := wire.NewRegistry()
	seenShards := make(map[string]bool, len(specs))
	seenCases := make(map[string]string, ExpectedQ0Roots)
	seenFamilies := make(map[string]string, ExpectedQ0Roots)
	shardByCase := make(map[string]string, ExpectedQ0Roots)
	graderRevByCase := make(map[string]string, ExpectedQ0Roots)
	summaries := make([]ShardSummary, 0, len(specs))

	for _, sp := range specs {
		if err := wire.ValidateID(sp.ID); err != nil {
			return nil, fmt.Errorf("%w: shard id %q: %v", ErrInvalidShard, sp.ID, err)
		}
		if seenShards[sp.ID] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateShard, sp.ID)
		}
		if !slices.Contains(validDomains, sp.Domain) {
			return nil, fmt.Errorf("%w: shard %q invalid domain %q", ErrInvalidShard, sp.ID, sp.Domain)
		}
		if strings.TrimSpace(sp.GraderRevision) == "" {
			return nil, fmt.Errorf("%w: shard %q empty grader_revision", ErrInvalidShard, sp.ID)
		}
		if sp.Shard == nil {
			return nil, fmt.Errorf("%w: shard %q is nil", ErrInvalidShard, sp.ID)
		}
		grader := sp.Shard.Grader()
		if grader == nil {
			return nil, fmt.Errorf("%w: shard %q returned nil grader", ErrInvalidShard, sp.ID)
		}
		if grader.ID() != sp.Domain {
			return nil, fmt.Errorf("%w: shard %q grader.ID()=%q != declared domain %q", ErrInvalidShard, sp.ID, grader.ID(), sp.Domain)
		}
		packs := sp.Shard.Cases()
		if len(packs) == 0 {
			return nil, fmt.Errorf("%w: shard %q returned 0 packs", ErrInvalidShard, sp.ID)
		}

		shardCaseIDs := make([]string, 0, len(packs))
		for _, p := range packs {
			if strings.TrimSpace(p.Case.ID) == "" || strings.TrimSpace(p.Case.FamilyID) == "" {
				return nil, fmt.Errorf("%w: shard %q pack missing case_id %q or family_id %q", ErrMissingFamily, sp.ID, p.Case.ID, p.Case.FamilyID)
			}
			if p.Case.Domain != sp.Domain {
				return nil, fmt.Errorf("%w: shard %q pack %q domain %q != %q", ErrInvalidShard, sp.ID, p.Case.ID, p.Case.Domain, sp.Domain)
			}
			if prev, dup := seenCases[p.Case.ID]; dup {
				return nil, fmt.Errorf("%w: case %q in both %q and %q", ErrDuplicateCase, p.Case.ID, prev, sp.ID)
			}
			if prev, dup := seenFamilies[p.Case.FamilyID]; dup {
				return nil, fmt.Errorf("%w: family %q shared by %q and %q", ErrDuplicateFamily, p.Case.FamilyID, prev, p.Case.ID)
			}
			seenCases[p.Case.ID] = sp.ID
			seenFamilies[p.Case.FamilyID] = p.Case.ID
			shardCaseIDs = append(shardCaseIDs, p.Case.ID)
			shardByCase[p.Case.ID] = sp.ID
			graderRevByCase[p.Case.ID] = sp.GraderRevision
		}
		if err := reg.Register(packs, grader); err != nil {
			return nil, fmt.Errorf("registry shard %q: %w", sp.ID, err)
		}
		slices.Sort(shardCaseIDs)
		seenShards[sp.ID] = true
		summaries = append(summaries, ShardSummary{
			ID:             sp.ID,
			Domain:         sp.Domain,
			GraderRevision: sp.GraderRevision,
			CaseIDs:        shardCaseIDs,
			CaseCount:      len(shardCaseIDs),
		})
	}

	if err := reg.VerifyUnique(); err != nil {
		return nil, err
	}

	allPacks := reg.AllPacks()
	splitReg := make(map[string]string, len(allPacks))
	for _, p := range allPacks {
		splitReg[p.Case.FamilyID] = p.Case.Split
	}
	opts.SplitRegistry = splitReg
	if _, err := fixture.ValidatePacks(allPacks, opts); err != nil {
		return nil, fmt.Errorf("registry suite %q fixture validation: %w", suite, err)
	}

	suiteSHA, err := ComputeSuiteDigest(allPacks)
	if err != nil {
		return nil, fmt.Errorf("registry suite %q digest: %w", suite, err)
	}
	slices.SortFunc(summaries, func(a, b ShardSummary) int {
		return cmp.Compare(a.ID, b.ID)
	})

	return &Catalog{
		Suite:           suite,
		Registry:        reg,
		shards:          summaries,
		shardByCase:     shardByCase,
		graderRevByCase: graderRevByCase,
		suiteSHA:        suiteSHA,
	}, nil
}

// Shards returns a fresh deep copy of the sorted registered shard summaries.
func (c *Catalog) Shards() []ShardSummary {
	out := make([]ShardSummary, len(c.shards))
	for i, sh := range c.shards {
		cp := sh
		cp.CaseIDs = slices.Clone(sh.CaseIDs)
		out[i] = cp
	}
	return out
}

type packDigestEntry struct {
	CaseID  string `json:"case_id"`
	PackSHA string `json:"pack_sha"`
}

// ComputeSuiteDigest computes a deterministic domain-separated SHA-256 over the
// canonical sorted per-pack SHA-256 manifest ("decathlon/suite-digest/v1").
// Hashing each pack individually keeps every wire.CanonicalSHA256 input
// strictly below wire.MaxRecordBytes (1 MiB) even for the multi-MiB Q0 suite.
// Duplicate Case.IDs are rejected so the digest is strictly order-independent.
func ComputeSuiteDigest(packs []wire.Pack) (string, error) {
	sorted := slices.Clone(packs)
	slices.SortFunc(sorted, func(a, b wire.Pack) int {
		return cmp.Compare(a.Case.ID, b.Case.ID)
	})
	entries := make([]packDigestEntry, len(sorted))
	for i, p := range sorted {
		if i > 0 && sorted[i-1].Case.ID == p.Case.ID {
			return "", fmt.Errorf("%w: %q", ErrDuplicateCase, p.Case.ID)
		}
		psha, err := wire.CanonicalSHA256(p)
		if err != nil {
			return "", fmt.Errorf("pack %q digest: %w", p.Case.ID, err)
		}
		entries[i] = packDigestEntry{CaseID: p.Case.ID, PackSHA: psha}
	}
	manifest := struct {
		Kind    string            `json:"kind"`
		Entries []packDigestEntry `json:"entries"`
	}{
		Kind:    "decathlon/suite-digest/v1",
		Entries: entries,
	}
	return wire.CanonicalSHA256(manifest)
}

// SuiteDigest returns the canonical SHA-256 over the sorted per-pack digest
// manifest for the catalog (computed via ComputeSuiteDigest).
func (c *Catalog) SuiteDigest() string {
	return c.suiteSHA
}

// ShardIDFor returns the owning shard ID for caseID, or "" if unknown.
func (c *Catalog) ShardIDFor(caseID string) string {
	return c.shardByCase[caseID]
}

// GraderRevisionFor returns the pinned grader revision for caseID, or "" if unknown.
func (c *Catalog) GraderRevisionFor(caseID string) string {
	return c.graderRevByCase[caseID]
}

// GraderRevisionDigest returns a deterministic SHA-256 over the sorted per-shard
// grader revisions in the catalog (useful for protocol pinning).
func (c *Catalog) GraderRevisionDigest() (string, error) {
	revs := make(map[string]string, len(c.shards))
	for _, sh := range c.shards {
		revs[sh.ID] = sh.GraderRevision
	}
	return wire.CanonicalSHA256(revs)
}
