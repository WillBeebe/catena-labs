package turn

//go:generate sh -c "mkdir -p internal/turnpolicy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package turnpolicy -o - policy.fari > internal/turnpolicy/policy_gen.go"

import (
	adaturn "github.com/WillBeebe/ada-conversation/turn"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
	"net/http"
)

type (
	CaptionUpdate      = adaturn.CaptionUpdate
	CaptionDecision    = adaturn.CaptionDecision
	CaptionSummary     = adaturn.CaptionSummary
	CaptionWindow      = adaturn.CaptionWindow
	ContractSnapshot   = adaturn.ContractSnapshot
	EventType          = adaturn.EventType
	StreamEvent        = adaturn.StreamEvent
	Exchange           = adaturn.Exchange
	Clock              = adaturn.Clock
	RealClock          = adaturn.RealClock
	VirtualClock       = adaturn.VirtualClock
	ASRRequest         = adaturn.ASRRequest
	ASRResult          = adaturn.ASRResult
	ASRCallRecord      = adaturn.ASRCallRecord
	ASRStats           = adaturn.ASRStats
	ASRProvider        = adaturn.ASRProvider
	FakeWhisper        = adaturn.FakeWhisper
	LLMRequest         = adaturn.LLMRequest
	LLMResult          = adaturn.LLMResult
	LLMCallRecord      = adaturn.LLMCallRecord
	LLMStats           = adaturn.LLMStats
	LLMProvider        = adaturn.LLMProvider
	FakeQwen           = adaturn.FakeQwen
	SinkViolation      = adaturn.SinkViolation
	RendererSink       = adaturn.RendererSink
	DraftState         = adaturn.DraftState
	ContextBinding     = adaturn.ContextBinding
	DraftSnapshot      = adaturn.DraftSnapshot
	DraftJob           = adaturn.DraftJob
	DraftStats         = adaturn.DraftStats
	RegistryConfig     = adaturn.RegistryConfig
	DraftRegistry      = adaturn.DraftRegistry
	PreviewAdmitResult = adaturn.PreviewAdmitResult
	ClaimResult        = adaturn.ClaimResult
	HealthResponse     = adaturn.HealthResponse
	Server             = adaturn.Server
	RelayConfig        = adaturn.RelayConfig
	RelayHandler       = adaturn.RelayHandler
	Engine             = adaturn.Engine
	EngineConfig       = adaturn.EngineConfig
	PendingTurn        = adaturn.PendingTurn
	SessionInfo        = adaturn.SessionInfo
	PreviewRequest     = adaturn.PreviewRequest
	PreviewResponse    = adaturn.PreviewResponse
	RevokeRequest      = adaturn.RevokeRequest
	AskRequest         = adaturn.AskRequest
	PresentedRequest   = adaturn.PresentedRequest
	StopRequest        = adaturn.StopRequest
	AckRequest         = adaturn.AckRequest
	AckResponse        = adaturn.AckResponse
	ClearResponse      = adaturn.ClearResponse
	TurnTelemetry      = adaturn.TurnTelemetry
)

const (
	MaxCaptionBytes                    = adaturn.MaxCaptionBytes
	ContractVersion                    = adaturn.ContractVersion
	DefaultWhisperLatencyNS            = adaturn.DefaultWhisperLatencyNS
	DefaultQwenTTFTNS                  = adaturn.DefaultQwenTTFTNS
	DefaultQwenInterTokenNS            = adaturn.DefaultQwenInterTokenNS
	DefaultQwenCancelReleaseLagNS      = adaturn.DefaultQwenCancelReleaseLagNS
	DefaultWhisperModelID              = adaturn.DefaultWhisperModelID
	DefaultQwenModelID                 = adaturn.DefaultQwenModelID
	EventHeard                         = adaturn.EventHeard
	EventDelta                         = adaturn.EventDelta
	EventPhrase                        = adaturn.EventPhrase
	EventEnd                           = adaturn.EventEnd
	EventError                         = adaturn.EventError
	MaxActiveDrafts                    = adaturn.MaxActiveDrafts
	MaxBacklog                         = adaturn.MaxBacklog
	MaxAttemptsPerTurn                 = adaturn.MaxAttemptsPerTurn
	UnclaimedTTLNS                     = adaturn.UnclaimedTTLNS
	MaxBufferedBytes                   = adaturn.MaxBufferedBytes
	MaxAnswerTokens                    = adaturn.MaxAnswerTokens
	MaxFences                          = adaturn.MaxFences
	DraftRunningASR                    = adaturn.DraftRunningASR
	DraftASRReady                      = adaturn.DraftASRReady
	DraftStreamingLLM                  = adaturn.DraftStreamingLLM
	DraftCompleted                     = adaturn.DraftCompleted
	DraftPromoted                      = adaturn.DraftPromoted
	DraftRevoked                       = adaturn.DraftRevoked
	DraftExpired                       = adaturn.DraftExpired
	DraftFailed                        = adaturn.DraftFailed
	DraftDiscarded                     = adaturn.DraftDiscarded
	DefaultMaxBodyBytes                = adaturn.DefaultMaxBodyBytes
	ProtocolVersion                    = adaturn.ProtocolVersion
	DefaultPromptFingerprint           = adaturn.DefaultPromptFingerprint
	MaxSessionHistory                  = adaturn.MaxSessionHistory
	DefaultMaxConsecutiveDraftFailures = adaturn.DefaultMaxConsecutiveDraftFailures
)

var (
	ErrTelemetryRedactionViolation = adaturn.ErrTelemetryRedactionViolation
	ErrDraftSkipped                = adaturn.ErrDraftSkipped
	ErrFenceCapacityFull           = adaturn.ErrFenceCapacityFull
	ErrBufferOverflow              = adaturn.ErrBufferOverflow
	ErrInvalidWAV                  = adaturn.ErrInvalidWAV
	ErrDraftFailed                 = adaturn.ErrDraftFailed
	ErrDraftRevoked                = adaturn.ErrDraftRevoked
	ErrDraftExpired                = adaturn.ErrDraftExpired
	ErrDuplicateFinal              = adaturn.ErrDuplicateFinal
	ErrInvalidRequest              = adaturn.ErrInvalidRequest
	ErrUnsupportedModel            = adaturn.ErrUnsupportedModel
	ErrUnsupportedVersion          = adaturn.ErrUnsupportedVersion
	ErrAckRejected                 = adaturn.ErrAckRejected
	ErrPresentedRejected           = adaturn.ErrPresentedRejected
	ErrDraftPresented              = adaturn.ErrDraftPresented
	ErrStaleEpoch                  = adaturn.ErrStaleEpoch
	ErrTurnStopped                 = adaturn.ErrTurnStopped
	ErrEngineClosed                = adaturn.ErrEngineClosed
	ErrEmptyTranscript             = adaturn.ErrEmptyTranscript
	ErrStaleRevision               = adaturn.ErrStaleRevision
)

func NewCaptionWindow(sessionID, turnID string, epoch uint64) (*CaptionWindow, error) {
	return adaturn.NewCaptionWindow(sessionID, turnID, epoch)
}

func FrozenContract() ContractSnapshot {
	return adaturn.FrozenContract()
}

func PolicySourceSHA256() string {
	return adaturn.PolicySourceSHA256()
}

func AdmitPreview(specEnabled bool, activeDrafts, maxDrafts, attempts, maxAttempts int, finalOrAckPending, fenced, expired, wavValid bool) bool {
	return adaturn.AdmitPreview(specEnabled, activeDrafts, maxDrafts, attempts, maxAttempts, finalOrAckPending, fenced, expired, wavValid)
}

func CanPromote(draftPresent, revisionMatch, genMatch, contextMatch, modelMatch, promptMatch, wavExactMatch, fenced, expired, alreadyPromoted bool) bool {
	return adaturn.CanPromote(draftPresent, revisionMatch, genMatch, contextMatch, modelMatch, promptMatch, wavExactMatch, fenced, expired, alreadyPromoted)
}

func CanCommitAck(turnFinished, playbackOK, alreadyAcked, stopped, cleared, epochMatch bool) bool {
	return adaturn.CanCommitAck(turnFinished, playbackOK, alreadyAcked, stopped, cleared, epochMatch)
}

func CanAcceptPresented(isDraft, epochMatch, turnValid bool) bool {
	return adaturn.CanAcceptPresented(isDraft, epochMatch, turnValid)
}

func CanRetryAdopted(firstEventEmitted bool, retriesUsed int) bool {
	return adaturn.CanRetryAdopted(firstEventEmitted, retriesUsed)
}

func NewRealClock() *RealClock {
	return adaturn.NewRealClock()
}

func NewVirtualClock(startNS int64) *VirtualClock {
	return adaturn.NewVirtualClock(startNS)
}

func NewManualVirtualClock(startNS int64) *VirtualClock {
	return adaturn.NewManualVirtualClock(startNS)
}

func MakeSyntheticWAV(tag string, durationMS int) []byte {
	return adaturn.MakeSyntheticWAV(tag, durationMS)
}

func NewFakeWhisper(clock Clock) *FakeWhisper {
	return adaturn.NewFakeWhisper(clock)
}

func NewFakeQwen(clock Clock) *FakeQwen {
	return adaturn.NewFakeQwen(clock)
}

func TokenizeWords(text string) []string {
	return adaturn.TokenizeWords(text)
}

func NewRendererSink(sessionID, turnID string, expectedRevision *int) *RendererSink {
	return adaturn.NewRendererSink(sessionID, turnID, expectedRevision)
}

func AuditTurnTelemetry(tel TurnTelemetry, forbiddenValues ...string) error {
	return adaturn.AuditTurnTelemetry(tel, forbiddenValues...)
}

func AuditASRStats(stats ASRStats, forbiddenValues ...string) error {
	return adaturn.AuditASRStats(stats, forbiddenValues...)
}

func AuditLLMStats(stats LLMStats, forbiddenValues ...string) error {
	return adaturn.AuditLLMStats(stats, forbiddenValues...)
}

func NewDraftRegistry(cfg RegistryConfig) *DraftRegistry {
	return adaturn.NewDraftRegistry(cfg)
}

func NewServer(engine *Engine) *Server {
	return adaturn.NewServer(engine)
}

func DefaultRelayConfig() RelayConfig {
	return adaturn.DefaultRelayConfig()
}

func NewRelayHandler(upstream http.Handler, cfg RelayConfig) *RelayHandler {
	return adaturn.NewRelayHandler(upstream, cfg)
}

func ParseNDJSON(body []byte) ([]StreamEvent, error) {
	return adaturn.ParseNDJSON(body)
}

func NewEngineChecked(cfg EngineConfig) (*Engine, error) {
	return adaturn.NewEngineChecked(cfg)
}

func NewEngine(cfg EngineConfig) *Engine {
	return adaturn.NewEngine(cfg)
}

func NewUUID() string {
	return adaturn.NewUUID()
}

func ValidateID(id string) bool {
	return adaturn.ValidateID(id)
}

func DefaultEngineConfig() EngineConfig {
	return adaturn.DefaultEngineConfig()
}

func SpeculativeEngineConfig(arm capture.Arm) EngineConfig {
	return adaturn.SpeculativeEngineConfig(arm)
}
