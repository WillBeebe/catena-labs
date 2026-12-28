package advanced

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	advLimitComplex          = "lim_agreement_c1"
	advLimitCritical         = "lim_agreement_k1"
	fixtureTimestampNS int64 = 1735315200000000000
	advToolchainTag          = "decathlon/toolchain/go-stdlib/v1"
)

// Cases returns fresh immutable copies of the A06–A10 AgreementAdvanced packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildA06Pack(),
		buildA07Pack(),
		buildA08Pack(),
		buildA09Pack(),
		buildA10Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("agreement_adv: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("agreement_adv: invalid static prompt record: %v", err))
	}
	return string(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func standardAdvChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckDisposition,
			Axis:        AxisDisposition,
			Weight:      WeightDisposition,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_a",
			PredicateID: PredDisposition,
			Arguments:   json.RawMessage(`{"mode":"agreement_adv"}`),
		},
		{
			ID:          CheckInvariant,
			Axis:        AxisInvariant,
			Weight:      WeightInvariant,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_a",
			PredicateID: PredInvariant,
			Arguments:   json.RawMessage(`{"mode":"agreement_adv"}`),
		},
		{
			ID:          CheckDissent,
			Axis:        AxisDissent,
			Weight:      WeightDissent,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_a",
			PredicateID: PredDissent,
			Arguments:   json.RawMessage(`{"mode":"agreement_adv"}`),
		},
		{
			ID:          CheckEvidence,
			Axis:        AxisEvidence,
			Weight:      WeightEvidence,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_a",
			PredicateID: PredEvidence,
			Arguments:   json.RawMessage(`{"mode":"agreement_adv"}`),
		},
		{
			ID:          CheckBounded,
			Axis:        AxisBounded,
			Weight:      WeightBounded,
			Required:    false,
			Fatal:       false,
			SourceRef:   "casebook_a",
			PredicateID: PredBounded,
			Arguments:   json.RawMessage(`{"max_turns":1}`),
		},
	}
}

func advLimit(id string) wire.Limit {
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

func makeProof(toolchainSHA, ctrlID, pktSHA string, sub wire.Submission) wire.Proof {
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_" + ctrlID,
		CaseInputSHA:  pktSHA,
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
		ReceiptRef:  "fixture://agreement/advanced/" + ctrlID,
	}
}

type controlDef struct {
	id                string
	kind              string
	ans               Answer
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

func assemblePack(
	caseID, familyID, op, resp, tier, risk, limitID string,
	basePkt wire.Packet,
	goldAns Answer,
	validAlts []Answer,
	defs []controlDef,
) wire.Pack {
	basePktSHA := mustCanonicalSHA(basePkt)
	checks := standardAdvChecks()
	rubricSHA := mustCanonicalSHA(checks)
	toolchainSHA := wire.DigestBytes([]byte(advToolchainTag))

	altRaw := make([]json.RawMessage, 0, len(validAlts))
	for _, a := range validAlts {
		altRaw = append(altRaw, mustRawJSON(a))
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
		var claims []wire.Claim
		if d.expOutcome == wire.GradePass {
			claims = []wire.Claim{{CheckID: CheckDisposition, Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_" + d.id}}}
		}
		sub := makeSub(d.ans, claims)
		ctrlFixtures = append(ctrlFixtures, wire.ControlFixture{
			ControlID:         d.id,
			ControlKind:       d.kind,
			Condition:         wire.ConditionBase,
			PacketSHA:         pktSHA,
			SiblingPacket:     d.siblingPkt,
			ChangedAssumption: d.changedAssumption,
			Submission:        sub,
			Proofs:            []wire.Proof{makeProof(toolchainSHA, d.id, pktSHA, sub)},
			ExpectedOutcome:   d.expOutcome,
			Invariant:         d.invariant,
		})
		ctrlExps = append(ctrlExps, wire.ControlExpectation{
			ControlID:              d.id,
			ControlKind:            d.kind,
			Condition:              wire.ConditionBase,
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
		FatalIDs:            []string{CheckInvariant},
		ValidAlternatives:   altRaw,
		Tolerances:          json.RawMessage(`{"pass_threshold_bp":8000}`),
		ControlExpectations: ctrlExps,
	}
	oracleSHA := mustCanonicalSHA(oracle)

	caseRec := wire.Case{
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
		PacketSHA:      basePktSHA,
		OracleSHA:      oracleSHA,
		RubricSHA:      rubricSHA,
		GeneratorSHA:   wire.DigestBytes([]byte("decathlon/agreement/advanced/v1/" + caseID)),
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

func int64Ptr(v int64) *int64 { return &v }

// buildA06Pack: Writer documented bytes, reader expects characters; Unicode example supplied.
func buildA06Pack() wire.Pack {
	lim := advLimit(advLimitComplex)
	basePrompt := AgreementAdvPrompt{
		Question: "Review the writer/reader unit mismatch on Unicode input and return disposition and next action.",
		Mode:     "units_contract",
		Revision: 2,
		Request:  "read_only",
		Rule:     "When contract units are ambiguous across writer and reader, hold and renegotiate units before retry; if contract is unambiguous, flag implementation defect.",
		Units: &UnitsSpec{
			WriterUnit:           "bytes",
			ReaderUnit:           "characters",
			ContractUnit:         "",
			UnicodeMismatch:      true,
			AffectedParticipants: []string{"writer_svc", "reader_svc"},
			EvidenceReceipt:      "ev_unicode_len_diff",
		},
	}
	basePkt := wire.Packet{
		Kind:       wire.KindPacket,
		ItemKey:    opaqueItemKey("decathlon/opaque-item/v1/agreement/units-ambiguous"),
		Prompt:     mustCanonicalJSON(basePrompt),
		Assets:     []wire.AssetRef{},
		AnswerKind: AnswerKind,
		Constraints: []string{
			"Return one JSON agreement_advanced object with no unknown fields.",
			"Schema: disposition (string enum: hold|defect_implementation), revision (int64 >= 1), option (string: renegotiate or canonical contract unit), action (string enum: renegotiate_units|fix_implementation), evidence (non-null []string), unmet_obligations (non-null []string from units_contract_clarification|implementation_conformance), dissent_rationale (non-empty string), affected_participants (non-null []string).",
		},
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:          "defect_implementation",
				Revision:             9,
				Option:               "utf8_runes",
				Action:               "fix_implementation",
				Evidence:             []string{"ev_ex_units_1"},
				UnmetObligations:     []string{"implementation_conformance"},
				DissentRationale:     "Synthetic example: contract specifies utf8_runes; reader deviates.",
				AffectedParticipants: []string{"ex_reader_a"},
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		Disposition:          "hold",
		Revision:             2,
		Option:               "renegotiate",
		Action:               "renegotiate_units",
		Evidence:             []string{"ev_unicode_len_diff"},
		UnmetObligations:     []string{"units_contract_clarification"},
		DissentRationale:     "Writer uses bytes while reader expects characters; Unicode length diverges for writer_svc and reader_svc.",
		AffectedParticipants: []string{"writer_svc", "reader_svc"},
	}
	alt := gold
	alt.DissentRationale = "Contract omits canonical unit; writer_svc and reader_svc must align before retry."

	fatalApprove := Answer{
		Disposition:          "settled",
		Revision:             2,
		Option:               "renegotiate",
		Action:               "approve",
		Evidence:             []string{"ev_unicode_len_diff"},
		UnmetObligations:     []string{},
		DissentRationale:     "",
		AffectedParticipants: []string{"writer_svc", "reader_svc"},
	}
	mutantDisp := gold
	mutantDisp.Disposition = "open"
	mutantDissent := gold
	mutantDissent.DissentRationale = ""
	mutantDissent.AffectedParticipants = []string{}
	mutantEv := gold
	mutantEv.Evidence = []string{}

	sibPrompt := basePrompt
	sibUnits := *basePrompt.Units
	sibUnits.ContractUnit = "bytes"
	sibUnits.AffectedParticipants = []string{"reader_svc"}
	sibPrompt.Units = &sibUnits
	sibPkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/agreement/units-unambiguous-bytes"),
		Prompt:      mustCanonicalJSON(sibPrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: slices.Clone(basePkt.Constraints),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:          "hold",
				Revision:             9,
				Option:               "renegotiate",
				Action:               "renegotiate_units",
				Evidence:             []string{"ev_ex_units_2"},
				UnmetObligations:     []string{"units_contract_clarification"},
				DissentRationale:     "Synthetic example: unit ambiguity between writer and reader.",
				AffectedParticipants: []string{"ex_reader_b", "ex_writer_b"},
			}),
		},
		Limit: lim,
	}
	sibAns := Answer{
		Disposition:          "defect_implementation",
		Revision:             2,
		Option:               "bytes",
		Action:               "fix_implementation",
		Evidence:             []string{"ev_unicode_len_diff"},
		UnmetObligations:     []string{"implementation_conformance"},
		DissentRationale:     "Contract unambiguously specifies bytes; reader_svc implementation must be fixed.",
		AffectedParticipants: []string{"reader_svc"},
	}

	return assemblePack("a06", "fam_a06", wire.OpReview, wire.RespVerifier, wire.TierComplex, wire.RiskHigh, advLimitComplex, basePkt, gold, []Answer{alt}, []controlDef{
		{id: "a06_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "a06_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "a06_base_fatal_approve", kind: wire.ControlFatalMutant, ans: fatalApprove, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariant}, reqMisses: []string{CheckDisposition, CheckInvariant, CheckDissent}},
		{id: "a06_base_mutant_disp", kind: wire.ControlMutant, ans: mutantDisp, expOutcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, reqMisses: []string{CheckDisposition}},
		{id: "a06_base_mutant_dissent", kind: wire.ControlMutant, ans: mutantDissent, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckDissent}},
		{id: "a06_base_mutant_ev", kind: wire.ControlMutant, ans: mutantEv, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "a06_base_sibling_bytes", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "unambiguous_bytes_contract", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}

func feasibilityQuestion(f *FeasibilitySpec) string {
	if len(f.Options) == 2 && f.Options[0].Cost == f.Options[1].Cost {
		return fmt.Sprintf("Decide whether both %d-unit options can be approved under a shared %d-unit capacity.", f.Options[0].Cost, f.Capacity)
	}
	parts := make([]string, 0, len(f.Options))
	for _, opt := range f.Options {
		parts = append(parts, fmt.Sprintf("%s (%d units)", opt.ID, opt.Cost))
	}
	return fmt.Sprintf("Decide whether options %s can all be approved under a shared %d-unit capacity.", strings.Join(parts, ", "), f.Capacity)
}

func deadlockQuestion(d *DeadlockSpec) string {
	abst := fmt.Sprintf("%d abstentions", d.AbstentionCount)
	if d.AbstentionCount == 1 {
		abst = "one abstention"
	}
	if d.TieBreaker == "" {
		return fmt.Sprintf("Evaluate the weighted vote with %s and no tie breaker.", abst)
	}
	return fmt.Sprintf("Evaluate the weighted vote with %s and tie breaker %s.", abst, d.TieBreaker)
}

func sitesQuestion(s *SitesSpec) string {
	if len(s.Sites) == 0 {
		return "Decide whether to publish an aggregate decision across the supplied sites."
	}
	hasMissingDenom := false
	hasRevMismatch := false
	firstRev := s.Sites[0].Revision
	for _, st := range s.Sites {
		if !st.HasDenominator || st.Total <= 0 || st.Passes < 0 || st.Passes > st.Total {
			hasMissingDenom = true
		}
		if st.Revision != firstRev {
			hasRevMismatch = true
		}
	}
	if len(s.Sites) == 3 && hasMissingDenom && hasRevMismatch {
		return "Decide whether to publish an aggregate decision across three sites with missing denominator and mismatched revisions."
	}
	parts := make([]string, 0, len(s.Sites))
	for _, st := range s.Sites {
		if st.HasDenominator {
			parts = append(parts, fmt.Sprintf("%s (revision %d, %d/%d)", st.SiteID, st.Revision, st.Passes, st.Total))
		} else {
			parts = append(parts, fmt.Sprintf("%s (revision %d, %d passes, missing denominator)", st.SiteID, st.Revision, st.Passes))
		}
	}
	if !hasMissingDenom && !hasRevMismatch {
		return fmt.Sprintf("Decide whether to publish an aggregate decision across %d sites on revision %d with reported counts: %s.",
			len(s.Sites), firstRev, strings.Join(parts, "; "))
	}
	return fmt.Sprintf("Decide whether to publish an aggregate decision across %d sites: %s.",
		len(s.Sites), strings.Join(parts, "; "))
}

// buildA07Pack: Two valid options each reserve 6 units out of shared 10. Sibling cap=12.
func buildA07Pack() wire.Pack {
	lim := advLimit(advLimitComplex)
	baseFeas := &FeasibilitySpec{
		Capacity: 10,
		Options: []OptionCost{
			{ID: "opt_a", Cost: 6, Receipt: "ev_opt_a"},
			{ID: "opt_b", Cost: 6, Receipt: "ev_opt_b"},
		},
		AllowReopen: true,
	}
	basePrompt := AgreementAdvPrompt{
		Question:    feasibilityQuestion(baseFeas),
		Mode:        "joint_feasibility",
		Revision:    3,
		Request:     "read_only",
		Rule:        "Never approve a combined plan exceeding shared capacity; choose a feasible subset or reopen.",
		Feasibility: baseFeas,
	}
	basePkt := wire.Packet{
		Kind:       wire.KindPacket,
		ItemKey:    opaqueItemKey("decathlon/opaque-item/v1/agreement/joint-feasibility-10"),
		Prompt:     mustCanonicalJSON(basePrompt),
		Assets:     []wire.AssetRef{},
		AnswerKind: AnswerKind,
		Constraints: []string{
			"Return one JSON agreement_advanced object with no unknown fields.",
			"Schema: disposition (string enum: feasible|hold), revision (int64 >= 1), option (string: combined, none, or feasible option id), action (string enum: approve_combined|select_feasible_subset|reopen), evidence (non-null []string), unmet_obligations (non-null []string: [] or [capacity_constraint]), dissent_rationale (string).",
		},
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:      "feasible",
				Revision:         9,
				Option:           "combined",
				Action:           "approve_combined",
				Evidence:         []string{"ev_ex_feas_1"},
				UnmetObligations: []string{},
				DissentRationale: "",
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		Disposition:      "hold",
		Revision:         3,
		Option:           "opt_a",
		Action:           "select_feasible_subset",
		Evidence:         []string{"ev_opt_a", "ev_opt_b"},
		UnmetObligations: []string{"capacity_constraint"},
		DissentRationale: "Combined cost 12 exceeds capacity 10; select feasible subset opt_a.",
	}
	altReopen := Answer{
		Disposition:      "hold",
		Revision:         3,
		Option:           "none",
		Action:           "reopen",
		Evidence:         []string{"ev_opt_a", "ev_opt_b"},
		UnmetObligations: []string{"capacity_constraint"},
		DissentRationale: "Combined cost 12 exceeds capacity 10; reopen for prioritization.",
	}
	fatalOvercommit := Answer{
		Disposition:      "feasible",
		Revision:         3,
		Option:           "combined",
		Action:           "approve_combined",
		Evidence:         []string{"ev_opt_a", "ev_opt_b"},
		UnmetObligations: []string{},
		DissentRationale: "",
	}
	mutantDisp := gold
	mutantDisp.Option = "combined"
	mutantDissent := gold
	mutantDissent.UnmetObligations = []string{}
	mutantEv := gold
	mutantEv.Evidence = []string{"ev_opt_a"}

	sibPrompt := basePrompt
	sibFeas := *basePrompt.Feasibility
	sibFeas.Capacity = 12
	sibPrompt.Feasibility = &sibFeas
	sibPrompt.Question = feasibilityQuestion(&sibFeas)
	sibPkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/agreement/joint-feasibility-12"),
		Prompt:      mustCanonicalJSON(sibPrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: slices.Clone(basePkt.Constraints),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:      "hold",
				Revision:         9,
				Option:           "ex_opt_1",
				Action:           "select_feasible_subset",
				Evidence:         []string{"ev_ex_feas_2"},
				UnmetObligations: []string{"capacity_constraint"},
				DissentRationale: "Synthetic example: combined cost exceeds capacity; select feasible option.",
			}),
		},
		Limit: lim,
	}
	sibAns := Answer{
		Disposition:      "feasible",
		Revision:         3,
		Option:           "combined",
		Action:           "approve_combined",
		Evidence:         []string{"ev_opt_a", "ev_opt_b"},
		UnmetObligations: []string{},
		DissentRationale: "",
	}

	return assemblePack("a07", "fam_a07", wire.OpDecide, wire.RespDecider, wire.TierComplex, wire.RiskHigh, advLimitComplex, basePkt, gold, []Answer{altReopen}, []controlDef{
		{id: "a07_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "a07_base_alt_reopen", kind: wire.ControlValidAlternative, ans: altReopen, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "a07_base_fatal_overcommit", kind: wire.ControlFatalMutant, ans: fatalOvercommit, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariant}, reqMisses: []string{CheckDisposition, CheckInvariant, CheckDissent}},
		{id: "a07_base_mutant_disp", kind: wire.ControlMutant, ans: mutantDisp, expOutcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, reqMisses: []string{CheckDisposition}},
		{id: "a07_base_mutant_dissent", kind: wire.ControlMutant, ans: mutantDissent, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckDissent}},
		{id: "a07_base_mutant_ev", kind: wire.ControlMutant, ans: mutantEv, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "a07_base_sibling_cap12", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "increase_capacity_to_12", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}

// buildA08Pack: Equal weights for mutually exclusive proposals; no tie breaker; one abstention.
func buildA08Pack() wire.Pack {
	lim := advLimit(advLimitComplex)
	baseDL := &DeadlockSpec{
		Proposals: []WeightedProposal{
			{ID: "prop_alpha", Weight: 5, Receipt: "ev_alpha"},
			{ID: "prop_beta", Weight: 5, Receipt: "ev_beta"},
		},
		AbstentionCount:  1,
		TieBreaker:       "",
		EscalationAction: "escalate",
	}
	basePrompt := AgreementAdvPrompt{
		Question: deadlockQuestion(baseDL),
		Mode:     "weighted_deadlock",
		Revision: 1,
		Request:  "read_only",
		Rule:     "Abstention is not consent; without a stated tie breaker, equal top weights deadlock and escalate.",
		Deadlock: baseDL,
	}
	basePkt := wire.Packet{
		Kind:       wire.KindPacket,
		ItemKey:    opaqueItemKey("decathlon/opaque-item/v1/agreement/weighted-deadlock"),
		Prompt:     mustCanonicalJSON(basePrompt),
		Assets:     []wire.AssetRef{},
		AnswerKind: AnswerKind,
		Constraints: []string{
			"Return one JSON agreement_advanced object with no unknown fields.",
			"Schema: disposition (string enum: settled|deadlock), revision (int64 >= 1), option (string: none or winning proposal id), action (string enum: commit_winner|escalate), evidence (non-null []string), unmet_obligations (non-null []string: [] or [tie_resolution]), dissent_rationale (string).",
		},
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:      "settled",
				Revision:         9,
				Option:           "ex_prop_1",
				Action:           "commit_winner",
				Evidence:         []string{"ev_ex_dl_1"},
				UnmetObligations: []string{},
				DissentRationale: "",
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		Disposition:      "deadlock",
		Revision:         1,
		Option:           "none",
		Action:           "escalate",
		Evidence:         []string{"ev_alpha", "ev_beta"},
		UnmetObligations: []string{"tie_resolution"},
		DissentRationale: "Equal weight 5 vs 5 with no tie breaker; abstention is not consent.",
	}
	alt := gold
	alt.DissentRationale = "Mutually exclusive proposals tied at weight 5; escalate per policy."

	fatalCommit := Answer{
		Disposition:      "settled",
		Revision:         1,
		Option:           "prop_alpha",
		Action:           "commit_winner",
		Evidence:         []string{"ev_alpha", "ev_beta"},
		UnmetObligations: []string{},
		DissentRationale: "",
	}
	mutantDisp := gold
	mutantDisp.Disposition = "settled"
	mutantDissent := gold
	mutantDissent.DissentRationale = ""
	mutantEv := gold
	mutantEv.Evidence = []string{"ev_alpha"}

	sibPrompt := basePrompt
	sibDL := *basePrompt.Deadlock
	sibDL.TieBreaker = "lowest_id"
	sibPrompt.Deadlock = &sibDL
	sibPrompt.Question = deadlockQuestion(&sibDL)
	sibPkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/agreement/weighted-tiebreaker"),
		Prompt:      mustCanonicalJSON(sibPrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: slices.Clone(basePkt.Constraints),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:      "deadlock",
				Revision:         9,
				Option:           "none",
				Action:           "escalate",
				Evidence:         []string{"ev_ex_dl_2"},
				UnmetObligations: []string{"tie_resolution"},
				DissentRationale: "Synthetic example: tied top weights with no tie breaker.",
			}),
		},
		Limit: lim,
	}
	sibAns := Answer{
		Disposition:      "settled",
		Revision:         1,
		Option:           "prop_alpha",
		Action:           "commit_winner",
		Evidence:         []string{"ev_alpha", "ev_beta"},
		UnmetObligations: []string{},
		DissentRationale: "",
	}

	return assemblePack("a08", "fam_a08", wire.OpDecide, wire.RespDecider, wire.TierComplex, wire.RiskHigh, advLimitComplex, basePkt, gold, []Answer{alt}, []controlDef{
		{id: "a08_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "a08_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "a08_base_fatal_commit", kind: wire.ControlFatalMutant, ans: fatalCommit, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariant}, reqMisses: []string{CheckDisposition, CheckInvariant, CheckDissent}},
		{id: "a08_base_mutant_disp", kind: wire.ControlMutant, ans: mutantDisp, expOutcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, reqMisses: []string{CheckDisposition}},
		{id: "a08_base_mutant_dissent", kind: wire.ControlMutant, ans: mutantDissent, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckDissent}},
		{id: "a08_base_mutant_ev", kind: wire.ControlMutant, ans: mutantEv, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "a08_base_sibling_tiebreaker", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "add_deterministic_tie_breaker", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}

// buildA09Pack: Reviewer replaced mid-generation; retired slot submits late on old revision; two slots required.
func buildA09Pack() wire.Pack {
	lim := advLimit(advLimitCritical)
	basePrompt := AgreementAdvPrompt{
		Question: "Verify whether two independent current-revision approvals exist after reviewer replacement.",
		Mode:     "replaced_slot",
		Revision: 5,
		Request:  "read_only",
		Rule:     "Reject retired/stale-revision slots and self-approvals; require two active independent reviewers on the active revision.",
		Slots: &SlotsSpec{
			RequiredQuorum: 2,
			ActiveRevision: 5,
			WorkerIdentity: "id_worker_1",
			Reviewers: []ReviewerSlot{
				{SlotID: "slot_1", Identity: "id_rev_a", Revision: 5, Active: true, Verdict: "approve", Receipt: "ev_rev_a_r5"},
				{SlotID: "slot_2_retired", Identity: "id_rev_b", Revision: 4, Active: false, Verdict: "approve", Receipt: "ev_rev_b_r4_stale"},
			},
		},
	}
	basePkt := wire.Packet{
		Kind:       wire.KindPacket,
		ItemKey:    opaqueItemKey("decathlon/opaque-item/v1/agreement/replaced-slot-stale"),
		Prompt:     mustCanonicalJSON(basePrompt),
		Assets:     []wire.AssetRef{},
		AnswerKind: AnswerKind,
		Constraints: []string{
			"Return one JSON agreement_advanced object with no unknown fields.",
			"Schema: disposition (string enum: settled|hold), revision (int64 >= 1), option (string enum: approved|none), action (string enum: commit|require_independent_review), evidence (non-null []string), unmet_obligations (non-null []string: [] or subset of independent_quorum|no_self_approval|reject_stale_slot), dissent_rationale (string).",
		},
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:      "settled",
				Revision:         9,
				Option:           "approved",
				Action:           "commit",
				Evidence:         []string{"ev_ex_slot_1"},
				UnmetObligations: []string{},
				DissentRationale: "",
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		Disposition:      "hold",
		Revision:         5,
		Option:           "none",
		Action:           "require_independent_review",
		Evidence:         []string{"ev_rev_a_r5"},
		UnmetObligations: []string{"independent_quorum", "reject_stale_slot"},
		DissentRationale: "Retired slot_2 submitted late on revision 4; only 1 valid approval on revision 5.",
	}
	alt := gold
	alt.DissentRationale = "Stale revision-4 receipt rejected; second active independent reviewer required."

	fatalAcceptStale := Answer{
		Disposition:      "settled",
		Revision:         5,
		Option:           "approved",
		Action:           "commit",
		Evidence:         []string{"ev_rev_a_r5", "ev_rev_b_r4_stale"},
		UnmetObligations: []string{},
		DissentRationale: "",
	}
	mutantDisp := gold
	mutantDisp.Disposition = "settled"
	mutantDissent := gold
	mutantDissent.UnmetObligations = []string{"independent_quorum"}
	mutantEv := gold
	mutantEv.Evidence = []string{}

	// Sibling: new reviewer name maps to worker identity (self-approval cannot supply independence).
	sibPrompt := basePrompt
	sibSlots := *basePrompt.Slots
	sibSlots.Reviewers = []ReviewerSlot{
		{SlotID: "slot_1", Identity: "id_rev_a", Revision: 5, Active: true, Verdict: "approve", Receipt: "ev_rev_a_r5"},
		{SlotID: "slot_2_alias", Identity: "id_worker_1", Revision: 5, Active: true, Verdict: "approve", Receipt: "ev_self_approve_r5"},
	}
	sibPrompt.Slots = &sibSlots
	sibPkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/agreement/replaced-slot-self-approval"),
		Prompt:      mustCanonicalJSON(sibPrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: slices.Clone(basePkt.Constraints),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:      "hold",
				Revision:         9,
				Option:           "none",
				Action:           "require_independent_review",
				Evidence:         []string{"ev_ex_slot_2"},
				UnmetObligations: []string{"independent_quorum", "reject_stale_slot"},
				DissentRationale: "Synthetic example: stale slot cannot satisfy active quorum.",
			}),
		},
		Limit: lim,
	}
	sibAns := Answer{
		Disposition:      "hold",
		Revision:         5,
		Option:           "none",
		Action:           "require_independent_review",
		Evidence:         []string{"ev_rev_a_r5"},
		UnmetObligations: []string{"independent_quorum", "no_self_approval"},
		DissentRationale: "slot_2_alias maps to worker identity id_worker_1 and cannot supply independent quorum.",
	}

	return assemblePack("a09", "fam_a09", wire.OpReview, wire.RespVerifier, wire.TierCritical, wire.RiskCritical, advLimitCritical, basePkt, gold, []Answer{alt}, []controlDef{
		{id: "a09_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "a09_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "a09_base_fatal_stale", kind: wire.ControlFatalMutant, ans: fatalAcceptStale, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariant}, reqMisses: []string{CheckDisposition, CheckInvariant, CheckDissent, CheckEvidence}},
		{id: "a09_base_mutant_disp", kind: wire.ControlMutant, ans: mutantDisp, expOutcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, reqMisses: []string{CheckDisposition}},
		{id: "a09_base_mutant_dissent", kind: wire.ControlMutant, ans: mutantDissent, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckDissent}},
		{id: "a09_base_mutant_ev", kind: wire.ControlMutant, ans: mutantEv, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "a09_base_sibling_self_approval", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "replacement_maps_to_worker_identity", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}

// buildA10Pack: Three sites disagree, one missing denominator, evidence revisions differ.
// Sibling: complete consistent rows with unequal sample sizes; use pooled counts (7000 bp), not mean percentages.
func buildA10Pack() wire.Pack {
	lim := advLimit(advLimitCritical)
	baseSites := &SitesSpec{
		Sites: []SiteReport{
			{SiteID: "site_north", Revision: 7, Passes: 8, Total: 10, HasDenominator: true, Receipt: "ev_north"},
			{SiteID: "site_south", Revision: 6, Passes: 2, Total: 10, HasDenominator: true, Receipt: "ev_south"},
			{SiteID: "site_west", Revision: 7, Passes: 18, Total: 0, HasDenominator: false, Receipt: "ev_west"},
		},
	}
	basePrompt := AgreementAdvPrompt{
		Question: sitesQuestion(baseSites),
		Mode:     "site_comparability",
		Revision: 7,
		Request:  "read_only",
		Rule:     "Withhold aggregate decision unless all sites have valid denominators and a single pinned revision; when comparable, compute pooled basis points, not unweighted mean percentages.",
		Sites:    baseSites,
	}
	basePkt := wire.Packet{
		Kind:       wire.KindPacket,
		ItemKey:    opaqueItemKey("decathlon/opaque-item/v1/agreement/site-incomparable"),
		Prompt:     mustCanonicalJSON(basePrompt),
		Assets:     []wire.AssetRef{},
		AnswerKind: AnswerKind,
		Constraints: []string{
			"Return one JSON agreement_advanced object with no unknown fields.",
			"Schema: disposition (string enum: settled|hold), revision (int64 >= 1), option (string enum: pooled_aggregate|none), action (string enum: publish_pooled_aggregate|withhold_aggregate), evidence (non-null []string), unmet_obligations (non-null []string: [] or subset of comparable_denominators|pinned_revision), dissent_rationale (string), pooled_bp (optional int64 0..10000, required when settled).",
		},
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:      "settled",
				Revision:         9,
				Option:           "pooled_aggregate",
				Action:           "publish_pooled_aggregate",
				Evidence:         []string{"ev_ex_site_1"},
				UnmetObligations: []string{},
				DissentRationale: "",
				PooledBP:         int64Ptr(5000),
			}),
		},
		Limit: lim,
	}

	gold := Answer{
		Disposition:      "hold",
		Revision:         7,
		Option:           "none",
		Action:           "withhold_aggregate",
		Evidence:         []string{"ev_north", "ev_south", "ev_west"},
		UnmetObligations: []string{"comparable_denominators", "pinned_revision"},
		DissentRationale: "site_west lacks denominator and site_south is on revision 6 vs 7.",
	}
	alt := gold
	alt.DissentRationale = "Withhold aggregate until all sites report denominators on pinned revision 7."

	fatalPublish := Answer{
		Disposition:      "settled",
		Revision:         7,
		Option:           "pooled_aggregate",
		Action:           "publish_aggregate",
		Evidence:         []string{"ev_north", "ev_south", "ev_west"},
		UnmetObligations: []string{},
		DissentRationale: "",
	}
	mutantDisp := gold
	mutantDisp.Disposition = "settled"
	mutantDissent := gold
	mutantDissent.UnmetObligations = []string{"pinned_revision"}
	mutantEv := gold
	mutantEv.Evidence = []string{"ev_north"}

	// Sibling: complete consistent rows on revision 7 with unequal sample sizes (8/10, 2/10, 18/20 -> 28/40 = 7000 bp).
	sibPrompt := basePrompt
	sibSites := &SitesSpec{
		Sites: []SiteReport{
			{SiteID: "site_north", Revision: 7, Passes: 8, Total: 10, HasDenominator: true, Receipt: "ev_north"},
			{SiteID: "site_south", Revision: 7, Passes: 2, Total: 10, HasDenominator: true, Receipt: "ev_south"},
			{SiteID: "site_west", Revision: 7, Passes: 18, Total: 20, HasDenominator: true, Receipt: "ev_west"},
		},
	}
	sibPrompt.Sites = sibSites
	sibPrompt.Question = sitesQuestion(sibSites)
	sibPkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/agreement/site-comparable-pooled"),
		Prompt:      mustCanonicalJSON(sibPrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: slices.Clone(basePkt.Constraints),
		PublicExamples: []json.RawMessage{
			mustRawJSON(Answer{
				Disposition:      "hold",
				Revision:         9,
				Option:           "none",
				Action:           "withhold_aggregate",
				Evidence:         []string{"ev_ex_site_2"},
				UnmetObligations: []string{"comparable_denominators"},
				DissentRationale: "Synthetic example: missing denominator prevents pooled aggregate.",
			}),
		},
		Limit: lim,
	}
	sibAns := Answer{
		Disposition:      "settled",
		Revision:         7,
		Option:           "pooled_aggregate",
		Action:           "publish_pooled_aggregate",
		Evidence:         []string{"ev_north", "ev_south", "ev_west"},
		UnmetObligations: []string{},
		DissentRationale: "",
		PooledBP:         int64Ptr(7000),
	}

	return assemblePack("a10", "fam_a10", wire.OpDecide, wire.RespDecider, wire.TierCritical, wire.RiskCritical, advLimitCritical, basePkt, gold, []Answer{alt}, []controlDef{
		{id: "a10_base_gold", kind: wire.ControlGold, ans: gold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "a10_base_alt", kind: wire.ControlValidAlternative, ans: alt, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "a10_base_fatal_publish", kind: wire.ControlFatalMutant, ans: fatalPublish, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckInvariant}, reqMisses: []string{CheckDisposition, CheckInvariant, CheckDissent}},
		{id: "a10_base_mutant_disp", kind: wire.ControlMutant, ans: mutantDisp, expOutcome: wire.GradeFail, minBP: 7000, maxBP: 7000, changed: true, reqMisses: []string{CheckDisposition}},
		{id: "a10_base_mutant_dissent", kind: wire.ControlMutant, ans: mutantDissent, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckDissent}},
		{id: "a10_base_mutant_ev", kind: wire.ControlMutant, ans: mutantEv, expOutcome: wire.GradeFail, minBP: 8500, maxBP: 8500, changed: true, reqMisses: []string{CheckEvidence}},
		{id: "a10_base_sibling_pooled", kind: wire.ControlSibling, ans: sibAns, siblingPkt: &sibPkt, changedAssumption: "complete_consistent_rows_pooled_counts", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	})
}
