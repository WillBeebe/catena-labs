package f1

//go:generate sh -c "mkdir -p internal/f1policy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package f1policy -o - policy.fari > internal/f1policy/policy_gen.go"

import (
	adaf1 "github.com/WillBeebe/ada-conversation/f1"
)

type (
	GuardStatus     = adaf1.GuardStatus
	RetryRequest    = adaf1.RetryRequest
	FallbackEntry   = adaf1.FallbackEntry
	GuardConfig     = adaf1.GuardConfig
	HoldbackStats   = adaf1.HoldbackStats
	FlushResult     = adaf1.FlushResult
	StreamGuard     = adaf1.StreamGuard
	MatchClass      = adaf1.MatchClass
	MatchResult     = adaf1.MatchResult
	Fixture         = adaf1.Fixture
	IntentStatus    = adaf1.IntentStatus
	IntentRecord    = adaf1.IntentRecord
	PendingExchange = adaf1.PendingExchange
	ExchangeRef     = adaf1.ExchangeRef
	SessionLatch    = adaf1.SessionLatch
	MemorySnapshot  = adaf1.MemorySnapshot
	SessionMemory   = adaf1.SessionMemory
	SessionStore    = adaf1.SessionStore
	IntentSummary   = adaf1.IntentSummary
	ProviderContext = adaf1.ProviderContext
)

const (
	MaxHoldbackChars       = adaf1.MaxHoldbackChars
	GuardOK                = adaf1.GuardOK
	GuardFallback          = adaf1.GuardFallback
	GuardRequestRetry      = adaf1.GuardRequestRetry
	ClassNone              = adaf1.ClassNone
	ClassBlockOpener       = adaf1.ClassBlockOpener
	ClassControlAllow      = adaf1.ClassControlAllow
	ClassAmbiguous         = adaf1.ClassAmbiguous
	IntentOpenTopic        = adaf1.IntentOpenTopic
	MaxOtherIntents        = adaf1.MaxOtherIntents
	MaxAcknowledgedHistory = adaf1.MaxAcknowledgedHistory
	StatusUnasked          = adaf1.StatusUnasked
	StatusReserved         = adaf1.StatusReserved
	StatusPresented        = adaf1.StatusPresented
	StatusAnswered         = adaf1.StatusAnswered
	StatusUnanswered       = adaf1.StatusUnanswered
	StatusSuppressed       = adaf1.StatusSuppressed
)

var (
	ErrDraftMutationForbidden = adaf1.ErrDraftMutationForbidden
	ErrStaleEpoch             = adaf1.ErrStaleEpoch
	ErrStoppedTurn            = adaf1.ErrStoppedTurn
	ErrUnknownPendingTurn     = adaf1.ErrUnknownPendingTurn
	ErrEmptyIntent            = adaf1.ErrEmptyIntent
)

func DefaultReviewedFallbacks() []FallbackEntry {
	return adaf1.DefaultReviewedFallbacks()
}

func NewStreamGuard(cfg GuardConfig) *StreamGuard {
	return adaf1.NewStreamGuard(cfg)
}

func SplitClauses(text string) []string {
	return adaf1.SplitClauses(text)
}

func NormalizeText(s string) string {
	return adaf1.NormalizeText(s)
}

func MatchIntent(raw string) MatchResult {
	return adaf1.MatchIntent(raw)
}

func ShouldBlockMatch(enabled, eligible bool, res MatchResult) bool {
	return adaf1.ShouldBlockMatch(enabled, eligible, res)
}

func CouldStartOpener(partial string) bool {
	return adaf1.CouldStartOpener(partial)
}

func FixtureCorpus() []Fixture {
	return adaf1.FixtureCorpus()
}

func PolicySourceSHA256() string {
	return adaf1.PolicySourceSHA256()
}

func NewSessionStore() *SessionStore {
	return adaf1.NewSessionStore()
}

func BuildProviderContext(snap MemorySnapshot) ProviderContext {
	return adaf1.BuildProviderContext(snap)
}

func FormatProviderSummary(ctx ProviderContext) string {
	return adaf1.FormatProviderSummary(ctx)
}
