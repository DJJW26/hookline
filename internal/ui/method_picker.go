package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/DJJW26/hookline/internal/style"
)

// Freeze choices while picking so live captures cannot move the highlight.
type methodPicker struct{ selected int }

func (m *Model) refreshMethods() {
	active := ""
	if m.methodIdx > 0 && m.methodIdx < len(m.methodCycle) {
		active = m.methodCycle[m.methodIdx]
	}
	methods := []string{"", "GET", "POST", "PUT", "PATCH", "DELETE"}
	seen := make(map[string]bool, len(methods))
	for _, method := range methods {
		seen[strings.ToUpper(method)] = true
	}
	var extra []string
	add := func(method string) {
		canonical := strings.ToUpper(method)
		if !seen[canonical] {
			seen[canonical] = true
			extra = append(extra, method)
		}
	}
	// Keep an active method available even after its captures leave memory.
	add(active)
	for _, d := range m.items {
		add(d.Method)
	}
	sort.Slice(extra, func(i, j int) bool {
		return strings.ToUpper(extra[i]) < strings.ToUpper(extra[j])
	})
	m.methodCycle = append(methods, extra...)
	m.methodIdx = 0
	for i, method := range m.methodCycle {
		if strings.EqualFold(method, active) {
			m.methodIdx = i
			break
		}
	}
}

func (m *Model) openMethodPicker() {
	m.refreshMethods()
	m.methodPicker = &methodPicker{selected: m.methodIdx}
	m.mode = modeMethodPicker
}

func (m *Model) methodPickerRows() int { return max(1, m.bodyHeight()-1) }

func (m *Model) updateMethodPicker(shortcut matchedKey) {
	p := m.methodPicker
	if p == nil {
		m.mode = m.returnMode()
		return
	}
	switch shortcut.id {
	case "move", "page":
		p.selected = min(len(m.methodCycle)-1, max(0, p.selected+shortcut.scrollDelta(m.methodPickerRows())))
	case "ends":
		p.selected = 0
		if shortcut.index == 1 {
			p.selected = len(m.methodCycle) - 1
		}
	case "submit":
		m.methodIdx = p.selected
		m.visibleDirty = true
		fallthrough
	case "back":
		m.methodPicker = nil
		m.mode = m.returnMode()
	}
}

func (m *Model) methodPickerView(width, height int) string {
	if height <= 0 || width <= 0 {
		return ""
	}
	p := m.methodPicker
	label := func(index int) string {
		if index == 0 {
			return "All methods"
		}
		return style.EscapeInline(m.methodCycle[index])
	}
	if height == 1 {
		return m.st.TruncateEnd("Method: "+label(p.selected), width)
	}
	lines := []string{m.st.HelpTitle.Render(m.st.TruncateEnd(fmt.Sprintf("Method filter · %d/%d", p.selected+1, len(m.methodCycle)), width))}
	rows := max(1, height-1)
	start := max(0, p.selected-rows+1)
	for i := start; i < min(len(m.methodCycle), start+rows); i++ {
		prefix := "  "
		if i == p.selected {
			prefix = "> "
		}
		text := m.st.TruncateEnd(prefix+label(i), width)
		if i == p.selected {
			text = m.st.TabActive.Render(text)
		}
		lines = append(lines, text)
	}
	return strings.Join(lines, "\n")
}
