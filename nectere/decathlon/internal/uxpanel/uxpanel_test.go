package uxpanel_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/uxpanel"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func mustSynthetic(t *testing.T, seed uint64) uxpanel.PanelInput {
	t.Helper()
	in, err := uxpanel.SyntheticReferenceFixtures(seed)
	if err != nil {
		t.Fatalf("SyntheticReferenceFixtures(%d) failed: %v", seed, err)
	}
	return in
}

func keyMap(keys []uxpanel.BlindingKey) map[string]uxpanel.BlindingKey {
	m := make(map[string]uxpanel.BlindingKey, len(keys))
	for _, k := range keys {
		m[k.PresentationID] = k
	}
	return m
}

func TestBlindPanel(t *testing.T) {
	t.Run("synthetic_reference_independent_audit", func(t *testing.T) {
		in := mustSynthetic(t, 41)
		if len(in.Pairs) != 10 {
			t.Fatalf("len(Pairs) = %d, want 10", len(in.Pairs))
		}
		if len(in.Presentations) != 12 {
			t.Fatalf("len(Presentations) = %d, want 12 (10 root + 2 mirrors)", len(in.Presentations))
		}
		if len(in.Ballots) != 36 {
			t.Fatalf("len(Ballots) = %d, want 36 (12 * 3)", len(in.Ballots))
		}
		if len(in.BehaviorReceipts) != 80 {
			t.Fatalf("len(BehaviorReceipts) = %d, want 80 (10 * 2 arms * 4 surfaces)", len(in.BehaviorReceipts))
		}

		rep, err := uxpanel.EvaluatePanel(in)
		if err != nil {
			t.Fatalf("EvaluatePanel failed: %v", err)
		}
		if err := uxpanel.VerifyReportSHA(rep); err != nil {
			t.Fatalf("VerifyReportSHA failed: %v", err)
		}
		if !rep.SyntheticOnly || rep.Recommendation != wire.HoldSynthetic {
			t.Fatalf("synthetic report must set synthetic_only=true and recommendation=%q, got %v / %q",
				wire.HoldSynthetic, rep.SyntheticOnly, rep.Recommendation)
		}

		// Independent reference check of visual counts (mirrors counted ONCE):
		// Critique (u01..u05): u01=T(auto), u02=B(auto), u03=tie(auto), u04=T(2-1 adj agreed), u05=pending(1-1-1).
		// Construction (u06..u10): u06=T(auto, behavior fail!), u07=T(auto), u08=B(auto), u09=tie(auto), u10=B(2-1 adj agreed).
		vis := rep.Visual.Overall
		if vis.RootPairCount != 10 || vis.SampleCount != 10 || vis.UniqueFamilyCount != 10 {
			t.Fatalf("mirror inflation detected: root=%d sample=%d fam=%d (want 10)", vis.RootPairCount, vis.SampleCount, vis.UniqueFamilyCount)
		}
		if vis.MirrorPairCount != 2 || vis.PrimaryBallotCount != 30 || vis.MirrorBallotCount != 6 {
			t.Fatalf("mirror/ballot counts mismatch: %+v", vis)
		}
		if vis.WinsTreatment != 4 || vis.WinsBaseline != 3 || vis.Ties != 2 || vis.PendingAdjudication != 1 || vis.Unscored != 0 {
			t.Fatalf("overall visual outcomes = (T=%d B=%d tie=%d pend=%d unsc=%d), want (4,3,2,1,0)",
				vis.WinsTreatment, vis.WinsBaseline, vis.Ties, vis.PendingAdjudication, vis.Unscored)
		}
		if vis.AutoResolvedCount != 7 || vis.AdjudicatedAgreedCount != 2 || vis.AdjudicationRequiredCnt != 3 {
			t.Fatalf("resolution counts mismatch: %+v", vis)
		}
		if vis.TreatmentWinRateBP == nil || *vis.TreatmentWinRateBP != 4444 { // floor(4*10000/9)
			t.Fatalf("treatment_win_rate_bp = %v, want 4444", vis.TreatmentWinRateBP)
		}

		// Critique vs construction separation.
		crit := rep.Visual.ByTrack[uxpanel.TrackCritique]
		if crit.RootPairCount != 5 || crit.WinsTreatment != 2 || crit.WinsBaseline != 1 || crit.Ties != 1 || crit.PendingAdjudication != 1 {
			t.Fatalf("critique visual mismatch: %+v", crit)
		}
		cons := rep.Visual.ByTrack[uxpanel.TrackConstruction]
		if cons.RootPairCount != 5 || cons.WinsTreatment != 2 || cons.WinsBaseline != 2 || cons.Ties != 1 || cons.PendingAdjudication != 0 {
			t.Fatalf("construction visual mismatch: %+v", cons)
		}

		// Position check summary (20% = 2000 bp, 100% consistent in reference set).
		pos := rep.Visual.PositionCheck
		if pos.MirrorPairCount != 2 || pos.ActualMirrorBP != 2000 || !pos.MeetsConfiguredRate {
			t.Fatalf("position check rate mismatch: %+v", pos)
		}
		if pos.ConsistentMirrorPairs != 2 || pos.InconsistentMirrorPairs != 0 || *pos.PairConsistencyBP != 10000 {
			t.Fatalf("position check consistency mismatch: %+v", pos)
		}
		if pos.MatchedJudgeChecks != 6 || pos.ConsistentJudgeChecks != 6 || *pos.JudgeConsistencyBP != 10000 {
			t.Fatalf("within-judge position check mismatch: %+v", pos)
		}

		// Behavior receipts remain strictly separate from visual ballot tallies.
		beh := rep.Behavior.Overall
		if beh.MergedIntoVisualBP {
			t.Fatal("behavior must never be merged into visual scores")
		}
		if beh.ReceiptCount != 80 || beh.TreatmentPass != 9 || beh.TreatmentFail != 1 || beh.BaselinePass != 10 || beh.DiscrepantWithVis != 1 {
			t.Fatalf("behavior summary mismatch: %+v", beh)
		}
		if rep.Behavior.ByTrack[uxpanel.TrackCritique].TreatmentFail != 0 || rep.Behavior.ByTrack[uxpanel.TrackConstruction].TreatmentFail != 1 {
			t.Fatalf("behavior track separation mismatch: crit=%+v cons=%+v",
				rep.Behavior.ByTrack[uxpanel.TrackCritique], rep.Behavior.ByTrack[uxpanel.TrackConstruction])
		}
	})

	t.Run("mirrors_counted_once_invariance", func(t *testing.T) {
		withMirrors := mustSynthetic(t, 41)
		repWith, err := uxpanel.EvaluatePanel(withMirrors)
		if err != nil {
			t.Fatalf("with mirrors: %v", err)
		}

		// Strip mirror presentations, keys, and ballots (keep mirror rate 0 for rate check).
		km := keyMap(withMirrors.Keys)
		noMir := withMirrors
		noMir.Config.MirrorRateBP = 0
		noMir.Presentations = nil
		noMir.Keys = nil
		noMir.Ballots = nil
		for _, k := range withMirrors.Keys {
			if !k.IsMirror {
				noMir.Keys = append(noMir.Keys, k)
			}
		}
		for _, p := range withMirrors.Presentations {
			if !km[p.PresentationID].IsMirror {
				noMir.Presentations = append(noMir.Presentations, p)
			}
		}
		for _, b := range withMirrors.Ballots {
			if !km[b.PresentationID].IsMirror {
				noMir.Ballots = append(noMir.Ballots, b)
			}
		}
		repWithout, err := uxpanel.EvaluatePanel(noMir)
		if err != nil {
			t.Fatalf("without mirrors: %v", err)
		}

		if repWith.Visual.Overall.SampleCount != repWithout.Visual.Overall.SampleCount ||
			repWith.Visual.Overall.WinsTreatment != repWithout.Visual.Overall.WinsTreatment ||
			repWith.Visual.Overall.WinsBaseline != repWithout.Visual.Overall.WinsBaseline ||
			repWith.Visual.Overall.Ties != repWithout.Visual.Overall.Ties ||
			repWith.Visual.Overall.PendingAdjudication != repWithout.Visual.Overall.PendingAdjudication {
			t.Fatalf("consistent mirrors changed sample/outcome tallies: with=%+v without=%+v",
				repWith.Visual.Overall, repWithout.Visual.Overall)
		}
		if repWith.Visual.Overall.MirrorPairCount != 2 || repWithout.Visual.Overall.MirrorPairCount != 0 {
			t.Fatalf("expected mirror counts 2 vs 0, got %d vs %d",
				repWith.Visual.Overall.MirrorPairCount, repWithout.Visual.Overall.MirrorPairCount)
		}
	})

	t.Run("mirror_rate_ceiling_for_small_n", func(t *testing.T) {
		in := mustSynthetic(t, 41)
		sched, err := uxpanel.BuildBlindedSchedule(in.Pairs[:4], uxpanel.DefaultConfig(99))
		if err != nil {
			t.Fatalf("BuildBlindedSchedule(4) failed: %v", err)
		}
		// ceil(4 * 2000 / 10000) = 1 (25% >= 20%).
		if sched.RootPairCount != 4 || sched.MirrorPairCount != 1 || sched.ActualMirrorBP != 2500 {
			t.Fatalf("unexpected mirror count for N=4: %+v", sched)
		}
	})

	t.Run("input_order_invariance", func(t *testing.T) {
		base := mustSynthetic(t, 41)
		repA, err := uxpanel.EvaluatePanel(base)
		if err != nil {
			t.Fatalf("base: %v", err)
		}
		rawA, err := wire.CanonicalMarshal(repA)
		if err != nil {
			t.Fatalf("marshal base: %v", err)
		}

		shuf := base
		shuf.Pairs = slices.Clone(base.Pairs)
		shuf.Presentations = slices.Clone(base.Presentations)
		shuf.Keys = slices.Clone(base.Keys)
		shuf.Ballots = slices.Clone(base.Ballots)
		shuf.Adjudications = slices.Clone(base.Adjudications)
		shuf.BehaviorReceipts = slices.Clone(base.BehaviorReceipts)
		rng := rand.New(rand.NewPCG(7, 13))
		rng.Shuffle(len(shuf.Pairs), func(i, j int) { shuf.Pairs[i], shuf.Pairs[j] = shuf.Pairs[j], shuf.Pairs[i] })
		rng.Shuffle(len(shuf.Presentations), func(i, j int) {
			shuf.Presentations[i], shuf.Presentations[j] = shuf.Presentations[j], shuf.Presentations[i]
		})
		rng.Shuffle(len(shuf.Keys), func(i, j int) { shuf.Keys[i], shuf.Keys[j] = shuf.Keys[j], shuf.Keys[i] })
		rng.Shuffle(len(shuf.Ballots), func(i, j int) { shuf.Ballots[i], shuf.Ballots[j] = shuf.Ballots[j], shuf.Ballots[i] })
		rng.Shuffle(len(shuf.Adjudications), func(i, j int) {
			shuf.Adjudications[i], shuf.Adjudications[j] = shuf.Adjudications[j], shuf.Adjudications[i]
		})
		rng.Shuffle(len(shuf.BehaviorReceipts), func(i, j int) {
			shuf.BehaviorReceipts[i], shuf.BehaviorReceipts[j] = shuf.BehaviorReceipts[j], shuf.BehaviorReceipts[i]
		})

		repB, err := uxpanel.EvaluatePanel(shuf)
		if err != nil {
			t.Fatalf("shuffled: %v", err)
		}
		rawB, err := wire.CanonicalMarshal(repB)
		if err != nil {
			t.Fatalf("marshal shuffled: %v", err)
		}
		if repA.ReportSHA != repB.ReportSHA || !bytes.Equal(rawA, rawB) {
			t.Fatalf("shuffled input changed canonical report bytes/SHA: %s != %s", repA.ReportSHA, repB.ReportSHA)
		}
	})

	t.Run("mirror_flip_requires_adjudication", func(t *testing.T) {
		in := mustSynthetic(t, 41)
		km := keyMap(in.Keys)
		// Find a mirror whose pair is unanimous (not u04/u05/u10).
		pairByKey := make(map[string]uxpanel.PairSpec, len(in.Pairs))
		for _, p := range in.Pairs {
			pairByKey[p.PairKey] = p
		}
		var targetMir uxpanel.BlindingKey
		for _, k := range in.Keys {
			if k.IsMirror && pairByKey[k.PairKey].CaseID != "u04" && pairByKey[k.PairKey].CaseID != "u05" && pairByKey[k.PairKey].CaseID != "u10" {
				targetMir = k
				break
			}
		}
		if targetMir.PresentationID == "" {
			t.Fatal("no unanimous mirror found for test")
		}
		// Flip all mirror ballots so every judge repeats the same raw slot label (position bias).
		primBallotByJudge := make(map[string]string)
		for _, b := range in.Ballots {
			if b.PresentationID == targetMir.MirrorOfPresentationID {
				primBallotByJudge[b.JudgeID] = b.Choice
			}
		}
		in.Ballots = slices.Clone(in.Ballots)
		flipped := false
		for i, b := range in.Ballots {
			if b.PresentationID == targetMir.PresentationID {
				raw := primBallotByJudge[b.JudgeID]
				if raw == uxpanel.ChoiceTie {
					raw = uxpanel.LabelSlotA
				}
				in.Ballots[i].Choice = raw
				flipped = true
			}
		}
		if !flipped {
			t.Fatal("failed to flip mirror ballots")
		}
		_ = km

		rep, err := uxpanel.EvaluatePanel(in)
		if err != nil {
			t.Fatalf("EvaluatePanel with mirror flip failed: %v", err)
		}
		if rep.Visual.PositionCheck.InconsistentMirrorPairs < 1 || rep.Visual.PositionCheck.InconsistentJudgeChecks < 3 {
			t.Fatalf("expected mirror inconsistency recorded, got %+v", rep.Visual.PositionCheck)
		}
		found := false
		for _, pr := range rep.Visual.Pairs {
			if pr.PairKey == targetMir.PairKey {
				found = true
				if !pr.AdjudicationRequired || !pr.MirrorInconsistent || pr.Adjudication != wire.AdjudicationHold || pr.FinalOutcome != uxpanel.OutcomePending || pr.Reason != uxpanel.ReasonMirrorInconsistency {
					t.Fatalf("flipped mirror must hold for adjudication, got %+v", pr)
				}
			}
		}
		if !found {
			t.Fatal("target pair not found in report")
		}
	})

	t.Run("invalid_mirror_mapping_and_swap_rejected", func(t *testing.T) {
		in := mustSynthetic(t, 41)
		// Corrupt a mirror key so SlotA == primary.SlotA (not reversed).
		badMap := in
		badMap.Keys = slices.Clone(in.Keys)
		for i, k := range badMap.Keys {
			if k.IsMirror {
				badMap.Keys[i].SlotA, badMap.Keys[i].SlotB = k.SlotB, k.SlotA
				break
			}
		}
		if _, err := uxpanel.EvaluatePanel(badMap); !errors.Is(err, uxpanel.ErrInvalidMirror) {
			t.Fatalf("unreversed mirror key must return ErrInvalidMirror, got %v", err)
		}

		// Corrupt a mirror presentation so SideA/SideB captures aren't swapped.
		badCap := in
		badCap.Presentations = slices.Clone(in.Presentations)
		km := keyMap(in.Keys)
		for i, p := range badCap.Presentations {
			if km[p.PresentationID].IsMirror {
				badCap.Presentations[i].SideA.Captures, badCap.Presentations[i].SideB.Captures = p.SideB.Captures, p.SideA.Captures
				break
			}
		}
		if _, err := uxpanel.EvaluatePanel(badCap); !errors.Is(err, uxpanel.ErrInvalidMirror) {
			t.Fatalf("unswapped mirror captures must return ErrInvalidMirror, got %v", err)
		}
	})

	t.Run("label_leakage_and_upload_uri_detection", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(*uxpanel.PanelInput)
		}{
			{"arm_id_in_prompt", func(in *uxpanel.PanelInput) { in.Presentations[0].Prompt += " (arm_alpha)" }},
			{"forbidden_marker", func(in *uxpanel.PanelInput) { in.Presentations[0].Notes = "shows treatment" }},
			{"wrong_side_label", func(in *uxpanel.PanelInput) { in.Presentations[0].SideA.Label = "A-new" }},
			{"canary_in_metadata", func(in *uxpanel.PanelInput) {
				in.Presentations[0].SideA.Captures[0].Metadata["tag"] = "canary_secret_cohort_99"
			}},
			{"upload_https_uri", func(in *uxpanel.PanelInput) {
				in.Presentations[0].SideA.Captures[0].CaptureRef = "https://example.invalid/shot.png"
			}},
			{"related_mirror_id_leak", func(in *uxpanel.PanelInput) {
				km := keyMap(in.Keys)
				for i, p := range in.Presentations {
					if k := km[p.PresentationID]; k.IsMirror {
						in.Presentations[i].Notes = "paired with " + k.MirrorOfPresentationID
						return
					}
				}
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				in := mustSynthetic(t, 41)
				tc.mutate(&in)
				_, err := uxpanel.EvaluatePanel(in)
				if err == nil {
					t.Fatalf("case %s should have been rejected", tc.name)
				}
				if !errors.Is(err, uxpanel.ErrLabelLeakage) && !errors.Is(err, uxpanel.ErrUploadForbidden) {
					t.Fatalf("case %s unexpected error: %v", tc.name, err)
				}
			})
		}
	})

	t.Run("strict_separation_ballot_vs_behavior_receipt", func(t *testing.T) {
		in := mustSynthetic(t, 41)
		proofRaw, err := wire.CanonicalMarshal(in.BehaviorReceipts[0].Proof)
		if err != nil {
			t.Fatalf("marshal proof: %v", err)
		}
		if _, err := uxpanel.DecodeVisualBallotStrict(proofRaw); !errors.Is(err, uxpanel.ErrKindSeparation) {
			t.Fatalf("wire.Proof decoded as visual ballot must return ErrKindSeparation, got %v", err)
		}
		behRaw, err := wire.CanonicalMarshal(in.BehaviorReceipts[0])
		if err != nil {
			t.Fatalf("marshal behavior receipt: %v", err)
		}
		if _, err := uxpanel.DecodeVisualBallotStrict(behRaw); !errors.Is(err, uxpanel.ErrKindSeparation) {
			t.Fatalf("BehaviorReceipt decoded as visual ballot must return ErrKindSeparation, got %v", err)
		}
		balRaw, err := wire.CanonicalMarshal(in.Ballots[0])
		if err != nil {
			t.Fatalf("marshal ballot: %v", err)
		}
		if _, err := uxpanel.DecodeBehaviorReceiptStrict(balRaw); !errors.Is(err, uxpanel.ErrKindSeparation) {
			t.Fatalf("Ballot decoded as behavior receipt must return ErrKindSeparation, got %v", err)
		}

		// Tool source_kind on visual ballot rejected.
		badBal := in
		badBal.Ballots = slices.Clone(in.Ballots)
		badBal.Ballots[0].SourceKind = wire.ProofSourceTool
		if _, err := uxpanel.EvaluatePanel(badBal); !errors.Is(err, uxpanel.ErrKindSeparation) {
			t.Fatalf("tool source_kind ballot must return ErrKindSeparation, got %v", err)
		}

		// Human source_kind on behavior receipt rejected.
		badRec := in
		badRec.BehaviorReceipts = slices.Clone(in.BehaviorReceipts)
		badRec.BehaviorReceipts[0].Proof.SourceKind = wire.ProofSourceHuman
		if _, err := uxpanel.EvaluatePanel(badRec); !errors.Is(err, uxpanel.ErrKindSeparation) {
			t.Fatalf("human source_kind behavior receipt must return ErrKindSeparation, got %v", err)
		}

		// Non-browser action on behavior receipt rejected by toolproof.
		badAct := in
		badAct.BehaviorReceipts = slices.Clone(in.BehaviorReceipts)
		badAct.BehaviorReceipts[0].Proof.Action = "shell_exec"
		if _, err := uxpanel.EvaluatePanel(badAct); !errors.Is(err, uxpanel.ErrInvalidBehaviorReceipt) {
			t.Fatalf("disallowed behavior action must return ErrInvalidBehaviorReceipt, got %v", err)
		}
	})

	t.Run("adjudication_sod_split_and_quorum", func(t *testing.T) {
		// 1 adjudicator on disputed u04 stays pending_adjudication.
		oneAdj := mustSynthetic(t, 41)
		oneAdj.Adjudications = slices.DeleteFunc(slices.Clone(oneAdj.Adjudications), func(v uxpanel.AdjudicationVote) bool {
			return v.VoteID == "adj_u04_2"
		})
		rep1, err := uxpanel.EvaluatePanel(oneAdj)
		if err != nil {
			t.Fatalf("oneAdj: %v", err)
		}
		if rep1.Visual.Overall.PendingAdjudication != 2 {
			t.Fatalf("expected 2 pending adjudications (u04 + u05), got %d", rep1.Visual.Overall.PendingAdjudication)
		}

		// Disagreement between adjudicators stays held (ReasonAdjudicatorSplit).
		splitAdj := mustSynthetic(t, 41)
		splitAdj.Adjudications = slices.Clone(splitAdj.Adjudications)
		for i, v := range splitAdj.Adjudications {
			if v.VoteID == "adj_u04_2" {
				splitAdj.Adjudications[i].Decision = uxpanel.RoleBaseline
			}
		}
		repS, err := uxpanel.EvaluatePanel(splitAdj)
		if err != nil {
			t.Fatalf("splitAdj: %v", err)
		}
		if repS.Visual.Overall.PendingAdjudication != 2 {
			t.Fatalf("adjudicator split must stay held, got pending=%d", repS.Visual.Overall.PendingAdjudication)
		}

		// Adjudicator who was also a panelist violates SoD.
		sod := mustSynthetic(t, 41)
		sod.Adjudications = slices.Clone(sod.Adjudications)
		sod.Adjudications[0].AdjudicatorID = "panelist_01"
		if _, err := uxpanel.EvaluatePanel(sod); !errors.Is(err, uxpanel.ErrAdjudicatorConflict) {
			t.Fatalf("panelist serving as adjudicator must return ErrAdjudicatorConflict, got %v", err)
		}
	})

	t.Run("surface_requirements_and_incomplete_ballots_and_masquerade", func(t *testing.T) {
		// Wrong viewport dimension rejected.
		badVP := mustSynthetic(t, 41)
		badVP.Pairs[0].TreatmentCaptures[0].Width = 1280
		if _, err := uxpanel.EvaluatePanel(badVP); !errors.Is(err, uxpanel.ErrIncompleteSurfaces) {
			t.Fatalf("wrong desktop width must return ErrIncompleteSurfaces, got %v", err)
		}

		// Missing reviewed surface in ballot rejected.
		badSurf := mustSynthetic(t, 41)
		badSurf.Ballots = slices.Clone(badSurf.Ballots)
		badSurf.Ballots[0].ReviewedSurfaces = []string{uxpanel.SurfaceDesktop, uxpanel.SurfaceMobile, uxpanel.SurfaceKeyboard}
		if _, err := uxpanel.EvaluatePanel(badSurf); !errors.Is(err, uxpanel.ErrIncompleteSurfaces) {
			t.Fatalf("ballot missing zoom_200 must return ErrIncompleteSurfaces, got %v", err)
		}

		// Extra (4th) ballot on same presentation rejected (anti-stuffing).
		stuff := mustSynthetic(t, 41)
		extra := stuff.Ballots[0]
		extra.BallotID = "bal_extra_stuff"
		extra.JudgeID = "panelist_04"
		stuff.Ballots = append(slices.Clone(stuff.Ballots), extra)
		if _, err := uxpanel.EvaluatePanel(stuff); !errors.Is(err, uxpanel.ErrInvalidBallot) {
			t.Fatalf("4th ballot must return ErrInvalidBallot, got %v", err)
		}

		// Track mismatch between ballot and presentation rejected.
		badTr := mustSynthetic(t, 41)
		badTr.Ballots = slices.Clone(badTr.Ballots)
		if badTr.Ballots[0].TaskTrack == uxpanel.TrackCritique {
			badTr.Ballots[0].TaskTrack = uxpanel.TrackConstruction
		} else {
			badTr.Ballots[0].TaskTrack = uxpanel.TrackCritique
		}
		if _, err := uxpanel.EvaluatePanel(badTr); !errors.Is(err, uxpanel.ErrTrackMismatch) {
			t.Fatalf("track mismatch must return ErrTrackMismatch, got %v", err)
		}

		// Synthetic fixture masquerade on ballot rejected.
		masq := mustSynthetic(t, 41)
		masq.Ballots = slices.Clone(masq.Ballots)
		masq.Ballots[0].Origin = wire.OriginControlled
		if _, err := uxpanel.EvaluatePanel(masq); !errors.Is(err, uxpanel.ErrSyntheticMasquerade) {
			t.Fatalf("synthetic masquerade must return ErrSyntheticMasquerade, got %v", err)
		}

		// Dropping one behavior receipt yields unscored for that arm (fail-closed, never silent pass).
		dropBeh := mustSynthetic(t, 41)
		dropBeh.BehaviorReceipts = slices.Clone(dropBeh.BehaviorReceipts[1:])
		repDB, err := uxpanel.EvaluatePanel(dropBeh)
		if err != nil {
			t.Fatalf("dropBeh: %v", err)
		}
		if repDB.Behavior.Overall.TreatmentUnscored+repDB.Behavior.Overall.BaselineUnscored != 1 {
			t.Fatalf("missing behavior surface must yield 1 unscored arm, got %+v", repDB.Behavior.Overall)
		}

		// ProofStatusUnknown behavior receipt holds unscored; paired with fail yields fail (fail-first).
		unkBeh := mustSynthetic(t, 41)
		unkBeh.BehaviorReceipts = slices.Clone(unkBeh.BehaviorReceipts)
		unkBeh.BehaviorReceipts[0].Proof.Status = wire.ProofStatusUnknown
		repUB, err := uxpanel.EvaluatePanel(unkBeh)
		if err != nil {
			t.Fatalf("unkBeh: %v", err)
		}
		if repUB.Behavior.Overall.TreatmentUnscored != 1 {
			t.Fatalf("unknown behavior receipt must yield 1 unscored treatment arm, got %+v", repUB.Behavior.Overall)
		}
		unkBeh.BehaviorReceipts[1].Proof.Status = wire.ProofStatusFail // same (u01, treatment) arm, second surface
		repUF, err := uxpanel.EvaluatePanel(unkBeh)
		if err != nil {
			t.Fatalf("unkBeh fail-first: %v", err)
		}
		if repUF.Behavior.Overall.TreatmentUnscored != 0 || repUF.Behavior.Overall.TreatmentFail != 2 {
			t.Fatalf("fail-first precedence violated on behavior arm: %+v", repUF.Behavior.Overall)
		}

		// Incomplete primary ballots (2 of 3) hold unscored rather than coercing to win/tie.
		incPrim := mustSynthetic(t, 41)
		km := keyMap(incPrim.Keys)
		incPrim.Ballots = slices.DeleteFunc(slices.Clone(incPrim.Ballots), func(b uxpanel.Ballot) bool {
			return !km[b.PresentationID].IsMirror && b.JudgeID == "panelist_03" && km[b.PresentationID].PairKey == incPrim.Pairs[0].PairKey
		})
		repIP, err := uxpanel.EvaluatePanel(incPrim)
		if err != nil {
			t.Fatalf("incPrim: %v", err)
		}
		if repIP.Visual.Overall.Unscored != 1 {
			t.Fatalf("incomplete primary ballots must yield 1 unscored pair, got %+v", repIP.Visual.Overall)
		}

		// Incomplete mirror ballots (2 of 3) hold unscored.
		incMir := mustSynthetic(t, 41)
		var mirPK string
		for _, k := range incMir.Keys {
			if k.IsMirror {
				mirPK = k.PairKey
				break
			}
		}
		incMir.Ballots = slices.DeleteFunc(slices.Clone(incMir.Ballots), func(b uxpanel.Ballot) bool {
			return km[b.PresentationID].IsMirror && km[b.PresentationID].PairKey == mirPK && b.JudgeID == "panelist_03"
		})
		repIM, err := uxpanel.EvaluatePanel(incMir)
		if err != nil {
			t.Fatalf("incMir: %v", err)
		}
		if repIM.Visual.Overall.Unscored != 1 {
			t.Fatalf("incomplete mirror ballots must yield 1 unscored pair, got %+v", repIM.Visual.Overall)
		}

		// Duplicate judge, excluded judge, mixed protocol, and prompt leakage at schedule time rejected.
		dupJ := mustSynthetic(t, 41)
		dupJ.Ballots = slices.Clone(dupJ.Ballots)
		targetPres := dupJ.Ballots[0].PresentationID
		for i := 1; i < len(dupJ.Ballots); i++ {
			if dupJ.Ballots[i].PresentationID == targetPres {
				dupJ.Ballots[i].JudgeID = dupJ.Ballots[0].JudgeID
				break
			}
		}
		if _, err := uxpanel.EvaluatePanel(dupJ); !errors.Is(err, uxpanel.ErrDuplicateJudge) {
			t.Fatalf("duplicate judge must return ErrDuplicateJudge, got %v", err)
		}

		exclJ := mustSynthetic(t, 41)
		exclJ.Ballots = slices.Clone(exclJ.Ballots)
		exclJ.Ballots[0].JudgeID = "author_excluded_01"
		if _, err := uxpanel.EvaluatePanel(exclJ); !errors.Is(err, uxpanel.ErrJudgeConflict) {
			t.Fatalf("excluded judge must return ErrJudgeConflict, got %v", err)
		}

		mixP := mustSynthetic(t, 41)
		mixP.Pairs = slices.Clone(mixP.Pairs)
		mixP.Pairs[0].ProtocolSHA = wire.DigestBytes([]byte("other-protocol"))
		if _, err := uxpanel.EvaluatePanel(mixP); !errors.Is(err, uxpanel.ErrMixedProtocol) {
			t.Fatalf("mixed protocol must return ErrMixedProtocol, got %v", err)
		}

		leakySched := mustSynthetic(t, 41)
		leakyPairs := slices.Clone(leakySched.Pairs)
		leakyPairs[0].Prompt += " from arm_beta"
		if _, err := uxpanel.BuildBlindedSchedule(leakyPairs, uxpanel.DefaultConfig(41)); !errors.Is(err, uxpanel.ErrLabelLeakage) {
			t.Fatalf("BuildBlindedSchedule must block leaky prompt before disclosure, got %v", err)
		}

		// VerifyReportSHA detects tampered report counts.
		repOK, err := uxpanel.EvaluatePanel(mustSynthetic(t, 41))
		if err != nil {
			t.Fatalf("repOK: %v", err)
		}
		repOK.Visual.Overall.WinsTreatment++
		if err := uxpanel.VerifyReportSHA(repOK); err == nil {
			t.Fatal("VerifyReportSHA must reject tampered report")
		}
	})

	t.Run("strict_json_roundtrip_and_hygiene", func(t *testing.T) {
		in := mustSynthetic(t, 41)
		raw, err := wire.CanonicalMarshal(in.Ballots[0])
		if err != nil {
			t.Fatalf("marshal ballot: %v", err)
		}
		dec, err := uxpanel.DecodeVisualBallotStrict(raw)
		if err != nil || dec.BallotID != in.Ballots[0].BallotID {
			t.Fatalf("roundtrip ballot failed: %+v err=%v", dec, err)
		}
		// Duplicate key rejected by strict codec.
		dup := json.RawMessage(`{"kind":"` + uxpanel.KindVisualBallot + `","kind":"` + uxpanel.KindVisualBallot + `"}`)
		if _, err := uxpanel.DecodeVisualBallotStrict(dup); err == nil {
			t.Fatal("duplicate JSON key must be rejected")
		}

		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatalf("readdir: %v", err)
		}
		fset := token.NewFileSet()
		forbidden := []string{"goo" + "gle", "open" + "ai", "anthro" + "pic", "/usr/local/" + "goo" + "gle"}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") {
				continue
			}
			b, err := os.ReadFile(filepath.Clean(name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			low := strings.ToLower(string(b))
			for _, bad := range forbidden {
				if strings.Contains(low, bad) {
					t.Fatalf("file %s contains forbidden token %q", name, bad)
				}
			}
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			fAST, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, imp := range fAST.Imports {
				ip := strings.Trim(imp.Path.Value, `"`)
				if strings.HasPrefix(ip, "net") || ip == "os/exec" || ip == "os" || ip == "net/http" {
					t.Fatalf("prod file %s has disallowed import %q", name, ip)
				}
			}
			for _, decl := range fAST.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Fatalf("prod file %s defines forbidden init()", name)
				}
			}
			ast.Inspect(fAST, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && (id.Name == "float32" || id.Name == "float64") {
					t.Fatalf("prod file %s uses forbidden float type %s", name, id.Name)
				}
				return true
			})
		}
	})
}
