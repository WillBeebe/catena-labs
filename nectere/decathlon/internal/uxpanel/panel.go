package uxpanel

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/toolproof"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// EvaluatePanel validates all blinded presentations (including label leakage),
// verifies exact A/B swap integrity on mirrored pairs, reconciles visual
// pairwise ballots separately from automated browser behavior receipts, counts
// mirrored pairs strictly once in sample tallies, checks within-judge and
// pair-level position reversal consistency, enforces independent adjudication
// (>= config.MinAdjudicators) on any disagreement or mirror flip, separates
// critique from construction tracks, and returns a canonical PanelReport whose
// bytes are strictly invariant to input slice order.
func EvaluatePanel(in PanelInput) (PanelReport, error) {
	if err := in.Config.Validate(); err != nil {
		return PanelReport{}, err
	}
	if len(in.Pairs) == 0 {
		return PanelReport{}, fmt.Errorf("%w: pairs must be non-empty", ErrInvalidPair)
	}

	pairByKey := make(map[string]PairSpec, len(in.Pairs))
	excludedByPair := make(map[string]map[string]bool, len(in.Pairs))
	var protocolSHA, origin string
	for i, p := range in.Pairs {
		if err := p.Validate(); err != nil {
			return PanelReport{}, fmt.Errorf("pairs[%d]: %w", i, err)
		}
		if _, dup := pairByKey[p.PairKey]; dup {
			return PanelReport{}, fmt.Errorf("%w: pair_key %s", ErrDuplicateID, p.PairKey)
		}
		if protocolSHA == "" {
			protocolSHA = p.ProtocolSHA
		} else if p.ProtocolSHA != protocolSHA {
			return PanelReport{}, fmt.Errorf("%w: got %s want %s", ErrMixedProtocol, p.ProtocolSHA, protocolSHA)
		}
		if origin == "" {
			origin = p.Origin
		} else if p.Origin != origin {
			return PanelReport{}, fmt.Errorf("%w: got %q want %q", ErrMixedOrigin, p.Origin, origin)
		}
		pairByKey[p.PairKey] = p
		excl := map[string]bool{
			p.TreatmentArm: true,
			p.BaselineArm:  true,
		}
		for _, j := range p.ExcludedJudges {
			excl[j] = true
		}
		excludedByPair[p.PairKey] = excl
	}

	// Index presentations and keys (must be 1:1).
	presByID := make(map[string]BlindedPresentation, len(in.Presentations))
	for i, pres := range in.Presentations {
		if err := pres.Validate(); err != nil {
			return PanelReport{}, fmt.Errorf("presentations[%d]: %w", i, err)
		}
		if _, dup := presByID[pres.PresentationID]; dup {
			return PanelReport{}, fmt.Errorf("%w: presentation_id %q", ErrDuplicateID, pres.PresentationID)
		}
		presByID[pres.PresentationID] = pres
	}
	keyByID := make(map[string]BlindingKey, len(in.Keys))
	primaryKeyByPair := make(map[string]BlindingKey, len(in.Pairs))
	mirrorKeyByPair := make(map[string]BlindingKey)
	for i, k := range in.Keys {
		if err := k.Validate(); err != nil {
			return PanelReport{}, fmt.Errorf("keys[%d]: %w", i, err)
		}
		if _, dup := keyByID[k.PresentationID]; dup {
			return PanelReport{}, fmt.Errorf("%w: blinding key %q", ErrDuplicateID, k.PresentationID)
		}
		pair, ok := pairByKey[k.PairKey]
		if !ok {
			return PanelReport{}, fmt.Errorf("%w: %s", ErrUnknownPair, k.PairKey)
		}
		if k.TaskTrack != pair.TaskTrack {
			return PanelReport{}, fmt.Errorf("%w: key %q track %q != pair %q", ErrTrackMismatch, k.PresentationID, k.TaskTrack, pair.TaskTrack)
		}
		pres, ok := presByID[k.PresentationID]
		if !ok {
			return PanelReport{}, fmt.Errorf("%w: key references missing presentation %q", ErrUnknownPresentation, k.PresentationID)
		}
		if pres.TaskTrack != pair.TaskTrack {
			return PanelReport{}, fmt.Errorf("%w: presentation %q track %q != pair %q", ErrTrackMismatch, pres.PresentationID, pres.TaskTrack, pair.TaskTrack)
		}
		keyByID[k.PresentationID] = k
		if k.IsMirror {
			if _, dup := mirrorKeyByPair[k.PairKey]; dup {
				return PanelReport{}, fmt.Errorf("%w: pair %s has multiple mirror presentations", ErrInvalidMirror, k.PairKey)
			}
			mirrorKeyByPair[k.PairKey] = k
		} else {
			if _, dup := primaryKeyByPair[k.PairKey]; dup {
				return PanelReport{}, fmt.Errorf("%w: pair %s has multiple primary presentations", ErrDuplicateID, k.PairKey)
			}
			primaryKeyByPair[k.PairKey] = k
		}
	}
	if len(presByID) != len(keyByID) {
		return PanelReport{}, fmt.Errorf("%w: presentations=%d != keys=%d", ErrInvalidBlindingKey, len(presByID), len(keyByID))
	}

	// Verify every root pair has a primary, every presentation passes leakage scan
	// & matches its private pair captures, and every mirror reverses A/B cleanly.
	for pk, pair := range pairByKey {
		primKey, ok := primaryKeyByPair[pk]
		if !ok {
			return PanelReport{}, fmt.Errorf("%w: root pair %s missing primary presentation", ErrUnknownPresentation, pk)
		}
		primPres := presByID[primKey.PresentationID]
		relatedPrim := []string{}
		if mirKey, hasMir := mirrorKeyByPair[pk]; hasMir {
			relatedPrim = []string{mirKey.PresentationID}
		}
		if err := ValidateBlindedPresentation(primPres, pair, relatedPrim); err != nil {
			return PanelReport{}, err
		}
		if err := verifyPresentationMatchesPair(primPres, primKey, pair); err != nil {
			return PanelReport{}, err
		}
		if mirKey, hasMir := mirrorKeyByPair[pk]; hasMir {
			if mirKey.MirrorOfPresentationID != primKey.PresentationID {
				return PanelReport{}, fmt.Errorf("%w: mirror %q references %q, want primary %q",
					ErrInvalidMirror, mirKey.PresentationID, mirKey.MirrorOfPresentationID, primKey.PresentationID)
			}
			if primKey.IsMirror {
				return PanelReport{}, fmt.Errorf("%w: nested mirror %q", ErrInvalidMirror, mirKey.PresentationID)
			}
			if mirKey.SlotA != primKey.SlotB || mirKey.SlotB != primKey.SlotA {
				return PanelReport{}, fmt.Errorf("%w: mirror %q does not swap A/B slots of %q",
					ErrInvalidMirror, mirKey.PresentationID, primKey.PresentationID)
			}
			mirPres := presByID[mirKey.PresentationID]
			if err := ValidateBlindedPresentation(mirPres, pair, []string{primKey.PresentationID}); err != nil {
				return PanelReport{}, err
			}
			if err := verifyPresentationMatchesPair(mirPres, mirKey, pair); err != nil {
				return PanelReport{}, fmt.Errorf("%w: %v", ErrInvalidMirror, err)
			}
			if !captureDigestsEqual(mirPres.SideA.Captures, primPres.SideB.Captures) ||
				!captureDigestsEqual(mirPres.SideB.Captures, primPres.SideA.Captures) {
				return PanelReport{}, fmt.Errorf("%w: mirror %q captures are not exact swap of %q",
					ErrInvalidMirror, mirKey.PresentationID, primKey.PresentationID)
			}
		}
	}

	// Validate and index visual ballots (strictly separate from behavior receipts).
	seenBallot := make(map[string]bool, len(in.Ballots))
	seenPresJudge := make(map[string]bool, len(in.Ballots))
	ballotsByPres := make(map[string][]Ballot, len(presByID))
	panelistsByPair := make(map[string]map[string]bool, len(in.Pairs))
	for i, b := range in.Ballots {
		if err := b.Validate(); err != nil {
			return PanelReport{}, fmt.Errorf("ballots[%d]: %w", i, err)
		}
		if seenBallot[b.BallotID] {
			return PanelReport{}, fmt.Errorf("%w: ballot_id %q", ErrDuplicateID, b.BallotID)
		}
		seenBallot[b.BallotID] = true
		if b.Origin != origin {
			return PanelReport{}, fmt.Errorf("%w: ballot %q origin %q != %q", ErrMixedOrigin, b.BallotID, b.Origin, origin)
		}
		key, ok := keyByID[b.PresentationID]
		if !ok {
			return PanelReport{}, fmt.Errorf("%w: ballot %q references %q", ErrUnknownPresentation, b.BallotID, b.PresentationID)
		}
		if b.TaskTrack != key.TaskTrack {
			return PanelReport{}, fmt.Errorf("%w: ballot %q track %q != %q", ErrTrackMismatch, b.BallotID, b.TaskTrack, key.TaskTrack)
		}
		if excludedByPair[key.PairKey][b.JudgeID] {
			return PanelReport{}, fmt.Errorf("%w: judge %q excluded on pair %s", ErrJudgeConflict, b.JudgeID, key.PairKey)
		}
		pj := b.PresentationID + "\x00" + b.JudgeID
		if seenPresJudge[pj] {
			return PanelReport{}, fmt.Errorf("%w: judge %q on presentation %q", ErrDuplicateJudge, b.JudgeID, b.PresentationID)
		}
		seenPresJudge[pj] = true
		ballotsByPres[b.PresentationID] = append(ballotsByPres[b.PresentationID], b)
		if panelistsByPair[key.PairKey] == nil {
			panelistsByPair[key.PairKey] = make(map[string]bool)
		}
		panelistsByPair[key.PairKey][b.JudgeID] = true
	}

	// Validate and index independent adjudication votes.
	seenAdjVote := make(map[string]bool, len(in.Adjudications))
	seenPairAdj := make(map[string]bool, len(in.Adjudications))
	adjByPair := make(map[string][]AdjudicationVote)
	for i, v := range in.Adjudications {
		if err := v.Validate(); err != nil {
			return PanelReport{}, fmt.Errorf("adjudications[%d]: %w", i, err)
		}
		if seenAdjVote[v.VoteID] {
			return PanelReport{}, fmt.Errorf("%w: vote_id %q", ErrDuplicateID, v.VoteID)
		}
		seenAdjVote[v.VoteID] = true
		if v.Origin != origin {
			return PanelReport{}, fmt.Errorf("%w: adjudication %q origin %q != %q", ErrMixedOrigin, v.VoteID, v.Origin, origin)
		}
		pair, ok := pairByKey[v.PairKey]
		if !ok {
			return PanelReport{}, fmt.Errorf("%w: adjudication %q references %s", ErrUnknownPair, v.VoteID, v.PairKey)
		}
		if v.TaskTrack != pair.TaskTrack {
			return PanelReport{}, fmt.Errorf("%w: adjudication %q track %q != %q", ErrTrackMismatch, v.VoteID, v.TaskTrack, pair.TaskTrack)
		}
		if excludedByPair[v.PairKey][v.AdjudicatorID] || panelistsByPair[v.PairKey][v.AdjudicatorID] {
			return PanelReport{}, fmt.Errorf("%w: adjudicator %q on pair %s", ErrAdjudicatorConflict, v.AdjudicatorID, v.PairKey)
		}
		pa := v.PairKey + "\x00" + v.AdjudicatorID
		if seenPairAdj[pa] {
			return PanelReport{}, fmt.Errorf("%w: adjudicator %q on pair %s", ErrDuplicateAdjudicator, v.AdjudicatorID, v.PairKey)
		}
		seenPairAdj[pa] = true
		// Verify every cited evidence_ref names an actual presentation or ballot belonging to this pair.
		for _, ref := range v.EvidenceRefs {
			if !evidenceBelongsToPair(ref, v.PairKey, primaryKeyByPair, mirrorKeyByPair, ballotsByPres) {
				return PanelReport{}, fmt.Errorf("%w: adjudication %q cites unknown evidence_ref %q", ErrInvalidAdjudication, v.VoteID, ref)
			}
		}
		adjByPair[v.PairKey] = append(adjByPair[v.PairKey], v)
	}

	// Evaluate visual results per sorted root pair (mirrors counted ONCE).
	sortedPairKeys := make([]string, 0, len(pairByKey))
	for pk := range pairByKey {
		sortedPairKeys = append(sortedPairKeys, pk)
	}
	slices.Sort(sortedPairKeys)

	visualPairs := make([]PairVisualResult, 0, len(sortedPairKeys))
	mirrorChecks := make([]MirrorCheck, 0, len(mirrorKeyByPair))
	visualWinnerByPair := make(map[string]string, len(sortedPairKeys))

	overallVis := TrackVisualSummary{Track: "all"}
	byTrackVis := map[string]*TrackVisualSummary{
		TrackCritique:     {Track: TrackCritique},
		TrackConstruction: {Track: TrackConstruction},
	}
	familiesAll := make(map[string]bool, len(sortedPairKeys))
	familiesByTrack := map[string]map[string]bool{
		TrackCritique:     {},
		TrackConstruction: {},
	}

	var posSummary PositionCheckSummary
	for _, pk := range sortedPairKeys {
		pair := pairByKey[pk]
		primKey := primaryKeyByPair[pk]
		primBallots := sortBallots(ballotsByPres[primKey.PresentationID])
		primTally := tallyBallots(primBallots, primKey)

		res := PairVisualResult{
			PairKey:             pk,
			FamilyID:            pair.FamilyID,
			CaseID:              pair.CaseID,
			TaskTrack:           pair.TaskTrack,
			PrimaryPresentation: primKey.PresentationID,
			PrimaryVotes:        primTally,
			MajorityDiagnostic:  majorityOutcome(primTally),
			CountedAsSample:     true,
		}

		familiesAll[pair.FamilyID] = true
		familiesByTrack[pair.TaskTrack][pair.FamilyID] = true
		overallVis.RootPairCount++
		overallVis.SampleCount++
		overallVis.PrimaryBallotCount += primTally.Total
		tv := byTrackVis[pair.TaskTrack]
		tv.RootPairCount++
		tv.SampleCount++
		tv.PrimaryBallotCount += primTally.Total

		mirKey, hasMir := mirrorKeyByPair[pk]
		var mirBallots []Ballot
		var mirTally VoteTally
		if hasMir {
			res.HasMirror = true
			res.MirrorPresentation = mirKey.PresentationID
			mirBallots = sortBallots(ballotsByPres[mirKey.PresentationID])
			mirTally = tallyBallots(mirBallots, mirKey)
			res.MirrorVotes = mirTally
			overallVis.MirrorPairCount++
			overallVis.MirrorBallotCount += mirTally.Total
			tv.MirrorPairCount++
			tv.MirrorBallotCount += mirTally.Total
		}

		if primTally.Total > in.Config.BallotsPerPair {
			return PanelReport{}, fmt.Errorf("%w: primary presentation %q has %d ballots > ballots_per_pair %d",
				ErrInvalidBallot, primKey.PresentationID, primTally.Total, in.Config.BallotsPerPair)
		}
		if primTally.Total < in.Config.BallotsPerPair {
			res.Adjudication = wire.AdjudicationHold
			res.FinalOutcome = OutcomeUnscore
			res.Reason = ReasonIncompleteBallots
			overallVis.Unscored++
			tv.Unscored++
			visualPairs = append(visualPairs, res)
			continue
		}
		if hasMir && mirTally.Total > in.Config.BallotsPerPair {
			return PanelReport{}, fmt.Errorf("%w: mirror presentation %q has %d ballots > ballots_per_pair %d",
				ErrInvalidBallot, mirKey.PresentationID, mirTally.Total, in.Config.BallotsPerPair)
		}
		if hasMir && mirTally.Total < in.Config.BallotsPerPair {
			res.Adjudication = wire.AdjudicationHold
			res.FinalOutcome = OutcomeUnscore
			res.Reason = ReasonIncompleteMirrorBallots
			overallVis.Unscored++
			tv.Unscored++
			visualPairs = append(visualPairs, res)
			continue
		}

		primUnanimous, primWinner := unanimousOutcome(primTally)
		if !primUnanimous {
			res.HadDisagreement = true
		}

		if hasMir {
			mc := evaluateMirrorCheck(pair, primKey, mirKey, primBallots, mirBallots, primTally, mirTally)
			mirrorChecks = append(mirrorChecks, mc)
			posSummary.MirrorPairCount++
			posSummary.MatchedJudgeChecks += mc.MatchedJudges
			posSummary.ConsistentJudgeChecks += mc.ConsistentJudges
			posSummary.InconsistentJudgeChecks += mc.InconsistentJudges
			posSummary.RepeatedSlotACount += mc.RepeatedSlotA
			posSummary.RepeatedSlotBCount += mc.RepeatedSlotB
			if mc.Consistent {
				posSummary.ConsistentMirrorPairs++
			} else {
				posSummary.InconsistentMirrorPairs++
				res.MirrorInconsistent = true
				res.HadDisagreement = true
			}
		}

		if !res.HadDisagreement {
			res.Adjudication = wire.AdjudicationAuto
			res.FinalOutcome = primWinner
			overallVis.AutoResolvedCount++
			tv.AutoResolvedCount++
			recordOutcome(&overallVis, primWinner)
			recordOutcome(tv, primWinner)
			visualWinnerByPair[pk] = primWinner
		} else {
			res.AdjudicationRequired = true
			overallVis.AdjudicationRequiredCnt++
			tv.AdjudicationRequiredCnt++
			votes := adjByPair[pk]
			res.AdjudicatorCount = int64(len(votes))
			if int64(len(votes)) < in.Config.MinAdjudicators {
				res.Adjudication = wire.AdjudicationHold
				res.FinalOutcome = OutcomePending
				if res.MirrorInconsistent {
					res.Reason = ReasonMirrorInconsistency
				} else if len(votes) > 0 {
					res.Reason = ReasonMissingAdjudicators
				} else {
					res.Reason = ReasonBallotSplit
				}
				overallVis.PendingAdjudication++
				tv.PendingAdjudication++
			} else {
				agreed, dec := unanimousAdjudication(votes)
				if !agreed {
					res.Adjudication = wire.AdjudicationHold
					res.FinalOutcome = OutcomePending
					res.Reason = ReasonAdjudicatorSplit
					overallVis.PendingAdjudication++
					tv.PendingAdjudication++
				} else {
					res.Adjudication = wire.AdjudicationAgreed
					res.FinalOutcome = dec
					overallVis.AdjudicatedAgreedCount++
					tv.AdjudicatedAgreedCount++
					recordOutcome(&overallVis, dec)
					recordOutcome(tv, dec)
					visualWinnerByPair[pk] = dec
				}
			}
		}

		visualPairs = append(visualPairs, res)
	}

	overallVis.UniqueFamilyCount = int64(len(familiesAll))
	finalizeVisualRates(&overallVis)
	finalByTrackVis := make(map[string]TrackVisualSummary, 2)
	for _, tr := range ValidTracks() {
		s := byTrackVis[tr]
		s.UniqueFamilyCount = int64(len(familiesByTrack[tr]))
		finalizeVisualRates(s)
		finalByTrackVis[tr] = *s
	}

	posSummary.ActualMirrorBP = floorRatioBP(posSummary.MirrorPairCount, overallVis.RootPairCount)
	posSummary.MeetsConfiguredRate = posSummary.ActualMirrorBP >= in.Config.MirrorRateBP
	if posSummary.MirrorPairCount > 0 {
		bp := floorRatioBP(posSummary.ConsistentMirrorPairs, posSummary.MirrorPairCount)
		posSummary.PairConsistencyBP = &bp
	}
	if posSummary.MatchedJudgeChecks > 0 {
		bp := floorRatioBP(posSummary.ConsistentJudgeChecks, posSummary.MatchedJudgeChecks)
		posSummary.JudgeConsistencyBP = &bp
	}

	// Validate and aggregate automated browser behavior receipts strictly separately.
	behaviorSec, err := evaluateBehaviorReceipts(in.BehaviorReceipts, pairByKey, sortedPairKeys, origin, visualWinnerByPair)
	if err != nil {
		return PanelReport{}, err
	}

	rec := wire.RecommendHold
	synthetic := origin == wire.OriginFixture
	if synthetic {
		rec = wire.HoldSynthetic
	}

	report := PanelReport{
		Kind:           KindPanelReport,
		ProtocolSHA:    protocolSHA,
		Origin:         origin,
		SyntheticOnly:  synthetic,
		Recommendation: rec,
		Visual: VisualSection{
			Overall:       overallVis,
			ByTrack:       finalByTrackVis,
			PositionCheck: posSummary,
			Pairs:         visualPairs,
			MirrorChecks:  mirrorChecks,
		},
		Behavior: behaviorSec,
	}
	sha, err := computeReportSHA(report)
	if err != nil {
		return PanelReport{}, err
	}
	report.ReportSHA = sha
	return report, nil
}

// VerifyReportSHA recomputes the canonical SHA-256 digest of r (excluding
// report_sha) and returns an error if it differs from r.ReportSHA.
func VerifyReportSHA(r PanelReport) error {
	want, err := computeReportSHA(r)
	if err != nil {
		return err
	}
	if r.ReportSHA != want {
		return fmt.Errorf("uxpanel: report_sha %s != computed %s", r.ReportSHA, want)
	}
	return nil
}

func computeReportSHA(r PanelReport) (string, error) {
	proj := r
	proj.ReportSHA = ""
	return wire.CanonicalSHA256(proj)
}

func unblindChoice(choice string, key BlindingKey) string {
	switch choice {
	case LabelSlotA:
		return key.SlotA
	case LabelSlotB:
		return key.SlotB
	default:
		return ChoiceTie
	}
}

func tallyBallots(ballots []Ballot, key BlindingKey) VoteTally {
	var t VoteTally
	for _, b := range ballots {
		switch unblindChoice(b.Choice, key) {
		case RoleTreatment:
			t.Treatment++
		case RoleBaseline:
			t.Baseline++
		case ChoiceTie:
			t.Tie++
		}
		t.Total++
	}
	return t
}

func unanimousOutcome(t VoteTally) (bool, string) {
	if t.Total <= 0 {
		return false, ""
	}
	switch {
	case t.Treatment == t.Total:
		return true, RoleTreatment
	case t.Baseline == t.Total:
		return true, RoleBaseline
	case t.Tie == t.Total:
		return true, ChoiceTie
	default:
		return false, ""
	}
}

func majorityOutcome(t VoteTally) string {
	switch {
	case t.Treatment > t.Baseline && t.Treatment > t.Tie:
		return RoleTreatment
	case t.Baseline > t.Treatment && t.Baseline > t.Tie:
		return RoleBaseline
	case t.Tie > t.Treatment && t.Tie > t.Baseline:
		return ChoiceTie
	default:
		return ""
	}
}

func unanimousAdjudication(votes []AdjudicationVote) (bool, string) {
	if len(votes) == 0 {
		return false, ""
	}
	first := votes[0].Decision
	for _, v := range votes[1:] {
		if v.Decision != first {
			return false, ""
		}
	}
	return true, first
}

func evaluateMirrorCheck(
	pair PairSpec,
	primKey, mirKey BlindingKey,
	primBallots, mirBallots []Ballot,
	primTally, mirTally VoteTally,
) MirrorCheck {
	mc := MirrorCheck{
		PairKey:             pair.PairKey,
		TaskTrack:           pair.TaskTrack,
		PrimaryPresentation: primKey.PresentationID,
		MirrorPresentation:  mirKey.PresentationID,
	}
	primByJudge := make(map[string]Ballot, len(primBallots))
	for _, b := range primBallots {
		primByJudge[b.JudgeID] = b
	}
	for _, mb := range mirBallots {
		pb, ok := primByJudge[mb.JudgeID]
		if !ok {
			continue
		}
		mc.MatchedJudges++
		if unblindChoice(pb.Choice, primKey) == unblindChoice(mb.Choice, mirKey) {
			mc.ConsistentJudges++
		} else {
			mc.InconsistentJudges++
			if pb.Choice == LabelSlotA && mb.Choice == LabelSlotA {
				mc.RepeatedSlotA++
			} else if pb.Choice == LabelSlotB && mb.Choice == LabelSlotB {
				mc.RepeatedSlotB++
			}
		}
	}
	primUnan, primWin := unanimousOutcome(primTally)
	mirUnan, mirWin := unanimousOutcome(mirTally)
	if primUnan && mirUnan {
		mc.PairConsensusMatch = primWin == mirWin
	} else {
		mc.PairConsensusMatch = primTally == mirTally
	}
	mc.Consistent = mc.InconsistentJudges == 0 && mc.PairConsensusMatch
	return mc
}

func recordOutcome(s *TrackVisualSummary, outcome string) {
	switch outcome {
	case RoleTreatment:
		s.WinsTreatment++
	case RoleBaseline:
		s.WinsBaseline++
	case ChoiceTie:
		s.Ties++
	}
}

func finalizeVisualRates(s *TrackVisualSummary) {
	decided := s.WinsTreatment + s.WinsBaseline + s.Ties
	if decided > 0 {
		bp := floorRatioBP(s.WinsTreatment, decided)
		s.TreatmentWinRateBP = &bp
	}
}

func sortBallots(in []Ballot) []Ballot {
	out := make([]Ballot, len(in))
	copy(out, in)
	slices.SortFunc(out, func(a, b Ballot) int {
		if c := cmp.Compare(a.JudgeID, b.JudgeID); c != 0 {
			return c
		}
		return cmp.Compare(a.BallotID, b.BallotID)
	})
	return out
}

func verifyPresentationMatchesPair(pres BlindedPresentation, key BlindingKey, pair PairSpec) error {
	if pres.Prompt != pair.Prompt {
		return fmt.Errorf("%w: presentation %q prompt differs from root pair", ErrInvalidPresentation, pres.PresentationID)
	}
	wantA := pair.TreatmentCaptures
	wantB := pair.BaselineCaptures
	if key.SlotA == RoleBaseline {
		wantA, wantB = wantB, wantA
	}
	if !captureDigestsEqual(pres.SideA.Captures, wantA) {
		return fmt.Errorf("%w: presentation %q side_a captures do not match mapped role %q", ErrInvalidPresentation, pres.PresentationID, key.SlotA)
	}
	if !captureDigestsEqual(pres.SideB.Captures, wantB) {
		return fmt.Errorf("%w: presentation %q side_b captures do not match mapped role %q", ErrInvalidPresentation, pres.PresentationID, key.SlotB)
	}
	return nil
}

func captureDigestsEqual(a, b []Capture) bool {
	if len(a) != len(b) {
		return false
	}
	ma := make(map[string]string, len(a))
	for _, c := range a {
		ma[c.Surface] = c.ArtifactSHA
	}
	for _, c := range b {
		if ma[c.Surface] != c.ArtifactSHA {
			return false
		}
	}
	return true
}

func expectedCaptureSHA(pair PairSpec, role, surface string) (string, bool) {
	caps := pair.TreatmentCaptures
	if role == RoleBaseline {
		caps = pair.BaselineCaptures
	}
	for _, c := range caps {
		if c.Surface == surface {
			return c.ArtifactSHA, true
		}
	}
	return "", false
}

func evidenceBelongsToPair(
	ref string,
	pairKey string,
	primByPair map[string]BlindingKey,
	mirByPair map[string]BlindingKey,
	ballotsByPres map[string][]Ballot,
) bool {
	pk := primByPair[pairKey]
	if ref == pk.PresentationID {
		return true
	}
	for _, b := range ballotsByPres[pk.PresentationID] {
		if ref == b.BallotID {
			return true
		}
	}
	if mk, ok := mirByPair[pairKey]; ok {
		if ref == mk.PresentationID {
			return true
		}
		for _, b := range ballotsByPres[mk.PresentationID] {
			if ref == b.BallotID {
				return true
			}
		}
	}
	return false
}

func evaluateBehaviorReceipts(
	receipts []BehaviorReceipt,
	pairByKey map[string]PairSpec,
	sortedPairKeys []string,
	origin string,
	visualWinnerByPair map[string]string,
) (BehaviorSection, error) {
	seenObs := make(map[string]bool, len(receipts))
	seenSlotSurf := make(map[string]bool, len(receipts))
	statusMap := make(map[string]string, len(receipts)) // pairKey|role|surface -> proof status

	overall := TrackBehaviorSummary{Track: "all", MergedIntoVisualBP: false}
	byTrack := map[string]*TrackBehaviorSummary{
		TrackCritique:     {Track: TrackCritique, MergedIntoVisualBP: false},
		TrackConstruction: {Track: TrackConstruction, MergedIntoVisualBP: false},
	}

	for i, r := range receipts {
		if err := r.Validate(); err != nil {
			return BehaviorSection{}, fmt.Errorf("behavior_receipts[%d]: %w", i, err)
		}
		pair, ok := pairByKey[r.PairKey]
		if !ok {
			return BehaviorSection{}, fmt.Errorf("%w: behavior receipt references %s", ErrUnknownPair, r.PairKey)
		}
		if r.TaskTrack != pair.TaskTrack {
			return BehaviorSection{}, fmt.Errorf("%w: behavior receipt track %q != %q", ErrTrackMismatch, r.TaskTrack, pair.TaskTrack)
		}
		if seenObs[r.Proof.ObservationID] {
			return BehaviorSection{}, fmt.Errorf("%w: behavior receipt observation_id %q", ErrDuplicateID, r.Proof.ObservationID)
		}
		seenObs[r.Proof.ObservationID] = true

		artSHA, ok := expectedCaptureSHA(pair, r.ArmRole, r.Surface)
		if !ok {
			return BehaviorSection{}, fmt.Errorf("%w: surface %q", ErrIncompleteSurfaces, r.Surface)
		}
		res := toolproof.ValidateEnvelope(r.Proof, toolproof.Binding{
			Category:             toolproof.CategoryBrowser,
			ExpectedCaseInputSHA: pair.CaseInputSHA,
			ExpectedArtifactSHA:  artSHA,
			ExpectedToolchainSHA: r.ExpectedToolchainSHA,
			ExpectedOrigin:       origin,
		})
		if res.Status != toolproof.StatusValid {
			if res.Reason == toolproof.ReasonSyntheticMasquerade {
				return BehaviorSection{}, fmt.Errorf("%w: %s", ErrSyntheticMasquerade, res.Detail)
			}
			if res.Reason == toolproof.ReasonOriginMismatch {
				return BehaviorSection{}, fmt.Errorf("%w: %s", ErrMixedOrigin, res.Detail)
			}
			return BehaviorSection{}, fmt.Errorf("%w: %s (%s)", ErrInvalidBehaviorReceipt, res.Reason, res.Detail)
		}

		ssKey := r.PairKey + "\x00" + r.ArmRole + "\x00" + r.Surface
		if seenSlotSurf[ssKey] {
			return BehaviorSection{}, fmt.Errorf("%w: duplicate behavior receipt for (%s, %s, %s)", ErrDuplicateID, r.PairKey, r.ArmRole, r.Surface)
		}
		seenSlotSurf[ssKey] = true
		statusMap[ssKey] = r.Proof.Status

		overall.ReceiptCount++
		byTrack[pair.TaskTrack].ReceiptCount++
	}

	pairResults := make([]PairBehaviorResult, 0, len(sortedPairKeys))
	for _, pk := range sortedPairKeys {
		pair := pairByKey[pk]
		tStatus := summarizeArmBehavior(pk, RoleTreatment, statusMap)
		bStatus := summarizeArmBehavior(pk, RoleBaseline, statusMap)
		pairResults = append(pairResults, PairBehaviorResult{
			PairKey:   pk,
			TaskTrack: pair.TaskTrack,
			Treatment: tStatus,
			Baseline:  bStatus,
		})
		recordBehaviorArm(&overall, byTrack[pair.TaskTrack], RoleTreatment, tStatus.Outcome)
		recordBehaviorArm(&overall, byTrack[pair.TaskTrack], RoleBaseline, bStatus.Outcome)

		visWin := visualWinnerByPair[pk]
		if (visWin == RoleTreatment && tStatus.Outcome == wire.GradeFail) ||
			(visWin == RoleBaseline && bStatus.Outcome == wire.GradeFail) {
			overall.DiscrepantWithVis++
			byTrack[pair.TaskTrack].DiscrepantWithVis++
		}
	}

	return BehaviorSection{
		Overall: overall,
		ByTrack: map[string]TrackBehaviorSummary{
			TrackCritique:     *byTrack[TrackCritique],
			TrackConstruction: *byTrack[TrackConstruction],
		},
		Pairs: pairResults,
	}, nil
}

func summarizeArmBehavior(pairKey, role string, statusMap map[string]string) ArmBehaviorStatus {
	st := ArmBehaviorStatus{
		ArmRole:         role,
		PassedSurfaces:  []string{},
		FailedSurfaces:  []string{},
		UnknownSurfaces: []string{},
		MissingSurfaces: []string{},
	}
	for _, surf := range RequiredSurfaces() {
		ps, ok := statusMap[pairKey+"\x00"+role+"\x00"+surf]
		if !ok {
			st.MissingSurfaces = append(st.MissingSurfaces, surf)
			continue
		}
		switch ps {
		case wire.ProofStatusPass:
			st.PassedSurfaces = append(st.PassedSurfaces, surf)
		case wire.ProofStatusFail:
			st.FailedSurfaces = append(st.FailedSurfaces, surf)
		default:
			st.UnknownSurfaces = append(st.UnknownSurfaces, surf)
		}
	}
	// Fatal/fail-first precedence over unknown/missing surfaces.
	switch {
	case len(st.FailedSurfaces) > 0:
		st.Outcome = wire.GradeFail
		st.Reason = ReasonBehaviorReceiptFailed
	case len(st.UnknownSurfaces) > 0:
		st.Outcome = wire.GradeUnscored
		st.Reason = ReasonBehaviorReceiptUnknown
	case len(st.MissingSurfaces) > 0:
		st.Outcome = wire.GradeUnscored
		st.Reason = ReasonMissingBehaviorSurfaces
	default:
		st.Outcome = wire.GradePass
	}
	return st
}

func recordBehaviorArm(overall, tr *TrackBehaviorSummary, role, outcome string) {
	if role == RoleTreatment {
		switch outcome {
		case wire.GradePass:
			overall.TreatmentPass++
			tr.TreatmentPass++
		case wire.GradeFail:
			overall.TreatmentFail++
			tr.TreatmentFail++
		default:
			overall.TreatmentUnscored++
			tr.TreatmentUnscored++
		}
		return
	}
	switch outcome {
	case wire.GradePass:
		overall.BaselinePass++
		tr.BaselinePass++
	case wire.GradeFail:
		overall.BaselineFail++
		tr.BaselineFail++
	default:
		overall.BaselineUnscored++
		tr.BaselineUnscored++
	}
}
