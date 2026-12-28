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
	if rp.Edition != "fari2" && rp.Edition != "fari4" && rp.Edition != "fari5" {
		return ReadAdvPrompt{}, fmt.Errorf("fari_read_adv prompt: unsupported edition %q", rp.Edition)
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

func evalShortCircuit(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	sc := prompt.ShortCircuit
	if sc == nil || len(sc.GuardOrder) == 0 {
		return DerivedReadAdvTruth{}, errors.New("short_circuit: missing spec")
	}
	if sc.SliceLen < 0 {
		return DerivedReadAdvTruth{}, fmt.Errorf("short_circuit: negative slice_len %d", sc.SliceLen)
	}
	// Validate every guard token up front (fail-closed allowlist) so even
	// tokens after a short-circuit cannot be malformed.
	for _, step := range sc.GuardOrder {
		switch step {
		case "len_gt_0", "idx_lt_len", "read_idx":
		default:
			return DerivedReadAdvTruth{}, fmt.Errorf("short_circuit: unknown guard token %q", step)
		}
	}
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

func evalDivergence(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	dv := prompt.Divergence
	if dv == nil {
		return DerivedReadAdvTruth{}, errors.New("state_divergence: missing spec")
	}
	if strings.TrimSpace(dv.InitState) == "" {
		return DerivedReadAdvTruth{}, errors.New("state_divergence: empty init_state")
	}
	if len(dv.Events) == 0 {
		return DerivedReadAdvTruth{}, errors.New("state_divergence: empty events")
	}
	if dv.MaxDepth < 1 || dv.MaxDepth > maxDivergenceDepth {
		return DerivedReadAdvTruth{}, fmt.Errorf("state_divergence: max_depth %d outside [1,%d]", dv.MaxDepth, maxDivergenceDepth)
	}
	if dv.FariStateMap != nil {
		if len(dv.FariStateMap) == 0 {
			return DerivedReadAdvTruth{}, errors.New("state_divergence: fari_state_map must be non-empty when present")
		}
		seenCanon := make(map[string]string, len(dv.FariStateMap))
		for k, v := range dv.FariStateMap {
			if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
				return DerivedReadAdvTruth{}, errors.New("state_divergence: fari_state_map contains empty key or value")
			}
			if prev, dup := seenCanon[v]; dup {
				return DerivedReadAdvTruth{}, fmt.Errorf("state_divergence: fari_state_map is not injective (%q and %q both map to %q)", prev, k, v)
			}
			seenCanon[v] = k
		}
	}

	goMap, err := buildTransitionMap("state_divergence.go_rules", dv.GoRules, nil)
	if err != nil {
		return DerivedReadAdvTruth{}, err
	}
	fariMap, err := buildTransitionMap("state_divergence.fari_rules", dv.FariRules, dv.FariStateMap)
	if err != nil {
		return DerivedReadAdvTruth{}, err
	}

	fariInit := dv.FariInitState
	if fariInit == "" {
		fariInit = dv.InitState
	}
	if dv.FariStateMap != nil {
		canonInit, ok := dv.FariStateMap[fariInit]
		if !ok {
			return DerivedReadAdvTruth{}, fmt.Errorf("state_divergence: fari_init_state %q missing from fari_state_map", fariInit)
		}
		fariInit = canonInit
	}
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

func evalOptionalFields(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	of := prompt.OptionalField
	if of == nil || len(of.Consumers) == 0 {
		return DerivedReadAdvTruth{}, errors.New("optional_fields: missing spec")
	}
	seen := make(map[string]bool, len(of.Consumers))
	incompatible := make([]string, 0)
	for _, c := range of.Consumers {
		if strings.TrimSpace(c.ID) == "" {
			return DerivedReadAdvTruth{}, errors.New("optional_fields: empty consumer id")
		}
		if seen[c.ID] {
			return DerivedReadAdvTruth{}, fmt.Errorf("optional_fields: duplicate consumer %q", c.ID)
		}
		seen[c.ID] = true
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

func evalReducerBounds(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	rb := prompt.ReducerBounds
	if rb == nil {
		return DerivedReadAdvTruth{}, errors.New("reducer_bounds: missing spec")
	}
	if rb.SeqCap < 0 || rb.LoopBound < 0 || rb.MaxElement < 0 || rb.MaxAcc < 0 {
		return DerivedReadAdvTruth{}, errors.New("reducer_bounds: bounds must be non-negative")
	}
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

func evalPartialTrace(prompt ReadAdvPrompt) (DerivedReadAdvTruth, error) {
	pt := prompt.PartialTrace
	if pt == nil {
		return DerivedReadAdvTruth{}, errors.New("partial_trace: missing spec")
	}
	if strings.TrimSpace(pt.InitState) == "" {
		return DerivedReadAdvTruth{}, errors.New("partial_trace: empty init_state")
	}
	if strings.TrimSpace(pt.MissingField) == "" {
		return DerivedReadAdvTruth{}, errors.New("partial_trace: empty missing_field")
	}
	if len(pt.Transitions) == 0 {
		return DerivedReadAdvTruth{}, errors.New("partial_trace: empty transitions")
	}
	if pt.SuppliedValue != "" && pt.SuppliedValue != "true" && pt.SuppliedValue != "false" {
		return DerivedReadAdvTruth{}, fmt.Errorf("partial_trace: invalid supplied_value %q (must be empty, \"true\", or \"false\")", pt.SuppliedValue)
	}

	transMap, err := buildTransitionMap("partial_trace.transitions", pt.Transitions, nil)
	if err != nil {
		return DerivedReadAdvTruth{}, err
	}

	// Replay the observed prefix from InitState to determine the current state.
	cur := pt.InitState
	for _, ev := range pt.ObservedPrefix {
		nxt, ok := transMap[[2]string{cur, ev}]
		if !ok {
			return DerivedReadAdvTruth{}, fmt.Errorf("partial_trace: no transition from %q on observed event %q", cur, ev)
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
			return DerivedReadAdvTruth{}, fmt.Errorf("partial_trace: missing transition from %q for %q", cur, ev)
		}
		derivedByVal[b] = out
		if !slices.Contains(distinct, out) {
			distinct = append(distinct, out)
		}
	}
	slices.Sort(distinct)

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
