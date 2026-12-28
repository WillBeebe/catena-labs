package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/analysis"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/ledger"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/report"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/runner"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	// ExitOK indicates the command succeeded (a failing control is expected data, not an error).
	ExitOK = 0
	// ExitInvalidInput indicates invalid flags, unknown suite, existing output dir, or prohibited mode.
	ExitInvalidInput = 2
	// ExitMissingCapability indicates missing capability, evidence, or cost authorization.
	ExitMissingCapability = 3
	// ExitIntegrity indicates an integrity, digest, ledger, or grader mismatch.
	ExitIntegrity = 4

	fileModePrivate = 0o600
	dirModePrivate  = 0o700
)

const (
	planFileName              = "plan.json"
	planSlotsJSONLFileName    = "plan_slots.jsonl"
	protocolFileName          = "protocol.json"
	manifestFileName          = "manifest.json"
	packetsFileName           = "packets.json"
	packetsJSONLFileName      = "packets.jsonl"
	limitsFileName            = "limits.json"
	journalFileName           = "journal.jsonl"
	runFileName               = "run.json"
	runSlotsJSONLFileName     = "run_slots.jsonl"
	reportJSONFileName        = "report.json"
	reportMDFileName          = "report.md"
	reportGradesFileName      = "grades.json"
	reportGradesJSONLFileName = "grades.jsonl"
	analysisJSONFileName      = "analysis.json"
	analysisMDFileName        = "analysis.md"

	maxReplayWorkers = 64
)

// validateReplayWorkers enforces that a replay worker count stays within the
// CLI's permitted closed interval [1, maxReplayWorkers]. Shared by `replay`
// flag validation and sealed RunRecord checks (`resume`, `report`, `verify`).
func validateReplayWorkers(workers int64) error {
	if workers < 1 || workers > maxReplayWorkers {
		return fmt.Errorf("worker_count=%d must be in [1,%d]", workers, maxReplayWorkers)
	}
	return nil
}

// PlanManifest binds suite metadata and control-arm mappings to a frozen plan directory.
// Optional *_file/*_count/*_sha fields remain omitted for compact inline smoke plans
// (preserving D09/D10 byte parity) and commit to bounded per-record JSONL sidecars
// for multi-MiB suites such as q0.
type PlanManifest struct {
	Kind           string            `json:"kind"`
	Suite          string            `json:"suite"`
	SuiteSHA       string            `json:"suite_sha"`
	Mode           string            `json:"mode"`
	Seed           uint64            `json:"seed"`
	ProtocolSHA    string            `json:"protocol_sha"`
	PlanSHA        string            `json:"plan_sha"`
	PlanSlotsFile  string            `json:"plan_slots_file,omitempty"`
	PlanSlotsCount int               `json:"plan_slots_count,omitempty"`
	PlanSlotsSHA   string            `json:"plan_slots_sha,omitempty"`
	PacketsFile    string            `json:"packets_file,omitempty"`
	PacketsCount   int               `json:"packets_count,omitempty"`
	PacketsSHA     string            `json:"packets_sha,omitempty"`
	ArmControls    map[string]string `json:"arm_controls"` // slot_id -> control_id
	SlotCases      map[string]string `json:"slot_cases"`   // slot_id -> case_id
}

// packetRecord is one canonical JSONL line in packets.jsonl.
type packetRecord struct {
	PacketSHA string      `json:"packet_sha"`
	Packet    wire.Packet `json:"packet"`
}

// RunSlotRecord persists the immutable, blinded execution output for one slot.
// It never stores oracle bytes or grades.
type RunSlotRecord struct {
	Slot          wire.Slot              `json:"slot"`
	CaseID        string                 `json:"case_id"`
	ControlID     string                 `json:"control_id"`
	Admission     wire.AdmissionDecision `json:"admission"`
	Attempt       wire.Attempt           `json:"attempt"`
	RawSubmission []byte                 `json:"raw_submission"`
	Proofs        []wire.Proof           `json:"proofs"`
}

// RunRecord is the immutable output of `decathlon replay` consumed by `report` and `verify`.
// For compact suites (smoke), Slots is stored inline; for q0 or runs exceeding
// wire.MaxRecordBytes, Slots is empty and SlotsFile/SlotsCount/SlotsSHA commit to
// run_slots.jsonl (one canonical RunSlotRecord per line, each <= MaxRecordBytes).
type RunRecord struct {
	Kind          string          `json:"kind"`
	Suite         string          `json:"suite"`
	SuiteSHA      string          `json:"suite_sha"`
	Mode          string          `json:"mode"`
	Controls      string          `json:"controls"`
	Protocol      wire.Protocol   `json:"protocol"`
	ProtocolSHA   string          `json:"protocol_sha"`
	PlanSHA       string          `json:"plan_sha"`
	LedgerHead    string          `json:"ledger_head"`
	SummarySHA    string          `json:"summary_sha"`
	WorkerCount   int64           `json:"worker_count"`
	ProviderCalls int64           `json:"provider_calls"`
	SlotsFile     string          `json:"slots_file,omitempty"`
	SlotsCount    int             `json:"slots_count,omitempty"`
	SlotsSHA      string          `json:"slots_sha,omitempty"`
	Slots         []RunSlotRecord `json:"slots"`
}

// ensureFreshOutputDir verifies dir does not already exist with entries (rejecting symlinks)
// and creates it with 0o700 permissions.
func ensureFreshOutputDir(dir string) error {
	if dir == "" {
		return errors.New("output directory must be non-empty")
	}
	clean, err := fixture.ValidateRootPath(dir)
	if err != nil {
		return err
	}
	info, err := os.Lstat(clean)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("output path %q is a symlink", clean)
		}
		if !info.IsDir() {
			return fmt.Errorf("output path %q already exists and is not a directory", clean)
		}
		entries, readErr := os.ReadDir(clean)
		if readErr != nil {
			return fmt.Errorf("read output directory %q: %w", clean, readErr)
		}
		if len(entries) > 0 {
			return fmt.Errorf("refusing to overwrite existing non-empty output directory %q", clean)
		}
		return os.Chmod(clean, dirModePrivate)
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("lstat output directory %q: %w", clean, err)
	}
	return fixture.EnsurePrivateDir(clean)
}

func syncDir(dir string) error {
	df, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open dir %q for sync: %w", dir, err)
	}
	syncErr := df.Sync()
	closeErr := df.Close()
	if syncErr != nil {
		return fmt.Errorf("fsync dir %q: %w", dir, syncErr)
	}
	return closeErr
}

// writeFileAtomic writes data to path via a temp file in the same directory, atomic rename, and dir sync.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".decathlon-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file in %q: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(fileModePrivate); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return syncDir(dir)
}

// encodeCanonicalJSONL serializes items as LF-terminated canonical JSON lines,
// validating every single line stays within wire.MaxRecordBytes.
func encodeCanonicalJSONL[T any](items []T) ([]byte, error) {
	var buf bytes.Buffer
	for i, item := range items {
		line, err := wire.CanonicalMarshal(item)
		if err != nil {
			return nil, fmt.Errorf("jsonl record[%d]: %w", i, err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// decodeCanonicalJSONL strictly decodes LF-terminated canonical JSON lines,
// rejecting unterminated lines, empty lines, and any line failing wire.DecodeStrictValue.
func decodeCanonicalJSONL[T any](raw []byte) ([]T, error) {
	out := make([]T, 0)
	offset := 0
	lineNo := 0
	for offset < len(raw) {
		nl := bytes.IndexByte(raw[offset:], '\n')
		if nl < 0 {
			return nil, fmt.Errorf("jsonl unterminated trailing line at byte offset %d", offset)
		}
		line := raw[offset : offset+nl]
		lineNo++
		if len(line) == 0 {
			return nil, fmt.Errorf("jsonl empty line at line %d", lineNo)
		}
		var item T
		if err := wire.DecodeStrictValue(line, &item); err != nil {
			return nil, fmt.Errorf("jsonl line %d: %w", lineNo, err)
		}
		out = append(out, item)
		offset += nl + 1
	}
	return out, nil
}

// saveRunRecord writes run.json inline when !preferExternal and within wire.MaxRecordBytes,
// otherwise writes run_slots.jsonl atomically first and records its digest/count in run.json.
func saveRunRecord(runDir string, runRec RunRecord, preferExternal bool) error {
	runPath := filepath.Join(runDir, runFileName)
	if !preferExternal {
		rec := runRec
		rec.SlotsFile = ""
		rec.SlotsCount = 0
		rec.SlotsSHA = ""
		b, err := wire.CanonicalMarshal(rec)
		if err == nil {
			return writeFileAtomic(runPath, b)
		}
		if !errors.Is(err, wire.ErrRecordTooLarge) {
			return fmt.Errorf("canonical marshal %s: %w", runFileName, err)
		}
	}
	slotsRaw, err := encodeCanonicalJSONL(runRec.Slots)
	if err != nil {
		return fmt.Errorf("encode %s: %w", runSlotsJSONLFileName, err)
	}
	if err := writeFileAtomic(filepath.Join(runDir, runSlotsJSONLFileName), slotsRaw); err != nil {
		return fmt.Errorf("write %s: %w", runSlotsJSONLFileName, err)
	}
	header := runRec
	header.Slots = []RunSlotRecord{}
	header.SlotsFile = runSlotsJSONLFileName
	header.SlotsCount = len(runRec.Slots)
	header.SlotsSHA = wire.DigestBytes(slotsRaw)
	return writeCanonicalJSON(runPath, header)
}

// loadRunRecord loads run.json and, when SlotsFile is set, strictly verifies and
// decodes run_slots.jsonl into runRec.Slots (bounded by wire.MaxPackBytes total
// and wire.MaxRecordBytes per line).
func loadRunRecord(runDir string) (RunRecord, error) {
	var rec RunRecord
	if err := validateInputDir(runDir); err != nil {
		return rec, err
	}
	if err := readStrictJSON(filepath.Join(runDir, runFileName), &rec); err != nil {
		return RunRecord{}, err
	}
	if rec.SlotsFile == "" {
		if rec.SlotsSHA != "" || rec.SlotsCount != 0 {
			return RunRecord{}, fmt.Errorf("run.json sets slots_sha/slots_count without slots_file")
		}
		return rec, nil
	}
	if rec.SlotsFile != runSlotsJSONLFileName {
		return RunRecord{}, fmt.Errorf("run.json unsupported slots_file %q (expected %q)", rec.SlotsFile, runSlotsJSONLFileName)
	}
	if len(rec.Slots) != 0 {
		return RunRecord{}, fmt.Errorf("run.json mixes inline slots (%d) with slots_file %q", len(rec.Slots), rec.SlotsFile)
	}
	if rec.SlotsCount < 0 {
		return RunRecord{}, fmt.Errorf("run.json negative slots_count %d", rec.SlotsCount)
	}
	if err := wire.ValidateSHA256(rec.SlotsSHA); err != nil {
		return RunRecord{}, fmt.Errorf("run.json invalid slots_sha: %w", err)
	}
	raw, err := readRegularFile(filepath.Join(runDir, runSlotsJSONLFileName), wire.MaxPackBytes)
	if err != nil {
		return RunRecord{}, fmt.Errorf("read %s: %w", runSlotsJSONLFileName, err)
	}
	if gotSHA := wire.DigestBytes(raw); gotSHA != rec.SlotsSHA {
		return RunRecord{}, fmt.Errorf("%s sha256 %s != run.json slots_sha %s", runSlotsJSONLFileName, gotSHA, rec.SlotsSHA)
	}
	slots, err := decodeCanonicalJSONL[RunSlotRecord](raw)
	if err != nil {
		return RunRecord{}, fmt.Errorf("decode %s: %w", runSlotsJSONLFileName, err)
	}
	if len(slots) != rec.SlotsCount {
		return RunRecord{}, fmt.Errorf("%s count %d != run.json slots_count %d", runSlotsJSONLFileName, len(slots), rec.SlotsCount)
	}
	rec.Slots = slots
	return rec, nil
}

// serializeGrades encodes grades as canonical grades.json when !preferJSONL and
// within wire.MaxRecordBytes, otherwise as grades.jsonl (one wire.Grade per line).
func serializeGrades(grades []wire.Grade, preferJSONL bool) (string, []byte, error) {
	if !preferJSONL {
		b, err := wire.CanonicalMarshal(grades)
		if err == nil {
			return reportGradesFileName, b, nil
		}
		if !errors.Is(err, wire.ErrRecordTooLarge) {
			return "", nil, fmt.Errorf("canonical marshal %s: %w", reportGradesFileName, err)
		}
	}
	b, err := encodeCanonicalJSONL(grades)
	if err != nil {
		return "", nil, fmt.Errorf("encode %s: %w", reportGradesJSONLFileName, err)
	}
	return reportGradesJSONLFileName, b, nil
}

// readAnalysisJSON reads analysis.json and strictly decodes it into analysis.Report.
func readAnalysisJSON(path string) ([]byte, analysis.Report, error) {
	b, err := readRegularFile(path, wire.MaxRecordBytes)
	if err != nil {
		return nil, analysis.Report{}, err
	}
	var rep analysis.Report
	if err := wire.DecodeStrictValue(b, &rep); err != nil {
		return nil, analysis.Report{}, err
	}
	return b, rep, nil
}

// writeCanonicalJSON marshals v deterministically and writes it atomically.
func writeCanonicalJSON(path string, v any) error {
	b, err := wire.CanonicalMarshal(v)
	if err != nil {
		return fmt.Errorf("canonical marshal %s: %w", filepath.Base(path), err)
	}
	return writeFileAtomic(path, b)
}

// validateInputDir never creates or chmods a missing or untrusted input.
func validateInputDir(dir string) error {
	root, err := fixture.ValidateRootPath(dir)
	if err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%q is not a private directory", root)
	}
	return nil
}

// readRegularFile ensures path is an existing regular file (not a symlink or directory),
// rejects non-private files, and enforces maxBytes before and during the read.
func readRegularFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", path)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, fmt.Errorf("%q exceeds max size %d bytes (%d)", path, maxBytes, info.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%q changed or is not a private regular file", path)
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("%q requires a positive read limit", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%q exceeds max size %d bytes", path, maxBytes)
	}
	return data, err
}

// readStrictJSON reads path and decodes it with strict duplicate-key/unknown-field checks.
func readStrictJSON(path string, dst any) error {
	b, err := readRegularFile(path, wire.MaxRecordBytes)
	if err != nil {
		return err
	}
	return wire.DecodeStrictValue(b, dst)
}

// readReportJSON reads report.json and unmarshals it strictly into report.Report.
func readReportJSON(path string) ([]byte, report.Report, error) {
	b, err := readRegularFile(path, wire.MaxRecordBytes)
	if err != nil {
		return nil, report.Report{}, err
	}
	var rep report.Report
	if err := wire.DecodeStrictValue(b, &rep); err != nil {
		return nil, report.Report{}, err
	}
	return b, rep, nil
}

// readJournalReadOnly validates and reconciles an existing regular journal.jsonl without
// creating, locking, or mutating any files (safe for immutable/read-only run directories).
func readJournalReadOnly(path string) ([]wire.Event, ledger.ReconcileSummary, error) {
	data, err := readRegularFile(path, wire.MaxPackBytes)
	if err != nil {
		return nil, ledger.ReconcileSummary{}, fmt.Errorf("read ledger: %w", err)
	}
	events := make([]wire.Event, 0)
	offset := 0
	for offset < len(data) {
		nl := bytes.IndexByte(data[offset:], '\n')
		if nl < 0 {
			return nil, ledger.ReconcileSummary{}, fmt.Errorf("%w: unterminated trailing line at byte offset %d (%d bytes)",
				ledger.ErrTruncatedTail, offset, len(data)-offset)
		}
		line := data[offset : offset+nl]
		nextOffset := offset + nl + 1
		var e wire.Event
		if err := wire.DecodeStrict(line, &e); err != nil {
			if nextOffset == len(data) {
				return nil, ledger.ReconcileSummary{}, fmt.Errorf("%w: malformed tail at byte offset %d: %v",
					ledger.ErrTruncatedTail, offset, err)
			}
			return nil, ledger.ReconcileSummary{}, fmt.Errorf("corrupt ledger line at offset %d: %w", offset, err)
		}
		events = append(events, e)
		offset = nextOffset
	}
	reconciled, err := ledger.Reconcile(events)
	if err != nil {
		return nil, ledger.ReconcileSummary{}, fmt.Errorf("reconcile ledger: %w", err)
	}
	return events, reconciled, nil
}

// computeRunSummarySHA computes the canonical runner summary digest over sorted slot attempts.
func computeRunSummarySHA(planSHA, mode string, slots []RunSlotRecord) (string, error) {
	attempts := make([]runner.CanonicalAttemptSummary, 0, len(slots))
	for _, rec := range slots {
		receipts := rec.Attempt.ReceiptSHAs
		if receipts == nil {
			receipts = []string{}
		}
		chain := rec.Attempt.ObservedModelChain
		if chain == nil {
			chain = []string{}
		}
		attempts = append(attempts, runner.CanonicalAttemptSummary{
			SlotID:             rec.Slot.SlotID,
			PairKey:            rec.Slot.PairKey,
			ArmID:              rec.Slot.ArmID,
			Stage:              rec.Slot.Stage,
			AttemptNo:          rec.Attempt.AttemptNo,
			Origin:             rec.Attempt.Origin,
			RequestedRef:       rec.Attempt.RequestedRef,
			ResolvedRef:        rec.Attempt.ResolvedRef,
			ObservedModelChain: chain,
			Termination:        rec.Attempt.Termination,
			Mixed:              rec.Attempt.Mixed,
			SubmissionSHA:      rec.Attempt.SubmissionSHA,
			ReceiptSHAs:        receipts,
		})
	}
	slices.SortFunc(attempts, func(a, b runner.CanonicalAttemptSummary) int {
		if a.SlotID < b.SlotID {
			return -1
		}
		if a.SlotID > b.SlotID {
			return 1
		}
		if a.AttemptNo < b.AttemptNo {
			return -1
		}
		if a.AttemptNo > b.AttemptNo {
			return 1
		}
		return 0
	})
	sha, err := wire.CanonicalSHA256(struct {
		PlanSHA  string                           `json:"plan_sha"`
		Mode     string                           `json:"mode"`
		Attempts []runner.CanonicalAttemptSummary `json:"attempts"`
	}{
		PlanSHA:  planSHA,
		Mode:     mode,
		Attempts: attempts,
	})
	if err == nil || !errors.Is(err, wire.ErrRecordTooLarge) {
		return sha, err
	}
	// Fallback when serialized attempt summaries exceed wire.MaxRecordBytes:
	// two-level canonical digest over sorted per-attempt SHA-256 digests.
	type attemptDigest struct {
		SlotID    string `json:"slot_id"`
		AttemptNo int64  `json:"attempt_no"`
		SHA256    string `json:"sha256"`
	}
	digests := make([]attemptDigest, len(attempts))
	for i, a := range attempts {
		d, derr := wire.CanonicalSHA256(a)
		if derr != nil {
			return "", fmt.Errorf("hash attempt summary %s: %w", a.SlotID, derr)
		}
		digests[i] = attemptDigest{SlotID: a.SlotID, AttemptNo: a.AttemptNo, SHA256: d}
	}
	return wire.CanonicalSHA256(struct {
		Kind     string          `json:"kind"`
		PlanSHA  string          `json:"plan_sha"`
		Mode     string          `json:"mode"`
		Attempts []attemptDigest `json:"attempts"`
	}{
		Kind:     wire.KindPrefix + "run-summary" + wire.KindSuffix,
		PlanSHA:  planSHA,
		Mode:     mode,
		Attempts: digests,
	})
}

// verifySealedRunBijection enforces a strict 1-to-1 cryptographic binding between runRec.Slots
// and sealed slot states in the replayed ledger (both record->sealed and sealed->record).
func verifySealedRunBijection(runRec RunRecord, events []wire.Event, reconciled ledger.ReconcileSummary, bundle *planBundle) error {
	if runRec.Kind != kindRunRecord {
		return fmt.Errorf("invalid run record kind %q", runRec.Kind)
	}
	if err := runner.ValidateMode(runRec.Mode); err != nil {
		return err
	}
	if runRec.ProviderCalls != 0 {
		return fmt.Errorf("offline run recorded non-zero provider_calls=%d", runRec.ProviderCalls)
	}
	if err := validateReplayWorkers(runRec.WorkerCount); err != nil {
		return fmt.Errorf("invalid run %w", err)
	}
	if len(reconciled.UnsettledSlots) > 0 {
		first := reconciled.UnsettledSlots[0]
		return fmt.Errorf("unsettled post-send slot(s) detected (identity_unknown): count=%d slot=%s attempt=%d send_seq=%d",
			len(reconciled.UnsettledSlots), first.SlotID, first.AttemptNo, first.SendSeq)
	}

	stateBySlot := make(map[string]ledger.SlotState, len(reconciled.Slots))
	for _, st := range reconciled.Slots {
		if !st.Sealed {
			return fmt.Errorf("ledger slot %s is not sealed (last_event=%s)", st.SlotID, st.LastEventKind)
		}
		stateBySlot[st.SlotID] = st
	}
	sealBySlot := make(map[string]wire.Event, len(reconciled.Slots))
	for _, e := range events {
		if e.EventKind == wire.EventSeal {
			sealBySlot[e.SlotID] = e
		}
	}

	// Check record -> sealed first so any recorded slot missing a sealed ledger state fails explicitly.
	seen := make(map[string]bool, len(runRec.Slots))
	for _, rec := range runRec.Slots {
		slotID := rec.Slot.SlotID
		if seen[slotID] {
			return fmt.Errorf("duplicate slot record %s in run.json", slotID)
		}
		seen[slotID] = true

		st, ok := stateBySlot[slotID]
		if !ok || !st.Sealed {
			return fmt.Errorf("run.json record for slot %s has no matching sealed state in ledger", slotID)
		}
		sealEv, ok := sealBySlot[slotID]
		if !ok {
			return fmt.Errorf("missing seal event in ledger for slot %s", slotID)
		}

		if rec.CaseID != rec.Slot.CaseID {
			return fmt.Errorf("recorded slot %s case_id %q != slot.case_id %q", slotID, rec.CaseID, rec.Slot.CaseID)
		}
		if rec.ControlID != rec.Slot.VariantID {
			return fmt.Errorf("recorded slot %s control_id %q != slot.variant_id %q", slotID, rec.ControlID, rec.Slot.VariantID)
		}
		if bundle != nil {
			planSlot, inPlan := bundle.Plan.SlotByID(slotID)
			if !inPlan {
				return fmt.Errorf("run.json record for slot %s is not in plan %s", slotID, bundle.Plan.PlanSHA)
			}
			gotSlotSHA, err := wire.CanonicalSHA256(rec.Slot)
			if err != nil {
				return fmt.Errorf("hash recorded slot %s: %w", slotID, err)
			}
			wantSlotSHA, err := wire.CanonicalSHA256(planSlot)
			if err != nil {
				return fmt.Errorf("hash plan slot %s: %w", slotID, err)
			}
			if gotSlotSHA != wantSlotSHA {
				return fmt.Errorf("recorded slot %s differs from frozen plan slot", slotID)
			}
			if rec.CaseID != bundle.Manifest.SlotCases[slotID] {
				return fmt.Errorf("recorded slot %s case_id %q != manifest %q", slotID, rec.CaseID, bundle.Manifest.SlotCases[slotID])
			}
			if rec.ControlID != bundle.Manifest.ArmControls[slotID] {
				return fmt.Errorf("recorded slot %s control_id %q != manifest %q", slotID, rec.ControlID, bundle.Manifest.ArmControls[slotID])
			}
		} else if err := rec.Slot.Validate(); err != nil {
			return fmt.Errorf("invalid recorded slot %s: %w", slotID, err)
		}

		if rec.Slot.ProtocolSHA != runRec.ProtocolSHA {
			return fmt.Errorf("recorded slot %s protocol_sha %s != run protocol_sha %s", slotID, rec.Slot.ProtocolSHA, runRec.ProtocolSHA)
		}
		if err := rec.Attempt.Validate(); err != nil {
			return fmt.Errorf("invalid attempt for slot %s: %w", slotID, err)
		}
		if rec.Attempt.SlotID != slotID {
			return fmt.Errorf("attempt slot_id %s != record slot_id %s", rec.Attempt.SlotID, slotID)
		}
		if rec.Attempt.Origin != wire.OriginFixture {
			return fmt.Errorf("attempt for slot %s has non-fixture origin %q", slotID, rec.Attempt.Origin)
		}
		if rec.Attempt.AttemptNo != sealEv.AttemptNo || rec.Attempt.AttemptNo != st.LastAttemptNo {
			return fmt.Errorf("attempt_no mismatch for slot %s: run=%d seal=%d state=%d",
				slotID, rec.Attempt.AttemptNo, sealEv.AttemptNo, st.LastAttemptNo)
		}
		attSHA, err := wire.CanonicalSHA256(rec.Attempt)
		if err != nil {
			return fmt.Errorf("hash attempt for slot %s: %w", slotID, err)
		}
		if attSHA != sealEv.PayloadSHA {
			return fmt.Errorf("attempt digest mismatch for slot %s: run=%s ledger_seal=%s", slotID, attSHA, sealEv.PayloadSHA)
		}
		var wantSubSHA string
		if len(rec.RawSubmission) > 0 {
			wantSubSHA = wire.DigestBytes(rec.RawSubmission)
		}
		if rec.Attempt.SubmissionSHA != wantSubSHA {
			return fmt.Errorf("submission_sha mismatch for slot %s: attempt=%s raw=%s", slotID, rec.Attempt.SubmissionSHA, wantSubSHA)
		}
		gotReceipts := make([]string, 0, len(rec.Proofs))
		for _, p := range rec.Proofs {
			pSHA, err := wire.CanonicalSHA256(p)
			if err != nil {
				return fmt.Errorf("hash proof for slot %s: %w", slotID, err)
			}
			gotReceipts = append(gotReceipts, pSHA)
		}
		if !slices.Equal(gotReceipts, rec.Attempt.ReceiptSHAs) {
			return fmt.Errorf("receipt_shas mismatch for slot %s", slotID)
		}
	}

	// Check sealed -> record.
	for _, st := range reconciled.Slots {
		if !seen[st.SlotID] {
			return fmt.Errorf("slot %s is sealed in ledger but missing from run.json", st.SlotID)
		}
	}

	if reconciled.HeadSHA != runRec.LedgerHead {
		return fmt.Errorf("ledger head mismatch: journal=%s run.json=%s", reconciled.HeadSHA, runRec.LedgerHead)
	}
	wantSummarySHA, err := computeRunSummarySHA(runRec.PlanSHA, runRec.Mode, runRec.Slots)
	if err != nil {
		return fmt.Errorf("compute run summary_sha: %w", err)
	}
	if wantSummarySHA != runRec.SummarySHA {
		return fmt.Errorf("run summary_sha mismatch: computed=%s saved=%s", wantSummarySHA, runRec.SummarySHA)
	}
	return nil
}

// planBundle holds all loaded artifacts from a frozen plan directory.
type planBundle struct {
	Plan     runner.Plan
	Protocol wire.Protocol
	Manifest PlanManifest
	Packets  map[string]wire.Packet
	Limits   map[string]wire.Limit
}

func writePlanDir(out string, proto wire.Protocol, plan runner.Plan, manifest PlanManifest, packets map[string]wire.Packet, limits map[string]wire.Limit, preferExternal bool) error {
	// Write packets (inline packets.json for compact smoke; canonical packets.jsonl for q0 or > MaxRecordBytes).
	if !preferExternal {
		if b, err := wire.CanonicalMarshal(packets); err == nil {
			if err := writeFileAtomic(filepath.Join(out, packetsFileName), b); err != nil {
				return fmt.Errorf("write %s: %w", packetsFileName, err)
			}
		} else if errors.Is(err, wire.ErrRecordTooLarge) {
			preferExternal = true
		} else {
			return fmt.Errorf("canonical marshal %s: %w", packetsFileName, err)
		}
	}
	if preferExternal {
		keys := make([]string, 0, len(packets))
		for k := range packets {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		recs := make([]packetRecord, len(keys))
		for i, k := range keys {
			recs[i] = packetRecord{PacketSHA: k, Packet: packets[k]}
		}
		raw, err := encodeCanonicalJSONL(recs)
		if err != nil {
			return fmt.Errorf("encode %s: %w", packetsJSONLFileName, err)
		}
		if err := writeFileAtomic(filepath.Join(out, packetsJSONLFileName), raw); err != nil {
			return fmt.Errorf("write %s: %w", packetsJSONLFileName, err)
		}
		manifest.PacketsFile = packetsJSONLFileName
		manifest.PacketsCount = len(recs)
		manifest.PacketsSHA = wire.DigestBytes(raw)
	}

	// Write plan.json (externalizing plan_slots.jsonl if plan.json exceeds wire.MaxRecordBytes).
	planBytes, err := wire.CanonicalMarshal(plan)
	if err == nil {
		if err := writeFileAtomic(filepath.Join(out, planFileName), planBytes); err != nil {
			return fmt.Errorf("write %s: %w", planFileName, err)
		}
	} else if errors.Is(err, wire.ErrRecordTooLarge) {
		sortedSlots := slices.Clone(plan.Slots)
		slices.SortFunc(sortedSlots, func(a, b wire.Slot) int { return cmp.Compare(a.SlotID, b.SlotID) })
		rawSlots, serr := encodeCanonicalJSONL(sortedSlots)
		if serr != nil {
			return fmt.Errorf("encode %s: %w", planSlotsJSONLFileName, serr)
		}
		if err := writeFileAtomic(filepath.Join(out, planSlotsJSONLFileName), rawSlots); err != nil {
			return fmt.Errorf("write %s: %w", planSlotsJSONLFileName, err)
		}
		header := plan
		header.Slots = []wire.Slot{}
		if err := writeCanonicalJSON(filepath.Join(out, planFileName), header); err != nil {
			return fmt.Errorf("write %s: %w", planFileName, err)
		}
		manifest.PlanSlotsFile = planSlotsJSONLFileName
		manifest.PlanSlotsCount = len(sortedSlots)
		manifest.PlanSlotsSHA = wire.DigestBytes(rawSlots)
	} else {
		return fmt.Errorf("canonical marshal %s: %w", planFileName, err)
	}

	if err := writeCanonicalJSON(filepath.Join(out, protocolFileName), proto); err != nil {
		return fmt.Errorf("write %s: %w", protocolFileName, err)
	}
	if err := writeCanonicalJSON(filepath.Join(out, manifestFileName), manifest); err != nil {
		return fmt.Errorf("write %s: %w", manifestFileName, err)
	}
	if err := writeCanonicalJSON(filepath.Join(out, limitsFileName), limits); err != nil {
		return fmt.Errorf("write %s: %w", limitsFileName, err)
	}
	return nil
}

func loadPlanDir(planDir string) (planBundle, error) {
	var b planBundle
	if err := validateInputDir(planDir); err != nil {
		return b, err
	}
	if err := readStrictJSON(filepath.Join(planDir, manifestFileName), &b.Manifest); err != nil {
		return b, fmt.Errorf("load %s: %w", manifestFileName, err)
	}
	if b.Manifest.Kind != kindPlanManifest {
		return b, fmt.Errorf("invalid manifest kind %q", b.Manifest.Kind)
	}
	if err := readStrictJSON(filepath.Join(planDir, planFileName), &b.Plan); err != nil {
		return b, fmt.Errorf("load %s: %w", planFileName, err)
	}
	if b.Manifest.PlanSlotsFile != "" {
		if b.Manifest.PlanSlotsFile != planSlotsJSONLFileName {
			return b, fmt.Errorf("unsupported plan_slots_file %q", b.Manifest.PlanSlotsFile)
		}
		if len(b.Plan.Slots) != 0 {
			return b, fmt.Errorf("plan.json mixes inline slots with plan_slots_file")
		}
		if err := wire.ValidateSHA256(b.Manifest.PlanSlotsSHA); err != nil {
			return b, fmt.Errorf("invalid manifest plan_slots_sha: %w", err)
		}
		raw, err := readRegularFile(filepath.Join(planDir, planSlotsJSONLFileName), wire.MaxPackBytes)
		if err != nil {
			return b, fmt.Errorf("read %s: %w", planSlotsJSONLFileName, err)
		}
		if got := wire.DigestBytes(raw); got != b.Manifest.PlanSlotsSHA {
			return b, fmt.Errorf("%s sha256 %s != manifest %s", planSlotsJSONLFileName, got, b.Manifest.PlanSlotsSHA)
		}
		slots, err := decodeCanonicalJSONL[wire.Slot](raw)
		if err != nil {
			return b, fmt.Errorf("decode %s: %w", planSlotsJSONLFileName, err)
		}
		if len(slots) != b.Manifest.PlanSlotsCount {
			return b, fmt.Errorf("%s count %d != manifest %d", planSlotsJSONLFileName, len(slots), b.Manifest.PlanSlotsCount)
		}
		b.Plan.Slots = slots
	} else if b.Manifest.PlanSlotsSHA != "" || b.Manifest.PlanSlotsCount != 0 {
		return b, fmt.Errorf("manifest sets plan_slots_sha/count without plan_slots_file")
	}
	if err := b.Plan.Validate(); err != nil {
		return b, fmt.Errorf("validate plan: %w", err)
	}
	if err := readStrictJSON(filepath.Join(planDir, protocolFileName), &b.Protocol); err != nil {
		return b, fmt.Errorf("load %s: %w", protocolFileName, err)
	}
	if err := b.Protocol.Validate(); err != nil {
		return b, fmt.Errorf("validate protocol: %w", err)
	}
	if b.Manifest.PlanSHA != b.Plan.PlanSHA {
		return b, fmt.Errorf("manifest plan_sha %s != plan.json plan_sha %s", b.Manifest.PlanSHA, b.Plan.PlanSHA)
	}
	if b.Manifest.Suite != b.Protocol.Suite {
		return b, fmt.Errorf("manifest suite %q != protocol suite %q", b.Manifest.Suite, b.Protocol.Suite)
	}
	if b.Manifest.Mode != b.Plan.Mode {
		return b, fmt.Errorf("manifest mode %q != plan mode %q", b.Manifest.Mode, b.Plan.Mode)
	}
	if b.Manifest.Seed != b.Plan.Seed || b.Manifest.Seed != b.Protocol.RandomizationSeed {
		return b, fmt.Errorf("seed mismatch across manifest/plan/protocol")
	}
	protoSHA, err := wire.CanonicalSHA256(b.Protocol)
	if err != nil {
		return b, fmt.Errorf("hash protocol: %w", err)
	}
	if b.Manifest.ProtocolSHA != protoSHA || b.Plan.ProtocolSHA != protoSHA {
		return b, fmt.Errorf("protocol_sha mismatch between manifest/plan and protocol.json")
	}
	if b.Manifest.PacketsFile != "" {
		if b.Manifest.PacketsFile != packetsJSONLFileName {
			return b, fmt.Errorf("unsupported packets_file %q", b.Manifest.PacketsFile)
		}
		if err := wire.ValidateSHA256(b.Manifest.PacketsSHA); err != nil {
			return b, fmt.Errorf("invalid manifest packets_sha: %w", err)
		}
		raw, err := readRegularFile(filepath.Join(planDir, packetsJSONLFileName), wire.MaxPackBytes)
		if err != nil {
			return b, fmt.Errorf("read %s: %w", packetsJSONLFileName, err)
		}
		if got := wire.DigestBytes(raw); got != b.Manifest.PacketsSHA {
			return b, fmt.Errorf("%s sha256 %s != manifest %s", packetsJSONLFileName, got, b.Manifest.PacketsSHA)
		}
		recs, err := decodeCanonicalJSONL[packetRecord](raw)
		if err != nil {
			return b, fmt.Errorf("decode %s: %w", packetsJSONLFileName, err)
		}
		if len(recs) != b.Manifest.PacketsCount {
			return b, fmt.Errorf("%s count %d != manifest %d", packetsJSONLFileName, len(recs), b.Manifest.PacketsCount)
		}
		b.Packets = make(map[string]wire.Packet, len(recs))
		for _, r := range recs {
			if _, dup := b.Packets[r.PacketSHA]; dup {
				return b, fmt.Errorf("duplicate packet_sha %s in %s", r.PacketSHA, packetsJSONLFileName)
			}
			b.Packets[r.PacketSHA] = r.Packet
		}
	} else {
		if b.Manifest.PacketsSHA != "" || b.Manifest.PacketsCount != 0 {
			return b, fmt.Errorf("manifest sets packets_sha/count without packets_file")
		}
		if err := readStrictJSON(filepath.Join(planDir, packetsFileName), &b.Packets); err != nil {
			return b, fmt.Errorf("load %s: %w", packetsFileName, err)
		}
	}
	for k, pkt := range b.Packets {
		if err := pkt.Validate(); err != nil {
			return b, fmt.Errorf("validate packet %s: %w", k, err)
		}
		got, err := wire.CanonicalSHA256(pkt)
		if err != nil || got != k {
			return b, fmt.Errorf("packet key %s != canonical sha %s", k, got)
		}
	}
	if err := readStrictJSON(filepath.Join(planDir, limitsFileName), &b.Limits); err != nil {
		return b, fmt.Errorf("load %s: %w", limitsFileName, err)
	}
	for k, lim := range b.Limits {
		if err := lim.Validate(); err != nil {
			return b, fmt.Errorf("validate limit %q: %w", k, err)
		}
		if lim.ID != k {
			return b, fmt.Errorf("limit key %q != limit id %q", k, lim.ID)
		}
	}
	return b, nil
}
