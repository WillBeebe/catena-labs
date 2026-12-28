package wire_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type stubDomain struct {
	id string
}

func (s stubDomain) ID() string { return s.id }
func (s stubDomain) Validate(p wire.Pack) error {
	return p.Validate()
}
func (s stubDomain) Grade(in wire.GradeInput) (wire.Grade, error) {
	return wire.Grade{}, nil
}

var (
	_ wire.Domain           = stubDomain{}
	_ wire.Runner           = (stubRunner)(nil)
	_ wire.Journal          = (*stubJournal)(nil)
	_ wire.Admitter         = (*stubPorts)(nil)
	_ wire.GraderPolicy     = (*stubPorts)(nil)
	_ wire.BudgetAccountant = (*stubPorts)(nil)
	_ wire.CheckPort        = (*stubPorts)(nil)
	_ wire.PlanPort         = (*stubPorts)(nil)
	_ wire.ReplayPort       = (*stubPorts)(nil)
	_ wire.ReportPort       = (*stubPorts)(nil)
	_ wire.VerifyPort       = (*stubPorts)(nil)
	_ wire.Shard            = wire.ShardFuncs{}
)

type stubRunner func(context.Context, wire.Packet, wire.Limit) (wire.Execution, error)

func (f stubRunner) Run(ctx context.Context, p wire.Packet, l wire.Limit) (wire.Execution, error) {
	return f(ctx, p, l)
}

type stubJournal struct{}

func (*stubJournal) Append(wire.Event) error       { return nil }
func (*stubJournal) Replay() ([]wire.Event, error) { return nil, nil }

type stubPorts struct{}

func (*stubPorts) Admit(wire.RouteFacts) (wire.AdmissionDecision, error) {
	return wire.AdmissionDecision{}, nil
}
func (*stubPorts) EvaluateGrade(wire.GradeFacts) (wire.GradeVerdict, error) {
	return wire.GradeVerdict{}, nil
}
func (*stubPorts) Reserve(string, wire.Limit) (wire.Reservation, error) {
	return wire.Reservation{}, nil
}
func (*stubPorts) Commit(string, wire.CostRecord) error { return nil }
func (*stubPorts) Release(string) error                 { return nil }
func (*stubPorts) Check(context.Context, wire.CheckRequest) (wire.CheckResponse, error) {
	return wire.CheckResponse{}, nil
}
func (*stubPorts) Plan(context.Context, wire.PlanRequest) (wire.PlanResponse, error) {
	return wire.PlanResponse{}, nil
}
func (*stubPorts) Replay(context.Context, wire.ReplayRequest) (wire.ReplayResponse, error) {
	return wire.ReplayResponse{}, nil
}
func (*stubPorts) Report(context.Context, wire.ReportRequest) (wire.ReportResponse, error) {
	return wire.ReportResponse{}, nil
}
func (*stubPorts) Verify(context.Context, wire.VerifyRequest) (wire.VerifyResponse, error) {
	return wire.VerifyResponse{}, nil
}

func TestWireFreeze(t *testing.T) {
	t.Run("ZeroInTreeImportsAndNoInit", func(t *testing.T) {
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatalf("readdir: %v", err)
		}
		fset := token.NewFileSet()
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			fileAST, err := parser.ParseFile(fset, filepath.Clean(name), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse imports %s: %v", name, err)
			}
			for _, imp := range fileAST.Imports {
				path := strings.Trim(imp.Path.Value, `"`)
				if strings.Contains(path, ".") {
					t.Fatalf("file %s has non-stdlib import %q", name, path)
				}
			}
			fullAST, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
			if err != nil {
				t.Fatalf("parse file %s: %v", name, err)
			}
			for _, decl := range fullAST.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Fatalf("file %s defines forbidden init()", name)
				}
			}
		}
	})

	t.Run("ExamplesRoundTripAndReject", func(t *testing.T) {
		examples := wire.Examples()
		wantKinds := wire.AllRecordKinds()
		if len(examples) != len(wantKinds) {
			t.Fatalf("examples count %d != record kinds %d", len(examples), len(wantKinds))
		}
		seenKinds := make(map[string]bool, len(examples))
		for _, ex := range examples {
			seenKinds[ex.Kind] = true
			if ex.Valid == "" || ex.Malformed == "" || ex.WrongVersion == "" {
				t.Fatalf("example %s has empty variant", ex.RecordName)
			}

			rec, err := wire.UnmarshalRecord([]byte(ex.Valid))
			if err != nil {
				t.Fatalf("UnmarshalRecord valid %s failed: %v", ex.RecordName, err)
			}
			if rec.RecordKind() != ex.Kind {
				t.Fatalf("record %s kind %q != %q", ex.RecordName, rec.RecordKind(), ex.Kind)
			}
			canon, err := wire.CanonicalMarshal(rec)
			if err != nil {
				t.Fatalf("CanonicalMarshal %s failed: %v", ex.RecordName, err)
			}
			if bytes.HasSuffix(canon, []byte("\n")) {
				t.Fatalf("CanonicalMarshal %s ended with trailing newline", ex.RecordName)
			}
			if string(canon) != ex.Valid {
				t.Fatalf("round-trip mismatch for %s:\ngot:  %s\nwant: %s", ex.RecordName, string(canon), ex.Valid)
			}
			d1, err := wire.CanonicalSHA256(rec)
			if err != nil {
				t.Fatalf("CanonicalSHA256 %s: %v", ex.RecordName, err)
			}
			d2 := wire.DigestBytes(canon)
			if d1 != d2 {
				t.Fatalf("digest mismatch for %s: %s != %s", ex.RecordName, d1, d2)
			}

			if _, err := wire.UnmarshalRecord([]byte(ex.Malformed)); err == nil {
				t.Fatalf("expected malformed %s example to fail validation/decoding", ex.RecordName)
			}
			if _, err := wire.UnmarshalRecord([]byte(ex.WrongVersion)); err == nil {
				t.Fatalf("expected wrong_version %s example to fail decoding", ex.RecordName)
			}
		}
		for _, k := range wantKinds {
			if !seenKinds[k] {
				t.Fatalf("missing example for record kind %q", k)
			}
		}

		// Verify Examples() returns immutable copies (mutating caller slice does not affect subsequent calls).
		examples[0].Valid = "corrupted"
		fresh := wire.Examples()
		if fresh[0].Valid == "corrupted" {
			t.Fatal("Examples() must return fresh immutable copies")
		}
	})

	t.Run("StrictDecoderRejections", func(t *testing.T) {
		var baseSub string
		var baseGrade string
		var baseCase string
		for _, ex := range wire.Examples() {
			switch ex.Kind {
			case wire.KindSubmission:
				baseSub = ex.Valid
			case wire.KindGrade:
				baseGrade = ex.Valid
			case wire.KindCase:
				baseCase = ex.Valid
			}
		}

		// Alternative valid key orders inside Submission.answer canonicalize to identical bytes and digest.
		altOrder := strings.Replace(baseSub,
			`{"action":"none","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`,
			`{"evidence":["e2"],"revision":4,"option":"blue","disposition":"settled","action":"none"}`,
			1,
		)
		var subA, subB wire.Submission
		if err := wire.DecodeStrict([]byte(baseSub), &subA); err != nil {
			t.Fatalf("decode base submission: %v", err)
		}
		if err := wire.DecodeStrict([]byte(altOrder), &subB); err != nil {
			t.Fatalf("decode alternative key order submission: %v", err)
		}
		shaA, err := wire.CanonicalSHA256(subA)
		if err != nil {
			t.Fatalf("shaA: %v", err)
		}
		shaB, err := wire.CanonicalSHA256(subB)
		if err != nil {
			t.Fatalf("shaB: %v", err)
		}
		if shaA != shaB {
			t.Fatalf("alternative key order produced different canonical sha: %s != %s", shaA, shaB)
		}

		// Duplicate nested key inside Submission.answer.
		dupNested := strings.Replace(baseSub, `"revision":4`, `"revision":4,"revision":9`, 1)
		if err := wire.DecodeStrict([]byte(dupNested), &wire.Submission{}); !errors.Is(err, wire.ErrDuplicateKey) {
			t.Fatalf("expected ErrDuplicateKey for duplicate nested key, got %v", err)
		}

		// Unknown field and case-variant unknown field.
		unknownField := strings.Replace(baseCase, `"read_only":true`, `"read_only":true,"extra":"x"`, 1)
		if err := wire.DecodeStrict([]byte(unknownField), &wire.Case{}); !errors.Is(err, wire.ErrUnknownField) {
			t.Fatalf("expected ErrUnknownField, got %v", err)
		}
		caseVariant := strings.Replace(baseCase, `"read_only":true`, `"Read_Only":true`, 1)
		if err := wire.DecodeStrict([]byte(caseVariant), &wire.Case{}); !errors.Is(err, wire.ErrUnknownField) {
			t.Fatalf("expected ErrUnknownField for case variant, got %v", err)
		}

		// Non-integer floats (decimal and scientific notation).
		floatSub := strings.Replace(baseSub, `"confidence_bp":10000`, `"confidence_bp":10000.0`, 1)
		if err := wire.DecodeStrict([]byte(floatSub), &wire.Submission{}); !errors.Is(err, wire.ErrNonIntegerNumber) {
			t.Fatalf("expected ErrNonIntegerNumber for float literal, got %v", err)
		}
		sciSub := strings.Replace(baseSub, `"revision":4`, `"revision":4e0`, 1)
		if err := wire.DecodeStrict([]byte(sciSub), &wire.Submission{}); !errors.Is(err, wire.ErrNonIntegerNumber) {
			t.Fatalf("expected ErrNonIntegerNumber for scientific literal, got %v", err)
		}

		// Overflowing basis points (<0 and >10000).
		overBP := strings.Replace(baseGrade, `"score_bp":10000`, `"score_bp":10001`, 1)
		if err := wire.DecodeStrict([]byte(overBP), &wire.Grade{}); err == nil {
			t.Fatal("expected overflowing bp > 10000 to fail")
		}
		negBP := strings.Replace(baseSub, `"confidence_bp":10000`, `"confidence_bp":-1`, 1)
		if err := wire.DecodeStrict([]byte(negBP), &wire.Submission{}); err == nil {
			t.Fatal("expected negative bp to fail")
		}

		// Trailing JSON.
		if err := wire.DecodeStrict([]byte(baseCase+` {"trailing":1}`), &wire.Case{}); !errors.Is(err, wire.ErrTrailingJSON) {
			t.Fatalf("expected ErrTrailingJSON, got %v", err)
		}

		// Invalid UTF-8.
		badUTF8 := strings.Replace(baseSub, `"settled"`, "\"\xff\"", 1)
		if err := wire.DecodeStrict([]byte(badUTF8), &wire.Submission{}); !errors.Is(err, wire.ErrInvalidUTF8) {
			t.Fatalf("expected ErrInvalidUTF8, got %v", err)
		}

		// Non-nullable array replaced with null.
		nullArr := strings.Replace(baseCase, `"controls":["a01_base_gold"]`, `"controls":null`, 1)
		if err := wire.DecodeStrict([]byte(nullArr), &wire.Case{}); !errors.Is(err, wire.ErrUnexpectedNull) {
			t.Fatalf("expected ErrUnexpectedNull for null controls array, got %v", err)
		}

		// Nullable score_bp and passed both null (unscored Grade) must be accepted.
		unscoredGrade := strings.Replace(baseGrade, `"passed":true`, `"passed":null`, 1)
		unscoredGrade = strings.Replace(unscoredGrade, `"score_bp":10000`, `"score_bp":null`, 1)
		var gUnscored wire.Grade
		if err := wire.DecodeStrict([]byte(unscoredGrade), &gUnscored); err != nil {
			t.Fatalf("expected unscored grade with null score_bp/passed to be accepted, got %v", err)
		}
		if gUnscored.ScoreBP != nil || gUnscored.Passed != nil {
			t.Fatal("expected nil ScoreBP and Passed for unscored grade")
		}

		// Depth == 24 accepted; Depth == 25 rejected.
		// Outer Submission object = depth 1, "answer" object adds remaining depth.
		makeNested := func(innerLevels int) string {
			inner := strings.Repeat(`{"a":`, innerLevels) + `1` + strings.Repeat(`}`, innerLevels)
			return strings.Replace(baseSub, `{"action":"none","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`, inner, 1)
		}
		if err := wire.DecodeStrict([]byte(makeNested(wire.MaxJSONDepth-1)), &wire.Submission{}); err != nil {
			t.Fatalf("depth %d should be accepted, got %v", wire.MaxJSONDepth, err)
		}
		if err := wire.DecodeStrict([]byte(makeNested(wire.MaxJSONDepth)), &wire.Submission{}); !errors.Is(err, wire.ErrMaxDepthExceeded) {
			t.Fatalf("depth %d should fail with ErrMaxDepthExceeded, got %v", wire.MaxJSONDepth+1, err)
		}
	})

	t.Run("SizeBoundViolationsAndDigestMismatches", func(t *testing.T) {
		var baseSub, basePack, baseEvent string
		for _, ex := range wire.Examples() {
			switch ex.Kind {
			case wire.KindSubmission:
				baseSub = ex.Valid
			case wire.KindPack:
				basePack = ex.Valid
			case wire.KindEvent:
				baseEvent = ex.Valid
			}
		}

		// Record > 1 MiB.
		oversizeRecord := make([]byte, wire.MaxRecordBytes+1)
		for i := range oversizeRecord {
			oversizeRecord[i] = ' '
		}
		if err := wire.DecodeStrict(oversizeRecord, &wire.Case{}); !errors.Is(err, wire.ErrRecordTooLarge) {
			t.Fatalf("expected ErrRecordTooLarge, got %v", err)
		}

		// Inline answer > 256 KiB.
		var sub wire.Submission
		if err := wire.DecodeStrict([]byte(baseSub), &sub); err != nil {
			t.Fatalf("decode baseSub: %v", err)
		}
		bigVal := strings.Repeat("x", wire.MaxInlineAnswerBytes)
		sub.Answer = json.RawMessage(`{"pad":"` + bigVal + `"}`)
		if err := sub.Validate(); err == nil {
			t.Fatal("expected inline answer > MaxInlineAnswerBytes to fail")
		}

		// Claims > 64.
		var subClaims wire.Submission
		_ = wire.DecodeStrict([]byte(baseSub), &subClaims)
		subClaims.Claims = make([]wire.Claim, wire.MaxClaims+1)
		for i := range subClaims.Claims {
			subClaims.Claims[i] = wire.Claim{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"e2"}}
		}
		if err := subClaims.Validate(); err == nil {
			t.Fatal("expected > MaxClaims to fail")
		}

		// Pack digest mismatch.
		var pack wire.Pack
		if err := wire.DecodeStrict([]byte(basePack), &pack); err != nil {
			t.Fatalf("decode basePack: %v", err)
		}
		badPack := pack
		badPack.Case.PacketSHA = strings.Repeat("a", 64)
		if err := badPack.Validate(); err == nil {
			t.Fatal("expected pack packet_sha mismatch to fail")
		}

		// Pack asset count > 64 and asset size > 16 MiB and total pack bytes > 64 MiB.
		overAssets := pack
		overAssets.Packet.Assets = make([]wire.AssetRef, wire.MaxAssets+1)
		for i := range overAssets.Packet.Assets {
			overAssets.Packet.Assets[i] = wire.AssetRef{ID: "asset_1", ByteLen: 1, SHA256: wire.ZeroSHA256, MediaType: "text/plain"}
		}
		if err := overAssets.Packet.Validate(); err == nil {
			t.Fatal("expected > MaxAssets to fail")
		}
		overAssetSize := wire.AssetRef{ID: "big", ByteLen: wire.MaxExternalAssetBytes + 1, SHA256: wire.ZeroSHA256, MediaType: "application/octet-stream"}
		if err := overAssetSize.Validate(); err == nil {
			t.Fatal("expected > MaxExternalAssetBytes to fail")
		}
		overPackBytes := pack
		overPackBytes.AssetManifest = make([]wire.AssetRef, 5)
		for i := range overPackBytes.AssetManifest {
			overPackBytes.AssetManifest[i] = wire.AssetRef{ID: "big", ByteLen: wire.MaxExternalAssetBytes, SHA256: wire.ZeroSHA256, MediaType: "application/octet-stream"}
		}
		if err := overPackBytes.Validate(); err == nil {
			t.Fatal("expected > MaxPackBytes to fail")
		}

		// Oracle checks > 256.
		overChecks := pack.Oracle
		overChecks.Checks = make([]wire.CheckSpec, wire.MaxChecks+1)
		for i := range overChecks.Checks {
			overChecks.Checks[i] = pack.Oracle.Checks[0]
			overChecks.Checks[i].ID = "chk_" + string(rune('a'+(i%26)))
		}
		if err := overChecks.Validate(); err == nil {
			t.Fatal("expected > MaxChecks to fail")
		}

		// Event digest mismatch.
		var evt wire.Event
		if err := wire.DecodeStrict([]byte(baseEvent), &evt); err != nil {
			t.Fatalf("decode baseEvent: %v", err)
		}
		evt.EventSHA = strings.Repeat("b", 64)
		if err := evt.Validate(); err == nil {
			t.Fatal("expected event_sha mismatch to fail")
		}
	})

	t.Run("RegistryDeterminismAndShardConvention", func(t *testing.T) {
		var pack1 wire.Pack
		for _, ex := range wire.Examples() {
			if ex.Kind == wire.KindPack {
				if err := wire.DecodeStrict([]byte(ex.Valid), &pack1); err != nil {
					t.Fatalf("decode pack: %v", err)
				}
			}
		}
		pack2 := pack1
		pack2.Case.ID = "a02"
		pack2.Oracle.CaseID = "a02"
		orcSHA2, err := wire.CanonicalSHA256(pack2.Oracle)
		if err != nil {
			t.Fatalf("canonical oracle 2: %v", err)
		}
		pack2.Case.OracleSHA = orcSHA2

		sh1 := wire.ShardFuncs{
			CasesFn:  func() []wire.Pack { return []wire.Pack{pack1} },
			GraderFn: func() wire.Domain { return stubDomain{id: wire.DomainAgreement} },
		}
		sh2 := wire.ShardFuncs{
			CasesFn:  func() []wire.Pack { return []wire.Pack{pack2} },
			GraderFn: func() wire.Domain { return stubDomain{id: wire.DomainGraph} },
		}

		regA := wire.NewRegistry()
		if err := regA.RegisterShard(sh1); err != nil {
			t.Fatalf("regA sh1: %v", err)
		}
		if err := regA.RegisterShard(sh2); err != nil {
			t.Fatalf("regA sh2: %v", err)
		}

		regB := wire.NewRegistry()
		if err := regB.RegisterShard(sh2); err != nil {
			t.Fatalf("regB sh2: %v", err)
		}
		if err := regB.RegisterShard(sh1); err != nil {
			t.Fatalf("regB sh1: %v", err)
		}

		if err := regA.VerifyUnique(); err != nil {
			t.Fatalf("regA VerifyUnique: %v", err)
		}
		idsA := regA.CaseIDs()
		idsB := regB.CaseIDs()
		if len(idsA) != 2 || idsA[0] != "a01" || idsA[1] != "a02" || idsA[0] != idsB[0] || idsA[1] != idsB[1] {
			t.Fatalf("non-deterministic CaseIDs: %v vs %v", idsA, idsB)
		}
		g1, ok := regA.GraderFor("a01")
		if !ok || g1.ID() != wire.DomainAgreement {
			t.Fatalf("unexpected grader for a01: %v %v", g1, ok)
		}
		g2, ok := regA.GraderFor("a02")
		if !ok || g2.ID() != wire.DomainGraph {
			t.Fatalf("unexpected grader for a02: %v %v", g2, ok)
		}
		// Duplicate case registration must fail.
		if err := regA.RegisterShard(sh1); err == nil {
			t.Fatal("expected duplicate case id registration to fail")
		}
	})

	t.Run("SeedEndiannessDecimalAndA01Helpers", func(t *testing.T) {
		seed := uint64(0x0102030405060708)
		le := wire.EncodeSeedLE(seed)
		if le != [8]byte{0x08, 0x07, 0x06, 0x05, 0x04, 0x03, 0x02, 0x01} {
			t.Fatalf("unexpected little-endian encoding: %x", le)
		}
		decoded, err := wire.DecodeSeedLE(le[:])
		if err != nil || decoded != seed {
			t.Fatalf("DecodeSeedLE got %x, %v; want %x", decoded, err, seed)
		}
		if _, err := wire.DecodeSeedLE([]byte{1, 2}); err == nil {
			t.Fatal("expected short seed slice to fail")
		}
		sd1, err := wire.SeedDigest(41, "q0_slot_order")
		if err != nil || len(sd1) != 64 {
			t.Fatalf("SeedDigest failed: %q, %v", sd1, err)
		}
		if sd2, _ := wire.SeedDigest(41, "q0_slot_order"); sd1 != sd2 {
			t.Fatalf("SeedDigest not deterministic: %s != %s", sd1, sd2)
		}

		// Bounded decimal string adapter.
		scaled, err := wire.ParseDecimalScaled("0.8000", 4)
		if err != nil || scaled != 8000 {
			t.Fatalf("ParseDecimalScaled got %d, %v", scaled, err)
		}
		if _, err := wire.ParseDecimalScaled("1e3", 2); err == nil {
			t.Fatal("expected scientific notation in decimal adapter to fail")
		}

		// A01 weights must sum to 100.
		var sum int64
		for _, w := range wire.A01AxisWeights() {
			sum += w
		}
		if sum != 100 {
			t.Fatalf("A01 axis weights sum %d != 100", sum)
		}
	})

	t.Run("CanonicalMarshalRegressions", func(t *testing.T) {
		// 1. Fractional / floating-point values must be rejected everywhere in CanonicalMarshal.
		if _, err := wire.CanonicalMarshal(map[string]any{"x": 1.5}); !errors.Is(err, wire.ErrNonIntegerNumber) {
			t.Fatalf("expected ErrNonIntegerNumber for map float 1.5, got %v", err)
		}
		if _, err := wire.CanonicalMarshal(map[string]any{"x": float64(1.0)}); !errors.Is(err, wire.ErrNonIntegerNumber) {
			t.Fatalf("expected ErrNonIntegerNumber for map float 1.0, got %v", err)
		}
		if _, err := wire.CanonicalMarshal(struct {
			X float64 `json:"x"`
		}{X: 2.5}); !errors.Is(err, wire.ErrNonIntegerNumber) {
			t.Fatalf("expected ErrNonIntegerNumber for struct float, got %v", err)
		}
		if _, err := wire.CanonicalMarshal(map[string]any{"x": json.Number("1.5")}); !errors.Is(err, wire.ErrNonIntegerNumber) {
			t.Fatalf("expected ErrNonIntegerNumber for json.Number 1.5, got %v", err)
		}

		// 2. Structs must emit lexicographically sorted keys (not declaration order).
		type nestedRev struct {
			Y int64 `json:"y"`
			B int64 `json:"b"`
		}
		type outerRev struct {
			Z int64     `json:"z"`
			A int64     `json:"a"`
			M nestedRev `json:"m"`
		}
		gotSorted, err := wire.CanonicalMarshal(outerRev{Z: 1, A: 2, M: nestedRev{Y: 3, B: 4}})
		if err != nil {
			t.Fatalf("CanonicalMarshal reversed struct: %v", err)
		}
		wantSorted := `{"a":2,"m":{"b":4,"y":3},"z":1}`
		if string(gotSorted) != wantSorted {
			t.Fatalf("expected sorted struct JSON %s, got %s", wantSorted, string(gotSorted))
		}
		// Verify v1 DTO keys are also emitted sorted (e.g. GradeFacts declares Kind first, but fatal < kind).
		gf := wire.GradeFacts{Kind: wire.KindGradeFacts, Fatal: false, MissingRequired: false, UnknownExternal: false, ScoreBP: 9000}
		gfBytes, err := wire.CanonicalMarshal(gf)
		if err != nil {
			t.Fatalf("CanonicalMarshal GradeFacts: %v", err)
		}
		wantGF := `{"fatal":false,"kind":"decathlon/grade_facts/v1","missing_required":false,"score_bp":9000,"unknown_external":false}`
		if string(gfBytes) != wantGF {
			t.Fatalf("expected sorted GradeFacts JSON %s, got %s", wantGF, string(gfBytes))
		}
		reversedGFJSON := `{"unknown_external":false,"score_bp":9000,"missing_required":false,"kind":"decathlon/grade_facts/v1","fatal":false}`
		var gfDecoded wire.GradeFacts
		if err := wire.DecodeStrict([]byte(reversedGFJSON), &gfDecoded); err != nil {
			t.Fatalf("DecodeStrict reversed GradeFacts: %v", err)
		}
		sha1, _ := wire.CanonicalSHA256(gf)
		sha2, _ := wire.CanonicalSHA256(gfDecoded)
		if sha1 != sha2 {
			t.Fatalf("reversed struct key order digest mismatch: %s != %s", sha1, sha2)
		}

		// 3. Combined nesting depth across container + raw json.RawMessage must not exceed MaxJSONDepth (24).
		var baseSub wire.Submission
		var basePack wire.Pack
		for _, ex := range wire.Examples() {
			switch ex.Kind {
			case wire.KindSubmission:
				if err := wire.DecodeStrict([]byte(ex.Valid), &baseSub); err != nil {
					t.Fatalf("decode baseSub: %v", err)
				}
			case wire.KindPack:
				if err := wire.DecodeStrict([]byte(ex.Valid), &basePack); err != nil {
					t.Fatalf("decode basePack: %v", err)
				}
			}
		}
		// Depth 24 inside Submission.Answer -> combined depth 25 (must fail Validate, CanonicalMarshal, and DecodeStrict).
		subTooDeep := baseSub
		subTooDeep.Answer = json.RawMessage(strings.Repeat(`{"a":`, wire.MaxJSONDepth) + `1` + strings.Repeat(`}`, wire.MaxJSONDepth))
		if err := subTooDeep.Validate(); !errors.Is(err, wire.ErrMaxDepthExceeded) {
			t.Fatalf("expected ErrMaxDepthExceeded on Validate for depth-24 Answer inside Submission, got %v", err)
		}
		if _, err := wire.CanonicalMarshal(subTooDeep); !errors.Is(err, wire.ErrMaxDepthExceeded) {
			t.Fatalf("expected ErrMaxDepthExceeded on CanonicalMarshal for combined depth 25, got %v", err)
		}
		// Depth 23 inside Submission.Answer -> combined depth 24 (must round-trip cleanly).
		subExact24 := baseSub
		subExact24.Answer = json.RawMessage(strings.Repeat(`{"a":`, wire.MaxJSONDepth-1) + `1` + strings.Repeat(`}`, wire.MaxJSONDepth-1))
		if err := subExact24.Validate(); err != nil {
			t.Fatalf("depth-23 Answer inside Submission should validate (combined 24), got %v", err)
		}
		b24, err := wire.CanonicalMarshal(subExact24)
		if err != nil {
			t.Fatalf("CanonicalMarshal combined depth 24 failed: %v", err)
		}
		if err := wire.DecodeStrict(b24, &wire.Submission{}); err != nil {
			t.Fatalf("DecodeStrict combined depth 24 failed: %v", err)
		}
		// Depth 21 inside Submission.Answer is valid for standalone Submission (depth 22),
		// but inside Pack (Pack -> controls[] -> ControlFixture -> submission -> answer = +4 levels -> depth 25),
		// CanonicalMarshal(pack) must reject combined depth > 24.
		packTooDeep := basePack
		packTooDeep.Controls[0].Submission.Answer = json.RawMessage(strings.Repeat(`{"a":`, wire.MaxJSONDepth-3) + `1` + strings.Repeat(`}`, wire.MaxJSONDepth-3))
		if _, err := wire.CanonicalMarshal(packTooDeep); !errors.Is(err, wire.ErrMaxDepthExceeded) {
			t.Fatalf("expected ErrMaxDepthExceeded on CanonicalMarshal(Pack) for combined depth 25, got %v", err)
		}
	})

	t.Run("ContractDigestDeterminism", func(t *testing.T) {
		d1, err := wire.ContractDigest()
		if err != nil {
			t.Fatalf("ContractDigest 1: %v", err)
		}
		if err := wire.ValidateSHA256(d1); err != nil {
			t.Fatalf("invalid ContractDigest %q: %v", d1, err)
		}
		d2, err := wire.ContractDigest()
		if err != nil {
			t.Fatalf("ContractDigest 2: %v", err)
		}
		if d1 != d2 {
			t.Fatalf("ContractDigest non-deterministic: %s != %s", d1, d2)
		}
		t.Logf("wire contract digest: %s", d1)
	})
}
