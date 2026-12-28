package ledger

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func digestStr(s string) string {
	return wire.DigestBytes([]byte(s))
}

func int64Ptr(v int64) *int64 { return &v }

func TestDurableSlots(t *testing.T) {
	t.Run("full_lifecycle_hash_chain_and_deterministic_replay", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "journal.jsonl")
		j, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}

		steps := []struct {
			kind    string
			attempt int64
			payload string
		}{
			{wire.EventFreeze, 0, "freeze_payload"},
			{wire.EventReserve, 1, "reserve_payload"},
			{wire.EventResolve, 1, "resolve_payload"},
			{wire.EventPreflight, 1, "preflight_payload"},
			{wire.EventSend, 1, "send_payload"},
			{wire.EventObserve, 1, "observe_payload"},
			{wire.EventSeal, 1, "seal_payload"},
			{wire.EventGrade, 1, "grade_payload"},
			{wire.EventAdjudicate, 1, "adjudicate_payload"},
		}

		var prevSHA = wire.ZeroSHA256
		for i, st := range steps {
			ev, err := j.AppendNew("slot_a01_arm1", st.attempt, st.kind, digestStr(st.payload))
			if err != nil {
				t.Fatalf("step %d (%s): %v", i+1, st.kind, err)
			}
			if ev.Seq != int64(i+1) {
				t.Fatalf("seq = %d, want %d", ev.Seq, i+1)
			}
			if ev.PrevSHA != prevSHA {
				t.Fatalf("prev_sha = %s, want %s", ev.PrevSHA, prevSHA)
			}
			// Verify LF is excluded from EventSHA.
			wantSHA, err := wire.ComputeEventSHA(ev)
			if err != nil {
				t.Fatalf("ComputeEventSHA: %v", err)
			}
			if ev.EventSHA != wantSHA {
				t.Fatalf("event_sha = %s, want %s", ev.EventSHA, wantSHA)
			}
			prevSHA = ev.EventSHA
		}

		// Verify LF-delimited JSONL on disk.
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		if len(raw) == 0 || raw[len(raw)-1] != '\n' {
			t.Fatalf("journal must end with LF")
		}
		lines := bytes.Split(bytes.TrimSuffix(raw, []byte{'\n'}), []byte{'\n'})
		if len(lines) != len(steps) {
			t.Fatalf("line count = %d, want %d", len(lines), len(steps))
		}

		if err := j.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		// Reopen and verify deterministic replay + reconcile.
		j2, err := Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		defer func() { _ = j2.Close() }()

		events1, err := j2.Replay()
		if err != nil {
			t.Fatalf("Replay 1: %v", err)
		}
		sum1, err := Reconcile(events1)
		if err != nil {
			t.Fatalf("Reconcile 1: %v", err)
		}
		sum2, err := Reconcile(events1)
		if err != nil {
			t.Fatalf("Reconcile 2: %v", err)
		}
		if sum1.SummarySHA != sum2.SummarySHA || sum1.HeadSHA != prevSHA {
			t.Fatalf("non-deterministic reconcile: %+v vs %+v", sum1, sum2)
		}
		if len(sum1.UnsettledSlots) != 0 {
			t.Fatalf("expected 0 unsettled slots, got %d", len(sum1.UnsettledSlots))
		}
	})

	t.Run("single_writer_lock", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "lock.jsonl")
		j1, err := Open(path)
		if err != nil {
			t.Fatalf("Open 1: %v", err)
		}
		defer func() { _ = j1.Close() }()

		_, err = Open(path)
		if !errors.Is(err, ErrAlreadyLocked) {
			t.Fatalf("second Open err = %v, want ErrAlreadyLocked", err)
		}
	})

	t.Run("idempotent_duplicate_and_conflicting_duplicate", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "dedup.jsonl")
		j, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = j.Close() }()

		p1 := digestStr("freeze_v1")
		ev1, err := j.AppendNew("slot_1", 0, wire.EventFreeze, p1)
		if err != nil {
			t.Fatalf("AppendNew 1: %v", err)
		}

		// Identical duplicate via AppendNew is idempotent.
		evDup, err := j.AppendNew("slot_1", 0, wire.EventFreeze, p1)
		if err != nil {
			t.Fatalf("idempotent AppendNew: %v", err)
		}
		if evDup != ev1 {
			t.Fatalf("idempotent event mismatch: got %+v want %+v", evDup, ev1)
		}

		// Identical duplicate via Append is idempotent.
		if err := j.Append(ev1); err != nil {
			t.Fatalf("idempotent Append: %v", err)
		}

		// Verify only 1 event exists on disk.
		events, err := j.Replay()
		if err != nil || len(events) != 1 {
			t.Fatalf("Replay len=%d err=%v, want 1", len(events), err)
		}

		// Conflicting duplicate (same key, different payload_sha) fails closed.
		_, err = j.AppendNew("slot_1", 0, wire.EventFreeze, digestStr("freeze_v2"))
		if !errors.Is(err, ErrConflictingDuplicate) {
			t.Fatalf("conflicting AppendNew err = %v, want ErrConflictingDuplicate", err)
		}
	})

	t.Run("sequence_gap_and_broken_prev_sha", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "chain.jsonl")
		j, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = j.Close() }()

		ev1, err := j.AppendNew("slot_1", 0, wire.EventFreeze, digestStr("p1"))
		if err != nil {
			t.Fatalf("AppendNew: %v", err)
		}

		// Sequence gap: seq 3 when expecting 2.
		gapEv := wire.Event{
			Kind:       wire.KindEvent,
			Seq:        3,
			SlotID:     "slot_1",
			AttemptNo:  1,
			EventKind:  wire.EventReserve,
			PayloadSHA: digestStr("p2"),
			PrevSHA:    ev1.EventSHA,
		}
		gapEv.EventSHA, _ = wire.ComputeEventSHA(gapEv)
		if err := j.Append(gapEv); !errors.Is(err, ErrSequenceGap) {
			t.Fatalf("sequence gap err = %v, want ErrSequenceGap", err)
		}

		// Broken prev_sha: seq 2 with wrong prev_sha.
		brokenEv := wire.Event{
			Kind:       wire.KindEvent,
			Seq:        2,
			SlotID:     "slot_1",
			AttemptNo:  1,
			EventKind:  wire.EventReserve,
			PayloadSHA: digestStr("p2"),
			PrevSHA:    digestStr("wrong_prev"),
		}
		brokenEv.EventSHA, _ = wire.ComputeEventSHA(brokenEv)
		if err := j.Append(brokenEv); !errors.Is(err, ErrBrokenChain) {
			t.Fatalf("broken prev_sha err = %v, want ErrBrokenChain", err)
		}
	})

	t.Run("invalid_slot_transitions_and_presend_retry_limit", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "transitions.jsonl")
		j, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = j.Close() }()

		// Cannot send before freeze/reserve/resolve/preflight.
		if _, err := j.AppendNew("slot_t", 1, wire.EventSend, digestStr("s")); !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf("early send err = %v, want ErrInvalidTransition", err)
		}

		// Valid pre-send retry: freeze -> reserve(1) -> release(1) -> reserve(2) -> release(2).
		for _, step := range []struct {
			kind    string
			attempt int64
		}{
			{wire.EventFreeze, 0},
			{wire.EventReserve, 1},
			{wire.EventRelease, 1},
			{wire.EventReserve, 2},
			{wire.EventRelease, 2},
		} {
			if _, err := j.AppendNew("slot_t", step.attempt, step.kind, digestStr(step.kind)); err != nil {
				t.Fatalf("step %s(%d): %v", step.kind, step.attempt, err)
			}
		}

		// Attempt 3 exceeds max 1 pre-send retry.
		if _, err := j.AppendNew("slot_t", 3, wire.EventReserve, digestStr("r3")); !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf("attempt 3 reserve err = %v, want ErrInvalidTransition", err)
		}
	})

	t.Run("truncated_tail_explicit_recovery_no_silent_deletion", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "trunc.jsonl")
		j, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		ev1, err := j.AppendNew("slot_r", 0, wire.EventFreeze, digestStr("p1"))
		if err != nil {
			t.Fatalf("AppendNew: %v", err)
		}
		if err := j.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		// Simulate crash mid-write by appending partial JSON without LF.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatalf("OpenFile: %v", err)
		}
		partial := []byte(`{"kind":"decathlon/event/v1","seq":2,"slot_id":"slot_r"`)
		if _, err := f.Write(partial); err != nil {
			t.Fatalf("Write partial: %v", err)
		}
		_ = f.Close()

		// Open must fail closed with ErrTruncatedTail (never silently delete).
		if _, err := Open(path); !errors.Is(err, ErrTruncatedTail) {
			t.Fatalf("Open with truncated tail err = %v, want ErrTruncatedTail", err)
		}

		// Inspect must report exact prefix and tail bytes without modifying the file.
		rep, err := Inspect(path)
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if !rep.HasTruncatedTail || rep.ValidPrefixCount != 1 || rep.ValidHeadSHA != ev1.EventSHA || rep.TruncatedBytes != len(partial) {
			t.Fatalf("unexpected recovery report: %+v", rep)
		}
		if rep.IntegrityError != "" {
			t.Fatalf("unexpected integrity error: %s", rep.IntegrityError)
		}

		// Explicit recovery truncates to ValidBytes and allows clean reopen.
		recRep, err := RecoverTruncatedTail(path)
		if err != nil {
			t.Fatalf("RecoverTruncatedTail: %v", err)
		}
		if recRep.ValidPrefixCount != 1 {
			t.Fatalf("recovered prefix count = %d, want 1", recRep.ValidPrefixCount)
		}

		j2, err := Open(path)
		if err != nil {
			t.Fatalf("Open after recovery: %v", err)
		}
		defer func() { _ = j2.Close() }()
		seq, head := j2.Head()
		if seq != 1 || head != ev1.EventSHA {
			t.Fatalf("head after recovery = (%d, %s), want (1, %s)", seq, head, ev1.EventSHA)
		}
	})

	t.Run("uncertain_post_send_crash_never_resubmits_or_double_charges", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "crash.jsonl")
		j, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		for _, step := range []struct {
			kind    string
			attempt int64
		}{
			{wire.EventFreeze, 0},
			{wire.EventReserve, 1},
			{wire.EventResolve, 1},
			{wire.EventPreflight, 1},
			{wire.EventSend, 1},
		} {
			if _, err := j.AppendNew("slot_crash", step.attempt, step.kind, digestStr(step.kind)); err != nil {
				t.Fatalf("step %s: %v", step.kind, err)
			}
		}
		_ = j.Close()

		// Reopen after crash before observe.
		j2, err := Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		defer func() { _ = j2.Close() }()

		st, ok := j2.Slot("slot_crash")
		if !ok || !st.Unsettled || st.IdentityStatus != wire.TermIdentityUnknown {
			t.Fatalf("expected unsettled identity_unknown slot, got %+v", st)
		}

		// Auto-resubmit (send) or re-reserve must fail closed.
		if _, err := j2.AppendNew("slot_crash", 2, wire.EventSend, digestStr("retry_send")); !errors.Is(err, ErrUnsettledSlot) {
			t.Fatalf("resubmit send err = %v, want ErrUnsettledSlot", err)
		}
		if _, err := j2.AppendNew("slot_crash", 2, wire.EventReserve, digestStr("retry_res")); !errors.Is(err, ErrUnsettledSlot) {
			t.Fatalf("re-reserve err = %v, want ErrUnsettledSlot", err)
		}

		// Explicit recovery records identity_unknown without allowing re-dispatch.
		if _, err := j2.AppendNew("slot_crash", 1, wire.EventRecovery, digestStr("crash_recovery")); err != nil {
			t.Fatalf("EventRecovery: %v", err)
		}
		if _, err := j2.AppendNew("slot_crash", 2, wire.EventReserve, digestStr("post_rec_res")); !errors.Is(err, ErrUnsettledSlot) {
			t.Fatalf("post-recovery reserve err = %v, want ErrUnsettledSlot", err)
		}
	})

	t.Run("per_bucket_cost_reservations_and_unknown_wtu", func(t *testing.T) {
		acc, err := NewAccountant(BudgetPool{
			BucketCaps: map[string]int64{
				"bucket_a": 100,
				"bucket_b": 50,
			},
			WTUCap: int64Ptr(1000),
		})
		if err != nil {
			t.Fatalf("NewAccountant: %v", err)
		}

		// Missing bucket cap fails closed.
		missingLimit := wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_missing",
			BucketReservations: map[string]int64{"unknown_bucket": 10},
		}
		if _, err := acc.Reserve("slot_m", missingLimit); !errors.Is(err, ErrMissingCap) {
			t.Fatalf("missing cap err = %v, want ErrMissingCap", err)
		}

		// Valid reservation on bucket_a.
		limA := wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_a",
			BucketReservations: map[string]int64{"bucket_a": 60},
			WTUCap:             int64Ptr(400),
		}
		res1, err := acc.Reserve("slot_1", limA)
		if err != nil {
			t.Fatalf("Reserve 1: %v", err)
		}

		// Over-cap reservation on bucket_a fails closed.
		if _, err := acc.Reserve("slot_2", limA); !errors.Is(err, ErrBudgetExceeded) {
			t.Fatalf("over-cap Reserve err = %v, want ErrBudgetExceeded", err)
		}

		// Commit with unknown WTU (nil) must preserve unknown WTU, never coerce to 0.
		costUnknownWTU := wire.CostRecord{
			NativeUnits: map[string]int64{"bucket_a": 45},
			WTU:         nil,
		}
		if err := acc.Commit(res1.ID, costUnknownWTU); err != nil {
			t.Fatalf("Commit 1: %v", err)
		}

		// Commit/release exactly once.
		if err := acc.Commit(res1.ID, costUnknownWTU); !errors.Is(err, ErrAlreadySettled) {
			t.Fatalf("double Commit err = %v, want ErrAlreadySettled", err)
		}
		if err := acc.Release(res1.ID); !errors.Is(err, ErrAlreadySettled) {
			t.Fatalf("Release after Commit err = %v, want ErrAlreadySettled", err)
		}

		snap := acc.Snapshot()
		if snap.BucketCommitted["bucket_a"] != 45 || snap.BucketReserved["bucket_a"] != 0 {
			t.Fatalf("unexpected bucket_a state: %+v", snap)
		}
		if snap.WTUCommitted != nil || snap.UnknownWTUCount != 1 {
			t.Fatalf("unknown WTU must stay nil (count=1), got wtu=%v count=%d", snap.WTUCommitted, snap.UnknownWTUCount)
		}

		// Reserve + Release once, then double Release fails closed.
		res2, err := acc.Reserve("slot_2", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_b",
			BucketReservations: map[string]int64{"bucket_b": 30},
		})
		if err != nil {
			t.Fatalf("Reserve 2: %v", err)
		}
		if err := acc.Release(res2.ID); err != nil {
			t.Fatalf("Release 2: %v", err)
		}
		if err := acc.Release(res2.ID); !errors.Is(err, ErrAlreadySettled) {
			t.Fatalf("double Release err = %v, want ErrAlreadySettled", err)
		}

		// Unsettled post-send reservation cannot be released or re-reserved.
		res3, err := acc.Reserve("slot_3", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_b2",
			BucketReservations: map[string]int64{"bucket_b": 20},
		})
		if err != nil {
			t.Fatalf("Reserve 3: %v", err)
		}
		if err := acc.MarkUnsettled("slot_3"); err != nil {
			t.Fatalf("MarkUnsettled: %v", err)
		}
		if err := acc.Release(res3.ID); !errors.Is(err, ErrUnsettledSlot) {
			t.Fatalf("Release unsettled err = %v, want ErrUnsettledSlot", err)
		}
		if _, err := acc.Reserve("slot_3", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_b3",
			BucketReservations: map[string]int64{"bucket_b": 10},
		}); !errors.Is(err, ErrUnsettledSlot) {
			t.Fatalf("re-Reserve unsettled err = %v, want ErrUnsettledSlot", err)
		}
	})

	t.Run("reservation_aliasing_isolation", func(t *testing.T) {
		acc, err := NewAccountant(BudgetPool{
			BucketCaps: map[string]int64{"bucket_a": 10},
			WTUCap:     int64Ptr(10),
		})
		if err != nil {
			t.Fatalf("NewAccountant: %v", err)
		}

		wtuA := int64(5)
		limA := wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_a",
			BucketReservations: map[string]int64{"bucket_a": 5},
			WTUCap:             &wtuA,
		}
		resA, err := acc.Reserve("slot_a", limA)
		if err != nil {
			t.Fatalf("Reserve A: %v", err)
		}
		// Mutate caller's original limit after Reserve.
		limA.BucketReservations["bucket_a"] = 10
		wtuA = 10

		resB, err := acc.Reserve("slot_b", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_b",
			BucketReservations: map[string]int64{"bucket_a": 5},
			WTUCap:             int64Ptr(5),
		})
		if err != nil {
			t.Fatalf("Reserve B: %v", err)
		}

		// Mutate returned reservation's map and WTUCap pointer before Release(A).
		resA.Limit.BucketReservations["bucket_a"] = 10
		*resA.Limit.WTUCap = 10
		if err := acc.Release(resA.ID); err != nil {
			t.Fatalf("Release A: %v", err)
		}

		// B's hold of 5 must remain intact.
		snap := acc.Snapshot()
		if snap.BucketReserved["bucket_a"] != 5 {
			t.Fatalf("BucketReserved[bucket_a] = %d, want 5 (B's hold vanished)", snap.BucketReserved["bucket_a"])
		}
		if snap.WTUReserved == nil || *snap.WTUReserved != 5 {
			t.Fatalf("WTUReserved = %v, want 5", snap.WTUReserved)
		}
		// Reserve 6 must fail, Reserve 5 must succeed.
		if _, err := acc.Reserve("slot_c_fail", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_c1",
			BucketReservations: map[string]int64{"bucket_a": 6},
		}); !errors.Is(err, ErrBudgetExceeded) {
			t.Fatalf("over-cap Reserve err = %v, want ErrBudgetExceeded", err)
		}
		if err := acc.Release(resB.ID); err != nil {
			t.Fatalf("Release B: %v", err)
		}
	})

	t.Run("max_int64_overflow_checked_remaining_cap", func(t *testing.T) {
		acc, err := NewAccountant(BudgetPool{
			BucketCaps: map[string]int64{"bucket_max": math.MaxInt64},
			WTUCap:     int64Ptr(math.MaxInt64),
		})
		if err != nil {
			t.Fatalf("NewAccountant: %v", err)
		}

		resMax, err := acc.Reserve("slot_max", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_max",
			BucketReservations: map[string]int64{"bucket_max": math.MaxInt64},
			WTUCap:             int64Ptr(math.MaxInt64),
		})
		if err != nil {
			t.Fatalf("Reserve MaxInt64: %v", err)
		}

		// Adding 1 to MaxInt64 used must fail closed without int64 wrap.
		if _, err := acc.Reserve("slot_wrap_bucket", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_one",
			BucketReservations: map[string]int64{"bucket_max": 1},
		}); !errors.Is(err, ErrBudgetExceeded) {
			t.Fatalf("Reserve +1 bucket err = %v, want ErrBudgetExceeded", err)
		}
		if _, err := acc.Reserve("slot_wrap_wtu", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_wtu_one",
			BucketReservations: map[string]int64{},
			WTUCap:             int64Ptr(1),
		}); !errors.Is(err, ErrBudgetExceeded) {
			t.Fatalf("Reserve +1 wtu err = %v, want ErrBudgetExceeded", err)
		}

		// Commit MaxInt64, then verify committed=MaxInt64 still rejects Reserve(+1).
		if err := acc.Commit(resMax.ID, wire.CostRecord{
			NativeUnits: map[string]int64{"bucket_max": math.MaxInt64},
			WTU:         int64Ptr(math.MaxInt64),
		}); err != nil {
			t.Fatalf("Commit MaxInt64: %v", err)
		}
		if _, err := acc.Reserve("slot_after_commit", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_after",
			BucketReservations: map[string]int64{"bucket_max": 1},
		}); !errors.Is(err, ErrBudgetExceeded) {
			t.Fatalf("Reserve after MaxInt64 commit err = %v, want ErrBudgetExceeded", err)
		}
	})

	t.Run("commit_atomic_rejection_unreserved_and_overcap", func(t *testing.T) {
		acc, err := NewAccountant(BudgetPool{
			BucketCaps: map[string]int64{
				"bucket_a": 100,
				"bucket_b": 50,
			},
			WTUCap: int64Ptr(100),
		})
		if err != nil {
			t.Fatalf("NewAccountant: %v", err)
		}

		res1, err := acc.Reserve("slot_1", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_1",
			BucketReservations: map[string]int64{"bucket_a": 40},
			WTUCap:             int64Ptr(40),
		})
		if err != nil {
			t.Fatalf("Reserve 1: %v", err)
		}
		if _, err := acc.Reserve("slot_2", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_2",
			BucketReservations: map[string]int64{"bucket_a": 40},
			WTUCap:             int64Ptr(40),
		}); err != nil {
			t.Fatalf("Reserve 2: %v", err)
		}

		assertUnchanged := func(label string) {
			t.Helper()
			snap := acc.Snapshot()
			if snap.BucketReserved["bucket_a"] != 80 || snap.BucketCommitted["bucket_a"] != 0 || snap.BucketCommitted["bucket_b"] != 0 {
				t.Fatalf("%s: unexpected bucket state after rejected commit: %+v", label, snap)
			}
			if snap.WTUReserved == nil || *snap.WTUReserved != 80 || snap.WTUCommitted != nil {
				t.Fatalf("%s: unexpected WTU state after rejected commit: %+v", label, snap)
			}
		}

		// Reject unreserved bucket without mutating reserved/committed.
		if err := acc.Commit(res1.ID, wire.CostRecord{
			NativeUnits: map[string]int64{"bucket_a": 20, "bucket_b": 10},
		}); !errors.Is(err, ErrInvalidCost) {
			t.Fatalf("unreserved bucket Commit err = %v, want ErrInvalidCost", err)
		}
		assertUnchanged("unreserved_bucket")

		// Reject bucket cost exceeding remaining cap (40 held by slot_2 -> max 60).
		if err := acc.Commit(res1.ID, wire.CostRecord{
			NativeUnits: map[string]int64{"bucket_a": 70},
		}); !errors.Is(err, ErrBudgetExceeded) {
			t.Fatalf("over-cap bucket Commit err = %v, want ErrBudgetExceeded", err)
		}
		assertUnchanged("overcap_bucket")

		// Reject WTU cost exceeding remaining cap without releasing bucket_a hold.
		if err := acc.Commit(res1.ID, wire.CostRecord{
			NativeUnits: map[string]int64{"bucket_a": 20},
			WTU:         int64Ptr(70),
		}); !errors.Is(err, ErrBudgetExceeded) {
			t.Fatalf("over-cap WTU Commit err = %v, want ErrBudgetExceeded", err)
		}
		assertUnchanged("overcap_wtu")

		// Reject unreserved WTU when reservation had WTUCap == nil.
		res3, err := acc.Reserve("slot_3", wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_3",
			BucketReservations: map[string]int64{"bucket_b": 20},
		})
		if err != nil {
			t.Fatalf("Reserve 3: %v", err)
		}
		if err := acc.Commit(res3.ID, wire.CostRecord{
			NativeUnits: map[string]int64{"bucket_b": 10},
			WTU:         int64Ptr(5),
		}); !errors.Is(err, ErrInvalidCost) {
			t.Fatalf("unreserved WTU Commit err = %v, want ErrInvalidCost", err)
		}
		if snap := acc.Snapshot(); snap.BucketReserved["bucket_b"] != 20 || snap.BucketCommitted["bucket_b"] != 0 {
			t.Fatalf("unreserved WTU mutated bucket_b: %+v", snap)
		}

		// Original reservation res1 remains valid and settles cleanly after rejected attempts.
		if err := acc.Commit(res1.ID, wire.CostRecord{
			NativeUnits: map[string]int64{"bucket_a": 25},
			WTU:         int64Ptr(30),
		}); err != nil {
			t.Fatalf("valid Commit after rejections: %v", err)
		}
		snap := acc.Snapshot()
		if snap.BucketReserved["bucket_a"] != 40 || snap.BucketCommitted["bucket_a"] != 25 {
			t.Fatalf("post-commit bucket_a = %+v", snap)
		}
		if snap.WTUReserved == nil || *snap.WTUReserved != 40 || snap.WTUCommitted == nil || *snap.WTUCommitted != 30 {
			t.Fatalf("post-commit WTU = %+v", snap)
		}
	})

	t.Run("fresh_sequence_duplicate_bytes_rejected", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "fresh_seq_dup.jsonl")
		j, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = j.Close() }()

		p1 := digestStr("freeze_v1")
		ev1, err := j.AppendNew("slot_1", 0, wire.EventFreeze, p1)
		if err != nil {
			t.Fatalf("AppendNew genesis: %v", err)
		}

		// Resubmit same key + payload at seq 2 with genesis prev_sha and recomputed event_sha.
		brokenDup := wire.Event{
			Kind:       wire.KindEvent,
			Seq:        2,
			SlotID:     "slot_1",
			AttemptNo:  0,
			EventKind:  wire.EventFreeze,
			PayloadSHA: p1,
			PrevSHA:    wire.ZeroSHA256,
		}
		brokenDup.EventSHA, err = wire.ComputeEventSHA(brokenDup)
		if err != nil {
			t.Fatalf("ComputeEventSHA brokenDup: %v", err)
		}
		if err := j.Append(brokenDup); !errors.Is(err, ErrConflictingDuplicate) {
			t.Fatalf("fresh-seq genesis-prev duplicate err = %v, want ErrConflictingDuplicate", err)
		}

		// Resubmit same key + payload at seq 2 chained to ev1.EventSHA.
		chainedDup := wire.Event{
			Kind:       wire.KindEvent,
			Seq:        2,
			SlotID:     "slot_1",
			AttemptNo:  0,
			EventKind:  wire.EventFreeze,
			PayloadSHA: p1,
			PrevSHA:    ev1.EventSHA,
		}
		chainedDup.EventSHA, err = wire.ComputeEventSHA(chainedDup)
		if err != nil {
			t.Fatalf("ComputeEventSHA chainedDup: %v", err)
		}
		if err := j.Append(chainedDup); !errors.Is(err, ErrConflictingDuplicate) {
			t.Fatalf("fresh-seq chained duplicate err = %v, want ErrConflictingDuplicate", err)
		}
	})

	t.Run("uncertain_write_and_sync_failure_poisons_writer", func(t *testing.T) {
		t.Run("partial_write_poisons_until_recovery", func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "poison_write.jsonl")
			j, err := Open(path)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}

			ev1, err := j.AppendNew("slot_1", 0, wire.EventFreeze, digestStr("p1"))
			if err != nil {
				t.Fatalf("AppendNew 1: %v", err)
			}

			// Simulate a partial disk write followed by write error.
			j.writeFn = func(b []byte) (int, error) {
				n, _ := j.file.Write(b[:len(b)/2])
				return n, io.ErrShortWrite
			}
			if _, err := j.AppendNew("slot_1", 1, wire.EventReserve, digestStr("p2")); !errors.Is(err, ErrJournalPoisoned) {
				t.Fatalf("partial write err = %v, want ErrJournalPoisoned", err)
			}

			// Restore normal writeFn; writer must remain poisoned until reopen/replay.
			j.writeFn = j.file.Write
			if _, err := j.AppendNew("slot_1", 1, wire.EventReserve, digestStr("p2")); !errors.Is(err, ErrJournalPoisoned) {
				t.Fatalf("retry AppendNew on poisoned writer err = %v, want ErrJournalPoisoned", err)
			}
			if err := j.Append(ev1); !errors.Is(err, ErrJournalPoisoned) {
				t.Fatalf("Append on poisoned writer err = %v, want ErrJournalPoisoned", err)
			}

			// Replay sees the truncated tail and keeps writer poisoned.
			if _, err := j.Replay(); !errors.Is(err, ErrTruncatedTail) {
				t.Fatalf("Replay after partial write err = %v, want ErrTruncatedTail", err)
			}
			if _, err := j.AppendNew("slot_2", 0, wire.EventFreeze, digestStr("p3")); !errors.Is(err, ErrJournalPoisoned) {
				t.Fatalf("AppendNew after failed Replay err = %v, want ErrJournalPoisoned", err)
			}
			_ = j.Close()

			if _, err := RecoverTruncatedTail(path); err != nil {
				t.Fatalf("RecoverTruncatedTail: %v", err)
			}
			j2, err := Open(path)
			if err != nil {
				t.Fatalf("Open after recovery: %v", err)
			}
			defer func() { _ = j2.Close() }()
			if seq, head := j2.Head(); seq != 1 || head != ev1.EventSHA {
				t.Fatalf("Head after recovery = (%d, %s), want (1, %s)", seq, head, ev1.EventSHA)
			}
		})

		t.Run("sync_failure_with_persisted_bytes_poisons_until_replay", func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "poison_sync.jsonl")
			j, err := Open(path)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer func() { _ = j.Close() }()

			if _, err := j.AppendNew("slot_1", 0, wire.EventFreeze, digestStr("p1")); err != nil {
				t.Fatalf("AppendNew 1: %v", err)
			}

			// Write succeeds on disk, but fsync fails.
			j.syncFn = func() error { return errors.New("injected fsync error") }
			if _, err := j.AppendNew("slot_1", 1, wire.EventReserve, digestStr("p2")); !errors.Is(err, ErrJournalPoisoned) {
				t.Fatalf("sync failure err = %v, want ErrJournalPoisoned", err)
			}

			// Retry must fail closed instead of appending with stale headSHA.
			if _, err := j.AppendNew("slot_1", 1, wire.EventReserve, digestStr("p2")); !errors.Is(err, ErrJournalPoisoned) {
				t.Fatalf("retry after sync failure err = %v, want ErrJournalPoisoned", err)
			}
			if _, err := j.AppendNew("slot_2", 0, wire.EventFreeze, digestStr("p3")); !errors.Is(err, ErrJournalPoisoned) {
				t.Fatalf("unrelated slot append on poisoned writer err = %v, want ErrJournalPoisoned", err)
			}

			// Restore fsync; Replay reconciles persisted bytes and clears poison.
			j.syncFn = j.file.Sync
			events, err := j.Replay()
			if err != nil {
				t.Fatalf("Replay after sync recovery: %v", err)
			}
			if len(events) != 2 {
				t.Fatalf("Replay len = %d, want 2", len(events))
			}
			if seq, _ := j.Head(); seq != 2 {
				t.Fatalf("Head seq after Replay = %d, want 2", seq)
			}
			if _, err := j.AppendNew("slot_1", 1, wire.EventResolve, digestStr("p4")); err != nil {
				t.Fatalf("AppendNew after Replay reconciliation: %v", err)
			}
		})
	})

	t.Run("dir_sync_on_open_and_injected_failure", func(t *testing.T) {
		t.Run("nested_new_dirs_synced_bottom_up", func(t *testing.T) {
			root := t.TempDir()
			nested := filepath.Join(root, "a", "b")
			path := filepath.Join(nested, "journal.jsonl")

			var synced []string
			j, err := openWithDirSync(path, func(d string) error {
				synced = append(synced, d)
				return defaultSyncDir(d)
			})
			if err != nil {
				t.Fatalf("openWithDirSync: %v", err)
			}
			defer func() { _ = j.Close() }()

			wantPrefix := []string{
				filepath.Join(root, "a", "b"),
				filepath.Join(root, "a"),
				root,
			}
			if len(synced) < len(wantPrefix) || !slices.Equal(synced[:len(wantPrefix)], wantPrefix) {
				t.Fatalf("synced dirs = %v, want prefix %v", synced, wantPrefix)
			}
		})

		t.Run("persistent_ancestor_sync_failure_fails_consecutive_opens_then_recovers", func(t *testing.T) {
			root := t.TempDir()
			nested := filepath.Join(root, "a", "b")
			path := filepath.Join(nested, "journal.jsonl")
			injectedErr := errors.New("persistent ancestor fsync failure on base")

			failOnRoot := func(attempted *[]string) func(string) error {
				return func(d string) error {
					*attempted = append(*attempted, d)
					if d == root {
						return injectedErr
					}
					return defaultSyncDir(d)
				}
			}

			wantAttempted := []string{
				filepath.Join(root, "a", "b"),
				filepath.Join(root, "a"),
				root,
			}

			// First Open fails when syncing base ancestor (root).
			var firstAttempted []string
			j1, err := openWithDirSync(path, failOnRoot(&firstAttempted))
			if !errors.Is(err, injectedErr) {
				t.Fatalf("first openWithDirSync err = %v, want wrapped %v", err, injectedErr)
			}
			if j1 != nil {
				_ = j1.Close()
				t.Fatalf("expected nil *FileJournal on first dir-sync failure")
			}
			if !slices.Equal(firstAttempted, wantAttempted) {
				t.Fatalf("first attempted dirs = %v, want %v", firstAttempted, wantAttempted)
			}

			// Second consecutive Open with the same persistent failure on root must ALSO fail closed.
			var secondAttempted []string
			j2, err := openWithDirSync(path, failOnRoot(&secondAttempted))
			if !errors.Is(err, injectedErr) {
				t.Fatalf("second openWithDirSync err = %v, want wrapped %v", err, injectedErr)
			}
			if j2 != nil {
				_ = j2.Close()
				t.Fatalf("expected nil *FileJournal on second dir-sync failure")
			}
			if !slices.Equal(secondAttempted, wantAttempted) {
				t.Fatalf("second attempted dirs = %v, want %v", secondAttempted, wantAttempted)
			}

			// Even if a prior crash left a/b behind on disk, retry must STILL sync root and fail closed.
			if err := os.MkdirAll(nested, 0o700); err != nil {
				t.Fatalf("MkdirAll simulate crash residue: %v", err)
			}
			var thirdAttempted []string
			j3, err := openWithDirSync(path, failOnRoot(&thirdAttempted))
			if !errors.Is(err, injectedErr) {
				t.Fatalf("third openWithDirSync (pre-existing a/b) err = %v, want wrapped %v", err, injectedErr)
			}
			if j3 != nil {
				_ = j3.Close()
				t.Fatalf("expected nil *FileJournal when a/b pre-exist and root sync fails")
			}
			if !slices.Equal(thirdAttempted, wantAttempted) {
				t.Fatalf("third attempted dirs = %v, want %v", thirdAttempted, wantAttempted)
			}

			// Once root sync recovers, Open succeeds, syncs all ancestors bottom-up, and appends work.
			var recoverySynced []string
			j4, err := openWithDirSync(path, func(d string) error {
				recoverySynced = append(recoverySynced, d)
				return defaultSyncDir(d)
			})
			if err != nil {
				t.Fatalf("recovery openWithDirSync: %v", err)
			}
			defer func() { _ = j4.Close() }()

			if len(recoverySynced) < len(wantAttempted) || !slices.Equal(recoverySynced[:len(wantAttempted)], wantAttempted) {
				t.Fatalf("recovery synced dirs = %v, want prefix %v", recoverySynced, wantAttempted)
			}
			if _, err := j4.AppendNew("slot_1", 0, wire.EventFreeze, digestStr("after_dirsync_recovery")); err != nil {
				t.Fatalf("AppendNew after dir-sync recovery: %v", err)
			}
		})

		t.Run("injected_containing_dir_sync_failure_on_existing_dir", func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "journal.jsonl")
			injectedErr := errors.New("injected containing dir sync failure")

			j, err := openWithDirSync(path, func(string) error {
				return injectedErr
			})
			if !errors.Is(err, injectedErr) {
				t.Fatalf("openWithDirSync err = %v, want wrapped %v", err, injectedErr)
			}
			if j != nil {
				_ = j.Close()
				t.Fatalf("expected nil *FileJournal on containing dir-sync failure")
			}

			// Retrying with normal Open must succeed (lock released).
			j2, err := Open(path)
			if err != nil {
				t.Fatalf("Open retry after containing dir-sync failure: %v", err)
			}
			_ = j2.Close()
		})

		t.Run("creator_loses_flock_does_not_unlink_winners_journal", func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "contended", "journal.jsonl")

			var winner *FileJournal
			var winnerErr error
			var ev1 wire.Event

			// Creator A creates path via O_CREATE|O_EXCL, then before A acquires flock,
			// concurrent writer B opens the existing path, wins flock, and appends ev1.
			loser, err := openWithHooks(path, func() {
				winner, winnerErr = Open(path)
				if winnerErr == nil {
					ev1, winnerErr = winner.AppendNew("slot_1", 0, wire.EventFreeze, digestStr("winner_ev1"))
				}
			}, defaultSyncDir)
			if winnerErr != nil {
				t.Fatalf("winner Open/AppendNew: %v", winnerErr)
			}
			defer func() {
				if winner != nil {
					_ = winner.Close()
				}
			}()

			if !errors.Is(err, ErrAlreadyLocked) {
				t.Fatalf("creator A err = %v, want ErrAlreadyLocked", err)
			}
			if loser != nil {
				_ = loser.Close()
				t.Fatalf("expected nil *FileJournal for flock loser")
			}

			// Winner's file must remain reachable at path, and a third writer C must
			// observe ErrAlreadyLocked on the same locked inode (no second writer).
			if _, statErr := os.Stat(path); statErr != nil {
				t.Fatalf("winner journal unlinked or unreachable: %v", statErr)
			}
			if third, thirdErr := Open(path); !errors.Is(thirdErr, ErrAlreadyLocked) {
				if third != nil {
					_ = third.Close()
				}
				t.Fatalf("third writer Open err = %v, want ErrAlreadyLocked", thirdErr)
			}

			// Winner appends a second event, closes, and a fresh reopen replays both events.
			ev2, err := winner.AppendNew("slot_1", 1, wire.EventReserve, digestStr("winner_ev2"))
			if err != nil {
				t.Fatalf("winner AppendNew 2: %v", err)
			}
			if err := winner.Close(); err != nil {
				t.Fatalf("winner Close: %v", err)
			}
			winner = nil

			reopened, err := Open(path)
			if err != nil {
				t.Fatalf("Open after winner Close: %v", err)
			}
			defer func() { _ = reopened.Close() }()

			events, err := reopened.Replay()
			if err != nil {
				t.Fatalf("Replay after winner Close: %v", err)
			}
			if len(events) != 2 || events[0].EventSHA != ev1.EventSHA || events[1].EventSHA != ev2.EventSHA {
				t.Fatalf("replayed events = %+v, want [%s, %s]", events, ev1.EventSHA, ev2.EventSHA)
			}
		})
	})
}
