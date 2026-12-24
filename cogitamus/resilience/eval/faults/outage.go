package faults

import (
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/eval/faults/internal/faultsw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/sealed"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

const (
	// DefaultOutageStartTurn is the first turn where an offline slot is removed
	// ("just before observation 3 through the end of observation 6").
	DefaultOutageStartTurn = 3

	// DefaultOutageEndTurn is the last turn of the default offline outage window.
	DefaultOutageEndTurn = 6

	// OutageSubsetCount is the total number of subsets over the six neighborhood slots (2^6).
	OutageSubsetCount = 64

	// KindWorkerLoss is the SealedFaultSchedule FaultEvent kind for slot outages.
	KindWorkerLoss = "worker_loss"
)

var neighborhoodSlotsOrder = [6]spec.SlotID{
	spec.SlotPrimary,
	spec.SlotAlternate,
	spec.SlotDepth,
	spec.SlotNoise,
	spec.SlotLateral,
	spec.Slot360,
}

func mapFaultError(fe faultsw5.FaultError) error {
	switch fe.Kind {
	case "invalid_config":
		return fmt.Errorf("%w: %s", ErrInvalidConfig, fe.Msg)
	case "invalid_input":
		return fmt.Errorf("%w: %s", ErrInvalidInput, fe.Msg)
	case "schedule_mismatch":
		return fmt.Errorf("%w: %s", ErrScheduleMismatch, fe.Msg)
	default:
		return fmt.Errorf("%w: %s", ErrInvalidConfig, fe.Msg)
	}
}

func toSlotStrings(slots []spec.SlotID) ([]string, bool, error) {
	if len(slots) > 64 {
		return nil, true, nil
	}
	out := make([]string, len(slots))
	for i, s := range slots {
		str := string(s)
		if !utf8.ValidString(str) {
			return nil, false, fmt.Errorf("%w: invalid utf-8 in slot", ErrInvalidConfig)
		}
		if len(str) > 64 {
			return nil, false, fmt.Errorf("%w: slot %q is not one of P, A, D, N, L, C", ErrInvalidConfig, s)
		}
		out[i] = str
	}
	return out, false, nil
}

// NeighborhoodSlots returns a fresh copy of the six logical worker/control
// slots (P, A, D, N, L, C) in canonical order.
func NeighborhoodSlots() []spec.SlotID {
	return slices.Clone(neighborhoodSlotsOrder[:])
}

// OutageSubsetForMask returns the canonical offline slot subset for mask in [0..63].
// Bit positions 0..5 map to P, A, D, N, L, C respectively.
func OutageSubsetForMask(mask uint8) ([]spec.SlotID, error) {
	res, err := faultsw5.TryOutageSubsetForMask(int64(mask))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !res.Ok {
		return nil, mapFaultError(res.Err)
	}
	out := make([]spec.SlotID, len(res.Val))
	for i, s := range res.Val {
		out[i] = spec.SlotID(s)
	}
	return out, nil
}

// MaskForOutageSubset converts a slice of neighborhood slots into its canonical
// 6-bit outage mask in [0..63], rejecting duplicate or non-neighborhood slots.
func MaskForOutageSubset(slots []spec.SlotID) (uint8, error) {
	strs, tooMany, err := toSlotStrings(slots)
	if err != nil {
		return 0, err
	}
	res, err := faultsw5.TryMaskForOutageSubset(strs, tooMany)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !res.Ok {
		return 0, mapFaultError(res.Err)
	}
	return res.Val, nil
}

// CanonicalOfflineSlots validates slots as unique neighborhood slots and returns
// them sorted in canonical (P, A, D, N, L, C) order.
func CanonicalOfflineSlots(slots []spec.SlotID) ([]spec.SlotID, error) {
	strs, tooMany, err := toSlotStrings(slots)
	if err != nil {
		return nil, err
	}
	res, err := faultsw5.TryCanonicalOfflineSlots(strs, tooMany)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !res.Ok {
		return nil, mapFaultError(res.Err)
	}
	out := make([]spec.SlotID, len(res.Val))
	for i, s := range res.Val {
		out[i] = spec.SlotID(s)
	}
	return out, nil
}

// AllOutageSubsets returns all 64 subsets of {P, A, D, N, L, C} in canonical
// bitmask order [0..63].
func AllOutageSubsets() [][]spec.SlotID {
	out := make([][]spec.SlotID, OutageSubsetCount)
	for mask := range uint8(OutageSubsetCount) {
		subset, err := OutageSubsetForMask(mask)
		if err != nil {
			panic(err)
		}
		out[mask] = subset
	}
	return out
}

// IsSlotOffline reports whether slot is listed in offlineSlots and turn falls
// inside [startTurn, endTurn].
func IsSlotOffline(offlineSlots []spec.SlotID, slot spec.SlotID, turn, startTurn, endTurn int) bool {
	if len(offlineSlots) > 64 || len(slot) > 64 || !utf8.ValidString(string(slot)) {
		return slot != "" && turn >= startTurn && turn <= endTurn && slices.Contains(offlineSlots, slot)
	}
	strs := make([]string, len(offlineSlots))
	for i, s := range offlineSlots {
		str := string(s)
		if len(str) > 64 || !utf8.ValidString(str) {
			return slot != "" && turn >= startTurn && turn <= endTurn && slices.Contains(offlineSlots, slot)
		}
		strs[i] = str
	}
	offline, err := faultsw5.TryIsSlotOfflineInList(strs, string(slot), int64(turn), int64(startTurn), int64(endTurn))
	if err != nil {
		return slot != "" && turn >= startTurn && turn <= endTurn && slices.Contains(offlineSlots, slot)
	}
	return offline
}

// BuildOutageEvents constructs canonical sealed.FaultEvent entries for the given
// offline slots across [startTurn, endTurn].
func BuildOutageEvents(worldID string, seed uint64, slots []spec.SlotID, startTurn, endTurn int) ([]sealed.FaultEvent, error) {
	if !utf8.ValidString(worldID) {
		return nil, fmt.Errorf("%w: invalid utf-8 world_id", ErrInvalidConfig)
	}
	wid, widTooLong := worldID, false
	if len(wid) > 512 {
		wid, widTooLong = "", true
	}
	strs, tooMany, err := toSlotStrings(slots)
	if err != nil {
		return nil, err
	}
	res, err := faultsw5.TryBuildOutageEventSpecs(
		wid, widTooLong, strs, tooMany,
		int64(startTurn), int64(endTurn), int64(spec.DefaultBudgets().MaxObservations),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !res.Ok {
		return nil, mapFaultError(res.Err)
	}
	events := make([]sealed.FaultEvent, 0, len(res.Val))
	for _, sp := range res.Val {
		slot := spec.SlotID(sp.TargetSlot)
		fp := seedFingerprint(DrawKey{
			Seed:     seed,
			WorldID:  worldID,
			SourceID: "outage",
			SlotID:   slot,
			Turn:     startTurn,
			Purpose:  KindWorkerLoss,
		})
		events = append(events, sealed.FaultEvent{
			EventID:    sp.EventId,
			Kind:       sp.Kind,
			TargetSlot: sp.TargetSlot,
			StartTick:  sp.StartTick,
			EndTick:    sp.EndTick,
			Severity:   sp.Severity,
			Seed:       fp,
			Label:      sp.Label,
			Params: map[string]string{
				"start_turn":      sp.StartTurnStr,
				"end_turn":        sp.EndTurnStr,
				"mode":            sp.Mode,
				"preserve_prefix": sp.PreservePrefix,
			},
		})
	}
	return events, nil
}
