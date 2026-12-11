package replay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestPreparedReplayMatchesCurlOnLoopback(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("cURL executable is unavailable")
	}
	sh := replayTestShell(t)
	headers := http.Header{
		"Host":                {"capture.invalid"},
		"Connection":          {"X-Transport-Only"},
		"X-Transport-Only":    {"original hop"},
		"pRoXy-Authorization": {"original proxy"},
		"fOrWaRdEd":           {"for=192.0.2.1"},
		"Via":                 {"1.1 original-tunnel"},
		"x-forwarded-for":     {"192.0.2.1"},
		"X-Forwarded-Host":    {"capture.invalid"},
		"X-Forwarded-Proto":   {"https"},
		"X-Real-IP":           {"192.0.2.1"},
		"True-Client-IP":      {"192.0.2.1"},
		"CF-Connecting-IP":    {"192.0.2.1"},
		"Fastly-Client-IP":    {"192.0.2.1"},
		"X-Forwarding-Mode":   {"application policy"},
		"X-Empty":             {""},
		"X-Multiple":          {"one", "two's"},
		"Stripe-Signature":    {"original signature"},
	}
	kept := http.Header{
		"X-Forwarding-Mode": {"application policy"},
		"X-Empty":           {""},
		"X-Multiple":        {"one", "two's"},
		"Stripe-Signature":  {"original signature"},
	}
	type received struct {
		method, target, host string
		body                 string
		headers              http.Header
	}
	requests := make(chan received, 2)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		requests <- received{r.Method, r.RequestURI, r.Host, string(body), r.Header}
		w.Header().Set("Content-Length", "10")
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, "ok replay!")
		}
	}))
	srv.Config.DisableGeneralOptionsHandler = true
	srv.Start()
	defer srv.Close()
	for _, tc := range []struct {
		method, path, body, wire string
		bareQuery                bool
	}{
		{http.MethodPost, "/a/../hook%2fnext", "@plain 'body'\n", "/base//a/../hook%2fnext?", true},
		{http.MethodOptions, "*", "", "*", false},
		{http.MethodHead, "/head", "", "/base//head", false},
	} {
		t.Run(tc.method, func(t *testing.T) {
			d := delivery.Delivery{Method: tc.method, Path: tc.path, ForceQuery: tc.bareQuery, Headers: headers, Body: []byte(tc.body)}
			target := srv.URL + "/base//"
			if _, err := Do(t.Context(), target, d); err != nil {
				t.Fatal(err)
			}
			export, err := ExportCurl(target, d)
			if err != nil {
				t.Fatal(err)
			}
			// The generated command contains only this test's synthetic request and loopback URL.
			cmd := exec.CommandContext(t.Context(), sh, "-c", "curl() { command curl --disable --noproxy '*' --max-time 5 \"$@\"; }; "+export) // #nosec G204 -- Runs the synthetic loopback export being verified.
			cmd.Env = append(os.Environ(), "MSYS2_ARG_CONV_EXCL=*")
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("cURL export: %v\n%s", err, output)
			}
			for _, adapter := range []string{"HTTP", "cURL"} {
				select {
				case got := <-requests:
					if got.method != tc.method || got.target != tc.wire || got.host != strings.TrimPrefix(srv.URL, "http://") || got.body != tc.body {
						t.Errorf("%s received %s %q at %q with body %q", adapter, got.method, got.target, got.host, got.body)
					}
					for captured := range headers {
						name := http.CanonicalHeaderKey(captured)
						if actual := got.headers.Values(name); !slices.Equal(actual, kept.Values(name)) {
							t.Errorf("%s header %s = %q, want %q", adapter, name, actual, kept.Values(name))
						}
					}
					if ct := got.headers.Get("Content-Type"); ct != "" {
						t.Errorf("%s invented Content-Type %q", adapter, ct)
					}
				case <-time.After(time.Second):
					t.Fatalf("receiver saw no %s request", adapter)
				}
			}
		})
	}
}

func replayTestShell(t *testing.T) string {
	t.Helper()
	if sh, err := exec.LookPath("sh"); err == nil {
		return sh
	}
	if runtime.GOOS == "windows" {
		if git, err := exec.LookPath("git"); err == nil {
			sh := filepath.Join(filepath.Dir(filepath.Dir(git)), "bin", "bash.exe")
			if _, err := os.Stat(sh); err == nil {
				return sh
			}
		}
	}
	t.Skip("POSIX shell is unavailable")
	return ""
}
