package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestAppendAfterUnterminatedHistory(t *testing.T) {
	for _, tc := range []struct {
		name string
		tail string
		want []string
	}{
		{"torn record", `{"id":"torn`, []string{"old", "new"}},
		{"complete record", `{"id":"complete"}`, []string{"old", "complete", "new"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			contents := "{\"id\":\"old\"}\n" + tc.tail
			if err := os.WriteFile(filepath.Join(dir, fileName), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			s := mustOpen(t, dir)
			defer s.Close()
			if err := s.Append(delivery.Delivery{ID: "new"}); err != nil {
				t.Fatal(err)
			}
			got, err := s.LoadLast(10)
			if err != nil || !slices.Equal(ids(got), tc.want) {
				t.Fatalf("history = %v, error = %v, want %v", ids(got), err, tc.want)
			}
		})
	}
}

func TestRotateWithinOneSecondRetainsNewestBackups(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	defer s.Close()
	now := time.Date(2026, time.November, 27, 16, 0, 0, 0, time.UTC)
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.path), "hookline-20261127-160000_00000000000000000100"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var backups []string
	for i := range 4 {
		if err := s.Append(mkDelivery(i)); err != nil {
			t.Fatal(err)
		}
		backup, err := s.rotate(2, now)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && filepath.Base(backup) != "hookline-20261127-160000.jsonl" {
			t.Fatalf("unexpected name for first backup: %s", backup)
		}
		if len(backups) > 0 && backup <= backups[len(backups)-1] {
			t.Fatalf("backup %s does not follow %s", backup, backups[len(backups)-1])
		}
		backups = append(backups, backup)
		for number, path := range backups {
			contents, err := os.ReadFile(path)
			if number <= i-2 {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("old backup %s was not pruned: %v", path, err)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			var d delivery.Delivery
			if err := json.Unmarshal(contents, &d); err != nil || d.ID != mkDelivery(number).ID {
				t.Fatalf("backup %s = %q, error = %v, want %s", path, contents, err, mkDelivery(number).ID)
			}
		}
	}
}

func TestRotatePrunesOnlyGeneratedBackups(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	defer s.Close()
	now := time.Date(2026, time.November, 28, 16, 0, 0, 0, time.UTC)
	manual := []string{
		"hookline-000-manual-backup.jsonl",
		"hookline-20261327-160000.jsonl",
		"hookline-20261127-160000_00000000000000000000.jsonl",
	}
	for _, name := range manual {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("manual backup"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.rotate(1, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.rotate(1, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old generated backup was not pruned: %v", err)
	}
	if _, err := os.Stat(second); err != nil {
		t.Fatalf("new generated backup was not retained: %v", err)
	}
	for _, name := range manual {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(content) != "manual backup" {
			t.Fatalf("manual backup %s changed: %q, %v", name, content, err)
		}
	}
}

func TestRotateKeepsLatestBackupWhenClockMovesBackwards(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	defer s.Close()
	now := time.Date(2026, time.November, 28, 16, 0, 0, 0, time.UTC)
	olderBackup, err := s.rotate(1, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Append(mkDelivery(1)); err != nil {
		t.Fatal(err)
	}
	newestBackup, err := s.rotate(1, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(olderBackup); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("older backup was not pruned: %v", err)
	}
	contents, err := os.ReadFile(newestBackup)
	if err != nil {
		t.Fatal(err)
	}
	var d delivery.Delivery
	if err := json.Unmarshal(contents, &d); err != nil || d.ID != mkDelivery(1).ID {
		t.Fatalf("newest backup did not retain the delivery: %q, %v", contents, err)
	}
}

func TestRotateLeavesHistoryOpenIfFlushFails(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Append(delivery.Delivery{ID: "original"}); err != nil {
		t.Fatal(err)
	}
	readOnly, err := os.Open(s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	s.w.Reset(readOnly)
	if _, err := s.w.WriteString("buffered"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rotate(1); err == nil || !strings.Contains(err.Error(), "flush") {
		t.Fatalf("expected rotation to report the flush failure, got %v", err)
	}
	got, err := s.LoadLast(1)
	if err != nil || len(got) != 1 || got[0].ID != "original" {
		t.Fatalf("rotation failure changed the open history: %v, %v", got, err)
	}
}

func TestRotationKeepsBackupsWhenFreshHistoryCannotOpen(t *testing.T) {
	dir := t.TempDir()
	s := &Store{path: filepath.Join(dir, fileName)}
	if err := os.Mkdir(s.path, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "hookline-20261128-160000.jsonl")
	latest := filepath.Join(dir, "hookline-20261128-160001.jsonl")
	for _, backup := range []string{old, latest} {
		if err := os.WriteFile(backup, []byte("saved history"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.startFreshHistory(latest, 1); err == nil || !strings.Contains(err.Error(), latest) {
		t.Fatalf("expected an error identifying the preserved backup, got %v", err)
	}
	for _, backup := range []string{old, latest} {
		got, err := os.ReadFile(backup)
		if err != nil || string(got) != "saved history" {
			t.Fatalf("backup %s changed after failure: %q, %v", backup, got, err)
		}
	}
}

// Edge-case probes: corrupt interior lines, append-after-clear, LoadLast
// bounds, and concurrent Append racing Clear.

func TestClearRecoversFromFailedAppend(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Append(delivery.Delivery{ID: "old"}); err != nil {
		t.Fatal(err)
	}
	readOnly, err := os.Open(s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	s.w.Reset(readOnly)
	if err := s.Append(delivery.Delivery{ID: "failed"}); err == nil {
		t.Fatal("expected an error writing to the read-only handle")
	}
	if err := s.Clear(); err != nil {
		t.Fatalf("clear should discard the failed write: %v", err)
	}
	if err := s.Append(delivery.Delivery{ID: "new"}); err != nil {
		t.Fatalf("append after clear should work: %v", err)
	}
	got, err := s.LoadLast(2)
	if err != nil || len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("history after clear and new append = %v, error %v", got, err)
	}
}

func TestClearRefusesToTruncateDifferentFile(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Append(delivery.Delivery{ID: "original"}); err != nil {
		t.Fatal(err)
	}
	// Point the path at another file while the append handle remains open.
	// This exercises a replaced path on Windows too, where the OS can deny
	// renaming the open history file itself.
	s.path = filepath.Join(dir, "replacement.jsonl")
	if err := os.WriteFile(s.path, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear(); err == nil || !strings.Contains(err.Error(), "history file was replaced") {
		t.Fatalf("clear with different on-disk file = %v, want file replacement error", err)
	}
	replacement, err := os.ReadFile(s.path)
	if err != nil || string(replacement) != "replacement" {
		t.Fatalf("replacement should be unchanged, got %q, error %v", replacement, err)
	}
	got, err := s.LoadLast(1)
	if err != nil || len(got) != 1 || got[0].ID != "original" {
		t.Fatalf("original history = %v, error %v", got, err)
	}
}

func TestLoadLastSkipsCorruptInteriorLines(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 3; i++ {
		if err := s.Append(delivery.Delivery{ID: strings.Repeat("a", i+1), ResponseStatus: 200}); err != nil {
			t.Fatal(err)
		}
	}
	// Corrupt the middle record by rewriting the file with garbage
	// injected between valid lines.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitN(string(raw), "\n", 3)
	lines[1] = "{corrupt middle"
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil { // #nosec G703 -- The test rewrites its own history fixture.
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err := s2.LoadLast(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("LoadLast = %d records, want 2 (corrupt middle skipped): %+v", len(got), got)
	}
	if got[0].ID != "a" || got[1].ID != "aaa" {
		t.Errorf("survivors = %q, %q", got[0].ID, got[1].ID)
	}
}

func TestAppendImmediatelyAfterClear(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Append(delivery.Delivery{ID: "one"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(delivery.Delivery{ID: "two"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadLast(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "two" {
		t.Fatalf("after clear+append: %+v", got)
	}
}

func TestLoadLastBounds(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"1", "2", "3"} {
		if err := s.Append(delivery.Delivery{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.LoadLast(0); len(got) != 0 {
		t.Errorf("LoadLast(0) = %d records", len(got))
	}
	if got, _ := s.LoadLast(-5); len(got) != 0 {
		t.Errorf("LoadLast(-5) = %d records", len(got))
	}
	got, _ := s.LoadLast(99)
	if len(got) != 3 || got[0].ID != "1" || got[2].ID != "3" {
		t.Errorf("LoadLast(99) = %+v", got)
	}
}

func TestConcurrentAppendDuringClear(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var wg sync.WaitGroup
	stop := make(chan struct{})
	// Writer goroutine keeps appending.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = s.Append(delivery.Delivery{ID: "c"})
		}
	}()
	for i := 0; i < 5; i++ {
		if err := s.Clear(); err != nil {
			t.Errorf("Clear under concurrent appends: %v", err)
		}
	}
	close(stop)
	wg.Wait()
	// Store must still be usable afterwards.
	if err := s.Append(delivery.Delivery{ID: "final"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadLast(1)
	if err != nil || len(got) != 1 || got[0].ID != "final" {
		t.Fatalf("post-race store unusable: %v %+v", err, got)
	}
}

func TestAppendClosesGracefully(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(delivery.Delivery{ID: "x"}); err == nil {
		t.Error("Append after Close should error")
	}
	if err := s.Close(); err != nil {
		t.Errorf("double Close should be a no-op: %v", err)
	}
}
