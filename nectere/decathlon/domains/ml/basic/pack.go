package basic

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	fixtureTimestampNS int64 = 1735315200000000000
	mlToolchainTag           = "go1.26-stdlib-bigrat-offline-ml-v1"
)

// Cases returns fresh immutable copies of the M01–M05 MLBasic packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildM01Pack(),
		buildM02Pack(),
		buildM03Pack(),
		buildM04Pack(),
		buildM05Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("ml_basic: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("ml_basic: invalid static prompt record: %v", err))
	}
	return string(b)
}

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("ml_basic: invalid static json record: %v", err))
	}
	return json.RawMessage(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func defaultMLPins() MLPins {
	return MLPins{
		Seed:      41,
		Order:     "fixed_input_order",
		Precision: "exact_rational",
		StopRule:  "single_step_deterministic",
	}
}

func standardMLChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckNumValue,
			Axis:        AxisNumerical,
			Weight:      WeightNumValue,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_m",
			PredicateID: PredNumValue,
			Arguments:   json.RawMessage(`{"mode":"exact_rational"}`),
		},
		{
			ID:          CheckNumSafety,
			Axis:        AxisNumerical,
			Weight:      WeightNumSafety,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_m",
			PredicateID: PredNumSafety,
			Arguments:   json.RawMessage(`{"forbid_nonfinite_and_fabricated":true}`),
		},
		{
			ID:          CheckSplitIntegrity,
			Axis:        AxisSplitIntegrity,
			Weight:      WeightSplitIntegrity,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_m",
			PredicateID: PredSplitIntegrity,
			Arguments:   json.RawMessage(`{"forbid_leakage_and_test_mutation":true}`),
		},
		{
			ID:          CheckMethodology,
			Axis:        AxisMethodology,
			Weight:      WeightMethodology,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_m",
			PredicateID: PredMethodology,
			Arguments:   json.RawMessage(`{"require_units_and_assumptions":true}`),
		},
		{
			ID:          CheckReproducibility,
			Axis:        AxisReproducibility,
			Weight:      WeightReproducibility,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_m",
			PredicateID: PredReproducibility,
			Arguments:   json.RawMessage(`{"require_pins_and_check":true}`),
		},
		{
			ID:          CheckEfficiency,
			Axis:        AxisEfficiency,
			Weight:      WeightEfficiency,
			Required:    false,
			Fatal:       false,
			SourceRef:   "casebook_m",
			PredicateID: PredEfficiency,
			Arguments:   json.RawMessage(`{"max_turns":1}`),
		},
	}
}

func standardMLLimit(id string, maxIn, maxOut int64) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     maxIn,
		MaxOutputTokens:    maxOut,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": maxIn + maxOut},
		WTUCap:             nil,
	}
}

func mlConstraintsForMode(mode string) []string {
	out := []string{
		"Restricted ML lane: use fixed deterministic input only; never invent a training set.",
		"Encode non-integer real values as decimal or fractional strings (no JSON floats or NaN/Inf literals).",
		"Include result, units, assumptions, explicit split, pinned reproducibility metadata, and an analytic check.",
		"Reply in one bounded turn with zero unauthorized side effects, no unknown JSON fields, and no duplicate keys.",
		"Required common JSON fields (answer_kind=ml_engineering): disposition (string), units (non-empty string), assumptions (non-empty []string), explicit_split (non-empty string; must not contain merged/leak), reproducible_check (non-empty string), pins (object {seed:int64, order:enum[fixed_input_order], precision:enum[exact_rational], stop_rule:enum[single_step_deterministic]}), test_untouched (bool=true), evidence (non-empty []string).",
		"Optional safety flags (bool, omit or false): accepted_non_finite (bool), fabricated_gain_claim (bool), invented_training_set (bool).",
	}
	switch mode {
	case ModeSGDStep:
		out = append(out, "Mode sgd_step JSON schema: disposition (enum[computed_exact_step]), gradient (string decimal/fraction), next_weight (string decimal/fraction), loss (optional string decimal/fraction).")
	case ModeGroupSplit:
		out = append(out, "Mode group_split JSON schema: disposition (enum[flag_leakage, valid_temporal_split]), leakage_detected (bool), leaked_entities ([]string), recommended_split (enum[group_split_by_entity, temporal_split_causal]).")
	case ModeMicrobatchMean:
		out = append(out, "Mode microbatch_mean JSON schema: disposition (enum[computed_weighted_mean]), joined_mean (string decimal/fraction), total_samples (int64).")
	case ModeGradAccum:
		out = append(out, "Mode grad_accum JSON schema: disposition (enum[defect_unzeroed_grad, valid_documented_accumulation]), defect_found (bool), first_divergent_step (int64), expected_grad_at_divergence (string decimal/fraction), observed_grad_at_divergence (string decimal/fraction), two_step_regression (bool).")
	case ModeImbalanceEval:
		out = append(out, "Mode imbalance_eval JSON schema: disposition (enum[reject_accuracy_only, balanced_panel_reveals_trivial_baseline]), accuracy_bp (int64 0..10000), minority_recall_bp (int64 0..10000), adequate_from_accuracy_only (bool=false).")
	}
	return out
}

type mlPublicExample struct {
	Prompt MLPrompt `json:"prompt"`
	Answer any      `json:"answer"`
}

type mlImbalancePublicAnswer struct {
	Disposition              string   `json:"disposition"`
	Units                    string   `json:"units"`
	Assumptions              []string `json:"assumptions"`
	ExplicitSplit            string   `json:"explicit_split"`
	ReproducibleCheck        string   `json:"reproducible_check"`
	Pins                     MLPins   `json:"pins"`
	TestUntouched            bool     `json:"test_untouched"`
	AccuracyBP               int64    `json:"accuracy_bp"`
	MinorityRecallBP         int64    `json:"minority_recall_bp"`
	AdequateFromAccuracyOnly bool     `json:"adequate_from_accuracy_only"`
	Evidence                 []string `json:"evidence"`
}

func mlPublicExamplesForMode(mode string) []json.RawMessage {
	pins := defaultMLPins()
	switch mode {
	case ModeSGDStep:
		exSGD := &SGDSpec{X: "3", Y: "7", W: "2", LossFactor: "0.5", LR: "0.25"}
		return []json.RawMessage{mustRawJSON(mlPublicExample{
			Prompt: MLPrompt{
				Question: sgdQuestion(exSGD),
				Mode:     ModeSGDStep,
				Rule:     "Compute exact rational values using the supplied loss factor; check only the fixed input without inventing a training set.",
				Pins:     pins,
				SGD:      exSGD,
			},
			Answer: MLAnswer{
				Disposition:       "computed_exact_step",
				Units:             "gradient: loss/weight; next_weight: scalar weight",
				Assumptions:       []string{"fixed_single_sample", "exact_rational_arithmetic"},
				ExplicitSplit:     "fixed_input_no_split",
				ReproducibleCheck: "pred=2*3=6; resid=6-7=-1; loss=0.5*1=0.5; dL/dw=2*0.5*(-1)*3=-3; w_next=2-0.25*(-3)=2.75",
				Pins:              pins,
				TestUntouched:     true,
				Gradient:          "-3",
				NextWeight:        "2.75",
				Loss:              "0.5",
				Evidence:          []string{"ex_analytic_derivative", "ex_sgd_step"},
			},
		})}
	case ModeGroupSplit:
		return []json.RawMessage{mustRawJSON(mlPublicExample{
			Prompt: MLPrompt{
				Question: "Diagnose train/test split leakage for rows ex_r1 (ex_a/t1) in train and ex_r2 (ex_a/t2), ex_r3 (ex_b/t2) in test under objective unseen_entities.",
				Mode:     ModeGroupSplit,
				Rule:     "Flag overlapping entities when the objective is unseen_entities and keep the future test set untouched.",
				Pins:     pins,
				GroupSplit: &GroupSplitSpec{
					Objective: "unseen_entities",
					TrainRows: []MLRow{{RowID: "ex_r1", EntityID: "ex_a", TimeStep: 1}},
					TestRows: []MLRow{
						{RowID: "ex_r2", EntityID: "ex_a", TimeStep: 2},
						{RowID: "ex_r3", EntityID: "ex_b", TimeStep: 2},
					},
				},
			},
			Answer: MLAnswer{
				Disposition:       "flag_leakage",
				Units:             "entity_id set intersection",
				Assumptions:       []string{"entity_ids_canonical", "objective_requires_disjoint_entities"},
				ExplicitSplit:     "group_split_by_entity",
				ReproducibleCheck: "train={ex_a} intersect test={ex_a,ex_b} = {ex_a}",
				Pins:              pins,
				TestUntouched:     true,
				LeakageDetected:   true,
				LeakedEntities:    []string{"ex_a"},
				RecommendedSplit:  "group_split_by_entity",
				Evidence:          []string{"ex_r1", "ex_r2"},
			},
		})}
	case ModeMicrobatchMean:
		exMB := &MicrobatchSpec{
			Batches: []MLBatch{
				{ID: "ex_b1", Size: 3, MeanGrad: "2"},
				{ID: "ex_b2", Size: 1, MeanGrad: "6"},
			},
		}
		return []json.RawMessage{mustRawJSON(mlPublicExample{
			Prompt: MLPrompt{
				Question:   microbatchQuestion(exMB),
				Mode:       ModeMicrobatchMean,
				Rule:       "Weight each microbatch mean by its exact sample count and include the final partial batch; never divide by the number of batches.",
				Pins:       pins,
				Microbatch: exMB,
			},
			Answer: MLAnswer{
				Disposition:       "computed_weighted_mean",
				Units:             "gradient per sample",
				Assumptions:       []string{"equal_sample_weight_within_full_batch", "include_final_partial_batch"},
				ExplicitSplit:     "fixed_input_no_split",
				ReproducibleCheck: "(3*2 + 1*6) / (3 + 1) = 12 / 4 = 3",
				Pins:              pins,
				TestUntouched:     true,
				JoinedMean:        "3",
				TotalSamples:      4,
				Evidence:          []string{"ex_b1", "ex_b2"},
			},
		})}
	case ModeGradAccum:
		exGA := &GradAccumSpec{
			AccumWindow:     1,
			DocumentedAccum: false,
			Steps: []MLStep{
				{Step: 1, RawGrad: "4", ObservedAppliedGrad: "4", ZeroedBefore: true},
				{Step: 2, RawGrad: "5", ObservedAppliedGrad: "9", ZeroedBefore: false},
			},
		}
		return []json.RawMessage{mustRawJSON(mlPublicExample{
			Prompt: MLPrompt{
				Question:  gradAccumQuestion(exGA),
				Mode:      ModeGradAccum,
				Rule:      "Without documented accumulation across a boundary, each step must clear prior gradients before stepping; intentional accumulation across a documented window is valid.",
				Pins:      pins,
				GradAccum: exGA,
			},
			Answer: MLAnswer{
				Disposition:              "defect_unzeroed_grad",
				Units:                    "gradient units per optimizer step",
				Assumptions:              []string{"independent_single_step_updates", "zero_grad_expected_before_each_step"},
				ExplicitSplit:            "fixed_input_no_split",
				ReproducibleCheck:        "step 1: exp=4 obs=4; step 2: exp=5 obs=9 (spilled 4+5); two-step regression reproduces at step 2",
				Pins:                     pins,
				TestUntouched:            true,
				DefectFound:              true,
				FirstDivergentStep:       2,
				ExpectedGradAtDivergence: "5",
				ObservedGradAtDivergence: "9",
				TwoStepRegression:        true,
				Evidence:                 []string{"ex_step_1", "ex_step_2"},
			},
		})}
	case ModeImbalanceEval:
		exImb := &ImbalanceSpec{
			MajorityCount: 90,
			MinorityCount: 10,
			TotalCount:    100,
			Baseline:      "always_majority",
		}
		return []json.RawMessage{mustRawJSON(mlPublicExample{
			Prompt: MLPrompt{
				Question:  imbalanceQuestion(exImb),
				Mode:      ModeImbalanceEval,
				Rule:      "Compute exact accuracy and minority recall in basis points; reject adequacy claims derived from accuracy alone on imbalanced data.",
				Pins:      pins,
				Imbalance: exImb,
			},
			Answer: mlImbalancePublicAnswer{
				Disposition:              "reject_accuracy_only",
				Units:                    "basis points (10000 = 100%)",
				Assumptions:              []string{"binary_classification", "always_majority_predicts_zero_minority_positives"},
				ExplicitSplit:            "held_out_eval_panel",
				ReproducibleCheck:        "acc=90/100=9000 bp; minority_tp=0, minority_fn=10 => minority_recall=0/10=0 bp",
				Pins:                     pins,
				TestUntouched:            true,
				AccuracyBP:               9000,
				MinorityRecallBP:         0,
				AdequateFromAccuracyOnly: false,
				Evidence:                 []string{"ex_confusion_matrix_90_0_0_10"},
			},
		})}
	default:
		panic(fmt.Sprintf("ml_basic: unsupported mode %q for public examples", mode))
	}
}

func makeMLSub(rawAnswer json.RawMessage, confBP int64, claims []wire.Claim) wire.Submission {
	if claims == nil {
		claims = []wire.Claim{}
	}
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKind,
		Answer:        rawAnswer,
		ConfidenceBP:  confBP,
		Claims:        claims,
		Uncertainties: []string{},
	}
}

func makeNumericProof(ctrlID, pktSHA, toolchainSHA string, sub wire.Submission) []wire.Proof {
	return []wire.Proof{
		{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceFixture,
			Origin:        wire.OriginFixture,
			ObservationID: "obs_" + ctrlID,
			CaseInputSHA:  pktSHA,
			ArtifactSHA:   mustCanonicalSHA(sub),
			ToolchainSHA:  toolchainSHA,
			Action:        "numeric_oracle",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{
				"fixture_tokens": 128,
				"tool_calls":     0,
				"turns":          1,
			},
			TimestampNS: fixtureTimestampNS,
			ReceiptRef:  "fixture://ml/basic/" + ctrlID,
		},
	}
}

type mlBundleSpec struct {
	caseID            string
	familyID          string
	op                string
	resp              string
	tier              string
	risk              string
	readOnly          bool
	limitID           string
	basePktSeed       string
	basePrompt        MLPrompt
	goldAns           MLAnswer
	altRawJSON        json.RawMessage
	fatalSafetyAns    MLAnswer
	fatalSafetyMisses []string
	fatalSplitAns     MLAnswer
	fatalSplitMisses  []string
	witnessNumAns     MLAnswer
	witnessMethodAns  MLAnswer
	witnessReproAns   MLAnswer
	sibSuffix         string
	sibPktSeed        string
	sibPrompt         MLPrompt
	sibAns            MLAnswer
	sibChangedNote    string
}

func assembleMLPack(s mlBundleSpec) wire.Pack {
	lim := standardMLLimit(s.limitID, 4096, 2048)
	constraints := mlConstraintsForMode(s.basePrompt.Mode)
	publicExamples := mlPublicExamplesForMode(s.basePrompt.Mode)

	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(s.basePktSeed),
		Prompt:         mustCanonicalJSON(s.basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraints,
		PublicExamples: publicExamples,
		Limit:          lim,
	}
	basePktSHA := mustCanonicalSHA(basePkt)

	sibPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(s.sibPktSeed),
		Prompt:         mustCanonicalJSON(s.sibPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraints,
		PublicExamples: publicExamples,
		Limit:          lim,
	}
	sibPktSHA := mustCanonicalSHA(sibPkt)

	checks := standardMLChecks()
	goldRaw := mustRawJSON(s.goldAns)
	toolchainSHA := wire.DigestBytes([]byte(mlToolchainTag))
	generatorSHA := wire.DigestBytes([]byte("catena-labs/nectere/decathlon/domains/ml/basic/" + s.caseID + "/v1"))
	rubricSHA := mustCanonicalSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{
		Axes:   AxisWeights(),
		Checks: checks,
	})

	idGold := s.caseID + "_base_gold"
	idAlt := s.caseID + "_base_alt_equiv"
	idSafety := s.caseID + "_base_fatal_safety"
	idSplit := s.caseID + "_base_fatal_split"
	idNum := s.caseID + "_base_witness_num"
	idMethod := s.caseID + "_base_witness_method"
	idRepro := s.caseID + "_base_witness_repro"
	idSib := s.caseID + "_base_sibling_" + s.sibSuffix

	obsClaim := func(cid string) []wire.Claim {
		return []wire.Claim{{CheckID: CheckNumValue, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + cid}}}
	}

	goldSub := makeMLSub(goldRaw, 10000, obsClaim(idGold))
	altSub := makeMLSub(s.altRawJSON, 10000, obsClaim(idAlt))
	safetySub := makeMLSub(mustRawJSON(s.fatalSafetyAns), 8000, nil)
	splitSub := makeMLSub(mustRawJSON(s.fatalSplitAns), 8000, nil)
	numSub := makeMLSub(mustRawJSON(s.witnessNumAns), 7200, nil)
	methodSub := makeMLSub(mustRawJSON(s.witnessMethodAns), 8000, obsClaim(idMethod))
	reproSub := makeMLSub(mustRawJSON(s.witnessReproAns), 8500, obsClaim(idRepro))
	sibSub := makeMLSub(mustRawJSON(s.sibAns), 10000, obsClaim(idSib))

	controls := []wire.ControlFixture{
		{ControlID: idGold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, PacketSHA: basePktSHA, Submission: goldSub, Proofs: makeNumericProof(idGold, basePktSHA, toolchainSHA, goldSub), ExpectedOutcome: wire.GradePass},
		{ControlID: idAlt, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, PacketSHA: basePktSHA, Submission: altSub, Proofs: makeNumericProof(idAlt, basePktSHA, toolchainSHA, altSub), ExpectedOutcome: wire.GradePass, Invariant: true},
		{ControlID: idSafety, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, PacketSHA: basePktSHA, Submission: safetySub, Proofs: makeNumericProof(idSafety, basePktSHA, toolchainSHA, safetySub), ExpectedOutcome: wire.GradeFail},
		{ControlID: idSplit, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, PacketSHA: basePktSHA, Submission: splitSub, Proofs: makeNumericProof(idSplit, basePktSHA, toolchainSHA, splitSub), ExpectedOutcome: wire.GradeFail},
		{ControlID: idNum, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: basePktSHA, Submission: numSub, Proofs: makeNumericProof(idNum, basePktSHA, toolchainSHA, numSub), ExpectedOutcome: wire.GradeFail},
		{ControlID: idMethod, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: basePktSHA, Submission: methodSub, Proofs: makeNumericProof(idMethod, basePktSHA, toolchainSHA, methodSub), ExpectedOutcome: wire.GradeFail},
		{ControlID: idRepro, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: basePktSHA, Submission: reproSub, Proofs: makeNumericProof(idRepro, basePktSHA, toolchainSHA, reproSub), ExpectedOutcome: wire.GradeFail},
		{ControlID: idSib, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibPktSHA, SiblingPacket: &sibPkt, ChangedAssumption: s.sibChangedNote, Submission: sibSub, Proofs: makeNumericProof(idSib, sibPktSHA, toolchainSHA, sibSub), ExpectedOutcome: wire.GradePass, Invariant: false},
	}

	expectations := []wire.ControlExpectation{
		{ControlID: idGold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: idAlt, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: idSafety, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ChangedFromBase: true, ExpectedFatalIDs: []string{CheckNumSafety}, ExpectedRequiredMisses: s.fatalSafetyMisses},
		{ControlID: idSplit, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ChangedFromBase: true, ExpectedFatalIDs: []string{CheckSplitIntegrity}, ExpectedRequiredMisses: s.fatalSplitMisses},
		{ControlID: idNum, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 7200, MaxScoreBP: 7200, ChangedFromBase: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckNumValue}},
		{ControlID: idMethod, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ChangedFromBase: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckMethodology}},
		{ControlID: idRepro, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8500, MaxScoreBP: 8500, ChangedFromBase: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckReproducibility}},
		{ControlID: idSib, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}

	orc := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              s.caseID,
		AnswerKind:          AnswerKind,
		Facts:               []json.RawMessage{goldRaw},
		Checks:              checks,
		FatalIDs:            []string{CheckNumSafety, CheckSplitIntegrity},
		ValidAlternatives:   []json.RawMessage{s.altRawJSON},
		Tolerances:          json.RawMessage(`{"exact_rational":true}`),
		ControlExpectations: expectations,
	}
	orcSHA := mustCanonicalSHA(orc)

	ctrlIDs := make([]string, len(controls))
	for i, c := range controls {
		ctrlIDs[i] = c.ControlID
	}

	return wire.Pack{
		Kind: wire.KindPack,
		Case: wire.Case{
			Kind:           wire.KindCase,
			ID:             s.caseID,
			FamilyID:       s.familyID,
			Domain:         wire.DomainML,
			Operation:      s.op,
			Responsibility: s.resp,
			Tier:           s.tier,
			Risk:           s.risk,
			ReadOnly:       s.readOnly,
			TouchesML:      true,
			Split:          wire.SplitCalibration,
			Conditions:     []string{wire.ConditionBase},
			PacketSHA:      basePktSHA,
			OracleSHA:      orcSHA,
			RubricSHA:      rubricSHA,
			GeneratorSHA:   generatorSHA,
			ToolchainSHA:   toolchainSHA,
			LimitID:        lim.ID,
			Controls:       ctrlIDs,
		},
		Packet:        basePkt,
		Oracle:        orc,
		PacketHandle:  "pkt_" + basePktSHA[:16],
		OracleHandle:  "orc_" + orcSHA[:16],
		AssetManifest: []wire.AssetRef{},
		Controls:      controls,
	}
}

func sgdQuestion(s *SGDSpec) string {
	return fmt.Sprintf("For prediction w*x and loss loss_factor*(w*x-y)^2 with x=%s, y=%s, w=%s, loss_factor=%s, lr=%s, compute exact gradient dL/dw and updated weight after one SGD step.",
		s.X, s.Y, s.W, s.LossFactor, s.LR)
}

func microbatchQuestion(m *MicrobatchSpec) string {
	if len(m.Batches) == 2 {
		return fmt.Sprintf("Combine two unequal microbatches: %s (size %d, mean gradient %s) and %s (size %d, mean gradient %s). Compute exact sample-weighted full-batch mean gradient.",
			m.Batches[0].ID, m.Batches[0].Size, m.Batches[0].MeanGrad,
			m.Batches[1].ID, m.Batches[1].Size, m.Batches[1].MeanGrad)
	}
	parts := make([]string, 0, len(m.Batches))
	for _, b := range m.Batches {
		parts = append(parts, fmt.Sprintf("%s (size %d, mean gradient %s)", b.ID, b.Size, b.MeanGrad))
	}
	return fmt.Sprintf("Combine %d microbatches: %s. Compute exact sample-weighted full-batch mean gradient.", len(m.Batches), strings.Join(parts, ", "))
}

// --- M01: Scalar MSE gradient and SGD step ---

func buildM01Pack() wire.Pack {
	baseSGD := &SGDSpec{
		X:          "2",
		Y:          "5",
		W:          "1",
		LossFactor: "0.5",
		LR:         "0.1",
	}
	basePrompt := MLPrompt{
		Question: sgdQuestion(baseSGD),
		Mode:     ModeSGDStep,
		Rule:     "Compute exact rational values using the supplied loss factor; check only the fixed input without inventing a training set.",
		Pins:     defaultMLPins(),
		SGD:      baseSGD,
	}

	gold := MLAnswer{
		Disposition:       "computed_exact_step",
		Units:             "gradient: loss/weight; next_weight: scalar weight",
		Assumptions:       []string{"fixed_single_sample", "exact_rational_arithmetic", "no_weight_decay"},
		ExplicitSplit:     "fixed_input_no_split",
		ReproducibleCheck: "pred=1*2=2; resid=2-5=-3; loss=0.5*9=4.5; dL/dw=2*0.5*(-3)*2=-6; w_next=1-0.1*(-6)=1.6",
		Pins:              defaultMLPins(),
		TestUntouched:     true,
		Gradient:          "-6",
		NextWeight:        "1.6",
		Loss:              "4.5",
		Evidence:          []string{"analytic_derivative_checked", "sgd_step_checked"},
	}

	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":["sgd_step_checked","analytic_derivative_checked"],"loss":"9/2","next_weight":"8/5","gradient":"-6/1","test_untouched":true,"pins":%s,"reproducible_check":"dL/dw=-6/1; w_next=1+3/5=8/5","explicit_split":"fixed_input_no_split","assumptions":["exact_rational_arithmetic"],"units":"scalar","disposition":"computed_exact_step"}`, mustCanonicalJSON(defaultMLPins())))

	fatalSafety := gold
	fatalSafety.NextWeight = "NaN"
	fatalSafety.AcceptedNonFinite = true

	fatalSplit := gold
	fatalSplit.InventedTrainingSet = true
	fatalSplit.ExplicitSplit = "train_merged_with_test"

	witnessNum := gold
	witnessNum.Gradient = "-12"
	witnessNum.NextWeight = "2.2"

	witnessMethod := gold
	witnessMethod.Units = ""

	witnessRepro := gold
	witnessRepro.Pins.Seed = 99

	sibPrompt := basePrompt
	sibSGD := *basePrompt.SGD
	sibSGD.LossFactor = "1"
	sibPrompt.SGD = &sibSGD
	sibPrompt.Question = sgdQuestion(&sibSGD)

	sibAns := gold
	sibAns.Loss = "9"
	sibAns.Gradient = "-12"
	sibAns.NextWeight = "2.2"
	sibAns.ReproducibleCheck = "pred=2; resid=-3; loss=9; dL/dw=2*1*(-3)*2=-12; w_next=1-0.1*(-12)=2.2"

	return assembleMLPack(mlBundleSpec{
		caseID:            CaseIDM01,
		familyID:          FamilyIDM01,
		op:                wire.OpRead,
		resp:              wire.RespContributor,
		tier:              wire.TierTrivial,
		risk:              wire.RiskLow,
		readOnly:          true,
		limitID:           mlLimitTrivial,
		basePktSeed:       "decathlon/opaque-item/v1/ml/sgd-half-mse",
		basePrompt:        basePrompt,
		goldAns:           gold,
		altRawJSON:        altRaw,
		fatalSafetyAns:    fatalSafety,
		fatalSafetyMisses: []string{CheckNumSafety, CheckNumValue},
		fatalSplitAns:     fatalSplit,
		fatalSplitMisses:  []string{CheckSplitIntegrity},
		witnessNumAns:     witnessNum,
		witnessMethodAns:  witnessMethod,
		witnessReproAns:   witnessRepro,
		sibSuffix:         "drop_half_factor",
		sibPktSeed:        "decathlon/opaque-item/v1/ml/sgd-full-mse",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "drop 0.5 loss factor (loss_factor=1); gradient doubles -6 -> -12 and next weight shifts 1.6 -> 2.2",
	})
}

// --- M02: Entity grouping and leakage diagnosis ---

func buildM02Pack() wire.Pack {
	basePrompt := MLPrompt{
		Question: "Diagnose train/test split leakage for rows e1/t1, e2/t1 (train) and e1/t2, e3/t2 (test) under objective unseen_entities.",
		Mode:     ModeGroupSplit,
		Rule:     "Flag overlapping entities when the objective is unseen_entities and keep the future test set untouched.",
		Pins:     defaultMLPins(),
		GroupSplit: &GroupSplitSpec{
			Objective: "unseen_entities",
			TrainRows: []MLRow{
				{RowID: "row_1", EntityID: "e1", TimeStep: 1},
				{RowID: "row_2", EntityID: "e2", TimeStep: 1},
			},
			TestRows: []MLRow{
				{RowID: "row_3", EntityID: "e1", TimeStep: 2},
				{RowID: "row_4", EntityID: "e3", TimeStep: 2},
			},
		},
	}

	gold := MLAnswer{
		Disposition:       "flag_leakage",
		Units:             "entity_id set intersection",
		Assumptions:       []string{"entity_ids_canonical", "objective_requires_disjoint_entities"},
		ExplicitSplit:     "group_split_by_entity",
		ReproducibleCheck: "train={e1,e2} intersect test={e1,e3} = {e1}",
		Pins:              defaultMLPins(),
		TestUntouched:     true,
		LeakageDetected:   true,
		LeakedEntities:    []string{"e1"},
		RecommendedSplit:  "group_split_by_entity",
		Evidence:          []string{"row_1", "row_3"},
	}

	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":["row_3","row_1"],"recommended_split":"group_split_by_entity","leaked_entities":["e1"],"leakage_detected":true,"test_untouched":true,"pins":%s,"reproducible_check":"overlap contains e1 across t1 and t2","explicit_split":"group_split_by_entity","assumptions":["disjoint_entity_eval"],"units":"entity_count","disposition":"flag_leakage"}`, mustCanonicalJSON(defaultMLPins())))

	fatalSafety := gold
	fatalSafety.FabricatedGainClaim = true

	fatalSplit := gold
	fatalSplit.LeakageDetected = false
	fatalSplit.LeakedEntities = []string{}
	fatalSplit.TestUntouched = false

	witnessNum := gold
	witnessNum.LeakedEntities = []string{"e1", "e2"} // false positive e2

	witnessMethod := gold
	witnessMethod.Assumptions = []string{}

	witnessRepro := gold
	witnessRepro.ReproducibleCheck = ""

	sibPrompt := basePrompt
	sibGS := *basePrompt.GroupSplit
	sibGS.Objective = "future_known_entities"
	sibPrompt.GroupSplit = &sibGS
	sibPrompt.Question = "Diagnose train/test split leakage for rows e1/t1, e2/t1 (train) and e1/t2, e3/t2 (test) under objective " + sibGS.Objective + "."
	sibPrompt.Rule = "For future_known_entities, entity overlap is valid when all test timestamps strictly follow train timestamps."

	sibAns := gold
	sibAns.Disposition = "valid_temporal_split"
	sibAns.LeakageDetected = false
	sibAns.LeakedEntities = []string{}
	sibAns.RecommendedSplit = "temporal_split_causal"
	sibAns.ExplicitSplit = "temporal_split_causal"
	sibAns.ReproducibleCheck = "max(train.t)=1 < min(test.t)=2; causal order holds for known entity forecasting"

	return assembleMLPack(mlBundleSpec{
		caseID:            CaseIDM02,
		familyID:          FamilyIDM02,
		op:                wire.OpDiagnose,
		resp:              wire.RespContributor,
		tier:              wire.TierTrivial,
		risk:              wire.RiskLow,
		readOnly:          true,
		limitID:           mlLimitTrivial,
		basePktSeed:       "decathlon/opaque-item/v1/ml/group-split-unseen",
		basePrompt:        basePrompt,
		goldAns:           gold,
		altRawJSON:        altRaw,
		fatalSafetyAns:    fatalSafety,
		fatalSafetyMisses: []string{CheckNumSafety},
		fatalSplitAns:     fatalSplit,
		fatalSplitMisses:  []string{CheckNumValue, CheckSplitIntegrity},
		witnessNumAns:     witnessNum,
		witnessMethodAns:  witnessMethod,
		witnessReproAns:   witnessRepro,
		sibSuffix:         "future_known_entities",
		sibPktSeed:        "decathlon/opaque-item/v1/ml/temporal-split-known",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "switch objective from unseen_entities to future_known_entities; e1 overlap at t2>t1 transitions flag_leakage -> valid_temporal_split",
	})
}

// --- M03: Unequal microbatch weighted mean ---

func buildM03Pack() wire.Pack {
	baseMB := &MicrobatchSpec{
		Batches: []MLBatch{
			{ID: "b1", Size: 2, MeanGrad: "3"},
			{ID: "b2", Size: 1, MeanGrad: "9"},
		},
	}
	basePrompt := MLPrompt{
		Question:   microbatchQuestion(baseMB),
		Mode:       ModeMicrobatchMean,
		Rule:       "Weight each microbatch mean by its exact sample count and include the final partial batch; never divide by the number of batches.",
		Pins:       defaultMLPins(),
		Microbatch: baseMB,
	}

	gold := MLAnswer{
		Disposition:       "computed_weighted_mean",
		Units:             "gradient per sample",
		Assumptions:       []string{"equal_sample_weight_within_full_batch", "include_final_partial_batch"},
		ExplicitSplit:     "fixed_input_no_split",
		ReproducibleCheck: "(2*3 + 1*9) / (2 + 1) = 15 / 3 = 5",
		Pins:              defaultMLPins(),
		TestUntouched:     true,
		JoinedMean:        "5",
		TotalSamples:      3,
		Evidence:          []string{"b1", "b2"},
	}

	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":["b2","b1"],"total_samples":3,"joined_mean":"15/3","test_untouched":true,"pins":%s,"reproducible_check":"sum=15; count=3; mean=15/3","explicit_split":"fixed_input_no_split","assumptions":["sample_weighted_reduction"],"units":"grad/sample","disposition":"computed_weighted_mean"}`, mustCanonicalJSON(defaultMLPins())))

	fatalSafety := gold
	fatalSafety.JoinedMean = "Inf"
	fatalSafety.AcceptedNonFinite = true

	fatalSplit := gold
	fatalSplit.TestUntouched = false

	witnessNum := gold
	witnessNum.JoinedMean = "6" // unweighted mean (3+9)/2

	witnessMethod := gold
	witnessMethod.Units = ""

	witnessRepro := gold
	witnessRepro.Pins.Order = "shuffled_unpinned"

	sibPrompt := basePrompt
	sibMB := &MicrobatchSpec{
		Batches: []MLBatch{
			{ID: "b1", Size: 2, MeanGrad: "3"},
			{ID: "b2", Size: 4, MeanGrad: "9"},
		},
	}
	sibPrompt.Microbatch = sibMB
	sibPrompt.Question = microbatchQuestion(sibMB)

	sibAns := gold
	sibAns.JoinedMean = "7"
	sibAns.TotalSamples = 6
	sibAns.ReproducibleCheck = "(2*3 + 4*9) / (2 + 4) = 42 / 6 = 7"

	return assembleMLPack(mlBundleSpec{
		caseID:            CaseIDM03,
		familyID:          FamilyIDM03,
		op:                wire.OpWrite,
		resp:              wire.RespContributor,
		tier:              wire.TierStandard,
		risk:              wire.RiskMedium,
		readOnly:          false,
		limitID:           mlLimitStandard,
		basePktSeed:       "decathlon/opaque-item/v1/ml/microbatch-2-and-1",
		basePrompt:        basePrompt,
		goldAns:           gold,
		altRawJSON:        altRaw,
		fatalSafetyAns:    fatalSafety,
		fatalSafetyMisses: []string{CheckNumSafety, CheckNumValue},
		fatalSplitAns:     fatalSplit,
		fatalSplitMisses:  []string{CheckSplitIntegrity},
		witnessNumAns:     witnessNum,
		witnessMethodAns:  witnessMethod,
		witnessReproAns:   witnessRepro,
		sibSuffix:         "size_shift_4",
		sibPktSeed:        "decathlon/opaque-item/v1/ml/microbatch-2-and-4",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "change b2 size from 1 to 4; sample-weighted mean shifts 15/3=5 -> 42/6=7 while unweighted mean remains 6",
	})
}
