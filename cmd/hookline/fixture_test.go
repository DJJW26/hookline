package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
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
	args[len(args)-1] = "200"
	if err := runFixture(args, io.Discard); err == nil || !strings.Contains(err.Error(), "expected 200") {
		t.Fatalf("expected an HTTP status mismatch, got %v", err)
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
