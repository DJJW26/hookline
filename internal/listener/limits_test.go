package listener

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestListenerClosesConnectionsWithIncompleteHeaders(t *testing.T) {
	l, err := Bind(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Stop(t.Context())
	if l.srv.ReadHeaderTimeout <= 0 || l.srv.ReadTimeout <= 0 ||
		l.srv.WriteTimeout <= l.srv.ReadTimeout || l.srv.IdleTimeout <= 0 {
		t.Fatal("expected bounded reads, writes, and keep-alive idle time")
	}
	l.srv.ReadHeaderTimeout = 30 * time.Millisecond
	l.Serve()

	conn, err := net.DialTimeout("tcp", l.ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "POST /capture HTTP/1.1\r\nHost: localhost\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(conn); err != nil {
		t.Fatalf("incomplete headers should make the server close its connection: %v", err)
	}
}

func TestListenerRejectsOverloadAndRecovers(t *testing.T) {
	recording := make(chan struct{})
	release := make(chan struct{})
	l, err := Start(Config{
		MaxConcurrentCaptures: 1,
		OnDelivery: func(d delivery.Delivery) {
			if d.Path == "/first" {
				close(recording)
				<-release
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Stop(t.Context())
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	firstResult := make(chan error, 1)
	go func() {
		resp, err := client.Post(l.URL()+"/first", "text/plain", strings.NewReader("first"))
		if err == nil {
			_, err = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		firstResult <- err
	}()
	select {
	case <-recording:
	case <-time.After(time.Second):
		t.Fatal("first capture never reached its callback")
	}

	// Send only headers. The listener must reject the upload before reading
	// its body or sending the 100 Continue response that would admit it.
	conn, err := net.DialTimeout("tcp", l.ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "POST /second HTTP/1.1\r\nHost: localhost\r\nContent-Length: 10\r\nExpect: 100-continue\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "1" ||
		resp.Header.Get("X-Hookline-ID") != "" {
		t.Fatalf("overloaded response = %d %v", resp.StatusCode, resp.Header)
	}

	close(release)
	if err := <-firstResult; err != nil {
		t.Fatal(err)
	}
	resp, err = client.Post(l.URL()+"/third", "text/plain", strings.NewReader("third"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Hookline-ID") == "" {
		t.Fatalf("recovered response = %d %v", resp.StatusCode, resp.Header)
	}
}
