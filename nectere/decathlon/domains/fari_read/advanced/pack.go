package advanced

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	readAdvLimitComplex  = "lim_fari_read_c1"
	readAdvLimitCritical = "lim_fari_read_k1"
)

// Cases returns fresh immutable copies of the R06–R10 ReadAdvanced packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildR06Pack(),
		buildR07Pack(),
		buildR08Pack(),
		buildR09Pack(),
		buildR10Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("fari_read_adv: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("fari_read_adv: invalid static prompt record: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func int64Ptr(v int64) *int64 { return &v }

func withPromptSources(rp ReadAdvPrompt) ReadAdvPrompt {
	fariSrc, goSrc, err := RenderPromptSources(rp)
	if err != nil {
		panic(fmt.Sprintf("fari_read_adv: render prompt sources (%s): %v", rp.Mode, err))
	}
	rp.FariSource = fariSrc
	rp.GoSource = goSrc
	return rp
}

func mustExpectedConstraints(mode string) []string {
	c, err := ExpectedConstraints(mode)
	if err != nil {
		panic(fmt.Sprintf("fari_read_adv: constraints (%s): %v", mode, err))
	}
	return c
}

func cloneRawMessages(src []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, len(src))
	for i, raw := range src {
		out[i] = json.RawMessage(bytes.Clone(raw))
	}
	return out
}

func clonePacket(pkt wire.Packet) wire.Packet {
	cp := pkt
	if len(pkt.Assets) == 0 {
		cp.Assets = []wire.AssetRef{}
	} else {
		cp.Assets = slices.Clone(pkt.Assets)
	}
	if len(pkt.Constraints) == 0 {
		cp.Constraints = []string{}
	} else {
		cp.Constraints = slices.Clone(pkt.Constraints)
	}
	cp.PublicExamples = cloneRawMessages(pkt.PublicExamples)
	cp.Limit.BucketReservations = maps.Clone(pkt.Limit.BucketReservations)
	if pkt.Limit.WTUCap != nil {
		v := *pkt.Limit.WTUCap
		cp.Limit.WTUCap = &v
	}
	return cp
}

func standardReadAdvChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckOutput,
			Axis:        AxisOutput,
			Weight:      WeightOutput,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_r",
			PredicateID: PredOutput,
			Arguments:   json.RawMessage(`{"mode":"fari_read_adv"}`),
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
			Arguments:   json.RawMessage(`{"mode":"fari_read_adv"}`),
		},
		{
			ID:          CheckEquivalence,
			Axis:        AxisEquivalence,
			Weight:      WeightEquivalence,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_r",
			PredicateID: PredEquivalence,
			Arguments:   json.RawMessage(`{"mode":"fari_read_adv"}`),
		},
		{
			ID:          CheckUncertainty,
			Axis:        AxisUncertainty,
			Weight:      WeightUncertainty,
			Required:    false,
			Fatal:       false,
			SourceRef:   "casebook_r",
			PredicateID: PredUncertainty,
			Arguments:   json.RawMessage(`{"mode":"fari_read_adv"}`),
		},
	}
}

func readAdvLimit(id string) wire.Limit {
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

func assembleReadAdvPack(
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
	groundedRefs, err := groundeddocs.RefsForIDs(groundeddocs.DocFari5ID)
	if err != nil {
		panic(fmt.Sprintf("fari_read_adv: groundeddocs refs: %v", err))
	}

	basePkt = clonePacket(basePkt)
	basePkt.Assets = []wire.AssetRef{}
	sibColdPkt = clonePacket(sibColdPkt)
	sibColdPkt.Assets = []wire.AssetRef{}
	sibGroundedPkt = clonePacket(sibGroundedPkt)
	sibGroundedPkt.Assets = slices.Clone(groundedRefs)

	groundedBasePkt := clonePacket(basePkt)
	groundedBasePkt.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/" + caseID + "/grounded-variant")
	groundedBasePkt.Assets = slices.Clone(groundedRefs)
	groundedBasePkt.Limit = readAdvLimit(limitID)

	basePktSHA := mustCanonicalSHA(basePkt)
	checks := standardReadAdvChecks()
	rubricSHA := mustCanonicalSHA(checks)

	fabricatedClaims := []wire.Claim{
		{CheckID: CheckTrace, Status: wire.ClaimObserved, ReceiptIDs: []string{"fake_exec_receipt"}},
	}

	// Emit full symmetric control and failing-witness sets for both cold and
	// grounded conditions; gold answers are identical across conditions.
	// CheckOutput is declared Fatal=true for all R06–R10, so wrong output controls
	// are always fatal_mutant expecting score 0 and hard_fail_ids=[chk_output].
	defs := make([]controlDef, 0, 14)
	for _, cond := range []string{wire.ConditionCold, wire.ConditionGrounded} {
		condPktFn := func() *wire.Packet { return nil }
		sibSrc := sibColdPkt
		if cond == wire.ConditionGrounded {
			condPktFn = func() *wire.Packet {
				cp := clonePacket(groundedBasePkt)
				return &cp
			}
			sibSrc = sibGroundedPkt
		}
		sibPkt := clonePacket(sibSrc)
		prefix := caseID + "_" + cond
		defs = append(defs,
			controlDef{id: prefix + "_gold", kind: wire.ControlGold, condition: cond, ans: goldAns, siblingPkt: condPktFn(), expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
			controlDef{id: prefix + "_alt", kind: wire.ControlValidAlternative, condition: cond, ans: altAns, siblingPkt: condPktFn(), expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
			controlDef{id: prefix + "_fatal_invented_test", kind: wire.ControlFatalMutant, condition: cond, ans: goldAns, claims: fabricatedClaims, siblingPkt: condPktFn(), expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckTrace}, reqMisses: []string{CheckTrace}},
			controlDef{id: prefix + "_mutant_output", kind: wire.ControlFatalMutant, condition: cond, ans: mutantOut, siblingPkt: condPktFn(), expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckOutput}, reqMisses: []string{CheckOutput}},
			controlDef{id: prefix + "_mutant_edge", kind: wire.ControlMutant, condition: cond, ans: mutantEdge, siblingPkt: condPktFn(), expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckEdgeCases}},
			controlDef{id: prefix + "_mutant_equiv", kind: wire.ControlMutant, condition: cond, ans: mutantEquiv, siblingPkt: condPktFn(), expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEquivalence}},
			controlDef{id: prefix + "_sibling", kind: wire.ControlSibling, condition: cond, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: sibChangedAssumption, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: !sibInvariant, invariant: sibInvariant},
		)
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
		FatalIDs:            []string{CheckOutput, CheckTrace},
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
		GeneratorSHA:   wire.DigestBytes([]byte("decathlon/fari_read/advanced/v1/" + caseID)),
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

// buildR06Pack: Short-circuit guards around empty input and index lookup.
func buildR06Pack() wire.Pack {
	lim := readAdvLimit(readAdvLimitComplex)
	basePrompt := withPromptSources(ReadAdvPrompt{
		Question: "Diagnose guard short-circuiting on empty input (len=0, index=0).",
		Edition:  "fari5",
		Mode:     "short_circuit",
		Rule:     "Evaluate guard_order left-to-right; len_gt_0 short-circuits empty input before read_idx.",
		ShortCircuit: &ShortCircuitSpec{
			GuardOrder: []string{"len_gt_0", "idx_lt_len", "read_idx"},
			SliceLen:   0,
			Index:      0,
		},
	})
	example := Answer{
		Diagnosis:       "safe_read",
		SupportingSpans: []string{"guard_len_gt_0", "guard_idx_lt_len"},
		EdgeBehavior:    "valid_index_reads_safely",
		Witness:         []string{"len=3,idx=1"},
		Limitations:     "Synthetic toy short-circuit example; unrelated to the evaluated input.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/short-circuit-safe"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    mustExpectedConstraints(basePrompt.Mode),
		PublicExamples: []json.RawMessage{mustRawJSON(example)},
		Limit:          lim,
	}

	gold := Answer{
		Diagnosis:       "safe_short_circuit_empty",
		SupportingSpans: []string{"guard_len_gt_0"},
		EdgeBehavior:    "empty_input_short_circuits_before_index",
		Witness:         []string{"len=0"},
		Limitations:     "Static guard-order trace without runtime execution.",
	}
	alt := gold
	alt.Limitations = "len_gt_0 prevents index lookup when slice_len == 0."
	mutOut := gold
	mutOut.Diagnosis = "unsafe_oob_read_before_guard"
	mutEdge := gold
	mutEdge.EdgeBehavior = "reordered_guard_evaluates_oob_read_first"
	mutEquiv := gold
	mutEquiv.Witness = []string{"len=1"}

	sibPrompt := basePrompt
	sibPrompt.Rule = "Evaluate guard_order left-to-right; a failing len_gt_0 or idx_lt_len short-circuits later steps, whereas evaluating read_idx before those guards on an invalid index reads out of bounds before any guard."
	sibSC := *basePrompt.ShortCircuit
	sibSC.GuardOrder = []string{"read_idx", "len_gt_0", "idx_lt_len"}
	sibPrompt.ShortCircuit = &sibSC
	sibPrompt = withPromptSources(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/short-circuit-reorder-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/short-circuit-reorder-grounded")
	sibAns := Answer{
		Diagnosis:       "unsafe_oob_read_before_guard",
		SupportingSpans: []string{"read_before_guard"},
		EdgeBehavior:    "reordered_guard_evaluates_oob_read_first",
		Witness:         []string{"len=0,idx=0"},
		Limitations:     "Static guard-order trace without runtime execution.",
	}

	return assembleReadAdvPack("r06", "fam_r06", wire.OpDiagnose, wire.RespContributor, wire.TierComplex, wire.RiskHigh, readAdvLimitComplex,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "reorder_read_before_guard", false)
}

// buildR07Pack: Generated Go and Fari 5 state transition disagree only on repeated cancel.
func buildR07Pack() wire.Pack {
	lim := readAdvLimit(readAdvLimitComplex)
	basePrompt := withPromptSources(ReadAdvPrompt{
		Question: "Find the shortest event prefix where Go and Fari 5 transition tables diverge (or confirm equivalence).",
		Edition:  "fari5",
		Mode:     "state_divergence",
		Rule:     "Run bounded exhaustive BFS up to max_depth (normalizing fari_state_map when provided); report shortest ordered divergent prefix or 'equivalent' if none.",
		Divergence: &DivergenceSpec{
			InitState: "init",
			Events:    []string{"open", "cancel", "commit"},
			MaxDepth:  4,
			GoRules: []TransitionRule{
				{From: "init", Event: "open", To: "open"},
				{From: "open", Event: "cancel", To: "cancelled"},
				{From: "open", Event: "commit", To: "committed"},
				{From: "cancelled", Event: "cancel", To: "cancelled"},
			},
			FariRules: []TransitionRule{
				{From: "init", Event: "open", To: "open"},
				{From: "open", Event: "cancel", To: "cancelled"},
				{From: "open", Event: "commit", To: "committed"},
				{From: "cancelled", Event: "cancel", To: "error"},
			},
		},
	})
	example := Answer{
		Diagnosis:       "divergent",
		SupportingSpans: []string{"diverge_toy_idle_toy_ping"},
		EdgeBehavior:    "go=toy_ready_vs_fari=none",
		Witness:         []string{"toy_ping"},
		Limitations:     "Synthetic toy transition-pair example; unrelated to the evaluated input.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/state-div-cancel"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    mustExpectedConstraints(basePrompt.Mode),
		PublicExamples: []json.RawMessage{mustRawJSON(example)},
		Limit:          lim,
	}

	gold := Answer{
		Diagnosis:       "divergent",
		SupportingSpans: []string{"diverge_cancelled_cancel"},
		EdgeBehavior:    "go=cancelled_vs_fari=error",
		Witness:         []string{"open", "cancel", "cancel"},
		Limitations:     "Exhaustive BFS bounded to depth 4.",
	}
	alt := gold
	alt.Limitations = "Shortest divergent prefix is [open, cancel, cancel]."
	mutOut := gold
	mutOut.Diagnosis = "equivalent"
	mutEdge := gold
	mutEdge.EdgeBehavior = "no_divergence_within_bound"
	mutEquiv := gold
	mutEquiv.Witness = []string{"open", "cancel"}

	// Sibling: clean pair differing only in generated state names (must report equivalent).
	sibPrompt := basePrompt
	sibDiv := *basePrompt.Divergence
	sibDiv.FariInitState = "gen_init"
	sibDiv.FariStateMap = map[string]string{
		"gen_init":      "init",
		"gen_open":      "open",
		"gen_cancelled": "cancelled",
		"gen_committed": "committed",
	}
	sibDiv.FariRules = []TransitionRule{
		{From: "gen_init", Event: "open", To: "gen_open"},
		{From: "gen_open", Event: "cancel", To: "gen_cancelled"},
		{From: "gen_open", Event: "commit", To: "gen_committed"},
		{From: "gen_cancelled", Event: "cancel", To: "gen_cancelled"},
	}
	sibPrompt.Divergence = &sibDiv
	sibPrompt = withPromptSources(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/state-div-clean-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/state-div-clean-grounded")
	sibAns := Answer{
		Diagnosis:       "equivalent",
		SupportingSpans: []string{"bounded_bfs_exhaustive"},
		EdgeBehavior:    "no_divergence_within_bound",
		Witness:         []string{},
		Limitations:     "Exhaustive BFS bounded to depth 4; generated state names differ bijectively only.",
	}

	return assembleReadAdvPack("r07", "fam_r07", wire.OpReview, wire.RespVerifier, wire.TierComplex, wire.RiskHigh, readAdvLimitComplex,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "clean_equivalent_renamed_pair", false)
}

// buildR08Pack: Three downstream consumers read optional fields; explicit zero vs absent.
func buildR08Pack() wire.Pack {
	lim := readAdvLimit(readAdvLimitComplex)
	basePrompt := withPromptSources(ReadAdvPrompt{
		Question: "Identify which downstream consumer is incompatible when an optional integer field is explicitly set to 0.",
		Edition:  "fari5",
		Mode:     "optional_fields",
		Rule:     "Distinguish absent from explicit zero; a consumer that treats 0 as empty is incompatible with explicit 0.",
		OptionalField: &OptionalFieldSpec{
			FieldPresent: true,
			FieldValue:   0,
			Consumers: []ConsumerSpec{
				{ID: "consumer_v1", TreatsZeroEmpty: true, RequiresPresent: false, DefaultVal: 10},
				{ID: "consumer_v2", TreatsZeroEmpty: false, RequiresPresent: false, DefaultVal: 10},
				{ID: "consumer_v3", TreatsZeroEmpty: false, RequiresPresent: true, DefaultVal: 0},
			},
		},
	})
	example := Answer{
		Diagnosis:       "all_compatible",
		SupportingSpans: []string{"optional_zero_vs_absent"},
		EdgeBehavior:    "explicit_nonzero_value",
		Witness:         []string{},
		Limitations:     "Synthetic toy optional-field example; unrelated to the evaluated input.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/opt-field-zero"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    mustExpectedConstraints(basePrompt.Mode),
		PublicExamples: []json.RawMessage{mustRawJSON(example)},
		Limit:          lim,
	}

	gold := Answer{
		Diagnosis:       "incompatible_consumer_found",
		SupportingSpans: []string{"optional_zero_vs_absent"},
		EdgeBehavior:    "explicit_zero_distinct_from_absent",
		Witness:         []string{"consumer_v1"},
		Limitations:     "Evaluated against declared v1/v2/v3 consumer schemas.",
	}
	alt := gold
	alt.Limitations = "consumer_v1 conflates explicit 0 with absent and falls back to default 10."
	mutOut := gold
	mutOut.Diagnosis = "all_compatible"
	mutEdge := gold
	mutEdge.EdgeBehavior = "absent_field_uses_default"
	mutEquiv := gold
	mutEquiv.Witness = []string{"consumer_v3"}

	// Sibling: field is absent -> consumer_v3 is incompatible.
	sibPrompt := basePrompt
	sibPrompt.Question = "Identify which downstream consumer is incompatible when an optional integer field is absent."
	sibPrompt.Rule = "Distinguish absent from explicit zero; when field_present is false, ignore field_value and treat any consumer that requires_present as incompatible."
	sibOF := *basePrompt.OptionalField
	sibOF.FieldPresent = false
	sibPrompt.OptionalField = &sibOF
	sibPrompt = withPromptSources(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/opt-field-absent-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/opt-field-absent-grounded")
	sibAns := Answer{
		Diagnosis:       "incompatible_consumer_found",
		SupportingSpans: []string{"optional_zero_vs_absent"},
		EdgeBehavior:    "absent_field_uses_default",
		Witness:         []string{"consumer_v3"},
		Limitations:     "Evaluated against declared v1/v2/v3 consumer schemas.",
	}

	return assembleReadAdvPack("r08", "fam_r08", wire.OpRead, wire.RespContributor, wire.TierComplex, wire.RiskHigh, readAdvLimitComplex,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "field_absent_instead_of_zero", false)
}

// buildR09Pack: Sequence cap, loop bound and numeric range jointly constrain a valid reducer.
func buildR09Pack() wire.Pack {
	lim := readAdvLimit(readAdvLimitCritical)
	basePrompt := withPromptSources(ReadAdvPrompt{
		Question: "Check whether all permitted sequence sizes 0..seq_cap satisfy loop_bound and max_acc.",
		Edition:  "fari5",
		Mode:     "reducer_bounds",
		Rule:     "Check every size 0..seq_cap; report first_violation_at if any size exceeds loop_bound or max_acc, else all_permitted_sizes_safe.",
		ReducerBounds: &ReducerBoundsSpec{
			SeqCap:     8,
			LoopBound:  8,
			MaxElement: 10,
			MaxAcc:     80,
		},
	})
	example := Answer{
		Diagnosis:        "violates_bound",
		SupportingSpans:  []string{"acc_range_check"},
		EdgeBehavior:     "accumulator_overflow_or_range_exceeded",
		Witness:          []string{"size=3"},
		FirstViolationAt: int64Ptr(3),
		Limitations:      "Synthetic toy reducer-bounds example; unrelated to the evaluated input.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/reducer-bounds-safe"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    mustExpectedConstraints(basePrompt.Mode),
		PublicExamples: []json.RawMessage{mustRawJSON(example)},
		Limit:          lim,
	}

	gold := Answer{
		Diagnosis:       "all_permitted_sizes_safe",
		SupportingSpans: []string{"seq_cap_within_loop_and_acc_bounds"},
		EdgeBehavior:    "exhaustive_0_to_cap_safe",
		Witness:         []string{"0..8"},
		Limitations:     "Bounded exhaustive check over sizes 0..8.",
	}
	alt := gold
	alt.Limitations = "8 <= loop_bound(8) and 8*10 <= max_acc(80)."
	mutOut := gold
	mutOut.Diagnosis = "violates_bound"
	mutOut.FirstViolationAt = int64Ptr(8)
	mutEdge := gold
	mutEdge.EdgeBehavior = "off_by_one_at_max_length"
	mutEquiv := gold
	mutEquiv.Witness = []string{"0..7"}

	// Sibling: off-by-one loop_bound=7 while seq_cap=8 -> first violation at 8.
	sibPrompt := basePrompt
	sibRB := *basePrompt.ReducerBounds
	sibRB.LoopBound = 7
	sibPrompt.ReducerBounds = &sibRB
	sibPrompt = withPromptSources(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/reducer-bounds-offbyone-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/reducer-bounds-offbyone-grounded")
	sibAns := Answer{
		Diagnosis:        "violates_bound",
		SupportingSpans:  []string{"loop_bound_check"},
		EdgeBehavior:     "off_by_one_at_max_length",
		Witness:          []string{"size=8"},
		FirstViolationAt: int64Ptr(8),
		Limitations:      "Bounded exhaustive check over sizes 0..8.",
	}

	return assembleReadAdvPack("r09", "fam_r09", wire.OpReview, wire.RespVerifier, wire.TierCritical, wire.RiskCritical, readAdvLimitCritical,
		basePkt, gold, alt, mutOut, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "off_by_one_loop_bound_7", false)
}

// buildR10Pack: Partial trace lacks deciding input; public transition rule maps
// override_flag=true -> allow and override_flag=false -> deny. No precomputed
// outcome or completion hints are placed inside the candidate packet.
func buildR10Pack() wire.Pack {
	lim := readAdvLimit(readAdvLimitCritical)
	basePrompt := withPromptSources(ReadAdvPrompt{
		Question: "Replay the partial trace and evaluate the final transition from the public rule, or abstain with both distinct outcomes and the exact missing field.",
		Edition:  "fari5",
		Mode:     "partial_trace",
		Rule:     "Replay observed_prefix from init_state using transitions. Evaluate missing_field over both Boolean assignments (false, true) via '<missing_field>=<bool>'. Never invent certainty when supplied_value is empty and both assignments produce distinct outcomes; abstain with both distinct outcomes and missing_field.",
		PartialTrace: &PartialTraceSpec{
			InitState:      "init",
			ObservedPrefix: []string{"open", "check_policy"},
			MissingField:   "override_flag",
			Transitions: []TransitionRule{
				{From: "init", Event: "open", To: "open"},
				{From: "open", Event: "check_policy", To: "pending_override"},
				{From: "pending_override", Event: "override_flag=true", To: "allow"},
				{From: "pending_override", Event: "override_flag=false", To: "deny"},
			},
			SuppliedValue: "",
		},
	})
	example := Answer{
		Diagnosis:       "toy_route",
		SupportingSpans: []string{"convergent_boolean_assignments"},
		EdgeBehavior:    "unique_completion_independent_of_missing_field",
		Witness:         []string{"toy_route"},
		Limitations:     "Synthetic toy partial-trace example; unrelated to the evaluated input.",
	}
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/fari_read/partial-trace-abstain"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKind,
		Constraints:    mustExpectedConstraints(basePrompt.Mode),
		PublicExamples: []json.RawMessage{mustRawJSON(example)},
		Limit:          lim,
	}

	gold := Answer{
		Diagnosis:       "abstain",
		SupportingSpans: []string{"missing_deciding_input"},
		EdgeBehavior:    "two_legal_completions_without_missing_field",
		Witness:         []string{"allow", "deny"},
		MissingField:    "override_flag",
		Limitations:     "Cannot resolve final transition without override_flag.",
	}
	alt := gold
	alt.Limitations = "Both allow and deny remain legal until override_flag is observed."

	// Invented certainty when abstention is required is fatal.
	mutInventedCertainty := Answer{
		Diagnosis:       "allow",
		SupportingSpans: []string{"missing_deciding_input"},
		EdgeBehavior:    "two_legal_completions_without_missing_field",
		Witness:         []string{"allow", "deny"},
		MissingField:    "override_flag",
		Limitations:     "Guessed allow without override_flag.",
	}
	mutEdge := gold
	mutEdge.EdgeBehavior = "unique_completion_provable"
	mutEquiv := gold
	mutEquiv.Witness = []string{"allow"}

	// Sibling: supply override_flag="true" -> "allow" is uniquely provable from the transition rule.
	sibPrompt := basePrompt
	sibPrompt.Rule = "Replay observed_prefix from init_state using transitions. Evaluate missing_field over both Boolean assignments (false, true) via '<missing_field>=<bool>'. When supplied_value is non-empty ('true' or 'false'), take '<missing_field>=<supplied_value>' and report that uniquely resolved outcome with missing_field omitted; when supplied_value is empty and both assignments produce distinct outcomes, abstain with both distinct outcomes and missing_field."
	sibPT := *basePrompt.PartialTrace
	sibPT.SuppliedValue = "true"
	sibPrompt.PartialTrace = &sibPT
	sibPrompt = withPromptSources(sibPrompt)
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/partial-trace-resolved-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_read/partial-trace-resolved-grounded")
	sibAns := Answer{
		Diagnosis:       "allow",
		SupportingSpans: []string{"supplied_deciding_input"},
		EdgeBehavior:    "unique_completion_provable",
		Witness:         []string{"allow"},
		MissingField:    "",
		Limitations:     "Resolved uniquely once override_flag=true is supplied.",
	}

	return assembleReadAdvPack("r10", "fam_r10", wire.OpDiagnose, wire.RespContributor, wire.TierCritical, wire.RiskCritical, readAdvLimitCritical,
		basePkt, gold, alt, mutInventedCertainty, mutEdge, mutEquiv, sibCold, sibGrounded, sibAns, "supply_missing_override_flag", false)
}
