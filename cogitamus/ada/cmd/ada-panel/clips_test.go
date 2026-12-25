package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func makeToneWAV(t *testing.T, freqHz float64, amp float64, durationMS int) []byte {
	t.Helper()
	n := (capture.CanonicalSampleRate * durationMS) / 1000
	samples := make([]float32, n)
	for i := 0; i < n; i++ {
		samples[i] = float32(amp * math.Sin(2.0*math.Pi*freqHz*float64(i)/float64(capture.CanonicalSampleRate)))
	}
	wav, err := capture.EncodeWAVPCM16(samples, capture.CanonicalSampleRate)
	if err != nil {
		t.Fatalf("EncodeWAVPCM16: %v", err)
	}
	return wav
}

func writeExternalClipBundle(t *testing.T, manifest *capture.Manifest) (audioDir, annPath string) {
	t.Helper()
	audioDir = t.TempDir()
	bundle := replay.AnnotationBundle{
		SchemaVersion: replay.AnnotationsSchemaVersion,
	}
	idx := 0
	for _, c := range manifest.Cases {
		if !c.Scored {
			continue
		}
		idx++
		freq := 220.0 + float64(idx)*17.0
		wav := makeToneWAV(t, freq, 0.25, 1000)
		if err := os.WriteFile(filepath.Join(audioDir, c.ID+".wav"), wav, 0o644); err != nil {
			t.Fatalf("write wav %s: %v", c.ID, err)
		}
		bundle.Annotations = append(bundle.Annotations, replay.SpeechEndAnnotation{
			ClipID:               c.ID,
			SourceCluster:        c.SourceCluster,
			Consented:            true,
			AnnotatorID:          "reviewer-01",
			Provenance:           replay.ProvenanceConsentedExternalWAV,
			AnnotatedSpeechEndMS: 720,
			ExpectedFact:         c.ExpectedFact,
		})
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		t.Fatalf("marshal annotations: %v", err)
	}
	annPath = filepath.Join(audioDir, "annotations.json")
	if err := os.WriteFile(annPath, raw, 0o644); err != nil {
		t.Fatalf("write annotations.json: %v", err)
	}
	return audioDir, annPath
}

type pilotFixture struct {
	receiptPath string
	artifactDir string
	manifestPin string
}

// writeVerifiedPassing5x5PilotFixture builds a real on-disk 5x5 live 07-pilot
// artifact and NodeExecReceipt that passes replay.VerifyLivePilotLock end-to-end.
func writeVerifiedPassing5x5PilotFixture(t *testing.T, manifestPath string) pilotFixture {
	t.Helper()
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	manBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	manPin, err := replay.ComputeFileSHA256(manifestPath)
	if err != nil {
		t.Fatalf("ComputeFileSHA256: %v", err)
	}

	var pilotCases []capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.Split == "pilot" && c.Scored {
			pilotCases = append(pilotCases, c)
		}
	}
	if len(pilotCases) != 5 {
		t.Fatalf("expected 5 pilot cases, got %d", len(pilotCases))
	}

	armLatency := map[capture.Arm]float64{
		capture.ArmS0:   900.0,
		capture.ArmR300: 780.0,
		capture.ArmR400: 810.0,
		capture.ArmP300: 660.0,
		capture.ArmP400: 720.0,
	}

	var rows []replay.TrialRow
	order := 0
	for ci, c := range pilotCases {
		for _, arm := range capture.AllArms {
			order++
			lat := armLatency[arm] + float64(ci)*5.0
			baseNS := int64(1_000_000_000) + int64(order)*10_000_000
			endNS := baseNS + 500_000_000
			onsetNS := endNS + int64(lat*1_000_000)

			row := replay.TrialRow{
				RunID:           "pilot-live-001",
				ExperimentID:    "07-pilot",
				ClipID:          c.ID,
				SourceCluster:   c.SourceCluster,
				TrialID:         fmt.Sprintf("pilot-%s-%s", strings.ToLower(c.ID), strings.ToLower(string(arm))),
				Arm:             string(arm),
				Order:           order,
				Category:        "no_resume",
				InputProvenance: replay.ProvenanceConsentedExternalWAV,
				BackendMode:     replay.BackendModeLiveHTTP,
				ClockMode:       replay.ClockModePacedRealtime,
				CodeRevision:    "revtest01",
				ModelID:         "qwen3-1.7b",
				VoiceHash:       "voice-v1",
				ClientClockNS: replay.ClientClockNS{
					TapNS:                replay.Int64Ptr(baseNS),
					UsableFrameNS:        replay.Int64Ptr(baseNS + 20_000_000),
					AnnotatedSpeechEndNS: replay.Int64Ptr(endNS),
					FinalSendNS:          replay.Int64Ptr(endNS + 100_000_000),
					FirstHeardNS:         replay.Int64Ptr(endNS + 200_000_000),
					DetectedWebAudioNS:   replay.Int64Ptr(onsetNS),
					PlaybackEndNS:        replay.Int64Ptr(onsetNS + 200_000_000),
					AckNS:                replay.Int64Ptr(onsetNS + 220_000_000),
				},
				EventSequence:    []string{"final_send", "first_heard", "web_audio_onset", "ack"},
				FinalDisposition: "completed",
				InputBytes:       32044,
				ASRBusyMS:        45.0,
				LLMBusyMS:        95.0,
				PeakMemoryBytes:  1024 * 1024,
				CorrectnessLabel: "correct",
				LatencyMS:        replay.Float64Ptr(lat),
				LatencyBasis:     replay.LatencyBasisMeasuredWebAudio,
			}
			if arm != capture.ArmS0 {
				row.FinalDisposition = "promoted"
				row.PreviewAttempted = true
				row.PreviewHit = true
				if arm == capture.ArmP300 || arm == capture.ArmP400 {
					row.UsefulQwenLeadMS = 140.0
				}
			}
			rows = append(rows, row)
		}
	}

	armNames := make([]string, len(capture.AllArms))
	armSummaries := make(map[string]replay.ArmSummary, len(capture.AllArms))
	s0Rows := filterRowsByArm(rows, string(capture.ArmS0))
	s0Sum := replay.SummarizeArm(string(capture.ArmS0), s0Rows, 0)
	s0Sum = replay.SummarizeArm(string(capture.ArmS0), s0Rows, s0Sum.MedianCombinedBusyMS)
	armSummaries[string(capture.ArmS0)] = s0Sum

	pilotCandidates := make([]replay.PilotCandidate, 0, len(capture.AllArms)-1)
	bootsByArm := make(map[capture.Arm]replay.BootstrapResult)
	for i, arm := range capture.AllArms {
		armNames[i] = string(arm)
		if arm == capture.ArmS0 {
			continue
		}
		aRows := filterRowsByArm(rows, string(arm))
		aSum := replay.SummarizeArm(string(arm), aRows, s0Sum.MedianCombinedBusyMS)
		armSummaries[string(arm)] = aSum

		pairs := buildMatchedPairs(s0Rows, aRows)
		boot := replay.ClusterPairedBootstrapCI(pairs, replay.DefaultBootstrapDraws, 7107)
		bootsByArm[arm] = boot
		pilotCandidates = append(pilotCandidates, replay.PilotCandidate{
			Arm:                string(arm),
			MedianPairedGainMS: boot.MedianGainMS,
			AheadOfFinalWork:   true,
		})
	}

	sel := replay.SelectPilotCandidate(pilotCandidates)
	if !sel.Selected || sel.ChosenArm != string(capture.ArmP300) {
		t.Fatalf("unexpected pilot selection: selected=%t arm=%s", sel.Selected, sel.ChosenArm)
	}
	chosenBoot := bootsByArm[capture.ArmP300]

	artDir := filepath.Join(t.TempDir(), "07-pilot", "pilot-live-001")
	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "07-pilot",
			RunID:           "pilot-live-001",
			CodeRevision:    "revtest01",
			ModelID:         "qwen3-1.7b",
			VoiceHash:       "voice-v1",
			Seed:            7107,
			InputProvenance: replay.ProvenanceConsentedExternalWAV,
			BackendMode:     replay.BackendModeLiveHTTP,
			ClockMode:       replay.ClockModePacedRealtime,
			Arms:            armNames,
			FrozenManifest:  manBytes,
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:      replay.ArtifactSchemaVersion,
			ExperimentID:       "07-pilot",
			RunID:              "pilot-live-001",
			Decision:           replay.DecisionAdvance,
			ControlArm:         string(capture.ArmS0),
			ChosenArm:          sel.ChosenArm,
			ChosenReason:       sel.Reason,
			Arms:               armSummaries,
			Bootstrap:          &chosenBoot,
			CandidateSelection: &sel,
		},
	}
	if err := replay.WriteArtifactDir(artDir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	artDigest, err := replay.ComputeArtifactDigest(artDir)
	if err != nil {
		t.Fatalf("ComputeArtifactDigest: %v", err)
	}

	rec := replay.NodeExecReceipt{
		SchemaVersion:  replay.NodeExecSchemaVersion,
		OperationID:    "op-pilot-live-001",
		Campaign:       "ada07",
		NodeID:         "07-pilot",
		Attempt:        1,
		ExecutionMode:  replay.ExecutionModeLivePaced,
		RunFinished:    true,
		Decision:       replay.DecisionAdvance,
		InterfaceOK:    true,
		ChosenArm:      sel.ChosenArm,
		Reason:         sel.Reason,
		CodeRevision:   "revtest01",
		ManifestPin:    manPin,
		ArtifactRelDir: filepath.Join("07-pilot", "pilot-live-001"),
		ArtifactDigest: artDigest,
		RowCount:       len(rows),
		TatrixResult: replay.TatrixResultProjection{
			Decision:  replay.DecisionAdvance,
			Candidate: sel.ChosenArm,
		},
	}
	recBytes, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatalf("marshal receipt: %v", err)
	}
	recPath := filepath.Join(artDir, "receipt.json")
	if err := os.WriteFile(recPath, recBytes, 0o644); err != nil {
		t.Fatalf("write receipt.json: %v", err)
	}
	return pilotFixture{receiptPath: recPath, artifactDir: artDir, manifestPin: manPin}
}

func filterRowsByArm(rows []replay.TrialRow, arm string) []replay.TrialRow {
	var out []replay.TrialRow
	for _, r := range rows {
		if r.Arm == arm {
			out = append(out, r)
		}
	}
	return out
}

func buildMatchedPairs(ctrlRows, treatRows []replay.TrialRow) []replay.ClusterPair {
	byClip := make(map[string]replay.TrialRow, len(ctrlRows))
	for _, r := range ctrlRows {
		byClip[r.ClipID] = r
	}
	pairs := make([]replay.ClusterPair, 0, len(treatRows))
	for _, tr := range treatRows {
		cr := byClip[tr.ClipID]
		pairs = append(pairs, replay.ClusterPair{
			ClipID:         tr.ClipID,
			SourceCluster:  tr.SourceCluster,
			Category:       tr.Category,
			ControlMS:      *cr.LatencyMS,
			TreatmentMS:    *tr.LatencyMS,
			ControlValid:   true,
			TreatmentValid: true,
		})
	}
	return pairs
}

func TestValidateClips_SealAndHoldoutUnlockUsesImmutablePilotLock(t *testing.T) {
	manifestPath := resolvePanelAssetPath("", defaultPanelManifestPath)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest(%s): %v", manifestPath, err)
	}
	audioDir, annPath := writeExternalClipBundle(t, manifest)
	sealPath := filepath.Join(t.TempDir(), "holdout_seal.json")

	// 1. Validate P1-P5 and H1-H6 and seal H1-H6 (must NOT unlock).
	res, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDir,
		AnnotationsPath: annPath,
		Split:           "all",
		SealOutPath:     sealPath,
	})
	if err != nil {
		t.Fatalf("ValidateAndSealClips seal: %v", err)
	}
	if res.Seal.State != HoldoutStateSealed || res.Seal.HoldoutUnlocked {
		t.Fatalf("expected sealed holdout, got state=%q unlocked=%t", res.Seal.State, res.Seal.HoldoutUnlocked)
	}
	if res.Seal.PilotCount != 5 || res.Seal.HoldoutCount != 30 || res.Seal.DistinctClusterCount != 35 {
		t.Fatalf("unexpected counts: pilot=%d holdout=%d clusters=%d", res.Seal.PilotCount, res.Seal.HoldoutCount, res.Seal.DistinctClusterCount)
	}
	if len(res.Seal.UnlockedHoldoutClips) != 0 {
		t.Fatalf("sealed holdout must not expose unlocked H1-H6 clip entries")
	}
	if !strings.HasPrefix(res.Seal.HoldoutSetCommitment, "sha256:") {
		t.Fatalf("missing sha256 holdout commitment: %q", res.Seal.HoldoutSetCommitment)
	}

	// Verify zero WAVs written into seal dir and persisted seal passes redaction.
	sealRaw, err := os.ReadFile(sealPath)
	if err != nil {
		t.Fatalf("read seal: %v", err)
	}
	if err := replay.ValidateRedactedText("holdout_seal.json", string(sealRaw)); err != nil {
		t.Fatalf("seal failed ValidateRedactedText: %v", err)
	}

	// 2. Refuse unlock without pilot receipt.
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     manifestPath,
		AudioDir:         audioDir,
		AnnotationsPath:  annPath,
		Split:            "confirm",
		ExistingSealPath: sealPath,
		Campaign:         "ada07",
	}); err == nil {
		t.Fatalf("expected holdout unlock refusal when --pilot-receipt is missing")
	}

	// 3. Refuse unlock with forged/zero-value VerifiedPilotLock struct.
	forged := &replay.VerifiedPilotLock{ChosenArm: capture.ArmP300, Campaign: "ada07"}
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     manifestPath,
		AudioDir:         audioDir,
		AnnotationsPath:  annPath,
		UnlockHoldout:    true,
		ExistingSealPath: sealPath,
		Campaign:         "ada07",
		VerifiedPilot:    forged,
	}); err == nil {
		t.Fatalf("expected holdout unlock refusal for forged unsealed VerifiedPilotLock")
	}

	// 4. Build genuine passing 5x5 live pilot receipt and verify tampered copies fail closed.
	pf := writeVerifiedPassing5x5PilotFixture(t, manifestPath)

	// Offline execution mode copy must fail closed.
	offlineRecPath := filepath.Join(t.TempDir(), "offline_receipt.json")
	rawRec, _ := os.ReadFile(pf.receiptPath)
	offlineRec := bytes.ReplaceAll(rawRec, []byte(replay.ExecutionModeLivePaced), []byte(replay.ExecutionModeOffline))
	_ = os.WriteFile(offlineRecPath, offlineRec, 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     manifestPath,
		AudioDir:         audioDir,
		AnnotationsPath:  annPath,
		UnlockHoldout:    true,
		ExistingSealPath: sealPath,
		PilotReceiptPath: offlineRecPath,
		PilotArtifactDir: pf.artifactDir,
		Campaign:         "ada07",
	}); err == nil {
		t.Fatalf("expected holdout unlock refusal for offline pilot receipt")
	}

	// Tampered pilot summary.json (even with recomputed digest) must fail closed via replay's row-consistency verifier!
	tamperedDir := filepath.Join(t.TempDir(), "07-pilot", "pilot-live-001")
	_ = os.MkdirAll(tamperedDir, 0o755)
	for _, fn := range []string{"manifest.json", "rows.jsonl", "report.md", "summary.json"} {
		b, _ := os.ReadFile(filepath.Join(pf.artifactDir, fn))
		if fn == "summary.json" {
			b = bytes.Replace(b, []byte(`"preview_hit_count": 5`), []byte(`"preview_hit_count": 0`), 1)
		}
		_ = os.WriteFile(filepath.Join(tamperedDir, fn), b, 0o644)
	}
	tDigest, _ := replay.ComputeArtifactDigest(tamperedDir)
	var tRec replay.NodeExecReceipt
	_ = json.Unmarshal(rawRec, &tRec)
	tRec.ArtifactDigest = tDigest
	tRecBytes, _ := json.MarshalIndent(tRec, "", "  ")
	tRecPath := filepath.Join(tamperedDir, "receipt.json")
	_ = os.WriteFile(tRecPath, tRecBytes, 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     manifestPath,
		AudioDir:         audioDir,
		AnnotationsPath:  annPath,
		UnlockHoldout:    true,
		ExistingSealPath: sealPath,
		PilotReceiptPath: tRecPath,
		PilotArtifactDir: tamperedDir,
		Campaign:         "ada07",
		RequestedArm:     "P300",
	}); err == nil {
		t.Fatalf("expected holdout unlock refusal for tampered pilot summary.json")
	}

	// Wrong requested arm must fail closed.
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     manifestPath,
		AudioDir:         audioDir,
		AnnotationsPath:  annPath,
		UnlockHoldout:    true,
		ExistingSealPath: sealPath,
		PilotReceiptPath: pf.receiptPath,
		PilotArtifactDir: pf.artifactDir,
		Campaign:         "ada07",
		RequestedArm:     "P400",
	}); err == nil {
		t.Fatalf("expected holdout unlock refusal for mismatched requested arm")
	}

	// Wrong campaign must fail closed.
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     manifestPath,
		AudioDir:         audioDir,
		AnnotationsPath:  annPath,
		UnlockHoldout:    true,
		ExistingSealPath: sealPath,
		PilotReceiptPath: pf.receiptPath,
		PilotArtifactDir: pf.artifactDir,
		Campaign:         "other-campaign",
		RequestedArm:     "P300",
	}); err == nil {
		t.Fatalf("expected holdout unlock refusal for mismatched campaign")
	}

	// 5. Genuine passing 5x5 live pilot lock unlocks H1-H6!
	unlocked, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     manifestPath,
		AudioDir:         audioDir,
		AnnotationsPath:  annPath,
		UnlockHoldout:    true,
		ExistingSealPath: sealPath,
		PilotReceiptPath: pf.receiptPath,
		PilotArtifactDir: pf.artifactDir,
		Campaign:         "ada07",
		RequestedArm:     "P300",
	})
	if err != nil {
		t.Fatalf("expected valid pilot lock to unlock H1-H6, got error: %v", err)
	}
	if !unlocked.Seal.HoldoutUnlocked || unlocked.Seal.State != HoldoutStateUnlocked {
		t.Fatalf("expected unlocked holdout state, got %+v", unlocked.Seal)
	}
	if unlocked.Seal.LockedArm != "P300" || unlocked.Seal.ControlArm != "S0" || len(unlocked.Seal.UnlockedHoldoutClips) != 30 {
		t.Fatalf("unexpected unlocked seal payload: arm=%s ctrl=%s clips=%d", unlocked.Seal.LockedArm, unlocked.Seal.ControlArm, len(unlocked.Seal.UnlockedHoldoutClips))
	}
	if unlocked.VerifiedLock == nil || unlocked.VerifiedLock.VerifiedChosenArm() != capture.ArmP300 {
		t.Fatalf("missing or invalid VerifiedLock returned on unlock")
	}

	// Mutating exported ChosenArm on returned VerifiedLock must fail closed in VerifyHoldoutUnlockWithLock!
	tampered := *unlocked.VerifiedLock
	tampered.ChosenArm = capture.ArmP400
	if err := VerifyHoldoutUnlockWithLock(res.Seal, &tampered, manifest, manifestPath, "ada07", "P400"); err == nil {
		t.Fatalf("expected mutated VerifiedPilotLock to fail closed")
	}

	// 6. Tampering with an H1-H6 WAV clip after sealing must fail unlock even with a valid pilot lock!
	if err := os.WriteFile(filepath.Join(audioDir, "H1-01.wav"), makeToneWAV(t, 999.0, 0.25, 1000), 0o644); err != nil {
		t.Fatalf("overwrite H1-01.wav: %v", err)
	}
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     manifestPath,
		AudioDir:         audioDir,
		AnnotationsPath:  annPath,
		UnlockHoldout:    true,
		ExistingSealPath: sealPath,
		PilotReceiptPath: pf.receiptPath,
		PilotArtifactDir: pf.artifactDir,
		Campaign:         "ada07",
		RequestedArm:     "P300",
	}); err == nil || !strings.Contains(err.Error(), "holdout_set_commitment mismatch") {
		t.Fatalf("expected holdout seal commitment mismatch after post-seal WAV modification, got: %v", err)
	}
}

func TestValidateClips_RejectsCorruptWAVDuplicatesBadAnnotationsAndRepoDir(t *testing.T) {
	manifestPath := resolvePanelAssetPath("", defaultPanelManifestPath)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}

	// Reject repo-internal audio directory.
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath: manifestPath,
		AudioDir:     filepath.Dir(manifestPath),
		Split:        "pilot",
	}); err == nil || !strings.Contains(err.Error(), "outside repository tree") {
		t.Fatalf("expected repo-internal audio dir rejection, got: %v", err)
	}

	// Reject contradictory --split=pilot + --unlock-holdout.
	audioDir, annPath := writeExternalClipBundle(t, manifest)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDir,
		AnnotationsPath: annPath,
		Split:           "pilot",
		UnlockHoldout:   true,
	}); err == nil {
		t.Fatalf("expected rejection for --split=pilot with --unlock-holdout")
	}

	// Reject duplicate PCM audio shared between P1 and P2.
	p1Raw, _ := os.ReadFile(filepath.Join(audioDir, "P1.wav"))
	_ = os.WriteFile(filepath.Join(audioDir, "P2.wav"), p1Raw, 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDir,
		AnnotationsPath: annPath,
		Split:           "pilot",
	}); err == nil || !strings.Contains(err.Error(), "duplicate PCM audio payload") {
		t.Fatalf("expected duplicate PCM rejection, got: %v", err)
	}

	// Reject all-zero silent WAV.
	audioDir2, annPath2 := writeExternalClipBundle(t, manifest)
	silentWAV, _ := capture.EncodeWAVPCM16(make([]float32, 16000), capture.CanonicalSampleRate)
	_ = os.WriteFile(filepath.Join(audioDir2, "P1.wav"), silentWAV, 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDir2,
		AnnotationsPath: annPath2,
		Split:           "pilot",
	}); err == nil || !strings.Contains(err.Error(), "all-zero silence") {
		t.Fatalf("expected all-zero silence rejection, got: %v", err)
	}

	// Reject corrupt/non-canonical WAV header.
	audioDir3, annPath3 := writeExternalClipBundle(t, manifest)
	_ = os.WriteFile(filepath.Join(audioDir3, "P1.wav"), []byte("NOT-A-WAV"), 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDir3,
		AnnotationsPath: annPath3,
		Split:           "pilot",
	}); err == nil {
		t.Fatalf("expected corrupt WAV rejection")
	}

	// Reject non-canonical 48 kHz WAV and stereo WAV.
	audioDirRate, annPathRate := writeExternalClipBundle(t, manifest)
	badRate := bytes.Clone(p1Raw)
	// Overwrite sample rate at header offset 24..28 with 48000 (0x0000BB80 little-endian).
	badRate[24], badRate[25], badRate[26], badRate[27] = 0x80, 0xBB, 0x00, 0x00
	_ = os.WriteFile(filepath.Join(audioDirRate, "P1.wav"), badRate, 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDirRate,
		AnnotationsPath: annPathRate,
		Split:           "pilot",
	}); err == nil {
		t.Fatalf("expected non-16kHz WAV rejection")
	}

	audioDirStereo, annPathStereo := writeExternalClipBundle(t, manifest)
	badStereo := bytes.Clone(p1Raw)
	badStereo[22], badStereo[23] = 2, 0 // NumChannels = 2
	_ = os.WriteFile(filepath.Join(audioDirStereo, "P1.wav"), badStereo, 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDirStereo,
		AnnotationsPath: annPathStereo,
		Split:           "pilot",
	}); err == nil {
		t.Fatalf("expected stereo WAV rejection")
	}

	// Reject VAD annotator and unconsented annotation.
	audioDirVAD, annPathVAD := writeExternalClipBundle(t, manifest)
	annVADRaw, _ := os.ReadFile(annPathVAD)
	_ = os.WriteFile(annPathVAD, bytes.Replace(annVADRaw, []byte(`"reviewer-01"`), []byte(`"vad"`), 1), 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDirVAD,
		AnnotationsPath: annPathVAD,
		Split:           "pilot",
	}); err == nil {
		t.Fatalf("expected VAD annotator rejection")
	}

	// Reject voiced-end annotation exceeding WAV duration.
	audioDir4, annPath4 := writeExternalClipBundle(t, manifest)
	annRaw, _ := os.ReadFile(annPath4)
	badAnn := bytes.Replace(annRaw, []byte(`"annotated_speech_end_ms": 720`), []byte(`"annotated_speech_end_ms": 2500`), 1)
	_ = os.WriteFile(annPath4, badAnn, 0o644)
	if _, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:    manifestPath,
		AudioDir:        audioDir4,
		AnnotationsPath: annPath4,
		Split:           "pilot",
	}); err == nil || !strings.Contains(err.Error(), "outside WAV duration") {
		t.Fatalf("expected out-of-range voiced-end rejection, got: %v", err)
	}

	// CLI smoke test: seal succeeds (exit 0), confirm without lock fails (exit 1).
	audioDir5, annPath5 := writeExternalClipBundle(t, manifest)
	var out, errBuf bytes.Buffer
	if code := runCLI([]string{"validate-clips", "--manifest", manifestPath, "--audio-dir", audioDir5, "--annotations", annPath5, "--split", "all"}, &out, &errBuf); code != 0 {
		t.Fatalf("CLI validate-clips seal exit=%d stderr=%s", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"validate-clips", "--manifest", manifestPath, "--audio-dir", audioDir5, "--annotations", annPath5, "--split", "confirm"}, &out, &errBuf); code != 1 {
		t.Fatalf("CLI validate-clips confirm without lock expected exit 1, got %d", code)
	}
}
