package listener

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestListenerStatusChangesWithoutChangingInFlightCapture(t *testing.T) {
	captured := make(chan delivery.Delivery, 2)
	l, err := Bind(Config{OnDelivery: func(d delivery.Delivery) { captured <- d }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Stop(t.Context()) })

	pipeReader, pipeWriter := io.Pipe()
	defer pipeWriter.Close()
	readStarted := make(chan struct{}, 1)
	req := httptest.NewRequest(http.MethodPost, "/before", statusTestReader{
		Reader: pipeReader, readStarted: readStarted,
	})
	rec := httptest.NewRecorder()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		l.srv.Handler.ServeHTTP(rec, req)
	}()
	select {
	case <-readStarted:
	case <-time.After(time.Second):
		t.Fatal("request never started reading its body")
	}
	if err := l.SetStatus(http.StatusEarlyHints); err == nil || l.Status() != http.StatusOK {
		t.Fatalf("invalid status update returned %v and left status %d", err, l.Status())
	}
	if err := l.SetStatus(http.StatusAccepted); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(pipeWriter, "before"); err != nil {
		t.Fatal(err)
	}
	if err := pipeWriter.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("in-flight request never finished")
	}
	var first delivery.Delivery
	select {
	case first = <-captured:
	case <-time.After(time.Second):
		t.Fatal("in-flight request was not captured")
	}
	if rec.Code != http.StatusOK || first.ResponseStatus != rec.Code {
		t.Fatalf("old response/capture = %d/%d", rec.Code, first.ResponseStatus)
	}

	l.Serve()
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Post(l.URL()+"/after", "text/plain", strings.NewReader("after"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var second delivery.Delivery
	select {
	case second = <-captured:
	case <-time.After(time.Second):
		t.Fatal("new request was not captured")
	}
	if resp.StatusCode != http.StatusAccepted || second.ResponseStatus != resp.StatusCode {
		t.Fatalf("new response/capture = %d/%d", resp.StatusCode, second.ResponseStatus)
	}
}

type statusTestReader struct {
	io.Reader
	readStarted chan<- struct{}
}

func (r statusTestReader) Read(p []byte) (int, error) {
	select {
	case r.readStarted <- struct{}{}:
	default:
	}
	return r.Reader.Read(p)
}
