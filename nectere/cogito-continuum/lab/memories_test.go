package main

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/cogito-continuum/roundtable"
)

// Add a route-specific header while retaining the normal client checks.
func (c client) withHeader(key, value string) client {
	handler := c.handler
	c.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(key, value)
		handler.ServeHTTP(w, r)
	})
	return c
}

func (c client) memoryRoom(t *testing.T) client {
	t.Helper()
	opening := c.withHeader("X-Experiment", "memories")
	opening.open(t)
	c.room = opening.room
	return c
}

func (c client) journal(t *testing.T, mind string) []roundtable.Memory {
	t.Helper()
	return decode[[]roundtable.Memory](t, c.withHeader("X-Mind", mind).post(t, "/memories", 0, nil, 200))
}

func (c client) ask(t *testing.T, targets, text string) update {
	t.Helper()
	c.targets = targets
	packet := decode[update](t, c.post(t, "/ask", 0, []byte(text), 200))
	if !packet.Final || packet.Transcript != strings.TrimSpace(text) || len(packet.Reactions) != strings.Count(targets, ",")+1 {
		t.Fatalf("unexpected typed reply %+v", packet)
	}
	return packet
}

func TestMemoryRoomJournalsAndReset(t *testing.T) {
	_, base := fresh()
	c, other := base.memoryRoom(t), base.memoryRoom(t)
	atlas, lumen := c.journal(t, "atlas"), c.journal(t, "lumen")
	current, earlier, references := 0, 0, 0
	for _, row := range atlas {
		if row.Text == "" {
			t.Fatal("empty observation")
		}
		if row.Earlier {
			earlier++
			continue
		}
		current++
		if row.Question != "" {
			references++
		}
	}
	if current != 100 || earlier == 0 || references != 10 {
		t.Fatalf("atlas has %d current, %d earlier, %d reference facts", current, earlier, references)
	}

	r := c.ask(t, "lumen,atlas", "  Where are my keys?  ").Reactions
	if r[0].Mind != "lumen" || !strings.Contains(r[0].Answer, "red box") || r[1].Mind != "atlas" || !strings.Contains(r[1].Answer, "green bag") {
		t.Fatal(r)
	}
	answer := c.ask(t, "atlas", "When was Reagan president?").Reactions[0]
	if answer.Op != "reference" || !strings.Contains(answer.Answer, "1981") || !strings.Contains(answer.Answer, "1989") {
		t.Fatal(answer)
	}

	saved := c.ask(t, "atlas", "My lunchbox is in the pantry.").Reactions[0]
	if saved.Op != "save" || saved.Count != 101 || len(c.journal(t, "atlas")) != len(atlas)+1 {
		t.Fatal(saved)
	}
	if !slices.Equal(c.journal(t, "lumen"), lumen) || !slices.Equal(other.journal(t, "atlas"), atlas) {
		t.Fatal("save crossed a listener or room boundary")
	}
	counts := decode[map[string]int](t, c.post(t, "/reset", 0, nil, 200))
	if len(counts) != 12 || !slices.Equal(c.journal(t, "atlas"), atlas) {
		t.Fatal("reset did not restore the experiment", counts)
	}
	for id, n := range counts {
		if n != 100 {
			t.Fatalf("%s reset to %d", id, n)
		}
	}
	c.post(t, "/close", 0, nil, 200)
	c.withHeader("X-Mind", "atlas").post(t, "/memories", 0, nil, 410)
	c.post(t, "/ask", 0, []byte("Where are my keys?"), 410)
}

func TestMemoryRoomSpeech(t *testing.T) {
	_, base := fresh()
	c := base.memoryRoom(t)
	c.input = "microphone"
	before := c.journal(t, "atlas")
	c.start(t, strings.Join(minds, ","))
	preview := c.feed(t, "where is the truck", 0, 5, false)
	c.post(t, "/ask", 0, []byte("My keys are in the sink."), 409)
	final := c.feed(t, preview.Transcript, 1, 0, true)
	if len(preview.Reactions) != 12 || len(final.Reactions) != 12 {
		t.Fatal("missing speech replies")
	}
	for i, r := range final.Reactions {
		partial := preview.Reactions[i]
		if partial.Mind != minds[i] || partial.Exchange != nil || partial.Op != "where" || r.Mind != minds[i] || r.Answer != partial.Answer || r.Exchange == nil || r.Exchange.Action == "" || r.Count != 100 {
			t.Fatal(partial, r)
		}
	}
	if !slices.Equal(before, c.journal(t, "atlas")) {
		t.Fatal("discussion or rejected question altered the journal")
	}

	c.start(t, "atlas")
	c.feed(t, "my lunchbox is in the pantry", 0, 4, false)
	if !slices.Equal(before, c.journal(t, "atlas")) {
		t.Fatal("preview persisted")
	}
	c.feed(t, "my lunchbox is in the garage", 1, 4, true)
	r := c.ask(t, "atlas", "Where is the lunchbox?").Reactions[0]
	if r.Count != 101 || !strings.Contains(r.Answer, "garage") || len(c.journal(t, "atlas")) != len(before)+1 {
		t.Fatal("expected one final observation", r)
	}
}

func TestMemoryRoomGuards(t *testing.T) {
	l, base := fresh()
	c := base.memoryRoom(t)
	base.open(t)
	base.targets = "atlas"
	base.withHeader("X-Experiment", "memories").post(t, "/ask", 0, []byte("Where are my keys?"), 409)
	base.withHeader("X-Mind", "atlas").post(t, "/memories", 0, nil, 400)
	if counts := decode[map[string]int](t, base.post(t, "/reset", 0, nil, 200)); !maps.Equal(counts, emptyCounts()) {
		t.Fatal(counts)
	}

	for _, id := range []string{"", "missing", "atlas,lumen"} {
		c.withHeader("X-Mind", id).post(t, "/memories", 0, nil, 400)
	}
	for _, targets := range []string{"", "missing", "atlas,atlas", "atlas,missing"} {
		c.targets = targets
		c.post(t, "/ask", 0, []byte("My keys are in the sink."), 400)
	}
	c.targets = "atlas"
	for _, body := range []string{"", " \t\n", "\xff", strings.Repeat("x", 1025)} {
		c.post(t, "/ask", 0, []byte(body), 400)
	}
	s := l.rooms[c.room]
	if s.turns != 0 {
		t.Fatal("invalid questions consumed turns", s.turns)
	}
	s.turns = 999
	c.ask(t, "atlas", "Where is the truck?")
	c.post(t, "/ask", 0, []byte("Where is the truck?"), 409)
	c.post(t, "/start", 0, nil, 409)
	c.post(t, "/reset", 0, nil, 200)
	c.ask(t, "atlas", "Where is the truck?")
}
