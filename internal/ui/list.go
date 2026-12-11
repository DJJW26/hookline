package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/style"
)

// listModel is the deliveries pane. Selection is tracked by delivery ID, not
// index, so newly arriving deliveries (inserted at the top) never yank the
// selection out from under the user.
type listModel struct {
	offset     int
	selectedID string
	unread     map[string]bool
}

func newListModel() listModel {
	return listModel{unread: map[string]bool{}}
}

// listState bundles what a render needs from the app: the visible (already
// filtered) items plus display context.
type listState struct {
	items     []*delivery.Delivery
	total     int    // unfiltered count
	filter    string // "" or a live filter description
	listenURL string
	replays   map[string]int // delivery ID → last replay status, for row badges
	outcomes  map[string]replayInfo
	unsaved   map[string]bool
}

// markUnread flags a delivery as new.
func (l *listModel) markUnread(id string) { l.unread[id] = true }

// forget drops a delivery's unread mark, called when the delivery itself is
// evicted so the map never outlives its row.
func (l *listModel) forget(id string) { delete(l.unread, id) }

// selectedIndex resolves the selection without changing navigation state.
func (l *listModel) selectedIndex(items []*delivery.Delivery) int {
	if len(items) == 0 {
		return -1
	}
	for i, d := range items {
		if d.ID == l.selectedID {
			return i
		}
	}
	return 0
}

// move shifts the selection by delta (negative = up), keeping it inside the
// list and the visible window.
func (l *listModel) move(items []*delivery.Delivery, delta, contentH int) {
	if len(items) == 0 {
		return
	}
	idx := l.selectedIndex(items)
	idx += delta
	if idx < 0 {
		idx = 0
	}
	if idx > len(items)-1 {
		idx = len(items) - 1
	}
	l.selectedID = items[idx].ID
	delete(l.unread, items[idx].ID)
	l.scrollTo(idx, len(items), contentH)
}

// jumpTo selects the top (0) or bottom (-1) of the list.
func (l *listModel) jumpTo(items []*delivery.Delivery, bottom bool, contentH int) {
	if len(items) == 0 {
		return
	}
	idx := 0
	if bottom {
		idx = len(items) - 1
	}
	l.selectedID = items[idx].ID
	delete(l.unread, items[idx].ID)
	l.scrollTo(idx, len(items), contentH)
}

// scrollTo adjusts the offset so idx is inside the visible window.
func (l *listModel) scrollTo(idx, total, contentH int) {
	if contentH <= 0 {
		contentH = 1
	}
	maxOff := total - contentH
	if maxOff < 0 {
		maxOff = 0
	}
	if l.offset > maxOff {
		l.offset = maxOff
	}
	if idx < l.offset {
		l.offset = idx
	}
	if idx >= l.offset+contentH {
		l.offset = idx - contentH + 1
	}
}

// wheel scrolls the viewport without moving the selection when it is at an
// edge, mirroring how scroll views behave elsewhere.
func (l *listModel) wheel(items []*delivery.Delivery, up bool, contentH int) {
	total := len(items)
	if contentH <= 0 || total == 0 {
		return
	}
	maxOff := total - contentH
	if maxOff < 0 {
		maxOff = 0
	}
	if up {
		l.offset--
	} else {
		l.offset++
	}
	if l.offset < 0 {
		l.offset = 0
	}
	if l.offset > maxOff {
		l.offset = maxOff
	}
	// If the selection scrolled out of view, pull it to the nearest edge.
	if total > 0 {
		idx := l.selectedIndex(items)
		if idx < l.offset {
			l.selectedID = items[l.offset].ID
		}
		if idx >= l.offset+contentH {
			l.selectedID = items[min(l.offset+contentH-1, total-1)].ID
		}
	}
}

func listChrome(height int) int {
	if height >= 8 {
		return 4 // borders, title, column labels
	}
	return 3 // compact panels prioritize visible deliveries
}

// View renders only deliveries in the visible list window.
func (l *listModel) View(st style.Styles, s listState, w, h int, focused bool) string {
	if w < 8 || h < 4 {
		return st.Panel.Render("")
	}
	panel := st.Panel
	if focused {
		panel = st.PanelFocus
	}

	inner := w - 2 // rounded border sides
	rows := []string{paneTitle(st, st.PanelTitle.Render(" DELIVERIES"), st.PanelNote.Render(listNote(s)), inner)}
	if listChrome(h) == 4 {
		rows = append(rows, listHeaders(st, inner))
	}

	contentH := h - listChrome(h)
	if len(s.items) == 0 {
		rows = append(rows, emptyList(st, s, inner)...)
	} else {
		sel := l.selectedIndex(s.items)
		offset := min(l.offset, max(0, len(s.items)-contentH))
		end := min(offset+contentH, len(s.items))
		for i := offset; i < end; i++ {
			d := s.items[i]
			replayStatus, failure := s.replays[d.ID], s.outcomes[d.ID].batchFailure
			rows = append(rows, renderRow(st, d, i == sel, focused, l.unread[d.ID], s.unsaved[d.ID], replayStatus, failure, inner))
		}
	}
	return renderPanelRows(st, panel, rows, inner, h-2)
}

func listNote(s listState) string {
	parts := []string{fmt.Sprintf("%d", s.total)}
	if s.filter != "" {
		parts = append(parts, style.EscapeInline(s.filter))
	}
	return strings.Join(parts, " · ")
}

func renderRow(st style.Styles, d *delivery.Delivery, selected, focused, isNew, unsaved bool, replayStatus int, failure string, width int) string {
	row := renderRowContent(st, d, isNew, unsaved, replayStatus, failure, width)
	if selected {
		row = ">" + strings.TrimPrefix(row, " ")
		row = st.FillSelection(row, focused)
	}
	// Ultra-narrow panes: the fixed columns alone may exceed the width;
	// cut the row rather than the frame.
	return st.TruncateEnd(row, width)
}

type deliveryColumns struct{ time, route, replay int }

func columnsFor(width int) deliveryColumns {
	c := deliveryColumns{replay: 6}
	if width >= 39 {
		c.time = 9 // eight cells for local time or age, plus a separator
	}
	c.route = max(0, width-c.time-c.replay-11)
	return c
}

func listHeaders(st style.Styles, width int) string {
	c := columnsFor(width)
	line := "   "
	if c.time > 0 {
		line += "TIME     "
	}
	line += "METHOD  " + padCell(st, "PATH", c.route) + "REPLAY"
	return st.RowDim.Render(line)
}

func padCell(st style.Styles, content string, width int) string {
	if width <= 0 {
		return ""
	}
	content = st.TruncateEnd(content, width)
	return content + strings.Repeat(" ", max(0, width-lipgloss.Width(content)))
}

func renderRowContent(st style.Styles, d *delivery.Delivery, isNew, unsaved bool, replayStatus int, failure string, width int) string {
	c := columnsFor(width)
	markCol := " "
	if isNew {
		markCol = st.Unread.Render(style.GlyphUnread)
	}
	if unsaved {
		markCol = st.ToastWarn.Render("!")
	}
	row := " " + markCol + " "
	if c.time > 0 {
		row += st.RowTime.Render(padCell(st, dayTime(d.TS), c.time-1)) + " "
	}
	method := padCell(st, style.EscapeInline(d.Method), 6)
	row += st.Method(d.Method).Render(method) + "  "
	path := style.EscapeInline(d.URL())
	row += padCell(st, path, c.route)
	meta := st.RowDim.Render(" —")
	switch failure {
	case "":
		if replayStatus != 0 {
			meta = st.StatusStyle(replayStatus).Render(fmt.Sprintf("[%d]", replayStatus))
		}
	case "not sent":
		meta = st.RowDim.Render("[SKIP]")
	case "canceled":
		meta = st.ToastWarn.Render("[STOP]")
	case "timed out":
		meta = st.ToastWarn.Render("[TIME]")
	default:
		meta = st.ToastBad.Render("[ERR]")
	}
	return row + padCell(st, meta, c.replay)
}

// emptyList renders the no-deliveries state: a short explanation plus a
// copy-pasteable curl that exercises the listener, so the first useful
// interaction is ten seconds away. Every line is truncated to the pane
// width — a wide hint must grow the rows, never the panel.
func emptyList(st style.Styles, s listState, width int) []string {
	hint := st.TruncateEnd(" waiting for webhooks", width)
	if s.filter != "" {
		return []string{hint, "",
			st.Empty.Render(st.TruncateEnd("no deliveries match "+style.EscapeInline(s.filter), width))}
	}
	example := fmt.Sprintf(" curl -X POST %s/test -d '{\"hello\":\"world\"}'", s.listenURL)
	return []string{
		hint,
		"",
		st.Empty.Render(st.TruncateEnd("send a request to the listener and it lands here:", width)),
		st.EmptyCode.Render(st.TruncateEnd(example, width)),
		st.Empty.Render(st.TruncateEnd("press c on a delivery to copy it as cURL", width)),
	}
}
