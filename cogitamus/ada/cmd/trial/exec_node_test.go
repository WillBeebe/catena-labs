package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	adacap "github.com/WillBeebe/ada-conversation/capture"
	adarelay "github.com/WillBeebe/ada-conversation/relay"
	adaturn "github.com/WillBeebe/ada-conversation/turn"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func TestCLIExecNode_OfflineTypedRequestAndReceiptPins(t *testing.T) {
	manifest := manifestPathForTest(t)
	graph := filepath.Join("..", "..", "testdata", "graph.json")
	tmp := t.TempDir()

	// 1. Execute F1 via flags with --json and --receipt-out.
	var out, errBuf bytes.Buffer
	receiptPath := filepath.Join(tmp, "f1_receipt.json")
	code := runCLI([]string{
		"exec-node",
		"--node", "F1",
		"--operation", "op-f1-001",
		"--graph", graph,
		"--manifest", manifest,
		"--seed", "7107",
		"--out", tmp,
		"--run-id", "run-test",
		"--receipt-out", receiptPath,
		"--json",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("exec-node F1 exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}

	var f1Receipt replay.NodeExecReceipt
	if err := json.Unmarshal(out.Bytes(), &f1Receipt); err != nil {
		t.Fatalf("unmarshal F1 receipt: %v\n%s", err, out.String())
	}
	if f1Receipt.SchemaVersion != replay.NodeExecSchemaVersion || !f1Receipt.RunFinished {
		t.Fatalf("unexpected F1 receipt header: %+v", f1Receipt)
	}
	if f1Receipt.Decision != replay.DecisionInconclusive || !f1Receipt.InterfaceOK || f1Receipt.VerifiedFallback != "offline-contract" {
		t.Fatalf("F1 offline receipt should preserve separate decision/interface_ok/fallback: decision=%s interface_ok=%t fallback=%s",
			f1Receipt.Decision, f1Receipt.InterfaceOK, f1Receipt.VerifiedFallback)
	}
	if !strings.HasPrefix(f1Receipt.GraphPin, "sha256:") || !strings.HasPrefix(f1Receipt.ManifestPin, "sha256:") ||
		!strings.HasPrefix(f1Receipt.PolicyPin, "sha256:") || !strings.HasPrefix(f1Receipt.ArtifactDigest, "sha256:") {
		t.Fatalf("F1 receipt missing SHA-256 pins: graph=%s manifest=%s policy=%s artifact=%s",
			f1Receipt.GraphPin, f1Receipt.ManifestPin, f1Receipt.PolicyPin, f1Receipt.ArtifactDigest)
	}
	if len(f1Receipt.TrackHooks) != 1 || f1Receipt.TrackHooks[0].HookID != "f1-live-spot-check" || f1Receipt.TrackHooks[0].Status != replay.HookStatusPending {
		t.Fatalf("unexpected F1 track hooks: %+v", f1Receipt.TrackHooks)
	}
	if f1Receipt.TatrixResult.VerifiedFallback != "offline-contract" || !f1Receipt.TatrixResult.InterfaceOK {
		t.Fatalf("unexpected F1 TatrixResult projection: %+v", f1Receipt.TatrixResult)
	}
	if _, err := os.Stat(receiptPath); err != nil {
		t.Fatalf("expected --receipt-out file: %v", err)
	}

	// 2. Execute 07-offline via typed --request JSON with parent contracts from F1 & F2.
	reqFile := filepath.Join(tmp, "req_07_offline.json")
	reqPayload := replay.NodeExecRequest{
		SchemaVersion: replay.NodeExecSchemaVersion,
		OperationID:   "op-07-offline-001",
		Campaign:      "ada07",
		NodeID:        "07-offline",
		Attempt:       1,
		ExecutionMode: replay.ExecutionModeOffline,
		GraphPath:     graph,
		ManifestPath:  manifest,
		OutDir:        tmp,
		RunID:         "run-test",
		Seed:          7107,
		CandidatePin:  "sha256:candidate-pin-test",
		ParentContracts: []replay.ParentContractInput{
			{ParentID: "F1", Decision: replay.DecisionInconclusive, VerifiedFallback: "offline-contract", ArtifactDigest: f1Receipt.ArtifactDigest},
			{ParentID: "F2", Decision: replay.DecisionInconclusive, VerifiedFallback: "offline-contract", Pin: "f2-pin"},
		},
	}
	reqBytes, _ := json.MarshalIndent(reqPayload, "", "  ")
	if err := os.WriteFile(reqFile, reqBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"exec-node", "--request", reqFile, "--json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("exec-node 07-offline exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	var offReceipt replay.NodeExecReceipt
	if err := json.Unmarshal(out.Bytes(), &offReceipt); err != nil {
		t.Fatalf("unmarshal 07-offline receipt: %v", err)
	}
	if offReceipt.Decision != replay.DecisionAdvance || !offReceipt.InterfaceOK || offReceipt.ParentPins["F1"] != f1Receipt.ArtifactDigest {
		t.Fatalf("unexpected 07-offline receipt: %+v", offReceipt)
	}

	// 3. Verify blind-listener track hook on D1 with ties failing vs clean win passing.
	tieHookFile := filepath.Join(tmp, "d1_ties_hook.json")
	tieBundle := replay.TrackHookEvidenceBundle{
		SchemaVersion: replay.TrackHookBundleSchemaVersion,
		Hooks: []replay.TrackHookEvidence{
			{
				HookID:      "d1-blind-listener-prosody",
				Status:      replay.HookStatusPassed,
				Consented:   true,
				Provenance:  "blind-panel-consented",
				EvidenceRef: "panel-run-01",
				BlindListener: &replay.BlindListenerSummary{
					Randomized:    true,
					Blinded:       true,
					TotalPairs:    20,
					TreatmentWins: 9,
					ControlWins:   5,
					Ties:          6, // 9/20 = 0.45 < 0.55 -> ties MUST NOT count as wins!
				},
			},
		},
	}
	tbBytes, _ := json.Marshal(tieBundle)
	_ = os.WriteFile(tieHookFile, tbBytes, 0o644)

	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"exec-node", "--node", "D1", "--graph", graph, "--manifest", manifest, "--hook-evidence", tieHookFile, "--json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("exec-node D1 exited %d: stderr=%s", code, errBuf.String())
	}
	var d1Receipt replay.NodeExecReceipt
	if err := json.Unmarshal(out.Bytes(), &d1Receipt); err != nil {
		t.Fatalf("unmarshal D1 receipt: %v", err)
	}
	if d1Receipt.Decision != replay.DecisionRetire || len(d1Receipt.TrackHooks) != 1 || d1Receipt.TrackHooks[0].Status != replay.HookStatusFailed {
		t.Fatalf("expected tie-heavy blind panel to fail D1 hook and retire, got decision=%s hooks=%+v", d1Receipt.Decision, d1Receipt.TrackHooks)
	}

	// 4. Fail-closed validations: unknown node, exceeded attempts, failed requires_win parent, live without locked_arm.
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"unknown_node", []string{"exec-node", "--node", "Z99", "--graph", graph, "--manifest", manifest}},
		{"exceed_max_attempts", []string{"exec-node", "--node", "F1", "--attempt", "99", "--graph", graph, "--manifest", manifest}},
		{"live_paced_false", []string{"exec-node", "--node", "07-pilot", "--live", "--paced=false", "--backend-url", "http://127.0.0.1:9", "--graph", graph, "--manifest", manifest}},
		{"live_07_missing_locked_arm", []string{"exec-node", "--node", "07", "--live", "--paced=true", "--backend-url", "http://127.0.0.1:9", "--graph", graph, "--manifest", manifest}},
		{"live_unsupported_offline_node", []string{"exec-node", "--node", "A1", "--live", "--paced=true", "--backend-url", "http://127.0.0.1:9", "--graph", graph, "--manifest", manifest}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var o, e bytes.Buffer
			if c := runCLI(tc.args, &o, &e); c == 0 {
				t.Fatalf("%s: expected non-zero exit code, got 0 (stdout=%s)", tc.name, o.String())
			}
		})
	}

	// Unknown JSON field in --request must fail closed (DisallowUnknownFields).
	badReqFile := filepath.Join(tmp, "bad_req.json")
	_ = os.WriteFile(badReqFile, []byte(`{"schema_version":"ada-tatrix-node-exec/v1","node_id":"F1","unknown_field":true}`), 0o644)
	out.Reset()
	errBuf.Reset()
	if c := runCLI([]string{"exec-node", "--request", badReqFile}, &out, &errBuf); c != 2 {
		t.Fatalf("expected unknown field in --request to exit 2, got %d (stderr=%s)", c, errBuf.String())
	}

	// Live node 07 with --locked-arm P300 and NO 07-pilot parent contract / receipt MUST fail closed!
	t.Run("live_07_locked_arm_without_pilot_receipt_rejected", func(t *testing.T) {
		var o, e bytes.Buffer
		if c := runCLI([]string{"exec-node", "--node", "07", "--live", "--paced=true", "--locked-arm", "P300", "--backend-url", "http://127.0.0.1:9", "--graph", graph, "--manifest", manifest}, &o, &e); c != 2 {
			t.Fatalf("expected exit 2 when 07-pilot parent contract missing, got %d (stderr=%s stdout=%s)", c, e.String(), o.String())
		}
	})

	// Live node 07 with missing --pilot-receipt file MUST fail closed!
	t.Run("live_07_missing_pilot_receipt_file_rejected", func(t *testing.T) {
		var o, e bytes.Buffer
		if c := runCLI([]string{"exec-node", "--node", "07", "--live", "--paced=true", "--locked-arm", "P300", "--pilot-receipt", filepath.Join(tmp, "missing_pilot.json"), "--backend-url", "http://127.0.0.1:9", "--graph", graph, "--manifest", manifest}, &o, &e); c != 2 {
			t.Fatalf("expected exit 2 for missing --pilot-receipt, got %d (stderr=%s)", c, e.String())
		}
	})

	// Live node 07 with non-advancing (inconclusive) or unpinned 07-pilot receipt MUST fail closed!
	t.Run("live_07_inconclusive_pilot_receipt_rejected", func(t *testing.T) {
		incPath := filepath.Join(tmp, "inconclusive_pilot.json")
		incBytes, _ := json.Marshal(replay.NodeExecReceipt{
			SchemaVersion:  replay.NodeExecSchemaVersion,
			NodeID:         "07-pilot",
			RunFinished:    true,
			Decision:       replay.DecisionInconclusive,
			ChosenArm:      "P300",
			ArtifactDigest: "sha256:" + strings.Repeat("b", 64),
		})
		_ = os.WriteFile(incPath, incBytes, 0o644)
		var o, e bytes.Buffer
		if c := runCLI([]string{"exec-node", "--node", "07", "--live", "--paced=true", "--locked-arm", "P300", "--pilot-receipt", incPath, "--backend-url", "http://127.0.0.1:9", "--graph", graph, "--manifest", manifest}, &o, &e); c != 2 {
			t.Fatalf("expected exit 2 for inconclusive pilot receipt, got %d (stderr=%s)", c, e.String())
		}
	})

	t.Run("live_07_unpinned_pilot_contract_rejected", func(t *testing.T) {
		unpinnedPath := filepath.Join(tmp, "unpinned_07.json")
		reqBytes, _ := json.Marshal(replay.NodeExecRequest{
			SchemaVersion: replay.NodeExecSchemaVersion,
			NodeID:        "07",
			ExecutionMode: replay.ExecutionModeLivePaced,
			GraphPath:     graph,
			ManifestPath:  manifest,
			LockedArm:     "P300",
			ParentContracts: []replay.ParentContractInput{
				{ParentID: "07-pilot", Decision: replay.DecisionAdvance, Candidate: "P300"},
			},
			Live: replay.LiveBackendRequest{Enabled: true, Paced: true, BackendURL: "http://127.0.0.1:9"},
		})
		_ = os.WriteFile(unpinnedPath, reqBytes, 0o644)
		var o, e bytes.Buffer
		if c := runCLI([]string{"exec-node", "--request", unpinnedPath}, &o, &e); c != 2 {
			t.Fatalf("expected exit 2 for unpinned 07-pilot parent contract, got %d (stderr=%s)", c, e.String())
		}
	})

	t.Run("live_07_fabricated_digest_without_artifact_rejected", func(t *testing.T) {
		fabPath := filepath.Join(tmp, "fabricated_pilot.json")
		fabBytes, _ := json.Marshal(replay.NodeExecReceipt{
			SchemaVersion:  replay.NodeExecSchemaVersion,
			Campaign:       "ada07",
			NodeID:         "07-pilot",
			ExecutionMode:  replay.ExecutionModeLivePaced,
			RunFinished:    true,
			Decision:       replay.DecisionAdvance,
			ChosenArm:      "P300",
			ArtifactDigest: "sha256:" + strings.Repeat("c", 64),
			PolicyPin:      "sha256:" + strings.Repeat("d", 64),
		})
		_ = os.WriteFile(fabPath, fabBytes, 0o644)

		req := replay.NodeExecRequest{
			SchemaVersion:    replay.NodeExecSchemaVersion,
			Campaign:         "ada07",
			NodeID:           "07",
			ExecutionMode:    replay.ExecutionModeLivePaced,
			ManifestPath:     manifest,
			GraphPath:        graph,
			LockedArm:        "P300",
			PilotReceiptPath: fabPath,
			Live:             replay.LiveBackendRequest{Enabled: true, Paced: true, BackendURL: "http://127.0.0.1:9"},
		}
		if err := replay.LoadAndAttachPilotReceipt(&req); err == nil {
			t.Fatalf("expected fabricated digest without on-disk pilot artifact to be rejected")
		}
	})

	validatedFixture := createValidatedLivePilotFixture(t, manifest, graph)

	t.Run("live_07_verified_passing_pilot_receipt_accepted_into_request_validation", func(t *testing.T) {
		req := replay.NodeExecRequest{
			SchemaVersion:    replay.NodeExecSchemaVersion,
			Campaign:         "ada07",
			NodeID:           "07",
			ExecutionMode:    replay.ExecutionModeLivePaced,
			ManifestPath:     manifest,
			GraphPath:        graph,
			LockedArm:        "P300",
			PilotReceiptPath: validatedFixture.receiptPath,
			Live:             replay.LiveBackendRequest{Enabled: true, Paced: true, BackendURL: "http://127.0.0.1:9"},
		}
		if err := replay.LoadAndAttachPilotReceipt(&req); err != nil {
			t.Fatalf("LoadAndAttachPilotReceipt(validated fixture): %v", err)
		}
		g, err := replay.LoadGraphManifest(graph)
		if err != nil {
			t.Fatalf("LoadGraphManifest: %v", err)
		}
		if _, err := replay.ValidateNodeExecRequest(req, &g); err != nil {
			t.Fatalf("expected validated 5x5 live pilot lock to validate for live node 07, got %v", err)
		}
	})

	// Conflicting locked_arm vs verified 07-pilot chosen arm MUST fail closed.
	conflictReqFile := filepath.Join(tmp, "conflict_req.json")
	conflictBytes, _ := json.Marshal(replay.NodeExecRequest{
		SchemaVersion: replay.NodeExecSchemaVersion,
		Campaign:      "ada07",
		NodeID:        "07",
		ExecutionMode: replay.ExecutionModeLivePaced,
		GraphPath:     graph,
		ManifestPath:  manifest,
		LockedArm:     "P400",
		ParentContracts: []replay.ParentContractInput{
			{
				ParentID:         "07-pilot",
				Decision:         replay.DecisionAdvance,
				Candidate:        "P300",
				ArtifactDigest:   validatedFixture.receipt.ArtifactDigest,
				ArtifactDir:      validatedFixture.artifactDir,
				PilotReceiptPath: validatedFixture.receiptPath,
				Campaign:         "ada07",
				ManifestPin:      validatedFixture.receipt.ManifestPin,
			},
		},
		Live: replay.LiveBackendRequest{Enabled: true, Paced: true, BackendURL: "http://127.0.0.1:9"},
	})
	_ = os.WriteFile(conflictReqFile, conflictBytes, 0o644)
	out.Reset()
	errBuf.Reset()
	if c := runCLI([]string{"exec-node", "--request", conflictReqFile}, &out, &errBuf); c != 2 {
		t.Fatalf("expected conflicting locked_arm to exit 2, got %d (stderr=%s)", c, errBuf.String())
	}
}

type simpleCLIASR struct{}

func (simpleCLIASR) ModelID() string { return "simple-cli-test-asr" }

func (simpleCLIASR) Recognize(_ context.Context, _ adaturn.ASRRequest) (adaturn.ASRResult, error) {
	return adaturn.ASRResult{Transcript: "What is your name?", BusyNS: int64(2 * time.Millisecond)}, nil
}

func TestCLIPilotAndExecNode_LiveFlagsFailClosedAndLoopbackExec(t *testing.T) {
	manifest := manifestPathForTest(t)
	graph := filepath.Join("..", "..", "testdata", "graph.json")
	m, err := capture.LoadManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var pilotCases []capture.ManifestCase
	for _, c := range m.Cases {
		if c.Split == "pilot" && c.Scored {
			pilotCases = append(pilotCases, c)
		}
	}

	// Build a minimal live consented WAV + annotation bundle for P1..P5.
	audioDir := t.TempDir()
	var anns []replay.SpeechEndAnnotation
	for _, c := range pilotCases {
		// Short 240 ms voiced + 640 ms trailing silence canonical 16 kHz WAV.
		samples := adacap.SynthesizeUtterance(adacap.CanonicalSampleRate, [][2]int{{240, 440}}, []int{640}, 0.25)
		wav, err := adacap.EncodeWAVPCM16(samples, adacap.CanonicalSampleRate)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(audioDir, c.ID+".wav"), wav, 0o644); err != nil {
			t.Fatal(err)
		}
		anns = append(anns, replay.SpeechEndAnnotation{
			ClipID:               c.ID,
			SourceCluster:        c.SourceCluster,
			Consented:            true,
			AnnotatorID:          "annotator-cli-01",
			Provenance:           "consented-human-recording",
			AnnotatedSpeechEndMS: 240,
			ExpectedFact:         "Ada",
		})
	}
	annBytes, _ := json.MarshalIndent(replay.AnnotationBundle{
		SchemaVersion: replay.AnnotationsSchemaVersion,
		Annotations:   anns,
	}, "", "  ")
	annPath := filepath.Join(audioDir, "annotations.json")
	if err := os.WriteFile(annPath, annBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Spin up an authenticated ada-conversation loopback server.
	const tok = "cli-live-token-xyz123"
	cfg := adaturn.DefaultEngineConfig()
	cfg.SpeculationEnabled = true
	cfg.Arm = adacap.ArmP300
	cfg.Clock = adaturn.NewRealClock()
	cfg.ASR = simpleCLIASR{}
	qwen := adaturn.NewFakeQwen(cfg.Clock)
	cfg.LLM = qwen
	eng := adaturn.NewEngine(cfg)
	defer eng.Close()

	srv := httptest.NewServer(adarelay.BearerAuthMiddleware(tok, adaturn.NewServer(eng)))
	defer srv.Close()

	// 1. CLI pilot --live --paced=false MUST fail closed with exit 2.
	var out, errBuf bytes.Buffer
	if c := runCLI([]string{"pilot", "--manifest", manifest, "--live", "--paced=false", "--backend-url", srv.URL}, &out, &errBuf); c != 2 {
		t.Fatalf("expected pilot --live --paced=false exit 2, got %d (stderr=%s)", c, errBuf.String())
	}

	// 2. CLI confirm --backend-url without --live MUST fail closed with exit 2.
	out.Reset()
	errBuf.Reset()
	if c := runCLI([]string{"confirm", "--manifest", manifest, "--candidate", "P300", "--backend-url", srv.URL}, &out, &errBuf); c != 2 {
		t.Fatalf("expected confirm --backend-url without --live exit 2, got %d (stderr=%s)", c, errBuf.String())
	}

	// 3. CLI pilot --live against real loopback server with S0 only (fast ~4.5s real-time paced!)
	// verifies end-to-end --live --backend-url --token-env --audio-dir --annotations!
	t.Setenv("CLI_LIVE_BEARER_TOKEN", tok)
	outDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	code := runCLI([]string{
		"pilot",
		"--manifest", manifest,
		"--arms", "S0",
		"--seed", "7107",
		"--live",
		"--backend-url", srv.URL,
		"--token-env", "CLI_LIVE_BEARER_TOKEN",
		"--audio-dir", audioDir,
		"--annotations", annPath,
		"--out", outDir,
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("pilot --live S0 exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	art, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(live pilot S0): %v", err)
	}
	if len(art.Rows) != 5 || art.Manifest.BackendMode != replay.BackendModeLiveHTTP || art.Manifest.ClockMode != replay.ClockModePacedRealtime {
		t.Fatalf("unexpected live pilot S0 artifact: rows=%d backend=%s clock=%s", len(art.Rows), art.Manifest.BackendMode, art.Manifest.ClockMode)
	}

	// 4. Verify exec-node --node 07-pilot --live with missing WAV fails closed (zero synthetic fallback).
	missingDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if c := runCLI([]string{
		"exec-node",
		"--node", "07-pilot",
		"--graph", graph,
		"--manifest", manifest,
		"--live",
		"--backend-url", srv.URL,
		"--token-env", "CLI_LIVE_BEARER_TOKEN",
		"--audio-dir", missingDir,
	}, &out, &errBuf); c == 0 {
		t.Fatalf("expected exec-node --live with empty audio-dir to fail closed, got exit 0")
	}
}

func TestCLIFoundation_EndToEnd(t *testing.T) {
	manifest := manifestPathForTest(t)
	outDir := t.TempDir()

	var out, errBuf bytes.Buffer
	code := runCLI([]string{
		"foundation",
		"--manifest", manifest,
		"--seed", "7107",
		"--confirm-seed", "7108",
		"--out", outDir,
		"--json",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("trial foundation exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	var res replay.FoundationProtocolResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal foundation JSON: %v\n%s", err, out.String())
	}
	if !res.OfflinePassed || res.LockedArm != "P300" || !res.ConfirmExecuted || res.ConfirmGate == nil || !res.ConfirmGate.Passed {
		t.Fatalf("unexpected foundation protocol result: %+v", res)
	}
	if res.ConfirmBoot == nil || res.ConfirmBoot.Draws != 10000 {
		t.Fatalf("expected 10000 bootstrap draws, got %+v", res.ConfirmBoot)
	}
}

type cliLivePilotFixture struct {
	outRoot     string
	artifactDir string
	receiptPath string
	receipt     replay.NodeExecReceipt
	art         replay.ExperimentArtifact
}

func createValidatedLivePilotFixture(t *testing.T, manifestPath, graphPath string) cliLivePilotFixture {
	t.Helper()
	m, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest(%s): %v", manifestPath, err)
	}
	rawManBytes, _ := json.Marshal(m)
	var pilotCases []capture.ManifestCase
	for _, c := range m.Cases {
		if c.Split == "pilot" && c.Scored {
			pilotCases = append(pilotCases, c)
		}
	}
	if len(pilotCases) != 5 {
		t.Fatalf("expected 5 pilot cases, got %d", len(pilotCases))
	}

	outRoot := t.TempDir()
	runLeaf := "run-pilot-valid"
	artifactDir := filepath.Join(outRoot, "07-pilot", runLeaf)
	relDir := filepath.ToSlash(filepath.Join("07-pilot", runLeaf))

	latencyByArm := map[capture.Arm]float64{
		capture.ArmS0:   950,
		capture.ArmR300: 780,
		capture.ArmR400: 810,
		capture.ArmP300: 640,
		capture.ArmP400: 700,
	}

	var (
		allRows []replay.TrialRow
		armRows = make(map[string][]replay.TrialRow, len(capture.AllArms))
		pairs   []replay.ClusterPair
	)
	const (
		baseClientNS = int64(2_000_000_000)
		baseServerNS = int64(500_000_000_000)
	)
	for rIdx, c := range pilotCases {
		for pos, arm := range capture.AllArms {
			latMS := latencyByArm[arm]
			annNS := baseClientNS + int64(rIdx*10+pos)*int64(time.Second)
			detNS := annNS + int64(latMS)*int64(time.Millisecond)
			endNS := detNS + 80*int64(time.Millisecond)
			ackNS := endNS + 10*int64(time.Millisecond)

			disp := "completed"
			prevAttempt := false
			prevHit := false
			leadMS := 0.0
			if arm != capture.ArmS0 {
				disp = "promoted"
				prevAttempt = true
				prevHit = true
				leadMS = 140
			}
			latCopy := latMS
			row := replay.TrialRow{
				RunID:            runLeaf,
				ExperimentID:     "07-pilot",
				ClipID:           c.ID,
				SourceCluster:    c.SourceCluster,
				TrialID:          fmt.Sprintf("pilot-%s-%s-pos%d", c.ID, arm, pos+1),
				Arm:              string(arm),
				Order:            pos + 1,
				Category:         "short_question",
				InputProvenance:  replay.ProvenanceConsentedExternalWAV,
				BackendMode:      replay.BackendModeLiveHTTP,
				ClockMode:        replay.ClockModePacedRealtime,
				CodeRevision:     "test-rev",
				ModelID:          "qwen3-1.7b",
				VoiceHash:        replay.DefaultVoiceHash,
				ClientClockNS: replay.ClientClockNS{
					TapNS:                replay.Int64Ptr(annNS - 400*int64(time.Millisecond)),
					UsableFrameNS:        replay.Int64Ptr(annNS - 380*int64(time.Millisecond)),
					AnnotatedSpeechEndNS: replay.Int64Ptr(annNS),
					FinalSendNS:          replay.Int64Ptr(annNS + 560*int64(time.Millisecond)),
					AudioReceiptNS:       replay.Int64Ptr(detNS - 10*int64(time.Millisecond)),
					ScheduledStartNS:     replay.Int64Ptr(detNS - 5*int64(time.Millisecond)),
					DetectedWebAudioNS:   replay.Int64Ptr(detNS),
					PlaybackEndNS:        replay.Int64Ptr(endNS),
					AckNS:                replay.Int64Ptr(ackNS),
				},
				ServerClockNS: replay.ServerClockNS{
					ArrivalNS:   replay.Int64Ptr(baseServerNS + 10_000_000),
					ASRStartNS:  replay.Int64Ptr(baseServerNS + 15_000_000),
					ASREndNS:    replay.Int64Ptr(baseServerNS + 40_000_000),
					FirstQwenNS: replay.Int64Ptr(baseServerNS + 80_000_000),
				},
				EventSequence:    []string{"tap", "usable_frame", "final_rev0", "heard", "detected_webaudio", "ack"},
				FinalDisposition: disp,
				ASRBusyMS:        90,
				LLMBusyMS:        160,
				CorrectnessLabel: "passed",
				LatencyMS:        &latCopy,
				LatencyBasis:     replay.LatencyBasisMeasuredWebAudio,
				PreviewAttempted: prevAttempt,
				PreviewHit:       prevHit,
				UsefulQwenLeadMS: leadMS,
			}
			allRows = append(allRows, row)
			armRows[string(arm)] = append(armRows[string(arm)], row)
		}
		pairs = append(pairs, replay.ClusterPair{
			ClipID:         c.ID,
			SourceCluster:  c.SourceCluster,
			Category:       "short_question",
			ControlMS:      latencyByArm[capture.ArmS0],
			TreatmentMS:    latencyByArm[capture.ArmP300],
			ControlValid:   true,
			TreatmentValid: true,
		})
	}

	s0Sum := replay.SummarizeArm(string(capture.ArmS0), armRows[string(capture.ArmS0)], 0)
	s0Sum.CombinedBusyRatioVsS0 = 1.0
	armSums := map[string]replay.ArmSummary{string(capture.ArmS0): s0Sum}
	var cands []replay.PilotCandidate
	for _, a := range capture.AllArms {
		if a == capture.ArmS0 {
			continue
		}
		sm := replay.SummarizeArm(string(a), armRows[string(a)], s0Sum.MedianCombinedBusyMS)
		armSums[string(a)] = sm
		cands = append(cands, replay.PilotCandidate{
			Arm:                string(a),
			MedianPairedGainMS: latencyByArm[capture.ArmS0] - latencyByArm[a],
			AheadOfFinalWork:   true,
		})
	}
	sel := replay.SelectPilotCandidate(cands)
	if !sel.Selected || sel.ChosenArm != string(capture.ArmP300) {
		t.Fatalf("fixture SelectPilotCandidate failed: %+v", sel)
	}
	boot := replay.ClusterPairedBootstrapCI(pairs, 500, 7107)
	armNames := make([]string, len(capture.AllArms))
	for i, a := range capture.AllArms {
		armNames[i] = string(a)
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "07-pilot",
			RunID:           runLeaf,
			CodeRevision:    "test-rev",
			ModelID:         "qwen3-1.7b",
			VoiceHash:       replay.DefaultVoiceHash,
			Seed:            7107,
			InputProvenance: replay.ProvenanceConsentedExternalWAV,
			BackendMode:     replay.BackendModeLiveHTTP,
			ClockMode:       replay.ClockModePacedRealtime,
			Condition:       "5x5-cyclic-latin-square",
			Arms:            armNames,
			CreatedAtUTC:    time.Now().UTC().Format(time.RFC3339),
			FrozenManifest:  rawManBytes,
		},
		Rows: allRows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:      replay.ArtifactSchemaVersion,
			ExperimentID:       "07-pilot",
			RunID:              runLeaf,
			Decision:           replay.DecisionAdvance,
			ControlArm:         string(capture.ArmS0),
			ChosenArm:          sel.ChosenArm,
			ChosenReason:       sel.Reason,
			Arms:               armSums,
			Bootstrap:          &boot,
			CandidateSelection: &sel,
		},
	}
	art.ReportMarkdown = replay.RenderReportMarkdown(art)
	if err := replay.WriteArtifactDir(artifactDir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	digest, err := replay.ComputeArtifactDigest(artifactDir)
	if err != nil {
		t.Fatalf("ComputeArtifactDigest: %v", err)
	}
	manifestPin, err := replay.ComputeFileSHA256(manifestPath)
	if err != nil {
		t.Fatalf("ComputeFileSHA256(manifest): %v", err)
	}
	graphPin, err := replay.ComputeFileSHA256(graphPath)
	if err != nil {
		t.Fatalf("ComputeFileSHA256(graph): %v", err)
	}
	g, err := replay.LoadGraphManifest(graphPath)
	if err != nil {
		t.Fatalf("LoadGraphManifest: %v", err)
	}
	var pilotNode replay.GraphNode
	for _, n := range g.Nodes {
		if n.ID == "07-pilot" {
			pilotNode = n
			break
		}
	}
	adaRoot := filepath.Clean(filepath.Join(filepath.Dir(graphPath), ".."))
	policyPin := replay.ComputeNodePolicyPin(adaRoot, pilotNode)
	pilotReq := replay.NodeExecRequest{
		SchemaVersion: replay.NodeExecSchemaVersion,
		Campaign:      "ada07",
		NodeID:        "07-pilot",
		Attempt:       1,
		ExecutionMode: replay.ExecutionModeLivePaced,
		OutDir:        outRoot,
		RunID:         runLeaf,
		Seed:          7107,
		Live:          replay.LiveBackendRequest{Enabled: true, Paced: true},
	}
	receipt, err := replay.BuildNodeExecReceipt(pilotReq, pilotNode, art, graphPin, manifestPin, policyPin, digest, relDir, nil, true, false, nil)
	if err != nil {
		t.Fatalf("BuildNodeExecReceipt: %v", err)
	}
	recBytes, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent(receipt): %v", err)
	}
	receiptPath := filepath.Join(artifactDir, "receipt.json")
	if err := os.WriteFile(receiptPath, append(recBytes, '\n'), 0o644); err != nil {
		t.Fatalf("WriteFile(receipt.json): %v", err)
	}
	return cliLivePilotFixture{
		outRoot:     outRoot,
		artifactDir: artifactDir,
		receiptPath: receiptPath,
		receipt:     receipt,
		art:         art,
	}
}

func TestCLIConfirmAndExecNode_LivePilotLockEnforcedBeforeBackendCalls(t *testing.T) {
	manifest := manifestPathForTest(t)
	graph := filepath.Join("..", "..", "testdata", "graph.json")
	valid := createValidatedLivePilotFixture(t, manifest, graph)

	// Build consented confirm WAVs + annotations so positive path reaches GET /health cleanly.
	m, err := capture.LoadManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	audioDir := t.TempDir()
	var anns []replay.SpeechEndAnnotation
	samples := adacap.SynthesizeUtterance(adacap.CanonicalSampleRate, [][2]int{{240, 440}}, []int{640}, 0.25)
	wav, err := adacap.EncodeWAVPCM16(samples, adacap.CanonicalSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range m.Cases {
		if c.Split != "confirm" || !c.Scored {
			continue
		}
		if err := os.WriteFile(filepath.Join(audioDir, c.ID+".wav"), wav, 0o644); err != nil {
			t.Fatal(err)
		}
		anns = append(anns, replay.SpeechEndAnnotation{
			ClipID:               c.ID,
			SourceCluster:        c.SourceCluster,
			Consented:            true,
			AnnotatorID:          "annotator-cli-confirm",
			Provenance:           replay.ProvenanceConsentedExternalWAV,
			AnnotatedSpeechEndMS: 240,
			ExpectedFact:         c.ExpectedFact,
		})
	}
	annBytes, _ := json.MarshalIndent(replay.AnnotationBundle{
		SchemaVersion: replay.AnnotationsSchemaVersion,
		Annotations:   anns,
	}, "", "  ")
	annPath := filepath.Join(audioDir, "annotations.json")
	_ = os.WriteFile(annPath, annBytes, 0o644)

	const tok = "live-lock-gate-token"
	t.Setenv("CLI_LOCK_TEST_TOKEN", tok)

	var healthCalls atomic.Int32
	srv := httptest.NewServer(adarelay.BearerAuthMiddleware(tok, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			healthCalls.Add(1)
			// Return 503 after counting so positive lock-pass checks finish fast without running 60s real-time pacing;
			// negative cases MUST exit with healthCalls == 0 before reaching /health!
			http.Error(w, "health_probe_reached_after_lock", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	})))
	defer srv.Close()

	// Helper to write a mutated receipt into an isolated directory without valid artifact files unless pointed.
	writeReceiptOnly := func(name string, mutator func(r *replay.NodeExecReceipt)) string {
		rec := valid.receipt
		mutator(&rec)
		p := filepath.Join(t.TempDir(), name)
		b, _ := json.MarshalIndent(rec, "", "  ")
		_ = os.WriteFile(p, b, 0o644)
		return p
	}
	// Helper to clone the validated artifact + receipt so we can mutate artifact files / digests cleanly.
	cloneWithArtMutation := func(tag string, mutArt func(dir string, art *replay.ExperimentArtifact), recomputeDigest bool, mutRec func(r *replay.NodeExecReceipt)) (string, string) {
		root := t.TempDir()
		rel := filepath.ToSlash(filepath.Join("07-pilot", "clone-"+tag))
		dir := filepath.Join(root, filepath.FromSlash(rel))
		artCopy := valid.art
		artCopy.Rows = append([]replay.TrialRow(nil), valid.art.Rows...)
		artCopy.Manifest.FrozenManifest = append([]byte(nil), valid.art.Manifest.FrozenManifest...)
		if mutArt != nil {
			mutArt(dir, &artCopy)
		}
		_ = replay.WriteArtifactDir(dir, artCopy)
		rec := valid.receipt
		rec.ArtifactRelDir = rel
		if recomputeDigest {
			d, _ := replay.ComputeArtifactDigest(dir)
			rec.ArtifactDigest = d
		}
		if mutRec != nil {
			mutRec(&rec)
		}
		rp := filepath.Join(dir, "receipt.json")
		rb, _ := json.MarshalIndent(rec, "", "  ")
		_ = os.WriteFile(rp, rb, 0o644)
		return dir, rp
	}

	missingArtRec := writeReceiptOnly("missing_artifact_receipt.json", func(r *replay.NodeExecReceipt) {})
	offlineRecDir, offlineRec := cloneWithArtMutation("offline", func(_ string, a *replay.ExperimentArtifact) {
		a.Manifest.BackendMode = replay.BackendModeOfflineFake
		a.Manifest.InputProvenance = replay.ProvenanceSyntheticOffline
		for i := range a.Rows {
			a.Rows[i].BackendMode = replay.BackendModeOfflineFake
			a.Rows[i].InputProvenance = replay.ProvenanceSyntheticOffline
		}
	}, true, func(r *replay.NodeExecReceipt) {
		r.ExecutionMode = replay.ExecutionModeOffline
	})
	_ = offlineRecDir
	offlineSpoofedModeRecDir, offlineSpoofedModeRec := cloneWithArtMutation("offline_spoof_mode", func(_ string, a *replay.ExperimentArtifact) {
		a.Manifest.BackendMode = replay.BackendModeOfflineFake
		a.Manifest.InputProvenance = replay.ProvenanceSyntheticOffline
	}, true, nil)
	_ = offlineSpoofedModeRecDir
	tamperedDigestRecDir, tamperedDigestRec := cloneWithArtMutation("tampered_digest", nil, false, func(r *replay.NodeExecReceipt) {
		r.ArtifactDigest = "sha256:" + strings.Repeat("e", 64)
	})
	_ = tamperedDigestRecDir
	wrongCampaignRecDir, wrongCampaignRec := cloneWithArtMutation("wrong_camp", nil, true, func(r *replay.NodeExecReceipt) {
		r.Campaign = "other-campaign"
	})
	_ = wrongCampaignRecDir
	otherManifest := filepath.Join(t.TempDir(), "other_manifest.json")
	origManBytes, _ := os.ReadFile(manifest)
	var mutMan capture.Manifest
	_ = json.Unmarshal(origManBytes, &mutMan)
	mutMan.ProvenanceNote = "mutated-manifest-for-lock-test"
	mutManBytes, _ := json.MarshalIndent(mutMan, "", "  ")
	_ = os.WriteFile(otherManifest, mutManBytes, 0o644)
	otherManPin, _ := replay.ComputeFileSHA256(otherManifest)
	wrongManifestRecDir, wrongManifestRec := cloneWithArtMutation("wrong_manifest", func(_ string, a *replay.ExperimentArtifact) {
		a.Manifest.FrozenManifest = mutManBytes
	}, true, func(r *replay.NodeExecReceipt) {
		r.ManifestPin = otherManPin
	})
	_ = wrongManifestRecDir
	incompleteRowsRecDir, incompleteRowsRec := cloneWithArtMutation("incomplete_rows", func(_ string, a *replay.ExperimentArtifact) {
		a.Rows = a.Rows[:24] // drop 1 cell of 5x5!
	}, true, func(r *replay.NodeExecReceipt) {
		r.RowCount = 24
	})
	_ = incompleteRowsRecDir
	failingChosenRecDir, failingChosenRec := cloneWithArtMutation("failing_chosen", func(_ string, a *replay.ExperimentArtifact) {
		for i := range a.Rows {
			if a.Rows[i].Arm == string(capture.ArmP300) {
				a.Rows[i].CorrectnessLabel = "missed_fact"
				break
			}
		}
	}, true, nil)
	_ = failingChosenRecDir

	var dupCellP1Idx, dupCellP2Idx = -1, -1
	for i, r := range valid.art.Rows {
		if r.ClipID == "P1" && r.Arm == string(capture.ArmP300) {
			dupCellP1Idx = i
		}
		if r.ClipID == "P2" && r.Arm == string(capture.ArmR300) {
			dupCellP2Idx = i
		}
	}
	dupCellRecDir, dupCellRec := cloneWithArtMutation("duplicate_cell_25", func(_ string, a *replay.ExperimentArtifact) {
		a.Rows[dupCellP2Idx] = a.Rows[dupCellP1Idx]
	}, true, nil)
	_ = dupCellRecDir

	contradictGainRecDir, contradictGainRec := cloneWithArtMutation("contradictory_gain_rows", func(_ string, a *replay.ExperimentArtifact) {
		for i := range a.Rows {
			switch a.Rows[i].Arm {
			case string(capture.ArmS0):
				v := 500.0
				a.Rows[i].LatencyMS = &v
			case string(capture.ArmP300):
				v := 900.0
				a.Rows[i].LatencyMS = &v
			}
		}
	}, true, nil)
	_ = contradictGainRecDir

	negCases := []struct {
		name       string
		confirmArg []string
		execArg    []string
	}{
		{
			name:       "bare_candidate_without_pilot_receipt",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--control", "S0", "--candidate", "P300", "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "missing_pilot_artifact_directory",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", missingArtRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", missingArtRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "offline_pilot_receipt_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", offlineRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", offlineRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "offline_artifact_spoofed_receipt_mode_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", offlineSpoofedModeRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", offlineSpoofedModeRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "fabricated_or_tampered_artifact_digest_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", tamperedDigestRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", tamperedDigestRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "mismatched_campaign_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", wrongCampaignRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", wrongCampaignRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "mismatched_manifest_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", wrongManifestRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", wrongManifestRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "incomplete_5x5_pilot_rows_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", incompleteRowsRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", incompleteRowsRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "failing_chosen_arm_row_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", failingChosenRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", failingChosenRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "mismatched_candidate_arm_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "R300", "--pilot-receipt", valid.receiptPath, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "R300", "--pilot-receipt", valid.receiptPath, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "duplicate_5x5_cell_within_25_rows_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", dupCellRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", dupCellRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
		{
			name:       "s0_500ms_p300_900ms_stale_positive_bootstrap_rejected",
			confirmArg: []string{"confirm", "--manifest", manifest, "--graph", graph, "--candidate", "P300", "--pilot-receipt", contradictGainRec, "--live", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
			execArg:    []string{"exec-node", "--node", "07", "--manifest", manifest, "--graph", graph, "--locked-arm", "P300", "--pilot-receipt", contradictGainRec, "--live", "--paced=true", "--backend-url", srv.URL, "--token-env", "CLI_LOCK_TEST_TOKEN", "--audio-dir", audioDir, "--annotations", annPath},
		},
	}

	for _, tc := range negCases {
		t.Run(tc.name, func(t *testing.T) {
			before := healthCalls.Load()
			var o, e bytes.Buffer
			if c := runCLI(tc.confirmArg, &o, &e); c != 2 {
				t.Fatalf("confirm %s: expected exit 2, got %d (stderr=%s)", tc.name, c, e.String())
			}
			o.Reset()
			e.Reset()
			if c := runCLI(tc.execArg, &o, &e); c != 2 {
				t.Fatalf("exec-node %s: expected exit 2, got %d (stderr=%s)", tc.name, c, e.String())
			}
			if after := healthCalls.Load(); after != before {
				t.Fatalf("%s MUST NOT hit backend /health before lock passes (calls=%d->%d)", tc.name, before, after)
			}
		})
	}

	t.Run("verified_passing_5x5_live_pilot_lock_passes_before_backend_health", func(t *testing.T) {
		before := healthCalls.Load()
		var o, e bytes.Buffer
		_ = runCLI([]string{
			"confirm",
			"--manifest", manifest,
			"--graph", graph,
			"--candidate", "P300",
			"--pilot-receipt", valid.receiptPath,
			"--live",
			"--backend-url", srv.URL,
			"--token-env", "CLI_LOCK_TEST_TOKEN",
			"--audio-dir", audioDir,
			"--annotations", annPath,
		}, &o, &e)
		if after := healthCalls.Load(); after != before+1 {
			t.Fatalf("expected valid pilot lock to unlock confirm and reach backend /health once, calls=%d->%d stderr=%s", before, after, e.String())
		}
		if !strings.Contains(e.String(), "/health failed with status 503") {
			t.Fatalf("expected failure only at synthetic 503 health probe after lock validation, got stderr=%s", e.String())
		}

		o.Reset()
		e.Reset()
		beforeExec := healthCalls.Load()
		_ = runCLI([]string{
			"exec-node",
			"--node", "07",
			"--manifest", manifest,
			"--graph", graph,
			"--locked-arm", "P300",
			"--pilot-receipt", valid.receiptPath,
			"--live",
			"--paced=true",
			"--backend-url", srv.URL,
			"--token-env", "CLI_LOCK_TEST_TOKEN",
			"--audio-dir", audioDir,
			"--annotations", annPath,
		}, &o, &e)
		if after := healthCalls.Load(); after != beforeExec+1 {
			t.Fatalf("expected valid pilot lock to unlock exec-node 07 and reach backend /health once, calls=%d->%d stderr=%s", beforeExec, after, e.String())
		}
		if !strings.Contains(e.String(), "/health failed with status 503") {
			t.Fatalf("expected exec-node failure only at synthetic 503 health probe after lock validation, got stderr=%s", e.String())
		}
	})
}
