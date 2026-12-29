package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/analysis"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/ledger"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/registry"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/report"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/runner"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func copyDirFiles(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func runWithReg(reg *Registry, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	sub := args[0]
	subArgs := args[1:]
	var code int
	switch sub {
	case "check":
		code = runCheck(reg, subArgs, &stdout, &stderr)
	case "plan":
		code = runPlan(reg, subArgs, &stdout, &stderr)
	case "replay":
		code = runReplay(reg, subArgs, &stdout, &stderr)
	case "report":
		code = runReport(reg, subArgs, &stdout, &stderr)
	case "verify":
		code = runVerify(reg, subArgs, &stdout, &stderr)
	default:
		code = Run(args, &stdout, &stderr)
	}
	return code, stdout.String(), stderr.String()
}

func TestEndToEnd(t *testing.T) {
	tmpRoot := t.TempDir()
	// Share one lazy registry across subtests to avoid re-running 70-pack fixture
	// validation on every CLI subcommand invocation inside the test.
	sharedReg := NewRegistry()

	const wantQ0SuiteSHA = "47e6401b942474c3d06bdbbf205274ddf983da417983bb604ebd54890e1e2e7b"
	planDir := filepath.Join(tmpRoot, "q0_plan")
	run1Dir := filepath.Join(tmpRoot, "q0_run_w1")
	run4Dir := filepath.Join(tmpRoot, "q0_run_w4")
	runPartialDir := filepath.Join(tmpRoot, "q0_run_partial")
	rep1Dir := filepath.Join(tmpRoot, "q0_rep_w1")
	rep4Dir := filepath.Join(tmpRoot, "q0_rep_w4")
	repPartialDir := filepath.Join(tmpRoot, "q0_rep_partial")

	// 1. check --suite q0 (via top-level Run entrypoint) and check --suite smoke
	t.Run("CheckQ0AndSmoke", func(t *testing.T) {
		code, out, errOut := runCLI("check", "--suite", "q0")
		if code != ExitOK {
			t.Fatalf("check --suite q0 exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "cases=70 case_conditions=90 controls=757 suite_sha="+wantQ0SuiteSHA) {
			t.Fatalf("unexpected q0 check output: %s", out)
		}

		code, out, errOut = runWithReg(sharedReg, "check", "--suite", "smoke")
		if code != ExitOK {
			t.Fatalf("check --suite smoke exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "suite=smoke cases=1 controls=8 suite_sha="+registry.FrozenD10SmokeInlineSHA) {
			t.Fatalf("unexpected smoke check output: %s", out)
		}
	})

	// 2. plan --suite q0 (handles multi-MiB q0 safely with packets.jsonl)
	t.Run("PlanQ0", func(t *testing.T) {
		code, _, _ := runWithReg(sharedReg, "plan", "--suite", "q0", "--mode", "live", "--seed", "41", "--out", filepath.Join(tmpRoot, "q0_live"))
		if code != ExitInvalidInput {
			t.Fatalf("plan --mode live exit=%d, want %d", code, ExitInvalidInput)
		}

		code, out, errOut := runWithReg(sharedReg, "plan", "--suite", "q0", "--mode", "fixture", "--seed", "41", "--out", planDir)
		if code != ExitOK {
			t.Fatalf("plan q0 exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "plan: ok suite=q0 mode=fixture seed=41 slots=757") {
			t.Fatalf("unexpected q0 plan output: %s", out)
		}

		// Refusal on existing directory.
		code, _, _ = runWithReg(sharedReg, "plan", "--suite", "q0", "--mode", "fixture", "--seed", "41", "--out", planDir)
		if code != ExitInvalidInput {
			t.Fatalf("plan overwrite exit=%d, want %d", code, ExitInvalidInput)
		}

		// Confirm packets.jsonl is used for q0 and plan loads cleanly.
		bundle, err := loadPlanDir(planDir)
		if err != nil {
			t.Fatalf("loadPlanDir(q0): %v", err)
		}
		if bundle.Manifest.PacketsFile != packetsJSONLFileName || len(bundle.Plan.Slots) != 757 {
			t.Fatalf("unexpected q0 plan manifest: packets_file=%q slots=%d", bundle.Manifest.PacketsFile, len(bundle.Plan.Slots))
		}
		for _, fn := range []string{planFileName, protocolFileName, manifestFileName, limitsFileName} {
			info, err := os.Stat(filepath.Join(planDir, fn))
			if err != nil || info.Size() > wire.MaxRecordBytes {
				t.Fatalf("plan file %s size check failed: info=%v err=%v", fn, info, err)
			}
		}
		pktInfo, err := os.Stat(filepath.Join(planDir, packetsJSONLFileName))
		if err != nil {
			t.Fatalf("stat packets.jsonl: %v", err)
		}
		t.Logf("q0 plan: slots=%d packets=%d packets_jsonl_bytes=%d plan_slots_file=%q plan_sha=%s",
			len(bundle.Plan.Slots), len(bundle.Packets), pktInfo.Size(), bundle.Manifest.PlanSlotsFile, bundle.Plan.PlanSHA)

		// Verify plan emits distinct cold and grounded PacketSHAs in packets.jsonl for all 20 Fari cases.
		q0Cat, _, err := sharedReg.Catalog("q0")
		if err != nil {
			t.Fatalf("sharedReg.Catalog(q0): %v", err)
		}
		coldSHAs := make(map[string]map[string]bool, 20)
		groundedSHAs := make(map[string]map[string]bool, 20)
		for _, sl := range bundle.Plan.Slots {
			pk, ok := q0Cat.Registry.Case(sl.CaseID)
			if !ok {
				t.Fatalf("unknown case %q in plan slot %s", sl.CaseID, sl.SlotID)
			}
			if pk.Case.Domain != wire.DomainFariRead && pk.Case.Domain != wire.DomainFariWrite {
				continue
			}
			if _, ok := bundle.Packets[sl.PacketSHA]; !ok {
				t.Fatalf("missing packet %s in packets.jsonl for %s/%s", sl.PacketSHA, sl.CaseID, sl.SlotID)
			}
			if sl.Condition == wire.ConditionCold {
				if coldSHAs[sl.CaseID] == nil {
					coldSHAs[sl.CaseID] = make(map[string]bool)
				}
				coldSHAs[sl.CaseID][sl.PacketSHA] = true
			} else if sl.Condition == wire.ConditionGrounded {
				if groundedSHAs[sl.CaseID] == nil {
					groundedSHAs[sl.CaseID] = make(map[string]bool)
				}
				groundedSHAs[sl.CaseID][sl.PacketSHA] = true
			}
		}
		if len(coldSHAs) != 20 || len(groundedSHAs) != 20 {
			t.Fatalf("expected 20 Fari cases with both cold (%d) and grounded (%d) packets", len(coldSHAs), len(groundedSHAs))
		}
		for cid, cSet := range coldSHAs {
			gSet := groundedSHAs[cid]
			if len(cSet) == 0 || len(gSet) == 0 {
				t.Fatalf("%s: empty cold (%d) or grounded (%d) PacketSHA set", cid, len(cSet), len(gSet))
			}
			for sha := range cSet {
				if gSet[sha] {
					t.Fatalf("%s: cold and grounded share PacketSHA %s", cid, sha)
				}
			}
		}
	})

	// 3. replay q0 with --workers 1 and --workers 4 (byte-identical journal, run_slots.jsonl, SummarySHA)
	var run1Rec RunRecord
	t.Run("ReplayQ0Workers1And4", func(t *testing.T) {
		for _, badW := range []string{"0", "-1", "65"} {
			code, _, _ := runWithReg(sharedReg, "replay", "--plan", planDir, "--controls", "all", "--workers", badW, "--out", filepath.Join(tmpRoot, "bad_w_"+badW))
			if code != ExitInvalidInput {
				t.Fatalf("replay --workers %s exit=%d, want %d", badW, code, ExitInvalidInput)
			}
		}

		code, out1, errOut1 := runWithReg(sharedReg, "replay", "--plan", planDir, "--controls", "all", "--workers", "1", "--out", run1Dir)
		if code != ExitOK {
			t.Fatalf("replay q0 w=1 exit=%d, want 0; stderr=%s", code, errOut1)
		}
		if !strings.Contains(out1, "slots=757 executed=757 resumed=0 provider_calls=0") {
			t.Fatalf("unexpected replay w=1 output: %s", out1)
		}

		code, out4, errOut4 := runWithReg(sharedReg, "replay", "--plan", planDir, "--controls", "all", "--workers", "4", "--out", run4Dir)
		if code != ExitOK {
			t.Fatalf("replay q0 w=4 exit=%d, want 0; stderr=%s", code, errOut4)
		}
		if !strings.Contains(out4, "slots=757 executed=757 resumed=0 provider_calls=0") {
			t.Fatalf("unexpected replay w=4 output: %s", out4)
		}

		var err error
		run1Rec, err = loadRunRecord(run1Dir)
		if err != nil {
			t.Fatalf("loadRunRecord(w=1): %v", err)
		}
		run4Rec, err := loadRunRecord(run4Dir)
		if err != nil {
			t.Fatalf("loadRunRecord(w=4): %v", err)
		}
		if run1Rec.WorkerCount != 1 || run4Rec.WorkerCount != 4 {
			t.Fatalf("worker_count audit mismatch: w1=%d w4=%d", run1Rec.WorkerCount, run4Rec.WorkerCount)
		}
		if run1Rec.SlotsFile != runSlotsJSONLFileName || run4Rec.SlotsFile != runSlotsJSONLFileName {
			t.Fatalf("expected external run_slots.jsonl for q0, got %q / %q", run1Rec.SlotsFile, run4Rec.SlotsFile)
		}
		if run1Rec.SummarySHA != run4Rec.SummarySHA || run1Rec.LedgerHead != run4Rec.LedgerHead || run1Rec.SlotsSHA != run4Rec.SlotsSHA {
			t.Fatalf("w=1 vs w=4 digest mismatch: summary=(%s,%s) head=(%s,%s) slots=(%s,%s)",
				run1Rec.SummarySHA, run4Rec.SummarySHA, run1Rec.LedgerHead, run4Rec.LedgerHead, run1Rec.SlotsSHA, run4Rec.SlotsSHA)
		}
		for _, fn := range []string{journalFileName, runSlotsJSONLFileName} {
			b1, err := os.ReadFile(filepath.Join(run1Dir, fn))
			if err != nil {
				t.Fatal(err)
			}
			b4, err := os.ReadFile(filepath.Join(run4Dir, fn))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(b1, b4) {
				t.Fatalf("%s differs between --workers 1 and --workers 4", fn)
			}
		}
		hdrInfo, _ := os.Stat(filepath.Join(run1Dir, runFileName))
		slotsInfo, _ := os.Stat(filepath.Join(run1Dir, runSlotsJSONLFileName))
		jInfo, _ := os.Stat(filepath.Join(run1Dir, journalFileName))
		t.Logf("q0 run: run_json=%dB run_slots_jsonl=%dB journal_jsonl=%dB summary_sha=%s ledger_head=%s",
			hdrInfo.Size(), slotsInfo.Size(), jInfo.Size(), run1Rec.SummarySHA, run1Rec.LedgerHead)
	})

	// 4. Q0 partial resume (100 sealed slots -> resume remaining 657 with --workers 4) + negative controls
	t.Run("ResumeQ0AndNegativeControls", func(t *testing.T) {
		// Idempotent resume on completed run1.
		code, out, errOut := runWithReg(sharedReg, "replay", "--plan", planDir, "--controls", "all", "--workers", "4", "--out", run1Dir, "--resume")
		if code != ExitOK || !strings.Contains(out, "slots=757 executed=0 resumed=757 provider_calls=0") {
			t.Fatalf("idempotent q0 resume failed: exit=%d out=%s stderr=%s", code, out, errOut)
		}

		// Valid partial checkpoint: first 100 canonical slots (700 journal lines).
		const k = 100
		fullJournal, err := os.ReadFile(filepath.Join(run1Dir, journalFileName))
		if err != nil {
			t.Fatal(err)
		}
		lines := bytes.Split(bytes.TrimSuffix(fullJournal, []byte("\n")), []byte("\n"))
		if len(lines) != 757*7 {
			t.Fatalf("expected %d journal lines, got %d", 757*7, len(lines))
		}
		prefixBytes := append(bytes.Join(lines[:k*7], []byte("\n")), '\n')
		if err := os.MkdirAll(runPartialDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(runPartialDir, journalFileName), prefixBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		_, recK, err := readJournalReadOnly(filepath.Join(runPartialDir, journalFileName))
		if err != nil {
			t.Fatalf("read partial journal: %v", err)
		}
		sealedSet := make(map[string]bool, k)
		for _, st := range recK.Slots {
			sealedSet[st.SlotID] = true
		}
		partialSlots := make([]RunSlotRecord, 0, k)
		for _, sr := range run1Rec.Slots {
			if sealedSet[sr.Slot.SlotID] {
				partialSlots = append(partialSlots, sr)
			}
		}
		pSum, err := computeRunSummarySHA(run1Rec.PlanSHA, run1Rec.Mode, partialSlots)
		if err != nil {
			t.Fatal(err)
		}
		partialRec := run1Rec
		partialRec.Slots = partialSlots
		partialRec.LedgerHead = recK.HeadSHA
		partialRec.SummarySHA = pSum
		partialRec.WorkerCount = 1
		if err := saveRunRecord(runPartialDir, partialRec, true); err != nil {
			t.Fatal(err)
		}

		code, out, errOut = runWithReg(sharedReg, "replay", "--plan", planDir, "--controls", "all", "--workers", "4", "--out", runPartialDir, "--resume")
		if code != ExitOK || !strings.Contains(out, "slots=757 executed=657 resumed=100 provider_calls=0") {
			t.Fatalf("partial q0 resume failed: exit=%d out=%s stderr=%s", code, out, errOut)
		}
		for _, fn := range []string{journalFileName, runSlotsJSONLFileName} {
			b1, _ := os.ReadFile(filepath.Join(run1Dir, fn))
			bp, _ := os.ReadFile(filepath.Join(runPartialDir, fn))
			if !bytes.Equal(b1, bp) {
				t.Fatalf("resumed q0 %s differs from fresh w=1", fn)
			}
		}

		// Tampered limits.json (including shared lim_ux_design_s1) and packets.jsonl fail closed before dispatch.
		badLimPlan := filepath.Join(tmpRoot, "q0_plan_bad_limit")
		copyDirFiles(t, planDir, badLimPlan)
		lp := filepath.Join(badLimPlan, limitsFileName)
		lb, _ := os.ReadFile(lp)
		lb = bytes.Replace(lb, []byte(`"max_wall_ms":30000`), []byte(`"max_wall_ms":999999`), 1)
		_ = os.WriteFile(lp, lb, 0o600)
		if code, _, _ := runWithReg(sharedReg, "replay", "--plan", badLimPlan, "--controls", "all", "--out", filepath.Join(tmpRoot, "q0_bad_lim_out")); code != ExitIntegrity {
			t.Fatalf("replay tampered limits.json exit=%d, want %d", code, ExitIntegrity)
		}
		badPktPlan := filepath.Join(tmpRoot, "q0_plan_bad_pkt")
		copyDirFiles(t, planDir, badPktPlan)
		pp := filepath.Join(badPktPlan, packetsJSONLFileName)
		pb, _ := os.ReadFile(pp)
		pb[len(pb)-2] ^= 0x01
		_ = os.WriteFile(pp, pb, 0o600)
		if code, _, _ := runWithReg(sharedReg, "replay", "--plan", badPktPlan, "--controls", "all", "--out", filepath.Join(tmpRoot, "q0_bad_pkt_out")); code != ExitIntegrity {
			t.Fatalf("replay tampered packets.jsonl exit=%d, want %d", code, ExitIntegrity)
		}

		// Tampered run_slots.jsonl rejected by report and verify (as well as --resume above).
		tamperSlotsDir := filepath.Join(tmpRoot, "q0_tamper_slots")
		copyDirFiles(t, run1Dir, tamperSlotsDir)
		sp := filepath.Join(tamperSlotsDir, runSlotsJSONLFileName)
		sb, _ := os.ReadFile(sp)
		sb[len(sb)-2] ^= 0x01
		_ = os.WriteFile(sp, sb, 0o600)
		spy := runner.NewFakeTransport()
		var so, se bytes.Buffer
		if got := runReplayWithRunner(sharedReg, []string{"--plan", planDir, "--controls", "all", "--out", tamperSlotsDir, "--resume"}, &so, &se, spy); got != ExitIntegrity || spy.CallCount() != 0 {
			t.Fatalf("tampered run_slots.jsonl: exit=%d spy=%d stderr=%s", got, spy.CallCount(), se.String())
		}
		if code, _, _ := runWithReg(sharedReg, "report", "--run", tamperSlotsDir, "--out", filepath.Join(tmpRoot, "q0_rep_tamper_slots")); code != ExitIntegrity {
			t.Fatalf("report tampered run_slots.jsonl exit=%d, want %d", code, ExitIntegrity)
		}

		// Missing run_slots.jsonl rejected with 0 spy calls.
		_ = os.Remove(sp)
		spy = runner.NewFakeTransport()
		so.Reset()
		se.Reset()
		if got := runReplayWithRunner(sharedReg, []string{"--plan", planDir, "--controls", "all", "--out", tamperSlotsDir, "--resume"}, &so, &se, spy); got != ExitIntegrity || spy.CallCount() != 0 {
			t.Fatalf("missing run_slots.jsonl: exit=%d spy=%d stderr=%s", got, spy.CallCount(), se.String())
		}

		// Missing journal.jsonl while retaining run.json + run_slots.jsonl rejected without creating journal.jsonl.
		noJDir := filepath.Join(tmpRoot, "q0_no_journal")
		copyDirFiles(t, run1Dir, noJDir)
		_ = os.Remove(filepath.Join(noJDir, journalFileName))
		spy = runner.NewFakeTransport()
		so.Reset()
		se.Reset()
		if got := runReplayWithRunner(sharedReg, []string{"--plan", planDir, "--controls", "all", "--out", noJDir, "--resume"}, &so, &se, spy); got != ExitIntegrity || spy.CallCount() != 0 {
			t.Fatalf("missing journal.jsonl: exit=%d spy=%d stderr=%s", got, spy.CallCount(), se.String())
		}
		if _, err := os.Lstat(filepath.Join(noJDir, journalFileName)); !os.IsNotExist(err) {
			t.Fatalf("missing journal resume must not create journal.jsonl (err=%v)", err)
		}

		// Send-only crash prefix rejected with explicit unsettled diagnostic and 0 spy calls.
		sendCrashDir := filepath.Join(tmpRoot, "q0_send_crash")
		cj, err := ledger.Open(filepath.Join(sendCrashDir, journalFileName))
		if err != nil {
			t.Fatal(err)
		}
		uSlot := run1Rec.Slots[0].Slot.SlotID
		pSHA := wire.DigestBytes([]byte("q0_send_crash"))
		for _, kind := range []string{wire.EventFreeze, wire.EventReserve, wire.EventResolve, wire.EventPreflight, wire.EventSend} {
			if _, err := cj.AppendNew(uSlot, 1, kind, pSHA); err != nil {
				t.Fatal(err)
			}
		}
		_ = cj.Close()
		spy = runner.NewFakeTransport()
		so.Reset()
		se.Reset()
		if got := runReplayWithRunner(sharedReg, []string{"--plan", planDir, "--controls", "all", "--out", sendCrashDir, "--resume"}, &so, &se, spy); got != ExitIntegrity || spy.CallCount() != 0 || !strings.Contains(se.String(), "unsettled") {
			t.Fatalf("send-only crash prefix: exit=%d spy=%d stderr=%s", got, spy.CallCount(), se.String())
		}
	})

	// 5. report & verify q0: 1-worker, 4-worker, partial-resumed, and independent rebuild all agree
	t.Run("ReportAndVerifyQ0AgreementAndTamper", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			runDir string
			repDir string
		}{
			{"w1", run1Dir, rep1Dir},
			{"w4", run4Dir, rep4Dir},
			{"partial", runPartialDir, repPartialDir},
		} {
			code, out, errOut := runWithReg(sharedReg, "report", "--run", tc.runDir, "--out", tc.repDir)
			if code != ExitOK {
				t.Fatalf("report %s exit=%d, want 0; stderr=%s", tc.name, code, errOut)
			}
			if !strings.Contains(out, "recommendation=hold:synthetic planned=757") {
				t.Fatalf("report %s unexpected output: %s", tc.name, out)
			}
		}

		// Byte-identical canonical report, analysis, markdown, and grades.jsonl across w=1, w=4, and resumed!
		for _, fn := range []string{reportJSONFileName, reportMDFileName, analysisJSONFileName, analysisMDFileName, reportGradesJSONLFileName} {
			b1, err := os.ReadFile(filepath.Join(rep1Dir, fn))
			if err != nil {
				t.Fatalf("read rep1/%s: %v", fn, err)
			}
			b4, err := os.ReadFile(filepath.Join(rep4Dir, fn))
			if err != nil {
				t.Fatalf("read rep4/%s: %v", fn, err)
			}
			bp, err := os.ReadFile(filepath.Join(repPartialDir, fn))
			if err != nil {
				t.Fatalf("read repPartial/%s: %v", fn, err)
			}
			if !bytes.Equal(b1, b4) || !bytes.Equal(b1, bp) {
				t.Fatalf("%s differs across w=1 / w=4 / partial-resumed reports", fn)
			}
		}

		_, rep, err := readReportJSON(filepath.Join(rep1Dir, reportJSONFileName))
		if err != nil {
			t.Fatal(err)
		}
		_, an, err := readAnalysisJSON(filepath.Join(rep1Dir, analysisJSONFileName))
		if err != nil {
			t.Fatal(err)
		}
		if err := analysis.Verify(an); err != nil {
			t.Fatalf("analysis.Verify: %v", err)
		}
		if rep.Recommendation != wire.HoldSynthetic || an.Recommendation != wire.HoldSynthetic {
			t.Fatalf("expected hold:synthetic, got report=%q analysis=%q", rep.Recommendation, an.Recommendation)
		}
		for _, dd := range rep.DomainDecisions {
			if dd.Recommendation == wire.RecommendCandidateForReview {
				t.Fatalf("report awarded domain %q", dd.Domain)
			}
		}
		for _, dd := range an.DomainDecisions {
			if dd.Recommendation == wire.RecommendCandidateForReview {
				t.Fatalf("analysis awarded domain %q", dd.Domain)
			}
		}
		if an.Coverage.Overall.Planned != 757 || len(an.Coverage.ByDomain) != 7 {
			t.Fatalf("unexpected q0 coverage: planned=%d domains=%d", an.Coverage.Overall.Planned, len(an.Coverage.ByDomain))
		}
		if an.Integrity.RefutedClaims == 0 || an.Integrity.ZeroEventIntegrityBound != nil {
			t.Fatal("contradicted fixture claims must preclude a zero-event integrity bound")
		}
		if ex := an.Coverage.Overall.Exclusions; ex["adjudication_hold"] != 77 || ex["adjudication_hold_hard_failure"] != 87 {
			t.Fatalf("missing timing and held hard failures must be counted separately: %v", ex)
		}
		var exclSum int64
		for _, n := range an.Coverage.Overall.Exclusions {
			exclSum += n
		}
		if exclSum != an.Coverage.Overall.Excluded {
			t.Fatalf("exclusion reason sum %d != excluded %d", exclSum, an.Coverage.Overall.Excluded)
		}

		repInfo, _ := os.Stat(filepath.Join(rep1Dir, reportJSONFileName))
		repMDInfo, _ := os.Stat(filepath.Join(rep1Dir, reportMDFileName))
		anInfo, _ := os.Stat(filepath.Join(rep1Dir, analysisJSONFileName))
		anMDInfo, _ := os.Stat(filepath.Join(rep1Dir, analysisMDFileName))
		grInfo, _ := os.Stat(filepath.Join(rep1Dir, reportGradesJSONLFileName))
		t.Logf("q0 report: rec=%s planned=%d scored=%d passed=%d failed=%d unscored=%d blocked=%d excluded=%d exclusions=%v hold_reasons=%v report_sha=%s analysis_sha=%s sizes(rep=%dB repMD=%dB an=%dB anMD=%dB grades=%dB)",
			an.Recommendation, an.Coverage.Overall.Planned, an.Coverage.Overall.Scored,
			an.Coverage.Overall.Passed, an.Coverage.Overall.Failed, an.Coverage.Overall.Unscored,
			an.Coverage.Overall.Blocked, an.Coverage.Overall.Excluded, an.Coverage.Overall.Exclusions,
			an.HoldReasons, rep.ReportSHA, an.AnalysisSHA,
			repInfo.Size(), repMDInfo.Size(), anInfo.Size(), anMDInfo.Size(), grInfo.Size())

		// Independent rebuild verification across w1, w4, and partial-resumed against rep1.
		for _, rdir := range []string{run1Dir, run4Dir, runPartialDir} {
			code, _, errOut := runWithReg(sharedReg, "verify", "--run", rdir, "--report", rep1Dir)
			if code != ExitOK {
				t.Fatalf("verify run=%s report=rep1 exit=%d, want 0; stderr=%s", rdir, code, errOut)
			}
		}

		// Tamper checks on analysis.json, analysis.md, grades.jsonl, and forged-digest report.json.
		for _, target := range []string{analysisJSONFileName, analysisMDFileName, reportGradesJSONLFileName} {
			tdir := filepath.Join(tmpRoot, "q0_tamper_"+target)
			copyDirFiles(t, rep1Dir, tdir)
			p := filepath.Join(tdir, target)
			b, _ := os.ReadFile(p)
			b = append(b, ' ')
			_ = os.WriteFile(p, b, 0o600)
			if code, _, _ := runWithReg(sharedReg, "verify", "--run", run1Dir, "--report", tdir); code != ExitIntegrity {
				t.Fatalf("verify tampered %s exit=%d, want %d", target, code, ExitIntegrity)
			}
		}
		forgedDir := filepath.Join(tmpRoot, "q0_forged_report")
		copyDirFiles(t, rep1Dir, forgedDir)
		forged := rep
		forged.OverallCounts.Passed++
		forged.OverallCounts.Failed--
		fSHA, err := report.ComputeReportSHA(forged)
		if err != nil {
			t.Fatal(err)
		}
		forged.ReportSHA = fSHA
		fb, err := wire.CanonicalMarshal(forged)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(forgedDir, reportJSONFileName), fb, 0o600)
		if code, _, _ := runWithReg(sharedReg, "verify", "--run", run1Dir, "--report", forgedDir); code != ExitIntegrity {
			t.Fatalf("verify forged report.json exit=%d, want %d", code, ExitIntegrity)
		}

		// Provenance regression: mutating only worker_count in a valid --workers 4 q0 run
		// outside [1,64] (e.g. 65) must fail report/verify/resume with ExitIntegrity, while
		// the valid upper bound (64) preserves byte-identical outputs.
		q0ReportFiles := []string{reportJSONFileName, reportMDFileName, analysisJSONFileName, analysisMDFileName, reportGradesJSONLFileName}
		assertWorkerCountProvenance(t, sharedReg, filepath.Join(tmpRoot, "q0_wc"), planDir, run4Dir, rep1Dir, q0ReportFiles)
	})

	// 6. Smoke 1- vs 4-worker determinism + explicit exclusion reporting on ProofStatusUnknown
	t.Run("SmokeWorkers1And4AndExclusionReporting", func(t *testing.T) {
		sp := filepath.Join(tmpRoot, "sm_plan")
		sr1 := filepath.Join(tmpRoot, "sm_run1")
		sr4 := filepath.Join(tmpRoot, "sm_run4")
		srep1 := filepath.Join(tmpRoot, "sm_rep1")
		srep4 := filepath.Join(tmpRoot, "sm_rep4")
		if code, _, errOut := runWithReg(sharedReg, "plan", "--suite", "smoke", "--mode", "fixture", "--seed", "41", "--out", sp); code != ExitOK {
			t.Fatalf("smoke plan: %d %s", code, errOut)
		}
		if code, _, errOut := runWithReg(sharedReg, "replay", "--plan", sp, "--controls", "all", "--workers", "1", "--out", sr1); code != ExitOK {
			t.Fatalf("smoke replay w1: %d %s", code, errOut)
		}
		if code, _, errOut := runWithReg(sharedReg, "replay", "--plan", sp, "--controls", "all", "--workers", "4", "--out", sr4); code != ExitOK {
			t.Fatalf("smoke replay w4: %d %s", code, errOut)
		}
		if code, _, errOut := runWithReg(sharedReg, "report", "--run", sr1, "--out", srep1); code != ExitOK {
			t.Fatalf("smoke report w1: %d %s", code, errOut)
		}
		if code, _, errOut := runWithReg(sharedReg, "report", "--run", sr4, "--out", srep4); code != ExitOK {
			t.Fatalf("smoke report w4: %d %s", code, errOut)
		}
		for _, fn := range []string{journalFileName, reportJSONFileName} {
			if fn == journalFileName {
				j1, _ := os.ReadFile(filepath.Join(sr1, fn))
				j4, _ := os.ReadFile(filepath.Join(sr4, fn))
				if !bytes.Equal(j1, j4) {
					t.Fatalf("smoke journal.jsonl differs between --workers 1 and --workers 4")
				}
			}
		}
		// Confirm D10 smoke inline parity: manifest.json omits *_file fields, run.json keeps inline slots, grades.json is used.
		smMan, _ := os.ReadFile(filepath.Join(sp, manifestFileName))
		if bytes.Contains(smMan, []byte("packets_file")) || bytes.Contains(smMan, []byte("plan_slots_file")) {
			t.Fatalf("smoke manifest unexpectedly set external JSONL field: %s", smMan)
		}
		if _, err := os.Stat(filepath.Join(srep1, reportGradesJSONLFileName)); !os.IsNotExist(err) {
			t.Fatalf("smoke report should write grades.json, not grades.jsonl")
		}
		for _, fn := range []string{reportJSONFileName, reportMDFileName, analysisJSONFileName, analysisMDFileName, reportGradesFileName} {
			b1, err := os.ReadFile(filepath.Join(srep1, fn))
			if err != nil {
				t.Fatalf("smoke rep1/%s: %v", fn, err)
			}
			b4, err := os.ReadFile(filepath.Join(srep4, fn))
			if err != nil {
				t.Fatalf("smoke rep4/%s: %v", fn, err)
			}
			if !bytes.Equal(b1, b4) {
				t.Fatalf("smoke %s differs between --workers 1 and --workers 4", fn)
			}
		}

		// Build a sealed smoke run where a01_base_gold has ProofStatusUnknown on a gold-passing slot ->
		// must be accounted as an additional unscored/excluded slot (on top of smoke's baseline
		// refuted-claim hold) with explicit exclusion reason and verify cleanly.
		exclRunDir := filepath.Join(tmpRoot, "sm_run_excl")
		exclRepDir := filepath.Join(tmpRoot, "sm_rep_excl")
		if err := os.MkdirAll(exclRunDir, 0o700); err != nil {
			t.Fatal(err)
		}
		rec, err := loadRunRecord(sr1)
		if err != nil {
			t.Fatal(err)
		}
		modified := false
		for i := range rec.Slots {
			if rec.Slots[i].ControlID == "a01_base_gold" {
				pr := rec.Slots[i].Proofs
				if len(pr) == 0 {
					pr = []wire.Proof{{
						Kind:          wire.KindProof,
						SourceKind:    wire.ProofSourceFixture,
						Origin:        wire.OriginFixture,
						ObservationID: "obs_unknown_excl",
						CaseInputSHA:  rec.Slots[i].Slot.PacketSHA,
						ArtifactSHA:   rec.Slots[i].Attempt.SubmissionSHA,
						ToolchainSHA:  wire.DigestBytes([]byte("go1.26-stdlib-offline-fixture-v1")),
						Action:        "replay_fixture",
						Status:        wire.ProofStatusUnknown,
						MeasuredUnits: map[string]int64{"turns": 1},
						TimestampNS:   smokeFreezeTimeNS,
						ReceiptRef:    "receipt://smoke/unknown",
					}}
				} else {
					pr = append([]wire.Proof(nil), pr...)
					pr[0].Status = wire.ProofStatusUnknown
				}
				rec.Slots[i].Proofs = pr
				rshas := make([]string, len(pr))
				for k, p := range pr {
					rshas[k], _ = wire.CanonicalSHA256(p)
				}
				rec.Slots[i].Attempt.ReceiptSHAs = rshas
				modified = true
				break
			}
		}
		if !modified {
			t.Fatal("could not find a01_base_gold in smoke run")
		}
		ej, err := ledger.Open(filepath.Join(exclRunDir, journalFileName))
		if err != nil {
			t.Fatal(err)
		}
		for _, sr := range rec.Slots {
			attSHA, err := wire.CanonicalSHA256(sr.Attempt)
			if err != nil {
				t.Fatal(err)
			}
			for _, kind := range []string{wire.EventFreeze, wire.EventReserve, wire.EventResolve, wire.EventPreflight, wire.EventSend, wire.EventObserve, wire.EventSeal} {
				if _, err := ej.AppendNew(sr.Slot.SlotID, sr.Attempt.AttemptNo, kind, attSHA); err != nil {
					t.Fatal(err)
				}
			}
		}
		_, headSHA := ej.Head()
		_ = ej.Close()
		sumSHA, err := computeRunSummarySHA(rec.PlanSHA, rec.Mode, rec.Slots)
		if err != nil {
			t.Fatal(err)
		}
		rec.LedgerHead = headSHA
		rec.SummarySHA = sumSHA
		if err := saveRunRecord(exclRunDir, rec, false); err != nil {
			t.Fatal(err)
		}
		if code, _, errOut := runWithReg(sharedReg, "report", "--run", exclRunDir, "--out", exclRepDir); code != ExitOK {
			t.Fatalf("excl report exit=%d; stderr=%s", code, errOut)
		}
		_, exclAn, err := readAnalysisJSON(filepath.Join(exclRepDir, analysisJSONFileName))
		if err != nil {
			t.Fatal(err)
		}
		if exclAn.Coverage.Overall.Planned != 8 || exclAn.Coverage.Overall.Scored != 6 || exclAn.Coverage.Overall.Passed != 2 || exclAn.Coverage.Overall.Failed != 4 || exclAn.Coverage.Overall.Excluded != 2 || exclAn.Coverage.Overall.Unscored != 2 || exclAn.Coverage.Overall.Exclusions["adjudication_hold"] != 2 {
			t.Fatalf("expected 1 baseline hold + 1 injected ProofStatusUnknown exclusion (excluded=2, unscored=2, scored=6, passed=2, failed=4), got %+v", exclAn.Coverage.Overall)
		}
		if code, _, errOut := runWithReg(sharedReg, "verify", "--run", exclRunDir, "--report", exclRepDir); code != ExitOK {
			t.Fatalf("excl verify exit=%d; stderr=%s", code, errOut)
		}
	})
}

func assertWorkerCountProvenance(t *testing.T, reg *Registry, tmpDir, planDir, run4Dir, repRefDir string, reportFiles []string) {
	t.Helper()
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	origRunBytes, err := os.ReadFile(filepath.Join(run4Dir, runFileName))
	if err != nil {
		t.Fatalf("read %s: %v", runFileName, err)
	}
	origJournalBytes, err := os.ReadFile(filepath.Join(run4Dir, journalFileName))
	if err != nil {
		t.Fatalf("read %s: %v", journalFileName, err)
	}
	const needle = `"worker_count":4`
	if n := bytes.Count(origRunBytes, []byte(needle)); n != 1 {
		t.Fatalf("expected exactly 1 %s in %s, got %d", needle, runFileName, n)
	}
	writeMutated := func(tag, val string) (string, []byte) {
		dir := filepath.Join(tmpDir, "wc_"+tag)
		copyDirFiles(t, run4Dir, dir)
		mut := bytes.Replace(origRunBytes, []byte(needle), []byte(`"worker_count":`+val), 1)
		if err := os.WriteFile(filepath.Join(dir, runFileName), mut, 0o600); err != nil {
			t.Fatal(err)
		}
		return dir, mut
	}

	for _, tc := range []struct{ tag, val string }{
		{"65", "65"},
		{"0", "0"},
		{"neg1", "-1"},
		{"maxint64", "9223372036854775807"},
	} {
		badDir, badRunBytes := writeMutated(tc.tag, tc.val)
		badRepOut := filepath.Join(tmpDir, "wc_rep_"+tc.tag)
		if code, _, errOut := runWithReg(reg, "report", "--run", badDir, "--out", badRepOut); code != ExitIntegrity || !strings.Contains(errOut, "worker_count") {
			t.Fatalf("report worker_count=%s: exit=%d, want %d; stderr=%s", tc.val, code, ExitIntegrity, errOut)
		}
		if _, err := os.Stat(filepath.Join(badRepOut, reportJSONFileName)); !os.IsNotExist(err) {
			t.Fatalf("report worker_count=%s must not write %s (err=%v)", tc.val, reportJSONFileName, err)
		}
		if code, _, errOut := runWithReg(reg, "verify", "--run", badDir, "--report", repRefDir); code != ExitIntegrity || !strings.Contains(errOut, "worker_count") {
			t.Fatalf("verify worker_count=%s: exit=%d, want %d; stderr=%s", tc.val, code, ExitIntegrity, errOut)
		}
		spy := runner.NewFakeTransport()
		var so, se bytes.Buffer
		if code := runReplayWithRunner(reg, []string{"--plan", planDir, "--controls", "all", "--out", badDir, "--resume"}, &so, &se, spy); code != ExitIntegrity || spy.CallCount() != 0 || !strings.Contains(se.String(), "worker_count") {
			t.Fatalf("resume worker_count=%s: exit=%d spy=%d stderr=%s", tc.val, code, spy.CallCount(), se.String())
		}
		afterRun, _ := os.ReadFile(filepath.Join(badDir, runFileName))
		afterJournal, _ := os.ReadFile(filepath.Join(badDir, journalFileName))
		if !bytes.Equal(afterRun, badRunBytes) || !bytes.Equal(afterJournal, origJournalBytes) {
			t.Fatalf("resume worker_count=%s mutated run.json or journal.jsonl", tc.val)
		}
	}

	w64Dir, _ := writeMutated("64", "64")
	w64RepDir := filepath.Join(tmpDir, "wc_rep_64")
	if code, _, errOut := runWithReg(reg, "report", "--run", w64Dir, "--out", w64RepDir); code != ExitOK {
		t.Fatalf("report worker_count=64: exit=%d, want 0; stderr=%s", code, errOut)
	}
	if code, _, errOut := runWithReg(reg, "verify", "--run", w64Dir, "--report", repRefDir); code != ExitOK {
		t.Fatalf("verify worker_count=64: exit=%d, want 0; stderr=%s", code, errOut)
	}
	for _, fn := range reportFiles {
		want, err := os.ReadFile(filepath.Join(repRefDir, fn))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(w64RepDir, fn))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("worker_count=64 %s differs from reference report", fn)
		}
	}
}

func TestWorkerCountProvenanceSmoke(t *testing.T) {
	tmp := t.TempDir()
	reg := NewSmokeRegistry()
	planDir := filepath.Join(tmp, "plan")
	run4Dir := filepath.Join(tmp, "run4")
	rep4Dir := filepath.Join(tmp, "rep4")
	if code, _, errOut := runWithReg(reg, "plan", "--suite", "smoke", "--mode", "fixture", "--seed", "41", "--out", planDir); code != ExitOK {
		t.Fatalf("plan: %d %s", code, errOut)
	}
	if code, _, errOut := runWithReg(reg, "replay", "--plan", planDir, "--controls", "all", "--workers", "4", "--out", run4Dir); code != ExitOK {
		t.Fatalf("replay w=4: %d %s", code, errOut)
	}
	if code, _, errOut := runWithReg(reg, "report", "--run", run4Dir, "--out", rep4Dir); code != ExitOK {
		t.Fatalf("report w=4: %d %s", code, errOut)
	}
	smokeFiles := []string{reportJSONFileName, reportMDFileName, analysisJSONFileName, analysisMDFileName, reportGradesFileName}
	assertWorkerCountProvenance(t, reg, filepath.Join(tmp, "wc"), planDir, run4Dir, rep4Dir, smokeFiles)
}
