//go:build unix

package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryPermissionMigrationAndRotation(t *testing.T) {
	root := t.TempDir()
	newDir := filepath.Join(root, "new")
	store, err := Open(newDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	assertPrivate := func(path string) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got&0o077 != 0 {
			t.Fatalf("%s: permissions %04o allow group or other access", path, got)
		}
	}
	assertPrivate(newDir)
	assertPrivate(filepath.Join(newDir, fileName))
	assertPrivate(filepath.Join(newDir, leaseName))

	// The caller may use an existing directory for other data. Opening
	// history narrows the file mode without modifying the directory mode.
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, fileName)
	if err := os.WriteFile(path, []byte("{\"id\":\"existing\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	legacyBackup := filepath.Join(root, "hookline-20260615-140000.jsonl")
	manualBackup := filepath.Join(root, "hookline-manual.jsonl")
	for _, name := range []string{legacyBackup, manualBackup} {
		if err := os.WriteFile(name, []byte("backup data"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(name, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(t.TempDir(), "unrelated.jsonl")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "hookline-20260615-150000.jsonl")); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	assertPrivate(path)
	assertPrivate(legacyBackup)
	for _, name := range []string{manualBackup, target} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != 0o644 {
			t.Fatalf("unmanaged file %s has unexpected permissions: %v, %v", name, info, err)
		}
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("directory permissions = %04o, want 0755", got)
	}
	history, err := store.LoadLast(1)
	if err != nil || len(history) != 1 || history[0].ID != "existing" {
		t.Fatalf("permission migration changed history: %v, %v", history, err)
	}
	backup, err := store.Rotate(1)
	if err != nil {
		t.Fatal(err)
	}
	assertPrivate(backup)
	assertPrivate(path)
}

func TestOpenRefusesHistorySymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "elsewhere.jsonl")
	if err := os.Symlink(target, filepath.Join(dir, fileName)); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(dir); err == nil {
		_ = s.Close()
		t.Fatal("opening a dangling history symlink should fail")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("open through the symlink changed the target: %v", err)
	}
	if err := os.WriteFile(target, []byte("unrelated file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(dir); err == nil {
		_ = s.Close()
		t.Fatal("opening a history symlink should fail")
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "unrelated file" {
		t.Fatalf("open through the symlink changed the target: %q, %v", got, err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("target permissions = %04o, want 0644", got)
	}
}
