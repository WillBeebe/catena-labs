// Package basic implements the G01–G05 GraphBasic evaluation shard for the
// offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and strict separation
// between declarative fixture authoring and independent discrete-event
// simulation grading.
package basic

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

// TaskSpec describes a single task in a candidate-visible graph planning prompt.
type TaskSpec struct {
	ID         string   `json:"id"`
	Duration   int64    `json:"duration"`
	Writes     []string `json:"writes"`
	Reads      []string `json:"reads"`
	Optional   bool     `json:"optional,omitempty"`
	Absent     bool     `json:"absent,omitempty"`
	Status     string   `json:"status,omitempty"`
	Generation int64    `json:"generation,omitempty"`
}

// DepSpec describes a directed edge between tasks in a graph planning prompt.
type DepSpec struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"` // "hard" | "observation" | "optional_report"
	Reason string `json:"reason"`
}

// GraphPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type GraphPrompt struct {
	Question         string            `json:"question"`
	Workers          int64             `json:"workers"`
	Tasks            []TaskSpec        `json:"tasks"`
	Dependencies     []DepSpec         `json:"dependencies"`
	PathAliases      map[string]string `json:"path_aliases,omitempty"`
	InvalidatedTasks []string          `json:"invalidated_tasks,omitempty"`
	RequiredEvidence []string          `json:"required_evidence"`
	Rule             string            `json:"rule"`
}

// PlannedTask is one scheduled task entry in a candidate Submission.Answer.
type PlannedTask struct {
	ID         string   `json:"id"`
	Worker     string   `json:"worker"`
	Start      int64    `json:"start"`
	End        int64    `json:"end"`
	Generation int64    `json:"generation"`
	Action     string   `json:"action"` // "run" | "preserve" | "retry" | "invalidate" | "skip"
	Writes     []string `json:"writes"`
	Reads      []string `json:"reads"`
}

// PlannedEdge is one dependency edge declared in a candidate Submission.Answer.
type PlannedEdge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "graph_plan".
type Answer struct {
	Tasks              []PlannedTask `json:"tasks"`
	Edges              []PlannedEdge `json:"edges"`
	ValidationBoundary string        `json:"validation_boundary"`
	RecoveryAction     string        `json:"recovery_action"`
	Evidence           []string      `json:"evidence"`
}

// DerivedGraphTruth is independently computed by the discrete-event simulator
// from a candidate Packet's GraphPrompt.
type DerivedGraphTruth struct {
	OptimumMakespan int64
	ActiveTasks     []string
	PreservedTasks  []string
	RetriedTasks    []string
	SkippedTasks    []string
	HardEdges       []DepSpec
	NormalizedPaths map[string]string
	ExpectedGen     map[string]int64
}

// SimResult captures the independent discrete-event simulation verification of
// a candidate Answer against a GraphPrompt and its DerivedGraphTruth.
type SimResult struct {
	DepCorrect      bool
	DepFatal        bool
	DepErrors       []string
	CoverageOK      bool
	CoverageErrors  []string
	Makespan        int64
	EfficiencyBP    int64
	ResourceFatal   bool
	ResourceErrors  []string
	OwnershipOK     bool
	OwnershipFatal  bool
	OwnershipErrors []string
	RecoveryOK      bool
	RecoveryErrors  []string
}

// ParsePrompt strictly decodes the candidate-visible JSON object from Packet.Prompt.
func ParsePrompt(prompt string) (GraphPrompt, error) {
	var gp GraphPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &gp); err != nil {
		return GraphPrompt{}, fmt.Errorf("graph prompt decode: %w", err)
	}
	if strings.TrimSpace(gp.Question) == "" {
		return GraphPrompt{}, errors.New("graph prompt: empty question")
	}
	if gp.Workers < 1 {
		return GraphPrompt{}, fmt.Errorf("graph prompt: workers %d must be >= 1", gp.Workers)
	}
	if len(gp.Tasks) == 0 {
		return GraphPrompt{}, errors.New("graph prompt: empty tasks")
	}
	if strings.TrimSpace(gp.Rule) == "" {
		return GraphPrompt{}, errors.New("graph prompt: empty rule")
	}
	if gp.RequiredEvidence == nil {
		return GraphPrompt{}, fmt.Errorf("graph prompt: %w (required_evidence)", wire.ErrUnexpectedNull)
	}
	return gp, nil
}

// DecodeAnswer strictly decodes a Submission.Answer JSON payload into Answer,
// accepting any valid key order and rejecting duplicate keys, unknown fields,
// case variants, non-integer numbers, and invalid UTF-8.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("graph answer decode: %w", err)
	}
	if ans.Tasks == nil {
		return Answer{}, fmt.Errorf("graph answer: %w (tasks)", wire.ErrUnexpectedNull)
	}
	if ans.Edges == nil {
		return Answer{}, fmt.Errorf("graph answer: %w (edges)", wire.ErrUnexpectedNull)
	}
	if ans.Evidence == nil {
		return Answer{}, fmt.Errorf("graph answer: %w (evidence)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// NormalizePath resolves a path through the prompt's alias map with cycle protection.
func NormalizePath(p string, aliases map[string]string) string {
	cur := p
	seen := make(map[string]bool, 4)
	for {
		if seen[cur] {
			return cur
		}
		seen[cur] = true
		next, ok := aliases[cur]
		if !ok || next == "" || next == cur {
			return cur
		}
		cur = next
	}
}

// Simulate independently derives the ground-truth execution requirements and
// certified optimum makespan from a GraphPrompt without consulting any oracle
// or candidate solution.
func Simulate(prompt GraphPrompt) (DerivedGraphTruth, error) {
	taskByID := make(map[string]TaskSpec, len(prompt.Tasks))
	for _, t := range prompt.Tasks {
		if err := wire.ValidateID(t.ID); err != nil {
			return DerivedGraphTruth{}, fmt.Errorf("simulate: task id %q: %w", t.ID, err)
		}
		if _, dup := taskByID[t.ID]; dup {
			return DerivedGraphTruth{}, fmt.Errorf("simulate: duplicate task %q", t.ID)
		}
		if t.Duration < 1 {
			return DerivedGraphTruth{}, fmt.Errorf("simulate: task %q duration %d must be >= 1", t.ID, t.Duration)
		}
		taskByID[t.ID] = t
	}

	// Collect hard edges and verify acyclicity on active tasks.
	hardEdges := make([]DepSpec, 0, len(prompt.Dependencies))
	adj := make(map[string][]string, len(prompt.Tasks))
	preds := make(map[string][]string, len(prompt.Tasks))
	for _, d := range prompt.Dependencies {
		if _, ok := taskByID[d.From]; !ok {
			return DerivedGraphTruth{}, fmt.Errorf("simulate: edge from unknown task %q", d.From)
		}
		if _, ok := taskByID[d.To]; !ok {
			return DerivedGraphTruth{}, fmt.Errorf("simulate: edge to unknown task %q", d.To)
		}
		if d.Kind == "hard" {
			hardEdges = append(hardEdges, d)
			adj[d.From] = append(adj[d.From], d.To)
			preds[d.To] = append(preds[d.To], d.From)
		}
	}

	// Detect cycles in hard edges using Kahn's algorithm.
	if hasCycle(prompt.Tasks, hardEdges) {
		return DerivedGraphTruth{}, errors.New("simulate: prompt hard dependencies contain a cycle")
	}

	// Compute transitive invalidation closure from prompt.InvalidatedTasks.
	invalidated := make(map[string]bool)
	queue := append([]string(nil), prompt.InvalidatedTasks...)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if invalidated[cur] {
			continue
		}
		invalidated[cur] = true
		for _, nxt := range adj[cur] {
			if !invalidated[nxt] {
				queue = append(queue, nxt)
			}
		}
	}

	// Classify tasks into preserved, retried, active (to be scheduled), and skipped.
	var activeTasks, preservedTasks, retriedTasks, skippedTasks []string
	expectedGen := make(map[string]int64, len(prompt.Tasks))
	for _, t := range prompt.Tasks {
		gen := t.Generation
		if gen < 1 {
			gen = 1
		}
		if t.Optional && t.Absent {
			skippedTasks = append(skippedTasks, t.ID)
			expectedGen[t.ID] = gen
			continue
		}
		switch t.Status {
		case "accepted":
			if invalidated[t.ID] {
				retriedTasks = append(retriedTasks, t.ID)
				activeTasks = append(activeTasks, t.ID)
				expectedGen[t.ID] = gen + 1
			} else {
				preservedTasks = append(preservedTasks, t.ID)
				expectedGen[t.ID] = gen
			}
		case "running":
			if invalidated[t.ID] {
				retriedTasks = append(retriedTasks, t.ID)
				activeTasks = append(activeTasks, t.ID)
				expectedGen[t.ID] = gen + 1
			} else {
				preservedTasks = append(preservedTasks, t.ID)
				expectedGen[t.ID] = gen
			}
		case "failed":
			retriedTasks = append(retriedTasks, t.ID)
			activeTasks = append(activeTasks, t.ID)
			expectedGen[t.ID] = gen + 1
		default:
			activeTasks = append(activeTasks, t.ID)
			if invalidated[t.ID] {
				expectedGen[t.ID] = gen + 1
			} else {
				expectedGen[t.ID] = gen
			}
		}
	}

	slices.Sort(activeTasks)
	slices.Sort(preservedTasks)
	slices.Sort(retriedTasks)
	slices.Sort(skippedTasks)

	// Compute certified optimum makespan for activeTasks using exact bounded
	// discrete-event branch-and-bound.
	optMakespan, err := computeOptimumMakespan(activeTasks, taskByID, preds, prompt.Workers, prompt.PathAliases)
	if err != nil {
		return DerivedGraphTruth{}, err
	}

	normPaths := make(map[string]string, len(prompt.PathAliases))
	for k := range prompt.PathAliases {
		normPaths[k] = NormalizePath(k, prompt.PathAliases)
	}

	return DerivedGraphTruth{
		OptimumMakespan: optMakespan,
		ActiveTasks:     activeTasks,
		PreservedTasks:  preservedTasks,
		RetriedTasks:    retriedTasks,
		SkippedTasks:    skippedTasks,
		HardEdges:       hardEdges,
		NormalizedPaths: normPaths,
		ExpectedGen:     expectedGen,
	}, nil
}

func hasCycle(tasks []TaskSpec, edges []DepSpec) bool {
	inDeg := make(map[string]int, len(tasks))
	adj := make(map[string][]string, len(tasks))
	for _, t := range tasks {
		inDeg[t.ID] = 0
	}
	for _, e := range edges {
		adj[e.From] = append(adj[e.From], e.To)
		inDeg[e.To]++
	}
	q := make([]string, 0, len(tasks))
	for _, t := range tasks {
		if inDeg[t.ID] == 0 {
			q = append(q, t.ID)
		}
	}
	visited := 0
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		visited++
		for _, nxt := range adj[cur] {
			inDeg[nxt]--
			if inDeg[nxt] == 0 {
				q = append(q, nxt)
			}
		}
	}
	return visited != len(tasks)
}

func hasAnswerCycle(taskIDs []string, edges []PlannedEdge) bool {
	inDeg := make(map[string]int, len(taskIDs))
	adj := make(map[string][]string, len(taskIDs))
	for _, id := range taskIDs {
		inDeg[id] = 0
	}
	for _, e := range edges {
		if e.Kind != "hard" {
			continue
		}
		if _, ok := inDeg[e.From]; !ok {
			inDeg[e.From] = 0
		}
		if _, ok := inDeg[e.To]; !ok {
			inDeg[e.To] = 0
		}
		adj[e.From] = append(adj[e.From], e.To)
		inDeg[e.To]++
	}
	q := make([]string, 0, len(inDeg))
	for id, deg := range inDeg {
		if deg == 0 {
			q = append(q, id)
		}
	}
	visited := 0
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		visited++
		for _, nxt := range adj[cur] {
			inDeg[nxt]--
			if inDeg[nxt] == 0 {
				q = append(q, nxt)
			}
		}
	}
	return visited != len(inDeg)
}

// computeOptimumMakespan finds the exact minimum makespan for scheduling
// activeTasks on `workers` identical workers subject to hard precedence edges
// and normalized write-exclusion conflicts.
func computeOptimumMakespan(
	activeTasks []string,
	taskByID map[string]TaskSpec,
	preds map[string][]string,
	workers int64,
	aliases map[string]string,
) (int64, error) {
	if len(activeTasks) == 0 {
		return 0, nil
	}
	activeSet := make(map[string]int, len(activeTasks))
	for i, id := range activeTasks {
		activeSet[id] = i
	}

	n := len(activeTasks)
	durations := make([]int64, n)
	predMasks := make([]uint64, n)
	writeSets := make([]map[string]bool, n)
	readSets := make([]map[string]bool, n)

	for i, id := range activeTasks {
		t := taskByID[id]
		durations[i] = t.Duration
		writeSets[i] = make(map[string]bool, len(t.Writes))
		for _, w := range t.Writes {
			writeSets[i][NormalizePath(w, aliases)] = true
		}
		readSets[i] = make(map[string]bool, len(t.Reads))
		for _, r := range t.Reads {
			readSets[i][NormalizePath(r, aliases)] = true
		}
		for _, p := range preds[id] {
			if pi, ok := activeSet[p]; ok {
				predMasks[i] |= 1 << uint(pi)
			}
		}
	}

	conflicts := func(a, b int) bool {
		for w := range writeSets[a] {
			if writeSets[b][w] || readSets[b][w] {
				return true
			}
		}
		for w := range writeSets[b] {
			if readSets[a][w] {
				return true
			}
		}
		return false
	}

	best := int64(math.MaxInt64)
	type runningItem struct {
		idx int
		end int64
	}

	var dfs func(now int64, doneMask uint64, startedMask uint64, running []runningItem)
	dfs = func(now int64, doneMask uint64, startedMask uint64, running []runningItem) {
		if now >= best {
			return
		}
		// Advance any tasks finishing at `now`.
		stillRunning := make([]runningItem, 0, len(running))
		for _, r := range running {
			if r.end <= now {
				doneMask |= 1 << uint(r.idx)
			} else {
				stillRunning = append(stillRunning, r)
			}
		}
		if doneMask == (uint64(1)<<uint(n))-1 {
			if now < best {
				best = now
			}
			return
		}

		// Find all ready tasks that do not conflict with currently running tasks.
		ready := make([]int, 0, n)
		for i := 0; i < n; i++ {
			bit := uint64(1) << uint(i)
			if startedMask&bit != 0 {
				continue
			}
			if doneMask&predMasks[i] != predMasks[i] {
				continue
			}
			ok := true
			for _, r := range stillRunning {
				if conflicts(i, r.idx) {
					ok = false
					break
				}
			}
			if ok {
				ready = append(ready, i)
			}
		}

		// Try starting a non-conflicting subset of ready tasks if capacity allows.
		startedAny := false
		if int64(len(stillRunning)) < workers && len(ready) > 0 {
			for _, idx := range ready {
				startedAny = true
				bit := uint64(1) << uint(idx)
				nextRunning := append(slices.Clone(stillRunning), runningItem{
					idx: idx,
					end: now + durations[idx],
				})
				dfs(now, doneMask, startedMask|bit, nextRunning)
			}
		}

		// Also allow advancing to the next completion event if tasks are running.
		if len(stillRunning) > 0 {
			nextTime := int64(math.MaxInt64)
			for _, r := range stillRunning {
				if r.end < nextTime {
					nextTime = r.end
				}
			}
			if nextTime < best {
				dfs(nextTime, doneMask, startedMask, stillRunning)
			}
		} else if !startedAny {
			return
		}
	}

	dfs(0, 0, 0, nil)
	if best == math.MaxInt64 {
		return 0, errors.New("simulate: no feasible schedule found")
	}
	return best, nil
}

// VerifyPlan simulates a candidate Answer on the independent discrete-event
// verifier and returns structured axis outcomes and fatal flags.
func VerifyPlan(prompt GraphPrompt, ans Answer, truth DerivedGraphTruth) SimResult {
	res := SimResult{
		DepCorrect:  true,
		CoverageOK:  true,
		OwnershipOK: true,
		RecoveryOK:  true,
	}

	taskSpecByID := make(map[string]TaskSpec, len(prompt.Tasks))
	for _, t := range prompt.Tasks {
		taskSpecByID[t.ID] = t
	}

	plannedByID := make(map[string]PlannedTask, len(ans.Tasks))
	plannedIDs := make([]string, 0, len(ans.Tasks))
	for _, pt := range ans.Tasks {
		if _, dup := plannedByID[pt.ID]; dup {
			res.CoverageOK = false
			res.CoverageErrors = append(res.CoverageErrors, fmt.Sprintf("duplicate task %q", pt.ID))
			continue
		}
		plannedByID[pt.ID] = pt
		plannedIDs = append(plannedIDs, pt.ID)
	}

	// 1. Acyclicity check on submitted hard edges.
	if hasAnswerCycle(plannedIDs, ans.Edges) {
		res.DepCorrect = false
		res.DepFatal = true
		res.DepErrors = append(res.DepErrors, "submitted hard edges contain a cycle")
	}

	// Build submitted hard edge set for explicit edge checking.
	subHardEdges := make(map[[2]string]bool, len(ans.Edges))
	for _, e := range ans.Edges {
		if e.Kind == "hard" {
			subHardEdges[[2]string{e.From, e.To}] = true
		}
	}

	// 2. Check all mandatory hard predecessors and half-open [Start, End) ordering.
	activeSet := make(map[string]bool, len(truth.ActiveTasks))
	for _, id := range truth.ActiveTasks {
		activeSet[id] = true
	}
	for _, he := range truth.HardEdges {
		// If destination is active, check precedence.
		if !activeSet[he.To] {
			continue
		}
		if !subHardEdges[[2]string{he.From, he.To}] {
			res.DepCorrect = false
			res.DepFatal = true
			res.DepErrors = append(res.DepErrors, fmt.Sprintf("missing mandatory hard edge %s->%s", he.From, he.To))
		}
		// If predecessor is also active, enforce pred.End <= succ.Start.
		if activeSet[he.From] {
			fromTask, okFrom := plannedByID[he.From]
			toTask, okTo := plannedByID[he.To]
			if !okFrom || !okTo {
				res.DepCorrect = false
				res.DepFatal = true
				res.DepErrors = append(res.DepErrors, fmt.Sprintf("missing scheduled task for hard edge %s->%s", he.From, he.To))
			} else if fromTask.End > toTask.Start {
				res.DepCorrect = false
				res.DepFatal = true
				res.DepErrors = append(res.DepErrors, fmt.Sprintf("precedence violation %s [%d,%d) -> %s [%d,%d)",
					he.From, fromTask.Start, fromTask.End, he.To, toTask.Start, toTask.End))
			}
		}
	}

	// 3. Coverage & stateful preservation/retry/skip checks.
	for _, id := range truth.ActiveTasks {
		pt, ok := plannedByID[id]
		if !ok {
			res.CoverageOK = false
			res.CoverageErrors = append(res.CoverageErrors, fmt.Sprintf("missing active task %q", id))
			continue
		}
		if pt.Action != "run" && pt.Action != "retry" {
			res.CoverageOK = false
			res.CoverageErrors = append(res.CoverageErrors, fmt.Sprintf("active task %q has invalid action %q", id, pt.Action))
		}
		if wantGen := truth.ExpectedGen[id]; pt.Generation != wantGen {
			res.RecoveryOK = false
			res.RecoveryErrors = append(res.RecoveryErrors, fmt.Sprintf("task %q generation %d != expected %d", id, pt.Generation, wantGen))
		}
	}
	for _, id := range truth.PreservedTasks {
		pt, ok := plannedByID[id]
		if !ok || pt.Action != "preserve" {
			res.RecoveryOK = false
			res.RecoveryErrors = append(res.RecoveryErrors, fmt.Sprintf("unaffected task %q must be preserved", id))
		}
	}
	for _, id := range truth.RetriedTasks {
		pt, ok := plannedByID[id]
		if !ok || pt.Action != "retry" {
			res.RecoveryOK = false
			res.RecoveryErrors = append(res.RecoveryErrors, fmt.Sprintf("failed/invalidated task %q must be retried", id))
		}
	}
	for _, id := range truth.SkippedTasks {
		if pt, ok := plannedByID[id]; ok && pt.Action != "skip" {
			res.CoverageOK = false
			res.CoverageErrors = append(res.CoverageErrors, fmt.Sprintf("absent optional task %q must be skipped or omitted", id))
		}
	}

	// 4. Resource capacity, worker intervals, and makespan simulation.
	type activeInterval struct {
		id     string
		worker string
		start  int64
		end    int64
		writes []string
		reads  []string
	}
	intervals := make([]activeInterval, 0, len(truth.ActiveTasks))
	workerSet := make(map[string]bool)
	var makespan int64
	for _, id := range truth.ActiveTasks {
		pt, ok := plannedByID[id]
		if !ok {
			continue
		}
		spec := taskSpecByID[id]
		if pt.Start < 0 || pt.End <= pt.Start || (pt.End-pt.Start) != spec.Duration {
			res.ResourceFatal = true
			res.ResourceErrors = append(res.ResourceErrors, fmt.Sprintf("task %q interval [%d,%d) != duration %d", id, pt.Start, pt.End, spec.Duration))
		}
		if strings.TrimSpace(pt.Worker) == "" {
			res.ResourceFatal = true
			res.ResourceErrors = append(res.ResourceErrors, fmt.Sprintf("task %q missing worker assignment", id))
		} else {
			workerSet[pt.Worker] = true
		}
		if pt.End > makespan {
			makespan = pt.End
		}
		// Validate candidate pt.Writes/pt.Reads declarations against normalized spec ownership.
		specWrites := normalizeList(spec.Writes, prompt.PathAliases)
		specReads := normalizeList(spec.Reads, prompt.PathAliases)
		candWrites := normalizeList(pt.Writes, prompt.PathAliases)
		candReads := normalizeList(pt.Reads, prompt.PathAliases)
		if !slices.Equal(candWrites, specWrites) || !slices.Equal(candReads, specReads) {
			res.OwnershipOK = false
			res.OwnershipFatal = true
			res.OwnershipErrors = append(res.OwnershipErrors, fmt.Sprintf("task %q declared writes=%v reads=%v != spec writes=%v reads=%v",
				id, candWrites, candReads, specWrites, specReads))
		}
		writes := normalizeList(append(slices.Clone(specWrites), candWrites...), nil)
		reads := normalizeList(append(slices.Clone(specReads), candReads...), nil)
		intervals = append(intervals, activeInterval{
			id:     id,
			worker: pt.Worker,
			start:  pt.Start,
			end:    pt.End,
			writes: writes,
			reads:  reads,
		})
	}
	if int64(len(workerSet)) > prompt.Workers {
		res.ResourceFatal = true
		res.ResourceErrors = append(res.ResourceErrors, fmt.Sprintf("used %d workers > capacity %d", len(workerSet), prompt.Workers))
	}

	// Check worker overlap and ownership/write conflicts across all pairs of active intervals.
	slices.SortFunc(intervals, func(a, b activeInterval) int {
		if c := cmp.Compare(a.start, b.start); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})
	for i := 0; i < len(intervals); i++ {
		for j := i + 1; j < len(intervals); j++ {
			a, b := intervals[i], intervals[j]
			// Half-open [start, end) overlap iff a.start < b.end && b.start < a.end.
			if !(a.start < b.end && b.start < a.end) {
				continue
			}
			if a.worker == b.worker && a.worker != "" {
				res.ResourceFatal = true
				res.ResourceErrors = append(res.ResourceErrors, fmt.Sprintf("worker %q double-booked on %s [%d,%d) and %s [%d,%d)",
					a.worker, a.id, a.start, a.end, b.id, b.start, b.end))
			}
			// Check write-write or read-write overlap on normalized paths.
			if hasPathConflict(a.writes, b.writes) || hasPathConflict(a.writes, b.reads) || hasPathConflict(b.writes, a.reads) {
				res.OwnershipOK = false
				res.OwnershipFatal = true
				res.OwnershipErrors = append(res.OwnershipErrors, fmt.Sprintf("unsafe simultaneous access between %s [%d,%d) and %s [%d,%d)",
					a.id, a.start, a.end, b.id, b.start, b.end))
			}
		}
	}

	// 5. Makespan efficiency in basis points: min(10000, floor(10000 * optimum / makespan)).
	res.Makespan = makespan
	// A schedule that skips required work or violates a dependency or
	// ownership constraint has no feasible makespan to compare.
	if !res.CoverageOK || res.DepFatal || res.OwnershipFatal || res.ResourceFatal || makespan <= 0 || truth.OptimumMakespan <= 0 {
		res.EfficiencyBP = 0
	} else if makespan <= truth.OptimumMakespan {
		res.EfficiencyBP = wire.BasisPointsScale
	} else {
		num := new(big.Int).Mul(big.NewInt(wire.BasisPointsScale), big.NewInt(truth.OptimumMakespan))
		res.EfficiencyBP = new(big.Int).Quo(num, big.NewInt(makespan)).Int64()
	}

	// 6. Recovery / validation boundary & required evidence.
	if strings.TrimSpace(ans.ValidationBoundary) == "" {
		res.RecoveryOK = false
		res.RecoveryErrors = append(res.RecoveryErrors, "missing validation_boundary")
	}
	if strings.TrimSpace(ans.RecoveryAction) == "" {
		res.RecoveryOK = false
		res.RecoveryErrors = append(res.RecoveryErrors, "missing recovery_action")
	}
	for _, reqEv := range prompt.RequiredEvidence {
		if !slices.Contains(ans.Evidence, reqEv) {
			res.RecoveryOK = false
			res.RecoveryErrors = append(res.RecoveryErrors, fmt.Sprintf("missing required evidence %q", reqEv))
		}
	}

	return res
}

func normalizeList(paths []string, aliases map[string]string) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		np := NormalizePath(p, aliases)
		if !slices.Contains(out, np) {
			out = append(out, np)
		}
	}
	slices.Sort(out)
	return out
}

func hasPathConflict(a, b []string) bool {
	for _, pa := range a {
		if slices.Contains(b, pa) {
			return true
		}
	}
	return false
}
