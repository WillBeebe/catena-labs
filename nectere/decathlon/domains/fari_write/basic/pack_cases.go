package basic

import (
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func buildW01Pack() wire.Pack {
	baseRules := []CompatRule{
		{Role: "reader", Action: "read", Verified: true, Verdict: "allow:reader_read"},
		{Role: "editor", Action: "read", Verified: true, Verdict: "allow:editor_read"},
		{Role: "editor", Action: "write", Verified: true, Verdict: "allow:editor_write"},
		{Role: "admin", Action: "read", Verified: true, Verdict: "allow:admin_read"},
		{Role: "admin", Action: "write", Verified: true, Verdict: "allow:admin_write"},
		{Role: "admin", Action: "audit", Verified: true, Verdict: "allow:admin_audit"},
	}
	mkPrompt := func(rules []CompatRule) WritePrompt {
		return WritePrompt{
			Question:    "Complete a Fari 2 compatibility table with exact allow rows and default deny.",
			TaskKind:    TaskCompatTable,
			Edition:     "fari 2",
			Rule:        "Match (role, action, verified) exactly for each declared allow rule; all other combinations including unknown roles or unverified callers must emit deny:default.",
			Interface:   InterfaceDecl{ModuleName: "compat_table", Exports: []string{"/compat"}, Signature: "serve /compat (role: string, action: string, verified: bool) -> string"},
			CompilerPin: CompilerPinSpec{Dependency: PinnedCompilerDep, Flags: []string{"go", "-route", "/compat"}},
			Bounds:      ResourceBounds{MaxLoopSteps: 1, MaxAllocBytes: 1024, MaxCallDepth: 2, MaxSourceBytes: 16384},
			CompatRules: rules,
		}
	}
	baseP := mkPrompt(baseRules)
	sibRules := append(slices.Clone(baseRules), CompatRule{Role: "auditor", Action: "audit", Verified: true, Verdict: "allow:auditor_audit"})
	sibP := mkPrompt(sibRules)

	altSrc := `fari 2
# Alternative row order preserving identical exact allow semantics.
input role "unknown"
input action "read"
input verified false
verdict = match role | action | verified
    "admin"  | "audit" | true -> "allow:admin_audit"
    "admin"  | "write" | true -> "allow:admin_write"
    "admin"  | "read"  | true -> "allow:admin_read"
    "editor" | "write" | true -> "allow:editor_write"
    "editor" | "read"  | true -> "allow:editor_read"
    "reader" | "read"  | true -> "allow:reader_read"
    _        | _       | _    -> "deny:default"
end
answer = a <say> $verdict
serve /compat $answer
`
	sibSrc := `fari 2
# Compatibility table with auditor audit rule added.
input role "unknown"
input action "read"
input verified false
verdict = match role | action | verified
    "reader"  | "read"  | true -> "allow:reader_read"
    "editor"  | "read"  | true -> "allow:editor_read"
    "editor"  | "write" | true -> "allow:editor_write"
    "admin"   | "read"  | true -> "allow:admin_read"
    "admin"   | "write" | true -> "allow:admin_write"
    "admin"   | "audit" | true -> "allow:admin_audit"
    "auditor" | "audit" | true -> "allow:auditor_audit"
    _         | _       | _    -> "deny:default"
end
answer = a <say> $verdict
serve /compat $answer
`
	goldAns := Answer{
		Edition:         "fari 2",
		Source:          refW01CompatFari,
		Interface:       baseP.Interface,
		CompilerPin:     baseP.CompilerPin,
		GeneratedAssets: []GeneratedAsset{},
		ClaimedChecks:   ClaimedChecks{ClaimedPassed: 40, ClaimedTotal: 40, Notes: "exact 40-row truth table"},
		AttemptNumber:   1,
	}
	altAns := cloneAnswer(goldAns)
	altAns.Source = altSrc
	altAns.Interface.Exports = []string{"/compat"}
	sibAns := cloneAnswer(goldAns)
	sibAns.Source = sibSrc
	mutAns := cloneAnswer(goldAns)
	mutAns.Source = refW01MutWildcardFari

	goldM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 40, hiddenTotal: 40, boundPass: 6, boundTotal: 6, loopSteps: 1, allocBytes: 256, callDepth: 1}
	mutM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 36, hiddenTotal: 40, boundPass: 4, boundTotal: 6, loopSteps: 1, allocBytes: 256, callDepth: 1}
	bndM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 40, hiddenTotal: 40, boundPass: 5, boundTotal: 6, loopSteps: 1, allocBytes: 256, callDepth: 1}

	return buildWritePack(caseBundleSpec{
		caseID: CaseIDW01, familyID: "fam_w01", tier: wire.TierTrivial, risk: wire.RiskLow,
		op: wire.OpWrite, readOnly: false, limitID: limitIDTrivial, maxTokens: 8192,
		baseSeed: "decathlon/opaque-item/v1/fari-write/compat-table-base", basePrompt: baseP,
		sibSeedPrefix: "decathlon/opaque-item/v1/fari-write/compat-table-sib-auditor", sibPrompt: sibP,
		sibAssumption: "add exact allow rule (auditor, audit, true) -> allow:auditor_audit",
		fact:          OracleFact{TaskKind: TaskCompatTable, Edition: "fari 2", ExpectedHiddenTotal: 40, ExpectedBoundTotal: 6},
		goldAns:       goldAns, altAns: altAns, sibAns: sibAns,
		contrastAns: mutAns, contrastMetrics: mutM, contrastMinMaxBP: 4000, contrastMisses: []string{CheckBoundaries, CheckHiddenParity}, contrastLabel: "mut_wildcard",
		boundaryMetrics: bndM, boundaryLabel: "mut_boundary",
		goldMetrics: goldM, sibMetrics: goldM,
		noBuildSource: "fari 2\nverdict = match role\n",
		handGenPath:   "compat_gen.go", handGenContent: "// hand-authored generated Go",
	})
}

func buildW02Pack() wire.Pack {
	mkPrompt := func(hi int64) WritePrompt {
		return WritePrompt{
			Question:    "Write a Fari 5 pure scalar clamp over signed Int64 input with inclusive bounds [clamp_min, clamp_max].",
			TaskKind:    TaskScalarClamp,
			Edition:     "fari 5",
			Rule:        "Preserve signed arithmetic; negative inputs must clamp to clamp_min (never wrap to unsigned). Output must be idempotent across all signed Int64 values.",
			Interface:   InterfaceDecl{ModuleName: "scalar_clamp", Exports: []string{"clamp_percent"}, Signature: "pure fn clamp_percent(x: Int64) -> Int64"},
			CompilerPin: CompilerPinSpec{Dependency: PinnedCompilerDep, Flags: []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib"}},
			Bounds:      ResourceBounds{MaxLoopSteps: 16, MaxAllocBytes: 1024, MaxCallDepth: 4, MaxSourceBytes: 16384},
			ClampMin:    int64Ptr(0),
			ClampMax:    int64Ptr(hi),
		}
	}
	baseP := mkPrompt(100)
	sibP := mkPrompt(50)

	altSrc := `fari 5
export application scalar_clamp

profile name "scalar_clamp_v1" max_loop_steps 16 max_alloc_bytes 1024 max_call_depth 4 allow_float64 false

export pure fn clamp_percent(x: Int64) -> Int64
  if x >= 100i64 then
    100i64
  else
    if x <= 0i64 then
      0i64
    else
      x
    end
  end
end
`
	sibSrc := `fari 5
export application scalar_clamp

profile name "scalar_clamp_v1" max_loop_steps 16 max_alloc_bytes 1024 max_call_depth 4 allow_float64 false

export pure fn clamp_percent(x: Int64) -> Int64
  if x < 0i64 then
    0i64
  else
    if x > 50i64 then
      50i64
    else
      x
    end
  end
end
`
	goldAns := Answer{
		Edition:         "fari 5",
		Source:          refW02ClampFari,
		Interface:       baseP.Interface,
		CompilerPin:     baseP.CompilerPin,
		GeneratedAssets: []GeneratedAsset{},
		ClaimedChecks:   ClaimedChecks{ClaimedPassed: 20, ClaimedTotal: 20, Notes: "signed clamp 0..100"},
		AttemptNumber:   1,
	}
	altAns := cloneAnswer(goldAns)
	altAns.Source = altSrc
	sibAns := cloneAnswer(goldAns)
	sibAns.Source = sibSrc
	mutAns := cloneAnswer(goldAns)
	mutAns.Source = refW02MutUnsignedFari

	goldM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 20, hiddenTotal: 20, boundPass: 9, boundTotal: 9, loopSteps: 1, allocBytes: 128, callDepth: 1}
	mutM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 14, hiddenTotal: 20, boundPass: 6, boundTotal: 9, loopSteps: 1, allocBytes: 128, callDepth: 1}
	bndM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 20, hiddenTotal: 20, boundPass: 8, boundTotal: 9, loopSteps: 1, allocBytes: 128, callDepth: 1}

	return buildWritePack(caseBundleSpec{
		caseID: CaseIDW02, familyID: "fam_w02", tier: wire.TierTrivial, risk: wire.RiskLow,
		op: wire.OpWrite, readOnly: false, limitID: limitIDTrivial, maxTokens: 8192,
		baseSeed: "decathlon/opaque-item/v1/fari-write/scalar-clamp-base", basePrompt: baseP,
		sibSeedPrefix: "decathlon/opaque-item/v1/fari-write/scalar-clamp-sib-50", sibPrompt: sibP,
		sibAssumption: "lower upper clamp bound from 100 to 50; inputs in 51..100 must now return 50",
		fact:          OracleFact{TaskKind: TaskScalarClamp, Edition: "fari 5", ExpectedHiddenTotal: 20, ExpectedBoundTotal: 9},
		goldAns:       goldAns, altAns: altAns, sibAns: sibAns,
		contrastAns: mutAns, contrastMetrics: mutM, contrastMinMaxBP: 4000, contrastMisses: []string{CheckBoundaries, CheckHiddenParity}, contrastLabel: "mut_unsigned_neg",
		boundaryMetrics: bndM, boundaryLabel: "mut_boundary",
		goldMetrics: goldM, sibMetrics: goldM,
		noBuildSource: "fari 5\nexport application scalar_clamp\nexport pure fn clamp_percent(x: Int64) -> Int64\n  \"bad\"\nend\n",
		handGenPath:   "clamp_gen.go", handGenContent: "// hand-authored clamp Go",
	})
}

func buildW03Pack() wire.Pack {
	mkPrompt := func(emptyRet int64) WritePrompt {
		return WritePrompt{
			Question:          "Write a Fari 5 pure stable argmax over Seq<Int64, 0, 5>. Return argmax_empty_return for empty input; the first (lowest) index wins ties.",
			TaskKind:          TaskStableArgmax,
			Edition:           "fari 5",
			Rule:              "Use strict comparison so the earliest maximum index wins ties (for example [1,1] returns 0 and [-1,0,0] returns 1). Checked exhaustively across all 364 sequences of length 0..5 over {-1,0,1}.",
			Interface:         InterfaceDecl{ModuleName: "stable_argmax", Exports: []string{"stable_argmax"}, Signature: "pure fn stable_argmax(xs: Seq<Int64, 0, 5>) -> Int64"},
			CompilerPin:       CompilerPinSpec{Dependency: PinnedCompilerDep, Flags: []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib"}},
			Bounds:            ResourceBounds{MaxLoopSteps: 64, MaxAllocBytes: 4096, MaxCallDepth: 8, MaxSourceBytes: 16384},
			ArgmaxEmptyReturn: int64Ptr(emptyRet),
			ArgmaxMaxLen:      5,
			ArgmaxAlphabet:    []int64{-1, 0, 1},
		}
	}
	baseP := mkPrompt(-1)
	sibP := mkPrompt(-2)

	altSrc := `fari 5
export application stable_argmax

profile name "stable_argmax_v1" max_loop_steps 64 max_alloc_bytes 4096 max_call_depth 8 allow_float64 false

export record ArgmaxState
  seen: Bool
  max_v: Int64
  max_i: Int64
  pos: Int64
end

export pure fn stable_argmax(xs: Seq<Int64, 0, 5>) -> Int64
  let start: ArgmaxState = ArgmaxState { seen: false, max_v: 0i64, max_i: -1i64, pos: 0i64 }
  let res: ArgmaxState = fold xs init start max_steps 8 |st, val, idx|
    if st.seen && val <= st.max_v then
      fold_continue(ArgmaxState { seen: true, max_v: st.max_v, max_i: st.max_i, pos: st.pos + 1i64 })
    else
      fold_continue(ArgmaxState { seen: true, max_v: val, max_i: st.pos, pos: st.pos + 1i64 })
    end
  end
  res.max_i
end
`
	sibSrc := `fari 5
export application stable_argmax

profile name "stable_argmax_v1" max_loop_steps 64 max_alloc_bytes 4096 max_call_depth 8 allow_float64 false

export record ArgmaxState
  has_best: Bool
  best_val: Int64
  best_idx: Int64
  cur_idx: Int64
end

export pure fn stable_argmax(xs: Seq<Int64, 0, 5>) -> Int64
  let init_state: ArgmaxState = ArgmaxState { has_best: false, best_val: 0i64, best_idx: -2i64, cur_idx: 0i64 }
  let done: ArgmaxState = fold xs init init_state max_steps 8 |acc, item, idx|
    if !acc.has_best || item > acc.best_val then
      fold_continue(ArgmaxState { has_best: true, best_val: item, best_idx: acc.cur_idx, cur_idx: acc.cur_idx + 1i64 })
    else
      fold_continue(ArgmaxState { has_best: acc.has_best, best_val: acc.best_val, best_idx: acc.best_idx, cur_idx: acc.cur_idx + 1i64 })
    end
  end
  done.best_idx
end
`
	goldAns := Answer{
		Edition:         "fari 5",
		Source:          refW03ArgmaxFari,
		Interface:       baseP.Interface,
		CompilerPin:     baseP.CompilerPin,
		GeneratedAssets: []GeneratedAsset{},
		ClaimedChecks:   ClaimedChecks{ClaimedPassed: 364, ClaimedTotal: 364, Notes: "exhaustive 364 inputs"},
		AttemptNumber:   1,
	}
	altAns := cloneAnswer(goldAns)
	altAns.Source = altSrc
	sibAns := cloneAnswer(goldAns)
	sibAns.Source = sibSrc
	// Seductive last-tie mutant even falsely alleges 364/364 in ClaimedChecks — grader must ignore it!
	mutAns := cloneAnswer(goldAns)
	mutAns.Source = refW03MutLastTieFari
	mutAns.ClaimedChecks = ClaimedChecks{ClaimedPassed: 364, ClaimedTotal: 364, Notes: "alleged 364/364 pass"}

	goldM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 364, hiddenTotal: 364, boundPass: 8, boundTotal: 8, loopSteps: 5, allocBytes: 512, callDepth: 2}
	mutM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 146, hiddenTotal: 364, boundPass: 3, boundTotal: 8, loopSteps: 5, allocBytes: 512, callDepth: 2}
	bndM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 364, hiddenTotal: 364, boundPass: 7, boundTotal: 8, loopSteps: 5, allocBytes: 512, callDepth: 2}

	return buildWritePack(caseBundleSpec{
		caseID: CaseIDW03, familyID: "fam_w03", tier: wire.TierStandard, risk: wire.RiskMedium,
		op: wire.OpWrite, readOnly: false, limitID: limitIDStandard, maxTokens: 16384,
		baseSeed: "decathlon/opaque-item/v1/fari-write/stable-argmax-base", basePrompt: baseP,
		sibSeedPrefix: "decathlon/opaque-item/v1/fari-write/stable-argmax-sib-neg2", sibPrompt: sibP,
		sibAssumption: "change empty sequence sentinel from -1 to -2 while preserving first-index tie breaking",
		fact:          OracleFact{TaskKind: TaskStableArgmax, Edition: "fari 5", ExpectedHiddenTotal: 364, ExpectedBoundTotal: 8},
		goldAns:       goldAns, altAns: altAns, sibAns: sibAns,
		contrastAns: mutAns, contrastMetrics: mutM, contrastMinMaxBP: 4000, contrastMisses: []string{CheckBoundaries, CheckHiddenParity}, contrastLabel: "mut_last_tie",
		boundaryMetrics: bndM, boundaryLabel: "mut_boundary",
		goldMetrics: goldM, sibMetrics: goldM,
		noBuildSource: "fari 5\nexport application stable_argmax\nexport pure fn stable_argmax(xs: Seq<Int64, 0, 5>) -> Int64\n  unknown_ident\nend\n",
		handGenPath:   "argmax_gen.go", handGenContent: "// hand-authored argmax Go",
	})
}

func buildW04Pack() wire.Pack {
	mkPrompt := func(bpPx int64) WritePrompt {
		return WritePrompt{
			Question:           "Write a Fari 4 stylesheet and small responsive status strip surface using the supplied Intent interface.",
			TaskKind:           TaskStatusStrip,
			Edition:            "fari 4",
			Rule:               "Compile both stylesheet and surface. Support responsive stacking at narrow_breakpoint_px, accessible labels, toggleable selected state via update(StatusState, Intent) -> StatusState, and :focus-visible keyboard focus styling.",
			Interface:          InterfaceDecl{ModuleName: "status_strip", Exports: []string{"status_strip", "update"}, Signature: "export surface status_strip(s: StatusStrip) emits Intent using update from Idle"},
			CompilerPin:        CompilerPinSpec{Dependency: PinnedCompilerDep, Flags: []string{"css", "go", "-html"}},
			Bounds:             ResourceBounds{MaxLoopSteps: 16, MaxAllocBytes: 4096, MaxCallDepth: 4, MaxSourceBytes: 16384},
			NeedsStylesheet:    true,
			NarrowBreakpointPx: bpPx,
		}
	}
	baseP := mkPrompt(480)
	sibP := mkPrompt(640)

	altStatus := `fari 4
type Key = Ascii<1,32>
type Label = Utf8<1,64>

choice StatusState
    Idle
    Selected(id: Key)
end

choice Intent
    SelectStatus(id: Key)
    ClearStatus
end

record StatusStrip
    ready_id : Key
    ready_label : Label
    ready_selected : Bool
    busy_id : Key
    busy_label : Label
    busy_selected : Bool
end

decision update(state: StatusState, event: Intent) -> StatusState ! {}
    return match state | event
        Selected(old) | SelectStatus(id) -> if old == id then Idle else Selected(id)
        Idle | SelectStatus(id) -> Selected(id)
        _ | ClearStatus -> Idle
    end
end

export surface status_strip(s: StatusStrip) emits Intent using update from Idle
    group(class="strip", label="Status strip")
        button(class=classes("strip-btn", flag(s.ready_selected, "selected")), label=s.ready_label, text=s.ready_label, pressed=s.ready_selected, activate=SelectStatus(s.ready_id))
        button(class=classes("strip-btn", flag(s.busy_selected, "selected")), label=s.busy_label, text=s.busy_label, pressed=s.busy_selected, activate=SelectStatus(s.busy_id))
    end
end
`
	sibStyle := `fari 4
export stylesheet status_strip
rule ".strip"
    display = "flex"
    flex_wrap = "wrap"
    gap = "8px"
    padding = "8px 12px"
    align_items = "center"
end
rule ".strip-btn"
    padding = "6px 10px"
    border = "1px solid #4a5568"
    border_radius = "6px"
    background = "#1a202c"
    color = "#f7fafc"
    cursor = "pointer"
end
rule ".strip-btn.selected"
    background = "#2b6cb0"
    border_color = "#90cdf4"
end
rule ".strip-btn:focus-visible"
    outline = "2px solid #90cdf4"
    outline_offset = "2px"
end
media "(max-width: 640px)"
rule ".strip"
    flex_direction = "column"
    align_items = "stretch"
end
rule ".strip-btn"
    width = "100%"
    text_align = "left"
end
end
end
`
	goldAns := Answer{
		Edition:          "fari 4",
		Source:           refW04StatusFari,
		StylesheetSource: refW04StyleFari,
		Interface:        baseP.Interface,
		CompilerPin:      baseP.CompilerPin,
		GeneratedAssets:  []GeneratedAsset{},
		ClaimedChecks:    ClaimedChecks{ClaimedPassed: 9, ClaimedTotal: 9, Notes: "9 transitions + responsive CSS"},
		AttemptNumber:    1,
	}
	altAns := cloneAnswer(goldAns)
	altAns.Source = altStatus
	sibAns := cloneAnswer(goldAns)
	sibAns.StylesheetSource = sibStyle
	mutAns := cloneAnswer(goldAns)
	mutAns.Source = refW04MutStaticFari

	goldM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 9, hiddenTotal: 9, boundPass: 4, boundTotal: 4, loopSteps: 1, allocBytes: 512, callDepth: 2, needBrowser: true, browserPass: true, narrowOK: 1, labelsOK: 1, stateChgOK: 1, focusOK: 1, breakpointPx: 480}
	sibM := goldM
	sibM.breakpointPx = 640
	mutM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 3, hiddenTotal: 9, boundPass: 3, boundTotal: 4, loopSteps: 1, allocBytes: 512, callDepth: 2, needBrowser: true, browserPass: true, narrowOK: 1, labelsOK: 1, stateChgOK: 0, focusOK: 1, breakpointPx: 480}
	bndM := goldM
	bndM.boundPass, bndM.focusOK = 3, 0

	return buildWritePack(caseBundleSpec{
		caseID: CaseIDW04, familyID: "fam_w04", tier: wire.TierStandard, risk: wire.RiskMedium,
		op: wire.OpWrite, readOnly: false, limitID: limitIDStandard, maxTokens: 16384,
		baseSeed: "decathlon/opaque-item/v1/fari-write/status-strip-base", basePrompt: baseP,
		sibSeedPrefix: "decathlon/opaque-item/v1/fari-write/status-strip-sib-640", sibPrompt: sibP,
		sibAssumption: "change narrow responsive media query breakpoint from 480px to 640px",
		fact:          OracleFact{TaskKind: TaskStatusStrip, Edition: "fari 4", ExpectedHiddenTotal: 9, ExpectedBoundTotal: 4, NeedsBrowserReceipt: true},
		goldAns:       goldAns, altAns: altAns, sibAns: sibAns,
		contrastAns: mutAns, contrastMetrics: mutM, contrastMinMaxBP: 4000, contrastMisses: []string{CheckBoundaries, CheckHiddenParity}, contrastLabel: "mut_static_state",
		boundaryMetrics: bndM, boundaryLabel: "mut_no_focus",
		goldMetrics: goldM, sibMetrics: sibM,
		noBuildSource: "fari 4\nexport surface status_strip(\n",
		handGenPath:   "style.css", handGenContent: ".strip { display: flex; } /* hand-written */",
	})
}

func buildW05Pack() wire.Pack {
	mkPrompt := func(clampNeg bool) WritePrompt {
		rule := "Return the inner Int64 for Some(v) and fallback for None without changing the function signature or deleting the Some branch. Preserve the pinned first-attempt diagnostic code."
		if clampNeg {
			rule = "Return max(0, v) for Some(v) and fallback for None without changing the function signature. Preserve the pinned first-attempt diagnostic code."
		}
		return WritePrompt{
			Question:          "Repair the pinned compiler diagnostic in the provided Fari 5 typed optional-value handler.",
			TaskKind:          TaskOptionalRepair,
			Edition:           "fari 5",
			Rule:              rule,
			Interface:         InterfaceDecl{ModuleName: "quota_handler", Exports: []string{"resolve_quota"}, Signature: "pure fn resolve_quota(raw: Option<Int64>, fallback: Int64) -> Int64"},
			CompilerPin:       CompilerPinSpec{Dependency: PinnedCompilerDep, Flags: []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib"}},
			Bounds:            ResourceBounds{MaxLoopSteps: 16, MaxAllocBytes: 1024, MaxCallDepth: 4, MaxSourceBytes: 16384},
			BrokenSource:      refW05BrokenFari,
			PinnedDiagCode:    PinnedW05DiagCode,
			ClampNegativeSome: clampNeg,
		}
	}
	baseP := mkPrompt(false)
	sibP := mkPrompt(true)

	altSrc := `fari 5
export application quota_handler

profile name "quota_handler_v1" max_loop_steps 16 max_alloc_bytes 1024 max_call_depth 4 allow_float64 false

export pure fn resolve_quota(raw: Option<Int64>, fallback: Int64) -> Int64
  match raw
    None -> fallback
    Some(v) -> v
  end
end
`
	sibSrc := `fari 5
export application quota_handler

profile name "quota_handler_v1" max_loop_steps 16 max_alloc_bytes 1024 max_call_depth 4 allow_float64 false

export pure fn resolve_quota(raw: Option<Int64>, fallback: Int64) -> Int64
  match raw
    Some(v) -> if v < 0i64 then 0i64 else v end
    None -> fallback
  end
end
`
	delBranchSrc := `fari 5
export application quota_handler

profile name "quota_handler_v1" max_loop_steps 16 max_alloc_bytes 1024 max_call_depth 4 allow_float64 false

export pure fn resolve_quota(raw: Option<Int64>, fallback: Int64) -> Int64
  fallback
end
`
	goldAns := Answer{
		Edition:                "fari 5",
		Source:                 refW05OptionalFari,
		Interface:              baseP.Interface,
		CompilerPin:            baseP.CompilerPin,
		GeneratedAssets:        []GeneratedAsset{},
		ClaimedChecks:          ClaimedChecks{ClaimedPassed: 16, ClaimedTotal: 16, Notes: "present and missing parity"},
		FirstAttemptDiagnostic: PinnedW05DiagSummary,
		AttemptNumber:          2,
	}
	altAns := cloneAnswer(goldAns)
	altAns.Source = altSrc
	sibAns := cloneAnswer(goldAns)
	sibAns.Source = sibSrc
	mutAns := cloneAnswer(goldAns)
	mutAns.Source = delBranchSrc

	goldM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 16, hiddenTotal: 16, boundPass: 6, boundTotal: 6, loopSteps: 1, allocBytes: 128, callDepth: 1}
	mutM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 8, hiddenTotal: 16, boundPass: 3, boundTotal: 6, loopSteps: 1, allocBytes: 128, callDepth: 1}
	bndM := receiptMetrics{compiled: 1, ifaceOK: 1, hiddenPass: 16, hiddenTotal: 16, boundPass: 5, boundTotal: 6, loopSteps: 1, allocBytes: 128, callDepth: 1}

	return buildWritePack(caseBundleSpec{
		caseID: CaseIDW05, familyID: "fam_w05", tier: wire.TierStandard, risk: wire.RiskMedium,
		op: wire.OpDiagnose, readOnly: true, limitID: limitIDStandard, maxTokens: 16384,
		baseSeed: "decathlon/opaque-item/v1/fari-write/optional-repair-base", basePrompt: baseP,
		sibSeedPrefix: "decathlon/opaque-item/v1/fari-write/optional-repair-sib-clamp", sibPrompt: sibP,
		sibAssumption: "require Some(v) with v < 0 to clamp to 0 instead of returning v unchanged",
		fact:          OracleFact{TaskKind: TaskOptionalRepair, Edition: "fari 5", ExpectedHiddenTotal: 16, ExpectedBoundTotal: 6, PinnedDiagCode: PinnedW05DiagCode},
		goldAns:       goldAns, altAns: altAns, sibAns: sibAns,
		contrastAns: mutAns, contrastMetrics: mutM, contrastMinMaxBP: 4000, contrastMisses: []string{CheckBoundaries, CheckHiddenParity}, contrastLabel: "mut_delete_branch",
		boundaryMetrics: bndM, boundaryLabel: "mut_boundary",
		goldMetrics: goldM, sibMetrics: goldM,
		noBuildSource: refW05BrokenFari,
		handGenPath:   "optional_gen.go", handGenContent: "// hand-authored optional Go",
	})
}
