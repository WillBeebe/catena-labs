// Package turn implements the Ada 07 server-side session lifecycle, isolated
// speculative draft registry, deterministic fake ASR/LLM/renderer providers,
// Fari-backed state-transition policies, and HTTP/NDJSON + relay protocol.
package turn

import "github.com/WillBeebe/catena-labs/cogitamus/ada/turn/internal/turnpolicy"

//go:generate sh -c "mkdir -p internal/turnpolicy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package turnpolicy -o - policy.fari > internal/turnpolicy/policy_gen.go"

const maxPolicyCount = 1_000_000_000

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return turnpolicy.FariSourceDigest
}

// AdmitPreview evaluates the Fari 5 admit_preview pure fn. Negative or out-of-range counts fail closed.
func AdmitPreview(
	specEnabled bool,
	activeDrafts, maxDrafts, attempts, maxAttempts int,
	finalOrAckPending, fenced, expired, wavValid bool,
) bool {
	if activeDrafts < 0 || maxDrafts < 0 || attempts < 0 || maxAttempts < 0 ||
		activeDrafts > maxPolicyCount || maxDrafts > maxPolicyCount ||
		attempts > maxPolicyCount || maxAttempts > maxPolicyCount {
		return false
	}
	res, err := turnpolicy.TryAdmitPreview(
		specEnabled,
		uint64(activeDrafts),
		uint64(maxDrafts),
		uint64(attempts),
		uint64(maxAttempts),
		finalOrAckPending,
		fenced,
		expired,
		wavValid,
	)
	return err == nil && res.Ok && res.Val
}

// CanPromote evaluates the Fari 5 can_promote pure fn.
func CanPromote(
	draftPresent, revisionMatch, genMatch, contextMatch, modelMatch, promptMatch,
	wavExactMatch, fenced, expired, alreadyPromoted bool,
) bool {
	return approved(turnpolicy.TryCanPromote(
		draftPresent,
		revisionMatch,
		genMatch,
		contextMatch,
		modelMatch,
		promptMatch,
		wavExactMatch,
		fenced,
		expired,
		alreadyPromoted,
	))
}

// CanCommitAck evaluates the Fari 5 can_commit_ack pure fn.
func CanCommitAck(turnFinished, playbackOK, alreadyAcked, stopped, cleared, epochMatch bool) bool {
	return approved(turnpolicy.TryCanCommitAck(
		turnFinished,
		playbackOK,
		alreadyAcked,
		stopped,
		cleared,
		epochMatch,
	))
}

// CanAcceptPresented evaluates the Fari 5 can_accept_presented pure fn.
func CanAcceptPresented(isDraft, epochMatch, turnValid bool) bool {
	return approved(turnpolicy.TryCanAcceptPresented(isDraft, epochMatch, turnValid))
}

// CanRetryAdopted evaluates the Fari 5 can_retry_adopted pure fn. Negative or out-of-range counts fail closed.
func CanRetryAdopted(firstEventEmitted bool, retriesUsed int) bool {
	if retriesUsed < 0 || retriesUsed > maxPolicyCount {
		return false
	}
	res, err := turnpolicy.TryCanRetryAdopted(firstEventEmitted, uint64(retriesUsed))
	return err == nil && res.Ok && res.Val
}

// Pure Go reference implementations retained for Go-vs-Fari equivalence tests.
func admitPreviewRef(
	specEnabled bool,
	activeDrafts, maxDrafts, attempts, maxAttempts int,
	finalOrAckPending, fenced, expired, wavValid bool,
) bool {
	if activeDrafts < 0 || maxDrafts < 0 || attempts < 0 || maxAttempts < 0 ||
		activeDrafts > maxPolicyCount || maxDrafts > maxPolicyCount ||
		attempts > maxPolicyCount || maxAttempts > maxPolicyCount {
		return false
	}
	return specEnabled &&
		activeDrafts < maxDrafts &&
		attempts < maxAttempts &&
		!finalOrAckPending &&
		!fenced &&
		!expired &&
		wavValid
}

func canPromoteRef(
	draftPresent, revisionMatch, genMatch, contextMatch, modelMatch, promptMatch,
	wavExactMatch, fenced, expired, alreadyPromoted bool,
) bool {
	return draftPresent &&
		revisionMatch &&
		genMatch &&
		contextMatch &&
		modelMatch &&
		promptMatch &&
		wavExactMatch &&
		!fenced &&
		!expired &&
		!alreadyPromoted
}

func canCommitAckRef(turnFinished, playbackOK, alreadyAcked, stopped, cleared, epochMatch bool) bool {
	return turnFinished && playbackOK && !alreadyAcked && !stopped && !cleared && epochMatch
}

func canAcceptPresentedRef(isDraft, epochMatch, turnValid bool) bool {
	return !isDraft && epochMatch && turnValid
}

func canRetryAdoptedRef(firstEventEmitted bool, retriesUsed int) bool {
	if retriesUsed < 0 || retriesUsed > maxPolicyCount {
		return false
	}
	return !firstEventEmitted && retriesUsed == 0
}
