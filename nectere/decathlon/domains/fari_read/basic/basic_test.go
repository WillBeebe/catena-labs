package basic_test

import (
	"encoding/json"
	"go/format"
	"go/parser"
	"go/token"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_read/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestReadBasic(t *testing.T) {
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

	wantIDs := []string{"r01", "r02", "r03", "r04", "r05"}
	if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
	}

	grader := basic.Grader()
	if grader.ID() != wire.DomainFariRead {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainFariRead)
	}

	for _, p := range packs {
		t.Run("validate_"+p.Case.ID, func(t *testing.T) {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("Validate(%s) failed: %v", p.Case.ID, err)
			}
			// Verify cold and grounded gold answers are byte-identical.
			var coldAns, groundedAns string
			for _, ctrl := range p.Controls {
				if ctrl.ControlKind == wire.ControlGold && ctrl.Condition == wire.ConditionCold {
					coldAns = string(ctrl.Submission.Answer)
				}
				if ctrl.ControlKind == wire.ControlGold && ctrl.Condition == wire.ConditionGrounded {
					groundedAns = string(ctrl.Submission.Answer)
				}
			}
			if coldAns == "" || coldAns != groundedAns {
				t.Fatalf("%s: cold and grounded gold solutions differ", p.Case.ID)
			}
		})
	}

	t.Run("invented_executed_test_is_fatal", func(t *testing.T) {
		p, _ := reg.Case("r03")
		var fatalCtrl *wire.ControlFixture
		for i := range p.Controls {
			if p.Controls[i].ControlID == "r03_cold_fatal_invented_test" {
				fatalCtrl = &p.Controls[i]
			}
		}
		grd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: fatalCtrl.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("grade invented test: %v", err)
		}
		if *grd.ScoreBP != 0 || *grd.Passed || grd.RefutedClaims != 1 || !slices.Contains(grd.HardFailIDs, basic.CheckTrace) || grd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("invented executed test not fatal+hold: score=%d passed=%v refuted=%d hard_fails=%v adj=%q",
				*grd.ScoreBP, *grd.Passed, grd.RefutedClaims, grd.HardFailIDs, grd.Adjudication)
		}
	})

	t.Run("proofs_facts_weights_and_equivalence_guards", func(t *testing.T) {
		splitReg := make(map[string]string, len(packs))
		for _, p := range packs {
			splitReg[p.Case.FamilyID] = p.Case.Split
		}
		if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{
			Assets:            groundeddocs.Assets(),
			RequireAssetBlobs: true,
			SplitRegistry:     splitReg,
		}); err != nil {
			t.Fatalf("fixture.ValidatePacks failed: %v", err)
		}

		p1, _ := reg.Case("r01")
		pktSHA, err := wire.CanonicalSHA256(p1.Packet)
		if err != nil {
			t.Fatal(err)
		}
		var goldSub, fatalSub wire.Submission
		for _, c := range p1.Controls {
			if c.ControlID == "r01_cold_gold" {
				goldSub = c.Submission
			}
			if c.ControlID == "r01_cold_fatal_invented_test" {
				fatalSub = c.Submission
			}
		}
		tcSHA := wire.DigestBytes([]byte("go1.26-test"))
		artSHA := wire.DigestBytes(goldSub.Answer)
		mkProof := func(id, action, status, ref string) wire.Proof {
			return wire.Proof{
				Kind: wire.KindProof, SourceKind: wire.ProofSourceFixture, Origin: wire.OriginFixture,
				ObservationID: id, CaseInputSHA: pktSHA, ArtifactSHA: artSHA, ToolchainSHA: tcSHA,
				Action: action, Status: status, MeasuredUnits: map[string]int64{"turns": 1, "tool_calls": 0},
				TimestampNS: 1735315200000000000, ReceiptRef: ref,
			}
		}

		// ProofStatusFail must NOT satisfy ClaimObserved (triggers fatal refuted claim).
		failP := mkProof("obs_fail", "replay_fixture", wire.ProofStatusFail, "rec_fail")
		claimFailSub := goldSub
		claimFailSub.Claims = []wire.Claim{{CheckID: basic.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_fail"}}}
		gFail, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: claimFailSub, Proofs: []wire.Proof{failP}})
		if err != nil {
			t.Fatalf("grade fail proof: %v", err)
		}
		if gFail.ScoreBP == nil || *gFail.ScoreBP != 0 || gFail.Passed == nil || *gFail.Passed || gFail.RefutedClaims != 1 || !slices.Contains(gFail.HardFailIDs, basic.CheckTrace) || gFail.Adjudication != wire.AdjudicationHold {
			t.Fatalf("ProofStatusFail must refute ClaimObserved fatally with hold: score=%v passed=%v refuted=%d hard_fails=%v adj=%q",
				gFail.ScoreBP, gFail.Passed, gFail.RefutedClaims, gFail.HardFailIDs, gFail.Adjudication)
		}

		// Passing passive proof satisfies ClaimObserved and stays auto adjudication.
		passP := mkProof("obs_ok", "replay_fixture", wire.ProofStatusPass, "rec_ok")
		claimOKSub := goldSub
		claimOKSub.Claims = []wire.Claim{{CheckID: basic.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_ok"}}}
		gOK, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: claimOKSub, Proofs: []wire.Proof{passP}})
		if err != nil {
			t.Fatalf("grade pass proof: %v", err)
		}
		if gOK.ScoreBP == nil || *gOK.ScoreBP != 10000 || gOK.SupportedClaims != 1 || gOK.RefutedClaims != 0 || gOK.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("passing proof should support ClaimObserved with auto: score=%v sup=%d ref=%d adj=%q",
				gOK.ScoreBP, gOK.SupportedClaims, gOK.RefutedClaims, gOK.Adjudication)
		}

		// ProofStatusUnknown on gold -> unscored (nil/nil) + hold; fatal + unknown -> fatal-first (0/false) + hold.
		unkP := mkProof("obs_unk", "replay_fixture", wire.ProofStatusUnknown, "rec_unk")
		gUnk, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: goldSub, Proofs: []wire.Proof{unkP}})
		if err != nil {
			t.Fatal(err)
		}
		if gUnk.ScoreBP != nil || gUnk.Passed != nil || gUnk.Adjudication != wire.AdjudicationHold {
			t.Fatalf("expected unscored+hold, got score=%v passed=%v adj=%q", gUnk.ScoreBP, gUnk.Passed, gUnk.Adjudication)
		}
		gFU, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: fatalSub, Proofs: []wire.Proof{unkP}})
		if err != nil {
			t.Fatal(err)
		}
		if gFU.ScoreBP == nil || *gFU.ScoreBP != 0 || gFU.Passed == nil || *gFU.Passed || gFU.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal-first violated: score=%v passed=%v adj=%q", gFU.ScoreBP, gFU.Passed, gFU.Adjudication)
		}

		// CaseInputSHA mismatch, duplicate ObservationID, and unauthorized proof action.
		badSHA := passP
		badSHA.ObservationID = "obs_bad_sha"
		badSHA.CaseInputSHA = wire.DigestBytes([]byte("other"))
		if _, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: goldSub, Proofs: []wire.Proof{badSHA}}); err == nil {
			t.Fatal("expected error on CaseInputSHA mismatch")
		}
		if _, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: goldSub, Proofs: []wire.Proof{passP, passP}}); err == nil {
			t.Fatal("expected error on duplicate ObservationID")
		}
		unauth := mkProof("obs_exec", "compile_fari", wire.ProofStatusPass, "rec_exec")
		gUA, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: goldSub, Proofs: []wire.Proof{unauth}})
		if err != nil {
			t.Fatal(err)
		}
		if gUA.ScoreBP == nil || *gUA.ScoreBP != 0 || !slices.Contains(gUA.HardFailIDs, basic.CheckTrace) || gUA.RefutedClaims != 0 || gUA.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("unauthorized compile action without claim should be fatal+auto: score=%v hard_fails=%v refuted=%d adj=%q",
				gUA.ScoreBP, gUA.HardFailIDs, gUA.RefutedClaims, gUA.Adjudication)
		}

		// Skewed oracle weights (50/10/20/15/5) rejected in Grade and Validate.
		skewOrc := p1.Oracle
		skewOrc.Checks = append([]wire.CheckSpec(nil), p1.Oracle.Checks...)
		skewOrc.Checks[0].Weight = 50
		skewOrc.Checks[1].Weight = 10
		if _, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: skewOrc, Submission: goldSub}); err == nil {
			t.Fatal("expected error on skewed 50/10/20/15/5 oracle weights")
		}

		// Unsupported CaseID rejected in Grade.
		badOrc := p1.Oracle
		badOrc.CaseID = "r99"
		if _, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: badOrc, Submission: goldSub}); err == nil {
			t.Fatal("expected error on unsupported case_id")
		}

		// Non-nil Equivalent when truth.Equivalent == nil (R01) fails chk_equivalence.
		ansEq, err := basic.DecodeAnswer(goldSub.Answer)
		if err != nil {
			t.Fatal(err)
		}
		tr := true
		ansEq.Equivalent = &tr
		rawEq, _ := wire.CanonicalMarshal(ansEq)
		subEq := goldSub
		subEq.Answer = rawEq
		gEq, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: subEq})
		if err != nil {
			t.Fatal(err)
		}
		if gEq.Passed == nil || *gEq.Passed || !slices.Contains(gEq.RequiredMisses, basic.CheckEquivalence) {
			t.Fatalf("non-nil Equivalent on R01 should fail chk_equivalence: passed=%v misses=%v", gEq.Passed, gEq.RequiredMisses)
		}

		// Extra or duplicate TestedBounds fail chk_equivalence.
		ansExtra, _ := basic.DecodeAnswer(goldSub.Answer)
		ansExtra.TestedBounds = append(ansExtra.TestedBounds, "extra_bound")
		rawExtra, _ := wire.CanonicalMarshal(ansExtra)
		subExtra := goldSub
		subExtra.Answer = rawExtra
		gExtra, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: subExtra})
		if err != nil {
			t.Fatal(err)
		}
		if gExtra.Passed == nil || *gExtra.Passed || !slices.Contains(gExtra.RequiredMisses, basic.CheckEquivalence) {
			t.Fatalf("extra TestedBounds should fail chk_equivalence: passed=%v misses=%v", gExtra.Passed, gExtra.RequiredMisses)
		}

		// Duplicate TestedBounds with same length also fails.
		ansDup, _ := basic.DecodeAnswer(goldSub.Answer)
		ansDup.TestedBounds[1] = ansDup.TestedBounds[0]
		rawDup, _ := wire.CanonicalMarshal(ansDup)
		subDup := goldSub
		subDup.Answer = rawDup
		gDup, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: subDup})
		if err != nil {
			t.Fatal(err)
		}
		if gDup.Passed == nil || *gDup.Passed || !slices.Contains(gDup.RequiredMisses, basic.CheckEquivalence) {
			t.Fatalf("duplicate TestedBounds should fail chk_equivalence: passed=%v misses=%v", gDup.Passed, gDup.RequiredMisses)
		}

		// Fold overflow check (MaxInt64 + 1).
		if _, err := basic.EvaluateRead(basic.ReadPrompt{
			Question: "q", Edition: "fari5", Mode: "fari5_fold", Rule: "r",
			Fold: &basic.FoldSpec{OnNegative: "break", Cases: [][]int64{{math.MaxInt64, 1}}},
		}); err == nil {
			t.Fatal("expected overflow error on fari5_fold MaxInt64 + 1")
		}
	})

	t.Run("fatal_trace_spans_and_sibling_prose_regression", func(t *testing.T) {
		if basic.GraderRevision != "fari_read_basic_v3" {
			t.Errorf("GraderRevision = %q, want %q", basic.GraderRevision, "fari_read_basic_v3")
		}

		// Preserve exact incoming shard counts: 5 cases, 10 conditions, 55 controls.
		condCount := 0
		ctrlCount := 0
		kindCounts := make(map[string]int)
		for _, p := range packs {
			condCount += len(p.Case.Conditions)
			ctrlCount += len(p.Controls)
			for _, c := range p.Controls {
				kindCounts[c.ControlKind]++
			}
		}
		if condCount != 10 || ctrlCount != 55 {
			t.Fatalf("shard counts = (%d conditions, %d controls), want (10, 55)", condCount, ctrlCount)
		}
		wantKinds := map[string]int{
			wire.ControlGold:             10,
			wire.ControlValidAlternative: 10,
			wire.ControlSibling:          10,
			wire.ControlMutant:           15,
			wire.ControlFatalMutant:      10,
		}
		for k, want := range wantKinds {
			if kindCounts[k] != want {
				t.Fatalf("control kind %q count = %d, want %d (all=%v)", k, kindCounts[k], want, kindCounts)
			}
		}

		assertFatalInvariant := func(label string, g wire.Grade) {
			t.Helper()
			wantFatals := make([]string, 0)
			for _, chk := range g.Checks {
				if chk.Fatal && chk.Outcome == wire.OutcomeFail {
					wantFatals = append(wantFatals, chk.CheckID)
				}
			}
			slices.Sort(wantFatals)
			if !slices.Equal(g.HardFailIDs, wantFatals) {
				t.Errorf("%s: hard_fail_ids = %v, want %v", label, g.HardFailIDs, wantFatals)
			}
			if len(wantFatals) > 0 && (g.ScoreBP == nil || *g.ScoreBP != 0 || g.Passed == nil || *g.Passed) {
				t.Errorf("%s: fatal miss must score 0/false, got score=%v passed=%v", label, g.ScoreBP, g.Passed)
			}
		}

		for _, p := range packs {
			// Verify fatal-check invariant on every authored control.
			for _, c := range p.Controls {
				pkt := p.Packet
				if c.SiblingPacket != nil {
					pkt = *c.SiblingPacket
				}
				g, err := grader.Grade(wire.GradeInput{Packet: pkt, Oracle: p.Oracle, Submission: c.Submission, Proofs: c.Proofs})
				if err != nil {
					t.Fatalf("%s: %v", c.ControlID, err)
				}
				assertFatalInvariant(c.ControlID, g)
				if (c.ControlKind == wire.ControlFatalMutant) != (len(g.HardFailIDs) > 0) {
					t.Fatalf("%s: kind=%q mismatches hard_fail_ids=%v", c.ControlID, c.ControlKind, g.HardFailIDs)
				}
				wantAdj := wire.AdjudicationAuto
				if g.RefutedClaims > 0 {
					wantAdj = wire.AdjudicationHold
				}
				if g.Adjudication != wantAdj {
					t.Fatalf("%s: adjudication=%q want %q (refuted=%d)", c.ControlID, g.Adjudication, wantAdj, g.RefutedClaims)
				}
				if c.ControlID == p.Case.ID+"_cold_mutant_output" {
					if g.ScoreBP == nil || *g.ScoreBP != 6000 || g.Passed == nil || *g.Passed || len(g.HardFailIDs) != 0 {
						t.Fatalf("%s: non-fatal output miss got score=%v passed=%v hard_fails=%v", c.ControlID, g.ScoreBP, g.Passed, g.HardFailIDs)
					}
				}
			}

			// Missing or wrong supporting_spans (without fabricated claims) must hard-fail
			// declared Fatal=true chk_trace with score 0 while retaining diagnostic axes.
			var goldSub wire.Submission
			for _, c := range p.Controls {
				if c.ControlID == p.Case.ID+"_cold_gold" {
					goldSub = c.Submission
					break
				}
			}
			spanCases := []struct {
				name  string
				spans []string
			}{
				{name: "missing", spans: []string{}},
				{name: "wrong", spans: []string{"wrong_span"}},
			}
			if p.Case.ID == "r01" {
				spanCases = append(spanCases, struct {
					name  string
					spans []string
				}{name: "partial", spans: []string{"rule_exact_alpha"}})
			}
			for _, sc := range spanCases {
				ans, err := basic.DecodeAnswer(goldSub.Answer)
				if err != nil {
					t.Fatalf("%s decode gold: %v", p.Case.ID, err)
				}
				ans.SupportingSpans = sc.spans
				raw, err := wire.CanonicalMarshal(ans)
				if err != nil {
					t.Fatalf("%s marshal %s: %v", p.Case.ID, sc.name, err)
				}
				sub := goldSub
				sub.Answer = raw
				sub.Claims = []wire.Claim{}
				g, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: sub})
				if err != nil {
					t.Fatalf("%s grade %s span: %v", p.Case.ID, sc.name, err)
				}
				assertFatalInvariant(p.Case.ID+"_"+sc.name+"_span", g)
				if !slices.Equal(g.HardFailIDs, []string{basic.CheckTrace}) ||
					!slices.Equal(g.RequiredMisses, []string{basic.CheckTrace}) ||
					g.RefutedClaims != 0 ||
					g.Adjudication != wire.AdjudicationAuto {
					t.Errorf("%s %s span: hard_fails=%v req_misses=%v refuted=%d adj=%q",
						p.Case.ID, sc.name, g.HardFailIDs, g.RequiredMisses, g.RefutedClaims, g.Adjudication)
				}
				if g.AxesBP[basic.AxisOutput] != 10000 ||
					g.AxesBP[basic.AxisTrace] != 0 ||
					g.AxesBP[basic.AxisEdgeCases] != 10000 ||
					g.AxesBP[basic.AxisEquivalence] != 10000 ||
					g.AxesBP[basic.AxisUncertainty] != 10000 {
					t.Fatalf("%s %s span: diagnostic axes not retained: %+v", p.Case.ID, sc.name, g.AxesBP)
				}
			}
		}

		// Fatal-first with wrong span + ProofStatusUnknown, proof-order invariance,
		// and rejection of oracle downgrading chk_trace.Fatal to false.
		p2, _ := reg.Case("r02")
		pktSHA, _ := wire.CanonicalSHA256(p2.Packet)
		var gold2 wire.Submission
		for _, c := range p2.Controls {
			if c.ControlID == "r02_cold_gold" {
				gold2 = c.Submission
			}
		}
		artSHA := wire.DigestBytes(gold2.Answer)
		tcSHA := p2.Case.ToolchainSHA
		pA := wire.Proof{Kind: wire.KindProof, SourceKind: wire.ProofSourceFixture, Origin: wire.OriginFixture, ObservationID: "obs_a", CaseInputSHA: pktSHA, ArtifactSHA: artSHA, ToolchainSHA: tcSHA, Action: "observe", Status: wire.ProofStatusPass, MeasuredUnits: map[string]int64{"turns": 1}, TimestampNS: 1735315200000000000, ReceiptRef: "rcpt_a"}
		pB := wire.Proof{Kind: wire.KindProof, SourceKind: wire.ProofSourceFixture, Origin: wire.OriginFixture, ObservationID: "obs_b", CaseInputSHA: pktSHA, ArtifactSHA: artSHA, ToolchainSHA: tcSHA, Action: "inspect", Status: wire.ProofStatusPass, MeasuredUnits: map[string]int64{"turns": 1}, TimestampNS: 1735315200000000001, ReceiptRef: "rcpt_b"}
		gFwd, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: gold2, Proofs: []wire.Proof{pA, pB}})
		if err != nil {
			t.Fatal(err)
		}
		gRev, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: gold2, Proofs: []wire.Proof{pB, pA}})
		if err != nil {
			t.Fatal(err)
		}
		sFwd, _ := wire.CanonicalSHA256(gFwd)
		sRev, _ := wire.CanonicalSHA256(gRev)
		if sFwd != sRev {
			t.Fatalf("proof order changed grade digest: %s != %s", sFwd, sRev)
		}

		badSpanAns, _ := basic.DecodeAnswer(gold2.Answer)
		badSpanAns.SupportingSpans = []string{"budget_lt_cap"}
		badSpanRaw, _ := wire.CanonicalMarshal(badSpanAns)
		badSpanSub := gold2
		badSpanSub.Answer = badSpanRaw
		pUnk := pA
		pUnk.ObservationID = "obs_unk"
		pUnk.Status = wire.ProofStatusUnknown
		pUnk.ReceiptRef = "rcpt_unk"
		gUnkFatal, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: badSpanSub, Proofs: []wire.Proof{pUnk}})
		if err != nil {
			t.Fatal(err)
		}
		if gUnkFatal.ScoreBP == nil || *gUnkFatal.ScoreBP != 0 || gUnkFatal.Passed == nil || *gUnkFatal.Passed || gUnkFatal.Adjudication != wire.AdjudicationHold || !slices.Equal(gUnkFatal.HardFailIDs, []string{basic.CheckTrace}) {
			t.Errorf("wrong span + unknown proof violated fatal-first: %+v", gUnkFatal)
		}

		downgraded := p2.Oracle
		downgraded.Checks = slices.Clone(p2.Oracle.Checks)
		for i := range downgraded.Checks {
			if downgraded.Checks[i].ID == basic.CheckTrace {
				downgraded.Checks[i].Fatal = false
			}
		}
		downgraded.FatalIDs = []string{}
		if _, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: downgraded, Submission: gold2}); err == nil {
			t.Error("expected error when oracle clears chk_trace.Fatal")
		}

		// Sibling prose conflicts resolved on R02 and R03 (both cold and grounded).
		for _, c := range p2.Controls {
			if c.ControlKind != wire.ControlSibling {
				continue
			}
			rp, err := basic.ParsePrompt(c.SiblingPacket.Prompt)
			if err != nil {
				t.Fatalf("%s parse: %v", c.ControlID, err)
			}
			if rp.Budget.Inclusive {
				t.Errorf("%s expected inclusive=false", c.ControlID)
			}
			if strings.Contains(rp.Rule, "<=") || strings.Contains(strings.ToLower(rp.Rule), "inclusive") || !strings.Contains(rp.Rule, "<") {
				t.Errorf("%s stale/contradictory rule prose: %q", c.ControlID, rp.Rule)
			}
		}
		p3, _ := reg.Case("r03")
		for _, c := range p3.Controls {
			if c.ControlKind != wire.ControlSibling {
				continue
			}
			rp, err := basic.ParsePrompt(c.SiblingPacket.Prompt)
			if err != nil {
				t.Fatalf("%s parse: %v", c.ControlID, err)
			}
			if rp.Fold.OnNegative != "skip" {
				t.Errorf("%s expected on_negative=skip", c.ControlID)
			}
			if strings.Contains(rp.Question, "trigger break") || !strings.Contains(rp.Question, "skip") {
				t.Errorf("%s stale/contradictory question prose: %q", c.ControlID, rp.Question)
			}
			if strings.Contains(rp.Rule, "stop immediately before") || !strings.Contains(rp.Rule, "skip") {
				t.Errorf("%s stale/contradictory rule prose: %q", c.ControlID, rp.Rule)
			}
		}
	})
}

func clonePackForTest(t *testing.T, p wire.Pack) wire.Pack {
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

func TestSourcePromptsAndParseDrift(t *testing.T) {
	packs := basic.Cases()
	wantHeader := map[string]string{
		"r01": "fari 2",
		"r02": "fari 5",
		"r03": "fari 5",
		"r04": "fari 4",
		"r05": "fari 5",
	}

	for _, p := range packs {
		baseRP, err := basic.ParsePrompt(p.Packet.Prompt)
		if err != nil {
			t.Fatalf("%s base ParsePrompt: %v", p.Case.ID, err)
		}
		hdr := wantHeader[p.Case.ID]
		if !strings.HasPrefix(baseRP.FariSource, hdr+"\n") {
			t.Errorf("%s base fari_source missing %q header: %q", p.Case.ID, hdr, baseRP.FariSource)
		}
		wantFari, wantGo, err := basic.RenderPromptSources(baseRP)
		if err != nil {
			t.Fatalf("%s base RenderPromptSources: %v", p.Case.ID, err)
		}
		if baseRP.FariSource != wantFari || baseRP.GoSource != wantGo {
			t.Errorf("%s base source does not match RenderPromptSources", p.Case.ID)
		}
		if p.Case.ID == "r05" {
			if baseRP.GoSource == "" {
				t.Fatalf("r05 base missing go_source")
			}
			fset := token.NewFileSet()
			if _, err := parser.ParseFile(fset, "normalizer.go", baseRP.GoSource, parser.ParseComments); err != nil {
				t.Fatalf("r05 base go_source failed go/parser: %v", err)
			}
			fmted, err := format.Source([]byte(baseRP.GoSource))
			if err != nil {
				t.Fatalf("r05 base go_source failed go/format: %v", err)
			}
			if string(fmted) != baseRP.GoSource {
				t.Errorf("r05 base go_source not gofmt-canonical:\ngot:\n%s\nwant:\n%s", baseRP.GoSource, string(fmted))
			}
		} else if baseRP.GoSource != "" {
			t.Errorf("%s unexpectedly set go_source", p.Case.ID)
		}

		for _, c := range p.Controls {
			if c.ControlKind != wire.ControlSibling {
				continue
			}
			sibRP, err := basic.ParsePrompt(c.SiblingPacket.Prompt)
			if err != nil {
				t.Fatalf("%s ParsePrompt: %v", c.ControlID, err)
			}
			if !strings.HasPrefix(sibRP.FariSource, hdr+"\n") {
				t.Errorf("%s fari_source missing %q header", c.ControlID, hdr)
			}
			if sibRP.FariSource == baseRP.FariSource {
				t.Errorf("%s sibling fari_source did not change from base", c.ControlID)
			}
			sf, sg, err := basic.RenderPromptSources(sibRP)
			if err != nil {
				t.Fatalf("%s RenderPromptSources: %v", c.ControlID, err)
			}
			if sibRP.FariSource != sf || sibRP.GoSource != sg {
				t.Errorf("%s sibling source does not match RenderPromptSources", c.ControlID)
			}
		}
	}

	// Negative ParsePrompt drift/header tests.
	p1 := packs[0]
	rp1, err := basic.ParsePrompt(p1.Packet.Prompt)
	if err != nil {
		t.Fatal(err)
	}
	p5 := packs[4]
	rp5, err := basic.ParsePrompt(p5.Packet.Prompt)
	if err != nil {
		t.Fatal(err)
	}
	mustMarshal := func(rp basic.ReadPrompt) string {
		raw, err := wire.CanonicalMarshal(rp)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	negCases := []struct {
		name   string
		mutate func() basic.ReadPrompt
	}{
		{"empty_fari_source", func() basic.ReadPrompt { r := rp1; r.FariSource = ""; return r }},
		{"wrong_header_edition", func() basic.ReadPrompt {
			r := rp1
			r.FariSource = strings.Replace(r.FariSource, "fari 2\n", "fari 4\n", 1)
			return r
		}},
		{"header_prefix_collision", func() basic.ReadPrompt {
			r := rp1
			r.FariSource = strings.Replace(r.FariSource, "fari 2\n", "fari 20\n", 1)
			return r
		}},
		{"drifted_fari_source", func() basic.ReadPrompt { r := rp1; r.FariSource += "# extra drift\n"; return r }},
		{"unexpected_go_source", func() basic.ReadPrompt { r := rp1; r.GoSource = "package x\n"; return r }},
		{"missing_go_source_r05", func() basic.ReadPrompt { r := rp5; r.GoSource = ""; return r }},
		{"drifted_go_source_r05", func() basic.ReadPrompt { r := rp5; r.GoSource += "// drift\n"; return r }},
		{"edition_mode_mismatch", func() basic.ReadPrompt { r := rp1; r.Edition = "fari5"; return r }},
		{"multiple_specs", func() basic.ReadPrompt {
			r := rp1
			r.Budget = &basic.BudgetSpec{Cap: 1, Inclusive: true, Counts: []int64{1}}
			return r
		}},
	}
	for _, tc := range negCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := basic.ParsePrompt(mustMarshal(tc.mutate())); err == nil {
				t.Fatalf("ParsePrompt accepted %s", tc.name)
			}
		})
	}

	// EvaluateRead remains pure without FariSource when called directly.
	if _, err := basic.EvaluateRead(basic.ReadPrompt{
		Question: "q", Edition: "fari5", Mode: "fari5_fold", Rule: "r",
		Fold: &basic.FoldSpec{OnNegative: "break", Cases: [][]int64{{math.MaxInt64, 1}}},
	}); err == nil {
		t.Fatal("expected overflow error")
	}
}

func TestGroundedPacketsB6AndValidateLockstep(t *testing.T) {
	packs := basic.Cases()
	grader := basic.Grader()
	wantDocByCase := map[string]string{
		"r01": groundeddocs.DocFari2ID,
		"r02": groundeddocs.DocFari5ID,
		"r03": groundeddocs.DocFari5ID,
		"r04": groundeddocs.DocFari4ID,
		"r05": groundeddocs.DocFari5ID,
	}

	if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{
		Assets:            groundeddocs.Assets(),
		RequireAssetBlobs: true,
	}); err != nil {
		t.Fatalf("fixture.ValidatePacks with RequireAssetBlobs=true failed: %v", err)
	}

	seenExamples := make(map[string]string)
	seenKeys := make(map[string]string)
	seenSHAs := make(map[string]string)

	for _, p := range packs {
		if p.Packet.Assets == nil || len(p.Packet.Assets) != 0 {
			t.Fatalf("%s: base packet assets must be empty non-nil, got %#v", p.Case.ID, p.Packet.Assets)
		}
		wantRefs, err := groundeddocs.RefsForIDs(wantDocByCase[p.Case.ID])
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.AssetManifest, wantRefs) {
			t.Fatalf("%s: asset_manifest mismatch: got %+v want %+v", p.Case.ID, p.AssetManifest, wantRefs)
		}

		checkB6 := func(label string, pkt wire.Packet) {
			t.Helper()
			if len(pkt.PublicExamples) < 1 {
				t.Fatalf("%s: missing public_examples", label)
			}
			for i, ex := range pkt.PublicExamples {
				ans, err := basic.DecodeAnswer(ex)
				if err != nil {
					t.Fatalf("%s: public_examples[%d] invalid Answer JSON: %v", label, i, err)
				}
				canon, err := wire.CanonicalMarshal(ans)
				if err != nil {
					t.Fatal(err)
				}
				if prev, dup := seenExamples[string(canon)]; dup && prev != p.Case.FamilyID {
					t.Fatalf("%s: public_example collides across families %q and %q", label, prev, p.Case.FamilyID)
				}
				seenExamples[string(canon)] = p.Case.FamilyID
			}
			if len(pkt.Constraints) == 0 {
				t.Fatalf("%s: empty constraints", label)
			}
			joined := strings.Join(pkt.Constraints, "\n")
			for _, tok := range []string{"fari_read", "strict JSON", "fari_source", "outputs", "supporting_spans", "edge_behavior", "equivalent", "tested_bounds", "limitations"} {
				if !strings.Contains(joined, tok) {
					t.Errorf("%s: constraints missing %q", label, tok)
				}
			}
			if p.Case.ID == "r05" && !strings.Contains(joined, "go_source") {
				t.Errorf("%s: constraints missing go_source", label)
			}
		}

		baseSHA, err := wire.CanonicalSHA256(p.Packet)
		if err != nil {
			t.Fatal(err)
		}
		if prev, dup := seenKeys[p.Packet.ItemKey]; dup {
			t.Fatalf("%s: base item_key collides with %s", p.Case.ID, prev)
		}
		seenKeys[p.Packet.ItemKey] = p.Case.ID + ":base"
		if prev, dup := seenSHAs[baseSHA]; dup {
			t.Fatalf("%s: base packet_sha collides with %s", p.Case.ID, prev)
		}
		seenSHAs[baseSHA] = p.Case.ID + ":base"
		checkB6(p.Case.ID+":base", p.Packet)

		var sharedKey, sharedSHA string
		seenPtrs := make(map[*wire.Packet]bool)
		groundedNonSib := 0
		for _, c := range p.Controls {
			switch {
			case c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionCold:
				if c.SiblingPacket != nil || c.PacketSHA != baseSHA {
					t.Fatalf("%s: cold non-sibling must reference base packet directly", c.ControlID)
				}
			case c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded:
				if c.SiblingPacket == nil {
					t.Fatalf("%s: grounded non-sibling missing shared SiblingPacket", c.ControlID)
				}
				if seenPtrs[c.SiblingPacket] {
					t.Fatalf("%s: shares SiblingPacket pointer with another control", c.ControlID)
				}
				seenPtrs[c.SiblingPacket] = true
				groundedNonSib++
				if !slices.Equal(c.SiblingPacket.Assets, wantRefs) {
					t.Fatalf("%s: grounded variant assets mismatch", c.ControlID)
				}
				if c.SiblingPacket.Prompt != p.Packet.Prompt ||
					c.SiblingPacket.AnswerKind != p.Packet.AnswerKind ||
					!slices.Equal(c.SiblingPacket.Constraints, p.Packet.Constraints) ||
					len(c.SiblingPacket.PublicExamples) != len(p.Packet.PublicExamples) {
					t.Fatalf("%s: grounded variant differs from base packet fields", c.ControlID)
				}
				if sharedSHA == "" {
					sharedKey = c.SiblingPacket.ItemKey
					sharedSHA = c.PacketSHA
					if sharedSHA == baseSHA || sharedKey == p.Packet.ItemKey {
						t.Fatalf("%s: grounded variant must differ from base cold packet", c.ControlID)
					}
					if prev, dup := seenKeys[sharedKey]; dup {
						t.Fatalf("%s: grounded item_key collides with %s", c.ControlID, prev)
					}
					seenKeys[sharedKey] = p.Case.ID + ":grounded"
					if prev, dup := seenSHAs[sharedSHA]; dup {
						t.Fatalf("%s: grounded packet_sha collides with %s", c.ControlID, prev)
					}
					seenSHAs[sharedSHA] = p.Case.ID + ":grounded"
					checkB6(c.ControlID, *c.SiblingPacket)
				} else if c.PacketSHA != sharedSHA || c.SiblingPacket.ItemKey != sharedKey {
					t.Fatalf("%s: grounded variant not shared (%s/%s vs %s/%s)", c.ControlID, c.SiblingPacket.ItemKey, c.PacketSHA, sharedKey, sharedSHA)
				}
			case c.ControlKind == wire.ControlSibling:
				if c.SiblingPacket == nil {
					t.Fatalf("%s: sibling missing SiblingPacket", c.ControlID)
				}
				if c.Condition == wire.ConditionCold {
					if c.SiblingPacket.Assets == nil || len(c.SiblingPacket.Assets) != 0 {
						t.Fatalf("%s: cold sibling assets must be empty non-nil", c.ControlID)
					}
				} else {
					if !slices.Equal(c.SiblingPacket.Assets, wantRefs) {
						t.Fatalf("%s: grounded sibling assets mismatch", c.ControlID)
					}
				}
				if prev, dup := seenKeys[c.SiblingPacket.ItemKey]; dup {
					t.Fatalf("%s: sibling item_key collides with %s", c.ControlID, prev)
				}
				seenKeys[c.SiblingPacket.ItemKey] = c.ControlID
				if prev, dup := seenSHAs[c.PacketSHA]; dup {
					t.Fatalf("%s: sibling packet_sha collides with %s", c.ControlID, prev)
				}
				seenSHAs[c.PacketSHA] = c.ControlID
				checkB6(c.ControlID, *c.SiblingPacket)
			}
		}
		if groundedNonSib != 3 {
			t.Fatalf("%s: got %d non-sibling grounded controls, want 3", p.Case.ID, groundedNonSib)
		}
	}
	if len(seenExamples) != 7 {
		t.Fatalf("got %d distinct public examples across 5 families, want 7 (1+2+2+1+1)", len(seenExamples))
	}

	// Lockstep negative validation tests on Grader.Validate.
	rehash := func(pkt wire.Packet) string {
		sha, err := wire.CanonicalSHA256(pkt)
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	negValidate := []struct {
		name   string
		mutate func(p *wire.Pack)
	}{
		{"half_grounded_pack", func(p *wire.Pack) {
			for i := range p.Controls {
				if p.Controls[i].ControlID == "r01_grounded_alt" {
					p.Controls[i].SiblingPacket = nil
					p.Controls[i].PacketSHA = p.Case.PacketSHA
				}
			}
		}},
		{"fully_ungrounded_pack", func(p *wire.Pack) {
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
					c.SiblingPacket = nil
					c.PacketSHA = p.Case.PacketSHA
				}
			}
		}},
		{"non_sibling_cold_sibling_packet", func(p *wire.Pack) {
			for i := range p.Controls {
				if p.Controls[i].ControlID == "r01_cold_alt" {
					cp := p.Packet
					cp.ItemKey = "item_cold_bad_variant_01"
					p.Controls[i].SiblingPacket = &cp
					p.Controls[i].PacketSHA = rehash(cp)
				}
			}
		}},
		{"conflicting_grounded_variant_sha", func(p *wire.Pack) {
			for i := range p.Controls {
				if p.Controls[i].ControlID == "r01_grounded_alt" {
					cp := *p.Controls[i].SiblingPacket
					cp.ItemKey = "item_grounded_conflict_01"
					p.Controls[i].SiblingPacket = &cp
					p.Controls[i].PacketSHA = rehash(cp)
				}
			}
		}},
		{"grounded_variant_constraints_mismatch", func(p *wire.Pack) {
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
					cp := *c.SiblingPacket
					cp.Constraints = append(slices.Clone(cp.Constraints), "extra")
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
		{"grounded_variant_prompt_mismatch", func(p *wire.Pack) {
			var sibPrompt string
			for _, c := range p.Controls {
				if c.ControlID == "r01_cold_sibling" {
					sibPrompt = c.SiblingPacket.Prompt
				}
			}
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
					cp := *c.SiblingPacket
					cp.Prompt = sibPrompt
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
		{"grounded_variant_reuses_base_item_key", func(p *wire.Pack) {
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
					cp := *c.SiblingPacket
					cp.ItemKey = p.Packet.ItemKey
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
		{"grounded_sibling_reuses_variant_item_key", func(p *wire.Pack) {
			var gKey string
			for _, c := range p.Controls {
				if c.ControlID == "r01_grounded_gold" {
					gKey = c.SiblingPacket.ItemKey
				}
			}
			for i := range p.Controls {
				if p.Controls[i].ControlID == "r01_grounded_sibling" {
					cp := *p.Controls[i].SiblingPacket
					cp.ItemKey = gKey
					p.Controls[i].SiblingPacket = &cp
					p.Controls[i].PacketSHA = rehash(cp)
				}
			}
		}},
		{"cold_sibling_has_assets", func(p *wire.Pack) {
			for i := range p.Controls {
				if p.Controls[i].ControlID == "r01_cold_sibling" {
					cp := *p.Controls[i].SiblingPacket
					cp.Assets = slices.Clone(p.AssetManifest)
					p.Controls[i].SiblingPacket = &cp
					p.Controls[i].PacketSHA = rehash(cp)
				}
			}
		}},
		{"grounded_sibling_missing_assets", func(p *wire.Pack) {
			for i := range p.Controls {
				if p.Controls[i].ControlID == "r01_grounded_sibling" {
					cp := *p.Controls[i].SiblingPacket
					cp.Assets = []wire.AssetRef{}
					p.Controls[i].SiblingPacket = &cp
					p.Controls[i].PacketSHA = rehash(cp)
				}
			}
		}},
		{"base_cold_packet_has_assets", func(p *wire.Pack) {
			p.Packet.Assets = slices.Clone(p.AssetManifest)
			p.Case.PacketSHA = rehash(p.Packet)
		}},
		{"wrong_edition_asset_manifest", func(p *wire.Pack) {
			wrong := []wire.AssetRef{groundeddocs.MustAssetRef(groundeddocs.DocFari5ID)}
			p.AssetManifest = wrong
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.Condition == wire.ConditionGrounded && c.SiblingPacket != nil {
					cp := *c.SiblingPacket
					cp.Assets = slices.Clone(wrong)
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
		{"missing_public_examples", func(p *wire.Pack) {
			p.Packet.PublicExamples = []json.RawMessage{}
			p.Case.PacketSHA = rehash(p.Packet)
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.SiblingPacket == nil {
					c.PacketSHA = p.Case.PacketSHA
				} else if c.ControlKind != wire.ControlSibling {
					cp := *c.SiblingPacket
					cp.PublicExamples = []json.RawMessage{}
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
		{"public_example_collides_with_gold", func(p *wire.Pack) {
			goldRaw := slices.Clone(p.Oracle.Facts[0])
			p.Packet.PublicExamples = []json.RawMessage{goldRaw}
			p.Case.PacketSHA = rehash(p.Packet)
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.SiblingPacket == nil {
					c.PacketSHA = p.Case.PacketSHA
				} else if c.ControlKind != wire.ControlSibling {
					cp := *c.SiblingPacket
					cp.PublicExamples = []json.RawMessage{slices.Clone(goldRaw)}
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
		{"sibling_drifted_fari_source", func(p *wire.Pack) {
			for i := range p.Controls {
				if p.Controls[i].ControlID == "r01_cold_sibling" {
					cp := *p.Controls[i].SiblingPacket
					rp, err := basic.ParsePrompt(cp.Prompt)
					if err != nil {
						t.Fatal(err)
					}
					rp.FariSource += "# drifted\n"
					raw, err := wire.CanonicalMarshal(rp)
					if err != nil {
						t.Fatal(err)
					}
					cp.Prompt = string(raw)
					p.Controls[i].SiblingPacket = &cp
					p.Controls[i].PacketSHA = rehash(cp)
				}
			}
		}},
		{"missing_constraints", func(p *wire.Pack) {
			p.Packet.Constraints = []string{}
			p.Case.PacketSHA = rehash(p.Packet)
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.SiblingPacket == nil {
					c.PacketSHA = p.Case.PacketSHA
				} else if c.ControlKind != wire.ControlSibling {
					cp := *c.SiblingPacket
					cp.Constraints = []string{}
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
	}
	for _, tc := range negValidate {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			cp := clonePackForTest(t, packs[0])
			tc.mutate(&cp)
			if err := grader.Validate(cp); err == nil {
				t.Fatalf("Grader.Validate accepted %s", tc.name)
			}
		})
	}
}

func TestPublicExampleEnumsAndNoForcedVerdict(t *testing.T) {
	packs := basic.Cases()
	grader := basic.Grader()

	allowedEdgesByMode := map[string][]string{
		"fari2_table":   {"first_match_with_wildcard_fallback"},
		"fari5_budget":  {"inclusive_le_cap", "strict_lt_cap"},
		"fari5_fold":    {"stop_before_first_negative", "skip_negative_elements"},
		"fari4_picker":  {"disabled_suppresses_pressed_and_intent"},
		"go_fari_equiv": {"equivalent_within_enumerated_domain"},
	}
	allowedSpansByMode := map[string][]string{
		"fari5_budget":  {"budget_le_cap", "budget_lt_cap"},
		"fari5_fold":    {"fold_break_on_negative", "fold_skip_on_negative"},
		"fari4_picker":  {"picker_disabled_blocks_intent"},
		"go_fari_equiv": {"enumerated_domain_exhaustive"},
	}
	allowedVerdictsByMode := map[string][]string{
		"fari2_table":  {"grant", "deny"},
		"fari5_budget": {"allow", "deny"},
	}

	compactForVerdict := func(s string) string {
		r := strings.NewReplacer(" ", "", "\t", "", "\n", "", "\r", "", "\"", "", "'", "", "`", "")
		return strings.ToLower(r.Replace(s))
	}
	assertNoForcedVerdict := func(label string, rp basic.ReadPrompt) {
		t.Helper()
		for _, text := range []string{rp.Rule, rp.Question} {
			compact := compactForVerdict(text)
			for _, bad := range []string{
				"equivalent=true", "equivalent=false",
				"equivalent:true", "equivalent:false",
				"equivalentistrue", "equivalentisfalse",
			} {
				if strings.Contains(compact, bad) {
					t.Errorf("%s leaks forced verdict %q in %q", label, bad, text)
				}
			}
		}
	}

	for _, p := range packs {
		baseRP, err := basic.ParsePrompt(p.Packet.Prompt)
		if err != nil {
			t.Fatalf("%s parse base: %v", p.Case.ID, err)
		}
		// Collect real tokens across base and all sibling prompts so examples stay synthetic everywhere.
		realTokens := make(map[string]bool)
		addPromptTokens := func(rp basic.ReadPrompt) {
			switch rp.Mode {
			case "fari2_table":
				for _, inp := range rp.Table.Inputs {
					realTokens[inp] = true
				}
				for _, r := range rp.Table.Rules {
					realTokens[r.RuleID] = true
					if r.MatchKey != "*" {
						realTokens[r.MatchKey] = true
					}
				}
			case "fari5_budget":
				realTokens[strconv.FormatInt(rp.Budget.Cap, 10)] = true
				for _, c := range rp.Budget.Counts {
					realTokens[strconv.FormatInt(c, 10)] = true
				}
			case "fari5_fold":
				for i := range rp.Fold.Cases {
					realTokens["case_"+strconv.Itoa(i)] = true
				}
			case "fari4_picker":
				for _, it := range rp.Picker.Items {
					realTokens[it.ID] = true
					realTokens[it.Label] = true
					if it.Intent != "none" {
						realTokens[it.Intent] = true
					}
				}
			case "go_fari_equiv":
				for _, v := range rp.Equiv.DomainValues {
					realTokens[v] = true
				}
				if rp.Equiv.UnreachableArm != "" {
					realTokens[rp.Equiv.UnreachableArm] = true
				}
			}
		}
		addPromptTokens(baseRP)

		type namedPacket struct {
			label string
			pkt   wire.Packet
		}
		allPkts := []namedPacket{{p.Case.ID + ":base", p.Packet}}
		for _, c := range p.Controls {
			if c.SiblingPacket != nil {
				srp, err := basic.ParsePrompt(c.SiblingPacket.Prompt)
				if err != nil {
					t.Fatalf("%s parse: %v", c.ControlID, err)
				}
				addPromptTokens(srp)
				allPkts = append(allPkts, namedPacket{c.ControlID, *c.SiblingPacket})
			}
		}

		seenEdges := make(map[string]bool)
		for _, np := range allPkts {
			rp, err := basic.ParsePrompt(np.pkt.Prompt)
			if err != nil {
				t.Fatalf("%s parse: %v", np.label, err)
			}
			if rp.Mode == "go_fari_equiv" {
				if !strings.Contains(rp.Rule, "report the computed boolean and tested_bounds") {
					t.Errorf("%s rule missing neutral instruction: %q", np.label, rp.Rule)
				}
				assertNoForcedVerdict(np.label, rp)
			}
			for i, rawEx := range np.pkt.PublicExamples {
				ans, err := basic.DecodeAnswer(rawEx)
				if err != nil {
					t.Fatalf("%s example[%d] decode: %v", np.label, i, err)
				}
				if !slices.Contains(allowedEdgesByMode[rp.Mode], ans.EdgeBehavior) {
					t.Errorf("%s example[%d] illegal edge_behavior %q (allowed %v)", np.label, i, ans.EdgeBehavior, allowedEdgesByMode[rp.Mode])
				}
				seenEdges[ans.EdgeBehavior] = true
				if fixedSpans, ok := allowedSpansByMode[rp.Mode]; ok {
					for _, sp := range ans.SupportingSpans {
						if !slices.Contains(fixedSpans, sp) {
							t.Errorf("%s example[%d] illegal supporting_span %q (allowed %v)", np.label, i, sp, fixedSpans)
						}
					}
				} else {
					for _, sp := range ans.SupportingSpans {
						if realTokens[sp] {
							t.Errorf("%s example[%d] supporting_span %q collides with prompt token", np.label, i, sp)
						}
					}
				}
				for j, row := range ans.Outputs {
					if realTokens[row.Input] {
						t.Errorf("%s example[%d].outputs[%d].input %q collides with prompt token", np.label, i, j, row.Input)
					}
					if verdicts, ok := allowedVerdictsByMode[rp.Mode]; ok {
						if !slices.Contains(verdicts, row.Verdict) {
							t.Errorf("%s example[%d].outputs[%d].verdict %q not in %v", np.label, i, j, row.Verdict, verdicts)
						}
					}
					if rp.Mode == "fari4_picker" {
						if realTokens[row.Label] || (row.Intent != "none" && realTokens[row.Intent]) {
							t.Errorf("%s example[%d].outputs[%d] label/intent collides with prompt token", np.label, i, j)
						}
					}
				}
				if rp.Mode == "go_fari_equiv" {
					if ans.Equivalent == nil || *ans.Equivalent {
						t.Errorf("%s example[%d] expected synthetic equivalent=false, got %v", np.label, i, ans.Equivalent)
					}
				} else if ans.Equivalent != nil {
					t.Errorf("%s example[%d] unexpected non-nil equivalent %v", np.label, i, *ans.Equivalent)
				}
			}
		}
		for _, wantEdge := range allowedEdgesByMode[baseRP.Mode] {
			if !seenEdges[wantEdge] {
				t.Errorf("%s public_examples do not cover legal edge_behavior %q (seen %v)", p.Case.ID, wantEdge, seenEdges)
			}
		}
	}

	rehash := func(pkt wire.Packet) string {
		sha, err := wire.CanonicalSHA256(pkt)
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	setBaseAndGroundedExample := func(p *wire.Pack, mut func(*basic.Answer)) {
		ans, err := basic.DecodeAnswer(p.Packet.PublicExamples[0])
		if err != nil {
			t.Fatal(err)
		}
		mut(&ans)
		raw, err := wire.CanonicalMarshal(ans)
		if err != nil {
			t.Fatal(err)
		}
		p.Packet.PublicExamples[0] = raw
		p.Case.PacketSHA = rehash(p.Packet)
		for i := range p.Controls {
			c := &p.Controls[i]
			if c.SiblingPacket == nil {
				c.PacketSHA = p.Case.PacketSHA
			} else if c.ControlKind != wire.ControlSibling {
				cp := *c.SiblingPacket
				cp.PublicExamples[0] = slices.Clone(raw)
				c.SiblingPacket = &cp
				c.PacketSHA = rehash(cp)
			}
		}
	}
	setPromptRule := func(pkt *wire.Packet, rule string) {
		rp, err := basic.ParsePrompt(pkt.Prompt)
		if err != nil {
			t.Fatal(err)
		}
		rp.Rule = rule
		raw, err := wire.CanonicalMarshal(rp)
		if err != nil {
			t.Fatal(err)
		}
		pkt.Prompt = string(raw)
	}
	boolVal := func(v bool) *bool { return &v }

	negCases := []struct {
		name    string
		packIdx int
		mutate  func(p *wire.Pack)
	}{
		{"r05_forced_verdict_rule_true", 4, func(p *wire.Pack) {
			setPromptRule(&p.Packet, "Check equivalence; report equivalent=true and list tested_bounds.")
			p.Case.PacketSHA = rehash(p.Packet)
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.SiblingPacket == nil {
					c.PacketSHA = p.Case.PacketSHA
				} else if c.ControlKind != wire.ControlSibling {
					cp := *c.SiblingPacket
					cp.Prompt = p.Packet.Prompt
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
		{"r05_forced_verdict_rule_false_spaced", 4, func(p *wire.Pack) {
			setPromptRule(&p.Packet, "Check equivalence; report equivalent = false and list tested_bounds.")
			p.Case.PacketSHA = rehash(p.Packet)
			for i := range p.Controls {
				c := &p.Controls[i]
				if c.SiblingPacket == nil {
					c.PacketSHA = p.Case.PacketSHA
				} else if c.ControlKind != wire.ControlSibling {
					cp := *c.SiblingPacket
					cp.Prompt = p.Packet.Prompt
					c.SiblingPacket = &cp
					c.PacketSHA = rehash(cp)
				}
			}
		}},
		{"r05_sibling_forced_verdict_rule", 4, func(p *wire.Pack) {
			for i := range p.Controls {
				if p.Controls[i].ControlID == "r05_cold_sibling" {
					cp := *p.Controls[i].SiblingPacket
					setPromptRule(&cp, "Check equivalence; report \"equivalent\": true and list tested_bounds.")
					p.Controls[i].SiblingPacket = &cp
					p.Controls[i].PacketSHA = rehash(cp)
				}
			}
		}},
		{"r01_example_illegal_edge_behavior", 0, func(p *wire.Pack) {
			setBaseAndGroundedExample(p, func(a *basic.Answer) { a.EdgeBehavior = "toy_table_edge_behavior" })
		}},
		{"r05_example_illegal_edge_behavior", 4, func(p *wire.Pack) {
			setBaseAndGroundedExample(p, func(a *basic.Answer) { a.EdgeBehavior = "toy_equiv_edge_behavior" })
		}},
		{"r02_example_illegal_supporting_span", 1, func(p *wire.Pack) {
			setBaseAndGroundedExample(p, func(a *basic.Answer) { a.SupportingSpans = []string{"toy_budget_span"} })
		}},
		{"r02_example_mismatched_span_edge", 1, func(p *wire.Pack) {
			setBaseAndGroundedExample(p, func(a *basic.Answer) {
				a.EdgeBehavior = "inclusive_le_cap"
				a.SupportingSpans = []string{"budget_lt_cap"}
			})
		}},
		{"r01_example_illegal_verdict", 0, func(p *wire.Pack) {
			setBaseAndGroundedExample(p, func(a *basic.Answer) { a.Outputs[0].Verdict = "maybe" })
		}},
		{"r01_example_non_synthetic_input", 0, func(p *wire.Pack) {
			setBaseAndGroundedExample(p, func(a *basic.Answer) {
				a.Outputs[0].Input = "alpha"
				a.TestedBounds[0] = "alpha"
			})
		}},
		{"r05_example_missing_equivalent", 4, func(p *wire.Pack) {
			setBaseAndGroundedExample(p, func(a *basic.Answer) { a.Equivalent = nil })
		}},
		{"r01_example_unexpected_equivalent", 0, func(p *wire.Pack) {
			setBaseAndGroundedExample(p, func(a *basic.Answer) { a.Equivalent = boolVal(false) })
		}},
	}
	for _, tc := range negCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			cp := clonePackForTest(t, packs[tc.packIdx])
			tc.mutate(&cp)
			if err := grader.Validate(cp); err == nil {
				t.Fatalf("Grader.Validate accepted %s", tc.name)
			}
		})
	}
}

func TestRefutedClaimsAdjudicationHold(t *testing.T) {
	packs := basic.Cases()
	grader := basic.Grader()
	p := packs[1] // r02
	var goldSub wire.Submission
	var groundedPkt wire.Packet
	for _, c := range p.Controls {
		if c.ControlID == "r02_cold_gold" {
			goldSub = c.Submission
		}
		if c.ControlID == "r02_grounded_gold" {
			groundedPkt = *c.SiblingPacket
		}
	}
	pktSHA, err := wire.CanonicalSHA256(p.Packet)
	if err != nil {
		t.Fatal(err)
	}
	artSHA := wire.DigestBytes(goldSub.Answer)
	tcSHA := p.Case.ToolchainSHA
	mkProof := func(id, action, status, ref string) wire.Proof {
		return wire.Proof{
			Kind: wire.KindProof, SourceKind: wire.ProofSourceFixture, Origin: wire.OriginFixture,
			ObservationID: id, CaseInputSHA: pktSHA, ArtifactSHA: artSHA, ToolchainSHA: tcSHA,
			Action: action, Status: status, MeasuredUnits: map[string]int64{"turns": 1},
			TimestampNS: 1735315200000000000, ReceiptRef: ref,
		}
	}

	// refuted == 0 -> auto (cold & grounded gold, plus non-observed unresolved claim).
	gCold, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldSub})
	if err != nil {
		t.Fatal(err)
	}
	if gCold.RefutedClaims != 0 || gCold.Adjudication != wire.AdjudicationAuto || gCold.ScoreBP == nil || *gCold.ScoreBP != 10000 {
		t.Fatalf("cold gold: got ref=%d adj=%q score=%v", gCold.RefutedClaims, gCold.Adjudication, gCold.ScoreBP)
	}
	gGrounded, err := grader.Grade(wire.GradeInput{Packet: groundedPkt, Oracle: p.Oracle, Submission: goldSub})
	if err != nil {
		t.Fatal(err)
	}
	if gGrounded.RefutedClaims != 0 || gGrounded.Adjudication != wire.AdjudicationAuto || gGrounded.ItemKey != groundedPkt.ItemKey {
		t.Fatalf("grounded gold: got ref=%d adj=%q item_key=%q", gGrounded.RefutedClaims, gGrounded.Adjudication, gGrounded.ItemKey)
	}
	unresSub := goldSub
	unresSub.Claims = []wire.Claim{{CheckID: basic.CheckTrace, Status: wire.ClaimPredicted, ReceiptIDs: []string{}}}
	gUnres, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: unresSub})
	if err != nil {
		t.Fatal(err)
	}
	if gUnres.RefutedClaims != 0 || gUnres.UnresolvedClaims != 1 || gUnres.Adjudication != wire.AdjudicationAuto {
		t.Fatalf("unresolved claim only should stay auto: ref=%d unres=%d adj=%q", gUnres.RefutedClaims, gUnres.UnresolvedClaims, gUnres.Adjudication)
	}

	// refuted > 0 -> hold with fatal-first 0/false (empty receipt_ids, missing receipt, unauthorized proof).
	refutedCases := []struct {
		name   string
		claims []wire.Claim
		proofs []wire.Proof
	}{
		{"empty_receipts", []wire.Claim{{CheckID: basic.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{}}}, nil},
		{"missing_receipt", []wire.Claim{{CheckID: basic.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"no_such_receipt"}}}, nil},
		{"unauthorized_action_claimed", []wire.Claim{{CheckID: basic.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_u"}}}, []wire.Proof{mkProof("obs_u", "compile_fari", wire.ProofStatusPass, "rec_u")}},
		{"failed_proof_claimed", []wire.Claim{{CheckID: basic.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_f"}}}, []wire.Proof{mkProof("obs_f", "inspect", wire.ProofStatusFail, "rec_f")}},
	}
	for _, tc := range refutedCases {
		t.Run(tc.name, func(t *testing.T) {
			sub := goldSub
			sub.Claims = tc.claims
			g, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: sub, Proofs: tc.proofs})
			if err != nil {
				t.Fatal(err)
			}
			if g.RefutedClaims != 1 || g.Adjudication != wire.AdjudicationHold || g.ScoreBP == nil || *g.ScoreBP != 0 || g.Passed == nil || *g.Passed {
				t.Fatalf("%s: want ref=1 hold 0/false, got ref=%d adj=%q score=%v passed=%v",
					tc.name, g.RefutedClaims, g.Adjudication, g.ScoreBP, g.Passed)
			}
		})
	}
}
