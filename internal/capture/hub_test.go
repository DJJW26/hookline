package capture

import (
	"context"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestHubBoundsAndOrdersClearBetweenCaptures(t *testing.T) {
	first := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var order []string
	h := New(2, 8, func(d delivery.Delivery) {
		order = append(order, d.ID)
		if d.ID == "first" {
			close(first)
			<-release
		}
	}, nil)
	d := func(id string, bytes int) delivery.Delivery {
		return delivery.Delivery{ID: id, Body: make([]byte, bytes)}
	}
	if !h.Offer(d("first", 1)) {
		t.Fatal("first capture rejected")
	}
	<-first
	if !h.Offer(d("before", 6)) || h.Offer(d("too many bytes", 3)) {
		t.Fatal("ingress byte budget was not enforced")
	}
	cleared := make(chan error, 1)
	go func() { cleared <- h.Barrier(func() { order = append(order, "clear") }) }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		h.mu.Lock()
		pending := h.barrierPending
		h.mu.Unlock()
		if pending {
			break
		}
		if err := ctx.Err(); err != nil {
			t.Fatal(err)
		}
		runtime.Gosched()
	}
	if !h.Offer(d("after", 2)) || h.Offer(d("too many entries", 0)) {
		t.Fatal("ingress queue entry budget was not enforced")
	}
	once.Do(func() { close(release) })
	if err := <-cleared; err != nil {
		t.Fatal(err)
	}
	if err := h.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if h.Offer(d("stopped", 0)) || !reflect.DeepEqual(order, []string{"first", "before", "clear", "after"}) {
		t.Fatalf("unexpected admission or delivery order: %v", order)
	}
}

type testSink struct {
	started chan struct{}
}

func (s testSink) Name() string { return "slow sink" }

func (s testSink) Deliver(ctx context.Context, _ delivery.Delivery) error {
	close(s.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestSlowSinkDoesNotBlockPrimaryAndReportsDrops(t *testing.T) {
	primary := make(chan struct{}, 3)
	sink := testSink{started: make(chan struct{})}
	drops := make(chan string, 1)
	h := New(1, 10, func(delivery.Delivery) { primary <- struct{}{} }, func(name string, dropped bool, _ error) {
		if dropped {
			drops <- name
		}
	}, sink)
	h.Offer(delivery.Delivery{ID: "first"})
	<-primary
	<-sink.started
	for _, id := range []string{"second", "third"} {
		if !h.Offer(delivery.Delivery{ID: id}) {
			t.Fatal("slow sink blocked primary admission")
		}
		<-primary
	}
	if name := <-drops; name != sink.Name() {
		t.Fatalf("drop attributed to %q", name)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = h.Stop(ctx)
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := h.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}
