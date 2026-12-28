package roundtable

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/memoria/routing"
	"github.com/WillBeebe/nectere/v2/cogitamus/recall"
	"github.com/WillBeebe/nectere/v2/cogitamus/reconsider"
)

// Exchange is a second, advisory answer. Neither this answer nor any peer's
// report is a grade, a verified lesson, or input to another listener's vote.
type Exchange struct {
	Action   string `json:"action"`
	Answer   string `json:"answer"`
	Why      string `json:"why"`
	Peer     string `json:"peer,omitempty"`
	Hits     int64  `json:"hits,omitempty"`
	Trials   int64  `json:"trials,omitempty"`
	Wins     int    `json:"wins,omitempty"`
	Losses   int    `json:"losses,omitempty"`
	Followup string `json:"followup,omitempty"`
	ReplyBy  string `json:"replyBy,omitempty"`
	Reply    string `json:"reply,omitempty"`
}

const (
	field     = "locations"
	reference = "reference"
)

// Each column is a separate, previously resolved practice case. A plus
// means the named observer got it right. These are invented histories,
// fixed before the live questions. Never grade the panel by its own vote.
var practiceRows = [...]struct{ locations, reference string }{
	{"+++++++-----", "++++++++++++"}, // Atlas
	{"--++++----++", "++++++--++--"},
	{"-+-+-+--+-+-", "++++++++++--"},
	{"----++++--++", "++--++--++--"},
	{"+++++++++++-", "++++----++--"}, // Sage
	{"+-----++--++", "+++++--+++++"},
	{"-+-+---++-+-", "----++--++++"},
	{"++++++++++++", "+++-++--++++"}, // Lyra
	{"--++++++++++", "++--++++++--"},
	{"++++--+++++-", "+++++++++++-"},
	{"+++--+++--++", "++--++---+++"},
	{"-++--+--++--", "+++++++---++"},
}

type experience struct {
	trust       routing.Ledger
	pairs       map[string]map[string]routing.Counts
	seedThrough uint64
}

func practice(reader int, through uint64) *experience {
	h := &experience{pairs: make(map[string]map[string]routing.Counts), seedThrough: through}
	for _, topic := range []string{field, reference} {
		h.pairs[topic] = make(map[string]routing.Counts)
		// Stagger attendance. Each reader saw eleven complete cases per
		// topic, with a different missing day and different pairwise wins.
		prior := 0
		for k := range len(practiceRows[0].locations) {
			if k == (reader+7)%len(ids) {
				continue
			}
			grades := make(map[string]bool, len(ids))
			for i, id := range ids {
				row := practiceRows[i].locations
				if topic == reference {
					row = practiceRows[i].reference
				}
				grades[id] = row[k] == '+'
			}
			h.observe(topic, prior, ids[reader], grades)
			prior++
		}
	}
	return h
}

func (h *experience) observe(topic string, prior int, reader string, grades map[string]bool) {
	if err := h.trust.Observe(topic, prior, grades); err != nil {
		panic(err)
	} // static fixture
	for peer, hit := range grades {
		if hit == grades[reader] {
			continue
		}
		c := h.pairs[topic][peer]
		if hit {
			c.Hits++
		} else {
			c.Misses++
		}
		h.pairs[topic][peer] = c
	}
}

// Only the common scene and general knowledge have shared referents.
// Identical names in separate homes do not make them the same object.
func shared(subject string) bool {
	switch recall.CanonicalName(subject) {
	case "truck", "passport", "travel bag":
		return true
	}
	return false
}

type claim struct {
	id, topic, subject string
	fact               recall.Edge
	shortlist          []string
	history            *experience
	lookup             func(string) (recall.Position, bool)
}

func (m *mind) report(id string, r recall.Result, knowledge bool) claim {
	c := claim{id: id, history: m.history}
	switch {
	case knowledge:
		c.topic = reference
	case r.Op == "where" || r.Op == "unknown":
		c.subject = recall.CanonicalName(m.session.Focus)
		if shared(c.subject) {
			c.topic = field
			locations := m.bank.Locations()
			c.lookup = func(name string) (recall.Position, bool) {
				pos, ok := locations.Lookup(name)
				return pos, ok && pos.From == "" && pos.ID <= m.history.seedThrough
			}
		}
	default:
		return c
	}
	if len(r.Evidence) == 0 || c.topic == "" {
		return c
	}
	f := r.Evidence[0]
	// A single user telling multiple listeners something is one source.
	// Its copies can be recalled locally but have no practice grades.
	if f.From != "" || f.ID > m.history.seedThrough {
		c.topic = ""
		return c
	}
	c.fact = f.Edge
	// Form the reader's own candidates before hearing anyone else.
	if c.topic == field {
		for i := len(m.bank.Log) - 1; i >= 0; i-- {
			old := m.bank.Log[i]
			if old.From == "" && recall.CanonicalName(old.Subject) == c.subject && old.Traceable() {
				c.shortlist = append(c.shortlist, option(old.Edge))
			}
		}
	}
	return c
}

func option(e recall.Edge) string { return e.Verb + " " + recall.CanonicalName(e.Object) }
func display(id string) string    { return strings.ToUpper(id[:1]) + id[1:] }

// Choose only among current, first-hand reports. Equal scores on different
// answers cannot be settled by the lexical order of the speakers' names.
func (c claim) choose(offers map[string]recall.Edge) (routing.Choice, bool) {
	sources := make([]string, 0, len(offers))
	for id := range offers {
		sources = append(sources, id)
	}
	best, err := c.history.trust.Choose(c.topic, sources, 0, "", 0)
	if err != nil || best.Source == "" || best.Pooled {
		return routing.Choice{}, false
	}
	for _, id := range sources {
		if option(offers[id]) == option(offers[best.Source]) {
			continue
		}
		other, _ := c.history.trust.Choose(c.topic, []string{id}, 0, "", 0)
		if other.Rate() == best.Rate() {
			return routing.Choice{}, false
		}
	}
	return best, true
}

// discuss runs only after the entire independent pass. All reads, including
// one possible follow-up per reader, refer to that same frozen generation.
func discuss(claims []claim, out []Reaction) {
	if len(claims) < 2 {
		return
	}
	for i, c := range claims {
		if c.topic == "" {
			if out[i].Op == "where" && !shared(c.subject) {
				out[i].Exchange = &Exchange{Action: "personal", Answer: out[i].Answer, Why: "Different households. Each listener keeps their own answer."}
			}
			continue
		}
		x := &Exchange{Action: "unknown", Answer: out[i].Answer, Why: "Nobody selected offered a matching first-hand observation."}
		out[i].Exchange = x
		have := c.fact.Subject != ""
		offers := map[string]recall.Edge{}
		for _, p := range claims {
			if p.id == c.id || p.topic != c.topic || p.subject != c.subject || p.fact.Subject == "" {
				continue
			}
			if have && option(c.fact) == option(p.fact) {
				continue
			}
			offers[p.id] = p.fact
		}
		if have {
			x.Action, x.Why = "keep", "No competing report. Kept the independent answer."
		}
		if len(offers) == 0 {
			if have {
				c.extend(x, c.fact, c.id, claims)
			}
			continue
		}
		best, ok := c.choose(offers)
		if !ok {
			x.Why = "No clear trust advantage. Left the original answer unchanged."
			continue
		}
		peer := best.Source
		x.Peer, x.Hits, x.Trials = peer, best.Hits, best.Total
		proposal := offers[peer]
		if !have {
			if best.Rate() <= 0.5 {
				x.Why = "The best available source was right at most half the time in practice."
				continue
			}
			report := proposal.String() + "."
			if c.topic == reference {
				report = proposal.Object + "."
			}
			x.Action, x.Answer = "lead", display(peer)+" suggests this. "+report
			x.Why = "A peer supplied a lead I couldn't recall. It remains unverified."
			c.extend(x, proposal, peer, claims)
			continue
		}
		pair := c.history.pairs[c.topic][peer]
		x.Wins, x.Losses = pair.Hits, pair.Misses
		x.Action = "pushback"
		x.Why = fmt.Sprintf("%s suggested the %s. I don't remember seeing it there.", display(peer), proposal.Object)
		if len(c.shortlist) == 0 || c.shortlist[0] != option(c.fact) || !slices.Contains(c.shortlist, option(proposal)) {
			continue
		}
		if routing.Promote(c.id, peer, c.shortlist, option(proposal), pair) != option(proposal) {
			x.Why = fmt.Sprintf("%s suggested the %s. Their past wins over me aren't enough to switch.", display(peer), proposal.Object)
			continue
		}
		// For a change of location, ask for a second first-hand sighting.
		// A repeat of the first advisor's testimony doesn't qualify.
		consult, err := reconsider.Consult(len(claims) > 2, option(proposal) == option(c.fact))
		x.Why = "I need another witness before switching to " + display(peer) + "’s suggestion."
		if err != nil || !consult {
			continue
		}
		x.Followup = "Has anyone else seen the " + c.subject + " " + proposal.Verb + " the " + proposal.Object + "?"
		witnesses := map[string]recall.Edge{}
		for id, e := range offers {
			if id != peer && option(e) == option(proposal) {
				witnesses[id] = e
			}
		}
		witness, ok := c.choose(witnesses)
		if !ok || witness.Rate() <= 0.5 {
			continue
		}
		x.ReplyBy, x.Reply = witness.Source, witnesses[witness.Source].String()+"."
		x.Action, x.Answer = "revise", "I'd check the "+proposal.Object+", as "+display(peer)+" suggests."
		x.Why = "That matches an earlier observation. The peer won at least three disagreements and twice as many as I did."
	}
}

// A peer's clue can prompt a new question. Only the named current edge
// comes back. Do not walk into private rooms or turn proximity into a path.
func (c claim) extend(x *Exchange, first recall.Edge, origin string, claims []claim) {
	if c.topic != field || !first.Traceable() || !shared(first.Object) {
		return
	}
	if _, already := c.lookup(first.Object); already && origin == c.id {
		return
	}
	offers := map[string]recall.Edge{}
	for _, p := range claims {
		if p.id == origin || p.topic != field || p.subject != c.subject {
			continue
		}
		if next, ok := p.lookup(first.Object); ok && next.Traceable() &&
			recall.CanonicalName(next.Object) != recall.CanonicalName(first.Subject) {
			offers[p.id] = next.Edge
		}
	}
	x.Followup = "Where is the " + first.Object + "?"
	best, ok := c.choose(offers)
	if !ok || best.Rate() <= 0.5 {
		return
	}
	next := offers[best.Source]
	x.ReplyBy, x.Reply = best.Source, next.String()+"."
	x.Action = "connect"
	x.Why = display(origin) + " supplied the first link. " + display(best.Source) + " supplied the second."
	x.Answer = first.String() + ". " + x.Reply
}
