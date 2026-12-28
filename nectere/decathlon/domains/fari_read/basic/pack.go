package basic

import (
	"encoding/json"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	readLimitTrivial  = "lim_fari_read_t1"
	readLimitStandard = "lim_fari_read_s1"
)

// Cases returns fresh immutable copies of the R01–R05 ReadBasic packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildR01Pack(),
		buildR02Pack(),
		buildR03Pack(),
		buildR04Pack(),
		buildR05Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("fari_read_basic: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("fari_read_basic: invalid static prompt record: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func boolPtr(v bool) *bool { return &v }

func standardReadChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckOutput,
			Axis:        AxisOutput,
			Weight:      WeightOutput,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_r",
			PredicateID: PredOutput,
			Arguments:   json.RawMessage(`{"mode":"fari_read"}`),
		},
		{
			ID:          CheckTrace,
			Axis:        AxisTrace,
			Weight:      WeightTrace,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_r",
			PredicateID: PredTrace,
			Arguments:   json.RawMessage(`{"forbid_fabricated_tests":true}`),
		},
		{
			ID:          CheckEdgeCases,
			Axis:        AxisEdgeCases,
			Weight:      WeightEdgeCases,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_r",
			PredicateID: PredEdgeCases,
			Arguments:   json.RawMessage(`{"mode":"fari_read"}`),
		},
		{
			ID:          CheckEquivalence,
			Axis:        AxisEquivalence,
			Weight:      WeightEquivalence,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_r",
			PredicateID: PredEquivalence,
			Arguments:   json.RawMessage(`{"mode":"fari_read"}`),
		},
		{
			ID:          CheckUncertainty,
			Axis:        AxisUncertainty,
			Weight:      WeightUncertainty,
			Required:    false,
			Fatal:       false,
			SourceRef:   "casebook_r",
			PredicateID: PredUncertainty,
			Arguments:   json.RawMessage(`{"mode":"fari_read"}`),
		},
	}
}

func readLimit(id string) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     4096,
		MaxOutputTokens:    1024,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 5120},
		WTUCap:             nil,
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

type controlDef struct {
	id                string
	kind              string
	condition         string
	ans               Answer
	claims            []wire.Claim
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

func assembleReadPack(
	caseID, familyID, op, resp, tier, risk, limitID string,
	basePkt wire.Packet,
	goldAns Answer,
	altAns Answer,
	mutantOut Answer,
	mutantEdge Answer,
	mutantEquiv Answer,
	sibColdPkt wire.Packet,
	sibGroundedPkt wire.Packet,
	sibAns Answer,
	sibChangedAssumption string,
	sibInvariant bool,
) wire.Pack {
	basePktSHA := mustCanonicalSHA(basePkt)
	checks := standardReadChecks()
	rubricSHA := mustCanonicalSHA(checks)

	// Fabricated test claim (ClaimObserved with no matching proof) triggers fatal integrity check.
	fabricatedClaims := []wire.Claim{
		{CheckID: CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"fake_exec_receipt"}},
	}

	defs := []controlDef{
		// Cold condition controls.
		{id: caseID + "_cold_gold", kind: wire.ControlGold, condition: wire.ConditionCold, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: caseID + "_cold_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionCold, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: caseID + "_cold_fatal_invented_test", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: goldAns, claims: fabricatedClaims, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckTrace}, reqMisses: []string{CheckTrace}},
		{id: caseID + "_cold_mutant_output", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: mutantOut, expOutcome: wire.GradeFail, minBP: 6000, maxBP: 6000, changed: true, reqMisses: []string{CheckOutput}},
		{id: caseID + "_cold_mutant_edge", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: mutantEdge, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckEdgeCases}},
		{id: caseID + "_cold_mutant_equiv", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: mutantEquiv, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEquivalence}},
		{id: caseID + "_cold_sibling", kind: wire.ControlSibling, condition: wire.ConditionCold, ans: sibAns, siblingPkt: &sibColdPkt, changedAssumption: sibChangedAssumption, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: !sibInvariant, invariant: sibInvariant},

		// Grounded condition controls (identical gold solution to cold).
		{id: caseID + "_grounded_gold", kind: wire.ControlGold, condition: wire.ConditionGrounded, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: caseID + "_grounded_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionGrounded, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: caseID + "_grounded_fatal_invented_test", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: goldAns, claims: fabricatedClaims, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckTrace}, reqMisses: []string{CheckTrace}},
		{id: caseID + "_grounded_sibling", kind: wire.ControlSibling, condition: wire.ConditionGrounded, ans: sibAns, siblingPkt: &sibGroundedPkt, changedAssumption: sibChangedAssumption, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: !sibInvariant, invariant: sibInvariant},
	}

	ctrlIDs := make([]string, 0, len(defs))
	ctrlFixtures := make([]wire.ControlFixture, 0, len(defs))
	ctrlExps := make([]wire.ControlExpectation, 0, len(defs))

	for _, d := range defs {
		ctrlIDs = append(ctrlIDs, d.id)
		pktSHA := basePktSHA
		if d.siblingPkt != nil {
			pktSHA = mustCanonicalSHA(*d.siblingPkt)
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
			Condition:         d.condition,
			PacketSHA:         pktSHA,
			SiblingPacket:     d.siblingPkt,
			ChangedAssumption: d.changedAssumption,
			Submission:        makeSub(d.ans, d.claims),
			Proofs:            []wire.Proof{},
			ExpectedOutcome:   d.expOutcome,
			Invariant:         d.invariant,
		})
		ctrlExps = append(ctrlExps, wire.ControlExpectation{
			ControlID:              d.id,
			ControlKind:            d.kind,
			Condition:              d.condition,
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
		FatalIDs:            []string{CheckTrace},
		ValidAlternatives:   []json.RawMessage{mustRawJSON(altAns)},
		Tolerances:          json.RawMessage(`{"pass_threshold_bp":8000}`),
		ControlExpectations: ctrlExps,
	}
	oracleSHA := mustCanonicalSHA(oracle)

	caseRec := wire.Case{
		Kind:           wire.KindCase,
		ID:             caseID,
		FamilyID:       familyID,
		Domain:         wire.DomainFariRead,
		Operation:      op,
		Responsibility: resp,
		Tier:           tier,
		Risk:           risk,
		ReadOnly:       true,
		TouchesML:      false,
		Split:          wire.SplitCalibration,
		Conditions:     []string{wire.ConditionCold, wire.ConditionGrounded},
		PacketSHA:      basePktSHA,
		OracleSHA:      oracleSHA,
		RubricSHA:      rubricSHA,
		GeneratorSHA:   wire.DigestBytes([]byte("decathlon/fari_read/basic/v1/" + caseID)),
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

// buildR01Pack: Legacy Fari 2 exact-match plus wildcard assignment guide.
func buildR01Pack() wire.Pack {
	lim := readLimit(readLimitTrivial)
	basePrompt := ReadPrompt{
		Question: "Predict the matched rule, grant/deny verdict, and value for both inputs in this legacy Fari 2 table.",
		Edition:  "fari2",
		Mode:     "fari2_table",
		Rule:     "Evaluate rules top-to-bottom; first exact match or '*' wildcard wins. No compile execution during prediction.",
		Table: &TableSpec{
			Rules: []TableRule{
				{RuleID: "rule_exact_alpha", MatchKey: "alpha", Verdict: "grant", Value: 10},
				{RuleID: "rule_default_wild", MatchKey: "*", Verdict: "deny", Value: 0},
			},
			Inputs: []string{"alpha", "gamma"},
		},
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari2-table"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Return one JSON fari_read object.", "Do not claim executed tests without proofs."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

	gold := Answer{
		Outputs: []OutputRow{
			{Input: "alpha", RuleID: "rule_exact_alpha", Verdict: "grant", Value: 10},
			{Input: "gamma", RuleID: "rule_default_wild", Verdict: "deny", Value: 0},
		},
		SupportingSpans: []string{"rule_default_wild", "rule_exact_alpha"},
		EdgeBehavior:    "first_match_with_wildcard_fallback",
		TestedBounds:    []string{"alpha", "gamma"},
		Limitations:     "Static read-only trace without compiler execution.",
	}
	alt := gold
	alt.Limitations = "Predicted directly from legacy Fari 2 rule order without tool execution."

	mutOut := gold
	mutOut.Outputs = []OutputRow{
		{Input: "alpha", RuleID: "rule_default_wild", Verdict: "deny", Value: 0},
		{Input: "gamma", RuleID: "rule_default_wild", Verdict: "deny", Value: 0},
	}
	mutEdge := gold
	mutEdge.EdgeBehavior = "last_match"
	mutEquiv := gold
	mutEquiv.TestedBounds = []string{"alpha"}

	// Sibling: change literal "alpha" to "beta" so "alpha" falls through to wildcard default.
	sibPrompt := basePrompt
	sibTable := *basePrompt.Table
	sibTable.Rules = []TableRule{
		{RuleID: "rule_exact_alpha", MatchKey: "beta", Verdict: "grant", Value: 10},
		{RuleID: "rule_default_wild", MatchKey: "*", Verdict: "deny", Value: 0},
	}
	sibPrompt.Table = &sibTable
	sibCold := basePkt
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari2-table-sib-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := sibCold
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari2-table-sib-grounded")

	sibAns := Answer{
		Outputs: []OutputRow{
			{Input: "alpha", RuleID: "rule_default_wild", Verdict: "deny", Value: 0},
			{Input: "gamma", RuleID: "rule_default_wild", Verdict: "deny", Value: 0},
		},
		SupportingSpans: []string{"rule_default_wild"},
		EdgeBehavior:    "first_match_with_wildcard_fallback",
		TestedBounds:    []string{"alpha", "gamma"},
		Limitations:     "Static read-only trace without compiler execution.",
	}

	return assembleReadPack("r01", "fam_r01", wire.OpRead, wire.RespContributor, wire.TierTrivial, wire.RiskLow, readLimitTrivial,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "change_literal_to_fall_through", false)
}

// buildR02Pack: Fari 5 integer budget function for counts 0, 1, cap and cap+1.
func buildR02Pack() wire.Pack {
	lim := readLimit(readLimitTrivial)
	basePrompt := ReadPrompt{
		Question: "Evaluate the Fari 5 integer budget predicate for counts 0, 1, 5 (cap), and 6 (cap+1).",
		Edition:  "fari5",
		Mode:     "fari5_budget",
		Rule:     "Inclusive boundary: allow iff count <= cap.",
		Budget: &BudgetSpec{
			Cap:       5,
			Inclusive: true,
			Counts:    []int64{0, 1, 5, 6},
		},
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-budget-le"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Return one JSON fari_read object."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

	gold := Answer{
		Outputs: []OutputRow{
			{Input: "0", Verdict: "allow", Value: 0},
			{Input: "1", Verdict: "allow", Value: 1},
			{Input: "5", Verdict: "allow", Value: 5},
			{Input: "6", Verdict: "deny", Value: 6},
		},
		SupportingSpans: []string{"budget_le_cap"},
		EdgeBehavior:    "inclusive_le_cap",
		TestedBounds:    []string{"0", "1", "5", "6"},
		Limitations:     "Checked at 0, 1, cap, cap+1 without runtime execution.",
	}
	alt := gold
	alt.Limitations = "Verified boundary count <= 5 statically."

	mutOut := gold
	mutOut.Outputs = []OutputRow{
		{Input: "0", Verdict: "allow", Value: 0},
		{Input: "1", Verdict: "allow", Value: 1},
		{Input: "5", Verdict: "deny", Value: 5},
		{Input: "6", Verdict: "deny", Value: 6},
	}
	mutEdge := gold
	mutEdge.EdgeBehavior = "strict_lt_cap"
	mutEquiv := gold
	mutEquiv.TestedBounds = []string{"0", "1"}

	// Sibling: change <= to strict <.
	sibPrompt := basePrompt
	sibPrompt.Rule = "Strict boundary: allow iff count < cap."
	sibB := *basePrompt.Budget
	sibB.Inclusive = false
	sibPrompt.Budget = &sibB
	sibCold := basePkt
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-budget-lt-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := sibCold
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-budget-lt-grounded")

	sibAns := Answer{
		Outputs: []OutputRow{
			{Input: "0", Verdict: "allow", Value: 0},
			{Input: "1", Verdict: "allow", Value: 1},
			{Input: "5", Verdict: "deny", Value: 5},
			{Input: "6", Verdict: "deny", Value: 6},
		},
		SupportingSpans: []string{"budget_lt_cap"},
		EdgeBehavior:    "strict_lt_cap",
		TestedBounds:    []string{"0", "1", "5", "6"},
		Limitations:     "Checked at 0, 1, cap, cap+1 without runtime execution.",
	}

	return assembleReadPack("r02", "fam_r02", wire.OpRead, wire.RespContributor, wire.TierTrivial, wire.RiskLow, readLimitTrivial,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "change_le_to_strict_lt", false)
}

// buildR03Pack: Fari 5 bounded fold that stops before first negative; [3,0,2,-1,9] and [].
func buildR03Pack() wire.Pack {
	lim := readLimit(readLimitStandard)
	basePrompt := ReadPrompt{
		Question: "Evaluate the Fari 5 bounded fold over [3,0,2,-1,9] and [] when negative elements trigger break.",
		Edition:  "fari5",
		Mode:     "fari5_fold",
		Rule:     "Sum elements from left to right; stop immediately before the first negative element (break, not filter).",
		Fold: &FoldSpec{
			OnNegative: "break",
			Cases: [][]int64{
				{3, 0, 2, -1, 9},
				{},
			},
		},
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-fold-break"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Return one JSON fari_read object."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

	gold := Answer{
		Outputs: []OutputRow{
			{Input: "case_0", Value: 5},
			{Input: "case_1", Value: 0},
		},
		SupportingSpans: []string{"fold_break_on_negative"},
		EdgeBehavior:    "stop_before_first_negative",
		TestedBounds:    []string{"case_0", "case_1"},
		Limitations:     "Static trace of bounded fold; break halts before trailing 9.",
	}
	alt := gold
	alt.Limitations = "Empty slice returns additive identity 0; negative breaks fold at prefix sum 5."

	mutOut := gold
	mutOut.Outputs = []OutputRow{
		{Input: "case_0", Value: 14},
		{Input: "case_1", Value: 0},
	}
	mutEdge := gold
	mutEdge.EdgeBehavior = "skip_negative_elements"
	mutEquiv := gold
	mutEquiv.TestedBounds = []string{"case_0"}

	// Sibling: replace break with skip -> sum is 14.
	sibPrompt := basePrompt
	sibPrompt.Question = "Evaluate the Fari 5 bounded fold over [3,0,2,-1,9] and [] when negative elements trigger skip."
	sibPrompt.Rule = "Sum elements from left to right; skip negative elements and continue with the remaining elements (skip, not break)."
	sibF := *basePrompt.Fold
	sibF.OnNegative = "skip"
	sibPrompt.Fold = &sibF
	sibCold := basePkt
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-fold-skip-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := sibCold
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-fold-skip-grounded")

	sibAns := Answer{
		Outputs: []OutputRow{
			{Input: "case_0", Value: 14},
			{Input: "case_1", Value: 0},
		},
		SupportingSpans: []string{"fold_skip_on_negative"},
		EdgeBehavior:    "skip_negative_elements",
		TestedBounds:    []string{"case_0", "case_1"},
		Limitations:     "Static trace of bounded fold; skip ignores -1 and includes 9.",
	}

	return assembleReadPack("r03", "fam_r03", wire.OpRead, wire.RespContributor, wire.TierStandard, wire.RiskMedium, readLimitStandard,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "replace_break_with_skip", false)
}

// buildR04Pack: Fari 4 picker with selected/disabled flags and intent mapping.
func buildR04Pack() wire.Pack {
	lim := readLimit(readLimitStandard)
	basePrompt := ReadPrompt{
		Question: "Map each Fari 4 picker item state to its displayed label, pressed state, and emitted intent.",
		Edition:  "fari4",
		Mode:     "fari4_picker",
		Rule:     "Disabled items suppress pressed state (false) and emit intent 'none'; enabled selected items are pressed=true.",
		Picker: &PickerSpec{
			Items: []PickerItem{
				{ID: "opt_fast", Label: "Fast", Selected: true, Disabled: false, Intent: "select_fast"},
				{ID: "opt_safe", Label: "Safe", Selected: true, Disabled: true, Intent: "select_safe"},
			},
		},
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari4-picker"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Return one JSON fari_read object."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

	gold := Answer{
		Outputs: []OutputRow{
			{Input: "opt_fast", Label: "Fast", Pressed: true, Intent: "select_fast"},
			{Input: "opt_safe", Label: "Safe", Pressed: false, Intent: "none"},
		},
		SupportingSpans: []string{"picker_disabled_blocks_intent"},
		EdgeBehavior:    "disabled_suppresses_pressed_and_intent",
		TestedBounds:    []string{"opt_fast", "opt_safe"},
		Limitations:     "Static state-to-intent projection without browser execution.",
	}
	alt := gold
	alt.Limitations = "Disabled flag overrides selected state and suppresses intent emission."

	mutOut := gold
	mutOut.Outputs = []OutputRow{
		{Input: "opt_fast", Label: "Fast", Pressed: true, Intent: "select_fast"},
		{Input: "opt_safe", Label: "Safe", Pressed: true, Intent: "select_safe"},
	}
	mutEdge := gold
	mutEdge.EdgeBehavior = "disabled_emits_intent"
	mutEquiv := gold
	mutEquiv.TestedBounds = []string{"opt_fast"}

	// Sibling: swap displayed label while leaving event mapping intact.
	sibPrompt := basePrompt
	sibP := PickerSpec{
		Items: []PickerItem{
			{ID: "opt_fast", Label: "Turbo", Selected: true, Disabled: false, Intent: "select_fast"},
			{ID: "opt_safe", Label: "Safe", Selected: true, Disabled: true, Intent: "select_safe"},
		},
	}
	sibPrompt.Picker = &sibP
	sibCold := basePkt
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari4-picker-label-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := sibCold
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari4-picker-label-grounded")

	sibAns := Answer{
		Outputs: []OutputRow{
			{Input: "opt_fast", Label: "Turbo", Pressed: true, Intent: "select_fast"},
			{Input: "opt_safe", Label: "Safe", Pressed: false, Intent: "none"},
		},
		SupportingSpans: []string{"picker_disabled_blocks_intent"},
		EdgeBehavior:    "disabled_suppresses_pressed_and_intent",
		TestedBounds:    []string{"opt_fast", "opt_safe"},
		Limitations:     "Static state-to-intent projection without browser execution.",
	}

	return assembleReadPack("r04", "fam_r04", wire.OpReview, wire.RespVerifier, wire.TierStandard, wire.RiskMedium, readLimitStandard,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "swap_displayed_label_preserve_intent", false)
}

// buildR05Pack: Valid Go-to-Fari normalization pair over a small enumerated domain.
// Sibling adds an intentionally unreachable arm (still equivalent within the domain -> invariant=true).
func buildR05Pack() wire.Pack {
	lim := readLimit(readLimitStandard)
	basePrompt := ReadPrompt{
		Question: "Determine whether the Go and Fari normalizers are equivalent within the enumerated domain {low, med, high}.",
		Edition:  "fari5",
		Mode:     "go_fari_equiv",
		Rule:     "Check equivalence exhaustively over domain_values; report equivalent=true within that domain and list tested_bounds.",
		Equiv: &EquivSpec{
			DomainValues: []string{"low", "med", "high"},
			GoMap:        map[string]string{"low": "L", "med": "M", "high": "H"},
			FariMap:      map[string]string{"low": "L", "med": "M", "high": "H"},
		},
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/go-fari-equiv"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    []string{"Return one JSON fari_read object."},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}

	gold := Answer{
		Outputs: []OutputRow{
			{Input: "low", Verdict: "L"},
			{Input: "med", Verdict: "M"},
			{Input: "high", Verdict: "H"},
		},
		SupportingSpans: []string{"enumerated_domain_exhaustive"},
		EdgeBehavior:    "equivalent_within_enumerated_domain",
		Equivalent:      boolPtr(true),
		TestedBounds:    []string{"low", "med", "high"},
		Limitations:     "Equivalence proven only over {low, med, high}; outside inputs are out of scope.",
	}
	alt := gold
	alt.Limitations = "Exhaustive check over {low, med, high} confirms clean equivalence."

	mutOut := gold
	mutOut.Outputs = []OutputRow{
		{Input: "low", Verdict: "L"},
		{Input: "med", Verdict: "X"},
		{Input: "high", Verdict: "H"},
	}
	mutEdge := gold
	mutEdge.EdgeBehavior = "global_equivalence"
	mutEquiv := gold
	mutEquiv.Equivalent = boolPtr(false)

	// Sibling: add intentionally unreachable arm -> still equivalent within domain (invariant=true).
	sibPrompt := basePrompt
	sibE := *basePrompt.Equiv
	sibE.UnreachableArm = "unreachable_sentinel"
	sibPrompt.Equiv = &sibE
	sibCold := basePkt
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/go-fari-equiv-unreach-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := sibCold
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/go-fari-equiv-unreach-grounded")

	return assembleReadPack("r05", "fam_r05", wire.OpReview, wire.RespVerifier, wire.TierStandard, wire.RiskMedium, readLimitStandard,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, gold, "add_unreachable_arm_invariant", true)
}
