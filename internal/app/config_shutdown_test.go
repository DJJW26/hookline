package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/store"
)

func TestShutdownDeadlineKeepsLeaseWhilePreferenceWriteIsActive(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{DataDir: dir, Overrides: map[string]string{"port": "0"}})
	if err != nil {
		t.Fatal(err)
	}
	// A preference writer holds this lock through the replacement rename.
	s.settingsMu.Lock()
	locked := true
	defer func() {
		if locked {
			s.settingsMu.Unlock()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Close(ctx) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("shutdown returned %v, want a deadline error", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown waited past the deadline for the preference writer")
	}
	st, err := store.Open(dir)
	if st != nil {
		_ = st.Close()
	}
	if !errors.Is(err, store.ErrInUse) {
		t.Fatalf("open during a preference write returned %v, want ErrInUse", err)
	}
	s.settingsMu.Unlock()
	locked = false

	deadline := time.Now().Add(3 * time.Second)
	for {
		st, err := store.Open(dir)
		if err == nil {
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			return
		}
		if !errors.Is(err, store.ErrInUse) || time.Now().After(deadline) {
			t.Fatalf("lease was not released after the write ended: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
