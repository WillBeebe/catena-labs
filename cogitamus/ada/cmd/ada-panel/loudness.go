package main

import (
	"errors"
	"fmt"
	"math"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
)

const (
	// TargetPanelLoudnessDBFS is the default RMS loudness target for blind
	// matched-loudness listening pairs (-20 dBFS leaves ample headroom against clipping).
	TargetPanelLoudnessDBFS = -20.0

	// MaxMatchedLoudnessDeltaDB is the maximum allowed residual RMS loudness
	// difference between matched pair slots A and B.
	MaxMatchedLoudnessDeltaDB = 0.25
)

// WAVStats summarizes canonical PCM16 WAV loudness and clipping measurements.
type WAVStats struct {
	SampleRate     int     `json:"sample_rate"`
	SampleCount    int     `json:"sample_count"`
	DurationMS     int     `json:"duration_ms"`
	RMSDBFS        float64 `json:"rms_dbfs"`
	PeakAbs        float64 `json:"peak_abs"`
	ClippedSamples int     `json:"clipped_samples"`
	AllZero        bool    `json:"all_zero"`
}

// AnalyzeCanonicalWAV decodes and validates a canonical 16 kHz mono PCM16 WAV
// and returns deterministic loudness and clipping statistics.
func AnalyzeCanonicalWAV(wav []byte, maxBytes int) ([]int16, WAVStats, error) {
	if maxBytes <= 0 {
		maxBytes = capture.DefaultMaxWAVBytes
	}
	pcm, sr, err := capture.DecodeAndValidateWAVPCM16(wav, maxBytes)
	if err != nil {
		return nil, WAVStats{}, err
	}
	if len(pcm) == 0 {
		return nil, WAVStats{}, errors.New("empty canonical PCM16 payload")
	}
	stats := MeasurePCM16(pcm, sr)
	return pcm, stats, nil
}

// MeasurePCM16 computes RMS dBFS, peak absolute amplitude, and clipped sample count.
func MeasurePCM16(pcm []int16, sampleRate int) WAVStats {
	if len(pcm) == 0 || sampleRate <= 0 {
		return WAVStats{SampleRate: sampleRate, AllZero: true, RMSDBFS: math.Inf(-1)}
	}
	var sumSq float64
	var peak float64
	clipped := 0
	allZero := true
	for _, s := range pcm {
		if s != 0 {
			allZero = false
		}
		if s == 32767 || s == -32768 {
			clipped++
		}
		f := float64(s) / 32768.0
		sumSq += f * f
		if a := math.Abs(f); a > peak {
			peak = a
		}
	}
	rms := math.Sqrt(sumSq / float64(len(pcm)))
	rmsDB := math.Inf(-1)
	if rms > 0 {
		rmsDB = 20.0 * math.Log10(rms)
	}
	return WAVStats{
		SampleRate:     sampleRate,
		SampleCount:    len(pcm),
		DurationMS:     (len(pcm) * 1000) / sampleRate,
		RMSDBFS:        rmsDB,
		PeakAbs:        peak,
		ClippedSamples: clipped,
		AllZero:        allZero,
	}
}

// MatchLoudnessPair normalizes two canonical 16 kHz mono PCM16 WAV payloads to a
// shared target RMS loudness (clamped down equally for both sides if either would
// exceed 0.95 peak headroom, preventing clipping while preserving exact match).
func MatchLoudnessPair(wavA, wavB []byte, targetDBFS float64) (matchedA, matchedB []byte, deltaDB float64, clipped int, err error) {
	if math.IsNaN(targetDBFS) || math.IsInf(targetDBFS, 0) || targetDBFS >= -1.0 || targetDBFS < -60.0 {
		targetDBFS = TargetPanelLoudnessDBFS
	}
	pcmA, statsA, err := AnalyzeCanonicalWAV(wavA, capture.DefaultMaxWAVBytes)
	if err != nil {
		return nil, nil, 0, 0, fmt.Errorf("loudness match slot A: %w", err)
	}
	pcmB, statsB, err := AnalyzeCanonicalWAV(wavB, capture.DefaultMaxWAVBytes)
	if err != nil {
		return nil, nil, 0, 0, fmt.Errorf("loudness match slot B: %w", err)
	}
	if statsA.AllZero || statsB.AllZero {
		return nil, nil, 0, 0, errors.New("loudness match: all-zero silent clip rejected")
	}

	gainA := math.Pow(10.0, (targetDBFS-statsA.RMSDBFS)/20.0)
	gainB := math.Pow(10.0, (targetDBFS-statsB.RMSDBFS)/20.0)

	// Cap peak headroom jointly by lowering the effective target if needed so
	// neither clip introduces clipping and both keep identical RMS loudness.
	const maxPeak = 0.95
	headroomScale := 1.0
	if pA := statsA.PeakAbs * gainA; pA > maxPeak {
		if s := maxPeak / pA; s < headroomScale {
			headroomScale = s
		}
	}
	if pB := statsB.PeakAbs * gainB; pB > maxPeak {
		if s := maxPeak / pB; s < headroomScale {
			headroomScale = s
		}
	}
	gainA *= headroomScale
	gainB *= headroomScale

	encA, outStatsA, err := scaleAndEncodePCM16(pcmA, gainA)
	if err != nil {
		return nil, nil, 0, 0, fmt.Errorf("encode matched slot A: %w", err)
	}
	encB, outStatsB, err := scaleAndEncodePCM16(pcmB, gainB)
	if err != nil {
		return nil, nil, 0, 0, fmt.Errorf("encode matched slot B: %w", err)
	}
	delta := math.Abs(outStatsA.RMSDBFS - outStatsB.RMSDBFS)
	totalClipped := outStatsA.ClippedSamples + outStatsB.ClippedSamples
	if delta > MaxMatchedLoudnessDeltaDB {
		return nil, nil, delta, totalClipped, fmt.Errorf("loudness match residual %.3f dB exceeds %.2f dB tolerance", delta, MaxMatchedLoudnessDeltaDB)
	}
	return encA, encB, delta, totalClipped, nil
}

func scaleAndEncodePCM16(pcm []int16, gain float64) ([]byte, WAVStats, error) {
	scaled := make([]float32, len(pcm))
	for i, s := range pcm {
		v := (float64(s) / 32768.0) * gain
		if v > 0.9999 {
			v = 0.9999
		} else if v < -0.9999 {
			v = -0.9999
		}
		scaled[i] = float32(v)
	}
	wav, err := capture.EncodeWAVPCM16(scaled, capture.CanonicalSampleRate)
	if err != nil {
		return nil, WAVStats{}, err
	}
	dec, stats, err := AnalyzeCanonicalWAV(wav, capture.DefaultMaxWAVBytes)
	if err != nil {
		return nil, WAVStats{}, err
	}
	_ = dec
	return wav, stats, nil
}
