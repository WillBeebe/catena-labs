package ledger

import (
	"fmt"
	"maps"
	"sync"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func cloneLimit(l wire.Limit) wire.Limit {
	cp := l
	cp.BucketReservations = maps.Clone(l.BucketReservations)
	if l.WTUCap != nil {
		v := *l.WTUCap
		cp.WTUCap = &v
	}
	return cp
}

func remainingCap(capVal, committed, reserved int64) (int64, bool) {
	if committed < 0 || reserved < 0 || committed > capVal {
		return 0, false
	}
	rem := capVal - committed
	if reserved > rem {
		return 0, false
	}
	return rem - reserved, true
}

// BudgetPool configures the native-unit caps for an Accountant.
// A nil WTUCap means the pool's WTU cap is unknown and must never be coerced to 0.
type BudgetPool struct {
	BucketCaps map[string]int64
	WTUCap     *int64
}

// BudgetSnapshot is a deterministic, immutable view of budget reservations and commits.
type BudgetSnapshot struct {
	BucketCaps      map[string]int64 `json:"bucket_caps"`
	BucketReserved  map[string]int64 `json:"bucket_reserved"`
	BucketCommitted map[string]int64 `json:"bucket_committed"`
	WTUCap          *int64           `json:"wtu_cap"`
	WTUReserved     *int64           `json:"wtu_reserved"`
	WTUCommitted    *int64           `json:"wtu_committed"`
	UnknownWTUCount int64            `json:"unknown_wtu_count"`
}

type reservationRecord struct {
	res       wire.Reservation
	unsettled bool
}

// Accountant implements wire.BudgetAccountant with per-bucket native-unit
// reservations, commit/release-exactly-once semantics, and unknown-WTU preservation.
type Accountant struct {
	mu              sync.Mutex
	caps            map[string]int64
	reserved        map[string]int64
	committed       map[string]int64
	wtuCap          *int64
	wtuReserved     int64
	hasWTUReserved  bool
	wtuCommitted    int64
	hasWTUCommitted bool
	unknownWTUCount int64
	nextID          int64
	reservations    map[string]*reservationRecord
	slotActive      map[string]string // slotID -> active/unsettled reservation ID
}

// Compile-time interface check.
var _ wire.BudgetAccountant = (*Accountant)(nil)

// NewAccountant creates a new per-bucket native-unit BudgetAccountant.
func NewAccountant(pool BudgetPool) (*Accountant, error) {
	caps := make(map[string]int64, len(pool.BucketCaps))
	for k, v := range pool.BucketCaps {
		if err := wire.ValidateID(k); err != nil {
			return nil, fmt.Errorf("budget bucket %q: %w", k, err)
		}
		if v < 0 {
			return nil, fmt.Errorf("budget bucket %q cap %d must be >= 0", k, v)
		}
		caps[k] = v
	}
	var wtuCap *int64
	if pool.WTUCap != nil {
		if *pool.WTUCap < 0 {
			return nil, fmt.Errorf("budget wtu_cap %d must be >= 0", *pool.WTUCap)
		}
		v := *pool.WTUCap
		wtuCap = &v
	}
	return &Accountant{
		caps:         caps,
		reserved:     make(map[string]int64),
		committed:    make(map[string]int64),
		wtuCap:       wtuCap,
		reservations: make(map[string]*reservationRecord),
		slotActive:   make(map[string]string),
	}, nil
}

// Reserve places a pre-send native-unit budget hold for slotID under limit.
// Missing or zero caps fail closed. Unknown WTU is never coerced to 0.
func (a *Accountant) Reserve(slotID string, limit wire.Limit) (wire.Reservation, error) {
	if err := wire.ValidateID(slotID); err != nil {
		return wire.Reservation{}, fmt.Errorf("reserve slot_id: %w", err)
	}
	if err := limit.Validate(); err != nil {
		return wire.Reservation{}, fmt.Errorf("reserve limit: %w", err)
	}
	if len(limit.BucketReservations) == 0 && limit.WTUCap == nil {
		return wire.Reservation{}, fmt.Errorf("%w: limit %q has no bucket or WTU reservation", ErrMissingCap, limit.ID)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if existingID, ok := a.slotActive[slotID]; ok {
		if rec := a.reservations[existingID]; rec != nil && rec.unsettled {
			return wire.Reservation{}, fmt.Errorf("%w: slot %q has unsettled reservation %q", ErrUnsettledSlot, slotID, existingID)
		}
		return wire.Reservation{}, fmt.Errorf("%w: slot %q already has active reservation %q", ErrAlreadySettled, slotID, existingID)
	}

	// Validate all buckets before mutating any state.
	for bucket, req := range limit.BucketReservations {
		capVal, ok := a.caps[bucket]
		if !ok || capVal <= 0 {
			return wire.Reservation{}, fmt.Errorf("%w: bucket %q has no positive cap", ErrMissingCap, bucket)
		}
		if req <= 0 {
			return wire.Reservation{}, fmt.Errorf("%w: bucket %q reservation %d must be > 0", ErrMissingCap, bucket, req)
		}
		rem, ok := remainingCap(capVal, a.committed[bucket], a.reserved[bucket])
		if !ok || req > rem {
			return wire.Reservation{}, fmt.Errorf("%w: bucket %q need %d > remaining cap %d", ErrBudgetExceeded, bucket, req, rem)
		}
	}

	if limit.WTUCap != nil {
		if a.wtuCap == nil || *a.wtuCap <= 0 {
			return wire.Reservation{}, fmt.Errorf("%w: pool wtu_cap is unknown or zero", ErrMissingCap)
		}
		if *limit.WTUCap <= 0 {
			return wire.Reservation{}, fmt.Errorf("%w: limit wtu_cap must be > 0", ErrMissingCap)
		}
		remWTU, ok := remainingCap(*a.wtuCap, a.wtuCommitted, a.wtuReserved)
		if !ok || *limit.WTUCap > remWTU {
			return wire.Reservation{}, fmt.Errorf("%w: wtu need %d > remaining cap %d", ErrBudgetExceeded, *limit.WTUCap, remWTU)
		}
	}

	// Apply reservations atomically.
	for bucket, req := range limit.BucketReservations {
		a.reserved[bucket] += req
	}
	if limit.WTUCap != nil {
		a.wtuReserved += *limit.WTUCap
		a.hasWTUReserved = true
	}

	a.nextID++
	resID := fmt.Sprintf("res_%06d", a.nextID)
	storedRes := wire.Reservation{
		ID:     resID,
		SlotID: slotID,
		Limit:  cloneLimit(limit),
	}
	returnedRes := wire.Reservation{
		ID:     resID,
		SlotID: slotID,
		Limit:  cloneLimit(limit),
	}
	a.reservations[resID] = &reservationRecord{res: storedRes}
	a.slotActive[slotID] = resID
	return returnedRes, nil
}

// Commit settles a reservation exactly once with actual observed CostRecord.
// If cost.WTU is nil (unknown), it is preserved as unknown and never coerced to 0.
func (a *Accountant) Commit(reservationID string, cost wire.CostRecord) error {
	if err := cost.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidCost, err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.reservations[reservationID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownReservation, reservationID)
	}
	if rec.res.Committed || rec.res.Released {
		return fmt.Errorf("%w: reservation %q", ErrAlreadySettled, reservationID)
	}

	// Preflight all bucket costs and WTU bounds before mutating any state.
	for bucket, actual := range cost.NativeUnits {
		req, reserved := rec.res.Limit.BucketReservations[bucket]
		if !reserved {
			return fmt.Errorf("%w: unreserved bucket %q for reservation %q", ErrInvalidCost, bucket, reservationID)
		}
		capVal, ok := a.caps[bucket]
		if !ok || capVal <= 0 {
			return fmt.Errorf("%w: bucket %q has no positive cap", ErrMissingCap, bucket)
		}
		newReserved := a.reserved[bucket] - req
		if newReserved < 0 {
			newReserved = 0
		}
		rem, ok := remainingCap(capVal, a.committed[bucket], newReserved)
		if !ok || actual > rem {
			return fmt.Errorf("%w: commit bucket %q actual %d exceeds remaining cap %d", ErrBudgetExceeded, bucket, actual, rem)
		}
	}
	if cost.WTU != nil {
		if rec.res.Limit.WTUCap == nil {
			return fmt.Errorf("%w: unreserved wtu for reservation %q", ErrInvalidCost, reservationID)
		}
		if a.wtuCap == nil || *a.wtuCap <= 0 {
			return fmt.Errorf("%w: pool wtu_cap is unknown or zero", ErrMissingCap)
		}
		newWTUReserved := a.wtuReserved - *rec.res.Limit.WTUCap
		if newWTUReserved < 0 {
			newWTUReserved = 0
		}
		remWTU, ok := remainingCap(*a.wtuCap, a.wtuCommitted, newWTUReserved)
		if !ok || *cost.WTU > remWTU {
			return fmt.Errorf("%w: commit wtu %d exceeds remaining cap %d", ErrBudgetExceeded, *cost.WTU, remWTU)
		}
	}

	// Release reserved holds and record actual committed native units.
	for bucket, req := range rec.res.Limit.BucketReservations {
		a.reserved[bucket] -= req
		if a.reserved[bucket] < 0 {
			a.reserved[bucket] = 0
		}
	}
	for bucket, actual := range cost.NativeUnits {
		a.committed[bucket] += actual
	}

	if rec.res.Limit.WTUCap != nil {
		a.wtuReserved -= *rec.res.Limit.WTUCap
		if a.wtuReserved < 0 {
			a.wtuReserved = 0
		}
	}
	if cost.WTU == nil {
		// Preserve unknown WTU; never convert nil to 0.
		a.unknownWTUCount++
	} else {
		a.wtuCommitted += *cost.WTU
		a.hasWTUCommitted = true
	}

	rec.res.Committed = true
	rec.unsettled = false
	delete(a.slotActive, rec.res.SlotID)
	return nil
}

// Release cancels an uncommitted reservation exactly once, returning its held
// native units to the available pool.
func (a *Accountant) Release(reservationID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.reservations[reservationID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownReservation, reservationID)
	}
	if rec.res.Committed || rec.res.Released {
		return fmt.Errorf("%w: reservation %q", ErrAlreadySettled, reservationID)
	}
	if rec.unsettled {
		return fmt.Errorf("%w: cannot release unsettled post-send reservation %q", ErrUnsettledSlot, reservationID)
	}

	for bucket, req := range rec.res.Limit.BucketReservations {
		a.reserved[bucket] -= req
		if a.reserved[bucket] < 0 {
			a.reserved[bucket] = 0
		}
	}
	if rec.res.Limit.WTUCap != nil {
		a.wtuReserved -= *rec.res.Limit.WTUCap
		if a.wtuReserved < 0 {
			a.wtuReserved = 0
		}
	}

	rec.res.Released = true
	delete(a.slotActive, rec.res.SlotID)
	return nil
}

// MarkUnsettled marks a slot's active reservation as unsettled after a post-send
// crash so it can neither be auto-resubmitted nor double-charged.
func (a *Accountant) MarkUnsettled(slotID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	resID, ok := a.slotActive[slotID]
	if !ok {
		return fmt.Errorf("%w: no active reservation for slot %q", ErrUnknownReservation, slotID)
	}
	rec := a.reservations[resID]
	if rec.res.Committed || rec.res.Released {
		return fmt.Errorf("%w: reservation %q", ErrAlreadySettled, resID)
	}
	rec.unsettled = true
	return nil
}

// Snapshot returns a deterministic copy of current budget accounting state.
func (a *Accountant) Snapshot() BudgetSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := BudgetSnapshot{
		BucketCaps:      maps.Clone(a.caps),
		BucketReserved:  maps.Clone(a.reserved),
		BucketCommitted: maps.Clone(a.committed),
		UnknownWTUCount: a.unknownWTUCount,
	}
	if a.wtuCap != nil {
		v := *a.wtuCap
		snap.WTUCap = &v
	}
	if a.hasWTUReserved {
		v := a.wtuReserved
		snap.WTUReserved = &v
	}
	if a.hasWTUCommitted {
		v := a.wtuCommitted
		snap.WTUCommitted = &v
	}
	return snap
}
