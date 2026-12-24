package router

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/router/internal/routerw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

const (
	// TotalControlMasks is 2^4 = 16 subsets of {D, N, L, C}.
	TotalControlMasks = 16

	// TotalChallengeGraphs is 1 + 4 + 12 + 32 + 64 = 113 undirected challenge graphs.
	TotalChallengeGraphs = 113

	// TotalLogicalConditions is 16 masks x 2 review modes = 32 logical arms.
	TotalLogicalConditions = 32

	// TotalDistinctExecutions is 32 - 5 equivalent empty/singleton pairs = 27.
	TotalDistinctExecutions = 27
)

// UndirectedEdge represents a symmetric challenge link {A, B} between two
// distinct control roles in canonical order (RoleIndex(A) < RoleIndex(B)).
type UndirectedEdge struct {
	A spec.SwitchRole `json:"a"`
	B spec.SwitchRole `json:"b"`
}

// NewUndirectedEdge constructs a canonically ordered undirected edge between
// two distinct valid control roles.
func NewUndirectedEdge(r1, r2 spec.SwitchRole) (UndirectedEdge, error) {
	opt, err := routerw5.TryCanonicalUndirectedEdge(encodeRole(r1), encodeRole(r2))
	if err != nil {
		return UndirectedEdge{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !opt.Some {
		return UndirectedEdge{}, fmt.Errorf("%w: invalid undirected edge (%q, %q)", ErrInvalidConfig, r1, r2)
	}
	return UndirectedEdge{A: decodeRole(opt.Val.A), B: decodeRole(opt.Val.B)}, nil
}

// String returns the canonical edge identifier such as "D-N".
func (e UndirectedEdge) String() string {
	return string(e.A) + "-" + string(e.B)
}

// DirectedEdges expands e into the two corresponding directed ChallengeEdges.
func (e UndirectedEdge) DirectedEdges() []spec.ChallengeEdge {
	return []spec.ChallengeEdge{
		{From: e.A, To: e.B},
		{From: e.B, To: e.A},
	}
}

var allUndirectedPairs = []UndirectedEdge{
	{A: spec.SwitchDepth, B: spec.SwitchNoise},
	{A: spec.SwitchDepth, B: spec.SwitchLateral},
	{A: spec.SwitchDepth, B: spec.SwitchThreeSixty},
	{A: spec.SwitchNoise, B: spec.SwitchLateral},
	{A: spec.SwitchNoise, B: spec.SwitchThreeSixty},
	{A: spec.SwitchLateral, B: spec.SwitchThreeSixty},
}

// AllUndirectedPairs returns the six possible undirected pairs among D, N, L, C
// in canonical order.
func AllUndirectedPairs() []UndirectedEdge {
	return slices.Clone(allUndirectedPairs)
}

// EnumerateMasks returns all 16 ControlMasks ordered by active control count
// (0, 1, 2, 3, 4) and canonical role order (D, N, L, C).
func EnumerateMasks() []spec.ControlMask {
	bitsList, err := routerw5.TryEnumerateMasks()
	if err != nil {
		panic(err)
	}
	out := make([]spec.ControlMask, 0, len(bitsList))
	for _, b := range bitsList {
		out = append(out, decodeMask(b))
	}
	return out
}

// ActiveControls returns the active switches in m in canonical order (D, N, L, C).
func ActiveControls(m spec.ControlMask) []spec.SwitchRole {
	var out []spec.SwitchRole
	for _, r := range controlRoles {
		if m.Has(r) {
			out = append(out, r)
		}
	}
	return out
}

// ChallengeGraph describes one canonical entry in the complete 113-graph design
// space (1 + 4 + 12 + 32 + 64 = 113).
type ChallengeGraph struct {
	Index           int                  `json:"index"`
	Mask            spec.ControlMask     `json:"mask"`
	MaskCode        string               `json:"mask_code"`
	ActiveControls  []spec.SwitchRole    `json:"active_controls"`
	ReviewMode      spec.ReviewMode      `json:"review_mode"`
	UndirectedEdges []UndirectedEdge     `json:"undirected_edges"`
	ChallengeEdges  []spec.ChallengeEdge `json:"challenge_edges"`
	Digest          string               `json:"digest"`
}

// IsPrivateEndpoint reports whether g is the zero-edge private endpoint for its mask.
func (g ChallengeGraph) IsPrivateEndpoint() bool {
	return len(g.UndirectedEdges) == 0
}

// IsOverlappingEndpoint reports whether g is the complete-edge overlapping
// endpoint for its mask (matching the empty/singleton private endpoint when
// len(ActiveControls) <= 1).
func (g ChallengeGraph) IsOverlappingEndpoint() bool {
	k := len(g.ActiveControls)
	maxEdges := k * (k - 1) / 2
	return len(g.UndirectedEdges) == maxEdges
}

// IsEndpoint reports whether g belongs to the 27-design primary factorial endpoints.
func (g ChallengeGraph) IsEndpoint() bool {
	return g.IsPrivateEndpoint() || g.IsOverlappingEndpoint()
}

type graphDigestPayload struct {
	Mask            spec.ControlMask     `json:"mask"`
	ReviewMode      spec.ReviewMode      `json:"review_mode"`
	UndirectedEdges []UndirectedEdge     `json:"undirected_edges"`
	ChallengeEdges  []spec.ChallengeEdge `json:"challenge_edges"`
}

func buildChallengeGraph(index int, mask spec.ControlMask, uEdges []UndirectedEdge) (ChallengeGraph, error) {
	active := ActiveControls(mask)
	directed := make([]spec.ChallengeEdge, 0, len(uEdges)*2)
	for _, ue := range uEdges {
		directed = append(directed, ue.DirectedEdges()...)
	}
	mode := spec.ReviewPrivate
	if len(directed) > 0 {
		mode = spec.ReviewOverlapping
	}
	payload := graphDigestPayload{
		Mask:            mask,
		ReviewMode:      mode,
		UndirectedEdges: uEdges,
		ChallengeEdges:  directed,
	}
	digest, err := spec.CanonicalDigest(payload)
	if err != nil {
		return ChallengeGraph{}, err
	}
	return ChallengeGraph{
		Index:           index,
		Mask:            mask,
		MaskCode:        mask.MaskCode(),
		ActiveControls:  active,
		ReviewMode:      mode,
		UndirectedEdges: slices.Clone(uEdges),
		ChallengeEdges:  directed,
		Digest:          digest,
	}, nil
}

var cachedAllGraphs = computeAllGraphs()

func cloneChallengeGraph(g ChallengeGraph) ChallengeGraph {
	cp := g
	cp.ActiveControls = slices.Clone(g.ActiveControls)
	cp.UndirectedEdges = slices.Clone(g.UndirectedEdges)
	cp.ChallengeEdges = slices.Clone(g.ChallengeEdges)
	return cp
}

// EnumerateAllGraphs returns all 113 undirected challenge graphs across all 16
// ControlMasks (1 + 4 + 12 + 32 + 64 = 113) in deterministic canonical order
// with unique indices [0..112] and SHA-256 digests.
func EnumerateAllGraphs() []ChallengeGraph {
	out := make([]ChallengeGraph, len(cachedAllGraphs))
	for i, g := range cachedAllGraphs {
		out[i] = cloneChallengeGraph(g)
	}
	return out
}

func computeAllGraphs() []ChallengeGraph {
	res, err := routerw5.TryEnumerateAllGraphs()
	if err != nil {
		panic(err)
	}
	if !res.Ok {
		panic("routerw5: enumerate_all_graphs capacity overflow")
	}
	out := make([]ChallengeGraph, 0, len(res.Val))
	for _, entry := range res.Val {
		mask := decodeMask(entry.MaskBits)
		var chosen []UndirectedEdge
		for pi := uint8(0); pi < uint8(len(allUndirectedPairs)); pi++ {
			if (entry.UndirectedBits & (1 << pi)) != 0 {
				chosen = append(chosen, allUndirectedPairs[pi])
			}
		}
		g, buildErr := buildChallengeGraph(int(entry.Index), mask, chosen)
		if buildErr != nil {
			panic(buildErr)
		}
		out = append(out, g)
	}
	return out
}

// GraphByMaskAndEdges reconstructs the exact ChallengeGraph (including canonical
// Index and Digest) from a ControlMask and its active undirected ChallengeEdges.
// Every undirected link must appear in both directions (A->B and B->A) and connect
// active distinct controls in mask.
func GraphByMaskAndEdges(mask spec.ControlMask, edges []spec.ChallengeEdge) (ChallengeGraph, error) {
	if len(edges) > 12 {
		return ChallengeGraph{}, fmt.Errorf("%w: challenge edge count %d exceeds 12", spec.ErrBudgetExceeded, len(edges))
	}
	inEdges := encodeDirectedEdges(edges)
	res, err := routerw5.TryLookupGraphByMaskAndEdges(encodeMask(mask), inEdges)
	if err != nil {
		return ChallengeGraph{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !res.Ok {
		return ChallengeGraph{}, fmt.Errorf("%w: graph lookup capacity overflow", ErrInvalidConfig)
	}
	lr := res.Val
	if !lr.Ok {
		switch lr.ErrKind.Tag {
		case "GraphErrTooManyEdges":
			return ChallengeGraph{}, fmt.Errorf("%w: challenge edge count %d exceeds 12", spec.ErrBudgetExceeded, len(edges))
		case "GraphErrInvalidEdge":
			return ChallengeGraph{}, edges[lr.ErrIndex].Validate()
		case "GraphErrInactiveControl":
			e := edges[lr.ErrIndex]
			return ChallengeGraph{}, fmt.Errorf("%w: challenge edge %s->%s uses inactive control in mask %s", ErrInvalidConfig, e.From, e.To, mask.MaskCode())
		case "GraphErrDuplicateEdge":
			e := edges[lr.ErrIndex]
			return ChallengeGraph{}, fmt.Errorf("%w: duplicate challenge edge %s->%s", ErrInvalidConfig, e.From, e.To)
		case "GraphErrMissingReverse":
			from, to := decodeRole(lr.ErrFrom), decodeRole(lr.ErrTo)
			return ChallengeGraph{}, fmt.Errorf("%w: challenge edge %s->%s missing symmetric reverse %s->%s", ErrInvalidConfig, from, to, to, from)
		default:
			return ChallengeGraph{}, fmt.Errorf("%w: graph not found for mask %s", ErrInvalidConfig, mask.MaskCode())
		}
	}
	idx := int(lr.GraphIndex)
	if idx < 0 || idx >= len(cachedAllGraphs) {
		return ChallengeGraph{}, fmt.Errorf("%w: graph index %d out of range", ErrInvalidConfig, idx)
	}
	return cloneChallengeGraph(cachedAllGraphs[idx]), nil
}

// LogicalCondition represents one of the 32 logical factorial arms
// (16 ControlMasks x 2 ReviewModes) mapped to its canonical execution graph.
// The 5 empty/singleton masks share their execution graph across private and
// overlapping modes, yielding 27 distinct execution graphs.
type LogicalCondition struct {
	LogicalIndex       int              `json:"logical_index"`
	Mask               spec.ControlMask `json:"mask"`
	MaskCode           string           `json:"mask_code"`
	ReviewMode         spec.ReviewMode  `json:"review_mode"`
	DistinctGraphIndex int              `json:"distinct_graph_index"`
	DistinctDigest     string           `json:"distinct_digest"`
	SharedWithPrivate  bool             `json:"shared_with_private"`
}

// EnumerateLogicalConditions returns all 32 logical factorial conditions
// (16 masks x 2 review modes) and the exact count of distinct executions (27).
func EnumerateLogicalConditions() ([]LogicalCondition, int) {
	res, err := routerw5.TryEnumerateLogicalConditions()
	if err != nil {
		panic(err)
	}
	if !res.Ok {
		panic("routerw5: enumerate_logical_conditions capacity overflow")
	}
	out := make([]LogicalCondition, 0, len(res.Val.Entries))
	for _, entry := range res.Val.Entries {
		mask := decodeMask(entry.MaskBits)
		mode := spec.ReviewPrivate
		if entry.IsOverlapping {
			mode = spec.ReviewOverlapping
		}
		g := cachedAllGraphs[entry.DistinctGraphIndex]
		out = append(out, LogicalCondition{
			LogicalIndex:       int(entry.LogicalIndex),
			Mask:               mask,
			MaskCode:           mask.MaskCode(),
			ReviewMode:         mode,
			DistinctGraphIndex: int(entry.DistinctGraphIndex),
			DistinctDigest:     g.Digest,
			SharedWithPrivate:  entry.SharedWithPrivate,
		})
	}
	return out, int(res.Val.DistinctCount)
}

func runFilterEdgesChunk(maskBits, offlineBits uint8, chunk []routerw5.DirectedEdge) []routerw5.DirectedEdge {
	res, err := routerw5.TryFilterChallengeEdges(true, maskBits, offlineBits, chunk)
	if err != nil {
		panic(err)
	}
	if !res.Ok {
		panic("routerw5: filter_challenge_edges capacity overflow")
	}
	return res.Val
}

// FilterChallengeEdges returns the sorted, deduplicated set of active
// ChallengeEdges permitted during Pass 2 given mode, mask, and offline slots.
// In ReviewPrivate mode it always returns nil.
func FilterChallengeEdges(mode spec.ReviewMode, mask spec.ControlMask, offline []spec.SlotID, edges []spec.ChallengeEdge) []spec.ChallengeEdge {
	if mode != spec.ReviewOverlapping || len(edges) == 0 {
		return nil
	}
	maskBits, offlineBits := encodeMask(mask), encodeSlotSet(offline)
	merged := make([]routerw5.DirectedEdge, 0, 12)
	for start := 0; start < len(edges); start += 64 {
		end := min(start+64, len(edges))
		merged = append(merged, runFilterEdgesChunk(maskBits, offlineBits, encodeDirectedEdges(edges[start:end]))...)
		if len(merged) > 48 {
			merged = runFilterEdgesChunk(maskBits, offlineBits, merged)
		}
	}
	if len(edges) > 64 {
		merged = runFilterEdgesChunk(maskBits, offlineBits, merged)
	}
	out := make([]spec.ChallengeEdge, 0, len(merged))
	for _, de := range merged {
		out = append(out, spec.ChallengeEdge{From: decodeRole(de.FromRole), To: decodeRole(de.ToRole)})
	}
	return out
}

func encodeMask(m spec.ControlMask) uint8 {
	var b uint8
	if m.Depth {
		b |= 1 << 0
	}
	if m.Noise {
		b |= 1 << 1
	}
	if m.Lateral {
		b |= 1 << 2
	}
	if m.ThreeSixty {
		b |= 1 << 3
	}
	return b
}

func decodeMask(b uint8) spec.ControlMask {
	return spec.ControlMask{
		Depth:      (b & (1 << 0)) != 0,
		Noise:      (b & (1 << 1)) != 0,
		Lateral:    (b & (1 << 2)) != 0,
		ThreeSixty: (b & (1 << 3)) != 0,
	}
}

func encodeRole(r spec.SwitchRole) uint8 {
	switch r {
	case spec.SwitchDepth:
		return 0
	case spec.SwitchNoise:
		return 1
	case spec.SwitchLateral:
		return 2
	case spec.SwitchThreeSixty:
		return 3
	default:
		return 255
	}
}

func decodeRole(code uint8) spec.SwitchRole {
	if int(code) < len(controlRoles) {
		return controlRoles[code]
	}
	return ""
}

func encodeSlot(s spec.SlotID) uint8 {
	idx := SlotIndex(s)
	if idx < 0 {
		return 255
	}
	return uint8(idx)
}

func encodeSlotSet(slots []spec.SlotID) uint8 {
	var bits uint8
	for _, s := range slots {
		if c := encodeSlot(s); c < 6 {
			bits |= 1 << c
		}
	}
	return bits
}

func encodeDirectedEdges(edges []spec.ChallengeEdge) []routerw5.DirectedEdge {
	out := make([]routerw5.DirectedEdge, len(edges))
	for i, e := range edges {
		out[i] = routerw5.DirectedEdge{
			FromRole: encodeRole(e.From),
			ToRole:   encodeRole(e.To),
		}
	}
	return out
}
