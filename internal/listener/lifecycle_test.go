package listener

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/capture"
	"github.com/DJJW26/hookline/internal/delivery"
)

func TestCaptureQueueAcknowledgesAcceptedWorkAndRejectsOverflow(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	hub := capture.New(1, 1<<20, func(d delivery.Delivery) {
		if d.Path == "/first" {
			close(entered)
			<-release
		}
	}, nil)
	defer func() {
		close(release)
		_ = hub.Stop(t.Context())
	}()
	l, err := Start(Config{Admit: hub.Offer})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Stop(t.Context())
	client := &http.Client{Timeout: 2 * time.Second}
	for i, path := range []string{"/first", "/queued", "/overflow"} {
		resp, err := client.Post(l.URL()+path, "text/plain", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, readErr := io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if i < 2 && (resp.StatusCode != 200 || resp.Header.Get("X-Hookline-ID") == "") {
			t.Fatalf("accepted request %s: %d", path, resp.StatusCode)
		}
		if i == 2 && (resp.StatusCode != 503 || resp.Header.Get("Retry-After") != "1" || resp.Header.Get("X-Hookline-ID") != "") {
			t.Fatalf("overflow request: %d %v", resp.StatusCode, resp.Header)
		}
		if i == 0 {
			<-entered
		}
	}
}

func TestReceiptCompletesWhileCaptureCallbackIsPaused(t *testing.T) {
	const receipt = "hookline\n"
	for _, tc := range []struct {
		name   string
		method string
		status int
		body   string
		length string
	}{
		{"post", http.MethodPost, http.StatusAccepted, receipt, "9"},
		{"head", http.MethodHead, http.StatusOK, "", "9"},
		{"no content", http.MethodPost, http.StatusNoContent, "", ""},
		{"reset content", http.MethodPost, http.StatusResetContent, "", "0"},
		{"not modified", http.MethodGet, http.StatusNotModified, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered := make(chan delivery.Delivery, 1)
			release := make(chan struct{})
			l, err := Start(Config{Status: tc.status, OnDelivery: func(d delivery.Delivery) {
				entered <- d
				<-release
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				close(release)
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := l.Stop(ctx); err != nil {
					t.Error(err)
				}
			}()
			client := &http.Client{Timeout: 5 * time.Second}
			defer client.CloseIdleConnections()
			req, err := http.NewRequestWithContext(t.Context(), tc.method, l.URL()+"/capture", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("reading full receipt while callback is paused: %v", err)
			}
			if resp.StatusCode != tc.status || string(body) != tc.body || resp.Header.Get("Content-Length") != tc.length || len(resp.TransferEncoding) != 0 {
				t.Fatalf("receipt status = %d, body = %q, length = %q, transfer encoding = %v", resp.StatusCode, body, resp.Header.Get("Content-Length"), resp.TransferEncoding)
			}
			select {
			case d := <-entered:
				if d.ID == "" || d.ID != resp.Header.Get("X-Hookline-ID") || d.ResponseStatus != tc.status {
					t.Fatalf("capture ID = %q, receipt ID = %q, captured status = %d", d.ID, resp.Header.Get("X-Hookline-ID"), d.ResponseStatus)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("capture callback did not start")
			}
		})
	}
}

func TestServeErrorsReportsUnexpectedTermination(t *testing.T) {
	l, err := Bind(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Stop(context.Background())
	if err := l.ln.Close(); err != nil {
		t.Fatal(err)
	}
	l.Serve()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case err, ok := <-l.ServeErrors():
		if !ok || !errors.Is(err, net.ErrClosed) {
			t.Fatalf("serve error = %v, channel open = %v", err, ok)
		}
	case <-ctx.Done():
		t.Fatal("unexpected serve termination was lost")
	}
	select {
	case _, open := <-l.ServeErrors():
		if open {
			t.Fatal("more than one serve error")
		}
	case <-ctx.Done():
		t.Fatal("serve errors channel remained open")
	}
}

func TestServeErrorsClosesQuietlyOnStop(t *testing.T) {
	for _, serve := range []bool{false, true} {
		l, err := Bind(Config{})
		if err != nil {
			t.Fatal(err)
		}
		if serve {
			l.Serve()
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		if err := l.Stop(ctx); err != nil {
			cancel()
			t.Fatal(err)
		}
		select {
		case err, open := <-l.ServeErrors():
			if open {
				t.Errorf("normal shutdown reported a serve error: %v", err)
			}
		case <-ctx.Done():
			t.Error("serve errors channel remained open after Stop")
		}
		cancel()
	}
}
