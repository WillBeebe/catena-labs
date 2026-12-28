package clips

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func openStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPreservesAudioAndRecognitionAcrossEditsAndRestarts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	s := openStore(t, dir)
	if list := s.List(); list == nil || len(list) != 0 {
		t.Fatal("expected empty list")
	}
	meta := Clip{Transcript: "A blue cap.", Preview: "A blue", Recognizer: "test", Reasons: []string{"partial mismatch"}, Status: "correct", Label: "unauthorized"}
	pcm := bytes.Repeat([]byte{0x34, 0x12}, frameBytes)
	c, err := s.Save(meta, pcm)
	if err != nil || c.DurationMS != 40 || c.RecordedAt.IsZero() || c.Status != "pending" || c.Label != "" {
		t.Fatal(c, err)
	}
	meta.Reasons[0] = "changed"
	c.Reasons[0] = "changed"
	s.List()[0].Reasons[0] = "changed"
	for _, path := range []string{dir, filepath.Join(dir, index), filepath.Join(dir, filename(c.ID))} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("insecure storage", path, err)
		}
	}
	fixed, err := s.Label(c.ID, "corrected", "  A blue cat. ")
	if err != nil || fixed.Transcript != "A blue cap." || fixed.Label != "A blue cat." || fixed.Reasons[0] != "partial mismatch" {
		t.Fatal(fixed, err)
	}
	s.Close()
	s = openStore(t, dir)
	if !reflect.DeepEqual(s.List(), []Clip{fixed}) {
		t.Fatal("label did not survive reopen")
	}
	b, err := s.WAV(c.ID)
	if err != nil || len(b) != 44+len(pcm) {
		t.Fatal(len(b), err)
	}
	read := binary.LittleEndian.Uint32
	if string(b[:4]) != "RIFF" || read(b[4:]) != uint32(len(b)-8) || string(b[8:16]) != "WAVEfmt " ||
		read(b[16:]) != 16 || read(b[20:]) != 0x00010001 || read(b[24:]) != 16000 || read(b[28:]) != 32000 ||
		read(b[32:]) != 0x00100002 || string(b[36:40]) != "data" || read(b[40:]) != uint32(len(pcm)) || !bytes.Equal(b[44:], pcm) {
		t.Fatal("invalid WAV or changed input")
	}
	for _, tc := range []struct{ status, want string }{{"correct", "A blue cap."}, {"unusable", ""}, {"pending", ""}} {
		got, err := s.Label(c.ID, tc.status, "ignore this")
		if err != nil || got.Status != tc.status || got.Label != tc.want || got.Transcript != meta.Transcript {
			t.Fatal(got, err)
		}
	}
	if err := s.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, filename(c.ID))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("audio left behind", err)
	}
	s.Close()
	if len(openStore(t, dir).List()) != 0 {
		t.Fatal("deleted clip revived")
	}
}

func TestBoundsLabelsAndUnknownIDs(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "lab"))
	for _, n := range []int{0, 1, frameBytes - 1, frameBytes + 1, 60000*32 + frameBytes} {
		if _, err := s.Save(Clip{}, make([]byte, n)); !errors.Is(err, ErrInvalid) {
			t.Fatal(n, err)
		}
	}
	c, err := s.Save(Clip{Transcript: " "}, make([]byte, 60000*32))
	if err != nil || c.DurationMS != 60000 {
		t.Fatal(c, err)
	}
	for _, tc := range [][2]string{{"correct", "ignored"}, {"corrected", " \n "}, {"corrected", strings.Repeat("a", 4097)}, {"corrected", "\x00"}, {"corrected", "\xff"}, {"unknown", "text"}} {
		if _, err := s.Label(c.ID, tc[0], tc[1]); !errors.Is(err, ErrInvalid) {
			t.Fatal(tc[0], err)
		}
	}
	for _, id := range []string{"", "../clips.json", c.ID + "/../" + c.ID, strings.Repeat("B", 26)} {
		if _, err := s.WAV(id); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(id, err)
		}
		if _, err := s.Label(id, "unusable", ""); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(id, err)
		}
		if err := s.Delete(id); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(id, err)
		}
	}
	if !reflect.DeepEqual(s.List(), []Clip{c}) {
		t.Fatal("bad input changed a clip")
	}
}

func TestRetentionAndClear(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clips")
	s := openStore(t, dir)
	start := time.Unix(1, 0)
	var first, latest Clip
	for i := 0; i <= Limit; i++ {
		c, err := s.Save(Clip{RecordedAt: start.Add(time.Duration(i) * time.Second)}, make([]byte, frameBytes))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = c
		}
		latest = c
	}
	if _, err := os.Stat(filepath.Join(dir, filename(first.ID))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	s.Close()
	s = openStore(t, dir)
	if got := s.List(); len(got) != Limit || got[0].ID != latest.ID || !got[Limit-1].RecordedAt.Equal(start.Add(time.Second)) {
		t.Fatal("wrong retention or order")
	}
	other := filepath.Join(dir, "unrelated.wav")
	if err := os.WriteFile(other, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got := openStore(t, dir).List(); len(got) != 0 {
		t.Fatal("clear did not persist")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	if b, err := os.ReadFile(other); err != nil || string(b) != "keep" {
		t.Fatal("clear removed an unrelated file")
	}
}

func TestInterruptedWritesAndSymlinks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "samples")
	s := openStore(t, dir)
	c, err := s.Save(Clip{Transcript: "ok"}, make([]byte, frameBytes))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, staging), []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Label(c.ID, "correct", ""); err == nil {
		t.Fatal("expected publication error")
	}
	if _, err := s.Save(Clip{}, make([]byte, frameBytes)); err == nil {
		t.Fatal("expected publication error")
	}
	if !reflect.DeepEqual(s.List(), []Clip{c}) {
		t.Fatal("publication failed but changed in-memory state")
	}
	s.Close()
	s = openStore(t, dir)
	if _, err := s.Label(c.ID, "correct", ""); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatal("leaked files", files, err)
	}
	name := filepath.Join(dir, filename(c.ID))
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(index, name); err != nil {
		t.Skip(err)
	}
	if _, err := s.WAV(c.ID); !errors.Is(err, ErrInvalid) {
		t.Fatal("followed a symlink", err)
	}
	s.Close()
	if _, err := Open(dir); !errors.Is(err, ErrInvalid) {
		t.Fatal("loaded symlinked WAV", err)
	}
}

func TestConcurrentCaptureAndLabel(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "clips"))
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			c, err := s.Save(Clip{Transcript: "a fact"}, make([]byte, frameBytes))
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := s.WAV(c.ID); err != nil {
				t.Error(err)
			}
			if _, err := s.Label(c.ID, "correct", ""); err != nil {
				t.Error(err)
			}
			if len(s.List()) == 0 {
				t.Error("expected clips")
			}
		})
	}
	wg.Wait()
	if len(s.List()) != 16 {
		t.Fatal("lost clips")
	}
	for _, c := range s.List() {
		if c.Status != "correct" || c.Label != c.Transcript {
			t.Fatal(c)
		}
	}
}
