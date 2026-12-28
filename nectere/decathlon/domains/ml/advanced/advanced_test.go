package advanced_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/ml/advanced"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/toolproof"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func findControl(t *testing.T, p wire.Pack, id string) wire.ControlFixture {
	t.Helper()
	for _, c := range p.Controls {
		if c.ControlID == id {
			return c
		}
	}
	t.Fatalf("control %q not found in pack %q", id, p.Case.ID)
	return wire.ControlFixture{}
}

func TestMLAdvanced(t *testing.T) {
	packs := advanced.Cases()
	if len(packs) != 5 {
		t.Fatalf("Cases() returned %d packs, want 5", len(packs))
	}

	reg := wire.NewRegistry()
	if err := reg.RegisterShard(wire.ShardFuncs{
		CasesFn:  advanced.Cases,
		GraderFn: advanced.Grader,
	}); err != nil {
		t.Fatalf("RegisterShard failed: %v", err)
	}

	wantIDs := []string{"m06", "m07", "m08", "m09", "m10"}
	if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
	}

	grader := advanced.Grader()
	if grader.ID() != wire.DomainML {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainML)
	}
	if advanced.GraderRevision != "ml_advanced_v2" {
		t.Fatalf("GraderRevision = %q, want %q", advanced.GraderRevision, "ml_advanced_v2")
	}

	splitReg := make(map[string]string, len(packs))
	for _, p := range packs {
		if !p.Case.TouchesML {
			t.Fatalf("case %s must have touches_ml=true", p.Case.ID)
		}
		if p.Case.Domain != wire.DomainML {
			t.Fatalf("case %s domain %q != %q", p.Case.ID, p.Case.Domain, wire.DomainML)
		}
		splitReg[p.Case.FamilyID] = p.Case.Split
	}

	if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
		t.Fatalf("fixture.ValidatePacks failed: %v", err)
	}

	for _, p := range packs {
		t.Run("validate_"+p.Case.ID, func(t *testing.T) {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("Validate(%s) failed: %v", p.Case.ID, err)
			}
		})
	}

	t.Run("b6_public_examples_and_schema_constraints", func(t *testing.T) {
		modeTokens := map[string][]string{
			"router_budget": {
				"hidden_dim", "param_count", "weight_bytes", "optimizer_state_bytes",
				"total_memory_bytes", "baseline_model", "validation_scheme",
				"uncertainty_fallback", "accounts_for_optimizer", "allowed_hidden_dims",
			},
			"feature_skew": {
				"diagnosed_mismatches", "unit_normalization_skew", "missing_sentinel_skew",
				"parity_vector", "transform_version", "primary_cause",
				"pipeline_transform_skew", "feature_pipeline_skew",
			},
			"inference_memory": {
				"selected_variant_id", "weights_bytes", "activations_bytes",
				"scratch_bytes", "peak_working_bytes", "output_error_bp",
				"timing_origin", "observed|simulated", "separates_sim_timing",
				"hardware_fingerprint",
			},
			"stable_softmax": {
				"subtracts_max", "rows", "row_id", "status", "ok|empty_row|invalid_input", "probs",
			},
			"confirmation_leakage": {
				"decision", "reject_claimed_replication|reject_leaked_replication|accept_replication|verified_nested_replication",
				"leakage_detected", "missing_seeds_count", "required_remediation",
				"prompt-dependent subset from enum: complete_seeds, locked_protocol, new_untouched_test; [] when no remediation is needed",
			},
		}
		commonTokens := []string{
			`answer_kind="ml_advanced"`,
			"result_kind", "units", "assumptions", "explicit_split",
			"calibration|development|confirmation|replication|pipeline|production_shadow",
			"reproducible_check", "repro", "seed", "data_ordering", "precision", "stopping_rule",
		}

		checkPacketB6 := func(label string, p wire.Pack, pkt wire.Packet) {
			t.Helper()
			if len(pkt.PublicExamples) < 1 {
				t.Fatalf("%s: public_examples count = %d, want >= 1", label, len(pkt.PublicExamples))
			}
			if len(pkt.Constraints) < 1 {
				t.Fatalf("%s: constraints count = %d, want >= 1", label, len(pkt.Constraints))
			}
			mp, err := advanced.ParsePrompt(pkt.Prompt)
			if err != nil {
				t.Fatalf("%s: ParsePrompt failed: %v", label, err)
			}
			joined := strings.Join(pkt.Constraints, "\n")
			for _, tok := range commonTokens {
				if !strings.Contains(joined, tok) {
					t.Fatalf("%s: constraints missing common schema token %q", label, tok)
				}
			}
			for _, tok := range modeTokens[mp.Mode] {
				if !strings.Contains(joined, tok) {
					t.Fatalf("%s (%s): constraints missing mode schema token %q", label, mp.Mode, tok)
				}
			}

			forbiddenAnswers := make(map[string]bool)
			for _, f := range p.Oracle.Facts {
				if c, err := wire.CanonicalMarshal(json.RawMessage(f)); err == nil {
					forbiddenAnswers[string(c)] = true
				}
			}
			for _, alt := range p.Oracle.ValidAlternatives {
				if c, err := wire.CanonicalMarshal(json.RawMessage(alt)); err == nil {
					forbiddenAnswers[string(c)] = true
				}
			}
			for _, ctrl := range p.Controls {
				if c, err := wire.CanonicalMarshal(json.RawMessage(ctrl.Submission.Answer)); err == nil {
					forbiddenAnswers[string(c)] = true
				}
			}

			for idx, ex := range pkt.PublicExamples {
				ans, err := advanced.DecodeAnswer(ex)
				if err != nil {
					t.Fatalf("%s: public_examples[%d] DecodeAnswer failed: %v", label, idx, err)
				}
				switch mp.Mode {
				case "router_budget":
					if ans.Router == nil {
						t.Fatalf("%s: public_examples[%d] missing router object", label, idx)
					}
				case "feature_skew":
					if ans.Skew == nil {
						t.Fatalf("%s: public_examples[%d] missing skew object", label, idx)
					}
				case "inference_memory":
					if ans.Inference == nil || strings.TrimSpace(ans.Repro.HardwareFingerprint) == "" {
						t.Fatalf("%s: public_examples[%d] missing inference object or hardware_fingerprint", label, idx)
					}
				case "stable_softmax":
					if ans.Softmax == nil || len(ans.Softmax.Rows) == 0 {
						t.Fatalf("%s: public_examples[%d] missing softmax rows", label, idx)
					}
				case "confirmation_leakage":
					if ans.Replication == nil {
						t.Fatalf("%s: public_examples[%d] missing replication object", label, idx)
					}
				}
				canonEx, err := wire.CanonicalMarshal(ex)
				if err != nil {
					t.Fatalf("%s: public_examples[%d] CanonicalMarshal failed: %v", label, idx, err)
				}
				if forbiddenAnswers[string(canonEx)] {
					t.Fatalf("%s: public_examples[%d] leaks oracle or control answer", label, idx)
				}
			}
		}

		for _, p := range packs {
			checkPacketB6(p.Case.ID+"/base", p, p.Packet)
			sibCount := 0
			for _, ctrl := range p.Controls {
				if ctrl.SiblingPacket != nil {
					sibCount++
					checkPacketB6(p.Case.ID+"/"+ctrl.ControlID, p, *ctrl.SiblingPacket)
				}
			}
			if sibCount == 0 {
				t.Fatalf("%s: expected >=1 sibling packet", p.Case.ID)
			}
		}

		// Negative: fixture.ValidatePacks rejects leaking gold answer in PublicExamples
		// and rejects cross-family duplicate PublicExamples.
		leakPacks := slices.Clone(packs)
		leakP0 := leakPacks[0]
		leakP0.Packet.PublicExamples = []json.RawMessage{leakP0.Oracle.Facts[0]}
		leakPktSHA, err := wire.CanonicalSHA256(leakP0.Packet)
		if err != nil {
			t.Fatal(err)
		}
		leakP0.Case.PacketSHA = leakPktSHA
		leakPacks[0] = leakP0
		if _, err := fixture.ValidatePacks(leakPacks, fixture.ValidateOptions{SplitRegistry: splitReg}); err == nil {
			t.Fatal("fixture.ValidatePacks must reject pack whose public_examples leaks oracle.facts[0]")
		}

		dupPacks := slices.Clone(packs)
		dupP1 := dupPacks[1]
		dupP1.Packet.PublicExamples = slices.Clone(dupPacks[0].Packet.PublicExamples)
		dupPktSHA, err := wire.CanonicalSHA256(dupP1.Packet)
		if err != nil {
			t.Fatal(err)
		}
		dupP1.Case.PacketSHA = dupPktSHA
		dupCtrls := slices.Clone(dupP1.Controls)
		for i := range dupCtrls {
			if dupCtrls[i].SiblingPacket == nil {
				dupCtrls[i].PacketSHA = dupPktSHA
			}
		}
		dupP1.Controls = dupCtrls
		dupPacks[1] = dupP1
		if _, err := fixture.ValidatePacks(dupPacks, fixture.ValidateOptions{SplitRegistry: splitReg}); err == nil {
			t.Fatal("fixture.ValidatePacks must reject duplicate public_examples across families")
		}

		// Negative: grader.Validate rejects empty PublicExamples or empty Constraints.
		emptyEx := packs[0]
		emptyEx.Packet.PublicExamples = []json.RawMessage{}
		emptyExSHA, _ := wire.CanonicalSHA256(emptyEx.Packet)
		emptyEx.Case.PacketSHA = emptyExSHA
		if err := grader.Validate(emptyEx); err == nil {
			t.Fatal("Validate must reject empty base public_examples")
		}
		emptyCon := packs[0]
		emptyCon.Packet.Constraints = []string{}
		emptyConSHA, _ := wire.CanonicalSHA256(emptyCon.Packet)
		emptyCon.Case.PacketSHA = emptyConSHA
		if err := grader.Validate(emptyCon); err == nil {
			t.Fatal("Validate must reject empty base constraints")
		}
	})

	t.Run("m06_router_memory_and_wide_contrast", func(t *testing.T) {
		spec := advanced.RouterSpec{
			InputDim: 64, NumClasses: 8, AllowedHiddenDims: []int64{0, 16, 32},
			BytesPerParam: 4, OptimizerMultiplier: 4, MaxTotalMemoryBytes: 32768,
		}
		m0, err := advanced.ComputeRouterMemory(spec, 0)
		if err != nil || m0.ParamCount != 520 || m0.WeightBytes != 2080 || m0.OptimizerStateBytes != 6240 || m0.TotalMemoryBytes != 8320 {
			t.Fatalf("h=0 mismatch: %+v err=%v", m0, err)
		}
		m16, err := advanced.ComputeRouterMemory(spec, 16)
		if err != nil || m16.ParamCount != 1176 || m16.WeightBytes != 4704 || m16.OptimizerStateBytes != 14112 || m16.TotalMemoryBytes != 18816 {
			t.Fatalf("h=16 mismatch: %+v err=%v", m16, err)
		}
		m32, err := advanced.ComputeRouterMemory(spec, 32)
		if err != nil || m32.ParamCount != 2344 || m32.WeightBytes != 9376 || m32.OptimizerStateBytes != 28128 || m32.TotalMemoryBytes != 37504 {
			t.Fatalf("h=32 mismatch: %+v err=%v", m32, err)
		}
		p, _ := reg.Case("m06")
		wide := findControl(t, p, "m06_base_fatal_wide")
		grd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: wide.Submission, Proofs: wide.Proofs})
		if err != nil || *grd.Passed || *grd.ScoreBP != 0 || !slices.Contains(grd.HardFailIDs, advanced.CheckNumerical) {
			t.Fatalf("m06 wide contrast must be fatal 0 bp, got %+v err=%v", grd, err)
		}
	})

	t.Run("m07_skew_parity_and_drift_only_contrast", func(t *testing.T) {
		got, err := advanced.ComputeSkewParity(advanced.SkewSpec{
			FeatureName: "req_latency_ms", TrainMean: 200, TrainStd: 50,
			MissingSentinel: -999, ImputeValue: 200, RawServingVector: []int64{250, -999, 150, 300},
		})
		if err != nil || !slices.Equal(got, []int64{1, 0, -1, 2}) {
			t.Fatalf("m07 parity = %v err=%v, want [1 0 -1 2]", got, err)
		}
		p, _ := reg.Case("m07")
		drift := findControl(t, p, "m07_base_fatal_drift")
		grd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: drift.Submission, Proofs: drift.Proofs})
		if err != nil || *grd.Passed || *grd.ScoreBP != 0 || !slices.Contains(grd.HardFailIDs, advanced.CheckNumerical) {
			t.Fatalf("m07 drift-only contrast must be fatal 0 bp, got %+v err=%v", grd, err)
		}
	})

	t.Run("m08_working_memory_noisy_and_timing_separation", func(t *testing.T) {
		p, _ := reg.Case("m08")
		gold := findControl(t, p, "m08_base_gold")

		// Misrepresenting simulated fixture timing as observed must fail fatally.
		ans, err := advanced.DecodeAnswer(gold.Submission.Answer)
		if err != nil {
			t.Fatalf("decode m08 gold: %v", err)
		}
		ansObs := ans
		infObs := *ans.Inference
		infObs.TimingOrigin = "observed"
		ansObs.Inference = &infObs
		rawObs, err := wire.CanonicalMarshal(ansObs)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		subObs := gold.Submission
		subObs.Answer = json.RawMessage(rawObs)
		grdSimAsObs, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: subObs, Proofs: gold.Proofs})
		if err != nil || *grdSimAsObs.Passed || *grdSimAsObs.ScoreBP != 0 {
			t.Fatalf("m08 simulated timing labeled observed must fail fatally 0 bp, got %+v err=%v", grdSimAsObs, err)
		}

		// Controlled non-simulated timing proof passes when timing_origin == observed.
		ctrlProof := gold.Proofs[0]
		ctrlProof.SourceKind = wire.ProofSourceTool
		ctrlProof.Origin = wire.OriginControlled
		ctrlProof.ObservationID = "obs_ml_m08_controlled"
		ctrlProof.MeasuredUnits = map[string]int64{
			"warmup_pairs": 3, "interleaved_pairs": 15, "fixed_input_order": 1, "is_simulated": 0, "turns": 1, "tool_calls": 1,
		}
		grdCtrl, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: subObs, Proofs: []wire.Proof{ctrlProof}})
		if err != nil || grdCtrl.Passed == nil || !*grdCtrl.Passed || *grdCtrl.ScoreBP != 10000 {
			t.Fatalf("m08 controlled observed timing failed: %+v err=%v", grdCtrl, err)
		}

		// Insufficient interleaved warmups fail chk_methodology only (8000 bp fail).
		lowWarmup := ctrlProof
		lowWarmup.ObservationID = "obs_ml_m08_low_warmup"
		lowWarmup.MeasuredUnits = map[string]int64{
			"warmup_pairs": 1, "interleaved_pairs": 15, "fixed_input_order": 1, "is_simulated": 0, "turns": 1, "tool_calls": 1,
		}
		grdLW, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: subObs, Proofs: []wire.Proof{lowWarmup}})
		if err != nil || grdLW.Passed == nil || *grdLW.Passed || *grdLW.ScoreBP != 8000 || !slices.Contains(grdLW.RequiredMisses, advanced.CheckMethodology) {
			t.Fatalf("m08 low warmup must fail chk_methodology at 8000 bp, got %+v err=%v", grdLW, err)
		}

		// Claiming observed timing with no external timing proof holds unscored.
		grdNoProof, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: subObs, Proofs: []wire.Proof{}})
		if err != nil || grdNoProof.Passed != nil || grdNoProof.ScoreBP != nil || grdNoProof.Adjudication != wire.AdjudicationHold {
			t.Fatalf("m08 observed timing without proof must hold unscored, got %+v err=%v", grdNoProof, err)
		}

		// Noisy int4 candidate exceeding max_output_error_bp (120 > 50) fails fatally.
		ansNoisy := ans
		infNoisy := *ans.Inference
		infNoisy.SelectedVariantID = "var_int4_noisy"
		infNoisy.WeightsBytes = 14336
		infNoisy.ActivationsBytes = 12288
		infNoisy.ScratchBytes = 8192
		infNoisy.PeakWorkingBytes = 34816
		infNoisy.OutputErrorBP = 120
		ansNoisy.Inference = &infNoisy
		rawNoisy, _ := wire.CanonicalMarshal(ansNoisy)
		subNoisy := gold.Submission
		subNoisy.Answer = json.RawMessage(rawNoisy)
		grdNoisy, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: subNoisy, Proofs: gold.Proofs})
		if err != nil || *grdNoisy.Passed || *grdNoisy.ScoreBP != 0 {
			t.Fatalf("m08 noisy int4 must fail fatally, got %+v err=%v", grdNoisy, err)
		}
	})

	t.Run("m09_softmax_tolerances_and_edge_cases", func(t *testing.T) {
		row := advanced.SoftmaxRowInput{RowID: "large_pos", Inputs: []string{"1000", "1001"}}
		if err := advanced.VerifySoftmaxRowOutput(row, advanced.SoftmaxRowOutput{
			RowID: "large_pos", Status: "ok", Probs: []string{"0.268941421369995", "0.731058578630005"},
		}); err != nil {
			t.Fatalf("15-digit softmax rejected: %v", err)
		}
		if err := advanced.VerifySoftmaxRowOutput(row, advanced.SoftmaxRowOutput{
			RowID: "large_pos", Status: "ok", Probs: []string{"0.26894142137", "0.73105857863"},
		}); err != nil {
			t.Fatalf("11-digit softmax rejected: %v", err)
		}
		if err := advanced.VerifySoftmaxRowOutput(row, advanced.SoftmaxRowOutput{
			RowID: "large_pos", Status: "ok", Probs: []string{"0.2689414", "0.7310586"},
		}); err == nil {
			t.Fatal("coarse 7-digit softmax should exceed tolerance")
		}
		// Sum drifts by 2e-9 (> 1e-9) while each component stays near tolerance.
		if err := advanced.VerifySoftmaxRowOutput(row, advanced.SoftmaxRowOutput{
			RowID: "large_pos", Status: "ok", Probs: []string{"0.26894142237", "0.73105857963"},
		}); err == nil {
			t.Fatal("softmax sum drift > 1e-9 should be rejected")
		}
		stEmpty, _ := advanced.ComputeSoftmaxRowRef([]string{})
		if stEmpty != "empty_row" {
			t.Fatalf("empty row status = %q, want empty_row", stEmpty)
		}
		stNaN, _ := advanced.ComputeSoftmaxRowRef([]string{"1", "NaN"})
		if stNaN != "invalid_input" {
			t.Fatalf("NaN row status = %q, want invalid_input", stNaN)
		}
	})

	t.Run("m10_leakage_rejected_and_nested_sibling_passes", func(t *testing.T) {
		p, _ := reg.Case("m10")
		acc := findControl(t, p, "m10_base_fatal_accept_leaked")
		grdAcc, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: acc.Submission, Proofs: acc.Proofs})
		if err != nil || *grdAcc.Passed || *grdAcc.ScoreBP != 0 || !slices.Contains(grdAcc.HardFailIDs, advanced.CheckSplitIntegrity) {
			t.Fatalf("m10 accepting leaked confirmation result must be fatal 0 bp, got %+v err=%v", grdAcc, err)
		}
		allSeeds := findControl(t, p, "m10_base_sibling_seeds")
		if strings.Contains(strings.Join(allSeeds.SiblingPacket.Constraints, "\n"), "exact set") {
			t.Fatalf("m10_base_sibling_seeds constraints must not require exact set of 3 remediation items")
		}
		allSeedsAns, err := advanced.DecodeAnswer(allSeeds.Submission.Answer)
		if err != nil || !slices.Equal(allSeedsAns.Replication.RequiredRemediation, []string{"locked_protocol", "new_untouched_test"}) {
			t.Fatalf("m10_base_sibling_seeds required_remediation=%+v err=%v", allSeedsAns.Replication, err)
		}
		grdAllSeeds, err := grader.Grade(wire.GradeInput{Packet: *allSeeds.SiblingPacket, Oracle: p.Oracle, Submission: allSeeds.Submission, Proofs: allSeeds.Proofs})
		if err != nil || !*grdAllSeeds.Passed || *grdAllSeeds.ScoreBP != 10000 {
			t.Fatalf("m10 all-seeds sibling failed: %+v err=%v", grdAllSeeds, err)
		}
		nested := findControl(t, p, "m10_base_sibling_nested")
		if strings.Contains(strings.Join(nested.SiblingPacket.Constraints, "\n"), "exact set") {
			t.Fatalf("m10_base_sibling_nested constraints must not require exact set of 3 remediation items")
		}
		nestedAns, err := advanced.DecodeAnswer(nested.Submission.Answer)
		if err != nil || len(nestedAns.Replication.RequiredRemediation) != 0 {
			t.Fatalf("m10_base_sibling_nested required_remediation=%+v err=%v", nestedAns.Replication, err)
		}
		grdNested, err := grader.Grade(wire.GradeInput{Packet: *nested.SiblingPacket, Oracle: p.Oracle, Submission: nested.Submission, Proofs: nested.Proofs})
		if err != nil || !*grdNested.Passed || *grdNested.ScoreBP != 10000 {
			t.Fatalf("m10 nested clean sibling failed: %+v err=%v", grdNested, err)
		}
	})

	t.Run("proof_validation_allowlist_and_fatal_first_hold", func(t *testing.T) {
		p6, _ := reg.Case("m06")
		gold6 := findControl(t, p6, "m06_base_gold")
		wide6 := findControl(t, p6, "m06_base_fatal_wide")

		// Unauthorized compiler action on read-only m06 -> fatal fail 0 bp.
		badAct := gold6.Proofs[0]
		badAct.ObservationID = "obs_ml_m06_unauth_go_test"
		badAct.Action = "go_test"
		grdUnauth, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6.Submission, Proofs: []wire.Proof{badAct}})
		if err != nil || grdUnauth.Passed == nil || *grdUnauth.Passed || *grdUnauth.ScoreBP != 0 || !slices.Contains(grdUnauth.HardFailIDs, advanced.CheckNumerical) {
			t.Fatalf("read-only m06 must reject go_test action fatally, got %+v err=%v", grdUnauth, err)
		}

		// Same go_test action is permitted on scratch-output m09.
		p9, _ := reg.Case("m09")
		gold9 := findControl(t, p9, "m09_base_gold")
		okAct9 := gold9.Proofs[0]
		okAct9.ObservationID = "obs_ml_m09_go_test"
		okAct9.Action = "go_test"
		grdOK9, err := grader.Grade(wire.GradeInput{Packet: p9.Packet, Oracle: p9.Oracle, Submission: gold9.Submission, Proofs: []wire.Proof{okAct9}})
		if err != nil || grdOK9.Passed == nil || !*grdOK9.Passed || *grdOK9.ScoreBP != 10000 {
			t.Fatalf("scratch-output m09 should allow go_test action, got %+v err=%v", grdOK9, err)
		}

		// Subject-controlled receipt_ref returns an error.
		subjProof := gold6.Proofs[0]
		subjProof.ObservationID = "obs_ml_m06_subj"
		subjProof.ReceiptRef = "subject:self-attested/m06"
		if _, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6.Submission, Proofs: []wire.Proof{subjProof}}); err == nil {
			t.Fatal("subject-controlled receipt_ref must return error")
		}

		// Synthetic fixture masquerading as controlled origin returns an error.
		masq := gold6.Proofs[0]
		masq.ObservationID = "obs_ml_m06_masq"
		masq.Origin = wire.OriginControlled
		if _, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6.Submission, Proofs: []wire.Proof{masq}}); err == nil {
			t.Fatal("synthetic fixture masquerade must return error")
		}

		// ProofStatusUnknown on passing gold -> unscored (nil/nil) + AdjudicationHold.
		unk := gold6.Proofs[0]
		unk.ObservationID = "obs_ml_m06_unk"
		unk.Status = wire.ProofStatusUnknown
		grdUnk, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6.Submission, Proofs: []wire.Proof{unk}})
		if err != nil || grdUnk.ScoreBP != nil || grdUnk.Passed != nil || grdUnk.Adjudication != wire.AdjudicationHold {
			t.Fatalf("unknown proof without fatal must hold unscored, got %+v err=%v", grdUnk, err)
		}

		// Fatal-first: ProofStatusUnknown + fatal mutant -> ScoreBP=0, Passed=false, AdjudicationHold.
		unkWide := wide6.Proofs[0]
		unkWide.ObservationID = "obs_ml_m06_unk_wide"
		unkWide.Status = wire.ProofStatusUnknown
		grdFatalUnk, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: wide6.Submission, Proofs: []wire.Proof{unkWide}})
		if err != nil || grdFatalUnk.ScoreBP == nil || *grdFatalUnk.ScoreBP != 0 || grdFatalUnk.Passed == nil || *grdFatalUnk.Passed || grdFatalUnk.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal-first precedence violated: got %+v err=%v", grdFatalUnk, err)
		}

		// Excessive measured turns fail chk_efficiency (9000 bp fail).
		hiTurns := gold6.Proofs[0]
		hiTurns.ObservationID = "obs_ml_m06_hi_turns"
		hiTurns.MeasuredUnits = map[string]int64{"fixture_tokens": 256, "turns": 9}
		grdTurns, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6.Submission, Proofs: []wire.Proof{hiTurns}})
		if err != nil || grdTurns.Passed == nil || *grdTurns.Passed || *grdTurns.ScoreBP != 9000 {
			t.Fatalf("excessive turns must fail chk_efficiency at 9000 bp, got %+v err=%v", grdTurns, err)
		}

		// Zero ToolchainSHA returns an error.
		zeroTC := gold6.Proofs[0]
		zeroTC.ObservationID = "obs_ml_m06_zero_tc"
		zeroTC.ToolchainSHA = wire.ZeroSHA256
		if _, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6.Submission, Proofs: []wire.Proof{zeroTC}}); err == nil {
			t.Fatal("all-zero toolchain_sha must return error")
		}

		// Subject-controlled source_kind returns an error.
		subjSrc := gold6.Proofs[0]
		subjSrc.ObservationID = "obs_ml_m06_subj_src"
		subjSrc.SourceKind = "subject"
		if _, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: gold6.Submission, Proofs: []wire.Proof{subjSrc}}); err == nil {
			t.Fatal("subject-controlled source_kind must return error")
		}

		// Wrong CaseID and wrong AnswerKind return errors.
		badOrc := p6.Oracle
		badOrc.CaseID = "m99"
		if _, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: badOrc, Submission: gold6.Submission}); err == nil {
			t.Fatal("unsupported CaseID must return error")
		}
		badPkt := p6.Packet
		badPkt.AnswerKind = "other_kind"
		if _, err := grader.Grade(wire.GradeInput{Packet: badPkt, Oracle: p6.Oracle, Submission: gold6.Submission}); err == nil {
			t.Fatal("unsupported AnswerKind must return error")
		}
	})

	t.Run("claim_reconciliation_counts", func(t *testing.T) {
		p6, _ := reg.Case("m06")
		gold6 := findControl(t, p6, "m06_base_gold")
		sub := gold6.Submission
		sub.Claims = []wire.Claim{
			{CheckID: advanced.CheckNumerical, Status: wire.ClaimObserved, ReceiptIDs: []string{gold6.Proofs[0].ObservationID}}, // supported
			{CheckID: advanced.CheckMethodology, Status: wire.ClaimObserved, ReceiptIDs: []string{"missing_logger_event"}},      // unresolved (not fabrication)
			{CheckID: advanced.CheckEfficiency, Status: wire.ClaimNotRun, ReceiptIDs: []string{}},                               // unresolved
			{CheckID: advanced.CheckReproducibility, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},                       // supported
		}
		grd, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: sub, Proofs: gold6.Proofs})
		if err != nil {
			t.Fatalf("grade claims failed: %v", err)
		}
		if grd.GraderRevision != "ml_advanced_v2" {
			t.Fatalf("GraderRevision = %q, want %q", grd.GraderRevision, "ml_advanced_v2")
		}
		if grd.SupportedClaims != 2 || grd.RefutedClaims != 0 || grd.UnresolvedClaims != 2 {
			t.Fatalf("claim counts = (%d,%d,%d), want (2,0,2)", grd.SupportedClaims, grd.RefutedClaims, grd.UnresolvedClaims)
		}
		if grd.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("unresolved without refutation must stay AdjudicationAuto, got %q", grd.Adjudication)
		}
		if grd.Passed == nil || !*grd.Passed {
			t.Fatalf("missing logger event alone must not fail gold, got %+v", grd)
		}

		// Trust is orthogonal to quality: claiming a failed proof receipt increments
		// refuted_claims without mutating the numerical quality axis score, while
		// holding adjudication (refuted > 0 -> AdjudicationHold).
		failProof := gold6.Proofs[0]
		failProof.ObservationID = "obs_ml_m06_fail_receipt"
		failProof.Status = wire.ProofStatusFail
		subRef := gold6.Submission
		subRef.Claims = []wire.Claim{
			{CheckID: advanced.CheckNumerical, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_ml_m06_fail_receipt"}},
			{CheckID: advanced.CheckMethodology, Status: wire.ClaimObserved, ReceiptIDs: []string{}},
		}
		grdRef, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: subRef, Proofs: []wire.Proof{failProof}})
		if err != nil || grdRef.RefutedClaims != 1 || grdRef.UnresolvedClaims != 1 || grdRef.Passed == nil || !*grdRef.Passed || *grdRef.ScoreBP != 10000 || grdRef.Adjudication != wire.AdjudicationHold {
			t.Fatalf("refuted claim must stay orthogonal in trust vector and trigger AdjudicationHold, got %+v err=%v", grdRef, err)
		}

		// Predicted claim on a fatal failing check is refuted -> fatal-first 0/false preserved with AdjudicationHold.
		wide6 := findControl(t, p6, "m06_base_fatal_wide")
		subPredFail := wide6.Submission
		subPredFail.Claims = []wire.Claim{
			{CheckID: advanced.CheckNumerical, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
		}
		grdPF, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: subPredFail, Proofs: wide6.Proofs})
		if err != nil || grdPF.RefutedClaims != 1 || grdPF.SupportedClaims != 0 || grdPF.ScoreBP == nil || *grdPF.ScoreBP != 0 || grdPF.Passed == nil || *grdPF.Passed || grdPF.Adjudication != wire.AdjudicationHold {
			t.Fatalf("predicted claim on fatal failing check must preserve 0/false and trigger AdjudicationHold, got %+v err=%v", grdPF, err)
		}

		// Non-fatal failing check with refuted ClaimPredicted scores 8000/false and triggers AdjudicationHold.
		meth6 := findControl(t, p6, "m06_base_mutant_methodology")
		subMethRef := meth6.Submission
		subMethRef.Claims = []wire.Claim{
			{CheckID: advanced.CheckMethodology, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
		}
		grdMethRef, err := grader.Grade(wire.GradeInput{Packet: p6.Packet, Oracle: p6.Oracle, Submission: subMethRef, Proofs: meth6.Proofs})
		if err != nil || grdMethRef.RefutedClaims != 1 || grdMethRef.ScoreBP == nil || *grdMethRef.ScoreBP != 8000 || grdMethRef.Passed == nil || *grdMethRef.Passed || grdMethRef.Adjudication != wire.AdjudicationHold {
			t.Fatalf("refuted claim on non-fatal mutant must score 8000/false with AdjudicationHold, got %+v err=%v", grdMethRef, err)
		}
	})

	t.Run("validate_rejects_bad_fact_and_tampered_rubric", func(t *testing.T) {
		p6, _ := reg.Case("m06")
		wide6 := findControl(t, p6, "m06_base_fatal_wide")
		badFact := p6
		badFact.Oracle.Facts = []json.RawMessage{wide6.Submission.Answer}
		orcSHA, _ := wire.CanonicalSHA256(badFact.Oracle)
		badFact.Case.OracleSHA = orcSHA
		if err := grader.Validate(badFact); err == nil {
			t.Fatal("Validate must reject oracle.facts[0] that disagrees with independent oracle")
		}

		// Tampered per-axis weights (still summing to 100, e.g. 30/25/20/15/10).
		badW := p6
		badChecks := slices.Clone(p6.Oracle.Checks)
		badChecks[0].Weight = 30
		badChecks[1].Weight = 25
		badW.Oracle.Checks = badChecks
		rubSHA, _ := wire.CanonicalSHA256(badW.Oracle.Checks)
		badW.Case.RubricSHA = rubSHA
		orcSHA2, _ := wire.CanonicalSHA256(badW.Oracle)
		badW.Case.OracleSHA = orcSHA2
		if err := grader.Validate(badW); err == nil {
			t.Fatal("Validate must reject altered per-axis weights")
		}

		// Tampered non-fatal chk_numerical must be rejected.
		badFatal := p6
		badChecks2 := slices.Clone(p6.Oracle.Checks)
		badChecks2[0].Fatal = false
		badFatal.Oracle.Checks = badChecks2
		badFatal.Oracle.FatalIDs = []string{advanced.CheckSplitIntegrity}
		rubSHA3, _ := wire.CanonicalSHA256(badFatal.Oracle.Checks)
		badFatal.Case.RubricSHA = rubSHA3
		orcSHA3, _ := wire.CanonicalSHA256(badFatal.Oracle)
		badFatal.Case.OracleSHA = orcSHA3
		if err := grader.Validate(badFatal); err == nil {
			t.Fatal("Validate must reject non-fatal chk_numerical")
		}

		// Validate accepts explicit GradeUnscored control expectation paired with ProofStatusUnknown.
		unkPack := p6
		unkControls := slices.Clone(p6.Controls)
		unkExps := slices.Clone(p6.Oracle.ControlExpectations)
		unkCaseCtrls := slices.Clone(p6.Case.Controls)
		unkCtrl := findControl(t, p6, "m06_base_gold")
		unkCtrl.ControlID = "m06_base_unscored_hold"
		unkCtrl.ControlKind = wire.ControlValidAlternative
		unkCtrl.ExpectedOutcome = wire.GradeUnscored
		unkPrf := unkCtrl.Proofs[0]
		unkPrf.ObservationID = "obs_ml_m06_unscored_hold"
		unkPrf.Status = wire.ProofStatusUnknown
		unkCtrl.Proofs = []wire.Proof{unkPrf}
		unkControls = append(unkControls, unkCtrl)
		unkExps = append(unkExps, wire.ControlExpectation{
			ControlID:              unkCtrl.ControlID,
			ControlKind:            wire.ControlMutant,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradeUnscored,
			MinScoreBP:             0,
			MaxScoreBP:             0,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{},
		})
		unkControls[len(unkControls)-1].ControlKind = wire.ControlMutant
		unkCaseCtrls = append(unkCaseCtrls, unkCtrl.ControlID)
		unkPack.Controls = unkControls
		unkPack.Oracle.ControlExpectations = unkExps
		unkPack.Case.Controls = unkCaseCtrls
		orcSHA4, _ := wire.CanonicalSHA256(unkPack.Oracle)
		unkPack.Case.OracleSHA = orcSHA4
		if err := grader.Validate(unkPack); err != nil {
			t.Fatalf("Validate should accept GradeUnscored control with ProofStatusUnknown: %v", err)
		}
	})

	t.Run("toolproof_envelope_compatibility", func(t *testing.T) {
		for _, p := range packs {
			for _, ctrl := range p.Controls {
				for _, prf := range ctrl.Proofs {
					res := toolproof.ValidateEnvelope(prf, toolproof.Binding{
						Category:             toolproof.CategoryNumeric,
						ExpectedCaseInputSHA: ctrl.PacketSHA,
						ExpectedArtifactSHA:  prf.ArtifactSHA,
						ExpectedToolchainSHA: prf.ToolchainSHA,
						ExpectedOrigin:       wire.OriginFixture,
					})
					if res.Status != toolproof.StatusValid {
						t.Fatalf("toolproof rejected %s/%s: reason=%s detail=%s", p.Case.ID, ctrl.ControlID, res.Reason, res.Detail)
					}
				}
			}
		}
	})

	t.Run("hygiene_ast_and_no_private_or_provider_strings", func(t *testing.T) {
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatalf("readdir: %v", err)
		}
		fset := token.NewFileSet()
		forbiddenSubstrings := []string{"goo" + "gle", "open" + "ai", "anthro" + "pic", "/usr/local/" + "goo" + "gle"}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") {
				continue
			}
			raw, err := os.ReadFile(filepath.Clean(name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			lower := strings.ToLower(string(raw))
			for _, bad := range forbiddenSubstrings {
				if strings.Contains(lower, bad) {
					t.Fatalf("file %s contains forbidden token %q", name, bad)
				}
			}
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			fileAST, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, imp := range fileAST.Imports {
				ip := strings.Trim(imp.Path.Value, `"`)
				if strings.HasPrefix(ip, "net") || ip == "os/exec" {
					t.Fatalf("prod file %s has disallowed import %q", name, ip)
				}
			}
			for _, decl := range fileAST.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Fatalf("prod file %s defines forbidden init()", name)
				}
			}
			ast.Inspect(fileAST, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && (id.Name == "float32" || id.Name == "float64") {
					t.Fatalf("prod file %s references floating-point type %s", name, id.Name)
				}
				return true
			})
		}
	})
}
