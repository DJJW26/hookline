package main

import (
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/store"
	"github.com/DJJW26/hookline/internal/ui"
)

func TestCaptureHistoryReportsFailedSaveEvenWhenQueueFills(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	h := &captureHistory{store: st, events: make(chan ui.CaptureEvent, 1)}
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
	h := &captureHistory{store: st, events: make(chan ui.CaptureEvent, 2)}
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
	h := &captureHistory{store: st, events: make(chan ui.CaptureEvent, 1), bodyBudget: 6}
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
