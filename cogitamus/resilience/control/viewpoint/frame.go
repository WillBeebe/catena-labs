// Package viewpoint implements Pkg 02 360° Viewpoint Switch C for Cogitamus
// resilient intelligence (resilience-v1).
//
// Switch C constructs rival coordinate, referent, and causal-order explanations
// using spec.Observation.CoordinateFrame, TransformLineage, and fari helpers
// (ReflectHorizontal, ReflectVertical, AlignHorizontalToMain, AlignVerticalToMain).
// It accepts reflection or order reconciliation only when explicit discriminating
// metadata and verified independent lineage exist, and fails closed on
// shared-origin echoes, missing/expired alternates, referent shifts, or
// ambiguous metadata without cross-axis leakage or fabricating sources.
//
// This package is strictly worker-facing: it imports only the Go standard
// library, lab/resilience/spec, lab/resilience/fari, and its internal Fari 5
// package viewpointw5, never imports lab/resilience/sealed or sibling control/*
// packages, and uses no global RNG.
package viewpoint

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/viewpoint/internal/viewpointw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/fari"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

// FrameDiagnostics captures coordinate-frame, TransformLineage, temporal-order,
// and physical-root verification diagnostics for one traced observation.
type FrameDiagnostics struct {
	ObservationID      string                 `json:"observation_id"`
	Present            bool                   `json:"present"`
	EpisodeID          string                 `json:"episode_id,omitempty"`
	Turn               int                    `json:"turn"`
	AcquisitionTime    int64                  `json:"acquisition_time"`
	ExpiryTime         int64                  `json:"expiry_time"`
	SourceRoot         string                 `json:"source_root,omitempty"`
	DerivedRoots       []string               `json:"derived_roots"`
	ParentIDs          []string               `json:"parent_ids"`
	TransformLineage   []string               `json:"transform_lineage"`
	ResolvedTransforms []string               `json:"resolved_transforms"`
	CoordinateFrame    fari.CoordinateFrame   `json:"coordinate_frame"`
	HorizMirrored      bool                   `json:"horiz_mirrored"`
	VertMirrored       bool                   `json:"vert_mirrored"`
	OrderReversed      bool                   `json:"order_reversed"`
	CausalTimeInverted bool                   `json:"causal_time_inverted"`
	ExplicitMirrorStep bool                   `json:"explicit_mirror_step"`
	ExplicitOrderStep  bool                   `json:"explicit_order_step"`
	FrameConsistent    bool                   `json:"frame_consistent"`
	MixedAxisConflict  bool                   `json:"mixed_axis_conflict"`
	AmbiguousMetadata  bool                   `json:"ambiguous_metadata"`
	Status             spec.ObservationStatus `json:"status"`
	EffectiveStatus    spec.ObservationStatus `json:"effective_status"`
	LineageValid       bool                   `json:"lineage_valid"`
	LineageError       string                 `json:"lineage_error,omitempty"`
}

// VerifyTransformLineage traces id through observations at evalTime and verifies
// CoordinateFrame vs TransformLineage consistency, expiry, and physical roots.
func VerifyTransformLineage(observations []spec.Observation, id string, evalTime int64) (FrameDiagnostics, error) {
	if evalTime < 0 {
		return FrameDiagnostics{}, fmt.Errorf("%w: negative evaluation_time %d", spec.ErrInvalidContract, evalTime)
	}
	obsByID, err := indexObservations(observations)
	if err != nil {
		return FrameDiagnostics{}, err
	}
	tr := newFrameTracer(observations, obsByID, evalTime, "", false)
	return tr.trace(id), nil
}

func indexObservations(observations []spec.Observation) (map[string]spec.Observation, error) {
	obsByID := make(map[string]spec.Observation, len(observations))
	for _, obs := range observations {
		if !spec.IsValidID(obs.ID) {
			return nil, fmt.Errorf("%w: invalid observation id %q", spec.ErrInvalidID, obs.ID)
		}
		if _, dup := obsByID[obs.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate observation id %q", spec.ErrInvalidContract, obs.ID)
		}
		obsByID[obs.ID] = obs
	}
	return obsByID, nil
}

const (
	visitUnvisited = 0
	visitActive    = 1
	visitDone      = 2
)

type frameTracer struct {
	observations           []spec.Observation
	obsByID                map[string]spec.Observation
	evalTime               int64
	episodeID              string
	requireExplicitMirrors bool
	state                  map[string]int
	diags                  map[string]FrameDiagnostics
	ancestors              map[string]map[string]struct{}
	stack                  []string
}

func newFrameTracer(
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	evalTime int64,
	episodeID string,
	requireExplicitMirrors bool,
) *frameTracer {
	return &frameTracer{
		observations:           observations,
		obsByID:                obsByID,
		evalTime:               evalTime,
		episodeID:              episodeID,
		requireExplicitMirrors: requireExplicitMirrors,
		state:                  make(map[string]int, len(obsByID)),
		diags:                  make(map[string]FrameDiagnostics, len(obsByID)),
		ancestors:              make(map[string]map[string]struct{}, len(obsByID)),
	}
}

func encodeObsStatus(s spec.ObservationStatus) uint8 {
	switch s {
	case spec.ObsAvailable:
		return 0
	case spec.ObsMissing:
		return 1
	case spec.ObsExpired:
		return 2
	default:
		return 255
	}
}

func encodeFrameCode(f fari.CoordinateFrame) uint8 {
	if !f.Valid() {
		return 255
	}
	return fari.EncodeFrame(string(f))
}

func decodeFrameCode(code uint8) fari.CoordinateFrame {
	if code > 6 {
		return fari.FrameUnknown
	}
	return fari.CoordinateFrame(fari.DecodeFrame(code))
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

func encodeTransformStep(raw string) viewpointw5.TransformStepInput {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return viewpointw5.TransformStepInput{IsEmpty: true, ValidUtf8: true}
	}
	validUTF8 := utf8.ValidString(trimmed)
	if !validUTF8 {
		return viewpointw5.TransformStepInput{IsEmpty: false, TooLong: len(trimmed) > 64, ValidUtf8: false}
	}
	lower := strings.ToLower(trimmed)
	if len(lower) > 64 || !utf8.ValidString(lower) {
		return viewpointw5.TransformStepInput{IsEmpty: false, TooLong: len(lower) > 64, ValidUtf8: utf8.ValidString(lower)}
	}
	return viewpointw5.TransformStepInput{
		Text:      lower,
		IsEmpty:   false,
		TooLong:   false,
		ValidUtf8: true,
	}
}

func encodeTransformSteps(steps []string) []viewpointw5.TransformStepInput {
	out := make([]viewpointw5.TransformStepInput, len(steps))
	for i, s := range steps {
		out[i] = encodeTransformStep(s)
	}
	return out
}

func applyTransformStepsChunked(steps []string, initSt viewpointw5.TransformState) (viewpointw5.TransformState, error) {
	st := initSt
	for start := 0; start < len(steps); start += 64 {
		end := min(start+64, len(steps))
		next, err := viewpointw5.TryApplyTransformSteps(encodeTransformSteps(steps[start:end]), st)
		if err != nil {
			return viewpointw5.TransformState{}, err
		}
		st = next
	}
	return st, nil
}

func (t *frameTracer) trace(id string) FrameDiagnostics {
	if id == "" {
		return FrameDiagnostics{
			ObservationID:      "",
			Present:            false,
			DerivedRoots:       []string{},
			ParentIDs:          []string{},
			TransformLineage:   []string{},
			ResolvedTransforms: []string{},
			CoordinateFrame:    fari.FrameUnknown,
			AmbiguousMetadata:  true,
			Status:             spec.ObsMissing,
			EffectiveStatus:    spec.ObsMissing,
			LineageValid:       false,
			LineageError:       "empty observation reference",
		}
	}

	switch t.state[id] {
	case visitDone:
		return t.diags[id]
	case visitActive:
		cycle := extractCycle(t.stack, id)
		return FrameDiagnostics{
			ObservationID:      id,
			Present:            true,
			DerivedRoots:       []string{},
			ParentIDs:          []string{},
			TransformLineage:   []string{},
			ResolvedTransforms: []string{},
			CoordinateFrame:    fari.FrameUnknown,
			AmbiguousMetadata:  true,
			Status:             spec.ObsAvailable,
			EffectiveStatus:    spec.ObsAvailable,
			LineageValid:       false,
			LineageError:       fmt.Sprintf("%s: %s", spec.ErrLineageCycle, strings.Join(cycle, " -> ")),
		}
	}

	obs, ok := t.obsByID[id]
	if !ok {
		fd := FrameDiagnostics{
			ObservationID:      id,
			Present:            false,
			DerivedRoots:       []string{},
			ParentIDs:          []string{},
			TransformLineage:   []string{},
			ResolvedTransforms: []string{},
			CoordinateFrame:    fari.FrameUnknown,
			AmbiguousMetadata:  true,
			Status:             spec.ObsMissing,
			EffectiveStatus:    spec.ObsMissing,
			LineageValid:       false,
			LineageError:       fmt.Sprintf("observation %q not found", id),
		}
		t.state[id] = visitDone
		t.diags[id] = fd
		return fd
	}

	t.state[id] = visitActive
	t.stack = append(t.stack, id)

	frame := fari.CoordinateFrame(obs.CoordinateFrame)
	if !frame.Valid() {
		frame = fari.FrameUnknown
	}
	fd := FrameDiagnostics{
		ObservationID:      obs.ID,
		Present:            true,
		EpisodeID:          obs.EpisodeID,
		Turn:               obs.Turn,
		AcquisitionTime:    obs.AcquisitionTime,
		ExpiryTime:         obs.ExpiryTime,
		SourceRoot:         obs.SourceRoot,
		DerivedRoots:       []string{},
		ParentIDs:          nonNilStrings(obs.ParentIDs),
		TransformLineage:   nonNilStrings(obs.TransformLineage),
		ResolvedTransforms: []string{},
		CoordinateFrame:    frame,
		Status:             obs.Status,
		EffectiveStatus:    obs.Status,
		LineageValid:       true,
	}

	if !fd.Status.Valid() {
		fd.Status = spec.ObsMissing
		fd.EffectiveStatus = spec.ObsMissing
		fd.LineageValid = false
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("invalid status %q", obs.Status))
	}
	if err := obs.Validate(); err != nil {
		fd.LineageValid = false
		fd.LineageError = appendDetail(fd.LineageError, err.Error())
	}
	if t.episodeID != "" && obs.EpisodeID != t.episodeID {
		fd.LineageValid = false
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("episode mismatch %q != %q", obs.EpisodeID, t.episodeID))
	}
	if len(obs.TransformLineage) == 0 {
		fd.AmbiguousMetadata = true
		fd.LineageError = appendDetail(fd.LineageError, "empty transform_lineage")
	}
	if frame == fari.FrameUnknown {
		fd.AmbiguousMetadata = true
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("unknown or unsupported coordinate_frame %q", obs.CoordinateFrame))
	}

	ancSet := map[string]struct{}{obs.ID: {}}
	if len(obs.ParentIDs) == 0 {
		if obs.SourceRoot != "" {
			fd.DerivedRoots = []string{obs.SourceRoot}
		} else {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, "missing source_root")
		}
		fd.ResolvedTransforms = nonNilStrings(obs.TransformLineage)
		var evalRes viewpointw5.FrameEvalResult
		var evalErr error
		if len(obs.TransformLineage) <= 64 {
			evalRes, evalErr = viewpointw5.TryEvalRootFrame(viewpointw5.RootFrameEvalInput{
				Frame:                  encodeFrameCode(frame),
				HasSteps:               len(obs.TransformLineage) > 0,
				RequireExplicitMirrors: t.requireExplicitMirrors,
				StatusCode:             encodeObsStatus(fd.Status),
				AcqTime:                obs.AcquisitionTime,
				ExpiryTime:             obs.ExpiryTime,
				EvalTime:               t.evalTime,
				Steps:                  encodeTransformSteps(obs.TransformLineage),
			})
		} else {
			st, stErr := applyTransformStepsChunked(obs.TransformLineage, viewpointw5.TransformState{})
			if stErr != nil {
				evalErr = stErr
			} else {
				evalRes, evalErr = finalizeChunkedRootFrame(st, frame, t.requireExplicitMirrors, fd.Status, obs.AcquisitionTime, obs.ExpiryTime, t.evalTime)
			}
		}
		if evalErr != nil {
			fd.LineageValid = false
			fd.AmbiguousMetadata = true
			fd.FrameConsistent = false
			fd.LineageError = appendDetail(fd.LineageError, evalErr.Error())
		} else {
			applyFrameEvalToDiag(&fd, evalRes, frame)
		}
	} else {
		fd, ancSet = t.traceDerived(obs, fd, frame, ancSet)
	}

	if fd.LineageValid {
		roots, err := spec.DerivedRoots(t.observations, obs.ID)
		if err != nil {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, err.Error())
		} else {
			fd.DerivedRoots = roots
		}
	}

	t.stack = t.stack[:len(t.stack)-1]
	t.state[id] = visitDone
	t.diags[id] = fd
	t.ancestors[id] = ancSet
	return fd
}

func finalizeChunkedRootFrame(st viewpointw5.TransformState, frame fari.CoordinateFrame, reqExplicit bool, status spec.ObservationStatus, acq, exp, evalT int64) (viewpointw5.FrameEvalResult, error) {
	var synth []string
	if st.Ambiguous {
		synth = append(synth, "ambiguous")
	}
	if st.ExplicitMirror {
		if st.HFlip && st.VFlip {
			synth = append(synth, "rotate_180")
		} else if st.HFlip {
			synth = append(synth, "mirror_horizontal")
		} else if st.VFlip {
			synth = append(synth, "mirror_vertical")
		} else {
			synth = append(synth, "align_to_main")
		}
	}
	if st.ExplicitOrder {
		if st.OrderReversed {
			synth = append(synth, "reverse_order")
		} else {
			synth = append(synth, "restore_order")
		}
	}
	if len(synth) == 0 {
		synth = []string{"capture"}
	}
	return viewpointw5.TryEvalRootFrame(viewpointw5.RootFrameEvalInput{
		Frame:                  encodeFrameCode(frame),
		HasSteps:               true,
		RequireExplicitMirrors: reqExplicit,
		StatusCode:             encodeObsStatus(status),
		AcqTime:                acq,
		ExpiryTime:             exp,
		EvalTime:               evalT,
		Steps:                  encodeTransformSteps(synth),
	})
}

func applyFrameEvalToDiag(fd *FrameDiagnostics, ev viewpointw5.FrameEvalResult, frame fari.CoordinateFrame) {
	if ev.EffectiveExpired && fd.Status == spec.ObsAvailable {
		fd.EffectiveStatus = spec.ObsExpired
	}
	fd.HorizMirrored = ev.HorizMirrored
	fd.VertMirrored = ev.VertMirrored
	fd.OrderReversed = fd.OrderReversed || ev.OrderReversed
	fd.ExplicitMirrorStep = ev.ExplicitMirror
	fd.ExplicitOrderStep = ev.ExplicitOrder
	fd.FrameConsistent = ev.FrameConsistent
	fd.MixedAxisConflict = fd.MixedAxisConflict || ev.MixedAxisConflict
	fd.AmbiguousMetadata = fd.AmbiguousMetadata || ev.AmbiguousMetadata
	switch ev.ErrCode {
	case 1:
		fd.LineageError = appendDetail(fd.LineageError, "ambiguous transform_lineage step")
	case 2:
		fd.LineageError = appendDetail(fd.LineageError, "mirrored coordinate_frame lacks explicit mirror step in transform_lineage")
	case 3:
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("transform_lineage (h=%v,v=%v) contradicts coordinate_frame %q", ev.HorizMirrored, ev.VertMirrored, frame))
	case 4:
		fd.LineageError = appendDetail(fd.LineageError, "mixed parent coordinate frames without alignment")
	case 5:
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("derived transform_lineage (h=%v,v=%v) contradicts coordinate_frame %q", ev.HorizMirrored, ev.VertMirrored, frame))
	}
}

func (t *frameTracer) traceDerived(
	obs spec.Observation,
	fd FrameDiagnostics,
	frame fari.CoordinateFrame,
	ancSet map[string]struct{},
) (FrameDiagnostics, map[string]struct{}) {
	rootSet := make(map[string]struct{})
	var mergedTransforms []string
	parentSummary := viewpointw5.DerivedParentSummary{
		ParentAllH:   true,
		ParentAllV:   true,
		ParentAllRev: true,
	}
	parentExpired := false

	for _, pid := range obs.ParentIDs {
		pt := t.trace(pid)
		for anc := range t.ancestors[pid] {
			ancSet[anc] = struct{}{}
		}
		if !pt.Present || pt.Status == spec.ObsMissing || pt.EffectiveStatus == spec.ObsMissing {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("missing parent %q", pid))
			continue
		}
		if !pt.LineageValid {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, pt.LineageError)
		}
		if pt.EffectiveStatus == spec.ObsExpired {
			parentExpired = true
		}
		if pt.AmbiguousMetadata {
			parentSummary.InheritedAmbiguous = true
		}
		if pt.MixedAxisConflict {
			parentSummary.InheritedMixedAxis = true
		}
		if pt.OrderReversed {
			parentSummary.ParentAnyRev = true
		} else {
			parentSummary.ParentAllRev = false
		}
		if pt.CausalTimeInverted {
			fd.CausalTimeInverted = true
		}
		if pt.AcquisitionTime > obs.AcquisitionTime || (pt.Turn > 0 && obs.Turn > 0 && pt.Turn > obs.Turn) {
			parentSummary.InheritedOrderReversed = true
			fd.CausalTimeInverted = true
		}
		for _, r := range pt.DerivedRoots {
			rootSet[r] = struct{}{}
		}
		mergedTransforms = appendUniqueOrder(mergedTransforms, pt.ResolvedTransforms)

		parentSummary.HasValidParent = true
		if pt.ExplicitMirrorStep {
			parentSummary.ParentExplicitMirror = true
		}
		if pt.ExplicitOrderStep {
			parentSummary.ParentExplicitOrder = true
		}
		if pt.HorizMirrored {
			parentSummary.ParentAnyH = true
		} else {
			parentSummary.ParentAllH = false
		}
		if pt.VertMirrored {
			parentSummary.ParentAnyV = true
		} else {
			parentSummary.ParentAllV = false
		}
	}

	fd.DerivedRoots = sortedSetKeys(rootSet)
	fd.ResolvedTransforms = appendUniqueOrder(mergedTransforms, obs.TransformLineage)
	if obs.SourceRoot == "" {
		fd.LineageValid = false
		fd.LineageError = appendDetail(fd.LineageError, "missing source_root")
	} else if len(fd.DerivedRoots) > 0 {
		if _, ok := rootSet[obs.SourceRoot]; !ok {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("%s: root %q not inherited", spec.ErrRootMismatch, obs.SourceRoot))
		}
	}

	stepsIn := obs.TransformLineage
	if len(stepsIn) > 64 {
		fd.LineageValid = false
		fd.AmbiguousMetadata = true
		fd.FrameConsistent = false
		fd.LineageError = appendDetail(fd.LineageError, "transform_lineage exceeds 64 steps")
		return fd, ancSet
	}

	ev, err := viewpointw5.TryEvalDerivedFrame(viewpointw5.DerivedFrameEvalInput{
		Frame:         encodeFrameCode(frame),
		HasSteps:      len(stepsIn) > 0,
		StatusCode:    encodeObsStatus(fd.Status),
		AcqTime:       obs.AcquisitionTime,
		ExpiryTime:    obs.ExpiryTime,
		EvalTime:      t.evalTime,
		ParentExpired: parentExpired,
		Parents:       parentSummary,
		Steps:         encodeTransformSteps(stepsIn),
	})
	if err != nil {
		fd.LineageValid = false
		fd.AmbiguousMetadata = true
		fd.FrameConsistent = false
		fd.LineageError = appendDetail(fd.LineageError, err.Error())
		return fd, ancSet
	}
	applyFrameEvalToDiag(&fd, ev, frame)
	return fd, ancSet
}

type refAssessment struct {
	usableRefs         []string
	missingRefs        []string
	expiredRefs        []string
	brokenRefs         []string
	ambiguousRefs      []string
	knownBadRefs       []string
	roots              []string
	frame              fari.CoordinateFrame
	frameValid         bool
	explicitMetadata   bool
	explicitMirror     bool
	explicitOrder      bool
	orderReversed      bool
	causalTimeInverted bool
	mixedAxisConflict  bool
	detail             string
}

func assessEstimateRefs(
	tr *frameTracer,
	refs []string,
	turn int,
	peerBadRefs map[string]spec.ChallengeReason,
) refAssessment {
	sorted := sortedUniqueStrings(refs)
	out := refAssessment{frame: fari.FrameUnknown}
	if len(sorted) == 0 {
		out.detail = "estimate has no source_refs"
		return out
	}
	if len(sorted) > 64 {
		out.detail = "source_refs exceeds bounded capacity 64"
		out.ambiguousRefs = sorted
		out.knownBadRefs = sorted
		return out
	}

	diags := make([]FrameDiagnostics, len(sorted))
	f5Items := make([]viewpointw5.TracedRefInput, len(sorted))
	for i, id := range sorted {
		fd := tr.trace(id)
		diags[i] = fd
		var peerBad uint8
		if reason, compromised := peerBadRefs[id]; compromised {
			peerBad = fari.EncodeReason(string(reason))
		}
		f5Items[i] = viewpointw5.TracedRefInput{
			Present:             fd.Present,
			StatusCode:          encodeObsStatus(fd.Status),
			EffectiveStatusCode: encodeObsStatus(fd.EffectiveStatus),
			LineageValid:        fd.LineageValid,
			PeerBadReason:       peerBad,
			AmbiguousMetadata:   fd.AmbiguousMetadata,
			FrameConsistent:     fd.FrameConsistent,
			MixedAxisConflict:   fd.MixedAxisConflict,
			Frame:               encodeFrameCode(fd.CoordinateFrame),
			ObsTurn:             int64(fd.Turn),
			ExplicitMirror:      fd.ExplicitMirrorStep,
			ExplicitOrder:       fd.ExplicitOrderStep,
			OrderReversed:       fd.OrderReversed,
			CausalTimeInverted:  fd.CausalTimeInverted,
		}
	}

	res, err := viewpointw5.TryAssessRefs(f5Items, int64(turn))
	if err != nil {
		out.detail = fmt.Sprintf("ref assessment error: %v", err)
		out.ambiguousRefs = sorted
		out.knownBadRefs = sorted
		return out
	}
	if !res.Ok {
		out.detail = "ref assessment capacity overflow"
		out.ambiguousRefs = sorted
		out.knownBadRefs = sorted
		return out
	}
	sum := res.Val

	rootSet := make(map[string]struct{})
	for i, id := range sorted {
		fd := diags[i]
		bkt := sum.Buckets[i]
		if sum.KnownBadFlags[i] {
			out.knownBadRefs = append(out.knownBadRefs, id)
		}
		switch bkt {
		case 0:
			if sum.TurnExceededFlags[i] {
				out.detail = appendDetail(out.detail, fmt.Sprintf("observation %q turn %d exceeds estimate turn %d", id, fd.Turn, turn))
			}
			for _, r := range fd.DerivedRoots {
				rootSet[r] = struct{}{}
			}
			out.usableRefs = append(out.usableRefs, id)
		case 1:
			out.missingRefs = append(out.missingRefs, id)
			if reason, ok := peerBadRefs[id]; ok {
				out.detail = appendDetail(out.detail, fmt.Sprintf("peer challenge flagged %q (%s)", id, reason))
			}
		case 2:
			out.expiredRefs = append(out.expiredRefs, id)
			if reason, ok := peerBadRefs[id]; ok && fd.EffectiveStatus != spec.ObsExpired && fd.Status != spec.ObsExpired {
				out.detail = appendDetail(out.detail, fmt.Sprintf("peer challenge flagged %q (%s)", id, reason))
			} else {
				out.detail = appendDetail(out.detail, fmt.Sprintf("observation %q expired", id))
			}
		case 3:
			out.brokenRefs = append(out.brokenRefs, id)
			if !fd.LineageValid {
				out.detail = appendDetail(out.detail, fd.LineageError)
			} else if reason, ok := peerBadRefs[id]; ok {
				out.detail = appendDetail(out.detail, fmt.Sprintf("peer challenge flagged %q (%s)", id, reason))
			}
		case 4:
			out.ambiguousRefs = append(out.ambiguousRefs, id)
			if reason, ok := peerBadRefs[id]; ok {
				out.detail = appendDetail(out.detail, fmt.Sprintf("peer challenge flagged %q (%s)", id, reason))
			} else {
				out.detail = appendDetail(out.detail, fd.LineageError)
			}
		}
	}

	out.roots = sortedSetKeys(rootSet)
	out.frame = decodeFrameCode(sum.Frame)
	out.explicitMirror = sum.ExplicitMirror
	out.explicitOrder = sum.ExplicitOrder
	out.orderReversed = sum.OrderReversed
	out.causalTimeInverted = sum.CausalTimeInverted
	out.mixedAxisConflict = sum.MixedAxisConflict
	if sum.MixedFrames {
		out.detail = appendDetail(out.detail, "source_refs mix incompatible coordinate frames")
		out.ambiguousRefs = sortedUniqueStrings(append(out.ambiguousRefs, out.usableRefs...))
		out.knownBadRefs = sortedUniqueStrings(append(out.knownBadRefs, out.usableRefs...))
	}
	out.frameValid = sum.FrameValid
	out.explicitMetadata = sum.ExplicitMetadata
	return out
}

// areLineagesIndependent checks whether primRefs and altRefs derive from
// strictly disjoint physical roots, ancestor DAGs, devices, services,
// shared_with links, upstream descriptions, and model+prompt pipelines.
func areLineagesIndependent(
	tr *frameTracer,
	primRefs, altRefs []string,
	strictDeps bool,
) (independent bool, sharedOrigin bool, reason string) {
	if len(primRefs) == 0 || len(altRefs) == 0 {
		return false, false, "missing observation references for independence check"
	}

	pFeat := collectGroupFeatures(tr, primRefs)
	aFeat := collectGroupFeatures(tr, altRefs)

	intern := make(map[string]uint32)
	withinCap := true
	encodeSet := func(m map[string]struct{}) []uint32 {
		if len(m) > 128 {
			withinCap = false
			return nil
		}
		keys := sortedSetKeys(m)
		out := make([]uint32, len(keys))
		for i, k := range keys {
			id, ok := intern[k]
			if !ok {
				id = uint32(len(intern) + 1)
				intern[k] = id
			}
			out[i] = id
		}
		return out
	}

	in := viewpointw5.IndependenceInput{
		PrimRefsLen:   uint32(len(primRefs)),
		AltRefsLen:    uint32(len(altRefs)),
		PrimRoots:     encodeSet(pFeat.roots),
		AltRoots:      encodeSet(aFeat.roots),
		PrimAncestors: encodeSet(pFeat.ancestors),
		AltAncestors:  encodeSet(aFeat.ancestors),
		PrimShared:    encodeSet(pFeat.sharedWith),
		AltShared:     encodeSet(aFeat.sharedWith),
		PrimDevices:   encodeSet(pFeat.devices),
		AltDevices:    encodeSet(aFeat.devices),
		PrimServices:  encodeSet(pFeat.services),
		AltServices:   encodeSet(aFeat.services),
		PrimUpstreams: encodeSet(pFeat.upstreamDescs),
		AltUpstreams:  encodeSet(aFeat.upstreamDescs),
		UpstreamCrossMention: upstreamMentionsAny(pFeat.upstreamDescs, aFeat.ancestors) ||
			upstreamMentionsAny(pFeat.upstreamDescs, aFeat.roots) ||
			upstreamMentionsAny(aFeat.upstreamDescs, pFeat.ancestors) ||
			upstreamMentionsAny(aFeat.upstreamDescs, pFeat.roots),
		PrimModels:  encodeSet(pFeat.modelFamilies),
		AltModels:   encodeSet(aFeat.modelFamilies),
		PrimPrompts: encodeSet(pFeat.prompts),
		AltPrompts:  encodeSet(aFeat.prompts),
		StrictDeps:  strictDeps,
	}
	if !withinCap {
		return false, true, "lineage feature set exceeds bounded capacity 128"
	}

	res, err := viewpointw5.TryCheckLineageIndependence(in)
	if err != nil {
		return false, true, fmt.Sprintf("lineage independence evaluation error: %v", err)
	}
	if !res.Ok {
		return false, true, "lineage independence evaluation exceeded bounds"
	}
	r := res.Val
	return r.Independent, r.SharedOrigin, independenceReasonText(r.ReasonCode)
}

func independenceReasonText(code uint8) string {
	switch code {
	case 1:
		return "missing observation references for independence check"
	case 2:
		return "shared source_root between primary and alternate"
	case 3:
		return "shared observation ancestor in ParentIDs DAG"
	case 4:
		return "shared_with dependency link between primary and alternate"
	case 5:
		return "shared device dependency between primary and alternate"
	case 6:
		return "shared service dependency between primary and alternate"
	case 7:
		return "shared upstream_description dependency between primary and alternate"
	case 8:
		return "shared model_family and prompt between primary and alternate"
	case 9:
		return "shared model_family or prompt under strict dependency mode"
	default:
		return ""
	}
}

type groupFeatures struct {
	roots         map[string]struct{}
	ancestors     map[string]struct{}
	sharedWith    map[string]struct{}
	devices       map[string]struct{}
	services      map[string]struct{}
	modelFamilies map[string]struct{}
	prompts       map[string]struct{}
	upstreamDescs map[string]struct{}
}

func collectGroupFeatures(tr *frameTracer, refs []string) groupFeatures {
	gf := groupFeatures{
		roots:         make(map[string]struct{}),
		ancestors:     make(map[string]struct{}),
		sharedWith:    make(map[string]struct{}),
		devices:       make(map[string]struct{}),
		services:      make(map[string]struct{}),
		modelFamilies: make(map[string]struct{}),
		prompts:       make(map[string]struct{}),
		upstreamDescs: make(map[string]struct{}),
	}

	var sharedQueue []string
	for _, id := range refs {
		fd := tr.trace(id)
		for _, r := range fd.DerivedRoots {
			gf.roots[r] = struct{}{}
		}
		for anc := range tr.ancestors[id] {
			gf.ancestors[anc] = struct{}{}
			if obs, ok := tr.obsByID[anc]; ok {
				if obs.Dependencies.Device != "" {
					gf.devices[obs.Dependencies.Device] = struct{}{}
				}
				if obs.Dependencies.Service != "" {
					gf.services[obs.Dependencies.Service] = struct{}{}
				}
				if obs.Dependencies.ModelFamily != "" {
					gf.modelFamilies[obs.Dependencies.ModelFamily] = struct{}{}
				}
				if obs.Dependencies.Prompt != "" {
					gf.prompts[obs.Dependencies.Prompt] = struct{}{}
				}
				if obs.Dependencies.UpstreamDescription != "" {
					gf.upstreamDescs[obs.Dependencies.UpstreamDescription] = struct{}{}
				}
				for _, sw := range obs.Dependencies.SharedWith {
					gf.sharedWith[sw] = struct{}{}
					sharedQueue = append(sharedQueue, sw)
				}
			}
		}
	}

	visitedShared := make(map[string]struct{})
	for len(sharedQueue) > 0 {
		cur := sharedQueue[0]
		sharedQueue = sharedQueue[1:]
		if _, seen := visitedShared[cur]; seen {
			continue
		}
		visitedShared[cur] = struct{}{}
		obs, ok := tr.obsByID[cur]
		if !ok {
			continue
		}
		for _, pid := range obs.ParentIDs {
			gf.sharedWith[pid] = struct{}{}
			if _, seen := visitedShared[pid]; !seen {
				sharedQueue = append(sharedQueue, pid)
			}
		}
		for _, sw := range obs.Dependencies.SharedWith {
			gf.sharedWith[sw] = struct{}{}
			if _, seen := visitedShared[sw]; !seen {
				sharedQueue = append(sharedQueue, sw)
			}
		}
	}

	return gf
}

func upstreamMentionsAny(descs, ids map[string]struct{}) bool {
	if len(descs) == 0 || len(ids) == 0 {
		return false
	}
	for desc := range descs {
		for id := range ids {
			if containsIDToken(desc, id) {
				return true
			}
		}
	}
	return false
}

func containsIDToken(haystack, needle string) bool {
	if needle == "" || len(haystack) < len(needle) {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)
		leftOK := start == 0 || !isASCIIAlnum(haystack[start-1])
		rightOK := end == len(haystack) || !isASCIIAlnum(haystack[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func setsIntersect(a, b map[string]struct{}) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	for k := range a {
		if _, ok := b[k]; ok {
			return true
		}
	}
	return false
}

func extractCycle(stack []string, target string) []string {
	idx := slices.Index(stack, target)
	if idx < 0 {
		return []string{target, target}
	}
	c := slices.Clone(stack[idx:])
	return append(c, target)
}

func appendUniqueOrder(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]struct{}, len(base)+len(extra))
	for _, s := range base {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range extra {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func sortedUniqueStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	m := make(map[string]struct{}, len(in))
	for _, s := range in {
		if s != "" {
			m[s] = struct{}{}
		}
	}
	return sortedSetKeys(m)
}

func sortedSetKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func nonNilStrings(s []string) []string {
	if len(s) == 0 {
		return []string{}
	}
	return slices.Clone(s)
}

func appendDetail(existing, addition string) string {
	if addition == "" {
		return existing
	}
	if existing == "" {
		return addition
	}
	if strings.Contains(existing, addition) {
		return existing
	}
	return existing + "; " + addition
}
