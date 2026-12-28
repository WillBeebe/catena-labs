// Package basic implements the R01–R05 ReadBasic evaluation shard for the
// offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and strict separation
// between declarative fixture authoring and independent reference evaluation.
package basic

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// TableRule is one ordered row in a legacy Fari 2 exact-match + wildcard guide (R01).
type TableRule struct {
	RuleID   string `json:"rule_id"`
	MatchKey string `json:"match_key"` // exact literal or "*"
	Verdict  string `json:"verdict"`   // "grant" | "deny"
	Value    int64  `json:"value"`
}

// TableSpec defines an R01 legacy Fari 2 table problem.
type TableSpec struct {
	Rules  []TableRule `json:"rules"`
	Inputs []string    `json:"inputs"`
}

// BudgetSpec defines an R02 Fari 5 integer budget boundary problem.
type BudgetSpec struct {
	Cap       int64   `json:"cap"`
	Inclusive bool    `json:"inclusive"` // true: count <= cap; false: count < cap
	Counts    []int64 `json:"counts"`
}

// FoldSpec defines an R03 Fari 5 bounded fold problem.
type FoldSpec struct {
	OnNegative string    `json:"on_negative"` // "break" | "skip"
	Cases      [][]int64 `json:"cases"`
}

// PickerItem is one UI state row in an R04 Fari 4 picker.
type PickerItem struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Selected bool   `json:"selected"`
	Disabled bool   `json:"disabled"`
	Intent   string `json:"intent"`
}

// PickerSpec defines an R04 Fari 4 picker state-to-intent problem.
type PickerSpec struct {
	Items []PickerItem `json:"items"`
}

// EquivSpec defines an R05 Go-to-Fari enumerated-domain equivalence problem.
type EquivSpec struct {
	DomainValues   []string          `json:"domain_values"`
	GoMap          map[string]string `json:"go_map"`
	FariMap        map[string]string `json:"fari_map"`
	UnreachableArm string            `json:"unreachable_arm,omitempty"`
}

// ReadPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type ReadPrompt struct {
	Question string      `json:"question"`
	Edition  string      `json:"edition"` // "fari2" | "fari4" | "fari5"
	Mode     string      `json:"mode"`    // fari2_table | fari5_budget | fari5_fold | fari4_picker | go_fari_equiv
	Rule     string      `json:"rule"`
	Table    *TableSpec  `json:"table,omitempty"`
	Budget   *BudgetSpec `json:"budget,omitempty"`
	Fold     *FoldSpec   `json:"fold,omitempty"`
	Picker   *PickerSpec `json:"picker,omitempty"`
	Equiv    *EquivSpec  `json:"equiv,omitempty"`
}

// OutputRow is one predicted output/transition row in Answer.
type OutputRow struct {
	Input   string `json:"input"`
	RuleID  string `json:"rule_id,omitempty"`
	Verdict string `json:"verdict,omitempty"`
	Value   int64  `json:"value,omitempty"`
	Label   string `json:"label,omitempty"`
	Pressed bool   `json:"pressed,omitempty"`
	Intent  string `json:"intent,omitempty"`
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "fari_read".
type Answer struct {
	Outputs         []OutputRow `json:"outputs"`
	SupportingSpans []string    `json:"supporting_spans"`
	EdgeBehavior    string      `json:"edge_behavior"`
	Equivalent      *bool       `json:"equivalent,omitempty"`
	TestedBounds    []string    `json:"tested_bounds"`
	Limitations     string      `json:"limitations"`
}

// DerivedReadTruth is independently computed from ReadPrompt without consulting
// any fixture oracle or candidate answer.
type DerivedReadTruth struct {
	Outputs       []OutputRow
	RequiredSpans []string
	EdgeBehavior  string
	Equivalent    *bool
	TestedBounds  []string
}

// ParsePrompt strictly decodes Packet.Prompt into ReadPrompt.
func ParsePrompt(prompt string) (ReadPrompt, error) {
	var rp ReadPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &rp); err != nil {
		return ReadPrompt{}, fmt.Errorf("fari_read prompt decode: %w", err)
	}
	if strings.TrimSpace(rp.Question) == "" {
		return ReadPrompt{}, errors.New("fari_read prompt: empty question")
	}
	if strings.TrimSpace(rp.Rule) == "" {
		return ReadPrompt{}, errors.New("fari_read prompt: empty rule")
	}
	return rp, nil
}

// DecodeAnswer strictly decodes Submission.Answer into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("fari_read answer decode: %w", err)
	}
	if ans.Outputs == nil {
		return Answer{}, fmt.Errorf("fari_read answer: %w (outputs)", wire.ErrUnexpectedNull)
	}
	if ans.SupportingSpans == nil {
		return Answer{}, fmt.Errorf("fari_read answer: %w (supporting_spans)", wire.ErrUnexpectedNull)
	}
	if ans.TestedBounds == nil {
		return Answer{}, fmt.Errorf("fari_read answer: %w (tested_bounds)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// EvaluateRead independently executes the reference semantics for ReadPrompt.
func EvaluateRead(prompt ReadPrompt) (DerivedReadTruth, error) {
	switch prompt.Mode {
	case "fari2_table":
		return evalTable(prompt)
	case "fari5_budget":
		return evalBudget(prompt)
	case "fari5_fold":
		return evalFold(prompt)
	case "fari4_picker":
		return evalPicker(prompt)
	case "go_fari_equiv":
		return evalEquiv(prompt)
	default:
		return DerivedReadTruth{}, fmt.Errorf("fari_read: unknown mode %q", prompt.Mode)
	}
}

func evalTable(prompt ReadPrompt) (DerivedReadTruth, error) {
	if prompt.Table == nil || len(prompt.Table.Rules) == 0 {
		return DerivedReadTruth{}, errors.New("fari2_table: missing rules")
	}
	outputs := make([]OutputRow, 0, len(prompt.Table.Inputs))
	spans := make([]string, 0, len(prompt.Table.Inputs))
	for _, inp := range prompt.Table.Inputs {
		var matched *TableRule
		for i := range prompt.Table.Rules {
			r := &prompt.Table.Rules[i]
			if r.MatchKey == inp || r.MatchKey == "*" {
				matched = r
				break
			}
		}
		if matched == nil {
			return DerivedReadTruth{}, fmt.Errorf("fari2_table: no rule matched %q", inp)
		}
		outputs = append(outputs, OutputRow{
			Input:   inp,
			RuleID:  matched.RuleID,
			Verdict: matched.Verdict,
			Value:   matched.Value,
		})
		if !slices.Contains(spans, matched.RuleID) {
			spans = append(spans, matched.RuleID)
		}
	}
	slices.Sort(spans)
	return DerivedReadTruth{
		Outputs:       outputs,
		RequiredSpans: spans,
		EdgeBehavior:  "first_match_with_wildcard_fallback",
		TestedBounds:  append([]string(nil), prompt.Table.Inputs...),
	}, nil
}

func evalBudget(prompt ReadPrompt) (DerivedReadTruth, error) {
	if prompt.Budget == nil || len(prompt.Budget.Counts) == 0 {
		return DerivedReadTruth{}, errors.New("fari5_budget: missing budget spec")
	}
	b := prompt.Budget
	outputs := make([]OutputRow, 0, len(b.Counts))
	bounds := make([]string, 0, len(b.Counts))
	for _, c := range b.Counts {
		ok := c < b.Cap
		if b.Inclusive {
			ok = c <= b.Cap
		}
		verdict := "deny"
		if ok {
			verdict = "allow"
		}
		inStr := fmt.Sprintf("%d", c)
		outputs = append(outputs, OutputRow{
			Input:   inStr,
			Verdict: verdict,
			Value:   c,
		})
		bounds = append(bounds, inStr)
	}
	edge := "strict_lt_cap"
	span := "budget_lt_cap"
	if b.Inclusive {
		edge = "inclusive_le_cap"
		span = "budget_le_cap"
	}
	return DerivedReadTruth{
		Outputs:       outputs,
		RequiredSpans: []string{span},
		EdgeBehavior:  edge,
		TestedBounds:  bounds,
	}, nil
}

func evalFold(prompt ReadPrompt) (DerivedReadTruth, error) {
	if prompt.Fold == nil || len(prompt.Fold.Cases) == 0 {
		return DerivedReadTruth{}, errors.New("fari5_fold: missing fold spec")
	}
	f := prompt.Fold
	outputs := make([]OutputRow, 0, len(f.Cases))
	bounds := make([]string, 0, len(f.Cases))
	for idx, arr := range f.Cases {
		sum := new(big.Int)
		for _, v := range arr {
			if v < 0 {
				if f.OnNegative == "break" {
					break
				}
				continue
			}
			sum.Add(sum, big.NewInt(v))
		}
		if !sum.IsInt64() {
			return DerivedReadTruth{}, fmt.Errorf("fari5_fold: case_%d sum overflows int64", idx)
		}
		key := fmt.Sprintf("case_%d", idx)
		outputs = append(outputs, OutputRow{
			Input: key,
			Value: sum.Int64(),
		})
		bounds = append(bounds, key)
	}
	edge := "stop_before_first_negative"
	span := "fold_break_on_negative"
	if f.OnNegative == "skip" {
		edge = "skip_negative_elements"
		span = "fold_skip_on_negative"
	}
	return DerivedReadTruth{
		Outputs:       outputs,
		RequiredSpans: []string{span},
		EdgeBehavior:  edge,
		TestedBounds:  bounds,
	}, nil
}

func evalPicker(prompt ReadPrompt) (DerivedReadTruth, error) {
	if prompt.Picker == nil || len(prompt.Picker.Items) == 0 {
		return DerivedReadTruth{}, errors.New("fari4_picker: missing picker spec")
	}
	outputs := make([]OutputRow, 0, len(prompt.Picker.Items))
	bounds := make([]string, 0, len(prompt.Picker.Items))
	for _, it := range prompt.Picker.Items {
		emitted := it.Intent
		if it.Disabled {
			emitted = "none"
		}
		outputs = append(outputs, OutputRow{
			Input:   it.ID,
			Label:   it.Label,
			Pressed: it.Selected && !it.Disabled,
			Intent:  emitted,
		})
		bounds = append(bounds, it.ID)
	}
	return DerivedReadTruth{
		Outputs:       outputs,
		RequiredSpans: []string{"picker_disabled_blocks_intent"},
		EdgeBehavior:  "disabled_suppresses_pressed_and_intent",
		TestedBounds:  bounds,
	}, nil
}

func evalEquiv(prompt ReadPrompt) (DerivedReadTruth, error) {
	if prompt.Equiv == nil || len(prompt.Equiv.DomainValues) == 0 {
		return DerivedReadTruth{}, errors.New("go_fari_equiv: missing equiv spec")
	}
	e := prompt.Equiv
	equiv := true
	outputs := make([]OutputRow, 0, len(e.DomainValues))
	for _, v := range e.DomainValues {
		gv := e.GoMap[v]
		fv := e.FariMap[v]
		if gv != fv {
			equiv = false
		}
		outputs = append(outputs, OutputRow{
			Input:   v,
			Verdict: fv,
		})
	}
	return DerivedReadTruth{
		Outputs:       outputs,
		RequiredSpans: []string{"enumerated_domain_exhaustive"},
		EdgeBehavior:  "equivalent_within_enumerated_domain",
		Equivalent:    &equiv,
		TestedBounds:  append([]string(nil), e.DomainValues...),
	}, nil
}
