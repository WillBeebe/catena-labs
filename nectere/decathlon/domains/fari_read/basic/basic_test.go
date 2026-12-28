package basic_test

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_read/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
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
		if *grd.ScoreBP != 0 || *grd.Passed || grd.RefutedClaims != 1 || !slices.Contains(grd.HardFailIDs, basic.CheckTrace) {
			t.Fatalf("invented executed test not fatal: score=%d passed=%v refuted=%d hard_fails=%v",
				*grd.ScoreBP, *grd.Passed, grd.RefutedClaims, grd.HardFailIDs)
		}
	})

	t.Run("proofs_facts_weights_and_equivalence_guards", func(t *testing.T) {
		splitReg := make(map[string]string, len(packs))
		for _, p := range packs {
			splitReg[p.Case.FamilyID] = p.Case.Split
		}
		if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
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
		if gFail.ScoreBP == nil || *gFail.ScoreBP != 0 || gFail.RefutedClaims != 1 || !slices.Contains(gFail.HardFailIDs, basic.CheckTrace) {
			t.Fatalf("ProofStatusFail must refute ClaimObserved fatally: score=%v refuted=%d hard_fails=%v", gFail.ScoreBP, gFail.RefutedClaims, gFail.HardFailIDs)
		}

		// Passing passive proof satisfies ClaimObserved.
		passP := mkProof("obs_ok", "replay_fixture", wire.ProofStatusPass, "rec_ok")
		claimOKSub := goldSub
		claimOKSub.Claims = []wire.Claim{{CheckID: basic.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"rec_ok"}}}
		gOK, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p1.Oracle, Submission: claimOKSub, Proofs: []wire.Proof{passP}})
		if err != nil {
			t.Fatalf("grade pass proof: %v", err)
		}
		if gOK.ScoreBP == nil || *gOK.ScoreBP != 10000 || gOK.SupportedClaims != 1 || gOK.RefutedClaims != 0 {
			t.Fatalf("passing proof should support ClaimObserved: score=%v sup=%d ref=%d", gOK.ScoreBP, gOK.SupportedClaims, gOK.RefutedClaims)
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
		if gUA.ScoreBP == nil || *gUA.ScoreBP != 0 || !slices.Contains(gUA.HardFailIDs, basic.CheckTrace) {
			t.Fatalf("unauthorized compile action not fatal: score=%v hard_fails=%v", gUA.ScoreBP, gUA.HardFailIDs)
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
		if basic.GraderRevision != "fari_read_basic_v2" {
			t.Errorf("GraderRevision = %q, want %q", basic.GraderRevision, "fari_read_basic_v2")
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
					g.RefutedClaims != 0 {
					t.Errorf("%s %s span: hard_fails=%v req_misses=%v refuted=%d",
						p.Case.ID, sc.name, g.HardFailIDs, g.RequiredMisses, g.RefutedClaims)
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
