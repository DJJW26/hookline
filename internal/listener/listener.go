// Package listener runs a local HTTP server that captures every inbound
// request, on any method and any path, as a delivery.Delivery.
package listener

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

const (
	defaultMaxBodyBytes          = 10 << 20
	defaultMaxConcurrentCaptures = 64
)

// Config controls how a Listener binds and responds.
type Config struct {
	// Host is the interface to bind; empty means 127.0.0.1.
	Host string
	// Port is the TCP port to bind; 0 means pick a free ephemeral port.
	Port int
	// Status is the HTTP status returned to callers; 0 means 200.
	Status int
	// MaxBodyBytes caps the captured body; values <= 0 mean 10 MiB.
	MaxBodyBytes int64
	// MaxConcurrentCaptures limits requests reading a body or recording a
	// capture. Values <= 0 mean 64.
	MaxConcurrentCaptures int
	// OnDelivery, when non-nil, is invoked from handler goroutines with each
	// captured delivery.
	OnDelivery func(delivery.Delivery)
	// Admit reserves space in a capture pipeline before acknowledging receipt.
	// A rejected delivery gets a retryable 503 and is never sent to OnDelivery.
	Admit func(delivery.Delivery) bool
	// ErrorLog receives net/http diagnostics. A nil logger discards them.
	ErrorLog *log.Logger
	// ForwardTarget sends accepted captures to a loopback HTTP(S) base URL
	// and returns the downstream response to the original caller.
	ForwardTarget string
}

// Listener is a running capture server. Stop it with Stop.
type Listener struct {
	srv          *http.Server
	ln           net.Listener
	host         string
	port         int
	onDelivery   func(delivery.Delivery)
	admit        func(delivery.Delivery) bool
	forward      *forwarder
	status       atomic.Int32
	serveOnce    sync.Once
	serveErrors  chan error
	stopCaptures atomic.Bool

	connMu   sync.Mutex
	newConns map[net.Conn]struct{}
	stopping bool
}

// ValidateStatus accepts final HTTP status codes and 0 for the default.
func ValidateStatus(status int) error {
	if status != 0 && (status < 200 || status > 599) {
		return fmt.Errorf("response status %d must be a final HTTP status (200–599)", status)
	}
	return nil
}

// Start binds and immediately serves cfg in background goroutines.
func Start(cfg Config) (*Listener, error) {
	l, err := Bind(cfg)
	if err != nil {
		return nil, err
	}
	l.Serve()
	return l, nil
}

// Bind reserves the port without processing requests. Call Serve once setup
// is complete, or Stop to release the port if setup fails.
func Bind(cfg Config) (*Listener, error) {
	if err := ValidateStatus(cfg.Status); err != nil {
		return nil, err
	}
	forward, err := newForwarder(cfg.ForwardTarget)
	if err != nil {
		return nil, err
	}
	host := cfg.Host
	if host == "" {
		host = "127.0.0.1"
	}
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxBodyBytes
	}
	maxConcurrent := cfg.MaxConcurrentCaptures
	if maxConcurrent <= 0 {
		maxConcurrent = defaultMaxConcurrentCaptures
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(cfg.Port)))
	if err != nil {
		return nil, fmt.Errorf("listener: listen on %s: %w", host, err)
	}
	port := cfg.Port
	if t, ok := ln.Addr().(*net.TCPAddr); ok {
		port = t.Port
	}
	if forward != nil && forward.port == port {
		_ = ln.Close()
		return nil, errors.New("--forward destination must use a different port from the capture listener")
	}
	l := &Listener{
		ln: ln, host: host, port: port, onDelivery: cfg.OnDelivery, admit: cfg.Admit, forward: forward,
		newConns: make(map[net.Conn]struct{}), serveErrors: make(chan error, 1),
	}
	status := cfg.Status
	if status == 0 {
		status = http.StatusOK
	}
	l.status.Store(int32(status))
	if cfg.ErrorLog == nil {
		cfg.ErrorLog = log.New(io.Discard, "", 0)
	}
	l.srv = &http.Server{
		Handler:                      l.handler(maxBody, maxConcurrent),
		ErrorLog:                     cfg.ErrorLog,
		DisableGeneralOptionsHandler: true,
		ConnState:                    l.trackNewConn,
		ReadHeaderTimeout:            5 * time.Second,
		ReadTimeout:                  30 * time.Second,
		WriteTimeout:                 45 * time.Second,
		IdleTimeout:                  60 * time.Second,
	}
	return l, nil
}

// Serve starts processing requests on the bound port in the background.
func (l *Listener) Serve() {
	l.serveOnce.Do(func() {
		go func() {
			defer close(l.serveErrors)
			if err := l.srv.Serve(l.ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				l.serveErrors <- fmt.Errorf("listener: serving: %w", err)
			}
		}()
	})
}

// ServeErrors delivers an unexpected serve error, if any, then closes.
func (l *Listener) ServeErrors() <-chan error { return l.serveErrors }

func (l *Listener) trackNewConn(conn net.Conn, state http.ConnState) {
	l.connMu.Lock()
	defer l.connMu.Unlock()
	if state != http.StateNew {
		delete(l.newConns, conn)
		return
	}
	if l.stopping {
		_ = conn.Close()
		return
	}
	l.newConns[conn] = struct{}{}
}

// Port returns the port actually bound, which may differ from Config.Port
// when an ephemeral port was requested.
func (l *Listener) Port() int { return l.port }

// BindAddress reports the bound socket's address without its port.
func (l *Listener) BindAddress() string {
	if addr, ok := l.ln.Addr().(*net.TCPAddr); ok {
		return addr.AddrPort().Addr().String()
	}
	return l.host
}

// Status returns the final HTTP status configured for new captures.
func (l *Listener) Status() int { return int(l.status.Load()) }

// SetStatus changes the final HTTP status for new captures.
func (l *Listener) SetStatus(status int) error {
	if err := ValidateStatus(status); err != nil {
		return err
	}
	if status == 0 {
		status = http.StatusOK
	}
	l.status.Store(int32(status))
	return nil
}

// URL returns the base URL the listener answers on, e.g. http://127.0.0.1:4040.
// Wildcard binds display as localhost — a URL clients can actually dial.
func (l *Listener) URL() string {
	host := l.host
	if host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(l.port))
}

// Stop gracefully shuts the server down, waiting at most until ctx is done.
// On forced shutdown it closes active connections and stops admitting capture
// callbacks. An already admitted callback can outlive the shutdown deadline.
func (l *Listener) Stop(ctx context.Context) error {
	// Close connections still waiting for their first request immediately,
	// leaving active captures for Shutdown to drain.
	l.connMu.Lock()
	l.stopping = true
	for conn := range l.newConns {
		_ = conn.Close()
	}
	l.connMu.Unlock()

	// A listener that never entered Serve is still ours to release.
	l.serveOnce.Do(func() { close(l.serveErrors) })
	defer func() { _ = l.ln.Close() }() // Shutdown may already have closed it.
	if err := l.srv.Shutdown(ctx); err != nil {
		l.stopCaptures.Store(true)
		_ = l.srv.Close() // in-flight handlers exceeded ctx: cut them
		return fmt.Errorf("listener: shutdown: %w", err)
	}
	return nil
}

// handler builds the capture handler used for every method and path.
func (l *Listener) handler(maxBody int64, maxConcurrent int) http.Handler {
	active := make(chan struct{}, maxConcurrent)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			// Close this connection so net/http does not drain an unread
			// upload before replying to an overloaded client.
			w.Header().Set("Connection", "close")
			w.Header().Set("Retry-After", "1")
			http.Error(w, "capture capacity reached", http.StatusServiceUnavailable)
			return
		}
		status := 0
		if l.forward == nil {
			status = l.Status()
		}
		body, readErr := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		_ = r.Body.Close()
		if readErr != nil {
			// The client aborted mid-body (torn connection): a partial
			// capture is noise, not signal. Refuse rather than record.
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		truncated := int64(len(body)) > maxBody
		if truncated {
			body = body[:maxBody]
		}
		d := delivery.Delivery{
			ID:             delivery.NewID(),
			TS:             time.Now(),
			Method:         r.Method,
			Path:           r.URL.EscapedPath(),
			Query:          r.URL.RawQuery,
			ForceQuery:     r.URL.ForceQuery,
			Headers:        cloneHeaders(r.Header),
			Body:           body,
			SrcIP:          hostOnly(r.RemoteAddr),
			ResponseStatus: status,
			Truncated:      truncated,
			Forwarding:     l.forward != nil,
		}
		if r.Host != "" {
			d.Headers["Host"] = []string{r.Host}
		}
		if l.admit != nil && (l.stopCaptures.Load() || !l.admit(d)) {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "capture queue is full or stopping", http.StatusServiceUnavailable)
			return
		}
		if l.forward == nil {
			writeReceipt(w, r.Method, d)
		}
		if cb := l.onDelivery; cb != nil && !l.stopCaptures.Load() {
			cb(d)
		}
		if l.forward != nil {
			l.forward.respond(w, r, d)
		}
	})
}

func writeReceipt(w http.ResponseWriter, method string, d delivery.Delivery) {
	const receipt = "hookline\n"
	h := w.Header()
	h.Set("Content-Type", "text/plain")
	h.Set("X-Hookline-ID", d.ID)
	sendBody := false
	switch d.ResponseStatus {
	case http.StatusNoContent, http.StatusNotModified:
	case http.StatusResetContent:
		h.Set("Content-Length", "0")
	default:
		h.Set("Content-Length", strconv.Itoa(len(receipt)))
		sendBody = method != http.MethodHead
	}
	w.WriteHeader(d.ResponseStatus)
	if sendBody {
		_, _ = io.WriteString(w, receipt)
	}
	// Finish the framed response before any persistence work. A write or
	// flush failure does not invalidate the already captured request.
	_ = http.NewResponseController(w).Flush()
}

// cloneHeaders deep-copies a header map so later request recycling cannot
// mutate the captured delivery.
func cloneHeaders(h http.Header) map[string][]string {
	m := make(map[string][]string, len(h))
	for k, vs := range h {
		c := make([]string, len(vs))
		copy(c, vs)
		m[k] = c
	}
	return m
}

// hostOnly strips the port from an addr such as 127.0.0.1:54321.
func hostOnly(addr string) string {
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}
