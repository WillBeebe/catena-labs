package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	adacap "github.com/WillBeebe/ada-conversation/capture"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func flagWasSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// cmdExecNode executes one typed graph node study for Ada Tatrix and emits a
// redacted, SHA-256-pinned NodeExecReceipt.
func cmdExecNode(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("exec-node", flag.ContinueOnError)
	fs.SetOutput(stderr)

	requestPath := fs.String("request", "", "optional path to typed NodeExecRequest JSON file")
	nodeID := fs.String("node", "", "graph node ID (e.g. F1, F2, 07-offline, 07-pilot, 07, A1..E4)")
	opID := fs.String("operation", "", "Tatrix operation ID")
	campaign := fs.String("campaign", "ada07", "campaign name")
	attempt := fs.Int("attempt", 1, "1-based attempt number")
	graphPath := fs.String("graph", defaultGraphPath, "path to Ada 07 graph.json")
	manifestPath := fs.String("manifest", defaultManifestPath, "path to Ada 07 manifest.json")
	seed := fs.Int64("seed", 7107, "deterministic base seed")
	codeRev := fs.String("rev", "", "code revision tag (defaults to current git HEAD)")
	candidatePin := fs.String("candidate-pin", "", "optional candidate digest pin")
	lockedArm := fs.String("locked-arm", "", "locked passing arm from 07-pilot for node 07")
	pilotReceipt := fs.String("pilot-receipt", "", "path to verified passing 07-pilot NodeExecReceipt JSON (required for live node 07)")
	pilotDir := fs.String("pilot-dir", "", "optional path to verified 07-pilot artifact directory")
	outRoot := fs.String("out", "", "optional artifact output directory root (<out>/<node>/<run-id>/)")
	runID := fs.String("run-id", "run-exec", "run directory leaf name under <out>/<node>/")
	receiptOut := fs.String("receipt-out", "", "optional output file path for NodeExecReceipt JSON")
	hookEvidence := fs.String("hook-evidence", "", "optional TrackHookEvidenceBundle JSON file")
	bootstrapDraws := fs.Int("bootstrap-draws", 0, "bootstrap draws override (default 10000)")
	live := fs.Bool("live", false, "enable strict live 20 ms paced replay (forbids synthetic fallback)")
	backendURL := fs.String("backend-url", "", "live ada-server/ada-relay base URL")
	tokenEnv := fs.String("token-env", replay.DefaultLiveTokenEnv, "env var holding Bearer token for live replay")
	paced := fs.Bool("paced", false, "enable real-time 20 ms paced schedule (defaults true when --live)")
	audioDir := fs.String("audio-dir", "", "directory of complete consented 16 kHz mono WAVs")
	annotations := fs.String("annotations", "", "path to independent speech-end annotations JSON")
	allowNonLoopback := fs.Bool("allow-non-loopback", false, "explicitly permit non-loopback --backend-url")
	jsonOut := fs.Bool("json", false, "emit typed NodeExecReceipt JSON to stdout")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	var req replay.NodeExecRequest
	if strings.TrimSpace(*requestPath) != "" {
		raw, err := os.ReadFile(strings.TrimSpace(*requestPath))
		if err != nil {
			fmt.Fprintf(stderr, "exec-node: read request: %v\n", err)
			return 2
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			fmt.Fprintf(stderr, "exec-node: parse request JSON: %v\n", err)
			return 2
		}
		if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			fmt.Fprintln(stderr, "exec-node: parse request JSON: trailing data after JSON")
			return 2
		}
	}

	// Merge CLI flags onto loaded request (explicit flags take precedence).
	if req.SchemaVersion == "" {
		req.SchemaVersion = replay.NodeExecSchemaVersion
	}
	if flagWasSet(fs, "node") || req.NodeID == "" {
		req.NodeID = strings.TrimSpace(*nodeID)
	}
	if flagWasSet(fs, "operation") {
		req.OperationID = strings.TrimSpace(*opID)
	}
	if flagWasSet(fs, "campaign") || req.Campaign == "" {
		req.Campaign = strings.TrimSpace(*campaign)
	}
	if flagWasSet(fs, "attempt") || req.Attempt <= 0 {
		req.Attempt = *attempt
	}
	if flagWasSet(fs, "graph") || req.GraphPath == "" {
		req.GraphPath = *graphPath
	}
	if flagWasSet(fs, "manifest") || req.ManifestPath == "" {
		req.ManifestPath = *manifestPath
	}
	if flagWasSet(fs, "seed") || req.Seed == 0 {
		req.Seed = *seed
	}
	if flagWasSet(fs, "rev") {
		req.CodeRevision = strings.TrimSpace(*codeRev)
	}
	if flagWasSet(fs, "candidate-pin") {
		req.CandidatePin = strings.TrimSpace(*candidatePin)
	}
	if flagWasSet(fs, "locked-arm") {
		req.LockedArm = strings.TrimSpace(*lockedArm)
	}
	if flagWasSet(fs, "pilot-receipt") {
		req.PilotReceiptPath = strings.TrimSpace(*pilotReceipt)
	}
	if flagWasSet(fs, "pilot-dir") {
		req.PilotArtifactDir = strings.TrimSpace(*pilotDir)
	}
	if flagWasSet(fs, "out") {
		req.OutDir = strings.TrimSpace(*outRoot)
	}
	if flagWasSet(fs, "run-id") || req.RunID == "" {
		req.RunID = strings.TrimSpace(*runID)
	}
	if flagWasSet(fs, "hook-evidence") {
		req.HookEvidencePath = strings.TrimSpace(*hookEvidence)
	}
	if flagWasSet(fs, "bootstrap-draws") {
		req.BootstrapDraws = *bootstrapDraws
	}
	if flagWasSet(fs, "live") {
		req.Live.Enabled = *live
	}
	if flagWasSet(fs, "backend-url") {
		req.Live.BackendURL = strings.TrimSpace(*backendURL)
	}
	if flagWasSet(fs, "token-env") || req.Live.TokenEnv == "" {
		req.Live.TokenEnv = strings.TrimSpace(*tokenEnv)
	}
	if flagWasSet(fs, "audio-dir") {
		req.Live.AudioDir = strings.TrimSpace(*audioDir)
	}
	if flagWasSet(fs, "annotations") {
		req.Live.AnnotationsPath = strings.TrimSpace(*annotations)
	}
	if flagWasSet(fs, "allow-non-loopback") {
		req.Live.AllowNonLoopback = *allowNonLoopback
	}

	if flagWasSet(fs, "paced") {
		req.Live.Paced = *paced
	} else if req.Live.Enabled && !req.Live.Paced && strings.TrimSpace(*requestPath) == "" {
		// Default --paced=true when --live is passed on CLI without explicit --paced=false.
		req.Live.Paced = true
	}

	if req.ExecutionMode == "" {
		if req.Live.Enabled || strings.TrimSpace(req.Live.BackendURL) != "" {
			req.ExecutionMode = replay.ExecutionModeLivePaced
		} else {
			req.ExecutionMode = replay.ExecutionModeOffline
		}
	}

	resolvedGraph := resolveGraphPath(req.GraphPath)
	resolvedManifest := resolveManifestPath(req.ManifestPath)
	req.GraphPath = resolvedGraph
	req.ManifestPath = resolvedManifest

	if err := replay.LoadAndAttachPilotReceipt(&req); err != nil {
		fmt.Fprintf(stderr, "exec-node: %v\n", err)
		return 2
	}

	graph, err := replay.LoadGraphManifest(resolvedGraph)
	if err != nil {
		fmt.Fprintf(stderr, "exec-node: load graph: %v\n", err)
		return 1
	}
	node, err := replay.ValidateNodeExecRequest(req, &graph)
	if err != nil {
		fmt.Fprintf(stderr, "exec-node: %v\n", err)
		return 2
	}

	graphPin, err := replay.ComputeFileSHA256(resolvedGraph)
	if err != nil {
		fmt.Fprintf(stderr, "exec-node: hash graph: %v\n", err)
		return 1
	}
	manifestPin, err := replay.ComputeFileSHA256(resolvedManifest)
	if err != nil {
		fmt.Fprintf(stderr, "exec-node: hash manifest: %v\n", err)
		return 1
	}
	adaRoot := filepath.Clean(filepath.Join(filepath.Dir(resolvedGraph), ".."))
	policyPin := replay.ComputeNodePolicyPin(adaRoot, node)

	hookEv, err := replay.LoadTrackHookEvidence(req.HookEvidencePath)
	if err != nil {
		fmt.Fprintf(stderr, "exec-node: %v\n", err)
		return 2
	}
	hookStatuses, hooksAllPassed, hooksAnyFailed, hookPending := replay.EvaluateTrackHooks(node.ID, hookEv)

	browserVerified := false
	for _, hs := range hookStatuses {
		if hs.HookID == "07-browser-10-turn" && hs.Status == replay.HookStatusPassed {
			browserVerified = true
		}
	}

	rev := resolveCodeRevision(req.CodeRevision, resolvedManifest)
	art, err := executeNodeStudy(node, req, resolvedManifest, rev, browserVerified)
	if err != nil {
		fmt.Fprintf(stderr, "exec-node %s failed: %v\n", node.ID, err)
		return 1
	}
	stampArtifactRevision(&art, rev)

	artifactDigest := ""
	artifactRelDir := ""
	var artifactDir string
	if strings.TrimSpace(req.OutDir) != "" {
		leafRun := req.RunID
		if leafRun == "" {
			leafRun = fmt.Sprintf("attempt-%d", req.Attempt)
		}
		artifactDir = filepath.Join(req.OutDir, node.ID, leafRun)
		artifactRelDir = filepath.ToSlash(filepath.Join(node.ID, leafRun))
		if err := replay.WriteArtifactDir(artifactDir, art); err != nil {
			fmt.Fprintf(stderr, "exec-node %s write artifact failed: %v\n", node.ID, err)
			return 1
		}
		if _, err := replay.ReadArtifactDir(artifactDir); err != nil {
			fmt.Fprintf(stderr, "exec-node %s artifact verification failed: %v\n", node.ID, err)
			return 1
		}
		artifactDigest, err = replay.ComputeArtifactDigest(artifactDir)
		if err != nil {
			fmt.Fprintf(stderr, "exec-node %s digest artifact failed: %v\n", node.ID, err)
			return 1
		}
	}

	receipt, err := replay.BuildNodeExecReceipt(
		req, node, art, graphPin, manifestPin, policyPin,
		artifactDigest, artifactRelDir,
		hookStatuses, hooksAllPassed, hooksAnyFailed, hookPending,
	)
	if err != nil {
		fmt.Fprintf(stderr, "exec-node %s build receipt failed: %v\n", node.ID, err)
		return 1
	}

	receiptBytes, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "exec-node %s marshal receipt failed: %v\n", node.ID, err)
		return 1
	}
	receiptBytes = append(receiptBytes, '\n')

	if artifactDir != "" {
		if err := os.WriteFile(filepath.Join(artifactDir, "receipt.json"), receiptBytes, 0o644); err != nil {
			fmt.Fprintf(stderr, "exec-node %s write receipt.json failed: %v\n", node.ID, err)
			return 1
		}
	}
	if strings.TrimSpace(*receiptOut) != "" {
		if err := os.MkdirAll(filepath.Dir(*receiptOut), 0o755); err != nil {
			fmt.Fprintf(stderr, "exec-node %s create receipt dir failed: %v\n", node.ID, err)
			return 1
		}
		if err := os.WriteFile(*receiptOut, receiptBytes, 0o644); err != nil {
			fmt.Fprintf(stderr, "exec-node %s write --receipt-out failed: %v\n", node.ID, err)
			return 1
		}
	}

	if *jsonOut {
		_, _ = stdout.Write(receiptBytes)
	} else {
		fmt.Fprintf(stdout, "Tatrix Node Execution (%s · op=%s · mode=%s)\n", receipt.NodeID, receipt.OperationID, receipt.ExecutionMode)
		fmt.Fprintf(stdout, "  Run finished:   %t\n", receipt.RunFinished)
		fmt.Fprintf(stdout, "  Decision:       %s (interface_ok=%t)\n", receipt.Decision, receipt.InterfaceOK)
		if receipt.ChosenArm != "" {
			fmt.Fprintf(stdout, "  Chosen arm:     %s\n", receipt.ChosenArm)
		}
		if receipt.VerifiedFallback != "" {
			fmt.Fprintf(stdout, "  Fallback:       %s\n", receipt.VerifiedFallback)
		}
		fmt.Fprintf(stdout, "  Code revision:  %s\n", receipt.CodeRevision)
		fmt.Fprintf(stdout, "  Graph pin:      %s\n", receipt.GraphPin)
		fmt.Fprintf(stdout, "  Policy pin:     %s\n", receipt.PolicyPin)
		if receipt.ArtifactDigest != "" {
			fmt.Fprintf(stdout, "  Artifact hash:  %s\n", receipt.ArtifactDigest)
		}
		fmt.Fprintf(stdout, "  Rows:           %d (sensitivity reruns: %d)\n", receipt.RowCount, receipt.SensitivityRerunCount)
		if len(receipt.TrackHooks) > 0 {
			fmt.Fprintf(stdout, "  Track hooks (%d):\n", len(receipt.TrackHooks))
			for _, h := range receipt.TrackHooks {
				fmt.Fprintf(stdout, "    - [%s] %s (%s): %s\n", strings.ToUpper(h.Status), h.HookID, h.Category, h.Detail)
			}
		}
	}
	return 0
}

func executeNodeStudy(
	node replay.GraphNode,
	req replay.NodeExecRequest,
	resolvedManifest string,
	rev string,
	browserVerified bool,
) (replay.ExperimentArtifact, error) {
	switch node.ID {
	case "07-pilot":
		art, _, err := replay.RunPilotWithOptions(replay.PilotOptions{
			ManifestPath:            resolvedManifest,
			Arms:                    capture.AllArms,
			Seed:                    req.Seed,
			Paced:                   req.Live.Paced,
			AudioDir:                req.Live.AudioDir,
			AnnotationsPath:         req.Live.AnnotationsPath,
			CodeRevision:            rev,
			BootstrapDraws:          req.BootstrapDraws,
			Live:                    req.Live.Enabled,
			BackendURL:              req.Live.BackendURL,
			TokenEnv:                req.Live.TokenEnv,
			AllowNonLoopback:        req.Live.AllowNonLoopback,
			BrowserHardwareVerified: browserVerified,
		})
		return art, err
	case "07":
		lockedRaw := strings.TrimSpace(req.LockedArm)
		if lockedRaw == "" {
			for _, pc := range req.ParentContracts {
				if strings.TrimSpace(pc.ParentID) == "07-pilot" && strings.TrimSpace(pc.Candidate) != "" {
					lockedRaw = pc.Candidate
					break
				}
			}
		}
		locked := capture.Arm(strings.ToUpper(strings.TrimSpace(lockedRaw)))
		if !adacap.ValidArm(adacap.Arm(locked)) || locked == capture.ArmS0 {
			return replay.ExperimentArtifact{}, fmt.Errorf("invalid locked arm %q for node 07", locked)
		}
		confirmSeed := req.Seed
		if confirmSeed == 7107 {
			confirmSeed = 7108
		}
		var pilotPC *replay.ParentContractInput
		for i := range req.ParentContracts {
			if strings.TrimSpace(req.ParentContracts[i].ParentID) == "07-pilot" {
				cp := req.ParentContracts[i]
				pilotPC = &cp
				break
			}
		}
		pilotDir := strings.TrimSpace(req.PilotArtifactDir)
		pilotReceipt := strings.TrimSpace(req.PilotReceiptPath)
		if pilotPC != nil {
			if pilotDir == "" {
				pilotDir = strings.TrimSpace(pilotPC.ArtifactDir)
			}
			if pilotReceipt == "" {
				pilotReceipt = strings.TrimSpace(pilotPC.PilotReceiptPath)
			}
		}
		var verifiedPilot *replay.VerifiedPilotLock
		confirmCandidate := locked
		confirmCampaign := req.Campaign
		if req.Live.Enabled {
			vl, vlErr := replay.VerifyNode07LivePilotLock(req, pilotPC, pilotReceipt, pilotDir)
			if vlErr != nil {
				return replay.ExperimentArtifact{}, vlErr
			}
			verifiedPilot = &vl
			confirmCandidate = vl.VerifiedChosenArm()
			confirmCampaign = vl.VerifiedCampaign()
		}
		art, _, err := replay.RunConfirmWithOptions(replay.ConfirmOptions{
			ManifestPath:            resolvedManifest,
			Control:                 capture.ArmS0,
			Candidate:               confirmCandidate,
			Seed:                    confirmSeed,
			Paced:                   req.Live.Paced,
			AudioDir:                req.Live.AudioDir,
			AnnotationsPath:         req.Live.AnnotationsPath,
			CodeRevision:            rev,
			BootstrapDraws:          req.BootstrapDraws,
			Live:                    req.Live.Enabled,
			BackendURL:              req.Live.BackendURL,
			TokenEnv:                req.Live.TokenEnv,
			AllowNonLoopback:        req.Live.AllowNonLoopback,
			BrowserHardwareVerified: browserVerified,
			PilotReceiptPath:        pilotReceipt,
			PilotArtifactDir:        pilotDir,
			PilotSearchRoots:        []string{req.OutDir},
			Campaign:                confirmCampaign,
			GraphPath:               req.GraphPath,
			VerifiedPilot:           verifiedPilot,
		})
		return art, err
	default:
		locked := capture.Arm(strings.ToUpper(strings.TrimSpace(req.LockedArm)))
		if locked == "" {
			locked = capture.ArmP300
		}
		art, _, err := runSingleStudy(node.ID, resolvedManifest, req.Seed, rev, locked)
		return art, err
	}
}

// cmdFoundation runs the full Ada 07 foundation protocol end-to-end:
// Stage 0 offline -> 5x5 pilot -> lock -> 30-cluster 15 AB + 15 BA confirm -> 10,000 bootstrap draws.
func cmdFoundation(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("foundation", flag.ContinueOnError)
	fs.SetOutput(stderr)

	manifestPath := fs.String("manifest", defaultManifestPath, "path to Ada 07 manifest.json")
	seed := fs.Int64("seed", 7107, "deterministic pilot seed")
	confirmSeed := fs.Int64("confirm-seed", 7108, "deterministic confirm seed")
	codeRev := fs.String("rev", "", "code revision tag (defaults to current git HEAD)")
	skipOffline := fs.Bool("skip-offline", false, "skip Stage 0 offline sweep")
	bootstrapDraws := fs.Int("bootstrap-draws", replay.DefaultBootstrapDraws, "cluster-paired bootstrap draws")
	live := fs.Bool("live", false, "enable strict live 20 ms paced replay (forbids synthetic fallback)")
	backendURL := fs.String("backend-url", "", "live ada-server/ada-relay base URL")
	tokenEnv := fs.String("token-env", replay.DefaultLiveTokenEnv, "env var holding Bearer token for live replay")
	paced := fs.Bool("paced", false, "enable real-time 20 ms paced schedule (defaults true when --live)")
	audioDir := fs.String("audio-dir", "", "directory of complete consented 16 kHz mono WAVs")
	annotations := fs.String("annotations", "", "path to independent speech-end annotations JSON")
	allowNonLoopback := fs.Bool("allow-non-loopback", false, "explicitly permit non-loopback --backend-url")
	outDir := fs.String("out", "", "optional output root directory")
	jsonOut := fs.Bool("json", false, "emit FoundationProtocolResult JSON to stdout")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	effPaced := *paced
	if *live && !flagWasSet(fs, "paced") {
		effPaced = true
	}
	if *live && !effPaced {
		fmt.Fprintln(stderr, "foundation: --live requires --paced=true")
		return 2
	}
	if !*live && strings.TrimSpace(*backendURL) != "" {
		fmt.Fprintln(stderr, "foundation: --backend-url requires --live=true")
		return 2
	}

	resolvedManifest := resolveManifestPath(*manifestPath)
	rev := resolveCodeRevision(*codeRev, resolvedManifest)
	res, err := replay.RunFoundationProtocol(replay.FoundationProtocolOptions{
		ManifestPath:     resolvedManifest,
		Seed:             *seed,
		ConfirmSeed:      *confirmSeed,
		Paced:            effPaced,
		SkipOffline:      *skipOffline,
		OutDir:           *outDir,
		AudioDir:         *audioDir,
		AnnotationsPath:  *annotations,
		CodeRevision:     rev,
		BootstrapDraws:   *bootstrapDraws,
		Live:             *live,
		BackendURL:       *backendURL,
		TokenEnv:         *tokenEnv,
		AllowNonLoopback: *allowNonLoopback,
	})
	if err != nil {
		fmt.Fprintf(stderr, "foundation failed: %v\n", err)
		return 1
	}

	if *jsonOut {
		raw, _ := json.MarshalIndent(res, "", "  ")
		_, _ = stdout.Write(append(raw, '\n'))
	} else {
		fmt.Fprintf(stdout, "Ada 07 Foundation Protocol (mode=%s)\n", res.ExecutionMode)
		fmt.Fprintf(stdout, "  Stage 0 offline:  executed=%t passed=%t\n", res.OfflineExecuted, res.OfflinePassed)
		fmt.Fprintf(stdout, "  Stage 1 pilot:    executed=%t locked_arm=%s\n", res.PilotExecuted, res.LockedArm)
		fmt.Fprintf(stdout, "  Stage 2 confirm:  executed=%t decision=%s\n", res.ConfirmExecuted, res.Decision)
		if res.ConfirmGate != nil {
			fmt.Fprintf(stdout, "  Software gate:    passed=%t safety=%t reliability=%t speed=%t tail=%t workload=%t\n",
				res.ConfirmGate.Passed, res.ConfirmGate.SafetyPassed, res.ConfirmGate.ReliabilityPassed,
				res.ConfirmGate.SpeedPassed, res.ConfirmGate.TailPassed, res.ConfirmGate.WorkloadPassed)
		}
		if res.ConfirmBoot != nil {
			fmt.Fprintf(stdout, "  Bootstrap:        median=%.1f ms CI95=[%.1f, %.1f] ms (%d pairs, %d clusters, %d draws)\n",
				res.ConfirmBoot.MedianGainMS, res.ConfirmBoot.Low95, res.ConfirmBoot.High95,
				res.ConfirmBoot.PairCount, res.ConfirmBoot.ClusterCount, res.ConfirmBoot.Draws)
		}
		fmt.Fprintf(stdout, "  Reason:           %s\n", res.Reason)
	}
	return 0
}
