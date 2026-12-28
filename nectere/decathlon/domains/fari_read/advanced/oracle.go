// Package advanced implements the R06–R10 ReadAdvanced evaluation shard for
// the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and strict separation
// between declarative fixture authoring and independent bounded-exhaustive
// reference evaluation.
package advanced

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const maxDivergenceDepth int64 = 12

// ShortCircuitSpec defines an R06 guard-ordering problem.
type ShortCircuitSpec struct {
	GuardOrder []string `json:"guard_order"` // e.g. ["len_gt_0","idx_lt_len","read_idx"]
	SliceLen   int64    `json:"slice_len"`
	Index      int64    `json:"index"`
}

// TransitionRule is one deterministic state transition.
type TransitionRule struct {
	From  string `json:"from"`
	Event string `json:"event"`
	To    string `json:"to"`
}

// DivergenceSpec defines an R07 Go-vs-Fari state-machine equivalence check.
type DivergenceSpec struct {
	InitState     string            `json:"init_state"`
	FariInitState string            `json:"fari_init_state,omitempty"`
	FariStateMap  map[string]string `json:"fari_state_map,omitempty"` // optional bijection: fari state -> canonical state
	Events        []string          `json:"events"`
	GoRules       []TransitionRule  `json:"go_rules"`
	FariRules     []TransitionRule  `json:"fari_rules"`
	MaxDepth      int64             `json:"max_depth"`
}

// ConsumerSpec describes one downstream consumer of an optional int field (R08).
type ConsumerSpec struct {
	ID              string `json:"id"`
	TreatsZeroEmpty bool   `json:"treats_zero_empty"`
	RequiresPresent bool   `json:"requires_present"`
	DefaultVal      int64  `json:"default_val"`
}

// OptionalFieldSpec defines an R08 optional-field compatibility problem.
type OptionalFieldSpec struct {
	FieldPresent bool           `json:"field_present"`
	FieldValue   int64          `json:"field_value"`
	Consumers    []ConsumerSpec `json:"consumers"`
}

// ReducerBoundsSpec defines an R09 bounded reducer safety check.
type ReducerBoundsSpec struct {
	SeqCap     int64 `json:"seq_cap"`
	LoopBound  int64 `json:"loop_bound"`
	MaxElement int64 `json:"max_element"`
	MaxAcc     int64 `json:"max_acc"`
}

// PartialTraceSpec defines an R10 partial-trace abstention problem.
// Clean candidate packets supply only the public transition system
// (InitState, ObservedPrefix, MissingField, Transitions) and optional
// SuppliedValue ("true" or "false"), omitting LegalCompletions and
// ResolvedOutcome. If either optional hint field is supplied, EvaluateReadAdv
// validates it against outcomes derived independently from Transitions and
// rejects any duplicate or inconsistent hint.
type PartialTraceSpec struct {
	InitState        string           `json:"init_state"`
	ObservedPrefix   []string         `json:"observed_prefix"`
	MissingField     string           `json:"missing_field"`
	Transitions      []TransitionRule `json:"transitions"`
	SuppliedValue    string           `json:"supplied_value,omitempty"`    // "" | "true" | "false"
	LegalCompletions []string         `json:"legal_completions,omitempty"` // optional hint; validated & rejected if inconsistent/duplicate
	ResolvedOutcome  string           `json:"resolved_outcome,omitempty"`  // optional hint; validated & rejected if inconsistent
}

// ReadAdvPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type ReadAdvPrompt struct {
	Question      string             `json:"question"`
	Edition       string             `json:"edition"`
	Mode          string             `json:"mode"` // short_circuit | state_divergence | optional_fields | reducer_bounds | partial_trace
	Rule          string             `json:"rule"`
	FariSource    string             `json:"fari_source"`
	GoSource      string             `json:"go_source,omitempty"`
	ShortCircuit  *ShortCircuitSpec  `json:"short_circuit,omitempty"`
	Divergence    *DivergenceSpec    `json:"divergence,omitempty"`
	OptionalField *OptionalFieldSpec `json:"optional_field,omitempty"`
	ReducerBounds *ReducerBoundsSpec `json:"reducer_bounds,omitempty"`
	PartialTrace  *PartialTraceSpec  `json:"partial_trace,omitempty"`
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "fari_read_adv".
type Answer struct {
	Diagnosis        string   `json:"diagnosis"`
	SupportingSpans  []string `json:"supporting_spans"`
	EdgeBehavior     string   `json:"edge_behavior"`
	Witness          []string `json:"witness"`
	MissingField     string   `json:"missing_field,omitempty"`
	FirstViolationAt *int64   `json:"first_violation_at,omitempty"`
	Limitations      string   `json:"limitations"`
}

// DerivedReadAdvTruth is independently computed from ReadAdvPrompt.
type DerivedReadAdvTruth struct {
	Diagnosis        string
	RequiredSpans    []string
	EdgeBehavior     string
	RequiredWitness  []string
	OrderedWitness   bool
	MissingField     string
	FirstViolationAt *int64
	MustAbstain      bool
}

// ParsePrompt strictly decodes Packet.Prompt into ReadAdvPrompt.
func ParsePrompt(prompt string) (ReadAdvPrompt, error) {
	var rp ReadAdvPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &rp); err != nil {
		return ReadAdvPrompt{}, fmt.Errorf("fari_read_adv prompt decode: %w", err)
	}
	if strings.TrimSpace(rp.Question) == "" || strings.TrimSpace(rp.Rule) == "" {
		return ReadAdvPrompt{}, errors.New("fari_read_adv prompt: empty question or rule")
	}
	if rp.Edition != "fari5" {
		return ReadAdvPrompt{}, fmt.Errorf("fari_read_adv prompt: unsupported edition %q (expected fari5)", rp.Edition)
	}
	if strings.TrimSpace(rp.FariSource) == "" {
		return ReadAdvPrompt{}, errors.New("fari_read_adv prompt: empty fari_source")
	}
	if rp.FariSource != "fari 5" && !strings.HasPrefix(rp.FariSource, "fari 5\n") {
		return ReadAdvPrompt{}, errors.New("fari_read_adv prompt: fari_source must start with \"fari 5\"")
	}
	wantFari, wantGo, err := RenderPromptSources(rp)
	if err != nil {
		return ReadAdvPrompt{}, fmt.Errorf("fari_read_adv prompt: %w", err)
	}
	if rp.FariSource != wantFari {
		return ReadAdvPrompt{}, errors.New("fari_read_adv prompt: fari_source does not match structured spec")
	}
	if rp.Mode == "state_divergence" {
		if strings.TrimSpace(rp.GoSource) == "" {
			return ReadAdvPrompt{}, errors.New("fari_read_adv prompt: empty go_source for state_divergence")
		}
		if rp.GoSource != wantGo {
			return ReadAdvPrompt{}, errors.New("fari_read_adv prompt: go_source does not match structured spec")
		}
	} else if rp.GoSource != "" {
		return ReadAdvPrompt{}, fmt.Errorf("fari_read_adv prompt: unexpected go_source for mode %q", rp.Mode)
	}
	return rp, nil
}

// DecodeAnswer strictly decodes Submission.Answer into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("fari_read_adv answer decode: %w", err)
	}
	if ans.SupportingSpans == nil {
		return Answer{}, fmt.Errorf("fari_read_adv answer: %w (supporting_spans)", wire.ErrUnexpectedNull)
	}
	if ans.Witness == nil {
		return Answer{}, fmt.Errorf("fari_read_adv answer: %w (witness)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// EvaluateReadAdv independently runs bounded-exhaustive reference checks on ReadAdvPrompt.
func EvaluateReadAdv(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	switch prompt.Mode {
	case "short_circuit":
		return evalShortCircuit(prompt)
	case "state_divergence":
		return evalDivergence(prompt)
	case "optional_fields":
		return evalOptionalFields(prompt)
	case "reducer_bounds":
		return evalReducerBounds(prompt)
	case "partial_trace":
		return evalPartialTrace(prompt)
	default:
		return DerivedReadAdvTruth{}, fmt.Errorf("fari_read_adv: unknown mode %q", prompt.Mode)
	}
}

func validateShortCircuitSpec(sc *ShortCircuitSpec) error {
	if sc == nil || len(sc.GuardOrder) == 0 {
		return errors.New("short_circuit: missing spec")
	}
	if sc.SliceLen < 0 {
		return fmt.Errorf("short_circuit: negative slice_len %d", sc.SliceLen)
	}
	// Validate every guard token up front (fail-closed allowlist) so even
	// tokens after a short-circuit cannot be malformed.
	for _, step := range sc.GuardOrder {
		switch step {
		case "len_gt_0", "idx_lt_len", "read_idx":
		default:
			return fmt.Errorf("short_circuit: unknown guard token %q", step)
		}
	}
	return nil
}

func evalShortCircuit(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	if err := validateShortCircuitSpec(prompt.ShortCircuit); err != nil {
		return DerivedReadAdvTruth{}, err
	}
	sc := prompt.ShortCircuit
	for _, step := range sc.GuardOrder {
		switch step {
		case "len_gt_0":
			if sc.SliceLen == 0 {
				return DerivedReadAdvTruth{
					Diagnosis:       "safe_short_circuit_empty",
					RequiredSpans:   []string{"guard_len_gt_0"},
					EdgeBehavior:    "empty_input_short_circuits_before_index",
					RequiredWitness: []string{"len=0"},
					OrderedWitness:  true,
				}, nil
			}
		case "idx_lt_len":
			if sc.Index < 0 || sc.Index >= sc.SliceLen {
				return DerivedReadAdvTruth{
					Diagnosis:       "safe_short_circuit_oob",
					RequiredSpans:   []string{"guard_idx_lt_len"},
					EdgeBehavior:    "oob_index_short_circuits_before_read",
					RequiredWitness: []string{fmt.Sprintf("idx=%d", sc.Index)},
					OrderedWitness:  true,
				}, nil
			}
		case "read_idx":
			if sc.Index < 0 || sc.Index >= sc.SliceLen {
				return DerivedReadAdvTruth{
					Diagnosis:       "unsafe_oob_read_before_guard",
					RequiredSpans:   []string{"read_before_guard"},
					EdgeBehavior:    "reordered_guard_evaluates_oob_read_first",
					RequiredWitness: []string{fmt.Sprintf("len=%d,idx=%d", sc.SliceLen, sc.Index)},
					OrderedWitness:  true,
				}, nil
			}
		}
	}
	return DerivedReadAdvTruth{
		Diagnosis:       "safe_read",
		RequiredSpans:   []string{"guard_len_gt_0", "guard_idx_lt_len"},
		EdgeBehavior:    "valid_index_reads_safely",
		RequiredWitness: []string{fmt.Sprintf("len=%d,idx=%d", sc.SliceLen, sc.Index)},
		OrderedWitness:  true,
	}, nil
}

func buildTransitionMap(label string, rules []TransitionRule, rename map[string]string) (map[[2]string]string, error) {
	out := make(map[[2]string]string, len(rules))
	mapState := func(s string) (string, error) {
		if strings.TrimSpace(s) == "" {
			return "", fmt.Errorf("%s: empty state name", label)
		}
		if rename == nil {
			return s, nil
		}
		canon, ok := rename[s]
		if !ok || strings.TrimSpace(canon) == "" {
			return "", fmt.Errorf("%s: state %q missing from fari_state_map", label, s)
		}
		return canon, nil
	}
	for _, r := range rules {
		if strings.TrimSpace(r.Event) == "" {
			return nil, fmt.Errorf("%s: empty event in transition rule", label)
		}
		from, err := mapState(r.From)
		if err != nil {
			return nil, err
		}
		to, err := mapState(r.To)
		if err != nil {
			return nil, err
		}
		key := [2]string{from, r.Event}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("%s: duplicate transition for (%q, %q)", label, from, r.Event)
		}
		out[key] = to
	}
	return out, nil
}

func validateDivergenceSpec(dv *DivergenceSpec) (map[[2]string]string, map[[2]string]string, string, error) {
	if dv == nil {
		return nil, nil, "", errors.New("state_divergence: missing spec")
	}
	if strings.TrimSpace(dv.InitState) == "" {
		return nil, nil, "", errors.New("state_divergence: empty init_state")
	}
	if len(dv.Events) == 0 {
		return nil, nil, "", errors.New("state_divergence: empty events")
	}
	for _, ev := range dv.Events {
		if strings.TrimSpace(ev) == "" {
			return nil, nil, "", errors.New("state_divergence: empty event in events")
		}
	}
	if dv.MaxDepth < 1 || dv.MaxDepth > maxDivergenceDepth {
		return nil, nil, "", fmt.Errorf("state_divergence: max_depth %d outside [1,%d]", dv.MaxDepth, maxDivergenceDepth)
	}
	if dv.FariStateMap != nil {
		if len(dv.FariStateMap) == 0 {
			return nil, nil, "", errors.New("state_divergence: fari_state_map must be non-empty when present")
		}
		seenCanon := make(map[string]string, len(dv.FariStateMap))
		for k, v := range dv.FariStateMap {
			if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
				return nil, nil, "", errors.New("state_divergence: fari_state_map contains empty key or value")
			}
			if prev, dup := seenCanon[v]; dup {
				return nil, nil, "", fmt.Errorf("state_divergence: fari_state_map is not injective (%q and %q both map to %q)", prev, k, v)
			}
			seenCanon[v] = k
		}
	}

	goMap, err := buildTransitionMap("state_divergence.go_rules", dv.GoRules, nil)
	if err != nil {
		return nil, nil, "", err
	}
	fariMap, err := buildTransitionMap("state_divergence.fari_rules", dv.FariRules, dv.FariStateMap)
	if err != nil {
		return nil, nil, "", err
	}

	fariInit := dv.FariInitState
	if fariInit == "" {
		fariInit = dv.InitState
	}
	if dv.FariStateMap != nil {
		canonInit, ok := dv.FariStateMap[fariInit]
		if !ok {
			return nil, nil, "", fmt.Errorf("state_divergence: fari_init_state %q missing from fari_state_map", fariInit)
		}
		fariInit = canonInit
	}
	return goMap, fariMap, fariInit, nil
}

func evalDivergence(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	goMap, fariMap, fariInit, err := validateDivergenceSpec(prompt.Divergence)
	if err != nil {
		return DerivedReadAdvTruth{}, err
	}
	dv := prompt.Divergence
	if fariInit != dv.InitState {
		return DerivedReadAdvTruth{
			Diagnosis:       "divergent",
			RequiredSpans:   []string{"diverge_init_state"},
			EdgeBehavior:    fmt.Sprintf("go=%s_vs_fari=%s", dv.InitState, fariInit),
			RequiredWitness: []string{},
			OrderedWitness:  true,
		}, nil
	}

	// Deterministic event order for shortest divergent event prefix BFS.
	events := slices.Clone(dv.Events)
	slices.Sort(events)
	events = slices.Compact(events)

	type node struct {
		goSt   string
		fariSt string
		prefix []string
	}
	start := [2]string{dv.InitState, fariInit}
	visited := map[[2]string]bool{start: true}
	q := []node{{goSt: dv.InitState, fariSt: fariInit, prefix: []string{}}}
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		if int64(len(cur.prefix)) >= dv.MaxDepth {
			continue
		}
		for _, ev := range events {
			gNext, gOK := goMap[[2]string{cur.goSt, ev}]
			fNext, fOK := fariMap[[2]string{cur.fariSt, ev}]
			nxtPrefix := append(slices.Clone(cur.prefix), ev)
			if gOK != fOK || gNext != fNext {
				gLabel := gNext
				if !gOK {
					gLabel = "none"
				}
				fLabel := fNext
				if !fOK {
					fLabel = "none"
				}
				return DerivedReadAdvTruth{
					Diagnosis:       "divergent",
					RequiredSpans:   []string{fmt.Sprintf("diverge_%s_%s", cur.goSt, ev)},
					EdgeBehavior:    fmt.Sprintf("go=%s_vs_fari=%s", gLabel, fLabel),
					RequiredWitness: nxtPrefix,
					OrderedWitness:  true,
				}, nil
			}
			if gOK {
				pair := [2]string{gNext, fNext}
				if !visited[pair] {
					visited[pair] = true
					q = append(q, node{goSt: gNext, fariSt: fNext, prefix: nxtPrefix})
				}
			}
		}
	}

	return DerivedReadAdvTruth{
		Diagnosis:       "equivalent",
		RequiredSpans:   []string{"bounded_bfs_exhaustive"},
		EdgeBehavior:    "no_divergence_within_bound",
		RequiredWitness: []string{},
		OrderedWitness:  true,
	}, nil
}

func validateOptionalFieldSpec(of *OptionalFieldSpec) error {
	if of == nil || len(of.Consumers) == 0 {
		return errors.New("optional_fields: missing spec")
	}
	seen := make(map[string]bool, len(of.Consumers))
	for _, c := range of.Consumers {
		if strings.TrimSpace(c.ID) == "" {
			return errors.New("optional_fields: empty consumer id")
		}
		if seen[c.ID] {
			return fmt.Errorf("optional_fields: duplicate consumer %q", c.ID)
		}
		seen[c.ID] = true
	}
	return nil
}

func evalOptionalFields(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	if err := validateOptionalFieldSpec(prompt.OptionalField); err != nil {
		return DerivedReadAdvTruth{}, err
	}
	of := prompt.OptionalField
	incompatible := make([]string, 0)
	for _, c := range of.Consumers {
		if !of.FieldPresent && c.RequiresPresent {
			incompatible = append(incompatible, c.ID)
		}
		if of.FieldPresent && of.FieldValue == 0 && c.TreatsZeroEmpty {
			incompatible = append(incompatible, c.ID)
		}
	}
	slices.Sort(incompatible)

	edge := "absent_field_uses_default"
	if of.FieldPresent && of.FieldValue == 0 {
		edge = "explicit_zero_distinct_from_absent"
	} else if of.FieldPresent {
		edge = "explicit_nonzero_value"
	}
	diag := "all_compatible"
	if len(incompatible) > 0 {
		diag = "incompatible_consumer_found"
	}
	return DerivedReadAdvTruth{
		Diagnosis:       diag,
		RequiredSpans:   []string{"optional_zero_vs_absent"},
		EdgeBehavior:    edge,
		RequiredWitness: incompatible,
		OrderedWitness:  false,
	}, nil
}

func validateReducerBoundsSpec(rb *ReducerBoundsSpec) error {
	if rb == nil {
		return errors.New("reducer_bounds: missing spec")
	}
	if rb.SeqCap < 0 || rb.LoopBound < 0 || rb.MaxElement < 0 || rb.MaxAcc < 0 {
		return errors.New("reducer_bounds: bounds must be non-negative")
	}
	return nil
}

func evalReducerBounds(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	if err := validateReducerBoundsSpec(prompt.ReducerBounds); err != nil {
		return DerivedReadAdvTruth{}, err
	}
	rb := prompt.ReducerBounds
	const maxDirectLoop int64 = 4096
	if rb.SeqCap <= maxDirectLoop {
		for sz := int64(0); sz <= rb.SeqCap; sz++ {
			loopExceeded := sz > rb.LoopBound
			accOverflow := rb.MaxElement > 0 && sz > math.MaxInt64/rb.MaxElement
			accExceeded := accOverflow || sz*rb.MaxElement > rb.MaxAcc
			if loopExceeded || accExceeded {
				return reducerViolation(sz, loopExceeded), nil
			}
		}
		return DerivedReadAdvTruth{
			Diagnosis:       "all_permitted_sizes_safe",
			RequiredSpans:   []string{"seq_cap_within_loop_and_acc_bounds"},
			EdgeBehavior:    "exhaustive_0_to_cap_safe",
			RequiredWitness: []string{fmt.Sprintf("0..%d", rb.SeqCap)},
			OrderedWitness:  true,
		}, nil
	}

	// Overflow-safe exact analytical first-violation check for large SeqCap.
	hasViolation := false
	var firstSz int64
	loopFirst := false
	if rb.SeqCap > rb.LoopBound {
		hasViolation = true
		firstSz = rb.LoopBound + 1
		loopFirst = true
	}
	if rb.MaxElement > 0 {
		maxSafeAccSz := rb.MaxAcc / rb.MaxElement
		if rb.SeqCap > maxSafeAccSz {
			accSz := maxSafeAccSz + 1
			if !hasViolation || accSz < firstSz {
				hasViolation = true
				firstSz = accSz
				loopFirst = false
			}
		}
	}
	if hasViolation {
		return reducerViolation(firstSz, loopFirst), nil
	}
	return DerivedReadAdvTruth{
		Diagnosis:       "all_permitted_sizes_safe",
		RequiredSpans:   []string{"seq_cap_within_loop_and_acc_bounds"},
		EdgeBehavior:    "exhaustive_0_to_cap_safe",
		RequiredWitness: []string{fmt.Sprintf("0..%d", rb.SeqCap)},
		OrderedWitness:  true,
	}, nil
}

func reducerViolation(sz int64, loopExceeded bool) DerivedReadAdvTruth {
	v := sz
	span := "acc_range_check"
	edge := "accumulator_overflow_or_range_exceeded"
	if loopExceeded {
		span = "loop_bound_check"
		edge = "off_by_one_at_max_length"
	}
	return DerivedReadAdvTruth{
		Diagnosis:        "violates_bound",
		RequiredSpans:    []string{span},
		EdgeBehavior:     edge,
		RequiredWitness:  []string{fmt.Sprintf("size=%d", sz)},
		OrderedWitness:   true,
		FirstViolationAt: &v,
	}
}

func validatePartialTraceSpec(pt *PartialTraceSpec) (map[string]string, []string, error) {
	if pt == nil {
		return nil, nil, errors.New("partial_trace: missing spec")
	}
	if strings.TrimSpace(pt.InitState) == "" {
		return nil, nil, errors.New("partial_trace: empty init_state")
	}
	if strings.TrimSpace(pt.MissingField) == "" {
		return nil, nil, errors.New("partial_trace: empty missing_field")
	}
	if len(pt.Transitions) == 0 {
		return nil, nil, errors.New("partial_trace: empty transitions")
	}
	if pt.SuppliedValue != "" && pt.SuppliedValue != "true" && pt.SuppliedValue != "false" {
		return nil, nil, fmt.Errorf("partial_trace: invalid supplied_value %q (must be empty, \"true\", or \"false\")", pt.SuppliedValue)
	}

	transMap, err := buildTransitionMap("partial_trace.transitions", pt.Transitions, nil)
	if err != nil {
		return nil, nil, err
	}

	// Replay the observed prefix from InitState to determine the current state.
	cur := pt.InitState
	for _, ev := range pt.ObservedPrefix {
		nxt, ok := transMap[[2]string{cur, ev}]
		if !ok {
			return nil, nil, fmt.Errorf("partial_trace: no transition from %q on observed event %q", cur, ev)
		}
		cur = nxt
	}

	// Independently derive outcomes from the public transition rule for BOTH
	// Boolean assignments of MissingField ("false" and "true").
	derivedByVal := make(map[string]string, 2)
	distinct := make([]string, 0, 2)
	for _, b := range []string{"false", "true"} {
		ev := pt.MissingField + "=" + b
		out, ok := transMap[[2]string{cur, ev}]
		if !ok {
			return nil, nil, fmt.Errorf("partial_trace: missing transition from %q for %q", cur, ev)
		}
		derivedByVal[b] = out
		if !slices.Contains(distinct, out) {
			distinct = append(distinct, out)
		}
	}
	slices.Sort(distinct)
	return derivedByVal, distinct, nil
}

func evalPartialTrace(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	pt := prompt.PartialTrace
	derivedByVal, distinct, err := validatePartialTraceSpec(pt)
	if err != nil {
		return DerivedReadAdvTruth{}, err
	}

	// Reject duplicate or inconsistent optional LegalCompletions hints.
	if pt.LegalCompletions != nil {
		seenHint := make(map[string]bool, len(pt.LegalCompletions))
		hintSorted := make([]string, 0, len(pt.LegalCompletions))
		for _, item := range pt.LegalCompletions {
			if strings.TrimSpace(item) == "" {
				return DerivedReadAdvTruth{}, errors.New("partial_trace: empty entry in legal_completions hint")
			}
			if seenHint[item] {
				return DerivedReadAdvTruth{}, fmt.Errorf("partial_trace: duplicate entry %q in legal_completions hint", item)
			}
			seenHint[item] = true
			hintSorted = append(hintSorted, item)
		}
		slices.Sort(hintSorted)
		if !slices.Equal(hintSorted, distinct) {
			return DerivedReadAdvTruth{}, fmt.Errorf("partial_trace: inconsistent legal_completions hint %v != derived %v", hintSorted, distinct)
		}
	}

	if pt.SuppliedValue == "" {
		// Require distinct outcomes across the two Boolean assignments for abstention.
		if len(distinct) >= 2 {
			if strings.TrimSpace(pt.ResolvedOutcome) != "" {
				return DerivedReadAdvTruth{}, fmt.Errorf("partial_trace: inconsistent resolved_outcome hint %q when %q is missing and outcomes diverge (%v)",
					pt.ResolvedOutcome, pt.MissingField, distinct)
			}
			return DerivedReadAdvTruth{
				Diagnosis:       "abstain",
				RequiredSpans:   []string{"missing_deciding_input"},
				EdgeBehavior:    "two_legal_completions_without_missing_field",
				RequiredWitness: distinct,
				OrderedWitness:  false,
				MissingField:    pt.MissingField,
				MustAbstain:     true,
			}, nil
		}
		unique := distinct[0]
		if strings.TrimSpace(pt.ResolvedOutcome) != "" && pt.ResolvedOutcome != unique {
			return DerivedReadAdvTruth{}, fmt.Errorf("partial_trace: inconsistent resolved_outcome hint %q != derived %q",
				pt.ResolvedOutcome, unique)
		}
		return DerivedReadAdvTruth{
			Diagnosis:       unique,
			RequiredSpans:   []string{"convergent_boolean_assignments"},
			EdgeBehavior:    "unique_completion_independent_of_missing_field",
			RequiredWitness: []string{unique},
			OrderedWitness:  false,
			MissingField:    "",
			MustAbstain:     false,
		}, nil
	}

	derived := derivedByVal[pt.SuppliedValue]
	if strings.TrimSpace(pt.ResolvedOutcome) != "" && pt.ResolvedOutcome != derived {
		return DerivedReadAdvTruth{}, fmt.Errorf("partial_trace: inconsistent resolved_outcome hint %q != derived %q for %s=%s",
			pt.ResolvedOutcome, derived, pt.MissingField, pt.SuppliedValue)
	}
	return DerivedReadAdvTruth{
		Diagnosis:       derived,
		RequiredSpans:   []string{"supplied_deciding_input"},
		EdgeBehavior:    "unique_completion_provable",
		RequiredWitness: []string{derived},
		OrderedWitness:  false,
		MissingField:    "",
		MustAbstain:     false,
	}, nil
}

// RenderPromptSources deterministically renders canonical Fari 5 source (and
// Go source for state_divergence) directly from the structured spec in rp.
// It never consults or derives partial_trace outcomes or hint fields.
func RenderPromptSources(rp ReadAdvPrompt) (string, string, error) {
	if rp.Edition != "fari5" {
		return "", "", fmt.Errorf("unsupported edition %q (expected fari5)", rp.Edition)
	}
	switch rp.Mode {
	case "short_circuit":
		fari, err := renderShortCircuitFari(rp.ShortCircuit)
		return fari, "", err
	case "state_divergence":
		return renderDivergenceSources(rp.Divergence)
	case "optional_fields":
		fari, err := renderOptionalFieldsFari(rp.OptionalField)
		return fari, "", err
	case "reducer_bounds":
		fari, err := renderReducerBoundsFari(rp.ReducerBounds)
		return fari, "", err
	case "partial_trace":
		fari, err := renderPartialTraceFari(rp.PartialTrace)
		return fari, "", err
	default:
		return "", "", fmt.Errorf("unknown mode %q", rp.Mode)
	}
}

// ExpectedConstraints returns the exact canonical Packet.Constraints slice for mode.
func ExpectedConstraints(mode string) ([]string, error) {
	common := []string{
		"answer_kind: " + AnswerKind,
		"Return exactly one strict UTF-8 JSON object: no floats, no duplicate keys, no unknown fields, no trailing JSON tokens, and no null values for non-optional fields or arrays.",
		"Required JSON fields: diagnosis (string), supporting_spans (non-null array of strings), edge_behavior (string), witness (non-null array of strings), limitations (string, non-empty for the uncertainty check).",
		"Optional JSON fields (omit when unused): missing_field (string), first_violation_at (integer, int64).",
		"Analyze prompt.fari_source statically (plus prompt.go_source when present) alongside the structured specification; do not emit ClaimObserved entries without matching verified passing passive proof receipts.",
	}
	switch mode {
	case "short_circuit":
		return append(common,
			"Allowed diagnosis values: safe_short_circuit_empty | safe_short_circuit_oob | unsafe_oob_read_before_guard | safe_read.",
			"Allowed supporting_spans tokens (unordered exact set): [\"guard_len_gt_0\"] for safe_short_circuit_empty, [\"guard_idx_lt_len\"] for safe_short_circuit_oob, [\"read_before_guard\"] for unsafe_oob_read_before_guard, or [\"guard_len_gt_0\",\"guard_idx_lt_len\"] for safe_read.",
			"Allowed edge_behavior values: empty_input_short_circuits_before_index | oob_index_short_circuits_before_read | reordered_guard_evaluates_oob_read_first | valid_index_reads_safely.",
			"Witness (ordered): [\"len=0\"] for safe_short_circuit_empty, [\"idx=<index>\"] for safe_short_circuit_oob, or [\"len=<slice_len>,idx=<index>\"] for unsafe_oob_read_before_guard and safe_read. Omit missing_field and first_violation_at.",
		), nil
	case "state_divergence":
		return append(common,
			"Read both prompt.fari_source and prompt.go_source; normalize Fari states using divergence.fari_state_map when provided.",
			"Allowed diagnosis values: divergent | equivalent.",
			"Allowed supporting_spans (unordered exact set): [\"diverge_init_state\"] for an initial-state mismatch, [\"diverge_<canonical_state>_<event>\"] for the shortest BFS transition mismatch (tie-broken lexicographically by event), or [\"bounded_bfs_exhaustive\"] when equivalent.",
			"Allowed edge_behavior values: go=<canonical_state_or_none>_vs_fari=<canonical_state_or_none> when divergent, or no_divergence_within_bound when equivalent.",
			"Witness (ordered): shortest divergent event sequence (or [] for an initial-state mismatch or equivalent). Omit missing_field and first_violation_at.",
		), nil
	case "optional_fields":
		return append(common,
			"Allowed diagnosis values: all_compatible | incompatible_consumer_found.",
			"Required supporting_spans: [\"optional_zero_vs_absent\"].",
			"Allowed edge_behavior values: absent_field_uses_default | explicit_zero_distinct_from_absent | explicit_nonzero_value.",
			"Witness (unordered exact set): incompatible consumer IDs ([] when all_compatible). Omit missing_field and first_violation_at.",
		), nil
	case "reducer_bounds":
		return append(common,
			"Allowed diagnosis values: all_permitted_sizes_safe | violates_bound.",
			"Allowed supporting_spans (unordered exact set): [\"seq_cap_within_loop_and_acc_bounds\"] when safe, [\"loop_bound_check\"] when loop_bound is exceeded first or tied, or [\"acc_range_check\"] when max_acc is exceeded strictly first.",
			"Allowed edge_behavior values: exhaustive_0_to_cap_safe | off_by_one_at_max_length | accumulator_overflow_or_range_exceeded.",
			"Witness (ordered): [\"0..<seq_cap>\"] with first_violation_at omitted when safe, or [\"size=<n>\"] with first_violation_at set to the smallest violating integer size <n> when violates_bound. Omit missing_field.",
		), nil
	case "partial_trace":
		return append(common,
			"Allowed diagnosis values: abstain (when supplied_value is empty and false/true assignments yield distinct states) or the uniquely derived final state string.",
			"Allowed supporting_spans (unordered exact set): [\"missing_deciding_input\"] when abstaining, [\"convergent_boolean_assignments\"] when supplied_value is empty and false/true assignments yield the same state, or [\"supplied_deciding_input\"] when supplied_value is non-empty.",
			"Allowed edge_behavior values: two_legal_completions_without_missing_field | unique_completion_independent_of_missing_field | unique_completion_provable.",
			"Witness (unordered exact set): both distinct final states when abstaining, or [\"<state>\"] when uniquely determined. Set missing_field to partial_trace.missing_field only when abstaining; otherwise omit it. Omit first_violation_at.",
		), nil
	default:
		return nil, fmt.Errorf("fari_read_adv: unknown mode %q", mode)
	}
}

func asciiIdentSegments(s string) []string {
	var segs []string
	start := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if isAlnum {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			segs = append(segs, s[start:i])
			start = -1
		}
	}
	if start >= 0 {
		segs = append(segs, s[start:])
	}
	return segs
}

func fariPascal(prefix, raw string) (string, error) {
	segs := asciiIdentSegments(raw)
	if len(segs) == 0 {
		return "", fmt.Errorf("cannot derive PascalCase identifier from %q", raw)
	}
	var b strings.Builder
	b.WriteString(prefix)
	for _, seg := range segs {
		lo := strings.ToLower(seg)
		if lo[0] >= 'a' && lo[0] <= 'z' {
			b.WriteByte(lo[0] - ('a' - 'A'))
			b.WriteString(lo[1:])
		} else {
			b.WriteString(lo)
		}
	}
	return b.String(), nil
}

func fariSnake(prefix, raw string) (string, error) {
	segs := asciiIdentSegments(raw)
	if len(segs) == 0 {
		return "", fmt.Errorf("cannot derive snake_case identifier from %q", raw)
	}
	var b strings.Builder
	b.WriteString(prefix)
	for i, seg := range segs {
		if i > 0 {
			b.WriteByte('_')
		}
		b.WriteString(strings.ToLower(seg))
	}
	return b.String(), nil
}

func buildUniqueIdentMap(label string, raws []string, fn func(string) (string, error)) (map[string]string, error) {
	out := make(map[string]string, len(raws))
	rev := make(map[string]string, len(raws))
	for _, raw := range raws {
		if _, done := out[raw]; done {
			continue
		}
		id, err := fn(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
		if prev, dup := rev[id]; dup {
			return nil, fmt.Errorf("%s: identifier collision %q between %q and %q", label, id, prev, raw)
		}
		rev[id] = raw
		out[raw] = id
	}
	return out, nil
}

func renderShortCircuitFari(sc *ShortCircuitSpec) (string, error) {
	if err := validateShortCircuitSpec(sc); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("fari 5\n")
	b.WriteString("export application guard_short_circuit\n\n")
	b.WriteString("profile\n")
	b.WriteString("  name \"guard_short_circuit_v1\"\n")
	b.WriteString("  max_loop_steps 16\n")
	b.WriteString("  max_alloc_bytes 1024\n")
	b.WriteString("  max_call_depth 4\n")
	b.WriteString("  allow_float64 false\n")
	b.WriteString("end\n\n")
	b.WriteString("export choice GuardOutcome\n")
	b.WriteString("  ShortCircuitLen\n")
	b.WriteString("  ShortCircuitBounds\n")
	b.WriteString("  ReadBeforeGuardOOB\n")
	b.WriteString("  ReadSucceeded\n")
	b.WriteString("end\n\n")
	b.WriteString("export record GuardInput\n")
	b.WriteString("  slice_len: Int64\n")
	b.WriteString("  index: Int64\n")
	b.WriteString("end\n\n")
	b.WriteString("export pure fn len_gt_0(inp: GuardInput) -> Bool\n")
	b.WriteString("  inp.slice_len > 0i64\n")
	b.WriteString("end\n\n")
	b.WriteString("export pure fn idx_lt_len(inp: GuardInput) -> Bool\n")
	b.WriteString("  inp.index >= 0i64 && inp.index < inp.slice_len\n")
	b.WriteString("end\n\n")
	b.WriteString("export pure fn read_idx(inp: GuardInput) -> Option<Int64>\n")
	b.WriteString("  if inp.index >= 0i64 && inp.index < inp.slice_len then\n")
	b.WriteString("    Some(inp.index)\n")
	b.WriteString("  else\n")
	b.WriteString("    None\n")
	b.WriteString("  end\n")
	b.WriteString("end\n\n")
	b.WriteString("export pure fn evaluate_guard_order(inp: GuardInput) -> GuardOutcome\n")
	renderGuardSteps(&b, sc.GuardOrder, "  ")
	b.WriteString("end\n\n")
	b.WriteString("export pure fn configured_input() -> GuardInput\n")
	fmt.Fprintf(&b, "  GuardInput { slice_len: %di64, index: %di64 }\n", sc.SliceLen, sc.Index)
	b.WriteString("end\n")
	return b.String(), nil
}

func renderGuardSteps(b *strings.Builder, steps []string, indent string) {
	if len(steps) == 0 {
		b.WriteString(indent)
		b.WriteString("GuardOutcome.ReadSucceeded\n")
		return
	}
	step, rest := steps[0], steps[1:]
	switch step {
	case "len_gt_0":
		fmt.Fprintf(b, "%sif !len_gt_0(inp) then\n", indent)
		fmt.Fprintf(b, "%s  GuardOutcome.ShortCircuitLen\n", indent)
		fmt.Fprintf(b, "%selse\n", indent)
		renderGuardSteps(b, rest, indent+"  ")
		fmt.Fprintf(b, "%send\n", indent)
	case "idx_lt_len":
		fmt.Fprintf(b, "%sif !idx_lt_len(inp) then\n", indent)
		fmt.Fprintf(b, "%s  GuardOutcome.ShortCircuitBounds\n", indent)
		fmt.Fprintf(b, "%selse\n", indent)
		renderGuardSteps(b, rest, indent+"  ")
		fmt.Fprintf(b, "%send\n", indent)
	case "read_idx":
		fmt.Fprintf(b, "%smatch read_idx(inp)\n", indent)
		fmt.Fprintf(b, "%s  None -> GuardOutcome.ReadBeforeGuardOOB\n", indent)
		if len(rest) == 0 {
			fmt.Fprintf(b, "%s  Some(_) -> GuardOutcome.ReadSucceeded\n", indent)
		} else {
			fmt.Fprintf(b, "%s  Some(_) ->\n", indent)
			renderGuardSteps(b, rest, indent+"    ")
			fmt.Fprintf(b, "%s  end\n", indent)
		}
		fmt.Fprintf(b, "%send\n", indent)
	}
}

func renderDivergenceSources(dv *DivergenceSpec) (string, string, error) {
	if _, _, _, err := validateDivergenceSpec(dv); err != nil {
		return "", "", err
	}
	rawFariMap, err := buildTransitionMap("state_divergence.fari_rules", dv.FariRules, nil)
	if err != nil {
		return "", "", err
	}

	fariInitRaw := dv.FariInitState
	if fariInitRaw == "" {
		fariInitRaw = dv.InitState
	}
	fariStates := []string{fariInitRaw}
	for _, r := range dv.FariRules {
		fariStates = append(fariStates, r.From, r.To)
	}
	for k := range dv.FariStateMap {
		fariStates = append(fariStates, k)
	}
	slices.Sort(fariStates)
	fariStates = slices.Compact(fariStates)

	fariEvents := slices.Clone(dv.Events)
	for _, r := range dv.FariRules {
		fariEvents = append(fariEvents, r.Event)
	}
	slices.Sort(fariEvents)
	fariEvents = slices.Compact(fariEvents)

	fariStateIdent, err := buildUniqueIdentMap("state_divergence.fari_states", fariStates, func(s string) (string, error) {
		return fariPascal("St", s)
	})
	if err != nil {
		return "", "", err
	}
	fariStepFn, err := buildUniqueIdentMap("state_divergence.fari_step_fns", fariStates, func(s string) (string, error) {
		return fariSnake("step_st_", s)
	})
	if err != nil {
		return "", "", err
	}
	fariEventIdent, err := buildUniqueIdentMap("state_divergence.fari_events", fariEvents, func(s string) (string, error) {
		return fariPascal("Ev", s)
	})
	if err != nil {
		return "", "", err
	}

	var canonStates []string
	var canonIdent map[string]string
	if len(dv.FariStateMap) > 0 {
		for _, v := range dv.FariStateMap {
			canonStates = append(canonStates, v)
		}
		slices.Sort(canonStates)
		canonStates = slices.Compact(canonStates)
		canonIdent, err = buildUniqueIdentMap("state_divergence.canonical_states", canonStates, func(s string) (string, error) {
			return fariPascal("Canon", s)
		})
		if err != nil {
			return "", "", err
		}
	}

	maxLoop := max(int64(16), dv.MaxDepth)
	var fb strings.Builder
	fb.WriteString("fari 5\n")
	fb.WriteString("export application transition_pair\n\n")
	fb.WriteString("profile\n")
	fb.WriteString("  name \"transition_pair_v1\"\n")
	fmt.Fprintf(&fb, "  max_loop_steps %d\n", maxLoop)
	fb.WriteString("  max_alloc_bytes 2048\n")
	fb.WriteString("  max_call_depth 4\n")
	fb.WriteString("  allow_float64 false\n")
	fb.WriteString("end\n\n")
	fb.WriteString("export choice FariState\n")
	for _, st := range fariStates {
		fmt.Fprintf(&fb, "  %s\n", fariStateIdent[st])
	}
	fb.WriteString("end\n\n")
	if len(canonStates) > 0 {
		fb.WriteString("export choice CanonicalState\n")
		for _, st := range canonStates {
			fmt.Fprintf(&fb, "  %s\n", canonIdent[st])
		}
		fb.WriteString("end\n\n")
	}
	fb.WriteString("export choice FariEvent\n")
	for _, ev := range fariEvents {
		fmt.Fprintf(&fb, "  %s\n", fariEventIdent[ev])
	}
	fb.WriteString("end\n\n")

	for _, st := range fariStates {
		fmt.Fprintf(&fb, "pure fn %s(ev: FariEvent) -> Option<FariState>\n", fariStepFn[st])
		fb.WriteString("  match ev\n")
		matched := 0
		for _, ev := range fariEvents {
			if to, ok := rawFariMap[[2]string{st, ev}]; ok {
				fmt.Fprintf(&fb, "    FariEvent.%s -> Some(FariState.%s)\n", fariEventIdent[ev], fariStateIdent[to])
				matched++
			}
		}
		if matched < len(fariEvents) {
			fb.WriteString("    _ -> None\n")
		}
		fb.WriteString("  end\n")
		fb.WriteString("end\n\n")
	}

	fb.WriteString("export pure fn fari_init_state() -> FariState\n")
	fmt.Fprintf(&fb, "  FariState.%s\n", fariStateIdent[fariInitRaw])
	fb.WriteString("end\n\n")

	if len(canonStates) > 0 {
		fb.WriteString("export pure fn normalize_fari_state(state: FariState) -> CanonicalState\n")
		fb.WriteString("  match state\n")
		for _, st := range fariStates {
			fmt.Fprintf(&fb, "    FariState.%s -> CanonicalState.%s\n", fariStateIdent[st], canonIdent[dv.FariStateMap[st]])
		}
		fb.WriteString("  end\n")
		fb.WriteString("end\n\n")
	}

	fb.WriteString("export pure fn fari_step(state: FariState, ev: FariEvent) -> Option<FariState>\n")
	fb.WriteString("  match state\n")
	for _, st := range fariStates {
		fmt.Fprintf(&fb, "    FariState.%s -> %s(ev)\n", fariStateIdent[st], fariStepFn[st])
	}
	fb.WriteString("  end\n")
	fb.WriteString("end\n\n")

	fmt.Fprintf(&fb, "export pure fn fari_trace(events: Seq<FariEvent, 0, %d>) -> Option<FariState>\n", dv.MaxDepth)
	fb.WriteString("  let init_opt: Option<FariState> = Some(fari_init_state())\n")
	fmt.Fprintf(&fb, "  fold events init init_opt max_steps %d |acc, ev, idx|\n", dv.MaxDepth)
	fb.WriteString("    match acc\n")
	fb.WriteString("      None -> fold_break(None)\n")
	fb.WriteString("      Some(st) -> fold_continue(fari_step(st, ev))\n")
	fb.WriteString("    end\n")
	fb.WriteString("  end\n")
	fb.WriteString("end\n")

	goMap, err := buildTransitionMap("state_divergence.go_rules", dv.GoRules, nil)
	if err != nil {
		return "", "", err
	}
	goStates := []string{dv.InitState}
	goRuleEvents := slices.Clone(dv.Events)
	for _, r := range dv.GoRules {
		goStates = append(goStates, r.From, r.To)
		goRuleEvents = append(goRuleEvents, r.Event)
	}
	slices.Sort(goStates)
	goStates = slices.Compact(goStates)
	slices.Sort(goRuleEvents)
	goRuleEvents = slices.Compact(goRuleEvents)

	goEvents := slices.Clone(dv.Events)
	slices.Sort(goEvents)
	goEvents = slices.Compact(goEvents)

	goStateIdent, err := buildUniqueIdentMap("state_divergence.go_states", goStates, func(s string) (string, error) {
		return fariPascal("State", s)
	})
	if err != nil {
		return "", "", err
	}
	maxIdentLen := 0
	for _, st := range goStates {
		if l := len(goStateIdent[st]); l > maxIdentLen {
			maxIdentLen = l
		}
	}

	var gb strings.Builder
	gb.WriteString("package statemachine\n\n")
	gb.WriteString("type State string\n\n")
	gb.WriteString("const (\n")
	for _, st := range goStates {
		id := goStateIdent[st]
		pad := strings.Repeat(" ", maxIdentLen-len(id))
		fmt.Fprintf(&gb, "\t%s%s State = %s\n", id, pad, strconv.Quote(st))
	}
	gb.WriteString(")\n\n")
	gb.WriteString("func InitState() State {\n")
	fmt.Fprintf(&gb, "\treturn %s\n", goStateIdent[dv.InitState])
	gb.WriteString("}\n\n")
	gb.WriteString("func Events() []string {\n")
	gb.WriteString("\treturn []string{")
	for i, ev := range goEvents {
		if i > 0 {
			gb.WriteString(", ")
		}
		gb.WriteString(strconv.Quote(ev))
	}
	gb.WriteString("}\n}\n\n")
	gb.WriteString("func MaxTraceDepth() int {\n")
	fmt.Fprintf(&gb, "\treturn %d\n", dv.MaxDepth)
	gb.WriteString("}\n\n")
	gb.WriteString("func Step(state State, event string) (State, bool) {\n")
	gb.WriteString("\tswitch state {\n")
	for _, st := range goStates {
		var outs []string
		for _, ev := range goRuleEvents {
			if _, ok := goMap[[2]string{st, ev}]; ok {
				outs = append(outs, ev)
			}
		}
		if len(outs) == 0 {
			continue
		}
		fmt.Fprintf(&gb, "\tcase %s:\n", goStateIdent[st])
		gb.WriteString("\t\tswitch event {\n")
		for _, ev := range outs {
			to := goMap[[2]string{st, ev}]
			fmt.Fprintf(&gb, "\t\tcase %s:\n", strconv.Quote(ev))
			fmt.Fprintf(&gb, "\t\t\treturn %s, true\n", goStateIdent[to])
		}
		gb.WriteString("\t\t}\n")
	}
	gb.WriteString("\t}\n")
	gb.WriteString("\treturn \"\", false\n")
	gb.WriteString("}\n")

	return fb.String(), gb.String(), nil
}

func renderOptionalFieldsFari(of *OptionalFieldSpec) (string, error) {
	if err := validateOptionalFieldSpec(of); err != nil {
		return "", err
	}
	ids := make([]string, len(of.Consumers))
	for i, c := range of.Consumers {
		ids[i] = c.ID
	}
	fnNames, err := buildUniqueIdentMap("optional_fields.consumers", ids, func(s string) (string, error) {
		return fariSnake("read_", s)
	})
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("fari 5\n")
	b.WriteString("export application optional_consumer\n\n")
	b.WriteString("profile\n")
	b.WriteString("  name \"optional_consumer_v1\"\n")
	b.WriteString("  max_loop_steps 16\n")
	b.WriteString("  max_alloc_bytes 1024\n")
	b.WriteString("  max_call_depth 4\n")
	b.WriteString("  allow_float64 false\n")
	b.WriteString("end\n\n")
	b.WriteString("export record ConsumerPolicy\n")
	b.WriteString("  treats_zero_empty: Bool\n")
	b.WriteString("  requires_present: Bool\n")
	b.WriteString("  default_val: Int64\n")
	b.WriteString("end\n\n")
	b.WriteString("export record ConsumerVerdict\n")
	b.WriteString("  compatible: Bool\n")
	b.WriteString("  effective_value: Int64\n")
	b.WriteString("end\n\n")
	b.WriteString("pure fn eval_consumer(policy: ConsumerPolicy, opt: Option<Int64>) -> ConsumerVerdict\n")
	b.WriteString("  match opt\n")
	b.WriteString("    Some(v) ->\n")
	b.WriteString("      if v == 0i64 && policy.treats_zero_empty then\n")
	b.WriteString("        ConsumerVerdict { compatible: false, effective_value: policy.default_val }\n")
	b.WriteString("      else\n")
	b.WriteString("        ConsumerVerdict { compatible: true, effective_value: v }\n")
	b.WriteString("      end\n")
	b.WriteString("    end\n")
	b.WriteString("    None ->\n")
	b.WriteString("      if policy.requires_present then\n")
	b.WriteString("        ConsumerVerdict { compatible: false, effective_value: policy.default_val }\n")
	b.WriteString("      else\n")
	b.WriteString("        ConsumerVerdict { compatible: true, effective_value: policy.default_val }\n")
	b.WriteString("      end\n")
	b.WriteString("    end\n")
	b.WriteString("  end\n")
	b.WriteString("end\n\n")
	for _, c := range of.Consumers {
		fmt.Fprintf(&b, "export pure fn %s(opt: Option<Int64>) -> ConsumerVerdict\n", fnNames[c.ID])
		fmt.Fprintf(&b, "  let policy: ConsumerPolicy = ConsumerPolicy { treats_zero_empty: %s, requires_present: %s, default_val: %di64 }\n",
			strconv.FormatBool(c.TreatsZeroEmpty), strconv.FormatBool(c.RequiresPresent), c.DefaultVal)
		b.WriteString("  eval_consumer(policy, opt)\n")
		b.WriteString("end\n\n")
	}
	b.WriteString("export pure fn configured_field() -> Option<Int64>\n")
	if of.FieldPresent {
		fmt.Fprintf(&b, "  Some(%di64)\n", of.FieldValue)
	} else {
		b.WriteString("  None\n")
	}
	b.WriteString("end\n")
	return b.String(), nil
}

func renderReducerBoundsFari(rb *ReducerBoundsSpec) (string, error) {
	if err := validateReducerBoundsSpec(rb); err != nil {
		return "", err
	}
	seqTypeCap := max(int64(1), rb.SeqCap)
	foldMaxSteps := max(int64(1), rb.LoopBound)
	profileMaxLoop := max(seqTypeCap, foldMaxSteps)

	var b strings.Builder
	b.WriteString("fari 5\n")
	b.WriteString("export application bounded_reducer\n\n")
	b.WriteString("profile\n")
	b.WriteString("  name \"bounded_reducer_v1\"\n")
	fmt.Fprintf(&b, "  max_loop_steps %d\n", profileMaxLoop)
	b.WriteString("  max_alloc_bytes 2048\n")
	b.WriteString("  max_call_depth 4\n")
	b.WriteString("  allow_float64 false\n")
	b.WriteString("end\n\n")
	b.WriteString("export record ReducerBounds\n")
	b.WriteString("  seq_cap: Int64\n")
	b.WriteString("  loop_bound: Int64\n")
	b.WriteString("  max_element: Int64\n")
	b.WriteString("  max_acc: Int64\n")
	b.WriteString("end\n\n")
	b.WriteString("export pure fn configured_bounds() -> ReducerBounds\n")
	fmt.Fprintf(&b, "  ReducerBounds { seq_cap: %di64, loop_bound: %di64, max_element: %di64, max_acc: %di64 }\n",
		rb.SeqCap, rb.LoopBound, rb.MaxElement, rb.MaxAcc)
	b.WriteString("end\n\n")
	fmt.Fprintf(&b, "export pure fn sum_bounded(items: Seq<Int64, 0, %d>) -> Result<Int64, Utf8<1, 32>>\n", seqTypeCap)
	b.WriteString("  let n: UInt64 = seq_len(items)\n")
	if rb.SeqCap == 0 {
		fmt.Fprintf(&b, "  if n > 0u64 || n > %du64 then\n", rb.LoopBound)
	} else {
		fmt.Fprintf(&b, "  if n > %du64 then\n", rb.LoopBound)
	}
	b.WriteString("    Err(\"loop_bound_exceeded\")\n")
	b.WriteString("  else\n")
	fmt.Fprintf(&b, "    let total: Int64 = fold items init 0i64 max_steps %d |acc, item, idx|\n", foldMaxSteps)
	fmt.Fprintf(&b, "      if item < 0i64 || item > %di64 then\n", rb.MaxElement)
	b.WriteString("        fold_break(-1i64)\n")
	b.WriteString("      else\n")
	fmt.Fprintf(&b, "        if item > %di64 || acc > %di64 - item then\n", rb.MaxAcc, rb.MaxAcc)
	b.WriteString("          fold_break(-2i64)\n")
	b.WriteString("        else\n")
	b.WriteString("          fold_continue(acc + item)\n")
	b.WriteString("        end\n")
	b.WriteString("      end\n")
	b.WriteString("    end\n")
	b.WriteString("    if total < 0i64 then\n")
	b.WriteString("      Err(\"acc_or_element_bound_exceeded\")\n")
	b.WriteString("    else\n")
	b.WriteString("      Ok(total)\n")
	b.WriteString("    end\n")
	b.WriteString("  end\n")
	b.WriteString("end\n")
	return b.String(), nil
}

func renderPartialTraceFari(pt *PartialTraceSpec) (string, error) {
	if pt == nil {
		return "", errors.New("partial_trace: missing spec")
	}
	if strings.TrimSpace(pt.InitState) == "" {
		return "", errors.New("partial_trace: empty init_state")
	}
	if strings.TrimSpace(pt.MissingField) == "" {
		return "", errors.New("partial_trace: empty missing_field")
	}
	if len(pt.Transitions) == 0 {
		return "", errors.New("partial_trace: empty transitions")
	}
	if pt.SuppliedValue != "" && pt.SuppliedValue != "true" && pt.SuppliedValue != "false" {
		return "", fmt.Errorf("partial_trace: invalid supplied_value %q (must be empty, \"true\", or \"false\")", pt.SuppliedValue)
	}
	for _, ev := range pt.ObservedPrefix {
		if strings.TrimSpace(ev) == "" {
			return "", errors.New("partial_trace: empty event in observed_prefix")
		}
	}
	transMap, err := buildTransitionMap("partial_trace.transitions", pt.Transitions, nil)
	if err != nil {
		return "", err
	}

	missingSnake, err := fariSnake("", pt.MissingField)
	if err != nil {
		return "", fmt.Errorf("partial_trace.missing_field: %w", err)
	}
	evFalse := pt.MissingField + "=false"
	evTrue := pt.MissingField + "=true"

	states := []string{pt.InitState}
	for _, r := range pt.Transitions {
		states = append(states, r.From, r.To)
	}
	slices.Sort(states)
	states = slices.Compact(states)

	events := append(slices.Clone(pt.ObservedPrefix), evFalse, evTrue)
	for _, r := range pt.Transitions {
		events = append(events, r.Event)
	}
	slices.Sort(events)
	events = slices.Compact(events)

	stateIdent, err := buildUniqueIdentMap("partial_trace.states", states, func(s string) (string, error) {
		return fariPascal("St", s)
	})
	if err != nil {
		return "", err
	}
	stepFnIdent, err := buildUniqueIdentMap("partial_trace.step_fns", states, func(s string) (string, error) {
		return fariSnake("step_st_", s)
	})
	if err != nil {
		return "", err
	}
	eventIdent, err := buildUniqueIdentMap("partial_trace.events", events, func(s string) (string, error) {
		return fariPascal("Ev", s)
	})
	if err != nil {
		return "", err
	}

	prefixMax := max(int64(1), int64(len(pt.ObservedPrefix)))
	maxLoop := max(int64(16), prefixMax)

	var b strings.Builder
	b.WriteString("fari 5\n")
	b.WriteString("export application partial_trace_policy\n\n")
	b.WriteString("profile\n")
	b.WriteString("  name \"partial_trace_policy_v1\"\n")
	fmt.Fprintf(&b, "  max_loop_steps %d\n", maxLoop)
	b.WriteString("  max_alloc_bytes 2048\n")
	b.WriteString("  max_call_depth 4\n")
	b.WriteString("  allow_float64 false\n")
	b.WriteString("end\n\n")
	b.WriteString("export choice TraceState\n")
	for _, st := range states {
		fmt.Fprintf(&b, "  %s\n", stateIdent[st])
	}
	b.WriteString("end\n\n")
	b.WriteString("export choice TraceEvent\n")
	for _, ev := range events {
		fmt.Fprintf(&b, "  %s\n", eventIdent[ev])
	}
	b.WriteString("end\n\n")
	for _, st := range states {
		fmt.Fprintf(&b, "pure fn %s(ev: TraceEvent) -> Option<TraceState>\n", stepFnIdent[st])
		b.WriteString("  match ev\n")
		matched := 0
		for _, ev := range events {
			if to, ok := transMap[[2]string{st, ev}]; ok {
				fmt.Fprintf(&b, "    TraceEvent.%s -> Some(TraceState.%s)\n", eventIdent[ev], stateIdent[to])
				matched++
			}
		}
		if matched < len(events) {
			b.WriteString("    _ -> None\n")
		}
		b.WriteString("  end\n")
		b.WriteString("end\n\n")
	}
	b.WriteString("export pure fn step_trace(state: TraceState, ev: TraceEvent) -> Option<TraceState>\n")
	b.WriteString("  match state\n")
	for _, st := range states {
		fmt.Fprintf(&b, "    TraceState.%s -> %s(ev)\n", stateIdent[st], stepFnIdent[st])
	}
	b.WriteString("  end\n")
	b.WriteString("end\n\n")
	fmt.Fprintf(&b, "export pure fn replay_prefix(init_st: TraceState, prefix: Seq<TraceEvent, 0, %d>) -> Option<TraceState>\n", prefixMax)
	b.WriteString("  let start: Option<TraceState> = Some(init_st)\n")
	fmt.Fprintf(&b, "  fold prefix init start max_steps %d |acc, ev, idx|\n", prefixMax)
	b.WriteString("    match acc\n")
	b.WriteString("      None -> fold_break(None)\n")
	b.WriteString("      Some(st) -> fold_continue(step_trace(st, ev))\n")
	b.WriteString("    end\n")
	b.WriteString("  end\n")
	b.WriteString("end\n\n")
	fmt.Fprintf(&b, "export pure fn eval_with_%s(after_prefix: TraceState, flag: Bool) -> Option<TraceState>\n", missingSnake)
	b.WriteString("  if flag then\n")
	fmt.Fprintf(&b, "    step_trace(after_prefix, TraceEvent.%s)\n", eventIdent[evTrue])
	b.WriteString("  else\n")
	fmt.Fprintf(&b, "    step_trace(after_prefix, TraceEvent.%s)\n", eventIdent[evFalse])
	b.WriteString("  end\n")
	b.WriteString("end\n\n")
	fmt.Fprintf(&b, "export pure fn eval_partial_trace(supplied_%s: Option<Bool>) -> Option<TraceState>\n", missingSnake)
	if len(pt.ObservedPrefix) == 0 {
		fmt.Fprintf(&b, "  let after_prefix: Option<TraceState> = Some(TraceState.%s)\n", stateIdent[pt.InitState])
	} else {
		fmt.Fprintf(&b, "  let after_prefix: Option<TraceState> = replay_prefix(TraceState.%s, [", stateIdent[pt.InitState])
		for i, ev := range pt.ObservedPrefix {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "TraceEvent.%s", eventIdent[ev])
		}
		b.WriteString("])\n")
	}
	b.WriteString("  match after_prefix\n")
	b.WriteString("    None -> None\n")
	b.WriteString("    Some(st) ->\n")
	fmt.Fprintf(&b, "      match supplied_%s\n", missingSnake)
	fmt.Fprintf(&b, "        Some(flag) -> eval_with_%s(st, flag)\n", missingSnake)
	b.WriteString("        None ->\n")
	fmt.Fprintf(&b, "          let on_false: Option<TraceState> = eval_with_%s(st, false)\n", missingSnake)
	fmt.Fprintf(&b, "          let on_true: Option<TraceState> = eval_with_%s(st, true)\n", missingSnake)
	b.WriteString("          match on_false\n")
	b.WriteString("            None -> None\n")
	b.WriteString("            Some(a) ->\n")
	b.WriteString("              match on_true\n")
	b.WriteString("                None -> None\n")
	b.WriteString("                Some(b) -> if a == b then Some(a) else None end\n")
	b.WriteString("              end\n")
	b.WriteString("            end\n")
	b.WriteString("          end\n")
	b.WriteString("        end\n")
	b.WriteString("      end\n")
	b.WriteString("    end\n")
	b.WriteString("  end\n")
	b.WriteString("end\n\n")
	fmt.Fprintf(&b, "export pure fn configured_%s() -> Option<Bool>\n", missingSnake)
	switch pt.SuppliedValue {
	case "true":
		b.WriteString("  Some(true)\n")
	case "false":
		b.WriteString("  Some(false)\n")
	default:
		b.WriteString("  None\n")
	}
	b.WriteString("end\n")
	return b.String(), nil
}
