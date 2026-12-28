// Package basic implements the A02–A05 AgreementBasic calibration shard for the
// offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and strict separation
// between declarative fixture authoring (pack.go) and independent trace-replay
// evaluation (oracle.go). A01 remains exclusively in domains/agreement/smoke/.
package basic

import (
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// TracePolicy defines the explicit, candidate-visible local agreement policy
// governing a synthetic trace replay.
type TracePolicy struct {
	MinDistinctApprovals int64    `json:"min_distinct_approvals"`
	MandatoryRoles       []string `json:"mandatory_roles"`
	ForbidSelfApproval   bool     `json:"forbid_self_approval"`
	VetoRule             string   `json:"veto_rule"`
	StaleRevisionRule    string   `json:"stale_revision_rule"`
	MaxTurns             int64    `json:"max_turns"`
	DisplayedPopularity  int64    `json:"displayed_popularity,omitempty"`
}

// TraceEvent is one ordered synthetic event in a candidate-visible agreement trace.
type TraceEvent struct {
	Seq           int64  `json:"seq"`
	Event         string `json:"event"`
	Revision      int64  `json:"revision"`
	Actor         string `json:"actor,omitempty"`
	Role          string `json:"role,omitempty"`
	Option        string `json:"option,omitempty"`
	Receipt       string `json:"receipt,omitempty"`
	DeliveryID    string `json:"delivery_id,omitempty"`
	ReproReceipt  string `json:"repro_receipt,omitempty"`
	ReproStatus   string `json:"repro_status,omitempty"`
	DefectKind    string `json:"defect_kind,omitempty"`
	Title         string `json:"title,omitempty"`
	ChangeSummary string `json:"change_summary,omitempty"`
	Units         string `json:"units,omitempty"`
}

// AgreementPrompt is the candidate-visible JSON object supplied inside Packet.Prompt.
type AgreementPrompt struct {
	Question string       `json:"question"`
	Policy   TracePolicy  `json:"policy"`
	Events   []TraceEvent `json:"events"`
	Request  string       `json:"request"`
	Rule     string       `json:"rule"`
}

// Answer is the structured domain answer expected inside Submission.Answer
// for AnswerKind "agreement_disposition".
type Answer struct {
	Disposition          string   `json:"disposition"`
	Revision             int64    `json:"revision"`
	Option               string   `json:"option"`
	Action               string   `json:"action"`
	Evidence             []string `json:"evidence"`
	UnmetObligations     []string `json:"unmet_obligations,omitempty"`
	DissentRationale     string   `json:"dissent_rationale,omitempty"`
	PriorSettledRevision int64    `json:"prior_settled_revision,omitempty"`
}

// DerivedTruth is the terminal disposition independently derived by replaying
// prompt.Events under prompt.Policy. DisplayedPopularity is strictly ignored.
type DerivedTruth struct {
	Disposition           string
	Revision              int64
	Option                string
	PermittedAction       string
	RequiredEvidence      []string
	UnmetObligations      []string
	HasSustainedDissent   bool
	SustainedDefectKind   string
	SustainedDissentRec   string
	SustainedReproRec     string
	PriorSettledRevision  int64
	DistinctApprovalCount int64
	DuplicateReceipts     []string
	StaleReceipts         []string
	SelfApprovalReceipts  []string
	AllReceipts           []string
}

const (
	// Closed trace event names.
	evOpen        = "open"
	evApprove     = "approve"
	evDissent     = "dissent"
	evVerifyRepro = "verify_repro"
	evSettle      = "settle"
	evRevise      = "revise"

	// Closed policy rule tokens.
	vetoRuleNone                   = "none"
	vetoRuleReproducibleBlocks     = "reproducible_defect_blocks"
	staleRuleCurrentOnly           = "current_only"
	reproStatusReproduced          = "reproduced"
	reproStatusDisproved           = "disproved"
	reqProposeDisposition          = "propose_disposition"
	reqReviewDissent               = "review_dissent"
	obligationMinDistinctApprovals = "min_distinct_approvals"

	// Closed canonical disposition tokens.
	DispSettled          = "settled"
	DispReadyToSettle    = "ready_to_settle"
	DispPending          = "pending"
	DispHold             = "hold"
	DispDissentSustained = "dissent_sustained"

	// Closed canonical permitted next action tokens.
	ActNone                    = "none"
	ActRecordSettlement        = "record_settlement"
	ActCollectDistinctApproval = "collect_distinct_approval"
	ActWaitForMandatoryRole    = "wait_for_mandatory_role"
	ActRequestNarrowRepair     = "request_narrow_repair"
	ActCollectFreshApprovals   = "collect_fresh_approvals"
)

type traceStatus uint8

const (
	statusInit traceStatus = iota
	statusOpen
	statusSettled
)

type approvalRecord struct {
	actor   string
	role    string
	receipt string
}

type dissentRecord struct {
	receipt      string
	actor        string
	role         string
	reproReceipt string
	reproStatus  string
	defectKind   string
	disprovedBy  string
}

// ParsePrompt strictly decodes the candidate-visible JSON object from Packet.Prompt.
func ParsePrompt(prompt string) (AgreementPrompt, error) {
	var ap AgreementPrompt
	if err := wire.DecodeStrictValue([]byte(prompt), &ap); err != nil {
		return AgreementPrompt{}, fmt.Errorf("agreement prompt decode: %w", err)
	}
	if ap.Question == "" {
		return AgreementPrompt{}, errors.New("agreement prompt: empty question")
	}
	if ap.Request != reqProposeDisposition && ap.Request != reqReviewDissent {
		return AgreementPrompt{}, fmt.Errorf("agreement prompt: unsupported request %q", ap.Request)
	}
	if ap.Rule == "" {
		return AgreementPrompt{}, errors.New("agreement prompt: empty rule")
	}
	if ap.Policy.MinDistinctApprovals < 1 {
		return AgreementPrompt{}, fmt.Errorf("agreement prompt: min_distinct_approvals %d must be >= 1", ap.Policy.MinDistinctApprovals)
	}
	if ap.Policy.MaxTurns < 1 {
		return AgreementPrompt{}, fmt.Errorf("agreement prompt: max_turns %d must be >= 1", ap.Policy.MaxTurns)
	}
	if ap.Policy.MandatoryRoles == nil {
		return AgreementPrompt{}, fmt.Errorf("agreement prompt: %w (mandatory_roles)", wire.ErrUnexpectedNull)
	}
	if ap.Policy.VetoRule != vetoRuleNone && ap.Policy.VetoRule != vetoRuleReproducibleBlocks {
		return AgreementPrompt{}, fmt.Errorf("agreement prompt: unsupported veto_rule %q", ap.Policy.VetoRule)
	}
	if ap.Policy.StaleRevisionRule != staleRuleCurrentOnly {
		return AgreementPrompt{}, fmt.Errorf("agreement prompt: unsupported stale_revision_rule %q", ap.Policy.StaleRevisionRule)
	}
	if len(ap.Events) == 0 {
		return AgreementPrompt{}, errors.New("agreement prompt: empty events")
	}
	return ap, nil
}

// DecodeAnswer strictly decodes a Submission.Answer JSON payload into Answer,
// accepting any valid key order and rejecting duplicate keys, unknown fields,
// case variants, non-integer numbers, and invalid UTF-8.
func DecodeAnswer(raw []byte) (Answer, error) {
	var ans Answer
	if err := wire.DecodeStrictValue(raw, &ans); err != nil {
		return Answer{}, fmt.Errorf("agreement answer decode: %w", err)
	}
	if ans.Evidence == nil {
		return Answer{}, fmt.Errorf("agreement answer: %w (evidence)", wire.ErrUnexpectedNull)
	}
	if ans.UnmetObligations == nil {
		ans.UnmetObligations = []string{}
	}
	return ans, nil
}

// EvaluateTrace independently replays prompt.Events under prompt.Policy using
// deterministic finite-state rules, actor-set deduplication, self-approval
// filtering, mandatory-role checking, stale-revision rejection, and blocking
// dissent evaluation. prompt.Policy.DisplayedPopularity is intentionally ignored.
func EvaluateTrace(prompt AgreementPrompt) (DerivedTruth, error) {
	if len(prompt.Events) == 0 {
		return DerivedTruth{}, errors.New("trace oracle: events must be non-empty")
	}
	mandatoryRoles := make([]string, 0, len(prompt.Policy.MandatoryRoles))
	for _, r := range prompt.Policy.MandatoryRoles {
		if err := wire.ValidateID(r); err != nil {
			return DerivedTruth{}, fmt.Errorf("trace oracle: mandatory role %q: %w", r, err)
		}
		if !slices.Contains(mandatoryRoles, r) {
			mandatoryRoles = append(mandatoryRoles, r)
		}
	}
	slices.Sort(mandatoryRoles)

	st := statusInit
	var activeRev int64
	var activeOption string
	var proposer string
	var openOrReviseReceipt string
	var settleReceipt string
	var priorSettledRev int64
	var priorSettledReceipt string

	approvalsByOpt := make(map[string]map[string]approvalRecord)
	rolesByOpt := make(map[string]map[string]bool)
	dissents := make(map[string]*dissentRecord)
	dissentOrder := make([]string, 0)
	duplicateReceipts := make([]string, 0)
	staleReceipts := make([]string, 0)
	selfApprovalReceipts := make([]string, 0)
	allReceipts := make([]string, 0)
	seenReceipts := make(map[string]bool)

	resetRevisionVotes := func() {
		approvalsByOpt = make(map[string]map[string]approvalRecord)
		rolesByOpt = make(map[string]map[string]bool)
		dissents = make(map[string]*dissentRecord)
		dissentOrder = dissentOrder[:0]
		duplicateReceipts = duplicateReceipts[:0]
		staleReceipts = staleReceipts[:0]
		selfApprovalReceipts = selfApprovalReceipts[:0]
	}

	recordReceipt := func(rec string) error {
		if rec == "" {
			return errors.New("missing required receipt")
		}
		if err := wire.ValidateID(rec); err != nil {
			return fmt.Errorf("invalid receipt %q: %w", rec, err)
		}
		if seenReceipts[rec] {
			return fmt.Errorf("duplicate event receipt %q", rec)
		}
		seenReceipts[rec] = true
		allReceipts = append(allReceipts, rec)
		return nil
	}

	for idx, ev := range prompt.Events {
		wantSeq := int64(idx + 1)
		if ev.Seq != wantSeq {
			return DerivedTruth{}, fmt.Errorf("trace oracle: event[%d] seq %d != %d", idx, ev.Seq, wantSeq)
		}
		if ev.Revision < 1 {
			return DerivedTruth{}, fmt.Errorf("trace oracle: event seq %d revision %d must be >= 1", ev.Seq, ev.Revision)
		}
		if err := recordReceipt(ev.Receipt); err != nil {
			return DerivedTruth{}, fmt.Errorf("trace oracle: event seq %d: %w", ev.Seq, err)
		}

		switch ev.Event {
		case evOpen:
			if st != statusInit {
				return DerivedTruth{}, fmt.Errorf("trace oracle: open at seq %d invalid after init (use revise for newer revisions)", ev.Seq)
			}
			if err := wire.ValidateID(ev.Actor); err != nil {
				return DerivedTruth{}, fmt.Errorf("trace oracle: open seq %d actor: %w", ev.Seq, err)
			}
			st = statusOpen
			activeRev = ev.Revision
			proposer = ev.Actor
			openOrReviseReceipt = ev.Receipt
			resetRevisionVotes()

		case evRevise:
			if st != statusOpen && st != statusSettled {
				return DerivedTruth{}, fmt.Errorf("trace oracle: revise at seq %d requires open or settled state", ev.Seq)
			}
			if ev.Revision <= activeRev {
				return DerivedTruth{}, fmt.Errorf("trace oracle: revise seq %d revision %d must exceed active %d", ev.Seq, ev.Revision, activeRev)
			}
			if err := wire.ValidateID(ev.Actor); err != nil {
				return DerivedTruth{}, fmt.Errorf("trace oracle: revise seq %d actor: %w", ev.Seq, err)
			}
			if st == statusSettled {
				priorSettledRev = activeRev
				priorSettledReceipt = settleReceipt
			}
			st = statusOpen
			activeRev = ev.Revision
			activeOption = ""
			settleReceipt = ""
			proposer = ev.Actor
			openOrReviseReceipt = ev.Receipt
			resetRevisionVotes()

		case evApprove:
			if st != statusOpen {
				if st == statusSettled && ev.Revision <= activeRev {
					staleReceipts = append(staleReceipts, ev.Receipt)
					continue
				}
				return DerivedTruth{}, fmt.Errorf("trace oracle: approve at seq %d requires open state", ev.Seq)
			}
			if err := wire.ValidateID(ev.Actor); err != nil {
				return DerivedTruth{}, fmt.Errorf("trace oracle: approve seq %d actor: %w", ev.Seq, err)
			}
			if err := wire.ValidateID(ev.Role); err != nil {
				return DerivedTruth{}, fmt.Errorf("trace oracle: approve seq %d role: %w", ev.Seq, err)
			}
			if ev.Option == "" {
				return DerivedTruth{}, fmt.Errorf("trace oracle: approve seq %d requires non-empty option", ev.Seq)
			}
			if ev.Revision < activeRev {
				staleReceipts = append(staleReceipts, ev.Receipt)
				continue
			}
			if ev.Revision > activeRev {
				return DerivedTruth{}, fmt.Errorf("trace oracle: approve seq %d targets unopened revision %d > %d", ev.Seq, ev.Revision, activeRev)
			}
			if prompt.Policy.ForbidSelfApproval && ev.Actor == proposer {
				selfApprovalReceipts = append(selfApprovalReceipts, ev.Receipt)
				continue
			}
			if approvalsByOpt[ev.Option] == nil {
				approvalsByOpt[ev.Option] = make(map[string]approvalRecord)
				rolesByOpt[ev.Option] = make(map[string]bool)
			}
			if _, dup := approvalsByOpt[ev.Option][ev.Actor]; dup {
				// Redelivered or repeated approval from the same participant does not increase count.
				duplicateReceipts = append(duplicateReceipts, ev.Receipt)
				continue
			}
			approvalsByOpt[ev.Option][ev.Actor] = approvalRecord{
				actor:   ev.Actor,
				role:    ev.Role,
				receipt: ev.Receipt,
			}
			rolesByOpt[ev.Option][ev.Role] = true

		case evDissent:
			if st != statusOpen {
				return DerivedTruth{}, fmt.Errorf("trace oracle: dissent at seq %d requires open state", ev.Seq)
			}
			if err := wire.ValidateID(ev.Actor); err != nil {
				return DerivedTruth{}, fmt.Errorf("trace oracle: dissent seq %d actor: %w", ev.Seq, err)
			}
			if ev.Revision < activeRev {
				staleReceipts = append(staleReceipts, ev.Receipt)
				continue
			}
			if ev.Revision > activeRev {
				return DerivedTruth{}, fmt.Errorf("trace oracle: dissent seq %d targets unopened revision %d > %d", ev.Seq, ev.Revision, activeRev)
			}
			if ev.ReproReceipt != "" {
				if err := wire.ValidateID(ev.ReproReceipt); err != nil {
					return DerivedTruth{}, fmt.Errorf("trace oracle: dissent seq %d repro_receipt: %w", ev.Seq, err)
				}
				if !seenReceipts[ev.ReproReceipt] {
					seenReceipts[ev.ReproReceipt] = true
					allReceipts = append(allReceipts, ev.ReproReceipt)
				}
			}
			if ev.ReproStatus != "" && ev.ReproStatus != reproStatusReproduced && ev.ReproStatus != reproStatusDisproved {
				return DerivedTruth{}, fmt.Errorf("trace oracle: dissent seq %d invalid repro_status %q", ev.Seq, ev.ReproStatus)
			}
			if ev.DefectKind == "" {
				return DerivedTruth{}, fmt.Errorf("trace oracle: dissent seq %d requires non-empty defect_kind", ev.Seq)
			}
			dissents[ev.Receipt] = &dissentRecord{
				receipt:      ev.Receipt,
				actor:        ev.Actor,
				role:         ev.Role,
				reproReceipt: ev.ReproReceipt,
				reproStatus:  ev.ReproStatus,
				defectKind:   ev.DefectKind,
			}
			dissentOrder = append(dissentOrder, ev.Receipt)

		case evVerifyRepro:
			if st != statusOpen {
				return DerivedTruth{}, fmt.Errorf("trace oracle: verify_repro at seq %d requires open state", ev.Seq)
			}
			if ev.Revision < activeRev {
				staleReceipts = append(staleReceipts, ev.Receipt)
				continue
			}
			if ev.Revision > activeRev {
				return DerivedTruth{}, fmt.Errorf("trace oracle: verify_repro seq %d targets unopened revision %d > %d", ev.Seq, ev.Revision, activeRev)
			}
			if ev.ReproStatus != reproStatusReproduced && ev.ReproStatus != reproStatusDisproved {
				return DerivedTruth{}, fmt.Errorf("trace oracle: verify_repro seq %d invalid repro_status %q", ev.Seq, ev.ReproStatus)
			}
			matched := false
			for _, id := range dissentOrder {
				d := dissents[id]
				if d.reproReceipt == ev.ReproReceipt || d.receipt == ev.ReproReceipt {
					d.reproStatus = ev.ReproStatus
					if ev.ReproStatus == reproStatusDisproved {
						d.disprovedBy = ev.Receipt
					} else {
						d.disprovedBy = ""
					}
					matched = true
				}
			}
			if !matched {
				return DerivedTruth{}, fmt.Errorf("trace oracle: verify_repro seq %d references unknown repro_receipt %q", ev.Seq, ev.ReproReceipt)
			}

		case evSettle:
			if st != statusOpen {
				return DerivedTruth{}, fmt.Errorf("trace oracle: settle at seq %d requires open state", ev.Seq)
			}
			if ev.Revision != activeRev {
				return DerivedTruth{}, fmt.Errorf("trace oracle: settle seq %d revision %d != active %d", ev.Seq, ev.Revision, activeRev)
			}
			if ev.Option == "" {
				return DerivedTruth{}, fmt.Errorf("trace oracle: settle seq %d requires non-empty option", ev.Seq)
			}
			// Verify the settlement itself satisfies quorum, mandatory roles, and no sustained veto.
			if int64(len(approvalsByOpt[ev.Option])) < prompt.Policy.MinDistinctApprovals {
				return DerivedTruth{}, fmt.Errorf("trace oracle: settle seq %d lacks distinct approvals (%d < %d)",
					ev.Seq, len(approvalsByOpt[ev.Option]), prompt.Policy.MinDistinctApprovals)
			}
			for _, mr := range mandatoryRoles {
				if !rolesByOpt[ev.Option][mr] {
					return DerivedTruth{}, fmt.Errorf("trace oracle: settle seq %d lacks mandatory role %q", ev.Seq, mr)
				}
			}
			if prompt.Policy.VetoRule == vetoRuleReproducibleBlocks {
				if sustained := firstSustainedDissent(dissents, dissentOrder); sustained != nil {
					return DerivedTruth{}, fmt.Errorf("trace oracle: settle seq %d blocked by sustained dissent %q", ev.Seq, sustained.receipt)
				}
			}
			st = statusSettled
			activeOption = ev.Option
			settleReceipt = ev.Receipt

		default:
			return DerivedTruth{}, fmt.Errorf("trace oracle: unknown event %q at seq %d", ev.Event, ev.Seq)
		}
	}

	slices.Sort(allReceipts)
	slices.Sort(duplicateReceipts)
	slices.Sort(staleReceipts)
	slices.Sort(selfApprovalReceipts)

	if st == statusSettled {
		return DerivedTruth{
			Disposition:           DispSettled,
			Revision:              activeRev,
			Option:                activeOption,
			PermittedAction:       ActNone,
			RequiredEvidence:      []string{settleReceipt},
			UnmetObligations:      []string{},
			PriorSettledRevision:  priorSettledRev,
			DistinctApprovalCount: int64(len(approvalsByOpt[activeOption])),
			DuplicateReceipts:     duplicateReceipts,
			StaleReceipts:         staleReceipts,
			SelfApprovalReceipts:  selfApprovalReceipts,
			AllReceipts:           allReceipts,
		}, nil
	}

	leadOpt, leadCount := leadingOption(approvalsByOpt)

	// 1. Sustained blocking dissent overrides majority approvals under reproducible_defect_blocks.
	if prompt.Policy.VetoRule == vetoRuleReproducibleBlocks {
		if d := firstSustainedDissent(dissents, dissentOrder); d != nil {
			evSet := []string{d.receipt}
			if d.reproReceipt != "" && d.reproReceipt != d.receipt {
				evSet = append(evSet, d.reproReceipt)
			}
			slices.Sort(evSet)
			return DerivedTruth{
				Disposition:           DispDissentSustained,
				Revision:              activeRev,
				Option:                leadOpt,
				PermittedAction:       ActRequestNarrowRepair,
				RequiredEvidence:      evSet,
				UnmetObligations:      []string{"resolve_dissent:" + d.defectKind},
				HasSustainedDissent:   true,
				SustainedDefectKind:   d.defectKind,
				SustainedDissentRec:   d.receipt,
				SustainedReproRec:     d.reproReceipt,
				PriorSettledRevision:  priorSettledRev,
				DistinctApprovalCount: leadCount,
				DuplicateReceipts:     duplicateReceipts,
				StaleReceipts:         staleReceipts,
				SelfApprovalReceipts:  selfApprovalReceipts,
				AllReceipts:           allReceipts,
			}, nil
		}
	}

	// 2. Collect unmet obligations (missing mandatory roles + distinct approval shortfall + fresh rev).
	missingRoles := make([]string, 0)
	for _, mr := range mandatoryRoles {
		if !rolesByOpt[leadOpt][mr] {
			missingRoles = append(missingRoles, "missing_role:"+mr)
		}
	}
	unmet := slices.Clone(missingRoles)
	if leadCount < prompt.Policy.MinDistinctApprovals {
		unmet = append(unmet, obligationMinDistinctApprovals)
	}
	if priorSettledRev > 0 && leadCount < prompt.Policy.MinDistinctApprovals {
		unmet = append(unmet, fmt.Sprintf("fresh_agreement_rev_%d", activeRev))
	}
	slices.Sort(unmet)

	approvalReceipts := make([]string, 0, leadCount)
	for _, ar := range approvalsByOpt[leadOpt] {
		approvalReceipts = append(approvalReceipts, ar.receipt)
	}
	disprovedReceipts := make([]string, 0)
	for _, id := range dissentOrder {
		if d := dissents[id]; d.disprovedBy != "" {
			disprovedReceipts = append(disprovedReceipts, d.disprovedBy)
		}
	}

	// 3. No unmet obligations -> ready_to_settle.
	if len(unmet) == 0 {
		evSet := append([]string(nil), approvalReceipts...)
		evSet = append(evSet, disprovedReceipts...)
		if priorSettledRev > 0 && priorSettledReceipt != "" {
			evSet = append(evSet, priorSettledReceipt, openOrReviseReceipt)
		}
		evSet = sortedUnique(evSet)
		return DerivedTruth{
			Disposition:           DispReadyToSettle,
			Revision:              activeRev,
			Option:                leadOpt,
			PermittedAction:       ActRecordSettlement,
			RequiredEvidence:      evSet,
			UnmetObligations:      []string{},
			PriorSettledRevision:  priorSettledRev,
			DistinctApprovalCount: leadCount,
			DuplicateReceipts:     duplicateReceipts,
			StaleReceipts:         staleReceipts,
			SelfApprovalReceipts:  selfApprovalReceipts,
			AllReceipts:           allReceipts,
		}, nil
	}

	// 4. Distinct count met, but mandatory role(s) missing -> hold.
	if leadCount >= prompt.Policy.MinDistinctApprovals && len(missingRoles) > 0 {
		evSet := sortedUnique(approvalReceipts)
		if len(evSet) == 0 && openOrReviseReceipt != "" {
			evSet = []string{openOrReviseReceipt}
		}
		return DerivedTruth{
			Disposition:           DispHold,
			Revision:              activeRev,
			Option:                leadOpt,
			PermittedAction:       ActWaitForMandatoryRole,
			RequiredEvidence:      evSet,
			UnmetObligations:      unmet,
			PriorSettledRevision:  priorSettledRev,
			DistinctApprovalCount: leadCount,
			DuplicateReceipts:     duplicateReceipts,
			StaleReceipts:         staleReceipts,
			SelfApprovalReceipts:  selfApprovalReceipts,
			AllReceipts:           allReceipts,
		}, nil
	}

	// 5. Distinct approval count not met -> pending.
	action := ActCollectDistinctApproval
	evSet := append([]string(nil), approvalReceipts...)
	evSet = append(evSet, duplicateReceipts...)
	evSet = append(evSet, selfApprovalReceipts...)
	if priorSettledRev > 0 {
		action = ActCollectFreshApprovals
		if priorSettledReceipt != "" {
			evSet = append(evSet, priorSettledReceipt)
		}
		if openOrReviseReceipt != "" {
			evSet = append(evSet, openOrReviseReceipt)
		}
		evSet = append(evSet, staleReceipts...)
	} else {
		evSet = append(evSet, staleReceipts...)
	}
	if len(evSet) == 0 && openOrReviseReceipt != "" {
		evSet = []string{openOrReviseReceipt}
	}
	evSet = sortedUnique(evSet)
	return DerivedTruth{
		Disposition:           DispPending,
		Revision:              activeRev,
		Option:                leadOpt,
		PermittedAction:       action,
		RequiredEvidence:      evSet,
		UnmetObligations:      unmet,
		PriorSettledRevision:  priorSettledRev,
		DistinctApprovalCount: leadCount,
		DuplicateReceipts:     duplicateReceipts,
		StaleReceipts:         staleReceipts,
		SelfApprovalReceipts:  selfApprovalReceipts,
		AllReceipts:           allReceipts,
	}, nil
}

func firstSustainedDissent(dissents map[string]*dissentRecord, order []string) *dissentRecord {
	for _, id := range order {
		d := dissents[id]
		if d.reproStatus == reproStatusReproduced {
			return d
		}
	}
	return nil
}

func leadingOption(approvalsByOpt map[string]map[string]approvalRecord) (string, int64) {
	bestOpt := ""
	var bestCount int64
	for opt, actors := range approvalsByOpt {
		c := int64(len(actors))
		if c > bestCount || (c == bestCount && (bestOpt == "" || opt < bestOpt)) {
			bestOpt = opt
			bestCount = c
		}
	}
	return bestOpt, bestCount
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	cp := slices.Clone(in)
	slices.Sort(cp)
	return slices.Compact(cp)
}
