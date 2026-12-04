package ui

import (
	"bytes"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/fixture"
)

type targetSavedMsg struct {
	target string
	err    error
}

func (m *Model) submitTarget(target string) (tea.Model, tea.Cmd) {
	save := m.cfg.TargetSave
	if save == nil {
		return m.finishTargetSave(targetSavedMsg{target: target})
	}
	m.targetSaving = true
	m.toast = nil
	return m, func() tea.Msg { return targetSavedMsg{target: target, err: save(target)} }
}

func (m *Model) finishTargetSave(msg targetSavedMsg) (tea.Model, tea.Cmd) {
	m.targetSaving = false
	if msg.err != nil {
		return m, m.showToast(toastBad, "replay target save failed", msg.err.Error())
	}
	m.target = msg.target
	m.pendingReplay = nil
	m.mode = m.returnMode()
	if m.target == "" {
		return m, m.showToast(toastNeutral, "", "replay target cleared")
	}
	return m, m.showToast(toastNeutral, "", "replay target "+m.target)
}

type historyClearedMsg struct {
	generation uint64
	err        error
}

func (m *Model) finishClear(msg historyClearedMsg) (tea.Model, tea.Cmd) {
	m.clearing = false
	if msg.err != nil {
		return m, m.showToast(toastBad, "clear failed", msg.err.Error())
	}
	if m.cfg.OnClear == nil || msg.generation == 0 || msg.generation > m.historyGeneration {
		m.resetHistory(msg.generation)
	}
	return m, m.showToast(toastNeutral, "", "cleared")
}

func (m *Model) resetHistory(generation uint64) {
	m.historyGeneration = generation
	// Closing history also invalidates any editor callback that still holds a capture.
	m.editorRevision++
	if m.inlineEditor != nil {
		m.mode, m.focus = modeNormal, m.inlineEditor.focus
		m.inlineEditor = nil
	}
	m.items, m.itemBuffer, m.visibleItems = nil, nil, nil
	m.itemHead, m.sessionBytes = 0, 0
	m.list = newListModel()
	m.detail = newDetailModel()
	clear(m.searchCache)
	m.searchCacheBytes = 0
	clear(m.replayByID)
	m.replayOrder = nil
	clear(m.unsaved)
	m.visibleDirty = true
	m.pendingReplay, m.pending = nil, nil
	m.draftVisible = false
	if m.mode == modeDiff || m.mode == modeReplayConfirm || m.mode == modeDiscardDraft {
		m.mode = modeNormal
	}
}

func (m *Model) ingest(events []CaptureEvent, closed bool) tea.Cmd {
	var failure *CaptureEvent
	before := m.list.selectedID
	for i := range events {
		event := &events[i]
		if event.HistoryGeneration < m.historyGeneration {
			continue
		}
		if event.HistoryGeneration > m.historyGeneration {
			m.resetHistory(event.HistoryGeneration)
			failure = nil
		}
		d := event.Delivery
		m.prependDelivery(&d)
		m.sessionBytes += len(d.Body)
		m.list.markUnread(d.ID)
		if event.HistoryError != nil {
			m.unsaved[d.ID] = true
			failure = event
		}
		m.evictOld()
	}
	m.syncSelection(before != m.list.selectedID)
	var wait tea.Cmd
	if !closed {
		wait = waitForDelivery(m.cfg.Events, m.cfg.OnCaptureDequeued)
	}
	if failure != nil {
		d := failure.Delivery
		return tea.Batch(wait, m.showToast(toastBad, "captured live · save failed", d.Method+" "+d.URL()+" · "+failure.HistoryError.Error()))
	}
	return wait
}

func (m *Model) syncSelection(changed bool) {
	before := m.list.selectedID
	items := m.visible()
	index := m.list.selectedIndex(items)
	if index == -1 {
		m.list.offset = 0
		return
	}
	m.list.selectedID = items[index].ID
	if rows := m.listContentH(); rows > 0 {
		m.list.scrollTo(index, len(items), rows)
	}
	if changed || before != m.list.selectedID {
		m.detail.scroll = 0
		m.motion.positionFrames = 0
	}
}

type fixtureSavedMsg struct{ err error }

func saveFixture(draft []byte, path string) tea.Cmd {
	return func() tea.Msg {
		f, err := fixture.Decode(bytes.NewReader(draft))
		if err == nil {
			err = f.Save(path)
		}
		return fixtureSavedMsg{err: err}
	}
}

func (m *Model) finishFixtureSave(msg fixtureSavedMsg) (tea.Model, tea.Cmd) {
	m.fixtureSaving = false
	if msg.err != nil {
		return m, m.showToast(toastBad, "fixture save failed", msg.err.Error())
	}
	m.fixtureDraft = nil
	m.mode = m.returnMode()
	return m, m.showToast(toastGood, "", "saved reviewed fixture")
}
