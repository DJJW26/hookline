package replay

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/httprequest"
)

var (
	// ErrCurlBinaryBody reports that an inline shell argument cannot represent the body.
	ErrCurlBinaryBody = errors.New("binary body")
	// ErrCurlHeadBody reports that the capture needs direct replay to send a HEAD body.
	ErrCurlHeadBody = errors.New("HEAD request has a body")
)

// CurlExportError explains why a request cannot be exported as a command.
type CurlExportError struct {
	reason string
	cause  error
}

func (e *CurlExportError) Error() string { return "cURL export unavailable: " + e.reason }
func (e *CurlExportError) Unwrap() error { return e.cause }

// ToCurl renders d as a one-line cURL command targeting baseURL+path+query,
// ready to paste into a POSIX shell. Request arguments are single-quoted
// with embedded quotes escaped. When the request cannot be represented by
// this export, ToCurl returns only a non-executable explanation.
func ToCurl(baseURL string, d delivery.Delivery) string {
	command, err := ExportCurl(baseURL, d)
	if err != nil {
		return "# " + err.Error()
	}
	return command
}

// ExportCurl renders a cURL command from the same prepared request used by
// direct replay, without re-signing. It returns a CurlExportError if unavailable.
func ExportCurl(baseURL string, d delivery.Delivery) (string, error) {
	p, err := prepare(baseURL, d, config{}, nil, false)
	if err != nil {
		reason := err.Error()
		if errors.Is(err, ErrTruncatedBody) {
			reason = "captured body was truncated. Capture the full request and try again."
		}
		return "", &CurlExportError{reason: reason, cause: err}
	}
	if d.IsBinaryBody() {
		return "", &CurlExportError{
			reason: fmt.Sprintf("%s (%d bytes). Use replay to send the complete payload.", ErrCurlBinaryBody, len(p.body)),
			cause:  ErrCurlBinaryBody,
		}
	}
	method := p.request.Method
	if method == http.MethodHead && len(p.body) > 0 {
		return "", &CurlExportError{
			reason: ErrCurlHeadBody.Error() + ". Use replay to send the complete payload.",
			cause:  ErrCurlHeadBody,
		}
	}
	var sb strings.Builder
	sb.WriteString("curl --globoff --path-as-is")
	if method == http.MethodHead {
		sb.WriteString(" --head")
	} else {
		sb.WriteString(" -X ")
		sb.WriteString(shellQuote(method))
	}
	u := p.request.URL
	if p.asteriskForm || u.ForceQuery || strings.Contains(u.EscapedPath(), "%") {
		// cURL can rewrite percent escapes or drop an empty query in a URL.
		sb.WriteString(" --request-target ")
		sb.WriteString(shellQuote(p.RequestTarget()))
	}
	sb.WriteString(" --url ")
	sb.WriteString(shellQuote(p.URL()))
	hasContentType := false
	for _, name := range httprequest.SortedHeaderNames(p.request.Header) {
		for _, v := range p.request.Header[name] {
			hasContentType = hasContentType || name == "Content-Type"
			sb.WriteString(" -H ")
			header := name + ": " + v
			if v == "" {
				// cURL uses a trailing semicolon to send an empty header value.
				header = name + ";"
			}
			sb.WriteString(shellQuote(header))
		}
	}
	if len(p.body) > 0 {
		// cURL's data flags would otherwise invent a form content type.
		if !hasContentType {
			sb.WriteString(" -H 'Content-Type:'")
		}
		if p.body[0] == '@' {
			sb.WriteString(" --data-raw ")
		} else {
			sb.WriteString(" --data-binary ")
		}
		sb.WriteString(shellQuote(string(p.body)))
	}
	return sb.String(), nil
}

// shellQuote wraps s in single quotes so a shell treats it literally. An
// embedded single quote is escaped by closing the quoted span, emitting a
// backslash-escaped quote, and reopening the span.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
