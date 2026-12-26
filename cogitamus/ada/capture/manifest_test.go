package capture

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestManifestMatchesSWARMSpec(t *testing.T) {
	manifestPath := filepath.Join("..", "testdata", "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	// Ensure no machine-specific paths leaked into manifest.
	if strings.Contains(string(raw), "/home/") || strings.Contains(string(raw), "/Users/") {
		t.Fatalf("manifest contains machine-specific path")
	}

	m, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}

	splitCounts := map[string]int{}
	groupPauses := map[string][][]int{}
	confirmClusters := map[string]bool{}

	for _, c := range m.Cases {
		if c.Provenance != "synthetic-spec-offline" {
			t.Fatalf("case %s: provenance=%q, want synthetic-spec-offline", c.ID, c.Provenance)
		}
		splitCounts[c.Split]++
		groupPauses[c.Group] = append(groupPauses[c.Group], c.PausesMS)
		switch c.Split {
		case "pilot":
			if !c.Scored {
				t.Fatalf("pilot case %s must be scored", c.ID)
			}
		case "confirm":
			if !c.Scored {
				t.Fatalf("confirm case %s must be scored", c.ID)
			}
			confirmClusters[c.SourceCluster] = true
		case "boundary":
			if c.Scored {
				t.Fatalf("boundary case %s must not be scored", c.ID)
			}
		default:
			t.Fatalf("unexpected split %q on case %s", c.Split, c.ID)
		}
	}

	if splitCounts["pilot"] != 5 || splitCounts["confirm"] != 30 || splitCounts["boundary"] != 3 {
		t.Fatalf("split counts=%v; want pilot=5 confirm=30 boundary=3", splitCounts)
	}
	if len(confirmClusters) != 30 {
		t.Fatalf("confirm distinct source_clusters=%d, want 30", len(confirmClusters))
	}

	wantGroupPauses := map[string][][]int{
		"P1": {{0}},
		"P2": {{0}},
		"P3": {{420}},
		"P4": {{500}},
		"P5": {{320, 420}},
		"H1": {{0}, {0}, {0}, {0}, {0}},
		"H2": {{0}, {0}, {0}, {0}, {0}},
		"H3": {{320}, {380}, {420}, {500}, {540}},
		"H4": {{280}, {300}, {400}, {420}, {500}},
		"H5": {{0}, {200}, {320}, {420}, {500}},
		"H6": {{300, 420}, {320, 500}, {400, 420}, {420, 500}, {500, 540}},
		"X1": {{560}, {600}, {900}},
	}
	for group, want := range wantGroupPauses {
		if got := groupPauses[group]; !reflect.DeepEqual(got, want) {
			t.Fatalf("group %s pauses=%v, want %v", group, got, want)
		}
	}
}
