package pairs_test

import (
	"errors"
	"math"
	"math/big"
	"slices"
	"sync"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/pairs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func sha(tag string) string {
	return wire.DigestBytes([]byte("decathlon/pairs-test/v1/" + tag))
}

func makeGrade(itemKey string, scoreBP int64, passed bool) *wire.Grade {
	s := scoreBP
	p := passed
	return &wire.Grade{
		Kind:             wire.KindGrade,
		ItemKey:          itemKey,
		GraderRevision:   "test_grader_v1",
		Checks:           []wire.CheckResult{},
		AxesBP:           map[string]int64{},
		HardFailIDs:      []string{},
		RequiredMisses:   []string{},
		SupportedClaims:  0,
		RefutedClaims:    0,
		UnresolvedClaims: 0,
		ScoreBP:          &s,
		Passed:           &p,
		EvidenceRefs:     []string{},
		Adjudication:     wire.AdjudicationAuto,
	}
}

type obsOpt struct {
	proto      string
	caseID     string
	familyID   string
	variantID  string
	condition  string
	armID      string
	replicate  int64
	stage      string
	packetSHA  string
	stageInSHA string
	limitID    string
	toolsSHA   string
	domain     string
	tier       string
	origin     string
	term       string
	mixed      bool
	sibling    bool
	scoreBP    *int64
	passed     *bool
	nilGrade   bool
}

func intPtr(v int64) *int64 { return &v }
func boolPtr(v bool) *bool  { return &v }

func makeObs(t *testing.T, o obsOpt) pairs.Observation {
	t.Helper()
	if o.proto == "" {
		o.proto = sha("proto_1")
	}
	if o.caseID == "" {
		o.caseID = o.familyID
	}
	if o.variantID == "" {
		o.variantID = "v_base"
	}
	if o.condition == "" {
		o.condition = wire.ConditionBase
	}
	if o.replicate == 0 {
		o.replicate = 1
	}
	if o.stage == "" {
		o.stage = wire.StagePrimary
	}
	if o.packetSHA == "" {
		o.packetSHA = sha("pkt_" + o.familyID + "_" + o.variantID + "_" + o.condition)
	}
	if o.stageInSHA == "" {
		o.stageInSHA = o.packetSHA
	}
	if o.limitID == "" {
		o.limitID = "lim_1"
	}
	if o.toolsSHA == "" {
		o.toolsSHA = sha("tools_1")
	}
	if o.domain == "" {
		o.domain = wire.DomainGraph
	}
	if o.tier == "" {
		o.tier = wire.TierStandard
	}
	if o.origin == "" {
		o.origin = wire.OriginControlled
	}
	if o.term == "" {
		o.term = wire.TermCompleted
	}

	pk, err := wire.ComputePairKey(wire.PairKeyInput{
		ProtocolSHA: o.proto,
		FamilyID:    o.familyID,
		VariantID:   o.variantID,
		Condition:   o.condition,
		PacketSHA:   o.packetSHA,
		Replicate:   o.replicate,
	})
	if err != nil {
		t.Fatalf("ComputePairKey: %v", err)
	}
	sid, err := wire.ComputeSlotID(wire.SlotKeyInput{
		PairKey: pk,
		ArmID:   o.armID,
		Stage:   o.stage,
	})
	if err != nil {
		t.Fatalf("ComputeSlotID: %v", err)
	}
	var grd *wire.Grade
	if !o.nilGrade {
		if o.scoreBP != nil && o.passed != nil {
			grd = makeGrade("item_"+pk[:12], *o.scoreBP, *o.passed)
		} else {
			grd = &wire.Grade{
				Kind:           wire.KindGrade,
				ItemKey:        "item_" + pk[:12],
				GraderRevision: "test_grader_v1",
				Checks:         []wire.CheckResult{},
				AxesBP:         map[string]int64{},
				HardFailIDs:    []string{},
				RequiredMisses: []string{},
				EvidenceRefs:   []string{},
				Adjudication:   wire.AdjudicationHold,
			}
		}
	}
	return pairs.Observation{
		Slot: wire.Slot{
			Kind:          wire.KindSlot,
			ProtocolSHA:   o.proto,
			CaseID:        o.caseID,
			FamilyID:      o.familyID,
			VariantID:     o.variantID,
			Condition:     o.condition,
			ArmID:         o.armID,
			Replicate:     o.replicate,
			Stage:         o.stage,
			PacketSHA:     o.packetSHA,
			StageInputSHA: o.stageInSHA,
			PairKey:       pk,
			SlotID:        sid,
			LimitID:       o.limitID,
			Source:        wire.SourceEval,
		},
		Domain:           o.domain,
		Tier:             o.tier,
		Origin:           o.origin,
		ToolsSHA:         o.toolsSHA,
		AttemptNo:        1,
		Termination:      o.term,
		Mixed:            o.mixed,
		IsSiblingControl: o.sibling,
		Grade:            grd,
	}
}

func defaultContrast() pairs.Contrast {
	return pairs.Contrast{
		ID:                     "c_treat_vs_base",
		TreatmentArm:           "arm_treat",
		BaselineArm:            "arm_base",
		Stage:                  wire.StagePrimary,
		Direction:              pairs.DirectionHigherIsBetter,
		Metric:                 pairs.MetricScoreBP,
		RequireStageInputMatch: false,
	}
}

func TestMatchedRoots(t *testing.T) {
	t.Run("no_independent_credit_for_repeated_seeds_and_variants", func(t *testing.T) {
		var obs []pairs.Observation
		// fam_a: 20 repeated seeds (replicates 1..20) + an alternate prompt variant + 2 conditions -> all +10000 win.
		for rep := int64(1); rep <= 20; rep++ {
			obs = append(obs,
				makeObs(t, obsOpt{familyID: "fam_a", armID: "arm_treat", replicate: rep, scoreBP: intPtr(10000), passed: boolPtr(true)}),
				makeObs(t, obsOpt{familyID: "fam_a", armID: "arm_base", replicate: rep, scoreBP: intPtr(0), passed: boolPtr(false)}),
			)
		}
		obs = append(obs,
			makeObs(t, obsOpt{familyID: "fam_a", variantID: "v_alt", condition: wire.ConditionGrounded, armID: "arm_treat", scoreBP: intPtr(10000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_a", variantID: "v_alt", condition: wire.ConditionGrounded, armID: "arm_base", scoreBP: intPtr(0), passed: boolPtr(false)}),
		)
		// fam_b: 1 single seed -> -10000 loss.
		obs = append(obs,
			makeObs(t, obsOpt{familyID: "fam_b", armID: "arm_treat", replicate: 1, scoreBP: intPtr(0), passed: boolPtr(false)}),
			makeObs(t, obsOpt{familyID: "fam_b", armID: "arm_base", replicate: 1, scoreBP: intPtr(10000), passed: boolPtr(true)}),
		)

		res, err := pairs.Match(defaultContrast(), obs)
		if err != nil {
			t.Fatalf("Match: %v", err)
		}
		if res.Overall.Denominator != 2 || res.Overall.TotalFamilies != 2 {
			t.Fatalf("repeated seeds inflated denominator: denom=%d total=%d want 2", res.Overall.Denominator, res.Overall.TotalFamilies)
		}
		if res.Overall.MatchedPairs != 22 || res.Overall.PairWins != 21 || res.Overall.PairLosses != 1 {
			t.Fatalf("pair diagnostics mismatch: %+v", res.Overall)
		}
		if res.Overall.Wins != 1 || res.Overall.Ties != 0 || res.Overall.Losses != 1 {
			t.Fatalf("family W/T/L mismatch: W=%d T=%d L=%d", res.Overall.Wins, res.Overall.Ties, res.Overall.Losses)
		}
		if *res.Overall.MacroDeltaBP != 0 || res.Overall.ExactMacroDeltaBP.Num != "0" || res.Overall.ExactMacroDeltaBP.Den != "1" {
			t.Fatalf("macro average should be exact 0/1, got %d (%+v)", *res.Overall.MacroDeltaBP, res.Overall.ExactMacroDeltaBP)
		}
	})

	t.Run("exact_tie_accounting_and_no_rounding_to_tie", func(t *testing.T) {
		obs := []pairs.Observation{
			// fam_tie: exact tie (+500, -500) -> mean 0 -> tie.
			makeObs(t, obsOpt{familyID: "fam_tie", armID: "arm_treat", replicate: 1, scoreBP: intPtr(8500), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_tie", armID: "arm_base", replicate: 1, scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_tie", armID: "arm_treat", replicate: 2, scoreBP: intPtr(7500), passed: boolPtr(false)}),
			makeObs(t, obsOpt{familyID: "fam_tie", armID: "arm_base", replicate: 2, scoreBP: intPtr(8000), passed: boolPtr(true)}),

			// fam_tiny: (+1, 0, 0) -> exact mean +1/3 bp -> WIN (must NOT round down to tie!).
			makeObs(t, obsOpt{familyID: "fam_tiny", armID: "arm_treat", replicate: 1, scoreBP: intPtr(8001), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_tiny", armID: "arm_base", replicate: 1, scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_tiny", armID: "arm_treat", replicate: 2, scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_tiny", armID: "arm_base", replicate: 2, scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_tiny", armID: "arm_treat", replicate: 3, scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_tiny", armID: "arm_base", replicate: 3, scoreBP: intPtr(8000), passed: boolPtr(true)}),
		}

		res, err := pairs.Match(defaultContrast(), obs)
		if err != nil {
			t.Fatalf("Match: %v", err)
		}
		if res.Overall.Wins != 1 || res.Overall.Ties != 1 || res.Overall.Losses != 0 {
			t.Fatalf("expected 1W/1T/0L (exact +1/3 is win, 0 is tie), got %dW/%dT/%dL", res.Overall.Wins, res.Overall.Ties, res.Overall.Losses)
		}
		if res.Overall.ExactMacroDeltaBP.Num != "1" || res.Overall.ExactMacroDeltaBP.Den != "6" {
			t.Fatalf("expected exact macro delta 1/6, got %+v", res.Overall.ExactMacroDeltaBP)
		}
		// Check fam_tiny outcome specifically.
		var tiny *pairs.FamilySummary
		for i := range res.Families {
			if res.Families[i].FamilyID == "fam_tiny" {
				tiny = &res.Families[i]
			}
		}
		if tiny == nil || tiny.Outcome != pairs.OutcomeWin || *tiny.MeanDeltaBP != 0 || tiny.ExactMeanDeltaBP.Num != "1" || tiny.ExactMeanDeltaBP.Den != "3" {
			t.Fatalf("fam_tiny unexpected: %+v", tiny)
		}
	})

	t.Run("direction_and_arm_swap_antisymmetry", func(t *testing.T) {
		obs := []pairs.Observation{
			makeObs(t, obsOpt{familyID: "f1", armID: "arm_treat", scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f1", armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f2", armID: "arm_treat", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f2", armID: "arm_base", scoreBP: intPtr(8001), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f3", armID: "arm_base", scoreBP: intPtr(7000), passed: boolPtr(false)}), // missing treatment
		}
		cHigh := defaultContrast()
		resHigh, err := pairs.Match(cHigh, obs)
		if err != nil {
			t.Fatalf("Match higher: %v", err)
		}

		cLow := cHigh
		cLow.Direction = pairs.DirectionLowerIsBetter
		resLow, err := pairs.Match(cLow, obs)
		if err != nil {
			t.Fatalf("Match lower: %v", err)
		}

		cSwap := cHigh
		cSwap.TreatmentArm, cSwap.BaselineArm = cHigh.BaselineArm, cHigh.TreatmentArm
		resSwap, err := pairs.Match(cSwap, obs)
		if err != nil {
			t.Fatalf("Match swap: %v", err)
		}

		for _, rev := range []pairs.Result{resLow, resSwap} {
			if rev.Overall.Wins != resHigh.Overall.Losses || rev.Overall.Losses != resHigh.Overall.Wins || rev.Overall.Ties != resHigh.Overall.Ties {
				t.Fatalf("W/T/L not mirrored: orig=%d/%d/%d rev=%d/%d/%d",
					resHigh.Overall.Wins, resHigh.Overall.Ties, resHigh.Overall.Losses,
					rev.Overall.Wins, rev.Overall.Ties, rev.Overall.Losses)
			}
			if *rev.Overall.MacroDeltaBP != -*resHigh.Overall.MacroDeltaBP {
				t.Fatalf("MacroDeltaBP not negated: %d vs %d", *resHigh.Overall.MacroDeltaBP, *rev.Overall.MacroDeltaBP)
			}
			if *rev.Overall.WorstCaseMacroDeltaBP != -*resHigh.Overall.BestCaseMacroDeltaBP ||
				*rev.Overall.BestCaseMacroDeltaBP != -*resHigh.Overall.WorstCaseMacroDeltaBP {
				t.Fatalf("Manski bounds not mirrored: orig=[%d,%d] rev=[%d,%d]",
					*resHigh.Overall.WorstCaseMacroDeltaBP, *resHigh.Overall.BestCaseMacroDeltaBP,
					*rev.Overall.WorstCaseMacroDeltaBP, *rev.Overall.BestCaseMacroDeltaBP)
			}
		}
	})

	t.Run("missing_arm_unscored_mismatches_sibling_and_stage_input", func(t *testing.T) {
		obs := []pairs.Observation{
			// f_miss_t: baseline only -> missing_treatment.
			makeObs(t, obsOpt{familyID: "f_miss_t", armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			// f_miss_b: treatment only -> missing_baseline.
			makeObs(t, obsOpt{familyID: "f_miss_b", armID: "arm_treat", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			// f_unscored_t: treatment mixed=true -> treatment_unscored (even with grade!).
			makeObs(t, obsOpt{familyID: "f_unscored_t", armID: "arm_treat", mixed: true, term: wire.TermMixed, scoreBP: intPtr(10000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f_unscored_t", armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			// f_unscored_b: baseline completed with null grade -> baseline_unscored.
			makeObs(t, obsOpt{familyID: "f_unscored_b", armID: "arm_treat", scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f_unscored_b", armID: "arm_base", nilGrade: true}),
			// f_unscored_both: provider_failure + budget_block -> both_unscored.
			makeObs(t, obsOpt{familyID: "f_unscored_both", armID: "arm_treat", term: wire.TermProviderFailure, nilGrade: true}),
			makeObs(t, obsOpt{familyID: "f_unscored_both", armID: "arm_base", term: wire.TermBudgetBlock, nilGrade: true}),
			// f_limit: different limit_id -> limit_mismatch.
			makeObs(t, obsOpt{familyID: "f_limit", armID: "arm_treat", limitID: "lim_1", scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f_limit", armID: "arm_base", limitID: "lim_2", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			// f_tools: different tools_sha -> tools_mismatch.
			makeObs(t, obsOpt{familyID: "f_tools", armID: "arm_treat", toolsSHA: sha("t1"), scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f_tools", armID: "arm_base", toolsSHA: sha("t2"), scoreBP: intPtr(8000), passed: boolPtr(true)}),
			// f_pkt: different packet_sha -> two separate pair keys (missing_baseline + missing_treatment).
			makeObs(t, obsOpt{familyID: "f_pkt", armID: "arm_treat", packetSHA: sha("p1"), scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f_pkt", armID: "arm_base", packetSHA: sha("p2"), scoreBP: intPtr(8000), passed: boolPtr(true)}),
			// f_stage_in: same packet_sha, different stage_input_sha.
			makeObs(t, obsOpt{familyID: "f_stage_in", armID: "arm_treat", stageInSHA: sha("si_1"), scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f_stage_in", armID: "arm_base", stageInSHA: sha("si_2"), scoreBP: intPtr(8000), passed: boolPtr(true)}),
			// f_invalid_resp: subject invalid_response (nil grade) IS scorable as 0 and fail!
			makeObs(t, obsOpt{familyID: "f_invalid_resp", armID: "arm_treat", term: wire.TermInvalidResponse, nilGrade: true}),
			makeObs(t, obsOpt{familyID: "f_invalid_resp", armID: "arm_base", term: wire.TermSubjectTimeout, scoreBP: intPtr(0), passed: boolPtr(false)}),
			// sibling control: excluded from denominator and families.
			makeObs(t, obsOpt{familyID: "f_sib", armID: "arm_treat", sibling: true, scoreBP: intPtr(10000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f_sib", armID: "arm_base", sibling: true, scoreBP: intPtr(0), passed: boolPtr(false)}),
			// unrelated arm and stage: ignored after validation.
			makeObs(t, obsOpt{familyID: "f_other", armID: "arm_third", scoreBP: intPtr(10000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f_other_stage", armID: "arm_treat", stage: wire.StageReview, scoreBP: intPtr(10000), passed: boolPtr(true)}),
		}

		// End-to-end mode (RequireStageInputMatch=false): f_stage_in matches, f_invalid_resp matches (0 vs 0 tie).
		resE2E, err := pairs.Match(defaultContrast(), obs)
		if err != nil {
			t.Fatalf("Match E2E: %v", err)
		}
		if resE2E.Overall.Denominator != 2 || resE2E.SiblingControlsExcluded != 2 {
			t.Fatalf("E2E denom=%d sib=%d want 2, 2", resE2E.Overall.Denominator, resE2E.SiblingControlsExcluded)
		}
		if resE2E.ExclusionCounts[pairs.ExcludeMissingTreatment] != 2 ||
			resE2E.ExclusionCounts[pairs.ExcludeMissingBaseline] != 2 ||
			resE2E.ExclusionCounts[pairs.ExcludeTreatmentUnscored] != 1 ||
			resE2E.ExclusionCounts[pairs.ExcludeBaselineUnscored] != 1 ||
			resE2E.ExclusionCounts[pairs.ExcludeBothUnscored] != 1 ||
			resE2E.ExclusionCounts[pairs.ExcludeLimitMismatch] != 1 ||
			resE2E.ExclusionCounts[pairs.ExcludeToolsMismatch] != 1 {
			t.Fatalf("unexpected exclusion counts: %+v", resE2E.ExclusionCounts)
		}

		// Fixed-artifact reviewer mode (RequireStageInputMatch=true): f_stage_in is excluded!
		cStrict := defaultContrast()
		cStrict.RequireStageInputMatch = true
		resStrict, err := pairs.Match(cStrict, obs)
		if err != nil {
			t.Fatalf("Match strict stage input: %v", err)
		}
		if resStrict.Overall.Denominator != 1 || resStrict.ExclusionCounts[pairs.ExcludeStageInputMismatch] != 1 {
			t.Fatalf("strict stage input: denom=%d mismatch=%d want 1, 1",
				resStrict.Overall.Denominator, resStrict.ExclusionCounts[pairs.ExcludeStageInputMismatch])
		}
	})

	t.Run("stratification_unbalanced_flag_and_input_order_invariance", func(t *testing.T) {
		obs := []pairs.Observation{
			makeObs(t, obsOpt{familyID: "g1", domain: wire.DomainGraph, tier: wire.TierTrivial, armID: "arm_treat", scoreBP: intPtr(10000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "g1", domain: wire.DomainGraph, tier: wire.TierTrivial, armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "g2", domain: wire.DomainGraph, tier: wire.TierComplex, armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}), // unbalanced missing treatment
			makeObs(t, obsOpt{familyID: "a1", domain: wire.DomainAgreement, tier: wire.TierTrivial, armID: "arm_treat", scoreBP: intPtr(6000), passed: boolPtr(false)}),
			makeObs(t, obsOpt{familyID: "a1", domain: wire.DomainAgreement, tier: wire.TierTrivial, armID: "arm_base", scoreBP: intPtr(10000), passed: boolPtr(true)}),
		}
		res1, err := pairs.Match(defaultContrast(), obs)
		if err != nil {
			t.Fatalf("Match 1: %v", err)
		}
		revObs := slices.Clone(obs)
		slices.Reverse(revObs)
		res2, err := pairs.Match(defaultContrast(), revObs)
		if err != nil {
			t.Fatalf("Match 2: %v", err)
		}
		d1, err := res1.CanonicalDigest()
		if err != nil {
			t.Fatalf("CanonicalDigest 1: %v", err)
		}
		d2, err := res2.CanonicalDigest()
		if err != nil {
			t.Fatalf("CanonicalDigest 2: %v", err)
		}
		if d1 != d2 {
			t.Fatalf("input-order dependence: %s != %s", d1, d2)
		}
		if !res1.Overall.UnbalancedExclusions || res1.Overall.MissingTreatmentOnly != 1 || res1.Overall.MissingBaselineOnly != 0 {
			t.Fatalf("expected unbalanced exclusion flag: %+v", res1.Overall)
		}
		if len(res1.ByDomain) != 2 || len(res1.ByTier) != 2 || len(res1.ByDomainTier) != 3 {
			t.Fatalf("unexpected stratum counts: dom=%d tier=%d dt=%d", len(res1.ByDomain), len(res1.ByTier), len(res1.ByDomainTier))
		}
		// Overall: g1 (+2000), a1 (-4000), g2 (missing -> worst -10000, best +10000).
		// Macro over scored = (-2000)/2 = -1000.
		// Worst over all 3 = floor((2000 - 4000 - 10000)/3) = -4000.
		// Best over all 3 = ceil((2000 - 4000 + 10000)/3) = ceil(8000/3) = 2667.
		if *res1.Overall.MacroDeltaBP != -1000 || *res1.Overall.WorstCaseMacroDeltaBP != -4000 || *res1.Overall.BestCaseMacroDeltaBP != 2667 {
			t.Fatalf("unexpected macro/bounds: macro=%d worst=%d best=%d",
				*res1.Overall.MacroDeltaBP, *res1.Overall.WorstCaseMacroDeltaBP, *res1.Overall.BestCaseMacroDeltaBP)
		}
	})

	t.Run("metric_pass_bp_and_empty_input", func(t *testing.T) {
		resEmpty, err := pairs.Match(defaultContrast(), nil)
		if err != nil {
			t.Fatalf("empty Match: %v", err)
		}
		if resEmpty.Overall.Denominator != 0 || resEmpty.Overall.MacroDeltaBP != nil || resEmpty.Overall.WorstCaseMacroDeltaBP != nil {
			t.Fatalf("empty result invalid: %+v", resEmpty.Overall)
		}
		if _, err := resEmpty.CanonicalDigest(); err != nil {
			t.Fatalf("empty CanonicalDigest: %v", err)
		}

		cPass := defaultContrast()
		cPass.Metric = pairs.MetricPassBP
		obs := []pairs.Observation{
			makeObs(t, obsOpt{familyID: "f1", armID: "arm_treat", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "f1", armID: "arm_base", scoreBP: intPtr(9500), passed: boolPtr(false)}), // failed required check despite higher score
		}
		resPass, err := pairs.Match(cPass, obs)
		if err != nil {
			t.Fatalf("pass_bp Match: %v", err)
		}
		if *resPass.Overall.MacroDeltaBP != 10000 || resPass.Overall.Wins != 1 {
			t.Fatalf("pass_bp should favor passed treatment: macro=%d wins=%d", *resPass.Overall.MacroDeltaBP, resPass.Overall.Wins)
		}
	})

	t.Run("error_guards_and_checked_overflow", func(t *testing.T) {
		base := makeObs(t, obsOpt{familyID: "f1", armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)})
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{base, base}); !errors.Is(err, pairs.ErrDuplicateSlot) {
			t.Fatalf("expected ErrDuplicateSlot, got %v", err)
		}
		diffProto := makeObs(t, obsOpt{proto: sha("proto_2"), familyID: "f2", armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)})
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{base, diffProto}); !errors.Is(err, pairs.ErrMixedProtocol) {
			t.Fatalf("expected ErrMixedProtocol, got %v", err)
		}
		diffOrigin := makeObs(t, obsOpt{origin: wire.OriginFixture, familyID: "f2", armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)})
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{base, diffOrigin}); !errors.Is(err, pairs.ErrMixedOrigin) {
			t.Fatalf("expected ErrMixedOrigin, got %v", err)
		}
		diffDomain := makeObs(t, obsOpt{familyID: "f1", domain: wire.DomainAgreement, armID: "arm_treat", scoreBP: intPtr(8000), passed: boolPtr(true)})
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{base, diffDomain}); !errors.Is(err, pairs.ErrConflictingMeta) {
			t.Fatalf("expected ErrConflictingMeta, got %v", err)
		}
		badSib := makeObs(t, obsOpt{familyID: "f1", armID: "arm_treat", sibling: true, scoreBP: intPtr(8000), passed: boolPtr(true)})
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{base, badSib}); !errors.Is(err, pairs.ErrConflictingMeta) {
			t.Fatalf("expected ErrConflictingMeta for mixed sibling pair, got %v", err)
		}
		badInvResp := makeObs(t, obsOpt{familyID: "f2", armID: "arm_treat", term: wire.TermInvalidResponse, scoreBP: intPtr(5000), passed: boolPtr(false)})
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{badInvResp}); !errors.Is(err, pairs.ErrInvalidObservation) {
			t.Fatalf("expected ErrInvalidObservation for non-zero invalid_response, got %v", err)
		}
		for _, term := range []string{wire.TermInvalidResponse, wire.TermSubjectTimeout} {
			heldTerm := makeObs(t, obsOpt{familyID: "f_held_" + term, armID: "arm_treat", term: term, scoreBP: intPtr(0), passed: boolPtr(false)})
			heldTerm.Grade.Adjudication = wire.AdjudicationHold
			heldTerm.Grade.HardFailIDs = []string{"fatal_chk"}
			if _, err := pairs.Match(defaultContrast(), []pairs.Observation{heldTerm}); !errors.Is(err, pairs.ErrInvalidObservation) {
				t.Fatalf("expected ErrInvalidObservation for held non-mixed %q, got %v", term, err)
			}
		}
		badC := defaultContrast()
		badC.BaselineArm = badC.TreatmentArm
		if _, err := pairs.Match(badC, nil); !errors.Is(err, pairs.ErrInvalidContrast) {
			t.Fatalf("expected ErrInvalidContrast for identical arms, got %v", err)
		}

		// Unmatched condition, replicate, and variant never pair across arms.
		unmatched := []pairs.Observation{
			makeObs(t, obsOpt{familyID: "u_cond", condition: wire.ConditionCold, armID: "arm_treat", scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "u_cond", condition: wire.ConditionGrounded, armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "u_rep", replicate: 1, armID: "arm_treat", scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "u_rep", replicate: 2, armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "u_var", variantID: "v1", armID: "arm_treat", scoreBP: intPtr(9000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "u_var", variantID: "v2", armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
		}
		resUnm, err := pairs.Match(defaultContrast(), unmatched)
		if err != nil {
			t.Fatalf("Match unmatched: %v", err)
		}
		if resUnm.Overall.Denominator != 0 || resUnm.Overall.MissingPairs != 6 {
			t.Fatalf("mismatched cond/rep/var must never pair: denom=%d missing=%d", resUnm.Overall.Denominator, resUnm.Overall.MissingPairs)
		}

		// AdjudicationHold with non-nil ScoreBP is treated as unscored (aligned with internal/report).
		holdTreat := makeObs(t, obsOpt{familyID: "f_hold", armID: "arm_treat", scoreBP: intPtr(9000), passed: boolPtr(true)})
		holdTreat.Grade.Adjudication = wire.AdjudicationHold
		holdBase := makeObs(t, obsOpt{familyID: "f_hold", armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)})
		resHold, err := pairs.Match(defaultContrast(), []pairs.Observation{holdTreat, holdBase})
		if err != nil {
			t.Fatalf("Match hold: %v", err)
		}
		if resHold.Overall.Denominator != 0 || resHold.ExclusionCounts[pairs.ExcludeTreatmentUnscored] != 1 {
			t.Fatalf("adjudication_hold must be unscored: denom=%d ex=%+v", resHold.Overall.Denominator, resHold.ExclusionCounts)
		}

		// Duplicate SlotID with higher AttemptNo and conflicting CaseID on same PairKey are rejected.
		baseRetry := base
		baseRetry.AttemptNo = 2
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{base, baseRetry}); !errors.Is(err, pairs.ErrDuplicateSlot) {
			t.Fatalf("expected ErrDuplicateSlot for duplicate slot with attempt_no=2, got %v", err)
		}
		diffCase := makeObs(t, obsOpt{familyID: "f1", caseID: "c_other", armID: "arm_treat", scoreBP: intPtr(8000), passed: boolPtr(true)})
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{base, diffCase}); !errors.Is(err, pairs.ErrConflictingMeta) {
			t.Fatalf("expected ErrConflictingMeta for conflicting case_id on same pair_key, got %v", err)
		}

		// Checked int64 overflow helpers.
		if _, err := pairs.CheckedAddInt64(math.MaxInt64, 1); !errors.Is(err, pairs.ErrOverflow) {
			t.Fatalf("expected overflow on MaxInt64+1, got %v", err)
		}
		if _, err := pairs.CheckedSubInt64(math.MinInt64, 1); !errors.Is(err, pairs.ErrOverflow) {
			t.Fatalf("expected overflow on MinInt64-1, got %v", err)
		}
		if _, err := pairs.CheckedMulInt64(math.MinInt64, -1); !errors.Is(err, pairs.ErrOverflow) {
			t.Fatalf("expected overflow on MinInt64*-1, got %v", err)
		}
		huge := new(big.Rat).SetInt(new(big.Int).Add(big.NewInt(math.MaxInt64), big.NewInt(1)))
		if _, err := pairs.RatRoundHalfAway(huge); !errors.Is(err, pairs.ErrOverflow) {
			t.Fatalf("expected overflow on RatRoundHalfAway(MaxInt64+1), got %v", err)
		}
		// Half-away-from-zero antisymmetry: +1/2 -> +1, -1/2 -> -1.
		pHalf, _ := pairs.RatRoundHalfAway(big.NewRat(1, 2))
		nHalf, _ := pairs.RatRoundHalfAway(big.NewRat(-1, 2))
		if pHalf != 1 || nHalf != -1 {
			t.Fatalf("half-away-from-zero mismatch: %d, %d", pHalf, nHalf)
		}
		fNeg, _ := pairs.RatFloor(big.NewRat(-1, 2))
		cPos, _ := pairs.RatCeil(big.NewRat(1, 2))
		if fNeg != -1 || cPos != 1 {
			t.Fatalf("floor/ceil mismatch: %d, %d", fNeg, cPos)
		}
	})
}

func TestHeldPairExclusionAndSymmetricManskiBounds(t *testing.T) {
	t.Run("held_pair_with_hard_fail_ids_is_excluded_with_symmetric_bounds", func(t *testing.T) {
		// Valid I05 held hard failure: ScoreBP=0, Passed=false, HardFailIDs=["fatal_chk"], AdjudicationHold.
		// Must NOT silently enter MatchedPairs; must receive symmetric [-10000, +10000] Manski bounds.
		heldTreat := makeObs(t, obsOpt{
			familyID: "fam_held_hf",
			armID:    "arm_treat",
			scoreBP:  intPtr(0),
			passed:   boolPtr(false),
		})
		heldTreat.Grade.Adjudication = wire.AdjudicationHold
		heldTreat.Grade.HardFailIDs = []string{"fatal_chk"}
		heldTreat.Grade.Checks = []wire.CheckResult{{
			CheckID: "fatal_chk", Axis: "correctness", Outcome: wire.OutcomeFail, Required: true, Fatal: true, Weight: 1, EvidenceRef: "ev_1",
		}}
		okBase := makeObs(t, obsOpt{
			familyID: "fam_held_hf",
			armID:    "arm_base",
			scoreBP:  intPtr(8000),
			passed:   boolPtr(true),
		})

		obs := []pairs.Observation{heldTreat, okBase}
		cHigh := defaultContrast()
		resHigh, err := pairs.Match(cHigh, obs)
		if err != nil {
			t.Fatalf("Match higher_is_better: %v", err)
		}
		if resHigh.Overall.Denominator != 0 || resHigh.Overall.MatchedPairs != 0 ||
			resHigh.Overall.MissingPairs != 1 || resHigh.ExclusionCounts[pairs.ExcludeTreatmentUnscored] != 1 {
			t.Fatalf("held grade with HardFailIDs was not excluded cleanly: overall=%+v excl=%+v",
				resHigh.Overall, resHigh.ExclusionCounts)
		}
		if len(resHigh.Families) != 1 || resHigh.Families[0].Scored {
			t.Fatalf("expected 1 unscored family, got %+v", resHigh.Families)
		}
		fam := resHigh.Families[0]
		if fam.WorstCaseDeltaBP != -10000 || fam.BestCaseDeltaBP != 10000 {
			t.Fatalf("held family bounds=[%d, %d], want symmetric [-10000, +10000]",
				fam.WorstCaseDeltaBP, fam.BestCaseDeltaBP)
		}
		if *resHigh.Overall.WorstCaseMacroDeltaBP != -10000 || *resHigh.Overall.BestCaseMacroDeltaBP != 10000 {
			t.Fatalf("overall Manski bounds=[%d, %d], want [-10000, +10000]",
				*resHigh.Overall.WorstCaseMacroDeltaBP, *resHigh.Overall.BestCaseMacroDeltaBP)
		}

		// Both PassBP metric and direction/arm-swap reversals must remain symmetric and exclude held pairs.
		cPass := cHigh
		cPass.Metric = pairs.MetricPassBP
		resPass, err := pairs.Match(cPass, obs)
		if err != nil {
			t.Fatalf("Match pass_bp: %v", err)
		}
		if resPass.Overall.Denominator != 0 || *resPass.Overall.WorstCaseMacroDeltaBP != -10000 || *resPass.Overall.BestCaseMacroDeltaBP != 10000 {
			t.Fatalf("pass_bp held exclusion mismatch: %+v", resPass.Overall)
		}
	})

	t.Run("mixed_family_and_confirmed_hard_failure_contrast", func(t *testing.T) {
		// fam_mix: rep 1 scored (+2000), rep 2 held with HardFailIDs (excluded -> [-10000, +10000]).
		// Family mean = +2000; worst = floor((2000 - 10000)/2) = -4000; best = ceil((2000 + 10000)/2) = +6000.
		// fam_confirmed: confirmed non-held hard failure on treatment (0 vs 8000 -> -8000, tight bounds [-8000, -8000]).
		heldRep2 := makeObs(t, obsOpt{familyID: "fam_mix", replicate: 2, armID: "arm_treat", scoreBP: intPtr(0), passed: boolPtr(false)})
		heldRep2.Grade.Adjudication = wire.AdjudicationHold
		heldRep2.Grade.HardFailIDs = []string{"fatal_chk"}

		confirmedHF := makeObs(t, obsOpt{familyID: "fam_confirmed", replicate: 1, armID: "arm_treat", scoreBP: intPtr(0), passed: boolPtr(false)})
		confirmedHF.Grade.Adjudication = wire.AdjudicationAuto
		confirmedHF.Grade.HardFailIDs = []string{"fatal_chk"}

		obs := []pairs.Observation{
			makeObs(t, obsOpt{familyID: "fam_mix", replicate: 1, armID: "arm_treat", scoreBP: intPtr(10000), passed: boolPtr(true)}),
			makeObs(t, obsOpt{familyID: "fam_mix", replicate: 1, armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
			heldRep2,
			makeObs(t, obsOpt{familyID: "fam_mix", replicate: 2, armID: "arm_base", scoreBP: intPtr(9000), passed: boolPtr(true)}),
			confirmedHF,
			makeObs(t, obsOpt{familyID: "fam_confirmed", replicate: 1, armID: "arm_base", scoreBP: intPtr(8000), passed: boolPtr(true)}),
		}

		cHigh := defaultContrast()
		const workers = 4
		results := make([]pairs.Result, workers)
		errs := make([]error, workers)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				results[idx], errs[idx] = pairs.Match(cHigh, obs)
			}(w)
		}
		wg.Wait()

		var baseDigest string
		for w := 0; w < workers; w++ {
			if errs[w] != nil {
				t.Fatalf("worker %d Match failed: %v", w, errs[w])
			}
			d, err := results[w].CanonicalDigest()
			if err != nil {
				t.Fatalf("worker %d CanonicalDigest: %v", w, err)
			}
			if w == 0 {
				baseDigest = d
			} else if d != baseDigest {
				t.Fatalf("worker %d digest %s != %s", w, d, baseDigest)
			}
		}

		res := results[0]
		if res.Overall.Denominator != 2 || res.Overall.MatchedPairs != 2 || res.Overall.MissingPairs != 1 {
			t.Fatalf("unexpected counts: %+v", res.Overall)
		}
		var famMix, famConf *pairs.FamilySummary
		for i := range res.Families {
			switch res.Families[i].FamilyID {
			case "fam_mix":
				famMix = &res.Families[i]
			case "fam_confirmed":
				famConf = &res.Families[i]
			}
		}
		if famMix == nil || *famMix.MeanDeltaBP != 2000 || famMix.WorstCaseDeltaBP != -4000 || famMix.BestCaseDeltaBP != 6000 {
			t.Fatalf("fam_mix unexpected: %+v", famMix)
		}
		if famConf == nil || *famConf.MeanDeltaBP != -8000 || famConf.WorstCaseDeltaBP != -8000 || famConf.BestCaseDeltaBP != -8000 {
			t.Fatalf("confirmed hard failure must have tight exact bounds [-8000, -8000]: %+v", famConf)
		}
		// Overall: macro=(-8000+2000)/2 = -3000; worst=floor((-4000 - 8000)/2) = -6000; best=ceil((6000 - 8000)/2) = -1000.
		if *res.Overall.MacroDeltaBP != -3000 || *res.Overall.WorstCaseMacroDeltaBP != -6000 || *res.Overall.BestCaseMacroDeltaBP != -1000 {
			t.Fatalf("overall unexpected: macro=%d bounds=[%d, %d]",
				*res.Overall.MacroDeltaBP, *res.Overall.WorstCaseMacroDeltaBP, *res.Overall.BestCaseMacroDeltaBP)
		}

		// Verify arm-swap and direction-reversal antisymmetry hold even with held HardFailIDs pair.
		cLow := cHigh
		cLow.Direction = pairs.DirectionLowerIsBetter
		resLow, err := pairs.Match(cLow, obs)
		if err != nil {
			t.Fatalf("Match lower: %v", err)
		}
		cSwap := cHigh
		cSwap.TreatmentArm, cSwap.BaselineArm = cHigh.BaselineArm, cHigh.TreatmentArm
		resSwap, err := pairs.Match(cSwap, obs)
		if err != nil {
			t.Fatalf("Match swap: %v", err)
		}
		for _, rev := range []pairs.Result{resLow, resSwap} {
			if *rev.Overall.WorstCaseMacroDeltaBP != -*res.Overall.BestCaseMacroDeltaBP ||
				*rev.Overall.BestCaseMacroDeltaBP != -*res.Overall.WorstCaseMacroDeltaBP {
				t.Fatalf("antisymmetry broken with held hard failure: orig=[%d,%d] rev=[%d,%d]",
					*res.Overall.WorstCaseMacroDeltaBP, *res.Overall.BestCaseMacroDeltaBP,
					*rev.Overall.WorstCaseMacroDeltaBP, *rev.Overall.BestCaseMacroDeltaBP)
			}
		}
	})

	t.Run("reject_inconsistent_hard_fail_observations", func(t *testing.T) {
		badNilHeld := makeObs(t, obsOpt{familyID: "f_bad1", armID: "arm_treat", nilGrade: false})
		badNilHeld.Grade.HardFailIDs = []string{"fatal"}
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{badNilHeld}); !errors.Is(err, pairs.ErrInvalidObservation) {
			t.Fatalf("expected ErrInvalidObservation for held HardFailIDs with nil score, got %v", err)
		}

		badNonZero := makeObs(t, obsOpt{familyID: "f_bad2", armID: "arm_treat", scoreBP: intPtr(8000), passed: boolPtr(true)})
		badNonZero.Grade.HardFailIDs = []string{"fatal"}
		if _, err := pairs.Match(defaultContrast(), []pairs.Observation{badNonZero}); !errors.Is(err, pairs.ErrInvalidObservation) {
			t.Fatalf("expected ErrInvalidObservation for HardFailIDs with non-zero score, got %v", err)
		}
	})
}
