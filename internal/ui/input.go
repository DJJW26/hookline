package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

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
	switch key.String() {
	case "enter":
		return true, false
	case "esc":
		return false, true
	case "ctrl+u":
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
