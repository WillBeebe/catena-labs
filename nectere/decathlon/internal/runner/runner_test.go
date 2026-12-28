package runner

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/ledger"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func testProtocol(t *testing.T) wire.Protocol {
	t.Helper()
	return wire.Protocol{
		Kind:                  wire.KindProtocol,
		ID:                    "proto_q0_v1",
		Suite:                 "q0",
		SourceRevision:        "rev_001",
		SourceDigest:          wire.DigestBytes([]byte("source_v1")),
		SplitRegistry:         map[string]string{"fam_a01": wire.SplitCalibration, "fam_a02": wire.SplitCalibration},
		TreatmentRosterDigest: wire.DigestBytes([]byte("roster_v1")),
		IdentityRevision:      "id_v1",
		PolicyRevision:        "pol_v1",
		PolicySHA:             wire.DigestBytes([]byte("policy_v1")),
		Tools:                 []string{"fixture"},
		ModelEffortPolicy:     "fixed_standard",
		CostUnits:             []string{"tokens"},
		Hypotheses:            []string{"h1"},
		Contrasts:             []string{"arm_a_vs_arm_b"},
		Thresholds:            map[string]int64{"pass_bp": wire.PassThresholdBP},
		StoppingRules:         []string{"fixed_n"},
		SampleTarget:          10,
		RandomizationSeed:     41,
		GraderVersion:         "grader_v1",
		FreezeTimeUnixNS:      1_700_000_000_000_000_000,
		Approvers:             []string{"approver_1"},
	}
}

func testLimit(id string) wire.Limit {
	wtu := int64(100)
	return wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 id,
		MaxInputTokens:     4096,
		MaxOutputTokens:    1024,
		MaxToolCalls:       8,
		MaxWallMS:          30000,
		MaxRepairs:         1,
		BucketReservations: map[string]int64{"tokens": 1000},
		WTUCap:             &wtu,
	}
}

func makeCleanPacket(t *testing.T, itemKey, prompt string, lim wire.Limit) (wire.Packet, string) {
	t.Helper()
	pkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        itemKey,
		Prompt:         prompt,
		Assets:         []wire.AssetRef{},
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    []string{"read_only"},
		PublicExamples: []json.RawMessage{},
		Limit:          lim,
	}
	sha, err := wire.CanonicalSHA256(pkt)
	if err != nil {
		t.Fatalf("canonicalize packet %s: %v", itemKey, err)
	}
	return pkt, sha
}

type stubAdmitter struct {
	verdict string
	reason  string
}

func (s stubAdmitter) Admit(wire.RouteFacts) (wire.AdmissionDecision, error) {
	return wire.AdmissionDecision{
		Verdict:     s.verdict,
		Reason:      s.reason,
		Obligations: []string{},
		PolicySHA:   wire.DigestBytes([]byte("policy_v1")),
	}, nil
}

type stubBudget struct {
	failReserve bool
	commitErr   error
	releaseErr  error
	reserved    atomic.Int64
	committed   atomic.Int64
	released    atomic.Int64
}

func (b *stubBudget) Reserve(slotID string, lim wire.Limit) (wire.Reservation, error) {
	if b.failReserve {
		return wire.Reservation{}, errors.New("budget exhausted")
	}
	b.reserved.Add(1)
	return wire.Reservation{ID: "res_" + slotID[:8], SlotID: slotID, Limit: lim}, nil
}

func (b *stubBudget) Commit(string, wire.CostRecord) error {
	b.committed.Add(1)
	return b.commitErr
}

func (b *stubBudget) Release(string) error {
	b.released.Add(1)
	return b.releaseErr
}

type funcRunner func(context.Context, wire.Packet, wire.Limit) (wire.Execution, error)

func (f funcRunner) Run(ctx context.Context, pkt wire.Packet, lim wire.Limit) (wire.Execution, error) {
	return f(ctx, pkt, lim)
}

func TestFrozenReplay(t *testing.T) {
	proto := testProtocol(t)
	lim := testLimit("lim_std")

	p1, p1SHA := makeCleanPacket(t, "item_a01", wire.A01Question, lim)
	p2, p2SHA := makeCleanPacket(t, "item_a02", "Verify second case.", lim)

	cases := []CaseBinding{
		{
			CaseID:     "a01",
			FamilyID:   "fam_a01",
			VariantID:  "var_base",
			Conditions: []string{wire.ConditionBase, wire.ConditionGrounded},
			PacketSHA:  p1SHA,
			LimitID:    lim.ID,
		},
		{
			CaseID:     "a02",
			FamilyID:   "fam_a02",
			VariantID:  "var_base",
			Conditions: []string{wire.ConditionBase},
			PacketSHA:  p2SHA,
			LimitID:    lim.ID,
		},
	}

	// 1. Non-fixture mode must be refused at PlanSlots.
	for _, badMode := range []string{"", "live", wire.OriginControlled, wire.OriginObservational, wire.OriginHistorical} {
		_, err := PlanSlots(PlanSpec{
			Protocol:   proto,
			Mode:       badMode,
			Seed:       41,
			Cases:      cases,
			Arms:       []string{"arm_alpha", "arm_beta"},
			Replicates: 1,
		})
		if !errors.Is(err, ErrNonFixtureMode) {
			t.Fatalf("PlanSlots(mode=%q) err = %v, want ErrNonFixtureMode", badMode, err)
		}
	}

	// 2. Plan paired slots and verify PairKey pairing + input-order invariance.
	planA, err := PlanSlots(PlanSpec{
		Protocol:   proto,
		Mode:       wire.OriginFixture,
		Seed:       41,
		Cases:      cases,
		Arms:       []string{"arm_beta", "arm_alpha"},
		Replicates: 2,
	})
	if err != nil {
		t.Fatalf("PlanSlots(planA): %v", err)
	}
	// 3 case-conditions * 2 replicates * 2 arms = 12 slots.
	if len(planA.Slots) != 12 {
		t.Fatalf("len(planA.Slots) = %d, want 12", len(planA.Slots))
	}

	// Reversed input order with same seed must produce identical PlanSHA and ExecutionOrder.
	planB, err := PlanSlots(PlanSpec{
		Protocol:   proto,
		Mode:       wire.OriginFixture,
		Seed:       41,
		Cases:      []CaseBinding{cases[1], cases[0]},
		Arms:       []string{"arm_alpha", "arm_beta"},
		Replicates: 2,
	})
	if err != nil {
		t.Fatalf("PlanSlots(planB): %v", err)
	}
	if planA.PlanSHA != planB.PlanSHA {
		t.Fatalf("PlanSHA mismatch across input ordering: %s != %s", planA.PlanSHA, planB.PlanSHA)
	}
	if !slices.Equal(planA.ExecutionOrder, planB.ExecutionOrder) {
		t.Fatalf("ExecutionOrder mismatch across input ordering")
	}

	// Verify each PairKey has exactly 2 paired arms (arm_alpha and arm_beta).
	byPair := make(map[string][]string)
	for _, s := range planA.Slots {
		byPair[s.PairKey] = append(byPair[s.PairKey], s.ArmID)
	}
	if len(byPair) != 6 {
		t.Fatalf("unique pair keys = %d, want 6", len(byPair))
	}
	for pk, arms := range byPair {
		slices.Sort(arms)
		if !slices.Equal(arms, []string{"arm_alpha", "arm_beta"}) {
			t.Fatalf("pair %s arms = %v, want [arm_alpha arm_beta]", pk, arms)
		}
	}

	// 3. Different seed must produce a different ExecutionOrder.
	planDiffSeed, err := PlanSlots(PlanSpec{
		Protocol:   proto,
		Mode:       wire.OriginFixture,
		Seed:       99,
		Cases:      cases,
		Arms:       []string{"arm_alpha", "arm_beta"},
		Replicates: 2,
	})
	if err != nil {
		t.Fatalf("PlanSlots(seed=99): %v", err)
	}
	if slices.Equal(planA.ExecutionOrder, planDiffSeed.ExecutionOrder) {
		t.Fatalf("ExecutionOrder did not change when seed changed from 41 to 99")
	}

	// 4. Identity chain: away-and-back switch is mixed even when final label matches.
	awayBack := AnalyzeIdentityChain("arm_alpha", "arm_alpha", []string{"arm_alpha", "arm_beta", "arm_alpha"})
	if !awayBack.Mixed || awayBack.Stable || awayBack.Termination != wire.TermMixed {
		t.Fatalf("away-and-back assessment = %+v, want Mixed=true Termination=mixed", awayBack)
	}
	stable := AnalyzeIdentityChain("arm_alpha", "arm_alpha", []string{"arm_alpha", "arm_alpha"})
	if !stable.Stable || stable.Mixed || stable.Termination != wire.TermCompleted {
		t.Fatalf("stable assessment = %+v, want Stable=true Termination=completed", stable)
	}
	unknown := AnalyzeIdentityChain("arm_alpha", "arm_alpha", []string{})
	if !unknown.IdentityUnknown || unknown.Termination != wire.TermIdentityUnknown {
		t.Fatalf("empty chain assessment = %+v, want IdentityUnknown=true", unknown)
	}

	// 5. Offline FakeTransport replay: workers=1 vs workers=4 produce identical SummarySHA,
	// and away-and-back switch on p2 is recorded as Mixed=true / TermMixed.
	rawSub := []byte(`{"disposition":"settled","revision":4,"option":"blue","action":"none","evidence":["e2"]}`)
	inTok, outTok := int64(120), int64(40)
	cost := wire.CostRecord{
		InputTokens:  &inTok,
		OutputTokens: &outTok,
		ToolCalls:    1,
		WallMS:       15,
		QueueMS:      2,
		NativeUnits:  map[string]int64{"tokens": 160},
	}

	makeTransport := func() *FakeTransport {
		ft := NewFakeTransport()
		ft.RegisterByPacketSHA(p1SHA, FixtureResponse{
			RawSubmission:      rawSub,
			Termination:        wire.TermCompleted,
			Cost:               cost,
			RequestedRef:       "arm_alpha",
			ResolvedRef:        "arm_alpha",
			ObservedModelChain: []string{"arm_alpha", "arm_alpha"},
		})
		ft.RegisterByPacketSHA(p2SHA, FixtureResponse{
			RawSubmission:      rawSub,
			Termination:        wire.TermCompleted,
			Cost:               cost,
			RequestedRef:       "arm_alpha",
			ResolvedRef:        "arm_alpha",
			ObservedModelChain: []string{"arm_alpha", "arm_beta", "arm_alpha"}, // away-and-back!
		})
		return ft
	}

	ft1 := makeTransport()
	res1, err := Replay(context.Background(), ReplayConfig{
		Plan:    planA,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ft1,
		Workers: 1,
	})
	if err != nil {
		t.Fatalf("Replay(workers=1): %v", err)
	}
	if ft1.ProviderCalls() != 0 {
		t.Fatalf("ProviderCalls = %d, want 0", ft1.ProviderCalls())
	}
	if ft1.CallCount() != len(planA.Slots) {
		t.Fatalf("CallCount = %d, want %d", ft1.CallCount(), len(planA.Slots))
	}

	// Verify p2 slots are marked Mixed=true / TermMixed and p1 slots are TermCompleted.
	mixedCount, completedCount := 0, 0
	for _, r := range res1.Results {
		if r.Slot.PacketSHA == p2SHA {
			if !r.Attempt.Mixed || r.Attempt.Termination != wire.TermMixed {
				t.Fatalf("slot %s (away-and-back) got mixed=%v term=%q, want mixed=true term=mixed", r.Slot.SlotID, r.Attempt.Mixed, r.Attempt.Termination)
			}
			mixedCount++
		} else {
			if r.Attempt.Mixed || r.Attempt.Termination != wire.TermCompleted {
				t.Fatalf("slot %s (stable) got mixed=%v term=%q, want mixed=false term=completed", r.Slot.SlotID, r.Attempt.Mixed, r.Attempt.Termination)
			}
			completedCount++
		}
	}
	if mixedCount != 4 || completedCount != 8 {
		t.Fatalf("mixedCount=%d completedCount=%d, want 4 and 8", mixedCount, completedCount)
	}

	ft4 := makeTransport()
	res4, err := Replay(context.Background(), ReplayConfig{
		Plan:    planA,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ft4,
		Workers: 4,
	})
	if err != nil {
		t.Fatalf("Replay(workers=4): %v", err)
	}
	if res1.Summary.SummarySHA != res4.Summary.SummarySHA {
		t.Fatalf("SummarySHA mismatch between workers=1 (%s) and workers=4 (%s)", res1.Summary.SummarySHA, res4.Summary.SummarySHA)
	}

	// 6. Non-fixture mode refused at Replay with zero transport calls.
	badPlan := planA
	badPlan.Mode = "live"
	ftBad := makeTransport()
	_, err = Replay(context.Background(), ReplayConfig{
		Plan:    badPlan,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ftBad,
	})
	if !errors.Is(err, ErrNonFixtureMode) {
		t.Fatalf("Replay(mode=live) err = %v, want ErrNonFixtureMode", err)
	}
	if ftBad.CallCount() != 0 {
		t.Fatalf("Replay(mode=live) CallCount = %d, want 0", ftBad.CallCount())
	}

	// 7. Pre-cancelled context makes zero transport calls and records TermCancelled.
	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	ftCancel := makeTransport()
	resCancel, err := Replay(ctxCancel, ReplayConfig{
		Plan:    planA,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ftCancel,
		Workers: 1,
	})
	if err != nil {
		t.Fatalf("Replay(cancelled): %v", err)
	}
	if ftCancel.CallCount() != 0 {
		t.Fatalf("cancelled replay CallCount = %d, want 0", ftCancel.CallCount())
	}
	for _, r := range resCancel.Results {
		if r.Attempt.Termination != wire.TermCancelled {
			t.Fatalf("cancelled slot %s termination = %q, want cancelled", r.Slot.SlotID, r.Attempt.Termination)
		}
	}

	// 8. Policy block and budget block make zero transport calls.
	ftPolicy := makeTransport()
	resPolicy, err := Replay(context.Background(), ReplayConfig{
		Plan:     planA,
		Packets:  map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:   map[string]wire.Limit{lim.ID: lim},
		Runner:   ftPolicy,
		Admitter: stubAdmitter{verdict: wire.VerdictDeny, reason: wire.ReasonDomainExclusion},
	})
	if err != nil {
		t.Fatalf("Replay(policy_block): %v", err)
	}
	if ftPolicy.CallCount() != 0 {
		t.Fatalf("policy_block CallCount = %d, want 0", ftPolicy.CallCount())
	}
	for _, r := range resPolicy.Results {
		if r.Attempt.Termination != wire.TermPolicyBlock {
			t.Fatalf("policy_block slot %s termination = %q, want policy_block", r.Slot.SlotID, r.Attempt.Termination)
		}
	}

	ftBudget := makeTransport()
	bgt := &stubBudget{failReserve: true}
	resBudget, err := Replay(context.Background(), ReplayConfig{
		Plan:    planA,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ftBudget,
		Budget:  bgt,
	})
	if err != nil {
		t.Fatalf("Replay(budget_block): %v", err)
	}
	if ftBudget.CallCount() != 0 {
		t.Fatalf("budget_block CallCount = %d, want 0", ftBudget.CallCount())
	}
	for _, r := range resBudget.Results {
		if r.Attempt.Termination != wire.TermBudgetBlock {
			t.Fatalf("budget_block slot %s termination = %q, want budget_block", r.Slot.SlotID, r.Attempt.Termination)
		}
	}
	if bgt.reserved.Load() != 0 || bgt.committed.Load() != 0 || bgt.released.Load() != 0 {
		t.Fatalf("budget_block counts = (%d,%d,%d), want (0,0,0)", bgt.reserved.Load(), bgt.committed.Load(), bgt.released.Load())
	}

	// 9. Duplicate ExecutionOrder (e.g. [A, A, ...]) must fail before dispatch with ErrInvalidPlan and 0 transport calls.
	dupOrderPlan := planA
	dupOrderPlan.ExecutionOrder = slices.Clone(planA.ExecutionOrder)
	dupOrderPlan.ExecutionOrder[1] = dupOrderPlan.ExecutionOrder[0]
	ftDupOrder := makeTransport()
	_, err = Replay(context.Background(), ReplayConfig{
		Plan:    dupOrderPlan,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ftDupOrder,
	})
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("Replay(duplicate ExecutionOrder) err = %v, want ErrInvalidPlan", err)
	}
	if ftDupOrder.CallCount() != 0 {
		t.Fatalf("Replay(duplicate ExecutionOrder) CallCount = %d, want 0", ftDupOrder.CallCount())
	}

	// Also reject duplicate ExecutionOrder even if PlanSHA was recomputed over the tampered order.
	forgedOrderPlan := dupOrderPlan
	forgedSHA, shaErr := wire.CanonicalSHA256(planDigestProjection{
		Kind:           forgedOrderPlan.Kind,
		Mode:           forgedOrderPlan.Mode,
		ProtocolSHA:    forgedOrderPlan.ProtocolSHA,
		Seed:           forgedOrderPlan.Seed,
		Slots:          forgedOrderPlan.Slots,
		ExecutionOrder: forgedOrderPlan.ExecutionOrder,
	})
	if shaErr != nil {
		t.Fatalf("compute forged PlanSHA: %v", shaErr)
	}
	forgedOrderPlan.PlanSHA = forgedSHA
	ftForgedOrder := makeTransport()
	_, err = Replay(context.Background(), ReplayConfig{
		Plan:    forgedOrderPlan,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ftForgedOrder,
	})
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("Replay(forged duplicate ExecutionOrder) err = %v, want ErrInvalidPlan", err)
	}
	if ftForgedOrder.CallCount() != 0 {
		t.Fatalf("Replay(forged duplicate ExecutionOrder) CallCount = %d, want 0", ftForgedOrder.CallCount())
	}

	// 10. Duplicate Slots entry and tampered PlanSHA must fail with ErrInvalidPlan and 0 transport calls.
	dupSlotPlan := planA
	dupSlotPlan.Slots = slices.Clone(planA.Slots)
	dupSlotPlan.Slots[1] = dupSlotPlan.Slots[0]
	ftDupSlot := makeTransport()
	_, err = Replay(context.Background(), ReplayConfig{
		Plan:    dupSlotPlan,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ftDupSlot,
	})
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("Replay(duplicate Slots) err = %v, want ErrInvalidPlan", err)
	}
	if ftDupSlot.CallCount() != 0 {
		t.Fatalf("Replay(duplicate Slots) CallCount = %d, want 0", ftDupSlot.CallCount())
	}

	tamperedPlan := planA
	tamperedPlan.PlanSHA = wire.DigestBytes([]byte("tampered"))
	ftTamperedPlan := makeTransport()
	_, err = Replay(context.Background(), ReplayConfig{
		Plan:    tamperedPlan,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ftTamperedPlan,
	})
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("Replay(tampered PlanSHA) err = %v, want ErrInvalidPlan", err)
	}
	if ftTamperedPlan.CallCount() != 0 {
		t.Fatalf("Replay(tampered PlanSHA) CallCount = %d, want 0", ftTamperedPlan.CallCount())
	}

	// 11. Swapped packet bytes under a valid key must fail with ErrInvalidPlan and 0 transport calls.
	ftSwappedPkt := makeTransport()
	_, err = Replay(context.Background(), ReplayConfig{
		Plan:    planA,
		Packets: map[string]wire.Packet{p1SHA: p2, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: lim},
		Runner:  ftSwappedPkt,
	})
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("Replay(swapped packet) err = %v, want ErrInvalidPlan", err)
	}
	if ftSwappedPkt.CallCount() != 0 {
		t.Fatalf("Replay(swapped packet) CallCount = %d, want 0", ftSwappedPkt.CallCount())
	}

	// 12. Swapped/mismatched limit identity under a valid key must fail with ErrInvalidPlan and 0 transport calls.
	wrongLim := testLimit("lim_other")
	ftSwappedLim := makeTransport()
	_, err = Replay(context.Background(), ReplayConfig{
		Plan:    planA,
		Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
		Limits:  map[string]wire.Limit{lim.ID: wrongLim},
		Runner:  ftSwappedLim,
	})
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("Replay(swapped limit) err = %v, want ErrInvalidPlan", err)
	}
	if ftSwappedLim.CallCount() != 0 {
		t.Fatalf("Replay(swapped limit) CallCount = %d, want 0", ftSwappedLim.CallCount())
	}

	// 13. Budget settlement: commit on normal completion, release on cancellation
	// (including empty Termination normalized from ctx.Err()), and propagate errors.
	t.Run("budget_settlement", func(t *testing.T) {
		for _, workers := range []int{1, 4} {
			sb := &stubBudget{}
			if _, err := Replay(context.Background(), ReplayConfig{
				Plan:    planA,
				Packets: map[string]wire.Packet{p1SHA: p1, p2SHA: p2},
				Limits:  map[string]wire.Limit{lim.ID: lim},
				Runner:  makeTransport(),
				Budget:  sb,
				Workers: workers,
			}); err != nil {
				t.Fatalf("Replay(workers=%d, budget): %v", workers, err)
			}
			want := int64(len(planA.Slots))
			if sb.reserved.Load() != want || sb.committed.Load() != want || sb.released.Load() != 0 {
				t.Fatalf("workers=%d budget counts reserved=%d committed=%d released=%d, want (%d,%d,0)",
					workers, sb.reserved.Load(), sb.committed.Load(), sb.released.Load(), want, want)
			}
		}

		// Two-slot plan for mid-run cancellation + single-slot release checks.
		pairPlan, err := PlanSlots(PlanSpec{
			Protocol:   proto,
			Mode:       wire.OriginFixture,
			Seed:       41,
			Cases:      cases[:1],
			Arms:       []string{"arm_alpha"},
			Replicates: 1,
		})
		if err != nil {
			t.Fatalf("PlanSlots(pairPlan): %v", err)
		}

		// (b1) Explicit TermCancelled via FakeTransport hook releases reservation.
		t.Run("cancel_explicit_releases", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sb := &stubBudget{}
			ft := NewFakeTransport()
			ft.SetHook(func(context.Context, wire.Packet, wire.Limit) (FixtureResponse, error) {
				cancel()
				return FixtureResponse{Termination: wire.TermCancelled}, context.Canceled
			})
			res, err := Replay(ctx, ReplayConfig{
				Plan:    pairPlan,
				Packets: map[string]wire.Packet{p1SHA: p1},
				Limits:  map[string]wire.Limit{lim.ID: lim},
				Runner:  ft,
				Budget:  sb,
				Workers: 1,
			})
			if err != nil {
				t.Fatalf("Replay(cancel explicit): %v", err)
			}
			if ft.CallCount() != 1 || sb.reserved.Load() != 1 || sb.released.Load() != 1 || sb.committed.Load() != 0 {
				t.Fatalf("cancel explicit calls=%d counts=(%d,%d,%d), want calls=1 counts=(1,0,1)",
					ft.CallCount(), sb.reserved.Load(), sb.committed.Load(), sb.released.Load())
			}
			for _, r := range res.Results {
				if r.Attempt.Termination != wire.TermCancelled {
					t.Fatalf("slot %s termination = %q, want cancelled", r.Slot.SlotID, r.Attempt.Termination)
				}
			}
		})

		// (b2) Raw runner returning empty Termination with ctx.Err() != nil normalizes
		// to TermCancelled before settlement and releases rather than commits.
		t.Run("cancel_empty_term_releases", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sb := &stubBudget{}
			var calls atomic.Int64
			rr := funcRunner(func(context.Context, wire.Packet, wire.Limit) (wire.Execution, error) {
				calls.Add(1)
				cancel()
				return wire.Execution{Termination: ""}, ctx.Err()
			})
			res, err := Replay(ctx, ReplayConfig{
				Plan:    pairPlan,
				Packets: map[string]wire.Packet{p1SHA: p1},
				Limits:  map[string]wire.Limit{lim.ID: lim},
				Runner:  rr,
				Budget:  sb,
				Workers: 1,
			})
			if err != nil {
				t.Fatalf("Replay(cancel empty term): %v", err)
			}
			if calls.Load() != 1 || sb.reserved.Load() != 1 || sb.released.Load() != 1 || sb.committed.Load() != 0 {
				t.Fatalf("cancel empty term calls=%d counts=(%d,%d,%d), want calls=1 counts=(1,0,1)",
					calls.Load(), sb.reserved.Load(), sb.committed.Load(), sb.released.Load())
			}
			for _, r := range res.Results {
				if r.Attempt.Termination != wire.TermCancelled {
					t.Fatalf("slot %s termination = %q, want cancelled", r.Slot.SlotID, r.Attempt.Termination)
				}
			}
		})

		singleCase := []CaseBinding{{
			CaseID:     "a01",
			FamilyID:   "fam_a01",
			VariantID:  "var_base",
			Conditions: []string{wire.ConditionBase},
			PacketSHA:  p1SHA,
			LimitID:    lim.ID,
		}}
		singlePlan, err := PlanSlots(PlanSpec{
			Protocol:   proto,
			Mode:       wire.OriginFixture,
			Seed:       41,
			Cases:      singleCase,
			Arms:       []string{"arm_alpha"},
			Replicates: 1,
		})
		if err != nil {
			t.Fatalf("PlanSlots(singlePlan): %v", err)
		}

		// (c1) Injected Commit error propagates.
		t.Run("commit_error_propagates", func(t *testing.T) {
			wantErr := errors.New("injected commit failure")
			sb := &stubBudget{commitErr: wantErr}
			_, err := Replay(context.Background(), ReplayConfig{
				Plan:    singlePlan,
				Packets: map[string]wire.Packet{p1SHA: p1},
				Limits:  map[string]wire.Limit{lim.ID: lim},
				Runner:  makeTransport(),
				Budget:  sb,
				Workers: 1,
			})
			if !errors.Is(err, wantErr) {
				t.Fatalf("Replay(commitErr) err = %v, want %v", err, wantErr)
			}
			if sb.reserved.Load() != 1 || sb.committed.Load() != 1 || sb.released.Load() != 0 {
				t.Fatalf("commitErr counts=(%d,%d,%d), want (1,1,0)", sb.reserved.Load(), sb.committed.Load(), sb.released.Load())
			}
		})

		// (c2) Injected Release error propagates on cancelled runner.
		t.Run("release_error_propagates", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			wantErr := errors.New("injected release failure")
			sb := &stubBudget{releaseErr: wantErr}
			rr := funcRunner(func(context.Context, wire.Packet, wire.Limit) (wire.Execution, error) {
				cancel()
				return wire.Execution{}, ctx.Err()
			})
			_, err := Replay(ctx, ReplayConfig{
				Plan:    singlePlan,
				Packets: map[string]wire.Packet{p1SHA: p1},
				Limits:  map[string]wire.Limit{lim.ID: lim},
				Runner:  rr,
				Budget:  sb,
				Workers: 1,
			})
			if !errors.Is(err, wantErr) {
				t.Fatalf("Replay(releaseErr) err = %v, want %v", err, wantErr)
			}
			if sb.reserved.Load() != 1 || sb.released.Load() != 1 || sb.committed.Load() != 0 {
				t.Fatalf("releaseErr counts=(%d,%d,%d), want (1,0,1)", sb.reserved.Load(), sb.committed.Load(), sb.released.Load())
			}
		})

		// (c3) Real ledger.Accountant errors (ErrBudgetExceeded & ErrInvalidCost) propagate.
		for _, tc := range []struct {
			name    string
			units   map[string]int64
			wantErr error
		}{
			{name: "ledger_over_cap", units: map[string]int64{"tokens": 1500}, wantErr: ledger.ErrBudgetExceeded},
			{name: "ledger_unreserved_bucket", units: map[string]int64{"other": 10}, wantErr: ledger.ErrInvalidCost},
		} {
			t.Run(tc.name, func(t *testing.T) {
				wtuCap := int64(100)
				acct, err := ledger.NewAccountant(ledger.BudgetPool{
					BucketCaps: map[string]int64{"tokens": 1000},
					WTUCap:     &wtuCap,
				})
				if err != nil {
					t.Fatalf("NewAccountant: %v", err)
				}
				ft := NewFakeTransport()
				ft.RegisterByPacketSHA(p1SHA, FixtureResponse{
					RawSubmission:      rawSub,
					Termination:        wire.TermCompleted,
					Cost:               wire.CostRecord{NativeUnits: tc.units},
					RequestedRef:       "arm_alpha",
					ResolvedRef:        "arm_alpha",
					ObservedModelChain: []string{"arm_alpha"},
				})
				_, err = Replay(context.Background(), ReplayConfig{
					Plan:    singlePlan,
					Packets: map[string]wire.Packet{p1SHA: p1},
					Limits:  map[string]wire.Limit{lim.ID: lim},
					Runner:  ft,
					Budget:  acct,
					Workers: 1,
				})
				if ft.CallCount() != 1 {
					t.Fatalf("%s CallCount = %d, want 1 (reservation must succeed before commit)", tc.name, ft.CallCount())
				}
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("%s Replay err = %v, want %v", tc.name, err, tc.wantErr)
				}
			})
		}
	})
}
