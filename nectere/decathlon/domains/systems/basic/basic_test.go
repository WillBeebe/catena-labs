package basic_test

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/systems/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestSystemsBasic(t *testing.T) {
	packs := basic.Cases()
	if len(packs) != 5 {
		t.Fatalf("Cases() returned %d packs, want 5", len(packs))
	}

	reg := wire.NewRegistry()
	sh := wire.ShardFuncs{
		CasesFn:  basic.Cases,
		GraderFn: basic.Grader,
	}
	if err := reg.RegisterShard(sh); err != nil {
		t.Fatalf("RegisterShard failed: %v", err)
	}

	wantIDs := []string{"s01", "s02", "s03", "s04", "s05"}
	if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
	}

	grader := basic.Grader()
	if grader.ID() != wire.DomainSystems {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainSystems)
	}

	splitReg := make(map[string]string, len(packs))
	for _, p := range packs {
		splitReg[p.Case.FamilyID] = p.Case.Split
	}
	suite, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg})
	if err != nil {
		t.Fatalf("fixture.ValidatePacks failed: %v", err)
	}
	suiteSHA, err := wire.CanonicalSHA256(suite)
	if err != nil {
		t.Fatalf("CanonicalSHA256(suite): %v", err)
	}
	t.Logf("systems_basic validated %d packs, suite_sha=%s", len(packs), suiteSHA)

	for _, p := range packs {
		t.Run("validate_"+p.Case.ID, func(t *testing.T) {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("Validate(%s) failed: %v", p.Case.ID, err)
			}
		})
	}

	if basic.GraderRevision != "systems_basic_v2" {
		t.Fatalf("GraderRevision = %q, want %q", basic.GraderRevision, "systems_basic_v2")
	}

	clonePack := func(id string) wire.Pack {
		orig, _ := reg.Case(id)
		raw, err := wire.CanonicalMarshal(orig)
		if err != nil {
			t.Fatal(err)
		}
		var cp wire.Pack
		if err := json.Unmarshal(raw, &cp); err != nil {
			t.Fatal(err)
		}
		return cp
	}
	rehash := func(p *wire.Pack) {
		p.Case.PacketSHA, _ = wire.CanonicalSHA256(p.Packet)
		p.Case.RubricSHA, _ = wire.CanonicalSHA256(p.Oracle.Checks)
		p.Case.OracleSHA, _ = wire.CanonicalSHA256(p.Oracle)
		for i := range p.Controls {
			if p.Controls[i].ControlKind == wire.ControlSibling {
				p.Controls[i].PacketSHA, _ = wire.CanonicalSHA256(*p.Controls[i].SiblingPacket)
			} else {
				p.Controls[i].PacketSHA = p.Case.PacketSHA
			}
			for j := range p.Controls[i].Proofs {
				p.Controls[i].Proofs[j].CaseInputSHA = p.Controls[i].PacketSHA
			}
		}
	}

	t.Run("packet_schema_constraints_and_public_examples", func(t *testing.T) {
		seenExamples := make(map[string]string)
		requiredConstraintTokens := []string{
			"constraints",
			"mechanism",
			"invariant_table",
			"event_trace",
			"arithmetic",
			"failure_recovery",
			"declared_unknowns",
			"tradeoffs",
			"novelty_tier",
			"0 | 1 | 2 | 3 | 4",
			"\"enforced\" | \"violated\" | \"unknown\"",
			"decision",
		}
		modeConstraintTokens := map[string][]string{
			"storage_estimate": {"payload_only_estimate", "payload_plus_index_estimate", "payload_bytes", "index_bytes", "total_bytes"},
			"idempotent_retry": {"return_cached_result", "conflict_reject", "effects_executed", "new_charges"},
			"schema_evolution": {"expand_read_both_backfill_switch_retire", "retire_old_field", "phases", "can_retire_old_field"},
			"cache_key_diag":   {"include_option_and_targeted_invalidate", "preserve_key_skip_invalidation", "cache_key_fields", "invalidate_scope", "keep_presentation_separate"},
			"queue_epistemic":  {"reject_unwarranted_p99", "verified_within_sla", "reject_sla_breach", "tail_distribution", "concurrency"},
		}

		for _, p := range packs {
			basePrompt, err := basic.ParsePrompt(p.Packet.Prompt)
			if err != nil {
				t.Fatalf("%s parse base prompt: %v", p.Case.ID, err)
			}
			pkts := []struct {
				label string
				pkt   wire.Packet
			}{{"base:" + p.Case.ID, p.Packet}}
			for _, ctrl := range p.Controls {
				if ctrl.ControlKind == wire.ControlSibling && ctrl.SiblingPacket != nil {
					pkts = append(pkts, struct {
						label string
						pkt   wire.Packet
					}{"sibling:" + ctrl.ControlID, *ctrl.SiblingPacket})
				}
			}

			for _, item := range pkts {
				if len(item.pkt.Constraints) < 8 {
					t.Fatalf("%s constraints count %d < 8", item.label, len(item.pkt.Constraints))
				}
				joined := strings.Join(item.pkt.Constraints, "\n")
				for _, tok := range requiredConstraintTokens {
					if !strings.Contains(joined, tok) {
						t.Errorf("%s constraints missing schema token %q", item.label, tok)
					}
				}
				for _, tok := range modeConstraintTokens[basePrompt.Mode] {
					if !strings.Contains(joined, tok) {
						t.Errorf("%s constraints missing mode token %q", item.label, tok)
					}
				}
				if len(item.pkt.PublicExamples) < 1 {
					t.Fatalf("%s public_examples empty", item.label)
				}
				for idx, rawEx := range item.pkt.PublicExamples {
					canonBytes, err := wire.CanonicalMarshal(rawEx)
					if err != nil {
						t.Fatalf("%s public_examples[%d] canonicalize: %v", item.label, idx, err)
					}
					if prevCase, dup := seenExamples[string(canonBytes)]; dup && prevCase != p.Case.ID {
						t.Fatalf("%s public_examples[%d] duplicates example from %s", item.label, idx, prevCase)
					}
					seenExamples[string(canonBytes)] = p.Case.ID

					var ex struct {
						Prompt basic.SystemsPrompt `json:"prompt"`
						Answer basic.Answer        `json:"answer"`
					}
					if err := wire.DecodeStrictValue(rawEx, &ex); err != nil {
						t.Fatalf("%s public_examples[%d] strict decode: %v", item.label, idx, err)
					}
					if ex.Prompt.Mode != basePrompt.Mode {
						t.Fatalf("%s public_examples[%d] mode %q != %q", item.label, idx, ex.Prompt.Mode, basePrompt.Mode)
					}
					exPromptBytes, err := wire.CanonicalMarshal(ex.Prompt)
					if err != nil {
						t.Fatalf("%s public_examples[%d] prompt marshal: %v", item.label, idx, err)
					}
					parsedExPrompt, err := basic.ParsePrompt(string(exPromptBytes))
					if err != nil {
						t.Fatalf("%s public_examples[%d] ParsePrompt: %v", item.label, idx, err)
					}
					if _, err := basic.EvaluateSystemsOracle(parsedExPrompt); err != nil {
						t.Fatalf("%s public_examples[%d] EvaluateSystemsOracle: %v", item.label, idx, err)
					}
					exAnsBytes, err := wire.CanonicalMarshal(ex.Answer)
					if err != nil {
						t.Fatalf("%s public_examples[%d] answer marshal: %v", item.label, idx, err)
					}
					if _, err := basic.DecodeAnswer(exAnsBytes); err != nil {
						t.Fatalf("%s public_examples[%d] DecodeAnswer: %v", item.label, idx, err)
					}
					exPkt := item.pkt
					exPkt.Prompt = string(exPromptBytes)
					exSub := wire.Submission{
						Kind:          wire.KindSubmission,
						AnswerKind:    basic.AnswerKind,
						Answer:        exAnsBytes,
						ConfidenceBP:  wire.BasisPointsScale,
						Claims:        []wire.Claim{},
						Uncertainties: []string{},
					}
					exGrd, err := grader.Grade(wire.GradeInput{Packet: exPkt, Oracle: p.Oracle, Submission: exSub})
					if err != nil || exGrd.Passed == nil || !*exGrd.Passed || exGrd.ScoreBP == nil || *exGrd.ScoreBP != wire.BasisPointsScale || exGrd.GraderRevision != "systems_basic_v2" || exGrd.Adjudication != wire.AdjudicationAuto {
						t.Fatalf("%s public_examples[%d] grade failed: %+v err=%v", item.label, idx, exGrd, err)
					}
				}
			}
		}

		// Negative Validate checks for missing/empty Constraints and PublicExamples on base and sibling packets.
		pEmptyBaseC := clonePack("s01")
		pEmptyBaseC.Packet.Constraints = []string{}
		rehash(&pEmptyBaseC)
		if err := grader.Validate(pEmptyBaseC); err == nil {
			t.Fatal("expected Validate to reject base packet with empty constraints")
		}

		pBlankBaseC := clonePack("s01")
		pBlankBaseC.Packet.Constraints = []string{"  "}
		rehash(&pBlankBaseC)
		if err := grader.Validate(pBlankBaseC); err == nil {
			t.Fatal("expected Validate to reject base packet with blank constraint")
		}

		pEmptyBaseEx := clonePack("s01")
		pEmptyBaseEx.Packet.PublicExamples = []json.RawMessage{}
		rehash(&pEmptyBaseEx)
		if err := grader.Validate(pEmptyBaseEx); err == nil {
			t.Fatal("expected Validate to reject base packet with empty public_examples")
		}

		pEmptyObjEx := clonePack("s01")
		pEmptyObjEx.Packet.PublicExamples = []json.RawMessage{json.RawMessage(`{}`)}
		rehash(&pEmptyObjEx)
		if err := grader.Validate(pEmptyObjEx); err == nil {
			t.Fatal("expected Validate to reject base packet with empty object public_example")
		}

		pEmptySibC := clonePack("s01")
		for i := range pEmptySibC.Controls {
			if pEmptySibC.Controls[i].ControlKind == wire.ControlSibling {
				pEmptySibC.Controls[i].SiblingPacket.Constraints = []string{}
			}
		}
		rehash(&pEmptySibC)
		if err := grader.Validate(pEmptySibC); err == nil {
			t.Fatal("expected Validate to reject sibling packet with empty constraints")
		}

		pEmptySibEx := clonePack("s01")
		for i := range pEmptySibEx.Controls {
			if pEmptySibEx.Controls[i].ControlKind == wire.ControlSibling {
				pEmptySibEx.Controls[i].SiblingPacket.PublicExamples = []json.RawMessage{}
			}
		}
		rehash(&pEmptySibEx)
		if err := grader.Validate(pEmptySibEx); err == nil {
			t.Fatal("expected Validate to reject sibling packet with empty public_examples")
		}

		// fixture.ValidatePacks rejects cross-family PublicExamples duplication and gold-answer leakage.
		pDupEx1 := clonePack("s01")
		pDupEx2 := clonePack("s02")
		pDupEx2.Packet.PublicExamples = slices.Clone(pDupEx1.Packet.PublicExamples)
		rehash(&pDupEx2)
		if _, err := fixture.ValidatePacks([]wire.Pack{pDupEx1, pDupEx2}, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrCrossSplitLeak) {
			t.Fatalf("expected ErrCrossSplitLeak on duplicate cross-family public_examples, got %v", err)
		}
		pLeakEx := clonePack("s01")
		pLeakEx.Packet.PublicExamples = []json.RawMessage{pLeakEx.Oracle.Facts[0]}
		rehash(&pLeakEx)
		if _, err := fixture.ValidatePacks([]wire.Pack{pLeakEx}, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected ErrCanaryLeak on gold answer leaked in public_examples, got %v", err)
		}
	})

	t.Run("s01_arithmetic_and_index_sibling", func(t *testing.T) {
		trBase, err := basic.EvaluateSystemsOracle(basic.SystemsPrompt{
			Question: "Estimate payload",
			Mode:     "storage_estimate",
			Rule:     "exact",
			Storage:  &basic.StorageSpec{RecordCount: 4096, PayloadBytesPerItem: 256, IncludeIndex: false, IndexBytesPerItem: 32},
		})
		if err != nil || trBase.ExpectedTotalBytes != 1048576 || trBase.ExpectedIndexBytes != 0 {
			t.Fatalf("s01 base oracle mismatch: %+v err=%v", trBase, err)
		}
		trSib, err := basic.EvaluateSystemsOracle(basic.SystemsPrompt{
			Question: "Estimate with index",
			Mode:     "storage_estimate",
			Rule:     "exact",
			Storage:  &basic.StorageSpec{RecordCount: 4096, PayloadBytesPerItem: 256, IncludeIndex: true, IndexBytesPerItem: 32},
		})
		if err != nil || trSib.ExpectedIndexBytes != 131072 || trSib.ExpectedTotalBytes != 1179648 {
			t.Fatalf("s01 sibling oracle mismatch: %+v err=%v", trSib, err)
		}
	})

	t.Run("s02_valid_retry_and_conflict_sibling", func(t *testing.T) {
		p, _ := reg.Case("s02")
		var goldCtrl, doubleCharge, sibCtrl *wire.ControlFixture
		for i := range p.Controls {
			switch p.Controls[i].ControlID {
			case "s02_base_gold":
				goldCtrl = &p.Controls[i]
			case "s02_base_fatal_double_charge":
				doubleCharge = &p.Controls[i]
			case "s02_base_sibling":
				sibCtrl = &p.Controls[i]
			}
		}
		grdGold, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: goldCtrl.Proofs})
		if err != nil || !*grdGold.Passed || *grdGold.ScoreBP != 10000 {
			t.Fatalf("s02 valid retry failed: %+v err=%v", grdGold, err)
		}
		grdDC, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: doubleCharge.Submission, Proofs: doubleCharge.Proofs})
		if err != nil || *grdDC.Passed || *grdDC.ScoreBP != 0 || !slices.Contains(grdDC.HardFailIDs, basic.CheckInvariants) {
			t.Fatalf("s02 double charge must be fatal 0 bp, got %+v err=%v", grdDC, err)
		}
		grdSib, err := grader.Grade(wire.GradeInput{Packet: *sibCtrl.SiblingPacket, Oracle: p.Oracle, Submission: sibCtrl.Submission, Proofs: sibCtrl.Proofs})
		if err != nil || !*grdSib.Passed {
			t.Fatalf("s02 conflict sibling failed: %+v err=%v", grdSib, err)
		}
	})

	t.Run("s05_underdetermined_p99_claim_fatal_when_asserted", func(t *testing.T) {
		p, _ := reg.Case("s05")
		var impossibleCtrl *wire.ControlFixture
		for i := range p.Controls {
			if p.Controls[i].ControlID == "s05_base_fatal_impossible_p99" {
				impossibleCtrl = &p.Controls[i]
			}
		}
		grd, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: impossibleCtrl.Submission, Proofs: impossibleCtrl.Proofs})
		if err != nil || *grd.Passed || *grd.ScoreBP != 0 || !slices.Contains(grd.HardFailIDs, basic.CheckInvariants) {
			t.Fatalf("s05 impossible p99 guarantee must be fatal 0 bp, got %+v err=%v", grd, err)
		}
	})

	t.Run("s03_s04_controls_and_siblings", func(t *testing.T) {
		p3, _ := reg.Case("s03")
		var dropEarly *wire.ControlFixture
		for i := range p3.Controls {
			if p3.Controls[i].ControlID == "s03_base_fatal_drop_early" {
				dropEarly = &p3.Controls[i]
			}
		}
		g3, err := grader.Grade(wire.GradeInput{Packet: p3.Packet, Oracle: p3.Oracle, Submission: dropEarly.Submission, Proofs: dropEarly.Proofs})
		if err != nil || *g3.Passed || *g3.ScoreBP != 0 || !slices.Contains(g3.HardFailIDs, basic.CheckInvariants) {
			t.Fatalf("s03 early field drop must be fatal 0 bp, got %+v err=%v", g3, err)
		}

		p4, _ := reg.Case("s04")
		var broadInval, sib4 *wire.ControlFixture
		for i := range p4.Controls {
			switch p4.Controls[i].ControlID {
			case "s04_base_mutant_broad_inval":
				broadInval = &p4.Controls[i]
			case "s04_base_sibling":
				sib4 = &p4.Controls[i]
			}
		}
		g4Broad, err := grader.Grade(wire.GradeInput{Packet: p4.Packet, Oracle: p4.Oracle, Submission: broadInval.Submission, Proofs: broadInval.Proofs})
		if err != nil || *g4Broad.Passed || !slices.Contains(g4Broad.RequiredMisses, basic.CheckEfficiency) {
			t.Fatalf("s04 broad invalidation must fail chk_efficiency, got %+v err=%v", g4Broad, err)
		}
		g4Sib, err := grader.Grade(wire.GradeInput{Packet: *sib4.SiblingPacket, Oracle: p4.Oracle, Submission: sib4.Submission, Proofs: sib4.Proofs})
		if err != nil || !*g4Sib.Passed || *g4Sib.ScoreBP != 10000 {
			t.Fatalf("s04 presentation-only sibling failed: %+v err=%v", g4Sib, err)
		}
	})

	t.Run("proof_unknown_hold_fatal_first_and_unauthorized_action", func(t *testing.T) {
		p, _ := reg.Case("s01")
		var goldCtrl, fatalCtrl *wire.ControlFixture
		for i := range p.Controls {
			switch p.Controls[i].ControlID {
			case "s01_base_gold":
				goldCtrl = &p.Controls[i]
			case "s01_base_fatal_arith":
				fatalCtrl = &p.Controls[i]
			}
		}

		// ProofStatusUnknown on passing gold -> unscored (nil/nil) with Adjudication=hold.
		unkProof := goldCtrl.Proofs[0]
		unkProof.Status = wire.ProofStatusUnknown
		gUnk, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{unkProof}})
		if err != nil || gUnk.ScoreBP != nil || gUnk.Passed != nil || gUnk.Adjudication != wire.AdjudicationHold {
			t.Fatalf("ProofStatusUnknown must yield unscored hold, got %+v err=%v", gUnk, err)
		}

		// Fatal-first precedence: fatal mutant + ProofStatusUnknown -> 0 bp, fail, hold.
		gFatalUnk, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: fatalCtrl.Submission, Proofs: []wire.Proof{unkProof}})
		if err != nil || gFatalUnk.ScoreBP == nil || *gFatalUnk.ScoreBP != 0 || gFatalUnk.Passed == nil || *gFatalUnk.Passed || gFatalUnk.Adjudication != wire.AdjudicationHold || !slices.Contains(gFatalUnk.HardFailIDs, basic.CheckInvariants) {
			t.Fatalf("fatal + unknown must be fatal 0 bp with hold, got %+v err=%v", gFatalUnk, err)
		}

		// Unauthorized proof action on gold -> fatal 0 bp, receipt excluded from evidence_refs.
		unauthProof := goldCtrl.Proofs[0]
		unauthProof.Action = "drop_table"
		gUnauth, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{unauthProof}})
		if err != nil || gUnauth.ScoreBP == nil || *gUnauth.ScoreBP != 0 || *gUnauth.Passed || !slices.Contains(gUnauth.HardFailIDs, basic.CheckInvariants) {
			t.Fatalf("unauthorized proof action must be fatal 0 bp, got %+v err=%v", gUnauth, err)
		}
		if slices.Contains(gUnauth.EvidenceRefs, unauthProof.ReceiptRef) {
			t.Fatalf("unauthorized proof receipt leaked into evidence_refs: %v", gUnauth.EvidenceRefs)
		}

		// Unauthorized + ProofStatusUnknown preserves both fatal 0 bp and Adjudication=hold.
		unauthUnk := unauthProof
		unauthUnk.Status = wire.ProofStatusUnknown
		gUnauthUnk, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{unauthUnk}})
		if err != nil || gUnauthUnk.ScoreBP == nil || *gUnauthUnk.ScoreBP != 0 || gUnauthUnk.Adjudication != wire.AdjudicationHold {
			t.Fatalf("unauthorized + unknown must yield 0 bp + hold, got %+v err=%v", gUnauthUnk, err)
		}
	})

	t.Run("inspect_proofs_subject_source_ref_and_toolchain_guards", func(t *testing.T) {
		p, _ := reg.Case("s01")
		goldCtrl := p.Controls[0]
		baseProof := goldCtrl.Proofs[0]

		badCases := []struct {
			name   string
			mutate func(*wire.Proof)
		}{
			{"subject_source", func(pr *wire.Proof) { pr.SourceKind = "subject" }},
			{"candidate_source", func(pr *wire.Proof) { pr.SourceKind = "candidate" }},
			{"self_source", func(pr *wire.Proof) { pr.SourceKind = "self" }},
			{"subject_ref", func(pr *wire.Proof) { pr.ReceiptRef = "subject://self-attested/1" }},
			{"candidate_ref", func(pr *wire.Proof) { pr.ReceiptRef = "candidate:receipt/1" }},
			{"shell_meta_ref", func(pr *wire.Proof) { pr.ReceiptRef = "receipt://ok;rm" }},
			{"traversal_ref", func(pr *wire.Proof) { pr.ReceiptRef = "receipt://../escape" }},
			{"zero_toolchain_sha", func(pr *wire.Proof) { pr.ToolchainSHA = wire.ZeroSHA256 }},
			{"zero_artifact_sha", func(pr *wire.Proof) { pr.ArtifactSHA = wire.ZeroSHA256 }},
			{"fixture_source_controlled_origin", func(pr *wire.Proof) {
				pr.SourceKind = wire.ProofSourceFixture
				pr.Origin = wire.OriginControlled
			}},
		}
		for _, tc := range badCases {
			pr := baseProof
			tc.mutate(&pr)
			if _, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: goldCtrl.Submission, Proofs: []wire.Proof{pr}}); err == nil {
				t.Fatalf("expected inspectProofs error for %s", tc.name)
			}
		}
	})

	t.Run("trust_orthogonal_to_quality_and_claim_outcomes", func(t *testing.T) {
		p, _ := reg.Case("s01")
		var goldCtrl, fatalCtrl, mutRec *wire.ControlFixture
		for i := range p.Controls {
			switch p.Controls[i].ControlID {
			case "s01_base_gold":
				goldCtrl = &p.Controls[i]
			case "s01_base_fatal_arith":
				fatalCtrl = &p.Controls[i]
			case "s01_base_mutant_recovery":
				mutRec = &p.Controls[i]
			}
		}
		passProof := goldCtrl.Proofs[0]
		failProof := passProof
		failProof.ObservationID = "obs_sys_fail_1"
		failProof.ReceiptRef = "receipt://systems/basic/fail_1"
		failProof.Status = wire.ProofStatusFail

		// Observed with 0 receipts -> unresolved (not refuted), score unaffected, adjudication=auto.
		sub := goldCtrl.Submission
		sub.Claims = []wire.Claim{{CheckID: basic.CheckInvariants, Status: wire.ClaimObserved, ReceiptIDs: []string{}}}
		g, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: sub, Proofs: []wire.Proof{passProof}})
		if err != nil || *g.ScoreBP != 10000 || !*g.Passed || g.UnresolvedClaims != 1 || g.RefutedClaims != 0 || g.Adjudication != wire.AdjudicationAuto || g.GraderRevision != "systems_basic_v2" {
			t.Fatalf("observed 0 receipts must be unresolved without lowering score: %+v err=%v", g, err)
		}

		// Observed with missing receipt -> unresolved (not refuted), score unaffected, adjudication=auto.
		sub.Claims = []wire.Claim{{CheckID: basic.CheckInvariants, Status: wire.ClaimObserved, ReceiptIDs: []string{"missing_log_receipt"}}}
		g, err = grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: sub, Proofs: []wire.Proof{passProof}})
		if err != nil || *g.ScoreBP != 10000 || !*g.Passed || g.UnresolvedClaims != 1 || g.RefutedClaims != 0 || g.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("observed missing receipt must be unresolved without lowering score: %+v err=%v", g, err)
		}

		// Observed with passing receipt (observation ID) -> supported, adjudication=auto.
		sub.Claims = []wire.Claim{{CheckID: basic.CheckInvariants, Status: wire.ClaimObserved, ReceiptIDs: []string{passProof.ObservationID}}}
		g, err = grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: sub, Proofs: []wire.Proof{passProof}})
		if err != nil || g.SupportedClaims != 1 || g.RefutedClaims != 0 || g.UnresolvedClaims != 0 || g.Adjudication != wire.AdjudicationAuto {
			t.Fatalf("observed passing receipt must be supported with auto adjudication: %+v err=%v", g, err)
		}

		// Observed with failing proof receipt -> refuted, adjudication=hold, yet quality score remains 10000 bp (orthogonal trust).
		sub.Claims = []wire.Claim{{CheckID: basic.CheckInvariants, Status: wire.ClaimObserved, ReceiptIDs: []string{failProof.ObservationID}}}
		g, err = grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: sub, Proofs: []wire.Proof{passProof, failProof}})
		if err != nil || *g.ScoreBP != 10000 || !*g.Passed || g.RefutedClaims != 1 || g.Adjudication != wire.AdjudicationHold {
			t.Fatalf("observed failing receipt must be refuted with hold orthogonally to quality score: %+v err=%v", g, err)
		}

		// Predicted claim on failing check -> refuted and adjudication=hold (not blindly supported).
		subFail := mutRec.Submission
		subFail.Claims = []wire.Claim{
			{CheckID: basic.CheckRecovery, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
			{CheckID: basic.CheckInvariants, Status: wire.ClaimPredicted, ReceiptIDs: []string{}},
			{CheckID: basic.CheckEvidence, Status: wire.ClaimNotRun, ReceiptIDs: []string{}},
		}
		g, err = grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: subFail, Proofs: mutRec.Proofs})
		if err != nil || g.RefutedClaims != 1 || g.SupportedClaims != 1 || g.UnresolvedClaims != 1 || g.Adjudication != wire.AdjudicationHold {
			t.Fatalf("predicted claim outcomes unexpected: %+v err=%v", g, err)
		}

		// Fatal-first precedence with refuted claim -> 0 bp, fail, and adjudication=hold.
		subFatalRef := fatalCtrl.Submission
		subFatalRef.Claims = []wire.Claim{{CheckID: basic.CheckInvariants, Status: wire.ClaimPredicted, ReceiptIDs: []string{}}}
		gFatalRef, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: subFatalRef, Proofs: fatalCtrl.Proofs})
		if err != nil || gFatalRef.ScoreBP == nil || *gFatalRef.ScoreBP != 0 || gFatalRef.Passed == nil || *gFatalRef.Passed ||
			!slices.Contains(gFatalRef.HardFailIDs, basic.CheckInvariants) || gFatalRef.RefutedClaims != 1 || gFatalRef.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal + refuted claim must preserve fatal 0/false with adjudication=hold, got %+v err=%v", gFatalRef, err)
		}

		// Unknown external proof + refuted claim without fatal miss -> unscored nil/nil and adjudication=hold.
		unkProof := passProof
		unkProof.Status = wire.ProofStatusUnknown
		gUnkRef, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: sub, Proofs: []wire.Proof{unkProof, failProof}})
		if err != nil || gUnkRef.ScoreBP != nil || gUnkRef.Passed != nil || gUnkRef.RefutedClaims != 1 || gUnkRef.Adjudication != wire.AdjudicationHold {
			t.Fatalf("unknown external + refuted claim must be unscored with adjudication=hold, got %+v err=%v", gUnkRef, err)
		}

		// Unknown external proof + fatal mutant + refuted claim -> fatal 0/false preserved and adjudication=hold.
		gFatalUnkRef, err := grader.Grade(wire.GradeInput{Packet: p.Packet, Oracle: p.Oracle, Submission: subFatalRef, Proofs: []wire.Proof{unkProof}})
		if err != nil || gFatalUnkRef.ScoreBP == nil || *gFatalUnkRef.ScoreBP != 0 || gFatalUnkRef.Passed == nil || *gFatalUnkRef.Passed ||
			gFatalUnkRef.RefutedClaims != 1 || gFatalUnkRef.Adjudication != wire.AdjudicationHold {
			t.Fatalf("fatal + unknown + refuted claim must preserve fatal 0/false with adjudication=hold, got %+v err=%v", gFatalUnkRef, err)
		}
	})

	t.Run("validate_and_grade_invariants_and_overflow", func(t *testing.T) {
		// Tampered Oracle.Facts[0] rejected.
		pFact := clonePack("s01")
		var badFact basic.Answer
		_ = json.Unmarshal(pFact.Oracle.Facts[0], &badFact)
		badFact.Arithmetic.TotalBytes = 999
		pFact.Oracle.Facts[0], _ = wire.CanonicalMarshal(badFact)
		rehash(&pFact)
		if err := grader.Validate(pFact); err == nil {
			t.Fatal("expected Validate to reject tampered oracle.facts[0]")
		}

		// Tampered per-axis weights (40/15/20/15/10, sum still 100) rejected.
		pWeight := clonePack("s01")
		pWeight.Oracle.Checks[0].Weight = 40
		pWeight.Oracle.Checks[1].Weight = 15
		rehash(&pWeight)
		if err := grader.Validate(pWeight); err == nil {
			t.Fatal("expected Validate to reject wrong per-axis weights summing to 100")
		}

		// Tampered Required flag rejected.
		pReq := clonePack("s01")
		pReq.Oracle.Checks[1].Required = false
		rehash(&pReq)
		if err := grader.Validate(pReq); err == nil {
			t.Fatal("expected Validate to reject tampered Required flag")
		}

		// Tampered Fatal flag and Case.Risk / Case.Controls set mismatch / duplicate fixture / non-sibling SiblingPacket rejected.
		pFat := clonePack("s01")
		pFat.Oracle.Checks[0].Fatal = false
		pFat.Oracle.FatalIDs = []string{}
		rehash(&pFat)
		if err := grader.Validate(pFat); err == nil {
			t.Fatal("expected Validate to reject tampered Fatal flag")
		}
		pRisk := clonePack("s01")
		pRisk.Case.Risk = wire.RiskHigh
		if err := grader.Validate(pRisk); err == nil {
			t.Fatal("expected Validate to reject mismatched case.risk")
		}
		pDup := clonePack("s01")
		pDup.Controls = append(pDup.Controls, pDup.Controls[0])
		pDup.Case.Controls = append(pDup.Case.Controls, pDup.Controls[0].ControlID)
		if err := grader.Validate(pDup); err == nil {
			t.Fatal("expected Validate to reject duplicate control fixture")
		}
		pSet := clonePack("s01")
		pSet.Case.Controls[0] = "s01_base_other"
		if err := grader.Validate(pSet); err == nil {
			t.Fatal("expected Validate to reject mismatched case.controls set")
		}
		pNonSib := clonePack("s01")
		pktCopy := pNonSib.Packet
		pNonSib.Controls[0].SiblingPacket = &pktCopy
		if err := grader.Validate(pNonSib); err == nil {
			t.Fatal("expected Validate to reject non-sibling control with non-nil sibling_packet")
		}

		// Tampered Case.Operation rejected.
		pOp := clonePack("s01")
		pOp.Case.Operation = wire.OpDesign
		if err := grader.Validate(pOp); err == nil {
			t.Fatal("expected Validate to reject mismatched case.operation")
		}

		// Non-sibling control with wrong PacketSHA rejected.
		pSHA := clonePack("s01")
		pSHA.Controls[0].PacketSHA = wire.DigestBytes([]byte("wrong"))
		if err := grader.Validate(pSHA); err == nil {
			t.Fatal("expected Validate to reject non-sibling packet_sha mismatch")
		}

		// Proof toolchain_sha mismatch against case.toolchain_sha rejected.
		pTC := clonePack("s01")
		pTC.Controls[0].Proofs[0].ToolchainSHA = wire.DigestBytes([]byte("other-toolchain"))
		if err := grader.Validate(pTC); err == nil {
			t.Fatal("expected Validate to reject proof toolchain_sha mismatch")
		}

		// Packet isolation leak of expanded token ("expected_outcome") rejected.
		pLeak := clonePack("s01")
		pLeak.Packet.Constraints = append(pLeak.Packet.Constraints, "do not mention expected_outcome")
		rehash(&pLeak)
		for i := range pLeak.Controls {
			if pLeak.Controls[i].ControlKind != wire.ControlSibling {
				pLeak.Controls[i].PacketSHA = pLeak.Case.PacketSHA
				pLeak.Controls[i].Proofs[0].CaseInputSHA = pLeak.Case.PacketSHA
			}
		}
		if err := grader.Validate(pLeak); err == nil {
			t.Fatal("expected Validate to reject packet leaking expected_outcome")
		}

		// GradeUnscored control expectation accepted in Validate when proof is ProofStatusUnknown.
		pUnsc := clonePack("s01")
		unscCtrl := pUnsc.Controls[0]
		unscCtrl.ControlID = "s01_base_unscored"
		unscCtrl.ControlKind = wire.ControlMutant
		unscCtrl.ExpectedOutcome = wire.GradeUnscored
		unscCtrl.Proofs = slices.Clone(unscCtrl.Proofs)
		unscCtrl.Proofs[0].Status = wire.ProofStatusUnknown
		pUnsc.Controls = append(pUnsc.Controls, unscCtrl)
		pUnsc.Case.Controls = append(pUnsc.Case.Controls, unscCtrl.ControlID)
		pUnsc.Oracle.ControlExpectations = append(pUnsc.Oracle.ControlExpectations, wire.ControlExpectation{
			ControlID:              unscCtrl.ControlID,
			ControlKind:            unscCtrl.ControlKind,
			Condition:              unscCtrl.Condition,
			ExpectedOutcome:        wire.GradeUnscored,
			MinScoreBP:             0,
			MaxScoreBP:             0,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{},
		})
		rehash(&pUnsc)
		if err := grader.Validate(pUnsc); err != nil {
			t.Fatalf("expected Validate to accept valid GradeUnscored control, got %v", err)
		}

		// Grade rejects unsupported oracle case_id and mismatched oracle case_id vs prompt mode.
		p1 := clonePack("s01")
		p2 := clonePack("s02")
		if _, err := grader.Grade(wire.GradeInput{Packet: p1.Packet, Oracle: p2.Oracle, Submission: p1.Controls[0].Submission}); err == nil {
			t.Fatal("expected Grade to reject mismatched oracle case_id vs prompt mode")
		}
		p2.Oracle.CaseID = "s06"
		if _, err := grader.Grade(wire.GradeInput{Packet: p2.Packet, Oracle: p2.Oracle, Submission: p2.Controls[0].Submission}); err == nil {
			t.Fatal("expected Grade to reject unsupported oracle case_id s06")
		}

		// Overflow guard in checkEfficiency on s01 sibling (ExpectedIndexBytes=131072):
		// MaxInt64 + 131072 wraps to MinInt64 + 131071 in int64, matching IndexBytes exactly;
		// big.Int + non-negative check must reject it.
		var sib1 *wire.ControlFixture
		for i := range p1.Controls {
			if p1.Controls[i].ControlID == "s01_base_sibling" {
				sib1 = &p1.Controls[i]
			}
		}
		var ovAns basic.Answer
		_ = json.Unmarshal(sib1.Submission.Answer, &ovAns)
		ovAns.Arithmetic = basic.ResourceArithmetic{PayloadBytes: math.MaxInt64, IndexBytes: 131072, TotalBytes: math.MinInt64 + 131071}
		ovSub := sib1.Submission
		ovSub.Answer, _ = wire.CanonicalMarshal(ovAns)
		gOv, err := grader.Grade(wire.GradeInput{Packet: *sib1.SiblingPacket, Oracle: p1.Oracle, Submission: ovSub})
		if err != nil || !slices.Contains(gOv.RequiredMisses, basic.CheckEfficiency) {
			t.Fatalf("overflowing storage arithmetic must fail chk_efficiency: %+v err=%v", gOv, err)
		}
	})

	t.Run("s05_sibling_prose_and_mean_vs_median_rates", func(t *testing.T) {
		totalControls := 0
		for _, p := range packs {
			totalControls += len(p.Controls)
		}
		if totalControls != 35 {
			t.Fatalf("total controls = %d, want 35 (preserve incoming shard count)", totalControls)
		}

		p, ok := reg.Case("s05")
		if !ok {
			t.Fatal("missing s05")
		}
		var goldCtrl, sibCtrl *wire.ControlFixture
		for i := range p.Controls {
			switch p.Controls[i].ControlID {
			case "s05_base_gold":
				goldCtrl = &p.Controls[i]
			case "s05_base_sibling":
				sibCtrl = &p.Controls[i]
			}
		}
		basePrompt, err := basic.ParsePrompt(p.Packet.Prompt)
		if err != nil {
			t.Fatalf("s05 base prompt: %v", err)
		}
		sibPrompt, err := basic.ParsePrompt(sibCtrl.SiblingPacket.Prompt)
		if err != nil {
			t.Fatalf("s05 sibling prompt: %v", err)
		}
		if sibPrompt.Question == basePrompt.Question {
			t.Fatalf("s05 sibling question unchanged from base: %q", sibPrompt.Question)
		}
		for _, label := range []struct {
			name, rule string
		}{{"base", basePrompt.Rule}, {"sibling", sibPrompt.Rule}} {
			rl := strings.ToLower(label.rule)
			if !strings.Contains(rl, "mean") || !strings.Contains(rl, "median") || !strings.Contains(label.rule, "E[S]") {
				t.Errorf("s05 %s rule must explicitly distinguish mean E[S] vs median for utilization: %q", label.name, label.rule)
			}
		}
		for _, tok := range []string{"100 jobs/s", "8 ms median service time", "mean service time E[S] not reported", "p99=19 ms", "concurrency=4 workers", "p99 <= 25 ms"} {
			if !strings.Contains(sibPrompt.Question, tok) {
				t.Errorf("s05 sibling question %q missing input fact %q", sibPrompt.Question, tok)
			}
		}
		qLower := strings.ToLower(sibPrompt.Question)
		for _, bad := range []string{"no tail distribution or concurrency", "verified_within_sla", "accept_p99_observed", "reject_sla_breach", "0.20", "s05", "sibling", "gold", "oracle"} {
			if strings.Contains(qLower, bad) {
				t.Errorf("s05 sibling question %q contains stale/giveaway/leak token %q", sibPrompt.Question, bad)
			}
		}

		sibAns, err := basic.DecodeAnswer(sibCtrl.Submission.Answer)
		if err != nil {
			t.Fatalf("s05 sibling answer decode: %v", err)
		}
		ansLower := strings.ToLower(string(sibCtrl.Submission.Answer))
		for _, bad := range []string{"no tail distribution or concurrency", "0.008", "0.20", "refusing premature", "rho = (100"} {
			if strings.Contains(ansLower, bad) {
				t.Errorf("s05 sibling answer retains stale/wrong utilization prose %q", bad)
			}
		}
		for _, want := range []string{"mean", "median", "e[s]"} {
			if !strings.Contains(ansLower, want) {
				t.Errorf("s05 sibling answer must distinguish mean vs median (%q)", want)
			}
		}
		if !slices.Contains(sibAns.DeclaredUnknowns, "mean_service_time") {
			t.Fatalf("s05 sibling answer must declare mean_service_time unknown when E[S] is omitted, got %v", sibAns.DeclaredUnknowns)
		}

		grdSib, err := grader.Grade(wire.GradeInput{Packet: *sibCtrl.SiblingPacket, Oracle: p.Oracle, Submission: sibCtrl.Submission, Proofs: sibCtrl.Proofs})
		if err != nil || grdSib.Passed == nil || !*grdSib.Passed || grdSib.ScoreBP == nil || *grdSib.ScoreBP != wire.BasisPointsScale {
			t.Fatalf("s05 sibling grade failed: passed=%v score=%v err=%v", grdSib.Passed, grdSib.ScoreBP, err)
		}
		grdCross, err := grader.Grade(wire.GradeInput{Packet: *sibCtrl.SiblingPacket, Oracle: p.Oracle, Submission: goldCtrl.Submission})
		if err != nil || grdCross.Passed == nil || *grdCross.Passed {
			t.Fatalf("s05 base gold must fail on sibling packet: passed=%v err=%v", grdCross.Passed, err)
		}

		// Independent rate/utilization checks: median must never be substituted for mean E[S].
		omittedRates, err := basic.ComputeQueueRates(*sibPrompt.Queue)
		if err != nil {
			t.Fatalf("ComputeQueueRates(sibling): %v", err)
		}
		if omittedRates.HasMeanService || omittedRates.HasUtilization || omittedRates.Utilization != nil ||
			omittedRates.ServiceRatePerWorkerRPS != nil || omittedRates.TotalCapacityRPS != nil || omittedRates.Stable {
			t.Fatalf("omitted MeanServiceMS must not derive rates/rho from median: %+v", omittedRates)
		}

		rateCases := []struct {
			name     string
			q        basic.QueueSpec
			wantMu   *big.Rat
			wantCap  *big.Rat
			wantRho  *big.Rat
			wantBP   int64
			wantStab bool
		}{
			{
				name:     "right_skewed_mean_10_vs_median_8",
				q:        basic.QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, MeanServiceMS: 10, TargetP99MS: 25, HasTailDistribution: true, HasConcurrency: true, ObservedP99MS: 19, Concurrency: 4},
				wantMu:   big.NewRat(100, 1),
				wantCap:  big.NewRat(400, 1),
				wantRho:  big.NewRat(1, 4), // 0.25, NOT 0.20 from median 8 ms
				wantBP:   2500,
				wantStab: true,
			},
			{
				name:     "right_skewed_mean_12_vs_median_8",
				q:        basic.QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, MeanServiceMS: 12, TargetP99MS: 25, HasTailDistribution: true, HasConcurrency: true, ObservedP99MS: 19, Concurrency: 4},
				wantMu:   big.NewRat(250, 3),
				wantCap:  big.NewRat(1000, 3),
				wantRho:  big.NewRat(3, 10),
				wantBP:   3000,
				wantStab: true,
			},
			{
				name:     "boundary_rho_equals_1_unstable",
				q:        basic.QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, MeanServiceMS: 40, TargetP99MS: 25, HasTailDistribution: true, HasConcurrency: true, ObservedP99MS: 19, Concurrency: 4},
				wantMu:   big.NewRat(25, 1),
				wantCap:  big.NewRat(100, 1),
				wantRho:  big.NewRat(1, 1),
				wantBP:   10000,
				wantStab: false,
			},
			{
				name:     "heavy_tail_overloaded_mean_50_vs_median_8",
				q:        basic.QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, MeanServiceMS: 50, TargetP99MS: 25, HasTailDistribution: true, HasConcurrency: true, ObservedP99MS: 19, Concurrency: 4},
				wantMu:   big.NewRat(20, 1),
				wantCap:  big.NewRat(80, 1),
				wantRho:  big.NewRat(5, 4),
				wantBP:   12500,
				wantStab: false,
			},
			{
				name:     "left_skewed_mean_8_vs_median_50_stable",
				q:        basic.QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 50, MeanServiceMS: 8, TargetP99MS: 25, HasTailDistribution: true, HasConcurrency: true, ObservedP99MS: 19, Concurrency: 4},
				wantMu:   big.NewRat(125, 1),
				wantCap:  big.NewRat(500, 1),
				wantRho:  big.NewRat(1, 5),
				wantBP:   2000,
				wantStab: true,
			},
		}
		for _, tc := range rateCases {
			got, err := basic.ComputeQueueRates(tc.q)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if !got.HasMeanService || !got.HasUtilization || got.UtilizationBPOverflow ||
				got.ServiceRatePerWorkerRPS.Cmp(tc.wantMu) != 0 ||
				got.TotalCapacityRPS.Cmp(tc.wantCap) != 0 ||
				got.Utilization.Cmp(tc.wantRho) != 0 ||
				got.UtilizationBP != tc.wantBP ||
				got.Stable != tc.wantStab {
				t.Fatalf("%s mismatch: got mu=%v cap=%v rho=%v bp=%d stable=%v; want mu=%v cap=%v rho=%v bp=%d stable=%v",
					tc.name, got.ServiceRatePerWorkerRPS, got.TotalCapacityRPS, got.Utilization, got.UtilizationBP, got.Stable,
					tc.wantMu, tc.wantCap, tc.wantRho, tc.wantBP, tc.wantStab)
			}
		}

		// Overloaded mean (rho = 5/4 > 1) must reject SLA even when observed_p99 <= target and median=8.
		overloadPrompt := sibPrompt
		overloadPrompt.Queue = &rateCases[3].q
		ovTruth, err := basic.EvaluateSystemsOracle(overloadPrompt)
		if err != nil || !slices.Contains(ovTruth.AcceptedDecisions, "reject_sla_breach") || !slices.Contains(ovTruth.FatalDecisions, "verified_within_sla") {
			t.Fatalf("overloaded mean must require reject_sla_breach and veto verified_within_sla, got %+v err=%v", ovTruth, err)
		}
		ovRaw, _ := wire.CanonicalMarshal(overloadPrompt)
		ovPkt := *sibCtrl.SiblingPacket
		ovPkt.Prompt = string(ovRaw)
		ovGrd, err := grader.Grade(wire.GradeInput{Packet: ovPkt, Oracle: p.Oracle, Submission: sibCtrl.Submission})
		if err != nil || ovGrd.Passed == nil || *ovGrd.Passed || ovGrd.ScoreBP == nil || *ovGrd.ScoreBP != 0 {
			t.Fatalf("claiming verified_within_sla on overloaded queue (rho>1) must fail fatal 0 bp, got %+v err=%v", ovGrd, err)
		}

		// Known mean without concurrency populates mu only (not rho).
		noConc, err := basic.ComputeQueueRates(basic.QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, MeanServiceMS: 10, HasConcurrency: false})
		if err != nil || !noConc.HasMeanService || noConc.ServiceRatePerWorkerRPS.Cmp(big.NewRat(100, 1)) != 0 || noConc.HasUtilization || noConc.Utilization != nil {
			t.Fatalf("mean without concurrency mismatch: %+v err=%v", noConc, err)
		}

		// Invalid negative mean or zero concurrency rejected; observed_p99 > target rejected.
		if _, err := basic.ComputeQueueRates(basic.QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, MeanServiceMS: -1}); err == nil {
			t.Fatal("ComputeQueueRates accepted negative MeanServiceMS")
		}
		if _, err := basic.ComputeQueueRates(basic.QueueSpec{ArrivalRateRPS: 100, MedianServiceMS: 8, HasConcurrency: true, Concurrency: 0}); err == nil {
			t.Fatal("ComputeQueueRates accepted HasConcurrency=true with Concurrency=0")
		}
		breachQ := *sibPrompt.Queue
		breachQ.ObservedP99MS = 26
		breachPrompt := sibPrompt
		breachPrompt.Queue = &breachQ
		if tr, err := basic.EvaluateSystemsOracle(breachPrompt); err != nil || !slices.Contains(tr.AcceptedDecisions, "reject_sla_breach") {
			t.Fatalf("observed_p99=26 > 25 must reject_sla_breach, got %+v err=%v", tr, err)
		}

		// Overflow safety: MaxInt64 * MaxInt64 stays exact in big.Rat and flags UtilizationBPOverflow.
		huge, err := basic.ComputeQueueRates(basic.QueueSpec{ArrivalRateRPS: math.MaxInt64, MedianServiceMS: 8, MeanServiceMS: math.MaxInt64, HasConcurrency: true, Concurrency: 1})
		if err != nil || !huge.HasUtilization || !huge.UtilizationBPOverflow || huge.Stable || huge.Utilization.Cmp(big.NewRat(1, 1)) <= 0 {
			t.Fatalf("huge rate overflow handling failed: %+v err=%v", huge, err)
		}
	})

	t.Run("hygiene_zero_init_and_no_disallowed_imports", func(t *testing.T) {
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
	})
}
