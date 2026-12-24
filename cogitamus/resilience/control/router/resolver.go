package router

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/router/internal/routerw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/fari"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

var estimateFields = []spec.EstimateField{
	spec.FieldObject,
	spec.FieldColor,
	spec.FieldHorizontal,
	spec.FieldVertical,
	spec.FieldAction,
}

// BlindedResolveInput contains strictly blinded inputs for deterministic
// resolution: observations, baseline estimates (role semantics without worker
// or model identity), final proposals, and bounded optional turn history.
// It carries zero worker, model, treatment, fault, or answer-key labels.
type BlindedResolveInput struct {
	EpisodeID      string             `json:"episode_id"`
	Turn           int                `json:"turn"`
	ReferenceTime  int64              `json:"reference_time,omitempty"`
	Observations   []spec.Observation `json:"observations"`
	Primary        *spec.Estimate     `json:"primary,omitempty"`
	Alternate      *spec.Estimate     `json:"alternate,omitempty"`
	Proposals      []spec.Challenge   `json:"proposals"`
	PriorPrimary   []spec.Estimate    `json:"prior_primary,omitempty"`
	PriorAlternate []spec.Estimate    `json:"prior_alternate,omitempty"`
	Budgets        spec.BudgetLimits  `json:"budgets"`
}

// ResolvedField captures the blinded deterministic resolution outcome for one
// bounded EstimateField.
type ResolvedField struct {
	Field            spec.EstimateField  `json:"field"`
	Value            string              `json:"value"`
	Outcome          fari.ResolveOutcome `json:"outcome"`
	DistinctRoots    int                 `json:"distinct_roots"`
	Roots            []string            `json:"roots"`
	UsedRefs         []string            `json:"used_refs"`
	LineageValid     bool                `json:"lineage_valid"`
	ConflictDetected bool                `json:"conflict_detected"`
	ConflictResolved bool                `json:"conflict_resolved"`
}

// BlindedResolution records the frozen tentative estimate, canonical view
// digest, deduplicated origin roots, and per-field outcomes produced by the
// blinded resolver.
type BlindedResolution struct {
	EpisodeID     string          `json:"episode_id"`
	Turn          int             `json:"turn"`
	Resolved      spec.Estimate   `json:"resolved"`
	ViewDigest    string          `json:"view_digest"`
	DistinctRoots int             `json:"distinct_roots"`
	Roots         []string        `json:"roots"`
	Fields        []ResolvedField `json:"fields"`
}

// BlindedResolver implements the deterministic, label-free reference resolver
// backed by routerw5 and spec.DerivedRoots.
type BlindedResolver struct{}

// NewBlindedResolver constructs a stateless deterministic BlindedResolver.
func NewBlindedResolver() *BlindedResolver {
	return &BlindedResolver{}
}

// ResolveBounded evaluates in deterministically using routerw5 and
// spec.DerivedRoots with zero worker, model, or treatment labels.
func (r *BlindedResolver) ResolveBounded(in BlindedResolveInput) (BlindedResolution, error) {
	return ResolveBounded(in)
}

// ResolveBounded validates bounded inputs and resolves all five scene attributes
// deterministically via routerw5 and spec.DerivedRoots without any worker,
// model, or treatment labels.
func ResolveBounded(in BlindedResolveInput) (BlindedResolution, error) {
	budgets := in.Budgets
	if budgets == (spec.BudgetLimits{}) {
		budgets = spec.DefaultBudgets()
	}
	if err := budgets.Within(spec.DefaultBudgets()); err != nil {
		return BlindedResolution{}, err
	}
	if !spec.IsValidID(in.EpisodeID) {
		return BlindedResolution{}, fmt.Errorf("%w: invalid episode_id %q", spec.ErrInvalidID, in.EpisodeID)
	}
	if in.Turn < 1 || in.Turn > budgets.MaxObservations {
		return BlindedResolution{}, fmt.Errorf("%w: turn %d outside [1..%d]", spec.ErrBudgetExceeded, in.Turn, budgets.MaxObservations)
	}
	if in.ReferenceTime < 0 {
		return BlindedResolution{}, fmt.Errorf("%w: negative reference_time %d", spec.ErrInvalidContract, in.ReferenceTime)
	}
	maxObsCount := budgets.MaxObservations * budgets.MaxSlots
	if len(in.Observations) > maxObsCount {
		return BlindedResolution{}, fmt.Errorf("%w: observation count %d exceeds %d", spec.ErrBudgetExceeded, len(in.Observations), maxObsCount)
	}
	obsByID := make(map[string]spec.Observation, len(in.Observations))
	for _, obs := range in.Observations {
		if err := obs.Validate(); err != nil {
			return BlindedResolution{}, err
		}
		if obs.EpisodeID != in.EpisodeID {
			return BlindedResolution{}, fmt.Errorf("%w: observation %q episode mismatch", spec.ErrInvalidContract, obs.ID)
		}
		if _, dup := obsByID[obs.ID]; dup {
			return BlindedResolution{}, fmt.Errorf("%w: duplicate observation %q", spec.ErrInvalidContract, obs.ID)
		}
		obsByID[obs.ID] = obs
	}

	if in.Primary != nil {
		if err := validateBlindedEstimate(*in.Primary, in.EpisodeID, in.Turn, spec.RolePrimary); err != nil {
			return BlindedResolution{}, err
		}
	}
	if in.Alternate != nil {
		if err := validateBlindedEstimate(*in.Alternate, in.EpisodeID, in.Turn, spec.RoleAlternate); err != nil {
			return BlindedResolution{}, err
		}
	}

	maxProposals := budgets.MaxChallengesPerCheck * len(controlRoles)
	if len(in.Proposals) > maxProposals {
		return BlindedResolution{}, fmt.Errorf("%w: proposal count %d exceeds %d", spec.ErrBudgetExceeded, len(in.Proposals), maxProposals)
	}
	for _, ch := range in.Proposals {
		if err := ch.Validate(); err != nil {
			return BlindedResolution{}, err
		}
		if ch.EpisodeID != in.EpisodeID {
			return BlindedResolution{}, fmt.Errorf("%w: proposal %q episode mismatch", spec.ErrInvalidContract, ch.ChallengeID)
		}
	}

	priorByRoleTurn := map[spec.EstimateRole]map[int]spec.Estimate{
		spec.RolePrimary:   make(map[int]spec.Estimate, len(in.PriorPrimary)+1),
		spec.RoleAlternate: make(map[int]spec.Estimate, len(in.PriorAlternate)+1),
	}
	for _, est := range in.PriorPrimary {
		if err := est.Validate(); err != nil {
			return BlindedResolution{}, err
		}
		if est.EpisodeID != in.EpisodeID {
			return BlindedResolution{}, fmt.Errorf("%w: prior estimate %q episode mismatch", spec.ErrInvalidContract, est.RevisionID)
		}
		if est.Role != spec.RolePrimary {
			return BlindedResolution{}, fmt.Errorf("%w: prior estimate %q must have role %q", spec.ErrInvalidContract, est.RevisionID, spec.RolePrimary)
		}
		priorByRoleTurn[spec.RolePrimary][est.Turn] = est
	}
	for _, est := range in.PriorAlternate {
		if err := est.Validate(); err != nil {
			return BlindedResolution{}, err
		}
		if est.EpisodeID != in.EpisodeID {
			return BlindedResolution{}, fmt.Errorf("%w: prior estimate %q episode mismatch", spec.ErrInvalidContract, est.RevisionID)
		}
		if est.Role != spec.RoleAlternate {
			return BlindedResolution{}, fmt.Errorf("%w: prior estimate %q must have role %q", spec.ErrInvalidContract, est.RevisionID, spec.RoleAlternate)
		}
		priorByRoleTurn[spec.RoleAlternate][est.Turn] = est
	}
	if in.Primary != nil {
		priorByRoleTurn[spec.RolePrimary][in.Primary.Turn] = *in.Primary
	}
	if in.Alternate != nil {
		priorByRoleTurn[spec.RoleAlternate][in.Alternate.Turn] = *in.Alternate
	}

	subject := spec.Unknown
	var eventTime int64
	if in.Primary != nil {
		subject = in.Primary.Subject
		eventTime = in.Primary.EventTime
	} else if in.Alternate != nil {
		subject = in.Alternate.Subject
		eventTime = in.Alternate.EventTime
	}

	proposals := cloneChallenges(in.Proposals)
	slices.SortFunc(proposals, compareChallengeDeterministic)

	fieldResults := make([]ResolvedField, 0, len(estimateFields))
	resolvedValues := make(map[spec.EstimateField]string, len(estimateFields))
	allUsedRefs := make(map[string]struct{})

	for _, field := range estimateFields {
		fr, err := resolveBlindedField(
			in.Turn,
			in.ReferenceTime,
			in.Observations,
			obsByID,
			in.Primary,
			in.Alternate,
			priorByRoleTurn,
			proposals,
			field,
		)
		if err != nil {
			return BlindedResolution{}, err
		}
		fieldResults = append(fieldResults, fr)
		resolvedValues[field] = fr.Value
		if fr.Outcome != fari.ResolveUnknown {
			for _, ref := range fr.UsedRefs {
				allUsedRefs[ref] = struct{}{}
			}
		}
	}

	sourceRefs := deduplicateDerivedRefs(in.Observations, obsByID, sortedSetKeys(allUsedRefs))
	var distinctRoots int
	var roots []string
	if len(sourceRefs) > 0 {
		var err error
		roots, err = spec.DerivedRoots(in.Observations, sourceRefs...)
		if err != nil {
			sourceRefs = []string{}
			roots = []string{}
		} else {
			distinctRoots = len(roots)
		}
	} else {
		sourceRefs = []string{}
		roots = []string{}
	}

	resolved := spec.Estimate{
		RevisionID: fmt.Sprintf("est-t%d-resolved", in.Turn),
		EpisodeID:  in.EpisodeID,
		Turn:       in.Turn,
		Subject:    subject,
		EventTime:  eventTime,
		Role:       spec.RoleResolver,
		Object:     resolvedValues[spec.FieldObject],
		Color:      resolvedValues[spec.FieldColor],
		Horizontal: resolvedValues[spec.FieldHorizontal],
		Vertical:   resolvedValues[spec.FieldVertical],
		Action:     resolvedValues[spec.FieldAction],
		SourceRefs: sourceRefs,
		Status:     spec.StatusResolved,
	}.WithSyncedUnknowns()
	if err := resolved.Validate(); err != nil {
		return BlindedResolution{}, err
	}
	viewDigest, err := resolved.Digest()
	if err != nil {
		return BlindedResolution{}, err
	}

	return BlindedResolution{
		EpisodeID:     in.EpisodeID,
		Turn:          in.Turn,
		Resolved:      resolved,
		ViewDigest:    viewDigest,
		DistinctRoots: distinctRoots,
		Roots:         roots,
		Fields:        fieldResults,
	}, nil
}

func validateBlindedEstimate(est spec.Estimate, episodeID string, turn int, wantRole spec.EstimateRole) error {
	if err := est.Validate(); err != nil {
		return err
	}
	if est.EpisodeID != episodeID {
		return fmt.Errorf("%w: estimate %q episode mismatch", spec.ErrInvalidContract, est.RevisionID)
	}
	if est.Turn != turn {
		return fmt.Errorf("%w: estimate %q turn %d != %d", spec.ErrInvalidContract, est.RevisionID, est.Turn, turn)
	}
	if est.Role != wantRole {
		return fmt.Errorf("%w: estimate %q role %q != %q", spec.ErrInvalidContract, est.RevisionID, est.Role, wantRole)
	}
	return nil
}

type fieldValueInterner struct {
	field   spec.EstimateField
	strToID map[string]uint16
	idToStr []string
}

func newFieldValueInterner(field spec.EstimateField) *fieldValueInterner {
	fi := &fieldValueInterner{
		field:   field,
		strToID: map[string]uint16{"": 0, spec.Unknown: 0},
		idToStr: []string{spec.Unknown},
	}
	switch field {
	case spec.FieldHorizontal:
		for _, tok := range []string{"left", "center", "right"} {
			fi.intern(tok)
		}
	case spec.FieldVertical:
		for _, tok := range []string{"top", "center", "bottom"} {
			fi.intern(tok)
		}
	}
	return fi
}

func (fi *fieldValueInterner) intern(v string) uint16 {
	if id, ok := fi.strToID[v]; ok {
		return id
	}
	id := uint16(len(fi.idToStr))
	fi.strToID[v] = id
	fi.idToStr = append(fi.idToStr, v)
	return id
}

func (fi *fieldValueInterner) decode(id uint16) string {
	if int(id) >= len(fi.idToStr) {
		return spec.Unknown
	}
	return fi.idToStr[id]
}

func encodeFieldCode(field spec.EstimateField) uint8 {
	switch field {
	case spec.FieldObject:
		return 0
	case spec.FieldColor:
		return 1
	case spec.FieldHorizontal:
		return 2
	case spec.FieldVertical:
		return 3
	case spec.FieldAction:
		return 4
	default:
		return 255
	}
}

func encodeFrameCode(frame fari.CoordinateFrame) uint8 {
	if !frame.Valid() {
		return 255
	}
	return fari.EncodeFrame(string(frame))
}

func buildNoiseWindowInput(turn int, priorByTurn map[int]spec.Estimate, field spec.EstimateField, interner *fieldValueInterner) routerw5.NoiseWindowInput {
	prev, hasPrev := priorByTurn[turn-1]
	curr, hasCurr := priorByTurn[turn]
	next, hasNext := priorByTurn[turn+1]
	win := routerw5.NoiseWindowInput{
		HasPrev: hasPrev,
		HasCurr: hasCurr,
		HasNext: hasNext,
	}
	if hasPrev {
		win.PrevVal = interner.intern(estimateFieldValue(prev, field))
	}
	if hasCurr {
		win.CurrVal = interner.intern(estimateFieldValue(curr, field))
	}
	if hasNext {
		win.NextVal = interner.intern(estimateFieldValue(next, field))
	}
	if hasPrev && hasCurr && hasNext {
		win.SameSubject = prev.Subject == curr.Subject && curr.Subject == next.Subject
		win.WindowSpan = int64(next.Turn - prev.Turn)
	}
	return win
}

func resolveBlindedField(
	turn int,
	refTime int64,
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	prim *spec.Estimate,
	alt *spec.Estimate,
	priorByRoleTurn map[spec.EstimateRole]map[int]spec.Estimate,
	proposals []spec.Challenge,
	field spec.EstimateField,
) (ResolvedField, error) {
	primRefs, primFrame, primLineageOK := checkEstimateRefs(observations, obsByID, prim, turn, refTime)
	altRefs, altFrame, altLineageOK := checkEstimateRefs(observations, obsByID, alt, turn, refTime)
	altSubjectMatch := prim == nil || alt == nil || alt.Subject == prim.Subject

	interner := newFieldValueInterner(field)
	var primValID, altValID uint16
	if prim != nil {
		primValID = interner.intern(estimateFieldValue(*prim, field))
	}
	if alt != nil {
		altValID = interner.intern(estimateFieldValue(*alt, field))
	}

	var fieldProposals []spec.Challenge
	var proposalSupportRefs [][]string
	var f5Proposals []routerw5.FieldProposalInput
	for _, ch := range proposals {
		if ch.TargetField != field || !matchesBaselineRevision(ch.TargetRevisionID, prim, alt) {
			continue
		}
		validSupportRefs, supportRoots := usableProposalRefs(observations, obsByID, ch.SupportingRefs, refTime)
		suppH, suppV := false, false
		for _, ref := range validSupportRefs {
			fr := fari.CoordinateFrame(obsByID[ref].CoordinateFrame)
			if fr.IsMirroredHorizontal() {
				suppH = true
			}
			if fr.IsMirroredVertical() {
				suppV = true
			}
		}
		fieldProposals = append(fieldProposals, ch)
		proposalSupportRefs = append(proposalSupportRefs, validSupportRefs)
		f5Proposals = append(f5Proposals, routerw5.FieldProposalInput{
			ReasonCode:          fari.EncodeReason(string(ch.ReasonCode)),
			TargetsPrimary:      prim != nil && ch.TargetRevisionID == prim.RevisionID,
			TargetsAlternate:    alt != nil && ch.TargetRevisionID == alt.RevisionID,
			ProposedNonEmpty:    ch.ProposedValue != "",
			ProposedVal:         interner.intern(ch.ProposedValue),
			SupportCount:        uint32(len(validSupportRefs)),
			SupportHasRoots:     len(supportRoots) > 0,
			SupportHasMirroredH: suppH,
			SupportHasMirroredV: suppV,
			HasConflictingRef:   hasKnownRef(obsByID, ch.ConflictingRefs),
		})
	}
	if len(f5Proposals) > 32 {
		return ResolvedField{}, fmt.Errorf("%w: field %s proposal count %d exceeds 32", spec.ErrBudgetExceeded, field, len(f5Proposals))
	}

	eval, err := routerw5.TryEvaluateFieldProposals(routerw5.BlindedFieldInput{
		FieldCode:       encodeFieldCode(field),
		HasPrimary:      prim != nil,
		PrimLineageOk:   primLineageOK,
		PrimFrame:       encodeFrameCode(primFrame),
		PrimVal:         primValID,
		HasAlternate:    alt != nil,
		AltSubjectMatch: altSubjectMatch,
		AltLineageOk:    altLineageOK,
		AltFrame:        encodeFrameCode(altFrame),
		AltVal:          altValID,
		PrimWindow:      buildNoiseWindowInput(turn, priorByRoleTurn[spec.RolePrimary], field, interner),
		AltWindow:       buildNoiseWindowInput(turn, priorByRoleTurn[spec.RoleAlternate], field, interner),
		Proposals:       f5Proposals,
	})
	if err != nil {
		return ResolvedField{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}

	repairRefs := make(map[string]struct{})
	contradictionRefs := make(map[string]struct{})
	for i := range fieldProposals {
		bit := uint32(1) << uint32(i)
		if (eval.UsedRepairMask & bit) != 0 {
			for _, r := range proposalSupportRefs[i] {
				repairRefs[r] = struct{}{}
			}
		}
		if (eval.UsedContraMask & bit) != 0 {
			for _, r := range proposalSupportRefs[i] {
				contradictionRefs[r] = struct{}{}
			}
		}
	}

	candidateSet := make(map[string]struct{})
	if eval.PrimaryKnown {
		for _, r := range primRefs {
			candidateSet[r] = struct{}{}
		}
	}
	if eval.AltKnown {
		for _, r := range altRefs {
			candidateSet[r] = struct{}{}
		}
	}
	for r := range repairRefs {
		candidateSet[r] = struct{}{}
	}
	for r := range contradictionRefs {
		candidateSet[r] = struct{}{}
	}

	candidateRefs := sortedSetKeys(candidateSet)
	var roots []string
	var distinctRoots int
	lineageValid := false
	if len(candidateRefs) > 0 {
		var rootErr error
		roots, rootErr = spec.DerivedRoots(observations, candidateRefs...)
		if rootErr == nil && len(roots) > 0 {
			distinctRoots = len(roots)
			lineageValid = true
		}
	}

	final, err := routerw5.TryFinalizeFieldResolution(eval, lineageValid, uint64(distinctRoots))
	if err != nil {
		return ResolvedField{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}

	outcome := fari.ResolveUnknown
	switch final.OutcomeCode {
	case 1:
		outcome = fari.ResolvePrimary
	case 2:
		outcome = fari.ResolveAlternate
	case 3:
		outcome = fari.ResolveRepaired
	}

	out := ResolvedField{
		Field:            field,
		Value:            interner.decode(final.ValueId),
		Outcome:          outcome,
		DistinctRoots:    distinctRoots,
		Roots:            nonNilStrings(roots),
		LineageValid:     lineageValid,
		ConflictDetected: final.ConflictDetected,
		ConflictResolved: final.ConflictResolved,
	}

	switch outcome {
	case fari.ResolvePrimary:
		out.UsedRefs = deduplicateDerivedRefs(observations, obsByID, primRefs)
	case fari.ResolveAlternate:
		out.UsedRefs = deduplicateDerivedRefs(observations, obsByID, altRefs)
	case fari.ResolveRepaired:
		used := sortedSetKeys(repairRefs)
		if final.UsePrimRefs {
			used = append(used, primRefs...)
		} else if final.UseAltRefs {
			used = append(used, altRefs...)
		}
		out.UsedRefs = deduplicateDerivedRefs(observations, obsByID, uniqueSorted(used))
	default:
		out.Value = spec.Unknown
		out.UsedRefs = []string{}
	}
	return out, nil
}

func checkEstimateRefs(
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	est *spec.Estimate,
	turn int,
	refTime int64,
) ([]string, fari.CoordinateFrame, bool) {
	if est == nil || len(est.SourceRefs) == 0 {
		return nil, fari.FrameUnknown, false
	}
	usable := make([]string, 0, len(est.SourceRefs))
	for _, ref := range est.SourceRefs {
		obs, ok := obsByID[ref]
		if !ok || !isObsUsable(obs, refTime) || obs.Turn > turn {
			return nil, fari.FrameUnknown, false
		}
		usable = append(usable, ref)
	}
	if _, err := spec.DerivedRoots(observations, usable...); err != nil {
		return nil, fari.FrameUnknown, false
	}
	frame := fari.CoordinateFrame(obsByID[usable[0]].CoordinateFrame)
	return usable, frame, true
}

func usableProposalRefs(
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	refs []string,
	refTime int64,
) ([]string, []string) {
	usable := make([]string, 0, len(refs))
	for _, ref := range refs {
		obs, ok := obsByID[ref]
		if ok && isObsUsable(obs, refTime) {
			usable = append(usable, ref)
		}
	}
	if len(usable) == 0 {
		return nil, nil
	}
	roots, err := spec.DerivedRoots(observations, usable...)
	if err != nil || len(roots) == 0 {
		return nil, nil
	}
	return usable, roots
}

func isObsUsable(obs spec.Observation, refTime int64) bool {
	if obs.Status != spec.ObsAvailable {
		return false
	}
	if refTime > 0 && obs.ExpiryTime <= refTime {
		return false
	}
	return true
}

func hasKnownRef(obsByID map[string]spec.Observation, refs []string) bool {
	for _, ref := range refs {
		if _, ok := obsByID[ref]; ok {
			return true
		}
	}
	return false
}

func matchesBaselineRevision(targetID string, prim, alt *spec.Estimate) bool {
	if prim != nil && targetID == prim.RevisionID {
		return true
	}
	if alt != nil && targetID == alt.RevisionID {
		return true
	}
	return false
}

func deduplicateDerivedRefs(observations []spec.Observation, obsByID map[string]spec.Observation, refs []string) []string {
	if len(refs) <= 1 {
		return nonNilStrings(refs)
	}
	sorted := slices.Clone(refs)
	slices.Sort(sorted)
	coveredRoots := make(map[string]struct{}, len(sorted))
	var out []string
	var derived []string
	for _, id := range sorted {
		if len(obsByID[id].ParentIDs) > 0 {
			derived = append(derived, id)
			continue
		}
		out = append(out, id)
		if roots, err := spec.DerivedRoots(observations, id); err == nil {
			for _, r := range roots {
				coveredRoots[r] = struct{}{}
			}
		}
	}
	for _, id := range derived {
		roots, err := spec.DerivedRoots(observations, id)
		if err != nil || len(roots) == 0 {
			continue
		}
		allCovered := true
		for _, r := range roots {
			if _, ok := coveredRoots[r]; !ok {
				allCovered = false
				coveredRoots[r] = struct{}{}
			}
		}
		if !allCovered {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return nonNilStrings(out)
}

func estimateFieldValue(e spec.Estimate, field spec.EstimateField) string {
	switch field {
	case spec.FieldObject:
		return e.Object
	case spec.FieldColor:
		return e.Color
	case spec.FieldHorizontal:
		return e.Horizontal
	case spec.FieldVertical:
		return e.Vertical
	case spec.FieldAction:
		return e.Action
	default:
		return spec.Unknown
	}
}

func compareChallengeDeterministic(a, b spec.Challenge) int {
	if d := RoleIndex(a.SourceCheck) - RoleIndex(b.SourceCheck); d != 0 {
		return d
	}
	if a.TargetRevisionID != b.TargetRevisionID {
		if a.TargetRevisionID < b.TargetRevisionID {
			return -1
		}
		return 1
	}
	if a.TargetField != b.TargetField {
		if a.TargetField < b.TargetField {
			return -1
		}
		return 1
	}
	if a.ReasonCode != b.ReasonCode {
		if a.ReasonCode < b.ReasonCode {
			return -1
		}
		return 1
	}
	if a.ChallengeID < b.ChallengeID {
		return -1
	}
	if a.ChallengeID > b.ChallengeID {
		return 1
	}
	return 0
}

func sortedSetKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func uniqueSorted(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	m := make(map[string]struct{}, len(in))
	for _, s := range in {
		m[s] = struct{}{}
	}
	return sortedSetKeys(m)
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
