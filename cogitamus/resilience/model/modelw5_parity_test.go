package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/model/internal/modelw5"
)

func TestModelW5NormalizeSHA256EdgeCases(t *testing.T) {
	hex64 := strings.Repeat("aB09", 16)
	want := "sha256:" + strings.ToLower(hex64)

	for _, in := range []string{
		hex64,
		"sha256:" + hex64,
		"  SHA256:" + hex64 + "\t\n",
		"\u00a0sha256:" + strings.ToUpper(hex64) + "\u3000",
	} {
		got, err := NormalizeSHA256(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeSHA256(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}

	for _, bad := range []string{
		"",
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		"sha256:" + strings.Repeat("a", 63),
		"sha256:" + strings.Repeat("a", 65),
		"sha256:" + strings.Repeat("g", 64),
		strings.Repeat("a", 120),
		string([]byte{0xff}) + strings.Repeat("a", 63),
		"sha256:" + strings.Repeat("０", 64),
		"sha512:" + strings.Repeat("a", 64),
	} {
		if got, err := NormalizeSHA256(bad); !errors.Is(err, ErrDigestMismatch) {
			t.Fatalf("NormalizeSHA256(%q) = (%q, %v), want ErrDigestMismatch", bad, got, err)
		}
	}
}

func TestModelW5FloatAndOverflowValidation(t *testing.T) {
	badFloats := []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.0001}
	for _, f := range badFloats {
		card := makeTestCard("m1", "m1", "p", "https://e", "f", "c", CapabilityText)
		card.CostPer1KTokens = f
		if err := card.Validate(); !errors.Is(err, ErrInvalidModelCard) {
			t.Fatalf("ModelCard.Validate(cost=%v) = %v, want ErrInvalidModelCard", f, err)
		}

		req := ModelRequirement{MaxCostPer1KTokens: f}
		if err := req.Validate(); !errors.Is(err, ErrInvalidRequirement) {
			t.Fatalf("ModelRequirement.Validate(maxCost=%v) = %v, want ErrInvalidRequirement", f, err)
		}

		pol := AuditPolicy{MaxCostUSD: f}
		if err := pol.Validate(); !errors.Is(err, ErrInvalidRequirement) {
			t.Fatalf("AuditPolicy.Validate(maxCost=%v) = %v, want ErrInvalidRequirement", f, err)
		}

		temp := f
		inv := Invocation{Prompt: "hi", Temperature: &temp}
		if err := inv.Validate(); !errors.Is(err, ErrInvalidInvocation) {
			t.Fatalf("Invocation.Validate(temp=%v) = %v, want ErrInvalidInvocation", f, err)
		}

		u := TokenUsage{InputTokens: 1, OutputTokens: 1, EstimatedUSD: f}
		if err := u.Validate(); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("TokenUsage.Validate(usd=%v) = %v, want ErrInvalidResponse", f, err)
		}
	}

	// TokenUsage checked Int64 overflow must fail closed rather than wrap.
	overflow := TokenUsage{InputTokens: math.MaxInt64, OutputTokens: 1, TotalTokens: 10}
	if err := overflow.Validate(); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("TokenUsage.Validate(overflow) = %v, want ErrInvalidResponse", err)
	}

	// Matches must preserve IEEE-754 semantics for +Inf / NaN without trapping.
	cardInf := makeTestCard("m-inf", "m-inf", "p", "https://e", "f", "c", CapabilityText)
	cardInf.CostPer1KTokens = math.Inf(1)
	if cardInf.Matches(ModelRequirement{MaxCostPer1KTokens: 1.0}) {
		t.Fatal("expected +Inf card cost to fail finite MaxCostPer1KTokens")
	}
	if !cardInf.Matches(ModelRequirement{MaxCostPer1KTokens: math.Inf(1)}) {
		t.Fatal("expected +Inf card cost to match +Inf MaxCostPer1KTokens")
	}
	if !cardInf.Matches(ModelRequirement{MaxCostPer1KTokens: math.NaN()}) {
		t.Fatal("expected NaN MaxCostPer1KTokens to not filter out candidate")
	}

	// backfillReplyUsage must handle huge cost_per_1k without trapping.
	uHuge := TokenUsage{InputTokens: 1000, OutputTokens: 1000}
	backfillReplyUsage(&uHuge, math.MaxFloat64)
	if !math.IsInf(uHuge.EstimatedUSD, 1) {
		t.Fatalf("expected +Inf EstimatedUSD on overflow, got %v", uHuge.EstimatedUSD)
	}
}

func TestModelW5DiverseDomainsAtLeastThreeAndOversized(t *testing.T) {
	// Long (>500 byte) distinct failure domain strings must not be truncated.
	longPrefix := strings.Repeat("domain-axis-segment-", 30)
	cards := make([]ModelCard, 4)
	for i := range cards {
		cards[i] = makeTestCard(
			fmt.Sprintf("long-%d", i),
			fmt.Sprintf("long-name-%d", i),
			fmt.Sprintf("%s-prov-%d", longPrefix, i),
			fmt.Sprintf("https://%s-ep-%d.example/v1", longPrefix, i),
			fmt.Sprintf("%s-fam-%d", longPrefix, i),
			fmt.Sprintf("%s-clu-%d", longPrefix, i),
			CapabilityText,
		)
	}
	dir, err := NewModelDirectory(cards...)
	if err != nil {
		t.Fatalf("NewModelDirectory: %v", err)
	}
	got3, err := dir.SelectDiverseSet(ModelRequirement{Capabilities: []Capability{CapabilityText}}, 3)
	if err != nil || len(got3) != 3 {
		t.Fatalf("SelectDiverseSet(3) = (%d, %v), want 3", len(got3), err)
	}
	for i := range got3 {
		for j := i + 1; j < len(got3); j++ {
			if reason, conflict := got3[i].Domain.ConflictsWith(got3[j].Domain); conflict {
				t.Fatalf("got3[%d] vs got3[%d] conflict: %s", i, j, reason)
			}
		}
	}

	// Verify >128 cards fallback preserves unbounded directory behavior.
	var bigDir ModelDirectory
	for i := range 135 {
		c := makeTestCard(
			fmt.Sprintf("big-%03d", i),
			fmt.Sprintf("big-%03d", i),
			fmt.Sprintf("p-%d", i),
			fmt.Sprintf("https://e-%d.example/v1", i),
			fmt.Sprintf("f-%d", i),
			fmt.Sprintf("c-%d", i),
			CapabilityText,
		)
		if err := bigDir.Register(c); err != nil {
			t.Fatalf("Register %d: %v", i, err)
		}
	}
	bigSet, err := bigDir.SelectDiverseSet(ModelRequirement{Capabilities: []Capability{CapabilityText}}, 3)
	if err != nil || len(bigSet) != 3 {
		t.Fatalf("bigDir SelectDiverseSet(3) = (%d, %v), want 3", len(bigSet), err)
	}

	// Direct modelw5 boundary tests for TrySelectDiverseSubset.
	outBad, err := modelw5.TrySelectDiverseSubset(nil, 0)
	if err != nil || outBad.Status != -1 {
		t.Fatalf("TrySelectDiverseSubset(nil, 0) = (%+v, %v), want status -1", outBad, err)
	}
	outTooBig, err := modelw5.TrySelectDiverseSubset(nil, 33)
	if err != nil || outTooBig.Status != -1 {
		t.Fatalf("TrySelectDiverseSubset(nil, 33) = (%+v, %v), want status -1", outTooBig, err)
	}
}

func TestModelW5AuditBudgetsAndAudioCapability(t *testing.T) {
	card := makeTestCard("audio-check", "audio-check", "local", "http://127.0.0.1:4191", "fam", "cluster", CapabilityText)
	inner := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		return AttestedReply{
			Text:  "ok",
			Usage: TokenUsage{InputTokens: 50, OutputTokens: 20, TotalTokens: 70, EstimatedUSD: 0.50},
		}, nil
	})
	audited, err := NewAuditedInvoker(card, inner, AuditPolicy{
		EnforceCapabilities: true,
		MaxInputTokens:      40,
		MaxCostUSD:          0.49,
		DefaultTimeout:      time.Second,
		MaxTimeout:          200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}
	// Audio input rejected when card lacks CapabilityAudio.
	if _, err := audited.Invoke(context.Background(), Invocation{
		Prompt: "listen",
		Media:  []MediaInput{{Kind: "audio", MIMEType: "audio/wav", Data: []byte("RIFF")}},
	}); !errors.Is(err, ErrInvalidInvocation) {
		t.Fatalf("expected ErrInvalidInvocation for missing audio capability, got %v", err)
	}
	// Postflight MaxInputTokens exceeded.
	if _, err := audited.Invoke(context.Background(), Invocation{Prompt: "hello"}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for input_tokens 50 > 40, got %v", err)
	}
	// Preflight MaxCostUSD now exhausted (0.50 >= 0.49 - 1e-12).
	if _, err := audited.Invoke(context.Background(), Invocation{Prompt: "second"}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected preflight ErrBudgetExceeded for exhausted USD budget, got %v", err)
	}
}
