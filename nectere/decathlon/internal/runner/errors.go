// Package runner implements deterministic paired-slot planning, blinded slot
// shuffling, offline fixture-only playback via a fake transport, participant
// identity-chain stability checks, and cooperative cancellation for the
// Catena Model Decathlon offline lab.
//
// This package never reads oracle bytes, never makes network or live provider
// calls, never selects winners, and contains no init() functions.
package runner

import "errors"

// Sentinel errors returned by runner planning, identity, transport, and replay.
var (
	ErrNonFixtureMode       = errors.New("runner: non-fixture mode refused; offline lab allows fixture mode only")
	ErrInvalidPlan          = errors.New("runner: invalid plan specification")
	ErrDuplicateSlot        = errors.New("runner: duplicate slot_id in plan")
	ErrMissingFixture       = errors.New("runner: no fixture registered for packet")
	ErrIdentityUnknown      = errors.New("runner: participant identity unknown")
	ErrMixedIdentity        = errors.New("runner: mixed participant model chain detected")
	ErrPolicyBlocked        = errors.New("runner: slot blocked by admission policy")
	ErrBudgetBlocked        = errors.New("runner: slot blocked by budget reservation")
	ErrCancelled            = errors.New("runner: execution cancelled")
	ErrTransportFault       = errors.New("runner: fake transport injected fault")
	ErrAttemptLimitExceeded = errors.New("runner: attempt limit exceeded")
)
