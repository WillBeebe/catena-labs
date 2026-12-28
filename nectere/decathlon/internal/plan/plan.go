// Package plan implements D13 SlotArithmetic for the offline Catena Model
// Decathlon evaluation lab: anonymous panel specification, overflow-safe cap
// arithmetic, tranche blocking (with strict subset and pair-blocking checks),
// deterministic blinded assignment, and protocol-binding verification.
//
// This package is pure Go stdlib + internal/wire with zero init() functions,
// zero network/exec imports, zero floating-point literals, and zero real
// provider or model identifiers.
package plan

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// KindSchedule identifies the canonical schedule header record kind.
	KindSchedule = "decathlon/slot_schedule/v1"

	// DefaultSharedPilotCases is the canonical shared case count for the pilot tranche.
	DefaultSharedPilotCases int64 = 7
	// DefaultPilotRepeats is the canonical repeat count for the pilot tranche.
	DefaultPilotRepeats int64 = 1
	// DefaultTotalRepeats is the canonical repeat count across the 9 anonymous panels.
	DefaultTotalRepeats int64 = 3
)

// Sentinel errors returned by slot planning and verification.
var (
	ErrInvalidSpec     = errors.New("plan: invalid specification")
	ErrDuplicateSlot   = errors.New("plan: duplicate slot")
	ErrOvercommit      = errors.New("plan: cap overcommit or integer overflow")
	ErrProtocolChanged = errors.New("plan: protocol digest changed")
	ErrSlotNotFound    = errors.New("plan: slot not found in total schedule")
	ErrTrancheOverlap  = errors.New("plan: tranche overlap")
	ErrSplitPair       = errors.New("plan: matched pair split across tranches")
	ErrInvalidSchedule = errors.New("plan: invalid schedule")
)

// DefaultAnonymousPanelLengths returns the canonical 9 anonymous panel lengths
// summing to 470 (470 * 3 repeats = 1,410 total slots).
func DefaultAnonymousPanelLengths() []int64 {
	return []int64{90, 90, 70, 50, 50, 50, 10, 50, 10}
}

// PanelCase describes one anonymous case assigned to a panel.
type PanelCase struct {
	CaseID    string           `json:"case_id"`
	FamilyID  string           `json:"family_id"`
	VariantID string           `json:"variant_id"`
	Condition string           `json:"condition"`
	PacketSHA string           `json:"packet_sha"`
	LimitID   string           `json:"limit_id"`
	CostUnits map[string]int64 `json:"cost_units"`
}

// Validate checks all PanelCase identifiers, digests, and non-negative cost units.
func (pc PanelCase) Validate() error {
	for _, f := range []struct{ name, val string }{
		{"case_id", pc.CaseID},
		{"family_id", pc.FamilyID},
		{"variant_id", pc.VariantID},
		{"limit_id", pc.LimitID},
	} {
		if err := wire.ValidateID(f.val); err != nil {
			return fmt.Errorf("%w: panel_case.%s: %v", ErrInvalidSpec, f.name, err)
		}
	}
	if err := wire.ValidateEnum("panel_case.condition", pc.Condition, wire.ValidConditions()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSpec, err)
	}
	if err := wire.ValidateSHA256(pc.PacketSHA); err != nil {
		return fmt.Errorf("%w: panel_case.packet_sha: %v", ErrInvalidSpec, err)
	}
	for _, k := range slices.Sorted(maps.Keys(pc.CostUnits)) {
		v := pc.CostUnits[k]
		if err := wire.ValidateID(k); err != nil {
			return fmt.Errorf("%w: cost_units key %q: %v", ErrInvalidSpec, k, err)
		}
		if v < 0 {
			return fmt.Errorf("%w: cost_units[%q] %d must be >= 0", ErrInvalidSpec, k, v)
		}
	}
	return nil
}

// PanelSpec defines one anonymous evaluation panel bound to a neutral arm ID.
type PanelSpec struct {
	PanelID  string      `json:"panel_id"`
	ArmID    string      `json:"arm_id"`
	Cases    []PanelCase `json:"cases"`
	Repeats  int64       `json:"repeats"`
	Stage    string      `json:"stage"`
	MaxSlots int64       `json:"max_slots"` // optional panel-local cap when > 0
}

// Validate checks all PanelSpec identifiers, repeat count, stage, and cases.
func (p PanelSpec) Validate() error {
	if err := wire.ValidateID(p.PanelID); err != nil {
		return fmt.Errorf("%w: panel_id: %v", ErrInvalidSpec, err)
	}
	if err := wire.ValidateID(p.ArmID); err != nil {
		return fmt.Errorf("%w: arm_id: %v", ErrInvalidSpec, err)
	}
	if len(p.Cases) == 0 {
		return fmt.Errorf("%w: panel %q cases must be non-empty", ErrInvalidSpec, p.PanelID)
	}
	if p.Repeats < 1 {
		return fmt.Errorf("%w: panel %q repeats %d must be >= 1", ErrInvalidSpec, p.PanelID, p.Repeats)
	}
	if p.MaxSlots < 0 {
		return fmt.Errorf("%w: panel %q max_slots %d must be >= 0", ErrInvalidSpec, p.PanelID, p.MaxSlots)
	}
	if p.Stage != "" {
		if err := wire.ValidateEnum("panel.stage", p.Stage, wire.ValidStages()); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidSpec, err)
		}
	}
	return nil
}

// CapSpec defines explicit hard slot and native-unit budget ceilings.
// MaxTotalSlots must be strictly positive; missing or zero bucket caps fail closed
// whenever a slot charges that bucket.
type CapSpec struct {
	MaxTotalSlots      int64            `json:"max_total_slots"`
	MaxSlotsPerTranche int64            `json:"max_slots_per_tranche"` // optional when 0
	BucketCaps         map[string]int64 `json:"bucket_caps"`
	PerPanelCaps       map[string]int64 `json:"per_panel_caps"`
}

// Validate checks CapSpec structural invariants.
func (c CapSpec) Validate() error {
	if c.MaxTotalSlots <= 0 {
		return fmt.Errorf("%w: max_total_slots %d must be > 0", ErrInvalidSpec, c.MaxTotalSlots)
	}
	if c.MaxSlotsPerTranche < 0 {
		return fmt.Errorf("%w: max_slots_per_tranche %d must be >= 0", ErrInvalidSpec, c.MaxSlotsPerTranche)
	}
	for _, k := range slices.Sorted(maps.Keys(c.BucketCaps)) {
		v := c.BucketCaps[k]
		if err := wire.ValidateID(k); err != nil {
			return fmt.Errorf("%w: bucket_caps key %q: %v", ErrInvalidSpec, k, err)
		}
		if v < 0 {
			return fmt.Errorf("%w: bucket_caps[%q] %d must be >= 0", ErrInvalidSpec, k, v)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(c.PerPanelCaps)) {
		v := c.PerPanelCaps[k]
		if err := wire.ValidateID(k); err != nil {
			return fmt.Errorf("%w: per_panel_caps key %q: %v", ErrInvalidSpec, k, err)
		}
		if v <= 0 {
			return fmt.Errorf("%w: per_panel_caps[%q] %d must be > 0", ErrInvalidSpec, k, v)
		}
	}
	return nil
}

// TrancheSelector declaratively pulls a strict subset of already-planned slots
// into a named execution tranche (e.g. first two panels x 7 shared cases x 1 repeat).
type TrancheSelector struct {
	TrancheID     string   `json:"tranche_id"`
	PanelIDs      []string `json:"panel_ids"`
	CaseIDs       []string `json:"case_ids"`      // empty selects all cases in PanelIDs
	MaxReplicate  int64    `json:"max_replicate"` // inclusive upper replicate bound (>= 1)
	RequireShared bool     `json:"require_shared"`
	MaxSlots      int64    `json:"max_slots"` // optional tranche-local cap when > 0
}

// Validate checks TrancheSelector fields.
func (ts TrancheSelector) Validate() error {
	if err := wire.ValidateID(ts.TrancheID); err != nil {
		return fmt.Errorf("%w: tranche_id: %v", ErrInvalidSpec, err)
	}
	if len(ts.PanelIDs) == 0 {
		return fmt.Errorf("%w: tranche %q panel_ids must be non-empty", ErrInvalidSpec, ts.TrancheID)
	}
	for _, pid := range ts.PanelIDs {
		if err := wire.ValidateID(pid); err != nil {
			return fmt.Errorf("%w: tranche %q panel_id: %v", ErrInvalidSpec, ts.TrancheID, err)
		}
	}
	for _, cid := range ts.CaseIDs {
		if err := wire.ValidateID(cid); err != nil {
			return fmt.Errorf("%w: tranche %q case_id: %v", ErrInvalidSpec, ts.TrancheID, err)
		}
	}
	if ts.MaxReplicate < 1 {
		return fmt.Errorf("%w: tranche %q max_replicate %d must be >= 1", ErrInvalidSpec, ts.TrancheID, ts.MaxReplicate)
	}
	if ts.MaxSlots < 0 {
		return fmt.Errorf("%w: tranche %q max_slots %d must be >= 0", ErrInvalidSpec, ts.TrancheID, ts.MaxSlots)
	}
	return nil
}

// ScheduleSpec configures deterministic slot allocation, cap accounting,
// tranche blocking, and blinded execution assignment.
type ScheduleSpec struct {
	Protocol           wire.Protocol     `json:"protocol"`
	Seed               uint64            `json:"seed"`
	Panels             []PanelSpec       `json:"panels"`
	Caps               CapSpec           `json:"caps"`
	Tranches           []TrancheSelector `json:"tranches"`
	RemainderTrancheID string            `json:"remainder_tranche_id"` // default "tranche_main"
	MaxTrancheSize     int64             `json:"max_tranche_size"`     // optional block size when splitting remainder
	BlockByPairKey     bool              `json:"block_by_pair_key"`    // keep matched PairKeys together in tranches
}

// PlannedSlot pairs a canonical wire.Slot with its private panel, tranche,
// deterministic blind ID, execution order index, and cost units.
type PlannedSlot struct {
	Slot       wire.Slot        `json:"slot"`
	PanelID    string           `json:"panel_id"`
	TrancheID  string           `json:"tranche_id"`
	BlindID    string           `json:"blind_id"`
	OrderIndex int64            `json:"order_index"`
	CostUnits  map[string]int64 `json:"cost_units"`
}

// BlindedAssignment is the candidate/judge-facing blinded slot view.
// It strictly omits PanelID, ArmID, and SlotID (because wire.ComputeSlotID is
// unkeyed over (PairKey, ArmID, Stage) and could otherwise allow dictionary
// recovery of small-domain anonymous arm IDs). Use Schedule.Unblind with the
// seed-derived BlindID only on the private operator side.
type BlindedAssignment struct {
	BlindID    string `json:"blind_id"`
	PairKey    string `json:"pair_key"`
	TrancheID  string `json:"tranche_id"`
	OrderIndex int64  `json:"order_index"`
	PacketSHA  string `json:"packet_sha"`
	Stage      string `json:"stage"`
	LimitID    string `json:"limit_id"`
}

// TrancheSummary records deterministic counts and blinded execution order for one tranche.
type TrancheSummary struct {
	TrancheID    string           `json:"tranche_id"`
	SlotCount    int64            `json:"slot_count"`
	PairCount    int64            `json:"pair_count"`
	SlotIDs      []string         `json:"slot_ids"`
	BlindOrder   []string         `json:"blind_order"`
	BucketTotals map[string]int64 `json:"bucket_totals"`
}

// CapReport records verified total/per-panel/per-bucket utilization and headroom.
type CapReport struct {
	TotalSlots       int64            `json:"total_slots"`
	MaxTotalSlots    int64            `json:"max_total_slots"`
	RemainingSlots   int64            `json:"remaining_slots"`
	PerPanelSlots    map[string]int64 `json:"per_panel_slots"`
	PerPanelCaps     map[string]int64 `json:"per_panel_caps"`
	BucketTotals     map[string]int64 `json:"bucket_totals"`
	BucketCaps       map[string]int64 `json:"bucket_caps"`
	RemainingBuckets map[string]int64 `json:"remaining_buckets"`
}

// ScheduleHeader is the bounded canonical summary hashed into ScheduleSHA
// (stays strictly below wire.MaxRecordBytes regardless of total slot count).
type ScheduleHeader struct {
	Kind            string    `json:"kind"`
	ProtocolSHA     string    `json:"protocol_sha"`
	Seed            uint64    `json:"seed"`
	BlockByPairKey  bool      `json:"block_by_pair_key"`
	TotalSlots      int64     `json:"total_slots"`
	TrancheCount    int64     `json:"tranche_count"`
	Caps            CapReport `json:"caps"`
	SlotsRootSHA    string    `json:"slots_root_sha"`
	TranchesRootSHA string    `json:"tranches_root_sha"`
	BlindedRootSHA  string    `json:"blinded_root_sha"`
}

func (h ScheduleHeader) RecordKind() string { return KindSchedule }

func (h ScheduleHeader) Validate() error {
	if h.Kind != KindSchedule {
		return fmt.Errorf("%w: kind %q != %q", ErrInvalidSchedule, h.Kind, KindSchedule)
	}
	for _, f := range []struct{ name, sha string }{
		{"protocol_sha", h.ProtocolSHA},
		{"slots_root_sha", h.SlotsRootSHA},
		{"tranches_root_sha", h.TranchesRootSHA},
		{"blinded_root_sha", h.BlindedRootSHA},
	} {
		if err := wire.ValidateSHA256(f.sha); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrInvalidSchedule, f.name, err)
		}
	}
	if h.TotalSlots < 0 || h.TrancheCount < 0 {
		return fmt.Errorf("%w: negative counts", ErrInvalidSchedule)
	}
	return nil
}

// Schedule is the frozen, deterministic output of BuildSchedule.
type Schedule struct {
	Kind           string              `json:"kind"`
	ProtocolSHA    string              `json:"protocol_sha"`
	Seed           uint64              `json:"seed"`
	BlockByPairKey bool                `json:"block_by_pair_key"`
	TotalSlots     int64               `json:"total_slots"`
	Slots          []PlannedSlot       `json:"slots"`
	Tranches       []TrancheSummary    `json:"tranches"`
	Blinded        []BlindedAssignment `json:"blinded"`
	Caps           CapReport           `json:"caps"`
	ScheduleSHA    string              `json:"schedule_sha"`
}

// Unblind resolves a seed-derived BlindID back to its private PlannedSlot.
func (s Schedule) Unblind(blindID string) (PlannedSlot, bool) {
	for _, ps := range s.Slots {
		if ps.BlindID == blindID {
			return ps, true
		}
	}
	return PlannedSlot{}, false
}

// Header computes the compact canonical ScheduleHeader for sched.
func (s Schedule) Header() (ScheduleHeader, error) {
	slotsRoot, err := computeSlotsRoot(s.Slots)
	if err != nil {
		return ScheduleHeader{}, err
	}
	tranchesRoot, err := computeTranchesRoot(s.Tranches)
	if err != nil {
		return ScheduleHeader{}, err
	}
	blindedRoot, err := computeBlindedRoot(s.Blinded)
	if err != nil {
		return ScheduleHeader{}, err
	}
	return ScheduleHeader{
		Kind:            s.Kind,
		ProtocolSHA:     s.ProtocolSHA,
		Seed:            s.Seed,
		BlockByPairKey:  s.BlockByPairKey,
		TotalSlots:      s.TotalSlots,
		TrancheCount:    int64(len(s.Tranches)),
		Caps:            s.Caps,
		SlotsRootSHA:    slotsRoot,
		TranchesRootSHA: tranchesRoot,
		BlindedRootSHA:  blindedRoot,
	}, nil
}

// CountPanelSlots computes sum(lengths) * repeats using checked int64 arithmetic.
func CountPanelSlots(lengths []int64, repeats int64) (int64, error) {
	if len(lengths) == 0 {
		return 0, fmt.Errorf("%w: lengths must be non-empty", ErrInvalidSpec)
	}
	if repeats < 1 {
		return 0, fmt.Errorf("%w: repeats %d must be >= 1", ErrInvalidSpec, repeats)
	}
	var sum int64
	for i, n := range lengths {
		if n <= 0 {
			return 0, fmt.Errorf("%w: lengths[%d]=%d must be > 0", ErrInvalidSpec, i, n)
		}
		var err error
		sum, err = checkedAdd(sum, n)
		if err != nil {
			return 0, err
		}
	}
	return checkedMul(sum, repeats)
}

func checkedAdd(a, b int64) (int64, error) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, fmt.Errorf("%w: int64 addition overflow (%d + %d)", ErrOvercommit, a, b)
	}
	if b < 0 && a < math.MinInt64-b {
		return 0, fmt.Errorf("%w: int64 addition underflow (%d + %d)", ErrOvercommit, a, b)
	}
	return a + b, nil
}

func checkedMul(a, b int64) (int64, error) {
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a < 0 || b < 0 {
		return 0, fmt.Errorf("%w: negative operand in checkedMul (%d * %d)", ErrOvercommit, a, b)
	}
	if a > math.MaxInt64/b {
		return 0, fmt.Errorf("%w: int64 multiplication overflow (%d * %d)", ErrOvercommit, a, b)
	}
	return a * b, nil
}

// CheckCaps verifies total, per-panel, and per-bucket caps using checked arithmetic.
func CheckCaps(slots []PlannedSlot, caps CapSpec) (CapReport, error) {
	if err := caps.Validate(); err != nil {
		return CapReport{}, err
	}
	total := int64(len(slots))
	if total > caps.MaxTotalSlots {
		return CapReport{}, fmt.Errorf("%w: total slots %d > max_total_slots %d", ErrOvercommit, total, caps.MaxTotalSlots)
	}
	perPanel := make(map[string]int64)
	bucketTotals := make(map[string]int64)
	for _, ps := range slots {
		nextP, err := checkedAdd(perPanel[ps.PanelID], 1)
		if err != nil {
			return CapReport{}, err
		}
		perPanel[ps.PanelID] = nextP
		for _, k := range slices.Sorted(maps.Keys(ps.CostUnits)) {
			v := ps.CostUnits[k]
			if v < 0 {
				return CapReport{}, fmt.Errorf("%w: negative cost unit %q=%d", ErrInvalidSpec, k, v)
			}
			capVal, hasCap := caps.BucketCaps[k]
			if !hasCap {
				return CapReport{}, fmt.Errorf("%w: bucket %q missing cap", ErrOvercommit, k)
			}
			nextB, err := checkedAdd(bucketTotals[k], v)
			if err != nil {
				return CapReport{}, err
			}
			if nextB > capVal {
				return CapReport{}, fmt.Errorf("%w: bucket %q total %d > cap %d", ErrOvercommit, k, nextB, capVal)
			}
			bucketTotals[k] = nextB
		}
	}
	for _, pid := range slices.Sorted(maps.Keys(perPanel)) {
		cnt := perPanel[pid]
		if pCap, ok := caps.PerPanelCaps[pid]; ok && cnt > pCap {
			return CapReport{}, fmt.Errorf("%w: panel %q slots %d > cap %d", ErrOvercommit, pid, cnt, pCap)
		}
	}
	perPanelCaps := maps.Clone(caps.PerPanelCaps)
	if perPanelCaps == nil {
		perPanelCaps = map[string]int64{}
	}
	bucketCaps := maps.Clone(caps.BucketCaps)
	if bucketCaps == nil {
		bucketCaps = map[string]int64{}
	}
	remainingBuckets := make(map[string]int64, len(bucketCaps))
	for k, c := range bucketCaps {
		remainingBuckets[k] = c - bucketTotals[k]
	}
	return CapReport{
		TotalSlots:       total,
		MaxTotalSlots:    caps.MaxTotalSlots,
		RemainingSlots:   caps.MaxTotalSlots - total,
		PerPanelSlots:    perPanel,
		PerPanelCaps:     perPanelCaps,
		BucketTotals:     bucketTotals,
		BucketCaps:       bucketCaps,
		RemainingBuckets: remainingBuckets,
	}, nil
}

// BuildSchedule freezes all anonymous panel slots, enforces cap arithmetic,
// assigns strict-subset tranches (with optional pair-key blocking), and computes
// deterministic blinded assignments independent of input slice ordering.
func BuildSchedule(spec ScheduleSpec) (Schedule, error) {
	if err := spec.Protocol.Validate(); err != nil {
		return Schedule{}, fmt.Errorf("%w: protocol: %v", ErrInvalidSpec, err)
	}
	protoSHA, err := wire.CanonicalSHA256(spec.Protocol)
	if err != nil {
		return Schedule{}, fmt.Errorf("%w: protocol digest: %v", ErrInvalidSpec, err)
	}
	if err := spec.Caps.Validate(); err != nil {
		return Schedule{}, err
	}
	if len(spec.Panels) == 0 {
		return Schedule{}, fmt.Errorf("%w: panels must be non-empty", ErrInvalidSpec)
	}
	if spec.MaxTrancheSize < 0 {
		return Schedule{}, fmt.Errorf("%w: max_tranche_size %d must be >= 0", ErrInvalidSpec, spec.MaxTrancheSize)
	}

	// Copy and sort panels canonically by PanelID for order independence.
	panels := make([]PanelSpec, len(spec.Panels))
	copy(panels, spec.Panels)
	slices.SortFunc(panels, func(a, b PanelSpec) int {
		return cmp.Compare(a.PanelID, b.PanelID)
	})

	seenPanel := make(map[string]bool, len(panels))
	panelByID := make(map[string]PanelSpec, len(panels))
	panelCaseSets := make(map[string]map[string]bool, len(panels))
	effectiveCaps := spec.Caps
	effectiveCaps.PerPanelCaps = maps.Clone(spec.Caps.PerPanelCaps)
	if effectiveCaps.PerPanelCaps == nil {
		effectiveCaps.PerPanelCaps = map[string]int64{}
	}

	var preTotal int64
	for i := range panels {
		p := panels[i]
		if err := p.Validate(); err != nil {
			return Schedule{}, err
		}
		if seenPanel[p.PanelID] {
			return Schedule{}, fmt.Errorf("%w: duplicate panel_id %q", ErrDuplicateSlot, p.PanelID)
		}
		seenPanel[p.PanelID] = true
		if p.Stage == "" {
			p.Stage = wire.StagePrimary
		}
		if p.MaxSlots > 0 {
			if prev, ok := effectiveCaps.PerPanelCaps[p.PanelID]; !ok || p.MaxSlots < prev {
				effectiveCaps.PerPanelCaps[p.PanelID] = p.MaxSlots
			}
		}

		// Sort cases canonically inside each panel.
		casesCopy := make([]PanelCase, len(p.Cases))
		copy(casesCopy, p.Cases)
		slices.SortFunc(casesCopy, func(a, b PanelCase) int {
			if c := cmp.Compare(a.CaseID, b.CaseID); c != 0 {
				return c
			}
			if c := cmp.Compare(a.VariantID, b.VariantID); c != 0 {
				return c
			}
			return cmp.Compare(a.Condition, b.Condition)
		})
		p.Cases = casesCopy
		panels[i] = p
		panelByID[p.PanelID] = p

		type caseKey struct{ caseID, variantID, condition string }
		seenCaseKey := make(map[caseKey]bool, len(p.Cases))
		cset := make(map[string]bool, len(p.Cases))
		for _, c := range p.Cases {
			if err := c.Validate(); err != nil {
				return Schedule{}, err
			}
			ck := caseKey{c.CaseID, c.VariantID, c.Condition}
			if seenCaseKey[ck] {
				return Schedule{}, fmt.Errorf("%w: duplicate case (%s, %s, %s) in panel %q",
					ErrDuplicateSlot, c.CaseID, c.VariantID, c.Condition, p.PanelID)
			}
			seenCaseKey[ck] = true
			cset[c.CaseID] = true
		}
		panelCaseSets[p.PanelID] = cset

		panelSlots, err := checkedMul(int64(len(p.Cases)), p.Repeats)
		if err != nil {
			return Schedule{}, err
		}
		if pCap, ok := effectiveCaps.PerPanelCaps[p.PanelID]; ok && panelSlots > pCap {
			return Schedule{}, fmt.Errorf("%w: panel %q needs %d slots > cap %d", ErrOvercommit, p.PanelID, panelSlots, pCap)
		}
		preTotal, err = checkedAdd(preTotal, panelSlots)
		if err != nil {
			return Schedule{}, err
		}
		if preTotal > effectiveCaps.MaxTotalSlots {
			return Schedule{}, fmt.Errorf("%w: total slots %d > max_total_slots %d", ErrOvercommit, preTotal, effectiveCaps.MaxTotalSlots)
		}
	}

	// Materialize all canonical wire.Slot records; reject duplicate SlotIDs.
	slots := make([]PlannedSlot, 0, preTotal)
	seenSlotID := make(map[string]int, preTotal)
	for _, p := range panels {
		for _, c := range p.Cases {
			for rep := int64(1); rep <= p.Repeats; rep++ {
				pk, err := wire.ComputePairKey(wire.PairKeyInput{
					ProtocolSHA: protoSHA,
					FamilyID:    c.FamilyID,
					VariantID:   c.VariantID,
					Condition:   c.Condition,
					PacketSHA:   c.PacketSHA,
					Replicate:   rep,
				})
				if err != nil {
					return Schedule{}, fmt.Errorf("%w: pair key: %v", ErrInvalidSpec, err)
				}
				sid, err := wire.ComputeSlotID(wire.SlotKeyInput{
					PairKey: pk,
					ArmID:   p.ArmID,
					Stage:   p.Stage,
				})
				if err != nil {
					return Schedule{}, fmt.Errorf("%w: slot id: %v", ErrInvalidSpec, err)
				}
				if _, dup := seenSlotID[sid]; dup {
					return Schedule{}, fmt.Errorf("%w: slot_id %s duplicated (panel=%s case=%s rep=%d)", ErrDuplicateSlot, sid, p.PanelID, c.CaseID, rep)
				}
				ws := wire.Slot{
					Kind:          wire.KindSlot,
					ProtocolSHA:   protoSHA,
					CaseID:        c.CaseID,
					FamilyID:      c.FamilyID,
					VariantID:     c.VariantID,
					Condition:     c.Condition,
					ArmID:         p.ArmID,
					Replicate:     rep,
					Stage:         p.Stage,
					PacketSHA:     c.PacketSHA,
					StageInputSHA: c.PacketSHA,
					PairKey:       pk,
					SlotID:        sid,
					LimitID:       c.LimitID,
					Source:        wire.SourceEval,
				}
				if err := ws.Validate(); err != nil {
					return Schedule{}, fmt.Errorf("%w: %v", ErrInvalidSpec, err)
				}
				costs := maps.Clone(c.CostUnits)
				if costs == nil {
					costs = map[string]int64{}
				}
				seenSlotID[sid] = len(slots)
				slots = append(slots, PlannedSlot{
					Slot:      ws,
					PanelID:   p.PanelID,
					CostUnits: costs,
				})
			}
		}
	}

	// Canonical sort by ascending SlotID so downstream assignment is order-invariant.
	slices.SortFunc(slots, func(a, b PlannedSlot) int {
		return cmp.Compare(a.Slot.SlotID, b.Slot.SlotID)
	})

	// Enforce caps across all slots before tranche assignment.
	capReport, err := CheckCaps(slots, effectiveCaps)
	if err != nil {
		return Schedule{}, err
	}

	// Validate and assign explicit tranches (strict subsets of total slots).
	seenTrancheID := make(map[string]bool)
	trancheOrder := make([]string, 0, len(spec.Tranches)+1)
	trancheSlotIdxs := make(map[string][]int)

	for _, sel := range spec.Tranches {
		if err := sel.Validate(); err != nil {
			return Schedule{}, err
		}
		if seenTrancheID[sel.TrancheID] {
			return Schedule{}, fmt.Errorf("%w: duplicate tranche_id %q", ErrTrancheOverlap, sel.TrancheID)
		}
		seenTrancheID[sel.TrancheID] = true
		trancheOrder = append(trancheOrder, sel.TrancheID)

		panelFilter := make(map[string]bool, len(sel.PanelIDs))
		for _, pid := range sel.PanelIDs {
			p, ok := panelByID[pid]
			if !ok {
				return Schedule{}, fmt.Errorf("%w: tranche %q references unknown panel %q", ErrInvalidSpec, sel.TrancheID, pid)
			}
			if panelFilter[pid] {
				return Schedule{}, fmt.Errorf("%w: tranche %q lists duplicate panel %q", ErrInvalidSpec, sel.TrancheID, pid)
			}
			if sel.MaxReplicate > p.Repeats {
				return Schedule{}, fmt.Errorf("%w: tranche %q max_replicate %d > panel %q repeats %d", ErrInvalidSpec, sel.TrancheID, sel.MaxReplicate, pid, p.Repeats)
			}
			panelFilter[pid] = true
		}
		sortedPanelIDs := slices.Sorted(maps.Keys(panelFilter))

		caseFilter := make(map[string]bool, len(sel.CaseIDs))
		if len(sel.CaseIDs) > 0 {
			for _, cid := range sel.CaseIDs {
				if caseFilter[cid] {
					return Schedule{}, fmt.Errorf("%w: tranche %q lists duplicate case %q", ErrInvalidSpec, sel.TrancheID, cid)
				}
				foundAny := false
				for _, pid := range sortedPanelIDs {
					if panelCaseSets[pid][cid] {
						foundAny = true
					} else if sel.RequireShared {
						return Schedule{}, fmt.Errorf("%w: tranche %q case %q is not shared with panel %q", ErrInvalidSpec, sel.TrancheID, cid, pid)
					}
				}
				if !foundAny {
					return Schedule{}, fmt.Errorf("%w: tranche %q case %q not present in selected panels", ErrSlotNotFound, sel.TrancheID, cid)
				}
				caseFilter[cid] = true
			}
		} else if sel.RequireShared {
			for _, cid := range slices.Sorted(maps.Keys(panelCaseSets[sortedPanelIDs[0]])) {
				sharedAll := true
				for _, pid := range sortedPanelIDs[1:] {
					if !panelCaseSets[pid][cid] {
						sharedAll = false
						break
					}
				}
				if sharedAll {
					caseFilter[cid] = true
				}
			}
		}

		for i := range slots {
			ps := &slots[i]
			if !panelFilter[ps.PanelID] || ps.Slot.Replicate > sel.MaxReplicate {
				continue
			}
			if (len(sel.CaseIDs) > 0 || sel.RequireShared) && !caseFilter[ps.Slot.CaseID] {
				continue
			}
			if ps.TrancheID != "" {
				return Schedule{}, fmt.Errorf("%w: slot %s already assigned to tranche %q", ErrTrancheOverlap, ps.Slot.SlotID, ps.TrancheID)
			}
			ps.TrancheID = sel.TrancheID
			trancheSlotIdxs[sel.TrancheID] = append(trancheSlotIdxs[sel.TrancheID], i)
		}
		cnt := int64(len(trancheSlotIdxs[sel.TrancheID]))
		if cnt == 0 {
			return Schedule{}, fmt.Errorf("%w: tranche %q selected 0 slots", ErrSlotNotFound, sel.TrancheID)
		}
		if sel.MaxSlots > 0 && cnt > sel.MaxSlots {
			return Schedule{}, fmt.Errorf("%w: tranche %q slots %d > cap %d", ErrOvercommit, sel.TrancheID, cnt, sel.MaxSlots)
		}
		if effectiveCaps.MaxSlotsPerTranche > 0 && cnt > effectiveCaps.MaxSlotsPerTranche {
			return Schedule{}, fmt.Errorf("%w: tranche %q slots %d > max_slots_per_tranche %d", ErrOvercommit, sel.TrancheID, cnt, effectiveCaps.MaxSlotsPerTranche)
		}
	}

	// Assign remaining slots to remainder tranche (optionally chunked into blocks).
	remBase := spec.RemainderTrancheID
	if remBase == "" {
		remBase = "tranche_main"
	}
	if err := wire.ValidateID(remBase); err != nil {
		return Schedule{}, fmt.Errorf("%w: remainder_tranche_id: %v", ErrInvalidSpec, err)
	}
	var remIdxs []int
	for i := range slots {
		if slots[i].TrancheID == "" {
			remIdxs = append(remIdxs, i)
		}
	}
	if len(remIdxs) > 0 {
		blockLimit := spec.MaxTrancheSize
		if effectiveCaps.MaxSlotsPerTranche > 0 && (blockLimit == 0 || effectiveCaps.MaxSlotsPerTranche < blockLimit) {
			blockLimit = effectiveCaps.MaxSlotsPerTranche
		}
		if err := assignRemainderTranches(slots, remIdxs, remBase, blockLimit, spec.BlockByPairKey, seenTrancheID, &trancheOrder, trancheSlotIdxs); err != nil {
			return Schedule{}, err
		}
	}

	// If BlockByPairKey is enabled, ensure no matched PairKey spans multiple tranches.
	if spec.BlockByPairKey {
		pairTranche := make(map[string]string, len(slots))
		for _, ps := range slots {
			if prev, ok := pairTranche[ps.Slot.PairKey]; ok && prev != ps.TrancheID {
				return Schedule{}, fmt.Errorf("%w: pair_key %s spans tranches %q and %q", ErrSplitPair, ps.Slot.PairKey, prev, ps.TrancheID)
			}
			pairTranche[ps.Slot.PairKey] = ps.TrancheID
		}
	}

	// Compute deterministic blinded IDs and per-tranche blinded execution order.
	tranches := make([]TrancheSummary, 0, len(trancheOrder))
	blinded := make([]BlindedAssignment, 0, len(slots))
	seenBlind := make(map[string]bool, len(slots))
	var globalOrder int64

	for _, tid := range trancheOrder {
		idxs := trancheSlotIdxs[tid]
		sortKeys := make([]blindSortKey, len(idxs))
		for j, idx := range idxs {
			sid := slots[idx].Slot.SlotID
			okHex, err := orderKeyFor(spec.Seed, protoSHA, tid, sid)
			if err != nil {
				return Schedule{}, err
			}
			bid, err := blindIDFor(spec.Seed, protoSHA, tid, sid)
			if err != nil {
				return Schedule{}, err
			}
			if seenBlind[bid] {
				return Schedule{}, fmt.Errorf("%w: duplicate blind_id %q", ErrDuplicateSlot, bid)
			}
			seenBlind[bid] = true
			sortKeys[j] = blindSortKey{idx: idx, slotID: sid, key: okHex, bid: bid}
		}
		sortBlindKeys(sortKeys)

		slotIDs := make([]string, len(idxs))
		blindOrder := make([]string, len(idxs))
		pairSet := make(map[string]struct{}, len(idxs))
		bTotals := make(map[string]int64)

		for j, sk := range sortKeys {
			globalOrder++
			ps := &slots[sk.idx]
			ps.BlindID = sk.bid
			ps.OrderIndex = globalOrder
			blindOrder[j] = sk.bid
			slotIDs[j] = ps.Slot.SlotID
			pairSet[ps.Slot.PairKey] = struct{}{}
			for k, v := range ps.CostUnits {
				nextB, err := checkedAdd(bTotals[k], v)
				if err != nil {
					return Schedule{}, err
				}
				bTotals[k] = nextB
			}
			blinded = append(blinded, BlindedAssignment{
				BlindID:    ps.BlindID,
				PairKey:    ps.Slot.PairKey,
				TrancheID:  tid,
				OrderIndex: ps.OrderIndex,
				PacketSHA:  ps.Slot.PacketSHA,
				Stage:      ps.Slot.Stage,
				LimitID:    ps.Slot.LimitID,
			})
		}
		slices.Sort(slotIDs)
		tranches = append(tranches, TrancheSummary{
			TrancheID:    tid,
			SlotCount:    int64(len(idxs)),
			PairCount:    int64(len(pairSet)),
			SlotIDs:      slotIDs,
			BlindOrder:   blindOrder,
			BucketTotals: bTotals,
		})
	}

	sched := Schedule{
		Kind:           KindSchedule,
		ProtocolSHA:    protoSHA,
		Seed:           spec.Seed,
		BlockByPairKey: spec.BlockByPairKey,
		TotalSlots:     int64(len(slots)),
		Slots:          slots,
		Tranches:       tranches,
		Blinded:        blinded,
		Caps:           capReport,
	}
	hdr, err := sched.Header()
	if err != nil {
		return Schedule{}, err
	}
	schedSHA, err := wire.CanonicalSHA256(hdr)
	if err != nil {
		return Schedule{}, err
	}
	sched.ScheduleSHA = schedSHA
	return sched, nil
}

func assignRemainderTranches(
	slots []PlannedSlot,
	remIdxs []int,
	baseID string,
	blockLimit int64,
	blockByPair bool,
	seenTranche map[string]bool,
	trancheOrder *[]string,
	trancheSlotIdxs map[string][]int,
) error {
	if blockLimit <= 0 || int64(len(remIdxs)) <= blockLimit {
		if seenTranche[baseID] {
			return fmt.Errorf("%w: remainder_tranche_id %q collides with explicit tranche", ErrTrancheOverlap, baseID)
		}
		seenTranche[baseID] = true
		*trancheOrder = append(*trancheOrder, baseID)
		for _, idx := range remIdxs {
			slots[idx].TrancheID = baseID
		}
		trancheSlotIdxs[baseID] = append(trancheSlotIdxs[baseID], remIdxs...)
		return nil
	}

	// Group remainder by PairKey when blocking by pair so chunks never split a matched pair.
	type group struct {
		key  string
		idxs []int
	}
	var groups []group
	if blockByPair {
		byPK := make(map[string][]int)
		for _, idx := range remIdxs {
			pk := slots[idx].Slot.PairKey
			byPK[pk] = append(byPK[pk], idx)
		}
		pks := make([]string, 0, len(byPK))
		for pk := range byPK {
			pks = append(pks, pk)
		}
		slices.Sort(pks)
		for _, pk := range pks {
			if int64(len(byPK[pk])) > blockLimit {
				return fmt.Errorf("%w: pair_key %s size %d exceeds block limit %d", ErrOvercommit, pk, len(byPK[pk]), blockLimit)
			}
			groups = append(groups, group{key: pk, idxs: byPK[pk]})
		}
	} else {
		for _, idx := range remIdxs {
			groups = append(groups, group{key: slots[idx].Slot.SlotID, idxs: []int{idx}})
		}
	}

	chunkNo := 1
	var curIdxs []int
	flush := func() error {
		if len(curIdxs) == 0 {
			return nil
		}
		tid := fmt.Sprintf("%s_%02d", baseID, chunkNo)
		chunkNo++
		if err := wire.ValidateID(tid); err != nil {
			return fmt.Errorf("%w: generated tranche_id %q invalid: %v", ErrInvalidSpec, tid, err)
		}
		if seenTranche[tid] {
			return fmt.Errorf("%w: generated tranche_id %q collides", ErrTrancheOverlap, tid)
		}
		seenTranche[tid] = true
		*trancheOrder = append(*trancheOrder, tid)
		for _, idx := range curIdxs {
			slots[idx].TrancheID = tid
		}
		trancheSlotIdxs[tid] = append([]int(nil), curIdxs...)
		curIdxs = curIdxs[:0]
		return nil
	}
	for _, g := range groups {
		if int64(len(curIdxs)+len(g.idxs)) > blockLimit {
			if err := flush(); err != nil {
				return err
			}
		}
		curIdxs = append(curIdxs, g.idxs...)
	}
	return flush()
}

// VerifyProtocol checks that proto's canonical digest matches sched.ProtocolSHA.
func VerifyProtocol(sched Schedule, proto wire.Protocol) error {
	if err := proto.Validate(); err != nil {
		return fmt.Errorf("%w: invalid protocol: %v", ErrInvalidSpec, err)
	}
	gotSHA, err := wire.CanonicalSHA256(proto)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSpec, err)
	}
	if gotSHA != sched.ProtocolSHA {
		return fmt.Errorf("%w: schedule bound to %s, protocol is %s", ErrProtocolChanged, sched.ProtocolSHA, gotSHA)
	}
	return nil
}

type blindSortKey struct {
	idx    int
	slotID string
	key    string
	bid    string
}

func orderKeyFor(seed uint64, protoSHA, trancheID, slotID string) (string, error) {
	return wire.SeedDigest(seed, fmt.Sprintf("decathlon/order/v1/%s/%s/%s", protoSHA, trancheID, slotID))
}

func blindIDFor(seed uint64, protoSHA, trancheID, slotID string) (string, error) {
	bkHex, err := wire.SeedDigest(seed, fmt.Sprintf("decathlon/blind/v1/%s/%s/%s", protoSHA, trancheID, slotID))
	if err != nil {
		return "", err
	}
	return "blk_" + bkHex[:32], nil
}

func sortBlindKeys(keys []blindSortKey) {
	slices.SortFunc(keys, func(a, b blindSortKey) int {
		if c := cmp.Compare(a.key, b.key); c != 0 {
			return c
		}
		return cmp.Compare(a.slotID, b.slotID)
	})
}

func capReportsEqual(a, b CapReport) bool {
	return a.TotalSlots == b.TotalSlots &&
		a.MaxTotalSlots == b.MaxTotalSlots &&
		a.RemainingSlots == b.RemainingSlots &&
		maps.Equal(a.PerPanelSlots, b.PerPanelSlots) &&
		maps.Equal(a.PerPanelCaps, b.PerPanelCaps) &&
		maps.Equal(a.BucketTotals, b.BucketTotals) &&
		maps.Equal(a.BucketCaps, b.BucketCaps) &&
		maps.Equal(a.RemainingBuckets, b.RemainingBuckets)
}

// VerifySchedule independently verifies protocol binding, every wire.Slot,
// canonical SlotID ordering and uniqueness, deterministic seed-derived BlindIDs
// and per-tranche blinded order, exact 1:1 BlindedAssignment views, disjoint
// complete tranche partitioning (including pair-blocking when enabled,
// PairCount, and BucketTotals), exact CapReport arithmetic, and ScheduleSHA.
func VerifySchedule(sched Schedule, proto wire.Protocol) error {
	if err := VerifyProtocol(sched, proto); err != nil {
		return err
	}
	if sched.Kind != KindSchedule {
		return fmt.Errorf("%w: kind %q != %q", ErrInvalidSchedule, sched.Kind, KindSchedule)
	}
	if sched.TotalSlots <= 0 {
		return fmt.Errorf("%w: total_slots %d must be > 0", ErrInvalidSchedule, sched.TotalSlots)
	}
	if int64(len(sched.Slots)) != sched.TotalSlots || int64(len(sched.Blinded)) != sched.TotalSlots {
		return fmt.Errorf("%w: slot count mismatch total=%d slots=%d blinded=%d",
			ErrInvalidSchedule, sched.TotalSlots, len(sched.Slots), len(sched.Blinded))
	}
	seenSlot := make(map[string]PlannedSlot, len(sched.Slots))
	seenBlind := make(map[string]PlannedSlot, len(sched.Slots))
	var prevSlotID string
	for i, ps := range sched.Slots {
		if err := wire.ValidateID(ps.PanelID); err != nil {
			return fmt.Errorf("%w: slot[%d] panel_id: %v", ErrInvalidSchedule, i, err)
		}
		if err := wire.ValidateID(ps.TrancheID); err != nil {
			return fmt.Errorf("%w: slot[%d] tranche_id: %v", ErrInvalidSchedule, i, err)
		}
		if err := ps.Slot.Validate(); err != nil {
			return fmt.Errorf("%w: invalid slot: %v", ErrInvalidSchedule, err)
		}
		if ps.Slot.ProtocolSHA != sched.ProtocolSHA {
			return fmt.Errorf("%w: slot %s protocol_sha mismatch", ErrProtocolChanged, ps.Slot.SlotID)
		}
		if _, dup := seenSlot[ps.Slot.SlotID]; dup {
			return fmt.Errorf("%w: duplicate slot_id %s", ErrDuplicateSlot, ps.Slot.SlotID)
		}
		if i > 0 && ps.Slot.SlotID <= prevSlotID {
			return fmt.Errorf("%w: slots not sorted canonically by slot_id at index %d", ErrInvalidSchedule, i)
		}
		prevSlotID = ps.Slot.SlotID
		seenSlot[ps.Slot.SlotID] = ps

		expectedBID, err := blindIDFor(sched.Seed, sched.ProtocolSHA, ps.TrancheID, ps.Slot.SlotID)
		if err != nil {
			return err
		}
		if ps.BlindID != expectedBID {
			return fmt.Errorf("%w: slot %s blind_id mismatch got %q want %q", ErrInvalidSchedule, ps.Slot.SlotID, ps.BlindID, expectedBID)
		}
		if _, dup := seenBlind[ps.BlindID]; dup {
			return fmt.Errorf("%w: duplicate blind_id %q", ErrInvalidSchedule, ps.BlindID)
		}
		seenBlind[ps.BlindID] = ps
	}

	// Verify tranches partition sched.Slots cleanly, preserve deterministic blinded
	// order, match PairCount and BucketTotals, and match sched.Blinded 1:1.
	seenTranche := make(map[string]bool, len(sched.Tranches))
	assignedTranche := make(map[string]string, len(sched.Slots))
	var trancheSum int64
	var globalOrder int64
	for _, tr := range sched.Tranches {
		if err := wire.ValidateID(tr.TrancheID); err != nil {
			return fmt.Errorf("%w: tranche_id: %v", ErrInvalidSchedule, err)
		}
		if seenTranche[tr.TrancheID] {
			return fmt.Errorf("%w: duplicate tranche_id %q", ErrTrancheOverlap, tr.TrancheID)
		}
		seenTranche[tr.TrancheID] = true
		if tr.SlotCount <= 0 || int64(len(tr.SlotIDs)) != tr.SlotCount || int64(len(tr.BlindOrder)) != tr.SlotCount {
			return fmt.Errorf("%w: tranche %q count mismatch", ErrInvalidSchedule, tr.TrancheID)
		}
		pairSet := make(map[string]struct{}, len(tr.SlotIDs))
		bTotals := make(map[string]int64)
		sortKeys := make([]blindSortKey, len(tr.SlotIDs))
		for j, sid := range tr.SlotIDs {
			ps, ok := seenSlot[sid]
			if !ok {
				return fmt.Errorf("%w: tranche %q slot %s absent from total schedule", ErrSlotNotFound, tr.TrancheID, sid)
			}
			if ps.TrancheID != tr.TrancheID {
				return fmt.Errorf("%w: slot %s tranche mismatch %q vs %q", ErrInvalidSchedule, sid, ps.TrancheID, tr.TrancheID)
			}
			if prev, dup := assignedTranche[sid]; dup {
				return fmt.Errorf("%w: slot %s in both %q and %q", ErrTrancheOverlap, sid, prev, tr.TrancheID)
			}
			if j > 0 && sid <= tr.SlotIDs[j-1] {
				return fmt.Errorf("%w: tranche %q slot_ids not sorted strictly at index %d", ErrInvalidSchedule, tr.TrancheID, j)
			}
			assignedTranche[sid] = tr.TrancheID
			pairSet[ps.Slot.PairKey] = struct{}{}
			for _, k := range slices.Sorted(maps.Keys(ps.CostUnits)) {
				nextB, err := checkedAdd(bTotals[k], ps.CostUnits[k])
				if err != nil {
					return err
				}
				bTotals[k] = nextB
			}
			okHex, err := orderKeyFor(sched.Seed, sched.ProtocolSHA, tr.TrancheID, sid)
			if err != nil {
				return err
			}
			sortKeys[j] = blindSortKey{slotID: sid, key: okHex, bid: ps.BlindID}
		}
		if tr.PairCount != int64(len(pairSet)) {
			return fmt.Errorf("%w: tranche %q pair_count got %d want %d", ErrInvalidSchedule, tr.TrancheID, tr.PairCount, len(pairSet))
		}
		if !maps.Equal(tr.BucketTotals, bTotals) {
			return fmt.Errorf("%w: tranche %q bucket_totals mismatch", ErrInvalidSchedule, tr.TrancheID)
		}
		sortBlindKeys(sortKeys)
		for j, sk := range sortKeys {
			if tr.BlindOrder[j] != sk.bid {
				return fmt.Errorf("%w: tranche %q blind_order[%d] mismatch got %q want %q",
					ErrInvalidSchedule, tr.TrancheID, j, tr.BlindOrder[j], sk.bid)
			}
			ps := seenBlind[sk.bid]
			globalOrder++
			if ps.OrderIndex != globalOrder {
				return fmt.Errorf("%w: slot %s order_index got %d want %d",
					ErrInvalidSchedule, ps.Slot.SlotID, ps.OrderIndex, globalOrder)
			}
			wantBlinded := BlindedAssignment{
				BlindID:    ps.BlindID,
				PairKey:    ps.Slot.PairKey,
				TrancheID:  tr.TrancheID,
				OrderIndex: globalOrder,
				PacketSHA:  ps.Slot.PacketSHA,
				Stage:      ps.Slot.Stage,
				LimitID:    ps.Slot.LimitID,
			}
			if sched.Blinded[globalOrder-1] != wantBlinded {
				return fmt.Errorf("%w: blinded[%d] mismatch for %s", ErrInvalidSchedule, globalOrder-1, ps.BlindID)
			}
		}
		var err error
		trancheSum, err = checkedAdd(trancheSum, tr.SlotCount)
		if err != nil {
			return err
		}
	}
	if trancheSum != sched.TotalSlots || int64(len(assignedTranche)) != sched.TotalSlots || globalOrder != sched.TotalSlots {
		return fmt.Errorf("%w: tranche partition sum %d != total %d", ErrInvalidSchedule, trancheSum, sched.TotalSlots)
	}

	if sched.BlockByPairKey {
		pairTranche := make(map[string]string, len(sched.Slots))
		for _, ps := range sched.Slots {
			if prev, ok := pairTranche[ps.Slot.PairKey]; ok && prev != ps.TrancheID {
				return fmt.Errorf("%w: pair_key %s spans tranches %q and %q", ErrSplitPair, ps.Slot.PairKey, prev, ps.TrancheID)
			}
			pairTranche[ps.Slot.PairKey] = ps.TrancheID
		}
	}

	// Verify cap report against stored cap ceilings.
	caps := CapSpec{
		MaxTotalSlots: sched.Caps.MaxTotalSlots,
		BucketCaps:    sched.Caps.BucketCaps,
		PerPanelCaps:  sched.Caps.PerPanelCaps,
	}
	gotCaps, err := CheckCaps(sched.Slots, caps)
	if err != nil {
		return err
	}
	if !capReportsEqual(sched.Caps, gotCaps) {
		return fmt.Errorf("%w: cap report mismatch", ErrInvalidSchedule)
	}

	hdr, err := sched.Header()
	if err != nil {
		return err
	}
	if err := hdr.Validate(); err != nil {
		return err
	}
	gotSHA, err := wire.CanonicalSHA256(hdr)
	if err != nil {
		return err
	}
	if gotSHA != sched.ScheduleSHA {
		return fmt.Errorf("%w: schedule_sha mismatch got %s want %s", ErrInvalidSchedule, gotSHA, sched.ScheduleSHA)
	}
	return nil
}

// BuildCanonicalAnonymousSpec builds the D13 canonical 9-panel anonymous spec
// (lengths 90,90,70,50,50,50,10,50,10 x repeats -> 1,410 slots at repeats=3)
// with the first `sharedCases` cases shared between panel_01 and panel_02 and
// selected into tranche_pilot (2 x 7 x 1 = 14 slots inside the 1,410 total).
func BuildCanonicalAnonymousSpec(proto wire.Protocol, seed uint64, sharedCases, repeats int64, caps CapSpec) (ScheduleSpec, error) {
	lengths := DefaultAnonymousPanelLengths()
	if repeats < 1 {
		return ScheduleSpec{}, fmt.Errorf("%w: repeats %d must be >= 1", ErrInvalidSpec, repeats)
	}
	if sharedCases < 1 || sharedCases > lengths[0] || sharedCases > lengths[1] {
		return ScheduleSpec{}, fmt.Errorf("%w: sharedCases %d out of range", ErrInvalidSpec, sharedCases)
	}
	shared := make([]PanelCase, sharedCases)
	sharedIDs := make([]string, sharedCases)
	for i := int64(0); i < sharedCases; i++ {
		cid := fmt.Sprintf("shared_%02d", i+1)
		sharedIDs[i] = cid
		shared[i] = PanelCase{
			CaseID:    cid,
			FamilyID:  "fam_" + cid,
			VariantID: cid,
			Condition: wire.ConditionBase,
			PacketSHA: wire.DigestBytes([]byte("decathlon/anon/shared/" + cid)),
			LimitID:   "lim_anon_v1",
			CostUnits: map[string]int64{"fixture_tokens": 1},
		}
	}

	panels := make([]PanelSpec, len(lengths))
	for i, n := range lengths {
		pid := fmt.Sprintf("panel_%02d", i+1)
		arm := fmt.Sprintf("arm_%02d", i+1)
		cases := make([]PanelCase, 0, n)
		startIdx := int64(0)
		if i == 0 || i == 1 {
			cases = append(cases, shared...)
			startIdx = sharedCases
		}
		for j := startIdx; j < n; j++ {
			cid := fmt.Sprintf("p%02d_c%03d", i+1, j+1)
			cases = append(cases, PanelCase{
				CaseID:    cid,
				FamilyID:  "fam_" + cid,
				VariantID: cid,
				Condition: wire.ConditionBase,
				PacketSHA: wire.DigestBytes([]byte("decathlon/anon/" + cid)),
				LimitID:   "lim_anon_v1",
				CostUnits: map[string]int64{"fixture_tokens": 1},
			})
		}
		panels[i] = PanelSpec{
			PanelID: pid,
			ArmID:   arm,
			Cases:   cases,
			Repeats: repeats,
			Stage:   wire.StagePrimary,
		}
	}

	return ScheduleSpec{
		Protocol: proto,
		Seed:     seed,
		Panels:   panels,
		Caps:     caps,
		Tranches: []TrancheSelector{
			{
				TrancheID:     "tranche_pilot",
				PanelIDs:      []string{"panel_01", "panel_02"},
				CaseIDs:       sharedIDs,
				MaxReplicate:  DefaultPilotRepeats,
				RequireShared: true,
			},
		},
		RemainderTrancheID: "tranche_main",
		BlockByPairKey:     true,
	}, nil
}

func computeSlotsRoot(slots []PlannedSlot) (string, error) {
	h := sha256.New()
	h.Write([]byte("decathlon/slots-root/v1\x00"))
	for _, ps := range slots {
		d, err := wire.CanonicalSHA256(ps)
		if err != nil {
			return "", err
		}
		h.Write([]byte(d))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type trancheDigestProjection struct {
	TrancheID         string           `json:"tranche_id"`
	SlotCount         int64            `json:"slot_count"`
	PairCount         int64            `json:"pair_count"`
	SlotIDsRootSHA    string           `json:"slot_ids_root_sha"`
	BlindOrderRootSHA string           `json:"blind_order_root_sha"`
	BucketTotals      map[string]int64 `json:"bucket_totals"`
}

func computeStringSliceRoot(domain string, items []string) string {
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write([]byte{0})
	for _, s := range items {
		d := wire.DigestBytes([]byte(s))
		h.Write([]byte(d))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func computeTranchesRoot(tranches []TrancheSummary) (string, error) {
	h := sha256.New()
	h.Write([]byte("decathlon/tranches-root/v1\x00"))
	for _, tr := range tranches {
		bTotals := tr.BucketTotals
		if bTotals == nil {
			bTotals = map[string]int64{}
		}
		proj := trancheDigestProjection{
			TrancheID:         tr.TrancheID,
			SlotCount:         tr.SlotCount,
			PairCount:         tr.PairCount,
			SlotIDsRootSHA:    computeStringSliceRoot("decathlon/tranche-slot-ids/v1", tr.SlotIDs),
			BlindOrderRootSHA: computeStringSliceRoot("decathlon/tranche-blind-order/v1", tr.BlindOrder),
			BucketTotals:      bTotals,
		}
		d, err := wire.CanonicalSHA256(proj)
		if err != nil {
			return "", err
		}
		h.Write([]byte(d))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func computeBlindedRoot(blinded []BlindedAssignment) (string, error) {
	h := sha256.New()
	h.Write([]byte("decathlon/blinded-root/v1\x00"))
	for _, b := range blinded {
		d, err := wire.CanonicalSHA256(b)
		if err != nil {
			return "", err
		}
		h.Write([]byte(d))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// IsAnonymousID reports whether s contains no whitespace and satisfies wire.ValidateID.
func IsAnonymousID(s string) bool {
	return !strings.ContainsAny(s, " \t\r\n") && wire.ValidateID(s) == nil
}
