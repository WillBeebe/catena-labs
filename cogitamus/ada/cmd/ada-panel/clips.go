package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

const (
	// HoldoutSealSchemaVersion identifies redacted Ada 07 clip-validation and holdout-seal artifacts.
	HoldoutSealSchemaVersion = "ada07-holdout-seal/v1"

	// HoldoutStateSealed indicates H1-H6 confirmation clips are sealed and locked pending a verified passing 5x5 live pilot lock.
	HoldoutStateSealed = "sealed"
	// HoldoutStateUnlocked indicates H1-H6 confirmation clips were unlocked by an immutable verified passing 5x5 live pilot lock.
	HoldoutStateUnlocked = "unlocked"
	// HoldoutStatePilotOnly indicates only P1-P5 pilot clips were validated; H1-H6 remain sealed/unopened.
	HoldoutStatePilotOnly = "pilot_only_holdout_sealed"
)

var (
	expectedPilotGroups   = []string{"P1", "P2", "P3", "P4", "P5"}
	expectedHoldoutGroups = []string{"H1", "H2", "H3", "H4", "H5", "H6"}
)

// ClipValidateOptions configures private external clip validation and holdout sealing/unlocking.
type ClipValidateOptions struct {
	ManifestPath     string
	GraphPath        string
	AudioDir         string
	AnnotationsPath  string
	Split            string // "all" (default, validates P1-P5 + seals H1-H6), "pilot" (P1-P5 only), "confirm" (requires verified pilot lock)
	UnlockHoldout    bool
	ExistingSealPath string
	SealOutPath      string
	PilotReceiptPath string
	PilotArtifactDir string
	SearchRoots      []string
	Campaign         string
	RequestedArm     string
	// VerifiedPilot optionally supplies an already-verified immutable replay.VerifiedPilotLock.
	// It is always re-checked through lock.MatchesConfirm (never trusted blindly).
	VerifiedPilot *replay.VerifiedPilotLock
}

// ClipValidationEntry stores strictly redacted metadata for one validated clip
// (zero raw WAV bytes, zero file paths, zero per-clip audio hashes, zero transcripts).
type ClipValidationEntry struct {
	ClipID               string `json:"clip_id"`
	Group                string `json:"group"`
	Split                string `json:"split"`
	SourceCluster        string `json:"source_cluster"`
	SampleRate           int    `json:"sample_rate"`
	DurationMS           int    `json:"duration_ms"`
	AnnotatedSpeechEndMS int    `json:"annotated_speech_end_ms"`
	ClippedSamples       int    `json:"clipped_samples"`
	Consented            bool   `json:"consented"`
	AnnotatorID          string `json:"annotator_id"`
	Provenance           string `json:"provenance"`
}

// HoldoutSeal is the redacted validation & holdout seal persisted to disk.
// Raw WAV bytes, local filesystem paths, transcripts, and per-clip audio hashes are never written.
type HoldoutSeal struct {
	SchemaVersion         string                `json:"schema_version"`
	State                 string                `json:"state"`
	HoldoutUnlocked       bool                  `json:"holdout_unlocked"`
	UnlockStatus          string                `json:"unlock_status"`
	ManifestPin           string                `json:"manifest_pin"`
	GraphPin              string                `json:"graph_pin,omitempty"`
	PilotCount            int                   `json:"pilot_count"`
	HoldoutCount          int                   `json:"holdout_count"`
	DistinctClusterCount  int                   `json:"distinct_cluster_count"`
	PilotGroupCounts      map[string]int        `json:"pilot_group_counts"`
	HoldoutGroupCounts    map[string]int        `json:"holdout_group_counts,omitempty"`
	HoldoutSetCommitment  string                `json:"holdout_set_commitment,omitempty"`
	PilotClips            []ClipValidationEntry `json:"pilot_clips"`
	UnlockedHoldoutClips  []ClipValidationEntry `json:"unlocked_holdout_clips,omitempty"`
	Campaign              string                `json:"campaign,omitempty"`
	ControlArm            string                `json:"control_arm,omitempty"`
	LockedArm             string                `json:"locked_arm,omitempty"`
	PilotArtifactDigest   string                `json:"pilot_artifact_digest,omitempty"`
	PilotManifestPin      string                `json:"pilot_manifest_pin,omitempty"`
	ZeroRepoWAVsVerified  bool                  `json:"zero_repo_wavs_verified"`
	ClusterUniqueVerified bool                  `json:"cluster_unique_verified"`
}

// ClipValidationResult returns both the redacted HoldoutSeal and (when unlocked)
// the verified immutable replay.VerifiedPilotLock.
type ClipValidationResult struct {
	Seal         HoldoutSeal
	VerifiedLock *replay.VerifiedPilotLock
}

// ValidateAndSealClips validates private external P1-P5 and H1-H6 canonical 16 kHz mono PCM16 WAVs,
// independent voiced-end annotations, and strict cluster uniqueness, and enforces the holdout seal
// refusing H1-H6 unlock until a verified passing 5x5 live 07-pilot lock exists.
func ValidateAndSealClips(opts ClipValidateOptions) (ClipValidationResult, error) {
	manifestPath := strings.TrimSpace(opts.ManifestPath)
	if manifestPath == "" {
		return ClipValidationResult{}, errors.New("validate-clips: --manifest is required")
	}
	audioDir := strings.TrimSpace(opts.AudioDir)
	if audioDir == "" {
		return ClipValidationResult{}, errors.New("validate-clips: --audio-dir is required (private external WAV directory)")
	}
	if err := ensureExternalAudioDir(audioDir); err != nil {
		return ClipValidationResult{}, err
	}
	if strings.TrimSpace(opts.SealOutPath) != "" && strings.EqualFold(filepath.Ext(strings.TrimSpace(opts.SealOutPath)), ".wav") {
		return ClipValidationResult{}, errors.New("validate-clips: refusing to write .wav output")
	}

	split := strings.ToLower(strings.TrimSpace(opts.Split))
	if split == "" {
		split = "all"
	}
	switch split {
	case "all", "pilot", "confirm":
	default:
		return ClipValidationResult{}, fmt.Errorf("validate-clips: invalid --split %q (want all, pilot, or confirm)", split)
	}
	if split == "confirm" {
		opts.UnlockHoldout = true
	}
	if split == "pilot" && opts.UnlockHoldout {
		return ClipValidationResult{}, errors.New("validate-clips: cannot combine --split=pilot with --unlock-holdout (use --split=all or --split=confirm to unlock H1-H6)")
	}

	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		return ClipValidationResult{}, fmt.Errorf("validate-clips: load manifest: %w", err)
	}
	manifestPin, err := replay.ComputeFileSHA256(manifestPath)
	if err != nil {
		return ClipValidationResult{}, fmt.Errorf("validate-clips: hash manifest: %w", err)
	}

	var graphPin string
	if gp := strings.TrimSpace(opts.GraphPath); gp != "" {
		graphPin, err = replay.ComputeFileSHA256(gp)
		if err != nil {
			return ClipValidationResult{}, fmt.Errorf("validate-clips: hash graph: %w", err)
		}
	}

	pilotCases, confirmCases, pilotGroups, holdoutGroups, err := extractAndVerifyManifestSplits(manifest)
	if err != nil {
		return ClipValidationResult{}, err
	}

	// If holdout unlock was requested, verify the immutable passing 5x5 live pilot lock
	// BEFORE exposing or unlocking H1-H6 metadata (fail closed, zero duplication).
	var verifiedLock *replay.VerifiedPilotLock
	if opts.UnlockHoldout {
		lock, lockErr := resolveAndVerifyPilotLock(opts, manifest, manifestPath)
		if lockErr != nil {
			return ClipValidationResult{}, fmt.Errorf("validate-clips: holdout unlock refused: %w", lockErr)
		}
		verifiedLock = &lock
	}

	annPath := strings.TrimSpace(opts.AnnotationsPath)
	if annPath == "" {
		annPath = filepath.Join(audioDir, "annotations.json")
	}
	annotations, err := replay.LoadLiveAnnotations(annPath)
	if err != nil {
		return ClipValidationResult{}, fmt.Errorf("validate-clips: %w", err)
	}

	seenClusters := make(map[string]string, len(pilotCases)+len(confirmCases))
	seenPCMHashes := make(map[[32]byte]string, len(pilotCases)+len(confirmCases))

	pilotEntries, _, err := validateCaseSplitClips(pilotCases, audioDir, annotations, seenClusters, seenPCMHashes)
	if err != nil {
		return ClipValidationResult{}, err
	}

	seal := HoldoutSeal{
		SchemaVersion:         HoldoutSealSchemaVersion,
		ManifestPin:           manifestPin,
		GraphPin:              graphPin,
		PilotCount:            len(pilotEntries),
		PilotGroupCounts:      pilotGroups,
		PilotClips:            pilotEntries,
		ZeroRepoWAVsVerified:  true,
		ClusterUniqueVerified: true,
	}

	if split == "pilot" && !opts.UnlockHoldout {
		seal.State = HoldoutStatePilotOnly
		seal.HoldoutUnlocked = false
		seal.UnlockStatus = "holdout_sealed_pilot_only_validation"
		seal.DistinctClusterCount = len(seenClusters)
		if err := persistHoldoutSealIfRequested(opts.SealOutPath, seal); err != nil {
			return ClipValidationResult{}, err
		}
		return ClipValidationResult{Seal: seal}, nil
	}

	// Validate H1-H6 holdout WAVs, voiced-end annotations, cross-split cluster uniqueness,
	// and zero duplicate PCM payloads across pilot and holdout.
	holdoutEntries, holdoutCommitment, err := validateCaseSplitClips(confirmCases, audioDir, annotations, seenClusters, seenPCMHashes)
	if err != nil {
		return ClipValidationResult{}, err
	}
	seal.HoldoutCount = len(holdoutEntries)
	seal.HoldoutGroupCounts = holdoutGroups
	seal.DistinctClusterCount = len(seenClusters)
	seal.HoldoutSetCommitment = computeHoldoutBundleCommitment(manifestPin, holdoutCommitment)

	if strings.TrimSpace(opts.ExistingSealPath) != "" {
		prior, pErr := LoadHoldoutSeal(opts.ExistingSealPath)
		if pErr != nil {
			return ClipValidationResult{}, fmt.Errorf("validate-clips: load existing holdout seal: %w", pErr)
		}
		if err := verifyHoldoutSealIntegrity(prior, seal); err != nil {
			return ClipValidationResult{}, fmt.Errorf("validate-clips: holdout seal mismatch: %w", err)
		}
	}

	if !opts.UnlockHoldout {
		// Sealed state: H1-H6 validated and sealed, never unlocked without verified passing pilot lock.
		seal.State = HoldoutStateSealed
		seal.HoldoutUnlocked = false
		seal.UnlockStatus = "holdout_sealed_requires_verified_passing_5x5_live_pilot_lock"
		seal.UnlockedHoldoutClips = nil
		if err := persistHoldoutSealIfRequested(opts.SealOutPath, seal); err != nil {
			return ClipValidationResult{}, err
		}
		return ClipValidationResult{Seal: seal}, nil
	}

	// Double-check immutable lock integrity right before unlocking H1-H6.
	if verifiedLock == nil {
		return ClipValidationResult{}, errors.New("validate-clips: internal guard: nil verified pilot lock on unlock")
	}
	if err := verifiedLock.MatchesConfirm(manifest, manifestPath, opts.Campaign, opts.RequestedArm); err != nil {
		return ClipValidationResult{}, fmt.Errorf("validate-clips: holdout unlock refused: %w", err)
	}
	chosenArm := verifiedLock.VerifiedChosenArm()
	controlArm := verifiedLock.VerifiedControlArm()
	if chosenArm == "" || chosenArm == capture.ArmS0 || controlArm != capture.ArmS0 {
		return ClipValidationResult{}, errors.New("validate-clips: holdout unlock refused: verified pilot lock returned invalid arm state")
	}

	seal.State = HoldoutStateUnlocked
	seal.HoldoutUnlocked = true
	seal.UnlockStatus = "unlocked_by_verified_passing_5x5_live_pilot_lock"
	seal.UnlockedHoldoutClips = holdoutEntries
	seal.Campaign = verifiedLock.VerifiedCampaign()
	seal.ControlArm = string(controlArm)
	seal.LockedArm = string(chosenArm)
	seal.PilotArtifactDigest = verifiedLock.VerifiedArtifactDigest()
	seal.PilotManifestPin = verifiedLock.VerifiedManifestPin()
	if seal.GraphPin == "" {
		seal.GraphPin = verifiedLock.VerifiedGraphPin()
	}

	if err := persistHoldoutSealIfRequested(opts.SealOutPath, seal); err != nil {
		return ClipValidationResult{}, err
	}
	return ClipValidationResult{Seal: seal, VerifiedLock: verifiedLock}, nil
}

// VerifyHoldoutUnlockWithLock validates an already-loaded HoldoutSeal against a caller-supplied
// immutable replay.VerifiedPilotLock using replay's own MatchesConfirm verifier.
func VerifyHoldoutUnlockWithLock(seal HoldoutSeal, lock *replay.VerifiedPilotLock, manifest *capture.Manifest, manifestPath, campaign, requestedArm string) error {
	if seal.SchemaVersion != HoldoutSealSchemaVersion {
		return fmt.Errorf("holdout seal: invalid schema_version %q", seal.SchemaVersion)
	}
	if seal.HoldoutCount != 30 || !strings.HasPrefix(seal.HoldoutSetCommitment, "sha256:") {
		return errors.New("holdout seal: incomplete or unsealed H1-H6 holdout commitment")
	}
	if lock == nil {
		return errors.New("holdout seal: verified passing 5x5 live pilot lock is required to unlock H1-H6")
	}
	if err := lock.MatchesConfirm(manifest, manifestPath, campaign, requestedArm); err != nil {
		return err
	}
	if pin := lock.VerifiedManifestPin(); pin != "" && seal.ManifestPin != pin {
		return fmt.Errorf("holdout seal: manifest_pin %s != verified pilot lock manifest_pin %s", seal.ManifestPin, pin)
	}
	return nil
}

// LoadHoldoutSeal parses and validates a persisted redacted HoldoutSeal JSON file.
func LoadHoldoutSeal(path string) (HoldoutSeal, error) {
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return HoldoutSeal{}, err
	}
	if err := replay.ValidateRedactedText("holdout_seal.json", string(raw)); err != nil {
		return HoldoutSeal{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var seal HoldoutSeal
	if err := dec.Decode(&seal); err != nil {
		return HoldoutSeal{}, fmt.Errorf("parse holdout seal: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return HoldoutSeal{}, errors.New("parse holdout seal: trailing data after JSON")
	}
	if seal.SchemaVersion != HoldoutSealSchemaVersion {
		return HoldoutSeal{}, fmt.Errorf("holdout seal schema_version %q != %q", seal.SchemaVersion, HoldoutSealSchemaVersion)
	}
	return seal, nil
}

func resolveAndVerifyPilotLock(opts ClipValidateOptions, manifest *capture.Manifest, manifestPath string) (replay.VerifiedPilotLock, error) {
	if opts.VerifiedPilot != nil {
		if err := opts.VerifiedPilot.MatchesConfirm(manifest, manifestPath, opts.Campaign, opts.RequestedArm); err != nil {
			return replay.VerifiedPilotLock{}, err
		}
		return *opts.VerifiedPilot, nil
	}
	lock, err := replay.VerifyLivePilotLock(replay.PilotLockVerifyOptions{
		PilotReceiptPath: opts.PilotReceiptPath,
		PilotArtifactDir: opts.PilotArtifactDir,
		SearchRoots:      opts.SearchRoots,
		ExpectedManifest: manifestPath,
		ExpectedGraph:    opts.GraphPath,
		ExpectedCampaign: opts.Campaign,
		RequestedArm:     opts.RequestedArm,
	})
	if err != nil {
		return replay.VerifiedPilotLock{}, err
	}
	if err := lock.MatchesConfirm(manifest, manifestPath, opts.Campaign, opts.RequestedArm); err != nil {
		return replay.VerifiedPilotLock{}, err
	}
	return lock, nil
}

func extractAndVerifyManifestSplits(manifest *capture.Manifest) (pilotCases, confirmCases []capture.ManifestCase, pilotGroups, holdoutGroups map[string]int, err error) {
	pilotGroups = make(map[string]int, len(expectedPilotGroups))
	holdoutGroups = make(map[string]int, len(expectedHoldoutGroups))
	clusterSeen := make(map[string]string, len(manifest.Cases))

	for _, c := range manifest.Cases {
		if prev, dup := clusterSeen[c.SourceCluster]; dup {
			return nil, nil, nil, nil, fmt.Errorf("validate-clips: duplicate manifest source_cluster %q shared by %q and %q", c.SourceCluster, prev, c.ID)
		}
		clusterSeen[c.SourceCluster] = c.ID

		if !c.Scored {
			continue
		}
		switch c.Split {
		case "pilot":
			pilotCases = append(pilotCases, c)
			pilotGroups[c.Group]++
		case "confirm":
			confirmCases = append(confirmCases, c)
			holdoutGroups[c.Group]++
		}
	}

	if len(pilotCases) != 5 {
		return nil, nil, nil, nil, fmt.Errorf("validate-clips: expected 5 scored pilot cases (P1-P5), found %d", len(pilotCases))
	}
	for _, g := range expectedPilotGroups {
		if pilotGroups[g] != 1 {
			return nil, nil, nil, nil, fmt.Errorf("validate-clips: pilot group %s has %d cases (want 1)", g, pilotGroups[g])
		}
	}

	if len(confirmCases) != 30 {
		return nil, nil, nil, nil, fmt.Errorf("validate-clips: expected 30 scored confirm cases (H1-H6 x 5), found %d", len(confirmCases))
	}
	for _, g := range expectedHoldoutGroups {
		if holdoutGroups[g] != 5 {
			return nil, nil, nil, nil, fmt.Errorf("validate-clips: holdout group %s has %d cases (want 5)", g, holdoutGroups[g])
		}
	}
	if len(holdoutGroups) != len(expectedHoldoutGroups) {
		return nil, nil, nil, nil, fmt.Errorf("validate-clips: unexpected holdout group count %d (want %d: H1-H6)", len(holdoutGroups), len(expectedHoldoutGroups))
	}

	slices.SortFunc(pilotCases, func(a, b capture.ManifestCase) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(confirmCases, func(a, b capture.ManifestCase) int { return strings.Compare(a.ID, b.ID) })
	return pilotCases, confirmCases, pilotGroups, holdoutGroups, nil
}

func validateCaseSplitClips(
	cases []capture.ManifestCase,
	audioDir string,
	annotations map[string]replay.SpeechEndAnnotation,
	seenClusters map[string]string,
	seenPCMHashes map[[32]byte]string,
) ([]ClipValidationEntry, [32]byte, error) {
	entries := make([]ClipValidationEntry, 0, len(cases))
	bundleHash := sha256.New()

	for _, c := range cases {
		ann, ok := annotations[c.ID]
		if !ok {
			return nil, [32]byte{}, fmt.Errorf("validate-clips: missing voiced-end annotation for clip %q", c.ID)
		}
		if ann.SourceCluster != "" && ann.SourceCluster != c.SourceCluster {
			return nil, [32]byte{}, fmt.Errorf("validate-clips: clip %q annotation source_cluster %q != manifest %q", c.ID, ann.SourceCluster, c.SourceCluster)
		}
		effCluster := c.SourceCluster
		if prevClip, dup := seenClusters[effCluster]; dup {
			return nil, [32]byte{}, fmt.Errorf("validate-clips: duplicate source_cluster %q across clips %q and %q", effCluster, prevClip, c.ID)
		}
		seenClusters[effCluster] = c.ID

		wavPath := filepath.Join(audioDir, c.ID+".wav")
		raw, err := os.ReadFile(wavPath)
		if err != nil {
			return nil, [32]byte{}, fmt.Errorf("validate-clips: missing canonical WAV for clip %q: %w", c.ID, err)
		}
		_, stats, err := AnalyzeCanonicalWAV(raw, capture.DefaultMaxWAVBytes)
		if err != nil {
			return nil, [32]byte{}, fmt.Errorf("validate-clips: clip %q invalid canonical 16 kHz mono PCM16 WAV: %w", c.ID, err)
		}
		if stats.AllZero {
			return nil, [32]byte{}, fmt.Errorf("validate-clips: clip %q is all-zero silence (no voiced speech)", c.ID)
		}
		if ann.AnnotatedSpeechEndMS <= 0 || ann.AnnotatedSpeechEndMS > stats.DurationMS {
			return nil, [32]byte{}, fmt.Errorf("validate-clips: clip %q annotated_speech_end_ms (%d) outside WAV duration (1..%d ms)", c.ID, ann.AnnotatedSpeechEndMS, stats.DurationMS)
		}

		// Detect duplicate raw audio across distinct clusters/clips in memory only (never logged).
		pcmSum := sha256.Sum256(raw[capture.WAVHeaderBytes:])
		if prevClip, dup := seenPCMHashes[pcmSum]; dup {
			return nil, [32]byte{}, fmt.Errorf("validate-clips: duplicate PCM audio payload shared by distinct clips %q and %q (cluster uniqueness violated)", prevClip, c.ID)
		}
		seenPCMHashes[pcmSum] = c.ID

		// Fold into single aggregate split commitment (no per-clip audio hash persisted).
		_, _ = fmt.Fprintf(bundleHash, "%s\x00%s\x00%s\x00%d\x00%d\x00%s\x00%s\x00",
			c.ID, c.Group, effCluster, stats.DurationMS, ann.AnnotatedSpeechEndMS, ann.AnnotatorID, ann.Provenance)
		_, _ = bundleHash.Write(pcmSum[:])

		entries = append(entries, ClipValidationEntry{
			ClipID:               c.ID,
			Group:                c.Group,
			Split:                c.Split,
			SourceCluster:        effCluster,
			SampleRate:           stats.SampleRate,
			DurationMS:           stats.DurationMS,
			AnnotatedSpeechEndMS: ann.AnnotatedSpeechEndMS,
			ClippedSamples:       stats.ClippedSamples,
			Consented:            ann.Consented,
			AnnotatorID:          ann.AnnotatorID,
			Provenance:           ann.Provenance,
		})
	}

	var sum [32]byte
	copy(sum[:], bundleHash.Sum(nil))
	return entries, sum, nil
}

func computeHoldoutBundleCommitment(manifestPin string, splitHash [32]byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte("ada07-holdout-commitment-v1\x00"))
	_, _ = h.Write([]byte(manifestPin))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(splitHash[:])
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func verifyHoldoutSealIntegrity(prior, current HoldoutSeal) error {
	if prior.State != HoldoutStateSealed && prior.State != HoldoutStateUnlocked {
		return fmt.Errorf("prior seal has unexpected state %q", prior.State)
	}
	if prior.PilotCount != 5 || prior.HoldoutCount != 30 {
		return fmt.Errorf("prior seal has unexpected counts (pilot=%d holdout=%d; want 5 and 30)", prior.PilotCount, prior.HoldoutCount)
	}
	if prior.ManifestPin != current.ManifestPin {
		return fmt.Errorf("manifest_pin changed since sealing (%s != %s)", prior.ManifestPin, current.ManifestPin)
	}
	if prior.HoldoutCount != current.HoldoutCount {
		return fmt.Errorf("holdout_count changed since sealing (%d != %d)", prior.HoldoutCount, current.HoldoutCount)
	}
	if prior.HoldoutSetCommitment == "" || prior.HoldoutSetCommitment != current.HoldoutSetCommitment {
		return fmt.Errorf("holdout_set_commitment mismatch (prior=%s current=%s): H1-H6 clips or annotations modified after seal", prior.HoldoutSetCommitment, current.HoldoutSetCommitment)
	}
	return nil
}

func persistHoldoutSealIfRequested(outPath string, seal HoldoutSeal) error {
	trimmed := strings.TrimSpace(outPath)
	if trimmed == "" {
		return nil
	}
	data, err := json.MarshalIndent(seal, "", "  ")
	if err != nil {
		return fmt.Errorf("validate-clips: marshal holdout seal: %w", err)
	}
	data = append(data, '\n')
	if err := replay.ValidateRedactedText("holdout_seal.json", string(data)); err != nil {
		return fmt.Errorf("validate-clips: seal redaction failed: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(trimmed), 0o755); err != nil {
		return fmt.Errorf("validate-clips: create seal dir: %w", err)
	}
	if err := os.WriteFile(trimmed, data, 0o644); err != nil {
		return fmt.Errorf("validate-clips: write seal: %w", err)
	}
	return nil
}

// ensureExternalAudioDir enforces that private external WAV clips never reside inside
// the Catena / catena-labs / ada-conversation git repository trees.
func ensureExternalAudioDir(audioDir string) error {
	abs, err := filepath.Abs(audioDir)
	if err != nil {
		return fmt.Errorf("validate-clips: resolve audio dir: %w", err)
	}
	if resolved, rErr := filepath.EvalSymlinks(abs); rErr == nil {
		abs = resolved
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("validate-clips: audio dir inaccessible: %w", err)
	}
	if !info.IsDir() {
		return errors.New("validate-clips: --audio-dir must be a directory")
	}

	dir := abs
	for {
		goModPath := filepath.Join(dir, "go.mod")
		if raw, mErr := os.ReadFile(goModPath); mErr == nil {
			txt := string(raw)
			if strings.Contains(txt, "github.com/WillBeebe/catena-labs") ||
				strings.Contains(txt, "github.com/WillBeebe/ada-conversation") ||
				strings.Contains(txt, "github.com/WillBeebe/ada") {
				return errors.New("validate-clips: private external audio directory must remain outside repository tree (zero raw WAVs permitted inside repo)")
			}
		}
		if st, sErr := os.Stat(filepath.Join(dir, "cogitamus", "ada", "SWARM.md")); sErr == nil && !st.IsDir() {
			return errors.New("validate-clips: private external audio directory must remain outside repository tree (zero raw WAVs permitted inside repo)")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return nil
}
