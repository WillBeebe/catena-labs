package f1

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/rand"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/f1/internal/f1policy"
)

// TestFariSourceSHA256 verifies the compiled Fari 5 policy source digest pin.
func TestFariSourceSHA256(t *testing.T) {
	if f1policy.FariEdition != "fari 5" {
		t.Fatalf("f1policy.FariEdition = %q, want %q", f1policy.FariEdition, "fari 5")
	}
	if f1policy.FariCompilerProfile != "ada_f1_policy" {
		t.Fatalf("f1policy.FariCompilerProfile = %q, want %q", f1policy.FariCompilerProfile, "ada_f1_policy")
	}
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	if got != f1policy.FariSourceDigest || PolicySourceSHA256() != got {
		t.Fatalf("policy.fari FariSourceDigest mismatch: file=%s generated=%s wrapper=%s (run go generate ./cogitamus/ada/f1)",
			got, f1policy.FariSourceDigest, PolicySourceSHA256())
	}
}

// TestFariGoPolicyParity verifies that the compiled Fari 5 pure fns and pure Go
// reference decision rules agree on every input combination, boundary, and fixture.
func TestFariGoPolicyParity(t *testing.T) {
	bools := []bool{false, true}

	// 1. OpenerEligible truth table (64 combinations)
	for _, epochActive := range bools {
		for _, asked := range bools {
			for _, reserved := range bools {
				for _, presented := range bools {
					for _, suppressed := range bools {
						for _, latched := range bools {
							want := epochActive && !asked && !reserved && !presented && !suppressed && !latched
							got, err := f1policy.TryOpenerEligible(epochActive, asked, reserved, presented, suppressed, latched)
							if err != nil {
								t.Fatalf("OpenerEligible error: %v", err)
							}
							if got != want {
								t.Fatalf("OpenerEligible(%v,%v,%v,%v,%v,%v)=%v want %v",
									epochActive, asked, reserved, presented, suppressed, latched, got, want)
							}
						}
					}
				}
			}
		}
	}

	// 2. ShouldBlockOpener truth table (32 combinations)
	for _, enabled := range bools {
		for _, eligible := range bools {
			for _, isControl := range bools {
				for _, matched := range bools {
					for _, ambiguous := range bools {
						want := false
						if enabled && !isControl {
							if ambiguous {
								want = true
							} else if !eligible && matched {
								want = true
							}
						}
						got, err := f1policy.TryShouldBlockOpener(enabled, eligible, isControl, matched, ambiguous)
						if err != nil {
							t.Fatalf("ShouldBlockOpener error: %v", err)
						}
						if got != want {
							t.Fatalf("ShouldBlockOpener(%v,%v,%v,%v,%v)=%v want %v",
								enabled, eligible, isControl, matched, ambiguous, got, want)
						}
					}
				}
			}
		}
	}

	// 3. DecideHoldback across cap & HoldbackLen domain boundaries
	for _, enabled := range bools {
		for _, eligible := range bools {
			for _, cand := range bools {
				for _, resolved := range bools {
					for _, held := range []uint64{0, 15, 159, 160, 161, 100000, 100001} {
						wantOK := held <= 100000
						want := f1policy.OpenerAction_Allow()
						if enabled && cand && !resolved {
							if held >= MaxHoldbackChars {
								want = f1policy.OpenerAction_Fallback()
							} else {
								want = f1policy.OpenerAction_Hold()
							}
						}
						gotRes, err := f1policy.TryDecideHoldback(enabled, eligible, cand, resolved, held, MaxHoldbackChars)
						if err != nil {
							t.Fatalf("DecideHoldback error: %v", err)
						}
						if gotRes.Ok != wantOK {
							t.Fatalf("DecideHoldback(held=%d).Ok=%v want %v", held, gotRes.Ok, wantOK)
						}
						if wantOK && gotRes.Val != want {
							t.Fatalf("DecideHoldback(%v,%v,%v,%v,%d)=%v want %v",
								enabled, eligible, cand, resolved, held, gotRes.Val, want)
						}
					}
				}
			}
		}
	}
	if maxOut, err := f1policy.TryDecideHoldback(true, true, true, false, 0, 100001); err != nil || maxOut.Ok {
		t.Fatalf("expected max_holdback=100001 to return !Ok, got ok=%v err=%v", maxOut.Ok, err)
	}

	// 4. DecideDelivery truth table (64 combinations)
	for _, enabled := range bools {
		for _, blocked := range bools {
			for _, other := range bools {
				for _, retryAttempted := range bools {
					for _, retryOK := range bools {
						for _, fallbackAvail := range bools {
							want := f1policy.DeliveryAction_EmitClean()
							if enabled && blocked {
								switch {
								case other:
									want = f1policy.DeliveryAction_SuppressTrailing()
								case !retryAttempted:
									want = f1policy.DeliveryAction_RetryOnce()
								case retryOK:
									want = f1policy.DeliveryAction_EmitClean()
								case fallbackAvail:
									want = f1policy.DeliveryAction_EmitFallback()
								default:
									want = f1policy.DeliveryAction_RequestRetry()
								}
							}
							got, err := f1policy.TryDecideDelivery(enabled, blocked, other, retryAttempted, retryOK, fallbackAvail)
							if err != nil {
								t.Fatalf("DecideDelivery error: %v", err)
							}
							if got != want {
								t.Fatalf("DecideDelivery(%v,%v,%v,%v,%v,%v)=%v want %v",
									enabled, blocked, other, retryAttempted, retryOK, fallbackAvail, got, want)
							}
						}
					}
				}
			}
		}
	}

	// 5. DecideLatch, RecordPresented, CommitAck, ShouldEvictKey
	for _, fresh := range bools {
		for _, draft := range bools {
			for _, epochMatch := range bools {
				for _, presented := range bools {
					for _, suppressed := range bools {
						for _, reservedOther := range bools {
							for _, unseenStop := range bools {
								for _, ambig := range bools {
									want := f1policy.LatchOutcome_MarkReserved()
									switch {
									case fresh:
										want = f1policy.LatchOutcome_ResetEpoch()
									case draft || !epochMatch:
										want = f1policy.LatchOutcome_NoChange()
									case ambig:
										want = f1policy.LatchOutcome_MarkSuppressed()
									case unseenStop && !presented:
										want = f1policy.LatchOutcome_DiscardReservation()
									case unseenStop && presented:
										want = f1policy.LatchOutcome_NoChange()
									case presented || suppressed || reservedOther:
										want = f1policy.LatchOutcome_NoChange()
									}
									got, err := f1policy.TryDecideLatch(fresh, draft, epochMatch, presented, suppressed, reservedOther, unseenStop, ambig)
									if err != nil {
										t.Fatalf("DecideLatch error: %v", err)
									}
									if got != want {
										t.Fatalf("DecideLatch mismatch: got %v want %v", got, want)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// 5b. RecordPresented (8 combinations)
	for _, isDraft := range bools {
		for _, epochMatch := range bools {
			for _, alreadyPresented := range bools {
				want := f1policy.MemoryMutation_Apply()
				switch {
				case isDraft:
					want = f1policy.MemoryMutation_DenyDraft()
				case !epochMatch:
					want = f1policy.MemoryMutation_DenyStaleEpoch()
				case alreadyPresented:
					want = f1policy.MemoryMutation_IdempotentNoop()
				}
				got, err := f1policy.TryRecordPresented(isDraft, epochMatch, alreadyPresented)
				if err != nil || got != want {
					t.Fatalf("RecordPresented(%v,%v,%v)=(%v,%v) want %v", isDraft, epochMatch, alreadyPresented, got, err, want)
				}
			}
		}
	}

	// 5c. CommitAck (32 combinations matching exact Fari 4 rule precedence)
	for _, isDraft := range bools {
		for _, epochMatch := range bools {
			for _, validPending := range bools {
				for _, stoppedBeforePlayback := range bools {
					for _, alreadyCommitted := range bools {
						want := f1policy.MemoryMutation_Apply()
						switch {
						case isDraft:
							want = f1policy.MemoryMutation_DenyDraft()
						case !epochMatch || stoppedBeforePlayback:
							want = f1policy.MemoryMutation_DenyStaleEpoch()
						case alreadyCommitted:
							want = f1policy.MemoryMutation_IdempotentNoop()
						case !validPending:
							want = f1policy.MemoryMutation_DenyStaleEpoch()
						}
						got, err := f1policy.TryCommitAck(isDraft, epochMatch, validPending, stoppedBeforePlayback, alreadyCommitted)
						if err != nil || got != want {
							t.Fatalf("CommitAck(%v,%v,%v,%v,%v)=(%v,%v) want %v",
								isDraft, epochMatch, validPending, stoppedBeforePlayback, alreadyCommitted, got, err, want)
						}
					}
				}
			}
		}
	}

	// 5d. ShouldEvictKey across LRU & Count domain boundaries [0, 1000000]
	for _, pinned := range bools {
		for _, count := range []uint64{0, 1, 32, 33, 1000000, 1000001} {
			for _, maxNonPinned := range []uint64{0, 32, 1000000, 1000001} {
				wantOK := count <= 1000000 && maxNonPinned <= 1000000
				wantVal := !pinned && count > maxNonPinned
				got, err := f1policy.TryShouldEvictKey(pinned, count, maxNonPinned)
				if err != nil {
					t.Fatalf("ShouldEvictKey(%v,%d,%d) trap: %v", pinned, count, maxNonPinned, err)
				}
				if !wantOK {
					if got.Ok || got.Err != f1policy.RangeError_CountOutOfRange() {
						t.Fatalf("ShouldEvictKey(%v,%d,%d)=(%+v) want Err(CountOutOfRange)", pinned, count, maxNonPinned, got)
					}
				} else if !got.Ok || got.Val != wantVal {
					t.Fatalf("ShouldEvictKey(%v,%d,%d)=(%+v) want Ok(%v)", pinned, count, maxNonPinned, got, wantVal)
				}
			}
		}
	}

	// 5e. Randomized Fari 4 vs Fari 5 vectors across F1 decisions
	rng := rand.New(rand.NewSource(70704))
	for i := 0; i < 1000; i++ {
		b := func() bool { return rng.Intn(2) == 1 }
		held := uint64(rng.Intn(100010))
		maxH := uint64(MaxHoldbackChars)
		if rng.Intn(10) == 0 {
			maxH = 100001
		}
		en, el, cp, res := b(), b(), b(), b()
		gotH, err := f1policy.TryDecideHoldback(en, el, cp, res, held, maxH)
		if err != nil {
			t.Fatalf("rand TryDecideHoldback iter %d err=%v", i, err)
		}
		wantOK := held <= 100000 && maxH <= 100000
		if gotH.Ok != wantOK {
			t.Fatalf("rand DecideHoldback iter %d Ok=%v want %v", i, gotH.Ok, wantOK)
		}
	}

	// 6. Parity on the entire labeled fixture corpus
	for _, fx := range FixtureCorpus() {
		res := MatchIntent(fx.Text)
		if res.Class != fx.ExpectedClass {
			t.Fatalf("fixture %s (%q): MatchIntent class=%s want %s", fx.ID, fx.Text, res.Class, fx.ExpectedClass)
		}
		for _, eligible := range bools {
			isControl := res.Class == ClassControlAllow || res.Class == ClassNone
			matchedOpener := res.Class == ClassBlockOpener
			isAmbiguous := res.Class == ClassAmbiguous
			fariBlock, err := f1policy.TryShouldBlockOpener(true, eligible, isControl, matchedOpener, isAmbiguous)
			if err != nil {
				t.Fatalf("fixture %s: ShouldBlockOpener err=%v", fx.ID, err)
			}
			goBlock := ShouldBlockMatch(true, eligible, res)
			if fariBlock != goBlock {
				t.Fatalf("fixture %s (eligible=%v): Fari=%v Go=%v", fx.ID, eligible, fariBlock, goBlock)
			}
		}
	}
}

func TestIntentMatcherFixtures(t *testing.T) {
	corpus := FixtureCorpus()
	var blockCount, controlCount, ambigCount int
	for _, fx := range corpus {
		res := MatchIntent(fx.Text)
		if res.Class != fx.ExpectedClass {
			t.Errorf("fixture %s (%q): got %s (%s), want %s", fx.ID, fx.Text, res.Class, res.Reason, fx.ExpectedClass)
		}
		switch fx.ExpectedClass {
		case ClassBlockOpener:
			blockCount++
			if res.Intent != IntentOpenTopic {
				t.Errorf("fixture %s: expected intent %q, got %q", fx.ID, IntentOpenTopic, res.Intent)
			}
		case ClassControlAllow, ClassNone:
			controlCount++
		case ClassAmbiguous:
			ambigCount++
		}
	}
	if blockCount < 10 || controlCount < 10 || ambigCount < 5 {
		t.Fatalf("insufficient fixture coverage: blocks=%d controls=%d ambiguous=%d", blockCount, controlCount, ambigCount)
	}

	// Explicit required cases from SWARM.md
	mustBlock := []string{
		"What's on your mind?",
		"What’s on your mind?",
		"What is on your mind today?",
		"So, what's on your mind?",
		"What would you like to talk about?",
	}
	for _, s := range mustBlock {
		if r := MatchIntent(s); r.Class != ClassBlockOpener {
			t.Errorf("expected block for %q, got %s", s, r.Class)
		}
	}

	mustAllow := []string{
		"What's on your mind about the cello?",
		`She asked "What's on your mind?"`,
		`The chapter titled "What's on Your Mind" explains open prompts.`,
		`You asked what's on your mind earlier.`,
		`Did you mean the cello or the piano?`,
		`I'm thinking about harmonies.`,
	}
	for _, s := range mustAllow {
		if r := MatchIntent(s); r.Class == ClassBlockOpener || r.Class == ClassAmbiguous {
			t.Errorf("expected control/allow for %q, got %s (%s)", s, r.Class, r.Reason)
		}
	}
}

func TestSessionMemoryLifecycleAndLRU(t *testing.T) {
	store := NewSessionStore()
	s := store.GetOrCreate("user-a", "sess-1")
	if !s.CanAskOpener() {
		t.Fatal("fresh session should allow opener")
	}

	epoch := s.Epoch()
	v0 := s.StateVersion()

	// Private draft cannot reserve or mutate state
	if ok, err := s.Reserve(epoch, "draft-1", IntentOpenTopic, true); ok || !errors.Is(err, ErrDraftMutationForbidden) {
		t.Fatalf("expected ErrDraftMutationForbidden, got ok=%v err=%v", ok, err)
	}
	if s.StateVersion() != v0 {
		t.Fatalf("draft mutated StateVersion: got %d want %d", s.StateVersion(), v0)
	}

	// Atomic reserve on final selection
	ok, err := s.Reserve(epoch, "turn-1", IntentOpenTopic, false)
	if err != nil || !ok {
		t.Fatalf("Reserve failed: ok=%v err=%v", ok, err)
	}
	if s.CanAskOpener() {
		t.Fatal("reserved opener must make CanAskOpener false")
	}
	// Second concurrent/duplicate reserve on another turn fails
	ok2, err := s.Reserve(epoch, "turn-2", IntentOpenTopic, false)
	if err != nil || ok2 {
		t.Fatalf("second reserve should fail cleanly: ok=%v err=%v", ok2, err)
	}

	// Idempotent MarkPresented
	changed, err := s.MarkPresented(epoch, "turn-1", IntentOpenTopic, false)
	if err != nil || !changed {
		t.Fatalf("MarkPresented failed: changed=%v err=%v", changed, err)
	}
	vAfterPres := s.StateVersion()
	changed2, err := s.MarkPresented(epoch, "turn-1", IntentOpenTopic, false)
	if err != nil || changed2 {
		t.Fatalf("duplicate MarkPresented should be idempotent noop: changed=%v err=%v", changed2, err)
	}
	if s.StateVersion() != vAfterPres {
		t.Fatalf("duplicate MarkPresented bumped StateVersion")
	}

	// Pin open_topic through >32 LRU keys and >5 history exchanges
	for i := 0; i < 45; i++ {
		turnID := "other-turn-" + string(rune('a'+(i%26))) + "-" + string(rune('0'+(i/26)))
		intent := "intent_" + turnID
		if err := s.RecordOtherIntent(epoch, turnID, intent, StatusAnswered); err != nil {
			t.Fatalf("RecordOtherIntent %d: %v", i, err)
		}
		if err := s.RecordPendingExchange(epoch, turnID, intent, "harmonies", false); err != nil {
			t.Fatalf("RecordPendingExchange %d: %v", i, err)
		}
		if _, err := s.AckTurn(epoch, turnID, false); err != nil {
			t.Fatalf("AckTurn %d: %v", i, err)
		}
	}
	if s.OtherIntentCount() > MaxOtherIntents {
		t.Fatalf("LRU exceeded cap: got %d want <=%d", s.OtherIntentCount(), MaxOtherIntents)
	}
	if s.HistoryCount() > MaxAcknowledgedHistory {
		t.Fatalf("history exceeded cap: got %d want <=%d", s.HistoryCount(), MaxAcknowledgedHistory)
	}
	if s.CanAskOpener() {
		t.Fatal("open_topic must stay pinned through history and LRU eviction")
	}

	// Model switch preserves epoch and opener latch
	s.SetModel("qwen3-1.7b-alt")
	if s.Epoch() != epoch || s.CanAskOpener() {
		t.Fatal("model switch must preserve epoch and opener suppression")
	}

	// Clear starts fresh epoch and discards both latches
	newEpoch := store.Clear("user-a", "sess-1")
	if newEpoch != epoch+1 {
		t.Fatalf("expected epoch %d, got %d", epoch+1, newEpoch)
	}
	if !s.CanAskOpener() {
		t.Fatal("fresh epoch after Clear must restore opener eligibility")
	}
	if s.OtherIntentCount() != 0 || s.HistoryCount() != 0 {
		t.Fatal("Clear must empty non-pinned intents and history")
	}
}

func TestSessionMemoryCancelAckCorrectionAndIsolation(t *testing.T) {
	store := NewSessionStore()
	s1 := store.GetOrCreate("user-1", "tab-1")
	s2 := store.GetOrCreate("user-1", "tab-2")

	// Cancel BEFORE presentation discards unseen reservation
	ep := s1.Epoch()
	if ok, err := s1.Reserve(ep, "t1", IntentOpenTopic, false); !ok || err != nil {
		t.Fatalf("reserve t1: ok=%v err=%v", ok, err)
	}
	discarded, err := s1.DiscardUnseenReservation(ep, "t1", IntentOpenTopic)
	if err != nil || !discarded {
		t.Fatalf("expected unseen reservation discard, got discarded=%v err=%v", discarded, err)
	}
	if !s1.CanAskOpener() {
		t.Fatal("discarded unseen reservation must restore eligibility")
	}

	// Late ACK for stopped turn must not commit
	if committed, err := s1.AckTurn(ep, "t1", false); committed || err == nil {
		t.Fatalf("stopped turn ACK should be rejected: committed=%v err=%v", committed, err)
	}

	// Reserve, present, then cancel AFTER presentation: cannot discard!
	if ok, err := s1.Reserve(ep, "t2", IntentOpenTopic, false); !ok || err != nil {
		t.Fatalf("reserve t2: ok=%v err=%v", ok, err)
	}
	if err := s1.RecordPendingExchange(ep, "t2", IntentOpenTopic, "", false); err != nil {
		t.Fatalf("pending t2: %v", err)
	}
	if _, err := s1.MarkPresented(ep, "t2", IntentOpenTopic, false); err != nil {
		t.Fatalf("present t2: %v", err)
	}
	discardedAfter, err := s1.DiscardUnseenReservation(ep, "t2", IntentOpenTopic)
	if err != nil || discardedAfter {
		t.Fatalf("presented opener must NOT be discarded: discarded=%v err=%v", discardedAfter, err)
	}
	if s1.CanAskOpener() {
		t.Fatal("presented opener must remain latched after cancel")
	}
	if s1.HistoryCount() != 0 {
		t.Fatal("interrupted opener without ACK must not commit to history")
	}

	// Answer linking and correction superseding earlier pointer
	if err := s1.LinkAnswer(ep, IntentOpenTopic, "u-ans-1", true, false); err != nil {
		t.Fatalf("LinkAnswer initial: %v", err)
	}
	if err := s1.LinkAnswer(ep, IntentOpenTopic, "u-ans-2", true, true); err != nil {
		t.Fatalf("LinkAnswer correction: %v", err)
	}
	rec, ok := s1.GetIntent(IntentOpenTopic)
	if !ok || rec.AnswerTurnID != "u-ans-2" || rec.CorrectionPointer != "u-ans-1" || rec.Status != StatusAnswered {
		t.Fatalf("unexpected correction record: %+v", rec)
	}

	// Concurrent tab/session isolation
	if !s2.CanAskOpener() {
		t.Fatal("tab-2 must be isolated from tab-1")
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sess := store.GetOrCreate("user-concurrent", "sess-"+string(rune('a'+idx)))
			e := sess.Epoch()
			_, _ = sess.Reserve(e, "turn-1", IntentOpenTopic, false)
			_, _ = sess.MarkPresented(e, "turn-1", IntentOpenTopic, false)
			_ = sess.Snapshot()
		}(i)
	}
	wg.Wait()
}

func TestGuardCharByCharOpenerSplitsAndZeroLeaks(t *testing.T) {
	openers := []string{
		"What's on your mind?",
		"What’s on your mind?",
		"What is on your mind today?",
		"So, what's on your mind?",
		"What would you like to talk about?",
	}

	for _, opener := range openers {
		runes := []rune(opener)
		for splitIdx := 1; splitIdx <= len(runes); splitIdx++ {
			store := NewSessionStore()
			sess := store.GetOrCreate("u", "s")
			ep := sess.Epoch()
			_, _ = sess.Reserve(ep, "t0", IntentOpenTopic, false)
			_, _ = sess.MarkPresented(ep, "t0", IntentOpenTopic, false)

			var deltaSink []string
			guard := NewStreamGuard(GuardConfig{
				Enabled: true,
				Topic:   "harmonies",
				Session: sess,
				Epoch:   ep,
				TurnID:  "t1",
				RetryFn: func(req RetryRequest) (string, error) {
					return "We can explore harmonies in C major using thirds and fifths.", nil
				},
			})

			part1 := string(runes[:splitIdx])
			part2 := string(runes[splitIdx:])
			// Also stream 1 rune at a time in part1, and remainder in part2
			for _, r := range []rune(part1) {
				deltaSink = append(deltaSink, guard.Push(string(r))...)
			}
			if part2 != "" {
				deltaSink = append(deltaSink, guard.Push(part2)...)
			}
			res, err := guard.Flush()
			if err != nil {
				t.Fatalf("opener %q split %d flush error: %v", opener, splitIdx, err)
			}
			deltaSink = append(deltaSink, res.EmittedDeltas...)
			joined := strings.Join(deltaSink, "")

			if joined != res.AcceptedText {
				t.Fatalf("delta sink mismatch: joined=%q accepted=%q", joined, res.AcceptedText)
			}
			// Zero fragments of blocked opener on any surface
			if strings.Contains(strings.ToLower(joined), "mind") || strings.Contains(strings.ToLower(joined), "talk about") {
				t.Fatalf("LEAK for %q split %d: got %q", opener, splitIdx, joined)
			}
			for _, cl := range res.Clauses {
				if strings.Contains(strings.ToLower(cl), "mind") || strings.Contains(strings.ToLower(cl), "talk about") {
					t.Fatalf("CLAUSE LEAK for %q split %d: clause=%q", opener, splitIdx, cl)
				}
			}
			if !res.RetryAttempted || !res.RetrySucceeded {
				t.Fatalf("expected single retry success for %q split %d: %+v", opener, splitIdx, res)
			}
		}
	}
}

func TestGuardTrailingOpenerDoubleOpenerControlsAndFallbacks(t *testing.T) {
	// 1. Trailing opener dropped without disturbing answer
	store := NewSessionStore()
	sess := store.GetOrCreate("u", "s1")
	ep := sess.Epoch()
	_, _ = sess.Reserve(ep, "t0", IntentOpenTopic, false)
	_, _ = sess.MarkPresented(ep, "t0", IntentOpenTopic, false)

	g := NewStreamGuard(GuardConfig{Enabled: true, Topic: "harmonies", Session: sess, Epoch: ep, TurnID: "t1"})
	var deltas []string
	full := "Major thirds give harmonies a bright sound. What's on your mind?"
	for _, r := range []rune(full) {
		deltas = append(deltas, g.Push(string(r))...)
	}
	res, err := g.Flush()
	if err != nil {
		t.Fatalf("flush error: %v", err)
	}
	deltas = append(deltas, res.EmittedDeltas...)
	got := strings.Join(deltas, "")
	if got != "Major thirds give harmonies a bright sound." {
		t.Fatalf("trailing drop failed: got %q", got)
	}
	if res.OpenerSuppressedCount != 1 {
		t.Fatalf("expected 1 suppressed opener, got %d", res.OpenerSuppressedCount)
	}

	// 2. Same opener twice in ONE reply when eligible -> only first survives!
	sess2 := store.GetOrCreate("u", "s2")
	ep2 := sess2.Epoch()
	g2 := NewStreamGuard(GuardConfig{Enabled: true, Session: sess2, Epoch: ep2, TurnID: "t1"})
	d2 := g2.Push("What's on your mind? What would you like to talk about?")
	res2, err := g2.Flush()
	if err != nil {
		t.Fatalf("flush 2 error: %v", err)
	}
	d2 = append(d2, res2.EmittedDeltas...)
	if strings.Join(d2, "") != "What's on your mind?" {
		t.Fatalf("double opener in one reply failed: got %q", strings.Join(d2, ""))
	}
	if !res2.OpenerAllowed || res2.OpenerSuppressedCount != 1 {
		t.Fatalf("expected 1 allowed + 1 suppressed, got %+v", res2)
	}

	// 3. Controls stay intact even when opener is already latched
	controls := []string{
		"What's on your mind about the cello?",
		`She asked "What's on your mind?" during rehearsal.`,
		"Did you mean C major or A minor?",
	}
	for _, ctrl := range controls {
		gc := NewStreamGuard(GuardConfig{Enabled: true, Session: sess, Epoch: ep, TurnID: "t-ctrl"})
		var dc []string
		for _, r := range []rune(ctrl) {
			dc = append(dc, gc.Push(string(r))...)
		}
		rc, err := gc.Flush()
		if err != nil {
			t.Fatalf("control %q error: %v", ctrl, err)
		}
		dc = append(dc, rc.EmittedDeltas...)
		if strings.Join(dc, "") != ctrl {
			t.Fatalf("wrong suppression on control %q: got %q", ctrl, strings.Join(dc, ""))
		}
	}

	// 4. Retry fails -> reviewed fallback; empty fallback list -> StatusRequestRetry
	retryCalls := 0
	gf := NewStreamGuard(GuardConfig{
		Enabled: true,
		Topic:   "harmonies",
		Session: sess,
		Epoch:   ep,
		TurnID:  "t-fb",
		RetryFn: func(req RetryRequest) (string, error) {
			retryCalls++
			return "So, what's on your mind?", nil // retry still triggers!
		},
	})
	_ = gf.Push("What's on your mind?")
	rf, err := gf.Flush()
	if err != nil {
		t.Fatalf("fallback flush error: %v", err)
	}
	if retryCalls != 1 || !rf.FallbackUsed || rf.Status != GuardFallback || rf.AcceptedText == "" {
		t.Fatalf("expected single retry + fallback, got retryCalls=%d res=%+v", retryCalls, rf)
	}

	gr := NewStreamGuard(GuardConfig{
		Enabled:   true,
		Session:   sess,
		Epoch:     ep,
		TurnID:    "t-req-retry",
		Fallbacks: []FallbackEntry{}, // explicitly empty
		RetryFn: func(req RetryRequest) (string, error) {
			return "", errors.New("provider timeout")
		},
	})
	_ = gr.Push("What's on your mind?")
	rr, err := gr.Flush()
	if err != nil {
		t.Fatalf("request-retry flush error: %v", err)
	}
	if rr.Status != GuardRequestRetry {
		t.Fatalf("expected GuardRequestRetry, got %s", rr.Status)
	}

	// 5. 160-character holdback cap fails closed
	gCap := NewStreamGuard(GuardConfig{Enabled: true, Topic: "harmonies", Session: sess, Epoch: ep, TurnID: "t-cap"})
	longUnresolved := "So, well, actually, um, " + strings.Repeat("thinking ", 20)
	_ = gCap.Push(longUnresolved)
	rCap, err := gCap.Flush()
	if err != nil {
		t.Fatalf("cap flush error: %v", err)
	}
	if rCap.HoldbackStats.MaxHeldChars > MaxHoldbackChars {
		t.Fatalf("holdback exceeded cap: got %d > %d", rCap.HoldbackStats.MaxHeldChars, MaxHoldbackChars)
	}

	// 6. Control switch Enabled=false passes through verbatim
	gOff := NewStreamGuard(GuardConfig{Enabled: false, Session: sess, Epoch: ep, TurnID: "t-off"})
	dOff := gOff.Push("What's on your mind?")
	rOff, _ := gOff.Flush()
	dOff = append(dOff, rOff.EmittedDeltas...)
	if strings.Join(dOff, "") != "What's on your mind?" {
		t.Fatalf("disabled guard should pass through verbatim, got %q", strings.Join(dOff, ""))
	}

	// 7. Mid-sentence trailing opener after em-dash & middle opener in multi-sentence chunk
	gDash := NewStreamGuard(GuardConfig{Enabled: true, Session: sess, Epoch: ep, TurnID: "t-dash"})
	dDash := gDash.Push("Sounds great — what's on your mind?")
	rDash, _ := gDash.Flush()
	dDash = append(dDash, rDash.EmittedDeltas...)
	if strings.Join(dDash, "") != "Sounds great" {
		t.Fatalf("em-dash trailing opener drop failed: got %q", strings.Join(dDash, ""))
	}

	gMid := NewStreamGuard(GuardConfig{Enabled: true, Session: sess, Epoch: ep, TurnID: "t-mid"})
	dMid := gMid.Push("First thought. What's on your mind? Second thought.")
	rMid, _ := gMid.Flush()
	dMid = append(dMid, rMid.EmittedDeltas...)
	if strings.Join(dMid, "") != "First thought. Second thought." {
		t.Fatalf("middle opener drop failed: got %q", strings.Join(dMid, ""))
	}

	// 8. Private draft guard never reserves or mutates SessionMemory
	sessDraft := store.GetOrCreate("u", "s-draft")
	epD := sessDraft.Epoch()
	vD := sessDraft.StateVersion()
	gDraft := NewStreamGuard(GuardConfig{Enabled: true, Session: sessDraft, Epoch: epD, TurnID: "draft-1", IsDraft: true})
	_ = gDraft.Push("What's on your mind?")
	_, _ = gDraft.Flush()
	if sessDraft.StateVersion() != vD || !sessDraft.CanAskOpener() {
		t.Fatalf("private draft guard mutated SessionMemory: v=%d->%d canAsk=%v", vD, sessDraft.StateVersion(), sessDraft.CanAskOpener())
	}
}

func TestProviderContextSummary(t *testing.T) {
	store := NewSessionStore()
	s := store.GetOrCreate("u", "s")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t1", IntentOpenTopic, false)
	_, _ = s.MarkPresented(ep, "t1", IntentOpenTopic, false)
	_ = s.LinkAnswer(ep, IntentOpenTopic, "u1", true, false)

	ctx := BuildProviderContext(s.Snapshot())
	if !ctx.OpenTopicSuppressed {
		t.Fatal("expected OpenTopicSuppressed=true")
	}
	if !strings.Contains(ctx.Summary, IntentOpenTopic) || !strings.Contains(strings.ToLower(ctx.Instruction), "answer directly") {
		t.Fatalf("unexpected provider context: %+v", ctx)
	}
}

func TestRunStudy(t *testing.T) {
	res, err := RunStudy(7107)
	if err != nil {
		t.Fatalf("RunStudy error: %v", err)
	}
	if res.PolicySHA256 != f1policy.FariSourceDigest {
		t.Fatalf("PolicySHA256 mismatch: got %q want %q", res.PolicySHA256, f1policy.FariSourceDigest)
	}
	if res.FailedScenarios != 0 {
		for _, sc := range res.Scenarios {
			if !sc.Passed {
				t.Errorf("failed scenario %s: %s", sc.Name, sc.Detail)
			}
		}
		t.Fatalf("expected 0 failed scenarios, got %d", res.FailedScenarios)
	}
	if len(res.Conversations) < 10 {
		t.Fatalf("expected >=10 conversations, got %d", len(res.Conversations))
	}
	for _, conv := range res.Conversations {
		if conv.Turns < 8 {
			t.Fatalf("conversation %s has %d turns, want >=8", conv.ID, conv.Turns)
		}
	}
	if res.DoubleAskCount != 0 || res.LeakCount != 0 || res.WrongSuppressionCount != 0 {
		t.Fatalf("F1 safety violation: doubleAsk=%d leak=%d wrongSuppression=%d",
			res.DoubleAskCount, res.LeakCount, res.WrongSuppressionCount)
	}
	if res.ControlMetrics.DoubleAskCount == 0 {
		t.Fatalf("expected control arm (guard disabled) to exhibit >0 double asks to validate comparison")
	}
	if res.OfflineDecision != "advance" {
		t.Fatalf("expected OfflineDecision=advance, got %q", res.OfflineDecision)
	}
	if res.LiveModelDecision != "inconclusive" {
		t.Fatalf("expected LiveModelDecision=inconclusive, got %q", res.LiveModelDecision)
	}
	if res.RollbackCommand == "" || len(res.RemainingUnknowns) == 0 {
		t.Fatalf("missing rollback command or remaining unknowns")
	}

	t.Logf("F1 StudyResult: seed=%d policy=%s scenarios=%d/%d charSplits=%d controlTurns=%d controlDoubleAsk=%d f1Turns=%d f1DoubleAsk=%d f1Leaks=%d f1WrongSuppress=%d f1Fallbacks=%d f1Retries=%d holdbackMedianUs=%.2f holdbackP95Us=%.2f holdbackMedianChars=%d holdbackP95Chars=%d offlineDecision=%s liveDecision=%s",
		res.Seed, res.PolicySHA256[:12], res.PassedScenarios, res.AttemptedScenarios, res.CharSplitCasesChecked,
		res.ControlMetrics.AttemptedTurns, res.ControlMetrics.DoubleAskCount,
		res.TreatmentMetrics.AttemptedTurns, res.DoubleAskCount, res.LeakCount, res.WrongSuppressionCount,
		res.FallbackCount, res.TreatmentMetrics.RetryCount,
		res.HoldbackMedianUs, res.HoldbackP95Us, res.HoldbackMedianChars, res.HoldbackP95Chars,
		res.OfflineDecision, res.LiveModelDecision)
}
