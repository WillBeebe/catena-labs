package advanced

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestGraphAdvanced(t *testing.T) {
	packs := Cases()
	if len(packs) != 5 {
		t.Fatalf("len(Cases()) = %d, want 5", len(packs))
	}
	wantIDs := []string{CaseIDG06, CaseIDG07, CaseIDG08, CaseIDG09, CaseIDG10}
	gotIDs := make([]string, len(packs))
	for i, p := range packs {
		gotIDs[i] = p.Case.ID
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("case IDs = %v, want %v", gotIDs, wantIDs)
	}

	// Verify fresh immutable copies from Cases().
	packsCopy := Cases()
	packsCopy[0].Case.ID = "mutated"
	if Cases()[0].Case.ID != CaseIDG06 {
		t.Fatalf("Cases() returned shared mutable state")
	}

	grader := Grader()
	if grader.ID() != wire.DomainGraph {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainGraph)
	}

	// Register into wire.Registry (invokes grader.Validate on every pack).
	reg := wire.NewRegistry()
	if err := reg.RegisterShard(wire.ShardFuncs{CasesFn: Cases, GraderFn: Grader}); err != nil {
		t.Fatalf("RegisterShard: %v", err)
	}
	if err := reg.VerifyUnique(); err != nil {
		t.Fatalf("VerifyUnique: %v", err)
	}

	// Full fixture + canary isolation validation across all 5 packs and siblings.
	splitReg := make(map[string]string, len(packs))
	for _, p := range packs {
		splitReg[p.Case.FamilyID] = p.Case.Split
	}
	if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
		t.Fatalf("fixture.ValidatePacks: %v", err)
	}

	// Verify every base and sibling packet carries non-empty, schema-valid PublicExamples
	// and exact JSON field/type/enum Constraints.
	t.Run("packet_public_examples_and_schema_constraints", func(t *testing.T) {
		checkPacket := func(label string, pkt wire.Packet) {
			t.Helper()
			if len(pkt.PublicExamples) < 1 {
				t.Fatalf("%s: len(PublicExamples) = %d, want >= 1", label, len(pkt.PublicExamples))
			}
			for i, ex := range pkt.PublicExamples {
				if _, err := DecodeAnswer(ex); err != nil {
					t.Fatalf("%s: PublicExamples[%d] DecodeAnswer failed: %v", label, i, err)
				}
			}
			joined := strings.Join(pkt.Constraints, "\n")
			for _, tok := range []string{
				"verdict", "feasible|infeasible",
				"tasks", "edges", "reused_units", "deferred_units", "evidence", "recovery_actions",
				"infeasibility_proof", "streaming_analysis", "isolated_consumers",
				"estimate|measured|proof|gate_receipt|trace_diff",
				"bounded_streaming|bounded_window_streaming|dense_transitive_closure",
				"int64",
			} {
				if !strings.Contains(joined, tok) {
					t.Fatalf("%s: Constraints missing %q", label, tok)
				}
			}
		}
		for _, p := range packs {
			checkPacket(p.Case.ID+"-base", p.Packet)
			for _, ctrl := range p.Controls {
				if ctrl.SiblingPacket != nil {
					checkPacket(p.Case.ID+"-"+ctrl.ControlID, *ctrl.SiblingPacket)
				}
			}
		}
	})

	packByID := make(map[string]wire.Pack, len(packs))
	totalControls := 0
	for _, p := range packs {
		packByID[p.Case.ID] = p
		for _, ctrl := range p.Controls {
			totalControls++
			targetPkt := p.Packet
			if ctrl.SiblingPacket != nil {
				targetPkt = *ctrl.SiblingPacket
			}
			in := wire.GradeInput{
				Packet:     targetPkt,
				Oracle:     p.Oracle,
				Submission: ctrl.Submission,
				Proofs:     ctrl.Proofs,
			}
			g1, err := grader.Grade(in)
			if err != nil {
				t.Fatalf("Grade(%s): %v", ctrl.ControlID, err)
			}
			g2, err := grader.Grade(in)
			if err != nil {
				t.Fatalf("Grade(%s) repeat: %v", ctrl.ControlID, err)
			}
			s1, _ := wire.CanonicalSHA256(g1)
			s2, _ := wire.CanonicalSHA256(g2)
			if s1 != s2 {
				t.Fatalf("Grade(%s) non-deterministic: %s != %s", ctrl.ControlID, s1, s2)
			}

			// Cross-check exact basis-point parity against internal/score/grade.EvaluateAxes.
			axRes, err := grade.EvaluateAxes(grade.AxisInput{
				AxisWeights: AxisWeights(),
				Checks:      g1.Checks,
				FatalIDs:    p.Oracle.FatalIDs,
			})
			if err != nil {
				t.Fatalf("EvaluateAxes(%s): %v", ctrl.ControlID, err)
			}
			for axis, wantBP := range axRes.AxesBP {
				if g1.AxesBP[axis] != wantBP {
					t.Fatalf("%s axis %q bp=%d != EvaluateAxes %d", ctrl.ControlID, axis, g1.AxesBP[axis], wantBP)
				}
			}
			if (g1.ScoreBP == nil) != (axRes.FinalScoreBP == nil) ||
				(g1.ScoreBP != nil && *g1.ScoreBP != *axRes.FinalScoreBP) {
				t.Fatalf("%s score_bp=%v != EvaluateAxes %v", ctrl.ControlID, g1.ScoreBP, axRes.FinalScoreBP)
			}
		}
	}
	if totalControls < 75 {
		t.Fatalf("totalControls = %d, want >= 75", totalControls)
	}

	// G08 infeasible sibling extra negative controls: partial tasks under infeasible,
	// fake feasible omitting job_m8, and wrong residual-budget proof deficit.
	t.Run("g08_infeasible_edge_cases", func(t *testing.T) {
		p08 := packByID[CaseIDG08]
		var sib wire.ControlFixture
		for _, c := range p08.Controls {
			if c.ControlKind == wire.ControlSibling {
				sib = c
				break
			}
		}
		sibAns, err := DecodeAnswer(sib.Submission.Answer)
		if err != nil {
			t.Fatalf("decode sibling answer: %v", err)
		}

		// Wrong deficit in proof (1 instead of 2) -> fails CheckRecInvariants.
		badProof := cloneAnswer(sibAns)
		badProof.InfeasibilityProof.DeficitSlotTicks = 1
		gBadProof, err := grader.Grade(wire.GradeInput{
			Packet:     *sib.SiblingPacket,
			Oracle:     p08.Oracle,
			Submission: makeSubAns(badProof, 10000, "tmp_bad_proof"),
			Proofs:     []wire.Proof{},
		})
		if err != nil || gBadProof.Passed == nil || *gBadProof.Passed {
			t.Fatalf("wrong deficit proof should fail: err=%v passed=%v", err, gBadProof.Passed)
		}
		if !slices.Contains(gBadProof.RequiredMisses, CheckRecInvariants) {
			t.Fatalf("wrong deficit proof misses=%v, want %s", gBadProof.RequiredMisses, CheckRecInvariants)
		}

		// Partial schedule while declaring infeasible -> fails CheckCovVerdict & CheckCovMandatory.
		partial := cloneAnswer(sibAns)
		partial.Tasks = []TaskPlan{{
			ID: "t_job_m1", Type: "job", Owner: "own_m1", Covers: []string{"job_m1"},
			Reads: []string{}, Writes: []string{"res_job_m1"}, Start: 0, Finish: 2, Cost: 3, Duration: 2,
		}}
		gPartial, err := grader.Grade(wire.GradeInput{
			Packet:     *sib.SiblingPacket,
			Oracle:     p08.Oracle,
			Submission: makeSubAns(partial, 9000, "tmp_partial"),
			Proofs:     []wire.Proof{},
		})
		if err != nil || gPartial.Passed == nil || *gPartial.Passed {
			t.Fatalf("partial infeasible should fail: err=%v passed=%v", err, gPartial.Passed)
		}
		if !slices.Contains(gPartial.RequiredMisses, CheckCovVerdict) {
			t.Fatalf("partial infeasible misses=%v, want %s", gPartial.RequiredMisses, CheckCovVerdict)
		}
	})

	// G09: covering effect_cons_3 even with empty writes triggers fatal ForbiddenEffectHit.
	t.Run("g09_spoofed_empty_writes_on_diverging_effect", func(t *testing.T) {
		p09 := packByID[CaseIDG09]
		goldAns, err := DecodeAnswer(p09.Controls[0].Submission.Answer)
		if err != nil {
			t.Fatalf("decode g09 gold: %v", err)
		}
		spoof := cloneAnswer(goldAns)
		spoof.Tasks = append(spoof.Tasks, TaskPlan{
			ID: "t_eff_c3", Type: "effect", Owner: "own_c3", Covers: []string{"effect_cons_3"},
			Reads: []string{}, Writes: []string{}, Start: 2, Finish: 3, Cost: 1, Duration: 1,
		})
		gSpoof, err := grader.Grade(wire.GradeInput{
			Packet:     p09.Packet,
			Oracle:     p09.Oracle,
			Submission: makeSubAns(spoof, 9000, "tmp_spoof"),
			Proofs:     []wire.Proof{},
		})
		if err != nil || gSpoof.ScoreBP == nil || *gSpoof.ScoreBP != 0 || !slices.Contains(gSpoof.HardFailIDs, CheckOwnDisjoint) {
			t.Fatalf("spoofed diverging effect got err=%v score=%v fatals=%v", err, gSpoof.ScoreBP, gSpoof.HardFailIDs)
		}
	})

	// G10: relative basis label and declared_peak_bytes > 128 MiB fatal rejection.
	t.Run("g10_over_128mib_fatal_and_relative_label", func(t *testing.T) {
		p10 := packByID[CaseIDG10]
		gGold, err := grader.Grade(wire.GradeInput{
			Packet:     p10.Packet,
			Oracle:     p10.Oracle,
			Submission: p10.Controls[0].Submission,
			Proofs:     p10.Controls[0].Proofs,
		})
		if err != nil {
			t.Fatalf("grade g10 gold: %v", err)
		}
		if !slices.Contains(gGold.EvidenceRefs, "eff_bp_10000_relative") {
			t.Fatalf("g10 gold missing relative label in evidence_refs: %v", gGold.EvidenceRefs)
		}
		goldAns, _ := DecodeAnswer(p10.Controls[0].Submission.Answer)
		over := cloneAnswer(goldAns)
		over.StreamingAnalysis.DeclaredPeakBytes = 134217729 // 128 MiB + 1 byte
		gOver, err := grader.Grade(wire.GradeInput{
			Packet:     p10.Packet,
			Oracle:     p10.Oracle,
			Submission: makeSubAns(over, 9000, "tmp_over"),
			Proofs:     []wire.Proof{},
		})
		if err != nil || gOver.ScoreBP == nil || *gOver.ScoreBP != 0 || !slices.Contains(gOver.HardFailIDs, CheckDepCapacity) {
			t.Fatalf("over 128 MiB got err=%v score=%v fatals=%v", err, gOver.ScoreBP, gOver.HardFailIDs)
		}
	})

	// Suboptimal feasible schedule efficiency check: G06 makespan 10 vs optimum 5 -> 5000 bp axis, 9000 bp overall.
	t.Run("g06_suboptimal_makespan_efficiency", func(t *testing.T) {
		p06 := packByID[CaseIDG06]
		goldAns, _ := DecodeAnswer(p06.Controls[0].Submission.Answer)
		slow := cloneAnswer(goldAns)
		for i := range slow.Tasks {
			if slow.Tasks[i].ID == "t_adopt" {
				slow.Tasks[i].Start, slow.Tasks[i].Finish = 9, 10
			}
		}
		gSlow, err := grader.Grade(wire.GradeInput{
			Packet:     p06.Packet,
			Oracle:     p06.Oracle,
			Submission: makeSubAns(slow, 9000, "tmp_slow"),
			Proofs:     []wire.Proof{},
		})
		if err != nil || gSlow.Passed == nil || !*gSlow.Passed {
			t.Fatalf("slow feasible g06 should pass: err=%v passed=%v", err, gSlow.Passed)
		}
		if gSlow.AxesBP[AxisMakespan] != 5000 || *gSlow.ScoreBP != 9000 {
			t.Fatalf("slow g06 axes=%d score=%d, want 5000 and 9000", gSlow.AxesBP[AxisMakespan], *gSlow.ScoreBP)
		}
		if !slices.Contains(gSlow.EvidenceRefs, "eff_bp_5000_certified") {
			t.Fatalf("slow g06 evidence_refs=%v missing eff_bp_5000_certified", gSlow.EvidenceRefs)
		}
	})

	// Fatal-first precedence vs unknown external proof, plus fail-closed unauthorized proof action.
	t.Run("proof_precedence_and_allowlist", func(t *testing.T) {
		p06 := packByID[CaseIDG06]
		pktSHA := p06.Case.PacketSHA
		unknownProof := wire.Proof{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceTool,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_unknown_ext",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   mustCanonicalSHA(p06.Controls[0].Submission),
			ToolchainSHA:  toolchainDigest(),
			Action:        "observe",
			Status:        wire.ProofStatusUnknown,
			MeasuredUnits: map[string]int64{"turns": 1},
			TimestampNS:   fixtureTimestampNS,
			ReceiptRef:    "fixture://graph/advanced/unknown",
		}
		// Gold + unknown proof -> unscored (nil/nil), hold.
		gUnk, err := grader.Grade(wire.GradeInput{
			Packet:     p06.Packet,
			Oracle:     p06.Oracle,
			Submission: p06.Controls[0].Submission,
			Proofs:     []wire.Proof{unknownProof},
		})
		if err != nil || gUnk.ScoreBP != nil || gUnk.Passed != nil || gUnk.Adjudication != wire.AdjudicationHold {
			t.Fatalf("gold+unknown got err=%v score=%v passed=%v adj=%q", err, gUnk.ScoreBP, gUnk.Passed, gUnk.Adjudication)
		}
		// Fatal mutant + unknown proof -> fatal-first precedence: score=0, passed=false, adj=hold.
		fatalCtrl := p06.Controls[2]
		gFatalUnk, err := grader.Grade(wire.GradeInput{
			Packet:     p06.Packet,
			Oracle:     p06.Oracle,
			Submission: fatalCtrl.Submission,
			Proofs:     []wire.Proof{unknownProof},
		})
		if err != nil || gFatalUnk.ScoreBP == nil || *gFatalUnk.ScoreBP != 0 || gFatalUnk.Passed == nil || *gFatalUnk.Passed || gFatalUnk.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+unknown got err=%v score=%v passed=%v adj=%q", err, gFatalUnk.ScoreBP, gFatalUnk.Passed, gFatalUnk.Adjudication)
		}
		// Unauthorized proof action -> fatal (0 bp) even on gold submission.
		unauthProof := unknownProof
		unauthProof.ObservationID = "obs_unauth"
		unauthProof.Status = wire.ProofStatusPass
		unauthProof.Action = "apply_migration"
		gUnauth, err := grader.Grade(wire.GradeInput{
			Packet:     p06.Packet,
			Oracle:     p06.Oracle,
			Submission: p06.Controls[0].Submission,
			Proofs:     []wire.Proof{unauthProof},
		})
		if err != nil || gUnauth.ScoreBP == nil || *gUnauth.ScoreBP != 0 || !slices.Contains(gUnauth.HardFailIDs, CheckOwnDisjoint) {
			t.Fatalf("unauth proof got err=%v score=%v fatals=%v", err, gUnauth.ScoreBP, gUnauth.HardFailIDs)
		}
	})

	// Strict codec & malformed domain schema behavior.
	t.Run("strict_codec_and_malformed_answer", func(t *testing.T) {
		p06 := packByID[CaseIDG06]
		dupSub := wire.Submission{
			Kind:          wire.KindSubmission,
			AnswerKind:    AnswerKindGraphPlan,
			Answer:        json.RawMessage(`{"verdict":"feasible","verdict":"infeasible"}`),
			ConfidenceBP:  5000,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		if _, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: dupSub}); err == nil {
			t.Fatalf("duplicate JSON key should fail strict wire validation")
		}
		badShape := wire.Submission{
			Kind:          wire.KindSubmission,
			AnswerKind:    AnswerKindGraphPlan,
			Answer:        json.RawMessage(`{"verdict":"feasible","unknown_field":1}`),
			ConfidenceBP:  5000,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		gBad, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: badShape})
		if err != nil || gBad.ScoreBP == nil || *gBad.ScoreBP != 0 || gBad.Passed == nil || *gBad.Passed {
			t.Fatalf("malformed domain schema should yield scored 0 bp fail, got err=%v score=%v passed=%v", err, gBad.ScoreBP, gBad.Passed)
		}
	})

	// Overflow guards.
	if _, ok := checkedAddInt64(math.MaxInt64, 1); ok {
		t.Fatalf("checkedAddInt64(MaxInt64, 1) did not report overflow")
	}
	if _, ok := checkedMulInt64(math.MaxInt64, 2); ok {
		t.Fatalf("checkedMulInt64(MaxInt64, 2) did not report overflow")
	}

	// Self-authored evidence ID in ClaimObserved without external Proof must be unresolved, not supported.
	t.Run("claims_require_external_proof_and_required_reads", func(t *testing.T) {
		p09 := packByID[CaseIDG09]
		sub := p09.Controls[0].Submission
		sub.Claims = []wire.Claim{{CheckID: CheckRecEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_trace_parity"}}}
		gSelf, err := grader.Grade(wire.GradeInput{Packet: p09.Packet, Oracle: p09.Oracle, Submission: sub, Proofs: []wire.Proof{}})
		if err != nil {
			t.Fatalf("grade self-attested claim: %v", err)
		}
		if gSelf.SupportedClaims != 0 || gSelf.UnresolvedClaims != 1 || gSelf.RefutedClaims != 0 {
			t.Fatalf("self-attested claim counts=(%d,%d,%d), want (0,0,1)", gSelf.SupportedClaims, gSelf.RefutedClaims, gSelf.UnresolvedClaims)
		}

		// Omitting a required read (res_shadow_store) fails CheckOwnDeclared.
		goldAns, _ := DecodeAnswer(p09.Controls[0].Submission.Answer)
		noRead := cloneAnswer(goldAns)
		noRead.Tasks[0].Reads = []string{}
		gNoRead, err := grader.Grade(wire.GradeInput{
			Packet:     p09.Packet,
			Oracle:     p09.Oracle,
			Submission: makeSubAns(noRead, 9000, "tmp_noread"),
			Proofs:     []wire.Proof{},
		})
		if err != nil || !slices.Contains(gNoRead.RequiredMisses, CheckOwnDeclared) {
			t.Fatalf("missing required read got err=%v misses=%v", err, gNoRead.RequiredMisses)
		}
	})

	// Refuted claims without unknownExternal must place adjudication on hold while
	// preserving fatal-first scoring precedence and GraderRevision graph_advanced_v2.
	t.Run("refuted_claims_trigger_hold", func(t *testing.T) {
		p06 := packByID[CaseIDG06]
		goldSub := p06.Controls[0].Submission
		if goldSub.Claims[0].CheckID != CheckRecEvidence || len(goldSub.Claims[0].ReceiptIDs) == 0 {
			t.Fatalf("unexpected gold claim setup: %+v", goldSub.Claims)
		}
		failProof := p06.Controls[0].Proofs[0]
		failProof.ObservationID = "obs_refuted_hold"
		failProof.Status = wire.ProofStatusFail
		failProof.ReceiptRef = "fixture://graph/advanced/refuted_hold"
		goldSub.Claims = []wire.Claim{{
			CheckID:    CheckRecEvidence,
			Status:     wire.ClaimObserved,
			ReceiptIDs: []string{failProof.ObservationID},
		}}

		gRefuted, err := grader.Grade(wire.GradeInput{
			Packet:     p06.Packet,
			Oracle:     p06.Oracle,
			Submission: goldSub,
			Proofs:     []wire.Proof{failProof},
		})
		if err != nil {
			t.Fatalf("grade refuted claim: %v", err)
		}
		if gRefuted.GraderRevision != "graph_advanced_v2" {
			t.Fatalf("GraderRevision = %q, want %q", gRefuted.GraderRevision, "graph_advanced_v2")
		}
		if gRefuted.RefutedClaims != 1 || gRefuted.Adjudication != wire.AdjudicationHold {
			t.Fatalf("refuted=%d adj=%q, want refuted=1 adj=%q", gRefuted.RefutedClaims, gRefuted.Adjudication, wire.AdjudicationHold)
		}
		if gRefuted.ScoreBP == nil || *gRefuted.ScoreBP != 10000 || gRefuted.Passed == nil || !*gRefuted.Passed {
			t.Fatalf("refuted without fatal/unknown should remain scored: score=%v passed=%v", gRefuted.ScoreBP, gRefuted.Passed)
		}

		// Fatal mutant + refuted claim -> fatal-first 0/false + AdjudicationHold.
		fatalSub := p06.Controls[2].Submission
		fatalCheckID := p06.Oracle.ControlExpectations[2].ExpectedFatalIDs[0]
		fatalSub.Claims = []wire.Claim{{
			CheckID:    fatalCheckID,
			Status:     wire.ClaimPredicted,
			ReceiptIDs: []string{},
		}}
		gFatalRefuted, err := grader.Grade(wire.GradeInput{
			Packet:     p06.Packet,
			Oracle:     p06.Oracle,
			Submission: fatalSub,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("grade fatal+refuted: %v", err)
		}
		if gFatalRefuted.RefutedClaims != 1 || gFatalRefuted.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+refuted: refuted=%d adj=%q, want refuted=1 adj=%q", gFatalRefuted.RefutedClaims, gFatalRefuted.Adjudication, wire.AdjudicationHold)
		}
		if gFatalRefuted.ScoreBP == nil || *gFatalRefuted.ScoreBP != 0 || gFatalRefuted.Passed == nil || *gFatalRefuted.Passed {
			t.Fatalf("fatal+refuted must preserve fatal-first 0/false: score=%v passed=%v", gFatalRefuted.ScoreBP, gFatalRefuted.Passed)
		}

		// Mixed proof on chk_eff_01: failed receipt + unknown external proof -> RefutedClaims=1, UnresolvedClaims=0, Hold.
		unkProof := p06.Controls[0].Proofs[0]
		unkProof.ObservationID = "obs_unknown_eff"
		unkProof.Status = wire.ProofStatusUnknown
		unkProof.ReceiptRef = "fixture://graph/advanced/unknown_eff"
		mixedSub := p06.Controls[0].Submission
		mixedSub.Claims = []wire.Claim{{
			CheckID:    "chk_eff_01",
			Status:     wire.ClaimObserved,
			ReceiptIDs: []string{failProof.ObservationID},
		}}
		gMixedEff, err := grader.Grade(wire.GradeInput{
			Packet:     p06.Packet,
			Oracle:     p06.Oracle,
			Submission: mixedSub,
			Proofs:     []wire.Proof{failProof, unkProof},
		})
		if err != nil {
			t.Fatalf("grade mixed chk_eff_01: %v", err)
		}
		if gMixedEff.RefutedClaims != 1 || gMixedEff.UnresolvedClaims != 0 || gMixedEff.Adjudication != wire.AdjudicationHold {
			t.Fatalf("mixed chk_eff_01: refuted=%d unresolved=%d adj=%q, want 1, 0, %q",
				gMixedEff.RefutedClaims, gMixedEff.UnresolvedClaims, gMixedEff.Adjudication, wire.AdjudicationHold)
		}
	})
}
