// Package spec freezes the bounded Go contracts, scene vocabularies,
// canonical SHA-256 helpers, and pinned manifest for Cogitamus resilient
// intelligence experiments (resilience-v1).
//
// All types and helpers in package spec use the Go standard library only.
package spec

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec/internal/specw5"
)

const (
	// ContractVersion pins the frozen resilient intelligence contract version.
	ContractVersion = "resilience-v1"

	// Unknown is the explicit abstention token at index 0 of every scene vocabulary.
	Unknown = "unknown"

	// MaxIDLen bounds identifiers across all bounded contracts.
	MaxIDLen = 128

	// MaxLabelLen bounds short ASCII descriptive tags (such as scope limitations).
	MaxLabelLen = 160

	// MaxContractBytes bounds canonical JSON payloads accepted by DecodeCanonical.
	MaxContractBytes = 64 * 1024
)

// Scene vocabularies derived from memoria/scene and extended with explicit
// horizontal and vertical axes for resilience-v1. Each vocabulary starts with
// Unknown ("unknown").
var (
	objectVocab = strings.Fields("unknown person hand face shirt hat glasses watch ring shoe bag backpack wallet phone tablet laptop monitor keyboard mouse headphones microphone speaker remote camera cable charger controller cup mug glass bottle can bowl plate spoon fork knife apple banana orange fruit food box book notebook paper pen pencil card keys plant flower chair desk table couch door window lamp clock screen toy ball tool guitar dog cat animal car bicycle wall floor ceiling room background")
	colorVocab  = strings.Fields("unknown black white gray red orange yellow green blue purple pink brown beige teal silver gold transparent multicolor")
	horizVocab  = strings.Fields("unknown left center right")
	vertVocab   = strings.Fields("unknown top center bottom")
	posVocab    = strings.Fields("unknown left right center top bottom")
	actionVocab = strings.Fields("unknown still held moving raised lowered open closed")
	boolVocab   = strings.Fields("unknown yes no")
)

// Objects returns an independent copy of the closed object vocabulary.
func Objects() []string { return slices.Clone(objectVocab) }

// Colors returns an independent copy of the closed color vocabulary.
func Colors() []string { return slices.Clone(colorVocab) }

// Horizontals returns an independent copy of the closed horizontal-axis vocabulary.
func Horizontals() []string { return slices.Clone(horizVocab) }

// Verticals returns an independent copy of the closed vertical-axis vocabulary.
func Verticals() []string { return slices.Clone(vertVocab) }

// Positions returns an independent copy of the historical single-axis position vocabulary.
func Positions() []string { return slices.Clone(posVocab) }

// Actions returns an independent copy of the closed action vocabulary.
func Actions() []string { return slices.Clone(actionVocab) }

// Booleans returns an independent copy of the closed boolean probe answer vocabulary.
func Booleans() []string { return slices.Clone(boolVocab) }

// SceneVocabulary returns independent slices for every closed scene vocabulary.
func SceneVocabulary() map[string][]string {
	return map[string][]string{
		"object":     Objects(),
		"color":      Colors(),
		"horizontal": Horizontals(),
		"vertical":   Verticals(),
		"position":   Positions(),
		"action":     Actions(),
		"boolean":    Booleans(),
	}
}

func packBoundedUTF8(s string, maxBytes int) (string, bool, bool) {
	validUTF8 := utf8.ValidString(s)
	tooLong := len(s) > maxBytes
	if !validUTF8 || tooLong {
		return "", tooLong, validUTF8
	}
	return s, false, true
}

func evalBoolF5(fn func(string, bool, bool) (bool, error), s string, maxBytes int) bool {
	val, tooLong, validUTF8 := packBoundedUTF8(s, maxBytes)
	ok, err := fn(val, tooLong, validUTF8)
	if err != nil {
		return false
	}
	return ok
}

// IsValidObject reports whether v is in the closed object vocabulary.
func IsValidObject(v string) bool { return evalBoolF5(specw5.TryIsValidObject, v, 32) }

// IsValidColor reports whether v is in the closed color vocabulary.
func IsValidColor(v string) bool { return evalBoolF5(specw5.TryIsValidColor, v, 32) }

// IsValidHorizontal reports whether v is in the closed horizontal-axis vocabulary.
func IsValidHorizontal(v string) bool { return evalBoolF5(specw5.TryIsValidHorizontal, v, 16) }

// IsValidVertical reports whether v is in the closed vertical-axis vocabulary.
func IsValidVertical(v string) bool { return evalBoolF5(specw5.TryIsValidVertical, v, 16) }

// IsValidPosition reports whether v is in the historical single-axis position vocabulary.
func IsValidPosition(v string) bool { return evalBoolF5(specw5.TryIsValidPosition, v, 16) }

// IsValidAction reports whether v is in the closed action vocabulary.
func IsValidAction(v string) bool { return evalBoolF5(specw5.TryIsValidAction, v, 16) }

// IsValidBoolean reports whether v is in the closed boolean answer vocabulary.
func IsValidBoolean(v string) bool { return evalBoolF5(specw5.TryIsValidBoolean, v, 16) }

// IsValidAnswer reports whether v is a valid bounded probe answer or Unknown.
func IsValidAnswer(v string) bool { return evalBoolF5(specw5.TryIsValidAnswer, v, 32) }

// SplitPosition projects a historical single-field position ("", "unknown",
// "left", "right", "center", "top", "bottom") into bounded horizontal and
// vertical axes.
func SplitPosition(pos string) (horizontal, vertical string, err error) {
	val, tooLong, validUTF8 := packBoundedUTF8(pos, 16)
	out, callErr := specw5.TrySplitPosition(val, tooLong, validUTF8)
	if callErr != nil || !out.Ok {
		return "", "", fmt.Errorf("%w: position %q", ErrInvalidVocab, pos)
	}
	return out.Horizontal, out.Vertical, nil
}

// EstimateField identifies one bounded attribute of an Estimate.
type EstimateField string

const (
	FieldObject     EstimateField = "object"
	FieldColor      EstimateField = "color"
	FieldHorizontal EstimateField = "horizontal"
	FieldVertical   EstimateField = "vertical"
	FieldAction     EstimateField = "action"
)

// Valid reports whether f names one of the five Estimate attributes.
func (f EstimateField) Valid() bool {
	return evalBoolF5(specw5.TryIsValidEstimateField, string(f), 16)
}

// ValidateSceneField verifies that value belongs to field's closed scene vocabulary.
func ValidateSceneField(field EstimateField, value string) error {
	fVal, fTL, fVU := packBoundedUTF8(string(field), 16)
	vVal, vTL, vVU := packBoundedUTF8(value, 32)
	code, err := specw5.TryValidateSceneField(fVal, fTL, fVU, vVal, vTL, vVU)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidVocab, err)
	}
	switch code {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("%w: invalid object %q", ErrInvalidVocab, value)
	case 2:
		return fmt.Errorf("%w: invalid color %q", ErrInvalidVocab, value)
	case 3:
		return fmt.Errorf("%w: invalid horizontal %q", ErrInvalidVocab, value)
	case 4:
		return fmt.Errorf("%w: invalid vertical %q", ErrInvalidVocab, value)
	case 5:
		return fmt.Errorf("%w: invalid action %q", ErrInvalidVocab, value)
	default:
		return fmt.Errorf("%w: unknown field %q", ErrInvalidVocab, field)
	}
}

// WorldSplit identifies dataset split ownership. Only SplitPractice is eligible
// for PracticeOutcome learning updates.
type WorldSplit string

const (
	SplitDevelopment  WorldSplit = "development"
	SplitPractice     WorldSplit = "practice"
	SplitSelection    WorldSplit = "selection"
	SplitConfirmation WorldSplit = "confirmation"
	SplitReplication  WorldSplit = "replication"
)

// Valid reports whether s is a defined world split.
func (s WorldSplit) Valid() bool { return evalBoolF5(specw5.TryIsValidWorldSplit, string(s), 32) }

// ExecutionMode identifies how an episode was run.
type ExecutionMode string

const (
	ModeReplay               ExecutionMode = "replay"
	ModeCounterfactualReplay ExecutionMode = "counterfactual_replay"
	ModeLiveTrial            ExecutionMode = "live_trial"
)

// Valid reports whether m is a defined execution mode.
func (m ExecutionMode) Valid() bool { return evalBoolF5(specw5.TryIsValidExecutionMode, string(m), 32) }

// ReviewMode controls pass-two challenge delivery between active checks.
type ReviewMode string

const (
	ReviewPrivate     ReviewMode = "private"
	ReviewOverlapping ReviewMode = "overlapping"
)

// Valid reports whether m is a defined review mode.
func (m ReviewMode) Valid() bool { return evalBoolF5(specw5.TryIsValidReviewMode, string(m), 16) }

// NoiseRegime identifies the evaluator's observation corruption regime.
type NoiseRegime string

const (
	NoiseClean       NoiseRegime = "clean"
	NoiseIndependent NoiseRegime = "independent"
	NoiseShared      NoiseRegime = "shared"
)

// Valid reports whether n is a defined noise regime.
func (n NoiseRegime) Valid() bool { return evalBoolF5(specw5.TryIsValidNoiseRegime, string(n), 16) }

// WorkloadKind identifies one supported benchmark workload.
type WorkloadKind string

const (
	WorkloadScene   WorkloadKind = "scene"
	WorkloadBooks   WorkloadKind = "books"
	WorkloadVinyl   WorkloadKind = "vinyl"
	WorkloadRuntime WorkloadKind = "runtime"
)

// Valid reports whether w is a supported workload.
func (w WorkloadKind) Valid() bool { return evalBoolF5(specw5.TryIsValidWorkloadKind, string(w), 16) }

// SwitchRole identifies one of the four experimental control checks (D, N, L, C).
type SwitchRole string

const (
	SwitchDepth      SwitchRole = "D"
	SwitchNoise      SwitchRole = "N"
	SwitchLateral    SwitchRole = "L"
	SwitchThreeSixty SwitchRole = "C"
)

// Valid reports whether r is one of D, N, L, or C.
func (r SwitchRole) Valid() bool { return evalBoolF5(specw5.TryIsValidSwitchRole, string(r), 8) }

// SlotID identifies a logical role slot in a neighborhood or host.
type SlotID string

const (
	SlotPrimary   SlotID = "P"
	SlotAlternate SlotID = "A"
	SlotDepth     SlotID = "D"
	SlotNoise     SlotID = "N"
	SlotLateral   SlotID = "L"
	Slot360       SlotID = "C"
	SlotHost      SlotID = "host"
	SlotResolver  SlotID = "resolver"
	SlotReader    SlotID = "reader"
	SlotMemoria   SlotID = "memoria"
)

// Valid reports whether s is a defined logical slot.
func (s SlotID) Valid() bool { return evalBoolF5(specw5.TryIsValidSlotId, string(s), 16) }

// IsNeighborhoodSlot reports whether s is one of the six worker slots P, A, D, N, L, C.
func (s SlotID) IsNeighborhoodSlot() bool {
	return evalBoolF5(specw5.TryIsNeighborhoodSlot, string(s), 16)
}

// EstimateRole captures role semantics without exposing worker or model identity.
type EstimateRole string

const (
	RolePrimary   EstimateRole = "primary"
	RoleAlternate EstimateRole = "alternate"
	RoleResolver  EstimateRole = "resolver"
)

// Valid reports whether r is a valid estimate role.
func (r EstimateRole) Valid() bool { return evalBoolF5(specw5.TryIsValidEstimateRole, string(r), 16) }

// EstimateStatus captures whether an estimate revision is tentative, resolved,
// retracted, or abstained.
type EstimateStatus string

const (
	StatusTentative EstimateStatus = "tentative"
	StatusResolved  EstimateStatus = "resolved"
	StatusRetracted EstimateStatus = "retracted"
	StatusAbstained EstimateStatus = "abstained"
)

// Valid reports whether s is a valid estimate status.
func (s EstimateStatus) Valid() bool {
	return evalBoolF5(specw5.TryIsValidEstimateStatus, string(s), 16)
}

// ObservationStatus captures whether an observation is available, missing, or expired.
type ObservationStatus string

const (
	ObsAvailable ObservationStatus = "available"
	ObsMissing   ObservationStatus = "missing"
	ObsExpired   ObservationStatus = "expired"
)

// Valid reports whether s is a valid observation status.
func (s ObservationStatus) Valid() bool {
	return evalBoolF5(specw5.TryIsValidObservationStatus, string(s), 16)
}

// ChallengeReason enumerates closed reason codes for control challenges.
type ChallengeReason string

const (
	ReasonMissingDependency ChallengeReason = "missing_dependency"
	ReasonAxisMismatch      ChallengeReason = "axis_mismatch"
	ReasonLineageBreak      ChallengeReason = "lineage_break"
	ReasonSubjectMismatch   ChallengeReason = "subject_mismatch"
	ReasonStaleReference    ChallengeReason = "stale_reference"
	ReasonCorroboratedDepth ChallengeReason = "corroborated_depth"
	ReasonTransientOutlier  ChallengeReason = "transient_outlier"
	ReasonSustainedChange   ChallengeReason = "sustained_change"
	ReasonFlickerRepair     ChallengeReason = "flicker_repair"
	ReasonUnreliableWindow  ChallengeReason = "unreliable_window"
	ReasonCorroboration     ChallengeReason = "corroboration"
	ReasonPeerContradiction ChallengeReason = "peer_contradiction"
	ReasonSharedOriginEcho  ChallengeReason = "shared_origin_echo"
	ReasonMirroredFrame     ChallengeReason = "mirrored_frame"
	ReasonRivalExplanation  ChallengeReason = "rival_explanation"
	ReasonReferentShift     ChallengeReason = "referent_shift"
	ReasonReversedOrder     ChallengeReason = "reversed_order"
	ReasonUnresolvedRival   ChallengeReason = "unresolved_rival"
)

// Valid reports whether r is a closed challenge reason code.
func (r ChallengeReason) Valid() bool {
	return evalBoolF5(specw5.TryIsValidChallengeReason, string(r), 32)
}

// AbstentionReason enumerates closed abstention/failure reasons on ViewAnswer.
type AbstentionReason string

const (
	AbstainInsufficientEvidence AbstentionReason = "insufficient_evidence"
	AbstainConflictingEvidence  AbstentionReason = "conflicting_evidence"
	AbstainMissingSource        AbstentionReason = "missing_source"
	AbstainNotObserved          AbstentionReason = "not_observed"
	AbstainStaleEvidence        AbstentionReason = "stale_evidence"
	AbstainUnauthorizedScope    AbstentionReason = "unauthorized_scope"
	AbstainTimeout              AbstentionReason = "timeout"
	AbstainUnavailable          AbstentionReason = "unavailable"
	AbstainMalformed            AbstentionReason = "malformed"
)

// Valid reports whether r is a closed abstention reason.
func (r AbstentionReason) Valid() bool {
	return evalBoolF5(specw5.TryIsValidAbstentionReason, string(r), 32)
}

// IsFailureOrTimeout reports whether r represents a timeout, outage, or malformed reply
// (which receives no abstention credit under protocol.md).
func (r AbstentionReason) IsFailureOrTimeout() bool {
	return evalBoolF5(specw5.TryIsFailureOrTimeout, string(r), 32)
}

// ReceiptStatus captures the execution outcome of one receipted event.
type ReceiptStatus string

const (
	ReceiptOK         ReceiptStatus = "ok"
	ReceiptAbstained  ReceiptStatus = "abstained"
	ReceiptExpired    ReceiptStatus = "expired"
	ReceiptFailed     ReceiptStatus = "failed"
	ReceiptOffline    ReceiptStatus = "offline"
	ReceiptSuppressed ReceiptStatus = "suppressed"
	ReceiptRetracted  ReceiptStatus = "retracted"
)

// Valid reports whether s is a defined receipt status.
func (s ReceiptStatus) Valid() bool {
	return evalBoolF5(specw5.TryIsValidReceiptStatus, string(s), 16)
}

// OriginKind labels whether a receipted output came from a live model, archive,
// synthetic script, or deterministic policy rule.
type OriginKind string

const (
	OriginLive          OriginKind = "live"
	OriginArchived      OriginKind = "archived"
	OriginSynthetic     OriginKind = "synthetic"
	OriginDeterministic OriginKind = "deterministic"
)

// Valid reports whether k is a valid origin kind.
func (k OriginKind) Valid() bool { return evalBoolF5(specw5.TryIsValidOriginKind, string(k), 16) }

// FailureCategory classifies verified practice outcomes for graph diagnosis.
type FailureCategory string

const (
	FailureNone              FailureCategory = "none"
	FailureNeverObserved     FailureCategory = "never_observed"
	FailureIncorrectField    FailureCategory = "incorrect_field"
	FailureMissedRetrieval   FailureCategory = "missed_retrieval"
	FailureFailedJoin        FailureCategory = "failed_join"
	FailureLateAnswer        FailureCategory = "late_answer"
	FailureFalseAnswer       FailureCategory = "false_answer"
	FailureAbstentionCorrect FailureCategory = "abstention_correct"
)

// Valid reports whether c is a defined failure category.
func (c FailureCategory) Valid() bool {
	return evalBoolF5(specw5.TryIsValidFailureCategory, string(c), 32)
}

// IsValidSHA256 reports whether s is a 64-character lowercase hex SHA-256 digest.
func IsValidSHA256(s string) bool { return evalBoolF5(specw5.TryIsValidSha256, s, 64) }

// IsValidID reports whether s is a bounded non-empty ASCII identifier with no
// whitespace or control characters.
func IsValidID(s string) bool { return evalBoolF5(specw5.TryIsValidId, s, MaxIDLen) }

// IsValidLabel reports whether s is a bounded single-line printable ASCII label
// suitable for short metadata (not free-form transcripts or JSON blobs).
func IsValidLabel(s string) bool { return evalBoolF5(specw5.TryIsValidLabel, s, MaxLabelLen) }
