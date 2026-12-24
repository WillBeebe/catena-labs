package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/transfer/runtime/internal/runtimew5"
)

func TestRuntimeW5MatchesFrozenResults(t *testing.T) {
	got, err := RunAll()
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join("results", "runtime_transfer.json"))
	if err != nil {
		t.Fatalf("read frozen runtime_transfer.json: %v", err)
	}
	var want SuiteReport
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("unmarshal frozen runtime_transfer.json: %v", err)
	}
	if got.CanonicalDigest != want.CanonicalDigest {
		t.Fatalf("canonical digest drift vs frozen runtime_transfer.json: got %s want %s", got.CanonicalDigest, want.CanonicalDigest)
	}
	if len(got.ScheduleMatrix) != len(want.ScheduleMatrix) {
		t.Fatalf("schedule matrix len mismatch: got %d want %d", len(got.ScheduleMatrix), len(want.ScheduleMatrix))
	}
	if len(got.ReverseTransfer) != len(want.ReverseTransfer) {
		t.Fatalf("reverse transfer len mismatch: got %d want %d", len(got.ReverseTransfer), len(want.ReverseTransfer))
	}
}

func TestRuntimeW5NodeAndGraphEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		node ReplayNode
	}{
		{"oversized_id", ReplayNode{ID: strings.Repeat("a", spec.MaxIDLen+1), Label: "cup", Weight: 0.5, Confidence: 0.5, Freshness: 0.5}},
		{"invalid_utf8_id", ReplayNode{ID: "a\xffb", Label: "cup", Weight: 0.5, Confidence: 0.5, Freshness: 0.5}},
		{"oversized_label", ReplayNode{ID: "n1", Label: strings.Repeat("x", spec.MaxLabelLen+1), Weight: 0.5, Confidence: 0.5, Freshness: 0.5}},
		{"invalid_utf8_label", ReplayNode{ID: "n1", Label: "cup\xff", Weight: 0.5, Confidence: 0.5, Freshness: 0.5}},
		{"leading_dash_id", ReplayNode{ID: "-n1", Label: "cup", Weight: 0.5, Confidence: 0.5, Freshness: 0.5}},
		{"non_ascii_id", ReplayNode{ID: "n1é", Label: "cup", Weight: 0.5, Confidence: 0.5, Freshness: 0.5}},
		{"control_char_label", ReplayNode{ID: "n1", Label: "cup\n", Weight: 0.5, Confidence: 0.5, Freshness: 0.5}},
		{"neg_weight", ReplayNode{ID: "n1", Label: "cup", Weight: -0.01, Confidence: 0.5, Freshness: 0.5}},
		{"gt1_confidence", ReplayNode{ID: "n1", Label: "cup", Weight: 0.5, Confidence: 1.01, Freshness: 0.5}},
		{"neg_freshness", ReplayNode{ID: "n1", Label: "cup", Weight: 0.5, Confidence: 0.5, Freshness: -0.1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.node.Validate(); !errors.Is(err, ErrInvalidGraph) {
				t.Fatalf("node.Validate() = %v, want ErrInvalidGraph", err)
			}
		})
	}

	// Verify >256 nodes path validates cleanly and catches late duplicates.
	largeNodes := make([]ReplayNode, 260)
	for i := range largeNodes {
		largeNodes[i] = ReplayNode{
			ID:         fmt.Sprintf("node-%04d", i),
			Label:      "cup",
			Weight:     0.5,
			Confidence: 0.5,
			Freshness:  0.5,
		}
	}
	largeGraph := ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1", Epoch: 1, Nodes: largeNodes}
	if err := largeGraph.Validate(); err != nil {
		t.Fatalf("large valid graph failed validation: %v", err)
	}
	largeNodes[259].ID = largeNodes[0].ID
	if err := largeGraph.Validate(); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("large duplicate graph = %v, want ErrInvalidGraph", err)
	}

	// Oversized / invalid UTF-8 expected schema in FenceCheck must return ErrInvalidGraph.
	clean, err := BuildCleanGraph("pod-alpha-1", DefaultGroundTruth())
	if err != nil {
		t.Fatalf("BuildCleanGraph: %v", err)
	}
	if err := FenceCheck(clean, clean.GraphVersion, strings.Repeat("s", spec.MaxLabelLen+1), clean.StateDigest); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("oversized expected schema = %v, want ErrInvalidGraph", err)
	}
	if err := FenceCheck(clean, clean.GraphVersion, "bad\xffschema", clean.StateDigest); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("invalid UTF-8 expected schema = %v, want ErrInvalidGraph", err)
	}
}

func TestRuntimeW5FloatNaNInfParityInEvaluateWithGraph(t *testing.T) {
	// Verify IEEE-754 parity under Fari totalOrder:
	// - NaN priorScore must NOT override local cold estimate (even though totalOrder has NaN > finite).
	// - +Inf priorScore MUST override finite ObservationWt.
	// - +Inf ObservationWt must NOT be overridden by finite priorScore.
	truth := []GroundTruthNode{
		{ID: "n-nan-prior", TrueLabel: "cup", ColdEstimate: "cup", ObservationWt: 0.4},
		{ID: "n-nan-obs", TrueLabel: "book", ColdEstimate: "book", ObservationWt: math.NaN()},
		{ID: "n-inf-prior", TrueLabel: "lamp", ColdEstimate: "unknown", ObservationWt: 100.0},
		{ID: "n-inf-obs", TrueLabel: "keys", ColdEstimate: "keys", ObservationWt: math.Inf(1)},
	}
	g := ReplayGraph{
		Nodes: []ReplayNode{
			{ID: "n-nan-prior", Label: "wrong", Weight: math.NaN(), Confidence: 1.0},
			{ID: "n-nan-obs", Label: "wrong", Weight: 10.0, Confidence: 1.0},
			{ID: "n-inf-prior", Label: "lamp", Weight: math.Inf(1), Confidence: 1.0},
			{ID: "n-inf-obs", Label: "wrong", Weight: 100.0, Confidence: 1.0},
		},
	}
	acc, lat, err := evaluateWithGraph(g, truth)
	if err != nil {
		t.Fatalf("evaluateWithGraph: %v", err)
	}
	if acc != 1.0 || lat != 28.0 {
		t.Fatalf("evaluateWithGraph NaN/Inf parity = (acc=%v, lat=%v), want (1.0, 28.0)", acc, lat)
	}

	// Verify Try* traps on over-capacity slice cleanly as error instead of panicking.
	over := make([]runtimew5.TruthEvalNode, 257)
	if _, err := runtimew5.TryReconstructColdStart(over); err == nil {
		t.Fatalf("expected bound error on 257-element TryReconstructColdStart")
	}
}
