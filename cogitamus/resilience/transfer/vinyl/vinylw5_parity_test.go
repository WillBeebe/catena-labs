package vinyl

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/transfer/vinyl/internal/vinylw5"
	labvinyl "github.com/WillBeebe/cogitamus/lab/vinyl"
)

func TestVinylW5MatchesFrozenResultsExactly(t *testing.T) {
	report, err := RunAll(context.Background())
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	gotJSON, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	gotJSON = append(gotJSON, '\n')
	wantJSON, err := os.ReadFile(filepath.Join("results", "vinyl_transfer.json"))
	if err != nil {
		t.Fatalf("read frozen vinyl_transfer.json: %v", err)
	}
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("vinyl_transfer.json drifted vs frozen fa92c99 artifact")
	}

	gotMD := []byte(RenderMarkdown(report))
	wantMD, err := os.ReadFile(filepath.Join("results", "report.md"))
	if err != nil {
		t.Fatalf("read frozen report.md: %v", err)
	}
	if !bytes.Equal(gotMD, wantMD) {
		t.Fatalf("report.md drifted vs frozen fa92c99 artifact")
	}
}

func TestVinylW5ResampleAndBlockCorrEdgeCases(t *testing.T) {
	src := make([]float64, 5000)
	for i := range src {
		src[i] = math.Sin(float64(i) * 0.05)
	}

	// Verify exact match against reference linear interpolation across normal and extreme speed ratios.
	for _, ratio := range []float64{1.0, 0.0, -0.5, 0.75, 1.03, 5.5, 50.0, math.Inf(1)} {
		got, err := resampleLinear(src, ratio)
		if err != nil {
			t.Fatalf("resampleLinear(ratio=%v): %v", ratio, err)
		}
		if len(got) != len(src) {
			t.Fatalf("resampleLinear(ratio=%v) len=%d want %d", ratio, len(got), len(src))
		}
		if ratio == 1.0 || ratio <= 0 {
			for i := range src {
				if got[i] != src[i] {
					t.Fatalf("bypass mismatch at %d for ratio=%v", i, ratio)
				}
			}
			continue
		}
		last := float64(len(src) - 1)
		for i := range got {
			pos := float64(i) * ratio
			var want float64
			if !math.IsNaN(pos) && !math.IsInf(pos, 0) && pos >= 0 && pos < last {
				idx := int(pos)
				frac := pos - float64(idx)
				want = (1-frac)*src[idx] + frac*src[idx+1]
			}
			if got[i] != want {
				t.Fatalf("resampleLinear(ratio=%v)[%d] = %v, want %v", ratio, i, got[i], want)
			}
		}
	}

	// blockCorr edge cases
	a := []float64{1, 2, 3, 4, 5}
	b := []float64{2, 4, 6, 8, 10}
	c, err := blockCorr(a, b)
	if err != nil || math.Abs(c-1.0) > 1e-12 {
		t.Fatalf("blockCorr identical slope = (%v, %v), want (1, nil)", c, err)
	}
	cNeg, err := blockCorr(a, []float64{-1, -2, -3, -4, -5})
	if err != nil || math.Abs(cNeg+1.0) > 1e-12 {
		t.Fatalf("blockCorr negated = (%v, %v), want (-1, nil)", cNeg, err)
	}
	cConst, err := blockCorr([]float64{5, 5, 5}, []float64{1, 2, 3})
	if err != nil || cConst != 0 {
		t.Fatalf("blockCorr constant = (%v, %v), want (0, nil)", cConst, err)
	}
	if _, err := blockCorr(make([]float64, 2049), make([]float64, 2049)); err == nil {
		t.Fatal("expected bound error for blockCorr len 2049")
	}
}

func TestVinylW5HybridStateAndNaNInfGuards(t *testing.T) {
	// NaN correlation must NOT match >= 0.90 or >= 0.50 in classifyFailureMode (Fari totalOrder guard).
	fm, err := classifyFailureMode(ConditionBaseline, StrategyHybrid, labvinyl.Scores{Corr: math.NaN(), Blocks: 10, Valid: 10}, 0, 0, 3, 3)
	if err != nil {
		t.Fatalf("classifyFailureMode(NaN): %v", err)
	}
	if fm != "severe_degradation" {
		t.Fatalf("classifyFailureMode(NaN) = %q, want severe_degradation", fm)
	}

	// +Inf correlation MUST still satisfy >= 0.90 (guard uses !is_nan, not is_finite).
	fmInf, err := classifyFailureMode(ConditionBaseline, StrategyHybrid, labvinyl.Scores{Corr: math.Inf(1), Blocks: 10, Valid: 10}, 0, 0, 3, 3)
	if err != nil {
		t.Fatalf("classifyFailureMode(+Inf): %v", err)
	}
	if fmInf != "none" {
		t.Fatalf("classifyFailureMode(+Inf) = %q, want none", fmInf)
	}

	// Hybrid dropout bridging state machine: bridge ticks 1 & 2 after 3 stable agrees, refuse tick 3.
	st, err := vinylw5.TryInitialHybridState()
	if err != nil {
		t.Fatalf("TryInitialHybridState: %v", err)
	}
	for range 3 {
		out, err := vinylw5.TryStepHybridValid(vinylw5.HybridValidStepInput{
			State:        st,
			Corr:         0.95,
			CurrentShift: 3,
			LessonShift:  3,
		})
		if err != nil {
			t.Fatalf("TryStepHybridValid: %v", err)
		}
		st = out.NextState
		st.LastNoiseVerdict = "stable"
	}
	for tick := 1; tick <= 3; tick++ {
		dOut, err := vinylw5.TryStepHybridDropout(st)
		if err != nil {
			t.Fatalf("TryStepHybridDropout tick %d: %v", tick, err)
		}
		st = dOut.NextState
		wantBridge := tick <= 2
		if dOut.CanBridge != wantBridge {
			t.Fatalf("dropout tick %d: CanBridge=%v want %v", tick, dOut.CanBridge, wantBridge)
		}
	}

	// Oversized / invalid UTF-8 strategy in RunTrial must fail cleanly without trapping.
	lesson := labvinyl.Lesson{Shift: 3}
	if _, err := RunTrial(context.Background(), DefaultConditions()[0], Strategy(strings.Repeat("x", 40)), lesson, nil, nil); err == nil {
		t.Fatal("expected error for oversized strategy")
	}
	if _, err := RunTrial(context.Background(), DefaultConditions()[0], Strategy("bad\xff"), lesson, nil, nil); err == nil {
		t.Fatal("expected error for invalid UTF-8 strategy")
	}
}
