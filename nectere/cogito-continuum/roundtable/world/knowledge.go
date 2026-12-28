package world

import (
	"slices"
	"strings"
	"unicode"

	"github.com/WillBeebe/nectere/v2/cogitamus/recall"
)

// A prompt locates an attribute. The value here is used only to seed a bank.
type knowledgeCard struct {
	edge    recall.Edge
	prompts []string
}

func card(subject, detail, value string, prompts ...string) knowledgeCard {
	return knowledgeCard{recall.Edge{Subject: subject, Verb: "attribute", Detail: detail, Object: value}, prompts}
}

func presidency(full, last, dates string) knowledgeCard {
	return card(full, "presidency", dates,
		"When was "+full+" president?",
		"When was "+last+" the president?", "What years was "+last+" president?",
		"What year was "+last+" president?", "In what years was "+last+" president?",
		"When did "+last+" serve as president?", "What years did "+last+" serve as president?",
		"When was "+last+" in office?", "When was "+last+"'s presidency?",
		"When was President "+last+" in office?", "When did President "+last+" serve?",
		"When "+last+" was president", "What years "+last+" was president")
}

func capital(country, city string) knowledgeCard {
	return card(country, "capital", city,
		"What is the capital of "+country+"?", "What is "+country+"'s capital?",
		"Name the capital of "+country, "Which city is the capital of "+country+"?")
}

func atomicNumber(element, number string) knowledgeCard {
	return card(element, "atomic number", number,
		"What is the atomic number of "+element+"?", "What is "+element+"'s atomic number?",
		"What is the atomic number for "+element+"?", "How many protons does "+element+" have?")
}

func author(title, name string) knowledgeCard {
	return card(title, "author", name, "Who wrote "+title+"?", "Who is the author of "+title+"?", "Who authored "+title+"?")
}

// Sources for terms and events
// https://millercenter.org/president/reagan and https://millercenter.org/president/obama
// https://www.archives.gov/milestone-documents/declaration-of-independence
// https://www.archives.gov/milestone-documents/constitution
// https://history.state.gov/milestones/1989-1992/fall-of-communism
var terms = []knowledgeCard{
	presidency("Ronald Reagan", "Reagan", "January 20, 1981 to January 20, 1989"),
	presidency("Barack Obama", "Obama", "January 20, 2009 to January 20, 2017"),
}

var events = []knowledgeCard{
	card("Declaration of Independence", "adoption date", "July 4, 1776",
		"When was the Declaration of Independence adopted?", "When did Congress adopt the Declaration of Independence?"),
	card("US Constitution", "signing date", "September 17, 1787",
		"When was the US Constitution signed?", "When was the Constitution signed?"),
	card("Berlin Wall", "fall date", "November 9, 1989",
		"When did the Berlin Wall fall?", "What year did the Berlin Wall fall?", "When did the Berlin Wall come down?"),
}

// https://science.nasa.gov/planetary-science/focus-areas/ and https://www.nasa.gov/mission/apollo-11/
var planets = []knowledgeCard{
	card("solar system", "largest planet", "Jupiter",
		"What is the largest planet?", "Which planet is the largest?", "Which is the largest planet?", "What planet is the largest?"),
	card("solar system", "hottest planet", "Venus",
		"What is the hottest planet?", "Which planet is the hottest?", "Which is the hottest planet?", "What planet is the hottest?"),
	card("solar system", "planet closest to the sun", "Mercury",
		"Which planet is closest to the sun?", "What planet is closest to the sun?", "What is the closest planet to the sun?"),
	card("solar system", "planet farthest from the sun", "Neptune",
		"Which planet is farthest from the sun?", "What planet is farthest from the sun?", "What is the farthest planet from the sun?"),
}

var lunar = []knowledgeCard{
	card("Apollo 11", "first moonwalker", "Neil Armstrong",
		"Who was the first person to walk on the moon?", "Who walked on the moon first?", "Who first walked on the moon?"),
	card("Apollo 11", "lunar landing date", "July 20, 1969",
		"When did Apollo 11 land on the moon?", "When was the first moon landing?", "When did we land on the moon?"),
	card("Apollo 11", "lunar module", "Eagle",
		"What was the Apollo 11 lunar module called?", "What was the name of the Apollo 11 lunar module?"),
}

// https://2021-2025.state.gov/independent-states-in-the-world/
var capitals = []knowledgeCard{
	capital("France", "Paris"), capital("Japan", "Tokyo"), capital("Canada", "Ottawa"),
	capital("Australia", "Canberra"), capital("Italy", "Rome"), capital("Spain", "Madrid"),
}

// https://physics.nist.gov/PhysRefData/XrayMassCoef/tab1.html
var elements = []knowledgeCard{
	atomicNumber("Oxygen", "8"), atomicNumber("Carbon", "6"), atomicNumber("Iron", "26"),
	atomicNumber("Gold", "79"), atomicNumber("Hydrogen", "1"), atomicNumber("Silver", "47"),
}

// https://www.gutenberg.org/browse/scores/top
var books = []knowledgeCard{
	author("Frankenstein", "Mary Shelley"), author("Moby Dick", "Herman Melville"),
	author("Jane Eyre", "Charlotte Brontë"), author("Pride and Prejudice", "Jane Austen"),
	author("The Great Gatsby", "F. Scott Fitzgerald"), author("Dracula", "Bram Stoker"),
	author("A Tale of Two Cities", "Charles Dickens"), author("Treasure Island", "Robert Louis Stevenson"),
	author("War and Peace", "Leo Tolstoy"), author("The Picture of Dorian Gray", "Oscar Wilde"),
	author("The Time Machine", "H. G. Wells"), author("Little Women", "Louisa May Alcott"),
}

// Knowledge gives each listener one common reference, overlapping groups of
// witnesses and one book that only this listener knows. Vary the groups by
// topic so a listener's peers can supply different missing facts.
func Knowledge(index int) []recall.Edge {
	if index < 0 || index >= len(books) {
		return nil
	}
	return []recall.Edge{
		terms[index/8].edge, planets[0].edge, planets[1+index%3].edge,
		lunar[index/4].edge, events[(index/2)%3].edge,
		capitals[index%6].edge, capitals[(index+1)%6].edge,
		elements[index%6].edge, elements[(index+2)%6].edge, books[index].edge,
	}
}

// Voice aliases apply to whole prompts. Unrecognized clauses, negations
// and commands must still go through the regular conversation handler.
var knowledgeAliases = strings.NewReplacer(
	"what's", "what is", "whats ", "what is ", "who's", "who is", "whos ", "who is ",
	"u s ", "us ", "united states of america", "us", "united states", "us",
	"ronald reagan", "reagan", "ronald regan", "reagan", "regan", "reagan", "barack obama", "obama",
	"apollo eleven", "apollo 11", "'s ", "s ",
	"capital city", "capital", "biggest", "largest", "nearest", "closest", "furthest", "farthest",
	"first man", "first person", "first human", "first person",
)

func knowledgeKey(question string) string {
	s := recall.CanonicalName(question)
	words := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' })
	words = slices.DeleteFunc(words, func(w string) bool { return w == "the" || w == "um" || w == "uh" })
	s = knowledgeAliases.Replace(strings.Join(slices.Compact(words), " "))
	for _, pre := range []string{"okay ", "so ", "you know ", "please ", "can you tell me ", "could you tell me ", "tell me ", "do you know "} {
		s = strings.TrimPrefix(s, pre)
	}
	s = strings.TrimSuffix(s, " please")
	if strings.Contains(s, "planet") {
		s = strings.TrimSuffix(s, " in our solar system")
		s = strings.TrimSuffix(s, " in solar system")
	}
	s = strings.ReplaceAll(s, " us president", " president")
	s = strings.ReplaceAll(s, " president of u s", " president")
	return strings.ReplaceAll(s, " president of us", " president")
}

type knowledgeSlot struct{ subject, detail string }

func slotFor(e recall.Edge) knowledgeSlot {
	return knowledgeSlot{recall.CanonicalName(e.Subject), recall.CanonicalName(e.Detail)}
}

var knowledgeDeck = slices.Concat(terms, planets, lunar, events, capitals, elements, books)
var knowledgeIndex, knowledgeExamples = func() (map[string]knowledgeSlot, map[knowledgeSlot]string) {
	index := make(map[string]knowledgeSlot)
	examples := make(map[knowledgeSlot]string)
	for _, c := range knowledgeDeck {
		slot := slotFor(c.edge)
		examples[slot] = c.prompts[0]
		for _, prompt := range c.prompts {
			index[knowledgeKey(prompt)] = slot
		}
	}
	return index, examples
}()

// KnowledgeQuestions returns one example per distinct attribute in deal order.
func KnowledgeQuestions() []string {
	questions := make([]string, len(knowledgeDeck))
	for i, c := range knowledgeDeck {
		questions[i] = c.prompts[0]
	}
	return questions
}

// KnowledgeQuestion returns the corresponding example for a seeded or
// subsequently learned fact, or an empty string for a different subject.
func KnowledgeQuestion(e recall.Edge) string {
	if e.Verb != "attribute" {
		return ""
	}
	return knowledgeExamples[slotFor(e)]
}

// LookupKnowledge distinguishes an unfamiliar question from a familiar
// question with no local evidence. Only the current bank supplies the answer.
func LookupKnowledge(b recall.Bank, question string) (answer string, evidence *recall.Fact, matched bool) {
	slot, ok := knowledgeIndex[knowledgeKey(question)]
	if !ok {
		return "", nil, false
	}
	for _, f := range b.Current() {
		if f.Verb == "attribute" && slotFor(f.Edge) == slot {
			return f.Object + ".", &f, true
		}
	}
	return "I don't know that yet.", nil, true
}
