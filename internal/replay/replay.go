// Package replay re-sends captured deliveries to a new target and exports
// them as copy-pasteable cURL commands.
package replay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/sign"
)

// MaxResultBody caps how much of the replay target's response is kept for
// display: enough for stack traces and error JSON, never enough to hurt.
const MaxResultBody = 16 << 10

// ErrTruncatedBody reports that replay requires a complete capture.
var ErrTruncatedBody = errors.New("body was truncated — capture the complete request before replaying")

// config is the mutable option set applied by the functional options.
type config struct {
	signing *sign.Params
}

// Option customizes one replay without breaking existing callers.
type Option func(*config)

// WithSigning re-computes the provider's webhook signature over the replay
// body (the possibly edited one) and overrides the signature header on the
// outgoing request. Without it a replay to a signature-verifying provider
// is rejected as tampered.
func WithSigning(p sign.Params) Option {
	return func(c *config) { c.signing = &p }
}

// Result reports the outcome of a replayed request.
type Result struct {
	// StatusCode is the HTTP status the target returned.
	StatusCode int
	// Duration is the total round-trip time of the replayed request.
	Duration time.Duration
	// Body is the head (≤ MaxResultBody) of the target's response — the
	// thing a developer actually needs to see when a replay fails.
	Body []byte
}

// hopHeaders are request headers that must never be forwarded on replay:
// they are hop-by-hop, routing, or owned by the transport.
var hopHeaders = []string{
	"Host",
	"Content-Length",
	"Connection",
	"Keep-Alive",
	"Trailer",
	"Transfer-Encoding",
	"Te",
	"Upgrade",
	"Accept-Encoding",
}

// client sends replays with compression disabled (so the stripped
// Accept-Encoding header is not silently re-added) and never follows
// redirects: a replay must report what the target itself answered, not
// wherever a 302 happens to point.
var client = &http.Client{
	Transport:     &http.Transport{DisableCompression: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// ValidateTarget accepts an unset target or an HTTP(S) base URL to which
// the captured path and query can be appended.
func ValidateTarget(target string) error {
	if target == "" {
		return nil
	}
	if strings.ContainsAny(target, "?#") {
		return errors.New("replay target must be a base URL without a query or fragment")
	}
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("replay target must be an HTTP or HTTPS base URL with a host")
	}
	if strings.HasPrefix(u.Host, "[") || strings.Contains(u.Hostname(), ":") {
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !ip.Is6() || !strings.HasPrefix(u.Host, "[") {
			return errors.New("replay target must use brackets around a valid IPv6 address")
		}
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return errors.New("replay target must have a valid port")
		}
	}
	return nil
}

func validateRequestTarget(target string) error {
	if target == "" {
		return errors.New("replay target is required")
	}
	return ValidateTarget(target)
}

// RequestURL returns the URL used to replay d to a validated base target.
func RequestURL(target string, d delivery.Delivery) string {
	if d.Method == http.MethodOptions && d.Path == "*" {
		return target
	}
	return strings.TrimSuffix(target, "/") + d.URL()
}

// Do re-sends d to target (e.g. http://localhost:3000) using d's method,
// path, query, headers and body, honoring ctx cancellation. Headers that are
// hop-by-hop, named in Connection, or transport-owned are not forwarded.
// With WithSigning the provider's signature headers are
// recomputed over d's body and SET after the captured headers, so the
// original signature never survives. Transport-level failures and signing
// failures are returned as errors — a signing failure never falls back to
// an unsigned send; HTTP error statuses are reported via Result.StatusCode
// with a nil error. A truncated delivery returns ErrTruncatedBody before
// building or sending the request.
func Do(ctx context.Context, target string, d delivery.Delivery, opts ...Option) (Result, error) {
	if d.Truncated {
		return Result{}, ErrTruncatedBody
	}
	if err := validateRequestTarget(target); err != nil {
		return Result{}, err
	}
	var cfg config
	for _, opt := range opts {
		opt(&cfg)
	}
	full := RequestURL(target, d)
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, d.Method, full, bytes.NewReader(d.Body))
	if err != nil {
		return Result{}, fmt.Errorf("replay: build %s %s: %w", d.Method, full, err)
	}
	if d.Method == http.MethodOptions && d.Path == "*" {
		req.URL.Path = "*"
		req.URL.RawPath = ""
	}
	connection := connectionHeaders(d.Headers)
	for name, values := range d.Headers {
		if stripHeader(name, connection) {
			continue
		}
		for _, v := range values {
			req.Header.Add(name, v)
		}
	}
	if cfg.signing != nil {
		headers, err := sign.Compute(*cfg.signing, d.Body)
		if err != nil {
			return Result{}, fmt.Errorf("replay: signing %s replay: %w", d.Method, err)
		}
		for name, value := range headers {
			req.Header.Set(name, value) // override, never append
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("replay: send %s %s: %w", d.Method, full, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResultBody))
	if err != nil {
		return Result{}, fmt.Errorf("replay: read response body (HTTP %d): %w", resp.StatusCode, err)
	}
	return Result{StatusCode: resp.StatusCode, Duration: time.Since(start), Body: body}, nil
}

// connectionHeaders gathers connection-specific field names from captures
// and old history records regardless of how the header map is cased.
func connectionHeaders(headers map[string][]string) map[string]bool {
	fields := make(map[string]bool)
	for name, values := range headers {
		if !strings.EqualFold(name, "Connection") {
			continue
		}
		for _, value := range values {
			for field := range strings.SplitSeq(value, ",") {
				fields[strings.ToLower(strings.TrimSpace(field))] = true
			}
		}
	}
	return fields
}

func stripHeader(name string, connection map[string]bool) bool {
	for _, h := range hopHeaders {
		if strings.EqualFold(name, h) {
			return true
		}
	}
	lower := strings.ToLower(name)
	return connection[lower] || strings.HasPrefix(lower, "proxy-")
}
