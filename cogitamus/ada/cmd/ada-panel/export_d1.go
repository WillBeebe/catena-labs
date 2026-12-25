package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice"
)

const d1ExportModelID = "ada-voice-64spec-v1"

// D1ExportOptions controls deterministic export of D1 blind-listening WAV pairs
// and a matching PairPanelManifest outside the repository tree.
type D1ExportOptions struct {
	OutDir       string
	Seed         int64
	CodeRevision string
	RunID        string
}

func cmdExportD1(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("export-d1", flag.ContinueOnError)
	fs.SetOutput(stderr)

	outDir := fs.String("out-dir", "", "External output directory (outside repo) for wav/ and manifest.json")
	seed := fs.Int64("seed", 7107, "Deterministic D1 corpus seed")
	rev := fs.String("rev", "local-dev", "Code revision tag recorded in manifest.json")
	runID := fs.String("run-id", "", "Opaque run ID (defaults to d1-seed<seed>)")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*outDir) == "" {
		fmt.Fprintln(stderr, "export-d1: --out-dir is required (external directory outside repo)")
		return 2
	}

	manifestPath, manifest, err := ExportD1ListeningPanel(D1ExportOptions{
		OutDir:       *outDir,
		Seed:         *seed,
		CodeRevision: *rev,
		RunID:        *runID,
	})
	if err != nil {
		fmt.Fprintf(stderr, "export-d1: %v\n", err)
		return 1
	}

	baseDir := filepath.Dir(manifestPath)
	fmt.Fprintf(stdout, "Exported %d D1 blind-listening pairs (%d WAV files) to %s (run_id=%s, seed=%d)\n",
		len(manifest.Pairs), len(manifest.Pairs)*2, baseDir, manifest.RunID, manifest.Seed)
	fmt.Fprintf(stdout, "Manifest: %s\n", manifestPath)
	fmt.Fprintf(stdout, "Next: ada-panel listen-panel --manifest %s --mode pair --votes %s --out %s\n",
		manifestPath, filepath.Join(baseDir, "votes.json"), filepath.Join(baseDir, "scorecard"))
	return 0
}

// ExportD1ListeningPanel writes the 24 D1 persistent-vs-lookahead WAV pairs into
// <outDir>/wav/ and a validated PairPanelManifest at <outDir>/manifest.json.
func ExportD1ListeningPanel(opts D1ExportOptions) (string, PairPanelManifest, error) {
	trimmedOut := strings.TrimSpace(opts.OutDir)
	if trimmedOut == "" {
		return "", PairPanelManifest{}, errors.New("out-dir is required")
	}

	runID := strings.TrimSpace(opts.RunID)
	if runID == "" {
		runID = fmt.Sprintf("d1-seed%d", opts.Seed)
	}
	if err := validateOpaqueSlug("run_id", runID); err != nil {
		return "", PairPanelManifest{}, err
	}

	rev := strings.TrimSpace(opts.CodeRevision)
	if rev == "" {
		rev = "local-dev"
	}

	absOut, err := filepath.Abs(trimmedOut)
	if err != nil {
		return "", PairPanelManifest{}, fmt.Errorf("resolve out-dir: %w", err)
	}
	if err := ensureExternalTargetBeforeCreate(absOut); err != nil {
		return "", PairPanelManifest{}, err
	}

	wavDir := filepath.Join(absOut, "wav")
	if err := os.MkdirAll(wavDir, 0o700); err != nil {
		return "", PairPanelManifest{}, fmt.Errorf("create wav directory: %w", err)
	}
	if err := ensureExternalAudioDir(absOut); err != nil {
		return "", PairPanelManifest{}, err
	}
	if err := ensureExternalAudioDir(wavDir); err != nil {
		return "", PairPanelManifest{}, err
	}
	if resolved, rErr := filepath.EvalSymlinks(absOut); rErr == nil {
		absOut = resolved
		wavDir = filepath.Join(absOut, "wav")
	}

	rendered, err := voice.RenderD1ListeningPairs(opts.Seed)
	if err != nil {
		return "", PairPanelManifest{}, err
	}

	ctrlArm, treatArm := defaultStudyArms(StudyD1)
	items := make([]PairInputItem, 0, len(rendered))
	for _, p := range rendered {
		ctrlPath := filepath.Join(wavDir, p.ClipID+"_control.wav")
		treatPath := filepath.Join(wavDir, p.ClipID+"_treatment.wav")
		if err := writeNoSymlinkFile(ctrlPath, p.ControlWAV, 0o600); err != nil {
			return "", PairPanelManifest{}, fmt.Errorf("write %s control WAV: %w", p.ClipID, err)
		}
		if err := writeNoSymlinkFile(treatPath, p.TreatmentWAV, 0o600); err != nil {
			return "", PairPanelManifest{}, fmt.Errorf("write %s treatment WAV: %w", p.ClipID, err)
		}
		items = append(items, PairInputItem{
			CaseID:           p.ClipID,
			SourceCluster:    p.SourceCluster,
			Category:         string(p.Category),
			ContextCue:       fmt.Sprintf("category=%s pause=%.0fms", p.Category, p.PauseMS),
			ControlWAVPath:   ctrlPath,
			TreatmentWAVPath: treatPath,
		})
	}

	manifest := PairPanelManifest{
		SchemaVersion:      PairPanelManifestSchemaVersion,
		StudyID:            StudyD1,
		RunID:              runID,
		Seed:               opts.Seed,
		CodeRevision:       rev,
		ModelID:            d1ExportModelID,
		VoiceHash:          voice.VoiceBuildHash(),
		ControlArm:         ctrlArm,
		TreatmentArm:       treatArm,
		RequiredListeners:  RequiredListenerCount,
		TargetLoudnessDBFS: voice.TargetLoudnessDBFS,
		Pairs:              items,
	}

	if _, err := NewPairPanelSession(manifest); err != nil {
		return "", PairPanelManifest{}, fmt.Errorf("validate exported manifest: %w", err)
	}

	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", PairPanelManifest{}, fmt.Errorf("encode manifest: %w", err)
	}
	raw = append(raw, '\n')

	manifestPath := filepath.Join(absOut, "manifest.json")
	if err := writeNoSymlinkFile(manifestPath, raw, 0o600); err != nil {
		return "", PairPanelManifest{}, fmt.Errorf("write manifest: %w", err)
	}
	if _, err := LoadPairPanelManifest(manifestPath); err != nil {
		return "", PairPanelManifest{}, fmt.Errorf("reload manifest: %w", err)
	}
	return manifestPath, manifest, nil
}

func ensureExternalTargetBeforeCreate(absPath string) error {
	cur := absPath
	for {
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				resolved, rErr := filepath.EvalSymlinks(cur)
				if rErr != nil {
					return fmt.Errorf("resolve symlink %q: %w", cur, rErr)
				}
				return ensureExternalAudioDir(resolved)
			}
			if !info.IsDir() {
				return fmt.Errorf("output path %q exists and is not a directory", cur)
			}
			return ensureExternalAudioDir(cur)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect output path %q: %w", cur, err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fmt.Errorf("output path %q has no existing ancestor directory", absPath)
		}
		cur = parent
	}
}

func writeNoSymlinkFile(path string, data []byte, perm os.FileMode) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlink %q", path)
		}
		if info.IsDir() {
			return fmt.Errorf("refusing to overwrite directory %q", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.WriteFile(path, data, perm)
}
