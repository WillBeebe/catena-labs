package viewpoint

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/control/viewpoint/internal/viewpointw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/fari"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

type prioritizedChallenge struct {
	priority  int
	challenge spec.Challenge
}

// ValidateChallenge verifies that ch is a valid SwitchThreeSixty challenge
// consistent with in and fail-closed viewpoint invariants.
func ValidateChallenge(ch spec.Challenge, in Input) error {
	if err := ch.Validate(); err != nil {
		return err
	}
	if ch.SourceCheck != spec.SwitchThreeSixty {
		return fmt.Errorf("%w: expected source_check %q, got %q", ErrChallengeRejected, spec.SwitchThreeSixty, ch.SourceCheck)
	}
	switch ch.ReasonCode {
	case spec.ReasonMirroredFrame,
		spec.ReasonReversedOrder,
		spec.ReasonReferentShift,
		spec.ReasonRivalExplanation,
		spec.ReasonUnresolvedRival:
	default:
		return fmt.Errorf("%w: unsupported viewpoint reason_code %q", ErrChallengeRejected, ch.ReasonCode)
	}

	cfg, err := resolveConfig(in)
	if err != nil {
		return err
	}
	if cfg.disabled {
		return fmt.Errorf("%w: Viewpoint Switch C is disabled", ErrChallengeRejected)
	}

	obsByID, err := indexObservations(in.Observations)
	if err != nil {
		return err
	}
	for _, ref := range ch.SupportingRefs {
		if _, ok := obsByID[ref]; !ok {
			return fmt.Errorf("%w: fabricated or unknown supporting_ref %q", ErrChallengeRejected, ref)
		}
	}
	for _, ref := range ch.ConflictingRefs {
		if _, ok := obsByID[ref]; !ok {
			return fmt.Errorf("%w: fabricated or unknown conflicting_ref %q", ErrChallengeRejected, ref)
		}
	}

	res, err := Evaluate(in)
	if err != nil {
		return err
	}

	var activePrim *spec.Estimate
	if in.Primary != nil && in.Primary.Status != spec.StatusRetracted {
		activePrim = in.Primary
	}
	var activeAlt *spec.Estimate
	if in.Alternate != nil && in.Alternate.Status != spec.StatusRetracted && in.Alternate.Status != spec.StatusAbstained {
		activeAlt = in.Alternate
	}

	var fa *FieldAssessment
	for i := range res.Fields {
		if res.Fields[i].Field == ch.TargetField {
			fa = &res.Fields[i]
			break
		}
	}

	allSuppHealthy := true
	allSuppMirrored := true
	var badHealthyRef, badMirroredRef string
	for _, ref := range ch.SupportingRefs {
		var fd *FrameDiagnostics
		for i := range res.Observations {
			if res.Observations[i].ObservationID == ref {
				fd = &res.Observations[i]
				break
			}
		}
		if fd == nil || !fd.LineageValid || fd.EffectiveStatus != spec.ObsAvailable || !fd.FrameConsistent || fd.AmbiguousMetadata || fd.CausalTimeInverted {
			if allSuppHealthy {
				allSuppHealthy = false
				badHealthyRef = ref
			}
			continue
		}
		if (ch.TargetField == spec.FieldHorizontal && !fd.HorizMirrored) ||
			(ch.TargetField == spec.FieldVertical && !fd.VertMirrored) {
			if allSuppMirrored {
				allSuppMirrored = false
				badMirroredRef = ref
			}
		}
	}

	vIn := viewpointw5.ValidateChallengeInput{
		SourceIsC:           ch.SourceCheck == spec.SwitchThreeSixty,
		ReasonCode:          fari.EncodeReason(string(ch.ReasonCode)),
		Disabled:            cfg.disabled,
		EpisodeMatches:      res.EpisodeID != "" && ch.EpisodeID == res.EpisodeID,
		TargetRevMatches:    matchesActiveRevision(ch.TargetRevisionID, activePrim, activeAlt),
		FieldFound:          fa != nil,
		TargetField:         encodeFieldCode(ch.TargetField),
		HasSupportingRefs:   len(ch.SupportingRefs) > 0,
		ProposedKnown:       ch.ProposedValue != "" && ch.ProposedValue != spec.Unknown,
		ProposedNonEmpty:    ch.ProposedValue != "",
		ProposedMatchesFa:   fa != nil && fa.ProposedValue == ch.ProposedValue,
		ResReferentShifted:  res.ReferentShifted,
		ResSharedOrigin:     res.SharedOrigin,
		ResIndependent:      res.IndependentLineage,
		ResOrderReversed:    res.OrderReversed,
		FaReconciled:        fa != nil && fa.Reconciled,
		FaFailedClosed:      fa != nil && fa.FailedClosed,
		FaReasonCode:        encodeAssessmentReason(fa),
		AllSuppRefsHealthy:  allSuppHealthy,
		AllSuppRefsMirrored: allSuppMirrored,
	}

	code, err := viewpointw5.TryValidateChallengePolicy(vIn)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrChallengeRejected, err)
	}
	switch code {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("%w: expected source_check %q, got %q", ErrChallengeRejected, spec.SwitchThreeSixty, ch.SourceCheck)
	case 2:
		return fmt.Errorf("%w: unsupported viewpoint reason_code %q", ErrChallengeRejected, ch.ReasonCode)
	case 3:
		return fmt.Errorf("%w: Viewpoint Switch C is disabled", ErrChallengeRejected)
	case 4:
		return fmt.Errorf("%w: challenge episode_id %q != %q", ErrChallengeRejected, ch.EpisodeID, res.EpisodeID)
	case 5:
		return fmt.Errorf("%w: target_revision_id %q does not match active primary or alternate estimate", ErrChallengeRejected, ch.TargetRevisionID)
	case 6:
		return fmt.Errorf("%w: target_field %q not present in evaluated target_fields", ErrChallengeRejected, ch.TargetField)
	case 7:
		return fmt.Errorf("%w: mirrored_frame cannot target non-spatial field %q", ErrChallengeRejected, ch.TargetField)
	case 8:
		return fmt.Errorf("%w: mirrored_frame requires verified supporting_refs", ErrChallengeRejected)
	case 9:
		return fmt.Errorf("%w: mirrored_frame requires known proposed_value", ErrChallengeRejected)
	case 10:
		return fmt.Errorf("%w: mirrored_frame rejected (referent_shifted=%v shared_origin=%v independent=%v)",
			ErrChallengeRejected, res.ReferentShifted, res.SharedOrigin, res.IndependentLineage)
	case 11:
		return fmt.Errorf("%w: mirrored_frame failed verification on field %q", ErrChallengeRejected, ch.TargetField)
	case 12:
		return fmt.Errorf("%w: mirrored_frame supporting_ref %q lacks verified usable metadata", ErrChallengeRejected, badHealthyRef)
	case 13:
		return fmt.Errorf("%w: mirrored_frame supporting_ref %q not mirrored on %s", ErrChallengeRejected, badMirroredRef, ch.TargetField)
	case 14:
		return fmt.Errorf("%w: reversed_order rejected when no order inversion exists", ErrChallengeRejected)
	case 15:
		return fmt.Errorf("%w: referent_shift rejected when no referent shift exists", ErrChallengeRejected)
	case 16:
		return fmt.Errorf("%w: reason_code %q rejected on field %q with assessment reason %q", ErrChallengeRejected, ch.ReasonCode, ch.TargetField, fa.ReasonCode)
	case 17:
		return fmt.Errorf("%w: fail-closed challenge rejected on non-failed-closed field %q", ErrChallengeRejected, ch.TargetField)
	case 18:
		return fmt.Errorf("%w: rival_explanation cannot propose replacement value %q", ErrChallengeRejected, ch.ProposedValue)
	default:
		return fmt.Errorf("%w: proposed_value %q does not match verified value %q on %s", ErrChallengeRejected, ch.ProposedValue, fa.ProposedValue, ch.TargetField)
	}
}

func encodeAssessmentReason(fa *FieldAssessment) uint8 {
	if fa == nil || fa.ReasonCode == "" {
		return 0
	}
	return fari.EncodeReason(string(fa.ReasonCode))
}

func newChallenge(
	cfg evalConfig,
	targetRev string,
	field spec.EstimateField,
	reason spec.ChallengeReason,
	proposed, rival string,
	supp, conf []string,
) spec.Challenge {
	maxRefs := cfg.budgets.MaxSourceRefs
	suppBounded := boundRefs(supp, nil, maxRefs)
	confBounded := boundRefs(conf, suppBounded, maxRefs)

	if proposed != "" && spec.ValidateSceneField(field, proposed) != nil {
		proposed = ""
	}
	if rival != "" && spec.ValidateSceneField(field, rival) != nil {
		rival = ""
	}
	if proposed != "" && rival != "" && proposed == rival {
		rival = ""
	}

	return spec.Challenge{
		ChallengeID:      makeChallengeID(targetRev, field, reason),
		EpisodeID:        cfg.episodeID,
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: targetRev,
		TargetField:      field,
		ReasonCode:       reason,
		ProposedValue:    proposed,
		RivalValue:       rival,
		SupportingRefs:   suppBounded,
		ConflictingRefs:  confBounded,
		RemainingRounds:  cfg.remainingRounds,
		ReplyDeadline:    cfg.replyDeadline,
	}
}

func boundRefs(refs, exclude []string, maxRefs int) []string {
	if maxRefs <= 0 || len(refs) == 0 {
		return []string{}
	}
	ex := make(map[string]struct{}, len(exclude))
	for _, id := range exclude {
		ex[id] = struct{}{}
	}
	out := make([]string, 0, min(len(refs), maxRefs))
	for _, id := range sortedUniqueStrings(refs) {
		if !spec.IsValidID(id) {
			continue
		}
		if _, skip := ex[id]; skip {
			continue
		}
		out = append(out, id)
		if len(out) >= maxRefs {
			break
		}
	}
	return out
}

func makeChallengeID(revisionID string, field spec.EstimateField, reason spec.ChallengeReason) string {
	cand := fmt.Sprintf("chal-c-%s-%s-%s", revisionID, field, reason)
	if len(cand) <= spec.MaxIDLen && spec.IsValidID(cand) {
		return cand
	}
	sum := spec.SHA256Hex([]byte(cand))[:16]
	prefix := revisionID
	if len(prefix) > 32 {
		prefix = prefix[:32]
	}
	id := fmt.Sprintf("chal-c-%s-%s-%s", prefix, field, sum)
	if len(id) > spec.MaxIDLen {
		return id[:spec.MaxIDLen]
	}
	return id
}

func boundAndFinalizeChallenges(cands []prioritizedChallenge, cfg evalConfig) ([]spec.Challenge, int, int, error) {
	if len(cands) == 0 {
		return []spec.Challenge{}, 0, 0, nil
	}
	if len(cands) > 16 {
		return nil, 0, 0, fmt.Errorf("%w: candidate challenge count %d exceeds 16", spec.ErrBudgetExceeded, len(cands))
	}
	// Pre-sort by deterministic challenge key so OrigIndex preserves tie-breaking order in viewpointw5.
	ordered := slices.Clone(cands)
	slices.SortFunc(ordered, func(a, b prioritizedChallenge) int {
		return compareChallenge(a.challenge, b.challenge)
	})
	rankIn := make([]viewpointw5.ChallengeRankInput, len(ordered))
	for i, item := range ordered {
		rankIn[i] = viewpointw5.ChallengeRankInput{
			OrigIndex: uint32(i),
			Priority:  uint8(item.priority),
			FieldCode: encodeFieldCode(item.challenge.TargetField),
		}
	}
	res, err := viewpointw5.TryRankAndBoundChallenges(rankIn, uint32(cfg.maxChallenges))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("viewpoint: rank challenges: %w", err)
	}
	if !res.Ok {
		return nil, 0, 0, fmt.Errorf("%w: challenge ranking capacity overflow", spec.ErrBudgetExceeded)
	}
	br := res.Val
	out := make([]spec.Challenge, 0, len(br.SelectedIndices))
	for _, idx := range br.SelectedIndices {
		ch := ordered[idx].challenge
		if err := ch.Validate(); err != nil {
			return nil, 0, 0, fmt.Errorf("viewpoint: invalid challenge generated on %s: %w", ch.TargetField, err)
		}
		out = append(out, ch)
	}
	slices.SortFunc(out, compareChallenge)
	return out, int(br.Total), int(br.Suppressed), nil
}

func compareChallenge(a, b spec.Challenge) int {
	for _, c := range []int{
		cmp.Compare(a.TargetRevisionID, b.TargetRevisionID),
		cmp.Compare(a.TargetField, b.TargetField),
		cmp.Compare(a.ReasonCode, b.ReasonCode),
		cmp.Compare(a.SourceCheck, b.SourceCheck),
	} {
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(a.ChallengeID, b.ChallengeID)
}
