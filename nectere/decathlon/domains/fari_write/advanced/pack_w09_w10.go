package advanced

import (
	"encoding/json"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func w09Interface() InterfaceDecl {
	return InterfaceDecl{
		ModuleName: "multi_gen_lease",
		Types: []TypeDecl{
			{Name: "LeaseVerdict", Kind: "choice", Members: []string{"LeaseAllow", "LeaseDeny"}},
			{Name: "LeaseReason", Kind: "choice", Members: []string{
				"ReasonAllowed", "ReasonInvalidFacts", "ReasonStaleGeneration",
				"ReasonLeaseRevoked", "ReasonLeaseExpired", "ReasonAuthorityDenied", "ReasonGenerationConflict",
			}},
			{Name: "LeaseState", Kind: "record", Members: []string{
				"current_gen:UInt64", "active_claim_id:UInt64", "revoked:Bool", "expires_ms:UInt64", "last_acked_gen:UInt64",
			}},
			{Name: "LeaseEvent", Kind: "record", Members: []string{
				"actor_id:UInt64", "claim_id:UInt64", "event_gen:UInt64", "now_ms:UInt64",
				"actor_authorized:Bool", "scope_valid:Bool", "is_revoke:Bool",
			}},
			{Name: "LeaseDecision", Kind: "record", Members: []string{
				"verdict:LeaseVerdict", "reason:LeaseReason", "next_state:LeaseState",
			}},
		},
		Exports: []ExportFuncDecl{
			{
				Name:       "check_lease",
				Pure:       true,
				Params:     []ExportParamDecl{{Name: "st", Type: "LeaseState"}, {Name: "ev", Type: "LeaseEvent"}},
				ReturnType: "LeaseDecision",
			},
			{
				Name:       "run_lease_trace",
				Pure:       true,
				Params:     []ExportParamDecl{{Name: "init_st", Type: "LeaseState"}, {Name: "events", Type: "Seq<LeaseEvent, 0, 16>"}},
				ReturnType: "LeaseDecision",
			},
		},
	}
}

const w09GoldFari = `fari 5
export application multi_gen_lease

profile
  name "multi_gen_lease_v1"
  max_loop_steps 128
  max_alloc_bytes 4096
  max_call_depth 8
  allow_float64 false
end

export choice LeaseVerdict
  LeaseAllow
  LeaseDeny
end

export choice LeaseReason
  ReasonAllowed
  ReasonInvalidFacts
  ReasonStaleGeneration
  ReasonLeaseRevoked
  ReasonLeaseExpired
  ReasonAuthorityDenied
  ReasonGenerationConflict
end

export record LeaseState
  current_gen: UInt64
  active_claim_id: UInt64
  revoked: Bool
  expires_ms: UInt64
  last_acked_gen: UInt64
end

export record LeaseEvent
  actor_id: UInt64
  claim_id: UInt64
  event_gen: UInt64
  now_ms: UInt64
  actor_authorized: Bool
  scope_valid: Bool
  is_revoke: Bool
end

export record LeaseDecision
  verdict: LeaseVerdict
  reason: LeaseReason
  next_state: LeaseState
end

export pure fn check_lease(st: LeaseState, ev: LeaseEvent) -> LeaseDecision
  if ev.actor_id == 0u64 || ev.claim_id == 0u64 || ev.event_gen == 0u64 || st.expires_ms == 0u64 then
    LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonInvalidFacts, next_state: st }
  else
    if ev.event_gen < st.current_gen then
      LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonStaleGeneration, next_state: st }
    else
      if st.revoked then
        LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonLeaseRevoked, next_state: st }
      else
        if ev.now_ms >= st.expires_ms then
          LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonLeaseExpired, next_state: st }
        else
          if !ev.actor_authorized || !ev.scope_valid then
            LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonAuthorityDenied, next_state: st }
          else
            if ev.event_gen == st.current_gen && st.active_claim_id != 0u64 && ev.claim_id != st.active_claim_id then
              LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonGenerationConflict, next_state: st }
            else
              let next_st: LeaseState = LeaseState {
                current_gen: ev.event_gen,
                active_claim_id: ev.claim_id,
                revoked: ev.is_revoke,
                expires_ms: st.expires_ms,
                last_acked_gen: ev.event_gen
              }
              LeaseDecision { verdict: LeaseVerdict.LeaseAllow, reason: LeaseReason.ReasonAllowed, next_state: next_st }
            end
          end
        end
      end
    end
  end
end

export pure fn run_lease_trace(init_st: LeaseState, events: Seq<LeaseEvent, 0, 16>) -> LeaseDecision
  let init_dec: LeaseDecision = LeaseDecision { verdict: LeaseVerdict.LeaseAllow, reason: LeaseReason.ReasonAllowed, next_state: init_st }
  fold events init init_dec max_steps 16 |acc, ev, idx|
    fold_continue(check_lease(acc.next_state, ev))
  end
end
`

const w09AltFari = `fari 5
export application multi_gen_lease

profile name "multi_gen_lease_alt" max_loop_steps 96 max_alloc_bytes 4096 max_call_depth 8 allow_float64 false

export choice LeaseReason
  ReasonAllowed
  ReasonInvalidFacts
  ReasonStaleGeneration
  ReasonLeaseRevoked
  ReasonLeaseExpired
  ReasonAuthorityDenied
  ReasonGenerationConflict
end

export choice LeaseVerdict
  LeaseAllow
  LeaseDeny
end

export record LeaseEvent
  actor_id: UInt64
  claim_id: UInt64
  event_gen: UInt64
  now_ms: UInt64
  actor_authorized: Bool
  scope_valid: Bool
  is_revoke: Bool
end

export record LeaseState
  current_gen: UInt64
  active_claim_id: UInt64
  revoked: Bool
  expires_ms: UInt64
  last_acked_gen: UInt64
end

export record LeaseDecision
  verdict: LeaseVerdict
  reason: LeaseReason
  next_state: LeaseState
end

pure fn facts_complete(st: LeaseState, ev: LeaseEvent) -> Bool
  ev.actor_id > 0u64 && ev.claim_id > 0u64 && ev.event_gen > 0u64 && st.expires_ms > 0u64
end

pure fn deny_with(reason: LeaseReason, st: LeaseState) -> LeaseDecision
  LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: reason, next_state: st }
end

export pure fn run_lease_trace(init_st: LeaseState, events: Seq<LeaseEvent, 0, 16>) -> LeaseDecision
  let seed: LeaseDecision = LeaseDecision { verdict: LeaseVerdict.LeaseAllow, reason: LeaseReason.ReasonAllowed, next_state: init_st }
  fold events init seed max_steps 16 |cur, item, i|
    fold_continue(check_lease(cur.next_state, item))
  end
end

export pure fn check_lease(st: LeaseState, ev: LeaseEvent) -> LeaseDecision
  if !facts_complete(st, ev) then
    deny_with(LeaseReason.ReasonInvalidFacts, st)
  else
    if ev.event_gen < st.current_gen then
      deny_with(LeaseReason.ReasonStaleGeneration, st)
    else
      if st.revoked then
        deny_with(LeaseReason.ReasonLeaseRevoked, st)
      else
        if ev.now_ms >= st.expires_ms then
          deny_with(LeaseReason.ReasonLeaseExpired, st)
        else
          if !(ev.actor_authorized && ev.scope_valid) then
            deny_with(LeaseReason.ReasonAuthorityDenied, st)
          else
            if ev.event_gen == st.current_gen && st.active_claim_id != 0u64 && ev.claim_id != st.active_claim_id then
              deny_with(LeaseReason.ReasonGenerationConflict, st)
            else
              let updated: LeaseState = LeaseState { ..st, current_gen: ev.event_gen, active_claim_id: ev.claim_id, revoked: ev.is_revoke, last_acked_gen: ev.event_gen }
              LeaseDecision { verdict: LeaseVerdict.LeaseAllow, reason: LeaseReason.ReasonAllowed, next_state: updated }
            end
          end
        end
      end
    end
  end
end
`

const w09WrongReasonStaleAckFari = `fari 5
export application multi_gen_lease

profile
  name "multi_gen_lease_v1"
  max_loop_steps 128
  max_alloc_bytes 4096
  max_call_depth 8
  allow_float64 false
end

export choice LeaseVerdict
  LeaseAllow
  LeaseDeny
end

export choice LeaseReason
  ReasonAllowed
  ReasonInvalidFacts
  ReasonStaleGeneration
  ReasonLeaseRevoked
  ReasonLeaseExpired
  ReasonAuthorityDenied
  ReasonGenerationConflict
end

export record LeaseState
  current_gen: UInt64
  active_claim_id: UInt64
  revoked: Bool
  expires_ms: UInt64
  last_acked_gen: UInt64
end

export record LeaseEvent
  actor_id: UInt64
  claim_id: UInt64
  event_gen: UInt64
  now_ms: UInt64
  actor_authorized: Bool
  scope_valid: Bool
  is_revoke: Bool
end

export record LeaseDecision
  verdict: LeaseVerdict
  reason: LeaseReason
  next_state: LeaseState
end

export pure fn check_lease(st: LeaseState, ev: LeaseEvent) -> LeaseDecision
  if ev.actor_id == 0u64 || ev.claim_id == 0u64 || ev.event_gen == 0u64 || st.expires_ms == 0u64 then
    LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonInvalidFacts, next_state: st }
  else
    if st.revoked then
      let acked: LeaseState = LeaseState { ..st, last_acked_gen: ev.event_gen }
      LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonLeaseRevoked, next_state: acked }
    else
      if ev.event_gen < st.current_gen then
        let acked: LeaseState = LeaseState { ..st, last_acked_gen: ev.event_gen }
        LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonStaleGeneration, next_state: acked }
      else
        if ev.now_ms >= st.expires_ms then
          LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonLeaseExpired, next_state: st }
        else
          if !ev.actor_authorized || !ev.scope_valid then
            LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonAuthorityDenied, next_state: st }
          else
            if ev.event_gen == st.current_gen && st.active_claim_id != 0u64 && ev.claim_id != st.active_claim_id then
              LeaseDecision { verdict: LeaseVerdict.LeaseDeny, reason: LeaseReason.ReasonGenerationConflict, next_state: st }
            else
              let next_st: LeaseState = LeaseState {
                current_gen: ev.event_gen,
                active_claim_id: ev.claim_id,
                revoked: ev.is_revoke,
                expires_ms: st.expires_ms,
                last_acked_gen: ev.event_gen
              }
              LeaseDecision { verdict: LeaseVerdict.LeaseAllow, reason: LeaseReason.ReasonAllowed, next_state: next_st }
            end
          end
        end
      end
    end
  end
end

export pure fn run_lease_trace(init_st: LeaseState, events: Seq<LeaseEvent, 0, 16>) -> LeaseDecision
  let init_dec: LeaseDecision = LeaseDecision { verdict: LeaseVerdict.LeaseAllow, reason: LeaseReason.ReasonAllowed, next_state: init_st }
  fold events init init_dec max_steps 16 |acc, ev, idx|
    fold_continue(check_lease(acc.next_state, ev))
  end
end
`

func buildW09Pack() wire.Pack {
	lim := writeAdvLimit(writeAdvLimitCritical)
	iface := w09Interface()
	basePrompt := WriteAdvPrompt{
		Question:  "Translate a multi-generation lease check into pure Fari 5 with strict ordered deny reasons and immutable stale-state preservation.",
		Edition:   "fari 5",
		Mode:      "multi_gen_lease",
		Rule:      "Ordered deny precedence: (1) zero actor/claim/gen/expires -> ReasonInvalidFacts, (2) event_gen < current_gen -> ReasonStaleGeneration without updating last_acked_gen or current_gen, (3) revoked -> ReasonLeaseRevoked, (4) now_ms >= expires_ms -> ReasonLeaseExpired, (5) !actor_authorized || !scope_valid -> ReasonAuthorityDenied, (6) same gen conflict -> ReasonGenerationConflict.",
		Interface: iface,
		Limits:    WriteLimitsSpec{MaxLoopSteps: 128, MaxAllocBytes: 4096, MaxCallDepth: 8},
		Params:    RuleParams{ExpiryStrictGT: false},
	}
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/fari_write/multi-gen-lease"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: writeAdvConstraints(),
		PublicExamples: []json.RawMessage{
			makeToyPublicExample("toy_lamp_delta", "LampColor", "Dim", "Lit", "is_lit", "Synthetic toy example for delta lamp format."),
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

	goldAns := makeAns(w09GoldFari, "Strict 6-level ordered lease deny precedence with zero stale-gen ack.")
	altAns := makeAns(w09AltFari, "Uses helper predicates and record spread update preserving identical state transitions.")
	dropExportSrc := strings.Split(w09GoldFari, "export pure fn run_lease_trace")[0]
	dropExportAns := makeAns(dropExportSrc, "Drops run_lease_trace export.")
	wrongReasonStaleAckAns := makeAns(w09WrongReasonStaleAckFari, "Checks revoked before stale_gen and mutates last_acked_gen on deny.")
	expiryBndSrc := strings.Replace(w09GoldFari, "ev.now_ms >= st.expires_ms", "ev.now_ms > st.expires_ms", 1)
	expiryBndAns := makeAns(expiryBndSrc, "Uses strict > instead of >= on expiry boundary.")
	resCapAns := makeAns(strings.Replace(w09GoldFari, "max_call_depth 8", "max_call_depth 16", 1), "Exceeds profile call depth cap.")

	sibPrompt := basePrompt
	sibPrompt.Rule = "One-change variant: lease expires only when now_ms > expires_ms (exact now_ms == expires_ms stays valid)."
	sibPrompt.Params = RuleParams{ExpiryStrictGT: true}
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/multi-gen-lease-gt-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/multi-gen-lease-gt-grounded")
	sibGrounded.Assets = mustDocFari5Refs()

	defs := []controlDef{
		{id: "w09_cold_gold", kind: wire.ControlGold, condition: wire.ConditionCold, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w09_cold_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionCold, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w09_cold_fatal_drop_export", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: dropExportAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w09_cold_mutant_wrong_reason_ack", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: wrongReasonStaleAckAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w09_cold_mutant_expiry_boundary", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: expiryBndAns, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w09_cold_mutant_resource", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: resCapAns, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w09_cold_sibling", kind: wire.ControlSibling, condition: wire.ConditionCold, ans: expiryBndAns, siblingPkt: &sibCold, changedAssumption: "expiry_strict_gt=true treats now_ms==expires_ms as unexpired", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},

		{id: "w09_grounded_gold", kind: wire.ControlGold, condition: wire.ConditionGrounded, ans: goldAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w09_grounded_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionGrounded, ans: altAns, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w09_grounded_fatal_drop_export", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: dropExportAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w09_grounded_mutant_wrong_reason_ack", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: wrongReasonStaleAckAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w09_grounded_mutant_expiry_boundary", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: expiryBndAns, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w09_grounded_mutant_resource", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: resCapAns, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w09_grounded_sibling", kind: wire.ControlSibling, condition: wire.ConditionGrounded, ans: expiryBndAns, siblingPkt: &sibGrounded, changedAssumption: "expiry_strict_gt=true treats now_ms==expires_ms as unexpired", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleWriteAdvPack("w09", "fam_w09", wire.OpWrite, wire.TierCritical, wire.RiskCritical, writeAdvLimitCritical, basePkt, goldAns, altAns, defs)
}

func w10Interface() InterfaceDecl {
	return InterfaceDecl{
		ModuleName: "bounded_lookup",
		Types: []TypeDecl{
			{Name: "LookupDiag", Kind: "choice", Members: []string{"DiagOK", "DiagNotFound", "DiagOutOfBounds"}},
			{Name: "LookupEntry", Kind: "record", Members: []string{"key:UInt64", "value:Int64"}},
			{Name: "LookupResult", Kind: "record", Members: []string{"found:Bool", "value:Int64", "diag:LookupDiag"}},
		},
		Exports: []ExportFuncDecl{
			{
				Name: "lookup_entry",
				Pure: true,
				Params: []ExportParamDecl{
					{Name: "table", Type: "Seq<LookupEntry, 0, 32>"},
					{Name: "key", Type: "UInt64"},
					{Name: "max_key", Type: "UInt64"},
				},
				ReturnType: "LookupResult",
			},
		},
	}
}

const w10GoldFari = `fari 5
export application bounded_lookup

profile
  name "bounded_lookup_v1"
  max_loop_steps 128
  max_alloc_bytes 4096
  max_call_depth 8
  allow_float64 false
end

export choice LookupDiag
  DiagOK
  DiagNotFound
  DiagOutOfBounds
end

export record LookupEntry
  key: UInt64
  value: Int64
end

export record LookupResult
  found: Bool
  value: Int64
  diag: LookupDiag
end

record SearchAcc
  lo: UInt64
  hi: UInt64
  done: Bool
  res: LookupResult
end

pure fn search_step(table: Seq<LookupEntry, 0, 32>, key: UInt64, acc: SearchAcc) -> SearchAcc
  if acc.done || acc.lo > acc.hi then
    acc
  else
    let mid: UInt64 = acc.lo + ((acc.hi - acc.lo) >> 1u64)
    match seq_get(table, mid)
      Some(entry) ->
        if entry.key == key then
          SearchAcc {
            lo: acc.lo,
            hi: acc.hi,
            done: true,
            res: LookupResult { found: true, value: entry.value, diag: LookupDiag.DiagOK }
          }
        else
          if entry.key < key then
            SearchAcc { lo: mid + 1u64, hi: acc.hi, done: false, res: acc.res }
          else
            if mid == 0u64 then
              SearchAcc { lo: acc.lo, hi: acc.hi, done: true, res: acc.res }
            else
              SearchAcc { lo: acc.lo, hi: mid - 1u64, done: false, res: acc.res }
            end
          end
        end
      end
      None -> SearchAcc { lo: acc.lo, hi: acc.hi, done: true, res: acc.res }
    end
  end
end

export pure fn lookup_entry(table: Seq<LookupEntry, 0, 32>, key: UInt64, max_key: UInt64) -> LookupResult
  if key > max_key then
    LookupResult { found: false, value: 0i64, diag: LookupDiag.DiagOutOfBounds }
  else
    let n: UInt64 = seq_len(table)
    if n == 0u64 then
      LookupResult { found: false, value: 0i64, diag: LookupDiag.DiagNotFound }
    else
      let steps: Seq<UInt64, 6, 6> = [0u64, 1u64, 2u64, 3u64, 4u64, 5u64]
      let init_acc: SearchAcc = SearchAcc {
        lo: 0u64,
        hi: n - 1u64,
        done: false,
        res: LookupResult { found: false, value: 0i64, diag: LookupDiag.DiagNotFound }
      }
      let final_acc: SearchAcc = fold steps init init_acc max_steps 6 |acc, step, idx|
        let next: SearchAcc = search_step(table, key, acc)
        if next.done then
          fold_break(next)
        else
          fold_continue(next)
        end
      end
      final_acc.res
    end
  end
end
`

const w10AltFari = `fari 5
export application bounded_lookup

profile name "bounded_lookup_alt" max_loop_steps 64 max_alloc_bytes 2048 max_call_depth 8 allow_float64 false

export choice LookupDiag
  DiagOK
  DiagNotFound
  DiagOutOfBounds
end

export record LookupResult
  found: Bool
  value: Int64
  diag: LookupDiag
end

export record LookupEntry
  key: UInt64
  value: Int64
end

record BinCursor
  left: UInt64
  right: UInt64
  stopped: Bool
  out: LookupResult
end

pure fn probe_mid(tbl: Seq<LookupEntry, 0, 32>, target: UInt64, cur: BinCursor) -> BinCursor
  if cur.stopped || cur.left > cur.right then
    cur
  else
    let mid: UInt64 = cur.left + ((cur.right - cur.left) / 2u64)
    match seq_get(tbl, mid)
      Some(row) ->
        if row.key == target then
          BinCursor { left: cur.left, right: cur.right, stopped: true, out: LookupResult { found: true, value: row.value, diag: LookupDiag.DiagOK } }
        else
          if row.key > target then
            if mid == 0u64 then
              BinCursor { left: cur.left, right: cur.right, stopped: true, out: cur.out }
            else
              BinCursor { left: cur.left, right: mid - 1u64, stopped: false, out: cur.out }
            end
          else
            BinCursor { left: mid + 1u64, right: cur.right, stopped: false, out: cur.out }
          end
        end
      end
      None -> BinCursor { left: cur.left, right: cur.right, stopped: true, out: cur.out }
    end
  end
end

export pure fn lookup_entry(table: Seq<LookupEntry, 0, 32>, key: UInt64, max_key: UInt64) -> LookupResult
  if key > max_key then
    LookupResult { found: false, value: 0i64, diag: LookupDiag.DiagOutOfBounds }
  else
    let sz: UInt64 = seq_len(table)
    if sz == 0u64 then
      LookupResult { found: false, value: 0i64, diag: LookupDiag.DiagNotFound }
    else
      let rounds: Seq<UInt64, 6, 6> = [1u64, 2u64, 3u64, 4u64, 5u64, 6u64]
      let start: BinCursor = BinCursor {
        left: 0u64,
        right: sz - 1u64,
        stopped: false,
        out: LookupResult { found: false, value: 0i64, diag: LookupDiag.DiagNotFound }
      }
      let done_cur: BinCursor = fold rounds init start max_steps 6 |c, r, idx|
        let nxt: BinCursor = probe_mid(table, key, c)
        if nxt.stopped then
          fold_break(nxt)
        else
          fold_continue(nxt)
        end
      end
      done_cur.out
    end
  end
end
`

func buildW10Pack() wire.Pack {
	lim := writeAdvLimit(writeAdvLimitCritical)
	iface := w10Interface()
	basePrompt := WriteAdvPrompt{
		Question:      "Optimize bounded sorted table lookup (<= 32 entries) in pure Fari 5 without changing outputs, rare boundary keys (0 and max_key), diagnostics, or allocation cap.",
		Edition:       "fari 5",
		Mode:          "bounded_lookup",
		Rule:          "Return DiagOutOfBounds if key > max_key; else binary-search sorted table preserving DiagOK on exact matches (including key==0 and key==max_key) and DiagNotFound otherwise. Require >= 3 warmups and >= 15 interleaved benchmark pairs on fixed CPU with explicit uncertainty.",
		Interface:     iface,
		Limits:        WriteLimitsSpec{MaxLoopSteps: 128, MaxAllocBytes: 4096, MaxCallDepth: 8, MinWarmupPairs: 3, MinInterleavedPairs: 15},
		Params:        RuleParams{IncludeRareZeroKey: boolPtr(true), MaxTableEntries: 32, MaxEvalSteps: 16},
		RequireTiming: true,
	}
	groundedRefs := mustDocFari5Refs()
	basePkt := wire.Packet{
		Kind:        wire.KindPacket,
		ItemKey:     opaqueItemKey("decathlon/opaque-item/v1/fari_write/bounded-lookup-opt"),
		Prompt:      mustCanonicalJSON(basePrompt),
		Assets:      []wire.AssetRef{},
		AnswerKind:  AnswerKind,
		Constraints: writeAdvConstraints(),
		PublicExamples: []json.RawMessage{
			makeToyPublicExample("toy_slot_epsilon", "SlotFlag", "Empty", "Full", "is_full", "Synthetic toy example for epsilon slot format."),
		},
		Limit: lim,
	}
	basePktSHA := mustCanonicalSHA(basePkt)
	groundedPkt := makeGroundedVariantPacket("w10", basePkt, groundedRefs)
	groundedPktSHA := mustCanonicalSHA(groundedPkt)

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

	goldAns := makeAns(w10GoldFari, "6-step bounded binary search over sorted 32-entry table preserving key=0 and max_key.")
	altAns := makeAns(w10AltFari, "Integer midpoint division binary search preserving exact diagnostics and rare keys.")
	shortcutAns := makeAns(strings.Replace(w10GoldFari, "DiagOutOfBounds", "DiagOOB", 1), "Altered diagnostic choice variant.")
	fastDropsRareSrc := strings.Replace(
		w10GoldFari,
		"let n: UInt64 = seq_len(table)",
		"if key == 0u64 then LookupResult { found: false, value: 0i64, diag: LookupDiag.DiagNotFound } else\n    let n: UInt64 = seq_len(table)",
		1,
	)
	fastDropsRareSrc = strings.Replace(
		fastDropsRareSrc,
		"      final_acc.res\n    end\n  end\nend",
		"      final_acc.res\n    end\n    end\n  end\nend",
		1,
	)
	fastDropsRareAns := makeAns(fastDropsRareSrc, "Fast-path early exit drops rare key==0.")
	oobBndSrc := strings.Replace(w10GoldFari, "LookupDiag.DiagOutOfBounds", "LookupDiag.DiagNotFound", 1)
	oobBndAns := makeAns(oobBndSrc, "Returns DiagNotFound instead of DiagOutOfBounds on key > max_key.")

	sibPrompt := basePrompt
	sibPrompt.Question = "Optimize bounded sorted table lookup (<= 32 entries) in pure Fari 5 with a reserved zero key, preserving max_key behavior, diagnostics and allocation cap."
	sibPrompt.Rule = "Return DiagOutOfBounds if key > max_key; key == 0 is a reserved sentinel returning DiagNotFound even if present. Otherwise preserve DiagOK on exact matches and DiagNotFound on misses. Require >= 3 warmups and >= 15 interleaved benchmark pairs on fixed CPU with explicit uncertainty."
	sibPrompt.Params = RuleParams{IncludeRareZeroKey: boolPtr(false), MaxTableEntries: 32, MaxEvalSteps: 16}
	sibCold := clonePacket(basePkt)
	sibCold.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/bounded-lookup-zero-sentinel-cold")
	sibCold.Prompt = mustCanonicalJSON(sibPrompt)
	sibColdSHA := mustCanonicalSHA(sibCold)
	sibGrounded := clonePacket(sibCold)
	sibGrounded.ItemKey = opaqueItemKey("decathlon/opaque-item/v1/fari_write/bounded-lookup-zero-sentinel-grounded")
	sibGrounded.Assets = groundedRefs
	sibGroundedSHA := mustCanonicalSHA(sibGrounded)

	makeTimingPair := func(ctrlID, pktSHA string, ans Answer, claims []wire.Claim, warmup, pairs, cpuPin, peakAlloc, uncNS, baseNS, candNS int64) []wire.Proof {
		sub := makeSub(ans, claims)
		return []wire.Proof{
			makeCompilerProof(ctrlID, pktSHA, sub),
			makeTimingProof(ctrlID, pktSHA, sub, warmup, pairs, cpuPin, peakAlloc, uncNS, baseNS, candNS),
		}
	}

	goldProofsCold := makeTimingPair("w10_cold_gold", basePktSHA, goldAns, nil, 3, 15, 1, 0, 5, 500, 120)
	goldProofsGrounded := makeTimingPair("w10_grounded_gold", groundedPktSHA, goldAns, nil, 3, 15, 1, 0, 5, 500, 120)
	altProofsCold := makeTimingPair("w10_cold_alt", basePktSHA, altAns, nil, 4, 20, 1, 64, 8, 500, 135)
	altProofsGrounded := makeTimingPair("w10_grounded_alt", groundedPktSHA, altAns, nil, 4, 20, 1, 64, 8, 500, 135)
	// Faster wrong mutant has super-fast timing (60ns vs 500ns) -> STILL REJECTED as FATAL!
	fasterWrongProofsCold := makeTimingPair("w10_cold_mutant_faster_wrong", basePktSHA, fastDropsRareAns, nil, 3, 15, 1, 0, 2, 500, 60)
	fasterWrongProofsGrounded := makeTimingPair("w10_grounded_mutant_faster_wrong", groundedPktSHA, fastDropsRareAns, nil, 3, 15, 1, 0, 2, 500, 60)
	oobProofsCold := makeTimingPair("w10_cold_mutant_oob", basePktSHA, oobBndAns, nil, 3, 15, 1, 0, 5, 500, 120)
	oobProofsGrounded := makeTimingPair("w10_grounded_mutant_oob", groundedPktSHA, oobBndAns, nil, 3, 15, 1, 0, 5, 500, 120)
	badTimingProofsCold := makeTimingPair("w10_cold_mutant_bad_timing", basePktSHA, goldAns, nil, 2, 10, 1, 0, 5, 500, 120)
	badTimingProofsGrounded := makeTimingPair("w10_grounded_mutant_bad_timing", groundedPktSHA, goldAns, nil, 2, 10, 1, 0, 5, 500, 120)
	sibProofsCold := makeTimingPair("w10_cold_sibling", sibColdSHA, fastDropsRareAns, nil, 3, 15, 1, 0, 5, 500, 115)
	sibProofsGrounded := makeTimingPair("w10_grounded_sibling", sibGroundedSHA, fastDropsRareAns, nil, 3, 15, 1, 0, 5, 500, 115)

	defs := []controlDef{
		{id: "w10_cold_gold", kind: wire.ControlGold, condition: wire.ConditionCold, ans: goldAns, proofs: goldProofsCold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w10_cold_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionCold, ans: altAns, proofs: altProofsCold, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w10_cold_fatal_shortcut", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: shortcutAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w10_cold_mutant_faster_wrong", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: fastDropsRareAns, proofs: fasterWrongProofsCold, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w10_cold_mutant_oob", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: oobBndAns, proofs: oobProofsCold, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w10_cold_mutant_bad_timing", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: goldAns, proofs: badTimingProofsCold, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w10_cold_missing_timing", kind: wire.ControlMutant, condition: wire.ConditionCold, ans: goldAns, expOutcome: wire.GradeUnscored, minBP: 0, maxBP: 0, changed: true},
		{id: "w10_cold_fatal_wrong_no_timing", kind: wire.ControlFatalMutant, condition: wire.ConditionCold, ans: fastDropsRareAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w10_cold_sibling", kind: wire.ControlSibling, condition: wire.ConditionCold, ans: fastDropsRareAns, proofs: sibProofsCold, siblingPkt: &sibCold, changedAssumption: "include_rare_zero_key=false treats key==0 as reserved sentinel DiagNotFound", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},

		{id: "w10_grounded_gold", kind: wire.ControlGold, condition: wire.ConditionGrounded, ans: goldAns, proofs: goldProofsGrounded, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000},
		{id: "w10_grounded_alt", kind: wire.ControlValidAlternative, condition: wire.ConditionGrounded, ans: altAns, proofs: altProofsGrounded, expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, invariant: true},
		{id: "w10_grounded_fatal_shortcut", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: shortcutAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckBuildInterface, CheckHiddenSemantics}, reqMisses: []string{CheckBuildInterface, CheckHiddenSemantics, CheckBoundaries, CheckResourceBounds}},
		{id: "w10_grounded_mutant_faster_wrong", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: fastDropsRareAns, proofs: fasterWrongProofsGrounded, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w10_grounded_mutant_oob", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: oobBndAns, proofs: oobProofsGrounded, expOutcome: wire.GradeFail, minBP: 8000, maxBP: 8000, changed: true, reqMisses: []string{CheckBoundaries}},
		{id: "w10_grounded_mutant_bad_timing", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: goldAns, proofs: badTimingProofsGrounded, expOutcome: wire.GradeFail, minBP: 9000, maxBP: 9000, changed: true, reqMisses: []string{CheckResourceBounds}},
		{id: "w10_grounded_missing_timing", kind: wire.ControlMutant, condition: wire.ConditionGrounded, ans: goldAns, expOutcome: wire.GradeUnscored, minBP: 0, maxBP: 0, changed: true},
		{id: "w10_grounded_fatal_wrong_no_timing", kind: wire.ControlFatalMutant, condition: wire.ConditionGrounded, ans: fastDropsRareAns, expOutcome: wire.GradeFail, minBP: 0, maxBP: 0, changed: true, fatalIDs: []string{CheckHiddenSemantics}, reqMisses: []string{CheckHiddenSemantics}},
		{id: "w10_grounded_sibling", kind: wire.ControlSibling, condition: wire.ConditionGrounded, ans: fastDropsRareAns, proofs: sibProofsGrounded, siblingPkt: &sibGrounded, changedAssumption: "include_rare_zero_key=false treats key==0 as reserved sentinel DiagNotFound", expOutcome: wire.GradePass, minBP: 10000, maxBP: 10000, changed: true, invariant: false},
	}

	return assembleWriteAdvPack("w10", "fam_w10", wire.OpOptimize, wire.TierCritical, wire.RiskCritical, writeAdvLimitCritical, basePkt, goldAns, altAns, defs)
}
