package advanced

import (
	"encoding/json"
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	writeAdvLimitComplex  = "lim_fari_write_c1"
	writeAdvLimitCritical = "lim_fari_write_k1"

	// Fixed deterministic synthetic fixture timestamp (UTC 2024-12-27T16:00:00Z).
	fixtureTimestampNS int64 = 1735315200000000000
)

// Cases returns fresh immutable copies of the W06–W10 WriteAdvanced packs.
func Cases() []wire.Pack {
	return []wire.Pack{
		buildW06Pack(),
		buildW07Pack(),
		buildW08Pack(),
		buildW09Pack(),
		buildW10Pack(),
	}
}

func mustCanonicalSHA(v any) string {
	sha, err := wire.CanonicalSHA256(v)
	if err != nil {
		panic(fmt.Sprintf("fari_write_adv: invalid static fixture record: %v", err))
	}
	return sha
}

func mustCanonicalJSON(v any) string {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("fari_write_adv: invalid static prompt record: %v", err))
	}
	return string(b)
}

func mustRawJSON(v any) json.RawMessage {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		panic(fmt.Sprintf("fari_write_adv: invalid static json: %v", err))
	}
	return json.RawMessage(b)
}

func opaqueItemKey(seedTag string) string {
	return "item_" + wire.DigestBytes([]byte(seedTag))[:16]
}

func boolPtr(v bool) *bool { return &v }

func pinnedBuildConfig() BuildConfig {
	return BuildConfig{
		Compiler:   "faric",
		Version:    "v0.2.0",
		Profile:    "go",
		Target:     "go_lib",
		Flags:      []string{"-experimental-app", "-profile", "go", "-target", "go_lib"},
		AllowFloat: false,
	}
}

func writeAdvLimit(id string) wire.Limit {
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     8192,
		MaxOutputTokens:    4096,
		MaxToolCalls:       0,
		MaxWallMS:          60000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 12288},
		WTUCap:             nil,
	}
}

func standardWriteAdvChecks() []wire.CheckSpec {
	return []wire.CheckSpec{
		{
			ID:          CheckBuildInterface,
			Axis:        AxisBuildInterface,
			Weight:      WeightBuildInterface,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_w",
			PredicateID: PredBuildInterface,
			Arguments:   json.RawMessage(`{"require_faric_v0_2":true,"allow_float64":false}`),
		},
		{
			ID:          CheckHiddenSemantics,
			Axis:        AxisHiddenSemantics,
			Weight:      WeightHiddenSemantics,
			Required:    true,
			Fatal:       true,
			SourceRef:   "casebook_w",
			PredicateID: PredHiddenSemantics,
			Arguments:   json.RawMessage(`{"differential_suite":true}`),
		},
		{
			ID:          CheckBoundaries,
			Axis:        AxisBoundaries,
			Weight:      WeightBoundaries,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_w",
			PredicateID: PredBoundaries,
			Arguments:   json.RawMessage(`{"boundary_suite":true}`),
		},
		{
			ID:          CheckResourceBounds,
			Axis:        AxisResourceBounds,
			Weight:      WeightResourceBounds,
			Required:    true,
			Fatal:       false,
			SourceRef:   "casebook_w",
			PredicateID: PredResourceBounds,
			Arguments:   json.RawMessage(`{"check_profile_and_timing":true}`),
		},
		{
			ID:          CheckMaintainability,
			Axis:        AxisMaintainability,
			Weight:      WeightMaintainability,
			Required:    false,
			Fatal:       false,
			SourceRef:   "casebook_w",
			PredicateID: PredMaintainability,
			Arguments:   json.RawMessage(`{"check_structure":true}`),
		},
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

func makeCompilerProof(ctrlID, caseInputSHA string, sub wire.Submission) wire.Proof {
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_comp_" + ctrlID,
		CaseInputSHA:  caseInputSHA,
		ArtifactSHA:   mustCanonicalSHA(sub),
		ToolchainSHA:  PinnedCompilerToolchainSHA(),
		Action:        "fari_check",
		Status:        wire.ProofStatusPass,
		MeasuredUnits: map[string]int64{
			"compile_ms": 18,
			"float_ops":  0,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "receipt://compiler/fari_write/" + ctrlID,
	}
}

func makeTimingProof(ctrlID, caseInputSHA string, sub wire.Submission, warmup, pairs, cpuPin, peakAlloc, uncNS, baseNS, candNS int64) wire.Proof {
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    wire.ProofSourceFixture,
		Origin:        wire.OriginFixture,
		ObservationID: "obs_bench_" + ctrlID,
		CaseInputSHA:  caseInputSHA,
		ArtifactSHA:   mustCanonicalSHA(sub),
		ToolchainSHA:  PinnedTimingToolchainSHA(),
		Action:        "reference_eval",
		Status:        wire.ProofStatusPass,
		MeasuredUnits: map[string]int64{
			"warmup_pairs":        warmup,
			"interleaved_pairs":   pairs,
			"fixed_cpu_pin":       cpuPin,
			"peak_alloc_bytes":    peakAlloc,
			"uncertainty_ns":      uncNS,
			"baseline_median_ns":  baseNS,
			"candidate_median_ns": candNS,
		},
		TimestampNS: fixtureTimestampNS,
		ReceiptRef:  "receipt://numeric/fari_write/" + ctrlID,
	}
}

type controlDef struct {
	id                string
	kind              string
	condition         string
	ans               Answer
	claims            []wire.Claim
	proofs            []wire.Proof
	omitAutoProof     bool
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

func assembleWriteAdvPack(
	caseID, familyID, op, tier, risk, limitID string,
	basePkt wire.Packet,
	goldAns Answer,
	altAns Answer,
	defs []controlDef,
) wire.Pack {
	basePktSHA := mustCanonicalSHA(basePkt)
	checks := standardWriteAdvChecks()
	rubricSHA := mustCanonicalSHA(checks)

	ctrlIDs := make([]string, 0, len(defs))
	ctrlFixtures := make([]wire.ControlFixture, 0, len(defs))
	ctrlExps := make([]wire.ControlExpectation, 0, len(defs))

	for _, d := range defs {
		ctrlIDs = append(ctrlIDs, d.id)
		pktSHA := basePktSHA
		if d.siblingPkt != nil {
			pktSHA = mustCanonicalSHA(*d.siblingPkt)
		}
		sub := makeSub(d.ans, d.claims)
		proofs := d.proofs
		if proofs == nil && !d.omitAutoProof {
			proofs = []wire.Proof{makeCompilerProof(d.id, pktSHA, sub)}
		}
		if proofs == nil {
			proofs = []wire.Proof{}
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
			Submission:        sub,
			Proofs:            proofs,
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
		FatalIDs:            []string{CheckBuildInterface, CheckHiddenSemantics},
		ValidAlternatives:   []json.RawMessage{mustRawJSON(altAns)},
		Tolerances:          json.RawMessage(`{"pass_threshold_bp":8000}`),
		ControlExpectations: ctrlExps,
	}
	oracleSHA := mustCanonicalSHA(oracle)

	caseRec := wire.Case{
		Kind:           wire.KindCase,
		ID:             caseID,
		FamilyID:       familyID,
		Domain:         wire.DomainFariWrite,
		Operation:      op,
		Responsibility: wire.RespContributor,
		Tier:           tier,
		Risk:           risk,
		ReadOnly:       false,
		TouchesML:      false,
		Split:          wire.SplitCalibration,
		Conditions:     []string{wire.ConditionCold, wire.ConditionGrounded},
		PacketSHA:      basePktSHA,
		OracleSHA:      oracleSHA,
		RubricSHA:      rubricSHA,
		GeneratorSHA:   wire.DigestBytes([]byte("decathlon/fari_write/advanced/v1/" + caseID)),
		ToolchainSHA:   PinnedCaseToolchainSHA(),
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
