package app

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/DJJW26/hookline/internal/capture"
	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/store"
)

const (
	captureQueueEntries   = 1024
	captureQueueBodyBytes = 64 << 20
)

// listenerLogCounter records net/http diagnostics without writing to the TUI.
type listenerLogCounter struct {
	atomic.Int64
	log *slog.Logger
}

func (c *listenerLogCounter) Write(p []byte) (int, error) {
	c.Add(1)
	diagnostic(c.log, "http_server_diagnostic")
	return len(p), nil
}

func diagnostic(logger *slog.Logger, event string) {
	if logger != nil {
		logger.Warn(event)
	}
}

// captureHistory serializes append-and-enqueue with clear so a queued
// delivery always belongs to the same generation as its history write.
type captureHistory struct {
	mu            sync.Mutex
	store         *store.Store
	events        chan capture.Event
	bodyBudget    int64
	queuedBytes   atomic.Int64
	closing       atomic.Bool
	generation    uint64
	dropped       atomic.Int64
	writeFailures atomic.Int64
	log           *slog.Logger
}

func (h *captureHistory) record(d delivery.Delivery) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing.Load() {
		return
	}
	err := h.store.Append(d)
	if err != nil {
		h.writeFailures.Add(1)
		diagnostic(h.log, "history_append_failed")
	} else if h.log != nil {
		h.log.Debug("delivery_saved", "bytes", len(d.Body), "status", d.ResponseStatus)
	}
	// Include the backing capacity because truncation can leave a small
	// slice sharing a larger allocation. This budget covers only the
	// channel, so it is released as the UI drains each event into a batch.
	if h.bodyBudget <= 0 {
		h.bodyBudget = captureQueueBodyBytes
	}
	bodyBytes := int64(cap(d.Body))
	if bodyBytes > h.bodyBudget-h.queuedBytes.Load() {
		h.dropped.Add(1)
		return
	}
	h.queuedBytes.Add(bodyBytes)
	select {
	case h.events <- capture.Event{Delivery: d, HistoryError: err, HistoryGeneration: h.generation}:
	default:
		h.queuedBytes.Add(-bodyBytes)
		h.dropped.Add(1)
	}
}

func (h *captureHistory) dequeued(event capture.Event) {
	h.queuedBytes.Add(-int64(cap(event.Delivery.Body)))
}

func (h *captureHistory) recordReplay(generation uint64, attempt delivery.ReplayAttempt) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing.Load() || generation != h.generation {
		return
	}
	if err := h.store.AppendReplay(attempt); err != nil {
		h.writeFailures.Add(1)
		diagnostic(h.log, "replay_history_append_failed")
	}
}

func (h *captureHistory) clear() (uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing.Load() {
		return h.generation, errors.New("history is closing")
	}
	if err := h.store.Clear(); err != nil {
		diagnostic(h.log, "history_clear_failed")
		return h.generation, err
	}
	h.generation++
	return h.generation, nil
}

// shutdown blocks new history operations and closes the history after any
// operation already holding the lock. If the deadline expires, the close
// can finish in the background while the caller proceeds with process exit.
func (h *captureHistory) shutdown(ctx context.Context, beforeClose func()) error {
	h.closing.Store(true)
	closed := make(chan error, 1)
	go func() {
		beforeClose()
		h.mu.Lock()
		defer h.mu.Unlock()
		var err error
		if h.store != nil {
			err = h.store.Close()
		}
		close(h.events)
		closed <- err
	}()
	select {
	case err := <-closed:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
