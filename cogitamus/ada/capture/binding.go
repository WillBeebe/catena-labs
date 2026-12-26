package capture

//go:generate sh -c "mkdir -p internal/capolicy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package capolicy -o - policy.fari > internal/capolicy/policy_gen.go"

import (
	adacap "github.com/WillBeebe/ada-conversation/capture"
)

type (
	Arm         = adacap.Arm
	CaptureMode = adacap.CaptureMode
	EventKind   = adacap.EventKind
	Event       = adacap.Event
	Config      = adacap.Config
	State       = adacap.State
	Detector    = adacap.Detector
)

const (
	CanonicalSampleRate        = adacap.CanonicalSampleRate
	WAVHeaderBytes             = adacap.WAVHeaderBytes
	DefaultMaxWAVBytes         = adacap.DefaultMaxWAVBytes
	OnsetMarginMS              = adacap.OnsetMarginMS
	ReleaseTailMS              = adacap.ReleaseTailMS
	FrameMS                    = adacap.FrameMS
	EndpointGateMS             = adacap.EndpointGateMS
	MinVoicedFrames            = adacap.MinVoicedFrames
	MaxPreviewsPerTurn         = adacap.MaxPreviewsPerTurn
	DefaultVoiceThreshold      = adacap.DefaultVoiceThreshold
	ArmS0                      = adacap.ArmS0
	ArmR300                    = adacap.ArmR300
	ArmR400                    = adacap.ArmR400
	ArmP300                    = adacap.ArmP300
	ArmP400                    = adacap.ArmP400
	CaptureModeWorklet         = adacap.CaptureModeWorklet
	CaptureModeScriptProcessor = adacap.CaptureModeScriptProcessor
	EventPreview               = adacap.EventPreview
	EventRevoke                = adacap.EventRevoke
	EventFinal                 = adacap.EventFinal
)

var (
	AllArms = adacap.AllArms
)

func TrimSlice(samples []float32, sampleRate int, firstVoicedSample, lastVoicedSample int) []float32 {
	return adacap.TrimSlice(samples, sampleRate, firstVoicedSample, lastVoicedSample)
}

func ResampleSinc(samples []float32, srcRate, dstRate int) []float32 {
	return adacap.ResampleSinc(samples, srcRate, dstRate)
}

func EncodeWAVPCM16(samples []float32, sampleRate int) ([]byte, error) {
	return adacap.EncodeWAVPCM16(samples, sampleRate)
}

func DecodeAndValidateWAVPCM16(wav []byte, maxBytes int) ([]int16, int, error) {
	return adacap.DecodeAndValidateWAVPCM16(wav, maxBytes)
}

func EqualPCM16WAV(a, b []byte) bool {
	return adacap.EqualPCM16WAV(a, b)
}

func BuildCanonicalWAV(slice []float32, srcRate int) ([]byte, error) {
	return adacap.BuildCanonicalWAV(slice, srcRate)
}

func ValidArm(arm Arm) bool {
	return adacap.ValidArm(arm)
}

func ArmTriggerMS(arm Arm) int {
	return adacap.ArmTriggerMS(arm)
}

func NewDetector(cfg Config) (*Detector, error) {
	return adacap.NewDetector(cfg)
}

func SynthesizeUtterance(sampleRate int, speechSegmentsMS [][2]int, pausesMS []int, amp float32) []float32 {
	return adacap.SynthesizeUtterance(sampleRate, speechSegmentsMS, pausesMS, amp)
}

func PolicySourceSHA256() string {
	return adacap.PolicySourceSHA256()
}

func CanPreview(enabled, consented, speechActive bool, voicedFrames, silenceMS, triggerMS, attempts, maxAttempts int, previewActive, ackPending bool) bool {
	return adacap.CanPreview(enabled, consented, speechActive, voicedFrames, silenceMS, triggerMS, attempts, maxAttempts, previewActive, ackPending)
}

func ShouldRevoke(previewActive, frameVoiced bool) bool {
	return adacap.ShouldRevoke(previewActive, frameVoiced)
}

func EndpointReached(speechActive bool, silenceMS, gateMS int) bool {
	return adacap.EndpointReached(speechActive, silenceMS, gateMS)
}

func IsEligibleForSpeculation(sourceMic, privateRoute, ackPending, backendCompatible bool) bool {
	return adacap.IsEligibleForSpeculation(sourceMic, privateRoute, ackPending, backendCompatible)
}
