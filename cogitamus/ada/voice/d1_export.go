package voice

import (
	"fmt"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

// D1PairAudio holds deterministic canonical 16 kHz mono PCM16 WAV payloads for
// one D1 blind listening pair (persistent control vs one-clause lookahead treatment).
type D1PairAudio struct {
	ClipID          string
	SourceCluster   string
	Category        UtteranceCategory
	PauseMS         float64
	ControlWAV      []byte
	ControlSHA256   string
	TreatmentWAV    []byte
	TreatmentSHA256 string
}

func d1SynthSeed(baseSeed int64, utteranceIdx int, mode ProsodyMode) (int64, error) {
	var modeOrder int
	switch mode {
	case ModeReset:
		modeOrder = 0
	case ModePersistent:
		modeOrder = 1
	case ModeLookahead:
		modeOrder = 2
	default:
		return 0, fmt.Errorf("voice: unsupported D1 prosody mode %q", mode)
	}
	return baseSeed + int64(utteranceIdx*31+modeOrder), nil
}

// RenderD1ListeningPairs synthesizes the 24 deterministic D1 blind-listening
// WAV pairs using the exact same seeds and controls as RunD1 so exported audio
// hashes match RunD1 byte-for-byte.
func RenderD1ListeningPairs(seed int64) ([]D1PairAudio, error) {
	corpus := BuildD1Corpus(seed)
	out := make([]D1PairAudio, 0, len(corpus))
	for idx, spec := range corpus {
		ctrlSeed, err := d1SynthSeed(seed, idx, ModePersistent)
		if err != nil {
			return nil, err
		}
		ctrlControls, _ := PlanUtteranceControls(spec, ModePersistent)
		ctrlAudio, err := SynthesizeParametric(spec.Phones, ctrlControls, spec.JoinPauseIndex, ctrlSeed)
		if err != nil {
			return nil, fmt.Errorf("voice: render %s control: %w", spec.ClipID, err)
		}

		treatSeed, err := d1SynthSeed(seed, idx, ModeLookahead)
		if err != nil {
			return nil, err
		}
		treatControls, _ := PlanUtteranceControls(spec, ModeLookahead)
		treatAudio, err := SynthesizeParametric(spec.Phones, treatControls, spec.JoinPauseIndex, treatSeed)
		if err != nil {
			return nil, fmt.Errorf("voice: render %s treatment: %w", spec.ClipID, err)
		}

		out = append(out, D1PairAudio{
			ClipID:          spec.ClipID,
			SourceCluster:   spec.SourceCluster,
			Category:        spec.Category,
			PauseMS:         spec.PauseMS,
			ControlWAV:      ctrlAudio.WAVBytes,
			ControlSHA256:   ctrlAudio.WAVSHA256,
			TreatmentWAV:    treatAudio.WAVBytes,
			TreatmentSHA256: treatAudio.WAVSHA256,
		})
	}
	return out, nil
}

func d1AcousticsImproved(ctrl, look D1ModeSummary, corpusLen int, maxCrossModeLoudnessDelta, overheadMS float64) bool {
	return corpusLen > 0 &&
		look.MedianF0JumpHz < ctrl.MedianF0JumpHz &&
		look.MedianEnergyJumpDB < ctrl.MedianEnergyJumpDB &&
		look.TotalClippedSamples == 0 &&
		look.TotalCriticalWordErrors == 0 &&
		look.FariJoinAcceptedCount == corpusLen &&
		maxCrossModeLoudnessDelta < 0.1 &&
		overheadMS <= float64(MaxFirstBufferCostMS)
}

func classifyD1Decision(
	acousticsImproved, fariAdvancementAccepted bool,
	ctrl, look D1ModeSummary,
	f0ReductionPct, engReductionPct, overheadMS float64,
) (string, string) {
	if !acousticsImproved {
		return replay.DecisionRetire, "Acoustic or safety invariants failed under lookahead; retain engine/turn.js persistent state propagation."
	}
	if fariAdvancementAccepted {
		return replay.DecisionAdvance, fmt.Sprintf(
			"Acoustics improved (lookahead median F0 jump %.2f Hz vs %.2f Hz persistent, -%.1f%%; energy jump %.2f dB vs %.2f dB, -%.1f%%; zero clipping; zero critical word errors; overhead %.1f ms <= 50 ms) and 3-listener blind preference screen met Fari advancement gate (>= 16/24).",
			look.MedianF0JumpHz, ctrl.MedianF0JumpHz, f0ReductionPct,
			look.MedianEnergyJumpDB, ctrl.MedianEnergyJumpDB, engReductionPct,
			overheadMS,
		)
	}
	return replay.DecisionInconclusive, fmt.Sprintf(
		"Acoustics improved (lookahead median F0 jump %.2f Hz vs %.2f Hz persistent, -%.1f%%; energy jump %.2f dB vs %.2f dB, -%.1f%%; zero clipping; zero critical word errors; overhead %.1f ms <= 50 ms), but 3-listener blind preference screen (>= 16/24) is pending.",
		look.MedianF0JumpHz, ctrl.MedianF0JumpHz, f0ReductionPct,
		look.MedianEnergyJumpDB, ctrl.MedianEnergyJumpDB, engReductionPct,
		overheadMS,
	)
}
