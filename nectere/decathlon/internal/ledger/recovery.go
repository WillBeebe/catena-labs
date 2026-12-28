package ledger

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// UnsettledSlot identifies a slot that reached send without a subsequent
// observe record, indicating an uncertain post-send crash.
type UnsettledSlot struct {
	SlotID         string `json:"slot_id"`
	AttemptNo      int64  `json:"attempt_no"`
	SendSeq        int64  `json:"send_seq"`
	IdentityStatus string `json:"identity_status"`
}

// RecoveryReport documents the exact valid prefix, any truncated tail at EOF,
// mid-file integrity errors, and unsettled post-send slots without silently
// deleting data.
type RecoveryReport struct {
	ValidPrefixCount int             `json:"valid_prefix_count"`
	ValidHeadSHA     string          `json:"valid_head_sha"`
	ValidBytes       int64           `json:"valid_bytes"`
	TotalBytes       int64           `json:"total_bytes"`
	HasTruncatedTail bool            `json:"has_truncated_tail"`
	TruncatedOffset  int64           `json:"truncated_offset"`
	TruncatedBytes   int             `json:"truncated_bytes"`
	IntegrityError   string          `json:"integrity_error"`
	UnsettledSlots   []UnsettledSlot `json:"unsettled_slots"`
}

// ReconcileSummary is a deterministic, path- and wall-clock-independent summary
// of replayed ledger events.
type ReconcileSummary struct {
	EventCount     int             `json:"event_count"`
	HeadSHA        string          `json:"head_sha"`
	Slots          []SlotState     `json:"slots"`
	UnsettledSlots []UnsettledSlot `json:"unsettled_slots"`
	SummarySHA     string          `json:"summary_sha"`
}

// Inspect scans a journal file read-only and produces an explicit RecoveryReport.
// It never mutates or deletes any bytes.
func Inspect(path string) (RecoveryReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RecoveryReport{}, fmt.Errorf("ledger: inspect read %q: %w", path, err)
	}

	report := RecoveryReport{
		ValidHeadSHA:   wire.ZeroSHA256,
		TotalBytes:     int64(len(data)),
		UnsettledSlots: []UnsettledSlot{},
	}
	if len(data) == 0 {
		return report, nil
	}

	states := make(map[string]SlotState)
	byKey := make(map[dedupKey]wire.Event)
	headSHA := wire.ZeroSHA256
	var lastSeq int64
	offset := 0

	for offset < len(data) {
		nl := bytes.IndexByte(data[offset:], '\n')
		if nl < 0 {
			report.HasTruncatedTail = true
			report.TruncatedOffset = int64(offset)
			report.TruncatedBytes = len(data) - offset
			break
		}
		line := data[offset : offset+nl]
		nextOffset := offset + nl + 1

		var e wire.Event
		if err := wire.DecodeStrict(line, &e); err != nil {
			if nextOffset == len(data) {
				report.HasTruncatedTail = true
				report.TruncatedOffset = int64(offset)
				report.TruncatedBytes = len(data) - offset
				break
			}
			report.IntegrityError = fmt.Sprintf("corrupt line at offset %d: %v", offset, err)
			break
		}

		if e.Seq != lastSeq+1 {
			report.IntegrityError = fmt.Sprintf("%v: got seq %d, want %d", ErrSequenceGap, e.Seq, lastSeq+1)
			break
		}
		if e.PrevSHA != headSHA {
			report.IntegrityError = fmt.Sprintf("%v: seq %d prev_sha %s != %s", ErrBrokenChain, e.Seq, e.PrevSHA, headSHA)
			break
		}
		key := dedupKey{slotID: e.SlotID, attemptNo: e.AttemptNo, eventKind: e.EventKind}
		if prev, exists := byKey[key]; exists {
			report.IntegrityError = fmt.Sprintf("%v: duplicate key (%s, %d, %s) at seq %d (first at seq %d)",
				ErrConflictingDuplicate, e.SlotID, e.AttemptNo, e.EventKind, e.Seq, prev.Seq)
			break
		}

		nextState, err := applyTransition(states[e.SlotID], e)
		if err != nil {
			report.IntegrityError = err.Error()
			break
		}

		states[e.SlotID] = nextState
		byKey[key] = e
		headSHA = e.EventSHA
		lastSeq = e.Seq
		offset = nextOffset
		report.ValidPrefixCount++
		report.ValidHeadSHA = headSHA
		report.ValidBytes = int64(offset)
	}

	report.UnsettledSlots = extractUnsettled(states)
	return report, nil
}

// RecoverTruncatedTail explicitly truncates a verified truncated tail at EOF
// back to the last valid LF-terminated record, fsyncs the file, and returns
// the RecoveryReport. It refuses to mutate the file if any mid-file integrity
// error exists or if there is no truncated tail.
func RecoverTruncatedTail(path string) (RecoveryReport, error) {
	report, err := Inspect(path)
	if err != nil {
		return report, err
	}
	if report.IntegrityError != "" {
		return report, fmt.Errorf("ledger: cannot recover journal with integrity error: %s", report.IntegrityError)
	}
	if !report.HasTruncatedTail {
		return report, errors.New("ledger: no truncated tail to recover")
	}

	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return report, fmt.Errorf("ledger: open for recovery %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	if err := f.Truncate(report.ValidBytes); err != nil {
		return report, fmt.Errorf("ledger: truncate to %d: %w", report.ValidBytes, err)
	}
	if err := f.Sync(); err != nil {
		return report, fmt.Errorf("ledger: sync after recovery: %w", err)
	}
	return report, nil
}

// Reconcile deterministically folds a slice of validated wire.Events into a
// sorted ReconcileSummary with a canonical SummarySHA.
func Reconcile(events []wire.Event) (ReconcileSummary, error) {
	states := make(map[string]SlotState)
	byKey := make(map[dedupKey]wire.Event)
	headSHA := wire.ZeroSHA256
	var lastSeq int64

	for _, e := range events {
		if err := e.Validate(); err != nil {
			return ReconcileSummary{}, err
		}
		if e.Seq != lastSeq+1 {
			return ReconcileSummary{}, fmt.Errorf("%w: got seq %d, want %d", ErrSequenceGap, e.Seq, lastSeq+1)
		}
		if e.PrevSHA != headSHA {
			return ReconcileSummary{}, fmt.Errorf("%w: seq %d prev_sha %s != %s", ErrBrokenChain, e.Seq, e.PrevSHA, headSHA)
		}
		key := dedupKey{slotID: e.SlotID, attemptNo: e.AttemptNo, eventKind: e.EventKind}
		if prev, exists := byKey[key]; exists {
			return ReconcileSummary{}, fmt.Errorf("%w: duplicate key (%s, %d, %s) at seq %d (first at seq %d)",
				ErrConflictingDuplicate, e.SlotID, e.AttemptNo, e.EventKind, e.Seq, prev.Seq)
		}
		nextState, err := applyTransition(states[e.SlotID], e)
		if err != nil {
			return ReconcileSummary{}, err
		}
		states[e.SlotID] = nextState
		byKey[key] = e
		headSHA = e.EventSHA
		lastSeq = e.Seq
	}

	slotList := make([]SlotState, 0, len(states))
	for _, st := range states {
		slotList = append(slotList, st)
	}
	slices.SortFunc(slotList, func(a, b SlotState) int {
		return strings.Compare(a.SlotID, b.SlotID)
	})

	unsettled := extractUnsettled(states)

	type summaryProjection struct {
		EventCount     int             `json:"event_count"`
		HeadSHA        string          `json:"head_sha"`
		Slots          []SlotState     `json:"slots"`
		UnsettledSlots []UnsettledSlot `json:"unsettled_slots"`
	}
	sha, err := wire.CanonicalSHA256(summaryProjection{
		EventCount:     len(events),
		HeadSHA:        headSHA,
		Slots:          slotList,
		UnsettledSlots: unsettled,
	})
	if err != nil {
		return ReconcileSummary{}, err
	}

	return ReconcileSummary{
		EventCount:     len(events),
		HeadSHA:        headSHA,
		Slots:          slotList,
		UnsettledSlots: unsettled,
		SummarySHA:     sha,
	}, nil
}

func extractUnsettled(states map[string]SlotState) []UnsettledSlot {
	out := make([]UnsettledSlot, 0)
	for _, st := range states {
		if st.Unsettled {
			out = append(out, UnsettledSlot{
				SlotID:         st.SlotID,
				AttemptNo:      st.LastAttemptNo,
				SendSeq:        st.LastSeq,
				IdentityStatus: st.IdentityStatus,
			})
		}
	}
	slices.SortFunc(out, func(a, b UnsettledSlot) int {
		return strings.Compare(a.SlotID, b.SlotID)
	})
	return out
}
