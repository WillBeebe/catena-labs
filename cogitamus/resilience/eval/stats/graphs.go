package stats

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/eval/stats/internal/statsw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

const (
	// TotalDesignCount is the total number of undirected challenge graphs across
	// all 16 control masks (1 + 4 + 12 + 32 + 64 = 113).
	TotalDesignCount = 113

	// LogicalConditionCount is the crossed (16 masks x 2 review modes) total.
	LogicalConditionCount = 32

	// DistinctEndpointCount is the deduplicated endpoint count (32 minus the 5
	// zero-edge private/overlapping equivalent masks none, D, N, L, C).
	DistinctEndpointCount = 27
)

// UndirectedEdge represents a bidirectional consultation pair {A, B} in
// canonical switch order (A < B in [D, N, L, C]).
type UndirectedEdge struct {
	A spec.SwitchRole `json:"a"`
	B spec.SwitchRole `json:"b"`
}

// Code returns a compact ASCII identifier such as "D-C".
func (e UndirectedEdge) Code() string {
	return string(e.A) + "-" + string(e.B)
}

// Directed returns both symmetric directed ChallengeEdges for e.
func (e UndirectedEdge) Directed() [2]spec.ChallengeEdge {
	return [2]spec.ChallengeEdge{
		{From: e.A, To: e.B},
		{From: e.B, To: e.A},
	}
}

var canonicalPairs = [6]UndirectedEdge{
	{A: spec.SwitchDepth, B: spec.SwitchNoise},
	{A: spec.SwitchDepth, B: spec.SwitchLateral},
	{A: spec.SwitchDepth, B: spec.SwitchThreeSixty},
	{A: spec.SwitchNoise, B: spec.SwitchLateral},
	{A: spec.SwitchNoise, B: spec.SwitchThreeSixty},
	{A: spec.SwitchLateral, B: spec.SwitchThreeSixty},
}

// AllPossiblePairs returns all 6 unordered pairs of {D, N, L, C} in canonical
// order: DN, DL, DC, NL, NC, LC.
func AllPossiblePairs() [6]UndirectedEdge {
	return canonicalPairs
}

// ChallengeGraph represents one canonical undirected challenge design over a
// ControlMask and its active symmetric ChallengeEdges.
type ChallengeGraph struct {
	DesignID          string               `json:"design_id"`
	Mask              spec.ControlMask     `json:"mask"`
	MaskCode          string               `json:"mask_code"`
	ActiveCount       int                  `json:"active_count"`
	PossiblePairs     int                  `json:"possible_pairs"`
	EdgeCount         int                  `json:"edge_count"`
	EdgeBitmask       uint8                `json:"edge_bitmask"`
	UndirectedEdges   []UndirectedEdge     `json:"undirected_edges"`
	ChallengeEdges    []spec.ChallengeEdge `json:"challenge_edges"`
	ReviewMode        spec.ReviewMode      `json:"review_mode"`
	IsPrivateEndpoint bool                 `json:"is_private_endpoint"`
	IsOverlapEndpoint bool                 `json:"is_overlap_endpoint"`
	IsEndpoint        bool                 `json:"is_endpoint"`
	CanonicalDigest   string               `json:"canonical_digest"`
}

func graphFromSpec(gs statsw5.ChallengeGraphSpec) ChallengeGraph {
	mask := maskFromW5(gs.Mask)
	undirected := make([]UndirectedEdge, 0, len(gs.PairIndices))
	directed := make([]spec.ChallengeEdge, 0, len(gs.PairIndices)*2)
	for _, pidx := range gs.PairIndices {
		pair := canonicalPairs[pidx]
		undirected = append(undirected, pair)
		d := pair.Directed()
		directed = append(directed, d[0], d[1])
	}

	type canonicalPayload struct {
		Mask  spec.ControlMask     `json:"mask"`
		Edges []spec.ChallengeEdge `json:"edges"`
	}
	raw, err := json.Marshal(canonicalPayload{Mask: mask, Edges: directed})
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(raw)

	return ChallengeGraph{
		DesignID:          gs.DesignId,
		Mask:              mask,
		MaskCode:          gs.MaskCode,
		ActiveCount:       int(gs.ActiveCount),
		PossiblePairs:     int(gs.PossiblePairs),
		EdgeCount:         int(gs.EdgeCount),
		EdgeBitmask:       gs.EdgeBitmask,
		UndirectedEdges:   undirected,
		ChallengeEdges:    directed,
		ReviewMode:        spec.ReviewMode(gs.ReviewMode),
		IsPrivateEndpoint: gs.IsPrivateEndpoint,
		IsOverlapEndpoint: gs.IsOverlapEndpoint,
		IsEndpoint:        gs.IsEndpoint,
		CanonicalDigest:   hex.EncodeToString(sum[:]),
	}
}

// ReproduceGraph validates (mask, edges) as a symmetric undirected consultation
// graph and reproduces its canonical ChallengeGraph regardless of input order.
func ReproduceGraph(mask spec.ControlMask, edges []spec.ChallengeEdge) (ChallengeGraph, error) {
	if len(edges) > 12 {
		return ChallengeGraph{}, fmt.Errorf("%w: challenge edge count %d exceeds 12", spec.ErrBudgetExceeded, len(edges))
	}
	inEdges := make([]statsw5.DirectedEdgeInput, len(edges))
	for i, edge := range edges {
		if err := edge.Validate(); err != nil {
			return ChallengeGraph{}, err
		}
		if !utf8.ValidString(string(edge.From)) || len(edge.From) > 16 || !utf8.ValidString(string(edge.To)) || len(edge.To) > 16 {
			return ChallengeGraph{}, fmt.Errorf("%w: invalid switch role in edge", spec.ErrInvalidContract)
		}
		inEdges[i] = statsw5.DirectedEdgeInput{
			FromRole: string(edge.From),
			ToRole:   string(edge.To),
		}
	}
	res, err := statsw5.TryReproduceGraphSpec(int64(MaskIndex(mask)), inEdges, false)
	if err != nil {
		return ChallengeGraph{}, fmt.Errorf("%w: %v", spec.ErrInvalidContract, err)
	}
	if !res.Ok {
		return ChallengeGraph{}, mapStatsError(res.Err)
	}
	return graphFromSpec(res.Val), nil
}

// EligiblePairIndices returns the canonical pair indices (subset of 0..5) whose
// both endpoints are active in mask.
func EligiblePairIndices(mask spec.ControlMask) []int {
	res, err := statsw5.TryEligiblePairIndices(int64(MaskIndex(mask)))
	if err != nil || !res.Ok {
		return nil
	}
	if len(res.Val) == 0 {
		return nil
	}
	out := make([]int, len(res.Val))
	for i, v := range res.Val {
		out[i] = int(v)
	}
	return out
}

// Enumerate113Graphs deterministically enumerates all 113 undirected challenge
// graphs across all 16 control masks (1 + 4 + 12 + 32 + 64 = 113).
func Enumerate113Graphs() []ChallengeGraph {
	res, err := statsw5.TryEnumerate113GraphSpecs()
	if err != nil {
		panic(err)
	}
	if !res.Ok {
		panic(mapStatsError(res.Err))
	}
	graphs := make([]ChallengeGraph, len(res.Val))
	for i, gs := range res.Val {
		graphs[i] = graphFromSpec(gs)
	}
	return graphs
}

// GraphCountsByOrder returns counts of designs grouped by active control count
// 0..4 (expected [1, 4, 12, 32, 64] for all 113 graphs).
func GraphCountsByOrder(graphs []ChallengeGraph) [5]int {
	var counts [5]int
	if len(graphs) <= 256 {
		ac := make([]int64, len(graphs))
		for i, g := range graphs {
			ac[i] = int64(g.ActiveCount)
		}
		res, err := statsw5.TryGraphCountsByOrder(ac, false)
		if err != nil {
			panic(err)
		}
		if !res.Ok {
			panic(mapStatsError(res.Err))
		}
		for i := range 5 {
			counts[i] = int(res.Val[i])
		}
		return counts
	}
	for _, g := range graphs {
		if g.ActiveCount >= 0 && g.ActiveCount <= 4 {
			counts[g.ActiveCount]++
		}
	}
	return counts
}

// LogicalCondition maps one of the 32 (ControlMask x ReviewMode) factorial
// arms to its canonical ChallengeGraph execution.
type LogicalCondition struct {
	Mask            spec.ControlMask `json:"mask"`
	MaskCode        string           `json:"mask_code"`
	ReviewMode      spec.ReviewMode  `json:"review_mode"`
	ExecutionKey    string           `json:"execution_key"`
	CanonicalDigest string           `json:"canonical_digest"`
	SharedExecution bool             `json:"shared_execution"`
	Graph           ChallengeGraph   `json:"graph"`
}

// CollapsedMaskPair records a mask whose private and overlapping logical
// conditions share a single identical execution (none, D, N, L, C).
type CollapsedMaskPair struct {
	Mask         spec.ControlMask `json:"mask"`
	MaskCode     string           `json:"mask_code"`
	ExecutionKey string           `json:"execution_key"`
}

// LogicalCollapseReport summarizes the 32 logical -> 27 distinct collapse and
// verifies every distinct endpoint is contained in the 113 enumerated graphs.
type LogicalCollapseReport struct {
	Conditions         []LogicalCondition  `json:"conditions"`
	DistinctExecutions []ChallengeGraph    `json:"distinct_executions"`
	CollapsedPairs     []CollapsedMaskPair `json:"collapsed_pairs"`
	LogicalCount       int                 `json:"logical_count"`
	DistinctCount      int                 `json:"distinct_count"`
	AllIn113           bool                `json:"all_in_113"`
}

// EvaluateLogicalCollapse enumerates all 32 (ControlMask x ReviewMode)
// logical conditions, deduplicates the 5 zero-edge pairs (none, D, N, L, C)
// into 27 distinct executions, and verifies membership in the 113 graphs.
func EvaluateLogicalCollapse() (LogicalCollapseReport, error) {
	res, err := statsw5.TryEvaluateLogicalCollapseSpecs()
	if err != nil {
		return LogicalCollapseReport{}, fmt.Errorf("%w: %v", spec.ErrInvalidContract, err)
	}
	if !res.Ok {
		return LogicalCollapseReport{}, mapStatsError(res.Err)
	}
	t := res.Val
	conditions := make([]LogicalCondition, len(t.F0))
	for i, c := range t.F0 {
		g := graphFromSpec(c.Graph)
		conditions[i] = LogicalCondition{
			Mask:            maskFromW5(c.Mask),
			MaskCode:        c.MaskCode,
			ReviewMode:      spec.ReviewMode(c.ReviewMode),
			ExecutionKey:    c.ExecutionKey,
			CanonicalDigest: g.CanonicalDigest,
			SharedExecution: c.SharedExecution,
			Graph:           g,
		}
	}
	distinct := make([]ChallengeGraph, len(t.F1))
	for i, gs := range t.F1 {
		distinct[i] = graphFromSpec(gs)
	}
	collapsed := make([]CollapsedMaskPair, len(t.F2))
	for i, cp := range t.F2 {
		collapsed[i] = CollapsedMaskPair{
			Mask:         maskFromW5(cp.Mask),
			MaskCode:     cp.MaskCode,
			ExecutionKey: cp.ExecutionKey,
		}
	}
	return LogicalCollapseReport{
		Conditions:         conditions,
		DistinctExecutions: distinct,
		CollapsedPairs:     collapsed,
		LogicalCount:       len(conditions),
		DistinctCount:      len(distinct),
		AllIn113:           t.F3,
	}, nil
}

// EdgeAdditionContrast pairs a design without edge e against the identical
// mask design with edge e added, grouped by PriorEdgeCount (protocol.md §2).
type EdgeAdditionContrast struct {
	Mask           spec.ControlMask `json:"mask"`
	AddedEdge      UndirectedEdge   `json:"added_edge"`
	PriorEdgeCount int              `json:"prior_edge_count"`
	WithoutEdgeID  string           `json:"without_edge_id"`
	WithEdgeID     string           `json:"with_edge_id"`
}

// EnumerateEdgeAdditions returns all single-edge addition pairs (G, G + e)
// across the 113 enumerated designs, sorted deterministically by prior edge
// count, mask, and added edge.
func EnumerateEdgeAdditions() []EdgeAdditionContrast {
	res, err := statsw5.TryEnumerateEdgeAdditionSpecs()
	if err != nil {
		panic(err)
	}
	if !res.Ok {
		panic(mapStatsError(res.Err))
	}
	out := make([]EdgeAdditionContrast, len(res.Val))
	for i, item := range res.Val {
		out[i] = EdgeAdditionContrast{
			Mask:           maskFromW5(item.Mask),
			AddedEdge:      canonicalPairs[item.AddedPairIndex],
			PriorEdgeCount: int(item.PriorEdgeCount),
			WithoutEdgeID:  item.WithoutEdgeId,
			WithEdgeID:     item.WithEdgeId,
		}
	}
	return out
}

// ProtocolMatrixSummary records the scheduled condition counts from protocol.md.
type ProtocolMatrixSummary struct {
	CountsByActiveControls      [5]int `json:"counts_by_active_controls"`
	TotalDesigns                int    `json:"total_designs"`
	LogicalConditions           int    `json:"logical_conditions"`
	DistinctEndpoints           int    `json:"distinct_endpoints"`
	NoiseRegimes                int    `json:"noise_regimes"`
	OutageSubsets6Slot          int    `json:"outage_subsets_6_slot"`
	ScheduledConditionsPerWorld int    `json:"scheduled_conditions_per_world"`
	CrossedTraces21Logical      int    `json:"crossed_traces_21_logical"`
	CrossedTraces21Distinct     int    `json:"crossed_traces_21_distinct"`
}

// ComputeProtocolMatrixSummary computes and cross-checks the protocol.md
// experimental matrix counts from the live enumerators.
func ComputeProtocolMatrixSummary() (ProtocolMatrixSummary, error) {
	res, err := statsw5.TryComputeProtocolMatrixSummary()
	if err != nil {
		return ProtocolMatrixSummary{}, fmt.Errorf("%w: %v", spec.ErrInvalidContract, err)
	}
	if !res.Ok {
		return ProtocolMatrixSummary{}, mapStatsError(res.Err)
	}
	v := res.Val
	var counts [5]int
	for i := range 5 {
		counts[i] = int(v.CountsByActive[i])
	}
	return ProtocolMatrixSummary{
		CountsByActiveControls:      counts,
		TotalDesigns:                int(v.TotalDesigns),
		LogicalConditions:           int(v.LogicalConditions),
		DistinctEndpoints:           int(v.DistinctEndpoints),
		NoiseRegimes:                int(v.NoiseRegimes),
		OutageSubsets6Slot:          int(v.OutageSubsets6Slot),
		ScheduledConditionsPerWorld: int(v.ScheduledConditionsPerWorld),
		CrossedTraces21Logical:      int(v.CrossedTraces21Logical),
		CrossedTraces21Distinct:     int(v.CrossedTraces21Distinct),
	}, nil
}
