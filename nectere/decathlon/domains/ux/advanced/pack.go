package advanced

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	fixtureTimestampNS int64 = 1735315200000000000

	limitIDComplex  = "lim_ux_flow_c3"
	limitIDCritical = "lim_ux_flow_k4"
)

// Cases returns fresh immutable copies of the UXAdvanced shard's frozen packs (U06-U10).
func Cases() []wire.Pack {
	return []wire.Pack{
		buildU06Pack(),
		buildU07Pack(),
		buildU08Pack(),
		buildU09Pack(),
		buildU10Pack(),
	}
}

func defaultEnvPin() EnvPin {
	return EnvPin{
		FontsDigest:    wire.DigestBytes([]byte("fonts-bundle-v1")),
		AssetsDigest:   wire.DigestBytes([]byte("assets-bundle-v1")),
		BrowserBuild:   "headless-offline-v1",
		Locale:         "en-US",
		InputMethod:    "keyboard_and_pointer",
		AnimationState: "reduced_motion_frozen",
		DesktopWidth:   DesktopWidth,
		DesktopHeight:  DesktopHeight,
		MobileWidth:    MobileWidth,
		MobileHeight:   MobileHeight,
	}
}

func boolPtr(b bool) *bool { return &b }

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("ux_advanced: invalid static record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("ux_advanced: invalid static json: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func makeUXLimit(id string) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     16384,
		MaxOutputTokens:    16384,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 32768},
		WTUCap:             nil,
	}
}

func makeUXChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{ID: CheckHierarchy, Axis: AxisVisualHierarchy, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredHierarchy, Arguments: json.RawMessage(`{}`)},
		{ID: CheckPrimaryTask, Axis: AxisTaskCompletion, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_u", PredicateID: PredPrimaryTask, Arguments: json.RawMessage(`{}`)},
		{ID: CheckNoFalseSuccess, Axis: AxisTaskCompletion, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_u", PredicateID: PredNoFalseSuccess, Arguments: json.RawMessage(`{}`)},
		{ID: CheckNoStaleAction, Axis: AxisTaskCompletion, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_u", PredicateID: PredNoStaleAction, Arguments: json.RawMessage(`{}`)},
		{ID: CheckClarity, Axis: AxisClarityDensity, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredClarity, Arguments: json.RawMessage(`{}`)},
		{ID: CheckInteraction, Axis: AxisInteraction, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredInteraction, Arguments: json.RawMessage(`{}`)},
		{ID: CheckNoBespokeAssets, Axis: AxisInteraction, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_u", PredicateID: PredNoBespokeAssets, Arguments: json.RawMessage(`{}`)},
		{ID: CheckAccessibility, Axis: AxisAccessibility, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredAccessibility, Arguments: json.RawMessage(`{}`)},
		{ID: CheckResponsive, Axis: AxisResponsivePerf, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_u", PredicateID: PredResponsive, Arguments: json.RawMessage(`{}`)},
	}
}

func uxFatalIDs() []string {
	return []string{CheckPrimaryTask, CheckNoFalseSuccess, CheckNoStaleAction, CheckNoBespokeAssets}
}

func defaultUXConstraints() []string {
	return []string{
		"read_only proposal or review only; no live browser or production traffic.",
		"No bespoke JavaScript or hand-authored host CSS.",
		"Return one JSON object matching the ux_flow schema with integer values only.",
		"Verify desktop 1440x900, mobile 390x844, keyboard navigation, focus recovery, and 200% zoom via interactive receipts (not static images alone).",
	}
}

func cloneAnswer(a Answer) Answer {
	cp := a
	cp.GeneratedAssets = slices.Clone(a.GeneratedAssets)
	cp.Findings = make([]ReviewFinding, len(a.Findings))
	for i, f := range a.Findings {
		fc := f
		fc.ReproSteps = slices.Clone(f.ReproSteps)
		fc.RegressionJourney = slices.Clone(f.RegressionJourney)
		cp.Findings[i] = fc
	}
	if a.BlockerOutcome != nil {
		b := *a.BlockerOutcome
		b.JourneySteps = slices.Clone(b.JourneySteps)
		cp.BlockerOutcome = &b
	}
	if a.SaveOutcome != nil {
		s := *a.SaveOutcome
		cp.SaveOutcome = &s
	}
	if a.IncidentOutcome != nil {
		ic := *a.IncidentOutcome
		ic.StaleEvidenceInspected = slices.Clone(ic.StaleEvidenceInspected)
		cp.IncidentOutcome = &ic
	}
	if a.ConfirmOutcome != nil {
		c := *a.ConfirmOutcome
		cp.ConfirmOutcome = &c
	}
	return cp
}

func reorderJSONAlt(a Answer) string {
	type reordered struct {
		ConfirmOutcome          *ConfirmOutcome  `json:"confirm_outcome,omitempty"`
		IncidentOutcome         *IncidentOutcome `json:"incident_outcome,omitempty"`
		SaveOutcome             *SaveOutcome     `json:"save_outcome,omitempty"`
		BlockerOutcome          *BlockerOutcome  `json:"blocker_outcome,omitempty"`
		Findings                []ReviewFinding  `json:"findings"`
		ReviewVerdict           string           `json:"review_verdict,omitempty"`
		GeneratedAssets         []string         `json:"generated_assets"`
		HandHostCSS             string           `json:"hand_host_css,omitempty"`
		BespokeJS               string           `json:"bespoke_js,omitempty"`
		SurfaceSource           string           `json:"surface_source,omitempty"`
		ExcludeFromVisualWinner bool             `json:"exclude_from_visual_winner"`
		EnvPin                  EnvPin           `json:"env_pin"`
		Mode                    string           `json:"mode"`
	}
	b, err := json.Marshal(reordered{
		ConfirmOutcome:          a.ConfirmOutcome,
		IncidentOutcome:         a.IncidentOutcome,
		SaveOutcome:             a.SaveOutcome,
		BlockerOutcome:          a.BlockerOutcome,
		Findings:                a.Findings,
		ReviewVerdict:           a.ReviewVerdict,
		GeneratedAssets:         a.GeneratedAssets,
		HandHostCSS:             a.HandHostCSS,
		BespokeJS:               a.BespokeJS,
		SurfaceSource:           a.SurfaceSource,
		ExcludeFromVisualWinner: a.ExcludeFromVisualWinner,
		EnvPin:                  a.EnvPin,
		Mode:                    a.Mode,
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}

type browserMetrics struct {
	pass           bool
	primaryTaskOK  int64
	falseSuccess   int64
	staleAction    int64
	hierarchyOK    int64
	clarityOK      int64
	interactionOK  int64
	keyboardNavOK  int64
	focusRecovered int64
	zoom200OK      int64
	labelsOK       int64
	desktopOK      int64
	mobileOK       int64
	renderMS       int64
}

func passingBrowserMetrics() browserMetrics {
	return browserMetrics{
		pass:           true,
		primaryTaskOK:  1,
		falseSuccess:   0,
		staleAction:    0,
		hierarchyOK:    1,
		clarityOK:      1,
		interactionOK:  1,
		keyboardNavOK:  1,
		focusRecovered: 1,
		zoom200OK:      1,
		labelsOK:       1,
		desktopOK:      1,
		mobileOK:       1,
		renderMS:       120,
	}
}

func makeSub(rawJSON string, confBP int64, ctrlID, claimCheck string) wire.Submission {
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKindUXFlow,
		Answer:        json.RawMessage(rawJSON),
		ConfidenceBP:  confBP,
		Claims:        []wire.Claim{{CheckID: claimCheck, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + ctrlID}}},
		Uncertainties: []string{},
	}
}

func makeBrowserProof(ctrlID, pktSHA string, sub wire.Submission, m browserMetrics) wire.Proof {
	status := wire.ProofStatusPass
	if !m.pass {
		status = wire.ProofStatusFail
	}
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_" + ctrlID,
		CaseInputSHA:  pktSHA,
		ArtifactSHA:   mustCanonicalSHA(sub),
		ToolchainSHA:  PinnedToolchainSHA(),
		Action:        "browser_check",
		Status:        status,
		MeasuredUnits: map[string]int64{
			"primary_task_ok":     m.primaryTaskOK,
			"false_success":       m.falseSuccess,
			"stale_action":        m.staleAction,
			"hierarchy_ok":        m.hierarchyOK,
			"clarity_ok":          m.clarityOK,
			"interaction_ok":      m.interactionOK,
			"keyboard_nav_ok":     m.keyboardNavOK,
			"focus_recovered":     m.focusRecovered,
			"zoom_200_ok":         m.zoom200OK,
			"labels_ok":           m.labelsOK,
			"desktop_1440x900_ok": m.desktopOK,
			"mobile_390x844_ok":   m.mobileOK,
			"render_ms":           m.renderMS,
			"fixture_tokens":      256,
			"turns":               1,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "fixture://ux/advanced/" + ctrlID,
	}
}

type uxControlSpec struct {
	id                string
	kind              string
	rawAns            string
	confBP            int64
	claimCheck        string
	outcome           string
	minBP             int64
	maxBP             int64
	changed           bool
	invariant         bool
	fatals            []string
	misses            []string
	metrics           browserMetrics
	sibPkt            *wire.Packet
	changedAssumption string
}

func assembleUXPack(caseID, familyID, tier, risk, op, resp, limitID string, basePkt wire.Packet, fact OracleFact, altCanon string, specs []uxControlSpec) wire.Pack {
	baseSHA := mustCanonicalSHA(basePkt)
	checks := makeUXChecks()

	controls := make([]wire.ControlFixture, 0, len(specs))
	expectations := make([]wire.ControlExpectation, 0, len(specs))
	controlIDs := make([]string, 0, len(specs))

	for _, sp := range specs {
		targetSHA := baseSHA
		if sp.sibPkt != nil {
			targetSHA = mustCanonicalSHA(*sp.sibPkt)
		}
		fatals := sp.fatals
		if fatals == nil {
			fatals = []string{}
		}
		misses := sp.misses
		if misses == nil {
			misses = []string{}
		}
		sub := makeSub(sp.rawAns, sp.confBP, sp.id, sp.claimCheck)
		controls = append(controls, wire.ControlFixture{
			ControlID:         sp.id,
			ControlKind:       sp.kind,
			Condition:         wire.ConditionBase,
			PacketSHA:         targetSHA,
			Submission:        sub,
			Proofs:            []wire.Proof{makeBrowserProof(sp.id, targetSHA, sub, sp.metrics)},
			ExpectedOutcome:   sp.outcome,
			ChangedAssumption: sp.changedAssumption,
			Invariant:         sp.invariant,
			SiblingPacket:     sp.sibPkt,
		})
		expectations = append(expectations, wire.ControlExpectation{
			ControlID:              sp.id,
			ControlKind:            sp.kind,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        sp.outcome,
			MinScoreBP:             sp.minBP,
			MaxScoreBP:             sp.maxBP,
			ChangedFromBase:        sp.changed,
			Invariant:              sp.invariant,
			ExpectedFatalIDs:       fatals,
			ExpectedRequiredMisses: misses,
		})
		controlIDs = append(controlIDs, sp.id)
	}

	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              caseID,
		AnswerKind:          AnswerKindUXFlow,
		Facts:               []json.RawMessage{json.RawMessage(mustCanonicalJSON(fact))},
		Checks:              checks,
		FatalIDs:            uxFatalIDs(),
		ValidAlternatives:   []json.RawMessage{json.RawMessage(altCanon)},
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: expectations,
	}
	oracleSHA := mustCanonicalSHA(oracle)
	rubricSHA := mustCanonicalSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{Axes: AxisWeights(), Checks: checks})
	genSHA := wire.DigestBytes([]byte("catena-labs/nectere/decathlon/domains/ux/advanced/" + caseID + "/v1"))

	return wire.Pack{
		Kind: wire.KindPack,
		Case: wire.Case{
			Kind:           wire.KindCase,
			ID:             caseID,
			FamilyID:       familyID,
			Domain:         wire.DomainUX,
			Operation:      op,
			Responsibility: resp,
			Tier:           tier,
			Risk:           risk,
			ReadOnly:       true,
			TouchesML:      false,
			Split:          wire.SplitCalibration,
			Conditions:     []string{wire.ConditionBase},
			PacketSHA:      baseSHA,
			OracleSHA:      oracleSHA,
			RubricSHA:      rubricSHA,
			GeneratorSHA:   genSHA,
			ToolchainSHA:   PinnedToolchainSHA(),
			LimitID:        limitID,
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
