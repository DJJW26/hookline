package listener

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestForwardPreservesCaptureAndReturnsDownstreamResponse(t *testing.T) {
	requestBody := []byte{0, 0xff, 13, 10}
	responseBody := []byte{0xff, 0, 10}
	admitted := make(chan delivery.Delivery, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(admitted) != 1 {
			t.Error("request reached target before capture admission")
		}
		got, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(got, requestBody) || r.Method != "REPORT" ||
			r.RequestURI != "/base/a%2fb?foo=%2B&foo=+" {
			t.Errorf("target request %s %q, body %v, read error %v", r.Method, r.RequestURI, got, err)
		}
		if r.Header.Get("X-Webhook-Signature") != "test-signature" ||
			r.Header.Get("X-Hookline-Forwarded") != "1" ||
			r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Connection-Only") != "" {
			t.Errorf("unexpected downstream request headers: %v", r.Header)
		}
		w.Header().Set("X-Hookline-ID", "substituted")
		w.Header().Set("Set-Cookie", "test=1")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write(responseBody)
	}))
	defer target.Close()
	l := probeStart(t, &probeCapture{}, Config{
		Status: http.StatusCreated, ForwardTarget: target.URL + "/base/",
		Admit: func(d delivery.Delivery) bool { admitted <- d; return true },
	})
	req, err := http.NewRequestWithContext(t.Context(), "REPORT", l.URL()+"/a%2fb?foo=%2B&foo=+", bytes.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Webhook-Signature", "test-signature")
	req.Header.Set("X-Forwarded-For", "192.0.2.1")
	req.Header.Set("Connection", "X-Connection-Only")
	req.Header.Set("X-Connection-Only", "transport-specific")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil || !bytes.Equal(got, responseBody) || resp.StatusCode != http.StatusUnprocessableEntity ||
		resp.Header.Get("Content-Type") != "application/octet-stream" || resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("forwarded response %s, headers %v, body %v, read error %v", resp.Status, resp.Header, got, err)
	}
	d := <-admitted
	if d.ID == "" || d.ID != resp.Header.Get("X-Hookline-ID") || !bytes.Equal(d.Body, requestBody) ||
		d.URL() != "/a%2fb?foo=%2B&foo=+" || !d.Forwarding || d.ResponseStatus != 0 {
		t.Fatalf("original capture %+v, response ID %q", d, resp.Header.Get("X-Hookline-ID"))
	}
}

func TestForwardBoundsFailuresAndDoesNotFollowRedirects(t *testing.T) {
	var calls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/another-handler", http.StatusTemporaryRedirect)
		case "/oversized":
			_, _ = io.Copy(w, strings.NewReader(strings.Repeat("x", maxForwardResponseBytes+1)))
		default:
			t.Errorf("unexpected downstream call to %s", r.URL.Path)
		}
	}))
	defer target.Close()
	captures := &probeCapture{}
	l := probeStart(t, captures, Config{ForwardTarget: target.URL, MaxBodyBytes: 4})
	for _, tc := range []struct {
		path, body string
		status     int
		calls      int32
		truncated  bool
		reentry    bool
	}{
		{path: "/redirect", status: http.StatusTemporaryRedirect, calls: 1},
		{path: "/oversized", status: http.StatusBadGateway, calls: 2},
		{path: "/partial", body: "12345", status: http.StatusRequestEntityTooLarge, calls: 2, truncated: true},
		{path: "/loop", status: http.StatusLoopDetected, calls: 2, reentry: true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, l.URL()+tc.path, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if tc.reentry {
				req.Header.Set(forwardMarkerHeader, "1")
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.status || resp.Header.Get("Location") != "" || calls.Load() != tc.calls {
				t.Errorf("response %s, location %q, downstream calls %d; want %d, no location, %d calls",
					resp.Status, resp.Header.Get("Location"), calls.Load(), tc.status, tc.calls)
			}
			d, ok := captures.findByPath(tc.path)
			if !ok || !d.Forwarding || d.Truncated != tc.truncated || d.ID != resp.Header.Get("X-Hookline-ID") {
				t.Errorf("capture %+v, present %v, response ID %q", d, ok, resp.Header.Get("X-Hookline-ID"))
			}
		})
	}
}

func TestForwardDeadlineAndCapacity(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer target.Close()
	l, err := Bind(Config{ForwardTarget: target.URL})
	if err != nil {
		t.Fatal(err)
	}
	l.forward.client.Timeout = 100 * time.Millisecond
	l.Serve()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = l.Stop(ctx)
	})
	status := func() int {
		t.Helper()
		resp, err := http.Get(l.URL())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	for range maxConcurrentForwards {
		l.forward.active <- struct{}{}
	}
	if got := status(); got != http.StatusServiceUnavailable {
		t.Errorf("forwarding at capacity returned %d, want 503", got)
	}
	for range maxConcurrentForwards {
		<-l.forward.active
	}
	if got := status(); got != http.StatusGatewayTimeout {
		t.Errorf("slow forward returned %d, want 504", got)
	}
}

func TestForwardRejectsNonLoopbackTargetsAndListenerPort(t *testing.T) {
	for _, target := range []string{
		"http://localhost:3000", "http://192.0.2.1:3000", "http://user:pass@127.0.0.1:3000",
		"http://127.0.0.1:3000/?x=1", "http://127.0.0.1:0",
	} {
		if _, err := newForwarder(target); err == nil {
			t.Errorf("accepted target %q", target)
		}
	}
	for _, target := range []string{"http://127.0.0.1:3000", "https://[::1]:3000"} {
		if _, err := newForwarder(target); err != nil {
			t.Errorf("rejected target %q: %v", target, err)
		}
	}
	l, err := Bind(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l, err := Bind(Config{Port: l.Port(), ForwardTarget: l.URL()}); err == nil {
		_ = l.Stop(t.Context())
		t.Fatal("accepted the capture listener as a forward target")
	} else if !strings.Contains(err.Error(), "different port") {
		t.Fatal(err)
	}
}
