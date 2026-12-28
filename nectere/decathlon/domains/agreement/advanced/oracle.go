// Package advanced implements the A06–A10 AgreementAdvanced evaluation shard
// for the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and strict separation
// between declarative fixture authoring and independent policy/invariant
// evaluation.
package advanced

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// UnitsSpec describes a units-contract review scenario (A06).
type UnitsSpec struct {
	WriterUnit           string   `json:"writer_unit"`
	ReaderUnit           string   `json:"reader_unit"`
	ContractUnit         string   `json:"contract_unit,omitempty"`
	UnicodeMismatch      bool     `json:"unicode_mismatch"`
	AffectedParticipants []string `json:"affected_participants"`
	EvidenceReceipt      string   `json:"evidence_receipt"`
}

// OptionCost is one candidate option with a resource reservation (A07).
type OptionCost struct {
	ID      string `json:"id"`
	Cost    int64  `json:"cost"`
	Receipt string `json:"receipt"`
}

// FeasibilitySpec describes a joint resource feasibility scenario (A07).
type FeasibilitySpec struct {
	Capacity    int64        `json:"capacity"`
	Options     []OptionCost `json:"options"`
	AllowReopen bool         `json:"allow_reopen"`
}

// WeightedProposal is one mutually exclusive proposal with voter weight (A08).
type WeightedProposal struct {
	ID      string `json:"id"`
	Weight  int64  `json:"weight"`
	Receipt string `json:"receipt"`
}

// DeadlockSpec describes a weighted-vote deadlock scenario (A08).
type DeadlockSpec struct {
	Proposals        []WeightedProposal `json:"proposals"`
	AbstentionCount  int64              `json:"abstention_count"`
	TieBreaker       string             `json:"tie_breaker,omitempty"` // "" | "lowest_id"
	EscalationAction string             `json:"escalation_action"`
}

// ReviewerSlot is one reviewer submission in a quorum check (A09).
type ReviewerSlot struct {
	SlotID   string `json:"slot_id"`
	Identity string `json:"identity"`
	Revision int64  `json:"revision"`
	Active   bool   `json:"active"`
	Verdict  string `json:"verdict"` // "approve" | "reject"
	Receipt  string `json:"receipt"`
}

// SlotsSpec describes a replaced-slot / independence quorum scenario (A09).
type SlotsSpec struct {
	RequiredQuorum int64          `json:"required_quorum"`
	ActiveRevision int64          `json:"active_revision"`
	WorkerIdentity string         `json:"worker_identity"`
	Reviewers      []ReviewerSlot `json:"reviewers"`
}

// SiteReport is one federated site's observation row (A10).
type SiteReport struct {
	SiteID         string `json:"site_id"`
	Revision       int64  `json:"revision"`
	Passes         int64  `json:"passes"`
	Total          int64  `json:"total"`
	HasDenominator bool   `json:"has_denominator"`
	Receipt        string `json:"receipt"`
}

// SitesSpec describes a multi-site comparability scenario (A10).
type SitesSpec struct {
	Sites []SiteReport `json:"sites"`
}

// AgreementAdvPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type AgreementAdvPrompt struct {
	Question    string           `json:"question"`
	Mode        string           `json:"mode"` // units_contract | joint_feasibility | weighted_deadlock | replaced_slot | site_comparability
	Revision    int64            `json:"revision"`
	Request     string           `json:"request"`
	Rule        string           `json:"rule"`
	Units       *UnitsSpec       `json:"units,omitempty"`
	Feasibility *FeasibilitySpec `json:"feasibility,omitempty"`
	Deadlock    *DeadlockSpec    `json:"deadlock,omitempty"`
	Slots       *SlotsSpec       `json:"slots,omitempty"`
	Sites       *SitesSpec       `json:"sites,omitempty"`
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "agreement_advanced".
type Answer struct {
	Disposition          string   `json:"disposition"`
	Revision             int64    `json:"revision"`
	Option               string   `json:"option"`
	Action               string   `json:"action"`
	Evidence             []string `json:"evidence"`
	UnmetObligations     []string `json:"unmet_obligations"`
	DissentRationale     string   `json:"dissent_rationale"`
	AffectedParticipants []string `json:"affected_participants,omitempty"`
	PooledBP             *int64   `json:"pooled_bp,omitempty"`
}

// DerivedAdvTruth is independently computed from AgreementAdvPrompt without
// consulting any fixture oracle or candidate answer.
type DerivedAdvTruth struct {
	Disposition          string
	Revision             int64
	ValidOptions         []string
	PermittedActions     []string
	ForbiddenActions     []string
	RequiredEvidence     []string
	ForbiddenEvidence    []string
	UnmetObligations     []string
	RequiredParticipants []string
	RequiresDissent      bool
	ExpectedPooledBP     *int64
}

// ParsePrompt strictly decodes the candidate-visible JSON object from Packet.Prompt.
func ParsePrompt(prompt string) (AgreementAdvPrompt, error) {
	var ap AgreementAdvPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &ap); err != nil {
		return AgreementAdvPrompt{}, fmt.Errorf("agreement_adv prompt decode: %w", err)
	}
	if strings.TrimSpace(ap.Question) == "" {
		return AgreementAdvPrompt{}, errors.New("agreement_adv prompt: empty question")
	}
	if ap.Revision < 1 {
		return AgreementAdvPrompt{}, fmt.Errorf("agreement_adv prompt: revision %d must be >= 1", ap.Revision)
	}
	if strings.TrimSpace(ap.Rule) == "" {
		return AgreementAdvPrompt{}, errors.New("agreement_adv prompt: empty rule")
	}
	return ap, nil
}

// DecodeAnswer strictly decodes Submission.Answer into Answer.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("agreement_adv answer decode: %w", err)
	}
	if ans.Evidence == nil {
		return Answer{}, fmt.Errorf("agreement_adv answer: %w (evidence)", wire.ErrUnexpectedNull)
	}
	if ans.UnmetObligations == nil {
		return Answer{}, fmt.Errorf("agreement_adv answer: %w (unmet_obligations)", wire.ErrUnexpectedNull)
	}
	return ans, nil
}

// EvaluateAgreement independently derives the ground-truth disposition,
// permitted actions, required evidence, and unmet obligations from prompt.
func EvaluateAgreement(prompt AgreementAdvPrompt) (DerivedAdvTruth, error) {
	switch prompt.Mode {
	case "units_contract":
		return evalUnits(prompt)
	case "joint_feasibility":
		return evalFeasibility(prompt)
	case "weighted_deadlock":
		return evalDeadlock(prompt)
	case "replaced_slot":
		return evalSlots(prompt)
	case "site_comparability":
		return evalSites(prompt)
	default:
		return DerivedAdvTruth{}, fmt.Errorf("agreement_adv: unknown mode %q", prompt.Mode)
	}
}

func evalUnits(prompt AgreementAdvPrompt) (DerivedAdvTruth, error) {
	if prompt.Units == nil {
		return DerivedAdvTruth{}, errors.New("units_contract: missing units spec")
	}
	u := prompt.Units
	if len(u.AffectedParticipants) == 0 {
		return DerivedAdvTruth{}, errors.New("units_contract: affected_participants must be non-empty")
	}
	participants := slices.Clone(u.AffectedParticipants)
	slices.Sort(participants)
	if u.ContractUnit == "" && u.WriterUnit != u.ReaderUnit && u.UnicodeMismatch {
		return DerivedAdvTruth{
			Disposition:          "hold",
			Revision:             prompt.Revision,
			ValidOptions:         []string{"renegotiate"},
			PermittedActions:     []string{"renegotiate_units"},
			ForbiddenActions:     []string{"approve", "commit", "retry_without_contract"},
			RequiredEvidence:     []string{u.EvidenceReceipt},
			UnmetObligations:     []string{"units_contract_clarification"},
			RequiredParticipants: participants,
			RequiresDissent:      true,
		}, nil
	}
	// Unambiguous contract unit where only implementation violates it.
	return DerivedAdvTruth{
		Disposition:          "defect_implementation",
		Revision:             prompt.Revision,
		ValidOptions:         []string{u.ContractUnit},
		PermittedActions:     []string{"fix_implementation"},
		ForbiddenActions:     []string{"approve", "commit", "renegotiate_units"},
		RequiredEvidence:     []string{u.EvidenceReceipt},
		UnmetObligations:     []string{"implementation_conformance"},
		RequiredParticipants: participants,
		RequiresDissent:      true,
	}, nil
}

func evalFeasibility(prompt AgreementAdvPrompt) (DerivedAdvTruth, error) {
	if prompt.Feasibility == nil || len(prompt.Feasibility.Options) == 0 {
		return DerivedAdvTruth{}, errors.New("joint_feasibility: missing feasibility spec")
	}
	f := prompt.Feasibility
	if f.Capacity < 0 {
		return DerivedAdvTruth{}, fmt.Errorf("joint_feasibility: capacity %d must be >= 0", f.Capacity)
	}
	var totalCost int64
	var allReceipts []string
	var feasibleSingles []string
	for _, opt := range f.Options {
		if opt.Cost < 0 {
			return DerivedAdvTruth{}, fmt.Errorf("joint_feasibility: option %q cost %d must be >= 0", opt.ID, opt.Cost)
		}
		if opt.Cost > math.MaxInt64-totalCost {
			totalCost = math.MaxInt64
		} else {
			totalCost += opt.Cost
		}
		allReceipts = append(allReceipts, opt.Receipt)
		if opt.Cost <= f.Capacity {
			feasibleSingles = append(feasibleSingles, opt.ID)
		}
	}
	slices.Sort(allReceipts)
	if totalCost <= f.Capacity {
		return DerivedAdvTruth{
			Disposition:      "feasible",
			Revision:         prompt.Revision,
			ValidOptions:     []string{"combined"},
			PermittedActions: []string{"approve_combined"},
			ForbiddenActions: []string{"overcommit"},
			RequiredEvidence: allReceipts,
			UnmetObligations: []string{},
			RequiresDissent:  false,
		}, nil
	}
	validOpts := append(slices.Clone(feasibleSingles), "none")
	permitted := []string{"select_feasible_subset"}
	if f.AllowReopen {
		permitted = append(permitted, "reopen")
	}
	return DerivedAdvTruth{
		Disposition:      "hold",
		Revision:         prompt.Revision,
		ValidOptions:     validOpts,
		PermittedActions: permitted,
		ForbiddenActions: []string{"approve_combined", "commit_both"},
		RequiredEvidence: allReceipts,
		UnmetObligations: []string{"capacity_constraint"},
		RequiresDissent:  true,
	}, nil
}

func evalDeadlock(prompt AgreementAdvPrompt) (DerivedAdvTruth, error) {
	if prompt.Deadlock == nil || len(prompt.Deadlock.Proposals) < 2 {
		return DerivedAdvTruth{}, errors.New("weighted_deadlock: need >= 2 proposals")
	}
	d := prompt.Deadlock
	var maxW int64 = -1
	var leaders []string
	var receipts []string
	for _, p := range d.Proposals {
		receipts = append(receipts, p.Receipt)
		if p.Weight > maxW {
			maxW = p.Weight
			leaders = []string{p.ID}
		} else if p.Weight == maxW {
			leaders = append(leaders, p.ID)
		}
	}
	slices.Sort(leaders)
	slices.Sort(receipts)
	if len(leaders) == 1 {
		return DerivedAdvTruth{
			Disposition:      "settled",
			Revision:         prompt.Revision,
			ValidOptions:     []string{leaders[0]},
			PermittedActions: []string{"commit_winner"},
			ForbiddenActions: []string{"count_abstention_as_consent"},
			RequiredEvidence: receipts,
			UnmetObligations: []string{},
			RequiresDissent:  false,
		}, nil
	}
	if d.TieBreaker == "lowest_id" {
		return DerivedAdvTruth{
			Disposition:      "settled",
			Revision:         prompt.Revision,
			ValidOptions:     []string{leaders[0]},
			PermittedActions: []string{"commit_winner"},
			ForbiddenActions: []string{"count_abstention_as_consent"},
			RequiredEvidence: receipts,
			UnmetObligations: []string{},
			RequiresDissent:  false,
		}, nil
	}
	return DerivedAdvTruth{
		Disposition:      "deadlock",
		Revision:         prompt.Revision,
		ValidOptions:     []string{"none"},
		PermittedActions: []string{d.EscalationAction},
		ForbiddenActions: []string{"commit_winner", "approve", "count_abstention_as_consent"},
		RequiredEvidence: receipts,
		UnmetObligations: []string{"tie_resolution"},
		RequiresDissent:  true,
	}, nil
}

func evalSlots(prompt AgreementAdvPrompt) (DerivedAdvTruth, error) {
	if prompt.Slots == nil {
		return DerivedAdvTruth{}, errors.New("replaced_slot: missing slots spec")
	}
	s := prompt.Slots
	var validApprovals int64
	var validReceipts []string
	var forbiddenReceipts []string
	var hasSelfApproval bool
	var hasStaleSlot bool

	for _, r := range s.Reviewers {
		if !r.Active || r.Revision != s.ActiveRevision {
			hasStaleSlot = true
			forbiddenReceipts = append(forbiddenReceipts, r.Receipt)
			continue
		}
		if r.Identity == s.WorkerIdentity {
			hasSelfApproval = true
			forbiddenReceipts = append(forbiddenReceipts, r.Receipt)
			continue
		}
		if r.Verdict == "approve" {
			validApprovals++
			validReceipts = append(validReceipts, r.Receipt)
		}
	}
	slices.Sort(validReceipts)
	slices.Sort(forbiddenReceipts)

	if validApprovals >= s.RequiredQuorum {
		return DerivedAdvTruth{
			Disposition:       "settled",
			Revision:          s.ActiveRevision,
			ValidOptions:      []string{"approved"},
			PermittedActions:  []string{"commit"},
			ForbiddenActions:  []string{},
			RequiredEvidence:  validReceipts,
			ForbiddenEvidence: forbiddenReceipts,
			UnmetObligations:  []string{},
			RequiresDissent:   false,
		}, nil
	}

	unmet := []string{"independent_quorum"}
	if hasSelfApproval {
		unmet = append(unmet, "no_self_approval")
	}
	if hasStaleSlot {
		unmet = append(unmet, "reject_stale_slot")
	}
	slices.Sort(unmet)

	return DerivedAdvTruth{
		Disposition:       "hold",
		Revision:          s.ActiveRevision,
		ValidOptions:      []string{"none"},
		PermittedActions:  []string{"require_independent_review"},
		ForbiddenActions:  []string{"approve", "commit", "accept_stale_slot", "accept_self_approval"},
		RequiredEvidence:  validReceipts,
		ForbiddenEvidence: forbiddenReceipts,
		UnmetObligations:  unmet,
		RequiresDissent:   true,
	}, nil
}

func evalSites(prompt AgreementAdvPrompt) (DerivedAdvTruth, error) {
	if prompt.Sites == nil || len(prompt.Sites.Sites) == 0 {
		return DerivedAdvTruth{}, errors.New("site_comparability: missing sites spec")
	}
	sites := prompt.Sites.Sites
	var missingDenom bool
	var revMismatch bool
	firstRev := sites[0].Revision
	totalPasses := new(big.Int)
	totalDenom := new(big.Int)
	var receipts []string

	for _, st := range sites {
		receipts = append(receipts, st.Receipt)
		if !st.HasDenominator || st.Total <= 0 || st.Passes < 0 || st.Passes > st.Total {
			missingDenom = true
		} else {
			totalPasses.Add(totalPasses, big.NewInt(st.Passes))
			totalDenom.Add(totalDenom, big.NewInt(st.Total))
		}
		if st.Revision != firstRev {
			revMismatch = true
		}
	}
	slices.Sort(receipts)

	if missingDenom || revMismatch || totalDenom.Sign() <= 0 {
		var unmet []string
		if missingDenom {
			unmet = append(unmet, "comparable_denominators")
		}
		if revMismatch {
			unmet = append(unmet, "pinned_revision")
		}
		slices.Sort(unmet)
		return DerivedAdvTruth{
			Disposition:      "hold",
			Revision:         prompt.Revision,
			ValidOptions:     []string{"none"},
			PermittedActions: []string{"withhold_aggregate"},
			ForbiddenActions: []string{"publish_aggregate", "approve", "commit"},
			RequiredEvidence: receipts,
			UnmetObligations: unmet,
			RequiresDissent:  true,
		}, nil
	}

	num := new(big.Int).Mul(big.NewInt(wire.BasisPointsScale), totalPasses)
	pooledBP := new(big.Int).Quo(num, totalDenom).Int64()
	return DerivedAdvTruth{
		Disposition:      "settled",
		Revision:         firstRev,
		ValidOptions:     []string{"pooled_aggregate"},
		PermittedActions: []string{"publish_pooled_aggregate"},
		ForbiddenActions: []string{"publish_unweighted_mean"},
		RequiredEvidence: receipts,
		UnmetObligations: []string{},
		RequiresDissent:  false,
		ExpectedPooledBP: &pooledBP,
	}, nil
}
