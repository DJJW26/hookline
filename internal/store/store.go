// Package store persists deliveries as one JSON object per line in a single
// append-only JSONL file. Appends are crash-safe: a torn or corrupt line is
// skipped when the file is read back.
package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

// MaxBodyBytes is the body size limit enforced by Append; larger bodies are
// stored truncated with Truncated set to true.
const MaxBodyBytes = 2 << 20

// fileName is the JSONL file managed inside the store directory.
const fileName = "hookline.jsonl"
const historyMode = 0o600
const historyAppend = os.O_RDWR | os.O_APPEND

// Store is a JSONL-backed persistence for deliveries.
type Store struct {
	mu   sync.Mutex
	path string
	f    *os.File
	w    *bufio.Writer
}

// Open creates dir if needed and opens (or creates) hookline.jsonl inside it
// for both appending and reading.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("store: create directory %s: %w", dir, err)
	}
	path := filepath.Join(dir, fileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|historyAppend, historyMode)
	if errors.Is(err, os.ErrExist) {
		f, err = os.OpenFile(path, historyAppend, 0)
	}
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	if err := secureHistory(path, f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("store: protect %s: %w", path, err)
	}
	if err := terminateLastLine(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("store: recover %s: %w", path, err)
	}
	return &Store{path: path, f: f, w: bufio.NewWriter(f)}, nil
}

// Check the opened file before tightening permissions on the handle. Refusing
// paths that point elsewhere avoids changing permissions through a symlink.
func secureHistory(path string, f *os.File) error {
	info, err := historyInfo(path, f)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return f.Chmod(info.Mode().Perm() & historyMode)
	}
	return nil
}

func historyInfo(path string, f *os.File) (os.FileInfo, error) {
	named, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() || !os.SameFile(named, opened) {
		return nil, errors.New("history path no longer names the open regular file")
	}
	return opened, nil
}

// Separate any unterminated record from the next append. This preserves a
// complete record without a final newline and lets LoadLast skip a torn one.
func terminateLastLine(f *os.File) error {
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], info.Size()-1); err != nil {
		return err
	}
	if last[0] == '\n' {
		return nil
	}
	_, err = f.WriteString("\n")
	return err
}

// Append writes d as a single JSON line. Bodies larger than MaxBodyBytes are
// stored truncated with Truncated set; d itself is not modified. The line is
// flushed to disk before Append returns.
func (s *Store) Append(d delivery.Delivery) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return fmt.Errorf("store: %s is closed", s.path)
	}
	if len(d.Body) > MaxBodyBytes {
		d.Body = d.Body[:MaxBodyBytes]
		d.Truncated = true
	}
	line, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("store: encode delivery %s: %w", d.ID, err)
	}
	line = append(line, '\n')
	if _, err := s.w.Write(line); err != nil {
		return fmt.Errorf("store: write %s: %w", s.path, err)
	}
	if err := s.w.Flush(); err != nil {
		return fmt.Errorf("store: flush %s: %w", s.path, err)
	}
	return nil
}

// LoadLast returns up to n most recent deliveries in chronological order
// (oldest first). Corrupt or partial lines, such as a torn write from a
// crash mid-append, are skipped rather than reported as errors.
func (s *Store) LoadLast(n int) ([]delivery.Delivery, error) {
	if n <= 0 {
		return []delivery.Delivery{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil, fmt.Errorf("store: %s is closed", s.path)
	}
	if _, err := s.f.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("store: seek %s: %w", s.path, err)
	}
	ring := make([]delivery.Delivery, n)
	count := 0
	r := bufio.NewReader(s.f)
	for {
		line, rerr := r.ReadBytes('\n')
		// A well-formed line decodes to a record carrying an id; anything
		// else (torn write, stray text) is treated as corrupt and skipped.
		if len(line) > 0 {
			var d delivery.Delivery
			if err := json.Unmarshal(trimEOL(line), &d); err == nil && d.ID != "" {
				ring[count%n] = d
				count++
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return nil, fmt.Errorf("store: read %s: %w", s.path, rerr)
		}
	}
	m := count
	if m > n {
		m = n
	}
	out := make([]delivery.Delivery, 0, m)
	for i := 0; i < m; i++ {
		out = append(out, ring[(count-m+i)%n])
	}
	return out, nil
}

// Clear removes every stored delivery by truncating the file. The store
// remains open for further appends. For a recoverable fresh start prefer
// Rotate, which keeps the old history aside.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return fmt.Errorf("store: %s is closed", s.path)
	}
	// The append handle cannot truncate on Windows. Truncate through a
	// separate handle so a failure leaves the existing store open.
	writable, err := os.OpenFile(s.path, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("store: clear %s: %w", s.path, err)
	}
	defer writable.Close()
	appendInfo, err := s.f.Stat()
	if err != nil {
		return fmt.Errorf("store: clear %s: %w", s.path, err)
	}
	writeInfo, err := writable.Stat()
	if err != nil {
		return fmt.Errorf("store: clear %s: %w", s.path, err)
	}
	if !os.SameFile(appendInfo, writeInfo) {
		return fmt.Errorf("store: clear %s: history file was replaced", s.path)
	}
	if err := writable.Truncate(0); err != nil {
		return fmt.Errorf("store: clear %s: %w", s.path, err)
	}
	// An earlier append may have left buffered bytes and a sticky error.
	// A successful clear discards both and keeps the handle for future appends.
	s.w.Reset(s.f)
	return nil
}

// Rotate renames the current history file aside as
// hookline-YYYYMMDD-HHMMSS.jsonl (with a sequence suffix on collisions)
// and starts a fresh one, keeping at most maxKeep rotated files. It returns
// the backup path once the old history has been moved, even if a fresh
// active file cannot be created.
func (s *Store) Rotate(maxKeep int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rotate(maxKeep, time.Now())
}

func (s *Store) rotate(maxKeep int, now time.Time) (string, error) {
	if s.f == nil {
		return "", fmt.Errorf("store: %s is closed", s.path)
	}
	if err := s.w.Flush(); err != nil {
		return "", fmt.Errorf("store: flush %s before rotation: %w", s.path, err)
	}
	original, err := historyInfo(s.path, s.f)
	if err != nil {
		return "", fmt.Errorf("store: rotate %s: %w", s.path, err)
	}
	dir := filepath.Dir(s.path)
	backup, err := reserveBackup(dir, now)
	if err != nil {
		return "", fmt.Errorf("store: reserve backup for %s: %w", s.path, err)
	}

	// Windows may deny renaming an open file. Close only after checks and
	// reservation have succeeded, and reopen the original on failure.
	err = s.f.Close()
	s.f = nil
	if err == nil {
		err = os.Rename(s.path, backup)
	}
	if err != nil {
		cleanupErr := os.Remove(backup)
		f, reopenErr := os.OpenFile(s.path, historyAppend, 0)
		if reopenErr == nil {
			var info os.FileInfo
			info, reopenErr = historyInfo(s.path, f)
			if reopenErr == nil && !os.SameFile(original, info) {
				reopenErr = errors.New("history file was replaced during rotation")
			}
			if reopenErr == nil {
				s.f, s.w = f, bufio.NewWriter(f)
			} else {
				_ = f.Close()
			}
		}
		return "", fmt.Errorf("store: rotate %s: %w", s.path, errors.Join(err, cleanupErr, reopenErr))
	}

	return backup, s.startFreshHistory(backup, maxKeep)
}

func (s *Store) startFreshHistory(backup string, maxKeep int) error {
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_EXCL|historyAppend, historyMode)
	if err != nil {
		return fmt.Errorf("store: create fresh history %s (previous history kept at %s): %w", s.path, backup, err)
	}
	s.f, s.w = f, bufio.NewWriter(f)
	pruneBackups(filepath.Dir(s.path), maxKeep)
	return nil
}

// Reserve a name exclusively before renaming. The suffix sorts after the
// unsuffixed name for the same second, and before the next second's backup.
func reserveBackup(dir string, t time.Time) (string, error) {
	base := "hookline-" + t.Format("20060102-150405")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	next := 0
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), base+"_")
		if !ok {
			continue
		}
		suffix, ok = strings.CutSuffix(suffix, ".jsonl")
		if !ok || len(suffix) != 20 {
			continue
		}
		if sequence, err := strconv.Atoi(suffix); err == nil && sequence >= next && sequence < math.MaxInt {
			next = sequence + 1
		}
	}
	for i := next; i < math.MaxInt; i++ {
		name := base + ".jsonl"
		if i > 0 {
			name = fmt.Sprintf("%s_%020d.jsonl", base, i)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, historyMode)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("backup name sequence exhausted for %s", base)
}

// pruneBackups removes the oldest rotated files beyond keep.
func pruneBackups(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	// ReadDir sorts by name, which also orders generated names chronologically.
	var backups []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name, ok := strings.CutPrefix(entry.Name(), "hookline-")
		if !ok {
			continue
		}
		name, ok = strings.CutSuffix(name, ".jsonl")
		if !ok {
			continue
		}
		stamp, suffix, hasSuffix := strings.Cut(name, "_")
		const layout = "20060102-150405"
		t, err := time.Parse(layout, stamp)
		if err != nil || t.Format(layout) != stamp {
			continue
		}
		if hasSuffix {
			sequence, err := strconv.ParseUint(suffix, 10, 64)
			if len(suffix) != 20 || err != nil || sequence == 0 {
				continue
			}
		}
		backups = append(backups, entry.Name())
	}
	for _, old := range backups[:max(0, len(backups)-max(0, keep))] {
		_ = os.Remove(filepath.Join(dir, old))
	}
}

// Close flushes and closes the underlying file. It is safe to call twice.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	werr := s.w.Flush()
	ferr := s.f.Close()
	s.f = nil
	if werr != nil {
		return fmt.Errorf("store: flush %s: %w", s.path, werr)
	}
	if ferr != nil {
		return fmt.Errorf("store: close %s: %w", s.path, ferr)
	}
	return nil
}

// trimEOL strips a trailing \n and any \r preceding it from a raw line.
func trimEOL(line []byte) []byte {
	for len(line) > 0 && (line[len(line)-1] == '\n' || line[len(line)-1] == '\r') {
		line = line[:len(line)-1]
	}
	return line
}
