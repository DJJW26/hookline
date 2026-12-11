package replay

import (
	"errors"
	"strings"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestExportCurlReturnsTypedErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    delivery.Delivery
		want error
	}{
		{"truncated", delivery.Delivery{Method: "POST", Path: "/", Truncated: true}, ErrTruncatedBody},
		{"binary", delivery.Delivery{Method: "POST", Path: "/", Body: []byte{0}}, ErrCurlBinaryBody},
		{"HEAD body", delivery.Delivery{Method: "HEAD", Path: "/", Body: []byte("hello")}, ErrCurlHeadBody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := ExportCurl("http://127.0.0.1", tc.d)
			var exportErr *CurlExportError
			if cmd != "" || !errors.As(err, &exportErr) || !errors.Is(err, tc.want) {
				t.Fatalf("ExportCurl = %q, %v, want CurlExportError wrapping %v", cmd, err, tc.want)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "plain", want: "'plain'"},
		{in: "", want: "''"},
		{in: "it's", want: `'it'\''s'`},
		{in: "a'b'c", want: `'a'\''b'\''c'`},
		{in: "double \"quote\"", want: `'double "quote"'`},
		{in: "$HOME `cmd` \\ ;|&", want: `'$HOME ` + "`cmd`" + ` \ ;|&'`},
	}
	for _, tc := range tests {
		if got := shellQuote(tc.in); got != tc.want {
			t.Errorf("shellQuote(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestToCurlHeaderFlagsCount(t *testing.T) {
	d := delivery.Delivery{
		Method: "POST",
		Path:   "/c",
		Headers: map[string][]string{
			"B": {"2", "1"}, // values render in stored order
			"A": {"0"},
		},
	}
	out := ToCurl("http://h", d)
	// Header names render sorted regardless of map iteration order.
	aIdx := strings.Index(out, "-H 'A: 0'")
	b1Idx := strings.Index(out, "-H 'B: 2'")
	b2Idx := strings.Index(out, "-H 'B: 1'")
	if aIdx < 0 || b1Idx < 0 || b2Idx < 0 {
		t.Fatalf("missing -H flags in output: %s", out)
	}
	if aIdx > b1Idx || aIdx > b2Idx {
		t.Errorf("header A must render before header B: %s", out)
	}
	if got := strings.Count(out, "-H "); got != 3 {
		t.Errorf("count of -H flags = %d, want 3 (output: %s)", got, out)
	}
}

func TestToCurlKeepsMethodURLAndAtBodyLiteral(t *testing.T) {
	d := delivery.Delivery{Method: "X'CUSTOM", Path: "/hook", Query: "items=[1-2]", Body: []byte("@literal")}
	want := `curl --globoff --path-as-is -X 'X'\''CUSTOM' --url 'http://localhost:4040/hook?items=[1-2]' -H 'Content-Type:' --data-raw '@literal'`
	if got := ToCurl("http://localhost:4040", d); got != want {
		t.Fatalf("ToCurl() = %q, want %q", got, want)
	}
}

func TestToCurlHeadUsesHeadMode(t *testing.T) {
	d := delivery.Delivery{Method: "HEAD", Path: "/hook"}
	want := "curl --globoff --path-as-is --head --url 'http://localhost:4040/hook'"
	if got := ToCurl("http://localhost:4040", d); got != want {
		t.Fatalf("ToCurl(HEAD) = %q, want %q", got, want)
	}
	d.Body = []byte("test")
	if got := ToCurl("http://localhost:4040", d); !strings.HasPrefix(got, "# cURL export unavailable: HEAD request has a body") {
		t.Fatalf("HEAD body produced an executable export: %q", got)
	}
}

func TestToCurlPreservesDotSegmentsAndEmptyHeaders(t *testing.T) {
	d := delivery.Delivery{
		Method: "GET", Path: "/a/../hook",
		Headers: map[string][]string{"X-Empty": {""}, "X-Mixed": {"", "value"}},
	}
	want := `curl --globoff --path-as-is -X 'GET' --url 'http://localhost:4040/a/../hook' -H 'X-Empty;' -H 'X-Mixed;' -H 'X-Mixed: value'`
	if got := ToCurl("http://localhost:4040", d); got != want {
		t.Fatalf("ToCurl() = %q, want %q", got, want)
	}
}

func TestToCurlInvalidUTF8TreatedAsBinary(t *testing.T) {
	// High-bit invalid UTF-8 must not be stringified (U+FFFD corruption);
	// it belongs on the @file path.
	d := delivery.Delivery{
		Method:  "POST",
		Path:    "/bin",
		Headers: map[string][]string{},
		Body:    []byte{'o', 'k', 0xC3, 0x28}, // invalid sequence
	}
	got := ToCurl("http://localhost:4040", d)
	if !strings.Contains(got, "binary body") {
		t.Errorf("invalid UTF-8 should take the binary path, got %q", got)
	}
}

func TestToCurlChecksBinaryBytesBeyondDisplayProbe(t *testing.T) {
	for _, tail := range []string{"\x00", "\xff"} {
		d := delivery.Delivery{
			Method: "POST", Path: "/hook", Headers: map[string][]string{"Content-Type": {"application/json"}},
			Body: []byte(strings.Repeat("x", 512) + tail),
		}
		got := ToCurl("http://localhost:4040", d)
		if !strings.HasPrefix(got, "# cURL export unavailable: binary body (513 bytes)") || strings.Contains(got, tail) || strings.Contains(got, "curl --") {
			t.Fatalf("binary body with tail %q was inlined: %q", tail, got)
		}
	}
}

func TestToCurlTruncatedCaptureReturnsOnlyNotice(t *testing.T) {
	d := delivery.Delivery{
		Method:    "POST",
		Path:      "/hooks/partial",
		Headers:   map[string][]string{"Content-Type": {"application/json"}},
		Body:      []byte(`{"incomplete":`),
		Truncated: true,
	}
	got := ToCurl("http://localhost:4040", d)
	want := "# cURL export unavailable: captured body was truncated. Capture the full request and try again."
	if got != want {
		t.Errorf("ToCurl on truncated capture = %q, want %q", got, want)
	}
}
