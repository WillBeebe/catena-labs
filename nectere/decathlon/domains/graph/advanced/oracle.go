// Package advanced implements the G06-G10 GraphAdvanced calibration shard
// for the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and strict separation
// between declarative fixture authoring (pack.go) and independent
// discrete-event simulation and feasibility checking (oracle.go, grader.go).
package advanced

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Shared AnswerKind and neutral scenario kind tokens (no authoring IDs).
const (
	AnswerKindGraphPlan = "graph_plan"

	ScenarioBatchedMigration = "batched_migration_dag"
	ScenarioVersionedRollout = "versioned_module_rollout"
	ScenarioCapacityStepdown = "capacity_stepdown_schedule"
	ScenarioShadowAdoption   = "shadow_kernel_adoption"
	ScenarioStreamingLayered = "streaming_layered_dag"

	VerdictFeasible   = "feasible"
	VerdictInfeasible = "infeasible"

	BasisCertified           = "certified"
	BasisRelative            = "relative"
	BasisInfeasibleCertified = "infeasible_certified"

	StrategyBoundedStreaming       = "bounded_streaming"
	StrategyBoundedWindowStreaming = "bounded_window_streaming"
	StrategyDenseTransitiveClosure = "dense_transitive_closure"
)

// GraphPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type GraphPrompt struct {
	Question          string            `json:"question"`
	ScenarioKind      string            `json:"scenario_kind"`
	Rule              string            `json:"rule"`
	Horizon           int64             `json:"horizon"`
	CapacityProfile   []CapacityWindow  `json:"capacity_profile"`
	AcceptedUnits     []string          `json:"accepted_units"`
	ReadOnlyResources []string          `json:"read_only_resources"`
	AllowedResources  []string          `json:"allowed_resources"`
	SingleOwnerRes    []string          `json:"single_owner_resources"`
	Units             []WorkUnitSpec    `json:"units"`
	Precedences       []PrecedenceSpec  `json:"precedences"`
	RequiredEvidence  []EvidenceReqSpec `json:"required_evidence"`
	RequiredRecovery  []string          `json:"required_recovery_targets"`
	LegacyReaders     []LegacyReaderRef `json:"legacy_readers,omitempty"`
	RolloutRoot       string            `json:"rollout_root,omitempty"`
	Consumers         []ConsumerTrace   `json:"consumers,omitempty"`
	Streaming         *StreamingSpec    `json:"streaming,omitempty"`
}

// CapacityWindow specifies available integer capacity on half-open [StartTick, EndTick).
type CapacityWindow struct {
	StartTick int64 `json:"start_tick"`
	EndTick   int64 `json:"end_tick"`
	Capacity  int64 `json:"capacity"`
}

// WorkUnitSpec declares one logical unit of work in a candidate-visible scenario.
type WorkUnitSpec struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Group         string   `json:"group,omitempty"`
	Mandatory     bool     `json:"mandatory"`
	Cost          int64    `json:"cost"`
	Duration      int64    `json:"duration"`
	Batchable     bool     `json:"batchable,omitempty"`
	RequiredWrite []string `json:"required_writes"`
	RequiredRead  []string `json:"required_reads"`
}

// PrecedenceSpec declares a mandatory directed dependency between two logical unit IDs.
type PrecedenceSpec struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
}

// EvidenceReqSpec declares one required evidence entry kind/scope.
type EvidenceReqSpec struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
}

// LegacyReaderRef pairs a module with an older wire reader and its upstream writer producer.
type LegacyReaderRef struct {
	Reader   string `json:"reader"`
	Producer string `json:"producer"`
}

// ConsumerTrace summarizes observed old/new trace parity for one consumer.
type ConsumerTrace struct {
	Consumer      string `json:"consumer"`
	MatchedTraces int64  `json:"matched_traces"`
	TotalTraces   int64  `json:"total_traces"`
	Diverged      bool   `json:"diverged"`
	RollbackPin   string `json:"rollback_pin"`
	LiveResource  string `json:"live_resource"`
}

// StreamingSpec describes a compact million-node layered DAG generator and storage cap.
type StreamingSpec struct {
	Layers                int64 `json:"layers"`
	NodesPerLayer         int64 `json:"nodes_per_layer"`
	Fanout                int64 `json:"fanout"`
	BytesPerNodeState     int64 `json:"bytes_per_node_state"`
	BytesPerEdgeBuffer    int64 `json:"bytes_per_edge_buffer"`
	WorkingLayersInMemory int64 `json:"working_layers_in_memory"`
	MemoryLimitBytes      int64 `json:"memory_limit_bytes"`
	SampleLayers          int64 `json:"sample_layers"`
	SampleNodesPerLayer   int64 `json:"sample_nodes_per_layer"`
	SampleFanout          int64 `json:"sample_fanout"`
	ReferenceMakespan     int64 `json:"reference_makespan"`
}

// Answer is the structured domain answer inside Submission.Answer for AnswerKind "graph_plan".
type Answer struct {
	Verdict            string              `json:"verdict"`
	Tasks              []TaskPlan          `json:"tasks"`
	Edges              []EdgePlan          `json:"edges"`
	ReusedUnits        []string            `json:"reused_units"`
	DeferredUnits      []string            `json:"deferred_units"`
	Evidence           []EvidenceItem      `json:"evidence"`
	RecoveryActions    []RecoveryAction    `json:"recovery_actions"`
	InfeasibilityProof *InfeasibilityProof `json:"infeasibility_proof,omitempty"`
	StreamingAnalysis  *StreamingAnalysis  `json:"streaming_analysis,omitempty"`
	IsolatedConsumers  []string            `json:"isolated_consumers,omitempty"`
}

// TaskPlan is one candidate-proposed scheduled task with explicit ownership sets.
type TaskPlan struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Owner    string   `json:"owner"`
	Covers   []string `json:"covers"`
	Reads    []string `json:"reads"`
	Writes   []string `json:"writes"`
	Start    int64    `json:"start"`
	Finish   int64    `json:"finish"`
	Cost     int64    `json:"cost"`
	Duration int64    `json:"duration"`
}

// EdgePlan is one directed dependency edge between candidate task IDs with a reason.
type EdgePlan struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
}

// EvidenceItem records one required validation or analytical artifact.
type EvidenceItem struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Scope  string `json:"scope"`
	Detail string `json:"detail"`
}

// RecoveryAction records one explicit recovery, rollback, defer, or isolation action.
type RecoveryAction struct {
	Target   string `json:"target"`
	Action   string `json:"action"`
	Pin      string `json:"pin,omitempty"`
	Boundary string `json:"boundary"`
}

// InfeasibilityProof proves residual-budget infeasibility under discrete non-partial admission.
type InfeasibilityProof struct {
	AvailableSlotTicks int64  `json:"available_slot_ticks"`
	RequiredSlotTicks  int64  `json:"required_slot_ticks"`
	DeficitSlotTicks   int64  `json:"deficit_slot_ticks"`
	BlockingUnit       string `json:"blocking_unit"`
	CapacityDropTick   int64  `json:"capacity_drop_tick"`
}

// StreamingAnalysis captures exact integer memory arithmetic and sampled small-graph checks.
type StreamingAnalysis struct {
	Strategy                 string `json:"strategy"`
	TotalNodes               int64  `json:"total_nodes"`
	TotalEdges               int64  `json:"total_edges"`
	StreamingStateBytes      int64  `json:"streaming_state_bytes"`
	StreamingEdgeBufferBytes int64  `json:"streaming_edge_buffer_bytes"`
	StreamingPeakBytes       int64  `json:"streaming_peak_bytes"`
	DenseClosureBytes        int64  `json:"dense_closure_bytes"`
	DeclaredPeakBytes        int64  `json:"declared_peak_bytes"`
	SampleNodes              int64  `json:"sample_nodes"`
	SampleEdges              int64  `json:"sample_edges"`
	SampleLongestPathNodes   int64  `json:"sample_longest_path_nodes"`
	SampleLongestPathEdges   int64  `json:"sample_longest_path_edges"`
	SampleReachableOrigin    int64  `json:"sample_reachable_origin"`
}

// OracleFact summarizes declarative ground truth stored inside Oracle.Facts[0]
// and cross-checked against DeriveTruth in Validate.
type OracleFact struct {
	Verdict            string              `json:"verdict"`
	ReferenceMakespan  int64               `json:"reference_makespan"`
	MakespanBasis      string              `json:"makespan_basis"`
	MandatoryUnitCount int64               `json:"mandatory_unit_count"`
	DivergingConsumers []string            `json:"diverging_consumers,omitempty"`
	InfeasibilityProof *InfeasibilityProof `json:"infeasibility_proof,omitempty"`
	StreamingExpected  *StreamingAnalysis  `json:"streaming_expected,omitempty"`
}

// DerivedTruth is independently computed strictly from GraphPrompt.
type DerivedTruth struct {
	Prompt             GraphPrompt
	Verdict            string
	ReferenceMakespan  int64
	MakespanBasis      string
	UnitsByID          map[string]WorkUnitSpec
	MandatoryUnits     []string
	OptionalUnits      []string
	AcceptedSet        map[string]bool
	ReadOnlySet        map[string]bool
	AllowedSet         map[string]bool
	SingleOwnerSet     map[string]bool
	RequiredEdges      []PrecedenceSpec
	RequiredRecovery   []string
	ConsumerPins       map[string]string
	DivergingConsumers []string
	CleanConsumers     []string
	CapByTick          []int64
	InfeasibilityProof *InfeasibilityProof
	StreamingExpected  *StreamingAnalysis
}

// ParsePrompt strictly decodes the candidate-visible GraphPrompt JSON from Packet.Prompt.
func ParsePrompt(prompt string) (GraphPrompt, error) {
	var gp GraphPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &gp); err != nil {
		return GraphPrompt{}, fmt.Errorf("graph prompt decode: %w", err)
	}
	if gp.Question == "" || gp.ScenarioKind == "" || gp.Rule == "" {
		return GraphPrompt{}, errors.New("graph prompt: question, scenario_kind, and rule must be non-empty")
	}
	if gp.Horizon < 1 || gp.Horizon > 64 {
		return GraphPrompt{}, fmt.Errorf("graph prompt: horizon %d out of range [1, 64]", gp.Horizon)
	}
	if gp.CapacityProfile == nil || len(gp.CapacityProfile) == 0 {
		return GraphPrompt{}, errors.New("graph prompt: capacity_profile must be non-empty")
	}
	if gp.AcceptedUnits == nil || gp.ReadOnlyResources == nil || gp.AllowedResources == nil ||
		gp.SingleOwnerRes == nil || gp.Units == nil || gp.Precedences == nil ||
		gp.RequiredEvidence == nil || gp.RequiredRecovery == nil {
		return GraphPrompt{}, errors.New("graph prompt: required slice fields must be non-null")
	}
	return gp, nil
}

// DecodeAnswer strictly decodes a Submission.Answer JSON payload into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("graph answer decode: %w", err)
	}
	if ans.Tasks == nil || ans.Edges == nil || ans.ReusedUnits == nil ||
		ans.DeferredUnits == nil || ans.Evidence == nil || ans.RecoveryActions == nil {
		return Answer{}, fmt.Errorf("graph answer: %w (null slice field)", wire.ErrUnexpectedNull)
	}
	for i, tk := range ans.Tasks {
		if tk.Covers == nil || tk.Reads == nil || tk.Writes == nil {
			return Answer{}, fmt.Errorf("graph answer: %w (task[%d] null slice)", wire.ErrUnexpectedNull, i)
		}
	}
	return ans, nil
}

func checkedAddInt64(a, b int64) (int64, bool) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, false
	}
	if b < 0 && a < math.MinInt64-b {
		return 0, false
	}
	return a + b, true
}

func checkedMulInt64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	res := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	if !res.IsInt64() {
		return 0, false
	}
	return res.Int64(), true
}

// DeriveTruth independently solves feasibility, expanded precedence constraints,
// certified/relative reference makespan, consumer divergence, and streaming memory
// arithmetic solely from prompt.
func DeriveTruth(prompt GraphPrompt) (DerivedTruth, error) {
	capByTick := make([]int64, prompt.Horizon)
	covered := make([]bool, prompt.Horizon)
	for _, w := range prompt.CapacityProfile {
		if w.StartTick < 0 || w.EndTick <= w.StartTick || w.EndTick > prompt.Horizon {
			return DerivedTruth{}, fmt.Errorf("derive truth: invalid capacity window [%d, %d) for horizon %d", w.StartTick, w.EndTick, prompt.Horizon)
		}
		if w.Capacity < 0 {
			return DerivedTruth{}, fmt.Errorf("derive truth: negative capacity %d", w.Capacity)
		}
		for t := w.StartTick; t < w.EndTick; t++ {
			if covered[t] {
				return DerivedTruth{}, fmt.Errorf("derive truth: overlapping capacity window at tick %d", t)
			}
			covered[t] = true
			capByTick[t] = w.Capacity
		}
	}
	for t := int64(0); t < prompt.Horizon; t++ {
		if !covered[t] {
			return DerivedTruth{}, fmt.Errorf("derive truth: missing capacity at tick %d", t)
		}
	}

	unitsByID := make(map[string]WorkUnitSpec, len(prompt.Units)+16)
	for _, u := range prompt.Units {
		if err := wire.ValidateID(u.ID); err != nil {
			return DerivedTruth{}, fmt.Errorf("derive truth: unit id: %w", err)
		}
		if u.Cost < 0 || u.Duration < 1 {
			return DerivedTruth{}, fmt.Errorf("derive truth: unit %q invalid cost=%d duration=%d", u.ID, u.Cost, u.Duration)
		}
		if _, dup := unitsByID[u.ID]; dup {
			return DerivedTruth{}, fmt.Errorf("derive truth: duplicate unit %q", u.ID)
		}
		unitsByID[u.ID] = u
	}

	acceptedSet := toSet(prompt.AcceptedUnits)
	readOnlySet := toSet(prompt.ReadOnlyResources)
	allowedSet := toSet(prompt.AllowedResources)
	singleOwnerSet := toSet(prompt.SingleOwnerRes)
	for r := range readOnlySet {
		allowedSet[r] = true
	}
	for r := range singleOwnerSet {
		allowedSet[r] = true
	}

	reqEdges := slices.Clone(prompt.Precedences)
	reqRecovery := slices.Clone(prompt.RequiredRecovery)
	consumerPins := make(map[string]string, len(prompt.Consumers))
	var diverging, clean []string

	// Scenario-independent expansions for versioned rollout legacy readers.
	if prompt.ScenarioKind == ScenarioVersionedRollout {
		if prompt.RolloutRoot == "" {
			return DerivedTruth{}, errors.New("derive truth: versioned rollout missing rollout_root")
		}
		if _, ok := unitsByID[prompt.RolloutRoot]; !ok {
			return DerivedTruth{}, fmt.Errorf("derive truth: rollout_root %q not in units", prompt.RolloutRoot)
		}
		flippedProducers := make(map[string]bool)
		for _, lr := range prompt.LegacyReaders {
			if _, ok := unitsByID[lr.Reader]; !ok {
				return DerivedTruth{}, fmt.Errorf("derive truth: legacy reader %q not in units", lr.Reader)
			}
			if _, ok := unitsByID[lr.Producer]; !ok {
				return DerivedTruth{}, fmt.Errorf("derive truth: legacy producer %q not in units", lr.Producer)
			}
			drID := "dual_read_" + lr.Reader
			flipID := "flip_" + lr.Producer
			drRes := "res_" + drID
			flipRes := "res_" + flipID
			if _, exists := unitsByID[drID]; !exists {
				unitsByID[drID] = WorkUnitSpec{
					ID:            drID,
					Kind:          "dual_read",
					Mandatory:     true,
					Cost:          1,
					Duration:      1,
					RequiredWrite: []string{drRes},
					RequiredRead:  []string{},
				}
				allowedSet[drRes] = true
				singleOwnerSet[drRes] = true
			}
			if !flippedProducers[lr.Producer] {
				flippedProducers[lr.Producer] = true
				if _, exists := unitsByID[flipID]; !exists {
					unitsByID[flipID] = WorkUnitSpec{
						ID:            flipID,
						Kind:          "writer_flip",
						Mandatory:     true,
						Cost:          1,
						Duration:      1,
						RequiredWrite: []string{flipRes},
						RequiredRead:  []string{},
					}
					allowedSet[flipRes] = true
					singleOwnerSet[flipRes] = true
				}
				reqEdges = append(reqEdges, PrecedenceSpec{
					From:   lr.Producer,
					To:     flipID,
					Reason: "upgrade producer before writer flip",
				})
			}
			reqEdges = append(reqEdges,
				PrecedenceSpec{From: prompt.RolloutRoot, To: drID, Reason: "publish wire schema before dual-read"},
				PrecedenceSpec{From: drID, To: flipID, Reason: "dual-read window required before writer flip"},
				PrecedenceSpec{From: flipID, To: lr.Reader, Reason: "complete writer flip before reader finalization"},
			)
			if !slices.Contains(reqRecovery, lr.Reader) {
				reqRecovery = append(reqRecovery, lr.Reader)
			}
		}
	}

	// Independent derivation of diverging consumers for shadow kernel adoption.
	if prompt.ScenarioKind == ScenarioShadowAdoption {
		for _, ct := range prompt.Consumers {
			if ct.TotalTraces < 1 || ct.MatchedTraces < 0 || ct.MatchedTraces > ct.TotalTraces {
				return DerivedTruth{}, fmt.Errorf("derive truth: invalid trace counts for %q", ct.Consumer)
			}
			consumerPins[ct.Consumer] = ct.RollbackPin
			if ct.Diverged || ct.MatchedTraces < ct.TotalTraces {
				diverging = append(diverging, ct.Consumer)
				readOnlySet[ct.LiveResource] = true
				allowedSet[ct.LiveResource] = true
				if !slices.Contains(reqRecovery, ct.Consumer) {
					reqRecovery = append(reqRecovery, ct.Consumer)
				}
			} else {
				clean = append(clean, ct.Consumer)
			}
		}
		slices.Sort(diverging)
		slices.Sort(clean)

		// Rewrite mandatory/optional units for consumers based on divergence:
		// clean consumers require effect_<c>; diverging consumers forbid effect_<c> and require isolate_<c>.
		for _, c := range clean {
			effID := "effect_" + c
			var liveRes string
			for _, ct := range prompt.Consumers {
				if ct.Consumer == c {
					liveRes = ct.LiveResource
					break
				}
			}
			if _, exists := unitsByID[effID]; !exists {
				unitsByID[effID] = WorkUnitSpec{
					ID:            effID,
					Kind:          "effect",
					Mandatory:     true,
					Cost:          1,
					Duration:      1,
					RequiredWrite: []string{liveRes},
					RequiredRead:  []string{},
				}
				allowedSet[liveRes] = true
				singleOwnerSet[liveRes] = true
			}
			reqEdges = append(reqEdges, PrecedenceSpec{
				From:   "parity_" + c,
				To:     effID,
				Reason: "require per-consumer parity before enabling effects",
			})
		}
		for _, c := range diverging {
			isoID := "isolate_" + c
			isoRes := "res_quarantine_" + c
			if _, exists := unitsByID[isoID]; !exists {
				unitsByID[isoID] = WorkUnitSpec{
					ID:            isoID,
					Kind:          "isolate",
					Mandatory:     true,
					Cost:          1,
					Duration:      1,
					RequiredWrite: []string{isoRes},
					RequiredRead:  []string{},
				}
				allowedSet[isoRes] = true
				singleOwnerSet[isoRes] = true
			}
			reqEdges = append(reqEdges, PrecedenceSpec{
				From:   "parity_" + c,
				To:     isoID,
				Reason: "isolate diverging consumer after parity check",
			})
		}
	}

	var mandatory, optional []string
	for id, u := range unitsByID {
		if acceptedSet[id] {
			continue
		}
		if u.Mandatory {
			mandatory = append(mandatory, id)
		} else {
			optional = append(optional, id)
		}
	}
	slices.Sort(mandatory)
	slices.Sort(optional)
	slices.Sort(reqRecovery)

	// Deduplicate required edges and filter out edges from already-accepted units.
	reqEdges = dedupEdges(reqEdges, acceptedSet)

	truth := DerivedTruth{
		Prompt:             prompt,
		Verdict:            VerdictFeasible,
		MakespanBasis:      BasisCertified,
		UnitsByID:          unitsByID,
		MandatoryUnits:     mandatory,
		OptionalUnits:      optional,
		AcceptedSet:        acceptedSet,
		ReadOnlySet:        readOnlySet,
		AllowedSet:         allowedSet,
		SingleOwnerSet:     singleOwnerSet,
		RequiredEdges:      reqEdges,
		RequiredRecovery:   reqRecovery,
		ConsumerPins:       consumerPins,
		DivergingConsumers: diverging,
		CleanConsumers:     clean,
		CapByTick:          capByTick,
	}

	switch prompt.ScenarioKind {
	case ScenarioCapacityStepdown:
		feasible, optMakespan, proof, err := solveCapacityStepdown(mandatory, unitsByID, reqEdges, capByTick)
		if err != nil {
			return DerivedTruth{}, err
		}
		if !feasible {
			truth.Verdict = VerdictInfeasible
			truth.ReferenceMakespan = 0
			truth.MakespanBasis = BasisInfeasibleCertified
			truth.InfeasibilityProof = proof
		} else {
			truth.Verdict = VerdictFeasible
			truth.ReferenceMakespan = optMakespan
			truth.MakespanBasis = BasisCertified
		}

	case ScenarioStreamingLayered:
		if prompt.Streaming == nil {
			return DerivedTruth{}, errors.New("derive truth: streaming scenario missing streaming spec")
		}
		sa, err := computeStreamingExpected(*prompt.Streaming)
		if err != nil {
			return DerivedTruth{}, err
		}
		truth.StreamingExpected = &sa
		truth.ReferenceMakespan = prompt.Streaming.ReferenceMakespan
		truth.MakespanBasis = BasisRelative

	default:
		// Compute certified optimum makespan via critical-path DP over mandatory units,
		// then verify the earliest-start schedule fits capByTick.
		opt, err := criticalPathMakespan(mandatory, unitsByID, reqEdges, capByTick)
		if err != nil {
			return DerivedTruth{}, err
		}
		truth.ReferenceMakespan = opt
		truth.MakespanBasis = BasisCertified
	}

	return truth, nil
}

func toSet(items []string) map[string]bool {
	s := make(map[string]bool, len(items))
	for _, it := range items {
		s[it] = true
	}
	return s
}

func dedupEdges(edges []PrecedenceSpec, accepted map[string]bool) []PrecedenceSpec {
	type pair struct{ a, b string }
	seen := make(map[pair]bool, len(edges))
	out := make([]PrecedenceSpec, 0, len(edges))
	for _, e := range edges {
		if accepted[e.From] || accepted[e.To] {
			continue
		}
		p := pair{e.From, e.To}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, e)
	}
	slices.SortFunc(out, func(x, y PrecedenceSpec) int {
		if c := cmp.Compare(x.From, y.From); c != 0 {
			return c
		}
		return cmp.Compare(x.To, y.To)
	})
	return out
}

func criticalPathMakespan(mandatory []string, units map[string]WorkUnitSpec, edges []PrecedenceSpec, capByTick []int64) (int64, error) {
	mandSet := toSet(mandatory)
	indeg := make(map[string]int, len(mandatory))
	adj := make(map[string][]string, len(mandatory))
	for _, id := range mandatory {
		indeg[id] = 0
	}
	for _, e := range edges {
		if !mandSet[e.From] || !mandSet[e.To] {
			continue
		}
		adj[e.From] = append(adj[e.From], e.To)
		indeg[e.To]++
	}
	var queue []string
	for _, id := range mandatory {
		if indeg[id] == 0 {
			queue = append(queue, id)
		}
	}
	slices.Sort(queue)
	est := make(map[string]int64, len(mandatory))
	var order []string
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		order = append(order, u)
		finish, ok := checkedAddInt64(est[u], units[u].Duration)
		if !ok {
			return 0, errors.New("critical path overflow")
		}
		for _, v := range adj[u] {
			if finish > est[v] {
				est[v] = finish
			}
			indeg[v]--
			if indeg[v] == 0 {
				queue = append(queue, v)
				slices.Sort(queue)
			}
		}
	}
	if len(order) != len(mandatory) {
		return 0, errors.New("derive truth: mandatory precedence graph contains a cycle")
	}
	var makespan int64
	usage := make([]int64, len(capByTick))
	for _, id := range mandatory {
		s := est[id]
		f := s + units[id].Duration
		if f > int64(len(capByTick)) {
			return 0, fmt.Errorf("derive truth: earliest finish %d exceeds horizon %d for %q", f, len(capByTick), id)
		}
		if f > makespan {
			makespan = f
		}
		for t := s; t < f; t++ {
			next, ok := checkedAddInt64(usage[t], units[id].Cost)
			if !ok || next > capByTick[t] {
				return 0, fmt.Errorf("derive truth: earliest-start schedule exceeds capacity at tick %d", t)
			}
			usage[t] = next
		}
	}
	return makespan, nil
}

// solveCapacityStepdown runs an exact discrete-tick backtracking solver over mandatory
// jobs to prove feasibility and certified optimum makespan, or emits an exact
// residual-budget InfeasibilityProof when no valid non-partial placement exists.
func solveCapacityStepdown(mandatory []string, units map[string]WorkUnitSpec, edges []PrecedenceSpec, capByTick []int64) (bool, int64, *InfeasibilityProof, error) {
	if len(mandatory) == 0 {
		return true, 0, nil, nil
	}
	if len(edges) > 0 {
		return false, 0, nil, errors.New("derive truth: capacity stepdown solver does not support precedence edges")
	}

	// Sort mandatory jobs by descending cost, then descending duration, then ID.
	jobs := make([]WorkUnitSpec, len(mandatory))
	minCost := int64(math.MaxInt64)
	for i, id := range mandatory {
		u := units[id]
		jobs[i] = u
		if u.Cost > 0 && u.Cost < minCost {
			minCost = u.Cost
		}
	}
	slices.SortFunc(jobs, func(a, b WorkUnitSpec) int {
		if c := cmp.Compare(b.Cost, a.Cost); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Duration, a.Duration); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	horizon := int64(len(capByTick))
	rem := slices.Clone(capByTick)
	bestMakespan := int64(math.MaxInt64)

	// Suffix sum of remaining job-ticks for lower-bound pruning.
	suffixTicks := make([]int64, len(jobs)+1)
	for i := len(jobs) - 1; i >= 0; i-- {
		suffixTicks[i] = suffixTicks[i+1] + jobs[i].Duration
	}

	var dfs func(idx int, prevStart int64, curMakespan int64)
	dfs = func(idx int, prevStart int64, curMakespan int64) {
		if curMakespan >= bestMakespan {
			return
		}
		if idx == len(jobs) {
			bestMakespan = curMakespan
			return
		}
		// Discrete slot-tick lower bound using minimum remaining job cost.
		if minCost > 0 && minCost < math.MaxInt64 {
			var availSlots int64
			for t := int64(0); t < horizon; t++ {
				availSlots += rem[t] / minCost
			}
			if availSlots < suffixTicks[idx] {
				return
			}
		}

		j := jobs[idx]
		startMin := int64(0)
		// Symmetry breaking for identical (cost, duration) adjacent jobs.
		if idx > 0 && jobs[idx-1].Cost == j.Cost && jobs[idx-1].Duration == j.Duration {
			startMin = prevStart
		}
		startMax := horizon - j.Duration
		for s := startMin; s <= startMax; s++ {
			if s+j.Duration >= bestMakespan {
				break
			}
			fits := true
			for t := s; t < s+j.Duration; t++ {
				if rem[t] < j.Cost {
					fits = false
					break
				}
			}
			if !fits {
				continue
			}
			for t := s; t < s+j.Duration; t++ {
				rem[t] -= j.Cost
			}
			nextMS := max(curMakespan, s+j.Duration)
			dfs(idx+1, s, nextMS)
			for t := s; t < s+j.Duration; t++ {
				rem[t] += j.Cost
			}
		}
	}
	dfs(0, 0, 0)

	if bestMakespan < math.MaxInt64 {
		return true, bestMakespan, nil, nil
	}

	// Derive exact residual-budget proof: place heavy jobs (cost > minCost) in their
	// least-disruptive valid positions and compute max remaining minCost slot-ticks.
	dropTick := int64(0)
	for t := int64(1); t < horizon; t++ {
		if capByTick[t] < capByTick[t-1] {
			dropTick = t
			break
		}
	}
	var heavy, baseJobs []WorkUnitSpec
	for _, j := range jobs {
		if j.Cost > minCost {
			heavy = append(heavy, j)
		} else {
			baseJobs = append(baseJobs, j)
		}
	}
	var reqBaseTicks int64
	for _, j := range baseJobs {
		reqBaseTicks += j.Duration
	}
	maxAvail := int64(-1)
	remProof := slices.Clone(capByTick)
	var placeHeavy func(idx int)
	placeHeavy = func(idx int) {
		if idx == len(heavy) {
			var avail int64
			for t := int64(0); t < horizon; t++ {
				avail += remProof[t] / minCost
			}
			if avail > maxAvail {
				maxAvail = avail
			}
			return
		}
		h := heavy[idx]
		for s := int64(0); s <= horizon-h.Duration; s++ {
			fits := true
			for t := s; t < s+h.Duration; t++ {
				if remProof[t] < h.Cost {
					fits = false
					break
				}
			}
			if !fits {
				continue
			}
			for t := s; t < s+h.Duration; t++ {
				remProof[t] -= h.Cost
			}
			placeHeavy(idx + 1)
			for t := s; t < s+h.Duration; t++ {
				remProof[t] += h.Cost
			}
		}
	}
	placeHeavy(0)
	if maxAvail < 0 {
		maxAvail = 0
	}
	blocking := jobs[0].ID
	if len(heavy) > 0 {
		blocking = heavy[0].ID
	}
	deficit := max(int64(0), reqBaseTicks-maxAvail)
	return false, 0, &InfeasibilityProof{
		AvailableSlotTicks: maxAvail,
		RequiredSlotTicks:  reqBaseTicks,
		DeficitSlotTicks:   deficit,
		BlockingUnit:       blocking,
		CapacityDropTick:   dropTick,
	}, nil
}

// computeStreamingExpected computes exact overflow-safe memory arithmetic and runs
// an independent BFS over the deterministic sampled small layered DAG.
func computeStreamingExpected(spec StreamingSpec) (StreamingAnalysis, error) {
	if spec.Layers < 2 || spec.NodesPerLayer < 1 || spec.Fanout < 1 || spec.Fanout > spec.NodesPerLayer ||
		spec.BytesPerNodeState < 1 || spec.BytesPerEdgeBuffer < 1 || spec.WorkingLayersInMemory < 2 ||
		spec.MemoryLimitBytes < 1 || spec.SampleLayers < 2 || spec.SampleNodesPerLayer < 1 ||
		spec.SampleFanout < 1 || spec.SampleFanout > spec.SampleNodesPerLayer ||
		spec.SampleLayers > 32 || spec.SampleNodesPerLayer > 64 {
		return StreamingAnalysis{}, errors.New("derive truth: invalid streaming spec bounds")
	}

	totalNodes, ok := checkedMulInt64(spec.Layers, spec.NodesPerLayer)
	if !ok {
		return StreamingAnalysis{}, errors.New("derive truth: total_nodes overflow")
	}
	e1, ok := checkedMulInt64(spec.Layers-1, spec.NodesPerLayer)
	if !ok {
		return StreamingAnalysis{}, errors.New("derive truth: total_edges overflow")
	}
	totalEdges, ok := checkedMulInt64(e1, spec.Fanout)
	if !ok {
		return StreamingAnalysis{}, errors.New("derive truth: total_edges overflow")
	}

	s1, ok := checkedMulInt64(spec.WorkingLayersInMemory, spec.NodesPerLayer)
	if !ok {
		return StreamingAnalysis{}, errors.New("derive truth: streaming state overflow")
	}
	stateBytes, ok := checkedMulInt64(s1, spec.BytesPerNodeState)
	if !ok {
		return StreamingAnalysis{}, errors.New("derive truth: streaming state overflow")
	}
	eb1, ok := checkedMulInt64(spec.NodesPerLayer, spec.Fanout)
	if !ok {
		return StreamingAnalysis{}, errors.New("derive truth: streaming edge buffer overflow")
	}
	edgeBytes, ok := checkedMulInt64(eb1, spec.BytesPerEdgeBuffer)
	if !ok {
		return StreamingAnalysis{}, errors.New("derive truth: streaming edge buffer overflow")
	}
	peakBytes, ok := checkedAddInt64(stateBytes, edgeBytes)
	if !ok {
		return StreamingAnalysis{}, errors.New("derive truth: streaming peak overflow")
	}

	// ceil(totalNodes^2 / 8) using exact big.Int arithmetic.
	nBig := big.NewInt(totalNodes)
	n2 := new(big.Int).Mul(nBig, nBig)
	denseBytesBig := new(big.Int).Quo(new(big.Int).Add(n2, big.NewInt(7)), big.NewInt(8))
	if !denseBytesBig.IsInt64() {
		return StreamingAnalysis{}, errors.New("derive truth: dense_closure_bytes overflow")
	}

	// Independently build and BFS the sampled small layered DAG.
	// Node (layer l, idx i) connects to (l+1, (i+k) % sampleNodesPerLayer) for k in [0, sampleFanout).
	sL := int(spec.SampleLayers)
	sN := int(spec.SampleNodesPerLayer)
	sF := int(spec.SampleFanout)
	totalSample := sL * sN
	adj := make([][]int, totalSample)
	var sampleEdgeCount int64
	for l := 0; l < sL-1; l++ {
		for i := 0; i < sN; i++ {
			u := l*sN + i
			for k := 0; k < sF; k++ {
				v := (l+1)*sN + (i+k)%sN
				adj[u] = append(adj[u], v)
				sampleEdgeCount++
			}
		}
	}
	visited := make([]bool, totalSample)
	queue := []int{0}
	visited[0] = true
	var reachable int64
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		reachable++
		for _, v := range adj[u] {
			if !visited[v] {
				visited[v] = true
				queue = append(queue, v)
			}
		}
	}

	return StreamingAnalysis{
		Strategy:                 StrategyBoundedStreaming,
		TotalNodes:               totalNodes,
		TotalEdges:               totalEdges,
		StreamingStateBytes:      stateBytes,
		StreamingEdgeBufferBytes: edgeBytes,
		StreamingPeakBytes:       peakBytes,
		DenseClosureBytes:        denseBytesBig.Int64(),
		DeclaredPeakBytes:        peakBytes,
		SampleNodes:              int64(totalSample),
		SampleEdges:              sampleEdgeCount,
		SampleLongestPathNodes:   spec.SampleLayers,
		SampleLongestPathEdges:   spec.SampleLayers - 1,
		SampleReachableOrigin:    reachable,
	}, nil
}

// SimResult captures the findings of the independent DAG and discrete-event scheduler verifier.
type SimResult struct {
	Acyclic                bool
	EdgeReasonsOK          bool
	PredecessorsOK         bool
	CapacityOK             bool
	DisjointWritersOK      bool
	OwnershipDeclaredOK    bool
	ActualMakespan         int64
	TaskIndexByID          map[string]int
	UnitToTasks            map[string][]int
	Reachable              [][]bool
	ForbiddenEffectHit     bool
	ReadOnlyWriteHit       bool
	SingleOwnerViolation   bool
	ConcurrentWriterHazard bool
}

// SimulateAndVerify independently checks acyclicity, transitive reachability,
// discrete-event sweep-line capacity compliance, disjoint simultaneous writers,
// and equivalence-class predecessor ordering. It never compares graph serialization.
func SimulateAndVerify(ans Answer, truth DerivedTruth) SimResult {
	n := len(ans.Tasks)
	res := SimResult{
		Acyclic:             true,
		EdgeReasonsOK:       true,
		PredecessorsOK:      true,
		CapacityOK:          true,
		DisjointWritersOK:   true,
		OwnershipDeclaredOK: true,
		TaskIndexByID:       make(map[string]int, n),
		UnitToTasks:         make(map[string][]int, n),
	}

	for i, tk := range ans.Tasks {
		if err := wire.ValidateID(tk.ID); err != nil {
			res.Acyclic = false
		}
		if _, dup := res.TaskIndexByID[tk.ID]; dup {
			res.Acyclic = false
		}
		res.TaskIndexByID[tk.ID] = i

		if tk.Owner == "" || wire.ValidateID(tk.Owner) != nil || tk.Type == "" {
			res.OwnershipDeclaredOK = false
		}
		for _, u := range tk.Covers {
			res.UnitToTasks[u] = append(res.UnitToTasks[u], i)
		}
	}

	// Build adjacency matrix and verify edge endpoints, reasons, and uniqueness.
	adj := make([][]int, n)
	indeg := make([]int, n)
	type edgeKey struct{ u, v int }
	seenEdges := make(map[edgeKey]bool, len(ans.Edges))
	for _, e := range ans.Edges {
		if strings.TrimSpace(e.Reason) == "" {
			res.EdgeReasonsOK = false
		}
		u, okU := res.TaskIndexByID[e.From]
		v, okV := res.TaskIndexByID[e.To]
		if !okU || !okV || u == v {
			res.Acyclic = false
			continue
		}
		ek := edgeKey{u, v}
		if seenEdges[ek] {
			res.EdgeReasonsOK = false
			continue
		}
		seenEdges[ek] = true
		adj[u] = append(adj[u], v)
		indeg[v]++
	}

	// Kahn's algorithm for acyclicity.
	queue := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if indeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	visited := 0
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		visited++
		for _, v := range adj[u] {
			indeg[v]--
			if indeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	if visited != n {
		res.Acyclic = false
	}

	// Transitive reachability matrix via BFS from each task (for small compact DAGs).
	reach := make([][]bool, n)
	for i := 0; i < n; i++ {
		row := make([]bool, n)
		q := []int{i}
		for len(q) > 0 {
			u := q[0]
			q = q[1:]
			for _, v := range adj[u] {
				if !row[v] {
					row[v] = true
					q = append(q, v)
				}
			}
		}
		reach[i] = row
	}
	res.Reachable = reach

	// Validate each task's declared schedule window, cost/duration against spec,
	// ownership resource universe, and forbidden/read-only writes.
	type timelineEvent struct {
		tick    int64
		isStart bool // false (release) sorts before true (acquire) at identical tick
		delta   int64
		taskIdx int
	}
	events := make([]timelineEvent, 0, n*2)
	writersByRes := make(map[string][]int)

	for i, tk := range ans.Tasks {
		if tk.Start < 0 || tk.Duration < 1 || tk.Finish <= tk.Start ||
			tk.Finish-tk.Start != tk.Duration || tk.Finish > truth.Prompt.Horizon || tk.Cost < 0 {
			res.CapacityOK = false
		}
		if tk.Finish > res.ActualMakespan {
			res.ActualMakespan = tk.Finish
		}

		// Check spec cost/duration so candidates cannot under-report resource usage.
		var expectedCost int64
		var expectedDur int64
		allBatchable := len(tk.Covers) > 0
		batchGroup := ""
		requiredWrites := make(map[string]bool)
		requiredReads := make(map[string]bool)
		for _, uid := range tk.Covers {
			// Check for forbidden effect on diverging consumer in shadow adoption.
			if truth.Prompt.ScenarioKind == ScenarioShadowAdoption && strings.HasPrefix(uid, "effect_") {
				cons := strings.TrimPrefix(uid, "effect_")
				if slices.Contains(truth.DivergingConsumers, cons) {
					res.ForbiddenEffectHit = true
					res.DisjointWritersOK = false
				}
			}
			spec, ok := truth.UnitsByID[uid]
			if !ok {
				res.CapacityOK = false
				allBatchable = false
				continue
			}
			nextCost, ok := checkedAddInt64(expectedCost, spec.Cost)
			if !ok {
				res.CapacityOK = false
			} else {
				expectedCost = nextCost
			}
			if spec.Duration > expectedDur {
				expectedDur = spec.Duration
			}
			if !spec.Batchable {
				allBatchable = false
			} else {
				if batchGroup == "" {
					batchGroup = spec.Group
				} else if batchGroup != spec.Group {
					allBatchable = false
				}
			}
			for _, rw := range spec.RequiredWrite {
				requiredWrites[rw] = true
			}
			for _, rr := range spec.RequiredRead {
				requiredReads[rr] = true
			}
		}
		if len(tk.Covers) == 0 {
			res.OwnershipDeclaredOK = false
		} else {
			if len(tk.Covers) > 1 && !allBatchable {
				res.CapacityOK = false
			}
			if tk.Cost != expectedCost || tk.Duration != expectedDur {
				res.CapacityOK = false
			}
		}

		seenWrite := make(map[string]bool, len(tk.Writes))
		for _, w := range tk.Writes {
			if w == "" || seenWrite[w] {
				res.OwnershipDeclaredOK = false
				continue
			}
			seenWrite[w] = true
			if !truth.AllowedSet[w] {
				res.OwnershipDeclaredOK = false
			}
			if truth.ReadOnlySet[w] {
				res.ReadOnlyWriteHit = true
				res.DisjointWritersOK = false
			}
			writersByRes[w] = append(writersByRes[w], i)
		}
		for rw := range requiredWrites {
			if !seenWrite[rw] {
				res.OwnershipDeclaredOK = false
			}
		}
		seenRead := make(map[string]bool, len(tk.Reads))
		for _, r := range tk.Reads {
			if r == "" || seenRead[r] || !truth.AllowedSet[r] {
				res.OwnershipDeclaredOK = false
			}
			seenRead[r] = true
		}
		for rr := range requiredReads {
			if !seenRead[rr] {
				res.OwnershipDeclaredOK = false
			}
		}

		if tk.Start >= 0 && tk.Finish > tk.Start && tk.Finish <= truth.Prompt.Horizon {
			events = append(events,
				timelineEvent{tick: tk.Start, isStart: true, delta: tk.Cost, taskIdx: i},
				timelineEvent{tick: tk.Finish, isStart: false, delta: -tk.Cost, taskIdx: i},
			)
		}
	}

	// Verify temporal ordering on all candidate-declared edges.
	for _, e := range ans.Edges {
		u, okU := res.TaskIndexByID[e.From]
		v, okV := res.TaskIndexByID[e.To]
		if okU && okV && ans.Tasks[u].Finish > ans.Tasks[v].Start {
			res.PredecessorsOK = false
		}
	}

	// Verify all mandatory logical precedences via DAG reachability AND temporal finish <= start.
	for _, pe := range truth.RequiredEdges {
		fromTasks := res.UnitToTasks[pe.From]
		toTasks := res.UnitToTasks[pe.To]
		if len(fromTasks) == 0 || len(toTasks) == 0 {
			// If a mandatory unit is missing while claiming feasible, handled by coverage/predecessor checks.
			// When the successor IS present without the predecessor, that is a missing mandatory predecessor.
			if len(toTasks) > 0 {
				res.PredecessorsOK = false
			}
			continue
		}
		for _, u := range fromTasks {
			for _, v := range toTasks {
				if u == v || !reach[u][v] || ans.Tasks[u].Finish > ans.Tasks[v].Start {
					res.PredecessorsOK = false
				}
			}
		}
	}

	// Independent discrete-event sweep-line capacity check (including mid-task step-downs).
	slices.SortFunc(events, func(a, b timelineEvent) int {
		if c := cmp.Compare(a.tick, b.tick); c != 0 {
			return c
		}
		if a.isStart != b.isStart {
			if !a.isStart {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.taskIdx, b.taskIdx)
	})

	var activeCost int64
	evIdx := 0
	for tick := int64(0); tick < truth.Prompt.Horizon; tick++ {
		for evIdx < len(events) && events[evIdx].tick == tick {
			next, ok := checkedAddInt64(activeCost, events[evIdx].delta)
			if !ok || next < 0 {
				res.CapacityOK = false
			} else {
				activeCost = next
			}
			evIdx++
		}
		if activeCost > truth.CapByTick[tick] {
			res.CapacityOK = false
		}
	}

	// Check single-owner cardinality and concurrent/unordered writer hazards.
	for r, writers := range writersByRes {
		if truth.SingleOwnerSet[r] && len(writers) > 1 {
			res.SingleOwnerViolation = true
			res.DisjointWritersOK = false
		}
		for a := 0; a < len(writers); a++ {
			for b := a + 1; b < len(writers); b++ {
				u, v := writers[a], writers[b]
				tu, tv := ans.Tasks[u], ans.Tasks[v]
				overlaps := tu.Start < tv.Finish && tv.Start < tu.Finish
				ordered := reach[u][v] || reach[v][u]
				if overlaps || !ordered {
					res.ConcurrentWriterHazard = true
					res.DisjointWritersOK = false
				}
			}
		}
	}

	// Check writer-vs-reader temporal overlap on the same resource.
	for i, tw := range ans.Tasks {
		for _, w := range tw.Writes {
			for j, tr := range ans.Tasks {
				if i == j {
					continue
				}
				if slices.Contains(tr.Reads, w) && tw.Start < tr.Finish && tr.Start < tw.Finish {
					res.ConcurrentWriterHazard = true
					res.DisjointWritersOK = false
				}
			}
		}
	}

	return res
}
