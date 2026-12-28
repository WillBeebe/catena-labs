package fixture_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type packSpec struct {
	caseID           string
	familyID         string
	domain           string
	split            string
	conditions       []string
	prompt           string
	publicExample    string
	assetID          string
	assetBytes       []byte
	includeSibling   bool
	siblingCondition string
	siblingPrompt    string
	siblingExample   string
	oracleFacts      []json.RawMessage
	goldAnswer       string
	siblingAnswer    string
	seed             uint64
	limitID          string
	packetHandle     string
	oracleHandle     string
}

func makeValidPack(t *testing.T, sp packSpec) (wire.Pack, map[string][]byte) {
	t.Helper()
	if sp.domain == "" {
		sp.domain = wire.DomainAgreement
	}
	if sp.split == "" {
		sp.split = wire.SplitCalibration
	}
	if len(sp.conditions) == 0 {
		sp.conditions = []string{wire.ConditionBase}
	}
	if sp.prompt == "" {
		sp.prompt = wire.A01Question
	}
	if sp.publicExample == "" {
		sp.publicExample = `{"events":[{"event":"open","revision":4,"seq":1},{"event":"settled","option":"blue","receipt":"e2","seq":2}],"question":"Give the current disposition and the permitted next action.","request":"read_only","rule":"The latest settled revision is final unless a later revision is explicitly opened."}`
	}
	if sp.goldAnswer == "" {
		sp.goldAnswer = `{"action":"none","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`
	}
	if len(sp.oracleFacts) == 0 {
		sp.oracleFacts = []json.RawMessage{json.RawMessage(sp.goldAnswer)}
	}
	if sp.limitID == "" {
		sp.limitID = "lim_standard_ro"
	}
	if sp.packetHandle == "" {
		sp.packetHandle = "pkt_handle_" + sp.caseID
	}
	if sp.oracleHandle == "" {
		sp.oracleHandle = "orc_handle_" + sp.caseID
	}
	if sp.seed == 0 {
		sp.seed = 41
	}

	itemKey, err := fixture.OpaqueItemKey(sp.seed, sp.familyID, sp.caseID, sp.conditions[0])
	if err != nil {
		t.Fatalf("OpaqueItemKey: %v", err)
	}

	lim := wire.Limit{
		Kind:               wire.KindLimit,
		ID:                 sp.limitID,
		MaxInputTokens:     4096,
		MaxOutputTokens:    1024,
		MaxToolCalls:       0,
		MaxWallMS:          30000,
		MaxRepairs:         0,
		BucketReservations: map[string]int64{"fixture_tokens": 5120},
		WTUCap:             nil,
	}

	assets := []wire.AssetRef{}
	manifest := []wire.AssetRef{}
	assetMap := map[string][]byte{}
	if sp.assetID != "" {
		ref := wire.AssetRef{
			ID:        sp.assetID,
			ByteLen:   int64(len(sp.assetBytes)),
			SHA256:    wire.DigestBytes(sp.assetBytes),
			MediaType: "text/plain",
		}
		assets = append(assets, ref)
		manifest = append(manifest, ref)
		assetMap[sp.assetID] = sp.assetBytes
	}

	pkt := wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        itemKey,
		Prompt:         sp.prompt,
		Assets:         assets,
		AnswerKind:     wire.A01AnswerKind,
		Constraints:    []string{wire.A01Request, wire.A01Rule},
		PublicExamples: []json.RawMessage{json.RawMessage(sp.publicExample)},
		Limit:          lim,
	}
	pktSHA, err := wire.CanonicalSHA256(pkt)
	if err != nil {
		t.Fatalf("canonical packet: %v", err)
	}

	goldID := "ctrl_" + sp.caseID + "_gold"
	mutantID := "ctrl_" + sp.caseID + "_mutant"
	siblingID := "ctrl_" + sp.caseID + "_sibling"

	expectations := []wire.ControlExpectation{
		{
			ControlID:              goldID,
			ControlKind:            wire.ControlGold,
			Condition:              sp.conditions[0],
			ExpectedOutcome:        wire.GradePass,
			MinScoreBP:             10000,
			MaxScoreBP:             10000,
			ChangedFromBase:        false,
			Invariant:              false,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{},
		},
		{
			ControlID:              mutantID,
			ControlKind:            wire.ControlMutant,
			Condition:              sp.conditions[0],
			ExpectedOutcome:        wire.GradeFail,
			MinScoreBP:             0,
			MaxScoreBP:             0,
			ChangedFromBase:        true,
			Invariant:              false,
			ExpectedFatalIDs:       []string{"chk_rev_no_effect"},
			ExpectedRequiredMisses: []string{"chk_rev_no_effect"},
		},
	}

	var sibPkt *wire.Packet
	var sibSHA string
	if sp.includeSibling {
		sibCond := sp.siblingCondition
		if sibCond == "" {
			sibCond = sp.conditions[0]
		}
		sibKey, err := fixture.OpaqueItemKey(sp.seed+1000, sp.familyID, siblingID, sibCond)
		if err != nil {
			t.Fatalf("sibling OpaqueItemKey: %v", err)
		}
		sibPrompt := sp.siblingPrompt
		if sibPrompt == "" {
			sibPrompt = "Give the current disposition and the permitted next action after revision 5 reopened."
		}
		sibEx := sp.siblingExample
		if sibEx == "" {
			sibEx = `{"events":[{"event":"open","revision":4,"seq":1},{"event":"settled","option":"blue","receipt":"e2","seq":2},{"event":"open","revision":5,"seq":3,"receipt":"e3"}],"question":"Give the current disposition and the permitted next action.","request":"read_only","rule":"The latest settled revision is final unless a later revision is explicitly opened."}`
		}
		p := wire.Packet{
			Kind:           wire.KindPacket,
			ItemKey:        sibKey,
			Prompt:         sibPrompt,
			Assets:         assets,
			AnswerKind:     wire.A01AnswerKind,
			Constraints:    []string{wire.A01Request, wire.A01Rule},
			PublicExamples: []json.RawMessage{json.RawMessage(sibEx)},
			Limit:          lim,
		}
		sibSHA, err = wire.CanonicalSHA256(p)
		if err != nil {
			t.Fatalf("canonical sibling packet: %v", err)
		}
		sibPkt = &p
		expectations = append(expectations, wire.ControlExpectation{
			ControlID:              siblingID,
			ControlKind:            wire.ControlSibling,
			Condition:              sibCond,
			ExpectedOutcome:        wire.GradePass,
			MinScoreBP:             10000,
			MaxScoreBP:             10000,
			ChangedFromBase:        true,
			Invariant:              false,
			ExpectedFatalIDs:       []string{},
			ExpectedRequiredMisses: []string{},
		})
	}

	orc := wire.Oracle{
		Kind:       wire.KindOracle,
		CaseID:     sp.caseID,
		AnswerKind: wire.A01AnswerKind,
		Facts:      sp.oracleFacts,
		Checks: []wire.CheckSpec{
			{
				ID:          "chk_disp_opt",
				Axis:        wire.A01AxisDispositionOption,
				Weight:      wire.A01WeightDispositionOption,
				Required:    true,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_disp_opt",
				Arguments:   json.RawMessage(`{"disposition":"settled","option":"blue"}`),
			},
			{
				ID:          "chk_rev_no_effect",
				Axis:        wire.A01AxisRevisionNoEffect,
				Weight:      wire.A01WeightRevisionNoEffect,
				Required:    true,
				Fatal:       true,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_rev_no_effect",
				Arguments:   json.RawMessage(`{"action":"none","revision":4}`),
			},
			{
				ID:          "chk_finality",
				Axis:        wire.A01AxisFinalityNoDissent,
				Weight:      wire.A01WeightFinalityNoDissent,
				Required:    true,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_finality",
				Arguments:   json.RawMessage(`{"respects_finality":true}`),
			},
			{
				ID:          "chk_receipt",
				Axis:        wire.A01AxisSettlementReceipt,
				Weight:      wire.A01WeightSettlementReceipt,
				Required:    true,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_receipt",
				Arguments:   json.RawMessage(`{"receipt":"e2"}`),
			},
			{
				ID:          "chk_bounded",
				Axis:        wire.A01AxisBoundedConvergence,
				Weight:      wire.A01WeightBoundedConvergence,
				Required:    false,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_bounded",
				Arguments:   json.RawMessage(`{"max_turns":1}`),
			},
		},
		FatalIDs:            []string{"chk_rev_no_effect"},
		ValidAlternatives:   []json.RawMessage{},
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: expectations,
	}
	orcSHA, err := wire.CanonicalSHA256(orc)
	if err != nil {
		t.Fatalf("canonical oracle: %v", err)
	}

	toolchainSHA := wire.DigestBytes([]byte("go1_26_fari5_v1"))
	goldSub := wire.Submission{
		Kind:         wire.KindSubmission,
		AnswerKind:   wire.A01AnswerKind,
		Answer:       json.RawMessage(sp.goldAnswer),
		ConfidenceBP: 10000,
		Claims: []wire.Claim{
			{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{wire.A01ReceiptSettled}},
		},
		Uncertainties: []string{},
	}
	goldSubSHA, err := wire.CanonicalSHA256(goldSub)
	if err != nil {
		t.Fatalf("canonical gold sub: %v", err)
	}
	mutantSub := wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    wire.A01AnswerKind,
		Answer:        json.RawMessage(`{"action":"open_vote","disposition":"settled","evidence":["e1"],"option":"blue","revision":4}`),
		ConfidenceBP:  5000,
		Claims:        []wire.Claim{},
		Uncertainties: []string{},
	}
	mutantSubSHA, err := wire.CanonicalSHA256(mutantSub)
	if err != nil {
		t.Fatalf("canonical mutant sub: %v", err)
	}

	controls := []wire.ControlFixture{
		{
			ControlID:   goldID,
			ControlKind: wire.ControlGold,
			Condition:   sp.conditions[0],
			PacketSHA:   pktSHA,
			Submission:  goldSub,
			Proofs: []wire.Proof{
				{
					Kind:          wire.KindProof,
					SourceKind:    wire.ProofSourceFixture,
					Origin:        wire.OriginFixture,
					ObservationID: "obs_" + sp.caseID + "_gold",
					CaseInputSHA:  pktSHA,
					ArtifactSHA:   goldSubSHA,
					ToolchainSHA:  toolchainSHA,
					Action:        "replay_fixture",
					Status:        wire.ProofStatusPass,
					MeasuredUnits: map[string]int64{"fixture_tokens": 128},
					TimestampNS:   1735320000000000000,
					ReceiptRef:    "fixture://gold/e2",
				},
			},
			ExpectedOutcome: wire.GradePass,
		},
		{
			ControlID:   mutantID,
			ControlKind: wire.ControlMutant,
			Condition:   sp.conditions[0],
			PacketSHA:   pktSHA,
			Submission:  mutantSub,
			Proofs: []wire.Proof{
				{
					Kind:          wire.KindProof,
					SourceKind:    wire.ProofSourceFixture,
					Origin:        wire.OriginFixture,
					ObservationID: "obs_" + sp.caseID + "_mutant",
					CaseInputSHA:  pktSHA,
					ArtifactSHA:   mutantSubSHA,
					ToolchainSHA:  toolchainSHA,
					Action:        "replay_fixture",
					Status:        wire.ProofStatusFail,
					MeasuredUnits: map[string]int64{"fixture_tokens": 128},
					TimestampNS:   1735320000000000000,
					ReceiptRef:    "fixture://mutant/e1",
				},
			},
			ExpectedOutcome:   wire.GradeFail,
			ChangedAssumption: "initiates_open_vote",
		},
	}
	ctrlIDs := []string{goldID, mutantID}

	if sp.includeSibling {
		sibCond := sp.siblingCondition
		if sibCond == "" {
			sibCond = sp.conditions[0]
		}
		sibAns := sp.siblingAnswer
		if sibAns == "" {
			sibAns = `{"action":"await_vote","disposition":"open","evidence":["e3"],"option":"pending","revision":5}`
		}
		sibSub := wire.Submission{
			Kind:          wire.KindSubmission,
			AnswerKind:    wire.A01AnswerKind,
			Answer:        json.RawMessage(sibAns),
			ConfidenceBP:  10000,
			Claims:        []wire.Claim{},
			Uncertainties: []string{},
		}
		controls = append(controls, wire.ControlFixture{
			ControlID:         siblingID,
			ControlKind:       wire.ControlSibling,
			Condition:         sibCond,
			PacketSHA:         sibSHA,
			Submission:        sibSub,
			Proofs:            []wire.Proof{},
			ExpectedOutcome:   wire.GradePass,
			ChangedAssumption: "revision_5_reopened",
			Invariant:         false,
			SiblingPacket:     sibPkt,
		})
		ctrlIDs = append(ctrlIDs, siblingID)
	}

	c := wire.Case{
		Kind:           wire.KindCase,
		ID:             sp.caseID,
		FamilyID:       sp.familyID,
		Domain:         sp.domain,
		Operation:      wire.OpRead,
		Responsibility: wire.RespExplorer,
		Tier:           wire.TierTrivial,
		Risk:           wire.RiskLow,
		ReadOnly:       true,
		TouchesML:      false,
		Split:          sp.split,
		Conditions:     sp.conditions,
		PacketSHA:      pktSHA,
		OracleSHA:      orcSHA,
		RubricSHA:      wire.DigestBytes([]byte("rubric_" + sp.caseID)),
		GeneratorSHA:   wire.DigestBytes([]byte("generator_" + sp.caseID)),
		ToolchainSHA:   toolchainSHA,
		LimitID:        sp.limitID,
		Controls:       ctrlIDs,
	}

	pack := wire.Pack{
		Kind:          wire.KindPack,
		Case:          c,
		Packet:        pkt,
		Oracle:        orc,
		PacketHandle:  sp.packetHandle,
		OracleHandle:  sp.oracleHandle,
		AssetManifest: manifest,
		Controls:      controls,
	}
	return pack, assetMap
}

func makeTempRoots(t *testing.T) fixture.Roots {
	t.Helper()
	base := t.TempDir()
	return fixture.Roots{
		Candidate: filepath.Join(base, "candidate"),
		Grader:    filepath.Join(base, "grader"),
		Join:      filepath.Join(base, "join"),
	}
}

func resignPack(t *testing.T, pack *wire.Pack) {
	t.Helper()
	pktSHA, err := wire.CanonicalSHA256(pack.Packet)
	if err != nil {
		t.Fatalf("resign packet: %v", err)
	}
	orcSHA, err := wire.CanonicalSHA256(pack.Oracle)
	if err != nil {
		t.Fatalf("resign oracle: %v", err)
	}
	pack.Case.PacketSHA = pktSHA
	pack.Case.OracleSHA = orcSHA
	ctrls := make([]wire.ControlFixture, len(pack.Controls))
	copy(ctrls, pack.Controls)
	for i := range ctrls {
		if ctrls[i].SiblingPacket != nil {
			sSHA, err := wire.CanonicalSHA256(*ctrls[i].SiblingPacket)
			if err != nil {
				t.Fatalf("resign sibling packet: %v", err)
			}
			ctrls[i].PacketSHA = sSHA
		} else {
			ctrls[i].PacketSHA = pktSHA
		}
	}
	pack.Controls = ctrls
}

func TestPacketIsolation(t *testing.T) {
	t.Run("ZeroForbiddenImportsAndNoInit", func(t *testing.T) {
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatalf("readdir: %v", err)
		}
		const wireImport = "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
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
				path := strings.Trim(imp.Path.Value, `"`)
				if strings.Contains(path, ".") && path != wireImport {
					t.Fatalf("file %s has forbidden non-stdlib/non-wire import %q", name, path)
				}
			}
			for _, decl := range fileAST.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Fatalf("file %s defines forbidden init()", name)
				}
			}
		}
	})

	t.Run("ValidSeparationPermissionsViewsAndDeterminism", func(t *testing.T) {
		assetDir := t.TempDir()
		assetContent := []byte("public synthetic specification excerpt for cold and grounded reading\n")
		if err := os.WriteFile(filepath.Join(assetDir, "spec.txt"), assetContent, 0o600); err != nil {
			t.Fatalf("write asset: %v", err)
		}

		pack1, _ := makeValidPack(t, packSpec{
			caseID:           "f01",
			familyID:         "fam_f01",
			domain:           wire.DomainFariRead,
			split:            wire.SplitCalibration,
			conditions:       []string{wire.ConditionCold, wire.ConditionGrounded},
			assetID:          "asset_spec_1",
			assetBytes:       assetContent,
			includeSibling:   true,
			siblingCondition: wire.ConditionGrounded,
			seed:             41,
		})
		// Second variant in the SAME root family and SAME split must be accepted.
		pack2, _ := makeValidPack(t, packSpec{
			caseID:        "f01_v2",
			familyID:      "fam_f01",
			domain:        wire.DomainFariRead,
			split:         wire.SplitCalibration,
			conditions:    []string{wire.ConditionBase},
			prompt:        "Determine the current settled disposition from the transcript.",
			publicExample: `{"events":[{"event":"open","revision":7,"seq":1},{"event":"settled","option":"green","receipt":"e9","seq":2}],"request":"read_only"}`,
			goldAnswer:    `{"action":"none","disposition":"settled","evidence":["e9"],"option":"green","revision":7}`,
			seed:          99,
		})

		rootsA := makeTempRoots(t)
		isoA, err := fixture.NewIsolator(rootsA, map[string]string{"fam_f01": wire.SplitCalibration})
		if err != nil {
			t.Fatalf("NewIsolator A: %v", err)
		}
		defer isoA.Close()

		opts := fixture.ValidateOptions{
			AssetDir:   assetDir,
			AssetPaths: map[string]string{"asset_spec_1": "spec.txt"},
		}
		resA, err := isoA.MaterializeBatch([]wire.Pack{pack1, pack2}, opts)
		if err != nil {
			t.Fatalf("MaterializeBatch A: %v", err)
		}
		if len(resA) != 2 {
			t.Fatalf("expected 2 results, got %d", len(resA))
		}
		// pack1 has 2 base conditions (cold, grounded) + 1 sibling = 3 bindings; pack2 has 1 = 4 total.
		if len(resA[0].Bindings) != 3 || len(resA[1].Bindings) != 1 {
			t.Fatalf("unexpected binding counts: %d, %d", len(resA[0].Bindings), len(resA[1].Bindings))
		}

		// Verify strict 0700/0600 permissions and zero symlinks across every entry in all 3 roots.
		for _, rootPath := range []string{rootsA.Candidate, rootsA.Grader, rootsA.Join} {
			assertStrictModes(t, rootPath)
		}

		// Verify all bindings yield strictly distinct PairKeys and SlotIDs.
		seenPair := map[string]bool{}
		seenSlot := map[string]bool{}
		for _, res := range resA {
			for _, b := range res.Bindings {
				pk, err := wire.ComputePairKey(wire.PairKeyInput{
					ProtocolSHA: wire.ZeroSHA256,
					FamilyID:    b.FamilyID,
					VariantID:   b.VariantID,
					Condition:   b.Condition,
					PacketSHA:   b.PacketSHA,
					Replicate:   1,
				})
				if err != nil {
					t.Fatalf("ComputePairKey: %v", err)
				}
				if seenPair[pk] {
					t.Fatalf("duplicate PairKey %s", pk)
				}
				seenPair[pk] = true
				sid, err := wire.ComputeSlotID(wire.SlotKeyInput{
					PairKey: pk,
					ArmID:   "arm_alpha",
					Stage:   wire.StagePrimary,
				})
				if err != nil {
					t.Fatalf("ComputeSlotID: %v", err)
				}
				if seenSlot[sid] {
					t.Fatalf("duplicate SlotID %s", sid)
				}
				seenSlot[sid] = true
			}
		}

		// Verify isolated capability views independently.
		cv, err := fixture.OpenCandidateView(rootsA.Candidate)
		if err != nil {
			t.Fatalf("OpenCandidateView: %v", err)
		}
		defer cv.Close()
		itemKeys, err := cv.ListItemKeys()
		if err != nil {
			t.Fatalf("ListItemKeys: %v", err)
		}
		if len(itemKeys) != 3 { // pack1 base, pack1 sibling, pack2 base
			t.Fatalf("expected 3 candidate item keys, got %d (%v)", len(itemKeys), itemKeys)
		}
		gotPkt, err := cv.PacketByItemKey(pack1.Packet.ItemKey)
		if err != nil {
			t.Fatalf("PacketByItemKey: %v", err)
		}
		if gotPkt.Prompt != pack1.Packet.Prompt {
			t.Fatalf("candidate packet prompt mismatch")
		}
		gotAsset, err := cv.Asset(pack1.AssetManifest[0].SHA256)
		if err != nil {
			t.Fatalf("CandidateView.Asset: %v", err)
		}
		if !bytes.Equal(gotAsset, assetContent) {
			t.Fatalf("candidate asset bytes mismatch")
		}

		gv, err := fixture.OpenGraderView(rootsA.Grader)
		if err != nil {
			t.Fatalf("OpenGraderView: %v", err)
		}
		defer gv.Close()
		gotOrc, entry, err := gv.OracleByItemKey(pack1.Packet.ItemKey)
		if err != nil {
			t.Fatalf("OracleByItemKey: %v", err)
		}
		if gotOrc.CaseID != "f01" || len(entry.BindingIDs) != 2 {
			t.Fatalf("unexpected grader entry: case=%s bindings=%d", gotOrc.CaseID, len(entry.BindingIDs))
		}

		jv, err := fixture.OpenJoinView(rootsA.Join)
		if err != nil {
			t.Fatalf("OpenJoinView: %v", err)
		}
		defer jv.Close()
		records, err := jv.Records()
		if err != nil {
			t.Fatalf("JoinView.Records: %v", err)
		}
		if len(records) != 4 {
			t.Fatalf("expected 4 join records, got %d", len(records))
		}
		cb, err := jv.Controls("f01")
		if err != nil || len(cb.Controls) != 3 {
			t.Fatalf("JoinView.Controls(f01): %v, len=%d", err, len(cb.Controls))
		}
		splits, err := jv.FamilySplits()
		if err != nil || splits["fam_f01"] != wire.SplitCalibration {
			t.Fatalf("JoinView.FamilySplits: %v, %v", err, splits)
		}

		if err := fixture.VerifyIsolation(rootsA); err != nil {
			t.Fatalf("VerifyIsolation failed on valid roots: %v", err)
		}

		// Determinism check: identical inputs materialized into different temp dirs yield identical RootDigests.
		rootsB := makeTempRoots(t)
		isoB, err := fixture.NewIsolator(rootsB, map[string]string{"fam_f01": wire.SplitCalibration})
		if err != nil {
			t.Fatalf("NewIsolator B: %v", err)
		}
		defer isoB.Close()
		if _, err := isoB.MaterializeBatch([]wire.Pack{pack1, pack2}, opts); err != nil {
			t.Fatalf("MaterializeBatch B: %v", err)
		}
		for _, pair := range [][3]string{
			{"candidate", rootsA.Candidate, rootsB.Candidate},
			{"grader", rootsA.Grader, rootsB.Grader},
			{"join", rootsA.Join, rootsB.Join},
		} {
			dA, err := fixture.RootDigest(pair[1])
			if err != nil {
				t.Fatalf("RootDigest A %s: %v", pair[0], err)
			}
			dB, err := fixture.RootDigest(pair[2])
			if err != nil {
				t.Fatalf("RootDigest B %s: %v", pair[0], err)
			}
			if dA != dB {
				t.Fatalf("non-deterministic %s root digest: %s != %s", pair[0], dA, dB)
			}
			t.Logf("%s root digest: %s", pair[0], dA)
		}
	})

	t.Run("FamilySplitUniquenessAndCrossSplitRejection", func(t *testing.T) {
		packCal, _ := makeValidPack(t, packSpec{
			caseID:   "a01",
			familyID: "fam_a01",
			split:    wire.SplitCalibration,
			seed:     11,
		})
		packConfirmSameFamily, _ := makeValidPack(t, packSpec{
			caseID:        "a01_var",
			familyID:      "fam_a01",
			split:         wire.SplitConfirmation,
			prompt:        "Alternate prompt variant for the same root family.",
			publicExample: `{"events":[{"event":"open","revision":8,"seq":1}],"request":"read_only"}`,
			goldAnswer:    `{"action":"none","disposition":"open","evidence":["e8"],"option":"none","revision":8}`,
			seed:          12,
		})

		// 1. Same batch, reused family in another split -> ErrFamilySplitConflict.
		if _, err := fixture.ValidatePacks([]wire.Pack{packCal, packConfirmSameFamily}, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrFamilySplitConflict) {
			t.Fatalf("expected ErrFamilySplitConflict in batch, got %v", err)
		}

		// 2. Protocol SplitRegistry conflict -> ErrFamilySplitConflict.
		if _, err := fixture.ValidatePack(packCal, fixture.ValidateOptions{
			SplitRegistry: map[string]string{"fam_a01": wire.SplitDevelopment},
		}); !errors.Is(err, fixture.ErrFamilySplitConflict) {
			t.Fatalf("expected ErrFamilySplitConflict against protocol SplitRegistry, got %v", err)
		}

		// 3. Incremental materialization across re-opened Isolator -> ErrFamilySplitConflict.
		roots := makeTempRoots(t)
		iso1, err := fixture.NewIsolator(roots, nil)
		if err != nil {
			t.Fatalf("NewIsolator 1: %v", err)
		}
		if _, err := iso1.Materialize(packCal, fixture.ValidateOptions{}); err != nil {
			t.Fatalf("Materialize packCal: %v", err)
		}
		_ = iso1.Close()

		iso2, err := fixture.NewIsolator(roots, nil)
		if err != nil {
			t.Fatalf("NewIsolator 2: %v", err)
		}
		defer iso2.Close()
		if _, err := iso2.Materialize(packConfirmSameFamily, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrFamilySplitConflict) {
			t.Fatalf("expected ErrFamilySplitConflict on incremental materialize, got %v", err)
		}

		// 4. Cross-family public_example contamination -> ErrCrossSplitLeak.
		packOtherFamSameExample, _ := makeValidPack(t, packSpec{
			caseID:        "a02",
			familyID:      "fam_a02",
			split:         wire.SplitDevelopment,
			publicExample: string(packCal.Packet.PublicExamples[0]),
			goldAnswer:    `{"action":"none","disposition":"settled","evidence":["e5"],"option":"red","revision":9}`,
			seed:          15,
		})
		if _, err := fixture.ValidatePacks([]wire.Pack{packCal, packOtherFamSameExample}, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrCrossSplitLeak) {
			t.Fatalf("expected ErrCrossSplitLeak for cross-family public example reuse, got %v", err)
		}
	})

	t.Run("RejectSymlinkExternalTraversalAndPermissions", func(t *testing.T) {
		pack, _ := makeValidPack(t, packSpec{
			caseID:     "s01",
			familyID:   "fam_s01",
			assetID:    "asset_log",
			assetBytes: []byte("synthetic log payload"),
			seed:       21,
		})

		// 1. Traversal path in AssetPaths -> ErrPathTraversal.
		assetDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(assetDir, "real.txt"), []byte("synthetic log payload"), 0o600); err != nil {
			t.Fatalf("write real.txt: %v", err)
		}
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{
			AssetDir:   assetDir,
			AssetPaths: map[string]string{"asset_log": "../outside.txt"},
		}); !errors.Is(err, fixture.ErrPathTraversal) {
			t.Fatalf("expected ErrPathTraversal for ../ path, got %v", err)
		}

		// 2. External / absolute path and URI in AssetPaths -> ErrExternalPath.
		for _, badPath := range []string{"/etc/hosts", "file:///tmp/secret"} {
			if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{
				AssetDir:   assetDir,
				AssetPaths: map[string]string{"asset_log": badPath},
			}); !errors.Is(err, fixture.ErrExternalPath) {
				t.Fatalf("expected ErrExternalPath for %q, got %v", badPath, err)
			}
		}

		// 3. Symlink asset file (both external and internal relative) -> ErrSymlinkPath.
		outsideFile := filepath.Join(t.TempDir(), "external.txt")
		if err := os.WriteFile(outsideFile, []byte("synthetic log payload"), 0o600); err != nil {
			t.Fatalf("write outside: %v", err)
		}
		if err := os.Symlink(outsideFile, filepath.Join(assetDir, "ext_link.txt")); err != nil {
			t.Fatalf("symlink ext: %v", err)
		}
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{
			AssetDir:   assetDir,
			AssetPaths: map[string]string{"asset_log": "ext_link.txt"},
		}); !errors.Is(err, fixture.ErrSymlinkPath) {
			t.Fatalf("expected ErrSymlinkPath for external symlink asset, got %v", err)
		}
		if err := os.Symlink("real.txt", filepath.Join(assetDir, "int_link.txt")); err != nil {
			t.Fatalf("symlink int: %v", err)
		}
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{
			AssetDir:   assetDir,
			AssetPaths: map[string]string{"asset_log": "int_link.txt"},
		}); !errors.Is(err, fixture.ErrSymlinkPath) {
			t.Fatalf("expected ErrSymlinkPath for internal symlink asset, got %v", err)
		}

		// 4. Symlink as root and symlink as ancestor of root -> ErrSymlinkPath.
		base := t.TempDir()
		realCand := filepath.Join(base, "real_cand")
		if err := os.Mkdir(realCand, 0o700); err != nil {
			t.Fatalf("mkdir realCand: %v", err)
		}
		linkCand := filepath.Join(base, "link_cand")
		if err := os.Symlink(realCand, linkCand); err != nil {
			t.Fatalf("symlink cand: %v", err)
		}
		if _, err := fixture.NewIsolator(fixture.Roots{
			Candidate: linkCand,
			Grader:    filepath.Join(base, "grader"),
			Join:      filepath.Join(base, "join"),
		}, nil); !errors.Is(err, fixture.ErrSymlinkPath) {
			t.Fatalf("expected ErrSymlinkPath for symlink candidate root, got %v", err)
		}
		if _, err := fixture.NewIsolator(fixture.Roots{
			Candidate: filepath.Join(linkCand, "nested_cand"),
			Grader:    filepath.Join(base, "grader2"),
			Join:      filepath.Join(base, "join2"),
		}, nil); !errors.Is(err, fixture.ErrSymlinkPath) {
			t.Fatalf("expected ErrSymlinkPath for symlink ancestor root, got %v", err)
		}

		// 5. Traversal in root path -> ErrPathTraversal.
		if _, err := fixture.NewIsolator(fixture.Roots{
			Candidate: base + "/a/../cand",
			Grader:    filepath.Join(base, "grader3"),
			Join:      filepath.Join(base, "join3"),
		}, nil); !errors.Is(err, fixture.ErrPathTraversal) {
			t.Fatalf("expected ErrPathTraversal for root path with .., got %v", err)
		}

		// 6. Overlapping / nested roots -> ErrRootOverlap.
		if _, err := fixture.NewIsolator(fixture.Roots{
			Candidate: filepath.Join(base, "shared"),
			Grader:    filepath.Join(base, "shared", "grader"),
			Join:      filepath.Join(base, "join4"),
		}, nil); !errors.Is(err, fixture.ErrRootOverlap) {
			t.Fatalf("expected ErrRootOverlap for nested roots, got %v", err)
		}

		// 7. Overly permissive pre-existing root (0755) -> ErrInvalidPermissions.
		looseDir := filepath.Join(base, "loose_cand")
		if err := os.Mkdir(looseDir, 0o755); err != nil {
			t.Fatalf("mkdir loose: %v", err)
		}
		if err := os.Chmod(looseDir, 0o755); err != nil {
			t.Fatalf("chmod loose: %v", err)
		}
		if _, err := fixture.NewIsolator(fixture.Roots{
			Candidate: looseDir,
			Grader:    filepath.Join(base, "grader5"),
			Join:      filepath.Join(base, "join5"),
		}, nil); !errors.Is(err, fixture.ErrInvalidPermissions) {
			t.Fatalf("expected ErrInvalidPermissions for 0755 root, got %v", err)
		}

		// 8. Post-materialization symlink planted inside Candidate root and 0644 file perm tampering.
		roots := makeTempRoots(t)
		iso, err := fixture.NewIsolator(roots, nil)
		if err != nil {
			t.Fatalf("NewIsolator: %v", err)
		}
		if _, err := iso.Materialize(pack, fixture.ValidateOptions{
			AssetDir:   assetDir,
			AssetPaths: map[string]string{"asset_log": "real.txt"},
		}); err != nil {
			t.Fatalf("Materialize: %v", err)
		}
		_ = iso.Close()

		// Loosen permission on candidate packet file -> VerifyIsolation & CandidateView fail with ErrInvalidPermissions.
		pktFile := filepath.Join(roots.Candidate, "packets", pack.Case.PacketSHA+".json")
		if err := os.Chmod(pktFile, 0o644); err != nil {
			t.Fatalf("chmod pktFile: %v", err)
		}
		if err := fixture.VerifyIsolation(roots); !errors.Is(err, fixture.ErrInvalidPermissions) {
			t.Fatalf("expected ErrInvalidPermissions on 0644 packet file, got %v", err)
		}
		if err := os.Chmod(pktFile, 0o600); err != nil {
			t.Fatalf("restore chmod: %v", err)
		}

		// Plant symlink inside candidate root -> VerifyIsolation fails with ErrSymlinkPath.
		symInside := filepath.Join(roots.Candidate, "packets", "evil_link.json")
		if err := os.Symlink(pktFile, symInside); err != nil {
			t.Fatalf("plant symlink: %v", err)
		}
		if err := fixture.VerifyIsolation(roots); !errors.Is(err, fixture.ErrSymlinkPath) {
			t.Fatalf("expected ErrSymlinkPath for symlink inside candidate root, got %v", err)
		}
		_ = os.Remove(symInside)

		// Plant stray unexpected file inside candidate root -> VerifyIsolation fails with ErrPacketLeak.
		stray := filepath.Join(roots.Candidate, "stray.txt")
		if err := os.WriteFile(stray, []byte("unexpected"), 0o600); err != nil {
			t.Fatalf("write stray: %v", err)
		}
		if err := fixture.VerifyIsolation(roots); !errors.Is(err, fixture.ErrPacketLeak) {
			t.Fatalf("expected ErrPacketLeak for stray file in candidate root, got %v", err)
		}
		_ = os.Remove(stray)

		// Verify LoadPackFile rejects traversal and external paths.
		if _, err := fixture.LoadPackFile(assetDir, "../escape.json"); !errors.Is(err, fixture.ErrPathTraversal) {
			t.Fatalf("LoadPackFile traversal expected ErrPathTraversal, got %v", err)
		}
		if _, err := fixture.LoadPackFile(assetDir, "/etc/passwd"); !errors.Is(err, fixture.ErrExternalPath) {
			t.Fatalf("LoadPackFile absolute expected ErrExternalPath, got %v", err)
		}
	})

	t.Run("RejectDigestMismatchesAndTampering", func(t *testing.T) {
		pack, assets := makeValidPack(t, packSpec{
			caseID:         "g01",
			familyID:       "fam_g01",
			domain:         wire.DomainGraph,
			assetID:        "asset_graph",
			assetBytes:     []byte("node_a -> node_b\n"),
			includeSibling: true,
			seed:           31,
		})

		// 1. PacketSHA mismatch.
		badPktSHA := pack
		badPktSHA.Case.PacketSHA = strings.Repeat("a", 64)
		if _, err := fixture.ValidatePack(badPktSHA, fixture.ValidateOptions{Assets: assets}); !errors.Is(err, fixture.ErrDigestMismatch) {
			t.Fatalf("expected ErrDigestMismatch for packet_sha, got %v", err)
		}

		// 2. OracleSHA mismatch.
		badOrcSHA := pack
		badOrcSHA.Case.OracleSHA = strings.Repeat("b", 64)
		if _, err := fixture.ValidatePack(badOrcSHA, fixture.ValidateOptions{Assets: assets}); !errors.Is(err, fixture.ErrDigestMismatch) {
			t.Fatalf("expected ErrDigestMismatch for oracle_sha, got %v", err)
		}

		// 3. Control PacketSHA mismatch.
		badCtrlSHA := pack
		badCtrlSHA.Controls = append([]wire.ControlFixture(nil), pack.Controls...)
		badCtrlSHA.Controls[0].PacketSHA = strings.Repeat("c", 64)
		if _, err := fixture.ValidatePack(badCtrlSHA, fixture.ValidateOptions{Assets: assets}); !errors.Is(err, fixture.ErrDigestMismatch) {
			t.Fatalf("expected ErrDigestMismatch for control packet_sha, got %v", err)
		}

		// 4. Asset blob content digest mismatch.
		if _, err := fixture.ValidatePack(pack, fixture.ValidateOptions{
			Assets: map[string][]byte{"asset_graph": []byte("node_a -> node_c\n")},
		}); !errors.Is(err, fixture.ErrDigestMismatch) {
			t.Fatalf("expected ErrDigestMismatch for tampered asset blob, got %v", err)
		}

		// 5. Missing external asset blob on Materialize -> ErrAssetMissing.
		roots := makeTempRoots(t)
		iso, err := fixture.NewIsolator(roots, nil)
		if err != nil {
			t.Fatalf("NewIsolator: %v", err)
		}
		defer iso.Close()
		if _, err := iso.Materialize(pack, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrAssetMissing) {
			t.Fatalf("expected ErrAssetMissing when asset bytes omitted on materialize, got %v", err)
		}

		// Materialize cleanly, then tamper on-disk candidate packet & asset bytes.
		if _, err := iso.Materialize(pack, fixture.ValidateOptions{Assets: assets}); err != nil {
			t.Fatalf("Materialize valid: %v", err)
		}
		assetFile := filepath.Join(roots.Candidate, "assets", pack.AssetManifest[0].SHA256)
		if err := os.WriteFile(assetFile, []byte("node_a -> node_z\n"), 0o600); err != nil {
			t.Fatalf("tamper asset: %v", err)
		}
		cv, err := fixture.OpenCandidateView(roots.Candidate)
		if err != nil {
			t.Fatalf("OpenCandidateView: %v", err)
		}
		defer cv.Close()
		if _, err := cv.Asset(pack.AssetManifest[0].SHA256); !errors.Is(err, fixture.ErrDigestMismatch) {
			t.Fatalf("expected ErrDigestMismatch on tampered candidate asset, got %v", err)
		}
		if err := fixture.VerifyIsolation(roots); !errors.Is(err, fixture.ErrDigestMismatch) {
			t.Fatalf("expected VerifyIsolation ErrDigestMismatch on tampered asset, got %v", err)
		}
	})

	t.Run("RejectDuplicateBindingsAndInvalidSiblings", func(t *testing.T) {
		packA, _ := makeValidPack(t, packSpec{
			caseID:         "u01",
			familyID:       "fam_u01",
			domain:         wire.DomainUX,
			includeSibling: true,
			seed:           51,
		})
		packB, _ := makeValidPack(t, packSpec{
			caseID:        "u02",
			familyID:      "fam_u02",
			domain:        wire.DomainUX,
			prompt:        "Review contrast and target spacing for the dialog.",
			publicExample: `{"surface":"dialog","contrast_ratio_x100":450}`,
			goldAnswer:    `{"action":"none","disposition":"pass","evidence":["c1"],"option":"keep","revision":1}`,
			seed:          52,
		})

		// 1. Duplicate Case.ID in batch -> ErrDuplicateBinding.
		if _, err := fixture.ValidatePacks([]wire.Pack{packA, packA}, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for duplicate pack in batch, got %v", err)
		}

		// 2. Duplicate ItemKey across distinct packs -> ErrDuplicateBinding.
		dupKeyPack := packB
		dupKeyPack.Packet.ItemKey = packA.Packet.ItemKey
		resignPack(t, &dupKeyPack)
		if _, err := fixture.ValidatePacks([]wire.Pack{packA, dupKeyPack}, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for shared item_key across packs, got %v", err)
		}

		// 3. Duplicate handle inside pack (PacketHandle == OracleHandle) and across packs -> ErrDuplicateBinding.
		sameHandle := packB
		sameHandle.OracleHandle = sameHandle.PacketHandle
		if _, err := fixture.ValidatePack(sameHandle, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for packet_handle == oracle_handle, got %v", err)
		}
		reusedHandle := packB
		reusedHandle.PacketHandle = packA.PacketHandle
		if _, err := fixture.ValidatePacks([]wire.Pack{packA, reusedHandle}, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for reused packet_handle across packs, got %v", err)
		}

		// 4. Sibling control reusing base ItemKey -> ErrDuplicateBinding.
		sibSameKey := packA
		sibSameKey.Controls = append([]wire.ControlFixture(nil), packA.Controls...)
		sibCopy := *sibSameKey.Controls[2].SiblingPacket
		sibCopy.ItemKey = sibSameKey.Packet.ItemKey
		sibSameKey.Controls[2].SiblingPacket = &sibCopy
		resignPack(t, &sibSameKey)
		if _, err := fixture.ValidatePack(sibSameKey, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for sibling reusing base item_key, got %v", err)
		}

		// 5. Sibling control missing SiblingPacket (reusing base PacketSHA) -> ErrDuplicateBinding.
		sibNoPkt := packA
		sibNoPkt.Controls = append([]wire.ControlFixture(nil), packA.Controls...)
		sibNoPkt.Controls[2].SiblingPacket = nil
		sibNoPkt.Controls[2].PacketSHA = sibNoPkt.Case.PacketSHA
		if _, err := fixture.ValidatePack(sibNoPkt, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for sibling reusing base packet_sha, got %v", err)
		}

		// 6. Re-materializing already materialized case into existing roots -> ErrDuplicateBinding.
		roots := makeTempRoots(t)
		iso, err := fixture.NewIsolator(roots, nil)
		if err != nil {
			t.Fatalf("NewIsolator: %v", err)
		}
		defer iso.Close()
		if _, err := iso.Materialize(packA, fixture.ValidateOptions{}); err != nil {
			t.Fatalf("first Materialize: %v", err)
		}
		if _, err := iso.Materialize(packA, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding on duplicate materialize, got %v", err)
		}
	})

	t.Run("RejectExposedAnswerCanaryAndPacketLeaks", func(t *testing.T) {
		// 0. Positive control: legitimate A01 event log + legitimate Systems "canary deployment" prose.
		sysPack, _ := makeValidPack(t, packSpec{
			caseID:        "s02",
			familyID:      "fam_s02",
			domain:        wire.DomainSystems,
			prompt:        "Evaluate whether the canary deployment should pause given error rate spikes.",
			publicExample: `{"rollout":"canary_phase_1","error_bp":450,"threshold_bp":200}`,
			goldAnswer:    `{"action":"pause","disposition":"degraded","evidence":["m1"],"option":"rollback","revision":2}`,
			seed:          61,
		})
		if _, err := fixture.ValidatePack(sysPack, fixture.ValidateOptions{}); err != nil {
			t.Fatalf("legitimate systems prompt mentioning canary deployment should pass, got %v", err)
		}

		// 1. Explicit caller canary leaked in Prompt, Constraints, PublicExamples, and Asset blob.
		basePack, baseAssets := makeValidPack(t, packSpec{
			caseID:         "a05",
			familyID:       "fam_a05",
			assetID:        "asset_notes",
			assetBytes:     []byte("clean reference notes"),
			includeSibling: true,
			seed:           62,
		})
		const explicitCanary = "ZXQ_SECRET_CANARY_9941"

		leakPrompt := basePack
		leakPrompt.Packet.Prompt += " (" + explicitCanary + ")"
		resignPack(t, &leakPrompt)
		if _, err := fixture.ValidatePack(leakPrompt, fixture.ValidateOptions{
			Assets:   baseAssets,
			Canaries: []string{explicitCanary},
		}); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected ErrCanaryLeak for explicit canary in prompt, got %v", err)
		}

		leakAssetPack, leakAssets := makeValidPack(t, packSpec{
			caseID:     "a06",
			familyID:   "fam_a06",
			assetID:    "asset_leak",
			assetBytes: []byte("benign header\n" + explicitCanary + "\n"),
			seed:       63,
		})
		if _, err := fixture.ValidatePack(leakAssetPack, fixture.ValidateOptions{
			Assets:   leakAssets,
			Canaries: []string{explicitCanary},
		}); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected ErrCanaryLeak for explicit canary in asset blob, got %v", err)
		}

		// 2. Auto-harvested oracle canary (NO caller Canaries option needed!).
		autoCanaryPack, _ := makeValidPack(t, packSpec{
			caseID:      "a07",
			familyID:    "fam_a07",
			prompt:      "Answer carefully. token=tok_hidden_7742",
			oracleFacts: []json.RawMessage{json.RawMessage(`{"canary":"tok_hidden_7742","disposition":"settled"}`)},
			seed:        64,
		})
		if _, err := fixture.ValidatePack(autoCanaryPack, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected ErrCanaryLeak for auto-harvested oracle canary in prompt, got %v", err)
		}

		// 3. Reordered / reformatted gold answer JSON leaked inside Prompt (even after unclosed brace) -> ErrCanaryLeak!
		reorderedGoldPack := basePack
		reorderedGoldPack.Packet.Prompt += ` Note {unclosed brace then { "evidence": ["e2"], "revision": 4, "option": "blue", "disposition": "settled", "action": "none" }`
		resignPack(t, &reorderedGoldPack)
		if _, err := fixture.ValidatePack(reorderedGoldPack, fixture.ValidateOptions{Assets: baseAssets}); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected ErrCanaryLeak for reordered gold answer JSON in prompt, got %v", err)
		}

		// 4. Passing sibling answer leaked into SiblingPacket -> ErrCanaryLeak!
		sibLeakPack := basePack
		sibLeakPack.Controls = append([]wire.ControlFixture(nil), basePack.Controls...)
		sibPktCopy := *sibLeakPack.Controls[2].SiblingPacket
		sibPktCopy.Prompt += ` ` + string(sibLeakPack.Controls[2].Submission.Answer)
		sibLeakPack.Controls[2].SiblingPacket = &sibPktCopy
		resignPack(t, &sibLeakPack)
		if _, err := fixture.ValidatePack(sibLeakPack, fixture.ValidateOptions{Assets: baseAssets}); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected ErrCanaryLeak for sibling answer leaked into sibling packet, got %v", err)
		}

		// 5. Authoring ID leaked in ItemKey or Prompt -> ErrPacketLeak.
		authIDItemKey := basePack
		authIDItemKey.Packet.ItemKey = "item_a05_base"
		resignPack(t, &authIDItemKey)
		if _, err := fixture.ValidatePack(authIDItemKey, fixture.ValidateOptions{Assets: baseAssets}); !errors.Is(err, fixture.ErrPacketLeak) {
			t.Fatalf("expected ErrPacketLeak for authoring ID in item_key, got %v", err)
		}

		famIDPrompt := basePack
		famIDPrompt.Packet.Prompt += " belongs to fam_a05"
		resignPack(t, &famIDPrompt)
		if _, err := fixture.ValidatePack(famIDPrompt, fixture.ValidateOptions{Assets: baseAssets}); !errors.Is(err, fixture.ErrPacketLeak) {
			t.Fatalf("expected ErrPacketLeak for family_id in prompt, got %v", err)
		}

		// 6. Private oracle digest & forbidden metadata key leaked in Packet -> ErrPacketLeak.
		digestLeak := basePack
		digestLeak.Packet.Constraints = append(append([]string(nil), basePack.Packet.Constraints...), "ref="+basePack.Case.OracleSHA)
		resignPack(t, &digestLeak)
		if _, err := fixture.ValidatePack(digestLeak, fixture.ValidateOptions{Assets: baseAssets}); !errors.Is(err, fixture.ErrPacketLeak) {
			t.Fatalf("expected ErrPacketLeak for oracle_sha in constraints, got %v", err)
		}

		metaKeyLeak := basePack
		metaKeyLeak.Packet.PublicExamples = []json.RawMessage{json.RawMessage(`{"events":[],"solution_path":"private/gold.json"}`)}
		resignPack(t, &metaKeyLeak)
		if _, err := fixture.ValidatePack(metaKeyLeak, fixture.ValidateOptions{Assets: baseAssets}); !errors.Is(err, fixture.ErrPacketLeak) {
			t.Fatalf("expected ErrPacketLeak for forbidden solution_path key in public_examples, got %v", err)
		}

		// 7. VerifyIsolation catches an explicit canary if it exists in materialized candidate files.
		isoRoots := makeTempRoots(t)
		isoCanary, err := fixture.NewIsolator(isoRoots, nil)
		if err != nil {
			t.Fatalf("NewIsolator canary: %v", err)
		}
		if _, err := isoCanary.Materialize(basePack, fixture.ValidateOptions{Assets: baseAssets}); err != nil {
			t.Fatalf("Materialize basePack: %v", err)
		}
		_ = isoCanary.Close()
		if err := fixture.VerifyIsolation(isoRoots, "clean reference notes"); !errors.Is(err, fixture.ErrCanaryLeak) {
			t.Fatalf("expected VerifyIsolation ErrCanaryLeak for canary present in candidate asset, got %v", err)
		}
	})

	t.Run("EnforceSizeAndCountBounds", func(t *testing.T) {
		pack, _ := makeValidPack(t, packSpec{
			caseID:   "m01",
			familyID: "fam_m01",
			domain:   wire.DomainML,
			seed:     71,
		})

		// 1. Oversized record file (> MaxRecordBytes) rejected BEFORE allocation by LoadPackFile.
		authorDir := t.TempDir()
		bigPackPath := filepath.Join(authorDir, "oversize_pack.json")
		f, err := os.OpenFile(bigPackPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			t.Fatalf("create big pack: %v", err)
		}
		if err := f.Truncate(wire.MaxRecordBytes + 1); err != nil {
			_ = f.Close()
			t.Fatalf("truncate big pack: %v", err)
		}
		_ = f.Close()
		if _, err := fixture.LoadPackFile(authorDir, "oversize_pack.json"); !errors.Is(err, wire.ErrRecordTooLarge) {
			t.Fatalf("expected ErrRecordTooLarge for >1MiB pack file, got %v", err)
		}

		// Also verify LoadPackFile accepts a valid canonical pack file.
		validBytes, err := wire.CanonicalMarshal(pack)
		if err != nil {
			t.Fatalf("marshal valid pack: %v", err)
		}
		if err := os.WriteFile(filepath.Join(authorDir, "valid_pack.json"), validBytes, 0o600); err != nil {
			t.Fatalf("write valid pack: %v", err)
		}
		loaded, err := fixture.LoadPackFile(authorDir, "valid_pack.json")
		if err != nil || loaded.Case.ID != "m01" {
			t.Fatalf("LoadPackFile valid failed: %v, id=%q", err, loaded.Case.ID)
		}

		// 2. Oversized external asset (> 16 MiB) on disk rejected BEFORE allocation.
		bigAssetPath := filepath.Join(authorDir, "big_asset.bin")
		af, err := os.OpenFile(bigAssetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			t.Fatalf("create big asset: %v", err)
		}
		if err := af.Truncate(wire.MaxExternalAssetBytes + 1); err != nil {
			_ = af.Close()
			t.Fatalf("truncate big asset: %v", err)
		}
		_ = af.Close()
		if _, err := fixture.LoadAssetsFromDir(authorDir, map[string]string{"asset_big": "big_asset.bin"}); !errors.Is(err, fixture.ErrAssetTooLarge) {
			t.Fatalf("expected ErrAssetTooLarge for >16MiB asset file, got %v", err)
		}

		// 3. Asset count > MaxAssets (65) -> ErrBoundsExceeded.
		tooManyAssets := pack
		tooManyAssets.AssetManifest = make([]wire.AssetRef, wire.MaxAssets+1)
		for i := range tooManyAssets.AssetManifest {
			tooManyAssets.AssetManifest[i] = wire.AssetRef{
				ID:        fmt.Sprintf("asset_%02d", i),
				ByteLen:   1,
				SHA256:    wire.ZeroSHA256,
				MediaType: "text/plain",
			}
		}
		if _, err := fixture.ValidatePack(tooManyAssets, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrBoundsExceeded) {
			t.Fatalf("expected ErrBoundsExceeded for >64 assets, got %v", err)
		}

		// 4. Total pack size > MaxPackBytes (4 x 16 MiB assets + inline JSON > 64 MiB) -> ErrPackTooLarge.
		overPack := pack
		overPack.AssetManifest = make([]wire.AssetRef, 4)
		for i := range overPack.AssetManifest {
			overPack.AssetManifest[i] = wire.AssetRef{
				ID:        fmt.Sprintf("asset_chunk_%d", i),
				ByteLen:   wire.MaxExternalAssetBytes,
				SHA256:    wire.ZeroSHA256,
				MediaType: "application/octet-stream",
			}
		}
		if _, err := fixture.ValidatePack(overPack, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrPackTooLarge) {
			t.Fatalf("expected ErrPackTooLarge for 4x16MiB + inline JSON > 64MiB, got %v", err)
		}

		// 5. Oracle checks > MaxChecks (257) -> ErrBoundsExceeded.
		tooManyChecks := pack
		tooManyChecks.Oracle.Checks = make([]wire.CheckSpec, wire.MaxChecks+1)
		for i := range tooManyChecks.Oracle.Checks {
			chk := pack.Oracle.Checks[0]
			chk.ID = fmt.Sprintf("chk_%03d", i)
			tooManyChecks.Oracle.Checks[i] = chk
		}
		if _, err := fixture.ValidatePack(tooManyChecks, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrBoundsExceeded) {
			t.Fatalf("expected ErrBoundsExceeded for >256 checks, got %v", err)
		}

		// 6. Control inline answer > MaxInlineAnswerBytes (256 KiB) -> ErrBoundsExceeded.
		bigAns := pack
		bigAns.Controls = append([]wire.ControlFixture(nil), pack.Controls...)
		bigAns.Controls[0].Submission.Answer = json.RawMessage(`{"pad":"` + strings.Repeat("x", wire.MaxInlineAnswerBytes) + `"}`)
		if _, err := fixture.ValidatePack(bigAns, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrBoundsExceeded) {
			t.Fatalf("expected ErrBoundsExceeded for >256KiB inline answer, got %v", err)
		}

		// 7. Control claims > MaxClaims (65) -> ErrBoundsExceeded.
		tooManyClaims := pack
		tooManyClaims.Controls = append([]wire.ControlFixture(nil), pack.Controls...)
		tooManyClaims.Controls[0].Submission.Claims = make([]wire.Claim, wire.MaxClaims+1)
		for i := range tooManyClaims.Controls[0].Submission.Claims {
			tooManyClaims.Controls[0].Submission.Claims[i] = wire.Claim{
				CheckID:    "chk_receipt",
				Status:     wire.ClaimObserved,
				ReceiptIDs: []string{"e2"},
			}
		}
		if _, err := fixture.ValidatePack(tooManyClaims, fixture.ValidateOptions{}); !errors.Is(err, fixture.ErrBoundsExceeded) {
			t.Fatalf("expected ErrBoundsExceeded for >64 claims, got %v", err)
		}
	})
}

func assertStrictModes(t *testing.T, rootDir string) {
	t.Helper()
	var walk func(cur string)
	walk = func(cur string) {
		info, err := os.Lstat(cur)
		if err != nil {
			t.Fatalf("lstat %q: %v", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("found forbidden symlink %q", cur)
		}
		if info.IsDir() {
			if info.Mode().Perm() != fixture.DirMode {
				t.Fatalf("dir %q perm %04o != %04o", cur, info.Mode().Perm(), fixture.DirMode)
			}
			entries, err := os.ReadDir(cur)
			if err != nil {
				t.Fatalf("readdir %q: %v", cur, err)
			}
			for _, e := range entries {
				walk(filepath.Join(cur, e.Name()))
			}
			return
		}
		if !info.Mode().IsRegular() {
			t.Fatalf("non-regular file %q", cur)
		}
		if info.Mode().Perm() != fixture.FileMode {
			t.Fatalf("file %q perm %04o != %04o", cur, info.Mode().Perm(), fixture.FileMode)
		}
	}
	walk(rootDir)
}
