package replay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func testGraphPath(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "testdata", "graph.json")
}

func TestCanonicalGraphParityAndCleanCampaignReadiness(t *testing.T) {
	g, err := LoadGraphManifest(testGraphPath(t))
	if err != nil {
		t.Fatalf("LoadGraphManifest failed: %v", err)
	}
	if err := g.CheckCanonicalParity(); err != nil {
		t.Fatalf("CheckCanonicalParity failed: %v", err)
	}
	if len(g.Nodes) != 25 {
		t.Fatalf("expected 25 nodes, got %d", len(g.Nodes))
	}
	if got := g.EdgeCount(); got != 37 {
		t.Fatalf("expected 37 edges, got %d", got)
	}

	// Verify both interface_only and requires_win edges exist and every node pins
	// evidence_class, fallback (where applicable), rollback, fari_gate, and report_schema.
	var ifaceCount, winCount int
	for _, n := range g.Nodes {
		if n.EvidenceClass == "" || n.Rollback.Switch == "" || n.Rollback.Command == "" {
			t.Errorf("node %s missing evidence_class or rollback metadata", n.ID)
		}
		if n.FariGate == "" || n.ReportSchema != ArtifactSchemaVersion {
			t.Errorf("node %s invalid fari_gate (%q) or report_schema (%q)", n.ID, n.FariGate, n.ReportSchema)
		}
		for _, dep := range n.Dependencies {
			switch dep.Kind {
			case EdgeInterfaceOnly:
				ifaceCount++
			case EdgeRequiresWin:
				winCount++
			default:
				t.Errorf("node %s -> %s unexpected edge kind %q", dep.Parent, n.ID, dep.Kind)
			}
		}
	}
	if ifaceCount == 0 || winCount == 0 {
		t.Fatalf("expected both interface_only (%d) and requires_win (%d) edges", ifaceCount, winCount)
	}

	// Verify explicit offline_substitute on 07 -> {A1,B1,C1,D1,E1}.
	for _, id := range []string{"A1", "B1", "C1", "D1", "E1"} {
		n, ok := g.NodeByID(id)
		if !ok {
			t.Fatalf("missing node %s", id)
		}
		if len(n.Dependencies) != 1 || n.Dependencies[0].Parent != "07" || n.Dependencies[0].OfflineSubstitute != "07-offline" {
			t.Errorf("node %s expected 07 edge with offline_substitute=07-offline, got %+v", id, n.Dependencies)
		}
	}

	// In a clean campaign, ONLY F1 and F2 are initially ready.
	plan, err := g.Evaluate(nil)
	if err != nil {
		t.Fatalf("Evaluate(nil) failed: %v", err)
	}
	wantReady := []string{"F1", "F2"}
	if !slices.Equal(plan.ReadyIDs, wantReady) {
		t.Fatalf("clean campaign ready IDs = %v, want %v", plan.ReadyIDs, wantReady)
	}
	if len(plan.BlockedIDs) != 23 {
		t.Fatalf("expected 23 blocked nodes in clean campaign, got %d", len(plan.BlockedIDs))
	}
	for _, np := range plan.Nodes {
		if np.Status == NodeStatusBlocked && (len(np.MissingParents) == 0 || len(np.Reasons) == 0) {
			t.Errorf("blocked node %s missing explanation or missing_parents", np.ID)
		}
	}

	// Verify Mermaid, FormatPlan, and FormatWhy outputs are deterministic and well-formed.
	mermaid := g.RenderMermaid()
	if !strings.Contains(mermaid, "flowchart TD") || !strings.Contains(mermaid, "N_07_offline") {
		t.Errorf("unexpected Mermaid output:\n%s", mermaid)
	}
	planText := FormatPlan(plan)
	if !strings.Contains(planText, "Nodes: 25 | Edges: 37 | Ready: 2 | Blocked: 23") {
		t.Errorf("unexpected FormatPlan header:\n%s", planText)
	}
	whyAll, err := FormatWhy(plan, "")
	if err != nil || !strings.Contains(whyAll, "[READY] F1") || !strings.Contains(whyAll, "[BLOCKED] E4") {
		t.Fatalf("FormatWhy(\"\") err=%v output:\n%s", err, whyAll)
	}
	whyA3, err := FormatWhy(plan, "A3")
	if err != nil || !strings.Contains(whyA3, "requires_win") || !strings.Contains(whyA3, "a3.Fixed560Fallback()") {
		t.Fatalf("FormatWhy(A3) err=%v output:\n%s", err, whyA3)
	}
	if _, err := FormatWhy(plan, "DOES_NOT_EXIST"); err == nil {
		t.Errorf("expected FormatWhy to reject unknown node ID")
	}
}

func TestGraphValidationRejections(t *testing.T) {
	base, err := LoadGraphManifest(testGraphPath(t))
	if err != nil {
		t.Fatalf("LoadGraphManifest failed: %v", err)
	}

	clone := func() GraphManifest {
		cp := base
		cp.Nodes = make([]GraphNode, len(base.Nodes))
		for i, n := range base.Nodes {
			cp.Nodes[i] = n
			cp.Nodes[i].Dependencies = append([]GraphEdge(nil), n.Dependencies...)
			if n.Fallback != nil {
				fb := *n.Fallback
				cp.Nodes[i].Fallback = &fb
			}
		}
		return cp
	}

	t.Run("duplicate_node_id", func(t *testing.T) {
		g := clone()
		g.Nodes = append(g.Nodes, g.Nodes[0])
		if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate node ID") {
			t.Fatalf("expected duplicate node ID error, got %v", err)
		}
	})

	t.Run("missing_parent", func(t *testing.T) {
		g := clone()
		g.Nodes[2].Dependencies = append(g.Nodes[2].Dependencies, GraphEdge{
			Parent:     "Z99",
			Kind:       EdgeInterfaceOnly,
			Capability: "missing",
		})
		if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "missing parent") {
			t.Fatalf("expected missing parent error, got %v", err)
		}
	})

	t.Run("duplicate_parent", func(t *testing.T) {
		g := clone()
		g.Nodes[2].Dependencies = append(g.Nodes[2].Dependencies, g.Nodes[2].Dependencies[0])
		if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate parent") {
			t.Fatalf("expected duplicate parent error, got %v", err)
		}
	})

	t.Run("cycle_detection", func(t *testing.T) {
		g := clone()
		g.Nodes[0].Dependencies = []GraphEdge{{
			Parent:     "E4",
			Kind:       EdgeInterfaceOnly,
			Capability: "cycle_backedge",
		}}
		if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error, got %v", err)
		}
	})

	t.Run("self_dependency_cycle", func(t *testing.T) {
		g := clone()
		g.Nodes[0].Dependencies = []GraphEdge{{
			Parent:     "F1",
			Kind:       EdgeInterfaceOnly,
			Capability: "self",
		}}
		if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected self cycle error, got %v", err)
		}
	})

	t.Run("undeclared_substitute", func(t *testing.T) {
		g := clone()
		g.Nodes[5].Dependencies[0].FallbackRef = "bogus-fallback"
		if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "undeclared substitute") {
			t.Fatalf("expected undeclared substitute error, got %v", err)
		}
		if err := base.ValidateDeclaredSubstitute("A3", "A2", "listen.NewFixedTriggerFallback(400)"); err == nil {
			t.Fatalf("expected ValidateDeclaredSubstitute to reject fallback on requires_win edge A2->A3")
		}
		if err := base.ValidateDeclaredSubstitute("A4", "A3", "undeclared-sub"); err == nil {
			t.Fatalf("expected ValidateDeclaredSubstitute to reject undeclared substitute on A3->A4")
		}
		if err := base.ValidateDeclaredSubstitute("A4", "A3", "a3.Fixed560Fallback"); err != nil {
			t.Fatalf("expected ValidateDeclaredSubstitute to accept declared fallback, got %v", err)
		}
	})

	t.Run("unbounded_retries", func(t *testing.T) {
		g := clone()
		g.Nodes[0].ResourceLimits.MaxAttempts = 0
		if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "unbounded retries") {
			t.Fatalf("expected unbounded retries error for 0, got %v", err)
		}
		g2 := clone()
		g2.Nodes[0].ResourceLimits.MaxAttempts = MaxAllowedAttempts + 1
		if err := g2.Validate(); err == nil || !strings.Contains(err.Error(), "unbounded retries") {
			t.Fatalf("expected unbounded retries error for >max, got %v", err)
		}
	})
}

func TestGraphEdgeProgressionAndSubstitutes(t *testing.T) {
	g, err := LoadGraphManifest(testGraphPath(t))
	if err != nil {
		t.Fatalf("LoadGraphManifest failed: %v", err)
	}

	// 1. Offline substitute on 07 edge: once F1, F2 (offline contract), and 07-offline
	// advance, A1/B1/C1/D1/E1 and 07-pilot become ready while 07 waits on 07-pilot.
	ev := map[string]NodeEvidence{
		"F1":         {ID: "F1", Decision: DecisionInconclusive, VerifiedFallback: "offline-contract"},
		"F2":         {ID: "F2", Decision: DecisionInconclusive, VerifiedFallback: "offline-contract"},
		"07-offline": {ID: "07-offline", Decision: DecisionAdvance},
	}
	plan, err := g.Evaluate(ev)
	if err != nil {
		t.Fatalf("Evaluate(offline progression) failed: %v", err)
	}
	wantReady := []string{"07-pilot", "A1", "B1", "C1", "D1", "E1"}
	if !slices.Equal(plan.ReadyIDs, wantReady) {
		t.Fatalf("offline progression ready=%v, want %v", plan.ReadyIDs, wantReady)
	}

	// 2. B2 join example: A2 and C2 ready/advanced, D2 missing, B2 advances ->
	// B3 and C3 become ready while D3 waits on D2.
	ev["A1"] = NodeEvidence{ID: "A1", Decision: DecisionAdvance}
	ev["A2"] = NodeEvidence{ID: "A2", Decision: DecisionAdvance}
	ev["B1"] = NodeEvidence{ID: "B1", Decision: DecisionAdvance}
	ev["B2"] = NodeEvidence{ID: "B2", Decision: DecisionAdvance}
	ev["C1"] = NodeEvidence{ID: "C1", Decision: DecisionAdvance}
	ev["C2"] = NodeEvidence{ID: "C2", Decision: DecisionAdvance}
	plan, err = g.Evaluate(ev)
	if err != nil {
		t.Fatalf("Evaluate(B2 join) failed: %v", err)
	}
	for _, id := range []string{"B3", "C3"} {
		np, ok := plan.ExplainNode(id)
		if !ok || np.Status != NodeStatusReady {
			t.Errorf("expected %s ready after B2+A2/C2, got %+v", id, np)
		}
	}
	d3Plan, _ := plan.ExplainNode("D3")
	if d3Plan.Status != NodeStatusBlocked || !slices.Equal(d3Plan.MissingParents, []string{"D2"}) {
		t.Errorf("expected D3 blocked on D2, got status=%s missing=%v", d3Plan.Status, d3Plan.MissingParents)
	}

	// 3. Proof-dependent D1 -> D2 (requires_win) vs safe substitute A3 -> A4 (interface_only).
	ev["D1"] = NodeEvidence{ID: "D1", Decision: DecisionInconclusive}
	ev["E1"] = NodeEvidence{ID: "E1", Decision: DecisionAdvance}
	ev["E2"] = NodeEvidence{ID: "E2", Decision: DecisionAdvance}
	ev["A3"] = NodeEvidence{ID: "A3", Decision: DecisionRetire, VerifiedFallback: "a3.Fixed560Fallback"}
	ev["D3"] = NodeEvidence{ID: "D3", Decision: DecisionAdvance} // simulated with prior D2
	plan, err = g.Evaluate(ev)
	if err != nil {
		t.Fatalf("Evaluate(D1 block & A3 fallback) failed: %v", err)
	}
	d2Plan, _ := plan.ExplainNode("D2")
	if d2Plan.Status != NodeStatusBlocked || !slices.Equal(d2Plan.MissingParents, []string{"D1"}) {
		t.Errorf("expected D2 blocked on requires_win parent D1, got status=%s missing=%v", d2Plan.Status, d2Plan.MissingParents)
	}
	a4Plan, _ := plan.ExplainNode("A4")
	if a4Plan.Status != NodeStatusReady {
		t.Errorf("expected A4 ready via A3 verified fallback + D3 advance, got %+v", a4Plan)
	}
}

func writeTestHistoricalRun(t *testing.T, root, nodeID, runLeaf string, man *ArtifactManifest, sum *ExperimentSummary) {
	t.Helper()
	dir := filepath.Join(root, nodeID, runLeaf)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if man != nil {
		raw, err := json.MarshalIndent(man, "", "  ")
		if err != nil {
			t.Fatalf("marshal manifest %s: %v", nodeID, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o644); err != nil {
			t.Fatalf("write manifest %s: %v", nodeID, err)
		}
	}
	if sum != nil {
		raw, err := json.MarshalIndent(sum, "", "  ")
		if err != nil {
			t.Fatalf("marshal summary %s: %v", nodeID, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "summary.json"), raw, 0o644); err != nil {
			t.Fatalf("write summary %s: %v", nodeID, err)
		}
	}
}

func TestLoadEvidenceFromHistoricalResultsReadOnly(t *testing.T) {
	g, err := LoadGraphManifest(testGraphPath(t))
	if err != nil {
		t.Fatalf("LoadGraphManifest failed: %v", err)
	}
	ev, err := LoadEvidenceFromResults(g, filepath.Join("..", "results"), "run-001")
	if err != nil {
		t.Fatalf("LoadEvidenceFromResults failed: %v", err)
	}
	if len(ev) != 25 {
		t.Fatalf("expected 25 historical run-001 entries, got %d", len(ev))
	}
	if !ev["07"].HistoricalImport || ev["07"].CodeRevision != "430425f" {
		t.Errorf("expected historical import metadata on 07, got %+v", ev["07"])
	}
	plan, err := g.Evaluate(ev)
	if err != nil {
		t.Fatalf("Evaluate(historical) failed: %v", err)
	}
	// Historical imports are display-only: zero current completions and ONLY F1/F2 ready.
	if len(plan.CompletedIDs) != 0 {
		t.Fatalf("historical imports must not count as current completions, got CompletedIDs=%v", plan.CompletedIDs)
	}
	wantReady := []string{"F1", "F2"}
	if !slices.Equal(plan.ReadyIDs, wantReady) {
		t.Fatalf("historical import ready IDs = %v, want %v", plan.ReadyIDs, wantReady)
	}
	if len(plan.BlockedIDs) != 23 {
		t.Fatalf("expected 23 blocked nodes under historical-only evidence, got %d", len(plan.BlockedIDs))
	}
	if len(plan.HistoricalIDs) != 25 {
		t.Fatalf("expected 25 display-only historical IDs, got %d", len(plan.HistoricalIDs))
	}
	for _, np := range plan.Nodes {
		if np.Decision != "" {
			t.Errorf("node %s must not expose historical outcome as current Decision, got %q", np.ID, np.Decision)
		}
		if np.Historical == nil || np.Historical.Decision == "" || np.Historical.CodeRevision != "430425f" {
			t.Errorf("node %s missing display-only Historical metadata: %+v", np.ID, np.Historical)
		}
	}

	planText := FormatPlan(plan)
	if !strings.Contains(planText, "Ready: 2 | Blocked: 23 | Completed: 0 | Historical: 25 (display-only)") {
		t.Errorf("unexpected FormatPlan historical summary:\n%s", planText)
	}
	whyD2, err := FormatWhy(plan, "D2")
	if err != nil {
		t.Fatalf("FormatWhy(D2) failed: %v", err)
	}
	if !strings.Contains(whyD2, "[BLOCKED] D2") || !strings.Contains(whyD2, "display-only; not an approval") || !strings.Contains(whyD2, "not revalidated") {
		t.Errorf("unexpected FormatWhy(D2) historical explanation:\n%s", whyD2)
	}
}

func TestPartialHistoryDoesNotUnlockChildren(t *testing.T) {
	g, err := LoadGraphManifest(testGraphPath(t))
	if err != nil {
		t.Fatalf("LoadGraphManifest failed: %v", err)
	}
	wantReady := []string{"F1", "F2"}

	t.Run("historical_D1_advance_only_does_not_unlock_D2", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestHistoricalRun(t, tmp, "D1", "run-001",
			&ArtifactManifest{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "d1-seed7107",
				CodeRevision:  "430425f",
			},
			&ExperimentSummary{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "d1-seed7107",
				Decision:      DecisionAdvance,
			},
		)

		ev, err := LoadEvidenceFromResults(g, tmp, "run-001")
		if err != nil {
			t.Fatalf("LoadEvidenceFromResults(D1 partial) failed: %v", err)
		}
		if len(ev) != 1 || !ev["D1"].HistoricalImport || ev["D1"].Decision != DecisionAdvance {
			t.Fatalf("unexpected partial D1 evidence: %+v", ev)
		}
		plan, err := g.Evaluate(ev)
		if err != nil {
			t.Fatalf("Evaluate(D1 partial) failed: %v", err)
		}
		if !slices.Equal(plan.ReadyIDs, wantReady) {
			t.Fatalf("partial D1=advance ready IDs = %v, want %v", plan.ReadyIDs, wantReady)
		}
		if len(plan.CompletedIDs) != 0 {
			t.Fatalf("partial D1=advance must not mark completions, got %v", plan.CompletedIDs)
		}
		d1, _ := plan.ExplainNode("D1")
		if d1.Status != NodeStatusBlocked || d1.Decision != "" || d1.Historical == nil || d1.Historical.Decision != DecisionAdvance {
			t.Errorf("unexpected D1 node plan: %+v", d1)
		}
		d2, _ := plan.ExplainNode("D2")
		if d2.Status != NodeStatusBlocked || !slices.Equal(d2.MissingParents, []string{"D1"}) {
			t.Errorf("expected D2 blocked on unvalidated historical D1 (requires_win), got %+v", d2)
		}
		if len(d2.Edges) != 1 || d2.Edges[0].Satisfied || !strings.Contains(d2.Edges[0].Reason, "not revalidated") {
			t.Errorf("expected D1->D2 edge unsatisfied with not-revalidated reason, got %+v", d2.Edges)
		}
	})

	t.Run("historical_07_offline_advance_only_does_not_unlock_A1_to_E1_or_pilot", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestHistoricalRun(t, tmp, "07-offline", "run-001",
			&ArtifactManifest{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "07-offline",
				RunID:         "offline-seed-7107",
				CodeRevision:  "430425f",
			},
			&ExperimentSummary{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "07-offline",
				RunID:         "offline-seed-7107",
				Decision:      DecisionAdvance,
			},
		)

		ev, err := LoadEvidenceFromResults(g, tmp, "run-001")
		if err != nil {
			t.Fatalf("LoadEvidenceFromResults(07-offline partial) failed: %v", err)
		}
		plan, err := g.Evaluate(ev)
		if err != nil {
			t.Fatalf("Evaluate(07-offline partial) failed: %v", err)
		}
		if !slices.Equal(plan.ReadyIDs, wantReady) {
			t.Fatalf("partial 07-offline=advance ready IDs = %v, want %v", plan.ReadyIDs, wantReady)
		}
		if len(plan.CompletedIDs) != 0 {
			t.Fatalf("partial 07-offline=advance must not mark completions, got %v", plan.CompletedIDs)
		}
		for _, id := range []string{"07-offline", "07-pilot", "07", "A1", "B1", "C1", "D1", "E1"} {
			np, ok := plan.ExplainNode(id)
			if !ok || np.Status != NodeStatusBlocked {
				t.Errorf("expected %s blocked under historical-only 07-offline, got %+v", id, np)
			}
		}
		a1, _ := plan.ExplainNode("A1")
		if len(a1.Edges) != 1 || a1.Edges[0].Satisfied || !strings.Contains(a1.Edges[0].Reason, "not revalidated") {
			t.Errorf("expected 07->A1 offline substitute edge unsatisfied with not-revalidated reason, got %+v", a1.Edges)
		}
	})

	t.Run("historical_advances_substitutes_and_fallbacks_all_excluded", func(t *testing.T) {
		ev := map[string]NodeEvidence{
			"F1":         {ID: "F1", Decision: DecisionAdvance, VerifiedFallback: "offline-contract", CodeRevision: "430425f", HistoricalImport: true},
			"F2":         {ID: "F2", Decision: DecisionAdvance, VerifiedFallback: "offline-contract", CodeRevision: "430425f", HistoricalImport: true},
			"07-offline": {ID: "07-offline", Decision: DecisionAdvance, CodeRevision: "430425f", HistoricalImport: true},
			"07-pilot":   {ID: "07-pilot", Decision: DecisionAdvance, CodeRevision: "430425f", HistoricalImport: true},
			"07":         {ID: "07", Decision: DecisionAdvance, VerifiedFallback: "07-offline", CodeRevision: "430425f", HistoricalImport: true},
			"A3":         {ID: "A3", Decision: DecisionRetire, VerifiedFallback: "a3.Fixed560Fallback", CodeRevision: "430425f", HistoricalImport: true},
			"D3":         {ID: "D3", Decision: DecisionAdvance, CodeRevision: "430425f", HistoricalImport: true},
		}
		plan, err := g.Evaluate(ev)
		if err != nil {
			t.Fatalf("Evaluate(all-three-paths historical) failed: %v", err)
		}
		if !slices.Equal(plan.ReadyIDs, wantReady) {
			t.Fatalf("historical advances/substitutes/fallbacks ready IDs = %v, want %v", plan.ReadyIDs, wantReady)
		}
		if len(plan.CompletedIDs) != 0 {
			t.Fatalf("expected 0 completions from historical evidence, got %v", plan.CompletedIDs)
		}
		if len(plan.BlockedIDs) != 23 {
			t.Fatalf("expected 23 blocked nodes, got %d", len(plan.BlockedIDs))
		}
		for _, id := range []string{"07-offline", "07-pilot", "07", "A1", "A4"} {
			np, _ := plan.ExplainNode(id)
			if np.Status != NodeStatusBlocked {
				t.Errorf("expected %s blocked when only historical evidence exists, got %+v", id, np)
			}
		}
	})

	t.Run("mixed_revalidated_current_and_historical_evidence", func(t *testing.T) {
		ev := map[string]NodeEvidence{
			"F1":         {ID: "F1", Decision: DecisionInconclusive, VerifiedFallback: "offline-contract"},
			"F2":         {ID: "F2", Decision: DecisionInconclusive, VerifiedFallback: "offline-contract"},
			"07-offline": {ID: "07-offline", Decision: DecisionAdvance},
			"A1":         {ID: "A1", Decision: DecisionAdvance, CodeRevision: "430425f", Source: "A1/run-001", HistoricalImport: true},
			"D1":         {ID: "D1", Decision: DecisionAdvance, CodeRevision: "430425f", Source: "D1/run-001", HistoricalImport: true},
		}
		plan, err := g.Evaluate(ev)
		if err != nil {
			t.Fatalf("Evaluate(mixed) failed: %v", err)
		}
		if !slices.Equal(plan.CompletedIDs, []string{"F1", "F2", "07-offline"}) {
			t.Fatalf("mixed CompletedIDs = %v, want [F1 F2 07-offline]", plan.CompletedIDs)
		}
		if !slices.Equal(plan.ReadyIDs, []string{"07-pilot", "A1", "B1", "C1", "D1", "E1"}) {
			t.Fatalf("mixed ReadyIDs = %v, want [07-pilot A1 B1 C1 D1 E1]", plan.ReadyIDs)
		}
		for _, id := range []string{"A1", "D1"} {
			np, _ := plan.ExplainNode(id)
			if np.Status != NodeStatusReady || np.Decision != "" || np.Historical == nil || np.Historical.Decision != DecisionAdvance {
				t.Errorf("expected %s ready with display-only historical advance, got %+v", id, np)
			}
		}
		for _, id := range []string{"A2", "D2"} {
			np, _ := plan.ExplainNode(id)
			if np.Status != NodeStatusBlocked {
				t.Errorf("expected %s blocked while parent only has historical advance, got %+v", id, np)
			}
		}
	})
}

func TestLoadEvidenceFromResultsRejections(t *testing.T) {
	g, err := LoadGraphManifest(testGraphPath(t))
	if err != nil {
		t.Fatalf("LoadGraphManifest failed: %v", err)
	}

	t.Run("summary_without_manifest_rejected", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestHistoricalRun(t, tmp, "D1", "run-001", nil, &ExperimentSummary{
			SchemaVersion: ArtifactSchemaVersion,
			ExperimentID:  "D1",
			RunID:         "d1-seed7107",
			Decision:      DecisionAdvance,
		})
		if _, err := LoadEvidenceFromResults(g, tmp, "run-001"); err == nil || !strings.Contains(err.Error(), "manifest") {
			t.Fatalf("expected missing manifest error, got %v", err)
		}
	})

	t.Run("manifest_without_summary_rejected", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestHistoricalRun(t, tmp, "D1", "run-001", &ArtifactManifest{
			SchemaVersion: ArtifactSchemaVersion,
			ExperimentID:  "D1",
			RunID:         "d1-seed7107",
			CodeRevision:  "430425f",
		}, nil)
		if _, err := LoadEvidenceFromResults(g, tmp, "run-001"); err == nil || !strings.Contains(err.Error(), "summary") {
			t.Fatalf("expected missing summary error, got %v", err)
		}
	})

	t.Run("missing_code_revision_rejected", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestHistoricalRun(t, tmp, "D1", "run-001",
			&ArtifactManifest{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "d1-seed7107",
				CodeRevision:  "",
			},
			&ExperimentSummary{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "d1-seed7107",
				Decision:      DecisionAdvance,
			},
		)
		if _, err := LoadEvidenceFromResults(g, tmp, "run-001"); err == nil || !strings.Contains(err.Error(), "code_revision") {
			t.Fatalf("expected missing code_revision error, got %v", err)
		}
	})

	t.Run("mismatched_run_id_rejected", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestHistoricalRun(t, tmp, "D1", "run-001",
			&ArtifactManifest{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "d1-run-a",
				CodeRevision:  "430425f",
			},
			&ExperimentSummary{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "d1-run-b",
				Decision:      DecisionAdvance,
			},
		)
		if _, err := LoadEvidenceFromResults(g, tmp, "run-001"); err == nil || !strings.Contains(err.Error(), "run_id") {
			t.Fatalf("expected run_id mismatch error, got %v", err)
		}
	})

	t.Run("mismatched_experiment_id_rejected", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestHistoricalRun(t, tmp, "D1", "run-001",
			&ArtifactManifest{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "A1",
				RunID:         "a1-seed7107",
				CodeRevision:  "430425f",
			},
			&ExperimentSummary{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "a1-seed7107",
				Decision:      DecisionAdvance,
			},
		)
		if _, err := LoadEvidenceFromResults(g, tmp, "run-001"); err == nil || !strings.Contains(err.Error(), "experiment_id") {
			t.Fatalf("expected experiment_id mismatch error, got %v", err)
		}
	})

	t.Run("invalid_decision_rejected", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestHistoricalRun(t, tmp, "D1", "run-001",
			&ArtifactManifest{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "d1-seed7107",
				CodeRevision:  "430425f",
			},
			&ExperimentSummary{
				SchemaVersion: ArtifactSchemaVersion,
				ExperimentID:  "D1",
				RunID:         "d1-seed7107",
				Decision:      "bogus-decision",
			},
		)
		if _, err := LoadEvidenceFromResults(g, tmp, "run-001"); err == nil || !strings.Contains(err.Error(), "invalid decision") {
			t.Fatalf("expected invalid decision error, got %v", err)
		}
	})

	t.Run("missing_results_root_rejected", func(t *testing.T) {
		if _, err := LoadEvidenceFromResults(g, filepath.Join(t.TempDir(), "does-not-exist"), "run-001"); err == nil {
			t.Fatalf("expected error for missing results root")
		}
	})
}
