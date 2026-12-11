package ui

import (
	"fmt"

	"github.com/DJJW26/hookline/internal/delivery"
	tea "github.com/charmbracelet/bubbletea"
)

// HistoryPage returns one older page in chronological order.
type HistoryPage func() ([]delivery.Delivery, []delivery.ReplayAttempt, HistoryPage, error)

type olderHistoryMsg struct {
	items      []delivery.Delivery
	attempts   []delivery.ReplayAttempt
	next       HistoryPage
	err        error
	generation uint64
}

func (m *Model) loadOlderHistory() tea.Cmd {
	if m.historyLoading || m.clearing {
		return nil
	}
	page := m.cfg.OlderHistory
	if page == nil {
		return m.showToast(toastNeutral, "", "no older history available")
	}
	if len(m.items) >= maxSessionItems || m.sessionBytes >= maxSessionBytes {
		return m.showToast(toastWarn, "", "session history limit reached")
	}
	m.historyLoading = true
	generation := m.historyGeneration
	return func() tea.Msg {
		items, attempts, next, err := page()
		return olderHistoryMsg{items, attempts, next, err, generation}
	}
}

func (m *Model) finishOlderHistory(msg olderHistoryMsg) (tea.Model, tea.Cmd) {
	if msg.generation != m.historyGeneration {
		return m, nil
	}
	m.historyLoading = false
	m.cfg.OlderHistory = msg.next
	for _, attempt := range msg.attempts {
		m.rememberReplayAttempt(attempt, false)
	}
	if len(msg.attempts) != 0 {
		m.detail.cacheKey = ""
	}
	seen := make(map[string]bool, len(m.items))
	for _, item := range m.items {
		seen[item.ID] = true
	}
	items := append([]*delivery.Delivery(nil), m.items...)
	loaded := 0
	for i := len(msg.items) - 1; i >= 0; i-- {
		item := &msg.items[i]
		if seen[item.ID] {
			continue
		}
		if len(items) >= maxSessionItems || m.sessionBytes+len(item.Body) > maxSessionBytes {
			m.cfg.OlderHistory = nil
			break
		}
		items = append(items, item)
		seen[item.ID] = true
		m.sessionBytes += len(item.Body)
		loaded++
	}
	if loaded > 0 {
		m.items, m.itemBuffer, m.itemHead = items, nil, 0
		m.visibleDirty = true
		m.syncSelection(false)
	}
	if msg.err != nil {
		return m, m.showToast(toastWarn, "older history", msg.err.Error())
	}
	return m, m.showToast(toastNeutral, "", fmt.Sprintf("loaded %d older deliveries", loaded))
}
