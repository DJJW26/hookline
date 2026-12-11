package ui

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/style"
)

const splitWidth = 100

type paneRect struct{ x, y, w, h int }

func (r paneRect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

type workspaceLayout struct {
	bodyY, bodyH int
	list, detail paneRect
}

func (m *Model) workspace() workspaceLayout {
	w, h := m.width, m.height
	if w < 32 || h < 8 {
		return workspaceLayout{}
	}
	header := 1
	if (w >= splitWidth && h >= 12) || (w >= 64 && h >= 18) {
		header = 3
	}
	body := paneRect{y: header, w: w, h: h - header - 2}
	layout := workspaceLayout{bodyY: body.y, bodyH: body.h}
	switch {
	case w >= splitWidth && h >= 12:
		listW := min(48, max(32, w*36/100))
		layout.list = paneRect{y: body.y, w: listW, h: body.h}
		layout.detail = paneRect{x: listW + 1, y: body.y, w: w - listW - 1, h: body.h}
	case w >= 64 && h >= 18:
		listH := body.h * 2 / 5
		layout.list = paneRect{y: body.y, w: w, h: listH}
		layout.detail = paneRect{y: body.y + listH + 1, w: w, h: body.h - listH - 1}
	case m.focus == focusDetail || m.activeScreen().detail != nil:
		layout.detail = body
	default:
		layout.list = body
	}
	return layout
}

func (m *Model) splitPanes() bool { return m.workspace().detail.x > 0 }

func (m *Model) bodyHeight() int { return m.workspace().bodyH }

func (m *Model) listWidth() int { return m.workspace().list.w }

func (m *Model) listFirstY() int {
	pane := m.workspace().list
	return pane.y + listChrome(pane.h) - 1 // exclude the bottom border
}

func (m *Model) listContentH() int {
	h := m.workspace().list.h
	return max(0, h-listChrome(h))
}

func (m *Model) detailContentH() int {
	h := m.workspace().detail.h
	return max(0, h-detailChrome(h))
}

func (m *Model) diffSize() (width, height int) {
	layout := m.workspace()
	if layout.detail.h > 0 {
		return layout.detail.w, layout.detail.h
	}
	return m.width, layout.bodyH
}

func (m *Model) diffContentH() int {
	w, h := m.diffSize()
	return max(0, h-3-len(m.draftPrelude(max(0, w-2))))
}

// syncInspector prepares the viewport after Update handles a change. The
// renderer can then scroll without altering the workspace or draft.
func (m *Model) syncInspector() {
	pane := m.workspace().detail
	if pane.w < 3 || pane.h < 4 {
		return
	}
	screen := m.activeScreen()
	if screen.inspector != nil {
		screen.inspector(m, pane)
	} else if screen.preview {
		m.syncDeliveryInspector(pane)
	}
}

func (m *Model) syncDeliveryInspector(pane paneRect) {
	sel := m.selection()
	placeholder := m.preview.placeholder != "" && m.detail.cacheKey == m.preview.placeholder
	m.detail.prepare(m.st, sel, m.replayFor(sel), pane.w, pane.h, placeholder)
}

// View composes bounded bands around the shared workspace.
func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return m.st.Brand.Render("hookline") + " starting…"
	}
	layout := m.workspace()
	var frame []string
	if layout.bodyH == 0 {
		frame = []string{m.st.Brand.Render("hookline")}
		if m.height > 1 {
			frame = append(frame, m.st.Note.Render("Resize to work · q quit"))
		}
	} else {
		frame = append(frame, m.headerLine())
		if layout.bodyY == 3 {
			frame = append(frame, m.targetLine(), m.filterLine())
		}
		if layout.bodyY == 1 && m.hasInlineInput() {
			frame[0] = m.inputLine()
		}
		lines := strings.Split(m.bodyView(), "\n")
		frame = append(frame, lines[:min(len(lines), layout.bodyH)]...)
		for len(frame) < layout.bodyY+layout.bodyH {
			frame = append(frame, "")
		}
		frame = append(frame, m.statusLine(), m.hints())
	}
	for len(frame) < m.height {
		frame = append(frame, "")
	}
	frame = frame[:m.height]
	for i, line := range frame {
		if lipgloss.Width(line) > m.width {
			line = m.st.TruncateEnd(line, m.width)
		}
		frame[i] = m.st.FillCanvas(line, m.width)
	}
	return strings.Join(frame, "\n") + m.pendingOSC
}

// paneTitle places the label first and fits optional context on the right.
func paneTitle(st style.Styles, title, note string, width int) string {
	if width <= 0 {
		return ""
	}
	title = st.TruncateEnd(title, width)
	remaining := width - lipgloss.Width(title)
	if remaining < 2 || note == "" {
		return title
	}
	note = st.TruncateEnd(note, remaining-1)
	return title + strings.Repeat(" ", remaining-lipgloss.Width(note)) + note
}

func (m *Model) headerLine() string {
	brand := m.st.Brand.Render(style.GlyphBrand + " hookline")
	listener := m.st.Idle.Render("[OFFLINE] viewing history")
	if m.listenerFailed {
		listener = m.st.ToastBad.Render("[OFFLINE] listener stopped")
	} else if m.cfg.ListenURL != "" {
		addr := strings.TrimPrefix(m.cfg.ListenURL, "http://")
		badge := m.st.Live.Render("[LIVE]")
		bind := strings.Trim(m.cfg.Runtime.Bind, "[]")
		if ip, err := netip.ParseAddr(bind); err == nil {
			addr = net.JoinHostPort(bind, strconv.Itoa(m.cfg.Runtime.Port))
			ip = ip.Unmap()
			switch {
			case ip.IsUnspecified():
				badge = m.st.ToastWarn.Render("[LIVE · ALL INTERFACES]")
			case !ip.IsLoopback():
				badge = m.st.ToastWarn.Render("[LIVE · NETWORK]")
			}
		}
		listener = badge + " " + m.st.HeaderID.Render("listening "+style.EscapeInline(addr))
	}
	label := brand + "  " + listener
	if m.workspace().bodyY == 1 {
		return m.st.TruncateEnd(label, m.width)
	}
	var notice string
	if count := len(m.list.unread); count > 0 {
		notice = m.st.Unread.Render(fmt.Sprintf("[%d NEW]", count))
	}
	return paneTitle(m.st, label, notice, m.width)
}

func (m *Model) targetLine() string {
	if m.activeScreen().input == targetInputBand {
		return m.inputLine()
	}
	target := "unset"
	if m.target != "" {
		target = style.EscapeInline(m.target)
	}
	signer := ""
	if m.runtime.SignProvider != "" {
		signer = "  " + m.st.TabActive.Render("[SIGN "+style.EscapeInline(m.runtime.SignProvider)+"]")
	}
	tip := m.st.StatusKey.Render(",") + m.st.Status.Render(" settings")
	limit := max(0, m.width-lipgloss.Width(tip)-lipgloss.Width(signer)-9)
	left := m.st.Status.Render("Target ") + m.st.TruncateEnd(target, limit) + signer
	return paneTitle(m.st, left, tip, m.width)
}

func (m *Model) filterLine() string {
	if m.activeScreen().input == filterInputBand {
		return m.inputLine()
	}
	filter := m.filterLabel()
	if filter == "" {
		filter = "ALL"
	}
	left := m.st.Status.Render("Filter ") + m.st.TabActive.Render("["+style.EscapeInline(filter)+"]")
	total := fmt.Sprintf("%d of %d deliveries", len(m.visible()), len(m.items))
	return paneTitle(m.st, left, m.st.StatusDim.Render(total), m.width)
}

func (m *Model) bodyView() string {
	layout := m.workspace()
	if body := m.activeScreen().body; body != nil {
		return body(m, layout)
	}
	return m.workspaceView(layout)
}

func (m *Model) workspaceView(layout workspaceLayout) string {
	if layout.bodyH == 0 {
		return ""
	}
	var list, detail string
	review := m.activeScreen().detail
	if layout.list.h > 0 {
		ls := listState{
			items:     m.visible(),
			total:     len(m.items),
			filter:    m.filterLabel(),
			listenURL: m.cfg.ListenURL,
			replays:   m.replayStatuses(),
			outcomes:  m.replayByID,
			unsaved:   m.unsaved,
		}
		list = m.list.View(m.st, ls, layout.list.w, layout.list.h, m.focus == focusList && review == nil)
	}
	if layout.detail.h > 0 {
		if review != nil {
			detail = review(m)
		} else {
			detail = m.deliveryInspectorView(layout.detail)
		}
	}
	switch {
	case list == "":
		return detail
	case detail == "":
		return list
	case layout.detail.x > 0:
		return lipgloss.JoinHorizontal(lipgloss.Top, list, " ", detail)
	default:
		return lipgloss.JoinVertical(lipgloss.Left, list, blankLine(m.width), detail)
	}
}

func (m *Model) deliveryInspectorView(pane paneRect) string {
	sel := m.selection()
	return m.detail.View(m.st, sel, m.replayFor(sel), pane.w, pane.h, m.focus == focusDetail, m.positionMarker)
}

func (m *Model) decisionCard(title, description string) string {
	w, h := min(m.width, 66), m.bodyHeight()
	if h < 3 || w < 3 {
		return ""
	}
	inner := w - 2
	lines := []string{m.st.PanelTitle.Render(title)}
	lines = append(lines, strings.Split(m.st.Wrap(description, inner), "\n")...)
	card := renderPanelRows(m.st, m.st.PanelFocus, lines, inner, min(h-2, len(lines)))
	return lipgloss.Place(m.width, h, lipgloss.Center, lipgloss.Center, card)
}

func (m *Model) replayStatuses() map[string]int {
	out := make(map[string]int, len(m.replayAttempts)+len(m.replayByID))
	for id, attempts := range m.replayAttempts {
		if status := lastHTTPAttempt(attempts).StatusCode; status != 0 {
			out[id] = status
		}
	}
	for id, info := range m.replayByID {
		out[id] = info.res.StatusCode
	}
	return out
}

func (m *Model) replayFor(sel *delivery.Delivery) *replayInfo {
	if sel == nil {
		return nil
	}
	info, live := m.replayByID[sel.ID]
	info.attempts = m.replayAttempts[sel.ID]
	if !live {
		if len(info.attempts) == 0 {
			return nil
		}
		info.res = lastHTTPAttempt(info.attempts)
	}
	return &info
}

func (m *Model) detailProgress() (float64, bool) {
	if m.mode == modeDiff && m.pending != nil {
		w, _ := m.diffSize()
		h := m.diffContentH()
		if w < 3 || h == 0 {
			return 0, false
		}
		lines, _ := m.pending.review(m.st, w-2)
		last := len(lines) - h
		if last > 0 {
			return float64(min(m.pending.scroll, last)) / float64(last), true
		}
		return 0, false
	}
	return m.detail.scrollFraction()
}

func (m *Model) hasInlineInput() bool {
	return m.activeScreen().input != noInputBand
}

func (m *Model) inputLine() string {
	if m.hasInlineInput() {
		input := m.input
		input.resize(m.width)
		return input.View(m.st)
	}
	return ""
}

func (m *Model) statusLine() string {
	left := m.st.Status.Render(fmt.Sprintf("%d deliveries", len(m.items)))
	if m.toast != nil {
		left = m.renderToast(*m.toast)
	} else if batch := m.batchReplay; batch != nil {
		left = m.st.TabActive.Render(fmt.Sprintf("Batch replay · %d/%d complete", batch.completed, len(batch.items)))
	} else if motion := m.motionLabel(); motion != "" {
		left = m.st.TabActive.Render(motion)
	} else if m.historyLoading {
		left = m.st.TabActive.Render("Loading older history")
	} else if m.cfg.StartupWarning != "" {
		left = m.st.ToastWarn.Render(style.EscapeInline(m.cfg.StartupWarning))
	}
	var meta []string
	if m.cfg.ListenerLogEntries != nil {
		if n := m.cfg.ListenerLogEntries.Load(); n > 0 {
			meta = append(meta, m.st.ToastWarn.Render(fmt.Sprintf("listener errors %d", n)))
		}
	}
	if m.cfg.HistoryWriteFailures != nil {
		if n := m.cfg.HistoryWriteFailures.Load(); n > 0 {
			meta = append(meta, m.st.ToastWarn.Render(fmt.Sprintf("save errors %d", n)))
		}
	}
	if m.cfg.Dropped != nil {
		if n := m.cfg.Dropped.Load(); n > 0 {
			meta = append(meta, m.st.ToastWarn.Render(fmt.Sprintf("%d dropped", n)))
		}
	}
	if m.cfg.Version != "" {
		meta = append(meta, m.st.StatusDim.Render("v"+strings.TrimPrefix(m.cfg.Version, "v")))
	}
	return paneTitle(m.st, left, strings.Join(meta, "  "+style.GlyphBullet+"  "), m.width)
}

func (m *Model) renderToast(t toast) string {
	s := m.st.Status
	switch t.kind {
	case toastGood:
		s = m.st.ToastGood
	case toastWarn:
		s = m.st.ToastWarn
	case toastBad:
		s = m.st.ToastBad
	}
	text := style.EscapeInline(t.text)
	if t.subject != "" {
		text += " — " + style.EscapeInline(t.subject)
	}
	return s.Render(text)
}
