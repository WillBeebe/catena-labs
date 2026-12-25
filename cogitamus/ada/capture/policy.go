// Package capture implements the Ada 07 20 ms frame-cursor speech detector,
// deterministic audio slicing/resampling/WAV framing, and Fari-backed
// speculative preview/revoke/endpoint policy checks.
package capture

import "github.com/WillBeebe/catena-labs/cogitamus/ada/capture/internal/capolicy"

//go:generate sh -c "mkdir -p internal/capolicy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package capolicy -o - policy.fari > internal/capolicy/policy_gen.go"

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return capolicy.FariSourceDigest
}

// CanPreview evaluates the Fari 5 can_preview pure fn. Negative or out-of-range counts fail closed.
func CanPreview(
	enabled, consented, speechActive bool,
	voicedFrames, silenceMS, triggerMS, attempts, maxAttempts int,
	previewActive, ackPending bool,
) bool {
	if voicedFrames < 0 || silenceMS < 0 || triggerMS < 0 || attempts < 0 || maxAttempts < 0 {
		return false
	}
	res, err := capolicy.TryCanPreview(
		enabled,
		consented,
		speechActive,
		uint64(voicedFrames),
		uint64(silenceMS),
		uint64(triggerMS),
		uint64(attempts),
		uint64(maxAttempts),
		previewActive,
		ackPending,
	)
	return err == nil && res.Ok && res.Val
}

// ShouldRevoke evaluates the Fari 5 should_revoke pure fn.
func ShouldRevoke(previewActive, frameVoiced bool) bool {
	return approved(capolicy.TryShouldRevoke(previewActive, frameVoiced))
}

// EndpointReached evaluates the Fari 5 endpoint_reached pure fn. Negative or out-of-range durations fail closed.
func EndpointReached(speechActive bool, silenceMS, gateMS int) bool {
	if silenceMS < 0 || gateMS < 0 {
		return false
	}
	res, err := capolicy.TryEndpointReached(speechActive, uint64(silenceMS), uint64(gateMS))
	return err == nil && res.Ok && res.Val
}

// IsEligibleForSpeculation evaluates the Fari 5 is_eligible_for_speculation pure fn.
// Typed, manual, sample, denied, offline, public-model, ack-pending, and
// incompatible backend routes remain on baseline S0.
func IsEligibleForSpeculation(sourceMic, privateRoute, ackPending, backendCompatible bool) bool {
	return approved(capolicy.TryIsEligibleForSpeculation(sourceMic, privateRoute, ackPending, backendCompatible))
}

// Pure Go reference implementations retained for Go-vs-Fari equivalence tests.
func canPreviewRef(
	enabled, consented, speechActive bool,
	voicedFrames, silenceMS, triggerMS, attempts, maxAttempts int,
	previewActive, ackPending bool,
) bool {
	if voicedFrames < 0 || silenceMS < 0 || triggerMS < 0 || attempts < 0 || maxAttempts < 0 {
		return false
	}
	if voicedFrames > 1_000_000_000 || silenceMS > 1_000_000_000 || triggerMS > 1_000_000_000 ||
		attempts > 1_000_000_000 || maxAttempts > 1_000_000_000 {
		return false
	}
	return enabled &&
		consented &&
		speechActive &&
		voicedFrames >= MinVoicedFrames &&
		triggerMS > 0 &&
		silenceMS >= triggerMS &&
		attempts < maxAttempts &&
		!previewActive &&
		!ackPending
}

func shouldRevokeRef(previewActive, frameVoiced bool) bool {
	return previewActive && frameVoiced
}

func endpointReachedRef(speechActive bool, silenceMS, gateMS int) bool {
	if silenceMS < 0 || gateMS < 0 || silenceMS > 1_000_000_000 || gateMS > 1_000_000_000 {
		return false
	}
	return speechActive && gateMS > 0 && silenceMS >= gateMS
}

func isEligibleForSpeculationRef(sourceMic, privateRoute, ackPending, backendCompatible bool) bool {
	return sourceMic && privateRoute && !ackPending && backendCompatible
}
