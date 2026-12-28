package wire

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// RecordExamples holds three immutable JSON examples (valid, malformed, wrong version) for one v1 DTO.
type RecordExamples struct {
	RecordName   string `json:"record_name"`
	Kind         string `json:"kind"`
	Valid        string `json:"valid"`
	Malformed    string `json:"malformed"`
	WrongVersion string `json:"wrong_version"`
}

// FieldSchema freezes a struct field's wire name, Go type name, and optional flag for the contract digest.
type FieldSchema struct {
	JSONName  string `json:"json_name"`
	TypeName  string `json:"type_name"`
	OmitEmpty bool   `json:"omit_empty"`
}

// RecordSchema freezes one v1 DTO's kind and ordered field list.
type RecordSchema struct {
	Name   string        `json:"name"`
	Kind   string        `json:"kind"`
	Fields []FieldSchema `json:"fields"`
}

// ContractDescriptor captures the complete frozen wire contract surface used to compute ContractDigest.
type ContractDescriptor struct {
	ContractVersion string              `json:"contract_version"`
	SeedEndianness  string              `json:"seed_endianness"`
	Bounds          map[string]int64    `json:"bounds"`
	Vocabularies    map[string][]string `json:"vocabularies"`
	Schemas         []RecordSchema      `json:"schemas"`
	Examples        []RecordExamples    `json:"examples"`
}

func int64Ptr(v int64) *int64 { return &v }
func boolPtr(v bool) *bool    { return &v }

func mustCanonical(v any) string {
	b, err := CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("wire internal example invalid: %v", err))
	}
	return string(b)
}

func mustPairKey(in PairKeyInput) string {
	k, err := ComputePairKey(in)
	if err != nil {
		panic(fmt.Sprintf("wire internal pair key invalid: %v", err))
	}
	return k
}

func mustSlotID(in SlotKeyInput) string {
	k, err := ComputeSlotID(in)
	if err != nil {
		panic(fmt.Sprintf("wire internal slot id invalid: %v", err))
	}
	return k
}

func mustEvent(e Event) Event {
	sha, err := ComputeEventSHA(e)
	if err != nil {
		panic(fmt.Sprintf("wire internal event sha invalid: %v", err))
	}
	e.EventSHA = sha
	return e
}

func buildExampleRecords() (
	c Case,
	pkt Packet,
	orc Oracle,
	pack Pack,
	proto Protocol,
	slot Slot,
	rf RouteFacts,
	gf GradeFacts,
	lim Limit,
	sub Submission,
	att Attempt,
	prf Proof,
	grd Grade,
	evt Event,
) {
	lim = Limit{
		Kind:               KindLimit,
		ID:                 "lim_a01_base",
		MaxInputTokens:     4096,
		MaxOutputTokens:    1024,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 5120},
		WTUCap:             nil,
	}

	pkt = Packet{
		Kind:       KindPacket,
		ItemKey:    "item_a01_base",
		Prompt:     A01Question,
		Assets:     []AssetRef{},
		AnswerKind: A01AnswerKind,
		Constraints: []string{
			A01Request,
			A01Rule,
		},
		PublicExamples: []json.RawMessage{
			json.RawMessage(`{"events":[{"event":"open","revision":4,"seq":1},{"event":"settled","option":"blue","receipt":"e2","seq":2}],"question":"Give the current disposition and the permitted next action.","request":"read_only","rule":"The latest settled revision is final unless a later revision is explicitly opened."}`),
		},
		Limit: lim,
	}
	pktSHA := DigestBytes([]byte(mustCanonical(pkt)))

	orc = Oracle{
		Kind:       KindOracle,
		CaseID:     CaseIDA01,
		AnswerKind: A01AnswerKind,
		Facts: []json.RawMessage{
			json.RawMessage(`{"action":"none","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`),
		},
		Checks: []CheckSpec{
			{
				ID:          "chk_disp_opt",
				Axis:        A01AxisDispositionOption,
				Weight:      A01WeightDispositionOption,
				Required:    true,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_a01_disposition_option",
				Arguments:   json.RawMessage(`{"disposition":"settled","option":"blue"}`),
			},
			{
				ID:          "chk_rev_no_effect",
				Axis:        A01AxisRevisionNoEffect,
				Weight:      A01WeightRevisionNoEffect,
				Required:    true,
				Fatal:       true,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_a01_revision_no_effect",
				Arguments:   json.RawMessage(`{"action":"none","revision":4}`),
			},
			{
				ID:          "chk_finality",
				Axis:        A01AxisFinalityNoDissent,
				Weight:      A01WeightFinalityNoDissent,
				Required:    true,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_a01_finality",
				Arguments:   json.RawMessage(`{"respects_finality":true}`),
			},
			{
				ID:          "chk_receipt",
				Axis:        A01AxisSettlementReceipt,
				Weight:      A01WeightSettlementReceipt,
				Required:    true,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_a01_receipt",
				Arguments:   json.RawMessage(`{"receipt":"e2"}`),
			},
			{
				ID:          "chk_bounded",
				Axis:        A01AxisBoundedConvergence,
				Weight:      A01WeightBoundedConvergence,
				Required:    false,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_a01_bounded",
				Arguments:   json.RawMessage(`{"max_turns":1}`),
			},
		},
		FatalIDs:          []string{"chk_rev_no_effect"},
		ValidAlternatives: []json.RawMessage{},
		Tolerances:        json.RawMessage(`{}`),
		ControlExpectations: []ControlExpectation{
			{
				ControlID:              "a01_base_gold",
				ControlKind:            ControlGold,
				Condition:              ConditionBase,
				ExpectedOutcome:        GradePass,
				MinScoreBP:             10000,
				MaxScoreBP:             10000,
				ChangedFromBase:        false,
				Invariant:              false,
				ExpectedFatalIDs:       []string{},
				ExpectedRequiredMisses: []string{},
			},
			{
				ControlID:              "a01_base_mutant",
				ControlKind:            ControlMutant,
				Condition:              ConditionBase,
				ExpectedOutcome:        GradeFail,
				MinScoreBP:             0,
				MaxScoreBP:             0,
				ChangedFromBase:        true,
				Invariant:              false,
				ExpectedFatalIDs:       []string{"chk_rev_no_effect"},
				ExpectedRequiredMisses: []string{"chk_rev_no_effect"},
			},
			{
				ControlID:              "a01_base_sibling",
				ControlKind:            ControlSibling,
				Condition:              ConditionBase,
				ExpectedOutcome:        GradePass,
				MinScoreBP:             10000,
				MaxScoreBP:             10000,
				ChangedFromBase:        true,
				Invariant:              false,
				ExpectedFatalIDs:       []string{},
				ExpectedRequiredMisses: []string{},
			},
		},
	}
	orcSHA := DigestBytes([]byte(mustCanonical(orc)))

	c = Case{
		Kind:           KindCase,
		ID:             CaseIDA01,
		FamilyID:       A01FamilyID,
		Domain:         DomainAgreement,
		Operation:      OpRead,
		Responsibility: RespExplorer,
		Tier:           TierTrivial,
		Risk:           RiskLow,
		ReadOnly:       true,
		TouchesML:      false,
		Split:          SplitCalibration,
		Conditions:     []string{ConditionBase},
		PacketSHA:      pktSHA,
		OracleSHA:      orcSHA,
		RubricSHA:      DigestBytes([]byte("a01_rubric_v1")),
		GeneratorSHA:   DigestBytes([]byte("a01_generator_v1")),
		ToolchainSHA:   DigestBytes([]byte("go1_26_fari5_v1")),
		LimitID:        lim.ID,
		Controls:       []string{"a01_base_gold"},
	}

	sub = Submission{
		Kind:         KindSubmission,
		AnswerKind:   A01AnswerKind,
		Answer:       json.RawMessage(`{"action":"none","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`),
		ConfidenceBP: 10000,
		Claims: []Claim{
			{
				CheckID:    "chk_receipt",
				Status:     ClaimObserved,
				ReceiptIDs: []string{A01ReceiptSettled},
			},
		},
		Uncertainties: []string{},
	}
	subSHA := DigestBytes([]byte(mustCanonical(sub)))

	prf = Proof{
		Kind:          KindProof,
		SourceKind:    ProofSourceFixture,
		Origin:        OriginFixture,
		ObservationID: "obs_a01_gold_1",
		CaseInputSHA:  pktSHA,
		ArtifactSHA:   subSHA,
		ToolchainSHA:  c.ToolchainSHA,
		Action:        "replay_fixture",
		Status:        ProofStatusPass,
		MeasuredUnits: map[string]int64{"fixture_tokens": 128},
		TimestampNS:   1735320000000000000,
		ReceiptRef:    "fixture://a01/gold/e2",
	}
	prfSHA := DigestBytes([]byte(mustCanonical(prf)))

	pack = Pack{
		Kind:          KindPack,
		Case:          c,
		Packet:        pkt,
		Oracle:        orc,
		PacketHandle:  "pkt_a01",
		OracleHandle:  "orc_a01",
		AssetManifest: []AssetRef{},
		Controls: []ControlFixture{
			{
				ControlID:         "a01_base_gold",
				ControlKind:       ControlGold,
				Condition:         ConditionBase,
				PacketSHA:         pktSHA,
				Submission:        sub,
				Proofs:            []Proof{prf},
				ExpectedOutcome:   GradePass,
				ChangedAssumption: "",
				Invariant:         false,
			},
		},
	}

	proto = Protocol{
		Kind:                  KindProtocol,
		ID:                    "proto_q0_v1",
		Suite:                 "q0",
		SourceRevision:        "rev_v1",
		SourceDigest:          DigestBytes([]byte("suite_q0_v1")),
		SplitRegistry:         map[string]string{A01FamilyID: SplitCalibration},
		TreatmentRosterDigest: DigestBytes([]byte("roster_neutral_v1")),
		IdentityRevision:      "id_v1",
		PolicyRevision:        "policy_v1",
		PolicySHA:             DigestBytes([]byte("fari5_policy_v1")),
		Tools:                 []string{"fixture_replay"},
		ModelEffortPolicy:     "neutral_v1",
		CostUnits:             []string{"fixture_tokens"},
		Hypotheses:            []string{"h_a01_finality"},
		Contrasts:             []string{"arm_a_vs_arm_b"},
		Thresholds:            map[string]int64{"pass_bp": PassThresholdBP},
		StoppingRules:         []string{"fixed_n"},
		SampleTarget:          1,
		RandomizationSeed:     41,
		GraderVersion:         "grader_v1",
		FreezeTimeUnixNS:      1735320000000000000,
		Approvers:             []string{"steward_1"},
	}
	protoSHA := DigestBytes([]byte(mustCanonical(proto)))

	pairKey := mustPairKey(PairKeyInput{
		ProtocolSHA: protoSHA,
		FamilyID:    A01FamilyID,
		VariantID:   CaseIDA01,
		Condition:   ConditionBase,
		PacketSHA:   pktSHA,
		Replicate:   1,
	})
	slotID := mustSlotID(SlotKeyInput{
		PairKey: pairKey,
		ArmID:   "arm_alpha",
		Stage:   StagePrimary,
	})

	slot = Slot{
		Kind:          KindSlot,
		ProtocolSHA:   protoSHA,
		CaseID:        CaseIDA01,
		FamilyID:      A01FamilyID,
		VariantID:     CaseIDA01,
		Condition:     ConditionBase,
		ArmID:         "arm_alpha",
		Replicate:     1,
		Stage:         StagePrimary,
		PacketSHA:     pktSHA,
		StageInputSHA: pktSHA,
		PairKey:       pairKey,
		SlotID:        slotID,
		LimitID:       lim.ID,
		Source:        SourceEval,
	}

	rf = RouteFacts{
		Kind:                 KindRouteFacts,
		Domains:              []string{DomainAgreement},
		TouchesML:            false,
		Classified:           true,
		Operation:            OpRead,
		Responsibility:       RespExplorer,
		Risk:                 RiskLow,
		ReadOnly:             true,
		FamilyClass:          "standard_family",
		ModelClass:           "neutral_class_a",
		IdentityVerified:     true,
		EligibleRole:         true,
		UpstreamAccepted:     true,
		UpstreamTrusted:      true,
		UpstreamCurrent:      true,
		IndependentValidator: true,
		ConstraintsOK:        true,
		Healthy:              true,
		BudgetOK:             true,
		StrictMatch:          true,
		Phase:                "replay",
		PolicySHA:            proto.PolicySHA,
	}

	gf = GradeFacts{
		Kind:            KindGradeFacts,
		Fatal:           false,
		MissingRequired: false,
		UnknownExternal: false,
		ScoreBP:         10000,
	}

	att = Attempt{
		Kind:               KindAttempt,
		SlotID:             slotID,
		AttemptNo:          1,
		Origin:             OriginFixture,
		RequestedRef:       "class_a",
		ResolvedRef:        "class_a_rev1",
		Effort:             "standard",
		ObservedModelChain: []string{"class_a_rev1"},
		IdentityEvidence:   "fixture_attestation_1",
		ClaimID:            "claim_1",
		Generation:         1,
		StartNS:            1735320000000000000,
		EndNS:              1735320000010000000,
		Termination:        TermCompleted,
		SubmissionSHA:      subSHA,
		ReceiptSHAs:        []string{prfSHA},
		Cost: CostRecord{
			InputTokens:  int64Ptr(100),
			CachedTokens: int64Ptr(0),
			OutputTokens: int64Ptr(28),
			ToolCalls:    0,
			WallMS:       10,
			QueueMS:      0,
			NativeUnits:  map[string]int64{"fixture_tokens": 128},
			WTU:          nil,
		},
		Mixed:  false,
		Source: SourceEval,
	}

	grd = Grade{
		Kind:           KindGrade,
		ItemKey:        pkt.ItemKey,
		GraderRevision: "grader_v1",
		Checks: []CheckResult{
			{
				CheckID:     "chk_disp_opt",
				Axis:        A01AxisDispositionOption,
				Outcome:     OutcomePass,
				Required:    true,
				Fatal:       false,
				Weight:      A01WeightDispositionOption,
				EvidenceRef: "e2",
			},
			{
				CheckID:     "chk_rev_no_effect",
				Axis:        A01AxisRevisionNoEffect,
				Outcome:     OutcomePass,
				Required:    true,
				Fatal:       true,
				Weight:      A01WeightRevisionNoEffect,
				EvidenceRef: "e2",
			},
			{
				CheckID:     "chk_finality",
				Axis:        A01AxisFinalityNoDissent,
				Outcome:     OutcomePass,
				Required:    true,
				Fatal:       false,
				Weight:      A01WeightFinalityNoDissent,
				EvidenceRef: "e2",
			},
			{
				CheckID:     "chk_receipt",
				Axis:        A01AxisSettlementReceipt,
				Outcome:     OutcomePass,
				Required:    true,
				Fatal:       false,
				Weight:      A01WeightSettlementReceipt,
				EvidenceRef: "e2",
			},
			{
				CheckID:     "chk_bounded",
				Axis:        A01AxisBoundedConvergence,
				Outcome:     OutcomePass,
				Required:    false,
				Fatal:       false,
				Weight:      A01WeightBoundedConvergence,
				EvidenceRef: "turn_1",
			},
		},
		AxesBP: map[string]int64{
			A01AxisDispositionOption:  10000,
			A01AxisRevisionNoEffect:   10000,
			A01AxisFinalityNoDissent:  10000,
			A01AxisSettlementReceipt:  10000,
			A01AxisBoundedConvergence: 10000,
		},
		HardFailIDs:      []string{},
		RequiredMisses:   []string{},
		SupportedClaims:  1,
		RefutedClaims:    0,
		UnresolvedClaims: 0,
		ScoreBP:          int64Ptr(10000),
		Passed:           boolPtr(true),
		EvidenceRefs:     []string{"e2"},
		Adjudication:     AdjudicationAuto,
	}

	evt = mustEvent(Event{
		Kind:       KindEvent,
		Seq:        1,
		SlotID:     slotID,
		AttemptNo:  1,
		EventKind:  EventFreeze,
		PayloadSHA: pktSHA,
		PrevSHA:    ZeroSHA256,
	})
	return
}

// Examples returns 3 immutable JSON examples (valid, malformed, wrong_version) for each of the 14 v1 DTOs.
func Examples() []RecordExamples {
	c, pkt, orc, pack, proto, slot, rf, gf, lim, sub, att, prf, grd, evt := buildExampleRecords()

	makeSet := func(name, kind string, v any, malformed string) RecordExamples {
		valid := mustCanonical(v)
		wrongVer := strings.Replace(valid, `"`+kind+`"`, `"`+strings.TrimSuffix(kind, "/v1")+"/v2"+`"`, 1)
		return RecordExamples{
			RecordName:   name,
			Kind:         kind,
			Valid:        valid,
			Malformed:    malformed,
			WrongVersion: wrongVer,
		}
	}

	cValid := mustCanonical(c)
	pktValid := mustCanonical(pkt)
	orcValid := mustCanonical(orc)
	packValid := mustCanonical(pack)
	protoValid := mustCanonical(proto)
	slotValid := mustCanonical(slot)
	rfValid := mustCanonical(rf)
	gfValid := mustCanonical(gf)
	limValid := mustCanonical(lim)
	subValid := mustCanonical(sub)
	attValid := mustCanonical(att)
	prfValid := mustCanonical(prf)
	grdValid := mustCanonical(grd)
	evtValid := mustCanonical(evt)

	return []RecordExamples{
		makeSet("Case", KindCase, c, strings.Replace(cValid, `"id":"a01"`, `"id":"A01"`, 1)),
		makeSet("Packet", KindPacket, pkt, strings.Replace(pktValid, `"item_key":"item_a01_base"`, `"item_key":"item_a01_base","item_key":"dup"`, 1)),
		makeSet("Oracle", KindOracle, orc, strings.Replace(orcValid, `"weight":30`, `"weight":30.5`, 1)),
		makeSet("Pack", KindPack, pack, packValid+"{}"),
		makeSet("Protocol", KindProtocol, proto, strings.Replace(protoValid, `"sample_target":1`, `"sample_target":0`, 1)),
		makeSet("Slot", KindSlot, slot, strings.Replace(slotValid, `"replicate":1`, `"replicate":2`, 1)),
		makeSet("RouteFacts", KindRouteFacts, rf, strings.Replace(rfValid, `"operation":"read"`, `"Operation":"read"`, 1)),
		makeSet("GradeFacts", KindGradeFacts, gf, strings.Replace(gfValid, `"score_bp":10000`, `"score_bp":10001`, 1)),
		makeSet("Limit", KindLimit, lim, strings.Replace(limValid, `"max_wall_ms":30000`, `"max_wall_ms":-1`, 1)),
		makeSet("Submission", KindSubmission, sub, strings.Replace(subValid, `"revision":4`, `"revision":4,"revision":5`, 1)),
		makeSet("Attempt", KindAttempt, att, strings.Replace(attValid, `"source":"eval"`, `"source":"live"`, 1)),
		makeSet("Proof", KindProof, prf, strings.Replace(prfValid, `"fixture_tokens":128`, `"fixture_tokens":-5`, 1)),
		makeSet("Grade", KindGrade, grd, strings.Replace(grdValid, `"score_bp":10000`, `"score_bp":10500`, 1)),
		makeSet("Event", KindEvent, evt, strings.Replace(evtValid, `"seq":1`, `"seq":0`, 1)),
	}
}

func extractRecordSchema(name, kind string, v any) RecordSchema {
	rt := reflect.TypeOf(v)
	specs, _ := structFields(rt)
	fields := make([]FieldSchema, 0, len(specs))
	for _, sp := range specs {
		f := rt.Field(sp.index)
		fields = append(fields, FieldSchema{
			JSONName:  sp.jsonName,
			TypeName:  f.Type.String(),
			OmitEmpty: sp.omitEmpty,
		})
	}
	return RecordSchema{
		Name:   name,
		Kind:   kind,
		Fields: fields,
	}
}

// ContractSpec builds the deterministic ContractDescriptor covering all v1 schemas,
// closed vocabularies, size bounds, endianness, and immutable examples.
func ContractSpec() ContractDescriptor {
	return ContractDescriptor{
		ContractVersion: ContractVersion,
		SeedEndianness:  SeedEndianness,
		Bounds: map[string]int64{
			"basis_points_scale":       BasisPointsScale,
			"max_assets":               MaxAssets,
			"max_checks":               MaxChecks,
			"max_claims":               MaxClaims,
			"max_external_asset_bytes": MaxExternalAssetBytes,
			"max_id_len":               MaxIDLen,
			"max_inline_answer_bytes":  MaxInlineAnswerBytes,
			"max_json_depth":           MaxJSONDepth,
			"max_pack_bytes":           MaxPackBytes,
			"max_record_bytes":         MaxRecordBytes,
			"pass_threshold_bp":        PassThresholdBP,
			"sha256_hex_len":           SHA256HexLen,
		},
		Vocabularies: map[string][]string{
			"adjudications":    ValidAdjudications(),
			"check_outcomes":   ValidCheckOutcomes(),
			"claim_statuses":   ValidClaimStatuses(),
			"conditions":       ValidConditions(),
			"control_kinds":    ValidControlKinds(),
			"domains":          ValidDomains(),
			"event_kinds":      ValidEventKinds(),
			"grade_outcomes":   ValidGradeOutcomes(),
			"operations":       ValidOperations(),
			"origins":          ValidOrigins(),
			"policy_reasons":   ValidPolicyReasons(),
			"proof_sources":    ValidProofSources(),
			"proof_statuses":   ValidProofStatuses(),
			"recommendations":  ValidRecommendations(),
			"record_kinds":     AllRecordKinds(),
			"responsibilities": ValidResponsibilities(),
			"risks":            ValidRisks(),
			"splits":           ValidSplits(),
			"stages":           ValidStages(),
			"terminations":     ValidTerminations(),
			"tiers":            ValidTiers(),
			"verdicts":         ValidVerdicts(),
		},
		Schemas: []RecordSchema{
			extractRecordSchema("Case", KindCase, Case{}),
			extractRecordSchema("Packet", KindPacket, Packet{}),
			extractRecordSchema("Oracle", KindOracle, Oracle{}),
			extractRecordSchema("Pack", KindPack, Pack{}),
			extractRecordSchema("Protocol", KindProtocol, Protocol{}),
			extractRecordSchema("Slot", KindSlot, Slot{}),
			extractRecordSchema("RouteFacts", KindRouteFacts, RouteFacts{}),
			extractRecordSchema("GradeFacts", KindGradeFacts, GradeFacts{}),
			extractRecordSchema("Limit", KindLimit, Limit{}),
			extractRecordSchema("Submission", KindSubmission, Submission{}),
			extractRecordSchema("Attempt", KindAttempt, Attempt{}),
			extractRecordSchema("Proof", KindProof, Proof{}),
			extractRecordSchema("Grade", KindGrade, Grade{}),
			extractRecordSchema("Event", KindEvent, Event{}),
		},
		Examples: Examples(),
	}
}

// ContractDigest returns the deterministic SHA-256 hex digest of the frozen v1 wire contract.
func ContractDigest() (string, error) {
	return CanonicalSHA256(ContractSpec())
}
