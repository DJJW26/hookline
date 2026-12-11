package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFixtureReplayPaymentIsCreditedOnce(t *testing.T) {
	const secret = "fixture-test-secret"
	t.Setenv("HOOKLINE_SIGN_SECRET", secret)
	var credit atomic.Int64
	var mu sync.Mutex
	processed := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		provided, err := hex.DecodeString(r.Header.Get("X-Razorpay-Signature"))
		if err != nil || !hmac.Equal(provided, mac.Sum(nil)) {
			w.WriteHeader(401)
			return
		}
		if r.Method != "POST" || r.URL.RequestURI() != "/test//webhooks/razorpay" {
			w.WriteHeader(404)
			return
		}
		var event struct {
			Event   string
			Payload struct {
				Payment struct {
					Entity struct{ Amount int64 }
				}
			}
		}
		id := r.Header.Get("X-Razorpay-Event-Id")
		if json.Unmarshal(body, &event) != nil || event.Event != "payment.captured" || id != "evt_hookline_test_capture" {
			w.WriteHeader(400)
			return
		}
		// This handler lives entirely in the test. Removing the event-ID
		// lookup credits the amount twice while both replies still say 204.
		mu.Lock()
		if !processed[id] {
			processed[id] = true
			credit.Add(event.Payload.Payment.Entity.Amount)
		}
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer server.Close()

	args := []string{"replay", "--file", "testdata/razorpay-payment-captured.json",
		"--target", server.URL + "/test//", "--sign", "razorpay", "--expect-status", "204"}
	for range 2 {
		var out bytes.Buffer
		if err := runFixture(args, &out); err != nil {
			t.Fatal(err)
		}
		if out.String() != "fixture replay matched HTTP 204\n" {
			t.Fatalf("unexpected output %q", out.String())
		}
	}
	if got := credit.Load(); got != 12500 {
		t.Fatalf("expected one credit of 12500, got %d", got)
	}
	var out bytes.Buffer
	if err := runFixture(append(args, "--duplicate-deliveries", "2", "--retry-delay", "1ms"), &out); err != nil {
		t.Fatal(err)
	}
	if credit.Load() != 12500 || out.String() != "fixture replay matched HTTP 204 across 3 deliveries\n" {
		t.Fatalf("duplicate simulation: credit=%d output=%q", credit.Load(), out.String())
	}
	args[len(args)-1] = "200"
	if err := runFixture(args, io.Discard); err == nil || !strings.Contains(err.Error(), "expected 200") {
		t.Fatalf("expected an HTTP status mismatch, got %v", err)
	}
}

func TestFixtureRetryResponses(t *testing.T) {
	for _, test := range []struct {
		name       string
		statuses   []int
		expected   string
		duplicates string
		wantSends  int
		wantError  string
	}{
		{name: "transient responses", statuses: []int{408, 429, 503, 204}, expected: "204", wantSends: 4},
		{name: "exhausted", statuses: []int{503}, expected: "204", wantSends: 5, wantError: "HTTP 503, expected 204"},
		{name: "client error", statuses: []int{400, 204}, expected: "204", wantSends: 1, wantError: "HTTP 400, expected 204"},
		{name: "redirect", statuses: []int{302, 204}, expected: "204", wantSends: 1, wantError: "HTTP 302, expected 204"},
		{name: "expected transient", statuses: []int{503, 204}, expected: "503", wantSends: 1},
		{name: "retry then duplicate", statuses: []int{503, 204, 204}, expected: "204", duplicates: "1", wantSends: 3},
		{name: "duplicate failure stops", statuses: []int{204, 204, 503, 204}, expected: "204", duplicates: "3", wantSends: 3, wantError: "duplicate delivery 2 of 3: fixture returned HTTP 503, expected 204"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var count atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := int(count.Add(1)) - 1
				if i >= len(test.statuses) {
					i = len(test.statuses) - 1
				}
				w.Header().Set("Location", "/redirect-must-not-be-followed")
				w.WriteHeader(test.statuses[i])
			}))
			defer server.Close()
			args := []string{"replay", "--file", "testdata/razorpay-payment-captured.json", "--target", server.URL,
				"--expect-status", test.expected, "--retry-attempts", "5", "--retry-delay", "1ms"}
			if test.duplicates != "" {
				args = append(args, "--duplicate-deliveries", test.duplicates)
			}
			var out bytes.Buffer
			err := runFixture(args, &out)
			if test.wantError == "" && err != nil || test.wantError != "" && (err == nil || !strings.Contains(err.Error(), test.wantError)) {
				t.Fatalf("unexpected error: %v", err)
			}
			if count.Load() != int64(test.wantSends) {
				t.Fatalf("got %d sends, want %d", count.Load(), test.wantSends)
			}
		})
	}
}

func TestFixtureRetriesPreserveBytesAndResign(t *testing.T) {
	secret := t.Name()
	t.Setenv("HOOKLINE_SIGN_SECRET", secret)
	var mu sync.Mutex
	var timestamps []string
	var bodies [][]byte
	var signatureFailure bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		timestamp := r.Header.Get("X-Webhook-Timestamp")
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(timestamp))
		mac.Write(body)
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("X-Webhook-Signature") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) ||
			r.Header.Get("X-Razorpay-Event-Id") != "evt_hookline_test_capture" || r.URL.RequestURI() != "/test//webhooks/razorpay" || r.Method != "POST" {
			signatureFailure = true
		}
		timestamps = append(timestamps, timestamp)
		bodies = append(bodies, body)
		if len(bodies) == 1 {
			w.WriteHeader(503)
		} else {
			w.WriteHeader(204)
		}
	}))
	defer server.Close()
	args := []string{"replay", "--file", "testdata/razorpay-payment-captured.json", "--target", server.URL + "/test//",
		"--sign", "cashfree", "--expect-status", "204", "--retry-attempts", "3", "--retry-delay", "2ms", "--duplicate-deliveries", "1"}
	if err := runFixture(args, io.Discard); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if signatureFailure || len(bodies) != 3 {
		t.Fatalf("bad requests: signatureFailure=%v, sends=%d", signatureFailure, len(bodies))
	}
	for i := 1; i < len(bodies); i++ {
		if !bytes.Equal(bodies[0], bodies[i]) || timestamps[i] == timestamps[i-1] {
			t.Fatal("each send must preserve body bytes and compute a fresh timestamped signature")
		}
	}
}

func TestFixtureRetryTransportFailure(t *testing.T) {
	var count atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) == 1 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	err := runFixture([]string{"replay", "--file", "testdata/razorpay-payment-captured.json", "--target", server.URL,
		"--expect-status", "204", "--retry-attempts", "2", "--retry-delay", "1ms"}, io.Discard)
	if err != nil || count.Load() != 2 {
		t.Fatalf("expected transport retry: err=%v requests=%d", err, count.Load())
	}
}

func TestFixtureRetryTimeoutIncludesBackoff(t *testing.T) {
	var count atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.WriteHeader(503)
	}))
	defer server.Close()
	start := time.Now()
	err := runFixture([]string{"replay", "--file", "testdata/razorpay-payment-captured.json", "--target", server.URL,
		"--retry-attempts", "5", "--retry-delay", "5s", "--timeout", "100ms"}, io.Discard)
	if err == nil || err.Error() != "fixture replay timed out" || count.Load() != 1 || time.Since(start) > 3*time.Second {
		t.Fatalf("timeout must cancel backoff: err=%v requests=%d", err, count.Load())
	}
}

func TestFixtureRetryBackoffDoubles(t *testing.T) {
	var mu sync.Mutex
	var received []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, time.Now())
		mu.Unlock()
		w.WriteHeader(503)
	}))
	defer server.Close()
	err := runFixture([]string{"replay", "--file", "testdata/razorpay-payment-captured.json", "--target", server.URL,
		"--retry-attempts", "4", "--retry-delay", "10ms"}, io.Discard)
	if err == nil {
		t.Fatal("expected exhausted retries")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 4 {
		t.Fatalf("expected four requests, got %d", len(received))
	}
	// Check lower bounds only: scheduler and transport latency may increase
	// these intervals, but no retry may arrive before its backoff expires.
	for i := 1; i < len(received); i++ {
		minimum := 10 * time.Millisecond * time.Duration(1<<uint(i-1))
		if elapsed := received[i].Sub(received[i-1]); elapsed < minimum {
			t.Fatalf("retry %d waited %s, want at least %s", i, elapsed, minimum)
		}
	}
}

func TestFixtureRetryValidation(t *testing.T) {
	for _, flags := range [][]string{
		{"--retry-attempts", "0"}, {"--retry-attempts", "6"}, {"--retry-delay", "0"}, {"--retry-delay", "6s"},
		{"--duplicate-deliveries", "-1"}, {"--duplicate-deliveries", "5"}, {"--duplicate-deliveries", "1", "--expect-status", "503"},
	} {
		args := append([]string{"replay", "--file", "does-not-exist.json", "--target", "http://127.0.0.1:1"}, flags...)
		if err := runFixture(args, io.Discard); err == nil || strings.Contains(err.Error(), "does-not-exist") {
			t.Fatalf("expected flag validation for %v, got %v", flags, err)
		}
	}
}

func TestFixtureReplayRejectsNonLoopback(t *testing.T) {
	args := []string{"replay", "--file", "unused.json", "--target", "https://example.invalid"}
	if err := runFixture(args, io.Discard); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("expected a loopback validation error, got %v", err)
	}
}

func TestFixtureReplayRequiresExplicitBody(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	for _, test := range []struct {
		name      string
		bodyField string
	}{
		{name: "missing"},
		{name: "null", bodyField: `,"body":null`},
		{name: "empty string", bodyField: `,"body":""`},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fixture.json")
			raw := `{"version":1,"method":"POST","path":"/webhook"` + test.bodyField + "}"
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			before := requests.Load()
			err := runFixture([]string{"replay", "--file", path, "--target", server.URL, "--expect-status", "202"}, io.Discard)
			if test.name == "empty string" {
				if err != nil || requests.Load() != before+1 {
					t.Fatalf("expected one successful empty-body request, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "body") || requests.Load() != before {
				t.Fatalf("expected a body validation error before sending a request, got %v", err)
			}
		})
	}
}
