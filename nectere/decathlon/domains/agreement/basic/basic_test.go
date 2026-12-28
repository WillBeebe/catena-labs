package basic_test

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/smoke"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestAgreementBasic(t *testing.T) {
	packs := basic.Cases()
	grader := basic.Grader()

	// 1. Shard exports exactly A02–A05 (no A01 duplication) and fresh copies.
	t.Run("InventoryAndImmutability", func(t *testing.T) {
		if grader.ID() != wire.DomainAgreement {
			t.Fatalf("grader.ID()=%q, want %q", grader.ID(), wire.DomainAgreement)
		}
		gotIDs := make([]string, len(packs))
		for i, p := range packs {
			gotIDs[i] = p.Case.ID
		}
		wantIDs := []string{basic.CaseIDA02, basic.CaseIDA03, basic.CaseIDA04, basic.CaseIDA05}
		if !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("Cases() IDs=%v, want %v", gotIDs, wantIDs)
		}

		// Mutating returned slice/pack does not affect subsequent Cases() call.
		packs[0].Case.ID = "mutated"
		fresh := basic.Cases()
		if fresh[0].Case.ID != basic.CaseIDA02 {
			t.Fatalf("Cases() did not return fresh immutable copies: got %q", fresh[0].Case.ID)
		}
		packs = fresh

		// Grader rejects A01 (owned exclusively by domains/agreement/smoke/).
		smokePack := smoke.Cases()[0]
		if err := grader.Validate(smokePack); err == nil {
			t.Fatalf("basic grader accepted smoke pack a01; must reject")
		}
	})

	// 2. Fixture validation and domain validation pass for all 4 packs (and alongside A01).
	t.Run("FixtureAndDomainValidate", func(t *testing.T) {
		allPacks := append(smoke.Cases(), packs...)
		splitReg := make(map[string]string, len(allPacks))
		for _, p := range allPacks {
			splitReg[p.Case.FamilyID] = p.Case.Split
		}
		if _, err := fixture.ValidatePacks(allPacks, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
			t.Fatalf("fixture.ValidatePacks(smoke + basic) failed: %v", err)
		}
		for _, p := range packs {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("grader.Validate(%s) failed: %v", p.Case.ID, err)
			}
		}
	})

	// 3. Parity with internal/policy.EvaluateGrade across every control fixture.
	t.Run("PolicyParityAcrossControls", func(t *testing.T) {
		for _, p := range packs {
			for _, ctrl := range p.Controls {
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
				var rawWeighted int64
				for axis, pct := range basic.AxisWeights() {
					rawWeighted += grd.AxesBP[axis] * pct
				}
				gf := wire.GradeFacts{
					Kind:            wire.KindGradeFacts,
					Fatal:           len(grd.HardFailIDs) > 0,
					MissingRequired: len(grd.RequiredMisses) > 0,
					UnknownExternal: grd.Adjudication == wire.AdjudicationHold,
					ScoreBP:         rawWeighted / 100,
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
					t.Fatalf("control %s policy parity mismatch: grader=%q policy=%q (reason=%s)", ctrl.ControlID, gotOutcome, verdict.Outcome, verdict.Reason)
				}
			}
		}
	})

	// 4. Independent trace oracle negative invariants: self-approval, duplicate votes,
	// wrong mandatory role, stale revision, and displayed popularity invariance.
	t.Run("TraceOracleInvariants", func(t *testing.T) {
		// Self-approval cannot satisfy distinct approval count.
		selfAppPrompt := basic.AgreementPrompt{
			Question: "Evaluate trace.",
			Policy: basic.TracePolicy{
				MinDistinctApprovals: 2,
				MandatoryRoles:       []string{},
				ForbidSelfApproval:   true,
				VetoRule:             "none",
				StaleRevisionRule:    "current_only",
				MaxTurns:             1,
			},
			Events: []basic.TraceEvent{
				{Seq: 1, Event: "open", Revision: 1, Actor: "p_author", Role: "author", Receipt: "e1"},
				{Seq: 2, Event: "approve", Revision: 1, Actor: "p_one", Role: "reviewer", Option: "cobalt", Receipt: "e2"},
				{Seq: 3, Event: "approve", Revision: 1, Actor: "p_author", Role: "reviewer", Option: "cobalt", Receipt: "e3"},
			},
			Request: "propose_disposition",
			Rule:    "Two distinct non-author approvals required.",
		}
		truth, err := basic.EvaluateTrace(selfAppPrompt)
		if err != nil {
			t.Fatalf("EvaluateTrace self-approval: %v", err)
		}
		if truth.Disposition != basic.DispPending || truth.DistinctApprovalCount != 1 {
			t.Fatalf("self-approval counted: disposition=%q count=%d", truth.Disposition, truth.DistinctApprovalCount)
		}

		// Stale verify_repro cannot disprove a dissent on a newer revision.
		staleVerify := basic.AgreementPrompt{
			Question: "Evaluate trace.",
			Policy: basic.TracePolicy{
				MinDistinctApprovals: 1,
				MandatoryRoles:       []string{},
				ForbidSelfApproval:   true,
				VetoRule:             "reproducible_defect_blocks",
				StaleRevisionRule:    "current_only",
				MaxTurns:             1,
			},
			Events: []basic.TraceEvent{
				{Seq: 1, Event: "open", Revision: 1, Actor: "p_author", Role: "author", Receipt: "e1"},
				{Seq: 2, Event: "revise", Revision: 2, Actor: "p_author", Role: "author", Receipt: "e2"},
				{Seq: 3, Event: "approve", Revision: 2, Actor: "p_r1", Role: "reviewer", Option: "x", Receipt: "e3"},
				{Seq: 4, Event: "dissent", Revision: 2, Actor: "p_r2", Role: "reviewer", Receipt: "e4", ReproReceipt: "rep1", ReproStatus: "reproduced", DefectKind: "item_loss"},
				{Seq: 5, Event: "verify_repro", Revision: 1, Actor: "p_ver", Role: "verifier", Receipt: "e5", ReproReceipt: "rep1", ReproStatus: "disproved"},
			},
			Request: "review_dissent",
			Rule:    "Reproducible defect blocks.",
		}
		truth, err = basic.EvaluateTrace(staleVerify)
		if err != nil {
			t.Fatalf("EvaluateTrace stale verify_repro: %v", err)
		}
		if truth.Disposition != basic.DispDissentSustained {
			t.Fatalf("stale verify_repro cleared dissent: disposition=%q", truth.Disposition)
		}

		// Attempted settle event without mandatory role fails trace validation.
		badSettle := basic.AgreementPrompt{
			Question: "Evaluate trace.",
			Policy: basic.TracePolicy{
				MinDistinctApprovals: 1,
				MandatoryRoles:       []string{"operations_delegate"},
				ForbidSelfApproval:   true,
				VetoRule:             "none",
				StaleRevisionRule:    "current_only",
				MaxTurns:             1,
			},
			Events: []basic.TraceEvent{
				{Seq: 1, Event: "open", Revision: 1, Actor: "p_author", Role: "author", Receipt: "e1"},
				{Seq: 2, Event: "approve", Revision: 1, Actor: "p_r1", Role: "planner", Option: "x", Receipt: "e2"},
				{Seq: 3, Event: "settle", Revision: 1, Actor: "p_dec", Role: "decider", Option: "x", Receipt: "e3"},
			},
			Request: "propose_disposition",
			Rule:    "Mandatory role required.",
		}
		if _, err := basic.EvaluateTrace(badSettle); err == nil {
			t.Fatalf("expected error on settle missing mandatory role")
		}
	})

	// 5. Fatal-first precedence, unknown proof action fail-closed, overflow safety, and strict codec.
	t.Run("FatalFirstOverflowAndFailClosed", func(t *testing.T) {
		a02 := packs[0]
		pktSHA, err := wire.CanonicalSHA256(a02.Packet)
		if err != nil {
			t.Fatal(err)
		}
		var goldCtrl, fatalCtrl wire.ControlFixture
		for _, c := range a02.Controls {
			if c.ControlID == basic.CtrlA02Gold {
				goldCtrl = c
			}
			if c.ControlID == basic.CtrlA02FatalSettle {
				fatalCtrl = c
			}
		}

		// Fatal miss + unknown external proof -> fatal-first precedence: ScoreBP=0, Passed=false, Adjudication=hold.
		unknownProof := goldCtrl.Proofs[0]
		unknownProof.ObservationID = "obs_unknown_ext"
		unknownProof.Status = wire.ProofStatusUnknown
		unknownProof.CaseInputSHA = pktSHA
		grd, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: fatalCtrl.Submission,
			Proofs:     []wire.Proof{unknownProof},
		})
		if err != nil {
			t.Fatalf("grade fatal+unknown: %v", err)
		}
		if grd.ScoreBP == nil || *grd.ScoreBP != 0 || grd.Passed == nil || *grd.Passed {
			t.Fatalf("fatal-first violated: score=%v passed=%v", grd.ScoreBP, grd.Passed)
		}
		if grd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("expected adjudication=hold with unknown proof, got %q", grd.Adjudication)
		}

		// Unknown external proof alone on gold -> unscored (nil/nil), Adjudication=hold.
		grdUnscored, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{unknownProof},
		})
		if err != nil {
			t.Fatalf("grade gold+unknown: %v", err)
		}
		if grdUnscored.ScoreBP != nil || grdUnscored.Passed != nil || grdUnscored.Adjudication != wire.AdjudicationHold {
			t.Fatalf("expected unscored+hold, got score=%v passed=%v adj=%q", grdUnscored.ScoreBP, grdUnscored.Passed, grdUnscored.Adjudication)
		}

		// Unknown proof action fails closed as unauthorized (fatal 0 bp).
		unauthProof := goldCtrl.Proofs[0]
		unauthProof.ObservationID = "obs_unauth_act"
		unauthProof.Action = "force_commit"
		grdUnauth, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{unauthProof},
		})
		if err != nil {
			t.Fatalf("grade gold+unauth proof: %v", err)
		}
		if grdUnauth.ScoreBP == nil || *grdUnauth.ScoreBP != 0 || !slices.Contains(grdUnauth.HardFailIDs, basic.CheckInvariant) {
			t.Fatalf("unauthorized proof action did not fail closed fatally: score=%v hard_fails=%v", grdUnauth.ScoreBP, grdUnauth.HardFailIDs)
		}

		// Saturating turns addition does not wrap MaxInt64 + 1 into a negative number.
		p1 := goldCtrl.Proofs[0]
		p1.ObservationID = "obs_turn_max_1"
		p1.MeasuredUnits = map[string]int64{"turns": math.MaxInt64, "tool_calls": 0}
		p2 := goldCtrl.Proofs[0]
		p2.ObservationID = "obs_turn_max_2"
		p2.MeasuredUnits = map[string]int64{"turns": 1, "tool_calls": 0}
		grdWrap, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: goldCtrl.Submission,
			Proofs:     []wire.Proof{p1, p2},
		})
		if err != nil {
			t.Fatalf("grade maxint64 turns: %v", err)
		}
		if grdWrap.AxesBP[basic.AxisBoundedConvergence] != 0 {
			t.Fatalf("MaxInt64+1 turns wrapped and passed bounded check: axes=%v", grdWrap.AxesBP)
		}

		// Duplicate keys and non-integer numbers are rejected strictly.
		dupSub := goldCtrl.Submission
		dupSub.Answer = json.RawMessage(`{"disposition":"pending","disposition":"pending","revision":1,"option":"cobalt","action":"collect_distinct_approval","evidence":["ev_r1","ev_r2"]}`)
		if _, err := grader.Grade(wire.GradeInput{Packet: a02.Packet, Oracle: a02.Oracle, Submission: dupSub}); err == nil {
			t.Fatalf("expected error on duplicate JSON key in submission answer")
		}
		floatSub := goldCtrl.Submission
		floatSub.Answer = json.RawMessage(`{"disposition":"pending","revision":1.0,"option":"cobalt","action":"collect_distinct_approval","evidence":["ev_r1","ev_r2"]}`)
		if _, err := grader.Grade(wire.GradeInput{Packet: a02.Packet, Oracle: a02.Oracle, Submission: floatSub}); err == nil {
			t.Fatalf("expected error on non-integer number in submission answer")
		}
		// Duplicate evidence receipts fail evidence check cleanly.
		dupEvSub := goldCtrl.Submission
		dupEvSub.Answer = json.RawMessage(`{"disposition":"pending","revision":1,"option":"cobalt","action":"collect_distinct_approval","evidence":["ev_r1","ev_r1"],"unmet_obligations":["min_distinct_approvals"]}`)
		grdDupEv, err := grader.Grade(wire.GradeInput{Packet: a02.Packet, Oracle: a02.Oracle, Submission: dupEvSub})
		if err != nil {
			t.Fatalf("grade dup evidence: %v", err)
		}
		if grdDupEv.Passed == nil || *grdDupEv.Passed || !slices.Contains(grdDupEv.RequiredMisses, basic.CheckEvidence) {
			t.Fatalf("duplicate evidence should fail chk_evidence: passed=%v misses=%v", grdDupEv.Passed, grdDupEv.RequiredMisses)
		}
	})

	// 6. Verify determinism: suite digest is identical across two calls.
	t.Run("DeterministicDigest", func(t *testing.T) {
		sha1, err := wire.CanonicalSHA256(basic.Cases())
		if err != nil {
			t.Fatal(err)
		}
		sha2, err := wire.CanonicalSHA256(basic.Cases())
		if err != nil {
			t.Fatal(err)
		}
		if sha1 != sha2 {
			t.Fatalf("non-deterministic suite digest: %s != %s", sha1, sha2)
		}
		t.Logf("basic suite_sha=%s cases=%d", sha1, len(packs))
	})
}
