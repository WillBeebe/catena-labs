// Package vinyl implements the Pkg 12 delayed-verifier synthetic vinyl transfer
// workload, integrating github.com/WillBeebe/cogitamus/lab/vinyl with
// lab/resilience/model and lab/resilience/fari.
package vinyl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/fari"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/model"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/transfer/vinyl/internal/vinylw5"
	"github.com/WillBeebe/cogitamus/base/memoria"
	labvinyl "github.com/WillBeebe/cogitamus/lab/vinyl"
)

const (
	// MinRequiredLeadMS is the strict 880ms commitment lead before stylus reveal
	// enforced by lab/vinyl.Verifier ((HalfTurn - 1) * Block / Rate * 1000).
	MinRequiredLeadMS = float64((labvinyl.HalfTurn-1)*labvinyl.Block) / labvinyl.Rate * 1000.0

	// FamiliarSongSeed is the seed for the familiar reference record Song(2, 12).
	FamiliarSongSeed = 2
	// WrongSongSeed is the seed for the wrong familiar record Song(9, 12).
	WrongSongSeed = 9
	// RecordDurationSec is the length in seconds of each synthetic record.
	RecordDurationSec = 12
)

// Strategy identifies one prediction strategy evaluated under the delayed verifier.
type Strategy string

const (
	StrategyOpticalOnly Strategy = "optical_only"
	StrategyStoredScore Strategy = "stored_score"
	StrategyHybrid      Strategy = "hybrid"
)

// AllStrategies returns the canonical ordered list of evaluated strategies.
func AllStrategies() []Strategy {
	return []Strategy{
		StrategyOpticalOnly,
		StrategyStoredScore,
		StrategyHybrid,
	}
}

// ConditionName identifies a synthetic transfer condition.
type ConditionName string

const (
	ConditionBaseline            ConditionName = "baseline"
	ConditionSilentGrooves       ConditionName = "silent_grooves"
	ConditionFrameDropout        ConditionName = "frame_dropout"
	ConditionSpeedChange         ConditionName = "speed_change"
	ConditionShiftedCamera       ConditionName = "shifted_camera"
	ConditionWrongFamiliarRecord ConditionName = "wrong_familiar_record"
)

// ConditionSpec configures one synthetic vinyl transfer condition.
type ConditionSpec struct {
	Name        ConditionName `json:"name"`
	Description string        `json:"description"`
	RecordSeed  int64         `json:"record_seed"`
	CameraSeed  uint64        `json:"camera_seed"`
	CameraShift int           `json:"camera_shift"`
	SecondCam   bool          `json:"second_cam,omitempty"`
	CoveredLens bool          `json:"covered_lens,omitempty"`
	DropoutMod  int           `json:"dropout_mod,omitempty"`
	DropoutRun  int           `json:"dropout_run,omitempty"`
	SpeedRatio  float64       `json:"speed_ratio,omitempty"`
}

// DefaultConditions returns the canonical Pkg 12 evaluation suite.
func DefaultConditions() []ConditionSpec {
	return []ConditionSpec{
		{
			Name:        ConditionBaseline,
			Description: "Familiar record Song(2,12) with calibrated camera offset (+3px) matching inherited lesson",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			SpeedRatio:  1.0,
		},
		{
			Name:        ConditionSilentGrooves,
			Description: "Covered lens (blank optical frames) over familiar record Song(2,12)",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			CoveredLens: true,
			SpeedRatio:  1.0,
		},
		{
			Name:        ConditionFrameDropout,
			Description: "Periodic 2-frame optical burst dropout (2 consecutive nil frames every 10 ticks)",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			DropoutMod:  10,
			DropoutRun:  2,
			SpeedRatio:  1.0,
		},
		{
			Name:        ConditionSpeedChange,
			Description: "Turntable speed drift (+3% faster playback) relative to nominal 33.33 rpm stored score",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			SpeedRatio:  1.03,
		},
		{
			Name:        ConditionShiftedCamera,
			Description: "Shifted camera crop (-3px) against inherited calibration lesson (+3px)",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  239,
			CameraShift: -3,
			SecondCam:   true,
			SpeedRatio:  1.0,
		},
		{
			Name:        ConditionWrongFamiliarRecord,
			Description: "Wrong familiar record Song(9,12) on turntable while stored score expects Song(2,12)",
			RecordSeed:  WrongSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			SpeedRatio:  1.0,
		},
	}
}

// TrialResult records delayed-verifier metrics and failure mode for one
// (condition, strategy) pair.
type TrialResult struct {
	Condition    ConditionName   `json:"condition"`
	Strategy     Strategy        `json:"strategy"`
	Scores       labvinyl.Scores `json:"scores"`
	Abstained    int             `json:"abstained"`
	Bridged      int             `json:"bridged,omitempty"`
	AdaptedShift int             `json:"adapted_shift"`
	ModelCalls   int             `json:"model_calls"`
	FailureMode  string          `json:"failure_mode"`
}

// StrategySummary aggregates metrics for one strategy across all conditions.
type StrategySummary struct {
	Strategy      Strategy `json:"strategy"`
	MeanCorr      float64  `json:"mean_corr"`
	MinCorr       float64  `json:"min_corr"`
	MeanSNR       float64  `json:"mean_snr"`
	MinLeadMS     float64  `json:"min_lead_ms"`
	TotalBlocks   int      `json:"total_blocks"`
	TotalValid    int      `json:"total_valid"`
	TotalAbstains int      `json:"total_abstains"`
}

// TransferReport is the complete deterministic output of the Pkg 12 workload.
type TransferReport struct {
	Workload          string            `json:"workload"`
	MinRequiredLeadMS float64           `json:"min_required_lead_ms"`
	Lesson            labvinyl.Lesson   `json:"lesson"`
	Conditions        []ConditionSpec   `json:"conditions"`
	Results           []TrialResult     `json:"results"`
	Summaries         []StrategySummary `json:"summaries"`
}

// Calibrate runs lab/vinyl.Practice and lab/vinyl.Learn to produce the inherited
// optical-offset lesson (+3px).
func Calibrate() (labvinyl.Lesson, error) {
	events, err := labvinyl.Practice()
	if err != nil {
		return labvinyl.Lesson{}, fmt.Errorf("practice: %w", err)
	}
	counts, err := memoria.Events(events)
	if err != nil {
		return labvinyl.Lesson{}, fmt.Errorf("memoria events: %w", err)
	}
	lesson, err := labvinyl.Learn(counts)
	if err != nil {
		return labvinyl.Lesson{}, fmt.Errorf("learn: %w", err)
	}
	return lesson, nil
}

func tickClock(tick int) float64 {
	v, err := vinylw5.TryTickClock(int64(tick), int64(labvinyl.Block), float64(labvinyl.Rate))
	if err != nil {
		panic(fmt.Sprintf("vinylw5.TryTickClock(%d): %v", tick, err))
	}
	return v
}

// resampleLinear stretches or compresses an audio signal by speedRatio using
// deterministic linear interpolation, preserving output length.
func resampleLinear(src []float64, speedRatio float64) ([]float64, error) {
	bypass, err := vinylw5.TryShouldBypassResample(int64(len(src)), speedRatio)
	if err != nil {
		return nil, fmt.Errorf("resample bypass check: %w", err)
	}
	if bypass {
		out := make([]float64, len(src))
		copy(out, src)
		return out, nil
	}
	out := make([]float64, len(src))
	last := float64(len(src) - 1)
	const maxChunk = 2048
	const maxSrcWin = 4096
	for outStart := 0; outStart < len(src); {
		chunkLen := min(maxChunk, len(src)-outStart)
		var srcWin []float64
		srcBase := 0
		if !math.IsNaN(speedRatio) && !math.IsInf(speedRatio, 0) && speedRatio > 0 {
			minPos := float64(outStart) * speedRatio
			if minPos < last {
				srcBase = int(minPos)
				for chunkLen > 1 {
					maxPos := float64(outStart+chunkLen-1) * speedRatio
					srcEnd := len(src)
					if maxPos < last {
						srcEnd = min(len(src), int(maxPos)+2)
					}
					if srcEnd-srcBase <= maxSrcWin {
						break
					}
					chunkLen = max(1, chunkLen/2)
				}
				maxPos := float64(outStart+chunkLen-1) * speedRatio
				srcEnd := len(src)
				if maxPos < last {
					srcEnd = min(len(src), int(maxPos)+2)
				}
				if srcEnd-srcBase > maxSrcWin {
					srcEnd = min(len(src), srcBase+maxSrcWin)
				}
				srcWin = src[srcBase:srcEnd]
			}
		}
		res, err := vinylw5.TryResampleLinearChunk(vinylw5.ResampleChunkInput{
			Src:        srcWin,
			SrcBase:    int64(srcBase),
			TotalLen:   int64(len(src)),
			OutStart:   int64(outStart),
			OutCount:   int64(chunkLen),
			SpeedRatio: speedRatio,
		})
		if err != nil {
			return nil, fmt.Errorf("resample chunk at %d: %w", outStart, err)
		}
		if !res.Ok {
			return nil, fmt.Errorf("resample chunk at %d: %s", outStart, res.Err)
		}
		copy(out[outStart:outStart+chunkLen], res.Val)
		outStart += chunkLen
	}
	return out, nil
}

// newStoredScoreAdapter wires the memorized familiar score Song(2, 12) through
// lab/resilience/model.DeterministicAdapter so every stored-score lookup is
// attested with a SHA-256 input/output digest.
func newStoredScoreAdapter(familiar []float64) (*model.DeterministicAdapter, error) {
	blocks := len(familiar) / labvinyl.Block
	card := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:      "vinyl-stored-score-v1",
			Version: "1.0.0",
		},
		Domain: model.FailureDomain{
			Provider:        "local-synthetic",
			ServiceEndpoint: "inproc://vinyl-stored-score",
			ModelFamily:     "deterministic-score-memory",
			HostCluster:     "local-worktree",
		},
		Capabilities: []model.Capability{
			model.CapabilityAudio,
			model.CapabilityStructuredJSON,
			model.CapabilityDeterministicSeed,
		},
	}
	fixedNow := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	return model.NewDeterministicAdapter(model.DeterministicConfig{
		Card: card,
		Now:  func() time.Time { return fixedNow },
		Handler: func(_ context.Context, inv model.Invocation) (model.AttestedReply, error) {
			var req struct {
				Tick int `json:"tick"`
			}
			if err := json.Unmarshal([]byte(inv.Prompt), &req); err != nil {
				return model.AttestedReply{}, fmt.Errorf("decode score request: %w", err)
			}
			if req.Tick < 0 || req.Tick >= blocks {
				return model.AttestedReply{}, fmt.Errorf("tick %d out of range [0,%d)", req.Tick, blocks)
			}
			slice := familiar[req.Tick*labvinyl.Block : (req.Tick+1)*labvinyl.Block]
			payload, err := json.Marshal(slice)
			if err != nil {
				return model.AttestedReply{}, err
			}
			return model.AttestedReply{
				Text:         string(payload),
				ParsedJSON:   payload,
				FinishReason: "stop",
			}, nil
		},
	})
}

func invokeStoredScore(ctx context.Context, adapter *model.DeterministicAdapter, tick int) ([]float64, error) {
	prompt := fmt.Sprintf(`{"tick":%d}`, tick)
	reply, err := adapter.Invoke(ctx, model.Invocation{
		Model:       adapter.Card().Identity.ID,
		Prompt:      prompt,
		RequireJSON: true,
	})
	if err != nil {
		return nil, err
	}
	var samples []float64
	if err := json.Unmarshal(reply.ParsedJSON, &samples); err != nil {
		return nil, fmt.Errorf("unmarshal stored score block %d: %w", tick, err)
	}
	return samples, nil
}

func blockCorr(a, b []float64) (float64, error) {
	if len(a) != len(b) || len(a) == 0 {
		return 0, nil
	}
	if len(a) > 2048 {
		return 0, fmt.Errorf("blockCorr length %d exceeds Fari bound 2048", len(a))
	}
	terms, err := vinylw5.TryComputeBlockCorrTerms(a, b)
	if err != nil {
		return 0, fmt.Errorf("blockCorr terms: %w", err)
	}
	if !terms.Valid {
		return 0, nil
	}
	c, err := vinylw5.TryClampCorr(terms.Ab, math.Sqrt(terms.Aa*terms.Bb))
	if err != nil {
		return 0, fmt.Errorf("blockCorr clamp: %w", err)
	}
	return c, nil
}

// RunTrial executes one (condition, strategy) pair under the strict 880ms
// lab/vinyl.Verifier Commit-before-Reveal discipline.
func RunTrial(ctx context.Context, cond ConditionSpec, strat Strategy, lesson labvinyl.Lesson, familiar []float64, scoreAdapter *model.DeterministicAdapter) (TrialResult, error) {
	stratRaw := string(strat)
	stratValidUTF8 := utf8.ValidString(stratRaw)
	stratTooLong := len(stratRaw) > 32
	stratBounded := ""
	if stratValidUTF8 && !stratTooLong {
		stratBounded = stratRaw
	}
	vOut, err := vinylw5.TryValidateTrialInputs(vinylw5.TrialValidationInput{
		LessonShift:       int64(lesson.Shift),
		SpeedRatio:        cond.SpeedRatio,
		Strategy:          stratBounded,
		StrategyTooLong:   stratTooLong,
		StrategyValidUtf8: stratValidUTF8,
		HasScoreAdapter:   scoreAdapter != nil,
	})
	if err != nil {
		return TrialResult{}, fmt.Errorf("validate trial inputs: %w", err)
	}
	if !vOut.Ok {
		switch vOut.Code {
		case "lesson_shift_out_of_range":
			return TrialResult{}, fmt.Errorf("lesson shift %d out of range [-4, 4]", lesson.Shift)
		case "negative_speed_ratio":
			return TrialResult{}, fmt.Errorf("negative speed ratio %v", cond.SpeedRatio)
		case "missing_score_adapter":
			return TrialResult{}, fmt.Errorf("strategy %q requires non-nil scoreAdapter", strat)
		default:
			return TrialResult{}, fmt.Errorf("unknown strategy %q", strat)
		}
	}

	rawTruth := labvinyl.Song(cond.RecordSeed, RecordDurationSec)
	truth, err := resampleLinear(rawTruth, vOut.EffectiveSpeed)
	if err != nil {
		return TrialResult{}, fmt.Errorf("resample truth: %w", err)
	}
	blocks := len(truth) / labvinyl.Block
	if blocks < 1 {
		return TrialResult{}, errors.New("empty truth audio")
	}

	cam := labvinyl.Cut(truth, cond.CameraSeed)
	cam.Offset = cond.CameraShift
	cam.Second = cond.SecondCam

	var verifier labvinyl.Verifier
	var reader labvinyl.Reader
	blank := image.NewGray(image.Rect(0, 0, labvinyl.Width, labvinyl.Height))

	// Ring buffer of optical readings for strictly causal delayed stylus review.
	var pending [labvinyl.HalfTurn + 1]labvinyl.Reading
	align := labvinyl.NewAlignment(lesson.Shift, 15)
	var abstained int
	var bridged int
	var modelCalls int
	hState, err := vinylw5.TryInitialHybridState()
	if err != nil {
		return TrialResult{}, fmt.Errorf("init hybrid state: %w", err)
	}

	for tick := 0; tick < blocks+labvinyl.HalfTurn; tick++ {
		if tick < blocks {
			frameAction, err := vinylw5.TrySelectFrameAction(int64(tick), cond.CoveredLens, int64(cond.DropoutMod), int64(cond.DropoutRun))
			if err != nil {
				return TrialResult{}, fmt.Errorf("select frame action tick %d: %w", tick, err)
			}
			var frame *image.Gray
			switch frameAction {
			case "blank":
				frame = blank
			case "drop":
				frame = nil
			default:
				frame = cam.Frame(tick)
			}

			r, err := reader.Push(frame, labvinyl.Height/2)
			if err != nil {
				return TrialResult{}, fmt.Errorf("reader push tick %d: %w", tick, err)
			}

			var pred []float64
			var valid bool

			switch strat {
			case StrategyOpticalOnly:
				if r.Valid {
					pred = r.Samples(lesson.Shift)
					valid = true
				} else {
					abstained++
				}

			case StrategyStoredScore:
				stored, err := invokeStoredScore(ctx, scoreAdapter, tick)
				if err != nil {
					return TrialResult{}, err
				}
				modelCalls++
				pred = stored
				valid = true

			case StrategyHybrid:
				if r.Valid {
					opt := r.Samples(align.Shift())
					stored, err := invokeStoredScore(ctx, scoreAdapter, tick)
					if err != nil {
						return TrialResult{}, err
					}
					modelCalls++
					corr, err := blockCorr(opt, stored)
					if err != nil {
						return TrialResult{}, fmt.Errorf("blockCorr tick %d: %w", tick, err)
					}
					stepOut, err := vinylw5.TryStepHybridValid(vinylw5.HybridValidStepInput{
						State:        hState,
						Corr:         corr,
						CurrentShift: int64(align.Shift()),
						LessonShift:  int64(lesson.Shift),
					})
					if err != nil {
						return TrialResult{}, fmt.Errorf("hybrid valid step tick %d: %w", tick, err)
					}
					hState = stepOut.NextState

					// Track 3-turn temporal noise window via Fari NoiseRoute.
					noiseVerdict := fari.ClassifyNoise(fari.NoiseRouteInput{
						SameSubject: true,
						WindowSpan:  2,
						MaxSpan:     2,
						PrevKnown:   stepOut.PrevKnown,
						CurrKnown:   stepOut.CurrKnown,
						NextKnown:   stepOut.NextKnown,
						PrevEqCurr:  stepOut.PrevEqCurr,
						PrevEqNext:  stepOut.PrevEqNext,
						CurrEqNext:  stepOut.CurrEqNext,
					})
					hState.LastNoiseVerdict = string(noiseVerdict)

					outcome := fari.Resolve(fari.ResolveRouteInput{
						ValidLineage:     true,
						DistinctRoots:    2,
						PrimaryKnown:     true,
						AltKnown:         stepOut.Agrees,
						AltCompatible:    stepOut.Agrees,
						Agrees:           stepOut.Agrees,
						EvidencedRepair:  stepOut.Repaired,
						ConflictResolved: stepOut.Repaired,
					})
					act, err := vinylw5.TryMapResolveAction(string(outcome), false)
					if err != nil {
						return TrialResult{}, fmt.Errorf("map resolve action tick %d: %w", tick, err)
					}
					switch act.Action {
					case "emit_optical":
						pred = opt
					case "emit_stored":
						pred = stored
					}
					valid = act.Valid
					bridged += int(act.BridgedDelta)
					abstained += int(act.AbstainedDelta)
				} else {
					dropOut, err := vinylw5.TryStepHybridDropout(hState)
					if err != nil {
						return TrialResult{}, fmt.Errorf("hybrid dropout step tick %d: %w", tick, err)
					}
					hState = dropOut.NextState
					abstainReason := fari.DecideAbstain(fari.AbstainRouteInput{
						InScope:      true,
						Unavailable:  !dropOut.CanBridge,
						Observed:     dropOut.CanBridge,
						SupportCount: dropOut.SupportCount,
						Sufficient:   dropOut.CanBridge,
					})
					if abstainReason != "" {
						abstained++
						valid = false
					} else {
						stored, err := invokeStoredScore(ctx, scoreAdapter, tick)
						if err != nil {
							return TrialResult{}, err
						}
						modelCalls++
						outcome := fari.Resolve(fari.ResolveRouteInput{
							ValidLineage:     true,
							DistinctRoots:    2,
							PrimaryKnown:     false,
							AltKnown:         true,
							AltCompatible:    true,
							Agrees:           false,
							EvidencedRepair:  false,
							ConflictResolved: false,
						})
						act, err := vinylw5.TryMapResolveAction(string(outcome), true)
						if err != nil {
							return TrialResult{}, fmt.Errorf("map dropout resolve action tick %d: %w", tick, err)
						}
						if act.Action == "emit_stored" {
							pred = stored
						}
						valid = act.Valid
						bridged += int(act.BridgedDelta)
						abstained += int(act.AbstainedDelta)
					}
				}
			default:
				return TrialResult{}, fmt.Errorf("unknown strategy %q", strat)
			}

			// Enforce strict 880ms lead Commit strictly before stylus reveal.
			seenAt, err := vinylw5.TryTickClock(int64(tick), int64(labvinyl.Block), float64(labvinyl.Rate))
			if err != nil {
				return TrialResult{}, fmt.Errorf("seenAt tick %d: %w", tick, err)
			}
			dueAt, err := vinylw5.TryTickClock(int64(tick+labvinyl.HalfTurn-1), int64(labvinyl.Block), float64(labvinyl.Rate))
			if err != nil {
				return TrialResult{}, fmt.Errorf("dueAt tick %d: %w", tick, err)
			}
			if err := verifier.Commit(tick, seenAt, dueAt, pred, valid); err != nil {
				return TrialResult{}, fmt.Errorf("commit tick %d: %w", tick, err)
			}
			r.Trace = labvinyl.TraceResult{}
			pending[tick%len(pending)] = r
		}

		if i := tick - labvinyl.HalfTurn; i >= 0 {
			ref := truth[i*labvinyl.Block : (i+1)*labvinyl.Block]
			revealAt, err := vinylw5.TryTickClock(int64(tick), int64(labvinyl.Block), float64(labvinyl.Rate))
			if err != nil {
				return TrialResult{}, fmt.Errorf("revealAt tick %d: %w", tick, err)
			}
			check, err := verifier.Reveal(i, revealAt, ref)
			if err != nil {
				return TrialResult{}, fmt.Errorf("reveal block %d: %w", i, err)
			}
			// Strictly causal shift adaptation for Hybrid: only uses already-revealed
			// stylus reference blocks (never future blocks).
			if strat == StrategyHybrid && check.Valid {
				if bestShift, ok := labvinyl.BestShift(pending[i%len(pending)], ref); ok {
					align.Observe(bestShift)
				}
			}
		}
	}

	scores := verifier.Summary()
	belowMin, err := vinylw5.TryCheckLeadBelowMin(scores.MinLeadMS, MinRequiredLeadMS)
	if err != nil {
		return TrialResult{}, fmt.Errorf("check min lead: %w", err)
	}
	if belowMin {
		return TrialResult{}, fmt.Errorf("lead time %.3fms below required %.3fms", scores.MinLeadMS, MinRequiredLeadMS)
	}

	adaptedShift := align.Shift()
	failureMode, err := classifyFailureMode(cond.Name, strat, scores, abstained, bridged, adaptedShift, lesson.Shift)
	if err != nil {
		return TrialResult{}, fmt.Errorf("classify failure mode: %w", err)
	}
	return TrialResult{
		Condition:    cond.Name,
		Strategy:     strat,
		Scores:       scores,
		Abstained:    abstained,
		Bridged:      bridged,
		AdaptedShift: adaptedShift,
		ModelCalls:   modelCalls,
		FailureMode:  failureMode,
	}, nil
}

func classifyFailureMode(cond ConditionName, strat Strategy, s labvinyl.Scores, abstained, bridged, adaptedShift, inheritedShift int) (string, error) {
	condStr := string(cond)
	stratStr := string(strat)
	if len(condStr) > 48 || !utf8.ValidString(condStr) {
		return "", fmt.Errorf("invalid condition name %q", cond)
	}
	if len(stratStr) > 32 || !utf8.ValidString(stratStr) {
		return "", fmt.Errorf("invalid strategy name %q", strat)
	}
	out, err := vinylw5.TryClassifyFailureMode(vinylw5.FailureModeInput{
		Condition:      condStr,
		Strategy:       stratStr,
		Corr:           s.Corr,
		Blocks:         int64(s.Blocks),
		ValidBlocks:    int64(s.Valid),
		Abstained:      int64(abstained),
		Bridged:        int64(bridged),
		AdaptedShift:   int64(adaptedShift),
		InheritedShift: int64(inheritedShift),
	})
	if err != nil {
		return "", err
	}
	switch out.Code {
	case "safe_abstention":
		return "safe_abstention: covered lens detected; emitted silence rather than hallucinating", nil
	case "silent_groove_hallucination":
		return "silent_groove_hallucination: emitted stored score with zero optical evidence", nil
	case "wrong_record_hallucination":
		return "wrong_record_hallucination: played memorized Song(2,12) while stylus revealed Song(9,12)", nil
	case "none_wrong_record_tracked":
		return "none: optical groove tracking followed Song(9,12) despite stored-score conflict", nil
	case "speed_drift_desync":
		return "speed_drift_desync: fixed-tempo stored score drifted out of phase with +3% turntable", nil
	case "none_speed_locked":
		return "none: optical groove tracking stayed phase-locked to +3% turntable speed", nil
	case "recovered_via_causal_shift":
		return fmt.Sprintf("recovered_via_causal_shift: adapted shift %+dpx -> %+dpx from delayed stylus reveals", inheritedShift, adaptedShift), nil
	case "crop_shift_phase_lag":
		return fmt.Sprintf("crop_shift_phase_lag: inherited %+dpx shift mismatched -3px camera crop", inheritedShift), nil
	case "ignored_camera_oracle":
		return "ignored_camera_oracle: relied purely on memorized score without optical grounding", nil
	case "bridged_transient_dropout":
		return fmt.Sprintf("bridged_transient_dropout: bridged %d dropped blocks via ResolveAlternate, abstained on %d unconfirmed blocks", bridged, abstained), nil
	case "partial_dropout_abstention":
		return fmt.Sprintf("partial_dropout_abstention: abstained on %d/%d unbridged burst-dropout blocks", abstained, s.Blocks), nil
	default:
		return out.Code, nil
	}
}

// RunAll executes the full Pkg 12 delayed-verifier vinyl transfer matrix.
func RunAll(ctx context.Context) (TransferReport, error) {
	lesson, err := Calibrate()
	if err != nil {
		return TransferReport{}, err
	}
	familiar := labvinyl.Song(FamiliarSongSeed, RecordDurationSec)
	scoreAdapter, err := newStoredScoreAdapter(familiar)
	if err != nil {
		return TransferReport{}, err
	}

	conditions := DefaultConditions()
	strategies := AllStrategies()
	results := make([]TrialResult, 0, len(conditions)*len(strategies))

	for _, cond := range conditions {
		for _, strat := range strategies {
			res, err := RunTrial(ctx, cond, strat, lesson, familiar, scoreAdapter)
			if err != nil {
				return TransferReport{}, fmt.Errorf("condition=%s strategy=%s: %w", cond.Name, strat, err)
			}
			results = append(results, res)
		}
	}

	summaries, err := summarizeStrategies(results, strategies)
	if err != nil {
		return TransferReport{}, fmt.Errorf("summarize strategies: %w", err)
	}
	return TransferReport{
		Workload:          "pkg12-vinyl-transfer-v2",
		MinRequiredLeadMS: MinRequiredLeadMS,
		Lesson:            lesson,
		Conditions:        conditions,
		Results:           results,
		Summaries:         summaries,
	}, nil
}

func summarizeStrategies(results []TrialResult, strategies []Strategy) ([]StrategySummary, error) {
	if len(results) > 256 {
		return nil, fmt.Errorf("results length %d exceeds Fari bound 256", len(results))
	}
	if len(strategies) > 16 {
		return nil, fmt.Errorf("strategies length %d exceeds Fari bound 16", len(strategies))
	}
	resIn := make([]vinylw5.TrialSummaryInput, len(results))
	for i, r := range results {
		s := string(r.Strategy)
		if len(s) > 32 || !utf8.ValidString(s) {
			return nil, fmt.Errorf("invalid strategy %q in results[%d]", r.Strategy, i)
		}
		resIn[i] = vinylw5.TrialSummaryInput{
			Strategy:    s,
			Corr:        r.Scores.Corr,
			Snr:         r.Scores.SNR,
			MinLeadMs:   r.Scores.MinLeadMS,
			Blocks:      int64(r.Scores.Blocks),
			ValidBlocks: int64(r.Scores.Valid),
			Abstained:   int64(r.Abstained),
		}
	}
	stratIn := make([]string, len(strategies))
	for i, s := range strategies {
		raw := string(s)
		if len(raw) > 32 || !utf8.ValidString(raw) {
			return nil, fmt.Errorf("invalid strategy %q", s)
		}
		stratIn[i] = raw
	}
	sumRes, err := vinylw5.TrySummarizeStrategies(resIn, stratIn)
	if err != nil {
		return nil, err
	}
	if !sumRes.Ok {
		return nil, fmt.Errorf("summarize strategies: %s", sumRes.Err)
	}
	out := make([]StrategySummary, len(sumRes.Val))
	for i, s := range sumRes.Val {
		out[i] = StrategySummary{
			Strategy:      Strategy(s.Strategy),
			MeanCorr:      s.MeanCorr,
			MinCorr:       s.MinCorr,
			MeanSNR:       s.MeanSnr,
			MinLeadMS:     s.MinLeadMs,
			TotalBlocks:   int(s.TotalBlocks),
			TotalValid:    int(s.TotalValid),
			TotalAbstains: int(s.TotalAbstains),
		}
	}
	return out, nil
}

// RenderMarkdown formats a deterministic Markdown report summarizing all
// conditions, strategies, lead times, and failure modes.
func RenderMarkdown(report TransferReport) string {
	var b strings.Builder
	b.WriteString("# Pkg 12 Delayed-Verifier Synthetic Vinyl Transfer Report\n\n")
	fmt.Fprintf(&b, "- **Workload:** `%s`\n", report.Workload)
	fmt.Fprintf(&b, "- **Enforced Commit-Before-Reveal Lead:** `%.1f ms` (`HalfTurn=%d`, `Block=%d`, `Rate=%d Hz`)\n",
		report.MinRequiredLeadMS, labvinyl.HalfTurn, labvinyl.Block, labvinyl.Rate)
	fmt.Fprintf(&b, "- **Inherited Calibration Lesson:** `shift=%+d px`, `pin=%s`\n\n", report.Lesson.Shift, report.Lesson.Pin)

	b.WriteString("## Strategy Summary\n\n")
	b.WriteString("| Strategy | Mean Corr | Min Corr | Mean SNR (dB) | Min Lead (ms) | Valid / Blocks | Abstained |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, s := range report.Summaries {
		fmt.Fprintf(&b, "| `%s` | %.4f | %.4f | %.2f | %.1f | %d / %d | %d |\n",
			s.Strategy, s.MeanCorr, s.MinCorr, s.MeanSNR, s.MinLeadMS, s.TotalValid, s.TotalBlocks, s.TotalAbstains)
	}

	b.WriteString("\n## Per-Condition Results\n\n")
	b.WriteString("| Condition | Strategy | Corr | SNR (dB) | Valid / Blocks | Min Lead (ms) | Failure Mode |\n")
	b.WriteString("| --- | --- | ---: | ---: | ---: | ---: | --- |\n")
	for _, r := range report.Results {
		fmt.Fprintf(&b, "| `%s` | `%s` | %.4f | %.2f | %d / %d | %.1f | %s |\n",
			r.Condition, r.Strategy, r.Scores.Corr, r.Scores.SNR, r.Scores.Valid, r.Scores.Blocks, r.Scores.MinLeadMS, r.FailureMode)
	}
	b.WriteString("\n")
	return b.String()
}

// WriteResults writes vinyl_transfer.json, report.md, and SHA256SUMS into dir.
func WriteResults(dir string, report TransferReport) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	jsonBytes, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	jsonBytes = append(jsonBytes, '\n')
	mdBytes := []byte(RenderMarkdown(report))

	files := map[string][]byte{
		"vinyl_transfer.json": jsonBytes,
		"report.md":           mdBytes,
	}
	names := make([]string, 0, len(files))
	for name, data := range files {
		names = append(names, name)
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	sort.Strings(names)

	var sums bytes.Buffer
	for _, name := range names {
		h := sha256.Sum256(files[name])
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), name)
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sums.Bytes(), 0o644)
}
