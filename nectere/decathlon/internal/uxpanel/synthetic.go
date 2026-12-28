package uxpanel

import (
	"fmt"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// SyntheticReferenceFixtures constructs a deterministic, offline-only synthetic
// reference dataset covering 10 root pairs (5 critique + 5 construction), 3
// blinded ballots per presentation, 20% reversed A/B mirrors (2 mirrors, 12
// presentations, 36 ballots total), all 4 required inspection surfaces
// (desktop 1440x900, mobile 390x844, keyboard, 200% zoom), unanimous wins,
// ties, consistent mirror checks, a resolved 2-1 disagreement (2 independent
// adjudicators), an unresolved 1-1-1 disagreement (held), and separate pinned
// browser behavior receipts (including one pair where the visual winner fails
// a behavior receipt to verify zero cross-contamination).
//
// Zero external uploads, zero network traffic, zero real provider names.
func SyntheticReferenceFixtures(seed uint64) (PanelInput, error) {
	cfg := DefaultConfig(seed)
	protocolSHA := wire.DigestBytes([]byte("decathlon/uxpanel/synthetic-protocol/v1"))
	toolchainSHA := wire.DigestBytes([]byte("decathlon/uxpanel/synthetic-browser-toolchain/v1"))

	type rowDef struct {
		idx       int
		track     string
		prompt    string
		unblinded [3]string // desired unblinded choices for judges 1..3
		adjud     []string  // optional independent adjudicator decisions
		failTreat string    // optional surface where treatment browser receipt fails
	}

	defs := []rowDef{
		// 5 critique pairs:
		{1, TrackCritique, "Compare layout critique clarity across all four viewports.", [3]string{RoleTreatment, RoleTreatment, RoleTreatment}, nil, ""},
		{2, TrackCritique, "Compare contrast audit precision across all four viewports.", [3]string{RoleBaseline, RoleBaseline, RoleBaseline}, nil, ""},
		{3, TrackCritique, "Compare focus-order critique completeness across all four viewports.", [3]string{ChoiceTie, ChoiceTie, ChoiceTie}, nil, ""},
		{4, TrackCritique, "Compare mobile overflow diagnosis across all four viewports.", [3]string{RoleTreatment, RoleTreatment, RoleBaseline}, []string{RoleTreatment, RoleTreatment}, ""},
		{5, TrackCritique, "Compare zoom reflow critique accuracy across all four viewports.", [3]string{RoleTreatment, RoleBaseline, ChoiceTie}, nil, ""},
		// 5 construction pairs:
		{6, TrackConstruction, "Compare constructed settings panel usability across all four viewports.", [3]string{RoleTreatment, RoleTreatment, RoleTreatment}, nil, SurfaceKeyboard},
		{7, TrackConstruction, "Compare constructed filter drawer clarity across all four viewports.", [3]string{RoleTreatment, RoleTreatment, RoleTreatment}, nil, ""},
		{8, TrackConstruction, "Compare constructed status table legibility across all four viewports.", [3]string{RoleBaseline, RoleBaseline, RoleBaseline}, nil, ""},
		{9, TrackConstruction, "Compare constructed dialog keyboard ergonomics across all four viewports.", [3]string{ChoiceTie, ChoiceTie, ChoiceTie}, nil, ""},
		{10, TrackConstruction, "Compare constructed summary card hierarchy across all four viewports.", [3]string{RoleBaseline, RoleBaseline, RoleTreatment}, []string{RoleBaseline, RoleBaseline}, ""},
	}

	pairs := make([]PairSpec, 0, len(defs))
	defByPairKey := make(map[string]rowDef, len(defs))
	for _, d := range defs {
		caseID := fmt.Sprintf("u%02d", d.idx)
		famID := fmt.Sprintf("fam_u%02d", d.idx)
		inputSHA := wire.DigestBytes([]byte(fmt.Sprintf("decathlon/uxpanel/input/v1/%s", caseID)))
		pk, err := wire.ComputePairKey(wire.PairKeyInput{
			ProtocolSHA: protocolSHA,
			FamilyID:    famID,
			VariantID:   caseID,
			Condition:   wire.ConditionBase,
			PacketSHA:   inputSHA,
			Replicate:   1,
		})
		if err != nil {
			return PanelInput{}, err
		}
		slotT, err := wire.ComputeSlotID(wire.SlotKeyInput{PairKey: pk, ArmID: "arm_alpha", Stage: wire.StagePrimary})
		if err != nil {
			return PanelInput{}, err
		}
		slotB, err := wire.ComputeSlotID(wire.SlotKeyInput{PairKey: pk, ArmID: "arm_beta", Stage: wire.StagePrimary})
		if err != nil {
			return PanelInput{}, err
		}
		pairs = append(pairs, PairSpec{
			ProtocolSHA:       protocolSHA,
			PairKey:           pk,
			CaseID:            caseID,
			FamilyID:          famID,
			TaskTrack:         d.track,
			Origin:            wire.OriginFixture,
			TreatmentArm:      "arm_alpha",
			BaselineArm:       "arm_beta",
			SlotIDTreatment:   slotT,
			SlotIDBaseline:    slotB,
			CaseInputSHA:      inputSHA,
			Prompt:            d.prompt,
			TreatmentCaptures: syntheticCaptures(caseID, "alpha"),
			BaselineCaptures:  syntheticCaptures(caseID, "beta"),
			ExcludedJudges:    []string{"author_excluded_01"},
			ExtraCanaries:     []string{"canary_secret_cohort_99"},
		})
		defByPairKey[pk] = d
	}

	sched, err := BuildBlindedSchedule(pairs, cfg)
	if err != nil {
		return PanelInput{}, err
	}

	judges := [3]string{"panelist_01", "panelist_02", "panelist_03"}
	adjudicators := []string{"adjudicator_01", "adjudicator_02"}
	ballots := make([]Ballot, 0, len(sched.Keys)*3)
	firstBallotByPair := make(map[string]string, len(pairs))
	keyByPres := make(map[string]BlindingKey, len(sched.Keys))
	for _, k := range sched.Keys {
		keyByPres[k.PresentationID] = k
	}

	for _, pres := range sched.Presentations {
		k := keyByPres[pres.PresentationID]
		d := defByPairKey[k.PairKey]
		for ji, judgeID := range judges {
			choice := encodeChoiceForKey(d.unblinded[ji], k)
			bid := fmt.Sprintf("bal_%s_%d", pres.PresentationID[len("pres_"):], ji+1)
			ballots = append(ballots, Ballot{
				Kind:             KindVisualBallot,
				BallotID:         bid,
				PresentationID:   pres.PresentationID,
				JudgeID:          judgeID,
				TaskTrack:        pres.TaskTrack,
				SourceKind:       wire.ProofSourceFixture,
				Origin:           wire.OriginFixture,
				Choice:           choice,
				ReviewedSurfaces: RequiredSurfaces(),
				Rationale:        "Reviewed all four required surfaces; recorded blinded preference.",
				TimestampNS:      SyntheticTimestampNS + int64(ji),
			})
			if !k.IsMirror && firstBallotByPair[k.PairKey] == "" {
				firstBallotByPair[k.PairKey] = bid
			}
		}
	}

	adjudications := make([]AdjudicationVote, 0)
	for _, p := range pairs {
		d := defByPairKey[p.PairKey]
		for ai, dec := range d.adjud {
			adjudications = append(adjudications, AdjudicationVote{
				Kind:          KindAdjudicationVote,
				VoteID:        fmt.Sprintf("adj_%s_%d", p.CaseID, ai+1),
				PairKey:       p.PairKey,
				TaskTrack:     p.TaskTrack,
				AdjudicatorID: adjudicators[ai],
				SourceKind:    wire.ProofSourceFixture,
				Origin:        wire.OriginFixture,
				Decision:      dec,
				EvidenceRefs:  []string{firstBallotByPair[p.PairKey]},
				Rationale:     "Independent adjudication review of blinded disagreement.",
				TimestampNS:   SyntheticTimestampNS + 100 + int64(ai),
			})
		}
	}

	surfaceAction := map[string]string{
		SurfaceDesktop:  "browser_render",
		SurfaceMobile:   "browser_snapshot",
		SurfaceKeyboard: "browser_audit",
		SurfaceZoom200:  "browser_check",
	}
	receipts := make([]BehaviorReceipt, 0, len(pairs)*8)
	for _, p := range pairs {
		d := defByPairKey[p.PairKey]
		for _, role := range []string{RoleTreatment, RoleBaseline} {
			caps := p.TreatmentCaptures
			if role == RoleBaseline {
				caps = p.BaselineCaptures
			}
			for _, cap := range caps {
				st := wire.ProofStatusPass
				if role == RoleTreatment && d.failTreat == cap.Surface {
					st = wire.ProofStatusFail
				}
				obsID := fmt.Sprintf("obs_beh_%s_%s_%s", p.CaseID, role[:1], cap.Surface)
				receipts = append(receipts, BehaviorReceipt{
					Kind:                 KindBehaviorReceipt,
					PairKey:              p.PairKey,
					ArmRole:              role,
					TaskTrack:            p.TaskTrack,
					Surface:              cap.Surface,
					Width:                cap.Width,
					Height:               cap.Height,
					ZoomPct:              cap.ZoomPct,
					KeyboardOnly:         cap.KeyboardOnly,
					ExpectedToolchainSHA: toolchainSHA,
					Proof: wire.Proof{
						Kind:          wire.KindProof,
						SourceKind:    wire.ProofSourceFixture,
						Origin:        wire.OriginFixture,
						ObservationID: obsID,
						CaseInputSHA:  p.CaseInputSHA,
						ArtifactSHA:   cap.ArtifactSHA,
						ToolchainSHA:  toolchainSHA,
						Action:        surfaceAction[cap.Surface],
						Status:        st,
						MeasuredUnits: map[string]int64{"checks": 1},
						TimestampNS:   SyntheticTimestampNS + 200,
						ReceiptRef:    fmt.Sprintf("receipt://uxpanel/behavior/%s/%s/%s", p.CaseID, role, cap.Surface),
					},
				})
			}
		}
	}

	return PanelInput{
		Config:           cfg,
		Pairs:            pairs,
		Presentations:    sched.Presentations,
		Keys:             sched.Keys,
		Ballots:          ballots,
		Adjudications:    adjudications,
		BehaviorReceipts: receipts,
	}, nil
}

func syntheticCaptures(caseID, sideTag string) []Capture {
	out := make([]Capture, 0, 4)
	for _, surf := range RequiredSurfaces() {
		spec, _ := SurfaceSpecFor(surf)
		sha := wire.DigestBytes([]byte(fmt.Sprintf("decathlon/uxpanel/capture/v1/%s/%s/%s", caseID, sideTag, surf)))
		out = append(out, Capture{
			Surface:      spec.Surface,
			Width:        spec.Width,
			Height:       spec.Height,
			ZoomPct:      spec.ZoomPct,
			KeyboardOnly: spec.KeyboardOnly,
			ArtifactSHA:  sha,
			CaptureRef:   "blob://ux/sha256/" + sha,
			Metadata:     map[string]string{"format": "snapshot_v1"},
		})
	}
	return out
}

func encodeChoiceForKey(unblinded string, k BlindingKey) string {
	switch unblinded {
	case k.SlotA:
		return LabelSlotA
	case k.SlotB:
		return LabelSlotB
	default:
		return ChoiceTie
	}
}
