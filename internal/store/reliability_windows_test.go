package store

import (
	"errors"
	"os"
	"testing"
)

func TestFailedPruneKeepsFreshHistoryUsable(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	defer s.Close()
	if err := s.Append(mkDelivery(0)); err != nil {
		t.Fatal(err)
	}
	old, err := s.Rotate(1)
	if err != nil {
		t.Fatal(err)
	}
	// The Windows file handle denies deletion while open.
	held, err := os.Open(old)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := s.Append(mkDelivery(1)); err != nil {
		t.Fatal(err)
	}
	backup, err := s.Rotate(1)
	var retention *RetentionError
	if backup == "" || !errors.As(err, &retention) {
		t.Fatalf("rotation = %q, %v, want a new backup and retention warning", backup, err)
	}
	if err := s.Append(mkDelivery(2)); err != nil {
		t.Fatalf("append after retention warning: %v", err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rotate(1); err != nil {
		t.Fatalf("later rotation did not recover: %v", err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old backup still exists: %v", err)
	}
}
