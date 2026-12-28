package roundtable

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/memoria/routing"
	"github.com/WillBeebe/nectere/v2/cogitamus/recall"
	"github.com/WillBeebe/catena-labs/nectere/cogito-continuum/roundtable/world"
)

func TestPairedMemoryExperiment(t *testing.T) {
	p := NewMemories()
	all := IDs()
	initial := map[string][]Memory{}
	for i, id := range all {
		initial[id], _ = p.Memories(id)
		if p.Counts()[id] != 100 || len(initial[id]) <= 100 || p.minds[i].history == nil {
			t.Fatal(id, len(initial[id]))
		}
		if i > 0 && p.minds[i-1].history == p.minds[i].history {
			t.Fatal("shared ledger")
		}
	}
	cases := []struct {
		question string
		actions  map[string]int
		distinct int
	}{
		{"Where are my keys?", map[string]int{"personal": 12}, 12},
		{"Where is the truck?", map[string]int{"revise": 6, "pushback": 6}, 3},
		{"When was Ronald Reagan president?", map[string]int{"keep": 8, "lead": 4}, 2},
		{"Where is the passport?", map[string]int{"connect": 12}, 2},
		{"Who wrote Frankenstein?", map[string]int{"keep": 1, "lead": 11}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.question, func(t *testing.T) {
			before := react(t, p, false, tc.question, all...)
			after := react(t, p, true, tc.question, all...)
			reversed := slices.Clone(all)
			slices.Reverse(reversed)
			again := react(t, p, true, tc.question, reversed...)
			slices.Reverse(again)
			counts := map[string]int{}
			distinct := map[string]bool{}
			for i, r := range after {
				x := r.Exchange
				if before[i].Exchange != nil || before[i].Answer != r.Answer || x == nil || r.Count != 100 || r.Answer != again[i].Answer || !reflect.DeepEqual(x, again[i].Exchange) {
					t.Fatalf("changing the order or repeating the turn changed the comparison: %+v %+v", r, again[i])
				}
				counts[x.Action]++
				distinct[r.Answer] = true
				if x.Peer != "" && (x.Trials != 11 || x.Hits > x.Trials || x.Peer == r.Mind) {
					t.Fatal(x)
				}
				switch x.Action {
				case "revise":
					if x.Wins < 3 || x.Wins < 2*x.Losses || x.Peer == x.ReplyBy || x.ReplyBy == "" || !strings.Contains(x.Answer, "train station") {
						t.Fatal(x)
					}
				case "connect":
					if strings.Contains(r.Answer, "safe") || !strings.Contains(x.Answer, "travel bag is in the safe") || x.Followup != "Where is the travel bag?" || x.ReplyBy == "" {
						t.Fatal(x)
					}
				case "lead":
					if r.Op != "unknown" || x.Peer == "" || !strings.Contains(x.Answer, display(x.Peer)) {
						t.Fatal(x)
					}
				default:
					if r.Answer != x.Answer {
						t.Fatal(x)
					}
				}
			}
			t.Logf("%d distinct independent responses, including abstentions; discussion %v", len(distinct), counts)
			if !maps.Equal(tc.actions, counts) || tc.distinct != len(distinct) {
				t.Fatal(counts, len(distinct))
			}
		})
	}
	for _, id := range all {
		got, _ := p.Memories(id)
		if !slices.Equal(got, initial[id]) {
			t.Fatalf("%s's journal changed during a discussion", id)
		}
	}
}

func TestTruckCounterfactuals(t *testing.T) {
	// Neither possible answer key goes to the readers. The same decisions
	// can be helpful or harmful depending on which sighting was current.
	const question = "Where is the truck?"
	p := NewMemories()
	out := react(t, p, true, question, ids[:]...)
	for truth, want := range map[string][2]int{"loading dock": {7, 1}, "train station": {4, 10}, "repair shop": {1, 1}} {
		scores := [2]int{}
		for _, r := range out {
			if strings.Contains(r.Answer, truth) {
				scores[0]++
			}
			if strings.Contains(r.Exchange.Answer, truth) {
				scores[1]++
			}
		}
		t.Logf("if %s is correct, independent %d/12, after discussion %d/12", truth, scores[0], scores[1])
		if scores != want {
			t.Fatal(truth, scores)
		}
	}
	if out[4].Exchange.Wins >= 3 || !strings.Contains(out[4].Exchange.Why, "wins") || !strings.Contains(out[11].Exchange.Why, "don't remember") {
		t.Fatal("expected two different reasons for pushback", out[4].Exchange, out[11].Exchange)
	}
	// Remove the other station witnesses, then remove the underlying
	// trust observations. Neither intervention changes the journals.
	if r := react(t, p, true, question, "atlas", "lyra")[0]; r.Exchange.Action != "pushback" {
		t.Fatal(r)
	}
	for i := range p.minds {
		p.minds[i].history.trust = routing.Ledger{}
	}
	for _, r := range react(t, p, true, question, ids[:]...) {
		if r.Exchange.Answer != r.Answer || r.Exchange.Peer != "" {
			t.Fatal(r)
		}
	}
}

func TestMissingLinkHasToComeFromASelectedWitness(t *testing.T) {
	const question = "Where is my passport?"
	p := NewMemories()
	for _, group := range [][]string{{"atlas", "lumen", "zara"}, {"sage", "lyra", "zara"}, {"nova"}} {
		for _, r := range react(t, p, true, question, group...) {
			if strings.Contains(r.Answer, "safe") || r.Exchange != nil && strings.Contains(r.Exchange.Answer, "safe") {
				t.Fatal(r)
			}
		}
	}
	if x := react(t, p, true, question, "atlas", "sage")[0].Exchange; x.Action != "connect" || x.ReplyBy != "sage" {
		t.Fatal(x)
	}
	// Exercise the same search on different evidence. A cycle, proximity
	// or a second-hand location must not become a containment inference.
	for _, tc := range []struct {
		verb, object, from string
		connect            bool
	}{
		{"in", "linen closet", "", true}, {"in", "passport", "", false},
		{"near", "safe", "", false}, {"in", "safe", "atlas", false},
	} {
		for i, f := range p.minds[4].bank.Log {
			if f.Subject == "travel bag" {
				f.Verb, f.Object, f.From = tc.verb, tc.object, tc.from
				p.minds[4].bank.Log[i] = f
			}
		}
		x := react(t, p, true, question, "atlas", "sage")[0].Exchange
		if (x.Action == "connect") != tc.connect || tc.connect && !strings.Contains(x.Answer, tc.object) {
			t.Fatal(tc, x)
		}
	}
}

func TestSpeakerEchoesCannotOutvoteFirstHandEvidence(t *testing.T) {
	p := NewMemories()
	// The same update to two listeners isn't two new independent sightings.
	react(t, p, true, "The truck is at the train station.", "lumen", "nova")
	r := react(t, p, true, "Where is the truck?", "atlas", "lumen", "nova", "lyra")
	if r[0].Exchange.Action == "revise" || r[0].Exchange.ReplyBy != "" || r[1].Exchange != nil || r[2].Exchange != nil {
		t.Fatal(r, r[0].Exchange)
	}
	p.Reset()
	if x := react(t, p, true, "Where is the truck?", ids[:]...)[0].Exchange; x.Action != "revise" {
		t.Fatal(x)
	}
}

func TestEqualTrustOnIncompatibleLeadsAbstains(t *testing.T) {
	h := &experience{pairs: map[string]map[string]routing.Counts{field: {}}}
	h.observe(field, 0, "atlas", map[string]bool{"lyra": true, "mae": true, "atlas": false})
	c := claim{id: "atlas", topic: field, history: h}
	a := recall.Edge{Subject: "truck", Verb: "at", Object: "train station"}
	b := recall.Edge{Subject: "truck", Verb: "at", Object: "repair shop"}
	if _, ok := c.choose(map[string]recall.Edge{"lyra": a, "mae": b}); ok {
		t.Fatal("tie broken by name")
	}
}

func TestReferenceCoverageAfterDiscussion(t *testing.T) {
	p := NewMemories()
	known, leads, unresolved := 0, 0, 0
	for _, question := range world.KnowledgeQuestions() {
		replies := react(t, p, true, question, ids[:]...)
		for _, r := range replies {
			x := r.Exchange
			if x == nil {
				t.Fatal(question, r)
			}
			switch x.Action {
			case "keep":
				if r.Op != "reference" || r.Answer != x.Answer {
					t.Fatal(question, r, x)
				}
				known++
			case "lead":
				i := slices.Index(ids[:], x.Peer)
				if i < 0 || replies[i].Op != "reference" || !strings.HasSuffix(x.Answer, replies[i].Answer) || r.Op != "unknown" {
					t.Fatal(question, r, x)
				}
				leads++
			case "unknown":
				if x.Answer != r.Answer || r.Op != "unknown" {
					t.Fatal(question, r, x)
				}
				unresolved++
			default:
				t.Fatal(question, r, x)
			}
		}
	}
	t.Logf("432 listener questions, %d independent answers, %d attributed leads, %d unresolved", known, leads, unresolved)
	if known != 120 || leads != 294 || unresolved != 18 {
		t.Fatal(known, leads, unresolved)
	}
}
