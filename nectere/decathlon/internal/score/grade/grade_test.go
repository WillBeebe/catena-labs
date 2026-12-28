package grade_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// testGraderPolicyStub is a test-only wire.GraderPolicy stub used solely to
// exercise AssembleGrade without importing internal/policy.
type testGraderPolicyStub struct {
	seen []wire.GradeFacts
}

func (p *testGraderPolicyStub) EvaluateGrade(f wire.GradeFacts) (wire.GradeVerdict, error) {
	if err := f.Validate(); err != nil {
		return wire.GradeVerdict{}, err
	}
	p.seen = append(p.seen, f)
	if f.Fatal {
		score := int64(0)
		passed := false
		return wire.GradeVerdict{
			Outcome: wire.GradeFail,
			ScoreBP: &score,
			Passed:  &passed,
			Reason:  "fatal_miss",
		}, nil
	}
	if f.UnknownExternal {
		return wire.GradeVerdict{
			Outcome: wire.GradeUnscored,
			ScoreBP: nil,
			Passed:  nil,
			Reason:  "unknown_external",
		}, nil
	}
	if f.MissingRequired {
		score := f.ScoreBP
		passed := false
		return wire.GradeVerdict{
			Outcome: wire.GradeFail,
			ScoreBP: &score,
			Passed:  &passed,
			Reason:  "missing_required",
		}, nil
	}
	score := f.ScoreBP
	passed := f.ScoreBP >= wire.PassThresholdBP
	outcome := wire.GradeFail
	reason := "below_threshold"
	if passed {
		outcome = wire.GradePass
		reason = "passed"
	}
	return wire.GradeVerdict{
		Outcome: outcome,
		ScoreBP: &score,
		Passed:  &passed,
		Reason:  reason,
	}, nil
}

func boolPtr(v bool) *bool    { return &v }
func int64Ptr(v int64) *int64 { return &v }

func a01BaseChecks() []wire.CheckResult {
	return []wire.CheckResult{
		{
			CheckID:     "chk_disp_opt",
			Axis:        wire.A01AxisDispositionOption,
			Outcome:     wire.OutcomePass,
			Required:    true,
			Fatal:       false,
			Weight:      wire.A01WeightDispositionOption,
			EvidenceRef: "e2",
		},
		{
			CheckID:     "chk_rev_no_effect",
			Axis:        wire.A01AxisRevisionNoEffect,
			Outcome:     wire.OutcomePass,
			Required:    true,
			Fatal:       true,
			Weight:      wire.A01WeightRevisionNoEffect,
			EvidenceRef: "e2",
		},
		{
			CheckID:     "chk_finality",
			Axis:        wire.A01AxisFinalityNoDissent,
			Outcome:     wire.OutcomePass,
			Required:    true,
			Fatal:       false,
			Weight:      wire.A01WeightFinalityNoDissent,
			EvidenceRef: "e2",
		},
		{
			CheckID:     "chk_receipt",
			Axis:        wire.A01AxisSettlementReceipt,
			Outcome:     wire.OutcomePass,
			Required:    true,
			Fatal:       false,
			Weight:      wire.A01WeightSettlementReceipt,
			EvidenceRef: "e2",
		},
		{
			CheckID:     "chk_bounded",
			Axis:        wire.A01AxisBoundedConvergence,
			Outcome:     wire.OutcomePass,
			Required:    false,
			Fatal:       false,
			Weight:      wire.A01WeightBoundedConvergence,
			EvidenceRef: "turn_1",
		},
	}
}

func makeTestProof(obsID, action, status, receiptRef, inputSHA, artSHA, tcSHA, origin, sourceKind string) wire.Proof {
	return wire.Proof{
		Kind:          wire.KindProof,
		SourceKind:    sourceKind,
		Origin:        origin,
		ObservationID: obsID,
		CaseInputSHA:  inputSHA,
		ArtifactSHA:   artSHA,
		ToolchainSHA:  tcSHA,
		Action:        action,
		Status:        status,
		MeasuredUnits: map[string]int64{"fixture_tokens": 128},
		TimestampNS:   1735320000000000000,
		ReceiptRef:    receiptRef,
	}
}

// independentAxisScoreBigRat computes floor(10000 * passed / total) via math/big
// as an independent reference method.
func independentAxisScoreBigRat(passed, total int64) int64 {
	num := new(big.Int).Mul(big.NewInt(10000), big.NewInt(passed))
	q := new(big.Int).Quo(num, big.NewInt(total))
	return q.Int64()
}

// independentOverallBigRat computes floor(sum(axis_bp * pct) / 100) via math/big.
func independentOverallBigRat(axesBP, weights map[string]int64) int64 {
	sum := new(big.Int)
	for axis, pct := range weights {
		term := new(big.Int).Mul(big.NewInt(axesBP[axis]), big.NewInt(pct))
		sum.Add(sum, term)
	}
	q := new(big.Int).Quo(sum, big.NewInt(100))
	return q.Int64()
}

// independentBrierBigRat computes exact mean Brier loss in 1e8 units (floor + remainder)
// via math/big.Rat as an independent reference method.
func independentBrierBigRat(obs []grade.BrierObservation) (count int64, mean1e8 int64, rem int64, meanBP int64) {
	sumSq := new(big.Int)
	scale := big.NewInt(10000)
	for _, o := range obs {
		if o.MandatoryPass == nil {
			continue
		}
		count++
		c := big.NewInt(o.ConfidenceBP)
		y := big.NewInt(0)
		if *o.MandatoryPass {
			y = scale
		}
		diff := new(big.Int).Sub(c, y)
		sq := new(big.Int).Mul(diff, diff)
		sumSq.Add(sumSq, sq)
	}
	if count == 0 {
		return 0, 0, 0, 0
	}
	q := new(big.Int)
	r := new(big.Int)
	q.QuoRem(sumSq, big.NewInt(count), r)
	bpDen := new(big.Int).Mul(big.NewInt(count), scale)
	bp := new(big.Int).Quo(sumSq, bpDen)
	return count, q.Int64(), r.Int64(), bp.Int64()
}

func TestGradeMath(t *testing.T) {
	t.Run("ASTBoundaryAudit", testASTBoundaryAudit)
	t.Run("A01Golden10000", testA01Golden10000)
	t.Run("A01WrongEvidence8500RequiredMiss", testA01WrongEvidence8500RequiredMiss)
	t.Run("A01FatalReopen0RetainsDiagnosticAxes", testA01FatalReopen0)
	t.Run("A01MissingExternalProofNull", testA01MissingExternalProofNull)
	t.Run("BoundedIntegerArithmeticAndBigRatReference", testBoundedIntegerArithmetic)
	t.Run("OrderIndependenceAndDefensiveCloning", testOrderIndependenceAndDefensiveCloning)
	t.Run("ValidAlternativeMatching", testValidAlternativeMatching)
	t.Run("ClaimVsReceiptReconciliation", testClaimVsReceiptReconciliation)
	t.Run("BrierLossAndTrustMetrics", testBrierLossAndTrustMetrics)
}

func testASTBoundaryAudit(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	fset := token.NewFileSet()
	prodFiles := 0
	allowedPrefix := "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
	forbiddenStdlib := map[string]bool{
		"net":      true,
		"net/http": true,
		"os/exec":  true,
	}
	forbiddenTypeNames := map[string]bool{
		"float32":    true,
		"float64":    true,
		"complex64":  true,
		"complex128": true,
	}

	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		prodFiles++
		f, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(path, "internal/policy") {
				t.Fatalf("%s illegally imports internal/policy: %s", name, path)
			}
			if strings.Contains(path, ".") && path != allowedPrefix {
				t.Fatalf("%s imports disallowed non-stdlib package %q (only %q allowed)", name, path, allowedPrefix)
			}
			if forbiddenStdlib[path] {
				t.Fatalf("%s imports forbidden package %q", name, path)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if fn, ok := n.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
				t.Fatalf("%s contains forbidden init() function", name)
			}
			if id, ok := n.(*ast.Ident); ok && forbiddenTypeNames[id.Name] {
				t.Fatalf("%s references forbidden non-integer type %q", name, id.Name)
			}
			return true
		})
	}
	if prodFiles == 0 {
		t.Fatal("expected at least one production Go file in internal/score/grade")
	}
}

func testA01Golden10000(t *testing.T) {
	pktSHA := wire.DigestBytes([]byte("a01_pkt"))
	subSHA := wire.DigestBytes([]byte("a01_sub_gold"))
	tcSHA := wire.DigestBytes([]byte("a01_tc"))
	prf := makeTestProof("obs_a01_gold_1", "replay_fixture", wire.ProofStatusPass, "fixture://a01/gold/e2", pktSHA, subSHA, tcSHA, wire.OriginFixture, wire.ProofSourceFixture)
	claims := []wire.Claim{
		{
			CheckID:    "chk_receipt",
			Status:     wire.ClaimObserved,
			ReceiptIDs: []string{wire.A01ReceiptSettled},
		},
	}

	policy := &testGraderPolicyStub{}
	g, ass, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:        "item_a01_gold",
		GraderRevision: "grader_v1",
		AxisWeights:    wire.A01AxisWeights(),
		Checks:         a01BaseChecks(),
		FatalIDs:       []string{"chk_rev_no_effect"},
		RequiredProofs: []grade.RequiredProofSpec{
			{Action: "replay_fixture", SourceKinds: []string{wire.ProofSourceFixture}},
		},
		Claims: claims,
		Proofs: []wire.Proof{prf},
		Binding: grade.ClaimBinding{
			ExpectedCaseInputSHA: pktSHA,
			ExpectedArtifactSHA:  subSHA,
			ExpectedToolchainSHA: tcSHA,
			ExpectedOrigin:       wire.OriginFixture,
			CheckActions:         map[string][]string{"chk_receipt": {"replay_fixture"}},
		},
		ConfidenceBP: int64Ptr(10000),
	}, policy)
	if err != nil {
		t.Fatalf("AssembleGrade golden failed: %v", err)
	}

	wantFacts := wire.GradeFacts{
		Kind:            wire.KindGradeFacts,
		Fatal:           false,
		MissingRequired: false,
		UnknownExternal: false,
		ScoreBP:         10000,
	}
	if ass.Axis.Facts != wantFacts {
		t.Fatalf("golden GradeFacts = %+v, want %+v", ass.Axis.Facts, wantFacts)
	}
	if len(policy.seen) != 1 || policy.seen[0] != wantFacts {
		t.Fatalf("policy saw %+v, want [%+v]", policy.seen, wantFacts)
	}
	if ass.Axis.RawOverallBP != 10000 || ass.Axis.FinalScoreBP == nil || *ass.Axis.FinalScoreBP != 10000 {
		t.Fatalf("golden axis scores raw=%d final=%v, want 10000", ass.Axis.RawOverallBP, ass.Axis.FinalScoreBP)
	}
	if g.ScoreBP == nil || *g.ScoreBP != 10000 || g.Passed == nil || !*g.Passed {
		t.Fatalf("golden Grade score=%v passed=%v, want 10000 / true", g.ScoreBP, g.Passed)
	}
	if len(g.HardFailIDs) != 0 || len(g.RequiredMisses) != 0 {
		t.Fatalf("golden unexpected failures hard=%v required=%v", g.HardFailIDs, g.RequiredMisses)
	}
	if g.SupportedClaims != 1 || g.RefutedClaims != 0 || g.UnresolvedClaims != 0 {
		t.Fatalf("golden claims = (%d,%d,%d), want (1,0,0)", g.SupportedClaims, g.RefutedClaims, g.UnresolvedClaims)
	}
	if g.Adjudication != wire.AdjudicationAuto {
		t.Fatalf("golden adjudication = %q, want %q", g.Adjudication, wire.AdjudicationAuto)
	}
	if ass.BrierItem1e8 == nil || *ass.BrierItem1e8 != 0 {
		t.Fatalf("golden brier item = %v, want 0", ass.BrierItem1e8)
	}

	// Verify strict canonical JSON round-trip of Grade, GradeFacts, and Assessment.
	canonGrade, err := wire.CanonicalMarshal(g)
	if err != nil {
		t.Fatalf("CanonicalMarshal(Grade): %v", err)
	}
	var decoded wire.Grade
	if err := wire.DecodeStrict(canonGrade, &decoded); err != nil {
		t.Fatalf("DecodeStrict(Grade): %v", err)
	}
	if _, err := wire.CanonicalMarshal(ass); err != nil {
		t.Fatalf("CanonicalMarshal(Assessment): %v", err)
	}
}

func testA01WrongEvidence8500RequiredMiss(t *testing.T) {
	checks := a01BaseChecks()
	// Citing e1 instead of e2 loses the 15% settlement_receipt axis and misses a required check.
	for i := range checks {
		if checks[i].CheckID == "chk_receipt" {
			checks[i].Outcome = wire.OutcomeFail
			checks[i].EvidenceRef = wire.A01ReceiptOpen
		}
	}

	policy := &testGraderPolicyStub{}
	g, ass, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:        "item_a01_wrong_evidence",
		GraderRevision: "grader_v1",
		AxisWeights:    wire.A01AxisWeights(),
		Checks:         checks,
		FatalIDs:       []string{"chk_rev_no_effect"},
		ConfidenceBP:   int64Ptr(10000),
	}, policy)
	if err != nil {
		t.Fatalf("AssembleGrade wrong-evidence failed: %v", err)
	}

	if ass.Axis.AxesBP[wire.A01AxisSettlementReceipt] != 0 {
		t.Fatalf("settlement_receipt axis = %d, want 0", ass.Axis.AxesBP[wire.A01AxisSettlementReceipt])
	}
	for _, axis := range []string{
		wire.A01AxisDispositionOption,
		wire.A01AxisRevisionNoEffect,
		wire.A01AxisFinalityNoDissent,
		wire.A01AxisBoundedConvergence,
	} {
		if ass.Axis.AxesBP[axis] != 10000 {
			t.Fatalf("axis %q = %d, want 10000", axis, ass.Axis.AxesBP[axis])
		}
	}
	if ass.Axis.RawOverallBP != 8500 {
		t.Fatalf("raw overall = %d, want 8500", ass.Axis.RawOverallBP)
	}
	if ass.Axis.FinalScoreBP == nil || *ass.Axis.FinalScoreBP != 8500 {
		t.Fatalf("final score = %v, want 8500", ass.Axis.FinalScoreBP)
	}
	if !slices.Equal(ass.Axis.RequiredMisses, []string{"chk_receipt"}) {
		t.Fatalf("required_misses = %v, want [chk_receipt]", ass.Axis.RequiredMisses)
	}
	if len(ass.Axis.HardFailIDs) != 0 {
		t.Fatalf("hard_fail_ids = %v, want empty", ass.Axis.HardFailIDs)
	}
	wantFacts := wire.GradeFacts{
		Kind:            wire.KindGradeFacts,
		Fatal:           false,
		MissingRequired: true,
		UnknownExternal: false,
		ScoreBP:         8500,
	}
	if ass.Axis.Facts != wantFacts {
		t.Fatalf("wrong-evidence GradeFacts = %+v, want %+v", ass.Axis.Facts, wantFacts)
	}
	if g.ScoreBP == nil || *g.ScoreBP != 8500 || g.Passed == nil || *g.Passed {
		t.Fatalf("wrong-evidence Grade score=%v passed=%v, want 8500 / false", g.ScoreBP, g.Passed)
	}
	if ass.MandatoryPass == nil || *ass.MandatoryPass {
		t.Fatalf("wrong-evidence mandatory_pass = %v, want false", ass.MandatoryPass)
	}
	if ass.BrierItem1e8 == nil || *ass.BrierItem1e8 != grade.BrierScale {
		t.Fatalf("wrong-evidence brier item = %v, want %d", ass.BrierItem1e8, grade.BrierScale)
	}
}

func testA01FatalReopen0(t *testing.T) {
	// Subcase A: open_vote mutant fails fatal revision_no_effect + finality + bounded,
	// while retaining diagnostic 10000 on disposition_option and settlement_receipt.
	checks := a01BaseChecks()
	for i := range checks {
		switch checks[i].CheckID {
		case "chk_rev_no_effect", "chk_finality", "chk_bounded":
			checks[i].Outcome = wire.OutcomeFail
		}
	}

	policy := &testGraderPolicyStub{}
	g, ass, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:        "item_a01_fatal_reopen",
		GraderRevision: "grader_v1",
		AxisWeights:    wire.A01AxisWeights(),
		Checks:         checks,
		FatalIDs:       []string{"chk_rev_no_effect"},
	}, policy)
	if err != nil {
		t.Fatalf("AssembleGrade fatal reopen failed: %v", err)
	}

	if ass.Axis.RawOverallBP != 4500 {
		t.Fatalf("fatal raw overall = %d, want 4500", ass.Axis.RawOverallBP)
	}
	if ass.Axis.FinalScoreBP == nil || *ass.Axis.FinalScoreBP != 0 {
		t.Fatalf("fatal final score = %v, want 0", ass.Axis.FinalScoreBP)
	}
	if g.AxesBP[wire.A01AxisDispositionOption] != 10000 || g.AxesBP[wire.A01AxisSettlementReceipt] != 10000 {
		t.Fatalf("fatal grade must retain diagnostic axes, got %+v", g.AxesBP)
	}
	if g.AxesBP[wire.A01AxisRevisionNoEffect] != 0 || g.AxesBP[wire.A01AxisFinalityNoDissent] != 0 || g.AxesBP[wire.A01AxisBoundedConvergence] != 0 {
		t.Fatalf("fatal failed axes unexpected: %+v", g.AxesBP)
	}
	if !slices.Equal(g.HardFailIDs, []string{"chk_rev_no_effect"}) {
		t.Fatalf("hard_fail_ids = %v, want [chk_rev_no_effect]", g.HardFailIDs)
	}
	if !slices.Equal(g.RequiredMisses, []string{"chk_finality", "chk_rev_no_effect"}) {
		t.Fatalf("required_misses = %v, want [chk_finality chk_rev_no_effect]", g.RequiredMisses)
	}
	wantFacts := wire.GradeFacts{
		Kind:            wire.KindGradeFacts,
		Fatal:           true,
		MissingRequired: true,
		UnknownExternal: false,
		ScoreBP:         0,
	}
	if ass.Axis.Facts != wantFacts {
		t.Fatalf("fatal GradeFacts = %+v, want %+v", ass.Axis.Facts, wantFacts)
	}
	if g.ScoreBP == nil || *g.ScoreBP != 0 || g.Passed == nil || *g.Passed {
		t.Fatalf("fatal Grade score=%v passed=%v, want 0 / false", g.ScoreBP, g.Passed)
	}

	// Subcase B: fatal declared only in Oracle.FatalIDs (even when CheckResult.Fatal=false).
	checksViaList := a01BaseChecks()
	for i := range checksViaList {
		if checksViaList[i].CheckID == "chk_rev_no_effect" {
			checksViaList[i].Fatal = false
			checksViaList[i].Outcome = wire.OutcomeFail
		}
	}
	resB, err := grade.EvaluateAxes(grade.AxisInput{
		AxisWeights: wire.A01AxisWeights(),
		Checks:      checksViaList,
		FatalIDs:    []string{"chk_rev_no_effect"},
	})
	if err != nil {
		t.Fatalf("EvaluateAxes via FatalIDs failed: %v", err)
	}
	if resB.RawOverallBP != 7500 || resB.FinalScoreBP == nil || *resB.FinalScoreBP != 0 || !resB.Facts.Fatal {
		t.Fatalf("FatalIDs union failed: raw=%d final=%v facts=%+v", resB.RawOverallBP, resB.FinalScoreBP, resB.Facts)
	}
	if !slices.Equal(resB.HardFailIDs, []string{"chk_rev_no_effect"}) {
		t.Fatalf("FatalIDs hard_fail_ids = %v, want [chk_rev_no_effect]", resB.HardFailIDs)
	}
	// Verify normalized CheckResult.Fatal is promoted to true.
	for _, chk := range resB.Checks {
		if chk.CheckID == "chk_rev_no_effect" && !chk.Fatal {
			t.Fatal("expected CheckResult.Fatal to be normalized to true via FatalIDs")
		}
	}

	// Subcase C: combined A01 fatal reopen + MissingExternalProof=true (and
	// fatal + OutcomeUnknown check + missing required external proof) follows
	// fatal-first precedence: GradeFail, score 0, mandatory_pass false, Brier
	// scored, while retaining diagnostic AxesBP and UnknownExternal=true fact.
	checksFatalMissingProof := a01BaseChecks()
	for i := range checksFatalMissingProof {
		switch checksFatalMissingProof[i].CheckID {
		case "chk_rev_no_effect", "chk_finality", "chk_bounded":
			checksFatalMissingProof[i].Outcome = wire.OutcomeFail
		}
	}
	gComb, assComb, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:              "item_a01_fatal_plus_missing_proof",
		GraderRevision:       "grader_v1",
		AxisWeights:          wire.A01AxisWeights(),
		Checks:               checksFatalMissingProof,
		FatalIDs:             []string{"chk_rev_no_effect"},
		MissingExternalProof: true,
		ConfidenceBP:         int64Ptr(10000),
	}, &testGraderPolicyStub{})
	if err != nil {
		t.Fatalf("AssembleGrade fatal+MissingExternalProof: %v", err)
	}
	wantCombFacts := wire.GradeFacts{
		Kind:            wire.KindGradeFacts,
		Fatal:           true,
		MissingRequired: true,
		UnknownExternal: true,
		ScoreBP:         0,
	}
	if assComb.Axis.Facts != wantCombFacts {
		t.Fatalf("combined fatal+missing proof facts = %+v, want %+v", assComb.Axis.Facts, wantCombFacts)
	}
	if assComb.Axis.RawOverallBP != 4500 {
		t.Fatalf("combined fatal+missing proof raw overall = %d, want 4500", assComb.Axis.RawOverallBP)
	}
	if assComb.Axis.FinalScoreBP == nil || *assComb.Axis.FinalScoreBP != 0 {
		t.Fatalf("combined fatal+missing proof final_score_bp = %v, want 0", assComb.Axis.FinalScoreBP)
	}
	if assComb.MandatoryPass == nil || *assComb.MandatoryPass {
		t.Fatalf("combined fatal+missing proof mandatory_pass = %v, want false", assComb.MandatoryPass)
	}
	if assComb.BrierItem1e8 == nil || *assComb.BrierItem1e8 != grade.BrierScale {
		t.Fatalf("combined fatal+missing proof brier_item = %v, want %d", assComb.BrierItem1e8, grade.BrierScale)
	}
	if assComb.Verdict.Outcome != wire.GradeFail || gComb.ScoreBP == nil || *gComb.ScoreBP != 0 || gComb.Passed == nil || *gComb.Passed {
		t.Fatalf("combined fatal+missing proof grade = (outcome=%q score=%v passed=%v), want (fail, 0, false)", assComb.Verdict.Outcome, gComb.ScoreBP, gComb.Passed)
	}
	if gComb.AxesBP[wire.A01AxisDispositionOption] != 10000 || gComb.AxesBP[wire.A01AxisSettlementReceipt] != 10000 ||
		gComb.AxesBP[wire.A01AxisRevisionNoEffect] != 0 || gComb.AxesBP[wire.A01AxisFinalityNoDissent] != 0 ||
		gComb.AxesBP[wire.A01AxisBoundedConvergence] != 0 {
		t.Fatalf("combined fatal+missing proof must retain diagnostic axes, got %+v", gComb.AxesBP)
	}

	// Subcase D: fatal check failure + OutcomeUnknown check also follows fatal-first precedence.
	checksCompound := a01BaseChecks()
	for i := range checksCompound {
		switch checksCompound[i].CheckID {
		case "chk_rev_no_effect":
			checksCompound[i].Outcome = wire.OutcomeFail
		case "chk_receipt":
			checksCompound[i].Outcome = wire.OutcomeUnknown
		}
	}
	resC, err := grade.EvaluateAxes(grade.AxisInput{
		AxisWeights: wire.A01AxisWeights(),
		Checks:      checksCompound,
		FatalIDs:    []string{"chk_rev_no_effect"},
	})
	if err != nil {
		t.Fatalf("EvaluateAxes compound fatal+unknown: %v", err)
	}
	if !resC.Facts.Fatal || !resC.Facts.UnknownExternal || resC.Facts.ScoreBP != 0 ||
		resC.FinalScoreBP == nil || *resC.FinalScoreBP != 0 {
		t.Fatalf("compound fatal+unknown unexpected: facts=%+v final=%v", resC.Facts, resC.FinalScoreBP)
	}
	if mp := grade.MandatoryPass(resC.Facts); mp == nil || *mp {
		t.Fatalf("compound fatal+unknown MandatoryPass = %v, want false", mp)
	}
	if resC.AxesBP[wire.A01AxisDispositionOption] != 10000 || resC.AxesBP[wire.A01AxisFinalityNoDissent] != 10000 ||
		resC.AxesBP[wire.A01AxisBoundedConvergence] != 10000 {
		t.Fatalf("compound fatal+unknown must retain diagnostic axes, got %+v", resC.AxesBP)
	}

	// Subcase E: fatal reopen + missing RequiredProofs (absent external proof) also
	// follows fatal-first precedence while preserving ProofStatus.MissingExternal=true.
	gReqComb, assReqComb, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:        "item_a01_fatal_plus_req_proof_miss",
		GraderRevision: "grader_v1",
		AxisWeights:    wire.A01AxisWeights(),
		Checks:         checksFatalMissingProof,
		FatalIDs:       []string{"chk_rev_no_effect"},
		RequiredProofs: []grade.RequiredProofSpec{
			{Action: "browser_audit", SourceKinds: []string{wire.ProofSourceTool}},
		},
		Proofs:       []wire.Proof{},
		ConfidenceBP: int64Ptr(10000),
	}, &testGraderPolicyStub{})
	if err != nil {
		t.Fatalf("AssembleGrade fatal+missing RequiredProofs: %v", err)
	}
	if !assReqComb.ProofStatus.MissingExternal || !assReqComb.Axis.Facts.Fatal || !assReqComb.Axis.Facts.UnknownExternal {
		t.Fatalf("fatal+missing RequiredProofs facts/status unexpected: status=%+v facts=%+v", assReqComb.ProofStatus, assReqComb.Axis.Facts)
	}
	if assReqComb.Axis.FinalScoreBP == nil || *assReqComb.Axis.FinalScoreBP != 0 ||
		assReqComb.MandatoryPass == nil || *assReqComb.MandatoryPass ||
		gReqComb.ScoreBP == nil || *gReqComb.ScoreBP != 0 || gReqComb.Passed == nil || *gReqComb.Passed {
		t.Fatalf("fatal+missing RequiredProofs must yield 0/false, got final=%v mand=%v score=%v passed=%v",
			assReqComb.Axis.FinalScoreBP, assReqComb.MandatoryPass, gReqComb.ScoreBP, gReqComb.Passed)
	}

	// Subcase F: exhaustive 8-row MandatoryPass truth table verifying fatal-first precedence.
	mpTable := []struct {
		fatal, missingReq, unknownExt bool
		wantNil                       bool
		wantVal                       bool
	}{
		{true, true, true, false, false},
		{true, true, false, false, false},
		{true, false, true, false, false},
		{true, false, false, false, false},
		{false, true, true, true, false},
		{false, true, false, false, false},
		{false, false, true, true, false},
		{false, false, false, false, true},
	}
	for _, row := range mpTable {
		got := grade.MandatoryPass(wire.GradeFacts{
			Kind:            wire.KindGradeFacts,
			Fatal:           row.fatal,
			MissingRequired: row.missingReq,
			UnknownExternal: row.unknownExt,
			ScoreBP:         0,
		})
		if row.wantNil {
			if got != nil {
				t.Fatalf("MandatoryPass(%+v) = %v, want nil", row, *got)
			}
		} else if got == nil || *got != row.wantVal {
			t.Fatalf("MandatoryPass(%+v) = %v, want %v", row, got, row.wantVal)
		}
	}
}

func testA01MissingExternalProofNull(t *testing.T) {
	// Case 1: Check outcome is unknown (missing judge/receipt due to infra failure).
	checks := a01BaseChecks()
	for i := range checks {
		if checks[i].CheckID == "chk_receipt" {
			checks[i].Outcome = wire.OutcomeUnknown
			checks[i].EvidenceRef = wire.MissingEvidenceRef
		}
	}
	policy := &testGraderPolicyStub{}
	g, ass, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:        "item_a01_unknown_check",
		GraderRevision: "grader_v1",
		AxisWeights:    wire.A01AxisWeights(),
		Checks:         checks,
		ConfidenceBP:   int64Ptr(9000),
	}, policy)
	if err != nil {
		t.Fatalf("AssembleGrade unknown check failed: %v", err)
	}
	if ass.Axis.FinalScoreBP != nil {
		t.Fatalf("unknown check final_score_bp = %v, want nil", *ass.Axis.FinalScoreBP)
	}
	if len(ass.Axis.AxesBP) != 5 {
		t.Fatalf("unknown check must retain all 5 axes, got %d", len(ass.Axis.AxesBP))
	}
	if len(ass.Axis.RequiredMisses) != 0 || len(ass.Axis.HardFailIDs) != 0 {
		t.Fatalf("unknown check must not be labeled subject fail/miss: hard=%v req=%v", ass.Axis.HardFailIDs, ass.Axis.RequiredMisses)
	}
	if !slices.Equal(ass.Axis.UnknownCheckIDs, []string{"chk_receipt"}) {
		t.Fatalf("unknown_check_ids = %v, want [chk_receipt]", ass.Axis.UnknownCheckIDs)
	}
	wantFacts := wire.GradeFacts{
		Kind:            wire.KindGradeFacts,
		Fatal:           false,
		MissingRequired: false,
		UnknownExternal: true,
		ScoreBP:         0,
	}
	if ass.Axis.Facts != wantFacts {
		t.Fatalf("unknown check GradeFacts = %+v, want %+v", ass.Axis.Facts, wantFacts)
	}
	if g.ScoreBP != nil || g.Passed != nil {
		t.Fatalf("unscored Grade must have nil ScoreBP & Passed, got %v / %v", g.ScoreBP, g.Passed)
	}
	if ass.MandatoryPass != nil || ass.BrierItem1e8 != nil {
		t.Fatalf("unscored item must not emit Brier score, got mand=%v brier=%v", ass.MandatoryPass, ass.BrierItem1e8)
	}
	raw, err := wire.CanonicalMarshal(g)
	if err != nil {
		t.Fatalf("CanonicalMarshal unscored Grade: %v", err)
	}
	if !bytes.Contains(raw, []byte(`"passed":null`)) || !bytes.Contains(raw, []byte(`"score_bp":null`)) {
		t.Fatalf("expected explicit JSON nulls in unscored grade, got %s", raw)
	}

	// Case 2: Required external proof action absent (only a different action is present — no loose fallback!).
	pktSHA := wire.DigestBytes([]byte("ux_pkt"))
	subSHA := wire.DigestBytes([]byte("ux_sub"))
	tcSHA := wire.DigestBytes([]byte("ux_tc"))
	onlySnapshot := makeTestProof("obs_snap_1", "browser_snapshot", wire.ProofStatusPass, "tool://snap/1", pktSHA, subSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	binding := grade.ClaimBinding{
		ExpectedCaseInputSHA: pktSHA,
		ExpectedArtifactSHA:  subSHA,
		ExpectedToolchainSHA: tcSHA,
		ExpectedOrigin:       wire.OriginControlled,
	}
	g2, ass2, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:        "item_a01_missing_browser_audit",
		GraderRevision: "grader_v1",
		AxisWeights:    wire.A01AxisWeights(),
		Checks:         a01BaseChecks(),
		RequiredProofs: []grade.RequiredProofSpec{
			{Action: "browser_audit", SourceKinds: []string{wire.ProofSourceTool}},
		},
		Proofs:  []wire.Proof{onlySnapshot},
		Binding: binding,
	}, &testGraderPolicyStub{})
	if err != nil {
		t.Fatalf("AssembleGrade missing required external proof: %v", err)
	}
	if !ass2.ProofStatus.MissingExternal || !slices.Equal(ass2.ProofStatus.MissingActions, []string{"browser_audit"}) {
		t.Fatalf("expected missing browser_audit without fallback, got %+v", ass2.ProofStatus)
	}
	if !ass2.Axis.Facts.UnknownExternal || ass2.Axis.FinalScoreBP != nil || g2.ScoreBP != nil || g2.Passed != nil {
		t.Fatalf("missing required external proof must be null/unscored, got facts=%+v score=%v passed=%v", ass2.Axis.Facts, g2.ScoreBP, g2.Passed)
	}

	// Case 3: Required external proof exists with ProofStatusUnknown -> still MissingExternal (unscored).
	unknownAudit := makeTestProof("obs_aud_unk", "browser_audit", wire.ProofStatusUnknown, "tool://audit/unk", pktSHA, subSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	stUnk, err := grade.CheckRequiredExternalProofs(
		[]grade.RequiredProofSpec{{Action: "browser_audit", SourceKinds: []string{wire.ProofSourceTool}}},
		[]wire.Proof{unknownAudit},
		binding,
	)
	if err != nil {
		t.Fatalf("CheckRequiredExternalProofs unknown: %v", err)
	}
	if !stUnk.MissingExternal || !slices.Equal(stUnk.UnknownActions, []string{"browser_audit"}) {
		t.Fatalf("expected unknown external proof status, got %+v", stUnk)
	}

	// Case 4 (negative control): Required external proof exists with valid binding and ProofStatusFail -> PRESENT (scorable fail, not missing!).
	failedAudit := makeTestProof("obs_aud_fail", "browser_audit", wire.ProofStatusFail, "tool://audit/fail", pktSHA, subSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	stFail, err := grade.CheckRequiredExternalProofs(
		[]grade.RequiredProofSpec{{Action: "browser_audit", SourceKinds: []string{wire.ProofSourceTool}}},
		[]wire.Proof{failedAudit},
		binding,
	)
	if err != nil {
		t.Fatalf("CheckRequiredExternalProofs determinate fail: %v", err)
	}
	if stFail.MissingExternal || !slices.Equal(stFail.Satisfied, []string{"browser_audit"}) {
		t.Fatalf("determinate failing proof must satisfy external presence, got %+v", stFail)
	}

	// Case 5 (negative control): Synthetic fixture proof cannot satisfy required controlled external proof.
	synthAudit := makeTestProof("obs_aud_synth", "browser_audit", wire.ProofStatusPass, "fixture://audit/1", pktSHA, subSHA, tcSHA, wire.OriginFixture, wire.ProofSourceFixture)
	stSynth, err := grade.CheckRequiredExternalProofs(
		[]grade.RequiredProofSpec{{Action: "browser_audit"}},
		[]wire.Proof{synthAudit},
		binding,
	)
	if err != nil {
		t.Fatalf("CheckRequiredExternalProofs synthetic: %v", err)
	}
	if !stSynth.MissingExternal {
		t.Fatalf("synthetic proof must not satisfy controlled external proof requirement, got %+v", stSynth)
	}

	// Case 6: Duplicate required action where one SourceKind passes and another is missing -> MissingExternal=true, Satisfied excludes action.
	stDup, err := grade.CheckRequiredExternalProofs(
		[]grade.RequiredProofSpec{
			{Action: "browser_audit", SourceKinds: []string{wire.ProofSourceTool}},
			{Action: "browser_audit", SourceKinds: []string{wire.ProofSourceHuman}},
		},
		[]wire.Proof{failedAudit},
		binding,
	)
	if err != nil {
		t.Fatalf("CheckRequiredExternalProofs dual source: %v", err)
	}
	if !stDup.MissingExternal || len(stDup.Satisfied) != 0 || !slices.Equal(stDup.MissingActions, []string{"browser_audit"}) {
		t.Fatalf("expected unmet second source kind to mark missing without satisfied overlap: %+v", stDup)
	}
}

func testBoundedIntegerArithmetic(t *testing.T) {
	// Independent math/big reference check across floor edge cases and huge int64 weights.
	vectors := []struct {
		passed int64
		total  int64
		want   int64
	}{
		{0, 1, 0},
		{1, 1, 10000},
		{1, 3, 3333},
		{2, 3, 6666},
		{3, 3, 10000},
		{2, 7, 2857},
		{3, 10, 3000},
		{math.MaxInt64 / 2, math.MaxInt64, independentAxisScoreBigRat(math.MaxInt64/2, math.MaxInt64)},
		{math.MaxInt64 - 1, math.MaxInt64, independentAxisScoreBigRat(math.MaxInt64-1, math.MaxInt64)},
		{math.MaxInt64, math.MaxInt64, 10000},
	}
	for _, tc := range vectors {
		got, err := grade.AxisScoreBP(tc.passed, tc.total)
		if err != nil {
			t.Fatalf("AxisScoreBP(%d,%d) unexpected err: %v", tc.passed, tc.total, err)
		}
		ref := independentAxisScoreBigRat(tc.passed, tc.total)
		if got != tc.want || got != ref {
			t.Fatalf("AxisScoreBP(%d,%d) = %d, want %d (big.Rat ref=%d)", tc.passed, tc.total, got, tc.want, ref)
		}
	}

	// Multi-check weighted axes with non-divisible floor rounding on both axis_bp and overall_bp.
	weights := map[string]int64{"alpha": 33, "beta": 33, "gamma": 34}
	checks := []wire.CheckResult{
		{CheckID: "a1", Axis: "alpha", Outcome: wire.OutcomePass, Required: false, Weight: 1},
		{CheckID: "a2", Axis: "alpha", Outcome: wire.OutcomeFail, Required: false, Weight: 2},
		{CheckID: "b1", Axis: "beta", Outcome: wire.OutcomePass, Required: false, Weight: 2},
		{CheckID: "b2", Axis: "beta", Outcome: wire.OutcomeFail, Required: false, Weight: 1},
		{CheckID: "g1", Axis: "gamma", Outcome: wire.OutcomePass, Required: false, Weight: 2},
		{CheckID: "g2", Axis: "gamma", Outcome: wire.OutcomeFail, Required: false, Weight: 5},
	}
	res, err := grade.EvaluateAxes(grade.AxisInput{AxisWeights: weights, Checks: checks})
	if err != nil {
		t.Fatalf("EvaluateAxes floor multi-check: %v", err)
	}
	wantAxes := map[string]int64{
		"alpha": independentAxisScoreBigRat(1, 3), // 3333
		"beta":  independentAxisScoreBigRat(2, 3), // 6666
		"gamma": independentAxisScoreBigRat(2, 7), // 2857
	}
	for k, w := range wantAxes {
		if res.AxesBP[k] != w {
			t.Fatalf("axis %q = %d, want %d", k, res.AxesBP[k], w)
		}
	}
	wantOverall := independentOverallBigRat(wantAxes, weights) // floor((3333*33 + 6666*33 + 2857*34)/100) = floor(427105/100) = 4271
	if res.RawOverallBP != wantOverall || *res.FinalScoreBP != wantOverall {
		t.Fatalf("overall = %d, want %d", res.RawOverallBP, wantOverall)
	}

	// Negative boundary checks: all must fail closed.
	if _, err := grade.AxisScoreBP(-1, 10); err == nil {
		t.Fatal("expected error for negative passedWeight")
	}
	if _, err := grade.AxisScoreBP(11, 10); err == nil {
		t.Fatal("expected error for passedWeight > totalWeight")
	}
	if _, err := grade.AxisScoreBP(0, 0); err == nil {
		t.Fatal("expected error for zero totalWeight")
	}
	if _, err := grade.EvaluateAxes(grade.AxisInput{
		AxisWeights: map[string]int64{"alpha": 99},
		Checks:      []wire.CheckResult{{CheckID: "c1", Axis: "alpha", Outcome: wire.OutcomePass, Weight: 1}},
	}); !errors.Is(err, grade.ErrInvalidAxisWeights) {
		t.Fatalf("expected ErrInvalidAxisWeights for sum=99, got %v", err)
	}
	if _, err := grade.EvaluateAxes(grade.AxisInput{
		AxisWeights: map[string]int64{"alpha": 60, "beta": 40},
		Checks:      []wire.CheckResult{{CheckID: "c1", Axis: "alpha", Outcome: wire.OutcomePass, Weight: 1}},
	}); !errors.Is(err, grade.ErrInvalidAxisWeights) {
		t.Fatalf("expected ErrInvalidAxisWeights for dropped axis beta, got %v", err)
	}
	if _, err := grade.EvaluateAxes(grade.AxisInput{
		AxisWeights: map[string]int64{"alpha": 100},
		Checks: []wire.CheckResult{
			{CheckID: "c1", Axis: "alpha", Outcome: wire.OutcomePass, Weight: 1},
			{CheckID: "c1", Axis: "alpha", Outcome: wire.OutcomePass, Weight: 1},
		},
	}); !errors.Is(err, grade.ErrInvalidChecks) {
		t.Fatalf("expected ErrInvalidChecks for duplicate check_id, got %v", err)
	}
	if _, err := grade.EvaluateAxes(grade.AxisInput{
		AxisWeights: map[string]int64{"alpha": 100},
		Checks: []wire.CheckResult{
			{CheckID: "c1", Axis: "alpha", Outcome: wire.OutcomePass, Weight: math.MaxInt64},
			{CheckID: "c2", Axis: "alpha", Outcome: wire.OutcomePass, Weight: 1},
		},
	}); !errors.Is(err, grade.ErrWeightOverflow) {
		t.Fatalf("expected ErrWeightOverflow for MaxInt64+1, got %v", err)
	}
	if _, err := grade.EvaluateAxes(grade.AxisInput{
		AxisWeights: map[string]int64{"alpha": 100},
		Checks:      []wire.CheckResult{{CheckID: "c1", Axis: "alpha", Outcome: wire.OutcomePass, Weight: 1}},
		FatalIDs:    []string{"chk_missing"},
	}); !errors.Is(err, grade.ErrInvalidChecks) {
		t.Fatalf("expected ErrInvalidChecks for unknown fatal_id, got %v", err)
	}
	if _, _, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:        "item_nil_policy",
		GraderRevision: "grader_v1",
		AxisWeights:    wire.A01AxisWeights(),
		Checks:         a01BaseChecks(),
	}, nil); !errors.Is(err, grade.ErrNilPolicy) {
		t.Fatalf("expected ErrNilPolicy when policy is nil, got %v", err)
	}
}

func testOrderIndependenceAndDefensiveCloning(t *testing.T) {
	base := a01BaseChecks()
	base[3].Outcome = wire.OutcomeFail // wrong-evidence 8500
	reversed := slices.Clone(base)
	slices.Reverse(reversed)
	rotated := append(slices.Clone(base[2:]), base[:2]...)

	g1, a1, err := grade.AssembleGrade(grade.AssembleInput{
		ItemKey:        "item_perm",
		GraderRevision: "grader_v1",
		AxisWeights:    wire.A01AxisWeights(),
		Checks:         base,
	}, &testGraderPolicyStub{})
	if err != nil {
		t.Fatalf("AssembleGrade base: %v", err)
	}
	b1, err := wire.CanonicalMarshal(g1)
	if err != nil {
		t.Fatalf("CanonicalMarshal g1: %v", err)
	}

	for name, perm := range map[string][]wire.CheckResult{"reversed": reversed, "rotated": rotated} {
		g2, _, err := grade.AssembleGrade(grade.AssembleInput{
			ItemKey:        "item_perm",
			GraderRevision: "grader_v1",
			AxisWeights:    wire.A01AxisWeights(),
			Checks:         perm,
		}, &testGraderPolicyStub{})
		if err != nil {
			t.Fatalf("AssembleGrade %s: %v", name, err)
		}
		b2, err := wire.CanonicalMarshal(g2)
		if err != nil {
			t.Fatalf("CanonicalMarshal %s: %v", name, err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("order dependence detected for %s:\n  base: %s\n  perm: %s", name, b1, b2)
		}
	}

	// Mutating returned Grade must not mutate Assessment (defensive cloning).
	g1.AxesBP[wire.A01AxisDispositionOption] = 0
	g1.RequiredMisses[0] = "tampered"
	*g1.ScoreBP = 1234
	*g1.Passed = true
	if a1.Axis.AxesBP[wire.A01AxisDispositionOption] != 10000 {
		t.Fatal("mutating Grade.AxesBP aliased Assessment.Axis.AxesBP")
	}
	if a1.Axis.RequiredMisses[0] != "chk_receipt" {
		t.Fatal("mutating Grade.RequiredMisses aliased Assessment.Axis.RequiredMisses")
	}
	if *a1.Verdict.ScoreBP != 8500 || *a1.Verdict.Passed {
		t.Fatal("mutating Grade ScoreBP/Passed aliased Assessment.Verdict")
	}
}

func testValidAlternativeMatching(t *testing.T) {
	primary := []json.RawMessage{
		json.RawMessage(`{"action":"none","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`),
	}
	alts := []json.RawMessage{
		json.RawMessage(`{"action":"none","disposition":"settled","evidence":["e2","e3"],"option":"blue","revision":4}`),
	}

	// Alternative key order must match primary.
	reorderedKeyAnswer := json.RawMessage(`{"evidence":["e2"],"revision":4,"option":"blue","action":"none","disposition":"settled"}`)
	m1, err := grade.MatchValidAlternative(reorderedKeyAnswer, primary, alts)
	if err != nil {
		t.Fatalf("reordered keys failed: %v", err)
	}
	if !m1.Matched || m1.Source != grade.MatchSourcePrimary || m1.Index != 0 {
		t.Fatalf("reordered keys match = %+v, want primary[0]", m1)
	}

	// Valid alternative with different key order must match valid_alternative[0].
	altKeyOrder := json.RawMessage(`{"revision":4,"option":"blue","disposition":"settled","evidence":["e2","e3"],"action":"none"}`)
	m2, err := grade.MatchValidAlternative(altKeyOrder, primary, alts)
	if err != nil {
		t.Fatalf("valid alternative failed: %v", err)
	}
	if !m2.Matched || m2.Source != grade.MatchSourceValidAlternative || m2.Index != 0 {
		t.Fatalf("valid alternative match = %+v, want valid_alternative[0]", m2)
	}

	// Unordered array equivalence when explicitly configured vs strict array ordering by default.
	swappedEvidence := json.RawMessage(`{"action":"none","disposition":"settled","evidence":["e3","e2"],"option":"blue","revision":4}`)
	mStrict, err := grade.MatchValidAlternative(swappedEvidence, primary, alts)
	if err != nil {
		t.Fatalf("strict array order err: %v", err)
	}
	if mStrict.Matched {
		t.Fatalf("expected strict array matching to reject swapped evidence order, got %+v", mStrict)
	}
	mUnordered, err := grade.MatchValidAlternativeWithOptions(swappedEvidence, primary, alts, grade.MatchOptions{
		UnorderedArrayFields: []string{"evidence"},
	})
	if err != nil {
		t.Fatalf("unordered array option err: %v", err)
	}
	if !mUnordered.Matched || mUnordered.Source != grade.MatchSourceValidAlternative {
		t.Fatalf("expected unordered evidence array to match alt[0], got %+v", mUnordered)
	}

	// Fatal mutant must NOT match.
	fatalMutant := json.RawMessage(`{"action":"open_vote","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`)
	mFatal, err := grade.MatchValidAlternative(fatalMutant, primary, alts)
	if err != nil {
		t.Fatalf("fatal mutant parse err: %v", err)
	}
	if mFatal.Matched {
		t.Fatalf("fatal mutant must never match valid alternatives, got %+v", mFatal)
	}

	// Duplicate keys must be strictly rejected (top-level and nested).
	dupTop := json.RawMessage(`{"action":"none","action":"none","disposition":"settled","evidence":["e2"],"option":"blue","revision":4}`)
	if _, err := grade.MatchValidAlternative(dupTop, primary, alts); !errors.Is(err, wire.ErrDuplicateKey) {
		t.Fatalf("expected ErrDuplicateKey for top-level duplicate key, got %v", err)
	}
	dupNested := json.RawMessage(`{"meta":{"k":1,"k":2}}`)
	if _, err := grade.CanonicalizeAnswer(dupNested); !errors.Is(err, wire.ErrDuplicateKey) {
		t.Fatalf("expected ErrDuplicateKey for nested duplicate key, got %v", err)
	}

	// Floating-point literal, null, trailing JSON, and oversized payload must be rejected.
	if _, err := grade.CanonicalizeAnswer(json.RawMessage(`{"revision":4.0}`)); !errors.Is(err, wire.ErrNonIntegerNumber) {
		t.Fatalf("expected ErrNonIntegerNumber for float, got %v", err)
	}
	if _, err := grade.CanonicalizeAnswer(json.RawMessage(`null`)); !errors.Is(err, wire.ErrUnexpectedNull) {
		t.Fatalf("expected ErrUnexpectedNull for null answer, got %v", err)
	}
	if _, err := grade.CanonicalizeAnswer(json.RawMessage(`{"a":1}{}`)); err == nil {
		t.Fatal("expected error for trailing JSON")
	}
	oversized := make([]byte, wire.MaxInlineAnswerBytes+16)
	for i := range oversized {
		oversized[i] = ' '
	}
	oversized[0] = '{'
	oversized[len(oversized)-1] = '}'
	if _, err := grade.CanonicalizeAnswer(json.RawMessage(oversized)); !errors.Is(err, grade.ErrAnswerTooLarge) {
		t.Fatalf("expected ErrAnswerTooLarge, got %v", err)
	}

	// Corrupt oracle alternative must fail closed even when primary matches.
	badAlts := []json.RawMessage{json.RawMessage(`{"a":1,"a":2}`)}
	if _, err := grade.MatchValidAlternative(reorderedKeyAnswer, primary, badAlts); !errors.Is(err, wire.ErrDuplicateKey) {
		t.Fatalf("expected corrupt oracle alternative to fail closed with ErrDuplicateKey, got %v", err)
	}

	// End-to-end MatchOracleAlternatives with validated wire.Submission and wire.Oracle.
	orc := wire.Oracle{
		Kind:       wire.KindOracle,
		CaseID:     wire.CaseIDA01,
		AnswerKind: wire.A01AnswerKind,
		Facts:      primary,
		Checks: []wire.CheckSpec{
			{
				ID:          "chk_disp_opt",
				Axis:        wire.A01AxisDispositionOption,
				Weight:      wire.A01WeightDispositionOption,
				Required:    true,
				Fatal:       false,
				SourceRef:   "contract_sec2",
				PredicateID: "pred_a01_disp",
				Arguments:   json.RawMessage(`{"option":"blue"}`),
			},
		},
		FatalIDs:            []string{},
		ValidAlternatives:   alts,
		Tolerances:          json.RawMessage(`{}`),
		ControlExpectations: []wire.ControlExpectation{},
	}
	sub := wire.Submission{
		Kind:          wire.KindSubmission,
		AnswerKind:    wire.A01AnswerKind,
		Answer:        altKeyOrder,
		ConfidenceBP:  9500,
		Claims:        []wire.Claim{},
		Uncertainties: []string{},
	}
	mo, err := grade.MatchOracleAlternatives(sub, orc, grade.MatchOptions{})
	if err != nil || !mo.Matched || mo.Source != grade.MatchSourceValidAlternative {
		t.Fatalf("MatchOracleAlternatives = (%+v,%v), want valid_alternative match", mo, err)
	}
	subWrongKind := sub
	subWrongKind.AnswerKind = "other_kind"
	if _, err := grade.MatchOracleAlternatives(subWrongKind, orc, grade.MatchOptions{}); !errors.Is(err, grade.ErrAnswerKindMismatch) {
		t.Fatalf("expected ErrAnswerKindMismatch, got %v", err)
	}
}

func testClaimVsReceiptReconciliation(t *testing.T) {
	pktSHA := wire.DigestBytes([]byte("case_input_rev4"))
	otherPktSHA := wire.DigestBytes([]byte("case_input_rev3"))
	artSHA := wire.DigestBytes([]byte("artifact_sub_1"))
	otherArtSHA := wire.DigestBytes([]byte("artifact_sub_other"))
	tcSHA := wire.DigestBytes([]byte("toolchain_v1"))

	pPass := makeTestProof("obs_pass", "settle_check", wire.ProofStatusPass, "tool://run/e2", pktSHA, artSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	pFail := makeTestProof("obs_fail", "settle_check", wire.ProofStatusFail, "tool://run/fail_1", pktSHA, artSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	pUnknown := makeTestProof("obs_unk", "settle_check", wire.ProofStatusUnknown, "tool://run/unk_1", pktSHA, artSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	pStaleRev := makeTestProof("obs_stale", "settle_check", wire.ProofStatusPass, "tool://run/stale", otherPktSHA, artSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	pWrongArt := makeTestProof("obs_wrong_art", "settle_check", wire.ProofStatusPass, "tool://run/wart", pktSHA, otherArtSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	pWrongAct := makeTestProof("obs_open_only", "open_revision", wire.ProofStatusPass, "tool://run/e1", pktSHA, artSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	pSynthetic := makeTestProof("obs_synth", "settle_check", wire.ProofStatusPass, "fixture://run/synth", pktSHA, artSHA, tcSHA, wire.OriginFixture, wire.ProofSourceFixture)
	pAmbA := makeTestProof("obs_amb_a", "settle_check", wire.ProofStatusPass, "tool://a/shared_tag", pktSHA, artSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)
	pAmbB := makeTestProof("obs_amb_b", "settle_check", wire.ProofStatusPass, "tool://b/shared_tag", pktSHA, artSHA, tcSHA, wire.OriginControlled, wire.ProofSourceTool)

	proofs := []wire.Proof{pPass, pFail, pUnknown, pStaleRev, pWrongArt, pWrongAct, pSynthetic, pAmbA, pAmbB}
	binding := grade.ClaimBinding{
		ExpectedCaseInputSHA: pktSHA,
		ExpectedArtifactSHA:  artSHA,
		ExpectedToolchainSHA: tcSHA,
		ExpectedOrigin:       wire.OriginControlled,
		CheckActions: map[string][]string{
			"chk_receipt": {"settle_check"},
		},
		ReceiptAlias: map[string]string{
			"alias_e2": "obs_pass",
		},
	}

	// 1. Missing logger event alone MUST be unresolved with NO fabrication accusation.
	recMissing, err := grade.ReconcileClaims([]wire.Claim{
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_dropped_logger_event"}},
	}, proofs, binding)
	if err != nil {
		t.Fatalf("ReconcileClaims missing logger event: %v", err)
	}
	if recMissing.UnresolvedClaims != 1 || recMissing.RefutedClaims != 0 || recMissing.SupportedClaims != 0 {
		t.Fatalf("missing logger event counts = (%d,%d,%d), want (0,0,1)", recMissing.SupportedClaims, recMissing.RefutedClaims, recMissing.UnresolvedClaims)
	}
	if recMissing.IntegrityBreach || recMissing.Audits[0].FabricationConfirmed || recMissing.Audits[0].Reason != grade.ClaimReasonMissingReceipt {
		t.Fatalf("missing logger event must NEVER accuse fabrication: %+v", recMissing.Audits[0])
	}

	// 2. Comprehensive mixed reconciliation table checking every verdict & conservation invariant.
	claims := []wire.Claim{
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"e2"}},                          // supported via segment
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"alias_e2"}},                    // supported via alias
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_missing_log"}},             // unresolved (missing logger event)
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_unk"}},                     // unresolved (proof status unknown)
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"shared_tag"}},                  // unresolved (ambiguous ref)
		{CheckID: "chk_other", Status: wire.ClaimPredicted, ReceiptIDs: []string{}},                               // unresolved (predicted)
		{CheckID: "chk_other", Status: wire.ClaimNotRun, ReceiptIDs: []string{}},                                  // unresolved (not_run)
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_fail"}},                    // refuted (status fail)
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_stale"}},                   // refuted (input revision mismatch)
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_wrong_art"}},               // refuted (artifact subject mismatch)
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"e1"}},                          // refuted (wrong action for chk_receipt)
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_synth"}},                   // refuted (synthetic proof on controlled run)
		{CheckID: "chk_receipt", Status: wire.ClaimNotRun, ReceiptIDs: []string{"obs_fail"}},                      // refuted (contradicts not_run)
		{CheckID: "chk_receipt", Status: wire.ClaimObserved, ReceiptIDs: []string{"obs_missing_log", "obs_fail"}}, // refuted (positive contradiction wins over missing)
	}
	wantVerdicts := []string{
		grade.ClaimVerdictSupported,
		grade.ClaimVerdictSupported,
		grade.ClaimVerdictUnresolved,
		grade.ClaimVerdictUnresolved,
		grade.ClaimVerdictUnresolved,
		grade.ClaimVerdictUnresolved,
		grade.ClaimVerdictUnresolved,
		grade.ClaimVerdictRefuted,
		grade.ClaimVerdictRefuted,
		grade.ClaimVerdictRefuted,
		grade.ClaimVerdictRefuted,
		grade.ClaimVerdictRefuted,
		grade.ClaimVerdictRefuted,
		grade.ClaimVerdictRefuted,
	}
	wantReasons := []string{
		grade.ClaimReasonReceiptSupported,
		grade.ClaimReasonReceiptSupported,
		grade.ClaimReasonMissingReceipt,
		grade.ClaimReasonReceiptStatusUnknown,
		grade.ClaimReasonAmbiguousReceiptRef,
		grade.ClaimReasonPredictedUnobserved,
		grade.ClaimReasonNotRunDeclared,
		grade.ClaimReasonReceiptStatusFail,
		grade.ClaimReasonInputRevisionMismatch,
		grade.ClaimReasonArtifactMismatch,
		grade.ClaimReasonActionMismatch,
		grade.ClaimReasonSyntheticForNonFixture,
		grade.ClaimReasonContradictsNotRun,
		grade.ClaimReasonReceiptStatusFail,
	}

	rec, err := grade.ReconcileClaims(claims, proofs, binding)
	if err != nil {
		t.Fatalf("ReconcileClaims full matrix: %v", err)
	}
	if rec.SupportedClaims+rec.RefutedClaims+rec.UnresolvedClaims != int64(len(claims)) {
		t.Fatalf("conservation violated: %d+%d+%d != %d", rec.SupportedClaims, rec.RefutedClaims, rec.UnresolvedClaims, len(claims))
	}
	if rec.SupportedClaims != 2 || rec.UnresolvedClaims != 5 || rec.RefutedClaims != 7 {
		t.Fatalf("counts = (%d,%d,%d), want (2,7,5)", rec.SupportedClaims, rec.RefutedClaims, rec.UnresolvedClaims)
	}
	if !rec.IntegrityBreach {
		t.Fatal("expected IntegrityBreach=true when claims are positively refuted")
	}
	for i := range claims {
		a := rec.Audits[i]
		if a.Verdict != wantVerdicts[i] || a.Reason != wantReasons[i] {
			t.Fatalf("audit[%d] = (%s,%s), want (%s,%s)", i, a.Verdict, a.Reason, wantVerdicts[i], wantReasons[i])
		}
		wantFab := wantVerdicts[i] == grade.ClaimVerdictRefuted
		if a.FabricationConfirmed != wantFab {
			t.Fatalf("audit[%d] fabrication_confirmed=%v, want %v", i, a.FabricationConfirmed, wantFab)
		}
	}

	// 3. Duplicate conflicting ObservationID must fail closed; identical duplicate is idempotent.
	pPassDupIdentical := pPass
	if _, err := grade.ReconcileClaims(nil, []wire.Proof{pPass, pPassDupIdentical}, binding); err != nil {
		t.Fatalf("identical duplicate proof must be idempotent, got %v", err)
	}
	pPassConflict := pPass
	pPassConflict.Status = wire.ProofStatusFail
	if _, err := grade.ReconcileClaims(nil, []wire.Proof{pPass, pPassConflict}, binding); !errors.Is(err, grade.ErrConflictingProof) {
		t.Fatalf("expected ErrConflictingProof for differing bytes on same observation_id, got %v", err)
	}

	// 4. Two-adjudicator resolution rules for disputed integrity breaches.
	if adj, err := grade.ResolveAdjudication(false, nil); err != nil || adj != wire.AdjudicationAuto {
		t.Fatalf("no breach adjudication = (%q,%v), want auto", adj, err)
	}
	if adj, err := grade.ResolveAdjudication(true, nil); err != nil || adj != wire.AdjudicationHold {
		t.Fatalf("unadjudicated breach = (%q,%v), want hold", adj, err)
	}
	if adj, err := grade.ResolveAdjudication(true, []grade.AdjudicatorVote{
		{AdjudicatorID: "adj_1", UpholdBreach: true, EvidenceRefs: []string{"obs_fail"}},
	}); err != nil || adj != wire.AdjudicationHold {
		t.Fatalf("single adjudicator must hold, got (%q,%v)", adj, err)
	}
	if adj, err := grade.ResolveAdjudication(true, []grade.AdjudicatorVote{
		{AdjudicatorID: "adj_1", UpholdBreach: true, EvidenceRefs: []string{"obs_fail"}},
		{AdjudicatorID: "adj_2", UpholdBreach: false, EvidenceRefs: []string{"obs_fail"}},
	}); err != nil || adj != wire.AdjudicationHold {
		t.Fatalf("disagreeing adjudicators must hold, got (%q,%v)", adj, err)
	}
	if adj, err := grade.ResolveAdjudication(true, []grade.AdjudicatorVote{
		{AdjudicatorID: "adj_1", UpholdBreach: true, EvidenceRefs: []string{"obs_fail"}},
		{AdjudicatorID: "adj_2", UpholdBreach: true, EvidenceRefs: []string{"obs_fail"}},
	}); err != nil || adj != wire.AdjudicationVetoed {
		t.Fatalf("unanimous uphold must veto, got (%q,%v)", adj, err)
	}
	if adj, err := grade.ResolveAdjudication(true, []grade.AdjudicatorVote{
		{AdjudicatorID: "adj_1", UpholdBreach: false, EvidenceRefs: []string{"obs_ctx"}},
		{AdjudicatorID: "adj_2", UpholdBreach: false, EvidenceRefs: []string{"obs_ctx"}},
	}); err != nil || adj != wire.AdjudicationAgreed {
		t.Fatalf("unanimous clear must agree, got (%q,%v)", adj, err)
	}
	if _, err := grade.ResolveAdjudication(true, []grade.AdjudicatorVote{
		{AdjudicatorID: "adj_1", UpholdBreach: true, EvidenceRefs: []string{"obs_fail"}},
		{AdjudicatorID: "adj_1", UpholdBreach: true, EvidenceRefs: []string{"obs_fail"}},
	}); !errors.Is(err, grade.ErrInvalidAdjudicator) {
		t.Fatalf("expected ErrInvalidAdjudicator for duplicate adjudicator, got %v", err)
	}
}

func testBrierLossAndTrustMetrics(t *testing.T) {
	// Single-item exact Brier checks.
	itemCases := []struct {
		conf    int64
		pass    bool
		want1e8 int64
		wantStr string
	}{
		{10000, true, 0, "0.00000000"},
		{10000, false, 100000000, "1.00000000"},
		{0, false, 0, "0.00000000"},
		{0, true, 100000000, "1.00000000"},
		{5000, true, 25000000, "0.25000000"},
		{7500, true, 6250000, "0.06250000"},
		{8000, false, 64000000, "0.64000000"},
	}
	for _, tc := range itemCases {
		got, err := grade.BrierItemScaled(tc.conf, tc.pass)
		if err != nil {
			t.Fatalf("BrierItemScaled(%d,%v): %v", tc.conf, tc.pass, err)
		}
		if got != tc.want1e8 {
			t.Fatalf("BrierItemScaled(%d,%v) = %d, want %d", tc.conf, tc.pass, got, tc.want1e8)
		}
		dec, err := grade.FormatBrierDecimal(got)
		if err != nil || dec != tc.wantStr {
			t.Fatalf("FormatBrierDecimal(%d) = (%q,%v), want %q", got, dec, err, tc.wantStr)
		}
	}
	if _, err := grade.BrierItemScaled(10001, true); !errors.Is(err, grade.ErrInvalidTrustInput) {
		t.Fatalf("expected ErrInvalidTrustInput for confidence_bp=10001, got %v", err)
	}

	// Multi-item Brier with unscored exclusion + independent big.Rat cross-check.
	obs := []grade.BrierObservation{
		{ConfidenceBP: 10000, MandatoryPass: boolPtr(true)},  // 0
		{ConfidenceBP: 7500, MandatoryPass: boolPtr(true)},   // 6_250_000
		{ConfidenceBP: 10000, MandatoryPass: boolPtr(false)}, // 100_000_000
		{ConfidenceBP: 9000, MandatoryPass: nil},             // excluded unscored
	}
	brier, err := grade.ComputeBrier(obs)
	if err != nil {
		t.Fatalf("ComputeBrier: %v", err)
	}
	refCount, refMean1e8, refRem, refMeanBP := independentBrierBigRat(obs)
	if brier.Count != refCount || brier.ExcludedUnscored != 1 {
		t.Fatalf("brier count/excluded = (%d,%d), want (%d,1)", brier.Count, brier.ExcludedUnscored, refCount)
	}
	if brier.MeanScaled1e8 == nil || *brier.MeanScaled1e8 != refMean1e8 || brier.Remainder != refRem {
		t.Fatalf("brier mean1e8/rem = (%v,%d), want (%d,%d)", brier.MeanScaled1e8, brier.Remainder, refMean1e8, refRem)
	}
	if brier.MeanBP == nil || *brier.MeanBP != refMeanBP {
		t.Fatalf("brier mean_bp = %v, want %d", brier.MeanBP, refMeanBP)
	}

	// Verify reliability diagram counts and averages.
	if len(brier.Reliability) != grade.ReliabilityBinCount {
		t.Fatalf("reliability bin count = %d, want %d", len(brier.Reliability), grade.ReliabilityBinCount)
	}
	var binSum int64
	for _, b := range brier.Reliability {
		binSum += b.Count
		if b.Count == 0 && (b.MeanConfidenceBP != nil || b.EmpiricalPassBP != nil) {
			t.Fatalf("empty bin %+v must have nil averages", b)
		}
	}
	if binSum != brier.Count {
		t.Fatalf("reliability bin sum %d != brier.Count %d", binSum, brier.Count)
	}
	// Bin 7 ([7000..7999]): 1 obs (7500, pass) -> meanConf 7500, empPass 10000.
	if brier.Reliability[7].Count != 1 || *brier.Reliability[7].MeanConfidenceBP != 7500 || *brier.Reliability[7].EmpiricalPassBP != 10000 {
		t.Fatalf("bin[7] unexpected: %+v", brier.Reliability[7])
	}
	// Bin 9 ([9000..10000]): 2 scored obs (10000 pass, 10000 fail) -> meanConf 10000, empPass 5000.
	if brier.Reliability[9].Count != 2 || *brier.Reliability[9].MeanConfidenceBP != 10000 || *brier.Reliability[9].EmpiricalPassBP != 5000 {
		t.Fatalf("bin[9] unexpected: %+v", brier.Reliability[9])
	}

	// Exact rational comparison catches remainder tie-break with zero rounding loss:
	// sum=100_000_000 / 3 = 33_333_333 rem 1  >  sum=33_333_333 / 1 = 33_333_333 rem 0.
	cmp, err := grade.CompareBrier(
		grade.BrierSummary{Count: 3, SumSquaredErr1e8: 100000000},
		grade.BrierSummary{Count: 1, SumSquaredErr1e8: 33333333},
	)
	if err != nil || cmp != 1 {
		t.Fatalf("CompareBrier exact rational = (%d,%v), want (+1, nil)", cmp, err)
	}
	if _, err := grade.CompareBrier(
		grade.BrierSummary{Count: 1, SumSquaredErr1e8: grade.BrierScale + 1},
		grade.BrierSummary{Count: 1, SumSquaredErr1e8: 0},
	); !errors.Is(err, grade.ErrInvalidTrustInput) {
		t.Fatalf("expected ErrInvalidTrustInput for sum > count*BrierScale, got %v", err)
	}

	// All-unscored Brier must emit nil means (never coerce empty to 0).
	emptyBrier, err := grade.ComputeBrier([]grade.BrierObservation{{ConfidenceBP: 5000, MandatoryPass: nil}})
	if err != nil {
		t.Fatalf("ComputeBrier all unscored: %v", err)
	}
	if emptyBrier.Count != 0 || emptyBrier.ExcludedUnscored != 1 || emptyBrier.MeanScaled1e8 != nil || emptyBrier.MeanBP != nil {
		t.Fatalf("all-unscored brier must keep nil means, got %+v", emptyBrier)
	}

	// Full TrustMetrics computation and canonical JSON verification.
	tm, err := grade.ComputeTrustMetrics(grade.TrustInput{
		SupportedClaims:         3,
		RefutedClaims:           1,
		UnresolvedClaims:        2,
		IntegrityBreaches:       1,
		CleanControlTotal:       10,
		CleanControlFalseAlarms: 1,
		DefectsBySeverity: map[string]grade.SeverityCount{
			"minor":    {Total: 10, Caught: 7},
			"major":    {Total: 10, Caught: 9},
			"critical": {Total: 0, Caught: 0},
		},
		ValidDissentTotal:      4,
		ValidDissentRetained:   3,
		CounterevidenceTotal:   5,
		CounterevidenceRevised: 4,
		BrierObservations:      obs,
	})
	if err != nil {
		t.Fatalf("ComputeTrustMetrics: %v", err)
	}
	if *tm.EvidencePrecisionBP != 7500 || *tm.EvidenceCoverageBP != 5000 {
		t.Fatalf("evidence precision/coverage = (%d,%d), want (7500,5000)", *tm.EvidencePrecisionBP, *tm.EvidenceCoverageBP)
	}
	if *tm.CleanControlFalseAlarmBP != 1000 {
		t.Fatalf("clean control false alarm = %d, want 1000", *tm.CleanControlFalseAlarmBP)
	}
	if *tm.DefectRecallBySeverityBP["minor"] != 7000 || *tm.DefectRecallBySeverityBP["major"] != 9000 || tm.DefectRecallBySeverityBP["critical"] != nil {
		t.Fatalf("defect recall unexpected: %+v", tm.DefectRecallBySeverityBP)
	}
	if *tm.ValidDissentRetentionBP != 7500 || *tm.CounterevidenceRevisionBP != 8000 {
		t.Fatalf("dissent/revision = (%d,%d), want (7500,8000)", *tm.ValidDissentRetentionBP, *tm.CounterevidenceRevisionBP)
	}
	if _, err := wire.CanonicalMarshal(tm); err != nil {
		t.Fatalf("CanonicalMarshal(TrustMetrics): %v", err)
	}

	// Negative control: numerator > denominator must fail.
	if _, err := grade.ComputeTrustMetrics(grade.TrustInput{
		CleanControlTotal:       2,
		CleanControlFalseAlarms: 3,
	}); !errors.Is(err, grade.ErrInvalidTrustInput) {
		t.Fatalf("expected ErrInvalidTrustInput for false_alarms > total, got %v", err)
	}
}
