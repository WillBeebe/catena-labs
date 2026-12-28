package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Sentinel errors returned by the strict bounded JSON codec.
var (
	ErrEmptyInput       = errors.New("wire: empty JSON input")
	ErrRecordTooLarge   = errors.New("wire: record exceeds MaxRecordBytes")
	ErrInvalidUTF8      = errors.New("wire: invalid UTF-8")
	ErrMaxDepthExceeded = errors.New("wire: JSON depth exceeds MaxJSONDepth")
	ErrDuplicateKey     = errors.New("wire: duplicate JSON object key")
	ErrUnknownField     = errors.New("wire: unknown JSON field")
	ErrMissingField     = errors.New("wire: missing required JSON field")
	ErrNonIntegerNumber = errors.New("wire: non-integer JSON number")
	ErrTrailingJSON     = errors.New("wire: trailing data after JSON value")
	ErrUnexpectedNull   = errors.New("wire: unexpected null value")
)

type astKind uint8

const (
	astNull astKind = iota
	astBool
	astNumber
	astString
	astArray
	astObject
)

type astEntry struct {
	key string
	val astNode
}

type astNode struct {
	kind   astKind
	b      bool
	num    json.Number
	str    string
	arr    []astNode
	obj    []astEntry
	objMap map[string]astNode
}

// DigestBytes returns the lowercase 64-hex SHA-256 digest of b.
func DigestBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// CanonicalMarshal validates v (rejecting floating-point Go values and running Validate
// if v implements Validator), marshals v, parses the complete marshaled JSON with the
// strict bounded AST parser (enforcing integer-only numbers, no duplicate keys, UTF-8,
// and combined depth <= MaxJSONDepth), and re-encodes with deterministically sorted keys
// at every object level, enforcing MaxRecordBytes with no trailing newline.
func CanonicalMarshal(v any) ([]byte, error) {
	if v == nil {
		return nil, errors.New("wire: cannot marshal nil")
	}
	if err := rejectFloatsReflect(reflect.ValueOf(v), 0); err != nil {
		return nil, err
	}
	if val, ok := v.(Validator); ok {
		if err := val.Validate(); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("wire: canonical marshal: %w", err)
	}
	if len(raw) > MaxRecordBytes {
		return nil, fmt.Errorf("%w: %d > %d", ErrRecordTooLarge, len(raw), MaxRecordBytes)
	}
	if !utf8.Valid(raw) {
		return nil, ErrInvalidUTF8
	}
	root, err := parseStrictAST(raw)
	if err != nil {
		return nil, err
	}
	out, err := marshalASTCanonical(root)
	if err != nil {
		return nil, fmt.Errorf("wire: canonical marshal: %w", err)
	}
	if len(out) > MaxRecordBytes {
		return nil, fmt.Errorf("%w: %d > %d", ErrRecordTooLarge, len(out), MaxRecordBytes)
	}
	return out, nil
}

// CanonicalSHA256 returns the lowercase 64-hex SHA-256 digest of CanonicalMarshal(v).
func CanonicalSHA256(v any) (string, error) {
	b, err := CanonicalMarshal(v)
	if err != nil {
		return "", err
	}
	return DigestBytes(b), nil
}

// DecodeStrict parses data as a strict bounded Decathlon v1 JSON object into dst and validates it.
func DecodeStrict(data []byte, dst Validator) error {
	if dst == nil {
		return errors.New("wire: nil destination")
	}
	if err := DecodeStrictValue(data, dst); err != nil {
		return err
	}
	return dst.Validate()
}

// DecodeStrictValue parses data strictly into dst (a non-nil pointer to a concrete struct)
// enforcing UTF-8, MaxRecordBytes, MaxJSONDepth, no duplicate keys, integer-only numbers,
// exact case-sensitive struct tags, non-null invariants, and no trailing JSON.
func DecodeStrictValue(data []byte, dst any) error {
	if len(data) == 0 {
		return ErrEmptyInput
	}
	if len(data) > MaxRecordBytes {
		return fmt.Errorf("%w: %d > %d", ErrRecordTooLarge, len(data), MaxRecordBytes)
	}
	if !utf8.Valid(data) {
		return ErrInvalidUTF8
	}
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errors.New("wire: dst must be a non-nil pointer")
	}

	root, err := parseStrictAST(data)
	if err != nil {
		return err
	}
	return bindAST(root, rv.Elem())
}

// DecodeKind strictly validates the JSON document and extracts its top-level "kind" string.
func DecodeKind(data []byte) (string, error) {
	if len(data) == 0 {
		return "", ErrEmptyInput
	}
	if len(data) > MaxRecordBytes {
		return "", fmt.Errorf("%w: %d > %d", ErrRecordTooLarge, len(data), MaxRecordBytes)
	}
	if !utf8.Valid(data) {
		return "", ErrInvalidUTF8
	}
	root, err := parseStrictAST(data)
	if err != nil {
		return "", err
	}
	if root.kind != astObject {
		return "", errors.New("wire: top-level JSON value must be an object")
	}
	kv, ok := root.objMap["kind"]
	if !ok {
		return "", fmt.Errorf("%w: kind", ErrMissingField)
	}
	if kv.kind != astString {
		return "", errors.New("wire: kind must be a string")
	}
	return kv.str, nil
}

// UnmarshalRecord strictly decodes any frozen Decathlon v1 wire JSON object by its "kind".
func UnmarshalRecord(data []byte) (Validator, error) {
	kind, err := DecodeKind(data)
	if err != nil {
		return nil, err
	}
	switch kind {
	case KindCase:
		var v Case
		return v, DecodeStrict(data, &v)
	case KindPacket:
		var v Packet
		return v, DecodeStrict(data, &v)
	case KindOracle:
		var v Oracle
		return v, DecodeStrict(data, &v)
	case KindPack:
		var v Pack
		return v, DecodeStrict(data, &v)
	case KindProtocol:
		var v Protocol
		return v, DecodeStrict(data, &v)
	case KindSlot:
		var v Slot
		return v, DecodeStrict(data, &v)
	case KindRouteFacts:
		var v RouteFacts
		return v, DecodeStrict(data, &v)
	case KindGradeFacts:
		var v GradeFacts
		return v, DecodeStrict(data, &v)
	case KindLimit:
		var v Limit
		return v, DecodeStrict(data, &v)
	case KindSubmission:
		var v Submission
		return v, DecodeStrict(data, &v)
	case KindAttempt:
		var v Attempt
		return v, DecodeStrict(data, &v)
	case KindProof:
		var v Proof
		return v, DecodeStrict(data, &v)
	case KindGrade:
		var v Grade
		return v, DecodeStrict(data, &v)
	case KindEvent:
		var v Event
		return v, DecodeStrict(data, &v)
	default:
		return nil, fmt.Errorf("wire: unsupported record kind/version %q", kind)
	}
}

func parseStrictAST(data []byte) (astNode, error) {
	return parseStrictASTAtDepth(data, 0)
}

func parseStrictASTAtDepth(data []byte, baseDepth int) (astNode, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return astNode{}, fmt.Errorf("wire: malformed JSON: %w", err)
	}
	node, err := parseASTToken(dec, tok, baseDepth)
	if err != nil {
		return astNode{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return astNode{}, ErrTrailingJSON
	}
	return node, nil
}

func parseASTToken(dec *json.Decoder, tok json.Token, depth int) (astNode, error) {
	switch t := tok.(type) {
	case nil:
		return astNode{kind: astNull}, nil
	case bool:
		return astNode{kind: astBool, b: t}, nil
	case string:
		return astNode{kind: astString, str: t}, nil
	case json.Number:
		if err := validateIntegerNumber(t); err != nil {
			return astNode{}, err
		}
		return astNode{kind: astNumber, num: t}, nil
	case json.Delim:
		switch t {
		case '{':
			depth++
			if depth > MaxJSONDepth {
				return astNode{}, fmt.Errorf("%w: depth %d > %d", ErrMaxDepthExceeded, depth, MaxJSONDepth)
			}
			var entries []astEntry
			seen := make(map[string]astNode)
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return astNode{}, fmt.Errorf("wire: malformed object key: %w", err)
				}
				key, ok := keyTok.(string)
				if !ok {
					return astNode{}, errors.New("wire: object key must be a string")
				}
				if _, dup := seen[key]; dup {
					return astNode{}, fmt.Errorf("%w: %q", ErrDuplicateKey, key)
				}
				valTok, err := dec.Token()
				if err != nil {
					return astNode{}, fmt.Errorf("wire: malformed value for key %q: %w", key, err)
				}
				valNode, err := parseASTToken(dec, valTok, depth)
				if err != nil {
					return astNode{}, err
				}
				seen[key] = valNode
				entries = append(entries, astEntry{key: key, val: valNode})
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim('}') {
				return astNode{}, errors.New("wire: expected closing '}'")
			}
			return astNode{kind: astObject, obj: entries, objMap: seen}, nil
		case '[':
			depth++
			if depth > MaxJSONDepth {
				return astNode{}, fmt.Errorf("%w: depth %d > %d", ErrMaxDepthExceeded, depth, MaxJSONDepth)
			}
			var items []astNode
			for dec.More() {
				valTok, err := dec.Token()
				if err != nil {
					return astNode{}, fmt.Errorf("wire: malformed array element: %w", err)
				}
				item, err := parseASTToken(dec, valTok, depth)
				if err != nil {
					return astNode{}, err
				}
				items = append(items, item)
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim(']') {
				return astNode{}, errors.New("wire: expected closing ']'")
			}
			return astNode{kind: astArray, arr: items}, nil
		default:
			return astNode{}, fmt.Errorf("wire: unexpected delimiter %q", t)
		}
	default:
		return astNode{}, fmt.Errorf("wire: unexpected JSON token %T", tok)
	}
}

func validateIntegerNumber(n json.Number) error {
	s := n.String()
	if s == "" {
		return ErrNonIntegerNumber
	}
	if strings.ContainsAny(s, ".eE") {
		return fmt.Errorf("%w: %q", ErrNonIntegerNumber, s)
	}
	if _, err := strconv.ParseInt(s, 10, 64); err == nil {
		return nil
	}
	if _, err := strconv.ParseUint(s, 10, 64); err == nil {
		return nil
	}
	return fmt.Errorf("%w: integer overflow %q", ErrNonIntegerNumber, s)
}

var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

type structFieldSpec struct {
	index     int
	jsonName  string
	omitEmpty bool
}

func structFields(rt reflect.Type) ([]structFieldSpec, map[string]structFieldSpec) {
	specs := make([]structFieldSpec, 0, rt.NumField())
	byName := make(map[string]structFieldSpec, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := f.Name
		omitEmpty := false
		if tag != "" {
			parts := strings.Split(tag, ",")
			if parts[0] != "" {
				name = parts[0]
			}
			if slices.Contains(parts[1:], "omitempty") {
				omitEmpty = true
			}
		}
		spec := structFieldSpec{index: i, jsonName: name, omitEmpty: omitEmpty}
		specs = append(specs, spec)
		byName[name] = spec
	}
	return specs, byName
}

func bindAST(node astNode, dst reflect.Value) error {
	if dst.Type() == rawMessageType {
		if node.kind == astNull {
			return fmt.Errorf("%w for json.RawMessage", ErrUnexpectedNull)
		}
		canon, err := marshalASTCanonical(node)
		if err != nil {
			return err
		}
		dst.SetBytes(canon)
		return nil
	}

	if dst.Kind() == reflect.Pointer {
		if node.kind == astNull {
			dst.Set(reflect.Zero(dst.Type()))
			return nil
		}
		elem := reflect.New(dst.Type().Elem())
		if err := bindAST(node, elem.Elem()); err != nil {
			return err
		}
		dst.Set(elem)
		return nil
	}

	if node.kind == astNull {
		return fmt.Errorf("%w for non-nullable %s", ErrUnexpectedNull, dst.Type())
	}

	switch dst.Kind() {
	case reflect.Struct:
		if node.kind != astObject {
			return fmt.Errorf("wire: expected JSON object for %s", dst.Type())
		}
		specs, byName := structFields(dst.Type())
		for _, entry := range node.obj {
			spec, ok := byName[entry.key]
			if !ok {
				return fmt.Errorf("%w: %q on %s", ErrUnknownField, entry.key, dst.Type().Name())
			}
			if err := bindAST(entry.val, dst.Field(spec.index)); err != nil {
				return fmt.Errorf("%s.%s: %w", dst.Type().Name(), entry.key, err)
			}
		}
		for _, spec := range specs {
			if spec.omitEmpty {
				continue
			}
			if _, ok := node.objMap[spec.jsonName]; !ok {
				return fmt.Errorf("%w: %q on %s", ErrMissingField, spec.jsonName, dst.Type().Name())
			}
		}
		return nil

	case reflect.Slice:
		if dst.Type().Elem().Kind() == reflect.Uint8 {
			if node.kind != astString {
				return errors.New("wire: expected base64 string for []byte")
			}
			raw, err := base64.StdEncoding.DecodeString(node.str)
			if err != nil {
				return fmt.Errorf("wire: invalid base64 for []byte: %w", err)
			}
			dst.SetBytes(raw)
			return nil
		}
		if node.kind != astArray {
			return fmt.Errorf("wire: expected JSON array for %s", dst.Type())
		}
		slice := reflect.MakeSlice(dst.Type(), len(node.arr), len(node.arr))
		for i, item := range node.arr {
			if err := bindAST(item, slice.Index(i)); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
		dst.Set(slice)
		return nil

	case reflect.Map:
		if dst.Type().Key().Kind() != reflect.String {
			return fmt.Errorf("wire: unsupported map key kind %s", dst.Type().Key())
		}
		if node.kind != astObject {
			return fmt.Errorf("wire: expected JSON object for %s", dst.Type())
		}
		m := reflect.MakeMapWithSize(dst.Type(), len(node.obj))
		for _, entry := range node.obj {
			val := reflect.New(dst.Type().Elem()).Elem()
			if err := bindAST(entry.val, val); err != nil {
				return fmt.Errorf("[%q]: %w", entry.key, err)
			}
			m.SetMapIndex(reflect.ValueOf(entry.key), val)
		}
		dst.Set(m)
		return nil

	case reflect.String:
		if node.kind != astString {
			return fmt.Errorf("wire: expected string, got astKind %d", node.kind)
		}
		dst.SetString(node.str)
		return nil

	case reflect.Bool:
		if node.kind != astBool {
			return fmt.Errorf("wire: expected bool, got astKind %d", node.kind)
		}
		dst.SetBool(node.b)
		return nil

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if node.kind != astNumber {
			return fmt.Errorf("wire: expected integer, got astKind %d", node.kind)
		}
		v, err := strconv.ParseInt(node.num.String(), 10, dst.Type().Bits())
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNonIntegerNumber, err)
		}
		dst.SetInt(v)
		return nil

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if node.kind != astNumber {
			return fmt.Errorf("wire: expected unsigned integer, got astKind %d", node.kind)
		}
		v, err := strconv.ParseUint(node.num.String(), 10, dst.Type().Bits())
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNonIntegerNumber, err)
		}
		dst.SetUint(v)
		return nil

	default:
		return fmt.Errorf("wire: unsupported destination kind %s", dst.Kind())
	}
}

func canonicalizeRawJSON(raw json.RawMessage) (json.RawMessage, error) {
	return canonicalizeRawJSONAtDepth(raw, 0)
}

func canonicalizeRawJSONAtDepth(raw json.RawMessage, baseDepth int) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, ErrEmptyInput
	}
	if len(raw) > MaxRecordBytes {
		return nil, fmt.Errorf("%w: raw field %d > %d", ErrRecordTooLarge, len(raw), MaxRecordBytes)
	}
	if !utf8.Valid(raw) {
		return nil, ErrInvalidUTF8
	}
	node, err := parseStrictASTAtDepth(raw, baseDepth)
	if err != nil {
		return nil, err
	}
	if node.kind == astNull {
		return nil, fmt.Errorf("%w in raw field", ErrUnexpectedNull)
	}
	return marshalASTCanonical(node)
}

func canonicalizeRawObject(raw json.RawMessage) (json.RawMessage, error) {
	return canonicalizeRawObjectAtDepth(raw, 0)
}

func canonicalizeRawObjectAtDepth(raw json.RawMessage, baseDepth int) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, ErrEmptyInput
	}
	if len(raw) > MaxRecordBytes {
		return nil, fmt.Errorf("%w: raw object %d > %d", ErrRecordTooLarge, len(raw), MaxRecordBytes)
	}
	if !utf8.Valid(raw) {
		return nil, ErrInvalidUTF8
	}
	node, err := parseStrictASTAtDepth(raw, baseDepth)
	if err != nil {
		return nil, err
	}
	if node.kind != astObject {
		return nil, errors.New("wire: expected JSON object")
	}
	return marshalASTCanonical(node)
}

func marshalASTCanonical(node astNode) ([]byte, error) {
	v, err := astToCanonicalInterface(node)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func astToCanonicalInterface(node astNode) (any, error) {
	switch node.kind {
	case astNull:
		return nil, nil
	case astBool:
		return node.b, nil
	case astString:
		return node.str, nil
	case astNumber:
		return node.num, nil
	case astArray:
		out := make([]any, len(node.arr))
		for i, item := range node.arr {
			v, err := astToCanonicalInterface(item)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case astObject:
		// encoding/json sorts string keys of map[string]any deterministically.
		out := make(map[string]any, len(node.obj))
		for _, entry := range node.obj {
			v, err := astToCanonicalInterface(entry.val)
			if err != nil {
				return nil, err
			}
			out[entry.key] = v
		}
		return out, nil
	default:
		return nil, fmt.Errorf("wire: unknown AST kind %d", node.kind)
	}
}

func rejectFloatsReflect(rv reflect.Value, depth int) error {
	if !rv.IsValid() {
		return nil
	}
	if depth > MaxJSONDepth*2 {
		return ErrMaxDepthExceeded
	}
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		return fmt.Errorf("%w: floating-point Go type %s is forbidden", ErrNonIntegerNumber, rv.Type())
	case reflect.Complex64, reflect.Complex128:
		return fmt.Errorf("%w: complex Go type %s is forbidden", ErrNonIntegerNumber, rv.Type())
	case reflect.Interface, reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return rejectFloatsReflect(rv.Elem(), depth+1)
	case reflect.Struct:
		rt := rv.Type()
		for i := 0; i < rv.NumField(); i++ {
			f := rt.Field(i)
			if !f.IsExported() || f.Tag.Get("json") == "-" {
				continue
			}
			if err := rejectFloatsReflect(rv.Field(i), depth+1); err != nil {
				return fmt.Errorf("%s.%s: %w", rt.Name(), f.Name, err)
			}
		}
		return nil
	case reflect.Slice, reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return nil
		}
		for i := 0; i < rv.Len(); i++ {
			if err := rejectFloatsReflect(rv.Index(i), depth+1); err != nil {
				return err
			}
		}
		return nil
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() {
			if err := rejectFloatsReflect(iter.Value(), depth+1); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

// ParseDecimalScaled is a bounded numeric adapter that parses an ASCII decimal string
// (optional '-', digits, optional '.' and fractional digits, no exponent/whitespace)
// into a fixed-point int64 scaled by 10^scale (0 <= scale <= 6).
func ParseDecimalScaled(s string, scale int) (int64, error) {
	if scale < 0 || scale > 6 {
		return 0, fmt.Errorf("wire: decimal scale %d out of bounds [0, 6]", scale)
	}
	if s == "" || len(s) > 32 {
		return 0, fmt.Errorf("wire: invalid decimal string %q", s)
	}
	neg := false
	raw := s
	if raw[0] == '-' {
		neg = true
		raw = raw[1:]
		if raw == "" {
			return 0, fmt.Errorf("wire: invalid decimal string %q", s)
		}
	}
	whole, frac, hasDot := strings.Cut(raw, ".")
	if hasDot && strings.Contains(frac, ".") {
		return 0, fmt.Errorf("wire: multiple decimal points in %q", s)
	}
	if whole == "" && frac == "" {
		return 0, fmt.Errorf("wire: invalid decimal string %q", s)
	}
	if len(frac) > scale {
		return 0, fmt.Errorf("wire: decimal %q exceeds scale %d", s, scale)
	}
	for i := 0; i < len(whole); i++ {
		if whole[i] < '0' || whole[i] > '9' {
			return 0, fmt.Errorf("wire: non-digit in decimal %q", s)
		}
	}
	for i := 0; i < len(frac); i++ {
		if frac[i] < '0' || frac[i] > '9' {
			return 0, fmt.Errorf("wire: non-digit in decimal %q", s)
		}
	}
	var wholeVal uint64
	if whole != "" {
		v, err := strconv.ParseUint(whole, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("wire: decimal overflow in %q", s)
		}
		wholeVal = v
	}
	mult := uint64(1)
	for i := 0; i < scale; i++ {
		mult *= 10
	}
	if wholeVal > uint64(math.MaxInt64)/mult {
		return 0, fmt.Errorf("wire: decimal overflow in %q", s)
	}
	total := wholeVal * mult
	if frac != "" {
		padded := frac + strings.Repeat("0", scale-len(frac))
		fracVal, err := strconv.ParseUint(padded, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("wire: decimal overflow in %q", s)
		}
		if total > uint64(math.MaxInt64)-fracVal {
			return 0, fmt.Errorf("wire: decimal overflow in %q", s)
		}
		total += fracVal
	}
	if neg {
		return -int64(total), nil
	}
	return int64(total), nil
}
