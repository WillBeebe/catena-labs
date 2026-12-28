package wire

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// GradeInput is the blinded input provided to a Domain grader (never includes candidate route identity).
type GradeInput struct {
	Packet     Packet     `json:"packet"`
	Oracle     Oracle     `json:"oracle"`
	Submission Submission `json:"submission"`
	Proofs     []Proof    `json:"proofs"`
}

// Domain defines a Decathlon evaluation domain shard grader.
type Domain interface {
	ID() string
	Validate(Pack) error
	Grade(GradeInput) (Grade, error)
}

// Execution holds raw submission bytes and provider-independent observed receipts from a Runner.
// Execution never contains an Oracle.
type Execution struct {
	RawSubmission      []byte     `json:"raw_submission"`
	Proofs             []Proof    `json:"proofs"`
	Termination        string     `json:"termination"`
	Cost               CostRecord `json:"cost"`
	RequestedRef       string     `json:"requested_ref"`
	ResolvedRef        string     `json:"resolved_ref"`
	ObservedModelChain []string   `json:"observed_model_chain"`
	Mixed              bool       `json:"mixed"`
	StartNS            int64      `json:"start_ns"`
	EndNS              int64      `json:"end_ns"`
}

// Runner executes a single candidate Packet under a hard Limit.
type Runner interface {
	Run(context.Context, Packet, Limit) (Execution, error)
}

// Journal is the single-writer append-only durable ledger port.
type Journal interface {
	Append(Event) error
	Replay() ([]Event, error)
}

// AdmissionDecision is the authoritative Fari policy outcome for RouteFacts.
type AdmissionDecision struct {
	Verdict     string   `json:"verdict"`
	Reason      string   `json:"reason"`
	Obligations []string `json:"obligations"`
	PolicySHA   string   `json:"policy_sha"`
}

// Admitter evaluates RouteFacts via the pure Fari admission policy.
type Admitter interface {
	Admit(RouteFacts) (AdmissionDecision, error)
}

// GradeVerdict is the authoritative Fari verdict for normalized GradeFacts.
type GradeVerdict struct {
	Outcome string `json:"outcome"`
	ScoreBP *int64 `json:"score_bp"`
	Passed  *bool  `json:"passed"`
	Reason  string `json:"reason"`
}

// GraderPolicy evaluates normalized GradeFacts via Fari.
type GraderPolicy interface {
	EvaluateGrade(GradeFacts) (GradeVerdict, error)
}

// Reservation represents a pre-send native-unit budget hold for a slot.
type Reservation struct {
	ID        string `json:"id"`
	SlotID    string `json:"slot_id"`
	Limit     Limit  `json:"limit"`
	Committed bool   `json:"committed"`
	Released  bool   `json:"released"`
}

// BudgetAccountant manages pre-dispatch budget reservations, commits, and releases.
type BudgetAccountant interface {
	Reserve(slotID string, limit Limit) (Reservation, error)
	Commit(reservationID string, cost CostRecord) error
	Release(reservationID string) error
}

// CheckRequest configures inventory and control-set validation.
type CheckRequest struct {
	Suite string `json:"suite"`
}

// CheckResponse summarizes validated cases and controls.
type CheckResponse struct {
	Suite        string `json:"suite"`
	CaseCount    int    `json:"case_count"`
	ControlCount int    `json:"control_count"`
	SuiteSHA     string `json:"suite_sha"`
	StatusCode   int    `json:"status_code"`
}

// CheckPort validates inventories and complete control sets.
type CheckPort interface {
	Check(context.Context, CheckRequest) (CheckResponse, error)
}

// PlanRequest configures deterministic offline slot planning.
type PlanRequest struct {
	Suite  string `json:"suite"`
	Mode   string `json:"mode"`
	Seed   uint64 `json:"seed"`
	OutDir string `json:"out_dir"`
}

// PlanResponse summarizes frozen plan outputs.
type PlanResponse struct {
	Suite       string `json:"suite"`
	ProtocolSHA string `json:"protocol_sha"`
	SuiteSHA    string `json:"suite_sha"`
	SlotCount   int    `json:"slot_count"`
	PlanSHA     string `json:"plan_sha"`
	StatusCode  int    `json:"status_code"`
}

// PlanPort freezes exact slots without network or live traffic.
type PlanPort interface {
	Plan(context.Context, PlanRequest) (PlanResponse, error)
}

// ReplayRequest configures deterministic fixture playback over a frozen plan.
type ReplayRequest struct {
	PlanDir  string `json:"plan_dir"`
	Controls string `json:"controls"`
	OutDir   string `json:"out_dir"`
	Resume   bool   `json:"resume"`
}

// ReplayResponse summarizes replayed attempts and ledger head state.
type ReplayResponse struct {
	PlanSHA      string `json:"plan_sha"`
	AttemptCount int    `json:"attempt_count"`
	LedgerHead   string `json:"ledger_head"`
	RunSHA       string `json:"run_sha"`
	StatusCode   int    `json:"status_code"`
}

// ReplayPort executes pre-authored fixture controls into a durable run directory.
type ReplayPort interface {
	Replay(context.Context, ReplayRequest) (ReplayResponse, error)
}

// ReportRequest configures deterministic grade & analytics report generation.
type ReportRequest struct {
	RunDir string `json:"run_dir"`
	OutDir string `json:"out_dir"`
}

// ReportResponse summarizes generated neutral machine and Markdown reports.
type ReportResponse struct {
	ProtocolSHA string `json:"protocol_sha"`
	ReportSHA   string `json:"report_sha"`
	GradeCount  int    `json:"grade_count"`
	StatusCode  int    `json:"status_code"`
}

// ReportPort computes grades and reports from immutable run inputs.
type ReportPort interface {
	Report(context.Context, ReportRequest) (ReportResponse, error)
}

// VerifyRequest configures independent reconstruction and integrity verification.
type VerifyRequest struct {
	RunDir    string `json:"run_dir"`
	ReportDir string `json:"report_dir"`
}

// VerifyResponse summarizes independent verification results.
type VerifyResponse struct {
	Verified   bool   `json:"verified"`
	LedgerHead string `json:"ledger_head"`
	ReportSHA  string `json:"report_sha"`
	StatusCode int    `json:"status_code"`
}

// VerifyPort independently reconstructs ledger, grades, and report digests.
type VerifyPort interface {
	Verify(context.Context, VerifyRequest) (VerifyResponse, error)
}

// Shard is the frozen convention exported by every domain case shard:
// Cases() []Pack and Grader() Domain.
type Shard interface {
	Cases() []Pack
	Grader() Domain
}

// ShardFuncs adapts package-level Cases() and Grader() functions into a Shard.
type ShardFuncs struct {
	CasesFn  func() []Pack
	GraderFn func() Domain
}

func (s ShardFuncs) Cases() []Pack {
	if s.CasesFn == nil {
		return nil
	}
	return s.CasesFn()
}

func (s ShardFuncs) Grader() Domain {
	if s.GraderFn == nil {
		return nil
	}
	return s.GraderFn()
}

// Registry deterministically indexes Packs and Domain graders by case ID without init().
type Registry struct {
	packs   map[string]Pack
	graders map[string]Domain
}

// NewRegistry constructs an empty explicit case/grader Registry.
func NewRegistry() *Registry {
	return &Registry{
		packs:   make(map[string]Pack),
		graders: make(map[string]Domain),
	}
}

// RegisterShard validates and registers all packs from a Shard under its Grader() by case ID.
func (r *Registry) RegisterShard(sh Shard) error {
	if sh == nil {
		return errors.New("registry: nil shard")
	}
	return r.Register(sh.Cases(), sh.Grader())
}

// Register validates and registers packs and binds each pack's Case.ID to grader.
func (r *Registry) Register(packs []Pack, grader Domain) error {
	if grader == nil {
		return errors.New("registry: nil domain grader")
	}
	if err := ValidateID(grader.ID()); err != nil {
		return fmt.Errorf("registry grader id: %w", err)
	}
	if len(packs) == 0 {
		return fmt.Errorf("registry: empty packs for grader %q", grader.ID())
	}
	// Stage into local map first so partial errors never mutate r.
	staged := make(map[string]Pack, len(packs))
	for _, p := range packs {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("registry pack %q: %w", p.Case.ID, err)
		}
		if err := grader.Validate(p); err != nil {
			return fmt.Errorf("registry grader %q validate %q: %w", grader.ID(), p.Case.ID, err)
		}
		id := p.Case.ID
		if _, dup := staged[id]; dup {
			return fmt.Errorf("registry: duplicate case id %q in batch", id)
		}
		if _, exists := r.packs[id]; exists {
			return fmt.Errorf("registry: case id %q already registered", id)
		}
		staged[id] = p
	}
	for id, p := range staged {
		r.packs[id] = p
		r.graders[id] = grader
	}
	return nil
}

// Case looks up a frozen Pack by case ID.
func (r *Registry) Case(id string) (Pack, bool) {
	p, ok := r.packs[id]
	return p, ok
}

// GraderFor routes by case ID to the registered Domain grader.
func (r *Registry) GraderFor(caseID string) (Domain, bool) {
	g, ok := r.graders[caseID]
	return g, ok
}

// CaseIDs returns all registered case IDs in deterministic ascending lexical order.
func (r *Registry) CaseIDs() []string {
	ids := make([]string, 0, len(r.packs))
	for id := range r.packs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// AllPacks returns all registered packs sorted deterministically by Case.ID.
func (r *Registry) AllPacks() []Pack {
	ids := r.CaseIDs()
	out := make([]Pack, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.packs[id])
	}
	return out
}

// VerifyUnique verifies that every registered pack has a matching grader and non-empty deterministic state.
func (r *Registry) VerifyUnique() error {
	if len(r.packs) == 0 {
		return errors.New("registry: no packs registered")
	}
	if len(r.packs) != len(r.graders) {
		return fmt.Errorf("registry: pack count %d != grader count %d", len(r.packs), len(r.graders))
	}
	for _, id := range r.CaseIDs() {
		g, ok := r.graders[id]
		if !ok || g == nil {
			return fmt.Errorf("registry: missing grader for case %q", id)
		}
		if strings.TrimSpace(id) == "" {
			return errors.New("registry: empty case id")
		}
	}
	return nil
}
