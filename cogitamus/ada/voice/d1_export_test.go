package voice

import (
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func TestD1AcousticsImprovedRequiresAllFariJoins(t *testing.T) {
	ctrl := D1ModeSummary{MedianF0JumpHz: 25.0, MedianEnergyJumpDB: 2.0}
	look := D1ModeSummary{MedianF0JumpHz: 1.5, MedianEnergyJumpDB: 0.3, FariJoinAcceptedCount: 24}

	if !d1AcousticsImproved(ctrl, look, 24, 0.01, 8.4) {
		t.Fatal("expected acoustics improved when all 24 Fari joins pass")
	}
	look.FariJoinAcceptedCount = 23
	if d1AcousticsImproved(ctrl, look, 24, 0.01, 8.4) {
		t.Fatal("expected acoustics NOT improved when FariJoinAcceptedCount < len(corpus)")
	}
	if d1AcousticsImproved(ctrl, look, 0, 0.01, 8.4) {
		t.Fatal("expected acoustics NOT improved for empty corpus")
	}
}

func TestClassifyD1Decision(t *testing.T) {
	ctrl := D1ModeSummary{MedianF0JumpHz: 25.96, MedianEnergyJumpDB: 2.11}
	look := D1ModeSummary{MedianF0JumpHz: 1.51, MedianEnergyJumpDB: 0.30}

	cases := []struct {
		name      string
		acoustics bool
		fari      bool
		want      string
	}{
		{"improved_and_accepted", true, true, replay.DecisionAdvance},
		{"improved_pending_listeners", true, false, replay.DecisionInconclusive},
		{"failed_acoustics_even_if_fari_true", false, true, replay.DecisionRetire},
		{"failed_acoustics_and_fari_false", false, false, replay.DecisionRetire},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := classifyD1Decision(tc.acoustics, tc.fari, ctrl, look, 94.2, 85.7, 8.4)
			if got != tc.want {
				t.Fatalf("classifyD1Decision(%v, %v) = %q, want %q (reason=%q)", tc.acoustics, tc.fari, got, tc.want, reason)
			}
			if reason == "" {
				t.Fatal("expected non-empty decision reason")
			}
		})
	}
}

func TestSynthesizeParametricCeilingSafety(t *testing.T) {
	// Many quiet voiced phones paired with one loud phone create a high crest factor
	// whose -20 dBFS RMS-normalized peak would exceed 1.0 without ceiling scaling.
	const quietCount = 120
	phones := make([]PhoneUnit, 0, quietCount+1)
	controls := make([]ControlVector, 0, quietCount+1)
	tpl := phoneInventory[0]
	for i := 0; i < quietCount; i++ {
		phones = append(phones, PhoneUnit{
			Symbol:         tpl.symbol,
			Class:          tpl.class,
			Voiced:         tpl.voiced,
			Formants:       tpl.f,
			Bandwidths:     tpl.bw,
			BaseDurationMS: 80,
		})
		controls = append(controls, ControlVector{
			F0Hz:       180,
			DurationMS: 80,
			EnergyDB:   -30,
		})
	}
	phones = append(phones, PhoneUnit{
		Symbol:         tpl.symbol,
		Class:          tpl.class,
		Voiced:         tpl.voiced,
		Formants:       tpl.f,
		Bandwidths:     tpl.bw,
		BaseDurationMS: 60,
	})
	controls = append(controls, ControlVector{
		F0Hz:       180,
		DurationMS: 60,
		EnergyDB:   18,
	})

	aud, err := SynthesizeParametric(phones, controls, -1, 7107)
	if err != nil {
		t.Fatalf("SynthesizeParametric: %v", err)
	}
	if aud.ClippedSamples != 0 {
		t.Fatalf("ClippedSamples = %d, want 0 (peakAbs=%.5f)", aud.ClippedSamples, aud.PeakAbs)
	}
	if aud.PeakAbs < 0.90 || aud.PeakAbs > 0.991 {
		t.Fatalf("PeakAbs = %.5f, expected ceiling safety to engage into [0.90, 0.991]", aud.PeakAbs)
	}
}

func TestRenderD1ListeningPairsMatchesRunD1(t *testing.T) {
	res, _, err := RunD1(7107, "test-rev")
	if err != nil {
		t.Fatalf("RunD1: %v", err)
	}
	pairs, err := RenderD1ListeningPairs(7107)
	if err != nil {
		t.Fatalf("RenderD1ListeningPairs: %v", err)
	}
	if len(pairs) != D1UtteranceCount {
		t.Fatalf("len(pairs) = %d, want %d", len(pairs), D1UtteranceCount)
	}
	want := make(map[string]string, len(res.Utterances))
	for _, u := range res.Utterances {
		want[u.ClipID+"/"+string(u.Mode)] = u.WAVSHA256
	}
	for _, p := range pairs {
		if got := p.ControlSHA256; got != want[p.ClipID+"/"+string(ModePersistent)] {
			t.Fatalf("%s control sha256 = %s, want %s", p.ClipID, got, want[p.ClipID+"/"+string(ModePersistent)])
		}
		if got := p.TreatmentSHA256; got != want[p.ClipID+"/"+string(ModeLookahead)] {
			t.Fatalf("%s treatment sha256 = %s, want %s", p.ClipID, got, want[p.ClipID+"/"+string(ModeLookahead)])
		}
	}
	if _, err := d1SynthSeed(7107, 0, ProsodyMode("invalid")); err == nil {
		t.Fatal("expected error for unsupported prosody mode")
	}
}
