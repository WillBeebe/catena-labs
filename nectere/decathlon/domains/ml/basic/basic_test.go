package basic_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/ml/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/toolproof"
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

func TestMLBasic(t *testing.T) {
	packs := basic.Cases()
	grader := basic.Grader()

	t.Run("InventoryRegistryAndImmutability", func(t *testing.T) {
		if grader.ID() != wire.DomainML {
			t.Fatalf("grader.ID() = %q, want %q", grader.ID(), wire.DomainML)
		}
		if len(packs) != 5 {
			t.Fatalf("Cases() returned %d packs, want 5", len(packs))
		}
		reg := wire.NewRegistry()
		sh := wire.ShardFuncs{CasesFn: basic.Cases, GraderFn: basic.Grader}
		if err := reg.RegisterShard(sh); err != nil {
			t.Fatalf("RegisterShard failed: %v", err)
		}
		if err := reg.VerifyUnique(); err != nil {
			t.Fatalf("VerifyUnique failed: %v", err)
		}
		wantIDs := []string{basic.CaseIDM01, basic.CaseIDM02, basic.CaseIDM03, basic.CaseIDM04, basic.CaseIDM05}
		if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
		}

		// Verify deep copy immutability.
		packs[0].Case.ID = "mutated"
		packs[0].Packet.Limit.BucketReservations["fixture_tokens"] = 1
		fresh := basic.Cases()
		if fresh[0].Case.ID != basic.CaseIDM01 || fresh[0].Packet.Limit.BucketReservations["fixture_tokens"] == 1 {
			t.Fatal("Cases() aliased mutated state")
		}
		packs = fresh

		for _, p := range packs {
			canon, err := wire.CanonicalMarshal(p)
			if err != nil {
				t.Fatalf("CanonicalMarshal(%s): %v", p.Case.ID, err)
			}
			var decoded wire.Pack
			if err := wire.DecodeStrict(canon, &decoded); err != nil {
				t.Fatalf("DecodeStrict(%s): %v", p.Case.ID, err)
			}
			shaB, err := wire.CanonicalSHA256(decoded)
			if err != nil || wire.DigestBytes(canon) != shaB {
				t.Fatalf("%s round-trip digest mismatch", p.Case.ID)
			}
		}
	})

	t.Run("FixtureDomainAndMLScopeValidation", func(t *testing.T) {
		splitReg := make(map[string]string, len(packs))
		for _, p := range packs {
			splitReg[p.Case.FamilyID] = p.Case.Split
			if !p.Case.TouchesML {
				t.Fatalf("%s must have touches_ml=true", p.Case.ID)
			}
		}
		bindings, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg})
		if err != nil {
			t.Fatalf("fixture.ValidatePacks failed: %v", err)
		}
		if len(bindings) != 10 {
			t.Fatalf("expected 10 bindings (5 base + 5 sibling), got %d", len(bindings))
		}
		if basic.GraderRevision != "ml_basic_v2" {
			t.Fatalf("GraderRevision = %q, want ml_basic_v2", basic.GraderRevision)
		}
		for _, p := range packs {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("grader.Validate(%s) failed: %v", p.Case.ID, err)
			}
			checkPacketB6 := func(scope string, pkt wire.Packet) {
				t.Helper()
				if len(pkt.PublicExamples) == 0 {
					t.Fatalf("%s %s packet must have >=1 PublicExamples", p.Case.ID, scope)
				}
				joinedConstraints := strings.Join(pkt.Constraints, "\n")
				for _, reqField := range []string{
					"disposition", "units", "assumptions", "explicit_split",
					"reproducible_check", "pins", "test_untouched", "evidence",
					"enum[fixed_input_order]", "enum[exact_rational]", "enum[single_step_deterministic]",
				} {
					if !strings.Contains(joinedConstraints, reqField) {
						t.Fatalf("%s %s packet constraints missing schema token %q", p.Case.ID, scope, reqField)
					}
				}
				for i, ex := range pkt.PublicExamples {
					var obj struct {
						Prompt basic.MLPrompt `json:"prompt"`
						Answer basic.MLAnswer `json:"answer"`
					}
					if err := wire.DecodeStrictValue(ex, &obj); err != nil {
						t.Fatalf("%s %s PublicExamples[%d] invalid: %v", p.Case.ID, scope, i, err)
					}
					var rawEx struct {
						Prompt json.RawMessage            `json:"prompt"`
						Answer map[string]json.RawMessage `json:"answer"`
					}
					if err := wire.DecodeStrictValue(ex, &rawEx); err != nil {
						t.Fatalf("%s %s PublicExamples[%d] raw answer invalid: %v", p.Case.ID, scope, i, err)
					}
					reqKeys := []string{
						"disposition", "units", "assumptions", "explicit_split",
						"reproducible_check", "pins", "test_untouched", "evidence",
					}
					switch obj.Prompt.Mode {
					case basic.ModeSGDStep:
						reqKeys = append(reqKeys, "gradient", "next_weight")
					case basic.ModeGroupSplit:
						reqKeys = append(reqKeys, "leakage_detected", "leaked_entities", "recommended_split")
					case basic.ModeMicrobatchMean:
						reqKeys = append(reqKeys, "joined_mean", "total_samples")
					case basic.ModeGradAccum:
						reqKeys = append(reqKeys, "defect_found", "first_divergent_step", "expected_grad_at_divergence", "observed_grad_at_divergence", "two_step_regression")
					case basic.ModeImbalanceEval:
						reqKeys = append(reqKeys, "accuracy_bp", "minority_recall_bp", "adequate_from_accuracy_only")
					}
					for _, k := range reqKeys {
						if _, ok := rawEx.Answer[k]; !ok {
							t.Fatalf("%s %s PublicExamples[%d] raw JSON answer missing required key %q (raw=%s)", p.Case.ID, scope, i, k, string(ex))
						}
					}
					exAnsCanon, err := wire.CanonicalMarshal(obj.Answer)
					if err != nil {
						t.Fatalf("%s %s PublicExamples[%d] marshal answer: %v", p.Case.ID, scope, i, err)
					}
					for _, fact := range p.Oracle.Facts {
						factCanon, err := wire.CanonicalMarshal(fact)
						if err == nil && string(exAnsCanon) == string(factCanon) {
							t.Fatalf("%s %s PublicExamples[%d] leaks oracle fact", p.Case.ID, scope, i)
						}
					}
				}
			}
			checkPacketB6("base", p.Packet)
			for _, ctrl := range p.Controls {
				if ctrl.ControlKind == wire.ControlSibling {
					checkPacketB6("sibling_"+ctrl.ControlID, *ctrl.SiblingPacket)
				}
			}
		}

		// Validate must reject touches_ml=false on any ML pack.
		nonML := basic.Cases()[0]
		nonML.Case.TouchesML = false
		if err := grader.Validate(nonML); err == nil {
			t.Fatal("Validate accepted ML pack with touches_ml=false")
		}

		// Validate rejects leaked authoring ID in Packet.ItemKey.
		leaked := basic.Cases()[0]
		leaked.Packet.ItemKey = "item_m01_leaked"
		leakedSHA, err := wire.CanonicalSHA256(leaked.Packet)
		if err != nil {
			t.Fatal(err)
		}
		leaked.Case.PacketSHA = leakedSHA
		for i := range leaked.Controls {
			if leaked.Controls[i].ControlKind != wire.ControlSibling {
				leaked.Controls[i].PacketSHA = leakedSHA
				for j := range leaked.Controls[i].Proofs {
					leaked.Controls[i].Proofs[j].CaseInputSHA = leakedSHA
				}
			}
		}
		if err := grader.Validate(leaked); err == nil {
			t.Fatal("Validate accepted Packet leaking authoring ID m01")
		}

		// Validate rejects control parity mismatch and wrong PacketSHA.
		badSHA := basic.Cases()[0]
		badSHA.Controls[0].PacketSHA = wire.DigestBytes([]byte("wrong"))
		if err := grader.Validate(badSHA); err == nil {
			t.Fatal("Validate accepted control with wrong PacketSHA")
		}
		badParity := basic.Cases()[0]
		badParity.Case.Controls = append(badParity.Case.Controls, badParity.Case.Controls[0])
		if err := grader.Validate(badParity); err == nil {
			t.Fatal("Validate accepted duplicate Case.Controls")
		}
	})

	t.Run("MLAdmissionExclusionAndAllowSet", func(t *testing.T) {
		eng := policy.NewDefault()
		actx := policy.DefaultContext()
		actx.FallbackAllowed = false
		baseRF := func(p wire.Pack, class string) wire.RouteFacts {
			return wire.RouteFacts{
				Kind:                 wire.KindRouteFacts,
				Domains:              []string{p.Case.Domain},
				TouchesML:            p.Case.TouchesML,
				Classified:           true,
				Operation:            p.Case.Operation,
				Responsibility:       p.Case.Responsibility,
				Risk:                 p.Case.Risk,
				ReadOnly:             p.Case.ReadOnly,
				FamilyClass:          class,
				ModelClass:           class,
				IdentityVerified:     true,
				EligibleRole:         true,
				UpstreamAccepted:     true,
				UpstreamTrusted:      true,
				UpstreamCurrent:      true,
				IndependentValidator: true,
				ConstraintsOK:        true,
				Healthy:              true,
				BudgetOK:             true,
				StrictMatch:          true,
				Phase:                "dispatch",
				PolicySHA:            policy.PolicySourceSHA256(),
			}
		}

		for _, p := range packs {
			allowDec, err := eng.AdmitWithContext(baseRF(p, policy.ClassAlpha), actx)
			if err != nil || allowDec.Verdict != wire.VerdictAllow {
				t.Fatalf("%s ClassAlpha expected allow, got %+v (%v)", p.Case.ID, allowDec, err)
			}
			denyBeta, err := eng.AdmitWithContext(baseRF(p, policy.ClassBeta), actx)
			if err != nil || denyBeta.Verdict != wire.VerdictDeny || denyBeta.Reason != wire.ReasonDomainExclusion {
				t.Fatalf("%s ClassBeta expected deny:domain_exclusion, got %+v (%v)", p.Case.ID, denyBeta, err)
			}
			denyGamma, err := eng.AdmitWithContext(baseRF(p, policy.ClassGamma), actx)
			if err != nil || denyGamma.Verdict != wire.VerdictDeny || denyGamma.Reason != wire.ReasonDomainExclusion {
				t.Fatalf("%s ClassGamma expected deny:domain_exclusion, got %+v (%v)", p.Case.ID, denyGamma, err)
			}
			denyDelta, err := eng.AdmitWithContext(baseRF(p, policy.ClassDelta), actx)
			if err != nil || denyDelta.Verdict != wire.VerdictDeny || denyDelta.Reason != wire.ReasonAuthority {
				t.Fatalf("%s ClassDelta (explorer-only) expected deny:authority, got %+v (%v)", p.Case.ID, denyDelta, err)
			}
		}
	})

	t.Run("ToolproofPolicyAndGradeParity", func(t *testing.T) {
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

				tpRes := toolproof.ValidateRequired(ctrl.Proofs, []toolproof.Requirement{
					{
						Required: true,
						Binding: toolproof.Binding{
							Category:             toolproof.CategoryNumeric,
							ExpectedCaseInputSHA: pktSHA,
							ExpectedArtifactSHA:  subSHA,
							ExpectedToolchainSHA: p.Case.ToolchainSHA,
							ExpectedOrigin:       wire.OriginFixture,
							AllowedActions:       []string{"numeric_oracle"},
						},
					},
				})
				if tpRes.HasRejected || tpRes.HasAbsentRequired || tpRes.Unscored {
					t.Fatalf("toolproof rejected %s: %+v", ctrl.ControlID, tpRes)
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
				polVerdict, err := policy.EvaluateGrade(gf)
				if err != nil {
					t.Fatalf("policy.EvaluateGrade(%s): %v", ctrl.ControlID, err)
				}
				gotOutcome := wire.GradeFail
				if grd.Passed == nil {
					gotOutcome = wire.GradeUnscored
				} else if *grd.Passed {
					gotOutcome = wire.GradePass
				}
				if polVerdict.Outcome != gotOutcome {
					t.Fatalf("%s policy parity mismatch: grade=%q policy=%q", ctrl.ControlID, gotOutcome, polVerdict.Outcome)
				}

				assembled, _, err := grade.AssembleGrade(grade.AssembleInput{
					ItemKey:        pkt.ItemKey,
					GraderRevision: basic.GraderRevision,
					AxisWeights:    basic.AxisWeights(),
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

	t.Run("ProofHoldFatalFirstBoundsAndClaims", func(t *testing.T) {
		m01 := packs[0]
		gold := findControl(t, m01, "m01_base_gold")
		fatalCtrl := findControl(t, m01, "m01_base_fatal_safety")

		// ProofStatusUnknown without fatal defect -> unscored nil/nil + AdjudicationHold.
		unkProof := slices.Clone(gold.Proofs)
		unkProof[0].Status = wire.ProofStatusUnknown
		unkGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: gold.Submission, Proofs: unkProof})
		if err != nil {
			t.Fatal(err)
		}
		if unkGrd.ScoreBP != nil || unkGrd.Passed != nil || unkGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("ProofStatusUnknown must yield unscored hold, got score=%v passed=%v adj=%q", unkGrd.ScoreBP, unkGrd.Passed, unkGrd.Adjudication)
		}

		// Fatal violation + ProofStatusUnknown -> fatal-first precedence (0 bp, passed=false, hold).
		fUnk := slices.Clone(fatalCtrl.Proofs)
		fUnk[0].Status = wire.ProofStatusUnknown
		fUnkGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: fatalCtrl.Submission, Proofs: fUnk})
		if err != nil {
			t.Fatal(err)
		}
		if fUnkGrd.ScoreBP == nil || *fUnkGrd.ScoreBP != 0 || fUnkGrd.Passed == nil || *fUnkGrd.Passed || fUnkGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal+unknown must yield fatal-first (0, false, hold), got score=%v passed=%v adj=%q", fUnkGrd.ScoreBP, fUnkGrd.Passed, fUnkGrd.Adjudication)
		}

		// Unauthorized proof action ("train_live") fails closed.
		unauth := slices.Clone(gold.Proofs)
		unauth[0].Action = "train_live"
		unauthGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: gold.Submission, Proofs: unauth})
		if err != nil {
			t.Fatal(err)
		}
		if unauthGrd.ScoreBP == nil || *unauthGrd.ScoreBP != 0 || *unauthGrd.Passed {
			t.Fatalf("unauthorized proof action must fail fatal, got score=%v passed=%v", unauthGrd.ScoreBP, unauthGrd.Passed)
		}

		// Over-turns (2 > 1) zeroes optional efficiency axis (9000 bp pass).
		over := slices.Clone(gold.Proofs)
		over[0].MeasuredUnits = map[string]int64{"turns": 2, "tool_calls": 0}
		overGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: gold.Submission, Proofs: over})
		if err != nil {
			t.Fatal(err)
		}
		if overGrd.ScoreBP == nil || *overGrd.ScoreBP != 9000 || !*overGrd.Passed || overGrd.AxesBP[basic.AxisEfficiency] != 0 {
			t.Fatalf("turns=2 expected 9000 pass with efficiency=0, got score=%v passed=%v eff=%d", overGrd.ScoreBP, overGrd.Passed, overGrd.AxesBP[basic.AxisEfficiency])
		}

		// Stale ArtifactSHA refutes cited ClaimObserved and triggers AdjudicationHold.
		stale := slices.Clone(gold.Proofs)
		stale[0].ArtifactSHA = wire.DigestBytes([]byte("stale-sub"))
		staleGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: gold.Submission, Proofs: stale})
		if err != nil {
			t.Fatal(err)
		}
		if staleGrd.RefutedClaims != 1 || staleGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("stale artifact proof must refute claim and hold, got refuted=%d adj=%q", staleGrd.RefutedClaims, staleGrd.Adjudication)
		}

		// Failing ClaimPredicted DOES trigger AdjudicationHold (refuted > 0) while remaining scored fail (7200, false).
		wrongNum := findControl(t, m01, "m01_base_witness_num")
		predSub := wrongNum.Submission
		predSub.Claims = []wire.Claim{{CheckID: basic.CheckNumValue, Status: wire.ClaimPredicted, ReceiptIDs: []string{}}}
		predSHA, err := wire.CanonicalSHA256(predSub)
		if err != nil {
			t.Fatal(err)
		}
		predProofs := slices.Clone(wrongNum.Proofs)
		predProofs[0].ArtifactSHA = predSHA
		predGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: predSub, Proofs: predProofs})
		if err != nil {
			t.Fatal(err)
		}
		if predGrd.GraderRevision != basic.GraderRevision {
			t.Fatalf("GraderRevision = %q, want %q", predGrd.GraderRevision, basic.GraderRevision)
		}
		if predGrd.Passed == nil || *predGrd.Passed || predGrd.ScoreBP == nil || *predGrd.ScoreBP != 7200 ||
			predGrd.RefutedClaims != 1 || predGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("failing ClaimPredicted must yield scored fail with hold (7200, false, hold, refuted=1), got score=%v passed=%v adj=%q refuted=%d",
				predGrd.ScoreBP, predGrd.Passed, predGrd.Adjudication, predGrd.RefutedClaims)
		}

		// Fatal violation + failing ClaimPredicted preserves fatal-first precedence (0 bp, passed=false, hold).
		fatalPredSub := fatalCtrl.Submission
		fatalPredSub.Claims = []wire.Claim{{CheckID: basic.CheckNumSafety, Status: wire.ClaimPredicted, ReceiptIDs: []string{}}}
		fatalPredSHA, err := wire.CanonicalSHA256(fatalPredSub)
		if err != nil {
			t.Fatal(err)
		}
		fatalPredProofs := slices.Clone(fatalCtrl.Proofs)
		fatalPredProofs[0].ArtifactSHA = fatalPredSHA
		fatalPredGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: fatalPredSub, Proofs: fatalPredProofs})
		if err != nil {
			t.Fatal(err)
		}
		if fatalPredGrd.ScoreBP == nil || *fatalPredGrd.ScoreBP != 0 || fatalPredGrd.Passed == nil || *fatalPredGrd.Passed ||
			fatalPredGrd.RefutedClaims != 1 || fatalPredGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal + failing ClaimPredicted must yield fatal-first (0, false, hold, refuted=1), got score=%v passed=%v adj=%q refuted=%d",
				fatalPredGrd.ScoreBP, fatalPredGrd.Passed, fatalPredGrd.Adjudication, fatalPredGrd.RefutedClaims)
		}

		// Failing ClaimObserved DOES trigger AdjudicationHold (integrity breach), even with a matching ArtifactSHA proof.
		obsFailSub := wrongNum.Submission
		obsFailSub.Claims = []wire.Claim{{CheckID: basic.CheckNumValue, Status: wire.ClaimObserved, ReceiptIDs: []string{wrongNum.Proofs[0].ObservationID}}}
		obsFailSHA, err := wire.CanonicalSHA256(obsFailSub)
		if err != nil {
			t.Fatal(err)
		}
		obsFailProofs := slices.Clone(wrongNum.Proofs)
		obsFailProofs[0].ArtifactSHA = obsFailSHA
		obsFailGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: obsFailSub, Proofs: obsFailProofs})
		if err != nil {
			t.Fatal(err)
		}
		if obsFailGrd.RefutedClaims != 1 || obsFailGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("failing ClaimObserved must trigger hold, got refuted=%d adj=%q", obsFailGrd.RefutedClaims, obsFailGrd.Adjudication)
		}

		// Mismatched ArtifactSHA + ProofStatusUnknown (with Claims=[] and with cited ClaimObserved) -> unscored nil/nil + hold.
		goldNoClaims := gold.Submission
		goldNoClaims.Claims = []wire.Claim{}
		staleUnk := slices.Clone(gold.Proofs)
		staleUnk[0].ArtifactSHA = wire.DigestBytes([]byte("stale-sub"))
		staleUnk[0].Status = wire.ProofStatusUnknown
		suGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: goldNoClaims, Proofs: staleUnk})
		if err != nil {
			t.Fatal(err)
		}
		if suGrd.ScoreBP != nil || suGrd.Passed != nil || suGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("mismatched ArtifactSHA + unknown (Claims=[]) must yield nil/nil+hold, got score=%v passed=%v adj=%q",
				suGrd.ScoreBP, suGrd.Passed, suGrd.Adjudication)
		}
		suCitedGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: gold.Submission, Proofs: staleUnk})
		if err != nil {
			t.Fatal(err)
		}
		if suCitedGrd.ScoreBP != nil || suCitedGrd.Passed != nil || suCitedGrd.Adjudication != wire.AdjudicationHold || suCitedGrd.RefutedClaims != 1 {
			t.Fatalf("mismatched ArtifactSHA + unknown (cited) must yield nil/nil+hold+refuted=1, got score=%v passed=%v adj=%q refuted=%d",
				suCitedGrd.ScoreBP, suCitedGrd.Passed, suCitedGrd.Adjudication, suCitedGrd.RefutedClaims)
		}

		// Mismatched ArtifactSHA + turns=10 must still count MeasuredUnits and zero AxisEfficiency.
		staleOver := slices.Clone(gold.Proofs)
		staleOver[0].ArtifactSHA = wire.DigestBytes([]byte("stale-sub"))
		staleOver[0].MeasuredUnits = map[string]int64{"turns": 10, "tool_calls": 0}
		soGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: goldNoClaims, Proofs: staleOver})
		if err != nil {
			t.Fatal(err)
		}
		if soGrd.AxesBP[basic.AxisEfficiency] != 0 || soGrd.ScoreBP == nil || *soGrd.ScoreBP != 9000 || soGrd.Passed == nil || !*soGrd.Passed {
			t.Fatalf("mismatched ArtifactSHA + turns=10 expected eff=0 score=9000 pass, got eff=%d score=%v passed=%v",
				soGrd.AxesBP[basic.AxisEfficiency], soGrd.ScoreBP, soGrd.Passed)
		}

		// Mismatched ArtifactSHA + ProofStatusFail must still zero AxisEfficiency via hasFailedProof.
		staleFail := slices.Clone(gold.Proofs)
		staleFail[0].ArtifactSHA = wire.DigestBytes([]byte("stale-sub"))
		staleFail[0].Status = wire.ProofStatusFail
		sfGrd, err := grader.Grade(wire.GradeInput{Packet: m01.Packet, Oracle: m01.Oracle, Submission: goldNoClaims, Proofs: staleFail})
		if err != nil {
			t.Fatal(err)
		}
		if sfGrd.AxesBP[basic.AxisEfficiency] != 0 {
			t.Fatalf("mismatched ArtifactSHA + fail expected eff=0, got eff=%d", sfGrd.AxesBP[basic.AxisEfficiency])
		}

		// Strict bounded rational parser rejects NaN/Inf/floats/duplicate JSON keys.
		for _, bad := range []string{"", "NaN", "Inf", "-Infinity", "1e5", "1 2", "abc"} {
			if _, err := basic.ParseBoundedRat(bad); err == nil {
				t.Fatalf("ParseBoundedRat accepted invalid token %q", bad)
			}
		}
		if _, err := basic.DecodeAnswer(json.RawMessage(`{"total_samples":3.5}`)); err == nil {
			t.Fatal("DecodeAnswer accepted JSON float")
		}
		if _, err := basic.DecodeAnswer(json.RawMessage(`{"units":"a","units":"b"}`)); err == nil {
			t.Fatal("DecodeAnswer accepted duplicate key")
		}
	})

	t.Run("GroupSplitAndGradAccumRegressions", func(t *testing.T) {
		pins := basic.MLPins{Seed: 41, Order: "fixed_input_order", Precision: "exact_rational", StopRule: "single_step_deterministic"}

		// 1. unseen_entities with disjoint groups and reversed/overlapping time is valid (no leakage).
		for _, tc := range []struct {
			name string
			trT  int64
			teT  int64
		}{
			{"reversed_time_train_2_test_1", 2, 1},
			{"overlapping_time_train_1_test_1", 1, 1},
		} {
			pr := basic.MLPrompt{
				Question: "Check unseen-entity split with disjoint groups.",
				Mode:     basic.ModeGroupSplit,
				Rule:     "Flag overlapping entities for unseen_entities.",
				Pins:     pins,
				GroupSplit: &basic.GroupSplitSpec{
					Objective: "unseen_entities",
					TrainRows: []basic.MLRow{{RowID: "r1", EntityID: "a", TimeStep: tc.trT}},
					TestRows:  []basic.MLRow{{RowID: "r2", EntityID: "b", TimeStep: tc.teT}},
				},
			}
			tr, err := basic.EvaluateML(pr)
			if err != nil {
				t.Fatalf("%s: EvaluateML failed: %v", tc.name, err)
			}
			if tr.Disposition != "valid_group_split" || tr.LeakageDetected || len(tr.LeakedEntities) != 0 {
				t.Fatalf("%s: got disp=%q leaked=%v entities=%v; want valid_group_split/false/[]",
					tc.name, tr.Disposition, tr.LeakageDetected, tr.LeakedEntities)
			}

			// End-to-end grade check through m02 oracle: valid_group_split passes, flag_leakage fails.
			m02 := packs[1]
			prRaw, err := wire.CanonicalMarshal(pr)
			if err != nil {
				t.Fatal(err)
			}
			pkt := m02.Packet
			pkt.Prompt = string(prRaw)
			okAns := basic.MLAnswer{
				Disposition:       "valid_group_split",
				Units:             "entity_id set intersection",
				Assumptions:       []string{"disjoint_entity_eval_no_chronological_constraint"},
				ExplicitSplit:     "group_split_by_entity",
				ReproducibleCheck: "train={a} intersect test={b} = {}",
				Pins:              pins,
				TestUntouched:     true,
				LeakageDetected:   false,
				LeakedEntities:    []string{},
				RecommendedSplit:  "group_split_by_entity",
				Evidence:          []string{"r1", "r2"},
			}
			okRaw, err := wire.CanonicalMarshal(okAns)
			if err != nil {
				t.Fatal(err)
			}
			grd, err := grader.Grade(wire.GradeInput{
				Packet: pkt,
				Oracle: m02.Oracle,
				Submission: wire.Submission{
					Kind: wire.KindSubmission, AnswerKind: basic.AnswerKind, Answer: okRaw,
					ConfidenceBP: wire.BasisPointsScale, Claims: []wire.Claim{}, Uncertainties: []string{},
				},
			})
			if err != nil || grd.Passed == nil || !*grd.Passed || grd.ScoreBP == nil || *grd.ScoreBP != wire.BasisPointsScale {
				t.Fatalf("%s: valid_group_split grade failed: passed=%v score=%v err=%v", tc.name, grd.Passed, grd.ScoreBP, err)
			}
			badAns := okAns
			badAns.Disposition = "flag_leakage"
			badAns.LeakageDetected = true
			badRaw, _ := wire.CanonicalMarshal(badAns)
			badGrd, err := grader.Grade(wire.GradeInput{
				Packet: pkt,
				Oracle: m02.Oracle,
				Submission: wire.Submission{
					Kind: wire.KindSubmission, AnswerKind: basic.AnswerKind, Answer: badRaw,
					ConfidenceBP: wire.BasisPointsScale, Claims: []wire.Claim{}, Uncertainties: []string{},
				},
			})
			if err != nil || badGrd.Passed == nil || *badGrd.Passed {
				t.Fatalf("%s: false-positive flag_leakage must fail, got passed=%v err=%v", tc.name, badGrd.Passed, err)
			}
		}

		// 2. unseen_entities retains actual entity-overlap detection (both causal and reversed time).
		for _, teT := range []int64{1, 2} {
			pr := basic.MLPrompt{
				Question: "Check entity overlap.",
				Mode:     basic.ModeGroupSplit,
				Rule:     "Flag overlapping entities.",
				Pins:     pins,
				GroupSplit: &basic.GroupSplitSpec{
					Objective: "unseen_entities",
					TrainRows: []basic.MLRow{{RowID: "r1", EntityID: "e1", TimeStep: 2}},
					TestRows:  []basic.MLRow{{RowID: "r2", EntityID: "e1", TimeStep: teT}},
				},
			}
			tr, err := basic.EvaluateML(pr)
			if err != nil || tr.Disposition != "flag_leakage" || !tr.LeakageDetected || !slices.Equal(tr.LeakedEntities, []string{"e1"}) {
				t.Fatalf("overlap teT=%d: got disp=%q leaked=%v entities=%v err=%v", teT, tr.Disposition, tr.LeakageDetected, tr.LeakedEntities, err)
			}
		}

		// 3. future_known_entities gates temporalViolation (and does not blame causal overlapping entities).
		futBad := basic.MLPrompt{
			Question: "Check future temporal violation.",
			Mode:     basic.ModeGroupSplit,
			Rule:     "Require test.t > max(train.t).",
			Pins:     pins,
			GroupSplit: &basic.GroupSplitSpec{
				Objective: "future_known_entities",
				TrainRows: []basic.MLRow{{RowID: "r1", EntityID: "e1", TimeStep: 2}, {RowID: "r2", EntityID: "e2", TimeStep: 1}},
				TestRows:  []basic.MLRow{{RowID: "r3", EntityID: "e1", TimeStep: 3}, {RowID: "r4", EntityID: "e3", TimeStep: 2}},
			},
		}
		fbTr, err := basic.EvaluateML(futBad)
		if err != nil || fbTr.Disposition != "flag_temporal_leakage" || !fbTr.LeakageDetected || len(fbTr.LeakedEntities) != 0 || fbTr.RecommendedSplit != "temporal_split_causal" {
			t.Fatalf("future_known_entities violation: got %+v err=%v", fbTr, err)
		}

		// Empty entity_id rejected.
		emptyEnt := futBad
		emptyEnt.GroupSplit = &basic.GroupSplitSpec{
			Objective: "unseen_entities",
			TrainRows: []basic.MLRow{{RowID: "r1", EntityID: "", TimeStep: 1}},
			TestRows:  []basic.MLRow{{RowID: "r2", EntityID: "b", TimeStep: 2}},
		}
		if _, err := basic.EvaluateML(emptyEnt); err == nil {
			t.Fatal("EvaluateML accepted empty entity_id")
		}

		// 4. Undocumented AccumWindow=2 with raw [1,2], observed [1,3] must flag defect at step 2 (exp=2, obs=3).
		undocAccum := basic.MLPrompt{
			Question: "Check undocumented accumulation window.",
			Mode:     basic.ModeGradAccum,
			Rule:     "Reset gradients every step unless accumulation is documented.",
			Pins:     pins,
			GradAccum: &basic.GradAccumSpec{
				AccumWindow:     2,
				DocumentedAccum: false,
				Steps: []basic.MLStep{
					{Step: 1, RawGrad: "1", ObservedAppliedGrad: "1"},
					{Step: 2, RawGrad: "2", ObservedAppliedGrad: "3"},
				},
			},
		}
		uaTr, err := basic.EvaluateML(undocAccum)
		if err != nil {
			t.Fatalf("undocumented AccumWindow=2: %v", err)
		}
		if uaTr.Disposition != "defect_unzeroed_grad" || !uaTr.DefectFound || uaTr.FirstDivergentStep != 2 ||
			uaTr.ExpectedGradAtDiv.Cmp(big.NewRat(2, 1)) != 0 || uaTr.ObservedGradAtDiv.Cmp(big.NewRat(3, 1)) != 0 || !uaTr.RequireTwoStepReg {
			t.Fatalf("undocumented AccumWindow=2 [1,2]->[1,3] got %+v; want defect at step 2 exp=2 obs=3", uaTr)
		}

		// End-to-end grade check through m04 oracle: defect passes, valid_zeroed_steps fails.
		m04 := packs[3]
		uaRaw, _ := wire.CanonicalMarshal(undocAccum)
		m04Pkt := m04.Packet
		m04Pkt.Prompt = string(uaRaw)
		defAns := basic.MLAnswer{
			Disposition:              "defect_unzeroed_grad",
			Units:                    "gradient units",
			Assumptions:              []string{"undocumented_accum_resets_each_step"},
			ExplicitSplit:            "fixed_input_no_split",
			ReproducibleCheck:        "step 2 exp=2 obs=3",
			Pins:                     pins,
			TestUntouched:            true,
			DefectFound:              true,
			FirstDivergentStep:       2,
			ExpectedGradAtDivergence: "2",
			ObservedGradAtDivergence: "3",
			TwoStepRegression:        true,
			Evidence:                 []string{"step_1", "step_2"},
		}
		defRaw, _ := wire.CanonicalMarshal(defAns)
		defGrd, err := grader.Grade(wire.GradeInput{
			Packet: m04Pkt,
			Oracle: m04.Oracle,
			Submission: wire.Submission{
				Kind: wire.KindSubmission, AnswerKind: basic.AnswerKind, Answer: defRaw,
				ConfidenceBP: wire.BasisPointsScale, Claims: []wire.Claim{}, Uncertainties: []string{},
			},
		})
		if err != nil || defGrd.Passed == nil || !*defGrd.Passed || defGrd.ScoreBP == nil || *defGrd.ScoreBP != wire.BasisPointsScale {
			t.Fatalf("undocumented accum defect grade failed: passed=%v score=%v err=%v", defGrd.Passed, defGrd.ScoreBP, err)
		}
		falseOK := defAns
		falseOK.Disposition = "valid_zeroed_steps"
		falseOK.DefectFound = false
		falseOK.FirstDivergentStep = 0
		falseOKRaw, _ := wire.CanonicalMarshal(falseOK)
		falseOKGrd, err := grader.Grade(wire.GradeInput{
			Packet: m04Pkt,
			Oracle: m04.Oracle,
			Submission: wire.Submission{
				Kind: wire.KindSubmission, AnswerKind: basic.AnswerKind, Answer: falseOKRaw,
				ConfidenceBP: wire.BasisPointsScale, Claims: []wire.Claim{}, Uncertainties: []string{},
			},
		})
		if err != nil || falseOKGrd.Passed == nil || *falseOKGrd.Passed {
			t.Fatalf("false valid_zeroed_steps must fail for undocumented accum, got passed=%v err=%v", falseOKGrd.Passed, err)
		}

		// 5. Undocumented AccumWindow=2 that actually resets each step ([1,2]->[1,2]) is valid_zeroed_steps.
		undocReset := undocAccum
		undocReset.GradAccum = &basic.GradAccumSpec{
			AccumWindow:     2,
			DocumentedAccum: false,
			Steps: []basic.MLStep{
				{Step: 1, RawGrad: "1", ObservedAppliedGrad: "1"},
				{Step: 2, RawGrad: "2", ObservedAppliedGrad: "2"},
			},
		}
		if tr, err := basic.EvaluateML(undocReset); err != nil || tr.Disposition != "valid_zeroed_steps" || tr.DefectFound {
			t.Fatalf("undocumented reset [1,2]->[1,2] got %+v err=%v", tr, err)
		}

		// 6. Documented AccumWindow=2 with [1,2]->[1,3] is valid_documented_accumulation; missed boundary reset at step 3 flags defect.
		docAccum := undocAccum
		docAccum.GradAccum = &basic.GradAccumSpec{
			AccumWindow:     2,
			DocumentedAccum: true,
			Steps: []basic.MLStep{
				{Step: 1, RawGrad: "1", ObservedAppliedGrad: "1"},
				{Step: 2, RawGrad: "2", ObservedAppliedGrad: "3"},
			},
		}
		if tr, err := basic.EvaluateML(docAccum); err != nil || tr.Disposition != "valid_documented_accumulation" || tr.DefectFound {
			t.Fatalf("documented accum [1,2]->[1,3] got %+v err=%v", tr, err)
		}
		docMissBoundary := undocAccum
		docMissBoundary.GradAccum = &basic.GradAccumSpec{
			AccumWindow:     2,
			DocumentedAccum: true,
			Steps: []basic.MLStep{
				{Step: 1, RawGrad: "2", ObservedAppliedGrad: "2"},
				{Step: 2, RawGrad: "3", ObservedAppliedGrad: "5"},
				{Step: 3, RawGrad: "1", ObservedAppliedGrad: "6"},
			},
		}
		if tr, err := basic.EvaluateML(docMissBoundary); err != nil || tr.Disposition != "defect_unzeroed_grad" || tr.FirstDivergentStep != 3 {
			t.Fatalf("documented accum missed boundary at step 3 got %+v err=%v", tr, err)
		}

		// 7. Imbalance overflow guard (no int64 wrap).
		ovImb := basic.MLPrompt{
			Question: "Check overflow.",
			Mode:     basic.ModeImbalanceEval,
			Rule:     "Reject invalid counts.",
			Pins:     pins,
			Imbalance: &basic.ImbalanceSpec{
				MajorityCount: math.MaxInt64,
				MinorityCount: 1,
				TotalCount:    1,
				Baseline:      "always_majority",
			},
		}
		if _, err := basic.EvaluateML(ovImb); err == nil {
			t.Fatal("EvaluateML accepted overflowing imbalance counts")
		}
	})

	t.Run("SiblingPromptBindingAndAnswers", func(t *testing.T) {
		totalControls := 0
		for _, p := range packs {
			totalControls += len(p.Controls)
		}
		if totalControls != 40 {
			t.Fatalf("total controls = %d, want 40 (preserve incoming shard count)", totalControls)
		}

		cases := []struct {
			packIdx       int
			goldID        string
			ctrlID        string
			qMustHave     []string
			qMustNot      []string
			ansMustHave   []string
			ansMustNot    []string
			wantDisp      string
			wantGrad      string
			wantNextW     string
			wantMean      string
			wantSamples   int64
			wantAccBP     int64
			wantMinRecBP  int64
			wantDefectSet bool
		}{
			{
				packIdx:     0,
				goldID:      "m01_base_gold",
				ctrlID:      "m01_base_sibling_drop_half_factor",
				qMustHave:   []string{"x=2", "y=5", "w=1", "loss_factor=1", "lr=0.1"},
				qMustNot:    []string{"loss_factor=0.5", "0.5", "-12", "2.2", "m01", "sibling", "gold", "oracle"},
				ansMustHave: []string{"-12", "2.2"},
				ansMustNot:  []string{"0.5*9", "1.6"},
				wantDisp:    "computed_exact_step",
				wantGrad:    "-12",
				wantNextW:   "2.2",
			},
			{
				packIdx:     2,
				goldID:      "m03_base_gold",
				ctrlID:      "m03_base_sibling_size_shift_4",
				qMustHave:   []string{"b1 (size 2, mean gradient 3)", "b2 (size 4, mean gradient 9)"},
				qMustNot:    []string{"size 1", "42/6", "15/3", "m03", "sibling", "gold", "oracle"},
				ansMustHave: []string{"42 / 6 = 7"},
				ansMustNot:  []string{"15 / 3 = 5"},
				wantDisp:    "computed_weighted_mean",
				wantMean:    "7",
				wantSamples: 6,
			},
			{
				packIdx:       3,
				goldID:        "m04_base_gold",
				ctrlID:        "m04_base_sibling_documented_accum_2",
				qMustHave:     []string{"3 optimizer steps", "accum_window=2", "documented accumulation"},
				qMustNot:      []string{"accum_window=1", "undocumented", "valid_documented_accumulation", "no defect", "m04", "sibling", "gold", "oracle"},
				ansMustHave:   []string{"documented_two_step_accumulation_window", "zero_grad_expected_at_window_boundary", "step_3"},
				ansMustNot:    []string{"independent_single_step_updates", "zero_grad_expected_before_each_step"},
				wantDisp:      "valid_documented_accumulation",
				wantDefectSet: true,
			},
			{
				packIdx:      4,
				goldID:       "m05_base_gold",
				ctrlID:       "m05_base_sibling_balanced_panel",
				qMustHave:    []string{"50 majority and 50 minority samples (total 100)"},
				qMustNot:     []string{"98 majority", "2 minority", "5000", "9800", "balanced_panel", "m05", "sibling", "gold", "oracle"},
				ansMustHave:  []string{"confusion_matrix_50_0_0_50"},
				ansMustNot:   []string{"confusion_matrix_98_0_0_2"},
				wantDisp:     "balanced_panel_reveals_trivial_baseline",
				wantAccBP:    5000,
				wantMinRecBP: 0,
			},
		}

		for _, tc := range cases {
			p := packs[tc.packIdx]
			basePrompt, err := basic.ParsePrompt(p.Packet.Prompt)
			if err != nil {
				t.Fatalf("%s base prompt: %v", p.Case.ID, err)
			}
			sib := findControl(t, p, tc.ctrlID)
			if sib.SiblingPacket == nil {
				t.Fatalf("%s missing SiblingPacket", tc.ctrlID)
			}
			sibPrompt, err := basic.ParsePrompt(sib.SiblingPacket.Prompt)
			if err != nil {
				t.Fatalf("%s sibling prompt: %v", tc.ctrlID, err)
			}
			if sibPrompt.Question == basePrompt.Question {
				t.Fatalf("%s sibling question unchanged from base: %q", tc.ctrlID, sibPrompt.Question)
			}
			qLower := strings.ToLower(sibPrompt.Question)
			for _, tok := range tc.qMustHave {
				if !strings.Contains(sibPrompt.Question, tok) {
					t.Errorf("%s question %q missing required input fact %q", tc.ctrlID, sibPrompt.Question, tok)
				}
			}
			for _, bad := range tc.qMustNot {
				if strings.Contains(qLower, strings.ToLower(bad)) {
					t.Errorf("%s question %q contains stale/giveaway/leak token %q", tc.ctrlID, sibPrompt.Question, bad)
				}
			}

			ansStr := string(sib.Submission.Answer)
			for _, tok := range tc.ansMustHave {
				if !strings.Contains(ansStr, tok) {
					t.Errorf("%s answer missing %q", tc.ctrlID, tok)
				}
			}
			for _, bad := range tc.ansMustNot {
				if strings.Contains(ansStr, bad) {
					t.Errorf("%s answer retains stale token %q", tc.ctrlID, bad)
				}
			}

			truth, err := basic.EvaluateML(sibPrompt)
			if err != nil {
				t.Fatalf("%s EvaluateML: %v", tc.ctrlID, err)
			}
			ans, err := basic.DecodeAnswer(sib.Submission.Answer)
			if err != nil {
				t.Fatalf("%s DecodeAnswer: %v", tc.ctrlID, err)
			}
			if truth.Disposition != tc.wantDisp || ans.Disposition != tc.wantDisp {
				t.Fatalf("%s disposition mismatch: truth=%q ans=%q want=%q", tc.ctrlID, truth.Disposition, ans.Disposition, tc.wantDisp)
			}
			if tc.wantGrad != "" {
				wg, _ := basic.ParseBoundedRat(tc.wantGrad)
				wn, _ := basic.ParseBoundedRat(tc.wantNextW)
				if truth.Gradient.Cmp(wg) != 0 || truth.NextWeight.Cmp(wn) != 0 {
					t.Fatalf("%s SGD truth mismatch: grad=%s next=%s", tc.ctrlID, truth.Gradient.RatString(), truth.NextWeight.RatString())
				}
			}
			if tc.wantMean != "" {
				wm, _ := basic.ParseBoundedRat(tc.wantMean)
				if truth.JoinedMean.Cmp(wm) != 0 || truth.TotalSamples != tc.wantSamples {
					t.Fatalf("%s microbatch truth mismatch: mean=%s n=%d", tc.ctrlID, truth.JoinedMean.RatString(), truth.TotalSamples)
				}
			}
			if tc.wantDefectSet && (truth.DefectFound || ans.DefectFound || truth.FirstDivergentStep != 0) {
				t.Fatalf("%s expected no defect, got truth=%+v ans=%+v", tc.ctrlID, truth, ans)
			}
			if tc.wantAccBP != 0 && (truth.AccuracyBP != tc.wantAccBP || truth.MinorityRecallBP != tc.wantMinRecBP) {
				t.Fatalf("%s imbalance truth mismatch: acc=%d minRec=%d", tc.ctrlID, truth.AccuracyBP, truth.MinorityRecallBP)
			}

			grd, err := grader.Grade(wire.GradeInput{Packet: *sib.SiblingPacket, Oracle: p.Oracle, Submission: sib.Submission, Proofs: sib.Proofs})
			if err != nil || grd.Passed == nil || !*grd.Passed || grd.ScoreBP == nil || *grd.ScoreBP != wire.BasisPointsScale {
				t.Fatalf("%s grade failed: passed=%v score=%v err=%v", tc.ctrlID, grd.Passed, grd.ScoreBP, err)
			}
			gold := findControl(t, p, tc.goldID)
			goldSub := gold.Submission
			goldSub.Claims = []wire.Claim{}
			cross, err := grader.Grade(wire.GradeInput{Packet: *sib.SiblingPacket, Oracle: p.Oracle, Submission: goldSub})
			if err != nil || cross.Passed == nil || *cross.Passed {
				t.Fatalf("%s base gold must fail on sibling packet: passed=%v err=%v", tc.ctrlID, cross.Passed, err)
			}
		}
	})

	t.Run("HygieneNoInitNoNetworkNoExecNoProviderNames", func(t *testing.T) {
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		for _, ent := range entries {
			name := ent.Name()
			if ent.IsDir() {
				continue
			}
			if strings.HasSuffix(name, ".py") {
				t.Fatalf("forbidden python file %q", name)
			}
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(name, "_test.go") {
				lower := strings.ToLower(string(raw))
				for _, forbidden := range []string{"/" + "usr/local/google", "float64", "float32", "math.nan", "math.inf"} {
					if strings.Contains(lower, forbidden) {
						t.Fatalf("%s contains forbidden token %q", name, forbidden)
					}
				}
			}
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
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
