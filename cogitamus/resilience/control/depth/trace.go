package depth

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/depth/internal/depthw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

// symTable maps arbitrary Go strings into dense lexicographically-ordered
// uint32 symbols (0 == "") so Fari 5 executes exact set/map/sort semantics
// without truncating or aliasing oversized or non-UTF-8 strings.
type symTable struct {
	byStr map[string]uint32
	byID  []string
}

func newSymTable(inputs []string) *symTable {
	uniq := make(map[string]struct{}, len(inputs))
	for _, s := range inputs {
		if s != "" {
			uniq[s] = struct{}{}
		}
	}
	sorted := make([]string, 0, len(uniq))
	for s := range uniq {
		sorted = append(sorted, s)
	}
	slices.Sort(sorted)
	st := &symTable{
		byStr: make(map[string]uint32, len(sorted)),
		byID:  make([]string, len(sorted)+1),
	}
	for i, s := range sorted {
		id := uint32(i + 1)
		st.byStr[s] = id
		st.byID[id] = s
	}
	return st
}

func (st *symTable) encode(s string) uint32 {
	if s == "" {
		return 0
	}
	return st.byStr[s]
}

func (st *symTable) decode(id uint32) string {
	if id == 0 || int(id) >= len(st.byID) {
		return ""
	}
	return st.byID[id]
}

func (st *symTable) decodeSlice(ids []uint32) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, st.decode(id))
	}
	return out
}

func buildEvalInputW5(in Input, cfg depthw5.DepthConfigResult, obsValErr map[string]error) (depthw5.DepthEvalInput, *symTable, error) {
	if len(in.Observations) > maxObsCap {
		return depthw5.DepthEvalInput{}, nil, fmt.Errorf("%w: observations count %d exceeds limit %d", spec.ErrBudgetExceeded, len(in.Observations), maxObsCap)
	}
	if len(in.Estimate.SourceRefs) > maxRefCap {
		return depthw5.DepthEvalInput{}, nil, fmt.Errorf("%w: source_refs count %d exceeds limit %d", spec.ErrBudgetExceeded, len(in.Estimate.SourceRefs), maxRefCap)
	}
	if len(in.PeerChallenges) > maxPeerChalCap {
		return depthw5.DepthEvalInput{}, nil, fmt.Errorf("%w: peer_challenges count %d exceeds limit %d", spec.ErrBudgetExceeded, len(in.PeerChallenges), maxPeerChalCap)
	}

	allStrings := make([]string, 0, len(in.Observations)*4+len(in.Estimate.SourceRefs)+len(in.PeerChallenges)*4+16)
	allStrings = append(allStrings,
		in.Estimate.EpisodeID, in.Estimate.Subject, in.TargetSubject,
		in.Estimate.Object, in.Estimate.Color, in.Estimate.Horizontal, in.Estimate.Vertical, in.Estimate.Action,
	)
	allStrings = append(allStrings, in.Estimate.SourceRefs...)
	for _, obs := range in.Observations {
		if len(obs.ParentIDs) > maxParentCap {
			return depthw5.DepthEvalInput{}, nil, fmt.Errorf("%w: observation %q parent_ids %d exceeds limit %d", spec.ErrBudgetExceeded, obs.ID, len(obs.ParentIDs), maxParentCap)
		}
		if len(obs.TransformLineage) > maxTransformCap {
			return depthw5.DepthEvalInput{}, nil, fmt.Errorf("%w: observation %q transform_lineage %d exceeds limit %d", spec.ErrBudgetExceeded, obs.ID, len(obs.TransformLineage), maxTransformCap)
		}
		allStrings = append(allStrings, obs.ID, obs.EpisodeID, obs.SourceRoot, in.ObservationSubjects[obs.ID])
		allStrings = append(allStrings, obs.ParentIDs...)
		allStrings = append(allStrings, obs.TransformLineage...)
	}
	for _, pch := range in.PeerChallenges {
		if len(pch.SupportingRefs) > maxRefCap || len(pch.ConflictingRefs) > maxRefCap {
			return depthw5.DepthEvalInput{}, nil, fmt.Errorf("%w: peer challenge %q refs exceed limit %d", spec.ErrBudgetExceeded, pch.ChallengeID, maxRefCap)
		}
		allStrings = append(allStrings, pch.ChallengeID, pch.ProposedValue)
		allStrings = append(allStrings, pch.SupportingRefs...)
		allStrings = append(allStrings, pch.ConflictingRefs...)
	}
	syms := newSymTable(allStrings)

	validIDItems := make([]uint32, 0, len(syms.byID))
	for i := 1; i < len(syms.byID); i++ {
		if spec.IsValidID(syms.byID[i]) {
			validIDItems = append(validIDItems, uint32(i))
		}
	}
	if len(validIDItems) > maxValidIDCap {
		return depthw5.DepthEvalInput{}, nil, fmt.Errorf("%w: unique valid IDs %d exceeds limit %d", spec.ErrBudgetExceeded, len(validIDItems), maxValidIDCap)
	}

	estRefs := make([]uint32, 0, len(in.Estimate.SourceRefs))
	for _, ref := range in.Estimate.SourceRefs {
		estRefs = append(estRefs, syms.encode(ref))
	}

	allFields := []spec.EstimateField{spec.FieldObject, spec.FieldColor, spec.FieldHorizontal, spec.FieldVertical, spec.FieldAction}
	fieldInputs := make([]depthw5.FieldInput, 0, len(allFields))
	for _, f := range allFields {
		val := estimateFieldValue(in.Estimate, f)
		fieldInputs = append(fieldInputs, depthw5.FieldInput{
			Field:         toW5Field(f),
			ValSym:        syms.encode(val),
			ValText:       makeBoundedText(val),
			IsUnknown:     val == "" || val == spec.Unknown,
			MarkedUnknown: fieldMarkedUnknown(in.Estimate, f),
			ValidScene:    spec.ValidateSceneField(f, val) == nil,
		})
	}

	obsNodes := make([]depthw5.ObsNode, 0, len(in.Observations))
	for _, obs := range in.Observations {
		parents := make([]uint32, 0, len(obs.ParentIDs))
		for _, pid := range obs.ParentIDs {
			parents = append(parents, syms.encode(pid))
		}
		txs := make([]depthw5.TransformStep, 0, len(obs.TransformLineage))
		for _, step := range obs.TransformLineage {
			txs = append(txs, depthw5.TransformStep{Sym: syms.encode(step), Raw: makeBoundedText(step)})
		}
		obsNodes = append(obsNodes, depthw5.ObsNode{
			Sym:                syms.encode(obs.ID),
			EpisodeSym:         syms.encode(obs.EpisodeID),
			SourceRootSym:      syms.encode(obs.SourceRoot),
			ParentSyms:         parents,
			Transforms:         txs,
			Frame:              toW5Frame(obs.CoordinateFrame),
			StatusCode:         encodeObsStatus(obs.Status),
			ExpiryTime:         obs.ExpiryTime,
			ValidateOk:         obsValErr[obs.ID] == nil,
			HasSelfParent:      slices.Contains(obs.ParentIDs, obs.ID),
			SubjectRecordedSym: syms.encode(in.ObservationSubjects[obs.ID]),
		})
	}

	peerNodes := make([]depthw5.PeerChalNode, 0, len(in.PeerChallenges))
	for _, pch := range in.PeerChallenges {
		sRefs := make([]uint32, 0, len(pch.SupportingRefs))
		for _, r := range pch.SupportingRefs {
			sRefs = append(sRefs, syms.encode(r))
		}
		cRefs := make([]uint32, 0, len(pch.ConflictingRefs))
		for _, r := range pch.ConflictingRefs {
			cRefs = append(cRefs, syms.encode(r))
		}
		peerNodes = append(peerNodes, depthw5.PeerChalNode{
			ChalIdSym:          syms.encode(pch.ChallengeID),
			TargetRevMatches:   pch.TargetRevisionID == in.Estimate.RevisionID,
			TargetField:        toW5Field(pch.TargetField),
			IsThreeSixty:       pch.SourceCheck == spec.SwitchThreeSixty,
			ReasonCode:         toW5Reason(pch.ReasonCode),
			ProposedSym:        syms.encode(pch.ProposedValue),
			ProposedText:       makeBoundedText(pch.ProposedValue),
			ProposedIsUnknown:  pch.ProposedValue == "" || pch.ProposedValue == spec.Unknown,
			ProposedValidScene: spec.ValidateSceneField(pch.TargetField, pch.ProposedValue) == nil,
			RivalText:          makeBoundedText(pch.RivalValue),
			SupportingRefs:     sRefs,
			ConflictingRefs:    cRefs,
		})
	}

	evalIn := depthw5.DepthEvalInput{
		CheckTime:            cfg.CheckTime,
		ReplyDeadline:        cfg.ReplyDeadline,
		MaxChallenges:        cfg.MaxChallenges,
		RemainingRounds:      cfg.RemainingRounds,
		MaxSourceRefs:        cfg.MaxSourceRefs,
		DefectsOnly:          cfg.DefectsOnly,
		Fields:               cfg.Fields,
		EpisodeSym:           syms.encode(in.Estimate.EpisodeID),
		SubjectSym:           syms.encode(in.Estimate.Subject),
		SubjectIsUnknown:     in.Estimate.Subject == "" || in.Estimate.Subject == spec.Unknown,
		SubjectIsValidObject: spec.IsValidObject(in.Estimate.Subject),
		TargetSubjectSym:     syms.encode(in.TargetSubject),
		ObjectSym:            syms.encode(in.Estimate.Object),
		ObjectIsUnknown:      in.Estimate.Object == "" || in.Estimate.Object == spec.Unknown,
		EstIsResolved:        in.Estimate.Status == spec.StatusResolved,
		EstSourceRefs:        estRefs,
		LegacyPosition:       makeBoundedText(in.LegacyPosition),
		FieldInputs:          fieldInputs,
		ObsNodes:             obsNodes,
		PeerChals:            peerNodes,
		ValidIdSyms:          depthw5.F5Set[uint32]{Items: validIDItems},
	}
	return evalIn, syms, nil
}

func decodeObsTraces(
	in Input,
	obsByID map[string]spec.Observation,
	obsValErr map[string]error,
	syms *symTable,
	raw []depthw5.ObsTraceOut,
) []ObservationTrace {
	out := make([]ObservationTrace, 0, len(raw))
	for _, r := range raw {
		id := syms.decode(r.Sym)
		ot := ObservationTrace{
			ID:                       id,
			Present:                  r.Present,
			DerivedRoots:             syms.decodeSlice(r.DerivedRoots),
			ParentIDs:                []string{},
			MissingParents:           syms.decodeSlice(r.MissingParents),
			CyclePath:                syms.decodeSlice(r.CyclePath),
			TransformLineage:         []string{},
			ResolvedTransforms:       syms.decodeSlice(r.ResolvedTransforms),
			Status:                   decodeObsStatus(r.StatusCode),
			EffectiveStatus:          decodeObsStatus(r.EffectiveStatusCode),
			Depth:                    int(r.Depth),
			LineageValid:             r.LineageValid,
			FrameCompatibleHoriz:     r.FrameCompatibleHoriz,
			FrameCompatibleVert:      r.FrameCompatibleVert,
			FrameConsistentHoriz:     r.FrameConsistentHoriz,
			FrameConsistentVert:      r.FrameConsistentVert,
			SubjectMatches:           r.SubjectMatches,
			HorizFlipped:             r.HorizFlipped,
			VertFlipped:              r.VertFlipped,
			MixedHorizTransformState: r.MixedHoriz,
			MixedVertTransformState:  r.MixedVert,
		}
		if obs, ok := obsByID[id]; ok {
			ot.EpisodeID = obs.EpisodeID
			ot.SourceRoot = obs.SourceRoot
			ot.ParentIDs = nonNilStrings(obs.ParentIDs)
			ot.TransformLineage = nonNilStrings(obs.TransformLineage)
			ot.CoordinateFrame = obs.CoordinateFrame
			ot.AcquisitionTime = obs.AcquisitionTime
			ot.ExpiryTime = obs.ExpiryTime
			ot.Turn = obs.Turn
			ot.Dependencies = obs.Dependencies
			ot.SubjectRecorded = in.ObservationSubjects[obs.ID]
		}
		ot.LineageError = formatLineageErrors(in, obsByID, obsValErr, syms, r.ErrItems, ot.DerivedRoots)
		if ot.LineageValid && ot.Present {
			if specRoots, err := spec.DerivedRoots(in.Observations, id); err != nil {
				ot.LineageValid = false
				ot.LineageError = appendErr(ot.LineageError, err.Error())
			} else {
				ot.DerivedRoots = specRoots
			}
		}
		out = append(out, ot)
	}
	return out
}

func decodeFieldTraces(
	in Input,
	obsByID map[string]spec.Observation,
	obsValErr map[string]error,
	syms *symTable,
	raw []depthw5.FieldTraceOut,
	checkTime int64,
) []FieldTrace {
	out := make([]FieldTrace, 0, len(raw))
	for _, r := range raw {
		field := fromW5Field(r.Field)
		ft := FieldTrace{
			Field:           field,
			Value:           estimateFieldValue(in.Estimate, field),
			Unknown:         r.IsUnknown,
			MarkedUnknown:   r.MarkedUnknown,
			ReasonCode:      fromW5Reason(r.ReasonCode),
			Supported:       r.Supported,
			AxisValid:       r.AxisValid,
			FrameCompatible: r.FrameCompatible,
			SubjectValid:    r.SubjectValid,
			SupportingRefs:  syms.decodeSlice(r.SupportingRefs),
			ConflictingRefs: syms.decodeSlice(r.ConflictingRefs),
			MissingRefs:     syms.decodeSlice(r.MissingRefs),
			Roots:           syms.decodeSlice(r.Roots),
			TransformChain:  syms.decodeSlice(r.TransformChain),
			PeerChallengeID: syms.decode(r.PeerChalIdSym),
			ProposedValue:   syms.decode(r.ProposedValSym),
		}
		ft.Detail = formatFieldDetail(in, obsByID, obsValErr, syms, r, ft, checkTime)
		out = append(out, ft)
	}
	return out
}

func formatLineageErrors(
	in Input,
	obsByID map[string]spec.Observation,
	obsValErr map[string]error,
	syms *symTable,
	items []depthw5.LineageErrItem,
	derivedRoots []string,
) string {
	var msg string
	for _, it := range items {
		obsID := syms.decode(it.ObsSym)
		arg := syms.decode(it.ArgSym)
		var part string
		switch it.KindCode {
		case 1:
			part = fmt.Sprintf("invalid observation status %q", obsByID[obsID].Status)
		case 2:
			if err := obsValErr[obsID]; err != nil {
				part = err.Error()
			}
		case 3:
			part = fmt.Sprintf("episode mismatch %q != %q", arg, in.Estimate.EpisodeID)
		case 4:
			part = "empty transform_lineage"
		case 5:
			part = "missing source_root"
		case 6:
			part = fmt.Sprintf("missing parent %q", arg)
		case 7:
			part = fmt.Sprintf("%s: %s", spec.ErrLineageCycle, strings.Join(syms.decodeSlice(it.CyclePath), " -> "))
		case 8:
			part = fmt.Sprintf("parent %q is missing (%s)", arg, spec.ObsMissing)
		case 9:
			part = fmt.Sprintf("%s: observation %q root %q not in parent roots %v", spec.ErrRootMismatch, obsID, arg, derivedRoots)
		case 10:
			if obsID == "" {
				part = "empty observation reference id"
			} else {
				part = fmt.Sprintf("observation %q not found", obsID)
			}
		}
		msg = appendErr(msg, part)
	}
	return msg
}

func formatFieldDetail(
	in Input,
	obsByID map[string]spec.Observation,
	obsValErr map[string]error,
	syms *symTable,
	r depthw5.FieldTraceOut,
	ft FieldTrace,
	checkTime int64,
) string {
	switch r.DetailCode {
	case 1:
		return formatSubjectErr(in, r.SubjectCheckCode)
	case 2:
		return formatAxisErr(in, ft.Value, r.AxisCheckCode)
	case 3:
		return "estimate has no source_refs"
	case 4:
		return fmt.Sprintf("direct source_ref unavailable (%s)", spec.ObsMissing)
	case 5:
		return formatLineageErrors(in, obsByID, obsValErr, syms, r.LineageErrs, ft.Roots)
	case 6:
		return fmt.Sprintf("observation expired at check time %d (%s)", checkTime, spec.ObsExpired)
	case 7:
		return fmt.Sprintf("observation subject mismatch against %q", in.Estimate.Subject)
	case 8:
		return fmt.Sprintf("estimate field %q is unknown", ft.Field)
	case 9:
		return fmt.Sprintf("coordinate frame or transform incompatible with main_camera on %s", ft.Field)
	case 10:
		return fmt.Sprintf("traced %s=%q to roots %v", ft.Field, ft.Value, ft.Roots)
	case 11:
		return fmt.Sprintf("peer challenge %q invalid proposed value %q for %s", ft.PeerChallengeID, ft.ProposedValue, ft.Field)
	case 12:
		return fmt.Sprintf("peer challenge %q has no supporting_refs", ft.PeerChallengeID)
	case 13:
		return fmt.Sprintf("peer repair ref unavailable (%s)", spec.ObsMissing)
	case 14:
		return fmt.Sprintf("peer repair ref expired at check time %d", checkTime)
	case 15:
		return "peer repair subject mismatch"
	case 16:
		return fmt.Sprintf("peer repair %q failed frame/alignment verification", ft.PeerChallengeID)
	case 17:
		return fmt.Sprintf("verified peer repair %s=%q via %s (roots %v)", ft.Field, ft.ProposedValue, ft.PeerChallengeID, ft.Roots)
	default:
		return ""
	}
}

func formatSubjectErr(in Input, code uint8) string {
	switch code {
	case 1:
		return "estimate subject is unknown"
	case 2:
		return fmt.Sprintf("estimate subject %q != target subject %q", in.Estimate.Subject, in.TargetSubject)
	case 3:
		return fmt.Sprintf("estimate object %q contradicts subject %q", in.Estimate.Object, in.Estimate.Subject)
	default:
		return ""
	}
}

func formatAxisErr(in Input, val string, code uint8) string {
	switch code {
	case 1:
		return fmt.Sprintf("invalid legacy position %q", in.LegacyPosition)
	case 2:
		return fmt.Sprintf("cross-axis vertical token %q in horizontal field", val)
	case 3:
		return fmt.Sprintf("invalid horizontal token %q", val)
	case 4:
		return fmt.Sprintf("horizontal %q contradicts legacy position %q", val, in.LegacyPosition)
	case 5:
		return fmt.Sprintf("cross-axis horizontal token %q in vertical field", val)
	case 6:
		return fmt.Sprintf("invalid vertical token %q", val)
	case 7:
		return fmt.Sprintf("vertical %q contradicts legacy position %q", val, in.LegacyPosition)
	default:
		return ""
	}
}

func encodeReviewMode(m spec.ReviewMode) uint8 {
	switch m {
	case "":
		return 0
	case spec.ReviewPrivate:
		return 1
	case spec.ReviewOverlapping:
		return 2
	default:
		return 4
	}
}

func encodeObsStatus(s spec.ObservationStatus) uint8 {
	switch s {
	case spec.ObsAvailable:
		return 1
	case spec.ObsMissing:
		return 2
	case spec.ObsExpired:
		return 3
	default:
		return 0
	}
}

func decodeObsStatus(c uint8) spec.ObservationStatus {
	switch c {
	case 1:
		return spec.ObsAvailable
	case 3:
		return spec.ObsExpired
	default:
		return spec.ObsMissing
	}
}

func toW5Field(f spec.EstimateField) depthw5.FieldKind {
	switch f {
	case spec.FieldObject:
		return depthw5.FieldKind_FieldObject()
	case spec.FieldColor:
		return depthw5.FieldKind_FieldColor()
	case spec.FieldHorizontal:
		return depthw5.FieldKind_FieldHorizontal()
	case spec.FieldVertical:
		return depthw5.FieldKind_FieldVertical()
	case spec.FieldAction:
		return depthw5.FieldKind_FieldAction()
	default:
		return depthw5.FieldKind_FieldInvalid()
	}
}

func fromW5Field(f depthw5.FieldKind) spec.EstimateField {
	switch f.Tag {
	case "FieldObject":
		return spec.FieldObject
	case "FieldColor":
		return spec.FieldColor
	case "FieldHorizontal":
		return spec.FieldHorizontal
	case "FieldVertical":
		return spec.FieldVertical
	case "FieldAction":
		return spec.FieldAction
	default:
		return ""
	}
}

func toW5Frame(frame string) depthw5.FrameKind {
	switch frame {
	case "unknown":
		return depthw5.FrameKind_FrameUnknown()
	case "main_camera":
		return depthw5.FrameKind_FrameMainCamera()
	case "alternate_camera":
		return depthw5.FrameKind_FrameAlternateCamera()
	case "mirrored_horizontal":
		return depthw5.FrameKind_FrameMirroredHorizontal()
	case "mirrored_vertical":
		return depthw5.FrameKind_FrameMirroredVertical()
	case "rotated_180":
		return depthw5.FrameKind_FrameRotated180()
	case "world":
		return depthw5.FrameKind_FrameWorld()
	default:
		return depthw5.FrameKind_FrameInvalid()
	}
}

func toW5Reason(r spec.ChallengeReason) depthw5.ReasonKind {
	switch r {
	case "":
		return depthw5.ReasonKind_ReasonNone()
	case spec.ReasonLineageBreak:
		return depthw5.ReasonKind_ReasonLineageBreak()
	case spec.ReasonMissingDependency:
		return depthw5.ReasonKind_ReasonMissingDependency()
	case spec.ReasonStaleReference:
		return depthw5.ReasonKind_ReasonStaleReference()
	case spec.ReasonSubjectMismatch:
		return depthw5.ReasonKind_ReasonSubjectMismatch()
	case spec.ReasonAxisMismatch:
		return depthw5.ReasonKind_ReasonAxisMismatch()
	case spec.ReasonCorroboratedDepth:
		return depthw5.ReasonKind_ReasonCorroboratedDepth()
	case spec.ReasonMirroredFrame:
		return depthw5.ReasonKind_ReasonMirroredFrame()
	default:
		return depthw5.ReasonKind_ReasonOther()
	}
}

func fromW5Reason(r depthw5.ReasonKind) spec.ChallengeReason {
	switch r.Tag {
	case "ReasonLineageBreak":
		return spec.ReasonLineageBreak
	case "ReasonMissingDependency":
		return spec.ReasonMissingDependency
	case "ReasonStaleReference":
		return spec.ReasonStaleReference
	case "ReasonSubjectMismatch":
		return spec.ReasonSubjectMismatch
	case "ReasonAxisMismatch":
		return spec.ReasonAxisMismatch
	case "ReasonCorroboratedDepth":
		return spec.ReasonCorroboratedDepth
	case "ReasonMirroredFrame":
		return spec.ReasonMirroredFrame
	default:
		return ""
	}
}
