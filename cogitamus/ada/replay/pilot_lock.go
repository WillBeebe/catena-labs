package replay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
)

// PilotLockVerifyOptions configures centralized pre-confirmation verification
// of a passing 5x5 live 07-pilot lock against its on-disk receipt and artifact.
type PilotLockVerifyOptions struct {
	PilotReceiptPath string
	PilotArtifactDir string
	SearchRoots      []string
	ExpectedManifest string
	ExpectedGraph    string
	ExpectedCampaign string
	RequestedArm     string
}

// VerifiedPilotLock represents a verified passing 5x5 live 07-pilot lock
// authorized to open live confirmation.
//
// All verification decisions validate against the unexported immutable verified
// identity/pin fields (and seal) populated exclusively inside package lock
// constructors. Exported fields mirror those verified values for read-only
// inspection; mutating any exported field fails closed in MatchesConfirm.
type VerifiedPilotLock struct {
	verified               bool
	seal                   string
	fromArtifact           bool
	verifiedNodeID         string
	verifiedChosenArm      capture.Arm
	verifiedControlArm     capture.Arm
	verifiedBaselineArm    capture.Arm
	verifiedCandidateArms  []capture.Arm
	verifiedCampaign       string
	verifiedManifestPin    string
	verifiedGraphPin       string
	verifiedArtifactDir    string
	verifiedArtifactDigest string
	verifiedPolicyPin      string
	verifiedReceiptDigest  string
	frozenManifest         *capture.Manifest

	Receipt        NodeExecReceipt
	ArtifactDir    string
	ArtifactDigest string
	ManifestPin    string
	GraphPin       string
	ChosenArm      capture.Arm
	Campaign       string
}

func cloneReceipt(r *NodeExecReceipt) (NodeExecReceipt, error) {
	if r == nil {
		return NodeExecReceipt{}, nil
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return NodeExecReceipt{}, err
	}
	var cp NodeExecReceipt
	if err := json.Unmarshal(raw, &cp); err != nil {
		return NodeExecReceipt{}, err
	}
	return cp, nil
}

func canonicalReceiptDigest(r NodeExecReceipt) (string, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func cloneArmSlice(arms []capture.Arm) []capture.Arm {
	if len(arms) == 0 {
		return nil
	}
	out := make([]capture.Arm, len(arms))
	copy(out, arms)
	return out
}

func (v VerifiedPilotLock) computeSeal() (string, error) {
	if v.frozenManifest == nil {
		return "", errors.New("pilot lock: missing frozen manifest for seal")
	}
	manBytes, err := json.Marshal(normalizeManifestForCompare(*v.frozenManifest))
	if err != nil {
		return "", err
	}
	h := sha256.New()
	writePart := func(label, val string) {
		_, _ = h.Write([]byte(label))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(val))
		_, _ = h.Write([]byte{0})
	}
	writePart("version", "ada-pilot-lock-v1")
	writePart("from_artifact", fmt.Sprintf("%t", v.fromArtifact))
	writePart("node_id", v.verifiedNodeID)
	writePart("chosen_arm", string(v.verifiedChosenArm))
	writePart("control_arm", string(v.verifiedControlArm))
	writePart("baseline_arm", string(v.verifiedBaselineArm))
	armNames := make([]string, len(v.verifiedCandidateArms))
	for i, a := range v.verifiedCandidateArms {
		armNames[i] = string(a)
	}
	writePart("candidate_arms", strings.Join(armNames, ","))
	writePart("campaign", v.verifiedCampaign)
	writePart("manifest_pin", v.verifiedManifestPin)
	writePart("graph_pin", v.verifiedGraphPin)
	writePart("artifact_dir", v.verifiedArtifactDir)
	writePart("artifact_digest", v.verifiedArtifactDigest)
	writePart("policy_pin", v.verifiedPolicyPin)
	writePart("receipt_digest", v.verifiedReceiptDigest)
	_, _ = h.Write([]byte("frozen_manifest"))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(manBytes)
	_, _ = h.Write([]byte{0})
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func finalizeVerifiedPilotLock(
	fromArtifact bool,
	chosenArm capture.Arm,
	candidateArms []capture.Arm,
	campaign string,
	manifestPin string,
	graphPin string,
	artifactDir string,
	artifactDigest string,
	frozen capture.Manifest,
	receipt *NodeExecReceipt,
) (VerifiedPilotLock, error) {
	frozenCopy := normalizeManifestForCompare(frozen)
	clonedRec, err := cloneReceipt(receipt)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: clone receipt: %w", err)
	}
	recDigest, err := canonicalReceiptDigest(clonedRec)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: digest receipt: %w", err)
	}
	candsCopy := cloneArmSlice(candidateArms)
	normCamp := normalizeCampaign(campaign)
	policyPin := ""
	if receipt != nil {
		policyPin = strings.TrimSpace(clonedRec.PolicyPin)
	}
	lock := VerifiedPilotLock{
		verified:               true,
		fromArtifact:           fromArtifact,
		verifiedNodeID:         "07-pilot",
		verifiedChosenArm:      chosenArm,
		verifiedControlArm:     capture.ArmS0,
		verifiedBaselineArm:    capture.ArmS0,
		verifiedCandidateArms:  candsCopy,
		verifiedCampaign:       normCamp,
		verifiedManifestPin:    manifestPin,
		verifiedGraphPin:       graphPin,
		verifiedArtifactDir:    artifactDir,
		verifiedArtifactDigest: artifactDigest,
		verifiedPolicyPin:      policyPin,
		verifiedReceiptDigest:  recDigest,
		frozenManifest:         &frozenCopy,

		Receipt:        clonedRec,
		ArtifactDir:    artifactDir,
		ArtifactDigest: artifactDigest,
		ManifestPin:    manifestPin,
		GraphPin:       graphPin,
		ChosenArm:      chosenArm,
		Campaign:       normCamp,
	}
	seal, err := lock.computeSeal()
	if err != nil {
		return VerifiedPilotLock{}, err
	}
	lock.seal = seal
	return lock, nil
}

func (v VerifiedPilotLock) verifyIntegrity() error {
	if !v.verified || v.seal == "" {
		return errors.New("pilot lock: unverified or zero-value pilot lock struct rejected")
	}
	if v.frozenManifest == nil || !capture.ValidArm(v.verifiedChosenArm) || v.verifiedChosenArm == capture.ArmS0 || v.verifiedControlArm != capture.ArmS0 {
		return errors.New("pilot lock: invalid verified pilot lock identity state")
	}
	expectedSeal, err := v.computeSeal()
	if err != nil || v.seal != expectedSeal {
		return errors.New("pilot lock: tampered or corrupted pilot lock seal rejected")
	}
	if v.ChosenArm != v.verifiedChosenArm {
		return fmt.Errorf("pilot lock: exported ChosenArm %q mutated from immutable verified %q", v.ChosenArm, v.verifiedChosenArm)
	}
	if v.Campaign != v.verifiedCampaign {
		return fmt.Errorf("pilot lock: exported Campaign %q mutated from immutable verified %q", v.Campaign, v.verifiedCampaign)
	}
	if v.ArtifactDir != v.verifiedArtifactDir {
		return fmt.Errorf("pilot lock: exported ArtifactDir %q mutated from immutable verified %q", v.ArtifactDir, v.verifiedArtifactDir)
	}
	if v.ArtifactDigest != v.verifiedArtifactDigest {
		return fmt.Errorf("pilot lock: exported ArtifactDigest %q mutated from immutable verified %q", v.ArtifactDigest, v.verifiedArtifactDigest)
	}
	if v.ManifestPin != v.verifiedManifestPin {
		return fmt.Errorf("pilot lock: exported ManifestPin %q mutated from immutable verified %q", v.ManifestPin, v.verifiedManifestPin)
	}
	if v.GraphPin != v.verifiedGraphPin {
		return fmt.Errorf("pilot lock: exported GraphPin %q mutated from immutable verified %q", v.GraphPin, v.verifiedGraphPin)
	}
	recDigest, err := canonicalReceiptDigest(v.Receipt)
	if err != nil || recDigest != v.verifiedReceiptDigest {
		return errors.New("pilot lock: exported Receipt mutated after verification")
	}
	if !v.fromArtifact {
		if strings.TrimSpace(v.Receipt.NodeID) != v.verifiedNodeID {
			return fmt.Errorf("pilot lock: receipt node_id %q != %q", v.Receipt.NodeID, v.verifiedNodeID)
		}
		if !strings.EqualFold(strings.TrimSpace(v.Receipt.ChosenArm), string(v.verifiedChosenArm)) {
			return fmt.Errorf("pilot lock: receipt chosen_arm %q != immutable verified %q", v.Receipt.ChosenArm, v.verifiedChosenArm)
		}
		if normalizeCampaign(v.Receipt.Campaign) != v.verifiedCampaign {
			return fmt.Errorf("pilot lock: receipt campaign %q != immutable verified %q", v.Receipt.Campaign, v.verifiedCampaign)
		}
	}
	return nil
}

// VerifiedChosenArm returns the immutable verified treatment arm, or empty if unverified/tampered.
func (v VerifiedPilotLock) VerifiedChosenArm() capture.Arm {
	if err := v.verifyIntegrity(); err != nil {
		return ""
	}
	return v.verifiedChosenArm
}

// VerifiedControlArm returns the immutable verified control arm (S0), or empty if unverified/tampered.
func (v VerifiedPilotLock) VerifiedControlArm() capture.Arm {
	if err := v.verifyIntegrity(); err != nil {
		return ""
	}
	return v.verifiedControlArm
}

// VerifiedCampaign returns the immutable verified campaign, or empty if unverified/tampered.
func (v VerifiedPilotLock) VerifiedCampaign() string {
	if err := v.verifyIntegrity(); err != nil {
		return ""
	}
	return v.verifiedCampaign
}

// VerifiedArtifactDigest returns the immutable verified artifact SHA-256 digest.
func (v VerifiedPilotLock) VerifiedArtifactDigest() string {
	if err := v.verifyIntegrity(); err != nil {
		return ""
	}
	return v.verifiedArtifactDigest
}

// VerifiedArtifactDir returns the immutable verified artifact directory path.
func (v VerifiedPilotLock) VerifiedArtifactDir() string {
	if err := v.verifyIntegrity(); err != nil {
		return ""
	}
	return v.verifiedArtifactDir
}

// VerifiedManifestPin returns the immutable verified manifest SHA-256 pin.
func (v VerifiedPilotLock) VerifiedManifestPin() string {
	if err := v.verifyIntegrity(); err != nil {
		return ""
	}
	return v.verifiedManifestPin
}

// VerifiedGraphPin returns the immutable verified graph SHA-256 pin.
func (v VerifiedPilotLock) VerifiedGraphPin() string {
	if err := v.verifyIntegrity(); err != nil {
		return ""
	}
	return v.verifiedGraphPin
}

// VerifiedCandidateArms returns a copy of all verified treatment candidate arms from the 5x5 pilot.
func (v VerifiedPilotLock) VerifiedCandidateArms() []capture.Arm {
	if err := v.verifyIntegrity(); err != nil {
		return nil
	}
	return cloneArmSlice(v.verifiedCandidateArms)
}

func normalizeCampaign(c string) string {
	t := strings.TrimSpace(c)
	if t == "" {
		return "ada07"
	}
	return t
}

// MatchesConfirm checks that an already-verified pilot lock has untampered immutable
// verified identity/pins and matches the target manifest, campaign, and requested arm
// before opening confirmation or making any backend HTTP call.
func (v VerifiedPilotLock) MatchesConfirm(manifest *capture.Manifest, manifestPath, campaign, requestedArm string) error {
	if err := v.verifyIntegrity(); err != nil {
		return err
	}
	if wantCamp := normalizeCampaign(campaign); v.verifiedCampaign != wantCamp {
		return fmt.Errorf("pilot lock: campaign %q != immutable verified %q", wantCamp, v.verifiedCampaign)
	}
	if reqArm := strings.TrimSpace(requestedArm); reqArm != "" && !strings.EqualFold(reqArm, string(v.verifiedChosenArm)) {
		return fmt.Errorf("pilot lock: requested candidate arm %q conflicts with immutable verified pilot chosen_arm %q", reqArm, v.verifiedChosenArm)
	}
	if manifest == nil || v.frozenManifest == nil {
		return errors.New("pilot lock: missing manifest for confirmation verification")
	}
	if !manifestsEqual(*manifest, *v.frozenManifest) {
		return errors.New("pilot lock: pilot frozen_manifest does not match confirmation manifest")
	}
	if mp := strings.TrimSpace(manifestPath); mp != "" && (!v.fromArtifact || v.verifiedManifestPin != "") {
		wantPin, err := ComputeFileSHA256(mp)
		if err != nil {
			return fmt.Errorf("pilot lock: hash manifest %q: %w", mp, err)
		}
		if v.verifiedManifestPin != wantPin {
			return fmt.Errorf("pilot lock: immutable verified manifest_pin %s != manifest %s", v.verifiedManifestPin, wantPin)
		}
	}
	return nil
}

// VerifyNode07LivePilotLock centralizes lock verification for `trial exec-node --node 07`
// in `live_paced` mode from either `--pilot-receipt` / `pilot_receipt_path` or a
// resolved `07-pilot` ParentContractInput pointing to an on-disk artifact directory.
func VerifyNode07LivePilotLock(req NodeExecRequest, pilotPC *ParentContractInput, receiptPath, artifactDir string) (VerifiedPilotLock, error) {
	if pilotPC == nil && strings.TrimSpace(receiptPath) == "" {
		return VerifiedPilotLock{}, errors.New("exec-node: live confirmation for node 07 requires a verified passing 07-pilot parent contract / --pilot-receipt (cannot lock arm without pilot receipt)")
	}
	if pilotPC != nil {
		if pilotPC.Decision != DecisionAdvance {
			return VerifiedPilotLock{}, fmt.Errorf("exec-node: live confirmation for node 07 requires 07-pilot decision %q (got %q)", DecisionAdvance, pilotPC.Decision)
		}
		if pilotPC.EdgeKind != "" && pilotPC.EdgeKind != EdgeRequiresWin {
			return VerifiedPilotLock{}, fmt.Errorf("exec-node: node 07 07-pilot edge_kind %q != %q", pilotPC.EdgeKind, EdgeRequiresWin)
		}
		if !isValidSHA256Pin(pilotPC.ArtifactDigest) && !isValidSHA256Pin(pilotPC.Pin) {
			return VerifiedPilotLock{}, errors.New("exec-node: live confirmation for node 07 requires verified SHA-256 artifact_digest or pin on 07-pilot parent contract")
		}
		candArm := capture.Arm(strings.ToUpper(strings.TrimSpace(pilotPC.Candidate)))
		if !capture.ValidArm(candArm) || candArm == capture.ArmS0 {
			return VerifiedPilotLock{}, fmt.Errorf("exec-node: live confirmation for node 07 requires valid 07-pilot candidate treatment arm (got %q)", pilotPC.Candidate)
		}
		if strings.TrimSpace(req.LockedArm) != "" && !strings.EqualFold(strings.TrimSpace(req.LockedArm), string(candArm)) {
			return VerifiedPilotLock{}, fmt.Errorf("exec-node: node 07 locked_arm %q conflicts with 07-pilot parent candidate %q", req.LockedArm, pilotPC.Candidate)
		}
	}

	manifestPath := strings.TrimSpace(req.ManifestPath)
	if manifestPath == "" {
		return VerifiedPilotLock{}, errors.New("exec-node: live confirmation for node 07 requires manifest_path to verify pilot manifest lock")
	}

	// If no explicit receipt path was given, check receipt.json inside ParentContractInput.ArtifactDir.
	if strings.TrimSpace(receiptPath) == "" && artifactDir != "" {
		candRec := filepath.Join(artifactDir, "receipt.json")
		if info, err := os.Stat(candRec); err == nil && !info.IsDir() {
			receiptPath = candRec
		}
	}

	if strings.TrimSpace(receiptPath) != "" {
		lock, err := VerifyLivePilotLock(PilotLockVerifyOptions{
			PilotReceiptPath: receiptPath,
			PilotArtifactDir: artifactDir,
			SearchRoots:      []string{req.OutDir},
			ExpectedManifest: manifestPath,
			ExpectedGraph:    req.GraphPath,
			ExpectedCampaign: req.Campaign,
			RequestedArm:     req.LockedArm,
		})
		if err != nil {
			return VerifiedPilotLock{}, err
		}
		if pilotPC != nil {
			if pilotPC.ArtifactDigest != "" && pilotPC.ArtifactDigest != lock.VerifiedArtifactDigest() {
				return VerifiedPilotLock{}, fmt.Errorf("exec-node: 07-pilot parent artifact_digest %s != recomputed %s", pilotPC.ArtifactDigest, lock.VerifiedArtifactDigest())
			}
			if !strings.EqualFold(strings.TrimSpace(pilotPC.Candidate), string(lock.VerifiedChosenArm())) {
				return VerifiedPilotLock{}, fmt.Errorf("exec-node: 07-pilot parent candidate %q != verified pilot chosen_arm %q", pilotPC.Candidate, lock.VerifiedChosenArm())
			}
		}
		return lock, nil
	}

	// Fallback when a caller supplies ParentContractInput{ArtifactDir, ArtifactDigest} directly without a receipt file:
	// still refuse bare synthetic hashes and recompute + audit the entire on-disk 5x5 live pilot artifact.
	if artifactDir == "" {
		return VerifiedPilotLock{}, errors.New("exec-node: live confirmation for node 07 requires pilot_receipt_path or resolvable pilot artifact_dir (fabricated/unbacked digests rejected)")
	}
	if pilotPC == nil || !isValidSHA256Pin(pilotPC.ArtifactDigest) {
		return VerifiedPilotLock{}, errors.New("exec-node: live confirmation for node 07 requires valid sha256 artifact_digest backed by on-disk pilot artifact")
	}
	recomputed, err := ComputeArtifactDigest(artifactDir)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("exec-node: resolve/digest pilot artifact %q: %w", artifactDir, err)
	}
	if recomputed != pilotPC.ArtifactDigest {
		return VerifiedPilotLock{}, fmt.Errorf("exec-node: pilot artifact_digest mismatch for %q: declared=%s recomputed=%s", artifactDir, pilotPC.ArtifactDigest, recomputed)
	}
	art, err := ReadArtifactDir(artifactDir)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("exec-node: read pilot artifact %q: %w", artifactDir, err)
	}
	manifestObj, err := capture.LoadManifest(manifestPath)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("exec-node: load confirmation manifest %q: %w", manifestPath, err)
	}
	if strings.TrimSpace(pilotPC.ManifestPin) != "" {
		wantManPin, mErr := ComputeFileSHA256(manifestPath)
		if mErr != nil {
			return VerifiedPilotLock{}, fmt.Errorf("exec-node: hash manifest %q: %w", manifestPath, mErr)
		}
		if pilotPC.ManifestPin != wantManPin {
			return VerifiedPilotLock{}, fmt.Errorf("exec-node: pilot contract manifest_pin %s != manifest %s", pilotPC.ManifestPin, wantManPin)
		}
	}
	var graphPin string
	if gp := strings.TrimSpace(req.GraphPath); gp != "" {
		gPin, gErr := ComputeFileSHA256(gp)
		if gErr != nil {
			return VerifiedPilotLock{}, fmt.Errorf("exec-node: hash graph %q: %w", gp, gErr)
		}
		graphPin = gPin
	}
	requestedArm := strings.TrimSpace(req.LockedArm)
	if requestedArm == "" && pilotPC != nil {
		requestedArm = strings.TrimSpace(pilotPC.Candidate)
	}
	return verifyLivePilotArtifactWithPins(art, manifestObj, manifestPath, graphPin, artifactDir, recomputed, req.Campaign, requestedArm, nil, true)
}

// VerifyLivePilotLock cryptographically verifies a passing 5x5 live 07-pilot
// NodeExecReceipt and its underlying on-disk ExperimentArtifact before live
// confirmation can access any held-out confirm fixtures or backend endpoints.
func VerifyLivePilotLock(opts PilotLockVerifyOptions) (VerifiedPilotLock, error) {
	receiptPath := strings.TrimSpace(opts.PilotReceiptPath)
	if receiptPath == "" {
		return VerifiedPilotLock{}, errors.New("pilot lock: passing 07-pilot receipt is required before live confirmation (bare --candidate rejected)")
	}
	manifestPath := strings.TrimSpace(opts.ExpectedManifest)
	if manifestPath == "" {
		return VerifiedPilotLock{}, errors.New("pilot lock: manifest path is required to verify pilot lock")
	}
	curManifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: load manifest %q: %w", manifestPath, err)
	}
	wantManifestPin, err := ComputeFileSHA256(manifestPath)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: hash manifest %q: %w", manifestPath, err)
	}

	raw, err := os.ReadFile(receiptPath)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: read pilot receipt %q: %w", receiptPath, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var pr NodeExecReceipt
	if err := dec.Decode(&pr); err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: parse pilot receipt %q: %w", receiptPath, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: parse pilot receipt %q: trailing data after JSON", receiptPath)
	}

	if pr.SchemaVersion != NodeExecSchemaVersion {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt schema_version %q != %q", pr.SchemaVersion, NodeExecSchemaVersion)
	}
	if !pr.RunFinished {
		return VerifiedPilotLock{}, errors.New("pilot lock: receipt run_finished is false")
	}
	if strings.TrimSpace(pr.NodeID) != "07-pilot" {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt node_id %q != \"07-pilot\"", pr.NodeID)
	}
	if strings.TrimSpace(pr.ExecutionMode) != ExecutionModeLivePaced {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt execution_mode %q != %q (offline pilot cannot unlock live confirm)", pr.ExecutionMode, ExecutionModeLivePaced)
	}
	wantCampaign := normalizeCampaign(opts.ExpectedCampaign)
	if gotCampaign := strings.TrimSpace(pr.Campaign); gotCampaign == "" || gotCampaign != wantCampaign {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt campaign %q != expected %q", pr.Campaign, wantCampaign)
	}
	if pr.Decision != DecisionAdvance || pr.TatrixResult.Decision != DecisionAdvance {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt decision=%q tatrix=%q (want %q)", pr.Decision, pr.TatrixResult.Decision, DecisionAdvance)
	}
	prArm := capture.Arm(strings.ToUpper(strings.TrimSpace(pr.ChosenArm)))
	if !capture.ValidArm(prArm) || prArm == capture.ArmS0 {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt chosen_arm %q is not a valid treatment arm", pr.ChosenArm)
	}
	if strings.TrimSpace(pr.TatrixResult.Candidate) != "" && !strings.EqualFold(strings.TrimSpace(pr.TatrixResult.Candidate), string(prArm)) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt tatrix_result.candidate %q != chosen_arm %q", pr.TatrixResult.Candidate, prArm)
	}
	if reqArm := strings.TrimSpace(opts.RequestedArm); reqArm != "" && !strings.EqualFold(reqArm, string(prArm)) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: requested candidate arm %q conflicts with pilot chosen_arm %q", reqArm, prArm)
	}
	if !isValidSHA256Pin(pr.ManifestPin) || pr.ManifestPin != wantManifestPin {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt manifest_pin %q != manifest %q", pr.ManifestPin, wantManifestPin)
	}
	if graphPath := strings.TrimSpace(opts.ExpectedGraph); graphPath != "" {
		wantGraphPin, gErr := ComputeFileSHA256(graphPath)
		if gErr != nil {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: hash graph %q: %w", graphPath, gErr)
		}
		if !isValidSHA256Pin(pr.GraphPin) || pr.GraphPin != wantGraphPin {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt graph_pin %q != graph %q", pr.GraphPin, wantGraphPin)
		}
	}
	if !isValidSHA256Pin(pr.ArtifactDigest) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt missing valid sha256 artifact_digest (got %q)", pr.ArtifactDigest)
	}

	artifactDir, err := resolvePilotArtifactDir(receiptPath, opts.PilotArtifactDir, opts.SearchRoots, pr.ArtifactRelDir)
	if err != nil {
		return VerifiedPilotLock{}, err
	}
	recomputedDigest, err := ComputeArtifactDigest(artifactDir)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: compute artifact digest in %q: %w", artifactDir, err)
	}
	if recomputedDigest != pr.ArtifactDigest {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: artifact digest mismatch (receipt=%s, recomputed=%s)", pr.ArtifactDigest, recomputedDigest)
	}

	art, err := ReadArtifactDir(artifactDir)
	if err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: read pilot artifact %q: %w", artifactDir, err)
	}
	if pr.RowCount != len(art.Rows) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: fabricated/stale receipt row_count %d != artifact rows %d", pr.RowCount, len(art.Rows))
	}
	if !strings.EqualFold(strings.TrimSpace(art.Summary.ChosenArm), string(prArm)) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: receipt chosen_arm %q != artifact chosen_arm %q", prArm, art.Summary.ChosenArm)
	}

	return verifyLivePilotArtifactWithPins(art, curManifest, manifestPath, pr.GraphPin, artifactDir, recomputedDigest, wantCampaign, string(prArm), &pr, false)
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFiniteNonNeg(v float64) bool {
	return isFiniteFloat(v) && v >= 0
}

func approxEqualFloat(a, b, tol float64) bool {
	if !isFiniteFloat(a) || !isFiniteFloat(b) {
		return false
	}
	return math.Abs(a-b) <= tol
}

// VerifyLivePilotArtifact audits the complete 5x5 live 07-pilot ExperimentArtifact:
// live backend/clock/consented provenance, frozen manifest equality, exact 1:1 5x5 matrix
// coverage (no missing, duplicate, or extra cells; all finite non-negative values),
// row-recomputed paired gains, bootstrap, and arm selection matching summary without contradictions.
func VerifyLivePilotArtifact(art ExperimentArtifact, manifest *capture.Manifest, manifestPath, campaign, requestedArm string) (VerifiedPilotLock, error) {
	return verifyLivePilotArtifactWithPins(art, manifest, manifestPath, "", "", "", campaign, requestedArm, nil, true)
}

func verifyLivePilotArtifactWithPins(
	art ExperimentArtifact,
	manifest *capture.Manifest,
	manifestPath string,
	graphPin string,
	artifactDir string,
	artifactDigest string,
	campaign string,
	requestedArm string,
	receipt *NodeExecReceipt,
	fromArtifact bool,
) (VerifiedPilotLock, error) {
	if manifest == nil {
		return VerifiedPilotLock{}, errors.New("pilot lock: target manifest is required")
	}
	if art.Manifest.SchemaVersion != ArtifactSchemaVersion || art.Summary.SchemaVersion != ArtifactSchemaVersion {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: artifact schema mismatch (%q/%q)", art.Manifest.SchemaVersion, art.Summary.SchemaVersion)
	}
	if art.Manifest.ExperimentID != "07-pilot" || art.Summary.ExperimentID != "07-pilot" {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: artifact experiment_id %q/%q != \"07-pilot\"", art.Manifest.ExperimentID, art.Summary.ExperimentID)
	}
	if art.Manifest.BackendMode != BackendModeLiveHTTP || art.Manifest.ClockMode != ClockModePacedRealtime {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: artifact lacks live evidence (backend=%q clock=%q)", art.Manifest.BackendMode, art.Manifest.ClockMode)
	}
	if strings.TrimSpace(art.Manifest.InputProvenance) == "" || art.Manifest.InputProvenance == ProvenanceSyntheticOffline {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: offline/synthetic pilot provenance %q cannot unlock live confirmation", art.Manifest.InputProvenance)
	}
	if len(art.Manifest.FrozenManifest) == 0 {
		return VerifiedPilotLock{}, errors.New("pilot lock: pilot artifact missing frozen_manifest")
	}
	var frozen capture.Manifest
	if err := json.Unmarshal(art.Manifest.FrozenManifest, &frozen); err != nil {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: parse pilot frozen_manifest: %w", err)
	}
	if !manifestsEqual(*manifest, frozen) {
		return VerifiedPilotLock{}, errors.New("pilot lock: pilot frozen_manifest does not match confirmation manifest")
	}

	var pilotCases []capture.ManifestCase
	pilotCaseSet := make(map[string]bool)
	for _, c := range manifest.Cases {
		if c.Split == "pilot" && c.Scored {
			if strings.TrimSpace(c.ID) == "" || pilotCaseSet[c.ID] {
				return VerifiedPilotLock{}, fmt.Errorf("pilot lock: invalid or duplicate pilot case ID %q in manifest", c.ID)
			}
			pilotCases = append(pilotCases, c)
			pilotCaseSet[c.ID] = true
		}
	}
	if len(pilotCases) != 5 {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: expected 5 pilot cases in manifest, found %d", len(pilotCases))
	}

	if len(art.Manifest.Arms) > 0 {
		seenManArm := make(map[capture.Arm]bool, len(capture.AllArms))
		for _, aStr := range art.Manifest.Arms {
			arm := capture.Arm(strings.ToUpper(strings.TrimSpace(aStr)))
			if !capture.ValidArm(arm) || seenManArm[arm] {
				return VerifiedPilotLock{}, fmt.Errorf("pilot lock: invalid or duplicate arm %q in artifact manifest.arms", aStr)
			}
			seenManArm[arm] = true
		}
		if len(seenManArm) != len(capture.AllArms) {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: artifact manifest.arms has %d arms (want %d)", len(seenManArm), len(capture.AllArms))
		}
	}

	if art.Summary.Decision != DecisionAdvance {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: artifact summary decision is %q (want %q)", art.Summary.Decision, DecisionAdvance)
	}
	if art.Summary.Safety.HasViolations() {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: pilot has safety violations: %v", art.Summary.Safety.ViolationReasons())
	}
	if ctrlSummaryArm := strings.TrimSpace(art.Summary.ControlArm); ctrlSummaryArm != "" && !strings.EqualFold(ctrlSummaryArm, string(capture.ArmS0)) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: summary control_arm %q != %q", ctrlSummaryArm, capture.ArmS0)
	}
	if art.Summary.CandidateSelection == nil || !art.Summary.CandidateSelection.Selected {
		return VerifiedPilotLock{}, errors.New("pilot lock: pilot artifact did not select a winning candidate arm")
	}

	chosenArm := capture.Arm(strings.ToUpper(strings.TrimSpace(art.Summary.ChosenArm)))
	if !capture.ValidArm(chosenArm) || chosenArm == capture.ArmS0 {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: invalid chosen_arm %q in pilot artifact", art.Summary.ChosenArm)
	}
	if !strings.EqualFold(strings.TrimSpace(art.Summary.CandidateSelection.ChosenArm), string(chosenArm)) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: summary chosen_arm %q != candidate_selection %q", chosenArm, art.Summary.CandidateSelection.ChosenArm)
	}
	if reqArm := strings.TrimSpace(requestedArm); reqArm != "" && !strings.EqualFold(reqArm, string(chosenArm)) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: requested candidate arm %q != pilot chosen_arm %q", reqArm, chosenArm)
	}

	expectedCells := len(pilotCases) * len(capture.AllArms)
	if len(art.Rows) != expectedCells {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: expected %d rows for exact 1:1 5x5 pilot matrix, got %d", expectedCells, len(art.Rows))
	}

	type cellKey struct {
		clip string
		arm  capture.Arm
	}
	cellRow := make(map[cellKey]TrialRow, expectedCells)
	armRows := make(map[capture.Arm][]TrialRow, len(capture.AllArms))
	s0Passing := 0
	chosenPassing := 0
	for i, r := range art.Rows {
		if r.ExperimentID != "07-pilot" {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: row %s experiment_id=%q != \"07-pilot\"", r.TrialID, r.ExperimentID)
		}
		if strings.HasPrefix(strings.TrimSpace(r.TrialID), "pilot-sens-") {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: unexpected sensitivity row %s mixed into primary 5x5 rows", r.TrialID)
		}
		if r.BackendMode != BackendModeLiveHTTP || r.ClockMode != ClockModePacedRealtime || strings.TrimSpace(r.InputProvenance) == "" || r.InputProvenance == ProvenanceSyntheticOffline {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: row %s lacks live paced consented evidence (backend=%q clock=%q prov=%q)", r.TrialID, r.BackendMode, r.ClockMode, r.InputProvenance)
		}
		if r.SafetyViolation != "" {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: row %s has safety violation %q", r.TrialID, r.SafetyViolation)
		}
		if !pilotCaseSet[r.ClipID] {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: unexpected/extra clip_id %q in row %s", r.ClipID, r.TrialID)
		}
		rowArm := capture.Arm(strings.ToUpper(strings.TrimSpace(r.Arm)))
		if !capture.ValidArm(rowArm) {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: unexpected/invalid arm %q in row %s", r.Arm, r.TrialID)
		}
		if r.CutoffCount < 0 || r.GapCount < 0 ||
			!isFiniteNonNeg(r.ASRBusyMS) || !isFiniteNonNeg(r.LLMBusyMS) ||
			!isFiniteNonNeg(r.UsefulQwenLeadMS) || !isFiniteNonNeg(r.DiscardedASRMS) ||
			!isFiniteNonNeg(r.DiscardedLLMMS) || !isFiniteNonNeg(r.SlotBlockingMS) {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: row %s contains invalid/non-finite numeric metric", r.TrialID)
		}
		if r.LatencyMS != nil && !isFiniteNonNeg(*r.LatencyMS) {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: row %s has non-finite or negative latency_ms=%v", r.TrialID, *r.LatencyMS)
		}
		if r.PhraseOnsetProxyMS != nil && !isFiniteNonNeg(*r.PhraseOnsetProxyMS) {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: row %s has non-finite or negative phrase_onset_proxy_ms=%v", r.TrialID, *r.PhraseOnsetProxyMS)
		}

		key := cellKey{clip: r.ClipID, arm: rowArm}
		if _, dup := cellRow[key]; dup {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: duplicate 5x5 pilot cell clip=%s arm=%s at row index %d", r.ClipID, rowArm, i)
		}
		cellRow[key] = r
		armRows[rowArm] = append(armRows[rowArm], r)

		if rowArm == capture.ArmS0 {
			if !r.IsValidOutcome() || !r.HasMeasuredPlayback() {
				return VerifiedPilotLock{}, fmt.Errorf("pilot lock: S0 control row %s did not pass with measured playback (valid=%t measured=%t)", r.TrialID, r.IsValidOutcome(), r.HasMeasuredPlayback())
			}
			s0Passing++
		}
		if rowArm == chosenArm {
			if !r.IsValidOutcome() || !r.HasMeasuredPlayback() {
				return VerifiedPilotLock{}, fmt.Errorf("pilot lock: chosen arm %s row %s did not pass with measured playback (valid=%t measured=%t)", chosenArm, r.TrialID, r.IsValidOutcome(), r.HasMeasuredPlayback())
			}
			chosenPassing++
		}
	}
	if len(cellRow) != expectedCells {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: expected %d distinct 5x5 cells, found %d", expectedCells, len(cellRow))
	}
	for _, c := range pilotCases {
		for _, arm := range capture.AllArms {
			if _, ok := cellRow[cellKey{clip: c.ID, arm: arm}]; !ok {
				return VerifiedPilotLock{}, fmt.Errorf("pilot lock: incomplete 5x5 pilot matrix missing clip=%s arm=%s", c.ID, arm)
			}
		}
	}
	if s0Passing != len(pilotCases) || chosenPassing != len(pilotCases) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: expected %d passing measured rows on S0 (%d) and %s (%d)", len(pilotCases), s0Passing, chosenArm, chosenPassing)
	}

	// Recompute arm summaries, paired gains, and candidate selection strictly from verified rows.
	if len(art.Summary.Arms) != len(capture.AllArms) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: summary.arms must contain %d arms, got %d", len(capture.AllArms), len(art.Summary.Arms))
	}
	recomputedS0 := SummarizeArm(string(capture.ArmS0), armRows[capture.ArmS0], 0)
	recomputedS0.CombinedBusyRatioVsS0 = 1.0
	if err := verifySummaryArmMatches("S0", art.Summary.Arms[string(capture.ArmS0)], recomputedS0); err != nil {
		return VerifiedPilotLock{}, err
	}

	var recomputedCandidates []PilotCandidate
	var candidateArms []capture.Arm
	recomputedBoots := make(map[capture.Arm]BootstrapResult, len(capture.AllArms)-1)
	const gainTolMS = 1e-6

	for _, arm := range capture.AllArms {
		if arm == capture.ArmS0 {
			continue
		}
		candidateArms = append(candidateArms, arm)
		recomputedArm := SummarizeArm(string(arm), armRows[arm], recomputedS0.MedianCombinedBusyMS)
		sumArm, ok := art.Summary.Arms[string(arm)]
		if !ok {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: summary.arms missing arm %s", arm)
		}
		if err := verifySummaryArmMatches(string(arm), sumArm, recomputedArm); err != nil {
			return VerifiedPilotLock{}, err
		}

		pairs := make([]ClusterPair, 0, len(pilotCases))
		for _, c := range pilotCases {
			ctrl := cellRow[cellKey{clip: c.ID, arm: capture.ArmS0}]
			trt := cellRow[cellKey{clip: c.ID, arm: arm}]
			ctrlMS, trtMS := FailurePenaltyMS, FailurePenaltyMS
			if ctrl.LatencyMS != nil {
				ctrlMS = *ctrl.LatencyMS
			}
			if trt.LatencyMS != nil {
				trtMS = *trt.LatencyMS
			}
			pairs = append(pairs, ClusterPair{
				ClipID:         c.ID,
				SourceCluster:  c.SourceCluster,
				Category:       classifyConfirmCategory(c),
				ControlMS:      ctrlMS,
				TreatmentMS:    trtMS,
				ControlValid:   ctrl.IsValidOutcome() && ctrl.HasMeasuredPlayback(),
				TreatmentValid: trt.IsValidOutcome() && trt.HasMeasuredPlayback(),
				DriftFlagged:   ctrl.DriftFlagged || trt.DriftFlagged,
			})
		}
		draws := 100
		seed := int64(1)
		if arm == chosenArm && art.Summary.Bootstrap != nil && art.Summary.Bootstrap.Draws > 0 {
			draws = art.Summary.Bootstrap.Draws
			seed = art.Summary.Bootstrap.Seed
		}
		boot := ClusterPairedBootstrapCI(pairs, draws, seed)
		recomputedBoots[arm] = boot

		newCutoffs := recomputedArm.CutoffCount - recomputedS0.CutoffCount
		if newCutoffs < 0 {
			newCutoffs = 0
		}
		aheadOfFinal := recomputedArm.PreviewHitCount > 0 && (recomputedArm.UsefulQwenLeadMS > 0 || recomputedArm.PreviewHitCount > recomputedArm.NoProgressPromotions)
		recomputedCandidates = append(recomputedCandidates, PilotCandidate{
			Arm:                string(arm),
			MedianPairedGainMS: boot.MedianGainMS,
			NewCutoffs:         newCutoffs,
			AheadOfFinalWork:   aheadOfFinal,
		})
	}

	recomputedSel := SelectPilotCandidate(recomputedCandidates)
	if !recomputedSel.Selected {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: row-recomputed candidate selection failed to select a winning arm (%s)", recomputedSel.Reason)
	}
	if !strings.EqualFold(recomputedSel.ChosenArm, string(chosenArm)) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: summary chosen_arm %q contradicts row-recomputed selection %q (%s)", chosenArm, recomputedSel.ChosenArm, recomputedSel.Reason)
	}
	gotEligible := append([]string(nil), art.Summary.CandidateSelection.EligibleArms...)
	wantEligible := append([]string(nil), recomputedSel.EligibleArms...)
	slices.Sort(gotEligible)
	slices.Sort(wantEligible)
	if !slices.Equal(gotEligible, wantEligible) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: summary candidate_selection.eligible_arms %v contradicts row-recomputed %v", gotEligible, wantEligible)
	}

	chosenBoot := recomputedBoots[chosenArm]
	if !isFiniteFloat(chosenBoot.MedianGainMS) || chosenBoot.MedianGainMS <= 0 {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: row-recomputed paired median gain for %s is %.2f ms (must be > 0)", chosenArm, chosenBoot.MedianGainMS)
	}
	if art.Summary.Bootstrap == nil || art.Summary.Bootstrap.PairCount != len(pilotCases) || art.Summary.Bootstrap.Draws <= 0 {
		return VerifiedPilotLock{}, errors.New("pilot lock: pilot summary missing valid bootstrap over all 5 pilot clips")
	}
	bs := art.Summary.Bootstrap
	if !isFiniteFloat(bs.FailurePenaltyMS) ||
		!isFiniteFloat(bs.MedianGainMS) || !isFiniteFloat(bs.MeanGainMS) ||
		!isFiniteFloat(bs.MinGainMS) || !isFiniteFloat(bs.MaxGainMS) ||
		!isFiniteFloat(bs.Low95) || !isFiniteFloat(bs.High95) ||
		!isFiniteFloat(bs.ValidPairsOnly.MedianGainMS) || !isFiniteFloat(bs.ValidPairsOnly.MeanGainMS) ||
		!isFiniteFloat(bs.ValidPairsOnly.MinGainMS) || !isFiniteFloat(bs.ValidPairsOnly.MaxGainMS) ||
		!isFiniteFloat(bs.ValidPairsOnly.Low95) || !isFiniteFloat(bs.ValidPairsOnly.High95) ||
		bs.MedianGainMS <= 0 {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: pilot bootstrap contains invalid/non-positive gain (median=%v)", bs.MedianGainMS)
	}
	if bs.Draws != chosenBoot.Draws ||
		bs.Seed != chosenBoot.Seed ||
		bs.PairCount != chosenBoot.PairCount ||
		bs.ClusterCount != chosenBoot.ClusterCount ||
		bs.ValidPairCount != chosenBoot.ValidPairCount ||
		bs.ValidClusterCount != chosenBoot.ValidClusterCount ||
		bs.IntervalAboveZero != chosenBoot.IntervalAboveZero ||
		!approxEqualFloat(bs.FailurePenaltyMS, chosenBoot.FailurePenaltyMS, gainTolMS) ||
		!approxEqualFloat(bs.MedianGainMS, chosenBoot.MedianGainMS, gainTolMS) ||
		!approxEqualFloat(bs.MeanGainMS, chosenBoot.MeanGainMS, gainTolMS) ||
		!approxEqualFloat(bs.MinGainMS, chosenBoot.MinGainMS, gainTolMS) ||
		!approxEqualFloat(bs.MaxGainMS, chosenBoot.MaxGainMS, gainTolMS) ||
		!approxEqualFloat(bs.Low95, chosenBoot.Low95, gainTolMS) ||
		!approxEqualFloat(bs.High95, chosenBoot.High95, gainTolMS) ||
		bs.ValidPairsOnly.PairCount != chosenBoot.ValidPairsOnly.PairCount ||
		bs.ValidPairsOnly.ClusterCount != chosenBoot.ValidPairsOnly.ClusterCount ||
		bs.ValidPairsOnly.IntervalAboveZero != chosenBoot.ValidPairsOnly.IntervalAboveZero ||
		!approxEqualFloat(bs.ValidPairsOnly.MedianGainMS, chosenBoot.ValidPairsOnly.MedianGainMS, gainTolMS) ||
		!approxEqualFloat(bs.ValidPairsOnly.MeanGainMS, chosenBoot.ValidPairsOnly.MeanGainMS, gainTolMS) ||
		!approxEqualFloat(bs.ValidPairsOnly.MinGainMS, chosenBoot.ValidPairsOnly.MinGainMS, gainTolMS) ||
		!approxEqualFloat(bs.ValidPairsOnly.MaxGainMS, chosenBoot.ValidPairsOnly.MaxGainMS, gainTolMS) ||
		!approxEqualFloat(bs.ValidPairsOnly.Low95, chosenBoot.ValidPairsOnly.Low95, gainTolMS) ||
		!approxEqualFloat(bs.ValidPairsOnly.High95, chosenBoot.ValidPairsOnly.High95, gainTolMS) {
		return VerifiedPilotLock{}, fmt.Errorf("pilot lock: contradictory bootstrap summary (reported median=%.2f mean=%.2f interval=%t vs recomputed median=%.2f mean=%.2f interval=%t)",
			bs.MedianGainMS, bs.MeanGainMS, bs.IntervalAboveZero, chosenBoot.MedianGainMS, chosenBoot.MeanGainMS, chosenBoot.IntervalAboveZero)
	}
	if len(bs.IndividualGainsMS) > 0 {
		if len(bs.IndividualGainsMS) != len(chosenBoot.IndividualGainsMS) {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: bootstrap individual_gains_ms len=%d != expected %d", len(bs.IndividualGainsMS), len(chosenBoot.IndividualGainsMS))
		}
		for i := range chosenBoot.IndividualGainsMS {
			if !approxEqualFloat(bs.IndividualGainsMS[i], chosenBoot.IndividualGainsMS[i], gainTolMS) {
				return VerifiedPilotLock{}, fmt.Errorf("pilot lock: bootstrap individual_gains_ms[%d]=%.2f contradicts row-recomputed %.2f", i, bs.IndividualGainsMS[i], chosenBoot.IndividualGainsMS[i])
			}
		}
	}

	var manifestPin string
	if strings.TrimSpace(manifestPath) != "" {
		pin, err := ComputeFileSHA256(manifestPath)
		if err != nil {
			return VerifiedPilotLock{}, fmt.Errorf("pilot lock: hash manifest %q: %w", manifestPath, err)
		}
		manifestPin = pin
	}

	return finalizeVerifiedPilotLock(
		fromArtifact,
		chosenArm,
		candidateArms,
		campaign,
		manifestPin,
		strings.TrimSpace(graphPin),
		artifactDir,
		artifactDigest,
		frozen,
		receipt,
	)
}

func verifySummaryArmMatches(name string, got, want ArmSummary) error {
	if got.Arm != "" && !strings.EqualFold(got.Arm, name) {
		return fmt.Errorf("pilot lock: summary.arms[%s].arm=%q mismatch", name, got.Arm)
	}
	if got.HasMeasuredPlayback() != want.HasMeasuredPlayback() ||
		got.LatencyBasis != want.LatencyBasis ||
		got.AttemptedCount != want.AttemptedCount ||
		got.ValidCount != want.ValidCount ||
		got.FailureCount != want.FailureCount ||
		got.TimeoutCount != want.TimeoutCount ||
		got.DriftFlaggedCount != want.DriftFlaggedCount ||
		got.MeasuredPlaybackCount != want.MeasuredPlaybackCount ||
		got.PromotionUnavailableCount != want.PromotionUnavailableCount ||
		got.PhraseOnsetProxyCount != want.PhraseOnsetProxyCount ||
		got.PreviewAttemptCount != want.PreviewAttemptCount ||
		got.PreviewHitCount != want.PreviewHitCount ||
		got.RevokedCount != want.RevokedCount ||
		got.NoProgressPromotions != want.NoProgressPromotions ||
		got.InputBytes != want.InputBytes ||
		got.PeakRAMBytes != want.PeakRAMBytes ||
		got.AudibleGaps != want.AudibleGaps ||
		got.CutoffCount != want.CutoffCount {
		return fmt.Errorf("pilot lock: summary.arms[%s] counts/flags contradict verified rows (got att=%d val=%d fail=%d to=%d drift=%d meas=%d hits=%d rev=%d noprog=%d gaps=%d cutoffs=%d vs want att=%d val=%d fail=%d to=%d drift=%d meas=%d hits=%d rev=%d noprog=%d gaps=%d cutoffs=%d)",
			name,
			got.AttemptedCount, got.ValidCount, got.FailureCount, got.TimeoutCount, got.DriftFlaggedCount, got.MeasuredPlaybackCount,
			got.PreviewHitCount, got.RevokedCount, got.NoProgressPromotions, got.AudibleGaps, got.CutoffCount,
			want.AttemptedCount, want.ValidCount, want.FailureCount, want.TimeoutCount, want.DriftFlaggedCount, want.MeasuredPlaybackCount,
			want.PreviewHitCount, want.RevokedCount, want.NoProgressPromotions, want.AudibleGaps, want.CutoffCount)
	}
	if got.P95ExploratoryNote != "" && got.P95ExploratoryNote != want.P95ExploratoryNote {
		return fmt.Errorf("pilot lock: summary.arms[%s].p95_exploratory_note=%q != %q", name, got.P95ExploratoryNote, want.P95ExploratoryNote)
	}
	if (got.MeasuredTokens == nil) != (want.MeasuredTokens == nil) ||
		(got.MeasuredTokens != nil && *got.MeasuredTokens != *want.MeasuredTokens) {
		return fmt.Errorf("pilot lock: summary.arms[%s].measured_tokens contradicts verified rows", name)
	}
	const tol = 1e-6
	if !approxEqualFloat(got.P50MS, want.P50MS, tol) ||
		!approxEqualFloat(got.ExploratoryP95MS, want.ExploratoryP95MS, tol) ||
		!approxEqualFloat(got.MeanMS, want.MeanMS, tol) ||
		!approxEqualFloat(got.MaxMS, want.MaxMS, tol) ||
		!approxEqualFloat(got.ValidP50MS, want.ValidP50MS, tol) ||
		!approxEqualFloat(got.ValidExploratoryP95MS, want.ValidExploratoryP95MS, tol) ||
		!approxEqualFloat(got.ValidMeanMS, want.ValidMeanMS, tol) ||
		!approxEqualFloat(got.ValidMaxMS, want.ValidMaxMS, tol) ||
		!approxEqualFloat(got.PhraseOnsetProxyP50MS, want.PhraseOnsetProxyP50MS, tol) ||
		!approxEqualFloat(got.PhraseOnsetProxyExploratoryP95MS, want.PhraseOnsetProxyExploratoryP95MS, tol) ||
		!approxEqualFloat(got.PhraseOnsetProxyMeanMS, want.PhraseOnsetProxyMeanMS, tol) ||
		!approxEqualFloat(got.PhraseOnsetProxyMaxMS, want.PhraseOnsetProxyMaxMS, tol) ||
		!approxEqualFloat(got.PreviewHitRate, want.PreviewHitRate, tol) ||
		!approxEqualFloat(got.RevokedFraction, want.RevokedFraction, tol) ||
		!approxEqualFloat(got.UsefulQwenLeadMS, want.UsefulQwenLeadMS, tol) ||
		!approxEqualFloat(got.MedianCombinedBusyMS, want.MedianCombinedBusyMS, tol) ||
		!approxEqualFloat(got.MeanCombinedBusyMS, want.MeanCombinedBusyMS, tol) ||
		!approxEqualFloat(got.MaxCombinedBusyMS, want.MaxCombinedBusyMS, tol) ||
		!approxEqualFloat(got.CombinedBusyRatioVsS0, want.CombinedBusyRatioVsS0, tol) ||
		!approxEqualFloat(got.DiscardedASRMS, want.DiscardedASRMS, tol) ||
		!approxEqualFloat(got.DiscardedQwenMS, want.DiscardedQwenMS, tol) ||
		!approxEqualFloat(got.SlotBlockingMS, want.SlotBlockingMS, tol) {
		return fmt.Errorf("pilot lock: summary.arms[%s] float metrics contradict verified rows (got p50=%.2f p95=%.2f mean=%.2f max=%.2f hitrate=%.3f lead=%.2f busy=%.2f vs recomputed p50=%.2f p95=%.2f mean=%.2f max=%.2f hitrate=%.3f lead=%.2f busy=%.2f)",
			name,
			got.P50MS, got.ExploratoryP95MS, got.MeanMS, got.MaxMS, got.PreviewHitRate, got.UsefulQwenLeadMS, got.MedianCombinedBusyMS,
			want.P50MS, want.ExploratoryP95MS, want.MeanMS, want.MaxMS, want.PreviewHitRate, want.UsefulQwenLeadMS, want.MedianCombinedBusyMS)
	}
	if name == string(capture.ArmS0) && (got.FailureCount > 0 || !got.HasMeasuredPlayback()) {
		return fmt.Errorf("pilot lock: S0 summary lacks clean passing measured playback evidence (failures=%d)", got.FailureCount)
	}
	return nil
}

func manifestsEqual(a, b capture.Manifest) bool {
	na := normalizeManifestForCompare(a)
	nb := normalizeManifestForCompare(b)
	return reflect.DeepEqual(na, nb)
}

func normalizeManifestForCompare(m capture.Manifest) capture.Manifest {
	out := m
	if len(out.Splits) == 0 {
		out.Splits = nil
	}
	cases := make([]capture.ManifestCase, len(m.Cases))
	for i, c := range m.Cases {
		if len(c.PausesMS) == 0 {
			c.PausesMS = nil
		}
		if len(c.SupersededFacts) == 0 {
			c.SupersededFacts = nil
		}
		cases[i] = c
	}
	out.Cases = cases
	return out
}

func resolvePilotArtifactDir(receiptPath, explicitDir string, searchRoots []string, artifactRelDir string) (string, error) {
	if exp := strings.TrimSpace(explicitDir); exp != "" {
		if !hasPilotArtifactFiles(exp) {
			return "", fmt.Errorf("pilot lock: explicit pilot artifact directory %q missing required artifact files", exp)
		}
		return filepath.Clean(exp), nil
	}

	rawRel := strings.TrimSpace(artifactRelDir)
	var cleanedRel string
	if rawRel != "" {
		cleanedRel = filepath.Clean(filepath.FromSlash(rawRel))
		if filepath.IsAbs(cleanedRel) || cleanedRel == ".." || strings.HasPrefix(cleanedRel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("pilot lock: unsafe artifact_rel_dir %q in pilot receipt", artifactRelDir)
		}
	}

	var candidates []string
	addCand := func(p string) {
		c := filepath.Clean(p)
		for _, prev := range candidates {
			if prev == c {
				return
			}
		}
		candidates = append(candidates, c)
	}

	for _, root := range searchRoots {
		r := strings.TrimSpace(root)
		if r == "" {
			continue
		}
		if cleanedRel != "" && cleanedRel != "." {
			addCand(filepath.Join(r, cleanedRel))
		}
	}

	recDir := filepath.Dir(filepath.Clean(receiptPath))
	if cleanedRel != "" && cleanedRel != "." {
		addCand(filepath.Join(recDir, cleanedRel))
		if strings.HasSuffix(filepath.ToSlash(recDir), "/"+filepath.ToSlash(cleanedRel)) || filepath.ToSlash(recDir) == filepath.ToSlash(cleanedRel) {
			addCand(recDir)
		}
	}
	addCand(recDir)

	for _, cand := range candidates {
		if hasPilotArtifactFiles(cand) {
			return cand, nil
		}
	}
	return "", fmt.Errorf("pilot lock: could not locate pilot artifact directory from receipt %q (artifact_rel_dir=%q); pass --pilot-dir or keep artifact alongside receipt", receiptPath, artifactRelDir)
}

func hasPilotArtifactFiles(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, name := range []string{"manifest.json", "summary.json", "rows.jsonl", "report.md"} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || st.IsDir() {
			return false
		}
	}
	return true
}

// isValidSHA256Pin checks whether ref uses the canonical "sha256:<64 hex>" format.
func isValidSHA256Pin(ref string) bool {
	trimmed := strings.TrimSpace(ref)
	if !strings.HasPrefix(trimmed, "sha256:") {
		return false
	}
	hexPart := strings.TrimPrefix(trimmed, "sha256:")
	if len(hexPart) != 64 {
		return false
	}
	_, err := hex.DecodeString(hexPart)
	return err == nil
}

// LoadAndAttachPilotReceipt loads a NodeExecReceipt from req.PilotReceiptPath (if set),
// cryptographically verifies the passing 5x5 live pilot receipt and underlying artifact
// (when live confirmation applies), and merges it into req.ParentContracts.
func LoadAndAttachPilotReceipt(req *NodeExecRequest) error {
	if req == nil {
		return errors.New("exec-node: request is nil")
	}
	p := strings.TrimSpace(req.PilotReceiptPath)
	if p == "" {
		return nil
	}
	for _, existing := range req.ParentContracts {
		if strings.TrimSpace(existing.ParentID) == "07-pilot" {
			return errors.New("exec-node: duplicate 07-pilot parent contract supplied alongside pilot_receipt_path")
		}
	}

	isLive := req.Live.Enabled || req.ExecutionMode == ExecutionModeLivePaced
	if isLive {
		lock, err := VerifyLivePilotLock(PilotLockVerifyOptions{
			PilotReceiptPath: p,
			PilotArtifactDir: req.PilotArtifactDir,
			SearchRoots:      []string{req.OutDir},
			ExpectedManifest: req.ManifestPath,
			ExpectedGraph:    req.GraphPath,
			ExpectedCampaign: req.Campaign,
			RequestedArm:     req.LockedArm,
		})
		if err != nil {
			return err
		}
		req.ParentContracts = append(req.ParentContracts, ParentContractInput{
			ParentID:         "07-pilot",
			Decision:         lock.Receipt.Decision,
			Candidate:        string(lock.VerifiedChosenArm()),
			VerifiedFallback: lock.Receipt.VerifiedFallback,
			Pin:              lock.Receipt.PolicyPin,
			EdgeKind:         EdgeRequiresWin,
			ArtifactDigest:   lock.VerifiedArtifactDigest(),
			ArtifactDir:      lock.VerifiedArtifactDir(),
			PilotReceiptPath: p,
			Campaign:         lock.VerifiedCampaign(),
			ManifestPin:      lock.VerifiedManifestPin(),
		})
		return nil
	}

	raw, err := os.ReadFile(p)
	if err != nil {
		return fmt.Errorf("exec-node: read pilot receipt %q: %w", p, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var pr NodeExecReceipt
	if err := dec.Decode(&pr); err != nil {
		return fmt.Errorf("exec-node: parse pilot receipt %q: %w", p, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("exec-node: parse pilot receipt %q: trailing data after JSON", p)
	}
	if pr.SchemaVersion != NodeExecSchemaVersion {
		return fmt.Errorf("exec-node: pilot receipt schema_version %q != %q", pr.SchemaVersion, NodeExecSchemaVersion)
	}
	if !pr.RunFinished {
		return errors.New("exec-node: pilot receipt run_finished is false")
	}
	if strings.TrimSpace(pr.NodeID) != "07-pilot" {
		return fmt.Errorf("exec-node: pilot receipt node_id %q != \"07-pilot\"", pr.NodeID)
	}
	if pr.Decision != DecisionAdvance {
		return fmt.Errorf("exec-node: pilot receipt decision is %q (want %q)", pr.Decision, DecisionAdvance)
	}
	arm := capture.Arm(strings.ToUpper(strings.TrimSpace(pr.ChosenArm)))
	if !capture.ValidArm(arm) || arm == capture.ArmS0 {
		return fmt.Errorf("exec-node: pilot receipt missing valid chosen treatment arm (got %q)", pr.ChosenArm)
	}
	if !isValidSHA256Pin(pr.ArtifactDigest) {
		return fmt.Errorf("exec-node: pilot receipt missing valid sha256 artifact_digest (got %q)", pr.ArtifactDigest)
	}
	req.ParentContracts = append(req.ParentContracts, ParentContractInput{
		ParentID:         "07-pilot",
		Decision:         pr.Decision,
		Candidate:        string(arm),
		VerifiedFallback: pr.VerifiedFallback,
		Pin:              pr.PolicyPin,
		EdgeKind:         EdgeRequiresWin,
		ArtifactDigest:   pr.ArtifactDigest,
		ArtifactDir:      strings.TrimSpace(req.PilotArtifactDir),
		PilotReceiptPath: p,
		Campaign:         strings.TrimSpace(pr.Campaign),
		ManifestPin:      strings.TrimSpace(pr.ManifestPin),
	})
	return nil
}
