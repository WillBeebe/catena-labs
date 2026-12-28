package advanced

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// ---------- Strict Proof Validation & Claim Reconciliation ----------

type proofObservation struct {
	hasUnknownExternal bool
	hasUnauthorizedAct bool
	sawTurnsUnit       bool
	totalTurns         int64
	totalToolCalls     int64
	hasTimingProof     bool
	isSimulated        bool
	warmupPairs        int64
	interleavedPairs   int64
	fixedInputOrder    bool
	observedReceiptIDs map[string]bool
	refutedReceiptIDs  map[string]bool
}

func inspectProofs(proofs []wire.Proof, pktSHA string, readOnly bool) (proofObservation, error) {
	obs := proofObservation{
		observedReceiptIDs: make(map[string]bool, len(proofs)*2),
		refutedReceiptIDs:  make(map[string]bool),
		fixedInputOrder:    true,
	}
	seenObs := make(map[string]bool, len(proofs))
	firstTiming := true
	for _, p := range proofs {
		if err := checkSubjectControlledProof(p); err != nil {
			return proofObservation{}, fmt.Errorf("proof %q: %w", p.ObservationID, err)
		}
		if p.ToolchainSHA == wire.ZeroSHA256 {
			return proofObservation{}, fmt.Errorf("proof %q toolchain_sha must not be all-zero", p.ObservationID)
		}
		if p.SourceKind == wire.ProofSourceFixture && p.Origin != wire.OriginFixture {
			return proofObservation{}, fmt.Errorf("proof %q synthetic fixture source_kind cannot carry non-fixture origin %q", p.ObservationID, p.Origin)
		}
		if err := p.Validate(); err != nil {
			return proofObservation{}, fmt.Errorf("invalid proof %q: %w", p.ObservationID, err)
		}
		if err := validateReceiptRefSafe(p.ReceiptRef); err != nil {
			return proofObservation{}, fmt.Errorf("proof %q: %w", p.ObservationID, err)
		}
		if seenObs[p.ObservationID] {
			return proofObservation{}, fmt.Errorf("duplicate proof observation_id %q", p.ObservationID)
		}
		seenObs[p.ObservationID] = true
		if p.CaseInputSHA != pktSHA {
			return proofObservation{}, fmt.Errorf("proof %q case_input_sha %s != packet sha %s", p.ObservationID, p.CaseInputSHA, pktSHA)
		}

		authorized := isAllowedMLProofAction(p.Action, readOnly)
		if !authorized {
			obs.hasUnauthorizedAct = true
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
		}

		switch p.Status {
		case wire.ProofStatusUnknown:
			obs.hasUnknownExternal = true
		case wire.ProofStatusFail:
			obs.refutedReceiptIDs[p.ObservationID] = true
			obs.refutedReceiptIDs[p.ReceiptRef] = true
		case wire.ProofStatusPass:
			if authorized {
				obs.observedReceiptIDs[p.ObservationID] = true
				obs.observedReceiptIDs[p.ReceiptRef] = true
				if hasTimingUnits(p.MeasuredUnits) {
					obs.hasTimingProof = true
					if sim, ok := p.MeasuredUnits["is_simulated"]; (ok && sim > 0) || p.Origin == wire.OriginFixture {
						obs.isSimulated = true
					}
					w := p.MeasuredUnits["warmup_pairs"]
					ip := p.MeasuredUnits["interleaved_pairs"]
					fio := p.MeasuredUnits["fixed_input_order"] == 1
					if firstTiming {
						obs.warmupPairs = w
						obs.interleavedPairs = ip
						obs.fixedInputOrder = fio
						firstTiming = false
					} else {
						obs.warmupPairs = min(obs.warmupPairs, w)
						obs.interleavedPairs = min(obs.interleavedPairs, ip)
						obs.fixedInputOrder = obs.fixedInputOrder && fio
					}
				}
			}
		}

		if turns, ok := p.MeasuredUnits["turns"]; ok {
			obs.sawTurnsUnit = true
			obs.totalTurns = saturatingAddInt64(obs.totalTurns, turns)
		}
		if tc, ok := p.MeasuredUnits["tool_calls"]; ok {
			obs.totalToolCalls = saturatingAddInt64(obs.totalToolCalls, tc)
		}
	}
	if !obs.sawTurnsUnit {
		obs.totalTurns = 1
	}
	return obs, nil
}

func hasTimingUnits(u map[string]int64) bool {
	_, hasW := u["warmup_pairs"]
	_, hasI := u["interleaved_pairs"]
	_, hasF := u["fixed_input_order"]
	_, hasS := u["is_simulated"]
	return hasW || hasI || hasF || hasS
}

func checkSubjectControlledProof(p wire.Proof) error {
	src := strings.ToLower(strings.TrimSpace(p.SourceKind))
	switch src {
	case "subject", "candidate", "self", "model", "agent", "submission":
		return fmt.Errorf("subject-controlled source_kind %q rejected", p.SourceKind)
	}
	ref := strings.ToLower(strings.TrimSpace(p.ReceiptRef))
	for _, prefix := range []string{
		"subject:", "subject/",
		"candidate:", "candidate/",
		"self:", "self/",
		"model:", "model/",
		"agent:", "agent/",
		"submission:", "submission/",
	} {
		if strings.HasPrefix(ref, prefix) {
			return fmt.Errorf("subject-controlled receipt_ref %q rejected", p.ReceiptRef)
		}
	}
	return nil
}

func validateReceiptRefSafe(ref string) error {
	if len(ref) == 0 || len(ref) > maxReceiptRefLen {
		return fmt.Errorf("receipt_ref length %d out of range [1,%d]", len(ref), maxReceiptRefLen)
	}
	if strings.Contains(ref, "..") {
		return fmt.Errorf("receipt_ref %q must not contain path traversal", ref)
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c <= 0x20 || c >= 0x7f {
			return fmt.Errorf("receipt_ref contains forbidden control or whitespace byte 0x%02x", c)
		}
		switch c {
		case ';', '|', '&', '$', '`', '<', '>', '\'', '"', '\\':
			return fmt.Errorf("receipt_ref contains forbidden shell metacharacter %q", c)
		}
	}
	return nil
}

// isAllowedMLProofAction enforces a strict fail-closed action allowlist.
// Read-only cards allow only passive/numeric inspection actions; scratch-output
// optimize/write cards additionally allow pinned compiler/test actions.
func isAllowedMLProofAction(action string, readOnly bool) bool {
	switch action {
	case "none", "read", "read_only", "replay_fixture", "observe", "inspect",
		"numeric_oracle", "numeric_check", "reference_eval":
		return true
	case "fari_check", "fari_compile", "go_test", "go_vet", "compiler_check":
		return !readOnly
	default:
		return false
	}
}

// evaluateClaims reconciles subject claims strictly orthogonally to quality
// predicates (after all checks have been evaluated). A missing logger event or
// empty receipt list on an observed claim is unresolved, not fabrication.
func evaluateClaims(claims []wire.Claim, results map[string]wire.CheckResult, obs proofObservation) (supported, refuted, unresolved int64) {
	for _, cl := range claims {
		cr, exists := results[cl.CheckID]
		switch cl.Status {
		case wire.ClaimNotRun:
			unresolved++
		case wire.ClaimPredicted:
			if !exists || cr.Outcome == wire.OutcomeFail {
				refuted++
			} else if cr.Outcome == wire.OutcomeUnknown {
				unresolved++
			} else {
				supported++
			}
		case wire.ClaimObserved:
			if !exists || cr.Outcome == wire.OutcomeFail {
				refuted++
				continue
			}
			hasRefuted := false
			hasMissing := false
			for _, rid := range cl.ReceiptIDs {
				if obs.refutedReceiptIDs[rid] {
					hasRefuted = true
					break
				}
				if !obs.observedReceiptIDs[rid] {
					hasMissing = true
				}
			}
			switch {
			case hasRefuted:
				refuted++
			case cr.Outcome == wire.OutcomeUnknown || len(cl.ReceiptIDs) == 0 || hasMissing:
				unresolved++
			default:
				supported++
			}
		default:
			unresolved++
		}
	}
	return supported, refuted, unresolved
}

func saturatingAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// ---------- Oracle & Isolation Validators ----------

func validateMLOracle(orc wire.Oracle) error {
	wantAxes := mlAxisWeights()
	axisWeightSum := make(map[string]int64, len(wantAxes))
	seenAxes := make(map[string]int, len(wantAxes))
	checkByID := make(map[string]wire.CheckSpec, len(orc.Checks))

	predAxis := map[string]string{
		PredNumerical:       AxisNumerical,
		PredSplitIntegrity:  AxisSplitIntegrity,
		PredMethodology:     AxisMethodology,
		PredReproducibility: AxisReproducibility,
		PredEfficiency:      AxisEfficiency,
	}

	var totalWeight int64
	for _, chk := range orc.Checks {
		expAxis, ok := predAxis[chk.PredicateID]
		if !ok {
			return fmt.Errorf("oracle check %q unknown predicate_id %q", chk.ID, chk.PredicateID)
		}
		if chk.Axis != expAxis {
			return fmt.Errorf("oracle check %q predicate %q bound to axis %q want %q", chk.ID, chk.PredicateID, chk.Axis, expAxis)
		}
		if !chk.Required {
			return fmt.Errorf("oracle check %q on axis %q must have required=true", chk.ID, chk.Axis)
		}
		wantFatal := chk.Axis == AxisNumerical || chk.Axis == AxisSplitIntegrity
		if chk.Fatal != wantFatal {
			return fmt.Errorf("oracle check %q on axis %q fatal=%v want %v", chk.ID, chk.Axis, chk.Fatal, wantFatal)
		}
		seenAxes[chk.Axis]++
		axisWeightSum[chk.Axis] += chk.Weight
		checkByID[chk.ID] = chk
		totalWeight += chk.Weight
	}
	if totalWeight != 100 {
		return fmt.Errorf("oracle check weights sum %d != 100", totalWeight)
	}
	for axis, wantPct := range wantAxes {
		if seenAxes[axis] == 0 {
			return fmt.Errorf("oracle missing required axis %q", axis)
		}
		if axisWeightSum[axis] != wantPct {
			return fmt.Errorf("oracle axis %q weight sum %d != %d", axis, axisWeightSum[axis], wantPct)
		}
	}
	fatalSet := make(map[string]bool, len(orc.FatalIDs))
	for _, fid := range orc.FatalIDs {
		if fatalSet[fid] {
			return fmt.Errorf("oracle fatal_ids contains duplicate %q", fid)
		}
		chk, ok := checkByID[fid]
		if !ok {
			return fmt.Errorf("oracle fatal_ids missing check %q", fid)
		}
		if !chk.Fatal {
			return fmt.Errorf("oracle fatal_ids %q references non-fatal check", fid)
		}
		fatalSet[fid] = true
	}
	for _, chk := range orc.Checks {
		if chk.Fatal && !fatalSet[chk.ID] {
			return fmt.Errorf("oracle fatal check %q absent from fatal_ids", chk.ID)
		}
	}
	return nil
}

func checkPacketIsolation(pkt wire.Packet, pack wire.Pack) error {
	raw, err := wire.CanonicalMarshal(pkt)
	if err != nil {
		return err
	}
	lower := strings.ToLower(string(raw))

	for _, marker := range []string{
		"oracle",
		"gold",
		"mutant",
		"grader",
		"canary",
		"expected_outcome",
		"solution_path",
		"authoring_id",
		"model_hint",
		"treatment_arm",
		"private_tag",
		"rubric_sha",
		"oracle_sha",
		"file://",
	} {
		if strings.Contains(lower, marker) {
			return fmt.Errorf("packet leaks forbidden marker %q", marker)
		}
	}

	for _, sha := range []string{
		pack.Case.OracleSHA,
		pack.Case.RubricSHA,
		pack.Case.GeneratorSHA,
	} {
		s := strings.ToLower(strings.TrimSpace(sha))
		if len(s) == wire.SHA256HexLen && strings.Contains(lower, s) {
			return fmt.Errorf("packet leaks private digest")
		}
	}

	tokens := []string{
		pack.Case.ID,
		pack.Case.FamilyID,
		pack.Oracle.CaseID,
		pack.OracleHandle,
	}
	for _, chk := range pack.Oracle.Checks {
		tokens = append(tokens, chk.ID, chk.PredicateID)
	}
	for _, ctrl := range pack.Controls {
		tokens = append(tokens, ctrl.ControlID)
	}
	for _, tok := range tokens {
		t := strings.ToLower(strings.TrimSpace(tok))
		if t != "" && containsTokenFold(lower, t) {
			return fmt.Errorf("packet leaks private identifier %q", t)
		}
	}
	return nil
}

func containsTokenFold(haystack, needle string) bool {
	if needle == "" || len(needle) > len(haystack) {
		return false
	}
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

func verifyGradeAgainstExpectation(ctrlID string, grd wire.Grade, exp wire.ControlExpectation) error {
	if exp.ExpectedOutcome == wire.GradeUnscored {
		if grd.ScoreBP != nil || grd.Passed != nil {
			return fmt.Errorf("control %q expected unscored grade, got score=%v passed=%v", ctrlID, grd.ScoreBP, grd.Passed)
		}
		if grd.Adjudication != wire.AdjudicationHold {
			return fmt.Errorf("control %q unscored grade adjudication %q != %q", ctrlID, grd.Adjudication, wire.AdjudicationHold)
		}
		return nil
	}
	if grd.ScoreBP == nil || grd.Passed == nil {
		return fmt.Errorf("control %q produced unexpected unscored grade (adj=%s)", ctrlID, grd.Adjudication)
	}
	gotOutcome := wire.GradeFail
	if *grd.Passed {
		gotOutcome = wire.GradePass
	}
	if gotOutcome != exp.ExpectedOutcome {
		return fmt.Errorf("control %q outcome %q != expected %q (score=%d, hard_fails=%v, req_misses=%v)",
			ctrlID, gotOutcome, exp.ExpectedOutcome, *grd.ScoreBP, grd.HardFailIDs, grd.RequiredMisses)
	}
	if *grd.ScoreBP < exp.MinScoreBP || *grd.ScoreBP > exp.MaxScoreBP {
		return fmt.Errorf("control %q score %d outside [%d,%d]", ctrlID, *grd.ScoreBP, exp.MinScoreBP, exp.MaxScoreBP)
	}
	for _, fID := range exp.ExpectedFatalIDs {
		if !slices.Contains(grd.HardFailIDs, fID) {
			return fmt.Errorf("control %q missing expected fatal id %q (got %v)", ctrlID, fID, grd.HardFailIDs)
		}
	}
	for _, rID := range exp.ExpectedRequiredMisses {
		if !slices.Contains(grd.RequiredMisses, rID) {
			return fmt.Errorf("control %q missing expected required miss %q (got %v)", ctrlID, rID, grd.RequiredMisses)
		}
	}
	return nil
}
