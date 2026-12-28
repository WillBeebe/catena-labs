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
	"strconv"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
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
	Question   string      `json:"question"`
	Edition    string      `json:"edition"` // "fari2" | "fari4" | "fari5"
	Mode       string      `json:"mode"`    // fari2_table | fari5_budget | fari5_fold | fari4_picker | go_fari_equiv
	Rule       string      `json:"rule"`
	FariSource string      `json:"fari_source"`
	GoSource   string      `json:"go_source,omitempty"`
	Table      *TableSpec  `json:"table,omitempty"`
	Budget     *BudgetSpec `json:"budget,omitempty"`
	Fold       *FoldSpec   `json:"fold,omitempty"`
	Picker     *PickerSpec `json:"picker,omitempty"`
	Equiv      *EquivSpec  `json:"equiv,omitempty"`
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

// ParsePrompt strictly decodes Packet.Prompt into ReadPrompt and enforces that
// FariSource (and GoSource for go_fari_equiv) is non-empty, starts with the
// matching Fari edition header, and matches RenderPromptSources exactly.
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
	if err := validatePromptSources(rp); err != nil {
		return ReadPrompt{}, err
	}
	return rp, nil
}

func expectedEditionForMode(mode string) (string, error) {
	switch mode {
	case "fari2_table":
		return "fari2", nil
	case "fari4_picker":
		return "fari4", nil
	case "fari5_budget", "fari5_fold", "go_fari_equiv":
		return "fari5", nil
	default:
		return "", fmt.Errorf("fari_read: unknown mode %q", mode)
	}
}

func editionHeader(edition string) (string, error) {
	switch edition {
	case "fari2":
		return "fari 2", nil
	case "fari4":
		return "fari 4", nil
	case "fari5":
		return "fari 5", nil
	default:
		return "", fmt.Errorf("fari_read prompt: unsupported edition %q", edition)
	}
}

func editionGroundedDocIDs(edition string) ([]string, error) {
	switch edition {
	case "fari2":
		return []string{groundeddocs.DocFari2ID}, nil
	case "fari4":
		return []string{groundeddocs.DocFari4ID}, nil
	case "fari5":
		return []string{groundeddocs.DocFari5ID}, nil
	default:
		return nil, fmt.Errorf("fari_read: unsupported edition %q", edition)
	}
}

func validatePromptSources(rp ReadPrompt) error {
	header, err := editionHeader(rp.Edition)
	if err != nil {
		return err
	}
	wantEdition, err := expectedEditionForMode(rp.Mode)
	if err != nil {
		return err
	}
	if rp.Edition != wantEdition {
		return fmt.Errorf("fari_read prompt: edition %q does not match mode %q (want %q)", rp.Edition, rp.Mode, wantEdition)
	}
	if strings.TrimSpace(rp.FariSource) == "" {
		return errors.New("fari_read prompt: empty fari_source")
	}
	if rp.FariSource != header && !strings.HasPrefix(rp.FariSource, header+"\n") {
		return fmt.Errorf("fari_read prompt: fari_source must start with %q header line", header)
	}
	if rp.Mode == "go_fari_equiv" && strings.TrimSpace(rp.GoSource) == "" {
		return errors.New("fari_read prompt: empty go_source for go_fari_equiv")
	}
	if rp.Mode != "go_fari_equiv" && rp.GoSource != "" {
		return fmt.Errorf("fari_read prompt: unexpected go_source for mode %q", rp.Mode)
	}
	wantFari, wantGo, err := RenderPromptSources(rp)
	if err != nil {
		return fmt.Errorf("fari_read prompt: render source: %w", err)
	}
	if rp.FariSource != wantFari {
		return errors.New("fari_read prompt: fari_source drifts from rendered structured spec")
	}
	if rp.GoSource != wantGo {
		return errors.New("fari_read prompt: go_source drifts from rendered structured spec")
	}
	return nil
}

// RenderPromptSources deterministically renders the canonical Fari source (and
// Go source for go_fari_equiv) from the structured spec of prompt.
func RenderPromptSources(prompt ReadPrompt) (string, string, error) {
	wantEdition, err := expectedEditionForMode(prompt.Mode)
	if err != nil {
		return "", "", err
	}
	if prompt.Edition != wantEdition {
		return "", "", fmt.Errorf("edition %q does not match mode %q (want %q)", prompt.Edition, prompt.Mode, wantEdition)
	}
	specCount := 0
	if prompt.Table != nil {
		specCount++
	}
	if prompt.Budget != nil {
		specCount++
	}
	if prompt.Fold != nil {
		specCount++
	}
	if prompt.Picker != nil {
		specCount++
	}
	if prompt.Equiv != nil {
		specCount++
	}
	if specCount != 1 {
		return "", "", fmt.Errorf("mode %q requires exactly one structured spec (got %d)", prompt.Mode, specCount)
	}
	switch prompt.Mode {
	case "fari2_table":
		src, err := renderTableFari(prompt.Table)
		return src, "", err
	case "fari5_budget":
		src, err := renderBudgetFari(prompt.Budget)
		return src, "", err
	case "fari5_fold":
		src, err := renderFoldFari(prompt.Fold)
		return src, "", err
	case "fari4_picker":
		src, err := renderPickerFari(prompt.Picker)
		return src, "", err
	case "go_fari_equiv":
		fariSrc, err := renderEquivFari(prompt.Equiv)
		if err != nil {
			return "", "", err
		}
		goSrc, err := renderEquivGo(prompt.Equiv)
		if err != nil {
			return "", "", err
		}
		return fariSrc, goSrc, nil
	default:
		return "", "", fmt.Errorf("fari_read: unknown mode %q", prompt.Mode)
	}
}

func checkSingleLineText(label, s string) error {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return fmt.Errorf("%s contains control character", label)
		}
	}
	return nil
}

func isLowerASCIIIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLower && c != '_' {
			return false
		}
		if !isLower && !isDigit && c != '_' {
			return false
		}
	}
	return true
}

func renderTableFari(t *TableSpec) (string, error) {
	if t == nil || len(t.Rules) == 0 {
		return "", errors.New("fari2_table: missing rules")
	}
	if len(t.Inputs) == 0 {
		return "", errors.New("fari2_table: missing inputs")
	}
	quotedInputs := make([]string, len(t.Inputs))
	for i, inp := range t.Inputs {
		if err := checkSingleLineText("input", inp); err != nil {
			return "", fmt.Errorf("fari2_table: %w", err)
		}
		quotedInputs[i] = strconv.Quote(inp)
	}
	pats := make([]string, len(t.Rules))
	outs := make([]string, len(t.Rules))
	maxPat := 0
	for i, r := range t.Rules {
		if r.RuleID == "" || r.MatchKey == "" || r.Verdict == "" {
			return "", fmt.Errorf("fari2_table: rule[%d] has empty field", i)
		}
		if err := checkSingleLineText("rule_id", r.RuleID); err != nil {
			return "", fmt.Errorf("fari2_table: rule[%d] %w", i, err)
		}
		if err := checkSingleLineText("match_key", r.MatchKey); err != nil {
			return "", fmt.Errorf("fari2_table: rule[%d] %w", i, err)
		}
		if err := checkSingleLineText("verdict", r.Verdict); err != nil {
			return "", fmt.Errorf("fari2_table: rule[%d] %w", i, err)
		}
		if r.MatchKey == "*" {
			pats[i] = "_"
		} else {
			pats[i] = strconv.Quote(r.MatchKey)
		}
		if len(pats[i]) > maxPat {
			maxPat = len(pats[i])
		}
		outs[i] = strconv.Quote(fmt.Sprintf("%s:%s:%d", r.RuleID, r.Verdict, r.Value))
	}
	var b strings.Builder
	b.WriteString("fari 2\n")
	b.WriteString("# Output format: \"<rule_id>:<verdict>:<value>\"\n")
	fmt.Fprintf(&b, "# Evaluate inputs: %s\n", strings.Join(quotedInputs, ", "))
	b.WriteString("input key \"unknown\"\n")
	b.WriteString("outcome = match key\n")
	for i := range t.Rules {
		pad := strings.Repeat(" ", maxPat-len(pats[i]))
		fmt.Fprintf(&b, "    %s%s -> %s\n", pats[i], pad, outs[i])
	}
	b.WriteString("end\n")
	b.WriteString("msg = a <say> $outcome\n")
	b.WriteString("serve /lookup $msg\n")
	return b.String(), nil
}

func renderBudgetFari(bs *BudgetSpec) (string, error) {
	if bs == nil || len(bs.Counts) == 0 {
		return "", errors.New("fari5_budget: missing budget spec")
	}
	countStrs := make([]string, len(bs.Counts))
	for i, c := range bs.Counts {
		countStrs[i] = strconv.FormatInt(c, 10)
	}
	fnName := "budget_lt_cap"
	op := "<"
	if bs.Inclusive {
		fnName = "budget_le_cap"
		op = "<="
	}
	var b strings.Builder
	b.WriteString("fari 5\n")
	b.WriteString("export application budget_check\n\n")
	b.WriteString("profile name \"budget_check_v1\" max_loop_steps 16 max_alloc_bytes 1024 max_call_depth 4 allow_float64 false\n\n")
	b.WriteString("export choice BudgetDecision\n")
	b.WriteString("  Allow\n")
	b.WriteString("  Deny\n")
	b.WriteString("end\n\n")
	b.WriteString("# Verdict mapping: BudgetDecision.Allow -> \"allow\", BudgetDecision.Deny -> \"deny\"\n")
	fmt.Fprintf(&b, "# Evaluate counts: [%s]\n", strings.Join(countStrs, ", "))
	fmt.Fprintf(&b, "export pure fn %s(count: Int64) -> BudgetDecision\n", fnName)
	fmt.Fprintf(&b, "  let cap: Int64 = %di64\n", bs.Cap)
	fmt.Fprintf(&b, "  if count %s cap then\n", op)
	b.WriteString("    BudgetDecision.Allow\n")
	b.WriteString("  else\n")
	b.WriteString("    BudgetDecision.Deny\n")
	b.WriteString("  end\n")
	b.WriteString("end\n")
	return b.String(), nil
}

func renderFoldFari(fs *FoldSpec) (string, error) {
	if fs == nil || len(fs.Cases) == 0 {
		return "", errors.New("fari5_fold: missing fold spec")
	}
	var fnName, negStep string
	switch fs.OnNegative {
	case "break":
		fnName = "fold_break_on_negative"
		negStep = "fold_break(acc)"
	case "skip":
		fnName = "fold_skip_on_negative"
		negStep = "fold_continue(acc)"
	default:
		return "", fmt.Errorf("fari5_fold: unsupported on_negative %q", fs.OnNegative)
	}
	maxLen := 1
	for _, arr := range fs.Cases {
		if len(arr) > maxLen {
			maxLen = len(arr)
		}
	}
	maxSteps := max(16, maxLen)
	var b strings.Builder
	b.WriteString("fari 5\n")
	b.WriteString("export application prefix_fold\n\n")
	fmt.Fprintf(&b, "profile name \"prefix_fold_v1\" max_loop_steps %d max_alloc_bytes 4096 max_call_depth 8 allow_float64 false\n\n", maxSteps)
	b.WriteString("# Evaluate cases:\n")
	for i, arr := range fs.Cases {
		vals := make([]string, len(arr))
		for j, v := range arr {
			vals[j] = strconv.FormatInt(v, 10)
		}
		fmt.Fprintf(&b, "#   case_%d: [%s]\n", i, strings.Join(vals, ", "))
	}
	fmt.Fprintf(&b, "export pure fn %s(items: Seq<Int64, 0, %d>) -> Int64\n", fnName, maxLen)
	fmt.Fprintf(&b, "  fold items init 0i64 max_steps %d |acc, item, idx|\n", maxSteps)
	b.WriteString("    if item < 0i64 then\n")
	fmt.Fprintf(&b, "      %s\n", negStep)
	b.WriteString("    else\n")
	b.WriteString("      fold_continue(acc + item)\n")
	b.WriteString("    end\n")
	b.WriteString("  end\n")
	b.WriteString("end\n")
	return b.String(), nil
}

func renderPickerFari(ps *PickerSpec) (string, error) {
	if ps == nil || len(ps.Items) == 0 {
		return "", errors.New("fari4_picker: missing picker spec")
	}
	seenID := make(map[string]bool, len(ps.Items))
	maxKey := 32
	maxLabel := 64
	for i, it := range ps.Items {
		if !isLowerASCIIIdent(it.ID) {
			return "", fmt.Errorf("fari4_picker: item[%d] id %q must be a lowercase ASCII identifier", i, it.ID)
		}
		if seenID[it.ID] {
			return "", fmt.Errorf("fari4_picker: duplicate item id %q", it.ID)
		}
		seenID[it.ID] = true
		if it.Label == "" || it.Intent == "" {
			return "", fmt.Errorf("fari4_picker: item[%d] has empty label or intent", i)
		}
		if err := checkSingleLineText("label", it.Label); err != nil {
			return "", fmt.Errorf("fari4_picker: item[%d] %w", i, err)
		}
		if err := checkSingleLineText("intent", it.Intent); err != nil {
			return "", fmt.Errorf("fari4_picker: item[%d] %w", i, err)
		}
		if len(it.ID) > maxKey {
			maxKey = len(it.ID)
		}
		if len(it.Intent) > maxKey {
			maxKey = len(it.Intent)
		}
		if len(it.Label) > maxLabel {
			maxLabel = len(it.Label)
		}
	}
	var b strings.Builder
	b.WriteString("fari 4\n")
	fmt.Fprintf(&b, "type OptionKey = Ascii<1,%d>\n", maxKey)
	fmt.Fprintf(&b, "type OptionLabel = Utf8<1,%d>\n\n", maxLabel)
	b.WriteString("choice PickerState\n")
	b.WriteString("    Idle\n")
	b.WriteString("    Chosen(id: OptionKey)\n")
	b.WriteString("end\n\n")
	b.WriteString("choice PickerIntent\n")
	b.WriteString("    Select(id: OptionKey)\n")
	b.WriteString("    Clear\n")
	b.WriteString("end\n\n")
	b.WriteString("record PickerProps\n")
	for _, it := range ps.Items {
		fmt.Fprintf(&b, "    %s_label : OptionLabel\n", it.ID)
		fmt.Fprintf(&b, "    %s_selected : Bool\n", it.ID)
		fmt.Fprintf(&b, "    %s_disabled : Bool\n", it.ID)
		fmt.Fprintf(&b, "    %s_intent : OptionKey\n", it.ID)
	}
	b.WriteString("end\n\n")
	b.WriteString("decision is_pressed(selected: Bool, disabled: Bool) -> Bool ! {}\n")
	b.WriteString("    return match disabled | selected\n")
	b.WriteString("        true | _ -> false\n")
	b.WriteString("        false | s -> s\n")
	b.WriteString("    end\n")
	b.WriteString("end\n\n")
	b.WriteString("decision emit_intent(intent: OptionKey, disabled: Bool) -> OptionKey ! {}\n")
	b.WriteString("    return match disabled\n")
	b.WriteString("        true -> \"none\"\n")
	b.WriteString("        false -> intent\n")
	b.WriteString("    end\n")
	b.WriteString("end\n\n")
	b.WriteString("decision picker_disabled_blocks_intent(st: PickerState, ev: PickerIntent) -> PickerState ! {}\n")
	b.WriteString("    return match st | ev\n")
	b.WriteString("        _ | Clear -> Idle\n")
	b.WriteString("        Idle | Select(id) -> Chosen(id)\n")
	b.WriteString("        Chosen(prev) | Select(id) -> if prev == id then Idle else Chosen(id)\n")
	b.WriteString("    end\n")
	b.WriteString("end\n\n")
	b.WriteString("# Contract: disabled controls suppress pressed state (false) and emit intent \"none\".\n")
	b.WriteString("# Evaluate items (pressed via is_pressed, emitted intent via emit_intent):\n")
	for _, it := range ps.Items {
		fmt.Fprintf(&b, "#   id=%s label=%s selected=%t disabled=%t intent=%s\n",
			strconv.Quote(it.ID), strconv.Quote(it.Label), it.Selected, it.Disabled, strconv.Quote(it.Intent))
	}
	b.WriteString("export surface option_picker(p: PickerProps) emits PickerIntent using picker_disabled_blocks_intent from Idle\n")
	b.WriteString("    group(class=\"picker\", label=\"Option picker\")\n")
	for _, it := range ps.Items {
		fmt.Fprintf(&b, "        button(class=classes(\"picker-btn\", flag(p.%s_selected, \"selected\"), flag(p.%s_disabled, \"disabled\")), label=p.%s_label, text=p.%s_label, pressed=p.%s_selected, disabled=p.%s_disabled, activate=Select(p.%s_intent))\n",
			it.ID, it.ID, it.ID, it.ID, it.ID, it.ID, it.ID)
	}
	b.WriteString("    end\n")
	b.WriteString("end\n")
	return b.String(), nil
}

func orderedEquivKeys(domain []string, m map[string]string) ([]string, error) {
	seen := make(map[string]bool, len(domain)+len(m))
	keys := make([]string, 0, len(domain)+len(m))
	for i, v := range domain {
		if v == "" {
			return nil, fmt.Errorf("go_fari_equiv: domain_values[%d] is empty", i)
		}
		if err := checkSingleLineText("domain_value", v); err != nil {
			return nil, fmt.Errorf("go_fari_equiv: %w", err)
		}
		if seen[v] {
			return nil, fmt.Errorf("go_fari_equiv: duplicate domain value %q", v)
		}
		seen[v] = true
		keys = append(keys, v)
	}
	var extras []string
	for k := range m {
		if !seen[k] {
			if err := checkSingleLineText("map_key", k); err != nil {
				return nil, fmt.Errorf("go_fari_equiv: %w", err)
			}
			extras = append(extras, k)
		}
	}
	slices.Sort(extras)
	return append(keys, extras...), nil
}

func renderEquivFari(es *EquivSpec) (string, error) {
	if es == nil || len(es.DomainValues) == 0 {
		return "", errors.New("go_fari_equiv: missing equiv spec")
	}
	keys, err := orderedEquivKeys(es.DomainValues, es.FariMap)
	if err != nil {
		return "", err
	}
	type branch struct {
		in  string
		out string
	}
	branches := make([]branch, 0, len(keys)+1)
	maxStr := 64
	for _, k := range keys {
		out := es.FariMap[k]
		if err := checkSingleLineText("fari_map_value", out); err != nil {
			return "", fmt.Errorf("go_fari_equiv: %w", err)
		}
		branches = append(branches, branch{in: k, out: out})
		maxStr = max(maxStr, len(k), len(out))
	}
	if es.UnreachableArm != "" {
		if err := checkSingleLineText("unreachable_arm", es.UnreachableArm); err != nil {
			return "", fmt.Errorf("go_fari_equiv: %w", err)
		}
		if slices.Contains(keys, es.UnreachableArm) {
			return "", fmt.Errorf("go_fari_equiv: unreachable_arm %q collides with existing key", es.UnreachableArm)
		}
		branches = append(branches, branch{in: es.UnreachableArm, out: es.UnreachableArm})
		maxStr = max(maxStr, len(es.UnreachableArm))
	}
	quotedDomain := make([]string, len(es.DomainValues))
	for i, v := range es.DomainValues {
		quotedDomain[i] = strconv.Quote(v)
	}
	var b strings.Builder
	b.WriteString("fari 5\n")
	b.WriteString("export application level_normalizer\n\n")
	b.WriteString("profile name \"level_normalizer_v1\" max_loop_steps 16 max_alloc_bytes 1024 max_call_depth 4 allow_float64 false\n\n")
	fmt.Fprintf(&b, "# Enumerated domain (enumerated_domain_exhaustive): %s\n", strings.Join(quotedDomain, ", "))
	fmt.Fprintf(&b, "export pure fn normalize_level(v: Utf8<0, %d>) -> Utf8<0, %d>\n", maxStr, maxStr)
	for i, br := range branches {
		indent := strings.Repeat("  ", i+1)
		fmt.Fprintf(&b, "%sif v == %s then\n", indent, strconv.Quote(br.in))
		fmt.Fprintf(&b, "%s  %s\n", indent, strconv.Quote(br.out))
		fmt.Fprintf(&b, "%selse\n", indent)
	}
	leafIndent := strings.Repeat("  ", len(branches)+1)
	fmt.Fprintf(&b, "%s\"\"\n", leafIndent)
	for i := len(branches) - 1; i >= 0; i-- {
		indent := strings.Repeat("  ", i+1)
		fmt.Fprintf(&b, "%send\n", indent)
	}
	b.WriteString("end\n")
	return b.String(), nil
}

func renderEquivGo(es *EquivSpec) (string, error) {
	if es == nil || len(es.DomainValues) == 0 {
		return "", errors.New("go_fari_equiv: missing equiv spec")
	}
	keys, err := orderedEquivKeys(es.DomainValues, es.GoMap)
	if err != nil {
		return "", err
	}
	quotedDomain := make([]string, len(es.DomainValues))
	for i, v := range es.DomainValues {
		quotedDomain[i] = strconv.Quote(v)
	}
	var b strings.Builder
	b.WriteString("package normalizer\n\n")
	fmt.Fprintf(&b, "// NormalizeLevel normalizes values over enumerated_domain_exhaustive: %s.\n", strings.Join(quotedDomain, ", "))
	b.WriteString("func NormalizeLevel(v string) string {\n")
	b.WriteString("\tswitch v {\n")
	for _, k := range keys {
		out := es.GoMap[k]
		if err := checkSingleLineText("go_map_value", out); err != nil {
			return "", fmt.Errorf("go_fari_equiv: %w", err)
		}
		fmt.Fprintf(&b, "\tcase %s:\n", strconv.Quote(k))
		fmt.Fprintf(&b, "\t\treturn %s\n", strconv.Quote(out))
	}
	b.WriteString("\tdefault:\n")
	b.WriteString("\t\treturn \"\"\n")
	b.WriteString("\t}\n")
	b.WriteString("}\n")
	return b.String(), nil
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
