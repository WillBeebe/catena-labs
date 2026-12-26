package f2

//go:generate sh -c "mkdir -p internal/f2policy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package f2policy -o - policy.fari > internal/f2policy/policy_gen.go"

import (
	adaf2 "github.com/WillBeebe/ada-conversation/f2"
)

type (
	RecognitionResult = adaf2.RecognitionResult
	PCMComparison     = adaf2.PCMComparison
	CaptureMode       = adaf2.CaptureMode
	ProcessorKind     = adaf2.ProcessorKind
	LifecycleEvent    = adaf2.LifecycleEvent
	CaptureConfig     = adaf2.CaptureConfig
	StartupDelays     = adaf2.StartupDelays
	AudioContext      = adaf2.AudioContext
	MediaTrack        = adaf2.MediaTrack
	InputFrame        = adaf2.InputFrame
	CaptureSession    = adaf2.CaptureSession
	UIStatus          = adaf2.UIStatus
	AccessibleEvent   = adaf2.AccessibleEvent
	CueConfig         = adaf2.CueConfig
	CueController     = adaf2.CueController
	StartupCategory   = adaf2.StartupCategory
	Trace             = adaf2.Trace
	CategoryStats     = adaf2.CategoryStats
)

const (
	ModeBaselineAda06        = adaf2.ModeBaselineAda06
	ModeF2                   = adaf2.ModeF2
	ProcessorAudioWorklet    = adaf2.ProcessorAudioWorklet
	ProcessorScriptProcessor = adaf2.ProcessorScriptProcessor
	EventEnd                 = adaf2.EventEnd
	EventTabHidden           = adaf2.EventTabHidden
	EventNavigation          = adaf2.EventNavigation
	EventRouteChange         = adaf2.EventRouteChange
	EventPermissionLoss      = adaf2.EventPermissionLoss
	EventDeviceError         = adaf2.EventDeviceError
	EventCancel              = adaf2.EventCancel
	StatusIdle               = adaf2.StatusIdle
	StatusStartingMic        = adaf2.StatusStartingMic
	StatusPermissionPending  = adaf2.StatusPermissionPending
	StatusListening          = adaf2.StatusListening
	StatusTimeoutRetry       = adaf2.StatusTimeoutRetry
	StatusPermissionDenied   = adaf2.StatusPermissionDenied
	StatusError              = adaf2.StatusError
	StatusCanceled           = adaf2.StatusCanceled
	StartupFirstPermission   = adaf2.StartupFirstPermission
	StartupAlreadyGranted    = adaf2.StartupAlreadyGranted
	StartupWarmRepeat        = adaf2.StartupWarmRepeat
	StartupContinuousReopen  = adaf2.StartupContinuousReopen
	StartupBluetoothSwitch   = adaf2.StartupBluetoothSwitch
)

func SynthesizeWordPCM(word string, sampleRate int, amplitude float32) ([]float32, error) {
	return adaf2.SynthesizeWordPCM(word, sampleRate, amplitude)
}

func SynthesizeAmbientFloor(samples int, sampleRate int, seed int64, rms float32) []float32 {
	return adaf2.SynthesizeAmbientFloor(samples, sampleRate, seed, rms)
}

func FrameRMS(samples []float32) float64 {
	return adaf2.FrameRMS(samples)
}

func FrameHasNonZeroSignal(samples []float32) bool {
	return adaf2.FrameHasNonZeroSignal(samples)
}

func RecognizePCM(samples []float32, sampleRate int, cfg CueConfig) RecognitionResult {
	return adaf2.RecognizePCM(samples, sampleRate, cfg)
}

func IsCueEchoOnly(samples []float32, sampleRate int, cfg CueConfig) bool {
	return adaf2.IsCueEchoOnly(samples, sampleRate, cfg)
}

func CompareCapturedToUncut(expectedWord string, uncutPCM, capturedPCM []float32, sampleRate int, cfg CueConfig) PCMComparison {
	return adaf2.CompareCapturedToUncut(expectedWord, uncutPCM, capturedPCM, sampleRate, cfg)
}

func DefaultCaptureConfig() CaptureConfig {
	return adaf2.DefaultCaptureConfig()
}

func NewAudioContext(id string) *AudioContext {
	return adaf2.NewAudioContext(id)
}

func NewCaptureSession(cfg CaptureConfig, ctx *AudioContext) *CaptureSession {
	return adaf2.NewCaptureSession(cfg, ctx)
}

func DefaultCueConfig() CueConfig {
	return adaf2.DefaultCueConfig()
}

func NewCueController(cfg CueConfig) *CueController {
	return adaf2.NewCueController(cfg)
}

func SynthesizeReadyTone(cfg CueConfig, sampleRate int) []float32 {
	return adaf2.SynthesizeReadyTone(cfg, sampleRate)
}

func PolicySourceSHA256() string {
	return adaf2.PolicySourceSHA256()
}

func CanConfirmReady(trackLive, trackEnabled, trackUnmuted, contextRunning, timestampsAdvancing bool, confirmedFrames, requiredFrames int, nonZeroProgress, canceled, epochMatch bool) bool {
	return adaf2.CanConfirmReady(trackLive, trackEnabled, trackUnmuted, contextRunning, timestampsAdvancing, confirmedFrames, requiredFrames, nonZeroProgress, canceled, epochMatch)
}

func CanShowListening(readyConfirmed, canceled, permissionDenied, epochMatch, activeTurn bool) bool {
	return adaf2.CanShowListening(readyConfirmed, canceled, permissionDenied, epochMatch, activeTurn)
}

func CanPlayReadyTone(toneEnabled, toneMuted, readyConfirmed, captureLive, canceled, permissionDenied, epochMatch bool) bool {
	return adaf2.CanPlayReadyTone(toneEnabled, toneMuted, readyConfirmed, captureLive, canceled, permissionDenied, epochMatch)
}

func ShouldReleaseTracks(singleTurnDone, continuousMode, continuousConsented, ended, tabHidden, navigated, routeChanged, permissionLost, deviceError, canceled bool) bool {
	return adaf2.ShouldReleaseTracks(singleTurnDone, continuousMode, continuousConsented, ended, tabHidden, navigated, routeChanged, permissionLost, deviceError, canceled)
}

func ShouldStopLateTrack(canceled, epochMatch, sessionActive bool) bool {
	return adaf2.ShouldStopLateTrack(canceled, epochMatch, sessionActive)
}

func IsProlongedZeroStall(zeroFrames, thresholdFrames int, hasAnyNonZero bool) bool {
	return adaf2.IsProlongedZeroStall(zeroFrames, thresholdFrames, hasAnyNonZero)
}

func ShouldTimeoutStartup(elapsedMS, budgetMS int, readyConfirmed, canceled bool) bool {
	return adaf2.ShouldTimeoutStartup(elapsedMS, budgetMS, readyConfirmed, canceled)
}

func CanSubmitTurn(hasUserSpeech, cueEchoOnly, readyConfirmed, canceled, epochMatch bool) bool {
	return adaf2.CanSubmitTurn(hasUserSpeech, cueEchoOnly, readyConfirmed, canceled, epochMatch)
}

func ShouldDropBetweenTurnAudio(continuousMode, betweenTurns bool) bool {
	return adaf2.ShouldDropBetweenTurnAudio(continuousMode, betweenTurns)
}

func IsRecoverableOnset(speechStartNS, firstAvailableFrameNS int64) bool {
	return adaf2.IsRecoverableOnset(speechStartNS, firstAvailableFrameNS)
}

func AllStartupCategories() []StartupCategory {
	return adaf2.AllStartupCategories()
}

func Timestamp(ns int64) *int64 {
	return adaf2.Timestamp(ns)
}

func DeltaNS(from, to *int64) (int64, bool) {
	return adaf2.DeltaNS(from, to)
}

func DeltaMS(from, to *int64) (float64, bool) {
	return adaf2.DeltaMS(from, to)
}

func SummarizeByCategory(traces []Trace) map[StartupCategory]CategoryStats {
	return adaf2.SummarizeByCategory(traces)
}
