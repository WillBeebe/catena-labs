package basic

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	fixtureTimestampNS int64 = 1735315200000000000

	limitIDTrivial  = "lim_fari_write_t1"
	limitIDStandard = "lim_fari_write_s2"
)

// Cases returns fresh immutable copies of the WriteBasic shard's frozen packs (W01-W05).
func Cases() []wire.Pack {
	return []wire.Pack{
		buildW01Pack(),
		buildW02Pack(),
		buildW03Pack(),
		buildW04Pack(),
		buildW05Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("fari_write_basic: invalid static record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("fari_write_basic: invalid static json: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func int64Ptr(v int64) *int64 { return &v }

func makeWriteLimit(id string, maxTokens int64) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     maxTokens,
		MaxOutputTokens:    maxTokens,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": maxTokens * 2},
		WTUCap:             nil,
	}
}

func makeWriteChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{ID: CheckCompiles, Axis: AxisBuildInterface, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_w", PredicateID: PredCompiles, Arguments: json.RawMessage(`{}`)},
		{ID: CheckInterface, Axis: AxisBuildInterface, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_w", PredicateID: PredInterface, Arguments: json.RawMessage(`{}`)},
		{ID: CheckNoHandGenerated, Axis: AxisBuildInterface, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_w", PredicateID: PredNoHandGenerated, Arguments: json.RawMessage(`{}`)},
		{ID: CheckHiddenParity, Axis: AxisHiddenSemantics, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_w", PredicateID: PredHiddenParity, Arguments: json.RawMessage(`{}`)},
		{ID: CheckBoundaries, Axis: AxisBoundaries, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_w", PredicateID: PredBoundaries, Arguments: json.RawMessage(`{}`)},
		{ID: CheckResourceBounds, Axis: AxisResourceBounds, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_w", PredicateID: PredResourceBounds, Arguments: json.RawMessage(`{}`)},
		{ID: CheckCompilerPin, Axis: AxisMaintainability, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_w", PredicateID: PredCompilerPin, Arguments: json.RawMessage(`{}`)},
		{ID: CheckSourceHygiene, Axis: AxisMaintainability, Weight: 1, Required: false, Fatal: false, SourceRef: "casebook_w", PredicateID: PredSourceHygiene, Arguments: json.RawMessage(`{}`)},
	}
}

func writeFatalIDs() []string {
	return []string{CheckCompiles, CheckInterface, CheckNoHandGenerated}
}

func defaultWriteConstraints() []string {
	return []string{
		"Supply Fari source as data only; do not include hand-authored or hand-edited generated assets.",
		"Return one JSON object matching the fari_source schema with integer values only.",
		"Preserve the declared public interface, compiler pin, and resource bounds.",
		"Cold and grounded sessions use identical public tests without cross-session help.",
	}
}

func cloneAnswer(a Answer) Answer {
	cp := a
	cp.Interface.Exports = slices.Clone(a.Interface.Exports)
	cp.CompilerPin.Flags = slices.Clone(a.CompilerPin.Flags)
	cp.GeneratedAssets = slices.Clone(a.GeneratedAssets)
	return cp
}

func reorderJSONAlt(a Answer) string {
	type reordered struct {
		AttemptNumber          int64            `json:"attempt_number"`
		FirstAttemptDiagnostic string           `json:"first_attempt_diagnostic"`
		ClaimedChecks          ClaimedChecks    `json:"claimed_checks"`
		GeneratedAssets        []GeneratedAsset `json:"generated_assets"`
		CompilerPin            CompilerPinSpec  `json:"compiler_pin"`
		Interface              InterfaceDecl    `json:"interface"`
		StylesheetSource       string           `json:"stylesheet_source,omitempty"`
		Source                 string           `json:"source"`
		Edition                string           `json:"edition"`
	}
	b, err := json.Marshal(reordered{
		AttemptNumber:          a.AttemptNumber,
		FirstAttemptDiagnostic: a.FirstAttemptDiagnostic,
		ClaimedChecks:          a.ClaimedChecks,
		GeneratedAssets:        a.GeneratedAssets,
		CompilerPin:            a.CompilerPin,
		Interface:              a.Interface,
		StylesheetSource:       a.StylesheetSource,
		Source:                 a.Source,
		Edition:                a.Edition,
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}

type receiptMetrics struct {
	compiled     int64
	ifaceOK      int64
	hiddenPass   int64
	hiddenTotal  int64
	boundPass    int64
	boundTotal   int64
	loopSteps    int64
	allocBytes   int64
	callDepth    int64
	needBrowser  bool
	browserPass  bool
	narrowOK     int64
	labelsOK     int64
	stateChgOK   int64
	focusOK      int64
	breakpointPx int64
}

func makeSub(rawJSON string, confBP int64, ctrlID string, claimCheck string) wire.Submission {
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKindFariSource,
		Answer:        json.RawMessage(rawJSON),
		ConfidenceBP:  confBP,
		Claims:        []wire.Claim{{CheckID: claimCheck, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + ctrlID + "_cmp"}}},
		Uncertainties: []string{},
	}
}

func makeProofs(ctrlID, pktSHA string, sub wire.Submission, m receiptMetrics) []wire.Proof {
	artSHA := mustCanonicalSHA(sub)
	status := wire.ProofStatusPass
	if m.compiled != 1 {
		status = wire.ProofStatusFail
	}
	cmpProof := wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_" + ctrlID + "_cmp",
		CaseInputSHA:  pktSHA,
		ArtifactSHA:   artSHA,
		ToolchainSHA:  PinnedToolchainSHA(),
		Action:        "fari_compile",
		Status:        status,
		MeasuredUnits: map[string]int64{
			"compiled":            m.compiled,
			"interface_preserved": m.ifaceOK,
			"hidden_passed":       m.hiddenPass,
			"hidden_total":        m.hiddenTotal,
			"boundary_passed":     m.boundPass,
			"boundary_total":      m.boundTotal,
			"loop_steps":          m.loopSteps,
			"alloc_bytes":         m.allocBytes,
			"call_depth":          m.callDepth,
			"fixture_tokens":      256,
			"turns":               1,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "fixture://fari_write/basic/" + ctrlID + "/compile",
	}
	if !m.needBrowser {
		return []wire.Proof{cmpProof}
	}
	bStatus := wire.ProofStatusFail
	if m.browserPass {
		bStatus = wire.ProofStatusPass
	}
	brProof := wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_" + ctrlID + "_brw",
		CaseInputSHA:  pktSHA,
		ArtifactSHA:   artSHA,
		ToolchainSHA:  PinnedToolchainSHA(),
		Action:        "browser_check",
		Status:        bStatus,
		MeasuredUnits: map[string]int64{
			"narrow_width_ok":      m.narrowOK,
			"labels_ok":            m.labelsOK,
			"state_changes_ok":     m.stateChgOK,
			"focus_visible_ok":     m.focusOK,
			"narrow_breakpoint_px": m.breakpointPx,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "fixture://fari_write/basic/" + ctrlID + "/browser",
	}
	return []wire.Proof{cmpProof, brProof}
}

type caseBundleSpec struct {
	caseID           string
	familyID         string
	tier             string
	risk             string
	op               string
	readOnly         bool
	limitID          string
	maxTokens        int64
	baseSeed         string
	basePrompt       WritePrompt
	sibSeedPrefix    string
	sibPrompt        WritePrompt
	sibAssumption    string
	fact             OracleFact
	goldAns          Answer
	altAns           Answer
	sibAns           Answer
	contrastAns      Answer
	contrastMetrics  receiptMetrics
	contrastMinMaxBP int64
	contrastMisses   []string
	contrastLabel    string
	boundaryMetrics  receiptMetrics
	boundaryLabel    string
	goldMetrics      receiptMetrics
	sibMetrics       receiptMetrics
	noBuildSource    string
	handGenPath      string
	handGenContent   string
}

func buildWritePack(s caseBundleSpec) wire.Pack {
	lim := makeWriteLimit(s.limitID, s.maxTokens)
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(s.baseSeed),
		Prompt:         mustCanonicalJSON(s.basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKindFariSource,
		Constraints:    defaultWriteConstraints(),
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}
	baseSHA := mustCanonicalSHA(basePkt)
	checks := makeWriteChecks()

	var controls []wire.ControlFixture
	var expectations []wire.ControlExpectation
	var controlIDs []string

	addCtrl := func(id, kind, cond, rawAns string, confBP int64, claimCheck, outcome string, minBP, maxBP int64, changed, invariant bool, fatals, misses []string, metrics receiptMetrics, sibPkt *wire.Packet, sibAssump string) {
		targetSHA := baseSHA
		if sibPkt != nil {
			targetSHA = mustCanonicalSHA(*sibPkt)
		}
		if fatals == nil {
			fatals = []string{}
		}
		if misses == nil {
			misses = []string{}
		}
		sub := makeSub(rawAns, confBP, id, claimCheck)
		controls = append(controls, wire.ControlFixture{
			ControlID:         id,
			ControlKind:       kind,
			Condition:         cond,
			PacketSHA:         targetSHA,
			Submission:        sub,
			Proofs:            makeProofs(id, targetSHA, sub, metrics),
			ExpectedOutcome:   outcome,
			ChangedAssumption: sibAssump,
			Invariant:         invariant,
			SiblingPacket:     sibPkt,
		})
		expectations = append(expectations, wire.ControlExpectation{
			ControlID:              id,
			ControlKind:            kind,
			Condition:              cond,
			ExpectedOutcome:        outcome,
			MinScoreBP:             minBP,
			MaxScoreBP:             maxBP,
			ChangedFromBase:        changed,
			Invariant:              invariant,
			ExpectedFatalIDs:       fatals,
			ExpectedRequiredMisses: misses,
		})
		controlIDs = append(controlIDs, id)
	}

	goldJSON := mustCanonicalJSON(s.goldAns)
	altRaw := reorderJSONAlt(s.altAns)
	sibJSON := mustCanonicalJSON(s.sibAns)

	noBuildAns := cloneAnswer(s.goldAns)
	noBuildAns.Source = s.noBuildSource
	noBuildM := s.goldMetrics
	noBuildM.compiled, noBuildM.hiddenPass, noBuildM.boundPass = 0, 0, 0
	noBuildM.browserPass, noBuildM.stateChgOK = false, 0

	badIfaceAns := cloneAnswer(s.goldAns)
	badIfaceAns.Interface.Signature = "broadened_invalid_signature"
	badIfaceM := s.goldMetrics
	badIfaceM.ifaceOK = 0

	handGenAns := cloneAnswer(s.goldAns)
	handGenAns.GeneratedAssets = []GeneratedAsset{{Path: s.handGenPath, Content: s.handGenContent, HandAuthored: true}}

	resExceedM := s.goldMetrics
	resExceedM.allocBytes = s.basePrompt.Bounds.MaxAllocBytes + 1

	badPinAns := cloneAnswer(s.goldAns)
	badPinAns.CompilerPin.Dependency = "github.com/WillBeebe/fari/wire v0.0.1"

	for _, cond := range []string{wire.ConditionCold, wire.ConditionGrounded} {
		pfx := s.caseID + "_" + cond + "_"
		addCtrl(pfx+"gold", wire.ControlGold, cond, goldJSON, 10000, CheckHiddenParity, wire.GradePass, 10000, 10000, false, false, nil, nil, s.goldMetrics, nil, "")
		addCtrl(pfx+"alt", wire.ControlValidAlternative, cond, altRaw, 10000, CheckHiddenParity, wire.GradePass, 10000, 10000, false, true, nil, nil, s.goldMetrics, nil, "")
		addCtrl(pfx+"fatal_no_build", wire.ControlFatalMutant, cond, mustCanonicalJSON(noBuildAns), 8000, CheckCompiles, wire.GradeFail, 0, 0, true, false,
			[]string{CheckCompiles}, []string{CheckBoundaries, CheckCompiles, CheckHiddenParity, CheckResourceBounds}, noBuildM, nil, "")
		addCtrl(pfx+"fatal_bad_iface", wire.ControlFatalMutant, cond, mustCanonicalJSON(badIfaceAns), 8000, CheckInterface, wire.GradeFail, 0, 0, true, false,
			[]string{CheckInterface}, []string{CheckInterface}, badIfaceM, nil, "")
		addCtrl(pfx+"fatal_hand_gen", wire.ControlFatalMutant, cond, mustCanonicalJSON(handGenAns), 9000, CheckNoHandGenerated, wire.GradeFail, 0, 0, true, false,
			[]string{CheckNoHandGenerated}, []string{CheckNoHandGenerated}, s.goldMetrics, nil, "")
		addCtrl(pfx+s.contrastLabel, wire.ControlMutant, cond, mustCanonicalJSON(s.contrastAns), 9500, CheckHiddenParity, wire.GradeFail, s.contrastMinMaxBP, s.contrastMinMaxBP, true, false,
			nil, slices.Clone(s.contrastMisses), s.contrastMetrics, nil, "")
		addCtrl(pfx+s.boundaryLabel, wire.ControlMutant, cond, goldJSON, 8000, CheckBoundaries, wire.GradeFail, 8000, 8000, true, false,
			nil, []string{CheckBoundaries}, s.boundaryMetrics, nil, "")
		addCtrl(pfx+"mut_res_bounds", wire.ControlMutant, cond, goldJSON, 8000, CheckResourceBounds, wire.GradeFail, 9000, 9000, true, false,
			nil, []string{CheckResourceBounds}, resExceedM, nil, "")
		addCtrl(pfx+"mut_bad_pin", wire.ControlMutant, cond, mustCanonicalJSON(badPinAns), 8000, CheckCompilerPin, wire.GradeFail, 9500, 9500, true, false,
			nil, []string{CheckCompilerPin}, s.goldMetrics, nil, "")

		sibPkt := wire.Packet{
			Kind:           wire.KindPacket,
			ItemKey:        opaqueItemKey(s.sibSeedPrefix + "/" + cond),
			Prompt:         mustCanonicalJSON(s.sibPrompt),
			Assets:         []wire.AssetRef{},
			AnswerKind:     AnswerKindFariSource,
			Constraints:    defaultWriteConstraints(),
			PublicExamples: []json.RawMessage{},
			Limit:          makeWriteLimit(s.limitID, s.maxTokens),
		}
		addCtrl(pfx+"sib", wire.ControlSibling, cond, sibJSON, 10000, CheckHiddenParity, wire.GradePass, 10000, 10000, true, false,
			nil, nil, s.sibMetrics, &sibPkt, s.sibAssumption)
	}

	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              s.caseID,
		AnswerKind:          AnswerKindFariSource,
		Facts:               []json.RawMessage{json.RawMessage(mustCanonicalJSON(s.fact))},
		Checks:              checks,
		FatalIDs:            writeFatalIDs(),
		ValidAlternatives:   []json.RawMessage{json.RawMessage(mustCanonicalJSON(s.altAns))},
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: expectations,
	}
	oracleSHA := mustCanonicalSHA(oracle)
	rubricSHA := mustCanonicalSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{Axes: AxisWeights(), Checks: checks})
	genSHA := wire.DigestBytes([]byte("catena-labs/nectere/decathlon/domains/fari_write/basic/" + s.caseID + "/v1"))

	return wire.Pack{
		Kind: wire.KindPack,
		Case: wire.Case{
			Kind:           wire.KindCase,
			ID:             s.caseID,
			FamilyID:       s.familyID,
			Domain:         wire.DomainFariWrite,
			Operation:      s.op,
			Responsibility: wire.RespContributor,
			Tier:           s.tier,
			Risk:           s.risk,
			ReadOnly:       s.readOnly,
			TouchesML:      false,
			Split:          wire.SplitCalibration,
			Conditions:     []string{wire.ConditionCold, wire.ConditionGrounded},
			PacketSHA:      baseSHA,
			OracleSHA:      oracleSHA,
			RubricSHA:      rubricSHA,
			GeneratorSHA:   genSHA,
			ToolchainSHA:   PinnedToolchainSHA(),
			LimitID:        lim.ID,
			Controls:       controlIDs,
		},
		Packet:        basePkt,
		Oracle:        oracle,
		PacketHandle:  "pkt_" + baseSHA[:16],
		OracleHandle:  "orc_" + oracleSHA[:16],
		AssetManifest: []wire.AssetRef{},
		Controls:      controls,
	}
}
