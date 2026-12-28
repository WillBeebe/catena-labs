// Package clips keeps a bounded, private collection of microphone turns on
// the lab host. One Store owns the directory for the lifetime of the service.
package clips

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	Limit      = 200
	frameBytes = 640 // 20 ms of mono PCM16 at 16 kHz
	maxMS      = 60_000
	index      = "clips.json"
	staging    = ".clips.json.pending"
	maxIndex   = 8 << 20
)

var ErrInvalid = errors.New("invalid clip or label")
var idPattern = regexp.MustCompile(`^[A-Z2-7]{26,64}$`)

// Clip preserves the recognizer's original text separately from the user's
// label. Only a user decision can change a pending status.
type Clip struct {
	ID           string    `json:"id"`
	RecordedAt   time.Time `json:"recordedAt"`
	DurationMS   int       `json:"durationMs"`
	Transcript   string    `json:"transcript"`
	FirstPreview string    `json:"firstPreview,omitempty"`
	FirstAudioMS int       `json:"firstAudioMs,omitempty"`
	Preview      string    `json:"preview"`
	Recognizer   string    `json:"recognizer"`
	Reasons      []string  `json:"reasons"`
	Label        string    `json:"label"`
	Status       string    `json:"status"`
}

func (c Clip) clone() Clip {
	c.Reasons = append([]string{}, c.Reasons...)
	return c
}

type Store struct {
	mu    sync.RWMutex
	dir   *os.Root
	items []Clip // newest first
}

// Open creates a private directory if needed. Audio is immutable. A single
// atomically replaced index publishes saves, label changes and deletions.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("use a dedicated clip directory writable only by its owner")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: root}
	if err := s.load(); err != nil {
		root.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.dir.Close() }

func (s *Store) load() error {
	info, err := s.dir.Lstat(index)
	if errors.Is(err, os.ErrNotExist) {
		return s.cleanup()
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxIndex || info.Mode().Perm()&0077 != 0 {
		return ErrInvalid
	}
	b, err := s.dir.ReadFile(index)
	if err != nil {
		return err
	}
	if json.Unmarshal(b, &s.items) != nil || s.items == nil || len(s.items) > Limit {
		return ErrInvalid
	}
	seen := make(map[string]bool)
	for _, c := range s.items {
		if !idPattern.MatchString(c.ID) || seen[c.ID] || c.RecordedAt.IsZero() ||
			c.DurationMS <= 0 || c.DurationMS%20 != 0 || c.DurationMS > maxMS {
			return ErrInvalid
		}
		seen[c.ID] = true
		if err := s.checkAudio(c); err != nil {
			return err
		}
	}
	return s.cleanup()
}

func (s *Store) pos(id string) int {
	return slices.IndexFunc(s.items, func(c Clip) bool { return c.ID == id })
}

func filename(id string) string { return "turn-" + id + ".wav" }

// Reclaim only files in this store's namespace left by an interrupted
// publication or deletion. Never traverse user-supplied paths.
func (s *Store) cleanup() error {
	d, err := s.dir.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return err
	}
	var result error
	for _, name := range names {
		id := strings.TrimSuffix(strings.TrimPrefix(name, "turn-"), ".wav")
		if name == staging || name == filename(id) && idPattern.MatchString(id) && s.pos(id) < 0 {
			result = errors.Join(result, s.dir.Remove(name))
		}
	}
	return result
}

func (s *Store) write(name string, b []byte) error {
	f, err := s.dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, s.dir.Remove(name))
	}
	return nil
}

func (s *Store) publish(items []Clip) error {
	b, err := json.Marshal(items)
	if err != nil || len(b) > maxIndex {
		return ErrInvalid
	}
	if err := s.write(staging, b); err != nil {
		return err
	}
	if err := s.dir.Rename(staging, index); err != nil {
		return errors.Join(err, s.dir.Remove(staging))
	}
	s.items = items
	return nil
}

// Save takes the complete pre-gain recording. IDs, duration and label state
// are always assigned here. Analysis can flag a clip without labeling it.
func (s *Store) Save(meta Clip, pcm []byte) (Clip, error) {
	if len(pcm) == 0 || len(pcm)%frameBytes != 0 || len(pcm) > maxMS*32 {
		return Clip{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	meta.ID = rand.Text()
	if meta.RecordedAt.IsZero() {
		meta.RecordedAt = time.Now()
	}
	meta.RecordedAt = meta.RecordedAt.UTC()
	meta.DurationMS = len(pcm) / 32
	meta.Status, meta.Label = "pending", ""
	next := append([]Clip{meta.clone()}, s.items...)
	slices.SortStableFunc(next, func(a, b Clip) int { return b.RecordedAt.Compare(a.RecordedAt) })
	if len(next) > Limit && next[Limit].ID == meta.ID {
		return Clip{}, ErrInvalid
	}
	name := filename(meta.ID)
	if err := s.write(name, wav(pcm)); err != nil {
		return Clip{}, err
	}
	if err := s.publish(next[:min(len(next), Limit)]); err != nil {
		return Clip{}, errors.Join(err, s.dir.Remove(name))
	}
	if len(next) > Limit {
		if err := s.dir.Remove(filename(next[Limit].ID)); err != nil {
			return meta.clone(), err
		}
	}
	return meta.clone(), nil
}

func (s *Store) List() []Clip {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]Clip, len(s.items))
	for i, c := range s.items {
		result[i] = c.clone()
	}
	return result
}

func (s *Store) checkAudio(c Clip) error {
	info, err := s.dir.Lstat(filename(c.ID))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != int64(44+c.DurationMS*32) {
		return ErrInvalid
	}
	return nil
}

func (s *Store) WAV(id string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i := s.pos(id)
	if i < 0 {
		return nil, os.ErrNotExist
	}
	if err := s.checkAudio(s.items[i]); err != nil {
		return nil, err
	}
	return s.dir.ReadFile(filename(id))
}

func (s *Store) Label(id, status, label string) (Clip, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.pos(id)
	if i < 0 {
		return Clip{}, os.ErrNotExist
	}
	c := s.items[i]
	switch status {
	case "pending", "unusable":
		label = ""
	case "correct":
		if strings.TrimSpace(c.Transcript) == "" {
			return Clip{}, ErrInvalid
		}
		label = c.Transcript
	case "corrected":
		label = strings.TrimSpace(label)
		if label == "" || len(label) > 4096 || !utf8.ValidString(label) || strings.ContainsRune(label, 0) {
			return Clip{}, ErrInvalid
		}
	default:
		return Clip{}, ErrInvalid
	}
	c.Status, c.Label = status, label
	next := slices.Clone(s.items)
	next[i] = c
	if err := s.publish(next); err != nil {
		return Clip{}, err
	}
	return c.clone(), nil
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.pos(id)
	if i < 0 {
		return os.ErrNotExist
	}
	if err := s.publish(slices.Delete(slices.Clone(s.items), i, i+1)); err != nil {
		return err
	}
	return s.dir.Remove(filename(id))
}

func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.publish([]Clip{}); err != nil {
		return err
	}
	return s.cleanup()
}

func wav(pcm []byte) []byte {
	b := make([]byte, 44+len(pcm))
	put := binary.LittleEndian.PutUint32
	copy(b, "RIFF")
	put(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	put(b[16:], 16)
	put(b[20:], 0x00010001) // PCM, mono
	put(b[24:], 16000)
	put(b[28:], 32000)
	put(b[32:], 0x00100002) // 2-byte blocks, 16 bits per sample
	copy(b[36:], "data")
	put(b[40:], uint32(len(pcm)))
	copy(b[44:], pcm)
	return b
}
