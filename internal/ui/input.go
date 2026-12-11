package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/style"
)

type inputModel struct {
	label string
	width int
	field textinput.Model
}

func newInput(label, initial string) inputModel {
	field := textinput.New()
	field.Prompt = ""
	field.Cursor.SetMode(cursor.CursorStatic)
	field.KeyMap.Paste.SetEnabled(false)
	field.SetValue(initial)
	field.CursorEnd()
	field.Focus()
	return inputModel{label: label, field: field}
}

func (in *inputModel) Update(key tea.KeyMsg) (submit, cancel bool) {
	switch matchKey(keyPrompts, key.String()).id {
	case "submit":
		return true, false
	case "back":
		return false, true
	case "clear-input":
		in.field.SetValue("")
	default:
		if key.Type == tea.KeySpace {
			key = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}}
		}
		in.field, _ = in.field.Update(key)
	}
	return false, false
}

func (in inputModel) Value() string { return in.field.Value() }

func (in *inputModel) resize(width int) {
	if in.width == width {
		return
	}
	in.width = width
	in.field.Width = max(1, width-lipgloss.Width(in.label)-2)
	position := in.field.Position()
	in.field.CursorEnd()
	in.field.SetCursor(position)
}

func (in inputModel) View(st style.Styles) string {
	label := st.InputLabel.Render(in.label) + " "
	in.field.TextStyle = st.InputText
	in.field.Cursor.Style = st.InputCursor
	line := label + in.field.View()
	if in.width > 0 {
		line = st.TruncateEnd(line, in.width)
	}
	return line
}

func blankLine(width int) string { return strings.Repeat(" ", max(0, width)) }

func (m *Model) openTarget() {
	m.mode = modeTarget
	m.input = newInput("target", m.target)
}

func (m *Model) updateSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	submit, cancel := m.input.Update(msg)
	if !submit {
		m.search = m.input.Value() // live filtering while typing
		if cancel {
			m.search = ""
		}
		m.visibleDirty = true
	}
	if submit || cancel {
		m.closeInput(cancel)
	}
	return m, nil
}

func (m *Model) updateTarget(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.targetSaving {
		return m, nil
	}
	submit, cancel := m.input.Update(msg)
	if cancel {
		m.closeInput(true)
	}
	if !submit {
		return m, nil
	}
	target := normalizeTarget(strings.TrimSpace(m.input.Value()))
	if err := replay.ValidateTarget(target); err != nil {
		return m, m.showToast(toastBad, "", err.Error())
	}
	return m.submitTarget(target)
}

func (m *Model) updateJSONPointer(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	submit, cancel := m.input.Update(msg)
	if cancel {
		m.closeInput(true)
	}
	if !submit {
		return m, nil
	}
	sel := m.selection()
	m.closeInput(false)
	if sel == nil || sel.ID != m.jsonPointerID {
		return m, m.showToast(toastWarn, "", "capture changed — reopen JSON Pointer copy")
	}
	return m, m.startExport(*sel, "JSON value", m.input.Value())
}

func (m *Model) closeInput(cancel bool) {
	if cancel {
		m.input = newInput(m.input.label, "")
	}
	m.mode = m.returnMode()
}

// normalizeTarget adds the http:// scheme when the user omitted it, so
// "localhost:3000" works instead of failing at replay time.
func normalizeTarget(t string) string {
	if t != "" && !strings.Contains(t, "://") {
		return "http://" + t
	}
	return t
}
