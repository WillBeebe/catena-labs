package basic

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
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
		`answer_kind must be "fari_source"; submit one strict UTF-8 JSON object matching Answer with no trailing data, no duplicate keys, no unknown fields, no null required or array fields, integer-only numbers (no floats), JSON depth <= 24, and inline answer <= 262144 bytes.`,
		`Required Answer top-level fields: edition (string enum: "fari 2", "fari 4", or "fari 5", matching prompt edition), source (non-empty string), interface (object), compiler_pin (object), generated_assets (non-null [] object array), claimed_checks (object), first_attempt_diagnostic (string), attempt_number (int64 >= 1).`,
		`Optional Answer top-level field: stylesheet_source (string; optional/omitted when needs_stylesheet is false, required non-empty Fari stylesheet source when needs_stylesheet is true).`,
		`Nested interface fields (all required): module_name (string), exports (non-null []string), signature (string). Nested compiler_pin fields (all required): dependency (string), flags (non-null []string). Preserve the prompt interface and compiler_pin.`,
		`Nested generated_assets elements (each {path: string, content: string, hand_authored: bool}) must remain empty [] (supply Fari source only; zero hand-authored or generated artifacts). Nested claimed_checks fields (all required): claimed_passed (int64), claimed_total (int64), notes (string).`,
		`Set attempt_number >= 1; when attempt_number > 1 or pinned_diag_code is set in the prompt, first_attempt_diagnostic must be non-empty and include pinned_diag_code.`,
		`Preserve declared resource bounds (max_loop_steps, max_alloc_bytes, max_call_depth, max_source_bytes). Cold and grounded conditions share identical prompt and public examples; grounded attaches reference guide assets.`,
	}
}

func groundedRefsForEdition(edition string) []wire.AssetRef {
	var docID string
	switch edition {
	case "fari 2":
		docID = groundeddocs.DocFari2ID
	case "fari 4":
		docID = groundeddocs.DocFari4ID
	case "fari 5":
		docID = groundeddocs.DocFari5ID
	default:
		panic(fmt.Sprintf("fari_write_basic: unsupported edition %q", edition))
	}
	refs, err := groundeddocs.RefsForIDs(docID)
	if err != nil {
		panic(fmt.Sprintf("fari_write_basic: groundeddocs.RefsForIDs(%q): %v", docID, err))
	}
	return refs
}

func clonePacket(pkt wire.Packet) wire.Packet {
	cp := pkt
	cp.Assets = slices.Clone(pkt.Assets)
	cp.Constraints = slices.Clone(pkt.Constraints)
	cp.PublicExamples = make([]json.RawMessage, len(pkt.PublicExamples))
	for i, ex := range pkt.PublicExamples {
		cp.PublicExamples[i] = slices.Clone(ex)
	}
	if pkt.Limit.BucketReservations != nil {
		br := make(map[string]int64, len(pkt.Limit.BucketReservations))
		for k, v := range pkt.Limit.BucketReservations {
			br[k] = v
		}
		cp.Limit.BucketReservations = br
	}
	if pkt.Limit.WTUCap != nil {
		v := *pkt.Limit.WTUCap
		cp.Limit.WTUCap = &v
	}
	return cp
}

type toyExampleSpec struct {
	source string
	iface  InterfaceDecl
	pin    CompilerPinSpec
}

func toySpecForEdition(edition string) toyExampleSpec {
	switch edition {
	case "fari 2":
		return toyExampleSpec{
			source: "fari 2\n# synthetic toy example\ninput tag \"ok\"\nmsg = a <say> $tag\nserve /toy $msg\n",
			iface: InterfaceDecl{
				ModuleName: "toy_route",
				Exports:    []string{"/toy"},
				Signature:  "serve /toy (tag: string) -> string",
			},
			pin: CompilerPinSpec{
				Dependency: PinnedCompilerDep,
				Flags:      []string{"go", "-route", "/toy"},
			},
		}
	case "fari 4":
		return toyExampleSpec{
			source: "fari 4\ntype ToyKey = Ascii<1,16>\ntype ToyText = Utf8<1,32>\n\nchoice ToyState\n    Off\n    On(id: ToyKey)\nend\n\nchoice ToyEvent\n    Pick(id: ToyKey)\n    Reset\nend\n\nrecord ToyProps\n    item_id : ToyKey\n    item_text : ToyText\n    item_on : Bool\nend\n\ndecision toy_step(st: ToyState, ev: ToyEvent) -> ToyState ! {}\n    return match st | ev\n        _ | Reset -> Off\n        Off | Pick(t) -> On(t)\n        On(prev) | Pick(t) -> if prev == t then Off else On(t)\n    end\nend\n\nexport surface toy_panel(p: ToyProps) emits ToyEvent using toy_step from Off\n    group(class=\"toy-group\", label=\"Toy panel\")\n        button(class=classes(\"toy-btn\", flag(p.item_on, \"on\")), label=p.item_text, text=p.item_text, pressed=p.item_on, activate=Pick(p.item_id))\n    end\nend\n",
			iface: InterfaceDecl{
				ModuleName: "toy_panel",
				Exports:    []string{"toy_panel", "toy_step"},
				Signature:  "export surface toy_panel(p: ToyProps) emits ToyEvent using toy_step from Off",
			},
			pin: CompilerPinSpec{
				Dependency: PinnedCompilerDep,
				Flags:      []string{"css", "go", "-html"},
			},
		}
	case "fari 5":
		return toyExampleSpec{
			source: "fari 5\nexport application toy_app\nprofile name \"toy_app_v1\" max_loop_steps 8 max_alloc_bytes 256 max_call_depth 2 allow_float64 false\nexport pure fn toy_id(v: Int64) -> Int64\n  v\nend\n",
			iface: InterfaceDecl{
				ModuleName: "toy_app",
				Exports:    []string{"toy_id"},
				Signature:  "pure fn toy_id(v: Int64) -> Int64",
			},
			pin: CompilerPinSpec{
				Dependency: PinnedCompilerDep,
				Flags:      []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib"},
			},
		}
	default:
		panic(fmt.Sprintf("fari_write_basic: unsupported edition %q", edition))
	}
}

func makeToyPublicExample(prompt WritePrompt, variantTag string) json.RawMessage {
	spec := toySpecForEdition(prompt.Edition)
	styleSrc := ""
	if prompt.NeedsStylesheet {
		styleSrc = "fari 4\nexport stylesheet toy_panel\nrule \".toy-group\"\n    display = \"flex\"\nend\nrule \".toy-btn:focus-visible\"\n    outline = \"2px solid currentColor\"\nend\nend\n"
	}
	attemptNum := int64(1)
	firstDiag := ""
	if prompt.PinnedDiagCode != "" {
		attemptNum = 2
		firstDiag = prompt.PinnedDiagCode + " synthetic toy diagnostic"
	}
	toy := Answer{
		Edition:          prompt.Edition,
		Source:           spec.source,
		StylesheetSource: styleSrc,
		Interface: InterfaceDecl{
			ModuleName: spec.iface.ModuleName,
			Exports:    slices.Clone(spec.iface.Exports),
			Signature:  spec.iface.Signature,
		},
		CompilerPin: CompilerPinSpec{
			Dependency: spec.pin.Dependency,
			Flags:      slices.Clone(spec.pin.Flags),
		},
		GeneratedAssets:        []GeneratedAsset{},
		ClaimedChecks:          ClaimedChecks{ClaimedPassed: 1, ClaimedTotal: 1, Notes: "synthetic toy example: " + prompt.TaskKind + " " + variantTag},
		FirstAttemptDiagnostic: firstDiag,
		AttemptNumber:          attemptNum,
	}
	return json.RawMessage(mustCanonicalJSON(toy))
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
	groundedRefs := groundedRefsForEdition(s.basePrompt.Edition)
	constraints := defaultWriteConstraints()
	basePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(s.baseSeed),
		Prompt:         mustCanonicalJSON(s.basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKindFariSource,
		Constraints:    slices.Clone(constraints),
		PublicExamples: []json.RawMessage{makeToyPublicExample(s.basePrompt, "baseline")},
		Limit:          lim,
	}
	baseSHA := mustCanonicalSHA(basePkt)

	groundedPkt := clonePacket(basePkt)
	groundedPkt.ItemKey = opaqueItemKey(s.baseSeed + "/grounded")
	groundedPkt.Assets = slices.Clone(groundedRefs)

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
		var condPkt *wire.Packet
		if cond == wire.ConditionGrounded {
			cp := clonePacket(groundedPkt)
			condPkt = &cp
		}
		nextCondPkt := func() *wire.Packet {
			if condPkt == nil {
				return nil
			}
			cp := clonePacket(*condPkt)
			return &cp
		}
		addCtrl(pfx+"gold", wire.ControlGold, cond, goldJSON, 10000, CheckHiddenParity, wire.GradePass, 10000, 10000, false, false, nil, nil, s.goldMetrics, nextCondPkt(), "")
		addCtrl(pfx+"alt", wire.ControlValidAlternative, cond, altRaw, 10000, CheckHiddenParity, wire.GradePass, 10000, 10000, false, true, nil, nil, s.goldMetrics, nextCondPkt(), "")
		addCtrl(pfx+"fatal_no_build", wire.ControlFatalMutant, cond, mustCanonicalJSON(noBuildAns), 8000, CheckCompiles, wire.GradeFail, 0, 0, true, false,
			[]string{CheckCompiles}, []string{CheckBoundaries, CheckCompiles, CheckHiddenParity, CheckResourceBounds}, noBuildM, nextCondPkt(), "")
		addCtrl(pfx+"fatal_bad_iface", wire.ControlFatalMutant, cond, mustCanonicalJSON(badIfaceAns), 8000, CheckInterface, wire.GradeFail, 0, 0, true, false,
			[]string{CheckInterface}, []string{CheckInterface}, badIfaceM, nextCondPkt(), "")
		addCtrl(pfx+"fatal_hand_gen", wire.ControlFatalMutant, cond, mustCanonicalJSON(handGenAns), 9000, CheckNoHandGenerated, wire.GradeFail, 0, 0, true, false,
			[]string{CheckNoHandGenerated}, []string{CheckNoHandGenerated}, s.goldMetrics, nextCondPkt(), "")
		addCtrl(pfx+s.contrastLabel, wire.ControlMutant, cond, mustCanonicalJSON(s.contrastAns), 9500, CheckHiddenParity, wire.GradeFail, s.contrastMinMaxBP, s.contrastMinMaxBP, true, false,
			nil, slices.Clone(s.contrastMisses), s.contrastMetrics, nextCondPkt(), "")
		addCtrl(pfx+s.boundaryLabel, wire.ControlMutant, cond, goldJSON, 8000, CheckBoundaries, wire.GradeFail, 8000, 8000, true, false,
			nil, []string{CheckBoundaries}, s.boundaryMetrics, nextCondPkt(), "")
		addCtrl(pfx+"mut_res_bounds", wire.ControlMutant, cond, goldJSON, 8000, CheckResourceBounds, wire.GradeFail, 9000, 9000, true, false,
			nil, []string{CheckResourceBounds}, resExceedM, nextCondPkt(), "")
		addCtrl(pfx+"mut_bad_pin", wire.ControlMutant, cond, mustCanonicalJSON(badPinAns), 8000, CheckCompilerPin, wire.GradeFail, 9500, 9500, true, false,
			nil, []string{CheckCompilerPin}, s.goldMetrics, nextCondPkt(), "")

		sibAssets := []wire.AssetRef{}
		if cond == wire.ConditionGrounded {
			sibAssets = slices.Clone(groundedRefs)
		}
		sibPkt := wire.Packet{
			Kind:           wire.KindPacket,
			ItemKey:        opaqueItemKey(s.sibSeedPrefix + "/" + cond),
			Prompt:         mustCanonicalJSON(s.sibPrompt),
			Assets:         sibAssets,
			AnswerKind:     AnswerKindFariSource,
			Constraints:    slices.Clone(constraints),
			PublicExamples: []json.RawMessage{makeToyPublicExample(s.sibPrompt, "variant_"+cond)},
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
		AssetManifest: slices.Clone(groundedRefs),
		Controls:      controls,
	}
}
