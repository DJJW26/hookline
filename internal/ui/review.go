package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/replay"
)

func (m *Model) returnMode() mode {
	if m.pending != nil && m.draftVisible {
		return modeDiff
	}
	return modeNormal
}

func (m *Model) showDraft() {
	m.mode, m.focus, m.draftVisible = modeDiff, focusDetail, true
}

func (m *Model) updateDiscardDraft(action string) (tea.Model, tea.Cmd) {
	switch action {
	case "confirm":
		m.pending = nil
		m.draftVisible = false
		m.dismissScreen()
	case "decline", "back":
		m.mode = m.returnMode()
	}
	return m, nil
}

func (m *Model) updateReplayConfirm(shortcut matchedKey) (tea.Model, tea.Cmd) {
	p := m.pendingReplay
	if p == nil {
		m.mode = modeNormal
		return m, nil
	}
	if p.target != m.target || p.provider != m.runtime.SignProvider || p.secret != m.runtime.SignSecret {
		m.cancelReplay(p)
		return m, nil
	}
	switch shortcut.id {
	case "send-remote":
		if _, fits := m.replayConfirmLines(p); fits {
			if p.batch != nil {
				return m, m.sendReplayBatch(p)
			}
			return m, m.sendReplay(p)
		}
	case "decline", "back":
		m.cancelReplay(p)
	case "quit":
		m.cancelReplay(p)
		return m, tea.Quit
	case "target", "settings":
		m.cancelReplay(p)
		return m.updateNormal(shortcut)
	case "move", "page":
		m.scrollRemote(shortcut.scrollDelta(m.bodyHeight() - 1))
	}
	return m, nil
}

func (m *Model) cancelReplay(p *pendingReplay) {
	m.pendingReplay = nil
	if p.edit != nil {
		m.pending = p.edit
		m.draftVisible = true
	}
	m.mode = m.returnMode()
}

func (m *Model) mouseReplayConfirm(msg tea.MouseMsg, _ workspaceLayout) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.scrollRemote(-3)
	case tea.MouseButtonWheelDown:
		m.scrollRemote(3)
	}
	return m, nil
}

func (m *Model) replayConfirmHints(h *screenHints) {
	if m.pendingReplay != nil && m.pendingReplay.batch != nil {
		h.describe("back", "cancel batch")
	} else {
		h.add("back")
	}
	h.add("page", "move")
}

func (m *Model) draftDestination(inner int) []string {
	if m.pending == nil || m.target == "" || inner < 1 {
		return nil
	}
	d := m.pending.next
	return strings.Split(m.st.Wrap(
		"Send "+strconv.QuoteToASCII(d.Method)+" to "+strconv.QuoteToASCII(replay.RequestURL(m.target, d)), inner), "\n")
}

func (m *Model) draftDestinationFits(inner int) bool {
	return m.width >= 32 && m.height >= 8 && len(m.draftDestination(inner)) <= 3
}

func (m *Model) draftPrelude(inner int) []string {
	if m.target == "" {
		return []string{m.st.TruncateEnd("No replay target · t set target", inner)}
	}
	lines := m.draftDestination(inner)
	if len(lines) > 3 {
		return []string{m.st.TruncateEnd("Long destination · s review full URL", inner)}
	}
	return lines
}

func (m *Model) remoteReviewContent(p *pendingReplay) ([]string, int) {
	if p == nil || m.width < 32 || m.height < 8 || m.bodyHeight() < 3 {
		return nil, 0
	}
	if p.batch != nil {
		return p.batch.reviewLines, m.bodyHeight() - 1
	}
	if p.prepared == nil {
		return nil, 0
	}
	d := p.delivery
	kind := "captured"
	if p.edit != nil {
		kind = "edited"
	}
	label := fmt.Sprintf("Remote replay · %s %s · %s · %d bytes", kind,
		strconv.QuoteToASCII(d.ID), strconv.QuoteToASCII(d.Method), d.Size())
	if p.prepared.RequestTarget() == "*" {
		label += " · request target *"
	}
	url := strconv.QuoteToASCII(p.prepared.URL())
	lines := strings.Split(m.st.Wrap(label+"\n"+url, m.width), "\n")
	return lines, m.bodyHeight() - 1
}

func (m *Model) resetRemoteReview() {
	if p := m.pendingReplay; p != nil {
		if p.batch != nil && m.width >= 32 && m.height >= 8 && m.bodyHeight() >= 3 {
			p.batch.reviewLines = strings.Split(m.st.Wrap(p.batchReviewText(), m.width), "\n")
		}
		lines, rows := m.remoteReviewContent(p)
		p.offset, p.seenEnd = 0, min(len(lines), rows)
	}
}

func (m *Model) scrollRemote(delta int) {
	p := m.pendingReplay
	lines, rows := m.remoteReviewContent(p)
	if rows < 1 {
		return
	}
	p.offset = min(max(0, len(lines)-rows), max(0, p.offset+delta))
	if p.offset <= p.seenEnd {
		p.seenEnd = max(p.seenEnd, min(len(lines), p.offset+rows))
	}
}

func (m *Model) replayConfirmLines(p *pendingReplay) ([]string, bool) {
	lines, rows := m.remoteReviewContent(p)
	if rows == 0 {
		return []string{m.st.TruncateEnd("Resize to review · esc cancel", m.width)}, false
	}
	offset := min(p.offset, max(0, len(lines)-rows))
	end := min(len(lines), offset+rows)
	ready := len(lines) <= rows || p.seenEnd >= len(lines)
	page := append([]string(nil), lines[offset:end]...)
	if ready {
		page = append(page, m.st.TruncateEnd("Y send · esc cancel", m.width))
	} else {
		note := fmt.Sprintf("j/k scroll to review destination %d/%d", end, len(lines))
		page = append(page, m.st.TruncateEnd(note, m.width))
	}
	return page, ready
}
