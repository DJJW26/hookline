package ui

import (
	"bytes"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/style"
)

const inlineBodyLimit = 64 << 10

type bodyEditor struct {
	delivery delivery.Delivery
	field    textarea.Model
	crlf     bool
	focus    focus
	revision uint64
}

func (m *Model) openInlineEditor(d delivery.Delivery) tea.Cmd {
	if len(d.Body) > inlineBodyLimit || d.IsBinaryBody() {
		return m.showToast(toastWarn, "", "press E to open this body in your external editor")
	}
	crlf := bytes.Count(d.Body, []byte("\r\n")) > 0 &&
		bytes.Count(d.Body, []byte{'\n'}) == bytes.Count(d.Body, []byte("\r\n"))
	original := string(d.Body)
	if crlf {
		original = strings.ReplaceAll(original, "\r\n", "\n")
	}
	field := textarea.New()
	field.Prompt = ""
	field.MaxHeight, field.MaxWidth = 0, 0
	field.Cursor.SetMode(cursor.CursorStatic)
	field.FocusedStyle = textarea.Style{
		Text: m.st.Body, CursorLine: m.st.Body,
		LineNumber: m.st.RowDim, CursorLineNumber: m.st.StatusKey,
		EndOfBuffer: m.st.RowDim,
	}
	field.SetValue(original)
	if field.Value() != original {
		return m.showToast(toastWarn, "", "press E to edit this body without changing its formatting")
	}
	field.Focus()
	field, _ = field.Update(tea.KeyMsg{Type: tea.KeyCtrlHome})
	m.editorRevision++
	m.inlineEditor = &bodyEditor{delivery: d, field: field, crlf: crlf, focus: m.focus, revision: m.editorRevision}
	m.mode = modeBodyEditor
	m.resizeBodyEditor()
	return nil
}

func (m *Model) resizeBodyEditor() {
	if edit := m.inlineEditor; edit != nil {
		edit.field.SetWidth(max(1, m.width-2))
		edit.field.SetHeight(max(1, m.bodyHeight()-3))
	}
}

func (m *Model) updateBodyEditorField(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	if edit := m.inlineEditor; edit != nil {
		edit.field, cmd = edit.field.Update(msg)
	}
	return cmd
}

func (m *Model) mouseBodyEditor(msg tea.MouseMsg, layout workspaceLayout) (tea.Model, tea.Cmd) {
	// The full-width editor has a top border, a title, and a bottom border.
	text := paneRect{x: 1, y: layout.bodyY + 2, w: m.width - 2, h: layout.bodyH - 3}
	if m.inlineEditor != nil && text.contains(msg.X, msg.Y) {
		return m, m.inlineEditor.scroll(msg.Button)
	}
	return m, nil
}

func (m *Model) closeBodyEditorOnClear() {
	if edit := m.inlineEditor; edit != nil {
		m.focus = edit.focus
		m.inlineEditor = nil
	}
	m.dismissScreen()
}

func (m *Model) updateBodyEditor(key tea.KeyMsg, action string) (tea.Model, tea.Cmd) {
	edit := m.inlineEditor
	switch action {
	case "back", "review-body":
		m.inlineEditor = nil
		m.mode, m.focus = m.returnMode(), edit.focus
		if action == "review-body" {
			value := edit.field.Value()
			if edit.crlf {
				value = strings.ReplaceAll(value, "\n", "\r\n")
			}
			return m.applyEditorDone(editorDoneMsg{d: edit.delivery, body: []byte(value), revision: edit.revision})
		}
		return m, nil
	default:
		var cmd tea.Cmd
		edit.field, cmd = edit.field.Update(key)
		return m, cmd
	}
}

func (edit *bodyEditor) scroll(button tea.MouseButton) tea.Cmd {
	var move func()
	switch button {
	case tea.MouseButtonWheelUp:
		move = edit.field.CursorUp
	case tea.MouseButtonWheelDown:
		move = edit.field.CursorDown
	default:
		return nil
	}
	// The textarea keeps its caret within view. Move it with the wheel so
	// the viewport follows instead of snapping back to the previous line.
	for range 3 {
		move()
	}
	var cmd tea.Cmd
	edit.field, cmd = edit.field.Update(nil)
	return cmd
}

func (m *Model) bodyEditorView() string {
	edit := m.inlineEditor
	title := paneTitle(m.st, m.st.PanelTitle.Render(" Edit body"),
		m.st.PanelNote.Render(style.EscapeInline(edit.delivery.Method+" "+edit.delivery.URL())), m.width-2)
	rows := append([]string{title}, strings.Split(edit.field.View(), "\n")...)
	return renderPanelRows(m.st, m.st.PanelFocus, rows, m.width-2, m.bodyHeight()-2)
}
