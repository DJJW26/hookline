package replay

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/DJJW26/hookline/internal/delivery"
)

// ToCurl renders d as a one-line cURL command targeting baseURL+path+query,
// ready to paste into a POSIX shell. Request arguments are single-quoted
// with embedded quotes escaped. When the request cannot be represented by
// this export, ToCurl returns only a non-executable explanation.
func ToCurl(baseURL string, d delivery.Delivery) string {
	if d.Truncated {
		return "# cURL export unavailable: captured body was truncated. Capture the full request and try again."
	}
	if err := validateRequestTarget(baseURL); err != nil {
		return "# cURL export unavailable: " + err.Error()
	}
	if d.IsBinaryBody() {
		return fmt.Sprintf("# cURL export unavailable: binary body (%d bytes). Use replay to send the complete payload.", len(d.Body))
	}
	if d.Method == http.MethodHead && len(d.Body) > 0 {
		return "# cURL export unavailable: HEAD request has a body. Use replay to send the complete payload."
	}
	var sb strings.Builder
	sb.WriteString("curl --globoff --path-as-is")
	if d.Method == http.MethodHead {
		sb.WriteString(" --head")
	} else {
		sb.WriteString(" -X ")
		sb.WriteString(shellQuote(d.Method))
	}
	if d.Method == http.MethodOptions && d.Path == "*" {
		sb.WriteString(" --request-target '*'")
	}
	sb.WriteString(" --url ")
	sb.WriteString(shellQuote(RequestURL(baseURL, d)))
	connection := connectionHeaders(d.Headers)
	hasContentType := false
	for _, name := range sortedHeaderNames(d.Headers) {
		if stripHeader(name, connection) {
			continue
		}
		for _, v := range d.Headers[name] {
			hasContentType = hasContentType || strings.EqualFold(name, "Content-Type")
			sb.WriteString(" -H ")
			header := name + ": " + v
			if v == "" {
				// cURL uses a trailing semicolon to send an empty header value.
				header = name + ";"
			}
			sb.WriteString(shellQuote(header))
		}
	}
	if len(d.Body) > 0 {
		// cURL's data flags would otherwise invent a form content type.
		if !hasContentType {
			sb.WriteString(" -H 'Content-Type:'")
		}
		if d.Body[0] == '@' {
			sb.WriteString(" --data-raw ")
		} else {
			sb.WriteString(" --data-binary ")
		}
		sb.WriteString(shellQuote(string(d.Body)))
	}
	return sb.String()
}

// sortedHeaderNames returns the header names in d.Headers in sorted order so
// rendered commands are deterministic.
func sortedHeaderNames(h map[string][]string) []string {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// shellQuote wraps s in single quotes so a shell treats it literally. An
// embedded single quote is escaped by closing the quoted span, emitting a
// backslash-escaped quote, and reopening the span.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
