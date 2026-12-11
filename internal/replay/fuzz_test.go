package replay

import (
	"net/http"
	"strings"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
)

func FuzzReplayFormatting(f *testing.F) {
	f.Add("http://127.0.0.1:4040/base//", "don't change this")
	f.Add("http://[::1]:9000", "@body")
	f.Add("https://example.invalid/?key=x", "line\nbody")
	f.Fuzz(func(t *testing.T, base, body string) {
		if len(base)+len(body) > 16<<10 {
			t.Skip()
		}
		d := delivery.Delivery{Method: http.MethodPost, Path: "/path", Body: []byte(body)}
		if base != "" && ValidateTarget(base) == nil {
			if _, err := http.NewRequest(d.Method, RequestURL(base, d), nil); err != nil {
				t.Fatalf("validated URL cannot create an HTTP request: %v", err)
			}
		}
		quoted := shellQuote(body)
		inside := quoted[1 : len(quoted)-1]
		if strings.ReplaceAll(inside, `'\''`, "'") != body {
			t.Fatal("shell quote changed the literal")
		}
		if cmd := ToCurl(base, d); !strings.HasPrefix(cmd, "curl ") && !strings.HasPrefix(cmd, "# ") {
			t.Fatal("unexpected cURL output")
		}
	})
}
