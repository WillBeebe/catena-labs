package main

import (
	"fmt"
	"slices"
	"sync"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/registry"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// SuiteSmoke is the frozen D06/D10 A01-only calibration smoke suite.
	SuiteSmoke = registry.SuiteSmoke

	// SuiteQ0 is the full 70-root Q0 calibration suite (15 explicit shards).
	SuiteQ0 = registry.SuiteQ0

	// Fixed deterministic protocol freeze timestamp (UTC 2024-12-27T16:00:00Z).
	smokeFreezeTimeNS int64 = 1735315200000000000
)

type suiteLoader func() (*registry.Catalog, *registry.CoverageReport, error)

// Registry holds explicitly registered evaluation suite loaders backed by
// internal/registry. Suites are loaded and validated lazily on first access so
// smoke invocations stay fast and zero init() self-registration is used.
type Registry struct {
	mu       sync.Mutex
	loaders  map[string]suiteLoader
	catalogs map[string]*registry.Catalog
	coverage map[string]*registry.CoverageReport
	digests  map[string]string
}

// NewRegistry constructs the explicit D17 CLI registry supporting both smoke and q0.
func NewRegistry() *Registry {
	return &Registry{
		loaders: map[string]suiteLoader{
			SuiteSmoke: loadSmokeSuite,
			SuiteQ0:    loadQ0Suite,
		},
		catalogs: make(map[string]*registry.Catalog),
		coverage: make(map[string]*registry.CoverageReport),
		digests:  make(map[string]string),
	}
}

// NewSmokeRegistry constructs an explicit registry containing only the smoke suite (A01).
func NewSmokeRegistry() *Registry {
	return &Registry{
		loaders: map[string]suiteLoader{
			SuiteSmoke: loadSmokeSuite,
		},
		catalogs: make(map[string]*registry.Catalog),
		coverage: make(map[string]*registry.CoverageReport),
		digests:  make(map[string]string),
	}
}

func loadSmokeSuite() (*registry.Catalog, *registry.CoverageReport, error) {
	cat, err := registry.NewSmoke()
	if err != nil {
		return nil, nil, err
	}
	return cat, nil, nil
}

func loadQ0Suite() (*registry.Catalog, *registry.CoverageReport, error) {
	cat, rep, err := registry.NewQ0()
	if err != nil {
		return nil, nil, err
	}
	return cat, &rep, nil
}

// SuiteNames returns sorted registered suite names.
func (r *Registry) SuiteNames() []string {
	names := make([]string, 0, len(r.loaders))
	for k := range r.loaders {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

// Catalog returns the validated registry.Catalog (and optional CoverageReport) for suite.
func (r *Registry) Catalog(suite string) (*registry.Catalog, *registry.CoverageReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cat, ok := r.catalogs[suite]; ok {
		return cat, r.coverage[suite], nil
	}
	loader, ok := r.loaders[suite]
	if !ok {
		return nil, nil, fmt.Errorf("%w: %q (registered: %v)", registry.ErrUnknownSuite, suite, r.SuiteNames())
	}
	cat, cov, err := loader()
	if err != nil {
		return nil, nil, err
	}
	// Preserve the frozen D10 inline slice SHA-256 for smoke; use the bounded
	// two-level per-pack manifest digest ("decathlon/suite-digest/v1") for q0
	// (70 packs total 2,846,565 bytes > wire.MaxRecordBytes).
	var digest string
	if suite == SuiteSmoke {
		digest, err = wire.CanonicalSHA256(cat.Registry.AllPacks())
		if err != nil {
			return nil, nil, fmt.Errorf("smoke suite digest: %w", err)
		}
	} else {
		digest = cat.SuiteDigest()
	}
	r.catalogs[suite] = cat
	r.coverage[suite] = cov
	r.digests[suite] = digest
	return cat, cov, nil
}

// Packs returns the registered packs for suite sorted by Case.ID.
func (r *Registry) Packs(suite string) ([]wire.Pack, error) {
	cat, _, err := r.Catalog(suite)
	if err != nil {
		return nil, err
	}
	return cat.Registry.AllPacks(), nil
}

// GraderFor routes strictly by caseID to the registered wire.Domain grader in suite.
func (r *Registry) GraderFor(suite, caseID string) (wire.Domain, error) {
	cat, _, err := r.Catalog(suite)
	if err != nil {
		return nil, err
	}
	g, ok := cat.Registry.GraderFor(caseID)
	if !ok || g == nil {
		return nil, fmt.Errorf("no grader registered for case %q in suite %q", caseID, suite)
	}
	return g, nil
}

// PackByCaseID finds a registered pack in suite by its Case.ID.
func (r *Registry) PackByCaseID(suite, caseID string) (wire.Pack, error) {
	cat, _, err := r.Catalog(suite)
	if err != nil {
		return wire.Pack{}, err
	}
	p, ok := cat.Registry.Case(caseID)
	if !ok {
		return wire.Pack{}, fmt.Errorf("case %q not found in suite %q", caseID, suite)
	}
	return p, nil
}

// SuiteDigest returns the deterministic canonical SHA-256 for suite.
func (r *Registry) SuiteDigest(suite string) (string, error) {
	if _, _, err := r.Catalog(suite); err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.digests[suite], nil
}

// ToolPinsFor constructs the deterministic tool pin map for suite reports.
// For smoke, preserves the exact D09/D10 pin map for byte-level parity.
func (r *Registry) ToolPinsFor(suite string) (map[string]string, error) {
	pins := map[string]string{
		"fixture_playback": wire.DigestBytes([]byte("fixture_playback_v1")),
	}
	if suite == SuiteSmoke {
		return pins, nil
	}
	cat, _, err := r.Catalog(suite)
	if err != nil {
		return nil, err
	}
	for _, sh := range cat.Shards() {
		pins["grader_"+sh.ID] = wire.DigestBytes([]byte(sh.GraderRevision))
	}
	return pins, nil
}

// BuildProtocol constructs a deterministic frozen wire.Protocol for the given suite and seed.
// For smoke, preserves exact D09/D10 fields for byte-level parity.
func (r *Registry) BuildProtocol(suite string, seed uint64, arms []string) (wire.Protocol, string, error) {
	cat, _, err := r.Catalog(suite)
	if err != nil {
		return wire.Protocol{}, "", err
	}
	packs := cat.Registry.AllPacks()
	suiteSHA, err := r.SuiteDigest(suite)
	if err != nil {
		return wire.Protocol{}, "", err
	}

	splitRegistry := make(map[string]string, len(packs))
	costUnitSet := make(map[string]bool)
	for _, p := range packs {
		splitRegistry[p.Case.FamilyID] = p.Case.Split
		for bucket := range p.Packet.Limit.BucketReservations {
			costUnitSet[bucket] = true
		}
		for _, cf := range p.Controls {
			if cf.SiblingPacket != nil {
				for bucket := range cf.SiblingPacket.Limit.BucketReservations {
					costUnitSet[bucket] = true
				}
			}
		}
	}
	costUnits := make([]string, 0, len(costUnitSet))
	for u := range costUnitSet {
		costUnits = append(costUnits, u)
	}
	slices.Sort(costUnits)
	if len(costUnits) == 0 {
		costUnits = []string{"fixture_tokens"}
	}

	sortedArms := slices.Clone(arms)
	slices.Sort(sortedArms)
	rosterSHA, err := wire.CanonicalSHA256(sortedArms)
	if err != nil {
		return wire.Protocol{}, "", fmt.Errorf("hash treatment roster: %w", err)
	}

	sourceRev := fmt.Sprintf("decathlon_%s_v1", suite)
	hypothesis := fmt.Sprintf("%s_controls_match_expected_outcomes", suite)
	approver := fmt.Sprintf("offline_%s_harness", suite)
	graderVersion := ""
	if suite == SuiteSmoke {
		hypothesis = "smoke_a01_controls_match_expected_outcomes"
		graderVersion = cat.GraderRevisionFor(registry.SmokeCaseID)
	} else {
		revSHA, err := cat.GraderRevisionDigest()
		if err != nil {
			return wire.Protocol{}, "", fmt.Errorf("grader revision digest: %w", err)
		}
		graderVersion = suite + "_v1_" + revSHA
	}

	proto := wire.Protocol{
		Kind:                  wire.KindProtocol,
		ID:                    fmt.Sprintf("proto_%s_v1", suite),
		Suite:                 suite,
		SourceRevision:        sourceRev,
		SourceDigest:          suiteSHA,
		SplitRegistry:         splitRegistry,
		TreatmentRosterDigest: rosterSHA,
		IdentityRevision:      "neutral_fixture_v1",
		PolicyRevision:        "decathlon_policy_v1",
		PolicySHA:             policy.PolicySourceSHA256(),
		Tools:                 []string{"fixture_playback"},
		ModelEffortPolicy:     "fixture_only_standard",
		CostUnits:             costUnits,
		Hypotheses:            []string{hypothesis},
		Contrasts:             []string{},
		Thresholds:            map[string]int64{"pass_bp": 8000},
		StoppingRules:         []string{"complete_all_frozen_slots"},
		SampleTarget:          int64(len(packs)),
		RandomizationSeed:     seed,
		GraderVersion:         graderVersion,
		FreezeTimeUnixNS:      smokeFreezeTimeNS,
		Approvers:             []string{approver},
	}
	if err := proto.Validate(); err != nil {
		return wire.Protocol{}, "", fmt.Errorf("invalid protocol: %w", err)
	}
	return proto, suiteSHA, nil
}
