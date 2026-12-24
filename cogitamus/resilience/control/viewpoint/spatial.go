package viewpoint

import (
	"fmt"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/viewpoint/internal/viewpointw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/fari"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

type fieldValueCodec struct {
	field   spec.EstimateField
	strToID map[string]uint16
	idToStr []string
}

func newFieldValueCodec(field spec.EstimateField) *fieldValueCodec {
	c := &fieldValueCodec{
		field:   field,
		strToID: map[string]uint16{"": 0, spec.Unknown: 0},
		idToStr: []string{spec.Unknown},
	}
	switch field {
	case spec.FieldHorizontal:
		for _, tok := range []string{"left", "center", "right"} {
			c.intern(tok)
		}
	case spec.FieldVertical:
		for _, tok := range []string{"top", "center", "bottom"} {
			c.intern(tok)
		}
	}
	return c
}

func (c *fieldValueCodec) intern(v string) uint16 {
	if id, ok := c.strToID[v]; ok {
		return id
	}
	id := uint16(len(c.idToStr))
	c.strToID[v] = id
	c.idToStr = append(c.idToStr, v)
	return id
}

func (c *fieldValueCodec) decodeOrEmpty(id uint16) string {
	if id == 0 || int(id) >= len(c.idToStr) {
		return ""
	}
	return c.idToStr[id]
}

func (c *fieldValueCodec) decodeOrUnknown(id uint16) string {
	if int(id) >= len(c.idToStr) {
		return spec.Unknown
	}
	return c.idToStr[id]
}

func decodeRivalKind(code uint8) RivalKind {
	switch code {
	case 0:
		return RivalMirroredHorizontal
	case 1:
		return RivalMirroredVertical
	case 2:
		return RivalRotated180
	case 3:
		return RivalReferentShift
	case 4:
		return RivalReversedOrder
	default:
		return RivalFrameAmbiguity
	}
}

func decodeRivalOutcome(code uint8) RivalOutcome {
	switch code {
	case 0:
		return RivalReconciled
	case 1:
		return RivalConfirmed
	case 2:
		return RivalRejected
	case 3:
		return RivalFailedClosed
	default:
		return RivalUnresolved
	}
}

func decodeChallengeReason(code uint8) spec.ChallengeReason {
	if code == 0 {
		return ""
	}
	return spec.ChallengeReason(fari.DecodeReason(code))
}

func evaluateField(
	in Input,
	cfg evalConfig,
	tr *frameTracer,
	prim, alt *spec.Estimate,
	pRefs, aRefs refAssessment,
	independent, sharedOrigin bool,
	sharedReason string,
	refShift referentShiftFinding,
	orderRev orderFinding,
	field spec.EstimateField,
	targetRev string,
) (FieldAssessment, *RivalExplanation, *prioritizedChallenge, error) {
	pVal := spec.Unknown
	if prim != nil {
		pVal = normalizeUnknown(estimateFieldValue(*prim, field))
	}
	aVal := spec.Unknown
	if alt != nil {
		aVal = normalizeUnknown(estimateFieldValue(*alt, field))
	}

	codec := newFieldValueCodec(field)
	pID := codec.intern(pVal)
	aID := codec.intern(aVal)

	pAxisOK, pCross, pAxisErr := checkAxisValue(field, pVal)
	aAxisOK, aCross, aAxisErr := checkAxisValue(field, aVal)
	axisClass := func(ok, cross bool) uint8 {
		if ok {
			return 0
		}
		if cross {
			return 1
		}
		return 2
	}

	dec, err := viewpointw5.TryEvaluateFieldDecision(viewpointw5.FieldEvalInput{
		FieldCode:            encodeFieldCode(field),
		HasPrim:              prim != nil,
		PrimHasRefs:          prim != nil && len(prim.SourceRefs) > 0,
		HasAlt:               alt != nil,
		HasTargetRev:         targetRev != "",
		SingleTargetField:    len(cfg.targetFields) == 1,
		PVal:                 pID,
		AVal:                 aID,
		PAxisClass:           axisClass(pAxisOK, pCross),
		AAxisClass:           axisClass(aAxisOK, aCross),
		PFrame:               encodeFrameCode(pRefs.frame),
		AFrame:               encodeFrameCode(aRefs.frame),
		PFrameValid:          pRefs.frameValid,
		AFrameValid:          aRefs.frameValid,
		PExplicitMeta:        pRefs.explicitMetadata,
		AExplicitMeta:        aRefs.explicitMetadata,
		ACausalInverted:      aRefs.causalTimeInverted,
		Independent:          independent,
		SharedOrigin:         sharedOrigin,
		RefShiftDetected:     refShift.detected,
		RefShiftMatchesField: field == refShift.field,
		OrderRevDetected:     orderRev.detected,
		OrderRevMatchesField: field == orderRev.field,
		OrderRevReason:       fari.EncodeReason(string(orderRev.reason)),
		OrderRevExplicitMeta: orderRev.explicitMeta,
		OrderRevIndependent:  orderRev.independent,
		OrderRevSharedOrigin: orderRev.sharedOrigin,
		IsOppositeAction:     isOppositeAction(pVal, aVal),
	})
	if err != nil {
		return FieldAssessment{}, nil, nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	fa := FieldAssessment{
		Field:            field,
		PrimaryValue:     pVal,
		AlternateValue:   aVal,
		AlignedAltValue:  codec.decodeOrEmpty(dec.AlignedAltId),
		ProposedValue:    codec.decodeOrEmpty(dec.ProposedId),
		RivalValue:       codec.decodeOrEmpty(dec.RivalValId),
		Reconciled:       dec.Reconciled,
		FailedClosed:     dec.FailedClosed,
		CrossAxisBlocked: dec.CrossAxisBlocked,
		ReasonCode:       decodeChallengeReason(dec.ReasonCode),
		SupportingRefs:   []string{},
		ConflictingRefs:  []string{},
		DistinctRoots:    len(uniqueMergedRoots(pRefs.roots, aRefs.roots)),
		DerivedRoots:     uniqueMergedRoots(pRefs.roots, aRefs.roots),
	}

	if !dec.HasRival {
		return fa, nil, nil, nil
	}

	rival := &RivalExplanation{
		Kind:                  decodeRivalKind(dec.RivalKind),
		Field:                 field,
		PrimaryValue:          pVal,
		AlternateValue:        aVal,
		TransformedAltValue:   codec.decodeOrEmpty(dec.TransformedAltId),
		PrimaryFrame:          pRefs.frame,
		AlternateFrame:        aRefs.frame,
		ExplicitFrameMetadata: dec.ExplicitFrameMeta,
		IndependentLineage:    dec.IndependentLineage,
		Outcome:               decodeRivalOutcome(dec.RivalOutcome),
		ReasonCode:            decodeChallengeReason(dec.RivalReason),
	}

	var chProp, chRival string
	var chSupp, chConf []string

	switch dec.BranchCode {
	case 1: // Referent shift
		fa.SupportingRefs = nonNilStrings(refShift.suppRefs)
		fa.ConflictingRefs = nonNilStrings(refShift.confRefs)
		rival.DiscriminatingTest = "verify subject/object identity consistency before spatial alignment"
		rival.Detail = refShift.detail
		chProp, chRival, chSupp, chConf = refShift.proposed, refShift.rival, refShift.suppRefs, refShift.confRefs

	case 2: // Order reversal
		fa.ProposedValue = orderRev.proposed
		fa.RivalValue = orderRev.rival
		fa.SupportingRefs = nonNilStrings(orderRev.suppRefs)
		fa.ConflictingRefs = nonNilStrings(orderRev.confRefs)
		rival.TransformedAltValue = orderRev.proposed
		rival.DiscriminatingTest = "check AcquisitionTime, EventTime, Turn progression, and TransformLineage order markers"
		rival.Detail = orderRev.detail
		chProp, chRival, chSupp, chConf = orderRev.proposed, orderRev.rival, orderRev.suppRefs, orderRev.confRefs

	case 3: // Cross-axis blocked
		var badRefs []string
		if !pAxisOK {
			badRefs = append(badRefs, knownPresentRefs(tr, prim)...)
		}
		if !aAxisOK {
			badRefs = append(badRefs, knownPresentRefs(tr, alt)...)
		}
		badRefs = sortedUniqueStrings(badRefs)
		fa.ConflictingRefs = badRefs
		rival.DiscriminatingTest = "reject cross-axis or out-of-vocabulary tokens before spatial reflection"
		rival.Detail = appendDetail(pAxisErr, aAxisErr)
		chConf = badRefs

	case 4: // Primary spatial metadata invalid
		fa.ConflictingRefs = nonNilStrings(pRefs.knownBadRefs)
		rival.DiscriminatingTest = "verify primary observation availability, expiry, CoordinateFrame, and TransformLineage consistency"
		rival.Detail = pRefs.detail
		chConf = pRefs.knownBadRefs

	case 5: // Primary mirrored / unrectified
		fa.ConflictingRefs = nonNilStrings(pRefs.usableRefs)
		rival.DiscriminatingTest = "primary estimate references unrectified mirrored frame; require main_camera-compatible primary"
		rival.Detail = fmt.Sprintf("primary frame %q requires alignment on %s (%s -> %s)", pRefs.frame, field, pVal, rival.TransformedAltValue)
		chRival, chSupp = fa.RivalValue, pRefs.usableRefs

	case 6: // Alternate absent, primary unknown
		badTurnAlt := findBadTurnAlternateObs(in.Observations, cfg.episodeID, cfg.turn, prim, tr)
		fa.ConflictingRefs = badTurnAlt
		rival.AlternateValue = spec.Unknown
		rival.AlternateFrame = fari.FrameUnknown
		rival.DiscriminatingTest = "primary field unknown and no usable alternate observation available"
		rival.Detail = "missing or expired alternate prevents coordinate repair; failing closed"
		chConf = badTurnAlt

	case 7: // Alternate absent, primary known
		rival.AlternateValue = spec.Unknown
		rival.AlternateFrame = fari.FrameUnknown
		rival.DiscriminatingTest = "check alternate viewpoint availability"
		rival.Detail = "alternate viewpoint absent; primary preserved"

	case 8: // Alternate invalid or causally inverted
		badRefs := nonNilStrings(aRefs.knownBadRefs)
		if len(badRefs) == 0 && aRefs.causalTimeInverted {
			badRefs = nonNilStrings(aRefs.usableRefs)
		}
		fa.ConflictingRefs = badRefs
		rival.DiscriminatingTest = "verify alternate observation availability, expiry, causal order, TransformLineage, and CoordinateFrame"
		rival.Detail = appendDetail("alternate unusable, causally inverted, or ambiguous metadata", aRefs.detail)
		chConf = badRefs

	case 9: // Alternate abstained, fail closed
		conf := subtractRefs(aRefs.usableRefs, pRefs.usableRefs)
		fa.ConflictingRefs = conf
		rival.DiscriminatingTest = "check alternate value and origin independence"
		rival.Detail = "alternate abstained or shares origin; failing closed"
		chConf = conf

	case 10: // Alternate abstained, primary preserved
		rival.TransformedAltValue = spec.Unknown
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = "alternate abstained on field; primary preserved"

	case 11: // Shared origin disagreement
		supp := nonNilStrings(aRefs.usableRefs)
		conf := subtractRefs(pRefs.usableRefs, supp)
		fa.SupportingRefs = supp
		fa.ConflictingRefs = conf
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = appendDetail(sharedReason, fmt.Sprintf("shared-origin disagreement (%s vs %s)", pVal, fa.AlignedAltValue))
		chSupp, chConf = supp, conf

	case 12: // Shared origin echo
		conf := subtractRefs(aRefs.usableRefs, pRefs.usableRefs)
		fa.ConflictingRefs = conf
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = appendDetail(sharedReason, "shared-origin mirror cannot supply independent reconciliation; failing closed")
		chConf = conf

	case 13: // Mirrored alignment produced unknown
		fa.AlignedAltValue = spec.Unknown
		fa.ConflictingRefs = nonNilStrings(aRefs.usableRefs)
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = "alignment produced unknown coordinate"
		chConf = aRefs.usableRefs

	case 14: // Mirrored repair of missing primary
		supp := nonNilStrings(aRefs.usableRefs)
		conf := subtractRefs(pRefs.usableRefs, supp)
		fa.SupportingRefs = supp
		fa.ConflictingRefs = conf
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = fmt.Sprintf("repaired missing %s via %s alignment (%s -> %s)", field, aRefs.frame, aVal, fa.AlignedAltValue)
		chProp, chRival, chSupp, chConf = fa.ProposedValue, fa.RivalValue, supp, conf

	case 15: // Mirrored reconciliation matching primary
		supp := nonNilStrings(aRefs.usableRefs)
		fa.SupportingRefs = supp
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = fmt.Sprintf("reconciled %s disagreement via %s alignment (%s -> %s == %s)", field, aRefs.frame, aVal, fa.AlignedAltValue, pVal)
		chProp, chRival, chSupp = fa.ProposedValue, fa.RivalValue, supp

	case 16: // Mirrored unresolved contradiction
		supp := nonNilStrings(aRefs.usableRefs)
		conf := subtractRefs(pRefs.usableRefs, supp)
		fa.SupportingRefs = supp
		fa.ConflictingRefs = conf
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = fmt.Sprintf("contradiction persists after %s alignment (%s -> %s != %s)", aRefs.frame, aVal, fa.AlignedAltValue, pVal)
		chProp, chRival, chSupp, chConf = fa.ProposedValue, fa.RivalValue, supp, conf

	case 17: // Non-mirrored disagreement
		supp := nonNilStrings(aRefs.usableRefs)
		conf := subtractRefs(pRefs.usableRefs, supp)
		fa.SupportingRefs = supp
		fa.ConflictingRefs = conf
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		if rival.TransformedAltValue == pVal {
			rival.Detail = fmt.Sprintf("counterfactual reflection (%s -> %s) matches primary %s, but %s lacks mirror metadata on %s", aVal, rival.TransformedAltValue, pVal, aRefs.frame, field)
		} else {
			rival.Detail = fmt.Sprintf("unreconciled disagreement on non-mirrored %s (%s vs %s)", field, pVal, aVal)
		}
		chProp, chRival, chSupp, chConf = fa.ProposedValue, fa.RivalValue, supp, conf

	case 18: // Non-mirrored fill missing primary
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = fmt.Sprintf("alternate %s directly compatible with main_camera on %s; no reflection required", aRefs.frame, field)

	case 19: // Non-mirrored direct agreement
		rival.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)
		rival.Detail = fmt.Sprintf("primary and alternate directly agree on %s (%s)", field, pVal)

	case 20: // Non-spatial independent agreement
		rival.DiscriminatingTest = nonSpatialDiscriminatingTest(field)

	case 21: // Non-spatial primary metadata invalid
		conf := nonNilStrings(pRefs.ambiguousRefs)
		if len(conf) == 0 {
			conf = nonNilStrings(pRefs.knownBadRefs)
		}
		fa.ConflictingRefs = conf
		rival.DiscriminatingTest = "verify primary observation availability, expiry, CoordinateFrame, and TransformLineage consistency"
		rival.Detail = pRefs.detail
		chConf = conf
	}

	fa.Rival = rival
	var cand *prioritizedChallenge
	if dec.EmitChallenge {
		ch := newChallenge(cfg, targetRev, field, decodeChallengeReason(dec.ChallengeReason), chProp, chRival, chSupp, chConf)
		cand = &prioritizedChallenge{priority: int(dec.ChallengePriority), challenge: ch}
	}
	return fa, rival, cand, nil
}

func nonSpatialDiscriminatingTest(field spec.EstimateField) string {
	switch field {
	case spec.FieldObject:
		return "check tracked subject and object identity across estimates and observation lineage"
	case spec.FieldAction:
		return "check explicit temporal/causal order metadata across turns, AcquisitionTime, and TransformLineage"
	default:
		return "non-spatial attribute invariant under coordinate frame reflection"
	}
}

func findBadTurnAlternateObs(
	observations []spec.Observation,
	episodeID string,
	turn int,
	prim *spec.Estimate,
	tr *frameTracer,
) []string {
	primRefSet := make(map[string]struct{})
	if prim != nil {
		for _, id := range prim.SourceRefs {
			primRefSet[id] = struct{}{}
		}
	}
	var bad []string
	for _, obs := range observations {
		if episodeID != "" && obs.EpisodeID != episodeID {
			continue
		}
		if turn > 0 && obs.Turn != turn {
			continue
		}
		if _, isPrim := primRefSet[obs.ID]; isPrim {
			continue
		}
		fd := tr.trace(obs.ID)
		if fd.EffectiveStatus != spec.ObsAvailable || !fd.LineageValid || fd.AmbiguousMetadata || !fd.FrameConsistent {
			bad = append(bad, obs.ID)
		}
	}
	return sortedUniqueStrings(bad)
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

func uniqueMergedRoots(a, b []string) []string {
	set := make(map[string]struct{}, len(a)+len(b))
	for _, r := range a {
		set[r] = struct{}{}
	}
	for _, r := range b {
		set[r] = struct{}{}
	}
	return sortedSetKeys(set)
}
