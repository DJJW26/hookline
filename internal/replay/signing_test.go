package replay

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" // #nosec G505 -- Twilio's published HMAC-SHA1 test vector.
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/sign"
)

// Signing integration: Do must override — not append — the provider's
// signature headers, computed over the replay body. Expected values are
// re-derived here with crypto/hmac, independent of internal/sign.

// refHMAC is the reference HMAC-SHA256 the expectations are built from.
func refHMAC(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(msg)
	return mac.Sum(nil)
}

var sigTS = time.Unix(1761400000, 0).UTC()

// wantStripeHeader builds the expected Stripe-Signature value for key.
func wantStripeHeader(key []byte, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	return fmt.Sprintf("t=%s,v1=%s", ts, hex.EncodeToString(refHMAC(key, []byte(ts+"."+string(body)))))
}

func TestDoSigningOverridesCapturedSignature(t *testing.T) {
	body := []byte(`{"edited":true,"n":2}`)
	whsec := "whsec_stripe-replay-test"
	githubSecret := "gh-secret-42"
	shopifySecret := "shpss-42"
	razorpaySecret := "razorpay-test-secret"
	cashfreeSecret := "cashfree-test-secret"
	cashfreeTime := sigTS.Add(78 * time.Millisecond)
	cashfreeTimestamp := "1761400000078"

	tests := []struct {
		name       string
		opt        Option
		sigHeader  string // header the provider checks
		staleValue string // what the original capture carried
		want       string // exact value the target must receive
		timestamp  string // expected replacement x-webhook-timestamp, when used
	}{
		{
			name:       "stripe bare secret",
			opt:        WithSigning(sign.Params{Provider: "stripe", Secret: "rk_live_bare", Time: sigTS}),
			sigHeader:  "Stripe-Signature",
			staleValue: "t=1,v1=deadbeef",
			want:       wantStripeHeader([]byte("rk_live_bare"), sigTS, body),
		},
		{
			name:       "stripe uses the full whsec_ secret",
			opt:        WithSigning(sign.Params{Provider: "stripe", Secret: whsec, Time: sigTS}),
			sigHeader:  "Stripe-Signature",
			staleValue: "t=1,v1=deadbeef",
			want:       wantStripeHeader([]byte(whsec), sigTS, body),
		},
		{
			name:       "github",
			opt:        WithSigning(sign.Params{Provider: "github", Secret: githubSecret, Time: sigTS}),
			sigHeader:  "X-Hub-Signature-256",
			staleValue: "sha256=0000000000000000000000000000000000000000000000000000000000000000",
			want:       "sha256=" + hex.EncodeToString(refHMAC([]byte(githubSecret), body)),
		},
		{
			name:       "shopify",
			opt:        WithSigning(sign.Params{Provider: "shopify", Secret: shopifySecret, Time: sigTS}),
			sigHeader:  "X-Shopify-Hmac-SHA256",
			staleValue: "c3RhbGUtYmFzZTY0",
			want:       base64.StdEncoding.EncodeToString(refHMAC([]byte(shopifySecret), body)),
		},
		{
			name:       "razorpay",
			opt:        WithSigning(sign.Params{Provider: "razorpay", Secret: razorpaySecret, Time: sigTS}),
			sigHeader:  "X-Razorpay-Signature",
			staleValue: "deadbeef",
			want:       hex.EncodeToString(refHMAC([]byte(razorpaySecret), body)),
		},
		{
			name:       "cashfree",
			opt:        WithSigning(sign.Params{Provider: "cashfree", Secret: cashfreeSecret, Time: cashfreeTime}),
			sigHeader:  "X-Webhook-Signature",
			staleValue: "c3RhbGU=",
			want:       base64.StdEncoding.EncodeToString(refHMAC([]byte(cashfreeSecret), []byte(cashfreeTimestamp+string(body)))),
			timestamp:  cashfreeTimestamp,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got, gotTimestamps []string
			var gotBody []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Values(tc.sigHeader)
				if tc.name == "github" && r.Header.Get("X-Hub-Signature") != "" {
					t.Error("GitHub replay forwarded the stale legacy signature")
				}
				gotTimestamps = r.Header.Values("X-Webhook-Timestamp")
				gotBody, _ = io.ReadAll(r.Body)
				w.WriteHeader(200)
			}))
			defer srv.Close()

			d := delivery.Delivery{
				ID:     "d-sign",
				Method: "POST",
				Path:   "/webhook",
				Headers: map[string][]string{
					"Content-Type": {"application/json"},
					tc.sigHeader:   {tc.staleValue}, // stale signature from the capture
				},
				Body: body,
			}
			if tc.timestamp != "" {
				d.Headers["x-webhook-timestamp"] = []string{"1", "2"}
			}
			if tc.name == "github" {
				d.Headers["x-hub-signature"] = []string{"sha1=deadbeef"}
			}
			res, err := Do(context.Background(), srv.URL, d, tc.opt)
			if err != nil {
				t.Fatalf("Do error: %v", err)
			}
			if res.StatusCode != http.StatusOK {
				t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
			}
			if len(got) != 1 {
				t.Fatalf("%s received %d values (%v), want exactly 1 — headers must be overridden, not appended",
					tc.sigHeader, len(got), got)
			}
			if got[0] == tc.staleValue {
				t.Fatalf("%s still carries the stale captured signature %q", tc.sigHeader, got[0])
			}
			if got[0] != tc.want {
				t.Errorf("%s = %q, want %q", tc.sigHeader, got[0], tc.want)
			}
			if tc.timestamp != "" && (len(gotTimestamps) != 1 || gotTimestamps[0] != tc.timestamp) {
				t.Errorf("X-Webhook-Timestamp = %q, want one value %q", gotTimestamps, tc.timestamp)
			}
			if string(gotBody) != string(body) {
				t.Errorf("replayed body = %q, want %q", gotBody, body)
			}
		})
	}
}

const (
	twilioFormProvider  = "test-twilio-form"
	twilioFormSignature = "X-Twilio-Signature"
	twilioFormType      = "application/x-www-form-urlencoded"
	twilioFormBody      = "Digits=1234&To=%2B18005551212&From=%2B14158675310&Caller=%2B14158675310&CallSid=CA1234567890ABCDE"
)

var registerTwilioForm = sync.OnceValue(func() error {
	return sign.Register(sign.Provider{
		ID: twilioFormProvider, Name: "Twilio form test signer",
		SignatureHeaders: []string{twilioFormSignature},
		Sign: func(secret string, r sign.Request) (map[string]string, error) {
			if r.Method != http.MethodPost || r.Headers.Get("Content-Type") != twilioFormType {
				return nil, fmt.Errorf("expected a form POST")
			}
			for _, name := range []string{"Host", "Connection", "X-Connection-Only", "Forwarded", "X-Forwarded-For", "X-Real-IP", twilioFormSignature} {
				if r.Headers.Get(name) != "" {
					return nil, fmt.Errorf("signer received stale header %s", name)
				}
			}
			fields, err := url.ParseQuery(string(r.Body))
			if err != nil {
				return nil, err
			}
			mac := hmac.New(sha1.New, []byte(secret)) // #nosec G401 -- Twilio's published HMAC-SHA1 test vector.
			_, _ = io.WriteString(mac, r.URL)
			for _, key := range slices.Sorted(maps.Keys(fields)) {
				for _, value := range fields[key] {
					_, _ = io.WriteString(mac, key+value)
				}
			}
			return map[string]string{twilioFormSignature: base64.StdEncoding.EncodeToString(mac.Sum(nil))}, nil
		},
	})
})

func TestDoSignsFinalRequestURL(t *testing.T) {
	if err := registerTwilioForm(); err != nil {
		t.Fatal(err)
	}
	// Twilio's published form-POST vector at https://www.twilio.com/docs/usage/security.
	const secret = "12345"
	provider, err := sign.Lookup(twilioFormProvider)
	if err != nil {
		t.Fatal(err)
	}
	vector, err := provider.Compute(secret, sign.Request{
		Method: http.MethodPost, URL: "https://example.com/myapp.php?foo=1&bar=2",
		Headers: http.Header{"Content-Type": {twilioFormType}}, Body: []byte(twilioFormBody),
	})
	if want := "L/OH5YylLD5NRKLltdqwSvS0BnU="; err != nil || vector[twilioFormSignature] != want {
		t.Fatalf("published vector = %v, %v, want %q", vector, err, want)
	}

	const wantURI = "/base/my%2Fapp.php?foo=1&bar=%2B2"
	const signedFields = "CallSidCA1234567890ABCDECaller+14158675310Digits1234From+14158675310To+18005551212"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != wantURI || r.Method != http.MethodPost {
			http.Error(w, fmt.Sprintf("unexpected request %s %s", r.Method, r.RequestURI), http.StatusBadRequest)
			return
		}
		mac := hmac.New(sha1.New, []byte(secret)) // #nosec G401 -- Twilio's published HMAC-SHA1 test vector.
		_, _ = io.WriteString(mac, "http://"+r.Host+wantURI+signedFields)
		want := []string{base64.StdEncoding.EncodeToString(mac.Sum(nil))}
		if got := r.Header.Values(twilioFormSignature); !slices.Equal(got, want) {
			http.Error(w, fmt.Sprintf("signature = %v, want %v", got, want), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	d := delivery.Delivery{
		Method: http.MethodPost, Path: "/my%2Fapp.php", Query: "foo=1&bar=%2B2", Body: []byte(twilioFormBody),
		Headers: map[string][]string{
			"content-type": {twilioFormType}, "host": {"capture.example"},
			"connection": {"X-Connection-Only"}, "X-Connection-Only": {"captured"},
			"forwarded": {"for=192.0.2.1"}, "x-forwarded-for": {"192.0.2.1"}, "x-real-ip": {"192.0.2.1"},
			"x-twilio-signature": {"stale", "older"},
		},
	}
	res, err := Do(context.Background(), srv.URL+"/base/", d, WithSigning(sign.Params{Provider: twilioFormProvider, Secret: secret}))
	if err != nil || res.StatusCode != http.StatusNoContent {
		t.Fatalf("replay = HTTP %d %s, %v", res.StatusCode, res.Body, err)
	}
}

// Without WithSigning the captured signature header must pass through
// untouched — the option is opt-in and existing behavior cannot change.
func TestDoWithoutSigningForwardsCapturedSignature(t *testing.T) {
	stale := "t=1,v1=deadbeef"
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Values("Stripe-Signature")
		w.WriteHeader(200)
	}))
	defer srv.Close()

	d := delivery.Delivery{
		Method:  "POST",
		Path:    "/webhook",
		Headers: map[string][]string{"Stripe-Signature": {stale}},
		Body:    []byte(`{}`),
	}
	if _, err := Do(context.Background(), srv.URL, d); err != nil {
		t.Fatalf("Do error: %v", err)
	}
	if len(got) != 1 || got[0] != stale {
		t.Errorf("no-signing replay changed the signature: got %v, want [%q]", got, stale)
	}
}

// A signing failure (here: unknown provider) must abort the replay — never
// send the request carrying the stale captured signature.
func TestDoSigningErrorAbortsSend(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	d := delivery.Delivery{
		Method:  "POST",
		Path:    "/webhook",
		Headers: map[string][]string{"Stripe-Signature": {"t=1,v1=deadbeef"}},
		Body:    []byte(`{}`),
	}
	_, err := Do(context.Background(), srv.URL, d,
		WithSigning(sign.Params{Provider: "slack", Secret: "x", Time: sigTS}))
	if err == nil {
		t.Fatal("Do with unknown signing provider returned nil error")
	}
	if !strings.Contains(err.Error(), "unknown provider") {
		t.Errorf("error %q does not name the signing problem", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("target received %d requests; a signing failure must abort the send", n)
	}
}

func TestPreparedJobFreezesRequestAndSignsAtSend(t *testing.T) {
	const secret = "test-stripe-secret"
	const originalBody = "reviewed payload"
	type captured struct {
		body, header, signature string
	}
	received := make(chan captured, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		received <- captured{string(body), r.Header.Get("X-Application"), r.Header.Get("Stripe-Signature")}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	d := delivery.Delivery{
		ID: "capture", Method: http.MethodPost, Path: "/review%2fpayload", Body: []byte(originalBody),
		Headers: map[string][]string{"X-Application": {"reviewed"}, "Stripe-Signature": {"stale"}},
	}
	p, err := Prepare(srv.URL, d, WithSigning(sign.Params{Provider: "stripe", Secret: secret}))
	if err != nil {
		t.Fatal(err)
	}
	if !p.signing.Time.IsZero() || p.URL() != srv.URL+d.Path || p.RequestTarget() != d.Path {
		t.Fatalf("prepared request changed send time or destination: %q %q", p.URL(), p.RequestTarget())
	}
	d.Body[0] = 'X'
	d.Headers["X-Application"][0] = "changed during review"
	d.Path = "/changed"
	engine := NewEngine(1, 0)
	defer engine.Close()
	start := time.Now()
	out := engine.Run(t.Context(), Job{Delivery: d, Prepared: p, Target: "invalid"})
	if out.Err != nil || out.Result.StatusCode != http.StatusNoContent || out.DeliveryID != d.ID {
		t.Fatalf("replay outcome: %+v", out)
	}
	got := <-received
	if got.body != originalBody || got.header != "reviewed" {
		t.Errorf("receiver saw body %q, app header %q", got.body, got.header)
	}
	tsField, _, _ := strings.Cut(got.signature, ",")
	seconds, err := strconv.ParseInt(strings.TrimPrefix(tsField, "t="), 10, 64)
	if err != nil || seconds < start.Unix() || seconds > out.At.Unix() {
		t.Fatalf("signature timestamp is outside the send interval: %q", tsField)
	}
	if want := wantStripeHeader([]byte(secret), time.Unix(seconds, 0), []byte(originalBody)); got.signature != want {
		t.Errorf("signature = %q, want %q", got.signature, want)
	}
}
