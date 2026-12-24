package slot6

import (
	"fmt"
	"math/bits"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/topology/slot6/internal/slot6w5"
)

const maxFariEdgeCap = 64

// ConnectivityReport records surviving vertices, independent-traversal-verified
// connected components, isolated singletons (degree 0), surviving degree bounds,
// and exact minimal vertex/edge cuts for one offline subset mask.
type ConnectivityReport struct {
	OfflineMask            uint8                      `json:"offline_mask"`
	LossCount              int                        `json:"loss_count"`
	SurvivingCount         int                        `json:"surviving_count"`
	EmptySurvivorSet       bool                       `json:"empty_survivor_set"`
	OfflineSlots           []spec.SlotID              `json:"offline_slots"`
	SurvivingSlots         []spec.SlotID              `json:"surviving_slots"`
	OfflineVertices        []int                      `json:"-"`
	SurvivingVertices      []int                      `json:"-"`
	SurvivingEdgeCount     int                        `json:"surviving_edge_count"`
	SurvivingEdges         []Edge                     `json:"surviving_edges"`
	Components             [][]spec.SlotID            `json:"components"`
	ComponentVertices      [][]int                    `json:"-"`
	ComponentCount         int                        `json:"component_count"`
	LargestComponentSize   int                        `json:"largest_component_size"`
	IsConnected            bool                       `json:"is_connected"`
	IsolatedSingletons     []spec.SlotID              `json:"isolated_singletons"`
	IsolatedSingletonCount int                        `json:"isolated_singleton_count"`
	SurvivingDegrees       [SlotCount]int             `json:"surviving_degrees"`
	MinSurvivingDegree     int                        `json:"min_surviving_degree"`
	MaxSurvivingDegree     int                        `json:"max_surviving_degree"`
	MinVertexCut           int                        `json:"min_vertex_cut"`
	MinVertexCutSet        []spec.SlotID              `json:"min_vertex_cut_set"`
	MinEdgeCut             int                        `json:"min_edge_cut"`
	ComponentByVertex      [SlotCount]int             `json:"-"`
	Reachable              [SlotCount][SlotCount]bool `json:"-"`
	BFSAgreed              bool                       `json:"bfs_agreed"`
	DFSAgreed              bool                       `json:"dfs_agreed"`
	UnionFindAgreed        bool                       `json:"union_find_agreed"`
	TraversalAgreement     bool                       `json:"traversal_agreement"`
}

func adjMatBits(adjMat [SlotCount][SlotCount]bool) uint64 {
	var mask uint64
	for u := range SlotCount {
		for v := range SlotCount {
			if adjMat[u][v] {
				mask |= uint64(1) << uint(u*SlotCount+v)
			}
		}
	}
	return mask
}

func adjListBits(adjList [SlotCount][]int) uint64 {
	var mask uint64
	for u := range SlotCount {
		for _, v := range adjList[u] {
			if v >= 0 && v < SlotCount {
				mask |= uint64(1) << uint(u*SlotCount+v)
			}
		}
	}
	return mask
}

func onlineBits(online [SlotCount]bool) uint64 {
	var mask uint64
	for i := range SlotCount {
		if online[i] {
			mask |= uint64(1) << uint(i)
		}
	}
	return mask
}

func vec6IntToArray(v slot6w5.Vec6Int) [SlotCount]int {
	return [SlotCount]int{int(v.V0), int(v.V1), int(v.V2), int(v.V3), int(v.V4), int(v.V5)}
}

func vec6FloatToArray(v slot6w5.Vec6Float) [SlotCount]float64 {
	return [SlotCount]float64{v.V0, v.V1, v.V2, v.V3, v.V4, v.V5}
}

// MaskToOnline maps an offline bitmask in [0..63] to per-vertex online flags.
// Bit i set means vertex i is offline.
func MaskToOnline(offlineMask uint8) ([SlotCount]bool, error) {
	if offlineMask >= MaskCount {
		return [SlotCount]bool{}, fmt.Errorf("%w: mask %d outside [0..%d)", ErrInvalidMask, offlineMask, MaskCount)
	}
	var online [SlotCount]bool
	for i := range SlotCount {
		online[i] = (offlineMask & (1 << i)) == 0
	}
	return online, nil
}

// MaskForSlots encodes a list of offline neighborhood slots into its canonical
// 6-bit mask [0..63] under canonical vertex order (P, A, D, N, L, C).
func MaskForSlots(offlineSlots ...spec.SlotID) (uint8, error) {
	var mask uint8
	for _, s := range offlineSlots {
		idx := SlotIndex(s)
		if idx < 0 {
			return 0, fmt.Errorf("%w: slot %q is not a neighborhood slot", ErrInvalidMask, s)
		}
		bit := uint8(1 << idx)
		if mask&bit != 0 {
			return 0, fmt.Errorf("%w: duplicate offline slot %q", ErrInvalidMask, s)
		}
		mask |= bit
	}
	return mask, nil
}

// CrossValidateConnectivity evaluates connectivity for offlineMask using three
// independent traversals (BFS over adjacency lists, DFS over adjacency matrix,
// and Union-Find directly over the explicit edge list) via the Fari 5 slot6w5 kernel.
func (t *Topology) CrossValidateConnectivity(offlineMask uint8) (ConnectivityReport, error) {
	if t == nil {
		return ConnectivityReport{}, fmt.Errorf("%w: nil Topology", ErrInvalidTopology)
	}
	online, err := MaskToOnline(offlineMask)
	if err != nil {
		return ConnectivityReport{}, err
	}
	return t.crossValidateOnline(offlineMask, online)
}

func (t *Topology) crossValidateOnline(offlineMask uint8, online [SlotCount]bool) (ConnectivityReport, error) {
	if len(t.edges) > maxFariEdgeCap {
		return ConnectivityReport{}, fmt.Errorf("%w: edge count %d exceeds cap %d", ErrInvalidTopology, len(t.edges), maxFariEdgeCap)
	}
	edgeU := make([]int64, len(t.edges))
	edgeV := make([]int64, len(t.edges))
	for i, e := range t.edges {
		edgeU[i] = int64(e.U)
		edgeV[i] = int64(e.V)
	}

	res, err := slot6w5.TryCrossValidateConnectivity(
		adjListBits(t.adjList),
		adjMatBits(t.adjMat),
		edgeU,
		edgeV,
		uint64(offlineMask),
	)
	if err != nil {
		return ConnectivityReport{}, fmt.Errorf("%w: fari5 cross_validate_connectivity: %v", ErrInvalidTopology, err)
	}
	if !res.Ok {
		return ConnectivityReport{}, fmt.Errorf("%w: fari5 cross_validate_connectivity: %s", ErrInvalidTopology, res.Err)
	}
	core := res.Val
	if !core.BfsDfsAgreed || !core.BfsUfAgreed {
		return ConnectivityReport{}, fmt.Errorf("%w: mask=%02x (bfs==dfs=%v, bfs==uf=%v)", ErrTraversalMismatch, offlineMask, core.BfsDfsAgreed, core.BfsUfAgreed)
	}

	offlineSlots := make([]spec.SlotID, 0, SlotCount)
	survivingSlots := make([]spec.SlotID, 0, SlotCount)
	offlineVerts := make([]int, 0, SlotCount)
	survivingVerts := make([]int, 0, SlotCount)
	for i := range SlotCount {
		if online[i] {
			survivingSlots = append(survivingSlots, t.slots[i])
			survivingVerts = append(survivingVerts, i)
		} else {
			offlineSlots = append(offlineSlots, t.slots[i])
			offlineVerts = append(offlineVerts, i)
		}
	}

	survivingEdges := make([]Edge, 0, len(t.edges))
	for _, e := range t.edges {
		if online[e.U] && online[e.V] {
			survivingEdges = append(survivingEdges, e)
		}
	}

	compByVert := vec6IntToArray(core.CompByVert)
	compCount := int(core.CompCount)
	compVerts := make([][]int, compCount)
	for v := range SlotCount {
		if ci := compByVert[v]; ci >= 0 && ci < compCount {
			compVerts[ci] = append(compVerts[ci], v)
		}
	}
	compSlots := make([][]spec.SlotID, compCount)
	for ci, comp := range compVerts {
		row := make([]spec.SlotID, len(comp))
		for vi, v := range comp {
			row[vi] = t.slots[v]
		}
		compSlots[ci] = row
	}

	singletons := make([]spec.SlotID, 0, SlotCount)
	cutWitness := make([]spec.SlotID, 0, int(core.MinVertexCut))
	for v := range SlotCount {
		bit := uint64(1) << uint(v)
		if (core.SingletonsMask & bit) != 0 {
			singletons = append(singletons, t.slots[v])
		}
		if (core.MinVertexCutMask & bit) != 0 {
			cutWitness = append(cutWitness, t.slots[v])
		}
	}

	var reachable [SlotCount][SlotCount]bool
	for u := range SlotCount {
		for v := range SlotCount {
			reachable[u][v] = (core.ReachableBits & (uint64(1) << uint(u*SlotCount+v))) != 0
		}
	}

	return ConnectivityReport{
		OfflineMask:            offlineMask,
		LossCount:              bits.OnesCount8(offlineMask),
		SurvivingCount:         int(core.SurvivingCount),
		EmptySurvivorSet:       core.SurvivingCount == 0,
		OfflineSlots:           offlineSlots,
		SurvivingSlots:         survivingSlots,
		OfflineVertices:        offlineVerts,
		SurvivingVertices:      survivingVerts,
		SurvivingEdgeCount:     int(core.SurvivingEdgeCount),
		SurvivingEdges:         survivingEdges,
		Components:             compSlots,
		ComponentVertices:      compVerts,
		ComponentCount:         compCount,
		LargestComponentSize:   int(core.LargestCompSize),
		IsConnected:            core.IsConnected,
		IsolatedSingletons:     singletons,
		IsolatedSingletonCount: len(singletons),
		SurvivingDegrees:       vec6IntToArray(core.SurvivingDegrees),
		MinSurvivingDegree:     int(core.MinSurvivingDegree),
		MaxSurvivingDegree:     int(core.MaxSurvivingDegree),
		MinVertexCut:           int(core.MinVertexCut),
		MinVertexCutSet:        cutWitness,
		MinEdgeCut:             int(core.MinEdgeCut),
		ComponentByVertex:      compByVert,
		Reachable:              reachable,
		BFSAgreed:              true,
		DFSAgreed:              core.BfsDfsAgreed,
		UnionFindAgreed:        core.BfsUfAgreed,
		TraversalAgreement:     core.BfsDfsAgreed && core.BfsUfAgreed,
	}, nil
}
