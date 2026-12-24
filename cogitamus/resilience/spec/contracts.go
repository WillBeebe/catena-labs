package spec

import (
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec/internal/specw5"
)

const (
	RunPlanSchema         = "resilience-run-plan-v1"
	ReceiptSchema         = "resilience-receipt-v1"
	ResolutionSchema      = "resilience-resolution-v1"
	PracticeOutcomeSchema = "resilience-practice-outcome-v1"
)

var (
	ErrInvalidContract   = errors.New("spec: invalid contract")
	ErrInvalidVocab      = errors.New("spec: invalid scene vocabulary")
	ErrInvalidID         = errors.New("spec: invalid identifier")
	ErrInvalidDigest     = errors.New("spec: invalid sha256 digest")
	ErrBudgetExceeded    = errors.New("spec: budget exceeded")
	ErrMissingRoot       = errors.New("spec: missing observation root or parent")
	ErrLineageCycle      = errors.New("spec: observation lineage cycle")
	ErrRootMismatch      = errors.New("spec: derived observation root mismatch")
	ErrHiddenCauseLeak   = errors.New("spec: hidden cause marker in worker-facing label")
	ErrInvalidSplit      = errors.New("spec: invalid split for operation")
	ErrUnverifiedOutcome = errors.New("spec: unverified practice outcome")
	ErrNonCanonical      = errors.New("spec: noncanonical json")
	ErrDuplicateKey      = errors.New("spec: duplicate json key")
	ErrManifestMismatch  = errors.New("spec: manifest verification failed")
)

var defaultEventOrder = []string{
	"observe",
	"propose",
	"exchange",
	"resolve",
	"freeze",
	"answer",
	"seal",
	"grade",
}

// DefaultEventOrder returns the pinned episode lifecycle order.
func DefaultEventOrder() []string { return slices.Clone(defaultEventOrder) }

// BudgetLimits defines bounded resource caps pinned by resilience-v1.
type BudgetLimits struct {
	MaxObservations         int   `json:"max_observations"`
	MaxFramesPerObservation int   `json:"max_frames_per_observation"`
	MaxProbes               int   `json:"max_probes"`
	MaxSlots                int   `json:"max_slots"`
	MaxChallengeRounds      int   `json:"max_challenge_rounds"`
	MaxChallengesPerCheck   int   `json:"max_challenges_per_check"`
	MaxSourceRefs           int   `json:"max_source_refs"`
	MaxEvidenceIDs          int   `json:"max_evidence_ids"`
	MaxCitations            int   `json:"max_citations"`
	MaxSupportSets          int   `json:"max_support_sets"`
	MaxCalls                int   `json:"max_calls"`
	MaxInputTokens          int   `json:"max_input_tokens"`
	MaxOutputTokens         int   `json:"max_output_tokens"`
	MaxPeerBytes            int   `json:"max_peer_bytes"`
	MaxRetries              int   `json:"max_retries"`
	MaxDeadlineMS           int64 `json:"max_deadline_ms"`
	MaxMemorySlots          int   `json:"max_memory_slots"`
}

// DefaultBudgets returns the frozen resource limits for resilience-v1.
func DefaultBudgets() BudgetLimits {
	return BudgetLimits{
		MaxObservations:         8,
		MaxFramesPerObservation: 3,
		MaxProbes:               16,
		MaxSlots:                18,
		MaxChallengeRounds:      1,
		MaxChallengesPerCheck:   4,
		MaxSourceRefs:           8,
		MaxEvidenceIDs:          16,
		MaxCitations:            4,
		MaxSupportSets:          8,
		MaxCalls:                64,
		MaxInputTokens:          4096,
		MaxOutputTokens:         1024,
		MaxPeerBytes:            4096,
		MaxRetries:              0,
		MaxDeadlineMS:           30000,
		MaxMemorySlots:          8,
	}
}

func (b BudgetLimits) toF5() specw5.BudgetsF5 {
	return specw5.BudgetsF5{
		MaxObservations:         int64(b.MaxObservations),
		MaxFramesPerObservation: int64(b.MaxFramesPerObservation),
		MaxProbes:               int64(b.MaxProbes),
		MaxSlots:                int64(b.MaxSlots),
		MaxChallengeRounds:      int64(b.MaxChallengeRounds),
		MaxChallengesPerCheck:   int64(b.MaxChallengesPerCheck),
		MaxSourceRefs:           int64(b.MaxSourceRefs),
		MaxEvidenceIds:          int64(b.MaxEvidenceIDs),
		MaxCitations:            int64(b.MaxCitations),
		MaxSupportSets:          int64(b.MaxSupportSets),
		MaxCalls:                int64(b.MaxCalls),
		MaxInputTokens:          int64(b.MaxInputTokens),
		MaxOutputTokens:         int64(b.MaxOutputTokens),
		MaxPeerBytes:            int64(b.MaxPeerBytes),
		MaxRetries:              int64(b.MaxRetries),
		MaxDeadlineMs:           b.MaxDeadlineMS,
		MaxMemorySlots:          int64(b.MaxMemorySlots),
	}
}

// Validate checks that every budget limit is positive (with MaxRetries >= 0).
func (b BudgetLimits) Validate() error {
	res, err := specw5.TryValidateBudgets(b.toF5())
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBudgetExceeded, err)
	}
	if !res.Ok {
		return fmt.Errorf("%w: non-positive budget limit", ErrBudgetExceeded)
	}
	return nil
}

// Within checks that b does not exceed cap on any dimension.
func (b BudgetLimits) Within(cap BudgetLimits) error {
	res, err := specw5.TryBudgetsWithin(b.toF5(), cap.toF5())
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBudgetExceeded, err)
	}
	if !res.Ok {
		if res.Err == 1 {
			return fmt.Errorf("%w: non-positive budget limit", ErrBudgetExceeded)
		}
		return fmt.Errorf("%w: run budgets exceed manifest ceiling", ErrBudgetExceeded)
	}
	return nil
}

// ControlMask selects which of the four experimental checks (D, N, L, C) are active.
type ControlMask struct {
	Depth      bool `json:"depth"`
	Noise      bool `json:"noise"`
	Lateral    bool `json:"lateral"`
	ThreeSixty bool `json:"three_sixty"`
}

// Has reports whether switch role r is enabled in m.
func (m ControlMask) Has(r SwitchRole) bool {
	val, tl, vu := packBoundedUTF8(string(r), 8)
	ok, err := specw5.TryControlMaskHas(m.Depth, m.Noise, m.Lateral, m.ThreeSixty, val, tl, vu)
	if err != nil {
		return false
	}
	return ok
}

// MaskCode returns the canonical switch mask code (e.g. "none", "D", "DNLC").
func (m ControlMask) MaskCode() string {
	code, err := specw5.TryControlMaskCode(m.Depth, m.Noise, m.Lateral, m.ThreeSixty)
	if err != nil {
		return "none"
	}
	return code
}

// ChallengeEdge specifies an allowed challenge edge between two active checks.
type ChallengeEdge struct {
	From SwitchRole `json:"from"`
	To   SwitchRole `json:"to"`
}

// Validate verifies that From and To are distinct valid switch roles.
func (e ChallengeEdge) Validate() error {
	fVal, fTL, fVU := packBoundedUTF8(string(e.From), 8)
	tVal, tTL, tVU := packBoundedUTF8(string(e.To), 8)
	ok, err := specw5.TryValidateChallengeEdge(fVal, fTL, fVU, tVal, tTL, tVU)
	if err != nil || !ok {
		return fmt.Errorf("%w: invalid challenge edge %q -> %q", ErrInvalidContract, e.From, e.To)
	}
	return nil
}

func validateChallengeEdges(edges []ChallengeEdge, mask ControlMask, mode ReviewMode) error {
	nCopy := min(len(edges), 12)
	f5Edges := make([]specw5.EdgeF5, nCopy)
	for i := range nCopy {
		fVal, fTL, fVU := packBoundedUTF8(string(edges[i].From), 8)
		tVal, tTL, tVU := packBoundedUTF8(string(edges[i].To), 8)
		f5Edges[i] = specw5.EdgeF5{
			From:          fVal,
			FromTooLong:   fTL,
			FromValidUtf8: fVU,
			To:            tVal,
			ToTooLong:     tTL,
			ToValidUtf8:   tVU,
		}
	}
	mVal, mTL, mVU := packBoundedUTF8(string(mode), 16)
	out, err := specw5.TryValidateChallengeEdges(f5Edges, int64(len(edges)), mask.Depth, mask.Noise, mask.Lateral, mask.ThreeSixty, mVal, mTL, mVU)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !out.Ok {
		switch out.ErrCode {
		case 1:
			return fmt.Errorf("%w: private review cannot enable challenge edges", ErrInvalidContract)
		case 2:
			return fmt.Errorf("%w: challenge edge count %d exceeds 12", ErrBudgetExceeded, len(edges))
		case 3:
			edge := edges[out.BadIndex]
			return fmt.Errorf("%w: invalid challenge edge %q -> %q", ErrInvalidContract, edge.From, edge.To)
		case 4:
			edge := edges[out.BadIndex]
			return fmt.Errorf("%w: challenge edge %q->%q uses inactive control", ErrInvalidContract, edge.From, edge.To)
		case 5:
			edge := edges[out.BadIndex]
			return fmt.Errorf("%w: duplicate challenge edge %q->%q", ErrInvalidContract, edge.From, edge.To)
		default:
			return fmt.Errorf("%w: invalid challenge edges", ErrInvalidContract)
		}
	}
	return nil
}

// GraphVersions pins the versions of all six orthogonal system graphs.
type GraphVersions struct {
	Physical      string `json:"physical"`
	Communication string `json:"communication"`
	Consultation  string `json:"consultation"`
	Memory        string `json:"memory"`
	Evidence      string `json:"evidence"`
	Authority     string `json:"authority"`
}

// Validate verifies all six graph versions are bounded identifiers.
func (g GraphVersions) Validate() error {
	for _, pair := range []struct {
		name, val string
	}{
		{"physical", g.Physical},
		{"communication", g.Communication},
		{"consultation", g.Consultation},
		{"memory", g.Memory},
		{"evidence", g.Evidence},
		{"authority", g.Authority},
	} {
		if !IsValidID(pair.val) {
			return fmt.Errorf("%w: invalid %s graph version %q", ErrInvalidID, pair.name, pair.val)
		}
	}
	return nil
}

// SlotPlacement binds a logical slot to a principal and shared physical dependencies.
type SlotPlacement struct {
	Slot          SlotID `json:"slot"`
	PrincipalID   string `json:"principal_id"`
	ModelID       string `json:"model_id"`
	DeviceDomain  string `json:"device_domain"`
	ServiceDomain string `json:"service_domain"`
	ReplicaDomain string `json:"replica_domain"`
}

// Validate checks slot, principal, model, and failure-domain labels.
func (p SlotPlacement) Validate() error {
	if !p.Slot.Valid() {
		return fmt.Errorf("%w: invalid placement slot %q", ErrInvalidContract, p.Slot)
	}
	for _, pair := range []struct {
		name, val string
	}{
		{"principal_id", p.PrincipalID},
		{"model_id", p.ModelID},
		{"device_domain", p.DeviceDomain},
		{"service_domain", p.ServiceDomain},
		{"replica_domain", p.ReplicaDomain},
	} {
		if !IsValidID(pair.val) {
			return fmt.Errorf("%w: invalid %s %q", ErrInvalidID, pair.name, pair.val)
		}
	}
	return nil
}

// VersionPin pins a named policy version and its SHA-256 digest.
type VersionPin struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// Validate verifies Name, Version, and 64-hex Digest.
func (v VersionPin) Validate() error {
	if !IsValidID(v.Name) || !IsValidID(v.Version) {
		return fmt.Errorf("%w: invalid policy pin %q@%q", ErrInvalidID, v.Name, v.Version)
	}
	if !IsValidSHA256(v.Digest) {
		return fmt.Errorf("%w: invalid policy digest for %q", ErrInvalidDigest, v.Name)
	}
	return nil
}

// ModelPin pins a model provider, identifier, version, digest, and sampling config.
type ModelPin struct {
	Slot              SlotID `json:"slot"`
	Provider          string `json:"provider"`
	Model             string `json:"model"`
	Version           string `json:"version"`
	Digest            string `json:"digest"`
	TemperatureMillis int    `json:"temperature_millis"`
	Seed              uint64 `json:"seed"`
}

// Validate checks all model pin fields.
func (m ModelPin) Validate() error {
	if !m.Slot.Valid() {
		return fmt.Errorf("%w: invalid model slot %q", ErrInvalidContract, m.Slot)
	}
	if !IsValidID(m.Provider) || !IsValidID(m.Model) || !IsValidID(m.Version) {
		return fmt.Errorf("%w: invalid model identifier", ErrInvalidID)
	}
	if !IsValidSHA256(m.Digest) {
		return fmt.Errorf("%w: invalid model digest for %q", ErrInvalidDigest, m.Model)
	}
	if m.TemperatureMillis < 0 {
		return fmt.Errorf("%w: negative temperature_millis", ErrInvalidContract)
	}
	return nil
}

// ArtifactPin binds an input artifact name, path, SHA-256 digest, and revision.
type ArtifactPin struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Revision string `json:"revision"`
}

// Validate checks all artifact pin fields.
func (a ArtifactPin) Validate() error {
	if !IsValidID(a.Name) || !IsValidID(a.Path) || !IsValidID(a.Revision) {
		return fmt.Errorf("%w: invalid artifact pin %q", ErrInvalidID, a.Name)
	}
	if !IsValidSHA256(a.SHA256) {
		return fmt.Errorf("%w: invalid artifact sha256 for %q", ErrInvalidDigest, a.Name)
	}
	return nil
}

// SeedSchedule records deterministic per-purpose seeds without exposing fault flags.
type SeedSchedule struct {
	WorldSeed       uint64 `json:"world_seed"`
	ObservationSeed uint64 `json:"observation_seed"`
	ControlSeed     uint64 `json:"control_seed"`
	SplitRange      string `json:"split_range"`
}

// Validate checks SeedSchedule fields.
func (s SeedSchedule) Validate() error {
	if !IsValidID(s.SplitRange) {
		return fmt.Errorf("%w: invalid split_range %q", ErrInvalidID, s.SplitRange)
	}
	return nil
}

// RunPlan is Contract 1: host-pinned episode configuration, separate from
// evaluator-only expected answers and fault schedules.
type RunPlan struct {
	Schema              string          `json:"schema"`
	ContractVersion     string          `json:"contract_version"`
	PlanID              string          `json:"plan_id"`
	ManifestDigest      string          `json:"manifest_digest"`
	WorldID             string          `json:"world_id"`
	Split               WorldSplit      `json:"split"`
	Mode                ExecutionMode   `json:"mode"`
	Workload            WorkloadKind    `json:"workload"`
	ScoringRule         string          `json:"scoring_rule"`
	EventOrder          []string        `json:"event_order"`
	LogicalTimeUnit     string          `json:"logical_time_unit"`
	WallTimeUnit        string          `json:"wall_time_unit"`
	ControlMask         ControlMask     `json:"control_mask"`
	ReviewMode          ReviewMode      `json:"review_mode"`
	ChallengeEdges      []ChallengeEdge `json:"challenge_edges"`
	GraphVersions       GraphVersions   `json:"graph_versions"`
	Placement           []SlotPlacement `json:"placement"`
	PermittedPrincipals []string        `json:"permitted_principals"`
	PolicyVersions      []VersionPin    `json:"policy_versions"`
	ModelVersions       []ModelPin      `json:"model_versions"`
	ArtifactDigests     []ArtifactPin   `json:"artifact_digests"`
	Seeds               SeedSchedule    `json:"seeds"`
	Budgets             BudgetLimits    `json:"budgets"`
	FaultScheduleDigest string          `json:"fault_schedule_digest,omitempty"`
}

func (p RunPlan) normalized() RunPlan {
	cp := p
	cp.EventOrder = nonNilSlice(p.EventOrder)
	cp.ChallengeEdges = nonNilSlice(p.ChallengeEdges)
	cp.Placement = nonNilSlice(p.Placement)
	cp.PermittedPrincipals = nonNilSlice(p.PermittedPrincipals)
	cp.PolicyVersions = nonNilSlice(p.PolicyVersions)
	cp.ModelVersions = nonNilSlice(p.ModelVersions)
	cp.ArtifactDigests = nonNilSlice(p.ArtifactDigests)
	return cp
}

func (p RunPlan) normalizedAny() any { return p.normalized() }

// Validate checks all RunPlan fields, budgets, principals, and edge constraints.
func (p RunPlan) Validate() error {
	if p.Schema != RunPlanSchema {
		return fmt.Errorf("%w: unexpected schema %q", ErrInvalidContract, p.Schema)
	}
	if p.ContractVersion != ContractVersion {
		return fmt.Errorf("%w: unexpected contract_version %q", ErrInvalidContract, p.ContractVersion)
	}
	for _, id := range []string{p.PlanID, p.WorldID, p.ScoringRule, p.LogicalTimeUnit, p.WallTimeUnit} {
		if !IsValidID(id) {
			return fmt.Errorf("%w: invalid RunPlan id %q", ErrInvalidID, id)
		}
	}
	if !IsValidSHA256(p.ManifestDigest) {
		return fmt.Errorf("%w: invalid manifest_digest", ErrInvalidDigest)
	}
	if p.FaultScheduleDigest != "" && !IsValidSHA256(p.FaultScheduleDigest) {
		return fmt.Errorf("%w: invalid fault_schedule_digest", ErrInvalidDigest)
	}
	if !p.Split.Valid() || !p.Mode.Valid() || !p.Workload.Valid() || !p.ReviewMode.Valid() {
		return fmt.Errorf("%w: invalid RunPlan enum", ErrInvalidContract)
	}
	if !slices.Equal(p.EventOrder, defaultEventOrder) {
		return fmt.Errorf("%w: event_order does not match frozen order", ErrInvalidContract)
	}
	if err := validateChallengeEdges(p.ChallengeEdges, p.ControlMask, p.ReviewMode); err != nil {
		return err
	}
	if err := p.GraphVersions.Validate(); err != nil {
		return err
	}
	if err := p.Budgets.Within(DefaultBudgets()); err != nil {
		return err
	}
	if err := validateUniqueIDs(p.PermittedPrincipals, 1, p.Budgets.MaxSlots, "permitted_principals"); err != nil {
		return err
	}
	allowedPrincipals := make(map[string]struct{}, len(p.PermittedPrincipals))
	for _, id := range p.PermittedPrincipals {
		allowedPrincipals[id] = struct{}{}
	}
	if len(p.Placement) == 0 || len(p.Placement) > p.Budgets.MaxSlots {
		return fmt.Errorf("%w: invalid placement count %d", ErrBudgetExceeded, len(p.Placement))
	}
	seenSlots := make(map[SlotID]struct{}, len(p.Placement))
	for _, pl := range p.Placement {
		if err := pl.Validate(); err != nil {
			return err
		}
		if _, dup := seenSlots[pl.Slot]; dup {
			return fmt.Errorf("%w: duplicate placement slot %q", ErrInvalidContract, pl.Slot)
		}
		seenSlots[pl.Slot] = struct{}{}
		if _, ok := allowedPrincipals[pl.PrincipalID]; !ok {
			return fmt.Errorf("%w: placement principal %q not in permitted_principals", ErrInvalidContract, pl.PrincipalID)
		}
	}
	if len(p.PolicyVersions) == 0 || len(p.PolicyVersions) > p.Budgets.MaxSlots {
		return fmt.Errorf("%w: invalid policy_versions count", ErrInvalidContract)
	}
	seenPolicies := make(map[string]struct{}, len(p.PolicyVersions))
	for _, pv := range p.PolicyVersions {
		if err := pv.Validate(); err != nil {
			return err
		}
		if _, dup := seenPolicies[pv.Name]; dup {
			return fmt.Errorf("%w: duplicate policy_versions entry %q", ErrInvalidContract, pv.Name)
		}
		seenPolicies[pv.Name] = struct{}{}
	}
	if len(p.ModelVersions) > p.Budgets.MaxSlots {
		return fmt.Errorf("%w: model_versions count %d exceeds %d", ErrBudgetExceeded, len(p.ModelVersions), p.Budgets.MaxSlots)
	}
	seenModelSlots := make(map[SlotID]struct{}, len(p.ModelVersions))
	for _, mv := range p.ModelVersions {
		if err := mv.Validate(); err != nil {
			return err
		}
		if _, dup := seenModelSlots[mv.Slot]; dup {
			return fmt.Errorf("%w: duplicate model_versions slot %q", ErrInvalidContract, mv.Slot)
		}
		seenModelSlots[mv.Slot] = struct{}{}
	}
	if len(p.ArtifactDigests) > p.Budgets.MaxSlots {
		return fmt.Errorf("%w: artifact_digests count %d exceeds %d", ErrBudgetExceeded, len(p.ArtifactDigests), p.Budgets.MaxSlots)
	}
	seenArtifacts := make(map[string]struct{}, len(p.ArtifactDigests))
	for _, art := range p.ArtifactDigests {
		if err := art.Validate(); err != nil {
			return err
		}
		if _, dup := seenArtifacts[art.Name]; dup {
			return fmt.Errorf("%w: duplicate artifact %q", ErrInvalidContract, art.Name)
		}
		seenArtifacts[art.Name] = struct{}{}
	}
	return p.Seeds.Validate()
}

// CanonicalJSON validates p and returns its deterministic canonical JSON bytes.
func (p RunPlan) CanonicalJSON() ([]byte, error) { return CanonicalJSON(p) }

// Digest returns the lowercase 64-hex SHA-256 digest of p's CanonicalJSON.
func (p RunPlan) Digest() (string, error) { return CanonicalDigest(p) }

// DependencyLabels tracks observable shared acquisition dependencies (device,
// upstream description, prompt, model family, service) separately from hidden
// simulated causes.
type DependencyLabels struct {
	Device              string   `json:"device,omitempty"`
	UpstreamDescription string   `json:"upstream_description,omitempty"`
	Prompt              string   `json:"prompt,omitempty"`
	ModelFamily         string   `json:"model_family,omitempty"`
	Service             string   `json:"service,omitempty"`
	SharedWith          []string `json:"shared_with,omitempty"`
}

// Validate checks every populated dependency label and rejects hidden-cause markers.
func (d DependencyLabels) Validate(selfID string) error {
	for _, pair := range []struct {
		name, val string
	}{
		{"device", d.Device},
		{"upstream_description", d.UpstreamDescription},
		{"prompt", d.Prompt},
		{"model_family", d.ModelFamily},
		{"service", d.Service},
	} {
		if pair.val == "" {
			continue
		}
		if containsHiddenMarker(pair.val) {
			return fmt.Errorf("%w: %s contains forbidden marker", ErrHiddenCauseLeak, pair.name)
		}
		if !IsValidID(pair.val) {
			return fmt.Errorf("%w: invalid dependency %s %q", ErrInvalidID, pair.name, pair.val)
		}
	}
	if err := validateUniqueIDs(d.SharedWith, 0, DefaultBudgets().MaxObservations, "shared_with"); err != nil {
		return err
	}
	for _, id := range d.SharedWith {
		if id == selfID {
			return fmt.Errorf("%w: shared_with cannot contain self %q", ErrInvalidContract, selfID)
		}
		if containsHiddenMarker(id) {
			return fmt.Errorf("%w: shared_with contains forbidden marker", ErrHiddenCauseLeak)
		}
	}
	return nil
}

// Observation is Contract 2: host-assigned observation record with lineage and
// observable dependency labels kept strictly separate from hidden causes.
type Observation struct {
	ID               string            `json:"id"`
	SourceRoot       string            `json:"source_root"`
	ParentIDs        []string          `json:"parent_ids"`
	TransformLineage []string          `json:"transform_lineage"`
	EpisodeID        string            `json:"episode_id"`
	Turn             int               `json:"turn"`
	AcquisitionTime  int64             `json:"acquisition_time"`
	ExpiryTime       int64             `json:"expiry_time"`
	CoordinateFrame  string            `json:"coordinate_frame"`
	FrameHashes      []string          `json:"frame_hashes"`
	PayloadDigest    string            `json:"payload_digest,omitempty"`
	Dependencies     DependencyLabels  `json:"dependencies"`
	Status           ObservationStatus `json:"status"`
}

func (o Observation) normalized() Observation {
	cp := o
	cp.ParentIDs = nonNilSlice(o.ParentIDs)
	cp.TransformLineage = nonNilSlice(o.TransformLineage)
	cp.FrameHashes = nonNilSlice(o.FrameHashes)
	if o.Dependencies.SharedWith != nil && len(o.Dependencies.SharedWith) == 0 {
		cp.Dependencies.SharedWith = nil
	}
	return cp
}

func (o Observation) normalizedAny() any { return o.normalized() }

// Validate checks Observation identifiers, bounds, lineage, hashes, and
// dependency label isolation.
func (o Observation) Validate() error {
	if !IsValidID(o.ID) || !IsValidID(o.SourceRoot) || !IsValidID(o.EpisodeID) || !IsValidID(o.CoordinateFrame) {
		return fmt.Errorf("%w: invalid observation id/root/episode/frame", ErrInvalidID)
	}
	if containsHiddenMarker(o.ID) || containsHiddenMarker(o.SourceRoot) || containsHiddenMarker(o.CoordinateFrame) {
		return fmt.Errorf("%w: observation metadata contains forbidden marker", ErrHiddenCauseLeak)
	}
	if o.Turn < 1 || o.Turn > DefaultBudgets().MaxObservations {
		return fmt.Errorf("%w: turn %d outside [1..%d]", ErrBudgetExceeded, o.Turn, DefaultBudgets().MaxObservations)
	}
	if o.AcquisitionTime < 0 || o.ExpiryTime <= o.AcquisitionTime {
		return fmt.Errorf("%w: invalid acquisition/expiry times", ErrInvalidContract)
	}
	if !o.Status.Valid() {
		return fmt.Errorf("%w: invalid observation status %q", ErrInvalidContract, o.Status)
	}
	if err := validateUniqueIDs(o.ParentIDs, 0, DefaultBudgets().MaxSourceRefs, "parent_ids"); err != nil {
		return err
	}
	if slices.Contains(o.ParentIDs, o.ID) {
		return fmt.Errorf("%w: observation %q lists itself as parent", ErrLineageCycle, o.ID)
	}
	if len(o.TransformLineage) > DefaultBudgets().MaxSourceRefs*2 {
		return fmt.Errorf("%w: transform_lineage exceeds bound", ErrBudgetExceeded)
	}
	for _, step := range o.TransformLineage {
		if !IsValidID(step) {
			return fmt.Errorf("%w: invalid transform step %q", ErrInvalidID, step)
		}
		if containsHiddenMarker(step) {
			return fmt.Errorf("%w: transform step contains forbidden marker", ErrHiddenCauseLeak)
		}
	}
	if len(o.FrameHashes) > DefaultBudgets().MaxFramesPerObservation {
		return fmt.Errorf("%w: frame_hashes count %d exceeds %d", ErrBudgetExceeded, len(o.FrameHashes), DefaultBudgets().MaxFramesPerObservation)
	}
	for _, fh := range o.FrameHashes {
		if !IsValidSHA256(fh) {
			return fmt.Errorf("%w: invalid frame hash %q", ErrInvalidDigest, fh)
		}
	}
	if o.PayloadDigest != "" && !IsValidSHA256(o.PayloadDigest) {
		return fmt.Errorf("%w: invalid payload_digest", ErrInvalidDigest)
	}
	return o.Dependencies.Validate(o.ID)
}

// CanonicalJSON validates o and returns its deterministic canonical JSON bytes.
func (o Observation) CanonicalJSON() ([]byte, error) { return CanonicalJSON(o) }

// Digest returns the lowercase 64-hex SHA-256 digest of o's CanonicalJSON.
func (o Observation) Digest() (string, error) { return CanonicalDigest(o) }

// DerivedRoots resolves and deduplicates the ancestor SourceRoots for refIDs
// across observations. It rejects empty refIDs, missing observations/parents,
// empty roots, root mismatches on transformed observations, and lineage cycles.
func DerivedRoots(observations []Observation, refIDs ...string) ([]string, error) {
	if len(refIDs) == 0 {
		return nil, fmt.Errorf("%w: no observation references supplied", ErrMissingRoot)
	}
	idxByID := make(map[string]int, len(observations))
	for i, obs := range observations {
		if !IsValidID(obs.ID) {
			return nil, fmt.Errorf("%w: observation id %q", ErrInvalidID, obs.ID)
		}
		if _, dup := idxByID[obs.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate observation id %q", ErrInvalidContract, obs.ID)
		}
		idxByID[obs.ID] = i
	}
	if len(observations) <= 64 && len(refIDs) <= 64 {
		rootToID := make(map[string]int64, len(observations))
		idToRoot := make([]string, 0, len(observations))
		nodes := make([]specw5.ObsNodeF5, len(observations))
		valErrs := make([]error, len(observations))
		for i, obs := range observations {
			var rootID int64
			if obs.SourceRoot != "" {
				if id, ok := rootToID[obs.SourceRoot]; ok {
					rootID = id
				} else {
					idToRoot = append(idToRoot, obs.SourceRoot)
					rootID = int64(len(idToRoot))
					rootToID[obs.SourceRoot] = rootID
				}
			}
			valErrs[i] = obs.Validate()
			nParents := min(len(obs.ParentIDs), 8)
			pIdxs := make([]int64, nParents)
			for j := range nParents {
				if pidx, ok := idxByID[obs.ParentIDs[j]]; ok {
					pIdxs[j] = int64(pidx)
				} else {
					pIdxs[j] = -1
				}
			}
			nodes[i] = specw5.ObsNodeF5{
				RootId:        rootID,
				ParentIndices: pIdxs,
				ObsValid:      valErrs[i] == nil,
			}
		}
		refIdxs := make([]int64, len(refIDs))
		for i, ref := range refIDs {
			if ref == "" {
				refIdxs[i] = -2
			} else if idx, ok := idxByID[ref]; ok {
				refIdxs[i] = int64(idx)
			} else {
				refIdxs[i] = -1
			}
		}
		res, err := specw5.TryDeriveRootsGraph(nodes, refIdxs)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidContract, err)
		}
		if !res.Ok {
			switch res.ErrCode {
			case 1:
				return nil, fmt.Errorf("%w: observation %q not found", ErrMissingRoot, refIDs[res.ErrRefPos])
			case 2:
				return nil, fmt.Errorf("%w: cycle at observation %q", ErrLineageCycle, observations[res.ErrNodeIdx].ID)
			case 3:
				return nil, fmt.Errorf("%w: observation %q missing source_root", ErrMissingRoot, observations[res.ErrNodeIdx].ID)
			case 4:
				return nil, valErrs[res.ErrNodeIdx]
			case 5:
				obs := observations[res.ErrNodeIdx]
				return nil, fmt.Errorf("%w: observation %q root %q not inherited from parents", ErrRootMismatch, obs.ID, obs.SourceRoot)
			case 6:
				obs := observations[res.ErrNodeIdx]
				pid := obs.ParentIDs[res.ErrRefPos]
				if pid == "" {
					return nil, fmt.Errorf("%w: empty reference id", ErrMissingRoot)
				}
				return nil, fmt.Errorf("%w: observation %q not found", ErrMissingRoot, pid)
			case 7:
				return nil, fmt.Errorf("%w: empty reference id", ErrMissingRoot)
			default:
				return nil, fmt.Errorf("%w: lineage verification failed", ErrInvalidContract)
			}
		}
		out := make([]string, 0, len(idToRoot))
		for b, r := range idToRoot {
			if (res.RootMask & (uint64(1) << b)) != 0 {
				out = append(out, r)
			}
		}
		slices.Sort(out)
		return out, nil
	}
	return derivedRootsLarge(observations, idxByID, refIDs)
}

// derivedRootsLarge preserves unbounded observation-count parity when
// len(observations) > 64 or len(refIDs) > 64.
func derivedRootsLarge(observations []Observation, idxByID map[string]int, refIDs []string) ([]string, error) {
	state := make(map[string]int, len(observations))
	memo := make(map[string][]string, len(observations))
	var visit func(id string) ([]string, error)
	visit = func(id string) ([]string, error) {
		if id == "" {
			return nil, fmt.Errorf("%w: empty reference id", ErrMissingRoot)
		}
		switch state[id] {
		case 1:
			return nil, fmt.Errorf("%w: cycle at observation %q", ErrLineageCycle, id)
		case 2:
			return memo[id], nil
		}
		idx, ok := idxByID[id]
		if !ok {
			return nil, fmt.Errorf("%w: observation %q not found", ErrMissingRoot, id)
		}
		obs := observations[idx]
		state[id] = 1
		if obs.SourceRoot == "" {
			return nil, fmt.Errorf("%w: observation %q missing source_root", ErrMissingRoot, id)
		}
		if err := obs.Validate(); err != nil {
			return nil, err
		}
		var roots []string
		if len(obs.ParentIDs) == 0 {
			roots = []string{obs.SourceRoot}
		} else {
			rootSet := make(map[string]struct{})
			for _, pid := range obs.ParentIDs {
				pRoots, err := visit(pid)
				if err != nil {
					return nil, err
				}
				for _, r := range pRoots {
					rootSet[r] = struct{}{}
				}
			}
			if _, inherited := rootSet[obs.SourceRoot]; !inherited {
				return nil, fmt.Errorf("%w: observation %q root %q not inherited from parents", ErrRootMismatch, id, obs.SourceRoot)
			}
			roots = make([]string, 0, len(rootSet))
			for r := range rootSet {
				roots = append(roots, r)
			}
			slices.Sort(roots)
		}
		state[id] = 2
		memo[id] = roots
		return roots, nil
	}
	outSet := make(map[string]struct{})
	for _, ref := range refIDs {
		roots, err := visit(ref)
		if err != nil {
			return nil, err
		}
		for _, r := range roots {
			outSet[r] = struct{}{}
		}
	}
	out := make([]string, 0, len(outSet))
	for r := range outSet {
		out = append(out, r)
	}
	slices.Sort(out)
	return out, nil
}

// FieldUnknowns records explicit per-field abstention flags on Estimate.
type FieldUnknowns struct {
	Object     bool `json:"object"`
	Color      bool `json:"color"`
	Horizontal bool `json:"horizontal"`
	Vertical   bool `json:"vertical"`
	Action     bool `json:"action"`
}

// Estimate is Contract 3: immutable revision of a bounded two-axis scene estimate
// without free-form explanations or model/worker identities.
type Estimate struct {
	RevisionID string         `json:"revision_id"`
	EpisodeID  string         `json:"episode_id"`
	Turn       int            `json:"turn"`
	Subject    string         `json:"subject"`
	EventTime  int64          `json:"event_time"`
	Role       EstimateRole   `json:"role"`
	Object     string         `json:"object"`
	Color      string         `json:"color"`
	Horizontal string         `json:"horizontal"`
	Vertical   string         `json:"vertical"`
	Action     string         `json:"action"`
	Unknowns   FieldUnknowns  `json:"unknowns"`
	SourceRefs []string       `json:"source_refs"`
	Status     EstimateStatus `json:"status"`
}

// ExpectedUnknowns computes the FieldUnknowns matching e's five scene attributes.
func (e Estimate) ExpectedUnknowns() FieldUnknowns {
	u, err := specw5.TryExpectedUnknowns(
		e.Object == Unknown,
		e.Color == Unknown,
		e.Horizontal == Unknown,
		e.Vertical == Unknown,
		e.Action == Unknown,
	)
	if err != nil {
		return FieldUnknowns{
			Object:     e.Object == Unknown,
			Color:      e.Color == Unknown,
			Horizontal: e.Horizontal == Unknown,
			Vertical:   e.Vertical == Unknown,
			Action:     e.Action == Unknown,
		}
	}
	return FieldUnknowns{
		Object:     u.Object,
		Color:      u.Color,
		Horizontal: u.Horizontal,
		Vertical:   u.Vertical,
		Action:     u.Action,
	}
}

// WithSyncedUnknowns returns a copy of e with Unknowns populated from its fields.
func (e Estimate) WithSyncedUnknowns() Estimate {
	e.Unknowns = e.ExpectedUnknowns()
	return e
}

func (e Estimate) normalized() Estimate {
	cp := e
	cp.SourceRefs = nonNilSlice(e.SourceRefs)
	return cp
}

func (e Estimate) normalizedAny() any { return e.normalized() }

// Validate checks Estimate scene vocabulary, per-field unknowns consistency,
// bounded IDs, and source reference rules.
func (e Estimate) Validate() error {
	if !IsValidID(e.RevisionID) || !IsValidID(e.EpisodeID) || !IsValidID(e.Subject) {
		return fmt.Errorf("%w: invalid estimate identifier", ErrInvalidID)
	}
	var sceneErr error
	for _, pair := range []struct {
		field EstimateField
		val   string
	}{
		{FieldObject, e.Object},
		{FieldColor, e.Color},
		{FieldHorizontal, e.Horizontal},
		{FieldVertical, e.Vertical},
		{FieldAction, e.Action},
	} {
		if err := ValidateSceneField(pair.field, pair.val); err != nil {
			sceneErr = err
			break
		}
	}
	refsErr := validateUniqueIDs(e.SourceRefs, 0, DefaultBudgets().MaxSourceRefs, "source_refs")
	anyKnown := e.Object != Unknown || e.Color != Unknown || e.Horizontal != Unknown || e.Vertical != Unknown || e.Action != Unknown
	res, err := specw5.TryValidateEstimateRules(
		int64(e.Turn),
		e.EventTime,
		e.Role.Valid(),
		e.Status.Valid(),
		sceneErr == nil,
		e.Unknowns == e.ExpectedUnknowns(),
		refsErr == nil,
		anyKnown,
		int64(len(e.SourceRefs)),
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: turn %d outside [1..%d]", ErrBudgetExceeded, e.Turn, DefaultBudgets().MaxObservations)
		case 2:
			return fmt.Errorf("%w: negative event_time", ErrInvalidContract)
		case 3:
			return fmt.Errorf("%w: invalid role or status", ErrInvalidContract)
		case 10:
			return sceneErr
		case 4:
			return fmt.Errorf("%w: field unknowns %+v mismatch attribute values %+v", ErrInvalidContract, e.Unknowns, e.ExpectedUnknowns())
		case 11:
			return refsErr
		case 5:
			return fmt.Errorf("%w: known estimate attributes require at least one source_ref", ErrMissingRoot)
		default:
			return fmt.Errorf("%w: invalid estimate", ErrInvalidContract)
		}
	}
	return nil
}

// CanonicalJSON validates e and returns its deterministic canonical JSON bytes.
func (e Estimate) CanonicalJSON() ([]byte, error) { return CanonicalJSON(e) }

// Digest returns the lowercase 64-hex SHA-256 digest of e's CanonicalJSON.
func (e Estimate) Digest() (string, error) { return CanonicalDigest(e) }

// Challenge is Contract 4: bounded control challenge or proposal targeting one
// Estimate revision and field. It carries zero permission-grant fields and zero
// self-declared independent-origin-count fields.
type Challenge struct {
	ChallengeID      string          `json:"challenge_id"`
	EpisodeID        string          `json:"episode_id"`
	SourceCheck      SwitchRole      `json:"source_check"`
	TargetRevisionID string          `json:"target_revision_id"`
	TargetField      EstimateField   `json:"target_field"`
	ReasonCode       ChallengeReason `json:"reason_code"`
	ProposedValue    string          `json:"proposed_value,omitempty"`
	RivalValue       string          `json:"rival_value,omitempty"`
	SupportingRefs   []string        `json:"supporting_refs"`
	ConflictingRefs  []string        `json:"conflicting_refs"`
	RemainingRounds  int             `json:"remaining_rounds"`
	ReplyDeadline    int64           `json:"reply_deadline"`
}

func (c Challenge) normalized() Challenge {
	cp := c
	cp.SupportingRefs = nonNilSlice(c.SupportingRefs)
	cp.ConflictingRefs = nonNilSlice(c.ConflictingRefs)
	return cp
}

func (c Challenge) normalizedAny() any { return c.normalized() }

// Validate checks Challenge fields, target-field vocabulary, disjoint ref sets,
// and round/deadline bounds.
func (c Challenge) Validate() error {
	if !IsValidID(c.ChallengeID) || !IsValidID(c.EpisodeID) || !IsValidID(c.TargetRevisionID) {
		return fmt.Errorf("%w: invalid challenge identifier", ErrInvalidID)
	}
	var valuesErr error
	if c.ProposedValue != "" {
		valuesErr = ValidateSceneField(c.TargetField, c.ProposedValue)
	}
	if valuesErr == nil && c.RivalValue != "" {
		valuesErr = ValidateSceneField(c.TargetField, c.RivalValue)
	}
	refsErr := validateUniqueIDs(c.SupportingRefs, 0, DefaultBudgets().MaxSourceRefs, "supporting_refs")
	if refsErr == nil {
		refsErr = validateUniqueIDs(c.ConflictingRefs, 0, DefaultBudgets().MaxSourceRefs, "conflicting_refs")
	}
	var overlapRef string
	for _, ref := range c.SupportingRefs {
		if slices.Contains(c.ConflictingRefs, ref) {
			overlapRef = ref
			break
		}
	}
	res, err := specw5.TryValidateChallengeRules(
		c.SourceCheck.Valid(),
		c.TargetField.Valid(),
		c.ReasonCode.Valid(),
		valuesErr == nil,
		c.ProposedValue != "" && c.RivalValue != "" && c.ProposedValue == c.RivalValue,
		refsErr == nil,
		overlapRef != "",
		int64(c.RemainingRounds),
		c.ReplyDeadline,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: invalid challenge check/field/reason", ErrInvalidContract)
		case 10:
			return valuesErr
		case 2:
			return fmt.Errorf("%w: rival_value %q matches proposed_value", ErrInvalidContract, c.RivalValue)
		case 11:
			return refsErr
		case 3:
			return fmt.Errorf("%w: ref %q appears in both supporting_refs and conflicting_refs", ErrInvalidContract, overlapRef)
		case 4:
			return fmt.Errorf("%w: remaining_rounds %d outside [0..%d]", ErrBudgetExceeded, c.RemainingRounds, DefaultBudgets().MaxChallengeRounds)
		case 5:
			return fmt.Errorf("%w: reply_deadline must be positive", ErrInvalidContract)
		default:
			return fmt.Errorf("%w: invalid challenge", ErrInvalidContract)
		}
	}
	return nil
}

// CanonicalJSON validates c and returns its deterministic canonical JSON bytes.
func (c Challenge) CanonicalJSON() ([]byte, error) { return CanonicalJSON(c) }

// Digest returns the lowercase 64-hex SHA-256 digest of c's CanonicalJSON.
func (c Challenge) Digest() (string, error) { return CanonicalDigest(c) }

// ViewAnswer is Contract 5: blinded fresh-reader view pin and final answer.
// It carries zero worker identities, answer keys, or fault labels.
type ViewAnswer struct {
	QuestionID            string           `json:"question_id"`
	EpisodeID             string           `json:"episode_id"`
	ScopePin              string           `json:"scope_pin"`
	ViewDigest            string           `json:"view_digest"`
	AuthorizedEvidenceIDs []string         `json:"authorized_evidence_ids"`
	Answer                string           `json:"answer"`
	AbstentionReason      AbstentionReason `json:"abstention_reason,omitempty"`
	Citations             []string         `json:"citations"`
	RetrievedBytes        int              `json:"retrieved_bytes"`
	CompletionTime        int64            `json:"completion_time"`
	Deadline              int64            `json:"deadline"`
}

func (a ViewAnswer) normalized() ViewAnswer {
	cp := a
	cp.AuthorizedEvidenceIDs = nonNilSlice(a.AuthorizedEvidenceIDs)
	cp.Citations = nonNilSlice(a.Citations)
	return cp
}

func (a ViewAnswer) normalizedAny() any { return a.normalized() }

// OnTime reports whether the answer finished at or before its deadline.
func (a ViewAnswer) OnTime() bool {
	ok, err := specw5.TryViewAnswerOnTime(a.CompletionTime, a.Deadline)
	if err != nil {
		return false
	}
	return ok
}

// Validate checks ViewAnswer scope pins, evidence/citation bounds, timing,
// and answer/abstention consistency.
func (a ViewAnswer) Validate() error {
	if !IsValidID(a.QuestionID) || !IsValidID(a.EpisodeID) || !IsValidID(a.ScopePin) {
		return fmt.Errorf("%w: invalid view answer identifier", ErrInvalidID)
	}
	if !IsValidSHA256(a.ViewDigest) {
		return fmt.Errorf("%w: invalid view_digest", ErrInvalidDigest)
	}
	if err := validateUniqueIDs(a.AuthorizedEvidenceIDs, 0, DefaultBudgets().MaxEvidenceIDs, "authorized_evidence_ids"); err != nil {
		return err
	}
	if err := validateUniqueIDs(a.Citations, 0, DefaultBudgets().MaxCitations, "citations"); err != nil {
		return err
	}
	aVal, aTL, aVU := packBoundedUTF8(a.Answer, 32)
	rVal, rTL, rVU := packBoundedUTF8(string(a.AbstentionReason), 32)
	res, err := specw5.TryValidateViewAnswerRules(
		int64(a.RetrievedBytes), a.CompletionTime, a.Deadline,
		aVal, aTL, aVU,
		rVal, rTL, rVU,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: invalid retrieved_bytes or timing", ErrInvalidContract)
		case 2:
			return fmt.Errorf("%w: non-abstaining answer %q must be a known scene/boolean token", ErrInvalidVocab, a.Answer)
		case 3:
			return fmt.Errorf("%w: invalid abstention_reason %q", ErrInvalidContract, a.AbstentionReason)
		case 4:
			return fmt.Errorf("%w: failure/timeout answer %q must be empty or unknown", ErrInvalidContract, a.Answer)
		case 5:
			return fmt.Errorf("%w: abstaining answer %q must be %q", ErrInvalidContract, a.Answer, Unknown)
		default:
			return fmt.Errorf("%w: invalid view answer", ErrInvalidContract)
		}
	}
	return nil
}

// CanonicalJSON validates a and returns its deterministic canonical JSON bytes.
func (a ViewAnswer) CanonicalJSON() ([]byte, error) { return CanonicalJSON(a) }

// Digest returns the lowercase 64-hex SHA-256 digest of a's CanonicalJSON.
func (a ViewAnswer) Digest() (string, error) { return CanonicalDigest(a) }

// CostLedger records bounded non-negative resource consumption for one Receipt.
type CostLedger struct {
	Calls         int `json:"calls"`
	InputTokens   int `json:"input_tokens"`
	OutputTokens  int `json:"output_tokens"`
	EvidenceReads int `json:"evidence_reads"`
	PeerBytes     int `json:"peer_bytes"`
	Retries       int `json:"retries"`
}

// Validate verifies all CostLedger counters are non-negative and within limits.
func (c CostLedger) Validate() error {
	res, err := specw5.TryValidateCostLedger(
		int64(c.Calls), int64(c.InputTokens), int64(c.OutputTokens),
		int64(c.EvidenceReads), int64(c.PeerBytes), int64(c.Retries),
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !res.Ok {
		if res.Err == 1 {
			return fmt.Errorf("%w: negative cost counter", ErrInvalidContract)
		}
		return fmt.Errorf("%w: cost counter exceeds manifest budget", ErrBudgetExceeded)
	}
	return nil
}

// Receipt is Contract 6: immutable execution receipt committing to event lineage,
// generation, timing, cost, policy digest, and input/output digests.
type Receipt struct {
	Schema         string        `json:"schema"`
	TrialID        string        `json:"trial_id"`
	BranchID       string        `json:"branch_id"`
	EventID        string        `json:"event_id"`
	ParentEventID  string        `json:"parent_event_id,omitempty"`
	Actor          string        `json:"actor"`
	Slot           SlotID        `json:"slot"`
	Generation     uint64        `json:"generation"`
	Sequence       uint64        `json:"sequence"`
	LogicalTime    int64         `json:"logical_time"`
	ObservedTimeMS int64         `json:"observed_time_ms"`
	Status         ReceiptStatus `json:"status"`
	OriginKind     OriginKind    `json:"origin_kind"`
	Cost           CostLedger    `json:"cost"`
	PolicyDigest   string        `json:"policy_digest"`
	InputDigest    string        `json:"input_digest"`
	OutputDigest   string        `json:"output_digest,omitempty"`
}

func (r Receipt) normalizedAny() any { return r }

// Validate checks Receipt schema, IDs, generation, timing, cost, and digests.
func (r Receipt) Validate() error {
	var badID string
	idsOK := true
	for _, id := range []string{r.TrialID, r.BranchID, r.EventID, r.Actor} {
		if !IsValidID(id) {
			badID = id
			idsOK = false
			break
		}
	}
	costErr := r.Cost.Validate()
	sVal, sTL, sVU := packBoundedUTF8(string(r.Status), 16)
	res, err := specw5.TryValidateReceiptRules(
		r.Schema == ReceiptSchema,
		idsOK,
		r.ParentEventID != "",
		IsValidID(r.ParentEventID),
		r.ParentEventID == r.EventID,
		r.Slot.Valid(),
		r.Status.Valid(),
		r.OriginKind.Valid(),
		r.Generation,
		r.LogicalTime,
		r.ObservedTimeMS,
		costErr == nil,
		IsValidSHA256(r.PolicyDigest),
		IsValidSHA256(r.InputDigest),
		r.OutputDigest == "",
		IsValidSHA256(r.OutputDigest),
		sVal, sTL, sVU,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: unexpected receipt schema %q", ErrInvalidContract, r.Schema)
		case 10:
			return fmt.Errorf("%w: invalid receipt id %q", ErrInvalidID, badID)
		case 2:
			return fmt.Errorf("%w: invalid parent_event_id %q", ErrInvalidID, r.ParentEventID)
		case 3:
			return fmt.Errorf("%w: invalid receipt slot/status/origin", ErrInvalidContract)
		case 4:
			return fmt.Errorf("%w: generation must be >= 1", ErrInvalidContract)
		case 5:
			return fmt.Errorf("%w: negative receipt time", ErrInvalidContract)
		case 11:
			return costErr
		case 6:
			return fmt.Errorf("%w: invalid policy or input digest", ErrInvalidDigest)
		case 7:
			return fmt.Errorf("%w: status %q requires valid output_digest", ErrInvalidDigest, r.Status)
		case 8:
			return fmt.Errorf("%w: invalid output_digest", ErrInvalidDigest)
		default:
			return fmt.Errorf("%w: invalid receipt", ErrInvalidContract)
		}
	}
	return nil
}

// CanonicalJSON validates r and returns its deterministic canonical JSON bytes.
func (r Receipt) CanonicalJSON() ([]byte, error) { return CanonicalJSON(r) }

// Digest returns the lowercase 64-hex SHA-256 digest of r's CanonicalJSON.
func (r Receipt) Digest() (string, error) { return CanonicalDigest(r) }

// CorruptedObservation records evaluator-only corrupted fields for one observation.
type CorruptedObservation struct {
	ObservationID string          `json:"observation_id"`
	Fields        []EstimateField `json:"fields"`
}

// Validate checks CorruptedObservation bounds and uniqueness.
func (c CorruptedObservation) Validate() error {
	if !IsValidID(c.ObservationID) {
		return fmt.Errorf("%w: invalid observation_id %q", ErrInvalidID, c.ObservationID)
	}
	nCopy := min(len(c.Fields), 5)
	f5Fields := make([]string, nCopy)
	badUTF8Idx := int64(-1)
	for i := range nCopy {
		v, tl, vu := packBoundedUTF8(string(c.Fields[i]), 16)
		if tl || !vu {
			if badUTF8Idx < 0 {
				badUTF8Idx = int64(i)
			}
			f5Fields[i] = ""
		} else {
			f5Fields[i] = v
		}
	}
	out, err := specw5.TryValidateCorruptedFields(f5Fields, int64(len(c.Fields)), badUTF8Idx)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !out.Ok {
		switch out.ErrCode {
		case 1:
			return fmt.Errorf("%w: invalid corrupted field count %d", ErrInvalidContract, len(c.Fields))
		case 2:
			return fmt.Errorf("%w: invalid corrupted field %q", ErrInvalidVocab, c.Fields[out.BadIndex])
		case 3:
			return fmt.Errorf("%w: duplicate corrupted field %q", ErrInvalidContract, c.Fields[out.BadIndex])
		default:
			return fmt.Errorf("%w: invalid corrupted observation", ErrInvalidContract)
		}
	}
	return nil
}

// HiddenCause records an evaluator-only latent common cause affecting observations.
type HiddenCause struct {
	CauseID              string   `json:"cause_id"`
	Kind                 string   `json:"kind"`
	AffectedObservations []string `json:"affected_observations"`
}

// Validate checks HiddenCause identifiers and affected observation list.
func (h HiddenCause) Validate() error {
	if !IsValidID(h.CauseID) || !IsValidID(h.Kind) {
		return fmt.Errorf("%w: invalid hidden cause id/kind", ErrInvalidID)
	}
	return validateUniqueIDs(h.AffectedObservations, 1, DefaultBudgets().MaxObservations, "affected_observations")
}

// FaultTruth captures the evaluator-only damage, corruption, and hidden causes.
type FaultTruth struct {
	NoiseRegime           NoiseRegime            `json:"noise_regime"`
	OfflineSlots          []SlotID               `json:"offline_slots"`
	CorruptedObservations []CorruptedObservation `json:"corrupted_observations"`
	HiddenCauses          []HiddenCause          `json:"hidden_causes"`
}

func (f FaultTruth) normalized() FaultTruth {
	cp := f
	cp.OfflineSlots = nonNilSlice(f.OfflineSlots)
	cp.CorruptedObservations = nonNilSlice(f.CorruptedObservations)
	for i := range cp.CorruptedObservations {
		cp.CorruptedObservations[i].Fields = nonNilSlice(cp.CorruptedObservations[i].Fields)
	}
	cp.HiddenCauses = nonNilSlice(f.HiddenCauses)
	for i := range cp.HiddenCauses {
		cp.HiddenCauses[i].AffectedObservations = nonNilSlice(cp.HiddenCauses[i].AffectedObservations)
	}
	return cp
}

// Validate checks FaultTruth enums, slot bounds, corruptions, and hidden causes.
func (f FaultTruth) Validate() error {
	if !f.NoiseRegime.Valid() {
		return fmt.Errorf("%w: invalid noise_regime %q", ErrInvalidContract, f.NoiseRegime)
	}
	if len(f.OfflineSlots) > DefaultBudgets().MaxSlots {
		return fmt.Errorf("%w: offline_slots exceeds %d", ErrBudgetExceeded, DefaultBudgets().MaxSlots)
	}
	seenSlots := make(map[SlotID]struct{}, len(f.OfflineSlots))
	for _, s := range f.OfflineSlots {
		if !s.Valid() {
			return fmt.Errorf("%w: invalid offline slot %q", ErrInvalidContract, s)
		}
		if _, dup := seenSlots[s]; dup {
			return fmt.Errorf("%w: duplicate offline slot %q", ErrInvalidContract, s)
		}
		seenSlots[s] = struct{}{}
	}
	if len(f.CorruptedObservations) > DefaultBudgets().MaxObservations {
		return fmt.Errorf("%w: corrupted_observations exceeds %d", ErrBudgetExceeded, DefaultBudgets().MaxObservations)
	}
	seenObs := make(map[string]struct{}, len(f.CorruptedObservations))
	for _, co := range f.CorruptedObservations {
		if err := co.Validate(); err != nil {
			return err
		}
		if _, dup := seenObs[co.ObservationID]; dup {
			return fmt.Errorf("%w: duplicate corrupted observation %q", ErrInvalidContract, co.ObservationID)
		}
		seenObs[co.ObservationID] = struct{}{}
	}
	if len(f.HiddenCauses) > DefaultBudgets().MaxObservations {
		return fmt.Errorf("%w: hidden_causes exceeds %d", ErrBudgetExceeded, DefaultBudgets().MaxObservations)
	}
	seenCauses := make(map[string]struct{}, len(f.HiddenCauses))
	for _, hc := range f.HiddenCauses {
		if err := hc.Validate(); err != nil {
			return err
		}
		if _, dup := seenCauses[hc.CauseID]; dup {
			return fmt.Errorf("%w: duplicate hidden cause %q", ErrInvalidContract, hc.CauseID)
		}
		seenCauses[hc.CauseID] = struct{}{}
	}
	return nil
}

// Resolution is Contract 7: evaluator-only ground truth, acceptable support sets,
// and sealed fault truth. Workers and readers must never receive Resolution.
type Resolution struct {
	Schema                string     `json:"schema"`
	EpisodeID             string     `json:"episode_id"`
	QuestionID            string     `json:"question_id"`
	Split                 WorldSplit `json:"split"`
	AnswerableIntact      bool       `json:"answerable_intact"`
	ExpectedValue         string     `json:"expected_value"`
	AcceptableSupportSets [][]string `json:"acceptable_support_sets"`
	FaultTruth            FaultTruth `json:"fault_truth"`
	SealedAt              int64      `json:"sealed_at"`
}

func (r Resolution) normalized() Resolution {
	cp := r
	if r.AcceptableSupportSets == nil {
		cp.AcceptableSupportSets = [][]string{}
	} else {
		cp.AcceptableSupportSets = make([][]string, len(r.AcceptableSupportSets))
		for i, set := range r.AcceptableSupportSets {
			cp.AcceptableSupportSets[i] = nonNilSlice(set)
		}
	}
	cp.FaultTruth = r.FaultTruth.normalized()
	return cp
}

func (r Resolution) normalizedAny() any { return r.normalized() }

// Validate checks Resolution schema, answerability invariants, support sets, and FaultTruth.
func (r Resolution) Validate() error {
	var supportErr error
	if r.AnswerableIntact && len(r.AcceptableSupportSets) > 0 && len(r.AcceptableSupportSets) <= DefaultBudgets().MaxSupportSets {
		for i, set := range r.AcceptableSupportSets {
			if err := validateUniqueIDs(set, 1, DefaultBudgets().MaxSourceRefs, fmt.Sprintf("acceptable_support_sets[%d]", i)); err != nil {
				supportErr = err
				break
			}
		}
	}
	res, err := specw5.TryValidateResolutionRules(
		r.Schema == ResolutionSchema,
		IsValidID(r.EpisodeID) && IsValidID(r.QuestionID),
		r.Split.Valid(),
		IsValidAnswer(r.ExpectedValue),
		r.ExpectedValue == Unknown,
		r.AnswerableIntact,
		int64(len(r.AcceptableSupportSets)),
		supportErr == nil,
		r.SealedAt,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: unexpected resolution schema %q", ErrInvalidContract, r.Schema)
		case 2:
			return fmt.Errorf("%w: invalid resolution identifier", ErrInvalidID)
		case 3:
			return fmt.Errorf("%w: invalid split %q", ErrInvalidSplit, r.Split)
		case 4:
			return fmt.Errorf("%w: invalid expected_value %q", ErrInvalidVocab, r.ExpectedValue)
		case 5:
			return fmt.Errorf("%w: unanswerable probe must expect %q", ErrInvalidContract, Unknown)
		case 6:
			return fmt.Errorf("%w: unanswerable probe must have empty support sets", ErrInvalidContract)
		case 7:
			return fmt.Errorf("%w: answerable probe cannot expect %q", ErrInvalidContract, Unknown)
		case 8:
			return fmt.Errorf("%w: acceptable_support_sets count %d outside [1..%d]", ErrBudgetExceeded, len(r.AcceptableSupportSets), DefaultBudgets().MaxSupportSets)
		case 10:
			return supportErr
		case 9:
			return fmt.Errorf("%w: negative sealed_at", ErrInvalidContract)
		default:
			return fmt.Errorf("%w: invalid resolution", ErrInvalidContract)
		}
	}
	return r.FaultTruth.Validate()
}

// CanonicalJSON validates r and returns its deterministic canonical JSON bytes.
func (r Resolution) CanonicalJSON() ([]byte, error) { return CanonicalJSON(r) }

// Digest returns the lowercase 64-hex SHA-256 digest of r's CanonicalJSON.
func (r Resolution) Digest() (string, error) { return CanonicalDigest(r) }

// PracticeOutcome is the separate learning-eligible record containing only
// independently verified SplitPractice outcomes (never confirmation/selection/
// replication evaluations, forecasts, or transcripts).
type PracticeOutcome struct {
	Schema                 string          `json:"schema"`
	OutcomeID              string          `json:"outcome_id"`
	EpisodeID              string          `json:"episode_id"`
	QuestionID             string          `json:"question_id"`
	Split                  WorldSplit      `json:"split"`
	Verified               bool            `json:"verified"`
	EvaluatorReceiptDigest string          `json:"evaluator_receipt_digest"`
	ControlMask            ControlMask     `json:"control_mask"`
	ReviewMode             ReviewMode      `json:"review_mode"`
	ConsultedEdges         []ChallengeEdge `json:"consulted_edges"`
	FailureCategory        FailureCategory `json:"failure_category"`
	Useful                 bool            `json:"useful"`
	Correct                bool            `json:"correct"`
	Supported              bool            `json:"supported"`
	OnTime                 bool            `json:"on_time"`
	Abstained              bool            `json:"abstained"`
	ScopeLimitation        string          `json:"scope_limitation"`
	RecordedAt             int64           `json:"recorded_at"`
}

func (o PracticeOutcome) normalized() PracticeOutcome {
	cp := o
	cp.ConsultedEdges = nonNilSlice(o.ConsultedEdges)
	return cp
}

func (o PracticeOutcome) normalizedAny() any { return o.normalized() }

// Validate enforces practice-split isolation, independent verification, outcome
// consistency, and bounded non-transcript labels.
func (o PracticeOutcome) Validate() error {
	edgesErr := validateChallengeEdges(o.ConsultedEdges, o.ControlMask, o.ReviewMode)
	res, err := specw5.TryValidatePracticeOutcomeRules(
		o.Schema == PracticeOutcomeSchema,
		IsValidID(o.OutcomeID) && IsValidID(o.EpisodeID) && IsValidID(o.QuestionID),
		o.Split == SplitPractice,
		o.Verified,
		IsValidSHA256(o.EvaluatorReceiptDigest),
		o.ReviewMode.Valid(),
		o.FailureCategory.Valid(),
		edgesErr == nil,
		o.Useful,
		o.Correct,
		o.Supported,
		o.OnTime,
		o.Abstained,
		o.FailureCategory == FailureNone,
		IsValidLabel(o.ScopeLimitation) && !containsHiddenMarker(o.ScopeLimitation),
		o.RecordedAt,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: unexpected practice outcome schema %q", ErrInvalidContract, o.Schema)
		case 2:
			return fmt.Errorf("%w: invalid practice outcome identifier", ErrInvalidID)
		case 3:
			return fmt.Errorf("%w: practice outcome requires split %q, got %q", ErrInvalidSplit, SplitPractice, o.Split)
		case 4:
			return fmt.Errorf("%w: practice outcome must be independently verified", ErrUnverifiedOutcome)
		case 5:
			return fmt.Errorf("%w: invalid evaluator_receipt_digest", ErrInvalidDigest)
		case 6:
			return fmt.Errorf("%w: invalid review_mode or failure_category", ErrInvalidContract)
		case 10:
			return edgesErr
		case 7:
			return fmt.Errorf("%w: useful practice outcome contradicts component flags or failure_category", ErrInvalidContract)
		case 8:
			return fmt.Errorf("%w: invalid scope_limitation", ErrInvalidContract)
		case 9:
			return fmt.Errorf("%w: negative recorded_at", ErrInvalidContract)
		default:
			return fmt.Errorf("%w: invalid practice outcome", ErrInvalidContract)
		}
	}
	return nil
}

// CanonicalJSON validates o and returns its deterministic canonical JSON bytes.
func (o PracticeOutcome) CanonicalJSON() ([]byte, error) { return CanonicalJSON(o) }

// Digest returns the lowercase 64-hex SHA-256 digest of o's CanonicalJSON.
func (o PracticeOutcome) Digest() (string, error) { return CanonicalDigest(o) }

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func validateUniqueIDs(ids []string, minLen, maxLen int, field string) error {
	if len(ids) < minLen || len(ids) > maxLen {
		return fmt.Errorf("%w: %s count %d outside [%d..%d]", ErrBudgetExceeded, field, len(ids), minLen, maxLen)
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if !IsValidID(id) {
			return fmt.Errorf("%w: invalid id %q in %s", ErrInvalidID, id, field)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("%w: duplicate id %q in %s", ErrInvalidContract, id, field)
		}
		seen[id] = struct{}{}
	}
	return nil
}
