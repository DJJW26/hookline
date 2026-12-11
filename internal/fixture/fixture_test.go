package fixture

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/sign"
)

func TestFixtureRejectsInvalidHTTPHeadersBeforeSaving(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, value, field string }{
		{"X Invalid", "private-fixture-value", "name"},
		{"X-Café", "private-fixture-value", "name"},
		{"X-Test", "private-fixture-value\r\n", "value"},
		{"X-Test", "private-fixture-value\x7f", "value"},
	} {
		f := Fixture{Version: 1, Method: "POST", Path: "/", Headers: map[string][]string{tc.name: {tc.value}}}
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Decode(bytes.NewReader(raw))
		if err == nil || !strings.Contains(err.Error(), "header "+tc.field) || strings.Contains(err.Error(), "private-fixture-value") {
			t.Fatalf("invalid header %s returned %v", tc.field, err)
		}
		path := filepath.Join(t.TempDir(), "invalid.json")
		if err := f.Save(path); err == nil {
			t.Fatal("invalid fixture was saved")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("invalid fixture created a file: %v", err)
		}
	}
	valid := Fixture{Version: 1, Method: "POST", Path: "/", Headers: map[string][]string{"X_Example": {"café\tvalue", ""}}}
	if _, err := valid.Encode(); err != nil {
		t.Fatalf("valid header rejected: %v", err)
	}
}

func TestFixtureExportPreservesBodyAndDropsSensitiveHeaders(t *testing.T) {
	t.Parallel()
	wantHeaders := map[string][]string{
		"Content-Type": {"application/json"}, "X-Github-Event": {"push"}, "X-Github-Delivery": {"github-test-id"},
		"X-Shopify-Topic": {"orders/create"}, "X-Shopify-Webhook-Id": {"shopify-test-id"},
		"X-Razorpay-Event-Id": {"razorpay-test-id"}, "X-Webhook-Version": {"1"}, "X-Idempotency-Key": {"test-id"},
	}
	d := delivery.Delivery{
		Method: "POST", Path: "/hooks/a%2Fb", ForceQuery: true,
		Body: []byte("{\"label\":\"café\",\"amount\":100.00}\r\n"),
		Headers: map[string][]string{
			"Authorization": {"Bearer test"}, "Cookie": {"a=b"}, "x-api-key": {"test"},
			"X-Razorpay-Signature": {"stale"}, "x-hub-signature": {"stale"}, "X-Hub-Signature-256": {"stale"},
			"X-Shopify-Hmac-Sha256": {"stale"}, "stripe-signature": {"stale"},
			"X-Webhook-Signature": {"stale"}, "X-Webhook-Timestamp": {"1"},
		},
	}
	for name, values := range wantHeaders {
		d.Headers[strings.ToLower(name)] = values
	}
	f, err := FromDelivery(d)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.EqualFunc(f.Headers, wantHeaders, slices.Equal) {
		t.Fatalf("fixture headers = %v, want %v", f.Headers, wantHeaders)
	}
	path := filepath.Join(t.TempDir(), "reviewed.json")
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(path); !os.IsExist(err) {
		t.Fatalf("expected file-exists error, got %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	got := decoded.Delivery()
	if !bytes.Equal(got.Body, d.Body) || got.URL() != "/hooks/a%2Fb?" {
		t.Fatalf("request bytes or target changed: %s %q", got.URL(), got.Body)
	}
	d.Truncated = true
	if _, err := FromDelivery(d); err == nil {
		t.Fatal("truncated delivery should not export")
	}
}

var registerFixtureTestProvider = sync.OnceValue(func() error {
	return sign.Register(sign.Provider{
		ID: "test-fixture-metadata", Name: "Fixture metadata test provider",
		SignatureHeaders: []string{"X-Test-Fixture-Signature"},
		FixtureHeaders: []string{
			"X-Test-Fixture-Event", "x-test-fixture-signature",
			"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "X-API-Key",
		},
		Sign: func(string, sign.Request) (map[string]string, error) {
			return map[string]string{"X-Test-Fixture-Signature": "new-signature"}, nil
		},
	})
})

func TestFixtureExportUsesProviderMetadataWithoutCredentials(t *testing.T) {
	t.Parallel()
	if err := registerFixtureTestProvider(); err != nil {
		t.Fatal(err)
	}
	f, err := FromDelivery(delivery.Delivery{
		Method: "POST", Path: "/",
		Headers: map[string][]string{
			"x-test-fixture-event": {"record.created"}, "x-test-fixture-signature": {"signature"},
			"authorization": {"Bearer test"}, "Proxy-Authorization": {"Basic test"},
			"Cookie": {"a=b"}, "Set-Cookie": {"c=d"}, "X-Api-Key": {"test"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"X-Test-Fixture-Event": {"record.created"}}
	if !maps.EqualFunc(f.Headers, want, slices.Equal) {
		t.Fatalf("fixture headers = %v, want %v", f.Headers, want)
	}
}
