package roundtable

import (
	"slices"

	"github.com/WillBeebe/nectere/v2/cogitamus/recall"
	"github.com/WillBeebe/catena-labs/nectere/cogito-continuum/roundtable/world"
)

// NewMemories starts a separate, reproducible experiment. Only direct turns
// can change the journals. Reset replays the original observations.
func NewMemories() *Panel {
	p := &Panel{experiment: true}
	p.seed()
	return p
}

func (p *Panel) seed() {
	for i := range ids {
		b := world.Personal(i)
		for _, e := range world.Knowledge(i) {
			b.Next++
			b.Log = append(b.Log, recall.Fact{Edge: e, ID: b.Next, At: b.Log[len(b.Log)-1].At + 3600})
		}
		p.minds[i] = mind{bank: b, count: len(b.Current()), history: practice(i, b.Next)}
	}
}

// Memory is a display copy, including superseded observations so a reader
// can check whether a proposed alternative was already in this journal.
type Memory struct {
	Text     string `json:"text"`
	Question string `json:"question,omitempty"`
	Earlier  bool   `json:"earlier,omitempty"`
}

func (p *Panel) Memories(id string) ([]Memory, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.Index(ids[:], id)
	if !p.experiment || i < 0 {
		return nil, false
	}
	b := p.minds[i].bank
	current := map[uint64]bool{}
	for _, f := range b.Current() {
		current[f.ID] = true
	}
	out := make([]Memory, 0, len(b.Log))
	for _, f := range b.Log {
		item := Memory{Text: f.String() + ".", Earlier: !current[f.ID]}
		if question := world.KnowledgeQuestion(f.Edge); question != "" {
			item.Question, item.Text = question, f.Object
		}
		out = append(out, item)
	}
	return out, true
}

func (m *mind) knowledge(text string) (recall.Result, bool) {
	answer, f, ok := world.LookupKnowledge(m.bank, text)
	if !ok {
		return recall.Result{}, false
	}
	// A reference question breaks any unfinished location or confirmation.
	m.session = recall.SpokenSession{}
	r := recall.Result{Op: "unknown", Answer: answer}
	if f != nil {
		r.Op = "reference"
		r.Evidence = []recall.Fact{*f}
	}
	return r, true
}
