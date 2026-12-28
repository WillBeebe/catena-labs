package pairs

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type familyMeta struct {
	domain string
	tier   string
}

type pairBucket struct {
	treatment *Observation
	baseline  *Observation
}

// Match validates all observations against contrast, pairs matching
// (treatment, baseline) observations on canonical wire.Slot PairKey plus
// budget, tools digest, and (when configured) stage input digest, averages
// repeats within each root family using exact rational arithmetic, and
// returns unweighted family-level macro-averages overall and by domain/tier.
//
// Match never mutates caller inputs and is strictly invariant to input order.
func Match(contrast Contrast, observations []Observation) (Result, error) {
	if err := contrast.Validate(); err != nil {
		return Result{}, err
	}

	seenSlots := make(map[string]bool, len(observations))
	famMeta := make(map[string]familyMeta)
	buckets := make(map[string]*pairBucket)
	siblingPairKeys := make(map[string]bool)
	rootPairKeys := make(map[string]bool)
	exclusionCounts := make(map[string]int64)

	var protocolSHA string
	var origin string
	var siblingExcluded int64

	for i := range observations {
		obs := observations[i]
		if err := obs.Validate(); err != nil {
			return Result{}, fmt.Errorf("observation[%d]: %w", i, err)
		}
		if seenSlots[obs.Slot.SlotID] {
			return Result{}, fmt.Errorf("%w: %s", ErrDuplicateSlot, obs.Slot.SlotID)
		}
		seenSlots[obs.Slot.SlotID] = true

		if protocolSHA == "" {
			protocolSHA = obs.Slot.ProtocolSHA
		} else if obs.Slot.ProtocolSHA != protocolSHA {
			return Result{}, fmt.Errorf("%w: got %s want %s", ErrMixedProtocol, obs.Slot.ProtocolSHA, protocolSHA)
		}
		if origin == "" {
			origin = obs.Origin
		} else if obs.Origin != origin {
			return Result{}, fmt.Errorf("%w: got %q want %q", ErrMixedOrigin, obs.Origin, origin)
		}

		if prev, ok := famMeta[obs.Slot.FamilyID]; ok {
			if prev.domain != obs.Domain || prev.tier != obs.Tier {
				return Result{}, fmt.Errorf("%w: family %q has (%s,%s) and (%s,%s)",
					ErrConflictingMeta, obs.Slot.FamilyID, prev.domain, prev.tier, obs.Domain, obs.Tier)
			}
		} else {
			famMeta[obs.Slot.FamilyID] = familyMeta{domain: obs.Domain, tier: obs.Tier}
		}

		if obs.Slot.Stage != contrast.Stage {
			continue
		}
		isTreat := obs.Slot.ArmID == contrast.TreatmentArm
		isBase := obs.Slot.ArmID == contrast.BaselineArm
		if !isTreat && !isBase {
			continue
		}

		if obs.IsSiblingControl {
			if rootPairKeys[obs.Slot.PairKey] {
				return Result{}, fmt.Errorf("%w: pair_key %s mixes sibling_control and root observations", ErrConflictingMeta, obs.Slot.PairKey)
			}
			siblingPairKeys[obs.Slot.PairKey] = true
			var err error
			siblingExcluded, err = CheckedAddInt64(siblingExcluded, 1)
			if err != nil {
				return Result{}, err
			}
			exclusionCounts[ExcludeSiblingControl], err = CheckedAddInt64(exclusionCounts[ExcludeSiblingControl], 1)
			if err != nil {
				return Result{}, err
			}
			continue
		}
		if siblingPairKeys[obs.Slot.PairKey] {
			return Result{}, fmt.Errorf("%w: pair_key %s mixes sibling_control and root observations", ErrConflictingMeta, obs.Slot.PairKey)
		}
		rootPairKeys[obs.Slot.PairKey] = true

		b := buckets[obs.Slot.PairKey]
		if b == nil {
			b = &pairBucket{}
			buckets[obs.Slot.PairKey] = b
		}
		cp := obs
		if isTreat {
			b.treatment = &cp
		} else {
			b.baseline = &cp
		}
	}

	pairKeys := make([]string, 0, len(buckets))
	for pk := range buckets {
		pairKeys = append(pairKeys, pk)
	}
	slices.Sort(pairKeys)

	matched := make([]MatchedPair, 0, len(pairKeys))
	excluded := make([]ExcludedPair, 0)
	recordExclude := func(ep ExcludedPair) error {
		excluded = append(excluded, ep)
		var err error
		exclusionCounts[ep.Reason], err = CheckedAddInt64(exclusionCounts[ep.Reason], 1)
		return err
	}

	for _, pk := range pairKeys {
		b := buckets[pk]
		switch {
		case b.treatment == nil:
			base := b.baseline
			if err := recordExclude(ExcludedPair{
				PairKey:             pk,
				FamilyID:            base.Slot.FamilyID,
				VariantID:           base.Slot.VariantID,
				Condition:           base.Slot.Condition,
				Domain:              base.Domain,
				Tier:                base.Tier,
				Replicate:           base.Slot.Replicate,
				Reason:              ExcludeMissingTreatment,
				BaselineSlotID:      base.Slot.SlotID,
				BaselineTermination: base.Termination,
			}); err != nil {
				return Result{}, err
			}
			continue

		case b.baseline == nil:
			treat := b.treatment
			if err := recordExclude(ExcludedPair{
				PairKey:              pk,
				FamilyID:             treat.Slot.FamilyID,
				VariantID:            treat.Slot.VariantID,
				Condition:            treat.Slot.Condition,
				Domain:               treat.Domain,
				Tier:                 treat.Tier,
				Replicate:            treat.Slot.Replicate,
				Reason:               ExcludeMissingBaseline,
				TreatmentSlotID:      treat.Slot.SlotID,
				TreatmentTermination: treat.Termination,
			}); err != nil {
				return Result{}, err
			}
			continue
		}

		treat := b.treatment
		base := b.baseline
		if treat.Slot.CaseID != base.Slot.CaseID {
			return Result{}, fmt.Errorf("%w: pair_key %s has conflicting case_id %q vs %q",
				ErrConflictingMeta, pk, treat.Slot.CaseID, base.Slot.CaseID)
		}

		makeEx := func(reason string) ExcludedPair {
			return ExcludedPair{
				PairKey:              pk,
				FamilyID:             treat.Slot.FamilyID,
				VariantID:            treat.Slot.VariantID,
				Condition:            treat.Slot.Condition,
				Domain:               treat.Domain,
				Tier:                 treat.Tier,
				Replicate:            treat.Slot.Replicate,
				Reason:               reason,
				TreatmentSlotID:      treat.Slot.SlotID,
				BaselineSlotID:       base.Slot.SlotID,
				TreatmentTermination: treat.Termination,
				BaselineTermination:  base.Termination,
			}
		}

		if treat.Slot.LimitID != base.Slot.LimitID {
			if err := recordExclude(makeEx(ExcludeLimitMismatch)); err != nil {
				return Result{}, err
			}
			continue
		}
		if treat.ToolsSHA != base.ToolsSHA {
			if err := recordExclude(makeEx(ExcludeToolsMismatch)); err != nil {
				return Result{}, err
			}
			continue
		}
		if contrast.RequireStageInputMatch && treat.Slot.StageInputSHA != base.Slot.StageInputSHA {
			if err := recordExclude(makeEx(ExcludeStageInputMismatch)); err != nil {
				return Result{}, err
			}
			continue
		}

		tVal, tPass, tOK := extractScore(*treat, contrast.Metric)
		bVal, bPass, bOK := extractScore(*base, contrast.Metric)
		switch {
		case !tOK && !bOK:
			if err := recordExclude(makeEx(ExcludeBothUnscored)); err != nil {
				return Result{}, err
			}
			continue
		case !tOK:
			if err := recordExclude(makeEx(ExcludeTreatmentUnscored)); err != nil {
				return Result{}, err
			}
			continue
		case !bOK:
			if err := recordExclude(makeEx(ExcludeBaselineUnscored)); err != nil {
				return Result{}, err
			}
			continue
		}

		deltaBP, err := orientedDelta(tVal, bVal, contrast.Direction)
		if err != nil {
			return Result{}, err
		}
		tPassBP := boolToBP(tPass)
		bPassBP := boolToBP(bPass)
		passDeltaBP, err := orientedDelta(tPassBP, bPassBP, contrast.Direction)
		if err != nil {
			return Result{}, err
		}

		matched = append(matched, MatchedPair{
			PairKey:               pk,
			FamilyID:              treat.Slot.FamilyID,
			CaseID:                treat.Slot.CaseID,
			VariantID:             treat.Slot.VariantID,
			Condition:             treat.Slot.Condition,
			Domain:                treat.Domain,
			Tier:                  treat.Tier,
			Replicate:             treat.Slot.Replicate,
			Stage:                 contrast.Stage,
			PacketSHA:             treat.Slot.PacketSHA,
			StageInputSHA:         treat.Slot.StageInputSHA,
			BaselineStageInputSHA: base.Slot.StageInputSHA,
			LimitID:               treat.Slot.LimitID,
			ToolsSHA:              treat.ToolsSHA,
			TreatmentSlotID:       treat.Slot.SlotID,
			BaselineSlotID:        base.Slot.SlotID,
			TreatmentValueBP:      tVal,
			BaselineValueBP:       bVal,
			DeltaBP:               deltaBP,
			Outcome:               signToOutcome(cmp.Compare(deltaBP, int64(0))),
			TreatmentPassed:       tPass,
			BaselinePassed:        bPass,
			PassDeltaBP:           passDeltaBP,
			PassOutcome:           signToOutcome(cmp.Compare(passDeltaBP, int64(0))),
		})
	}

	sortMatchedPairs(matched)
	sortExcludedPairs(excluded)

	famList, err := aggregateFamilies(matched, excluded, famMeta)
	if err != nil {
		return Result{}, err
	}

	families := make([]FamilySummary, len(famList))
	for i, fe := range famList {
		families[i] = fe.summary
	}

	overall, err := buildStratum("overall", "", "", famList, excluded)
	if err != nil {
		return Result{}, err
	}
	byDomain, byTier, byDomainTier, err := buildStratifiedSummaries(famList, excluded)
	if err != nil {
		return Result{}, err
	}

	res := Result{
		Kind:                    KindMatchedPairs,
		ProtocolSHA:             protocolSHA,
		Origin:                  origin,
		Contrast:                contrast,
		Overall:                 overall,
		ByDomain:                byDomain,
		ByTier:                  byTier,
		ByDomainTier:            byDomainTier,
		Families:                families,
		Pairs:                   matched,
		Excluded:                excluded,
		SiblingControlsExcluded: siblingExcluded,
		ExclusionCounts:         exclusionCounts,
	}
	if err := res.Validate(); err != nil {
		return Result{}, err
	}
	return res, nil
}

// extractScore returns the scorable basis-point metric value and pass verdict
// for obs according to BUILDER-CONTRACT §6, or scorable=false when excluded
// from the quality denominator (mixed, outage, policy/budget block, cancelled,
// identity_unknown, missing/null grade on a completed attempt, or any grade
// carrying adjudication_hold—including when HardFailIDs is non-empty).
//
// Confirmed non-held hard failures (auto/agreed/vetoed with I05 ScoreBP=0 and
// Passed=false) ARE scorable and enter MatchedPairs with their exact observed
// paired delta. By contrast, AdjudicationHold observations (with or without
// HardFailIDs) remain excluded here so un-adjudicated holds never silently
// enter MatchedPairs and instead receive symmetric [-10000, +10000] bp Manski
// bounds in aggregateFamilies.
func extractScore(obs Observation, metric string) (valBP int64, passed bool, scorable bool) {
	if obs.Mixed {
		return 0, false, false
	}
	if obs.Grade != nil && obs.Grade.Adjudication == wire.AdjudicationHold {
		return 0, false, false
	}
	switch obs.Termination {
	case wire.TermInvalidResponse, wire.TermSubjectTimeout:
		// Per BUILDER-CONTRACT §6, malformed subject response or subject
		// budget exhaustion is included in the denominator as 0 and fail.
		return 0, false, true
	case wire.TermCompleted:
		// Align with internal/report.classifySlot: adjudication_hold is unscored
		// even if ScoreBP, Passed, or HardFailIDs are populated.
		if obs.Grade == nil || obs.Grade.ScoreBP == nil || obs.Grade.Passed == nil || obs.Grade.Adjudication == wire.AdjudicationHold {
			return 0, false, false
		}
		p := *obs.Grade.Passed
		if metric == MetricPassBP {
			return boolToBP(p), p, true
		}
		return *obs.Grade.ScoreBP, p, true
	default:
		// provider_failure, tool_failure, policy_block, budget_block,
		// cancelled, identity_unknown, mixed are unscored.
		return 0, false, false
	}
}

func orientedDelta(treatment, baseline int64, direction string) (int64, error) {
	if direction == DirectionLowerIsBetter {
		return CheckedSubInt64(baseline, treatment)
	}
	return CheckedSubInt64(treatment, baseline)
}

func boolToBP(b bool) int64 {
	if b {
		return wire.BasisPointsScale
	}
	return 0
}

func aggregateFamilies(matched []MatchedPair, excluded []ExcludedPair, famMeta map[string]familyMeta) ([]familyExact, error) {
	type famAccum struct {
		matched  []MatchedPair
		excluded int64
	}
	byFam := make(map[string]*famAccum)
	get := func(id string) *famAccum {
		a := byFam[id]
		if a == nil {
			a = &famAccum{}
			byFam[id] = a
		}
		return a
	}
	for _, mp := range matched {
		a := get(mp.FamilyID)
		a.matched = append(a.matched, mp)
	}
	for _, ep := range excluded {
		a := get(ep.FamilyID)
		var err error
		a.excluded, err = CheckedAddInt64(a.excluded, 1)
		if err != nil {
			return nil, err
		}
	}

	famIDs := make([]string, 0, len(byFam))
	for id := range byFam {
		famIDs = append(famIDs, id)
	}
	slices.Sort(famIDs)

	maxScale := big.NewInt(wire.BasisPointsScale)
	out := make([]familyExact, 0, len(famIDs))

	for _, id := range famIDs {
		acc := byFam[id]
		meta := famMeta[id]
		mCount := int64(len(acc.matched))
		eCount := acc.excluded
		totalCount, err := CheckedAddInt64(mCount, eCount)
		if err != nil {
			return nil, err
		}

		sumDelta := new(big.Int)
		sumTreat := new(big.Int)
		sumBase := new(big.Int)
		sumPass := new(big.Int)
		repSet := make(map[int64]bool)
		condSet := make(map[string]bool)
		varSet := make(map[string]bool)
		var pWins, pTies, pLosses int64

		for _, mp := range acc.matched {
			sumDelta.Add(sumDelta, big.NewInt(mp.DeltaBP))
			sumTreat.Add(sumTreat, big.NewInt(mp.TreatmentValueBP))
			sumBase.Add(sumBase, big.NewInt(mp.BaselineValueBP))
			sumPass.Add(sumPass, big.NewInt(mp.PassDeltaBP))
			repSet[mp.Replicate] = true
			condSet[mp.Condition] = true
			varSet[mp.VariantID] = true
			switch mp.Outcome {
			case OutcomeWin:
				pWins++
			case OutcomeLoss:
				pLosses++
			default:
				pTies++
			}
		}

		reps := make([]int64, 0, len(repSet))
		for r := range repSet {
			reps = append(reps, r)
		}
		slices.Sort(reps)
		conds := sortedStringKeys(condSet)
		vars := sortedStringKeys(varSet)

		// Manski worst/best-case sensitivity bounds replace each excluded or held
		// pair's unknown paired delta with symmetric [-10000, +10000] bp limits.
		//
		// Rationale (distinct from confirmed scored hard failures):
		//  1. Confirmed non-held hard failures are scorable (0/false) and enter
		//     MatchedPairs directly, contributing their exact paired delta without
		//     Manski widening.
		//  2. Pairs excluded due to AdjudicationHold (even with HardFailIDs),
		//     missing arms, outages, blocks, or mismatches lack a jointly
		//     adjudicated two-arm contrast; because each arm lies in [0, 10000]
		//     bp, the unidentified paired delta spans symmetric [-10000, +10000].
		//  3. Symmetric [-10000, +10000] bp bounds preserve exact arm-swap and
		//     direction-reversal antisymmetry (WorstCase(A vs B) == -BestCase(B vs A)),
		//     which unilateral asymmetric clamping on a held arm would violate.
		excludedSpan := new(big.Int).Mul(big.NewInt(eCount), maxScale)
		worstNum := new(big.Int).Sub(sumDelta, excludedSpan)
		bestNum := new(big.Int).Add(sumDelta, excludedSpan)
		totalBig := big.NewInt(totalCount)
		worstRat := new(big.Rat).SetFrac(worstNum, totalBig)
		bestRat := new(big.Rat).SetFrac(bestNum, totalBig)
		worstBP, err := RatFloor(worstRat)
		if err != nil {
			return nil, err
		}
		bestBP, err := RatCeil(bestRat)
		if err != nil {
			return nil, err
		}

		fs := FamilySummary{
			FamilyID:         id,
			Domain:           meta.domain,
			Tier:             meta.tier,
			MatchedCount:     mCount,
			ExcludedCount:    eCount,
			Replicates:       reps,
			Conditions:       conds,
			Variants:         vars,
			PairWins:         pWins,
			PairTies:         pTies,
			PairLosses:       pLosses,
			Scored:           mCount > 0,
			Outcome:          OutcomeMissing,
			PassOutcome:      OutcomeMissing,
			WorstCaseDeltaBP: worstBP,
			BestCaseDeltaBP:  bestBP,
		}

		var meanDeltaRat, meanPassRat *big.Rat
		if mCount > 0 {
			mBig := big.NewInt(mCount)
			meanDeltaRat = new(big.Rat).SetFrac(sumDelta, mBig)
			meanTreatRat := new(big.Rat).SetFrac(sumTreat, mBig)
			meanBaseRat := new(big.Rat).SetFrac(sumBase, mBig)
			meanPassRat = new(big.Rat).SetFrac(sumPass, mBig)

			mdBP, err := RatRoundHalfAway(meanDeltaRat)
			if err != nil {
				return nil, err
			}
			mtBP, err := RatRoundHalfAway(meanTreatRat)
			if err != nil {
				return nil, err
			}
			mbBP, err := RatRoundHalfAway(meanBaseRat)
			if err != nil {
				return nil, err
			}
			mpBP, err := RatRoundHalfAway(meanPassRat)
			if err != nil {
				return nil, err
			}
			ed := ToExactRatio(meanDeltaRat)
			ep := ToExactRatio(meanPassRat)
			fs.MeanDeltaBP = &mdBP
			fs.ExactMeanDeltaBP = &ed
			fs.MeanTreatmentBP = &mtBP
			fs.MeanBaselineBP = &mbBP
			fs.MeanPassDeltaBP = &mpBP
			fs.ExactMeanPassDeltaBP = &ep
			fs.Outcome = signToOutcome(meanDeltaRat.Sign())
			fs.PassOutcome = signToOutcome(meanPassRat.Sign())
		}

		out = append(out, familyExact{
			summary:    fs,
			meanDelta:  meanDeltaRat,
			meanPass:   meanPassRat,
			worstDelta: worstRat,
			bestDelta:  bestRat,
		})
	}
	return out, nil
}

func buildStratum(key, domain, tier string, fams []familyExact, excluded []ExcludedPair) (StratumSummary, error) {
	ss := StratumSummary{
		Key:    key,
		Domain: domain,
		Tier:   tier,
	}
	sumDelta := new(big.Rat)
	sumPass := new(big.Rat)
	sumWorst := new(big.Rat)
	sumBest := new(big.Rat)

	for _, fe := range fams {
		var err error
		ss.TotalFamilies, err = CheckedAddInt64(ss.TotalFamilies, 1)
		if err != nil {
			return StratumSummary{}, err
		}
		sumWorst.Add(sumWorst, fe.worstDelta)
		sumBest.Add(sumBest, fe.bestDelta)

		ss.MatchedPairs, err = CheckedAddInt64(ss.MatchedPairs, fe.summary.MatchedCount)
		if err != nil {
			return StratumSummary{}, err
		}
		ss.PairWins, err = CheckedAddInt64(ss.PairWins, fe.summary.PairWins)
		if err != nil {
			return StratumSummary{}, err
		}
		ss.PairTies, err = CheckedAddInt64(ss.PairTies, fe.summary.PairTies)
		if err != nil {
			return StratumSummary{}, err
		}
		ss.PairLosses, err = CheckedAddInt64(ss.PairLosses, fe.summary.PairLosses)
		if err != nil {
			return StratumSummary{}, err
		}

		if !fe.summary.Scored {
			ss.MissingFamilies, err = CheckedAddInt64(ss.MissingFamilies, 1)
			if err != nil {
				return StratumSummary{}, err
			}
			continue
		}
		ss.Denominator, err = CheckedAddInt64(ss.Denominator, 1)
		if err != nil {
			return StratumSummary{}, err
		}
		sumDelta.Add(sumDelta, fe.meanDelta)
		sumPass.Add(sumPass, fe.meanPass)
		switch fe.summary.Outcome {
		case OutcomeWin:
			ss.Wins++
		case OutcomeLoss:
			ss.Losses++
		default:
			ss.Ties++
		}
	}

	for _, ep := range excluded {
		if domain != "" && ep.Domain != domain {
			continue
		}
		if tier != "" && ep.Tier != tier {
			continue
		}
		var err error
		ss.MissingPairs, err = CheckedAddInt64(ss.MissingPairs, 1)
		if err != nil {
			return StratumSummary{}, err
		}
		switch ep.Reason {
		case ExcludeMissingTreatment, ExcludeTreatmentUnscored:
			ss.MissingTreatmentOnly, err = CheckedAddInt64(ss.MissingTreatmentOnly, 1)
			if err != nil {
				return StratumSummary{}, err
			}
		case ExcludeMissingBaseline, ExcludeBaselineUnscored:
			ss.MissingBaselineOnly, err = CheckedAddInt64(ss.MissingBaselineOnly, 1)
			if err != nil {
				return StratumSummary{}, err
			}
		}
	}
	ss.UnbalancedExclusions = ss.MissingTreatmentOnly != ss.MissingBaselineOnly

	if ss.Denominator > 0 {
		denomRat := new(big.Rat).SetInt64(ss.Denominator)
		macroDelta := new(big.Rat).Quo(sumDelta, denomRat)
		macroPass := new(big.Rat).Quo(sumPass, denomRat)
		mdBP, err := RatRoundHalfAway(macroDelta)
		if err != nil {
			return StratumSummary{}, err
		}
		mpBP, err := RatRoundHalfAway(macroPass)
		if err != nil {
			return StratumSummary{}, err
		}
		ed := ToExactRatio(macroDelta)
		ep := ToExactRatio(macroPass)
		ss.MacroDeltaBP = &mdBP
		ss.ExactMacroDeltaBP = &ed
		ss.MacroPassDeltaBP = &mpBP
		ss.ExactMacroPassDeltaBP = &ep
	}

	if ss.TotalFamilies > 0 {
		totRat := new(big.Rat).SetInt64(ss.TotalFamilies)
		macroWorst := new(big.Rat).Quo(sumWorst, totRat)
		macroBest := new(big.Rat).Quo(sumBest, totRat)
		wBP, err := RatFloor(macroWorst)
		if err != nil {
			return StratumSummary{}, err
		}
		bBP, err := RatCeil(macroBest)
		if err != nil {
			return StratumSummary{}, err
		}
		ss.WorstCaseMacroDeltaBP = &wBP
		ss.BestCaseMacroDeltaBP = &bBP
	}

	return ss, nil
}

func buildStratifiedSummaries(fams []familyExact, excluded []ExcludedPair) (byDomain, byTier, byDomainTier []StratumSummary, err error) {
	domMap := make(map[string][]familyExact)
	tierMap := make(map[string][]familyExact)
	type dtKey struct{ domain, tier string }
	dtMap := make(map[dtKey][]familyExact)

	for _, fe := range fams {
		domMap[fe.summary.Domain] = append(domMap[fe.summary.Domain], fe)
		tierMap[fe.summary.Tier] = append(tierMap[fe.summary.Tier], fe)
		k := dtKey{domain: fe.summary.Domain, tier: fe.summary.Tier}
		dtMap[k] = append(dtMap[k], fe)
	}

	domKeys := make([]string, 0, len(domMap))
	for k := range domMap {
		domKeys = append(domKeys, k)
	}
	slices.Sort(domKeys)
	byDomain = make([]StratumSummary, 0, len(domKeys))
	for _, d := range domKeys {
		ss, err := buildStratum(d, d, "", domMap[d], excluded)
		if err != nil {
			return nil, nil, nil, err
		}
		byDomain = append(byDomain, ss)
	}

	tierKeys := make([]string, 0, len(tierMap))
	for k := range tierMap {
		tierKeys = append(tierKeys, k)
	}
	slices.Sort(tierKeys)
	byTier = make([]StratumSummary, 0, len(tierKeys))
	for _, tr := range tierKeys {
		ss, err := buildStratum(tr, "", tr, tierMap[tr], excluded)
		if err != nil {
			return nil, nil, nil, err
		}
		byTier = append(byTier, ss)
	}

	dtKeys := make([]dtKey, 0, len(dtMap))
	for k := range dtMap {
		dtKeys = append(dtKeys, k)
	}
	slices.SortFunc(dtKeys, func(a, b dtKey) int {
		if c := cmp.Compare(a.domain, b.domain); c != 0 {
			return c
		}
		return cmp.Compare(a.tier, b.tier)
	})
	byDomainTier = make([]StratumSummary, 0, len(dtKeys))
	for _, k := range dtKeys {
		ss, err := buildStratum(k.domain+"/"+k.tier, k.domain, k.tier, dtMap[k], excluded)
		if err != nil {
			return nil, nil, nil, err
		}
		byDomainTier = append(byDomainTier, ss)
	}

	return byDomain, byTier, byDomainTier, nil
}

func sortMatchedPairs(ps []MatchedPair) {
	slices.SortFunc(ps, func(a, b MatchedPair) int {
		if c := cmp.Compare(a.FamilyID, b.FamilyID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Condition, b.Condition); c != 0 {
			return c
		}
		if c := cmp.Compare(a.VariantID, b.VariantID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Replicate, b.Replicate); c != 0 {
			return c
		}
		if c := cmp.Compare(a.PacketSHA, b.PacketSHA); c != 0 {
			return c
		}
		return cmp.Compare(a.PairKey, b.PairKey)
	})
}

func sortExcludedPairs(ps []ExcludedPair) {
	slices.SortFunc(ps, func(a, b ExcludedPair) int {
		if c := cmp.Compare(a.FamilyID, b.FamilyID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Condition, b.Condition); c != 0 {
			return c
		}
		if c := cmp.Compare(a.VariantID, b.VariantID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Replicate, b.Replicate); c != 0 {
			return c
		}
		if c := cmp.Compare(a.PairKey, b.PairKey); c != 0 {
			return c
		}
		return cmp.Compare(a.Reason, b.Reason)
	})
}

func sortedStringKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
