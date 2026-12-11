// Package replay re-sends captured deliveries to a new target and exports
// them as copy-pasteable cURL commands.
package replay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/httprequest"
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

// WithSigning replaces the selected provider's captured signature headers
// with a signature for the outgoing request.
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

func newClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:               nil, // Replays connect directly, regardless of the environment.
			DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        100,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
			DisableCompression:  true, // Preserve response bytes and suppress automatic Accept-Encoding.
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ValidateTarget accepts an unset target or an HTTP(S) base URL to which
// the captured path and query can be appended.
func ValidateTarget(target string) error {
	if _, err := httprequest.ParseBaseURL(target); err != nil {
		return fmt.Errorf("replay %w", err)
	}
	return nil
}

// RequestURL returns the URL used to replay d to a validated base target.
func RequestURL(target string, d delivery.Delivery) string {
	return httprequest.RequestURL(target, d)
}

// Do re-sends d to target (e.g. http://localhost:3000) using d's method,
// path, query, headers and body, honoring ctx cancellation. Headers that are
// hop-by-hop, named in Connection, transport-owned, or proxy-injected are stripped.
// With WithSigning the selected provider's signature headers are replaced
// with freshly computed values. Transport-level failures and signing
// failures are returned as errors — a signing failure never falls back to
// an unsigned send; HTTP error statuses are reported via Result.StatusCode
// with a nil error. A truncated delivery returns ErrTruncatedBody before
// building or sending the request.
func Do(ctx context.Context, target string, d delivery.Delivery, opts ...Option) (Result, error) {
	prepared, err := prepare(target, d, config{}, opts, false)
	if err != nil {
		return Result{}, err
	}
	client := newClient()
	defer client.CloseIdleConnections()
	return prepared.send(ctx, client)
}

func (p *PreparedRequest) send(ctx context.Context, client *http.Client) (Result, error) {
	start := time.Now()
	req := p.request.Clone(ctx)
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return Result{}, fmt.Errorf("replay: open request body: %w", err)
		}
		req.Body = body
	}
	if p.asteriskForm {
		req.URL.Path = "*"
		req.URL.RawPath = ""
	}
	if p.signing != nil {
		params := *p.signing
		if params.Time.IsZero() {
			params.Time = start
		}
		if err := signRequest(req, p.URL(), p.body, params); err != nil {
			return Result{}, fmt.Errorf("replay: signing %s replay: %w", req.Method, err)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("replay: send %s %s: %w", req.Method, p.URL(), err)
	}
	defer func() { _ = resp.Body.Close() }() // Reading reports response errors.
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResultBody))
	if err != nil {
		return Result{}, fmt.Errorf("replay: read response body (HTTP %d): %w", resp.StatusCode, err)
	}
	return Result{StatusCode: resp.StatusCode, Duration: time.Since(start), Body: body}, nil
}

func signRequest(req *http.Request, signingURL string, body []byte, params sign.Params) error {
	provider, err := sign.Lookup(params.Provider)
	if err != nil {
		return err
	}
	for _, name := range provider.SignatureHeaders {
		req.Header.Del(name)
	}
	headers, err := provider.Compute(params.Secret, sign.Request{
		Method: req.Method, URL: signingURL, Headers: req.Header, Body: body, Time: params.Time,
	})
	if err != nil {
		return err
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	return nil
}
