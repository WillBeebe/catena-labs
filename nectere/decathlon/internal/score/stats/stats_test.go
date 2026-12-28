package stats_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/stats"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func bptr(b bool) *bool   { return &b }
func iptr(i int64) *int64 { return &i }

func TestStatisticalControls(t *testing.T) {
	// 1. Exact one-sided 95% zero-event upper limit: 298 insufficient, 299 below 1%.
	t.Run("ZeroEventUpperBound298vs299", func(t *testing.T) {
		b298, err := stats.ZeroEventUpperBound(298, 0, stats.DefaultConfidenceBP, stats.OnePercentScaled)
		if err != nil {
			t.Fatalf("ZeroEventUpperBound(298): %v", err)
		}
		if b298.BelowTarget || b298.Status != stats.ZeroEventStatusInsufficient {
			t.Fatalf("n=298 must be insufficient (>=1%%), got %+v", b298)
		}
		if b298.UpperScaled1e8 <= stats.OnePercentScaled {
			t.Fatalf("n=298 upper=%d must exceed %d", b298.UpperScaled1e8, stats.OnePercentScaled)
		}
		if b298.MinTrialsForTarget != 299 {
			t.Fatalf("min trials for 1%% at 95%% = %d, want 299", b298.MinTrialsForTarget)
		}

		b299, err := stats.ZeroEventUpperBound(299, 0, stats.DefaultConfidenceBP, stats.OnePercentScaled)
		if err != nil {
			t.Fatalf("ZeroEventUpperBound(299): %v", err)
		}
		if !b299.BelowTarget || b299.Status != stats.ZeroEventStatusBelowTarget {
			t.Fatalf("n=299 must be below 1%%, got %+v", b299)
		}
		if b299.UpperScaled1e8 >= stats.OnePercentScaled {
			t.Fatalf("n=299 upper=%d must be < %d", b299.UpperScaled1e8, stats.OnePercentScaled)
		}

		// Exact n=1 at 95%: 1 - 0.05 = 0.95.
		b1, err := stats.ZeroEventUpperBound(1, 0, 9500, stats.OnePercentScaled)
		if err != nil || b1.UpperScaled1e8 != 95_000_000 {
			t.Fatalf("n=1 upper=%+v err=%v, want 95000000", b1, err)
		}

		// Continuity across exact (4096) -> bracket (4097) handoff, independently
		// checked against big.Int.Exp: alphaDen * (S - u)^n <= alphaNum * S^n < alphaDen * (S - (u-1))^n.
		b4096, err := stats.ZeroEventUpperBound(4096, 0, 9500, stats.OnePercentScaled)
		if err != nil {
			t.Fatalf("ZeroEventUpperBound(4096): %v", err)
		}
		b4097, err := stats.ZeroEventUpperBound(4097, 0, 9500, stats.OnePercentScaled)
		if err != nil {
			t.Fatalf("ZeroEventUpperBound(4097): %v", err)
		}
		if b4097.UpperScaled1e8 >= b4096.UpperScaled1e8 {
			t.Fatalf("expected strict decrease 4096 (%d) -> 4097 (%d)", b4096.UpperScaled1e8, b4097.UpperScaled1e8)
		}
		for _, tc := range []struct {
			n int64
			u int64
		}{{298, b298.UpperScaled1e8}, {299, b299.UpperScaled1e8}, {4096, b4096.UpperScaled1e8}, {4097, b4097.UpperScaled1e8}} {
			exp := big.NewInt(tc.n)
			rhs := new(big.Int).Exp(big.NewInt(stats.ProbScale), exp, nil)
			lhsAtU := new(big.Int).Mul(big.NewInt(20), new(big.Int).Exp(big.NewInt(stats.ProbScale-tc.u), exp, nil))
			lhsPrev := new(big.Int).Mul(big.NewInt(20), new(big.Int).Exp(big.NewInt(stats.ProbScale-(tc.u-1)), exp, nil))
			if lhsAtU.Cmp(rhs) > 0 || lhsPrev.Cmp(rhs) <= 0 {
				t.Fatalf("n=%d u=%d is not the exact ceiling of 10^8*(1-0.05^(1/n))", tc.n, tc.u)
			}
		}

		// Large n (> 4096) high-precision bracket path and MaxInt64 overflow safety.
		b10k, err := stats.ZeroEventUpperBound(10_000, 0, 9500, stats.OnePercentScaled)
		if err != nil || !b10k.BelowTarget || b10k.UpperScaled1e8 != 29_953 {
			t.Fatalf("n=10000 upper=%+v err=%v (expected exact ceil 29953)", b10k, err)
		}
		bMax, err := stats.ZeroEventUpperBound(math.MaxInt64, 0, 9500, stats.OnePercentScaled)
		if err != nil || !bMax.BelowTarget || bMax.UpperScaled1e8 != 1 {
			t.Fatalf("n=MaxInt64 upper=%+v err=%v (expected ceil 1)", bMax, err)
		}
		if got := stats.FormatScaled(math.MinInt64); got != "-92233720368.54775808" {
			t.Fatalf("FormatScaled(MinInt64)=%q, want -92233720368.54775808", got)
		}

		// Non-zero events rejected explicitly.
		if _, err := stats.ZeroEventUpperBound(500, 1, 9500, stats.OnePercentScaled); !errors.Is(err, stats.ErrNonZeroEvents) {
			t.Fatalf("expected ErrNonZeroEvents when events > 0, got %v", err)
		}
		if _, err := stats.ZeroEventUpperBound(0, 0, 9500, stats.OnePercentScaled); !errors.Is(err, stats.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput when trials == 0, got %v", err)
		}
		t.Logf("zero-event 95%%: n=298 -> %s (%s), n=299 -> %s (%s), n=10000 -> %s",
			b298.UpperDecimal, b298.Status, b299.UpperDecimal, b299.Status, b10k.UpperDecimal)
	})

	// 2. Exact Holm-Bonferroni at alpha = 0.05 = 1/20.
	t.Run("HolmBonferroniAt005", func(t *testing.T) {
		// m=4, alpha=0.05: thresholds 0.0125, 0.01666..., 0.025, 0.05.
		// p = [0.01, 0.02, 0.022, 0.04] -> rank 1 (0.04 <= 0.05) rejected;
		// rank 2 (0.02*3 = 0.06 > 0.05) stops step-down -> ranks 2,3,4 NOT rejected!
		inputs := []stats.ScaledPInput{
			{ID: "c4", PScaled1e8: 4_000_000},
			{ID: "c1", PScaled1e8: 1_000_000},
			{ID: "c3", PScaled1e8: 2_200_000},
			{ID: "c2", PScaled1e8: 2_000_000},
		}
		res, err := stats.AdjustHolmScaled(inputs, stats.DefaultAlphaNum, stats.DefaultAlphaDen)
		if err != nil {
			t.Fatalf("AdjustHolmScaled: %v", err)
		}
		if res.RejectedCount != 1 {
			t.Fatalf("RejectedCount=%d, want 1; entries=%+v", res.RejectedCount, res.Entries)
		}
		for _, e := range res.Entries {
			wantRej := e.ID == "c1"
			if e.Rejected != wantRej {
				t.Fatalf("entry %s rejected=%v, want %v (adj=%s)", e.ID, e.Rejected, wantRej, e.AdjustedPDecimal)
			}
		}
		// Monotonicity check: c3 raw 0.022*2=0.044 must be raised to max(0.06, 0.044)=0.06.
		if res.Entries[2].AdjustedPScaled != 6_000_000 {
			t.Fatalf("c3 adjusted=%d, want 6000000 (monotonic step-down)", res.Entries[2].AdjustedPScaled)
		}

		// Order independence: reversing input gives identical canonical JSON.
		rev := slices.Clone(inputs)
		slices.Reverse(rev)
		resRev, err := stats.AdjustHolmScaled(rev, stats.DefaultAlphaNum, stats.DefaultAlphaDen)
		if err != nil {
			t.Fatal(err)
		}
		j1, err := wire.CanonicalMarshal(res)
		if err != nil {
			t.Fatal(err)
		}
		j2, err := wire.CanonicalMarshal(resRev)
		if err != nil {
			t.Fatal(err)
		}
		if string(j1) != string(j2) {
			t.Fatalf("Holm output depended on input order")
		}

		// Tied p-values must receive identical adjusted p-values and rejection decisions.
		tiedPass, err := stats.AdjustHolmScaled([]stats.ScaledPInput{
			{ID: "b", PScaled1e8: 2_000_000},
			{ID: "a", PScaled1e8: 2_000_000},
		}, 1, 20)
		if err != nil || tiedPass.RejectedCount != 2 || tiedPass.Entries[0].AdjustedPScaled != 4_000_000 || tiedPass.Entries[1].AdjustedPScaled != 4_000_000 {
			t.Fatalf("tied Holm pass unexpected: %+v err=%v", tiedPass, err)
		}
		tiedFail, err := stats.AdjustHolmScaled([]stats.ScaledPInput{
			{ID: "b", PScaled1e8: 3_000_000},
			{ID: "a", PScaled1e8: 3_000_000},
		}, 1, 20)
		if err != nil || tiedFail.RejectedCount != 0 || tiedFail.Entries[0].AdjustedPScaled != 6_000_000 || tiedFail.Entries[1].AdjustedPScaled != 6_000_000 {
			t.Fatalf("tied Holm fail unexpected: %+v err=%v", tiedFail, err)
		}
	})

	// 3. Exact paired McNemar binomial counts.
	t.Run("ExactMcNemar", func(t *testing.T) {
		p0, err := stats.ExactMcNemar(0, 0)
		if err != nil || p0.Scaled1e8 != stats.ProbScale {
			t.Fatalf("0-0 p=%+v err=%v", p0, err)
		}
		// 5-0: 2/32 = 1/16 = 0.0625 (> 0.05)
		p5, err := stats.ExactMcNemar(5, 0)
		if err != nil || p5.Num != "1" || p5.Den != "16" || p5.Scaled1e8 != 6_250_000 {
			t.Fatalf("5-0 p=%+v err=%v, want 1/16", p5, err)
		}
		// 6-0: 2/64 = 1/32 = 0.03125 (< 0.05)
		p6, err := stats.ExactMcNemar(6, 0)
		if err != nil || p6.Num != "1" || p6.Den != "32" || p6.Scaled1e8 != 3_125_000 {
			t.Fatalf("6-0 p=%+v err=%v, want 1/32", p6, err)
		}
		// 7-1: 2*(1+8)/256 = 18/256 = 9/128 = 0.0703125
		p71, err := stats.ExactMcNemar(7, 1)
		if err != nil || p71.Num != "9" || p71.Den != "128" || p71.Scaled1e8 != 7_031_250 {
			t.Fatalf("7-1 p=%+v err=%v, want 9/128", p71, err)
		}
	})

	// 4. Repeats inside one root family are NEVER treated as independent;
	// majority-of-three collapsing, missing pairs, and sparse/tied/fixture refusal.
	t.Run("RepeatsNotIndependentAndMajorityOfThree", func(t *testing.T) {
		// 1 single root family with 30 repeated wins MUST still count as ScoredRoots=1, Wins=1!
		oneRootManyRepeats := make([]stats.PairedObservation, 0, 30)
		for r := int64(1); r <= 30; r++ {
			oneRootManyRepeats = append(oneRootManyRepeats, stats.PairedObservation{
				Domain: wire.DomainGraph, FamilyID: "fam_g01", VariantID: "base", Condition: "base",
				Replicate: r, PairKey: fmt.Sprintf("pk_%d", r), Origin: wire.OriginControlled,
				TreatmentPass: bptr(true), BaselinePass: bptr(false),
				TreatmentBP: iptr(10000), BaselineBP: iptr(0),
			})
		}
		decs, _, err := stats.EvaluateContrastFamily(stats.ContrastConfig{
			Paired:    stats.PairedOptions{RequireMajorityOfThree: true},
			Bootstrap: stats.BootstrapConfig{Seed: 41, ProtocolSHA: "proto_test"},
		}, []stats.ContrastSpec{{ContrastID: "single_root", Observations: oneRootManyRepeats}})
		if err != nil {
			t.Fatalf("EvaluateContrastFamily: %v", err)
		}
		d := decs[0]
		if d.Counts.ScoredRoots != 1 || d.Counts.Wins != 1 || d.Counts.TotalObservations != 30 {
			t.Fatalf("repeats leaked as independent roots: %+v", d.Counts)
		}
		if d.HasWinner || d.Outcome != stats.OutcomeHoldSparse || d.Recommendation != wire.RecommendCollectMore {
			t.Fatalf("single repeated root must NOT declare a winner: has_winner=%v outcome=%q rec=%q", d.HasWinner, d.Outcome, d.Recommendation)
		}

		// Majority-of-three: treatment 2/3 pass, baseline 1/3 pass -> 1 win (not 2 wins).
		majObs := []stats.PairedObservation{
			{Domain: wire.DomainAgreement, FamilyID: "fam_a01", PairKey: "p1", Origin: wire.OriginControlled, TreatmentPass: bptr(true), BaselinePass: bptr(true), TreatmentBP: iptr(10000), BaselineBP: iptr(10000)},
			{Domain: wire.DomainAgreement, FamilyID: "fam_a01", PairKey: "p2", Origin: wire.OriginControlled, TreatmentPass: bptr(true), BaselinePass: bptr(false), TreatmentBP: iptr(10000), BaselineBP: iptr(0)},
			{Domain: wire.DomainAgreement, FamilyID: "fam_a01", PairKey: "p3", Origin: wire.OriginControlled, TreatmentPass: bptr(false), BaselinePass: bptr(false), TreatmentBP: iptr(0), BaselineBP: iptr(0)},
			// Root with only 2 replicates under RequireMajorityOfThree -> inconclusive.
			{Domain: wire.DomainAgreement, FamilyID: "fam_a02", PairKey: "p1", Origin: wire.OriginControlled, TreatmentPass: bptr(true), BaselinePass: bptr(false)},
			{Domain: wire.DomainAgreement, FamilyID: "fam_a02", PairKey: "p2", Origin: wire.OriginControlled, TreatmentPass: bptr(true), BaselinePass: bptr(false)},
			// Root with half-missing pair -> missing.
			{Domain: wire.DomainAgreement, FamilyID: "fam_a03", PairKey: "p1", Origin: wire.OriginControlled, TreatmentPass: bptr(true), BaselinePass: nil},
		}
		pc, err := stats.SummarizePaired(majObs, stats.PairedOptions{RequireMajorityOfThree: true})
		if err != nil {
			t.Fatal(err)
		}
		if pc.Wins != 1 || pc.InconclusiveRoots != 1 || pc.MissingRoots != 1 || pc.ScoredRoots != 2 || pc.TiesTotal != 0 {
			t.Fatalf("unexpected majority-of-three counts: %+v", pc)
		}
		if pc.TiesTotal != pc.TiesBothPass+pc.TiesBothFail || pc.Wins+pc.Losses+pc.TiesTotal+pc.InconclusiveRoots != pc.ScoredRoots {
			t.Fatalf("paired count partition invariant broken: %+v", pc)
		}

		// Duplicate pair key rejected.
		if _, err := stats.SummarizePaired([]stats.PairedObservation{majObs[0], majObs[0]}, stats.PairedOptions{}); !errors.Is(err, stats.ErrDuplicatePair) {
			t.Fatalf("expected ErrDuplicatePair on duplicate pair_key, got %v", err)
		}
	})

	// 5. Fixture evidence NEVER promotes; controlled significant evidence -> candidate_for_review;
	// tied evidence -> hold:tied_or_inconclusive; bootstrap 10,000 resamples is deterministic & order-invariant.
	t.Run("BootstrapDeterminismOriginAndHolmGating", func(t *testing.T) {
		buildControlled := func(origin string, nWin, nLoss int) []stats.PairedObservation {
			obs := make([]stats.PairedObservation, 0, (nWin+nLoss)*3)
			domains := []string{wire.DomainGraph, wire.DomainAgreement}
			for i := 0; i < nWin+nLoss; i++ {
				dom := domains[i%2]
				fam := fmt.Sprintf("fam_%02d", i)
				win := i < nWin
				for r := int64(1); r <= 3; r++ {
					tPass, bPass := win, !win
					tBP, bBP := int64(0), int64(10000)
					if win {
						tBP, bBP = 10000, 0
					}
					obs = append(obs, stats.PairedObservation{
						Domain: dom, FamilyID: fam, PairKey: fmt.Sprintf("r%d", r), Replicate: r,
						Origin: origin, TreatmentPass: bptr(tPass), BaselinePass: bptr(bPass),
						TreatmentBP: iptr(tBP), BaselineBP: iptr(bBP),
					})
				}
			}
			return obs
		}

		// 10-0 controlled (p=1/512, rank 1, mult 4 -> 1/128),
		// 10-0 fixture (p=1/512, rank 2, mult 3 -> 3/512, still blocked by hold:synthetic),
		// 6-0 controlled (p=1/32, rank 3, mult 2 -> 1/16 = 0.0625 > 0.05 -> Holm hold),
		// 6-6 controlled tied (p=1, rank 4, mult 1 -> 1.0 -> tied hold).
		specs := []stats.ContrastSpec{
			{ContrastID: "ctrl_strong", Observations: buildControlled(wire.OriginControlled, 10, 0)},
			{ContrastID: "fixture_strong", Observations: buildControlled(wire.OriginFixture, 10, 0)},
			{ContrastID: "ctrl_tied", Observations: buildControlled(wire.OriginControlled, 6, 6)},
			{ContrastID: "ctrl_marginal", Observations: buildControlled(wire.OriginControlled, 6, 0)},
		}
		cfg := stats.ContrastConfig{
			Paired:    stats.PairedOptions{RequireMajorityOfThree: true},
			Bootstrap: stats.BootstrapConfig{Seed: 41, ProtocolSHA: "proto_v1", Resamples: stats.DefaultBootstrapResamples},
		}
		decs, _, err := stats.EvaluateContrastFamily(cfg, specs)
		if err != nil {
			t.Fatalf("EvaluateContrastFamily: %v", err)
		}
		byID := make(map[string]stats.ContrastDecision, len(decs))
		for _, d := range decs {
			byID[d.ContrastID] = d
		}
		if !byID["ctrl_strong"].HasWinner || byID["ctrl_strong"].Recommendation != wire.RecommendCandidateForReview || byID["ctrl_strong"].Outcome != stats.OutcomeCandidateForReview || byID["ctrl_strong"].WinnerArm != "treatment" {
			t.Fatalf("ctrl_strong should be candidate_for_review (treatment): %+v", byID["ctrl_strong"])
		}
		if byID["fixture_strong"].HasWinner || byID["fixture_strong"].Recommendation != wire.HoldSynthetic || byID["fixture_strong"].Outcome != stats.OutcomeHoldSynthetic {
			t.Fatalf("fixture_strong MUST be hold:synthetic: %+v", byID["fixture_strong"])
		}
		if byID["ctrl_tied"].HasWinner || byID["ctrl_tied"].Recommendation != wire.RecommendHold || byID["ctrl_tied"].Outcome != stats.OutcomeHoldTied {
			t.Fatalf("ctrl_tied MUST be hold:tied_or_inconclusive: %+v", byID["ctrl_tied"])
		}
		if byID["ctrl_marginal"].HasWinner || byID["ctrl_marginal"].Recommendation != wire.RecommendHold || byID["ctrl_marginal"].Outcome != stats.OutcomeHoldMultiplicity || byID["ctrl_marginal"].Holm.AdjustedPScaled != 6_250_000 {
			t.Fatalf("ctrl_marginal MUST be hold:multiplicity_not_significant (adj=0.0625): %+v", byID["ctrl_marginal"])
		}

		// Non-controlled origins (historical, observational), mixed fixture+controlled,
		// direction disagreement (binary win with negative BP), and baseline winner (0-10).
		mixedObs := slices.Clone(buildControlled(wire.OriginControlled, 10, 0))
		mixedObs[0].Origin = wire.OriginFixture
		disagreeObs := slices.Clone(buildControlled(wire.OriginControlled, 10, 0))
		for i := range disagreeObs {
			disagreeObs[i].TreatmentBP = iptr(2000)
			disagreeObs[i].BaselineBP = iptr(8000)
		}
		extraSpecs := []stats.ContrastSpec{
			{ContrastID: "hist_strong", Observations: buildControlled(wire.OriginHistorical, 10, 0)},
			{ContrastID: "obs_strong", Observations: buildControlled(wire.OriginObservational, 10, 0)},
			{ContrastID: "mixed_strong", Observations: mixedObs},
			{ContrastID: "disagree_sign", Observations: disagreeObs},
			{ContrastID: "base_wins", Observations: buildControlled(wire.OriginControlled, 0, 10)},
		}
		extraDecs, _, err := stats.EvaluateContrastFamily(cfg, extraSpecs)
		if err != nil {
			t.Fatalf("extra EvaluateContrastFamily: %v", err)
		}
		extraByID := make(map[string]stats.ContrastDecision, len(extraDecs))
		for _, d := range extraDecs {
			extraByID[d.ContrastID] = d
		}
		if extraByID["hist_strong"].HasWinner || extraByID["hist_strong"].Recommendation != wire.RecommendHold || extraByID["hist_strong"].Outcome != stats.OutcomeHoldUncontrolled {
			t.Fatalf("historical must hold uncontrolled: %+v", extraByID["hist_strong"])
		}
		if extraByID["obs_strong"].HasWinner || extraByID["obs_strong"].Recommendation != wire.RecommendHold || extraByID["obs_strong"].Outcome != stats.OutcomeHoldUncontrolled {
			t.Fatalf("observational must hold uncontrolled: %+v", extraByID["obs_strong"])
		}
		if extraByID["mixed_strong"].HasWinner || extraByID["mixed_strong"].Recommendation != wire.HoldSynthetic || extraByID["mixed_strong"].Outcome != stats.OutcomeHoldSynthetic {
			t.Fatalf("mixed fixture+controlled must hold synthetic: %+v", extraByID["mixed_strong"])
		}
		if extraByID["disagree_sign"].HasWinner || extraByID["disagree_sign"].Recommendation != wire.RecommendHold || extraByID["disagree_sign"].Outcome != stats.OutcomeHoldTied {
			t.Fatalf("disagreeing binary vs BP direction must hold: %+v", extraByID["disagree_sign"])
		}
		if !extraByID["base_wins"].HasWinner || extraByID["base_wins"].WinnerArm != "baseline" {
			t.Fatalf("0-10 controlled must identify baseline winner: %+v", extraByID["base_wins"])
		}

		// Stratification proof: domain A has 10 roots of +10000, domain B has 10 roots of -10000.
		// Stratified resampling keeps every resample exactly 0; unstratified must span (-, +).
		stratRoots := make([]stats.RootSummary, 0, 20)
		for i := 0; i < 10; i++ {
			stratRoots = append(stratRoots,
				stats.RootSummary{Domain: wire.DomainGraph, FamilyID: fmt.Sprintf("g%d", i), DiffSumBP: 10000, DiffCount: 1, Scored: true},
				stats.RootSummary{Domain: wire.DomainAgreement, FamilyID: fmt.Sprintf("a%d", i), DiffSumBP: -10000, DiffCount: 1, Scored: true},
			)
		}
		bStrat, err := stats.BootstrapPaired(stratRoots, cfg.Bootstrap)
		if err != nil || *bStrat.CILowBP != 0 || *bStrat.CIHighBP != 0 {
			t.Fatalf("stratified bootstrap must cancel opposite constant domains to [0,0], got %+v err=%v", bStrat, err)
		}
		unstratCfg := cfg.Bootstrap
		unstrat := false
		unstratCfg.StratifyByDomain = &unstrat
		bUnstrat, err := stats.BootstrapPaired(stratRoots, unstratCfg)
		if err != nil || *bUnstrat.CILowBP >= 0 || *bUnstrat.CIHighBP <= 0 {
			t.Fatalf("unstratified bootstrap must span (-,+), got %+v err=%v", bUnstrat, err)
		}

		// Antisymmetry under sign swap on non-degenerate roots.
		posRoots := []stats.RootSummary{
			{Domain: wire.DomainGraph, FamilyID: "r1", DiffSumBP: 8000, DiffCount: 1, Scored: true},
			{Domain: wire.DomainGraph, FamilyID: "r2", DiffSumBP: 4000, DiffCount: 1, Scored: true},
			{Domain: wire.DomainGraph, FamilyID: "r3", DiffSumBP: -1000, DiffCount: 1, Scored: true},
			{Domain: wire.DomainAgreement, FamilyID: "r4", DiffSumBP: 9000, DiffCount: 1, Scored: true},
			{Domain: wire.DomainAgreement, FamilyID: "r5", DiffSumBP: 2000, DiffCount: 1, Scored: true},
			{Domain: wire.DomainAgreement, FamilyID: "r6", DiffSumBP: 5000, DiffCount: 1, Scored: true},
		}
		negRoots := slices.Clone(posRoots)
		for i := range negRoots {
			negRoots[i].DiffSumBP = -negRoots[i].DiffSumBP
		}
		bpPos, err := stats.BootstrapPaired(posRoots, cfg.Bootstrap)
		if err != nil {
			t.Fatal(err)
		}
		bpNeg, err := stats.BootstrapPaired(negRoots, cfg.Bootstrap)
		if err != nil {
			t.Fatal(err)
		}
		if *bpNeg.PointEffectBP != -*bpPos.PointEffectBP || *bpNeg.CILowBP != -*bpPos.CIHighBP || *bpNeg.CIHighBP != -*bpPos.CILowBP {
			t.Fatalf("bootstrap not antisymmetric: pos=[%d,%d,%d] neg=[%d,%d,%d]",
				*bpPos.PointEffectBP, *bpPos.CILowBP, *bpPos.CIHighBP,
				*bpNeg.PointEffectBP, *bpNeg.CILowBP, *bpNeg.CIHighBP)
		}

		// Direct BootstrapPaired rejects duplicate root keys and out-of-range DiffSumBP.
		if _, err := stats.BootstrapPaired([]stats.RootSummary{posRoots[0], posRoots[0]}, cfg.Bootstrap); !errors.Is(err, stats.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput on duplicate scored root, got %v", err)
		}
		badRoot := posRoots[0]
		badRoot.DiffSumBP = math.MaxInt64
		if _, err := stats.BootstrapPaired([]stats.RootSummary{badRoot}, cfg.Bootstrap); !errors.Is(err, stats.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput on out-of-range DiffSumBP, got %v", err)
		}

		// Order invariance of 10,000-resample stratified bootstrap on non-degenerate roots
		// and on reversed raw observations.
		revPos := slices.Clone(posRoots)
		slices.Reverse(revPos)
		bpRev, err := stats.BootstrapPaired(revPos, cfg.Bootstrap)
		if err != nil {
			t.Fatal(err)
		}
		raw1, err := wire.CanonicalMarshal(bpPos)
		if err != nil {
			t.Fatal(err)
		}
		raw2, err := wire.CanonicalMarshal(bpRev)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw1) != string(raw2) || bpPos.Resamples != 10_000 || !bpPos.StratifiedByDomain {
			t.Fatalf("bootstrap not deterministic/order-invariant: %s vs %s", raw1, raw2)
		}
		revObs := slices.Clone(specs[2].Observations)
		slices.Reverse(revObs)
		pc1, _ := stats.SummarizePaired(specs[2].Observations, cfg.Paired)
		pc2, _ := stats.SummarizePaired(revObs, cfg.Paired)
		t1, _ := wire.CanonicalMarshal(pc1)
		t2, _ := wire.CanonicalMarshal(pc2)
		if string(t1) != string(t2) {
			t.Fatalf("SummarizePaired not order-invariant")
		}

		// Verify all ContrastDecision structs marshal strictly with zero floats
		// and print canonical digest of the primary 4-contrast family decision.
		decBytes, err := wire.CanonicalMarshal(decs)
		if err != nil {
			t.Fatalf("canonical marshal decisions failed (check float literals): %v", err)
		}
		sum := sha256.Sum256(decBytes)
		t.Logf("family4 canonical sha256=%s pos_ci=[%d,%d] point=%d", hex.EncodeToString(sum[:]), *bpPos.CILowBP, *bpPos.CIHighBP, *bpPos.PointEffectBP)

		// Reject invalid Holm p-value > 1.
		if _, err := stats.AdjustHolm([]stats.HolmInput{{ID: "bad", PNum: big.NewInt(3), PDen: big.NewInt(2)}}, 1, 20); err == nil {
			t.Fatal("expected error on Holm p-value > 1")
		}
	})
}
