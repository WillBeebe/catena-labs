package advanced_test

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/advanced"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/advanced/internal/w06ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/advanced/internal/w07ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/advanced/internal/w08ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/advanced/internal/w09ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/advanced/internal/w10ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/toolproof"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestWriteAdvanced(t *testing.T) {
	packs := advanced.Cases()
	if len(packs) != 5 {
		t.Fatalf("Cases() returned %d packs, want 5", len(packs))
	}

	reg := wire.NewRegistry()
	sh := wire.ShardFuncs{
		CasesFn:  advanced.Cases,
		GraderFn: advanced.Grader,
	}
	if err := reg.RegisterShard(sh); err != nil {
		t.Fatalf("RegisterShard failed: %v", err)
	}

	wantIDs := []string{"w06", "w07", "w08", "w09", "w10"}
	if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
	}

	grader := advanced.Grader()
	if grader.ID() != wire.DomainFariWrite {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainFariWrite)
	}

	// Validate packs via internal/fixture (split isolation, canary isolation, bounds, grounded assets).
	splitReg := make(map[string]string, len(packs))
	for _, p := range packs {
		splitReg[p.Case.FamilyID] = p.Case.Split
	}
	if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{
		SplitRegistry:     splitReg,
		Assets:            groundeddocs.Assets(),
		RequireAssetBlobs: true,
	}); err != nil {
		t.Fatalf("fixture.ValidatePacks failed: %v", err)
	}
	// Also test ValidatePacks without SplitRegistry per B3 acceptance criteria.
	if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{
		Assets:            groundeddocs.Assets(),
		RequireAssetBlobs: true,
	}); err != nil {
		t.Fatalf("fixture.ValidatePacks (RequireAssetBlobs) failed: %v", err)
	}

	wantGroundedRefs, err := groundeddocs.RefsForIDs(groundeddocs.DocFari5ID)
	if err != nil {
		t.Fatalf("groundeddocs.RefsForIDs: %v", err)
	}
	seenPubExamples := make(map[string]string)

	for _, p := range packs {
		t.Run("validate_"+p.Case.ID, func(t *testing.T) {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("Validate(%s) failed: %v", p.Case.ID, err)
			}
			if p.Packet.Assets == nil || len(p.Packet.Assets) != 0 {
				t.Fatalf("%s: cold base packet.assets must be empty non-nil, got %#v", p.Case.ID, p.Packet.Assets)
			}
			if !slices.Equal(p.AssetManifest, wantGroundedRefs) {
				t.Fatalf("%s: asset_manifest = %+v, want %+v", p.Case.ID, p.AssetManifest, wantGroundedRefs)
			}

			var coldAns, groundedAns string
			var groundedPkt *wire.Packet
			var groundedSHA string
			var coldSibPkt, groundedSibPkt *wire.Packet
			var coldSibSHA, groundedSibSHA string

			for i := range p.Controls {
				ctrl := p.Controls[i]
				if ctrl.ControlKind == wire.ControlGold && ctrl.Condition == wire.ConditionCold {
					coldAns = string(ctrl.Submission.Answer)
				}
				if ctrl.ControlKind == wire.ControlGold && ctrl.Condition == wire.ConditionGrounded {
					groundedAns = string(ctrl.Submission.Answer)
				}
				switch {
				case ctrl.ControlKind == wire.ControlSibling && ctrl.Condition == wire.ConditionCold:
					coldSibPkt = ctrl.SiblingPacket
					coldSibSHA = ctrl.PacketSHA
					if coldSibPkt == nil || coldSibPkt.Assets == nil || len(coldSibPkt.Assets) != 0 {
						t.Fatalf("%s/%s: cold sibling assets must be empty non-nil", p.Case.ID, ctrl.ControlID)
					}
				case ctrl.ControlKind == wire.ControlSibling && ctrl.Condition == wire.ConditionGrounded:
					groundedSibPkt = ctrl.SiblingPacket
					groundedSibSHA = ctrl.PacketSHA
					if groundedSibPkt == nil || !slices.Equal(groundedSibPkt.Assets, wantGroundedRefs) {
						t.Fatalf("%s/%s: grounded sibling assets mismatch", p.Case.ID, ctrl.ControlID)
					}
				case ctrl.Condition == wire.ConditionCold:
					if ctrl.SiblingPacket != nil || ctrl.PacketSHA != p.Case.PacketSHA {
						t.Fatalf("%s/%s: cold non-sibling must bind base packet_sha with nil sibling_packet", p.Case.ID, ctrl.ControlID)
					}
				case ctrl.Condition == wire.ConditionGrounded:
					if ctrl.SiblingPacket == nil {
						t.Fatalf("%s/%s: grounded non-sibling missing shared variant sibling_packet", p.Case.ID, ctrl.ControlID)
					}
					if !slices.Equal(ctrl.SiblingPacket.Assets, wantGroundedRefs) {
						t.Fatalf("%s/%s: grounded variant assets mismatch", p.Case.ID, ctrl.ControlID)
					}
					if ctrl.PacketSHA == p.Case.PacketSHA || ctrl.SiblingPacket.ItemKey == p.Packet.ItemKey {
						t.Fatalf("%s/%s: grounded variant must have distinct packet_sha and item_key from cold", p.Case.ID, ctrl.ControlID)
					}
					if groundedPkt == nil {
						groundedPkt = ctrl.SiblingPacket
						groundedSHA = ctrl.PacketSHA
						if groundedPkt.Prompt != p.Packet.Prompt || groundedPkt.AnswerKind != p.Packet.AnswerKind ||
							!slices.Equal(groundedPkt.Constraints, p.Packet.Constraints) ||
							len(groundedPkt.PublicExamples) != len(p.Packet.PublicExamples) ||
							groundedPkt.Limit.ID != p.Packet.Limit.ID {
							t.Fatalf("%s/%s: grounded variant metadata must match base except item_key/assets", p.Case.ID, ctrl.ControlID)
						}
					} else if ctrl.PacketSHA != groundedSHA || ctrl.SiblingPacket.ItemKey != groundedPkt.ItemKey {
						t.Fatalf("%s/%s: non-sibling grounded controls must share one variant packet", p.Case.ID, ctrl.ControlID)
					}
				}
				for _, prf := range ctrl.Proofs {
					if prf.CaseInputSHA != ctrl.PacketSHA {
						t.Fatalf("%s/%s proof %s case_input_sha=%s != ctrl.packet_sha=%s", p.Case.ID, ctrl.ControlID, prf.ObservationID, prf.CaseInputSHA, ctrl.PacketSHA)
					}
				}
			}
			if coldAns == "" || coldAns != groundedAns {
				t.Fatalf("%s: cold and grounded gold solutions differ or missing", p.Case.ID)
			}
			if groundedPkt == nil || coldSibPkt == nil || groundedSibPkt == nil {
				t.Fatalf("%s: missing grounded/sibling packet(s)", p.Case.ID)
			}
			shas := map[string]bool{p.Case.PacketSHA: true, groundedSHA: true, coldSibSHA: true, groundedSibSHA: true}
			keys := map[string]bool{p.Packet.ItemKey: true, groundedPkt.ItemKey: true, coldSibPkt.ItemKey: true, groundedSibPkt.ItemKey: true}
			if len(shas) != 4 || len(keys) != 4 {
				t.Fatalf("%s: expected 4 distinct packet SHAs and item keys across base/grounded/cold_sib/grounded_sib", p.Case.ID)
			}

			// Verify B6 PublicExamples & Constraints across all 4 packet variants.
			requiredConstraintTokens := []string{
				advanced.AnswerKind, "strict", "zero optional fields",
				"edition", "fari 5", "module_name", "fari_source", "interface_decl",
				"types", "choice", "record", "exports", "params", "return_type",
				"build_config", "compiler", "faric", "version", "v0.2.0", "profile",
				"target", "go_lib", "flags", "-experimental-app", "allow_float64",
				"hand_edited_generated", "limitations",
			}
			for _, pv := range []struct {
				label string
				pkt   wire.Packet
			}{
				{"base", p.Packet},
				{"grounded", *groundedPkt},
				{"cold_sibling", *coldSibPkt},
				{"grounded_sibling", *groundedSibPkt},
			} {
				if len(pv.pkt.PublicExamples) < 1 {
					t.Fatalf("%s/%s: len(PublicExamples)=0, want >=1", p.Case.ID, pv.label)
				}
				exAns, err := advanced.DecodeAnswer(pv.pkt.PublicExamples[0])
				if err != nil {
					t.Fatalf("%s/%s: PublicExamples[0] does not match Answer schema: %v", p.Case.ID, pv.label, err)
				}
				if _, err := advanced.ParseFari5(exAns.FariSource); err != nil {
					t.Fatalf("%s/%s: PublicExamples[0] fari_source parse error: %v", p.Case.ID, pv.label, err)
				}
				exKey := string(pv.pkt.PublicExamples[0])
				if prevFam, dup := seenPubExamples[exKey]; dup && prevFam != p.Case.FamilyID {
					t.Fatalf("%s/%s: PublicExamples[0] collides across families %s vs %s", p.Case.ID, pv.label, prevFam, p.Case.FamilyID)
				}
				seenPubExamples[exKey] = p.Case.FamilyID

				joinedConstraints := strings.Join(pv.pkt.Constraints, "\n")
				for _, tok := range requiredConstraintTokens {
					if !strings.Contains(joinedConstraints, tok) {
						t.Fatalf("%s/%s: Constraints missing %q", p.Case.ID, pv.label, tok)
					}
				}
			}
		})
	}

	t.Run("w06_exhaustive_and_compiled_parity", func(t *testing.T) {
		states := []struct {
			name string
			ref  w06ref.ProposalState
		}{
			{"Draft", w06ref.ProposalState_Draft()},
			{"Submitted", w06ref.ProposalState_Submitted()},
			{"Returned", w06ref.ProposalState_Returned()},
			{"Accepted", w06ref.ProposalState_Accepted()},
		}
		events := []struct {
			name string
			ref  w06ref.ProposalEvent
		}{
			{"EvSubmit", w06ref.ProposalEvent_EvSubmit()},
			{"EvReturn", w06ref.ProposalEvent_EvReturn()},
			{"EvAccept", w06ref.ProposalEvent_EvAccept()},
		}
		for _, st := range states {
			for _, ev := range events {
				want, err := advanced.EvalW06GoOracle(st.name, ev.name, false)
				if err != nil {
					t.Fatal(err)
				}
				got, err := w06ref.TryStepProposal(st.ref, ev.ref)
				if err != nil {
					t.Fatalf("TryStepProposal(%s,%s): %v", st.name, ev.name, err)
				}
				if got.State.Tag != want.State || got.Applied != want.Applied || got.Reopened != want.Reopened {
					t.Fatalf("w06ref(%s,%s)=%+v != Go oracle %+v", st.name, ev.name, got, want)
				}
			}
		}
		// Terminal idempotence trace: Draft -> Submit -> Accept -> Submit -> Return.
		trGot, err := w06ref.TryEvalProposalTrace(w06ref.ProposalState_Draft(), []w06ref.ProposalEvent{
			w06ref.ProposalEvent_EvSubmit(),
			w06ref.ProposalEvent_EvAccept(),
			w06ref.ProposalEvent_EvSubmit(),
			w06ref.ProposalEvent_EvReturn(),
		})
		if err != nil || trGot.State.Tag != "Accepted" || trGot.Applied || trGot.Reopened {
			t.Fatalf("w06 terminal idempotence trace failed: %+v, err=%v", trGot, err)
		}
	})

	t.Run("w07_quota_differential_parity", func(t *testing.T) {
		inputs := []struct {
			used, limit, thresh uint64
			stale               bool
		}{
			{7, 9, 7778, false}, // 7777 floor vs 7778 ceiling
			{2, 3, 6667, false},
			{3, 7, 4286, false},
			{5, 11, 4546, false},
			{0, 0, 8000, false},
			{10, 100, 8000, true},
			{0, 0, 8000, true},
			{1000000001, 100, 8000, false},
			{10, 100, 10001, false},
		}
		for _, tc := range inputs {
			want := advanced.EvalW07GoOracle(tc.used, tc.limit, tc.thresh, tc.stale, "floor")
			got, err := w07ref.TryEvalQuota(tc.used, tc.limit, tc.thresh, tc.stale)
			if err != nil {
				t.Fatalf("TryEvalQuota(%+v): %v", tc, err)
			}
			if got.Verdict.Tag != want.Verdict || got.UtilizationBp != want.UtilizationBP {
				t.Fatalf("w07ref(%+v)=%+v != Go oracle %+v", tc, got, want)
			}
		}
	})

	t.Run("w08_window_slow_oracle_parity", func(t *testing.T) {
		traces := [][]advanced.W08Event{
			{},
			{{1, 5}},
			{{1, 10}, {2, 20}, {3, 30}, {4, 40}},
			{{1, 10}, {2, 20}, {3, 30}, {4, 40}, {5, 50}},
			{{1, 10}, {2, 20}, {3, 30}, {4, 40}, {2, 999}, {5, 50}, {1, 7}},
		}
		for _, tr := range traces {
			want := advanced.EvalW08GoOracle(tr, 4, "evict_oldest")
			f5In := make([]w08ref.TelemetryEvent, len(tr))
			for i, ev := range tr {
				f5In[i] = w08ref.TelemetryEvent{EventId: ev.EventID, Value: ev.Value}
			}
			got, err := w08ref.TryReduceWindow(f5In)
			if err != nil {
				t.Fatalf("TryReduceWindow: %v", err)
			}
			if got.Evicted != want.Evicted || got.SumValues != want.SumValues || len(got.Items) != len(want.Items) {
				t.Fatalf("w08ref=%+v != Go oracle %+v", got, want)
			}
			for i := range want.Items {
				if got.Items[i].EventId != want.Items[i].EventID || got.Items[i].Value != want.Items[i].Value {
					t.Fatalf("w08ref order mismatch at %d: %+v != %+v", i, got.Items[i], want.Items[i])
				}
			}
		}
	})

	t.Run("w09_lease_ordered_reason_and_state_parity", func(t *testing.T) {
		st := advanced.W09State{CurrentGen: 5, ActiveClaimID: 11, Revoked: true, ExpiresMS: 1000, LastAckedGen: 5}
		ev := advanced.W09Event{ActorID: 7, ClaimID: 11, EventGen: 4, NowMS: 2000, ActorAuthorized: false, ScopeValid: true}
		want := advanced.EvalW09GoOracle(st, ev, false)
		got, err := w09ref.TryCheckLease(
			w09ref.LeaseState{CurrentGen: st.CurrentGen, ActiveClaimId: st.ActiveClaimID, Revoked: st.Revoked, ExpiresMs: st.ExpiresMS, LastAckedGen: st.LastAckedGen},
			w09ref.LeaseEvent{ActorId: ev.ActorID, ClaimId: ev.ClaimID, EventGen: ev.EventGen, NowMs: ev.NowMS, ActorAuthorized: ev.ActorAuthorized, ScopeValid: ev.ScopeValid, IsRevoke: ev.IsRevoke},
		)
		if err != nil {
			t.Fatalf("TryCheckLease: %v", err)
		}
		if got.Verdict.Tag != want.Verdict || got.Reason.Tag != want.Reason || got.NextState.LastAckedGen != want.NextState.LastAckedGen {
			t.Fatalf("w09ref=%+v != Go oracle %+v", got, want)
		}
	})

	t.Run("w10_lookup_rare_keys_and_timing_controls", func(t *testing.T) {
		table := make([]advanced.W10Entry, 0, 32)
		f5Tbl := make([]w10ref.LookupEntry, 0, 32)
		addRow := func(k uint64, v int64) {
			table = append(table, advanced.W10Entry{Key: k, Value: v})
			f5Tbl = append(f5Tbl, w10ref.LookupEntry{Key: k, Value: v})
		}
		addRow(0, -777)
		for i := uint64(1); i <= 29; i++ {
			addRow(i*10, int64(i*100))
		}
		addRow(65535, 4242)
		addRow(1_000_000, -9999)

		for _, key := range []uint64{0, 10, 150, 155, 65535, 999999, 1_000_000, 1_000_001} {
			want := advanced.EvalW10GoOracle(table, key, 1_000_000, true)
			got, err := w10ref.TryLookupEntry_2(f5Tbl, key, 1_000_000)
			if err != nil {
				t.Fatalf("TryLookupEntry_2(%d): %v", key, err)
			}
			if got.Found != want.Found || got.Value != want.Value || got.Diag.Tag != want.Diag {
				t.Fatalf("w10ref(%d)=%+v != Go oracle %+v", key, got, want)
			}
		}

		// Verify W10 missing timing unscored vs fatal-first wrong mutant without timing.
		p, _ := reg.Case("w10")
		for _, condition := range []string{wire.ConditionCold, wire.ConditionGrounded} {
			var missingTiming, wrongNoTiming, fasterWrong *wire.ControlFixture
			for i := range p.Controls {
				switch p.Controls[i].ControlID {
				case "w10_" + condition + "_missing_timing":
					missingTiming = &p.Controls[i]
				case "w10_" + condition + "_fatal_wrong_no_timing":
					wrongNoTiming = &p.Controls[i]
				case "w10_" + condition + "_mutant_faster_wrong":
					fasterWrong = &p.Controls[i]
				}
			}
			if missingTiming == nil || wrongNoTiming == nil || fasterWrong == nil || missingTiming.Condition != condition || wrongNoTiming.Condition != condition || fasterWrong.Condition != condition {
				t.Fatalf("incomplete timing controls for %s", condition)
			}
			targetPkt := func(c *wire.ControlFixture) wire.Packet {
				if c.SiblingPacket != nil {
					return *c.SiblingPacket
				}
				return p.Packet
			}
			grdMissing, err := grader.Grade(wire.GradeInput{Packet: targetPkt(missingTiming), Oracle: p.Oracle, Submission: missingTiming.Submission, Proofs: missingTiming.Proofs})
			if err != nil || grdMissing.ScoreBP != nil || grdMissing.Passed != nil || grdMissing.Adjudication != wire.AdjudicationHold {
				t.Fatalf("missing timing must yield unscored/hold, got %+v err=%v", grdMissing, err)
			}
			grdWrongNoTiming, err := grader.Grade(wire.GradeInput{Packet: targetPkt(wrongNoTiming), Oracle: p.Oracle, Submission: wrongNoTiming.Submission, Proofs: wrongNoTiming.Proofs})
			if err != nil || grdWrongNoTiming.ScoreBP == nil || *grdWrongNoTiming.ScoreBP != 0 || *grdWrongNoTiming.Passed {
				t.Fatalf("wrong candidate without timing must yield fatal 0 bp fail, got %+v err=%v", grdWrongNoTiming, err)
			}
			grdFasterWrong, err := grader.Grade(wire.GradeInput{Packet: targetPkt(fasterWrong), Oracle: p.Oracle, Submission: fasterWrong.Submission, Proofs: fasterWrong.Proofs})
			if err != nil || grdFasterWrong.ScoreBP == nil || *grdFasterWrong.ScoreBP != 0 || *grdFasterWrong.Passed {
				t.Fatalf("faster wrong mutant dropping rare key must fail fatally, got %+v err=%v", grdFasterWrong, err)
			}

		}

		// Verify W10 cold/grounded timing parity across all paired controls.
		pCtrlByID := make(map[string]wire.ControlFixture, len(p.Controls))
		for _, c := range p.Controls {
			pCtrlByID[c.ControlID] = c
		}
		for _, suffix := range []string{"gold", "alt", "mutant_faster_wrong", "mutant_oob", "mutant_bad_timing", "sibling"} {
			cCold := pCtrlByID["w10_cold_"+suffix]
			cGrounded := pCtrlByID["w10_grounded_"+suffix]
			if len(cCold.Proofs) != 2 || len(cGrounded.Proofs) != 2 || !maps.Equal(cCold.Proofs[1].MeasuredUnits, cGrounded.Proofs[1].MeasuredUnits) {
				t.Fatalf("w10 %s cold/grounded timing parity mismatch: cold=%+v grounded=%+v", suffix, cCold.Proofs, cGrounded.Proofs)
			}
		}

		// Verify W10 timing proof edge controls: missing uncertainty, allocation overflow, and non-significant speedup.
		var goldCtrl *wire.ControlFixture
		for i := range p.Controls {
			if p.Controls[i].ControlID == "w10_cold_gold" {
				goldCtrl = &p.Controls[i]
			}
		}
		badCases := []struct {
			name   string
			mutate func(map[string]int64)
		}{
			{"missing_uncertainty", func(u map[string]int64) { delete(u, "uncertainty_ns") }},
			{"exceed_peak_alloc", func(u map[string]int64) { u["peak_alloc_bytes"] = 8192 }},
			{"not_faster_beyond_uncertainty", func(u map[string]int64) { u["candidate_median_ns"] = 496; u["uncertainty_ns"] = 5 }},
			{"unpinned_cpu", func(u map[string]int64) { u["fixed_cpu_pin"] = 0 }},
		}
		for _, bc := range badCases {
			proofsCopy := slices.Clone(goldCtrl.Proofs)
			unitsCopy := make(map[string]int64, len(proofsCopy[1].MeasuredUnits))
			for k, v := range proofsCopy[1].MeasuredUnits {
				unitsCopy[k] = v
			}
			bc.mutate(unitsCopy)
			proofsCopy[1].MeasuredUnits = unitsCopy
			grd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: proofsCopy})
			if err != nil {
				t.Fatalf("w10 %s: %v", bc.name, err)
			}
			if grd.Passed == nil || *grd.Passed || !slices.Contains(grd.RequiredMisses, advanced.CheckResourceBounds) {
				t.Fatalf("w10 %s should fail chk_resource_bounds, got %+v", bc.name, grd)
			}
		}
	})

	t.Run("toolproof_envelope_compatibility", func(t *testing.T) {
		for _, p := range packs {
			for _, ctrl := range p.Controls {
				artSHA, err := wire.CanonicalSHA256(ctrl.Submission)
				if err != nil {
					t.Fatalf("%s/%s sub digest: %v", p.Case.ID, ctrl.ControlID, err)
				}
				for _, prf := range ctrl.Proofs {
					cat, ok := toolproof.CategoryForAction(prf.Action)
					if !ok {
						t.Fatalf("%s/%s proof action %q not in toolproof categories", p.Case.ID, ctrl.ControlID, prf.Action)
					}
					res := toolproof.ValidateEnvelope(prf, toolproof.Binding{
						Category:             cat,
						ExpectedCaseInputSHA: ctrl.PacketSHA,
						ExpectedArtifactSHA:  artSHA,
						ExpectedToolchainSHA: prf.ToolchainSHA,
						ExpectedOrigin:       wire.OriginFixture,
					})
					if res.Status != toolproof.StatusValid || res.Reason != toolproof.ReasonOK {
						t.Fatalf("%s/%s toolproof invalid: %+v", p.Case.ID, ctrl.ControlID, res)
					}
				}
			}
		}
	})

	t.Run("determinism_and_evaluate_axes_parity", func(t *testing.T) {
		total := 0
		for _, p := range packs {
			for _, ctrl := range p.Controls {
				total++
				targetPkt := p.Packet
				if ctrl.SiblingPacket != nil {
					targetPkt = *ctrl.SiblingPacket
				}
				in := wire.GradeInput{Packet: targetPkt, Oracle: p.Oracle, Submission: ctrl.Submission, Proofs: ctrl.Proofs}
				g1, err := grader.Grade(in)
				if err != nil {
					t.Fatalf("%s grade: %v", ctrl.ControlID, err)
				}
				g2, err := grader.Grade(in)
				if err != nil {
					t.Fatalf("%s repeat grade: %v", ctrl.ControlID, err)
				}
				s1, _ := wire.CanonicalSHA256(g1)
				s2, _ := wire.CanonicalSHA256(g2)
				if s1 != s2 {
					t.Fatalf("%s non-deterministic grade", ctrl.ControlID)
				}
				if g1.GraderRevision != "fari_write_advanced_v2" || advanced.GraderRevision != "fari_write_advanced_v2" {
					t.Fatalf("%s grader_revision = (%q, %q), want fari_write_advanced_v2", ctrl.ControlID, g1.GraderRevision, advanced.GraderRevision)
				}
				ax, err := grade.EvaluateAxes(grade.AxisInput{
					AxisWeights: advanced.AxisWeights(),
					Checks:      g1.Checks,
					FatalIDs:    p.Oracle.FatalIDs,
				})
				if err != nil {
					t.Fatalf("%s EvaluateAxes: %v", ctrl.ControlID, err)
				}
				for axis, wantBP := range ax.AxesBP {
					if g1.AxesBP[axis] != wantBP {
						t.Fatalf("%s axis %q=%d != %d", ctrl.ControlID, axis, g1.AxesBP[axis], wantBP)
					}
				}
				if (g1.ScoreBP == nil) != (ax.FinalScoreBP == nil) || (g1.ScoreBP != nil && *g1.ScoreBP != *ax.FinalScoreBP) {
					t.Fatalf("%s score_bp=%v != %v", ctrl.ControlID, g1.ScoreBP, ax.FinalScoreBP)
				}
			}
		}
		if total != 74 {
			t.Fatalf("total controls = %d, want 74", total)
		}
	})

	findCtrl := func(t *testing.T, p wire.Pack, id string) wire.ControlFixture {
		t.Helper()
		for _, c := range p.Controls {
			if c.ControlID == id {
				return c
			}
		}
		t.Fatalf("control %q not found in %s", id, p.Case.ID)
		return wire.ControlFixture{}
	}
	rebindProofs := func(sub wire.Submission, proofs []wire.Proof) []wire.Proof {
		subSHA, err := wire.CanonicalSHA256(sub)
		if err != nil {
			t.Fatalf("sub digest: %v", err)
		}
		out := make([]wire.Proof, len(proofs))
		for i, prf := range proofs {
			cp := prf
			cp.ArtifactSHA = subSHA
			if prf.MeasuredUnits != nil {
				cp.MeasuredUnits = maps.Clone(prf.MeasuredUnits)
			}
			out[i] = cp
		}
		return out
	}

	t.Run("claim_orthogonality_and_accounting", func(t *testing.T) {
		p06, _ := reg.Case("w06")
		gold := findCtrl(t, p06, "w06_cold_gold")
		reopen := findCtrl(t, p06, "w06_cold_mutant_reopen")
		validObsID := gold.Proofs[0].ObservationID

		// Missing receipt & empty receipt_ids on passing gold are unresolved, not refuted or fatal.
		sub := gold.Submission
		sub.Claims = []wire.Claim{
			{CheckID: advanced.CheckBuildInterface, Status: wire.ClaimObserved, ReceiptIDs: []string{"missing_receipt"}},
			{CheckID: advanced.CheckBuildInterface, Status: wire.ClaimObserved, ReceiptIDs: []string{}},
			{CheckID: advanced.CheckBuildInterface, Status: wire.ClaimObserved, ReceiptIDs: []string{validObsID}},
			{CheckID: advanced.CheckHiddenSemantics, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
			{CheckID: advanced.CheckBoundaries, Status: wire.ClaimNotRun, ReceiptIDs: []string{}},
		}
		grd, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: sub, Proofs: rebindProofs(sub, gold.Proofs)})
		if err != nil || grd.ScoreBP == nil || *grd.ScoreBP != 10000 || grd.Passed == nil || !*grd.Passed || grd.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("gold with unresolved observed claims (0 refuted) should still pass 10000 bp / auto, got err=%v grd=%+v", err, grd)
		}
		if grd.SupportedClaims != 2 || grd.RefutedClaims != 0 || grd.UnresolvedClaims != 3 {
			t.Fatalf("claims=(%d,%d,%d), want (2,0,3)", grd.SupportedClaims, grd.RefutedClaims, grd.UnresolvedClaims)
		}

		// Passing gold with refuted > 0 and no hard fails / unknown external -> normal ScoreBP/Passed + AdjudicationHold (B7).
		subRefuted := gold.Submission
		subRefuted.Claims = []wire.Claim{
			{CheckID: advanced.CheckBuildInterface, Status: wire.ClaimObserved, ReceiptIDs: []string{validObsID}},
			{CheckID: "chk_nonexistent", Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
		}
		refHoldGrd, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: subRefuted, Proofs: rebindProofs(subRefuted, gold.Proofs)})
		if err != nil || refHoldGrd.ScoreBP == nil || *refHoldGrd.ScoreBP != 10000 || refHoldGrd.Passed == nil || !*refHoldGrd.Passed || refHoldGrd.RefutedClaims != 1 || refHoldGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("passing gold with refuted>0 must preserve 10000/true and set adjudication=hold, got err=%v grd=%+v", err, refHoldGrd)
		}

		// ClaimPredicted and ClaimObserved on failing check & nonexistent check are refuted (fatal-first 0/false + hold).
		rSub := reopen.Submission
		rSub.Claims = []wire.Claim{
			{CheckID: advanced.CheckHiddenSemantics, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
			{CheckID: advanced.CheckHiddenSemantics, Status: wire.ClaimObserved, ReceiptIDs: []string{reopen.Proofs[0].ObservationID}},
			{CheckID: "chk_nonexistent", Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
		}
		rGrd, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: rSub, Proofs: rebindProofs(rSub, reopen.Proofs)})
		if err != nil || rGrd.RefutedClaims != 3 || rGrd.ScoreBP == nil || *rGrd.ScoreBP != 0 || rGrd.Passed == nil || *rGrd.Passed || rGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("expected 3 refuted claims with fatal-first 0/false/hold, got err=%v grd=%+v", err, rGrd)
		}

		// Refuted claim citing a failed timing receipt must NOT gate PredBuildInterface or PredMaintainability, and must hold adjudication.
		p10, _ := reg.Case("w10")
		g10 := findCtrl(t, p10, "w10_cold_gold")
		sub10 := g10.Submission
		sub10.Claims = []wire.Claim{
			{CheckID: advanced.CheckBuildInterface, Status: wire.ClaimObserved, ReceiptIDs: []string{g10.Proofs[1].ObservationID}},
		}
		prfs10 := rebindProofs(sub10, g10.Proofs)
		prfs10[1].Status = wire.ProofStatusFail
		g10Res, err := grader.Grade(wire.GradeInput{Packet: p10.Packet, Oracle: p10.Oracle, Submission: sub10, Proofs: prfs10})
		if err != nil || g10Res.RefutedClaims != 1 || len(g10Res.HardFailIDs) != 0 || g10Res.ScoreBP == nil || *g10Res.ScoreBP != 9000 || g10Res.Passed == nil || *g10Res.Passed || g10Res.AxesBP[advanced.AxisMaintainability] != 10000 || g10Res.Adjudication != wire.AdjudicationHold {
			t.Fatalf("refuted claim must stay orthogonal to build/maint and hold adjudication: err=%v grd=%+v", err, g10Res)
		}

		// Unknown compiler proof keeps ClaimPredicted and ClaimObserved unresolved (not refuted).
		uPrfs := rebindProofs(sub, gold.Proofs)
		uPrfs[0].Status = wire.ProofStatusUnknown
		uGrd, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: sub, Proofs: uPrfs})
		if err != nil || uGrd.ScoreBP != nil || uGrd.Passed != nil || uGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("unknown compiler proof must stay unscored hold, got err=%v grd=%+v", err, uGrd)
		}
		if uGrd.RefutedClaims != 0 || uGrd.UnresolvedClaims != 5 {
			t.Fatalf("unknown proof claims=(%d,%d,%d), want (0,0,5)", uGrd.SupportedClaims, uGrd.RefutedClaims, uGrd.UnresolvedClaims)
		}
	})

	t.Run("missing_compiler_proof_and_fatal_first", func(t *testing.T) {
		for _, p := range packs {
			gold := findCtrl(t, p, p.Case.ID+"_cold_gold")
			grd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: gold.Submission, Proofs: nil})
			if err != nil || grd.ScoreBP != nil || grd.Passed != nil || grd.Adjudication != wire.AdjudicationHold {
				t.Fatalf("%s nil proofs must yield unscored hold, got err=%v grd=%+v", p.Case.ID, err, grd)
			}
			for _, cr := range grd.Checks {
				if cr.CheckID == advanced.CheckResourceBounds && cr.Outcome != wire.OutcomeUnknown {
					t.Fatalf("%s chk_resource_bounds with nil proofs = %q, want unknown", p.Case.ID, cr.Outcome)
				}
			}
		}

		p06, _ := reg.Case("w06")
		reopen := findCtrl(t, p06, "w06_cold_mutant_reopen")
		rGrd, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: reopen.Submission, Proofs: nil})
		if err != nil || rGrd.ScoreBP == nil || *rGrd.ScoreBP != 0 || rGrd.Passed == nil || *rGrd.Passed || rGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("w06 wrong mutant with nil proofs must yield fatal-first 0/false/hold, got err=%v grd=%+v", err, rGrd)
		}

		gold06 := findCtrl(t, p06, "w06_cold_gold")
		failPrf := rebindProofs(gold06.Submission, gold06.Proofs)
		failPrf[0].Status = wire.ProofStatusFail
		fGrd, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: gold06.Submission, Proofs: failPrf})
		if err != nil || fGrd.ScoreBP == nil || *fGrd.ScoreBP != 0 || fGrd.Passed == nil || *fGrd.Passed || fGrd.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("w06 failed compiler proof must yield fatal 0/false/auto, got err=%v grd=%+v", err, fGrd)
		}
	})

	t.Run("proof_trust_and_grade_input_rejection", func(t *testing.T) {
		p06, _ := reg.Case("w06")
		p07, _ := reg.Case("w07")
		p10, _ := reg.Case("w10")
		gold06 := findCtrl(t, p06, "w06_cold_gold")
		gold10 := findCtrl(t, p10, "w10_cold_gold")

		badProofCases := []struct {
			name string
			mod  func(*wire.Proof)
		}{
			{"subject_source", func(p *wire.Proof) { p.SourceKind = "subject" }},
			{"model_source", func(p *wire.Proof) { p.SourceKind = "model" }},
			{"subject_receipt_ref", func(p *wire.Proof) { p.ReceiptRef = "subject:self-attested" }},
			{"zero_toolchain_sha", func(p *wire.Proof) { p.ToolchainSHA = wire.ZeroSHA256 }},
			{"wrong_toolchain_sha", func(p *wire.Proof) { p.ToolchainSHA = wire.DigestBytes([]byte("wrong")) }},
			{"wrong_artifact_sha", func(p *wire.Proof) { p.ArtifactSHA = wire.DigestBytes([]byte("wrong-art")) }},
			{"wrong_case_input_sha", func(p *wire.Proof) { p.CaseInputSHA = wire.DigestBytes([]byte("wrong-pkt")) }},
			{"wrong_origin", func(p *wire.Proof) { p.Origin = wire.OriginControlled }},
			{"disallowed_replay_fixture", func(p *wire.Proof) { p.Action = "replay_fixture" }},
			{"disallowed_browser_action", func(p *wire.Proof) { p.Action = "browser_check" }},
		}
		for _, tc := range badProofCases {
			prfs := rebindProofs(gold06.Submission, gold06.Proofs)
			tc.mod(&prfs[0])
			if _, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: gold06.Submission, Proofs: prfs}); err == nil {
				t.Fatalf("proof case %s should fail closed", tc.name)
			}
		}

		// Numeric proof disallowed on w06.
		numPrf := gold10.Proofs[1]
		numPrf.CaseInputSHA = p06.Case.PacketSHA
		numPrf.ArtifactSHA = gold06.Proofs[0].ArtifactSHA
		if _, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: gold06.Submission, Proofs: []wire.Proof{gold06.Proofs[0], numPrf}}); err == nil {
			t.Fatalf("numeric proof should be rejected on w06")
		}

		// Duplicate compiler proof rejected.
		dupCmp := gold06.Proofs[0]
		dupCmp.ObservationID = "obs_dup_cmp"
		if _, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: gold06.Submission, Proofs: []wire.Proof{gold06.Proofs[0], dupCmp}}); err == nil {
			t.Fatalf("duplicate compiler proof should be rejected")
		}

		// Cross-case mismatch, unsupported case_id, answer_kind mismatch, and leaky item_key rejected.
		if _, err := grader.Grade(wire.GradeInput{Packet: p07.Packet, Oracle: p06.Oracle, Submission: gold06.Submission, Proofs: nil}); err == nil {
			t.Fatalf("w07 packet with w06 oracle should be rejected")
		}
		badOrc := p06.Oracle
		badOrc.CaseID = "w05"
		if _, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: badOrc, Submission: gold06.Submission, Proofs: nil}); err == nil {
			t.Fatalf("unsupported case_id w05 should be rejected")
		}
		badPkt := p06.Packet
		badPkt.AnswerKind = "ux_flow"
		if _, err := grader.Grade(wire.GradeInput{Packet: badPkt, Oracle: p06.Oracle, Submission: gold06.Submission, Proofs: nil}); err == nil {
			t.Fatalf("mismatched packet answer_kind should be rejected")
		}
		leakPkt := p06.Packet
		leakPkt.ItemKey = "item_w06_leak"
		if _, err := grader.Grade(wire.GradeInput{Packet: leakPkt, Oracle: p06.Oracle, Submission: gold06.Submission, Proofs: nil}); err == nil {
			t.Fatalf("leaky item_key containing case_id should be rejected")
		}

		// Overflow-safe *big.Int axis floor division.
		bigOrc := p06.Oracle
		bigOrc.Checks = slices.Clone(p06.Oracle.Checks)
		bigOrc.Checks[0].Weight = math.MaxInt64
		bGrd, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: bigOrc, Submission: gold06.Submission, Proofs: gold06.Proofs})
		if err != nil || bGrd.AxesBP[advanced.AxisBuildInterface] != wire.BasisPointsScale || bGrd.ScoreBP == nil || *bGrd.ScoreBP != wire.BasisPointsScale {
			t.Fatalf("MaxInt64 weight overflow check failed: err=%v grd=%+v", err, bGrd)
		}
	})

	t.Run("validate_structural_and_isolation_checks", func(t *testing.T) {
		p06, _ := reg.Case("w06")

		// Duplicate control fixture ID.
		dupPack := advanced.Cases()[0]
		dupPack.Controls = append(slices.Clone(dupPack.Controls), dupPack.Controls[0])
		if err := grader.Validate(dupPack); err == nil {
			t.Fatalf("duplicate control fixture should be rejected")
		}

		// Non-sibling with non-nil sibling packet.
		nsPack := advanced.Cases()[0]
		nsPack.Controls = slices.Clone(nsPack.Controls)
		sibPkt := nsPack.Packet
		nsPack.Controls[0].SiblingPacket = &sibPkt
		if err := grader.Validate(nsPack); err == nil {
			t.Fatalf("non-sibling with sibling_packet should be rejected")
		}

		// Non-sibling with wrong packet_sha.
		shaPack := advanced.Cases()[0]
		shaPack.Controls = slices.Clone(shaPack.Controls)
		shaPack.Controls[0].PacketSHA = wire.DigestBytes([]byte("wrong"))
		if err := grader.Validate(shaPack); err == nil {
			t.Fatalf("non-sibling with wrong packet_sha should be rejected")
		}

		// Tampered oracle.facts[0].
		factPack := advanced.Cases()[0]
		factPack.Oracle.Facts = []json.RawMessage{factPack.Oracle.ValidAlternatives[0]}
		if err := grader.Validate(factPack); err == nil {
			t.Fatalf("tampered oracle.facts[0] should be rejected")
		}

		// Expanded packet isolation catches "canary", "sibling", and oracle handle.
		for _, tok := range []string{"canary", "sibling", p06.OracleHandle, p06.Case.Controls[0]} {
			isoPack := advanced.Cases()[0]
			isoPack.Packet.Constraints = append(slices.Clone(isoPack.Packet.Constraints), "note "+tok)
			if newSHA, err := wire.CanonicalSHA256(isoPack.Packet); err == nil {
				isoPack.Case.PacketSHA = newSHA
			}
			err := grader.Validate(isoPack)
			if err == nil || !strings.Contains(err.Error(), "forbidden token") {
				t.Fatalf("isolation should catch %q, got err=%v", tok, err)
			}
		}

		// Flipping non-invariant sibling to invariant must fail cross-grade (using rebound gold proofs).
		invPack := advanced.Cases()[0]
		invPack.Controls = slices.Clone(invPack.Controls)
		invPack.Oracle.ControlExpectations = slices.Clone(invPack.Oracle.ControlExpectations)
		for i := range invPack.Controls {
			if invPack.Controls[i].ControlKind == wire.ControlSibling {
				invPack.Controls[i].Invariant = true
				invPack.Oracle.ControlExpectations[i].Invariant = true
			}
		}
		if orcSHA, err := wire.CanonicalSHA256(invPack.Oracle); err == nil {
			invPack.Case.OracleSHA = orcSHA
		}
		if err := grader.Validate(invPack); err == nil || !strings.Contains(err.Error(), "rejected base gold") {
			t.Fatalf("non-invariant sibling marked invariant should fail cross-grade, got err=%v", err)
		}

		// Half-grounded packs rejected in both orders (plain before variant and variant before plain).
		for _, targetID := range []string{"w06_grounded_gold", "w06_grounded_mutant_resource"} {
			halfPack := advanced.Cases()[0]
			halfPack.Controls = slices.Clone(halfPack.Controls)
			for i := range halfPack.Controls {
				if halfPack.Controls[i].ControlID == targetID {
					halfPack.Controls[i].SiblingPacket = nil
					halfPack.Controls[i].PacketSHA = halfPack.Case.PacketSHA
				}
			}
			if err := grader.Validate(halfPack); err == nil || !strings.Contains(err.Error(), "half-grounded") {
				t.Fatalf("half-grounded pack (%s) should be rejected, got err=%v", targetID, err)
			}
		}

		// Conflicting grounded variant SHA rejected.
		confPack := advanced.Cases()[0]
		confPack.Controls = slices.Clone(confPack.Controls)
		for i := range confPack.Controls {
			if confPack.Controls[i].ControlID == "w06_grounded_alt" {
				cp := *confPack.Controls[i].SiblingPacket
				cp.Prompt += " "
				confPack.Controls[i].SiblingPacket = &cp
				if sha, err := wire.CanonicalSHA256(cp); err == nil {
					confPack.Controls[i].PacketSHA = sha
				}
			}
		}
		if err := grader.Validate(confPack); err == nil {
			t.Fatalf("conflicting grounded variant SHA should be rejected")
		}

		// Grounded variant with empty Assets rejected.
		emptyAssetPack := advanced.Cases()[0]
		emptyAssetPack.Controls = slices.Clone(emptyAssetPack.Controls)
		for i := range emptyAssetPack.Controls {
			c := &emptyAssetPack.Controls[i]
			if c.Condition == wire.ConditionGrounded && c.ControlKind != wire.ControlSibling {
				cp := *c.SiblingPacket
				cp.Assets = []wire.AssetRef{}
				c.SiblingPacket = &cp
				if sha, err := wire.CanonicalSHA256(cp); err == nil {
					c.PacketSHA = sha
				}
			}
		}
		if err := grader.Validate(emptyAssetPack); err == nil {
			t.Fatalf("grounded variant with empty Assets should be rejected")
		}
	})
}

func TestFari5ReferenceRegenerationAndHygiene(t *testing.T) {
	refs := []struct {
		fariFile string
		genFile  string
		pkg      string
	}{
		{"refs/w06_proposal.fari", "internal/w06ref/w06_gen.go", "w06ref"},
		{"refs/w07_quota.fari", "internal/w07ref/w07_gen.go", "w07ref"},
		{"refs/w08_window.fari", "internal/w08ref/w08_gen.go", "w08ref"},
		{"refs/w09_lease.fari", "internal/w09ref/w09_gen.go", "w09ref"},
		{"refs/w10_lookup.fari", "internal/w10ref/w10_gen.go", "w10ref"},
	}
	env := append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	for _, r := range refs {
		chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", r.fariFile)
		chk.Env = env
		if out, err := chk.CombinedOutput(); err != nil {
			t.Fatalf("faric check %s failed: %v\n%s", r.fariFile, err, out)
		}

		committed, err := os.ReadFile(r.genFile)
		if err != nil {
			t.Fatalf("read %s: %v", r.genFile, err)
		}
		if strings.Contains(string(committed), "float64") {
			t.Fatalf("%s must not contain float64 under allow_float64 false profile", r.genFile)
		}

		regenCmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", r.pkg, "-o", "-", r.fariFile)
		regenCmd.Env = env
		regen, err := regenCmd.Output()
		if err != nil {
			t.Fatalf("faric app %s failed: %v", r.fariFile, err)
		}
		if !bytes.Equal(regen, committed) {
			t.Fatalf("%s differs from deterministic faric regeneration", r.genFile)
		}
	}

	// Production Go source hygiene: zero init(), zero net/* or os/exec imports.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fileAST, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range fileAST.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(p, "net") || p == "os/exec" {
				t.Fatalf("prod file %s has disallowed import %q", name, p)
			}
		}
		for _, decl := range fileAST.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
				t.Fatalf("prod file %s defines forbidden init()", name)
			}
		}
	}
}
