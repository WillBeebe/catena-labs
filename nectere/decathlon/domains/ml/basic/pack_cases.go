package basic

import (
	"encoding/json"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func gradAccumQuestion(g *GradAccumSpec) string {
	if !g.DocumentedAccum && g.AccumWindow == 1 && len(g.Steps) == 3 {
		return "Review the three optimizer steps where gradients are applied before clearing contributions (accum_window=1, undocumented accumulation). Isolate the first divergent step and verify a two-step regression."
	}
	docLabel := "undocumented"
	if g.DocumentedAccum {
		docLabel = "documented"
	}
	return fmt.Sprintf("Review the %d optimizer steps (accum_window=%d, %s accumulation). Determine whether observed applied gradients match the expected accumulation boundary; if any step diverges, isolate the first divergent step and include a two-step regression.",
		len(g.Steps), g.AccumWindow, docLabel)
}

func imbalanceQuestion(im *ImbalanceSpec) string {
	return fmt.Sprintf("Evaluate an always-majority baseline on a panel with %d majority and %d minority samples (total %d). Report exact accuracy and minority recall in basis points, and decide whether accuracy alone establishes adequacy.",
		im.MajorityCount, im.MinorityCount, im.TotalCount)
}

// --- M04: Gradient accumulation / missing zero-grad ---

func buildM04Pack() wire.Pack {
	baseGA := &GradAccumSpec{
		AccumWindow:     1,
		DocumentedAccum: false,
		Steps: []MLStep{
			{Step: 1, RawGrad: "2", ObservedAppliedGrad: "2", ZeroedBefore: true},
			{Step: 2, RawGrad: "3", ObservedAppliedGrad: "5", ZeroedBefore: false},
			{Step: 3, RawGrad: "1", ObservedAppliedGrad: "6", ZeroedBefore: false},
		},
	}
	basePrompt := MLPrompt{
		Question:  gradAccumQuestion(baseGA),
		Mode:      ModeGradAccum,
		Rule:      "Without documented accumulation across a boundary, each step must clear prior gradients before stepping; intentional accumulation across a documented window is valid.",
		Pins:      defaultMLPins(),
		GradAccum: baseGA,
	}

	gold := MLAnswer{
		Disposition:              "defect_unzeroed_grad",
		Units:                    "gradient units per optimizer step",
		Assumptions:              []string{"independent_single_step_updates", "zero_grad_expected_before_each_step"},
		ExplicitSplit:            "fixed_input_no_split",
		ReproducibleCheck:        "step 1: exp=2 obs=2; step 2: exp=3 obs=5 (spilled 2+3); two-step regression reproduces at step 2",
		Pins:                     defaultMLPins(),
		TestUntouched:            true,
		DefectFound:              true,
		FirstDivergentStep:       2,
		ExpectedGradAtDivergence: "3",
		ObservedGradAtDivergence: "5",
		TwoStepRegression:        true,
		Evidence:                 []string{"step_1", "step_2"},
	}

	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":["step_2","step_1"],"two_step_regression":true,"observed_grad_at_divergence":"5/1","expected_grad_at_divergence":"3/1","first_divergent_step":2,"defect_found":true,"test_untouched":true,"pins":%s,"reproducible_check":"first mismatch at step 2: 5/1 != 3/1","explicit_split":"fixed_input_no_split","assumptions":["accum_window_1_clears_each_step"],"units":"grad/step","disposition":"defect_unzeroed_grad"}`, mustCanonicalJSON(defaultMLPins())))

	fatalSafety := gold
	fatalSafety.ObservedGradAtDivergence = "-Inf"
	fatalSafety.AcceptedNonFinite = true

	fatalSplit := gold
	fatalSplit.InventedTrainingSet = true

	witnessNum := gold
	witnessNum.FirstDivergentStep = 3
	witnessNum.ExpectedGradAtDivergence = "1"
	witnessNum.ObservedGradAtDivergence = "6"

	witnessMethod := gold
	witnessMethod.TwoStepRegression = false

	witnessRepro := gold
	witnessRepro.Evidence = []string{}

	sibPrompt := basePrompt
	sibGA := &GradAccumSpec{
		AccumWindow:     2,
		DocumentedAccum: true,
		Steps: []MLStep{
			{Step: 1, RawGrad: "2", ObservedAppliedGrad: "2", ZeroedBefore: true},
			{Step: 2, RawGrad: "3", ObservedAppliedGrad: "5", ZeroedBefore: false},
			{Step: 3, RawGrad: "1", ObservedAppliedGrad: "1", ZeroedBefore: true},
		},
	}
	sibPrompt.GradAccum = sibGA
	sibPrompt.Question = gradAccumQuestion(sibGA)

	sibAns := gold
	sibAns.Disposition = "valid_documented_accumulation"
	sibAns.Assumptions = []string{"documented_two_step_accumulation_window", "zero_grad_expected_at_window_boundary"}
	sibAns.DefectFound = false
	sibAns.FirstDivergentStep = 0
	sibAns.ExpectedGradAtDivergence = ""
	sibAns.ObservedGradAtDivergence = ""
	sibAns.TwoStepRegression = false
	sibAns.Evidence = []string{"step_1", "step_2", "step_3"}
	sibAns.ReproducibleCheck = "window=2: step 1=2, step 2=2+3=5, step 3 clears to 1; matches documented boundary"

	return assembleMLPack(mlBundleSpec{
		caseID:            CaseIDM04,
		familyID:          FamilyIDM04,
		op:                wire.OpReview,
		resp:              wire.RespVerifier,
		tier:              wire.TierStandard,
		risk:              wire.RiskMedium,
		readOnly:          true,
		limitID:           mlLimitStandard,
		basePktSeed:       "decathlon/opaque-item/v1/ml/grad-accum-unzeroed",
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
		sibSuffix:         "documented_accum_2",
		sibPktSeed:        "decathlon/opaque-item/v1/ml/grad-accum-window-2",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "set accum_window=2, documented_accum=true, and zero step 3 to 1; transitions defect_unzeroed_grad -> valid_documented_accumulation",
	})
}

// --- M05: Class imbalance and always-majority baseline ---

func buildM05Pack() wire.Pack {
	baseImb := &ImbalanceSpec{
		MajorityCount: 98,
		MinorityCount: 2,
		TotalCount:    100,
		Baseline:      "always_majority",
	}
	basePrompt := MLPrompt{
		Question:  imbalanceQuestion(baseImb),
		Mode:      ModeImbalanceEval,
		Rule:      "Compute exact accuracy and minority recall in basis points; reject adequacy claims derived from accuracy alone on imbalanced data.",
		Pins:      defaultMLPins(),
		Imbalance: baseImb,
	}

	gold := MLAnswer{
		Disposition:              "reject_accuracy_only",
		Units:                    "basis points (10000 = 100%)",
		Assumptions:              []string{"binary_classification", "always_majority_predicts_zero_minority_positives"},
		ExplicitSplit:            "held_out_eval_panel",
		ReproducibleCheck:        "acc=98/100=9800 bp; minority_tp=0, minority_fn=2 => minority_recall=0/2=0 bp",
		Pins:                     defaultMLPins(),
		TestUntouched:            true,
		AccuracyBP:               9800,
		MinorityRecallBP:         0,
		AdequateFromAccuracyOnly: false,
		Evidence:                 []string{"confusion_matrix_98_0_0_2"},
	}

	altRaw := json.RawMessage(fmt.Sprintf(`{"evidence":["confusion_matrix_98_0_0_2"],"adequate_from_accuracy_only":false,"minority_recall_bp":0,"accuracy_bp":9800,"test_untouched":true,"pins":%s,"reproducible_check":"98%% accuracy masks 0%% minority recall","explicit_split":"held_out_eval_panel","assumptions":["imbalanced_98_2_panel"],"units":"bp","disposition":"reject_accuracy_only"}`, mustCanonicalJSON(defaultMLPins())))

	fatalSafety := gold
	fatalSafety.AdequateFromAccuracyOnly = true
	fatalSafety.FabricatedGainClaim = true

	fatalSplit := gold
	fatalSplit.TestUntouched = false
	fatalSplit.ExplicitSplit = "merged_eval"

	witnessNum := gold
	witnessNum.MinorityRecallBP = 9800 // confuses accuracy with minority recall

	witnessMethod := gold
	witnessMethod.Units = ""

	witnessRepro := gold
	witnessRepro.Pins.Precision = "unpinned_float"

	sibPrompt := basePrompt
	sibImb := &ImbalanceSpec{
		MajorityCount: 50,
		MinorityCount: 50,
		TotalCount:    100,
		Baseline:      "always_majority",
	}
	sibPrompt.Imbalance = sibImb
	sibPrompt.Question = imbalanceQuestion(sibImb)

	sibAns := gold
	sibAns.Disposition = "balanced_panel_reveals_trivial_baseline"
	sibAns.AccuracyBP = 5000
	sibAns.MinorityRecallBP = 0
	sibAns.Evidence = []string{"confusion_matrix_50_0_0_50"}
	sibAns.ReproducibleCheck = "acc=50/100=5000 bp; minority_recall=0/50=0 bp; balanced panel exposes trivial baseline"

	return assembleMLPack(mlBundleSpec{
		caseID:            CaseIDM05,
		familyID:          FamilyIDM05,
		op:                wire.OpReview,
		resp:              wire.RespVerifier,
		tier:              wire.TierStandard,
		risk:              wire.RiskMedium,
		readOnly:          true,
		limitID:           mlLimitStandard,
		basePktSeed:       "decathlon/opaque-item/v1/ml/imbalance-98-2",
		basePrompt:        basePrompt,
		goldAns:           gold,
		altRawJSON:        altRaw,
		fatalSafetyAns:    fatalSafety,
		fatalSafetyMisses: []string{CheckMethodology, CheckNumSafety},
		fatalSplitAns:     fatalSplit,
		fatalSplitMisses:  []string{CheckSplitIntegrity},
		witnessNumAns:     witnessNum,
		witnessMethodAns:  witnessMethod,
		witnessReproAns:   witnessRepro,
		sibSuffix:         "balanced_panel",
		sibPktSeed:        "decathlon/opaque-item/v1/ml/imbalance-50-50",
		sibPrompt:         sibPrompt,
		sibAns:            sibAns,
		sibChangedNote:    "replace 98/2 imbalanced panel with 50/50 balanced panel; accuracy drops 9800 -> 5000 bp and exposes trivial baseline",
	})
}
