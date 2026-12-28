package ledger

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type dedupKey struct {
	slotID    string
	attemptNo int64
	eventKind string
}

// FileJournal is a single-writer, hash-chained, LF-delimited JSONL append-only
// ledger that fsyncs every record before acknowledging.
type FileJournal struct {
	mu        sync.Mutex
	path      string
	file      *os.File
	closed    bool
	poisonErr error
	lastSeq   int64
	headSHA   string
	events    []wire.Event
	byKey     map[dedupKey]wire.Event
	bySeq     map[int64]wire.Event
	slots     map[string]SlotState
	writeFn   func([]byte) (int, error)
	syncFn    func() error
}

// Compile-time interface check.
var _ wire.Journal = (*FileJournal)(nil)

// Open opens or creates the single-writer JSONL ledger at path, acquires an
// exclusive non-blocking flock, durably syncs any newly created file and all
// absolute ancestor directories bottom-up to root, and replays and validates the
// entire journal. Any integrity error, directory-sync error, or truncated tail
// fails closed (use Inspect and RecoverTruncatedTail for explicit tail recovery).
func Open(path string) (*FileJournal, error) {
	return openWithHooks(path, nil, defaultSyncDir)
}

func openWithDirSync(path string, syncDirFn func(string) error) (*FileJournal, error) {
	return openWithHooks(path, nil, syncDirFn)
}

func openWithHooks(path string, beforeFlock func(), syncDirFn func(string) error) (*FileJournal, error) {
	cleanDir := filepath.Clean(filepath.Dir(path))
	absDir, err := filepath.Abs(cleanDir)
	if err != nil {
		return nil, fmt.Errorf("ledger: abs dir %q: %w", cleanDir, err)
	}

	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return nil, fmt.Errorf("ledger: mkdir %q: %w", absDir, err)
	}

	createdFile := false
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err == nil {
		createdFile = true
	} else if errors.Is(err, os.ErrExist) {
		f, err = os.OpenFile(path, os.O_RDWR, 0o600)
	}
	if err != nil {
		return nil, fmt.Errorf("ledger: open %q: %w", path, err)
	}

	if beforeFlock != nil {
		beforeFlock()
	}

	// Never unlink path or remove directories on failure: a concurrent writer
	// may already hold flock on this inode, and unconditional bottom-up ancestor
	// sync on subsequent Open calls ensures any residue is synced before ack.
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %v", ErrAlreadyLocked, err)
	}

	if createdFile {
		if err := f.Sync(); err != nil {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
			return nil, fmt.Errorf("ledger: sync new journal %q: %w", path, err)
		}
	}

	dirsToSync := ancestorDirsBottomUp(absDir)
	if syncDirFn == nil {
		syncDirFn = defaultSyncDir
	}
	for _, d := range dirsToSync {
		if err := syncDirFn(d); err != nil {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
			return nil, fmt.Errorf("ledger: sync dir %q: %w", d, err)
		}
	}

	j := &FileJournal{
		path:    path,
		file:    f,
		headSHA: wire.ZeroSHA256,
		byKey:   make(map[dedupKey]wire.Event),
		bySeq:   make(map[int64]wire.Event),
		slots:   make(map[string]SlotState),
		writeFn: f.Write,
		syncFn:  f.Sync,
	}

	if err := j.loadLocked(); err != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
		return nil, err
	}

	return j, nil
}

func ancestorDirsBottomUp(absDir string) []string {
	var dirs []string
	for cur := filepath.Clean(absDir); ; {
		dirs = append(dirs, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return dirs
}

func defaultSyncDir(dir string) error {
	df, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open dir %q for sync: %w", dir, err)
	}
	syncErr := df.Sync()
	closeErr := df.Close()
	if syncErr != nil {
		return fmt.Errorf("fsync dir %q: %w", dir, syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close dir %q: %w", dir, closeErr)
	}
	return nil
}

// Close syncs, unlocks, and closes the underlying journal file.
func (j *FileJournal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	j.closed = true
	syncErr := j.file.Sync()
	_ = syscall.Flock(int(j.file.Fd()), syscall.LOCK_UN)
	closeErr := j.file.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// Head returns the current sequence number and head event_sha (ZeroSHA256 when empty).
func (j *FileJournal) Head() (int64, string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.lastSeq, j.headSHA
}

// Slot returns the current deterministic state for slotID.
func (j *FileJournal) Slot(slotID string) (SlotState, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	st, ok := j.slots[slotID]
	return st, ok
}

// AppendNew constructs, hashes, validates, and durably appends the next event
// in the chain. If an identical (slotID, attemptNo, eventKind, payloadSHA) was
// already appended, it is idempotent and returns the existing Event. If the
// same key was appended with a different payloadSHA, it fails closed with
// ErrConflictingDuplicate.
func (j *FileJournal) AppendNew(slotID string, attemptNo int64, eventKind, payloadSHA string) (wire.Event, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return wire.Event{}, ErrClosed
	}
	if j.poisonErr != nil {
		return wire.Event{}, j.poisonErr
	}

	key := dedupKey{slotID: slotID, attemptNo: attemptNo, eventKind: eventKind}
	if prev, exists := j.byKey[key]; exists {
		if prev.PayloadSHA == payloadSHA {
			return prev, nil
		}
		return wire.Event{}, fmt.Errorf("%w: key (%s, %d, %s) existing payload %s != new %s",
			ErrConflictingDuplicate, slotID, attemptNo, eventKind, prev.PayloadSHA, payloadSHA)
	}

	e := wire.Event{
		Kind:       wire.KindEvent,
		Seq:        j.lastSeq + 1,
		SlotID:     slotID,
		AttemptNo:  attemptNo,
		EventKind:  eventKind,
		PayloadSHA: payloadSHA,
		PrevSHA:    j.headSHA,
	}
	sha, err := wire.ComputeEventSHA(e)
	if err != nil {
		return wire.Event{}, err
	}
	e.EventSHA = sha

	if err := j.appendLocked(e); err != nil {
		return wire.Event{}, err
	}
	return e, nil
}

// Append validates and durably appends a pre-constructed wire.Event.
// Identical duplicate appends are idempotent; conflicting duplicates, sequence
// gaps, broken prev_sha links, and invalid slot transitions fail closed.
func (j *FileJournal) Append(e wire.Event) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return ErrClosed
	}
	return j.appendLocked(e)
}

func (j *FileJournal) appendLocked(e wire.Event) error {
	if j.poisonErr != nil {
		return j.poisonErr
	}
	if err := e.Validate(); err != nil {
		return err
	}

	key := dedupKey{slotID: e.SlotID, attemptNo: e.AttemptNo, eventKind: e.EventKind}
	if prev, exists := j.byKey[key]; exists {
		if prev.PayloadSHA == e.PayloadSHA &&
			prev.Seq == e.Seq &&
			prev.PrevSHA == e.PrevSHA &&
			prev.EventSHA == e.EventSHA {
			return nil // exact idempotent duplicate
		}
		return fmt.Errorf("%w: key (%s, %d, %s) conflicts with seq %d",
			ErrConflictingDuplicate, e.SlotID, e.AttemptNo, e.EventKind, prev.Seq)
	}

	if existing, exists := j.bySeq[e.Seq]; exists {
		return fmt.Errorf("%w: seq %d already occupied by event %s", ErrConflictingDuplicate, e.Seq, existing.EventSHA)
	}

	expectedSeq := j.lastSeq + 1
	if e.Seq != expectedSeq {
		return fmt.Errorf("%w: got seq %d, want %d", ErrSequenceGap, e.Seq, expectedSeq)
	}
	if e.PrevSHA != j.headSHA {
		return fmt.Errorf("%w: got prev_sha %s, want %s", ErrBrokenChain, e.PrevSHA, j.headSHA)
	}

	nextState, err := applyTransition(j.slots[e.SlotID], e)
	if err != nil {
		return err
	}

	raw, err := wire.CanonicalMarshal(e)
	if err != nil {
		return err
	}
	line := make([]byte, len(raw)+1)
	copy(line, raw)
	line[len(raw)] = '\n'

	if _, err := j.file.Seek(0, 2); err != nil {
		return fmt.Errorf("ledger: seek end: %w", err)
	}
	writeFn := j.writeFn
	if writeFn == nil {
		writeFn = j.file.Write
	}
	syncFn := j.syncFn
	if syncFn == nil {
		syncFn = j.file.Sync
	}
	n, err := writeFn(line)
	if err != nil || n != len(line) {
		if err == nil {
			err = fmt.Errorf("short write: %d != %d", n, len(line))
		}
		j.poisonErr = fmt.Errorf("%w: write failed: %v", ErrJournalPoisoned, err)
		return j.poisonErr
	}
	if err := syncFn(); err != nil {
		j.poisonErr = fmt.Errorf("%w: sync failed: %v", ErrJournalPoisoned, err)
		return j.poisonErr
	}

	j.lastSeq = e.Seq
	j.headSHA = e.EventSHA
	j.events = append(j.events, e)
	j.byKey[key] = e
	j.bySeq[e.Seq] = e
	j.slots[e.SlotID] = nextState
	return nil
}

// Replay reads and strictly validates every event from the on-disk journal.
// It fails closed on any truncated tail, sequence gap, broken hash chain,
// conflicting duplicate, or invalid state transition.
func (j *FileJournal) Replay() ([]wire.Event, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil, ErrClosed
	}

	events, states, headSHA, err := readAndValidateFile(j.path)
	if err != nil {
		return nil, err
	}
	if j.poisonErr != nil {
		syncFn := j.syncFn
		if syncFn == nil {
			syncFn = j.file.Sync
		}
		if err := syncFn(); err != nil {
			return nil, fmt.Errorf("%w: replay sync failed: %v", ErrJournalPoisoned, err)
		}
		j.applyLoadedLocked(events, states, headSHA)
		j.poisonErr = nil
	}
	return slices.Clone(events), nil
}

func (j *FileJournal) loadLocked() error {
	events, states, headSHA, err := readAndValidateFile(j.path)
	if err != nil {
		return err
	}
	j.applyLoadedLocked(events, states, headSHA)
	return nil
}

func (j *FileJournal) applyLoadedLocked(events []wire.Event, states map[string]SlotState, headSHA string) {
	j.events = events
	j.slots = states
	j.headSHA = headSHA
	j.lastSeq = int64(len(events))
	j.byKey = make(map[dedupKey]wire.Event, len(events))
	j.bySeq = make(map[int64]wire.Event, len(events))
	for _, e := range events {
		j.byKey[dedupKey{slotID: e.SlotID, attemptNo: e.AttemptNo, eventKind: e.EventKind}] = e
		j.bySeq[e.Seq] = e
	}
}

func readAndValidateFile(path string) ([]wire.Event, map[string]SlotState, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, "", fmt.Errorf("ledger: read %q: %w", path, err)
	}
	if len(data) == 0 {
		return []wire.Event{}, make(map[string]SlotState), wire.ZeroSHA256, nil
	}

	events := make([]wire.Event, 0)
	states := make(map[string]SlotState)
	byKey := make(map[dedupKey]wire.Event)
	headSHA := wire.ZeroSHA256
	var lastSeq int64

	offset := 0
	for offset < len(data) {
		nl := bytes.IndexByte(data[offset:], '\n')
		if nl < 0 {
			return nil, nil, "", fmt.Errorf("%w: unterminated trailing line at byte offset %d (%d bytes)",
				ErrTruncatedTail, offset, len(data)-offset)
		}
		line := data[offset : offset+nl]
		nextOffset := offset + nl + 1

		var e wire.Event
		if err := wire.DecodeStrict(line, &e); err != nil {
			// If this is the final line in the file, treat malformed JSON as a truncated tail.
			if nextOffset == len(data) {
				return nil, nil, "", fmt.Errorf("%w: malformed tail at byte offset %d: %v", ErrTruncatedTail, offset, err)
			}
			return nil, nil, "", fmt.Errorf("ledger: corrupt line at offset %d: %w", offset, err)
		}

		if e.Seq != lastSeq+1 {
			return nil, nil, "", fmt.Errorf("%w: got seq %d, want %d", ErrSequenceGap, e.Seq, lastSeq+1)
		}
		if e.PrevSHA != headSHA {
			return nil, nil, "", fmt.Errorf("%w: seq %d prev_sha %s != %s", ErrBrokenChain, e.Seq, e.PrevSHA, headSHA)
		}

		key := dedupKey{slotID: e.SlotID, attemptNo: e.AttemptNo, eventKind: e.EventKind}
		if prev, exists := byKey[key]; exists {
			return nil, nil, "", fmt.Errorf("%w: duplicate key (%s, %d, %s) at seq %d (first at seq %d)",
				ErrConflictingDuplicate, e.SlotID, e.AttemptNo, e.EventKind, e.Seq, prev.Seq)
		}

		nextState, err := applyTransition(states[e.SlotID], e)
		if err != nil {
			return nil, nil, "", err
		}

		events = append(events, e)
		states[e.SlotID] = nextState
		byKey[key] = e
		headSHA = e.EventSHA
		lastSeq = e.Seq
		offset = nextOffset
	}

	return events, states, headSHA, nil
}
