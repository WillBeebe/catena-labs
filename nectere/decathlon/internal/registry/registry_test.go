package registry_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agreebasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/basic"
	agreesmoke "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/smoke"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/registry"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func clonePack(t *testing.T, p wire.Pack) wire.Pack {
	t.Helper()
	raw, err := wire.CanonicalMarshal(p)
	if err != nil {
		t.Fatalf("CanonicalMarshal pack: %v", err)
	}
	var cp wire.Pack
	if err := json.Unmarshal(raw, &cp); err != nil {
		t.Fatalf("Unmarshal pack clone: %v", err)
	}
	return cp
}

type noopDomain struct{ id string }

func (d noopDomain) ID() string                                { return d.id }
func (d noopDomain) Validate(wire.Pack) error                  { return nil }
func (d noopDomain) Grade(wire.GradeInput) (wire.Grade, error) { return wire.Grade{}, nil }

func TestCoverage70(t *testing.T) {
	smokeCat, err := registry.NewSmoke()
	if err != nil {
		t.Fatalf("NewSmoke failed: %v", err)
	}
	// Check the original inline smoke digest independently of the Q0 manifest.
	smokeInlineSHA, err := wire.CanonicalSHA256(smokeCat.Registry.AllPacks())
	if err != nil {
		t.Fatalf("smoke inline digest: %v", err)
	}
	if smokeInlineSHA != registry.FrozenD10SmokeInlineSHA {
		t.Fatalf("smoke inline pack digest = %s, want frozen D10 %s", smokeInlineSHA, registry.FrozenD10SmokeInlineSHA)
	}

	cat, rep, err := registry.NewQ0()
	if err != nil {
		t.Fatalf("NewQ0 failed: %v", err)
	}
	if rep.RootCount != 70 {
		t.Fatalf("RootCount = %d, want 70", rep.RootCount)
	}
	if rep.FamilyCount != 70 {
		t.Fatalf("FamilyCount = %d, want 70", rep.FamilyCount)
	}
	if rep.CaseConditionCount != 90 {
		t.Fatalf("CaseConditionCount = %d, want 90", rep.CaseConditionCount)
	}
	if rep.ControlRunCount < 270 {
		t.Fatalf("ControlRunCount = %d, want >= 270", rep.ControlRunCount)
	}
	if len(cat.Shards()) != 15 {
		t.Fatalf("len(Shards()) = %d, want 15", len(cat.Shards()))
	}
	// Verify distinct grader revisions across all 15 shards and defensive copy of Shards().
	seenRev := make(map[string]bool, 15)
	shCopy := cat.Shards()
	for _, sh := range shCopy {
		if seenRev[sh.GraderRevision] {
			t.Fatalf("duplicate grader revision %q", sh.GraderRevision)
		}
		seenRev[sh.GraderRevision] = true
	}
	shCopy[0].GraderRevision = "tampered"
	if cat.Shards()[0].GraderRevision == "tampered" {
		t.Fatal("Shards() did not return a defensive copy")
	}
	if !slices.Equal(rep.CaseIDs, registry.ExpectedQ0CaseIDs()) {
		t.Fatalf("CaseIDs mismatch")
	}

	repBytes, err := wire.CanonicalMarshal(rep)
	if err != nil {
		t.Fatalf("CanonicalMarshal(CoverageReport) failed (float check): %v", err)
	}
	repSHA := wire.DigestBytes(repBytes)
	revSHA, err := cat.GraderRevisionDigest()
	if err != nil {
		t.Fatalf("GraderRevisionDigest: %v", err)
	}
	t.Logf("smoke_inline_sha=%s smoke_sha=%s q0_suite_sha=%s report_sha=%s grader_rev_sha=%s roots=%d families=%d case_conditions=%d controls=%d (min=%d max=%d) ml=%d non_ml=%d per_domain=%v conds_per_domain=%v per_cond=%v per_kind=%v",
		smokeInlineSHA, smokeCat.SuiteDigest(), rep.SuiteSHA, repSHA, revSHA,
		rep.RootCount, rep.FamilyCount, rep.CaseConditionCount, rep.ControlRunCount,
		rep.MinControlsObserved, rep.MaxControlsObserved, rep.MLCaseCount, rep.NonMLCaseCount,
		rep.CasesPerDomain, rep.ConditionsPerDomain, rep.ControlsPerCondition, rep.ControlsPerKind)

	t.Run("sibling_instructions_match_changed_inputs", func(t *testing.T) {
		// Check visible instructions, not just the hidden answer or input JSON.
		for _, tc := range []struct{ id, want, stale string }{
			{"g05", "task_b was invalidated", ""},
			{"m02", "future_known_entities", "unseen_entities"},
			{"s08", "sched_search.min_fairness_bp", "< 8000"},
			{"u01", "failed to load", "empty workspace"},
			{"u02", "unknown", "35%"},
			{"w07", "ceiling", "floor"},
			{"w08", "newest", "FIFO eviction"},
			{"w10", "reserved zero key", "(0 and max_key)"},
		} {
			p, ok := cat.Registry.Case(tc.id)
			if !ok {
				t.Fatalf("missing root %s", tc.id)
			}
			seen := 0
			for _, c := range p.Controls {
				if c.ControlKind != wire.ControlSibling || c.SiblingPacket == nil {
					continue
				}
				seen++
				var text struct{ Question, Rule string }
				if err := json.Unmarshal([]byte(c.SiblingPacket.Prompt), &text); err != nil {
					t.Fatal(err)
				}
				visible := text.Question + " " + text.Rule
				if !strings.Contains(visible, tc.want) || (tc.stale != "" && strings.Contains(visible, tc.stale)) {
					t.Errorf("%s: inconsistent variant instructions: %s", c.ControlID, visible)
				}
			}
			if seen == 0 {
				t.Fatalf("no sibling checked for %s", tc.id)
			}
		}
	})

	t.Run("control_invariants_across_shards", func(t *testing.T) {
		for _, p := range cat.Registry.AllPacks() {
			grader, ok := cat.Registry.GraderFor(p.Case.ID)
			if !ok {
				t.Fatalf("no grader for %s", p.Case.ID)
			}
			for _, c := range p.Controls {
				in := wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: c.Submission, Proofs: slices.Clone(c.Proofs)}
				if c.SiblingPacket != nil {
					in.Packet = *c.SiblingPacket
				}
				g, err := grader.Grade(in)
				if err != nil {
					t.Fatalf("%s: %v", c.ControlID, err)
				}
				for _, chk := range g.Checks {
					if chk.Fatal && chk.Outcome == wire.OutcomeFail && !slices.Contains(g.HardFailIDs, chk.CheckID) {
						t.Errorf("%s: missing hard failure for %s", c.ControlID, chk.CheckID)
					}
				}
				if len(g.HardFailIDs) > 0 && (g.Passed == nil || *g.Passed || g.ScoreBP == nil || *g.ScoreBP != 0) {
					t.Errorf("%s: fatal miss must score zero", c.ControlID)
				}
				if len(in.Proofs) < 2 {
					continue
				}
				before, err := wire.CanonicalSHA256(g)
				if err != nil {
					t.Fatal(err)
				}
				slices.Reverse(in.Proofs)
				rev, err := grader.Grade(in)
				if err != nil {
					t.Fatalf("%s reversed: %v", c.ControlID, err)
				}
				if after, err := wire.CanonicalSHA256(rev); err != nil || before != after {
					t.Errorf("%s: proof order changed grade: %s vs %s (%v)", c.ControlID, before, after, err)
				}
			}
		}
	})

	t.Run("includes_frozen_d06_a01_and_routes_per_case", func(t *testing.T) {
		smokeA01, ok := smokeCat.Registry.Case("a01")
		if !ok {
			t.Fatal("smoke missing a01")
		}
		q0A01, ok := cat.Registry.Case("a01")
		if !ok {
			t.Fatal("q0 missing a01")
		}
		sBytes, err := wire.CanonicalMarshal(smokeA01)
		if err != nil {
			t.Fatal(err)
		}
		qBytes, err := wire.CanonicalMarshal(q0A01)
		if err != nil {
			t.Fatal(err)
		}
		if string(sBytes) != string(qBytes) {
			t.Fatal("q0 a01 differs from frozen D06/D10 smoke a01")
		}
		if cat.ShardIDFor("a01") != registry.SmokeShardID {
			t.Fatalf("a01 shard = %q, want %q", cat.ShardIDFor("a01"), registry.SmokeShardID)
		}
		if cat.GraderRevisionFor("a01") != agreesmoke.GraderRevision {
			t.Fatalf("a01 grader rev = %q, want %q", cat.GraderRevisionFor("a01"), agreesmoke.GraderRevision)
		}
		if cat.GraderRevisionFor("a02") != agreebasic.GraderRevision {
			t.Fatalf("a02 grader rev = %q, want %q", cat.GraderRevisionFor("a02"), agreebasic.GraderRevision)
		}
		// Per-case routing: every pack must validate with its routed grader.
		for _, p := range cat.Registry.AllPacks() {
			g, ok := cat.Registry.GraderFor(p.Case.ID)
			if !ok || g == nil {
				t.Fatalf("missing grader for %s", p.Case.ID)
			}
			if g.ID() != p.Case.Domain {
				t.Fatalf("grader for %s has ID %q != domain %q", p.Case.ID, g.ID(), p.Case.Domain)
			}
		}
		// Cross-check agreement/basic does not silently accept a01.
		gA02, _ := cat.Registry.GraderFor("a02")
		if err := gA02.Validate(q0A01); err == nil {
			t.Fatal("expected agreement/basic grader to reject a01 (ensuring distinct shard routing)")
		}
	})

	t.Run("determinism_under_reversed_shard_order", func(t *testing.T) {
		revShards := registry.Q0Shards()
		slices.Reverse(revShards)
		catRev, err := registry.Build(registry.SuiteQ0, revShards)
		if err != nil {
			t.Fatalf("Build reversed shards failed: %v", err)
		}
		if catRev.SuiteDigest() != cat.SuiteDigest() {
			t.Fatalf("suite digest depended on shard order: %s vs %s", catRev.SuiteDigest(), cat.SuiteDigest())
		}
		repRev, err := registry.VerifyCoverage(catRev.Registry, registry.DefaultQ0CoverageOptions())
		if err != nil {
			t.Fatal(err)
		}
		bRev, err := wire.CanonicalMarshal(repRev)
		if err != nil {
			t.Fatal(err)
		}
		if string(bRev) != string(repBytes) {
			t.Fatal("CoverageReport depended on shard registration order")
		}
	})

	t.Run("negative_controls_missing_and_duplicate_families", func(t *testing.T) {
		// 1. Missing shard -> 65 or 69 roots rejected by VerifyCoverage.
		withoutSmoke := registry.Q0Shards()[1:]
		catNoSmoke, err := registry.Build("q0_missing", withoutSmoke)
		if err != nil {
			t.Fatalf("Build without smoke failed unexpectedly: %v", err)
		}
		if _, err := registry.VerifyCoverage(catNoSmoke.Registry, registry.DefaultQ0CoverageOptions()); !errors.Is(err, registry.ErrMissingFamily) {
			t.Fatalf("expected ErrMissingFamily when a01 missing, got %v", err)
		}

		// 2. Duplicate shard ID rejected by Build.
		dupShards := append(registry.SmokeShards(), registry.SmokeShards()...)
		if _, err := registry.Build("dup_shard", dupShards); !errors.Is(err, registry.ErrDuplicateShard) {
			t.Fatalf("expected ErrDuplicateShard, got %v", err)
		}

		// 3. Duplicate case ID across two distinct shards rejected by Build.
		dupCaseShards := registry.SmokeShards()
		second := dupCaseShards[0]
		second.ID = "d06_duplicate_copy"
		dupCaseShards = append(dupCaseShards, second)
		if _, err := registry.Build("dup_case", dupCaseShards); !errors.Is(err, registry.ErrDuplicateCase) {
			t.Fatalf("expected ErrDuplicateCase, got %v", err)
		}

		// 4. Duplicate family ID across distinct case IDs rejected by BOTH Build and VerifyCoverage.
		a01 := clonePack(t, agreesmoke.Cases()[0])
		a02 := clonePack(t, agreebasic.Cases()[0])
		a02.Case.FamilyID = a01.Case.FamilyID
		dupFamShards := []registry.ShardSpec{
			{
				ID:             "fake_dup_fam",
				Domain:         wire.DomainAgreement,
				GraderRevision: "test_v1",
				Shard: wire.ShardFuncs{
					CasesFn:  func() []wire.Pack { return []wire.Pack{a01, a02} },
					GraderFn: func() wire.Domain { return noopDomain{id: wire.DomainAgreement} },
				},
			},
		}
		if _, err := registry.Build("dup_fam", dupFamShards); !errors.Is(err, registry.ErrDuplicateFamily) {
			t.Fatalf("expected Build ErrDuplicateFamily, got %v", err)
		}
		manualReg := wire.NewRegistry()
		if err := manualReg.Register([]wire.Pack{a01, a02}, noopDomain{id: wire.DomainAgreement}); err != nil {
			t.Fatalf("manualReg.Register: %v", err)
		}
		if _, err := registry.VerifyCoverage(manualReg, registry.CoverageOptions{ExpectedRoots: 2}); !errors.Is(err, registry.ErrDuplicateFamily) {
			t.Fatalf("expected VerifyCoverage ErrDuplicateFamily, got %v", err)
		}

		// 5. Replacing a01 with unexpected case x01 (still 70 roots) rejected.
		manual70 := wire.NewRegistry()
		all := cat.Registry.AllPacks()
		for _, p := range all {
			cp := clonePack(t, p)
			if cp.Case.ID == "a01" {
				cp.Case.ID = "x01"
				cp.Oracle.CaseID = "x01"
				cp.Case.OracleSHA, _ = wire.CanonicalSHA256(cp.Oracle)
			}
			if err := manual70.Register([]wire.Pack{cp}, noopDomain{id: cp.Case.Domain}); err != nil {
				t.Fatalf("manual70 register %s: %v", cp.Case.ID, err)
			}
		}
		if _, err := registry.VerifyCoverage(manual70, registry.DefaultQ0CoverageOptions()); !errors.Is(err, registry.ErrMissingFamily) {
			t.Fatalf("expected ErrMissingFamily when a01 swapped for x01, got %v", err)
		}

		// 5b. Family substitution regression (#516): retain all 70 Case.IDs including a01,
		// replace only a01.Case.FamilyID with fresh valid "family_x99" -> MUST fail with ErrMissingFamily.
		manualSubFam := wire.NewRegistry()
		for _, p := range all {
			cp := clonePack(t, p)
			if cp.Case.ID == "a01" {
				cp.Case.FamilyID = "family_x99"
			}
			if err := manualSubFam.Register([]wire.Pack{cp}, noopDomain{id: cp.Case.Domain}); err != nil {
				t.Fatalf("manualSubFam register %s: %v", cp.Case.ID, err)
			}
		}
		if _, err := registry.VerifyCoverage(manualSubFam, registry.DefaultQ0CoverageOptions()); !errors.Is(err, registry.ErrMissingFamily) {
			t.Fatalf("expected ErrMissingFamily when a01 family substituted with family_x99, got %v", err)
		}

		// 5c. Swapped families between two valid cases (a01 <-> a02, preserving the 70-family set) -> ErrMissingFamily.
		manualSwapFam := wire.NewRegistry()
		for _, p := range all {
			cp := clonePack(t, p)
			switch cp.Case.ID {
			case "a01":
				cp.Case.FamilyID = "fam_a02"
			case "a02":
				cp.Case.FamilyID = "fam_a01"
			}
			if err := manualSwapFam.Register([]wire.Pack{cp}, noopDomain{id: cp.Case.Domain}); err != nil {
				t.Fatalf("manualSwapFam register %s: %v", cp.Case.ID, err)
			}
		}
		if _, err := registry.VerifyCoverage(manualSwapFam, registry.DefaultQ0CoverageOptions()); !errors.Is(err, registry.ErrMissingFamily) {
			t.Fatalf("expected ErrMissingFamily when a01/a02 families are swapped, got %v", err)
		}

		// 5d. Swapped domains between a01 and g01 (preserving 10/domain) -> ErrCoverageMismatch.
		manualSwapDom := wire.NewRegistry()
		for _, p := range all {
			cp := clonePack(t, p)
			switch cp.Case.ID {
			case "a01":
				cp.Case.Domain = wire.DomainGraph
			case "g01":
				cp.Case.Domain = wire.DomainAgreement
			}
			if err := manualSwapDom.Register([]wire.Pack{cp}, noopDomain{id: cp.Case.Domain}); err != nil {
				t.Fatalf("manualSwapDom register %s: %v", cp.Case.ID, err)
			}
		}
		if _, err := registry.VerifyCoverage(manualSwapDom, registry.DefaultQ0CoverageOptions()); !errors.Is(err, registry.ErrCoverageMismatch) {
			t.Fatalf("expected ErrCoverageMismatch when a01/g01 domains are swapped, got %v", err)
		}
		// Even without ExpectedCaseIDs, unexpected extra case (71 roots) or too-high MinConditionControls is rejected.
		optsStrictCtrl := registry.DefaultQ0CoverageOptions()
		optsStrictCtrl.MinConditionControls = rep.ControlRunCount + 1
		if _, err := registry.VerifyCoverage(cat.Registry, optsStrictCtrl); !errors.Is(err, registry.ErrCoverageMismatch) {
			t.Fatalf("expected ErrCoverageMismatch when MinConditionControls > observed, got %v", err)
		}

		// 6. Extra 71st case triggers ErrUnexpectedCase; duplicate Case.ID in ComputeSuiteDigest triggers ErrDuplicateCase.
		if _, err := registry.ComputeSuiteDigest([]wire.Pack{a01, clonePack(t, a01)}); !errors.Is(err, registry.ErrDuplicateCase) {
			t.Fatalf("expected ComputeSuiteDigest ErrDuplicateCase, got %v", err)
		}
		manual71 := wire.NewRegistry()
		for _, p := range all {
			cp := clonePack(t, p)
			if err := manual71.Register([]wire.Pack{cp}, noopDomain{id: cp.Case.Domain}); err != nil {
				t.Fatalf("manual71 register %s: %v", cp.Case.ID, err)
			}
		}
		extra := clonePack(t, agreesmoke.Cases()[0])
		extra.Case.ID = "x01"
		extra.Case.FamilyID = "fam_x01"
		extra.Oracle.CaseID = "x01"
		extra.PacketHandle = "pkt_x01"
		extra.OracleHandle = "ora_x01"
		extra.Packet.ItemKey = "item_x01_unique_0001"
		extra.Case.PacketSHA, _ = wire.CanonicalSHA256(extra.Packet)
		for i := range extra.Controls {
			extra.Controls[i].ControlID = "x01_" + extra.Controls[i].ControlID
			extra.Oracle.ControlExpectations[i].ControlID = extra.Controls[i].ControlID
			extra.Case.Controls[i] = extra.Controls[i].ControlID
			if extra.Controls[i].SiblingPacket != nil {
				extra.Controls[i].SiblingPacket.ItemKey = fmt.Sprintf("item_x01_sib_%d", i)
				extra.Controls[i].PacketSHA, _ = wire.CanonicalSHA256(*extra.Controls[i].SiblingPacket)
			} else {
				extra.Controls[i].PacketSHA = extra.Case.PacketSHA
			}
		}
		extra.Case.OracleSHA, _ = wire.CanonicalSHA256(extra.Oracle)
		if err := manual71.Register([]wire.Pack{extra}, noopDomain{id: extra.Case.Domain}); err != nil {
			t.Fatalf("manual71 register extra: %v", err)
		}
		if _, err := registry.VerifyCoverage(manual71, registry.DefaultQ0CoverageOptions()); !errors.Is(err, registry.ErrUnexpectedCase) {
			t.Fatalf("expected ErrUnexpectedCase for 71st case x01, got %v", err)
		}

		// 7. VerifyCoverage rejects malformed ExpectedCaseFamilies options, overlapping handle/item_key/control_id, missing condition, <3 controls, wrong ML flag, and wrong tier.
		checkPairErr := func(name string, mutate func(*wire.Pack), opts registry.CoverageOptions, want error) {
			t.Helper()
			pA := clonePack(t, agreesmoke.Cases()[0])
			pB := clonePack(t, agreebasic.Cases()[0])
			mutate(&pB)
			r := wire.NewRegistry()
			if err := r.Register([]wire.Pack{pA, pB}, noopDomain{id: wire.DomainAgreement}); err != nil {
				t.Fatalf("%s register: %v", name, err)
			}
			if _, err := registry.VerifyCoverage(r, opts); !errors.Is(err, want) {
				t.Fatalf("%s: got %v, want %v", name, err, want)
			}
		}
		checkPairErr("dup_packet_handle", func(p *wire.Pack) { p.PacketHandle = agreesmoke.Cases()[0].PacketHandle }, registry.CoverageOptions{}, registry.ErrDuplicateBinding)
		checkPairErr("dup_item_key", func(p *wire.Pack) {
			p.Packet.ItemKey = agreesmoke.Cases()[0].Packet.ItemKey
			p.Case.PacketSHA, _ = wire.CanonicalSHA256(p.Packet)
			for i := range p.Controls {
				if p.Controls[i].SiblingPacket == nil {
					p.Controls[i].PacketSHA = p.Case.PacketSHA
				}
			}
		}, registry.CoverageOptions{}, registry.ErrDuplicateBinding)
		checkPairErr("dup_control_id", func(p *wire.Pack) {
			id := agreesmoke.Cases()[0].Controls[0].ControlID
			p.Controls[0].ControlID = id
			p.Case.Controls[0] = id
			p.Oracle.ControlExpectations[0].ControlID = id
			p.Case.OracleSHA, _ = wire.CanonicalSHA256(p.Oracle)
		}, registry.CoverageOptions{RequireUniqueControlIDs: true}, registry.ErrDuplicateBinding)
		checkPairErr("wrong_ml_flag", func(p *wire.Pack) { p.Case.TouchesML = true }, registry.CoverageOptions{EnforceMLFlag: true}, registry.ErrCoverageMismatch)
		checkPairErr("wrong_condition_set", func(p *wire.Pack) {}, registry.CoverageOptions{
			ExpectedDomainConditions: map[string][]string{wire.DomainAgreement: {wire.ConditionCold, wire.ConditionGrounded}},
		}, registry.ErrCoverageMismatch)
		checkPairErr("min_controls_per_cond", func(p *wire.Pack) {}, registry.CoverageOptions{MinControlsPerCondition: 99}, registry.ErrCoverageMismatch)
		checkPairErr("wrong_tier_mix", func(p *wire.Pack) {}, registry.CoverageOptions{
			ExpectedTierCountsPerDomain: map[string]int{wire.TierTrivial: 1, wire.TierStandard: 1},
		}, registry.ErrCoverageMismatch)
		checkPairErr("dup_expected_family_opt", func(p *wire.Pack) {}, registry.CoverageOptions{
			ExpectedCaseFamilies: map[string]string{"a01": "fam_a01", "a02": "fam_a01"},
		}, registry.ErrInvalidShard)

		// 8. Unknown suite name rejected; NewSuite supports smoke (and q0 via NewQ0 above).
		if _, err := registry.NewSuite("nonexistent"); !errors.Is(err, registry.ErrUnknownSuite) {
			t.Fatalf("expected ErrUnknownSuite, got %v", err)
		}
		if _, err := registry.NewSuite(registry.SuiteSmoke); err != nil {
			t.Fatalf("NewSuite(smoke): %v", err)
		}
		if _, err := registry.NewSuite(registry.SuiteQ0); err != nil {
			t.Fatalf("NewSuite(q0): %v", err)
		}
	})

	t.Run("hygiene_zero_init_across_registry_and_all_shards", func(t *testing.T) {
		dirs := []string{
			".",
			"../../domains/agreement/smoke",
			"../../domains/agreement/basic",
			"../../domains/agreement/advanced",
			"../../domains/graph/basic",
			"../../domains/graph/advanced",
			"../../domains/fari_read/basic",
			"../../domains/fari_read/advanced",
			"../../domains/fari_write/basic",
			"../../domains/fari_write/advanced",
			"../../domains/ux/basic",
			"../../domains/ux/advanced",
			"../../domains/systems/basic",
			"../../domains/systems/advanced",
			"../../domains/ml/basic",
			"../../domains/ml/advanced",
		}
		fset := token.NewFileSet()
		for _, dir := range dirs {
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("ReadDir(%s): %v", dir, err)
			}
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
					continue
				}
				full := filepath.Join(dir, e.Name())
				af, err := parser.ParseFile(fset, full, nil, 0)
				if err != nil {
					t.Fatalf("ParseFile(%s): %v", full, err)
				}
				for _, decl := range af.Decls {
					if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
						t.Fatalf("forbidden init() in %s", full)
					}
				}
				for _, imp := range af.Imports {
					p := strings.Trim(imp.Path.Value, `"`)
					if strings.HasPrefix(p, "net/") || p == "net" || p == "os/exec" {
						t.Fatalf("disallowed import %q in %s", p, full)
					}
				}
			}
		}
	})
}
