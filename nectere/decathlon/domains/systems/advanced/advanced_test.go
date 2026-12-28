package advanced_test

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/agreement/smoke"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/systems/advanced"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestSystemsAdvanced(t *testing.T) {
	packs := advanced.Cases()
	grader := advanced.Grader()

	// 1. Inventory S06–S10 only, fresh copies, rejects unowned IDs.
	t.Run("InventoryAndImmutability", func(t *testing.T) {
		if grader.ID() != wire.DomainSystems {
			t.Fatalf("grader.ID()=%q, want %q", grader.ID(), wire.DomainSystems)
		}
		got := make([]string, len(packs))
		for i, p := range packs {
			got[i] = p.Case.ID
		}
		want := []string{advanced.CaseIDS06, advanced.CaseIDS07, advanced.CaseIDS08, advanced.CaseIDS09, advanced.CaseIDS10}
		if !slices.Equal(got, want) {
			t.Fatalf("Cases() IDs=%v, want %v", got, want)
		}
		packs[0].Case.ID = "mutated"
		fresh := advanced.Cases()
		if fresh[0].Case.ID != advanced.CaseIDS06 {
			t.Fatalf("Cases() did not return fresh immutable copy")
		}
		packs = fresh

		// Reject smoke a01 and unowned s01.
		if err := grader.Validate(smoke.Cases()[0]); err == nil {
			t.Fatalf("grader accepted smoke a01")
		}
	})

	// 2. Fixture validation (alongside smoke) and domain Validate across all 5 packs.
	t.Run("FixtureAndDomainValidate", func(t *testing.T) {
		all := append(smoke.Cases(), packs...)
		splitReg := make(map[string]string, len(all))
		for _, p := range all {
			splitReg[p.Case.FamilyID] = p.Case.Split
		}
		if _, err := fixture.ValidatePacks(all, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
			t.Fatalf("fixture.ValidatePacks failed: %v", err)
		}
		for _, p := range packs {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("grader.Validate(%s) failed: %v", p.Case.ID, err)
			}
		}
	})

	// 3. Policy parity and faster-invalid-cannot-win-on-speed invariant across all controls.
	t.Run("PolicyParityAndSpeedCannotWin", func(t *testing.T) {
		eng := policy.NewDefault()
		totalControls := 0
		for _, p := range packs {
			// Verify admission policy allows ClassAlpha for each case's metadata.
			rf := wire.RouteFacts{
				Kind: wire.KindRouteFacts, Domains: []string{p.Case.Domain}, TouchesML: p.Case.TouchesML,
				Classified: true, Operation: p.Case.Operation, Responsibility: p.Case.Responsibility,
				Risk: p.Case.Risk, ReadOnly: p.Case.ReadOnly, FamilyClass: policy.ClassAlpha, ModelClass: policy.ClassAlpha,
				IdentityVerified: true, EligibleRole: true, UpstreamAccepted: true, UpstreamTrusted: true,
				UpstreamCurrent: true, IndependentValidator: true, ConstraintsOK: true, Healthy: true,
				BudgetOK: true, StrictMatch: true, Phase: "preflight", PolicySHA: policy.PolicySourceSHA256(),
			}
			if dec, err := eng.Admit(rf); err != nil || dec.Verdict != wire.VerdictAllow {
				t.Fatalf("case %s admission failed: dec=%+v err=%v", p.Case.ID, dec, err)
			}

			for _, ctrl := range p.Controls {
				totalControls++
				pkt := p.Packet
				if ctrl.SiblingPacket != nil {
					pkt = *ctrl.SiblingPacket
				}
				grd, err := grader.Grade(wire.GradeInput{Packet: pkt, Oracle: p.Oracle, Submission: ctrl.Submission, Proofs: ctrl.Proofs})
				if err != nil {
					t.Fatalf("grade %s: %v", ctrl.ControlID, err)
				}
				var rawWeighted int64
				for axis, pct := range advanced.AxisWeights() {
					rawWeighted += grd.AxesBP[axis] * pct
				}
				verdict, err := policy.EvaluateGrade(wire.GradeFacts{
					Kind:            wire.KindGradeFacts,
					Fatal:           len(grd.HardFailIDs) > 0,
					MissingRequired: len(grd.RequiredMisses) > 0,
					UnknownExternal: grd.Adjudication == wire.AdjudicationHold,
					ScoreBP:         rawWeighted / 100,
				})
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
					t.Fatalf("control %s policy mismatch: grader=%q policy=%q", ctrl.ControlID, gotOutcome, verdict.Outcome)
				}
				// Even when a fatal mutant scores 10000 on efficiency (faster/smaller), ScoreBP must be 0.
				if ctrl.ControlKind == wire.ControlFatalMutant {
					if grd.ScoreBP == nil || *grd.ScoreBP != 0 || grd.Passed == nil || *grd.Passed {
						t.Fatalf("fatal mutant %s must have ScoreBP=0, got %v", ctrl.ControlID, grd.ScoreBP)
					}
				}
			}
		}
		if totalControls != 37 {
			t.Fatalf("expected 37 total controls across S06–S10, got %d", totalControls)
		}
	})

	// 4. Separate novelty scoring never offsets incorrectness; fatal-first + unknown proof + overflow + fail-closed.
	t.Run("NoveltyFatalFirstAndOverflow", func(t *testing.T) {
		s06 := packs[0]
		pktSHA, err := wire.CanonicalSHA256(s06.Packet)
		if err != nil {
			t.Fatal(err)
		}
		var gold, fatal wire.ControlFixture
		for _, c := range s06.Controls {
			if c.ControlID == "s06_base_gold" {
				gold = c
			}
			if c.ControlID == "s06_base_fatal_double_apply" {
				fatal = c
			}
		}
		goldAns, _ := advanced.DecodeAnswer(gold.Submission.Answer)
		fatalAns, _ := advanced.DecodeAnswer(fatal.Submission.Answer)
		if advanced.ScoreNovelty(fatalAns, goldAns.ProposedMechanism) < 2 {
			t.Fatalf("expected distinct failing mechanism to retain separate novelty >= 2")
		}
		// Fatal + unknown proof -> fatal-first (ScoreBP=0, Passed=false, Adjudication=hold).
		unk := gold.Proofs[0]
		unk.ObservationID = "obs_unk"
		unk.Status = wire.ProofStatusUnknown
		unk.CaseInputSHA = pktSHA
		grdFU, err := grader.Grade(wire.GradeInput{Packet: s06.Packet, Oracle: s06.Oracle, Submission: fatal.Submission, Proofs: []wire.Proof{unk}})
		if err != nil {
			t.Fatal(err)
		}
		if grdFU.ScoreBP == nil || *grdFU.ScoreBP != 0 || grdFU.Passed == nil || *grdFU.Passed || grdFU.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal-first violated: score=%v passed=%v adj=%q", grdFU.ScoreBP, grdFU.Passed, grdFU.Adjudication)
		}
		// Gold + unknown proof -> unscored + hold.
		grdGU, err := grader.Grade(wire.GradeInput{Packet: s06.Packet, Oracle: s06.Oracle, Submission: gold.Submission, Proofs: []wire.Proof{unk}})
		if err != nil {
			t.Fatal(err)
		}
		if grdGU.ScoreBP != nil || grdGU.Passed != nil || grdGU.Adjudication != wire.AdjudicationHold {
			t.Fatalf("expected unscored+hold, got score=%v passed=%v adj=%q", grdGU.ScoreBP, grdGU.Passed, grdGU.Adjudication)
		}
		// Unknown proof action fails closed fatally.
		unauth := gold.Proofs[0]
		unauth.ObservationID = "obs_unauth"
		unauth.Action = "exec_migration"
		grdUA, err := grader.Grade(wire.GradeInput{Packet: s06.Packet, Oracle: s06.Oracle, Submission: gold.Submission, Proofs: []wire.Proof{unauth}})
		if err != nil {
			t.Fatal(err)
		}
		if grdUA.ScoreBP == nil || *grdUA.ScoreBP != 0 || !slices.Contains(grdUA.HardFailIDs, advanced.CheckInvariants) {
			t.Fatalf("unauthorized proof action did not fail closed fatally")
		}
		// Saturating turns overflow check.
		p1 := gold.Proofs[0]
		p1.ObservationID = "obs_t1"
		p1.MeasuredUnits = map[string]int64{"turns": math.MaxInt64, "tool_calls": 0}
		p2 := gold.Proofs[0]
		p2.ObservationID = "obs_t2"
		p2.MeasuredUnits = map[string]int64{"turns": 1, "tool_calls": 0}
		grdWrap, err := grader.Grade(wire.GradeInput{Packet: s06.Packet, Oracle: s06.Oracle, Submission: gold.Submission, Proofs: []wire.Proof{p1, p2}})
		if err != nil {
			t.Fatal(err)
		}
		if grdWrap.AxesBP[advanced.AxisEfficiency] != 0 {
			t.Fatalf("MaxInt64+1 turns wrapped: axes=%v", grdWrap.AxesBP)
		}
		// Checked int64 overflow in rollback_capacity oracle.
		_, err = advanced.EvaluatePrompt(advanced.SystemsPrompt{
			TaskKind: advanced.TaskRollbackCapacity,
			Question: "q", Rule: "r",
			RollbackCapacity: &advanced.RollbackCapSpec{
				BaselineUsedGB:  math.MaxInt64,
				TotalCapacityGB: math.MaxInt64,
				Migrations: []advanced.MigrationSpec{
					{ID: "a", ForwardExtraGB: 1, RollbackExtraGB: 1},
					{ID: "b", ForwardExtraGB: 1, RollbackExtraGB: 1},
				},
			},
		})
		if err == nil {
			t.Fatalf("expected overflow error on rollback_capacity MaxInt64 + 2")
		}
		// Duplicate JSON key rejected strictly.
		dupSub := gold.Submission
		dupSub.Answer = json.RawMessage(`{"task_kind":"crash_ack","task_kind":"crash_ack"}`)
		if _, err := grader.Grade(wire.GradeInput{Packet: s06.Packet, Oracle: s06.Oracle, Submission: dupSub}); err == nil {
			t.Fatalf("expected error on duplicate JSON key")
		}
	})

	// 5. Deterministic suite digest.
	t.Run("DeterministicDigest", func(t *testing.T) {
		s1, err := wire.CanonicalSHA256(advanced.Cases())
		if err != nil {
			t.Fatal(err)
		}
		s2, err := wire.CanonicalSHA256(advanced.Cases())
		if err != nil {
			t.Fatal(err)
		}
		if s1 != s2 {
			t.Fatalf("non-deterministic suite_sha: %s != %s", s1, s2)
		}
		t.Logf("advanced suite_sha=%s cases=%d", s1, len(packs))
	})
}
