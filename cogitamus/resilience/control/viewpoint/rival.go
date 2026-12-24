package viewpoint

import (
	"fmt"
	"strings"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/viewpoint/internal/viewpointw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/fari"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

// RivalKind identifies the category of rival viewpoint or causal explanation
// constructed by 360° Viewpoint Switch C.
type RivalKind string

const (
	RivalMirroredHorizontal RivalKind = "mirrored_horizontal"
	RivalMirroredVertical   RivalKind = "mirrored_vertical"
	RivalRotated180         RivalKind = "rotated_180"
	RivalReferentShift      RivalKind = "referent_shift"
	RivalReversedOrder      RivalKind = "reversed_order"
	RivalFrameAmbiguity     RivalKind = "frame_ambiguity"
)

// RivalOutcome captures the verdict after running Switch C's discriminating test.
type RivalOutcome string

const (
	RivalReconciled   RivalOutcome = "reconciled"
	RivalConfirmed    RivalOutcome = "confirmed"
	RivalRejected     RivalOutcome = "rejected"
	RivalFailedClosed RivalOutcome = "failed_closed"
	RivalUnresolved   RivalOutcome = "unresolved"
)

// RivalExplanation records one constructed rival explanation, the discriminating
// metadata/lineage test applied, and its bounded result.
type RivalExplanation struct {
	Kind                  RivalKind            `json:"kind"`
	Field                 spec.EstimateField   `json:"field"`
	PrimaryValue          string               `json:"primary_value"`
	AlternateValue        string               `json:"alternate_value"`
	TransformedAltValue   string               `json:"transformed_alt_value,omitempty"`
	PrimaryFrame          fari.CoordinateFrame `json:"primary_frame"`
	AlternateFrame        fari.CoordinateFrame `json:"alternate_frame"`
	DiscriminatingTest    string               `json:"discriminating_test"`
	ExplicitFrameMetadata bool                 `json:"explicit_frame_metadata"`
	IndependentLineage    bool                 `json:"independent_lineage"`
	Outcome               RivalOutcome         `json:"outcome"`
	ReasonCode            spec.ChallengeReason `json:"reason_code,omitempty"`
	Detail                string               `json:"detail,omitempty"`
}

// ConstructRival builds a rival coordinate/referent/order explanation for field
// using viewpointw5 reflection/alignment rules without cross-axis leakage.
func ConstructRival(
	field spec.EstimateField,
	primVal, altVal string,
	primFrame, altFrame fari.CoordinateFrame,
) RivalExplanation {
	codec := newFieldValueCodec(field)
	pID := codec.intern(primVal)
	aID := codec.intern(altVal)
	aAxisValid := true
	if field == spec.FieldHorizontal {
		aAxisValid = fari.IsValidHorizontal(altVal)
	} else if field == spec.FieldVertical {
		aAxisValid = fari.IsValidVertical(altVal)
	}
	dec, err := viewpointw5.TryConstructRival(
		encodeFieldCode(field),
		pID,
		aID,
		aAxisValid,
		encodeFrameCode(primFrame),
		encodeFrameCode(altFrame),
		isOppositeAction(primVal, altVal),
	)
	if err != nil {
		panic(err)
	}
	rev := RivalExplanation{
		Kind:                  decodeRivalKind(dec.Kind),
		Field:                 field,
		PrimaryValue:          primVal,
		AlternateValue:        altVal,
		PrimaryFrame:          primFrame,
		AlternateFrame:        altFrame,
		ExplicitFrameMetadata: dec.ExplicitFrameMeta,
		Outcome:               decodeRivalOutcome(dec.Outcome),
		ReasonCode:            decodeChallengeReason(dec.ReasonCode),
	}
	if field == spec.FieldHorizontal || field == spec.FieldVertical {
		rev.TransformedAltValue = codec.decodeOrUnknown(dec.TransformedAltId)
		rev.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
	} else {
		rev.DiscriminatingTest = nonSpatialDiscriminatingTest(field)
	}
	return rev
}

type referentShiftFinding struct {
	detected bool
	field    spec.EstimateField
	proposed string
	rival    string
	suppRefs []string
	confRefs []string
	detail   string
}

func matchesActiveRevision(revID string, activePrim, activeAlt *spec.Estimate) bool {
	if revID == "" {
		return false
	}
	if activePrim != nil && activePrim.RevisionID == revID {
		return true
	}
	if activeAlt != nil && activeAlt.RevisionID == revID {
		return true
	}
	return false
}

func detectReferentShift(
	in Input,
	activePrim, activeAlt *spec.Estimate,
	tr *frameTracer,
	pRefs, aRefs refAssessment,
	peerChals []spec.Challenge,
	targetFields []spec.EstimateField,
) referentShiftFinding {
	pickField := func() spec.EstimateField {
		if hasField(targetFields, spec.FieldObject) {
			return spec.FieldObject
		}
		if len(targetFields) > 0 {
			return targetFields[0]
		}
		return spec.FieldObject
	}

	knownPrimRefs := knownPresentRefs(tr, activePrim)
	knownAltRefs := knownPresentRefs(tr, activeAlt)

	// 1. Peer challenges from D/L reporting SubjectMismatch or ReferentShift.
	for _, pch := range peerChals {
		if !matchesActiveRevision(pch.TargetRevisionID, activePrim, activeAlt) {
			continue
		}
		if pch.ReasonCode == spec.ReasonSubjectMismatch || pch.ReasonCode == spec.ReasonReferentShift {
			field := pickField()
			if pch.TargetField.Valid() && hasField(targetFields, pch.TargetField) {
				field = pch.TargetField
			}
			supp := filterKnownUsableRefs(tr, pch.SupportingRefs)
			conf := subtractRefs(filterKnownRefs(tr, pch.ConflictingRefs), supp)
			return referentShiftFinding{
				detected: true,
				field:    field,
				suppRefs: supp,
				confRefs: conf,
				detail:   fmt.Sprintf("peer check %s reported %s (%s)", pch.SourceCheck, pch.ReasonCode, pch.ChallengeID),
			}
		}
	}

	// 2. Primary vs Alternate Subject or Object mismatch.
	if activePrim != nil && activeAlt != nil {
		pSubj := normalizeUnknown(activePrim.Subject)
		aSubj := normalizeUnknown(activeAlt.Subject)
		if pSubj != spec.Unknown && aSubj != spec.Unknown && pSubj != aSubj {
			field := pickField()
			var prop, riv string
			if field == spec.FieldObject {
				if isKnownValidSceneField(spec.FieldObject, activeAlt.Object) &&
					isKnownValidSceneField(spec.FieldObject, activePrim.Object) &&
					activeAlt.Object != activePrim.Object {
					prop = activeAlt.Object
					riv = activePrim.Object
				}
			}
			supp := nonNilStrings(aRefs.usableRefs)
			conf := subtractRefs(knownPrimRefs, supp)
			if len(supp) == 0 {
				conf = sortedUniqueStrings(append(slicesClone(knownPrimRefs), knownAltRefs...))
			}
			return referentShiftFinding{
				detected: true,
				field:    field,
				proposed: prop,
				rival:    riv,
				suppRefs: supp,
				confRefs: conf,
				detail:   fmt.Sprintf("referent shift: primary subject %q != alternate subject %q", pSubj, aSubj),
			}
		}

		pObj := normalizeUnknown(activePrim.Object)
		aObj := normalizeUnknown(activeAlt.Object)
		if pObj != spec.Unknown && aObj != spec.Unknown && pObj != aObj {
			field := pickField()
			var prop, riv string
			if field == spec.FieldObject && isKnownValidSceneField(spec.FieldObject, aObj) && isKnownValidSceneField(spec.FieldObject, pObj) {
				prop = aObj
				riv = pObj
			}
			supp := nonNilStrings(aRefs.usableRefs)
			conf := subtractRefs(knownPrimRefs, supp)
			if len(supp) == 0 {
				conf = sortedUniqueStrings(append(slicesClone(knownPrimRefs), knownAltRefs...))
			}
			return referentShiftFinding{
				detected: true,
				field:    field,
				proposed: prop,
				rival:    riv,
				suppRefs: supp,
				confRefs: conf,
				detail:   fmt.Sprintf("referent shift: primary object %q != alternate object %q", pObj, aObj),
			}
		}
	}

	// 3. Internal estimate Subject vs Object contradiction (when Subject is a closed object word).
	for _, est := range []*spec.Estimate{activePrim, activeAlt} {
		if est == nil {
			continue
		}
		if in.TargetSubject != "" && normalizeUnknown(est.Subject) != spec.Unknown && est.Subject != in.TargetSubject {
			return referentShiftFinding{
				detected: true,
				field:    pickField(),
				confRefs: knownPresentRefs(tr, est),
				detail:   fmt.Sprintf("referent shift: estimate %q subject %q != target_subject %q", est.RevisionID, est.Subject, in.TargetSubject),
			}
		}
		if spec.IsValidObject(est.Subject) && est.Subject != spec.Unknown &&
			normalizeUnknown(est.Object) != spec.Unknown && est.Object != est.Subject {
			field := pickField()
			var prop, riv string
			if field == spec.FieldObject && isKnownValidSceneField(spec.FieldObject, est.Object) {
				riv = est.Object
			}
			return referentShiftFinding{
				detected: true,
				field:    field,
				rival:    riv,
				proposed: prop,
				confRefs: knownPresentRefs(tr, est),
				detail:   fmt.Sprintf("referent shift: estimate %q subject %q contradicts object %q", est.RevisionID, est.Subject, est.Object),
			}
		}
	}

	// 4. ObservationSubjects mismatch across primary/alternate lineages.
	if len(in.ObservationSubjects) > 0 {
		if f, ok := checkObservationSubjects(in.ObservationSubjects, activePrim, activeAlt, tr, pickField()); ok {
			return f
		}
	}

	// 5. Temporal subject shift across PriorPrimary or PriorAlternate.
	if activePrim != nil && normalizeUnknown(activePrim.Subject) != spec.Unknown {
		for _, prior := range in.PriorPrimary {
			if prior.Status == spec.StatusRetracted {
				continue
			}
			if prior.Role != "" && prior.Role != spec.RolePrimary {
				continue
			}
			if normalizeUnknown(prior.Subject) != spec.Unknown && prior.Subject != activePrim.Subject {
				return referentShiftFinding{
					detected: true,
					field:    pickField(),
					confRefs: knownPrimRefs,
					detail:   fmt.Sprintf("temporal referent shift on primary track: prior turn %d subject %q -> turn %d subject %q", prior.Turn, prior.Subject, activePrim.Turn, activePrim.Subject),
				}
			}
		}
	}
	if activeAlt != nil && normalizeUnknown(activeAlt.Subject) != spec.Unknown {
		for _, prior := range in.PriorAlternate {
			if prior.Status == spec.StatusRetracted {
				continue
			}
			if prior.Role != "" && prior.Role != spec.RoleAlternate {
				continue
			}
			if normalizeUnknown(prior.Subject) != spec.Unknown && prior.Subject != activeAlt.Subject {
				return referentShiftFinding{
					detected: true,
					field:    pickField(),
					confRefs: knownAltRefs,
					detail:   fmt.Sprintf("temporal referent shift on alternate track: prior turn %d subject %q -> turn %d subject %q", prior.Turn, prior.Subject, activeAlt.Turn, activeAlt.Subject),
				}
			}
		}
	}

	return referentShiftFinding{}
}

func checkObservationSubjects(obsSubjects map[string]string, activePrim, activeAlt *spec.Estimate, tr *frameTracer, field spec.EstimateField) (referentShiftFinding, bool) {
	primObsSubjs := make(map[string]struct{})
	if activePrim != nil {
		for _, id := range activePrim.SourceRefs {
			for anc := range tr.ancestors[id] {
				if s := obsSubjects[anc]; s != "" {
					primObsSubjs[s] = struct{}{}
					if normalizeUnknown(activePrim.Subject) != spec.Unknown && s != activePrim.Subject {
						return referentShiftFinding{
							detected: true,
							field:    field,
							confRefs: knownPresentRefs(tr, activePrim),
							detail:   fmt.Sprintf("observation %q subject %q != primary subject %q", anc, s, activePrim.Subject),
						}, true
					}
				}
			}
		}
	}
	altObsSubjs := make(map[string]struct{})
	if activeAlt != nil {
		for _, id := range activeAlt.SourceRefs {
			for anc := range tr.ancestors[id] {
				if s := obsSubjects[anc]; s != "" {
					altObsSubjs[s] = struct{}{}
					if normalizeUnknown(activeAlt.Subject) != spec.Unknown && s != activeAlt.Subject {
						return referentShiftFinding{
							detected: true,
							field:    field,
							confRefs: knownPresentRefs(tr, activeAlt),
							detail:   fmt.Sprintf("observation %q subject %q != alternate subject %q", anc, s, activeAlt.Subject),
						}, true
					}
				}
			}
		}
	}
	if len(primObsSubjs) > 1 || len(altObsSubjs) > 1 || (len(primObsSubjs) > 0 && len(altObsSubjs) > 0 && !setsIntersect(primObsSubjs, altObsSubjs)) {
		supp := knownPresentRefs(tr, activeAlt)
		conf := subtractRefs(knownPresentRefs(tr, activePrim), supp)
		return referentShiftFinding{
			detected: true,
			field:    field,
			suppRefs: supp,
			confRefs: conf,
			detail:   "observation_subjects conflict across tracked observations",
		}, true
	}
	return referentShiftFinding{}, false
}

type orderFinding struct {
	detected     bool
	explicitMeta bool
	independent  bool
	sharedOrigin bool
	field        spec.EstimateField
	reason       spec.ChallengeReason
	proposed     string
	rival        string
	suppRefs     []string
	confRefs     []string
	detail       string
}

func detectOrderReversal(
	in Input,
	activePrim, activeAlt *spec.Estimate,
	tr *frameTracer,
	pRefs, aRefs refAssessment,
	independent, sharedOrigin bool,
	targetFields []spec.EstimateField,
) (orderFinding, error) {
	pickOrderField := func(preferred spec.EstimateField) spec.EstimateField {
		if preferred.Valid() && hasField(targetFields, preferred) {
			return preferred
		}
		for _, cand := range []spec.EstimateField{spec.FieldAction, spec.FieldHorizontal, spec.FieldVertical} {
			if hasField(targetFields, cand) {
				return cand
			}
		}
		if len(targetFields) > 0 {
			return targetFields[0]
		}
		return spec.FieldAction
	}

	knownPrimRefs := knownPresentRefs(tr, activePrim)
	knownAltRefs := knownPresentRefs(tr, activeAlt)

	var primInvPrior, altInvPrior spec.Estimate
	hasPrimPriorInv, hasAltPriorInv := false, false
	if activePrim != nil && pRefs.frameValid && len(pRefs.usableRefs) > 0 {
		primMinAcq, okPrimAcq := minObsAcqTime(tr, pRefs.usableRefs)
		for _, prior := range in.PriorPrimary {
			if prior.Status == spec.StatusRetracted || (prior.Role != "" && prior.Role != spec.RolePrimary) || prior.Turn >= activePrim.Turn {
				continue
			}
			priorMaxAcq, okPriorAcq := maxObsAcqTime(tr, prior.SourceRefs)
			if prior.EventTime > activePrim.EventTime || (okPriorAcq && okPrimAcq && priorMaxAcq > primMinAcq) {
				primInvPrior = prior
				hasPrimPriorInv = true
				break
			}
		}
	}
	if activeAlt != nil && aRefs.frameValid && len(aRefs.usableRefs) > 0 {
		altMinAcq, okAltAcq := minObsAcqTime(tr, aRefs.usableRefs)
		for _, prior := range in.PriorAlternate {
			if prior.Status == spec.StatusRetracted || (prior.Role != "" && prior.Role != spec.RoleAlternate) || prior.Turn >= activeAlt.Turn {
				continue
			}
			priorMaxAcq, okPriorAcq := maxObsAcqTime(tr, prior.SourceRefs)
			if prior.EventTime > activeAlt.EventTime || (okPriorAcq && okAltAcq && priorMaxAcq > altMinAcq) {
				altInvPrior = prior
				hasAltPriorInv = true
				break
			}
		}
	}

	var pMaxT, aMaxT int64
	timeSkew, oppositeAct, trajReversed := false, false, false
	var trajField spec.EstimateField
	if activePrim != nil && activeAlt != nil && pRefs.frameValid && aRefs.frameValid {
		pMinT, pMT, pHasT := obsTimeSpan(tr, pRefs.usableRefs)
		aMinT, aMT, aHasT := obsTimeSpan(tr, aRefs.usableRefs)
		pMaxT, aMaxT = pMT, aMT
		pObsTurn := maxObsTurn(tr, pRefs.usableRefs)
		aObsTurn := maxObsTurn(tr, aRefs.usableRefs)
		timeSkew = (pHasT && aHasT && pMinT != aMinT) || (pObsTurn > 0 && aObsTurn > 0 && pObsTurn != aObsTurn)
		oppositeAct = isOppositeAction(activePrim.Action, activeAlt.Action)
		trajReversed, trajField = hasTrajectoryReversal(in.PriorPrimary, in.PriorAlternate, activePrim, activeAlt, pRefs, aRefs)
	}

	dec, err := viewpointw5.TryClassifyOrderReversal(viewpointw5.OrderReversalInput{
		POrderReversed:  pRefs.orderReversed,
		AOrderReversed:  aRefs.orderReversed,
		PExplicitOrder:  pRefs.explicitOrder,
		AExplicitOrder:  aRefs.explicitOrder,
		HasPrim:         activePrim != nil,
		PrimHasRefs:     activePrim != nil && len(activePrim.SourceRefs) > 0,
		PFrameValid:     pRefs.frameValid,
		HasAlt:          activeAlt != nil,
		AFrameValid:     aRefs.frameValid,
		Independent:     independent,
		SharedOrigin:    sharedOrigin,
		OppositeAction:  oppositeAct,
		TrajReversed:    trajReversed,
		TimeSkew:        timeSkew,
		HasPrimPriorInv: hasPrimPriorInv,
		HasAltPriorInv:  hasAltPriorInv,
	})
	if err != nil {
		return orderFinding{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !dec.Detected {
		return orderFinding{}, nil
	}

	out := orderFinding{
		detected:     true,
		explicitMeta: dec.ExplicitMeta,
		independent:  dec.Independent,
		sharedOrigin: dec.SharedOrigin,
		reason:       decodeChallengeReason(dec.ReasonCode),
	}

	switch dec.Tier {
	case 1:
		conf := sortedUniqueStrings(append(slicesClone(aRefs.knownBadRefs), knownAltRefs...))
		if len(conf) == 0 {
			conf = knownPrimRefs
		}
		out.field = pickOrderField(spec.FieldAction)
		out.confRefs = conf
		out.detail = "order-reversal metadata without verified independent usable lineage; failing closed"
	case 2:
		field := pickOrderField(spec.FieldAction)
		var prop, riv string
		if activePrim != nil && activeAlt != nil {
			if isOppositeAction(activePrim.Action, activeAlt.Action) && hasField(targetFields, spec.FieldAction) {
				field = spec.FieldAction
				prop, riv = pickOrderValues(field, activePrim, activeAlt, pRefs, aRefs)
			} else if pVal, aVal := estimateFieldValue(*activePrim, spec.FieldHorizontal), estimateFieldValue(*activeAlt, spec.FieldHorizontal); pVal != spec.Unknown && aVal != spec.Unknown && pVal != aVal && hasField(targetFields, spec.FieldHorizontal) {
				field = spec.FieldHorizontal
				prop, riv = pickOrderValues(field, activePrim, activeAlt, pRefs, aRefs)
			} else if pVal, aVal := estimateFieldValue(*activePrim, spec.FieldVertical), estimateFieldValue(*activeAlt, spec.FieldVertical); pVal != spec.Unknown && aVal != spec.Unknown && pVal != aVal && hasField(targetFields, spec.FieldVertical) {
				field = spec.FieldVertical
				prop, riv = pickOrderValues(field, activePrim, activeAlt, pRefs, aRefs)
			}
		}
		supp := nonNilStrings(aRefs.usableRefs)
		conf := subtractRefs(pRefs.usableRefs, supp)
		if len(supp) == 0 {
			supp = nonNilStrings(pRefs.usableRefs)
			conf = []string{}
		}
		out.field, out.proposed, out.rival, out.suppRefs, out.confRefs = field, prop, riv, supp, conf
		out.detail = "verified reversed causal/temporal order via TransformLineage or parent-child acquisition timestamps"
	case 3:
		out.field = pickChangedField(primInvPrior, *activePrim, targetFields)
		out.suppRefs = nonNilStrings(pRefs.usableRefs)
		out.confRefs = subtractRefs(knownPresentRefs(tr, &primInvPrior), pRefs.usableRefs)
		out.detail = fmt.Sprintf("temporal order inversion: prior primary turn %d precedes turn %d with later timestamp", primInvPrior.Turn, activePrim.Turn)
	case 4:
		out.field = pickChangedField(altInvPrior, *activeAlt, targetFields)
		out.confRefs = nonNilStrings(aRefs.usableRefs)
		out.detail = fmt.Sprintf("temporal order inversion on alternate turn %d without verified independent lineage; failing closed", altInvPrior.Turn)
	case 5:
		field := pickChangedField(altInvPrior, *activeAlt, targetFields)
		var prop, riv string
		if activePrim != nil {
			pVal := alignAxisForComparison(pRefs.frame, field, estimateFieldValue(*activePrim, field))
			aVal := alignAxisForComparison(aRefs.frame, field, estimateFieldValue(*activeAlt, field))
			if isKnownValidSceneField(field, pVal) && isKnownValidSceneField(field, aVal) && pVal != aVal {
				prop, riv = pVal, aVal
			}
		}
		out.field, out.proposed, out.rival = field, prop, riv
		out.suppRefs = nonNilStrings(aRefs.usableRefs)
		out.confRefs = subtractRefs(knownPresentRefs(tr, &altInvPrior), aRefs.usableRefs)
		out.detail = fmt.Sprintf("temporal order inversion: prior alternate turn %d precedes turn %d with later timestamp", altInvPrior.Turn, activeAlt.Turn)
	case 6:
		targetField := pickOrderField(spec.FieldAction)
		if !oppositeAct && trajReversed {
			targetField = pickOrderField(trajField)
		}
		out.field = targetField
		out.confRefs = knownAltRefs
		out.detail = "directional/order opposition on shared-origin observations; failing closed"
	case 7:
		targetField := pickOrderField(spec.FieldAction)
		if !oppositeAct && trajReversed {
			targetField = pickOrderField(trajField)
		}
		prop, riv := pickOrderValues(targetField, activePrim, activeAlt, pRefs, aRefs)
		supp := nonNilStrings(aRefs.usableRefs)
		out.field, out.proposed, out.rival, out.suppRefs = targetField, prop, riv, supp
		out.confRefs = subtractRefs(pRefs.usableRefs, supp)
		out.detail = fmt.Sprintf("asynchronous acquisition times/turns (%d vs %d) explain reversed transition", pMaxT, aMaxT)
	case 8:
		targetField := pickOrderField(spec.FieldAction)
		if !oppositeAct && trajReversed {
			targetField = pickOrderField(trajField)
		}
		supp := nonNilStrings(aRefs.usableRefs)
		prop := estimateFieldValue(*activeAlt, targetField)
		riv := estimateFieldValue(*activePrim, targetField)
		if targetField == spec.FieldHorizontal || targetField == spec.FieldVertical {
			prop = alignAxisForComparison(aRefs.frame, targetField, prop)
		}
		if !isKnownValidSceneField(targetField, prop) || !isKnownValidSceneField(targetField, riv) || prop == riv {
			prop, riv = "", ""
		}
		out.field, out.proposed, out.rival, out.suppRefs = targetField, prop, riv, supp
		out.confRefs = subtractRefs(pRefs.usableRefs, supp)
		out.detail = "synchronized directional/trajectory reversal without discriminating temporal metadata; failing closed"
	}
	return out, nil
}

func hasTrajectoryReversal(priorPrimary, priorAlternate []spec.Estimate, prim, alt *spec.Estimate, pRefs, aRefs refAssessment) (bool, spec.EstimateField) {
	if prim == nil || alt == nil || len(priorPrimary) == 0 || len(priorAlternate) == 0 {
		return false, ""
	}
	prevP, okP := latestPriorBefore(priorPrimary, prim.Turn, spec.RolePrimary)
	prevA, okA := latestPriorBefore(priorAlternate, alt.Turn, spec.RoleAlternate)
	if !okP || !okA {
		return false, ""
	}
	for _, f := range []spec.EstimateField{spec.FieldHorizontal, spec.FieldVertical} {
		p0 := estimateFieldValue(prevP, f)
		p1 := estimateFieldValue(*prim, f)
		a0 := alignAxisForComparison(aRefs.frame, f, estimateFieldValue(prevA, f))
		a1 := alignAxisForComparison(aRefs.frame, f, estimateFieldValue(*alt, f))
		if p0 == spec.Unknown || p1 == spec.Unknown || a0 == spec.Unknown || a1 == spec.Unknown {
			continue
		}
		// Primary transitioned p0 -> p1 (p0 != p1) while aligned Alternate transitioned p1 -> p0.
		if p0 != p1 && a0 == p1 && a1 == p0 && fari.IsFrameCompatibleWithMain(pRefs.frame, f) {
			return true, f
		}
	}
	return false, ""
}

func latestPriorBefore(list []spec.Estimate, turn int, role spec.EstimateRole) (spec.Estimate, bool) {
	var best spec.Estimate
	found := false
	for _, e := range list {
		if e.Status == spec.StatusRetracted {
			continue
		}
		if e.Role != "" && e.Role != role {
			continue
		}
		if e.Turn >= turn {
			continue
		}
		if !found || e.Turn > best.Turn || (e.Turn == best.Turn && e.EventTime > best.EventTime) {
			best = e
			found = true
		}
	}
	return best, found
}

func pickOrderValues(
	field spec.EstimateField,
	prim, alt *spec.Estimate,
	pRefs, aRefs refAssessment,
) (proposed, rival string) {
	if prim == nil || alt == nil {
		return "", ""
	}
	pVal := estimateFieldValue(*prim, field)
	aVal := estimateFieldValue(*alt, field)
	if field == spec.FieldHorizontal || field == spec.FieldVertical {
		aVal = alignAxisForComparison(aRefs.frame, field, aVal)
		pVal = alignAxisForComparison(pRefs.frame, field, pVal)
	}
	if !isKnownValidSceneField(field, pVal) || !isKnownValidSceneField(field, aVal) || pVal == aVal {
		return "", ""
	}
	if aRefs.orderReversed && !pRefs.orderReversed {
		return pVal, aVal
	}
	return aVal, pVal
}

func pickChangedField(prev, curr spec.Estimate, targetFields []spec.EstimateField) spec.EstimateField {
	for _, f := range []spec.EstimateField{spec.FieldAction, spec.FieldHorizontal, spec.FieldVertical, spec.FieldColor, spec.FieldObject} {
		if !hasField(targetFields, f) {
			continue
		}
		if estimateFieldValue(prev, f) != estimateFieldValue(curr, f) {
			return f
		}
	}
	for _, cand := range []spec.EstimateField{spec.FieldAction, spec.FieldHorizontal, spec.FieldVertical} {
		if hasField(targetFields, cand) {
			return cand
		}
	}
	if len(targetFields) > 0 {
		return targetFields[0]
	}
	return spec.FieldAction
}

func isOppositeAction(a, b string) bool {
	if a == "" || b == "" || a == spec.Unknown || b == spec.Unknown {
		return false
	}
	return (a == "raised" && b == "lowered") ||
		(a == "lowered" && b == "raised") ||
		(a == "open" && b == "closed") ||
		(a == "closed" && b == "open")
}

func alignAxisForComparison(frame fari.CoordinateFrame, field spec.EstimateField, val string) string {
	if val == "" || val == spec.Unknown {
		return spec.Unknown
	}
	switch field {
	case spec.FieldHorizontal:
		if !frame.Valid() || frame == fari.FrameUnknown {
			return val
		}
		return fari.AlignHorizontalToMain(frame, val)
	case spec.FieldVertical:
		if !frame.Valid() || frame == fari.FrameUnknown {
			return val
		}
		return fari.AlignVerticalToMain(frame, val)
	default:
		return val
	}
}

func checkAxisValue(field spec.EstimateField, val string) (ok bool, crossAxis bool, detail string) {
	if val == "" || val == spec.Unknown {
		return true, false, ""
	}
	switch field {
	case spec.FieldHorizontal:
		if fari.IsValidHorizontal(val) {
			return true, false, ""
		}
		if _, v, err := fari.SplitPosition(val); err == nil && v != spec.Unknown {
			return false, true, fmt.Sprintf("cross-axis vertical token %q in horizontal field", val)
		}
		return false, true, fmt.Sprintf("invalid horizontal token %q", val)
	case spec.FieldVertical:
		if fari.IsValidVertical(val) {
			return true, false, ""
		}
		if h, _, err := fari.SplitPosition(val); err == nil && h != spec.Unknown {
			return false, true, fmt.Sprintf("cross-axis horizontal token %q in vertical field", val)
		}
		return false, true, fmt.Sprintf("invalid vertical token %q", val)
	default:
		if spec.ValidateSceneField(field, val) == nil {
			return true, false, ""
		}
		return false, false, fmt.Sprintf("invalid %s token %q", field, val)
	}
}

func knownPresentRefs(tr *frameTracer, est *spec.Estimate) []string {
	if est == nil || len(est.SourceRefs) == 0 {
		return []string{}
	}
	var out []string
	for _, id := range sortedUniqueStrings(est.SourceRefs) {
		if _, ok := tr.obsByID[id]; ok {
			out = append(out, id)
		}
	}
	return nonNilStrings(out)
}

func filterKnownRefs(tr *frameTracer, refs []string) []string {
	var out []string
	for _, id := range sortedUniqueStrings(refs) {
		if _, ok := tr.obsByID[id]; ok {
			out = append(out, id)
		}
	}
	return nonNilStrings(out)
}

func filterKnownUsableRefs(tr *frameTracer, refs []string) []string {
	var out []string
	for _, id := range sortedUniqueStrings(refs) {
		fd := tr.trace(id)
		if fd.Present && fd.Status == spec.ObsAvailable && fd.EffectiveStatus == spec.ObsAvailable && fd.LineageValid {
			out = append(out, id)
		}
	}
	return nonNilStrings(out)
}

func subtractRefs(base, exclude []string) []string {
	if len(base) == 0 {
		return []string{}
	}
	ex := make(map[string]struct{}, len(exclude))
	for _, r := range exclude {
		ex[r] = struct{}{}
	}
	var out []string
	for _, r := range sortedUniqueStrings(base) {
		if _, skip := ex[r]; !skip {
			out = append(out, r)
		}
	}
	return nonNilStrings(out)
}

func maxObsAcqTime(tr *frameTracer, refs []string) (int64, bool) {
	var best int64
	found := false
	for _, id := range refs {
		if obs, ok := tr.obsByID[id]; ok {
			if !found || obs.AcquisitionTime > best {
				best = obs.AcquisitionTime
				found = true
			}
		}
	}
	return best, found
}

func minObsAcqTime(tr *frameTracer, refs []string) (int64, bool) {
	var best int64
	found := false
	for _, id := range refs {
		if obs, ok := tr.obsByID[id]; ok {
			if !found || obs.AcquisitionTime < best {
				best = obs.AcquisitionTime
				found = true
			}
		}
	}
	return best, found
}

func obsTimeSpan(tr *frameTracer, refs []string) (minT, maxT int64, ok bool) {
	for _, id := range refs {
		if obs, exists := tr.obsByID[id]; exists {
			if !ok {
				minT, maxT = obs.AcquisitionTime, obs.AcquisitionTime
				ok = true
			} else {
				if obs.AcquisitionTime < minT {
					minT = obs.AcquisitionTime
				}
				if obs.AcquisitionTime > maxT {
					maxT = obs.AcquisitionTime
				}
			}
		}
	}
	return minT, maxT, ok
}

func maxObsTurn(tr *frameTracer, refs []string) int {
	best := 0
	for _, id := range refs {
		if obs, ok := tr.obsByID[id]; ok && obs.Turn > best {
			best = obs.Turn
		}
	}
	return best
}

func normalizeUnknown(v string) string {
	if strings.TrimSpace(v) == "" {
		return spec.Unknown
	}
	return v
}

func isKnownValidSceneField(field spec.EstimateField, val string) bool {
	return val != "" && val != spec.Unknown && spec.ValidateSceneField(field, val) == nil
}

func hasField(fields []spec.EstimateField, target spec.EstimateField) bool {
	for _, f := range fields {
		if f == target {
			return true
		}
	}
	return false
}

func slicesClone(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	cp := make([]string, len(in))
	copy(cp, in)
	return cp
}
