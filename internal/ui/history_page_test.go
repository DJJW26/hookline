package ui

import (
	"strings"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
	tea "github.com/charmbracelet/bubbletea"
)

func TestLoadOlderHistoryAndRejectStalePage(t *testing.T) {
	newest := testDelivery("POST", "/latest", "")
	older := testDelivery("POST", "/older", "")
	m := newTestApp(t, []delivery.Delivery{newest})
	m.cfg.OlderHistory = func() ([]delivery.Delivery, []delivery.ReplayAttempt, HistoryPage, error) {
		attempts := []delivery.ReplayAttempt{{DeliveryID: older.ID, At: older.TS, StatusCode: 202}}
		return []delivery.Delivery{older, newest}, attempts, nil, nil
	}
	cmd := sendKey(t, m, "b")
	msg := cmd()
	m.Update(msg)
	if len(m.items) != 2 || m.items[0].ID != newest.ID || m.items[1].ID != older.ID {
		t.Fatal("older deliveries did not append in order with duplicates suppressed")
	}
	if got := m.replayStatuses()[older.ID]; got != 202 {
		t.Fatalf("restored replay badge = %d, want 202", got)
	}
	m.resetHistory(m.historyGeneration + 1)
	m.Update(msg)
	if len(m.items) != 0 || len(m.replayAttempts) != 0 {
		t.Fatal("a page reappeared after history clear")
	}
}

func TestCommandPanicDoesNotShowPrivateData(t *testing.T) {
	event := ""
	cmd := guardCommand(func() tea.Msg { panic("private fixture contents") }, func(e string) { event = e })
	m := newTestApp(t, nil)
	m.Update(cmd())
	line := m.statusLine()
	if event != "ui_command_panicked" || !strings.Contains(line, "background operation failed") || strings.Contains(line, "private fixture contents") {
		t.Fatalf("unexpected panic diagnostic: %q", line)
	}
}
