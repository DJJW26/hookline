// Package delivery defines the Delivery record: the single shared type that
// flows between the listener, store, replay and UI layers. Core packages
// depend only on this type, never on each other's internals.
package delivery

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Kind classifies a delivery body so the UI can pick a renderer.
type Kind string

// Body kinds, in order of detection preference.
const (
	KindEmpty  Kind = ""     // no body
	KindJSON   Kind = "json" // JSON body (declared or sniffed)
	KindForm   Kind = "form" // urlencoded form body
	KindBinary Kind = "bin"  // non-printable body
	KindText   Kind = "text" // anything else
)

// A Delivery is one captured inbound HTTP request, exactly as received.
type Delivery struct {
	ID         string              `json:"id"`
	TS         time.Time           `json:"ts"`
	Method     string              `json:"method"`
	Path       string              `json:"path"`
	Query      string              `json:"query,omitempty"`
	ForceQuery bool                `json:"force_query,omitempty"` // retain a bare question mark
	Headers    map[string][]string `json:"headers,omitempty"`
	// Body is encoded as base64 on disk and on the wire (encoding/json's
	// native []byte handling), so binary payloads round-trip safely.
	Body           []byte `json:"body_b64"`
	SrcIP          string `json:"src_ip,omitempty"`
	ResponseStatus int    `json:"response_status"`
	Truncated      bool   `json:"truncated,omitempty"`
	// Forwarding marks captures made in forwarding mode. Their downstream
	// response is sent to the caller, so ResponseStatus is unset.
	Forwarding bool `json:"forwarding,omitempty"`
}

// NewID returns a unique identifier for a delivery, prefixed with the unix
// millisecond timestamp. Ordering is guaranteed only across milliseconds:
// IDs born in the same millisecond sort by their random suffix. (Nothing
// in the pipeline relies on ID ordering — file order is authoritative.)
func NewID() string {
	var b [6]byte
	ts := time.Now().UnixMilli()
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing means the system is broken; fall back to a
		// time-only ID rather than panicking inside a request handler.
		return fmt.Sprintf("%013d", ts)
	}
	return fmt.Sprintf("%013d-%s", ts, hex.EncodeToString(b[:]))
}

// URL returns path plus query, the part of the request URL after the host.
func (d Delivery) URL() string {
	if d.Query == "" && !d.ForceQuery {
		return d.Path
	}
	return d.Path + "?" + d.Query
}

// Size returns the body size in bytes.
func (d Delivery) Size() int { return len(d.Body) }

// ContentType returns the canonical Content-Type header value, or "".
func (d Delivery) ContentType() string {
	for k, vs := range d.Headers {
		if strings.EqualFold(k, "Content-Type") && len(vs) > 0 {
			return vs[0]
		}
	}
	return ""
}

// Kind reports how the body should be rendered. Binary data in the first
// 512 bytes takes precedence over the declared Content-Type. A declared
// form type takes precedence over JSON sniffing.
func (d Delivery) Kind() Kind {
	if len(d.Body) == 0 {
		return KindEmpty
	}
	if hasBinaryBytes(d.Body, min(len(d.Body), 512)) {
		return KindBinary
	}
	ct := strings.ToLower(d.ContentType())
	if strings.Contains(ct, "x-www-form-urlencoded") {
		return KindForm
	}
	if strings.Contains(ct, "json") || sniffJSON(d.Body) {
		return KindJSON
	}
	return KindText
}

func sniffJSON(body []byte) bool {
	t := bytes.TrimLeft(body, " \t\r\n")
	return len(t) > 0 && (t[0] == '{' || t[0] == '[')
}

// IsBinaryBody checks the entire body before export.
func (d Delivery) IsBinaryBody() bool { return hasBinaryBytes(d.Body, len(d.Body)) }

// hasBinaryBytes checks for disallowed control bytes and invalid UTF-8.
func hasBinaryBytes(body []byte, limit int) bool {
	// Decode from the full input so a rune starting within the probe can
	// finish just beyond it without being mistaken for malformed UTF-8.
	for i := 0; i < limit; {
		r, size := utf8.DecodeRune(body[i:])
		if r == utf8.RuneError && size == 1 {
			return true
		}
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			return true
		}
		i += size
	}
	return false
}
