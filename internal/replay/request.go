package replay

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/httprequest"
	"github.com/DJJW26/hookline/internal/sign"
)

// PreparedRequest holds the destination, filtered headers, body, and signer
// for a request that can be reviewed before it is sent.
type PreparedRequest struct {
	request      *http.Request
	body         []byte
	signing      *sign.Params
	asteriskForm bool
}

// Prepare freezes the outgoing request. The original delivery may change
// after Prepare returns. A signer without a fixed time signs at send time.
func Prepare(target string, d delivery.Delivery, opts ...Option) (*PreparedRequest, error) {
	return prepare(target, d, config{}, opts, true)
}

// URL returns the final destination, including any captured path and query.
func (p *PreparedRequest) URL() string { return p.request.URL.String() }

// RequestTarget returns the wire request target, including a bare query
// delimiter or the asterisk in a server-wide OPTIONS request.
func (p *PreparedRequest) RequestTarget() string {
	if p.asteriskForm {
		return "*"
	}
	return p.request.URL.RequestURI()
}

func prepare(target string, d delivery.Delivery, cfg config, opts []Option, freezeBody bool) (*PreparedRequest, error) {
	if d.Truncated {
		return nil, ErrTruncatedBody
	}
	if target == "" {
		return nil, errors.New("replay target is required")
	}
	if err := ValidateTarget(target); err != nil {
		return nil, err
	}
	asteriskForm := d.Method == http.MethodOptions && d.Path == "*"
	if !asteriskForm && d.Path != "" && !strings.HasPrefix(d.Path, "/") {
		return nil, errors.New("replay request path must start with /")
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	body := d.Body
	if freezeBody {
		body = bytes.Clone(body)
	}
	full := RequestURL(target, d)
	req, err := http.NewRequest(d.Method, full, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("replay: build %s %s: %w", d.Method, full, err)
	}
	req.Header = FilterHeaders(d.Headers)
	return &PreparedRequest{request: req, body: body, signing: cfg.signing, asteriskForm: asteriskForm}, nil
}

// FilterHeaders copies the captured fields that replay forwards before signing.
func FilterHeaders(headers map[string][]string) http.Header {
	return httprequest.FilterHeaders(headers)
}
