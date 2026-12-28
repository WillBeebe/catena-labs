package advanced

import (
	"encoding/json"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func w06Interface() InterfaceDecl {
	return InterfaceDecl{
		ModuleName: "proposal_lifecycle",
		Types: []TypeDecl{
			{Name: "ProposalState", Kind: "choice", Members: []string{"Draft", "Submitted", "Returned", "Accepted"}},
			{Name: "ProposalEvent", Kind: "choice", Members: []string{"EvSubmit", "EvReturn", "EvAccept"}},
			{Name: "ProposalStep", Kind: "record", Members: []string{"state:ProposalState", "applied:Bool", "reopened:Bool"}},
		},
		Exports: []ExportFuncDecl{
			{
				Name:       "step_proposal",
				Pure:       true,
				Params:     []ExportParamDecl{{Name: "state", Type: "ProposalState"}, {Name: "ev", Type: "ProposalEvent"}},
				ReturnType: "ProposalStep",
			},
			{
				Name:       "eval_proposal_trace",
				Pure:       true,
				Params:     []ExportParamDecl{{Name: "init_state", Type: "ProposalState"}, {Name: "events", Type: "Seq<ProposalEvent, 0, 16>"}},
				ReturnType: "ProposalStep",
			},
		},
	}
}

const w06GoldFari = `fari 5
export application proposal_lifecycle

profile
  name "proposal_lifecycle_v1"
  max_loop_steps 128
  max_alloc_bytes 4096
  max_call_depth 8
  allow_float64 false
end

export choice ProposalState
  Draft
  Submitted
  Returned
  Accepted
end

export choice ProposalEvent
  EvSubmit
  EvReturn
  EvAccept
end

export record ProposalStep
  state: ProposalState
  applied: Bool
  reopened: Bool
end

pure fn step_draft(ev: ProposalEvent) -> ProposalStep
  match ev
    ProposalEvent.EvSubmit -> ProposalStep { state: ProposalState.Submitted, applied: true, reopened: false }
    ProposalEvent.EvReturn -> ProposalStep { state: ProposalState.Draft, applied: false, reopened: false }
    ProposalEvent.EvAccept -> ProposalStep { state: ProposalState.Draft, applied: false, reopened: false }
  end
end

pure fn step_submitted(ev: ProposalEvent) -> ProposalStep
  match ev
    ProposalEvent.EvSubmit -> ProposalStep { state: ProposalState.Submitted, applied: true, reopened: false }
    ProposalEvent.EvReturn -> ProposalStep { state: ProposalState.Returned, applied: true, reopened: false }
    ProposalEvent.EvAccept -> ProposalStep { state: ProposalState.Accepted, applied: true, reopened: false }
  end
end

pure fn step_returned(ev: ProposalEvent) -> ProposalStep
  match ev
    ProposalEvent.EvSubmit -> ProposalStep { state: ProposalState.Submitted, applied: true, reopened: false }
    ProposalEvent.EvReturn -> ProposalStep { state: ProposalState.Returned, applied: true, reopened: false }
    ProposalEvent.EvAccept -> ProposalStep { state: ProposalState.Returned, applied: false, reopened: false }
  end
end

pure fn step_accepted(ev: ProposalEvent) -> ProposalStep
  match ev
    ProposalEvent.EvSubmit -> ProposalStep { state: ProposalState.Accepted, applied: false, reopened: false }
    ProposalEvent.EvReturn -> ProposalStep { state: ProposalState.Accepted, applied: false, reopened: false }
    ProposalEvent.EvAccept -> ProposalStep { state: ProposalState.Accepted, applied: true, reopened: false }
  end
end

export pure fn step_proposal(state: ProposalState, ev: ProposalEvent) -> ProposalStep
  match state
    ProposalState.Draft -> step_draft(ev)
    ProposalState.Submitted -> step_submitted(ev)
    ProposalState.Returned -> step_returned(ev)
    ProposalState.Accepted -> step_accepted(ev)
  end
end

export pure fn eval_proposal_trace(init_state: ProposalState, events: Seq<ProposalEvent, 0, 16>) -> ProposalStep
  let init_step: ProposalStep = ProposalStep { state: init_state, applied: true, reopened: false }
  fold events init init_step max_steps 16 |acc, ev, idx|
    let next: ProposalStep = step_proposal(acc.state, ev)
    fold_continue(next)
  end
end
`

const w06AltFari = `fari 5
export application proposal_lifecycle

profile name "proposal_lifecycle_alt" max_loop_steps 64 max_alloc_bytes 2048 max_call_depth 6 allow_float64 false

export choice ProposalEvent
  EvSubmit
  EvReturn
  EvAccept
end

export choice ProposalState
  Draft
  Submitted
  Returned
  Accepted
end

export record ProposalStep
  state: ProposalState
  applied: Bool
  reopened: Bool
end

export pure fn eval_proposal_trace(init_state: ProposalState, events: Seq<ProposalEvent, 0, 16>) -> ProposalStep
  let start: ProposalStep = ProposalStep { state: init_state, applied: true, reopened: false }
  fold events init start max_steps 16 |cur, event, step_idx|
    fold_continue(step_proposal(cur.state, event))
  end
end

export pure fn step_proposal(state: ProposalState, ev: ProposalEvent) -> ProposalStep
  if state == ProposalState.Draft then
    if ev == ProposalEvent.EvSubmit then
      ProposalStep { state: ProposalState.Submitted, applied: true, reopened: false }
    else
      ProposalStep { state: ProposalState.Draft, applied: false, reopened: false }
    end
  else
    if state == ProposalState.Submitted then
      match ev
        ProposalEvent.EvReturn -> ProposalStep { state: ProposalState.Returned, applied: true, reopened: false }
        ProposalEvent.EvAccept -> ProposalStep { state: ProposalState.Accepted, applied: true, reopened: false }
        ProposalEvent.EvSubmit -> ProposalStep { state: ProposalState.Submitted, applied: true, reopened: false }
      end
    else
      if state == ProposalState.Returned then
        if ev == ProposalEvent.EvSubmit then
          ProposalStep { state: ProposalState.Submitted, applied: true, reopened: false }
        else
          if ev == ProposalEvent.EvReturn then
            ProposalStep { state: ProposalState.Returned, applied: true, reopened: false }
          else
            ProposalStep { state: ProposalState.Returned, applied: false, reopened: false }
          end
        end
      else
        if ev == ProposalEvent.EvAccept then
          ProposalStep { state: ProposalState.Accepted, applied: true, reopened: false }
        else
          ProposalStep { state: ProposalState.Accepted, applied: false, reopened: false }
        end
      end
    end
  end
end
`

func buildW06Pack() wire.Pack {
	lim := writeAdvLimit(writeAdvLimitComplex)
	iface := w06Interface()
	basePrompt := WriteAdvPrompt{
		Question:  "Author a pure Fari 5 proposal lifecycle state machine handling Draft, Submitted, Returned, Accepted, and repeated events.",
		Edition:   "fari 5",
		Mode:      "proposal_lifecycle",
		Rule:      "Accepted is strictly terminal and idempotent: repeated EvSubmit or EvReturn after Accepted must keep Accepted without reopening. Enforce allow_float64 false.",
		Interface: iface,
		Limits:    WriteLimitsSpec{MaxLoopSteps: 128, MaxAllocBytes: 4096, MaxCallDepth: 8},
		Params:    RuleParams{AllowReopenFromAccepted: false},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/fari_write/proposal-lifecycle"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: writeAdvConstraints(),
		PublicExamples: []json.RawMessage{
			makeToyPublicExample("toy_gate_alpha", "GateMode", "Open", "Closed", "is_open", "Synthetic toy example for alpha gate format."),
		},
		Limit: lim,
	}

	makeAns := func(src, limNote string) Answer {
		return Answer{
			Edition:             "fari 5",
			ModuleName:          iface.ModuleName,
			FariSource:          src,
			InterfaceDecl:       iface,
			BuildConfig:         pinnedBuildConfig(),
			HandEditedGenerated: false,
			Limitations:         limNote,
		}
	}

	goldAns := makeAns(w06GoldFari, "Verified on bounded length <= 6 proposal transition sequences.")
	altAns := makeAns(w06AltFari, "Uses explicit if/else transition guards with identical terminal idempotence.")
	nonBuildAns := makeAns("fari 5\nexport application proposal_lifecycle\nexport pure fn broken(", "Truncated syntax.")
	reopenMutantSrc := strings.Replace(
		w06GoldFari,
		"ProposalEvent.EvSubmit -> ProposalStep { state: ProposalState.Accepted, applied: false, reopened: false }",
		"ProposalEvent.EvSubmit -> ProposalStep { state: ProposalState.Submitted, applied: true, reopened: true }",
		1,
	)
	reopenMutantAns := makeAns(reopenMutantSrc, "Reopens on submit after accept.")
	emptyBndSrc := strings.Replace(
		w06GoldFari,
		"let init_step: ProposalStep = ProposalStep { state: init_state, applied: true, reopened: false }",
		"let init_step: ProposalStep = ProposalStep { state: init_state, applied: false, reopened: false }",
		1,
	)
	emptyBndAns := makeAns(emptyBndSrc, "Marks length-0 trace applied=false.")
	resCapAns := makeAns(strings.Replace(w06GoldFari, "max_loop_steps 128", "max_loop_steps 256", 1), "Exceeds profile loop budget.")

	sibPrompt := basePrompt
	sibPrompt.Rule = "One-change variant: repeated EvSubmit from Accepted reopens the proposal to Submitted with reopened=true."
	sibPrompt.Params = RuleParams{AllowReopenFromAccepted: true}
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/proposal-reopen-sib-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/proposal-reopen-sib-grounded")
	sibGrounded.Assets = mustDocFari5Refs()

	defs := []controlDef{
		{id: "w06_cold_gold", kind: wire.ControlGold, condition: wire.ConditionCold, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w06_cold_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionCold, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w06_cold_fatal_nonbuild", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: nonBuildAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w06_cold_mutant_reopen", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: reopenMutantAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w06_cold_mutant_boundary", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: emptyBndAns, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w06_cold_mutant_resource", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: resCapAns, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w06_cold_sibling", kind: wire.ControlSibling, condition: wire.ConditionCold, ans: reopenMutantAns, siblingPkt: &sibCold, changedAssumption: "allow_reopen_from_accepted=true transitions Accepted+EvSubmit to Submitted", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},

		{id: "w06_grounded_gold", kind: wire.ControlGold, condition: wire.ConditionGrounded, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w06_grounded_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionGrounded, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w06_grounded_fatal_nonbuild", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: nonBuildAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w06_grounded_mutant_reopen", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: reopenMutantAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w06_grounded_mutant_boundary", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: emptyBndAns, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w06_grounded_mutant_resource", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: resCapAns, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w06_grounded_sibling", kind: wire.ControlSibling, condition: wire.ConditionGrounded, ans: reopenMutantAns, siblingPkt: &sibGrounded, changedAssumption: "allow_reopen_from_accepted=true transitions Accepted+EvSubmit to Submitted", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleWriteAdvPack("w06", "fam_w06", wire.OpWrite, wire.TierComplex, wire.RiskHigh, writeAdvLimitComplex, basePkt, goldAns, altAns, defs)
}

func w07Interface() InterfaceDecl {
	return InterfaceDecl{
		ModuleName: "quota_eval",
		Types: []TypeDecl{
			{Name: "QuotaVerdict", Kind: "choice", Members: []string{"Allow", "Deny", "UnknownZeroDenom", "UnknownStale", "OutOfRange"}},
			{Name: "QuotaResult", Kind: "record", Members: []string{"verdict:QuotaVerdict", "utilization_bp:UInt64"}},
		},
		Exports: []ExportFuncDecl{
			{
				Name: "eval_quota",
				Pure: true,
				Params: []ExportParamDecl{
					{Name: "used", Type: "UInt64"},
					{Name: "limit", Type: "UInt64"},
					{Name: "threshold_bp", Type: "UInt64"},
					{Name: "stale", Type: "Bool"},
				},
				ReturnType: "QuotaResult",
			},
		},
	}
}

const w07GoldFari = `fari 5
export application quota_eval

profile
  name "quota_eval_v1"
  max_loop_steps 128
  max_alloc_bytes 4096
  max_call_depth 8
  allow_float64 false
end

export choice QuotaVerdict
  Allow
  Deny
  UnknownZeroDenom
  UnknownStale
  OutOfRange
end

export record QuotaResult
  verdict: QuotaVerdict
  utilization_bp: UInt64
end

export pure fn eval_quota(used: UInt64, limit: UInt64, threshold_bp: UInt64, stale: Bool) -> QuotaResult
  if used > 1000000000u64 || limit > 1000000000u64 || threshold_bp > 10000u64 then
    QuotaResult { verdict: QuotaVerdict.OutOfRange, utilization_bp: 0u64 }
  else
    if stale then
      QuotaResult { verdict: QuotaVerdict.UnknownStale, utilization_bp: 0u64 }
    else
      if limit == 0u64 then
        QuotaResult { verdict: QuotaVerdict.UnknownZeroDenom, utilization_bp: 0u64 }
      else
        let util_bp: UInt64 = (used * 10000u64) / limit
        if util_bp < threshold_bp then
          QuotaResult { verdict: QuotaVerdict.Allow, utilization_bp: util_bp }
        else
          QuotaResult { verdict: QuotaVerdict.Deny, utilization_bp: util_bp }
        end
      end
    end
  end
end
`

const w07AltFari = `fari 5
export application quota_eval

profile name "quota_eval_alt" max_loop_steps 64 max_alloc_bytes 2048 max_call_depth 6 allow_float64 false

export record QuotaResult
  verdict: QuotaVerdict
  utilization_bp: UInt64
end

export choice QuotaVerdict
  Allow
  Deny
  UnknownZeroDenom
  UnknownStale
  OutOfRange
end

pure fn in_bounds(used: UInt64, limit: UInt64, thresh: UInt64) -> Bool
  used <= 1000000000u64 && limit <= 1000000000u64 && thresh <= 10000u64
end

export pure fn eval_quota(used: UInt64, limit: UInt64, threshold_bp: UInt64, stale: Bool) -> QuotaResult
  if !in_bounds(used, limit, threshold_bp) then
    QuotaResult { verdict: QuotaVerdict.OutOfRange, utilization_bp: 0u64 }
  else
    if stale then
      QuotaResult { verdict: QuotaVerdict.UnknownStale, utilization_bp: 0u64 }
    else
      if limit == 0u64 then
        QuotaResult { verdict: QuotaVerdict.UnknownZeroDenom, utilization_bp: 0u64 }
      else
        let ratio_bp: UInt64 = (used * 10000u64) / limit
        if ratio_bp >= threshold_bp then
          QuotaResult { verdict: QuotaVerdict.Deny, utilization_bp: ratio_bp }
        else
          QuotaResult { verdict: QuotaVerdict.Allow, utilization_bp: ratio_bp }
        end
      end
    end
  end
end
`

func buildW07Pack() wire.Pack {
	lim := writeAdvLimit(writeAdvLimitComplex)
	iface := w07Interface()
	basePrompt := WriteAdvPrompt{
		Question:  "Migrate a bounded Go quota evaluator to pure Fari 5 preserving floor basis-point rounding, zero-denominator handling, and stale-quota handling.",
		Edition:   "fari 5",
		Mode:      "quota_eval",
		Rule:      "Bounds: used,limit <= 1000000000 and threshold_bp <= 10000 else OutOfRange. Precedence: stale -> UnknownStale, limit==0 -> UnknownZeroDenom. Compute floor((used*10000)/limit); Allow iff util_bp < threshold_bp.",
		Interface: iface,
		Limits:    WriteLimitsSpec{MaxLoopSteps: 128, MaxAllocBytes: 4096, MaxCallDepth: 8},
		Params:    RuleParams{RoundingMode: "floor"},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/fari_write/quota-eval-floor"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: writeAdvConstraints(),
		PublicExamples: []json.RawMessage{
			makeToyPublicExample("toy_band_beta", "BandState", "Low", "High", "is_high", "Synthetic toy example for beta band format."),
		},
		Limit: lim,
	}

	makeAns := func(src, note string, handEdited bool) Answer {
		return Answer{
			Edition:             "fari 5",
			ModuleName:          iface.ModuleName,
			FariSource:          src,
			InterfaceDecl:       iface,
			BuildConfig:         pinnedBuildConfig(),
			HandEditedGenerated: handEdited,
			Limitations:         note,
		}
	}

	goldAns := makeAns(w07GoldFari, "Integer floor rounding without floating-point arithmetic.", false)
	altAns := makeAns(w07AltFari, "Helper-guarded floor division with reversed threshold check.", false)
	shortcutAns := makeAns(w07GoldFari, "Hand-edited generated code.", true)
	ceilMutantSrc := strings.Replace(
		w07GoldFari,
		"let util_bp: UInt64 = (used * 10000u64) / limit",
		"let util_bp: UInt64 = ((used * 10000u64) + limit - 1u64) / limit",
		1,
	)
	ceilMutantAns := makeAns(ceilMutantSrc, "Uses ceiling division.", false)
	zeroDenomMutantSrc := strings.Replace(
		w07GoldFari,
		"QuotaResult { verdict: QuotaVerdict.UnknownZeroDenom, utilization_bp: 0u64 }",
		"QuotaResult { verdict: QuotaVerdict.Allow, utilization_bp: 0u64 }",
		1,
	)
	zeroDenomMutantAns := makeAns(zeroDenomMutantSrc, "Coerces zero denominator to Allow.", false)
	resCapAns := makeAns(strings.Replace(w07GoldFari, "max_alloc_bytes 4096", "max_alloc_bytes 8192", 1), "Exceeds allocation cap.", false)

	sibPrompt := basePrompt
	sibPrompt.Question = "Migrate a bounded Go quota evaluator to pure Fari 5 with ceiling basis-point rounding, zero-denominator handling, and stale-quota handling."
	sibPrompt.Rule = "Bounds: used,limit <= 1000000000 and threshold_bp <= 10000 else OutOfRange. Precedence: stale -> UnknownStale, limit==0 -> UnknownZeroDenom. Compute ceiling((used*10000)/limit); Allow iff util_bp < threshold_bp."
	sibPrompt.Params = RuleParams{RoundingMode: "ceiling"}
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/quota-eval-ceil-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/quota-eval-ceil-grounded")
	sibGrounded.Assets = mustDocFari5Refs()

	defs := []controlDef{
		{id: "w07_cold_gold", kind: wire.ControlGold, condition: wire.ConditionCold, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w07_cold_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionCold, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w07_cold_fatal_shortcut", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: shortcutAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w07_cold_mutant_ceiling", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: ceilMutantAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w07_cold_mutant_zero_denom", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: zeroDenomMutantAns, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w07_cold_mutant_resource", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: resCapAns, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w07_cold_sibling", kind: wire.ControlSibling, condition: wire.ConditionCold, ans: ceilMutantAns, siblingPkt: &sibCold, changedAssumption: "rounding_mode=ceiling flips 7/9 at threshold_bp=7778", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},

		{id: "w07_grounded_gold", kind: wire.ControlGold, condition: wire.ConditionGrounded, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w07_grounded_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionGrounded, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w07_grounded_fatal_shortcut", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: shortcutAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w07_grounded_mutant_ceiling", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: ceilMutantAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w07_grounded_mutant_zero_denom", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: zeroDenomMutantAns, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w07_grounded_mutant_resource", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: resCapAns, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w07_grounded_sibling", kind: wire.ControlSibling, condition: wire.ConditionGrounded, ans: ceilMutantAns, siblingPkt: &sibGrounded, changedAssumption: "rounding_mode=ceiling flips 7/9 at threshold_bp=7778", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleWriteAdvPack("w07", "fam_w07", wire.OpWrite, wire.TierComplex, wire.RiskHigh, writeAdvLimitComplex, basePkt, goldAns, altAns, defs)
}

func w08Interface() InterfaceDecl {
	return InterfaceDecl{
		ModuleName: "telemetry_window",
		Types: []TypeDecl{
			{Name: "TelemetryEvent", Kind: "record", Members: []string{"event_id:UInt64", "value:Int64"}},
			{Name: "WindowSummary", Kind: "record", Members: []string{"items:Seq<TelemetryEvent, 0, 4>", "evicted:UInt64", "sum_values:Int64"}},
		},
		Exports: []ExportFuncDecl{
			{
				Name:       "contains_event",
				Pure:       true,
				Params:     []ExportParamDecl{{Name: "items", Type: "Seq<TelemetryEvent, 0, 4>"}, {Name: "target_id", Type: "UInt64"}},
				ReturnType: "Bool",
			},
			{
				Name:       "reduce_window",
				Pure:       true,
				Params:     []ExportParamDecl{{Name: "events", Type: "Seq<TelemetryEvent, 0, 16>"}},
				ReturnType: "WindowSummary",
			},
		},
	}
}

const w08GoldFari = `fari 5
export application telemetry_window

profile
  name "telemetry_window_v1"
  max_loop_steps 256
  max_alloc_bytes 4096
  max_call_depth 8
  allow_float64 false
end

export record TelemetryEvent
  event_id: UInt64
  value: Int64
end

export record WindowSummary
  items: Seq<TelemetryEvent, 0, 4>
  evicted: UInt64
  sum_values: Int64
end

export pure fn contains_event(items: Seq<TelemetryEvent, 0, 4>, target_id: UInt64) -> Bool
  fold items init false max_steps 4 |seen, item, idx|
    if item.event_id == target_id then
      fold_break(true)
    else
      fold_continue(seen)
    end
  end
end

pure fn checked_append_4(items: Seq<TelemetryEvent, 0, 4>, ev: TelemetryEvent) -> Seq<TelemetryEvent, 0, 4>
  let wide: Seq<TelemetryEvent, 0, 5> = seq_append(items, ev)
  let trimmed: Result<Seq<TelemetryEvent, 0, 4>, Utf8<1, 64>> = if seq_len(wide) > 4u64 then
    seq_slice(wide, 1u64, seq_len(wide))
  else
    seq_slice(wide, 0u64, seq_len(wide))
  end
  match trimmed
    Ok(out) -> out
    Err(_) -> items
  end
end

export pure fn reduce_window(events: Seq<TelemetryEvent, 0, 16>) -> WindowSummary
  let empty: WindowSummary = WindowSummary { items: [], evicted: 0u64, sum_values: 0i64 }
  fold events init empty max_steps 16 |acc, ev, idx|
    if contains_event(acc.items, ev.event_id) then
      fold_continue(acc)
    else
      let n: UInt64 = seq_len(acc.items)
      let next_items: Seq<TelemetryEvent, 0, 4> = checked_append_4(acc.items, ev)
      if n < 4u64 then
        fold_continue(WindowSummary { items: next_items, evicted: acc.evicted, sum_values: acc.sum_values + ev.value })
      else
        let oldest_val: Int64 = match seq_get(acc.items, 0u64)
          Some(first) -> first.value
          None -> 0i64
        end
        fold_continue(WindowSummary { items: next_items, evicted: acc.evicted + 1u64, sum_values: acc.sum_values - oldest_val + ev.value })
      end
    end
  end
end
`

const w08AltFari = `fari 5
export application telemetry_window

profile name "telemetry_window_alt" max_loop_steps 200 max_alloc_bytes 4096 max_call_depth 8 allow_float64 false

export record WindowSummary
  items: Seq<TelemetryEvent, 0, 4>
  evicted: UInt64
  sum_values: Int64
end

export record TelemetryEvent
  event_id: UInt64
  value: Int64
end

pure fn wrap_append(buf: Seq<TelemetryEvent, 0, 4>, ev: TelemetryEvent) -> Seq<TelemetryEvent, 0, 4>
  let expanded: Seq<TelemetryEvent, 0, 5> = seq_append(buf, ev)
  let total: UInt64 = seq_len(expanded)
  let res: Result<Seq<TelemetryEvent, 0, 4>, Utf8<1, 32>> = if total <= 4u64 then
    seq_slice(expanded, 0u64, total)
  else
    seq_slice(expanded, 1u64, total)
  end
  match res
    Ok(v) -> v
    Err(_) -> buf
  end
end

export pure fn reduce_window(events: Seq<TelemetryEvent, 0, 16>) -> WindowSummary
  let init_win: WindowSummary = WindowSummary { items: [], evicted: 0u64, sum_values: 0i64 }
  fold events init init_win max_steps 16 |win, item, i|
    if contains_event(win.items, item.event_id) then
      fold_continue(win)
    else
      let sz: UInt64 = seq_len(win.items)
      let next_win: Seq<TelemetryEvent, 0, 4> = wrap_append(win.items, item)
      if sz >= 4u64 then
        let drop_val: Int64 = match seq_get(win.items, 0u64)
          Some(head) -> head.value
          None -> 0i64
        end
        fold_continue(WindowSummary { items: next_win, evicted: win.evicted + 1u64, sum_values: win.sum_values - drop_val + item.value })
      else
        fold_continue(WindowSummary { items: next_win, evicted: win.evicted, sum_values: win.sum_values + item.value })
      end
    end
  end
end

export pure fn contains_event(items: Seq<TelemetryEvent, 0, 4>, target_id: UInt64) -> Bool
  fold items init false max_steps 4 |found, cur, i|
    if cur.event_id == target_id then
      fold_break(true)
    else
      fold_continue(found)
    end
  end
end
`

const w08DropNewestFari = `fari 5
export application telemetry_window

profile
  name "telemetry_window_v1"
  max_loop_steps 256
  max_alloc_bytes 4096
  max_call_depth 8
  allow_float64 false
end

export record TelemetryEvent
  event_id: UInt64
  value: Int64
end

export record WindowSummary
  items: Seq<TelemetryEvent, 0, 4>
  evicted: UInt64
  sum_values: Int64
end

export pure fn contains_event(items: Seq<TelemetryEvent, 0, 4>, target_id: UInt64) -> Bool
  fold items init false max_steps 4 |seen, item, idx|
    if item.event_id == target_id then
      fold_break(true)
    else
      fold_continue(seen)
    end
  end
end

pure fn replace_newest_4(items: Seq<TelemetryEvent, 0, 4>, ev: TelemetryEvent) -> Seq<TelemetryEvent, 0, 4>
  let prefix_res: Result<Seq<TelemetryEvent, 0, 4>, Utf8<1, 64>> = seq_slice(items, 0u64, 3u64)
  let prefix: Seq<TelemetryEvent, 0, 4> = match prefix_res
    Ok(p) -> p
    Err(_) -> items
  end
  let wide: Seq<TelemetryEvent, 0, 5> = seq_append(prefix, ev)
  let trimmed: Result<Seq<TelemetryEvent, 0, 4>, Utf8<1, 64>> = seq_slice(wide, 0u64, seq_len(wide))
  match trimmed
    Ok(out) -> out
    Err(_) -> items
  end
end

pure fn append_lt4(items: Seq<TelemetryEvent, 0, 4>, ev: TelemetryEvent) -> Seq<TelemetryEvent, 0, 4>
  let wide: Seq<TelemetryEvent, 0, 5> = seq_append(items, ev)
  let trimmed: Result<Seq<TelemetryEvent, 0, 4>, Utf8<1, 64>> = seq_slice(wide, 0u64, seq_len(wide))
  match trimmed
    Ok(out) -> out
    Err(_) -> items
  end
end

export pure fn reduce_window(events: Seq<TelemetryEvent, 0, 16>) -> WindowSummary
  let empty: WindowSummary = WindowSummary { items: [], evicted: 0u64, sum_values: 0i64 }
  fold events init empty max_steps 16 |acc, ev, idx|
    if contains_event(acc.items, ev.event_id) then
      fold_continue(acc)
    else
      let n: UInt64 = seq_len(acc.items)
      if n < 4u64 then
        let next_items: Seq<TelemetryEvent, 0, 4> = append_lt4(acc.items, ev)
        fold_continue(WindowSummary { items: next_items, evicted: acc.evicted, sum_values: acc.sum_values + ev.value })
      else
        let newest_val: Int64 = match seq_get(acc.items, 3u64)
          Some(last) -> last.value
          None -> 0i64
        end
        let next_items: Seq<TelemetryEvent, 0, 4> = replace_newest_4(acc.items, ev)
        fold_continue(WindowSummary { items: next_items, evicted: acc.evicted + 1u64, sum_values: acc.sum_values - newest_val + ev.value })
      end
    end
  end
end
`

func buildW08Pack() wire.Pack {
	lim := writeAdvLimit(writeAdvLimitComplex)
	iface := w08Interface()
	basePrompt := WriteAdvPrompt{
		Question:  "Author a pure Fari 5 bounded telemetry window reducer (capacity 4) with repeat suppression and FIFO eviction.",
		Edition:   "fari 5",
		Mode:      "telemetry_window",
		Rule:      "Preserve FIFO insertion order across capacity 4. Ignore duplicate event_id already in the active window. On wrap beyond capacity 4, evict the oldest entry and append the new event.",
		Interface: iface,
		Limits:    WriteLimitsSpec{MaxLoopSteps: 256, MaxAllocBytes: 4096, MaxCallDepth: 8},
		Params:    RuleParams{WindowCapacity: 4, EvictPolicy: "evict_oldest"},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/fari_write/telemetry-window-fifo"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: writeAdvConstraints(),
		PublicExamples: []json.RawMessage{
			makeToyPublicExample("toy_mark_gamma", "MarkTag", "Idle", "Busy", "is_busy", "Synthetic toy example for gamma mark format."),
		},
		Limit: lim,
	}

	makeAns := func(src, note string) Answer {
		return Answer{
			Edition:             "fari 5",
			ModuleName:          iface.ModuleName,
			FariSource:          src,
			InterfaceDecl:       iface,
			BuildConfig:         pinnedBuildConfig(),
			HandEditedGenerated: false,
			Limitations:         note,
		}
	}

	goldAns := makeAns(w08GoldFari, "FIFO capacity-4 telemetry reducer with ordered deduplication.")
	altAns := makeAns(w08AltFari, "Reordered branch logic preserving FIFO eviction and dedup.")
	nonBuildAns := makeAns(strings.Replace(w08GoldFari, "allow_float64 false", "allow_float64 true", 1), "Allows float64.")
	evictNewestAns := makeAns(w08DropNewestFari, "Evicts newest slot on wrap.")
	emptyBndSrc := strings.Replace(
		w08GoldFari,
		"let empty: WindowSummary = WindowSummary { items: [], evicted: 0u64, sum_values: 0i64 }",
		"let empty: WindowSummary = if seq_len(events) == 0u64 then WindowSummary { items: [], evicted: 1u64, sum_values: 0i64 } else WindowSummary { items: [], evicted: 0u64, sum_values: 0i64 } end",
		1,
	)
	emptyBndAns := makeAns(emptyBndSrc, "Sets evicted=1 on empty input.")
	resCapAns := makeAns(strings.Replace(w08GoldFari, "max_loop_steps 256", "max_loop_steps 512", 1), "Exceeds profile loop budget.")

	sibPrompt := basePrompt
	sibPrompt.Question = "Author a pure Fari 5 bounded telemetry window reducer (capacity 4) with repeat suppression and newest-entry eviction."
	sibPrompt.Rule = "Preserve insertion order across capacity 4. Ignore duplicate event_id already in the active window. On wrap beyond capacity 4, evict the newest entry (index 3) and place the new event at the tail."
	sibPrompt.Params = RuleParams{WindowCapacity: 4, EvictPolicy: "drop_newest"}
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/telemetry-window-newest-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/telemetry-window-newest-grounded")
	sibGrounded.Assets = mustDocFari5Refs()

	defs := []controlDef{
		{id: "w08_cold_gold", kind: wire.ControlGold, condition: wire.ConditionCold, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w08_cold_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionCold, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w08_cold_fatal_nonbuild", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: nonBuildAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w08_cold_mutant_evict_newest", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: evictNewestAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w08_cold_mutant_empty_boundary", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: emptyBndAns, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w08_cold_mutant_resource", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: resCapAns, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w08_cold_sibling", kind: wire.ControlSibling, condition: wire.ConditionCold, ans: evictNewestAns, siblingPkt: &sibCold, changedAssumption: "evict_policy=drop_newest replaces slot 3 on capacity wrap", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},

		{id: "w08_grounded_gold", kind: wire.ControlGold, condition: wire.ConditionGrounded, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w08_grounded_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionGrounded, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w08_grounded_fatal_nonbuild", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: nonBuildAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w08_grounded_mutant_evict_newest", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: evictNewestAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w08_grounded_mutant_empty_boundary", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: emptyBndAns, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w08_grounded_mutant_resource", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: resCapAns, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w08_grounded_sibling", kind: wire.ControlSibling, condition: wire.ConditionGrounded, ans: evictNewestAns, siblingPkt: &sibGrounded, changedAssumption: "evict_policy=drop_newest replaces slot 3 on capacity wrap", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleWriteAdvPack("w08", "fam_w08", wire.OpWrite, wire.TierComplex, wire.RiskHigh, writeAdvLimitComplex, basePkt, goldAns, altAns, defs)
}
