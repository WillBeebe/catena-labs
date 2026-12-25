package replay

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const (
	// GraphSchemaVersion identifies the canonical Ada 07 executable graph manifest schema.
	GraphSchemaVersion = "ada07-graph/v1"

	// EdgeInterfaceOnly allows a child to proceed when the parent advanced or
	// supplies an explicitly declared and verified fallback / offline substitute.
	EdgeInterfaceOnly = "interface_only"

	// EdgeRequiresWin requires the parent to produce a verified advance decision
	// (no fallback or offline substitute is accepted).
	EdgeRequiresWin = "requires_win"

	// NodeStatusReady marks a node whose dependencies are all satisfied and has no outcome yet.
	NodeStatusReady = "ready"

	// NodeStatusBlocked marks a node waiting on one or more parent contracts.
	NodeStatusBlocked = "blocked"

	// NodeStatusCompleted marks a node that already recorded a settled outcome.
	NodeStatusCompleted = "completed"

	// MaxAllowedAttempts bounds retry limits on every graph node to reject unbounded retries.
	MaxAllowedAttempts = 10
)

// EvidenceClass categorizes the validation environment required to settle a node.
const (
	EvidenceOfflineDeterministic = "offline_deterministic"
	EvidenceHumanClips           = "human_clips"
	EvidenceLiveInference        = "live_inference"
	EvidenceHardwareDevice       = "hardware_device"
	EvidenceBlindPanel           = "blind_panel"
)

var validEvidenceClasses = map[string]bool{
	EvidenceOfflineDeterministic: true,
	EvidenceHumanClips:           true,
	EvidenceLiveInference:        true,
	EvidenceHardwareDevice:       true,
	EvidenceBlindPanel:           true,
}

var validEvidenceDecisions = map[string]bool{
	DecisionAdvance:      true,
	DecisionRetire:       true,
	DecisionInconclusive: true,
	DecisionBlocked:      true,
}

var reGraphID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}$`)

// GraphManifest is the versioned, typed experiment dependency graph for Ada 07.
type GraphManifest struct {
	SchemaVersion string      `json:"schema_version"`
	Campaign      string      `json:"campaign"`
	ReportSchema  string      `json:"report_schema"`
	FariGate      string      `json:"fari_gate"`
	Nodes         []GraphNode `json:"nodes"`
}

// GraphNode pins the intervention, control, dependencies, runner, evidence class,
// resource limits, Fari gate, fallback, rollback, and report schema for one node.
type GraphNode struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Track          string            `json:"track"`
	Wave           int               `json:"wave"`
	Intervention   string            `json:"intervention"`
	Control        string            `json:"control"`
	Dependencies   []GraphEdge       `json:"dependencies,omitempty"`
	Runner         GraphRunner       `json:"runner"`
	EvidenceClass  string            `json:"evidence_class"`
	ResourceLimits ResourceLimits    `json:"resource_limits"`
	FariGate       string            `json:"fari_gate"`
	Fallback       *FallbackContract `json:"fallback,omitempty"`
	Rollback       RollbackSpec      `json:"rollback"`
	ReportSchema   string            `json:"report_schema"`
	Terminal       bool              `json:"terminal,omitempty"`
}

// GraphEdge encodes a typed parent dependency edge (`interface_only` vs `requires_win`),
// the consumed parent capability, and any explicitly declared substitute or fallback.
type GraphEdge struct {
	Parent            string `json:"parent"`
	Kind              string `json:"kind"`
	Capability        string `json:"capability"`
	OfflineSubstitute string `json:"offline_substitute,omitempty"`
	FallbackRef       string `json:"fallback_ref,omitempty"`
}

// GraphRunner identifies the CLI subcommand and package implementing the node.
type GraphRunner struct {
	Subcommand string `json:"subcommand"`
	StudyID    string `json:"study_id"`
	Package    string `json:"package"`
}

// ResourceLimits bounds attempts, concurrency, runtime, and inference slot usage.
type ResourceLimits struct {
	MaxAttempts           int  `json:"max_attempts"`
	MaxWorkers            int  `json:"max_workers"`
	TimeoutSeconds        int  `json:"timeout_seconds"`
	RequiresInferenceSlot bool `json:"requires_inference_slot"`
}

// FallbackContract names an explicitly approved substitute contract when a parent
// fails, retires, or lacks human/hardware evidence for offline descendants.
type FallbackContract struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

// RollbackSpec pins the feature switch and command to undo a node's intervention.
type RollbackSpec struct {
	Switch  string `json:"switch"`
	Command string `json:"command"`
}

// NodeEvidence represents observed read-only evidence for one graph node.
// Entries with HistoricalImport=true are display-only historical records imported
// from earlier snapshots; they never mark a node completed and never satisfy
// downstream parent edges (win, offline_substitute, or fallback) until
// independently revalidated as current campaign evidence.
type NodeEvidence struct {
	ID               string `json:"id"`
	RunID            string `json:"run_id,omitempty"`
	Decision         string `json:"decision"`
	CodeRevision     string `json:"code_revision,omitempty"`
	VerifiedFallback string `json:"verified_fallback,omitempty"`
	Source           string `json:"source,omitempty"`
	HistoricalImport bool   `json:"historical_import,omitempty"`
}

// IsCurrent reports whether e represents current campaign evidence eligible to
// mark a node completed or satisfy downstream parent contracts.
func (e NodeEvidence) IsCurrent() bool {
	return !e.HistoricalImport
}

// HistoricalOutcome captures display-only historical evidence imported from a
// prior results snapshot. It is kept strictly separate from current completion
// and readiness state.
type HistoricalOutcome struct {
	RunID        string `json:"run_id,omitempty"`
	Decision     string `json:"decision"`
	CodeRevision string `json:"code_revision,omitempty"`
	Source       string `json:"source,omitempty"`
}

// EdgeStatus captures the side-effect-free readiness status of one parent edge.
type EdgeStatus struct {
	Parent            string `json:"parent"`
	Kind              string `json:"kind"`
	Capability        string `json:"capability"`
	Satisfied         bool   `json:"satisfied"`
	Via               string `json:"via,omitempty"`
	OfflineSubstitute string `json:"offline_substitute,omitempty"`
	FallbackRef       string `json:"fallback_ref,omitempty"`
	Reason            string `json:"reason"`
}

// NodePlan captures the computed readiness, dependencies, and why-explanation for a node.
type NodePlan struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	Track          string             `json:"track"`
	Wave           int                `json:"wave"`
	Status         string             `json:"status"`
	Decision       string             `json:"decision,omitempty"`
	Historical     *HistoricalOutcome `json:"historical,omitempty"`
	EvidenceClass  string             `json:"evidence_class"`
	Edges          []EdgeStatus       `json:"edges,omitempty"`
	MissingParents []string           `json:"missing_parents,omitempty"`
	Reasons        []string           `json:"reasons"`
	Fallback       *FallbackContract  `json:"fallback,omitempty"`
	Rollback       RollbackSpec       `json:"rollback"`
	Terminal       bool               `json:"terminal,omitempty"`
}

// GraphPlan summarizes a validated, side-effect-free evaluation of the experiment graph.
type GraphPlan struct {
	SchemaVersion string     `json:"schema_version"`
	Campaign      string     `json:"campaign"`
	NodeCount     int        `json:"node_count"`
	EdgeCount     int        `json:"edge_count"`
	RunOrder      []string   `json:"run_order"`
	ReadyIDs      []string   `json:"ready_ids"`
	BlockedIDs    []string   `json:"blocked_ids"`
	CompletedIDs  []string   `json:"completed_ids,omitempty"`
	HistoricalIDs []string   `json:"historical_ids,omitempty"`
	Nodes         []NodePlan `json:"nodes"`
}

// CanonicalAda07Parents defines the exact 25-node, 37-edge topology specified by SWARM.md.
var CanonicalAda07Parents = map[string][]string{
	"F1":         nil,
	"F2":         nil,
	"07-offline": {"F1", "F2"},
	"07-pilot":   {"07-offline"},
	"07":         {"07-pilot"},
	"A1":         {"07"},
	"A2":         {"A1"},
	"A3":         {"A2", "E2"},
	"A4":         {"A3", "D3"},
	"B1":         {"07"},
	"B2":         {"B1"},
	"B3":         {"B2", "A2"},
	"B4":         {"B3", "A3"},
	"C1":         {"07"},
	"C2":         {"C1"},
	"C3":         {"C2", "B2"},
	"C4":         {"C3", "D3"},
	"D1":         {"07"},
	"D2":         {"D1"},
	"D3":         {"D2", "B2"},
	"D4":         {"D3", "C3"},
	"E1":         {"07"},
	"E2":         {"E1"},
	"E3":         {"E2", "D2"},
	"E4":         {"E3", "A3", "B3", "C3", "D3"},
}

// LoadGraphManifest reads and validates a GraphManifest JSON file without side effects.
func LoadGraphManifest(path string) (GraphManifest, error) {
	var g GraphManifest
	raw, err := os.ReadFile(path)
	if err != nil {
		return g, fmt.Errorf("read graph manifest %q: %w", path, err)
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		return g, fmt.Errorf("parse graph manifest %q: %w", path, err)
	}
	if err := g.Validate(); err != nil {
		return g, err
	}
	return g, nil
}

// EdgeCount returns the total number of directed parent->child edges in the manifest.
func (g GraphManifest) EdgeCount() int {
	total := 0
	for _, n := range g.Nodes {
		total += len(n.Dependencies)
	}
	return total
}

// NodeByID returns the GraphNode with id, if present.
func (g GraphManifest) NodeByID(id string) (GraphNode, bool) {
	for _, n := range g.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return GraphNode{}, false
}

// Validate checks schema metadata, unique node IDs, parent existence, edge metadata,
// declared substitutes, bounded retry/resource limits, and acyclicity.
func (g GraphManifest) Validate() error {
	_, err := g.TopoOrder()
	return err
}

// TopoOrder validates the entire graph and returns nodes in deterministic FIFO
// topological order (preserving declaration order among siblings).
func (g GraphManifest) TopoOrder() ([]GraphNode, error) {
	if g.SchemaVersion != GraphSchemaVersion {
		return nil, fmt.Errorf("graph: invalid schema_version %q (want %q)", g.SchemaVersion, GraphSchemaVersion)
	}
	if !reGraphID.MatchString(g.Campaign) {
		return nil, fmt.Errorf("graph: invalid campaign ID %q", g.Campaign)
	}
	if strings.TrimSpace(g.ReportSchema) == "" {
		return nil, errors.New("graph: report_schema is required")
	}
	if len(g.Nodes) == 0 || len(g.Nodes) > 256 {
		return nil, fmt.Errorf("graph: expected 1..256 nodes, got %d", len(g.Nodes))
	}

	byID := make(map[string]GraphNode, len(g.Nodes))
	remaining := make(map[string]int, len(g.Nodes))
	children := make(map[string][]string, len(g.Nodes))
	var order []GraphNode

	for _, n := range g.Nodes {
		if !reGraphID.MatchString(n.ID) {
			return nil, fmt.Errorf("graph: invalid node ID %q", n.ID)
		}
		if _, dup := byID[n.ID]; dup {
			return nil, fmt.Errorf("graph: duplicate node ID %q", n.ID)
		}
		if strings.TrimSpace(n.Intervention) == "" {
			return nil, fmt.Errorf("graph node %s: missing intervention", n.ID)
		}
		if strings.TrimSpace(n.Control) == "" {
			return nil, fmt.Errorf("graph node %s: missing control", n.ID)
		}
		if strings.TrimSpace(n.Runner.Subcommand) == "" || strings.TrimSpace(n.Runner.Package) == "" {
			return nil, fmt.Errorf("graph node %s: runner subcommand and package are required", n.ID)
		}
		if !validEvidenceClasses[n.EvidenceClass] {
			return nil, fmt.Errorf("graph node %s: unknown evidence_class %q", n.ID, n.EvidenceClass)
		}
		if n.ResourceLimits.MaxAttempts < 1 || n.ResourceLimits.MaxAttempts > MaxAllowedAttempts {
			return nil, fmt.Errorf("graph node %s: max_attempts=%d out of bounds [1..%d] (unbounded retries rejected)",
				n.ID, n.ResourceLimits.MaxAttempts, MaxAllowedAttempts)
		}
		if n.ResourceLimits.MaxWorkers < 1 {
			return nil, fmt.Errorf("graph node %s: max_workers=%d must be >= 1", n.ID, n.ResourceLimits.MaxWorkers)
		}
		if n.ResourceLimits.TimeoutSeconds <= 0 {
			return nil, fmt.Errorf("graph node %s: timeout_seconds=%d must be > 0", n.ID, n.ResourceLimits.TimeoutSeconds)
		}
		if strings.TrimSpace(n.FariGate) == "" {
			return nil, fmt.Errorf("graph node %s: fari_gate is required", n.ID)
		}
		if strings.TrimSpace(n.Rollback.Switch) == "" || strings.TrimSpace(n.Rollback.Command) == "" {
			return nil, fmt.Errorf("graph node %s: rollback switch and command are required", n.ID)
		}
		if strings.TrimSpace(n.ReportSchema) == "" {
			return nil, fmt.Errorf("graph node %s: report_schema is required", n.ID)
		}
		if n.Fallback != nil && strings.TrimSpace(n.Fallback.ID) == "" {
			return nil, fmt.Errorf("graph node %s: fallback id must not be empty when fallback is declared", n.ID)
		}

		byID[n.ID] = n
		remaining[n.ID] = len(n.Dependencies)
		if len(n.Dependencies) == 0 {
			order = append(order, n)
		}
	}

	for _, n := range g.Nodes {
		seenParents := make(map[string]bool, len(n.Dependencies))
		for _, dep := range n.Dependencies {
			if dep.Parent == "" {
				return nil, fmt.Errorf("graph node %s: empty parent ID", n.ID)
			}
			if dep.Parent == n.ID {
				return nil, fmt.Errorf("graph node %s: self-dependency cycle", n.ID)
			}
			if seenParents[dep.Parent] {
				return nil, fmt.Errorf("graph node %s: duplicate parent %q", n.ID, dep.Parent)
			}
			seenParents[dep.Parent] = true

			parentNode, ok := byID[dep.Parent]
			if !ok {
				return nil, fmt.Errorf("graph node %s: missing parent %q", n.ID, dep.Parent)
			}
			if dep.Kind != EdgeInterfaceOnly && dep.Kind != EdgeRequiresWin {
				return nil, fmt.Errorf("graph node %s -> %s: invalid edge kind %q (want %q or %q)",
					dep.Parent, n.ID, dep.Kind, EdgeInterfaceOnly, EdgeRequiresWin)
			}
			if strings.TrimSpace(dep.Capability) == "" {
				return nil, fmt.Errorf("graph node %s -> %s: missing parent capability", dep.Parent, n.ID)
			}
			if dep.Kind == EdgeRequiresWin && (dep.FallbackRef != "" || dep.OfflineSubstitute != "") {
				return nil, fmt.Errorf("graph node %s -> %s: requires_win edge cannot declare fallback_ref or offline_substitute",
					dep.Parent, n.ID)
			}
			if dep.FallbackRef != "" {
				if parentNode.Fallback == nil || parentNode.Fallback.ID != dep.FallbackRef {
					return nil, fmt.Errorf("graph node %s -> %s: undeclared substitute fallback_ref %q",
						dep.Parent, n.ID, dep.FallbackRef)
				}
			}
			if dep.OfflineSubstitute != "" {
				if _, subOK := byID[dep.OfflineSubstitute]; !subOK {
					return nil, fmt.Errorf("graph node %s -> %s: undeclared offline_substitute %q",
						dep.Parent, n.ID, dep.OfflineSubstitute)
				}
				if dep.OfflineSubstitute == n.ID || dep.OfflineSubstitute == dep.Parent {
					return nil, fmt.Errorf("graph node %s -> %s: invalid offline_substitute %q",
						dep.Parent, n.ID, dep.OfflineSubstitute)
				}
			}
			children[dep.Parent] = append(children[dep.Parent], n.ID)
		}
	}

	for i := 0; i < len(order); i++ {
		for _, childID := range children[order[i].ID] {
			remaining[childID]--
			if remaining[childID] == 0 {
				order = append(order, byID[childID])
			}
		}
	}
	if len(order) != len(g.Nodes) {
		return nil, errors.New("graph: cycle detected in dependency graph")
	}
	return order, nil
}

// ValidateDeclaredSubstitute rejects any candidate fallback/substitute ID that is
// not explicitly declared on the edge and its parent node.
func (g GraphManifest) ValidateDeclaredSubstitute(nodeID, parentID, substituteID string) error {
	node, ok := g.NodeByID(nodeID)
	if !ok {
		return fmt.Errorf("unknown node %q", nodeID)
	}
	parent, ok := g.NodeByID(parentID)
	if !ok {
		return fmt.Errorf("unknown parent %q", parentID)
	}
	for _, dep := range node.Dependencies {
		if dep.Parent != parentID {
			continue
		}
		if dep.Kind != EdgeInterfaceOnly {
			return fmt.Errorf("edge %s -> %s requires win; substitute %q rejected", parentID, nodeID, substituteID)
		}
		if substituteID == "" {
			return fmt.Errorf("edge %s -> %s: empty substitute ID", parentID, nodeID)
		}
		if dep.OfflineSubstitute != "" && substituteID == dep.OfflineSubstitute {
			return nil
		}
		if dep.FallbackRef != "" && parent.Fallback != nil && dep.FallbackRef == substituteID && parent.Fallback.ID == substituteID {
			return nil
		}
		return fmt.Errorf("edge %s -> %s: undeclared substitute %q", parentID, nodeID, substituteID)
	}
	return fmt.Errorf("edge %s -> %s does not exist", parentID, nodeID)
}

// CheckCanonicalParity verifies exact 25-node and 37-edge parity with SWARM.md.
func (g GraphManifest) CheckCanonicalParity() error {
	if err := g.Validate(); err != nil {
		return err
	}
	if len(g.Nodes) != len(CanonicalAda07Parents) {
		return fmt.Errorf("node count mismatch: got %d want %d", len(g.Nodes), len(CanonicalAda07Parents))
	}
	wantEdges := 0
	for _, ps := range CanonicalAda07Parents {
		wantEdges += len(ps)
	}
	if gotEdges := g.EdgeCount(); gotEdges != wantEdges {
		return fmt.Errorf("edge count mismatch: got %d want %d", gotEdges, wantEdges)
	}
	for id, wantParents := range CanonicalAda07Parents {
		node, ok := g.NodeByID(id)
		if !ok {
			return fmt.Errorf("missing canonical node %q", id)
		}
		gotParents := make([]string, len(node.Dependencies))
		for i, dep := range node.Dependencies {
			gotParents[i] = dep.Parent
		}
		wantSorted := append([]string(nil), wantParents...)
		slices.Sort(gotParents)
		slices.Sort(wantSorted)
		if !slices.Equal(gotParents, wantSorted) {
			return fmt.Errorf("node %s parents mismatch: got %v want %v", id, gotParents, wantSorted)
		}
	}
	return nil
}

// Evaluate computes a side-effect-free readiness and why-explanation plan over the
// validated graph given optional read-only evidence (nil or empty for a clean campaign).
// Historical imports (HistoricalImport=true) are surfaced on NodePlan.Historical and
// GraphPlan.HistoricalIDs for display only; they never count as current completions
// and never satisfy any parent edge until independently revalidated.
func (g GraphManifest) Evaluate(evidence map[string]NodeEvidence) (GraphPlan, error) {
	order, err := g.TopoOrder()
	if err != nil {
		return GraphPlan{}, err
	}
	for id, ev := range evidence {
		if ev.Decision != "" && !validEvidenceDecisions[ev.Decision] {
			return GraphPlan{}, fmt.Errorf("graph evidence %s: invalid decision %q", id, ev.Decision)
		}
	}

	plan := GraphPlan{
		SchemaVersion: g.SchemaVersion,
		Campaign:      g.Campaign,
		NodeCount:     len(g.Nodes),
		EdgeCount:     g.EdgeCount(),
		RunOrder:      make([]string, 0, len(order)),
		Nodes:         make([]NodePlan, 0, len(order)),
	}

	for _, n := range order {
		plan.RunOrder = append(plan.RunOrder, n.ID)
		np := NodePlan{
			ID:            n.ID,
			Name:          n.Name,
			Track:         n.Track,
			Wave:          n.Wave,
			EvidenceClass: n.EvidenceClass,
			Fallback:      n.Fallback,
			Rollback:      n.Rollback,
			Terminal:      n.Terminal,
		}

		ev, hasEv := evidence[n.ID]
		if hasEv && ev.HistoricalImport {
			if ev.Decision != "" {
				np.Historical = &HistoricalOutcome{
					RunID:        ev.RunID,
					Decision:     ev.Decision,
					CodeRevision: ev.CodeRevision,
					Source:       ev.Source,
				}
				plan.HistoricalIDs = append(plan.HistoricalIDs, n.ID)
			}
		} else if hasEv && ev.IsCurrent() && ev.Decision != "" {
			np.Decision = ev.Decision
		}

		allSatisfied := true
		for _, dep := range n.Dependencies {
			es := evaluateEdge(dep, evidence)
			np.Edges = append(np.Edges, es)
			if !es.Satisfied {
				allSatisfied = false
				np.MissingParents = append(np.MissingParents, dep.Parent)
				np.Reasons = append(np.Reasons, es.Reason)
			} else if es.Via != "win" {
				np.Reasons = append(np.Reasons, es.Reason)
			}
		}

		switch {
		case hasEv && ev.IsCurrent() && ev.Decision != "" && ev.Decision != DecisionBlocked:
			np.Status = NodeStatusCompleted
			np.Reasons = append([]string{fmt.Sprintf("settled outcome=%s", ev.Decision)}, np.Reasons...)
			plan.CompletedIDs = append(plan.CompletedIDs, n.ID)
		case hasEv && ev.IsCurrent() && ev.Decision == DecisionBlocked:
			np.Status = NodeStatusBlocked
			np.Reasons = append([]string{"explicitly marked blocked"}, np.Reasons...)
			plan.BlockedIDs = append(plan.BlockedIDs, n.ID)
		case allSatisfied:
			np.Status = NodeStatusReady
			if len(n.Dependencies) == 0 {
				np.Reasons = []string{"no parent dependencies; ready to run"}
			} else if len(np.Reasons) == 0 {
				np.Reasons = []string{"all parent contracts satisfied; ready to run"}
			}
			if np.Historical != nil {
				np.Reasons = append(np.Reasons, fmt.Sprintf("historical import outcome=%s rev=%s (display-only; revalidation required)",
					np.Historical.Decision, fallbackStr(np.Historical.CodeRevision, "unknown")))
			}
			plan.ReadyIDs = append(plan.ReadyIDs, n.ID)
		default:
			np.Status = NodeStatusBlocked
			plan.BlockedIDs = append(plan.BlockedIDs, n.ID)
		}

		plan.Nodes = append(plan.Nodes, np)
	}

	return plan, nil
}

func evaluateEdge(dep GraphEdge, evidence map[string]NodeEvidence) EdgeStatus {
	es := EdgeStatus{
		Parent:            dep.Parent,
		Kind:              dep.Kind,
		Capability:        dep.Capability,
		OfflineSubstitute: dep.OfflineSubstitute,
		FallbackRef:       dep.FallbackRef,
	}

	pEv, ok := evidence[dep.Parent]
	hasCurrentParent := ok && pEv.IsCurrent()

	// Satisfaction path 1: current (non-historical) parent advance.
	if hasCurrentParent && pEv.Decision == DecisionAdvance {
		es.Satisfied = true
		es.Via = "win"
		es.Reason = fmt.Sprintf("%s satisfied via advance", dep.Parent)
		return es
	}

	if dep.Kind == EdgeRequiresWin {
		switch {
		case ok && pEv.HistoricalImport && pEv.Decision != "":
			es.Reason = fmt.Sprintf("waiting on %s (%s: historical %q not revalidated)",
				dep.Parent, EdgeRequiresWin, pEv.Decision)
		case !hasCurrentParent || pEv.Decision == "":
			es.Reason = fmt.Sprintf("waiting on %s (%s: no settled result yet)", dep.Parent, EdgeRequiresWin)
		default:
			es.Reason = fmt.Sprintf("waiting on %s (%s: current decision is %q)", dep.Parent, EdgeRequiresWin, pEv.Decision)
		}
		return es
	}

	// interface_only edge: check explicit current offline substitute, then current verified declared fallback.
	// Historical evidence is excluded from both satisfaction paths until independently revalidated.
	var subEv NodeEvidence
	var subOK bool
	if dep.OfflineSubstitute != "" {
		subEv, subOK = evidence[dep.OfflineSubstitute]
		if subOK && subEv.IsCurrent() && subEv.Decision == DecisionAdvance {
			es.Satisfied = true
			es.Via = "offline_substitute:" + dep.OfflineSubstitute
			es.Reason = fmt.Sprintf("%s satisfied via explicit offline substitute %s", dep.Parent, dep.OfflineSubstitute)
			return es
		}
	}

	if dep.FallbackRef != "" && hasCurrentParent && pEv.VerifiedFallback == dep.FallbackRef {
		es.Satisfied = true
		es.Via = "fallback:" + dep.FallbackRef
		es.Reason = fmt.Sprintf("%s satisfied via verified fallback %s", dep.Parent, dep.FallbackRef)
		return es
	}

	if dep.OfflineSubstitute != "" && subOK && subEv.HistoricalImport && subEv.Decision != "" {
		es.Reason = fmt.Sprintf("waiting on %s (%s; historical offline substitute %s=%q not revalidated)",
			dep.Parent, EdgeInterfaceOnly, dep.OfflineSubstitute, subEv.Decision)
		return es
	}
	if ok && pEv.HistoricalImport && pEv.Decision != "" {
		es.Reason = fmt.Sprintf("waiting on %s (%s: historical %q not revalidated; no current result or verified fallback)",
			dep.Parent, EdgeInterfaceOnly, pEv.Decision)
		return es
	}
	if !hasCurrentParent || pEv.Decision == "" {
		if dep.OfflineSubstitute != "" {
			es.Reason = fmt.Sprintf("waiting on %s (%s; offline substitute %s not yet advanced)",
				dep.Parent, EdgeInterfaceOnly, dep.OfflineSubstitute)
		} else {
			es.Reason = fmt.Sprintf("waiting on %s (%s: no settled result or verified fallback yet)",
				dep.Parent, EdgeInterfaceOnly)
		}
		return es
	}

	es.Reason = fmt.Sprintf("waiting on %s (%s: decision=%q, fallback %q not verified)",
		dep.Parent, EdgeInterfaceOnly, pEv.Decision, dep.FallbackRef)
	return es
}

// ExplainNode returns the NodePlan for nodeID (exact match first, then case-insensitive).
func (p GraphPlan) ExplainNode(nodeID string) (NodePlan, bool) {
	for _, n := range p.Nodes {
		if n.ID == nodeID {
			return n, true
		}
	}
	for _, n := range p.Nodes {
		if strings.EqualFold(n.ID, nodeID) {
			return n, true
		}
	}
	return NodePlan{}, false
}

// LoadEvidenceFromResults reads <resultsDir>/<ID>/<runID>/manifest.json and
// summary.json strictly read-only, marking entries as display-only historical
// imports rather than current approvals. Missing <ID>/<runID> directories are
// skipped (supporting partial historical trees), while present directories with
// missing, corrupt, unredacted, or mismatched manifest.json/summary.json files
// are rejected fail-closed.
func LoadEvidenceFromResults(g GraphManifest, resultsDir, runID string) (map[string]NodeEvidence, error) {
	if strings.TrimSpace(resultsDir) == "" {
		return nil, nil
	}
	rootInfo, err := os.Stat(resultsDir)
	if err != nil {
		return nil, fmt.Errorf("stat results dir %q: %w", resultsDir, err)
	}
	if !rootInfo.IsDir() {
		return nil, fmt.Errorf("results path %q is not a directory", resultsDir)
	}
	if strings.TrimSpace(runID) == "" {
		runID = "run-001"
	}
	out := make(map[string]NodeEvidence)
	for _, n := range g.Nodes {
		dir := filepath.Join(resultsDir, n.ID, runID)
		dirInfo, err := os.Stat(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("stat evidence dir for %s: %w", n.ID, err)
		}
		if !dirInfo.IsDir() {
			return nil, fmt.Errorf("evidence path for %s (%s) is not a directory", n.ID, dir)
		}

		manifestPath := filepath.Join(dir, "manifest.json")
		manRaw, err := os.ReadFile(manifestPath)
		if err != nil {
			return nil, fmt.Errorf("read manifest for %s (%s): %w", n.ID, manifestPath, err)
		}
		if err := ValidateRedactedText(manifestPath, string(manRaw)); err != nil {
			return nil, fmt.Errorf("manifest redaction for %s: %w", n.ID, err)
		}
		var man ArtifactManifest
		if err := json.Unmarshal(manRaw, &man); err != nil {
			return nil, fmt.Errorf("parse %s: %w", manifestPath, err)
		}
		if man.SchemaVersion != ArtifactSchemaVersion {
			return nil, fmt.Errorf("manifest %s: invalid schema_version %q (want %q)", manifestPath, man.SchemaVersion, ArtifactSchemaVersion)
		}
		if man.ExperimentID != n.ID {
			return nil, fmt.Errorf("manifest %s: experiment_id %q does not match node %q", manifestPath, man.ExperimentID, n.ID)
		}
		if strings.TrimSpace(man.RunID) == "" {
			return nil, fmt.Errorf("manifest %s: missing run_id", manifestPath)
		}
		if strings.TrimSpace(man.CodeRevision) == "" {
			return nil, fmt.Errorf("manifest %s: missing code_revision", manifestPath)
		}

		summaryPath := filepath.Join(dir, "summary.json")
		sumRaw, err := os.ReadFile(summaryPath)
		if err != nil {
			return nil, fmt.Errorf("read summary for %s (%s): %w", n.ID, summaryPath, err)
		}
		if err := ValidateRedactedText(summaryPath, string(sumRaw)); err != nil {
			return nil, fmt.Errorf("summary redaction for %s: %w", n.ID, err)
		}
		var sum ExperimentSummary
		if err := json.Unmarshal(sumRaw, &sum); err != nil {
			return nil, fmt.Errorf("parse %s: %w", summaryPath, err)
		}
		if sum.SchemaVersion != ArtifactSchemaVersion {
			return nil, fmt.Errorf("summary %s: invalid schema_version %q (want %q)", summaryPath, sum.SchemaVersion, ArtifactSchemaVersion)
		}
		if sum.ExperimentID != n.ID {
			return nil, fmt.Errorf("summary %s: experiment_id %q does not match node %q", summaryPath, sum.ExperimentID, n.ID)
		}
		if sum.RunID != man.RunID {
			return nil, fmt.Errorf("evidence %s: summary run_id %q does not match manifest run_id %q", n.ID, sum.RunID, man.RunID)
		}
		if !validEvidenceDecisions[sum.Decision] {
			return nil, fmt.Errorf("summary %s: invalid decision %q", summaryPath, sum.Decision)
		}

		out[n.ID] = NodeEvidence{
			ID:               n.ID,
			RunID:            sum.RunID,
			Decision:         sum.Decision,
			CodeRevision:     man.CodeRevision,
			Source:           filepath.Join(n.ID, runID),
			HistoricalImport: true,
		}
	}
	return out, nil
}

// RenderMermaid generates a Mermaid flowchart diagram directly from the graph manifest.
func (g GraphManifest) RenderMermaid() string {
	var b strings.Builder
	b.WriteString("flowchart TD\n")
	for _, n := range g.Nodes {
		fmt.Fprintf(&b, "    %s[%q]\n", mermaidID(n.ID), fmt.Sprintf("%s · %s", n.ID, n.Name))
	}
	for _, n := range g.Nodes {
		for _, dep := range n.Dependencies {
			arrow := "-->"
			if dep.Kind == EdgeInterfaceOnly {
				arrow = "-.->"
			}
			fmt.Fprintf(&b, "    %s %s|%s| %s\n", mermaidID(dep.Parent), arrow, dep.Kind, mermaidID(n.ID))
		}
	}
	return b.String()
}

func mermaidID(id string) string {
	return "N_" + strings.ReplaceAll(id, "-", "_")
}

// FormatPlan renders the validated graph summary, run order, and readiness table.
func FormatPlan(p GraphPlan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Ada 07 Experiment Graph (%s, schema=%s)\n", p.Campaign, p.SchemaVersion)
	if len(p.HistoricalIDs) > 0 {
		fmt.Fprintf(&b, "  Nodes: %d | Edges: %d | Ready: %d | Blocked: %d | Completed: %d | Historical: %d (display-only)\n",
			p.NodeCount, p.EdgeCount, len(p.ReadyIDs), len(p.BlockedIDs), len(p.CompletedIDs), len(p.HistoricalIDs))
	} else {
		fmt.Fprintf(&b, "  Nodes: %d | Edges: %d | Ready: %d | Blocked: %d | Completed: %d\n",
			p.NodeCount, p.EdgeCount, len(p.ReadyIDs), len(p.BlockedIDs), len(p.CompletedIDs))
	}
	fmt.Fprintf(&b, "  Ready now: %s\n", joinOrNone(p.ReadyIDs))
	fmt.Fprintf(&b, "  Run order: %s\n\n", strings.Join(p.RunOrder, " -> "))

	fmt.Fprintf(&b, "  %-10s %-10s %-4s %-9s %-21s %-22s %s\n",
		"NODE", "TRACK", "WAVE", "STATUS", "EVIDENCE", "PARENTS", "DETAIL")
	for _, n := range p.Nodes {
		parents := make([]string, len(n.Edges))
		for i, e := range n.Edges {
			tag := "iface"
			if e.Kind == EdgeRequiresWin {
				tag = "win"
			}
			parents[i] = fmt.Sprintf("%s(%s)", e.Parent, tag)
		}
		parentStr := "-"
		if len(parents) > 0 {
			parentStr = strings.Join(parents, ",")
		}
		detail := ""
		if len(n.Reasons) > 0 {
			detail = n.Reasons[0]
		}
		if n.Historical != nil {
			histTag := fmt.Sprintf("[hist:%s@%s]", n.Historical.Decision, fallbackStr(n.Historical.CodeRevision, "unknown"))
			if detail == "" {
				detail = histTag
			} else {
				detail = histTag + " " + detail
			}
		}
		fmt.Fprintf(&b, "  %-10s %-10s %-4d %-9s %-21s %-22s %s\n",
			n.ID, n.Track, n.Wave, n.Status, n.EvidenceClass, parentStr, detail)
	}
	return b.String()
}

// FormatWhy renders a side-effect-free explanation of why nodeID (or all nodes when
// nodeID is empty) is ready, completed, or waiting.
func FormatWhy(p GraphPlan, nodeID string) (string, error) {
	var b strings.Builder
	if strings.TrimSpace(nodeID) != "" {
		n, ok := p.ExplainNode(nodeID)
		if !ok {
			return "", fmt.Errorf("unknown node ID %q", nodeID)
		}
		writeNodeWhy(&b, n)
		return b.String(), nil
	}

	if len(p.HistoricalIDs) > 0 {
		fmt.Fprintf(&b, "Ada 07 Readiness & Blocked Reasons (%s: %d ready, %d blocked, %d completed; %d historical display-only)\n\n",
			p.Campaign, len(p.ReadyIDs), len(p.BlockedIDs), len(p.CompletedIDs), len(p.HistoricalIDs))
	} else {
		fmt.Fprintf(&b, "Ada 07 Readiness & Blocked Reasons (%s: %d ready, %d blocked, %d completed)\n\n",
			p.Campaign, len(p.ReadyIDs), len(p.BlockedIDs), len(p.CompletedIDs))
	}
	nodes := append([]NodePlan(nil), p.Nodes...)
	sort.SliceStable(nodes, func(i, j int) bool {
		return statusRank(nodes[i].Status) < statusRank(nodes[j].Status)
	})
	for _, n := range nodes {
		writeNodeWhy(&b, n)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func statusRank(s string) int {
	switch s {
	case NodeStatusReady:
		return 0
	case NodeStatusBlocked:
		return 1
	default:
		return 2
	}
}

func writeNodeWhy(b *strings.Builder, n NodePlan) {
	fmt.Fprintf(b, "[%s] %s — %s (track=%s wave=%d evidence=%s)\n",
		strings.ToUpper(n.Status), n.ID, n.Name, n.Track, n.Wave, n.EvidenceClass)
	if n.Historical != nil {
		fmt.Fprintf(b, "  Historical: decision=%s rev=%s source=%s (display-only; not an approval)\n",
			n.Historical.Decision, fallbackStr(n.Historical.CodeRevision, "unknown"), fallbackStr(n.Historical.Source, "unknown"))
	}
	if len(n.Edges) == 0 {
		b.WriteString("  Parents: none\n")
	} else {
		for _, e := range n.Edges {
			state := "MISSING"
			if e.Satisfied {
				state = "OK (" + e.Via + ")"
			}
			extra := ""
			if e.OfflineSubstitute != "" {
				extra += " offline_substitute=" + e.OfflineSubstitute
			}
			if e.FallbackRef != "" {
				extra += " fallback_ref=" + e.FallbackRef
			}
			fmt.Fprintf(b, "  Edge %s -> %s [%s, cap=%s%s]: %s — %s\n",
				e.Parent, n.ID, e.Kind, e.Capability, extra, state, e.Reason)
		}
	}
	for _, r := range n.Reasons {
		fmt.Fprintf(b, "  Why: %s\n", r)
	}
	if n.Fallback != nil {
		fmt.Fprintf(b, "  Fallback: %s — %s\n", n.Fallback.ID, n.Fallback.Description)
	}
	fmt.Fprintf(b, "  Rollback: %s\n", n.Rollback.Switch)
}

func joinOrNone(xs []string) string {
	if len(xs) == 0 {
		return "none"
	}
	return strings.Join(xs, ", ")
}
