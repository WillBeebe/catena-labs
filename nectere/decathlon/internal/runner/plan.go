package runner

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// KindPlan identifies the canonical runner plan record kind.
const KindPlan = "decathlon/plan/v1"

// ValidateMode enforces fixture-only execution for the offline Decathlon lab.
// Any mode other than wire.OriginFixture ("fixture") is refused.
func ValidateMode(mode string) error {
	if mode != wire.OriginFixture {
		return fmt.Errorf("%w: got mode %q", ErrNonFixtureMode, mode)
	}
	return nil
}

// CaseBinding identifies one candidate-visible case variant bound into a Plan.
// It never carries oracle bytes or ground truth.
type CaseBinding struct {
	CaseID        string   `json:"case_id"`
	FamilyID      string   `json:"family_id"`
	VariantID     string   `json:"variant_id"`
	Conditions    []string `json:"conditions"`
	PacketSHA     string   `json:"packet_sha"`
	StageInputSHA string   `json:"stage_input_sha"`
	LimitID       string   `json:"limit_id"`
}

// Validate checks all CaseBinding identifiers and digests.
func (cb CaseBinding) Validate() error {
	if err := wire.ValidateID(cb.CaseID); err != nil {
		return fmt.Errorf("%w: case_id: %v", ErrInvalidPlan, err)
	}
	if err := wire.ValidateID(cb.FamilyID); err != nil {
		return fmt.Errorf("%w: family_id: %v", ErrInvalidPlan, err)
	}
	if err := wire.ValidateID(cb.VariantID); err != nil {
		return fmt.Errorf("%w: variant_id: %v", ErrInvalidPlan, err)
	}
	if len(cb.Conditions) == 0 {
		return fmt.Errorf("%w: case %q conditions must be non-empty", ErrInvalidPlan, cb.CaseID)
	}
	seenCond := make(map[string]struct{}, len(cb.Conditions))
	for _, cond := range cb.Conditions {
		if err := wire.ValidateEnum("condition", cond, wire.ValidConditions()); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidPlan, err)
		}
		if _, dup := seenCond[cond]; dup {
			return fmt.Errorf("%w: duplicate condition %q in case %q", ErrInvalidPlan, cond, cb.CaseID)
		}
		seenCond[cond] = struct{}{}
	}
	if err := wire.ValidateSHA256(cb.PacketSHA); err != nil {
		return fmt.Errorf("%w: packet_sha: %v", ErrInvalidPlan, err)
	}
	if cb.StageInputSHA != "" {
		if err := wire.ValidateSHA256(cb.StageInputSHA); err != nil {
			return fmt.Errorf("%w: stage_input_sha: %v", ErrInvalidPlan, err)
		}
	}
	if err := wire.ValidateID(cb.LimitID); err != nil {
		return fmt.Errorf("%w: limit_id: %v", ErrInvalidPlan, err)
	}
	return nil
}

// PlanSpec configures deterministic paired-slot planning.
type PlanSpec struct {
	Protocol   wire.Protocol
	Mode       string
	Seed       uint64
	Cases      []CaseBinding
	Arms       []string
	Replicates int64
	Stages     []string
}

// Plan is the frozen, deterministic output of PlanSlots.
type Plan struct {
	Kind           string      `json:"kind"`
	Mode           string      `json:"mode"`
	ProtocolSHA    string      `json:"protocol_sha"`
	Seed           uint64      `json:"seed"`
	Slots          []wire.Slot `json:"slots"`
	ExecutionOrder []string    `json:"execution_order"`
	PlanSHA        string      `json:"plan_sha"`
}

type planDigestProjection struct {
	Kind           string      `json:"kind"`
	Mode           string      `json:"mode"`
	ProtocolSHA    string      `json:"protocol_sha"`
	Seed           uint64      `json:"seed"`
	Slots          []wire.Slot `json:"slots"`
	ExecutionOrder []string    `json:"execution_order"`
}

// PlanSlots freezes paired slots across cases, conditions, replicates, arms,
// and stages, then computes a deterministic blinded execution order from Seed.
//
// Invariants:
//   - Refuses any non-fixture mode before allocating slots.
//   - PairKey binds protocol_sha, family_id, variant_id, condition, packet_sha,
//     and replicate, excluding arm_id and stage.
//   - SlotID binds pair_key, arm_id, and stage; duplicate SlotIDs fail closed.
//   - Slots are stored in canonical ascending SlotID order; ExecutionOrder is
//     a deterministic blinded permutation driven solely by (Seed, ProtocolSHA)
//     and independent of input slice ordering.
func PlanSlots(spec PlanSpec) (Plan, error) {
	if err := ValidateMode(spec.Mode); err != nil {
		return Plan{}, err
	}
	if err := spec.Protocol.Validate(); err != nil {
		return Plan{}, fmt.Errorf("%w: protocol: %v", ErrInvalidPlan, err)
	}
	if len(spec.Cases) == 0 {
		return Plan{}, fmt.Errorf("%w: cases must be non-empty", ErrInvalidPlan)
	}
	if len(spec.Arms) == 0 {
		return Plan{}, fmt.Errorf("%w: arms must be non-empty", ErrInvalidPlan)
	}
	if spec.Replicates < 1 {
		return Plan{}, fmt.Errorf("%w: replicates %d must be >= 1", ErrInvalidPlan, spec.Replicates)
	}

	arms := make([]string, 0, len(spec.Arms))
	seenArm := make(map[string]struct{}, len(spec.Arms))
	for _, arm := range spec.Arms {
		if err := wire.ValidateID(arm); err != nil {
			return Plan{}, fmt.Errorf("%w: arm_id %q: %v", ErrInvalidPlan, arm, err)
		}
		if _, dup := seenArm[arm]; dup {
			return Plan{}, fmt.Errorf("%w: duplicate arm_id %q", ErrInvalidPlan, arm)
		}
		seenArm[arm] = struct{}{}
		arms = append(arms, arm)
	}
	slices.Sort(arms)

	stages := spec.Stages
	if len(stages) == 0 {
		stages = []string{wire.StagePrimary}
	}
	cleanStages := make([]string, 0, len(stages))
	seenStage := make(map[string]struct{}, len(stages))
	for _, st := range stages {
		if err := wire.ValidateEnum("stage", st, wire.ValidStages()); err != nil {
			return Plan{}, fmt.Errorf("%w: %v", ErrInvalidPlan, err)
		}
		if _, dup := seenStage[st]; dup {
			return Plan{}, fmt.Errorf("%w: duplicate stage %q", ErrInvalidPlan, st)
		}
		seenStage[st] = struct{}{}
		cleanStages = append(cleanStages, st)
	}
	slices.Sort(cleanStages)

	protoSHA, err := wire.CanonicalSHA256(spec.Protocol)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: protocol digest: %v", ErrInvalidPlan, err)
	}

	seenSlots := make(map[string]struct{})
	slots := make([]wire.Slot, 0, len(spec.Cases)*len(arms)*int(spec.Replicates)*len(cleanStages))

	for _, cb := range spec.Cases {
		if err := cb.Validate(); err != nil {
			return Plan{}, err
		}
		stageInputSHA := cb.StageInputSHA
		if stageInputSHA == "" {
			stageInputSHA = cb.PacketSHA
		}
		conds := slices.Clone(cb.Conditions)
		slices.Sort(conds)

		for _, cond := range conds {
			for rep := int64(1); rep <= spec.Replicates; rep++ {
				pairKey, err := wire.ComputePairKey(wire.PairKeyInput{
					ProtocolSHA: protoSHA,
					FamilyID:    cb.FamilyID,
					VariantID:   cb.VariantID,
					Condition:   cond,
					PacketSHA:   cb.PacketSHA,
					Replicate:   rep,
				})
				if err != nil {
					return Plan{}, fmt.Errorf("%w: pair_key: %v", ErrInvalidPlan, err)
				}
				for _, arm := range arms {
					for _, st := range cleanStages {
						slotID, err := wire.ComputeSlotID(wire.SlotKeyInput{
							PairKey: pairKey,
							ArmID:   arm,
							Stage:   st,
						})
						if err != nil {
							return Plan{}, fmt.Errorf("%w: slot_id: %v", ErrInvalidPlan, err)
						}
						if _, dup := seenSlots[slotID]; dup {
							return Plan{}, fmt.Errorf("%w: %s", ErrDuplicateSlot, slotID)
						}
						seenSlots[slotID] = struct{}{}

						slot := wire.Slot{
							Kind:          wire.KindSlot,
							ProtocolSHA:   protoSHA,
							CaseID:        cb.CaseID,
							FamilyID:      cb.FamilyID,
							VariantID:     cb.VariantID,
							Condition:     cond,
							ArmID:         arm,
							Replicate:     rep,
							Stage:         st,
							PacketSHA:     cb.PacketSHA,
							StageInputSHA: stageInputSHA,
							PairKey:       pairKey,
							SlotID:        slotID,
							LimitID:       cb.LimitID,
							Source:        wire.SourceEval,
						}
						if err := slot.Validate(); err != nil {
							return Plan{}, fmt.Errorf("%w: slot validate: %v", ErrInvalidPlan, err)
						}
						slots = append(slots, slot)
					}
				}
			}
		}
	}

	// Canonicalize slot list by SlotID so Plan is invariant to caller slice ordering.
	slices.SortFunc(slots, func(a, b wire.Slot) int {
		if a.SlotID < b.SlotID {
			return -1
		}
		if a.SlotID > b.SlotID {
			return 1
		}
		return 0
	})

	execOrder := ShuffleSlotIDs(slots, spec.Seed, protoSHA)

	planSHA, err := wire.CanonicalSHA256(planDigestProjection{
		Kind:           KindPlan,
		Mode:           spec.Mode,
		ProtocolSHA:    protoSHA,
		Seed:           spec.Seed,
		Slots:          slots,
		ExecutionOrder: execOrder,
	})
	if err != nil {
		return Plan{}, fmt.Errorf("%w: plan digest: %v", ErrInvalidPlan, err)
	}

	return Plan{
		Kind:           KindPlan,
		Mode:           spec.Mode,
		ProtocolSHA:    protoSHA,
		Seed:           spec.Seed,
		Slots:          slots,
		ExecutionOrder: execOrder,
		PlanSHA:        planSHA,
	}, nil
}

// ShuffleSlotIDs returns a deterministic blinded permutation of slot IDs
// derived solely from (seed, protocolSHA) using a SHA-256 counter-mode
// Fisher-Yates shuffle over the canonically sorted slot IDs.
func ShuffleSlotIDs(slots []wire.Slot, seed uint64, protocolSHA string) []string {
	ids := make([]string, len(slots))
	for i, s := range slots {
		ids[i] = s.SlotID
	}
	slices.Sort(ids)
	if len(ids) <= 1 {
		return ids
	}

	leSeed := wire.EncodeSeedLE(seed)
	var counter uint64
	nextUint64 := func() uint64 {
		var ctrBuf [8]byte
		binary.LittleEndian.PutUint64(ctrBuf[:], counter)
		counter++
		h := sha256.New()
		h.Write([]byte("decathlon/runner/shuffle/v1"))
		h.Write([]byte{0})
		h.Write(leSeed[:])
		h.Write([]byte(protocolSHA))
		h.Write(ctrBuf[:])
		sum := h.Sum(nil)
		return binary.LittleEndian.Uint64(sum[:8])
	}

	for i := len(ids) - 1; i > 0; i-- {
		j := int(nextUint64() % uint64(i+1))
		ids[i], ids[j] = ids[j], ids[i]
	}
	return ids
}

// SlotByID looks up a frozen wire.Slot in the Plan by SlotID.
func (p Plan) SlotByID(slotID string) (wire.Slot, bool) {
	for _, s := range p.Slots {
		if s.SlotID == slotID {
			return s, true
		}
	}
	return wire.Slot{}, false
}

// Validate verifies fixture-only mode, slot integrity, unique slot IDs,
// an exact execution_order permutation, and the recomputed canonical PlanSHA.
func (p Plan) Validate() error {
	if err := ValidateMode(p.Mode); err != nil {
		return err
	}
	if p.Kind != KindPlan {
		return fmt.Errorf("%w: plan kind %q != %q", ErrInvalidPlan, p.Kind, KindPlan)
	}
	if err := wire.ValidateSHA256(p.ProtocolSHA); err != nil {
		return fmt.Errorf("%w: protocol_sha: %v", ErrInvalidPlan, err)
	}
	if err := wire.ValidateSHA256(p.PlanSHA); err != nil {
		return fmt.Errorf("%w: plan_sha: %v", ErrInvalidPlan, err)
	}
	if len(p.Slots) == 0 {
		return fmt.Errorf("%w: slots must be non-empty", ErrInvalidPlan)
	}
	if len(p.ExecutionOrder) != len(p.Slots) {
		return fmt.Errorf("%w: execution_order length %d != slots length %d", ErrInvalidPlan, len(p.ExecutionOrder), len(p.Slots))
	}

	slotMap := make(map[string]wire.Slot, len(p.Slots))
	for _, s := range p.Slots {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("%w: slot %q: %v", ErrInvalidPlan, s.SlotID, err)
		}
		if s.ProtocolSHA != p.ProtocolSHA {
			return fmt.Errorf("%w: slot %q protocol_sha %s != plan.protocol_sha %s", ErrInvalidPlan, s.SlotID, s.ProtocolSHA, p.ProtocolSHA)
		}
		if _, dup := slotMap[s.SlotID]; dup {
			return fmt.Errorf("%w: duplicate slot_id %q in slots", ErrInvalidPlan, s.SlotID)
		}
		slotMap[s.SlotID] = s
	}

	seenExec := make(map[string]struct{}, len(p.ExecutionOrder))
	for _, slotID := range p.ExecutionOrder {
		if _, ok := slotMap[slotID]; !ok {
			return fmt.Errorf("%w: execution_order references unknown slot %q", ErrInvalidPlan, slotID)
		}
		if _, dup := seenExec[slotID]; dup {
			return fmt.Errorf("%w: duplicate slot_id %q in execution_order", ErrInvalidPlan, slotID)
		}
		seenExec[slotID] = struct{}{}
	}
	if len(seenExec) != len(slotMap) {
		return fmt.Errorf("%w: execution_order does not cover all %d slots", ErrInvalidPlan, len(slotMap))
	}

	expectedSHA, err := wire.CanonicalSHA256(planDigestProjection{
		Kind:           p.Kind,
		Mode:           p.Mode,
		ProtocolSHA:    p.ProtocolSHA,
		Seed:           p.Seed,
		Slots:          p.Slots,
		ExecutionOrder: p.ExecutionOrder,
	})
	if err != nil {
		return fmt.Errorf("%w: recompute plan_sha: %v", ErrInvalidPlan, err)
	}
	if p.PlanSHA != expectedSHA {
		return fmt.Errorf("%w: plan_sha mismatch: got %s want %s", ErrInvalidPlan, p.PlanSHA, expectedSHA)
	}
	return nil
}
