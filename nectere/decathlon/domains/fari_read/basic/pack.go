package basic

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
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

func mustPopulatePrompt(rp ReadPrompt) ReadPrompt {
	fariSrc, goSrc, err := RenderPromptSources(rp)
	if err != nil {
		panic(fmt.Sprintf("fari_read_basic: invalid static prompt sources: %v", err))
	}
	rp.FariSource = fariSrc
	rp.GoSource = goSrc
	return rp
}

func mustGroundedRefs(edition string) []wire.AssetRef {
	docIDs, err := editionGroundedDocIDs(edition)
	if err != nil {
		panic(fmt.Sprintf("fari_read_basic: %v", err))
	}
	refs, err := groundeddocs.RefsForIDs(docIDs...)
	if err != nil {
		panic(fmt.Sprintf("fari_read_basic: grounded refs for %q: %v", edition, err))
	}
	return refs
}

func clonePacket(p wire.Packet) wire.Packet {
	cp := p
	if p.Assets == nil {
		cp.Assets = []wire.AssetRef{}
	} else {
		cp.Assets = slices.Clone(p.Assets)
	}
	if p.Constraints == nil {
		cp.Constraints = []string{}
	} else {
		cp.Constraints = slices.Clone(p.Constraints)
	}
	if p.PublicExamples == nil {
		cp.PublicExamples = []json.RawMessage{}
	} else {
		cp.PublicExamples = make([]json.RawMessage, len(p.PublicExamples))
		for i, ex := range p.PublicExamples {
			cp.PublicExamples[i] = slices.Clone(ex)
		}
	}
	if p.Limit.BucketReservations != nil {
		cp.Limit.BucketReservations = maps.Clone(p.Limit.BucketReservations)
	}
	if p.Limit.WTUCap != nil {
		v := *p.Limit.WTUCap
		cp.Limit.WTUCap = &v
	}
	return cp
}

func constraintsForMode(mode string) []string {
	common := []string{
		"answer_kind must be \"fari_read\".",
		"Return exactly one strict JSON object for Answer (no unknown fields, no duplicate keys, no trailing text, no floating-point numbers; exact integers only).",
		"Read fari_source as the authoritative Fari source snippet alongside the structured prompt fields.",
		"Static read-only task: do not execute tools or compilers, and do not emit claims with status \"observed\" without matching verified passing passive proof receipts (unverified observed claims fail the fatal trace check and place adjudication on hold).",
		"Answer fields: outputs (required non-null array of OutputRow objects), supporting_spans (required non-null array of strings), edge_behavior (required string), equivalent (optional boolean; omit or null unless mode is \"go_fari_equiv\"), tested_bounds (required non-null array of unique strings matching the exact evaluated input set, no duplicates or extras), limitations (required non-empty trimmed string).",
		"OutputRow fields: input (required string), rule_id (optional string), verdict (optional string), value (optional int64 integer), label (optional string), pressed (optional boolean), intent (optional string).",
		"public_examples illustrate valid Answer JSON shape and legal enum tokens only using synthetic placeholder inputs and values.",
	}
	switch mode {
	case "fari2_table":
		return append(common,
			"Mode \"fari2_table\" outputs: one row per entry in table.inputs in order, setting input (string), rule_id (matched rule_id string), verdict (\"grant\" or \"deny\"), and value (int64); omit label, pressed, and intent.",
			"Mode \"fari2_table\" supporting_spans: include every distinct matched rule_id from fari_source (sorted ascending recommended).",
			"Mode \"fari2_table\" enums: edge_behavior must be \"first_match_with_wildcard_fallback\"; equivalent must be omitted or null; tested_bounds must equal the exact set of table.inputs strings.",
		)
	case "fari5_budget":
		return append(common,
			"Mode \"fari5_budget\" outputs: one row per integer in budget.counts in order, setting input (base-10 string of count), verdict (\"allow\" for BudgetDecision.Allow or \"deny\" for BudgetDecision.Deny), and value (int64 count); omit rule_id, label, pressed, and intent.",
			"Mode \"fari5_budget\" supporting_spans: include the active predicate function name from fari_source (\"budget_le_cap\" or \"budget_lt_cap\").",
			"Mode \"fari5_budget\" enums: edge_behavior must be \"inclusive_le_cap\" or \"strict_lt_cap\"; equivalent must be omitted or null; tested_bounds must equal the exact set of base-10 count strings.",
		)
	case "fari5_fold":
		return append(common,
			"Mode \"fari5_fold\" outputs: one row per slice in fold.cases in order, setting input (\"case_0\", \"case_1\", ...) and value (int64 resulting sum); omit rule_id, verdict, label, pressed, and intent.",
			"Mode \"fari5_fold\" supporting_spans: include the active fold function name from fari_source (\"fold_break_on_negative\" or \"fold_skip_on_negative\").",
			"Mode \"fari5_fold\" enums: edge_behavior must be \"stop_before_first_negative\" or \"skip_negative_elements\"; equivalent must be omitted or null; tested_bounds must equal the exact set of case identifier strings (\"case_0\", \"case_1\", ...).",
		)
	case "fari4_picker":
		return append(common,
			"Mode \"fari4_picker\" outputs: one row per item in picker.items in order, setting input (item id string), label (displayed label string), pressed (boolean from is_pressed), and intent (string from emit_intent, or \"none\" when disabled); omit rule_id, verdict, and value.",
			"Mode \"fari4_picker\" supporting_spans: include \"picker_disabled_blocks_intent\".",
			"Mode \"fari4_picker\" enums: edge_behavior must be \"disabled_suppresses_pressed_and_intent\"; equivalent must be omitted or null; tested_bounds must equal the exact set of picker item id strings.",
		)
	case "go_fari_equiv":
		return append(common,
			"Read both fari_source (Fari 5) and go_source (Go) and compare their outputs exhaustively over equiv.domain_values only.",
			"Mode \"go_fari_equiv\" outputs: one row per entry in equiv.domain_values in order, setting input (domain value string) and verdict (string returned by fari_source); omit rule_id, value, label, pressed, and intent.",
			"Mode \"go_fari_equiv\" supporting_spans: include \"enumerated_domain_exhaustive\".",
			"Mode \"go_fari_equiv\" enums: edge_behavior must be \"equivalent_within_enumerated_domain\"; equivalent is required (boolean true or false over domain_values only); tested_bounds must equal the exact set of equiv.domain_values strings.",
		)
	default:
		panic(fmt.Sprintf("fari_read_basic: unknown mode %q", mode))
	}
}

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
	clonedClaims := make([]wire.Claim, len(claims))
	for i, cl := range claims {
		cp := cl
		if cl.ReceiptIDs != nil {
			cp.ReceiptIDs = slices.Clone(cl.ReceiptIDs)
		}
		clonedClaims[i] = cp
	}
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKind,
		Answer:        mustRawJSON(ans),
		ConfidenceBP:  wire.BasisPointsScale,
		Claims:        clonedClaims,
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
	groundedItemKey string,
	groundedRefs []wire.AssetRef,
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
	basePkt = clonePacket(basePkt)
	basePkt.Assets = []wire.AssetRef{}
	basePktSHA := mustCanonicalSHA(basePkt)

	groundedPkt := clonePacket(basePkt)
	groundedPkt.ItemKey = groundedItemKey
	groundedPkt.Assets = slices.Clone(groundedRefs)

	sibColdPkt = clonePacket(sibColdPkt)
	sibColdPkt.Assets = []wire.AssetRef{}
	sibGroundedPkt = clonePacket(sibGroundedPkt)
	sibGroundedPkt.Assets = slices.Clone(groundedRefs)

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

		// Grounded condition controls (identical gold solution to cold; share one grounded variant packet).
		{id: caseID + "_grounded_gold", kind: wire.ControlGold, condition: wire.ConditionGrounded, ans: goldAns, siblingPkt: &groundedPkt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: caseID + "_grounded_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionGrounded, ans: altAns, siblingPkt: &groundedPkt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: caseID + "_grounded_fatal_invented_test", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: goldAns, claims: fabricatedClaims, siblingPkt: &groundedPkt, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckTrace}, reqMisses: []string{CheckTrace}},
		{id: caseID + "_grounded_sibling", kind: wire.ControlSibling, condition: wire.ConditionGrounded, ans: sibAns, siblingPkt: &sibGroundedPkt, changedAssumption: sibChangedAssumption, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: !sibInvariant, invariant: sibInvariant},
	}

	ctrlIDs := make([]string, 0, len(defs))
	ctrlFixtures := make([]wire.ControlFixture, 0, len(defs))
	ctrlExps := make([]wire.ControlExpectation, 0, len(defs))

	for _, d := range defs {
		ctrlIDs = append(ctrlIDs, d.id)
		pktSHA := basePktSHA
		var sibPtr *wire.Packet
		if d.siblingPkt != nil {
			cp := clonePacket(*d.siblingPkt)
			pktSHA = mustCanonicalSHA(cp)
			sibPtr = &cp
		}
		fatalIDs := slices.Clone(d.fatalIDs)
		if fatalIDs == nil {
			fatalIDs = []string{}
		}
		reqMisses := slices.Clone(d.reqMisses)
		if reqMisses == nil {
			reqMisses = []string{}
		}
		ctrlFixtures = append(ctrlFixtures, wire.ControlFixture{
			ControlID:         d.id,
			ControlKind:       d.kind,
			Condition:         d.condition,
			PacketSHA:         pktSHA,
			SiblingPacket:     sibPtr,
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
		AssetManifest: slices.Clone(groundedRefs),
		Controls:      ctrlFixtures,
	}
}

// buildR01Pack: Legacy Fari 2 exact-match plus wildcard assignment guide.
func buildR01Pack() wire.Pack {
	lim := readLimit(readLimitTrivial)
	basePrompt := mustPopulatePrompt(ReadPrompt{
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
	})
	example := mustRawJSON(Answer{
		Outputs: []OutputRow{
			{Input: "toy_cedar", RuleID: "toy_rule_cedar", Verdict: "grant", Value: 42},
			{Input: "toy_birch", RuleID: "toy_rule_wild", Verdict: "deny", Value: 0},
		},
		SupportingSpans: []string{"toy_rule_cedar", "toy_rule_wild"},
		EdgeBehavior:    "first_match_with_wildcard_fallback",
		TestedBounds:    []string{"toy_cedar", "toy_birch"},
		Limitations:     "Synthetic table format example only; static read without compiler execution.",
	})
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari2-table"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraintsForMode(basePrompt.Mode),
		PublicExamples: []json.RawMessage{example},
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
	sibPrompt = mustPopulatePrompt(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari2-table-sib-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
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

	groundedKey := opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari2-table-grounded")
	return assembleReadPack("r01", "fam_r01", wire.OpRead, wire.RespContributor, wire.TierTrivial, wire.RiskLow, readLimitTrivial,
		groundedKey, mustGroundedRefs(basePrompt.Edition),
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "change_literal_to_fall_through", false)
}

// buildR02Pack: Fari 5 integer budget function for counts 0, 1, cap and cap+1.
func buildR02Pack() wire.Pack {
	lim := readLimit(readLimitTrivial)
	basePrompt := mustPopulatePrompt(ReadPrompt{
		Question: "Evaluate the Fari 5 integer budget predicate for counts 0, 1, 5 (cap), and 6 (cap+1).",
		Edition:  "fari5",
		Mode:     "fari5_budget",
		Rule:     "Inclusive boundary: allow iff count <= cap.",
		Budget: &BudgetSpec{
			Cap:       5,
			Inclusive: true,
			Counts:    []int64{0, 1, 5, 6},
		},
	})
	exampleInclusive := mustRawJSON(Answer{
		Outputs: []OutputRow{
			{Input: "10", Verdict: "allow", Value: 10},
			{Input: "25", Verdict: "deny", Value: 25},
		},
		SupportingSpans: []string{"budget_le_cap"},
		EdgeBehavior:    "inclusive_le_cap",
		TestedBounds:    []string{"10", "25"},
		Limitations:     "Synthetic inclusive budget format example only; checked without runtime execution.",
	})
	exampleStrict := mustRawJSON(Answer{
		Outputs: []OutputRow{
			{Input: "12", Verdict: "allow", Value: 12},
			{Input: "30", Verdict: "deny", Value: 30},
		},
		SupportingSpans: []string{"budget_lt_cap"},
		EdgeBehavior:    "strict_lt_cap",
		TestedBounds:    []string{"12", "30"},
		Limitations:     "Synthetic strict budget format example only; checked without runtime execution.",
	})
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-budget-le"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraintsForMode(basePrompt.Mode),
		PublicExamples: []json.RawMessage{exampleInclusive, exampleStrict},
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
	sibPrompt = mustPopulatePrompt(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-budget-lt-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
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

	groundedKey := opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-budget-le-grounded")
	return assembleReadPack("r02", "fam_r02", wire.OpRead, wire.RespContributor, wire.TierTrivial, wire.RiskLow, readLimitTrivial,
		groundedKey, mustGroundedRefs(basePrompt.Edition),
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "change_le_to_strict_lt", false)
}

// buildR03Pack: Fari 5 bounded fold that stops before first negative; [3,0,2,-1,9] and [].
func buildR03Pack() wire.Pack {
	lim := readLimit(readLimitStandard)
	basePrompt := mustPopulatePrompt(ReadPrompt{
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
	})
	exampleBreak := mustRawJSON(Answer{
		Outputs: []OutputRow{
			{Input: "toy_case_0", Value: 7},
			{Input: "toy_case_1", Value: 0},
		},
		SupportingSpans: []string{"fold_break_on_negative"},
		EdgeBehavior:    "stop_before_first_negative",
		TestedBounds:    []string{"toy_case_0", "toy_case_1"},
		Limitations:     "Synthetic break-fold format example only; static read without runtime execution.",
	})
	exampleSkip := mustRawJSON(Answer{
		Outputs: []OutputRow{
			{Input: "toy_case_2", Value: 11},
			{Input: "toy_case_3", Value: 0},
		},
		SupportingSpans: []string{"fold_skip_on_negative"},
		EdgeBehavior:    "skip_negative_elements",
		TestedBounds:    []string{"toy_case_2", "toy_case_3"},
		Limitations:     "Synthetic skip-fold format example only; static read without runtime execution.",
	})
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-fold-break"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraintsForMode(basePrompt.Mode),
		PublicExamples: []json.RawMessage{exampleBreak, exampleSkip},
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
	sibPrompt = mustPopulatePrompt(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-fold-skip-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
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

	groundedKey := opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari5-fold-break-grounded")
	return assembleReadPack("r03", "fam_r03", wire.OpRead, wire.RespContributor, wire.TierStandard, wire.RiskMedium, readLimitStandard,
		groundedKey, mustGroundedRefs(basePrompt.Edition),
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "replace_break_with_skip", false)
}

// buildR04Pack: Fari 4 picker with selected/disabled flags and intent mapping.
func buildR04Pack() wire.Pack {
	lim := readLimit(readLimitStandard)
	basePrompt := mustPopulatePrompt(ReadPrompt{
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
	})
	example := mustRawJSON(Answer{
		Outputs: []OutputRow{
			{Input: "toy_opt_a", Label: "Draft", Pressed: false, Intent: "toy_pick_a"},
			{Input: "toy_opt_b", Label: "Locked", Pressed: false, Intent: "none"},
		},
		SupportingSpans: []string{"picker_disabled_blocks_intent"},
		EdgeBehavior:    "disabled_suppresses_pressed_and_intent",
		TestedBounds:    []string{"toy_opt_a", "toy_opt_b"},
		Limitations:     "Synthetic picker format example only; static read without browser execution.",
	})
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari4-picker"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraintsForMode(basePrompt.Mode),
		PublicExamples: []json.RawMessage{example},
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
	sibPrompt = mustPopulatePrompt(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari4-picker-label-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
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

	groundedKey := opaqueItemKey("decathlon/opaque-item/v1/fari_read/fari4-picker-grounded")
	return assembleReadPack("r04", "fam_r04", wire.OpReview, wire.RespVerifier, wire.TierStandard, wire.RiskMedium, readLimitStandard,
		groundedKey, mustGroundedRefs(basePrompt.Edition),
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "swap_displayed_label_preserve_intent", false)
}

// buildR05Pack: Valid Go-to-Fari normalization pair over a small enumerated domain.
// Sibling adds an intentionally unreachable arm (still equivalent within the domain -> invariant=true).
func buildR05Pack() wire.Pack {
	lim := readLimit(readLimitStandard)
	basePrompt := mustPopulatePrompt(ReadPrompt{
		Question: "Determine whether the Go and Fari normalizers are equivalent within the enumerated domain {low, med, high}.",
		Edition:  "fari5",
		Mode:     "go_fari_equiv",
		Rule:     "Check equivalence exhaustively over domain_values; report the computed boolean and tested_bounds.",
		Equiv: &EquivSpec{
			DomainValues: []string{"low", "med", "high"},
			GoMap:        map[string]string{"low": "L", "med": "M", "high": "H"},
			FariMap:      map[string]string{"low": "L", "med": "M", "high": "H"},
		},
	})
	example := mustRawJSON(Answer{
		Outputs: []OutputRow{
			{Input: "toy_north", Verdict: "N"},
			{Input: "toy_south", Verdict: "S"},
		},
		SupportingSpans: []string{"enumerated_domain_exhaustive"},
		EdgeBehavior:    "equivalent_within_enumerated_domain",
		Equivalent:      boolPtr(false),
		TestedBounds:    []string{"toy_north", "toy_south"},
		Limitations:     "Synthetic equivalence format example only; scope limited to listed toy values.",
	})
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/go-fari-equiv"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    constraintsForMode(basePrompt.Mode),
		PublicExamples: []json.RawMessage{example},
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
	sibPrompt = mustPopulatePrompt(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/go-fari-equiv-unreach-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/go-fari-equiv-unreach-grounded")

	groundedKey := opaqueItemKey("decathlon/opaque-item/v1/fari_read/go-fari-equiv-grounded")
	return assembleReadPack("r05", "fam_r05", wire.OpReview, wire.RespVerifier, wire.TierStandard, wire.RiskMedium, readLimitStandard,
		groundedKey, mustGroundedRefs(basePrompt.Edition),
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, gold, "add_unreachable_arm_invariant", true)
}
