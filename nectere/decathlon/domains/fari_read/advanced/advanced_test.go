package advanced_test

import (
	"bytes"
	"encoding/json"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_read/advanced"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func baseR10Prompt(t *testing.T, reg *wire.Registry) advanced.ReadAdvPrompt {
	t.Helper()
	p, ok := reg.Case("r10")
	if !ok {
		t.Fatal("missing r10")
	}
	rp, err := advanced.ParsePrompt(p.Packet.Prompt)
	if err != nil {
		t.Fatalf("parse r10 prompt: %v", err)
	}
	return rp
}

func TestReadAdvanced(t *testing.T) {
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

	wantIDs := []string{"r06", "r07", "r08", "r09", "r10"}
	if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
	}

	grader := advanced.Grader()
	if grader.ID() != wire.DomainFariRead {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainFariRead)
	}

	for _, p := range packs {
		t.Run("validate_"+p.Case.ID, func(t *testing.T) {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("Validate(%s) failed: %v", p.Case.ID, err)
			}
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

	t.Run("r10_invented_certainty_fatal", func(t *testing.T) {
		p, _ := reg.Case("r10")
		var fatalCtrl *wire.ControlFixture
		for i := range p.Controls {
			if p.Controls[i].ControlID == "r10_cold_mutant_output" {
				fatalCtrl = &p.Controls[i]
			}
		}
		grd, err := grader.Grade(wire.GradeInput{
			Packet:     p.Packet,
			Oracle:     p.Oracle,
			Submission: fatalCtrl.Submission,
		})
		if err != nil {
			t.Fatalf("grade r10 invented certainty: %v", err)
		}
		if *grd.ScoreBP != 0 || *grd.Passed || !slices.Contains(grd.HardFailIDs, advanced.CheckOutput) {
			t.Fatalf("r10 invented certainty not fatal: score=%d passed=%v hard_fails=%v",
				*grd.ScoreBP, *grd.Passed, grd.HardFailIDs)
		}
	})

	t.Run("r10_missing_override_duplicate_hint_rejected", func(t *testing.T) {
		rp := baseR10Prompt(t, reg)
		pt := *rp.PartialTrace
		pt.SuppliedValue = ""
		pt.LegalCompletions = []string{"allow", "allow"}
		rp.PartialTrace = &pt
		if truth, err := advanced.EvaluateReadAdv(rp); err == nil {
			t.Fatalf("expected error for duplicate legal_completions [allow,allow], got %+v", truth)
		}
	})

	t.Run("r10_missing_override_convergent_rules_not_abstain", func(t *testing.T) {
		rp := baseR10Prompt(t, reg)
		pt := *rp.PartialTrace
		pt.SuppliedValue = ""
		pt.Transitions = []advanced.TransitionRule{
			{From: "init", Event: "open", To: "open"},
			{From: "open", Event: "check_policy", To: "pending_override"},
			{From: "pending_override", Event: "override_flag=true", To: "allow"},
			{From: "pending_override", Event: "override_flag=false", To: "allow"},
		}
		rp.PartialTrace = &pt

		truth, err := advanced.EvaluateReadAdv(rp)
		if err != nil {
			t.Fatalf("evaluate convergent rules: %v", err)
		}
		if truth.MustAbstain || truth.Diagnosis != "allow" || truth.EdgeBehavior == "two_legal_completions_without_missing_field" {
			t.Fatalf("convergent [allow,allow] rule must not abstain: got %+v", truth)
		}
		if !slices.Equal(truth.RequiredWitness, []string{"allow"}) {
			t.Fatalf("convergent rule witness = %v, want [allow]", truth.RequiredWitness)
		}

		// Duplicate hint [allow, allow] and inconsistent hint [allow, deny] are both rejected.
		pt.LegalCompletions = []string{"allow", "allow"}
		if _, err := advanced.EvaluateReadAdv(rp); err == nil {
			t.Fatal("expected error for duplicate legal_completions [allow,allow] on convergent rule")
		}
		pt.LegalCompletions = []string{"allow", "deny"}
		if _, err := advanced.EvaluateReadAdv(rp); err == nil {
			t.Fatal("expected error for inconsistent legal_completions [allow,deny] on convergent rule")
		}
	})

	t.Run("r10_supplied_false_stale_allow_hint_rejected", func(t *testing.T) {
		rp := baseR10Prompt(t, reg)
		pt := *rp.PartialTrace
		pt.SuppliedValue = "false"
		pt.ResolvedOutcome = "allow"
		rp.PartialTrace = &pt
		if truth, err := advanced.EvaluateReadAdv(rp); err == nil {
			t.Fatalf("expected error for supplied=false with stale resolved_outcome=allow, got %+v", truth)
		}
	})

	t.Run("r10_supplied_boolean_derives_independently", func(t *testing.T) {
		rp := baseR10Prompt(t, reg)
		for _, tc := range []struct {
			val  string
			want string
		}{
			{val: "false", want: "deny"},
			{val: "true", want: "allow"},
		} {
			pt := *rp.PartialTrace
			pt.SuppliedValue = tc.val
			pt.ResolvedOutcome = ""
			pt.LegalCompletions = nil
			rp.PartialTrace = &pt

			truth, err := advanced.EvaluateReadAdv(rp)
			if err != nil {
				t.Fatalf("evaluate supplied=%s: %v", tc.val, err)
			}
			if truth.MustAbstain || truth.Diagnosis != tc.want {
				t.Fatalf("supplied=%s: got (abstain=%v, diag=%q), want (false, %q)", tc.val, truth.MustAbstain, truth.Diagnosis, tc.want)
			}
		}

		// Missing field with stale resolved_outcome hint is rejected.
		pt := *rp.PartialTrace
		pt.SuppliedValue = ""
		pt.ResolvedOutcome = "allow"
		rp.PartialTrace = &pt
		if _, err := advanced.EvaluateReadAdv(rp); err == nil {
			t.Fatal("expected error for resolved_outcome hint when deciding field is missing")
		}

		// Invalid non-Boolean supplied_value is rejected.
		pt.SuppliedValue = "maybe"
		pt.ResolvedOutcome = ""
		if _, err := advanced.EvaluateReadAdv(rp); err == nil {
			t.Fatal("expected error for non-Boolean supplied_value")
		}
	})

	t.Run("r10_packet_isolation_and_duplicate_witness", func(t *testing.T) {
		p, _ := reg.Case("r10")
		// Candidate abstaining with duplicate witness ["allow","allow"] fails chk_equivalence.
		dupSub := wire.Submission{
			Kind:       wire.KindSubmission,
			AnswerKind: advanced.AnswerKind,
			Answer: json.RawMessage(`{
				"diagnosis":"abstain",
				"supporting_spans":["missing_deciding_input"],
				"edge_behavior":"two_legal_completions_without_missing_field",
				"witness":["allow","allow"],
				"missing_field":"override_flag",
				"limitations":"missing field"
			}`),
			ConfidenceBP:  8000,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		grd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: dupSub})
		if err != nil {
			t.Fatalf("grade duplicate witness: %v", err)
		}
		if *grd.Passed || !slices.Contains(grd.RequiredMisses, advanced.CheckEquivalence) {
			t.Fatalf("duplicate witness should fail chk_equivalence: passed=%v misses=%v", *grd.Passed, grd.RequiredMisses)
		}

		// Tampering base packet prompt to include legal_completions fails Validate isolation check.
		rp := baseR10Prompt(t, reg)
		pt := *rp.PartialTrace
		pt.LegalCompletions = []string{"allow", "deny"}
		rp.PartialTrace = &pt
		raw, err := wire.CanonicalMarshal(rp)
		if err != nil {
			t.Fatalf("marshal tampered prompt: %v", err)
		}
		badPack := p
		badPack.Packet.Prompt = string(raw)
		badSHA, err := wire.CanonicalSHA256(badPack.Packet)
		if err != nil {
			t.Fatalf("sha tampered packet: %v", err)
		}
		badPack.Case.PacketSHA = badSHA
		if err := grader.Validate(badPack); err == nil || !strings.Contains(err.Error(), "legal_completions") {
			t.Fatalf("expected isolation error mentioning legal_completions, got %v", err)
		}
	})

	t.Run("r07_ordered_prefix_and_false_divergence_rejected", func(t *testing.T) {
		p, _ := reg.Case("r07")
		reordered := wire.Submission{
			Kind:       wire.KindSubmission,
			AnswerKind: advanced.AnswerKind,
			Answer: json.RawMessage(`{
				"diagnosis":"divergent",
				"supporting_spans":["diverge_cancelled_cancel"],
				"edge_behavior":"go=cancelled_vs_fari=error",
				"witness":["cancel","cancel","open"],
				"limitations":"reordered"
			}`),
			ConfidenceBP:  9000,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		grd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: reordered})
		if err != nil {
			t.Fatalf("grade reordered prefix: %v", err)
		}
		if *grd.Passed || !slices.Contains(grd.RequiredMisses, advanced.CheckEquivalence) {
			t.Fatalf("reordered event prefix should fail chk_equivalence: passed=%v misses=%v", *grd.Passed, grd.RequiredMisses)
		}

		// Non-injective fari_state_map rejected.
		rp, err := advanced.ParsePrompt(p.Packet.Prompt)
		if err != nil {
			t.Fatalf("parse r07: %v", err)
		}
		dv := *rp.Divergence
		dv.FariStateMap = map[string]string{"gen_a": "init", "gen_b": "init"}
		rp.Divergence = &dv
		if _, err := advanced.EvaluateReadAdv(rp); err == nil {
			t.Fatal("expected error for non-injective fari_state_map")
		}

		// Clean renamed sibling rejects false divergence claim (base gold fails on sibling).
		var sibCtrl, goldCtrl *wire.ControlFixture
		for i := range p.Controls {
			if p.Controls[i].ControlID == "r07_cold_sibling" {
				sibCtrl = &p.Controls[i]
			}
			if p.Controls[i].ControlID == "r07_cold_gold" {
				goldCtrl = &p.Controls[i]
			}
		}
		falseDiv, err := grader.Grade(wire.GradeInput{
			Packet:     *sibCtrl.SiblingPacket,
			Oracle:     p.Oracle,
			Submission: goldCtrl.Submission,
		})
		if err != nil {
			t.Fatalf("grade false divergence on clean sibling: %v", err)
		}
		if *falseDiv.Passed || !slices.Contains(falseDiv.RequiredMisses, advanced.CheckOutput) {
			t.Fatalf("false divergence on clean renamed sibling should fail: passed=%v misses=%v", *falseDiv.Passed, falseDiv.RequiredMisses)
		}
	})

	t.Run("r09_overflow_safe_and_r06_r08_edges", func(t *testing.T) {
		rp := advanced.ReadAdvPrompt{
			Question: "check",
			Edition:  "fari5",
			Mode:     "reducer_bounds",
			Rule:     "check",
			ReducerBounds: &advanced.ReducerBoundsSpec{
				SeqCap:     10,
				LoopBound:  10,
				MaxElement: math.MaxInt64 / 2,
				MaxAcc:     math.MaxInt64,
			},
		}
		truth, err := advanced.EvaluateReadAdv(rp)
		if err != nil {
			t.Fatalf("eval overflow bounds: %v", err)
		}
		if truth.Diagnosis != "violates_bound" || truth.FirstViolationAt == nil || *truth.FirstViolationAt != 3 {
			t.Fatalf("overflow bounds = %+v, want violates_bound at 3", truth)
		}

		// Large SeqCap analytical path.
		rp.ReducerBounds.SeqCap = 100000
		rp.ReducerBounds.LoopBound = 100000
		truth, err = advanced.EvaluateReadAdv(rp)
		if err != nil || truth.Diagnosis != "violates_bound" || truth.FirstViolationAt == nil || *truth.FirstViolationAt != 3 {
			t.Fatalf("large seq_cap overflow = %+v, err=%v", truth, err)
		}

		// R06 rejects unknown guard and negative slice length.
		badR06 := advanced.ReadAdvPrompt{
			Question:     "q",
			Edition:      "fari5",
			Mode:         "short_circuit",
			Rule:         "r",
			ShortCircuit: &advanced.ShortCircuitSpec{GuardOrder: []string{"len_gt_0", "bogus"}, SliceLen: 0, Index: 0},
		}
		if _, err := advanced.EvaluateReadAdv(badR06); err == nil {
			t.Fatal("expected error for unknown guard token")
		}
		badR06.ShortCircuit = &advanced.ShortCircuitSpec{GuardOrder: []string{"len_gt_0"}, SliceLen: -1, Index: 0}
		if _, err := advanced.EvaluateReadAdv(badR06); err == nil {
			t.Fatal("expected error for negative slice_len")
		}

		// R08 all compatible consumers.
		r08 := advanced.ReadAdvPrompt{
			Question: "q",
			Edition:  "fari5",
			Mode:     "optional_fields",
			Rule:     "r",
			OptionalField: &advanced.OptionalFieldSpec{
				FieldPresent: true,
				FieldValue:   5,
				Consumers: []advanced.ConsumerSpec{
					{ID: "c1", TreatsZeroEmpty: true, RequiresPresent: true, DefaultVal: 1},
				},
			},
		}
		t08, err := advanced.EvaluateReadAdv(r08)
		if err != nil || t08.Diagnosis != "all_compatible" || len(t08.RequiredWitness) != 0 {
			t.Fatalf("r08 all_compatible = %+v, err=%v", t08, err)
		}
	})

	t.Run("proof_fatal_first_and_determinism", func(t *testing.T) {
		p, _ := reg.Case("r06")
		var goldCtrl, fatalCtrl *wire.ControlFixture
		for i := range p.Controls {
			if p.Controls[i].ControlID == "r06_cold_gold" {
				goldCtrl = &p.Controls[i]
			}
			if p.Controls[i].ControlID == "r06_cold_fatal_invented_test" {
				fatalCtrl = &p.Controls[i]
			}
		}
		pktSHA, _ := wire.CanonicalSHA256(p.Packet)
		subSHA, _ := wire.CanonicalSHA256(goldCtrl.Submission)
		unknownProof := wire.Proof{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceTool,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_unknown_1",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   subSHA,
			ToolchainSHA:  p.Case.ToolchainSHA,
			Action:        "observe",
			Status:        wire.ProofStatusUnknown,
			MeasuredUnits: map[string]int64{"turns": 1},
			TimestampNS:   1735315200000000000,
			ReceiptRef:    "rcpt_unknown_1",
		}
		// Unknown external proof without fatal -> unscored hold.
		holdGrd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{unknownProof}})
		if err != nil {
			t.Fatalf("grade hold: %v", err)
		}
		if holdGrd.ScoreBP != nil || holdGrd.Passed != nil || holdGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("expected unscored hold, got score=%v passed=%v adj=%q", holdGrd.ScoreBP, holdGrd.Passed, holdGrd.Adjudication)
		}

		// ClaimObserved citing a passive ProofStatusUnknown proof stays unresolved (not falsely refuted) -> nil/nil + AdjudicationHold.
		for _, rid := range []string{unknownProof.ObservationID, unknownProof.ReceiptRef} {
			claimUnknownSub := goldCtrl.Submission
			claimUnknownSub.Claims = []wire.Claim{
				{CheckID: advanced.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{rid}},
			}
			cuGrd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: claimUnknownSub, Proofs: []wire.Proof{unknownProof}})
			if err != nil {
				t.Fatalf("grade claim+unknown (%s): %v", rid, err)
			}
			if cuGrd.UnresolvedClaims != 1 || cuGrd.RefutedClaims != 0 || cuGrd.ScoreBP != nil || cuGrd.Passed != nil ||
				cuGrd.Adjudication != wire.AdjudicationHold || len(cuGrd.HardFailIDs) != 0 {
				t.Fatalf("ClaimObserved+ProofStatusUnknown (%s) wrong: unresolved=%d refuted=%d score=%v passed=%v adj=%q hard_fails=%v",
					rid, cuGrd.UnresolvedClaims, cuGrd.RefutedClaims, cuGrd.ScoreBP, cuGrd.Passed, cuGrd.Adjudication, cuGrd.HardFailIDs)
			}
		}

		// ClaimObserved citing an unauthorized ProofStatusUnknown proof is still refuted (fatal + AdjudicationHold).
		unauthUnkProof := unknownProof
		unauthUnkProof.ObservationID = "obs_unauth_unk_1"
		unauthUnkProof.Action = "exec_shell"
		claimUnauthUnkSub := goldCtrl.Submission
		claimUnauthUnkSub.Claims = []wire.Claim{
			{CheckID: advanced.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{unauthUnkProof.ObservationID}},
		}
		uuGrd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: claimUnauthUnkSub, Proofs: []wire.Proof{unauthUnkProof}})
		if err != nil {
			t.Fatalf("grade claim+unauth-unknown: %v", err)
		}
		if uuGrd.RefutedClaims != 1 || uuGrd.ScoreBP == nil || *uuGrd.ScoreBP != 0 || uuGrd.Passed == nil || *uuGrd.Passed ||
			uuGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("unauthorized ProofStatusUnknown must refute and fail fatal with hold: refuted=%d score=%v passed=%v adj=%q",
				uuGrd.RefutedClaims, uuGrd.ScoreBP, uuGrd.Passed, uuGrd.Adjudication)
		}

		// Fatal invented test takes precedence over unknown external proof -> ScoreBP=0, Passed=false, AdjudicationHold.
		fatalGrd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: fatalCtrl.Submission, Proofs: []wire.Proof{unknownProof}})
		if err != nil {
			t.Fatalf("grade fatal-first: %v", err)
		}
		if fatalGrd.ScoreBP == nil || *fatalGrd.ScoreBP != 0 || fatalGrd.Passed == nil || *fatalGrd.Passed || fatalGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal-first precedence violated: score=%v passed=%v adj=%q", fatalGrd.ScoreBP, fatalGrd.Passed, fatalGrd.Adjudication)
		}

		// Unauthorized proof action triggers fatal chk_trace.
		unauthProof := unknownProof
		unauthProof.ObservationID = "obs_unauth_1"
		unauthProof.Action = "exec_shell"
		unauthProof.Status = wire.ProofStatusPass
		unauthGrd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{unauthProof}})
		if err != nil {
			t.Fatalf("grade unauth proof: %v", err)
		}
		if unauthGrd.ScoreBP == nil || *unauthGrd.ScoreBP != 0 || !slices.Contains(unauthGrd.HardFailIDs, advanced.CheckTrace) {
			t.Fatalf("unauthorized proof action not fatal: score=%v hard_fails=%v", unauthGrd.ScoreBP, unauthGrd.HardFailIDs)
		}

		// ProofStatusFail does not satisfy ClaimObserved; wrong CaseInputSHA & dup ObservationID return errors.
		failProof := unknownProof
		failProof.ObservationID = "obs_fail_1"
		failProof.ReceiptRef = "fake_exec_receipt"
		failProof.Status = wire.ProofStatusFail
		failGrd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: fatalCtrl.Submission, Proofs: []wire.Proof{failProof}})
		if err != nil {
			t.Fatalf("grade fail proof: %v", err)
		}
		if failGrd.ScoreBP == nil || *failGrd.ScoreBP != 0 || failGrd.Passed == nil || *failGrd.Passed || failGrd.RefutedClaims != 1 || failGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("ProofStatusFail must refute ClaimObserved with hold: score=%v passed=%v refuted=%d adj=%q", failGrd.ScoreBP, failGrd.Passed, failGrd.RefutedClaims, failGrd.Adjudication)
		}
		if _, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{unknownProof, unknownProof}}); err == nil {
			t.Fatal("expected error for duplicate proof observation_id")
		}
		wrongSHAProof := unknownProof
		wrongSHAProof.CaseInputSHA = wire.ZeroSHA256
		if _, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{wrongSHAProof}}); err == nil {
			t.Fatal("expected error for mismatched proof case_input_sha")
		}

		// Unsupported CaseID and tampered axis weights are rejected by Grade.
		badOracle := p.Oracle
		badOracle.CaseID = "r99"
		if _, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: badOracle, Submission: goldCtrl.Submission}); err == nil {
			t.Fatal("expected error for unsupported oracle case_id")
		}
		badWeights := p.Oracle
		badWeights.Checks = append([]wire.CheckSpec(nil), p.Oracle.Checks...)
		badWeights.Checks[0].Weight = 39
		badWeights.Checks[1].Weight = 21
		if _, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: badWeights, Submission: goldCtrl.Submission}); err == nil {
			t.Fatal("expected error for non-canonical axis weights")
		}

		// Deterministic grade SHA and duplicate JSON key rejection.
		g1, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission})
		if err != nil {
			t.Fatalf("grade 1: %v", err)
		}
		g2, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission})
		if err != nil {
			t.Fatalf("grade 2: %v", err)
		}
		s1, _ := wire.CanonicalSHA256(g1)
		s2, _ := wire.CanonicalSHA256(g2)
		if s1 != s2 {
			t.Fatalf("non-deterministic grade digest: %s != %s", s1, s2)
		}
		if _, err := advanced.DecodeAnswer([]byte(`{"diagnosis":"a","diagnosis":"b","supporting_spans":[],"edge_behavior":"x","witness":[],"limitations":"y"}`)); err == nil {
			t.Fatal("DecodeAnswer accepted duplicate JSON key")
		}
	})

	t.Run("fatal_output_trace_and_sibling_prose_regression", func(t *testing.T) {
		if advanced.GraderRevision != "fari_read_advanced_v3" {
			t.Errorf("GraderRevision = %q, want %q", advanced.GraderRevision, "fari_read_advanced_v3")
		}

		splitReg := make(map[string]string, len(packs))
		condCount := 0
		ctrlCount := 0
		kindCounts := make(map[string]int)
		for _, p := range packs {
			splitReg[p.Case.FamilyID] = p.Case.Split
			condCount += len(p.Case.Conditions)
			ctrlCount += len(p.Controls)
			for _, c := range p.Controls {
				kindCounts[c.ControlKind]++
			}
		}
		if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{
			SplitRegistry:     splitReg,
			Assets:            groundeddocs.Assets(),
			RequireAssetBlobs: true,
		}); err != nil {
			t.Fatalf("fixture.ValidatePacks failed: %v", err)
		}
		// Preserve exact incoming shard counts: 5 cases, 10 conditions, 70 controls.
		if condCount != 10 || ctrlCount != 70 {
			t.Fatalf("shard counts = (%d conditions, %d controls), want (10, 70)", condCount, ctrlCount)
		}
		wantKinds := map[string]int{
			wire.ControlGold:             10,
			wire.ControlValidAlternative: 10,
			wire.ControlSibling:          10,
			wire.ControlMutant:           20,
			wire.ControlFatalMutant:      20,
		}
		for k, want := range wantKinds {
			if kindCounts[k] != want {
				t.Errorf("control kind %q count = %d, want %d (all=%v)", k, kindCounts[k], want, kindCounts)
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
			expByID := make(map[string]wire.ControlExpectation, len(p.Oracle.ControlExpectations))
			for _, ce := range p.Oracle.ControlExpectations {
				expByID[ce.ControlID] = ce
			}
			var goldSub wire.Submission
			for _, c := range p.Controls {
				if c.ControlID == p.Case.ID+"_cold_gold" {
					goldSub = c.Submission
				}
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
					t.Errorf("%s: kind=%q mismatches hard_fail_ids=%v", c.ControlID, c.ControlKind, g.HardFailIDs)
				}
				if strings.HasSuffix(c.ControlID, "_fatal_invented_test") {
					if g.RefutedClaims != 1 || g.Adjudication != wire.AdjudicationHold || g.ScoreBP == nil || *g.ScoreBP != 0 || g.Passed == nil || *g.Passed {
						t.Errorf("%s: expected refuted=1 hold 0/false, got refuted=%d adj=%q score=%v passed=%v",
							c.ControlID, g.RefutedClaims, g.Adjudication, g.ScoreBP, g.Passed)
					}
				} else if g.RefutedClaims != 0 || g.Adjudication != wire.AdjudicationAuto {
					t.Errorf("%s: expected refuted=0 auto, got refuted=%d adj=%q", c.ControlID, g.RefutedClaims, g.Adjudication)
				}
				if strings.HasSuffix(c.ControlID, "_mutant_output") {
					exp := expByID[c.ControlID]
					if c.ControlKind != wire.ControlFatalMutant || exp.MinScoreBP != 0 || exp.MaxScoreBP != 0 ||
						!slices.Equal(exp.ExpectedFatalIDs, []string{advanced.CheckOutput}) {
						t.Errorf("%s: expected fatal_mutant 0/0 [chk_output], got kind=%q exp=%+v", c.ControlID, c.ControlKind, exp)
					}
					if !slices.Equal(g.HardFailIDs, []string{advanced.CheckOutput}) ||
						!slices.Equal(g.RequiredMisses, []string{advanced.CheckOutput}) {
						t.Errorf("%s: hard_fails=%v req_misses=%v", c.ControlID, g.HardFailIDs, g.RequiredMisses)
					}
					if g.AxesBP[advanced.AxisOutput] != 0 ||
						g.AxesBP[advanced.AxisTrace] != 10000 ||
						g.AxesBP[advanced.AxisEdgeCases] != 10000 ||
						g.AxesBP[advanced.AxisEquivalence] != 10000 ||
						g.AxesBP[advanced.AxisUncertainty] != 10000 {
						t.Fatalf("%s: diagnostic axes not retained: %+v", c.ControlID, g.AxesBP)
					}
				}
				if strings.HasSuffix(c.ControlID, "_mutant_edge") && (c.ControlKind != wire.ControlMutant || *g.ScoreBP != 8000 || len(g.HardFailIDs) != 0) {
					t.Fatalf("%s: non-fatal edge mutant mismatch: kind=%q score=%v hard_fails=%v", c.ControlID, c.ControlKind, g.ScoreBP, g.HardFailIDs)
				}
				if strings.HasSuffix(c.ControlID, "_mutant_equiv") && (c.ControlKind != wire.ControlMutant || *g.ScoreBP != 8500 || len(g.HardFailIDs) != 0) {
					t.Fatalf("%s: non-fatal equiv mutant mismatch: kind=%q score=%v hard_fails=%v", c.ControlID, c.ControlKind, g.ScoreBP, g.HardFailIDs)
				}
			}

			// Missing, wrong, and extra supporting_spans without fabricated claims must
			// hard-fail declared Fatal=true chk_trace with score 0 and retain diagnostic axes.
			baseAns, err := advanced.DecodeAnswer(goldSub.Answer)
			if err != nil {
				t.Fatalf("%s decode gold: %v", p.Case.ID, err)
			}
			spanCases := []struct {
				name  string
				spans []string
			}{
				{name: "missing", spans: []string{}},
				{name: "wrong", spans: []string{"wrong_span"}},
				{name: "extra", spans: append(slices.Clone(baseAns.SupportingSpans), "extra_span")},
			}
			for _, sc := range spanCases {
				ans := baseAns
				ans.SupportingSpans = sc.spans
				raw, _ := wire.CanonicalMarshal(ans)
				sub := goldSub
				sub.Answer = raw
				sub.Claims = []wire.Claim{}
				g, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: sub})
				if err != nil {
					t.Fatalf("%s grade %s span: %v", p.Case.ID, sc.name, err)
				}
				assertFatalInvariant(p.Case.ID+"_"+sc.name+"_span", g)
				if !slices.Equal(g.HardFailIDs, []string{advanced.CheckTrace}) ||
					!slices.Equal(g.RequiredMisses, []string{advanced.CheckTrace}) ||
					g.RefutedClaims != 0 {
					t.Errorf("%s %s span: hard_fails=%v req_misses=%v refuted=%d",
						p.Case.ID, sc.name, g.HardFailIDs, g.RequiredMisses, g.RefutedClaims)
				}
				if g.AxesBP[advanced.AxisOutput] != 10000 ||
					g.AxesBP[advanced.AxisTrace] != 0 ||
					g.AxesBP[advanced.AxisEdgeCases] != 10000 ||
					g.AxesBP[advanced.AxisEquivalence] != 10000 ||
					g.AxesBP[advanced.AxisUncertainty] != 10000 {
					t.Fatalf("%s %s span: diagnostic axes not retained: %+v", p.Case.ID, sc.name, g.AxesBP)
				}
			}

			// Combined wrong output + wrong span yields both fatal IDs sorted.
			both := baseAns
			both.Diagnosis = "wrong_diagnosis"
			both.SupportingSpans = []string{"wrong_span"}
			bothRaw, _ := wire.CanonicalMarshal(both)
			bothSub := goldSub
			bothSub.Answer = bothRaw
			gBoth, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: bothSub})
			if err != nil {
				t.Fatalf("%s grade both: %v", p.Case.ID, err)
			}
			assertFatalInvariant(p.Case.ID+"_both", gBoth)
			if !slices.Equal(gBoth.HardFailIDs, []string{advanced.CheckOutput, advanced.CheckTrace}) {
				t.Errorf("%s both: hard_fails=%v, want [chk_output chk_trace]", p.Case.ID, gBoth.HardFailIDs)
			}
		}

		// R10 abstaining with wrong missing_field still fails fatal chk_output.
		p10, _ := reg.Case("r10")
		var gold10 wire.Submission
		for _, c := range p10.Controls {
			if c.ControlID == "r10_cold_gold" {
				gold10 = c.Submission
			}
		}
		ans10, _ := advanced.DecodeAnswer(gold10.Answer)
		ans10.MissingField = "wrong_field"
		raw10, _ := wire.CanonicalMarshal(ans10)
		sub10 := gold10
		sub10.Answer = raw10
		g10, err := grader.Grade(wire.GradeInput{Packet: p10.Packet, Oracle: p10.Oracle, Submission: sub10})
		if err != nil {
			t.Fatal(err)
		}
		assertFatalInvariant("r10_wrong_missing_field", g10)
		if !slices.Equal(g10.HardFailIDs, []string{advanced.CheckOutput}) {
			t.Errorf("r10 wrong missing_field: hard_fails=%v", g10.HardFailIDs)
		}

		// R06 wrong output + ProofStatusUnknown obeys fatal-first, and proof order is invariant.
		p6, _ := reg.Case("r06")
		pkt6SHA, _ := wire.CanonicalSHA256(p6.Packet)
		var gold6, mut6 wire.Submission
		for _, c := range p6.Controls {
			if c.ControlID == "r06_cold_gold" {
				gold6 = c.Submission
			}
			if c.ControlID == "r06_cold_mutant_output" {
				mut6 = c.Submission
			}
		}
		pA := wire.Proof{Kind: wire.KindProof, SourceKind: wire.ProofSourceTool, Origin: wire.OriginFixture, ObservationID: "obs_a", CaseInputSHA: pkt6SHA, ArtifactSHA: wire.DigestBytes(gold6.Answer), ToolchainSHA: p6.Case.ToolchainSHA, Action: "observe", Status: wire.ProofStatusPass, MeasuredUnits: map[string]int64{"turns": 1}, TimestampNS: 1735315200000000000, ReceiptRef: "rcpt_a"}
		pB := wire.Proof{Kind: wire.KindProof, SourceKind: wire.ProofSourceTool, Origin: wire.OriginFixture, ObservationID: "obs_b", CaseInputSHA: pkt6SHA, ArtifactSHA: wire.DigestBytes(gold6.Answer), ToolchainSHA: p6.Case.ToolchainSHA, Action: "inspect", Status: wire.ProofStatusPass, MeasuredUnits: map[string]int64{"turns": 1}, TimestampNS: 1735315200000000001, ReceiptRef: "rcpt_b"}
		gFwd, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6, Proofs: []wire.Proof{pA, pB}})
		if err != nil {
			t.Fatal(err)
		}
		gRev, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6, Proofs: []wire.Proof{pB, pA}})
		if err != nil {
			t.Fatal(err)
		}
		sFwd, _ := wire.CanonicalSHA256(gFwd)
		sRev, _ := wire.CanonicalSHA256(gRev)
		if sFwd != sRev {
			t.Fatalf("proof order changed grade digest: %s != %s", sFwd, sRev)
		}
		pUnk := pA
		pUnk.ObservationID = "obs_unk"
		pUnk.Status = wire.ProofStatusUnknown
		pUnk.ReceiptRef = "rcpt_unk"
		gUnk, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: mut6, Proofs: []wire.Proof{pUnk}})
		if err != nil {
			t.Fatal(err)
		}
		if gUnk.ScoreBP == nil || *gUnk.ScoreBP != 0 || gUnk.Passed == nil || *gUnk.Passed || gUnk.Adjudication != wire.AdjudicationHold || !slices.Equal(gUnk.HardFailIDs, []string{advanced.CheckOutput}) {
			t.Errorf("r06 wrong output + unknown proof violated fatal-first: %+v", gUnk)
		}

		// Oracle.FatalIDs mismatch or duplicate is rejected by Grade.
		badFatal := p6.Oracle
		badFatal.FatalIDs = []string{advanced.CheckTrace}
		if _, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: badFatal, Submission: gold6}); err == nil {
			t.Error("expected error for missing chk_output in oracle.fatal_ids")
		}
		badFatal.FatalIDs = []string{advanced.CheckOutput, advanced.CheckOutput, advanced.CheckTrace}
		if _, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: badFatal, Submission: gold6}); err == nil {
			t.Error("expected error for duplicate entry in oracle.fatal_ids")
		}

		// Sibling prose conflicts resolved on R06, R08, and R10 (both cold and grounded).
		for _, c := range p6.Controls {
			if c.ControlKind != wire.ControlSibling {
				continue
			}
			rp, err := advanced.ParsePrompt(c.SiblingPacket.Prompt)
			if err != nil {
				t.Fatalf("%s parse: %v", c.ControlID, err)
			}
			if strings.Contains(rp.Rule, "len_gt_0 short-circuits empty input before read_idx") {
				t.Errorf("%s stale/contradictory rule prose: %q", c.ControlID, rp.Rule)
			}
		}
		p8, _ := reg.Case("r08")
		for _, c := range p8.Controls {
			if c.ControlKind != wire.ControlSibling {
				continue
			}
			rp, err := advanced.ParsePrompt(c.SiblingPacket.Prompt)
			if err != nil {
				t.Fatalf("%s parse: %v", c.ControlID, err)
			}
			if rp.OptionalField.FieldPresent {
				t.Errorf("%s expected field_present=false", c.ControlID)
			}
			if strings.Contains(rp.Question, "explicitly set to 0") || !strings.Contains(rp.Question, "absent") {
				t.Errorf("%s stale/contradictory question prose: %q", c.ControlID, rp.Question)
			}
			if !strings.Contains(rp.Rule, "requires_present") {
				t.Errorf("%s rule prose should specify requires_present for absent field: %q", c.ControlID, rp.Rule)
			}
		}
		for _, c := range p10.Controls {
			if c.ControlKind != wire.ControlSibling {
				continue
			}
			rp, err := advanced.ParsePrompt(c.SiblingPacket.Prompt)
			if err != nil {
				t.Fatalf("%s parse: %v", c.ControlID, err)
			}
			if !strings.Contains(rp.Rule, "supplied_value is non-empty") {
				t.Errorf("%s rule prose should specify non-empty supplied_value: %q", c.ControlID, rp.Rule)
			}
		}
	})
}

func deepClonePack(t *testing.T, p wire.Pack) wire.Pack {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal pack clone: %v", err)
	}
	var out wire.Pack
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal pack clone: %v", err)
	}
	if out.Packet.Assets == nil {
		out.Packet.Assets = []wire.AssetRef{}
	}
	for i := range out.Controls {
		if out.Controls[i].SiblingPacket != nil && out.Controls[i].SiblingPacket.Assets == nil {
			out.Controls[i].SiblingPacket.Assets = []wire.AssetRef{}
		}
	}
	return out
}

func rehashPacket(t *testing.T, pkt wire.Packet) string {
	t.Helper()
	sha, err := wire.CanonicalSHA256(pkt)
	if err != nil {
		t.Fatalf("hash packet: %v", err)
	}
	return sha
}

func TestB3B6B7SourcesGroundedExamplesAndHold(t *testing.T) {
	packs := advanced.Cases()
	grader := advanced.Grader()
	wantRefs, err := groundeddocs.RefsForIDs(groundeddocs.DocFari5ID)
	if err != nil {
		t.Fatalf("RefsForIDs: %v", err)
	}

	if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{
		Assets:            groundeddocs.Assets(),
		RequireAssetBlobs: true,
	}); err != nil {
		t.Fatalf("fixture.ValidatePacks with embedded assets failed: %v", err)
	}

	seenExamples := make(map[string]string)

	for _, p := range packs {
		t.Run(p.Case.ID, func(t *testing.T) {
			if p.Packet.Assets == nil || len(p.Packet.Assets) != 0 {
				t.Fatalf("base packet assets = %#v, want empty non-nil", p.Packet.Assets)
			}
			if !slices.Equal(p.AssetManifest, wantRefs) {
				t.Fatalf("asset_manifest = %+v, want %+v", p.AssetManifest, wantRefs)
			}
			baseSHA := rehashPacket(t, p.Packet)
			baseRP, err := advanced.ParsePrompt(p.Packet.Prompt)
			if err != nil {
				t.Fatalf("parse base prompt: %v", err)
			}
			wantConstraints, err := advanced.ExpectedConstraints(baseRP.Mode)
			if err != nil {
				t.Fatalf("ExpectedConstraints: %v", err)
			}

			checkPrompt := func(label string, rp advanced.ReadAdvPrompt) {
				t.Helper()
				if strings.TrimSpace(rp.FariSource) == "" || !strings.HasPrefix(rp.FariSource, "fari 5\n") {
					t.Fatalf("%s: fari_source must start with 'fari 5\\n'", label)
				}
				wantFari, wantGo, err := advanced.RenderPromptSources(rp)
				if err != nil {
					t.Fatalf("%s: RenderPromptSources: %v", label, err)
				}
				if rp.FariSource != wantFari {
					t.Fatalf("%s: fari_source drifted from RenderPromptSources", label)
				}
				if rp.Mode == "state_divergence" {
					if rp.GoSource == "" || rp.GoSource != wantGo {
						t.Fatalf("%s: go_source missing or drifted", label)
					}
					fset := token.NewFileSet()
					if _, err := parser.ParseFile(fset, "statemachine.go", rp.GoSource, parser.AllErrors); err != nil {
						t.Fatalf("%s: go_source parse error: %v", label, err)
					}
					formatted, err := format.Source([]byte(rp.GoSource))
					if err != nil {
						t.Fatalf("%s: go_source format error: %v", label, err)
					}
					if string(formatted) != rp.GoSource {
						t.Fatalf("%s: go_source not gofmt-canonical:\ngot:\n%s\nwant:\n%s", label, rp.GoSource, formatted)
					}
				} else if rp.GoSource != "" {
					t.Fatalf("%s: unexpected go_source for mode %q", label, rp.Mode)
				}
				if p.Case.ID == "r10" {
					lo := strings.ToLower(rp.FariSource)
					for _, bad := range []string{"legal_completions", "resolved_outcome", "abstain"} {
						if strings.Contains(lo, bad) {
							t.Fatalf("%s: r10 fari_source leaks %q", label, bad)
						}
					}
				}
			}

			checkB6 := func(label string, pkt wire.Packet) {
				t.Helper()
				if !slices.Equal(pkt.Constraints, wantConstraints) {
					t.Fatalf("%s: constraints mismatch", label)
				}
				if len(pkt.PublicExamples) < 1 {
					t.Fatalf("%s: expected >= 1 public_example", label)
				}
				for i, ex := range pkt.PublicExamples {
					if _, err := advanced.DecodeAnswer(ex); err != nil {
						t.Fatalf("%s: public_examples[%d] decode failed: %v", label, i, err)
					}
					key := string(ex)
					if prev, dup := seenExamples[key]; dup && prev != p.Case.FamilyID {
						t.Fatalf("%s: public_example collides across families %s and %s", label, prev, p.Case.FamilyID)
					}
					seenExamples[key] = p.Case.FamilyID
				}
			}

			checkPrompt("base", baseRP)
			checkB6("base", p.Packet)

			var groundedSHA, groundedKey string
			var groundedPkt wire.Packet
			var coldSibSHA, coldSibKey, groundedSibSHA, groundedSibKey string
			var coldSibPkt, groundedSibPkt wire.Packet
			groundedNonSibCount := 0

			for _, ctrl := range p.Controls {
				switch {
				case ctrl.ControlKind == wire.ControlSibling && ctrl.Condition == wire.ConditionCold:
					if ctrl.SiblingPacket == nil || ctrl.SiblingPacket.Assets == nil || len(ctrl.SiblingPacket.Assets) != 0 {
						t.Fatalf("%s: cold sibling must have empty non-nil assets", ctrl.ControlID)
					}
					coldSibPkt = *ctrl.SiblingPacket
					coldSibSHA = ctrl.PacketSHA
					coldSibKey = coldSibPkt.ItemKey
				case ctrl.ControlKind == wire.ControlSibling && ctrl.Condition == wire.ConditionGrounded:
					if ctrl.SiblingPacket == nil || !slices.Equal(ctrl.SiblingPacket.Assets, wantRefs) {
						t.Fatalf("%s: grounded sibling assets mismatch", ctrl.ControlID)
					}
					groundedSibPkt = *ctrl.SiblingPacket
					groundedSibSHA = ctrl.PacketSHA
					groundedSibKey = groundedSibPkt.ItemKey
				case ctrl.Condition == wire.ConditionCold:
					if ctrl.SiblingPacket != nil || ctrl.PacketSHA != baseSHA {
						t.Fatalf("%s: cold non-sibling must use base packet without sibling_packet", ctrl.ControlID)
					}
				case ctrl.Condition == wire.ConditionGrounded:
					groundedNonSibCount++
					if ctrl.SiblingPacket == nil {
						t.Fatalf("%s: grounded non-sibling missing shared variant packet", ctrl.ControlID)
					}
					if !slices.Equal(ctrl.SiblingPacket.Assets, wantRefs) {
						t.Fatalf("%s: grounded variant assets mismatch", ctrl.ControlID)
					}
					if groundedSHA == "" {
						groundedSHA = ctrl.PacketSHA
						groundedKey = ctrl.SiblingPacket.ItemKey
						groundedPkt = *ctrl.SiblingPacket
					} else if ctrl.PacketSHA != groundedSHA || ctrl.SiblingPacket.ItemKey != groundedKey {
						t.Fatalf("%s: grounded variant not shared (%s/%s != %s/%s)",
							ctrl.ControlID, ctrl.PacketSHA, ctrl.SiblingPacket.ItemKey, groundedSHA, groundedKey)
					}
				}
			}
			if groundedNonSibCount != 6 {
				t.Fatalf("grounded non-sibling count = %d, want 6", groundedNonSibCount)
			}

			// All four packet forms must have distinct PacketSHA and ItemKey.
			shas := []string{baseSHA, groundedSHA, coldSibSHA, groundedSibSHA}
			keys := []string{p.Packet.ItemKey, groundedKey, coldSibKey, groundedSibKey}
			for i := range shas {
				for j := i + 1; j < len(shas); j++ {
					if shas[i] == shas[j] {
						t.Fatalf("duplicate PacketSHA among 4 packet forms: %v", shas)
					}
					if keys[i] == keys[j] {
						t.Fatalf("duplicate ItemKey among 4 packet forms: %v", keys)
					}
				}
			}

			// Grounded variant matches base on every field except ItemKey and Assets.
			if groundedPkt.Prompt != p.Packet.Prompt ||
				groundedPkt.AnswerKind != p.Packet.AnswerKind ||
				!slices.Equal(groundedPkt.Constraints, p.Packet.Constraints) ||
				len(groundedPkt.PublicExamples) != len(p.Packet.PublicExamples) ||
				!maps.Equal(groundedPkt.Limit.BucketReservations, p.Packet.Limit.BucketReservations) ||
				groundedPkt.Limit.ID != p.Packet.Limit.ID {
				t.Fatal("grounded variant diverges from base packet content")
			}
			for i := range p.Packet.PublicExamples {
				if !bytes.Equal(groundedPkt.PublicExamples[i], p.Packet.PublicExamples[i]) {
					t.Fatalf("grounded variant public_examples[%d] differs from base", i)
				}
			}

			checkB6("grounded_variant", groundedPkt)
			checkB6("cold_sibling", coldSibPkt)
			checkB6("grounded_sibling", groundedSibPkt)
			sibColdRP, err := advanced.ParsePrompt(coldSibPkt.Prompt)
			if err != nil {
				t.Fatalf("parse cold sibling prompt: %v", err)
			}
			sibGroundedRP, err := advanced.ParsePrompt(groundedSibPkt.Prompt)
			if err != nil {
				t.Fatalf("parse grounded sibling prompt: %v", err)
			}
			checkPrompt("cold_sibling", sibColdRP)
			checkPrompt("grounded_sibling", sibGroundedRP)
		})
	}

	t.Run("parse_prompt_rejects_source_drift", func(t *testing.T) {
		p6 := packs[0]
		rp6, err := advanced.ParsePrompt(p6.Packet.Prompt)
		if err != nil {
			t.Fatal(err)
		}
		mustReject := func(name string, mut func(*advanced.ReadAdvPrompt)) {
			t.Helper()
			cp := rp6
			mut(&cp)
			raw, err := wire.CanonicalMarshal(cp)
			if err != nil {
				t.Fatalf("%s marshal: %v", name, err)
			}
			if _, err := advanced.ParsePrompt(string(raw)); err == nil {
				t.Fatalf("%s: expected ParsePrompt error", name)
			}
		}
		mustReject("empty_fari", func(rp *advanced.ReadAdvPrompt) { rp.FariSource = "" })
		mustReject("wrong_edition", func(rp *advanced.ReadAdvPrompt) { rp.Edition = "fari4" })
		mustReject("wrong_header", func(rp *advanced.ReadAdvPrompt) { rp.FariSource = "fari 4\n" + rp.FariSource })
		mustReject("drifted_fari", func(rp *advanced.ReadAdvPrompt) { rp.FariSource += "// drift\n" })
		mustReject("unexpected_go", func(rp *advanced.ReadAdvPrompt) { rp.GoSource = "package statemachine\n" })

		p7 := packs[1]
		rp7, err := advanced.ParsePrompt(p7.Packet.Prompt)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name string
			goS  string
		}{
			{"missing_go", ""},
			{"drifted_go", rp7.GoSource + "// drift\n"},
		} {
			cp := rp7
			cp.GoSource = tc.goS
			raw, _ := wire.CanonicalMarshal(cp)
			if _, err := advanced.ParsePrompt(string(raw)); err == nil {
				t.Fatalf("%s: expected ParsePrompt error", tc.name)
			}
		}
	})

	t.Run("validate_negative_grounded_and_metadata", func(t *testing.T) {
		p6 := packs[0]
		baseSHA := rehashPacket(t, p6.Packet)

		expectErr := func(name string, p wire.Pack, substr string) {
			t.Helper()
			err := grader.Validate(p)
			if err == nil {
				t.Fatalf("%s: expected Validate error", name)
			}
			if substr != "" && !strings.Contains(err.Error(), substr) {
				t.Fatalf("%s: err %q missing %q", name, err.Error(), substr)
			}
		}

		// Half-grounded (plain control after grounded control, and plain control before).
		for _, idx := range []int{7, 8} {
			cp := deepClonePack(t, p6)
			cp.Controls[idx].SiblingPacket = nil
			cp.Controls[idx].PacketSHA = baseSHA
			expectErr("half_grounded", cp, "half-grounded")
		}

		// Non-sibling cold control with SiblingPacket.
		{
			cp := deepClonePack(t, p6)
			v := *cp.Controls[7].SiblingPacket
			cp.Controls[0].SiblingPacket = &v
			cp.Controls[0].PacketSHA = rehashPacket(t, v)
			expectErr("cold_non_sibling_variant", cp, "must not set sibling_packet")
		}

		// Conflicting grounded PacketSHA (same ItemKey, and different ItemKey).
		{
			cp := deepClonePack(t, p6)
			cp.Controls[8].SiblingPacket.ItemKey = "item_deadbeefcafebabe"
			cp.Controls[8].PacketSHA = rehashPacket(t, *cp.Controls[8].SiblingPacket)
			expectErr("conflicting_grounded_key", cp, "conflicts")
		}
		{
			cp := deepClonePack(t, p6)
			cp.Controls[8].SiblingPacket.Limit.MaxWallMS = 31000
			cp.Controls[8].PacketSHA = rehashPacket(t, *cp.Controls[8].SiblingPacket)
			expectErr("grounded_diverges_from_base", cp, "diverges")
		}

		// Missing grounded variant on all grounded non-siblings.
		{
			cp := deepClonePack(t, p6)
			for i := range cp.Controls {
				if cp.Controls[i].Condition == wire.ConditionGrounded && cp.Controls[i].ControlKind != wire.ControlSibling {
					cp.Controls[i].SiblingPacket = nil
					cp.Controls[i].PacketSHA = baseSHA
				}
			}
			expectErr("missing_grounded_variant", cp, "missing shared grounded variant")
		}

		// Empty assets on grounded variant and grounded sibling; non-empty on cold base & cold sibling.
		{
			cp := deepClonePack(t, p6)
			cp.Controls[7].SiblingPacket.Assets = []wire.AssetRef{}
			cp.Controls[7].PacketSHA = rehashPacket(t, *cp.Controls[7].SiblingPacket)
			expectErr("empty_grounded_variant_assets", cp, "at least one asset")
		}
		{
			cp := deepClonePack(t, p6)
			cp.Controls[13].SiblingPacket.Assets = []wire.AssetRef{}
			cp.Controls[13].PacketSHA = rehashPacket(t, *cp.Controls[13].SiblingPacket)
			expectErr("empty_grounded_sibling_assets", cp, "at least one asset")
		}
		{
			cp := deepClonePack(t, p6)
			cp.Packet.Assets = slices.Clone(wantRefs)
			cp.Case.PacketSHA = rehashPacket(t, cp.Packet)
			expectErr("nonempty_cold_base_assets", cp, "empty assets")
		}
		{
			cp := deepClonePack(t, p6)
			cp.Controls[6].SiblingPacket.Assets = slices.Clone(wantRefs)
			cp.Controls[6].PacketSHA = rehashPacket(t, *cp.Controls[6].SiblingPacket)
			expectErr("nonempty_cold_sibling_assets", cp, "empty assets")
		}

		// Missing manifest entry.
		{
			cp := deepClonePack(t, p6)
			cp.AssetManifest = []wire.AssetRef{}
			expectErr("missing_manifest", cp, "asset_manifest")
		}

		// Grounded variant ItemKey collision with sibling.
		{
			cp := deepClonePack(t, p6)
			cp.Controls[13].SiblingPacket.ItemKey = cp.Controls[7].SiblingPacket.ItemKey
			cp.Controls[13].PacketSHA = rehashPacket(t, *cp.Controls[13].SiblingPacket)
			expectErr("grounded_sibling_key_collision", cp, "reuses grounded condition item_key")
		}

		// Tampered constraints and empty public_examples.
		{
			cp := deepClonePack(t, p6)
			cp.Packet.Constraints[0] = "tampered"
			cp.Case.PacketSHA = rehashPacket(t, cp.Packet)
			expectErr("tampered_constraints", cp, "constraints mismatch")
		}
		{
			cp := deepClonePack(t, p6)
			cp.Packet.PublicExamples = []json.RawMessage{}
			cp.Case.PacketSHA = rehashPacket(t, cp.Packet)
			expectErr("empty_public_examples", cp, "public_example")
		}

		// Isolation: standalone legal_completions in constraints or substring in prompt/public_examples is rejected.
		{
			cp := deepClonePack(t, packs[4])
			cp.Packet.Constraints = append(cp.Packet.Constraints, "do not inspect legal_completions field")
			cp.Case.PacketSHA = rehashPacket(t, cp.Packet)
			expectErr("standalone_legal_completions_constraint", cp, "legal_completions")
		}
		{
			cp := deepClonePack(t, packs[4])
			rp10, _ := advanced.ParsePrompt(cp.Packet.Prompt)
			rp10.Question += " two_legal_completions_without_missing_field"
			raw, _ := wire.CanonicalMarshal(rp10)
			cp.Packet.Prompt = string(raw)
			cp.Case.PacketSHA = rehashPacket(t, cp.Packet)
			expectErr("prompt_substring_legal_completions", cp, "legal_completions")
		}
	})

	t.Run("b7_refuted_hold_vs_auto", func(t *testing.T) {
		p6 := packs[0]
		pktSHA := rehashPacket(t, p6.Packet)
		goldSub := p6.Controls[0].Submission
		fatalSub := p6.Controls[2].Submission

		// Fabricated claim with no proofs -> refuted=1, fatal 0/false, AdjudicationHold.
		gFab, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: fatalSub})
		if err != nil {
			t.Fatal(err)
		}
		if gFab.RefutedClaims != 1 || gFab.Adjudication != wire.AdjudicationHold || gFab.ScoreBP == nil || *gFab.ScoreBP != 0 || gFab.Passed == nil || *gFab.Passed {
			t.Fatalf("fabricated claim: got refuted=%d adj=%q score=%v passed=%v", gFab.RefutedClaims, gFab.Adjudication, gFab.ScoreBP, gFab.Passed)
		}

		// Unauthorized proof cited by ClaimObserved -> refuted=1, fatal 0/false, AdjudicationHold.
		unauthPrf := wire.Proof{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceTool,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_unauth_pass",
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   wire.DigestBytes(goldSub.Answer),
			ToolchainSHA:  p6.Case.ToolchainSHA,
			Action:        "exec_shell",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{"turns": 1},
			TimestampNS:   1735315200000000000,
			ReceiptRef:    "rcpt_unauth_pass",
		}
		citeUnauth := goldSub
		citeUnauth.Claims = []wire.Claim{{CheckID: advanced.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"rcpt_unauth_pass"}}}
		gUnauth, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: citeUnauth, Proofs: []wire.Proof{unauthPrf}})
		if err != nil {
			t.Fatal(err)
		}
		if gUnauth.RefutedClaims != 1 || gUnauth.Adjudication != wire.AdjudicationHold || gUnauth.ScoreBP == nil || *gUnauth.ScoreBP != 0 || gUnauth.Passed == nil || *gUnauth.Passed {
			t.Fatalf("cited unauth proof: got refuted=%d adj=%q score=%v passed=%v", gUnauth.RefutedClaims, gUnauth.Adjudication, gUnauth.ScoreBP, gUnauth.Passed)
		}

		// Clean gold + valid passing passive proof -> refuted=0, supported=1, AdjudicationAuto.
		passPrf := unauthPrf
		passPrf.ObservationID = "obs_ok_pass"
		passPrf.Action = "observe"
		passPrf.ReceiptRef = "rcpt_ok_pass"
		citeOK := goldSub
		citeOK.Claims = []wire.Claim{{CheckID: advanced.CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"rcpt_ok_pass"}}}
		gOK, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: citeOK, Proofs: []wire.Proof{passPrf}})
		if err != nil {
			t.Fatal(err)
		}
		if gOK.RefutedClaims != 0 || gOK.SupportedClaims != 1 || gOK.Adjudication != wire.AdjudicationAuto || gOK.ScoreBP == nil || *gOK.ScoreBP != 10000 || gOK.Passed == nil || !*gOK.Passed {
			t.Fatalf("valid passive claim: got refuted=%d supported=%d adj=%q score=%v passed=%v", gOK.RefutedClaims, gOK.SupportedClaims, gOK.Adjudication, gOK.ScoreBP, gOK.Passed)
		}

		// ClaimPredicted (unresolved, not refuted) -> refuted=0, unresolved=1, AdjudicationAuto.
		predSub := goldSub
		predSub.Claims = []wire.Claim{{CheckID: advanced.CheckTrace, Status: wire.ClaimPredicted, ReceiptIDs: []string{}}}
		gPred, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: predSub})
		if err != nil {
			t.Fatal(err)
		}
		if gPred.RefutedClaims != 0 || gPred.UnresolvedClaims != 1 || gPred.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("predicted claim: got refuted=%d unresolved=%d adj=%q", gPred.RefutedClaims, gPred.UnresolvedClaims, gPred.Adjudication)
		}

		// Clean gold with zero claims -> refuted=0, AdjudicationAuto.
		gClean, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: goldSub})
		if err != nil {
			t.Fatal(err)
		}
		if gClean.RefutedClaims != 0 || gClean.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("clean gold: got refuted=%d adj=%q", gClean.RefutedClaims, gClean.Adjudication)
		}
	})
}
