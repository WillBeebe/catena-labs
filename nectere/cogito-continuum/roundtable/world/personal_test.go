package world

import (
	"slices"
	"testing"

	"github.com/WillBeebe/nectere/v2/cogitamus/recall"
	"github.com/WillBeebe/catena-labs/nectere/cogito-continuum/speakers"
)

func TestPersonalJournals(t *testing.T) {
	ids := speakers.IDs()
	if len(households) != len(ids) {
		t.Fatalf("%d households for %d speakers", len(households), len(ids))
	}
	for _, i := range []int{-1, len(ids)} {
		if b := Personal(i); len(b.Log) != 0 || b.Next != 0 {
			t.Fatalf("out-of-range index %d received a journal", i)
		}
	}
	seen := map[string]string{}
	for i, id := range ids {
		if households[i].id != id {
			t.Fatalf("household %d belongs to %q, want %q", i, households[i].id, id)
		}
		b := Personal(i)
		if n := len(b.Current()); n != 90 {
			t.Errorf("%s has %d current facts", id, n)
		}
		if b.Next != uint64(len(b.Log)) {
			t.Errorf("%s next ID %d for %d entries", id, b.Next, len(b.Log))
		}
		var at int64
		for j, f := range b.Log {
			if f.ID != uint64(j+1) || f.At <= at || f.From != "" || f.Proof != "" ||
				f.Subject == "" || f.Subject == f.Object || f.Object == "" {
				t.Errorf("%s malformed local record %+v", id, f)
			}
			at = f.At
		}
		keys := personalQuery(t, &b, "Where are my keys?", "where", 2)
		if first := seen[keys[0].Object]; first != "" {
			t.Errorf("%s and %s keep their keys in %s", first, id, keys[0].Object)
		}
		seen[keys[0].Object] = id
		history := personalQuery(t, &b, "Where were my keys before?", "history", 3)
		sister := personalQuery(t, &b, "Who is my sister?", "who", 1)
		if keys[0] != history[0] || history[2].Object != sister[0].Subject {
			t.Errorf("%s key custody does not match history: %+v", id, history)
		}
		item := households[i].people[0].item
		held := personalQuery(t, &b, "Who has the "+item+"?", "who", 1)
		if held[0].Object != sister[0].Subject {
			t.Errorf("%s a future gift displaced its current owner: %+v", id, held)
		}
		fresh := Personal(i)
		if !slices.Equal(fresh.Log, b.Log) || &fresh.Log[0] == &b.Log[0] {
			t.Errorf("%s repeated seeding changed or shared the journal", id)
		}
	}
}

func TestPersonalDisagreementAndMissingLinks(t *testing.T) {
	for i, id := range speakers.IDs() {
		b := Personal(i)
		truck := personalQuery(t, &b, "Where is the truck?", "where", 1)[0]
		switch {
		case i < 7:
			if truck.Object != "loading dock" || personalQuery(t, &b, "Where was the truck before?", "history", 3)[1].Object != "train station" {
				t.Errorf("%s missing move from station to dock", id)
			}
		case i < 11:
			if truck.Object != "train station" {
				t.Errorf("%s missing conflicting station sighting", id)
			}
		default:
			if truck.Object != "repair shop" {
				t.Errorf("%s missing repair shop sighting", id)
			}
		}

		for _, clue := range []struct {
			subject, object string
			known           bool
		}{
			{"passport", "travel bag", i < 4},
			{"travel bag", "safe", i >= 4 && i < 8},
		} {
			question := "Where is the " + clue.subject + "?"
			if !clue.known {
				personalQuery(t, &b, question, "unknown", 0)
				continue
			}
			f := personalQuery(t, &b, question, "where", 1)[0]
			if f.Subject != clue.subject || f.Verb != "in" || f.Object != clue.object {
				t.Errorf("%s unexpected clue %+v", id, f)
			}
		}
	}
}

func personalQuery(t *testing.T, b *recall.Bank, text, op string, n int) []recall.Fact {
	t.Helper()
	var s recall.SpokenSession
	got := s.Turn(b, text, b.Log[len(b.Log)-1].At+1)
	if got.Op != op || len(got.Evidence) != n {
		t.Fatalf("%q gave %+v, want %s with %d facts", text, got, op, n)
	}
	return got.Evidence
}
