// Package fixture defines portable, reviewed webhook regression inputs.
package fixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/sign"
)

const (
	MaxFileBytes = 16 << 20
	maxBodyBytes = 2 << 20
)

// Fixture stores a request independently of capture history and replay settings.
// Body is UTF-8 text whose bytes are preserved when JSON is decoded.
type Fixture struct {
	Version    int                 `json:"version"`
	Method     string              `json:"method"`
	Path       string              `json:"path"`
	Query      string              `json:"query,omitempty"`
	ForceQuery bool                `json:"force_query,omitempty"`
	Headers    map[string][]string `json:"headers,omitempty"`
	Body       string              `json:"body"`
}

// FromDelivery creates a draft for review. Only selected metadata headers
// are copied. The body and query still require human review.
func FromDelivery(d delivery.Delivery) (Fixture, error) {
	if d.Truncated || len(d.Body) > maxBodyBytes || d.IsBinaryBody() {
		return Fixture{}, errors.New("fixture export requires a complete text body of at most 2 MiB")
	}
	f := Fixture{
		Version: 1, Method: d.Method, Path: d.Path, Query: d.Query,
		ForceQuery: d.ForceQuery, Headers: make(map[string][]string), Body: string(d.Body),
	}
	allowed := sign.FixtureHeaderNames("Content-Type", "X-Webhook-Version", "X-Idempotency-Key")
	for name, values := range d.Headers {
		if allowed[strings.ToLower(name)] {
			name = http.CanonicalHeaderKey(name)
			f.Headers[name] = append(f.Headers[name], values...)
		}
	}
	return f, f.validate()
}

// Decode reads one complete, bounded fixture.
func Decode(r io.Reader) (Fixture, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if err != nil {
		return Fixture{}, err
	}
	if len(raw) > MaxFileBytes {
		return Fixture{}, errors.New("fixture file exceeds 16 MiB")
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return Fixture{}, errors.New("fixture must contain one valid UTF-8 JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f Fixture
	input := struct {
		*Fixture
		Body *string `json:"body"`
	}{Fixture: &f}
	if err := dec.Decode(&input); err != nil {
		return Fixture{}, errors.New("fixture fields do not match the version 1 schema")
	}
	if input.Body == nil {
		return Fixture{}, errors.New("fixture requires a body string (use an empty string for a bodyless request)")
	}
	f.Body = *input.Body
	return f, f.validate()
}

func (f Fixture) validate() error {
	if f.Version != 1 {
		return fmt.Errorf("unsupported fixture version %d", f.Version)
	}
	if f.Path == "*" && f.Method == http.MethodOptions {
		if f.Query != "" || f.ForceQuery {
			return errors.New("server-wide OPTIONS cannot include a query")
		}
	} else {
		u, err := url.ParseRequestURI(f.Path)
		if err != nil || !strings.HasPrefix(f.Path, "/") || u.EscapedPath() != f.Path {
			return errors.New("fixture path must be an escaped HTTP path without a query or fragment")
		}
	}
	if f.Method == "" || strings.ContainsAny(f.Query, "#\r\n\t ") {
		return errors.New("fixture requires an HTTP method and a valid raw query")
	}
	if _, err := http.NewRequest(f.Method, "http://127.0.0.1", nil); err != nil {
		return errors.New("fixture contains an invalid HTTP method")
	}
	for name, values := range f.Headers {
		if name == "" || strings.IndexFunc(name, invalidHeaderNameRune) >= 0 {
			return errors.New("fixture contains an invalid HTTP header name")
		}
		for _, value := range values {
			if !utf8.ValidString(value) || strings.IndexFunc(value, func(r rune) bool {
				return r < ' ' && r != '\t' || r == 0x7f
			}) >= 0 {
				return errors.New("fixture contains an invalid HTTP header value")
			}
		}
	}
	if len(f.Body) > maxBodyBytes || f.Delivery().IsBinaryBody() {
		return errors.New("fixture requires a UTF-8 text body of at most 2 MiB")
	}
	return nil
}

func invalidHeaderNameRune(r rune) bool {
	return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') &&
		(r < '0' || r > '9') && !strings.ContainsRune("!#$%&'*+-.^`_|~", r)
}

func (f Fixture) Delivery() delivery.Delivery {
	return delivery.Delivery{
		Method: f.Method, Path: f.Path, Query: f.Query, ForceQuery: f.ForceQuery,
		Headers: f.Headers, Body: []byte(f.Body),
	}
}

func (f Fixture) Encode() ([]byte, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	raw = append(raw, '\n')
	if len(raw) > MaxFileBytes {
		return nil, errors.New("fixture file exceeds 16 MiB")
	}
	return raw, nil
}

// Save creates a new fixture only after review. Existing paths are preserved.
func (f Fixture) Save(path string) error {
	raw, err := f.Encode()
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- The operator supplies the export path and exclusive creation prevents overwrites.
	if err != nil {
		return err
	}
	_, writeErr := file.Write(raw)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}
