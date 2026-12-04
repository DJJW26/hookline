package ui

import (
	"slices"
	"strconv"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestCapturePumpReportsDequeuedEventsAcrossBatches(t *testing.T) {
	events := make(chan CaptureEvent, 35)
	var want []string
	for i := range cap(events) {
		id := strconv.Itoa(i)
		want = append(want, id)
		events <- CaptureEvent{Delivery: delivery.Delivery{ID: id}}
	}
	close(events)

	m := newTestApp(t, nil)
	m.historyGeneration = 1 // Deliberately stale events still consume queue budget.
	m.cfg.Events = events
	var dequeued []string
	m.cfg.OnCaptureDequeued = func(event CaptureEvent) {
		dequeued = append(dequeued, event.Delivery.ID)
	}
	first := waitForDelivery(m.cfg.Events, m.cfg.OnCaptureDequeued)().(captureBatch)
	if first.closed || len(first.events) != 32 || len(dequeued) != 32 {
		t.Fatalf("first batch: %d events, %d reported dequeued, closed=%t", len(first.events), len(dequeued), first.closed)
	}
	next := m.ingest(first.events, first.closed)
	last := next().(captureBatch)
	if !last.closed || len(last.events) != 3 || !slices.Equal(want, dequeued) {
		t.Fatalf("last batch: %d events, dequeued %v, closed=%t", len(last.events), dequeued, last.closed)
	}
}
