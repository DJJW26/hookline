package ui

import (
	tea "github.com/charmbracelet/bubbletea"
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
	if m.mode != modeNormal && !m.hasInlineInput() || m.detail.tab != 0 && m.detail.tab != 2 {
		return nil
	}
	pane := m.workspace().detail
	if pane.w < 3 || pane.h < 4 {
		return nil
	}
	selected := m.selection()
	if selected == nil || len(selected.Body) < asyncPreviewBytes {
		return nil
	}
	delivery, styles, themeID, tab := *selected, m.st, m.theme.ID, m.detail.tab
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
		return previewReadyMsg{key: key, themeID: themeID, content: worker.renderBody(styles, &delivery, nil, width)}
	}
}

func (m *Model) applyPreview(msg previewReadyMsg) {
	m.preview.running = false
	if m.preview.placeholder == msg.key && m.detail.cacheKey == msg.key && m.theme.ID == msg.themeID {
		m.detail.cache = msg.content
		m.preview.placeholder = ""
	}
}
