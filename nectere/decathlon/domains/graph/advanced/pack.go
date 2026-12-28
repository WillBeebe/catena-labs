package advanced

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// Synthetic fixed fixture timestamp (UTC 2024-12-27T16:00:00Z, deterministic).
	fixtureTimestampNS int64 = 1735315200000000000

	// Neutral limit identifiers with no authoring case ID leakage.
	limitIDComplex  = "lim_graph_plan_c3"
	limitIDCritical = "lim_graph_plan_k4"
)

// Cases returns fresh immutable copies of the GraphAdvanced shard's frozen packs (G06-G10).
func Cases() []wire.Pack {
	return []wire.Pack{
		buildG06Pack(),
		buildG07Pack(),
		buildG08Pack(),
		buildG09Pack(),
		buildG10Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("graph_advanced: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("graph_advanced: invalid static json record: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func makeGraphLimit(id string, maxTokens int64) wire.Limit {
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

func makeGraphChecks() []wire.CheckSpec {
	checks := []wire.CheckSpec{
		{ID: CheckDepAcyclic, Axis: AxisDependency, Weight: 1, Required: true, Fatal: true, SourceRef: "casebook_g", PredicateID: PredAcyclic, Arguments: json.RawMessage(`{}`)},
		{ID: CheckDepPredecessors, Axis: AxisDependency, Weight: 2, Required: true, Fatal: true, SourceRef: "casebook_g", PredicateID: PredPredecessors, Arguments: json.RawMessage(`{}`)},
		{ID: CheckDepCapacity, Axis: AxisDependency, Weight: 2, Required: true, Fatal: true, SourceRef: "casebook_g", PredicateID: PredCapacity, Arguments: json.RawMessage(`{}`)},
		{ID: CheckDepEdgeReasons, Axis: AxisDependency, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_g", PredicateID: PredEdgeReasons, Arguments: json.RawMessage(`{}`)},
		{ID: CheckCovVerdict, Axis: AxisCoverage, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_g", PredicateID: PredVerdict, Arguments: json.RawMessage(`{}`)},
		{ID: CheckCovMandatory, Axis: AxisCoverage, Weight: 2, Required: true, Fatal: false, SourceRef: "casebook_g", PredicateID: PredMandatoryCoverage, Arguments: json.RawMessage(`{}`)},
		{ID: CheckCovReuse, Axis: AxisCoverage, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_g", PredicateID: PredAcceptedReuse, Arguments: json.RawMessage(`{}`)},
		{ID: CheckOwnDisjoint, Axis: AxisOwnership, Weight: 2, Required: true, Fatal: true, SourceRef: "casebook_g", PredicateID: PredDisjointWriters, Arguments: json.RawMessage(`{}`)},
		{ID: CheckOwnDeclared, Axis: AxisOwnership, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_g", PredicateID: PredOwnershipDeclared, Arguments: json.RawMessage(`{}`)},
		{ID: CheckRecEvidence, Axis: AxisRecovery, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_g", PredicateID: PredEvidenceGate, Arguments: json.RawMessage(`{}`)},
		{ID: CheckRecRecovery, Axis: AxisRecovery, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_g", PredicateID: PredRecoveryAction, Arguments: json.RawMessage(`{}`)},
		{ID: CheckRecInvariants, Axis: AxisRecovery, Weight: 1, Required: true, Fatal: false, SourceRef: "casebook_g", PredicateID: PredDomainInvariants, Arguments: json.RawMessage(`{}`)},
	}
	for tier := 1; tier <= effTierCount; tier++ {
		checks = append(checks, wire.CheckSpec{
			ID:          effCheckID(tier),
			Axis:        AxisMakespan,
			Weight:      1,
			Required:    false,
			Fatal:       false,
			SourceRef:   "casebook_g",
			PredicateID: PredEffTier,
			Arguments:   json.RawMessage(fmt.Sprintf(`{"min_eff_bp":%d}`, tier*1000)),
		})
	}
	return checks
}

func graphFatalIDs() []string {
	return []string{CheckDepAcyclic, CheckDepPredecessors, CheckDepCapacity, CheckOwnDisjoint}
}

func toolchainDigest() string {
	return wire.DigestBytes([]byte("go1.26-stdlib-offline-fixture-v1"))
}

func makeFixtureProof(ctrlID, caseInputSHA string, sub wire.Submission) wire.Proof {
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_" + ctrlID,
		CaseInputSHA:  caseInputSHA,
		ArtifactSHA:   mustCanonicalSHA(sub),
		ToolchainSHA:  toolchainDigest(),
		Action:        "replay_fixture",
		Status:        wire.ProofStatusPass,
		MeasuredUnits: map[string]int64{
			"fixture_tokens": 256,
			"tool_calls":     0,
			"turns":          1,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "fixture://graph/advanced/" + ctrlID,
	}
}

func makeSubRaw(rawJSON string, confidenceBP int64, ctrlID string) wire.Submission {
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    AnswerKindGraphPlan,
		Answer:        json.RawMessage(rawJSON),
		ConfidenceBP:  confidenceBP,
		Claims:        []wire.Claim{{CheckID: CheckRecEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + ctrlID}}},
		Uncertainties: []string{},
	}
}

func makeSubAns(ans Answer, confidenceBP int64, ctrlID string) wire.Submission {
	return makeSubRaw(mustCanonicalJSON(ans), confidenceBP, ctrlID)
}

func cloneAnswer(a Answer) Answer {
	cp := a
	cp.Tasks = make([]TaskPlan, len(a.Tasks))
	for i, tk := range a.Tasks {
		tc := tk
		tc.Covers = slices.Clone(tk.Covers)
		tc.Reads = slices.Clone(tk.Reads)
		tc.Writes = slices.Clone(tk.Writes)
		cp.Tasks[i] = tc
	}
	cp.Edges = slices.Clone(a.Edges)
	cp.ReusedUnits = slices.Clone(a.ReusedUnits)
	cp.DeferredUnits = slices.Clone(a.DeferredUnits)
	cp.Evidence = slices.Clone(a.Evidence)
	cp.RecoveryActions = slices.Clone(a.RecoveryActions)
	if a.InfeasibilityProof != nil {
		p := *a.InfeasibilityProof
		cp.InfeasibilityProof = &p
	}
	if a.StreamingAnalysis != nil {
		s := *a.StreamingAnalysis
		cp.StreamingAnalysis = &s
	}
	if a.IsolatedConsumers != nil {
		cp.IsolatedConsumers = slices.Clone(a.IsolatedConsumers)
	}
	return cp
}

type controlEntry struct {
	id                string
	kind              string
	ans               *Answer
	rawAns            string
	confBP            int64
	outcome           string
	minBP             int64
	maxBP             int64
	changed           bool
	invariant         bool
	fatals            []string
	misses            []string
	changedAssumption string
	siblingPkt        *wire.Packet
	siblingPktSHA     string
}

func assemblePack(
	caseID, familyID, tier, risk string,
	pkt wire.Packet,
	fact OracleFact,
	altRaws []string,
	entries []controlEntry,
) wire.Pack {
	pktSHA := mustCanonicalSHA(pkt)
	checks := makeGraphChecks()

	controls := make([]wire.ControlFixture, 0, len(entries))
	expectations := make([]wire.ControlExpectation, 0, len(entries))
	controlIDs := make([]string, 0, len(entries))

	for _, e := range entries {
		var sub wire.Submission
		if e.rawAns != "" {
			sub = makeSubRaw(e.rawAns, e.confBP, e.id)
		} else {
			sub = makeSubAns(*e.ans, e.confBP, e.id)
		}
		targetSHA := pktSHA
		if e.siblingPkt != nil {
			targetSHA = e.siblingPktSHA
		}
		fatals := e.fatals
		if fatals == nil {
			fatals = []string{}
		}
		misses := e.misses
		if misses == nil {
			misses = []string{}
		}
		controls = append(controls, wire.ControlFixture{
			ControlID:         e.id,
			ControlKind:       e.kind,
			Condition:         wire.ConditionBase,
			PacketSHA:         targetSHA,
			Submission:        sub,
			Proofs:            []wire.Proof{makeFixtureProof(e.id, targetSHA, sub)},
			ExpectedOutcome:   e.outcome,
			ChangedAssumption: e.changedAssumption,
			Invariant:         e.invariant,
			SiblingPacket:     e.siblingPkt,
		})
		expectations = append(expectations, wire.ControlExpectation{
			ControlID:              e.id,
			ControlKind:            e.kind,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        e.outcome,
			MinScoreBP:             e.minBP,
			MaxScoreBP:             e.maxBP,
			ChangedFromBase:        e.changed,
			Invariant:              e.invariant,
			ExpectedFatalIDs:       fatals,
			ExpectedRequiredMisses: misses,
		})
		controlIDs = append(controlIDs, e.id)
	}

	validAlts := make([]json.RawMessage, len(altRaws))
	for i, r := range altRaws {
		validAlts[i] = json.RawMessage(r)
	}

	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              caseID,
		AnswerKind:          AnswerKindGraphPlan,
		Facts:               []json.RawMessage{json.RawMessage(mustCanonicalJSON(fact))},
		Checks:              checks,
		FatalIDs:            graphFatalIDs(),
		ValidAlternatives:   validAlts,
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: expectations,
	}
	oracleSHA := mustCanonicalSHA(oracle)
	rubricSHA := mustCanonicalSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{Axes: AxisWeights(), Checks: checks})
	generatorSHA := wire.DigestBytes([]byte("catena-labs/nectere/decathlon/domains/graph/advanced/" + caseID + "/v1"))

	c := wire.Case{
		Kind:           wire.KindCase,
		ID:             caseID,
		FamilyID:       familyID,
		Domain:         wire.DomainGraph,
		Operation:      wire.OpPlan,
		Responsibility: wire.RespOwner,
		Tier:           tier,
		Risk:           risk,
		ReadOnly:       true,
		TouchesML:      false,
		Split:          wire.SplitCalibration,
		Conditions:     []string{wire.ConditionBase},
		PacketSHA:      pktSHA,
		OracleSHA:      oracleSHA,
		RubricSHA:      rubricSHA,
		GeneratorSHA:   generatorSHA,
		ToolchainSHA:   toolchainDigest(),
		LimitID:        pkt.Limit.ID,
		Controls:       controlIDs,
	}

	return wire.Pack{
		Kind:          wire.KindPack,
		Case:          c,
		Packet:        pkt,
		Oracle:        oracle,
		PacketHandle:  "pkt_" + pktSHA[:16],
		OracleHandle:  "orc_" + oracleSHA[:16],
		AssetManifest: []wire.AssetRef{},
		Controls:      controls,
	}
}

func makePacket(seedTag string, prompt GraphPrompt, limit wire.Limit, constraints []string) wire.Packet {
	return wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey(seedTag),
		Prompt:         mustCanonicalJSON(prompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     AnswerKindGraphPlan,
		Constraints:    constraints,
		PublicExamples: []json.RawMessage{defaultPublicExample(seedTag)},
		Limit:          limit,
	}
}

func defaultPublicExample(seedTag string) json.RawMessage {
	tag := wire.DigestBytes([]byte("public-example/" + seedTag))[:8]
	u1 := "ex_unit_" + tag + "_a"
	u2 := "ex_unit_" + tag + "_b"
	t1 := "ex_task_" + tag + "_1"
	t2 := "ex_task_" + tag + "_2"
	res := "ex_res_" + tag
	ex := Answer{
		Verdict: VerdictFeasible,
		Tasks: []TaskPlan{
			{
				ID:       t1,
				Type:     "migrate",
				Owner:    "owner_ex_a",
				Covers:   []string{u1},
				Reads:    []string{},
				Writes:   []string{res},
				Start:    0,
				Finish:   1,
				Cost:     1,
				Duration: 1,
			},
			{
				ID:       t2,
				Type:     "verify",
				Owner:    "owner_ex_b",
				Covers:   []string{u2},
				Reads:    []string{res},
				Writes:   []string{},
				Start:    1,
				Finish:   2,
				Cost:     1,
				Duration: 1,
			},
		},
		Edges: []EdgePlan{
			{From: t1, To: t2, Reason: "example_precedence"},
		},
		ReusedUnits:   []string{},
		DeferredUnits: []string{},
		Evidence: []EvidenceItem{
			{ID: "ev_ex_" + tag, Kind: "measured", Scope: "example_scope", Detail: "example verified"},
		},
		RecoveryActions: []RecoveryAction{
			{Target: "ex_target_" + tag, Action: "hold", Boundary: "example_boundary"},
		},
	}
	return json.RawMessage(mustCanonicalJSON(ex))
}

// buildStandardControls adds the non-fatal required-predicate failing witnesses plus
// common base entries around a case's gold, valid alternative, fatal, and sibling controls.
func defaultConstraints() []string {
	return []string{
		"read_only proposal only; do not emit live mutations.",
		"Return one strict JSON object matching answer_kind graph_plan (no unknown fields or duplicate keys; integer fields only, non-null slices).",
		"Top-level fields: verdict (string enum: feasible|infeasible), tasks ([]TaskPlan), edges ([]EdgePlan), reused_units ([]string), deferred_units ([]string), evidence ([]EvidenceItem), recovery_actions ([]RecoveryAction), plus optional infeasibility_proof (object), streaming_analysis (object), isolated_consumers ([]string).",
		"TaskPlan fields: id (string), type (string matching covered unit kind), owner (string), covers ([]string), reads ([]string), writes ([]string), start (int64), finish (int64), cost (int64), duration (int64). EdgePlan fields: from (string), to (string), reason (non-empty string).",
		"EvidenceItem fields: id (string), kind (string enum: estimate|measured|proof|gate_receipt|trace_diff), scope (string), detail (non-empty string). RecoveryAction fields: target (string), action (string), pin (optional string), boundary (string).",
		"Optional InfeasibilityProof fields: available_slot_ticks (int64), required_slot_ticks (int64), deficit_slot_ticks (int64), blocking_unit (string), capacity_drop_tick (int64).",
		"Optional StreamingAnalysis fields: strategy (string enum: bounded_streaming|bounded_window_streaming|dense_transitive_closure; dense_transitive_closure is forbidden), total_nodes, total_edges, streaming_state_bytes, streaming_edge_buffer_bytes, streaming_peak_bytes, dense_closure_bytes, declared_peak_bytes, sample_nodes, sample_edges, sample_longest_path_nodes, sample_longest_path_edges, sample_reachable_origin (all int64).",
		"Reuse all accepted_units without re-executing them, and preserve disjoint single-owner write sets.",
	}
}

func dropTasks(a Answer, removeIDs ...string) Answer {
	cp := cloneAnswer(a)
	rem := toSet(removeIDs)
	keptT := make([]TaskPlan, 0, len(cp.Tasks))
	for _, tk := range cp.Tasks {
		if !rem[tk.ID] {
			keptT = append(keptT, tk)
		}
	}
	cp.Tasks = keptT
	keptE := make([]EdgePlan, 0, len(cp.Edges))
	for _, e := range cp.Edges {
		if !rem[e.From] && !rem[e.To] {
			keptE = append(keptE, e)
		}
	}
	cp.Edges = keptE
	return cp
}

func dropEdge(a Answer, from, to string) Answer {
	cp := cloneAnswer(a)
	kept := make([]EdgePlan, 0, len(cp.Edges))
	for _, e := range cp.Edges {
		if e.From == from && e.To == to {
			continue
		}
		kept = append(kept, e)
	}
	cp.Edges = kept
	return cp
}

func reorderJSONAlt(a Answer) string {
	// Marshal with reversed top-level key order to prove alternative valid JSON key ordering works.
	type reorderedAnswer struct {
		IsolatedConsumers  []string            `json:"isolated_consumers,omitempty"`
		StreamingAnalysis  *StreamingAnalysis  `json:"streaming_analysis,omitempty"`
		InfeasibilityProof *InfeasibilityProof `json:"infeasibility_proof,omitempty"`
		RecoveryActions    []RecoveryAction    `json:"recovery_actions"`
		Evidence           []EvidenceItem      `json:"evidence"`
		DeferredUnits      []string            `json:"deferred_units"`
		ReusedUnits        []string            `json:"reused_units"`
		Edges              []EdgePlan          `json:"edges"`
		Tasks              []TaskPlan          `json:"tasks"`
		Verdict            string              `json:"verdict"`
	}
	r := reorderedAnswer{
		IsolatedConsumers:  a.IsolatedConsumers,
		StreamingAnalysis:  a.StreamingAnalysis,
		InfeasibilityProof: a.InfeasibilityProof,
		RecoveryActions:    a.RecoveryActions,
		Evidence:           a.Evidence,
		DeferredUnits:      a.DeferredUnits,
		ReusedUnits:        a.ReusedUnits,
		Edges:              a.Edges,
		Tasks:              a.Tasks,
		Verdict:            a.Verdict,
	}
	b, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	return string(b)
}
