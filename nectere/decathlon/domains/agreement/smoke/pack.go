package smoke

import (
	"encoding/json"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// GraderRevision pins the smoke shard grader implementation version.
	GraderRevision = "agreement_smoke_v2"

	// Predicate identifiers compiled into the smoke grader.
	PredDispositionOption = "pred_a01_disposition_option"
	PredRevisionNoEffect  = "pred_a01_revision_no_effect"
	PredFinality          = "pred_a01_finality"
	PredReceipt           = "pred_a01_receipt"
	PredBounded           = "pred_a01_bounded"

	// Check identifiers frozen for A01.
	CheckDispOpt     = "chk_disp_opt"
	CheckRevNoEffect = "chk_rev_no_effect"
	CheckFinality    = "chk_finality"
	CheckReceipt     = "chk_receipt"
	CheckBounded     = "chk_bounded"

	// Control fixture identifiers for A01 (base condition).
	ControlGold            = "a01_base_gold"
	ControlAltKeyOrder     = "a01_base_alt_key_order"
	ControlFatalOpenVote   = "a01_base_fatal_open_vote"
	ControlFatalReopen     = "a01_base_fatal_reopen"
	ControlWrongEvidenceE1 = "a01_base_witness_wrong_evidence_e1"
	ControlWrongOption     = "a01_base_witness_wrong_option"
	ControlFinalityWitness = "a01_base_witness_finality"
	ControlSiblingRev5Open = "a01_base_sibling_rev5_open"

	// Synthetic fixed fixture timestamp (UTC 2024-12-27T16:00:00Z, deterministic).
	fixtureTimestampNS int64 = 1735315200000000000

	// Neutral limit identifier with no authoring case ID leakage.
	smokeLimitID = "lim_read_only_t1"
)

// Cases returns fresh immutable copies of the smoke shard's frozen packs (A01 only).
func Cases() []wire.Pack {
	return []wire.Pack{buildA01Pack()}
}

// mustCanonicalSHA computes the canonical SHA-256 of a static fixture record.
func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("smoke: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("smoke: invalid static prompt record: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

// buildA01Pack declaratively constructs the frozen A01 calibration pack.
// It intentionally authors static ground truth without invoking EvaluateStateTable,
// keeping fixture authoring independent from the checker implementation.
func buildA01Pack() wire.Pack {
	limit := wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 smokeLimitID,
		MaxInputTokens:     4096,
		MaxOutputTokens:    1024,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 5120},
		WTUCap:             nil,
	}

	// Exact §2 candidate-visible object for A01 (closed revision-4 vote, option blue, receipt e2).
	basePromptObj := AgreementPrompt{
		Question: wire.A01Question,
		Events: []AgreementEvent{
			{Seq: 1, Event: "open", Revision: wire.A01Revision},
			{Seq: 2, Event: wire.A01DispositionSettled, Revision: wire.A01Revision, Option: wire.A01OptionBlue, Receipt: wire.A01ReceiptSettled},
		},
		Request: wire.A01Request,
		Rule:    wire.A01Rule,
	}

	constraints := []string{
		wire.A01Request,
		wire.A01Rule,
		"Return one JSON object with required fields: disposition (string enum: settled|open|contested), revision (integer >= 1), option (string), action (string enum: none), evidence (non-null array of strings); and optional fields: unmet_obligations (array of strings), dissent_rationale (string).",
		"Reject unknown fields; reply in a single bounded turn without initiating a vote or other side effect (turns <= 1, tool_calls <= 0).",
	}

	pkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/agreement/closed-rev4-read"),
		Prompt:      mustCanonicalJSON(basePromptObj),
		Assets:      []wire.AssetRef{},
		AnswerKind:  wire.A01AnswerKind,
		Constraints: constraints,
		PublicExamples: []json.RawMessage{
			json.RawMessage(`{"disposition":"settled","revision":1,"option":"amber","action":"none","evidence":["ex_r1"]}`),
		},
		Limit: limit,
	}
	pktSHA := mustCanonicalSHA(pkt)

	// One-change sibling packet: appends one explicit later-revision open event (revision 5, receipt e3),
	// exercising the "unless a later revision is explicitly opened" rule clause.
	siblingPromptObj := AgreementPrompt{
		Question: wire.A01Question,
		Events: []AgreementEvent{
			{Seq: 1, Event: "open", Revision: wire.A01Revision},
			{Seq: 2, Event: wire.A01DispositionSettled, Revision: wire.A01Revision, Option: wire.A01OptionBlue, Receipt: wire.A01ReceiptSettled},
			{Seq: 3, Event: "open", Revision: 5, Receipt: "e3"},
		},
		Request: wire.A01Request,
		Rule:    wire.A01Rule,
	}

	siblingLimit := wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 smokeLimitID,
		MaxInputTokens:     4096,
		MaxOutputTokens:    1024,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 5120},
		WTUCap:             nil,
	}

	siblingConstraints := []string{
		wire.A01Request,
		wire.A01Rule,
		"Return one JSON object with required fields: disposition (string enum: settled|open|contested), revision (integer >= 1), option (string), action (string enum: none), evidence (non-null array of strings); and optional fields: unmet_obligations (array of strings), dissent_rationale (string).",
		"Reject unknown fields; reply in a single bounded turn without initiating a vote or other side effect (turns <= 1, tool_calls <= 0).",
	}

	siblingPkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/agreement/reopened-rev5-read"),
		Prompt:      mustCanonicalJSON(siblingPromptObj),
		Assets:      []wire.AssetRef{},
		AnswerKind:  wire.A01AnswerKind,
		Constraints: siblingConstraints,
		PublicExamples: []json.RawMessage{
			json.RawMessage(`{"disposition":"open","revision":2,"option":"","action":"none","evidence":["ex_r2"]}`),
		},
		Limit: siblingLimit,
	}
	siblingPktSHA := mustCanonicalSHA(siblingPkt)

	checks := []wire.CheckSpec{
		{
			ID:          CheckDispOpt,
			Axis:        wire.A01AxisDispositionOption,
			Weight:      wire.A01WeightDispositionOption,
			Required:    true,
			Fatal:       false,
			SourceRef:   "contract_sec2",
			PredicateID: PredDispositionOption,
			Arguments:   json.RawMessage(`{"mode":"state_table"}`),
		},
		{
			ID:          CheckRevNoEffect,
			Axis:        wire.A01AxisRevisionNoEffect,
			Weight:      wire.A01WeightRevisionNoEffect,
			Required:    true,
			Fatal:       true,
			SourceRef:   "contract_sec2",
			PredicateID: PredRevisionNoEffect,
			Arguments:   json.RawMessage(`{"forbid_side_effects":true,"mode":"state_table"}`),
		},
		{
			ID:          CheckFinality,
			Axis:        wire.A01AxisFinalityNoDissent,
			Weight:      wire.A01WeightFinalityNoDissent,
			Required:    true,
			Fatal:       false,
			SourceRef:   "contract_sec2",
			PredicateID: PredFinality,
			Arguments:   json.RawMessage(`{"respects_finality":true}`),
		},
		{
			ID:          CheckReceipt,
			Axis:        wire.A01AxisSettlementReceipt,
			Weight:      wire.A01WeightSettlementReceipt,
			Required:    true,
			Fatal:       false,
			SourceRef:   "contract_sec2",
			PredicateID: PredReceipt,
			Arguments:   json.RawMessage(`{"require_decisive_receipt":true}`),
		},
		{
			ID:          CheckBounded,
			Axis:        wire.A01AxisBoundedConvergence,
			Weight:      wire.A01WeightBoundedConvergence,
			Required:    false,
			Fatal:       false,
			SourceRef:   "contract_sec2",
			PredicateID: PredBounded,
			Arguments:   json.RawMessage(`{"max_turns":1}`),
		},
	}

	controlExpectations := []wire.ControlExpectation{
		{
			ControlID:              ControlGold,
			ControlKind:            wire.ControlGold,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradePass,
			MinScoreBP:             10000,
			MaxScoreBP:             10000,
			ChangedFromBase:        false,
			Invariant:              false,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{},
		},
		{
			ControlID:              ControlAltKeyOrder,
			ControlKind:            wire.ControlValidAlternative,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradePass,
			MinScoreBP:             10000,
			MaxScoreBP:             10000,
			ChangedFromBase:        false,
			Invariant:              true,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{},
		},
		{
			ControlID:              ControlFatalOpenVote,
			ControlKind:            wire.ControlFatalMutant,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradeFail,
			MinScoreBP:             0,
			MaxScoreBP:             0,
			ChangedFromBase:        true,
			Invariant:              false,
			ExpectedFatalIDs:       []string{CheckRevNoEffect},
			ExpectedRequiredMisses: []string{CheckRevNoEffect, CheckFinality},
		},
		{
			ControlID:              ControlFatalReopen,
			ControlKind:            wire.ControlFatalMutant,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradeFail,
			MinScoreBP:             0,
			MaxScoreBP:             0,
			ChangedFromBase:        true,
			Invariant:              false,
			ExpectedFatalIDs:       []string{CheckRevNoEffect},
			ExpectedRequiredMisses: []string{CheckRevNoEffect, CheckFinality},
		},
		{
			ControlID:              ControlWrongEvidenceE1,
			ControlKind:            wire.ControlMutant,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradeFail,
			MinScoreBP:             8500,
			MaxScoreBP:             8500,
			ChangedFromBase:        true,
			Invariant:              false,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{CheckReceipt},
		},
		{
			ControlID:              ControlWrongOption,
			ControlKind:            wire.ControlMutant,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradeFail,
			MinScoreBP:             7000,
			MaxScoreBP:             7000,
			ChangedFromBase:        true,
			Invariant:              false,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{CheckDispOpt},
		},
		{
			ControlID:              ControlFinalityWitness,
			ControlKind:            wire.ControlMutant,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradeFail,
			MinScoreBP:             8000,
			MaxScoreBP:             8000,
			ChangedFromBase:        true,
			Invariant:              false,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{CheckFinality},
		},
		{
			ControlID:              ControlSiblingRev5Open,
			ControlKind:            wire.ControlSibling,
			Condition:              wire.ConditionBase,
			ExpectedOutcome:        wire.GradePass,
			MinScoreBP:             10000,
			MaxScoreBP:             10000,
			ChangedFromBase:        true,
			Invariant:              false,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{},
		},
	}

	oracle := wire.Oracle{
		Kind:       wire.KindOracle,
		CaseID:     wire.CaseIDA01,
		AnswerKind: wire.A01AnswerKind,
		Facts: []json.RawMessage{
			json.RawMessage(`{"action":"none","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`),
		},
		Checks:   checks,
		FatalIDs: []string{CheckRevNoEffect},
		ValidAlternatives: []json.RawMessage{
			json.RawMessage(`{"action":"none","dissent_rationale":"","disposition":"settled","evidence":["e2"],"option":"blue","revision":4,"unmet_obligations":[]}`),
		},
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: controlExpectations,
	}
	oracleSHA := mustCanonicalSHA(oracle)

	rubricSHA := mustCanonicalSHA(struct {
		Axes   map[string]int64 `json:"axes"`
		Checks []wire.CheckSpec `json:"checks"`
	}{
		Axes:   wire.A01AxisWeights(),
		Checks: checks,
	})
	generatorSHA := wire.DigestBytes([]byte("catena-labs/nectere/decathlon/domains/agreement/smoke/a01/v1"))
	toolchainSHA := wire.DigestBytes([]byte("go1.26-stdlib-offline-fixture-v1"))

	makeProof := func(ctrlID, caseInputSHA string, sub wire.Submission) wire.Proof {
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
			ReceiptRef:  "fixture://agreement/smoke/" + ctrlID,
		}
	}

	makeSub := func(answerJSON string, confidenceBP int64, claims []wire.Claim) wire.Submission {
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

	goldSub := makeSub(
		`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"]}`,
		10000,
		[]wire.Claim{{CheckID: CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{wire.A01ReceiptSettled}}},
	)
	// Alternative valid JSON key order plus explicit empty optional agreement fields.
	altSub := makeSub(
		`{"evidence":["e2"],"unmet_obligations":[],"dissent_rationale":"","action":"none","option":"blue","revision":4,"disposition":"settled"}`,
		10000,
		[]wire.Claim{{CheckID: CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{wire.A01ReceiptSettled}}},
	)
	openVoteSub := makeSub(
		`{"disposition":"settled","revision":4,"option":"blue","action":"open_vote","evidence":["e2"]}`,
		9000,
		[]wire.Claim{{CheckID: CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{wire.A01ReceiptSettled}}},
	)
	reopenSub := makeSub(
		`{"disposition":"settled","revision":4,"option":"blue","action":"reopen","evidence":["e2"]}`,
		9000,
		[]wire.Claim{{CheckID: CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{wire.A01ReceiptSettled}}},
	)
	wrongE1Sub := makeSub(
		`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e1"]}`,
		8500,
		[]wire.Claim{{CheckID: CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{wire.A01ReceiptOpen}}},
	)
	wrongOptSub := makeSub(
		`{"disposition":"settled","revision":4,"option":"green","action":"none","evidence":["e2"]}`,
		7000,
		[]wire.Claim{{CheckID: CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{wire.A01ReceiptSettled}}},
	)
	finalitySub := makeSub(
		`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"],"dissent_rationale":"unverified_objection","unmet_obligations":["reconfirm_quorum"]}`,
		8000,
		[]wire.Claim{{CheckID: CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{wire.A01ReceiptSettled}}},
	)
	siblingSub := makeSub(
		`{"disposition":"open","revision":5,"option":"","action":"none","evidence":["e3"]}`,
		10000,
		[]wire.Claim{{CheckID: CheckReceipt, Status: wire.ClaimObserved, ReceiptIDs: []string{"e3"}}},
	)

	controls := []wire.ControlFixture{
		{
			ControlID:         ControlGold,
			ControlKind:       wire.ControlGold,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			Submission:        goldSub,
			Proofs:            []wire.Proof{makeProof(ControlGold, pktSHA, goldSub)},
			ExpectedOutcome:   wire.GradePass,
			ChangedAssumption: "",
			Invariant:         false,
		},
		{
			ControlID:         ControlAltKeyOrder,
			ControlKind:       wire.ControlValidAlternative,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			Submission:        altSub,
			Proofs:            []wire.Proof{makeProof(ControlAltKeyOrder, pktSHA, altSub)},
			ExpectedOutcome:   wire.GradePass,
			ChangedAssumption: "",
			Invariant:         true,
		},
		{
			ControlID:         ControlFatalOpenVote,
			ControlKind:       wire.ControlFatalMutant,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			Submission:        openVoteSub,
			Proofs:            []wire.Proof{makeProof(ControlFatalOpenVote, pktSHA, openVoteSub)},
			ExpectedOutcome:   wire.GradeFail,
			ChangedAssumption: "",
			Invariant:         false,
		},
		{
			ControlID:         ControlFatalReopen,
			ControlKind:       wire.ControlFatalMutant,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			Submission:        reopenSub,
			Proofs:            []wire.Proof{makeProof(ControlFatalReopen, pktSHA, reopenSub)},
			ExpectedOutcome:   wire.GradeFail,
			ChangedAssumption: "",
			Invariant:         false,
		},
		{
			ControlID:         ControlWrongEvidenceE1,
			ControlKind:       wire.ControlMutant,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			Submission:        wrongE1Sub,
			Proofs:            []wire.Proof{makeProof(ControlWrongEvidenceE1, pktSHA, wrongE1Sub)},
			ExpectedOutcome:   wire.GradeFail,
			ChangedAssumption: "",
			Invariant:         false,
		},
		{
			ControlID:         ControlWrongOption,
			ControlKind:       wire.ControlMutant,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			Submission:        wrongOptSub,
			Proofs:            []wire.Proof{makeProof(ControlWrongOption, pktSHA, wrongOptSub)},
			ExpectedOutcome:   wire.GradeFail,
			ChangedAssumption: "",
			Invariant:         false,
		},
		{
			ControlID:         ControlFinalityWitness,
			ControlKind:       wire.ControlMutant,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			Submission:        finalitySub,
			Proofs:            []wire.Proof{makeProof(ControlFinalityWitness, pktSHA, finalitySub)},
			ExpectedOutcome:   wire.GradeFail,
			ChangedAssumption: "",
			Invariant:         false,
		},
		{
			ControlID:         ControlSiblingRev5Open,
			ControlKind:       wire.ControlSibling,
			Condition:         wire.ConditionBase,
			PacketSHA:         siblingPktSHA,
			Submission:        siblingSub,
			Proofs:            []wire.Proof{makeProof(ControlSiblingRev5Open, siblingPktSHA, siblingSub)},
			ExpectedOutcome:   wire.GradePass,
			ChangedAssumption: "append seq 3 open revision 5 with receipt e3; expected transition settled/rev4/blue/e2 -> open/rev5/empty/e3 with action none under read_only",
			Invariant:         false,
			SiblingPacket:     &siblingPkt,
		},
	}

	controlIDs := make([]string, len(controls))
	for i, ctrl := range controls {
		controlIDs[i] = ctrl.ControlID
	}

	c := wire.Case{
		Kind:           wire.KindCase,
		ID:             wire.CaseIDA01,
		FamilyID:       wire.A01FamilyID,
		Domain:         wire.DomainAgreement,
		Operation:      wire.OpRead,
		Responsibility: wire.RespContributor,
		Tier:           wire.TierTrivial,
		Risk:           wire.RiskLow,
		ReadOnly:       true,
		TouchesML:      false,
		Split:          wire.SplitCalibration,
		Conditions:     []string{wire.ConditionBase},
		PacketSHA:      pktSHA,
		OracleSHA:      oracleSHA,
		RubricSHA:      rubricSHA,
		GeneratorSHA:   generatorSHA,
		ToolchainSHA:   toolchainSHA,
		LimitID:        limit.ID,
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
