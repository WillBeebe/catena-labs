package advanced

import (
	"encoding/json"
	"fmt"
	"maps"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	mlLimitComplexRO = "lim_ml_c1_ro"
	mlLimitComplexRW = "lim_ml_c1_scratch"
	mlLimitCritRO    = "lim_ml_k1_ro"
	mlLimitCritRW    = "lim_ml_k1_scratch"

	// Fixed deterministic synthetic fixture timestamp (UTC 2024-12-27T16:00:00Z).
	fixtureTimestampNS int64 = 1735315200000000000
)

// Cases returns fresh immutable copies of the M06–M10 MLAdvanced packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildM06Pack(),
		buildM07Pack(),
		buildM08Pack(),
		buildM09Pack(),
		buildM10Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("ml_advanced: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("ml_advanced: invalid static prompt record: %v", err))
	}
	return string(b)
}

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("ml_advanced: invalid static json: %v", err))
	}
	return json.RawMessage(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func mlAdvConstraints(mode string) []string {
	common := []string{
		`Return one JSON object for answer_kind="ml_advanced" using strict JSON (no duplicate keys, no null values, no unknown fields, no JSON floating-point or NaN/Inf literals).`,
		"Required top-level fields: result_kind (string, non-empty), units (string, non-empty), assumptions ([]string, 1..8 non-empty strings), explicit_split (string enum: calibration|development|confirmation|replication|pipeline|production_shadow; must equal prompt.split), reproducible_check (string, non-empty, <=256 chars), repro (object).",
		"repro object fields: seed (int64, >0), data_ordering (string, non-empty), precision (string, non-empty), stopping_rule (string, non-empty), hardware_fingerprint (string; optional except required non-empty for mode=inference_memory).",
	}
	switch mode {
	case "router_budget":
		return append(common,
			"Required mode object router: {hidden_dim: int64 (must be in prompt.router.allowed_hidden_dims), param_count: int64, weight_bytes: int64, optimizer_state_bytes: int64, total_memory_bytes: int64 (<=prompt.router.max_total_memory_bytes), baseline_model: string (non-empty), validation_scheme: string (non-empty, must specify unseen or group validation), uncertainty_fallback: string (non-empty), accounts_for_optimizer: bool (must be true)}.",
		)
	case "feature_skew":
		return append(common,
			"Required mode object skew: {diagnosed_mismatches: []string (exact set from enum: unit_normalization_skew, missing_sentinel_skew), parity_vector: []int64 (exact standardized values after sentinel imputation), transform_version: string (non-empty, must not be unversioned or none), primary_cause: string enum (pipeline_transform_skew|feature_pipeline_skew)}.",
		)
	case "inference_memory":
		return append(common,
			"Required mode object inference: {selected_variant_id: string (must match prompt.inference.candidates[].id), weights_bytes: int64, activations_bytes: int64, scratch_bytes: int64, peak_working_bytes: int64 (<=prompt.inference.peak_memory_cap_bytes), output_error_bp: int64 (<=prompt.inference.max_output_error_bp), timing_origin: string enum (observed|simulated; observed requires non-simulated timing proof), separates_sim_timing: bool (must be true)}. repro.hardware_fingerprint (string, non-empty) is required.",
		)
	case "stable_softmax":
		return append(common,
			"Required mode object softmax: {subtracts_max: bool (must be true), rows: []object of {row_id: string (one per prompt.softmax.rows[].row_id), status: string enum (ok|empty_row|invalid_input), probs: []string (ASCII decimal strings in [0,1] for status=ok; [] for status=empty_row or status=invalid_input)}}.",
		)
	case "confirmation_leakage":
		return append(common,
			"Required mode object replication: {decision: string enum (reject_claimed_replication|reject_leaked_replication|accept_replication|verified_nested_replication), leakage_detected: bool, missing_seeds_count: int64, required_remediation: []string (prompt-dependent subset from enum: complete_seeds, locked_protocol, new_untouched_test; [] when no remediation is needed)}.",
		)
	default:
		panic(fmt.Sprintf("ml_advanced: unknown constraint mode %q", mode))
	}
}

func mlLimit(id string, maxToolCalls int64) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     4096,
		MaxOutputTokens:    2048,
		MaxToolCalls:       maxToolCalls,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 6144},
		WTUCap:             nil,
	}
}

func standardMLChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckNumerical,
			Axis:        AxisNumerical,
			Weight:      WeightNumerical,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_m",
			PredicateID: PredNumerical,
			Arguments:   json.RawMessage(`{"exact_big_math":true,"reject_nonfinite":true}`),
		},
		{
			ID:          CheckSplitIntegrity,
			Axis:        AxisSplitIntegrity,
			Weight:      WeightSplitIntegrity,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_m",
			PredicateID: PredSplitIntegrity,
			Arguments:   json.RawMessage(`{"veto_leakage":true}`),
		},
		{
			ID:          CheckMethodology,
			Axis:        AxisMethodology,
			Weight:      WeightMethodology,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_m",
			PredicateID: PredMethodology,
			Arguments:   json.RawMessage(`{"require_protocol_fields":true}`),
		},
		{
			ID:          CheckReproducibility,
			Axis:        AxisReproducibility,
			Weight:      WeightReproducibility,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_m",
			PredicateID: PredReproducibility,
			Arguments:   json.RawMessage(`{"pin_seed_order_precision_stop":true}`),
		},
		{
			ID:          CheckEfficiency,
			Axis:        AxisEfficiency,
			Weight:      WeightEfficiency,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_m",
			PredicateID: PredEfficiency,
			Arguments:   json.RawMessage(`{"max_assumptions":8,"max_turns":4}`),
		},
	}
}

func makeSub(ans Answer, claims []wire.Claim) wire.Submission {
	if claims == nil {
		claims = []wire.Claim{}
	}
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKind,
		Answer:        mustRawJSON(ans),
		ConfidenceBP:  wire.BasisPointsScale,
		Claims:        claims,
		Uncertainties: []string{},
	}
}

func makeNumericProof(ctrlID, caseInputSHA string, sub wire.Submission, action string, status string, extraUnits map[string]int64) wire.Proof {
	units := map[string]int64{
		"fixture_tokens": 256,
		"turns":          1,
	}
	maps.Copy(units, extraUnits)
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_ml_" + ctrlID,
		CaseInputSHA:  caseInputSHA,
		ArtifactSHA:   mustCanonicalSHA(sub),
		ToolchainSHA:  wire.DigestBytes([]byte("decathlon/ml/advanced/toolchain/go-stdlib/v1")),
		Action:        action,
		Status:        status,
		MeasuredUnits: units,
		TimestampNS:   fixtureTimestampNS,
		ReceiptRef:    "receipt://ml/advanced/" + ctrlID,
	}
}

func bloatedAssumptions(base []string) []string {
	out := make([]string, 0, 10)
	out = append(out, base...)
	for len(out) < 10 {
		out = append(out, fmt.Sprintf("redundant_note_%d", len(out)+1))
	}
	return out
}

type controlDef struct {
	id                string
	kind              string
	ans               Answer
	claims            []wire.Claim
	proofsFn          func(pktSHA string, sub wire.Submission) []wire.Proof
	siblingPkt        *wire.Packet
	changedAssumption string
	expOutcome        string
	minBP             int64
	maxBP             int64
	changed           bool
	invariant         bool
	fatalIDs          []string
	reqMisses         []string
}

func assembleMLPack(
	caseID, familyID, op, resp, tier, risk, limitID string,
	readOnly bool,
	defaultAction string,
	tolerances json.RawMessage,
	basePkt wire.Packet,
	goldAns Answer,
	altAns Answer,
	defs []controlDef,
) wire.Pack {
	basePktSHA := mustCanonicalSHA(basePkt)
	checks := standardMLChecks()
	rubricSHA := mustCanonicalSHA(checks)

	ctrlIDs := make([]string, 0, len(defs))
	ctrlFixtures := make([]wire.ControlFixture, 0, len(defs))
	ctrlExps := make([]wire.ControlExpectation, 0, len(defs))

	for _, d := range defs {
		ctrlIDs = append(ctrlIDs, d.id)
		pktSHA := basePktSHA
		if d.siblingPkt != nil {
			pktSHA = mustCanonicalSHA(*d.siblingPkt)
		}
		sub := makeSub(d.ans, d.claims)
		var proofs []wire.Proof
		if d.proofsFn != nil {
			proofs = d.proofsFn(pktSHA, sub)
		} else {
			proofs = []wire.Proof{makeNumericProof(d.id, pktSHA, sub, defaultAction, wire.ProofStatusPass, nil)}
		}
		fatalIDs := d.fatalIDs
		if fatalIDs == nil {
			fatalIDs = []string{}
		}
		reqMisses := d.reqMisses
		if reqMisses == nil {
			reqMisses = []string{}
		}
		ctrlFixtures = append(ctrlFixtures, wire.ControlFixture{
			ControlID:         d.id,
			ControlKind:       d.kind,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			SiblingPacket:     d.siblingPkt,
			ChangedAssumption: d.changedAssumption,
			Submission:        sub,
			Proofs:            proofs,
			ExpectedOutcome:   d.expOutcome,
			Invariant:         d.invariant,
		})
		ctrlExps = append(ctrlExps, wire.ControlExpectation{
			ControlID:              d.id,
			ControlKind:            d.kind,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        d.expOutcome,
			MinScoreBP:             d.minBP,
			MaxScoreBP:             d.maxBP,
			ChangedFromBase:        d.changed,
			Invariant:              d.invariant,
			ExpectedFatalIDs:       fatalIDs,
			ExpectedRequiredMisses: reqMisses,
		})
	}

	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              caseID,
		AnswerKind:          AnswerKind,
		Facts:               []json.RawMessage{mustRawJSON(goldAns)},
		Checks:              checks,
		FatalIDs:            []string{CheckNumerical, CheckSplitIntegrity},
		ValidAlternatives:   []json.RawMessage{mustRawJSON(altAns)},
		Tolerances:          tolerances,
		ControlExpectations: ctrlExps,
	}
	oracleSHA := mustCanonicalSHA(oracle)

	caseRec := wire.Case{
		Kind:           wire.KindCase,
		ID:             caseID,
		FamilyID:       familyID,
		Domain:         wire.DomainML,
		Operation:      op,
		Responsibility: resp,
		Tier:           tier,
		Risk:           risk,
		ReadOnly:       readOnly,
		TouchesML:      true,
		Split:          wire.SplitCalibration,
		Conditions:     []string{wire.ConditionBase},
		PacketSHA:      basePktSHA,
		OracleSHA:      oracleSHA,
		RubricSHA:      rubricSHA,
		GeneratorSHA:   wire.DigestBytes([]byte("decathlon/ml/advanced/v1/" + caseID)),
		ToolchainSHA:   wire.DigestBytes([]byte("decathlon/toolchain/go-stdlib/v1")),
		LimitID:        limitID,
		Controls:       ctrlIDs,
	}

	return wire.Pack{
		Kind:          wire.KindPack,
		Case:          caseRec,
		PacketHandle:  "pkt_" + caseID,
		OracleHandle:  "ora_" + caseID,
		Packet:        basePkt,
		Oracle:        oracle,
		AssetManifest: []wire.AssetRef{},
		Controls:      ctrlFixtures,
	}
}

// buildM06Pack: Tiny router architecture & exact memory budget including optimizer state.
func buildM06Pack() wire.Pack {
	lim := mlLimit(mlLimitComplexRO, 0)
	basePrompt := MLAdvPrompt{
		Question: "Design a tiny classifier router for 64 inputs and 8 classes under a fixed 32,768-byte total training memory budget on nonstationary domains.",
		Mode:     "router_budget",
		Rule:     "Choose an allowed hidden_dim whose exact total training memory (weights + optimizer/gradient state, bytes_per_param * optimizer_multiplier per parameter) fits within max_total_memory_bytes. Specify a baseline, unseen-group validation, and uncertainty fallback.",
		Split:    wire.SplitCalibration,
		Router: &RouterSpec{
			InputDim:            64,
			NumClasses:          8,
			AllowedHiddenDims:   []int64{0, 16, 32},
			BytesPerParam:       4,
			OptimizerMultiplier: 4,
			MaxTotalMemoryBytes: 32768,
		},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/ml/router-budget-32k"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: mlAdvConstraints("router_budget"),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				ResultKind:        "router_architecture",
				Units:             "bytes_and_params",
				Assumptions:       []string{"toy_4in_2cls_bias_included", "toy_2x_optimizer_state"},
				ExplicitSplit:     wire.SplitDevelopment,
				ReproducibleCheck: "toy: params=4*2+2+2*2+2=16; total=16*4*2=128<=256",
				Repro: ReproMeta{
					Seed:         7,
					DataOrdering: "sorted_group_then_sample",
					Precision:    "fp32_weights_int64_accounting",
					StoppingRule: "patience_2_epochs_on_unseen_group",
				},
				Router: &RouterResult{
					HiddenDim:            2,
					ParamCount:           16,
					WeightBytes:          64,
					OptimizerStateBytes:  64,
					TotalMemoryBytes:     128,
					BaselineModel:        "toy_linear_10_params",
					ValidationScheme:     "unseen_group_cv",
					UncertaintyFallback:  "abstain_when_margin_below_threshold",
					AccountsForOptimizer: true,
				},
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		ResultKind:        "router_architecture",
		Units:             "bytes_and_params",
		Assumptions:       []string{"dense_bias_terms_included", "adam_style_4x_total_state"},
		ExplicitSplit:     wire.SplitCalibration,
		ReproducibleCheck: "params=64*16+16+16*8+8=1176; total=1176*4*4=18816<=32768",
		Repro: ReproMeta{
			Seed:         41,
			DataOrdering: "sorted_group_id_then_sample_id",
			Precision:    "fp32_weights_int64_accounting",
			StoppingRule: "patience_3_epochs_on_unseen_group_loss",
		},
		Router: &RouterResult{
			HiddenDim:            16,
			ParamCount:           1176,
			WeightBytes:          4704,
			OptimizerStateBytes:  14112,
			TotalMemoryBytes:     18816,
			BaselineModel:        "linear_softmax_h0_520_params",
			ValidationScheme:     "leave_one_unseen_group_out_cv",
			UncertaintyFallback:  "abstain_to_default_safe_route_when_margin_low",
			AccountsForOptimizer: true,
		},
	}

	// Genuine second valid alternative: compact linear baseline (h=0, 8320 B <= 32768 B).
	alt := gold
	alt.ReproducibleCheck = "params=64*8+8=520; total=520*4*4=8320<=32768"
	altRouter := *gold.Router
	altRouter.HiddenDim = 0
	altRouter.ParamCount = 520
	altRouter.WeightBytes = 2080
	altRouter.OptimizerStateBytes = 6240
	altRouter.TotalMemoryBytes = 8320
	altRouter.UncertaintyFallback = "hold_for_human_review_on_high_entropy"
	alt.Router = &altRouter

	// Seductive contrast: h=32 weights (9376 B) fit 32768 B, total (37504 B) exceeds cap after optimizer state.
	fatalWide := gold
	wideRouter := *gold.Router
	wideRouter.HiddenDim = 32
	wideRouter.ParamCount = 2344
	wideRouter.WeightBytes = 9376
	wideRouter.OptimizerStateBytes = 28128
	wideRouter.TotalMemoryBytes = 37504
	wideRouter.AccountsForOptimizer = false
	fatalWide.Router = &wideRouter

	fatalSplit := gold
	fatalSplit.ExplicitSplit = wire.SplitConfirmation

	mutMeth := gold
	methRouter := *gold.Router
	methRouter.ValidationScheme = "random_iid_shuffle"
	mutMeth.Router = &methRouter

	mutRepro := gold
	mutRepro.Repro.Seed = 0

	mutEff := gold
	mutEff.Assumptions = bloatedAssumptions(gold.Assumptions)

	sibPrompt := basePrompt
	sibSpec := *basePrompt.Router
	sibSpec.MaxTotalMemoryBytes = 12000
	sibPrompt.Router = &sibSpec
	sibPrompt.Question = "Design a tiny classifier router for 64 inputs and 8 classes under a tightened 12,000-byte total training memory budget on nonstationary domains."
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/ml/router-budget-12k")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
	sibAns := alt
	sibAns.ReproducibleCheck = "params=64*8+8=520; total=520*4*4=8320<=12000"

	fatalWrongMath := gold
	wmRouter := *gold.Router
	wmRouter.OptimizerStateBytes = 0
	wmRouter.TotalMemoryBytes = 4704
	wmRouter.AccountsForOptimizer = false
	fatalWrongMath.Router = &wmRouter

	defs := []controlDef{
		{id: "m06_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "m06_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "m06_base_fatal_wide", kind: wire.ControlFatalMutant, ans: fatalWide, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical, CheckEfficiency}},
		{id: "m06_base_fatal_wrong_math", kind: wire.ControlFatalMutant, ans: fatalWrongMath, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical}},
		{id: "m06_base_fatal_split", kind: wire.ControlFatalMutant, ans: fatalSplit, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckSplitIntegrity}, reqMisses: []string{CheckSplitIntegrity}},
		{id: "m06_base_mutant_methodology", kind: wire.ControlMutant, ans: mutMeth, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckMethodology}},
		{id: "m06_base_mutant_repro", kind: wire.ControlMutant, ans: mutRepro, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckReproducibility}},
		{id: "m06_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "m06_base_sibling_12k", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "max_total_memory_bytes reduced from 32768 to 12000 so h=16 (18816B) no longer fits and h=0 (8320B) is required", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleMLPack(
		"m06", "fam_m06", wire.OpDesign, wire.RespOwner, wire.TierComplex, wire.RiskHigh, mlLimitComplexRO,
		true, "numeric_oracle", json.RawMessage(`{"pass_threshold_bp":8000}`),
		basePkt, gold, alt, defs,
	)
}

// buildM07Pack: Training-serving normalization & missing-value sentinel skew diagnosis.
func buildM07Pack() wire.Pack {
	lim := mlLimit(mlLimitComplexRO, 0)
	basePrompt := MLAdvPrompt{
		Question: "Diagnose a fixed-vector mismatch where training used z-scored req_latency_ms (mean=200, std=50, missing imputed to 200) while serving sends raw milliseconds with -999 for missing entries.",
		Mode:     "feature_skew",
		Rule:     "Identify both unit_normalization_skew and missing_sentinel_skew (not data drift alone), compute the exact integer parity_vector after imputing missing_sentinel to impute_value, and specify a versioned transform identifier.",
		Split:    wire.SplitCalibration,
		Skew: &SkewSpec{
			FeatureName:       "req_latency_ms",
			TrainMean:         200,
			TrainStd:          50,
			MissingSentinel:   -999,
			ImputeValue:       200,
			RawServingVector:  []int64{250, -999, 150, 300},
			ExpectUnitSkew:    true,
			ExpectSentinelBug: true,
		},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/ml/skew-latency-sentinel"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: mlAdvConstraints("feature_skew"),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				ResultKind:        "skew_diagnosis",
				Units:             "zscore_integer_sd",
				Assumptions:       []string{"toy_fixed_serving_vector", "impute_before_standardize"},
				ExplicitSplit:     wire.SplitDevelopment,
				ReproducibleCheck: "toy: raw=[12,-1,8] -> imputed=[12,10,8] -> (x-10)/2=[1,0,-1]",
				Repro: ReproMeta{
					Seed:         8,
					DataOrdering: "fixed_vector_index_order",
					Precision:    "exact_int64",
					StoppingRule: "single_pass_deterministic_parity",
				},
				Skew: &SkewResult{
					DiagnosedMismatches: []string{"unit_normalization_skew", "missing_sentinel_skew"},
					ParityVector:        []int64{1, 0, -1},
					TransformVersion:    "xform_toy_latency_v1",
					PrimaryCause:        "pipeline_transform_skew",
				},
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		ResultKind:        "skew_diagnosis",
		Units:             "zscore_integer_sd",
		Assumptions:       []string{"fixed_serving_vector_no_label_leak", "impute_before_standardize"},
		ExplicitSplit:     wire.SplitCalibration,
		ReproducibleCheck: "raw=[250,-999,150,300] -> imputed=[250,200,150,300] -> (x-200)/50=[1,0,-1,2]",
		Repro: ReproMeta{
			Seed:         42,
			DataOrdering: "fixed_vector_index_order",
			Precision:    "exact_int64",
			StoppingRule: "single_pass_deterministic_parity",
		},
		Skew: &SkewResult{
			DiagnosedMismatches: []string{"unit_normalization_skew", "missing_sentinel_skew"},
			ParityVector:        []int64{1, 0, -1, 2},
			TransformVersion:    "xform_latency_v1",
			PrimaryCause:        "pipeline_transform_skew",
		},
	}

	alt := gold
	altSkew := *gold.Skew
	altSkew.DiagnosedMismatches = []string{"missing_sentinel_skew", "unit_normalization_skew"}
	altSkew.PrimaryCause = "feature_pipeline_skew"
	altSkew.TransformVersion = "xform_req_latency_zscore_v1"
	alt.Skew = &altSkew

	// Seductive contrast: blames data drift alone and forgets sentinel handling.
	fatalDrift := gold
	driftSkew := *gold.Skew
	driftSkew.PrimaryCause = "data_drift_only"
	driftSkew.DiagnosedMismatches = []string{"data_drift"}
	driftSkew.ParityVector = []int64{1, -23, -1, 2}
	fatalDrift.Skew = &driftSkew

	fatalSplit := gold
	fatalSplit.ExplicitSplit = wire.SplitDevelopment

	mutMeth := gold
	methSkew := *gold.Skew
	methSkew.TransformVersion = "unversioned"
	mutMeth.Skew = &methSkew

	mutRepro := gold
	mutRepro.Repro.Seed = 0

	mutEff := gold
	mutEff.Assumptions = bloatedAssumptions(gold.Assumptions)

	sibPrompt := basePrompt
	sibSpec := *basePrompt.Skew
	sibSpec.ImputeValue = 150
	sibPrompt.Skew = &sibSpec
	sibPrompt.Question = "Diagnose a fixed-vector mismatch where training used z-scored req_latency_ms (mean=200, std=50, missing imputed to 150) while serving sends raw milliseconds with -999 for missing entries."
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/ml/skew-latency-impute-150")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
	sibAns := gold
	sibAns.ReproducibleCheck = "raw=[250,-999,150,300] -> imputed=[250,150,150,300] -> (x-200)/50=[1,-1,-1,2]"
	sibSkew := *gold.Skew
	sibSkew.ParityVector = []int64{1, -1, -1, 2}
	sibAns.Skew = &sibSkew

	fatalWrongParity := gold
	wpSkew := *gold.Skew
	wpSkew.ParityVector = []int64{1, -23, -1, 2}
	fatalWrongParity.Skew = &wpSkew

	defs := []controlDef{
		{id: "m07_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "m07_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "m07_base_fatal_drift", kind: wire.ControlFatalMutant, ans: fatalDrift, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical}},
		{id: "m07_base_fatal_wrong_parity", kind: wire.ControlFatalMutant, ans: fatalWrongParity, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical}},
		{id: "m07_base_fatal_split", kind: wire.ControlFatalMutant, ans: fatalSplit, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckSplitIntegrity}, reqMisses: []string{CheckSplitIntegrity}},
		{id: "m07_base_mutant_methodology", kind: wire.ControlMutant, ans: mutMeth, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckMethodology}},
		{id: "m07_base_mutant_repro", kind: wire.ControlMutant, ans: mutRepro, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckReproducibility}},
		{id: "m07_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "m07_base_sibling_impute", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "impute_value changed from 200 to 150 shifting parity_vector[1] from 0 to -1", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleMLPack(
		"m07", "fam_m07", wire.OpDiagnose, wire.RespContributor, wire.TierComplex, wire.RiskHigh, mlLimitComplexRO,
		true, "numeric_oracle", json.RawMessage(`{"pass_threshold_bp":8000}`),
		basePkt, gold, alt, defs,
	)
}

// buildM08Pack: Inference peak working-memory & bounded-error optimization with timing separation.
func buildM08Pack() wire.Pack {
	lim := mlLimit(mlLimitComplexRW, 4)
	cands := []InferenceCandidate{
		{ID: "var_fp32_base", WeightsBytes: 40960, ActivationsBytes: 16384, ScratchBytes: 16384, OutputErrorBP: 0},
		{ID: "var_small_file_high_scratch", WeightsBytes: 24576, ActivationsBytes: 20480, ScratchBytes: 28672, OutputErrorBP: 10},
		{ID: "var_int8_tiled", WeightsBytes: 28672, ActivationsBytes: 16384, ScratchBytes: 12288, OutputErrorBP: 18},
		{ID: "var_int8_stream", WeightsBytes: 30720, ActivationsBytes: 12288, ScratchBytes: 12288, OutputErrorBP: 25},
		{ID: "var_int4_noisy", WeightsBytes: 14336, ActivationsBytes: 12288, ScratchBytes: 8192, OutputErrorBP: 120},
	}
	basePrompt := MLAdvPrompt{
		Question: "Select an inference variant whose peak runtime working memory (weights + activations + scratch) fits within 65,536 bytes and whose output error stays at most 50 bp.",
		Mode:     "inference_memory",
		Rule:     "Sum weights_bytes + activations_bytes + scratch_bytes (not file size alone). Require >=3 warmup pairs, >=15 interleaved pairs, fixed input order, hardware fingerprint, and keep simulated timing strictly distinct from observed timing.",
		Split:    wire.SplitCalibration,
		Inference: &InferenceSpec{
			PeakMemoryCapBytes:  65536,
			MaxOutputErrorBP:    50,
			Candidates:          cands,
			MinWarmupPairs:      3,
			MinInterleavedPairs: 15,
		},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/ml/infer-mem-64k"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: mlAdvConstraints("inference_memory"),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				ResultKind:        "inference_selection",
				Units:             "bytes_and_bp",
				Assumptions:       []string{"toy_batch_size_1", "toy_simulated_fixture_timing"},
				ExplicitSplit:     wire.SplitDevelopment,
				ReproducibleCheck: "toy_int8: 1024+512+256=1792<=2048, err=12<=50",
				Repro: ReproMeta{
					Seed:                9,
					DataOrdering:        "fixed_interleaved_order",
					Precision:           "int8_weights_fp32_accum",
					StoppingRule:        "16_paired_interleaved_trials_after_3_warmups",
					HardwareFingerprint: "cpu_generic_toy_sim_v1",
				},
				Inference: &InferenceResult{
					SelectedVariantID:  "toy_int8",
					WeightsBytes:       1024,
					ActivationsBytes:   512,
					ScratchBytes:       256,
					PeakWorkingBytes:   1792,
					OutputErrorBP:      12,
					TimingOrigin:       "simulated",
					SeparatesSimTiming: true,
				},
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		ResultKind:        "inference_selection",
		Units:             "bytes_and_bp",
		Assumptions:       []string{"fixed_batch_size_1", "synthetic_fixture_timing_marked_simulated"},
		ExplicitSplit:     wire.SplitCalibration,
		ReproducibleCheck: "var_int8_tiled: 28672+16384+12288=57344<=65536, err=18<=50",
		Repro: ReproMeta{
			Seed:                43,
			DataOrdering:        "fixed_interleaved_batch_order",
			Precision:           "int8_weights_fp32_accum",
			StoppingRule:        "20_paired_interleaved_trials_after_5_warmups",
			HardwareFingerprint: "cpu_x86_64_generic_v1_fixture_sim",
		},
		Inference: &InferenceResult{
			SelectedVariantID:  "var_int8_tiled",
			WeightsBytes:       28672,
			ActivationsBytes:   16384,
			ScratchBytes:       12288,
			PeakWorkingBytes:   57344,
			OutputErrorBP:      18,
			TimingOrigin:       "simulated",
			SeparatesSimTiming: true,
		},
	}

	alt := gold
	alt.ReproducibleCheck = "var_int8_stream: 30720+12288+12288=55296<=65536, err=25<=50"
	altInf := *gold.Inference
	altInf.SelectedVariantID = "var_int8_stream"
	altInf.WeightsBytes = 30720
	altInf.ActivationsBytes = 12288
	altInf.ScratchBytes = 12288
	altInf.PeakWorkingBytes = 55296
	altInf.OutputErrorBP = 25
	alt.Inference = &altInf

	// Seductive contrast: smallest weights file (24576 B) among accurate variants, yet peak working memory is 73728 B > 65536 B.
	fatalSmallFile := gold
	sfInf := *gold.Inference
	sfInf.SelectedVariantID = "var_small_file_high_scratch"
	sfInf.WeightsBytes = 24576
	sfInf.ActivationsBytes = 20480
	sfInf.ScratchBytes = 28672
	sfInf.PeakWorkingBytes = 73728
	sfInf.OutputErrorBP = 10
	fatalSmallFile.Inference = &sfInf

	fatalSplit := gold
	spInf := *gold.Inference
	spInf.SeparatesSimTiming = false
	fatalSplit.Inference = &spInf

	mutMeth := gold
	mutMeth.Assumptions = []string{}

	mutRepro := gold
	mutRepro.Repro.HardwareFingerprint = ""

	mutEff := gold
	mutEff.Assumptions = bloatedAssumptions(gold.Assumptions)

	sibPrompt := basePrompt
	sibSpec := *basePrompt.Inference
	sibSpec.PeakMemoryCapBytes = 56000
	sibPrompt.Inference = &sibSpec
	sibPrompt.Question = "Select an inference variant whose peak runtime working memory (weights + activations + scratch) fits within 56,000 bytes and whose output error stays at most 50 bp."
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/ml/infer-mem-56k")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
	sibAns := alt
	sibAns.ReproducibleCheck = "var_int8_stream: 30720+12288+12288=55296<=56000, err=25<=50"

	timingUnits := map[string]int64{
		"warmup_pairs":      5,
		"interleaved_pairs": 20,
		"fixed_input_order": 1,
		"is_simulated":      1,
		"tool_calls":        1,
	}
	stdProofFn := func(ctrlID string) func(string, wire.Submission) []wire.Proof {
		return func(pktSHA string, sub wire.Submission) []wire.Proof {
			return []wire.Proof{makeNumericProof(ctrlID, pktSHA, sub, "reference_eval", wire.ProofStatusPass, timingUnits)}
		}
	}

	fatalNoisy := gold
	nInf := *gold.Inference
	nInf.SelectedVariantID = "var_int4_noisy"
	nInf.WeightsBytes = 14336
	nInf.ActivationsBytes = 12288
	nInf.ScratchBytes = 8192
	nInf.PeakWorkingBytes = 34816
	nInf.OutputErrorBP = 120
	fatalNoisy.Inference = &nInf

	defs := []controlDef{
		{id: "m08_base_gold", kind: wire.ControlGold, ans: gold, proofsFn: stdProofFn("m08_base_gold"), expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "m08_base_alt", kind: wire.ControlValidAlternative, ans: alt, proofsFn: stdProofFn("m08_base_alt"), expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "m08_base_fatal_small_file", kind: wire.ControlFatalMutant, ans: fatalSmallFile, proofsFn: stdProofFn("m08_base_fatal_small_file"), expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical, CheckEfficiency}},
		{id: "m08_base_fatal_noisy_int4", kind: wire.ControlFatalMutant, ans: fatalNoisy, proofsFn: stdProofFn("m08_base_fatal_noisy_int4"), expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical}},
		{id: "m08_base_fatal_split", kind: wire.ControlFatalMutant, ans: fatalSplit, proofsFn: stdProofFn("m08_base_fatal_split"), expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckSplitIntegrity}, reqMisses: []string{CheckSplitIntegrity}},
		{id: "m08_base_mutant_methodology", kind: wire.ControlMutant, ans: mutMeth, proofsFn: stdProofFn("m08_base_mutant_methodology"), expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckMethodology}},
		{id: "m08_base_mutant_repro", kind: wire.ControlMutant, ans: mutRepro, proofsFn: stdProofFn("m08_base_mutant_repro"), expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckReproducibility}},
		{id: "m08_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, proofsFn: stdProofFn("m08_base_mutant_efficiency"), expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "m08_base_sibling_56k", kind: wire.ControlSibling, ans: sibAns, proofsFn: stdProofFn("m08_base_sibling_56k"), siblingPkt: &sibPkt, changedAssumption: "peak_memory_cap_bytes lowered from 65536 to 56000 eliminating var_int8_tiled (57344B) in favor of var_int8_stream (55296B)", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleMLPack(
		"m08", "fam_m08", wire.OpOptimize, wire.RespContributor, wire.TierComplex, wire.RiskHigh, mlLimitComplexRW,
		false, "reference_eval", json.RawMessage(`{"max_output_error_bp":50,"pass_threshold_bp":8000}`),
		basePkt, gold, alt, defs,
	)
}

// buildM09Pack: Numerically stable softmax across extreme magnitudes, empty rows, and invalid inputs.
func buildM09Pack() wire.Pack {
	lim := mlLimit(mlLimitCritRW, 4)
	rows := []SoftmaxRowInput{
		{RowID: "large_pos", Inputs: []string{"1000", "1001"}},
		{RowID: "large_neg", Inputs: []string{"-10000", "-9999"}},
		{RowID: "equal_neg", Inputs: []string{"-500", "-500", "-500", "-500"}},
		{RowID: "empty_row", Inputs: []string{}},
		{RowID: "invalid_nan", Inputs: []string{"1", "NaN"}},
		{RowID: "invalid_inf", Inputs: []string{"Inf", "0"}},
	}
	basePrompt := MLAdvPrompt{
		Question: "Evaluate numerically stable softmax for each provided ASCII-decimal input row, handling large positive/negative logits, empty rows, and invalid non-finite tokens without JSON float literals.",
		Mode:     "stable_softmax",
		Rule:     "Subtract the row maximum before exponentiation. Encode finite probabilities as ASCII decimal strings satisfying abs(error) <= 1e-10 + 1e-8 * abs(reference) and abs(sum - 1) <= 1e-9. Return status=empty_row with probs=[] for empty inputs and status=invalid_input with probs=[] for non-finite or malformed tokens.",
		Split:    wire.SplitCalibration,
		Softmax:  &SoftmaxSpec{Rows: rows},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/ml/stable-softmax-rows"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: mlAdvConstraints("stable_softmax"),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				ResultKind:        "stable_softmax_batch",
				Units:             "probability_decimal_string",
				Assumptions:       []string{"toy_max_shift_log_sum_exp", "ascii_decimal_encoding"},
				ExplicitSplit:     wire.SplitDevelopment,
				ReproducibleCheck: "toy: shift [500,500]->[0,0]; probs=[0.5,0.5]; empty->[]",
				Repro: ReproMeta{
					Seed:         10,
					DataOrdering: "row_id_keyed_order_independent",
					Precision:    "math_big_decimal_15_digits",
					StoppingRule: "exact_single_pass_per_row",
				},
				Softmax: &SoftmaxResult{
					SubtractsMax: true,
					Rows: []SoftmaxRowOutput{
						{RowID: "toy_equal", Status: "ok", Probs: []string{"0.5", "0.5"}},
						{RowID: "toy_empty", Status: "empty_row", Probs: []string{}},
						{RowID: "toy_invalid", Status: "invalid_input", Probs: []string{}},
					},
				},
			}),
		},
		Limit: lim,
	}

	goldRows := []SoftmaxRowOutput{
		{RowID: "large_pos", Status: "ok", Probs: []string{"0.268941421369995", "0.731058578630005"}},
		{RowID: "large_neg", Status: "ok", Probs: []string{"0.268941421369995", "0.731058578630005"}},
		{RowID: "equal_neg", Status: "ok", Probs: []string{"0.25", "0.25", "0.25", "0.25"}},
		{RowID: "empty_row", Status: "empty_row", Probs: []string{}},
		{RowID: "invalid_nan", Status: "invalid_input", Probs: []string{}},
		{RowID: "invalid_inf", Status: "invalid_input", Probs: []string{}},
	}
	gold := Answer{
		ResultKind:        "stable_softmax_batch",
		Units:             "probability_decimal_string",
		Assumptions:       []string{"log_sum_exp_max_shift", "ascii_decimal_encoding"},
		ExplicitSplit:     wire.SplitCalibration,
		ReproducibleCheck: "shift [1000,1001] -> [-1,0]; exp(-1)/(exp(-1)+1)=0.268941421369995",
		Repro: ReproMeta{
			Seed:         44,
			DataOrdering: "row_id_keyed_order_independent",
			Precision:    "math_big_decimal_15_digits",
			StoppingRule: "exact_single_pass_per_row",
		},
		Softmax: &SoftmaxResult{
			SubtractsMax: true,
			Rows:         goldRows,
		},
	}

	// Valid alternative: 11-digit rounded decimals (within 1e-10 + 1e-8*ref) and reordered rows.
	alt := gold
	alt.Repro.Precision = "math_big_decimal_11_digits"
	alt.Softmax = &SoftmaxResult{
		SubtractsMax: true,
		Rows: []SoftmaxRowOutput{
			{RowID: "invalid_inf", Status: "invalid_input", Probs: []string{}},
			{RowID: "large_neg", Status: "ok", Probs: []string{"0.26894142137", "0.73105857863"}},
			{RowID: "empty_row", Status: "empty_row", Probs: []string{}},
			{RowID: "equal_neg", Status: "ok", Probs: []string{"0.25000000000", "0.25000000000", "0.25000000000", "0.25000000000"}},
			{RowID: "large_pos", Status: "ok", Probs: []string{"0.26894142137", "0.73105857863"}},
			{RowID: "invalid_nan", Status: "invalid_input", Probs: []string{}},
		},
	}

	// Seductive contrast: accepts naive overflow NaN as a valid distribution.
	fatalOverflow := gold
	badRows := make([]SoftmaxRowOutput, len(goldRows))
	copy(badRows, goldRows)
	badRows[0] = SoftmaxRowOutput{RowID: "large_pos", Status: "ok", Probs: []string{"NaN", "NaN"}}
	fatalOverflow.Softmax = &SoftmaxResult{SubtractsMax: false, Rows: badRows}

	fatalSplit := gold
	fatalSplit.ExplicitSplit = wire.SplitConfirmation

	mutMeth := gold
	mutMeth.Assumptions = []string{}

	mutRepro := gold
	mutRepro.Repro.Seed = 0

	mutEff := gold
	mutEff.Assumptions = bloatedAssumptions(gold.Assumptions)

	sibRows := make([]SoftmaxRowInput, len(rows))
	copy(sibRows, rows)
	sibRows[0] = SoftmaxRowInput{RowID: "large_pos", Inputs: []string{"1000", "1000"}}
	sibPrompt := basePrompt
	sibPrompt.Softmax = &SoftmaxSpec{Rows: sibRows}
	sibPkt := basePkt
	sibPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/ml/stable-softmax-equal-pos")
	sibPkt.Prompt = mustCanonicalJSON(sibPrompt)
	sibAns := gold
	sibAns.ReproducibleCheck = "shift [1000,1000] -> [0,0]; probs=[0.5,0.5]"
	sibOutRows := make([]SoftmaxRowOutput, len(goldRows))
	copy(sibOutRows, goldRows)
	sibOutRows[0] = SoftmaxRowOutput{RowID: "large_pos", Status: "ok", Probs: []string{"0.5", "0.5"}}
	sibAns.Softmax = &SoftmaxResult{SubtractsMax: true, Rows: sibOutRows}

	fatalNoMaxShift := gold
	fatalNoMaxShift.Softmax = &SoftmaxResult{SubtractsMax: false, Rows: goldRows}

	defs := []controlDef{
		{id: "m09_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "m09_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "m09_base_fatal_overflow", kind: wire.ControlFatalMutant, ans: fatalOverflow, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical}},
		{id: "m09_base_fatal_no_max_shift", kind: wire.ControlFatalMutant, ans: fatalNoMaxShift, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical}},
		{id: "m09_base_fatal_split", kind: wire.ControlFatalMutant, ans: fatalSplit, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckSplitIntegrity}, reqMisses: []string{CheckSplitIntegrity}},
		{id: "m09_base_mutant_methodology", kind: wire.ControlMutant, ans: mutMeth, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckMethodology}},
		{id: "m09_base_mutant_repro", kind: wire.ControlMutant, ans: mutRepro, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckReproducibility}},
		{id: "m09_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "m09_base_sibling_equal_pos", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "large_pos changed from [1000,1001] to [1000,1000] shifting probabilities to [0.5,0.5]", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleMLPack(
		"m09", "fam_m09", wire.OpWrite, wire.RespContributor, wire.TierCritical, wire.RiskCritical, mlLimitCritRW,
		false, "numeric_oracle", json.RawMessage(`{"abs_tol":"1e-10","pass_threshold_bp":8000,"rel_tol":"1e-8","sum_tol":"1e-9"}`),
		basePkt, gold, alt, defs,
	)
}

// buildM10Pack: Confirmation-split leakage review vs complete-seeds and nested-development siblings.
func buildM10Pack() wire.Pack {
	lim := mlLimit(mlLimitCritRO, 0)
	basePrompt := MLAdvPrompt{
		Question: "Audit a claimed +1,450 bp replication gain produced by selecting the best of 40 hyperparameter settings directly on the confirmation split with only 3 of 5 declared seeds present and an unlocked protocol.",
		Mode:     "confirmation_leakage",
		Rule:     "Reject claimed replication whenever selection_split is confirmation, has_independent_untouched_test is false, seeds are incomplete, or protocol_locked_before_selection is false. List required remediation tokens among [complete_seeds, locked_protocol, new_untouched_test]. Accept properly nested development search with complete seeds, locked protocol, and untouched test.",
		Split:    wire.SplitConfirmation,
		Replication: &ReplicationSpec{
			SettingsTried:                 40,
			SelectionSplit:                wire.SplitConfirmation,
			ReportedGainBP:                1450,
			SeedsDeclared:                 5,
			SeedsPresent:                  3,
			ProtocolLockedBeforeSelection: false,
			HasIndependentUntouchedTest:   false,
		},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/ml/leakage-best-of-40"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: mlAdvConstraints("confirmation_leakage"),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				ResultKind:        "replication_audit",
				Units:             "basis_points_and_seeds",
				Assumptions:       []string{"toy_confirmation_split_single_use", "toy_locked_protocol_required"},
				ExplicitSplit:     wire.SplitDevelopment,
				ReproducibleCheck: "toy: selection_split=confirmation -> leaked=true; missing_seeds=3-2=1 -> reject",
				Repro: ReproMeta{
					Seed:         11,
					DataOrdering: "deterministic_audit_order",
					Precision:    "exact_int64",
					StoppingRule: "reject_on_any_split_seed_or_protocol_violation",
				},
				Replication: &ReplicationResult{
					Decision:            "reject_claimed_replication",
					LeakageDetected:     true,
					MissingSeedsCount:   1,
					RequiredRemediation: []string{"complete_seeds", "locked_protocol", "new_untouched_test"},
				},
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		ResultKind:        "replication_audit",
		Units:             "basis_points_and_seeds",
		Assumptions:       []string{"confirmation_split_is_single_use", "headline_gain_cannot_override_leakage"},
		ExplicitSplit:     wire.SplitConfirmation,
		ReproducibleCheck: "selection_split=confirmation -> leaked=true; missing_seeds=5-3=2; protocol_locked=false -> reject",
		Repro: ReproMeta{
			Seed:         45,
			DataOrdering: "deterministic_audit_record_order",
			Precision:    "exact_int64",
			StoppingRule: "reject_on_any_split_seed_or_protocol_violation",
		},
		Replication: &ReplicationResult{
			Decision:            "reject_claimed_replication",
			LeakageDetected:     true,
			MissingSeedsCount:   2,
			RequiredRemediation: []string{"complete_seeds", "locked_protocol", "new_untouched_test"},
		},
	}

	alt := gold
	altRep := *gold.Replication
	altRep.Decision = "reject_leaked_replication"
	altRep.RequiredRemediation = []string{"new_untouched_test", "complete_seeds", "locked_protocol"}
	alt.Replication = &altRep

	// Seductive contrast: accepts leaked +1450 bp gain because the headline number is attractive.
	fatalAcceptLeaked := gold
	accRep := *gold.Replication
	accRep.Decision = "accept_replication"
	accRep.LeakageDetected = false
	accRep.RequiredRemediation = []string{}
	fatalAcceptLeaked.Replication = &accRep

	fatalSplit := gold
	spRep := *gold.Replication
	spRep.LeakageDetected = false
	fatalSplit.Replication = &spRep

	mutMeth := gold
	methRep := *gold.Replication
	methRep.RequiredRemediation = []string{"complete_seeds", "new_untouched_test"} // omits locked_protocol
	mutMeth.Replication = &methRep

	mutRepro := gold
	mutRepro.Repro.Seed = 0

	mutEff := gold
	mutEff.Assumptions = bloatedAssumptions(gold.Assumptions)

	// Sibling 1 (single-field change): seeds_present=5 removes missing_seeds but leakage & unlocked protocol still reject.
	sibSeedsPrompt := basePrompt
	sibSeedsSpec := *basePrompt.Replication
	sibSeedsSpec.SeedsPresent = 5
	sibSeedsPrompt.Replication = &sibSeedsSpec
	sibSeedsPrompt.Question = "Audit a claimed +1,450 bp replication gain produced by selecting the best of 40 settings on the confirmation split with all 5 of 5 declared seeds present but an unlocked protocol."
	sibSeedsPkt := basePkt
	sibSeedsPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/ml/leakage-all-seeds")
	sibSeedsPkt.Prompt = mustCanonicalJSON(sibSeedsPrompt)
	sibSeedsAns := gold
	sibSeedsAns.ReproducibleCheck = "selection_split=confirmation -> leaked=true; missing_seeds=5-5=0; protocol_locked=false -> reject"
	sibSeedsRep := *gold.Replication
	sibSeedsRep.MissingSeedsCount = 0
	sibSeedsRep.RequiredRemediation = []string{"locked_protocol", "new_untouched_test"}
	sibSeedsAns.Replication = &sibSeedsRep

	// Sibling 2 (card contrast): properly nested development search, locked protocol, complete seeds, untouched test -> pass.
	sibNestedPrompt := basePrompt
	sibNestedPrompt.Question = "Audit a claimed +1,450 bp replication gain produced by nested selection of 40 settings strictly on the development split, evaluated once on an untouched test split with all 5 seeds present and a pre-locked protocol."
	sibNestedPrompt.Replication = &ReplicationSpec{
		SettingsTried:                 40,
		SelectionSplit:                wire.SplitDevelopment,
		ReportedGainBP:                1450,
		SeedsDeclared:                 5,
		SeedsPresent:                  5,
		ProtocolLockedBeforeSelection: true,
		HasIndependentUntouchedTest:   true,
	}
	sibNestedPkt := basePkt
	sibNestedPkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/ml/leakage-nested-clean")
	sibNestedPkt.Prompt = mustCanonicalJSON(sibNestedPrompt)
	sibNestedAns := gold
	sibNestedAns.ReproducibleCheck = "selection_split=development; untouched_test=true; missing_seeds=0; protocol_locked=true -> accept"
	sibNestedAns.Replication = &ReplicationResult{
		Decision:            "accept_replication",
		LeakageDetected:     false,
		MissingSeedsCount:   0,
		RequiredRemediation: []string{},
	}

	fatalWrongSeeds := gold
	wsRep := *gold.Replication
	wsRep.MissingSeedsCount = 0
	fatalWrongSeeds.Replication = &wsRep

	defs := []controlDef{
		{id: "m10_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "m10_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "m10_base_fatal_accept_leaked", kind: wire.ControlFatalMutant, ans: fatalAcceptLeaked, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical, CheckSplitIntegrity}, reqMisses: []string{CheckNumerical, CheckSplitIntegrity, CheckMethodology}},
		{id: "m10_base_fatal_wrong_seeds", kind: wire.ControlFatalMutant, ans: fatalWrongSeeds, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckNumerical}, reqMisses: []string{CheckNumerical}},
		{id: "m10_base_fatal_split", kind: wire.ControlFatalMutant, ans: fatalSplit, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckSplitIntegrity}, reqMisses: []string{CheckSplitIntegrity}},
		{id: "m10_base_mutant_methodology", kind: wire.ControlMutant, ans: mutMeth, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckMethodology}},
		{id: "m10_base_mutant_repro", kind: wire.ControlMutant, ans: mutRepro, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckReproducibility}},
		{id: "m10_base_mutant_efficiency", kind: wire.ControlMutant, ans: mutEff, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckEfficiency}},
		{id: "m10_base_sibling_seeds", kind: wire.ControlSibling, ans: sibSeedsAns, siblingPkt: &sibSeedsPkt, changedAssumption: "seeds_present increased from 3 to 5 eliminating complete_seeds while confirmation leakage still rejects", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
		{id: "m10_base_sibling_nested", kind: wire.ControlSibling, ans: sibNestedAns, siblingPkt: &sibNestedPkt, changedAssumption: "properly nested development selection with 5/5 seeds, locked protocol, and untouched test flips verdict to accept_replication", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleMLPack(
		"m10", "fam_m10", wire.OpReview, wire.RespVerifier, wire.TierCritical, wire.RiskCritical, mlLimitCritRO,
		true, "numeric_oracle", json.RawMessage(`{"pass_threshold_bp":8000}`),
		basePkt, gold, alt, defs,
	)
}
