// Package f2 implements F2 ("Make the first word safe"): decoupled audio
// capture startup, first-frame readiness handshake, truthful UI/audible cue
// gating, lifecycle track cleanup, and the offline F2 proof study.
package f2

import "github.com/WillBeebe/catena-labs/cogitamus/ada/f2/internal/f2policy"

//go:generate sh -c "mkdir -p internal/f2policy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package f2policy -o - policy.fari > internal/f2policy/policy_gen.go"

const (
	maxPolicyCount  = 1_000_000_000
	maxPolicyMillis = 3_600_000
)

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return f2policy.FariSourceDigest
}

// CanConfirmReady delegates the first-frame readiness handshake gate to Fari.
func CanConfirmReady(trackLive, trackEnabled, trackUnmuted, contextRunning, timestampsAdvancing bool, confirmedFrames, requiredFrames int, nonZeroProgress, canceled, epochMatch bool) bool {
	if confirmedFrames < 0 || requiredFrames < 0 || confirmedFrames > maxPolicyCount || requiredFrames > maxPolicyCount {
		return false
	}
	res, err := f2policy.TryCanConfirmReady(
		trackLive,
		trackEnabled,
		trackUnmuted,
		contextRunning,
		timestampsAdvancing,
		uint64(confirmedFrames),
		uint64(requiredFrames),
		nonZeroProgress,
		canceled,
		epochMatch,
	)
	return err == nil && res.Ok && res.Val
}

// CanShowListening delegates the "Listening — speak now" transition gate to Fari.
func CanShowListening(readyConfirmed, canceled, permissionDenied, epochMatch, activeTurn bool) bool {
	return approved(f2policy.TryCanShowListening(readyConfirmed, canceled, permissionDenied, epochMatch, activeTurn))
}

// CanPlayReadyTone delegates optional audible ready-cue gating to Fari.
func CanPlayReadyTone(toneEnabled, toneMuted, readyConfirmed, captureLive, canceled, permissionDenied, epochMatch bool) bool {
	return approved(f2policy.TryCanPlayReadyTone(toneEnabled, toneMuted, readyConfirmed, captureLive, canceled, permissionDenied, epochMatch))
}

// ShouldReleaseTracks delegates media track teardown policy to Fari.
func ShouldReleaseTracks(singleTurnDone, continuousMode, continuousConsented, ended, tabHidden, navigated, routeChanged, permissionLost, deviceError, canceled bool) bool {
	return approved(f2policy.TryShouldReleaseTracks(
		singleTurnDone,
		continuousMode,
		continuousConsented,
		ended,
		tabHidden,
		navigated,
		routeChanged,
		permissionLost,
		deviceError,
		canceled,
	))
}

// ShouldStopLateTrack delegates late-arriving track cleanup to Fari.
func ShouldStopLateTrack(canceled, epochMatch, sessionActive bool) bool {
	return approved(f2policy.TryShouldStopLateTrack(canceled, epochMatch, sessionActive))
}

// IsProlongedZeroStall delegates hardware-dead zero-frame stall detection to Fari.
func IsProlongedZeroStall(zeroFrames, thresholdFrames int, hasAnyNonZero bool) bool {
	if zeroFrames < 0 || thresholdFrames < 0 || zeroFrames > maxPolicyCount || thresholdFrames > maxPolicyCount {
		return false
	}
	res, err := f2policy.TryIsProlongedZeroStall(uint64(zeroFrames), uint64(thresholdFrames), hasAnyNonZero)
	return err == nil && res.Ok && res.Val
}

// ShouldTimeoutStartup delegates bounded permission/device startup timeout to Fari.
func ShouldTimeoutStartup(elapsedMS, budgetMS int, readyConfirmed, canceled bool) bool {
	if elapsedMS < 0 || budgetMS < 0 || elapsedMS > maxPolicyMillis || budgetMS > maxPolicyMillis {
		return false
	}
	res, err := f2policy.TryShouldTimeoutStartup(uint64(elapsedMS), uint64(budgetMS), readyConfirmed, canceled)
	return err == nil && res.Ok && res.Val
}

// CanSubmitTurn delegates turn-submission echo-safety gating to Fari.
func CanSubmitTurn(hasUserSpeech, cueEchoOnly, readyConfirmed, canceled, epochMatch bool) bool {
	return approved(f2policy.TryCanSubmitTurn(hasUserSpeech, cueEchoOnly, readyConfirmed, canceled, epochMatch))
}

// ShouldDropBetweenTurnAudio delegates continuous-mode between-turn drop gating to Fari.
func ShouldDropBetweenTurnAudio(continuousMode, betweenTurns bool) bool {
	return approved(f2policy.TryShouldDropBetweenTurnAudio(continuousMode, betweenTurns))
}

// IsRecoverableOnset delegates pre-first-frame negative control gating to Fari.
func IsRecoverableOnset(speechStartNS, firstAvailableFrameNS int64) bool {
	return approved(f2policy.TryIsRecoverableOnset(speechStartNS >= firstAvailableFrameNS))
}
