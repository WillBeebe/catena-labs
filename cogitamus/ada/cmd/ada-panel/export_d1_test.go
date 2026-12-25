package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice"
)

func TestExportD1RoundTripAndHashParity(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "d1-panel")
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{
		"export-d1",
		"--out-dir", outDir,
		"--seed", "7107",
		"--rev", "7091d80",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("export-d1 exited %d: stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "listen-panel --manifest") {
		t.Fatalf("expected next-step command in stdout, got %q", stdout.String())
	}

	manifestPath := filepath.Join(outDir, "manifest.json")
	manifest, err := LoadPairPanelManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadPairPanelManifest: %v", err)
	}
	if manifest.StudyID != StudyD1 || manifest.RunID != "d1-seed7107" || len(manifest.Pairs) != RequiredPairCount {
		t.Fatalf("unexpected manifest header: study=%s run=%s pairs=%d", manifest.StudyID, manifest.RunID, len(manifest.Pairs))
	}

	sess, err := NewPairPanelSession(manifest)
	if err != nil {
		t.Fatalf("NewPairPanelSession: %v", err)
	}
	blinded := sess.BlindedPairs()
	if len(blinded) != RequiredPairCount {
		t.Fatalf("blinded pair count = %d, want %d", len(blinded), RequiredPairCount)
	}
	for _, bp := range blinded {
		if !bp.HasAudio || !bp.LoudnessMatched {
			t.Fatalf("pair %s not audio/loudness-ready: %+v", bp.PairCode, bp)
		}
	}

	// Verify exported WAV bytes match RunD1's recorded SHA-256 digests 1:1.
	res, _, err := voice.RunD1(7107, "7091d80")
	if err != nil {
		t.Fatalf("RunD1: %v", err)
	}
	wantHash := make(map[string]string, len(res.Utterances))
	for _, u := range res.Utterances {
		wantHash[u.ClipID+"/"+string(u.Mode)] = u.WAVSHA256
	}
	for _, pair := range manifest.Pairs {
		for _, check := range []struct {
			mode voice.ProsodyMode
			path string
		}{
			{voice.ModePersistent, pair.ControlWAVPath},
			{voice.ModeLookahead, pair.TreatmentWAVPath},
		} {
			raw, rErr := os.ReadFile(check.path)
			if rErr != nil {
				t.Fatalf("read %s (%s): %v", pair.CaseID, check.mode, rErr)
			}
			sum := sha256.Sum256(raw)
			got := hex.EncodeToString(sum[:])
			if want := wantHash[pair.CaseID+"/"+string(check.mode)]; got != want {
				t.Fatalf("%s/%s WAV sha256 mismatch: got %s, want %s", pair.CaseID, check.mode, got, want)
			}
		}
	}
}

func TestExportD1RejectsRepoAndSymlinkAndBadFlags(t *testing.T) {
	// Missing --out-dir -> exit 2.
	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"export-d1"}, &stdout, &stderr); code != 2 {
		t.Fatalf("missing --out-dir exit = %d, want 2", code)
	}

	// Output directory inside repository must fail before creating the directory.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	inRepo := filepath.Join(wd, "testdata-should-never-be-created-d1")
	defer os.RemoveAll(inRepo)
	if _, _, err := ExportD1ListeningPanel(D1ExportOptions{OutDir: inRepo, Seed: 7107}); err == nil {
		t.Fatal("expected in-repo out-dir to be rejected")
	}
	if _, err := os.Lstat(inRepo); !os.IsNotExist(err) {
		t.Fatalf("in-repo out-dir should not have been created (lstat err=%v)", err)
	}

	// Pre-existing wav/ symlink pointing into the repo must be rejected.
	extDir := t.TempDir()
	if err := os.Symlink(wd, filepath.Join(extDir, "wav")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if _, _, err := ExportD1ListeningPanel(D1ExportOptions{OutDir: extDir, Seed: 7107}); err == nil {
		t.Fatal("expected wav symlink pointing into repo to be rejected")
	}

	// Invalid run_id rejected.
	if _, _, err := ExportD1ListeningPanel(D1ExportOptions{OutDir: filepath.Join(t.TempDir(), "bad"), Seed: 7107, RunID: "bad run id!"}); err == nil {
		t.Fatal("expected invalid run_id to be rejected")
	}
}
