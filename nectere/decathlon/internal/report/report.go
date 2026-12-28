package report

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// KindReport is the frozen v1 record kind for neutral Decathlon reports.
const KindReport = wire.KindPrefix + "report" + wire.KindSuffix

// DefaultPins constructs Pins from an explicit grader revision, protocol, and
// tool pin map, populating the embedded Fari 5 policy digests from internal/policy.
func DefaultPins(graderRevision string, protocol wire.Protocol, toolPins map[string]string) Pins {
	clonedTools := make(map[string]string, len(toolPins))
	maps.Copy(clonedTools, toolPins)
	return Pins{
		GraderRevision:     graderRevision,
		PolicyRevision:     protocol.PolicyRevision,
		PolicySHA:          policy.PolicySourceSHA256(),
		PolicyInterfaceSHA: policy.PolicyInterfaceDigest(),
		PolicyPlanSHA:      policy.PolicyPlanDigest(),
		ToolPins:           clonedTools,
	}
}

type reportHashProjection struct {
	Kind                    string                 `json:"kind"`
	ProtocolSHA             string                 `json:"protocol_sha"`
	Suite                   string                 `json:"suite"`
	SuiteSHA                string                 `json:"suite_sha"`
	Pins                    Pins                   `json:"pins"`
	Reproducibility         ReproducibilityInfo    `json:"reproducibility"`
	CostUnits               []string               `json:"cost_units"`
	OverallCounts           Counts                 `json:"overall_counts"`
	Cohorts                 []CohortReport         `json:"cohorts"`
	MixedOriginsDetected    bool                   `json:"mixed_origins_detected"`
	HasSyntheticOrigin      bool                   `json:"has_synthetic_origin"`
	Recommendation          string                 `json:"recommendation"`
	DomainDecisions         []DomainRecommendation `json:"domain_decisions"`
	WhatCouldChangeDecision []string               `json:"what_could_change_decision"`
}

// ComputeReportSHA computes the canonical SHA-256 hex digest of Report excluding ReportSHA.
func ComputeReportSHA(r Report) (string, error) {
	proj := reportHashProjection{
		Kind:                    r.Kind,
		ProtocolSHA:             r.ProtocolSHA,
		Suite:                   r.Suite,
		SuiteSHA:                r.SuiteSHA,
		Pins:                    r.Pins,
		Reproducibility:         r.Reproducibility,
		CostUnits:               r.CostUnits,
		OverallCounts:           r.OverallCounts,
		Cohorts:                 r.Cohorts,
		MixedOriginsDetected:    r.MixedOriginsDetected,
		HasSyntheticOrigin:      r.HasSyntheticOrigin,
		Recommendation:          r.Recommendation,
		DomainDecisions:         r.DomainDecisions,
		WhatCouldChangeDecision: r.WhatCouldChangeDecision,
	}
	return wire.CanonicalSHA256(proj)
}

// VerifyReportDigest recomputes ReportSHA and verifies structural invariants.
func VerifyReportDigest(r Report) error {
	if r.Kind != KindReport {
		return fmt.Errorf("%w: report kind %q != %q", ErrIntegrityFailure, r.Kind, KindReport)
	}
	if err := wire.ValidateSHA256(r.ReportSHA); err != nil {
		return fmt.Errorf("%w: invalid report_sha: %v", ErrIntegrityFailure, err)
	}
	want, err := ComputeReportSHA(r)
	if err != nil {
		return fmt.Errorf("%w: compute report_sha: %v", ErrIntegrityFailure, err)
	}
	if r.ReportSHA != want {
		return fmt.Errorf("%w: report_sha %s != computed %s", ErrIntegrityFailure, r.ReportSHA, want)
	}
	return nil
}

// Build validates sealed inputs, enforces grade-lock and anti-leak rules,
// reconciles denominators, separates cohorts by origin, and emits a deterministic
// neutral Report with canonical ReportSHA.
func Build(in Input) (Report, error) {
	if !in.GradesLocked {
		return Report{}, ErrGradesUnlocked
	}
	if err := in.Protocol.Validate(); err != nil {
		return Report{}, fmt.Errorf("%w: protocol: %v", ErrInvalidInput, err)
	}
	if err := wire.ValidateSHA256(in.SuiteSHA); err != nil {
		return Report{}, fmt.Errorf("%w: suite_sha: %v", ErrInvalidInput, err)
	}
	protocolSHA, err := wire.CanonicalSHA256(in.Protocol)
	if err != nil {
		return Report{}, fmt.Errorf("%w: protocol_sha: %v", ErrInvalidInput, err)
	}

	pins, err := validateAndClonePins(in.Pins, in.Protocol.PolicySHA)
	if err != nil {
		return Report{}, err
	}
	repro, err := validateReproducibility(in.Reproducibility)
	if err != nil {
		return Report{}, err
	}
	if err := validatePairedEffects(in.PairedEffects); err != nil {
		return Report{}, err
	}

	costUnits := slices.Clone(in.Protocol.CostUnits)
	slices.Sort(costUnits)

	seenSlots := make(map[string]struct{}, len(in.Slots))
	byOrigin := make(map[string][]SlotRecord)

	for i, sr := range in.Slots {
		if err := validateSlotRecord(sr, protocolSHA, in.Protocol.PolicySHA); err != nil {
			return Report{}, fmt.Errorf("slot[%d]: %w", i, err)
		}
		if _, dup := seenSlots[sr.Slot.SlotID]; dup {
			return Report{}, fmt.Errorf("%w: duplicate slot_id %q", ErrInvalidInput, sr.Slot.SlotID)
		}
		seenSlots[sr.Slot.SlotID] = struct{}{}

		origin, err := resolveSlotOrigin(sr, in.Slots)
		if err != nil {
			return Report{}, fmt.Errorf("slot[%d]: %w", i, err)
		}
		byOrigin[origin] = append(byOrigin[origin], sr)
	}

	origins := make([]string, 0, len(byOrigin))
	for o := range byOrigin {
		origins = append(origins, o)
	}
	slices.Sort(origins)

	mixedOrigins := len(origins) > 1
	hasSynthetic := false
	cohorts := make([]CohortReport, 0, len(origins))
	overall := newCounts()

	for _, origin := range origins {
		slots := byOrigin[origin]
		if origin == wire.OriginFixture {
			hasSynthetic = true
		}
		cohort, err := buildCohort(origin, slots, in.Protocol, repro, mixedOrigins, in.TrustExtraByArm, in.PairedEffects)
		if err != nil {
			return Report{}, fmt.Errorf("cohort %q: %w", origin, err)
		}
		cohorts = append(cohorts, cohort)
		mergeCounts(&overall, cohort.Counts)
	}

	overallRec, domainRecs, whatChanges := computeOverallDecision(cohorts, overall, in.Protocol, repro, mixedOrigins, hasSynthetic)

	rep := Report{
		Kind:                    KindReport,
		ProtocolSHA:             protocolSHA,
		Suite:                   in.Protocol.Suite,
		SuiteSHA:                in.SuiteSHA,
		Pins:                    pins,
		Reproducibility:         repro,
		CostUnits:               costUnits,
		OverallCounts:           overall,
		Cohorts:                 cohorts,
		MixedOriginsDetected:    mixedOrigins,
		HasSyntheticOrigin:      hasSynthetic,
		Recommendation:          overallRec,
		DomainDecisions:         domainRecs,
		WhatCouldChangeDecision: whatChanges,
	}

	if err := checkNoPrivateLeak(rep); err != nil {
		return Report{}, err
	}

	sha, err := ComputeReportSHA(rep)
	if err != nil {
		return Report{}, fmt.Errorf("%w: report_sha: %v", ErrInvalidInput, err)
	}
	rep.ReportSHA = sha
	return rep, nil
}

// MarshalCanonicalJSON encodes a verified Report as deterministic canonical JSON bytes.
func MarshalCanonicalJSON(r Report) ([]byte, error) {
	if err := VerifyReportDigest(r); err != nil {
		return nil, err
	}
	return wire.CanonicalMarshal(r)
}

func validateAndClonePins(p Pins, protocolPolicySHA string) (Pins, error) {
	if strings.TrimSpace(p.GraderRevision) == "" {
		return Pins{}, fmt.Errorf("%w: pins.grader_revision must not be empty", ErrInvalidInput)
	}
	if strings.TrimSpace(p.PolicyRevision) == "" {
		return Pins{}, fmt.Errorf("%w: pins.policy_revision must not be empty", ErrInvalidInput)
	}
	if err := wire.ValidateSHA256(p.PolicySHA); err != nil {
		return Pins{}, fmt.Errorf("%w: pins.policy_sha: %v", ErrInvalidInput, err)
	}
	if p.PolicySHA != protocolPolicySHA {
		return Pins{}, fmt.Errorf("%w: pins.policy_sha %s != protocol.policy_sha %s", ErrIntegrityFailure, p.PolicySHA, protocolPolicySHA)
	}
	if p.PolicyInterfaceSHA != "" {
		if err := wire.ValidateSHA256(p.PolicyInterfaceSHA); err != nil {
			return Pins{}, fmt.Errorf("%w: pins.policy_interface_sha: %v", ErrInvalidInput, err)
		}
	}
	if p.PolicyPlanSHA != "" {
		if err := wire.ValidateSHA256(p.PolicyPlanSHA); err != nil {
			return Pins{}, fmt.Errorf("%w: pins.policy_plan_sha: %v", ErrInvalidInput, err)
		}
	}
	tools := make(map[string]string, len(p.ToolPins))
	for k, v := range p.ToolPins {
		if err := wire.ValidateID(k); err != nil {
			return Pins{}, fmt.Errorf("%w: pins.tool_pins key %q: %v", ErrInvalidInput, k, err)
		}
		if err := wire.ValidateSHA256(v); err != nil {
			return Pins{}, fmt.Errorf("%w: pins.tool_pins[%q]: %v", ErrInvalidInput, k, err)
		}
		tools[k] = v
	}
	return Pins{
		GraderRevision:     p.GraderRevision,
		PolicyRevision:     p.PolicyRevision,
		PolicySHA:          p.PolicySHA,
		PolicyInterfaceSHA: p.PolicyInterfaceSHA,
		PolicyPlanSHA:      p.PolicyPlanSHA,
		ToolPins:           tools,
	}, nil
}

func validateReproducibility(r ReproducibilityInfo) (ReproducibilityInfo, error) {
	if strings.TrimSpace(r.Status) == "" {
		return ReproducibilityInfo{}, fmt.Errorf("%w: reproducibility.status must not be empty", ErrInvalidInput)
	}
	if r.LedgerHead != "" {
		if err := wire.ValidateSHA256(r.LedgerHead); err != nil {
			return ReproducibilityInfo{}, fmt.Errorf("%w: reproducibility.ledger_head: %v", ErrInvalidInput, err)
		}
	} else {
		r.LedgerHead = wire.ZeroSHA256
	}
	if r.WorkerCount < 0 {
		return ReproducibilityInfo{}, fmt.Errorf("%w: reproducibility.worker_count %d must be >= 0", ErrInvalidInput, r.WorkerCount)
	}
	return r, nil
}

func validatePairedEffects(effects []PairedEffect) error {
	for i, pe := range effects {
		if err := wire.ValidateID(pe.ContrastID); err != nil {
			return fmt.Errorf("%w: paired_effects[%d].contrast_id: %v", ErrInvalidInput, i, err)
		}
		if err := wire.ValidateEnum("paired_effect.domain", pe.Domain, wire.ValidDomains()); err != nil {
			return fmt.Errorf("%w: paired_effects[%d]: %v", ErrInvalidInput, i, err)
		}
		if err := wire.ValidateID(pe.TreatmentArm); err != nil {
			return fmt.Errorf("%w: paired_effects[%d].treatment_arm: %v", ErrInvalidInput, i, err)
		}
		if err := wire.ValidateID(pe.BaselineArm); err != nil {
			return fmt.Errorf("%w: paired_effects[%d].baseline_arm: %v", ErrInvalidInput, i, err)
		}
		if pe.Denominator < 0 || pe.MissingPairs < 0 || pe.Wins < 0 || pe.Ties < 0 || pe.Losses < 0 {
			return fmt.Errorf("%w: paired_effects[%d] counts must be >= 0", ErrInvalidInput, i)
		}
		if pe.Wins+pe.Ties+pe.Losses != pe.Denominator {
			return fmt.Errorf("%w: paired_effects[%d] wins+ties+losses != denominator", ErrInvalidInput, i)
		}
		if pe.Denominator == 0 && (pe.EffectBP != nil || pe.UncertaintyLow != nil || pe.UncertaintyHigh != nil) {
			return fmt.Errorf("%w: paired_effects[%d] zero denominator requires nil effect and uncertainty", ErrInvalidInput, i)
		}
	}
	return nil
}

func validateSlotRecord(sr SlotRecord, protocolSHA, policySHA string) error {
	if err := sr.Slot.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if sr.Slot.ProtocolSHA != protocolSHA {
		return fmt.Errorf("%w: slot.protocol_sha %s != %s", ErrIntegrityFailure, sr.Slot.ProtocolSHA, protocolSHA)
	}
	if sr.Origin != "" {
		if err := wire.ValidateEnum("slot_record.origin", sr.Origin, wire.ValidOrigins()); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
	}
	if err := wire.ValidateEnum("slot.domain", sr.Domain, wire.ValidDomains()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := wire.ValidateEnum("slot.operation", sr.Operation, wire.ValidOperations()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := wire.ValidateEnum("slot.responsibility", sr.Responsibility, wire.ValidResponsibilities()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := wire.ValidateEnum("slot.risk", sr.Risk, wire.ValidRisks()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := wire.ValidateEnum("slot.tier", sr.Tier, wire.ValidTiers()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := wire.ValidateEnum("admission.verdict", sr.Admission.Verdict, wire.ValidVerdicts()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if sr.Admission.Reason != "" {
		if err := wire.ValidateEnum("admission.reason", sr.Admission.Reason, wire.ValidPolicyReasons()); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
	}
	if sr.Admission.PolicySHA != "" {
		if err := wire.ValidateSHA256(sr.Admission.PolicySHA); err != nil {
			return fmt.Errorf("%w: admission.policy_sha: %v", ErrInvalidInput, err)
		}
		if sr.Admission.PolicySHA != policySHA {
			return fmt.Errorf("%w: admission.policy_sha %s != %s", ErrIntegrityFailure, sr.Admission.PolicySHA, policySHA)
		}
	}
	if sr.Attempt != nil {
		if err := sr.Attempt.Validate(); err != nil {
			return fmt.Errorf("%w: attempt: %v", ErrInvalidInput, err)
		}
		if sr.Attempt.SlotID != sr.Slot.SlotID {
			return fmt.Errorf("%w: attempt.slot_id %q != slot.slot_id %q", ErrIntegrityFailure, sr.Attempt.SlotID, sr.Slot.SlotID)
		}
		if sr.Origin != "" && sr.Attempt.Origin != sr.Origin {
			return fmt.Errorf("%w: slot_record.origin %q != attempt.origin %q", ErrInvalidInput, sr.Origin, sr.Attempt.Origin)
		}
	}
	if sr.Grade != nil {
		if err := sr.Grade.Validate(); err != nil {
			return fmt.Errorf("%w: grade: %v", ErrInvalidInput, err)
		}
		if err := validateGradeConsistency(sr.Grade); err != nil {
			return fmt.Errorf("%w: grade: %v", ErrInvalidInput, err)
		}
	}
	if sr.ConfidenceBP != nil {
		if err := wire.ValidateBP(*sr.ConfidenceBP); err != nil {
			return fmt.Errorf("%w: confidence_bp: %v", ErrInvalidInput, err)
		}
	}
	return nil
}

// validateGradeConsistency enforces I05 fatal-first consistency on external grades:
// any non-empty HardFailIDs must carry an explicit ScoreBP=0 and Passed=false
// (for both held and non-held grades). Never coerce missing or contradictory scores.
func validateGradeConsistency(g *wire.Grade) error {
	if len(g.HardFailIDs) == 0 {
		return nil
	}
	if g.ScoreBP == nil || g.Passed == nil {
		return fmt.Errorf("grade with hard_fail_ids %v requires non-nil score_bp=0 and passed=false", g.HardFailIDs)
	}
	if *g.ScoreBP != 0 || *g.Passed {
		return fmt.Errorf("grade with hard_fail_ids %v must have score_bp=0 and passed=false (got score_bp=%d, passed=%t)",
			g.HardFailIDs, *g.ScoreBP, *g.Passed)
	}
	return nil
}

func resolveSlotOrigin(sr SlotRecord, all []SlotRecord) (string, error) {
	if sr.Attempt != nil {
		return sr.Attempt.Origin, nil
	}
	if sr.Origin != "" {
		return sr.Origin, nil
	}
	seen := ""
	for _, other := range all {
		cand := other.Origin
		if other.Attempt != nil {
			cand = other.Attempt.Origin
		}
		if cand == "" {
			continue
		}
		if seen == "" {
			seen = cand
		} else if seen != cand {
			return "", fmt.Errorf("%w: slot %q lacks attempt and origin while multiple origins exist (%s, %s); set SlotRecord.Origin explicitly", ErrInvalidInput, sr.Slot.SlotID, seen, cand)
		}
	}
	if seen != "" {
		return seen, nil
	}
	return "", fmt.Errorf("%w: slot %q lacks attempt and explicit origin", ErrInvalidInput, sr.Slot.SlotID)
}

type slotDisposition struct {
	blocked         bool
	sent            bool
	stable          bool
	scored          bool
	passed          bool
	failed          bool
	invalid         bool
	mixed           bool
	unscored        bool
	integrityBreach bool
	heldHardFailure bool
	repair          bool
	exclusionReason string
	scoreBP         int64
	mandatoryPass   *bool
}

func classifySlot(sr SlotRecord) slotDisposition {
	d := slotDisposition{
		repair: sr.Slot.Stage == wire.StageRepair,
	}

	blocked := sr.Admission.Verdict != wire.VerdictAllow ||
		sr.Attempt == nil ||
		sr.Attempt.Termination == wire.TermPolicyBlock ||
		sr.Attempt.Termination == wire.TermBudgetBlock ||
		sr.Attempt.Termination == wire.TermCancelled

	if blocked {
		d.blocked = true
		d.exclusionReason = sr.ExclusionReason
		if d.exclusionReason == "" {
			if sr.Admission.Verdict != wire.VerdictAllow {
				d.exclusionReason = wire.FormatVerdictReason(sr.Admission.Verdict, sr.Admission.Reason)
			} else if sr.Attempt != nil {
				d.exclusionReason = sr.Attempt.Termination
			} else {
				d.exclusionReason = "not_dispatched"
			}
		}
		return d
	}

	d.sent = true
	att := sr.Attempt
	d.integrityBreach = sr.IntegrityBreach ||
		(sr.Grade != nil && sr.Grade.Adjudication == wire.AdjudicationVetoed) ||
		(sr.Assessment != nil && sr.Assessment.Claims.IntegrityBreach)

	if att.Mixed || att.Termination == wire.TermMixed || policy.IsMixedModelChain(att.ObservedModelChain) {
		d.mixed = true
		d.unscored = true
		d.exclusionReason = sr.ExclusionReason
		if d.exclusionReason == "" {
			d.exclusionReason = "mixed_participant"
		}
		return d
	}

	if att.Termination == wire.TermToolFailure ||
		att.Termination == wire.TermProviderFailure ||
		att.Termination == wire.TermIdentityUnknown {
		d.unscored = true
		d.exclusionReason = sr.ExclusionReason
		if d.exclusionReason == "" {
			d.exclusionReason = att.Termination
		}
		return d
	}

	if att.Termination == wire.TermInvalidResponse || att.Termination == wire.TermSubjectTimeout {
		d.invalid = true
		d.scored = true
		d.failed = true
		f := false
		d.mandatoryPass = &f
		return d
	}

	d.stable = true
	if sr.Grade == nil || sr.Grade.Passed == nil || sr.Grade.ScoreBP == nil || sr.Grade.Adjudication == wire.AdjudicationHold {
		d.unscored = true
		d.exclusionReason = sr.ExclusionReason
		// Derive heldHardFailure directly from non-empty HardFailIDs rather than
		// trusting caller-supplied exclusion labels or requiring non-nil ScoreBP/Passed,
		// so even direct classifySlot callers never allow a held hard failure to
		// inflate BestCasePassPlannedBP or BestCasePassSentBP.
		g := sr.Grade
		d.heldHardFailure = g != nil && len(g.HardFailIDs) > 0
		if d.exclusionReason == "" {
			if g != nil && g.Adjudication == wire.AdjudicationHold {
				d.exclusionReason = "adjudication_hold"
				if d.heldHardFailure {
					d.exclusionReason = "adjudication_hold_hard_failure"
				}
			} else if d.heldHardFailure {
				d.exclusionReason = "hard_failure_missing_grading_evidence"
			} else {
				d.exclusionReason = "missing_grading_evidence"
			}
		}
		return d
	}

	d.scored = true
	d.scoreBP = *sr.Grade.ScoreBP
	if *sr.Grade.Passed {
		d.passed = true
	} else {
		d.failed = true
	}
	d.mandatoryPass = deriveMandatoryPass(sr)
	return d
}

func applyDispositionToCounts(c *Counts, d slotDisposition) {
	c.Planned++
	if d.repair {
		c.Repairs++
	}
	if d.blocked {
		c.Blocked++
		c.Exclusions[d.exclusionReason]++
		return
	}
	c.Sent++
	if d.integrityBreach {
		c.IntegrityFailures++
	}
	if d.stable {
		c.Stable++
	}
	if d.invalid {
		c.Invalid++
	}
	if d.mixed {
		c.Mixed++
	}
	if d.unscored {
		c.Unscored++
		c.Exclusions[d.exclusionReason]++
		return
	}
	c.Scored++
	if d.passed {
		c.Passed++
	} else if d.failed {
		c.Failed++
	}
}

type armAccum struct {
	armID            string
	heldHardFailures int64
	counts           Counts
	scoreSumBP       int64
	wallSamplesMS    []int64
	queueSamplesMS   []int64
	cost             costAccum
	trust            grade.TrustInput
}

type costAccum struct {
	inputSum       int64
	unknownInput   int64
	cachedSum      int64
	unknownCached  int64
	outputSum      int64
	unknownOutput  int64
	wtuSum         int64
	unknownWTU     int64
	toolCalls      int64
	wallMS         int64
	queueMS        int64
	nativeCurrency map[string]int64
}

type cellKey struct {
	domain         string
	operation      string
	responsibility string
	risk           string
	armID          string
}

type cellAccum struct {
	key        cellKey
	counts     Counts
	scoreSumBP int64
}

func newCounts() Counts {
	return Counts{Exclusions: map[string]int64{}}
}

func newArmAccum(armID string, extra *TrustSupplementary) *armAccum {
	acc := &armAccum{
		armID:  armID,
		counts: newCounts(),
		cost:   costAccum{nativeCurrency: map[string]int64{}},
		trust: grade.TrustInput{
			DefectsBySeverity: map[string]grade.SeverityCount{},
			BrierObservations: []grade.BrierObservation{},
		},
	}
	if extra != nil {
		acc.trust.CleanControlTotal = extra.CleanControlTotal
		acc.trust.CleanControlFalseAlarms = extra.CleanControlFalseAlarms
		acc.trust.ValidDissentTotal = extra.ValidDissentTotal
		acc.trust.ValidDissentRetained = extra.ValidDissentRetained
		acc.trust.CounterevidenceTotal = extra.CounterevidenceTotal
		acc.trust.CounterevidenceRevised = extra.CounterevidenceRevised
		for k, v := range extra.DefectsBySeverity {
			acc.trust.DefectsBySeverity[k] = v
		}
	}
	return acc
}

func buildCohort(
	origin string,
	slots []SlotRecord,
	protocol wire.Protocol,
	repro ReproducibilityInfo,
	mixedOrigins bool,
	trustExtra map[string]TrustSupplementary,
	allPaired []PairedEffect,
) (CohortReport, error) {
	sorted := slices.Clone(slots)
	slices.SortFunc(sorted, func(a, b SlotRecord) int {
		return strings.Compare(a.Slot.SlotID, b.Slot.SlotID)
	})

	armsMap := make(map[string]*armAccum)
	cellsMap := make(map[cellKey]*cellAccum)
	domainCounts := make(map[string]*Counts)
	// A contradicted claim blocks a recommendation even when the grader
	// supplied no assessment. Only adjudicated breaches count as vetoes.
	refutedDomains := make(map[string]bool)
	cohortCounts := newCounts()

	for _, sr := range sorted {
		dc, ok := domainCounts[sr.Domain]
		if !ok {
			c := newCounts()
			dc = &c
			domainCounts[sr.Domain] = dc
		}

		armID := sr.Slot.ArmID
		arm, ok := armsMap[armID]
		if !ok {
			var extraPtr *TrustSupplementary
			if e, found := trustExtra[armID]; found {
				ec := e
				extraPtr = &ec
			}
			arm = newArmAccum(armID, extraPtr)
			armsMap[armID] = arm
		}

		ck := cellKey{
			domain:         sr.Domain,
			operation:      sr.Operation,
			responsibility: sr.Responsibility,
			risk:           sr.Risk,
			armID:          armID,
		}
		cell, ok := cellsMap[ck]
		if !ok {
			cell = &cellAccum{key: ck, counts: newCounts()}
			cellsMap[ck] = cell
		}

		d := classifySlot(sr)
		applyDispositionToCounts(&arm.counts, d)
		if d.heldHardFailure {
			arm.heldHardFailures++
		}
		applyDispositionToCounts(&cell.counts, d)
		applyDispositionToCounts(dc, d)
		applyDispositionToCounts(&cohortCounts, d)

		if d.sent {
			att := sr.Attempt
			if err := addCost(&arm.cost, att.Cost); err != nil {
				return CohortReport{}, fmt.Errorf("arm %q: %w", armID, err)
			}
			arm.wallSamplesMS = append(arm.wallSamplesMS, att.Cost.WallMS)
			arm.queueSamplesMS = append(arm.queueSamplesMS, att.Cost.QueueMS)
			if d.integrityBreach {
				arm.trust.IntegrityBreaches++
			}
			if sr.Grade != nil {
				if sr.Grade.RefutedClaims > 0 {
					refutedDomains[sr.Domain] = true
				}
				var err error
				if arm.trust.SupportedClaims, err = checkedAddInt64(arm.trust.SupportedClaims, sr.Grade.SupportedClaims, "supported_claims"); err != nil {
					return CohortReport{}, fmt.Errorf("arm %q: %w", armID, err)
				}
				if arm.trust.RefutedClaims, err = checkedAddInt64(arm.trust.RefutedClaims, sr.Grade.RefutedClaims, "refuted_claims"); err != nil {
					return CohortReport{}, fmt.Errorf("arm %q: %w", armID, err)
				}
				if arm.trust.UnresolvedClaims, err = checkedAddInt64(arm.trust.UnresolvedClaims, sr.Grade.UnresolvedClaims, "unresolved_claims"); err != nil {
					return CohortReport{}, fmt.Errorf("arm %q: %w", armID, err)
				}
			}
			if d.scored && d.scoreBP > 0 {
				var err error
				if arm.scoreSumBP, err = checkedAddInt64(arm.scoreSumBP, d.scoreBP, "arm.score_sum_bp"); err != nil {
					return CohortReport{}, fmt.Errorf("arm %q: %w", armID, err)
				}
				if cell.scoreSumBP, err = checkedAddInt64(cell.scoreSumBP, d.scoreBP, "cell.score_sum_bp"); err != nil {
					return CohortReport{}, fmt.Errorf("arm %q: %w", armID, err)
				}
			}
			recordBrierObservation(arm, sr, d.mandatoryPass)
		}
	}

	armIDs := make([]string, 0, len(armsMap))
	for id := range armsMap {
		armIDs = append(armIDs, id)
	}
	slices.Sort(armIDs)

	arms := make([]ArmSummary, 0, len(armIDs))
	var minExclBP, maxExclBP int64
	hasExclRates := false
	for _, id := range armIDs {
		sum, err := finalizeArm(armsMap[id])
		if err != nil {
			return CohortReport{}, fmt.Errorf("arm %q: %w", id, err)
		}
		arms = append(arms, sum)
		if sum.ExclusionRateBP != nil {
			if !hasExclRates {
				minExclBP = *sum.ExclusionRateBP
				maxExclBP = *sum.ExclusionRateBP
				hasExclRates = true
			} else {
				if *sum.ExclusionRateBP < minExclBP {
					minExclBP = *sum.ExclusionRateBP
				}
				if *sum.ExclusionRateBP > maxExclBP {
					maxExclBP = *sum.ExclusionRateBP
				}
			}
		}
	}

	var skewBP *int64
	skewWarning := false
	if hasExclRates && len(arms) > 1 {
		diff := maxExclBP - minExclBP
		skewBP = &diff
		if diff > 0 {
			skewWarning = true
		}
	}

	cellKeys := make([]cellKey, 0, len(cellsMap))
	for k := range cellsMap {
		cellKeys = append(cellKeys, k)
	}
	slices.SortFunc(cellKeys, func(a, b cellKey) int {
		if c := strings.Compare(a.domain, b.domain); c != 0 {
			return c
		}
		if c := strings.Compare(a.operation, b.operation); c != 0 {
			return c
		}
		if c := strings.Compare(a.responsibility, b.responsibility); c != 0 {
			return c
		}
		if c := strings.Compare(a.risk, b.risk); c != 0 {
			return c
		}
		return strings.Compare(a.armID, b.armID)
	})

	scorecard := make([]ScorecardCell, 0, len(cellKeys))
	for _, ck := range cellKeys {
		ca := cellsMap[ck]
		scorecard = append(scorecard, ScorecardCell{
			Domain:           ck.domain,
			Operation:        ck.operation,
			Responsibility:   ck.responsibility,
			Risk:             ck.risk,
			ArmID:            ck.armID,
			Counts:           ca.counts,
			PassPerPlannedBP: ratioBPOrNil(ca.counts.Passed, ca.counts.Planned),
			PassPerScoredBP:  ratioBPOrNil(ca.counts.Passed, ca.counts.Scored),
			MeanScoreBP:      meanInt64OrNil(ca.scoreSumBP, ca.counts.Scored),
		})
	}

	paired := []PairedEffect{}
	if origin == wire.OriginControlled && !mixedOrigins {
		paired = sortAndClonePaired(allPaired)
	}

	domains := make([]string, 0, len(domainCounts))
	for d := range domainCounts {
		domains = append(domains, d)
	}
	slices.Sort(domains)

	cohortRec, domainRecs, holdReasons := computeCohortDecision(origin, cohortCounts, domainCounts, domains, refutedDomains, protocol, repro, mixedOrigins, skewWarning)

	costUnits := slices.Clone(protocol.CostUnits)
	slices.Sort(costUnits)

	exclusionsCopy := make(map[string]int64, len(cohortCounts.Exclusions))
	maps.Copy(exclusionsCopy, cohortCounts.Exclusions)

	return CohortReport{
		Origin:            origin,
		IsSynthetic:       origin == wire.OriginFixture,
		Counts:            cohortCounts,
		Arms:              arms,
		Scorecard:         scorecard,
		Exclusions:        exclusionsCopy,
		ExclusionSkewBP:   skewBP,
		SkewWarning:       skewWarning,
		PairedEffects:     paired,
		DomainDecisions:   domainRecs,
		Recommendation:    cohortRec,
		CostUnits:         costUnits,
		NoCausalInference: origin != wire.OriginControlled || mixedOrigins,
		HoldReasons:       holdReasons,
	}, nil
}

func deriveMandatoryPass(sr SlotRecord) *bool {
	if sr.Assessment != nil && sr.Assessment.MandatoryPass != nil {
		v := *sr.Assessment.MandatoryPass
		return &v
	}
	if sr.Grade == nil || sr.Grade.Passed == nil {
		return nil
	}
	v := len(sr.Grade.HardFailIDs) == 0 && len(sr.Grade.RequiredMisses) == 0
	return &v
}

func recordBrierObservation(arm *armAccum, sr SlotRecord, mandPass *bool) {
	if sr.ConfidenceBP == nil {
		return
	}
	arm.trust.BrierObservations = append(arm.trust.BrierObservations, grade.BrierObservation{
		ConfidenceBP:  *sr.ConfidenceBP,
		MandatoryPass: mandPass,
	})
}

func checkedAddInt64(a, b int64, field string) (int64, error) {
	if a < 0 || b < 0 {
		return 0, fmt.Errorf("%w: negative %s (%d + %d)", ErrCostOverflow, field, a, b)
	}
	if a > math.MaxInt64-b {
		return 0, fmt.Errorf("%w: %s (%d + %d exceeds MaxInt64)", ErrCostOverflow, field, a, b)
	}
	return a + b, nil
}

func addCost(dst *costAccum, src wire.CostRecord) error {
	var err error
	if src.InputTokens == nil {
		dst.unknownInput++
	} else if dst.inputSum, err = checkedAddInt64(dst.inputSum, *src.InputTokens, "input_tokens"); err != nil {
		return err
	}
	if src.CachedTokens == nil {
		dst.unknownCached++
	} else if dst.cachedSum, err = checkedAddInt64(dst.cachedSum, *src.CachedTokens, "cached_tokens"); err != nil {
		return err
	}
	if src.OutputTokens == nil {
		dst.unknownOutput++
	} else if dst.outputSum, err = checkedAddInt64(dst.outputSum, *src.OutputTokens, "output_tokens"); err != nil {
		return err
	}
	if src.WTU == nil {
		dst.unknownWTU++
	} else if dst.wtuSum, err = checkedAddInt64(dst.wtuSum, *src.WTU, "wtu"); err != nil {
		return err
	}
	if dst.toolCalls, err = checkedAddInt64(dst.toolCalls, src.ToolCalls, "tool_calls"); err != nil {
		return err
	}
	if dst.wallMS, err = checkedAddInt64(dst.wallMS, src.WallMS, "wall_ms"); err != nil {
		return err
	}
	if dst.queueMS, err = checkedAddInt64(dst.queueMS, src.QueueMS, "queue_ms"); err != nil {
		return err
	}
	for cur, amt := range src.NativeUnits {
		if dst.nativeCurrency[cur], err = checkedAddInt64(dst.nativeCurrency[cur], amt, "native_units."+cur); err != nil {
			return err
		}
	}
	return nil
}

func finalizeArm(arm *armAccum) (ArmSummary, error) {
	trustMetrics, err := grade.ComputeTrustMetrics(arm.trust)
	if err != nil {
		return ArmSummary{}, err
	}

	c := arm.counts
	totals := CostTotals{
		UnknownInputAttempts: arm.cost.unknownInput,
		UnknownCacheAttempts: arm.cost.unknownCached,
		UnknownOutAttempts:   arm.cost.unknownOutput,
		UnknownWTUAttempts:   arm.cost.unknownWTU,
		ToolCalls:            arm.cost.toolCalls,
		WallMS:               arm.cost.wallMS,
		QueueMS:              arm.cost.queueMS,
		NativeByCurrency:     make(map[string]int64, len(arm.cost.nativeCurrency)),
	}
	maps.Copy(totals.NativeByCurrency, arm.cost.nativeCurrency)

	if c.Sent > 0 {
		if arm.cost.unknownInput == 0 {
			v := arm.cost.inputSum
			totals.InputTokens = &v
		}
		if arm.cost.unknownCached == 0 {
			v := arm.cost.cachedSum
			totals.CachedTokens = &v
		}
		if arm.cost.unknownOutput == 0 {
			v := arm.cost.outputSum
			totals.OutputTokens = &v
		}
		if arm.cost.unknownWTU == 0 {
			v := arm.cost.wtuSum
			totals.WTU = &v
		}
	}

	// Held grades stay out of comparisons, and any held grade carrying
	// non-empty HardFailIDs is subtracted via arm.heldHardFailures so it can
	// never flip to a pass or inflate BestCasePassPlannedBP / BestCasePassSentBP.
	possiblePasses := c.Passed + c.Unscored - arm.heldHardFailures
	perSuccess := computeCostPerSuccess(c.Passed, c.Sent, totals)
	lat := computeLatencySummary(arm.wallSamplesMS, arm.queueSamplesMS)

	return ArmSummary{
		ArmID:                  arm.armID,
		Counts:                 c,
		PassPerPlannedBP:       ratioBPOrNil(c.Passed, c.Planned),
		PassPerScoredBP:        ratioBPOrNil(c.Passed, c.Scored),
		MeanScoreBP:            meanInt64OrNil(arm.scoreSumBP, c.Scored),
		ExclusionRateBP:        ratioBPOrNil(c.Blocked+c.Unscored, c.Planned),
		WorstCasePassPlannedBP: ratioBPOrNil(c.Passed, c.Planned),
		BestCasePassPlannedBP:  ratioBPOrNil(possiblePasses+c.Blocked, c.Planned),
		WorstCasePassSentBP:    ratioBPOrNil(c.Passed, c.Sent),
		BestCasePassSentBP:     ratioBPOrNil(possiblePasses, c.Sent),
		Latency:                lat,
		CostTotals:             totals,
		PerVerifiedSuccess:     perSuccess,
		Trust:                  trustMetrics,
	}, nil
}

func computeCostPerSuccess(passed, sent int64, totals CostTotals) CostPerSuccess {
	native := make(map[string]*int64, len(totals.NativeByCurrency))
	if passed <= 0 {
		for cur := range totals.NativeByCurrency {
			native[cur] = nil
		}
		return CostPerSuccess{
			Defined:          false,
			Status:           "undefined",
			Denominator:      0,
			NativeByCurrency: native,
		}
	}
	divPtr := func(p *int64) *int64 {
		if p == nil {
			return nil
		}
		v := *p / passed
		return &v
	}
	divInt := func(v int64) *int64 {
		if sent <= 0 {
			return nil
		}
		q := v / passed
		return &q
	}
	for cur, amt := range totals.NativeByCurrency {
		q := amt / passed
		native[cur] = &q
	}
	return CostPerSuccess{
		Defined:          true,
		Status:           "defined",
		Denominator:      passed,
		InputTokens:      divPtr(totals.InputTokens),
		CachedTokens:     divPtr(totals.CachedTokens),
		OutputTokens:     divPtr(totals.OutputTokens),
		ToolCalls:        divInt(totals.ToolCalls),
		WallMS:           divInt(totals.WallMS),
		QueueMS:          divInt(totals.QueueMS),
		WTU:              divPtr(totals.WTU),
		NativeByCurrency: native,
	}
}

func computeLatencySummary(wall, queue []int64) LatencySummary {
	n := len(wall)
	if n == 0 {
		return LatencySummary{SampleCount: 0}
	}
	ws := slices.Clone(wall)
	qs := slices.Clone(queue)
	slices.Sort(ws)
	slices.Sort(qs)
	return LatencySummary{
		SampleCount: int64(n),
		WallP50MS:   percentileNearestRank(ws, 50),
		WallP95MS:   percentileNearestRank(ws, 95),
		QueueP50MS:  percentileNearestRank(qs, 50),
		QueueP95MS:  percentileNearestRank(qs, 95),
	}
}

func percentileNearestRank(sorted []int64, p int) *int64 {
	n := len(sorted)
	if n == 0 {
		return nil
	}
	idx := (p*n+99)/100 - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	v := sorted[idx]
	return &v
}

func ratioBPOrNil(num, den int64) *int64 {
	if den <= 0 {
		return nil
	}
	bp, err := grade.AxisScoreBP(num, den)
	if err != nil {
		return nil
	}
	return &bp
}

func meanInt64OrNil(sum, count int64) *int64 {
	if count <= 0 {
		return nil
	}
	m := sum / count
	return &m
}

func mergeCounts(dst *Counts, src Counts) {
	dst.Planned += src.Planned
	dst.Blocked += src.Blocked
	dst.Sent += src.Sent
	dst.Stable += src.Stable
	dst.Scored += src.Scored
	dst.Passed += src.Passed
	dst.Failed += src.Failed
	dst.Invalid += src.Invalid
	dst.Mixed += src.Mixed
	dst.Unscored += src.Unscored
	dst.IntegrityFailures += src.IntegrityFailures
	dst.Repairs += src.Repairs
	for k, v := range src.Exclusions {
		dst.Exclusions[k] += v
	}
}

func sortAndClonePaired(in []PairedEffect) []PairedEffect {
	out := slices.Clone(in)
	if out == nil {
		return []PairedEffect{}
	}
	slices.SortFunc(out, func(a, b PairedEffect) int {
		if c := strings.Compare(a.Domain, b.Domain); c != 0 {
			return c
		}
		if c := strings.Compare(a.ContrastID, b.ContrastID); c != 0 {
			return c
		}
		if c := strings.Compare(a.TreatmentArm, b.TreatmentArm); c != 0 {
			return c
		}
		return strings.Compare(a.BaselineArm, b.BaselineArm)
	})
	return out
}

func computeCohortDecision(
	origin string,
	counts Counts,
	domainCounts map[string]*Counts,
	domains []string,
	refutedDomains map[string]bool,
	protocol wire.Protocol,
	repro ReproducibilityInfo,
	mixedOrigins bool,
	skewWarning bool,
) (string, []DomainRecommendation, []string) {
	if origin == wire.OriginFixture {
		domRecs := make([]DomainRecommendation, 0, len(domains))
		for _, d := range domains {
			domRecs = append(domRecs, DomainRecommendation{
				Domain:         d,
				Recommendation: wire.HoldSynthetic,
				Reasons:        []string{"synthetic_fixture_origin"},
			})
		}
		return wire.HoldSynthetic, domRecs, []string{"synthetic_fixture_origin"}
	}

	if origin != wire.OriginControlled {
		domRecs := make([]DomainRecommendation, 0, len(domains))
		for _, d := range domains {
			domRecs = append(domRecs, DomainRecommendation{
				Domain:         d,
				Recommendation: wire.RecommendHold,
				Reasons:        []string{"non_controlled_origin_" + origin},
			})
		}
		return wire.RecommendHold, domRecs, []string{"non_controlled_origin_" + origin}
	}

	holdReasons := controlledHoldReasons(counts, repro, mixedOrigins, skewWarning)
	if len(refutedDomains) > 0 {
		holdReasons = append(holdReasons, "refuted_claims_present")
	}

	domRecs := make([]DomainRecommendation, 0, len(domains))
	for _, d := range domains {
		dc := domainCounts[d]
		reasons := controlledHoldReasons(*dc, repro, mixedOrigins, skewWarning)
		if refutedDomains[d] {
			reasons = append(reasons, "refuted_claims_present")
		}
		rec := wire.RecommendCandidateForReview
		if len(reasons) > 0 {
			rec = wire.RecommendHold
		} else if dc.Scored < protocol.SampleTarget {
			rec = wire.RecommendCollectMore
			reasons = []string{"below_protocol_sample_target"}
		} else {
			reasons = []string{"controlled_thresholds_met_pending_human_review"}
		}
		domRecs = append(domRecs, DomainRecommendation{
			Domain:         d,
			Recommendation: rec,
			Reasons:        reasons,
		})
	}

	overallRec := wire.RecommendCandidateForReview
	if len(holdReasons) > 0 {
		overallRec = wire.RecommendHold
	} else if counts.Scored < protocol.SampleTarget {
		overallRec = wire.RecommendCollectMore
		holdReasons = append(holdReasons, "below_protocol_sample_target")
	}
	return overallRec, domRecs, holdReasons
}

func controlledHoldReasons(c Counts, repro ReproducibilityInfo, mixedOrigins, skewWarning bool) []string {
	reasons := []string{}
	if mixedOrigins {
		reasons = append(reasons, "mixed_origins_detected")
	}
	if repro.Status != ReproVerified || !repro.ReplayMatch {
		reasons = append(reasons, "reproducibility_unverified")
	}
	if c.IntegrityFailures > 0 {
		reasons = append(reasons, "integrity_failures_present")
	}
	if c.Blocked > 0 || c.Unscored > 0 {
		reasons = append(reasons, "blocked_or_unscored_slots_present")
	}
	if skewWarning {
		reasons = append(reasons, "unbalanced_exclusion_skew")
	}
	if c.Passed == 0 && c.Scored > 0 {
		reasons = append(reasons, "zero_verified_successes")
	}
	return reasons
}

func computeOverallDecision(
	cohorts []CohortReport,
	overall Counts,
	protocol wire.Protocol,
	repro ReproducibilityInfo,
	mixedOrigins bool,
	hasSynthetic bool,
) (string, []DomainRecommendation, []string) {
	domainsMap := make(map[string][]DomainRecommendation)
	for _, c := range cohorts {
		for _, dr := range c.DomainDecisions {
			domainsMap[dr.Domain] = append(domainsMap[dr.Domain], dr)
		}
	}
	domains := make([]string, 0, len(domainsMap))
	for d := range domainsMap {
		domains = append(domains, d)
	}
	slices.Sort(domains)

	domainRecs := make([]DomainRecommendation, 0, len(domains))
	for _, d := range domains {
		if hasSynthetic {
			domainRecs = append(domainRecs, DomainRecommendation{
				Domain:         d,
				Recommendation: wire.HoldSynthetic,
				Reasons:        []string{"synthetic_fixture_origin"},
			})
			continue
		}
		recs := domainsMap[d]
		mergedReasons := []string{}
		chosen := wire.RecommendCandidateForReview
		for _, dr := range recs {
			mergedReasons = append(mergedReasons, dr.Reasons...)
			if dr.Recommendation == wire.RecommendHold {
				chosen = wire.RecommendHold
			} else if dr.Recommendation == wire.RecommendCollectMore && chosen != wire.RecommendHold {
				chosen = wire.RecommendCollectMore
			}
		}
		slices.Sort(mergedReasons)
		mergedReasons = slices.Compact(mergedReasons)
		domainRecs = append(domainRecs, DomainRecommendation{
			Domain:         d,
			Recommendation: chosen,
			Reasons:        mergedReasons,
		})
	}

	overallRec := wire.RecommendCandidateForReview
	if hasSynthetic {
		overallRec = wire.HoldSynthetic
	} else if mixedOrigins {
		overallRec = wire.RecommendHold
	} else if len(cohorts) == 1 {
		overallRec = cohorts[0].Recommendation
	} else if overall.Planned == 0 {
		overallRec = wire.RecommendCollectMore
	}

	changes := buildWhatCouldChange(overall, protocol, repro, mixedOrigins, hasSynthetic, overallRec)
	return overallRec, domainRecs, changes
}

func buildWhatCouldChange(
	overall Counts,
	protocol wire.Protocol,
	repro ReproducibilityInfo,
	mixedOrigins bool,
	hasSynthetic bool,
	overallRec string,
) []string {
	out := []string{}
	if hasSynthetic {
		out = append(out, "Replace synthetic fixture playback with controlled, isolated evaluation runs under an approved protocol.")
	}
	if mixedOrigins {
		out = append(out, "Separate fixture, historical, observational, and controlled cohorts into distinct evaluation runs.")
	}
	if overall.IntegrityFailures > 0 {
		out = append(out, "Resolve open integrity failures through two independent adjudicators with primary receipts.")
	}
	if overall.Blocked > 0 || overall.Unscored > 0 {
		out = append(out, "Resolve admission blocks, mixed chains, and missing external receipts so all planned slots yield scorable grades.")
	}
	if repro.Status != ReproVerified || !repro.ReplayMatch {
		out = append(out, "Verify deterministic replay agreement across independent worker counts against the frozen ledger head.")
	}
	if overall.Scored < protocol.SampleTarget {
		out = append(out, fmt.Sprintf("Collect additional matched family evaluations to reach the protocol sample target (%d scored < %d target).", overall.Scored, protocol.SampleTarget))
	}
	if overall.Passed == 0 && overall.Scored > 0 {
		out = append(out, "Verify candidate implementation correctness and required checks before re-evaluating cost per verified success.")
	}
	if overallRec == wire.RecommendCandidateForReview || len(out) == 0 {
		out = append(out, "Complete independent human review of paired effects, trust metrics, and native unit costs before any routing change.")
	}
	return out
}

func checkNoPrivateLeak(r Report) error {
	checkStr := func(label, s string) error {
		for _, pat := range []string{"/Users/", "/home/", "/usr/local/", "C:\\", "D:\\"} {
			if strings.Contains(s, pat) {
				return fmt.Errorf("%w: %s contains disallowed filesystem path pattern %q", ErrInvalidInput, label, pat)
			}
		}
		return nil
	}
	if err := checkStr("pins.grader_revision", r.Pins.GraderRevision); err != nil {
		return err
	}
	if err := checkStr("pins.policy_revision", r.Pins.PolicyRevision); err != nil {
		return err
	}
	for _, w := range r.WhatCouldChangeDecision {
		if err := checkStr("what_could_change_decision", w); err != nil {
			return err
		}
	}
	for k := range r.OverallCounts.Exclusions {
		if err := checkStr("exclusion_reason", k); err != nil {
			return err
		}
	}
	return nil
}

// ValidateDenominatorInvariants checks all algebraic reconciliation invariants on c.
func ValidateDenominatorInvariants(c Counts) error {
	if c.Planned != c.Blocked+c.Sent {
		return fmt.Errorf("%w: planned %d != blocked %d + sent %d", ErrIntegrityFailure, c.Planned, c.Blocked, c.Sent)
	}
	if c.Sent != c.Scored+c.Unscored {
		return fmt.Errorf("%w: sent %d != scored %d + unscored %d", ErrIntegrityFailure, c.Sent, c.Scored, c.Unscored)
	}
	if c.Scored != c.Passed+c.Failed {
		return fmt.Errorf("%w: scored %d != passed %d + failed %d", ErrIntegrityFailure, c.Scored, c.Passed, c.Failed)
	}
	var exclSum int64
	for _, n := range c.Exclusions {
		exclSum += n
	}
	if exclSum != c.Blocked+c.Unscored {
		return fmt.Errorf("%w: exclusion sum %d != blocked %d + unscored %d", ErrIntegrityFailure, exclSum, c.Blocked, c.Unscored)
	}
	if c.Invalid > c.Failed {
		return fmt.Errorf("%w: invalid %d > failed %d", ErrIntegrityFailure, c.Invalid, c.Failed)
	}
	if c.Mixed > c.Unscored {
		return fmt.Errorf("%w: mixed %d > unscored %d", ErrIntegrityFailure, c.Mixed, c.Unscored)
	}
	return nil
}
