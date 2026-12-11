package ui

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
)

func TestListenerFailureStaysOfflineAfterToastExpires(t *testing.T) {
	m := newTestApp(t, nil)
	if !strings.Contains(m.headerLine(), "[LIVE]") {
		t.Fatal("configured listener did not start live")
	}
	m.Update(listenerStoppedMsg{})
	if !strings.Contains(m.headerLine(), "[LIVE]") {
		t.Fatal("quiet channel closure unexpectedly changed the live indicator")
	}
	m.Update(listenerStoppedMsg{err: errors.New("socket closed unexpectedly")})
	if msg := m.statusLine(); !strings.Contains(msg, "socket closed unexpectedly") {
		t.Fatalf("missing failure details in status line: %q", msg)
	}
	m.Update(toastExpiredMsg{toast: m.toast})
	if header := m.headerLine(); !strings.Contains(header, "[OFFLINE] listener stopped") || strings.Contains(header, "[LIVE]") {
		t.Fatalf("failed listener did not stay offline: %q", header)
	}
}

func TestStartupAndListenerDiagnosticsAppearInStatusLine(t *testing.T) {
	m := newTestApp(t, nil)
	var count atomic.Int64
	count.Store(2)
	m.cfg.ListenerLogEntries = &count
	m.cfg.StartupWarning = "could not read saved settings"
	if line := m.statusLine(); !strings.Contains(line, "could not read saved settings") || !strings.Contains(line, "listener errors 2") {
		t.Fatalf("diagnostics missing from status line: %q", line)
	}
}
