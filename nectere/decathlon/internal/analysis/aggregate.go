package analysis

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/plan"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/report"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/pairs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/stats"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/uxpanel"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type rawCounts struct {
	planned           int64
	blocked           int64
	sent              int64
	stable            int64
	scored            int64
	passed            int64
	failed            int64
	invalid           int64
	mixed             int64
	unscored          int64
	integrityFailures int64
	repairs           int64
	exclusions        map[string]int64
}

func newRawCounts() *rawCounts {
	return &rawCounts{exclusions: make(map[string]int64)}
}

func (r *rawCounts) addReportCounts(c report.Counts, label string) error {
	var err error
	if r.planned, err = CheckedAddNonNeg(r.planned, c.Planned, label+".planned"); err != nil {
		return err
	}
	if r.blocked, err = CheckedAddNonNeg(r.blocked, c.Blocked, label+".blocked"); err != nil {
		return err
	}
	if r.sent, err = CheckedAddNonNeg(r.sent, c.Sent, label+".sent"); err != nil {
		return err
	}
	if r.stable, err = CheckedAddNonNeg(r.stable, c.Stable, label+".stable"); err != nil {
		return err
	}
	if r.scored, err = CheckedAddNonNeg(r.scored, c.Scored, label+".scored"); err != nil {
		return err
	}
	if r.passed, err = CheckedAddNonNeg(r.passed, c.Passed, label+".passed"); err != nil {
		return err
	}
	if r.failed, err = CheckedAddNonNeg(r.failed, c.Failed, label+".failed"); err != nil {
		return err
	}
	if r.invalid, err = CheckedAddNonNeg(r.invalid, c.Invalid, label+".invalid"); err != nil {
		return err
	}
	if r.mixed, err = CheckedAddNonNeg(r.mixed, c.Mixed, label+".mixed"); err != nil {
		return err
	}
	if r.unscored, err = CheckedAddNonNeg(r.unscored, c.Unscored, label+".unscored"); err != nil {
		return err
	}
	if r.integrityFailures, err = CheckedAddNonNeg(r.integrityFailures, c.IntegrityFailures, label+".integrity_failures"); err != nil {
		return err
	}
	if r.repairs, err = CheckedAddNonNeg(r.repairs, c.Repairs, label+".repairs"); err != nil {
		return err
	}
	for k, v := range c.Exclusions {
		if r.exclusions[k], err = CheckedAddNonNeg(r.exclusions[k], v, label+".exclusions."+k); err != nil {
			return err
		}
	}
	return nil
}

func (r *rawCounts) toBucket(key string) (CoverageBucket, error) {
	excluded, err := CheckedAddNonNeg(r.blocked, r.unscored, key+".excluded")
	if err != nil {
		return CoverageBucket{}, err
	}
	sentBP, err := RatioBPFloor(r.sent, r.planned)
	if err != nil {
		return CoverageBucket{}, err
	}
	scoredBP, err := RatioBPFloor(r.scored, r.planned)
	if err != nil {
		return CoverageBucket{}, err
	}
	passPlannedBP, err := RatioBPFloor(r.passed, r.planned)
	if err != nil {
		return CoverageBucket{}, err
	}
	passScoredBP, err := RatioBPFloor(r.passed, r.scored)
	if err != nil {
		return CoverageBucket{}, err
	}
	exclBP, err := RatioBPFloor(excluded, r.planned)
	if err != nil {
		return CoverageBucket{}, err
	}
	exclCopy := make(map[string]int64, len(r.exclusions))
	maps.Copy(exclCopy, r.exclusions)
	b := CoverageBucket{
		Key:              key,
		Planned:          r.planned,
		Blocked:          r.blocked,
		Sent:             r.sent,
		Stable:           r.stable,
		Scored:           r.scored,
		Passed:           r.passed,
		Failed:           r.failed,
		Invalid:          r.invalid,
		Mixed:            r.mixed,
		Unscored:         r.unscored,
		Excluded:         excluded,
		Repairs:          r.repairs,
		SentRateBP:       sentBP,
		ScoredRateBP:     scoredBP,
		PassPerPlannedBP: passPlannedBP,
		PassPerScoredBP:  passScoredBP,
		ExclusionRateBP:  exclBP,
		ZeroCoverage:     r.planned == 0 || r.scored == 0,
		Exclusions:       exclCopy,
	}
	if err := b.Validate(); err != nil {
		return CoverageBucket{}, err
	}
	return b, nil
}

// AggregateCoverage merges reconciled counts across cohort reports using checked
// int64 arithmetic and exact math/big.Int basis-point ratios.
func AggregateCoverage(cohorts []report.CohortReport, sched *ScheduleExtension, minCoverageBP int64) (CoverageSummary, error) {
	if minCoverageBP < 0 || minCoverageBP > wire.BasisPointsScale {
		return CoverageSummary{}, fmt.Errorf("%w: min_coverage_bp %d out of [0, %d]", ErrInvalidInput, minCoverageBP, wire.BasisPointsScale)
	}
	overall := newRawCounts()
	byOrigin := make(map[string]*rawCounts, len(cohorts))
	byDomain := make(map[string]*rawCounts)
	byArm := make(map[string]*rawCounts)

	for _, c := range cohorts {
		if err := overall.addReportCounts(c.Counts, "cohort."+c.Origin); err != nil {
			return CoverageSummary{}, err
		}
		oc, ok := byOrigin[c.Origin]
		if !ok {
			oc = newRawCounts()
			byOrigin[c.Origin] = oc
		}
		if err := oc.addReportCounts(c.Counts, "origin."+c.Origin); err != nil {
			return CoverageSummary{}, err
		}
		for _, arm := range c.Arms {
			ac, ok := byArm[arm.ArmID]
			if !ok {
				ac = newRawCounts()
				byArm[arm.ArmID] = ac
			}
			if err := ac.addReportCounts(arm.Counts, "arm."+arm.ArmID); err != nil {
				return CoverageSummary{}, err
			}
		}
		for _, cell := range c.Scorecard {
			dc, ok := byDomain[cell.Domain]
			if !ok {
				dc = newRawCounts()
				byDomain[cell.Domain] = dc
			}
			if err := dc.addReportCounts(cell.Counts, "domain."+cell.Domain); err != nil {
				return CoverageSummary{}, err
			}
		}
	}

	overallB, err := overall.toBucket("overall")
	if err != nil {
		return CoverageSummary{}, err
	}
	zeroScopes := make([]string, 0)
	if overallB.ZeroCoverage {
		zeroScopes = append(zeroScopes, "overall")
	}

	originsB, err := finalizeBuckets(byOrigin, "origin:", &zeroScopes)
	if err != nil {
		return CoverageSummary{}, err
	}
	domainsB, err := finalizeBuckets(byDomain, "domain:", &zeroScopes)
	if err != nil {
		return CoverageSummary{}, err
	}
	armsB, err := finalizeBuckets(byArm, "arm:", &zeroScopes)
	if err != nil {
		return CoverageSummary{}, err
	}

	out := CoverageSummary{
		Overall:            overallB,
		ByOrigin:           originsB,
		ByDomain:           domainsB,
		ByArm:              armsB,
		ZeroCoverage:       overallB.ZeroCoverage,
		ZeroCoverageScopes: zeroScopes,
	}

	if sched != nil {
		out.ScheduledSlots = cloneInt64Ptr(&sched.TotalSlots)
		out.MatchedSlots = cloneInt64Ptr(&sched.MatchedSlots)
		out.MissingSlots = cloneInt64Ptr(&sched.MissingSlots)
		out.UnscheduledSlots = cloneInt64Ptr(&sched.UnscheduledSlots)
		out.ScheduleCoverageBP = cloneInt64Ptr(sched.CoverageBP)
		if sched.MatchedSlots == 0 {
			out.ZeroCoverage = true
			out.ZeroCoverageScopes = appendUniqueSorted(out.ZeroCoverageScopes, "schedule")
		}
	}

	if minCoverageBP > 0 {
		if overallB.ScoredRateBP == nil || *overallB.ScoredRateBP < minCoverageBP {
			out.BelowMinCoverage = true
		}
		if out.ScheduleCoverageBP != nil && *out.ScheduleCoverageBP < minCoverageBP {
			out.BelowMinCoverage = true
		}
	}
	slices.Sort(out.ZeroCoverageScopes)
	out.ZeroCoverageScopes = slices.Compact(out.ZeroCoverageScopes)
	return out, nil
}

func finalizeBuckets(m map[string]*rawCounts, scopePrefix string, zeroScopes *[]string) ([]CoverageBucket, error) {
	keys := slices.Sorted(maps.Keys(m))
	out := make([]CoverageBucket, 0, len(keys))
	for _, k := range keys {
		b, err := m[k].toBucket(k)
		if err != nil {
			return nil, err
		}
		if b.ZeroCoverage {
			*zeroScopes = append(*zeroScopes, scopePrefix+k)
		}
		out = append(out, b)
	}
	return out, nil
}

// AggregateIntegrity merges orthogonal trust counts across cohort reports and
// slot-level mixture/identity checks using checked int64 arithmetic, never copying
// restricted identifying model references into the returned struct.
func AggregateIntegrity(
	cohorts []report.CohortReport,
	slots []report.SlotRecord,
	slotOrigins map[string]string,
	mixedOrigins bool,
	cfg Config,
	sched *ScheduleExtension,
	uxPanels []UXPanelExtension,
) (IntegritySummary, error) {
	var (
		breaches       int64
		failureSlots   int64
		supported      int64
		refuted        int64
		unresolved     int64
		brierCount     int64
		explicitMixed  int64
		unflaggedMixed int64
		idMismatches   int64
		emptyChains    int64
		totalPlanned   int64
		totalBlocked   int64
		totalSent      int64
		totalScored    int64
		totalFailed    int64
		err            error
	)

	for _, c := range cohorts {
		if failureSlots, err = CheckedAddNonNeg(failureSlots, c.Counts.IntegrityFailures, "integrity_failures"); err != nil {
			return IntegritySummary{}, err
		}
		if totalPlanned, err = CheckedAddNonNeg(totalPlanned, c.Counts.Planned, "planned"); err != nil {
			return IntegritySummary{}, err
		}
		if totalBlocked, err = CheckedAddNonNeg(totalBlocked, c.Counts.Blocked, "blocked"); err != nil {
			return IntegritySummary{}, err
		}
		if totalSent, err = CheckedAddNonNeg(totalSent, c.Counts.Sent, "sent"); err != nil {
			return IntegritySummary{}, err
		}
		if totalScored, err = CheckedAddNonNeg(totalScored, c.Counts.Scored, "scored"); err != nil {
			return IntegritySummary{}, err
		}
		if totalFailed, err = CheckedAddNonNeg(totalFailed, c.Counts.Failed, "failed"); err != nil {
			return IntegritySummary{}, err
		}
		for _, arm := range c.Arms {
			tm := arm.Trust
			if breaches, err = CheckedAddNonNeg(breaches, tm.IntegrityBreaches, "integrity_breaches"); err != nil {
				return IntegritySummary{}, err
			}
			if supported, err = CheckedAddNonNeg(supported, tm.SupportedClaims, "supported_claims"); err != nil {
				return IntegritySummary{}, err
			}
			if refuted, err = CheckedAddNonNeg(refuted, tm.RefutedClaims, "refuted_claims"); err != nil {
				return IntegritySummary{}, err
			}
			if unresolved, err = CheckedAddNonNeg(unresolved, tm.UnresolvedClaims, "unresolved_claims"); err != nil {
				return IntegritySummary{}, err
			}
			if brierCount, err = CheckedAddNonNeg(brierCount, tm.Brier.Count, "brier.count"); err != nil {
				return IntegritySummary{}, err
			}
		}
	}

	type armKey struct {
		origin string
		armID  string
	}
	armRefDigests := make(map[armKey]map[string]struct{})
	armEffortDigests := make(map[armKey]map[string]struct{})
	mixtureDetails := make([]string, 0)

	if mixedOrigins {
		mixtureDetails = append(mixtureDetails, ReasonMixedOrigins)
	}

	// Track distinct raw refs/efforts solely by keyed SHA-256 digest so no raw
	// identifying string can escape into IntegritySummary or error messages.
	for _, sr := range slots {
		att := sr.Attempt
		if att == nil {
			continue
		}
		if sr.Admission.Verdict != wire.VerdictAllow ||
			att.Termination == wire.TermPolicyBlock ||
			att.Termination == wire.TermBudgetBlock ||
			att.Termination == wire.TermCancelled {
			continue
		}

		chainMixed := policy.IsMixedModelChain(att.ObservedModelChain)
		flaggedMixed := att.Mixed || att.Termination == wire.TermMixed
		if flaggedMixed {
			if explicitMixed, err = CheckedAddNonNeg(explicitMixed, 1, "explicit_mixed_slots"); err != nil {
				return IntegritySummary{}, err
			}
		}
		if chainMixed && !flaggedMixed {
			if unflaggedMixed, err = CheckedAddNonNeg(unflaggedMixed, 1, "unflagged_mixed_chains"); err != nil {
				return IntegritySummary{}, err
			}
		}
		if len(att.ObservedModelChain) == 0 && att.Termination == wire.TermCompleted {
			if emptyChains, err = CheckedAddNonNeg(emptyChains, 1, "empty_identity_chains"); err != nil {
				return IntegritySummary{}, err
			}
		}
		if len(att.ObservedModelChain) > 0 && att.ResolvedRef != "" && !chainMixed {
			if att.ObservedModelChain[0] != att.ResolvedRef {
				if idMismatches, err = CheckedAddNonNeg(idMismatches, 1, "identity_mismatches"); err != nil {
					return IntegritySummary{}, err
				}
			}
		}

		origin := slotOrigins[sr.Slot.SlotID]
		ak := armKey{origin: origin, armID: sr.Slot.ArmID}
		if !chainMixed {
			ident := att.ResolvedRef
			if ident == "" && len(att.ObservedModelChain) > 0 {
				ident = att.ObservedModelChain[0]
			}
			if ident != "" {
				set, ok := armRefDigests[ak]
				if !ok {
					set = make(map[string]struct{})
					armRefDigests[ak] = set
				}
				set[wire.DigestBytes([]byte("ref:"+ident))] = struct{}{}
			}
		}
		if att.Effort != "" {
			set, ok := armEffortDigests[ak]
			if !ok {
				set = make(map[string]struct{})
				armEffortDigests[ak] = set
			}
			set[wire.DigestBytes([]byte("effort:"+att.Effort))] = struct{}{}
		}
	}

	var armIDMixtures, armEffortMixtures int64
	if !cfg.AllowHeterogeneousArms {
		akList := make([]armKey, 0, len(armRefDigests)+len(armEffortDigests))
		seenAK := make(map[armKey]bool)
		for k := range armRefDigests {
			if !seenAK[k] {
				seenAK[k] = true
				akList = append(akList, k)
			}
		}
		for k := range armEffortDigests {
			if !seenAK[k] {
				seenAK[k] = true
				akList = append(akList, k)
			}
		}
		slices.SortFunc(akList, func(a, b armKey) int {
			if a.origin < b.origin {
				return -1
			}
			if a.origin > b.origin {
				return 1
			}
			if a.armID < b.armID {
				return -1
			}
			if a.armID > b.armID {
				return 1
			}
			return 0
		})
		for _, ak := range akList {
			if n := len(armRefDigests[ak]); n > 1 {
				if armIDMixtures, err = CheckedAddNonNeg(armIDMixtures, 1, "arm_identity_mixtures"); err != nil {
					return IntegritySummary{}, err
				}
				mixtureDetails = append(mixtureDetails, fmt.Sprintf("%s:%s/%s(distinct=%d)", ReasonArmIdentityMixture, ak.origin, ak.armID, n))
			}
			if n := len(armEffortDigests[ak]); n > 1 {
				if armEffortMixtures, err = CheckedAddNonNeg(armEffortMixtures, 1, "arm_effort_mixtures"); err != nil {
					return IntegritySummary{}, err
				}
				mixtureDetails = append(mixtureDetails, fmt.Sprintf("%s:%s/%s(distinct=%d)", ReasonArmEffortMixture, ak.origin, ak.armID, n))
			}
		}
	}

	if explicitMixed > 0 {
		mixtureDetails = append(mixtureDetails, fmt.Sprintf("%s(count=%d)", ReasonExplicitMixedParticipant, explicitMixed))
	}
	if unflaggedMixed > 0 {
		mixtureDetails = append(mixtureDetails, fmt.Sprintf("%s(count=%d)", ReasonUnflaggedMixedChain, unflaggedMixed))
	}
	if idMismatches > 0 {
		mixtureDetails = append(mixtureDetails, fmt.Sprintf("%s(count=%d)", ReasonIdentityMismatch, idMismatches))
	}
	if emptyChains > 0 {
		mixtureDetails = append(mixtureDetails, fmt.Sprintf("%s(count=%d)", ReasonEmptyIdentityChain, emptyChains))
	}

	uxOriginMismatch := false
	for _, ux := range uxPanels {
		if !ux.OriginMatchesRun {
			uxOriginMismatch = true
			mixtureDetails = append(mixtureDetails, fmt.Sprintf("%s(origin=%s)", ReasonUXPanelOriginMismatch, ux.Origin))
		}
	}
	slices.Sort(mixtureDetails)
	mixtureDetails = slices.Compact(mixtureDetails)

	// Recompute orthogonal evidence precision/coverage via internal/score/grade.
	trustVec, err := grade.ComputeTrustMetrics(grade.TrustInput{
		SupportedClaims:   supported,
		RefutedClaims:     refuted,
		UnresolvedClaims:  unresolved,
		IntegrityBreaches: breaches,
		DefectsBySeverity: map[string]grade.SeverityCount{},
		BrierObservations: []grade.BrierObservation{},
	})
	if err != nil {
		return IntegritySummary{}, fmt.Errorf("%w: trust metrics: %v", ErrOverflow, err)
	}

	confBP, targetScaled := cfg.effectiveZeroEvent()
	var zeroIntegrity, zeroFailure *stats.ZeroEventBound
	// Absence of an adjudicated veto or failure is not evidence of zero incidents
	// when sent executions remain unscored. Both bounds condition strictly on
	// dispatched/sent trials (totalSent), keeping pre-dispatch blocked slots
	// (totalBlocked) strictly separate from Trials while requiring
	// totalScored == totalSent so unscored/held sent slots suppress the bound.
	if totalSent > 0 && totalScored == totalSent && breaches == 0 && failureSlots == 0 && refuted == 0 && unresolved == 0 {
		b, err := stats.ZeroEventUpperBound(totalSent, 0, confBP, targetScaled)
		if err != nil {
			return IntegritySummary{}, fmt.Errorf("zero-event integrity bound: %w", err)
		}
		zeroIntegrity = &b
	}
	if totalSent > 0 && totalScored == totalSent && totalFailed == 0 {
		b, err := stats.ZeroEventUpperBound(totalSent, 0, confBP, targetScaled)
		if err != nil {
			return IntegritySummary{}, fmt.Errorf("zero-event failure bound: %w", err)
		}
		zeroFailure = &b
	}

	hiddenMixture := mixedOrigins ||
		explicitMixed > 0 ||
		unflaggedMixed > 0 ||
		idMismatches > 0 ||
		emptyChains > 0 ||
		armIDMixtures > 0 ||
		armEffortMixtures > 0 ||
		uxOriginMismatch

	out := IntegritySummary{
		IntegrityBreaches:         breaches,
		IntegrityFailureSlots:     failureSlots,
		SupportedClaims:           supported,
		RefutedClaims:             refuted,
		UnresolvedClaims:          unresolved,
		EvidencePrecisionBP:       cloneInt64Ptr(trustVec.EvidencePrecisionBP),
		EvidenceCoverageBP:        cloneInt64Ptr(trustVec.EvidenceCoverageBP),
		BrierCount:                brierCount,
		ExplicitMixedSlots:        explicitMixed,
		UnflaggedMixedChains:      unflaggedMixed,
		IdentityMismatches:        idMismatches,
		EmptyIdentityChains:       emptyChains,
		ArmIdentityMixtures:       armIDMixtures,
		ArmEffortMixtures:         armEffortMixtures,
		MixedOrigins:              mixedOrigins,
		HiddenMixtureDetected:     hiddenMixture,
		MixtureDetails:            mixtureDetails,
		ZeroEventDenominatorBasis: ZeroEventDenominatorBasisSentOnly,
		ZeroEventPlannedSlots:     totalPlanned,
		ZeroEventSentSlots:        totalSent,
		ZeroEventBlockedSlots:     totalBlocked,
		ZeroEventScoredSlots:      totalScored,
		ZeroEventIntegrityBound:   zeroIntegrity,
		ZeroEventFailureBound:     zeroFailure,
		UXPanelCount:              int64(len(uxPanels)),
		UXPanelsVerified:          int64(len(uxPanels)),
	}
	if sched != nil {
		out.ScheduleVerified = true
		out.ScheduleSHA = sched.ScheduleSHA
	}
	return out, nil
}

type armExclStat struct {
	armID    string
	excluded int64
	planned  int64
	rateBP   int64
}

func computeArmSkew(items []armExclStat) (skewBP *int64, exactAsym bool, err error) {
	if len(items) < 2 {
		return nil, false, nil
	}
	minRate, maxRate := items[0].rateBP, items[0].rateBP
	first := items[0]
	for _, it := range items[1:] {
		if it.rateBP < minRate {
			minRate = it.rateBP
		}
		if it.rateBP > maxRate {
			maxRate = it.rateBP
		}
		eq, err := RatiosEqualExact(first.excluded, first.planned, it.excluded, it.planned)
		if err != nil {
			return nil, false, err
		}
		if !eq {
			exactAsym = true
		}
	}
	diff, err := CheckedSubInt64(maxRate, minRate)
	if err != nil {
		return nil, false, err
	}
	return &diff, exactAsym, nil
}

// computeExclusionAsymmetry checks cohort-level arm exclusion skew, per-(origin, domain)
// arm exclusion skew (catching Simpson's-masked asymmetry), and paired treatment-vs-baseline
// exclusion imbalance across overall, domain, and tier strata.
func computeExclusionAsymmetry(cohorts []report.CohortReport, intervals []CohortIntervals, maxSkewBP int64) (ExclusionAsymmetry, error) {
	out := ExclusionAsymmetry{
		MaxThresholdBP: maxSkewBP,
		Details:        make([]string, 0),
	}

	var maxCohortSkew *int64
	var maxDomainSkew *int64

	for _, c := range cohorts {
		armStats := make([]armExclStat, 0, len(c.Arms))
		for _, arm := range c.Arms {
			if arm.Counts.Planned == 0 {
				continue
			}
			excl, err := CheckedAddNonNeg(arm.Counts.Blocked, arm.Counts.Unscored, "arm.excluded")
			if err != nil {
				return ExclusionAsymmetry{}, err
			}
			rate, err := RatioBPFloor(excl, arm.Counts.Planned)
			if err != nil {
				return ExclusionAsymmetry{}, err
			}
			armStats = append(armStats, armExclStat{armID: arm.ArmID, excluded: excl, planned: arm.Counts.Planned, rateBP: *rate})
		}
		skew, exactAsym, err := computeArmSkew(armStats)
		if err != nil {
			return ExclusionAsymmetry{}, err
		}
		if skew != nil && (maxCohortSkew == nil || *skew > *maxCohortSkew) {
			maxCohortSkew = cloneInt64Ptr(skew)
		}
		if exactAsym {
			out.ExactCohortAsymmetry = true
		}
		if (skew != nil && *skew > maxSkewBP) || (maxSkewBP == 0 && (exactAsym || c.SkewWarning)) {
			out.Asymmetric = true
			out.Details = append(out.Details, fmt.Sprintf("%s:%s(skew_bp=%d)", ReasonArmExclusionSkew, c.Origin, ptrOrZero(skew)))
		}

		// Per-(origin, domain) arm exclusion rates prevent Simpson's cancellation.
		type daKey struct{ domain, arm string }
		daExcluded := make(map[daKey]int64)
		daPlanned := make(map[daKey]int64)
		domArms := make(map[string]map[string]bool)
		for _, cell := range c.Scorecard {
			k := daKey{domain: cell.Domain, arm: cell.ArmID}
			excl, err := CheckedAddNonNeg(cell.Counts.Blocked, cell.Counts.Unscored, "cell.excluded")
			if err != nil {
				return ExclusionAsymmetry{}, err
			}
			if daExcluded[k], err = CheckedAddNonNeg(daExcluded[k], excl, "da.excluded"); err != nil {
				return ExclusionAsymmetry{}, err
			}
			if daPlanned[k], err = CheckedAddNonNeg(daPlanned[k], cell.Counts.Planned, "da.planned"); err != nil {
				return ExclusionAsymmetry{}, err
			}
			if domArms[cell.Domain] == nil {
				domArms[cell.Domain] = make(map[string]bool)
			}
			domArms[cell.Domain][cell.ArmID] = true
		}
		for _, dom := range slices.Sorted(maps.Keys(domArms)) {
			items := make([]armExclStat, 0, len(domArms[dom]))
			for _, armID := range slices.Sorted(maps.Keys(domArms[dom])) {
				k := daKey{domain: dom, arm: armID}
				if daPlanned[k] == 0 {
					continue
				}
				rate, err := RatioBPFloor(daExcluded[k], daPlanned[k])
				if err != nil {
					return ExclusionAsymmetry{}, err
				}
				items = append(items, armExclStat{armID: armID, excluded: daExcluded[k], planned: daPlanned[k], rateBP: *rate})
			}
			dSkew, dExact, err := computeArmSkew(items)
			if err != nil {
				return ExclusionAsymmetry{}, err
			}
			if dSkew != nil && (maxDomainSkew == nil || *dSkew > *maxDomainSkew) {
				maxDomainSkew = cloneInt64Ptr(dSkew)
			}
			if dExact {
				out.ExactDomainAsymmetry = true
			}
			if (dSkew != nil && *dSkew > maxSkewBP) || (maxSkewBP == 0 && dExact) {
				out.Asymmetric = true
				out.Details = append(out.Details, fmt.Sprintf("%s:%s/%s(skew_bp=%d)", ReasonDomainExclusionSkew, c.Origin, dom, ptrOrZero(dSkew)))
			}
		}
	}

	out.CohortArmSkewBP = maxCohortSkew
	out.DomainArmSkewBP = maxDomainSkew

	var maxPairDiff int64
	var maxPairSkew *int64
	for i := range intervals {
		ci := &intervals[i]
		for j := range ci.Contrasts {
			ct := &ci.Contrasts[j]
			checkStratum := func(scope string, ss pairs.StratumSummary) error {
				diff, err := CheckedAbsDiffInt64(ss.MissingTreatmentOnly, ss.MissingBaselineOnly)
				if err != nil {
					return err
				}
				totPairs, err := CheckedAddNonNeg(ss.MatchedPairs, ss.MissingPairs, "stratum.total_pairs")
				if err != nil {
					return err
				}
				pSkew, err := RatioBPFloor(diff, totPairs)
				if err != nil {
					return err
				}
				if diff > maxPairDiff {
					maxPairDiff = diff
				}
				if pSkew != nil && (maxPairSkew == nil || *pSkew > *maxPairSkew) {
					maxPairSkew = cloneInt64Ptr(pSkew)
				}
				if (maxSkewBP == 0 && (ss.UnbalancedExclusions || diff > 0)) || (pSkew != nil && *pSkew > maxSkewBP) {
					out.PairUnbalanced = true
					out.Asymmetric = true
					ct.AsymmetricExclusions = true
					ci.AsymmetricExclusions = true
					out.Details = append(out.Details, fmt.Sprintf("%s:%s/%s/%s(miss_t=%d,miss_b=%d)",
						ReasonUnbalancedPairExclusions, ci.Origin, ct.Contrast.ID, scope, ss.MissingTreatmentOnly, ss.MissingBaselineOnly))
				}
				return nil
			}
			if err := checkStratum("overall", ct.Overall); err != nil {
				return ExclusionAsymmetry{}, err
			}
			for _, ds := range ct.ByDomain {
				if err := checkStratum("domain:"+ds.Key, ds); err != nil {
					return ExclusionAsymmetry{}, err
				}
			}
			for _, ts := range ct.ByTier {
				if err := checkStratum("tier:"+ts.Key, ts); err != nil {
					return ExclusionAsymmetry{}, err
				}
			}
		}
	}
	out.MaxPairMissingDiff = maxPairDiff
	out.MaxPairSkewBP = maxPairSkew
	slices.Sort(out.Details)
	out.Details = slices.Compact(out.Details)
	return out, nil
}

func reconcileSchedule(sched *plan.Schedule, proto wire.Protocol, slots []report.SlotRecord) (*ScheduleExtension, error) {
	if sched == nil {
		return nil, nil
	}
	if err := plan.VerifySchedule(*sched, proto); err != nil {
		if errors.Is(err, plan.ErrProtocolChanged) {
			return nil, fmt.Errorf("%w: schedule: %v", ErrMixedProtocol, err)
		}
		return nil, fmt.Errorf("%w: schedule: %v", ErrIntegrityMismatch, err)
	}
	byID := make(map[string]wire.Slot, len(sched.Slots))
	for _, ps := range sched.Slots {
		byID[ps.Slot.SlotID] = ps.Slot
	}
	var matched, unscheduled int64
	seen := make(map[string]bool, len(slots))
	var err error
	for _, sr := range slots {
		want, ok := byID[sr.Slot.SlotID]
		if !ok {
			if unscheduled, err = CheckedAddNonNeg(unscheduled, 1, "unscheduled_slots"); err != nil {
				return nil, err
			}
			continue
		}
		if sr.Slot.PairKey != want.PairKey ||
			sr.Slot.ArmID != want.ArmID ||
			sr.Slot.CaseID != want.CaseID ||
			sr.Slot.FamilyID != want.FamilyID ||
			sr.Slot.Stage != want.Stage ||
			sr.Slot.PacketSHA != want.PacketSHA ||
			sr.Slot.LimitID != want.LimitID {
			return nil, fmt.Errorf("%w: slot %q fields diverge from verified schedule", ErrIntegrityMismatch, sr.Slot.SlotID)
		}
		if !seen[sr.Slot.SlotID] {
			seen[sr.Slot.SlotID] = true
			if matched, err = CheckedAddNonNeg(matched, 1, "matched_slots"); err != nil {
				return nil, err
			}
		}
	}
	missing, err := CheckedSubInt64(sched.TotalSlots, matched)
	if err != nil || missing < 0 {
		return nil, fmt.Errorf("%w: matched slots %d > scheduled %d", ErrIntegrityMismatch, matched, sched.TotalSlots)
	}
	covBP, err := RatioBPFloor(matched, sched.TotalSlots)
	if err != nil {
		return nil, err
	}
	return &ScheduleExtension{
		ScheduleSHA:      sched.ScheduleSHA,
		ProtocolSHA:      sched.ProtocolSHA,
		Seed:             sched.Seed,
		BlockByPairKey:   sched.BlockByPairKey,
		TotalSlots:       sched.TotalSlots,
		TrancheCount:     int64(len(sched.Tranches)),
		MatchedSlots:     matched,
		MissingSlots:     missing,
		UnscheduledSlots: unscheduled,
		CoverageBP:       covBP,
		Complete:         missing == 0 && unscheduled == 0,
		Caps:             sched.Caps,
	}, nil
}

func summarizeUXPanels(panels []uxpanel.PanelReport, protocolSHA string, runOrigins map[string]bool) ([]UXPanelExtension, error) {
	sorted := slices.Clone(panels)
	slices.SortFunc(sorted, func(a, b uxpanel.PanelReport) int {
		if a.ReportSHA < b.ReportSHA {
			return -1
		}
		if a.ReportSHA > b.ReportSHA {
			return 1
		}
		return 0
	})
	seen := make(map[string]bool, len(sorted))
	out := make([]UXPanelExtension, 0, len(sorted))
	for i, p := range sorted {
		if p.Kind != uxpanel.KindPanelReport {
			return nil, fmt.Errorf("%w: ux_panels[%d] kind %q != %q", ErrInvalidInput, i, p.Kind, uxpanel.KindPanelReport)
		}
		if err := uxpanel.VerifyReportSHA(p); err != nil {
			return nil, fmt.Errorf("%w: ux_panels[%d]: %v", ErrIntegrityMismatch, i, err)
		}
		if seen[p.ReportSHA] {
			return nil, fmt.Errorf("%w: duplicate ux_panel report_sha %s", ErrDuplicateID, p.ReportSHA)
		}
		seen[p.ReportSHA] = true
		if p.ProtocolSHA != protocolSHA {
			return nil, fmt.Errorf("%w: ux_panels[%d] protocol_sha %s != %s", ErrMixedProtocol, i, p.ProtocolSHA, protocolSHA)
		}
		if err := wire.ValidateEnum("ux_panel.origin", p.Origin, wire.ValidOrigins()); err != nil {
			return nil, fmt.Errorf("%w: ux_panels[%d]: %v", ErrInvalidInput, i, err)
		}
		if p.Behavior.Overall.MergedIntoVisualBP {
			return nil, fmt.Errorf("%w: ux_panels[%d] merges behavior receipts into visual scores", ErrIntegrityMismatch, i)
		}
		for tr, bs := range p.Behavior.ByTrack {
			if bs.MergedIntoVisualBP {
				return nil, fmt.Errorf("%w: ux_panels[%d] track %q merges behavior receipts into visual scores", ErrIntegrityMismatch, i, tr)
			}
		}

		// Mirror checks must never inflate sample counts.
		if p.Visual.Overall.SampleCount != p.Visual.Overall.RootPairCount {
			return nil, fmt.Errorf("%w: ux_panels[%d] sample_count %d != root_pair_count %d",
				ErrIntegrityMismatch, i, p.Visual.Overall.SampleCount, p.Visual.Overall.RootPairCount)
		}

		originMatches := len(runOrigins) == 0 || (len(runOrigins) == 1 && runOrigins[p.Origin])
		reasons := make([]string, 0)
		if p.SyntheticOnly || p.Origin == wire.OriginFixture {
			reasons = append(reasons, ReasonSyntheticOrigin)
		} else if p.Origin != wire.OriginControlled {
			reasons = append(reasons, ReasonNonControlledOrigin)
		}
		if !originMatches {
			reasons = append(reasons, ReasonUXPanelOriginMismatch)
		}
		if p.Visual.Overall.RootPairCount == 0 {
			reasons = append(reasons, ReasonUXPanelZeroCoverage)
		}
		if p.Visual.Overall.PendingAdjudication > 0 {
			reasons = append(reasons, ReasonUXPanelPending)
		}
		if p.Visual.Overall.Unscored > 0 {
			reasons = append(reasons, ReasonUXPanelUnscored)
		}
		if p.Visual.Overall.RootPairCount > 0 && !p.Visual.PositionCheck.MeetsConfiguredRate {
			reasons = append(reasons, ReasonUXMirrorRateUnmet)
		}
		if p.Visual.PositionCheck.InconsistentMirrorPairs > 0 {
			reasons = append(reasons, ReasonUXMirrorInconsistent)
		}
		if p.Behavior.Overall.TreatmentFail > 0 || p.Behavior.Overall.BaselineFail > 0 {
			reasons = append(reasons, ReasonUXBehaviorFailed)
		}
		if p.Behavior.Overall.TreatmentUnscored > 0 || p.Behavior.Overall.BaselineUnscored > 0 {
			reasons = append(reasons, ReasonUXBehaviorUnscored)
		}
		if p.Behavior.Overall.DiscrepantWithVis > 0 {
			reasons = append(reasons, ReasonUXBehaviorDiscrepancy)
		}
		slices.Sort(reasons)
		reasons = slices.Compact(reasons)

		visByTrack := make(map[string]uxpanel.TrackVisualSummary, len(p.Visual.ByTrack))
		maps.Copy(visByTrack, p.Visual.ByTrack)
		behByTrack := make(map[string]uxpanel.TrackBehaviorSummary, len(p.Behavior.ByTrack))
		maps.Copy(behByTrack, p.Behavior.ByTrack)

		out = append(out, UXPanelExtension{
			ReportSHA:              p.ReportSHA,
			ProtocolSHA:            p.ProtocolSHA,
			Origin:                 p.Origin,
			SyntheticOnly:          p.SyntheticOnly,
			Recommendation:         p.Recommendation,
			OriginMatchesRun:       originMatches,
			MergedIntoVisualScores: false,
			VisualOverall:          p.Visual.Overall,
			VisualByTrack:          visByTrack,
			PositionCheck:          p.Visual.PositionCheck,
			BehaviorOverall:        p.Behavior.Overall,
			BehaviorByTrack:        behByTrack,
			HoldReasons:            reasons,
		})
	}
	return out, nil
}

func appendUniqueSorted(dst []string, items ...string) []string {
	dst = append(dst, items...)
	slices.Sort(dst)
	return slices.Compact(dst)
}

func ptrOrZero(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
