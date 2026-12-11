package replay

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/sign"
)

func TestEngineBoundsConcurrency(t *testing.T) {
	const jobs = 10
	var active atomic.Int32
	started := make(chan struct{}, jobs)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n := active.Add(1); n > 2 {
			t.Errorf("receiver saw %d concurrent requests, want at most 2", n)
		}
		defer active.Add(-1)
		started <- struct{}{}
		select {
		case <-release:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	engine := NewEngine(2, jobs-2)
	defer engine.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	outcomes := make(chan Outcome, jobs)
	for id := uint64(1); id <= jobs; id++ {
		go func() {
			job := engineJob(srv.URL)
			job.ID = id
			job.Delivery.ID = strconv.FormatUint(id, 10)
			outcomes <- engine.Run(ctx, job)
		}()
	}
	for range 2 {
		awaitEngineTest(t, started)
	}
	waitForAdmitted(t, engine, jobs)
	if rejected := engine.Run(ctx, engineJob(srv.URL)); !errors.Is(rejected.Err, ErrQueueFull) {
		t.Fatalf("over-capacity job error = %v, want %v", rejected.Err, ErrQueueFull)
	}
	// Release requests one at a time. Each time a slot opens, another job can start.
	for range jobs - 2 {
		select {
		case release <- struct{}{}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		awaitEngineTest(t, started)
	}
	close(release)

	completed := make(map[uint64]bool)
	for range jobs {
		out := awaitEngineTest(t, outcomes)
		if out.Err != nil || out.Result.StatusCode != http.StatusNoContent {
			t.Fatalf("job %d outcome = %+v", out.JobID, out)
		}
		if out.JobID < 1 || out.JobID > jobs || out.DeliveryID != strconv.FormatUint(out.JobID, 10) || out.At.IsZero() || completed[out.JobID] {
			t.Errorf("unexpected outcome metadata: %+v", out)
		}
		completed[out.JobID] = true
	}
}

func TestEngineCancelsWaitingAndActiveJobs(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{}, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer srv.Close()
	engine := NewEngine(1, 1)
	defer engine.Close()
	job := engineJob(srv.URL)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	active := make(chan Outcome, 1)
	go func() { active <- engine.Run(ctx, job) }()
	awaitEngineTest(t, started)

	queuedCtx, cancelQueued := context.WithCancel(t.Context())
	defer cancelQueued()
	queued := make(chan Outcome, 1)
	go func() { queued <- engine.Run(queuedCtx, job) }()
	waitForAdmitted(t, engine, 2)
	cancelQueued()
	if out := awaitEngineTest(t, queued); !errors.Is(out.Err, context.Canceled) {
		t.Fatalf("queued job error = %v, want %v", out.Err, context.Canceled)
	}
	timed := job
	timed.Timeout = 20 * time.Millisecond
	if out := engine.Run(t.Context(), timed); !errors.Is(out.Err, context.DeadlineExceeded) {
		t.Fatalf("queued timeout error = %v, want %v", out.Err, context.DeadlineExceeded)
	}

	cancel()
	if out := awaitEngineTest(t, active); !errors.Is(out.Err, context.Canceled) {
		t.Fatalf("active job error = %v, want %v", out.Err, context.Canceled)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("receiver saw %d requests, want only the active job", n)
	}

	go func() { active <- engine.Run(t.Context(), job) }()
	awaitEngineTest(t, started)
	go func() { queued <- engine.Run(t.Context(), job) }()
	waitForAdmitted(t, engine, 2)
	closed := make(chan struct{})
	go func() {
		engine.Close()
		close(closed)
	}()
	awaitEngineTest(t, closed)
	for _, outcomes := range []chan Outcome{active, queued} {
		if out := awaitEngineTest(t, outcomes); !errors.Is(out.Err, context.Canceled) {
			t.Errorf("job error after engine shutdown = %v, want %v", out.Err, context.Canceled)
		}
	}
	if out := engine.Run(t.Context(), job); !errors.Is(out.Err, ErrEngineClosed) {
		t.Errorf("job error after shutdown = %v, want %v", out.Err, ErrEngineClosed)
	}
}

func TestEngineAppliesSigningOption(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Stripe-Signature"); got != "t=123,v1=6655450924e457ba926b0b00f775eac008269771479b0a1e6d75a616120ec386" {
			t.Errorf("received signature %q", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	engine := NewEngine(1, 0)
	defer engine.Close()
	job := engineJob(srv.URL)
	job.Signer = &sign.Params{Provider: "stripe"}
	job.Options = []Option{WithSigning(sign.Params{Provider: "stripe", Secret: "demo", Time: time.Unix(123, 0)})}
	if out := engine.Run(t.Context(), job); out.Err != nil || out.Result.StatusCode != http.StatusNoContent {
		t.Fatalf("signed outcome = %+v", out)
	}
}

func engineJob(target string) Job {
	return Job{Target: target, Delivery: delivery.Delivery{Method: http.MethodGet, Path: "/hook"}}
}

func awaitEngineTest[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for replay engine")
	}
	var zero T
	return zero
}

func waitForAdmitted(t *testing.T, engine *Engine, n int) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	timeout := time.After(5 * time.Second)
	for len(engine.admitted) != n {
		select {
		case <-ticker.C:
		case <-timeout:
			t.Fatalf("engine admitted %d jobs, want %d", len(engine.admitted), n)
		}
	}
}
