package grade

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// MatchSourcePrimary indicates the submission matched an oracle primary fact.
	MatchSourcePrimary = "primary"
	// MatchSourceValidAlternative indicates the submission matched an oracle valid alternative.
	MatchSourceValidAlternative = "valid_alternative"
)

// Sentinel errors for valid alternative matching.
var (
	ErrAnswerKindMismatch = errors.New("grade: submission answer_kind does not match oracle")
	ErrAnswerTooLarge     = errors.New("grade: answer exceeds MaxInlineAnswerBytes")
)

// MatchOptions configures equivalence rules during valid alternative matching.
// Object keys are always normalized order-independently while strictly rejecting
// duplicate keys, floats, trailing JSON, invalid UTF-8, and excessive depth.
type MatchOptions struct {
	// UnorderedArrayFields optionally lists JSON object field names whose array
	// values are compared as order-independent multisets (sorted by canonical
	// element bytes). When empty, array ordering is preserved strictly.
	UnorderedArrayFields []string
}

// AlternativeMatch reports the deterministic result of matching a candidate
// answer against primary oracle answers and valid alternatives.
type AlternativeMatch struct {
	Matched      bool   `json:"matched"`
	Source       string `json:"source"`
	Index        int    `json:"index"`
	CanonicalSHA string `json:"canonical_sha"`
}

// CanonicalizeAnswer strictly parses and canonicalizes an inline JSON answer,
// enforcing MaxInlineAnswerBytes, valid UTF-8, non-null, integer-only numbers,
// no duplicate keys at any depth, MaxJSONDepth, and deterministic sorted keys.
func CanonicalizeAnswer(raw json.RawMessage) ([]byte, error) {
	return CanonicalizeAnswerWithOptions(raw, MatchOptions{})
}

// CanonicalizeAnswerWithOptions strictly parses and canonicalizes an inline
// JSON answer, optionally sorting elements of declared order-independent array
// fields by their canonical JSON encoding.
func CanonicalizeAnswerWithOptions(raw json.RawMessage, opts MatchOptions) ([]byte, error) {
	if len(raw) > wire.MaxInlineAnswerBytes {
		return nil, fmt.Errorf("%w: %d > %d", ErrAnswerTooLarge, len(raw), wire.MaxInlineAnswerBytes)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, wire.ErrEmptyInput
	}
	if !utf8.Valid(raw) {
		return nil, wire.ErrInvalidUTF8
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, fmt.Errorf("%w: answer must not be null", wire.ErrUnexpectedNull)
	}

	// Delegate strict AST validation (duplicate keys, integer-only numbers,
	// depth <= MaxJSONDepth, trailing JSON, sorted keys) to wire.CanonicalMarshal.
	canon, err := wire.CanonicalMarshal(json.RawMessage(trimmed))
	if err != nil {
		return nil, err
	}
	if len(canon) > wire.MaxInlineAnswerBytes {
		return nil, fmt.Errorf("%w: canonical size %d > %d", ErrAnswerTooLarge, len(canon), wire.MaxInlineAnswerBytes)
	}
	if len(opts.UnorderedArrayFields) == 0 {
		return canon, nil
	}

	unordered := make(map[string]struct{}, len(opts.UnorderedArrayFields))
	for _, field := range opts.UnorderedArrayFields {
		if field == "" {
			return nil, errors.New("grade: empty field name in UnorderedArrayFields")
		}
		unordered[field] = struct{}{}
	}

	dec := json.NewDecoder(bytes.NewReader(canon))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, fmt.Errorf("grade: normalize canonical answer: %w", err)
	}
	normalized, err := normalizeUnorderedArrays(val, unordered, 0)
	if err != nil {
		return nil, err
	}
	out, err := wire.CanonicalMarshal(normalized)
	if err != nil {
		return nil, err
	}
	if len(out) > wire.MaxInlineAnswerBytes {
		return nil, fmt.Errorf("%w: normalized size %d > %d", ErrAnswerTooLarge, len(out), wire.MaxInlineAnswerBytes)
	}
	return out, nil
}

// MatchValidAlternative checks whether submissionAnswer strictly canonicalizes
// and equals any entry in primary or alternatives under default canonical key
// ordering (rejecting duplicate keys and malformed payloads).
func MatchValidAlternative(submissionAnswer json.RawMessage, primary, alternatives []json.RawMessage) (AlternativeMatch, error) {
	return MatchValidAlternativeWithOptions(submissionAnswer, primary, alternatives, MatchOptions{})
}

// MatchValidAlternativeWithOptions checks whether submissionAnswer matches any
// primary or valid alternative answer under opts.
func MatchValidAlternativeWithOptions(
	submissionAnswer json.RawMessage,
	primary []json.RawMessage,
	alternatives []json.RawMessage,
	opts MatchOptions,
) (AlternativeMatch, error) {
	subCanon, err := CanonicalizeAnswerWithOptions(submissionAnswer, opts)
	if err != nil {
		return AlternativeMatch{}, fmt.Errorf("submission answer: %w", err)
	}
	subSHA := wire.DigestBytes(subCanon)

	// Validate all primary and alternative candidates fail-closed so corrupt
	// oracle definitions are never masked by an earlier match.
	primaryCanon := make([][]byte, len(primary))
	for i, p := range primary {
		c, err := CanonicalizeAnswerWithOptions(p, opts)
		if err != nil {
			return AlternativeMatch{}, fmt.Errorf("primary[%d]: %w", i, err)
		}
		primaryCanon[i] = c
	}
	altCanon := make([][]byte, len(alternatives))
	for i, a := range alternatives {
		c, err := CanonicalizeAnswerWithOptions(a, opts)
		if err != nil {
			return AlternativeMatch{}, fmt.Errorf("valid_alternatives[%d]: %w", i, err)
		}
		altCanon[i] = c
	}

	for i, c := range primaryCanon {
		if bytes.Equal(subCanon, c) {
			return AlternativeMatch{
				Matched:      true,
				Source:       MatchSourcePrimary,
				Index:        i,
				CanonicalSHA: subSHA,
			}, nil
		}
	}
	for i, c := range altCanon {
		if bytes.Equal(subCanon, c) {
			return AlternativeMatch{
				Matched:      true,
				Source:       MatchSourceValidAlternative,
				Index:        i,
				CanonicalSHA: subSHA,
			}, nil
		}
	}
	return AlternativeMatch{
		Matched:      false,
		Source:       "",
		Index:        -1,
		CanonicalSHA: subSHA,
	}, nil
}

// MatchOracleAlternatives matches submission.Answer against oracle.Facts and
// oracle.ValidAlternatives after validating both records and verifying matching
// answer_kind.
func MatchOracleAlternatives(submission wire.Submission, oracle wire.Oracle, opts MatchOptions) (AlternativeMatch, error) {
	if err := submission.Validate(); err != nil {
		return AlternativeMatch{}, fmt.Errorf("submission: %w", err)
	}
	if err := oracle.Validate(); err != nil {
		return AlternativeMatch{}, fmt.Errorf("oracle: %w", err)
	}
	if submission.AnswerKind != oracle.AnswerKind {
		return AlternativeMatch{}, fmt.Errorf("%w: submission=%q oracle=%q", ErrAnswerKindMismatch, submission.AnswerKind, oracle.AnswerKind)
	}
	return MatchValidAlternativeWithOptions(submission.Answer, oracle.Facts, oracle.ValidAlternatives, opts)
}

func normalizeUnorderedArrays(val any, unordered map[string]struct{}, depth int) (any, error) {
	if depth > wire.MaxJSONDepth {
		return nil, wire.ErrMaxDepthExceeded
	}
	switch v := val.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, elem := range v {
			normElem, err := normalizeUnorderedArrays(elem, unordered, depth+1)
			if err != nil {
				return nil, err
			}
			if _, sortArr := unordered[k]; sortArr {
				if arr, ok := normElem.([]any); ok {
					sorted, err := sortCanonicalSlice(arr)
					if err != nil {
						return nil, err
					}
					normElem = sorted
				}
			}
			out[k] = normElem
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, elem := range v {
			normElem, err := normalizeUnorderedArrays(elem, unordered, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = normElem
		}
		return out, nil
	default:
		return v, nil
	}
}

func sortCanonicalSlice(items []any) ([]any, error) {
	type keyed struct {
		canon []byte
		val   any
	}
	entries := make([]keyed, len(items))
	for i, item := range items {
		b, err := wire.CanonicalMarshal(item)
		if err != nil {
			return nil, err
		}
		entries[i] = keyed{canon: b, val: item}
	}
	slices.SortFunc(entries, func(a, b keyed) int {
		return bytes.Compare(a.canon, b.canon)
	})
	out := make([]any, len(entries))
	for i, e := range entries {
		out[i] = e.val
	}
	return out, nil
}
