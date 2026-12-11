package replay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

// Edge-case probes: redirect handling, timeouts, trailing-slash targets,
// duplicate header forwarding, and curl export quoting corners.

func TestDoRedirectBehavior(t *testing.T) {
	var redirected atomic.Int32
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer final.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, final.URL+"/elsewhere", http.StatusFound)
	}))
	defer redirector.Close()

	d := delivery.Delivery{Method: "POST", Path: "/here", Body: []byte("{}")}
	res, err := Do(context.Background(), redirector.URL, d)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusFound {
		t.Errorf("replay status = %d, want %d", res.StatusCode, http.StatusFound)
	}
	if n := redirected.Load(); n != 0 {
		t.Errorf("redirect destination received %d requests, want 0", n)
	}
}

func TestDoHonorsInFlightCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	}))
	defer srv.Close()

	sendCtx, cancelSend := context.WithCancel(ctx)
	defer cancelSend()
	d := delivery.Delivery{Method: "GET", Path: "/slow"}
	done := make(chan error, 1)
	go func() {
		_, err := Do(sendCtx, srv.URL, d)
		done <- err
	}()
	select {
	case <-started:
		cancelSend()
	case err := <-done:
		t.Fatalf("replay returned before the request reached the server: %v", err)
	case <-ctx.Done():
		t.Fatal("request did not reach the server")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("replay with canceled context = %v, want context.Canceled", err)
		}
	case <-ctx.Done():
		t.Fatal("replay did not return after cancellation")
	}
}

func TestDoTrailingSlashAndPathTargets(t *testing.T) {
	var seenPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
	}))
	defer srv.Close()

	d := delivery.Delivery{Method: "POST", Path: "/hook", Body: []byte("{}")}
	if _, err := Do(context.Background(), srv.URL+"/", d); err != nil {
		t.Fatalf("trailing-slash target: %v", err)
	}
	if seenPath != "/hook" {
		t.Errorf("trailing slash: path = %q, want /hook", seenPath)
	}
	if _, err := Do(context.Background(), srv.URL+"/api", d); err != nil {
		t.Fatalf("target with path: %v", err)
	}
	if seenPath != "/api/hook" {
		t.Errorf("target with path: path = %q, want /api/hook", seenPath)
	}
	if _, err := Do(context.Background(), srv.URL+"/api//", d); err != nil {
		t.Fatalf("target with repeated trailing slashes: %v", err)
	}
	if seenPath != "/api//hook" {
		t.Errorf("target with repeated trailing slashes: path = %q, want /api//hook", seenPath)
	}
}

func TestDoReportsInterruptedResponseBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		_, _ = io.WriteString(w, "abc")
	}))
	defer srv.Close()
	d := delivery.Delivery{Method: http.MethodGet, Path: "/hook"}
	_, err := Do(t.Context(), srv.URL, d)
	if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.Contains(err.Error(), "HTTP 200") {
		t.Fatalf("replay error = %v, want an interrupted HTTP 200 response error", err)
	}
}

func TestValidateTargetRequiresHTTPBaseURL(t *testing.T) {
	d := delivery.Delivery{Method: "GET", Path: "/hook"}
	for _, target := range []string{"https://", "http://bad host", "ftp://example.invalid", "localhost:3000",
		"https://:443", "http://localhost:65536", "http://[localhost]", "http://::1"} {
		if err := ValidateTarget(target); err == nil {
			t.Errorf("ValidateTarget(%q) accepted an invalid base", target)
		}
		if _, err := Do(t.Context(), target, d); err == nil || !strings.Contains(err.Error(), "replay target") {
			t.Errorf("Do(%q) = %v, want replay target validation error", target, err)
		}
		if got := ToCurl(target, d); !strings.HasPrefix(got, "# cURL export unavailable:") {
			t.Errorf("ToCurl(%q) produced executable output %q", target, got)
		}
	}
	for _, target := range []string{"", "http://localhost:3000/api", "https://[::1]:443/base", "https://[fe80::1%25eth0]/base"} {
		if err := ValidateTarget(target); err != nil {
			t.Errorf("ValidateTarget(%q) rejected valid target: %v", target, err)
		}
	}
	if _, err := Do(t.Context(), "", d); err == nil || !strings.Contains(err.Error(), "replay target is required") {
		t.Errorf("Do with no target = %v, want missing target error", err)
	}
	if got := ToCurl("", d); !strings.HasPrefix(got, "# cURL export unavailable:") {
		t.Errorf("ToCurl with no target produced executable output %q", got)
	}
}

func TestReplayAndCurlStripConnectionFields(t *testing.T) {
	received := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	d := delivery.Delivery{
		Method: "POST", Path: "/hook", Body: []byte("plain body"),
		Headers: map[string][]string{
			"Connection": {"keep-alive, X-Hop-One", " X-Hop-Two"},
			"connection": {"x-hop-three"},
			"Keep-Alive": {"timeout=5"},
			"Trailer":    {"X-Trailer"},
			"X-Hop-One":  {"one"}, "X-Hop-Two": {"two"}, "X-Hop-Three": {"three"},
			"Accept-Encoding": {"gzip"}, "Proxy-Connection": {"close"},
			"X-End-To-End": {"ordinary"},
		},
	}
	if _, err := Do(t.Context(), srv.URL, d); err != nil {
		t.Fatal(err)
	}
	headers := <-received
	command := ToCurl(srv.URL, d)
	for name := range d.Headers {
		if name == "X-End-To-End" {
			continue
		}
		if values := headers.Values(name); len(values) > 0 {
			t.Errorf("replay forwarded %s: %q", name, values)
		}
		if strings.Contains(strings.ToLower(command), "'"+strings.ToLower(name)+":") {
			t.Errorf("cURL forwarded %s: %s", name, command)
		}
	}
	if headers.Get("X-End-To-End") != "ordinary" ||
		!strings.Contains(command, "-H 'X-End-To-End: ordinary'") ||
		!strings.Contains(command, "-H 'Content-Type:'") {
		t.Fatalf("expected a preserved regular header and no invented Content-Type: %v, %s", headers, command)
	}
}

func TestTargetsWithQueryOrFragmentCannotReplayOrExport(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer srv.Close()
	d := delivery.Delivery{Method: "POST", Path: "/hook", Query: "n=1"}
	for _, suffix := range []string{"?tenant=demo", "?", "#section", "#"} {
		t.Run(suffix, func(t *testing.T) {
			target := srv.URL + "/api" + suffix
			if _, err := Do(t.Context(), target, d); err == nil || !strings.Contains(err.Error(), "without a query or fragment") {
				t.Fatalf("replay error = %v, want an invalid base URL error", err)
			}
			if got := ToCurl(target, d); !strings.HasPrefix(got, "# cURL export unavailable:") {
				t.Fatalf("invalid target produced executable output %q", got)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("receiver saw %d requests, want zero", calls.Load())
	}
}

func TestDoForwardsDuplicateHeaders(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Values("X-Multi")
	}))
	defer srv.Close()

	d := delivery.Delivery{
		Method:  "POST",
		Path:    "/d",
		Headers: map[string][]string{"X-Multi": {"one", "two"}},
		Body:    []byte("{}"),
	}
	if _, err := Do(context.Background(), srv.URL, d); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("duplicate headers forwarded %v", got)
	}
}

func TestToCurlQuotingCorners(t *testing.T) {
	d := delivery.Delivery{
		Method: "POST",
		Path:   "/q?name=O'Brien & Co",
		Headers: map[string][]string{
			"X-Note": {"it's quoted"},
		},
		Body: []byte(`{"s":"single ' and \" double"}`),
	}
	got := ToCurl("http://localhost:4040", d)
	for _, want := range []string{
		"curl --globoff --path-as-is -X 'POST'",
		`'http://localhost:4040/q?name=O'\''Brien & Co'`,
		`'X-Note: it'\''s quoted'`,
		`'{"s":"single '\'' and \" double"}'`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ToCurl missing %q in:\n%s", want, got)
		}
	}
}

func TestToCurlGetWithEmptyAndOddBodies(t *testing.T) {
	get := delivery.Delivery{Method: "GET", Path: "/g"}
	if got := ToCurl("http://x", get); strings.Contains(got, "--data-binary") {
		t.Errorf("GET with no body should omit data: %s", got)
	}
	// Body that looks like a flag must stay inside quotes.
	d := delivery.Delivery{Method: "POST", Path: "/f", Body: []byte("-rm -rf")}
	got := ToCurl("http://x", d)
	if !strings.Contains(got, "'-rm -rf'") {
		t.Errorf("flag-like body not quoted: %s", got)
	}
}

func TestToCurlUnicodeBody(t *testing.T) {
	d := delivery.Delivery{Method: "POST", Path: "/u", Body: []byte(`{"привет":"✨"}`)}
	got := ToCurl("http://x", d)
	if !strings.Contains(got, `{"привет":"✨"}`) {
		t.Errorf("unicode body mangled: %s", got)
	}
}
