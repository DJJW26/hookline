package replay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/listener"
	"github.com/DJJW26/hookline/internal/store"
)

// capturedReq snapshots everything the test server received.
type capturedReq struct {
	method  string
	path    string
	rawQ    string
	host    string
	headers http.Header
	body    []byte
}

func TestServerWideOptionsPreservesTargetAndCapturesHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	captures := make(chan delivery.Delivery, 1)
	ln, err := listener.Start(listener.Config{OnDelivery: func(d delivery.Delivery) { captures <- d }})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Stop(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodOptions, ln.URL(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.URL.Path = "*"
	req.Host = "tenant.example:8080"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("X-Hookline-ID") == "" {
		t.Fatal("server-wide OPTIONS did not reach the capture handler")
	}
	var captured delivery.Delivery
	select {
	case captured = <-captures:
	case <-ctx.Done():
		t.Fatal("listener did not capture OPTIONS *")
	}
	if captured.Method != http.MethodOptions || captured.Path != "*" || http.Header(captured.Headers).Get("Host") != req.Host {
		t.Fatalf("unexpected capture: %+v", captured)
	}
	target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s %s %s", r.Method, r.RequestURI, r.Host) // #nosec G705 -- The loopback test echoes request fields for byte-for-byte assertions.
	}))
	target.Config.DisableGeneralOptionsHandler = true
	target.Start()
	defer target.Close()
	res, err := Do(ctx, target.URL+"/api", captured)
	want := "OPTIONS * " + strings.TrimPrefix(target.URL, "http://")
	if err != nil || string(res.Body) != want {
		t.Fatalf("receiver got %q, error %v, want %q", res.Body, err, want)
	}
	if got := ToCurl(target.URL+"/api", captured); !strings.Contains(got, "--request-target '*'") || strings.Contains(got, req.Host) {
		t.Fatalf("cURL export did not preserve OPTIONS * with destination authority: %q", got)
	}
}

func TestBareQuerySurvivesCaptureHistoryAndReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	captures := make(chan delivery.Delivery, 1)
	ln, err := listener.Start(listener.Config{OnDelivery: func(d delivery.Delivery) { captures <- d }})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Stop(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ln.URL()+"/hook?", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var captured delivery.Delivery
	select {
	case captured = <-captures:
	case <-ctx.Done():
		t.Fatal("listener did not capture request")
	}
	if !captured.ForceQuery || captured.URL() != "/hook?" {
		t.Fatalf("captured URL = %q, want /hook?", captured.URL())
	}
	history, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	if err := history.Append(captured); err != nil {
		t.Fatal(err)
	}
	saved, err := history.LoadLast(1)
	if err != nil || len(saved) != 1 {
		t.Fatalf("loading stored capture: got %d records, error %v", len(saved), err)
	}

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.RequestURI) // #nosec G705 -- The loopback test echoes the request URI for assertions.
	}))
	defer target.Close()
	res, err := Do(ctx, target.URL, saved[0])
	if err != nil || string(res.Body) != "/hook?" {
		t.Fatalf("target received %q, replay error %v, want /hook?", res.Body, err)
	}
	if got := ToCurl(target.URL, saved[0]); !strings.Contains(got, "/hook?'") {
		t.Fatalf("cURL export lost the bare query delimiter: %q", got)
	}
}

func TestDoRejectsTruncatedCaptures(t *testing.T) {
	var calls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer target.Close()

	t.Run("listener cap", func(t *testing.T) {
		captures := make(chan delivery.Delivery, 1)
		ln, err := listener.Start(listener.Config{
			MaxBodyBytes: 4,
			OnDelivery:   func(d delivery.Delivery) { captures <- d },
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		defer ln.Stop(ctx)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ln.URL()+"/hook", strings.NewReader("abcde"))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		select {
		case d := <-captures:
			if _, err := Do(ctx, target.URL, d); !errors.Is(err, ErrTruncatedBody) {
				t.Fatalf("replay error = %v, want ErrTruncatedBody", err)
			}
		case <-ctx.Done():
			t.Fatal("listener did not capture request")
		}
	})

	t.Run("storage cap", func(t *testing.T) {
		st, err := store.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		original := delivery.Delivery{
			ID: delivery.NewID(), Method: http.MethodPost, Path: "/hook",
			Body: bytes.Repeat([]byte{'x'}, store.MaxBodyBytes+1),
		}
		if err := st.Append(original); err != nil {
			t.Fatal(err)
		}
		history, err := st.LoadLast(1)
		if err != nil || len(history) != 1 {
			t.Fatalf("load returned %d deliveries, error %v", len(history), err)
		}
		if _, err := Do(t.Context(), target.URL, history[0]); !errors.Is(err, ErrTruncatedBody) {
			t.Fatalf("replay error = %v, want ErrTruncatedBody", err)
		}
	})

	if got := calls.Load(); got != 0 {
		t.Errorf("target received %d requests, want none", got)
	}
}

// captureServer returns a test server that snapshots the last request.
func captureServer(t *testing.T) (*httptest.Server, *capturedReq) {
	t.Helper()
	var mu sync.Mutex
	got := &capturedReq{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("test server read body: %v", err)
		}
		h := make(http.Header, len(r.Header))
		for k, vs := range r.Header {
			h[k] = append([]string(nil), vs...)
		}
		mu.Lock()
		got.method, got.path, got.rawQ, got.host, got.headers, got.body = r.Method, r.URL.Path, r.URL.RawQuery, r.Host, h, body
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func TestDoForwardsRequest(t *testing.T) {
	srv, got := captureServer(t)
	body := []byte(`{"msg":"it's alive","n":1}`)
	d := delivery.Delivery{
		ID:     "d-1",
		Method: "POST",
		Path:   "/hook/path",
		Query:  "a=1&b=two",
		Headers: map[string][]string{
			"Content-Type": {"application/json"},
			"X-Test":       {"hello"},
			// Everything below must be stripped, never forwarded.
			"Host":                {"hookline.example"},
			"Content-Length":      {"999999"},
			"Connection":          {"keep-alive"},
			"Transfer-Encoding":   {"chunked"},
			"Te":                  {"trailers"},
			"Upgrade":             {"websocket"},
			"Proxy-Authorization": {"Basic zzz"},
			"Proxy-Foo":           {"bar"},
			"Accept-Encoding":     {"gzip"},
		},
		Body: body,
	}
	res, err := Do(context.Background(), srv.URL, d)
	if err != nil {
		t.Fatalf("Do error: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %d, want 200", res.StatusCode)
	}
	if res.Duration < 0 {
		t.Errorf("Duration = %v, want >= 0", res.Duration)
	}

	if got.method != d.Method {
		t.Errorf("forwarded method = %q, want %q", got.method, d.Method)
	}
	if got.path != d.Path {
		t.Errorf("forwarded path = %q, want %q", got.path, d.Path)
	}
	if got.rawQ != d.Query {
		t.Errorf("forwarded query = %q, want %q", got.rawQ, d.Query)
	}
	if !bytes.Equal(got.body, body) {
		t.Errorf("forwarded body not byte-identical: got %q, want %q", got.body, body)
	}
	if v := got.headers.Get("X-Test"); v != "hello" {
		t.Errorf("X-Test = %q, want %q", v, "hello")
	}
	if v := got.headers.Get("Content-Type"); v != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", v)
	}
	for _, h := range []string{"Connection", "Accept-Encoding", "Transfer-Encoding", "Te", "Upgrade", "Proxy-Authorization", "Proxy-Foo"} {
		if v := got.headers.Get(h); v != "" {
			t.Errorf("stripped header %s was forwarded as %q", h, v)
		}
	}
	if got.host == "hookline.example" {
		t.Errorf("original Host header forwarded: r.Host = %q", got.host)
	}
	// The transport may set its own correct Content-Length; the stale value
	// from the delivery must never survive.
	if cl := got.headers.Get("Content-Length"); cl != "" && cl != strconv.Itoa(len(body)) {
		t.Errorf("Content-Length = %q, want %q or absent", cl, strconv.Itoa(len(body)))
	}
}

func TestDoReturnsHTTPStatusWithoutError(t *testing.T) {
	for _, code := range []int{200, 201, 400, 404, 418, 500, 503} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))
		d := delivery.Delivery{ID: "d", Method: "POST", Path: "/x", Body: []byte("ping")}
		res, err := Do(context.Background(), srv.URL, d)
		srv.Close()
		if err != nil {
			t.Errorf("status %d: Do error: %v", code, err)
			continue
		}
		if res.StatusCode != code {
			t.Errorf("status %d: StatusCode = %d", code, res.StatusCode)
		}
	}
}

func TestDoHonorsContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := delivery.Delivery{ID: "d", Method: "GET", Path: "/x"}
	if _, err := Do(ctx, srv.URL, d); err == nil {
		t.Fatal("Do with canceled context returned nil error")
	} else if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled in chain", err)
	}
}

func TestToCurl(t *testing.T) {
	jsonD := delivery.Delivery{
		Method: "POST",
		Path:   "/hook",
		Query:  "x=1",
		Headers: map[string][]string{
			"Content-Type": {"application/json"},
			"X-Api-Key":    {"k-123"},
		},
		Body: []byte(`{"a":1}`),
	}
	binaryD := delivery.Delivery{
		Method: "POST",
		Path:   "/bin",
		Headers: map[string][]string{
			"Content-Type": {"application/octet-stream"},
		},
		Body: []byte{0x00, 0x01, 0xff},
	}
	tests := []struct {
		name        string
		baseURL     string
		d           delivery.Delivery
		contains    []string
		notContains []string
	}{
		{
			name:    "post json with headers and body",
			baseURL: "http://localhost:3000",
			d:       jsonD,
			contains: []string{
				"-X 'POST'",
				"'http://localhost:3000/hook?x=1'",
				"-H 'Content-Type: application/json'",
				"-H 'X-Api-Key: k-123'",
				"--data-binary '{\"a\":1}'",
			},
		},
		{
			name:    "base url with trailing slash",
			baseURL: "http://localhost:3000/",
			d:       jsonD,
			contains: []string{
				"'http://localhost:3000/hook?x=1'",
			},
			notContains: []string{"3000//hook"},
		},
		{
			name:    "body with single quote is shell-escaped",
			baseURL: "http://localhost:3000",
			d: delivery.Delivery{
				Method: "POST",
				Path:   "/q",
				Body:   []byte("it's"),
			},
			contains: []string{
				"--data-binary 'it'\\''s'",
			},
			notContains: []string{"--data-binary 'it's'"},
		},
		{
			name:    "empty body omits data flag",
			baseURL: "http://localhost:3000",
			d: delivery.Delivery{
				Method: "GET",
				Path:   "/ping",
			},
			contains: []string{
				"-X 'GET'",
				"'http://localhost:3000/ping'",
			},
			notContains: []string{"--data-binary"},
		},
		{
			name:    "binary body gets a non-executable notice",
			baseURL: "http://localhost:3000",
			d:       binaryD,
			contains: []string{
				"# cURL export unavailable: binary body (3 bytes)",
			},
			notContains: []string{"curl --", "http://localhost:3000", "--data-binary"},
		},
		{
			name:    "multiple header values become separate flags",
			baseURL: "http://localhost:3000",
			d: delivery.Delivery{
				Method: "POST",
				Path:   "/m",
				Headers: map[string][]string{
					"X-Multi": {"a", "b"},
				},
				Body: []byte("x"),
			},
			contains: []string{
				"-H 'X-Multi: a'",
				"-H 'X-Multi: b'",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := ToCurl(tc.baseURL, tc.d)
			if strings.Contains(out, "\n") {
				t.Errorf("output must be one line, got: %s", out)
			}
			for _, want := range tc.contains {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q:\n%s", want, out)
				}
			}
			for _, ban := range tc.notContains {
				if strings.Contains(out, ban) {
					t.Errorf("output must not contain %q:\n%s", ban, out)
				}
			}
		})
	}
}
