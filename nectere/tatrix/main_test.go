package main

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestAtlas(t *testing.T) {
	gs, err := graphs(catalog)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	edges, holds := 0, 0
	for _, g := range gs {
		if len(g.Nodes) > 64 {
			t.Fatal(g.Campaign)
		}
		for _, k := range []string{"allow_offline", "allow_production", "allow_canary", "allow_rollback", "data_permitted"} {
			if g.Policy[k] != false {
				t.Fatal(k)
			}
		}
		local := map[string]bool{}
		for i, n := range g.Nodes {
			if ids[n.ID] || n.Target != "offline" || n.Metric == "" {
				t.Fatal(n.ID)
			}
			if (i == 0) != (len(n.After) == 0) {
				t.Fatal(n.ID)
			}
			for _, p := range n.After {
				edges++
				if !local[p] {
					t.Fatalf("invalid edge %s → %s", p, n.ID)
				}
				if n.Holdout {
					if n.Tier != 1 || p+".confirm" != n.ID {
						t.Fatal(n.ID)
					}
				} else if p == g.Nodes[0].ID {
					if n.Modes[p] != "interface_only" {
						t.Fatal(n.ID)
					}
				} else if n.Tier != 2 || !strings.HasSuffix(p, ".confirm") {
					t.Fatal(n.ID)
				}
			}
			if n.Holdout {
				holds++
			}
			ids[n.ID] = true
			local[n.ID] = true
		}
	}
	if len(gs) != 64 || len(ids) != 3140 || edges != 3462 || holds != 1538 || !ids["verify-pair.confirm"] || !ids["review-pair.confirm"] {
		t.Fatal(len(gs), len(ids), edges, holds)
	}
	var a, b bytes.Buffer
	for _, dst := range []*bytes.Buffer{&a, &b} {
		if err := writeArchive(dst); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("unstable archive")
	}
}

func TestAtlasHTMLCatalogParity(t *testing.T) {
	raw, err := os.ReadFile("atlas.html")
	if err != nil {
		t.Fatal(err)
	}
	const startTag = "<script type=\"text/plain\" id=\"catalog\">\n"
	const endTag = "</script>"
	_, after, ok := strings.Cut(string(raw), startTag)
	if !ok {
		t.Fatal("missing catalog script block in atlas.html")
	}
	embedded, _, ok := strings.Cut(after, endTag)
	if !ok {
		t.Fatal("unterminated catalog script block in atlas.html")
	}
	if strings.TrimSpace(embedded) != strings.TrimSpace(catalog) {
		t.Fatal("atlas.html embedded catalog drifted from catalog.txt")
	}
}

func TestAtlasHTMLNoExternalCDNsAndLiveOverlayContract(t *testing.T) {
	raw, err := os.ReadFile("atlas.html")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, banned := range []string{"http://", "https://", "//cdn", "unpkg.com", "jsdelivr.net", "fonts.googleapis.com"} {
		if strings.Contains(strings.ToLower(src), banned) {
			t.Fatalf("atlas.html must remain 100%% self-contained; found %q", banned)
		}
	}
	for _, required := range []string{
		"nectere-atlas-live/v1",
		"127.0.0.1",
		"localhost",
		"[::1]",
		"Live Tatrix state",
		"Tatrix-added",
		"soak_remaining_sec",
		"control_n",
		"treatment_n",
		"experiment_id",
		"60000",
		"validateLiveSnapshot",
		"Array.isArray",
		"redirect: 'error'",
		"dry_run",
		"autonomous",
		"interface_ok",
		"fallback",
		"draft",
	} {
		if !strings.Contains(src, required) {
			t.Fatalf("atlas.html missing live-overlay contract token %q", required)
		}
	}
}

func TestAtlasPublicSafeDocs(t *testing.T) {
	dollarRE := regexp.MustCompile(`\$[0-9]`)
	for _, file := range []string{"PLAN.md", "README.md", "atlas.html"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		banned := []string{"/usr/local/", "/home/", "/Users/", "@google.com"}
		if u := os.Getenv("USER"); len(u) >= 3 && u != "root" && u != "runner" {
			banned = append(banned, u)
		}
		for _, bad := range banned {
			if strings.Contains(text, bad) {
				t.Fatalf("%s contains non-public string %q", file, bad)
			}
		}
		if dollarRE.MatchString(text) {
			t.Fatalf("%s contains hardcoded dollar figure", file)
		}
	}
}
