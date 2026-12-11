package ui

import (
	"bytes"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/style"
)

// Line diff for the edit-and-resend review. A compact LCS dynamic program
// is deliberate: webhook payloads are small, and staying dependency-free
// keeps the diff rendering themeable through the same Styles sheet.

// maxDiffLines caps each side before diffing; larger bodies get a notice
// instead of an unbounded matrix.
const maxDiffLines = 2000
const maxDiffBytes = 1 << 20

// diffLine is one output row of the diff.
type diffLine struct {
	kind byte // ' ', '+', '-'
	text string
}

func (m *Model) updateDiff(shortcut matchedKey) (tea.Model, tea.Cmd) {
	p := m.pending
	if p == nil {
		m.mode = modeNormal
		return m, nil
	}
	switch shortcut.id {
	case "send-draft", "send-remote":
		return m, m.sendReviewedDraft(p, shortcut.id == "send-remote")
	case "replay", "latest":
		return m, m.showToast(toastWarn, "", "press s to send the edited draft")
	case "edit":
		return m, m.openInlineEditor(p.next)
	case "external":
		return m, m.openEditor(p.next)
	case "edit-headers":
		return m, m.openHeaderEditor(p.next)
	case "move", "page":
		p.scroll = max(0, p.scroll+shortcut.scrollDelta(m.diffContentH()))
	case "back", "focus", "tabs", "cycle":
		// The cycle action's letter shortcuts close the diff. The arrow
		// aliases keep it visible while changing the inspector tab.
		if shortcut.id != "cycle" || shortcut.index < 2 {
			m.draftVisible = false
			m.mode = modeNormal
		}
		if shortcut.id != "back" {
			return m.updateNormal(shortcut)
		}
	default:
		return m.updateNormal(shortcut)
	}
	return m, nil
}

func (m *Model) sendReviewedDraft(p *pendingEdit, confirmRemote bool) tea.Cmd {
	if p.calculating {
		return m.showToast(toastWarn, "", "diff is still preparing")
	}
	w, _ := m.diffSize()
	if w < 3 || m.diffContentH() < 1 {
		return m.showToast(toastWarn, "", "resize the terminal to review the edit")
	}
	if _, reviewable := p.review(m.st, w-2); !reviewable {
		return m.showToast(toastWarn, "", "diff too large to review — replay unavailable")
	}
	displayed := replay.RequestURL(m.target, p.next)
	if confirmRemote && (m.target == "" || isLocalTarget(displayed)) {
		return nil
	}
	send, notice := m.newReplayReview(p.next, p)
	if notice != "" {
		return m.showToast(toastWarn, "", notice)
	}
	approved := confirmRemote && send.prepared.URL() == displayed && m.draftDestinationFits(w-2)
	return m.routeReplay(send, approved)
}

func (m *Model) diffView() string {
	if m.pending == nil {
		return m.deliveryInspectorView(m.workspace().detail)
	}
	p := *m.pending
	w, h := m.diffSize()
	if w < 3 || h < 4 {
		return ""
	}
	inner := w - 2
	prelude := m.draftPrelude(inner)
	contentH := max(0, h-3-len(prelude))
	lines, _ := p.review(m.st, inner)
	last := max(0, len(lines)-contentH)
	offset := min(p.scroll, last)
	note := style.EscapeInline(p.next.Method + " " + p.next.URL())
	if last > 0 {
		note = m.positionMarker(float64(offset)/float64(last)) + "  " + note
	}
	title := paneTitle(m.st, m.st.PanelTitle.Render(" diff review"), m.st.PanelNote.Render(note), inner)
	rows := append([]string{title}, prelude...)
	rows = append(rows, lines[offset:min(len(lines), offset+contentH)]...)
	return renderPanelRows(m.st, m.st.PanelFocus, rows, inner, h-2)
}

func (m *Model) mouseDiff(msg tea.MouseMsg, layout workspaceLayout) (tea.Model, tea.Cmd) {
	if p := m.pending; p != nil && layout.detail.contains(msg.X, msg.Y) {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			p.scroll = max(0, p.scroll-1)
		case tea.MouseButtonWheelDown:
			p.scroll++
		}
	}
	return m, nil
}

func (m *Model) syncDiffInspector(pane paneRect) {
	if p := m.pending; p != nil {
		if !expensiveDiff(p) {
			p.prepareReview(m.st, pane.w-2)
		}
		lines, _ := p.review(m.st, pane.w-2)
		p.scroll = min(p.scroll, max(0, len(lines)-m.diffContentH()))
	}
}

func (m *Model) diffHints(h *screenHints) {
	w, _ := m.diffSize()
	if p := m.pending; p != nil && !p.next.Truncated && w > 2 && m.diffContentH() > 0 &&
		p.reviewable && !p.calculating && p.reviewWidth == w-2 {
		h.add("send-draft", "send-remote")
	}
	edit, external := scopedBinding(h.scope, "edit"), scopedBinding(h.scope, "external")
	edit.SetHelp(edit.Help().Key+"/"+external.Help().Key, "edit draft")
	h.bindings = append(h.bindings, edit)
	h.add("edit-headers", "back", "target", "discard", "page")
}

// lineDiff computes an LCS diff between old and new line slices.
func lineDiff(oldLines, newLines []string) []diffLine {
	n, m := len(oldLines), len(newLines)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var out []diffLine
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case oldLines[i] == newLines[j]:
			out = append(out, diffLine{' ', oldLines[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, diffLine{'-', oldLines[i]})
			i++
		default:
			out = append(out, diffLine{'+', newLines[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, diffLine{'-', oldLines[i]})
	}
	for ; j < m; j++ {
		out = append(out, diffLine{'+', newLines[j]})
	}
	return out
}

type preparedDiff struct {
	lines      []diffLine
	reviewable bool
}

func calculateDiff(oldBody, newBody []byte) preparedDiff {
	if len(oldBody)+len(newBody) > maxDiffBytes {
		return preparedDiff{}
	}
	oldLines := splitLines(string(oldBody))
	newLines := splitLines(string(newBody))
	if len(oldLines) > maxDiffLines || len(newLines) > maxDiffLines {
		return preparedDiff{}
	}
	return preparedDiff{lines: lineDiff(oldLines, newLines), reviewable: true}
}

// renderDiff renders the diff body for the review pane, wrapped to width.
func renderDiff(st style.Styles, oldBody, newBody []byte, width int) (string, bool) {
	return calculateDiff(oldBody, newBody).render(st, width)
}

func (d preparedDiff) render(st style.Styles, width int) (string, bool) {
	if !d.reviewable {
		return st.Wrap(st.Note.Render("Diff too large to review. Replay unavailable."), width), false
	}
	return renderDiffLines(st, width, "--- received\n+++ edited", d.lines), true
}

func renderDiffLines(st style.Styles, width int, heading string, lines []diffLine) string {
	var b strings.Builder
	b.WriteString(st.DiffHunk.Render(heading) + "\n")
	for _, dl := range lines {
		var ln string
		text := style.EscapeInline(dl.text)
		switch dl.kind {
		case '+':
			ln = st.DiffAdd.Render("+" + text)
		case '-':
			ln = st.DiffDel.Render("-" + text)
		default:
			ln = " " + text
		}
		b.WriteString(ln)
		b.WriteString("\n")
	}
	// Long edited lines (minified JSON, base64) must wrap, never overflow.
	return st.Wrap(strings.TrimSuffix(b.String(), "\n"), width)
}

func (p *pendingEdit) prepareReview(st style.Styles, width int) ([]string, bool) {
	if p.calculating {
		return []string{st.TruncateEnd("Preparing diff…", width)}, false
	}
	if p.reviewLines == nil || p.reviewWidth != width {
		content, reviewable := st.Wrap(st.Note.Render("Body unchanged."), width), true
		if len(p.headerDiff) == 0 || !bytes.Equal(p.orig.Body, p.next.Body) {
			if p.calculation == nil {
				diff := calculateDiff(p.orig.Body, p.next.Body)
				p.calculation = &diff
			}
			content, reviewable = p.calculation.render(st, width)
		}
		if len(p.headerDiff) > 0 {
			headers := renderDiffLines(st, width, "Replay header changes", p.headerDiff)
			content = headers + "\n" + content
		}
		if p.next.Truncated {
			warning := st.Note.Render("Body was truncated. Replay unavailable.")
			content = st.Wrap(warning, width) + "\n" + content
		}
		p.reviewLines = strings.Split(content, "\n")
		p.reviewWidth = width
		p.reviewable = reviewable
	}
	return p.reviewLines, p.reviewable
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// review never populates caches through a pointer owned by Model.View.
func (p pendingEdit) review(st style.Styles, width int) ([]string, bool) {
	if p.calculating || expensiveDiff(&p) && (p.reviewLines == nil || p.reviewWidth != width) {
		return []string{st.TruncateEnd("Preparing diff…", width)}, false
	}
	return p.prepareReview(st, width)
}

func expensiveDiff(p *pendingEdit) bool {
	headerBytes := 0
	for _, line := range p.headerDiff {
		headerBytes += len(line.text) + 2 // change marker and newline
		if headerBytes >= asyncPreviewBytes {
			return true
		}
	}
	if len(p.headerDiff) > 0 && bytes.Equal(p.orig.Body, p.next.Body) {
		return false
	}
	size := len(p.orig.Body) + len(p.next.Body)
	if size > maxDiffBytes {
		return false
	}
	if size+headerBytes >= asyncPreviewBytes {
		return true
	}
	return (bytes.Count(p.orig.Body, []byte{'\n'})+1)*(bytes.Count(p.next.Body, []byte{'\n'})+1) > 16_384
}

type diffRenderedMsg struct {
	draft       *pendingEdit
	width       int
	themeID     string
	lines       []string
	reviewable  bool
	calculation *preparedDiff
}

// One rendered-diff job at a time bounds work during resize and draft changes.
func (m *Model) queueLargeDiff() tea.Cmd {
	p := m.pending
	if m.mode != modeDiff || p == nil || !expensiveDiff(p) {
		return nil
	}
	w, _ := m.diffSize()
	width := w - 2
	if width < 1 || p.reviewLines != nil && p.reviewWidth == width {
		return nil
	}
	p.calculating = true
	if m.diffRunning {
		return nil
	}
	m.diffRunning = true
	worker, st, themeID := *p, m.st, m.theme.ID
	worker.calculating = false
	return func() tea.Msg {
		lines, reviewable := worker.prepareReview(st, width)
		return diffRenderedMsg{draft: p, width: width, themeID: themeID, lines: lines, reviewable: reviewable, calculation: worker.calculation}
	}
}

func (m *Model) applyRenderedDiff(msg diffRenderedMsg) {
	m.diffRunning = false
	w, _ := m.diffSize()
	if m.pending != msg.draft {
		return
	}
	p := m.pending
	p.calculating = false
	if w-2 != msg.width || m.theme.ID != msg.themeID {
		return
	}
	p.reviewLines, p.reviewWidth = msg.lines, msg.width
	p.reviewable, p.calculation = msg.reviewable, msg.calculation
}
