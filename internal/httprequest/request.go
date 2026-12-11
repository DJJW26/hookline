// Package httprequest validates destinations and filters captured headers for
// Hookline's outgoing HTTP requests.
package httprequest

import (
	"errors"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/DJJW26/hookline/internal/delivery"
)

// ParseBaseURL validates a base URL to which a captured request target can
// be appended. An unset target yields a nil URL.
func ParseBaseURL(target string) (*url.URL, error) {
	if target == "" {
		return nil, nil
	}
	if strings.ContainsAny(target, "?#") {
		return nil, errors.New("target must be a base URL without a query or fragment")
	}
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("target must be an HTTP or HTTPS base URL with a host")
	}
	if strings.HasPrefix(u.Host, "[") || strings.Contains(u.Hostname(), ":") {
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !ip.Is6() || !strings.HasPrefix(u.Host, "[") {
			return nil, errors.New("target must use brackets around a valid IPv6 address")
		}
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return nil, errors.New("target must have a valid port")
		}
	}
	return u, nil
}

// RequestURL appends the captured origin-form request target to the base
// URL. A server-wide OPTIONS request uses only the base URL.
func RequestURL(target string, d delivery.Delivery) string {
	if d.Method == http.MethodOptions && d.Path == "*" {
		return target
	}
	return strings.TrimSuffix(target, "/") + d.URL()
}

// FilterHeaders copies the fields that can be sent to the next HTTP hop.
func FilterHeaders(headers map[string][]string) http.Header {
	connection := make(map[string]bool)
	for name, values := range headers {
		if !strings.EqualFold(name, "Connection") {
			continue
		}
		for _, value := range values {
			for field := range strings.SplitSeq(value, ",") {
				connection[strings.ToLower(strings.TrimSpace(field))] = true
			}
		}
	}
	filtered := make(http.Header, len(headers))
	for _, name := range SortedHeaderNames(headers) {
		if connection[strings.ToLower(name)] || stripHeader(name) {
			continue
		}
		for _, v := range headers[name] {
			filtered.Add(name, v)
		}
	}
	return filtered
}

// SortedHeaderNames returns the header names in deterministic order.
func SortedHeaderNames(h map[string][]string) []string {
	return slices.Sorted(maps.Keys(h))
}

func stripHeader(name string) bool {
	lower := strings.ToLower(name)
	switch lower {
	// Hop-by-hop, routing, and transport-owned fields.
	case "host", "content-length", "connection", "keep-alive", "trailer", "transfer-encoding", "te", "upgrade", "accept-encoding":
		return true
	// Standard forwarding metadata and recognized client IP fields.
	case "forwarded", "via", "client-ip", "x-client-ip", "x-real-ip", "x-cluster-client-ip",
		"true-client-ip", "cf-connecting-ip", "cf-connecting-ipv6", "fastly-client-ip",
		"fly-client-ip", "x-envoy-external-address", "x-original-forwarded-for", "x-vercel-forwarded-for":
		return true
	default:
		return strings.HasPrefix(lower, "proxy-") || strings.HasPrefix(lower, "x-forwarded-")
	}
}
