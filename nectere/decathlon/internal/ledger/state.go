package ledger

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// SlotState tracks the deterministic lifecycle state of a single slot during
// live append and replay.
type SlotState struct {
	SlotID         string `json:"slot_id"`
	LastEventKind  string `json:"last_event_kind"`
	LastAttemptNo  int64  `json:"last_attempt_no"`
	LastSeq        int64  `json:"last_seq"`
	Dispatched     bool   `json:"dispatched"`
	Observed       bool   `json:"observed"`
	Sealed         bool   `json:"sealed"`
	Graded         bool   `json:"graded"`
	Adjudicated    bool   `json:"adjudicated"`
	Blocked        bool   `json:"blocked"`
	Released       bool   `json:"released"`
	Unsettled      bool   `json:"unsettled"`
	IdentityStatus string `json:"identity_status"`
}

// validTransitions defines the allowed next event kinds from each current state.
// Empty string "" represents the initial state before any event for a slot.
var validTransitions = map[string][]string{
	"": {
		wire.EventFreeze,
	},
	wire.EventFreeze: {
		wire.EventReserve,
		wire.EventPolicyBlock,
		wire.EventBudgetBlock,
	},
	wire.EventReserve: {
		wire.EventResolve,
		wire.EventPolicyBlock,
		wire.EventBudgetBlock,
		wire.EventRelease,
		wire.EventRecovery,
	},
	wire.EventResolve: {
		wire.EventPreflight,
		wire.EventPolicyBlock,
		wire.EventBudgetBlock,
		wire.EventRelease,
		wire.EventRecovery,
	},
	wire.EventPreflight: {
		wire.EventSend,
		wire.EventPolicyBlock,
		wire.EventBudgetBlock,
		wire.EventRelease,
		wire.EventRecovery,
	},
	wire.EventSend: {
		wire.EventObserve,
		wire.EventRecovery,
	},
	wire.EventObserve: {
		wire.EventSeal,
		wire.EventRelease,
	},
	wire.EventSeal: {
		wire.EventGrade,
		wire.EventRelease,
	},
	wire.EventGrade: {
		wire.EventAdjudicate,
	},
	wire.EventAdjudicate: {},
	wire.EventPolicyBlock: {
		wire.EventRelease,
	},
	wire.EventBudgetBlock: {
		wire.EventRelease,
	},
	wire.EventRelease: {
		// One infrastructure retry is permitted only before proven dispatch (send).
		wire.EventReserve,
	},
	wire.EventRecovery: {
		// Recovery of an unsettled post-send slot is terminal for dispatch;
		// only releasing a pre-send reservation is never allowed to re-send.
	},
}

// applyTransition validates and applies e to the slot's state machine.
// It returns a new SlotState without mutating cur on error.
func applyTransition(cur SlotState, e wire.Event) (SlotState, error) {
	// Never auto-resubmit or advance a slot that crashed after send.
	if cur.Unsettled && e.EventKind != wire.EventObserve && e.EventKind != wire.EventRecovery {
		return cur, fmt.Errorf("%w: slot %q cannot transition to %q while unsettled", ErrUnsettledSlot, e.SlotID, e.EventKind)
	}

	// Never allow a second send after a slot has already been dispatched.
	if cur.Dispatched && e.EventKind == wire.EventSend {
		return cur, fmt.Errorf("%w: slot %q already dispatched", ErrInvalidTransition, e.SlotID)
	}
	// Never allow re-reserving after proven dispatch.
	if cur.Dispatched && e.EventKind == wire.EventReserve {
		return cur, fmt.Errorf("%w: slot %q cannot reserve again after dispatch", ErrInvalidTransition, e.SlotID)
	}

	allowed := validTransitions[cur.LastEventKind]
	if !slices.Contains(allowed, e.EventKind) {
		return cur, fmt.Errorf("%w: slot %q cannot transition from %q to %q", ErrInvalidTransition, e.SlotID, cur.LastEventKind, e.EventKind)
	}

	// On a pre-send retry (release -> reserve), attempt_no must increment by 1 and stay <= 2
	// (at most one infrastructure retry before proven dispatch).
	if cur.LastEventKind == wire.EventRelease && e.EventKind == wire.EventReserve {
		if e.AttemptNo != cur.LastAttemptNo+1 || e.AttemptNo > 2 {
			return cur, fmt.Errorf("%w: slot %q retry attempt_no %d invalid (prev %d, max 2)", ErrInvalidTransition, e.SlotID, e.AttemptNo, cur.LastAttemptNo)
		}
	} else if cur.LastEventKind != "" && e.AttemptNo < cur.LastAttemptNo {
		return cur, fmt.Errorf("%w: slot %q attempt_no regressed from %d to %d", ErrInvalidTransition, e.SlotID, cur.LastAttemptNo, e.AttemptNo)
	}

	next := cur
	next.SlotID = e.SlotID
	next.LastEventKind = e.EventKind
	next.LastAttemptNo = e.AttemptNo
	next.LastSeq = e.Seq

	switch e.EventKind {
	case wire.EventSend:
		next.Dispatched = true
		next.Unsettled = true
		next.IdentityStatus = wire.TermIdentityUnknown
	case wire.EventObserve:
		next.Observed = true
		next.Unsettled = false
		next.IdentityStatus = wire.TermCompleted
	case wire.EventSeal:
		next.Sealed = true
	case wire.EventGrade:
		next.Graded = true
	case wire.EventAdjudicate:
		next.Adjudicated = true
	case wire.EventPolicyBlock, wire.EventBudgetBlock:
		next.Blocked = true
	case wire.EventRelease:
		next.Released = true
	case wire.EventRecovery:
		if cur.Dispatched && !cur.Observed {
			// Post-send crash explicitly recorded as identity_unknown/unsettled.
			next.Unsettled = true
			next.IdentityStatus = wire.TermIdentityUnknown
		}
	}
	return next, nil
}
