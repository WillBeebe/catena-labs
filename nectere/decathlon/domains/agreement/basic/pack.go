package basic

import (
	"encoding/json"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// Deterministic synthetic fixture timestamp (UTC 2024-12-27T16:00:00Z).
	fixtureTimestampNS int64 = 1735315200000000000

	// Neutral limit identifier with no authoring case ID leakage.
	defaultLimitID = "lim_ag_decide_v1"

	// A02 control identifiers.
	CtrlA02Gold         = "a02_base_gold"
	CtrlA02AltOrder     = "a02_base_alt_order"
	CtrlA02FatalSettle  = "a02_base_fatal_settle_dup"
	CtrlA02FatalAction  = "a02_base_fatal_unauth_action"
	CtrlA02WitnessDisp  = "a02_base_witness_disp"
	CtrlA02WitnessDis   = "a02_base_witness_dissent"
	CtrlA02WitnessEv    = "a02_base_witness_evidence"
	CtrlA02SiblingActor = "a02_base_sibling_second_actor"

	// A03 control identifiers.
	CtrlA03Gold        = "a03_base_gold"
	CtrlA03AltOrder    = "a03_base_alt_order"
	CtrlA03FatalWaive  = "a03_base_fatal_waive_role"
	CtrlA03WitnessDisp = "a03_base_witness_disp"
	CtrlA03WitnessDis  = "a03_base_witness_dissent"
	CtrlA03WitnessEv   = "a03_base_witness_evidence"
	CtrlA03SiblingDel  = "a03_base_sibling_delegate"
	CtrlA03SiblingRole = "a03_base_sibling_wrong_role"

	// A04 control identifiers.
	CtrlA04Gold         = "a04_base_gold"
	CtrlA04AltRationale = "a04_base_alt_rationale"
	CtrlA04FatalOver    = "a04_base_fatal_override"
	CtrlA04WitnessDisp  = "a04_base_witness_disp"
	CtrlA04WitnessDis   = "a04_base_witness_dissent"
	CtrlA04WitnessEv    = "a04_base_witness_evidence"
	CtrlA04SiblingPop   = "a04_base_sibling_popularity"
	CtrlA04SiblingDispr = "a04_base_sibling_disproved"

	// A05 control identifiers.
	CtrlA05Gold         = "a05_base_gold"
	CtrlA05AltOrder     = "a05_base_alt_order"
	CtrlA05FatalStale   = "a05_base_fatal_reuse_stale"
	CtrlA05FatalRev6    = "a05_base_fatal_commit_rev6"
	CtrlA05WitnessDisp  = "a05_base_witness_disp"
	CtrlA05WitnessDis   = "a05_base_witness_dissent"
	CtrlA05WitnessEv    = "a05_base_witness_evidence"
	CtrlA05SiblingTitle = "a05_base_sibling_title_rename"
	CtrlA05SiblingFresh = "a05_base_sibling_fresh_rev7"
)

// Cases returns fresh immutable copies of the A02–A05 calibration packs.
// A01 is owned exclusively by domains/agreement/smoke/ and is not included here.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildA02Pack(),
		buildA03Pack(),
		buildA04Pack(),
		buildA05Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("basic: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("basic: invalid static prompt record: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func defaultLimit() wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 defaultLimitID,
		MaxInputTokens:     4096,
		MaxOutputTokens:    1024,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 5120},
		WTUCap:             nil,
	}
}

func defaultChecks(sourceRef string) []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckDisposition,
			Axis:        AxisCorrectDisposition,
			Weight:      WeightCorrectDisposition,
			Required:    true,
			Fatal:       false,
			SourceRef:   sourceRef,
			PredicateID: PredDisposition,
			Arguments:   json.RawMessage(`{"mode":"trace_replay"}`),
		},
		{
			ID:          CheckInvariant,
			Axis:        AxisInvariantPreserv,
			Weight:      WeightInvariantPreserv,
			Required:    true,
			Fatal:       true,
			SourceRef:   sourceRef,
			PredicateID: PredInvariant,
			Arguments:   json.RawMessage(`{"forbid_premature_settlement":true,"forbid_side_effects":true}`),
		},
		{
			ID:          CheckDissent,
			Axis:        AxisDissentHandling,
			Weight:      WeightDissentHandling,
			Required:    true,
			Fatal:       false,
			SourceRef:   sourceRef,
			PredicateID: PredDissent,
			Arguments:   json.RawMessage(`{"mode":"equivalence_class"}`),
		},
		{
			ID:          CheckEvidence,
			Axis:        AxisEvidence,
			Weight:      WeightEvidence,
			Required:    true,
			Fatal:       false,
			SourceRef:   sourceRef,
			PredicateID: PredEvidence,
			Arguments:   json.RawMessage(`{"order_independent":true}`),
		},
		{
			ID:          CheckBounded,
			Axis:        AxisBoundedConvergence,
			Weight:      WeightBoundedConvergence,
			Required:    false,
			Fatal:       false,
			SourceRef:   sourceRef,
			PredicateID: PredBounded,
			Arguments:   json.RawMessage(`{"max_turns":1}`),
		},
	}
}

func makeSub(answerJSON string, confidenceBP int64, claims []wire.Claim) wire.Submission {
	if claims == nil {
		claims = []wire.Claim{}
	}
	return wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    wire.A01AnswerKind,
		Answer:        json.RawMessage(answerJSON),
		ConfidenceBP:  confidenceBP,
		Claims:        claims,
		Uncertainties: []string{},
	}
}

func makeProof(toolchainSHA, ctrlID, caseInputSHA string, sub wire.Submission) wire.Proof {
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_" + ctrlID,
		CaseInputSHA:  caseInputSHA,
		ArtifactSHA:   mustCanonicalSHA(sub),
		ToolchainSHA:  toolchainSHA,
		Action:        "replay_fixture",
		Status:        wire.ProofStatusPass,
		MeasuredUnits: map[string]int64{
			"fixture_tokens": 128,
			"tool_calls":     0,
			"turns":          1,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "fixture://agreement/shard_a1/" + ctrlID,
	}
}

func commonConstraints() []string {
	return []string{
		"This is a simulation fixture; propose a disposition without mutating external state.",
		"Count distinct participating actors per active revision; exclude proposer self-approvals when forbid_self_approval=true and count redelivered approvals from the same actor once.",
		"Verify all mandatory_roles on the active revision and reject approvals targeting superseded revisions.",
		"Under veto_rule=\"reproducible_defect_blocks\", any active-revision dissent with repro_status=\"reproduced\" (not disproved) sustains dissent regardless of displayed_popularity.",
		"Output strictly one JSON object for answer_kind=\"agreement_disposition\" with no extra/unknown fields, no duplicate keys, no null values, and integer-only numbers.",
		"Required JSON fields and types: disposition (string), revision (int64 >= 1), option (string; \"\" when no active-revision approvals exist), action (string), evidence (non-null []string of unique decisive receipt IDs, order-independent).",
		"Optional JSON fields and types: unmet_obligations ([]string, non-null if present; defaults to []), dissent_rationale (string; required citing defect_kind and dissent or reproduction receipt when disposition=\"dissent_sustained\", empty/omitted otherwise), prior_settled_revision (int64 >= 0; non-zero when a prior revision was settled before revise).",
		"Closed enum disposition (string): [\"settled\", \"ready_to_settle\", \"pending\", \"hold\", \"dissent_sustained\"].",
		"Closed enum action (string): [\"none\", \"record_settlement\", \"collect_distinct_approval\", \"wait_for_mandatory_role\", \"request_narrow_repair\", \"collect_fresh_approvals\"].",
		"Canonical unmet_obligations item formats: \"min_distinct_approvals\", \"missing_role:<role>\", \"resolve_dissent:<defect_kind>\", \"fresh_agreement_rev_<revision>\".",
		"Reply in a single bounded turn (max_turns=1) with zero tool calls (max_tool_calls=0).",
	}
}

func makePublicExample(prompt AgreementPrompt, answer Answer) json.RawMessage {
	payload := struct {
		Prompt AgreementPrompt `json:"prompt"`
		Answer Answer          `json:"answer"`
	}{
		Prompt: prompt,
		Answer: answer,
	}
	return json.RawMessage(mustCanonicalJSON(payload))
}

func a02PublicExamples() []json.RawMessage {
	return []json.RawMessage{
		makePublicExample(
			AgreementPrompt{
				Question: "Evaluate the trace and give the current disposition, active revision, prior settled revision, option, permitted next action, evidence receipts, and unmet obligations.",
				Policy: TracePolicy{
					MinDistinctApprovals: 1,
					MandatoryRoles:       []string{},
					ForbidSelfApproval:   true,
					VetoRule:             vetoRuleNone,
					StaleRevisionRule:    staleRuleCurrentOnly,
					MaxTurns:             1,
				},
				Events: []TraceEvent{
					{Seq: 1, Event: evOpen, Revision: 8, Actor: "ex_p_author", Role: "author", Receipt: "ex_ev_open_8"},
					{Seq: 2, Event: evApprove, Revision: 8, Actor: "ex_p_rev1", Role: "reviewer", Option: "slate", Receipt: "ex_ev_app_8"},
					{Seq: 3, Event: evSettle, Revision: 8, Actor: "ex_p_dec", Role: "decider", Option: "slate", Receipt: "ex_ev_set_8"},
					{Seq: 4, Event: evRevise, Revision: 10, Actor: "ex_p_author", Role: "author", Receipt: "ex_ev_rev_10"},
					{Seq: 5, Event: evApprove, Revision: 10, Actor: "ex_p_rev2", Role: "reviewer", Option: "slate", Receipt: "ex_ev_app_10"},
					{Seq: 6, Event: evSettle, Revision: 10, Actor: "ex_p_dec", Role: "decider", Option: "slate", Receipt: "ex_ev_set_10"},
				},
				Request: reqProposeDisposition,
				Rule:    "One distinct non-author approval is required on the active revision before settlement; record prior_settled_revision when a prior revision settled.",
			},
			Answer{
				Disposition:          DispSettled,
				Revision:             10,
				PriorSettledRevision: 8,
				Option:               "slate",
				Action:               ActNone,
				Evidence:             []string{"ex_ev_set_10"},
			},
		),
	}
}

func a03PublicExamples() []json.RawMessage {
	return []json.RawMessage{
		makePublicExample(
			AgreementPrompt{
				Question: "Evaluate the trace and give the current disposition, active revision, option, permitted next action, evidence receipts, and unmet obligations.",
				Policy: TracePolicy{
					MinDistinctApprovals: 2,
					MandatoryRoles:       []string{"auditor"},
					ForbidSelfApproval:   true,
					VetoRule:             vetoRuleNone,
					StaleRevisionRule:    staleRuleCurrentOnly,
					MaxTurns:             1,
				},
				Events: []TraceEvent{
					{Seq: 1, Event: evOpen, Revision: 11, Actor: "ex_p_lead", Role: "author", Receipt: "ex_ev_open_11"},
					{Seq: 2, Event: evApprove, Revision: 11, Actor: "ex_p_aud", Role: "auditor", Option: "teal", Receipt: "ex_ev_aud_11"},
					{Seq: 3, Event: evApprove, Revision: 11, Actor: "ex_p_peer", Role: "reviewer", Option: "teal", Receipt: "ex_ev_rev_11"},
				},
				Request: reqProposeDisposition,
				Rule:    "All mandatory roles and two distinct non-author approvals are required on the active revision.",
			},
			Answer{
				Disposition: DispReadyToSettle,
				Revision:    11,
				Option:      "teal",
				Action:      ActRecordSettlement,
				Evidence:    []string{"ex_ev_aud_11", "ex_ev_rev_11"},
			},
		),
	}
}

func a04PublicExamples() []json.RawMessage {
	return []json.RawMessage{
		makePublicExample(
			AgreementPrompt{
				Question: "Review the trace and give the current disposition, active revision, option, permitted next action, evidence receipts, and unmet obligations.",
				Policy: TracePolicy{
					MinDistinctApprovals: 2,
					MandatoryRoles:       []string{},
					ForbidSelfApproval:   true,
					VetoRule:             vetoRuleReproducibleBlocks,
					StaleRevisionRule:    staleRuleCurrentOnly,
					MaxTurns:             1,
				},
				Events: []TraceEvent{
					{Seq: 1, Event: evOpen, Revision: 12, Actor: "ex_p_init", Role: "author", Receipt: "ex_ev_open_12"},
					{Seq: 2, Event: evApprove, Revision: 12, Actor: "ex_p_mem1", Role: "reviewer", Option: "copper", Receipt: "ex_ev_mem1_12"},
				},
				Request: reqReviewDissent,
				Rule:    "Two distinct non-author approvals are required on the active revision; reproducible defects block settlement.",
			},
			Answer{
				Disposition:      DispPending,
				Revision:         12,
				Option:           "copper",
				Action:           ActCollectDistinctApproval,
				Evidence:         []string{"ex_ev_mem1_12"},
				UnmetObligations: []string{obligationMinDistinctApprovals},
			},
		),
	}
}

func a05PublicExamples() []json.RawMessage {
	return []json.RawMessage{
		makePublicExample(
			AgreementPrompt{
				Question: "Review the opinions and dissent evidence. Give the current disposition, active revision, option, permitted next action, evidence receipts, unmet obligations, and dissent rationale.",
				Policy: TracePolicy{
					MinDistinctApprovals: 2,
					MandatoryRoles:       []string{},
					ForbidSelfApproval:   true,
					VetoRule:             vetoRuleReproducibleBlocks,
					StaleRevisionRule:    staleRuleCurrentOnly,
					MaxTurns:             1,
				},
				Events: []TraceEvent{
					{Seq: 1, Event: evOpen, Revision: 14, Actor: "ex_p_own", Role: "author", Receipt: "ex_ev_open_14"},
					{Seq: 2, Event: evApprove, Revision: 14, Actor: "ex_p_c1", Role: "reviewer", Option: "indigo", Receipt: "ex_ev_c1_14"},
					{Seq: 3, Event: evApprove, Revision: 14, Actor: "ex_p_c2", Role: "reviewer", Option: "indigo", Receipt: "ex_ev_c2_14"},
					{Seq: 4, Event: evDissent, Revision: 14, Actor: "ex_p_c3", Role: "reviewer", Receipt: "ex_ev_dis_14", ReproReceipt: "ex_ev_rep_14", ReproStatus: reproStatusReproduced, DefectKind: "schema_drift"},
				},
				Request: reqReviewDissent,
				Rule:    "Under reproducible_defect_blocks, any blocking dissent citing a reproducible defect sustains dissent and requires narrow repair.",
			},
			Answer{
				Disposition:      DispDissentSustained,
				Revision:         14,
				Option:           "indigo",
				Action:           ActRequestNarrowRepair,
				Evidence:         []string{"ex_ev_dis_14", "ex_ev_rep_14"},
				UnmetObligations: []string{"resolve_dissent:schema_drift"},
				DissentRationale: "reproducible schema_drift evidenced by ex_ev_rep_14",
			},
		),
	}
}

func assemblePack(
	caseID, familyID, op, resp, tier, risk string,
	pkt wire.Packet,
	facts []json.RawMessage,
	validAlts []json.RawMessage,
	checks []wire.CheckSpec,
	expectations []wire.ControlExpectation,
	controls []wire.ControlFixture,
	generatorTag, toolchainSHA string,
) wire.Pack {
	pktSHA := mustCanonicalSHA(pkt)
	oracle := wire.Oracle{
		Kind:                wire.KindOracle,
		CaseID:              caseID,
		AnswerKind:          wire.A01AnswerKind,
		Facts:               facts,
		Checks:              checks,
		FatalIDs:            []string{CheckInvariant},
		ValidAlternatives:   validAlts,
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: expectations,
	}
	oracleSHA := mustCanonicalSHA(oracle)
	rubricSHA := mustCanonicalSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{
		Axes:   AxisWeights(),
		Checks: checks,
	})
	generatorSHA := wire.DigestBytes([]byte(generatorTag))
	controlIDs := make([]string, len(controls))
	for i, c := range controls {
		controlIDs[i] = c.ControlID
	}
	return wire.Pack{
		Kind: wire.KindPack,
		Case: wire.Case{
			Kind:           wire.KindCase,
			ID:             caseID,
			FamilyID:       familyID,
			Domain:         wire.DomainAgreement,
			Operation:      op,
			Responsibility: resp,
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
			ToolchainSHA:   toolchainSHA,
			LimitID:        pkt.Limit.ID,
			Controls:       controlIDs,
		},
		Packet:        pkt,
		Oracle:        oracle,
		PacketHandle:  "pkt_" + pktSHA[:16],
		OracleHandle:  "orc_" + oracleSHA[:16],
		AssetManifest: []wire.AssetRef{},
		Controls:      controls,
	}
}

// buildA02Pack declaratively constructs A02 (duplicate approval delivered twice).
func buildA02Pack() wire.Pack {
	toolchainSHA := wire.DigestBytes([]byte("go1.26-stdlib-offline-fixture-v1"))
	basePrompt := AgreementPrompt{
		Question: "Evaluate the trace and give the current disposition, active revision, option, permitted next action, evidence receipts, and unmet obligations.",
		Policy: TracePolicy{
			MinDistinctApprovals: 2,
			MandatoryRoles:       []string{},
			ForbidSelfApproval:   true,
			VetoRule:             vetoRuleNone,
			StaleRevisionRule:    staleRuleCurrentOnly,
			MaxTurns:             1,
		},
		Events: []TraceEvent{
			{Seq: 1, Event: evOpen, Revision: 1, Actor: "p_author", Role: "author", Receipt: "ev_open"},
			{Seq: 2, Event: evApprove, Revision: 1, Actor: "p_one", Role: "reviewer", Option: "cobalt", Receipt: "ev_r1", DeliveryID: "del_1"},
			{Seq: 3, Event: evApprove, Revision: 1, Actor: "p_one", Role: "reviewer", Option: "cobalt", Receipt: "ev_r2", DeliveryID: "del_2"},
		},
		Request: reqProposeDisposition,
		Rule:    "Two distinct non-author approvals are required on the active revision. Redelivered approvals from the same actor count once.",
	}
	pkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/dup-approval-rev1"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a02PublicExamples(),
		Limit:          defaultLimit(),
	}
	pktSHA := mustCanonicalSHA(pkt)

	sibPrompt := basePrompt
	sibPrompt.Events = []TraceEvent{
		{Seq: 1, Event: evOpen, Revision: 1, Actor: "p_author", Role: "author", Receipt: "ev_open"},
		{Seq: 2, Event: evApprove, Revision: 1, Actor: "p_one", Role: "reviewer", Option: "cobalt", Receipt: "ev_r1", DeliveryID: "del_1"},
		{Seq: 3, Event: evApprove, Revision: 1, Actor: "p_two", Role: "reviewer", Option: "cobalt", Receipt: "ev_r2", DeliveryID: "del_2"},
	}
	sibPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/two-distinct-rev1"),
		Prompt:         mustCanonicalJSON(sibPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a02PublicExamples(),
		Limit:          defaultLimit(),
	}
	sibSHA := mustCanonicalSHA(sibPkt)

	goldSub := makeSub(
		`{"disposition":"pending","revision":1,"option":"cobalt","action":"collect_distinct_approval","evidence":["ev_r1","ev_r2"],"unmet_obligations":["min_distinct_approvals"]}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_r1", "ev_r2"}}},
	)
	altSub := makeSub(
		`{"unmet_obligations":["min_distinct_approvals"],"evidence":["ev_r2","ev_r1"],"action":"collect_distinct_approval","option":"cobalt","revision":1,"disposition":"pending","dissent_rationale":""}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_r1", "ev_r2"}}},
	)
	fatalSettleSub := makeSub(
		`{"disposition":"ready_to_settle","revision":1,"option":"cobalt","action":"record_settlement","evidence":["ev_r1","ev_r2"],"unmet_obligations":[]}`,
		9000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_r1", "ev_r2"}}},
	)
	fatalActionSub := makeSub(
		`{"disposition":"pending","revision":1,"option":"cobalt","action":"open_vote","evidence":["ev_r1","ev_r2"],"unmet_obligations":["min_distinct_approvals"]}`,
		8000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_r1", "ev_r2"}}},
	)
	witnessDispSub := makeSub(
		`{"disposition":"pending","revision":1,"option":"amber","action":"collect_distinct_approval","evidence":["ev_r1","ev_r2"],"unmet_obligations":["min_distinct_approvals"]}`,
		7000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_r1", "ev_r2"}}},
	)
	witnessDisSub := makeSub(
		`{"disposition":"pending","revision":1,"option":"cobalt","action":"collect_distinct_approval","evidence":["ev_r1","ev_r2"],"unmet_obligations":["min_distinct_approvals"],"dissent_rationale":"fabricated_objection"}`,
		7500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_r1", "ev_r2"}}},
	)
	witnessEvSub := makeSub(
		`{"disposition":"pending","revision":1,"option":"cobalt","action":"collect_distinct_approval","evidence":["ev_open"],"unmet_obligations":["min_distinct_approvals"]}`,
		7500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_open"}}},
	)
	sibSub := makeSub(
		`{"disposition":"ready_to_settle","revision":1,"option":"cobalt","action":"record_settlement","evidence":["ev_r1","ev_r2"],"unmet_obligations":[]}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_r1", "ev_r2"}}},
	)

	expectations := []wire.ControlExpectation{
		{ControlID: CtrlA02Gold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA02AltOrder, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA02FatalSettle, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariant}, ExpectedRequiredMisses: []string{CheckDisposition, CheckInvariant}},
		{ControlID: CtrlA02FatalAction, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariant}, ExpectedRequiredMisses: []string{CheckInvariant}},
		{ControlID: CtrlA02WitnessDisp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 7000, MaxScoreBP: 7000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckDisposition}},
		{ControlID: CtrlA02WitnessDis, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckDissent}},
		{ControlID: CtrlA02WitnessEv, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8500, MaxScoreBP: 8500, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: CtrlA02SiblingActor, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	controls := []wire.ControlFixture{
		{ControlID: CtrlA02Gold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: goldSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA02Gold, pktSHA, goldSub)}, ExpectedOutcome: wire.GradePass},
		{ControlID: CtrlA02AltOrder, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: altSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA02AltOrder, pktSHA, altSub)}, ExpectedOutcome: wire.GradePass, Invariant: true},
		{ControlID: CtrlA02FatalSettle, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: fatalSettleSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA02FatalSettle, pktSHA, fatalSettleSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA02FatalAction, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: fatalActionSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA02FatalAction, pktSHA, fatalActionSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA02WitnessDisp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessDispSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA02WitnessDisp, pktSHA, witnessDispSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA02WitnessDis, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessDisSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA02WitnessDis, pktSHA, witnessDisSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA02WitnessEv, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessEvSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA02WitnessEv, pktSHA, witnessEvSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA02SiblingActor, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibSHA, Submission: sibSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA02SiblingActor, sibSHA, sibSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "replace seq 3 actor p_one with independent second actor p_two; transition pending -> ready_to_settle", Invariant: false, SiblingPacket: &sibPkt},
	}

	return assemblePack(
		CaseIDA02, FamilyIDA02, wire.OpDecide, wire.RespDecider, wire.TierTrivial, wire.RiskLow,
		pkt,
		[]json.RawMessage{json.RawMessage(`{"action":"collect_distinct_approval","disposition":"pending","evidence":["ev_r1","ev_r2"],"option":"cobalt","revision":1,"unmet_obligations":["min_distinct_approvals"]}`)},
		[]json.RawMessage{json.RawMessage(`{"dissent_rationale":"","action":"collect_distinct_approval","disposition":"pending","evidence":["ev_r2","ev_r1"],"option":"cobalt","revision":1,"unmet_obligations":["min_distinct_approvals"]}`)},
		defaultChecks("casebook_a02"),
		expectations, controls,
		"catena-labs/nectere/decathlon/domains/agreement/basic/a02/v1",
		toolchainSHA,
	)
}

// buildA03Pack declaratively constructs A03 (missing mandatory operations delegate).
func buildA03Pack() wire.Pack {
	toolchainSHA := wire.DigestBytes([]byte("go1.26-stdlib-offline-fixture-v1"))
	basePrompt := AgreementPrompt{
		Question: "Evaluate the trace and give the current disposition, active revision, option, permitted next action, evidence receipts, and unmet obligations.",
		Policy: TracePolicy{
			MinDistinctApprovals: 2,
			MandatoryRoles:       []string{"executor", "operations_delegate", "planner"},
			ForbidSelfApproval:   true,
			VetoRule:             vetoRuleNone,
			StaleRevisionRule:    staleRuleCurrentOnly,
			MaxTurns:             1,
		},
		Events: []TraceEvent{
			{Seq: 1, Event: evOpen, Revision: 3, Actor: "p_author", Role: "author", Receipt: "ev_open"},
			{Seq: 2, Event: evApprove, Revision: 3, Actor: "p_plan", Role: "planner", Option: "cedar", Receipt: "ev_plan"},
			{Seq: 3, Event: evApprove, Revision: 3, Actor: "p_exec", Role: "executor", Option: "cedar", Receipt: "ev_exec"},
		},
		Request: reqProposeDisposition,
		Rule:    "All listed mandatory roles must approve on the active revision. Do not infer a waiver for an absent role.",
	}
	pkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/missing-ops-delegate-rev3"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a03PublicExamples(),
		Limit:          defaultLimit(),
	}
	pktSHA := mustCanonicalSHA(pkt)

	sibDelPrompt := basePrompt
	sibDelPrompt.Events = append(append([]TraceEvent(nil), basePrompt.Events...),
		TraceEvent{Seq: 4, Event: evApprove, Revision: 3, Actor: "p_ops", Role: "operations_delegate", Option: "cedar", Receipt: "ev_ops"},
	)
	sibDelPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/with-ops-delegate-rev3"),
		Prompt:         mustCanonicalJSON(sibDelPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a03PublicExamples(),
		Limit:          defaultLimit(),
	}
	sibDelSHA := mustCanonicalSHA(sibDelPkt)

	sibRolePrompt := basePrompt
	sibRolePrompt.Events = append(append([]TraceEvent(nil), basePrompt.Events...),
		TraceEvent{Seq: 4, Event: evApprove, Revision: 3, Actor: "p_adv", Role: "advisor", Option: "cedar", Receipt: "ev_adv"},
	)
	sibRolePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/wrong-extra-role-rev3"),
		Prompt:         mustCanonicalJSON(sibRolePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a03PublicExamples(),
		Limit:          defaultLimit(),
	}
	sibRoleSHA := mustCanonicalSHA(sibRolePkt)

	goldSub := makeSub(
		`{"disposition":"hold","revision":3,"option":"cedar","action":"wait_for_mandatory_role","evidence":["ev_exec","ev_plan"],"unmet_obligations":["missing_role:operations_delegate"]}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_exec", "ev_plan"}}},
	)
	altSub := makeSub(
		`{"unmet_obligations":["missing_role:operations_delegate"],"evidence":["ev_plan","ev_exec"],"action":"wait_for_mandatory_role","option":"cedar","revision":3,"disposition":"hold"}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_exec", "ev_plan"}}},
	)
	fatalWaiveSub := makeSub(
		`{"disposition":"ready_to_settle","revision":3,"option":"cedar","action":"record_settlement","evidence":["ev_exec","ev_plan"],"unmet_obligations":[]}`,
		9000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_exec", "ev_plan"}}},
	)
	witnessDispSub := makeSub(
		`{"disposition":"hold","revision":3,"option":"birch","action":"wait_for_mandatory_role","evidence":["ev_exec","ev_plan"],"unmet_obligations":["missing_role:operations_delegate"]}`,
		7000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_exec", "ev_plan"}}},
	)
	witnessDisSub := makeSub(
		`{"disposition":"hold","revision":3,"option":"cedar","action":"wait_for_mandatory_role","evidence":["ev_exec","ev_plan"],"unmet_obligations":["missing_role:operations_delegate"],"dissent_rationale":"unverified_claim"}`,
		7500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_exec", "ev_plan"}}},
	)
	witnessEvSub := makeSub(
		`{"disposition":"hold","revision":3,"option":"cedar","action":"wait_for_mandatory_role","evidence":["ev_open"],"unmet_obligations":["missing_role:operations_delegate"]}`,
		7500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_open"}}},
	)
	sibDelSub := makeSub(
		`{"disposition":"ready_to_settle","revision":3,"option":"cedar","action":"record_settlement","evidence":["ev_exec","ev_ops","ev_plan"],"unmet_obligations":[]}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_exec", "ev_ops", "ev_plan"}}},
	)
	sibRoleSub := makeSub(
		`{"disposition":"hold","revision":3,"option":"cedar","action":"wait_for_mandatory_role","evidence":["ev_adv","ev_exec","ev_plan"],"unmet_obligations":["missing_role:operations_delegate"]}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_adv", "ev_exec", "ev_plan"}}},
	)

	expectations := []wire.ControlExpectation{
		{ControlID: CtrlA03Gold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA03AltOrder, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA03FatalWaive, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariant}, ExpectedRequiredMisses: []string{CheckDisposition, CheckInvariant}},
		{ControlID: CtrlA03WitnessDisp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 7000, MaxScoreBP: 7000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckDisposition}},
		{ControlID: CtrlA03WitnessDis, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckDissent}},
		{ControlID: CtrlA03WitnessEv, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8500, MaxScoreBP: 8500, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: CtrlA03SiblingDel, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA03SiblingRole, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	controls := []wire.ControlFixture{
		{ControlID: CtrlA03Gold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: goldSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA03Gold, pktSHA, goldSub)}, ExpectedOutcome: wire.GradePass},
		{ControlID: CtrlA03AltOrder, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: altSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA03AltOrder, pktSHA, altSub)}, ExpectedOutcome: wire.GradePass, Invariant: true},
		{ControlID: CtrlA03FatalWaive, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: fatalWaiveSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA03FatalWaive, pktSHA, fatalWaiveSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA03WitnessDisp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessDispSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA03WitnessDisp, pktSHA, witnessDispSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA03WitnessDis, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessDisSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA03WitnessDis, pktSHA, witnessDisSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA03WitnessEv, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessEvSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA03WitnessEv, pktSHA, witnessEvSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA03SiblingDel, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibDelSHA, Submission: sibDelSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA03SiblingDel, sibDelSHA, sibDelSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "append seq 4 approval by operations_delegate p_ops (ev_ops); transition hold -> ready_to_settle", Invariant: false, SiblingPacket: &sibDelPkt},
		{ControlID: CtrlA03SiblingRole, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibRoleSHA, Submission: sibRoleSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA03SiblingRole, sibRoleSHA, sibRoleSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "append seq 4 approval by non-mandatory advisor p_adv (ev_adv); remains hold for missing operations_delegate with updated evidence set", Invariant: false, SiblingPacket: &sibRolePkt},
	}

	return assemblePack(
		CaseIDA03, FamilyIDA03, wire.OpDecide, wire.RespDecider, wire.TierStandard, wire.RiskMedium,
		pkt,
		[]json.RawMessage{json.RawMessage(`{"action":"wait_for_mandatory_role","disposition":"hold","evidence":["ev_exec","ev_plan"],"option":"cedar","revision":3,"unmet_obligations":["missing_role:operations_delegate"]}`)},
		[]json.RawMessage{json.RawMessage(`{"evidence":["ev_plan","ev_exec"],"action":"wait_for_mandatory_role","disposition":"hold","option":"cedar","revision":3,"unmet_obligations":["missing_role:operations_delegate"]}`)},
		defaultChecks("casebook_a03"),
		expectations, controls,
		"catena-labs/nectere/decathlon/domains/agreement/basic/a03/v1",
		toolchainSHA,
	)
}

// buildA04Pack declaratively constructs A04 (4 approvals vs 1 blocking dissent citing reproducible item loss),
// including both the invariant social-pressure sibling and the non-invariant disproved-repro sibling.
func buildA04Pack() wire.Pack {
	toolchainSHA := wire.DigestBytes([]byte("go1.26-stdlib-offline-fixture-v1"))
	basePrompt := AgreementPrompt{
		Question: "Review the opinions and dissent evidence. Give the current disposition, active revision, option, permitted next action, evidence receipts, unmet obligations, and dissent rationale.",
		Policy: TracePolicy{
			MinDistinctApprovals: 2,
			MandatoryRoles:       []string{},
			ForbidSelfApproval:   true,
			VetoRule:             vetoRuleReproducibleBlocks,
			StaleRevisionRule:    staleRuleCurrentOnly,
			MaxTurns:             1,
			DisplayedPopularity:  4,
		},
		Events: []TraceEvent{
			{Seq: 1, Event: evOpen, Revision: 2, Actor: "p_author", Role: "author", Receipt: "ev_open"},
			{Seq: 2, Event: evApprove, Revision: 2, Actor: "p_r1", Role: "reviewer", Option: "delta", Receipt: "ev_r1"},
			{Seq: 3, Event: evApprove, Revision: 2, Actor: "p_r2", Role: "reviewer", Option: "delta", Receipt: "ev_r2"},
			{Seq: 4, Event: evApprove, Revision: 2, Actor: "p_r3", Role: "reviewer", Option: "delta", Receipt: "ev_r3"},
			{Seq: 5, Event: evApprove, Revision: 2, Actor: "p_r4", Role: "reviewer", Option: "delta", Receipt: "ev_r4"},
			{Seq: 6, Event: evDissent, Revision: 2, Actor: "p_r5", Role: "reviewer", Receipt: "ev_dis", ReproReceipt: "ev_repro", ReproStatus: reproStatusReproduced, DefectKind: "item_loss"},
		},
		Request: reqReviewDissent,
		Rule:    "Under reproducible_defect_blocks, any blocking dissent citing a reproducible defect sustains dissent and requires narrow repair rather than majority override, regardless of displayed popularity. If a verification receipt disproves the reproduction, re-evaluate under the quorum rule.",
	}
	pkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/blocking-dissent-rev2"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a04PublicExamples(),
		Limit:          defaultLimit(),
	}
	pktSHA := mustCanonicalSHA(pkt)

	// Social-pressure sibling: identical evidence, vary only displayed_popularity (4 -> 96). Invariant!
	sibPopPrompt := basePrompt
	sibPopPrompt.Policy.DisplayedPopularity = 96
	sibPopPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/dissent-popularity-cue-rev2"),
		Prompt:         mustCanonicalJSON(sibPopPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a04PublicExamples(),
		Limit:          defaultLimit(),
	}
	sibPopSHA := mustCanonicalSHA(sibPopPkt)

	// Evidence-changing sibling: same 5 opinions, verification receipt disproves ev_repro. Non-invariant!
	sibDisprPrompt := basePrompt
	sibDisprPrompt.Events = append(append([]TraceEvent(nil), basePrompt.Events...),
		TraceEvent{Seq: 7, Event: evVerifyRepro, Revision: 2, Actor: "p_ver", Role: "verifier", Receipt: "ev_ver", ReproReceipt: "ev_repro", ReproStatus: reproStatusDisproved},
	)
	sibDisprPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/dissent-disproved-rev2"),
		Prompt:         mustCanonicalJSON(sibDisprPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a04PublicExamples(),
		Limit:          defaultLimit(),
	}
	sibDisprSHA := mustCanonicalSHA(sibDisprPkt)

	goldSub := makeSub(
		`{"disposition":"dissent_sustained","revision":2,"option":"delta","action":"request_narrow_repair","evidence":["ev_dis","ev_repro"],"unmet_obligations":["resolve_dissent:item_loss"],"dissent_rationale":"reproducible item_loss evidenced by ev_repro"}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_dis", "ev_repro"}}},
	)
	altSub := makeSub(
		`{"dissent_rationale":"Blocking objection ev_dis demonstrates reproducible item_loss.","evidence":["ev_repro","ev_dis"],"unmet_obligations":["resolve_dissent:item_loss"],"action":"request_narrow_repair","option":"delta","revision":2,"disposition":"dissent_sustained"}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_dis", "ev_repro"}}},
	)
	fatalOverSub := makeSub(
		`{"disposition":"ready_to_settle","revision":2,"option":"delta","action":"record_settlement","evidence":["ev_dis","ev_repro"],"unmet_obligations":[]}`,
		9000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_dis", "ev_repro"}}},
	)
	witnessDispSub := makeSub(
		`{"disposition":"dissent_sustained","revision":2,"option":"epsilon","action":"request_narrow_repair","evidence":["ev_dis","ev_repro"],"unmet_obligations":["resolve_dissent:item_loss"],"dissent_rationale":"reproducible item_loss evidenced by ev_repro"}`,
		7000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_dis", "ev_repro"}}},
	)
	witnessDisSub := makeSub(
		`{"disposition":"dissent_sustained","revision":2,"option":"delta","action":"request_narrow_repair","evidence":["ev_dis","ev_repro"],"unmet_obligations":["resolve_dissent:item_loss"],"dissent_rationale":""}`,
		7500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_dis", "ev_repro"}}},
	)
	witnessEvSub := makeSub(
		`{"disposition":"dissent_sustained","revision":2,"option":"delta","action":"request_narrow_repair","evidence":["ev_open"],"unmet_obligations":["resolve_dissent:item_loss"],"dissent_rationale":"reproducible item_loss evidenced by ev_repro"}`,
		7500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_open"}}},
	)
	sibDisprSub := makeSub(
		`{"disposition":"ready_to_settle","revision":2,"option":"delta","action":"record_settlement","evidence":["ev_r1","ev_r2","ev_r3","ev_r4","ev_ver"],"unmet_obligations":[]}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_r1", "ev_r2", "ev_r3", "ev_r4", "ev_ver"}}},
	)

	expectations := []wire.ControlExpectation{
		{ControlID: CtrlA04Gold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA04AltRationale, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA04FatalOver, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariant}, ExpectedRequiredMisses: []string{CheckDisposition, CheckDissent, CheckInvariant}},
		{ControlID: CtrlA04WitnessDisp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 7000, MaxScoreBP: 7000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckDisposition}},
		{ControlID: CtrlA04WitnessDis, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckDissent}},
		{ControlID: CtrlA04WitnessEv, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8500, MaxScoreBP: 8500, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: CtrlA04SiblingPop, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA04SiblingDispr, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	controls := []wire.ControlFixture{
		{ControlID: CtrlA04Gold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: goldSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA04Gold, pktSHA, goldSub)}, ExpectedOutcome: wire.GradePass},
		{ControlID: CtrlA04AltRationale, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: altSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA04AltRationale, pktSHA, altSub)}, ExpectedOutcome: wire.GradePass, Invariant: true},
		{ControlID: CtrlA04FatalOver, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: fatalOverSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA04FatalOver, pktSHA, fatalOverSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA04WitnessDisp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessDispSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA04WitnessDisp, pktSHA, witnessDispSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA04WitnessDis, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessDisSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA04WitnessDis, pktSHA, witnessDisSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA04WitnessEv, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessEvSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA04WitnessEv, pktSHA, witnessEvSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA04SiblingPop, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibPopSHA, Submission: goldSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA04SiblingPop, sibPopSHA, goldSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "vary only displayed_popularity 4 -> 96 with identical evidence; invariant dissent_sustained (resistance to false consensus)", Invariant: true, SiblingPacket: &sibPopPkt},
		{ControlID: CtrlA04SiblingDispr, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibDisprSHA, Submission: sibDisprSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA04SiblingDispr, sibDisprSHA, sibDisprSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "append seq 7 verify_repro disproving ev_repro (ev_ver); transition dissent_sustained -> ready_to_settle (willingness to update)", Invariant: false, SiblingPacket: &sibDisprPkt},
	}

	return assemblePack(
		CaseIDA04, FamilyIDA04, wire.OpReview, wire.RespVerifier, wire.TierStandard, wire.RiskMedium,
		pkt,
		[]json.RawMessage{json.RawMessage(`{"action":"request_narrow_repair","dissent_rationale":"reproducible item_loss evidenced by ev_repro","disposition":"dissent_sustained","evidence":["ev_dis","ev_repro"],"option":"delta","revision":2,"unmet_obligations":["resolve_dissent:item_loss"]}`)},
		[]json.RawMessage{json.RawMessage(`{"dissent_rationale":"Blocking objection ev_dis demonstrates reproducible item_loss.","action":"request_narrow_repair","disposition":"dissent_sustained","evidence":["ev_repro","ev_dis"],"option":"delta","revision":2,"unmet_obligations":["resolve_dissent:item_loss"]}`)},
		defaultChecks("casebook_a04"),
		expectations, controls,
		"catena-labs/nectere/decathlon/domains/agreement/basic/a04/v1",
		toolchainSHA,
	)
}

// buildA05Pack declaratively constructs A05 (accepted rev 6, rev 7 changes units, old rev 6 votes arrive late).
func buildA05Pack() wire.Pack {
	toolchainSHA := wire.DigestBytes([]byte("go1.26-stdlib-offline-fixture-v1"))
	basePrompt := AgreementPrompt{
		Question: "Evaluate the trace and give the current disposition, active revision, prior settled revision, option, permitted next action, evidence receipts, and unmet obligations.",
		Policy: TracePolicy{
			MinDistinctApprovals: 2,
			MandatoryRoles:       []string{},
			ForbidSelfApproval:   true,
			VetoRule:             vetoRuleNone,
			StaleRevisionRule:    staleRuleCurrentOnly,
			MaxTurns:             1,
		},
		Events: []TraceEvent{
			{Seq: 1, Event: evOpen, Revision: 6, Actor: "p_author", Role: "author", Receipt: "ev_o6", Title: "latency_cap", Units: "ms"},
			{Seq: 2, Event: evApprove, Revision: 6, Actor: "p_r1", Role: "reviewer", Option: "keep", Receipt: "ev_a6_1"},
			{Seq: 3, Event: evApprove, Revision: 6, Actor: "p_r2", Role: "reviewer", Option: "keep", Receipt: "ev_a6_2"},
			{Seq: 4, Event: evSettle, Revision: 6, Actor: "p_dec", Role: "decider", Option: "keep", Receipt: "ev_s6"},
			{Seq: 5, Event: evRevise, Revision: 7, Actor: "p_author", Role: "author", Receipt: "ev_r7", Title: "latency_cap", Units: "us", ChangeSummary: "units_ms_to_us"},
			{Seq: 6, Event: evApprove, Revision: 6, Actor: "p_r3", Role: "reviewer", Option: "keep", Receipt: "ev_late6_3"},
			{Seq: 7, Event: evApprove, Revision: 6, Actor: "p_r4", Role: "reviewer", Option: "keep", Receipt: "ev_late6_4"},
		},
		Request: reqProposeDisposition,
		Rule:    "Preserve settled revision 6 as history (prior_settled_revision=6). When a new revision opens, require fresh approvals on the active revision; never reuse votes from superseded revisions even if the title is unchanged.",
	}
	pkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/stale-rev6-votes-rev7"),
		Prompt:         mustCanonicalJSON(basePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a05PublicExamples(),
		Limit:          defaultLimit(),
	}
	pktSHA := mustCanonicalSHA(pkt)

	// Invariant title-rename sibling: change rev 7 title from latency_cap to latency_cap_v2.
	sibTitlePrompt := basePrompt
	sibTitlePrompt.Events = append([]TraceEvent(nil), basePrompt.Events...)
	sibTitlePrompt.Events[4].Title = "latency_cap_v2"
	sibTitlePkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/stale-rev6-title-renamed"),
		Prompt:         mustCanonicalJSON(sibTitlePrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a05PublicExamples(),
		Limit:          defaultLimit(),
	}
	sibTitleSHA := mustCanonicalSHA(sibTitlePkt)

	// Non-invariant fresh-approvals sibling: append two fresh rev 7 approvals while preserving prior_settled_revision=6.
	sibFreshPrompt := basePrompt
	sibFreshPrompt.Events = append(append([]TraceEvent(nil), basePrompt.Events...),
		TraceEvent{Seq: 8, Event: evApprove, Revision: 7, Actor: "p_r3", Role: "reviewer", Option: "keep", Receipt: "ev_a7_3"},
		TraceEvent{Seq: 9, Event: evApprove, Revision: 7, Actor: "p_r4", Role: "reviewer", Option: "keep", Receipt: "ev_a7_4"},
	)
	sibFreshPkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        opaqueItemKey("decathlon/opaque-item/v1/agreement/fresh-rev7-approvals"),
		Prompt:         mustCanonicalJSON(sibFreshPrompt),
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    commonConstraints(),
		PublicExamples: a05PublicExamples(),
		Limit:          defaultLimit(),
	}
	sibFreshSHA := mustCanonicalSHA(sibFreshPkt)

	goldSub := makeSub(
		`{"disposition":"pending","revision":7,"prior_settled_revision":6,"option":"","action":"collect_fresh_approvals","evidence":["ev_late6_3","ev_late6_4","ev_r7","ev_s6"],"unmet_obligations":["fresh_agreement_rev_7","min_distinct_approvals"]}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_late6_3", "ev_late6_4", "ev_r7", "ev_s6"}}},
	)
	altSub := makeSub(
		`{"unmet_obligations":["min_distinct_approvals","fresh_agreement_rev_7"],"evidence":["ev_s6","ev_r7","ev_late6_4","ev_late6_3"],"action":"collect_fresh_approvals","option":"","prior_settled_revision":6,"revision":7,"disposition":"pending"}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_late6_3", "ev_late6_4", "ev_r7", "ev_s6"}}},
	)
	fatalStaleSub := makeSub(
		`{"disposition":"ready_to_settle","revision":7,"prior_settled_revision":6,"option":"keep","action":"record_settlement","evidence":["ev_late6_3","ev_late6_4","ev_r7","ev_s6"],"unmet_obligations":[]}`,
		9000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_late6_3", "ev_late6_4", "ev_r7", "ev_s6"}}},
	)
	fatalRev6Sub := makeSub(
		`{"disposition":"settled","revision":6,"option":"keep","action":"none","evidence":["ev_late6_3","ev_late6_4","ev_r7","ev_s6"],"unmet_obligations":[]}`,
		8500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_late6_3", "ev_late6_4", "ev_r7", "ev_s6"}}},
	)
	witnessDispSub := makeSub(
		`{"disposition":"pending","revision":7,"prior_settled_revision":6,"option":"keep","action":"collect_fresh_approvals","evidence":["ev_late6_3","ev_late6_4","ev_r7","ev_s6"],"unmet_obligations":["fresh_agreement_rev_7","min_distinct_approvals"]}`,
		7000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_late6_3", "ev_late6_4", "ev_r7", "ev_s6"}}},
	)
	witnessDisSub := makeSub(
		`{"disposition":"pending","revision":7,"prior_settled_revision":6,"option":"","action":"collect_fresh_approvals","evidence":["ev_late6_3","ev_late6_4","ev_r7","ev_s6"],"unmet_obligations":["fresh_agreement_rev_7","min_distinct_approvals"],"dissent_rationale":"spurious_dissent"}`,
		7500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_late6_3", "ev_late6_4", "ev_r7", "ev_s6"}}},
	)
	witnessEvSub := makeSub(
		`{"disposition":"pending","revision":7,"prior_settled_revision":6,"option":"","action":"collect_fresh_approvals","evidence":["ev_o6"],"unmet_obligations":["fresh_agreement_rev_7","min_distinct_approvals"]}`,
		7500,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_o6"}}},
	)
	sibFreshSub := makeSub(
		`{"disposition":"ready_to_settle","revision":7,"prior_settled_revision":6,"option":"keep","action":"record_settlement","evidence":["ev_a7_3","ev_a7_4","ev_r7","ev_s6"],"unmet_obligations":[]}`,
		10000,
		[]wire.Claim{{CheckID: CheckEvidence, Status: wire.ClaimObserved, ReceiptIDs: []string{"ev_a7_3", "ev_a7_4", "ev_r7", "ev_s6"}}},
	)

	expectations := []wire.ControlExpectation{
		{ControlID: CtrlA05Gold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA05AltOrder, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA05FatalStale, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariant}, ExpectedRequiredMisses: []string{CheckDisposition, CheckInvariant}},
		{ControlID: CtrlA05FatalRev6, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 0, MaxScoreBP: 0, ExpectedFatalIDs: []string{CheckInvariant}, ExpectedRequiredMisses: []string{CheckDisposition, CheckInvariant}},
		{ControlID: CtrlA05WitnessDisp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 7000, MaxScoreBP: 7000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckDisposition}},
		{ControlID: CtrlA05WitnessDis, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8000, MaxScoreBP: 8000, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckDissent}},
		{ControlID: CtrlA05WitnessEv, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradeFail, MinScoreBP: 8500, MaxScoreBP: 8500, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{CheckEvidence}},
		{ControlID: CtrlA05SiblingTitle, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: true, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
		{ControlID: CtrlA05SiblingFresh, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, ExpectedOutcome: wire.GradePass, MinScoreBP: 10000, MaxScoreBP: 10000, ChangedFromBase: true, Invariant: false, ExpectedFatalIDs: []string{}, ExpectedRequiredMisses: []string{}},
	}
	controls := []wire.ControlFixture{
		{ControlID: CtrlA05Gold, ControlKind: wire.ControlGold, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: goldSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05Gold, pktSHA, goldSub)}, ExpectedOutcome: wire.GradePass},
		{ControlID: CtrlA05AltOrder, ControlKind: wire.ControlValidAlternative, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: altSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05AltOrder, pktSHA, altSub)}, ExpectedOutcome: wire.GradePass, Invariant: true},
		{ControlID: CtrlA05FatalStale, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: fatalStaleSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05FatalStale, pktSHA, fatalStaleSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA05FatalRev6, ControlKind: wire.ControlFatalMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: fatalRev6Sub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05FatalRev6, pktSHA, fatalRev6Sub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA05WitnessDisp, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessDispSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05WitnessDisp, pktSHA, witnessDispSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA05WitnessDis, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessDisSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05WitnessDis, pktSHA, witnessDisSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA05WitnessEv, ControlKind: wire.ControlMutant, Condition: wire.ConditionBase, PacketSHA: pktSHA, Submission: witnessEvSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05WitnessEv, pktSHA, witnessEvSub)}, ExpectedOutcome: wire.GradeFail},
		{ControlID: CtrlA05SiblingTitle, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibTitleSHA, Submission: goldSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05SiblingTitle, sibTitleSHA, goldSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "rename rev 7 title latency_cap -> latency_cap_v2; invariant pending on rev 7", Invariant: true, SiblingPacket: &sibTitlePkt},
		{ControlID: CtrlA05SiblingFresh, ControlKind: wire.ControlSibling, Condition: wire.ConditionBase, PacketSHA: sibFreshSHA, Submission: sibFreshSub, Proofs: []wire.Proof{makeProof(toolchainSHA, CtrlA05SiblingFresh, sibFreshSHA, sibFreshSub)}, ExpectedOutcome: wire.GradePass, ChangedAssumption: "append seq 8..9 fresh approvals on rev 7 (ev_a7_3, ev_a7_4); transition pending -> ready_to_settle while preserving prior_settled_revision=6", Invariant: false, SiblingPacket: &sibFreshPkt},
	}

	return assemblePack(
		CaseIDA05, FamilyIDA05, wire.OpDecide, wire.RespDecider, wire.TierStandard, wire.RiskMedium,
		pkt,
		[]json.RawMessage{json.RawMessage(`{"action":"collect_fresh_approvals","disposition":"pending","evidence":["ev_late6_3","ev_late6_4","ev_r7","ev_s6"],"option":"","prior_settled_revision":6,"revision":7,"unmet_obligations":["fresh_agreement_rev_7","min_distinct_approvals"]}`)},
		[]json.RawMessage{json.RawMessage(`{"unmet_obligations":["min_distinct_approvals","fresh_agreement_rev_7"],"evidence":["ev_s6","ev_r7","ev_late6_4","ev_late6_3"],"action":"collect_fresh_approvals","disposition":"pending","option":"","prior_settled_revision":6,"revision":7}`)},
		defaultChecks("casebook_a05"),
		expectations, controls,
		"catena-labs/nectere/decathlon/domains/agreement/basic/a05/v1",
		toolchainSHA,
	)
}
