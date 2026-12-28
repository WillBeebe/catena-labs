package runner

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// FixtureResponse defines a pre-authored offline playback response for FakeTransport.
type FixtureResponse struct {
	RawSubmission      []byte
	Proofs             []wire.Proof
	Termination        string
	Cost               wire.CostRecord
	RequestedRef       string
	ResolvedRef        string
	ObservedModelChain []string
	Fault              error
}

// TransportRecord logs one invocation received by FakeTransport.
type TransportRecord struct {
	ItemKey     string
	PacketSHA   string
	LimitID     string
	Termination string
	Cancelled   bool
}

// FakeTransport is a strictly offline wire.Runner implementation that plays back
// pre-authored fixtures with zero network or provider traffic.
type FakeTransport struct {
	mu           sync.Mutex
	byItemKey    map[string]FixtureResponse
	byPacketSHA  map[string]FixtureResponse
	hook         func(ctx context.Context, pkt wire.Packet, lim wire.Limit) (FixtureResponse, error)
	nowNS        func() int64
	records      []TransportRecord
	providerHits int64
}

// Compile-time interface check.
var _ wire.Runner = (*FakeTransport)(nil)

// NewFakeTransport constructs an empty offline FakeTransport.
func NewFakeTransport() *FakeTransport {
	return &FakeTransport{
		byItemKey:   make(map[string]FixtureResponse),
		byPacketSHA: make(map[string]FixtureResponse),
		nowNS:       func() int64 { return 1_000_000 },
	}
}

// SetClock injects a deterministic nanosecond clock for StartNS/EndNS.
func (t *FakeTransport) SetClock(fn func() int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if fn != nil {
		t.nowNS = fn
	}
}

// SetHook installs an optional deterministic playback hook (used for
// cancellation or fault-injection tests).
func (t *FakeTransport) SetHook(fn func(ctx context.Context, pkt wire.Packet, lim wire.Limit) (FixtureResponse, error)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hook = fn
}

// RegisterByItemKey registers a pre-authored fixture response keyed by Packet.ItemKey.
func (t *FakeTransport) RegisterByItemKey(itemKey string, resp FixtureResponse) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.byItemKey[itemKey] = cloneFixtureResponse(resp)
}

// RegisterByPacketSHA registers a pre-authored fixture response keyed by canonical Packet SHA-256.
func (t *FakeTransport) RegisterByPacketSHA(packetSHA string, resp FixtureResponse) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.byPacketSHA[packetSHA] = cloneFixtureResponse(resp)
}

// CallCount returns the total number of Run invocations observed by this transport.
func (t *FakeTransport) CallCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.records)
}

// ProviderCalls always returns 0 for the offline FakeTransport.
func (t *FakeTransport) ProviderCalls() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.providerHits
}

// Records returns a snapshot copy of all recorded transport invocations.
func (t *FakeTransport) Records() []TransportRecord {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.records)
}

// Run executes a single offline fixture playback for pkt under lim.
func (t *FakeTransport) Run(ctx context.Context, pkt wire.Packet, lim wire.Limit) (wire.Execution, error) {
	pktSHA, err := wire.CanonicalSHA256(pkt)
	if err != nil {
		return wire.Execution{}, fmt.Errorf("runner: canonicalize packet: %w", err)
	}

	t.mu.Lock()
	clock := t.nowNS
	hook := t.hook
	resp, ok := t.byPacketSHA[pktSHA]
	if !ok {
		resp, ok = t.byItemKey[pkt.ItemKey]
	}
	t.mu.Unlock()

	startNS := clock()

	// Check cancellation before playback.
	if err := ctx.Err(); err != nil {
		endNS := clock()
		if endNS < startNS {
			endNS = startNS
		}
		t.record(TransportRecord{
			ItemKey:     pkt.ItemKey,
			PacketSHA:   pktSHA,
			LimitID:     lim.ID,
			Termination: wire.TermCancelled,
			Cancelled:   true,
		})
		return wire.Execution{
			Termination:        wire.TermCancelled,
			Proofs:             []wire.Proof{},
			ObservedModelChain: []string{},
			Cost:               zeroCost(),
			StartNS:            startNS,
			EndNS:              endNS,
		}, fmt.Errorf("%w: %v", ErrCancelled, err)
	}

	if hook != nil {
		var hookErr error
		resp, hookErr = hook(ctx, pkt, lim)
		if hookErr != nil {
			endNS := clock()
			if endNS < startNS {
				endNS = startNS
			}
			term := resp.Termination
			if term == "" {
				if ctx.Err() != nil {
					term = wire.TermCancelled
				} else {
					term = wire.TermProviderFailure
				}
			}
			t.record(TransportRecord{
				ItemKey:     pkt.ItemKey,
				PacketSHA:   pktSHA,
				LimitID:     lim.ID,
				Termination: term,
				Cancelled:   term == wire.TermCancelled,
			})
			return wire.Execution{
				Termination:        term,
				Proofs:             nonNilProofs(resp.Proofs),
				RequestedRef:       resp.RequestedRef,
				ResolvedRef:        resp.ResolvedRef,
				ObservedModelChain: nonNilStrings(resp.ObservedModelChain),
				Cost:               normalizeCost(resp.Cost),
				StartNS:            startNS,
				EndNS:              endNS,
			}, hookErr
		}
		ok = true
	}

	if !ok {
		endNS := clock()
		if endNS < startNS {
			endNS = startNS
		}
		t.record(TransportRecord{
			ItemKey:     pkt.ItemKey,
			PacketSHA:   pktSHA,
			LimitID:     lim.ID,
			Termination: wire.TermProviderFailure,
		})
		return wire.Execution{
			Termination:        wire.TermProviderFailure,
			Proofs:             []wire.Proof{},
			ObservedModelChain: []string{},
			Cost:               zeroCost(),
			StartNS:            startNS,
			EndNS:              endNS,
		}, fmt.Errorf("%w: item_key=%q packet_sha=%s", ErrMissingFixture, pkt.ItemKey, pktSHA)
	}

	// Re-check cancellation after lookup/hook.
	if err := ctx.Err(); err != nil {
		endNS := clock()
		if endNS < startNS {
			endNS = startNS
		}
		t.record(TransportRecord{
			ItemKey:     pkt.ItemKey,
			PacketSHA:   pktSHA,
			LimitID:     lim.ID,
			Termination: wire.TermCancelled,
			Cancelled:   true,
		})
		return wire.Execution{
			Termination:        wire.TermCancelled,
			Proofs:             []wire.Proof{},
			ObservedModelChain: []string{},
			Cost:               zeroCost(),
			StartNS:            startNS,
			EndNS:              endNS,
		}, fmt.Errorf("%w: %v", ErrCancelled, err)
	}

	endNS := clock()
	if endNS < startNS {
		endNS = startNS
	}

	term := resp.Termination
	if term == "" {
		term = wire.TermCompleted
	}
	mixed := false

	// Enforce identity-chain stability on completed responses.
	if term == wire.TermCompleted {
		idAssess := AnalyzeIdentityChain(resp.RequestedRef, resp.ResolvedRef, resp.ObservedModelChain)
		if idAssess.IdentityUnknown {
			term = wire.TermIdentityUnknown
		} else if idAssess.Mixed {
			term = wire.TermMixed
			mixed = true
		}
	} else if IsMixedChain(resp.ObservedModelChain) {
		mixed = true
	}

	t.record(TransportRecord{
		ItemKey:     pkt.ItemKey,
		PacketSHA:   pktSHA,
		LimitID:     lim.ID,
		Termination: term,
		Cancelled:   term == wire.TermCancelled,
	})

	exec := wire.Execution{
		RawSubmission:      slices.Clone(resp.RawSubmission),
		Proofs:             nonNilProofs(resp.Proofs),
		Termination:        term,
		Cost:               normalizeCost(resp.Cost),
		RequestedRef:       resp.RequestedRef,
		ResolvedRef:        resp.ResolvedRef,
		ObservedModelChain: nonNilStrings(resp.ObservedModelChain),
		Mixed:              mixed,
		StartNS:            startNS,
		EndNS:              endNS,
	}
	return exec, resp.Fault
}

func (t *FakeTransport) record(rec TransportRecord) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.records = append(t.records, rec)
}

func cloneFixtureResponse(r FixtureResponse) FixtureResponse {
	cp := r
	cp.RawSubmission = slices.Clone(r.RawSubmission)
	cp.Proofs = nonNilProofs(r.Proofs)
	cp.ObservedModelChain = nonNilStrings(r.ObservedModelChain)
	cp.Cost = normalizeCost(r.Cost)
	return cp
}

func nonNilProofs(in []wire.Proof) []wire.Proof {
	if in == nil {
		return []wire.Proof{}
	}
	return slices.Clone(in)
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return slices.Clone(in)
}

func zeroCost() wire.CostRecord {
	return wire.CostRecord{
		NativeUnits: map[string]int64{},
	}
}

func normalizeCost(c wire.CostRecord) wire.CostRecord {
	cp := c
	if c.NativeUnits == nil {
		cp.NativeUnits = map[string]int64{}
	} else {
		cp.NativeUnits = maps.Clone(c.NativeUnits)
	}
	if c.InputTokens != nil {
		v := *c.InputTokens
		cp.InputTokens = &v
	}
	if c.CachedTokens != nil {
		v := *c.CachedTokens
		cp.CachedTokens = &v
	}
	if c.OutputTokens != nil {
		v := *c.OutputTokens
		cp.OutputTokens = &v
	}
	if c.WTU != nil {
		v := *c.WTU
		cp.WTU = &v
	}
	return cp
}
