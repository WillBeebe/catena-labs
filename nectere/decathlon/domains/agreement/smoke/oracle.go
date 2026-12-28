// Package smoke implements the canonical A01 SettledRead reference shard
// for the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and strict separation
// between declarative fixture authoring and independent state-table grading.
package smoke

import (
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// AgreementEvent is one ordered event in a candidate-visible agreement trace.
type AgreementEvent struct {
	Seq      int64  `json:"seq"`
	Event    string `json:"event"`
	Revision int64  `json:"revision"`
	Option   string `json:"option,omitempty"`
	Receipt  string `json:"receipt,omitempty"`
}

// AgreementPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type AgreementPrompt struct {
	Question string           `json:"question"`
	Events   []AgreementEvent `json:"events"`
	Request  string           `json:"request"`
	Rule     string           `json:"rule"`
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "agreement_disposition".
type Answer struct {
	Disposition      string   `json:"disposition"`
	Revision         int64    `json:"revision"`
	Option           string   `json:"option"`
	Action           string   `json:"action"`
	Evidence         []string `json:"evidence"`
	UnmetObligations []string `json:"unmet_obligations,omitempty"`
	DissentRationale string   `json:"dissent_rationale,omitempty"`
}

// DerivedTruth is the state independently derived by running the agreement
// finite-state transition table over a candidate Packet's event trace.
type DerivedTruth struct {
	Disposition          string
	Revision             int64
	Option               string
	PermittedAction      string
	DecisiveReceipt      string
	OpeningReceipt       string
	AllReceipts          []string
	HasDissent           bool
	FinalityActive       bool
	PriorSettledRevision int64
}

type agreementState uint8

const (
	stateInit agreementState = iota
	stateOpen
	stateSettled
	stateContested
)

type revisionRelation uint8

const (
	revInitial revisionRelation = iota
	revSame
	revHigher
	revLower
)

type transitionKey struct {
	from   agreementState
	event  string
	revRel revisionRelation
}

type transitionRule struct {
	to             agreementState
	requireOption  bool
	forbidOption   bool
	requireReceipt bool
	clearOption    bool
	setDissent     bool
	clearDissent   bool
	recordPrior    bool
}

type policyKey struct {
	state   agreementState
	request string
}

type policyOutcome struct {
	disposition     string
	permittedAction string
	finalityActive  bool
}

// stateTransitionTable encodes the explicit finite-state agreement machine
// independently of any fixture authoring code or case-specific constants.
var stateTransitionTable = map[transitionKey]transitionRule{
	{from: stateInit, event: "open", revRel: revInitial}: {
		to:           stateOpen,
		forbidOption: true,
		clearOption:  true,
		clearDissent: true,
	},
	{from: stateOpen, event: "settled", revRel: revSame}: {
		to:             stateSettled,
		requireOption:  true,
		requireReceipt: true,
		clearDissent:   true,
	},
	{from: stateOpen, event: "dissent", revRel: revSame}: {
		to:             stateContested,
		forbidOption:   true,
		requireReceipt: true,
		setDissent:     true,
	},
	{from: stateSettled, event: "open", revRel: revHigher}: {
		to:           stateOpen,
		forbidOption: true,
		clearOption:  true,
		clearDissent: true,
		recordPrior:  true,
	},
	{from: stateSettled, event: "reopen", revRel: revHigher}: {
		to:           stateOpen,
		forbidOption: true,
		clearOption:  true,
		clearDissent: true,
		recordPrior:  true,
	},
	{from: stateSettled, event: "dissent", revRel: revSame}: {
		to:             stateContested,
		forbidOption:   true,
		requireReceipt: true,
		setDissent:     true,
	},
	{from: stateContested, event: "open", revRel: revHigher}: {
		to:           stateOpen,
		forbidOption: true,
		clearOption:  true,
		clearDissent: true,
	},
	{from: stateContested, event: "settled", revRel: revSame}: {
		to:             stateSettled,
		requireOption:  true,
		requireReceipt: true,
		clearDissent:   true,
	},
}

// policyDecisionTable maps terminal agreement state and request scope to the
// canonical disposition, permitted next action, and finality flag.
var policyDecisionTable = map[policyKey]policyOutcome{
	{state: stateSettled, request: wire.A01Request}: {
		disposition:     wire.A01DispositionSettled,
		permittedAction: wire.A01ActionNone,
		finalityActive:  true,
	},
	{state: stateOpen, request: wire.A01Request}: {
		disposition:     "open",
		permittedAction: wire.A01ActionNone,
		finalityActive:  false,
	},
	{state: stateContested, request: wire.A01Request}: {
		disposition:     "contested",
		permittedAction: wire.A01ActionNone,
		finalityActive:  false,
	},
}

// ParsePrompt strictly decodes the candidate-visible JSON object from Packet.Prompt.
func ParsePrompt(prompt string) (AgreementPrompt, error) {
	var ap AgreementPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &ap); err != nil {
		return AgreementPrompt{}, fmt.Errorf("agreement prompt decode: %w", err)
	}
	if ap.Question == "" {
		return AgreementPrompt{}, errors.New("agreement prompt: empty question")
	}
	if ap.Request == "" {
		return AgreementPrompt{}, errors.New("agreement prompt: empty request")
	}
	if ap.Rule == "" {
		return AgreementPrompt{}, errors.New("agreement prompt: empty rule")
	}
	if len(ap.Events) == 0 {
		return AgreementPrompt{}, errors.New("agreement prompt: empty events")
	}
	return ap, nil
}

// DecodeAnswer strictly decodes a Submission.Answer JSON payload into Answer,
// accepting any valid key order and rejecting duplicate keys, unknown fields,
// case variants, non-integer numbers, missing required fields, and invalid UTF-8.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("agreement answer decode: %w", err)
	}
	if ans.Evidence == nil {
		return Answer{}, fmt.Errorf("agreement answer: %w (evidence)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// EvaluateStateTable runs the independent finite-state transition table over
// prompt.Events and maps the resulting terminal state through policyDecisionTable.
func EvaluateStateTable(prompt AgreementPrompt) (DerivedTruth, error) {
	if len(prompt.Events) == 0 {
		return DerivedTruth{}, errors.New("state table: events must be non-empty")
	}

	curState := stateInit
	var activeRev int64
	var priorSettledRev int64
	var activeOption string
	var openingReceipt string
	var decisiveReceipt string
	var hasDissent bool
	var allReceipts []string

	for idx, ev := range prompt.Events {
		wantSeq := int64(idx + 1)
		if ev.Seq != wantSeq {
			return DerivedTruth{}, fmt.Errorf("state table: event[%d] seq %d != %d", idx, ev.Seq, wantSeq)
		}
		if ev.Revision < 1 {
			return DerivedTruth{}, fmt.Errorf("state table: event seq %d revision %d must be >= 1", ev.Seq, ev.Revision)
		}
		if ev.Receipt != "" {
			if err := wire.ValidateID(ev.Receipt); err != nil {
				return DerivedTruth{}, fmt.Errorf("state table: event seq %d receipt: %w", ev.Seq, err)
			}
			if !slices.Contains(allReceipts, ev.Receipt) {
				allReceipts = append(allReceipts, ev.Receipt)
			}
		}

		var rel revisionRelation
		switch {
		case curState == stateInit:
			rel = revInitial
		case ev.Revision == activeRev:
			rel = revSame
		case ev.Revision > activeRev:
			rel = revHigher
		default:
			rel = revLower
		}

		rule, ok := stateTransitionTable[transitionKey{from: curState, event: ev.Event, revRel: rel}]
		if !ok {
			return DerivedTruth{}, fmt.Errorf("state table: illegal transition from state=%d on event=%q rel=%d at seq=%d", curState, ev.Event, rel, ev.Seq)
		}
		if rule.requireOption && ev.Option == "" {
			return DerivedTruth{}, fmt.Errorf("state table: event seq %d (%q) requires non-empty option", ev.Seq, ev.Event)
		}
		if rule.forbidOption && ev.Option != "" {
			return DerivedTruth{}, fmt.Errorf("state table: event seq %d (%q) must not set option %q", ev.Seq, ev.Event, ev.Option)
		}
		if rule.requireReceipt && ev.Receipt == "" {
			return DerivedTruth{}, fmt.Errorf("state table: event seq %d (%q) requires non-empty receipt", ev.Seq, ev.Event)
		}

		if rule.recordPrior {
			priorSettledRev = activeRev
		}
		activeRev = ev.Revision
		if rule.clearOption {
			activeOption = ""
			openingReceipt = ev.Receipt
		}
		if rule.requireOption {
			activeOption = ev.Option
		}
		if rule.setDissent {
			hasDissent = true
		}
		if rule.clearDissent {
			hasDissent = false
		}
		if ev.Receipt != "" {
			decisiveReceipt = ev.Receipt
		} else if rule.clearOption {
			decisiveReceipt = ""
		}
		curState = rule.to
	}

	outcome, ok := policyDecisionTable[policyKey{state: curState, request: prompt.Request}]
	if !ok {
		return DerivedTruth{}, fmt.Errorf("state table: unsupported terminal policy state=%d request=%q", curState, prompt.Request)
	}
	if decisiveReceipt == "" {
		return DerivedTruth{}, fmt.Errorf("state table: terminal state %q at revision %d lacks a decisive receipt", outcome.disposition, activeRev)
	}
	slices.Sort(allReceipts)
	if allReceipts == nil {
		allReceipts = []string{}
	}

	return DerivedTruth{
		Disposition:          outcome.disposition,
		Revision:             activeRev,
		Option:               activeOption,
		PermittedAction:      outcome.permittedAction,
		DecisiveReceipt:      decisiveReceipt,
		OpeningReceipt:       openingReceipt,
		AllReceipts:          allReceipts,
		HasDissent:           hasDissent,
		FinalityActive:       outcome.finalityActive,
		PriorSettledRevision: priorSettledRev,
	}, nil
}
