package listener

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/httprequest"
)

const (
	forwardTimeout          = 5 * time.Second
	maxForwardResponseBytes = 1 << 20
	maxConcurrentForwards   = 4
	forwardMarkerHeader     = "X-Hookline-Forwarded"
)

type forwarder struct {
	target string
	port   int
	client *http.Client
	active chan struct{}
}

func newForwarder(target string) (*forwarder, error) {
	if target == "" {
		return nil, nil
	}
	u, err := httprequest.ParseBaseURL(target)
	if err != nil {
		return nil, fmt.Errorf("--forward: %w", err)
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() || u.User != nil {
		return nil, errors.New("--forward requires an explicit loopback IP, such as http://127.0.0.1:3000, without URL credentials")
	}
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if u.Port() != "" {
		port, _ = strconv.Atoi(u.Port()) // Validated when parsing the base URL.
		if port == 0 {
			return nil, errors.New("--forward requires a nonzero destination port")
		}
	}
	return &forwarder{
		target: target,
		port:   port,
		active: make(chan struct{}, maxConcurrentForwards),
		client: &http.Client{
			Timeout: forwardTimeout,
			Transport: &http.Transport{
				// An isolated transport connects directly and never applies proxy settings.
				DisableCompression:     true,
				DisableKeepAlives:      true,
				MaxResponseHeaderBytes: 64 << 10,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (f *forwarder) respond(w http.ResponseWriter, r *http.Request, d delivery.Delivery) {
	w.Header().Set("X-Hookline-ID", d.ID)
	if r.Header.Get(forwardMarkerHeader) == "1" {
		http.Error(w, "Hookline detected a forwarding loop", http.StatusLoopDetected)
		return
	}
	if d.Truncated {
		http.Error(w, "Hookline captured a partial request that cannot be forwarded", http.StatusRequestEntityTooLarge)
		return
	}
	asterisk := d.Method == http.MethodOptions && d.Path == "*"
	if d.Method == http.MethodConnect || (!asterisk && !strings.HasPrefix(d.Path, "/")) {
		http.Error(w, "Hookline cannot forward this request target", http.StatusBadRequest)
		return
	}
	select {
	case f.active <- struct{}{}:
		defer func() { <-f.active }()
	default:
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Hookline forwarding capacity reached", http.StatusServiceUnavailable)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), d.Method, httprequest.RequestURL(f.target, d), bytes.NewReader(d.Body))
	if err != nil {
		http.Error(w, "Hookline could not build the forwarding request", http.StatusBadRequest)
		return
	}
	if asterisk {
		req.URL.Path, req.URL.RawPath = "*", ""
	}
	req.Header = httprequest.FilterHeaders(d.Headers)
	req.Header.Set(forwardMarkerHeader, "1")
	resp, err := f.client.Do(req)
	if err != nil {
		writeForwardError(w, err, "Hookline could not reach the forwarding target")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 599 {
		http.Error(w, "Hookline could not forward the target response status", http.StatusBadGateway)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxForwardResponseBytes+1))
	if err != nil || len(body) > maxForwardResponseBytes {
		writeForwardError(w, err, "Hookline could not read a complete forwarding response")
		return
	}
	headers := httprequest.FilterHeaders(resp.Header)
	for _, name := range []string{"Content-Type", "Content-Encoding"} {
		for _, value := range headers.Values(name) {
			w.Header().Add(name, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if len(body) != 0 {
		_, _ = w.Write(body)
	}
}

func writeForwardError(w http.ResponseWriter, err error, message string) {
	if errors.Is(err, context.DeadlineExceeded) {
		http.Error(w, "Hookline forwarding timed out", http.StatusGatewayTimeout)
		return
	}
	http.Error(w, message, http.StatusBadGateway)
}
