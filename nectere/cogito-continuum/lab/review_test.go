package main

import (
	"strings"
	"testing"
)

func TestMicrophoneDefaultSavesOnlyTheFinalFact(t *testing.T) {
	_, c := fresh()
	c.open(t)
	c.input = "microphone"
	c.start(t, strings.Join(minds, ","))
	preview := c.feed(t, "My keys are in the green bag.", 0, 4, false)
	final := c.feed(t, "My keys are in the red box.", 1, 4, true)
	if len(preview.Reactions) != 12 || len(final.Reactions) != 12 {
		t.Fatal("missing listeners")
	}
	for i, r := range final.Reactions {
		if preview.Reactions[i].Count != 0 || r.Op != "save" || r.Count != 1 || !strings.Contains(r.Answer, "red box") {
			t.Fatal(preview.Reactions[i], r)
		}
	}
}

func TestReviewAtMicrophoneStart(t *testing.T) {
	_, c := fresh()
	c.open(t)
	c.targets = "atlas"
	c.review = "1"
	c.post(t, "/start", 0, nil, 400)
	c.input = "microphone"
	c.review = "yes"
	c.post(t, "/start", 0, nil, 400)
	turn := func(text, op string, count int) {
		t.Helper()
		c.review = "1"
		c.start(t, "atlas,lumen,nova")
		c.review = "" // the header cannot be revoked mid-turn
		p := c.feed(t, text, 0, 5, true)
		for _, r := range p.Reactions {
			if r.Op != op || r.Count != count {
				t.Fatal(r)
			}
		}
	}
	turn("And green keys are in the bag.", "confirm", 0)
	turn("No.", "cancel", 0)
	turn("My keys are in the bag and the bag is in the car.", "clarify", 0)
	turn("Yes.", "unknown", 0)
	turn("And green keys are in the bag.", "confirm", 0)
	turn("Yes.", "save", 1)
	c.review = "1"
	c.start(t, "atlas")
	r := c.feed(t, "Any idea where my green keys went?", 0, 5, true).Reactions[0]
	if r.Op != "where" || !strings.Contains(r.Answer, "green keys") || r.Count != 1 {
		t.Fatal(r)
	}
}
