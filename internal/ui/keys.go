package ui

import (
	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

func binding(label, description string, keys ...string) key.Binding {
	return key.NewBinding(key.WithKeys(keys...), key.WithHelp(label, description))
}

var workspaceBindings = map[string]key.Binding{
	"focus":    binding("Tab", "focus", "tab", "shift+tab"),
	"move":     binding("↑/↓ j/k", "select / scroll", "up", "down", "j", "k"),
	"page":     binding("PgUp/PgDn", "page", "pgup", "pgdown", "ctrl+u", "ctrl+d"),
	"tabs":     binding("1–4", "inspect", "1", "2", "3", "4"),
	"inspect":  binding("Enter", "focus inspector", "enter"),
	"cycle":    binding("h/l", "cycle inspector tabs", "h", "l", "left", "right"),
	"ends":     binding("g/G", "first / last delivery", "g", "G"),
	"unread":   binding("n", "next unread", "n"),
	"search":   binding("/", "find", "/"),
	"filter":   binding("f", "method", "f"),
	"target":   binding("t", "target", "t"),
	"settings": binding(",", "settings", ","),
	"replay":   binding("r", "replay selected", "r"),
	"latest":   binding("R", "replay latest", "R"),
	"edit":     binding("e", "edit here", "e"),
	"external": binding("E", "external editor", "E"),
	"draft":    binding("d", "review draft", "d"),
	"discard":  binding("D", "discard draft", "D"),
	"curl":     binding("c", "copy cURL", "c"),
	"body":     binding("y", "copy body", "y"),
	"fixture":  binding("w", "fixture", "w"),
	"clear":    binding("x", "clear history", "x"),
	"help":     binding("?", "keys", "?"),
	"quit":     binding("q", "quit", "q"),
	"abort":    binding("Ctrl+C", "quit", "ctrl+c"),
}

func workspaceKey(msg tea.KeyMsg) string {
	for name, b := range workspaceBindings {
		if key.Matches(msg, b) {
			return name
		}
	}
	return ""
}

func keyPage(s string) bool {
	switch s {
	case "pgdown", "ctrl+d", "pgup", "ctrl+u":
		return true
	}
	return false
}

// The expanded reference and contextual footer read from the same bindings.
type keyHint struct{ key, action string }

var helpSections = []struct {
	title string
	hints []keyHint
}{
	{"navigate", describeKeys("move", "page", "focus", "inspect", "tabs", "cycle", "ends", "unread")},
	{"find and configure", describeKeys("search", "filter", "target", "settings")},
	{"replay and export", describeKeys("replay", "latest", "edit", "external", "draft", "discard", "curl", "body", "fixture")},
	{"session", describeKeys("clear", "help", "quit", "abort")},
}

func describeKeys(names ...string) []keyHint {
	hints := make([]keyHint, 0, len(names))
	for _, name := range names {
		b := workspaceBindings[name].Help()
		hints = append(hints, keyHint{b.Key, b.Desc})
	}
	return hints
}

func (m *Model) hints() string {
	esc := binding("Esc", "back", "esc")
	var bindings []key.Binding
	switch m.mode {
	case modeSettings:
		return m.settingsHints()
	case modeHelp:
		bindings = []key.Binding{esc, workspaceBindings["page"], workspaceBindings["move"]}
	case modeSearch:
		bindings = []key.Binding{binding("Enter", "apply filter", "enter"), binding("Esc", "clear", "esc")}
	case modeTarget:
		bindings = []key.Binding{binding("Enter", "save target", "enter"), esc}
	case modeBodyEditor:
		bindings = []key.Binding{binding("Ctrl+S", "review diff", "ctrl+s"), binding("Esc", "cancel edit", "esc")}
	case modeFixturePath:
		bindings = []key.Binding{binding("Enter", "save reviewed fixture", "enter"), binding("Ctrl+E", "review again", "ctrl+e"), esc}
	case modeConfirm, modeDiscardDraft:
		bindings = []key.Binding{binding("y", "confirm", "y"), esc}
	case modeReplayConfirm:
		bindings = []key.Binding{esc, workspaceBindings["page"], workspaceBindings["move"]}
	case modeDiff:
		bindings = []key.Binding{binding("e/E", "edit draft", "e", "E"), esc, workspaceBindings["target"], workspaceBindings["discard"], workspaceBindings["page"]}
		w, _ := m.diffSize()
		if m.pending != nil && !m.pending.next.Truncated && w > 2 && m.diffContentH() > 0 {
			if _, reviewable := m.pending.review(m.st, w-2); reviewable {
				bindings = append([]key.Binding{binding("s", "send edited / review URL", "s"), binding("Y", "confirm remote", "Y")}, bindings...)
			}
		}
	default:
		names := []string{"help", "focus", "tabs", "search", "settings", "replay", "edit", "external", "fixture", "curl", "filter", "quit"}
		if m.focus == focusDetail {
			names = []string{"help", "focus", "cycle", "move", "settings", "replay", "edit", "external", "tabs", "fixture", "search"}
		}
		for _, name := range names {
			bindings = append(bindings, workspaceBindings[name])
		}
	}
	h := help.New()
	h.Width = m.width
	h.Styles.ShortKey = m.st.StatusKey
	h.Styles.ShortDesc = m.st.Status
	h.Styles.ShortSeparator = m.st.Status
	return h.ShortHelpView(bindings)
}
