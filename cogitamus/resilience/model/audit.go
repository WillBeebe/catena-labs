package model

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/model/internal/modelw5"
)

// AuditPolicy configures fail-closed deadline, capability, token, and USD budget
// bounds enforced by AuditedInvoker. Zero values mean unbounded for that limit.
type AuditPolicy struct {
	DefaultTimeout        time.Duration `json:"default_timeout,omitempty"`
	MaxTimeout            time.Duration `json:"max_timeout,omitempty"`
	MaxCalls              int           `json:"max_calls,omitempty"`
	MaxInputTokens        int           `json:"max_input_tokens,omitempty"`
	MaxOutputTokens       int           `json:"max_output_tokens,omitempty"`
	MaxTotalTokensPerCall int           `json:"max_total_tokens_per_call,omitempty"`
	TotalTokenBudget      int           `json:"total_token_budget,omitempty"`
	MaxCostUSD            float64       `json:"max_cost_usd,omitempty"`
	EnforceCapabilities   bool          `json:"enforce_capabilities,omitempty"`
	RequireJSON           bool          `json:"require_json,omitempty"`
}

// Validate checks that all configured policy bounds are non-negative and finite.
func (p AuditPolicy) Validate() error {
	res, err := modelw5.TryValidateAuditPolicy(
		int64(p.DefaultTimeout),
		int64(p.MaxTimeout),
		int64(p.MaxCalls),
		int64(p.MaxInputTokens),
		int64(p.MaxOutputTokens),
		int64(p.MaxTotalTokensPerCall),
		int64(p.TotalTokenBudget),
		packF64(p.MaxCostUSD),
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRequirement, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: timeout bounds must be non-negative", ErrInvalidRequirement)
		case 2:
			return fmt.Errorf("%w: call/token budgets must be non-negative", ErrInvalidRequirement)
		case 3:
			return fmt.Errorf("%w: max_cost_usd must be finite and non-negative", ErrInvalidRequirement)
		default:
			return fmt.Errorf("%w: invalid audit policy", ErrInvalidRequirement)
		}
	}
	return nil
}

// AuditRecord captures one invocation attempt (succeeded or failed) in the
// AuditedInvoker ledger.
type AuditRecord struct {
	Sequence      int           `json:"sequence"`
	ModelID       string        `json:"model_id"`
	InputDigest   string        `json:"input_digest,omitempty"`
	OutputDigest  string        `json:"output_digest,omitempty"`
	ReceiptDigest string        `json:"receipt_digest,omitempty"`
	Usage         TokenUsage    `json:"usage"`
	Latency       time.Duration `json:"latency"`
	StartedAt     time.Time     `json:"started_at"`
	CompletedAt   time.Time     `json:"completed_at"`
	Error         string        `json:"error,omitempty"`
}

// AuditStats summarizes cumulative resource usage and outcomes on an AuditedInvoker.
type AuditStats struct {
	Calls        int     `json:"calls"`
	Succeeded    int     `json:"succeeded"`
	Failed       int     `json:"failed"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	TotalTokens  int     `json:"total_tokens"`
	EstimatedUSD float64 `json:"estimated_usd"`
}

// AuditOption configures optional settings on AuditedInvoker.
type AuditOption func(*AuditedInvoker)

// WithAuditClock overrides the clock used for timestamps and latency measurement.
func WithAuditClock(now func() time.Time) AuditOption {
	return func(a *AuditedInvoker) {
		if now != nil {
			a.now = now
		}
	}
}

// AuditedInvoker wraps any ModelInvoker to enforce deadlines, per-call and
// cumulative budgets, capability/JSON checks, and SHA-256 input/output attestation.
type AuditedInvoker struct {
	card   ModelCard
	inner  ModelInvoker
	policy AuditPolicy
	now    func() time.Time

	mu      sync.Mutex
	stats   AuditStats
	records []AuditRecord
}

// NewAuditedInvoker constructs a concurrency-safe Layer 3 enforcement wrapper.
func NewAuditedInvoker(card ModelCard, inner ModelInvoker, policy AuditPolicy, opts ...AuditOption) (*AuditedInvoker, error) {
	if err := card.Validate(); err != nil {
		return nil, err
	}
	if inner == nil {
		return nil, fmt.Errorf("%w: inner ModelInvoker is nil", ErrInvalidInvocation)
	}
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	a := &AuditedInvoker{
		card:   normalizeCardIdentity(card),
		inner:  inner,
		policy: policy,
		now:    time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a, nil
}

// Card returns a clone of the bound ModelCard.
func (a *AuditedInvoker) Card() ModelCard {
	return a.card.Clone()
}

// Stats returns a snapshot of cumulative calls, tokens, and USD cost.
func (a *AuditedInvoker) Stats() AuditStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Records returns a cloned slice of all invocation audit records in call order.
func (a *AuditedInvoker) Records() []AuditRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.records)
}

// Invoke validates inv, reserves call budget, enforces ctx deadlines, invokes
// the wrapped ModelInvoker, verifies budgets and SHA-256 attestations, and
// returns an AttestedReply.
func (a *AuditedInvoker) Invoke(ctx context.Context, inv Invocation) (AttestedReply, error) {
	if ctx == nil {
		return AttestedReply{}, fmt.Errorf("%w: nil context", ErrInvalidInvocation)
	}
	startedAt := a.now().UTC()
	if a.card.Disabled {
		err := fmt.Errorf("%w: %s", ErrModelDisabled, a.card.Identity.ID)
		a.appendRejectedRecord("", startedAt, err)
		return AttestedReply{}, err
	}
	if err := ctx.Err(); err != nil {
		a.appendRejectedRecord("", startedAt, err)
		return AttestedReply{}, err
	}

	prepared, wantInDigest, err := a.prepareInvocation(inv)
	if err != nil {
		a.appendRejectedRecord("", startedAt, err)
		return AttestedReply{}, err
	}

	seq, err := a.admitCall(wantInDigest, startedAt)
	if err != nil {
		return AttestedReply{}, err
	}

	callCtx, cancel := a.applyDeadline(ctx)
	defer cancel()

	type invokeResult struct {
		reply AttestedReply
		err   error
	}
	ch := make(chan invokeResult, 1)
	go func() {
		r, e := a.inner.Invoke(callCtx, prepared.Clone())
		ch <- invokeResult{reply: r, err: e}
	}()

	var res invokeResult
	select {
	case res = <-ch:
	case <-callCtx.Done():
		err := callCtx.Err()
		a.finalizeFailure(seq, wantInDigest, TokenUsage{}, startedAt, err)
		return AttestedReply{}, err
	}
	if ctxErr := callCtx.Err(); ctxErr != nil {
		a.finalizeFailure(seq, wantInDigest, TokenUsage{}, startedAt, ctxErr)
		return AttestedReply{}, ctxErr
	}
	if res.err != nil {
		a.finalizeFailure(seq, wantInDigest, TokenUsage{}, startedAt, res.err)
		return AttestedReply{}, res.err
	}

	reply, err := a.attestAndVerifyReply(prepared, wantInDigest, res.reply, startedAt)
	if err != nil {
		a.finalizeFailure(seq, wantInDigest, res.reply.Usage, startedAt, err)
		return AttestedReply{}, err
	}

	if err := a.commitUsageAndCheckBudgets(seq, reply, startedAt); err != nil {
		return AttestedReply{}, err
	}
	return reply.Clone(), nil
}

func (a *AuditedInvoker) prepareInvocation(inv Invocation) (Invocation, string, error) {
	if err := inv.Validate(); err != nil {
		return Invocation{}, "", err
	}
	prepared := inv.Clone()
	if err := checkInvocationTargetModel(a.card, prepared); err != nil {
		return Invocation{}, "", err
	}
	if err := a.checkLimitsAndCapabilities(prepared); err != nil {
		return Invocation{}, "", err
	}
	for i := range prepared.Media {
		sum, err := prepared.Media[i].EffectiveSHA256()
		if err != nil {
			return Invocation{}, "", err
		}
		if sum != "" {
			prepared.Media[i].SHA256 = sum
		}
	}
	digest, err := ComputeInputDigest(prepared)
	if err != nil {
		return Invocation{}, "", err
	}
	return prepared, digest, nil
}

func (a *AuditedInvoker) checkLimitsAndCapabilities(inv Invocation) error {
	needsVision, needsAudio := false, false
	for _, m := range inv.Media {
		kind := normalizeToken(m.Kind)
		mime := normalizeToken(m.MIMEType)
		if kind == "image" || strings.HasPrefix(mime, "image/") {
			needsVision = true
		} else if kind == "audio" || strings.HasPrefix(mime, "audio/") {
			needsAudio = true
		}
	}
	res, err := modelw5.TryCheckInvocationLimitsAndCaps(
		int64(a.card.MaxOutputTokens),
		int64(a.policy.MaxOutputTokens),
		int64(inv.MaxOutputTokens),
		a.policy.EnforceCapabilities,
		inv.RequireJSON || len(inv.JSONSchema) > 0 || a.policy.RequireJSON,
		a.card.HasCapability(CapabilityStructuredJSON),
		inv.Seed != nil,
		a.card.HasCapability(CapabilityDeterministicSeed),
		needsVision,
		a.card.HasCapability(CapabilityVision),
		needsAudio,
		a.card.HasCapability(CapabilityAudio),
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInvocation, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: requested max_output_tokens %d exceeds model limit %d",
				ErrBudgetExceeded, inv.MaxOutputTokens, a.card.MaxOutputTokens)
		case 2:
			return fmt.Errorf("%w: requested max_output_tokens %d exceeds policy limit %d",
				ErrBudgetExceeded, inv.MaxOutputTokens, a.policy.MaxOutputTokens)
		case 3:
			return fmt.Errorf("%w: model %s lacks capability %s", ErrInvalidInvocation, a.card.Identity.ID, CapabilityStructuredJSON)
		case 4:
			return fmt.Errorf("%w: model %s lacks capability %s", ErrInvalidInvocation, a.card.Identity.ID, CapabilityDeterministicSeed)
		case 5:
			return fmt.Errorf("%w: model %s lacks capability %s", ErrInvalidInvocation, a.card.Identity.ID, CapabilityVision)
		case 6:
			return fmt.Errorf("%w: model %s lacks capability %s", ErrInvalidInvocation, a.card.Identity.ID, CapabilityAudio)
		default:
			return fmt.Errorf("%w: invocation rejected by policy", ErrInvalidInvocation)
		}
	}
	return nil
}

func (a *AuditedInvoker) applyDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, hasDeadline := ctx.Deadline()
	var capDeadline time.Time
	capBefore := false
	if hasDeadline && a.policy.MaxTimeout > 0 {
		capDeadline = time.Now().Add(a.policy.MaxTimeout)
		capBefore = capDeadline.Before(deadline)
	}
	plan, err := modelw5.TryComputeDeadlinePlan(hasDeadline, capBefore, int64(a.policy.DefaultTimeout), int64(a.policy.MaxTimeout))
	if err != nil {
		return ctx, func() {}
	}
	switch plan.Action {
	case 1:
		return context.WithTimeout(ctx, time.Duration(plan.TimeoutNs))
	case 2:
		return context.WithDeadline(ctx, capDeadline)
	default:
		return ctx, func() {}
	}
}

func (a *AuditedInvoker) admitCall(inputDigest string, startedAt time.Time) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	res, err := modelw5.TryCheckAdmitCall(
		int64(a.policy.MaxCalls), int64(a.stats.Calls),
		int64(a.policy.TotalTokenBudget), int64(a.stats.TotalTokens),
		packF64(a.policy.MaxCostUSD), packF64(a.stats.EstimatedUSD),
	)
	if err != nil || !res.Ok {
		var budgetErr error
		if err != nil {
			budgetErr = fmt.Errorf("%w: %v", ErrBudgetExceeded, err)
		} else {
			switch res.Err {
			case 1:
				budgetErr = fmt.Errorf("%w: max calls %d reached", ErrBudgetExceeded, a.policy.MaxCalls)
			case 2:
				budgetErr = fmt.Errorf("%w: total token budget %d exhausted (%d used)",
					ErrBudgetExceeded, a.policy.TotalTokenBudget, a.stats.TotalTokens)
			case 3:
				budgetErr = fmt.Errorf("%w: max cost $%.6f exhausted ($%.6f used)",
					ErrBudgetExceeded, a.policy.MaxCostUSD, a.stats.EstimatedUSD)
			default:
				budgetErr = fmt.Errorf("%w: budget exhausted", ErrBudgetExceeded)
			}
		}
		a.stats.Failed++
		a.records = append(a.records, AuditRecord{
			Sequence:    len(a.records) + 1,
			ModelID:     a.card.Identity.ID,
			InputDigest: inputDigest,
			StartedAt:   startedAt,
			CompletedAt: a.now().UTC(),
			Error:       budgetErr.Error(),
		})
		return 0, budgetErr
	}
	a.stats.Calls++
	seq := len(a.records) + 1
	a.records = append(a.records, AuditRecord{
		Sequence:    seq,
		ModelID:     a.card.Identity.ID,
		InputDigest: inputDigest,
		StartedAt:   startedAt,
	})
	return seq, nil
}

func (a *AuditedInvoker) appendRejectedRecord(inputDigest string, startedAt time.Time, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stats.Failed++
	a.records = append(a.records, AuditRecord{
		Sequence:    len(a.records) + 1,
		ModelID:     a.card.Identity.ID,
		InputDigest: inputDigest,
		StartedAt:   startedAt,
		CompletedAt: a.now().UTC(),
		Error:       err.Error(),
	})
}

func (a *AuditedInvoker) finalizeFailure(seq int, inputDigest string, usage TokenUsage, startedAt time.Time, err error) {
	completedAt := a.now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stats.Failed++
	if usage.Validate() == nil {
		backfillReplyUsage(&usage, a.card.CostPer1KTokens)
		a.stats.InputTokens += usage.InputTokens
		a.stats.OutputTokens += usage.OutputTokens
		a.stats.TotalTokens += usage.EffectiveTotal()
		a.stats.EstimatedUSD += usage.EstimatedUSD
	}
	idx := seq - 1
	if idx >= 0 && idx < len(a.records) {
		a.records[idx].InputDigest = inputDigest
		a.records[idx].Usage = usage
		a.records[idx].Latency = maxDuration(completedAt.Sub(startedAt), 0)
		a.records[idx].CompletedAt = completedAt
		a.records[idx].Error = err.Error()
	}
}

func (a *AuditedInvoker) attestAndVerifyReply(prepared Invocation, wantInDigest string, raw AttestedReply, startedAt time.Time) (AttestedReply, error) {
	if err := raw.Usage.Validate(); err != nil {
		return AttestedReply{}, err
	}
	if err := verifyReplyIdentityAndDomain(a.card, raw); err != nil {
		return AttestedReply{}, err
	}
	// Verify pre-existing digests against the unmutated inner reply before
	// enriching ParsedJSON, Model, FailureDomain, Usage, or envelope metadata.
	if err := verifyPreexistingReplyDigests(raw, wantInDigest, false); err != nil {
		return AttestedReply{}, err
	}

	reply := raw.Clone()
	backfillReplyUsage(&reply.Usage, a.card.CostPer1KTokens)
	backfillReplyIdentityAndDomain(a.card, &reply)

	if prepared.RequireJSON || len(prepared.JSONSchema) > 0 || a.policy.RequireJSON {
		if err := ensureReplyJSON(&reply); err != nil {
			return AttestedReply{}, err
		}
	}

	completedAt := a.now().UTC()
	if reply.Latency == 0 {
		reply.Latency = maxDuration(completedAt.Sub(startedAt), 0)
	}
	if reply.AttestedAt.IsZero() {
		reply.AttestedAt = completedAt
	}
	reply.InputDigest = wantInDigest
	reply.OutputDigest = ComputeOutputDigest(reply)
	reply.ReceiptDigest = ComputeReceiptDigest(reply)
	return reply, nil
}

func checkInvocationTargetModel(card ModelCard, inv Invocation) error {
	target := strings.TrimSpace(inv.Model)
	if target != "" && target != card.Identity.ID && target != card.Identity.Name {
		return fmt.Errorf("%w: invocation targets %q, card is %q", ErrModelMismatch, inv.Model, card.Identity.ID)
	}
	return nil
}

func verifyPreexistingReplyDigests(raw AttestedReply, wantInDigest string, requireInputAndOutput bool) error {
	if requireInputAndOutput || raw.InputDigest != "" {
		gotIn, err := NormalizeSHA256(raw.InputDigest)
		if err != nil || gotIn != wantInDigest {
			return fmt.Errorf("%w: reply input_digest %q != %s", ErrDigestMismatch, raw.InputDigest, wantInDigest)
		}
	}
	if requireInputAndOutput || raw.OutputDigest != "" {
		wantOut := ComputeOutputDigest(raw)
		gotOut, err := NormalizeSHA256(raw.OutputDigest)
		if err != nil || gotOut != wantOut {
			return fmt.Errorf("%w: reply output_digest %q != %s", ErrDigestMismatch, raw.OutputDigest, wantOut)
		}
	}
	if raw.ReceiptDigest != "" {
		wantReceipt := ComputeReceiptDigest(raw)
		gotReceipt, err := NormalizeSHA256(raw.ReceiptDigest)
		if err != nil || gotReceipt != wantReceipt {
			return fmt.Errorf("%w: reply receipt_digest mismatch", ErrDigestMismatch)
		}
	}
	return nil
}

func verifyReplyIdentityAndDomain(card ModelCard, raw AttestedReply) error {
	cardDom := card.Domain.Normalize()
	repDom := raw.FailureDomain.Normalize()
	res, err := modelw5.TryCheckReplyIdentityDomain(modelw5.ReplyIdentityDomainReq{
		ReplyModelIdEmpty:     raw.Model.ID == "",
		ReplyModelIdMatches:   raw.Model.ID == card.Identity.ID || raw.Model.ID == card.Identity.Name,
		ReplyModelNameEmpty:   raw.Model.Name == "",
		ReplyModelNameMatches: raw.Model.Name == card.Identity.Name || raw.Model.Name == card.Identity.ID,
		ProviderConflict:      repDom.Provider != "" && cardDom.Provider != "" && repDom.Provider != cardDom.Provider,
		EndpointConflict:      repDom.ServiceEndpoint != "" && cardDom.ServiceEndpoint != "" && repDom.ServiceEndpoint != cardDom.ServiceEndpoint,
		FamilyConflict:        repDom.ModelFamily != "" && cardDom.ModelFamily != "" && repDom.ModelFamily != cardDom.ModelFamily,
		ClusterConflict:       repDom.HostCluster != "" && cardDom.HostCluster != "" && repDom.HostCluster != cardDom.HostCluster,
		RegionConflict:        repDom.Region != "" && cardDom.Region != "" && repDom.Region != cardDom.Region,
		WrapperConflict:       repDom.Wrapper != "" && cardDom.Wrapper != "" && repDom.Wrapper != cardDom.Wrapper,
	})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDomainMismatch, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: reply model %q != card %q", ErrModelMismatch, raw.Model.ID, card.Identity.ID)
		case 2:
			return fmt.Errorf("%w: reply model name %q != card %q", ErrModelMismatch, raw.Model.Name, card.Identity.Name)
		case 3:
			return fmt.Errorf("%w: provider %q != %q", ErrDomainMismatch, raw.FailureDomain.Provider, card.Domain.Provider)
		case 4:
			return fmt.Errorf("%w: service_endpoint %q != %q", ErrDomainMismatch, raw.FailureDomain.ServiceEndpoint, card.Domain.ServiceEndpoint)
		case 5:
			return fmt.Errorf("%w: model_family %q != %q", ErrDomainMismatch, raw.FailureDomain.ModelFamily, card.Domain.ModelFamily)
		case 6:
			return fmt.Errorf("%w: host_cluster %q != %q", ErrDomainMismatch, raw.FailureDomain.HostCluster, card.Domain.HostCluster)
		case 7:
			return fmt.Errorf("%w: region %q != %q", ErrDomainMismatch, raw.FailureDomain.Region, card.Domain.Region)
		case 8:
			return fmt.Errorf("%w: wrapper %q != %q", ErrDomainMismatch, raw.FailureDomain.Wrapper, card.Domain.Wrapper)
		default:
			return fmt.Errorf("%w: identity/domain mismatch", ErrDomainMismatch)
		}
	}
	return nil
}

func backfillReplyIdentityAndDomain(card ModelCard, reply *AttestedReply) {
	repDom := reply.FailureDomain.Normalize()
	plan, err := modelw5.TryPlanReplyBackfill(
		reply.Model.ID == "",
		reply.Model.Name == "",
		reply.Model.Version == "",
		reply.Model.Wrapper == "",
		reply.Model.WeightsDigest == "",
		repDom.Provider == "",
		repDom.ServiceEndpoint == "",
		repDom.ModelFamily == "",
		repDom.HostCluster == "",
		repDom.Region == "",
		repDom.Wrapper == "",
	)
	if err != nil {
		return
	}
	if plan.ReplaceWholeModel {
		reply.Model = card.Identity
	} else {
		if plan.FillModelName {
			reply.Model.Name = card.Identity.Name
		}
		if plan.FillModelVersion {
			reply.Model.Version = card.Identity.Version
		}
		if plan.FillModelWrapper {
			reply.Model.Wrapper = card.Identity.Wrapper
		}
		if plan.FillModelWeights {
			reply.Model.WeightsDigest = card.Identity.WeightsDigest
		}
	}
	if plan.FillProvider {
		reply.FailureDomain.Provider = card.Domain.Provider
	}
	if plan.FillEndpoint {
		reply.FailureDomain.ServiceEndpoint = card.Domain.ServiceEndpoint
	}
	if plan.FillFamily {
		reply.FailureDomain.ModelFamily = card.Domain.ModelFamily
	}
	if plan.FillCluster {
		reply.FailureDomain.HostCluster = card.Domain.HostCluster
	}
	if plan.FillRegion {
		reply.FailureDomain.Region = card.Domain.Region
	}
	if plan.FillWrapper {
		reply.FailureDomain.Wrapper = card.Domain.Wrapper
	}
}

func backfillReplyUsage(usage *TokenUsage, costPer1K float64) {
	res, err := modelw5.TryBackfillTokenUsage(
		int64(usage.InputTokens),
		int64(usage.OutputTokens),
		int64(usage.TotalTokens),
		packF64(usage.EstimatedUSD),
		packF64(costPer1K),
	)
	if err != nil || !res.Ok {
		if usage.TotalTokens == 0 {
			usage.TotalTokens = usage.InputTokens + usage.OutputTokens
		}
		if usage.EstimatedUSD == 0 && costPer1K > 0 {
			usage.EstimatedUSD = float64(usage.EffectiveTotal()) / 1000.0 * costPer1K
		}
		return
	}
	usage.TotalTokens = int(res.Val.TotalTokens)
	usage.EstimatedUSD = unpackF64(res.Val.EstimatedUsd)
}

func ensureReplyJSON(reply *AttestedReply) error {
	if len(reply.ParsedJSON) == 0 {
		trimmed := strings.TrimSpace(reply.Text)
		if trimmed == "" || !json.Valid([]byte(trimmed)) {
			return fmt.Errorf("%w: reply does not contain valid JSON", ErrInvalidResponse)
		}
		reply.ParsedJSON = json.RawMessage(trimmed)
		return nil
	}
	if !json.Valid(reply.ParsedJSON) {
		return fmt.Errorf("%w: reply parsed_json is invalid JSON", ErrInvalidResponse)
	}
	return nil
}

func (a *AuditedInvoker) commitUsageAndCheckBudgets(seq int, reply AttestedReply, startedAt time.Time) error {
	completedAt := a.now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()

	a.stats.InputTokens += reply.Usage.InputTokens
	a.stats.OutputTokens += reply.Usage.OutputTokens
	a.stats.TotalTokens += reply.Usage.EffectiveTotal()
	a.stats.EstimatedUSD += reply.Usage.EstimatedUSD

	var budgetErr error
	res, err := modelw5.TryCheckPostflightBudgets(
		int64(a.policy.MaxInputTokens),
		int64(a.policy.MaxOutputTokens),
		int64(a.policy.MaxTotalTokensPerCall),
		int64(a.policy.TotalTokenBudget),
		packF64(a.policy.MaxCostUSD),
		int64(reply.Usage.InputTokens),
		int64(reply.Usage.OutputTokens),
		int64(reply.Usage.EffectiveTotal()),
		int64(a.stats.TotalTokens),
		packF64(a.stats.EstimatedUSD),
	)
	if err != nil {
		budgetErr = fmt.Errorf("%w: %v", ErrBudgetExceeded, err)
	} else if !res.Ok {
		switch res.Err {
		case 1:
			budgetErr = fmt.Errorf("%w: input_tokens %d > max %d", ErrBudgetExceeded, reply.Usage.InputTokens, a.policy.MaxInputTokens)
		case 2:
			budgetErr = fmt.Errorf("%w: output_tokens %d > max %d", ErrBudgetExceeded, reply.Usage.OutputTokens, a.policy.MaxOutputTokens)
		case 3:
			budgetErr = fmt.Errorf("%w: call total_tokens %d > max %d", ErrBudgetExceeded, reply.Usage.EffectiveTotal(), a.policy.MaxTotalTokensPerCall)
		case 4:
			budgetErr = fmt.Errorf("%w: cumulative total_tokens %d > budget %d", ErrBudgetExceeded, a.stats.TotalTokens, a.policy.TotalTokenBudget)
		case 5:
			budgetErr = fmt.Errorf("%w: cumulative cost $%.6f > budget $%.6f", ErrBudgetExceeded, a.stats.EstimatedUSD, a.policy.MaxCostUSD)
		default:
			budgetErr = fmt.Errorf("%w: budget exceeded", ErrBudgetExceeded)
		}
	}

	idx := seq - 1
	if idx >= 0 && idx < len(a.records) {
		a.records[idx].InputDigest = reply.InputDigest
		a.records[idx].OutputDigest = reply.OutputDigest
		a.records[idx].ReceiptDigest = reply.ReceiptDigest
		a.records[idx].Usage = reply.Usage
		a.records[idx].Latency = reply.Latency
		a.records[idx].CompletedAt = completedAt
		if budgetErr != nil {
			a.records[idx].Error = budgetErr.Error()
		}
	}
	if budgetErr != nil {
		a.stats.Failed++
		return budgetErr
	}
	a.stats.Succeeded++
	return nil
}

func maxDuration(d, floor time.Duration) time.Duration {
	if d < floor {
		return floor
	}
	return d
}
