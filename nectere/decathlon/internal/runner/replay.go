package runner

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// ReplayConfig configures an offline FrozenReplay run over a Plan.
type ReplayConfig struct {
	Plan         Plan
	Packets      map[string]wire.Packet
	Limits       map[string]wire.Limit
	Runner       wire.Runner
	Admitter     wire.Admitter
	RouteFactsFn func(slot wire.Slot) wire.RouteFacts
	Budget       wire.BudgetAccountant
	Workers      int
	Effort       string
	NowNS        func() int64
}

// SlotResult pairs a frozen wire.Slot with its recorded wire.Attempt and raw execution.
type SlotResult struct {
	Slot      wire.Slot
	Attempt   wire.Attempt
	Execution wire.Execution
	Decision  *wire.AdmissionDecision
}

// CanonicalAttemptSummary is the timestamp-free, path-free canonical projection
// of a SlotResult used to compute worker-count-invariant SummarySHA digests.
type CanonicalAttemptSummary struct {
	SlotID             string   `json:"slot_id"`
	PairKey            string   `json:"pair_key"`
	ArmID              string   `json:"arm_id"`
	Stage              string   `json:"stage"`
	AttemptNo          int64    `json:"attempt_no"`
	Origin             string   `json:"origin"`
	RequestedRef       string   `json:"requested_ref"`
	ResolvedRef        string   `json:"resolved_ref"`
	ObservedModelChain []string `json:"observed_model_chain"`
	Termination        string   `json:"termination"`
	Mixed              bool     `json:"mixed"`
	SubmissionSHA      string   `json:"submission_sha"`
	ReceiptSHAs        []string `json:"receipt_shas"`
}

// ReplaySummary is the deterministic, canonical summary of a FrozenReplay run.
type ReplaySummary struct {
	PlanSHA    string                    `json:"plan_sha"`
	Mode       string                    `json:"mode"`
	Attempts   []CanonicalAttemptSummary `json:"attempts"`
	SummarySHA string                    `json:"summary_sha"`
}

type replaySummaryDigestProjection struct {
	PlanSHA  string                    `json:"plan_sha"`
	Mode     string                    `json:"mode"`
	Attempts []CanonicalAttemptSummary `json:"attempts"`
}

// ReplayResult holds all sorted SlotResults and the canonical ReplaySummary.
type ReplayResult struct {
	Results []SlotResult
	Summary ReplaySummary
}

// Replay executes a frozen fixture-only Plan using cfg.Runner.
//
// Invariants:
//   - Refuses any non-fixture mode before dispatching any slot.
//   - Checks context cancellation, admission policy, and budget reservation
//     before invoking cfg.Runner; blocked or cancelled slots make zero runner calls.
//   - Applies AnalyzeIdentityChain so away-and-back model switches are always
//     marked mixed even if the final label matches.
//   - Results are sorted stably by (SlotID, AttemptNo), so Workers=1 and
//     Workers=4 produce identical canonical SummarySHA digests.
func Replay(ctx context.Context, cfg ReplayConfig) (ReplayResult, error) {
	if err := ValidateMode(cfg.Plan.Mode); err != nil {
		return ReplayResult{}, err
	}
	if cfg.Runner == nil {
		return ReplayResult{}, fmt.Errorf("%w: nil runner", ErrInvalidPlan)
	}
	if err := cfg.Plan.Validate(); err != nil {
		return ReplayResult{}, err
	}

	workers := cfg.Workers
	if workers < 1 {
		workers = 1
	}
	effort := cfg.Effort
	if effort == "" {
		effort = "standard"
	}
	nowNS := cfg.NowNS
	if nowNS == nil {
		nowNS = func() int64 { return 1_000_000 }
	}

	slotMap := make(map[string]wire.Slot, len(cfg.Plan.Slots))
	for _, s := range cfg.Plan.Slots {
		slotMap[s.SlotID] = s
	}

	// Pre-validate every scheduled slot's packet canonical SHA and limit identity before dispatch.
	verifiedPkts := make(map[string]string)
	verifiedLimits := make(map[string]string)
	orderedSlots := make([]wire.Slot, 0, len(cfg.Plan.ExecutionOrder))
	for _, slotID := range cfg.Plan.ExecutionOrder {
		s, ok := slotMap[slotID]
		if !ok {
			return ReplayResult{}, fmt.Errorf("%w: execution_order references unknown slot %q", ErrInvalidPlan, slotID)
		}
		pkt, ok := cfg.Packets[s.PacketSHA]
		if !ok {
			return ReplayResult{}, fmt.Errorf("%w: missing packet %s for slot %s", ErrInvalidPlan, s.PacketSHA, s.SlotID)
		}
		if _, checked := verifiedPkts[s.PacketSHA]; !checked {
			if err := pkt.Validate(); err != nil {
				return ReplayResult{}, fmt.Errorf("%w: invalid packet %s for slot %s: %v", ErrInvalidPlan, s.PacketSHA, s.SlotID, err)
			}
			gotPktSHA, err := wire.CanonicalSHA256(pkt)
			if err != nil {
				return ReplayResult{}, fmt.Errorf("%w: canonicalize packet %s for slot %s: %v", ErrInvalidPlan, s.PacketSHA, s.SlotID, err)
			}
			if gotPktSHA != s.PacketSHA {
				return ReplayResult{}, fmt.Errorf("%w: packet sha mismatch for slot %s: got %s want %s", ErrInvalidPlan, s.SlotID, gotPktSHA, s.PacketSHA)
			}
			verifiedPkts[s.PacketSHA] = gotPktSHA
		}

		lim, ok := cfg.Limits[s.LimitID]
		if !ok {
			return ReplayResult{}, fmt.Errorf("%w: missing limit %q for slot %s", ErrInvalidPlan, s.LimitID, s.SlotID)
		}
		limSHA, checked := verifiedLimits[s.LimitID]
		if !checked {
			if err := lim.Validate(); err != nil {
				return ReplayResult{}, fmt.Errorf("%w: invalid limit %q for slot %s: %v", ErrInvalidPlan, s.LimitID, s.SlotID, err)
			}
			if lim.ID != s.LimitID {
				return ReplayResult{}, fmt.Errorf("%w: limit id %q != slot limit_id %q", ErrInvalidPlan, lim.ID, s.LimitID)
			}
			var err error
			limSHA, err = wire.CanonicalSHA256(lim)
			if err != nil {
				return ReplayResult{}, fmt.Errorf("%w: canonicalize limit %q: %v", ErrInvalidPlan, s.LimitID, err)
			}
			verifiedLimits[s.LimitID] = limSHA
		}

		if pkt.Limit.ID != s.LimitID {
			return ReplayResult{}, fmt.Errorf("%w: packet limit_id %q != slot limit_id %q for slot %s", ErrInvalidPlan, pkt.Limit.ID, s.LimitID, s.SlotID)
		}
		pktLimSHA, err := wire.CanonicalSHA256(pkt.Limit)
		if err != nil {
			return ReplayResult{}, fmt.Errorf("%w: canonicalize packet limit %q: %v", ErrInvalidPlan, pkt.Limit.ID, err)
		}
		if pktLimSHA != limSHA {
			return ReplayResult{}, fmt.Errorf("%w: packet limit sha %s != limit %q sha %s for slot %s", ErrInvalidPlan, pktLimSHA, s.LimitID, limSHA, s.SlotID)
		}

		orderedSlots = append(orderedSlots, s)
	}

	results := make([]SlotResult, len(orderedSlots))
	if workers == 1 {
		for i, slot := range orderedSlots {
			res, err := executeOneSlot(ctx, cfg, slot, effort, nowNS)
			if err != nil {
				return ReplayResult{}, err
			}
			results[i] = res
		}
	} else {
		type job struct {
			idx  int
			slot wire.Slot
		}
		jobs := make(chan job, len(orderedSlots))
		for i, slot := range orderedSlots {
			jobs <- job{idx: i, slot: slot}
		}
		close(jobs)

		var (
			wg       sync.WaitGroup
			errMu    sync.Mutex
			firstErr error
		)
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := range jobs {
					res, err := executeOneSlot(ctx, cfg, j.slot, effort, nowNS)
					if err != nil {
						errMu.Lock()
						if firstErr == nil {
							firstErr = err
						}
						errMu.Unlock()
						return
					}
					results[j.idx] = res
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return ReplayResult{}, firstErr
		}
	}

	// Stable canonical sort by (SlotID, AttemptNo).
	slices.SortFunc(results, func(a, b SlotResult) int {
		if a.Attempt.SlotID < b.Attempt.SlotID {
			return -1
		}
		if a.Attempt.SlotID > b.Attempt.SlotID {
			return 1
		}
		if a.Attempt.AttemptNo < b.Attempt.AttemptNo {
			return -1
		}
		if a.Attempt.AttemptNo > b.Attempt.AttemptNo {
			return 1
		}
		return 0
	})

	canonAttempts := make([]CanonicalAttemptSummary, len(results))
	for i, r := range results {
		canonAttempts[i] = CanonicalAttemptSummary{
			SlotID:             r.Attempt.SlotID,
			PairKey:            r.Slot.PairKey,
			ArmID:              r.Slot.ArmID,
			Stage:              r.Slot.Stage,
			AttemptNo:          r.Attempt.AttemptNo,
			Origin:             r.Attempt.Origin,
			RequestedRef:       r.Attempt.RequestedRef,
			ResolvedRef:        r.Attempt.ResolvedRef,
			ObservedModelChain: nonNilStrings(r.Attempt.ObservedModelChain),
			Termination:        r.Attempt.Termination,
			Mixed:              r.Attempt.Mixed,
			SubmissionSHA:      r.Attempt.SubmissionSHA,
			ReceiptSHAs:        nonNilStrings(r.Attempt.ReceiptSHAs),
		}
	}

	summarySHA, err := wire.CanonicalSHA256(replaySummaryDigestProjection{
		PlanSHA:  cfg.Plan.PlanSHA,
		Mode:     cfg.Plan.Mode,
		Attempts: canonAttempts,
	})
	if err != nil {
		return ReplayResult{}, fmt.Errorf("runner: compute summary sha: %w", err)
	}

	return ReplayResult{
		Results: results,
		Summary: ReplaySummary{
			PlanSHA:    cfg.Plan.PlanSHA,
			Mode:       cfg.Plan.Mode,
			Attempts:   canonAttempts,
			SummarySHA: summarySHA,
		},
	}, nil
}

func executeOneSlot(
	ctx context.Context,
	cfg ReplayConfig,
	slot wire.Slot,
	effort string,
	nowNS func() int64,
) (SlotResult, error) {
	pkt := cfg.Packets[slot.PacketSHA]
	lim := cfg.Limits[slot.LimitID]
	startNS := nowNS()

	// 1. Cooperative cancellation check before dispatch (zero runner calls).
	if ctx.Err() != nil {
		endNS := nowNS()
		if endNS < startNS {
			endNS = startNS
		}
		att := buildAttempt(slot, effort, slot.ArmID, "", nil, wire.TermCancelled, false, "", nil, zeroCost(), startNS, endNS)
		if err := att.Validate(); err != nil {
			return SlotResult{}, fmt.Errorf("runner: validate cancelled attempt: %w", err)
		}
		return SlotResult{Slot: slot, Attempt: att}, nil
	}

	// 2. Admission policy check before dispatch (zero runner calls on deny/hold).
	var decision *wire.AdmissionDecision
	if cfg.Admitter != nil {
		var rf wire.RouteFacts
		if cfg.RouteFactsFn != nil {
			rf = cfg.RouteFactsFn(slot)
		}
		dec, err := cfg.Admitter.Admit(rf)
		if err != nil || dec.Verdict != wire.VerdictAllow {
			endNS := nowNS()
			if endNS < startNS {
				endNS = startNS
			}
			decCopy := dec
			decision = &decCopy
			att := buildAttempt(slot, effort, slot.ArmID, "", nil, wire.TermPolicyBlock, false, "", nil, zeroCost(), startNS, endNS)
			if vErr := att.Validate(); vErr != nil {
				return SlotResult{}, fmt.Errorf("runner: validate policy_block attempt: %w", vErr)
			}
			return SlotResult{Slot: slot, Attempt: att, Decision: decision}, nil
		}
		decCopy := dec
		decision = &decCopy
	}

	// 3. Budget reservation before dispatch (zero runner calls on budget block).
	var reservation wire.Reservation
	var reserved bool
	if cfg.Budget != nil {
		res, err := cfg.Budget.Reserve(slot.SlotID, lim)
		if err != nil {
			endNS := nowNS()
			if endNS < startNS {
				endNS = startNS
			}
			att := buildAttempt(slot, effort, slot.ArmID, "", nil, wire.TermBudgetBlock, false, "", nil, zeroCost(), startNS, endNS)
			if vErr := att.Validate(); vErr != nil {
				return SlotResult{}, fmt.Errorf("runner: validate budget_block attempt: %w", vErr)
			}
			return SlotResult{Slot: slot, Attempt: att, Decision: decision}, nil
		}
		reservation = res
		reserved = true
	}

	// 4. Execute offline fixture playback.
	exec, runErr := cfg.Runner.Run(ctx, pkt, lim)

	// 5. Normalize termination and identity chain before settling budget.
	term := exec.Termination
	if term == "" {
		if runErr != nil {
			if ctx.Err() != nil {
				term = wire.TermCancelled
			} else {
				term = wire.TermProviderFailure
			}
		} else {
			term = wire.TermCompleted
		}
	}
	mixed := exec.Mixed
	if term == wire.TermCompleted {
		idAssess := AnalyzeIdentityChain(exec.RequestedRef, exec.ResolvedRef, exec.ObservedModelChain)
		if idAssess.IdentityUnknown {
			term = wire.TermIdentityUnknown
		} else if idAssess.Mixed {
			term = wire.TermMixed
			mixed = true
		}
	} else if IsMixedChain(exec.ObservedModelChain) {
		mixed = true
	}

	// 6. Commit or release budget reservation exactly once.
	if reserved {
		var settleErr error
		if term == wire.TermCancelled || term == wire.TermPolicyBlock || term == wire.TermBudgetBlock {
			settleErr = cfg.Budget.Release(reservation.ID)
		} else {
			settleErr = cfg.Budget.Commit(reservation.ID, normalizeCost(exec.Cost))
		}
		if settleErr != nil {
			return SlotResult{}, fmt.Errorf("runner: settle budget for slot %s: %w", slot.SlotID, settleErr)
		}
	}

	requestedRef := exec.RequestedRef
	if requestedRef == "" {
		requestedRef = slot.ArmID
	}

	var subSHA string
	if len(exec.RawSubmission) > 0 {
		subSHA = wire.DigestBytes(exec.RawSubmission)
	}

	receiptSHAs := make([]string, 0, len(exec.Proofs))
	for _, p := range exec.Proofs {
		sha, err := wire.CanonicalSHA256(p)
		if err != nil {
			return SlotResult{}, fmt.Errorf("runner: canonicalize proof: %w", err)
		}
		receiptSHAs = append(receiptSHAs, sha)
	}

	endNS := exec.EndNS
	if endNS < startNS {
		endNS = nowNS()
		if endNS < startNS {
			endNS = startNS
		}
	}
	attStart := exec.StartNS
	if attStart <= 0 {
		attStart = startNS
	}
	if endNS < attStart {
		endNS = attStart
	}

	att := buildAttempt(
		slot,
		effort,
		requestedRef,
		exec.ResolvedRef,
		exec.ObservedModelChain,
		term,
		mixed,
		subSHA,
		receiptSHAs,
		normalizeCost(exec.Cost),
		attStart,
		endNS,
	)
	if err := att.Validate(); err != nil {
		return SlotResult{}, fmt.Errorf("runner: validate attempt for slot %s: %w", slot.SlotID, err)
	}

	return SlotResult{
		Slot:      slot,
		Attempt:   att,
		Execution: exec,
		Decision:  decision,
	}, nil
}

func buildAttempt(
	slot wire.Slot,
	effort string,
	requestedRef string,
	resolvedRef string,
	chain []string,
	termination string,
	mixed bool,
	submissionSHA string,
	receiptSHAs []string,
	cost wire.CostRecord,
	startNS int64,
	endNS int64,
) wire.Attempt {
	return wire.Attempt{
		Kind:               wire.KindAttempt,
		SlotID:             slot.SlotID,
		AttemptNo:          1,
		Origin:             wire.OriginFixture,
		RequestedRef:       requestedRef,
		ResolvedRef:        resolvedRef,
		Effort:             effort,
		ObservedModelChain: nonNilStrings(chain),
		IdentityEvidence:   "fixture_playback",
		ClaimID:            "claim_" + slot.SlotID[:12],
		Generation:         1,
		StartNS:            startNS,
		EndNS:              endNS,
		Termination:        termination,
		SubmissionSHA:      submissionSHA,
		ReceiptSHAs:        nonNilStrings(receiptSHAs),
		Cost:               cost,
		Mixed:              mixed,
		Source:             wire.SourceEval,
	}
}
