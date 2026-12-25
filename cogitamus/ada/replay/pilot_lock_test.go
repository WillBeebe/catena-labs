package replay

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/capture"
)

func TestVerifiedPilotLock_ImmutabilityAndTamperRejectionBeforeBackendCalls(t *testing.T) {
	manifestPath := testManifestPath(t)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	var confirmCases []capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.Split == "confirm" && c.Scored {
			confirmCases = append(confirmCases, c)
		}
	}
	if len(confirmCases) != 30 {
		t.Fatalf("expected 30 confirm cases, got %d", len(confirmCases))
	}

	audioDir, annPath, _ := writeConsentedClipBundle(t, confirmCases)
	pilotFixture := writeValidatedLivePilotLockFixture(t, manifestPath)
	const tok = "pilot-lock-immutability-tok"
	t.Setenv("TEST_PILOT_IMMUT_TOK", tok)

	var totalHTTPReqs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalHTTPReqs.Add(1)
		http.Error(w, "backend reached past lock check", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	validLock, err := VerifyLivePilotLock(PilotLockVerifyOptions{
		PilotReceiptPath: pilotFixture.receiptPath,
		PilotArtifactDir: pilotFixture.artifactDir,
		ExpectedManifest: manifestPath,
		ExpectedCampaign: "ada07",
		RequestedArm:     string(capture.ArmP300),
	})
	if err != nil {
		t.Fatalf("VerifyLivePilotLock: %v", err)
	}
	if validLock.VerifiedChosenArm() != capture.ArmP300 {
		t.Fatalf("VerifiedChosenArm=%q want P300", validLock.VerifiedChosenArm())
	}
	if validLock.VerifiedCampaign() != "ada07" {
		t.Fatalf("VerifiedCampaign=%q want ada07", validLock.VerifiedCampaign())
	}
	if validLock.VerifiedControlArm() != capture.ArmS0 {
		t.Fatalf("VerifiedControlArm=%q want S0", validLock.VerifiedControlArm())
	}

	runConfirmWithLock := func(lock *VerifiedPilotLock, cand capture.Arm, campaign string) error {
		_, _, runErr := RunConfirmWithOptions(ConfirmOptions{
			ManifestPath:    manifestPath,
			Control:         capture.ArmS0,
			Candidate:       cand,
			Seed:            7108,
			Paced:           true,
			Live:            true,
			BackendURL:      srv.URL,
			TokenEnv:        "TEST_PILOT_IMMUT_TOK",
			AudioDir:        audioDir,
			AnnotationsPath: annPath,
			BootstrapDraws:  200,
			Campaign:        campaign,
			ScheduleFactory: fastPacedScheduleFactory(2_000_000_000, "", 0, false),
			VerifiedPilot:   lock,
		})
		return runErr
	}

	cases := []struct {
		name      string
		buildLock func() VerifiedPilotLock
		cand      capture.Arm
		campaign  string
	}{
		{
			name:      "zero_value_struct_literal",
			buildLock: func() VerifiedPilotLock { return VerifiedPilotLock{} },
			cand:      capture.ArmP300,
			campaign:  "ada07",
		},
		{
			name: "forged_unsealed_struct_literal",
			buildLock: func() VerifiedPilotLock {
				return VerifiedPilotLock{
					Receipt:        validLock.Receipt,
					ArtifactDir:    validLock.ArtifactDir,
					ArtifactDigest: validLock.ArtifactDigest,
					ManifestPin:    validLock.ManifestPin,
					GraphPin:       validLock.GraphPin,
					ChosenArm:      capture.ArmP300,
					Campaign:       "ada07",
				}
			},
			cand:     capture.ArmP300,
			campaign: "ada07",
		},
		{
			name: "copied_lock_mutated_chosen_arm_to_P400_with_P400_arg",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.ChosenArm = capture.ArmP400
				return cp
			},
			cand:     capture.ArmP400,
			campaign: "ada07",
		},
		{
			name: "copied_lock_mutated_chosen_arm_to_P400_with_P300_arg",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.ChosenArm = capture.ArmP400
				return cp
			},
			cand:     capture.ArmP300,
			campaign: "ada07",
		},
		{
			name: "copied_lock_mutated_campaign_to_other_with_other_arg",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.Campaign = "other-campaign"
				return cp
			},
			cand:     capture.ArmP300,
			campaign: "other-campaign",
		},
		{
			name: "copied_lock_mutated_campaign_to_other_with_ada07_arg",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.Campaign = "other-campaign"
				return cp
			},
			cand:     capture.ArmP300,
			campaign: "ada07",
		},
		{
			name: "copied_lock_mutated_receipt_chosen_arm",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.Receipt.ChosenArm = string(capture.ArmP400)
				return cp
			},
			cand:     capture.ArmP300,
			campaign: "ada07",
		},
		{
			name: "copied_lock_mutated_artifact_digest",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.ArtifactDigest = "sha256:" + strings.Repeat("f", 64)
				return cp
			},
			cand:     capture.ArmP300,
			campaign: "ada07",
		},
		{
			name: "copied_lock_mutated_manifest_pin",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.ManifestPin = "sha256:" + strings.Repeat("a", 64)
				return cp
			},
			cand:     capture.ArmP300,
			campaign: "ada07",
		},
		{
			name: "copied_lock_mutated_artifact_dir",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.ArtifactDir = "/tmp/tampered-dir"
				return cp
			},
			cand:     capture.ArmP300,
			campaign: "ada07",
		},
		{
			name: "copied_lock_mutated_receipt_policy_pin",
			buildLock: func() VerifiedPilotLock {
				cp := validLock
				cp.Receipt.PolicyPin = "sha256:" + strings.Repeat("c", 64)
				return cp
			},
			cand:     capture.ArmP300,
			campaign: "ada07",
		},
		{
			name: "untampered_lock_rejected_on_mismatched_candidate",
			buildLock: func() VerifiedPilotLock {
				return validLock
			},
			cand:     capture.ArmP400,
			campaign: "ada07",
		},
		{
			name: "untampered_lock_rejected_on_mismatched_campaign",
			buildLock: func() VerifiedPilotLock {
				return validLock
			},
			cand:     capture.ArmP300,
			campaign: "other-campaign",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := totalHTTPReqs.Load()
			forged := tc.buildLock()
			if tc.name != "untampered_lock_rejected_on_mismatched_candidate" && tc.name != "untampered_lock_rejected_on_mismatched_campaign" {
				if forged.VerifiedChosenArm() != "" || forged.VerifiedCampaign() != "" {
					t.Fatalf("%s: tampered/unverified lock must return empty immutable accessors", tc.name)
				}
			}
			if mErr := forged.MatchesConfirm(manifest, manifestPath, tc.campaign, string(tc.cand)); mErr == nil {
				t.Fatalf("%s: MatchesConfirm unexpectedly accepted invalid/tampered lock", tc.name)
			}
			if rErr := runConfirmWithLock(&forged, tc.cand, tc.campaign); rErr == nil {
				t.Fatalf("%s: RunConfirmWithOptions unexpectedly accepted invalid/tampered lock", tc.name)
			}
			if after := totalHTTPReqs.Load(); after != before {
				t.Fatalf("%s MUST reject before ANY backend HTTP request (reqs %d -> %d)", tc.name, before, after)
			}
		})
	}

	t.Run("untampered_lock_binds_immutable_arm_and_campaign_even_if_empty_in_opts", func(t *testing.T) {
		before := totalHTTPReqs.Load()
		err := runConfirmWithLock(&validLock, "", "")
		if err == nil || !strings.Contains(err.Error(), "/health failed with status 503") {
			t.Fatalf("expected untampered lock to unlock RunConfirmWithOptions up to 503 /health probe, got err=%v", err)
		}
		if after := totalHTTPReqs.Load(); after != before+1 {
			t.Fatalf("expected exactly 1 backend /health probe after lock validation, got %d->%d", before, after)
		}
	})
}

func TestVerifyLivePilotArtifact_RowCardinalityGainAndSelectionIntegrity(t *testing.T) {
	manifestPath := testManifestPath(t)
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	var confirmCases []capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.Split == "confirm" && c.Scored {
			confirmCases = append(confirmCases, c)
		}
	}
	audioDir, annPath, _ := writeConsentedClipBundle(t, confirmCases)
	validFix := writeValidatedLivePilotLockFixture(t, manifestPath)
	validArt, err := ReadArtifactDir(validFix.artifactDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	rawRec, err := os.ReadFile(validFix.receiptPath)
	if err != nil {
		t.Fatalf("ReadFile(receipt): %v", err)
	}
	var validReceipt NodeExecReceipt
	if err := json.Unmarshal(rawRec, &validReceipt); err != nil {
		t.Fatalf("Unmarshal(receipt): %v", err)
	}

	const tok = "pilot-row-integrity-tok"
	t.Setenv("TEST_PILOT_ROWS_TOK", tok)
	var totalHTTPReqs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalHTTPReqs.Add(1)
		http.Error(w, "backend reached past row integrity gate", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	// Baseline clean artifact must pass.
	baseLock, err := VerifyLivePilotArtifact(validArt, manifest, manifestPath, "ada07", string(capture.ArmP300))
	if err != nil {
		t.Fatalf("baseline VerifyLivePilotArtifact: %v", err)
	}
	if baseLock.VerifiedChosenArm() != capture.ArmP300 {
		t.Fatalf("baseline VerifiedChosenArm=%q want P300", baseLock.VerifiedChosenArm())
	}

	cloneArt := func() ExperimentArtifact {
		cp := validArt
		cp.Rows = append([]TrialRow(nil), validArt.Rows...)
		cp.Manifest.Arms = append([]string(nil), validArt.Manifest.Arms...)
		cp.Manifest.FrozenManifest = append([]byte(nil), validArt.Manifest.FrozenManifest...)
		cp.Summary.Arms = make(map[string]ArmSummary, len(validArt.Summary.Arms))
		for k, v := range validArt.Summary.Arms {
			cp.Summary.Arms[k] = v
		}
		if validArt.Summary.Bootstrap != nil {
			bs := *validArt.Summary.Bootstrap
			bs.IndividualGainsMS = append([]float64(nil), validArt.Summary.Bootstrap.IndividualGainsMS...)
			cp.Summary.Bootstrap = &bs
		}
		if validArt.Summary.CandidateSelection != nil {
			cs := *validArt.Summary.CandidateSelection
			cs.EligibleArms = append([]string(nil), validArt.Summary.CandidateSelection.EligibleArms...)
			cp.Summary.CandidateSelection = &cs
		}
		return cp
	}

	writeMutatedReceiptAndConfirm := func(tag string, mut func(a *ExperimentArtifact)) {
		t.Helper()
		a := cloneArt()
		mut(&a)
		root := t.TempDir()
		rel := filepath.ToSlash(filepath.Join("07-pilot", tag))
		dir := filepath.Join(root, filepath.FromSlash(rel))
		if wErr := WriteArtifactDir(dir, a); wErr != nil {
			t.Fatalf("WriteArtifactDir(%s): %v", tag, wErr)
		}
		dig, dErr := ComputeArtifactDigest(dir)
		if dErr != nil {
			t.Fatalf("ComputeArtifactDigest(%s): %v", tag, dErr)
		}
		rec := validReceipt
		rec.ArtifactRelDir = rel
		rec.ArtifactDigest = dig
		rec.RowCount = len(a.Rows)
		rp := filepath.Join(dir, "receipt.json")
		rb, _ := json.MarshalIndent(rec, "", "  ")
		if wErr := os.WriteFile(rp, rb, 0o644); wErr != nil {
			t.Fatalf("WriteFile(receipt %s): %v", tag, wErr)
		}

		before := totalHTTPReqs.Load()
		_, _, runErr := RunConfirmWithOptions(ConfirmOptions{
			ManifestPath:     manifestPath,
			Control:          capture.ArmS0,
			Candidate:        capture.ArmP300,
			Seed:             7108,
			Paced:            true,
			Live:             true,
			BackendURL:       srv.URL,
			TokenEnv:         "TEST_PILOT_ROWS_TOK",
			AudioDir:         audioDir,
			AnnotationsPath:  annPath,
			BootstrapDraws:   200,
			PilotReceiptPath: rp,
			PilotArtifactDir: dir,
			Campaign:         "ada07",
			ScheduleFactory:  fastPacedScheduleFactory(2_000_000_000, "", 0, false),
		})
		if runErr == nil {
			t.Fatalf("%s: expected RunConfirmWithOptions to reject invalid pilot matrix", tag)
		}
		if after := totalHTTPReqs.Load(); after != before {
			t.Fatalf("%s MUST reject before ANY backend HTTP request (reqs %d -> %d)", tag, before, after)
		}
	}

	t.Run("duplicate_cell_within_25_rows_rejected_before_backend", func(t *testing.T) {
		var p1P300Idx, p2R300Idx = -1, -1
		for i, r := range validArt.Rows {
			if r.ClipID == "P1" && r.Arm == string(capture.ArmP300) {
				p1P300Idx = i
			}
			if r.ClipID == "P2" && r.Arm == string(capture.ArmR300) {
				p2R300Idx = i
			}
		}
		if p1P300Idx < 0 || p2R300Idx < 0 {
			t.Fatal("failed to locate P1/P300 or P2/R300 rows")
		}
		mut := func(a *ExperimentArtifact) {
			a.Rows[p2R300Idx] = a.Rows[p1P300Idx]
		}
		a := cloneArt()
		mut(&a)
		if _, err := VerifyLivePilotArtifact(a, manifest, manifestPath, "ada07", string(capture.ArmP300)); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("expected duplicate 5x5 cell error, got %v", err)
		}
		writeMutatedReceiptAndConfirm("dup-cell-25", mut)
	})

	t.Run("extra_26th_row_rejected_before_backend", func(t *testing.T) {
		mut := func(a *ExperimentArtifact) {
			a.Rows = append(a.Rows, a.Rows[0])
		}
		a := cloneArt()
		mut(&a)
		if _, err := VerifyLivePilotArtifact(a, manifest, manifestPath, "ada07", string(capture.ArmP300)); err == nil {
			t.Fatal("expected 26-row artifact to be rejected")
		}
		writeMutatedReceiptAndConfirm("extra-row-26", mut)
	})

	t.Run("unexpected_clip_id_in_25_rows_rejected_before_backend", func(t *testing.T) {
		mut := func(a *ExperimentArtifact) {
			a.Rows[0].ClipID = "H1-01"
		}
		a := cloneArt()
		mut(&a)
		if _, err := VerifyLivePilotArtifact(a, manifest, manifestPath, "ada07", string(capture.ArmP300)); err == nil {
			t.Fatal("expected unexpected confirm clip_id inside pilot rows to be rejected")
		}
		writeMutatedReceiptAndConfirm("unexpected-clip", mut)
	})

	t.Run("25_valid_rows_s0_500ms_p300_900ms_stale_positive_bootstrap_rejected_before_backend", func(t *testing.T) {
		// Exact case from @v-anth-1 dissent: 25 valid rows where S0=500ms and P300=900ms (-400ms gain),
		// even if stale summary carries positive Bootstrap.MedianGainMS=+300ms!
		mut := func(a *ExperimentArtifact) {
			for i := range a.Rows {
				switch a.Rows[i].Arm {
				case string(capture.ArmS0):
					v := 500.0
					a.Rows[i].LatencyMS = &v
				case string(capture.ArmP300):
					v := 900.0
					a.Rows[i].LatencyMS = &v
				}
			}
			// Even leave stale positive Bootstrap (+300ms) & Summary.Arms or recompute ArmSummary without fixing gain!
		}
		a := cloneArt()
		mut(&a)
		if _, err := VerifyLivePilotArtifact(a, manifest, manifestPath, "ada07", string(capture.ArmP300)); err == nil {
			t.Fatal("expected 25 valid rows with S0=500ms and P300=900ms + stale positive bootstrap to be rejected")
		}
		writeMutatedReceiptAndConfirm("s0-500-p300-900-stale-boot", mut)
	})

	t.Run("row_recomputed_winner_R300_contradicting_summary_chosen_P300_rejected_before_backend", func(t *testing.T) {
		// Make R300 faster than P300 in rows (R300=400ms -> +540ms vs P300=700ms -> +240ms),
		// with matching ArmSummary + Bootstrap for P300, while Selection/Summary falsely claim P300 won!
		mut := func(a *ExperimentArtifact) {
			armRows := make(map[string][]TrialRow)
			for i := range a.Rows {
				switch a.Rows[i].Arm {
				case string(capture.ArmR300):
					v := 400.0
					a.Rows[i].LatencyMS = &v
				case string(capture.ArmP300):
					v := 700.0
					a.Rows[i].LatencyMS = &v
				}
				armRows[a.Rows[i].Arm] = append(armRows[a.Rows[i].Arm], a.Rows[i])
			}
			s0 := SummarizeArm(string(capture.ArmS0), armRows[string(capture.ArmS0)], 0)
			a.Summary.Arms[string(capture.ArmR300)] = SummarizeArm(string(capture.ArmR300), armRows[string(capture.ArmR300)], s0.MedianCombinedBusyMS)
			a.Summary.Arms[string(capture.ArmP300)] = SummarizeArm(string(capture.ArmP300), armRows[string(capture.ArmP300)], s0.MedianCombinedBusyMS)
			var p300Pairs []ClusterPair
			for i := 0; i < 5; i++ {
				p300Pairs = append(p300Pairs, ClusterPair{
					ClipID:         armRows[string(capture.ArmS0)][i].ClipID,
					SourceCluster:  armRows[string(capture.ArmS0)][i].SourceCluster,
					ControlMS:      940,
					TreatmentMS:    700,
					ControlValid:   true,
					TreatmentValid: true,
				})
			}
			b := ClusterPairedBootstrapCI(p300Pairs, 500, 7107)
			a.Summary.Bootstrap = &b
		}
		a := cloneArt()
		mut(&a)
		if _, err := VerifyLivePilotArtifact(a, manifest, manifestPath, "ada07", string(capture.ArmP300)); err == nil || !strings.Contains(err.Error(), "contradicts row-recomputed selection") {
			t.Fatalf("expected row-recomputed selection contradiction error, got %v", err)
		}
		writeMutatedReceiptAndConfirm("wrong-winner-r300-vs-p300", mut)
	})

	t.Run("non_finite_NaN_and_Inf_latencies_rejected_directly", func(t *testing.T) {
		for _, badVal := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -10} {
			a := cloneArt()
			v := badVal
			a.Rows[len(a.Rows)-1].LatencyMS = &v
			if _, err := VerifyLivePilotArtifact(a, manifest, manifestPath, "ada07", string(capture.ArmP300)); err == nil {
				t.Fatalf("expected non-finite/negative latency %v to be rejected", badVal)
			}
		}
		aBoot := cloneArt()
		aBoot.Summary.Bootstrap.MedianGainMS = math.NaN()
		if _, err := VerifyLivePilotArtifact(aBoot, manifest, manifestPath, "ada07", string(capture.ArmP300)); err == nil {
			t.Fatal("expected NaN Bootstrap.MedianGainMS to be rejected")
		}
	})

	t.Run("contradictory_arm_summary_and_eligible_arms_rejected_before_backend", func(t *testing.T) {
		writeMutatedReceiptAndConfirm("contradictory-arm-p50", func(a *ExperimentArtifact) {
			sm := a.Summary.Arms[string(capture.ArmP300)]
			sm.P50MS = 123.0
			a.Summary.Arms[string(capture.ArmP300)] = sm
		})
		writeMutatedReceiptAndConfirm("contradictory-eligible-arms", func(a *ExperimentArtifact) {
			a.Summary.CandidateSelection.EligibleArms = []string{"P300"}
		})
		writeMutatedReceiptAndConfirm("single-field-preview-hit-count-0", func(a *ExperimentArtifact) {
			sm := a.Summary.Arms[string(capture.ArmP300)]
			sm.PreviewHitCount = 0
			a.Summary.Arms[string(capture.ArmP300)] = sm
		})
		writeMutatedReceiptAndConfirm("single-field-useful-qwen-lead-0", func(a *ExperimentArtifact) {
			sm := a.Summary.Arms[string(capture.ArmP300)]
			sm.UsefulQwenLeadMS = 0
			a.Summary.Arms[string(capture.ArmP300)] = sm
		})
		writeMutatedReceiptAndConfirm("single-field-no-progress-promotions-5", func(a *ExperimentArtifact) {
			sm := a.Summary.Arms[string(capture.ArmP300)]
			sm.NoProgressPromotions = 5
			a.Summary.Arms[string(capture.ArmP300)] = sm
		})
		writeMutatedReceiptAndConfirm("single-field-exploratory-p95-9000", func(a *ExperimentArtifact) {
			sm := a.Summary.Arms[string(capture.ArmP300)]
			sm.ExploratoryP95MS = 9000
			a.Summary.Arms[string(capture.ArmP300)] = sm
		})
		writeMutatedReceiptAndConfirm("single-field-audible-gaps-99", func(a *ExperimentArtifact) {
			sm := a.Summary.Arms[string(capture.ArmP300)]
			sm.AudibleGaps = 99
			a.Summary.Arms[string(capture.ArmP300)] = sm
		})
		writeMutatedReceiptAndConfirm("single-field-busy-ratio-2.5", func(a *ExperimentArtifact) {
			sm := a.Summary.Arms[string(capture.ArmP300)]
			sm.CombinedBusyRatioVsS0 = 2.5
			a.Summary.Arms[string(capture.ArmP300)] = sm
		})
		writeMutatedReceiptAndConfirm("single-field-bootstrap-interval-above-zero-false", func(a *ExperimentArtifact) {
			a.Summary.Bootstrap.IntervalAboveZero = false
		})
		writeMutatedReceiptAndConfirm("single-field-valid-pairs-only-interval-false", func(a *ExperimentArtifact) {
			a.Summary.Bootstrap.ValidPairsOnly.IntervalAboveZero = false
		})
		writeMutatedReceiptAndConfirm("single-field-valid-pairs-only-median-contradicts", func(a *ExperimentArtifact) {
			a.Summary.Bootstrap.ValidPairsOnly.MedianGainMS = 999
		})
	})
}
