// Package ledger implements the single-writer hash-chained append-only JSONL
// journal, slot state-transition validation, per-bucket native-unit cost
// reservations, deduplication, and fail-closed crash recovery for the offline
// Catena Model Decathlon evaluation lab.
package ledger

import "errors"

// Sentinel errors returned when ledger invariants fail closed.
var (
	ErrConflictingDuplicate = errors.New("ledger: conflicting duplicate event")
	ErrSequenceGap          = errors.New("ledger: sequence number gap or out-of-order")
	ErrBrokenChain          = errors.New("ledger: broken prev_sha hash chain")
	ErrTruncatedTail        = errors.New("ledger: truncated tail requires explicit recovery")
	ErrInvalidTransition    = errors.New("ledger: invalid slot state transition")
	ErrUnsettledSlot        = errors.New("ledger: slot is unsettled (identity_unknown) after post-send crash")
	ErrAlreadyLocked        = errors.New("ledger: journal already locked by another writer")
	ErrClosed               = errors.New("ledger: journal is closed")
	ErrJournalPoisoned      = errors.New("ledger: journal writer poisoned after write/sync failure")

	ErrMissingCap         = errors.New("ledger: missing or zero budget cap")
	ErrBudgetExceeded     = errors.New("ledger: budget cap exceeded")
	ErrUnknownReservation = errors.New("ledger: unknown reservation id")
	ErrAlreadySettled     = errors.New("ledger: reservation already committed or released")
	ErrInvalidCost        = errors.New("ledger: invalid cost record")
)
