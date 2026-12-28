// Package uxpanel implements the offline blind UX evaluation panel (D14)
// for the Catena Model Decathlon evaluation lab.
//
// It strictly separates blinded visual pairwise ballots from automated browser
// behavior receipts, detects label/identity leakage and external upload URIs
// before disclosure and during evaluation, deterministically reverses A/B
// assignments for at least the configured mirror rate (default 20%), counts
// mirrored pairs strictly once in sample tallies, requires independent
// adjudication (>= 2 adjudicators) on disagreement or mirror inconsistency,
// distinguishes critique from construction tracks, and requires all four
// viewport/accessibility surfaces (desktop 1440x900, mobile 390x844, keyboard,
// and 200% zoom).
//
// This package uses only Go standard library, frozen internal/wire, and
// accepted internal/toolproof, with zero init(), zero network/uploads, zero
// os/exec, zero floating-point types, and zero real provider names.
package uxpanel

import (
	"errors"
	"fmt"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Record kind constants for strict separation between visual ballots,
// blinded presentations, adjudication votes, and behavior receipts.
const (
	KindBlindedPresentation = "decathlon/ux_blinded_presentation/v1"
	KindBlindingKey         = "decathlon/ux_blinding_key/v1"
	KindVisualBallot        = "decathlon/ux_visual_ballot/v1"
	KindAdjudicationVote    = "decathlon/ux_adjudication_vote/v1"
	KindBehaviorReceipt     = "decathlon/ux_behavior_receipt/v1"
	KindPanelReport         = "decathlon/ux_panel_report/v1"

	// Closed vocabulary: UX task tracks (critique vs construction).
	TrackCritique     = "critique"
	TrackConstruction = "construction"

	// Closed vocabulary: required inspection surfaces.
	SurfaceDesktop  = "desktop_1440x900"
	SurfaceMobile   = "mobile_390x844"
	SurfaceKeyboard = "keyboard"
	SurfaceZoom200  = "zoom_200"

	// Closed vocabulary: blinded slot labels and ballot choices.
	LabelSlotA = "A"
	LabelSlotB = "B"
	ChoiceTie  = "tie"

	// Closed vocabulary: unblinded side roles and pair outcomes.
	RoleTreatment  = "treatment"
	RoleBaseline   = "baseline"
	OutcomePending = "pending_adjudication"
	OutcomeUnscore = "unscored"

	// Closed vocabulary: default panel protocol parameters.
	DefaultBallotsPerPair  int64 = 3
	DefaultMirrorRateBP    int64 = 2000 // 20%
	DefaultMinAdjudicators int64 = 2
	MinBallotsPerPair      int64 = 3
	MaxBallotsPerPair      int64 = 15

	// Reason codes for holds and adjudication requirements.
	ReasonNone                    = ""
	ReasonBallotSplit             = "ballot_disagreement"
	ReasonMirrorInconsistency     = "mirror_reversal_inconsistency"
	ReasonAdjudicatorSplit        = "adjudicator_disagreement"
	ReasonIncompleteBallots       = "incomplete_primary_ballots"
	ReasonIncompleteMirrorBallots = "incomplete_mirror_ballots"
	ReasonMissingAdjudicators     = "insufficient_independent_adjudicators"
	ReasonMissingBehaviorSurfaces = "missing_behavior_surfaces"
	ReasonBehaviorReceiptUnknown  = "behavior_receipt_unknown"
	ReasonBehaviorReceiptFailed   = "behavior_receipt_failed"

	// Fixed deterministic synthetic fixture timestamp (UTC 2024-12-27T16:00:00Z).
	SyntheticTimestampNS int64 = 1735315200000000000
)

// Sentinel errors returned by uxpanel validation and evaluation.
var (
	ErrInvalidConfig          = errors.New("uxpanel: invalid schedule config")
	ErrInvalidPair            = errors.New("uxpanel: invalid pair spec")
	ErrInvalidPresentation    = errors.New("uxpanel: invalid blinded presentation")
	ErrInvalidBlindingKey     = errors.New("uxpanel: invalid blinding key")
	ErrInvalidBallot          = errors.New("uxpanel: invalid visual ballot")
	ErrInvalidBehaviorReceipt = errors.New("uxpanel: invalid behavior receipt")
	ErrInvalidAdjudication    = errors.New("uxpanel: invalid adjudication vote")
	ErrKindSeparation         = errors.New("uxpanel: record kind mixes visual ballot and behavior receipt")
	ErrLabelLeakage           = errors.New("uxpanel: label or identity leakage detected in blinded view")
	ErrUploadForbidden        = errors.New("uxpanel: external upload or remote URI forbidden")
	ErrIncompleteSurfaces     = errors.New("uxpanel: missing or mismatched required inspection surface")
	ErrDuplicateID            = errors.New("uxpanel: duplicate identifier")
	ErrDuplicateJudge         = errors.New("uxpanel: duplicate judge on same presentation")
	ErrDuplicateAdjudicator   = errors.New("uxpanel: duplicate adjudicator on same pair")
	ErrJudgeConflict          = errors.New("uxpanel: judge violates separation of duties")
	ErrAdjudicatorConflict    = errors.New("uxpanel: adjudicator participated as panelist or is excluded")
	ErrUnknownPresentation    = errors.New("uxpanel: unknown presentation_id")
	ErrUnknownPair            = errors.New("uxpanel: unknown pair_key")
	ErrInvalidMirror          = errors.New("uxpanel: invalid mirror A/B reversal or capture swap")
	ErrMixedProtocol          = errors.New("uxpanel: mixed protocol_sha across panel inputs")
	ErrMixedOrigin            = errors.New("uxpanel: mixed origin across panel inputs")
	ErrSyntheticMasquerade    = errors.New("uxpanel: synthetic fixture source cannot attest non-fixture origin")
	ErrTrackMismatch          = errors.New("uxpanel: task_track mismatch between records")
	ErrOverflow               = errors.New("uxpanel: integer overflow")
)

// ValidTracks returns the closed vocabulary of UX task tracks.
func ValidTracks() []string {
	return []string{TrackCritique, TrackConstruction}
}

// RequiredSurfaces returns the four mandatory inspection surfaces in canonical order.
func RequiredSurfaces() []string {
	return []string{SurfaceDesktop, SurfaceMobile, SurfaceKeyboard, SurfaceZoom200}
}

// ValidChoices returns the closed vocabulary of blinded visual ballot choices.
func ValidChoices() []string {
	return []string{LabelSlotA, LabelSlotB, ChoiceTie}
}

// ValidUnblindedOutcomes returns the closed vocabulary of resolved pairwise outcomes.
func ValidUnblindedOutcomes() []string {
	return []string{RoleTreatment, RoleBaseline, ChoiceTie}
}

// SurfaceSpec defines the exact viewport/accessibility constraints for a surface.
type SurfaceSpec struct {
	Surface      string `json:"surface"`
	Width        int64  `json:"width"`
	Height       int64  `json:"height"`
	ZoomPct      int64  `json:"zoom_pct"`
	KeyboardOnly bool   `json:"keyboard_only"`
}

// SurfaceSpecFor returns the pinned specification for one required surface.
func SurfaceSpecFor(surface string) (SurfaceSpec, bool) {
	switch surface {
	case SurfaceDesktop:
		return SurfaceSpec{Surface: SurfaceDesktop, Width: 1440, Height: 900, ZoomPct: 100, KeyboardOnly: false}, true
	case SurfaceMobile:
		return SurfaceSpec{Surface: SurfaceMobile, Width: 390, Height: 844, ZoomPct: 100, KeyboardOnly: false}, true
	case SurfaceKeyboard:
		return SurfaceSpec{Surface: SurfaceKeyboard, Width: 1440, Height: 900, ZoomPct: 100, KeyboardOnly: true}, true
	case SurfaceZoom200:
		return SurfaceSpec{Surface: SurfaceZoom200, Width: 1440, Height: 900, ZoomPct: 200, KeyboardOnly: false}, true
	default:
		return SurfaceSpec{}, false
	}
}

// Capture holds one opaque local content-addressed artifact capture for one surface.
// External URLs and upload URIs are forbidden.
type Capture struct {
	Surface      string            `json:"surface"`
	Width        int64             `json:"width"`
	Height       int64             `json:"height"`
	ZoomPct      int64             `json:"zoom_pct"`
	KeyboardOnly bool              `json:"keyboard_only"`
	ArtifactSHA  string            `json:"artifact_sha"`
	CaptureRef   string            `json:"capture_ref"`
	Metadata     map[string]string `json:"metadata"`
}

// Validate checks exact surface constraints, non-zero digest, and no upload URIs.
func (c Capture) Validate() error {
	spec, ok := SurfaceSpecFor(c.Surface)
	if !ok {
		return fmt.Errorf("%w: unknown surface %q", ErrIncompleteSurfaces, c.Surface)
	}
	if c.Width != spec.Width || c.Height != spec.Height || c.ZoomPct != spec.ZoomPct || c.KeyboardOnly != spec.KeyboardOnly {
		return fmt.Errorf("%w: surface %q dimensions/mode (%dx%d zoom=%d kb=%v) != (%dx%d zoom=%d kb=%v)",
			ErrIncompleteSurfaces, c.Surface,
			c.Width, c.Height, c.ZoomPct, c.KeyboardOnly,
			spec.Width, spec.Height, spec.ZoomPct, spec.KeyboardOnly)
	}
	if err := validateNonZeroSHA(c.ArtifactSHA); err != nil {
		return fmt.Errorf("capture.artifact_sha: %w", err)
	}
	if err := checkNoUploadURI(c.CaptureRef); err != nil {
		return fmt.Errorf("capture.capture_ref: %w", err)
	}
	if c.Metadata == nil {
		return errors.New("capture.metadata must be a non-null map")
	}
	return nil
}

// SideBundle holds the panelist-visible artifact captures for one side (A or B).
type SideBundle struct {
	Label       string    `json:"label"`        // must be "A" or "B"
	ArtifactKey string    `json:"artifact_key"` // opaque, presentation-scoped ID
	Captures    []Capture `json:"captures"`     // must contain all 4 required surfaces
}

// Validate checks the side label, opaque key, and exact 4-surface coverage.
func (s SideBundle) Validate(wantLabel string) error {
	if s.Label != wantLabel {
		return fmt.Errorf("%w: side label %q != %q", ErrLabelLeakage, s.Label, wantLabel)
	}
	if err := wire.ValidateID(s.ArtifactKey); err != nil {
		return fmt.Errorf("side.artifact_key: %w", err)
	}
	return validateSurfaceSet(s.Captures)
}

func validateSurfaceSet(captures []Capture) error {
	if captures == nil {
		return fmt.Errorf("%w: captures must be non-null", ErrIncompleteSurfaces)
	}
	seen := make(map[string]bool, len(captures))
	for _, c := range captures {
		if err := c.Validate(); err != nil {
			return err
		}
		if seen[c.Surface] {
			return fmt.Errorf("%w: duplicate surface %q", ErrDuplicateID, c.Surface)
		}
		seen[c.Surface] = true
	}
	for _, req := range RequiredSurfaces() {
		if !seen[req] {
			return fmt.Errorf("%w: missing required surface %q", ErrIncompleteSurfaces, req)
		}
	}
	return nil
}

// PairSpec describes one private root comparison pair prior to blinding.
// Never pass PairSpec to panelists.
type PairSpec struct {
	ProtocolSHA       string    `json:"protocol_sha"`
	PairKey           string    `json:"pair_key"`
	CaseID            string    `json:"case_id"`
	FamilyID          string    `json:"family_id"`
	TaskTrack         string    `json:"task_track"` // critique | construction
	Origin            string    `json:"origin"`
	TreatmentArm      string    `json:"treatment_arm"`
	BaselineArm       string    `json:"baseline_arm"`
	SlotIDTreatment   string    `json:"slot_id_treatment"`
	SlotIDBaseline    string    `json:"slot_id_baseline"`
	CaseInputSHA      string    `json:"case_input_sha"`
	Prompt            string    `json:"prompt"`
	TreatmentCaptures []Capture `json:"treatment_captures"`
	BaselineCaptures  []Capture `json:"baseline_captures"`
	ExcludedJudges    []string  `json:"excluded_judges"`
	ExtraCanaries     []string  `json:"extra_canaries"`
}

// Validate checks all private pair invariants.
func (p PairSpec) Validate() error {
	if err := validateNonZeroSHA(p.ProtocolSHA); err != nil {
		return fmt.Errorf("%w: protocol_sha: %v", ErrInvalidPair, err)
	}
	if err := validateNonZeroSHA(p.PairKey); err != nil {
		return fmt.Errorf("%w: pair_key: %v", ErrInvalidPair, err)
	}
	if err := wire.ValidateID(p.CaseID); err != nil {
		return fmt.Errorf("%w: case_id: %v", ErrInvalidPair, err)
	}
	if err := wire.ValidateID(p.FamilyID); err != nil {
		return fmt.Errorf("%w: family_id: %v", ErrInvalidPair, err)
	}
	if err := wire.ValidateEnum("pair.task_track", p.TaskTrack, ValidTracks()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPair, err)
	}
	if err := wire.ValidateEnum("pair.origin", p.Origin, wire.ValidOrigins()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPair, err)
	}
	if err := wire.ValidateID(p.TreatmentArm); err != nil {
		return fmt.Errorf("%w: treatment_arm: %v", ErrInvalidPair, err)
	}
	if err := wire.ValidateID(p.BaselineArm); err != nil {
		return fmt.Errorf("%w: baseline_arm: %v", ErrInvalidPair, err)
	}
	if p.TreatmentArm == p.BaselineArm {
		return fmt.Errorf("%w: treatment_arm and baseline_arm must differ (%q)", ErrInvalidPair, p.TreatmentArm)
	}
	if err := validateNonZeroSHA(p.SlotIDTreatment); err != nil {
		return fmt.Errorf("%w: slot_id_treatment: %v", ErrInvalidPair, err)
	}
	if err := validateNonZeroSHA(p.SlotIDBaseline); err != nil {
		return fmt.Errorf("%w: slot_id_baseline: %v", ErrInvalidPair, err)
	}
	if p.SlotIDTreatment == p.SlotIDBaseline {
		return fmt.Errorf("%w: slot_id_treatment and slot_id_baseline must differ", ErrInvalidPair)
	}
	if err := validateNonZeroSHA(p.CaseInputSHA); err != nil {
		return fmt.Errorf("%w: case_input_sha: %v", ErrInvalidPair, err)
	}
	if strings.TrimSpace(p.Prompt) == "" {
		return fmt.Errorf("%w: prompt must not be empty", ErrInvalidPair)
	}
	if err := validateSurfaceSet(p.TreatmentCaptures); err != nil {
		return fmt.Errorf("%w: treatment_captures: %w", ErrInvalidPair, err)
	}
	if err := validateSurfaceSet(p.BaselineCaptures); err != nil {
		return fmt.Errorf("%w: baseline_captures: %w", ErrInvalidPair, err)
	}
	if p.ExcludedJudges == nil || p.ExtraCanaries == nil {
		return fmt.Errorf("%w: excluded_judges and extra_canaries must be non-null arrays", ErrInvalidPair)
	}
	for _, j := range p.ExcludedJudges {
		if err := wire.ValidateID(j); err != nil {
			return fmt.Errorf("%w: excluded_judges: %v", ErrInvalidPair, err)
		}
	}
	return nil
}

// BlindedPresentation is the sole panelist-visible artifact envelope.
// It contains no arm IDs, pair keys, family IDs, mirror flags, or treatment labels.
type BlindedPresentation struct {
	Kind           string     `json:"kind"`
	PresentationID string     `json:"presentation_id"` // opaque random-derived ID
	TaskTrack      string     `json:"task_track"`      // critique | construction
	Prompt         string     `json:"prompt"`
	SideA          SideBundle `json:"side_a"`
	SideB          SideBundle `json:"side_b"`
	Notes          string     `json:"notes"`
}

func (b BlindedPresentation) RecordKind() string { return KindBlindedPresentation }

func (b BlindedPresentation) Validate() error {
	if b.Kind != KindBlindedPresentation {
		return fmt.Errorf("%w: kind %q != %q", ErrInvalidPresentation, b.Kind, KindBlindedPresentation)
	}
	if err := wire.ValidateID(b.PresentationID); err != nil {
		return fmt.Errorf("%w: presentation_id: %v", ErrInvalidPresentation, err)
	}
	if err := wire.ValidateEnum("presentation.task_track", b.TaskTrack, ValidTracks()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPresentation, err)
	}
	if strings.TrimSpace(b.Prompt) == "" {
		return fmt.Errorf("%w: prompt must not be empty", ErrInvalidPresentation)
	}
	if err := b.SideA.Validate(LabelSlotA); err != nil {
		return fmt.Errorf("%w: side_a: %w", ErrInvalidPresentation, err)
	}
	if err := b.SideB.Validate(LabelSlotB); err != nil {
		return fmt.Errorf("%w: side_b: %w", ErrInvalidPresentation, err)
	}
	if b.SideA.ArtifactKey == b.SideB.ArtifactKey {
		return fmt.Errorf("%w: side_a and side_b artifact_key must differ", ErrInvalidPresentation)
	}
	return nil
}

// BlindingKey is the private join record linking a BlindedPresentation back to
// its root pair, side-to-role mapping, and optional mirror parent. Never share
// BlindingKey with panelists.
type BlindingKey struct {
	Kind                   string `json:"kind"`
	PresentationID         string `json:"presentation_id"`
	PairKey                string `json:"pair_key"`
	TaskTrack              string `json:"task_track"`
	SlotA                  string `json:"slot_a"` // treatment | baseline
	SlotB                  string `json:"slot_b"` // baseline | treatment
	IsMirror               bool   `json:"is_mirror"`
	MirrorOfPresentationID string `json:"mirror_of_presentation_id"`
}

func (k BlindingKey) RecordKind() string { return KindBlindingKey }

func (k BlindingKey) Validate() error {
	if k.Kind != KindBlindingKey {
		return fmt.Errorf("%w: kind %q != %q", ErrInvalidBlindingKey, k.Kind, KindBlindingKey)
	}
	if err := wire.ValidateID(k.PresentationID); err != nil {
		return fmt.Errorf("%w: presentation_id: %v", ErrInvalidBlindingKey, err)
	}
	if err := validateNonZeroSHA(k.PairKey); err != nil {
		return fmt.Errorf("%w: pair_key: %v", ErrInvalidBlindingKey, err)
	}
	if err := wire.ValidateEnum("blinding_key.task_track", k.TaskTrack, ValidTracks()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBlindingKey, err)
	}
	if (k.SlotA != RoleTreatment || k.SlotB != RoleBaseline) && (k.SlotA != RoleBaseline || k.SlotB != RoleTreatment) {
		return fmt.Errorf("%w: invalid slot mapping (%q, %q)", ErrInvalidBlindingKey, k.SlotA, k.SlotB)
	}
	if k.IsMirror {
		if err := wire.ValidateID(k.MirrorOfPresentationID); err != nil {
			return fmt.Errorf("%w: mirror_of_presentation_id: %v", ErrInvalidBlindingKey, err)
		}
		if k.MirrorOfPresentationID == k.PresentationID {
			return fmt.Errorf("%w: presentation cannot mirror itself", ErrInvalidBlindingKey)
		}
	} else if k.MirrorOfPresentationID != "" {
		return fmt.Errorf("%w: non-mirror key must have empty mirror_of_presentation_id", ErrInvalidBlindingKey)
	}
	return nil
}

// ScheduleConfig configures deterministic blinded presentation generation.
type ScheduleConfig struct {
	Seed            uint64 `json:"seed"`
	BallotsPerPair  int64  `json:"ballots_per_pair"`
	MirrorRateBP    int64  `json:"mirror_rate_bp"`
	MinAdjudicators int64  `json:"min_adjudicators"`
}

// DefaultConfig returns the standard D14 panel parameters (3 ballots/pair,
// 20% mirror reversal rate, 2 independent adjudicators on disagreement).
func DefaultConfig(seed uint64) ScheduleConfig {
	return ScheduleConfig{
		Seed:            seed,
		BallotsPerPair:  DefaultBallotsPerPair,
		MirrorRateBP:    DefaultMirrorRateBP,
		MinAdjudicators: DefaultMinAdjudicators,
	}
}

// Validate checks ScheduleConfig bounds.
func (c ScheduleConfig) Validate() error {
	if c.BallotsPerPair < MinBallotsPerPair || c.BallotsPerPair > MaxBallotsPerPair {
		return fmt.Errorf("%w: ballots_per_pair %d out of range [%d,%d]", ErrInvalidConfig, c.BallotsPerPair, MinBallotsPerPair, MaxBallotsPerPair)
	}
	if err := wire.ValidateBP(c.MirrorRateBP); err != nil {
		return fmt.Errorf("%w: mirror_rate_bp: %v", ErrInvalidConfig, err)
	}
	if c.MinAdjudicators < 2 || c.MinAdjudicators > 9 {
		return fmt.Errorf("%w: min_adjudicators %d out of range [2,9]", ErrInvalidConfig, c.MinAdjudicators)
	}
	return nil
}

// Schedule separates panelist-visible presentations from private blinding keys.
type Schedule struct {
	Seed            uint64                `json:"seed"`
	RootPairCount   int64                 `json:"root_pair_count"`
	MirrorPairCount int64                 `json:"mirror_pair_count"`
	ActualMirrorBP  int64                 `json:"actual_mirror_bp"`
	Presentations   []BlindedPresentation `json:"presentations"` // panelist-visible
	Keys            []BlindingKey         `json:"keys"`          // private join keys
}

// Ballot records one blinded visual pairwise judgment over a BlindedPresentation.
// Strictly separate from automated browser behavior receipts (wire.Proof).
type Ballot struct {
	Kind             string   `json:"kind"`
	BallotID         string   `json:"ballot_id"`
	PresentationID   string   `json:"presentation_id"`
	JudgeID          string   `json:"judge_id"`
	TaskTrack        string   `json:"task_track"`
	SourceKind       string   `json:"source_kind"` // human | fixture (never tool)
	Origin           string   `json:"origin"`
	Choice           string   `json:"choice"` // A | B | tie
	ReviewedSurfaces []string `json:"reviewed_surfaces"`
	Rationale        string   `json:"rationale"`
	TimestampNS      int64    `json:"timestamp_ns"`
}

func (b Ballot) RecordKind() string { return KindVisualBallot }

func (b Ballot) Validate() error {
	if b.Kind == wire.KindProof || b.Kind == KindBehaviorReceipt {
		return fmt.Errorf("%w: received %q where %q is required", ErrKindSeparation, b.Kind, KindVisualBallot)
	}
	if b.Kind != KindVisualBallot {
		return fmt.Errorf("%w: kind %q != %q", ErrInvalidBallot, b.Kind, KindVisualBallot)
	}
	if err := wire.ValidateID(b.BallotID); err != nil {
		return fmt.Errorf("%w: ballot_id: %v", ErrInvalidBallot, err)
	}
	if err := wire.ValidateID(b.PresentationID); err != nil {
		return fmt.Errorf("%w: presentation_id: %v", ErrInvalidBallot, err)
	}
	if err := wire.ValidateID(b.JudgeID); err != nil {
		return fmt.Errorf("%w: judge_id: %v", ErrInvalidBallot, err)
	}
	if err := wire.ValidateEnum("ballot.task_track", b.TaskTrack, ValidTracks()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBallot, err)
	}
	if b.SourceKind == wire.ProofSourceTool {
		return fmt.Errorf("%w: visual ballot source_kind must not be %q", ErrKindSeparation, wire.ProofSourceTool)
	}
	if b.SourceKind != wire.ProofSourceHuman && b.SourceKind != wire.ProofSourceFixture {
		return fmt.Errorf("%w: invalid source_kind %q", ErrInvalidBallot, b.SourceKind)
	}
	if err := wire.ValidateEnum("ballot.origin", b.Origin, wire.ValidOrigins()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBallot, err)
	}
	if b.SourceKind == wire.ProofSourceFixture && b.Origin != wire.OriginFixture {
		return fmt.Errorf("%w: ballot %q", ErrSyntheticMasquerade, b.BallotID)
	}
	if err := wire.ValidateEnum("ballot.choice", b.Choice, ValidChoices()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBallot, err)
	}
	if err := validateReviewedSurfaces(b.ReviewedSurfaces); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidBallot, err)
	}
	if strings.TrimSpace(b.Rationale) == "" {
		return fmt.Errorf("%w: rationale must not be empty", ErrInvalidBallot)
	}
	if b.TimestampNS < 0 {
		return fmt.Errorf("%w: timestamp_ns %d must be >= 0", ErrInvalidBallot, b.TimestampNS)
	}
	return nil
}

func validateReviewedSurfaces(surfaces []string) error {
	if surfaces == nil {
		return fmt.Errorf("%w: reviewed_surfaces must be non-null", ErrIncompleteSurfaces)
	}
	seen := make(map[string]bool, len(surfaces))
	for _, s := range surfaces {
		if _, ok := SurfaceSpecFor(s); !ok {
			return fmt.Errorf("%w: unknown surface %q", ErrIncompleteSurfaces, s)
		}
		if seen[s] {
			return fmt.Errorf("%w: duplicate reviewed surface %q", ErrDuplicateID, s)
		}
		seen[s] = true
	}
	for _, req := range RequiredSurfaces() {
		if !seen[req] {
			return fmt.Errorf("%w: missing reviewed surface %q", ErrIncompleteSurfaces, req)
		}
	}
	return nil
}

// DecodeVisualBallotStrict strictly decodes raw JSON into a Ballot, explicitly
// rejecting wire.Proof or BehaviorReceipt records with ErrKindSeparation.
func DecodeVisualBallotStrict(raw []byte) (Ballot, error) {
	kind, err := wire.DecodeKind(raw)
	if err != nil {
		return Ballot{}, fmt.Errorf("%w: %v", ErrInvalidBallot, err)
	}
	if kind == wire.KindProof || kind == KindBehaviorReceipt {
		return Ballot{}, fmt.Errorf("%w: cannot decode %q as visual ballot", ErrKindSeparation, kind)
	}
	var b Ballot
	if err := wire.DecodeStrict(raw, &b); err != nil {
		return Ballot{}, err
	}
	return b, nil
}

// AdjudicationVote records one independent adjudicator's resolution for a pair
// that experienced ballot disagreement or mirror reversal inconsistency.
type AdjudicationVote struct {
	Kind          string   `json:"kind"`
	VoteID        string   `json:"vote_id"`
	PairKey       string   `json:"pair_key"`
	TaskTrack     string   `json:"task_track"`
	AdjudicatorID string   `json:"adjudicator_id"`
	SourceKind    string   `json:"source_kind"` // human | fixture
	Origin        string   `json:"origin"`
	Decision      string   `json:"decision"` // treatment | baseline | tie
	EvidenceRefs  []string `json:"evidence_refs"`
	Rationale     string   `json:"rationale"`
	TimestampNS   int64    `json:"timestamp_ns"`
}

func (v AdjudicationVote) RecordKind() string { return KindAdjudicationVote }

func (v AdjudicationVote) Validate() error {
	if v.Kind != KindAdjudicationVote {
		return fmt.Errorf("%w: kind %q != %q", ErrInvalidAdjudication, v.Kind, KindAdjudicationVote)
	}
	if err := wire.ValidateID(v.VoteID); err != nil {
		return fmt.Errorf("%w: vote_id: %v", ErrInvalidAdjudication, err)
	}
	if err := validateNonZeroSHA(v.PairKey); err != nil {
		return fmt.Errorf("%w: pair_key: %v", ErrInvalidAdjudication, err)
	}
	if err := wire.ValidateEnum("adjudication.task_track", v.TaskTrack, ValidTracks()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidAdjudication, err)
	}
	if err := wire.ValidateID(v.AdjudicatorID); err != nil {
		return fmt.Errorf("%w: adjudicator_id: %v", ErrInvalidAdjudication, err)
	}
	if v.SourceKind != wire.ProofSourceHuman && v.SourceKind != wire.ProofSourceFixture {
		return fmt.Errorf("%w: invalid source_kind %q", ErrInvalidAdjudication, v.SourceKind)
	}
	if err := wire.ValidateEnum("adjudication.origin", v.Origin, wire.ValidOrigins()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidAdjudication, err)
	}
	if v.SourceKind == wire.ProofSourceFixture && v.Origin != wire.OriginFixture {
		return fmt.Errorf("%w: adjudication vote %q", ErrSyntheticMasquerade, v.VoteID)
	}
	if err := wire.ValidateEnum("adjudication.decision", v.Decision, ValidUnblindedOutcomes()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidAdjudication, err)
	}
	if len(v.EvidenceRefs) == 0 {
		return fmt.Errorf("%w: evidence_refs must be non-empty", ErrInvalidAdjudication)
	}
	for _, ref := range v.EvidenceRefs {
		if err := wire.ValidateID(ref); err != nil {
			return fmt.Errorf("%w: evidence_refs: %v", ErrInvalidAdjudication, err)
		}
	}
	if strings.TrimSpace(v.Rationale) == "" {
		return fmt.Errorf("%w: rationale must not be empty", ErrInvalidAdjudication)
	}
	if v.TimestampNS < 0 {
		return fmt.Errorf("%w: timestamp_ns %d must be >= 0", ErrInvalidAdjudication, v.TimestampNS)
	}
	return nil
}

// BehaviorReceipt wraps a pinned browser tool proof envelope for one arm and
// one surface. It is never merged into visual ballot tallies.
type BehaviorReceipt struct {
	Kind                 string     `json:"kind"`
	PairKey              string     `json:"pair_key"`
	ArmRole              string     `json:"arm_role"` // treatment | baseline
	TaskTrack            string     `json:"task_track"`
	Surface              string     `json:"surface"`
	Width                int64      `json:"width"`
	Height               int64      `json:"height"`
	ZoomPct              int64      `json:"zoom_pct"`
	KeyboardOnly         bool       `json:"keyboard_only"`
	ExpectedToolchainSHA string     `json:"expected_toolchain_sha"`
	Proof                wire.Proof `json:"proof"`
}

func (r BehaviorReceipt) RecordKind() string { return KindBehaviorReceipt }

func (r BehaviorReceipt) Validate() error {
	if r.Kind == KindVisualBallot {
		return fmt.Errorf("%w: received visual ballot where behavior receipt is required", ErrKindSeparation)
	}
	if r.Kind != KindBehaviorReceipt {
		return fmt.Errorf("%w: kind %q != %q", ErrInvalidBehaviorReceipt, r.Kind, KindBehaviorReceipt)
	}
	if err := validateNonZeroSHA(r.PairKey); err != nil {
		return fmt.Errorf("%w: pair_key: %v", ErrInvalidBehaviorReceipt, err)
	}
	if r.ArmRole != RoleTreatment && r.ArmRole != RoleBaseline {
		return fmt.Errorf("%w: invalid arm_role %q", ErrInvalidBehaviorReceipt, r.ArmRole)
	}
	if err := wire.ValidateEnum("behavior_receipt.task_track", r.TaskTrack, ValidTracks()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBehaviorReceipt, err)
	}
	spec, ok := SurfaceSpecFor(r.Surface)
	if !ok {
		return fmt.Errorf("%w: unknown surface %q", ErrIncompleteSurfaces, r.Surface)
	}
	if r.Width != spec.Width || r.Height != spec.Height || r.ZoomPct != spec.ZoomPct || r.KeyboardOnly != spec.KeyboardOnly {
		return fmt.Errorf("%w: surface %q spec mismatch", ErrIncompleteSurfaces, r.Surface)
	}
	if err := validateNonZeroSHA(r.ExpectedToolchainSHA); err != nil {
		return fmt.Errorf("%w: expected_toolchain_sha: %v", ErrInvalidBehaviorReceipt, err)
	}
	if r.Proof.SourceKind == wire.ProofSourceHuman {
		return fmt.Errorf("%w: automated behavior receipt cannot carry human source_kind", ErrKindSeparation)
	}
	if err := checkNoUploadURI(r.Proof.ReceiptRef); err != nil {
		return fmt.Errorf("%w: proof.receipt_ref: %w", ErrInvalidBehaviorReceipt, err)
	}
	return nil
}

// DecodeBehaviorReceiptStrict strictly decodes raw JSON into a BehaviorReceipt,
// explicitly rejecting visual ballot JSON with ErrKindSeparation.
func DecodeBehaviorReceiptStrict(raw []byte) (BehaviorReceipt, error) {
	kind, err := wire.DecodeKind(raw)
	if err != nil {
		return BehaviorReceipt{}, fmt.Errorf("%w: %v", ErrInvalidBehaviorReceipt, err)
	}
	if kind == KindVisualBallot {
		return BehaviorReceipt{}, fmt.Errorf("%w: cannot decode %q as behavior receipt", ErrKindSeparation, kind)
	}
	var r BehaviorReceipt
	if err := wire.DecodeStrict(raw, &r); err != nil {
		return BehaviorReceipt{}, err
	}
	return r, nil
}

// PanelInput bundles all blinded presentations, private join keys, visual ballots,
// independent adjudication votes, and separate browser behavior receipts.
type PanelInput struct {
	Config           ScheduleConfig        `json:"config"`
	Pairs            []PairSpec            `json:"pairs"`
	Presentations    []BlindedPresentation `json:"presentations"`
	Keys             []BlindingKey         `json:"keys"`
	Ballots          []Ballot              `json:"ballots"`
	Adjudications    []AdjudicationVote    `json:"adjudications"`
	BehaviorReceipts []BehaviorReceipt     `json:"behavior_receipts"`
}

// VoteTally stores unblinded ballot counts for one presentation.
type VoteTally struct {
	Treatment int64 `json:"treatment"`
	Baseline  int64 `json:"baseline"`
	Tie       int64 `json:"tie"`
	Total     int64 `json:"total"`
}

// PairVisualResult records the unblinded visual result for exactly ONE root pair.
// Mirrored pairs appear inside MirrorCheck and never increment sample counts.
type PairVisualResult struct {
	PairKey              string    `json:"pair_key"`
	FamilyID             string    `json:"family_id"`
	CaseID               string    `json:"case_id"`
	TaskTrack            string    `json:"task_track"`
	PrimaryPresentation  string    `json:"primary_presentation_id"`
	MirrorPresentation   string    `json:"mirror_presentation_id"`
	HasMirror            bool      `json:"has_mirror"`
	PrimaryVotes         VoteTally `json:"primary_votes"`
	MirrorVotes          VoteTally `json:"mirror_votes"`
	MajorityDiagnostic   string    `json:"majority_diagnostic"`
	HadDisagreement      bool      `json:"had_disagreement"`
	MirrorInconsistent   bool      `json:"mirror_inconsistent"`
	AdjudicationRequired bool      `json:"adjudication_required"`
	AdjudicatorCount     int64     `json:"adjudicator_count"`
	Adjudication         string    `json:"adjudication"`  // auto | agreed | hold
	FinalOutcome         string    `json:"final_outcome"` // treatment | baseline | tie | pending_adjudication | unscored
	Reason               string    `json:"reason"`
	CountedAsSample      bool      `json:"counted_as_sample"`
}

// MirrorCheck records within-judge and pair-level A/B reversal consistency.
type MirrorCheck struct {
	PairKey             string `json:"pair_key"`
	TaskTrack           string `json:"task_track"`
	PrimaryPresentation string `json:"primary_presentation_id"`
	MirrorPresentation  string `json:"mirror_presentation_id"`
	MatchedJudges       int64  `json:"matched_judges"`
	ConsistentJudges    int64  `json:"consistent_judges"`
	InconsistentJudges  int64  `json:"inconsistent_judges"`
	RepeatedSlotA       int64  `json:"repeated_slot_a"`
	RepeatedSlotB       int64  `json:"repeated_slot_b"`
	PairConsensusMatch  bool   `json:"pair_consensus_match"`
	Consistent          bool   `json:"consistent"`
}

// PositionCheckSummary aggregates A/B reversal consistency across mirrored pairs.
type PositionCheckSummary struct {
	MirrorPairCount         int64  `json:"mirror_pair_count"`
	ActualMirrorBP          int64  `json:"actual_mirror_bp"`
	MeetsConfiguredRate     bool   `json:"meets_configured_rate"`
	ConsistentMirrorPairs   int64  `json:"consistent_mirror_pairs"`
	InconsistentMirrorPairs int64  `json:"inconsistent_mirror_pairs"`
	PairConsistencyBP       *int64 `json:"pair_consistency_bp"`
	MatchedJudgeChecks      int64  `json:"matched_judge_checks"`
	ConsistentJudgeChecks   int64  `json:"consistent_judge_checks"`
	InconsistentJudgeChecks int64  `json:"inconsistent_judge_checks"`
	JudgeConsistencyBP      *int64 `json:"judge_consistency_bp"`
	RepeatedSlotACount      int64  `json:"repeated_slot_a_count"`
	RepeatedSlotBCount      int64  `json:"repeated_slot_b_count"`
}

// TrackVisualSummary aggregates visual pairwise results for one track (or overall).
// Mirrored pairs are strictly excluded from RootPairCount and SampleCount.
type TrackVisualSummary struct {
	Track                   string `json:"track"`
	RootPairCount           int64  `json:"root_pair_count"`
	UniqueFamilyCount       int64  `json:"unique_family_count"`
	SampleCount             int64  `json:"sample_count"` // always == RootPairCount (mirrors never counted twice)
	MirrorPairCount         int64  `json:"mirror_pair_count"`
	PrimaryBallotCount      int64  `json:"primary_ballot_count"`
	MirrorBallotCount       int64  `json:"mirror_ballot_count"`
	WinsTreatment           int64  `json:"wins_treatment"`
	WinsBaseline            int64  `json:"wins_baseline"`
	Ties                    int64  `json:"ties"`
	PendingAdjudication     int64  `json:"pending_adjudication"`
	Unscored                int64  `json:"unscored"`
	AutoResolvedCount       int64  `json:"auto_resolved_count"`
	AdjudicatedAgreedCount  int64  `json:"adjudicated_agreed_count"`
	AdjudicationRequiredCnt int64  `json:"adjudication_required_count"`
	TreatmentWinRateBP      *int64 `json:"treatment_win_rate_bp"` // nil when 0 decided pairs
}

// ArmBehaviorStatus summarizes automated browser receipt outcomes for one arm of a pair.
type ArmBehaviorStatus struct {
	ArmRole         string   `json:"arm_role"`
	PassedSurfaces  []string `json:"passed_surfaces"`
	FailedSurfaces  []string `json:"failed_surfaces"`
	UnknownSurfaces []string `json:"unknown_surfaces"`
	MissingSurfaces []string `json:"missing_surfaces"`
	Outcome         string   `json:"outcome"` // pass | fail | unscored
	Reason          string   `json:"reason"`
}

// PairBehaviorResult reports automated browser behavior status separately from visual ballots.
type PairBehaviorResult struct {
	PairKey   string            `json:"pair_key"`
	TaskTrack string            `json:"task_track"`
	Treatment ArmBehaviorStatus `json:"treatment"`
	Baseline  ArmBehaviorStatus `json:"baseline"`
}

// TrackBehaviorSummary aggregates automated browser behavior outcomes separately from visual tallies.
type TrackBehaviorSummary struct {
	Track              string `json:"track"`
	ReceiptCount       int64  `json:"receipt_count"`
	TreatmentPass      int64  `json:"treatment_pass"`
	TreatmentFail      int64  `json:"treatment_fail"`
	TreatmentUnscored  int64  `json:"treatment_unscored"`
	BaselinePass       int64  `json:"baseline_pass"`
	BaselineFail       int64  `json:"baseline_fail"`
	BaselineUnscored   int64  `json:"baseline_unscored"`
	DiscrepantWithVis  int64  `json:"discrepant_with_visual_winner"`
	MergedIntoVisualBP bool   `json:"merged_into_visual_scores"` // always false
}

// VisualSection holds the isolated visual pairwise panel outputs.
type VisualSection struct {
	Overall       TrackVisualSummary            `json:"overall"`
	ByTrack       map[string]TrackVisualSummary `json:"by_track"`
	PositionCheck PositionCheckSummary          `json:"position_check"`
	Pairs         []PairVisualResult            `json:"pairs"`
	MirrorChecks  []MirrorCheck                 `json:"mirror_checks"`
}

// BehaviorSection holds the isolated automated browser receipt outputs.
type BehaviorSection struct {
	Overall TrackBehaviorSummary            `json:"overall"`
	ByTrack map[string]TrackBehaviorSummary `json:"by_track"`
	Pairs   []PairBehaviorResult            `json:"pairs"`
}

// PanelReport is the canonical, deterministic, input-order-independent output
// of EvaluatePanel, keeping visual ballots and behavior receipts strictly separate.
type PanelReport struct {
	Kind           string          `json:"kind"`
	ProtocolSHA    string          `json:"protocol_sha"`
	Origin         string          `json:"origin"`
	SyntheticOnly  bool            `json:"synthetic_only"`
	Recommendation string          `json:"recommendation"` // hold | hold:synthetic
	Visual         VisualSection   `json:"visual"`
	Behavior       BehaviorSection `json:"behavior"`
	ReportSHA      string          `json:"report_sha"` // canonical SHA-256 excluding report_sha
}

func validateNonZeroSHA(s string) error {
	if err := wire.ValidateSHA256(s); err != nil {
		return err
	}
	if s == wire.ZeroSHA256 {
		return errors.New("digest must not be all-zero genesis hash")
	}
	return nil
}

func cloneCaptures(in []Capture) []Capture {
	out := make([]Capture, len(in))
	for i, c := range in {
		cp := c
		cp.Metadata = make(map[string]string, len(c.Metadata))
		for k, v := range c.Metadata {
			cp.Metadata[k] = v
		}
		out[i] = cp
	}
	return out
}
