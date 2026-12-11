package replay

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/sign"
)

var (
	// ErrEngineClosed reports that the engine no longer accepts jobs.
	ErrEngineClosed = errors.New("replay engine is closed")
	// ErrQueueFull reports that all active and waiting job slots are occupied.
	ErrQueueFull = errors.New("replay queue is full")
)

// Job describes a single replay. A positive Timeout covers waiting and sending.
// A Signer with a zero Time uses the time the job starts sending. Options apply
// after Signer and can override it. When Prepared is set, it supplies the
// request and signer. Delivery.ID still identifies the capture.
type Job struct {
	ID       uint64
	Delivery delivery.Delivery
	Target   string
	Signer   *sign.Params
	Timeout  time.Duration
	Options  []Option
	Prepared *PreparedRequest
}

// Outcome carries a job's result or error and its completion time.
type Outcome struct {
	JobID      uint64
	DeliveryID string
	Result     Result
	Err        error
	At         time.Time
}

// Engine owns a replay HTTP client and bounds the jobs using it. Use NewEngine
// to construct an Engine and Close when the owning session shuts down.
type Engine struct {
	client *http.Client
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex // Serializes admission with shutdown.
	jobs     sync.WaitGroup
	admitted chan struct{}
	active   chan struct{}
}

// NewEngine permits maxConcurrent sends and maxQueued additional waiting jobs.
// The default concurrency for non-positive inputs is four. A non-positive
// maxQueued allows only the active jobs.
func NewEngine(maxConcurrent, maxQueued int) *Engine {
	if maxConcurrent <= 0 {
		maxConcurrent = 4
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Engine{
		client:   newClient(),
		ctx:      ctx,
		cancel:   cancel,
		admitted: make(chan struct{}, maxConcurrent+max(0, maxQueued)),
		active:   make(chan struct{}, maxConcurrent),
	}
}

// Run admits a job and returns its outcome. The caller may cancel ctx while
// waiting or sending and must keep the job's input data unchanged until Run
// returns. A full queue returns ErrQueueFull immediately.
func (e *Engine) Run(ctx context.Context, job Job) (out Outcome) {
	out.JobID, out.DeliveryID = job.ID, job.Delivery.ID
	if err := e.admit(ctx); err != nil {
		out.Err = err
		out.At = time.Now()
		return out
	}
	defer func() {
		out.At = time.Now()
		<-e.admitted
		e.jobs.Done()
	}()
	if job.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, job.Timeout)
		defer cancel()
	}

	select {
	case e.active <- struct{}{}:
		defer func() { <-e.active }()
	case <-ctx.Done():
		out.Err = ctx.Err()
		return out
	case <-e.ctx.Done():
		out.Err = e.ctx.Err()
		return out
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(e.ctx, cancel)
	defer stop()
	if err := e.ctx.Err(); err != nil {
		out.Err = err
		return out
	}
	if err := ctx.Err(); err != nil {
		out.Err = err
		return out
	}

	prepared := job.Prepared
	if prepared == nil {
		var err error
		prepared, err = prepare(job.Target, job.Delivery, config{signing: job.Signer}, job.Options, false)
		if err != nil {
			out.Err = err
			return out
		}
	}
	out.Result, out.Err = prepared.send(ctx, e.client)
	return out
}

func (e *Engine) admit(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil {
		return ErrEngineClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case e.admitted <- struct{}{}:
		e.jobs.Add(1)
		return nil
	default:
		return ErrQueueFull
	}
}

// Close cancels all admitted jobs, waits for them, and releases the client's
// idle connections. It can be called concurrently or more than once.
func (e *Engine) Close() {
	e.mu.Lock()
	e.cancel()
	e.mu.Unlock()
	e.jobs.Wait()
	e.client.CloseIdleConnections()
}
