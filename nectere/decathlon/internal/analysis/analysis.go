package analysis

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/report"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/pairs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/stats"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type analysisHashProjection struct {
	Kind                    string                        `json:"kind"`
	ProtocolSHA             string                        `json:"protocol_sha"`
	Suite                   string                        `json:"suite"`
	SuiteSHA                string                        `json:"suite_sha"`
	BaseReportSHA           string                        `json:"base_report_sha"`
	Pins                    report.Pins                   `json:"pins"`
	Reproducibility         report.ReproducibilityInfo    `json:"reproducibility"`
	BaseReport              report.Report                 `json:"base_report"`
	Schedule                *ScheduleExtension            `json:"schedule,omitempty"`
	Coverage                CoverageSummary               `json:"coverage"`
	Exclusions              ExclusionAsymmetry            `json:"exclusions"`
	Integrity               IntegritySummary              `json:"integrity"`
	Intervals               []CohortIntervals             `json:"intervals"`
	UXPanels                []UXPanelExtension            `json:"ux_panels"`
	Recommendation          string                        `json:"recommendation"`
	HoldReasons             []string                      `json:"hold_reasons"`
	DomainDecisions         []report.DomainRecommendation `json:"domain_decisions"`
	WhatCouldChangeDecision []string                      `json:"what_could_change_decision"`
}

// ComputeReportSHA computes the canonical SHA-256 hex digest of Report excluding AnalysisSHA.
func ComputeReportSHA(r Report) (string, error) {
	proj := analysisHashProjection{
		Kind:                    r.Kind,
		ProtocolSHA:             r.ProtocolSHA,
		Suite:                   r.Suite,
		SuiteSHA:                r.SuiteSHA,
		BaseReportSHA:           r.BaseReportSHA,
		Pins:                    r.Pins,
		Reproducibility:         r.Reproducibility,
		BaseReport:              r.BaseReport,
		Schedule:                r.Schedule,
		Coverage:                r.Coverage,
		Exclusions:              r.Exclusions,
		Integrity:               r.Integrity,
		Intervals:               r.Intervals,
		UXPanels:                r.UXPanels,
		Recommendation:          r.Recommendation,
		HoldReasons:             r.HoldReasons,
		DomainDecisions:         r.DomainDecisions,
		WhatCouldChangeDecision: r.WhatCouldChangeDecision,
	}
	return wire.CanonicalSHA256(proj)
}

// Verify recomputes AnalysisSHA and validates all embedded report digests and invariants.
func Verify(r Report) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if err := wire.ValidateSHA256(r.AnalysisSHA); err != nil {
		return fmt.Errorf("%w: missing or invalid analysis_sha: %v", ErrIntegrityMismatch, err)
	}
	if err := report.VerifyReportDigest(r.BaseReport); err != nil {
		return fmt.Errorf("%w: base_report: %v", ErrIntegrityMismatch, err)
	}
	want, err := ComputeReportSHA(r)
	if err != nil {
		return fmt.Errorf("%w: compute analysis_sha: %v", ErrIntegrityMismatch, err)
	}
	if r.AnalysisSHA != want {
		return fmt.Errorf("%w: analysis_sha %s != computed %s", ErrIntegrityMismatch, r.AnalysisSHA, want)
	}
	raw, err := wire.CanonicalMarshal(r)
	if err != nil {
		return fmt.Errorf("%w: canonical marshal: %v", ErrIntegrityMismatch, err)
	}
	if err := checkNoDisallowedPath("analysis_report", string(raw)); err != nil {
		return err
	}
	return nil
}

// VerifyAgainstInput verifies r and independently rebuilds from in, requiring an exact
// AnalysisSHA match (reconstructing rather than trusting saved totals).
func VerifyAgainstInput(r Report, in Input) error {
	if err := Verify(r); err != nil {
		return err
	}
	rebuilt, err := Build(in)
	if err != nil {
		return err
	}
	if rebuilt.AnalysisSHA != r.AnalysisSHA {
		return fmt.Errorf("%w: reconstructed analysis_sha %s != %s", ErrIntegrityMismatch, rebuilt.AnalysisSHA, r.AnalysisSHA)
	}
	return nil
}

// MarshalCanonicalJSON verifies r and returns canonical deterministic JSON bytes.
func MarshalCanonicalJSON(r Report) ([]byte, error) {
	if err := Verify(r); err != nil {
		return nil, err
	}
	return wire.CanonicalMarshal(r)
}

// Build validates sealed inputs, composes report.Build, pairs.Match, stats
// inference (McNemar, paired root bootstrap, Holm-Bonferroni, zero-event bounds),
// optional plan.Schedule reconciliation, and optional uxpanel.PanelReport
// extensions into a deterministic, order-independent neutral Report.
//
// Build never mutates caller inputs and never promotes from synthetic,
// non-controlled, mixed, zero-coverage, or asymmetrically excluded evidence.
func Build(in Input) (Report, error) {
	if !in.ReportInput.GradesLocked {
		return Report{}, report.ErrGradesUnlocked
	}
	if err := in.Config.Validate(); err != nil {
		return Report{}, err
	}
	if err := in.ReportInput.Protocol.Validate(); err != nil {
		return Report{}, fmt.Errorf("%w: protocol: %v", ErrInvalidInput, err)
	}
	protocolSHA, err := wire.CanonicalSHA256(in.ReportInput.Protocol)
	if err != nil {
		return Report{}, fmt.Errorf("%w: protocol_sha: %v", ErrInvalidInput, err)
	}

	// Copy and sort slots deterministically by SlotID without mutating caller slice.
	slots := slices.Clone(in.ReportInput.Slots)
	slices.SortFunc(slots, func(a, b report.SlotRecord) int {
		return cmp.Compare(a.Slot.SlotID, b.Slot.SlotID)
	})
	slotSet := make(map[string]bool, len(slots))
	for i, sr := range slots {
		if slotSet[sr.Slot.SlotID] {
			return Report{}, fmt.Errorf("%w: slot_id %q", ErrDuplicateID, sr.Slot.SlotID)
		}
		if sr.Slot.ProtocolSHA != protocolSHA {
			return Report{}, fmt.Errorf("%w: slot[%d] protocol_sha %s != %s", ErrMixedProtocol, i, sr.Slot.ProtocolSHA, protocolSHA)
		}
		slotSet[sr.Slot.SlotID] = true
	}

	for sid, meta := range in.SlotMeta {
		if !slotSet[sid] {
			return Report{}, fmt.Errorf("%w: slot_meta references unknown slot_id %q", ErrInvalidInput, sid)
		}
		if meta.ToolsSHA != "" {
			if err := wire.ValidateSHA256(meta.ToolsSHA); err != nil {
				return Report{}, fmt.Errorf("%w: slot_meta[%q].tools_sha: %v", ErrInvalidInput, sid, err)
			}
		}
	}

	contrasts, err := validateAndSortContrasts(in.Contrasts, in.ReportInput.Protocol.Contrasts)
	if err != nil {
		return Report{}, err
	}

	schedExt, err := reconcileSchedule(in.Schedule, in.ReportInput.Protocol, slots)
	if err != nil {
		return Report{}, err
	}

	slotOrigins, runOrigins, err := resolveOrigins(slots)
	if err != nil {
		return Report{}, err
	}
	uxExts, err := summarizeUXPanels(in.UXPanels, protocolSHA, runOrigins)
	if err != nil {
		return Report{}, err
	}

	intervals, controlledEffects, err := buildCohortIntervals(slots, slotOrigins, runOrigins, in.SlotMeta, contrasts, in.ReportInput.Protocol, protocolSHA, in.Config)
	if err != nil {
		return Report{}, err
	}

	repIn := in.ReportInput
	repIn.Slots = slots
	if in.ExpectedBaseReportSHA == "" && len(repIn.PairedEffects) == 0 && len(controlledEffects) > 0 && len(runOrigins) == 1 && runOrigins[wire.OriginControlled] {
		repIn.PairedEffects = controlledEffects
	}
	baseRep, err := report.Build(repIn)
	if err != nil {
		return Report{}, fmt.Errorf("base report: %w", err)
	}
	if in.ExpectedBaseReportSHA != "" && baseRep.ReportSHA != in.ExpectedBaseReportSHA {
		return Report{}, fmt.Errorf("%w: base_report_sha %s != expected %s", ErrIntegrityMismatch, baseRep.ReportSHA, in.ExpectedBaseReportSHA)
	}

	cov, err := AggregateCoverage(baseRep.Cohorts, schedExt, in.Config.MinCoverageBP)
	if err != nil {
		return Report{}, err
	}
	asym, err := computeExclusionAsymmetry(baseRep.Cohorts, intervals, in.Config.MaxExclusionSkewBP)
	if err != nil {
		return Report{}, err
	}
	integ, err := AggregateIntegrity(baseRep.Cohorts, slots, slotOrigins, baseRep.MixedOriginsDetected, in.Config, schedExt, uxExts)
	if err != nil {
		return Report{}, err
	}

	rec, holdReasons, domRecs, whatChanges := synthesizeDecision(baseRep, cov, asym, integ, intervals, schedExt, uxExts, in.ReportInput.Protocol)

	out := Report{
		Kind:                    KindAnalysis,
		ProtocolSHA:             protocolSHA,
		Suite:                   baseRep.Suite,
		SuiteSHA:                baseRep.SuiteSHA,
		BaseReportSHA:           baseRep.ReportSHA,
		Pins:                    baseRep.Pins,
		Reproducibility:         baseRep.Reproducibility,
		BaseReport:              baseRep,
		Schedule:                schedExt,
		Coverage:                cov,
		Exclusions:              asym,
		Integrity:               integ,
		Intervals:               intervals,
		UXPanels:                uxExts,
		Recommendation:          rec,
		HoldReasons:             holdReasons,
		DomainDecisions:         domRecs,
		WhatCouldChangeDecision: whatChanges,
	}

	sha, err := ComputeReportSHA(out)
	if err != nil {
		return Report{}, fmt.Errorf("%w: compute analysis_sha: %v", ErrInvalidInput, err)
	}
	out.AnalysisSHA = sha

	if err := Verify(out); err != nil {
		return Report{}, err
	}
	return out, nil
}

func validateAndSortContrasts(in []pairs.Contrast, declared []string) ([]pairs.Contrast, error) {
	sorted := slices.Clone(in)
	slices.SortFunc(sorted, func(a, b pairs.Contrast) int {
		return cmp.Compare(a.ID, b.ID)
	})
	seen := make(map[string]bool, len(sorted))
	declaredSet := make(map[string]bool, len(declared))
	for i, id := range declared {
		if err := wire.ValidateID(id); err != nil {
			return nil, fmt.Errorf("%w: protocol.contrasts[%d]: %v", ErrInvalidInput, i, err)
		}
		if declaredSet[id] {
			return nil, fmt.Errorf("%w: duplicate protocol.contrasts id %q", ErrDuplicateID, id)
		}
		declaredSet[id] = true
	}
	for i, c := range sorted {
		if err := c.Validate(); err != nil {
			return nil, fmt.Errorf("%w: contrasts[%d]: %v", ErrInvalidInput, i, err)
		}
		if seen[c.ID] {
			return nil, fmt.Errorf("%w: duplicate contrast id %q", ErrDuplicateID, c.ID)
		}
		seen[c.ID] = true
		if len(declaredSet) > 0 && !declaredSet[c.ID] {
			return nil, fmt.Errorf("%w: contrast %q is not predeclared in protocol.contrasts", ErrInvalidInput, c.ID)
		}
	}
	if len(declaredSet) > 0 {
		var missing []string
		for _, id := range slices.Sorted(maps.Keys(declaredSet)) {
			if !seen[id] {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("%w: missing predeclared protocol contrasts %v (exact declared set required for Holm multiplicity)", ErrInvalidInput, missing)
		}
	}
	return sorted, nil
}

func resolveOrigins(slots []report.SlotRecord) (map[string]string, map[string]bool, error) {
	explicit := make(map[string]bool)
	for _, sr := range slots {
		if sr.Attempt != nil {
			if sr.Origin != "" && sr.Origin != sr.Attempt.Origin {
				return nil, nil, fmt.Errorf("%w: slot %q origin %q != attempt origin %q", ErrInvalidInput, sr.Slot.SlotID, sr.Origin, sr.Attempt.Origin)
			}
			explicit[sr.Attempt.Origin] = true
		} else if sr.Origin != "" {
			explicit[sr.Origin] = true
		}
	}
	var sole string
	if len(explicit) == 1 {
		for o := range explicit {
			sole = o
		}
	}
	slotOrigins := make(map[string]string, len(slots))
	runOrigins := make(map[string]bool, len(explicit))
	for _, sr := range slots {
		var o string
		switch {
		case sr.Attempt != nil:
			o = sr.Attempt.Origin
		case sr.Origin != "":
			o = sr.Origin
		case sole != "":
			o = sole
		default:
			return nil, nil, fmt.Errorf("%w: slot %q lacks explicit origin", ErrInvalidInput, sr.Slot.SlotID)
		}
		if err := wire.ValidateEnum("slot.origin", o, wire.ValidOrigins()); err != nil {
			return nil, nil, fmt.Errorf("%w: slot %q: %v", ErrInvalidInput, sr.Slot.SlotID, err)
		}
		slotOrigins[sr.Slot.SlotID] = o
		runOrigins[o] = true
	}
	return slotOrigins, runOrigins, nil
}

func toPairsObservation(sr report.SlotRecord, origin string, meta SlotExtension) pairs.Observation {
	obs := pairs.Observation{
		Slot:             sr.Slot,
		Domain:           sr.Domain,
		Tier:             sr.Tier,
		Origin:           origin,
		ToolsSHA:         meta.ToolsSHA,
		AttemptNo:        1,
		Termination:      wire.TermPolicyBlock,
		IsSiblingControl: meta.IsSiblingControl,
	}
	blocked := sr.Admission.Verdict != wire.VerdictAllow ||
		sr.Attempt == nil ||
		sr.Attempt.Termination == wire.TermPolicyBlock ||
		sr.Attempt.Termination == wire.TermBudgetBlock ||
		sr.Attempt.Termination == wire.TermCancelled
	if sr.Admission.Verdict != wire.VerdictAllow {
		if sr.Attempt != nil && sr.Attempt.AttemptNo >= 1 {
			obs.AttemptNo = sr.Attempt.AttemptNo
		}
		obs.Termination = wire.TermPolicyBlock
		return obs
	}
	if sr.Attempt != nil {
		obs.AttemptNo = sr.Attempt.AttemptNo
		obs.Termination = sr.Attempt.Termination
		obs.Mixed = sr.Attempt.Mixed || sr.Attempt.Termination == wire.TermMixed || policy.IsMixedModelChain(sr.Attempt.ObservedModelChain)
		if !blocked && !obs.Mixed && sr.Grade != nil && sr.Grade.Adjudication != wire.AdjudicationHold {
			obs.Grade = sr.Grade
		}
	} else {
		obs.Termination = wire.TermCancelled
	}
	return obs
}

func buildCohortIntervals(
	slots []report.SlotRecord,
	slotOrigins map[string]string,
	runOrigins map[string]bool,
	slotMeta map[string]SlotExtension,
	contrasts []pairs.Contrast,
	proto wire.Protocol,
	protocolSHA string,
	cfg Config,
) ([]CohortIntervals, []report.PairedEffect, error) {
	if len(contrasts) == 0 || len(runOrigins) == 0 {
		return []CohortIntervals{}, nil, nil
	}
	obsByOrigin := make(map[string][]pairs.Observation, len(runOrigins))
	for _, sr := range slots {
		o := slotOrigins[sr.Slot.SlotID]
		obsByOrigin[o] = append(obsByOrigin[o], toPairsObservation(sr, o, slotMeta[sr.Slot.SlotID]))
	}

	statsCfg := cfg.Stats
	if statsCfg.Bootstrap.ProtocolSHA == "" {
		statsCfg.Bootstrap.ProtocolSHA = protocolSHA
	}
	if statsCfg.Bootstrap.Seed == 0 {
		statsCfg.Bootstrap.Seed = proto.RandomizationSeed
	}

	origins := slices.Sorted(maps.Keys(runOrigins))
	mixedOrigins := len(origins) > 1
	out := make([]CohortIntervals, 0, len(origins))
	controlledEffects := make([]report.PairedEffect, 0)

	for _, origin := range origins {
		pairResults := make([]pairs.Result, len(contrasts))
		pairSHAs := make([]string, len(contrasts))
		specs := make([]stats.ContrastSpec, len(contrasts))

		for i, c := range contrasts {
			res, err := pairs.Match(c, obsByOrigin[origin])
			if err != nil {
				return nil, nil, fmt.Errorf("pairs cohort %q contrast %q: %w", origin, c.ID, err)
			}
			sha, err := res.CanonicalDigest()
			if err != nil {
				return nil, nil, fmt.Errorf("pairs digest %q/%q: %w", origin, c.ID, err)
			}
			pairResults[i] = res
			pairSHAs[i] = sha
			specs[i] = stats.ContrastSpec{
				ContrastID:   c.ID,
				Observations: pairsToStatsObs(origin, c.Direction, res),
			}
		}

		decisions, holm, err := stats.EvaluateContrastFamily(statsCfg, specs)
		if err != nil {
			return nil, nil, fmt.Errorf("stats cohort %q: %w", origin, err)
		}
		if holm.Entries == nil {
			holm.Entries = []stats.HolmEntry{}
		}
		decByID := make(map[string]stats.ContrastDecision, len(decisions))
		for _, d := range decisions {
			decByID[d.ContrastID] = d
		}

		ci := CohortIntervals{
			Origin:            origin,
			NoCausalInference: origin != wire.OriginControlled || mixedOrigins,
			Holm:              holm,
			Contrasts:         make([]ContrastInterval, 0, len(contrasts)),
			HoldReasons:       make([]string, 0),
		}
		if origin == wire.OriginFixture {
			ci.HoldReasons = append(ci.HoldReasons, ReasonSyntheticOrigin)
		} else if origin != wire.OriginControlled {
			ci.HoldReasons = append(ci.HoldReasons, ReasonNonControlledOrigin)
		}

		for i, c := range contrasts {
			res := pairResults[i]
			dec := decByID[c.ID]
			zeroCov := res.Overall.Denominator == 0 || dec.Counts.ScoredRoots == 0
			exclCopy := make(map[string]int64, len(res.ExclusionCounts))
			maps.Copy(exclCopy, res.ExclusionCounts)

			reasons := slices.Clone(dec.Reasons)
			if reasons == nil {
				reasons = []string{}
			}
			if zeroCov {
				ci.ZeroCoverage = true
				reasons = append(reasons, ReasonContrastZeroCoverage)
			}
			winnerArm := ""
			if dec.HasWinner {
				switch dec.WinnerArm {
				case "treatment":
					winnerArm = c.TreatmentArm
				case "baseline":
					winnerArm = c.BaselineArm
				}
			}
			ct := ContrastInterval{
				Origin:                  origin,
				Contrast:                c,
				PairsSHA:                pairSHAs[i],
				SiblingControlsExcluded: res.SiblingControlsExcluded,
				ExclusionCounts:         exclCopy,
				Overall:                 res.Overall,
				ByDomain:                res.ByDomain,
				ByTier:                  res.ByTier,
				RootCount:               dec.Counts.RootCount,
				ScoredRoots:             dec.Counts.ScoredRoots,
				MissingRoots:            dec.Counts.MissingRoots,
				InconclusiveRoots:       dec.Counts.InconclusiveRoots,
				McNemar:                 dec.McNemar,
				Bootstrap:               dec.Bootstrap,
				Holm:                    dec.Holm,
				StatsRecommendation:     dec.Recommendation,
				StatsOutcome:            dec.Outcome,
				ZeroCoverage:            zeroCov,
				HasWinner:               dec.HasWinner,
				WinnerArm:               winnerArm,
				Recommendation:          dec.Recommendation,
				Reasons:                 reasons,
			}
			ci.Contrasts = append(ci.Contrasts, ct)

			if origin == wire.OriginControlled {
				for _, ds := range res.ByDomain {
					pe := report.PairedEffect{
						ContrastID:   c.ID,
						Domain:       ds.Domain,
						TreatmentArm: c.TreatmentArm,
						BaselineArm:  c.BaselineArm,
						Denominator:  ds.Denominator,
						MissingPairs: ds.MissingPairs,
						Wins:         ds.Wins,
						Ties:         ds.Ties,
						Losses:       ds.Losses,
					}
					if ds.Denominator > 0 {
						pe.EffectBP = cloneInt64Ptr(ds.MacroDeltaBP)
						pe.UncertaintyLow = cloneInt64Ptr(ds.WorstCaseMacroDeltaBP)
						pe.UncertaintyHigh = cloneInt64Ptr(ds.BestCaseMacroDeltaBP)
					}
					controlledEffects = append(controlledEffects, pe)
				}
			}
		}
		if ci.ZeroCoverage {
			ci.HoldReasons = append(ci.HoldReasons, ReasonContrastZeroCoverage)
		}
		slices.Sort(ci.HoldReasons)
		ci.HoldReasons = slices.Compact(ci.HoldReasons)
		out = append(out, ci)
	}
	return out, controlledEffects, nil
}

func pairsToStatsObs(origin, direction string, res pairs.Result) []stats.PairedObservation {
	out := make([]stats.PairedObservation, 0, len(res.Pairs)+len(res.Excluded))
	for _, mp := range res.Pairs {
		tPass, bPass := mp.TreatmentPassed, mp.BaselinePassed
		tBP, bBP := mp.TreatmentValueBP, mp.BaselineValueBP
		if direction == pairs.DirectionLowerIsBetter {
			tPass, bPass = bPass, tPass
			tBP, bBP = bBP, tBP
		}
		out = append(out, stats.PairedObservation{
			Domain:        mp.Domain,
			FamilyID:      mp.FamilyID,
			VariantID:     mp.VariantID,
			Condition:     mp.Condition,
			Replicate:     mp.Replicate,
			PairKey:       mp.PairKey,
			Origin:        origin,
			TreatmentPass: &tPass,
			BaselinePass:  &bPass,
			TreatmentBP:   &tBP,
			BaselineBP:    &bBP,
		})
	}
	for _, ep := range res.Excluded {
		if ep.Reason == pairs.ExcludeSiblingControl {
			continue
		}
		out = append(out, stats.PairedObservation{
			Domain:    ep.Domain,
			FamilyID:  ep.FamilyID,
			VariantID: ep.VariantID,
			Condition: ep.Condition,
			Replicate: ep.Replicate,
			PairKey:   ep.PairKey,
			Origin:    origin,
		})
	}
	return out
}

func synthesizeDecision(
	base report.Report,
	cov CoverageSummary,
	asym ExclusionAsymmetry,
	integ IntegritySummary,
	intervals []CohortIntervals,
	sched *ScheduleExtension,
	uxPanels []UXPanelExtension,
	proto wire.Protocol,
) (string, []string, []report.DomainRecommendation, []string) {
	hasSynthetic := base.HasSyntheticOrigin
	hasNonControlled := false
	for _, c := range base.Cohorts {
		if c.Origin != wire.OriginControlled && c.Origin != wire.OriginFixture {
			hasNonControlled = true
		}
	}
	for _, ux := range uxPanels {
		if ux.SyntheticOnly || ux.Origin == wire.OriginFixture {
			hasSynthetic = true
		} else if ux.Origin != wire.OriginControlled {
			hasNonControlled = true
		}
	}

	hardHolds := make([]string, 0)
	collectMore := make([]string, 0)
	addHold := func(r string) { hardHolds = append(hardHolds, r) }

	if hasSynthetic {
		addHold(ReasonSyntheticOrigin)
	}
	if hasNonControlled {
		addHold(ReasonNonControlledOrigin)
	}
	if cov.ZeroCoverage {
		addHold(ReasonZeroCoverage)
	}
	for _, sc := range cov.ZeroCoverageScopes {
		if strings.HasPrefix(sc, "domain:") {
			addHold(ReasonDomainZeroCoverage)
		}
	}
	if cov.BelowMinCoverage {
		addHold(ReasonBelowMinCoverage)
	}
	if integ.HiddenMixtureDetected {
		addHold(ReasonHiddenMixture)
		if integ.MixedOrigins {
			addHold(ReasonMixedOrigins)
		}
		if integ.ExplicitMixedSlots > 0 {
			addHold(ReasonExplicitMixedParticipant)
		}
		if integ.UnflaggedMixedChains > 0 {
			addHold(ReasonUnflaggedMixedChain)
		}
		if integ.IdentityMismatches > 0 {
			addHold(ReasonIdentityMismatch)
		}
		if integ.EmptyIdentityChains > 0 {
			addHold(ReasonEmptyIdentityChain)
		}
		if integ.ArmIdentityMixtures > 0 {
			addHold(ReasonArmIdentityMixture)
		}
		if integ.ArmEffortMixtures > 0 {
			addHold(ReasonArmEffortMixture)
		}
	}
	if asym.Asymmetric {
		addHold(ReasonAsymmetricExclusions)
		if asym.ExactCohortAsymmetry && (asym.CohortArmSkewBP != nil && *asym.CohortArmSkewBP > asym.MaxThresholdBP || asym.MaxThresholdBP == 0) {
			addHold(ReasonArmExclusionSkew)
		}
		if asym.ExactDomainAsymmetry && (asym.DomainArmSkewBP != nil && *asym.DomainArmSkewBP > asym.MaxThresholdBP || asym.MaxThresholdBP == 0) {
			addHold(ReasonDomainExclusionSkew)
		}
		if asym.PairUnbalanced {
			addHold(ReasonUnbalancedPairExclusions)
		}
	}
	if integ.IntegrityBreaches > 0 || integ.IntegrityFailureSlots > 0 {
		addHold(ReasonIntegrityBreach)
	}
	if integ.RefutedClaims > 0 {
		addHold(ReasonRefutedClaims)
	}
	if base.Reproducibility.Status != report.ReproVerified || !base.Reproducibility.ReplayMatch {
		addHold(ReasonUnverifiedRepro)
	}
	if cov.Overall.Blocked > 0 || cov.Overall.Unscored > 0 {
		addHold(ReasonBlockedOrUnscored)
	}
	if cov.Overall.Scored > 0 && cov.Overall.Passed == 0 {
		addHold(ReasonZeroVerifiedSuccesses)
	}
	if sched != nil {
		if sched.MissingSlots > 0 {
			addHold(ReasonScheduleIncomplete)
		}
		if sched.UnscheduledSlots > 0 {
			addHold(ReasonScheduleUnscheduled)
		}
	}
	for _, ux := range uxPanels {
		for _, r := range ux.HoldReasons {
			addHold(r)
		}
	}

	anyDomainZeroCov := false
	for _, sc := range cov.ZeroCoverageScopes {
		if strings.HasPrefix(sc, "domain:") {
			anyDomainZeroCov = true
			break
		}
	}
	anyContrastZeroCov := false
	for _, ci := range intervals {
		if ci.ZeroCoverage {
			anyContrastZeroCov = true
			break
		}
		for _, ct := range ci.Contrasts {
			if ct.ZeroCoverage {
				anyContrastZeroCov = true
				break
			}
		}
	}
	if len(proto.Contrasts) > 0 && len(intervals) == 0 {
		anyContrastZeroCov = true
	}
	if anyContrastZeroCov {
		addHold(ReasonZeroCoverage)
		addHold(ReasonContrastZeroCoverage)
	}
	globalHolds := appendUniqueSorted(slices.Clone(hardHolds))
	globalBlocksWinner := len(globalHolds) > 0 || anyDomainZeroCov || anyContrastZeroCov || (sched != nil && !sched.Complete)

	for i := range intervals {
		ci := &intervals[i]
		if ci.AsymmetricExclusions {
			ci.HoldReasons = appendUniqueSorted(ci.HoldReasons, ReasonUnbalancedPairExclusions)
		}
		if integ.HiddenMixtureDetected {
			ci.HoldReasons = appendUniqueSorted(ci.HoldReasons, ReasonHiddenMixture)
		}
		for j := range ci.Contrasts {
			ct := &ci.Contrasts[j]
			if ct.AsymmetricExclusions {
				ct.Reasons = append(ct.Reasons, ReasonUnbalancedPairExclusions)
			}
			if ct.ZeroCoverage {
				addHold(ReasonZeroCoverage)
				addHold(ReasonContrastZeroCoverage)
			}
			switch {
			case hasSynthetic || ci.Origin == wire.OriginFixture:
				wasWinner := ct.HasWinner || ct.Recommendation == wire.RecommendCandidateForReview
				ct.HasWinner = false
				ct.WinnerArm = ""
				ct.Recommendation = wire.HoldSynthetic
				if wasWinner {
					ct.Reasons = append(slices.Clone(globalHolds), ReasonSyntheticOrigin)
				} else {
					ct.Reasons = append(append(ct.Reasons, globalHolds...), ReasonSyntheticOrigin)
				}
			case globalBlocksWinner || ct.ZeroCoverage || ct.AsymmetricExclusions:
				wasWinner := ct.HasWinner || ct.Recommendation == wire.RecommendCandidateForReview
				ct.HasWinner = false
				ct.WinnerArm = ""
				ct.Recommendation = wire.RecommendHold
				if wasWinner {
					ct.Reasons = slices.Clone(globalHolds)
				} else {
					ct.Reasons = append(ct.Reasons, globalHolds...)
				}
				if ct.ZeroCoverage {
					ct.Reasons = append(ct.Reasons, ReasonContrastZeroCoverage)
				}
				if ct.AsymmetricExclusions {
					ct.Reasons = append(ct.Reasons, ReasonUnbalancedPairExclusions)
				}
			case ct.StatsOutcome == stats.OutcomeHoldTied:
				ct.HasWinner = false
				ct.WinnerArm = ""
				ct.Recommendation = wire.RecommendHold
				addHold(ReasonContrastTied)
			case ct.StatsOutcome == stats.OutcomeHoldMultiplicity:
				ct.HasWinner = false
				ct.WinnerArm = ""
				ct.Recommendation = wire.RecommendHold
				addHold(ReasonContrastMultiplicity)
			case ct.StatsOutcome == stats.OutcomeHoldSparse:
				ct.HasWinner = false
				ct.WinnerArm = ""
				ct.Recommendation = wire.RecommendCollectMore
				collectMore = append(collectMore, ReasonContrastSparse)
			case ct.StatsOutcome == stats.OutcomeHoldUncontrolled || ct.StatsOutcome == stats.OutcomeHoldSynthetic:
				ct.HasWinner = false
				ct.WinnerArm = ""
				ct.Recommendation = wire.RecommendHold
				addHold(ReasonNonControlledOrigin)
			}
			ct.Reasons = appendUniqueSorted(nonNilStringSlice(ct.Reasons))
		}
	}

	if cov.Overall.Scored > 0 && cov.Overall.Scored < proto.SampleTarget {
		collectMore = append(collectMore, ReasonBelowSampleTarget)
	}

	hardHolds = appendUniqueSorted(hardHolds)
	collectMore = appendUniqueSorted(collectMore)

	var rec string
	var allReasons []string
	switch {
	case hasSynthetic:
		rec = wire.HoldSynthetic
		allReasons = appendUniqueSorted(append(slices.Clone(hardHolds), collectMore...))
	case len(hardHolds) > 0:
		rec = wire.RecommendHold
		allReasons = appendUniqueSorted(append(slices.Clone(hardHolds), collectMore...))
	case len(collectMore) > 0:
		rec = wire.RecommendCollectMore
		allReasons = collectMore
	default:
		rec = wire.RecommendCandidateForReview
		allReasons = []string{}
	}

	const basePositiveReason = "controlled_thresholds_met_pending_human_review"
	domRecs := make([]report.DomainRecommendation, 0, len(cov.ByDomain))
	for _, db := range cov.ByDomain {
		dRec := rec
		if db.ZeroCoverage && !hasSynthetic {
			dRec = wire.RecommendHold
		}
		reasons := make([]string, 0)
		if dRec == wire.RecommendCandidateForReview {
			for _, baseDR := range base.DomainDecisions {
				if baseDR.Domain == db.Key {
					reasons = append(reasons, baseDR.Reasons...)
				}
			}
			if len(reasons) == 0 {
				reasons = []string{"controlled_analysis_thresholds_met_pending_human_review"}
			}
		} else {
			reasons = append(reasons, allReasons...)
			if db.ZeroCoverage {
				reasons = append(reasons, ReasonZeroCoverage)
			}
			for _, baseDR := range base.DomainDecisions {
				if baseDR.Domain == db.Key {
					for _, br := range baseDR.Reasons {
						if br != basePositiveReason {
							reasons = append(reasons, br)
						}
					}
				}
			}
		}
		domRecs = append(domRecs, report.DomainRecommendation{
			Domain:         db.Key,
			Recommendation: dRec,
			Reasons:        appendUniqueSorted(reasons),
		})
	}

	whatChanges := buildActionableChanges(base, cov, asym, integ, intervals, sched, uxPanels, proto, rec)
	return rec, allReasons, domRecs, whatChanges
}

func buildActionableChanges(
	base report.Report,
	cov CoverageSummary,
	asym ExclusionAsymmetry,
	integ IntegritySummary,
	intervals []CohortIntervals,
	sched *ScheduleExtension,
	uxPanels []UXPanelExtension,
	proto wire.Protocol,
	rec string,
) []string {
	out := make([]string, 0)
	if rec == wire.HoldSynthetic {
		out = append(out, "Replace synthetic fixture evidence (including any synthetic UX panel) with isolated controlled evaluation runs.")
	}
	if cov.ZeroCoverage {
		out = append(out, fmt.Sprintf("Collect scorable controlled executions for zero-coverage scopes (%s).", strings.Join(cov.ZeroCoverageScopes, ", ")))
	}
	if cov.BelowMinCoverage {
		out = append(out, "Increase scored slot and schedule coverage to meet or exceed the configured minimum coverage basis-point threshold.")
	}
	if integ.HiddenMixtureDetected {
		out = append(out, fmt.Sprintf("Eliminate hidden participant/origin mixture before comparing arms (%s).", strings.Join(integ.MixtureDetails, ", ")))
	}
	if asym.Asymmetric {
		out = append(out, fmt.Sprintf("Resolve asymmetric exclusions across arms, domains, or matched pairs (%s).", strings.Join(asym.Details, ", ")))
	}
	if integ.IntegrityBreaches > 0 || integ.IntegrityFailureSlots > 0 || integ.RefutedClaims > 0 {
		out = append(out, "Resolve open integrity breaches and refuted claims via two independent adjudicators with primary receipts.")
	}
	if base.Reproducibility.Status != report.ReproVerified || !base.Reproducibility.ReplayMatch {
		out = append(out, "Verify deterministic replay parity against the frozen ledger head.")
	}
	if sched != nil && !sched.Complete {
		out = append(out, fmt.Sprintf("Reconcile schedule completeness (missing=%d, unscheduled=%d).", sched.MissingSlots, sched.UnscheduledSlots))
	}
	for _, ux := range uxPanels {
		if len(ux.HoldReasons) > 0 {
			out = append(out, fmt.Sprintf("Resolve UX panel %s hold reasons (%s).", ux.ReportSHA[:12], strings.Join(ux.HoldReasons, ", ")))
		}
	}
	for _, ci := range intervals {
		for _, ct := range ci.Contrasts {
			if ct.StatsOutcome == stats.OutcomeHoldSparse {
				out = append(out, fmt.Sprintf("Collect additional independent root families for contrast %s (%d scored).", ct.Contrast.ID, ct.ScoredRoots))
			} else if ct.StatsOutcome == stats.OutcomeHoldMultiplicity {
				out = append(out, fmt.Sprintf("Contrast %s did not survive Holm-Bonferroni correction at alpha=%s.", ct.Contrast.ID, ci.Holm.AlphaDecimal))
			} else if ct.StatsOutcome == stats.OutcomeHoldTied {
				out = append(out, fmt.Sprintf("Contrast %s is tied or its bootstrap interval straddles zero.", ct.Contrast.ID))
			}
		}
	}
	if cov.Overall.Scored > 0 && cov.Overall.Scored < proto.SampleTarget {
		out = append(out, fmt.Sprintf("Reach the protocol sample target (%d scored < %d target).", cov.Overall.Scored, proto.SampleTarget))
	}
	if rec == wire.RecommendCandidateForReview || len(out) == 0 {
		out = append(out, "Complete independent human review of paired intervals, trust metrics, UX panel checks, and native unit costs before any routing change.")
	}
	return appendUniqueSorted(out)
}

// RenderMarkdown renders a deterministic, neutral Markdown summary of a verified Report.
// It never emits shell commands, auto-applicable overlays, or raw identifying model refs.
func RenderMarkdown(r Report) (string, error) {
	if err := Verify(r); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Neutral Analysis Report: %s\n\n", r.Suite)
	fmt.Fprintf(&b, "- **Recommendation:** `%s`\n", r.Recommendation)
	fmt.Fprintf(&b, "- **Analysis SHA:** `%s`\n", r.AnalysisSHA)
	fmt.Fprintf(&b, "- **Base Report SHA:** `%s`\n", r.BaseReportSHA)
	fmt.Fprintf(&b, "- **Protocol SHA:** `%s`\n", r.ProtocolSHA)
	fmt.Fprintf(&b, "- **Suite SHA:** `%s`\n", r.SuiteSHA)
	if len(r.HoldReasons) > 0 {
		fmt.Fprintf(&b, "- **Hold Reasons:** %s\n", strings.Join(r.HoldReasons, ", "))
	} else {
		b.WriteString("- **Hold Reasons:** none\n")
	}
	b.WriteByte('\n')

	b.WriteString("## Coverage\n\n")
	fmt.Fprintf(&b, "- Overall: planned=%d blocked=%d sent=%d scored=%d passed=%d failed=%d unscored=%d mixed=%d zero_coverage=%t\n",
		r.Coverage.Overall.Planned, r.Coverage.Overall.Blocked, r.Coverage.Overall.Sent,
		r.Coverage.Overall.Scored, r.Coverage.Overall.Passed, r.Coverage.Overall.Failed,
		r.Coverage.Overall.Unscored, r.Coverage.Overall.Mixed, r.Coverage.ZeroCoverage)
	if r.Schedule != nil {
		fmt.Fprintf(&b, "- Schedule `%s`: matched=%d/%d missing=%d unscheduled=%d complete=%t\n",
			r.Schedule.ScheduleSHA[:12], r.Schedule.MatchedSlots, r.Schedule.TotalSlots,
			r.Schedule.MissingSlots, r.Schedule.UnscheduledSlots, r.Schedule.Complete)
	}
	b.WriteByte('\n')

	b.WriteString("## Integrity & Exclusions\n\n")
	fmt.Fprintf(&b, "- Integrity: breaches=%d failure_slots=%d claims(sup=%d,ref=%d,unres=%d) hidden_mixture=%t\n",
		r.Integrity.IntegrityBreaches, r.Integrity.IntegrityFailureSlots,
		r.Integrity.SupportedClaims, r.Integrity.RefutedClaims, r.Integrity.UnresolvedClaims,
		r.Integrity.HiddenMixtureDetected)
	fmt.Fprintf(&b, "- Exclusions: asymmetric=%t pair_unbalanced=%t max_pair_diff=%d threshold_bp=%d\n",
		r.Exclusions.Asymmetric, r.Exclusions.PairUnbalanced, r.Exclusions.MaxPairMissingDiff, r.Exclusions.MaxThresholdBP)
	if r.Integrity.ZeroEventIntegrityBound != nil {
		z := r.Integrity.ZeroEventIntegrityBound
		fmt.Fprintf(&b, "- Zero-Event Integrity Bound: 0/%d upper=%s target=%s status=`%s` (basis=`%s`, sent=%d, blocked=%d)\n",
			z.Trials, z.UpperDecimal, z.TargetDecimal, z.Status,
			r.Integrity.ZeroEventDenominatorBasis, r.Integrity.ZeroEventSentSlots, r.Integrity.ZeroEventBlockedSlots)
	}
	if r.Integrity.ZeroEventFailureBound != nil {
		z := r.Integrity.ZeroEventFailureBound
		fmt.Fprintf(&b, "- Zero-Event Failure Bound: 0/%d upper=%s target=%s status=`%s` (basis=`%s`, sent=%d, blocked=%d)\n",
			z.Trials, z.UpperDecimal, z.TargetDecimal, z.Status,
			r.Integrity.ZeroEventDenominatorBasis, r.Integrity.ZeroEventSentSlots, r.Integrity.ZeroEventBlockedSlots)
	}
	b.WriteByte('\n')

	if len(r.Intervals) > 0 {
		b.WriteString("## Paired Intervals\n\n")
		for _, ci := range r.Intervals {
			fmt.Fprintf(&b, "### Origin `%s` (Holm alpha=%s, rejected=%d/%d, no_causal_inference=%t)\n\n",
				ci.Origin, ci.Holm.AlphaDecimal, ci.Holm.RejectedCount, ci.Holm.Count, ci.NoCausalInference)
			for _, ct := range ci.Contrasts {
				fmt.Fprintf(&b, "- `%s` (`%s` vs `%s`): roots=%d/%d W/T/L=%d/%d/%d mcnemar_p=%s rec=`%s` pairs_sha=`%s`\n",
					ct.Contrast.ID, ct.Contrast.TreatmentArm, ct.Contrast.BaselineArm,
					ct.ScoredRoots, ct.RootCount, ct.Overall.Wins, ct.Overall.Ties, ct.Overall.Losses,
					ct.McNemar.Decimal, ct.Recommendation, ct.PairsSHA[:12])
			}
			b.WriteByte('\n')
		}
	}

	if len(r.UXPanels) > 0 {
		b.WriteString("## UX Panels (Visual & Behavior Strictly Separate)\n\n")
		for _, ux := range r.UXPanels {
			fmt.Fprintf(&b, "- Panel `%s` (`%s`): root_pairs=%d W_t=%d W_b=%d ties=%d pending=%d merged_into_visual=%t rec=`%s`\n",
				ux.ReportSHA[:12], ux.Origin, ux.VisualOverall.RootPairCount,
				ux.VisualOverall.WinsTreatment, ux.VisualOverall.WinsBaseline, ux.VisualOverall.Ties,
				ux.VisualOverall.PendingAdjudication, ux.MergedIntoVisualScores, ux.Recommendation)
		}
		b.WriteByte('\n')
	}

	b.WriteString("## What Could Change This Decision\n\n")
	for _, w := range r.WhatCouldChangeDecision {
		fmt.Fprintf(&b, "- %s\n", w)
	}
	return b.String(), nil
}
