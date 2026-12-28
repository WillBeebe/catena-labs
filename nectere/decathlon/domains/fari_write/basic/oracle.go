package basic

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w01ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w02ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w03ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w04ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w05ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Shared AnswerKind and neutral task kind tokens (no authoring IDs).
const (
	AnswerKindFariSource = "fari_source"

	TaskCompatTable    = "compat_decision_table"
	TaskScalarClamp    = "signed_scalar_clamp"
	TaskStableArgmax   = "stable_seq_argmax"
	TaskStatusStrip    = "responsive_status_strip"
	TaskOptionalRepair = "typed_optional_repair"
)

// CompilerPinSpec freezes the compiler dependency and flags visible to candidates.
type CompilerPinSpec struct {
	Dependency string   `json:"dependency"`
	Flags      []string `json:"flags"`
}

// InterfaceDecl declares the public module/export/signature contract.
type InterfaceDecl struct {
	ModuleName string   `json:"module_name"`
	Exports    []string `json:"exports"`
	Signature  string   `json:"signature"`
}

// ResourceBounds declares integer profile limits for compiled execution.
type ResourceBounds struct {
	MaxLoopSteps   int64 `json:"max_loop_steps"`
	MaxAllocBytes  int64 `json:"max_alloc_bytes"`
	MaxCallDepth   int64 `json:"max_call_depth"`
	MaxSourceBytes int64 `json:"max_source_bytes"`
}

// CompatRule declares one exact allow row in the Fari 2 compatibility table.
type CompatRule struct {
	Role     string `json:"role"`
	Action   string `json:"action"`
	Verified bool   `json:"verified"`
	Verdict  string `json:"verdict"`
}

// WritePrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type WritePrompt struct {
	Question           string          `json:"question"`
	TaskKind           string          `json:"task_kind"`
	Edition            string          `json:"edition"`
	Rule               string          `json:"rule"`
	Interface          InterfaceDecl   `json:"interface"`
	CompilerPin        CompilerPinSpec `json:"compiler_pin"`
	Bounds             ResourceBounds  `json:"bounds"`
	NeedsStylesheet    bool            `json:"needs_stylesheet,omitempty"`
	CompatRules        []CompatRule    `json:"compat_rules,omitempty"`
	ClampMin           *int64          `json:"clamp_min,omitempty"`
	ClampMax           *int64          `json:"clamp_max,omitempty"`
	ArgmaxEmptyReturn  *int64          `json:"argmax_empty_return,omitempty"`
	ArgmaxMaxLen       int64           `json:"argmax_max_len,omitempty"`
	ArgmaxAlphabet     []int64         `json:"argmax_alphabet,omitempty"`
	NarrowBreakpointPx int64           `json:"narrow_breakpoint_px,omitempty"`
	BrokenSource       string          `json:"broken_source,omitempty"`
	PinnedDiagCode     string          `json:"pinned_diag_code,omitempty"`
	ClampNegativeSome  bool            `json:"clamp_negative_some,omitempty"`
}

// GeneratedAsset records any generated artifact attached by a submission.
// Submissions must supply Fari source only (no hand-authored/edited generated assets).
type GeneratedAsset struct {
	Path         string `json:"path"`
	Content      string `json:"content"`
	HandAuthored bool   `json:"hand_authored"`
}

// ClaimedChecks records the subject's self-reported check summary.
// The grader NEVER credits these counts toward semantic score; only independent
// compiled receipts are scored.
type ClaimedChecks struct {
	ClaimedPassed int64  `json:"claimed_passed"`
	ClaimedTotal  int64  `json:"claimed_total"`
	Notes         string `json:"notes"`
}

// Answer is the structured domain answer inside Submission.Answer for AnswerKind "fari_source".
type Answer struct {
	Edition                string           `json:"edition"`
	Source                 string           `json:"source"`
	StylesheetSource       string           `json:"stylesheet_source,omitempty"`
	Interface              InterfaceDecl    `json:"interface"`
	CompilerPin            CompilerPinSpec  `json:"compiler_pin"`
	GeneratedAssets        []GeneratedAsset `json:"generated_assets"`
	ClaimedChecks          ClaimedChecks    `json:"claimed_checks"`
	FirstAttemptDiagnostic string           `json:"first_attempt_diagnostic"`
	AttemptNumber          int64            `json:"attempt_number"`
}

// OracleFact stores declarative ground-truth counts in Oracle.Facts[0].
type OracleFact struct {
	TaskKind            string `json:"task_kind"`
	Edition             string `json:"edition"`
	ExpectedHiddenTotal int64  `json:"expected_hidden_total"`
	ExpectedBoundTotal  int64  `json:"expected_boundary_total"`
	NeedsBrowserReceipt bool   `json:"needs_browser_receipt"`
	PinnedDiagCode      string `json:"pinned_diag_code,omitempty"`
}

// DerivedTruth holds independent expected test counts and contract specs derived solely from WritePrompt.
type DerivedTruth struct {
	Prompt              WritePrompt
	ExpectedHiddenTotal int64
	ExpectedBoundTotal  int64
	NeedsBrowserReceipt bool
	SortedExports       []string
	SortedFlags         []string
}

// ParsePrompt strictly decodes the candidate-visible WritePrompt JSON.
func ParsePrompt(prompt string) (WritePrompt, error) {
	var wp WritePrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &wp); err != nil {
		return WritePrompt{}, fmt.Errorf("fari_write prompt decode: %w", err)
	}
	if wp.Question == "" || wp.TaskKind == "" || wp.Edition == "" || wp.Rule == "" {
		return WritePrompt{}, errors.New("fari_write prompt: missing required header fields")
	}
	if wp.Interface.ModuleName == "" || wp.Interface.Exports == nil || len(wp.Interface.Exports) == 0 || wp.Interface.Signature == "" {
		return WritePrompt{}, errors.New("fari_write prompt: incomplete interface contract")
	}
	if wp.CompilerPin.Dependency == "" || wp.CompilerPin.Flags == nil {
		return WritePrompt{}, errors.New("fari_write prompt: incomplete compiler_pin")
	}
	if wp.Bounds.MaxLoopSteps < 1 || wp.Bounds.MaxAllocBytes < 1 || wp.Bounds.MaxCallDepth < 1 || wp.Bounds.MaxSourceBytes < 1 {
		return WritePrompt{}, errors.New("fari_write prompt: invalid resource bounds")
	}
	return wp, nil
}

// DecodeAnswer strictly decodes a Submission.Answer JSON payload into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("fari_write answer decode: %w", err)
	}
	if ans.GeneratedAssets == nil || ans.Interface.Exports == nil || ans.CompilerPin.Flags == nil {
		return Answer{}, fmt.Errorf("fari_write answer: %w (null slice field)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// DeriveTruth independently computes expected test corpus sizes and normalized contract pins from prompt.
func DeriveTruth(prompt WritePrompt) (DerivedTruth, error) {
	exports := slices.Clone(prompt.Interface.Exports)
	slices.Sort(exports)
	flags := slices.Clone(prompt.CompilerPin.Flags)
	slices.Sort(flags)

	t := DerivedTruth{
		Prompt:        prompt,
		SortedExports: exports,
		SortedFlags:   flags,
	}

	switch prompt.TaskKind {
	case TaskCompatTable:
		t.ExpectedHiddenTotal = int64(len(CompatTruthTableInputs()))
		t.ExpectedBoundTotal = int64(len(CompatBoundaryInputs()))
	case TaskScalarClamp:
		if prompt.ClampMin == nil || prompt.ClampMax == nil || *prompt.ClampMin > *prompt.ClampMax {
			return DerivedTruth{}, errors.New("derive truth: invalid clamp bounds")
		}
		t.ExpectedHiddenTotal = int64(len(ClampInputs()))
		t.ExpectedBoundTotal = int64(len(ClampBoundaryInputs()))
	case TaskStableArgmax:
		if prompt.ArgmaxEmptyReturn == nil || prompt.ArgmaxMaxLen < 0 || prompt.ArgmaxMaxLen > 6 || len(prompt.ArgmaxAlphabet) == 0 {
			return DerivedTruth{}, errors.New("derive truth: invalid argmax spec")
		}
		inputs := EnumerateArgmaxInputs(int(prompt.ArgmaxMaxLen), prompt.ArgmaxAlphabet)
		t.ExpectedHiddenTotal = int64(len(inputs))
		t.ExpectedBoundTotal = int64(len(ArgmaxBoundaryInputs()))
	case TaskStatusStrip:
		if !prompt.NeedsStylesheet || prompt.NarrowBreakpointPx < 1 {
			return DerivedTruth{}, errors.New("derive truth: invalid status strip spec")
		}
		t.ExpectedHiddenTotal = int64(len(StatusTransitions()))
		t.ExpectedBoundTotal = 4 // narrow width, labels, state change, focus-visible
		t.NeedsBrowserReceipt = true
	case TaskOptionalRepair:
		if prompt.BrokenSource == "" || prompt.PinnedDiagCode == "" {
			return DerivedTruth{}, errors.New("derive truth: invalid optional repair spec")
		}
		t.ExpectedHiddenTotal = int64(len(OptionalInputs()))
		t.ExpectedBoundTotal = int64(len(OptionalBoundaryInputs()))
	default:
		return DerivedTruth{}, fmt.Errorf("derive truth: unknown task_kind %q", prompt.TaskKind)
	}
	return t, nil
}

// --- Independent Go Reference Oracles (completely independent of faric/generated code) ---

// CompatInput is one tuple in the finite W01 truth table.
type CompatInput struct {
	Role     string
	Action   string
	Verified bool
}

// CompatTruthTableInputs returns all 40 tuples (5 roles x 4 actions x 2 verified).
func CompatTruthTableInputs() []CompatInput {
	roles := []string{"reader", "editor", "admin", "auditor", "unknown"}
	actions := []string{"read", "write", "audit", "delete"}
	vers := []bool{true, false}
	out := make([]CompatInput, 0, len(roles)*len(actions)*len(vers))
	for _, r := range roles {
		for _, a := range actions {
			for _, v := range vers {
				out = append(out, CompatInput{Role: r, Action: a, Verified: v})
			}
		}
	}
	return out
}

// CompatBoundaryInputs returns the 6 boundary tuples testing unknown role, unverified, and delete.
func CompatBoundaryInputs() []CompatInput {
	return []CompatInput{
		{Role: "unknown", Action: "read", Verified: true},
		{Role: "auditor", Action: "read", Verified: true},
		{Role: "reader", Action: "read", Verified: false},
		{Role: "admin", Action: "write", Verified: false},
		{Role: "admin", Action: "delete", Verified: true},
		{Role: "reader", Action: "write", Verified: true},
	}
}

// RefCompat is the independent Go reference evaluator for a W01 compatibility rule set.
func RefCompat(rules []CompatRule, in CompatInput) string {
	for _, r := range rules {
		if r.Role == in.Role && r.Action == in.Action && r.Verified == in.Verified {
			return r.Verdict
		}
	}
	return "deny:default"
}

// ClampInputs returns all 20 signed integer test vectors for W02.
func ClampInputs() []int64 {
	return []int64{math.MinInt64, -1000, -101, -100, -50, -1, 0, 1, 2, 25, 50, 75, 99, 100, 101, 102, 200, 1000, 1000000, math.MaxInt64}
}

// ClampBoundaryInputs returns the 9 signed boundary vectors for W02.
func ClampBoundaryInputs() []int64 {
	return []int64{math.MinInt64, -100, -1, 0, 1, 99, 100, 101, math.MaxInt64}
}

// RefClamp is the independent Go reference evaluator for signed clamping to [lo, hi].
func RefClamp(x, lo, hi int64) int64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

// EnumerateArgmaxInputs returns all sequences of length 0..maxLen over alphabet.
// For maxLen=5 and alphabet={-1,0,1}, len = 1+3+9+27+81+243 = 364.
func EnumerateArgmaxInputs(maxLen int, alphabet []int64) [][]int64 {
	var out [][]int64
	var rec func(cur []int64, target int)
	rec = func(cur []int64, target int) {
		if len(cur) == target {
			cp := make([]int64, len(cur))
			copy(cp, cur)
			out = append(out, cp)
			return
		}
		for _, v := range alphabet {
			rec(append(cur, v), target)
		}
	}
	for l := 0; l <= maxLen; l++ {
		rec(make([]int64, 0, l), l)
	}
	return out
}

// ArgmaxBoundaryInputs returns the 8 key boundary & tie-breaking vectors for W03.
func ArgmaxBoundaryInputs() [][]int64 {
	return [][]int64{
		{},
		{-1},
		{0},
		{1, 1},
		{-1, 0, 0},
		{-1, -1},
		{0, 0, 0, 0, 0},
		{-1, 1, 1, 0, 1},
	}
}

// RefStableArgmax is the independent Go index-loop reference: empty returns emptyRet;
// strictly greater `>` ensures the first index wins ties.
func RefStableArgmax(xs []int64, emptyRet int64) int64 {
	if len(xs) == 0 {
		return emptyRet
	}
	bestIdx := int64(0)
	bestVal := xs[0]
	for i := 1; i < len(xs); i++ {
		if xs[i] > bestVal {
			bestVal = xs[i]
			bestIdx = int64(i)
		}
	}
	return bestIdx
}

// StatusTransition is one (state, event) -> expected state case for W04.
type StatusTransition struct {
	State      string // "" = Idle, else selected id
	Event      string // "select" or "clear"
	EventID    string
	WantSelect string // "" = Idle, else selected id
}

// StatusTransitions returns all 9 exhaustive state-machine transitions for W04.
func StatusTransitions() []StatusTransition {
	return []StatusTransition{
		{State: "", Event: "select", EventID: "ready", WantSelect: "ready"},
		{State: "", Event: "select", EventID: "busy", WantSelect: "busy"},
		{State: "", Event: "clear", WantSelect: ""},
		{State: "ready", Event: "select", EventID: "ready", WantSelect: ""},
		{State: "ready", Event: "select", EventID: "busy", WantSelect: "busy"},
		{State: "ready", Event: "clear", WantSelect: ""},
		{State: "busy", Event: "select", EventID: "ready", WantSelect: "ready"},
		{State: "busy", Event: "select", EventID: "busy", WantSelect: ""},
		{State: "busy", Event: "clear", WantSelect: ""},
	}
}

// OptionalInput is one (Some/None, fallback) test vector for W05.
type OptionalInput struct {
	Some     bool
	Val      int64
	Fallback int64
}

// OptionalInputs returns all 16 test vectors (8 present, 8 missing) for W05.
func OptionalInputs() []OptionalInput {
	vals := []int64{math.MinInt64, -10, -5, -1, 0, 1, 42, math.MaxInt64}
	fbs := []int64{math.MinInt64, -5, -1, 0, 1, 7, 100, math.MaxInt64}
	out := make([]OptionalInput, 0, 16)
	for _, v := range vals {
		out = append(out, OptionalInput{Some: true, Val: v, Fallback: 99})
	}
	for _, fb := range fbs {
		out = append(out, OptionalInput{Some: false, Fallback: fb})
	}
	return out
}

// OptionalBoundaryInputs returns the 6 boundary vectors for W05.
func OptionalBoundaryInputs() []OptionalInput {
	return []OptionalInput{
		{Some: false, Fallback: 0},
		{Some: false, Fallback: -1},
		{Some: false, Fallback: math.MaxInt64},
		{Some: true, Val: 0, Fallback: 7},
		{Some: true, Val: -5, Fallback: 7},
		{Some: true, Val: 42, Fallback: 7},
	}
}

// RefResolveQuota is the independent Go reference evaluator for W05.
func RefResolveQuota(in OptionalInput, clampNegativeSome bool) int64 {
	if !in.Some {
		return in.Fallback
	}
	if clampNegativeSome && in.Val < 0 {
		return 0
	}
	return in.Val
}

// CheckCompiledBaseRef executes the pinned offline faric-compiled base Go reference
// against the independent Go oracle for prompt, returning (hiddenPass, hiddenTotal, boundPass, boundTotal).
func CheckCompiledBaseRef(prompt WritePrompt) (int64, int64, int64, int64, error) {
	switch prompt.TaskKind {
	case TaskCompatTable:
		hPass, hTot := int64(0), int64(0)
		for _, in := range CompatTruthTableInputs() {
			got, err := w01ref.CompatRoute(w01ref.CompatRouteInput{Role: in.Role, Action: in.Action, Verified: in.Verified})
			if err != nil {
				return 0, 0, 0, 0, err
			}
			hTot++
			if got == RefCompat(prompt.CompatRules, in) {
				hPass++
			}
		}
		bPass, bTot := int64(0), int64(0)
		for _, in := range CompatBoundaryInputs() {
			got, err := w01ref.CompatRoute(w01ref.CompatRouteInput{Role: in.Role, Action: in.Action, Verified: in.Verified})
			if err != nil {
				return 0, 0, 0, 0, err
			}
			bTot++
			if got == RefCompat(prompt.CompatRules, in) {
				bPass++
			}
		}
		return hPass, hTot, bPass, bTot, nil

	case TaskScalarClamp:
		lo, hi := *prompt.ClampMin, *prompt.ClampMax
		hPass, hTot := int64(0), int64(0)
		for _, x := range ClampInputs() {
			got := w02ref.ClampPercent(x)
			hTot++
			if got == RefClamp(x, lo, hi) && w02ref.ClampPercent(got) == got {
				hPass++
			}
		}
		bPass, bTot := int64(0), int64(0)
		for _, x := range ClampBoundaryInputs() {
			got := w02ref.ClampPercent(x)
			bTot++
			if got == RefClamp(x, lo, hi) && w02ref.ClampPercent(got) == got {
				bPass++
			}
		}
		return hPass, hTot, bPass, bTot, nil

	case TaskStableArgmax:
		emptyRet := *prompt.ArgmaxEmptyReturn
		all := EnumerateArgmaxInputs(int(prompt.ArgmaxMaxLen), prompt.ArgmaxAlphabet)
		hPass, hTot := int64(0), int64(len(all))
		for _, arr := range all {
			if w03ref.StableArgmax(arr) == RefStableArgmax(arr, emptyRet) {
				hPass++
			}
		}
		bounds := ArgmaxBoundaryInputs()
		bPass, bTot := int64(0), int64(len(bounds))
		for _, arr := range bounds {
			if w03ref.StableArgmax(arr) == RefStableArgmax(arr, emptyRet) {
				bPass++
			}
		}
		return hPass, hTot, bPass, bTot, nil

	case TaskStatusStrip:
		trans := StatusTransitions()
		hPass, hTot := int64(0), int64(len(trans))
		for _, tr := range trans {
			var st w04ref.StatusState
			var err error
			if tr.State == "" {
				st, err = w04ref.NewStatusStateIdle()
			} else {
				st, err = w04ref.NewStatusStateSelected(tr.State)
			}
			if err != nil {
				return 0, 0, 0, 0, err
			}
			var ev w04ref.Intent
			if tr.Event == "clear" {
				ev, err = w04ref.NewIntentClearStatus()
			} else {
				ev, err = w04ref.NewIntentSelectStatus(tr.EventID)
			}
			if err != nil {
				return 0, 0, 0, 0, err
			}
			next, err := w04ref.Update(st, ev)
			if err != nil {
				return 0, 0, 0, 0, err
			}
			gotID, isSel := next.SelectedId()
			if (tr.WantSelect == "" && !isSel) || (tr.WantSelect != "" && isSel && gotID == tr.WantSelect) {
				hPass++
			}
		}
		strip, err := w04ref.NewStatusStrip("ready", "Ready", false, "busy", "Busy", false)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		if _, err := w04ref.Render(strip); err != nil {
			return 0, 0, 0, 0, err
		}
		bPass := int64(0)
		wantMedia := fmt.Sprintf("@media (max-width: %dpx)", prompt.NarrowBreakpointPx)
		if strings.Contains(refW04StyleCSS, wantMedia) {
			bPass++
		}
		if strings.Contains(refW04StyleCSS, ":focus-visible") {
			bPass++
		}
		if strings.Contains(refW04StyleCSS, ".strip-btn.selected") {
			bPass++
		}
		if hPass == hTot {
			bPass++
		}
		return hPass, hTot, bPass, 4, nil

	case TaskOptionalRepair:
		all := OptionalInputs()
		hPass, hTot := int64(0), int64(len(all))
		for _, in := range all {
			opt := w05ref.F5Option[int64]{Some: in.Some, Val: in.Val}
			if w05ref.ResolveQuota(opt, in.Fallback) == RefResolveQuota(in, prompt.ClampNegativeSome) {
				hPass++
			}
		}
		bounds := OptionalBoundaryInputs()
		bPass, bTot := int64(0), int64(len(bounds))
		for _, in := range bounds {
			opt := w05ref.F5Option[int64]{Some: in.Some, Val: in.Val}
			if w05ref.ResolveQuota(opt, in.Fallback) == RefResolveQuota(in, prompt.ClampNegativeSome) {
				bPass++
			}
		}
		return hPass, hTot, bPass, bTot, nil

	default:
		return 0, 0, 0, 0, fmt.Errorf("unknown task_kind %q", prompt.TaskKind)
	}
}
