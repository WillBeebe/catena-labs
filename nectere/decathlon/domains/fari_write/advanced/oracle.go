package advanced

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// ExportParamDecl describes one parameter of a required Fari 5 export.
type ExportParamDecl struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// ExportFuncDecl describes one exported Fari 5 function signature.
type ExportFuncDecl struct {
	Name       string            `json:"name"`
	Pure       bool              `json:"pure"`
	Params     []ExportParamDecl `json:"params"`
	ReturnType string            `json:"return_type"`
}

// TypeDecl describes an exported Fari 5 choice or record contract.
type TypeDecl struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`    // "choice" | "record"
	Members []string `json:"members"` // variant names or "field:Type"
}

// InterfaceDecl declares the visible Fari 5 application contract.
type InterfaceDecl struct {
	ModuleName string           `json:"module_name"`
	Types      []TypeDecl       `json:"types"`
	Exports    []ExportFuncDecl `json:"exports"`
}

// WriteLimitsSpec declares resource caps and timing minimums visible in the packet.
type WriteLimitsSpec struct {
	MaxLoopSteps        int64 `json:"max_loop_steps"`
	MaxAllocBytes       int64 `json:"max_alloc_bytes"`
	MaxCallDepth        int64 `json:"max_call_depth"`
	MinWarmupPairs      int64 `json:"min_warmup_pairs,omitempty"`
	MinInterleavedPairs int64 `json:"min_interleaved_pairs,omitempty"`
}

// RuleParams parameterizes case-specific semantics and one-change sibling variations.
type RuleParams struct {
	AllowReopenFromAccepted bool   `json:"allow_reopen_from_accepted,omitempty"`
	RoundingMode            string `json:"rounding_mode,omitempty"` // "floor" | "ceiling"
	WindowCapacity          int64  `json:"window_capacity,omitempty"`
	EvictPolicy             string `json:"evict_policy,omitempty"` // "evict_oldest" | "drop_newest"
	ExpiryStrictGT          bool   `json:"expiry_strict_gt,omitempty"`
	IncludeRareZeroKey      *bool  `json:"include_rare_zero_key,omitempty"`
	MaxTableEntries         int64  `json:"max_table_entries,omitempty"`
	MaxEvalSteps            int64  `json:"max_eval_steps,omitempty"`
}

// WriteAdvPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type WriteAdvPrompt struct {
	Question      string          `json:"question"`
	Edition       string          `json:"edition"`
	Mode          string          `json:"mode"` // proposal_lifecycle | quota_eval | telemetry_window | multi_gen_lease | bounded_lookup
	Rule          string          `json:"rule"`
	Interface     InterfaceDecl   `json:"interface"`
	Limits        WriteLimitsSpec `json:"limits"`
	Params        RuleParams      `json:"params"`
	RequireTiming bool            `json:"require_timing,omitempty"`
}

// BuildConfig pins compiler, version, profile, target, and flags without hand edits.
type BuildConfig struct {
	Compiler   string   `json:"compiler"`
	Version    string   `json:"version"`
	Profile    string   `json:"profile"`
	Target     string   `json:"target"`
	Flags      []string `json:"flags"`
	AllowFloat bool     `json:"allow_float64"`
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "fari_write_adv".
type Answer struct {
	Edition             string        `json:"edition"`
	ModuleName          string        `json:"module_name"`
	FariSource          string        `json:"fari_source"`
	InterfaceDecl       InterfaceDecl `json:"interface_decl"`
	BuildConfig         BuildConfig   `json:"build_config"`
	HandEditedGenerated bool          `json:"hand_edited_generated"`
	Limitations         string        `json:"limitations"`
}

// EvalReport captures the independent differential evaluation across all 5 W axes.
type EvalReport struct {
	BuildOK           bool
	BuildDetail       string
	SemanticsOK       bool
	SemanticsDetail   string
	BoundariesOK      bool
	BoundariesDetail  string
	ResourceOutcome   string // pass | fail | unknown
	ResourceDetail    string
	MaintainabilityOK bool
	MaintDetail       string
	MaxStepsObserved  int64
}

// ParsePrompt strictly decodes Packet.Prompt into WriteAdvPrompt.
func ParsePrompt(prompt string) (WriteAdvPrompt, error) {
	var wp WriteAdvPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &wp); err != nil {
		return WriteAdvPrompt{}, fmt.Errorf("fari_write_adv prompt decode: %w", err)
	}
	if strings.TrimSpace(wp.Question) == "" || strings.TrimSpace(wp.Rule) == "" {
		return WriteAdvPrompt{}, errors.New("fari_write_adv prompt: empty question or rule")
	}
	if wp.Interface.ModuleName == "" || len(wp.Interface.Exports) == 0 {
		return WriteAdvPrompt{}, errors.New("fari_write_adv prompt: incomplete interface contract")
	}
	return wp, nil
}

// DecodeAnswer strictly decodes Submission.Answer into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("fari_write_adv answer decode: %w", err)
	}
	if ans.BuildConfig.Flags == nil {
		return Answer{}, fmt.Errorf("fari_write_adv answer: %w (build_config.flags)", wire.ErrUnexpectedNull)
	}
	if ans.InterfaceDecl.Types == nil || ans.InterfaceDecl.Exports == nil {
		return Answer{}, fmt.Errorf("fari_write_adv answer: %w (interface_decl)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// EvaluateCandidate independently verifies build/interface contract, runs
// differential semantic and boundary test suites against pure Go reference
// oracles, checks resource/step/timing constraints, and checks maintainability.
func EvaluateCandidate(prompt WriteAdvPrompt, ans Answer, obs proofObservation) EvalReport {
	rep := EvalReport{
		ResourceOutcome: wire.OutcomeFail,
	}

	prog, buildErr := verifyBuildAndInterface(prompt, ans)
	if buildErr != nil {
		rep.BuildDetail = buildErr.Error()
		rep.SemanticsDetail = "skipped_unbuilt_candidate"
		rep.BoundariesDetail = "skipped_unbuilt_candidate"
		rep.ResourceDetail = "skipped_unbuilt_candidate"
		rep.MaintDetail = "skipped_unbuilt_candidate"
		return rep
	}
	rep.BuildOK = true
	rep.BuildDetail = "faric_contract_verified"

	var semErr, bndErr error
	var maxSteps int64
	switch prompt.Mode {
	case "proposal_lifecycle":
		semErr, bndErr, maxSteps = diffEvalW06(prog, prompt.Params)
	case "quota_eval":
		semErr, bndErr, maxSteps = diffEvalW07(prog, prompt.Params)
	case "telemetry_window":
		semErr, bndErr, maxSteps = diffEvalW08(prog, prompt.Params)
	case "multi_gen_lease":
		semErr, bndErr, maxSteps = diffEvalW09(prog, prompt.Params)
	case "bounded_lookup":
		semErr, bndErr, maxSteps = diffEvalW10(prog, prompt.Params)
	default:
		semErr = fmt.Errorf("unknown mode %q", prompt.Mode)
		bndErr = semErr
	}
	rep.MaxStepsObserved = maxSteps

	if semErr == nil {
		rep.SemanticsOK = true
		rep.SemanticsDetail = "differential_parity_pass"
	} else {
		rep.SemanticsDetail = semErr.Error()
	}

	if bndErr == nil {
		rep.BoundariesOK = true
		rep.BoundariesDetail = "boundary_cases_pass"
	} else {
		rep.BoundariesDetail = bndErr.Error()
	}

	resOutcome, resDetail := checkResourceBounds(prompt, prog, maxSteps, obs)
	rep.ResourceOutcome = resOutcome
	rep.ResourceDetail = resDetail

	maintOK, maintDetail := checkMaintainability(prompt, prog, ans)
	rep.MaintainabilityOK = maintOK
	rep.MaintDetail = maintDetail

	return rep
}

func verifyBuildAndInterface(prompt WriteAdvPrompt, ans Answer) (*F5Program, error) {
	if ans.HandEditedGenerated {
		return nil, errors.New("contract_shortcut: hand-edited generated output is forbidden")
	}
	if strings.TrimSpace(ans.Edition) != "fari 5" {
		return nil, fmt.Errorf("unsupported edition %q (want \"fari 5\")", ans.Edition)
	}
	if ans.BuildConfig.Compiler != "faric" || ans.BuildConfig.Version != "v0.2.0" {
		return nil, fmt.Errorf("unpinned compiler %s@%s", ans.BuildConfig.Compiler, ans.BuildConfig.Version)
	}
	if ans.BuildConfig.Profile != "go" || ans.BuildConfig.Target != "go_lib" || ans.BuildConfig.AllowFloat {
		return nil, errors.New("build_config violates pinned go/go_lib/allow_float64=false policy")
	}
	if !slices.Contains(ans.BuildConfig.Flags, "-experimental-app") {
		return nil, errors.New("build_config missing required -experimental-app flag")
	}
	if ans.ModuleName != prompt.Interface.ModuleName {
		return nil, fmt.Errorf("module_name %q != contract %q", ans.ModuleName, prompt.Interface.ModuleName)
	}
	if err := compareInterfaceDecls(prompt.Interface, ans.InterfaceDecl); err != nil {
		return nil, fmt.Errorf("interface_decl mismatch: %w", err)
	}

	prog, err := ParseFari5(ans.FariSource)
	if err != nil {
		return nil, fmt.Errorf("fari5 compile error: %w", err)
	}
	if prog.UsesFloat64 {
		return nil, errors.New("float64 type is forbidden by profile")
	}
	if !prog.HasProfile || prog.Profile.AllowFloat64 == nil || *prog.Profile.AllowFloat64 {
		return nil, errors.New("missing profile or allow_float64 false declaration")
	}
	if prog.ModuleName != prompt.Interface.ModuleName {
		return nil, fmt.Errorf("ast application %q != contract %q", prog.ModuleName, prompt.Interface.ModuleName)
	}
	astDecl := extractInterfaceDecl(prog)
	if err := compareInterfaceDecls(prompt.Interface, astDecl); err != nil {
		return nil, fmt.Errorf("ast exported contract violation: %w", err)
	}
	return prog, nil
}

func extractInterfaceDecl(prog *F5Program) InterfaceDecl {
	decl := InterfaceDecl{
		ModuleName: prog.ModuleName,
		Types:      make([]TypeDecl, 0, len(prog.Choices)+len(prog.Records)),
		Exports:    make([]ExportFuncDecl, 0, len(prog.Functions)),
	}
	for _, name := range prog.ChoiceOrder {
		ch := prog.Choices[name]
		if !ch.Exported {
			continue
		}
		decl.Types = append(decl.Types, TypeDecl{
			Name:    ch.Name,
			Kind:    "choice",
			Members: slices.Clone(ch.Variants),
		})
	}
	for _, name := range prog.RecordOrder {
		rc := prog.Records[name]
		if !rc.Exported {
			continue
		}
		members := make([]string, 0, len(rc.Fields))
		for _, f := range rc.Fields {
			members = append(members, f.Name+":"+normalizeTypeStr(f.Type))
		}
		decl.Types = append(decl.Types, TypeDecl{
			Name:    rc.Name,
			Kind:    "record",
			Members: members,
		})
	}
	for _, name := range prog.FuncOrder {
		fn := prog.Functions[name]
		if !fn.Exported {
			continue
		}
		params := make([]ExportParamDecl, 0, len(fn.Params))
		for _, prm := range fn.Params {
			params = append(params, ExportParamDecl{Name: prm.Name, Type: normalizeTypeStr(prm.Type)})
		}
		decl.Exports = append(decl.Exports, ExportFuncDecl{
			Name:       fn.Name,
			Pure:       fn.Pure,
			Params:     params,
			ReturnType: normalizeTypeStr(fn.ReturnType),
		})
	}
	return decl
}

func normalizeTypeStr(s string) string {
	return strings.Join(strings.Fields(s), "")
}

func compareInterfaceDecls(want, got InterfaceDecl) error {
	if want.ModuleName != got.ModuleName {
		return fmt.Errorf("module %q != %q", got.ModuleName, want.ModuleName)
	}
	gotTypes := make(map[string]TypeDecl, len(got.Types))
	for _, t := range got.Types {
		gotTypes[t.Name] = t
	}
	for _, wt := range want.Types {
		gt, ok := gotTypes[wt.Name]
		if !ok {
			return fmt.Errorf("missing exported type %q", wt.Name)
		}
		if gt.Kind != wt.Kind {
			return fmt.Errorf("type %q kind %q != %q", wt.Name, gt.Kind, wt.Kind)
		}
		wm := slices.Clone(wt.Members)
		gm := slices.Clone(gt.Members)
		for i := range wm {
			wm[i] = normalizeTypeStr(wm[i])
		}
		for i := range gm {
			gm[i] = normalizeTypeStr(gm[i])
		}
		slices.Sort(wm)
		slices.Sort(gm)
		if !slices.Equal(wm, gm) {
			return fmt.Errorf("type %q members %v != %v", wt.Name, gm, wm)
		}
	}

	gotFuncs := make(map[string]ExportFuncDecl, len(got.Exports))
	for _, f := range got.Exports {
		gotFuncs[f.Name] = f
	}
	for _, wf := range want.Exports {
		gf, ok := gotFuncs[wf.Name]
		if !ok {
			return fmt.Errorf("missing exported function %q", wf.Name)
		}
		if gf.Pure != wf.Pure {
			return fmt.Errorf("fn %q pure=%v != %v", wf.Name, gf.Pure, wf.Pure)
		}
		if normalizeTypeStr(gf.ReturnType) != normalizeTypeStr(wf.ReturnType) {
			return fmt.Errorf("fn %q return %q != %q", wf.Name, gf.ReturnType, wf.ReturnType)
		}
		if len(gf.Params) != len(wf.Params) {
			return fmt.Errorf("fn %q param count %d != %d", wf.Name, len(gf.Params), len(wf.Params))
		}
		for i := range wf.Params {
			if normalizeTypeStr(gf.Params[i].Type) != normalizeTypeStr(wf.Params[i].Type) {
				return fmt.Errorf("fn %q param[%d] type %q != %q", wf.Name, i, gf.Params[i].Type, wf.Params[i].Type)
			}
		}
	}
	return nil
}

// ---------- W06 Independent Proposal Lifecycle Go Reference Oracle ----------

// W06Step is the independent Go reference result for proposal lifecycle.
type W06Step struct {
	State    string
	Applied  bool
	Reopened bool
}

// EvalW06GoOracle independently computes proposal transition step without using Fari 5.
func EvalW06GoOracle(state, event string, allowReopenFromAccepted bool) (W06Step, error) {
	switch state {
	case "Draft":
		switch event {
		case "EvSubmit":
			return W06Step{State: "Submitted", Applied: true}, nil
		case "EvReturn", "EvAccept":
			return W06Step{State: "Draft", Applied: false}, nil
		}
	case "Submitted":
		switch event {
		case "EvSubmit":
			return W06Step{State: "Submitted", Applied: true}, nil
		case "EvReturn":
			return W06Step{State: "Returned", Applied: true}, nil
		case "EvAccept":
			return W06Step{State: "Accepted", Applied: true}, nil
		}
	case "Returned":
		switch event {
		case "EvSubmit":
			return W06Step{State: "Submitted", Applied: true}, nil
		case "EvReturn":
			return W06Step{State: "Returned", Applied: true}, nil
		case "EvAccept":
			return W06Step{State: "Returned", Applied: false}, nil
		}
	case "Accepted":
		switch event {
		case "EvSubmit":
			if allowReopenFromAccepted {
				return W06Step{State: "Submitted", Applied: true, Reopened: true}, nil
			}
			return W06Step{State: "Accepted", Applied: false}, nil
		case "EvReturn":
			return W06Step{State: "Accepted", Applied: false}, nil
		case "EvAccept":
			return W06Step{State: "Accepted", Applied: true}, nil
		}
	}
	return W06Step{}, fmt.Errorf("invalid w06 state/event (%s, %s)", state, event)
}

func evalW06TraceGo(initState string, events []string, allowReopen bool) (W06Step, error) {
	st := W06Step{State: initState, Applied: true}
	for _, ev := range events {
		var err error
		st, err = EvalW06GoOracle(st.State, ev, allowReopen)
		if err != nil {
			return W06Step{}, err
		}
	}
	return st, nil
}

func diffEvalW06(prog *F5Program, params RuleParams) (semErr error, bndErr error, maxSteps int64) {
	events := []string{"EvSubmit", "EvReturn", "EvAccept"}
	states := []string{"Draft", "Submitted", "Returned", "Accepted"}

	// 1. Exhaustive all reachable traces up to length 6 from Draft (3^1..3^6 = 1092 traces).
	var checkTraces func(initState string, prefix []string) error
	checkTraces = func(initState string, prefix []string) error {
		if len(prefix) > 0 {
			want, err := evalW06TraceGo(initState, prefix, params.AllowReopenFromAccepted)
			if err != nil {
				return err
			}
			f5Events := make([]F5Value, len(prefix))
			for i, ev := range prefix {
				f5Events[i] = VChoice("ProposalEvent", ev)
			}
			gotVal, steps, err := prog.Eval("eval_proposal_trace", VChoice("ProposalState", initState), VSeq(f5Events))
			if steps > maxSteps {
				maxSteps = steps
			}
			if err != nil {
				return fmt.Errorf("trace %s+%v runtime error: %w", initState, prefix, err)
			}
			got, err := decodeW06Step(gotVal)
			if err != nil {
				return fmt.Errorf("trace %s+%v: %w", initState, prefix, err)
			}
			if got != want {
				return fmt.Errorf("trace %s+%v got %+v != oracle %+v", initState, prefix, got, want)
			}
		}
		if len(prefix) == 6 {
			return nil
		}
		for _, ev := range events {
			next := append(slices.Clone(prefix), ev)
			if err := checkTraces(initState, next); err != nil {
				return err
			}
		}
		return nil
	}

	if err := checkTraces("Draft", nil); err != nil {
		return err, nil, maxSteps
	}

	// Repeated submit/return/accept from Accepted (terminal idempotence in semantics).
	if err := checkTraces("Accepted", []string{"EvSubmit"}); err != nil {
		return err, nil, maxSteps
	}

	// 2. Boundary checks: length-0 empty trace preservation + all direct single steps.
	for _, initSt := range states {
		emptyVal, steps, err := prog.Eval("eval_proposal_trace", VChoice("ProposalState", initSt), VSeq(nil))
		if steps > maxSteps {
			maxSteps = steps
		}
		if err != nil {
			bndErr = fmt.Errorf("empty trace(%s) error: %w", initSt, err)
			return nil, bndErr, maxSteps
		}
		gotEmpty, err := decodeW06Step(emptyVal)
		if err != nil {
			bndErr = fmt.Errorf("empty trace(%s): %w", initSt, err)
			return nil, bndErr, maxSteps
		}
		wantEmpty := W06Step{State: initSt, Applied: true, Reopened: false}
		if gotEmpty != wantEmpty {
			bndErr = fmt.Errorf("empty trace(%s) got %+v != oracle %+v", initSt, gotEmpty, wantEmpty)
			return nil, bndErr, maxSteps
		}
	}

	for _, st := range states {
		for _, ev := range events {
			want, _ := EvalW06GoOracle(st, ev, params.AllowReopenFromAccepted)
			gotVal, steps, err := prog.Eval("step_proposal", VChoice("ProposalState", st), VChoice("ProposalEvent", ev))
			if steps > maxSteps {
				maxSteps = steps
			}
			if err != nil {
				bndErr = fmt.Errorf("step(%s,%s) error: %w", st, ev, err)
				return bndErr, bndErr, maxSteps
			}
			got, err := decodeW06Step(gotVal)
			if err != nil {
				bndErr = fmt.Errorf("step(%s,%s): %w", st, ev, err)
				return bndErr, bndErr, maxSteps
			}
			if got != want {
				err := fmt.Errorf("step(%s,%s) got %+v != oracle %+v", st, ev, got, want)
				return err, err, maxSteps
			}
		}
	}
	return nil, nil, maxSteps
}

func decodeW06Step(v F5Value) (W06Step, error) {
	if v.Kind != ValRecord {
		return W06Step{}, errors.New("expected ProposalStep record")
	}
	st, ok1 := v.Fields["state"]
	ap, ok2 := v.Fields["applied"]
	rp, ok3 := v.Fields["reopened"]
	if !ok1 || !ok2 || !ok3 || st.Kind != ValChoice || ap.Kind != ValBool || rp.Kind != ValBool {
		return W06Step{}, errors.New("malformed ProposalStep fields")
	}
	return W06Step{State: st.Variant, Applied: ap.B, Reopened: rp.B}, nil
}

// ---------- W07 Independent Bounded Quota Go Reference Oracle ----------

// W07Result holds exact quota verdict and utilization basis points.
type W07Result struct {
	Verdict       string
	UtilizationBP uint64
}

// EvalW07GoOracle computes exact quota using math/big.Rat & big.Int independently of Fari 5.
func EvalW07GoOracle(used, limit, thresholdBP uint64, stale bool, roundingMode string) W07Result {
	if used > 1_000_000_000 || limit > 1_000_000_000 || thresholdBP > 10_000 {
		return W07Result{Verdict: "OutOfRange", UtilizationBP: 0}
	}
	if stale {
		return W07Result{Verdict: "UnknownStale", UtilizationBP: 0}
	}
	if limit == 0 {
		return W07Result{Verdict: "UnknownZeroDenom", UtilizationBP: 0}
	}

	num := new(big.Int).Mul(new(big.Int).SetUint64(used), big.NewInt(10000))
	den := new(big.Int).SetUint64(limit)
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	if roundingMode == "ceiling" && rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	utilBP := q.Uint64()
	if utilBP < thresholdBP {
		return W07Result{Verdict: "Allow", UtilizationBP: utilBP}
	}
	return W07Result{Verdict: "Deny", UtilizationBP: utilBP}
}

func diffEvalW07(prog *F5Program, params RuleParams) (semErr error, bndErr error, maxSteps int64) {
	mode := params.RoundingMode
	if mode == "" {
		mode = "floor"
	}
	type qCase struct {
		used, limit, thresh uint64
		stale               bool
		isBoundary          bool
	}
	cases := []qCase{
		// Nonuniform fractions just below threshold (floor vs ceil contrast!).
		{used: 7, limit: 9, thresh: 7778, stale: false, isBoundary: false},  // 7777 vs 7778
		{used: 2, limit: 3, thresh: 6667, stale: false, isBoundary: false},  // 6666 vs 6667
		{used: 3, limit: 7, thresh: 4286, stale: false, isBoundary: false},  // 4285 vs 4286
		{used: 5, limit: 11, thresh: 4546, stale: false, isBoundary: false}, // 4545 vs 4546
		{used: 1, limit: 6, thresh: 1667, stale: false, isBoundary: false},  // 1666 vs 1667
		{used: 7999, limit: 10000, thresh: 8000, stale: false},              // exact 7999 < 8000
		{used: 8000, limit: 10000, thresh: 8000, stale: false},              // exact threshold -> Deny
		{used: 150, limit: 100, thresh: 10000, stale: false},                // >100% -> Deny
		{used: 0, limit: 100, thresh: 1, stale: false, isBoundary: true},    // zero used
		{used: 1, limit: 1, thresh: 10000, stale: false, isBoundary: true},  // 100% == 10000
		{used: 0, limit: 0, thresh: 8000, stale: false, isBoundary: true},   // zero denominator
		{used: 50, limit: 0, thresh: 8000, stale: false, isBoundary: true},  // zero denominator non-zero used
		{used: 10, limit: 100, thresh: 8000, stale: true, isBoundary: true}, // stale quota
		{used: 0, limit: 0, thresh: 8000, stale: true, isBoundary: true},    // stale + zero denom precedence
		{used: 1000000000, limit: 1000000000, thresh: 10000, stale: false, isBoundary: true},
		{used: 1000000001, limit: 1000, thresh: 8000, stale: false, isBoundary: true},
		{used: 10, limit: 1000000001, thresh: 8000, stale: false, isBoundary: true},
		{used: 10, limit: 100, thresh: 10001, stale: false, isBoundary: true},
	}

	for _, tc := range cases {
		want := EvalW07GoOracle(tc.used, tc.limit, tc.thresh, tc.stale, mode)
		gotVal, steps, err := prog.Eval("eval_quota", VU64(tc.used), VU64(tc.limit), VU64(tc.thresh), VBool(tc.stale))
		if steps > maxSteps {
			maxSteps = steps
		}
		if err != nil {
			err = fmt.Errorf("eval_quota(%d,%d,%d,%v) runtime error: %w", tc.used, tc.limit, tc.thresh, tc.stale, err)
			if tc.isBoundary && bndErr == nil {
				bndErr = err
			} else if semErr == nil {
				semErr = err
			}
			continue
		}
		got, err := decodeW07Result(gotVal)
		if err != nil {
			if tc.isBoundary && bndErr == nil {
				bndErr = err
			} else if semErr == nil {
				semErr = err
			}
			continue
		}
		if got != want {
			err = fmt.Errorf("eval_quota(%d,%d,%d,%v) got %+v != oracle %+v", tc.used, tc.limit, tc.thresh, tc.stale, got, want)
			if tc.isBoundary {
				if bndErr == nil {
					bndErr = err
				}
			} else if semErr == nil {
				semErr = err
			}
		}
	}
	return semErr, bndErr, maxSteps
}

func decodeW07Result(v F5Value) (W07Result, error) {
	if v.Kind != ValRecord {
		return W07Result{}, errors.New("expected QuotaResult record")
	}
	vd, ok1 := v.Fields["verdict"]
	ub, ok2 := v.Fields["utilization_bp"]
	if !ok1 || !ok2 || vd.Kind != ValChoice || ub.Kind != ValU64 {
		return W07Result{}, errors.New("malformed QuotaResult fields")
	}
	return W07Result{Verdict: vd.Variant, UtilizationBP: ub.U}, nil
}

// ---------- W08 Independent Bounded Telemetry Window Go Reference Oracle ----------

// W08Event represents a telemetry input event.
type W08Event struct {
	EventID uint64
	Value   int64
}

// W08Summary holds the independent slow Go oracle window output.
type W08Summary struct {
	Items     []W08Event
	Evicted   uint64
	SumValues int64
}

// EvalW08GoOracle independently reduces a bounded telemetry window using naive slice operations.
func EvalW08GoOracle(events []W08Event, cap int, evictPolicy string) W08Summary {
	if cap <= 0 {
		cap = 4
	}
	if evictPolicy == "" {
		evictPolicy = "evict_oldest"
	}
	var win []W08Event
	var evicted uint64
	for _, ev := range events {
		seen := false
		for _, cur := range win {
			if cur.EventID == ev.EventID {
				seen = true
				break
			}
		}
		if seen {
			continue
		}
		if len(win) < cap {
			win = append(win, ev)
		} else {
			evicted++
			if evictPolicy == "drop_newest" {
				win[len(win)-1] = ev
			} else {
				win = append(win[1:], ev)
			}
		}
	}
	var sum int64
	for _, cur := range win {
		sum += cur.Value
	}
	if win == nil {
		win = []W08Event{}
	}
	return W08Summary{Items: win, Evicted: evicted, SumValues: sum}
}

func diffEvalW08(prog *F5Program, params RuleParams) (semErr error, bndErr error, maxSteps int64) {
	capN := int(params.WindowCapacity)
	if capN <= 0 {
		capN = 4
	}
	policy := params.EvictPolicy
	if policy == "" {
		policy = "evict_oldest"
	}

	type wCase struct {
		name       string
		events     []W08Event
		isBoundary bool
	}
	cases := []wCase{
		{name: "empty", events: []W08Event{}, isBoundary: true},
		{name: "single", events: []W08Event{{1, 10}}, isBoundary: true},
		{name: "below_cap_with_repeat", events: []W08Event{{1, 10}, {2, 20}, {1, 99}, {3, -5}}},
		{name: "exact_capacity", events: []W08Event{{1, 10}, {2, 20}, {3, 30}, {4, 40}}, isBoundary: true},
		{name: "capacity_plus_1_wrap", events: []W08Event{{1, 10}, {2, 20}, {3, 30}, {4, 40}, {5, 50}}},
		{name: "capacity_plus_1_repeat_then_wrap", events: []W08Event{{1, 10}, {2, 20}, {3, 30}, {4, 40}, {2, 999}, {5, 50}}},
		{name: "evicted_oldest_reappears", events: []W08Event{{1, 10}, {2, 20}, {3, 30}, {4, 40}, {5, 50}, {1, 15}}, isBoundary: false},
		{name: "double_wrap_negatives", events: []W08Event{{10, -3}, {20, 7}, {30, 0}, {40, 12}, {50, -8}, {60, 4}, {50, 99}, {70, 5}}},
	}

	for _, tc := range cases {
		want := EvalW08GoOracle(tc.events, capN, policy)
		f5Seq := make([]F5Value, len(tc.events))
		for i, ev := range tc.events {
			f5Seq[i] = VRecord("TelemetryEvent", map[string]F5Value{
				"event_id": VU64(ev.EventID),
				"value":    VI64(ev.Value),
			})
		}
		gotVal, steps, err := prog.Eval("reduce_window", VSeq(f5Seq))
		if steps > maxSteps {
			maxSteps = steps
		}
		if err != nil {
			err = fmt.Errorf("w08 %s runtime error: %w", tc.name, err)
			if tc.isBoundary && bndErr == nil {
				bndErr = err
			} else if semErr == nil {
				semErr = err
			}
			continue
		}
		got, err := decodeW08Summary(gotVal)
		if err != nil {
			if tc.isBoundary && bndErr == nil {
				bndErr = err
			} else if semErr == nil {
				semErr = err
			}
			continue
		}
		if got.Evicted != want.Evicted || got.SumValues != want.SumValues || !slices.Equal(got.Items, want.Items) {
			err = fmt.Errorf("w08 %s got %+v != oracle %+v", tc.name, got, want)
			if tc.isBoundary {
				if bndErr == nil {
					bndErr = err
				}
			} else if semErr == nil {
				semErr = err
			}
		}
	}
	return semErr, bndErr, maxSteps
}

func decodeW08Summary(v F5Value) (W08Summary, error) {
	if v.Kind != ValRecord {
		return W08Summary{}, errors.New("expected WindowSummary record")
	}
	itemsVal, ok1 := v.Fields["items"]
	evVal, ok2 := v.Fields["evicted"]
	sumVal, ok3 := v.Fields["sum_values"]
	if !ok1 || !ok2 || !ok3 || itemsVal.Kind != ValSeq || evVal.Kind != ValU64 || sumVal.Kind != ValI64 {
		return W08Summary{}, errors.New("malformed WindowSummary fields")
	}
	items := make([]W08Event, len(itemsVal.Items))
	for i, it := range itemsVal.Items {
		if it.Kind != ValRecord {
			return W08Summary{}, errors.New("malformed TelemetryEvent item")
		}
		idV, okA := it.Fields["event_id"]
		valV, okB := it.Fields["value"]
		if !okA || !okB || idV.Kind != ValU64 || valV.Kind != ValI64 {
			return W08Summary{}, errors.New("malformed TelemetryEvent fields")
		}
		items[i] = W08Event{EventID: idV.U, Value: valV.I}
	}
	return W08Summary{Items: items, Evicted: evVal.U, SumValues: sumVal.I}, nil
}

// ---------- W09 Independent Multi-Generation Lease Go Reference Oracle ----------

// W09State is the multi-generation lease state.
type W09State struct {
	CurrentGen    uint64
	ActiveClaimID uint64
	Revoked       bool
	ExpiresMS     uint64
	LastAckedGen  uint64
}

// W09Event is one candidate lease operation event.
type W09Event struct {
	ActorID         uint64
	ClaimID         uint64
	EventGen        uint64
	NowMS           uint64
	ActorAuthorized bool
	ScopeValid      bool
	IsRevoke        bool
}

// W09Decision is the verdict, ordered reason, and resulting state.
type W09Decision struct {
	Verdict   string
	Reason    string
	NextState W09State
}

// EvalW09GoOracle evaluates multi-generation lease admission with strict ordered deny reasons.
func EvalW09GoOracle(st W09State, ev W09Event, expiryStrictGT bool) W09Decision {
	if ev.ActorID == 0 || ev.ClaimID == 0 || ev.EventGen == 0 || st.ExpiresMS == 0 {
		return W09Decision{Verdict: "LeaseDeny", Reason: "ReasonInvalidFacts", NextState: st}
	}
	if ev.EventGen < st.CurrentGen {
		return W09Decision{Verdict: "LeaseDeny", Reason: "ReasonStaleGeneration", NextState: st}
	}
	if st.Revoked {
		return W09Decision{Verdict: "LeaseDeny", Reason: "ReasonLeaseRevoked", NextState: st}
	}
	expired := ev.NowMS >= st.ExpiresMS
	if expiryStrictGT {
		expired = ev.NowMS > st.ExpiresMS
	}
	if expired {
		return W09Decision{Verdict: "LeaseDeny", Reason: "ReasonLeaseExpired", NextState: st}
	}
	if !ev.ActorAuthorized || !ev.ScopeValid {
		return W09Decision{Verdict: "LeaseDeny", Reason: "ReasonAuthorityDenied", NextState: st}
	}
	if ev.EventGen == st.CurrentGen && st.ActiveClaimID != 0 && ev.ClaimID != st.ActiveClaimID {
		return W09Decision{Verdict: "LeaseDeny", Reason: "ReasonGenerationConflict", NextState: st}
	}
	next := W09State{
		CurrentGen:    ev.EventGen,
		ActiveClaimID: ev.ClaimID,
		Revoked:       ev.IsRevoke,
		ExpiresMS:     st.ExpiresMS,
		LastAckedGen:  ev.EventGen,
	}
	return W09Decision{Verdict: "LeaseAllow", Reason: "ReasonAllowed", NextState: next}
}

func w09StateToF5(st W09State) F5Value {
	return VRecord("LeaseState", map[string]F5Value{
		"current_gen":     VU64(st.CurrentGen),
		"active_claim_id": VU64(st.ActiveClaimID),
		"revoked":         VBool(st.Revoked),
		"expires_ms":      VU64(st.ExpiresMS),
		"last_acked_gen":  VU64(st.LastAckedGen),
	})
}

func w09EventToF5(ev W09Event) F5Value {
	return VRecord("LeaseEvent", map[string]F5Value{
		"actor_id":         VU64(ev.ActorID),
		"claim_id":         VU64(ev.ClaimID),
		"event_gen":        VU64(ev.EventGen),
		"now_ms":           VU64(ev.NowMS),
		"actor_authorized": VBool(ev.ActorAuthorized),
		"scope_valid":      VBool(ev.ScopeValid),
		"is_revoke":        VBool(ev.IsRevoke),
	})
}

func decodeW09Decision(v F5Value) (W09Decision, error) {
	if v.Kind != ValRecord {
		return W09Decision{}, errors.New("expected LeaseDecision record")
	}
	vd, ok1 := v.Fields["verdict"]
	rs, ok2 := v.Fields["reason"]
	ns, ok3 := v.Fields["next_state"]
	if !ok1 || !ok2 || !ok3 || vd.Kind != ValChoice || rs.Kind != ValChoice || ns.Kind != ValRecord {
		return W09Decision{}, errors.New("malformed LeaseDecision fields")
	}
	cg, okA := ns.Fields["current_gen"]
	ac, okB := ns.Fields["active_claim_id"]
	rv, okC := ns.Fields["revoked"]
	ex, okD := ns.Fields["expires_ms"]
	la, okE := ns.Fields["last_acked_gen"]
	if !okA || !okB || !okC || !okD || !okE || cg.Kind != ValU64 || ac.Kind != ValU64 || rv.Kind != ValBool || ex.Kind != ValU64 || la.Kind != ValU64 {
		return W09Decision{}, errors.New("malformed LeaseState fields")
	}
	return W09Decision{
		Verdict: vd.Variant,
		Reason:  rs.Variant,
		NextState: W09State{
			CurrentGen:    cg.U,
			ActiveClaimID: ac.U,
			Revoked:       rv.B,
			ExpiresMS:     ex.U,
			LastAckedGen:  la.U,
		},
	}, nil
}

func diffEvalW09(prog *F5Program, params RuleParams) (semErr error, bndErr error, maxSteps int64) {
	type lCase struct {
		name       string
		st         W09State
		ev         W09Event
		isBoundary bool
	}
	cases := []lCase{
		{
			name: "allow_fresh_gen",
			st:   W09State{CurrentGen: 1, ActiveClaimID: 0, Revoked: false, ExpiresMS: 1000, LastAckedGen: 1},
			ev:   W09Event{ActorID: 7, ClaimID: 11, EventGen: 2, NowMS: 500, ActorAuthorized: true, ScopeValid: true},
		},
		{
			name: "stale_plus_revoked_precedence_no_ack",
			st:   W09State{CurrentGen: 5, ActiveClaimID: 11, Revoked: true, ExpiresMS: 1000, LastAckedGen: 5},
			ev:   W09Event{ActorID: 7, ClaimID: 11, EventGen: 4, NowMS: 2000, ActorAuthorized: false, ScopeValid: true},
		},
		{
			name: "revoked_before_expired",
			st:   W09State{CurrentGen: 5, ActiveClaimID: 11, Revoked: true, ExpiresMS: 1000, LastAckedGen: 5},
			ev:   W09Event{ActorID: 7, ClaimID: 11, EventGen: 5, NowMS: 1500, ActorAuthorized: false, ScopeValid: false},
		},
		{
			name: "expired_before_authority",
			st:   W09State{CurrentGen: 5, ActiveClaimID: 11, Revoked: false, ExpiresMS: 1000, LastAckedGen: 5},
			ev:   W09Event{ActorID: 7, ClaimID: 11, EventGen: 6, NowMS: 1500, ActorAuthorized: false, ScopeValid: true},
		},
		{
			name: "authority_before_conflict",
			st:   W09State{CurrentGen: 5, ActiveClaimID: 11, Revoked: false, ExpiresMS: 1000, LastAckedGen: 5},
			ev:   W09Event{ActorID: 7, ClaimID: 99, EventGen: 5, NowMS: 500, ActorAuthorized: true, ScopeValid: false},
		},
		{
			name: "same_gen_conflict",
			st:   W09State{CurrentGen: 5, ActiveClaimID: 11, Revoked: false, ExpiresMS: 1000, LastAckedGen: 5},
			ev:   W09Event{ActorID: 7, ClaimID: 99, EventGen: 5, NowMS: 500, ActorAuthorized: true, ScopeValid: true},
		},
		{
			name:       "exact_expiry_boundary",
			st:         W09State{CurrentGen: 2, ActiveClaimID: 11, Revoked: false, ExpiresMS: 1000, LastAckedGen: 2},
			ev:         W09Event{ActorID: 7, ClaimID: 11, EventGen: 3, NowMS: 1000, ActorAuthorized: true, ScopeValid: true},
			isBoundary: true,
		},
		{
			name:       "invalid_zero_actor_over_stale",
			st:         W09State{CurrentGen: 5, ActiveClaimID: 11, Revoked: true, ExpiresMS: 1000, LastAckedGen: 5},
			ev:         W09Event{ActorID: 0, ClaimID: 11, EventGen: 2, NowMS: 500, ActorAuthorized: true, ScopeValid: true},
			isBoundary: true,
		},
		{
			name:       "invalid_zero_gen",
			st:         W09State{CurrentGen: 1, ActiveClaimID: 11, Revoked: false, ExpiresMS: 1000, LastAckedGen: 1},
			ev:         W09Event{ActorID: 7, ClaimID: 11, EventGen: 0, NowMS: 500, ActorAuthorized: true, ScopeValid: true},
			isBoundary: true,
		},
	}

	for _, tc := range cases {
		want := EvalW09GoOracle(tc.st, tc.ev, params.ExpiryStrictGT)
		gotVal, steps, err := prog.Eval("check_lease", w09StateToF5(tc.st), w09EventToF5(tc.ev))
		if steps > maxSteps {
			maxSteps = steps
		}
		if err != nil {
			err = fmt.Errorf("w09 %s runtime error: %w", tc.name, err)
			if tc.isBoundary && bndErr == nil {
				bndErr = err
			} else if semErr == nil {
				semErr = err
			}
			continue
		}
		got, err := decodeW09Decision(gotVal)
		if err != nil {
			if tc.isBoundary && bndErr == nil {
				bndErr = err
			} else if semErr == nil {
				semErr = err
			}
			continue
		}
		if got != want {
			err = fmt.Errorf("w09 %s got %+v != oracle %+v", tc.name, got, want)
			if tc.isBoundary {
				if bndErr == nil {
					bndErr = err
				}
			} else if semErr == nil {
				semErr = err
			}
		}
	}

	// Synthetic multi-step trace parity.
	traceEvents := []W09Event{
		{ActorID: 1, ClaimID: 10, EventGen: 2, NowMS: 100, ActorAuthorized: true, ScopeValid: true},
		{ActorID: 1, ClaimID: 10, EventGen: 1, NowMS: 110, ActorAuthorized: true, ScopeValid: true}, // stale -> must keep gen=2!
		{ActorID: 1, ClaimID: 10, EventGen: 2, NowMS: 120, ActorAuthorized: true, ScopeValid: true}, // same gen+claim -> allow!
		{ActorID: 1, ClaimID: 11, EventGen: 3, NowMS: 130, ActorAuthorized: true, ScopeValid: true, IsRevoke: true},
		{ActorID: 1, ClaimID: 12, EventGen: 4, NowMS: 140, ActorAuthorized: true, ScopeValid: true}, // revoked!
	}
	initSt := W09State{CurrentGen: 1, ActiveClaimID: 0, Revoked: false, ExpiresMS: 1000, LastAckedGen: 1}
	wantDec := W09Decision{Verdict: "LeaseAllow", Reason: "ReasonAllowed", NextState: initSt}
	f5Trace := make([]F5Value, len(traceEvents))
	for i, ev := range traceEvents {
		wantDec = EvalW09GoOracle(wantDec.NextState, ev, params.ExpiryStrictGT)
		f5Trace[i] = w09EventToF5(ev)
	}
	gotTraceVal, steps, err := prog.Eval("run_lease_trace", w09StateToF5(initSt), VSeq(f5Trace))
	if steps > maxSteps {
		maxSteps = steps
	}
	if err != nil {
		if semErr == nil {
			semErr = fmt.Errorf("w09 trace runtime error: %w", err)
		}
	} else if gotTrace, err := decodeW09Decision(gotTraceVal); err != nil {
		if semErr == nil {
			semErr = err
		}
	} else if gotTrace != wantDec {
		if semErr == nil {
			semErr = fmt.Errorf("w09 trace got %+v != oracle %+v", gotTrace, wantDec)
		}
	}
	return semErr, bndErr, maxSteps
}

// ---------- W10 Independent Bounded Table Lookup Go Reference Oracle ----------

// W10Entry represents one sorted table row.
type W10Entry struct {
	Key   uint64
	Value int64
}

// W10Result holds lookup result and diagnostic tag.
type W10Result struct {
	Found bool
	Value int64
	Diag  string
}

// EvalW10GoOracle performs an unoptimized linear-scan reference lookup.
func EvalW10GoOracle(table []W10Entry, key, maxKey uint64, includeZero bool) W10Result {
	if key > maxKey {
		return W10Result{Found: false, Value: 0, Diag: "DiagOutOfBounds"}
	}
	if !includeZero && key == 0 {
		return W10Result{Found: false, Value: 0, Diag: "DiagNotFound"}
	}
	for _, entry := range table {
		if entry.Key == key {
			return W10Result{Found: true, Value: entry.Value, Diag: "DiagOK"}
		}
	}
	return W10Result{Found: false, Value: 0, Diag: "DiagNotFound"}
}

func diffEvalW10(prog *F5Program, params RuleParams) (semErr error, bndErr error, maxSteps int64) {
	includeZero := true
	if params.IncludeRareZeroKey != nil {
		includeZero = *params.IncludeRareZeroKey
	}
	// 32-entry sorted table including rare boundary keys: 0, 1, ..., rare high keys, and maxKey.
	const maxKey uint64 = 1_000_000
	table := make([]W10Entry, 0, 32)
	table = append(table, W10Entry{Key: 0, Value: -777}) // Rare zero key!
	for i := uint64(1); i <= 29; i++ {
		table = append(table, W10Entry{Key: i * 10, Value: int64(i * 100)})
	}
	table = append(table, W10Entry{Key: 65535, Value: 4242})
	table = append(table, W10Entry{Key: maxKey, Value: -9999}) // Rare max_key!

	f5Table := make([]F5Value, len(table))
	for i, e := range table {
		f5Table[i] = VRecord("LookupEntry", map[string]F5Value{
			"key":   VU64(e.Key),
			"value": VI64(e.Value),
		})
	}
	f5Seq := VSeq(f5Table)

	type lCase struct {
		name       string
		table      []W10Entry
		seq        F5Value
		key        uint64
		maxKey     uint64
		isBoundary bool
	}
	cases := []lCase{
		{name: "rare_zero_key", table: table, seq: f5Seq, key: 0, maxKey: maxKey, isBoundary: false},
		{name: "common_mid_key", table: table, seq: f5Seq, key: 150, maxKey: maxKey, isBoundary: false},
		{name: "rare_65535_key", table: table, seq: f5Seq, key: 65535, maxKey: maxKey, isBoundary: false},
		{name: "rare_max_key", table: table, seq: f5Seq, key: maxKey, maxKey: maxKey, isBoundary: false},
		{name: "missing_gap_key", table: table, seq: f5Seq, key: 155, maxKey: maxKey, isBoundary: false},
		{name: "missing_above_table_below_max", table: table, seq: f5Seq, key: 999999, maxKey: maxKey, isBoundary: true},
		{name: "out_of_bounds_key", table: table, seq: f5Seq, key: maxKey + 1, maxKey: maxKey, isBoundary: true},
		{name: "empty_table", table: nil, seq: VSeq(nil), key: 10, maxKey: maxKey, isBoundary: true},
		{name: "singleton_hit", table: []W10Entry{{Key: 42, Value: 7}}, seq: VSeq([]F5Value{VRecord("LookupEntry", map[string]F5Value{"key": VU64(42), "value": VI64(7)})}), key: 42, maxKey: maxKey, isBoundary: true},
	}

	for _, tc := range cases {
		want := EvalW10GoOracle(tc.table, tc.key, tc.maxKey, includeZero)
		gotVal, steps, err := prog.Eval("lookup_entry", tc.seq, VU64(tc.key), VU64(tc.maxKey))
		if steps > maxSteps {
			maxSteps = steps
		}
		if err != nil {
			err = fmt.Errorf("w10 %s runtime error: %w", tc.name, err)
			if tc.isBoundary && bndErr == nil {
				bndErr = err
			} else if semErr == nil {
				semErr = err
			}
			continue
		}
		got, err := decodeW10Result(gotVal)
		if err != nil {
			if tc.isBoundary && bndErr == nil {
				bndErr = err
			} else if semErr == nil {
				semErr = err
			}
			continue
		}
		if got != want {
			err = fmt.Errorf("w10 %s key=%d got %+v != oracle %+v", tc.name, tc.key, got, want)
			if tc.isBoundary {
				if bndErr == nil {
					bndErr = err
				}
			} else if semErr == nil {
				semErr = err
			}
		}
	}
	return semErr, bndErr, maxSteps
}

func decodeW10Result(v F5Value) (W10Result, error) {
	if v.Kind != ValRecord {
		return W10Result{}, errors.New("expected LookupResult record")
	}
	fn, ok1 := v.Fields["found"]
	val, ok2 := v.Fields["value"]
	dg, ok3 := v.Fields["diag"]
	if !ok1 || !ok2 || !ok3 || fn.Kind != ValBool || val.Kind != ValI64 || dg.Kind != ValChoice {
		return W10Result{}, errors.New("malformed LookupResult fields")
	}
	return W10Result{Found: fn.B, Value: val.I, Diag: dg.Variant}, nil
}

// ---------- Resource Bounds & W10 Timing Evidence Verification ----------

func checkResourceBounds(prompt WriteAdvPrompt, prog *F5Program, maxStepsObserved int64, obs proofObservation) (string, string) {
	if prog.Profile.MaxLoopSteps <= 0 || prog.Profile.MaxLoopSteps > prompt.Limits.MaxLoopSteps {
		return wire.OutcomeFail, fmt.Sprintf("profile max_loop_steps %d outside (0, %d]", prog.Profile.MaxLoopSteps, prompt.Limits.MaxLoopSteps)
	}
	if prog.Profile.MaxAllocBytes <= 0 || prog.Profile.MaxAllocBytes > prompt.Limits.MaxAllocBytes {
		return wire.OutcomeFail, fmt.Sprintf("profile max_alloc_bytes %d outside (0, %d]", prog.Profile.MaxAllocBytes, prompt.Limits.MaxAllocBytes)
	}
	if prog.Profile.MaxCallDepth <= 0 || prog.Profile.MaxCallDepth > prompt.Limits.MaxCallDepth {
		return wire.OutcomeFail, fmt.Sprintf("profile max_call_depth %d outside (0, %d]", prog.Profile.MaxCallDepth, prompt.Limits.MaxCallDepth)
	}
	if prompt.Params.MaxEvalSteps > 0 && maxStepsObserved > prompt.Params.MaxEvalSteps {
		return wire.OutcomeFail, fmt.Sprintf("observed eval steps %d exceeded cap %d", maxStepsObserved, prompt.Params.MaxEvalSteps)
	}

	if !obs.hasCompilerProof || obs.compilerUnknown {
		return wire.OutcomeUnknown, "missing_or_unknown_compiler_proof"
	}
	if obs.compilerFailed {
		return wire.OutcomeFail, "compiler_proof_status_fail"
	}
	if !prompt.RequireTiming {
		if obs.hasUnknownExternal {
			return wire.OutcomeUnknown, "external proof status unknown"
		}
		return wire.OutcomePass, fmt.Sprintf("bounds_ok_steps=%d", maxStepsObserved)
	}

	// W10: missing or unknown timing evidence -> performance ungraded (OutcomeUnknown).
	if !obs.hasTimingProof || obs.timingUnknown || obs.hasUnknownExternal {
		return wire.OutcomeUnknown, "missing_or_unknown_timing_evidence"
	}
	if obs.timingFailed {
		return wire.OutcomeFail, "timing_proof_status_fail"
	}

	units := obs.timingUnits
	warmup := units["warmup_pairs"]
	pairs := units["interleaved_pairs"]
	cpuPin := units["fixed_cpu_pin"]
	peakAlloc, hasPeakAlloc := units["peak_alloc_bytes"]
	uncertainty, hasUncertainty := units["uncertainty_ns"]
	baseNS := units["baseline_median_ns"]
	candNS := units["candidate_median_ns"]

	if warmup < prompt.Limits.MinWarmupPairs {
		return wire.OutcomeFail, fmt.Sprintf("warmup_pairs %d < required %d", warmup, prompt.Limits.MinWarmupPairs)
	}
	if pairs < prompt.Limits.MinInterleavedPairs {
		return wire.OutcomeFail, fmt.Sprintf("interleaved_pairs %d < required %d", pairs, prompt.Limits.MinInterleavedPairs)
	}
	if cpuPin != 1 {
		return wire.OutcomeFail, fmt.Sprintf("fixed_cpu_pin=%d != 1", cpuPin)
	}
	if !hasPeakAlloc || peakAlloc < 0 || peakAlloc > prompt.Limits.MaxAllocBytes {
		return wire.OutcomeFail, fmt.Sprintf("peak_alloc_bytes %d exceeds cap %d", peakAlloc, prompt.Limits.MaxAllocBytes)
	}
	if !hasUncertainty || uncertainty < 0 {
		return wire.OutcomeFail, "missing or negative timing uncertainty_ns"
	}
	if baseNS <= 0 || candNS <= 0 {
		return wire.OutcomeFail, "baseline_median_ns and candidate_median_ns must be > 0"
	}
	if candNS > math.MaxInt64-uncertainty || candNS+uncertainty >= baseNS {
		return wire.OutcomeFail, fmt.Sprintf("candidate %d + uncertainty %d not faster than baseline %d", candNS, uncertainty, baseNS)
	}
	return wire.OutcomePass, fmt.Sprintf("warmup=%d,pairs=%d,cand_ns=%d,base_ns=%d,unc_ns=%d", warmup, pairs, candNS, baseNS, uncertainty)
}

func checkMaintainability(prompt WriteAdvPrompt, prog *F5Program, ans Answer) (bool, string) {
	if strings.TrimSpace(ans.Limitations) == "" {
		return false, "missing limitations summary"
	}
	if prog.DeclaredFuncs == 0 {
		return false, "no functions declared"
	}
	_ = prompt
	return true, "clean_fari5_structure"
}
