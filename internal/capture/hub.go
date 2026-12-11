// Package capture queues accepted deliveries and fans them out to sinks.
package capture

import (
	"context"
	"errors"
	"sync"

	"github.com/DJJW26/hookline/internal/delivery"
)

// Sink receives captures on its own worker. Workers may run concurrently,
// so each sink treats delivery bodies and headers as read-only.
type Sink interface {
	Name() string
	Deliver(context.Context, delivery.Delivery) error
}

type job struct {
	delivery delivery.Delivery
	barrier  func()
}

type worker struct {
	sink  Sink
	queue chan delivery.Delivery
	bytes int64
}

type Hub struct {
	mu             sync.Mutex
	queue          chan job
	pending        int
	bytes          int64
	maxEntries     int
	maxBytes       int64
	stopped        bool
	barrierPending bool
	primary        func(delivery.Delivery)
	report         func(name string, dropped bool, err error)
	sinks          []*worker
	done           chan struct{}
	cancel         context.CancelFunc
}

// New starts a serial primary sink and independently bounded optional
// sinks. report can be called concurrently and must return promptly.
func New(entries int, bytes int64, primary func(delivery.Delivery), report func(string, bool, error), sinks ...Sink) *Hub {
	entries, bytes = max(1, entries), max(1, bytes)
	ctx, cancel := context.WithCancel(context.Background())
	h := &Hub{
		queue: make(chan job, entries+1), maxEntries: entries, maxBytes: bytes,
		primary: primary, report: report, done: make(chan struct{}), cancel: cancel,
	}
	var group sync.WaitGroup
	for _, sink := range sinks {
		w := &worker{sink: sink, queue: make(chan delivery.Delivery, entries)}
		h.sinks = append(h.sinks, w)
		group.Add(1)
		go func() {
			defer group.Done()
			h.runSink(ctx, w)
		}()
	}
	go func() {
		h.run()
		group.Wait()
		cancel()
		close(h.done)
	}()
	return h
}

// Offer admits one delivery without waiting for storage or any sink.
func (h *Hub) Offer(d delivery.Delivery) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	size := bodyBytes(d)
	if h.stopped || h.pending >= h.maxEntries || size > h.maxBytes-h.bytes {
		return false
	}
	h.pending++
	h.bytes += size
	h.queue <- job{delivery: d}
	return true
}

// Barrier runs fn after previously admitted primary deliveries and before
// later ones. A reserved slot prevents a full ingress queue from blocking
// insertion of a clear request.
func (h *Hub) Barrier(fn func()) error {
	h.mu.Lock()
	if h.stopped || h.barrierPending {
		h.mu.Unlock()
		return errors.New("capture pipeline is busy or closing")
	}
	h.barrierPending = true
	done := make(chan struct{})
	h.queue <- job{barrier: func() {
		fn()
		h.mu.Lock()
		h.barrierPending = false
		h.mu.Unlock()
		close(done)
	}}
	h.mu.Unlock()
	<-done
	return nil
}

func (h *Hub) run() {
	for item := range h.queue {
		if item.barrier != nil {
			item.barrier()
			continue
		}
		size := bodyBytes(item.delivery)
		h.mu.Lock()
		h.pending--
		h.bytes -= size
		h.mu.Unlock()
		h.primary(item.delivery)
		for _, w := range h.sinks {
			h.mu.Lock()
			dropped := len(w.queue) == cap(w.queue) || size > h.maxBytes-w.bytes
			if !dropped {
				w.bytes += size
				w.queue <- item.delivery
			}
			h.mu.Unlock()
			if dropped && h.report != nil {
				h.report(w.sink.Name(), true, nil)
			}
		}
	}
	for _, w := range h.sinks {
		close(w.queue)
	}
}

func (h *Hub) runSink(ctx context.Context, w *worker) {
	for d := range w.queue {
		h.mu.Lock()
		w.bytes -= bodyBytes(d)
		h.mu.Unlock()
		if ctx.Err() != nil {
			continue
		}
		if err := w.sink.Deliver(ctx, d); err != nil && h.report != nil {
			h.report(w.sink.Name(), false, err)
		}
	}
}

// Stop rejects new work and gives accepted work until ctx to drain.
func (h *Hub) Stop(ctx context.Context) error {
	h.mu.Lock()
	if !h.stopped {
		h.stopped = true
		close(h.queue)
	}
	h.mu.Unlock()
	select {
	case <-h.done:
		return nil
	case <-ctx.Done():
		h.cancel()
		return ctx.Err()
	}
}

func bodyBytes(d delivery.Delivery) int64 {
	size := int64(cap(d.Body)) + int64(len(d.Path)+len(d.Query)+len(d.Method))
	for name, values := range d.Headers {
		size += int64(len(name))
		for _, value := range values {
			size += int64(len(value))
		}
	}
	return size
}
