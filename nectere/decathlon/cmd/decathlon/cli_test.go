package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/ledger"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/report"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/runner"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func runCLI(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestPrivateRoots(t *testing.T) {
	root := t.TempDir()
	plan, run, rep := filepath.Join(root, "plan"), filepath.Join(root, "run"), filepath.Join(root, "report")
	check := func(want int, args ...string) {
		t.Helper()
		if code, _, stderr := runCLI(args...); code != want {
			t.Fatalf("%v: exit %d, want %d: %s", args, code, want, stderr)
		}
	}
	check(ExitOK, "plan", "--suite", "smoke", "--mode", "fixture", "--seed", "41", "--out", plan)
	check(ExitOK, "replay", "--plan", plan, "--controls", "all", "--out", run)
	check(ExitOK, "report", "--run", run, "--out", rep)
	check(ExitOK, "verify", "--run", run, "--report", rep)
	link := filepath.Join(root, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(plan, plan+"-link"); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "unexpected")
	check(ExitIntegrity, "replay", "--plan", plan+"-link", "--controls", "all", "--out", out)
	if err := os.Symlink(run, run+"-link"); err != nil {
		t.Fatal(err)
	}
	check(ExitIntegrity, "report", "--run", run+"-link", "--out", out)
	check(ExitIntegrity, "report", "--run", filepath.Join(link, "run"), "--out", out)
	check(ExitIntegrity, "verify", "--run", filepath.Join(link, "run"), "--report", rep)
	check(ExitIntegrity, "verify", "--run", run, "--report", filepath.Join(link, "report"))
	check(ExitInvalidInput, "replay", "--plan", plan, "--controls", "all", "--out", filepath.Join(link, "unexpected"))
	check(ExitInvalidInput, "replay", "--plan", plan, "--controls", "all", "--out", root+"/run/../unexpected")
	if err := os.Chmod(filepath.Join(plan, manifestFileName), 0o644); err != nil {
		t.Fatal(err)
	}
	check(ExitIntegrity, "replay", "--plan", plan, "--controls", "all", "--out", out)
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatalf("invalid replay created output: %v", err)
	}
}

func TestSmokeCLI(t *testing.T) {
	tmpRoot := t.TempDir()
	planDir := filepath.Join(tmpRoot, "plan")
	runDir := filepath.Join(tmpRoot, "run")
	reportDir := filepath.Join(tmpRoot, "report")

	// 1. check --suite smoke
	t.Run("CheckSmoke", func(t *testing.T) {
		code, out, errOut := runCLI("check", "--suite", "smoke")
		if code != ExitOK {
			t.Fatalf("check --suite smoke exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "check: ok suite=smoke cases=1 controls=8") {
			t.Fatalf("unexpected check output: %s", out)
		}

		// Unknown suite fails with ExitInvalidInput (2).
		code, _, _ = runCLI("check", "--suite", "unknown_suite")
		if code != ExitInvalidInput {
			t.Fatalf("check --suite unknown_suite exit=%d, want %d", code, ExitInvalidInput)
		}

		// Unknown flag fails with ExitInvalidInput (2).
		code, _, _ = runCLI("check", "--suite", "smoke", "--unknown-flag")
		if code != ExitInvalidInput {
			t.Fatalf("check unknown flag exit=%d, want %d", code, ExitInvalidInput)
		}
	})

	// 2. plan --suite smoke --mode fixture --seed 41 --out <planDir>
	t.Run("PlanSmokeAndGuards", func(t *testing.T) {
		// Prohibited live mode fails with ExitInvalidInput (2).
		code, _, _ := runCLI("plan", "--suite", "smoke", "--mode", "live", "--seed", "41", "--out", filepath.Join(tmpRoot, "plan_live"))
		if code != ExitInvalidInput {
			t.Fatalf("plan --mode live exit=%d, want %d", code, ExitInvalidInput)
		}

		// Fresh plan succeeds.
		code, out, errOut := runCLI("plan", "--suite", "smoke", "--mode", "fixture", "--seed", "41", "--out", planDir)
		if code != ExitOK {
			t.Fatalf("plan exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "plan: ok suite=smoke mode=fixture seed=41 slots=8") {
			t.Fatalf("unexpected plan output: %s", out)
		}

		// Default refusal on existing non-empty output directory.
		code, _, _ = runCLI("plan", "--suite", "smoke", "--mode", "fixture", "--seed", "41", "--out", planDir)
		if code != ExitInvalidInput {
			t.Fatalf("plan overwrite existing dir exit=%d, want %d", code, ExitInvalidInput)
		}
	})

	// 3. replay --plan <planDir> --controls all --out <runDir> + resume + mismatch guard
	t.Run("ReplayAndResume", func(t *testing.T) {
		code, out, errOut := runCLI("replay", "--plan", planDir, "--controls", "all", "--out", runDir)
		if code != ExitOK {
			t.Fatalf("replay exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "slots=8 executed=8 resumed=0 provider_calls=0") {
			t.Fatalf("unexpected replay output: %s", out)
		}

		// Verify RunRecord has 0 provider calls and all 8 controls.
		var firstRun RunRecord
		if err := readStrictJSON(filepath.Join(runDir, runFileName), &firstRun); err != nil {
			t.Fatalf("read run.json: %v", err)
		}
		if firstRun.ProviderCalls != 0 {
			t.Fatalf("provider_calls=%d, want 0", firstRun.ProviderCalls)
		}
		if len(firstRun.Slots) != 8 {
			t.Fatalf("len(Slots)=%d, want 8", len(firstRun.Slots))
		}

		// Default refusal on existing output directory without --resume.
		code, _, _ = runCLI("replay", "--plan", planDir, "--controls", "all", "--out", runDir)
		if code != ExitInvalidInput {
			t.Fatalf("replay overwrite without --resume exit=%d, want %d", code, ExitInvalidInput)
		}

		// Explicit --resume with identical plan digest succeeds idempotently with 0 new executions.
		code, out, errOut = runCLI("replay", "--plan", planDir, "--controls", "all", "--out", runDir, "--resume")
		if code != ExitOK {
			t.Fatalf("replay --resume exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "slots=8 executed=0 resumed=8 provider_calls=0") {
			t.Fatalf("unexpected resume output: %s", out)
		}
		var resumedRun RunRecord
		if err := readStrictJSON(filepath.Join(runDir, runFileName), &resumedRun); err != nil {
			t.Fatalf("read resumed run.json: %v", err)
		}
		if resumedRun.SummarySHA != firstRun.SummarySHA || resumedRun.LedgerHead != firstRun.LedgerHead {
			t.Fatalf("resume drift: summary %s vs %s, ledger %s vs %s",
				resumedRun.SummarySHA, firstRun.SummarySHA, resumedRun.LedgerHead, firstRun.LedgerHead)
		}

		// --resume with a DIFFERENT plan digest (different seed) fails closed with ExitIntegrity (4).
		otherPlanDir := filepath.Join(tmpRoot, "plan_seed99")
		code, _, errOut = runCLI("plan", "--suite", "smoke", "--mode", "fixture", "--seed", "99", "--out", otherPlanDir)
		if code != ExitOK {
			t.Fatalf("plan seed 99 exit=%d; stderr=%s", code, errOut)
		}
		code, _, _ = runCLI("replay", "--plan", otherPlanDir, "--controls", "all", "--out", runDir, "--resume")
		if code != ExitIntegrity {
			t.Fatalf("replay --resume mismatched plan exit=%d, want %d", code, ExitIntegrity)
		}

		// Send-only crash prefix (unsealed, no run.json): --resume must reject with ExitIntegrity,
		// emit an explicit unsettled diagnostic, leave journal.jsonl unchanged, and make zero dispatches.
		var frozenPlan runner.Plan
		if err := readStrictJSON(filepath.Join(planDir, planFileName), &frozenPlan); err != nil {
			t.Fatalf("read plan.json: %v", err)
		}
		uncertainSlot := frozenPlan.ExecutionOrder[0]
		crashRunDir := filepath.Join(tmpRoot, "run_crash_send")
		crashJournalPath := filepath.Join(crashRunDir, journalFileName)
		j, err := ledger.Open(crashJournalPath)
		if err != nil {
			t.Fatalf("open crash journal: %v", err)
		}
		payloadSHA := wire.DigestBytes([]byte("send_only_crash_prefix"))
		for _, kind := range []string{
			wire.EventFreeze,
			wire.EventReserve,
			wire.EventResolve,
			wire.EventPreflight,
			wire.EventSend,
		} {
			if _, err := j.AppendNew(uncertainSlot, 1, kind, payloadSHA); err != nil {
				_ = j.Close()
				t.Fatalf("append %s: %v", kind, err)
			}
		}
		if err := j.Close(); err != nil {
			t.Fatalf("close crash journal: %v", err)
		}
		beforeBytes, err := os.ReadFile(crashJournalPath)
		if err != nil {
			t.Fatalf("read crash journal before resume: %v", err)
		}

		code, _, errOut = runCLI("replay", "--plan", planDir, "--controls", "all", "--out", crashRunDir, "--resume")
		if code != ExitIntegrity {
			t.Fatalf("replay --resume on send-only crash prefix exit=%d, want %d; stderr=%s", code, ExitIntegrity, errOut)
		}
		if !strings.Contains(errOut, "unsettled") || !strings.Contains(errOut, "identity_unknown") || !strings.Contains(errOut, uncertainSlot) {
			t.Fatalf("expected explicit unsettled diagnostic naming %s, got stderr=%s", uncertainSlot, errOut)
		}
		afterBytes, err := os.ReadFile(crashJournalPath)
		if err != nil {
			t.Fatalf("read crash journal after resume: %v", err)
		}
		if !bytes.Equal(beforeBytes, afterBytes) {
			t.Fatalf("crash journal mutated on rejected --resume (before=%d bytes, after=%d bytes)", len(beforeBytes), len(afterBytes))
		}
		if _, statErr := os.Stat(filepath.Join(crashRunDir, runFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("run.json should not be created after rejected --resume, stat err=%v", statErr)
		}

		// Also verify via an injected FakeTransport that zero dispatch calls occur on --resume.
		spyTransport := runner.NewFakeTransport()
		var spyStdout, spyStderr bytes.Buffer
		code = runReplayWithRunner(
			NewSmokeRegistry(),
			[]string{"--plan", planDir, "--controls", "all", "--out", crashRunDir, "--resume"},
			&spyStdout,
			&spyStderr,
			spyTransport,
		)
		if code != ExitIntegrity {
			t.Fatalf("runReplayWithRunner on send-only crash prefix exit=%d, want %d; stderr=%s", code, ExitIntegrity, spyStderr.String())
		}
		if spyTransport.CallCount() != 0 {
			t.Fatalf("expected 0 runner dispatches on unsettled slot, got %d", spyTransport.CallCount())
		}
		afterSpyBytes, err := os.ReadFile(crashJournalPath)
		if err != nil {
			t.Fatalf("read crash journal after spy resume: %v", err)
		}
		if !bytes.Equal(beforeBytes, afterSpyBytes) {
			t.Fatalf("crash journal mutated on spy --resume")
		}

		// Observe-only (dispatched, unsealed) and freeze-only (pre-send, unsealed) crash prefixes.
		for _, tc := range []struct {
			name  string
			kinds []string
		}{
			{
				name:  "observe_unsealed",
				kinds: []string{wire.EventFreeze, wire.EventReserve, wire.EventResolve, wire.EventPreflight, wire.EventSend, wire.EventObserve},
			},
			{
				name:  "freeze_only",
				kinds: []string{wire.EventFreeze},
			},
		} {
			dir := filepath.Join(tmpRoot, "run_crash_"+tc.name)
			jp := filepath.Join(dir, journalFileName)
			cj, err := ledger.Open(jp)
			if err != nil {
				t.Fatalf("%s: open journal: %v", tc.name, err)
			}
			for _, k := range tc.kinds {
				if _, err := cj.AppendNew(uncertainSlot, 1, k, payloadSHA); err != nil {
					_ = cj.Close()
					t.Fatalf("%s: append %s: %v", tc.name, k, err)
				}
			}
			if err := cj.Close(); err != nil {
				t.Fatalf("%s: close journal: %v", tc.name, err)
			}
			pre, err := os.ReadFile(jp)
			if err != nil {
				t.Fatalf("%s: read journal: %v", tc.name, err)
			}
			spy := runner.NewFakeTransport()
			var so, se bytes.Buffer
			got := runReplayWithRunner(NewSmokeRegistry(), []string{"--plan", planDir, "--controls", "all", "--out", dir, "--resume"}, &so, &se, spy)
			if got != ExitIntegrity {
				t.Fatalf("%s: exit=%d, want %d; stderr=%s", tc.name, got, ExitIntegrity, se.String())
			}
			if spy.CallCount() != 0 {
				t.Fatalf("%s: spy CallCount=%d, want 0", tc.name, spy.CallCount())
			}
			post, err := os.ReadFile(jp)
			if err != nil {
				t.Fatalf("%s: read journal post: %v", tc.name, err)
			}
			if !bytes.Equal(pre, post) {
				t.Fatalf("%s: journal mutated on rejected --resume", tc.name)
			}
			if _, statErr := os.Lstat(filepath.Join(dir, runFileName)); !os.IsNotExist(statErr) {
				t.Fatalf("%s: run.json created on rejected --resume (err=%v)", tc.name, statErr)
			}
		}

		// Copy a completed run to test recorded-run resume invariants against missing,
		// zero-length, rolled-back, missing-run.json, tampered, and valid partial ledgers.
		origRunBytes, err := os.ReadFile(filepath.Join(runDir, runFileName))
		if err != nil {
			t.Fatalf("read orig run.json: %v", err)
		}
		origJournalBytes, err := os.ReadFile(filepath.Join(runDir, journalFileName))
		if err != nil {
			t.Fatalf("read orig journal.jsonl: %v", err)
		}
		origLines := bytes.Split(bytes.TrimSuffix(origJournalBytes, []byte("\n")), []byte("\n"))
		if len(origLines) != 8*7 {
			t.Fatalf("expected 56 journal lines for 8 sealed slots, got %d", len(origLines))
		}

		// Missing journal.jsonl while retaining run.json: must fail before ledger.Open
		// without creating journal.jsonl, with 0 spy calls and unchanged run.json.
		missingLedgerDir := filepath.Join(tmpRoot, "run_missing_ledger")
		if err := os.MkdirAll(missingLedgerDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(missingLedgerDir, runFileName), origRunBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		spyMissing := runner.NewFakeTransport()
		var soMissing, seMissing bytes.Buffer
		code = runReplayWithRunner(NewSmokeRegistry(), []string{"--plan", planDir, "--controls", "all", "--out", missingLedgerDir, "--resume"}, &soMissing, &seMissing, spyMissing)
		if code != ExitIntegrity {
			t.Fatalf("missing ledger --resume exit=%d, want %d; stderr=%s", code, ExitIntegrity, seMissing.String())
		}
		if spyMissing.CallCount() != 0 {
			t.Fatalf("missing ledger spy CallCount=%d, want 0", spyMissing.CallCount())
		}
		if _, statErr := os.Lstat(filepath.Join(missingLedgerDir, journalFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("missing ledger --resume must not create journal.jsonl (err=%v)", statErr)
		}
		gotRunMissing, err := os.ReadFile(filepath.Join(missingLedgerDir, runFileName))
		if err != nil || !bytes.Equal(origRunBytes, gotRunMissing) {
			t.Fatalf("missing ledger --resume altered run.json (err=%v)", err)
		}

		// Zero-length journal.jsonl while retaining run.json: must fail with 0 spy calls,
		// leaving journal.jsonl 0 bytes and run.json unchanged.
		zeroLedgerDir := filepath.Join(tmpRoot, "run_zero_ledger")
		if err := os.MkdirAll(zeroLedgerDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(zeroLedgerDir, runFileName), origRunBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		zeroJournalPath := filepath.Join(zeroLedgerDir, journalFileName)
		if err := os.WriteFile(zeroJournalPath, []byte{}, 0o600); err != nil {
			t.Fatal(err)
		}
		spyZero := runner.NewFakeTransport()
		var soZero, seZero bytes.Buffer
		code = runReplayWithRunner(NewSmokeRegistry(), []string{"--plan", planDir, "--controls", "all", "--out", zeroLedgerDir, "--resume"}, &soZero, &seZero, spyZero)
		if code != ExitIntegrity {
			t.Fatalf("zero-length ledger --resume exit=%d, want %d; stderr=%s", code, ExitIntegrity, seZero.String())
		}
		if spyZero.CallCount() != 0 {
			t.Fatalf("zero-length ledger spy CallCount=%d, want 0", spyZero.CallCount())
		}
		gotZeroJournal, err := os.ReadFile(zeroJournalPath)
		if err != nil || len(gotZeroJournal) != 0 {
			t.Fatalf("zero-length ledger mutated: len=%d err=%v", len(gotZeroJournal), err)
		}
		gotRunZero, err := os.ReadFile(filepath.Join(zeroLedgerDir, runFileName))
		if err != nil || !bytes.Equal(origRunBytes, gotRunZero) {
			t.Fatalf("zero-length ledger --resume altered run.json (err=%v)", err)
		}

		// Rolled-back journal (first 3 sealed slots) while retaining 8-slot run.json,
		// with run.json LedgerHead rewritten to match the 3-slot journal head so
		// record->sealed bijection is exercised directly.
		prefix3Bytes := append(bytes.Join(origLines[:21], []byte("\n")), '\n')
		rollbackDir := filepath.Join(tmpRoot, "run_rollback_ledger")
		if err := os.MkdirAll(rollbackDir, 0o700); err != nil {
			t.Fatal(err)
		}
		rollbackJournalPath := filepath.Join(rollbackDir, journalFileName)
		if err := os.WriteFile(rollbackJournalPath, prefix3Bytes, 0o600); err != nil {
			t.Fatal(err)
		}
		_, rec3, err := readJournalReadOnly(rollbackJournalPath)
		if err != nil {
			t.Fatalf("read 3-slot prefix journal: %v", err)
		}
		mismatchRun := firstRun
		mismatchRun.LedgerHead = rec3.HeadSHA
		mismatchRunBytes, err := wire.CanonicalMarshal(mismatchRun)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(rollbackDir, runFileName), mismatchRunBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		spyRollback := runner.NewFakeTransport()
		var soRollback, seRollback bytes.Buffer
		code = runReplayWithRunner(NewSmokeRegistry(), []string{"--plan", planDir, "--controls", "all", "--out", rollbackDir, "--resume"}, &soRollback, &seRollback, spyRollback)
		if code != ExitIntegrity {
			t.Fatalf("rollback ledger --resume exit=%d, want %d; stderr=%s", code, ExitIntegrity, seRollback.String())
		}
		if !strings.Contains(seRollback.String(), "no matching sealed state in ledger") {
			t.Fatalf("expected record->sealed diagnostic, got stderr=%s", seRollback.String())
		}
		if spyRollback.CallCount() != 0 {
			t.Fatalf("rollback ledger spy CallCount=%d, want 0", spyRollback.CallCount())
		}
		gotRollbackJournal, _ := os.ReadFile(rollbackJournalPath)
		gotRollbackRun, _ := os.ReadFile(filepath.Join(rollbackDir, runFileName))
		if !bytes.Equal(prefix3Bytes, gotRollbackJournal) || !bytes.Equal(mismatchRunBytes, gotRollbackRun) {
			t.Fatalf("rollback ledger --resume mutated run or journal")
		}

		// Sealed 3-slot journal without run.json: must fail closed before queuing with 0 spy calls.
		sealedNoRunDir := filepath.Join(tmpRoot, "run_sealed_no_run")
		if err := os.MkdirAll(sealedNoRunDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sealedNoRunDir, journalFileName), prefix3Bytes, 0o600); err != nil {
			t.Fatal(err)
		}
		spySealedNoRun := runner.NewFakeTransport()
		var soSNR, seSNR bytes.Buffer
		code = runReplayWithRunner(NewSmokeRegistry(), []string{"--plan", planDir, "--controls", "all", "--out", sealedNoRunDir, "--resume"}, &soSNR, &seSNR, spySealedNoRun)
		if code != ExitIntegrity {
			t.Fatalf("sealed-without-run --resume exit=%d, want %d; stderr=%s", code, ExitIntegrity, seSNR.String())
		}
		if spySealedNoRun.CallCount() != 0 {
			t.Fatalf("sealed-without-run spy CallCount=%d, want 0", spySealedNoRun.CallCount())
		}
		if _, statErr := os.Lstat(filepath.Join(sealedNoRunDir, runFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("sealed-without-run created run.json (err=%v)", statErr)
		}

		// Tampered RawSubmission in run.json with intact 8-slot journal: must fail closed with 0 spy calls.
		tamperRunDir := filepath.Join(tmpRoot, "run_tampered_sub")
		if err := os.MkdirAll(tamperRunDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tamperRunDir, journalFileName), origJournalBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		tamperedRun := firstRun
		tamperedRun.Slots = append([]RunSlotRecord(nil), firstRun.Slots...)
		tamperedRun.Slots[0].RawSubmission = []byte(`{"tampered":true}`)
		tamperedRunBytes, err := wire.CanonicalMarshal(tamperedRun)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tamperRunDir, runFileName), tamperedRunBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		spyTamper := runner.NewFakeTransport()
		var soT, seT bytes.Buffer
		code = runReplayWithRunner(NewSmokeRegistry(), []string{"--plan", planDir, "--controls", "all", "--out", tamperRunDir, "--resume"}, &soT, &seT, spyTamper)
		if code != ExitIntegrity {
			t.Fatalf("tampered run.json --resume exit=%d, want %d; stderr=%s", code, ExitIntegrity, seT.String())
		}
		if spyTamper.CallCount() != 0 {
			t.Fatalf("tampered run.json spy CallCount=%d, want 0", spyTamper.CallCount())
		}

		// Valid partial checkpoint resume (3 sealed slots in journal + matching 3-slot run.json):
		// resumes only the remaining 5 slots and converges to the exact same SummarySHA.
		sealed3Set := make(map[string]bool, len(rec3.Slots))
		for _, st := range rec3.Slots {
			sealed3Set[st.SlotID] = true
		}
		partialSlots := make([]RunSlotRecord, 0, 3)
		for _, sr := range firstRun.Slots {
			if sealed3Set[sr.Slot.SlotID] {
				partialSlots = append(partialSlots, sr)
			}
		}
		partialSummarySHA, err := computeRunSummarySHA(firstRun.PlanSHA, firstRun.Mode, partialSlots)
		if err != nil {
			t.Fatal(err)
		}
		partialRun := firstRun
		partialRun.Slots = partialSlots
		partialRun.LedgerHead = rec3.HeadSHA
		partialRun.SummarySHA = partialSummarySHA
		partialDir := filepath.Join(tmpRoot, "run_partial_resume")
		if err := os.MkdirAll(partialDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(partialDir, journalFileName), prefix3Bytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := writeCanonicalJSON(filepath.Join(partialDir, runFileName), partialRun); err != nil {
			t.Fatal(err)
		}
		code, out, errOut = runCLI("replay", "--plan", planDir, "--controls", "all", "--out", partialDir, "--resume")
		if code != ExitOK {
			t.Fatalf("valid partial --resume exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "slots=8 executed=5 resumed=3 provider_calls=0") {
			t.Fatalf("unexpected partial resume output: %s", out)
		}
		var completedPartial RunRecord
		if err := readStrictJSON(filepath.Join(partialDir, runFileName), &completedPartial); err != nil {
			t.Fatal(err)
		}
		if completedPartial.SummarySHA != firstRun.SummarySHA {
			t.Fatalf("partial resume SummarySHA=%s != fresh %s", completedPartial.SummarySHA, firstRun.SummarySHA)
		}
		completedPartialJournal, err := os.ReadFile(filepath.Join(partialDir, journalFileName))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(completedPartialJournal, prefix3Bytes) {
			t.Fatalf("partial resume did not preserve original 3-slot journal prefix")
		}
	})

	// 4. report --run <runDir> --out <reportDir>
	var goldenReportSHA string
	t.Run("ReportAndDeterminism", func(t *testing.T) {
		code, out, errOut := runCLI("report", "--run", runDir, "--out", reportDir)
		if code != ExitOK {
			t.Fatalf("report exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "recommendation=hold:synthetic planned=8 scored=7 passed=3 failed=4 excluded=1") {
			t.Fatalf("unexpected report output: %s", out)
		}

		// Default refusal on existing output directory.
		code, _, _ = runCLI("report", "--run", runDir, "--out", reportDir)
		if code != ExitInvalidInput {
			t.Fatalf("report overwrite exit=%d, want %d", code, ExitInvalidInput)
		}

		_, rep, err := readReportJSON(filepath.Join(reportDir, reportJSONFileName))
		if err != nil {
			t.Fatalf("read report.json: %v", err)
		}
		if rep.Recommendation != wire.HoldSynthetic {
			t.Fatalf("recommendation=%q, want %q", rep.Recommendation, wire.HoldSynthetic)
		}
		goldenReportSHA = rep.ReportSHA

		// Re-run report into a second fresh dir and verify byte-for-byte determinism.
		reportDir2 := filepath.Join(tmpRoot, "report2")
		code, _, errOut = runCLI("report", "--run", runDir, "--out", reportDir2)
		if code != ExitOK {
			t.Fatalf("second report exit=%d; stderr=%s", code, errOut)
		}
		b1, _ := os.ReadFile(filepath.Join(reportDir, reportJSONFileName))
		b2, _ := os.ReadFile(filepath.Join(reportDir2, reportJSONFileName))
		if !bytes.Equal(b1, b2) {
			t.Fatalf("report.json not deterministic across fresh runs")
		}
	})

	// 5. verify --run <runDir> --report <reportDir> + tamper detection
	t.Run("VerifyAndTamperDetection", func(t *testing.T) {
		code, out, errOut := runCLI("verify", "--run", runDir, "--report", reportDir)
		if code != ExitOK {
			t.Fatalf("verify intact report exit=%d, want 0; stderr=%s", code, errOut)
		}
		if !strings.Contains(out, "verify: ok report_sha="+goldenReportSHA) {
			t.Fatalf("unexpected verify output: %s", out)
		}

		// Negative control A: tamper report.json directly (without updating report_sha).
		tamperDirA := filepath.Join(tmpRoot, "report_tamper_a")
		if err := os.MkdirAll(tamperDirA, 0o700); err != nil {
			t.Fatal(err)
		}
		origJSON, _ := os.ReadFile(filepath.Join(reportDir, reportJSONFileName))
		origMD, _ := os.ReadFile(filepath.Join(reportDir, reportMDFileName))
		tamperedJSON := bytes.Replace(origJSON, []byte(`"passed":3`), []byte(`"passed":8`), 1)
		if err := os.WriteFile(filepath.Join(tamperDirA, reportJSONFileName), tamperedJSON, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tamperDirA, reportMDFileName), origMD, 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, _ = runCLI("verify", "--run", runDir, "--report", tamperDirA)
		if code != ExitIntegrity {
			t.Fatalf("verify raw-tampered report.json exit=%d, want %d", code, ExitIntegrity)
		}

		// Negative control B: tamper report.json AND recompute report_sha so self-digest passes,
		// proving verify independently recomputes from --run rather than trusting saved totals.
		tamperDirB := filepath.Join(tmpRoot, "report_tamper_b")
		if err := os.MkdirAll(tamperDirB, 0o700); err != nil {
			t.Fatal(err)
		}
		_, forgedRep, err := readReportJSON(filepath.Join(reportDir, reportJSONFileName))
		if err != nil {
			t.Fatal(err)
		}
		forgedRep.OverallCounts.Passed = 8
		forgedRep.OverallCounts.Failed = 0
		forgedSHA, err := report.ComputeReportSHA(forgedRep)
		if err != nil {
			t.Fatal(err)
		}
		forgedRep.ReportSHA = forgedSHA
		forgedBytes, err := wire.CanonicalMarshal(forgedRep)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tamperDirB, reportJSONFileName), forgedBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tamperDirB, reportMDFileName), origMD, 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, _ = runCLI("verify", "--run", runDir, "--report", tamperDirB)
		if code != ExitIntegrity {
			t.Fatalf("verify forged-digest report.json exit=%d, want %d", code, ExitIntegrity)
		}

		// Negative control C: tamper report.md.
		tamperDirC := filepath.Join(tmpRoot, "report_tamper_c")
		if err := os.MkdirAll(tamperDirC, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tamperDirC, reportJSONFileName), origJSON, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tamperDirC, reportMDFileName), append(origMD, []byte("\n# tampered\n")...), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, _ = runCLI("verify", "--run", runDir, "--report", tamperDirC)
		if code != ExitIntegrity {
			t.Fatalf("verify tampered report.md exit=%d, want %d", code, ExitIntegrity)
		}

		// Negative control D: report and verify on runDir with missing journal.jsonl
		// must fail with ExitIntegrity and never create journal.jsonl.
		noJournalRunDir := filepath.Join(tmpRoot, "run_no_journal_ro")
		if err := os.MkdirAll(noJournalRunDir, 0o700); err != nil {
			t.Fatal(err)
		}
		origRun, err := os.ReadFile(filepath.Join(runDir, runFileName))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(noJournalRunDir, runFileName), origRun, 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, _ = runCLI("report", "--run", noJournalRunDir, "--out", filepath.Join(tmpRoot, "rep_no_journal"))
		if code != ExitIntegrity {
			t.Fatalf("report missing journal exit=%d, want %d", code, ExitIntegrity)
		}
		code, _, _ = runCLI("verify", "--run", noJournalRunDir, "--report", reportDir)
		if code != ExitIntegrity {
			t.Fatalf("verify missing journal exit=%d, want %d", code, ExitIntegrity)
		}
		if _, statErr := os.Lstat(filepath.Join(noJournalRunDir, journalFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("report/verify must not create missing journal.jsonl (err=%v)", statErr)
		}
	})
}
