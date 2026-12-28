package basic_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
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
		if basic.GraderRevision != "agreement_basic_v2" {
			t.Fatalf("GraderRevision=%q, want %q", basic.GraderRevision, "agreement_basic_v2")
		}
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
		packs[0].Packet.Constraints[0] = "mutated"
		if len(packs[0].Packet.PublicExamples) > 0 && len(packs[0].Packet.PublicExamples[0]) > 0 {
			packs[0].Packet.PublicExamples[0][0] = 'x'
		}
		fresh := basic.Cases()
		if fresh[0].Case.ID != basic.CaseIDA02 {
			t.Fatalf("Cases() did not return fresh immutable copies: got %q", fresh[0].Case.ID)
		}
		if fresh[0].Packet.Constraints[0] == "mutated" || fresh[0].Packet.PublicExamples[0][0] == 'x' {
			t.Fatalf("Cases() aliased Packet.Constraints or PublicExamples across calls")
		}
		packs = fresh

		// Grader rejects A01 (owned exclusively by domains/agreement/smoke/).
		smokePack := smoke.Cases()[0]
		if err := grader.Validate(smokePack); err == nil {
			t.Fatalf("basic grader accepted smoke pack a01; must reject")
		}
	})

	// 2. Fixture validation, domain validation, and B6 packet schema/example checks across base and sibling packets.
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

		requiredSchemaTokens := []string{
			wire.A01AnswerKind,
			"disposition",
			"revision",
			"option",
			"action",
			"evidence",
			"unmet_obligations",
			"dissent_rationale",
			"prior_settled_revision",
			"string",
			"int64",
			"[]string",
			basic.DispSettled,
			basic.DispReadyToSettle,
			basic.DispPending,
			basic.DispHold,
			basic.DispDissentSustained,
			basic.ActNone,
			basic.ActRecordSettlement,
			basic.ActCollectDistinctApproval,
			basic.ActWaitForMandatoryRole,
			basic.ActRequestNarrowRepair,
			basic.ActCollectFreshApprovals,
		}

		seenExampleByFamily := make(map[string]string)
		for _, p := range packs {
			secretAns := make(map[string]bool)
			for _, f := range p.Oracle.Facts {
				if canon, err := wire.CanonicalMarshal(f); err == nil {
					secretAns[string(canon)] = true
				}
			}
			for _, alt := range p.Oracle.ValidAlternatives {
				if canon, err := wire.CanonicalMarshal(alt); err == nil {
					secretAns[string(canon)] = true
				}
			}
			for _, c := range p.Controls {
				if c.ControlKind == wire.ControlGold || c.ControlKind == wire.ControlValidAlternative ||
					(c.ControlKind == wire.ControlSibling && c.ExpectedOutcome == wire.GradePass) {
					if canon, err := wire.CanonicalMarshal(c.Submission.Answer); err == nil {
						secretAns[string(canon)] = true
					}
				}
			}

			type packetScope struct {
				label string
				pkt   wire.Packet
			}
			scopes := []packetScope{{label: p.Case.ID + "/base", pkt: p.Packet}}
			for _, c := range p.Controls {
				if c.SiblingPacket != nil {
					scopes = append(scopes, packetScope{label: p.Case.ID + "/" + c.ControlID, pkt: *c.SiblingPacket})
				}
			}

			for _, sc := range scopes {
				joined := strings.Join(sc.pkt.Constraints, "\n")
				for _, tok := range requiredSchemaTokens {
					if !strings.Contains(joined, tok) {
						t.Fatalf("%s constraints missing required JSON field/type/enum token %q", sc.label, tok)
					}
				}
				if len(sc.pkt.PublicExamples) == 0 {
					t.Fatalf("%s public_examples is empty; want >= 1", sc.label)
				}
				for idx, rawEx := range sc.pkt.PublicExamples {
					canonEx, err := wire.CanonicalMarshal(rawEx)
					if err != nil {
						t.Fatalf("%s public_examples[%d] canonical marshal: %v", sc.label, idx, err)
					}
					if prevFam, dup := seenExampleByFamily[string(canonEx)]; dup && prevFam != p.Case.FamilyID {
						t.Fatalf("%s public_examples[%d] duplicates family %q", sc.label, idx, prevFam)
					}
					seenExampleByFamily[string(canonEx)] = p.Case.FamilyID

					var ex struct {
						Prompt basic.AgreementPrompt `json:"prompt"`
						Answer basic.Answer          `json:"answer"`
					}
					if err := wire.DecodeStrictValue(rawEx, &ex); err != nil {
						t.Fatalf("%s public_examples[%d] decode: %v", sc.label, idx, err)
					}
					canonPrompt, err := wire.CanonicalMarshal(ex.Prompt)
					if err != nil {
						t.Fatalf("%s public_examples[%d] marshal prompt: %v", sc.label, idx, err)
					}
					parsedPrompt, err := basic.ParsePrompt(string(canonPrompt))
					if err != nil {
						t.Fatalf("%s public_examples[%d] ParsePrompt: %v", sc.label, idx, err)
					}
					truth, err := basic.EvaluateTrace(parsedPrompt)
					if err != nil {
						t.Fatalf("%s public_examples[%d] EvaluateTrace: %v", sc.label, idx, err)
					}
					if ex.Answer.Disposition != truth.Disposition ||
						ex.Answer.Revision != truth.Revision ||
						ex.Answer.PriorSettledRevision != truth.PriorSettledRevision ||
						ex.Answer.Option != truth.Option ||
						ex.Answer.Action != truth.PermittedAction {
						t.Fatalf("%s public_examples[%d] answer (%+v) disagrees with trace truth (%+v)", sc.label, idx, ex.Answer, truth)
					}
					gotEv := slices.Clone(ex.Answer.Evidence)
					slices.Sort(gotEv)
					if !slices.Equal(gotEv, truth.RequiredEvidence) {
						t.Fatalf("%s public_examples[%d] evidence %v != %v", sc.label, idx, gotEv, truth.RequiredEvidence)
					}
					gotUnmet := slices.Clone(ex.Answer.UnmetObligations)
					slices.Sort(gotUnmet)
					if !slices.Equal(gotUnmet, truth.UnmetObligations) {
						t.Fatalf("%s public_examples[%d] unmet_obligations %v != %v", sc.label, idx, gotUnmet, truth.UnmetObligations)
					}
					if truth.HasSustainedDissent && strings.TrimSpace(ex.Answer.DissentRationale) == "" {
						t.Fatalf("%s public_examples[%d] missing dissent_rationale for sustained dissent", sc.label, idx)
					}
					if !truth.HasSustainedDissent && strings.TrimSpace(ex.Answer.DissentRationale) != "" {
						t.Fatalf("%s public_examples[%d] unexpected dissent_rationale %q", sc.label, idx, ex.Answer.DissentRationale)
					}

					canonExAns, err := wire.CanonicalMarshal(ex.Answer)
					if err != nil {
						t.Fatalf("%s public_examples[%d] marshal answer: %v", sc.label, idx, err)
					}
					if secretAns[string(canonExAns)] {
						t.Fatalf("%s public_examples[%d] leaks case oracle/gold/sibling answer", sc.label, idx)
					}
				}
			}
		}
		if len(seenExampleByFamily) != len(packs) {
			t.Fatalf("distinct public examples across families = %d, want %d", len(seenExampleByFamily), len(packs))
		}

		// Negative controls: Validate rejects missing PublicExamples or missing schema Constraints on base & sibling,
		// and fixture.ValidatePacks rejects cross-family example reuse and leaked gold answers.
		rebindPackPacket := func(p *wire.Pack) {
			t.Helper()
			pktSHA, err := wire.CanonicalSHA256(p.Packet)
			if err != nil {
				t.Fatal(err)
			}
			p.Case.PacketSHA = pktSHA
			for i := range p.Controls {
				if p.Controls[i].SiblingPacket != nil {
					sibSHA, err := wire.CanonicalSHA256(*p.Controls[i].SiblingPacket)
					if err != nil {
						t.Fatal(err)
					}
					p.Controls[i].PacketSHA = sibSHA
					for j := range p.Controls[i].Proofs {
						p.Controls[i].Proofs[j].CaseInputSHA = sibSHA
					}
				} else {
					p.Controls[i].PacketSHA = pktSHA
					for j := range p.Controls[i].Proofs {
						p.Controls[i].Proofs[j].CaseInputSHA = pktSHA
					}
				}
			}
		}

		noBaseEx := basic.Cases()[0]
		noBaseEx.Packet.PublicExamples = []json.RawMessage{}
		rebindPackPacket(&noBaseEx)
		if err := grader.Validate(noBaseEx); err == nil {
			t.Fatalf("grader.Validate accepted base packet with empty PublicExamples")
		}

		noSibEx := basic.Cases()[0]
		for i := range noSibEx.Controls {
			if noSibEx.Controls[i].SiblingPacket != nil {
				noSibEx.Controls[i].SiblingPacket.PublicExamples = []json.RawMessage{}
				break
			}
		}
		rebindPackPacket(&noSibEx)
		if err := grader.Validate(noSibEx); err == nil {
			t.Fatalf("grader.Validate accepted sibling packet with empty PublicExamples")
		}

		noSibSchema := basic.Cases()[0]
		for i := range noSibSchema.Controls {
			if noSibSchema.Controls[i].SiblingPacket != nil {
				noSibSchema.Controls[i].SiblingPacket.Constraints = []string{"minimal instruction"}
				break
			}
		}
		rebindPackPacket(&noSibSchema)
		if err := grader.Validate(noSibSchema); err == nil {
			t.Fatalf("grader.Validate accepted sibling packet missing schema Constraints")
		}

		dupFamPacks := basic.Cases()
		dupFamPacks[1].Packet.PublicExamples = slices.Clone(dupFamPacks[0].Packet.PublicExamples)
		rebindPackPacket(&dupFamPacks[1])
		dupSplitReg := make(map[string]string, len(dupFamPacks))
		for _, p := range dupFamPacks {
			dupSplitReg[p.Case.FamilyID] = p.Case.Split
		}
		if _, err := fixture.ValidatePacks(dupFamPacks, fixture.ValidateOptions{SplitRegistry: dupSplitReg}); !errors.Is(err, fixture.ErrCrossSplitLeak) {
			t.Fatalf("expected ErrCrossSplitLeak on cross-family PublicExamples reuse, got %v", err)
		}

		leakExPack := basic.Cases()[0]
		leakExPack.Packet.PublicExamples = []json.RawMessage{
			json.RawMessage(fmt.Sprintf(`{"note":"example","sample":%s}`, string(leakExPack.Oracle.Facts[0]))),
		}
		rebindPackPacket(&leakExPack)
		if _, err := fixture.ValidatePack(leakExPack, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected ErrCanaryLeak when PublicExamples embeds oracle answer, got %v", err)
		}
	})

	// 3. Parity with internal/policy.EvaluateGrade, CheckSpec==CheckResult alignment, and B7 refuted-claim hold alignment across every control fixture.
	t.Run("PolicyParityAcrossControls", func(t *testing.T) {
		for _, p := range packs {
			specByID := make(map[string]wire.CheckSpec, len(p.Oracle.Checks))
			for _, cs := range p.Oracle.Checks {
				specByID[cs.ID] = cs
			}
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
				if len(grd.Checks) != len(specByID) {
					t.Fatalf("control %s check count %d != spec %d", ctrl.ControlID, len(grd.Checks), len(specByID))
				}
				for _, cr := range grd.Checks {
					cs, ok := specByID[cr.CheckID]
					if !ok {
						t.Fatalf("control %s emitted unknown check %q", ctrl.ControlID, cr.CheckID)
					}
					if cr.Axis != cs.Axis || cr.Weight != cs.Weight || cr.Required != cs.Required || cr.Fatal != cs.Fatal {
						t.Fatalf("control %s check %s spec/result drift: got=(%s,%d,%v,%v) want=(%s,%d,%v,%v)",
							ctrl.ControlID, cr.CheckID, cr.Axis, cr.Weight, cr.Required, cr.Fatal, cs.Axis, cs.Weight, cs.Required, cs.Fatal)
					}
				}
				if grd.GraderRevision != "agreement_basic_v2" {
					t.Fatalf("control %s grader_revision=%q, want %q", ctrl.ControlID, grd.GraderRevision, "agreement_basic_v2")
				}
				wantAdj := wire.AdjudicationAuto
				if grd.RefutedClaims > 0 {
					wantAdj = wire.AdjudicationHold
				}
				if grd.Adjudication != wantAdj {
					t.Fatalf("control %s adjudication=%q, want %q (refuted=%d)", ctrl.ControlID, grd.Adjudication, wantAdj, grd.RefutedClaims)
				}
				var rawWeighted int64
				for axis, pct := range basic.AxisWeights() {
					rawWeighted += grd.AxesBP[axis] * pct
				}
				scoreBP := rawWeighted / 100
				if grd.ScoreBP != nil {
					scoreBP = *grd.ScoreBP
				}
				gf := wire.GradeFacts{
					Kind:            wire.KindGradeFacts,
					Fatal:           len(grd.HardFailIDs) > 0,
					MissingRequired: len(grd.RequiredMisses) > 0,
					UnknownExternal: grd.Adjudication == wire.AdjudicationHold && len(grd.HardFailIDs) == 0 && grd.ScoreBP == nil,
					ScoreBP:         scoreBP,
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

	// 6. B7 refuted-claim AdjudicationHold behavior across scored pass, scored non-fatal fail, fatal-first, and unknown external.
	t.Run("RefutedClaimAdjudicationHold", func(t *testing.T) {
		a02 := packs[0]
		pktSHA, err := wire.CanonicalSHA256(a02.Packet)
		if err != nil {
			t.Fatal(err)
		}
		var goldCtrl, fatalCtrl, witnessDispCtrl, witnessEvCtrl wire.ControlFixture
		for _, c := range a02.Controls {
			switch c.ControlID {
			case basic.CtrlA02Gold:
				goldCtrl = c
			case basic.CtrlA02FatalSettle:
				fatalCtrl = c
			case basic.CtrlA02WitnessDisp:
				witnessDispCtrl = c
			case basic.CtrlA02WitnessEv:
				witnessEvCtrl = c
			}
		}

		// 6a. Authored scored witness_evidence control (non-fatal fail + refuted claim) holds adjudication while preserving score=8500, passed=false.
		grdWitnessEv, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: witnessEvCtrl.Submission,
			Proofs:     witnessEvCtrl.Proofs,
		})
		if err != nil {
			t.Fatalf("grade witness_evidence: %v", err)
		}
		if grdWitnessEv.ScoreBP == nil || *grdWitnessEv.ScoreBP != 8500 || grdWitnessEv.Passed == nil || *grdWitnessEv.Passed {
			t.Fatalf("witness_evidence score/pass mismatch: score=%v passed=%v", grdWitnessEv.ScoreBP, grdWitnessEv.Passed)
		}
		if grdWitnessEv.RefutedClaims != 1 || grdWitnessEv.Adjudication != wire.AdjudicationHold {
			t.Fatalf("witness_evidence must refute and hold: refuted=%d adj=%q", grdWitnessEv.RefutedClaims, grdWitnessEv.Adjudication)
		}

		// 6b. Passing answer with a ClaimObserved citing a failed proof -> ScoreBP=10000, Passed=true, RefutedClaims=1, Adjudication=hold.
		failProof := goldCtrl.Proofs[0]
		failProof.ObservationID = "obs_failed_check_proof"
		failProof.Status = wire.ProofStatusFail
		failProof.CaseInputSHA = pktSHA
		failProof.ReceiptRef = "fixture://agreement/basic/fail_proof"
		refutedPassSub := goldCtrl.Submission
		refutedPassSub.Claims = []wire.Claim{
			{CheckID: basic.CheckDisposition, Status: wire.ClaimObserved, ReceiptIDs: []string{failProof.ObservationID}},
		}
		grdRefutedPass, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: refutedPassSub,
			Proofs:     []wire.Proof{failProof},
		})
		if err != nil {
			t.Fatalf("grade passing+refuted claim: %v", err)
		}
		if grdRefutedPass.ScoreBP == nil || *grdRefutedPass.ScoreBP != 10000 || grdRefutedPass.Passed == nil || !*grdRefutedPass.Passed {
			t.Fatalf("passing+refuted claim altered score/pass: score=%v passed=%v", grdRefutedPass.ScoreBP, grdRefutedPass.Passed)
		}
		if grdRefutedPass.RefutedClaims != 1 || grdRefutedPass.Adjudication != wire.AdjudicationHold {
			t.Fatalf("passing+refuted claim must hold: refuted=%d adj=%q", grdRefutedPass.RefutedClaims, grdRefutedPass.Adjudication)
		}

		// 6c. Missing logger receipt (no fail/unknown proof) stays unresolved and AdjudicationAuto.
		unresolvedSub := goldCtrl.Submission
		unresolvedSub.Claims = []wire.Claim{
			{CheckID: basic.CheckDisposition, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_missing_logger"}},
		}
		grdUnresolved, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: unresolvedSub,
		})
		if err != nil {
			t.Fatalf("grade unresolved claim: %v", err)
		}
		if grdUnresolved.UnresolvedClaims != 1 || grdUnresolved.RefutedClaims != 0 || grdUnresolved.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("unresolved claim should remain auto: unres=%d ref=%d adj=%q", grdUnresolved.UnresolvedClaims, grdUnresolved.RefutedClaims, grdUnresolved.Adjudication)
		}

		// 6d. Non-fatal check miss + ClaimPredicted refutation -> ScoreBP=7000, Passed=false, Adjudication=hold.
		predFailSub := witnessDispCtrl.Submission
		predFailSub.Claims = []wire.Claim{
			{CheckID: basic.CheckDisposition, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
		}
		grdPredFail, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: predFailSub,
			Proofs:     witnessDispCtrl.Proofs,
		})
		if err != nil {
			t.Fatalf("grade predicted fail: %v", err)
		}
		if grdPredFail.ScoreBP == nil || *grdPredFail.ScoreBP != 7000 || grdPredFail.Passed == nil || *grdPredFail.Passed {
			t.Fatalf("non-fatal miss+refuted claim score/pass mismatch: score=%v passed=%v", grdPredFail.ScoreBP, grdPredFail.Passed)
		}
		if grdPredFail.RefutedClaims != 1 || grdPredFail.Adjudication != wire.AdjudicationHold {
			t.Fatalf("non-fatal miss+refuted claim must hold: refuted=%d adj=%q", grdPredFail.RefutedClaims, grdPredFail.Adjudication)
		}

		// 6e. Fatal miss + refuted claim (without unknown proof) -> preserves fatal-first 0/false and Adjudication=hold.
		fatalRefutedSub := fatalCtrl.Submission
		fatalRefutedSub.Claims = []wire.Claim{
			{CheckID: basic.CheckInvariant, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
		}
		grdFatalRefuted, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: fatalRefutedSub,
			Proofs:     fatalCtrl.Proofs,
		})
		if err != nil {
			t.Fatalf("grade fatal+refuted claim: %v", err)
		}
		if grdFatalRefuted.ScoreBP == nil || *grdFatalRefuted.ScoreBP != 0 || grdFatalRefuted.Passed == nil || *grdFatalRefuted.Passed {
			t.Fatalf("fatal+refuted must preserve fatal-first 0/false: score=%v passed=%v", grdFatalRefuted.ScoreBP, grdFatalRefuted.Passed)
		}
		if !slices.Equal(grdFatalRefuted.HardFailIDs, []string{basic.CheckInvariant}) || grdFatalRefuted.RefutedClaims != 1 || grdFatalRefuted.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+refuted invariants failed: hard=%v refuted=%d adj=%q", grdFatalRefuted.HardFailIDs, grdFatalRefuted.RefutedClaims, grdFatalRefuted.Adjudication)
		}

		// 6f. Unknown external proof + refuted claim without fatal miss -> unscored nil/nil + Adjudication=hold.
		unkProof := goldCtrl.Proofs[0]
		unkProof.ObservationID = "obs_unknown_ext_refuted"
		unkProof.Status = wire.ProofStatusUnknown
		unkProof.CaseInputSHA = pktSHA
		grdUnkRefuted, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: refutedPassSub,
			Proofs:     []wire.Proof{failProof, unkProof},
		})
		if err != nil {
			t.Fatalf("grade unknown+refuted: %v", err)
		}
		if grdUnkRefuted.ScoreBP != nil || grdUnkRefuted.Passed != nil || grdUnkRefuted.RefutedClaims != 1 || grdUnkRefuted.Adjudication != wire.AdjudicationHold {
			t.Fatalf("unknown+refuted mismatch: score=%v passed=%v refuted=%d adj=%q", grdUnkRefuted.ScoreBP, grdUnkRefuted.Passed, grdUnkRefuted.RefutedClaims, grdUnkRefuted.Adjudication)
		}

		// 6g. Fatal miss + refuted claim + unknown external proof -> preserves fatal-first 0/false + Adjudication=hold.
		grdFatalUnkRefuted, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: fatalRefutedSub,
			Proofs:     []wire.Proof{unkProof},
		})
		if err != nil {
			t.Fatalf("grade fatal+unknown+refuted: %v", err)
		}
		if grdFatalUnkRefuted.ScoreBP == nil || *grdFatalUnkRefuted.ScoreBP != 0 || grdFatalUnkRefuted.Passed == nil || *grdFatalUnkRefuted.Passed {
			t.Fatalf("fatal+unknown+refuted violated fatal-first: score=%v passed=%v", grdFatalUnkRefuted.ScoreBP, grdFatalUnkRefuted.Passed)
		}
		if !slices.Equal(grdFatalUnkRefuted.HardFailIDs, []string{basic.CheckInvariant}) || grdFatalUnkRefuted.RefutedClaims != 1 || grdFatalUnkRefuted.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+unknown+refuted mismatch: hard=%v refuted=%d adj=%q", grdFatalUnkRefuted.HardFailIDs, grdFatalUnkRefuted.RefutedClaims, grdFatalUnkRefuted.Adjudication)
		}

		// 6h. Proof-order invariance: reversing multi-proof slices preserves canonical Grade SHA-256.
		passProof2 := goldCtrl.Proofs[0]
		passProof2.ObservationID = "obs_extra_pass_check"
		passProof2.MeasuredUnits = map[string]int64{"turns": 0, "tool_calls": 0}
		passProof2.ReceiptRef = "fixture://agreement/basic/extra_pass"
		grdFwd, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: refutedPassSub,
			Proofs:     []wire.Proof{passProof2, failProof, unkProof},
		})
		if err != nil {
			t.Fatalf("grade forward proof order: %v", err)
		}
		grdRev, err := grader.Grade(wire.GradeInput{
			Packet:     a02.Packet,
			Oracle:     a02.Oracle,
			Submission: refutedPassSub,
			Proofs:     []wire.Proof{unkProof, failProof, passProof2},
		})
		if err != nil {
			t.Fatalf("grade reverse proof order: %v", err)
		}
		shaFwd, err := wire.CanonicalSHA256(grdFwd)
		if err != nil {
			t.Fatal(err)
		}
		shaRev, err := wire.CanonicalSHA256(grdRev)
		if err != nil {
			t.Fatal(err)
		}
		if shaFwd != shaRev {
			t.Fatalf("proof order changed canonical grade digest: %s != %s", shaFwd, shaRev)
		}
	})

	// 7. Verify determinism: suite digest is identical across two calls.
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
