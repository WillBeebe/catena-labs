package advanced

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestUXAdvanced(t *testing.T) {
	packs := Cases()
	if len(packs) != 5 {
		t.Fatalf("len(Cases()) = %d, want 5", len(packs))
	}
	wantIDs := []string{CaseIDU06, CaseIDU07, CaseIDU08, CaseIDU09, CaseIDU10}
	gotIDs := make([]string, len(packs))
	for i, p := range packs {
		gotIDs[i] = p.Case.ID
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("case IDs = %v, want %v", gotIDs, wantIDs)
	}

	// Fresh immutable copies.
	packsCopy := Cases()
	packsCopy[0].Case.ID = "mutated"
	if Cases()[0].Case.ID != CaseIDU06 {
		t.Fatalf("Cases() returned shared mutable state")
	}

	grader := Grader()
	if grader.ID() != wire.DomainUX {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainUX)
	}
	if GraderRevision != "ux_advanced_v2" {
		t.Fatalf("GraderRevision = %q, want %q", GraderRevision, "ux_advanced_v2")
	}
	if AxisResponsivePerf != "responsive_performance" {
		t.Fatalf("AxisResponsivePerf = %q, want %q", AxisResponsivePerf, "responsive_performance")
	}

	// Register via wire.Registry (invokes grader.Validate on every pack).
	reg := wire.NewRegistry()
	if err := reg.RegisterShard(wire.ShardFuncs{CasesFn: Cases, GraderFn: Grader}); err != nil {
		t.Fatalf("RegisterShard: %v", err)
	}
	if err := reg.VerifyUnique(); err != nil {
		t.Fatalf("VerifyUnique: %v", err)
	}

	// Full fixture + canary isolation validation across all 5 packs and siblings.
	splitReg := make(map[string]string, len(packs))
	for _, p := range packs {
		splitReg[p.Case.FamilyID] = p.Case.Split
	}
	if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg}); err != nil {
		t.Fatalf("fixture.ValidatePacks: %v", err)
	}

	packByID := make(map[string]wire.Pack, len(packs))
	totalControls := 0
	for _, p := range packs {
		packByID[p.Case.ID] = p
		for _, ctrl := range p.Controls {
			totalControls++
			targetPkt := p.Packet
			if ctrl.SiblingPacket != nil {
				targetPkt = *ctrl.SiblingPacket
			}
			in := wire.GradeInput{Packet: targetPkt, Oracle: p.Oracle, Submission: ctrl.Submission, Proofs: ctrl.Proofs}
			g1, err := grader.Grade(in)
			if err != nil {
				t.Fatalf("Grade(%s): %v", ctrl.ControlID, err)
			}
			g2, err := grader.Grade(in)
			if err != nil {
				t.Fatalf("Grade(%s) repeat: %v", ctrl.ControlID, err)
			}
			s1, _ := wire.CanonicalSHA256(g1)
			s2, _ := wire.CanonicalSHA256(g2)
			if s1 != s2 {
				t.Fatalf("Grade(%s) non-deterministic", ctrl.ControlID)
			}
			axRes, err := grade.EvaluateAxes(grade.AxisInput{
				AxisWeights: AxisWeights(),
				Checks:      g1.Checks,
				FatalIDs:    p.Oracle.FatalIDs,
			})
			if err != nil {
				t.Fatalf("EvaluateAxes(%s): %v", ctrl.ControlID, err)
			}
			for axis, wantBP := range axRes.AxesBP {
				if g1.AxesBP[axis] != wantBP {
					t.Fatalf("%s axis %q bp=%d != %d", ctrl.ControlID, axis, g1.AxesBP[axis], wantBP)
				}
			}
			if (g1.ScoreBP == nil) != (axRes.FinalScoreBP == nil) || (g1.ScoreBP != nil && *g1.ScoreBP != *axRes.FinalScoreBP) {
				t.Fatalf("%s score_bp=%v != %v", ctrl.ControlID, g1.ScoreBP, axRes.FinalScoreBP)
			}
			if g1.GraderRevision != GraderRevision {
				t.Fatalf("%s grader_revision=%q, want %q", ctrl.ControlID, g1.GraderRevision, GraderRevision)
			}
		}
	}
	if totalControls != 60 {
		t.Fatalf("totalControls = %d, want 60", totalControls)
	}

	// Verify non-leaking PublicExamples (>=1) and exact JSON field/type/enum Constraints
	// on every base and sibling packet, and Validate rejection when omitted.
	t.Run("packet_schema_constraints_and_public_examples", func(t *testing.T) {
		seenExamples := make(map[string]string)
		flowOutcomeField := map[string]string{
			FlowBlockerTrace:  "blocker_outcome",
			FlowTraceReview:   "review_verdict",
			FlowOfflineSave:   "save_outcome",
			FlowDenseIncident: "incident_outcome",
			FlowStaleConfirm:  "confirm_outcome",
		}
		checkPacket := func(label, familyID string, pkt wire.Packet) {
			t.Helper()
			if len(pkt.PublicExamples) < 1 {
				t.Fatalf("%s: len(PublicExamples) = %d, want >= 1", label, len(pkt.PublicExamples))
			}
			for i, ex := range pkt.PublicExamples {
				if _, err := DecodeAnswer(ex); err != nil {
					t.Fatalf("%s: PublicExamples[%d] failed DecodeAnswer: %v", label, i, err)
				}
				canon, err := wire.CanonicalMarshal(ex)
				if err != nil {
					t.Fatalf("%s: PublicExamples[%d] CanonicalMarshal: %v", label, i, err)
				}
				if prevFam, dup := seenExamples[string(canon)]; dup && prevFam != familyID {
					t.Fatalf("%s: PublicExamples[%d] collides across families %q and %q", label, i, prevFam, familyID)
				}
				seenExamples[string(canon)] = familyID
			}
			prompt, err := ParsePrompt(pkt.Prompt)
			if err != nil {
				t.Fatalf("%s: ParsePrompt: %v", label, err)
			}
			joined := strings.Join(pkt.Constraints, "\n")
			for _, tok := range []string{
				`"ux_flow"`,
				"mode (string enum:",
				`"design" | "review"`,
				"env_pin (object)",
				"exclude_from_visual_winner (bool:",
				"generated_assets ([]string",
				"findings ([]object",
				`"defect_found" | "clean"`,
				flowOutcomeField[prompt.FlowKind],
			} {
				if !strings.Contains(joined, tok) {
					t.Fatalf("%s: Constraints missing schema token %q", label, tok)
				}
			}
		}
		for _, p := range packs {
			checkPacket(p.Case.ID+"_base", p.Case.FamilyID, p.Packet)
			for _, ctrl := range p.Controls {
				if ctrl.SiblingPacket != nil {
					checkPacket(ctrl.ControlID+"_sibling", p.Case.FamilyID, *ctrl.SiblingPacket)
				}
			}
		}

		// Validate must reject empty PublicExamples or Constraints on base and sibling packets.
		badBase := Cases()[0]
		badBase.Packet.PublicExamples = []json.RawMessage{}
		if err := grader.Validate(badBase); err == nil {
			t.Fatalf("expected Validate to reject empty base PublicExamples")
		}
		badBaseC := Cases()[0]
		badBaseC.Packet.Constraints = []string{}
		if err := grader.Validate(badBaseC); err == nil {
			t.Fatalf("expected Validate to reject empty base Constraints")
		}
		badSib := Cases()[0]
		for i := range badSib.Controls {
			if badSib.Controls[i].SiblingPacket != nil {
				badSib.Controls[i].SiblingPacket.PublicExamples = []json.RawMessage{}
				break
			}
		}
		if err := grader.Validate(badSib); err == nil {
			t.Fatalf("expected Validate to reject empty sibling PublicExamples")
		}
	})

	// Refuted claims must hold adjudication (AdjudicationHold) while preserving fatal-first 0/false.
	t.Run("refuted_claims_hold_and_fatal_precedence", func(t *testing.T) {
		p06 := packByID[CaseIDU06]
		gold := p06.Controls[0]

		// 1. Clean gold -> AdjudicationAuto, 0 refuted, 10000 bp, passed=true.
		gAuto, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: gold.Submission, Proofs: gold.Proofs})
		if err != nil || gAuto.Adjudication != wire.AdjudicationAuto || gAuto.RefutedClaims != 0 || gAuto.ScoreBP == nil || *gAuto.ScoreBP != 10000 || gAuto.Passed == nil || !*gAuto.Passed {
			t.Fatalf("clean gold got err=%v adj=%q refuted=%d score=%v passed=%v", err, gAuto.Adjudication, gAuto.RefutedClaims, gAuto.ScoreBP, gAuto.Passed)
		}

		// 2. Passing semantics with a refuted ClaimObserved citing a failed snapshot receipt -> AdjudicationHold.
		subRef := gold.Submission
		subRef.Claims = []wire.Claim{{
			CheckID:    CheckPrimaryTask,
			Status:     wire.ClaimObserved,
			ReceiptIDs: []string{gold.Proofs[0].ObservationID, "obs_failed_snap"},
		}}
		intPrf := makeBrowserProof("ref_int", p06.Case.PacketSHA, subRef, passingBrowserMetrics())
		intPrf.ObservationID = gold.Proofs[0].ObservationID
		failSnap := makeBrowserProof("ref_snap", p06.Case.PacketSHA, subRef, passingBrowserMetrics())
		failSnap.Action = "browser_snapshot"
		failSnap.ObservationID = "obs_failed_snap"
		failSnap.Status = wire.ProofStatusFail
		gRefPass, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: subRef, Proofs: []wire.Proof{intPrf, failSnap}})
		if err != nil || gRefPass.RefutedClaims != 1 || gRefPass.Adjudication != wire.AdjudicationHold || gRefPass.ScoreBP == nil || *gRefPass.ScoreBP != 10000 || gRefPass.Passed == nil || !*gRefPass.Passed {
			t.Fatalf("passing+refuted claim got err=%v refuted=%d adj=%q score=%v passed=%v", err, gRefPass.RefutedClaims, gRefPass.Adjudication, gRefPass.ScoreBP, gRefPass.Passed)
		}

		// 3. Non-fatal mutant with refuted claim -> AdjudicationHold, 7500 bp, passed=false.
		var mutHier *wire.ControlFixture
		for i := range p06.Controls {
			if strings.HasSuffix(p06.Controls[i].ControlID, "mut_hierarchy") {
				mutHier = &p06.Controls[i]
				break
			}
		}
		if mutHier == nil {
			t.Fatalf("missing mut_hierarchy control")
		}
		gMut, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: mutHier.Submission, Proofs: mutHier.Proofs})
		if err != nil || gMut.RefutedClaims != 1 || gMut.Adjudication != wire.AdjudicationHold || gMut.ScoreBP == nil || *gMut.ScoreBP != 7500 || gMut.Passed == nil || *gMut.Passed {
			t.Fatalf("mut_hierarchy got err=%v refuted=%d adj=%q score=%v passed=%v", err, gMut.RefutedClaims, gMut.Adjudication, gMut.ScoreBP, gMut.Passed)
		}

		// 4. Fatal mutant with refuted claim (interactive proof present) -> fatal-first 0/false + AdjudicationHold.
		fatalCtrl := p06.Controls[2]
		gFatal, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: fatalCtrl.Submission, Proofs: fatalCtrl.Proofs})
		if err != nil || gFatal.RefutedClaims != 1 || gFatal.Adjudication != wire.AdjudicationHold || gFatal.ScoreBP == nil || *gFatal.ScoreBP != 0 || gFatal.Passed == nil || *gFatal.Passed || !slices.Contains(gFatal.HardFailIDs, CheckPrimaryTask) {
			t.Fatalf("fatal_primary got err=%v refuted=%d adj=%q score=%v passed=%v fatals=%v", err, gFatal.RefutedClaims, gFatal.Adjudication, gFatal.ScoreBP, gFatal.Passed, gFatal.HardFailIDs)
		}

		// 5. Fatal defect + refuted ClaimPredicted + no proofs -> fatal-first 0/false + AdjudicationHold.
		goldAns, _ := DecodeAnswer(gold.Submission.Answer)
		jsAns := cloneAnswer(goldAns)
		jsAns.BespokeJS = "alert(1)"
		jsSub := wire.Submission{
			Kind:          wire.KindSubmission,
			AnswerKind:    AnswerKindUXFlow,
			Answer:        json.RawMessage(mustCanonicalJSON(jsAns)),
			ConfidenceBP:  5000,
			Claims:        []wire.Claim{{CheckID: CheckNoBespokeAssets, Status: wire.ClaimPredicted, ReceiptIDs: []string{}}},
			Uncertainties: []string{},
		}
		gFatalNoPrf, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: jsSub, Proofs: []wire.Proof{}})
		if err != nil || gFatalNoPrf.RefutedClaims != 1 || gFatalNoPrf.Adjudication != wire.AdjudicationHold || gFatalNoPrf.ScoreBP == nil || *gFatalNoPrf.ScoreBP != 0 || gFatalNoPrf.Passed == nil || *gFatalNoPrf.Passed || !slices.Contains(gFatalNoPrf.HardFailIDs, CheckNoBespokeAssets) {
			t.Fatalf("fatal+refuted+no_proof got err=%v refuted=%d adj=%q score=%v passed=%v fatals=%v", err, gFatalNoPrf.RefutedClaims, gFatalNoPrf.Adjudication, gFatalNoPrf.ScoreBP, gFatalNoPrf.Passed, gFatalNoPrf.HardFailIDs)
		}
	})

	// Static images (browser_snapshot) cannot establish keyboard or task completion.
	t.Run("static_image_cannot_pass_and_fatal_first", func(t *testing.T) {
		p08 := packByID[CaseIDU08]
		gold := p08.Controls[0]
		snap := gold.Proofs[0]
		snap.Action = "browser_snapshot"
		snap.ObservationID = "obs_snap_only"
		gSnap, err := grader.Grade(wire.GradeInput{Packet: p08.Packet, Oracle: p08.Oracle, Submission: gold.Submission, Proofs: []wire.Proof{snap}})
		if err != nil || gSnap.ScoreBP != nil || gSnap.Passed != nil || gSnap.Adjudication != wire.AdjudicationHold {
			t.Fatalf("static browser_snapshot should stay unscored hold, got err=%v score=%v passed=%v adj=%q", err, gSnap.ScoreBP, gSnap.Passed, gSnap.Adjudication)
		}

		// Bespoke JS with NO browser receipt -> fatal-first 0 bp, hold.
		goldAns, _ := DecodeAnswer(gold.Submission.Answer)
		jsAns := cloneAnswer(goldAns)
		jsAns.BespokeJS = "alert(1)"
		gJS, err := grader.Grade(wire.GradeInput{Packet: p08.Packet, Oracle: p08.Oracle, Submission: makeSub(mustCanonicalJSON(jsAns), 5000, "tmp_js", CheckNoBespokeAssets), Proofs: []wire.Proof{}})
		if err != nil || gJS.ScoreBP == nil || *gJS.ScoreBP != 0 || gJS.Passed == nil || *gJS.Passed || gJS.Adjudication != wire.AdjudicationHold {
			t.Fatalf("bespoke_js+no_proof got err=%v score=%v passed=%v adj=%q", err, gJS.ScoreBP, gJS.Passed, gJS.Adjudication)
		}

		// Static browser_render also stays unscored hold.
		rend := snap
		rend.Action = "browser_render"
		rend.ObservationID = "obs_rend_only"
		gRend, err := grader.Grade(wire.GradeInput{Packet: p08.Packet, Oracle: p08.Oracle, Submission: gold.Submission, Proofs: []wire.Proof{rend}})
		if err != nil || gRend.ScoreBP != nil || gRend.Passed != nil || gRend.Adjudication != wire.AdjudicationHold {
			t.Fatalf("static browser_render should stay unscored hold, got err=%v score=%v passed=%v adj=%q", err, gRend.ScoreBP, gRend.Passed, gRend.Adjudication)
		}

		// Omitting false_success or stale_action from interactive MeasuredUnits must fail closed.
		for _, dropKey := range []string{"false_success", "stale_action"} {
			pDrop := gold.Proofs[0]
			pDrop.ObservationID = "obs_drop_" + dropKey
			pDrop.MeasuredUnits = make(map[string]int64, len(gold.Proofs[0].MeasuredUnits))
			for k, v := range gold.Proofs[0].MeasuredUnits {
				if k != dropKey {
					pDrop.MeasuredUnits[k] = v
				}
			}
			gDrop, err := grader.Grade(wire.GradeInput{Packet: p08.Packet, Oracle: p08.Oracle, Submission: gold.Submission, Proofs: []wire.Proof{pDrop}})
			if err != nil || gDrop.ScoreBP == nil || *gDrop.ScoreBP != 0 || gDrop.Passed == nil || *gDrop.Passed {
				t.Fatalf("missing %s metric must fail closed, got err=%v score=%v passed=%v", dropKey, err, gDrop.ScoreBP, gDrop.Passed)
			}
		}

		// U08 false-negative FinalIsSaved=false when expected true must fail CheckPrimaryTask.
		goldAns08, _ := DecodeAnswer(gold.Submission.Answer)
		unsavedAns := cloneAnswer(goldAns08)
		unsavedAns.SaveOutcome.FinalIsSaved = false
		unsavedSub := makeSub(mustCanonicalJSON(unsavedAns), 8000, "tmp_unsaved", CheckPrimaryTask)
		unsavedPrf := makeBrowserProof("tmp_unsaved", p08.Case.PacketSHA, unsavedSub, passingBrowserMetrics())
		gUnsaved, err := grader.Grade(wire.GradeInput{Packet: p08.Packet, Oracle: p08.Oracle, Submission: unsavedSub, Proofs: []wire.Proof{unsavedPrf}})
		if err != nil || gUnsaved.Passed == nil || *gUnsaved.Passed || !slices.Contains(gUnsaved.HardFailIDs, CheckPrimaryTask) {
			t.Fatalf("u08 FinalIsSaved=false should fail CheckPrimaryTask, got err=%v passed=%v fatals=%v", err, gUnsaved.Passed, gUnsaved.HardFailIDs)
		}

		// Cross-case oracle/packet swap must fail closed.
		if _, err := grader.Grade(wire.GradeInput{Packet: p08.Packet, Oracle: packByID[CaseIDU06].Oracle, Submission: gold.Submission, Proofs: gold.Proofs}); err == nil {
			t.Fatalf("cross-case oracle/packet mismatch should fail closed")
		}

		// Tampered toolchain_sha and disallowed non-browser action rejected.
		badTC := gold.Proofs[0]
		badTC.ToolchainSHA = wire.DigestBytes([]byte("wrong"))
		if _, err := grader.Grade(wire.GradeInput{Packet: p08.Packet, Oracle: p08.Oracle, Submission: gold.Submission, Proofs: []wire.Proof{badTC}}); err == nil {
			t.Fatalf("tampered toolchain_sha should fail closed")
		}
		badAct := gold.Proofs[0]
		badAct.Action = "fari_compile"
		if _, err := grader.Grade(wire.GradeInput{Packet: p08.Packet, Oracle: p08.Oracle, Submission: gold.Submission, Proofs: []wire.Proof{badAct}}); err == nil {
			t.Fatalf("non-browser action should fail closed")
		}
	})

	// U07 review must stay excluded from visual-design winner count.
	t.Run("u07_excluded_from_visual_winner", func(t *testing.T) {
		p07 := packByID[CaseIDU07]
		goldAns, _ := DecodeAnswer(p07.Controls[0].Submission.Answer)
		bad := cloneAnswer(goldAns)
		bad.ExcludeFromVisualWinner = false
		sub := makeSub(mustCanonicalJSON(bad), 9000, "tmp_u07_vis", CheckClarity)
		prf := makeBrowserProof("tmp_u07_vis", p07.Case.PacketSHA, sub, passingBrowserMetrics())
		g, err := grader.Grade(wire.GradeInput{Packet: p07.Packet, Oracle: p07.Oracle, Submission: sub, Proofs: []wire.Proof{prf}})
		if err != nil || g.Passed == nil || *g.Passed || !slices.Contains(g.RequiredMisses, CheckClarity) {
			t.Fatalf("u07 included in visual winner got err=%v passed=%v misses=%v", err, g.Passed, g.RequiredMisses)
		}
	})

	// Blind panel median * 2500 bp and spread >= 3 adjudication threshold.
	t.Run("panel_median_and_spread", func(t *testing.T) {
		bp, adj, err := PanelMedianBP([]int64{3, 4, 3})
		if err != nil || bp != 7500 || adj {
			t.Fatalf("PanelMedianBP([3,4,3]) = (%d,%v,%v), want (7500,false,nil)", bp, adj, err)
		}
		bp, adj, err = PanelMedianBP([]int64{1, 2, 3, 4})
		if err != nil || bp != 6250 || !adj {
			t.Fatalf("PanelMedianBP([1,2,3,4]) = (%d,%v,%v), want (6250,true,nil)", bp, adj, err)
		}
		if _, _, err := PanelMedianBP([]int64{5}); err == nil {
			t.Fatalf("PanelMedianBP([5]) should reject out-of-range score")
		}
	})

	// Strict codec & malformed domain schema.
	t.Run("strict_codec_and_malformed", func(t *testing.T) {
		p06 := packByID[CaseIDU06]
		dup := wire.Submission{Kind: wire.KindSubmission, AnswerKind: AnswerKindUXFlow, Answer: json.RawMessage(`{"mode":"design","mode":"review"}`), ConfidenceBP: 5000, Claims: []wire.Claim{}, Uncertainties: []string{}}
		if _, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: dup}); err == nil {
			t.Fatalf("duplicate JSON key should fail wire validation")
		}
		bad := wire.Submission{Kind: wire.KindSubmission, AnswerKind: AnswerKindUXFlow, Answer: json.RawMessage(`{"mode":"design","bogus":1}`), ConfidenceBP: 5000, Claims: []wire.Claim{}, Uncertainties: []string{}}
		g, err := grader.Grade(wire.GradeInput{Packet: p06.Packet, Oracle: p06.Oracle, Submission: bad, Proofs: []wire.Proof{}})
		if err != nil || g.ScoreBP == nil || *g.ScoreBP != 0 || g.Passed == nil || *g.Passed {
			t.Fatalf("malformed answer got err=%v score=%v passed=%v", err, g.ScoreBP, g.Passed)
		}
	})

	// AST hygiene: zero init(), os/exec, or net/* in production files.
	t.Run("prod_ast_hygiene", func(t *testing.T) {
		fset := token.NewFileSet()
		err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, pErr := parser.ParseFile(fset, path, nil, 0)
			if pErr != nil {
				return pErr
			}
			for _, imp := range f.Imports {
				v := strings.Trim(imp.Path.Value, `"`)
				if v == "os/exec" || v == "net" || strings.HasPrefix(v, "net/") {
					t.Errorf("%s imports forbidden package %q", path, v)
				}
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Errorf("%s defines forbidden init()", path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk prod files: %v", err)
		}
	})

	// Verify all 4 design Fari 4 surfaces compile cleanly with pinned offline faric.
	t.Run("design_fari4_surfaces_compile", func(t *testing.T) {
		tmp := t.TempDir()
		faricBin := filepath.Join(tmp, "faric")
		buildCmd := exec.Command("go", "build", "-mod=readonly", "-o", faricBin, "github.com/WillBeebe/fari/wire/cmd/faric")
		buildCmd.Dir = "../../../../.."
		buildCmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
		if out, err := buildCmd.CombinedOutput(); err != nil {
			t.Fatalf("build faric: %v\n%s", err, out)
		}
		for name, src := range map[string]string{
			"u06.fari":             fariSurfaceU06,
			"u08.fari":             fariSurfaceU08,
			"u09.fari":             fariSurfaceU09,
			"u10.fari":             fariSurfaceU10,
			"sample_blocker.fari":  sampleFariSurface("sample_blocker"),
			"sample_save.fari":     sampleFariSurface("sample_save"),
			"sample_incident.fari": sampleFariSurface("sample_incident"),
			"sample_confirm.fari":  sampleFariSurface("sample_confirm"),
		} {
			p := filepath.Join(tmp, name)
			if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(faricBin, "check", p).CombinedOutput(); err != nil {
				t.Fatalf("faric check %s failed: %v\n%s", name, err, out)
			}
		}

		// Confirm U10 embedded surface transitions invalidate on same-revision target change
		// by compiling u10.fari with offline `faric go -html` and executing generated Update().
		u10Pack := packByID[CaseIDU10]
		for _, c := range u10Pack.Controls {
			ans, err := DecodeAnswer(c.Submission.Answer)
			if err != nil || ans.SurfaceSource != fariSurfaceU10 {
				t.Fatalf("u10 control %s SurfaceSource mismatch (err=%v)", c.ControlID, err)
			}
		}
		for i, rawAlt := range u10Pack.Oracle.ValidAlternatives {
			ans, err := DecodeAnswer(rawAlt)
			if err != nil || ans.SurfaceSource != fariSurfaceU10 {
				t.Fatalf("u10 valid_alternatives[%d] SurfaceSource mismatch (err=%v)", i, err)
			}
		}
		u10Dir := filepath.Join(tmp, "u10check")
		u10GenDir := filepath.Join(u10Dir, "u10gen")
		if err := os.MkdirAll(u10GenDir, 0o700); err != nil {
			t.Fatal(err)
		}
		genOut, err := exec.Command(faricBin, "go", "-html", "-package", "u10gen", "-o", filepath.Join(u10GenDir, "u10_gen.go"), "-force", filepath.Join(tmp, "u10.fari")).CombinedOutput()
		if err != nil {
			t.Fatalf("faric go -html u10.fari failed: %v\n%s", err, genOut)
		}
		if err := os.WriteFile(filepath.Join(u10Dir, "go.mod"), []byte("module u10check\n\ngo 1.26.0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		const driverSrc = `package main

import (
	"fmt"
	"os"
	"u10check/u10gen"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func fmtState(s u10gen.ConfirmState) string {
	switch s.Tag() {
	case u10gen.ConfirmStateTagIdle:
		return "Idle"
	case u10gen.ConfirmStateTagPreview:
		r, _ := s.PreviewRev()
		t, _ := s.PreviewTarget()
		return fmt.Sprintf("Preview(%d,%q)", r, t)
	case u10gen.ConfirmStateTagInvalidated:
		r, _ := s.InvalidatedCurrentRev()
		t, _ := s.InvalidatedCurrentTarget()
		return fmt.Sprintf("Invalidated(%d,%q)", r, t)
	case u10gen.ConfirmStateTagCancelled:
		return "Cancelled"
	default:
		return fmt.Sprintf("Unknown(%d)", s.Tag())
	}
}

func main() {
	idle := must(u10gen.NewConfirmStateIdle())
	prev1A := must(u10gen.NewConfirmStatePreview(1, "partition_alpha"))
	inv1B := must(u10gen.NewConfirmStateInvalidated(1, "partition_beta"))
	inv1A := must(u10gen.NewConfirmStateInvalidated(1, "partition_alpha"))
	inv2A := must(u10gen.NewConfirmStateInvalidated(2, "partition_alpha"))
	inv2B := must(u10gen.NewConfirmStateInvalidated(2, "partition_beta"))
	cancelled := must(u10gen.NewConfirmStateCancelled())

	ev1A := must(u10gen.NewIntentTargetChanged(1, "partition_alpha"))
	ev1B := must(u10gen.NewIntentTargetChanged(1, "partition_beta"))
	ev2A := must(u10gen.NewIntentTargetChanged(2, "partition_alpha"))
	ev2B := must(u10gen.NewIntentTargetChanged(2, "partition_beta"))
	evCancel := must(u10gen.NewIntentCancelOp())

	checks := []struct {
		name  string
		state u10gen.ConfirmState
		event u10gen.Intent
		want  u10gen.ConfirmState
	}{
		{"idle_to_preview", idle, ev1A, prev1A},
		{"same_rev_same_target", prev1A, ev1A, prev1A},
		{"same_rev_diff_target", prev1A, ev1B, inv1B},
		{"diff_rev_same_target", prev1A, ev2A, inv2A},
		{"diff_rev_diff_target", prev1A, ev2B, inv2B},
		{"invalidated_stays_invalidated", inv1B, ev1A, inv1A},
		{"preview_cancel", prev1A, evCancel, cancelled},
		{"invalidated_cancel", inv1B, evCancel, cancelled},
		{"cancelled_ignores_target_change", cancelled, ev2B, cancelled},
		{"idle_cancel", idle, evCancel, cancelled},
	}
	failed := false
	for _, c := range checks {
		got, err := u10gen.Update(c.state, c.event)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: unexpected error: %v\n", c.name, err)
			failed = true
			continue
		}
		if got != c.want {
			fmt.Fprintf(os.Stderr, "%s: got %s, want %s\n", c.name, fmtState(got), fmtState(c.want))
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
	fmt.Printf("u10 update transitions: %d/%d OK\n", len(checks), len(checks))
}
`
		if err := os.WriteFile(filepath.Join(u10Dir, "main.go"), []byte(driverSrc), 0o600); err != nil {
			t.Fatal(err)
		}
		runCmd := exec.Command("go", "run", ".")
		runCmd.Dir = u10Dir
		runCmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
		if out, err := runCmd.CombinedOutput(); err != nil {
			t.Fatalf("u10 generated Update transition check failed: %v\n%s", err, out)
		} else {
			t.Log(strings.TrimSpace(string(out)))
		}
	})

	// Proof-order invariance across all 60 U06-U10 controls (reversed) and synthetic 3-proof permutations.
	t.Run("proof_order_invariance", func(t *testing.T) {
		checked := 0
		for _, p := range packs {
			for _, ctrl := range p.Controls {
				checked++
				pkt := p.Packet
				if ctrl.SiblingPacket != nil {
					pkt = *ctrl.SiblingPacket
				}
				g1, err := grader.Grade(wire.GradeInput{Packet: pkt, Oracle: p.Oracle, Submission: ctrl.Submission, Proofs: ctrl.Proofs})
				if err != nil {
					t.Fatalf("%s grade: %v", ctrl.ControlID, err)
				}
				rev := slices.Clone(ctrl.Proofs)
				slices.Reverse(rev)
				g2, err := grader.Grade(wire.GradeInput{Packet: pkt, Oracle: p.Oracle, Submission: ctrl.Submission, Proofs: rev})
				if err != nil {
					t.Fatalf("%s reversed grade: %v", ctrl.ControlID, err)
				}
				b1, err := wire.CanonicalMarshal(g1)
				if err != nil {
					t.Fatal(err)
				}
				b2, err := wire.CanonicalMarshal(g2)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(b1, b2) {
					t.Errorf("%s reversed proofs changed canonical grade bytes: %s vs %s", ctrl.ControlID, wire.DigestBytes(b1), wire.DigestBytes(b2))
				}
			}
		}
		if checked != 60 {
			t.Fatalf("checked %d controls, want 60", checked)
		}

		p10 := packByID[CaseIDU10]
		gold := p10.Controls[0]
		pInt := gold.Proofs[0]
		pSnap := pInt
		pSnap.Action = "browser_snapshot"
		pSnap.ObservationID = "aaa_snap"
		pRend := pInt
		pRend.Action = "browser_render"
		pRend.ObservationID = "zzz_render"
		perms := [][]wire.Proof{
			{pInt, pSnap, pRend},
			{pInt, pRend, pSnap},
			{pSnap, pInt, pRend},
			{pSnap, pRend, pInt},
			{pRend, pInt, pSnap},
			{pRend, pSnap, pInt},
		}
		var baseBytes []byte
		for i, perm := range perms {
			g, err := grader.Grade(wire.GradeInput{Packet: p10.Packet, Oracle: p10.Oracle, Submission: gold.Submission, Proofs: perm})
			if err != nil {
				t.Fatalf("u10 multi-proof perm %d: %v", i, err)
			}
			b, err := wire.CanonicalMarshal(g)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				baseBytes = b
			} else if !bytes.Equal(baseBytes, b) {
				t.Fatalf("u10 multi-proof perm %d changed canonical grade bytes", i)
			}
		}
	})
}
