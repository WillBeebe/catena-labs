package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const defaultPanelManifestPath = "cogitamus/ada/testdata/manifest.json"

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printPanelUsage(stderr)
		return 2
	}
	switch strings.TrimSpace(args[0]) {
	case "validate-clips":
		return cmdValidateClips(args[1:], stdout, stderr)
	case "listen-panel":
		return cmdListenPanel(args[1:], stdout, stderr)
	case "export-d1":
		return cmdExportD1(args[1:], stdout, stderr)
	case "browser-import":
		return cmdBrowserImport(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		printPanelUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "ada-panel: unknown subcommand %q\n\n", args[0])
		printPanelUsage(stderr)
		return 2
	}
}

func printPanelUsage(w io.Writer) {
	fmt.Fprintln(w, "Ada Operator Evaluation Panel (Pure Go + Fari CSS, Loopback Only)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  ada-panel validate-clips --audio-dir <ext-dir> [--manifest cogitamus/ada/testdata/manifest.json] [--annotations <path>] [--split all|pilot|confirm] [--seal-out <seal.json>] [--seal <existing-seal.json>] [--unlock-holdout --pilot-receipt <receipt.json> [--pilot-dir <dir>] [--campaign ada07] [--graph <graph.json>] [--arm P300]]")
	fmt.Fprintln(w, "  ada-panel listen-panel   --manifest <panel-manifest.json> [--mode pair|b1] [--addr 127.0.0.1:8788] [--votes <votes.json>] [--out <scorecard-dir>] [--score-only]")
	fmt.Fprintln(w, "  ada-panel export-d1      --out-dir <ext-dir> [--seed 7107] [--rev <rev>] [--run-id <id>]")
	fmt.Fprintln(w, "  ada-panel browser-import [--f2-traces <f2.json>] [--ada07-traces <ada07.json>] --out <artifact-dir> [--run-id <id>] [--rev <rev>] [--model-id <id>] [--voice-hash <hash>]")
}

func cmdValidateClips(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate-clips", flag.ContinueOnError)
	fs.SetOutput(stderr)

	manifestPath := fs.String("manifest", defaultPanelManifestPath, "Path to canonical Ada 07 manifest.json")
	graphPath := fs.String("graph", "", "Optional path to canonical graph.json for pin verification")
	audioDir := fs.String("audio-dir", "", "Path to external private WAV clip directory (outside repo)")
	annPath := fs.String("annotations", "", "Path to independent voiced-end annotations.json (defaults to <audio-dir>/annotations.json)")
	split := fs.String("split", "all", "Split to validate: all (validates P1-P5 & seals H1-H6), pilot, or confirm (unlocks H1-H6)")
	unlock := fs.Bool("unlock-holdout", false, "Unlock H1-H6 confirmation holdout (requires verified passing 5x5 live 07-pilot lock)")
	existingSeal := fs.String("seal", "", "Existing holdout seal JSON to verify H1-H6 integrity against before unlock")
	sealOut := fs.String("seal-out", "", "Optional output path for redacted holdout seal JSON")
	pilotReceipt := fs.String("pilot-receipt", "", "Path to passing 5x5 live 07-pilot NodeExecReceipt JSON")
	pilotDir := fs.String("pilot-dir", "", "Optional path to passing 07-pilot artifact directory")
	campaign := fs.String("campaign", "ada07", "Expected campaign name for pilot lock verification")
	reqArm := fs.String("arm", "", "Optional requested candidate arm (must match verified pilot chosen_arm)")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	res, err := ValidateAndSealClips(ClipValidateOptions{
		ManifestPath:     resolvePanelAssetPath(*manifestPath, defaultPanelManifestPath),
		GraphPath:        strings.TrimSpace(*graphPath),
		AudioDir:         strings.TrimSpace(*audioDir),
		AnnotationsPath:  strings.TrimSpace(*annPath),
		Split:            strings.TrimSpace(*split),
		UnlockHoldout:    *unlock,
		ExistingSealPath: strings.TrimSpace(*existingSeal),
		SealOutPath:      strings.TrimSpace(*sealOut),
		PilotReceiptPath: strings.TrimSpace(*pilotReceipt),
		PilotArtifactDir: strings.TrimSpace(*pilotDir),
		Campaign:         strings.TrimSpace(*campaign),
		RequestedArm:     strings.TrimSpace(*reqArm),
	})
	if err != nil {
		fmt.Fprintf(stderr, "validate-clips failed: %v\n", err)
		return 1
	}
	raw, err := json.MarshalIndent(res.Seal, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "validate-clips marshal: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, string(raw))
	return 0
}

func cmdListenPanel(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("listen-panel", flag.ContinueOnError)
	fs.SetOutput(stderr)

	manifestPath := fs.String("manifest", "", "Path to pairwise (B4/D1/D2/D4) or B1 panel manifest JSON")
	mode := fs.String("mode", "auto", "Panel mode: auto | pair | b1")
	addr := fs.String("addr", "127.0.0.1:8788", "Loopback bind address (non-loopback refused)")
	votesPath := fs.String("votes", "", "Optional JSON file of pre-recorded blinded votes/annotations to ingest")
	outDir := fs.String("out", "", "Output directory for ValidateRedacted-verified scorecard and report")
	scoreOnly := fs.Bool("score-only", false, "Ingest --votes and write scorecard without starting HTTP server")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*manifestPath) == "" {
		fmt.Fprintln(stderr, "listen-panel: --manifest is required")
		return 2
	}

	resolvedMode, err := detectPanelMode(*manifestPath, *mode)
	if err != nil {
		fmt.Fprintf(stderr, "listen-panel: %v\n", err)
		return 1
	}

	var cfg PanelServerConfig
	cfg.OutDir = strings.TrimSpace(*outDir)

	if resolvedMode == "b1" {
		m, err := LoadB1PanelManifest(*manifestPath)
		if err != nil {
			fmt.Fprintf(stderr, "listen-panel: %v\n", err)
			return 1
		}
		sess, err := NewB1PanelSession(m)
		if err != nil {
			fmt.Fprintf(stderr, "listen-panel: %v\n", err)
			return 1
		}
		if vp := strings.TrimSpace(*votesPath); vp != "" {
			if err := ingestB1AnnotationsFile(sess, vp); err != nil {
				fmt.Fprintf(stderr, "listen-panel: %v\n", err)
				return 1
			}
		}
		cfg.B1Session = sess
	} else {
		m, err := LoadPairPanelManifest(*manifestPath)
		if err != nil {
			fmt.Fprintf(stderr, "listen-panel: %v\n", err)
			return 1
		}
		sess, err := NewPairPanelSession(m)
		if err != nil {
			fmt.Fprintf(stderr, "listen-panel: %v\n", err)
			return 1
		}
		if vp := strings.TrimSpace(*votesPath); vp != "" {
			if err := ingestPairVotesFile(sess, vp); err != nil {
				fmt.Fprintf(stderr, "listen-panel: %v\n", err)
				return 1
			}
		}
		cfg.PairSession = sess
	}

	if *scoreOnly {
		if cfg.OutDir == "" {
			fmt.Fprintln(stderr, "listen-panel: --out is required with --score-only")
			return 2
		}
		var outObj any
		if cfg.PairSession != nil {
			sc, err := cfg.PairSession.WriteScorecardDir(cfg.OutDir)
			if err != nil {
				fmt.Fprintf(stderr, "listen-panel: %v\n", err)
				return 1
			}
			outObj = sc
		} else {
			sc, err := cfg.B1Session.WriteScorecardDir(cfg.OutDir)
			if err != nil {
				fmt.Fprintf(stderr, "listen-panel: %v\n", err)
				return 1
			}
			outObj = sc
		}
		raw, _ := json.MarshalIndent(outObj, "", "  ")
		_, _ = fmt.Fprintln(stdout, string(raw))
		return 0
	}

	ln, err := ListenLoopback(*addr)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	handler, err := NewPanelHandler(cfg)
	if err != nil {
		_ = ln.Close()
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	fmt.Fprintf(stdout, "ada-panel listening on http://%s (loopback only)\n", ln.Addr().String())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(stderr, "listen-panel server error: %v\n", err)
		return 1
	}
	return 0
}

func cmdBrowserImport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("browser-import", flag.ContinueOnError)
	fs.SetOutput(stderr)

	f2Path := fs.String("f2-traces", "", "Path to redacted F2 browser startup timing traces JSON/JSONL")
	ada07Path := fs.String("ada07-traces", "", "Path to redacted Ada 07 10-turn browser timing traces JSON/JSONL")
	outDir := fs.String("out", "", "Output directory for summary.json, report.md, manifest.json, and rows.jsonl")
	runID := fs.String("run-id", "", "Optional opaque run ID override")
	rev := fs.String("rev", "", "Optional code revision override")
	modelID := fs.String("model-id", "", "Optional model ID override")
	voiceHash := fs.String("voice-hash", "", "Optional voice build hash override")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	sum, err := RunBrowserImport(BrowserImportOptions{
		F2TracesPath:    strings.TrimSpace(*f2Path),
		Ada07TracesPath: strings.TrimSpace(*ada07Path),
		OutDir:          strings.TrimSpace(*outDir),
		RunID:           strings.TrimSpace(*runID),
		CodeRevision:    strings.TrimSpace(*rev),
		ModelID:         strings.TrimSpace(*modelID),
		VoiceHash:       strings.TrimSpace(*voiceHash),
	})
	if err != nil {
		fmt.Fprintf(stderr, "browser-import failed: %v\n", err)
		return 1
	}
	raw, err := json.MarshalIndent(sum, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "browser-import marshal: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, string(raw))
	return 0
}

func detectPanelMode(manifestPath, mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "pair":
		return "pair", nil
	case "b1":
		return "b1", nil
	case "", "auto":
		raw, err := os.ReadFile(strings.TrimSpace(manifestPath))
		if err != nil {
			return "", err
		}
		var probe struct {
			SchemaVersion string `json:"schema_version"`
			StudyID       string `json:"study_id"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			return "", fmt.Errorf("detect panel mode: %w", err)
		}
		if probe.SchemaVersion == B1PanelManifestSchemaVersion || strings.EqualFold(strings.TrimSpace(probe.StudyID), StudyB1) {
			return "b1", nil
		}
		return "pair", nil
	default:
		return "", fmt.Errorf("invalid --mode %q (want auto, pair, or b1)", mode)
	}
}

func ingestPairVotesFile(sess *PairPanelSession, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var votes []PairVoteInput
	if err := decodeStrictJSON(strings.NewReader(string(raw)), &votes); err != nil {
		return fmt.Errorf("parse votes file: %w", err)
	}
	for i, v := range votes {
		if err := sess.SubmitVote(v); err != nil {
			return fmt.Errorf("votes[%d]: %w", i, err)
		}
	}
	return nil
}

func ingestB1AnnotationsFile(sess *B1PanelSession, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var anns []B1AnnotationInput
	if err := decodeStrictJSON(strings.NewReader(string(raw)), &anns); err != nil {
		return fmt.Errorf("parse b1 annotations file: %w", err)
	}
	for i, a := range anns {
		if err := sess.SubmitAnnotation(a); err != nil {
			return fmt.Errorf("annotations[%d]: %w", i, err)
		}
	}
	return nil
}

func resolvePanelAssetPath(requested, defaultRel string) string {
	trimmed := strings.TrimSpace(requested)
	if trimmed != "" && trimmed != defaultRel {
		return trimmed
	}
	adaRel := strings.TrimPrefix(defaultRel, "cogitamus/ada/")
	candidates := []string{
		defaultRel,
		adaRel,
		filepath.Join("..", "..", adaRel),
		filepath.Join("catena-labs", defaultRel),
	}
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for i := 0; i < 8; i++ {
			candidates = append(candidates,
				filepath.Join(dir, defaultRel),
				filepath.Join(dir, adaRel),
			)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		candidates = append(candidates, filepath.Join(filepath.Dir(file), "..", "..", adaRel))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return defaultRel
}
