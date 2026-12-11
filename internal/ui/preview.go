package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
)

type previewWork struct {
	running     bool
	placeholder string
}

type previewReadyMsg struct {
	key     string
	themeID string
	content string
}

// Keep costly previews out of Update. One worker at a time bounds queued
// work during rapid tab changes or resizes. Small previews remain immediate.
func (m *Model) queueLargePreview() tea.Cmd {
	if !m.activeScreen().preview {
		return nil
	}
	pane := m.workspace().detail
	if pane.w < 3 || pane.h < 4 {
		return nil
	}
	selected := m.selection()
	if selected == nil || !expensivePreview(selected, m.replayFor(selected), m.detail.tab) {
		return nil
	}
	delivery, styles, themeID, tab := *selected, m.st, m.theme.ID, m.detail.tab
	replayed := m.replayFor(selected)
	width := pane.w - 2
	key := m.detail.renderKey(selected, m.replayFor(selected), width)
	if m.detail.cacheKey == key && m.preview.placeholder != key {
		return nil
	}
	m.preview.placeholder = key
	m.detail.cacheKey, m.detail.cache = key, m.st.Note.Render("Preparing preview…")
	if m.preview.running {
		return nil
	}
	m.preview.running = true
	return func() tea.Msg {
		worker := newDetailModel()
		worker.tab = tab
		return previewReadyMsg{key: key, themeID: themeID, content: worker.renderBody(styles, &delivery, replayed, width)}
	}
}

func (m *Model) applyPreview(msg previewReadyMsg) {
	m.preview.running = false
	if m.preview.placeholder == msg.key && m.detail.cacheKey == msg.key && m.theme.ID == msg.themeID {
		m.detail.cache = msg.content
		m.preview.placeholder = ""
	}
}

// The active tab owns its cost estimate, shared by View and Update.
func expensivePreview(d *delivery.Delivery, replayed *replayInfo, tab int) bool {
	return detailTabs[tab].expensive != nil && detailTabs[tab].expensive(d, replayed)
}

func capturedBodyExpensive(d *delivery.Delivery, _ *replayInfo) bool {
	return len(d.Body) >= asyncPreviewBytes
}

func headersExpensive(d *delivery.Delivery, _ *replayInfo) bool {
	size := 0
	for name, values := range d.Headers {
		size += len(name)
		for _, v := range values {
			size += len(v)
		}
		if size >= asyncPreviewBytes {
			return true
		}
	}
	return false
}

func replayBodyExpensive(_ *delivery.Delivery, replayed *replayInfo) bool {
	return replayed != nil && len(replayed.res.Body) >= asyncPreviewBytes
}
