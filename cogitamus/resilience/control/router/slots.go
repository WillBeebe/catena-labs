// Package router implements the 6-slot (P, A, D, N, L, C) 2-pass control
// router, offline slot suppression, deterministic 113-graph enumerator, and
// blinded deterministic resolver for Cogitamus resilient intelligence
// (resilience-v1).
//
// This package is strictly worker-facing: it never imports lab/resilience/sealed,
// never imports sibling control/* packages, uses no global math/rand, and strips
// worker, model, and treatment labels before blinded resolution.
package router

import (
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/router/internal/routerw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

var (
	// ErrInvalidConfig reports an invalid router, registry, graph, or input contract.
	ErrInvalidConfig = errors.New("router: invalid configuration")

	// ErrMissingHandler reports an enabled online control switch without a registered handler.
	ErrMissingHandler = errors.New("router: missing switch handler")

	// ErrHandlerViolation reports an out-of-contract output from a switch handler.
	ErrHandlerViolation = errors.New("router: switch handler contract violation")

	// ErrEquivalenceFailed reports a divergence between private and overlapping execution
	// on an empty or singleton control mask.
	ErrEquivalenceFailed = errors.New("router: empty/singleton equivalence violation")
)

var neighborhoodSlots = []spec.SlotID{
	spec.SlotPrimary,
	spec.SlotAlternate,
	spec.SlotDepth,
	spec.SlotNoise,
	spec.SlotLateral,
	spec.Slot360,
}

var controlRoles = []spec.SwitchRole{
	spec.SwitchDepth,
	spec.SwitchNoise,
	spec.SwitchLateral,
	spec.SwitchThreeSixty,
}

// NeighborhoodSlots returns an independent slice of the six neighborhood slots
// in canonical order (P, A, D, N, L, C).
func NeighborhoodSlots() []spec.SlotID {
	return slices.Clone(neighborhoodSlots)
}

// ControlRoles returns an independent slice of the four control switches in
// canonical order (D, N, L, C).
func ControlRoles() []spec.SwitchRole {
	return slices.Clone(controlRoles)
}

// SlotIndex returns the canonical 0..5 index for neighborhood slot s, or -1.
func SlotIndex(s spec.SlotID) int {
	return slices.Index(neighborhoodSlots, s)
}

// RoleIndex returns the canonical 0..3 index for control role r, or -1.
func RoleIndex(r spec.SwitchRole) int {
	return slices.Index(controlRoles, r)
}

// RoleSlot converts a control role (D, N, L, C) to its matching spec.SlotID.
func RoleSlot(r spec.SwitchRole) spec.SlotID {
	return spec.SlotID(r)
}

// SlotOfflineRule schedules a neighborhood slot to go offline starting at
// FromTurn (inclusive). FromTurn <= 1 marks the slot offline for all turns.
type SlotOfflineRule struct {
	Slot     spec.SlotID `json:"slot"`
	FromTurn int         `json:"from_turn"`
}

// Validate checks that Slot is one of the six neighborhood slots and FromTurn >= 0.
func (r SlotOfflineRule) Validate() error {
	return OfflineSchedule{Rules: []SlotOfflineRule{r}}.Validate()
}

// OfflineSchedule records deterministic turn-indexed offline transitions for the
// six neighborhood slots.
type OfflineSchedule struct {
	Rules []SlotOfflineRule `json:"rules,omitempty"`
}

// NewOfflineScheduleFromSlots builds an OfflineSchedule where every slot in
// slots is offline starting at fromTurn (inclusive; <= 1 means all turns).
func NewOfflineScheduleFromSlots(fromTurn int, slots ...spec.SlotID) (OfflineSchedule, error) {
	rules := make([]SlotOfflineRule, 0, len(slots))
	for _, s := range slots {
		rules = append(rules, SlotOfflineRule{Slot: s, FromTurn: fromTurn})
	}
	sched := OfflineSchedule{Rules: rules}
	if err := sched.Validate(); err != nil {
		return OfflineSchedule{}, err
	}
	return sched, nil
}

// Validate checks all rules in the schedule and rejects duplicate slot entries.
func (s OfflineSchedule) Validate() error {
	if len(s.Rules) == 0 {
		return nil
	}
	// There are only 6 valid neighborhood slots, so any schedule with > 7 rules
	// necessarily fails within its first 7 entries (invalid slot, negative turn, or duplicate).
	limit := min(len(s.Rules), 7)
	in := make([]routerw5.OfflineRule, limit)
	for i := range limit {
		in[i] = routerw5.OfflineRule{
			Slot:     encodeSlot(s.Rules[i].Slot),
			FromTurn: int64(s.Rules[i].FromTurn),
		}
	}
	res, err := routerw5.TryValidateOfflineSchedule(in)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !res.Ok {
		r := s.Rules[res.ErrIndex]
		switch res.ErrKind.Tag {
		case "OfflineErrInvalidSlot":
			return fmt.Errorf("%w: offline slot %q is not a neighborhood slot (P,A,D,N,L,C)", ErrInvalidConfig, r.Slot)
		case "OfflineErrNegativeTurn":
			return fmt.Errorf("%w: negative from_turn %d on slot %q", ErrInvalidConfig, r.FromTurn, r.Slot)
		default:
			return fmt.Errorf("%w: duplicate offline rule for slot %q", ErrInvalidConfig, r.Slot)
		}
	}
	return nil
}

func (s OfflineSchedule) offlineBitsAt(turn int) uint8 {
	var bits uint8
	for start := 0; start < len(s.Rules); start += 32 {
		end := min(start+32, len(s.Rules))
		chunk := make([]routerw5.OfflineRule, end-start)
		for i, r := range s.Rules[start:end] {
			chunk[i] = routerw5.OfflineRule{
				Slot:     encodeSlot(r.Slot),
				FromTurn: int64(r.FromTurn),
			}
		}
		chunkBits, err := routerw5.TryOfflineBitsAtTurn(chunk, int64(turn))
		if err != nil {
			panic(err)
		}
		bits |= chunkBits
	}
	return bits
}

// IsOffline reports whether slot is offline at turn.
func (s OfflineSchedule) IsOffline(slot spec.SlotID, turn int) bool {
	code := encodeSlot(slot)
	if code >= 6 {
		return false
	}
	inMask, err := routerw5.TrySlotInMask(s.offlineBitsAt(turn), code)
	if err != nil {
		panic(err)
	}
	return inMask
}

// OfflineSlotsAt returns the offline neighborhood slots at turn in canonical
// slot order (P, A, D, N, L, C).
func (s OfflineSchedule) OfflineSlotsAt(turn int) []spec.SlotID {
	bits := s.offlineBitsAt(turn)
	var out []spec.SlotID
	for i, slot := range neighborhoodSlots {
		if (bits & (1 << uint8(i))) != 0 {
			out = append(out, slot)
		}
	}
	return out
}

// SlotRosterEntry records per-slot activation, suppression, status, and bounded
// resource counters for one of the six neighborhood slots (P, A, D, N, L, C).
type SlotRosterEntry struct {
	Slot                  spec.SlotID        `json:"slot"`
	Enabled               bool               `json:"enabled"`
	Online                bool               `json:"online"`
	Suppressed            bool               `json:"suppressed"`
	Status                spec.ReceiptStatus `json:"status"`
	Pass1Challenges       int                `json:"pass1_challenges"`
	Pass2Challenges       int                `json:"pass2_challenges"`
	InboundPeerChallenges int                `json:"inbound_peer_challenges"`
	InboundPeerBytes      int                `json:"inbound_peer_bytes"`
	OutboundBytes         int                `json:"outbound_bytes"`
	Cost                  spec.CostLedger    `json:"cost"`
}

func cloneObservation(o spec.Observation) spec.Observation {
	cp := o
	cp.ParentIDs = slices.Clone(o.ParentIDs)
	cp.TransformLineage = slices.Clone(o.TransformLineage)
	cp.FrameHashes = slices.Clone(o.FrameHashes)
	cp.Dependencies.SharedWith = slices.Clone(o.Dependencies.SharedWith)
	return cp
}

func cloneObservations(obs []spec.Observation) []spec.Observation {
	if obs == nil {
		return nil
	}
	out := make([]spec.Observation, len(obs))
	for i, o := range obs {
		out[i] = cloneObservation(o)
	}
	return out
}

func cloneEstimate(e spec.Estimate) spec.Estimate {
	cp := e
	cp.SourceRefs = slices.Clone(e.SourceRefs)
	return cp
}

func cloneEstimatePtr(e *spec.Estimate) *spec.Estimate {
	if e == nil {
		return nil
	}
	cp := cloneEstimate(*e)
	return &cp
}

func cloneEstimates(ests []spec.Estimate) []spec.Estimate {
	if ests == nil {
		return nil
	}
	out := make([]spec.Estimate, len(ests))
	for i, e := range ests {
		out[i] = cloneEstimate(e)
	}
	return out
}

func cloneChallenge(c spec.Challenge) spec.Challenge {
	cp := c
	cp.SupportingRefs = slices.Clone(c.SupportingRefs)
	cp.ConflictingRefs = slices.Clone(c.ConflictingRefs)
	return cp
}

func cloneChallenges(cs []spec.Challenge) []spec.Challenge {
	if cs == nil {
		return nil
	}
	out := make([]spec.Challenge, len(cs))
	for i, c := range cs {
		out[i] = cloneChallenge(c)
	}
	return out
}
