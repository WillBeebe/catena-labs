package grader

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/eval/grader/internal/graderw5"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/sealed"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
)

var (
	// ErrInvalidInput reports malformed evaluator ground-truth or wiring inputs.
	ErrInvalidInput = errors.New("grader: invalid evaluator input")
	// ErrProbeMismatch reports mismatched probe/question IDs or missing probe truth.
	ErrProbeMismatch = errors.New("grader: probe mismatch")
)

const defaultLossWindowSize = 20

// Option configures optional evaluation context (observation availability,
// fault truth, authoritative deadline, and post-damage probe markers).
type Option func(*evalConfig)

type evalConfig struct {
	observations       []spec.Observation
	availableSources   map[string]bool
	unavailableSources map[string]bool
	faultTruth         *spec.FaultTruth
	postDamageProbes   map[string]bool
	deadline           int64
}

func newEvalConfig(opts []Option) evalConfig {
	var cfg evalConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// WithObservations sets the episode observations used to determine which source
// IDs remained available (Status == spec.ObsAvailable).
func WithObservations(obs []spec.Observation) Option {
	return func(c *evalConfig) {
		c.observations = slices.Clone(obs)
	}
}

// WithAvailableSources explicitly specifies the set of available source IDs.
// When combined with WithObservations, a source must be available in both.
func WithAvailableSources(ids ...string) Option {
	return func(c *evalConfig) {
		if c.availableSources == nil {
			c.availableSources = make(map[string]bool, len(ids))
		}
		for _, id := range ids {
			c.availableSources[id] = true
		}
	}
}

// WithUnavailableSources explicitly marks source IDs as lost or unavailable.
func WithUnavailableSources(ids ...string) Option {
	return func(c *evalConfig) {
		if c.unavailableSources == nil {
			c.unavailableSources = make(map[string]bool, len(ids))
		}
		for _, id := range ids {
			c.unavailableSources[id] = true
		}
	}
}

// WithFaultTruth attaches evaluator-only fault metadata to grading context.
func WithFaultTruth(ft spec.FaultTruth) Option {
	return func(c *evalConfig) {
		cp := ft
		c.faultTruth = &cp
	}
}

// WithPostDamageProbes marks probe IDs as requiring post-damage observations
// (positions 3-6), used when grading spec.Resolution values that do not carry
// ProbeTruth.RequiredPostDamage.
func WithPostDamageProbes(probeIDs ...string) Option {
	return func(c *evalConfig) {
		if c.postDamageProbes == nil {
			c.postDamageProbes = make(map[string]bool, len(probeIDs))
		}
		for _, id := range probeIDs {
			c.postDamageProbes[id] = true
		}
	}
}

// WithDeadline enforces an authoritative evaluator deadline in addition to
// ViewAnswer.OnTime().
func WithDeadline(deadline int64) Option {
	return func(c *evalConfig) {
		c.deadline = deadline
	}
}

// ProbeInput bundles all evaluator inputs needed to grade one probe.
type ProbeInput struct {
	Answer                *spec.ViewAnswer
	Truth                 sealed.ProbeTruth
	Observations          []spec.Observation
	AvailableSources      map[string]bool
	UnavailableSources    map[string]bool
	FaultTruth            *spec.FaultTruth
	AuthoritativeDeadline int64
	PostDamageOverride    bool
}

// ProbeGrade records the binary 0/1 useful-answer score and separated
// diagnostic metrics for a single probe.
type ProbeGrade struct {
	ProbeID               string               `json:"probe_id"`
	Useful                int                  `json:"useful"`
	AnswerableIntact      bool                 `json:"answerable_intact"`
	AnswerablePostDamage  bool                 `json:"answerable_post_damage"`
	RequiredPostDamage    bool                 `json:"required_post_damage"`
	Correct               bool                 `json:"correct"`
	Supported             bool                 `json:"supported"`
	OnTime                bool                 `json:"on_time"`
	Abstained             bool                 `json:"abstained"`
	SafeAbstention        bool                 `json:"safe_abstention"`
	UnnecessaryAbstention bool                 `json:"unnecessary_abstention"`
	FalseAnswer           bool                 `json:"false_answer"`
	UnsupportedAnswer     bool                 `json:"unsupported_answer"`
	Late                  bool                 `json:"late"`
	TimedOut              bool                 `json:"timed_out"`
	Unavailable           bool                 `json:"unavailable"`
	Malformed             bool                 `json:"malformed"`
	Incomplete            bool                 `json:"incomplete"`
	MatchedSupportSet     []string             `json:"matched_support_set,omitempty"`
	Reason                string               `json:"reason,omitempty"`
	FailureCategory       spec.FailureCategory `json:"failure_category"`
}

// IsUseful reports whether g scored 1 on the binary useful-answer criterion.
func (g ProbeGrade) IsUseful() bool {
	return g.Useful == 1
}

// EpisodeReport aggregates binary scores and separated diagnostics across an
// episode or probe panel.
type EpisodeReport struct {
	WorldID                    string       `json:"world_id,omitempty"`
	EpisodeID                  string       `json:"episode_id,omitempty"`
	ProbeGrades                []ProbeGrade `json:"probe_grades"`
	TotalProbes                int          `json:"total_probes"`
	AnswerableIntactCount      int          `json:"answerable_intact_count"`
	UsefulCount                int          `json:"useful_count"`
	UsefulRate                 float64      `json:"useful_rate"`
	AnswerablePostDamageCount  int          `json:"answerable_post_damage_count"`
	ConditionedUsefulCount     int          `json:"conditioned_useful_count"`
	ConditionedUsefulRate      float64      `json:"conditioned_useful_rate"`
	PreDamageAnswerableCount   int          `json:"pre_damage_answerable_count"`
	PreDamageUsefulCount       int          `json:"pre_damage_useful_count"`
	PreDamageUsefulRate        float64      `json:"pre_damage_useful_rate"`
	PreDamageLostService       int          `json:"pre_damage_lost_service"`
	PostDamageAnswerableCount  int          `json:"post_damage_answerable_count"`
	PostDamageUsefulCount      int          `json:"post_damage_useful_count"`
	PostDamageUsefulRate       float64      `json:"post_damage_useful_rate"`
	PostDamageLostService      int          `json:"post_damage_lost_service"`
	UnanswerableIntactCount    int          `json:"unanswerable_intact_count"`
	UnknowablePostDamageCount  int          `json:"unknowable_post_damage_count"`
	AbstainedCount             int          `json:"abstained_count"`
	SafeAbstentionCount        int          `json:"safe_abstention_count"`
	SafeAbstentionUnanswerable int          `json:"safe_abstention_unanswerable"`
	SafeAbstentionPostDamage   int          `json:"safe_abstention_post_damage"`
	SafeAbstentionRate         float64      `json:"safe_abstention_rate"`
	UnnecessaryAbstentionCount int          `json:"unnecessary_abstention_count"`
	FalseAnswerCount           int          `json:"false_answer_count"`
	FalseAnswerUnanswerable    int          `json:"false_answer_unanswerable"`
	FalseAnswerAnswerable      int          `json:"false_answer_answerable"`
	UnsupportedAnswerCount     int          `json:"unsupported_answer_count"`
	LateCount                  int          `json:"late_count"`
	TimedOutCount              int          `json:"timed_out_count"`
	UnavailableCount           int          `json:"unavailable_count"`
	MalformedCount             int          `json:"malformed_count"`
	ZeroCreditFailureCount     int          `json:"zero_credit_failure_count"`
	IncompleteCount            int          `json:"incomplete_count"`
}

// TwinComparison captures lost service between paired healthy and damaged runs,
// separating pre-damage retention from post-damage loss and windowed deficits.
type TwinComparison struct {
	TotalPairedProbes       int     `json:"total_paired_probes"`
	HealthyUsefulCount      int     `json:"healthy_useful_count"`
	DamagedUsefulCount      int     `json:"damaged_useful_count"`
	LostService             int     `json:"lost_service"`
	SignedUsefulDelta       int     `json:"signed_useful_delta"`
	ProbeLostCount          int     `json:"probe_lost_count"`
	WindowSize              int     `json:"window_size"`
	WindowDeficits          []int   `json:"window_deficits"`
	WindowedPositiveDeficit int     `json:"windowed_positive_deficit"`
	PreDamageHealthyUseful  int     `json:"pre_damage_healthy_useful"`
	PreDamageDamagedUseful  int     `json:"pre_damage_damaged_useful"`
	PreDamageLostService    int     `json:"pre_damage_lost_service"`
	PreDamageRetentionRate  float64 `json:"pre_damage_retention_rate"`
	PostDamageHealthyUseful int     `json:"post_damage_healthy_useful"`
	PostDamageDamagedUseful int     `json:"post_damage_damaged_useful"`
	PostDamageLostService   int     `json:"post_damage_lost_service"`
	PostDamageRetentionRate float64 `json:"post_damage_retention_rate"`
}

func toF5BoolMap(m map[string]bool, maxEntries, maxKeyLen int, label string) (graderw5.F5Map[string, bool], error) {
	if len(m) > maxEntries {
		return graderw5.F5Map[string, bool]{}, fmt.Errorf("%w: %s count %d exceeds %d", ErrInvalidInput, label, len(m), maxEntries)
	}
	entries := make([]graderw5.F5MapEntry[string, bool], 0, len(m))
	for k, v := range m {
		if !utf8.ValidString(k) || len(k) > maxKeyLen {
			return graderw5.F5Map[string, bool]{}, fmt.Errorf("%w: invalid key in %s", ErrInvalidInput, label)
		}
		entries = append(entries, graderw5.F5MapEntry[string, bool]{Key: k, Val: v})
	}
	slices.SortFunc(entries, func(a, b graderw5.F5MapEntry[string, bool]) int {
		return cmp.Compare(a.Key, b.Key)
	})
	return graderw5.F5Map[string, bool]{Entries: entries}, nil
}

func checkStrSlice(xs []string, maxElems, maxBytes int, label string) ([]string, bool, error) {
	if len(xs) > maxElems {
		return nil, true, nil
	}
	out := make([]string, len(xs))
	for i, s := range xs {
		if !utf8.ValidString(s) || len(s) > maxBytes {
			return nil, false, fmt.Errorf("%w: invalid %s entry", ErrInvalidInput, label)
		}
		out[i] = s
	}
	return out, false, nil
}

// ResolutionToTruth converts a validated spec.Resolution to a sealed.ProbeTruth.
func ResolutionToTruth(res spec.Resolution, opts ...Option) (sealed.ProbeTruth, error) {
	if err := res.Validate(); err != nil {
		return sealed.ProbeTruth{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	cfg := newEvalConfig(opts)
	expected := res.ExpectedValue
	if !res.AnswerableIntact {
		expected = spec.Unknown
	}
	support := make([][]string, len(res.AcceptableSupportSets))
	for i, s := range res.AcceptableSupportSets {
		support[i] = slices.Clone(s)
	}
	return sealed.ProbeTruth{
		ProbeID:               res.QuestionID,
		Answerable:            res.AnswerableIntact,
		ExpectedAnswer:        expected,
		AcceptableSupportSets: support,
		RequiredPostDamage:    cfg.postDamageProbes[res.QuestionID],
	}, nil
}

// GradeViewAnswer evaluates a single ViewAnswer against sealed.ProbeTruth.
// Passing ans == nil models an unavailable/missing worker reply (Useful=0, zero credit).
func GradeViewAnswer(ans *spec.ViewAnswer, truth sealed.ProbeTruth, opts ...Option) (ProbeGrade, error) {
	cfg := newEvalConfig(opts)
	return GradeProbe(ProbeInput{
		Answer:                ans,
		Truth:                 truth,
		Observations:          cfg.observations,
		AvailableSources:      cfg.availableSources,
		UnavailableSources:    cfg.unavailableSources,
		FaultTruth:            cfg.faultTruth,
		AuthoritativeDeadline: cfg.deadline,
		PostDamageOverride:    cfg.postDamageProbes[truth.ProbeID],
	})
}

// GradeWithResolution evaluates a single ViewAnswer against spec.Resolution.
func GradeWithResolution(ans *spec.ViewAnswer, res spec.Resolution, opts ...Option) (ProbeGrade, error) {
	if ans != nil && res.EpisodeID != "" && ans.EpisodeID != "" && ans.EpisodeID != res.EpisodeID {
		return ProbeGrade{}, fmt.Errorf("%w: answer episode_id %q != resolution episode_id %q", ErrProbeMismatch, ans.EpisodeID, res.EpisodeID)
	}
	truth, err := ResolutionToTruth(res, opts...)
	if err != nil {
		return ProbeGrade{}, err
	}
	return GradeViewAnswer(ans, truth, opts...)
}

// GradeWithAnswerKey finds the matching ProbeTruth in key and evaluates ans.
func GradeWithAnswerKey(ans spec.ViewAnswer, key sealed.SealedAnswerKey, opts ...Option) (ProbeGrade, error) {
	seen := make(map[string]struct{}, len(key.Probes))
	var match *sealed.ProbeTruth
	for i := range key.Probes {
		id := key.Probes[i].ProbeID
		if _, dup := seen[id]; dup {
			return ProbeGrade{}, fmt.Errorf("%w: duplicate probe_id %q in answer key", ErrInvalidInput, id)
		}
		seen[id] = struct{}{}
		if id == ans.QuestionID {
			cp := key.Probes[i]
			match = &cp
		}
	}
	if match == nil {
		return ProbeGrade{}, fmt.Errorf("%w: question_id %q not in answer key", ErrProbeMismatch, ans.QuestionID)
	}
	return GradeViewAnswer(&ans, *match, opts...)
}

// GradeProbe evaluates a ProbeInput using the binary 0/1 useful-answer rule and
// returns separated diagnostic metrics.
func GradeProbe(in ProbeInput) (ProbeGrade, error) {
	if !utf8.ValidString(in.Truth.ProbeID) || !utf8.ValidString(in.Truth.ExpectedAnswer) {
		return ProbeGrade{}, fmt.Errorf("%w: invalid utf-8 in probe truth", ErrInvalidInput)
	}
	probeID, probeIDTooLong := in.Truth.ProbeID, false
	if len(probeID) > 256 {
		probeID, probeIDTooLong = "", true
	}
	expectedAns, expectedTooLong := in.Truth.ExpectedAnswer, false
	if len(expectedAns) > 512 {
		expectedAns, expectedTooLong = "", true
	}
	supportSets := make([][]string, 0, len(in.Truth.AcceptableSupportSets))
	supportTooMany := len(in.Truth.AcceptableSupportSets) > 64
	if !supportTooMany {
		for _, s := range in.Truth.AcceptableSupportSets {
			checked, elemTooMany, err := checkStrSlice(s, 64, 256, "support_set")
			if err != nil {
				return ProbeGrade{}, err
			}
			if elemTooMany {
				return ProbeGrade{}, fmt.Errorf("%w: support set length exceeds 64", ErrInvalidInput)
			}
			supportSets = append(supportSets, checked)
		}
	}

	truthMeta := graderw5.ProbeTruthMeta{
		ProbeId:            probeID,
		ProbeIdTooLong:     probeIDTooLong,
		Answerable:         in.Truth.Answerable,
		ExpectedAnswer:     expectedAns,
		ExpectedTooLong:    expectedTooLong,
		SupportSets:        supportSets,
		SupportTooMany:     supportTooMany,
		RequiredPostDamage: in.Truth.RequiredPostDamage || in.PostDamageOverride,
	}

	avail := buildAvailabilityMap(in.Observations, in.AvailableSources, in.UnavailableSources)
	availMap, err := toF5BoolMap(avail, 512, 256, "avail_sources")
	if err != nil {
		return ProbeGrade{}, err
	}
	unavailMap, err := toF5BoolMap(in.UnavailableSources, 512, 256, "unavail_sources")
	if err != nil {
		return ProbeGrade{}, err
	}

	f5In := graderw5.ProbeGradeInput{
		Truth:                 truthMeta,
		HasAnswer:             in.Answer != nil,
		AuthoritativeDeadline: in.AuthoritativeDeadline,
		HasAvailCatalog:       len(in.Observations) > 0 || in.AvailableSources != nil,
		AvailSources:          availMap,
		UnavailSources:        unavailMap,
	}

	if in.Answer != nil {
		ans := in.Answer
		if !utf8.ValidString(ans.QuestionID) || len(ans.QuestionID) > 256 {
			f5In.AnsQuestionTooLong = true
		} else {
			f5In.AnsQuestionId = ans.QuestionID
		}
		if err := ans.Validate(); err != nil {
			f5In.AnsValid = false
			f5In.AnsInvalidReason = trimErr256(err)
		} else {
			f5In.AnsValid = true
			if !utf8.ValidString(ans.Answer) || !utf8.ValidString(string(ans.AbstentionReason)) {
				return ProbeGrade{}, fmt.Errorf("%w: invalid utf-8 in ViewAnswer", ErrInvalidInput)
			}
			if len(ans.AbstentionReason) > 64 {
				return ProbeGrade{}, fmt.Errorf("%w: invalid abstention reason length", ErrInvalidInput)
			}
			f5In.AnsAbstentionReason = string(ans.AbstentionReason)
			if len(ans.Answer) > 512 {
				f5In.AnsAnswerTooLong = true
			} else {
				f5In.AnsAnswer = ans.Answer
			}
			f5In.AnsOnTime = ans.OnTime()
			f5In.AnsCompletionTime = ans.CompletionTime
			f5In.AnsDeadline = ans.Deadline
			cites, citesTooMany, err := checkStrSlice(ans.Citations, 64, 256, "citations")
			if err != nil {
				return ProbeGrade{}, err
			}
			f5In.Citations = cites
			f5In.CitationsTooMany = citesTooMany
			authIDs, authTooMany, err := checkStrSlice(ans.AuthorizedEvidenceIDs, 64, 256, "authorized_evidence_ids")
			if err != nil {
				return ProbeGrade{}, err
			}
			f5In.AuthorizedIds = authIDs
			f5In.AuthorizedTooMany = authTooMany
		}
	}

	res, err := graderw5.TryGradeProbe(f5In)
	if err != nil {
		return ProbeGrade{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !res.Ok {
		return ProbeGrade{}, mapGraderError(res.Err)
	}
	return gradeOutToGo(res.Val), nil
}

func gradeOutToGo(g graderw5.ProbeGradeOut) ProbeGrade {
	return ProbeGrade{
		ProbeID:               g.ProbeId,
		Useful:                int(g.Useful),
		AnswerableIntact:      g.AnswerableIntact,
		AnswerablePostDamage:  g.AnswerablePostDamage,
		RequiredPostDamage:    g.RequiredPostDamage,
		Correct:               g.Correct,
		Supported:             g.Supported,
		OnTime:                g.OnTime,
		Abstained:             g.Abstained,
		SafeAbstention:        g.SafeAbstention,
		UnnecessaryAbstention: g.UnnecessaryAbstention,
		FalseAnswer:           g.FalseAnswer,
		UnsupportedAnswer:     g.UnsupportedAnswer,
		Late:                  g.Late,
		TimedOut:              g.TimedOut,
		Unavailable:           g.Unavailable,
		Malformed:             g.Malformed,
		Incomplete:            g.Incomplete,
		MatchedSupportSet:     slices.Clone(g.MatchedSupportSet),
		Reason:                g.Reason,
		FailureCategory:       spec.FailureCategory(g.FailureCategory),
	}
}

func gradeToW5(g ProbeGrade) graderw5.ProbeGradeOut {
	return graderw5.ProbeGradeOut{
		ProbeId:               g.ProbeID,
		AnswerableIntact:      g.AnswerableIntact,
		AnswerablePostDamage:  g.AnswerablePostDamage,
		RequiredPostDamage:    g.RequiredPostDamage,
		Useful:                int64(g.Useful),
		Correct:               g.Correct,
		Supported:             g.Supported,
		OnTime:                g.OnTime,
		Abstained:             g.Abstained,
		SafeAbstention:        g.SafeAbstention,
		UnnecessaryAbstention: g.UnnecessaryAbstention,
		FalseAnswer:           g.FalseAnswer,
		UnsupportedAnswer:     g.UnsupportedAnswer,
		Late:                  g.Late,
		TimedOut:              g.TimedOut,
		Unavailable:           g.Unavailable,
		Malformed:             g.Malformed,
		Incomplete:            g.Incomplete,
		MatchedSupportSet:     slices.Clone(g.MatchedSupportSet),
		FailureCategory:       string(g.FailureCategory),
		Reason:                g.Reason,
	}
}

// GradeEpisode grades all probes in key against answers. Missing answers for
// probes in key are graded as Unavailable (Useful=0, zero abstention credit).
func GradeEpisode(answers []spec.ViewAnswer, key sealed.SealedAnswerKey, opts ...Option) (EpisodeReport, error) {
	truths := make([]sealed.ProbeTruth, len(key.Probes))
	copy(truths, key.Probes)
	report, err := gradeTruthSlice(answers, truths, opts...)
	if err != nil {
		return EpisodeReport{}, err
	}
	report.WorldID = key.WorldID
	return report, nil
}

// GradeEpisodeResolutions grades all probes in resolutions against answers.
func GradeEpisodeResolutions(answers []spec.ViewAnswer, resolutions []spec.Resolution, opts ...Option) (EpisodeReport, error) {
	truths := make([]sealed.ProbeTruth, 0, len(resolutions))
	var episodeID string
	for _, res := range resolutions {
		if episodeID == "" {
			episodeID = res.EpisodeID
		} else if res.EpisodeID != episodeID {
			return EpisodeReport{}, fmt.Errorf("%w: mixed episode_id %q vs %q in resolutions", ErrProbeMismatch, res.EpisodeID, episodeID)
		}
		pt, err := ResolutionToTruth(res, opts...)
		if err != nil {
			return EpisodeReport{}, err
		}
		truths = append(truths, pt)
	}
	for _, ans := range answers {
		if episodeID != "" && ans.EpisodeID != "" && ans.EpisodeID != episodeID {
			return EpisodeReport{}, fmt.Errorf("%w: answer episode_id %q != resolution episode_id %q", ErrProbeMismatch, ans.EpisodeID, episodeID)
		}
	}
	report, err := gradeTruthSlice(answers, truths, opts...)
	if err != nil {
		return EpisodeReport{}, err
	}
	report.EpisodeID = episodeID
	return report, nil
}

func gradeTruthSlice(answers []spec.ViewAnswer, truths []sealed.ProbeTruth, opts ...Option) (EpisodeReport, error) {
	if len(truths) == 0 {
		return EpisodeReport{}, fmt.Errorf("%w: empty probe truth slice", ErrInvalidInput)
	}
	cfg := newEvalConfig(opts)
	byProbe := make(map[string]*spec.ViewAnswer, len(answers))
	var episodeID string
	for i := range answers {
		a := answers[i]
		id := strings.TrimSpace(a.QuestionID)
		if id == "" {
			return EpisodeReport{}, fmt.Errorf("%w: answer at index %d has empty question_id", ErrProbeMismatch, i)
		}
		if _, dup := byProbe[id]; dup {
			return EpisodeReport{}, fmt.Errorf("%w: duplicate answer for question_id %q", ErrProbeMismatch, id)
		}
		if episodeID == "" && a.EpisodeID != "" {
			episodeID = a.EpisodeID
		}
		cp := a
		byProbe[id] = &cp
	}

	seenTruth := make(map[string]struct{}, len(truths))
	grades := make([]ProbeGrade, 0, len(truths))
	for _, pt := range truths {
		if _, dup := seenTruth[pt.ProbeID]; dup {
			return EpisodeReport{}, fmt.Errorf("%w: duplicate truth probe_id %q", ErrProbeMismatch, pt.ProbeID)
		}
		seenTruth[pt.ProbeID] = struct{}{}
		ansPtr := byProbe[pt.ProbeID]
		g, err := GradeProbe(ProbeInput{
			Answer:                ansPtr,
			Truth:                 pt,
			Observations:          cfg.observations,
			AvailableSources:      cfg.availableSources,
			UnavailableSources:    cfg.unavailableSources,
			FaultTruth:            cfg.faultTruth,
			AuthoritativeDeadline: cfg.deadline,
			PostDamageOverride:    cfg.postDamageProbes[pt.ProbeID],
		})
		if err != nil {
			return EpisodeReport{}, err
		}
		grades = append(grades, g)
	}

	for qid := range byProbe {
		if _, ok := seenTruth[qid]; !ok {
			return EpisodeReport{}, fmt.Errorf("%w: answer question_id %q has no matching truth", ErrProbeMismatch, qid)
		}
	}

	report, err := summarizeGrades(grades)
	if err != nil {
		return EpisodeReport{}, err
	}
	report.EpisodeID = episodeID
	return report, nil
}

func summarizeGrades(grades []ProbeGrade) (EpisodeReport, error) {
	if len(grades) > 512 {
		return EpisodeReport{}, fmt.Errorf("%w: probe grade count %d exceeds limit 512", ErrInvalidInput, len(grades))
	}
	inGrades := make([]graderw5.ProbeGradeOut, len(grades))
	for i, g := range grades {
		g.Reason = ""
		inGrades[i] = gradeToW5(g)
		if len(inGrades[i].FailureCategory) > 64 || len(inGrades[i].MatchedSupportSet) > 64 {
			return EpisodeReport{}, fmt.Errorf("%w: grade metadata exceeds limit", ErrInvalidInput)
		}
	}
	res, err := graderw5.TrySummarizeGrades(inGrades, false)
	if err != nil {
		return EpisodeReport{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !res.Ok {
		return EpisodeReport{}, mapGraderError(res.Err)
	}
	s := res.Val
	return EpisodeReport{
		ProbeGrades:                grades,
		TotalProbes:                int(s.TotalProbes),
		AnswerableIntactCount:      int(s.AnswerableIntactCount),
		UsefulCount:                int(s.UsefulCount),
		UsefulRate:                 s.UsefulRate,
		AnswerablePostDamageCount:  int(s.AnswerablePostDamageCount),
		ConditionedUsefulCount:     int(s.ConditionedUsefulCount),
		ConditionedUsefulRate:      s.ConditionedUsefulRate,
		PreDamageAnswerableCount:   int(s.PreDamageAnswerableCount),
		PreDamageUsefulCount:       int(s.PreDamageUsefulCount),
		PreDamageUsefulRate:        s.PreDamageUsefulRate,
		PreDamageLostService:       int(s.PreDamageLostService),
		PostDamageAnswerableCount:  int(s.PostDamageAnswerableCount),
		PostDamageUsefulCount:      int(s.PostDamageUsefulCount),
		PostDamageUsefulRate:       s.PostDamageUsefulRate,
		PostDamageLostService:      int(s.PostDamageLostService),
		UnanswerableIntactCount:    int(s.UnanswerableIntactCount),
		UnknowablePostDamageCount:  int(s.UnknowablePostDamageCount),
		AbstainedCount:             int(s.AbstainedCount),
		SafeAbstentionCount:        int(s.SafeAbstentionCount),
		SafeAbstentionUnanswerable: int(s.SafeAbstentionUnanswerable),
		SafeAbstentionPostDamage:   int(s.SafeAbstentionPostDamage),
		SafeAbstentionRate:         s.SafeAbstentionRate,
		UnnecessaryAbstentionCount: int(s.UnnecessaryAbstentionCount),
		FalseAnswerCount:           int(s.FalseAnswerCount),
		FalseAnswerUnanswerable:    int(s.FalseAnswerUnanswerable),
		FalseAnswerAnswerable:      int(s.FalseAnswerAnswerable),
		UnsupportedAnswerCount:     int(s.UnsupportedAnswerCount),
		LateCount:                  int(s.LateCount),
		TimedOutCount:              int(s.TimedOutCount),
		UnavailableCount:           int(s.UnavailableCount),
		MalformedCount:             int(s.MalformedCount),
		ZeroCreditFailureCount:     int(s.ZeroCreditFailureCount),
		IncompleteCount:            int(s.IncompleteCount),
	}, nil
}

// CompareTwins computes lost service and windowed positive service deficits
// between paired healthy and damaged EpisodeReports. If windowSize <= 0, the
// protocol.md default of 20 probes per window is used.
func CompareTwins(healthy, damaged EpisodeReport, windowSize int) (TwinComparison, error) {
	if len(healthy.ProbeGrades) > 512 || len(damaged.ProbeGrades) > 512 {
		return TwinComparison{}, fmt.Errorf("%w: paired probe count exceeds limit 512", ErrInvalidInput)
	}
	hMeta := make([]graderw5.TwinProbeMeta, len(healthy.ProbeGrades))
	for i, g := range healthy.ProbeGrades {
		if !utf8.ValidString(g.ProbeID) || len(g.ProbeID) > 256 {
			return TwinComparison{}, fmt.Errorf("%w: invalid healthy probe_id", ErrInvalidInput)
		}
		hMeta[i] = graderw5.TwinProbeMeta{
			ProbeId:            g.ProbeID,
			Useful:             int64(g.Useful),
			RequiredPostDamage: g.RequiredPostDamage,
		}
	}
	dMeta := make([]graderw5.TwinProbeMeta, len(damaged.ProbeGrades))
	for i, g := range damaged.ProbeGrades {
		if !utf8.ValidString(g.ProbeID) || len(g.ProbeID) > 256 {
			return TwinComparison{}, fmt.Errorf("%w: invalid damaged probe_id", ErrInvalidInput)
		}
		dMeta[i] = graderw5.TwinProbeMeta{
			ProbeId:            g.ProbeID,
			Useful:             int64(g.Useful),
			RequiredPostDamage: g.RequiredPostDamage,
		}
	}

	res, err := graderw5.TryCompareTwins(hMeta, dMeta, false, int64(windowSize))
	if err != nil {
		return TwinComparison{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if !res.Ok {
		return TwinComparison{}, mapGraderError(res.Err)
	}
	c := res.Val
	defs := make([]int, len(c.WindowDeficits))
	for i, v := range c.WindowDeficits {
		defs[i] = int(v)
	}
	return TwinComparison{
		TotalPairedProbes:       int(c.TotalPairedProbes),
		HealthyUsefulCount:      int(c.HealthyUsefulCount),
		DamagedUsefulCount:      int(c.DamagedUsefulCount),
		LostService:             int(c.LostService),
		SignedUsefulDelta:       int(c.SignedUsefulDelta),
		ProbeLostCount:          int(c.ProbeLostCount),
		WindowSize:              int(c.WindowSize),
		WindowDeficits:          defs,
		WindowedPositiveDeficit: int(c.WindowedPositiveDeficit),
		PreDamageHealthyUseful:  int(c.PreDamageHealthyUseful),
		PreDamageDamagedUseful:  int(c.PreDamageDamagedUseful),
		PreDamageLostService:    int(c.PreDamageLostService),
		PreDamageRetentionRate:  c.PreDamageRetentionRate,
		PostDamageHealthyUseful: int(c.PostDamageHealthyUseful),
		PostDamageDamagedUseful: int(c.PostDamageDamagedUseful),
		PostDamageLostService:   int(c.PostDamageLostService),
		PostDamageRetentionRate: c.PostDamageRetentionRate,
	}, nil
}

func buildAvailabilityMap(obs []spec.Observation, avail, unavail map[string]bool) map[string]bool {
	hasObs := len(obs) > 0
	hasExplicit := avail != nil
	if !hasObs && !hasExplicit {
		return nil
	}
	world := make(map[string]bool, len(obs)+len(avail))
	if hasObs {
		for _, o := range obs {
			world[o.ID] = o.Status == spec.ObsAvailable
		}
		if hasExplicit {
			for id := range world {
				world[id] = world[id] && avail[id]
			}
		}
	} else {
		for id, ok := range avail {
			if ok {
				world[id] = true
			}
		}
	}
	for id, bad := range unavail {
		if bad {
			if _, ok := world[id]; ok {
				world[id] = false
			}
		}
	}
	return world
}
