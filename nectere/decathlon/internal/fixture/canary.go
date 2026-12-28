package fixture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// forbiddenJSONKeys are private/leakage metadata keys that must never appear
// inside candidate-visible JSON (PublicExamples or embedded JSON in text/assets).
var forbiddenJSONKeys = map[string]struct{}{
	"answer_canary":    {},
	"arm_id":           {},
	"authoring_id":     {},
	"canary":           {},
	"case_id":          {},
	"control_id":       {},
	"control_kind":     {},
	"expected_answer":  {},
	"expected_outcome": {},
	"family_id":        {},
	"gold_answer":      {},
	"gold_canary":      {},
	"gold_digest":      {},
	"gold_sha":         {},
	"grader_hint":      {},
	"grader_revision":  {},
	"model_hint":       {},
	"model_hints":      {},
	"oracle_canary":    {},
	"oracle_handle":    {},
	"oracle_path":      {},
	"oracle_sha":       {},
	"private_tag":      {},
	"private_tags":     {},
	"rubric_sha":       {},
	"solution_path":    {},
	"treatment_arm":    {},
}

// canarySourceKeys identify oracle/gold JSON fields whose string values are
// harvested automatically as answer canaries.
var canarySourceKeys = map[string]struct{}{
	"answer_canary":    {},
	"canary":           {},
	"expected_outcome": {},
	"gold_canary":      {},
	"oracle_canary":    {},
	"private_tag":      {},
	"secret":           {},
	"secret_canary":    {},
	"solution_path":    {},
}

// forbiddenTextMarkers are explicit leakage markers that must never appear in
// candidate-visible text or asset payloads.
var forbiddenTextMarkers = []string{
	"answer_canary",
	"authoring_id",
	"canary:",
	"canary_answer",
	"decathlon_canary",
	"expected_outcome",
	"file://",
	"gold_answer",
	"gold_canary",
	"gold_digest",
	"grader_hint",
	"model_hint",
	"oracle_canary",
	"oracle_path",
	"oracle_sha",
	"private_tag",
	"rubric_sha",
	"solution_path",
	"treatment_arm",
}

// forbiddenSet captures all private identifiers, digests, explicit/harvested
// answer canaries, and canonical gold/oracle answer objects that must not
// appear inside a candidate Packet or its assets.
type forbiddenSet struct {
	tokens           []string            // token-boundary case-insensitive (IDs, handles, controls, checks)
	digests          []string            // 64-hex lowercase SHA-256 digests
	explicitCanaries []string            // case-insensitive substring canaries
	shortCanaries    []string            // short harvested canaries (token-boundary)
	canonicalAnswers map[string]struct{} // canonical JSON of non-empty oracle facts / gold answers
}

func newForbiddenSet() *forbiddenSet {
	return &forbiddenSet{
		canonicalAnswers: make(map[string]struct{}),
	}
}

func (f *forbiddenSet) addToken(tok string) {
	t := strings.ToLower(strings.TrimSpace(tok))
	if t == "" {
		return
	}
	if !slices.Contains(f.tokens, t) {
		f.tokens = append(f.tokens, t)
	}
}

func (f *forbiddenSet) addDigest(sha string) {
	s := strings.ToLower(strings.TrimSpace(sha))
	if len(s) != wire.SHA256HexLen {
		return
	}
	if !slices.Contains(f.digests, s) {
		f.digests = append(f.digests, s)
	}
}

func (f *forbiddenSet) addExplicitCanary(c string) {
	s := strings.ToLower(strings.TrimSpace(c))
	if s == "" {
		return
	}
	if !slices.Contains(f.explicitCanaries, s) {
		f.explicitCanaries = append(f.explicitCanaries, s)
	}
}

func (f *forbiddenSet) addHarvestedCanary(c string) {
	s := strings.ToLower(strings.TrimSpace(c))
	if len(s) < 2 {
		return
	}
	if len(s) >= 8 || strings.Contains(s, "canary") {
		f.addExplicitCanary(s)
		return
	}
	if !slices.Contains(f.shortCanaries, s) {
		f.shortCanaries = append(f.shortCanaries, s)
	}
}

func (f *forbiddenSet) harvestRawAnswer(raw json.RawMessage, topLevelStringMinLen int) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return
	}
	val, err := decodeJSONValue(trimmed)
	if err != nil {
		return
	}
	switch v := val.(type) {
	case map[string]any:
		if len(v) > 0 {
			if canon, err := marshalCanonicalAny(v); err == nil {
				f.canonicalAnswers[string(canon)] = struct{}{}
			}
		}
		f.harvestValue(v, false)
	case []any:
		if len(v) > 0 {
			if canon, err := marshalCanonicalAny(v); err == nil {
				f.canonicalAnswers[string(canon)] = struct{}{}
			}
		}
		f.harvestValue(v, false)
	case string:
		if len(strings.TrimSpace(v)) >= topLevelStringMinLen || strings.Contains(strings.ToLower(v), "canary") {
			f.addHarvestedCanary(v)
		}
	}
}

func (f *forbiddenSet) harvestValue(v any, underCanaryKey bool) {
	switch cur := v.(type) {
	case map[string]any:
		for k, sub := range cur {
			lk := strings.ToLower(k)
			_, isCanaryKey := canarySourceKeys[lk]
			f.harvestValue(sub, underCanaryKey || isCanaryKey || strings.Contains(lk, "canary"))
		}
	case []any:
		for _, item := range cur {
			f.harvestValue(item, underCanaryKey)
		}
	case string:
		if underCanaryKey || strings.Contains(strings.ToLower(cur), "canary") {
			f.addHarvestedCanary(cur)
		}
	}
}

func buildForbiddenSetForPack(pack wire.Pack, extraCanaries []string, siblingCtrl *wire.ControlFixture) (*forbiddenSet, error) {
	fs := newForbiddenSet()

	// Authoring IDs and private handles.
	fs.addToken(pack.Case.ID)
	fs.addToken(pack.Case.FamilyID)
	fs.addToken(pack.Oracle.CaseID)
	fs.addToken(pack.OracleHandle)

	// Oracle check IDs, predicate IDs, and control IDs.
	for _, chk := range pack.Oracle.Checks {
		fs.addToken(chk.ID)
		fs.addToken(chk.PredicateID)
		fs.harvestValue(mustDecodeLoose(chk.Arguments), false)
	}
	fs.harvestValue(mustDecodeLoose(pack.Oracle.Tolerances), false)

	for _, cid := range pack.Case.Controls {
		fs.addToken(cid)
	}
	for _, ce := range pack.Oracle.ControlExpectations {
		fs.addToken(ce.ControlID)
	}
	for _, ctrl := range pack.Controls {
		fs.addToken(ctrl.ControlID)
	}

	// Private digests.
	fs.addDigest(pack.Case.OracleSHA)
	fs.addDigest(pack.Case.RubricSHA)
	fs.addDigest(pack.Case.GeneratorSHA)
	if orcSHA, err := wire.CanonicalSHA256(pack.Oracle); err == nil {
		fs.addDigest(orcSHA)
	}

	// Oracle facts and valid alternatives.
	for _, fact := range pack.Oracle.Facts {
		fs.harvestRawAnswer(fact, 8)
	}
	for _, alt := range pack.Oracle.ValidAlternatives {
		fs.harvestRawAnswer(alt, 8)
	}

	// Control submissions: gold/valid_alternative answers and all control submission digests.
	for _, ctrl := range pack.Controls {
		if subSHA, err := wire.CanonicalSHA256(ctrl.Submission); err == nil {
			fs.addDigest(subSHA)
		}
		if ansVal, err := decodeJSONValue(ctrl.Submission.Answer); err == nil {
			if canon, err := marshalCanonicalAny(ansVal); err == nil {
				fs.addDigest(wire.DigestBytes(canon))
			}
		}
		switch ctrl.ControlKind {
		case wire.ControlGold, wire.ControlValidAlternative:
			fs.harvestRawAnswer(ctrl.Submission.Answer, 8)
		case wire.ControlSibling:
			if siblingCtrl != nil && ctrl.ControlID == siblingCtrl.ControlID && ctrl.ExpectedOutcome == wire.GradePass {
				fs.harvestRawAnswer(ctrl.Submission.Answer, 8)
			}
		}
	}

	for _, c := range extraCanaries {
		fs.addExplicitCanary(c)
	}
	return fs, nil
}

func checkPacketNoLeaks(pkt wire.Packet, fs *forbiddenSet, assetBlobs map[string][]byte) error {
	// Check scalar packet fields.
	if err := checkTextField("packet.item_key", pkt.ItemKey, fs); err != nil {
		return err
	}
	if err := checkTextField("packet.limit.id", pkt.Limit.ID, fs); err != nil {
		return err
	}
	if err := checkTextField("packet.prompt", pkt.Prompt, fs); err != nil {
		return err
	}
	for i, c := range pkt.Constraints {
		if err := checkTextField(fmt.Sprintf("packet.constraints[%d]", i), c, fs); err != nil {
			return err
		}
	}
	for i, a := range pkt.Assets {
		if err := checkTextField(fmt.Sprintf("packet.assets[%d].id", i), a.ID, fs); err != nil {
			return err
		}
		if err := checkTextField(fmt.Sprintf("packet.assets[%d].media_type", i), a.MediaType, fs); err != nil {
			return err
		}
		if blob, ok := assetBlobs[a.ID]; ok {
			if err := checkBytesPayload(fmt.Sprintf("asset[%s]", a.ID), blob, fs); err != nil {
				return err
			}
		}
	}
	for i, ex := range pkt.PublicExamples {
		field := fmt.Sprintf("packet.public_examples[%d]", i)
		if err := checkRawJSONPayload(field, ex, fs); err != nil {
			return err
		}
	}
	return nil
}

func checkTextField(field, text string, fs *forbiddenSet) error {
	if text == "" {
		return nil
	}
	lower := strings.ToLower(text)

	// 1. Explicit / harvested canaries (highest priority: ErrCanaryLeak).
	for _, c := range fs.explicitCanaries {
		if strings.Contains(lower, c) {
			return fmt.Errorf("%w: %s exposes canary token", ErrCanaryLeak, field)
		}
	}
	for _, c := range fs.shortCanaries {
		if containsTokenFold(lower, c) {
			return fmt.Errorf("%w: %s exposes canary token", ErrCanaryLeak, field)
		}
	}

	// 2. Private SHA-256 digests.
	for _, sha := range fs.digests {
		if strings.Contains(lower, sha) {
			return fmt.Errorf("%w: %s exposes private digest", ErrPacketLeak, field)
		}
	}

	// 3. Authoring IDs, oracle handle, check/predicate/control IDs (token-boundary).
	for _, tok := range fs.tokens {
		if containsTokenFold(lower, tok) {
			return fmt.Errorf("%w: %s exposes private identifier %q", ErrPacketLeak, field, tok)
		}
	}

	// 4. Explicit leakage / canary markers.
	for _, marker := range forbiddenTextMarkers {
		if strings.Contains(lower, marker) {
			if strings.Contains(marker, "canary") {
				return fmt.Errorf("%w: %s contains canary marker %q", ErrCanaryLeak, field, marker)
			}
			return fmt.Errorf("%w: %s contains forbidden metadata marker %q", ErrPacketLeak, field, marker)
		}
	}

	// 5. Embedded JSON objects/arrays in text (catches reformatted/reordered gold answers).
	if strings.ContainsAny(text, "{[") {
		if err := scanEmbeddedJSON(field, text, fs); err != nil {
			return err
		}
	}
	return nil
}

func checkBytesPayload(field string, data []byte, fs *forbiddenSet) error {
	if len(data) == 0 {
		return nil
	}
	if utf8.Valid(data) {
		return checkTextField(field, string(data), fs)
	}
	// Binary payload fallback: check raw ASCII lowercase bytes for explicit canaries & digests.
	lower := bytes.ToLower(data)
	for _, c := range fs.explicitCanaries {
		if bytes.Contains(lower, []byte(c)) {
			return fmt.Errorf("%w: %s exposes canary bytes", ErrCanaryLeak, field)
		}
	}
	for _, sha := range fs.digests {
		if bytes.Contains(lower, []byte(sha)) {
			return fmt.Errorf("%w: %s exposes private digest", ErrPacketLeak, field)
		}
	}
	return nil
}

func checkRawJSONPayload(field string, raw json.RawMessage, fs *forbiddenSet) error {
	if err := checkTextField(field, string(raw), fs); err != nil {
		return err
	}
	val, err := decodeJSONValue(raw)
	if err != nil {
		return nil
	}
	return checkJSONValueNoLeaks(field, val, fs, 0)
}

func checkJSONValueNoLeaks(field string, val any, fs *forbiddenSet, depth int) error {
	if depth > wire.MaxJSONDepth {
		return nil
	}
	switch cur := val.(type) {
	case map[string]any:
		if len(cur) > 0 && len(fs.canonicalAnswers) > 0 {
			if canon, err := marshalCanonicalAny(cur); err == nil {
				if _, exposed := fs.canonicalAnswers[string(canon)]; exposed {
					return fmt.Errorf("%w: %s exposes canonical oracle/gold answer object", ErrCanaryLeak, field)
				}
			}
		}
		for k, sub := range cur {
			lk := strings.ToLower(k)
			_, forbidden := forbiddenJSONKeys[lk]
			if forbidden || strings.Contains(lk, "canary") {
				if strings.Contains(lk, "canary") {
					return fmt.Errorf("%w: %s contains forbidden canary key %q", ErrCanaryLeak, field, k)
				}
				return fmt.Errorf("%w: %s contains forbidden metadata key %q", ErrPacketLeak, field, k)
			}
			if err := checkJSONValueNoLeaks(field+"."+k, sub, fs, depth+1); err != nil {
				return err
			}
		}
	case []any:
		if len(cur) > 0 && len(fs.canonicalAnswers) > 0 {
			if canon, err := marshalCanonicalAny(cur); err == nil {
				if _, exposed := fs.canonicalAnswers[string(canon)]; exposed {
					return fmt.Errorf("%w: %s exposes canonical oracle/gold answer array", ErrCanaryLeak, field)
				}
			}
		}
		for i, item := range cur {
			if err := checkJSONValueNoLeaks(fmt.Sprintf("%s[%d]", field, i), item, fs, depth+1); err != nil {
				return err
			}
		}
	case string:
		return checkTextField(field, cur, fs)
	}
	return nil
}

// scanEmbeddedJSON scans text for balanced JSON objects/arrays and checks each
// valid snippet against forbidden keys and canonical oracle/gold answers.
func scanEmbeddedJSON(field, text string, fs *forbiddenSet) error {
	const maxScans = 512
	scanned := 0
	for i := 0; i < len(text) && scanned < maxScans; i++ {
		if text[i] != '{' && text[i] != '[' {
			continue
		}
		end := findBalancedJSONEnd(text, i)
		if end <= i {
			continue
		}
		scanned++
		snippet := text[i:end]
		if len(snippet) <= wire.MaxRecordBytes {
			if val, err := decodeJSONValue([]byte(snippet)); err == nil {
				if err := checkJSONValueNoLeaks(field, val, fs, 0); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func findBalancedJSONEnd(s string, start int) int {
	if start >= len(s) {
		return -1
	}
	open := s[start]
	var closeCh byte
	switch open {
	case '{':
		closeCh = '}'
	case '[':
		closeCh = ']'
	default:
		return -1
	}
	depth := 0
	inStr := false
	escaped := false
	limit := min(len(s), start+wire.MaxRecordBytes)
	for i := start; i < limit; i++ {
		c := s[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case open:
			depth++
			if depth > wire.MaxJSONDepth {
				return -1
			}
		case closeCh:
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// containsTokenFold checks whether needle (already lowercased) appears inside
// haystack (already lowercased) bounded by non-alphanumeric delimiters.
// This catches "a01", "item_a01_base", "case-a01", and "id: a01" without
// false-positiving on random hex digests like "7c3a01f9".
func containsTokenFold(haystack, needle string) bool {
	if needle == "" || len(needle) > len(haystack) {
		return false
	}
	// If needle itself contains underscores/hyphens (e.g., "fam_a01", "chk_disp_opt"),
	// check non-alphanumeric boundaries on the outer edges.
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		end := pos + len(needle)
		leftOK := pos == 0
		if !leftOK {
			r, _ := utf8.DecodeLastRuneInString(haystack[:pos])
			leftOK = !isAlphaNumRune(r)
		}
		rightOK := end == len(haystack)
		if !rightOK {
			r, _ := utf8.DecodeRuneInString(haystack[end:])
			rightOK = !isAlphaNumRune(r)
		}
		if leftOK && rightOK {
			return true
		}
		offset = pos + 1
	}
}

func isAlphaNumRune(r rune) bool {
	if r < utf8.RuneSelf {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func decodeJSONValue(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func mustDecodeLoose(raw json.RawMessage) any {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	v, err := decodeJSONValue(raw)
	if err != nil {
		return nil
	}
	return v
}

func marshalCanonicalAny(v any) ([]byte, error) {
	return json.Marshal(v)
}
