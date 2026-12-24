package faults

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/eval/faults/internal/faultsw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/sealed"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

const (
	// DefaultCorruptionRate is the default per-source per-observation error
	// probability (20%) for NoiseIndependent and NoiseShared.
	DefaultCorruptionRate = 0.20

	// KindObservationNoise is the SealedFaultSchedule FaultEvent kind for noise injection.
	KindObservationNoise = "observation_noise"

	sharedCommonCauseSourceID = "__shared_source__"
	sharedCauseKind           = "shared_observation_corruption"
)

var (
	// ErrInvalidConfig indicates an invalid fault injector configuration.
	ErrInvalidConfig = errors.New("faults: invalid config")

	// ErrInvalidInput indicates malformed or conflicting input observations.
	ErrInvalidInput = errors.New("faults: invalid observation input")

	// ErrScheduleMismatch indicates a failed schedule commitment verification.
	ErrScheduleMismatch = errors.New("faults: schedule commitment mismatch")
)

// Config configures one deterministic fault and noise injection pass.
type Config struct {
	ScheduleID      string
	WorldID         string
	ContractVersion string
	Salt            string
	Seed            uint64
	Regime          spec.NoiseRegime
	CorruptionRate  float64
	OfflineSlots    []spec.SlotID
	OutageStartTurn int
	OutageEndTurn   int
	TargetFields    []spec.EstimateField
}

// ConfigFromRunPlan builds a fault Config pinned to plan's world, contract
// version, and observation seed.
func ConfigFromRunPlan(plan spec.RunPlan, regime spec.NoiseRegime, offlineSlots []spec.SlotID) Config {
	return Config{
		WorldID:         plan.WorldID,
		ContractVersion: plan.ContractVersion,
		Seed:            plan.Seeds.ObservationSeed,
		Regime:          regime,
		CorruptionRate:  DefaultCorruptionRate,
		OfflineSlots:    slices.Clone(offlineSlots),
		OutageStartTurn: DefaultOutageStartTurn,
		OutageEndTurn:   DefaultOutageEndTurn,
	}
}

type normalizedConfig struct {
	scheduleID          string
	worldID             string
	contractVersion     string
	salt                string
	seed                uint64
	regime              spec.NoiseRegime
	rate                float64
	offlineSlots        []spec.SlotID
	outageMask          uint8
	startTurn           int
	endTurn             int
	targetFields        []spec.EstimateField
	scheduleRegimeLabel string
}

func boundedIDArg(s string, maxBytes int, label string) (string, bool, error) {
	if !utf8.ValidString(s) {
		return "", false, fmt.Errorf("%w: %s invalid utf-8", ErrInvalidConfig, label)
	}
	if len(s) > maxBytes {
		return "", true, nil
	}
	return s, false, nil
}

func toFieldStrings(fields []spec.EstimateField) ([]string, bool, error) {
	if len(fields) > 64 {
		return nil, true, nil
	}
	out := make([]string, len(fields))
	for i, f := range fields {
		s := string(f)
		if !utf8.ValidString(s) {
			return nil, false, fmt.Errorf("%w: invalid utf-8 target field", ErrInvalidConfig)
		}
		if len(s) > 64 {
			return nil, false, fmt.Errorf("%w: invalid target field %q", ErrInvalidConfig, f)
		}
		out[i] = s
	}
	return out, false, nil
}

func normalizeConfig(cfg Config) (normalizedConfig, error) {
	schedID, schedTooLong, err := boundedIDArg(cfg.ScheduleID, 512, "schedule_id")
	if err != nil {
		return normalizedConfig{}, err
	}
	worldID, widTooLong, err := boundedIDArg(cfg.WorldID, 512, "world_id")
	if err != nil {
		return normalizedConfig{}, err
	}
	contractVer, cvTooLong, err := boundedIDArg(cfg.ContractVersion, 512, "contract_version")
	if err != nil {
		return normalizedConfig{}, err
	}
	if !utf8.ValidString(string(cfg.Regime)) || len(cfg.Regime) > 64 {
		return normalizedConfig{}, fmt.Errorf("%w: invalid noise regime %q", ErrInvalidConfig, cfg.Regime)
	}
	slots, slotsTooMany, err := toSlotStrings(cfg.OfflineSlots)
	if err != nil {
		return normalizedConfig{}, err
	}
	fields, fieldsTooMany, err := toFieldStrings(cfg.TargetFields)
	if err != nil {
		return normalizedConfig{}, err
	}

	raw := faultsw5.RawConfigInput{
		ScheduleId:             schedID,
		ScheduleIdTooLong:      schedTooLong,
		WorldId:                worldID,
		WorldIdTooLong:         widTooLong,
		ContractVersion:        contractVer,
		ContractVersionTooLong: cvTooLong,
		DefaultContractVersion: spec.ContractVersion,
		Regime:                 string(cfg.Regime),
		CorruptionRate:         cfg.CorruptionRate,
		OfflineSlots:           slots,
		OfflineSlotsTooMany:    slotsTooMany,
		OutageStartTurn:        int64(cfg.OutageStartTurn),
		OutageEndTurn:          int64(cfg.OutageEndTurn),
		MaxObservations:        int64(spec.DefaultBudgets().MaxObservations),
		TargetFields:           fields,
		TargetFieldsTooMany:    fieldsTooMany,
	}
	res, err := faultsw5.TryNormalizeConfig(raw)
	if err != nil {
		return normalizedConfig{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !res.Ok {
		return normalizedConfig{}, mapFaultError(res.Err)
	}

	v := res.Val
	offline := make([]spec.SlotID, len(v.OfflineSlots))
	for i, s := range v.OfflineSlots {
		offline[i] = spec.SlotID(s)
	}
	targetFields := make([]spec.EstimateField, len(v.TargetFields))
	for i, f := range v.TargetFields {
		targetFields[i] = spec.EstimateField(f)
	}
	return normalizedConfig{
		scheduleID:          v.ScheduleId,
		worldID:             v.WorldId,
		contractVersion:     v.ContractVersion,
		salt:                cfg.Salt,
		seed:                cfg.Seed,
		regime:              spec.NoiseRegime(v.Regime),
		rate:                v.Rate,
		offlineSlots:        offline,
		outageMask:          v.OutageMask,
		startTurn:           int(v.StartTurn),
		endTurn:             int(v.EndTurn),
		targetFields:        targetFields,
		scheduleRegimeLabel: v.ScheduleRegimeLabel,
	}, nil
}

// ObservationInput pairs a host observation with its logical slot, optional
// source identifier, and optional clean typed scene attributes. Inputs are never mutated.
type ObservationInput struct {
	Observation spec.Observation
	Slot        spec.SlotID
	SourceID    string
	Fields      map[spec.EstimateField]string
}

// DamagedObservation holds a post-fault observation and its damaged typed
// attributes without sharing mutable backing slices or maps with the input.
type DamagedObservation struct {
	Observation spec.Observation
	Slot        spec.SlotID
	SourceID    string
	Fields      map[spec.EstimateField]string
	Corrupted   bool
	Offline     bool
}

// InjectionResult contains the sealed fault schedule, its cryptographic
// commitment digest, evaluator-only FaultTruth, and damaged observations.
type InjectionResult struct {
	Schedule       sealed.SealedFaultSchedule
	ScheduleDigest string
	Truth          spec.FaultTruth
	Observations   []DamagedObservation
}

// WorkerObservations returns independent deep-copied spec.Observation records
// stripped of all evaluator-only fault flags, schedules, and truth records.
func (r InjectionResult) WorkerObservations() []spec.Observation {
	out := make([]spec.Observation, len(r.Observations))
	for i, item := range r.Observations {
		out[i] = cloneObservation(item.Observation)
	}
	return out
}

// VerifyScheduleCommitment checks whether expectedDigest matches sched in
// constant time and returns ErrScheduleMismatch when verification fails.
func VerifyScheduleCommitment(sched sealed.SealedFaultSchedule, expectedDigest string) error {
	if !sched.VerifySchedule(expectedDigest) {
		return ErrScheduleMismatch
	}
	return nil
}

// InjectObservations is a convenience wrapper over Inject for plain
// []spec.Observation streams using an optional ID/SourceRoot -> SlotID lookup.
func InjectObservations(cfg Config, observations []spec.Observation, slotByKey map[string]spec.SlotID) (InjectionResult, error) {
	inputs := make([]ObservationInput, len(observations))
	for i, obs := range observations {
		var slot spec.SlotID
		if slotByKey != nil {
			if s, ok := slotByKey[obs.ID]; ok {
				slot = s
			} else if s, ok := slotByKey[obs.SourceRoot]; ok {
				slot = s
			}
		}
		inputs[i] = ObservationInput{
			Observation: obs,
			Slot:        slot,
			SourceID:    obs.SourceRoot,
		}
	}
	return Inject(cfg, inputs)
}

type workRecord struct {
	inputIdx        int
	obs             spec.Observation
	slot            spec.SlotID
	explicitSource  string
	effectiveSource string
	parentInTurnID  string
	fields          map[spec.EstimateField]string
	corrupted       bool
	offline         bool
	corruptedFields []spec.EstimateField
}

// Inject applies deterministic, order-invariant slot outages and observation
// noise to records without mutating inputs, producing sealed.SealedFaultSchedule,
// spec.FaultTruth, and damaged observation streams.
func Inject(cfg Config, records []ObservationInput) (InjectionResult, error) {
	nc, err := normalizeConfig(cfg)
	if err != nil {
		return InjectionResult{}, err
	}
	if len(records) == 0 {
		return InjectionResult{}, fmt.Errorf("%w: observations cannot be empty", ErrInvalidInput)
	}
	if len(records) > 256 {
		return InjectionResult{}, fmt.Errorf("%w: observation count %d exceeds limit 256", ErrInvalidInput, len(records))
	}

	work, metas, err := prepareWorkRecordsAndMeta(records)
	if err != nil {
		return InjectionResult{}, err
	}

	targetStrs := make([]string, len(nc.targetFields))
	for i, f := range nc.targetFields {
		targetStrs[i] = string(f)
	}
	planRes, err := faultsw5.TryPlanObservations(
		metas, false, string(nc.regime), nc.outageMask,
		int64(nc.startTurn), int64(nc.endTurn), targetStrs,
	)
	if err != nil {
		return InjectionResult{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !planRes.Ok {
		return InjectionResult{}, mapFaultError(planRes.Err)
	}
	plan := planRes.Val

	// Apply planned lineage metadata and Step 1: 6-slot offline outage schedule.
	for _, pl := range plan.SortedPlans {
		w := &work[pl.OrigIdx]
		w.effectiveSource = pl.EffectiveSource
		w.parentInTurnID = pl.ParentInTurnId
		if pl.Offline {
			applyOutage(w)
		}
	}

	outageEvents, err := BuildOutageEvents(nc.worldID, nc.seed, nc.offlineSlots, nc.startTurn, nc.endTurn)
	if err != nil {
		return InjectionResult{}, err
	}

	// Step 2: Apply order-invariant noise injection according to Regime.
	var noiseEvents []sealed.FaultEvent
	hiddenCauses := make([]spec.HiddenCause, 0)

	switch nc.regime {
	case spec.NoiseClean:
		// Zero noise events and zero hidden causes.
	case spec.NoiseIndependent:
		noiseEvents, err = applyIndependentNoise(nc, work, plan.SortedPlans)
		if err != nil {
			return InjectionResult{}, err
		}
	case spec.NoiseShared:
		noiseEvents, hiddenCauses, err = applySharedNoise(nc, work, plan.SortedPlans, plan.SharedTurns)
		if err != nil {
			return InjectionResult{}, err
		}
	}

	// Step 3: Assemble canonical FaultTruth, SealedFaultSchedule, and outputs.
	corruptedObs := make([]spec.CorruptedObservation, 0)
	for _, pl := range plan.SortedPlans {
		w := work[pl.OrigIdx]
		if !w.corrupted {
			continue
		}
		corruptedObs = append(corruptedObs, spec.CorruptedObservation{
			ObservationID: w.obs.ID,
			Fields:        slices.Clone(w.corruptedFields),
		})
	}
	slices.SortFunc(corruptedObs, func(a, b spec.CorruptedObservation) int {
		return strings.Compare(a.ObservationID, b.ObservationID)
	})

	events := make([]sealed.FaultEvent, 0, len(outageEvents)+len(noiseEvents))
	events = append(events, outageEvents...)
	events = append(events, noiseEvents...)

	schedule := sealed.SealedFaultSchedule{
		ScheduleID:      nc.scheduleID,
		WorldID:         nc.worldID,
		ContractVersion: nc.contractVersion,
		Regime:          nc.scheduleRegimeLabel,
		Salt:            nc.salt,
		Events:          events,
	}
	if err := (sealed.SealedBundle{
		WorldID:       nc.worldID,
		FaultSchedule: schedule,
	}).Validate(); err != nil {
		return InjectionResult{}, fmt.Errorf("%w: internal schedule invalid: %v", ErrInvalidConfig, err)
	}

	slices.SortFunc(hiddenCauses, func(a, b spec.HiddenCause) int {
		return strings.Compare(a.CauseID, b.CauseID)
	})

	truth := spec.FaultTruth{
		NoiseRegime:           nc.regime,
		OfflineSlots:          nc.offlineSlots,
		CorruptedObservations: corruptedObs,
		HiddenCauses:          hiddenCauses,
	}

	damaged := make([]DamagedObservation, len(work))
	for i := range work {
		w := work[i]
		if err := w.obs.Validate(); err != nil {
			return InjectionResult{}, fmt.Errorf("%w: damaged observation %q invalid: %v", ErrInvalidInput, w.obs.ID, err)
		}
		var outFields map[spec.EstimateField]string
		if w.fields != nil {
			outFields = maps.Clone(w.fields)
		}
		damaged[w.inputIdx] = DamagedObservation{
			Observation: w.obs,
			Slot:        w.slot,
			SourceID:    w.explicitSource,
			Fields:      outFields,
			Corrupted:   w.corrupted,
			Offline:     w.offline,
		}
	}

	return InjectionResult{
		Schedule:       schedule,
		ScheduleDigest: schedule.ScheduleDigest(),
		Truth:          truth,
		Observations:   damaged,
	}, nil
}

func prepareWorkRecordsAndMeta(records []ObservationInput) ([]workRecord, []faultsw5.ObsMeta, error) {
	work := make([]workRecord, len(records))
	metas := make([]faultsw5.ObsMeta, len(records))

	for i, rec := range records {
		if err := rec.Observation.Validate(); err != nil {
			return nil, nil, fmt.Errorf("%w: observation[%d]: %v", ErrInvalidInput, i, err)
		}
		if rec.Slot != "" && !rec.Slot.Valid() {
			return nil, nil, fmt.Errorf("%w: observation %q has invalid slot %q", ErrInvalidInput, rec.Observation.ID, rec.Slot)
		}
		if rec.SourceID != "" && !spec.IsValidID(rec.SourceID) {
			return nil, nil, fmt.Errorf("%w: observation %q has invalid source_id %q", ErrInvalidInput, rec.Observation.ID, rec.SourceID)
		}
		if len(rec.Observation.ID) > 256 || len(rec.Observation.SourceRoot) > 256 || len(rec.SourceID) > 256 {
			return nil, nil, fmt.Errorf("%w: observation[%d] identifier length exceeds 256", ErrInvalidInput, i)
		}
		if len(rec.Observation.ParentIDs) > 32 {
			return nil, nil, fmt.Errorf("%w: observation %q parent count exceeds 32", ErrInvalidInput, rec.Observation.ID)
		}
		for _, pid := range rec.Observation.ParentIDs {
			if !utf8.ValidString(pid) || len(pid) > 256 {
				return nil, nil, fmt.Errorf("%w: observation %q has invalid parent id", ErrInvalidInput, rec.Observation.ID)
			}
		}

		presentFields := make([]string, 0, len(rec.Fields))
		for field, val := range rec.Fields {
			if err := spec.ValidateSceneField(field, val); err != nil {
				return nil, nil, fmt.Errorf("%w: observation %q field %q: %v", ErrInvalidInput, rec.Observation.ID, field, err)
			}
			if val != "" && val != spec.Unknown {
				presentFields = append(presentFields, string(field))
			}
		}
		if len(presentFields) > 8 {
			return nil, nil, fmt.Errorf("%w: observation %q field count exceeds 8", ErrInvalidInput, rec.Observation.ID)
		}

		var clonedFields map[spec.EstimateField]string
		if rec.Fields != nil {
			clonedFields = maps.Clone(rec.Fields)
		}
		explicitSrc := rec.SourceID
		if explicitSrc == "" {
			explicitSrc = rec.Observation.SourceRoot
		}
		work[i] = workRecord{
			inputIdx:       i,
			obs:            cloneObservation(rec.Observation),
			slot:           rec.Slot,
			explicitSource: explicitSrc,
			fields:         clonedFields,
		}
		metas[i] = faultsw5.ObsMeta{
			OrigIdx:           int64(i),
			Id:                rec.Observation.ID,
			Turn:              int64(rec.Observation.Turn),
			Slot:              string(rec.Slot),
			SourceRoot:        rec.Observation.SourceRoot,
			ExplicitSource:    explicitSrc,
			HasExplicitSource: rec.SourceID != "",
			Status:            string(rec.Observation.Status),
			ParentIds:         nonNilStrings(rec.Observation.ParentIDs),
			PresentFields:     presentFields,
		}
	}

	return work, metas, nil
}

func applyOutage(w *workRecord) {
	w.offline = true
	w.obs.Status = spec.ObsMissing
	w.obs.FrameHashes = []string{}
	w.obs.PayloadDigest = ""
	if w.fields != nil {
		for k := range w.fields {
			w.fields[k] = spec.Unknown
		}
	}
}

func applyIndependentNoise(nc normalizedConfig, work []workRecord, sortedPlans []faultsw5.ObsPlan) ([]sealed.FaultEvent, error) {
	decisions := make([]faultsw5.IndDecisionInput, 0)

	// Pass A: Draw independently for Fari-identified root observations using ChaCha8.
	for _, pl := range sortedPlans {
		if !pl.IsIndRoot {
			continue
		}
		w := &work[pl.OrigIdx]
		trigKey := DrawKey{
			Seed:     nc.seed,
			WorldID:  nc.worldID,
			SourceID: pl.EffectiveSource,
			SlotID:   w.slot,
			Turn:     int(pl.Turn),
			Purpose:  "noise_independent_trigger",
		}
		if NewRNG(trigKey.Seed, trigKey.WorldID, trigKey.SourceID, trigKey.SlotID, trigKey.Turn, trigKey.Purpose).Float64() >= nc.rate {
			continue
		}

		fieldRNG := NewRNG(nc.seed, nc.worldID, pl.EffectiveSource, w.slot, int(pl.Turn), "noise_independent_field")
		field := spec.EstimateField(pl.EligibleFields[fieldRNG.IntN(len(pl.EligibleFields))])

		var excluded map[string]struct{}
		if cleanVal, ok := w.fields[field]; ok && cleanVal != "" && cleanVal != spec.Unknown {
			excluded = map[string]struct{}{cleanVal: {}}
		}
		candidates := vocabCandidates(field, excluded)
		valRNG := NewRNG(nc.seed, nc.worldID, pl.EffectiveSource, w.slot, int(pl.Turn), "noise_independent_target:"+string(field))
		wrongVal := candidates[valRNG.IntN(len(candidates))]

		decisions = append(decisions, faultsw5.IndDecisionInput{
			ObsId:     pl.Id,
			Corrupted: true,
			Field:     string(field),
			WrongVal:  wrongVal,
		})
	}

	// Pass B: Propagate root corruptions to same-turn descendants via Fari 5.
	propRes, err := faultsw5.TryPropagateIndependentNoise(sortedPlans, decisions)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !propRes.Ok {
		return nil, mapFaultError(propRes.Err)
	}

	events := make([]sealed.FaultEvent, 0, len(propRes.Val))
	for _, act := range propRes.Val {
		w := &work[act.OrigIdx]
		field := spec.EstimateField(act.Field)
		applyFieldCorruption(w, field, act.WrongVal)

		fp := seedFingerprint(DrawKey{
			Seed:     nc.seed,
			WorldID:  nc.worldID,
			SourceID: act.EffectiveSource,
			SlotID:   w.slot,
			Turn:     int(act.Turn),
			Purpose:  "noise_independent_trigger",
		})
		params := map[string]string{
			"observation_id": act.ObsId,
			"source_id":      act.EffectiveSource,
			"field":          act.Field,
			"target":         act.WrongVal,
			"regime":         string(spec.NoiseIndependent),
		}
		if act.Propagated {
			params["parent_id"] = act.ParentInTurnId
		}
		events = append(events, buildNoiseEvent(
			act.EventId,
			slotOrUnassigned(w.slot),
			int(act.Turn),
			nc.rate,
			fp,
			act.Label,
			params,
		))
	}

	slices.SortFunc(events, func(a, b sealed.FaultEvent) int {
		if a.StartTick != b.StartTick {
			return cmpInt64(a.StartTick, b.StartTick)
		}
		return strings.Compare(a.EventID, b.EventID)
	})
	return events, nil
}

func applySharedNoise(nc normalizedConfig, work []workRecord, sortedPlans []faultsw5.ObsPlan, groups []faultsw5.SharedTurnGroup) ([]sealed.FaultEvent, []spec.HiddenCause, error) {
	events := make([]sealed.FaultEvent, 0)
	causes := make([]spec.HiddenCause, 0)

	for _, grp := range groups {
		if len(grp.EligibleFields) == 0 {
			continue
		}
		turn := int(grp.Turn)
		trigKey := DrawKey{
			Seed:     nc.seed,
			WorldID:  nc.worldID,
			SourceID: sharedCommonCauseSourceID,
			SlotID:   "",
			Turn:     turn,
			Purpose:  "noise_shared_trigger",
		}
		if NewRNG(trigKey.Seed, trigKey.WorldID, trigKey.SourceID, trigKey.SlotID, trigKey.Turn, trigKey.Purpose).Float64() >= nc.rate {
			continue
		}

		fieldRNG := NewRNG(nc.seed, nc.worldID, sharedCommonCauseSourceID, "", turn, "noise_shared_field")
		field := spec.EstimateField(grp.EligibleFields[fieldRNG.IntN(len(grp.EligibleFields))])

		intactValues := make(map[string]struct{})
		for _, pIdx := range grp.ObsIndices {
			w := work[sortedPlans[pIdx].OrigIdx]
			if v, ok := w.fields[field]; ok && v != "" && v != spec.Unknown {
				intactValues[v] = struct{}{}
			}
		}
		candidates := vocabCandidates(field, intactValues)
		valRNG := NewRNG(nc.seed, nc.worldID, sharedCommonCauseSourceID, "", turn, "noise_shared_target:"+string(field))
		wrongVal := candidates[valRNG.IntN(len(candidates))]

		affectedIDs := make([]string, 0, len(grp.ObsIndices))
		slotSet := make(map[string]struct{})
		for _, pIdx := range grp.ObsIndices {
			w := &work[sortedPlans[pIdx].OrigIdx]
			if w.fields != nil {
				if _, hasField := w.fields[field]; !hasField && len(w.fields) > 0 {
					continue
				}
			}
			applyFieldCorruption(w, field, wrongVal)
			affectedIDs = append(affectedIDs, w.obs.ID)
			slotSet[slotOrUnassigned(w.slot)] = struct{}{}
		}
		if len(affectedIDs) == 0 {
			continue
		}
		slices.Sort(affectedIDs)

		slots := make([]string, 0, len(slotSet))
		for s := range slotSet {
			slots = append(slots, s)
		}
		slices.Sort(slots)

		metaRes, err := faultsw5.TryFormatSharedNoiseMeta(grp.Turn, string(field))
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		if !metaRes.Ok {
			return nil, nil, mapFaultError(metaRes.Err)
		}
		meta := metaRes.Val
		causes = append(causes, spec.HiddenCause{
			CauseID:              meta.CauseId,
			Kind:                 sharedCauseKind,
			AffectedObservations: affectedIDs,
		})
		events = append(events, buildNoiseEvent(
			meta.EventId,
			strings.Join(slots, ","),
			turn,
			nc.rate,
			seedFingerprint(trigKey),
			meta.Label,
			map[string]string{
				"cause_id":     meta.CauseId,
				"observations": strings.Join(affectedIDs, ","),
				"field":        string(field),
				"target":       wrongVal,
				"regime":       string(spec.NoiseShared),
			},
		))
	}

	return events, causes, nil
}

func vocabCandidates(field spec.EstimateField, exclude map[string]struct{}) []string {
	var base []string
	switch field {
	case spec.FieldObject:
		base = spec.Objects()
	case spec.FieldColor:
		base = spec.Colors()
	case spec.FieldHorizontal:
		base = spec.Horizontals()
	case spec.FieldVertical:
		base = spec.Verticals()
	case spec.FieldAction:
		base = spec.Actions()
	}
	candidates := make([]string, 0, len(base))
	for _, tok := range base {
		if tok == spec.Unknown {
			continue
		}
		if _, skip := exclude[tok]; skip {
			continue
		}
		candidates = append(candidates, tok)
	}
	if len(candidates) > 0 {
		return candidates
	}
	for _, tok := range base {
		if tok != spec.Unknown {
			candidates = append(candidates, tok)
		}
	}
	return candidates
}

func applyFieldCorruption(w *workRecord, field spec.EstimateField, wrongVal string) {
	w.corrupted = true
	if !slices.Contains(w.corruptedFields, field) {
		w.corruptedFields = append(w.corruptedFields, field)
		slices.Sort(w.corruptedFields)
	}
	if w.fields != nil {
		w.fields[field] = wrongVal
	}
	if len(w.obs.FrameHashes) > 0 {
		for i, fh := range w.obs.FrameHashes {
			w.obs.FrameHashes[i] = spec.SHA256Hex([]byte(fmt.Sprintf("corrupt-frame|%d|%s|%s|%s", i, fh, field, wrongVal)))
		}
	}
	w.obs.PayloadDigest = spec.SHA256Hex([]byte(fmt.Sprintf(
		"corrupt-payload|%s|%s|%s|%s",
		w.obs.PayloadDigest,
		strings.Join(w.obs.FrameHashes, ","),
		field,
		wrongVal,
	)))
}

func buildNoiseEvent(eventID, targetSlot string, turn int, rate float64, fp uint64, label string, params map[string]string) sealed.FaultEvent {
	return sealed.FaultEvent{
		EventID:    eventID,
		Kind:       KindObservationNoise,
		TargetSlot: targetSlot,
		StartTick:  int64(turn),
		EndTick:    int64(turn),
		Severity:   rate,
		Seed:       fp,
		Label:      label,
		Params:     params,
	}
}

func slotOrUnassigned(slot spec.SlotID) string {
	s, err := faultsw5.TrySlotOrUnassigned(string(slot))
	if err != nil {
		if slot == "" {
			return "unassigned"
		}
		return string(slot)
	}
	return s
}

func cloneObservation(o spec.Observation) spec.Observation {
	cp := o
	cp.ParentIDs = nonNilStrings(o.ParentIDs)
	cp.TransformLineage = nonNilStrings(o.TransformLineage)
	cp.FrameHashes = nonNilStrings(o.FrameHashes)
	if o.Dependencies.SharedWith != nil {
		cp.Dependencies.SharedWith = slices.Clone(o.Dependencies.SharedWith)
	}
	return cp
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
