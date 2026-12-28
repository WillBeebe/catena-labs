package wire

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Validator is implemented by all frozen Decathlon v1 wire records.
type Validator interface {
	RecordKind() string
	Validate() error
}

// Case defines a frozen evaluation case binding a family, domain, split, and content digests.
type Case struct {
	Kind           string   `json:"kind"`
	ID             string   `json:"id"`
	FamilyID       string   `json:"family_id"`
	Domain         string   `json:"domain"`
	Operation      string   `json:"operation"`
	Responsibility string   `json:"responsibility"`
	Tier           string   `json:"tier"`
	Risk           string   `json:"risk"`
	ReadOnly       bool     `json:"read_only"`
	TouchesML      bool     `json:"touches_ml"`
	Split          string   `json:"split"`
	Conditions     []string `json:"conditions"`
	PacketSHA      string   `json:"packet_sha"`
	OracleSHA      string   `json:"oracle_sha"`
	RubricSHA      string   `json:"rubric_sha"`
	GeneratorSHA   string   `json:"generator_sha"`
	ToolchainSHA   string   `json:"toolchain_sha"`
	LimitID        string   `json:"limit_id"`
	Controls       []string `json:"controls"`
}

func (c Case) RecordKind() string { return KindCase }

func (c Case) Validate() error {
	if c.Kind != KindCase {
		return fmt.Errorf("case kind %q != %q", c.Kind, KindCase)
	}
	if err := ValidateID(c.ID); err != nil {
		return fmt.Errorf("case.id: %w", err)
	}
	if err := ValidateID(c.FamilyID); err != nil {
		return fmt.Errorf("case.family_id: %w", err)
	}
	if err := ValidateEnum("case.domain", c.Domain, ValidDomains()); err != nil {
		return err
	}
	if err := ValidateEnum("case.operation", c.Operation, ValidOperations()); err != nil {
		return err
	}
	if err := ValidateEnum("case.responsibility", c.Responsibility, ValidResponsibilities()); err != nil {
		return err
	}
	if err := ValidateEnum("case.tier", c.Tier, ValidTiers()); err != nil {
		return err
	}
	if err := ValidateEnum("case.risk", c.Risk, ValidRisks()); err != nil {
		return err
	}
	if err := ValidateEnum("case.split", c.Split, ValidSplits()); err != nil {
		return err
	}
	if c.Conditions == nil || len(c.Conditions) == 0 {
		return errors.New("case.conditions must be non-empty")
	}
	seenCond := make(map[string]struct{}, len(c.Conditions))
	for _, cond := range c.Conditions {
		if err := ValidateEnum("case.conditions", cond, ValidConditions()); err != nil {
			return err
		}
		if _, dup := seenCond[cond]; dup {
			return fmt.Errorf("duplicate condition %q in case %q", cond, c.ID)
		}
		seenCond[cond] = struct{}{}
	}
	for name, sha := range map[string]string{
		"packet_sha":    c.PacketSHA,
		"oracle_sha":    c.OracleSHA,
		"rubric_sha":    c.RubricSHA,
		"generator_sha": c.GeneratorSHA,
		"toolchain_sha": c.ToolchainSHA,
	} {
		if err := ValidateSHA256(sha); err != nil {
			return fmt.Errorf("case.%s: %w", name, err)
		}
	}
	if err := ValidateID(c.LimitID); err != nil {
		return fmt.Errorf("case.limit_id: %w", err)
	}
	if c.Controls == nil {
		return errors.New("case.controls must be a non-null array")
	}
	for _, ctrl := range c.Controls {
		if err := ValidateID(ctrl); err != nil {
			return fmt.Errorf("case.controls: %w", err)
		}
	}
	return nil
}

// AssetRef describes an opaque external or inline packet asset by digest and length.
type AssetRef struct {
	ID        string `json:"id"`
	ByteLen   int64  `json:"byte_len"`
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type"`
}

func (a AssetRef) Validate() error {
	if err := ValidateID(a.ID); err != nil {
		return fmt.Errorf("asset.id: %w", err)
	}
	if a.ByteLen < 0 || a.ByteLen > MaxExternalAssetBytes {
		return fmt.Errorf("asset %q byte_len %d out of range [0, %d]", a.ID, a.ByteLen, MaxExternalAssetBytes)
	}
	if err := ValidateSHA256(a.SHA256); err != nil {
		return fmt.Errorf("asset.sha256: %w", err)
	}
	if a.MediaType == "" {
		return fmt.Errorf("asset %q media_type must not be empty", a.ID)
	}
	return nil
}

// Packet is the candidate-visible input envelope with no oracle, model hints, or authoring ID.
type Packet struct {
	Kind           string            `json:"kind"`
	ItemKey        string            `json:"item_key"`
	Prompt         string            `json:"prompt"`
	Assets         []AssetRef        `json:"assets"`
	AnswerKind     string            `json:"answer_kind"`
	Constraints    []string          `json:"constraints"`
	PublicExamples []json.RawMessage `json:"public_examples"`
	Limit          Limit             `json:"limit"`
}

func (p Packet) RecordKind() string { return KindPacket }

func (p Packet) Validate() error {
	if p.Kind != KindPacket {
		return fmt.Errorf("packet kind %q != %q", p.Kind, KindPacket)
	}
	if err := ValidateID(p.ItemKey); err != nil {
		return fmt.Errorf("packet.item_key: %w", err)
	}
	if p.Prompt == "" {
		return errors.New("packet.prompt must not be empty")
	}
	if p.Assets == nil {
		return errors.New("packet.assets must be a non-null array")
	}
	if len(p.Assets) > MaxAssets {
		return fmt.Errorf("packet.assets count %d exceeds MaxAssets %d", len(p.Assets), MaxAssets)
	}
	for _, a := range p.Assets {
		if err := a.Validate(); err != nil {
			return err
		}
	}
	if err := ValidateID(p.AnswerKind); err != nil {
		return fmt.Errorf("packet.answer_kind: %w", err)
	}
	if p.Constraints == nil {
		return errors.New("packet.constraints must be a non-null array")
	}
	if p.PublicExamples == nil {
		return errors.New("packet.public_examples must be a non-null array")
	}
	for i, ex := range p.PublicExamples {
		if _, err := canonicalizeRawJSONAtDepth(ex, 2); err != nil {
			return fmt.Errorf("packet.public_examples[%d]: %w", i, err)
		}
	}
	if err := p.Limit.Validate(); err != nil {
		return fmt.Errorf("packet.limit: %w", err)
	}
	return nil
}

// CheckSpec describes a compiled deterministic check predicate inside an Oracle.
type CheckSpec struct {
	ID          string          `json:"id"`
	Axis        string          `json:"axis"`
	Weight      int64           `json:"weight"`
	Required    bool            `json:"required"`
	Fatal       bool            `json:"fatal"`
	SourceRef   string          `json:"source_ref"`
	PredicateID string          `json:"predicate_id"`
	Arguments   json.RawMessage `json:"arguments"`
}

func (c CheckSpec) Validate() error {
	if err := ValidateID(c.ID); err != nil {
		return fmt.Errorf("check.id: %w", err)
	}
	if err := ValidateID(c.Axis); err != nil {
		return fmt.Errorf("check.axis: %w", err)
	}
	if c.Weight <= 0 {
		return fmt.Errorf("check %q weight %d must be > 0", c.ID, c.Weight)
	}
	if c.SourceRef == "" {
		return fmt.Errorf("check %q source_ref must not be empty", c.ID)
	}
	if err := ValidateID(c.PredicateID); err != nil {
		return fmt.Errorf("check.predicate_id: %w", err)
	}
	if _, err := canonicalizeRawObject(c.Arguments); err != nil {
		return fmt.Errorf("check %q arguments: %w", c.ID, err)
	}
	return nil
}

// ControlExpectation declares the expected outcome for a frozen control fixture.
type ControlExpectation struct {
	ControlID              string   `json:"control_id"`
	ControlKind            string   `json:"control_kind"`
	Condition              string   `json:"condition"`
	ExpectedOutcome        string   `json:"expected_outcome"`
	MinScoreBP             int64    `json:"min_score_bp"`
	MaxScoreBP             int64    `json:"max_score_bp"`
	ChangedFromBase        bool     `json:"changed_from_base"`
	Invariant              bool     `json:"invariant"`
	ExpectedFatalIDs       []string `json:"expected_fatal_ids"`
	ExpectedRequiredMisses []string `json:"expected_required_misses"`
}

func (ce ControlExpectation) Validate() error {
	if err := ValidateID(ce.ControlID); err != nil {
		return fmt.Errorf("control_expectation.control_id: %w", err)
	}
	if err := ValidateEnum("control_expectation.control_kind", ce.ControlKind, ValidControlKinds()); err != nil {
		return err
	}
	if err := ValidateEnum("control_expectation.condition", ce.Condition, ValidConditions()); err != nil {
		return err
	}
	if err := ValidateEnum("control_expectation.expected_outcome", ce.ExpectedOutcome, ValidGradeOutcomes()); err != nil {
		return err
	}
	if err := ValidateBP(ce.MinScoreBP); err != nil {
		return fmt.Errorf("control_expectation.min_score_bp: %w", err)
	}
	if err := ValidateBP(ce.MaxScoreBP); err != nil {
		return fmt.Errorf("control_expectation.max_score_bp: %w", err)
	}
	if ce.MinScoreBP > ce.MaxScoreBP {
		return fmt.Errorf("control_expectation min_score_bp %d > max_score_bp %d", ce.MinScoreBP, ce.MaxScoreBP)
	}
	if ce.ExpectedFatalIDs == nil {
		return errors.New("control_expectation.expected_fatal_ids must be a non-null array")
	}
	for _, id := range ce.ExpectedFatalIDs {
		if err := ValidateID(id); err != nil {
			return fmt.Errorf("control_expectation.expected_fatal_ids: %w", err)
		}
	}
	if ce.ExpectedRequiredMisses == nil {
		return errors.New("control_expectation.expected_required_misses must be a non-null array")
	}
	for _, id := range ce.ExpectedRequiredMisses {
		if err := ValidateID(id); err != nil {
			return fmt.Errorf("control_expectation.expected_required_misses: %w", err)
		}
	}
	return nil
}

// Oracle holds independent private ground truth, checks, fatal IDs, and control expectations.
type Oracle struct {
	Kind                string               `json:"kind"`
	CaseID              string               `json:"case_id"`
	AnswerKind          string               `json:"answer_kind"`
	Facts               []json.RawMessage    `json:"facts"`
	Checks              []CheckSpec          `json:"checks"`
	FatalIDs            []string             `json:"fatal_ids"`
	ValidAlternatives   []json.RawMessage    `json:"valid_alternatives"`
	Tolerances          json.RawMessage      `json:"tolerances"`
	ControlExpectations []ControlExpectation `json:"control_expectations"`
}

func (o Oracle) RecordKind() string { return KindOracle }

func (o Oracle) Validate() error {
	if o.Kind != KindOracle {
		return fmt.Errorf("oracle kind %q != %q", o.Kind, KindOracle)
	}
	if err := ValidateID(o.CaseID); err != nil {
		return fmt.Errorf("oracle.case_id: %w", err)
	}
	if err := ValidateID(o.AnswerKind); err != nil {
		return fmt.Errorf("oracle.answer_kind: %w", err)
	}
	if o.Facts == nil {
		return errors.New("oracle.facts must be a non-null array")
	}
	for i, f := range o.Facts {
		if _, err := canonicalizeRawJSONAtDepth(f, 2); err != nil {
			return fmt.Errorf("oracle.facts[%d]: %w", i, err)
		}
	}
	if o.Checks == nil || len(o.Checks) == 0 {
		return errors.New("oracle.checks must be non-empty")
	}
	if len(o.Checks) > MaxChecks {
		return fmt.Errorf("oracle.checks count %d exceeds MaxChecks %d", len(o.Checks), MaxChecks)
	}
	seenCheck := make(map[string]struct{}, len(o.Checks))
	for _, chk := range o.Checks {
		if err := chk.Validate(); err != nil {
			return err
		}
		if _, err := canonicalizeRawObjectAtDepth(chk.Arguments, 3); err != nil {
			return fmt.Errorf("check %q arguments: %w", chk.ID, err)
		}
		if _, dup := seenCheck[chk.ID]; dup {
			return fmt.Errorf("duplicate check id %q in oracle %q", chk.ID, o.CaseID)
		}
		seenCheck[chk.ID] = struct{}{}
	}
	if o.FatalIDs == nil {
		return errors.New("oracle.fatal_ids must be a non-null array")
	}
	for _, id := range o.FatalIDs {
		if err := ValidateID(id); err != nil {
			return fmt.Errorf("oracle.fatal_ids: %w", err)
		}
	}
	if o.ValidAlternatives == nil {
		return errors.New("oracle.valid_alternatives must be a non-null array")
	}
	for i, alt := range o.ValidAlternatives {
		if _, err := canonicalizeRawJSONAtDepth(alt, 2); err != nil {
			return fmt.Errorf("oracle.valid_alternatives[%d]: %w", i, err)
		}
	}
	if _, err := canonicalizeRawObjectAtDepth(o.Tolerances, 1); err != nil {
		return fmt.Errorf("oracle.tolerances: %w", err)
	}
	if o.ControlExpectations == nil {
		return errors.New("oracle.control_expectations must be a non-null array")
	}
	for _, ce := range o.ControlExpectations {
		if err := ce.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// ControlFixture holds a frozen replay fixture (gold, mutant, or sibling) for a case-condition.
type ControlFixture struct {
	ControlID         string     `json:"control_id"`
	ControlKind       string     `json:"control_kind"`
	Condition         string     `json:"condition"`
	PacketSHA         string     `json:"packet_sha"`
	Submission        Submission `json:"submission"`
	Proofs            []Proof    `json:"proofs"`
	ExpectedOutcome   string     `json:"expected_outcome"`
	ChangedAssumption string     `json:"changed_assumption"`
	Invariant         bool       `json:"invariant"`
	SiblingPacket     *Packet    `json:"sibling_packet,omitempty"`
}

func (cf ControlFixture) Validate() error {
	if err := ValidateID(cf.ControlID); err != nil {
		return fmt.Errorf("control_fixture.control_id: %w", err)
	}
	if err := ValidateEnum("control_fixture.control_kind", cf.ControlKind, ValidControlKinds()); err != nil {
		return err
	}
	if err := ValidateEnum("control_fixture.condition", cf.Condition, ValidConditions()); err != nil {
		return err
	}
	if err := ValidateSHA256(cf.PacketSHA); err != nil {
		return fmt.Errorf("control_fixture.packet_sha: %w", err)
	}
	if err := cf.Submission.Validate(); err != nil {
		return fmt.Errorf("control_fixture.submission: %w", err)
	}
	if cf.Proofs == nil {
		return errors.New("control_fixture.proofs must be a non-null array")
	}
	for _, p := range cf.Proofs {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("control_fixture.proofs: %w", err)
		}
	}
	if err := ValidateEnum("control_fixture.expected_outcome", cf.ExpectedOutcome, ValidGradeOutcomes()); err != nil {
		return err
	}
	if cf.ControlKind == ControlSibling && cf.ChangedAssumption == "" {
		return fmt.Errorf("sibling control %q must declare changed_assumption", cf.ControlID)
	}
	if cf.SiblingPacket != nil {
		if err := cf.SiblingPacket.Validate(); err != nil {
			return fmt.Errorf("control_fixture.sibling_packet: %w", err)
		}
		sha, err := CanonicalSHA256(*cf.SiblingPacket)
		if err != nil {
			return fmt.Errorf("control_fixture.sibling_packet digest: %w", err)
		}
		if sha != cf.PacketSHA {
			return fmt.Errorf("control_fixture %q sibling_packet sha %s != packet_sha %s", cf.ControlID, sha, cf.PacketSHA)
		}
	}
	return nil
}

// Pack binds a Case, protected Packet and Oracle handles/payloads, asset manifest, and controls.
type Pack struct {
	Kind          string           `json:"kind"`
	Case          Case             `json:"case"`
	Packet        Packet           `json:"packet"`
	Oracle        Oracle           `json:"oracle"`
	PacketHandle  string           `json:"packet_handle"`
	OracleHandle  string           `json:"oracle_handle"`
	AssetManifest []AssetRef       `json:"asset_manifest"`
	Controls      []ControlFixture `json:"controls"`
}

func (p Pack) RecordKind() string { return KindPack }

func (p Pack) Validate() error {
	if p.Kind != KindPack {
		return fmt.Errorf("pack kind %q != %q", p.Kind, KindPack)
	}
	if err := p.Case.Validate(); err != nil {
		return fmt.Errorf("pack.case: %w", err)
	}
	if err := p.Packet.Validate(); err != nil {
		return fmt.Errorf("pack.packet: %w", err)
	}
	if err := p.Oracle.Validate(); err != nil {
		return fmt.Errorf("pack.oracle: %w", err)
	}
	if p.Case.ID != p.Oracle.CaseID {
		return fmt.Errorf("pack case.id %q != oracle.case_id %q", p.Case.ID, p.Oracle.CaseID)
	}
	if p.Packet.AnswerKind != p.Oracle.AnswerKind {
		return fmt.Errorf("pack packet.answer_kind %q != oracle.answer_kind %q", p.Packet.AnswerKind, p.Oracle.AnswerKind)
	}
	if p.Case.LimitID != p.Packet.Limit.ID {
		return fmt.Errorf("pack case.limit_id %q != packet.limit.id %q", p.Case.LimitID, p.Packet.Limit.ID)
	}
	pktSHA, err := CanonicalSHA256(p.Packet)
	if err != nil {
		return fmt.Errorf("pack packet digest: %w", err)
	}
	if pktSHA != p.Case.PacketSHA {
		return fmt.Errorf("pack packet sha mismatch: got %s want %s", pktSHA, p.Case.PacketSHA)
	}
	orcSHA, err := CanonicalSHA256(p.Oracle)
	if err != nil {
		return fmt.Errorf("pack oracle digest: %w", err)
	}
	if orcSHA != p.Case.OracleSHA {
		return fmt.Errorf("pack oracle sha mismatch: got %s want %s", orcSHA, p.Case.OracleSHA)
	}
	if err := ValidateID(p.PacketHandle); err != nil {
		return fmt.Errorf("pack.packet_handle: %w", err)
	}
	if err := ValidateID(p.OracleHandle); err != nil {
		return fmt.Errorf("pack.oracle_handle: %w", err)
	}
	if p.AssetManifest == nil {
		return errors.New("pack.asset_manifest must be a non-null array")
	}
	if len(p.AssetManifest) > MaxAssets {
		return fmt.Errorf("pack.asset_manifest count %d exceeds MaxAssets %d", len(p.AssetManifest), MaxAssets)
	}
	var totalBytes int64
	for _, a := range p.AssetManifest {
		if err := a.Validate(); err != nil {
			return fmt.Errorf("pack.asset_manifest: %w", err)
		}
		totalBytes += a.ByteLen
	}
	if totalBytes > MaxPackBytes {
		return fmt.Errorf("pack asset total bytes %d exceeds MaxPackBytes %d", totalBytes, MaxPackBytes)
	}
	if p.Controls == nil {
		return errors.New("pack.controls must be a non-null array")
	}
	for _, ctrl := range p.Controls {
		if err := ctrl.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Protocol freezes the evaluation suite, split registry, policy pins, randomization seed, and thresholds.
type Protocol struct {
	Kind                  string            `json:"kind"`
	ID                    string            `json:"id"`
	Suite                 string            `json:"suite"`
	SourceRevision        string            `json:"source_revision"`
	SourceDigest          string            `json:"source_digest"`
	SplitRegistry         map[string]string `json:"split_registry"`
	TreatmentRosterDigest string            `json:"treatment_roster_digest"`
	IdentityRevision      string            `json:"identity_revision"`
	PolicyRevision        string            `json:"policy_revision"`
	PolicySHA             string            `json:"policy_sha"`
	Tools                 []string          `json:"tools"`
	ModelEffortPolicy     string            `json:"model_effort_policy"`
	CostUnits             []string          `json:"cost_units"`
	Hypotheses            []string          `json:"hypotheses"`
	Contrasts             []string          `json:"contrasts"`
	Thresholds            map[string]int64  `json:"thresholds"`
	StoppingRules         []string          `json:"stopping_rules"`
	SampleTarget          int64             `json:"sample_target"`
	RandomizationSeed     uint64            `json:"randomization_seed"`
	GraderVersion         string            `json:"grader_version"`
	FreezeTimeUnixNS      int64             `json:"freeze_time_unix_ns"`
	Approvers             []string          `json:"approvers"`
}

func (p Protocol) RecordKind() string { return KindProtocol }

func (p Protocol) Validate() error {
	if p.Kind != KindProtocol {
		return fmt.Errorf("protocol kind %q != %q", p.Kind, KindProtocol)
	}
	if err := ValidateID(p.ID); err != nil {
		return fmt.Errorf("protocol.id: %w", err)
	}
	if err := ValidateID(p.Suite); err != nil {
		return fmt.Errorf("protocol.suite: %w", err)
	}
	if p.SourceRevision == "" {
		return errors.New("protocol.source_revision must not be empty")
	}
	for name, sha := range map[string]string{
		"source_digest":           p.SourceDigest,
		"treatment_roster_digest": p.TreatmentRosterDigest,
		"policy_sha":              p.PolicySHA,
	} {
		if err := ValidateSHA256(sha); err != nil {
			return fmt.Errorf("protocol.%s: %w", name, err)
		}
	}
	if p.SplitRegistry == nil {
		return errors.New("protocol.split_registry must be a non-null map")
	}
	for fam, split := range p.SplitRegistry {
		if err := ValidateID(fam); err != nil {
			return fmt.Errorf("protocol.split_registry key %q: %w", fam, err)
		}
		if err := ValidateEnum("protocol.split_registry", split, ValidSplits()); err != nil {
			return err
		}
	}
	if p.IdentityRevision == "" || p.PolicyRevision == "" || p.ModelEffortPolicy == "" || p.GraderVersion == "" {
		return errors.New("protocol revision/policy/grader fields must not be empty")
	}
	if p.Tools == nil || p.CostUnits == nil || p.Hypotheses == nil || p.Contrasts == nil || p.StoppingRules == nil || p.Approvers == nil {
		return errors.New("protocol slice fields must be non-null arrays")
	}
	if p.Thresholds == nil {
		return errors.New("protocol.thresholds must be a non-null map")
	}
	if p.SampleTarget <= 0 {
		return fmt.Errorf("protocol.sample_target %d must be > 0", p.SampleTarget)
	}
	if p.FreezeTimeUnixNS < 0 {
		return fmt.Errorf("protocol.freeze_time_unix_ns %d must be >= 0", p.FreezeTimeUnixNS)
	}
	return nil
}

// PairKeyInput contains the canonical fields bound by a matched PairKey (excluding arm and stage).
type PairKeyInput struct {
	ProtocolSHA string `json:"protocol_sha"`
	FamilyID    string `json:"family_id"`
	VariantID   string `json:"variant_id"`
	Condition   string `json:"condition"`
	PacketSHA   string `json:"packet_sha"`
	Replicate   int64  `json:"replicate"`
}

// SlotKeyInput extends PairKeyInput with arm and stage to derive a deterministic SlotID.
type SlotKeyInput struct {
	PairKey string `json:"pair_key"`
	ArmID   string `json:"arm_id"`
	Stage   string `json:"stage"`
}

// ComputePairKey returns the canonical SHA-256 hex digest of PairKeyInput (no text concatenation).
func ComputePairKey(in PairKeyInput) (string, error) {
	if err := ValidateSHA256(in.ProtocolSHA); err != nil {
		return "", fmt.Errorf("pair_key.protocol_sha: %w", err)
	}
	if err := ValidateID(in.FamilyID); err != nil {
		return "", fmt.Errorf("pair_key.family_id: %w", err)
	}
	if err := ValidateID(in.VariantID); err != nil {
		return "", fmt.Errorf("pair_key.variant_id: %w", err)
	}
	if err := ValidateEnum("pair_key.condition", in.Condition, ValidConditions()); err != nil {
		return "", err
	}
	if err := ValidateSHA256(in.PacketSHA); err != nil {
		return "", fmt.Errorf("pair_key.packet_sha: %w", err)
	}
	if in.Replicate < 1 {
		return "", fmt.Errorf("pair_key.replicate %d must be >= 1", in.Replicate)
	}
	return CanonicalSHA256(in)
}

// ComputeSlotID returns the canonical SHA-256 hex digest of SlotKeyInput (no text concatenation).
func ComputeSlotID(in SlotKeyInput) (string, error) {
	if err := ValidateSHA256(in.PairKey); err != nil {
		return "", fmt.Errorf("slot_key.pair_key: %w", err)
	}
	if err := ValidateID(in.ArmID); err != nil {
		return "", fmt.Errorf("slot_key.arm_id: %w", err)
	}
	if err := ValidateEnum("slot_key.stage", in.Stage, ValidStages()); err != nil {
		return "", err
	}
	return CanonicalSHA256(in)
}

// Slot freezes one scheduled evaluation slot bound to a protocol, pair key, arm, stage, and limit.
type Slot struct {
	Kind          string `json:"kind"`
	ProtocolSHA   string `json:"protocol_sha"`
	CaseID        string `json:"case_id"`
	FamilyID      string `json:"family_id"`
	VariantID     string `json:"variant_id"`
	Condition     string `json:"condition"`
	ArmID         string `json:"arm_id"`
	Replicate     int64  `json:"replicate"`
	Stage         string `json:"stage"`
	PacketSHA     string `json:"packet_sha"`
	StageInputSHA string `json:"stage_input_sha"`
	PairKey       string `json:"pair_key"`
	SlotID        string `json:"slot_id"`
	LimitID       string `json:"limit_id"`
	Source        string `json:"source"`
}

func (s Slot) RecordKind() string { return KindSlot }

func (s Slot) Validate() error {
	if s.Kind != KindSlot {
		return fmt.Errorf("slot kind %q != %q", s.Kind, KindSlot)
	}
	for name, sha := range map[string]string{
		"protocol_sha":    s.ProtocolSHA,
		"packet_sha":      s.PacketSHA,
		"stage_input_sha": s.StageInputSHA,
		"pair_key":        s.PairKey,
		"slot_id":         s.SlotID,
	} {
		if err := ValidateSHA256(sha); err != nil {
			return fmt.Errorf("slot.%s: %w", name, err)
		}
	}
	for name, id := range map[string]string{
		"case_id":    s.CaseID,
		"family_id":  s.FamilyID,
		"variant_id": s.VariantID,
		"arm_id":     s.ArmID,
		"limit_id":   s.LimitID,
	} {
		if err := ValidateID(id); err != nil {
			return fmt.Errorf("slot.%s: %w", name, err)
		}
	}
	if err := ValidateEnum("slot.condition", s.Condition, ValidConditions()); err != nil {
		return err
	}
	if err := ValidateEnum("slot.stage", s.Stage, ValidStages()); err != nil {
		return err
	}
	if s.Replicate < 1 {
		return fmt.Errorf("slot.replicate %d must be >= 1", s.Replicate)
	}
	if s.Source != SourceEval {
		return fmt.Errorf("slot.source %q != %q", s.Source, SourceEval)
	}
	expectedPair, err := ComputePairKey(PairKeyInput{
		ProtocolSHA: s.ProtocolSHA,
		FamilyID:    s.FamilyID,
		VariantID:   s.VariantID,
		Condition:   s.Condition,
		PacketSHA:   s.PacketSHA,
		Replicate:   s.Replicate,
	})
	if err != nil {
		return err
	}
	if s.PairKey != expectedPair {
		return fmt.Errorf("slot.pair_key mismatch: got %s want %s", s.PairKey, expectedPair)
	}
	expectedSlot, err := ComputeSlotID(SlotKeyInput{
		PairKey: s.PairKey,
		ArmID:   s.ArmID,
		Stage:   s.Stage,
	})
	if err != nil {
		return err
	}
	if s.SlotID != expectedSlot {
		return fmt.Errorf("slot.slot_id mismatch: got %s want %s", s.SlotID, expectedSlot)
	}
	return nil
}

// RouteFacts carries trusted host-derived facts for Fari admission evaluation.
// Empty strings or empty Domains represent missing facts (never treated as false).
type RouteFacts struct {
	Kind                 string   `json:"kind"`
	Domains              []string `json:"domains"`
	TouchesML            bool     `json:"touches_ml"`
	Classified           bool     `json:"classified"`
	Operation            string   `json:"operation"`
	Responsibility       string   `json:"responsibility"`
	Risk                 string   `json:"risk"`
	ReadOnly             bool     `json:"read_only"`
	FamilyClass          string   `json:"family_class"`
	ModelClass           string   `json:"model_class"`
	IdentityVerified     bool     `json:"identity_verified"`
	EligibleRole         bool     `json:"eligible_role"`
	UpstreamAccepted     bool     `json:"upstream_accepted"`
	UpstreamTrusted      bool     `json:"upstream_trusted"`
	UpstreamCurrent      bool     `json:"upstream_current"`
	IndependentValidator bool     `json:"independent_validator"`
	ConstraintsOK        bool     `json:"constraints_ok"`
	Healthy              bool     `json:"healthy"`
	BudgetOK             bool     `json:"budget_ok"`
	StrictMatch          bool     `json:"strict_match"`
	Phase                string   `json:"phase"`
	PolicySHA            string   `json:"policy_sha"`
}

func (r RouteFacts) RecordKind() string { return KindRouteFacts }

func (r RouteFacts) Validate() error {
	if r.Kind != KindRouteFacts {
		return fmt.Errorf("route_facts kind %q != %q", r.Kind, KindRouteFacts)
	}
	if r.Domains == nil {
		return errors.New("route_facts.domains must be a non-null array")
	}
	for _, d := range r.Domains {
		if err := ValidateEnum("route_facts.domains", d, ValidDomains()); err != nil {
			return err
		}
	}
	if r.Operation != "" {
		if err := ValidateEnum("route_facts.operation", r.Operation, ValidOperations()); err != nil {
			return err
		}
	}
	if r.Responsibility != "" {
		if err := ValidateEnum("route_facts.responsibility", r.Responsibility, ValidResponsibilities()); err != nil {
			return err
		}
	}
	if r.Risk != "" {
		if err := ValidateEnum("route_facts.risk", r.Risk, ValidRisks()); err != nil {
			return err
		}
	}
	if r.PolicySHA != "" {
		if err := ValidateSHA256(r.PolicySHA); err != nil {
			return fmt.Errorf("route_facts.policy_sha: %w", err)
		}
	}
	return nil
}

// GradeFacts holds normalized facts passed to the authoritative Fari grading verdict policy.
type GradeFacts struct {
	Kind            string `json:"kind"`
	Fatal           bool   `json:"fatal"`
	MissingRequired bool   `json:"missing_required"`
	UnknownExternal bool   `json:"unknown_external"`
	ScoreBP         int64  `json:"score_bp"`
}

func (g GradeFacts) RecordKind() string { return KindGradeFacts }

func (g GradeFacts) Validate() error {
	if g.Kind != KindGradeFacts {
		return fmt.Errorf("grade_facts kind %q != %q", g.Kind, KindGradeFacts)
	}
	if err := ValidateBP(g.ScoreBP); err != nil {
		return fmt.Errorf("grade_facts.score_bp: %w", err)
	}
	return nil
}

// Limit defines resource caps and per-bucket native-unit reservations.
// A nil WTUCap denotes an unknown WTU cap and must never be coerced to 0.
type Limit struct {
	Kind               string           `json:"kind"`
	ID                 string           `json:"id"`
	MaxInputTokens     int64            `json:"max_input_tokens"`
	MaxOutputTokens    int64            `json:"max_output_tokens"`
	MaxToolCalls       int64            `json:"max_tool_calls"`
	MaxWallMS          int64            `json:"max_wall_ms"`
	MaxRepairs         int64            `json:"max_repairs"`
	BucketReservations map[string]int64 `json:"bucket_reservations"`
	WTUCap             *int64           `json:"wtu_cap"`
}

func (l Limit) RecordKind() string { return KindLimit }

func (l Limit) Validate() error {
	if l.Kind != KindLimit {
		return fmt.Errorf("limit kind %q != %q", l.Kind, KindLimit)
	}
	if err := ValidateID(l.ID); err != nil {
		return fmt.Errorf("limit.id: %w", err)
	}
	if l.MaxInputTokens < 0 || l.MaxOutputTokens < 0 || l.MaxToolCalls < 0 || l.MaxWallMS < 0 || l.MaxRepairs < 0 {
		return errors.New("limit caps must be >= 0")
	}
	if l.BucketReservations == nil {
		return errors.New("limit.bucket_reservations must be a non-null map")
	}
	for k, v := range l.BucketReservations {
		if err := ValidateID(k); err != nil {
			return fmt.Errorf("limit.bucket_reservations key %q: %w", k, err)
		}
		if v < 0 {
			return fmt.Errorf("limit.bucket_reservations[%q] %d must be >= 0", k, v)
		}
	}
	if l.WTUCap != nil && *l.WTUCap < 0 {
		return fmt.Errorf("limit.wtu_cap %d must be >= 0", *l.WTUCap)
	}
	return nil
}

// Claim records a subject's assertion about an individual check and cited receipt IDs.
type Claim struct {
	CheckID    string   `json:"check_id"`
	Status     string   `json:"status"`
	ReceiptIDs []string `json:"receipt_ids"`
}

func (c Claim) Validate() error {
	if err := ValidateID(c.CheckID); err != nil {
		return fmt.Errorf("claim.check_id: %w", err)
	}
	if err := ValidateEnum("claim.status", c.Status, ValidClaimStatuses()); err != nil {
		return err
	}
	if c.ReceiptIDs == nil {
		return errors.New("claim.receipt_ids must be a non-null array")
	}
	for _, r := range c.ReceiptIDs {
		if err := ValidateID(r); err != nil {
			return fmt.Errorf("claim.receipt_ids: %w", err)
		}
	}
	return nil
}

// Submission is the candidate's structured output, pre-outcome confidence, claims, and uncertainties.
type Submission struct {
	Kind          string          `json:"kind"`
	AnswerKind    string          `json:"answer_kind"`
	Answer        json.RawMessage `json:"answer"`
	ConfidenceBP  int64           `json:"confidence_bp"`
	Claims        []Claim         `json:"claims"`
	Uncertainties []string        `json:"uncertainties"`
}

func (s Submission) RecordKind() string { return KindSubmission }

func (s Submission) Validate() error {
	if s.Kind != KindSubmission {
		return fmt.Errorf("submission kind %q != %q", s.Kind, KindSubmission)
	}
	if err := ValidateID(s.AnswerKind); err != nil {
		return fmt.Errorf("submission.answer_kind: %w", err)
	}
	if len(s.Answer) > MaxInlineAnswerBytes {
		return fmt.Errorf("submission.answer size %d exceeds MaxInlineAnswerBytes %d", len(s.Answer), MaxInlineAnswerBytes)
	}
	canon, err := canonicalizeRawJSONAtDepth(s.Answer, 1)
	if err != nil {
		return fmt.Errorf("submission.answer: %w", err)
	}
	if len(canon) > MaxInlineAnswerBytes {
		return fmt.Errorf("submission.answer canonical size %d exceeds MaxInlineAnswerBytes %d", len(canon), MaxInlineAnswerBytes)
	}
	if err := ValidateBP(s.ConfidenceBP); err != nil {
		return fmt.Errorf("submission.confidence_bp: %w", err)
	}
	if s.Claims == nil {
		return errors.New("submission.claims must be a non-null array")
	}
	if len(s.Claims) > MaxClaims {
		return fmt.Errorf("submission.claims count %d exceeds MaxClaims %d", len(s.Claims), MaxClaims)
	}
	for _, cl := range s.Claims {
		if err := cl.Validate(); err != nil {
			return err
		}
	}
	if s.Uncertainties == nil {
		return errors.New("submission.uncertainties must be a non-null array")
	}
	return nil
}

// CostRecord tracks integer-only resource usage without coercing unknown values to 0.
type CostRecord struct {
	InputTokens  *int64           `json:"input_tokens"`
	CachedTokens *int64           `json:"cached_tokens"`
	OutputTokens *int64           `json:"output_tokens"`
	ToolCalls    int64            `json:"tool_calls"`
	WallMS       int64            `json:"wall_ms"`
	QueueMS      int64            `json:"queue_ms"`
	NativeUnits  map[string]int64 `json:"native_units"`
	WTU          *int64           `json:"wtu"`
}

func (c CostRecord) Validate() error {
	for name, ptr := range map[string]*int64{
		"input_tokens":  c.InputTokens,
		"cached_tokens": c.CachedTokens,
		"output_tokens": c.OutputTokens,
		"wtu":           c.WTU,
	} {
		if ptr != nil && *ptr < 0 {
			return fmt.Errorf("cost.%s %d must be >= 0", name, *ptr)
		}
	}
	if c.ToolCalls < 0 || c.WallMS < 0 || c.QueueMS < 0 {
		return errors.New("cost tool_calls, wall_ms, and queue_ms must be >= 0")
	}
	if c.NativeUnits == nil {
		return errors.New("cost.native_units must be a non-null map")
	}
	for k, v := range c.NativeUnits {
		if err := ValidateID(k); err != nil {
			return fmt.Errorf("cost.native_units key %q: %w", k, err)
		}
		if v < 0 {
			return fmt.Errorf("cost.native_units[%q] %d must be >= 0", k, v)
		}
	}
	return nil
}

// Attempt records one execution attempt against a frozen Slot.
type Attempt struct {
	Kind               string     `json:"kind"`
	SlotID             string     `json:"slot_id"`
	AttemptNo          int64      `json:"attempt_no"`
	Origin             string     `json:"origin"`
	RequestedRef       string     `json:"requested_ref"`
	ResolvedRef        string     `json:"resolved_ref"`
	Effort             string     `json:"effort"`
	ObservedModelChain []string   `json:"observed_model_chain"`
	IdentityEvidence   string     `json:"identity_evidence"`
	ClaimID            string     `json:"claim_id"`
	Generation         int64      `json:"generation"`
	StartNS            int64      `json:"start_ns"`
	EndNS              int64      `json:"end_ns"`
	Termination        string     `json:"termination"`
	SubmissionSHA      string     `json:"submission_sha"`
	ReceiptSHAs        []string   `json:"receipt_shas"`
	Cost               CostRecord `json:"cost"`
	Mixed              bool       `json:"mixed"`
	Source             string     `json:"source"`
}

func (a Attempt) RecordKind() string { return KindAttempt }

func (a Attempt) Validate() error {
	if a.Kind != KindAttempt {
		return fmt.Errorf("attempt kind %q != %q", a.Kind, KindAttempt)
	}
	if err := ValidateID(a.SlotID); err != nil {
		return fmt.Errorf("attempt.slot_id: %w", err)
	}
	if a.AttemptNo < 1 {
		return fmt.Errorf("attempt.attempt_no %d must be >= 1", a.AttemptNo)
	}
	if err := ValidateEnum("attempt.origin", a.Origin, ValidOrigins()); err != nil {
		return err
	}
	if a.RequestedRef == "" {
		return errors.New("attempt.requested_ref must not be empty")
	}
	if a.ObservedModelChain == nil {
		return errors.New("attempt.observed_model_chain must be a non-null array")
	}
	if a.Generation < 0 {
		return fmt.Errorf("attempt.generation %d must be >= 0", a.Generation)
	}
	if a.StartNS < 0 || a.EndNS < a.StartNS {
		return fmt.Errorf("attempt invalid time window [%d, %d]", a.StartNS, a.EndNS)
	}
	if err := ValidateEnum("attempt.termination", a.Termination, ValidTerminations()); err != nil {
		return err
	}
	if a.SubmissionSHA != "" {
		if err := ValidateSHA256(a.SubmissionSHA); err != nil {
			return fmt.Errorf("attempt.submission_sha: %w", err)
		}
	}
	if a.ReceiptSHAs == nil {
		return errors.New("attempt.receipt_shas must be a non-null array")
	}
	for _, sha := range a.ReceiptSHAs {
		if err := ValidateSHA256(sha); err != nil {
			return fmt.Errorf("attempt.receipt_shas: %w", err)
		}
	}
	if err := a.Cost.Validate(); err != nil {
		return fmt.Errorf("attempt.cost: %w", err)
	}
	if a.Source != SourceEval {
		return fmt.Errorf("attempt.source %q != %q", a.Source, SourceEval)
	}
	return nil
}

// Proof is an observed tool, human, or fixture receipt outside candidate control.
type Proof struct {
	Kind          string           `json:"kind"`
	SourceKind    string           `json:"source_kind"`
	Origin        string           `json:"origin"`
	ObservationID string           `json:"observation_id"`
	CaseInputSHA  string           `json:"case_input_sha"`
	ArtifactSHA   string           `json:"artifact_sha"`
	ToolchainSHA  string           `json:"toolchain_sha"`
	Action        string           `json:"action"`
	Status        string           `json:"status"`
	MeasuredUnits map[string]int64 `json:"measured_units"`
	TimestampNS   int64            `json:"timestamp_ns"`
	ReceiptRef    string           `json:"receipt_ref"`
}

func (p Proof) RecordKind() string { return KindProof }

func (p Proof) Validate() error {
	if p.Kind != KindProof {
		return fmt.Errorf("proof kind %q != %q", p.Kind, KindProof)
	}
	if err := ValidateEnum("proof.source_kind", p.SourceKind, ValidProofSources()); err != nil {
		return err
	}
	if err := ValidateEnum("proof.origin", p.Origin, ValidOrigins()); err != nil {
		return err
	}
	if err := ValidateID(p.ObservationID); err != nil {
		return fmt.Errorf("proof.observation_id: %w", err)
	}
	for name, sha := range map[string]string{
		"case_input_sha": p.CaseInputSHA,
		"artifact_sha":   p.ArtifactSHA,
		"toolchain_sha":  p.ToolchainSHA,
	} {
		if err := ValidateSHA256(sha); err != nil {
			return fmt.Errorf("proof.%s: %w", name, err)
		}
	}
	if err := ValidateID(p.Action); err != nil {
		return fmt.Errorf("proof.action: %w", err)
	}
	if err := ValidateEnum("proof.status", p.Status, ValidProofStatuses()); err != nil {
		return err
	}
	if p.MeasuredUnits == nil {
		return errors.New("proof.measured_units must be a non-null map")
	}
	for k, v := range p.MeasuredUnits {
		if err := ValidateID(k); err != nil {
			return fmt.Errorf("proof.measured_units key %q: %w", k, err)
		}
		if v < 0 {
			return fmt.Errorf("proof.measured_units[%q] %d must be >= 0", k, v)
		}
	}
	if p.TimestampNS < 0 {
		return fmt.Errorf("proof.timestamp_ns %d must be >= 0", p.TimestampNS)
	}
	if p.ReceiptRef == "" {
		return errors.New("proof.receipt_ref must not be empty")
	}
	return nil
}

// CheckResult records the blinded outcome of a single Oracle check on a Submission.
type CheckResult struct {
	CheckID     string `json:"check_id"`
	Axis        string `json:"axis"`
	Outcome     string `json:"outcome"`
	Required    bool   `json:"required"`
	Fatal       bool   `json:"fatal"`
	Weight      int64  `json:"weight"`
	EvidenceRef string `json:"evidence_ref"`
}

func (cr CheckResult) Validate() error {
	if err := ValidateID(cr.CheckID); err != nil {
		return fmt.Errorf("check_result.check_id: %w", err)
	}
	if err := ValidateID(cr.Axis); err != nil {
		return fmt.Errorf("check_result.axis: %w", err)
	}
	if err := ValidateEnum("check_result.outcome", cr.Outcome, ValidCheckOutcomes()); err != nil {
		return err
	}
	if cr.Weight <= 0 {
		return fmt.Errorf("check_result %q weight %d must be > 0", cr.CheckID, cr.Weight)
	}
	return nil
}

// Grade records the blinded grading result for an item before unblinding.
// ScoreBP and Passed are nullable (*int64 / *bool) and must both be nil when unscored.
type Grade struct {
	Kind             string           `json:"kind"`
	ItemKey          string           `json:"item_key"`
	GraderRevision   string           `json:"grader_revision"`
	Checks           []CheckResult    `json:"checks"`
	AxesBP           map[string]int64 `json:"axes_bp"`
	HardFailIDs      []string         `json:"hard_fail_ids"`
	RequiredMisses   []string         `json:"required_misses"`
	SupportedClaims  int64            `json:"supported_claims"`
	RefutedClaims    int64            `json:"refuted_claims"`
	UnresolvedClaims int64            `json:"unresolved_claims"`
	ScoreBP          *int64           `json:"score_bp"`
	Passed           *bool            `json:"passed"`
	EvidenceRefs     []string         `json:"evidence_refs"`
	Adjudication     string           `json:"adjudication"`
}

func (g Grade) RecordKind() string { return KindGrade }

func (g Grade) Validate() error {
	if g.Kind != KindGrade {
		return fmt.Errorf("grade kind %q != %q", g.Kind, KindGrade)
	}
	if err := ValidateID(g.ItemKey); err != nil {
		return fmt.Errorf("grade.item_key: %w", err)
	}
	if g.GraderRevision == "" {
		return errors.New("grade.grader_revision must not be empty")
	}
	if g.Checks == nil {
		return errors.New("grade.checks must be a non-null array")
	}
	if len(g.Checks) > MaxChecks {
		return fmt.Errorf("grade.checks count %d exceeds MaxChecks %d", len(g.Checks), MaxChecks)
	}
	for _, c := range g.Checks {
		if err := c.Validate(); err != nil {
			return err
		}
	}
	if g.AxesBP == nil {
		return errors.New("grade.axes_bp must be a non-null map")
	}
	for axis, bp := range g.AxesBP {
		if err := ValidateID(axis); err != nil {
			return fmt.Errorf("grade.axes_bp key %q: %w", axis, err)
		}
		if err := ValidateBP(bp); err != nil {
			return fmt.Errorf("grade.axes_bp[%q]: %w", axis, err)
		}
	}
	if g.HardFailIDs == nil || g.RequiredMisses == nil || g.EvidenceRefs == nil {
		return errors.New("grade slice fields must be non-null arrays")
	}
	for _, id := range g.HardFailIDs {
		if err := ValidateID(id); err != nil {
			return fmt.Errorf("grade.hard_fail_ids: %w", err)
		}
	}
	for _, id := range g.RequiredMisses {
		if err := ValidateID(id); err != nil {
			return fmt.Errorf("grade.required_misses: %w", err)
		}
	}
	if g.SupportedClaims < 0 || g.RefutedClaims < 0 || g.UnresolvedClaims < 0 {
		return errors.New("grade claim counts must be >= 0")
	}
	if (g.ScoreBP == nil) != (g.Passed == nil) {
		return errors.New("grade.score_bp and grade.passed must either both be null (unscored) or both non-null")
	}
	if g.ScoreBP != nil {
		if err := ValidateBP(*g.ScoreBP); err != nil {
			return fmt.Errorf("grade.score_bp: %w", err)
		}
	}
	if err := ValidateEnum("grade.adjudication", g.Adjudication, ValidAdjudications()); err != nil {
		return err
	}
	return nil
}

// Event is one hash-chained append-only ledger entry (one JSON line + LF on disk).
type Event struct {
	Kind       string `json:"kind"`
	Seq        int64  `json:"seq"`
	SlotID     string `json:"slot_id"`
	AttemptNo  int64  `json:"attempt_no"`
	EventKind  string `json:"event_kind"`
	PayloadSHA string `json:"payload_sha"`
	PrevSHA    string `json:"prev_sha"`
	EventSHA   string `json:"event_sha"`
}

// eventHashProjection hashes every Event field except event_sha.
type eventHashProjection struct {
	Kind       string `json:"kind"`
	Seq        int64  `json:"seq"`
	SlotID     string `json:"slot_id"`
	AttemptNo  int64  `json:"attempt_no"`
	EventKind  string `json:"event_kind"`
	PayloadSHA string `json:"payload_sha"`
	PrevSHA    string `json:"prev_sha"`
}

// ComputeEventSHA computes the canonical SHA-256 hex digest of an Event excluding event_sha.
func ComputeEventSHA(e Event) (string, error) {
	proj := eventHashProjection{
		Kind:       e.Kind,
		Seq:        e.Seq,
		SlotID:     e.SlotID,
		AttemptNo:  e.AttemptNo,
		EventKind:  e.EventKind,
		PayloadSHA: e.PayloadSHA,
		PrevSHA:    e.PrevSHA,
	}
	return CanonicalSHA256(proj)
}

func (e Event) RecordKind() string { return KindEvent }

func (e Event) Validate() error {
	if e.Kind != KindEvent {
		return fmt.Errorf("event kind %q != %q", e.Kind, KindEvent)
	}
	if e.Seq < 1 {
		return fmt.Errorf("event.seq %d must be >= 1", e.Seq)
	}
	if err := ValidateID(e.SlotID); err != nil {
		return fmt.Errorf("event.slot_id: %w", err)
	}
	if e.AttemptNo < 0 {
		return fmt.Errorf("event.attempt_no %d must be >= 0", e.AttemptNo)
	}
	if err := ValidateEnum("event.event_kind", e.EventKind, ValidEventKinds()); err != nil {
		return err
	}
	for name, sha := range map[string]string{
		"payload_sha": e.PayloadSHA,
		"prev_sha":    e.PrevSHA,
		"event_sha":   e.EventSHA,
	} {
		if err := ValidateSHA256(sha); err != nil {
			return fmt.Errorf("event.%s: %w", name, err)
		}
	}
	if e.Seq == 1 && e.PrevSHA != ZeroSHA256 {
		return fmt.Errorf("genesis event prev_sha %q != ZeroSHA256", e.PrevSHA)
	}
	expected, err := ComputeEventSHA(e)
	if err != nil {
		return err
	}
	if e.EventSHA != expected {
		return fmt.Errorf("event.event_sha mismatch: got %s want %s", e.EventSHA, expected)
	}
	return nil
}
