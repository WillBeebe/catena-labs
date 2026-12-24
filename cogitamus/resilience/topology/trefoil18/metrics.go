package trefoil18

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/topology/trefoil18/internal/trefoil18w5"
)

const maxFariTrefoilEdges = 153

// TraversalResult holds the component structure found by a single graph traversal
// over a subset of alive vertices.
type TraversalResult struct {
	Algorithm      string  `json:"algorithm"`
	SurvivingCount int     `json:"surviving_count"`
	Connected      bool    `json:"connected"`
	ComponentCount int     `json:"component_count"`
	ComponentSizes []int   `json:"component_sizes"`
	ComponentOf    [18]int `json:"-"`
}

// StructuralInvariants summarizes all graph properties recomputed directly from
// a Graph's edge list.
type StructuralInvariants struct {
	GraphName              string      `json:"graph_name"`
	GraphKind              string      `json:"graph_kind"`
	GraphDigest            string      `json:"graph_digest"`
	VertexCount            int         `json:"vertex_count"`
	EdgeCount              int         `json:"edge_count"`
	SelfLoopCount          int         `json:"self_loop_count"`
	MultiEdgeCount         int         `json:"multi_edge_count"`
	Degrees                []int       `json:"degrees"`
	MinDegree              int         `json:"min_degree"`
	MaxDegree              int         `json:"max_degree"`
	MeanDegree             float64     `json:"mean_degree"`
	IsRegular              bool        `json:"is_regular"`
	RegularDegree          int         `json:"regular_degree"`
	TriangleCount          int         `json:"triangle_count"`
	Connected              bool        `json:"connected"`
	ComponentCount         int         `json:"component_count"`
	ComponentSizes         []int       `json:"component_sizes"`
	Diameter               int         `json:"diameter"`
	Radius                 int         `json:"radius"`
	Eccentricities         []int       `json:"eccentricities"`
	ReachablePairs         int         `json:"reachable_pairs"`
	TotalPairs             int         `json:"total_pairs"`
	AvgShortestPath        float64     `json:"avg_shortest_path"`
	DistanceHistogram      map[int]int `json:"distance_histogram"`
	BetweennessLoad        []float64   `json:"betweenness_load"`
	BetweennessNorm        []float64   `json:"betweenness_norm"`
	MaxBetweennessVertex   int         `json:"max_betweenness_vertex"`
	MaxBetweennessLoad     float64     `json:"max_betweenness_load"`
	BridgeCount            int         `json:"bridge_count"`
	ArticulationPointCount int         `json:"articulation_point_count"`
	ExactKappa             int         `json:"exact_kappa"`
	MinimalCutVertices     []int       `json:"minimal_cut_vertices"`
}

func adjListToMasks(adj *[TrefoilVertexCount][]int) []uint64 {
	masks := make([]uint64, TrefoilVertexCount)
	for u := range TrefoilVertexCount {
		var m uint64
		for _, v := range adj[u] {
			if v >= 0 && v < TrefoilVertexCount {
				m |= uint64(1) << uint(v)
			}
		}
		masks[u] = m
	}
	return masks
}

func aliveArrayToMask(alive [TrefoilVertexCount]bool) uint64 {
	var mask uint64
	for i := range TrefoilVertexCount {
		if alive[i] {
			mask |= uint64(1) << uint(i)
		}
	}
	return mask
}

func vec18IntToArray(v trefoil18w5.Vec18Int) [TrefoilVertexCount]int {
	return [TrefoilVertexCount]int{
		int(v.V0), int(v.V1), int(v.V2), int(v.V3), int(v.V4), int(v.V5),
		int(v.V6), int(v.V7), int(v.V8), int(v.V9), int(v.V10), int(v.V11),
		int(v.V12), int(v.V13), int(v.V14), int(v.V15), int(v.V16), int(v.V17),
	}
}

func arrayToVec18Int(a [TrefoilVertexCount]int) trefoil18w5.Vec18Int {
	return trefoil18w5.Vec18Int{
		V0: int64(a[0]), V1: int64(a[1]), V2: int64(a[2]), V3: int64(a[3]), V4: int64(a[4]), V5: int64(a[5]),
		V6: int64(a[6]), V7: int64(a[7]), V8: int64(a[8]), V9: int64(a[9]), V10: int64(a[10]), V11: int64(a[11]),
		V12: int64(a[12]), V13: int64(a[13]), V14: int64(a[14]), V15: int64(a[15]), V16: int64(a[16]), V17: int64(a[17]),
	}
}

func vec18FloatToArray(v trefoil18w5.Vec18Float) [TrefoilVertexCount]float64 {
	return [TrefoilVertexCount]float64{
		v.V0, v.V1, v.V2, v.V3, v.V4, v.V5,
		v.V6, v.V7, v.V8, v.V9, v.V10, v.V11,
		v.V12, v.V13, v.V14, v.V15, v.V16, v.V17,
	}
}

func traversalFromCore(algo string, core trefoil18w5.TraversalCore) TraversalResult {
	var sizes []int
	if core.CompCount > 0 {
		arr := vec18IntToArray(core.CompSizes)
		sizes = make([]int, int(core.CompCount))
		for i := range sizes {
			sizes[i] = arr[i]
		}
	}
	return TraversalResult{
		Algorithm:      algo,
		SurvivingCount: int(core.SurvivingCount),
		Connected:      core.Connected,
		ComponentCount: int(core.CompCount),
		ComponentSizes: sizes,
		ComponentOf:    vec18IntToArray(core.CompOf),
	}
}

func traversalToCore(r TraversalResult) (trefoil18w5.TraversalCore, error) {
	if len(r.ComponentSizes) > TrefoilVertexCount || r.ComponentCount < 0 || r.ComponentCount > TrefoilVertexCount {
		return trefoil18w5.TraversalCore{}, fmt.Errorf("%w: invalid component count %d (sizes len %d)", ErrTraversalMismatch, r.ComponentCount, len(r.ComponentSizes))
	}
	var sizesArr [TrefoilVertexCount]int
	copy(sizesArr[:], r.ComponentSizes)
	return trefoil18w5.TraversalCore{
		SurvivingCount: int64(r.SurvivingCount),
		Connected:      r.Connected,
		CompCount:      int64(r.ComponentCount),
		CompSizes:      arrayToVec18Int(sizesArr),
		CompOf:         arrayToVec18Int(r.ComponentOf),
	}, nil
}

// ComputeInvariants independently recomputes all structural invariants, exact
// triangle count, shortest-path metrics, Brandes betweenness load, bridges,
// articulation points, and exact vertex connectivity kappa(G) from g's edge list
// using the Fari 5 trefoil18w5 kernel.
func ComputeInvariants(g *Graph) (StructuralInvariants, error) {
	if err := ValidateGraph(g); err != nil {
		return StructuralInvariants{}, err
	}

	var alive [TrefoilVertexCount]bool
	for i := range TrefoilVertexCount {
		alive[i] = true
	}

	// Build local adjacency directly from g.Edges to avoid trusting cached fields.
	var mat [TrefoilVertexCount][TrefoilVertexCount]bool
	var degrees [TrefoilVertexCount]int
	var adj [TrefoilVertexCount][]int
	selfLoops, multiEdges := 0, 0
	for _, e := range g.Edges {
		if e.U == e.V {
			selfLoops++
			continue
		}
		if mat[e.U][e.V] {
			multiEdges++
			continue
		}
		mat[e.U][e.V] = true
		mat[e.V][e.U] = true
		degrees[e.U]++
		degrees[e.V]++
		adj[e.U] = append(adj[e.U], e.V)
		adj[e.V] = append(adj[e.V], e.U)
	}
	for i := range TrefoilVertexCount {
		slices.Sort(adj[i])
	}

	trav, err := CrossValidateTraversals(&adj, g.Edges, alive)
	if err != nil {
		return StructuralInvariants{}, err
	}

	minDeg, maxDeg := degrees[0], degrees[0]
	sumDeg := 0
	for _, d := range degrees {
		if d < minDeg {
			minDeg = d
		}
		if d > maxDeg {
			maxDeg = d
		}
		sumDeg += d
	}
	isRegular := minDeg == maxDeg
	regDeg := 0
	if isRegular {
		regDeg = minDeg
	}

	adjMasks := adjListToMasks(&adj)
	triCount, err := trefoil18w5.TryCountTriangles(adjMasks)
	if err != nil {
		return StructuralInvariants{}, fmt.Errorf("%w: fari5 count_triangles: %v", ErrInvalidGraph, err)
	}

	sp, err := computeShortestPathStatsChecked(&adj, alive)
	if err != nil {
		return StructuralInvariants{}, err
	}
	bet, err := computeBrandesBetweennessChecked(&adj, alive)
	if err != nil {
		return StructuralInvariants{}, err
	}
	ba, err := computeBridgesAndArticulationChecked(&adj, alive)
	if err != nil {
		return StructuralInvariants{}, err
	}
	ek, err := computeExactVertexConnectivityChecked(g)
	if err != nil {
		return StructuralInvariants{}, err
	}
	kappa, minCut := ek.kappa, ek.cut

	maxBetV := 0
	maxBetLoad := bet[0]
	var betNorm [TrefoilVertexCount]float64
	normDenom := float64((TrefoilVertexCount - 1) * (TrefoilVertexCount - 2) / 2)
	for i := range TrefoilVertexCount {
		betNorm[i] = bet[i] / normDenom
		if bet[i] > maxBetLoad {
			maxBetLoad = bet[i]
			maxBetV = i
		}
	}

	degSlice := make([]int, TrefoilVertexCount)
	copy(degSlice, degrees[:])
	eccSlice := make([]int, TrefoilVertexCount)
	copy(eccSlice, sp.eccentricities[:])
	betSlice := make([]float64, TrefoilVertexCount)
	copy(betSlice, bet[:])
	betNormSlice := make([]float64, TrefoilVertexCount)
	copy(betNormSlice, betNorm[:])

	return StructuralInvariants{
		GraphName:              g.Name,
		GraphKind:              g.Kind,
		GraphDigest:            g.Digest,
		VertexCount:            TrefoilVertexCount,
		EdgeCount:              len(g.Edges),
		SelfLoopCount:          selfLoops,
		MultiEdgeCount:         multiEdges,
		Degrees:                degSlice,
		MinDegree:              minDeg,
		MaxDegree:              maxDeg,
		MeanDegree:             float64(sumDeg) / float64(TrefoilVertexCount),
		IsRegular:              isRegular,
		RegularDegree:          regDeg,
		TriangleCount:          int(triCount),
		Connected:              trav.Connected,
		ComponentCount:         trav.ComponentCount,
		ComponentSizes:         slices.Clone(trav.ComponentSizes),
		Diameter:               sp.diameter,
		Radius:                 sp.radius,
		Eccentricities:         eccSlice,
		ReachablePairs:         sp.reachablePairs,
		TotalPairs:             TrefoilVertexCount * (TrefoilVertexCount - 1) / 2,
		AvgShortestPath:        sp.avgPathLen,
		DistanceHistogram:      sp.distHist,
		BetweennessLoad:        betSlice,
		BetweennessNorm:        betNormSlice,
		MaxBetweennessVertex:   maxBetV,
		MaxBetweennessLoad:     maxBetLoad,
		BridgeCount:            int(ba.Bridges),
		ArticulationPointCount: int(ba.Articulations),
		ExactKappa:             kappa,
		MinimalCutVertices:     minCut,
	}, nil
}

// CrossValidateTraversals independently runs BFS, DFS, and Union-Find on the
// surviving subgraph induced by alive via the Fari 5 trefoil18w5 kernel and
// returns an error if they disagree.
func CrossValidateTraversals(adj *[TrefoilVertexCount][]int, edges []Edge, alive [TrefoilVertexCount]bool) (TraversalResult, error) {
	if len(edges) > maxFariTrefoilEdges {
		return TraversalResult{}, fmt.Errorf("%w: edge count %d exceeds cap %d", ErrInvalidGraph, len(edges), maxFariTrefoilEdges)
	}
	edgeU := make([]int64, len(edges))
	edgeV := make([]int64, len(edges))
	for i, e := range edges {
		edgeU[i] = int64(e.U)
		edgeV[i] = int64(e.V)
	}
	res, err := trefoil18w5.TryCrossValidateTraversals(adjListToMasks(adj), edgeU, edgeV, aliveArrayToMask(alive))
	if err != nil {
		return TraversalResult{}, fmt.Errorf("%w: fari5 cross_validate_traversals: %v", ErrTraversalMismatch, err)
	}
	if !res.Ok {
		return TraversalResult{}, fmt.Errorf("%w: fari5 cross_validate_traversals: %s", ErrInvalidGraph, res.Err)
	}
	cv := res.Val
	if !cv.Agreed {
		otherName := "dfs"
		if cv.MismatchAlgo == 2 {
			otherName = "union_find"
		}
		bfsRes := traversalFromCore("bfs", cv.Bfs)
		otherRes := traversalFromCore(otherName, cv.Other)
		if cv.MismatchKind == 2 {
			return TraversalResult{}, fmt.Errorf("%w: bfs and %s disagree on pair (%d, %d)",
				ErrTraversalMismatch, otherName, cv.PairI, cv.PairJ)
		}
		return TraversalResult{}, fmt.Errorf("%w: bfs (conn=%v comps=%v) != %s (conn=%v comps=%v)",
			ErrTraversalMismatch, bfsRes.Connected, bfsRes.ComponentSizes, otherName, otherRes.Connected, otherRes.ComponentSizes)
	}
	return traversalFromCore("bfs", cv.Bfs), nil
}

func compareTraversals(a, b TraversalResult, alive [TrefoilVertexCount]bool) error {
	ca, err := traversalToCore(a)
	if err != nil {
		return err
	}
	cb, err := traversalToCore(b)
	if err != nil {
		return err
	}
	cmpRes, err := trefoil18w5.TryCompareTraversals(ca, cb, aliveArrayToMask(alive))
	if err != nil {
		return fmt.Errorf("%w: fari5 compare_traversals: %v", ErrTraversalMismatch, err)
	}
	if cmpRes.Equal {
		return nil
	}
	if cmpRes.MismatchKind == 2 {
		return fmt.Errorf("%w: %s and %s disagree on pair (%d, %d)",
			ErrTraversalMismatch, a.Algorithm, b.Algorithm, cmpRes.PairI, cmpRes.PairJ)
	}
	return fmt.Errorf("%w: %s (conn=%v comps=%v) != %s (conn=%v comps=%v)",
		ErrTraversalMismatch, a.Algorithm, a.Connected, a.ComponentSizes, b.Algorithm, b.Connected, b.ComponentSizes)
}

func traverseBFSChecked(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) (TraversalResult, error) {
	core, err := trefoil18w5.TryTraverseBfs(adjListToMasks(adj), aliveArrayToMask(alive))
	if err != nil {
		return TraversalResult{}, fmt.Errorf("%w: fari5 traverse_bfs: %v", ErrInvalidGraph, err)
	}
	return traversalFromCore("bfs", core), nil
}

type shortestPathSummary struct {
	diameter       int
	radius         int
	eccentricities [TrefoilVertexCount]int
	reachablePairs int
	avgPathLen     float64
	distHist       map[int]int
}

func computeShortestPathStatsChecked(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) (shortestPathSummary, error) {
	res, err := trefoil18w5.TryComputeShortestPathStats(adjListToMasks(adj), aliveArrayToMask(alive))
	if err != nil {
		return shortestPathSummary{}, fmt.Errorf("%w: fari5 shortest_path_stats: %v", ErrInvalidGraph, err)
	}
	histArr := vec18IntToArray(res.DistHist)
	distHist := make(map[int]int)
	for d := 1; d < TrefoilVertexCount; d++ {
		if histArr[d] > 0 {
			distHist[d] = histArr[d]
		}
	}
	return shortestPathSummary{
		diameter:       int(res.Diameter),
		radius:         int(res.Radius),
		eccentricities: vec18IntToArray(res.Eccentricities),
		reachablePairs: int(res.ReachablePairs),
		avgPathLen:     res.AvgPathLen,
		distHist:       distHist,
	}, nil
}

func computeBrandesBetweennessChecked(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) ([TrefoilVertexCount]float64, error) {
	res, err := trefoil18w5.TryComputeBrandesBetweenness(adjListToMasks(adj), aliveArrayToMask(alive))
	if err != nil {
		return [TrefoilVertexCount]float64{}, fmt.Errorf("%w: fari5 brandes_betweenness: %v", ErrInvalidGraph, err)
	}
	return vec18FloatToArray(res), nil
}

func computeBridgesAndArticulationChecked(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) (trefoil18w5.BridgeArtResult, error) {
	res, err := trefoil18w5.TryComputeBridgesAndArticulation(adjListToMasks(adj), aliveArrayToMask(alive))
	if err != nil {
		return trefoil18w5.BridgeArtResult{}, fmt.Errorf("%w: fari5 bridges_articulation: %v", ErrInvalidGraph, err)
	}
	return res, nil
}

type exactKappaSummary struct {
	kappa int
	cut   []int
}

func computeExactVertexConnectivityChecked(g *Graph) (exactKappaSummary, error) {
	if g == nil {
		return exactKappaSummary{cut: []int{}}, fmt.Errorf("%w: nil graph", ErrInvalidGraph)
	}
	res, err := trefoil18w5.TryComputeExactVertexConnectivity(adjListToMasks(&g.adj))
	if err != nil {
		return exactKappaSummary{}, fmt.Errorf("%w: fari5 exact_vertex_connectivity: %v", ErrInvalidGraph, err)
	}
	if res.Kappa == 0 {
		return exactKappaSummary{kappa: 0, cut: []int{}}, nil
	}
	var cut []int
	for v := range TrefoilVertexCount {
		if (res.CutMask & (uint64(1) << uint(v))) != 0 {
			cut = append(cut, v)
		}
	}
	return exactKappaSummary{kappa: int(res.Kappa), cut: cut}, nil
}

// ComputeExactVertexConnectivity computes exact vertex connectivity kappa(G)
// and an explicit minimal vertex-cut witness using Menger's theorem via the
// Fari 5 trefoil18w5 kernel.
func ComputeExactVertexConnectivity(g *Graph) (int, []int) {
	if g == nil {
		return 0, []int{}
	}
	ek, err := computeExactVertexConnectivityChecked(g)
	if err != nil {
		panic(err)
	}
	return ek.kappa, ek.cut
}
