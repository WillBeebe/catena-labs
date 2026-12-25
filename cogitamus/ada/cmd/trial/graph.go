package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func loadAndEvaluateGraph(graphPath, resultsDir, runID string) (replay.GraphManifest, replay.GraphPlan, error) {
	resolved := resolveGraphPath(graphPath)
	g, err := replay.LoadGraphManifest(resolved)
	if err != nil {
		return replay.GraphManifest{}, replay.GraphPlan{}, err
	}
	ev, err := replay.LoadEvidenceFromResults(g, resultsDir, runID)
	if err != nil {
		return replay.GraphManifest{}, replay.GraphPlan{}, err
	}
	plan, err := g.Evaluate(ev)
	if err != nil {
		return replay.GraphManifest{}, replay.GraphPlan{}, err
	}
	return g, plan, nil
}

// cmdPlan prints the validated graph order, readiness table, or Mermaid diagram
// with zero filesystem side effects.
func cmdPlan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	graphPath := fs.String("graph", defaultGraphPath, "path to Ada 07 graph.json")
	resultsDir := fs.String("results", "", "optional read-only results directory for historical evidence")
	runID := fs.String("run-id", "run-001", "run directory leaf name under --results/<ID>/")
	format := fs.String("format", "table", "output format: table|mermaid|json")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	mode := strings.ToLower(strings.TrimSpace(*format))
	switch mode {
	case "table", "mermaid", "json":
	default:
		fmt.Fprintf(stderr, "plan: unsupported --format %q (want table, mermaid, or json)\n", *format)
		return 2
	}

	g, plan, err := loadAndEvaluateGraph(*graphPath, *resultsDir, *runID)
	if err != nil {
		fmt.Fprintf(stderr, "plan failed: %v\n", err)
		return 1
	}

	switch mode {
	case "mermaid":
		fmt.Fprint(stdout, g.RenderMermaid())
	case "json":
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(plan); err != nil {
			fmt.Fprintf(stderr, "plan encode failed: %v\n", err)
			return 1
		}
	default:
		fmt.Fprint(stdout, replay.FormatPlan(plan))
	}
	return 0
}

// cmdWhy explains why every node (or a specific --node) is ready or waiting,
// strictly side-effect-free.
func cmdWhy(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("why", flag.ContinueOnError)
	fs.SetOutput(stderr)
	graphPath := fs.String("graph", defaultGraphPath, "path to Ada 07 graph.json")
	resultsDir := fs.String("results", "", "optional read-only results directory for historical evidence")
	runID := fs.String("run-id", "run-001", "run directory leaf name under --results/<ID>/")
	nodeID := fs.String("node", "", "optional node ID to explain")
	format := fs.String("format", "text", "output format: text|json")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	mode := strings.ToLower(strings.TrimSpace(*format))
	switch mode {
	case "text", "json":
	default:
		fmt.Fprintf(stderr, "why: unsupported --format %q (want text or json)\n", *format)
		return 2
	}

	_, plan, err := loadAndEvaluateGraph(*graphPath, *resultsDir, *runID)
	if err != nil {
		fmt.Fprintf(stderr, "why failed: %v\n", err)
		return 1
	}

	if mode == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if strings.TrimSpace(*nodeID) != "" {
			np, ok := plan.ExplainNode(*nodeID)
			if !ok {
				fmt.Fprintf(stderr, "why failed: unknown node ID %q\n", *nodeID)
				return 1
			}
			if err := enc.Encode(np); err != nil {
				fmt.Fprintf(stderr, "why encode failed: %v\n", err)
				return 1
			}
			return 0
		}
		if err := enc.Encode(plan); err != nil {
			fmt.Fprintf(stderr, "why encode failed: %v\n", err)
			return 1
		}
		return 0
	}

	text, err := replay.FormatWhy(plan, *nodeID)
	if err != nil {
		fmt.Fprintf(stderr, "why failed: %v\n", err)
		return 1
	}
	fmt.Fprint(stdout, text)
	return 0
}
