// Package sign describes webhook providers and signs outgoing requests.
package sign

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Params names the provider, the signing secret and the moment to sign at.
// Time should be the replay's send time (the caller passes time.Now());
// providers reject signatures whose timestamp drifts too far from receipt.
type Params struct {
	Provider string
	Secret   string
	Time     time.Time
}

// Request carries the outgoing method, URL, filtered headers, and body.
// Headers exclude stale signatures for the chosen provider and fields
// supplied by the HTTP transport. Signers must treat Headers and Body as read-only.
type Request struct {
	Method  string
	URL     string
	Headers http.Header
	Body    []byte
	Time    time.Time
}

// Provider describes the headers a signer replaces and which metadata can
// appear in a fixture draft. Sign returns the new header values.
type Provider struct {
	ID               string
	Name             string
	SignatureHeaders []string
	FixtureHeaders   []string
	Sign             func(secret string, r Request) (map[string]string, error)
}

const (
	gitHubSignature   = "X-Hub-Signature-256"
	razorpaySignature = "X-Razorpay-Signature"
	cashfreeSignature = "X-Webhook-Signature"
	cashfreeTimestamp = "X-Webhook-Timestamp"
	shopifySignature  = "X-Shopify-Hmac-SHA256"
	stripeSignature   = "Stripe-Signature"
)

var (
	providersMu sync.RWMutex
	providers   = builtInProviders()
)

func builtInProviders() map[string]Provider {
	descriptors := []Provider{
		{
			ID: "cashfree", Name: "Cashfree Payment Gateway",
			SignatureHeaders: []string{cashfreeSignature, cashfreeTimestamp},
			Sign:             computeCashfree,
		},
		{
			ID: "github", Name: "GitHub",
			SignatureHeaders: []string{gitHubSignature, "X-Hub-Signature"},
			FixtureHeaders:   []string{"X-GitHub-Event", "X-GitHub-Delivery"},
			Sign:             computeGitHub,
		},
		{
			ID: "razorpay", Name: "Razorpay",
			SignatureHeaders: []string{razorpaySignature},
			FixtureHeaders:   []string{"X-Razorpay-Event-Id"},
			Sign:             computeRazorpay,
		},
		{
			ID: "shopify", Name: "Shopify",
			SignatureHeaders: []string{shopifySignature},
			FixtureHeaders:   []string{"X-Shopify-Topic", "X-Shopify-Webhook-Id"},
			Sign:             computeShopify,
		},
		{
			ID: "stripe", Name: "Stripe",
			SignatureHeaders: []string{stripeSignature},
			Sign:             computeStripe,
		},
	}
	registry := make(map[string]Provider, len(descriptors))
	for _, p := range descriptors {
		registry[p.ID] = p
	}
	return registry
}

// Register adds a provider. Provider IDs are unique within the process.
func Register(p Provider) error {
	if p.ID == "" || p.Name == "" || p.Sign == nil || len(p.SignatureHeaders) == 0 {
		return fmt.Errorf("sign: incomplete descriptor for provider %q", p.ID)
	}
	providersMu.Lock()
	defer providersMu.Unlock()
	if _, ok := providers[p.ID]; ok {
		return fmt.Errorf("sign: provider %q is already registered", p.ID)
	}
	providers[p.ID] = p.clone()
	return nil
}

func (p Provider) clone() Provider {
	p.SignatureHeaders = slices.Clone(p.SignatureHeaders)
	p.FixtureHeaders = slices.Clone(p.FixtureHeaders)
	return p
}

// Supported lists the registered provider IDs alphabetically.
func Supported() []string {
	providersMu.RLock()
	defer providersMu.RUnlock()
	return slices.Sorted(maps.Keys(providers))
}

// FixtureHeaderNames returns a case-insensitive allowlist as lowercase names.
// Signature headers always take precedence over exportable metadata.
func FixtureHeaderNames(common ...string) map[string]bool {
	providersMu.RLock()
	defer providersMu.RUnlock()
	names := make(map[string]bool)
	for _, name := range common {
		names[strings.ToLower(name)] = true
	}
	for _, p := range providers {
		for _, name := range p.FixtureHeaders {
			names[strings.ToLower(name)] = true
		}
	}
	for _, p := range providers {
		for _, name := range p.SignatureHeaders {
			delete(names, strings.ToLower(name))
		}
	}
	for _, name := range []string{"authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key"} {
		delete(names, name)
	}
	return names
}

// Lookup returns the descriptor for a registered provider.
func Lookup(id string) (Provider, error) {
	providersMu.RLock()
	p, ok := providers[id]
	providersMu.RUnlock()
	if !ok {
		return Provider{}, fmt.Errorf("sign: unknown provider %q (supported: %s)",
			id, strings.Join(Supported(), ", "))
	}
	return p.clone(), nil
}

// Compute signs r using a descriptor returned by Lookup.
func (p Provider) Compute(secret string, r Request) (map[string]string, error) {
	if secret == "" {
		return nil, fmt.Errorf("sign: %s: empty secret", p.ID)
	}
	return p.Sign(secret, r)
}

func computeGitHub(secret string, r Request) (map[string]string, error) {
	return map[string]string{
		gitHubSignature: "sha256=" + hex.EncodeToString(hmacSHA256([]byte(secret), r.Body)),
	}, nil
}

func computeRazorpay(secret string, r Request) (map[string]string, error) {
	return map[string]string{
		razorpaySignature: hex.EncodeToString(hmacSHA256([]byte(secret), r.Body)),
	}, nil
}

// Cashfree Payment Gateway signs the decimal millisecond timestamp followed
// immediately by the raw body. Both headers must use the same timestamp.
func computeCashfree(secret string, r Request) (map[string]string, error) {
	timestamp := fmt.Sprintf("%d", r.Time.UnixMilli())
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write(r.Body)
	return map[string]string{
		cashfreeTimestamp: timestamp,
		cashfreeSignature: base64.StdEncoding.EncodeToString(mac.Sum(nil)),
	}, nil
}

func computeShopify(secret string, r Request) (map[string]string, error) {
	return map[string]string{
		shopifySignature: base64.StdEncoding.EncodeToString(hmacSHA256([]byte(secret), r.Body)),
	}, nil
}

// computeStripe signs the Stripe wire format: the header value is
// "t=<unix seconds>,v1=<hex>" where v1 is HMAC-SHA256 over "<t>.<body>".
// The full endpoint secret, including any "whsec_" prefix, is the HMAC key.
func computeStripe(secret string, r Request) (map[string]string, error) {
	t := r.Time.Unix()
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d.", t) // hash.Hash.Write never returns an error.
	mac.Write(r.Body)
	return map[string]string{
		stripeSignature: fmt.Sprintf("t=%d,v1=%s", t, hex.EncodeToString(mac.Sum(nil))),
	}, nil
}

// hmacSHA256 is HMAC-SHA256(key, body) in one slice.
func hmacSHA256(key, body []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	return mac.Sum(nil)
}
