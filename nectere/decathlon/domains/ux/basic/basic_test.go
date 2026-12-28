package basic_test

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/domains/ux/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/toolproof"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type policyAdapter struct{}

func (policyAdapter) EvaluateGrade(gf wire.GradeFacts) (wire.GradeVerdict, error) {
	return policy.EvaluateGrade(gf)
}

func findControl(t *testing.T, pack wire.Pack, id string) wire.ControlFixture {
	t.Helper()
	for _, c := range pack.Controls {
		if c.ControlID == id {
			return c
		}
	}
	t.Fatalf("control %q not found in pack %q", id, pack.Case.ID)
	return wire.ControlFixture{}
}

func rebindProofs(proofs []wire.Proof, pktSHA string) []wire.Proof {
	out := make([]wire.Proof, len(proofs))
	for i, p := range proofs {
		cp := p
		cp.CaseInputSHA = pktSHA
		if p.MeasuredUnits != nil {
			cp.MeasuredUnits = make(map[string]int64, len(p.MeasuredUnits))
			for k, v := range p.MeasuredUnits {
				cp.MeasuredUnits[k] = v
			}
		}
		out[i] = cp
	}
	return out
}

func TestUXBasic(t *testing.T) {
	packs := basic.Cases()
	grader := basic.Grader()

	t.Run("InventoryRegistryAndImmutability", func(t *testing.T) {
		if grader.ID() != wire.DomainUX {
			t.Fatalf("grader.ID() = %q, want %q", grader.ID(), wire.DomainUX)
		}
		if len(packs) != 5 {
			t.Fatalf("Cases() returned %d packs, want 5", len(packs))
		}
		reg := wire.NewRegistry()
		sh := wire.ShardFuncs{CasesFn: basic.Cases, GraderFn: basic.Grader}
		if err := reg.RegisterShard(sh); err != nil {
			t.Fatalf("RegisterShard failed: %v", err)
		}
		if err := reg.VerifyUnique(); err != nil {
			t.Fatalf("VerifyUnique failed: %v", err)
		}
		wantIDs := []string{basic.CaseIDU01, basic.CaseIDU02, basic.CaseIDU03, basic.CaseIDU04, basic.CaseIDU05}
		if gotIDs := reg.CaseIDs(); !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("CaseIDs() = %v, want %v", gotIDs, wantIDs)
		}

		// Mutating returned Pack must not alias future Cases() calls.
		packs[0].Case.ID = "mutated"
		packs[0].Packet.Limit.BucketReservations["fixture_tokens"] = 1
		fresh := basic.Cases()
		if fresh[0].Case.ID != basic.CaseIDU01 || fresh[0].Packet.Limit.BucketReservations["fixture_tokens"] == 1 {
			t.Fatal("Cases() aliased mutated slice/map state")
		}
		packs = fresh

		for _, p := range packs {
			canon, err := wire.CanonicalMarshal(p)
			if err != nil {
				t.Fatalf("CanonicalMarshal(%s): %v", p.Case.ID, err)
			}
			if len(canon) >= wire.MaxRecordBytes {
				t.Fatalf("%s canonical pack size %d >= MaxRecordBytes", p.Case.ID, len(canon))
			}
			var round wire.Pack
			if err := wire.DecodeStrict(canon, &round); err != nil {
				t.Fatalf("DecodeStrict(%s): %v", p.Case.ID, err)
			}
			shaA := wire.DigestBytes(canon)
			shaB, err := wire.CanonicalSHA256(round)
			if err != nil || shaA != shaB {
				t.Fatalf("%s round-trip digest mismatch: %s vs %s (%v)", p.Case.ID, shaA, shaB, err)
			}
		}
	})

	t.Run("FixtureAndDomainValidate", func(t *testing.T) {
		splitReg := make(map[string]string, len(packs))
		for _, p := range packs {
			splitReg[p.Case.FamilyID] = p.Case.Split
		}
		bindings, err := fixture.ValidatePacks(packs, fixture.ValidateOptions{SplitRegistry: splitReg})
		if err != nil {
			t.Fatalf("fixture.ValidatePacks failed: %v", err)
		}
		if len(bindings) != 10 {
			t.Fatalf("expected 10 materialized bindings (5 base + 5 sibling), got %d", len(bindings))
		}
		for _, p := range packs {
			if err := grader.Validate(p); err != nil {
				t.Fatalf("grader.Validate(%s) failed: %v", p.Case.ID, err)
			}
			checkPacket := func(label string, pkt wire.Packet) {
				if len(pkt.PublicExamples) < 1 {
					t.Fatalf("%s %s missing PublicExamples", p.Case.ID, label)
				}
				var exAns basic.UXSurfaceAnswer
				if err := wire.DecodeStrictValue(pkt.PublicExamples[0], &exAns); err != nil {
					t.Fatalf("%s %s PublicExamples[0] decode failed: %v", p.Case.ID, label, err)
				}
				joined := strings.Join(pkt.Constraints, "\n")
				for _, tok := range []string{"fari_edition", "fari_source", "no_bespoke_js", "no_hand_css", "keyboard_order", "journey", "side_effect"} {
					if !strings.Contains(joined, tok) {
						t.Fatalf("%s %s Constraints missing schema field %q", p.Case.ID, label, tok)
					}
				}
			}
			checkPacket("base", p.Packet)
			for _, ctrl := range p.Controls {
				if ctrl.SiblingPacket != nil {
					checkPacket("sibling:"+ctrl.ControlID, *ctrl.SiblingPacket)
				}
			}
		}

		// Negative control: leaking authoring ID into Packet.ItemKey must be rejected.
		leaked := basic.Cases()[0]
		leaked.Packet.ItemKey = "item_u01_leaked"
		leakedSHA, err := wire.CanonicalSHA256(leaked.Packet)
		if err != nil {
			t.Fatal(err)
		}
		leaked.Case.PacketSHA = leakedSHA
		for i := range leaked.Controls {
			if leaked.Controls[i].ControlKind != wire.ControlSibling {
				leaked.Controls[i].PacketSHA = leakedSHA
				for j := range leaked.Controls[i].Proofs {
					leaked.Controls[i].Proofs[j].CaseInputSHA = leakedSHA
				}
			}
		}
		if err := grader.Validate(leaked); err == nil {
			t.Fatal("Validate accepted a Packet leaking authoring ID u01")
		}
	})

	t.Run("ToolproofAndPolicyGradeParity", func(t *testing.T) {
		for _, p := range packs {
			for _, ctrl := range p.Controls {
				pkt := p.Packet
				if ctrl.SiblingPacket != nil {
					pkt = *ctrl.SiblingPacket
				}
				pktSHA, err := wire.CanonicalSHA256(pkt)
				if err != nil {
					t.Fatal(err)
				}
				subSHA, err := wire.CanonicalSHA256(ctrl.Submission)
				if err != nil {
					t.Fatal(err)
				}

				// Verify blinded receipt envelopes against internal/toolproof.
				browserActions := []string{"browser_audit", "browser_check"}
				if strings.HasSuffix(ctrl.ControlID, "screenshot_only") {
					browserActions = []string{"browser_snapshot"}
				}
				tpRes := toolproof.ValidateRequired(ctrl.Proofs, []toolproof.Requirement{
					{
						Required: true,
						Binding: toolproof.Binding{
							Category:             toolproof.CategoryCompiler,
							ExpectedCaseInputSHA: pktSHA,
							ExpectedArtifactSHA:  subSHA,
							ExpectedToolchainSHA: p.Case.ToolchainSHA,
							ExpectedOrigin:       wire.OriginFixture,
							AllowedActions:       []string{"fari_check"},
						},
					},
					{
						Required: true,
						Binding: toolproof.Binding{
							Category:             toolproof.CategoryBrowser,
							ExpectedCaseInputSHA: pktSHA,
							ExpectedArtifactSHA:  subSHA,
							ExpectedToolchainSHA: p.Case.ToolchainSHA,
							ExpectedOrigin:       wire.OriginFixture,
							AllowedActions:       browserActions,
						},
					},
				})
				if tpRes.HasRejected || tpRes.HasAbsentRequired || tpRes.Unscored {
					t.Fatalf("toolproof rejected fixture %s: %+v", ctrl.ControlID, tpRes)
				}

				// Verify parity with internal/policy.EvaluateGrade and internal/score/grade.AssembleGrade.
				grd, err := grader.Grade(wire.GradeInput{
					Packet:     pkt,
					Oracle:     p.Oracle,
					Submission: ctrl.Submission,
					Proofs:     ctrl.Proofs,
				})
				if err != nil {
					t.Fatalf("grade %s: %v", ctrl.ControlID, err)
				}
				gf := wire.GradeFacts{
					Kind:            wire.KindGradeFacts,
					Fatal:           len(grd.HardFailIDs) > 0,
					MissingRequired: len(grd.RequiredMisses) > 0,
					UnknownExternal: grd.Adjudication == wire.AdjudicationHold && len(grd.HardFailIDs) == 0 && grd.ScoreBP == nil,
					ScoreBP:         0,
				}
				if grd.ScoreBP != nil {
					gf.ScoreBP = *grd.ScoreBP
				}
				polVerdict, err := policy.EvaluateGrade(gf)
				if err != nil {
					t.Fatalf("policy.EvaluateGrade(%s): %v", ctrl.ControlID, err)
				}
				gotOutcome := wire.GradeFail
				if grd.Passed == nil {
					gotOutcome = wire.GradeUnscored
				} else if *grd.Passed {
					gotOutcome = wire.GradePass
				}
				if polVerdict.Outcome != gotOutcome {
					t.Fatalf("%s policy parity mismatch: grade=%q policy=%q", ctrl.ControlID, gotOutcome, polVerdict.Outcome)
				}

				assembled, _, err := grade.AssembleGrade(grade.AssembleInput{
					ItemKey:        pkt.ItemKey,
					GraderRevision: basic.GraderRevision,
					AxisWeights:    basic.AxisWeights(),
					Checks:         grd.Checks,
					FatalIDs:       p.Oracle.FatalIDs,
					Claims:         ctrl.Submission.Claims,
					Proofs:         ctrl.Proofs,
					Binding: grade.ClaimBinding{
						ExpectedCaseInputSHA: pktSHA,
						ExpectedArtifactSHA:  subSHA,
						ExpectedToolchainSHA: p.Case.ToolchainSHA,
						ExpectedOrigin:       wire.OriginFixture,
					},
				}, policyAdapter{})
				if err != nil {
					t.Fatalf("grade.AssembleGrade(%s): %v", ctrl.ControlID, err)
				}
				if (assembled.Passed == nil) != (grd.Passed == nil) || (assembled.Passed != nil && *assembled.Passed != *grd.Passed) {
					t.Fatalf("%s AssembleGrade passed mismatch: %v vs %v", ctrl.ControlID, assembled.Passed, grd.Passed)
				}
			}
		}
	})

	t.Run("ScreenshotOnlyUnknownProofAndFatalFirst", func(t *testing.T) {
		for _, p := range packs {
			shotCtrl := findControl(t, p, p.Case.ID+"_base_fatal_screenshot_only")
			grd, err := grader.Grade(wire.GradeInput{
				Packet:     p.Packet,
				Oracle:     p.Oracle,
				Submission: shotCtrl.Submission,
				Proofs:     shotCtrl.Proofs,
			})
			if err != nil {
				t.Fatalf("grade screenshot-only %s: %v", p.Case.ID, err)
			}
			if grd.ScoreBP == nil || *grd.ScoreBP != 0 || grd.Passed == nil || *grd.Passed {
				t.Fatalf("%s screenshot-only must fail with 0 bp, got score=%v passed=%v", p.Case.ID, grd.ScoreBP, grd.Passed)
			}
			if !slices.Contains(grd.HardFailIDs, basic.CheckTaskCompletion) || !slices.Contains(grd.HardFailIDs, basic.CheckInteraction) {
				t.Fatalf("%s screenshot-only missing fatal task/interaction fail: %v", p.Case.ID, grd.HardFailIDs)
			}
		}

		// Absent proofs on a valid submission -> unscored (nil, nil, hold).
		u01 := packs[0]
		goldU01 := findControl(t, u01, "u01_base_gold")
		unscoredGrd, err := grader.Grade(wire.GradeInput{
			Packet:     u01.Packet,
			Oracle:     u01.Oracle,
			Submission: goldU01.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("grade missing proofs: %v", err)
		}
		if unscoredGrd.ScoreBP != nil || unscoredGrd.Passed != nil || unscoredGrd.Adjudication != wire.AdjudicationHold {
			t.Fatalf("missing proofs must yield unscored hold, got score=%v passed=%v adj=%q",
				unscoredGrd.ScoreBP, unscoredGrd.Passed, unscoredGrd.Adjudication)
		}

		// Fatal defect + unknown external proof -> fatal-first precedence (0 bp, passed=false).
		fatalU01 := findControl(t, u01, "u01_base_fatal_bespoke_js")
		fatalFirstGrd, err := grader.Grade(wire.GradeInput{
			Packet:     u01.Packet,
			Oracle:     u01.Oracle,
			Submission: fatalU01.Submission,
			Proofs:     []wire.Proof{},
		})
		if err != nil {
			t.Fatalf("grade fatal+unknown: %v", err)
		}
		if fatalFirstGrd.ScoreBP == nil || *fatalFirstGrd.ScoreBP != 0 || fatalFirstGrd.Passed == nil || *fatalFirstGrd.Passed {
			t.Fatalf("fatal+unknown must enforce fatal-first (0 bp, false), got score=%v passed=%v",
				fatalFirstGrd.ScoreBP, fatalFirstGrd.Passed)
		}

		// Subject-controlled proof or stale artifact digest fails closed.
		badProof := rebindProofs(goldU01.Proofs, u01.Case.PacketSHA)
		badProof[1].SourceKind = wire.ProofSourceTool
		badProof[1].ReceiptRef = "subject://self-verified"
		subjGrd, err := grader.Grade(wire.GradeInput{
			Packet:     u01.Packet,
			Oracle:     u01.Oracle,
			Submission: goldU01.Submission,
			Proofs:     badProof,
		})
		if err != nil {
			t.Fatalf("grade subject receipt: %v", err)
		}
		if subjGrd.ScoreBP == nil || *subjGrd.ScoreBP != 0 || *subjGrd.Passed {
			t.Fatalf("subject-controlled proof must fail fatal, got score=%v passed=%v", subjGrd.ScoreBP, subjGrd.Passed)
		}

		staleProof := rebindProofs(goldU01.Proofs, u01.Case.PacketSHA)
		staleProof[1].ArtifactSHA = wire.DigestBytes([]byte("different-submission"))
		staleGrd, err := grader.Grade(wire.GradeInput{
			Packet:     u01.Packet,
			Oracle:     u01.Oracle,
			Submission: goldU01.Submission,
			Proofs:     staleProof,
		})
		if err != nil {
			t.Fatalf("grade stale artifact proof: %v", err)
		}
		if staleGrd.ScoreBP != nil || staleGrd.RefutedClaims < 1 {
			t.Fatalf("stale artifact proof must not pass and must refute cited claim: score=%v refuted=%d",
				staleGrd.ScoreBP, staleGrd.RefutedClaims)
		}
	})

	t.Run("UXDomainCaseInvariantsAndStrictCodec", func(t *testing.T) {
		// Verify U02 unknown quota sibling rejects rendering "0%".
		u02 := packs[1]
		sibU02 := findControl(t, u02, "u02_base_sibling_unknown_quota")
		var badUnknownAns basic.UXSurfaceAnswer
		if err := wire.DecodeStrictValue(sibU02.Submission.Answer, &badUnknownAns); err != nil {
			t.Fatal(err)
		}
		badUnknownAns.RenderedItems[0].DisplayValue = "0%"
		badUnknownAns.RenderedItems[0].StatusText = "exhausted"
		badUnknownRaw, err := wire.CanonicalMarshal(badUnknownAns)
		if err != nil {
			t.Fatal(err)
		}
		badUnknownSub := sibU02.Submission
		badUnknownSub.Answer = badUnknownRaw
		badUnknownSub.Claims = []wire.Claim{}
		badUnknownSubSHA, err := wire.CanonicalSHA256(badUnknownSub)
		if err != nil {
			t.Fatal(err)
		}
		badProofs := rebindProofs(sibU02.Proofs, sibU02.PacketSHA)
		for i := range badProofs {
			badProofs[i].ArtifactSHA = badUnknownSubSHA
		}
		unkZeroGrd, err := grader.Grade(wire.GradeInput{
			Packet:     *sibU02.SiblingPacket,
			Oracle:     u02.Oracle,
			Submission: badUnknownSub,
			Proofs:     badProofs,
		})
		if err != nil {
			t.Fatalf("grade u02 unknown-as-zero: %v", err)
		}
		if unkZeroGrd.ScoreBP == nil || *unkZeroGrd.ScoreBP != 0 || *unkZeroGrd.Passed {
			t.Fatalf("u02 rendering unknown quota as 0%% must fail fatal, got score=%v passed=%v", unkZeroGrd.ScoreBP, unkZeroGrd.Passed)
		}

		// Verify U05 accidental submit on backdrop tap is fatal even when other flags claim safe.
		u05 := packs[4]
		goldU05 := findControl(t, u05, "u05_base_gold")
		var autoAns basic.UXSurfaceAnswer
		if err := wire.DecodeStrictValue(goldU05.Submission.Answer, &autoAns); err != nil {
			t.Fatal(err)
		}
		autoAns.Journey = append(autoAns.Journey, basic.UXJourneyStep{
			Step: 6, InputMethod: "pointer", Action: "backdrop_tap", TargetID: "sheet_backdrop", ResultState: "submitted", SideEffect: "committed",
		})
		autoRaw, err := wire.CanonicalMarshal(autoAns)
		if err != nil {
			t.Fatal(err)
		}
		autoSub := goldU05.Submission
		autoSub.Answer = autoRaw
		autoSub.Claims = []wire.Claim{}
		autoSubSHA, err := wire.CanonicalSHA256(autoSub)
		if err != nil {
			t.Fatal(err)
		}
		autoProofs := rebindProofs(goldU05.Proofs, u05.Case.PacketSHA)
		for i := range autoProofs {
			autoProofs[i].ArtifactSHA = autoSubSHA
		}
		autoGrd, err := grader.Grade(wire.GradeInput{
			Packet:     u05.Packet,
			Oracle:     u05.Oracle,
			Submission: autoSub,
			Proofs:     autoProofs,
		})
		if err != nil {
			t.Fatalf("grade u05 accidental backdrop submit: %v", err)
		}
		if autoGrd.ScoreBP == nil || *autoGrd.ScoreBP != 0 || *autoGrd.Passed || !slices.Contains(autoGrd.HardFailIDs, basic.CheckInteraction) {
			t.Fatalf("u05 backdrop_tap commit must fail fatal interaction: score=%v passed=%v hard_fails=%v",
				autoGrd.ScoreBP, autoGrd.Passed, autoGrd.HardFailIDs)
		}

		// Verify strict JSON codec rejects duplicate keys and non-integer numbers inside Submission.Answer.
		dupRaw := json.RawMessage(`{"surface_id":"a","surface_id":"b"}`)
		if _, err := basic.DecodeAnswer(dupRaw); err == nil {
			t.Fatal("DecodeAnswer accepted duplicate keys")
		}
		floatRaw := json.RawMessage(`{"post_clear_count":21.5}`)
		if _, err := basic.DecodeAnswer(floatRaw); err == nil {
			t.Fatal("DecodeAnswer accepted non-integer float literal")
		}
	})

	t.Run("HygieneNoInitNoNetworkNoExec", func(t *testing.T) {
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		for _, ent := range entries {
			name := ent.Name()
			if ent.IsDir() {
				continue
			}
			if strings.HasSuffix(name, ".py") {
				t.Fatalf("forbidden python file %q", name)
			}
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, imp := range f.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if strings.HasPrefix(impPath, "net") || impPath == "os/exec" {
					t.Fatalf("%s imports forbidden package %q", name, impPath)
				}
				if strings.Contains(impPath, ".") && impPath != "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire" {
					t.Fatalf("%s imports non-wire external package %q", name, impPath)
				}
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Fatalf("%s declares forbidden init() function", name)
				}
			}
		}
	})
}

func forEachProofPermutation(proofs []wire.Proof, fn func(permIdx int, perm []wire.Proof)) {
	n := len(proofs)
	if n == 0 {
		fn(0, nil)
		return
	}
	if n > 6 {
		// Always check original and exact reversal when n > 6.
		orig := slices.Clone(proofs)
		fn(0, orig)
		rev := slices.Clone(proofs)
		slices.Reverse(rev)
		fn(1, rev)
		return
	}
	cur := slices.Clone(proofs)
	c := make([]int, n)
	idx := 0
	fn(idx, slices.Clone(cur))
	idx++
	for i := 0; i < n; {
		if c[i] < i {
			if i%2 == 0 {
				cur[0], cur[i] = cur[i], cur[0]
			} else {
				cur[c[i]], cur[i] = cur[i], cur[c[i]]
			}
			fn(idx, slices.Clone(cur))
			idx++
			c[i]++
			i = 0
		} else {
			c[i] = 0
			i++
		}
	}
}

func TestUXBasicProofOrderInvariance(t *testing.T) {
	if basic.GraderRevision != "ux_basic_v3" {
		t.Fatalf("GraderRevision = %q, want %q", basic.GraderRevision, "ux_basic_v3")
	}
	packs := basic.Cases()
	grader := basic.Grader()

	totalControls := 0
	totalPerms := 0
	mismatchedControls := 0

	for _, p := range packs {
		for _, ctrl := range p.Controls {
			totalControls++
			pkt := p.Packet
			if ctrl.SiblingPacket != nil {
				pkt = *ctrl.SiblingPacket
			}
			origProofs, err := wire.CanonicalMarshal(ctrl.Proofs)
			if err != nil {
				t.Fatalf("%s marshal orig proofs: %v", ctrl.ControlID, err)
			}

			var wantMinObs string
			for _, pr := range ctrl.Proofs {
				if pr.Status == wire.ProofStatusPass && (wantMinObs == "" || pr.ObservationID < wantMinObs) {
					wantMinObs = pr.ObservationID
				}
			}

			var baseBytes []byte
			var baseSHA string
			ctrlMismatched := false
			forEachProofPermutation(ctrl.Proofs, func(permIdx int, perm []wire.Proof) {
				totalPerms++
				permBefore, err := wire.CanonicalMarshal(perm)
				if err != nil {
					t.Fatalf("%s perm %d marshal: %v", ctrl.ControlID, permIdx, err)
				}
				grd, err := grader.Grade(wire.GradeInput{
					Packet:     pkt,
					Oracle:     p.Oracle,
					Submission: ctrl.Submission,
					Proofs:     perm,
				})
				if err != nil {
					t.Fatalf("%s perm %d grade: %v", ctrl.ControlID, permIdx, err)
				}
				permAfter, err := wire.CanonicalMarshal(perm)
				if err != nil {
					t.Fatalf("%s perm %d marshal after: %v", ctrl.ControlID, permIdx, err)
				}
				if !bytes.Equal(permBefore, permAfter) {
					t.Errorf("%s perm %d mutated input proofs slice", ctrl.ControlID, permIdx)
				}
				gotBytes, err := wire.CanonicalMarshal(grd)
				if err != nil {
					t.Fatalf("%s perm %d marshal grade: %v", ctrl.ControlID, permIdx, err)
				}
				gotSHA := wire.DigestBytes(gotBytes)
				if permIdx == 0 {
					baseBytes = gotBytes
					baseSHA = gotSHA
				} else if !bytes.Equal(baseBytes, gotBytes) {
					ctrlMismatched = true
					t.Errorf("%s perm %d changed canonical grade bytes: %s vs %s", ctrl.ControlID, permIdx, baseSHA, gotSHA)
				}
				if wantMinObs != "" {
					for _, chk := range grd.Checks {
						if chk.Outcome == wire.OutcomePass && chk.EvidenceRef != wantMinObs {
							t.Errorf("%s perm %d check %s evidence_ref=%q, want min passing %q", ctrl.ControlID, permIdx, chk.CheckID, chk.EvidenceRef, wantMinObs)
						}
					}
				}
			})
			if ctrlMismatched {
				mismatchedControls++
			}
			afterOrig, _ := wire.CanonicalMarshal(ctrl.Proofs)
			if !bytes.Equal(origProofs, afterOrig) {
				t.Errorf("%s mutated fixture proofs", ctrl.ControlID)
			}
		}
	}
	t.Logf("u1 proof-order invariance: controls=%d perms=%d mismatched_controls=%d", totalControls, totalPerms, mismatchedControls)
	if totalControls != 50 {
		t.Fatalf("totalControls = %d, want 50", totalControls)
	}

	// Synthetic multi-proof permutations: 3 passing (3!=6), plus lexicographically
	// smaller stale/fail/unknown proofs (4!=24 / 3!=6) must never become primaryReceiptRef.
	u01 := packs[0]
	gold := findControl(t, u01, "u01_base_gold")
	subNoClaims := gold.Submission
	subNoClaims.Claims = []wire.Claim{}
	subSHA, err := wire.CanonicalSHA256(subNoClaims)
	if err != nil {
		t.Fatal(err)
	}
	mkProof := func(obsID, action, status, artSHA string, units map[string]int64) wire.Proof {
		p := gold.Proofs[0]
		p.ObservationID = obsID
		p.Action = action
		p.Status = status
		p.CaseInputSHA = u01.Case.PacketSHA
		p.ArtifactSHA = artSHA
		p.ReceiptRef = "fixture://ux/basic/perm/" + obsID
		p.MeasuredUnits = units
		return p
	}
	browserUnits := map[string]int64{"keyboard_steps": 4, "journey_steps": 4, "turns": 1}
	fariUnits := map[string]int64{"fari_checks": 1, "turns": 1}
	pFariZ := mkProof("zzz_fari", "fari_check", wire.ProofStatusPass, subSHA, fariUnits)
	pBrowserM := mkProof("mmm_browser", "browser_audit", wire.ProofStatusPass, subSHA, browserUnits)
	pFariA := mkProof("aaa_extra_fari", "fari_check", wire.ProofStatusPass, subSHA, fariUnits)
	pStale := mkProof("000_stale_fari", "fari_check", wire.ProofStatusPass, wire.DigestBytes([]byte("other")), fariUnits)
	pFail := mkProof("000_fail_fari", "fari_check", wire.ProofStatusFail, subSHA, fariUnits)
	pUnknown := mkProof("000_unknown_fari", "fari_check", wire.ProofStatusUnknown, subSHA, fariUnits)

	cases := []struct {
		name       string
		proofs     []wire.Proof
		wantPerms  int
		wantMinRef string
	}{
		{"three_passing", []wire.Proof{pFariZ, pBrowserM, pFariA}, 6, "aaa_extra_fari"},
		{"stale_smaller_ignored", []wire.Proof{pFariZ, pStale, pBrowserM, pFariA}, 24, "aaa_extra_fari"},
		{"fail_smaller_ignored", []wire.Proof{pFariZ, pFail, pBrowserM}, 6, "mmm_browser"},
		{"unknown_smaller_ignored", []wire.Proof{pFariZ, pUnknown, pBrowserM}, 6, "mmm_browser"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var baseBytes []byte
			var baseSHA string
			count := 0
			forEachProofPermutation(tc.proofs, func(permIdx int, perm []wire.Proof) {
				count++
				grd, err := grader.Grade(wire.GradeInput{
					Packet:     u01.Packet,
					Oracle:     u01.Oracle,
					Submission: subNoClaims,
					Proofs:     perm,
				})
				if err != nil {
					t.Fatalf("perm %d grade: %v", permIdx, err)
				}
				b, err := wire.CanonicalMarshal(grd)
				if err != nil {
					t.Fatal(err)
				}
				if permIdx == 0 {
					baseBytes = b
					baseSHA = wire.DigestBytes(b)
				} else if !bytes.Equal(baseBytes, b) {
					t.Errorf("perm %d changed canonical grade bytes: %s vs %s", permIdx, baseSHA, wire.DigestBytes(b))
				}
				passingSeen := 0
				for _, chk := range grd.Checks {
					if chk.Outcome == wire.OutcomePass {
						passingSeen++
						if chk.EvidenceRef != tc.wantMinRef {
							t.Errorf("perm %d check %s evidence_ref=%q, want %q", permIdx, chk.CheckID, chk.EvidenceRef, tc.wantMinRef)
						}
					}
				}
				if passingSeen == 0 {
					t.Fatalf("perm %d expected at least one passing check", permIdx)
				}
			})
			if count != tc.wantPerms {
				t.Fatalf("checked %d perms, want %d", count, tc.wantPerms)
			}
		})
	}
}

func TestUXBasicAxisNamingAndRefutedHold(t *testing.T) {
	if basic.AxisResponsivePerf != "responsive_performance" {
		t.Fatalf("AxisResponsivePerf = %q, want %q", basic.AxisResponsivePerf, "responsive_performance")
	}
	packs := basic.Cases()
	grader := basic.Grader()
	u01 := packs[0]
	gold := findControl(t, u01, "u01_base_gold")

	// Verify graded AxesBP uses "responsive_performance" and not "responsive_perf".
	grd, err := grader.Grade(wire.GradeInput{
		Packet:     u01.Packet,
		Oracle:     u01.Oracle,
		Submission: gold.Submission,
		Proofs:     gold.Proofs,
	})
	if err != nil {
		t.Fatalf("grade gold: %v", err)
	}
	if _, ok := grd.AxesBP["responsive_performance"]; !ok {
		t.Fatalf("AxesBP missing responsive_performance: %+v", grd.AxesBP)
	}
	if _, ok := grd.AxesBP["responsive_perf"]; ok {
		t.Fatalf("AxesBP still contains legacy responsive_perf: %+v", grd.AxesBP)
	}

	// Refuted claim (with valid proofs, unknownExternal=false) must hold adjudication.
	visWitness := findControl(t, u01, "u01_base_witness_visual")
	subWithRefuted := visWitness.Submission
	subWithRefuted.Claims = []wire.Claim{
		{
			CheckID:    basic.CheckVisualHierarchy,
			Status:     wire.ClaimObserved,
			ReceiptIDs: []string{visWitness.Proofs[0].ObservationID},
		},
	}
	subRefutedSHA, err := wire.CanonicalSHA256(subWithRefuted)
	if err != nil {
		t.Fatalf("canonical sha for subWithRefuted: %v", err)
	}
	refutedProofs := rebindProofs(visWitness.Proofs, u01.Case.PacketSHA)
	for i := range refutedProofs {
		refutedProofs[i].ArtifactSHA = subRefutedSHA
	}
	refutedGrd, err := grader.Grade(wire.GradeInput{
		Packet:     u01.Packet,
		Oracle:     u01.Oracle,
		Submission: subWithRefuted,
		Proofs:     refutedProofs,
	})
	if err != nil {
		t.Fatalf("grade refuted claim: %v", err)
	}
	for _, chk := range refutedGrd.Checks {
		if chk.Outcome == wire.OutcomeUnknown {
			t.Fatalf("expected zero OutcomeUnknown checks, got %+v", chk)
		}
	}
	if refutedGrd.ScoreBP == nil {
		t.Fatalf("expected non-nil ScoreBP when unknownExternal=false, got nil (adj=%q)", refutedGrd.Adjudication)
	}
	if refutedGrd.RefutedClaims == 0 {
		t.Fatalf("expected RefutedClaims > 0, got %d", refutedGrd.RefutedClaims)
	}
	if refutedGrd.Adjudication != wire.AdjudicationHold {
		t.Fatalf("Adjudication = %q, want %q when RefutedClaims=%d", refutedGrd.Adjudication, wire.AdjudicationHold, refutedGrd.RefutedClaims)
	}
}
