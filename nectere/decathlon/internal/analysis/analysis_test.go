package analysis_test

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/analysis"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/plan"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/report"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/pairs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/stats"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/uxpanel"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const testTimestampNS int64 = 1735315200000000000

func makeProtocol(t *testing.T, sampleTarget int64, contrasts []string) (wire.Protocol, string) {
	t.Helper()
	if contrasts == nil {
		contrasts = []string{}
	}
	p := wire.Protocol{
		Kind:                  wire.KindProtocol,
		ID:                    "proto_analysis_v1",
		Suite:                 "q0",
		SourceRevision:        "0232e5e2d65d3bf88162e9ce53f4a7241eaa7ab0",
		SourceDigest:          wire.DigestBytes([]byte("source-v1")),
		SplitRegistry:         map[string]string{"fam_1": wire.SplitConfirmation},
		TreatmentRosterDigest: wire.DigestBytes([]byte("roster-v1")),
		IdentityRevision:      "id_v1",
		PolicyRevision:        "pol_v1",
		PolicySHA:             policy.PolicySourceSHA256(),
		Tools:                 []string{"fari_check"},
		ModelEffortPolicy:     "fixed_neutral",
		CostUnits:             []string{"fixture_tokens"},
		Hypotheses:            []string{"h1"},
		Contrasts:             contrasts,
		Thresholds:            map[string]int64{"pass_bp": wire.PassThresholdBP},
		StoppingRules:         []string{"fixed_n"},
		SampleTarget:          sampleTarget,
		RandomizationSeed:     41,
		GraderVersion:         "grader_v1",
		FreezeTimeUnixNS:      testTimestampNS,
		Approvers:             []string{"approver_1"},
	}
	sha, err := wire.CanonicalSHA256(p)
	if err != nil {
		t.Fatalf("protocol sha: %v", err)
	}
	return p, sha
}

func makeRepro(verified bool) report.ReproducibilityInfo {
	st := report.ReproUnverified
	if verified {
		st = report.ReproVerified
	}
	return report.ReproducibilityInfo{
		Status:       st,
		LedgerHead:   wire.DigestBytes([]byte("ledger-head-v1")),
		WorkerCount:  2,
		ReplayMatch:  verified,
		OriginPolicy: "strict_single_origin",
	}
}

func makeSlotRecord(
	t *testing.T,
	proto wire.Protocol,
	protoSHA, famID, domain, tier, armID, origin, resolvedRef, effort string,
	replicate int64,
	scoreBP *int64,
	passed *bool,
) report.SlotRecord {
	t.Helper()
	pktSHA := wire.DigestBytes([]byte("pkt:" + famID))
	pk, err := wire.ComputePairKey(wire.PairKeyInput{
		ProtocolSHA: protoSHA,
		FamilyID:    famID,
		VariantID:   "v1",
		Condition:   wire.ConditionBase,
		PacketSHA:   pktSHA,
		Replicate:   replicate,
	})
	if err != nil {
		t.Fatalf("pair key: %v", err)
	}
	sid, err := wire.ComputeSlotID(wire.SlotKeyInput{
		PairKey: pk,
		ArmID:   armID,
		Stage:   wire.StagePrimary,
	})
	if err != nil {
		t.Fatalf("slot id: %v", err)
	}
	slot := wire.Slot{
		Kind:          wire.KindSlot,
		ProtocolSHA:   protoSHA,
		CaseID:        famID,
		FamilyID:      famID,
		VariantID:     "v1",
		Condition:     wire.ConditionBase,
		ArmID:         armID,
		Replicate:     replicate,
		Stage:         wire.StagePrimary,
		PacketSHA:     pktSHA,
		StageInputSHA: pktSHA,
		PairKey:       pk,
		SlotID:        sid,
		LimitID:       "lim_std",
		Source:        wire.SourceEval,
	}
	inTok, outTok := int64(100), int64(50)
	att := &wire.Attempt{
		Kind:               wire.KindAttempt,
		SlotID:             sid,
		AttemptNo:          1,
		Origin:             origin,
		RequestedRef:       "canary_req_" + resolvedRef,
		ResolvedRef:        resolvedRef,
		Effort:             effort,
		ObservedModelChain: []string{resolvedRef},
		IdentityEvidence:   "canary_evidence_" + resolvedRef,
		ClaimID:            "claim_" + sid[:8],
		Generation:         1,
		StartNS:            testTimestampNS,
		EndNS:              testTimestampNS + 1_000_000,
		Termination:        wire.TermCompleted,
		SubmissionSHA:      wire.DigestBytes([]byte("sub:" + sid)),
		ReceiptSHAs:        []string{},
		Cost: wire.CostRecord{
			InputTokens:  &inTok,
			OutputTokens: &outTok,
			ToolCalls:    0,
			WallMS:       10,
			QueueMS:      1,
			NativeUnits:  map[string]int64{"fixture_tokens": 150},
		},
		Mixed:  false,
		Source: wire.SourceEval,
	}
	outcome := wire.OutcomePass
	if passed != nil && !*passed {
		outcome = wire.OutcomeFail
	}
	var grd *wire.Grade
	if scoreBP != nil || passed != nil {
		sc := int64(0)
		if scoreBP != nil {
			sc = *scoreBP
		}
		grd = &wire.Grade{
			Kind:             wire.KindGrade,
			ItemKey:          "item_" + sid[:12],
			GraderRevision:   "grader_v1",
			Checks:           []wire.CheckResult{{CheckID: "chk_main", Axis: "main", Outcome: outcome, Required: true, Fatal: false, Weight: 1, EvidenceRef: "ev_1"}},
			AxesBP:           map[string]int64{"main": sc},
			HardFailIDs:      []string{},
			RequiredMisses:   []string{},
			SupportedClaims:  0,
			RefutedClaims:    0,
			UnresolvedClaims: 0,
			ScoreBP:          scoreBP,
			Passed:           passed,
			EvidenceRefs:     []string{"ev_1"},
			Adjudication:     wire.AdjudicationAuto,
		}
	}
	return report.SlotRecord{
		Slot:           slot,
		Origin:         origin,
		Domain:         domain,
		Operation:      wire.OpRead,
		Responsibility: wire.RespContributor,
		Risk:           wire.RiskLow,
		Tier:           tier,
		Admission: wire.AdmissionDecision{
			Verdict:     wire.VerdictAllow,
			Reason:      wire.ReasonAllowed,
			PolicySHA:   proto.PolicySHA,
			Obligations: []string{},
		},
		Attempt: att,
		Grade:   grd,
	}
}

func makeWinningInput(t *testing.T, nRoots int, origin string, resamples int) analysis.Input {
	t.Helper()
	proto, protoSHA := makeProtocol(t, int64(nRoots*2), []string{"c_main"})
	hi, lo := int64(10000), int64(0)
	tr, fa := true, false
	slots := make([]report.SlotRecord, 0, nRoots*2)
	for i := 1; i <= nRoots; i++ {
		dom := wire.DomainGraph
		if i%2 == 0 {
			dom = wire.DomainSystems
		}
		fam := fmt.Sprintf("fam_%02d", i)
		sT := makeSlotRecord(t, proto, protoSHA, fam, dom, wire.TierStandard, "arm_treat", origin, "secret_ckpt_alpha", "effort_high", 1, &hi, &tr)
		sB := makeSlotRecord(t, proto, protoSHA, fam, dom, wire.TierStandard, "arm_base", origin, "secret_ckpt_beta", "effort_high", 1, &lo, &fa)
		slots = append(slots, sT, sB)
	}
	return analysis.Input{
		ReportInput: report.Input{
			Protocol:        proto,
			SuiteSHA:        wire.DigestBytes([]byte("suite-v1")),
			Pins:            report.DefaultPins("grader_v1", proto, map[string]string{}),
			Reproducibility: makeRepro(true),
			GradesLocked:    true,
			Slots:           slots,
			TrustExtraByArm: map[string]report.TrustSupplementary{},
		},
		Contrasts: []pairs.Contrast{{
			ID:           "c_main",
			TreatmentArm: "arm_treat",
			BaselineArm:  "arm_base",
			Stage:        wire.StagePrimary,
			Direction:    pairs.DirectionHigherIsBetter,
			Metric:       pairs.MetricScoreBP,
		}},
		Config: analysis.Config{
			Stats: stats.ContrastConfig{
				Bootstrap: stats.BootstrapConfig{Resamples: resamples},
			},
		},
	}
}

func TestNeutralAnalysis(t *testing.T) {
	t.Run("controlled_candidate_for_review_and_determinism", func(t *testing.T) {
		in := makeWinningInput(t, 6, wire.OriginControlled, 400)
		origFirstID := in.ReportInput.Slots[0].Slot.SlotID

		rep, err := analysis.Build(in)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if rep.Recommendation != wire.RecommendCandidateForReview {
			t.Fatalf("rec = %q, want %q (holds=%v)", rep.Recommendation, wire.RecommendCandidateForReview, rep.HoldReasons)
		}
		if len(rep.Intervals) != 1 || len(rep.Intervals[0].Contrasts) != 1 {
			t.Fatalf("unexpected intervals shape: %+v", rep.Intervals)
		}
		ct := rep.Intervals[0].Contrasts[0]
		if !ct.HasWinner || ct.WinnerArm != "arm_treat" || ct.ScoredRoots != 6 || ct.Overall.Wins != 6 {
			t.Fatalf("unexpected contrast result: %+v", ct)
		}
		if rep.Integrity.ZeroEventIntegrityBound == nil || rep.Integrity.ZeroEventIntegrityBound.Trials != 12 {
			t.Fatalf("expected zero-event integrity bound over 12 sent slots, got %+v", rep.Integrity.ZeroEventIntegrityBound)
		}
		if len(rep.BaseReport.Cohorts) != 1 || len(rep.BaseReport.Cohorts[0].PairedEffects) != 2 {
			t.Fatalf("expected 2 per-domain paired effects on base report, got %+v", rep.BaseReport.Cohorts)
		}
		if err := analysis.VerifyAgainstInput(rep, in); err != nil {
			t.Fatalf("VerifyAgainstInput: %v", err)
		}

		raw, err := analysis.MarshalCanonicalJSON(rep)
		if err != nil {
			t.Fatalf("MarshalCanonicalJSON: %v", err)
		}
		md, err := analysis.RenderMarkdown(rep)
		if err != nil {
			t.Fatalf("RenderMarkdown: %v", err)
		}
		for _, secret := range []string{"secret_ckpt_alpha", "secret_ckpt_beta", "canary_req_", "canary_evidence_", "effort_high"} {
			if bytes.Contains(raw, []byte(secret)) || strings.Contains(md, secret) {
				t.Fatalf("restricted identity string %q leaked into neutral output", secret)
			}
		}

		// Order-independence and zero mutation of caller slice.
		if in.ReportInput.Slots[0].Slot.SlotID != origFirstID {
			t.Fatalf("Build mutated caller Slots slice")
		}
		rev := in
		rev.ReportInput.Slots = slices.Clone(in.ReportInput.Slots)
		slices.Reverse(rev.ReportInput.Slots)
		rep2, err := analysis.Build(rev)
		if err != nil {
			t.Fatalf("Build reversed: %v", err)
		}
		if rep2.AnalysisSHA != rep.AnalysisSHA {
			t.Fatalf("order-dependent AnalysisSHA: %s != %s", rep2.AnalysisSHA, rep.AnalysisSHA)
		}

		// ExpectedBaseReportSHA verification passes without mutating PairedEffects.
		baseOnly, err := report.Build(in.ReportInput)
		if err != nil {
			t.Fatalf("report.Build: %v", err)
		}
		inExp := in
		inExp.ExpectedBaseReportSHA = baseOnly.ReportSHA
		repExp, err := analysis.Build(inExp)
		if err != nil || repExp.BaseReportSHA != baseOnly.ReportSHA {
			t.Fatalf("ExpectedBaseReportSHA failed: err=%v got=%s want=%s", err, repExp.BaseReportSHA, baseOnly.ReportSHA)
		}
		inExp.ExpectedBaseReportSHA = wire.DigestBytes([]byte("wrong-base"))
		if _, err := analysis.Build(inExp); !errors.Is(err, analysis.ErrIntegrityMismatch) {
			t.Fatalf("wrong ExpectedBaseReportSHA got err=%v, want ErrIntegrityMismatch", err)
		}
	})

	t.Run("synthetic_and_non_controlled_hold", func(t *testing.T) {
		fix := makeWinningInput(t, 6, wire.OriginFixture, 200)
		rep, err := analysis.Build(fix)
		if err != nil {
			t.Fatalf("fixture Build: %v", err)
		}
		if rep.Recommendation != wire.HoldSynthetic || rep.Intervals[0].Contrasts[0].HasWinner {
			t.Fatalf("fixture must hold:synthetic without winner, got rec=%q winner=%v", rep.Recommendation, rep.Intervals[0].Contrasts[0].HasWinner)
		}

		hist := makeWinningInput(t, 6, wire.OriginHistorical, 200)
		repH, err := analysis.Build(hist)
		if err != nil {
			t.Fatalf("historical Build: %v", err)
		}
		if repH.Recommendation != wire.RecommendHold || !slices.Contains(repH.HoldReasons, analysis.ReasonNonControlledOrigin) || repH.Intervals[0].Contrasts[0].HasWinner {
			t.Fatalf("historical must hold, got rec=%q reasons=%v", repH.Recommendation, repH.HoldReasons)
		}
	})

	t.Run("zero_coverage_and_min_coverage_hold", func(t *testing.T) {
		in := makeWinningInput(t, 6, wire.OriginControlled, 200)
		in.ReportInput.Slots = []report.SlotRecord{}
		rep, err := analysis.Build(in)
		if err != nil {
			t.Fatalf("empty slots Build: %v", err)
		}
		if rep.Recommendation != wire.RecommendHold || !rep.Coverage.ZeroCoverage || !slices.Contains(rep.HoldReasons, analysis.ReasonZeroCoverage) {
			t.Fatalf("empty slots must hold zero_coverage, got rec=%q cov=%+v reasons=%v", rep.Recommendation, rep.Coverage, rep.HoldReasons)
		}

		// All slots blocked -> Planned=12, Scored=0 -> zero coverage hold.
		blk := makeWinningInput(t, 6, wire.OriginControlled, 200)
		for i := range blk.ReportInput.Slots {
			blk.ReportInput.Slots[i].Admission.Verdict = wire.VerdictHold
			blk.ReportInput.Slots[i].Admission.Reason = wire.ReasonUnresolvedFacts
			blk.ReportInput.Slots[i].Attempt = nil
			blk.ReportInput.Slots[i].Grade = nil
		}
		repB, err := analysis.Build(blk)
		if err != nil {
			t.Fatalf("all blocked Build: %v", err)
		}
		if repB.Recommendation != wire.RecommendHold || !repB.Coverage.ZeroCoverage || !slices.Contains(repB.HoldReasons, analysis.ReasonContrastZeroCoverage) {
			t.Fatalf("all blocked must hold zero_coverage, got rec=%q reasons=%v", repB.Recommendation, repB.HoldReasons)
		}

		// Domain zero coverage: block all graph slots while systems stays scored.
		domZ := makeWinningInput(t, 6, wire.OriginControlled, 200)
		for i := range domZ.ReportInput.Slots {
			if domZ.ReportInput.Slots[i].Domain == wire.DomainGraph {
				domZ.ReportInput.Slots[i].Admission.Verdict = wire.VerdictHold
				domZ.ReportInput.Slots[i].Admission.Reason = wire.ReasonUnavailable
				domZ.ReportInput.Slots[i].Attempt = nil
				domZ.ReportInput.Slots[i].Grade = nil
			}
		}
		repDZ, err := analysis.Build(domZ)
		if err != nil {
			t.Fatalf("domain zero Build: %v", err)
		}
		if repDZ.Recommendation != wire.RecommendHold || !slices.Contains(repDZ.HoldReasons, analysis.ReasonDomainZeroCoverage) {
			t.Fatalf("domain zero must hold, got rec=%q reasons=%v", repDZ.Recommendation, repDZ.HoldReasons)
		}

		// MinCoverageBP threshold.
		minC := makeWinningInput(t, 6, wire.OriginControlled, 200)
		minC.Config.MinCoverageBP = 9500
		minC.ReportInput.Slots[0].Attempt = nil
		minC.ReportInput.Slots[0].Grade = nil
		minC.ReportInput.Slots[1].Attempt = nil
		minC.ReportInput.Slots[1].Grade = nil
		repMC, err := analysis.Build(minC)
		if err != nil {
			t.Fatalf("min coverage Build: %v", err)
		}
		if !repMC.Coverage.BelowMinCoverage || !slices.Contains(repMC.HoldReasons, analysis.ReasonBelowMinCoverage) {
			t.Fatalf("expected below_min_coverage, got cov=%+v reasons=%v", repMC.Coverage, repMC.HoldReasons)
		}
	})

	t.Run("hidden_mixture_holds", func(t *testing.T) {
		// Away-and-back unflagged model switch (Attempt.Mixed=false, final label matches).
		in := makeWinningInput(t, 6, wire.OriginControlled, 200)
		in.ReportInput.Slots[0].Attempt.ObservedModelChain = []string{"secret_ckpt_alpha", "secret_ckpt_gamma", "secret_ckpt_alpha"}
		in.ReportInput.Slots[0].Attempt.Mixed = false
		rep, err := analysis.Build(in)
		if err != nil {
			t.Fatalf("unflagged mixed chain Build: %v", err)
		}
		if rep.Recommendation != wire.RecommendHold || !rep.Integrity.HiddenMixtureDetected || rep.Integrity.UnflaggedMixedChains != 1 || rep.Intervals[0].Contrasts[0].HasWinner {
			t.Fatalf("away-and-back must hold hidden_mixture, got rec=%q integ=%+v", rep.Recommendation, rep.Integrity)
		}

		// ResolvedRef vs ObservedModelChain mismatch.
		mm := makeWinningInput(t, 6, wire.OriginControlled, 200)
		mm.ReportInput.Slots[0].Attempt.ObservedModelChain = []string{"secret_ckpt_other"}
		repMM, err := analysis.Build(mm)
		if err != nil || repMM.Integrity.IdentityMismatches != 1 || !slices.Contains(repMM.HoldReasons, analysis.ReasonIdentityMismatch) {
			t.Fatalf("identity mismatch failed: err=%v integ=%+v reasons=%v", err, repMM.Integrity, repMM.HoldReasons)
		}

		// Empty ObservedModelChain on completed attempt.
		emp := makeWinningInput(t, 6, wire.OriginControlled, 200)
		emp.ReportInput.Slots[0].Attempt.ObservedModelChain = []string{}
		repE, err := analysis.Build(emp)
		if err != nil || repE.Integrity.EmptyIdentityChains != 1 || !slices.Contains(repE.HoldReasons, analysis.ReasonEmptyIdentityChain) {
			t.Fatalf("empty chain failed: err=%v integ=%+v reasons=%v", err, repE.Integrity, repE.HoldReasons)
		}

		// Cross-slot arm identity drift (never leaks raw ref names).
		drift := makeWinningInput(t, 6, wire.OriginControlled, 200)
		drift.ReportInput.Slots[0].Attempt.ResolvedRef = "secret_ckpt_drift"
		drift.ReportInput.Slots[0].Attempt.ObservedModelChain = []string{"secret_ckpt_drift"}
		repD, err := analysis.Build(drift)
		if err != nil || repD.Integrity.ArmIdentityMixtures != 1 || !slices.Contains(repD.HoldReasons, analysis.ReasonArmIdentityMixture) {
			t.Fatalf("arm identity drift failed: err=%v integ=%+v reasons=%v", err, repD.Integrity, repD.HoldReasons)
		}
		rawD, _ := analysis.MarshalCanonicalJSON(repD)
		if bytes.Contains(rawD, []byte("secret_ckpt_drift")) {
			t.Fatalf("drift ref leaked into JSON")
		}

		// AllowHeterogeneousArms opts out of cross-slot arm drift only (not intra-attempt mix).
		drift.Config.AllowHeterogeneousArms = true
		repAllow, err := analysis.Build(drift)
		if err != nil || repAllow.Integrity.HiddenMixtureDetected {
			t.Fatalf("AllowHeterogeneousArms should suppress cross-slot arm drift: err=%v integ=%+v", err, repAllow.Integrity)
		}

		// Cross-slot effort drift.
		eff := makeWinningInput(t, 6, wire.OriginControlled, 200)
		eff.ReportInput.Slots[0].Attempt.Effort = "effort_low"
		repEff, err := analysis.Build(eff)
		if err != nil || repEff.Integrity.ArmEffortMixtures != 1 || !slices.Contains(repEff.HoldReasons, analysis.ReasonArmEffortMixture) {
			t.Fatalf("effort drift failed: err=%v integ=%+v reasons=%v", err, repEff.Integrity, repEff.HoldReasons)
		}

		// Mixed origins (fixture + controlled) -> separate cohorts, hold:synthetic.
		mixO := makeWinningInput(t, 6, wire.OriginControlled, 200)
		mixO.ReportInput.Slots[0].Origin = wire.OriginFixture
		mixO.ReportInput.Slots[0].Attempt.Origin = wire.OriginFixture
		repMO, err := analysis.Build(mixO)
		if err != nil || repMO.Recommendation != wire.HoldSynthetic || !repMO.Integrity.MixedOrigins || len(repMO.Intervals) != 2 {
			t.Fatalf("mixed origins failed: err=%v rec=%q intervals=%d", err, repMO.Recommendation, len(repMO.Intervals))
		}
	})

	t.Run("asymmetric_exclusions_and_simpsons_masking", func(t *testing.T) {
		// Single treatment-only exclusion.
		in := makeWinningInput(t, 6, wire.OriginControlled, 200)
		in.ReportInput.Slots[0].Attempt = nil
		in.ReportInput.Slots[0].Grade = nil
		rep, err := analysis.Build(in)
		if err != nil {
			t.Fatalf("asymmetric Build: %v", err)
		}
		if rep.Recommendation != wire.RecommendHold || !rep.Exclusions.Asymmetric || !rep.Exclusions.PairUnbalanced || rep.Intervals[0].Contrasts[0].HasWinner {
			t.Fatalf("expected asymmetric hold, got rec=%q excl=%+v", rep.Recommendation, rep.Exclusions)
		}

		// Simpson's masking: arm_treat drops 1 in graph (fam_01), arm_base drops 1 in systems (fam_02).
		simp := makeWinningInput(t, 6, wire.OriginControlled, 200)
		simp.ReportInput.Slots[0].Attempt = nil // fam_01 graph arm_treat
		simp.ReportInput.Slots[0].Grade = nil
		simp.ReportInput.Slots[3].Attempt = nil // fam_02 systems arm_base
		simp.ReportInput.Slots[3].Grade = nil
		repS, err := analysis.Build(simp)
		if err != nil {
			t.Fatalf("simpson Build: %v", err)
		}
		if repS.Exclusions.CohortArmSkewBP == nil || *repS.Exclusions.CohortArmSkewBP != 0 {
			t.Fatalf("expected overall cohort skew 0, got %+v", repS.Exclusions.CohortArmSkewBP)
		}
		if !repS.Exclusions.ExactDomainAsymmetry || !repS.Exclusions.PairUnbalanced || !slices.Contains(repS.HoldReasons, analysis.ReasonDomainExclusionSkew) {
			t.Fatalf("Simpson-masked asymmetry must still trigger hold: excl=%+v reasons=%v", repS.Exclusions, repS.HoldReasons)
		}

		// Sub-1-bp exact rational asymmetry.
		r1, err := analysis.RatioBPFloor(1, 100000)
		r2, err2 := analysis.RatioBPFloor(0, 100000)
		eq, err3 := analysis.RatiosEqualExact(1, 100000, 0, 100000)
		if err != nil || err2 != nil || err3 != nil || *r1 != 0 || *r2 != 0 || eq {
			t.Fatalf("sub-1bp exact check failed: r1=%v r2=%v eq=%v", r1, r2, eq)
		}
	})

	t.Run("holm_multiplicity_sparse_and_lower_is_better", func(t *testing.T) {
		// 2 contrasts each 6-0 -> raw p=0.03125, Holm adj=0.0625 > 0.05 -> hold.
		proto, protoSHA := makeProtocol(t, 12, []string{"c_1", "c_2"})
		hi, lo := int64(10000), int64(0)
		tr, fa := true, false
		var slots []report.SlotRecord
		for i := 1; i <= 6; i++ {
			fam := fmt.Sprintf("fam_%02d", i)
			slots = append(slots,
				makeSlotRecord(t, proto, protoSHA, fam, wire.DomainGraph, wire.TierStandard, "arm_t1", wire.OriginControlled, "r_t1", "h", 1, &hi, &tr),
				makeSlotRecord(t, proto, protoSHA, fam, wire.DomainGraph, wire.TierStandard, "arm_t2", wire.OriginControlled, "r_t2", "h", 1, &hi, &tr),
				makeSlotRecord(t, proto, protoSHA, fam, wire.DomainGraph, wire.TierStandard, "arm_b", wire.OriginControlled, "r_b", "h", 1, &lo, &fa),
			)
		}
		// Add a sibling control pair and confirm exclusion from paired denominators.
		sibT := makeSlotRecord(t, proto, protoSHA, "fam_01", wire.DomainGraph, wire.TierStandard, "arm_t1", wire.OriginControlled, "r_t1", "h", 2, &lo, &fa)
		sibB := makeSlotRecord(t, proto, protoSHA, "fam_01", wire.DomainGraph, wire.TierStandard, "arm_b", wire.OriginControlled, "r_b", "h", 2, &hi, &tr)
		slots = append(slots, sibT, sibB)
		in := analysis.Input{
			ReportInput: report.Input{
				Protocol:        proto,
				SuiteSHA:        wire.DigestBytes([]byte("suite")),
				Pins:            report.DefaultPins("grader_v1", proto, map[string]string{}),
				Reproducibility: makeRepro(true),
				GradesLocked:    true,
				Slots:           slots,
				TrustExtraByArm: map[string]report.TrustSupplementary{},
			},
			SlotMeta: map[string]analysis.SlotExtension{
				sibT.Slot.SlotID: {IsSiblingControl: true},
				sibB.Slot.SlotID: {IsSiblingControl: true},
			},
			Contrasts: []pairs.Contrast{
				{ID: "c_2", TreatmentArm: "arm_t2", BaselineArm: "arm_b", Stage: wire.StagePrimary, Direction: pairs.DirectionHigherIsBetter, Metric: pairs.MetricScoreBP},
				{ID: "c_1", TreatmentArm: "arm_t1", BaselineArm: "arm_b", Stage: wire.StagePrimary, Direction: pairs.DirectionHigherIsBetter, Metric: pairs.MetricScoreBP},
			},
			Config: analysis.Config{Stats: stats.ContrastConfig{Bootstrap: stats.BootstrapConfig{Resamples: 300}}},
		}
		rep, err := analysis.Build(in)
		if err != nil {
			t.Fatalf("holm Build: %v", err)
		}
		if rep.Recommendation != wire.RecommendHold || !slices.Contains(rep.HoldReasons, analysis.ReasonContrastMultiplicity) {
			t.Fatalf("expected Holm hold, got rec=%q reasons=%v", rep.Recommendation, rep.HoldReasons)
		}
		if rep.Intervals[0].Contrasts[0].SiblingControlsExcluded != 2 {
			t.Fatalf("sibling controls excluded = %d, want 2", rep.Intervals[0].Contrasts[0].SiblingControlsExcluded)
		}
		for _, dr := range rep.DomainDecisions {
			if dr.Recommendation != wire.RecommendHold ||
				slices.Contains(dr.Reasons, "controlled_thresholds_met_pending_human_review") ||
				!slices.Contains(dr.Reasons, analysis.ReasonContrastMultiplicity) {
				t.Fatalf("held Holm domain decision contradictory: %+v", dr)
			}
		}

		// Truncated contrast list (dropping c_1 to shrink Holm family from 2 to 1) must be rejected.
		trunc := in
		trunc.Contrasts = in.Contrasts[:1]
		if _, err := analysis.Build(trunc); !errors.Is(err, analysis.ErrInvalidInput) || !strings.Contains(err.Error(), "missing predeclared") {
			t.Fatalf("truncated contrasts should fail closed, got err=%v", err)
		}
		// Nil and empty contrast lists when protocol declares contrasts must also be rejected.
		nilC := in
		nilC.Contrasts = nil
		if _, err := analysis.Build(nilC); !errors.Is(err, analysis.ErrInvalidInput) || !strings.Contains(err.Error(), "missing predeclared") {
			t.Fatalf("nil contrasts with declared protocol contrasts should fail closed, got err=%v", err)
		}
		emptyC := in
		emptyC.Contrasts = []pairs.Contrast{}
		if _, err := analysis.Build(emptyC); !errors.Is(err, analysis.ErrInvalidInput) {
			t.Fatalf("empty contrasts with declared protocol contrasts should fail closed, got err=%v", err)
		}
		// Duplicate ID in protocol.contrasts must be rejected.
		dupDeclProto, _ := makeProtocol(t, 2, []string{"c_1", "c_1"})
		dupDecl := in
		dupDecl.ReportInput.Protocol = dupDeclProto
		dupDecl.ReportInput.Slots = []report.SlotRecord{}
		dupDecl.SlotMeta = nil
		if _, err := analysis.Build(dupDecl); !errors.Is(err, analysis.ErrDuplicateID) {
			t.Fatalf("duplicate protocol.contrasts should fail closed, got err=%v", err)
		}
		// Two declared contrasts both supplied, where c_2 has 0 matching slots: Holm keeps m=2,
		// zero-coverage holds overall and suppresses winners on c_1 as well.
		proto7, proto7SHA := makeProtocol(t, 14, []string{"c_1", "c_2"})
		var slots7 []report.SlotRecord
		for i := 1; i <= 7; i++ {
			fam := fmt.Sprintf("fam_%02d", i)
			slots7 = append(slots7,
				makeSlotRecord(t, proto7, proto7SHA, fam, wire.DomainGraph, wire.TierStandard, "arm_t1", wire.OriginControlled, "r_t1", "h", 1, &hi, &tr),
				makeSlotRecord(t, proto7, proto7SHA, fam, wire.DomainGraph, wire.TierStandard, "arm_b", wire.OriginControlled, "r_b", "h", 1, &lo, &fa),
			)
		}
		repZeroC2, err := analysis.Build(analysis.Input{
			ReportInput: report.Input{
				Protocol:        proto7,
				SuiteSHA:        wire.DigestBytes([]byte("suite")),
				Pins:            report.DefaultPins("grader_v1", proto7, map[string]string{}),
				Reproducibility: makeRepro(true),
				GradesLocked:    true,
				Slots:           slots7,
				TrustExtraByArm: map[string]report.TrustSupplementary{},
			},
			Contrasts: []pairs.Contrast{
				{ID: "c_1", TreatmentArm: "arm_t1", BaselineArm: "arm_b", Stage: wire.StagePrimary, Direction: pairs.DirectionHigherIsBetter, Metric: pairs.MetricScoreBP},
				{ID: "c_2", TreatmentArm: "arm_t2", BaselineArm: "arm_b", Stage: wire.StagePrimary, Direction: pairs.DirectionHigherIsBetter, Metric: pairs.MetricScoreBP},
			},
			Config: analysis.Config{Stats: stats.ContrastConfig{Bootstrap: stats.BootstrapConfig{Resamples: 300}}},
		})
		if err != nil {
			t.Fatalf("zero c_2 Build: %v", err)
		}
		if repZeroC2.Recommendation != wire.RecommendHold || repZeroC2.Intervals[0].Holm.Count != 2 ||
			!slices.Contains(repZeroC2.HoldReasons, analysis.ReasonContrastZeroCoverage) ||
			repZeroC2.Intervals[0].Contrasts[0].HasWinner || repZeroC2.Intervals[0].Contrasts[1].HasWinner {
			t.Fatalf("zero-slot second contrast must hold and block all winners: rec=%q holm=%d reasons=%v cts=%+v",
				repZeroC2.Recommendation, repZeroC2.Intervals[0].Holm.Count, repZeroC2.HoldReasons, repZeroC2.Intervals[0].Contrasts)
		}

		// Sparse: 5 roots -> collect_more.
		sp := makeWinningInput(t, 5, wire.OriginControlled, 200)
		repSP, err := analysis.Build(sp)
		if err != nil || repSP.Recommendation != wire.RecommendCollectMore || !slices.Contains(repSP.HoldReasons, analysis.ReasonContrastSparse) {
			t.Fatalf("sparse 5 roots failed: err=%v rec=%q reasons=%v", err, repSP.Recommendation, repSP.HoldReasons)
		}
		for _, dr := range repSP.DomainDecisions {
			if dr.Recommendation != wire.RecommendCollectMore ||
				slices.Contains(dr.Reasons, "controlled_thresholds_met_pending_human_review") ||
				!slices.Contains(dr.Reasons, analysis.ReasonContrastSparse) {
				t.Fatalf("sparse collect_more domain decision contradictory: %+v", dr)
			}
		}

		// Lower-is-better orientation: flip scores so arm_treat=0 beats arm_base=10000.
		lib := makeWinningInput(t, 6, wire.OriginControlled, 400)
		lib.Contrasts[0].Direction = pairs.DirectionLowerIsBetter
		for i := range lib.ReportInput.Slots {
			sr := &lib.ReportInput.Slots[i]
			if sr.Slot.ArmID == "arm_treat" {
				sr.Grade.ScoreBP = &lo
				sr.Grade.Passed = &fa
				sr.Grade.AxesBP["main"] = 0
				sr.Grade.Checks[0].Outcome = wire.OutcomeFail
			} else {
				sr.Grade.ScoreBP = &hi
				sr.Grade.Passed = &tr
				sr.Grade.AxesBP["main"] = 10000
				sr.Grade.Checks[0].Outcome = wire.OutcomePass
			}
		}
		repLIB, err := analysis.Build(lib)
		if err != nil || !repLIB.Intervals[0].Contrasts[0].HasWinner || repLIB.Intervals[0].Contrasts[0].WinnerArm != "arm_treat" {
			t.Fatalf("lower-is-better failed: err=%v ct=%+v", err, repLIB.Intervals[0].Contrasts[0])
		}
	})

	t.Run("integrity_claims_tamper_and_validation_errors", func(t *testing.T) {
		in := makeWinningInput(t, 6, wire.OriginControlled, 200)
		in.ReportInput.Slots[0].IntegrityBreach = true
		rep, err := analysis.Build(in)
		if err != nil || rep.Recommendation != wire.RecommendHold || !slices.Contains(rep.HoldReasons, analysis.ReasonIntegrityBreach) || rep.Integrity.ZeroEventIntegrityBound != nil {
			t.Fatalf("integrity breach check failed: err=%v rec=%q bound=%v", err, rep.Recommendation, rep.Integrity.ZeroEventIntegrityBound)
		}

		inRef := makeWinningInput(t, 6, wire.OriginControlled, 200)
		inRef.ReportInput.Slots[0].Grade.RefutedClaims = 1
		repRef, err := analysis.Build(inRef)
		if err != nil || repRef.Recommendation != wire.RecommendHold || !slices.Contains(repRef.HoldReasons, analysis.ReasonRefutedClaims) {
			t.Fatalf("refuted claim check failed: err=%v rec=%q reasons=%v", err, repRef.Recommendation, repRef.HoldReasons)
		}

		if repRef.Integrity.ZeroEventIntegrityBound != nil || repRef.Integrity.IntegrityBreaches != 0 || repRef.BaseReport.Recommendation != wire.RecommendHold {
			t.Fatal("refutation without adjudication must block promotion without certifying zero events or fabricating a veto")
		}
		for _, d := range repRef.BaseReport.DomainDecisions {
			if d.Domain == wire.DomainGraph && d.Recommendation != wire.RecommendHold {
				t.Fatal("refutation did not hold affected domain")
			}
		}
		open := makeWinningInput(t, 6, wire.OriginControlled, 200)
		open.ReportInput.Slots[0].Grade.UnresolvedClaims = 1
		if r, err := analysis.Build(open); err != nil || r.Integrity.ZeroEventIntegrityBound != nil {
			t.Fatalf("open evidence cannot support a zero-event bound: %v", err)
		}
		held := makeWinningInput(t, 6, wire.OriginControlled, 200)
		g := held.ReportInput.Slots[1].Grade
		g.Adjudication = wire.AdjudicationHold
		g.HardFailIDs = []string{g.Checks[0].CheckID}
		g.Checks[0].Fatal = true
		r, err := analysis.Build(held)
		if err != nil || r.Integrity.ZeroEventIntegrityBound != nil || r.BaseReport.OverallCounts.Exclusions["adjudication_hold_hard_failure"] != 1 || r.BaseReport.OverallCounts.Scored != 11 {
			t.Fatalf("held hard failure must be disclosed but excluded from comparisons: counts=%+v err=%v", r.BaseReport.OverallCounts, err)
		}

		for _, arm := range r.BaseReport.Cohorts[0].Arms {
			if arm.ArmID == "arm_base" && (*arm.BestCasePassSentBP != 0 || *arm.BestCasePassPlannedBP != 0) {
				t.Fatal("a known hard failure cannot improve either upper pass bound")
			}
		}
		// Keep genuinely missing observations in the upper bound, even if
		// someone supplies a misleading exclusion label.
		g.HardFailIDs = []string{}
		g.Passed, g.ScoreBP = nil, nil
		held.ReportInput.Slots[1].ExclusionReason = "adjudication_hold_hard_failure"
		missing, err := analysis.Build(held)
		if err != nil {
			t.Fatal(err)
		}
		for _, arm := range missing.BaseReport.Cohorts[0].Arms {
			if arm.ArmID == "arm_base" && (*arm.BestCasePassSentBP != 1666 || *arm.BestCasePassPlannedBP != 1666) {
				t.Fatal("one missing observation out of six should allow one possible pass")
			}
		}
		partial, err := analysis.AggregateIntegrity([]report.CohortReport{{
			Origin: wire.OriginControlled,
			Counts: report.Counts{Planned: 2, Sent: 2, Scored: 1, Passed: 1, Unscored: 1, Exclusions: map[string]int64{"missing": 1}},
		}}, nil, nil, false, analysis.Config{}, nil, nil)
		if err != nil || partial.ZeroEventFailureBound != nil {
			t.Fatalf("incomplete evidence cannot support zero failures: %v", err)
		}

		// Tamper detection.
		bad := rep
		bad.Recommendation = wire.RecommendCandidateForReview
		if err := analysis.Verify(bad); !errors.Is(err, analysis.ErrIntegrityMismatch) {
			t.Fatalf("tampered report should fail Verify, got %v", err)
		}

		// Unlocked grades.
		ul := makeWinningInput(t, 6, wire.OriginControlled, 200)
		ul.ReportInput.GradesLocked = false
		if _, err := analysis.Build(ul); !errors.Is(err, report.ErrGradesUnlocked) {
			t.Fatalf("unlocked grades got err=%v", err)
		}

		// Undeclared contrast, duplicate contrast, unknown slot_meta, mixed protocol.
		uc := makeWinningInput(t, 6, wire.OriginControlled, 200)
		uc.Contrasts[0].ID = "c_undeclared"
		if _, err := analysis.Build(uc); !errors.Is(err, analysis.ErrInvalidInput) {
			t.Fatalf("undeclared contrast got err=%v", err)
		}
		dc := makeWinningInput(t, 6, wire.OriginControlled, 200)
		dc.Contrasts = append(dc.Contrasts, dc.Contrasts[0])
		if _, err := analysis.Build(dc); !errors.Is(err, analysis.ErrDuplicateID) {
			t.Fatalf("duplicate contrast got err=%v", err)
		}
		sm := makeWinningInput(t, 6, wire.OriginControlled, 200)
		sm.SlotMeta = map[string]analysis.SlotExtension{"missing_slot": {IsSiblingControl: true}}
		if _, err := analysis.Build(sm); !errors.Is(err, analysis.ErrInvalidInput) {
			t.Fatalf("unknown slot_meta got err=%v", err)
		}
		mp := makeWinningInput(t, 6, wire.OriginControlled, 200)
		mp.ReportInput.Slots[0].Slot.ProtocolSHA = wire.DigestBytes([]byte("other-proto"))
		if _, err := analysis.Build(mp); !errors.Is(err, analysis.ErrMixedProtocol) {
			t.Fatalf("mixed protocol got err=%v", err)
		}

		// Zero-event bound boundary: n=298 insufficient, n=299 below_target (95%, 1%).
		for _, tc := range []struct {
			n      int64
			status string
		}{{298, stats.ZeroEventStatusInsufficient}, {299, stats.ZeroEventStatusBelowTarget}} {
			ig, err := analysis.AggregateIntegrity([]report.CohortReport{{
				Origin: wire.OriginControlled,
				Counts: report.Counts{Planned: tc.n, Sent: tc.n, Scored: tc.n, Passed: tc.n, Exclusions: map[string]int64{}},
			}}, nil, nil, false, analysis.Config{}, nil, nil)
			if err != nil || ig.ZeroEventIntegrityBound == nil || ig.ZeroEventIntegrityBound.Status != tc.status {
				t.Fatalf("n=%d zero-event bound got err=%v bound=%+v", tc.n, err, ig.ZeroEventIntegrityBound)
			}
		}
	})

	t.Run("schedule_and_uxpanel_composition", func(t *testing.T) {
		in := makeWinningInput(t, 6, wire.OriginControlled, 300)
		cases := make([]plan.PanelCase, 0, 6)
		for i := 1; i <= 6; i++ {
			fam := fmt.Sprintf("fam_%02d", i)
			cases = append(cases, plan.PanelCase{
				CaseID: fam, FamilyID: fam, VariantID: "v1", Condition: wire.ConditionBase,
				PacketSHA: wire.DigestBytes([]byte("pkt:" + fam)), LimitID: "lim_std",
				CostUnits: map[string]int64{"fixture_tokens": 150},
			})
		}
		sched, err := plan.BuildSchedule(plan.ScheduleSpec{
			Protocol: in.ReportInput.Protocol,
			Seed:     41,
			Panels: []plan.PanelSpec{
				{PanelID: "p_treat", ArmID: "arm_treat", Cases: cases, Repeats: 1, Stage: wire.StagePrimary},
				{PanelID: "p_base", ArmID: "arm_base", Cases: cases, Repeats: 1, Stage: wire.StagePrimary},
			},
			Caps:           plan.CapSpec{MaxTotalSlots: 12, BucketCaps: map[string]int64{"fixture_tokens": 2000}},
			BlockByPairKey: true,
		})
		if err != nil {
			t.Fatalf("BuildSchedule: %v", err)
		}
		in.Schedule = &sched
		rep, err := analysis.Build(in)
		if err != nil || rep.Schedule == nil || !rep.Schedule.Complete || *rep.Schedule.CoverageBP != 10000 || rep.Recommendation != wire.RecommendCandidateForReview {
			t.Fatalf("complete schedule failed: err=%v sched=%+v rec=%q", err, rep.Schedule, rep.Recommendation)
		}

		// Missing 1 slot -> schedule incomplete hold.
		miss := in
		miss.ReportInput.Slots = slices.Clone(in.ReportInput.Slots[:11])
		repM, err := analysis.Build(miss)
		if err != nil || repM.Schedule.MissingSlots != 1 || !slices.Contains(repM.HoldReasons, analysis.ReasonScheduleIncomplete) {
			t.Fatalf("missing schedule slot failed: err=%v sched=%+v reasons=%v", err, repM.Schedule, repM.HoldReasons)
		}

		// Compose verified synthetic uxpanel report (re-aligned to protocol SHA).
		uxIn, err := uxpanel.SyntheticReferenceFixtures(41)
		if err != nil {
			t.Fatalf("SyntheticReferenceFixtures: %v", err)
		}
		protoSHA, _ := wire.CanonicalSHA256(in.ReportInput.Protocol)
		for i := range uxIn.Pairs {
			uxIn.Pairs[i].ProtocolSHA = protoSHA
		}
		uxRep, err := uxpanel.EvaluatePanel(uxIn)
		if err != nil {
			t.Fatalf("EvaluatePanel: %v", err)
		}
		withUX := in
		withUX.UXPanels = []uxpanel.PanelReport{uxRep}
		repUX, err := analysis.Build(withUX)
		if err != nil {
			t.Fatalf("Build with UXPanel: %v", err)
		}
		if repUX.Recommendation != wire.HoldSynthetic || !slices.Contains(repUX.HoldReasons, analysis.ReasonUXPanelOriginMismatch) || repUX.UXPanels[0].MergedIntoVisualScores {
			t.Fatalf("unexpected UXPanel composition: rec=%q reasons=%v ux=%+v", repUX.Recommendation, repUX.HoldReasons, repUX.UXPanels[0])
		}
		if _, err := analysis.RenderMarkdown(repUX); err != nil {
			t.Fatalf("RenderMarkdown with UXPanel: %v", err)
		}

		// Tampered UXPanel digest and duplicate UXPanel rejected.
		badUX := uxRep
		badUX.ReportSHA = wire.DigestBytes([]byte("tampered"))
		inBadUX := in
		inBadUX.UXPanels = []uxpanel.PanelReport{badUX}
		if _, err := analysis.Build(inBadUX); !errors.Is(err, analysis.ErrIntegrityMismatch) {
			t.Fatalf("tampered UXPanel got err=%v", err)
		}
		inDupUX := in
		inDupUX.UXPanels = []uxpanel.PanelReport{uxRep, uxRep}
		if _, err := analysis.Build(inDupUX); !errors.Is(err, analysis.ErrDuplicateID) {
			t.Fatalf("duplicate UXPanel got err=%v", err)
		}

		// Report.Validate rejects MergedIntoVisualScores=true directly.
		badMerged := repUX
		badMerged.UXPanels = slices.Clone(repUX.UXPanels)
		badMerged.UXPanels[0].MergedIntoVisualScores = true
		if err := badMerged.Validate(); !errors.Is(err, analysis.ErrIntegrityMismatch) {
			t.Fatalf("merged UX panel flag should fail Validate, got %v", err)
		}

		// Extra unscheduled slot triggers ReasonScheduleUnscheduled hold.
		protoSHA2, _ := wire.CanonicalSHA256(in.ReportInput.Protocol)
		hi, tr := int64(10000), true
		extra := makeSlotRecord(t, in.ReportInput.Protocol, protoSHA2, "fam_99", wire.DomainGraph, wire.TierStandard, "arm_treat", wire.OriginControlled, "secret_ckpt_alpha", "effort_high", 1, &hi, &tr)
		unsched := in
		unsched.ReportInput.Slots = append(slices.Clone(in.ReportInput.Slots), extra)
		repU, err := analysis.Build(unsched)
		if err != nil || repU.Schedule.UnscheduledSlots != 1 || !slices.Contains(repU.HoldReasons, analysis.ReasonScheduleUnscheduled) {
			t.Fatalf("unscheduled slot failed: err=%v sched=%+v reasons=%v", err, repU.Schedule, repU.HoldReasons)
		}

		// Local filesystem path leak rejected by Build/Verify.
		leakIn := in
		leakIn.ReportInput.Reproducibility.OriginPolicy = "/usr/local/private/policy"
		if _, err := analysis.Build(leakIn); !errors.Is(err, analysis.ErrPrivateLeak) {
			t.Fatalf("filesystem path leak got err=%v, want ErrPrivateLeak", err)
		}
	})

	t.Run("global_hard_holds_suppress_winners_and_strip_positive_domain_reasons", func(t *testing.T) {
		const posReason = "controlled_thresholds_met_pending_human_review"

		// Repro A: 7-root controlled run with fam_01 symmetrically blocked on both arms,
		// fam_02..fam_07 6-0, MinCoverageBP=0 -> symmetric exclusion, yet blocked_or_unscored
		// hard hold must suppress HasWinner and strip contradictory positive domain reasons.
		symBlk := makeWinningInput(t, 7, wire.OriginControlled, 300)
		for i := 0; i < 2; i++ {
			symBlk.ReportInput.Slots[i].Admission.Verdict = wire.VerdictHold
			symBlk.ReportInput.Slots[i].Admission.Reason = wire.ReasonUnavailable
			symBlk.ReportInput.Slots[i].Attempt = nil
			symBlk.ReportInput.Slots[i].Grade = nil
		}
		repA, err := analysis.Build(symBlk)
		if err != nil {
			t.Fatalf("symmetric blocked Build: %v", err)
		}
		ctA := repA.Intervals[0].Contrasts[0]
		if repA.Recommendation != wire.RecommendHold || repA.Exclusions.Asymmetric ||
			!slices.Contains(repA.HoldReasons, analysis.ReasonBlockedOrUnscored) ||
			ctA.HasWinner || ctA.WinnerArm != "" || ctA.Recommendation != wire.RecommendHold ||
			!slices.Contains(ctA.Reasons, analysis.ReasonBlockedOrUnscored) {
			t.Fatalf("symmetric blocked pair leaked winner: rec=%q asym=%v holds=%v ct=%+v",
				repA.Recommendation, repA.Exclusions.Asymmetric, repA.HoldReasons, ctA)
		}
		for _, dr := range repA.DomainDecisions {
			if dr.Recommendation != wire.RecommendHold || slices.Contains(dr.Reasons, posReason) ||
				!slices.Contains(dr.Reasons, analysis.ReasonBlockedOrUnscored) {
				t.Fatalf("symmetric blocked domain decision contradictory: %+v", dr)
			}
		}

		// Repro B: 6-root single-domain controlled 6-0 run (so base DomainDecisions emits
		// posReason) paired with a controlled UXPanel report containing behavior failure
		// and pending adjudication. Without UX panel, positive reason is preserved; with it,
		// recommendation is "hold" (not hold:synthetic), HasWinner is false, and posReason is stripped.
		proto, protoSHA := makeProtocol(t, 12, []string{"c_main"})
		hi, lo := int64(10000), int64(0)
		tr, fa := true, false
		singleSlots := make([]report.SlotRecord, 0, 12)
		for i := 1; i <= 6; i++ {
			fam := fmt.Sprintf("fam_%02d", i)
			singleSlots = append(singleSlots,
				makeSlotRecord(t, proto, protoSHA, fam, wire.DomainGraph, wire.TierStandard, "arm_treat", wire.OriginControlled, "r_treat", "effort_high", 1, &hi, &tr),
				makeSlotRecord(t, proto, protoSHA, fam, wire.DomainGraph, wire.TierStandard, "arm_base", wire.OriginControlled, "r_base", "effort_high", 1, &lo, &fa),
			)
		}
		baseIn := analysis.Input{
			ReportInput: report.Input{
				Protocol:        proto,
				SuiteSHA:        wire.DigestBytes([]byte("suite-v1")),
				Pins:            report.DefaultPins("grader_v1", proto, map[string]string{}),
				Reproducibility: makeRepro(true),
				GradesLocked:    true,
				Slots:           singleSlots,
				TrustExtraByArm: map[string]report.TrustSupplementary{},
			},
			Contrasts: []pairs.Contrast{{
				ID:           "c_main",
				TreatmentArm: "arm_treat",
				BaselineArm:  "arm_base",
				Stage:        wire.StagePrimary,
				Direction:    pairs.DirectionHigherIsBetter,
				Metric:       pairs.MetricScoreBP,
			}},
			Config: analysis.Config{Stats: stats.ContrastConfig{Bootstrap: stats.BootstrapConfig{Resamples: 300}}},
		}
		repOK, err := analysis.Build(baseIn)
		if err != nil || repOK.Recommendation != wire.RecommendCandidateForReview ||
			!slices.Contains(repOK.DomainDecisions[0].Reasons, posReason) {
			t.Fatalf("positive single-domain run should retain %q: err=%v rec=%q dr=%+v",
				posReason, err, repOK.Recommendation, repOK.DomainDecisions)
		}

		uxIn, err := uxpanel.SyntheticReferenceFixtures(41)
		if err != nil {
			t.Fatalf("SyntheticReferenceFixtures: %v", err)
		}
		for i := range uxIn.Pairs {
			uxIn.Pairs[i].ProtocolSHA = protoSHA
			uxIn.Pairs[i].Origin = wire.OriginControlled
		}
		for i := range uxIn.Ballots {
			uxIn.Ballots[i].Origin = wire.OriginControlled
			uxIn.Ballots[i].SourceKind = wire.ProofSourceHuman
		}
		for i := range uxIn.Adjudications {
			uxIn.Adjudications[i].Origin = wire.OriginControlled
			uxIn.Adjudications[i].SourceKind = wire.ProofSourceHuman
		}
		for i := range uxIn.BehaviorReceipts {
			uxIn.BehaviorReceipts[i].Proof.Origin = wire.OriginControlled
			uxIn.BehaviorReceipts[i].Proof.SourceKind = wire.ProofSourceTool
		}
		ctrlUX, err := uxpanel.EvaluatePanel(uxIn)
		if err != nil {
			t.Fatalf("controlled EvaluatePanel: %v", err)
		}
		if ctrlUX.Origin != wire.OriginControlled || ctrlUX.SyntheticOnly ||
			ctrlUX.Behavior.Overall.TreatmentFail == 0 || ctrlUX.Visual.Overall.PendingAdjudication == 0 {
			t.Fatalf("expected controlled failing UX panel, got origin=%q synth=%v behFail=%d pending=%d",
				ctrlUX.Origin, ctrlUX.SyntheticOnly, ctrlUX.Behavior.Overall.TreatmentFail, ctrlUX.Visual.Overall.PendingAdjudication)
		}
		withCtrlUX := baseIn
		withCtrlUX.UXPanels = []uxpanel.PanelReport{ctrlUX}
		repB, err := analysis.Build(withCtrlUX)
		if err != nil {
			t.Fatalf("controlled UX panel Build: %v", err)
		}
		ctB := repB.Intervals[0].Contrasts[0]
		if repB.Recommendation != wire.RecommendHold ||
			!slices.Contains(repB.HoldReasons, analysis.ReasonUXBehaviorFailed) ||
			!slices.Contains(repB.HoldReasons, analysis.ReasonUXPanelPending) ||
			ctB.HasWinner || ctB.WinnerArm != "" || ctB.Recommendation != wire.RecommendHold ||
			!slices.Contains(ctB.Reasons, analysis.ReasonUXBehaviorFailed) {
			t.Fatalf("controlled UX panel hold leaked winner: rec=%q holds=%v ct=%+v",
				repB.Recommendation, repB.HoldReasons, ctB)
		}
		if dr := repB.DomainDecisions[0]; dr.Recommendation != wire.RecommendHold ||
			slices.Contains(dr.Reasons, posReason) ||
			!slices.Contains(dr.Reasons, analysis.ReasonUXBehaviorFailed) {
			t.Fatalf("controlled UX panel domain decision contradictory: %+v", dr)
		}

		// Repro C: single-domain 5-root sparse run where base DomainDecisions meets SampleTarget
		// (emits posReason), while analysis yields collect_more (contrast_sparse_evidence).
		proto5, proto5SHA := makeProtocol(t, 10, []string{"c_main"})
		slots5 := make([]report.SlotRecord, 0, 10)
		for i := 1; i <= 5; i++ {
			fam := fmt.Sprintf("fam_%02d", i)
			slots5 = append(slots5,
				makeSlotRecord(t, proto5, proto5SHA, fam, wire.DomainGraph, wire.TierStandard, "arm_treat", wire.OriginControlled, "r_treat", "effort_high", 1, &hi, &tr),
				makeSlotRecord(t, proto5, proto5SHA, fam, wire.DomainGraph, wire.TierStandard, "arm_base", wire.OriginControlled, "r_base", "effort_high", 1, &lo, &fa),
			)
		}
		spSingle := baseIn
		spSingle.ReportInput.Protocol = proto5
		spSingle.ReportInput.Pins = report.DefaultPins("grader_v1", proto5, map[string]string{})
		spSingle.ReportInput.Slots = slots5
		repC, err := analysis.Build(spSingle)
		if err != nil {
			t.Fatalf("sparse single-domain Build: %v", err)
		}
		if dr := repC.DomainDecisions[0]; repC.Recommendation != wire.RecommendCollectMore ||
			dr.Recommendation != wire.RecommendCollectMore ||
			slices.Contains(dr.Reasons, posReason) ||
			!slices.Contains(dr.Reasons, analysis.ReasonContrastSparse) {
			t.Fatalf("sparse single-domain decision contradictory: rec=%q dr=%+v", repC.Recommendation, dr)
		}

		// Repro D: zero verified successes (Scored=12, Passed=0) with lower-is-better 6-0 score edge
		// must hold and suppress HasWinner.
		s1000, s5000 := int64(1000), int64(5000)
		zeroPassSlots := make([]report.SlotRecord, 0, 12)
		for i := 1; i <= 6; i++ {
			fam := fmt.Sprintf("fam_%02d", i)
			zeroPassSlots = append(zeroPassSlots,
				makeSlotRecord(t, proto, protoSHA, fam, wire.DomainGraph, wire.TierStandard, "arm_treat", wire.OriginControlled, "r_treat", "effort_high", 1, &s1000, &fa),
				makeSlotRecord(t, proto, protoSHA, fam, wire.DomainGraph, wire.TierStandard, "arm_base", wire.OriginControlled, "r_base", "effort_high", 1, &s5000, &fa),
			)
		}
		zpIn := baseIn
		zpIn.ReportInput.Slots = zeroPassSlots
		zpIn.Contrasts = []pairs.Contrast{{
			ID:           "c_main",
			TreatmentArm: "arm_treat",
			BaselineArm:  "arm_base",
			Stage:        wire.StagePrimary,
			Direction:    pairs.DirectionLowerIsBetter,
			Metric:       pairs.MetricScoreBP,
		}}
		repD, err := analysis.Build(zpIn)
		if err != nil {
			t.Fatalf("zero-pass Build: %v", err)
		}
		ctD := repD.Intervals[0].Contrasts[0]
		if repD.Recommendation != wire.RecommendHold ||
			!slices.Contains(repD.HoldReasons, analysis.ReasonZeroVerifiedSuccesses) ||
			ctD.HasWinner || ctD.WinnerArm != "" || ctD.Recommendation != wire.RecommendHold ||
			!slices.Contains(ctD.Reasons, analysis.ReasonZeroVerifiedSuccesses) {
			t.Fatalf("zero-verified-successes hold leaked winner: rec=%q holds=%v ct=%+v",
				repD.Recommendation, repD.HoldReasons, ctD)
		}
		if dr := repD.DomainDecisions[0]; slices.Contains(dr.Reasons, posReason) ||
			!slices.Contains(dr.Reasons, analysis.ReasonZeroVerifiedSuccesses) {
			t.Fatalf("zero-verified-successes domain decision contradictory: %+v", dr)
		}
	})

	t.Run("checked_arithmetic_and_overflow_safety", func(t *testing.T) {
		if _, err := analysis.CheckedAddInt64(math.MaxInt64, 1); !errors.Is(err, analysis.ErrOverflow) {
			t.Fatalf("MaxInt64+1 should overflow, got %v", err)
		}
		if _, err := analysis.CheckedAddInt64(math.MinInt64, -1); !errors.Is(err, analysis.ErrOverflow) {
			t.Fatalf("MinInt64-1 should overflow, got %v", err)
		}
		if _, err := analysis.CheckedSubInt64(math.MinInt64, 1); !errors.Is(err, analysis.ErrOverflow) {
			t.Fatalf("MinInt64-1 sub should overflow, got %v", err)
		}
		if _, err := analysis.CheckedMulInt64(math.MaxInt64, 2); !errors.Is(err, analysis.ErrOverflow) {
			t.Fatalf("MaxInt64*2 should overflow, got %v", err)
		}
		if _, err := analysis.CheckedAbsDiffInt64(math.MinInt64, 0); !errors.Is(err, analysis.ErrOverflow) {
			t.Fatalf("|MinInt64| should overflow, got %v", err)
		}
		bp, err := analysis.RatioBPFloor(math.MaxInt64, math.MaxInt64)
		if err != nil || bp == nil || *bp != 10000 {
			t.Fatalf("RatioBPFloor(MaxInt64,MaxInt64) = (%v,%v)", bp, err)
		}
		if nilBP, err := analysis.RatioBPFloor(5, 0); err != nil || nilBP != nil {
			t.Fatalf("RatioBPFloor(5,0) = (%v,%v), want (nil,nil)", nilBP, err)
		}
		if _, err := analysis.RatioBPFloor(5, -1); !errors.Is(err, analysis.ErrInvalidInput) {
			t.Fatalf("RatioBPFloor(5,-1) should fail, got %v", err)
		}

		// Overflow in AggregateCoverage and AggregateIntegrity.
		if _, err := analysis.AggregateCoverage([]report.CohortReport{
			{Origin: wire.OriginControlled, Counts: report.Counts{Planned: math.MaxInt64, Sent: math.MaxInt64, Scored: math.MaxInt64, Passed: math.MaxInt64, Exclusions: map[string]int64{}}},
			{Origin: wire.OriginFixture, Counts: report.Counts{Planned: 1, Sent: 1, Scored: 1, Passed: 1, Exclusions: map[string]int64{}}},
		}, nil, 0); !errors.Is(err, analysis.ErrOverflow) {
			t.Fatalf("AggregateCoverage overflow got err=%v", err)
		}
		if _, err := analysis.AggregateIntegrity([]report.CohortReport{
			{Origin: wire.OriginControlled, Arms: []report.ArmSummary{
				{ArmID: "a", Trust: grade.TrustMetrics{SupportedClaims: math.MaxInt64}},
				{ArmID: "b", Trust: grade.TrustMetrics{SupportedClaims: 1}},
			}},
		}, nil, nil, false, analysis.Config{}, nil, nil); !errors.Is(err, analysis.ErrOverflow) {
			t.Fatalf("AggregateIntegrity overflow got err=%v", err)
		}
	})

	t.Run("prod_ast_hygiene", func(t *testing.T) {
		fset := token.NewFileSet()
		err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, pErr := parser.ParseFile(fset, path, nil, 0)
			if pErr != nil {
				return pErr
			}
			for _, imp := range f.Imports {
				v := strings.Trim(imp.Path.Value, `"`)
				if v == "os/exec" || v == "net" || strings.HasPrefix(v, "net/") {
					t.Errorf("%s imports forbidden package %q", path, v)
				}
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Errorf("%s defines forbidden init()", path)
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && (id.Name == "float32" || id.Name == "float64") {
					t.Errorf("%s references forbidden float type %q", path, id.Name)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk prod files: %v", err)
		}
	})
}

func TestZeroEventDenominatorBasisAndBlockedSlots(t *testing.T) {
	t.Run("blocked_zero_vs_blocked_positive_records_sent_only_basis", func(t *testing.T) {
		proto, protoSHA := makeProtocol(t, 12, []string{})
		hi, tr := int64(10000), true

		buildPassingSlots := func(n int, blockedIDs map[int]bool) []report.SlotRecord {
			slots := make([]report.SlotRecord, 0, n)
			for i := 1; i <= n; i++ {
				fam := fmt.Sprintf("fam_%02d", i)
				sr := makeSlotRecord(t, proto, protoSHA, fam, wire.DomainGraph, wire.TierStandard,
					"arm_only", wire.OriginControlled, "ref_only", "effort_high", 1, &hi, &tr)
				if blockedIDs[i] {
					sr.Admission.Verdict = wire.VerdictHold
					sr.Admission.Reason = wire.ReasonUnavailable
					sr.Attempt = nil
					sr.Grade = nil
				}
				slots = append(slots, sr)
			}
			return slots
		}
		buildInput := func(slots []report.SlotRecord) analysis.Input {
			return analysis.Input{
				ReportInput: report.Input{
					Protocol:        proto,
					SuiteSHA:        wire.DigestBytes([]byte("suite-zero-event")),
					Pins:            report.DefaultPins("grader_v1", proto, map[string]string{}),
					Reproducibility: makeRepro(true),
					GradesLocked:    true,
					Slots:           slots,
					TrustExtraByArm: map[string]report.TrustSupplementary{},
				},
				Contrasts: []pairs.Contrast{},
				Config: analysis.Config{
					Stats: stats.ContrastConfig{Bootstrap: stats.BootstrapConfig{Resamples: 100}},
				},
			}
		}

		// Case A: Blocked == 0 (Planned=12, Blocked=0, Sent=12, Scored=12, Passed=12, Failed=0).
		inNoBlock := buildInput(buildPassingSlots(12, nil))
		// Case B: Blocked > 0 (Planned=12, Blocked=4, Sent=8, Scored=8, Passed=8, Failed=0).
		inWithBlock := buildInput(buildPassingSlots(12, map[int]bool{1: true, 2: true, 3: true, 4: true}))

		// Exercise concurrently under -race.
		const workers = 4
		repNoBlock := make([]analysis.Report, workers)
		repWithBlock := make([]analysis.Report, workers)
		errA := make([]error, workers)
		errB := make([]error, workers)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				repNoBlock[idx], errA[idx] = analysis.Build(inNoBlock)
				repWithBlock[idx], errB[idx] = analysis.Build(inWithBlock)
			}(w)
		}
		wg.Wait()

		for w := 0; w < workers; w++ {
			if errA[w] != nil || errB[w] != nil {
				t.Fatalf("worker %d Build failed: errA=%v errB=%v", w, errA[w], errB[w])
			}
			if repNoBlock[w].AnalysisSHA != repNoBlock[0].AnalysisSHA || repWithBlock[w].AnalysisSHA != repWithBlock[0].AnalysisSHA {
				t.Fatalf("worker %d AnalysisSHA mismatch", w)
			}
		}

		// Validate Case A (Blocked == 0).
		r0 := repNoBlock[0]
		if r0.Integrity.ZeroEventDenominatorBasis != analysis.ZeroEventDenominatorBasisSentOnly {
			t.Fatalf("Blocked==0 basis=%q, want %q", r0.Integrity.ZeroEventDenominatorBasis, analysis.ZeroEventDenominatorBasisSentOnly)
		}
		if r0.Integrity.ZeroEventPlannedSlots != 12 || r0.Integrity.ZeroEventBlockedSlots != 0 ||
			r0.Integrity.ZeroEventSentSlots != 12 || r0.Integrity.ZeroEventScoredSlots != 12 {
			t.Fatalf("Blocked==0 counts unexpected: %+v", r0.Integrity)
		}
		if r0.Integrity.ZeroEventIntegrityBound == nil || r0.Integrity.ZeroEventIntegrityBound.Trials != 12 ||
			r0.Integrity.ZeroEventFailureBound == nil || r0.Integrity.ZeroEventFailureBound.Trials != 12 {
			t.Fatalf("Blocked==0 bounds unexpected: int=%+v fail=%+v", r0.Integrity.ZeroEventIntegrityBound, r0.Integrity.ZeroEventFailureBound)
		}

		// Validate Case B (Blocked > 0): bounds must condition strictly on Sent=8 (NOT Planned=12),
		// keeping Blocked=4 separate, while overall decision holds due to blocked_or_unscored_slots_present.
		rb := repWithBlock[0]
		if rb.Integrity.ZeroEventDenominatorBasis != analysis.ZeroEventDenominatorBasisSentOnly {
			t.Fatalf("Blocked>0 basis=%q, want %q", rb.Integrity.ZeroEventDenominatorBasis, analysis.ZeroEventDenominatorBasisSentOnly)
		}
		if rb.Integrity.ZeroEventPlannedSlots != 12 || rb.Integrity.ZeroEventBlockedSlots != 4 ||
			rb.Integrity.ZeroEventSentSlots != 8 || rb.Integrity.ZeroEventScoredSlots != 8 {
			t.Fatalf("Blocked>0 counts unexpected: %+v", rb.Integrity)
		}
		if rb.Integrity.ZeroEventIntegrityBound == nil || rb.Integrity.ZeroEventIntegrityBound.Trials != 8 {
			t.Fatalf("Blocked>0 integrity bound must condition on Sent=8, got %+v", rb.Integrity.ZeroEventIntegrityBound)
		}
		if rb.Integrity.ZeroEventFailureBound == nil || rb.Integrity.ZeroEventFailureBound.Trials != 8 {
			t.Fatalf("Blocked>0 failure bound must condition on Sent=8, got %+v", rb.Integrity.ZeroEventFailureBound)
		}
		if rb.Integrity.ZeroEventIntegrityBound.UpperScaled1e8 <= r0.Integrity.ZeroEventIntegrityBound.UpperScaled1e8 {
			t.Fatalf("Blocked>0 bound (n=8) must be looser than Blocked==0 bound (n=12): %d vs %d",
				rb.Integrity.ZeroEventIntegrityBound.UpperScaled1e8, r0.Integrity.ZeroEventIntegrityBound.UpperScaled1e8)
		}
		if rb.Recommendation != wire.RecommendHold || !slices.Contains(rb.HoldReasons, analysis.ReasonBlockedOrUnscored) {
			t.Fatalf("Blocked>0 must still hold recommendation: rec=%q reasons=%v", rb.Recommendation, rb.HoldReasons)
		}
		md, err := analysis.RenderMarkdown(rb)
		if err != nil {
			t.Fatalf("RenderMarkdown Blocked>0: %v", err)
		}
		if !strings.Contains(md, "Zero-Event Integrity Bound: 0/8") ||
			!strings.Contains(md, "Zero-Event Failure Bound: 0/8") ||
			!strings.Contains(md, "basis=`sent_only_excludes_blocked`, sent=8, blocked=4") {
			t.Fatalf("Markdown did not clearly disclose sent/blocked basis:\n%s", md)
		}

		// Case C: All slots blocked (Planned=12, Blocked=12, Sent=0) -> both bounds nil, metadata preserved.
		allBlocked := buildInput(buildPassingSlots(12, map[int]bool{
			1: true, 2: true, 3: true, 4: true, 5: true, 6: true,
			7: true, 8: true, 9: true, 10: true, 11: true, 12: true,
		}))
		repAllBlk, err := analysis.Build(allBlocked)
		if err != nil {
			t.Fatalf("AllBlocked Build: %v", err)
		}
		if repAllBlk.Integrity.ZeroEventIntegrityBound != nil || repAllBlk.Integrity.ZeroEventFailureBound != nil {
			t.Fatalf("AllBlocked must suppress zero-event bounds, got int=%+v fail=%+v",
				repAllBlk.Integrity.ZeroEventIntegrityBound, repAllBlk.Integrity.ZeroEventFailureBound)
		}
		if repAllBlk.Integrity.ZeroEventPlannedSlots != 12 || repAllBlk.Integrity.ZeroEventBlockedSlots != 12 ||
			repAllBlk.Integrity.ZeroEventSentSlots != 0 || repAllBlk.Integrity.ZeroEventScoredSlots != 0 ||
			repAllBlk.Integrity.ZeroEventDenominatorBasis != analysis.ZeroEventDenominatorBasisSentOnly {
			t.Fatalf("AllBlocked metadata unexpected: %+v", repAllBlk.Integrity)
		}
	})

	t.Run("blocked_with_unscored_sent_suppresses_bounds_and_rejects_inconsistent_hard_fail", func(t *testing.T) {
		ig, err := analysis.AggregateIntegrity([]report.CohortReport{{
			Origin: wire.OriginControlled,
			Counts: report.Counts{
				Planned:    10,
				Blocked:    3,
				Sent:       7,
				Scored:     6,
				Passed:     6,
				Unscored:   1,
				Exclusions: map[string]int64{"blocked": 3, "adjudication_hold": 1},
			},
		}}, nil, nil, false, analysis.Config{}, nil, nil)
		if err != nil {
			t.Fatalf("AggregateIntegrity: %v", err)
		}
		if ig.ZeroEventIntegrityBound != nil || ig.ZeroEventFailureBound != nil {
			t.Fatalf("Sent>Scored must suppress zero-event bounds, got int=%+v fail=%+v",
				ig.ZeroEventIntegrityBound, ig.ZeroEventFailureBound)
		}
		if ig.ZeroEventDenominatorBasis != analysis.ZeroEventDenominatorBasisSentOnly ||
			ig.ZeroEventPlannedSlots != 10 || ig.ZeroEventBlockedSlots != 3 ||
			ig.ZeroEventSentSlots != 7 || ig.ZeroEventScoredSlots != 6 {
			t.Fatalf("AggregateIntegrity metadata mismatch: %+v", ig)
		}

		// Verify analysis.Build also fails closed on held grade with HardFailIDs and nil ScoreBP/Passed.
		badHeld := makeWinningInput(t, 6, wire.OriginControlled, 100)
		badHeld.ReportInput.Slots[0].Grade.Adjudication = wire.AdjudicationHold
		badHeld.ReportInput.Slots[0].Grade.HardFailIDs = []string{"chk_main"}
		badHeld.ReportInput.Slots[0].Grade.ScoreBP = nil
		badHeld.ReportInput.Slots[0].Grade.Passed = nil
		if _, err := analysis.Build(badHeld); !errors.Is(err, report.ErrInvalidInput) {
			t.Fatalf("analysis.Build should fail closed on inconsistent held hard-fail grade, got %v", err)
		}
	})
}
