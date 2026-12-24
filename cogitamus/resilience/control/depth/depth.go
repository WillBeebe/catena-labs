// Package depth implements Pkg 02 Depth Switch D for Cogitamus resilient
// intelligence (resilience-v1).
//
// Switch D traces each Estimate attribute through SourceRefs -> spec.Observation
// -> transitive ParentIDs -> SourceRoot using the Fari 5 depthw5 policy engine,
// distinguishing ObsAvailable, ObsMissing, and ObsExpired and emitting
// deterministic, bounded spec.Challenge objects alongside trace diagnostics.
//
// This package is strictly worker-facing: it imports only the Go standard
// library, resilience/spec, and its own internal Fari 5 module depthw5, never
// imports resilience/sealed or sibling control packages, and uses no global RNG.
package depth

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/depth/internal/depthw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

const (
	maxBoundedTextBytes = 256
	maxTargetFieldsCap  = 16
	maxObsCap           = 256
	maxParentCap        = 64
	maxTransformCap     = 64
	maxRefCap           = 256
	maxPeerChalCap      = 128
	maxValidIDCap       = 512
)

// Input configures a deterministic Depth Switch D evaluation over one Estimate
// and its available Observations.
type Input struct {
	Plan                *spec.RunPlan        `json:"plan,omitempty"`
	ControlMask         *spec.ControlMask    `json:"control_mask,omitempty"`
	ReviewMode          spec.ReviewMode      `json:"review_mode,omitempty"`
	Disabled            bool                 `json:"disabled,omitempty"`
	Pass                int                  `json:"pass,omitempty"`
	Estimate            spec.Estimate        `json:"estimate"`
	Observations        []spec.Observation   `json:"observations"`
	PeerChallenges      []spec.Challenge     `json:"peer_challenges,omitempty"`
	TargetFields        []spec.EstimateField `json:"target_fields,omitempty"`
	TargetSubject       string               `json:"target_subject,omitempty"`
	ObservationSubjects map[string]string    `json:"observation_subjects,omitempty"`
	LegacyPosition      string               `json:"legacy_position,omitempty"`
	EvaluationTime      int64                `json:"evaluation_time,omitempty"`
	RemainingRounds     *int                 `json:"remaining_rounds,omitempty"`
	ReplyDeadline       int64                `json:"reply_deadline,omitempty"`
	MaxChallenges       int                  `json:"max_challenges,omitempty"`
	DefectsOnly         bool                 `json:"defects_only,omitempty"`
}

// ObservationTrace records the lineage, status, transform, and coordinate-frame
// diagnostics for one observation visited during depth tracing.
type ObservationTrace struct {
	ID                       string                 `json:"id"`
	Present                  bool                   `json:"present"`
	EpisodeID                string                 `json:"episode_id,omitempty"`
	SourceRoot               string                 `json:"source_root,omitempty"`
	DerivedRoots             []string               `json:"derived_roots"`
	ParentIDs                []string               `json:"parent_ids"`
	MissingParents           []string               `json:"missing_parents"`
	CyclePath                []string               `json:"cycle_path"`
	TransformLineage         []string               `json:"transform_lineage"`
	ResolvedTransforms       []string               `json:"resolved_transforms"`
	CoordinateFrame          string                 `json:"coordinate_frame,omitempty"`
	Status                   spec.ObservationStatus `json:"status"`
	EffectiveStatus          spec.ObservationStatus `json:"effective_status"`
	AcquisitionTime          int64                  `json:"acquisition_time"`
	ExpiryTime               int64                  `json:"expiry_time"`
	Turn                     int                    `json:"turn"`
	Dependencies             spec.DependencyLabels  `json:"dependencies"`
	Depth                    int                    `json:"depth"`
	LineageValid             bool                   `json:"lineage_valid"`
	LineageError             string                 `json:"lineage_error,omitempty"`
	FrameCompatibleHoriz     bool                   `json:"frame_compatible_horiz"`
	FrameCompatibleVert      bool                   `json:"frame_compatible_vert"`
	FrameConsistentHoriz     bool                   `json:"frame_consistent_horiz"`
	FrameConsistentVert      bool                   `json:"frame_consistent_vert"`
	SubjectRecorded          string                 `json:"subject_recorded,omitempty"`
	SubjectMatches           bool                   `json:"subject_matches"`
	HorizFlipped             bool                   `json:"horiz_flipped"`
	VertFlipped              bool                   `json:"vert_flipped"`
	MixedHorizTransformState bool                   `json:"mixed_horiz_transform_state"`
	MixedVertTransformState  bool                   `json:"mixed_vert_transform_state"`
}

// FieldTrace captures per-attribute depth verification diagnostics for one
// spec.EstimateField.
type FieldTrace struct {
	Field           spec.EstimateField   `json:"field"`
	Value           string               `json:"value"`
	Unknown         bool                 `json:"unknown"`
	MarkedUnknown   bool                 `json:"marked_unknown"`
	ReasonCode      spec.ChallengeReason `json:"reason_code"`
	Supported       bool                 `json:"supported"`
	AxisValid       bool                 `json:"axis_valid"`
	FrameCompatible bool                 `json:"frame_compatible"`
	SubjectValid    bool                 `json:"subject_valid"`
	SupportingRefs  []string             `json:"supporting_refs"`
	ConflictingRefs []string             `json:"conflicting_refs"`
	MissingRefs     []string             `json:"missing_refs"`
	Roots           []string             `json:"roots"`
	TransformChain  []string             `json:"transform_chain"`
	PeerChallengeID string               `json:"peer_challenge_id,omitempty"`
	ProposedValue   string               `json:"proposed_value,omitempty"`
	Detail          string               `json:"detail,omitempty"`
}

// Result bundles the bounded spec.Challenge slice and deterministic trace
// diagnostics emitted by Evaluate.
type Result struct {
	ContractVersion     string             `json:"contract_version"`
	Check               spec.SwitchRole    `json:"check"`
	Disabled            bool               `json:"disabled"`
	RevisionID          string             `json:"revision_id"`
	EpisodeID           string             `json:"episode_id"`
	Subject             string             `json:"subject"`
	EventTime           int64              `json:"event_time"`
	EvaluationTime      int64              `json:"evaluation_time"`
	ValidLineage        bool               `json:"valid_lineage"`
	Roots               []string           `json:"roots"`
	DistinctRoots       int                `json:"distinct_roots"`
	Challenges          []spec.Challenge   `json:"challenges"`
	EmittedChallenges   int                `json:"emitted_challenges"`
	CandidateChallenges int                `json:"candidate_challenges"`
	BoundedByBudget     bool               `json:"bounded_by_budget"`
	Fields              []FieldTrace       `json:"fields"`
	Observations        []ObservationTrace `json:"observations"`
}

// Evaluate traces Estimate attributes through SourceRefs -> Observation ->
// transitive ParentIDs -> SourceRoot and returns bounded spec.Challenge objects
// plus deterministic trace diagnostics.
func Evaluate(in Input) (Result, error) {
	if !spec.IsValidID(in.Estimate.RevisionID) {
		return Result{}, fmt.Errorf("%w: invalid estimate revision_id %q", spec.ErrInvalidID, in.Estimate.RevisionID)
	}
	if !spec.IsValidID(in.Estimate.EpisodeID) {
		return Result{}, fmt.Errorf("%w: invalid estimate episode_id %q", spec.ErrInvalidID, in.Estimate.EpisodeID)
	}
	if in.Plan != nil {
		if err := in.Plan.Validate(); err != nil {
			return Result{}, err
		}
	}

	cfg, err := resolveConfigW5(in)
	if err != nil {
		return Result{}, err
	}

	res := Result{
		ContractVersion: spec.ContractVersion,
		Check:           spec.SwitchDepth,
		Disabled:        cfg.Disabled,
		RevisionID:      in.Estimate.RevisionID,
		EpisodeID:       in.Estimate.EpisodeID,
		Subject:         in.Estimate.Subject,
		EventTime:       in.Estimate.EventTime,
		EvaluationTime:  cfg.CheckTime,
		Roots:           []string{},
		Challenges:      []spec.Challenge{},
		Fields:          []FieldTrace{},
		Observations:    []ObservationTrace{},
	}
	if cfg.Disabled {
		return res, nil
	}

	obsByID := make(map[string]spec.Observation, len(in.Observations))
	obsValErr := make(map[string]error, len(in.Observations))
	for _, obs := range in.Observations {
		if !spec.IsValidID(obs.ID) {
			return Result{}, fmt.Errorf("%w: invalid observation id %q", spec.ErrInvalidID, obs.ID)
		}
		if _, dup := obsByID[obs.ID]; dup {
			return Result{}, fmt.Errorf("%w: duplicate observation id %q", spec.ErrInvalidContract, obs.ID)
		}
		obsByID[obs.ID] = obs
		obsValErr[obs.ID] = obs.Validate()
	}

	evalIn, syms, err := buildEvalInputW5(in, cfg, obsValErr)
	if err != nil {
		return Result{}, err
	}
	evalOut, err := depthw5.TryEvaluateDepth(evalIn)
	if err != nil {
		return Result{}, fmt.Errorf("depth: depthw5 evaluation error: %w", err)
	}
	if evalOut.Err.Tag != "EvalOk" {
		return Result{}, fmt.Errorf("%w: depthw5 %s", spec.ErrBudgetExceeded, evalOut.Err.Tag)
	}

	res.Roots = syms.decodeSlice(evalOut.Roots)
	res.DistinctRoots = int(evalOut.DistinctRoots)
	res.ValidLineage = evalOut.ValidLineage
	res.CandidateChallenges = int(evalOut.CandidateChallenges)
	res.BoundedByBudget = evalOut.BoundedByBudget

	res.Observations = decodeObsTraces(in, obsByID, obsValErr, syms, evalOut.Observations)
	res.Fields = decodeFieldTraces(in, obsByID, obsValErr, syms, evalOut.Fields, cfg.CheckTime)

	challenges := make([]spec.Challenge, 0, len(evalOut.Challenges))
	for _, cp := range evalOut.Challenges {
		field := fromW5Field(cp.TargetField)
		reason := fromW5Reason(cp.ReasonCode)
		ch := spec.Challenge{
			ChallengeID:      makeChallengeID(in.Estimate.RevisionID, field, reason),
			EpisodeID:        in.Estimate.EpisodeID,
			SourceCheck:      spec.SwitchDepth,
			TargetRevisionID: in.Estimate.RevisionID,
			TargetField:      field,
			ReasonCode:       reason,
			SupportingRefs:   syms.decodeSlice(cp.SupportingRefs),
			ConflictingRefs:  syms.decodeSlice(cp.ConflictingRefs),
			RemainingRounds:  int(cp.RemainingRounds),
			ReplyDeadline:    cp.ReplyDeadline,
		}
		if cp.UseProposed {
			propVal := syms.decode(cp.ProposedValSym)
			if propVal != "" && propVal != spec.Unknown && spec.ValidateSceneField(field, propVal) == nil {
				ch.ProposedValue = propVal
			}
		}
		if cp.UseRival {
			rivVal := syms.decode(cp.RivalValSym)
			if rivVal != "" && rivVal != spec.Unknown && spec.ValidateSceneField(field, rivVal) == nil {
				ch.RivalValue = rivVal
			}
		}
		if err := ch.Validate(); err != nil {
			return Result{}, fmt.Errorf("depth: generated invalid challenge for %s: %w", field, err)
		}
		challenges = append(challenges, ch)
	}
	res.Challenges = challenges
	res.EmittedChallenges = len(challenges)
	return res, nil
}

func resolveConfigW5(in Input) (depthw5.DepthConfigResult, error) {
	if len(in.TargetFields) > maxTargetFieldsCap {
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: target_fields length %d exceeds limit %d", spec.ErrBudgetExceeded, len(in.TargetFields), maxTargetFieldsCap)
	}
	cfgIn := depthw5.DepthConfigInput{
		ReviewMode:     encodeReviewMode(in.ReviewMode),
		DisabledFlag:   in.Disabled,
		PassNum:        int64(in.Pass),
		DefectsOnly:    in.DefectsOnly,
		EventTime:      in.Estimate.EventTime,
		EvaluationTime: in.EvaluationTime,
		ReplyDeadline:  in.ReplyDeadline,
		MaxChallenges:  int64(in.MaxChallenges),
		TargetFields:   make([]depthw5.FieldKind, 0, len(in.TargetFields)),
	}
	if in.Plan != nil {
		cfgIn.PlanPresent = true
		cfgIn.PlanMaskDepth = in.Plan.ControlMask.Depth
		cfgIn.PlanReviewMode = encodeReviewMode(in.Plan.ReviewMode)
		cfgIn.PlanMaxChallenges = int64(in.Plan.Budgets.MaxChallengesPerCheck)
		cfgIn.PlanMaxRounds = int64(in.Plan.Budgets.MaxChallengeRounds)
		cfgIn.PlanMaxSourceRefs = int64(in.Plan.Budgets.MaxSourceRefs)
	}
	if in.ControlMask != nil {
		cfgIn.MaskPresent = true
		cfgIn.MaskDepth = in.ControlMask.Depth
	}
	if in.RemainingRounds != nil {
		cfgIn.HasRemainingRounds = true
		cfgIn.RemainingRounds = int64(*in.RemainingRounds)
	}
	for _, f := range in.TargetFields {
		cfgIn.TargetFields = append(cfgIn.TargetFields, toW5Field(f))
	}

	out, err := depthw5.TryResolveConfig(cfgIn)
	if err != nil {
		return depthw5.DepthConfigResult{}, fmt.Errorf("depth: resolve_config failed: %w", err)
	}
	switch out.Err.Tag {
	case "CfgOk":
		return out, nil
	case "CfgInvalidReviewMode":
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: invalid review_mode %q", spec.ErrInvalidContract, in.ReviewMode)
	case "CfgNegativeMaxChallenges":
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: negative max_challenges %d", spec.ErrBudgetExceeded, in.MaxChallenges)
	case "CfgExcessMaxChallenges":
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: max_challenges %d exceeds budget", spec.ErrBudgetExceeded, in.MaxChallenges)
	case "CfgInvalidRemainingRounds":
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: remaining_rounds %d outside budget", spec.ErrBudgetExceeded, *in.RemainingRounds)
	case "CfgNegativeReplyDeadline":
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: negative reply_deadline %d", spec.ErrInvalidContract, in.ReplyDeadline)
	case "CfgReplyDeadlineOverflow":
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: reply_deadline overflow for event_time %d", spec.ErrInvalidContract, in.Estimate.EventTime)
	case "CfgInvalidTargetField":
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: invalid target_field", spec.ErrInvalidVocab)
	default:
		return depthw5.DepthConfigResult{}, fmt.Errorf("%w: unknown config error %q", spec.ErrInvalidContract, out.Err.Tag)
	}
}

func makeBoundedText(s string) depthw5.BoundedText {
	isEmpty := s == ""
	validUTF8 := utf8.ValidString(s)
	tooLong := len(s) > maxBoundedTextBytes
	if tooLong || !validUTF8 {
		return depthw5.BoundedText{Text: "", IsEmpty: isEmpty, TooLong: tooLong, ValidUtf8: validUTF8}
	}
	return depthw5.BoundedText{Text: s, IsEmpty: isEmpty, TooLong: false, ValidUtf8: true}
}

func makeChallengeID(revisionID string, field spec.EstimateField, reason spec.ChallengeReason) string {
	cand := fmt.Sprintf("chal-d-%s-%s-%s", revisionID, field, reason)
	if len(cand) <= spec.MaxIDLen && spec.IsValidID(cand) {
		return cand
	}
	digest := spec.SHA256Hex([]byte(cand))[:16]
	prefix := revisionID
	if len(prefix) > 32 {
		prefix = prefix[:32]
	}
	id := fmt.Sprintf("chal-d-%s-%s-%s", prefix, field, digest)
	if len(id) > spec.MaxIDLen {
		return id[:spec.MaxIDLen]
	}
	return id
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

func fieldMarkedUnknown(e spec.Estimate, field spec.EstimateField) bool {
	switch field {
	case spec.FieldObject:
		return e.Unknowns.Object
	case spec.FieldColor:
		return e.Unknowns.Color
	case spec.FieldHorizontal:
		return e.Unknowns.Horizontal
	case spec.FieldVertical:
		return e.Unknowns.Vertical
	case spec.FieldAction:
		return e.Unknowns.Action
	default:
		return true
	}
}

func nonNilStrings(s []string) []string {
	if len(s) == 0 {
		return []string{}
	}
	return slices.Clone(s)
}

func appendErr(existing, addition string) string {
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
