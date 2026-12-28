package world

import (
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/nectere/v2/cogitamus/recall"
)

func knowledgeBank(t *testing.T, index int) recall.Bank {
	t.Helper()
	var b recall.Bank
	for i, e := range Knowledge(index) {
		if _, err := b.Learn(e, "source", "receipt", int64(i)); err != nil {
			t.Fatalf("listener %d cannot learn %+v: %v", index, e, err)
		}
	}
	return b
}

func TestKnowledgeCoverage(t *testing.T) {
	questions := KnowledgeQuestions()
	counts := map[string]int{}
	for i := range 12 {
		b := knowledgeBank(t, i)
		if len(b.Log) != 10 || len(b.Current()) != 10 {
			t.Fatalf("listener %d has %d records and %d attributes", i, len(b.Log), len(b.Current()))
		}
		local := map[string]recall.Fact{}
		for _, f := range b.Current() {
			q := KnowledgeQuestion(f.Edge)
			if f.Verb != "attribute" || q == "" || !slices.Contains(questions, q) {
				t.Fatalf("missing question for %+v", f)
			}
			local[q] = f
			counts[q]++
		}
		if len(local) != 10 {
			t.Fatalf("listener %d has only %d distinct questions", i, len(local))
		}
		for _, q := range questions {
			ans, got, matched := LookupKnowledge(b, q)
			want, known := local[q]
			if !matched || (known && (got == nil || *got != want || ans != want.Object+".")) ||
				(!known && (got != nil || ans != "I don't know that yet.")) {
				t.Errorf("listener %d, %q got %q %+v %t, local fact %+v", i, q, ans, got, matched, want)
			}
		}
	}
	if len(counts) != len(questions) || len(counts) != 36 {
		t.Fatalf("%d distinct facts for %d questions", len(counts), len(questions))
	}
	for q, n := range counts {
		want := 4
		switch q {
		case "When was Ronald Reagan president?":
			want = 8
		case "What is the largest planet?":
			want = 12
		default:
			if strings.HasPrefix(q, "Who wrote ") {
				want = 1
			}
		}
		if n != want {
			t.Errorf("%q has %d witnesses, want %d", q, n, want)
		}
	}
}

func TestKnowledgeSpeech(t *testing.T) {
	b := knowledgeBank(t, 0)
	const dates = "January 20, 1981 to January 20, 1989."
	for q, want := range map[string]string{
		"When was Reagan the president?":                           dates,
		"When was, was Reagan president of the U.S.?":              dates,
		"When did President Ronald Reagan serve?":                  dates,
		"OKAY, so, um, when was Ronald Regan president?":           dates,
		"What years was Ronald Reagan the U.S. President?":         dates,
		"When did Reagan serve as president of the United States?": dates,
		"Can you tell me when Reagan was the president?":           dates,
		"When was Reagan’s presidency?":                            dates,
		"What’s the capital city of France?":                       "Paris.",
		"whats Japan's capital please":                             "Tokyo.",
		"whats japans capital":                                     "Tokyo.",
		"Which planet is the biggest in our solar system?":         "Jupiter.",
		"What's the hottest planet in the solar system?":           "Venus.",
		"Who’s the author of Frankenstein?":                        "Mary Shelley.",
		"Who was the first man to walk on the moon?":               "Neil Armstrong.",
		"What is oxygen's atomic number?":                          "8.",
		"When was the Declaration of Independence adopted?":        "July 4, 1776.",
	} {
		if got, f, matched := LookupKnowledge(b, q); !matched || f == nil || got != want {
			t.Errorf("%q gave %q, want %q", q, got, want)
		}
	}
	for _, q := range []string{
		"Where are my keys?", "Forget who wrote Frankenstein", "Was Reagan the president?",
		"When was Reagan elected?", "When was Reagan not president?", "When was Reagan president of the union?",
		"When was Barack Reagan president?", "Who wrote Frankenstein in our solar system?",
		"When was Reagan president and where is my truck?", "Who is president?", "",
	} {
		if got, f, matched := LookupKnowledge(b, q); matched || f != nil || got != "" {
			t.Errorf("mistook %q for a knowledge question", q)
		}
	}
}

func TestKnowledgeEvidenceChanges(t *testing.T) {
	b := knowledgeBank(t, 11)
	const q = "When was Reagan the president?"
	if _, f, matched := LookupKnowledge(b, q); !matched || f != nil {
		t.Fatal("unseeded listener knew Reagan's term")
	}
	edge := recall.Edge{Subject: "Ronald Reagan", Verb: "attribute", Detail: "presidency", Object: "1981 to 1989"}
	if _, err := b.Learn(edge, "peer", "first", 21); err != nil {
		t.Fatal(err)
	}
	edge.Object = "1981 through 1989"
	latest, err := b.Learn(edge, "peer", "second", 22)
	if err != nil {
		t.Fatal(err)
	}
	got, f, matched := LookupKnowledge(b, q)
	if !matched || got != "1981 through 1989." || f == nil || *f != latest {
		t.Fatalf("ignored current peer evidence: %q %+v", got, f)
	}
	if !b.Forget(f.ID) {
		t.Fatal("couldn't forget the lesson")
	}
	if _, f, matched := LookupKnowledge(b, q); !matched || f != nil {
		t.Fatal("answered after forgetting")
	}
	edge.Verb = "in"
	if KnowledgeQuestion(edge) != "" {
		t.Fatal("mistook a location for an attribute")
	}
}
