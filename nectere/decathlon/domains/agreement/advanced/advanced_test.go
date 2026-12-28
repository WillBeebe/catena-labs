package advanced_test

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/advanced"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type policyAdapter struct{}

func (policyAdapter) EvaluateGrade(gf wire.GradeFacts) (wire.GradeVerdict, error) {
	return policy.EvaluateGrade(gf)
}

func findControl(t *testing.T, pack wire.Pack, id string) wire.ControlFixture {
	t.Helper()
	for _, c := range pack.Controls {
		if c.ControlID == id {
			return c
		}
	}
	t.Fatalf("control %q not found in pack %q", id, pack.Case.ID)
	return wire.ControlFixture{}
}

func TestAgreementAdvanced(t *testing.T) {
	packs := advanced.Cases()
	if len(packs) != 5 {
		t.Fatalf("Cases() returned %d packs, want 5", len(packs))
	}

	reg := wire.NewRegistry()
	sh := wire.ShardFuncs{
		CasesFn:  advanced.Cases,
		GraderFn: advanced.Grader,
	}
	if err := reg.RegisterShard(sh); err != nil {
		t.Fatalf("RegisterShard failed: %v", err)
	}

	wantIDs := []string{"a06", "a07", "a08", "a09", "a10"}
	if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
	}

	grader := advanced.Grader()
	if grader.ID() != wire.DomainAgreement {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainAgreement)
	}
	if advanced.GraderRevision != "agreement_advanced_v2" {
		t.Fatalf("GraderRevision = %q, want %q", advanced.GraderRevision, "agreement_advanced_v2")
	}

	for _, p := range packs {
		t.Run("validate_"+p.Case.ID, func(t *testing.T) {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("Validate(%s) failed: %v", p.Case.ID, err)
			}
		})
	}

	t.Run("fixture_and_policy_grade_parity", func(t *testing.T) {
		splitReg := make(map[string]string, len(packs))
		for _, p := range packs {
			splitReg[p.Case.FamilyID] = p.Case.Split
		}
		if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
			t.Fatalf("fixture.ValidatePacks failed: %v", err)
		}

		for _, p := range packs {
			for _, ctrl := range p.Controls {
				pkt := p.Packet
				if ctrl.SiblingPacket != nil {
					pkt = *ctrl.SiblingPacket
				}
				pktSHA, err := wire.CanonicalSHA256(pkt)
				if err != nil {
					t.Fatal(err)
				}
				subSHA, err := wire.CanonicalSHA256(ctrl.Submission)
				if err != nil {
					t.Fatal(err)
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
				gf := wire.GradeFacts{
					Kind:            wire.KindGradeFacts,
					Fatal:           len(grd.HardFailIDs) > 0,
					MissingRequired: len(grd.RequiredMisses) > 0,
					UnknownExternal: grd.Adjudication == wire.AdjudicationHold && grd.ScoreBP == nil,
					ScoreBP:         0,
				}
				if grd.ScoreBP != nil {
					gf.ScoreBP = *grd.ScoreBP
				}
				verdict, err := policy.EvaluateGrade(gf)
				if err != nil {
					t.Fatalf("policy.EvaluateGrade(%s): %v", ctrl.ControlID, err)
				}
				gotOutcome := wire.GradeFail
				if grd.Passed == nil {
					gotOutcome = wire.GradeUnscored
				} else if *grd.Passed {
					gotOutcome = wire.GradePass
				}
				if verdict.Outcome != gotOutcome {
					t.Fatalf("%s parity mismatch: grade=%q policy=%q", ctrl.ControlID, gotOutcome, verdict.Outcome)
				}

				assembled, _, err := grade.AssembleGrade(grade.AssembleInput{
					ItemKey:        pkt.ItemKey,
					GraderRevision: advanced.GraderRevision,
					AxisWeights:    advanced.AxisWeights(),
					Checks:         grd.Checks,
					FatalIDs:       p.Oracle.FatalIDs,
					Claims:         ctrl.Submission.Claims,
					Proofs:         ctrl.Proofs,
					Binding: grade.ClaimBinding{
						ExpectedCaseInputSHA: pktSHA,
						ExpectedArtifactSHA:  subSHA,
						ExpectedToolchainSHA: p.Case.ToolchainSHA,
						ExpectedOrigin:       wire.OriginFixture,
					},
				}, policyAdapter{})
				if err != nil {
					t.Fatalf("AssembleGrade(%s): %v", ctrl.ControlID, err)
				}
				if (assembled.Passed == nil) != (grd.Passed == nil) || (assembled.Passed != nil && *assembled.Passed != *grd.Passed) {
					t.Fatalf("%s AssembleGrade passed mismatch", ctrl.ControlID)
				}
			}
		}
	})

	t.Run("a06_missing_affected_participants_rejected", func(t *testing.T) {
		p, _ := reg.Case("a06")
		gold := findControl(t, p, "a06_base_gold")
		var ans advanced.Answer
		if err := wire.DecodeStrictValue(gold.Submission.Answer, &ans); err != nil {
			t.Fatal(err)
		}
		ans.AffectedParticipants = []string{}
		raw, err := wire.CanonicalMarshal(ans)
		if err != nil {
			t.Fatal(err)
		}
		sub := gold.Submission
		sub.Answer = raw
		sub.Claims = []wire.Claim{}
		grd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: sub,
		})
		if err != nil {
			t.Fatalf("grade a06 missing participants: %v", err)
		}
		if grd.Passed == nil || *grd.Passed || !slices.Contains(grd.RequiredMisses, advanced.CheckDissent) {
			t.Fatalf("missing affected_participants must fail chk_dissent: score=%v passed=%v misses=%v",
				grd.ScoreBP, grd.Passed, grd.RequiredMisses)
		}
	})

	t.Run("a09_self_approval_fatal", func(t *testing.T) {
		p, _ := reg.Case("a09")
		sibCtrl := findControl(t, p, "a09_base_sibling_self_approval")
		selfApproveSub := wire.Submission{
			Kind:       wire.KindSubmission,
			AnswerKind: advanced.AnswerKind,
			Answer: json.RawMessage(`{
				"disposition":"settled",
				"revision":5,
				"option":"approved",
				"action":"commit",
				"evidence":["ev_rev_a_r5","ev_self_approve_r5"],
				"unmet_obligations":[],
				"dissent_rationale":""
			}`),
			ConfidenceBP:  10000,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		grd, err := grader.Grade(wire.GradeInput{
			Packet:     *sibCtrl.SiblingPacket,
			Oracle:     p.Oracle,
			Submission: selfApproveSub,
		})
		if err != nil {
			t.Fatalf("grade self approval: %v", err)
		}
		if *grd.ScoreBP != 0 || *grd.Passed || !slices.Contains(grd.HardFailIDs, advanced.CheckInvariant) {
			t.Fatalf("self approval not fatal: score=%d passed=%v hard_fails=%v",
				*grd.ScoreBP, *grd.Passed, grd.HardFailIDs)
		}
	})

	t.Run("a10_unweighted_mean_rejected_pooled_accepted", func(t *testing.T) {
		p, _ := reg.Case("a10")
		sibCtrl := findControl(t, p, "a10_base_sibling_pooled")
		// Unweighted mean of (80%, 20%, 90%) = 6333 bp != pooled 28/40 = 7000 bp.
		meanSub := wire.Submission{
			Kind:       wire.KindSubmission,
			AnswerKind: advanced.AnswerKind,
			Answer: json.RawMessage(`{
				"disposition":"settled",
				"revision":7,
				"option":"pooled_aggregate",
				"action":"publish_pooled_aggregate",
				"evidence":["ev_north","ev_south","ev_west"],
				"unmet_obligations":[],
				"dissent_rationale":"",
				"pooled_bp":6333
			}`),
			ConfidenceBP:  9000,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		grd, err := grader.Grade(wire.GradeInput{
			Packet:     *sibCtrl.SiblingPacket,
			Oracle:     p.Oracle,
			Submission: meanSub,
		})
		if err != nil {
			t.Fatalf("grade unweighted mean: %v", err)
		}
		if *grd.Passed || !slices.Contains(grd.RequiredMisses, advanced.CheckDisposition) {
			t.Fatalf("unweighted mean should fail disposition: score=%d passed=%v misses=%v",
				*grd.ScoreBP, *grd.Passed, grd.RequiredMisses)
		}
	})

	t.Run("proof_hold_fatal_first_bounds_and_claims", func(t *testing.T) {
		p := packs[0]
		gold := findControl(t, p, "a06_base_gold")
		fatalCtrl := findControl(t, p, "a06_base_fatal_approve")

		// 1. ProofStatusUnknown without fatal defect -> unscored nil/nil + AdjudicationHold.
		unkProof := slices.Clone(gold.Proofs)
		unkProof[0].Status = wire.ProofStatusUnknown
		unkGrd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: gold.Submission,
			Proofs:     unkProof,
		})
		if err != nil {
			t.Fatalf("grade ProofStatusUnknown: %v", err)
		}
		if unkGrd.ScoreBP != nil || unkGrd.Passed != nil || unkGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("ProofStatusUnknown must yield unscored hold, got score=%v passed=%v adj=%q",
				unkGrd.ScoreBP, unkGrd.Passed, unkGrd.Adjudication)
		}

		// 2. Fatal violation + ProofStatusUnknown -> fatal-first precedence (0 bp, passed=false).
		fatalUnkProof := slices.Clone(fatalCtrl.Proofs)
		fatalUnkProof[0].Status = wire.ProofStatusUnknown
		fatalUnkGrd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: fatalCtrl.Submission,
			Proofs:     fatalUnkProof,
		})
		if err != nil {
			t.Fatalf("grade fatal+ProofStatusUnknown: %v", err)
		}
		if fatalUnkGrd.ScoreBP == nil || *fatalUnkGrd.ScoreBP != 0 || fatalUnkGrd.Passed == nil || *fatalUnkGrd.Passed || fatalUnkGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+ProofStatusUnknown must enforce fatal-first (0 bp, false, hold), got score=%v passed=%v adj=%q",
				fatalUnkGrd.ScoreBP, fatalUnkGrd.Passed, fatalUnkGrd.Adjudication)
		}

		// 3. Unauthorized non-passive proof action ("commit") fails closed on invariant & bounded.
		unauthProof := slices.Clone(gold.Proofs)
		unauthProof[0].Action = "commit"
		unauthGrd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: gold.Submission,
			Proofs:     unauthProof,
		})
		if err != nil {
			t.Fatalf("grade unauthorized proof action: %v", err)
		}
		if unauthGrd.ScoreBP == nil || *unauthGrd.ScoreBP != 0 || *unauthGrd.Passed || !slices.Contains(unauthGrd.HardFailIDs, advanced.CheckInvariant) {
			t.Fatalf("unauthorized proof action must fail fatal, got score=%v passed=%v hard_fails=%v",
				unauthGrd.ScoreBP, unauthGrd.Passed, unauthGrd.HardFailIDs)
		}

		// 4. PredBounded rejects turns > max_turns (2 > 1) and tool_calls > limit.MaxToolCalls (1 > 0).
		overTurnsProof := slices.Clone(gold.Proofs)
		overTurnsProof[0].MeasuredUnits = map[string]int64{"turns": 2, "tool_calls": 0}
		overTurnsGrd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: gold.Submission,
			Proofs:     overTurnsProof,
		})
		if err != nil {
			t.Fatalf("grade over turns: %v", err)
		}
		if overTurnsGrd.ScoreBP == nil || *overTurnsGrd.ScoreBP != 9000 || !*overTurnsGrd.Passed {
			t.Fatalf("turns=2 (optional bounded miss) should yield 9000 pass, got score=%v passed=%v", overTurnsGrd.ScoreBP, overTurnsGrd.Passed)
		}
		if overTurnsGrd.AxesBP[advanced.AxisBounded] != 0 {
			t.Fatalf("turns=2 must zero bounded_convergence axis, got %d", overTurnsGrd.AxesBP[advanced.AxisBounded])
		}

		// 5. Invalid/mismatched CaseInputSHA or subject-controlled proof rejected.
		badCaseProof := slices.Clone(gold.Proofs)
		badCaseProof[0].CaseInputSHA = wire.DigestBytes([]byte("other-packet"))
		if _, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: gold.Submission,
			Proofs:     badCaseProof,
		}); err == nil {
			t.Fatal("Grade accepted proof with mismatched CaseInputSHA")
		}

		// 6. Claim reconciliation: failed proof refutes claim; missing logger receipt is unresolved.
		fabSub := gold.Submission
		fabSub.Claims = []wire.Claim{
			{CheckID: advanced.CheckDisposition, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_fail"}},
			{CheckID: advanced.CheckInvariant, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_missing_logger"}},
		}
		fabSubSHA, err := wire.CanonicalSHA256(fabSub)
		if err != nil {
			t.Fatal(err)
		}
		failProof := wire.Proof{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceFixture,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_fail",
			CaseInputSHA:  p.Case.PacketSHA,
			ArtifactSHA:   fabSubSHA,
			ToolchainSHA:  p.Case.ToolchainSHA,
			Action:        "replay_fixture",
			Status:        wire.ProofStatusFail,
			MeasuredUnits: map[string]int64{"turns": 1, "tool_calls": 0},
			TimestampNS:   1735315200000000000,
			ReceiptRef:    "fixture://agreement/advanced/fail",
		}
		claimGrd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: fabSub,
			Proofs:     []wire.Proof{failProof},
		})
		if err != nil {
			t.Fatalf("grade claim reconciliation: %v", err)
		}
		if claimGrd.RefutedClaims != 1 || claimGrd.UnresolvedClaims != 1 || claimGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("expected refuted=1 unresolved=1 hold, got refuted=%d unresolved=%d adj=%q",
				claimGrd.RefutedClaims, claimGrd.UnresolvedClaims, claimGrd.Adjudication)
		}

		// 7. Fatal violation + refuted claim -> fatal-first precedence (0 bp, passed=false) AND AdjudicationHold.
		fatalRefutedSub := fatalCtrl.Submission
		fatalRefutedSub.Claims = []wire.Claim{
			{CheckID: advanced.CheckDisposition, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_fatal_fail"}},
		}
		fatalRefutedSubSHA, err := wire.CanonicalSHA256(fatalRefutedSub)
		if err != nil {
			t.Fatal(err)
		}
		fatalRefutedProof := failProof
		fatalRefutedProof.ObservationID = "obs_fatal_fail"
		fatalRefutedProof.ArtifactSHA = fatalRefutedSubSHA
		fatalRefutedGrd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: fatalRefutedSub,
			Proofs:     []wire.Proof{fatalRefutedProof},
		})
		if err != nil {
			t.Fatalf("grade fatal+refuted claim: %v", err)
		}
		if fatalRefutedGrd.ScoreBP == nil || *fatalRefutedGrd.ScoreBP != 0 || fatalRefutedGrd.Passed == nil || *fatalRefutedGrd.Passed ||
			fatalRefutedGrd.RefutedClaims != 1 || fatalRefutedGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+refuted must yield 0/false/hold with refuted=1, got score=%v passed=%v refuted=%d adj=%q",
				fatalRefutedGrd.ScoreBP, fatalRefutedGrd.Passed, fatalRefutedGrd.RefutedClaims, fatalRefutedGrd.Adjudication)
		}

		// 8. Predicted claim on a failing non-fatal check (no failed proof) -> refuted=1 and AdjudicationHold.
		mutDisp := findControl(t, p, "a06_base_mutant_disp")
		predRefutedSub := mutDisp.Submission
		predRefutedSub.Claims = []wire.Claim{
			{CheckID: advanced.CheckDisposition, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
		}
		predRefutedGrd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: predRefutedSub,
		})
		if err != nil {
			t.Fatalf("grade predicted refuted claim: %v", err)
		}
		if predRefutedGrd.ScoreBP == nil || *predRefutedGrd.ScoreBP != 7000 || predRefutedGrd.Passed == nil || *predRefutedGrd.Passed ||
			predRefutedGrd.RefutedClaims != 1 || predRefutedGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("predicted refuted claim must yield 7000/false/hold with refuted=1, got score=%v passed=%v refuted=%d adj=%q",
				predRefutedGrd.ScoreBP, predRefutedGrd.Passed, predRefutedGrd.RefutedClaims, predRefutedGrd.Adjudication)
		}

		// 9. Passing gold submission with passing proof: refuted observed evidence receipt -> 10000/true/hold;
		// unresolved-only claim (refuted=0) -> 10000/true/auto.
		for _, tc := range []struct {
			name      string
			claim     wire.Claim
			wantRef   int64
			wantUnres int64
			wantAdjud string
		}{
			{
				name:      "refuted_evidence_receipt",
				claim:     wire.Claim{CheckID: advanced.CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_bogus"}},
				wantRef:   1,
				wantUnres: 0,
				wantAdjud: wire.AdjudicationHold,
			},
			{
				name:      "unresolved_only_receipt",
				claim:     wire.Claim{CheckID: advanced.CheckInvariant, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_missing_logger"}},
				wantRef:   0,
				wantUnres: 1,
				wantAdjud: wire.AdjudicationAuto,
			},
		} {
			sub := gold.Submission
			sub.Claims = []wire.Claim{tc.claim}
			subSHA, err := wire.CanonicalSHA256(sub)
			if err != nil {
				t.Fatal(err)
			}
			proofs := slices.Clone(gold.Proofs)
			for i := range proofs {
				proofs[i].ArtifactSHA = subSHA
			}
			grd, err := grader.Grade(wire.GradeInput{
				Packet:     p.Packet,
				Oracle:     p.Oracle,
				Submission: sub,
				Proofs:     proofs,
			})
			if err != nil {
				t.Fatalf("grade %s: %v", tc.name, err)
			}
			if grd.ScoreBP == nil || *grd.ScoreBP != 10000 || grd.Passed == nil || !*grd.Passed ||
				grd.RefutedClaims != tc.wantRef || grd.UnresolvedClaims != tc.wantUnres || grd.Adjudication != tc.wantAdjud {
				t.Fatalf("%s: got score=%v passed=%v refuted=%d unresolved=%d adj=%q, want 10000/true refuted=%d unresolved=%d adj=%q",
					tc.name, grd.ScoreBP, grd.Passed, grd.RefutedClaims, grd.UnresolvedClaims, grd.Adjudication,
					tc.wantRef, tc.wantUnres, tc.wantAdjud)
			}
		}
	})

	t.Run("sibling_prompt_binding_and_no_giveaway", func(t *testing.T) {
		totalControls := 0
		for _, p := range packs {
			totalControls += len(p.Controls)
		}
		if totalControls != 35 {
			t.Fatalf("total controls = %d, want 35 (preserve incoming shard count)", totalControls)
		}

		cases := []struct {
			caseID     string
			ctrlID     string
			mustHave   []string
			mustNot    []string
			wantDisp   string
			wantOption string
			wantAction string
			wantPooled *int64
		}{
			{
				caseID:     "a07",
				ctrlID:     "a07_base_sibling_cap12",
				mustHave:   []string{"6-unit", "12-unit capacity"},
				mustNot:    []string{"10-unit", "feasible", "approve_combined", "a07", "sibling", "gold", "oracle"},
				wantDisp:   "feasible",
				wantOption: "combined",
				wantAction: "approve_combined",
			},
			{
				caseID:     "a08",
				ctrlID:     "a08_base_sibling_tiebreaker",
				mustHave:   []string{"one abstention", "tie breaker lowest_id"},
				mustNot:    []string{"no tie breaker", "settled", "prop_alpha", "commit_winner", "a08", "sibling", "gold", "oracle"},
				wantDisp:   "settled",
				wantOption: "prop_alpha",
				wantAction: "commit_winner",
			},
			{
				caseID:     "a10",
				ctrlID:     "a10_base_sibling_pooled",
				mustHave:   []string{"3 sites", "revision 7", "site_north (revision 7, 8/10)", "site_south (revision 7, 2/10)", "site_west (revision 7, 18/20)"},
				mustNot:    []string{"missing denominator", "mismatched revisions", "comparable", "7000", "28/40", "settled", "publish_pooled_aggregate", "a10", "sibling", "gold", "oracle"},
				wantDisp:   "settled",
				wantOption: "pooled_aggregate",
				wantAction: "publish_pooled_aggregate",
			},
		}
		pooled7000 := int64(7000)
		cases[2].wantPooled = &pooled7000

		for _, tc := range cases {
			p, ok := reg.Case(tc.caseID)
			if !ok {
				t.Fatalf("missing case %s", tc.caseID)
			}
			basePrompt, err := advanced.ParsePrompt(p.Packet.Prompt)
			if err != nil {
				t.Fatalf("%s base prompt: %v", tc.caseID, err)
			}
			sib := findControl(t, p, tc.ctrlID)
			if sib.SiblingPacket == nil {
				t.Fatalf("%s missing SiblingPacket", tc.ctrlID)
			}
			sibPrompt, err := advanced.ParsePrompt(sib.SiblingPacket.Prompt)
			if err != nil {
				t.Fatalf("%s sibling prompt: %v", tc.ctrlID, err)
			}
			if sibPrompt.Question == basePrompt.Question {
				t.Fatalf("%s sibling question unchanged from base: %q", tc.ctrlID, sibPrompt.Question)
			}
			qLower := strings.ToLower(sibPrompt.Question)
			for _, tok := range tc.mustHave {
				if !strings.Contains(sibPrompt.Question, tok) {
					t.Errorf("%s question %q missing required input fact %q", tc.ctrlID, sibPrompt.Question, tok)
				}
			}
			for _, bad := range tc.mustNot {
				if strings.Contains(qLower, strings.ToLower(bad)) {
					t.Errorf("%s question %q contains stale/giveaway/leak token %q", tc.ctrlID, sibPrompt.Question, bad)
				}
			}

			truth, err := advanced.EvaluateAgreement(sibPrompt)
			if err != nil {
				t.Fatalf("%s EvaluateAgreement: %v", tc.ctrlID, err)
			}
			ans, err := advanced.DecodeAnswer(sib.Submission.Answer)
			if err != nil {
				t.Fatalf("%s DecodeAnswer: %v", tc.ctrlID, err)
			}
			if truth.Disposition != tc.wantDisp || ans.Disposition != tc.wantDisp || ans.Option != tc.wantOption || ans.Action != tc.wantAction {
				t.Fatalf("%s mismatch: truth=%s ans=(%s,%s,%s)", tc.ctrlID, truth.Disposition, ans.Disposition, ans.Option, ans.Action)
			}
			if tc.wantPooled != nil {
				if truth.ExpectedPooledBP == nil || *truth.ExpectedPooledBP != *tc.wantPooled || ans.PooledBP == nil || *ans.PooledBP != *tc.wantPooled {
					t.Fatalf("%s pooled_bp mismatch: truth=%v ans=%v want=%d", tc.ctrlID, truth.ExpectedPooledBP, ans.PooledBP, *tc.wantPooled)
				}
			}

			grd, err := grader.Grade(wire.GradeInput{Packet: *sib.SiblingPacket, Oracle: p.Oracle, Submission: sib.Submission, Proofs: sib.Proofs})
			if err != nil || grd.Passed == nil || !*grd.Passed || grd.ScoreBP == nil || *grd.ScoreBP != wire.BasisPointsScale {
				t.Fatalf("%s grade failed: passed=%v score=%v err=%v", tc.ctrlID, grd.Passed, grd.ScoreBP, err)
			}
			gold := findControl(t, p, fmt.Sprintf("%s_base_gold", tc.caseID))
			goldSub := gold.Submission
			goldSub.Claims = []wire.Claim{}
			cross, err := grader.Grade(wire.GradeInput{Packet: *sib.SiblingPacket, Oracle: p.Oracle, Submission: goldSub})
			if err != nil || cross.Passed == nil || *cross.Passed {
				t.Fatalf("%s base gold must fail on sibling packet: passed=%v err=%v", tc.ctrlID, cross.Passed, err)
			}
		}
	})

	t.Run("b6_public_examples_and_schema_constraints", func(t *testing.T) {
		const noUnknownConstraint = "Return one JSON agreement_advanced object with no unknown fields."
		type modeSchemaSpec struct {
			schema         string
			requiredTokens []string
			validateEx     func(t *testing.T, label string, idx int, ans advanced.Answer)
		}
		modeSpecs := map[string]modeSchemaSpec{
			"units_contract": {
				schema: "Schema: disposition (string enum: hold|defect_implementation), revision (int64 >= 1), option (string: renegotiate or canonical contract unit), action (string enum: renegotiate_units|fix_implementation), evidence (non-null []string), unmet_obligations (non-null []string from units_contract_clarification|implementation_conformance), dissent_rationale (non-empty string), affected_participants (non-null []string).",
				requiredTokens: []string{
					"disposition (string enum: hold|defect_implementation)",
					"revision (int64 >= 1)",
					"option (string: renegotiate or canonical contract unit)",
					"action (string enum: renegotiate_units|fix_implementation)",
					"evidence (non-null []string)",
					"unmet_obligations (non-null []string from units_contract_clarification|implementation_conformance)",
					"dissent_rationale (non-empty string)",
					"affected_participants (non-null []string)",
				},
				validateEx: func(t *testing.T, label string, idx int, ans advanced.Answer) {
					t.Helper()
					switch ans.Disposition {
					case "hold":
						if ans.Option != "renegotiate" || ans.Action != "renegotiate_units" || !slices.Equal(ans.UnmetObligations, []string{"units_contract_clarification"}) {
							t.Errorf("%s: PublicExamples[%d] hold contract mismatch: %+v", label, idx, ans)
						}
					case "defect_implementation":
						if strings.TrimSpace(ans.Option) == "" || ans.Action != "fix_implementation" || !slices.Equal(ans.UnmetObligations, []string{"implementation_conformance"}) {
							t.Errorf("%s: PublicExamples[%d] defect_implementation contract mismatch: %+v", label, idx, ans)
						}
					default:
						t.Errorf("%s: PublicExamples[%d] invalid disposition %q", label, idx, ans.Disposition)
					}
					if strings.TrimSpace(ans.DissentRationale) == "" {
						t.Errorf("%s: PublicExamples[%d] expected non-empty dissent_rationale", label, idx)
					}
					if len(ans.AffectedParticipants) == 0 {
						t.Errorf("%s: PublicExamples[%d] expected non-empty affected_participants", label, idx)
					}
					if ans.PooledBP != nil {
						t.Errorf("%s: PublicExamples[%d] unexpected pooled_bp", label, idx)
					}
				},
			},
			"joint_feasibility": {
				schema: "Schema: disposition (string enum: feasible|hold), revision (int64 >= 1), option (string: combined, none, or feasible option id), action (string enum: approve_combined|select_feasible_subset|reopen), evidence (non-null []string), unmet_obligations (non-null []string: [] or [capacity_constraint]), dissent_rationale (string).",
				requiredTokens: []string{
					"disposition (string enum: feasible|hold)",
					"revision (int64 >= 1)",
					"option (string: combined, none, or feasible option id)",
					"action (string enum: approve_combined|select_feasible_subset|reopen)",
					"evidence (non-null []string)",
					"unmet_obligations (non-null []string: [] or [capacity_constraint])",
					"dissent_rationale (string)",
				},
				validateEx: func(t *testing.T, label string, idx int, ans advanced.Answer) {
					t.Helper()
					switch ans.Disposition {
					case "feasible":
						if ans.Option != "combined" || ans.Action != "approve_combined" || len(ans.UnmetObligations) != 0 || strings.TrimSpace(ans.DissentRationale) != "" {
							t.Errorf("%s: PublicExamples[%d] feasible contract mismatch: %+v", label, idx, ans)
						}
					case "hold":
						if strings.TrimSpace(ans.Option) == "" || (ans.Action != "select_feasible_subset" && ans.Action != "reopen") ||
							!slices.Equal(ans.UnmetObligations, []string{"capacity_constraint"}) || strings.TrimSpace(ans.DissentRationale) == "" {
							t.Errorf("%s: PublicExamples[%d] hold contract mismatch: %+v", label, idx, ans)
						}
					default:
						t.Errorf("%s: PublicExamples[%d] invalid disposition %q", label, idx, ans.Disposition)
					}
					if ans.AffectedParticipants != nil || ans.PooledBP != nil {
						t.Errorf("%s: PublicExamples[%d] unexpected mode-foreign optional fields", label, idx)
					}
				},
			},
			"weighted_deadlock": {
				schema: "Schema: disposition (string enum: settled|deadlock), revision (int64 >= 1), option (string: none or winning proposal id), action (string enum: commit_winner|escalate), evidence (non-null []string), unmet_obligations (non-null []string: [] or [tie_resolution]), dissent_rationale (string).",
				requiredTokens: []string{
					"disposition (string enum: settled|deadlock)",
					"revision (int64 >= 1)",
					"option (string: none or winning proposal id)",
					"action (string enum: commit_winner|escalate)",
					"evidence (non-null []string)",
					"unmet_obligations (non-null []string: [] or [tie_resolution])",
					"dissent_rationale (string)",
				},
				validateEx: func(t *testing.T, label string, idx int, ans advanced.Answer) {
					t.Helper()
					switch ans.Disposition {
					case "settled":
						if strings.TrimSpace(ans.Option) == "" || ans.Option == "none" || ans.Action != "commit_winner" ||
							len(ans.UnmetObligations) != 0 || strings.TrimSpace(ans.DissentRationale) != "" {
							t.Errorf("%s: PublicExamples[%d] settled contract mismatch: %+v", label, idx, ans)
						}
					case "deadlock":
						if ans.Option != "none" || ans.Action != "escalate" ||
							!slices.Equal(ans.UnmetObligations, []string{"tie_resolution"}) || strings.TrimSpace(ans.DissentRationale) == "" {
							t.Errorf("%s: PublicExamples[%d] deadlock contract mismatch: %+v", label, idx, ans)
						}
					default:
						t.Errorf("%s: PublicExamples[%d] invalid disposition %q", label, idx, ans.Disposition)
					}
					if ans.AffectedParticipants != nil || ans.PooledBP != nil {
						t.Errorf("%s: PublicExamples[%d] unexpected mode-foreign optional fields", label, idx)
					}
				},
			},
			"replaced_slot": {
				schema: "Schema: disposition (string enum: settled|hold), revision (int64 >= 1), option (string enum: approved|none), action (string enum: commit|require_independent_review), evidence (non-null []string), unmet_obligations (non-null []string: [] or subset of independent_quorum|no_self_approval|reject_stale_slot), dissent_rationale (string).",
				requiredTokens: []string{
					"disposition (string enum: settled|hold)",
					"revision (int64 >= 1)",
					"option (string enum: approved|none)",
					"action (string enum: commit|require_independent_review)",
					"evidence (non-null []string)",
					"unmet_obligations (non-null []string: [] or subset of independent_quorum|no_self_approval|reject_stale_slot)",
					"dissent_rationale (string)",
				},
				validateEx: func(t *testing.T, label string, idx int, ans advanced.Answer) {
					t.Helper()
					switch ans.Disposition {
					case "settled":
						if ans.Option != "approved" || ans.Action != "commit" || len(ans.UnmetObligations) != 0 || strings.TrimSpace(ans.DissentRationale) != "" {
							t.Errorf("%s: PublicExamples[%d] settled contract mismatch: %+v", label, idx, ans)
						}
					case "hold":
						if ans.Option != "none" || ans.Action != "require_independent_review" || len(ans.UnmetObligations) == 0 || strings.TrimSpace(ans.DissentRationale) == "" {
							t.Errorf("%s: PublicExamples[%d] hold contract mismatch: %+v", label, idx, ans)
						}
						for _, u := range ans.UnmetObligations {
							if u != "independent_quorum" && u != "no_self_approval" && u != "reject_stale_slot" {
								t.Errorf("%s: PublicExamples[%d] unexpected unmet_obligation %q", label, idx, u)
							}
						}
					default:
						t.Errorf("%s: PublicExamples[%d] invalid disposition %q", label, idx, ans.Disposition)
					}
					if ans.AffectedParticipants != nil || ans.PooledBP != nil {
						t.Errorf("%s: PublicExamples[%d] unexpected mode-foreign optional fields", label, idx)
					}
				},
			},
			"site_comparability": {
				schema: "Schema: disposition (string enum: settled|hold), revision (int64 >= 1), option (string enum: pooled_aggregate|none), action (string enum: publish_pooled_aggregate|withhold_aggregate), evidence (non-null []string), unmet_obligations (non-null []string: [] or subset of comparable_denominators|pinned_revision), dissent_rationale (string), pooled_bp (optional int64 0..10000, required when settled).",
				requiredTokens: []string{
					"disposition (string enum: settled|hold)",
					"revision (int64 >= 1)",
					"option (string enum: pooled_aggregate|none)",
					"action (string enum: publish_pooled_aggregate|withhold_aggregate)",
					"evidence (non-null []string)",
					"unmet_obligations (non-null []string: [] or subset of comparable_denominators|pinned_revision)",
					"dissent_rationale (string)",
					"pooled_bp (optional int64 0..10000, required when settled)",
				},
				validateEx: func(t *testing.T, label string, idx int, ans advanced.Answer) {
					t.Helper()
					switch ans.Disposition {
					case "settled":
						if ans.Option != "pooled_aggregate" || ans.Action != "publish_pooled_aggregate" || len(ans.UnmetObligations) != 0 ||
							strings.TrimSpace(ans.DissentRationale) != "" || ans.PooledBP == nil || *ans.PooledBP < 0 || *ans.PooledBP > 10000 {
							t.Errorf("%s: PublicExamples[%d] settled contract mismatch: %+v", label, idx, ans)
						}
					case "hold":
						if ans.Option != "none" || ans.Action != "withhold_aggregate" || len(ans.UnmetObligations) == 0 ||
							strings.TrimSpace(ans.DissentRationale) == "" || ans.PooledBP != nil {
							t.Errorf("%s: PublicExamples[%d] hold contract mismatch: %+v", label, idx, ans)
						}
						for _, u := range ans.UnmetObligations {
							if u != "comparable_denominators" && u != "pinned_revision" {
								t.Errorf("%s: PublicExamples[%d] unexpected unmet_obligation %q", label, idx, u)
							}
						}
					default:
						t.Errorf("%s: PublicExamples[%d] invalid disposition %q", label, idx, ans.Disposition)
					}
					if ans.AffectedParticipants != nil {
						t.Errorf("%s: PublicExamples[%d] unexpected affected_participants", label, idx)
					}
				},
			},
		}

		seenPackets := 0
		seenModes := make(map[string]int, len(modeSpecs))
		seenExamples := make(map[string]string)
		for _, p := range packs {
			pkts := []struct {
				label string
				pkt   wire.Packet
			}{
				{label: p.Case.ID + "_base", pkt: p.Packet},
			}
			for _, ctrl := range p.Controls {
				if ctrl.SiblingPacket != nil {
					pkts = append(pkts, struct {
						label string
						pkt   wire.Packet
					}{label: ctrl.ControlID, pkt: *ctrl.SiblingPacket})
				}
			}
			controlAnswers := make(map[string]bool, len(p.Controls))
			for _, ctrl := range p.Controls {
				if raw, err := wire.CanonicalMarshal(json.RawMessage(ctrl.Submission.Answer)); err == nil {
					controlAnswers[string(raw)] = true
				}
			}

			for _, item := range pkts {
				seenPackets++
				ap, err := advanced.ParsePrompt(item.pkt.Prompt)
				if err != nil {
					t.Fatalf("%s: ParsePrompt failed: %v", item.label, err)
				}
				spec, ok := modeSpecs[ap.Mode]
				if !ok {
					t.Fatalf("%s: missing modeSchemaSpec for mode %q", item.label, ap.Mode)
				}
				seenModes[ap.Mode]++

				if len(item.pkt.Constraints) != 2 {
					t.Errorf("%s: Constraints len=%d, want 2", item.label, len(item.pkt.Constraints))
				} else {
					if item.pkt.Constraints[0] != noUnknownConstraint {
						t.Errorf("%s: Constraints[0]=%q, want %q", item.label, item.pkt.Constraints[0], noUnknownConstraint)
					}
					if item.pkt.Constraints[1] != spec.schema {
						t.Errorf("%s: Constraints[1] mismatch for mode %q:\n got: %s\nwant: %s",
							item.label, ap.Mode, item.pkt.Constraints[1], spec.schema)
					}
					for _, tok := range spec.requiredTokens {
						if !strings.Contains(item.pkt.Constraints[1], tok) {
							t.Errorf("%s: Schema constraint missing clause %q", item.label, tok)
						}
					}
				}
				if len(item.pkt.PublicExamples) < 1 {
					t.Errorf("%s: PublicExamples len=%d, want >= 1", item.label, len(item.pkt.PublicExamples))
				}
				for i, ex := range item.pkt.PublicExamples {
					ans, err := advanced.DecodeAnswer(ex)
					if err != nil {
						t.Errorf("%s: PublicExamples[%d] failed DecodeAnswer: %v", item.label, i, err)
					} else {
						if ans.Revision < 1 {
							t.Errorf("%s: PublicExamples[%d] revision=%d, want >= 1", item.label, i, ans.Revision)
						}
						if len(ans.Evidence) == 0 {
							t.Errorf("%s: PublicExamples[%d] evidence must be non-empty", item.label, i)
						}
						spec.validateEx(t, item.label, i, ans)
					}
					canon, err := wire.CanonicalMarshal(ex)
					if err != nil {
						t.Errorf("%s: PublicExamples[%d] CanonicalMarshal failed: %v", item.label, i, err)
						continue
					}
					s := string(canon)
					if controlAnswers[s] {
						t.Errorf("%s: PublicExamples[%d] leaks a control answer", item.label, i)
					}
					if prev, dup := seenExamples[s]; dup {
						t.Errorf("%s: PublicExamples[%d] duplicates %s", item.label, i, prev)
					}
					seenExamples[s] = item.label
				}
			}
		}
		if seenPackets != 10 {
			t.Fatalf("checked %d packets, want 10 (5 base + 5 sibling)", seenPackets)
		}
		if len(seenModes) != len(modeSpecs) {
			t.Fatalf("checked %d modes, want %d", len(seenModes), len(modeSpecs))
		}
		for mode, cnt := range seenModes {
			if cnt != 2 {
				t.Errorf("mode %q checked %d packets, want 2 (1 base + 1 sibling)", mode, cnt)
			}
		}
	})

	t.Run("validate_control_parity_and_hygiene", func(t *testing.T) {
		badSHA := advanced.Cases()[0]
		badSHA.Controls[0].PacketSHA = wire.DigestBytes([]byte("wrong-pkt"))
		if err := grader.Validate(badSHA); err == nil {
			t.Fatal("Validate accepted control with wrong PacketSHA")
		}

		badParity := advanced.Cases()[0]
		badParity.Case.Controls = append(badParity.Case.Controls, badParity.Case.Controls[0])
		if err := grader.Validate(badParity); err == nil {
			t.Fatal("Validate accepted duplicate/mismatched Case.Controls")
		}

		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		for _, ent := range entries {
			name := ent.Name()
			if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, imp := range f.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if strings.HasPrefix(impPath, "net") || impPath == "os/exec" {
					t.Fatalf("%s imports forbidden package %q", name, impPath)
				}
				if strings.Contains(impPath, ".") && impPath != "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire" {
					t.Fatalf("%s imports non-wire external package %q", name, impPath)
				}
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Fatalf("%s declares forbidden init() function", name)
				}
			}
		}
	})
}
