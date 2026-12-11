package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/capture"
	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/listener"
	"github.com/DJJW26/hookline/internal/store"
)

func TestForcedShutdownLeavesHistoryOpenUntilCurrentOperationFinishes(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := &captureHistory{store: st, events: make(chan capture.Event, 1)}
	entered, finished := make(chan struct{}), make(chan struct{})
	ln, err := listener.Start(listener.Config{OnDelivery: func(d delivery.Delivery) {
		close(entered)
		h.record(d)
		close(finished)
	}})
	if err != nil {
		t.Fatal(err)
	}
	testCtx, cancelTest := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelTest()
	defer func() { _ = ln.Stop(testCtx) }()

	// Hold the coordinator as an active write or clear would, leaving the
	// next capture callback queued for access to the store.
	func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		client := &http.Client{Timeout: time.Second}
		defer client.CloseIdleConnections()
		resp, err := client.Get(ln.URL())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			t.Fatal(err)
		}
		select {
		case <-entered:
		case <-testCtx.Done():
			t.Fatal("callback did not start")
		}

		ctx, cancel := context.WithTimeout(testCtx, 25*time.Millisecond)
		defer cancel()
		if err := ln.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("listener shutdown error = %v, want context deadline exceeded", err)
		}
		closed := make(chan error, 1)
		go func() { closed <- h.shutdown(ctx, func() {}) }()
		select {
		case err := <-closed:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("history shutdown error = %v, want context deadline exceeded", err)
			}
		case <-testCtx.Done():
			t.Fatal("history shutdown waited past its deadline")
		}
		if err := st.Append(delivery.Delivery{ID: "active"}); err != nil {
			t.Error("store closed while an active operation held the coordinator:", err)
		}
	}()

	select {
	case _, open := <-h.events:
		if open {
			t.Error("queued callback published an event after forced shutdown")
		}
	case <-testCtx.Done():
		t.Fatal("history cleanup did not finish after the active operation")
	}
	select {
	case <-finished:
	case <-testCtx.Done():
		t.Fatal("queued callback did not finish")
	}
	if _, err := st.LoadLast(1); err == nil {
		t.Error("store stayed open after history cleanup")
	}
	if failed := h.writeFailures.Load(); failed != 0 {
		t.Errorf("queued callback tried to append to closed history, failures = %d", failed)
	}
}

func TestCaptureHistoryReportsFailedSaveEvenWhenQueueFills(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	h := &captureHistory{store: st, events: make(chan capture.Event, 1)}
	d := delivery.Delivery{ID: "saved-to-ui-only", Method: "POST", Path: "/hooks"}
	h.record(d)
	h.record(delivery.Delivery{ID: "dropped"})
	select {
	case event := <-h.events:
		if event.Delivery.ID != d.ID || event.HistoryError == nil {
			t.Fatal("expected the original live delivery and its persistence error")
		}
	default:
		t.Fatal("failed history write should still enqueue a live event")
	}
	if failed, dropped := h.writeFailures.Load(), h.dropped.Load(); failed != 2 || dropped != 1 {
		t.Fatalf("failed saves = %d and bus drops = %d, want 2 and 1", failed, dropped)
	}
	if generation, err := h.clear(); generation != 0 || err == nil {
		t.Fatalf("failed clear returned generation %d, error %v", generation, err)
	}
}

func TestCaptureHistoryClearSeparatesQueuedEvents(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := &captureHistory{store: st, events: make(chan capture.Event, 2)}
	h.record(delivery.Delivery{ID: "old"})
	generation, err := h.clear()
	if err != nil {
		t.Fatal(err)
	}
	h.record(delivery.Delivery{ID: "new"})
	if len(h.events) != 2 {
		t.Fatal("both capture events should be queued")
	}
	old, fresh := <-h.events, <-h.events
	if old.HistoryGeneration >= generation || fresh.HistoryGeneration != generation {
		t.Fatalf("queued generations = %d, %d, clear returned %d", old.HistoryGeneration, fresh.HistoryGeneration, generation)
	}
	stored, err := st.LoadLast(2)
	if err != nil || len(stored) != 1 || stored[0].ID != fresh.Delivery.ID {
		t.Fatalf("stored history = %v, error %v", stored, err)
	}
}

func TestCaptureHistoryLimitsQueuedBodyBytesButStillPersistsDrops(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := &captureHistory{store: st, events: make(chan capture.Event, 1), bodyBudget: 6}
	h.record(delivery.Delivery{ID: "live", Body: make([]byte, 2, 4)})
	h.record(delivery.Delivery{ID: "over byte budget", Body: make([]byte, 2, 4)})
	h.record(delivery.Delivery{ID: "over item budget", Body: make([]byte, 1, 2)})
	if got := h.queuedBytes.Load(); got != 4 {
		t.Fatalf("queued body backing bytes = %d, want 4", got)
	}
	if got := h.dropped.Load(); got != 2 {
		t.Fatalf("live drops = %d, want 2", got)
	}
	stored, err := st.LoadLast(3)
	if err != nil || len(stored) != 3 {
		t.Fatalf("stored captures = %d, error %v, want 3 retained", len(stored), err)
	}
	h.dequeued(<-h.events)
	if got := h.queuedBytes.Load(); got != 0 {
		t.Fatalf("queued bytes after dequeue = %d, want 0", got)
	}
	h.record(delivery.Delivery{ID: "recovered", Body: make([]byte, 6)})
	select {
	case e := <-h.events:
		if e.Delivery.ID != "recovered" {
			t.Fatalf("wrong delivery queued: %q", e.Delivery.ID)
		}
		h.dequeued(e)
	default:
		t.Fatal("dequeue did not release the budget")
	}
}
