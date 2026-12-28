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
