// Command tatrix expands the research catalog into review-only Ada Tatrix graphs.
// No dependency on Ada internals or live services. Validate outputs with ada plan.
package main

import (
	"archive/zip"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

//go:embed catalog.txt
var catalog string

type graph struct {
	Campaign    string         `json:"campaign"`
	Description string         `json:"description"`
	Policy      map[string]any `json:"policy"`
	Nodes       []node         `json:"nodes"`
}
type node struct {
	ID         string            `json:"id"`
	Title      string            `json:"title"`
	Kind       string            `json:"kind"`
	Wave       string            `json:"wave"`
	Target     string            `json:"target"`
	After      []string          `json:"after,omitempty"`
	Modes      map[string]string `json:"edge_modes,omitempty"`
	Tier       int               `json:"required_win_tier,omitempty"`
	Holdout    bool              `json:"holdout_confirmation,omitempty"`
	Hypothesis string            `json:"hypothesis"`
	Comparator string            `json:"comparator"`
	Metric     string            `json:"primary_metric"`
	Window     string            `json:"exposure_window"`
	Stop       string            `json:"stopping_rule"`
	Cost       int               `json:"expected_cost_millicents"`
	Rollback   string            `json:"rollback_path"`
	Group      string            `json:"overlap_group"`
	Treatment  string            `json:"treatment_key"`
}

func newGraph(key, guard string, part int) graph {
	id := fmt.Sprintf("atlas-%s-%d", key, part)
	return graph{
		Campaign:    id,
		Description: "Proposed offline contrasts only. All execution disabled. One millicent is a schema sentinel, not an estimate. Replace with verified costs before approval. " + guard,
		Policy: map[string]any{
			"origin": "user", "creator": "atlas-draft", "policy_rev": 1,
			"allow_offline": false, "allow_canary": false, "allow_production": false,
			"allow_rollback": false, "data_permitted": false, "rollback_required": true,
			"shared_spend_ceiling_millicents": 1, "shared_concurrency_ceiling": 1,
			"max_open_nodes": 64, "max_depth": 6, "max_total_budget_slots": 64,
			"quarantined_treatments": map[string]string{
				"exp3pverifiertiering": "exp-3p-verifier-tiering",
				"exp3ppaceenvelope":    "exp-3p-pace-envelope",
				"expgeminicallbalance": "exp-gemini-call-balance",
			},
		},
		Nodes: []node{{
			ID: id + ".freeze", Title: "Freeze the study contract", Kind: "experiment", Target: "offline", Wave: "protocol",
			Hypothesis: "Reference replay is reproducible with traceable assignments.",
			Comparator: "Second replay of the same pinned reference", Metric: "mismatches", Window: "Two independent control replays",
			Stop: "Require zero mismatches and gaps, data rights, pinned epoch and policy, cohort definitions, disjoint root splits, sample floors, adjusted thresholds, spend and rollback receipts. Return interface_ok only on success.",
			Cost: 1, Rollback: "discard-draft",
		}},
	}
}

func (g *graph) contrast(id, title, lane, group, idea, control, metric, guard string, parents ...string) {
	n := node{
		ID: id, Title: title, Wave: lane, Group: group, Kind: "experiment", Target: "offline",
		Treatment: id, Cost: 1, Rollback: "restore-frozen-reference",
		Hypothesis: idea + " reduces " + metric + " under " + lane + ".",
		Comparator: control, Metric: metric, Window: "Frozen development roots: " + lane,
		Stop: "Require a multiplicity-adjusted improvement beyond the preregistered margin and pass: " + guard + ". Retire on harm; hold on insufficient or contaminated data. Simulation never authorizes adoption.",
	}
	if len(parents) == 0 {
		n.After = []string{g.Nodes[0].ID}
		n.Modes = map[string]string{g.Nodes[0].ID: "interface_only"}
	} else {
		n.After = parents
		n.Tier = 2
		if len(parents) > 1 {
			n.Kind = "combined"
		}
	}
	g.Nodes = append(g.Nodes, n)
	n.ID += ".confirm"
	n.Title = "Confirm: " + title
	n.Kind = "replication"
	n.Modes = nil
	n.Tier = 1
	n.After = []string{id}
	n.Holdout = true
	n.Window = "One sealed, independent root split for " + id
	n.Stop = "Replicate unchanged against the same comparator. Tier 2 permits review only. " + n.Stop
	g.Nodes = append(g.Nodes, n)
}

func graphs(text string) ([]graph, error) {
	var out []graph
	var sector []string
	i := 8
	for line, s := range strings.Split(strings.TrimSpace(text), "\n") {
		f := strings.Split(s, "|")
		if strings.HasPrefix(s, "#") {
			if len(f) != 5 || i != 8 {
				return nil, fmt.Errorf("invalid sector near line %d", line+1)
			}
			sector = f
			sector[0] = strings.TrimPrefix(f[0], "#")
			i = 0
			continue
		}
		if len(f) != 6 || len(sector) == 0 || i >= 8 {
			return nil, fmt.Errorf("invalid study at line %d", line+1)
		}
		if i%2 == 0 {
			out = append(out, newGraph(sector[0], sector[4], i/2+1))
		}
		g := &out[len(out)-1]
		guard := sector[4]
		for j, lane := range []string{"reference eligibility", sector[2], sector[3]} {
			id := f[0] + []string{"", ".pressure", ".shift"}[j]
			group := sector[0] + "-" + []string{"reference", "pressure", "shift"}[j]
			base := "Pinned current behavior on matched eligible roots; ablate the feature if already enabled"
			g.contrast(id, f[1], lane, group, f[2], base, f[5], guard)
			g.contrast(id+".hedge", f[1]+" / hedge", lane, group, f[3], base, f[5], guard)
			g.contrast(id+".trim", f[1]+" / trim", lane, group, f[4], "Confirmed primary at equal safety and quality", f[5], guard, id+".confirm")
			g.contrast(id+".both", f[1]+" / interaction", lane, group, "A compatible joint policy combining: "+f[2]+" + "+f[3], "Better confirmed single and frozen control; block incompatible combinations", f[5], guard, id+".confirm", id+".hedge.confirm")
		}
		if f[0] == "exp-free-flash-precheck" {
			g.contrast("verify-pair", "Dual verification + Flash precheck", "reference eligibility", "verify-reference", "The joint treatment", "Better confirmed single and control; require common four-cell eligibility", f[5], guard, "exp-dual-google-verify-std.confirm", f[0]+".confirm")
		}
		if f[0] == "critic" {
			g.contrast("review-pair", "Rework + evidence critic", "reference eligibility", "review-reference", "Both advisory interventions", "Better single and control; require downstream outcomes", "repairs_per_accepted_root", guard, "rework.confirm", "critic.confirm")
		}
		i++
	}
	if i != 8 || len(out) == 0 {
		return nil, fmt.Errorf("incomplete catalog")
	}
	return out, nil
}

func writeArchive(w io.Writer) error {
	gs, err := graphs(catalog)
	if err != nil {
		return err
	}
	z := zip.NewWriter(w)
	for _, g := range gs {
		f, err := z.Create(g.Campaign + ".json")
		if err != nil {
			return err
		}
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		if err = enc.Encode(g); err != nil {
			return err
		}
	}
	return z.Close()
}
func main() {
	if err := writeArchive(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
