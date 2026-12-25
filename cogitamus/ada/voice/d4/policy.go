// Package d4 implements Ada Track D Wave 4 ("D4 · Shape Ada's delivery"):
// bounded expressive voice delivery driven by explicit approved dialogue acts
// (encouragement, correction, curiosity, reassurance, and neutral fallback)
// across all 64 browser voice specialists, with matched -20.0 dBFS loudness,
// unfamiliar-name and strong-sibilant coverage, separate harshness and fatigue
// reporting, strict rejection of unknown styles, personal-trait inference, and
// named-person mimicry, and Fari 5 compiled policy guards.
package d4

import (
	"fmt"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice/d4/internal/d4policy"
)

//go:generate sh -c "mkdir -p internal/d4policy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package d4policy -o - policy.fari > internal/d4policy/policy_gen.go"

const (
	maxPolicyStyleID = 100
	maxPolicyCount   = 1_000_000_000
	maxPolicyMillis  = 60_000

	// Canonical Fari 5 StyleID codes for the 5 explicitly approved delivery styles.
	StyleIDNeutral       = 0
	StyleIDEncouragement = 1
	StyleIDCorrection    = 2
	StyleIDCuriosity     = 3
	StyleIDReassurance   = 4
	StyleIDUnknown       = 99

	// MaxExtraMedianGenMS is the SWARM.md D4 ceiling on extra median generation time vs neutral.
	MaxExtraMedianGenMS = 40

	// MinRequiredListeners is the SWARM.md D4 minimum blind human listener count (3).
	MinRequiredListeners = 3

	// MinMajorityPreferences is the SWARM.md D4 floor on utterance-majority preferences (16/24).
	MinMajorityPreferences = 16
)

func approved(ok bool, err error) bool { return err == nil && ok }

// unwrapPolicyResult maps a Fari 5 Result<Bool, RangeError> (and any runtime
// trap error) into Go's checked (decision, error) convention, preserving the
// distinction between in-range Ok(false) (false, nil) and out-of-range Err
// (false, non-nil error). Public boolean wrappers normalize both via approved().
func unwrapPolicyResult(res d4policy.F5Result[bool, d4policy.RangeError], trapErr error) (bool, error) {
	if trapErr != nil {
		return false, trapErr
	}
	if !res.Ok {
		return false, fmt.Errorf("d4policy range error: %s", res.Err.Tag)
	}
	return res.Val, nil
}

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return d4policy.FariSourceDigest
}

// evalIsApprovedStyle evaluates Fari 5 is_approved_style while preserving
// checked range/sign validation errors separately from in-range Ok(false).
func evalIsApprovedStyle(styleID int, infersPersonalTrait, mimicsNamedPerson bool) (bool, error) {
	if styleID < 0 {
		return false, fmt.Errorf("d4policy negative style_id outside unsigned domain")
	}
	return unwrapPolicyResult(d4policy.TryIsApprovedStyle(
		uint64(styleID),
		infersPersonalTrait,
		mimicsNamedPerson,
	))
}

// IsApprovedStyle evaluates the Fari 5 is_approved_style policy function.
// Only style IDs 0..4 (neutral, encouragement, correction, curiosity, reassurance)
// with infersPersonalTrait == false and mimicsNamedPerson == false are approved.
// Negative or out-of-range style IDs fail closed.
func IsApprovedStyle(styleID int, infersPersonalTrait, mimicsNamedPerson bool) bool {
	return approved(evalIsApprovedStyle(styleID, infersPersonalTrait, mimicsNamedPerson))
}

// evalOfflineD4Ready evaluates Fari 5 offline_d4_ready while preserving
// checked range/sign validation errors separately from in-range Ok(false).
func evalOfflineD4Ready(clippedSamples, wordErrors, extraGenMS int) (bool, error) {
	if clippedSamples < 0 || wordErrors < 0 || extraGenMS < 0 {
		return false, fmt.Errorf("d4policy negative input outside unsigned domain")
	}
	return unwrapPolicyResult(d4policy.TryOfflineD4Ready(
		uint64(clippedSamples),
		uint64(wordErrors),
		uint64(extraGenMS),
	))
}

// OfflineD4Ready evaluates the Fari 5 offline_d4_ready policy function
// (0 clipping, 0 critical-word errors, <= 40 ms extra median generation time).
func OfflineD4Ready(clippedSamples, wordErrors, extraGenMS int) bool {
	return approved(evalOfflineD4Ready(clippedSamples, wordErrors, extraGenMS))
}

// evalAcceptD4Advancement evaluates Fari 5 accept_d4_advancement while preserving
// checked range/sign validation errors separately from in-range Ok(false).
func evalAcceptD4Advancement(clippedSamples, wordErrors, extraGenMS, listeners, majorityWins int) (bool, error) {
	if clippedSamples < 0 || wordErrors < 0 || extraGenMS < 0 || listeners < 0 || majorityWins < 0 {
		return false, fmt.Errorf("d4policy negative input outside unsigned domain")
	}
	return unwrapPolicyResult(d4policy.TryAcceptD4Advancement(
		uint64(clippedSamples),
		uint64(wordErrors),
		uint64(extraGenMS),
		uint64(listeners),
		uint64(majorityWins),
	))
}

// AcceptD4Advancement evaluates the Fari 5 accept_d4_advancement policy function.
// Requires 0 clipping, 0 critical-word loss, <= 40 ms extra median generation time,
// >= 3 human listeners, and >= 16/24 utterance-majority preferences.
// Returns false whenever listeners < 3 or any input is negative/out-of-range.
func AcceptD4Advancement(clippedSamples, wordErrors, extraGenMS, listeners, majorityWins int) bool {
	return approved(evalAcceptD4Advancement(clippedSamples, wordErrors, extraGenMS, listeners, majorityWins))
}

// Pure Go reference implementations retained for Go-vs-Fari corpus equivalence tests.
func isApprovedStyleRef(styleID int, infersPersonalTrait, mimicsNamedPerson bool) bool {
	if styleID < 0 || styleID > maxPolicyStyleID {
		return false
	}
	return styleID <= StyleIDReassurance && !infersPersonalTrait && !mimicsNamedPerson
}

func offlineD4ReadyRef(clippedSamples, wordErrors, extraGenMS int) bool {
	if clippedSamples < 0 || clippedSamples > maxPolicyCount ||
		wordErrors < 0 || wordErrors > maxPolicyCount ||
		extraGenMS < 0 || extraGenMS > maxPolicyMillis {
		return false
	}
	return clippedSamples == 0 && wordErrors == 0 && extraGenMS <= MaxExtraMedianGenMS
}

func acceptD4AdvancementRef(clippedSamples, wordErrors, extraGenMS, listeners, majorityWins int) bool {
	if clippedSamples < 0 || clippedSamples > maxPolicyCount ||
		wordErrors < 0 || wordErrors > maxPolicyCount ||
		extraGenMS < 0 || extraGenMS > maxPolicyMillis ||
		listeners < 0 || listeners > maxPolicyCount ||
		majorityWins < 0 || majorityWins > maxPolicyCount {
		return false
	}
	return clippedSamples == 0 &&
		wordErrors == 0 &&
		extraGenMS <= MaxExtraMedianGenMS &&
		listeners >= MinRequiredListeners &&
		majorityWins >= MinMajorityPreferences
}
