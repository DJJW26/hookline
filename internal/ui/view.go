package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/style"
)

// Layout and top-level view composition.
//
// The screen is four bands: a one-line header (wordmark left, listener
// status right), the pane area (side-by-side on wide terminals, stacked on
// narrow ones), the inline input row, and a one-line status bar. Panels are
// always exactly as tall as their allotted block, so the frame never
// jitters between states.

// splitWidth is the minimum terminal width for side-by-side panes.
const splitWidth = 96

func (m *Model) splitPanes() bool { return m.width >= splitWidth }

// bodyHeight is the height available to panes: total minus header, input
// row and status line. Below 3 lines no pane fits (a bordered empty panel
// is already 3 tall); bodyView falls back to blanks.
func (m *Model) bodyHeight() int {
	h := m.height - 3
	if h < 1 {
		h = 1
	}
	return h
}

func (m *Model) listWidth() int {
	w := m.width * 2 / 5
	if w < 30 {
		w = 30
	}
	if w > 52 {
		w = 52
	}
	if m.width > 0 && w > m.width-20 {
		w = m.width - 20
	}
	return w
}

func (m *Model) stackedListH() int {
	h := m.bodyHeight() * 2 / 5
	if h < 6 {
		h = 6
	}
	if maxH := m.bodyHeight() - 6; h > maxH {
		h = maxH
	}
	if h < 3 {
		h = 3
	}
	return h
}

// listContentH is the number of rows visible inside the list panel.
func (m *Model) listContentH() int {
	h := m.bodyHeight()
	if !m.splitPanes() && m.stackedDetailH() >= 4 {
		h = m.stackedListH()
	}
	return max(0, h-3) // borders + title row
}

func (m *Model) stackedDetailH() int { return m.bodyHeight() - m.stackedListH() - 1 }

// View renders the whole frame.
func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return m.st.Brand.Render("hookline") + " starting…"
	}
	var b strings.Builder
	b.WriteString(m.headerLine())
	b.WriteString("\n")
	if m.mode == modeHelp && m.bodyHeight() >= 5 {
		b.WriteString(m.help.View(m.st, m.width, m.bodyHeight()))
	} else if m.mode == modeHelp {
		// Too short for even a trimmed overlay.
		b.WriteString(strings.Join([]string{blankLine(m.width), blankLine(m.width), blankLine(m.width), blankLine(m.width), blankLine(m.width)}[:m.bodyHeight()], "\n"))
	} else {
		b.WriteString(m.bodyView())
	}
	b.WriteString("\n")
	b.WriteString(m.inputLine())
	b.WriteString("\n")
	b.WriteString(m.statusLine())
	frame := strings.SplitN(b.String(), "\n", m.height+1)
	frame = frame[:min(len(frame), m.height)]
	for i, line := range frame {
		if lipgloss.Width(line) > m.width {
			frame[i] = m.st.TruncateEnd(line, m.width)
		}
	}
	for len(frame) < m.height {
		frame = append(frame, "")
	}
	result := strings.Join(frame, "\n")
	if m.pendingOSC != "" {
		result += m.pendingOSC
	}
	return result
}

// paneTitle gives the label priority and fits optional context on the right.
func paneTitle(st style.Styles, title, note string, width int) string {
	title = st.TruncateEnd(title, width)
	remaining := width - lipgloss.Width(title)
	if remaining < 2 || note == "" {
		return title
	}
	note = st.TruncateEnd(note, remaining-1)
	return title + strings.Repeat(" ", remaining-lipgloss.Width(note)) + note
}

// headerLine: "◆ hookline" left, listener state right. Hard-truncated to
// the terminal width so tiny windows never overflow the frame.
func (m *Model) headerLine() string {
	left := m.st.Brand.Render(style.GlyphBrand + " hookline")
	var right string
	if m.cfg.ListenURL == "" {
		right = m.st.Idle.Render("offline — viewing history")
	} else {
		addr := strings.TrimPrefix(m.cfg.ListenURL, "http://")
		right = m.st.Live.Render(style.GlyphLive) + " " + m.st.HeaderID.Render("listening "+style.GlyphBullet+" "+addr)
	}
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	line := left + strings.Repeat(" ", gap) + right
	if m.width > 0 {
		line = m.st.TruncateEnd(line, m.width)
	}
	return line
}

// bodyView lays out the panes (or the diff review panel). The help overlay
// is rendered by View directly and never reaches here.
func (m *Model) bodyView() string {
	if m.mode == modeReplayConfirm && m.pendingReplay != nil {
		lines, _ := m.replayConfirmLines(m.pendingReplay)
		for len(lines) < m.bodyHeight() {
			lines = append(lines, "")
		}
		return strings.Join(lines, "\n")
	}
	if m.bodyHeight() < 3 {
		// No pane fits: fill the block with blanks so the frame stays
		// exactly the terminal height.
		return strings.Join([]string{blankLine(m.width), blankLine(m.width), blankLine(m.width)}[:m.bodyHeight()], "\n")
	}
	if m.mode == modeDiff && m.pending != nil {
		return m.diffView()
	}
	ls := listState{
		items:     m.visible(),
		total:     len(m.items),
		filter:    m.filterLabel(),
		listenURL: m.cfg.ListenURL,
		replays:   m.replayStatuses(),
		unsaved:   m.unsaved,
	}
	sel := m.selection()
	replayed := m.replayFor(sel)

	if m.splitPanes() {
		listW := m.listWidth()
		detailW := m.width - listW - 1
		listPane := m.list.View(m.st, ls, listW, m.bodyHeight(), m.focus == focusList)
		detailPane := m.detail.View(m.st, sel, replayed, detailW, m.bodyHeight(), m.focus == focusDetail)
		return lipgloss.JoinHorizontal(lipgloss.Top, listPane, " ", detailPane)
	}

	listH := m.stackedListH()
	detailH := m.stackedDetailH()
	if detailH < 4 {
		// Too short to show two panes: the list gets the whole block.
		return m.list.View(m.st, ls, m.width, m.bodyHeight(), m.focus == focusList)
	}
	listPane := m.list.View(m.st, ls, m.width, listH, m.focus == focusList)
	detailPane := m.detail.View(m.st, sel, replayed, m.width, detailH, m.focus == focusDetail)
	return lipgloss.JoinVertical(lipgloss.Left, listPane, blankLine(m.width), detailPane)
}

// replayConfirmLines reports whether the full request and destination fit on screen.
func (m *Model) replayConfirmLines(p *pendingReplay) ([]string, bool) {
	kind, id := "captured", p.delivery.ID
	if p.edit != nil {
		kind, id = "edited", p.edit.orig.ID
	}
	summary := fmt.Sprintf("Remote replay · %s %s · %s · %d bytes", kind,
		strconv.QuoteToASCII(id), strconv.QuoteToASCII(p.delivery.Method), p.delivery.Size())
	if p.delivery.Path == "*" {
		summary += " · request target *"
	}
	url := strconv.QuoteToASCII(replay.RequestURL(p.target, p.delivery))
	text := summary + "\n" + url + "\nY send · esc cancel"
	lines := strings.Split(m.st.Wrap(text, m.width), "\n")
	if len(lines) <= m.bodyHeight() && m.width > 0 {
		return lines, true
	}
	return []string{m.st.TruncateEnd("Resize to review · esc cancel", m.width)}, false
}

// replayStatuses projects replayByID into the ID→status map the list
// badges consume.
func (m *Model) replayStatuses() map[string]int {
	out := make(map[string]int, len(m.replayByID))
	for id, info := range m.replayByID {
		out[id] = info.res.StatusCode
	}
	return out
}

// replayFor returns the replay outcome attached to sel, if any.
func (m *Model) replayFor(sel *delivery.Delivery) *replayInfo {
	if sel == nil {
		return nil
	}
	if info, ok := m.replayByID[sel.ID]; ok {
		return &info
	}
	return nil
}

// diffView replaces the detail pane while reviewing an edited payload.
func (m *Model) diffView() string {
	p := m.pending
	if m.width < 3 {
		return strings.Repeat("\n", m.bodyHeight()-1)
	}
	title := " diff review"
	inner := m.width - 2
	note := m.st.PanelNote.Render(m.st.TruncateEnd(p.next.Method+" "+p.next.URL(), 48))
	titleLine := paneTitle(m.st, title, note, inner)
	lines, _ := p.review(m.st, inner)
	viewH := m.bodyHeight() - 3
	p.scroll = min(p.scroll, max(0, len(lines)-viewH))
	rows := make([]string, 1, 1+viewH)
	rows[0] = titleLine
	rows = append(rows, lines[p.scroll:min(len(lines), p.scroll+viewH)]...)
	for len(rows) < 1+viewH {
		rows = append(rows, blankLine(inner))
	}
	return m.st.PanelFocus.Render(strings.Join(rows, "\n"))
}

// inputLine shows the active prompt, or reserves its row silently.
func (m *Model) inputLine() string {
	if m.mode == modeSearch || m.mode == modeTarget {
		m.input.width = m.width
		return m.input.View(m.st)
	}
	return blankLine(m.width)
}

// statusLine: contextual hints left, version and count right. A toast
// temporarily replaces the hints.
func (m *Model) statusLine() string {
	left := m.hints()
	if t := m.toast; t != nil {
		left = m.renderToast(*t)
	}
	// The right side always shows where r would send: the target deserves
	// to be visible, not remembered.
	rightParts := []string{"v" + strings.TrimPrefix(m.cfg.Version, "v")}
	if m.target != "" {
		rightParts = append(rightParts, "→ "+strings.TrimPrefix(m.target, "http://"))
	}
	rightParts = append(rightParts, fmt.Sprintf("%d deliveries", len(m.items)))
	right := m.st.StatusDim.Render(strings.Join(rightParts, " "+style.GlyphBullet+" "))
	// Captures dropped under backpressure are never silent: the live count
	// rides the status line in the warning color, re-read every frame.
	var warnings []string
	if m.cfg.Dropped != nil {
		if n := m.cfg.Dropped.Load(); n > 0 {
			warnings = append(warnings, fmt.Sprintf("%d dropped", n))
		}
	}
	if m.cfg.HistoryWriteFailures != nil {
		if n := m.cfg.HistoryWriteFailures.Load(); n > 0 {
			warnings = append(warnings, fmt.Sprintf("save errors %d", n))
		}
	}
	if len(warnings) > 0 {
		separator := " " + style.GlyphBullet + " "
		right = m.st.ToastWarn.Render(strings.Join(warnings, separator)) + separator + right
	}
	if m.toast != nil {
		// Temporary feedback gets space before persistent metadata.
		left = m.st.TruncateEnd(left, m.width)
		room := m.width - lipgloss.Width(left) - 1
		if room < 1 {
			return left
		}
		right = m.st.TruncateEnd(right, room)
	}
	if lipgloss.Width(right) >= m.width {
		// Ultra-narrow terminals: shrink the right side before clamping.
		right = m.st.TruncateEnd(right, max(1, m.width-2))
	}
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
		if w := m.width - lipgloss.Width(right) - 1; w > 0 {
			left = m.st.TruncateEnd(left, w)
		}
	}
	return left + strings.Repeat(" ", gap) + right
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
	text := t.text
	if t.subject != "" {
		text += " — " + t.subject
	}
	return s.Render(text)
}

// hints are the mode-aware keycaps on the status line.
func (m *Model) hints() string {
	switch m.mode {
	case modeConfirm:
		return m.st.ToastWarn.Render("clear all deliveries? ") +
			m.st.StatusKey.Render("y") + m.st.Status.Render(" confirm ") +
			m.st.StatusKey.Render("esc") + m.st.Status.Render(" cancel")
	case modeDiff:
		if m.pending == nil || m.pending.next.Truncated || m.width < 3 || m.bodyHeight() <= 3 {
			return m.st.StatusKey.Render("esc") + m.st.Status.Render(" discard")
		}
		if _, reviewable := m.pending.review(m.st, m.width-2); !reviewable {
			return m.st.StatusKey.Render("esc") + m.st.Status.Render(" discard")
		}
		return m.st.StatusKey.Render("s") + m.st.Status.Render(" send edited ") +
			m.st.StatusKey.Render("j/k") + m.st.Status.Render(" scroll ") +
			m.st.StatusKey.Render("t") + m.st.Status.Render(" target ") +
			m.st.StatusKey.Render("esc") + m.st.Status.Render(" discard")
	case modeSearch:
		return m.st.Status.Render("type to filter ") +
			m.st.StatusKey.Render("enter") + m.st.Status.Render(" apply ") +
			m.st.StatusKey.Render("esc") + m.st.Status.Render(" clear")
	case modeTarget:
		return m.st.Status.Render("replay target, e.g. http://localhost:3000 ")
	}

	pairs := []struct{ k, a string }{}
	if m.focus == focusDetail {
		pairs = append(pairs,
			struct{ k, a string }{"h l", "tabs"},
			struct{ k, a string }{"j k", "scroll"},
			struct{ k, a string }{"esc", "back"},
			struct{ k, a string }{"r", "replay"},
			struct{ k, a string }{"e", "edit"},
		)
	} else {
		pairs = append(pairs,
			struct{ k, a string }{"j k", "select"},
			struct{ k, a string }{"tab", "pane"},
			struct{ k, a string }{"r", "replay"},
			struct{ k, a string }{"e", "edit"},
			struct{ k, a string }{"c", "curl"},
			struct{ k, a string }{"/", "find"},
		)
	}
	pairs = append(pairs, struct{ k, a string }{"?", "help"})

	var parts []string
	for _, p := range pairs {
		parts = append(parts, m.st.StatusKey.Render(p.k)+m.st.Status.Render(" "+p.a))
	}
	return m.st.Status.Render(strings.Join(parts, " · "))
}
