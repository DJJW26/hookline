// Package store persists deliveries as one JSON object per line, rolling a
// full active file into a limited set of backups. A torn or corrupt line is
// skipped when the active file is read back.
package store

import (
	"bufio"
	"errors"
	"fmt"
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

// MaxBodyBytes is the default body size limit enforced by Append.
const MaxBodyBytes = 2 << 20

// fileName is the JSONL file managed inside the store directory.
const fileName = "hookline.jsonl"
const historyMode = 0o600
const historyAppend = os.O_RDWR | os.O_APPEND
const defaultHistoryBytes = 64 << 20
const maxHistoryBytes = 256 << 20
const backupRetention = 5

// Limits bounds stored bodies and the active history before rotation.
type Limits struct {
	StoredBodyBytes int
	HistoryBytes    int64
}

func DefaultLimits() Limits { return Limits{MaxBodyBytes, defaultHistoryBytes} }

func ValidateStoredBodyBytes(size int) error {
	if size < 1 || size > 4<<20 {
		return errors.New("stored body size must be between 1 byte and 4 MiB")
	}
	return nil
}

func ValidateHistoryBytes(size int64) error {
	if size < maxHistoryRecord || size > maxHistoryBytes {
		return errors.New("active history size must be between 16 MiB and 256 MiB")
	}
	return nil
}

// RetentionError means a rotation activated a fresh history file but did
// not finish removing old backups.
type RetentionError struct {
	err           error
	keep          int
	backup        string
	reportOnClose bool
}

func (e *RetentionError) Error() string { return e.err.Error() }
func (e *RetentionError) Unwrap() error { return e.err }

// Store is a JSONL-backed persistence for deliveries.
type Store struct {
	pageEpoch    uint64
	mu           sync.Mutex
	path         string
	f            *os.File
	w            *bufio.Writer
	lease        *os.File
	maxBytes     int64
	maxBodyBytes int
	retentionErr *RetentionError
	closeErr     error
}

// Open creates dir if needed and opens (or creates) hookline.jsonl inside it
// for both appending and reading. It exclusively leases dir until Close.
func Open(dir string) (*Store, error) {
	return OpenWithLimits(dir, DefaultLimits())
}

// OpenWithLimits opens the store with explicit, validated limits.
func OpenWithLimits(dir string, limits Limits) (*Store, error) {
	if err := ValidateStoredBodyBytes(limits.StoredBodyBytes); err != nil {
		return nil, err
	}
	if err := ValidateHistoryBytes(limits.HistoryBytes); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("store: resolve directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil { // #nosec G703 -- The data directory is selected by the operator.
		return nil, fmt.Errorf("store: create directory %s: %w", dir, err)
	}
	lease, err := acquireLease(dir)
	if err != nil {
		return nil, err
	}
	st, err := openHistory(dir, lease, limits)
	if err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return st, nil
}

func openHistory(dir string, lease *os.File, limits Limits) (*Store, error) {
	if err := secureBackups(dir); err != nil {
		return nil, fmt.Errorf("store: protect history backups in %s: %w", dir, err)
	}
	path := filepath.Join(dir, fileName)
	f, err := openRegular(path, historyAppend)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	if err := secureHistory(path, f); err != nil {
		return nil, fmt.Errorf("store: protect %s: %w", path, errors.Join(err, f.Close()))
	}
	if err := terminateLastLine(f); err != nil {
		return nil, fmt.Errorf("store: recover %s: %w", path, errors.Join(err, f.Close()))
	}
	return &Store{
		path: path, f: f, w: bufio.NewWriter(f), lease: lease,
		maxBytes: limits.HistoryBytes, maxBodyBytes: limits.StoredBodyBytes,
	}, nil
}

func openRegular(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|flags, historyMode) // #nosec G304 G703 -- The history filename is generated inside the configured directory.
	if !errors.Is(err, os.ErrExist) {
		return f, err
	}
	info, err := os.Lstat(path) // #nosec G703 -- The store inspects the generated history name before opening it.
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("path is not a regular file")
	}
	return os.OpenFile(path, flags, 0) // #nosec G304 G703 -- The store opens the existing history after checking its file type.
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
	named, err := os.Lstat(path) // #nosec G703 -- The store compares the generated name with the open file.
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

// Append writes d as a single JSON line. Bodies above the configured limit
// are stored truncated with Truncated set. d itself is not modified.
// The line is flushed to disk before Append returns.
func (s *Store) Append(d delivery.Delivery) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return fmt.Errorf("store: %s is closed", s.path)
	}
	if len(d.Body) > s.maxBodyBytes {
		d.Body = d.Body[:s.maxBodyBytes]
		d.Truncated = true
	}
	line, err := encodeRecord(d)
	if err != nil {
		return fmt.Errorf("store: encode delivery %s: %w", d.ID, err)
	}
	return s.appendLine(line)
}

// AppendReplay records an outcome alongside captures and shares their retention.
func (s *Store) AppendReplay(a delivery.ReplayAttempt) error {
	if !validReplayAttempt(a) {
		return errors.New("store: invalid replay outcome")
	}
	line, err := encodeReplayRecord(a)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return fmt.Errorf("store: %s is closed", s.path)
	}
	return s.appendLine(line)
}

// appendLine requires the store lock and a live append handle.
func (s *Store) appendLine(line []byte) error {
	if len(line) > maxHistoryRecord {
		return fmt.Errorf("store: encoded record exceeds the %d-byte record limit", maxHistoryRecord)
	}
	line = append(line, '\n')
	info, err := s.f.Stat()
	if err != nil {
		return fmt.Errorf("store: stat %s: %w", s.path, err)
	}
	if info.Size() > 0 && info.Size() > s.maxBytes-int64(len(line)) {
		if _, err := s.rotate(backupRetention, time.Now()); err != nil {
			var maintenance *RetentionError
			if !errors.As(err, &maintenance) {
				return err
			}
			maintenance.reportOnClose = true
		}
	}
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
// crash mid-append, are skipped. An I/O error or exhausted scan budget
// can be returned with partial results.
func (s *Store) LoadLast(n int) ([]delivery.Delivery, error) {
	if n <= 0 {
		return []delivery.Delivery{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil, fmt.Errorf("store: %s is closed", s.path)
	}
	info, err := s.f.Stat()
	if err != nil {
		return nil, fmt.Errorf("store: stat %s: %w", s.path, err)
	}
	out, err := readHistoryTail(s.f, info.Size(), n, historyScanLimit)
	if err != nil {
		return out, fmt.Errorf("store: read %s: %w", s.path, err)
	}
	return out, nil
}

// Clear removes every stored delivery by truncating the file. The store
// remains open for further appends. For a recoverable fresh start prefer
// Rotate, which keeps the old history aside.
func (s *Store) Clear() (err error) {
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
	defer func() {
		if closeErr := writable.Close(); closeErr != nil {
			closeErr = fmt.Errorf("store: close clear handle for %s: %w", s.path, closeErr)
			if err != nil {
				err = errors.Join(err, closeErr)
			} else {
				// Truncation has committed. Let the caller advance the
				// clear generation and report the close failure on shutdown.
				s.closeErr = errors.Join(s.closeErr, closeErr)
			}
		}
	}()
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
	s.pageEpoch++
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
	if pending := s.retentionErr; pending != nil {
		if err := pruneBackups(filepath.Dir(s.path), pending.keep, pending.backup); err != nil {
			return "", fmt.Errorf("store: retry retention before rotation of %s: %w", s.path, err)
		}
		s.retentionErr = nil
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
				reopenErr = errors.Join(reopenErr, f.Close())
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
	if err := pruneBackups(filepath.Dir(s.path), maxKeep, backup); err != nil {
		s.retentionErr = &RetentionError{
			err:    fmt.Errorf("store: prune history backups for %s: %w", s.path, err),
			keep:   maxKeep,
			backup: backup,
		}
		return s.retentionErr
	}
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
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, historyMode) // #nosec G304 -- The backup name is generated locally and reserved exclusively.
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := f.Close(); err != nil {
			return "", errors.Join(err, os.Remove(path))
		}
		return path, nil
	}
	return "", fmt.Errorf("backup name sequence exhausted for %s", base)
}

func historyBackups(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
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
		backups = append(backups, filepath.Join(dir, entry.Name()))
	}
	return backups, nil
}

func secureBackups(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	backups, err := historyBackups(dir)
	if err != nil {
		return err
	}
	for _, path := range backups {
		info, err := os.Lstat(path) // #nosec G703 -- The archive was discovered in the configured data directory.
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 == 0 {
			continue
		}
		f, err := os.Open(path) // #nosec G304 G703 -- This archive was discovered in the configured data directory and checked with Lstat.
		if err != nil {
			return err
		}
		if err := errors.Join(secureHistory(path, f), f.Close()); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

// pruneBackups removes the oldest rotated files beyond keep, preserving
// the newest rotation even if the local clock moved backwards.
func pruneBackups(dir string, keep int, newest string) error {
	backups, err := historyBackups(dir)
	if err != nil {
		return err
	}
	excess := len(backups) - max(0, keep)
	for _, old := range backups {
		if excess <= 0 {
			break
		}
		if keep > 0 && old == newest {
			continue
		}
		excess--
		if removeErr := os.Remove(old); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}
	return err
}

// Close flushes and closes the underlying files and releases the directory
// lease. It reports any remaining retention or close errors and is safe
// to call twice.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.closeErr
	s.closeErr = nil
	if s.retentionErr != nil && s.retentionErr.reportOnClose {
		err = errors.Join(err, s.retentionErr)
	}
	s.retentionErr = nil
	if s.f != nil {
		if flushErr := s.w.Flush(); flushErr != nil {
			err = errors.Join(err, fmt.Errorf("store: flush %s: %w", s.path, flushErr))
		}
		if closeErr := s.f.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("store: close %s: %w", s.path, closeErr))
		}
		s.f = nil
	}
	if s.lease != nil {
		if closeErr := s.lease.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("store: close lease %s: %w", s.lease.Name(), closeErr))
		}
		s.lease = nil
	}
	return err
}
