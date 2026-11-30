package fixture

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestFixtureExportPreservesBodyAndDropsSensitiveHeaders(t *testing.T) {
	d := delivery.Delivery{
		Method: "POST", Path: "/hooks/a%2Fb", ForceQuery: true,
		Body: []byte("{\"label\":\"café\",\"amount\":100.00}\r\n"),
		Headers: map[string][]string{
			"Authorization": {"Bearer test"}, "Cookie": {"a=b"}, "x-api-key": {"test"},
			"X-Razorpay-Signature": {"stale"}, "content-type": {"application/json"},
		},
	}
	f, err := FromDelivery(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Headers) != 1 || f.Headers["Content-Type"][0] != "application/json" {
		t.Fatalf("unexpected default headers: %v", f.Headers)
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
