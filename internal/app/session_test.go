package app_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/app"
	"github.com/DJJW26/hookline/internal/capture"
	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/store"
)

func TestForwardingSessionRetainsTheCapture(t *testing.T) {
	requestBody := []byte{0, 0xff, '\r', '\n', 'x'}
	responseBody := []byte{0xff, 0, '\n'}
	const requestURI = "/events/a%2fb?source=%2B&source=+"
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, requestBody) || r.Method != http.MethodPost ||
			r.RequestURI != "/receiver"+requestURI || r.Header.Get("X-Webhook-Signature") != "test-signature" {
			t.Errorf("unexpected forwarded request: %s %q, headers %v, body %v, read error %v",
				r.Method, r.RequestURI, r.Header, body, err)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write(responseBody)
	}))
	defer target.Close()
	opts := app.Options{
		DataDir: t.TempDir(), Overrides: map[string]string{"bind": "127.0.0.1", "port": "0"},
		ForwardTarget: target.URL + "/receiver/",
	}
	s, err := app.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	defer func() { _ = s.Close(ctx) }()
	// Forwarding delegates the response even after the normal capture status changes.
	if err := s.SetStatus(http.StatusCreated); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL()+requestURI, bytes.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Webhook-Signature", "test-signature")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	id := resp.Header.Get("X-Hookline-ID")
	if readErr != nil || resp.StatusCode != http.StatusUnprocessableEntity || id == "" || !bytes.Equal(body, responseBody) ||
		resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("forwarded response %s with ID %q and body %q, read error %v", resp.Status, id, body, readErr)
	}
	select {
	case event := <-s.Events():
		s.Dequeued(event)
		d := event.Delivery
		if d.ID != id || d.ResponseStatus != 0 || !d.Forwarding || !bytes.Equal(d.Body, requestBody) ||
			d.URL() != requestURI || event.HistoryError != nil {
			t.Fatalf("unexpected capture event: %+v", event)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	meta, err := store.Inspect(opts.DataDir, id, 1)
	if err != nil || len(meta.Captures) != 1 || !meta.Captures[0].Forwarding || meta.Captures[0].ResponseStatus != 0 {
		t.Fatalf("unexpected capture metadata: %+v, error %v", meta, err)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	opts.ForwardTarget = ""
	reopened, err := app.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close(ctx) }()
	history, warnings := reopened.InitialHistory()
	if len(warnings) != 0 || len(history.Deliveries) != 1 ||
		!history.Deliveries[0].Forwarding || history.Deliveries[0].ResponseStatus != 0 || history.Deliveries[0].ID != id {
		t.Fatalf("unexpected reopened history: %+v, warnings: %v", history, warnings)
	}
	saved := history.Deliveries[0]
	if !bytes.Equal(saved.Body, requestBody) || saved.URL() != requestURI ||
		http.Header(saved.Headers).Get("X-Webhook-Signature") != "test-signature" {
		t.Fatalf("reopened capture changed the original request: %+v", saved)
	}
}

func TestHeadlessSession(t *testing.T) {
	const body = `{"kind":"order.created"}`
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, err := io.ReadAll(r.Body)
		if err != nil || string(got) != body || r.Method != http.MethodPost || r.URL.RequestURI() != "/events?source=test" {
			http.Error(w, "unexpected replay", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "private response contents")
	}))
	defer target.Close()
	opts := app.Options{DataDir: t.TempDir(), Overrides: map[string]string{"port": "0"}}
	s, err := app.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	closeSession := func(s *app.Session) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Error(err)
		}
	}
	defer closeSession(s)
	if err := s.SetTarget(target.URL); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus(http.StatusAccepted); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL()+"/events?source=test", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, readErr := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	id := resp.Header.Get("X-Hookline-ID")
	if readErr != nil || resp.StatusCode != http.StatusAccepted || id == "" {
		t.Fatalf("capture acknowledgement = %s, ID %q, body read error %v", resp.Status, id, readErr)
	}

	var event capture.Event
	select {
	case received, ok := <-s.Events():
		if !ok {
			t.Fatal("capture events closed before delivery")
		}
		event = received
		s.Dequeued(event)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if event.HistoryError != nil || event.Delivery.ID != id || string(event.Delivery.Body) != body {
		t.Fatalf("unexpected capture event: %+v", event)
	}
	result, err := s.Replay(ctx, s.Target(), event.Delivery)
	if err != nil {
		t.Fatal(err)
	}
	if result.StatusCode != http.StatusAccepted || string(result.Body) != "private response contents" {
		t.Fatalf("unexpected live replay response: %+v", result)
	}
	closeSession(s)

	raw, err := os.ReadFile(filepath.Join(opts.DataDir, "hookline.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), target.URL) || strings.Contains(string(raw), "private response contents") {
		t.Fatal("the replay history retained a target or response body")
	}
	reopened, err := app.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession(reopened)
	page, warnings := reopened.InitialHistory()
	if len(warnings) != 0 || len(page.Deliveries) != 1 || page.Deliveries[0].ID != id || reopened.Target() != target.URL {
		t.Fatalf("unexpected reopened session: history length %d, target %q, warnings %v", len(page.Deliveries), reopened.Target(), warnings)
	}
	if len(page.Attempts) != 1 || page.Attempts[0].DeliveryID != id || page.Attempts[0].StatusCode != http.StatusAccepted {
		t.Fatalf("unexpected replay history: %+v", page.Attempts)
	}
}

func TestClearPreventsInFlightReplayFromReturningToHistory(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
			w.WriteHeader(http.StatusAccepted)
		case <-r.Context().Done():
		}
	}))
	defer target.Close()
	opts := app.Options{DataDir: t.TempDir(), Overrides: map[string]string{"port": "0"}}
	s, err := app.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	closeSession := func(session *app.Session) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := session.Close(ctx); err != nil {
			t.Error(err)
		}
	}
	defer closeSession(s)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	job := replay.Job{Target: target.URL, Delivery: delivery.Delivery{ID: "cleared", Method: http.MethodPost, Path: "/test"}}
	outcomes := make(chan replay.Outcome, 1)
	go func() { outcomes <- s.RunReplay(ctx, 0, job) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if generation, err := s.Clear(); err != nil || generation != 1 {
		t.Fatalf("clear generation = %d, error = %v", generation, err)
	}
	close(release)
	outcome := <-outcomes
	if outcome.Err != nil || outcome.Result.StatusCode != http.StatusAccepted {
		t.Fatalf("in-flight replay = %+v", outcome)
	}
	if stale := s.RunReplay(ctx, 0, job); !errors.Is(stale.Err, context.Canceled) {
		t.Fatalf("stale replay = %+v", stale)
	}
	select {
	case <-entered:
		t.Fatal("stale job reached the receiver")
	default:
	}
	closeSession(s)
	reopened, err := app.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession(reopened)
	page, _ := reopened.InitialHistory()
	if len(page.Attempts) != 0 {
		t.Fatalf("old attempt returned after clear: %+v", page.Attempts)
	}
}
