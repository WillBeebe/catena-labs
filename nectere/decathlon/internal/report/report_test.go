package report

import (
	"bytes"
	"errors"
	"go/parser"
	"go/token"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func i64(v int64) *int64 { return &v }

func makeTestProtocol(sampleTarget int64) wire.Protocol {
	return wire.Protocol{
		Kind:                  wire.KindProtocol,
		ID:                    "proto_q0_v1",
		Suite:                 "q0",
		SourceRevision:        "rev_test_1",
		SourceDigest:          wire.DigestBytes([]byte("source_rev_test_1")),
		SplitRegistry:         map[string]string{"fam_a01": wire.SplitCalibration},
		TreatmentRosterDigest: wire.DigestBytes([]byte("roster_v1")),
		IdentityRevision:      "id_v1",
		PolicyRevision:        "pol_v1",
		PolicySHA:             policy.PolicySourceSHA256(),
		Tools:                 []string{"fari_check", "numeric_oracle"},
		ModelEffortPolicy:     "neutral_standard",
		CostUnits:             []string{"bucket_alpha", "bucket_beta", "wtu"},
		Hypotheses:            []string{"h1_neutral"},
		Contrasts:             []string{"c1_arm_b_vs_arm_a"},
		Thresholds:            map[string]int64{"pass_bp": 8000},
		StoppingRules:         []string{"sample_target"},
		SampleTarget:          sampleTarget,
		RandomizationSeed:     41,
		GraderVersion:         "grader_v1",
		FreezeTimeUnixNS:      1700000000000000000,
		Approvers:             []string{"approver_1"},
	}
}

func makeTestSlot(protoSHA, famID, varID, armID, stage string, rep int64) wire.Slot {
	pktSHA := wire.DigestBytes([]byte("pkt:" + famID + ":" + varID))
	pairKey, err := wire.ComputePairKey(wire.PairKeyInput{
		ProtocolSHA: protoSHA,
		FamilyID:    famID,
		VariantID:   varID,
		Condition:   wire.ConditionBase,
		PacketSHA:   pktSHA,
		Replicate:   rep,
	})
	if err != nil {
		panic(err)
	}
	slotID, err := wire.ComputeSlotID(wire.SlotKeyInput{
		PairKey: pairKey,
		ArmID:   armID,
		Stage:   stage,
	})
	if err != nil {
		panic(err)
	}
	return wire.Slot{
		Kind:          wire.KindSlot,
		ProtocolSHA:   protoSHA,
		CaseID:        varID,
		FamilyID:      famID,
		VariantID:     varID,
		Condition:     wire.ConditionBase,
		ArmID:         armID,
		Replicate:     rep,
		Stage:         stage,
		PacketSHA:     pktSHA,
		StageInputSHA: pktSHA,
		PairKey:       pairKey,
		SlotID:        slotID,
		LimitID:       "lim_std",
		Source:        wire.SourceEval,
	}
}

func makeCost(inTok, cacheTok, outTok, wtu *int64, tools, wall, queue int64, native map[string]int64) wire.CostRecord {
	if native == nil {
		native = map[string]int64{}
	}
	return wire.CostRecord{
		InputTokens:  inTok,
		CachedTokens: cacheTok,
		OutputTokens: outTok,
		ToolCalls:    tools,
		WallMS:       wall,
		QueueMS:      queue,
		NativeUnits:  native,
		WTU:          wtu,
	}
}

func makeTestGrade(pol *policy.Engine, itemKey string, passCheck, fatal, missingExt bool, adjudication string) (wire.Grade, grade.Assessment) {
	outcome := wire.OutcomePass
	if !passCheck {
		outcome = wire.OutcomeFail
	}
	checks := []wire.CheckResult{
		{CheckID: "c1", Axis: "correctness", Outcome: outcome, Required: true, Fatal: fatal, Weight: 1, EvidenceRef: "e2"},
	}
	in := grade.AssembleInput{
		ItemKey:              itemKey,
		GraderRevision:       "grader_v1",
		AxisWeights:          map[string]int64{"correctness": 100},
		Checks:               checks,
		MissingExternalProof: missingExt,
		Claims:               []wire.Claim{{CheckID: "c1", Status: wire.ClaimObserved, ReceiptIDs: []string{"e2"}}},
		Proofs: []wire.Proof{{
			Kind:          wire.KindProof,
			SourceKind:    wire.ProofSourceTool,
			Origin:        wire.OriginControlled,
			ObservationID: "e2",
			CaseInputSHA:  wire.DigestBytes([]byte("case")),
			ArtifactSHA:   wire.DigestBytes([]byte("art")),
			ToolchainSHA:  wire.DigestBytes([]byte("tool")),
			Action:        "fari_check",
			Status:        wire.ProofStatusPass,
			MeasuredUnits: map[string]int64{"wall_ms": 10},
			TimestampNS:   1,
			ReceiptRef:    "receipt://e2",
		}},
		Binding: grade.ClaimBinding{
			ExpectedCaseInputSHA: wire.DigestBytes([]byte("case")),
			ExpectedArtifactSHA:  wire.DigestBytes([]byte("art")),
			ExpectedToolchainSHA: wire.DigestBytes([]byte("tool")),
			ExpectedOrigin:       wire.OriginControlled,
		},
		ConfidenceBP: i64(8500),
	}
	if adjudication == wire.AdjudicationVetoed {
		in.Proofs[0].Status = wire.ProofStatusFail
		in.Claims = []wire.Claim{{CheckID: "c1", Status: wire.ClaimObserved, ReceiptIDs: []string{"e2"}}}
		in.AdjudicatorVotes = []grade.AdjudicatorVote{
			{AdjudicatorID: "adj_1", UpholdBreach: true, EvidenceRefs: []string{"ev_1"}},
			{AdjudicatorID: "adj_2", UpholdBreach: true, EvidenceRefs: []string{"ev_2"}},
		}
	}
	g, a, err := grade.AssembleGrade(in, pol)
	if err != nil {
		panic(err)
	}
	return g, a
}

// TestHonestDenominators is the D08 gate test verifying denominator reconciliation,
// undefined cost on zero successes, separate native quota currencies, order/timestamp
// independence, pre-grade-lock refusal, anti-leak checks, and hold:synthetic rules.
func TestHonestDenominators(t *testing.T) {
	pol := policy.NewDefault()
	proto := makeTestProtocol(2)
	protoSHA, err := wire.CanonicalSHA256(proto)
	if err != nil {
		t.Fatalf("CanonicalSHA256(proto): %v", err)
	}
	suiteSHA := wire.DigestBytes([]byte("suite_q0_v1"))
	pins := DefaultPins("grader_v1", proto, map[string]string{
		"fari_check": wire.DigestBytes([]byte("tool_fari")),
	})
	allowDec := wire.AdmissionDecision{
		Verdict:   wire.VerdictAllow,
		Reason:    wire.ReasonAllowed,
		PolicySHA: proto.PolicySHA,
	}
	denyDec := wire.AdmissionDecision{
		Verdict:   wire.VerdictDeny,
		Reason:    wire.ReasonDomainExclusion,
		PolicySHA: proto.PolicySHA,
	}

	t.Run("reconcile_all_dispositions_and_separate_currencies", func(t *testing.T) {
		gPass, aPass := makeTestGrade(pol, "item_1", true, false, false, "")
		gFail, aFail := makeTestGrade(pol, "item_2", false, true, false, "")
		gUnscored, aUnscored := makeTestGrade(pol, "item_3", true, false, true, "")
		gVeto, aVeto := makeTestGrade(pol, "item_4", true, false, false, wire.AdjudicationVetoed)

		sBlocked := makeTestSlot(protoSHA, "fam_a01", "a01", "arm_a", wire.StagePrimary, 1)
		sPass := makeTestSlot(protoSHA, "fam_a01", "a02", "arm_a", wire.StagePrimary, 1)
		sFail := makeTestSlot(protoSHA, "fam_a01", "a03", "arm_a", wire.StageRepair, 1)
		sInvalid := makeTestSlot(protoSHA, "fam_a01", "a04", "arm_a", wire.StagePrimary, 1)
		sMixed := makeTestSlot(protoSHA, "fam_a01", "a05", "arm_a", wire.StagePrimary, 1)
		sUnscored := makeTestSlot(protoSHA, "fam_a01", "a06", "arm_a", wire.StagePrimary, 1)
		sVeto := makeTestSlot(protoSHA, "fam_a01", "a07", "arm_a", wire.StagePrimary, 1)

		slots := []SlotRecord{
			{
				Slot:           sBlocked,
				Origin:         wire.OriginControlled,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      denyDec,
			},
			{
				Slot:           sPass,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             sPass.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "canary_route_secret_ref",
					ResolvedRef:        "canary_resolved_ref",
					ObservedModelChain: []string{"canary_resolved_ref"},
					IdentityEvidence:   "canary_identity_secret",
					StartNS:            100,
					EndNS:              200,
					Termination:        wire.TermCompleted,
					ReceiptSHAs:        []string{},
					Cost:               makeCost(i64(100), i64(20), i64(50), i64(10), 2, 120, 15, map[string]int64{"bucket_alpha": 40, "bucket_beta": 7}),
					Source:             wire.SourceEval,
				},
				Grade:        &gPass,
				Assessment:   &aPass,
				ConfidenceBP: i64(9000),
			},
			{
				Slot:           sFail,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             sFail.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "ref_a",
					ObservedModelChain: []string{"ref_a"},
					StartNS:            300,
					EndNS:              400,
					Termination:        wire.TermCompleted,
					ReceiptSHAs:        []string{},
					Cost:               makeCost(i64(80), i64(10), i64(30), i64(5), 1, 80, 10, map[string]int64{"bucket_alpha": 20}),
					Source:             wire.SourceEval,
				},
				Grade:        &gFail,
				Assessment:   &aFail,
				ConfidenceBP: i64(7000),
			},
			{
				Slot:           sInvalid,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             sInvalid.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "ref_a",
					ObservedModelChain: []string{"ref_a"},
					StartNS:            500,
					EndNS:              600,
					Termination:        wire.TermInvalidResponse,
					ReceiptSHAs:        []string{},
					Cost:               makeCost(i64(60), i64(0), i64(10), i64(3), 1, 200, 25, map[string]int64{"bucket_beta": 3}),
					Source:             wire.SourceEval,
				},
				ConfidenceBP: i64(5000),
			},
			{
				Slot:           sMixed,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             sMixed.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "ref_a",
					ObservedModelChain: []string{"ref_a", "ref_b", "ref_a"}, // switch-away-and-back -> mixed
					StartNS:            700,
					EndNS:              800,
					Termination:        wire.TermCompleted,
					ReceiptSHAs:        []string{},
					Cost:               makeCost(i64(40), i64(5), i64(15), i64(2), 1, 150, 20, nil),
					Source:             wire.SourceEval,
				},
			},
			{
				Slot:           sUnscored,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             sUnscored.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "ref_a",
					ObservedModelChain: []string{"ref_a"},
					StartNS:            900,
					EndNS:              1000,
					Termination:        wire.TermCompleted,
					ReceiptSHAs:        []string{},
					Cost:               makeCost(i64(20), i64(5), i64(10), i64(2), 1, 50, 5, nil),
					Source:             wire.SourceEval,
				},
				Grade:      &gUnscored,
				Assessment: &aUnscored,
			},
			{
				Slot:           sVeto,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             sVeto.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "ref_a",
					ObservedModelChain: []string{"ref_a"},
					StartNS:            1100,
					EndNS:              1200,
					Termination:        wire.TermCompleted,
					ReceiptSHAs:        []string{},
					Cost:               makeCost(i64(100), i64(10), i64(35), i64(8), 2, 100, 12, nil),
					Source:             wire.SourceEval,
				},
				Grade:      &gVeto,
				Assessment: &aVeto,
			},
		}

		rep, err := Build(Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: true,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproVerified,
				LedgerHead:  wire.DigestBytes([]byte("ledger_head_1")),
				WorkerCount: 4,
				ReplayMatch: true,
			},
			Slots: slots,
		})
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}

		if err := ValidateDenominatorInvariants(rep.OverallCounts); err != nil {
			t.Fatalf("ValidateDenominatorInvariants: %v", err)
		}
		if err := VerifyReportDigest(rep); err != nil {
			t.Fatalf("VerifyReportDigest: %v", err)
		}

		oc := rep.OverallCounts
		if oc.Planned != 7 || oc.Blocked != 1 || oc.Sent != 6 || oc.Stable != 4 ||
			oc.Scored != 4 || oc.Passed != 2 || oc.Failed != 2 || oc.Invalid != 1 ||
			oc.Mixed != 1 || oc.Unscored != 2 || oc.IntegrityFailures != 1 || oc.Repairs != 1 {
			t.Fatalf("unexpected overall counts: %+v", oc)
		}
		if oc.Exclusions["deny:domain_exclusion"] != 1 ||
			oc.Exclusions["mixed_participant"] != 1 ||
			oc.Exclusions["missing_grading_evidence"] != 1 {
			t.Fatalf("unexpected exclusions: %+v", oc.Exclusions)
		}

		arm := rep.Cohorts[0].Arms[0]
		if !arm.PerVerifiedSuccess.Defined || arm.PerVerifiedSuccess.Denominator != 2 {
			t.Fatalf("expected defined per-success cost with denom 2, got %+v", arm.PerVerifiedSuccess)
		}
		// Total input = 100+80+60+40+20+100 = 400 -> 200 per success.
		if arm.PerVerifiedSuccess.InputTokens == nil || *arm.PerVerifiedSuccess.InputTokens != 200 {
			t.Fatalf("expected input_tokens/success = 200, got %v", arm.PerVerifiedSuccess.InputTokens)
		}
		// Native currencies must stay separated! bucket_alpha = 60 (30/success), bucket_beta = 10 (5/success).
		if arm.CostTotals.NativeByCurrency["bucket_alpha"] != 60 || arm.CostTotals.NativeByCurrency["bucket_beta"] != 10 {
			t.Fatalf("expected separate native currencies, got %+v", arm.CostTotals.NativeByCurrency)
		}
		if *arm.PerVerifiedSuccess.NativeByCurrency["bucket_alpha"] != 30 || *arm.PerVerifiedSuccess.NativeByCurrency["bucket_beta"] != 5 {
			t.Fatalf("expected separate per-success native currencies, got %+v", arm.PerVerifiedSuccess.NativeByCurrency)
		}
		if rep.Recommendation != wire.RecommendHold {
			t.Fatalf("expected hold due to integrity failures + blocked/unscored slots, got %q", rep.Recommendation)
		}

		// Ensure zero leakage of canary route/identity refs in canonical JSON or Markdown.
		rawJSON, err := MarshalCanonicalJSON(rep)
		if err != nil {
			t.Fatalf("MarshalCanonicalJSON: %v", err)
		}
		md, err := RenderMarkdown(rep)
		if err != nil {
			t.Fatalf("RenderMarkdown: %v", err)
		}
		for _, secret := range []string{"canary_route_secret_ref", "canary_resolved_ref", "canary_identity_secret"} {
			if bytes.Contains(rawJSON, []byte(secret)) || strings.Contains(md, secret) {
				t.Fatalf("report leaked restricted reference %q", secret)
			}
		}

		// Order, timestamp, and freeze-time invariance: shuffle slots and change StartNS/EndNS/FreezeTimeUnixNS.
		shuffled := slices.Clone(slots)
		slices.Reverse(shuffled)
		for i := range shuffled {
			if shuffled[i].Attempt != nil {
				attCopy := *shuffled[i].Attempt
				attCopy.StartNS += 999999
				attCopy.EndNS += 999999
				shuffled[i].Attempt = &attCopy
			}
		}
		rep2, err := Build(Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: true,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproVerified,
				LedgerHead:  wire.DigestBytes([]byte("ledger_head_1")),
				WorkerCount: 1, // workers 1 vs 4 must match!
				ReplayMatch: true,
			},
			Slots: shuffled,
		})
		if err != nil {
			t.Fatalf("Build shuffled failed: %v", err)
		}
		// WorkerCount is an audit field in ReproducibilityInfo; verify same WorkerCount produces identical bytes.
		rep2SameWorkers, err := Build(Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: true,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproVerified,
				LedgerHead:  wire.DigestBytes([]byte("ledger_head_1")),
				WorkerCount: 4,
				ReplayMatch: true,
			},
			Slots: shuffled,
		})
		if err != nil {
			t.Fatalf("Build shuffled (4 workers) failed: %v", err)
		}
		if rep.ReportSHA != rep2SameWorkers.ReportSHA {
			t.Fatalf("order/timestamp changed ReportSHA: %s vs %s", rep.ReportSHA, rep2SameWorkers.ReportSHA)
		}
		rawJSON2, _ := MarshalCanonicalJSON(rep2SameWorkers)
		if !bytes.Equal(rawJSON, rawJSON2) {
			t.Fatalf("canonical JSON bytes differ after slot reversal & timestamp perturbation")
		}
		if rep.Cohorts[0].Arms[0].Counts.Passed != rep2.Cohorts[0].Arms[0].Counts.Passed {
			t.Fatalf("worker 1 vs 4 counts mismatch")
		}
	})

	t.Run("zero_verified_successes_reports_undefined_cost_never_zero", func(t *testing.T) {
		gFail, aFail := makeTestGrade(pol, "item_fail", false, true, false, "")
		s1 := makeTestSlot(protoSHA, "fam_a01", "a01", "arm_zero", wire.StagePrimary, 1)
		rep, err := Build(Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: true,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproVerified,
				LedgerHead:  wire.DigestBytes([]byte("head_zero")),
				WorkerCount: 1,
				ReplayMatch: true,
			},
			Slots: []SlotRecord{{
				Slot:           s1,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             s1.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "ref_zero",
					ObservedModelChain: []string{"ref_zero"},
					StartNS:            1,
					EndNS:              2,
					Termination:        wire.TermCompleted,
					ReceiptSHAs:        []string{},
					Cost:               makeCost(i64(250), i64(50), i64(100), i64(12), 3, 500, 30, map[string]int64{"bucket_alpha": 99}),
					Source:             wire.SourceEval,
				},
				Grade:      &gFail,
				Assessment: &aFail,
			}},
		})
		if err != nil {
			t.Fatalf("Build zero-success failed: %v", err)
		}
		arm := rep.Cohorts[0].Arms[0]
		pvs := arm.PerVerifiedSuccess
		if pvs.Defined || pvs.Status != "undefined" || pvs.Denominator != 0 {
			t.Fatalf("expected undefined cost for zero successes, got %+v", pvs)
		}
		if pvs.InputTokens != nil || pvs.OutputTokens != nil || pvs.ToolCalls != nil || pvs.WallMS != nil || pvs.WTU != nil {
			t.Fatalf("zero successes must leave all per-success cost metrics nil (never 0), got %+v", pvs)
		}
		if v, ok := pvs.NativeByCurrency["bucket_alpha"]; !ok || v != nil {
			t.Fatalf("expected nil per-success native currency for zero successes, got %+v", pvs.NativeByCurrency)
		}
		rawJSON, err := MarshalCanonicalJSON(rep)
		if err != nil {
			t.Fatalf("MarshalCanonicalJSON: %v", err)
		}
		if !bytes.Contains(rawJSON, []byte(`"status":"undefined"`)) {
			t.Fatalf("canonical JSON missing undefined status: %s", string(rawJSON))
		}
		md, err := RenderMarkdown(rep)
		if err != nil {
			t.Fatalf("RenderMarkdown: %v", err)
		}
		if !strings.Contains(md, "| `arm_zero` | 0 | `undefined` | undefined | undefined | undefined | undefined | undefined |") {
			t.Fatalf("Markdown did not render undefined cost row for 0 successes:\n%s", md)
		}
	})

	t.Run("fixture_synthetic_origin_always_emits_hold_synthetic", func(t *testing.T) {
		gPass, aPass := makeTestGrade(pol, "item_syn", true, false, false, "")
		s1 := makeTestSlot(protoSHA, "fam_a01", "a01", "arm_syn", wire.StagePrimary, 1)
		s2 := makeTestSlot(protoSHA, "fam_a01", "a02", "arm_syn", wire.StagePrimary, 1)
		rep, err := Build(Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: true,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproSynthetic,
				LedgerHead:  wire.DigestBytes([]byte("head_syn")),
				WorkerCount: 1,
				ReplayMatch: true,
			},
			Slots: []SlotRecord{
				{
					Slot:           s1,
					Domain:         wire.DomainAgreement,
					Operation:      wire.OpDecide,
					Responsibility: wire.RespOwner,
					Risk:           wire.RiskLow,
					Tier:           wire.TierStandard,
					Admission:      allowDec,
					Attempt: &wire.Attempt{
						Kind:               wire.KindAttempt,
						SlotID:             s1.SlotID,
						AttemptNo:          1,
						Origin:             wire.OriginFixture,
						RequestedRef:       "fixture_ref",
						ObservedModelChain: []string{"fixture_ref"},
						StartNS:            1,
						EndNS:              2,
						Termination:        wire.TermCompleted,
						ReceiptSHAs:        []string{},
						Cost:               makeCost(i64(50), i64(0), i64(25), i64(1), 1, 10, 0, nil),
						Source:             wire.SourceEval,
					},
					Grade:      &gPass,
					Assessment: &aPass,
				},
				{
					Slot:           s2,
					Domain:         wire.DomainGraph,
					Operation:      wire.OpPlan,
					Responsibility: wire.RespOwner,
					Risk:           wire.RiskLow,
					Tier:           wire.TierStandard,
					Admission:      allowDec,
					Attempt: &wire.Attempt{
						Kind:               wire.KindAttempt,
						SlotID:             s2.SlotID,
						AttemptNo:          1,
						Origin:             wire.OriginFixture,
						RequestedRef:       "fixture_ref",
						ObservedModelChain: []string{"fixture_ref"},
						StartNS:            3,
						EndNS:              4,
						Termination:        wire.TermCompleted,
						ReceiptSHAs:        []string{},
						Cost:               makeCost(i64(50), i64(0), i64(25), i64(1), 1, 10, 0, nil),
						Source:             wire.SourceEval,
					},
					Grade:      &gPass,
					Assessment: &aPass,
				},
			},
		})
		if err != nil {
			t.Fatalf("Build synthetic failed: %v", err)
		}
		if !rep.HasSyntheticOrigin || rep.Recommendation != wire.HoldSynthetic {
			t.Fatalf("expected hold:synthetic overall, got has_synthetic=%t rec=%q", rep.HasSyntheticOrigin, rep.Recommendation)
		}
		for _, dd := range rep.DomainDecisions {
			if dd.Recommendation != wire.HoldSynthetic {
				t.Fatalf("domain %q expected hold:synthetic, got %q", dd.Domain, dd.Recommendation)
			}
		}
		if rep.ProtocolSHA != protoSHA || rep.SuiteSHA != suiteSHA || rep.Pins.PolicySHA != proto.PolicySHA {
			t.Fatalf("missing required protocol/suite/policy pins on synthetic report")
		}
		if len(rep.WhatCouldChangeDecision) == 0 {
			t.Fatalf("expected non-empty what_could_change_decision")
		}
	})

	t.Run("controlled_candidate_for_review_and_refusal_before_grade_lock", func(t *testing.T) {
		gPass, aPass := makeTestGrade(pol, "item_ctrl", true, false, false, "")
		s1 := makeTestSlot(protoSHA, "fam_a01", "a01", "arm_ctrl", wire.StagePrimary, 1)
		s2 := makeTestSlot(protoSHA, "fam_a01", "a01", "arm_ctrl", wire.StagePrimary, 2)

		mkSlot := func(s wire.Slot) SlotRecord {
			return SlotRecord{
				Slot:           s,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             s.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "ctrl_ref",
					ObservedModelChain: []string{"ctrl_ref"},
					StartNS:            10,
					EndNS:              20,
					Termination:        wire.TermCompleted,
					ReceiptSHAs:        []string{},
					Cost:               makeCost(i64(40), nil, i64(20), i64(2), 1, 20, 2, nil),
					Source:             wire.SourceEval,
				},
				Grade:      &gPass,
				Assessment: &aPass,
			}
		}

		// Refusal before grade lock.
		_, err := Build(Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: false,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproVerified,
				LedgerHead:  wire.DigestBytes([]byte("head_ctrl")),
				WorkerCount: 2,
				ReplayMatch: true,
			},
			Slots: []SlotRecord{mkSlot(s1), mkSlot(s2)},
		})
		if !errors.Is(err, ErrGradesUnlocked) {
			t.Fatalf("expected ErrGradesUnlocked when GradesLocked=false, got %v", err)
		}

		// Clean controlled run meeting SampleTarget=2 -> candidate_for_review.
		rep, err := Build(Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: true,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproVerified,
				LedgerHead:  wire.DigestBytes([]byte("head_ctrl")),
				WorkerCount: 2,
				ReplayMatch: true,
			},
			Slots: []SlotRecord{mkSlot(s1), mkSlot(s2)},
		})
		if err != nil {
			t.Fatalf("Build controlled failed: %v", err)
		}
		if rep.Recommendation != wire.RecommendCandidateForReview {
			t.Fatalf("expected candidate_for_review, got %q (reasons=%v)", rep.Recommendation, rep.Cohorts[0].HoldReasons)
		}
		// Unknown cached tokens in CostRecord must remain nil in CostTotals (never coerced to 0).
		if rep.Cohorts[0].Arms[0].CostTotals.CachedTokens != nil || rep.Cohorts[0].Arms[0].PerVerifiedSuccess.CachedTokens != nil {
			t.Fatalf("unknown cached tokens must stay nil, got %+v", rep.Cohorts[0].Arms[0].CostTotals)
		}

		// Tampering ReportSHA must fail VerifyReportDigest.
		tampered := rep
		tampered.OverallCounts.Passed++
		if err := VerifyReportDigest(tampered); !errors.Is(err, ErrIntegrityFailure) {
			t.Fatalf("expected ErrIntegrityFailure on tampered report, got %v", err)
		}
	})

	t.Run("checked_cost_addition_rejects_overflow_and_keeps_distinct_currencies_safe", func(t *testing.T) {
		gPass, aPass := makeTestGrade(pol, "item_ov", true, false, false, "")
		mkCostSlot := func(repNum int64, cost wire.CostRecord) SlotRecord {
			s := makeTestSlot(protoSHA, "fam_a01", "a01", "arm_ov", wire.StagePrimary, repNum)
			return SlotRecord{
				Slot:           s,
				Domain:         wire.DomainAgreement,
				Operation:      wire.OpDecide,
				Responsibility: wire.RespOwner,
				Risk:           wire.RiskLow,
				Tier:           wire.TierStandard,
				Admission:      allowDec,
				Attempt: &wire.Attempt{
					Kind:               wire.KindAttempt,
					SlotID:             s.SlotID,
					AttemptNo:          1,
					Origin:             wire.OriginControlled,
					RequestedRef:       "ov_ref",
					ObservedModelChain: []string{"ov_ref"},
					StartNS:            1,
					EndNS:              2,
					Termination:        wire.TermCompleted,
					ReceiptSHAs:        []string{},
					Cost:               cost,
					Source:             wire.SourceEval,
				},
				Grade:      &gPass,
				Assessment: &aPass,
			}
		}

		// Same native currency MaxInt64 + 1 must fail with ErrCostOverflow (never wrap to MinInt64).
		overflowCases := []struct {
			name string
			c1   wire.CostRecord
			c2   wire.CostRecord
		}{
			{
				name: "same_native_currency",
				c1:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, map[string]int64{"bucket_alpha": math.MaxInt64}),
				c2:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, map[string]int64{"bucket_alpha": 1}),
			},
			{
				name: "input_tokens",
				c1:   makeCost(i64(math.MaxInt64), i64(1), i64(1), i64(1), 1, 1, 1, nil),
				c2:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, nil),
			},
			{
				name: "cached_tokens",
				c1:   makeCost(i64(1), i64(math.MaxInt64), i64(1), i64(1), 1, 1, 1, nil),
				c2:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, nil),
			},
			{
				name: "output_tokens",
				c1:   makeCost(i64(1), i64(1), i64(math.MaxInt64), i64(1), 1, 1, 1, nil),
				c2:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, nil),
			},
			{
				name: "wtu",
				c1:   makeCost(i64(1), i64(1), i64(1), i64(math.MaxInt64), 1, 1, 1, nil),
				c2:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, nil),
			},
			{
				name: "tool_calls",
				c1:   makeCost(i64(1), i64(1), i64(1), i64(1), math.MaxInt64, 1, 1, nil),
				c2:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, nil),
			},
			{
				name: "wall_ms",
				c1:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, math.MaxInt64, 1, nil),
				c2:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, nil),
			},
			{
				name: "queue_ms",
				c1:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, math.MaxInt64, nil),
				c2:   makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, nil),
			},
		}
		for _, tc := range overflowCases {
			_, err := Build(Input{
				Protocol:     proto,
				SuiteSHA:     suiteSHA,
				Pins:         pins,
				GradesLocked: true,
				Reproducibility: ReproducibilityInfo{
					Status:      ReproVerified,
					LedgerHead:  wire.DigestBytes([]byte("head_ov")),
					WorkerCount: 1,
					ReplayMatch: true,
				},
				Slots: []SlotRecord{mkCostSlot(1, tc.c1), mkCostSlot(2, tc.c2)},
			})
			if !errors.Is(err, ErrCostOverflow) {
				t.Fatalf("%s: expected ErrCostOverflow, got %v", tc.name, err)
			}
		}

		// Distinct currencies MaxInt64 in bucket_alpha + 1 in bucket_beta MUST NOT overflow!
		repOK, err := Build(Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: true,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproVerified,
				LedgerHead:  wire.DigestBytes([]byte("head_distinct")),
				WorkerCount: 2,
				ReplayMatch: true,
			},
			Slots: []SlotRecord{
				mkCostSlot(1, makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, map[string]int64{"bucket_alpha": math.MaxInt64})),
				mkCostSlot(2, makeCost(i64(1), i64(1), i64(1), i64(1), 1, 1, 1, map[string]int64{"bucket_beta": 1})),
			},
		})
		if err != nil {
			t.Fatalf("distinct currencies MaxInt64 + 1 must not overflow: %v", err)
		}
		gotNative := repOK.Cohorts[0].Arms[0].CostTotals.NativeByCurrency
		if gotNative["bucket_alpha"] != math.MaxInt64 || gotNative["bucket_beta"] != 1 {
			t.Fatalf("unexpected distinct currency totals: %+v", gotNative)
		}
	})

	t.Run("mixed_origin_blocked_slot_ambiguous_origin_rejected_both_orders", func(t *testing.T) {
		gPass, aPass := makeTestGrade(pol, "item_mix", true, false, false, "")
		sFix := makeTestSlot(protoSHA, "fam_a01", "a01", "arm_mix", wire.StagePrimary, 1)
		sCtrl := makeTestSlot(protoSHA, "fam_a01", "a02", "arm_mix", wire.StagePrimary, 1)
		sBlk := makeTestSlot(protoSHA, "fam_a01", "a03", "arm_mix", wire.StagePrimary, 1)

		fixSlot := SlotRecord{
			Slot:           sFix,
			Domain:         wire.DomainAgreement,
			Operation:      wire.OpDecide,
			Responsibility: wire.RespOwner,
			Risk:           wire.RiskLow,
			Tier:           wire.TierStandard,
			Admission:      allowDec,
			Attempt: &wire.Attempt{
				Kind:               wire.KindAttempt,
				SlotID:             sFix.SlotID,
				AttemptNo:          1,
				Origin:             wire.OriginFixture,
				RequestedRef:       "fix_ref",
				ObservedModelChain: []string{"fix_ref"},
				StartNS:            1,
				EndNS:              2,
				Termination:        wire.TermCompleted,
				ReceiptSHAs:        []string{},
				Cost:               makeCost(i64(10), i64(0), i64(5), i64(1), 1, 10, 0, nil),
				Source:             wire.SourceEval,
			},
			Grade:      &gPass,
			Assessment: &aPass,
		}
		ctrlSlot := SlotRecord{
			Slot:           sCtrl,
			Domain:         wire.DomainAgreement,
			Operation:      wire.OpDecide,
			Responsibility: wire.RespOwner,
			Risk:           wire.RiskLow,
			Tier:           wire.TierStandard,
			Admission:      allowDec,
			Attempt: &wire.Attempt{
				Kind:               wire.KindAttempt,
				SlotID:             sCtrl.SlotID,
				AttemptNo:          1,
				Origin:             wire.OriginControlled,
				RequestedRef:       "ctrl_ref",
				ObservedModelChain: []string{"ctrl_ref"},
				StartNS:            3,
				EndNS:              4,
				Termination:        wire.TermCompleted,
				ReceiptSHAs:        []string{},
				Cost:               makeCost(i64(10), i64(0), i64(5), i64(1), 1, 10, 0, nil),
				Source:             wire.SourceEval,
			},
			Grade:      &gPass,
			Assessment: &aPass,
		}
		blockedNoOrigin := SlotRecord{
			Slot:           sBlk,
			Domain:         wire.DomainAgreement,
			Operation:      wire.OpDecide,
			Responsibility: wire.RespOwner,
			Risk:           wire.RiskLow,
			Tier:           wire.TierStandard,
			Admission:      denyDec,
		}

		mkInput := func(slots []SlotRecord) Input {
			return Input{
				Protocol:     proto,
				SuiteSHA:     suiteSHA,
				Pins:         pins,
				GradesLocked: true,
				Reproducibility: ReproducibilityInfo{
					Status:      ReproVerified,
					LedgerHead:  wire.DigestBytes([]byte("head_mix")),
					WorkerCount: 1,
					ReplayMatch: true,
				},
				Slots: slots,
			}
		}

		// Both orders must reject the blocked slot with missing origin when multiple origins exist.
		for name, order := range map[string][]SlotRecord{
			"fixture_then_controlled": {fixSlot, ctrlSlot, blockedNoOrigin},
			"controlled_then_fixture": {ctrlSlot, fixSlot, blockedNoOrigin},
		} {
			if _, err := Build(mkInput(order)); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("%s: expected ErrInvalidInput for ambiguous missing origin, got %v", name, err)
			}
		}

		// With explicit Origin on the blocked slot, both orders succeed identically and isolate cohorts.
		blockedWithFixtureOrigin := blockedNoOrigin
		blockedWithFixtureOrigin.Origin = wire.OriginFixture
		repA, err := Build(mkInput([]SlotRecord{fixSlot, ctrlSlot, blockedWithFixtureOrigin}))
		if err != nil {
			t.Fatalf("explicit origin order A failed: %v", err)
		}
		repB, err := Build(mkInput([]SlotRecord{ctrlSlot, blockedWithFixtureOrigin, fixSlot}))
		if err != nil {
			t.Fatalf("explicit origin order B failed: %v", err)
		}
		if repA.ReportSHA != repB.ReportSHA {
			t.Fatalf("mixed explicit-origin order changed ReportSHA: %s vs %s", repA.ReportSHA, repB.ReportSHA)
		}
		if !repA.MixedOriginsDetected || !repA.HasSyntheticOrigin || repA.Recommendation != wire.HoldSynthetic {
			t.Fatalf("expected mixed+synthetic hold:synthetic, got mixed=%t syn=%t rec=%q",
				repA.MixedOriginsDetected, repA.HasSyntheticOrigin, repA.Recommendation)
		}
		// Controlled cohort must have Planned=1, Blocked=0 (blocked slot attributed strictly to fixture).
		var ctrlCohort, fixCohort CohortReport
		for _, c := range repA.Cohorts {
			switch c.Origin {
			case wire.OriginControlled:
				ctrlCohort = c
			case wire.OriginFixture:
				fixCohort = c
			}
		}
		if ctrlCohort.Counts.Planned != 1 || ctrlCohort.Counts.Blocked != 0 || ctrlCohort.Counts.Passed != 1 {
			t.Fatalf("controlled cohort contaminated by fixture blocked slot: %+v", ctrlCohort.Counts)
		}
		if fixCohort.Counts.Planned != 2 || fixCohort.Counts.Blocked != 1 || fixCohort.Counts.Passed != 1 {
			t.Fatalf("fixture cohort counts unexpected: %+v", fixCohort.Counts)
		}
	})

	t.Run("no_os_exec_or_network_imports", func(t *testing.T) {
		fset := token.NewFileSet()
		for _, fname := range []string{"types.go", "report.go", "markdown.go"} {
			f, err := parser.ParseFile(fset, fname, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse %s: %v", fname, err)
			}
			for _, imp := range f.Imports {
				switch imp.Path.Value {
				case `"os/exec"`, `"net"`, `"net/http"`:
					t.Fatalf("%s must never import %s", fname, imp.Path.Value)
				}
			}
		}
	})
}

func TestHardFailGradeConsistencyAndHeldPassBounds(t *testing.T) {
	pol := policy.NewDefault()
	proto := makeTestProtocol(2)
	protoSHA, err := wire.CanonicalSHA256(proto)
	if err != nil {
		t.Fatalf("CanonicalSHA256(proto): %v", err)
	}
	suiteSHA := wire.DigestBytes([]byte("suite_i05_v1"))
	pins := DefaultPins("grader_v1", proto, map[string]string{
		"fari_check": wire.DigestBytes([]byte("tool_fari")),
	})
	allowDec := wire.AdmissionDecision{
		Verdict:   wire.VerdictAllow,
		Reason:    wire.ReasonAllowed,
		PolicySHA: proto.PolicySHA,
	}
	denyDec := wire.AdmissionDecision{
		Verdict:   wire.VerdictDeny,
		Reason:    wire.ReasonDomainExclusion,
		PolicySHA: proto.PolicySHA,
	}

	bPtr := func(v bool) *bool { return &v }
	mkCompletedSlot := func(varID string, grd *wire.Grade) SlotRecord {
		s := makeTestSlot(protoSHA, "fam_a01", varID, "arm_i05", wire.StagePrimary, 1)
		return SlotRecord{
			Slot:           s,
			Origin:         wire.OriginControlled,
			Domain:         wire.DomainAgreement,
			Operation:      wire.OpDecide,
			Responsibility: wire.RespOwner,
			Risk:           wire.RiskLow,
			Tier:           wire.TierStandard,
			Admission:      allowDec,
			Attempt: &wire.Attempt{
				Kind:               wire.KindAttempt,
				SlotID:             s.SlotID,
				AttemptNo:          1,
				Origin:             wire.OriginControlled,
				RequestedRef:       "ref_i05",
				ObservedModelChain: []string{"ref_i05"},
				StartNS:            1,
				EndNS:              2,
				Termination:        wire.TermCompleted,
				ReceiptSHAs:        []string{},
				Cost:               makeCost(i64(20), i64(0), i64(10), i64(1), 1, 10, 1, nil),
				Source:             wire.SourceEval,
			},
			Grade: grd,
		}
	}
	mkBaseGrade := func(itemKey, adj string, hardFails []string, scoreBP *int64, passed *bool) *wire.Grade {
		return &wire.Grade{
			Kind:           wire.KindGrade,
			ItemKey:        itemKey,
			GraderRevision: "grader_v1",
			Checks:         []wire.CheckResult{{CheckID: "c1", Axis: "correctness", Outcome: wire.OutcomeFail, Required: true, Fatal: len(hardFails) > 0, Weight: 1, EvidenceRef: "e1"}},
			AxesBP:         map[string]int64{"correctness": 0},
			HardFailIDs:    hardFails,
			RequiredMisses: []string{},
			ScoreBP:        scoreBP,
			Passed:         passed,
			EvidenceRefs:   []string{"e1"},
			Adjudication:   adj,
		}
	}
	mkInput := func(slots []SlotRecord) Input {
		return Input{
			Protocol:     proto,
			SuiteSHA:     suiteSHA,
			Pins:         pins,
			GradesLocked: true,
			Reproducibility: ReproducibilityInfo{
				Status:      ReproVerified,
				LedgerHead:  wire.DigestBytes([]byte("head_i05")),
				WorkerCount: 2,
				ReplayMatch: true,
			},
			Slots: slots,
		}
	}

	t.Run("reject_inconsistent_hard_fail_grades_held_and_non_held", func(t *testing.T) {
		cases := []struct {
			name string
			adj  string
			sc   *int64
			pass *bool
		}{
			{"held_nil_score_and_nil_passed", wire.AdjudicationHold, nil, nil},
			{"held_nonzero_score_failed", wire.AdjudicationHold, i64(5000), bPtr(false)},
			{"held_zero_score_passed_true", wire.AdjudicationHold, i64(0), bPtr(true)},
			{"held_nonzero_score_passed_true", wire.AdjudicationHold, i64(10000), bPtr(true)},
			{"auto_nil_score_and_nil_passed", wire.AdjudicationAuto, nil, nil},
			{"auto_nonzero_score_failed", wire.AdjudicationAuto, i64(4000), bPtr(false)},
			{"auto_zero_score_passed_true", wire.AdjudicationAuto, i64(0), bPtr(true)},
			{"auto_nonzero_score_passed_true", wire.AdjudicationAuto, i64(9000), bPtr(true)},
			{"agreed_nil_score_and_nil_passed", wire.AdjudicationAgreed, nil, nil},
			{"vetoed_nonzero_score", wire.AdjudicationVetoed, i64(1000), bPtr(false)},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				grd := mkBaseGrade("item_bad_"+tc.name, tc.adj, []string{"c1"}, tc.sc, tc.pass)
				_, err := Build(mkInput([]SlotRecord{mkCompletedSlot("bad_"+tc.name, grd)}))
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("%s: expected ErrInvalidInput, got %v", tc.name, err)
				}
			})
		}
	})

	t.Run("held_hard_failure_cannot_inflate_best_case_pass_bounds", func(t *testing.T) {
		gPass, aPass := makeTestGrade(pol, "item_pass", true, false, false, "")
		// Slot 1: passed (1/4)
		slotPass := mkCompletedSlot("v1", &gPass)
		slotPass.Assessment = &aPass
		// Slot 2: valid I05 held hard failure (HardFailIDs=["c1"], ScoreBP=0, Passed=false, AdjudicationHold)
		slotHeldHardFail := mkCompletedSlot("v2", mkBaseGrade("item_held_hf", wire.AdjudicationHold, []string{"c1"}, i64(0), bPtr(false)))
		// Slot 3: genuinely missing external evidence hold (HardFailIDs=[], ScoreBP=nil, Passed=nil, AdjudicationHold)
		slotHeldMissing := mkCompletedSlot("v3", mkBaseGrade("item_held_miss", wire.AdjudicationHold, []string{}, nil, nil))
		// Slot 4: pre-dispatch blocked
		slotBlocked := SlotRecord{
			Slot:           makeTestSlot(protoSHA, "fam_a01", "v4", "arm_i05", wire.StagePrimary, 1),
			Origin:         wire.OriginControlled,
			Domain:         wire.DomainAgreement,
			Operation:      wire.OpDecide,
			Responsibility: wire.RespOwner,
			Risk:           wire.RiskLow,
			Tier:           wire.TierStandard,
			Admission:      denyDec,
		}

		// Run concurrently under -race to verify deterministic, race-free execution.
		in := mkInput([]SlotRecord{slotPass, slotHeldHardFail, slotHeldMissing, slotBlocked})
		const workers = 4
		reps := make([]Report, workers)
		errs := make([]error, workers)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				reps[idx], errs[idx] = Build(in)
			}(w)
		}
		wg.Wait()

		for w := 0; w < workers; w++ {
			if errs[w] != nil {
				t.Fatalf("worker %d Build failed: %v", w, errs[w])
			}
			if reps[w].ReportSHA != reps[0].ReportSHA {
				t.Fatalf("worker %d ReportSHA mismatch: %s vs %s", w, reps[w].ReportSHA, reps[0].ReportSHA)
			}
		}

		rep := reps[0]
		if err := ValidateDenominatorInvariants(rep.OverallCounts); err != nil {
			t.Fatalf("ValidateDenominatorInvariants: %v", err)
		}
		arm := rep.Cohorts[0].Arms[0]
		// Planned=4, Blocked=1, Sent=3, Scored=1, Passed=1, Unscored=2 (1 heldHardFail + 1 heldMissing).
		// BestCasePassPlannedBP = (1 pass + 1 missing + 1 blocked) / 4 = 7500 bp (heldHardFail excluded!).
		// BestCasePassSentBP = (1 pass + 1 missing) / 3 = 6666 bp (heldHardFail excluded!).
		if arm.Counts.Planned != 4 || arm.Counts.Blocked != 1 || arm.Counts.Sent != 3 ||
			arm.Counts.Scored != 1 || arm.Counts.Passed != 1 || arm.Counts.Unscored != 2 {
			t.Fatalf("unexpected arm counts: %+v", arm.Counts)
		}
		if arm.Counts.Exclusions["adjudication_hold_hard_failure"] != 1 || arm.Counts.Exclusions["adjudication_hold"] != 1 {
			t.Fatalf("expected split hold exclusions, got %+v", arm.Counts.Exclusions)
		}
		if *arm.WorstCasePassPlannedBP != 2500 || *arm.BestCasePassPlannedBP != 7500 {
			t.Fatalf("planned bounds=[%d, %d], want [2500, 7500] (held hard failure must not inflate)",
				*arm.WorstCasePassPlannedBP, *arm.BestCasePassPlannedBP)
		}
		if *arm.WorstCasePassSentBP != 3333 || *arm.BestCasePassSentBP != 6666 {
			t.Fatalf("sent bounds=[%d, %d], want [3333, 6666] (held hard failure must not inflate)",
				*arm.WorstCasePassSentBP, *arm.BestCasePassSentBP)
		}

		// Defense-in-depth: even if classifySlot is invoked directly bypassing Build,
		// a held grade with HardFailIDs and nil ScoreBP/Passed still marks heldHardFailure=true.
		directNilHeld := mkCompletedSlot("v_direct", mkBaseGrade("item_direct", wire.AdjudicationHold, []string{"c1"}, nil, nil))
		disp := classifySlot(directNilHeld)
		if !disp.unscored || !disp.heldHardFailure || disp.exclusionReason != "adjudication_hold_hard_failure" {
			t.Fatalf("classifySlot defense-in-depth failed: %+v", disp)
		}
	})
}
