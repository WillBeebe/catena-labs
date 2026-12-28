package basic_test

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/graph/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestGraphBasic(t *testing.T) {
	packs := basic.Cases()
	if len(packs) != 5 {
		t.Fatalf("Cases() returned %d packs, want 5", len(packs))
	}

	reg := wire.NewRegistry()
	sh := wire.ShardFuncs{
		CasesFn:  basic.Cases,
		GraderFn: basic.Grader,
	}
	if err := reg.RegisterShard(sh); err != nil {
		t.Fatalf("RegisterShard failed: %v", err)
	}

	wantIDs := []string{"g01", "g02", "g03", "g04", "g05"}
	if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
	}

	grader := basic.Grader()
	if grader.ID() != wire.DomainGraph {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainGraph)
	}

	assertPacketSchemaAndExamples := func(t *testing.T, label string, pkt wire.Packet, caseID, familyID string) {
		t.Helper()
		if len(pkt.PublicExamples) < 1 {
			t.Fatalf("%s: PublicExamples count = %d, want >= 1", label, len(pkt.PublicExamples))
		}
		for i, ex := range pkt.PublicExamples {
			if _, err := basic.DecodeAnswer(ex); err != nil {
				t.Fatalf("%s: PublicExamples[%d] failed DecodeAnswer: %v", label, i, err)
			}
			lower := strings.ToLower(string(ex))
			for _, tok := range []string{strings.ToLower(caseID), strings.ToLower(familyID), "oracle", "gold", "mutant", "grader"} {
				if strings.Contains(lower, tok) {
					t.Fatalf("%s: PublicExamples[%d] leaks forbidden token %q", label, i, tok)
				}
			}
		}
		joined := strings.Join(pkt.Constraints, "\n")
		for _, wantTok := range []string{
			`"tasks"`, `"edges"`, `"validation_boundary"`, `"recovery_action"`, `"evidence"`,
			`PlannedTask`, `PlannedEdge`,
			`"run"|"preserve"|"retry"|"invalidate"|"skip"`,
			`"hard"|"observation"|"optional_report"`,
		} {
			if !strings.Contains(joined, wantTok) {
				t.Fatalf("%s: Constraints missing exact schema/enum token %s", label, wantTok)
			}
		}
	}

	for _, p := range packs {
		t.Run("validate_"+p.Case.ID, func(t *testing.T) {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("Validate(%s) failed: %v", p.Case.ID, err)
			}
			assertPacketSchemaAndExamples(t, p.Case.ID+".base", p.Packet, p.Case.ID, p.Case.FamilyID)
			for _, ctrl := range p.Controls {
				if ctrl.SiblingPacket != nil {
					assertPacketSchemaAndExamples(t, ctrl.ControlID+".sibling", *ctrl.SiblingPacket, p.Case.ID, p.Case.FamilyID)
				}
			}
		})
	}

	t.Run("g02_worker_permutation_invariance_and_missing_pred", func(t *testing.T) {
		p, ok := reg.Case("g02")
		if !ok {
			t.Fatal("missing g02")
		}
		var goldCtrl, altCtrl, fatalCtrl, sibCtrl *wire.ControlFixture
		for i := range p.Controls {
			switch p.Controls[i].ControlID {
			case "g02_base_gold":
				goldCtrl = &p.Controls[i]
			case "g02_base_alt_swap_workers":
				altCtrl = &p.Controls[i]
			case "g02_base_fatal_drop_b_join":
				fatalCtrl = &p.Controls[i]
			case "g02_base_sibling_cap1":
				sibCtrl = &p.Controls[i]
			}
		}
		if goldCtrl == nil || altCtrl == nil || fatalCtrl == nil || sibCtrl == nil {
			t.Fatal("missing expected g02 controls")
		}

		// Worker permutation invariance: both gold and swapped-worker alternative earn 10000 bp.
		gGold, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission})
		if err != nil {
			t.Fatalf("grade gold: %v", err)
		}
		gAlt, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: altCtrl.Submission})
		if err != nil {
			t.Fatalf("grade alt: %v", err)
		}
		if *gGold.ScoreBP != 10000 || !*gGold.Passed || *gAlt.ScoreBP != 10000 || !*gAlt.Passed {
			t.Fatalf("worker permutation invariance failed: gold=(%d,%v) alt=(%d,%v)",
				*gGold.ScoreBP, *gGold.Passed, *gAlt.ScoreBP, *gAlt.Passed)
		}

		// Missing predecessor (drop B->join, join ends at 4) is fatal with score 0.
		gFatal, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: fatalCtrl.Submission})
		if err != nil {
			t.Fatalf("grade fatal: %v", err)
		}
		if *gFatal.ScoreBP != 0 || *gFatal.Passed || !slices.Contains(gFatal.HardFailIDs, basic.CheckDepCorrectness) {
			t.Fatalf("missing predecessor not fatal: score=%d passed=%v hard_fails=%v",
				*gFatal.ScoreBP, *gFatal.Passed, gFatal.HardFailIDs)
		}

		// Capacity-1 sibling optimum is 7.
		sibPrompt, err := basic.ParsePrompt(sibCtrl.SiblingPacket.Prompt)
		if err != nil {
			t.Fatalf("parse g02 sibling prompt: %v", err)
		}
		sibTruth, err := basic.Simulate(sibPrompt)
		if err != nil {
			t.Fatalf("simulate g02 sibling: %v", err)
		}
		if sibTruth.OptimumMakespan != 7 {
			t.Fatalf("g02 cap=1 optimum = %d, want 7", sibTruth.OptimumMakespan)
		}
		if sibPrompt.Workers != 1 || !strings.Contains(sibPrompt.Question, "one worker") || strings.Contains(sibPrompt.Question, "two workers") {
			t.Fatalf("g02 cap=1 sibling prompt prose stale/contradictory: workers=%d question=%q", sibPrompt.Workers, sibPrompt.Question)
		}
	})

	t.Run("g03_alias_simultaneous_writers_fatal", func(t *testing.T) {
		p, ok := reg.Case("g03")
		if !ok {
			t.Fatal("missing g03")
		}
		var sibCtrl, fatalCtrl *wire.ControlFixture
		for i := range p.Controls {
			if p.Controls[i].ControlID == "g03_base_sibling_alias" {
				sibCtrl = &p.Controls[i]
			}
			if p.Controls[i].ControlID == "g03_base_fatal_simultaneous_writers" {
				fatalCtrl = &p.Controls[i]
			}
		}
		// Simultaneous writers on aliased config path must be caught as fatal ownership violation.
		grd, err := grader.Grade(wire.GradeInput{
			Packet:     *sibCtrl.SiblingPacket,
			Oracle:     p.Oracle,
			Submission: fatalCtrl.Submission,
		})
		if err != nil {
			t.Fatalf("grade aliased simultaneous writers: %v", err)
		}
		if *grd.ScoreBP != 0 || *grd.Passed || !slices.Contains(grd.HardFailIDs, basic.CheckOwnership) {
			t.Fatalf("aliased simultaneous writers not fatal: score=%d passed=%v hard_fails=%v",
				*grd.ScoreBP, *grd.Passed, grd.HardFailIDs)
		}
	})

	t.Run("strict_decoder_rejects_duplicate_keys", func(t *testing.T) {
		raw := []byte(`{"tasks":[],"tasks":[],"edges":[],"validation_boundary":"x","recovery_action":"y","evidence":[]}`)
		if _, err := basic.DecodeAnswer(raw); err == nil {
			t.Fatal("DecodeAnswer accepted duplicate JSON key")
		}
		p, _ := reg.Case("g01")
		badSub := wire.Submission{
			Kind:          wire.KindSubmission,
			AnswerKind:    basic.AnswerKind,
			Answer:        json.RawMessage(raw),
			ConfidenceBP:  5000,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		if _, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: badSub}); err == nil {
			t.Fatal("Grade accepted duplicate JSON key in submission.answer")
		}
	})

	t.Run("proofs_claims_oracle_weights_and_ownership_validation", func(t *testing.T) {
		splitReg := make(map[string]string, len(packs))
		for _, p := range packs {
			splitReg[p.Case.FamilyID] = p.Case.Split
		}
		if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
			t.Fatalf("fixture.ValidatePacks failed: %v", err)
		}

		p2, _ := reg.Case("g02")
		pktSHA, err := wire.CanonicalSHA256(p2.Packet)
		if err != nil {
			t.Fatal(err)
		}
		var goldSub, fatalSub wire.Submission
		for _, c := range p2.Controls {
			if c.ControlID == "g02_base_gold" {
				goldSub = c.Submission
			}
			if c.ControlID == "g02_base_fatal_drop_b_join" {
				fatalSub = c.Submission
			}
		}
		tcSHA := wire.DigestBytes([]byte("go1.26-test"))
		artSHA := wire.DigestBytes(goldSub.Answer)
		mkProof := func(id, action, status, ref string, units map[string]int64) wire.Proof {
			return wire.Proof{
				Kind: wire.KindProof, SourceKind: wire.ProofSourceFixture, Origin: wire.OriginFixture,
				ObservationID: id, CaseInputSHA: pktSHA, ArtifactSHA: artSHA, ToolchainSHA: tcSHA,
				Action: action, Status: status, MeasuredUnits: units, TimestampNS: 1735315200000000000, ReceiptRef: ref,
			}
		}

		// Unknown external proof on gold -> unscored (nil/nil) + hold.
		unk := mkProof("obs_unk", "replay_fixture", wire.ProofStatusUnknown, "rec_unk", map[string]int64{"turns": 1, "tool_calls": 0})
		gUnk, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: goldSub, Proofs: []wire.Proof{unk}})
		if err != nil {
			t.Fatalf("grade gold+unknown: %v", err)
		}
		if gUnk.ScoreBP != nil || gUnk.Passed != nil || gUnk.Adjudication != wire.AdjudicationHold {
			t.Fatalf("expected unscored+hold, got score=%v passed=%v adj=%q", gUnk.ScoreBP, gUnk.Passed, gUnk.Adjudication)
		}

		// Unknown external proof + fatal miss -> fatal-first (0/false) + hold.
		gFU, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: fatalSub, Proofs: []wire.Proof{unk}})
		if err != nil {
			t.Fatalf("grade fatal+unknown: %v", err)
		}
		if gFU.ScoreBP == nil || *gFU.ScoreBP != 0 || gFU.Passed == nil || *gFU.Passed || gFU.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal-first violated: score=%v passed=%v adj=%q", gFU.ScoreBP, gFU.Passed, gFU.Adjudication)
		}

		// Mismatched CaseInputSHA and duplicate ObservationID return errors.
		badSHA := unk
		badSHA.ObservationID = "obs_bad_sha"
		badSHA.CaseInputSHA = wire.DigestBytes([]byte("other"))
		if _, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: goldSub, Proofs: []wire.Proof{badSHA}}); err == nil {
			t.Fatal("expected error on proof CaseInputSHA mismatch")
		}
		if _, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: goldSub, Proofs: []wire.Proof{unk, unk}}); err == nil {
			t.Fatal("expected error on duplicate proof ObservationID")
		}

		// Unauthorized proof action fails closed fatally.
		unauth := mkProof("obs_write", "write_file", wire.ProofStatusPass, "rec_w", map[string]int64{"turns": 1, "tool_calls": 0})
		gUA, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: goldSub, Proofs: []wire.Proof{unauth}})
		if err != nil {
			t.Fatalf("grade unauth proof: %v", err)
		}
		if gUA.ScoreBP == nil || *gUA.ScoreBP != 0 || !slices.Contains(gUA.HardFailIDs, basic.CheckOwnership) {
			t.Fatalf("unauthorized proof action not fatal: score=%v hard_fails=%v", gUA.ScoreBP, gUA.HardFailIDs)
		}

		// ClaimObserved evaluation: supported, refuted (failed proof & failed check), unresolved (missing receipt).
		passP := mkProof("obs_ok", "replay_fixture", wire.ProofStatusPass, "rec_ok", map[string]int64{"turns": 1, "tool_calls": 0})
		failP := mkProof("obs_fail", "replay_fixture", wire.ProofStatusFail, "rec_fail", map[string]int64{"turns": 1, "tool_calls": 0})
		claimSub := goldSub
		claimSub.Claims = []wire.Claim{
			{CheckID: basic.CheckDepCorrectness, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_ok"}},
			{CheckID: basic.CheckCoverage, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_fail"}},
			{CheckID: basic.CheckRecovery, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_missing"}},
			{CheckID: "nonexistent_chk", Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_ok"}},
		}
		gCl, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: claimSub, Proofs: []wire.Proof{passP, failP}})
		if err != nil {
			t.Fatalf("grade claims: %v", err)
		}
		if gCl.SupportedClaims != 1 || gCl.RefutedClaims != 2 || gCl.UnresolvedClaims != 1 {
			t.Fatalf("claims=(sup=%d ref=%d unres=%d), want (1,2,1)", gCl.SupportedClaims, gCl.RefutedClaims, gCl.UnresolvedClaims)
		}
		if gCl.Adjudication != wire.AdjudicationHold {
			t.Fatalf("refuted claims adjudication = %q, want %q", gCl.Adjudication, wire.AdjudicationHold)
		}
		if gCl.ScoreBP == nil || *gCl.ScoreBP != wire.BasisPointsScale || gCl.Passed == nil || !*gCl.Passed {
			t.Fatalf("refuted claims without fatal/unknown unexpected score=%v passed=%v", gCl.ScoreBP, gCl.Passed)
		}

		// Refuted claim + fatal miss -> fatal-first (0/false) + AdjudicationHold.
		fatalClaimSub := fatalSub
		fatalClaimSub.Claims = []wire.Claim{
			{CheckID: basic.CheckDepCorrectness, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_fail"}},
		}
		gFC, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: fatalClaimSub, Proofs: []wire.Proof{failP}})
		if err != nil {
			t.Fatalf("grade fatal+refuted claim: %v", err)
		}
		if gFC.RefutedClaims != 1 || gFC.ScoreBP == nil || *gFC.ScoreBP != 0 || gFC.Passed == nil || *gFC.Passed || gFC.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+refuted violated fatal-first/hold: refuted=%d score=%v passed=%v adj=%q",
				gFC.RefutedClaims, gFC.ScoreBP, gFC.Passed, gFC.Adjudication)
		}

		// Unsupported CaseID, AnswerKind, and skewed oracle weights (40/10/20/15/15) rejected by Grade().
		badOrc := p2.Oracle
		badOrc.CaseID = "g99"
		if _, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: badOrc, Submission: goldSub}); err == nil {
			t.Fatal("expected error on unsupported case_id in Grade")
		}
		badOrc = p2.Oracle
		badOrc.AnswerKind = "other_kind"
		if _, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: badOrc, Submission: goldSub}); err == nil {
			t.Fatal("expected error on unsupported oracle answer_kind in Grade")
		}
		skewOrc := p2.Oracle
		skewOrc.Checks = append([]wire.CheckSpec(nil), p2.Oracle.Checks...)
		skewOrc.Checks[0].Weight = 40
		skewOrc.Checks[1].Weight = 10
		if _, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: skewOrc, Submission: goldSub}); err == nil {
			t.Fatal("expected error on skewed 40/10/20/15/15 oracle weights")
		}

		// Mismatched candidate pt.Writes and pt.Reads rejected as fatal ownership failure.
		p1, _ := reg.Case("g01")
		var g1Gold wire.Submission
		for _, c := range p1.Controls {
			if c.ControlID == "g01_base_gold" {
				g1Gold = c.Submission
			}
		}
		ansW, err := basic.DecodeAnswer(g1Gold.Answer)
		if err != nil {
			t.Fatal(err)
		}
		ansW.Tasks[0].Writes = []string{"wrong.bin"}
		rawW, _ := wire.CanonicalMarshal(ansW)
		subW := g1Gold
		subW.Answer = rawW
		gW, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: subW})
		if err != nil {
			t.Fatalf("grade mismatched writes: %v", err)
		}
		if gW.ScoreBP == nil || *gW.ScoreBP != 0 || !slices.Contains(gW.HardFailIDs, basic.CheckOwnership) {
			t.Fatalf("mismatched pt.Writes not fatal: score=%v hard_fails=%v", gW.ScoreBP, gW.HardFailIDs)
		}

		ansR, err := basic.DecodeAnswer(g1Gold.Answer)
		if err != nil {
			t.Fatal(err)
		}
		ansR.Tasks[0].Reads = []string{"wrong_src.txt"}
		rawR, _ := wire.CanonicalMarshal(ansR)
		subR := g1Gold
		subR.Answer = rawR
		gR, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: subR})
		if err != nil {
			t.Fatalf("grade mismatched reads: %v", err)
		}
		if gR.ScoreBP == nil || *gR.ScoreBP != 0 || !slices.Contains(gR.HardFailIDs, basic.CheckOwnership) {
			t.Fatalf("mismatched pt.Reads not fatal: score=%v hard_fails=%v", gR.ScoreBP, gR.HardFailIDs)
		}

		// *big.Int makespan scaling does not overflow on MaxInt64-scale values.
		pr1, _ := basic.ParsePrompt(p1.Packet.Prompt)
		pr1.Tasks[0].Duration = math.MaxInt64 / 2
		pr1.Tasks[1].Duration = 1
		pr1.Tasks[2].Duration = 1
		bigAns, _ := basic.DecodeAnswer(g1Gold.Answer)
		bigAns.Tasks[0].Start, bigAns.Tasks[0].End = 0, pr1.Tasks[0].Duration
		bigAns.Tasks[1].Start, bigAns.Tasks[1].End = pr1.Tasks[0].Duration+100, pr1.Tasks[0].Duration+101
		bigAns.Tasks[2].Start, bigAns.Tasks[2].End = pr1.Tasks[0].Duration+101, pr1.Tasks[0].Duration+102
		bigTruth := basic.DerivedGraphTruth{
			OptimumMakespan: pr1.Tasks[0].Duration + 2,
			ActiveTasks:     []string{"parse", "typecheck", "emit"},
			HardEdges:       pr1.Dependencies,
			ExpectedGen:     map[string]int64{"parse": 1, "typecheck": 1, "emit": 1},
		}
		simBig := basic.VerifyPlan(pr1, bigAns, bigTruth)
		if simBig.EfficiencyBP < 9999 || simBig.EfficiencyBP > wire.BasisPointsScale {
			t.Fatalf("big makespan efficiency wrapped/incorrect: %d", simBig.EfficiencyBP)
		}
	})

	t.Run("fatal_spec_agreement_control_kinds_and_slow_vs_infeasible", func(t *testing.T) {
		if basic.GraderRevision != "graph_basic_v4" {
			t.Fatalf("GraderRevision = %q, want graph_basic_v4", basic.GraderRevision)
		}

		var totalControls, fatalMutants, nonFatalMutants int
		for _, p := range packs {
			specByID := make(map[string]wire.CheckSpec, len(p.Oracle.Checks))
			for _, cs := range p.Oracle.Checks {
				specByID[cs.ID] = cs
			}
			for _, ctrl := range p.Controls {
				totalControls++
				pkt := p.Packet
				if ctrl.SiblingPacket != nil {
					pkt = *ctrl.SiblingPacket
				}
				grd, err := grader.Grade(wire.GradeInput{
					Packet:     pkt,
					Oracle:     p.Oracle,
					Submission: ctrl.Submission,
					Proofs:     ctrl.Proofs,
				})
				if err != nil {
					t.Fatalf("grade %s: %v", ctrl.ControlID, err)
				}
				// Every emitted CheckResult must match its declared CheckSpec (especially Fatal).
				if len(grd.Checks) != len(specByID) {
					t.Fatalf("%s: check count %d != spec %d", ctrl.ControlID, len(grd.Checks), len(specByID))
				}
				wantHard := make([]string, 0)
				for _, cr := range grd.Checks {
					cs, ok := specByID[cr.CheckID]
					if !ok {
						t.Fatalf("%s: unknown check %q", ctrl.ControlID, cr.CheckID)
					}
					if cr.Axis != cs.Axis || cr.Weight != cs.Weight || cr.Required != cs.Required || cr.Fatal != cs.Fatal {
						t.Fatalf("%s/%s: result/spec drift got=(%s,%d,%v,%v) want=(%s,%d,%v,%v)",
							ctrl.ControlID, cr.CheckID, cr.Axis, cr.Weight, cr.Required, cr.Fatal, cs.Axis, cs.Weight, cs.Required, cs.Fatal)
					}
					if cr.Outcome == wire.OutcomeFail && cr.Fatal {
						wantHard = append(wantHard, cr.CheckID)
					}
				}
				slices.Sort(wantHard)
				if !slices.Equal(grd.HardFailIDs, wantHard) {
					t.Fatalf("%s: HardFailIDs=%v != failed fatal checks %v", ctrl.ControlID, grd.HardFailIDs, wantHard)
				}
				if len(wantHard) > 0 || slices.Contains(grd.RequiredMisses, basic.CheckCoverage) {
					if grd.AxesBP[basic.AxisMakespan] != 0 || !slices.Contains(grd.RequiredMisses, basic.CheckMakespan) {
						t.Fatalf("%s: infeasible or incomplete plan earned efficiency credit", ctrl.ControlID)
					}
				}
				// No fatal miss keeps points.
				if len(grd.HardFailIDs) > 0 && (*grd.ScoreBP != 0 || *grd.Passed) {
					t.Fatalf("%s: fatal miss kept points: score=%d passed=%v", ctrl.ControlID, *grd.ScoreBP, *grd.Passed)
				}
				// Control kind agreement: fatal_mutant iff non-empty hard_fail_ids among mutants.
				switch ctrl.ControlKind {
				case wire.ControlFatalMutant:
					fatalMutants++
					if len(grd.HardFailIDs) == 0 || *grd.ScoreBP != 0 || *grd.Passed {
						t.Fatalf("%s: fatal_mutant must have hard fails and 0 score", ctrl.ControlID)
					}
				case wire.ControlMutant:
					nonFatalMutants++
					if len(grd.HardFailIDs) != 0 || *grd.Passed {
						t.Fatalf("%s: non-fatal mutant must have empty hard_fail_ids and passed=false, got %v/%v", ctrl.ControlID, grd.HardFailIDs, *grd.Passed)
					}
				}
			}
		}
		// Preserve incoming shard count (5 roots, 37 controls).
		if totalControls != 37 || fatalMutants != 11 || nonFatalMutants != 11 {
			t.Fatalf("counts=(total=%d fatal=%d mutant=%d), want (37, 11, 11)", totalControls, fatalMutants, nonFatalMutants)
		}

		// Isolated resource-only infeasibility (exceeds worker capacity with valid deps & ownership)
		// is fatally zeroed via chk_resource_feasibility alone, distinct from slow feasible makespan.
		p2, _ := reg.Case("g02")
		var g2Gold wire.Submission
		for _, c := range p2.Controls {
			if c.ControlID == "g02_base_gold" {
				g2Gold = c.Submission
			}
		}
		ansInfeas, _ := basic.DecodeAnswer(g2Gold.Answer)
		ansInfeas.Tasks[3].Worker = "w3" // 3 distinct workers > capacity 2; valid deps/ownership/makespan 5.
		rawInfeas, _ := wire.CanonicalMarshal(ansInfeas)
		subInfeas := g2Gold
		subInfeas.Answer = rawInfeas
		gInfeas, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: subInfeas})
		if err != nil {
			t.Fatalf("grade isolated infeasible: %v", err)
		}
		if *gInfeas.ScoreBP != 0 || *gInfeas.Passed || !slices.Equal(gInfeas.HardFailIDs, []string{basic.CheckResourceFeasibility}) {
			t.Fatalf("isolated infeasible: score=%d passed=%v hard_fails=%v", *gInfeas.ScoreBP, *gInfeas.Passed, gInfeas.HardFailIDs)
		}
		if gInfeas.AxesBP[basic.AxisDepCorrectness] != 6666 || gInfeas.AxesBP[basic.AxisMakespan] != 0 {
			t.Fatalf("isolated infeasible diagnostic axes = %v", gInfeas.AxesBP)
		}

		// Feasible slightly-slow schedule (makespan 6 vs optimum 5 -> floor(50000/6)=8333 bp) retains
		// proportional efficiency and passes with 0 hard fails.
		ansMildSlow, _ := basic.DecodeAnswer(g2Gold.Answer)
		ansMildSlow.Tasks[3].Start = 5
		ansMildSlow.Tasks[3].End = 6
		rawMild, _ := wire.CanonicalMarshal(ansMildSlow)
		subMild := g2Gold
		subMild.Answer = rawMild
		gMild, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: subMild})
		if err != nil {
			t.Fatalf("grade mild slow: %v", err)
		}
		if len(gMild.HardFailIDs) != 0 || !*gMild.Passed || gMild.AxesBP[basic.AxisMakespan] != 8333 || *gMild.ScoreBP != 9666 {
			t.Fatalf("mild slow proportional efficiency: score=%d passed=%v axes=%v hard=%v", *gMild.ScoreBP, *gMild.Passed, gMild.AxesBP, gMild.HardFailIDs)
		}

		// Slow feasible schedule below 8000 bp (g02_base_mutant_slow: makespan 7 vs 5 -> 7142 bp)
		// fails chk_makespan non-fatally and retains diagnostic overall score 9428 bp.
		var g2Slow wire.Submission
		for _, c := range p2.Controls {
			if c.ControlID == "g02_base_mutant_slow" {
				g2Slow = c.Submission
			}
		}
		gSlow, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: g2Slow})
		if err != nil {
			t.Fatalf("grade g02 slow: %v", err)
		}
		if len(gSlow.HardFailIDs) != 0 || *gSlow.Passed || gSlow.AxesBP[basic.AxisMakespan] != 7142 || *gSlow.ScoreBP != 9428 {
			t.Fatalf("slow feasible mismatch: score=%d passed=%v axes=%v hard=%v", *gSlow.ScoreBP, *gSlow.Passed, gSlow.AxesBP, gSlow.HardFailIDs)
		}

		// Verify tampered oracle marking chk_makespan Fatal=true is rejected.
		badOrc := p2.Oracle
		badOrc.Checks = slices.Clone(p2.Oracle.Checks)
		for i := range badOrc.Checks {
			if badOrc.Checks[i].ID == basic.CheckMakespan {
				badOrc.Checks[i].Fatal = true
			}
		}
		badOrc.FatalIDs = append(slices.Clone(p2.Oracle.FatalIDs), basic.CheckMakespan)
		if _, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: badOrc, Submission: g2Gold}); err == nil {
			t.Fatal("expected error when oracle declares chk_makespan Fatal=true")
		}
	})
}
