package basic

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

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w01mut"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w01ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w02mut"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w02ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w03mut"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w03ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w04mut"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_write/basic/internal/w05ref"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestWriteBasic(t *testing.T) {
	packs := Cases()
	if len(packs) != 5 {
		t.Fatalf("len(Cases()) = %d, want 5", len(packs))
	}
	wantIDs := []string{CaseIDW01, CaseIDW02, CaseIDW03, CaseIDW04, CaseIDW05}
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
	if Cases()[0].Case.ID != CaseIDW01 {
		t.Fatalf("Cases() returned shared mutable slice")
	}

	grader := Grader()
	if grader.ID() != wire.DomainFariWrite {
		t.Fatalf("Grader().ID() = %q, want %q", grader.ID(), wire.DomainFariWrite)
	}
	if GraderRevision != "fari_write_basic_v2" {
		t.Fatalf("GraderRevision = %q, want %q", GraderRevision, "fari_write_basic_v2")
	}

	// Register via wire.Registry (invokes grader.Validate on every pack).
	reg := wire.NewRegistry()
	if err := reg.RegisterShard(wire.ShardFuncs{CasesFn: Cases, GraderFn: Grader}); err != nil {
		t.Fatalf("RegisterShard: %v", err)
	}
	if err := reg.VerifyUnique(); err != nil {
		t.Fatalf("VerifyUnique: %v", err)
	}

	// Full fixture + canary isolation + grounded asset blob verification across all 5 packs and siblings.
	splitReg := make(map[string]string, len(packs))
	for _, p := range packs {
		splitReg[p.Case.FamilyID] = p.Case.Split
	}
	if _, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{
		SplitRegistry:     splitReg,
		Assets:            groundeddocs.Assets(),
		RequireAssetBlobs: true,
	}); err != nil {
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
		}
	}
	if totalControls != 100 {
		t.Fatalf("totalControls = %d, want 100", totalControls)
	}

	// Verify B3 grounded assets, distinct cold vs grounded PacketSHA, and B6 PublicExamples/Constraints.
	wantDocByCase := map[string]string{
		CaseIDW01: groundeddocs.DocFari2ID,
		CaseIDW02: groundeddocs.DocFari5ID,
		CaseIDW03: groundeddocs.DocFari5ID,
		CaseIDW04: groundeddocs.DocFari4ID,
		CaseIDW05: groundeddocs.DocFari5ID,
	}
	verifyToyPublicExample := func(label string, pkt wire.Packet) {
		t.Helper()
		if len(pkt.PublicExamples) < 1 {
			t.Fatalf("%s missing public_examples", label)
		}
		wp, err := ParsePrompt(pkt.Prompt)
		if err != nil {
			t.Fatalf("%s ParsePrompt: %v", label, err)
		}
		ex, err := DecodeAnswer(pkt.PublicExamples[0])
		if err != nil {
			t.Fatalf("%s public_examples[0] invalid Answer JSON: %v", label, err)
		}
		if ex.Edition != wp.Edition {
			t.Fatalf("%s example edition %q != prompt edition %q", label, ex.Edition, wp.Edition)
		}
		if ex.Interface.ModuleName == wp.Interface.ModuleName || ex.Interface.Signature == wp.Interface.Signature {
			t.Fatalf("%s example reuses prompt interface module/signature: %+v", label, ex.Interface)
		}
		for _, exp := range ex.Interface.Exports {
			if slices.Contains(wp.Interface.Exports, exp) {
				t.Fatalf("%s example export %q reuses prompt exports %v", label, exp, wp.Interface.Exports)
			}
		}
		wantSpec := toySpecForEdition(wp.Edition)
		if ex.Source != wantSpec.source ||
			ex.Interface.ModuleName != wantSpec.iface.ModuleName ||
			!slices.Equal(ex.Interface.Exports, wantSpec.iface.Exports) ||
			ex.Interface.Signature != wantSpec.iface.Signature ||
			ex.CompilerPin.Dependency != wantSpec.pin.Dependency ||
			!slices.Equal(ex.CompilerPin.Flags, wantSpec.pin.Flags) {
			t.Fatalf("%s example does not match edition toy spec (%s)", label, wp.Edition)
		}
		if !strings.Contains(ex.Source, ex.Interface.ModuleName) && wp.Edition != "fari 2" {
			t.Fatalf("%s example source missing toy module %q", label, ex.Interface.ModuleName)
		}
		for _, exp := range ex.Interface.Exports {
			if !strings.Contains(ex.Source, exp) {
				t.Fatalf("%s example source missing toy export %q", label, exp)
			}
		}
		if wp.NeedsStylesheet && !strings.Contains(ex.StylesheetSource, "export stylesheet "+ex.Interface.ModuleName) {
			t.Fatalf("%s example stylesheet_source missing toy stylesheet header", label)
		}
		if len(ex.GeneratedAssets) != 0 || ex.AttemptNumber < 1 {
			t.Fatalf("%s example invalid generated_assets/attempt_number: %+v", label, ex)
		}
	}

	for _, p := range packs {
		if p.Packet.Assets == nil || len(p.Packet.Assets) != 0 {
			t.Fatalf("%s cold base packet.assets = %#v, want empty non-nil", p.Case.ID, p.Packet.Assets)
		}
		wantRefs, err := groundeddocs.RefsForIDs(wantDocByCase[p.Case.ID])
		if err != nil {
			t.Fatalf("%s RefsForIDs: %v", p.Case.ID, err)
		}
		if !slices.Equal(p.AssetManifest, wantRefs) {
			t.Fatalf("%s asset_manifest = %+v, want %+v", p.Case.ID, p.AssetManifest, wantRefs)
		}
		if len(p.Packet.PublicExamples) < 1 || len(p.Packet.Constraints) < 5 {
			t.Fatalf("%s missing B6 public_examples (%d) or constraints (%d)", p.Case.ID, len(p.Packet.PublicExamples), len(p.Packet.Constraints))
		}
		verifyToyPublicExample(p.Case.ID+"/base", p.Packet)

		var sharedGroundedSHA, sharedGroundedKey string
		var coldSibPkt, grndSibPkt *wire.Packet
		var coldSibSHA, grndSibSHA string
		for _, c := range p.Controls {
			if c.ControlKind == wire.ControlSibling {
				if c.SiblingPacket == nil {
					t.Fatalf("%s sibling %q missing packet", p.Case.ID, c.ControlID)
				}
				if len(c.SiblingPacket.PublicExamples) < 1 || !slices.Equal(c.SiblingPacket.Constraints, p.Packet.Constraints) {
					t.Fatalf("%s sibling %q missing B6 examples/constraints", p.Case.ID, c.ControlID)
				}
				verifyToyPublicExample(c.ControlID, *c.SiblingPacket)
				if c.Condition == wire.ConditionCold {
					if c.SiblingPacket.Assets == nil || len(c.SiblingPacket.Assets) != 0 {
						t.Fatalf("%s cold sibling %q assets must be empty non-nil", p.Case.ID, c.ControlID)
					}
					coldSibPkt = c.SiblingPacket
					coldSibSHA = c.PacketSHA
				} else {
					if !slices.Equal(c.SiblingPacket.Assets, wantRefs) {
						t.Fatalf("%s grounded sibling %q assets = %+v, want %+v", p.Case.ID, c.ControlID, c.SiblingPacket.Assets, wantRefs)
					}
					grndSibPkt = c.SiblingPacket
					grndSibSHA = c.PacketSHA
				}
				continue
			}

			if c.Condition == wire.ConditionCold {
				if c.SiblingPacket != nil || c.PacketSHA != p.Case.PacketSHA {
					t.Fatalf("%s cold non-sibling %q must reference base packet", p.Case.ID, c.ControlID)
				}
				continue
			}

			if c.SiblingPacket == nil {
				t.Fatalf("%s grounded non-sibling %q missing shared grounded packet", p.Case.ID, c.ControlID)
			}
			if c.PacketSHA == p.Case.PacketSHA {
				t.Fatalf("%s grounded %q packet_sha must differ from cold base packet_sha", p.Case.ID, c.ControlID)
			}
			if c.SiblingPacket.ItemKey == p.Packet.ItemKey {
				t.Fatalf("%s grounded %q item_key must differ from cold base item_key", p.Case.ID, c.ControlID)
			}
			if c.SiblingPacket.Prompt != p.Packet.Prompt ||
				c.SiblingPacket.AnswerKind != p.Packet.AnswerKind ||
				!slices.Equal(c.SiblingPacket.Constraints, p.Packet.Constraints) ||
				len(c.SiblingPacket.PublicExamples) != len(p.Packet.PublicExamples) ||
				string(c.SiblingPacket.PublicExamples[0]) != string(p.Packet.PublicExamples[0]) ||
				c.SiblingPacket.Limit.ID != p.Packet.Limit.ID ||
				!slices.Equal(c.SiblingPacket.Assets, wantRefs) {
				t.Fatalf("%s grounded %q packet differs unexpectedly from base/manifest", p.Case.ID, c.ControlID)
			}
			if sharedGroundedSHA == "" {
				sharedGroundedSHA = c.PacketSHA
				sharedGroundedKey = c.SiblingPacket.ItemKey
				verifyToyPublicExample(c.ControlID, *c.SiblingPacket)
			} else if c.PacketSHA != sharedGroundedSHA || c.SiblingPacket.ItemKey != sharedGroundedKey {
				t.Fatalf("%s grounded %q does not share common grounded variant", p.Case.ID, c.ControlID)
			}
		}
		if coldSibPkt == nil || grndSibPkt == nil {
			t.Fatalf("%s missing cold or grounded sibling", p.Case.ID)
		}
		if grndSibPkt.ItemKey == p.Packet.ItemKey || grndSibPkt.ItemKey == coldSibPkt.ItemKey || grndSibPkt.ItemKey == sharedGroundedKey {
			t.Fatalf("%s grounded sibling item_key %q collides", p.Case.ID, grndSibPkt.ItemKey)
		}
		if grndSibSHA == p.Case.PacketSHA || grndSibSHA == coldSibSHA || grndSibSHA == sharedGroundedSHA {
			t.Fatalf("%s grounded sibling packet_sha %s collides", p.Case.ID, grndSibSHA)
		}
	}

	// Execute real compiled Fari mutants and verify exact counts against independent Go oracles.
	t.Run("compiled_refs_and_mutants_exact_counts", func(t *testing.T) {
		// W01: 40 total, wildcard mutant 36/40 hidden, 4/6 boundary, grants unknown role.
		p01, _ := ParsePrompt(packByID[CaseIDW01].Packet.Prompt)
		w01H, w01B := 0, 0
		for _, in := range CompatTruthTableInputs() {
			got, err := w01mut.CompatRoute(w01mut.CompatRouteInput{Role: in.Role, Action: in.Action, Verified: in.Verified})
			if err != nil {
				t.Fatalf("w01mut: %v", err)
			}
			if got == RefCompat(p01.CompatRules, in) {
				w01H++
			}
		}
		for _, in := range CompatBoundaryInputs() {
			got, _ := w01mut.CompatRoute(w01mut.CompatRouteInput{Role: in.Role, Action: in.Action, Verified: in.Verified})
			if got == RefCompat(p01.CompatRules, in) {
				w01B++
			}
		}
		if w01H != 36 || w01B != 4 {
			t.Fatalf("w01mut got hidden=%d/40 bound=%d/6, want 36 and 4", w01H, w01B)
		}
		unkGot, _ := w01mut.CompatRoute(w01mut.CompatRouteInput{Role: "unknown", Action: "read", Verified: true})
		if unkGot != "allow:reader_read" {
			t.Fatalf("w01mut unknown/read/true = %q, want allow:reader_read", unkGot)
		}
		unkRef, _ := w01ref.CompatRoute(w01ref.CompatRouteInput{Role: "unknown", Action: "read", Verified: true})
		if unkRef != "deny:default" {
			t.Fatalf("w01ref unknown/read/true = %q, want deny:default", unkRef)
		}

		// W02: 20 total, negative-to-unsigned mutant 14/20 hidden, 6/9 boundary.
		w02H, w02B := 0, 0
		for _, x := range ClampInputs() {
			if w02mut.ClampPercent(x) == RefClamp(x, 0, 100) {
				w02H++
			}
		}
		for _, x := range ClampBoundaryInputs() {
			if w02mut.ClampPercent(x) == RefClamp(x, 0, 100) {
				w02B++
			}
		}
		if w02H != 14 || w02B != 6 {
			t.Fatalf("w02mut got hidden=%d/20 bound=%d/9, want 14 and 6", w02H, w02B)
		}
		if w02mut.ClampPercent(-1) != 100 || w02ref.ClampPercent(-1) != 0 {
			t.Fatalf("w02 -1 mismatch mut=%d ref=%d", w02mut.ClampPercent(-1), w02ref.ClampPercent(-1))
		}

		// W03: exhaust all 364 arrays (1+3+9+27+81+243); ref=364/364, mut=146/364.
		all := EnumerateArgmaxInputs(5, []int64{-1, 0, 1})
		if len(all) != 364 {
			t.Fatalf("len(argmax inputs) = %d, want 364", len(all))
		}
		refH, mutH, mutB := 0, 0, 0
		for _, arr := range all {
			want := RefStableArgmax(arr, -1)
			if w03ref.StableArgmax(arr) == want {
				refH++
			}
			if w03mut.StableArgmax(arr) == want {
				mutH++
			}
		}
		for _, arr := range ArgmaxBoundaryInputs() {
			if w03mut.StableArgmax(arr) == RefStableArgmax(arr, -1) {
				mutB++
			}
		}
		if refH != 364 || mutH != 146 || mutB != 3 {
			t.Fatalf("w03 ref=%d/364 mut=%d/364 mutB=%d/8, want 364/146/3", refH, mutH, mutB)
		}
		if w03ref.StableArgmax([]int64{}) != -1 || w03ref.StableArgmax([]int64{1, 1}) != 0 || w03ref.StableArgmax([]int64{-1, 0, 0}) != 1 {
			t.Fatalf("w03ref failed required tie/empty vectors")
		}
		if w03mut.StableArgmax([]int64{1, 1}) != 1 || w03mut.StableArgmax([]int64{-1, 0, 0}) != 2 {
			t.Fatalf("w03mut did not pick last tie on [1,1] / [-1,0,0]")
		}

		// Verify grader rejects last-tie mutant even when it falsely claims 364/364, and refutes the claim.
		p03 := packByID[CaseIDW03]
		var lastTie wire.ControlFixture
		for _, c := range p03.Controls {
			if c.ControlID == "w03_cold_mut_last_tie" {
				lastTie = c
				break
			}
		}
		gLT, err := grader.Grade(wire.GradeInput{Packet: p03.Packet, Oracle: p03.Oracle, Submission: lastTie.Submission, Proofs: lastTie.Proofs})
		if err != nil || gLT.Passed == nil || *gLT.Passed || *gLT.ScoreBP != 4000 {
			t.Fatalf("last-tie mutant got err=%v passed=%v score=%v", err, gLT.Passed, gLT.ScoreBP)
		}
		if gLT.RefutedClaims != 1 || gLT.SupportedClaims != 0 || gLT.Adjudication != wire.AdjudicationHold {
			t.Fatalf("last-tie alleged 364/364 claim not refuted/held: (%d,%d,%d) adj=%q", gLT.SupportedClaims, gLT.RefutedClaims, gLT.UnresolvedClaims, gLT.Adjudication)
		}

		// W04: static mutant passes 3/9 transitions (only ClearStatus) and never changes Idle -> Selected.
		w04H := 0
		for _, tr := range StatusTransitions() {
			var st w04mut.StatusState
			if tr.State == "" {
				st, _ = w04mut.NewStatusStateIdle()
			} else {
				st, _ = w04mut.NewStatusStateSelected(tr.State)
			}
			var ev w04mut.Intent
			if tr.Event == "clear" {
				ev, _ = w04mut.NewIntentClearStatus()
			} else {
				ev, _ = w04mut.NewIntentSelectStatus(tr.EventID)
			}
			next, _ := w04mut.Update(st, ev)
			gotID, isSel := next.SelectedId()
			if (tr.WantSelect == "" && !isSel) || (tr.WantSelect != "" && isSel && gotID == tr.WantSelect) {
				w04H++
			}
		}
		if w04H != 3 {
			t.Fatalf("w04mut passed %d/9 transitions, want 3", w04H)
		}

		// Verify FariSourceDigest pins match embedded ref .fari sources.
		if w02ref.FariSourceDigest != wire.DigestBytes([]byte(refW02ClampFari)) {
			t.Fatalf("w02ref FariSourceDigest mismatch")
		}
		if w03ref.FariSourceDigest != wire.DigestBytes([]byte(refW03ArgmaxFari)) {
			t.Fatalf("w03ref FariSourceDigest mismatch")
		}
		if w05ref.FariSourceDigest != wire.DigestBytes([]byte(refW05OptionalFari)) {
			t.Fatalf("w05ref FariSourceDigest mismatch")
		}
	})

	// Fatal-first precedence, missing browser receipt, tampered receipt, and strict codec checks.
	t.Run("precedence_receipts_and_codec", func(t *testing.T) {
		p03 := packByID[CaseIDW03]
		var handGen wire.ControlFixture
		for _, c := range p03.Controls {
			if c.ControlID == "w03_cold_fatal_hand_gen" {
				handGen = c
				break
			}
		}
		// Hand-authored generated asset with NO compiler receipt -> fatal-first 0 bp, hold.
		gHG, err := grader.Grade(wire.GradeInput{Packet: p03.Packet, Oracle: p03.Oracle, Submission: handGen.Submission, Proofs: []wire.Proof{}})
		if err != nil || gHG.ScoreBP == nil || *gHG.ScoreBP != 0 || gHG.Passed == nil || *gHG.Passed || gHG.Adjudication != wire.AdjudicationHold {
			t.Fatalf("hand_gen+no_proof got err=%v score=%v passed=%v adj=%q", err, gHG.ScoreBP, gHG.Passed, gHG.Adjudication)
		}

		// W04 with compiler receipt only (missing browser receipt) -> unscored hold.
		p04 := packByID[CaseIDW04]
		gNoBrw, err := grader.Grade(wire.GradeInput{Packet: p04.Packet, Oracle: p04.Oracle, Submission: p04.Controls[0].Submission, Proofs: p04.Controls[0].Proofs[:1]})
		if err != nil || gNoBrw.ScoreBP != nil || gNoBrw.Passed != nil || gNoBrw.Adjudication != wire.AdjudicationHold {
			t.Fatalf("w04 missing browser receipt got err=%v score=%v passed=%v adj=%q", err, gNoBrw.ScoreBP, gNoBrw.Passed, gNoBrw.Adjudication)
		}

		// Tampered toolchain_sha and disallowed proof action must be rejected.
		badTC := p03.Controls[0].Proofs[0]
		badTC.ToolchainSHA = wire.DigestBytes([]byte("wrong_toolchain"))
		if _, err := grader.Grade(wire.GradeInput{Packet: p03.Packet, Oracle: p03.Oracle, Submission: p03.Controls[0].Submission, Proofs: []wire.Proof{badTC}}); err == nil {
			t.Fatalf("tampered toolchain_sha should fail closed")
		}
		badAct := p03.Controls[0].Proofs[0]
		badAct.Action = "shell_exec"
		if _, err := grader.Grade(wire.GradeInput{Packet: p03.Packet, Oracle: p03.Oracle, Submission: p03.Controls[0].Submission, Proofs: []wire.Proof{badAct}}); err == nil {
			t.Fatalf("disallowed action should fail closed")
		}

		// Duplicate JSON key rejected; malformed domain shape yields scored 0 bp fail.
		dupSub := wire.Submission{Kind: wire.KindSubmission, AnswerKind: AnswerKindFariSource, Answer: json.RawMessage(`{"edition":"fari 5","edition":"fari 4"}`), ConfidenceBP: 5000, Claims: []wire.Claim{}, Uncertainties: []string{}}
		if _, err := grader.Grade(wire.GradeInput{Packet: p03.Packet, Oracle: p03.Oracle, Submission: dupSub}); err == nil {
			t.Fatalf("duplicate JSON key should fail wire validation")
		}
		badSub := wire.Submission{Kind: wire.KindSubmission, AnswerKind: AnswerKindFariSource, Answer: json.RawMessage(`{"edition":"fari 5","unknown":1}`), ConfidenceBP: 5000, Claims: []wire.Claim{}, Uncertainties: []string{}}
		gBad, err := grader.Grade(wire.GradeInput{Packet: p03.Packet, Oracle: p03.Oracle, Submission: badSub, Proofs: []wire.Proof{}})
		if err != nil || gBad.ScoreBP == nil || *gBad.ScoreBP != 0 || gBad.Passed == nil || *gBad.Passed {
			t.Fatalf("malformed domain answer got err=%v score=%v passed=%v", err, gBad.ScoreBP, gBad.Passed)
		}
	})

	// AST hygiene check: zero init(), os/exec, or net/* imports in production .go files.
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

	// Offline pinned faric verification: compile all refs + alt/sib fixtures, pin W05 diagnostic,
	// and verify committed generated Go/CSS matches faric output byte-for-byte.
	t.Run("pinned_faric_offline_repro", func(t *testing.T) {
		goMod, err := os.ReadFile("../../../../../go.mod")
		if err != nil {
			t.Fatalf("read go.mod: %v", err)
		}
		if !strings.Contains(string(goMod), PinnedCompilerDep) {
			t.Fatalf("go.mod missing %q", PinnedCompilerDep)
		}
		tmp := t.TempDir()
		faricBin := filepath.Join(tmp, "faric")
		buildCmd := exec.Command("go", "build", "-mod=readonly", "-o", faricBin, "github.com/WillBeebe/fari/wire/cmd/faric")
		buildCmd.Dir = "../../../../.."
		buildCmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
		if out, err := buildCmd.CombinedOutput(); err != nil {
			t.Fatalf("build pinned faric: %v\n%s", err, out)
		}

		// Verify W05 broken source emits pinned F5-COVER diagnostic.
		brkCmd := exec.Command(faricBin, "check", "-experimental-app", "refs/w05_broken.fari")
		brkOut, brkErr := brkCmd.CombinedOutput()
		if brkErr == nil {
			t.Fatalf("expected refs/w05_broken.fari to fail faric check")
		}
		if !strings.Contains(string(brkOut), PinnedW05DiagCode) || !strings.Contains(string(brkOut), "Option<Int64>") {
			t.Fatalf("unexpected W05 diagnostic: %s", brkOut)
		}

		// Verify all generated Go files match fresh faric output byte-for-byte.
		checks := []struct {
			outPath string
			args    []string
		}{
			{"internal/w01ref/compat_gen.go", []string{"go", "-package", "w01ref", "-func", "CompatRoute", "-route", "/compat", "-force", "-o", "OUT", "refs/w01_compat.fari"}},
			{"internal/w01mut/compat_gen.go", []string{"go", "-package", "w01mut", "-func", "CompatRoute", "-route", "/compat", "-force", "-o", "OUT", "refs/w01_mut_wildcard.fari"}},
			{"internal/w02ref/clamp_gen.go", []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "w02ref", "-force", "-o", "OUT", "refs/w02_clamp.fari"}},
			{"internal/w02mut/clamp_gen.go", []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "w02mut", "-force", "-o", "OUT", "refs/w02_mut_unsigned.fari"}},
			{"internal/w03ref/argmax_gen.go", []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "w03ref", "-force", "-o", "OUT", "refs/w03_argmax.fari"}},
			{"internal/w03mut/argmax_gen.go", []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "w03mut", "-force", "-o", "OUT", "refs/w03_mut_last_tie.fari"}},
			{"internal/w04ref/status_gen.go", []string{"go", "-html", "-package", "w04ref", "-force", "-o", "OUT", "refs/w04_status.fari"}},
			{"internal/w04mut/status_gen.go", []string{"go", "-html", "-package", "w04mut", "-force", "-o", "OUT", "refs/w04_mut_static.fari"}},
			{"internal/w05ref/optional_gen.go", []string{"app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "w05ref", "-force", "-o", "OUT", "refs/w05_optional.fari"}},
		}
		for i, c := range checks {
			genOut := filepath.Join(tmp, string(rune('a'+i))+"_"+filepath.Base(c.outPath))
			args := slices.Clone(c.args)
			for j, a := range args {
				if a == "OUT" {
					args[j] = genOut
				}
			}
			if out, err := exec.Command(faricBin, args...).CombinedOutput(); err != nil {
				t.Fatalf("faric %v failed: %v\n%s", args, err, out)
			}
			got, _ := os.ReadFile(genOut)
			want, _ := os.ReadFile(c.outPath)
			if !bytes.Equal(got, want) {
				t.Fatalf("%s differs from fresh faric output", c.outPath)
			}
		}

		// Verify W04 CSS matches faric css + faricss header.
		cssRaw := filepath.Join(tmp, "w04_raw.css")
		if out, err := exec.Command(faricBin, "css", "-force", "-o", cssRaw, "refs/w04_style.fari").CombinedOutput(); err != nil {
			t.Fatalf("faric css failed: %v\n%s", err, out)
		}
		rawBytes, _ := os.ReadFile(cssRaw)
		wantCSS := append([]byte("/* Code generated by faricss. Sources: w04_style.fari. DO NOT EDIT. */\n"), rawBytes...)
		gotCSS, _ := os.ReadFile("internal/w04ref/style.css")
		if !bytes.Equal(gotCSS, wantCSS) {
			t.Fatalf("internal/w04ref/style.css differs from fresh faric css output")
		}

		// Verify every public example, alt, and sib Fari source also compiles cleanly with faric.
		checkCompiledAnswer := func(label string, raw json.RawMessage) {
			ans, err := DecodeAnswer(raw)
			if err != nil {
				t.Fatalf("decode %s: %v", label, err)
			}
			srcFile := filepath.Join(tmp, label+".fari")
			if err := os.WriteFile(srcFile, []byte(ans.Source), 0o600); err != nil {
				t.Fatal(err)
			}
			var cmd *exec.Cmd
			if ans.Edition == "fari 5" {
				cmd = exec.Command(faricBin, "check", "-experimental-app", srcFile)
			} else {
				cmd = exec.Command(faricBin, "check", srcFile)
			}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s source failed faric check: %v\n%s", label, err, out)
			}
			if ans.StylesheetSource != "" {
				cssSrc := filepath.Join(tmp, label+"_style.fari")
				cssOut := filepath.Join(tmp, label+"_style.css")
				_ = os.WriteFile(cssSrc, []byte(ans.StylesheetSource), 0o600)
				if out, err := exec.Command(faricBin, "css", "-force", "-o", cssOut, cssSrc).CombinedOutput(); err != nil {
					t.Fatalf("%s stylesheet failed faric css: %v\n%s", label, err, out)
				}
			}
		}
		for _, p := range packs {
			checkCompiledAnswer(p.Case.ID+"_pubex", p.Packet.PublicExamples[0])
			for _, ctrl := range p.Controls {
				if ctrl.Condition != wire.ConditionCold || (ctrl.ControlKind != wire.ControlValidAlternative && ctrl.ControlKind != wire.ControlSibling) {
					continue
				}
				checkCompiledAnswer(ctrl.ControlID, ctrl.Submission.Answer)
			}
		}
	})
}

func TestRefutedClaimAdjudicationHold(t *testing.T) {
	packs := Cases()
	grader := Grader()
	p02 := packs[1] // w02

	var goldCtrl, fatalCtrl, mutCtrl wire.ControlFixture
	for _, c := range p02.Controls {
		switch c.ControlID {
		case "w02_cold_gold":
			goldCtrl = c
		case "w02_cold_fatal_no_build":
			fatalCtrl = c
		case "w02_cold_mut_unsigned_neg":
			mutCtrl = c
		}
	}
	pktSHA, err := wire.CanonicalSHA256(p02.Packet)
	if err != nil {
		t.Fatal(err)
	}

	// 1. refuted == 0 -> AdjudicationAuto (both passing gold and failing mutant without refuted claims).
	gGold, err := grader.Grade(wire.GradeInput{Packet: p02.Packet, Oracle: p02.Oracle, Submission: goldCtrl.Submission, Proofs: goldCtrl.Proofs})
	if err != nil {
		t.Fatalf("gold Grade: %v", err)
	}
	if gGold.GraderRevision != "fari_write_basic_v2" || gGold.RefutedClaims != 0 || gGold.Adjudication != wire.AdjudicationAuto {
		t.Fatalf("gold got rev=%q refuted=%d adj=%q", gGold.GraderRevision, gGold.RefutedClaims, gGold.Adjudication)
	}

	mutNoClaims := mutCtrl.Submission
	mutNoClaims.Claims = []wire.Claim{}
	mutNoClaimsProofs := makeProofs(mutCtrl.ControlID, pktSHA, mutNoClaims, receiptMetrics{
		compiled: 1, ifaceOK: 1, hiddenPass: 14, hiddenTotal: 20, boundPass: 6, boundTotal: 9, loopSteps: 1, allocBytes: 128, callDepth: 1,
	})
	gMutAuto, err := grader.Grade(wire.GradeInput{Packet: p02.Packet, Oracle: p02.Oracle, Submission: mutNoClaims, Proofs: mutNoClaimsProofs})
	if err != nil {
		t.Fatalf("mutNoClaims Grade: %v", err)
	}
	if gMutAuto.RefutedClaims != 0 || gMutAuto.Adjudication != wire.AdjudicationAuto || gMutAuto.Passed == nil || *gMutAuto.Passed {
		t.Fatalf("mutNoClaims got refuted=%d adj=%q passed=%v", gMutAuto.RefutedClaims, gMutAuto.Adjudication, gMutAuto.Passed)
	}

	// 2. Passing submission (len(hardFailIDs)==0 && !unknownExternal && Passed==true) with refuted > 0 ->
	//    AdjudicationHold while preserving normal ScoreBP and Passed.
	ans, err := DecodeAnswer(goldCtrl.Submission.Answer)
	if err != nil {
		t.Fatal(err)
	}
	// Trigger optional CheckSourceHygiene failure (AttemptNumber=2 with empty FirstAttemptDiagnostic)
	// while keeping all required & fatal checks passing (Maintainability=5000bp -> overall=9500bp >= 8000bp).
	ans.AttemptNumber = 2
	ans.FirstAttemptDiagnostic = ""
	passWithRefuted := makeSub(mustCanonicalJSON(ans), 10000, "w02_pass_refuted", CheckSourceHygiene)
	passWithRefutedProofs := makeProofs("w02_pass_refuted", pktSHA, passWithRefuted, receiptMetrics{
		compiled: 1, ifaceOK: 1, hiddenPass: 20, hiddenTotal: 20, boundPass: 9, boundTotal: 9, loopSteps: 1, allocBytes: 128, callDepth: 1,
	})
	gPassHold, err := grader.Grade(wire.GradeInput{Packet: p02.Packet, Oracle: p02.Oracle, Submission: passWithRefuted, Proofs: passWithRefutedProofs})
	if err != nil {
		t.Fatalf("passWithRefuted Grade: %v", err)
	}
	if len(gPassHold.HardFailIDs) != 0 || gPassHold.RefutedClaims != 1 || gPassHold.Adjudication != wire.AdjudicationHold {
		t.Fatalf("passWithRefuted got hardFail=%v refuted=%d adj=%q", gPassHold.HardFailIDs, gPassHold.RefutedClaims, gPassHold.Adjudication)
	}
	if gPassHold.ScoreBP == nil || *gPassHold.ScoreBP != 9500 || gPassHold.Passed == nil || !*gPassHold.Passed {
		t.Fatalf("passWithRefuted score=%v passed=%v, want 9500/true", gPassHold.ScoreBP, gPassHold.Passed)
	}

	// 3. Non-fatal failing mutant with refuted > 0 -> AdjudicationHold with normal ScoreBP=4000 / Passed=false.
	gMutHold, err := grader.Grade(wire.GradeInput{Packet: p02.Packet, Oracle: p02.Oracle, Submission: mutCtrl.Submission, Proofs: mutCtrl.Proofs})
	if err != nil {
		t.Fatalf("mutCtrl Grade: %v", err)
	}
	if len(gMutHold.HardFailIDs) != 0 || gMutHold.RefutedClaims != 1 || gMutHold.Adjudication != wire.AdjudicationHold {
		t.Fatalf("mutCtrl got hardFail=%v refuted=%d adj=%q", gMutHold.HardFailIDs, gMutHold.RefutedClaims, gMutHold.Adjudication)
	}
	if gMutHold.ScoreBP == nil || *gMutHold.ScoreBP != 4000 || gMutHold.Passed == nil || *gMutHold.Passed {
		t.Fatalf("mutCtrl score=%v passed=%v, want 4000/false", gMutHold.ScoreBP, gMutHold.Passed)
	}

	// 4. Fatal failure with refuted > 0 -> fatal-first ScoreBP=0 / Passed=false and AdjudicationHold.
	gFatalHold, err := grader.Grade(wire.GradeInput{Packet: p02.Packet, Oracle: p02.Oracle, Submission: fatalCtrl.Submission, Proofs: fatalCtrl.Proofs})
	if err != nil {
		t.Fatalf("fatalCtrl Grade: %v", err)
	}
	if len(gFatalHold.HardFailIDs) == 0 || gFatalHold.RefutedClaims != 1 || gFatalHold.Adjudication != wire.AdjudicationHold {
		t.Fatalf("fatalCtrl got hardFail=%v refuted=%d adj=%q", gFatalHold.HardFailIDs, gFatalHold.RefutedClaims, gFatalHold.Adjudication)
	}
	if gFatalHold.ScoreBP == nil || *gFatalHold.ScoreBP != 0 || gFatalHold.Passed == nil || *gFatalHold.Passed {
		t.Fatalf("fatalCtrl score=%v passed=%v, want 0/false", gFatalHold.ScoreBP, gFatalHold.Passed)
	}
}

func TestGroundedValidationRejections(t *testing.T) {
	grader := Grader()

	// 1. Half-grounded pack (one grounded non-sibling control reverted to base packet) must fail both Validate() and fixture.ValidatePack.
	pHalf := Cases()[0]
	for i := range pHalf.Controls {
		c := &pHalf.Controls[i]
		if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
			c.SiblingPacket = nil
			c.PacketSHA = pHalf.Case.PacketSHA
			for j := range c.Proofs {
				c.Proofs[j].CaseInputSHA = pHalf.Case.PacketSHA
			}
			break
		}
	}
	if err := grader.Validate(pHalf); err == nil {
		t.Fatal("Grader.Validate accepted half-grounded pack")
	}
	if _, err := fixture.ValidatePack(pHalf, fixture.ValidateOptions{Assets: groundeddocs.Assets(), RequireAssetBlobs: true}); err == nil {
		t.Fatal("fixture.ValidatePack accepted half-grounded pack")
	}

	// 2. Non-sibling cold control with SiblingPacket attached must fail both Validate() and fixture.ValidatePack.
	pColdSib := Cases()[0]
	for i := range pColdSib.Controls {
		c := &pColdSib.Controls[i]
		if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionCold {
			cp := clonePacket(pColdSib.Packet)
			cp.ItemKey = opaqueItemKey("bad-cold-variant")
			cp.Assets = slices.Clone(pColdSib.AssetManifest)
			sha := mustCanonicalSHA(cp)
			c.SiblingPacket = &cp
			c.PacketSHA = sha
			for j := range c.Proofs {
				c.Proofs[j].CaseInputSHA = sha
			}
			break
		}
	}
	if err := grader.Validate(pColdSib); err == nil {
		t.Fatal("Grader.Validate accepted non-sibling cold SiblingPacket")
	}
	if _, err := fixture.ValidatePack(pColdSib, fixture.ValidateOptions{Assets: groundeddocs.Assets(), RequireAssetBlobs: true}); err == nil {
		t.Fatal("fixture.ValidatePack accepted non-sibling cold SiblingPacket")
	}

	// 3. Grounded non-sibling SiblingPacket with empty Assets must fail both Validate() and fixture.ValidatePack.
	pEmptyGrnd := Cases()[0]
	emptyAssetsPkt := clonePacket(pEmptyGrnd.Packet)
	emptyAssetsPkt.ItemKey = opaqueItemKey("bad-empty-grounded")
	emptyAssetsPkt.Assets = []wire.AssetRef{}
	emptyAssetsSHA := mustCanonicalSHA(emptyAssetsPkt)
	for i := range pEmptyGrnd.Controls {
		c := &pEmptyGrnd.Controls[i]
		if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
			cp := clonePacket(emptyAssetsPkt)
			c.SiblingPacket = &cp
			c.PacketSHA = emptyAssetsSHA
			for j := range c.Proofs {
				c.Proofs[j].CaseInputSHA = emptyAssetsSHA
			}
		}
	}
	if err := grader.Validate(pEmptyGrnd); err == nil {
		t.Fatal("Grader.Validate accepted grounded SiblingPacket with empty assets")
	}
	if _, err := fixture.ValidatePack(pEmptyGrnd, fixture.ValidateOptions{Assets: groundeddocs.Assets(), RequireAssetBlobs: true}); err == nil {
		t.Fatal("fixture.ValidatePack accepted grounded SiblingPacket with empty assets")
	}
}
