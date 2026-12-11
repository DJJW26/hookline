package ui

import (
	"strconv"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
)

func binding(label, description string, keys ...string) key.Binding {
	return key.NewBinding(key.WithKeys(keys...), key.WithHelp(label, description))
}

type keyScope uint16

const (
	keyList keyScope = 1 << iota
	keyInspector
	keyDiff
	keyHelp
	keyReplayConfirm
	keySearch
	keyTarget
	keyBodyEditor
	keyFixturePath
	keyConfirm
	keyDiscardDraft
	keySettings
	keyMethodPicker
	keyJSONPointer
)

const (
	keyNormal    = keyList | keyInspector
	keyWorkspace = keyNormal | keyDiff
	keyPrompts   = keySearch | keyTarget | keyFixturePath | keyJSONPointer
	keyDialogs   = keyConfirm | keyDiscardDraft
	keyGlobal    = keyWorkspace | keyHelp | keyReplayConfirm | keyPrompts | keyBodyEditor | keyDialogs | keySettings | keyMethodPicker
)

type keyAction struct {
	id      string
	scope   keyScope
	section string
	binding key.Binding
}

const (
	helpNavigate = "navigate"
	helpFind     = "find and configure"
	helpExport   = "replay and export"
	helpSession  = "session"
)

// This order defines both the dispatch priority and the expanded reference.
var keyActions = []keyAction{
	{"move", keyWorkspace | keyHelp | keyReplayConfirm | keySettings | keyMethodPicker, helpNavigate, binding("↑/↓ j/k", "select / scroll", "down", "up", "j", "k")},
	{"page", keyWorkspace | keyHelp | keyReplayConfirm | keyMethodPicker, helpNavigate, binding("PgUp/PgDn", "page", "pgdown", "pgup", "ctrl+d", "ctrl+u")},
	{"focus", keyWorkspace, helpNavigate, binding("Tab", "focus", "tab", "shift+tab")},
	{"inspect", keyNormal, helpNavigate, binding("Enter", "focus inspector", "enter")},
	{"tabs", keyWorkspace, helpNavigate, inspectorTabBinding()},
	{"cycle", keyInspector | keyDiff, helpNavigate, binding("h/l", "cycle inspector tabs", "l", "h", "right", "left")},
	{"ends", keyWorkspace | keyMethodPicker, helpNavigate, binding("g/G", "first / last delivery", "g", "G")},
	{"unread", keyWorkspace, helpNavigate, binding("n", "next unread", "n")},
	{"search", keyWorkspace, helpFind, binding("/", "find", "/")},
	{"filter", keyWorkspace, helpFind, binding("f", "pick method", "f")},
	{"filter-next", keyWorkspace, helpFind, binding("F", "next method", "F")},
	{"target", keyWorkspace | keyReplayConfirm | keySettings, helpFind, binding("t", "target", "t")},
	{"settings", keyWorkspace | keyReplayConfirm | keySettings, helpFind, binding(",", "settings", ",")},
	{"replay", keyWorkspace, helpExport, binding("r", "replay selected", "r")},
	{"latest", keyWorkspace, helpExport, binding("R", "replay latest", "R")},
	{"replay-batch", keyNormal, helpExport, binding("Ctrl+R", "replay filtered deliveries", "ctrl+r")},
	{"edit", keyWorkspace, helpExport, binding("e", "edit here", "e")},
	{"external", keyWorkspace, helpExport, binding("E", "external editor", "E")},
	{"edit-headers", keyWorkspace, helpExport, binding("H", "edit replay headers", "H")},
	{"draft", keyWorkspace, helpExport, binding("d", "review draft", "d")},
	{"discard", keyWorkspace, helpExport, binding("D", "discard draft", "D")},
	{"curl", keyWorkspace, helpExport, binding("c", "copy cURL", "c")},
	{"body", keyWorkspace, helpExport, binding("y", "copy body", "y")},
	{"json-pointer", keyWorkspace, helpExport, binding("J", "copy JSON Pointer value", "J")},
	{"fixture", keyWorkspace, helpExport, binding("w", "fixture", "w")},
	{"older", keyWorkspace, helpSession, binding("b", "load older history", "b")},
	{"clear", keyWorkspace, helpSession, binding("x", "clear history", "x")},
	{"help", keyWorkspace | keyHelp, helpSession, binding("?", "keys", "?")},
	{"quit", keyWorkspace | keyHelp | keyReplayConfirm, helpSession, binding("q", "quit", "q")},
	{"abort", keyGlobal, helpSession, binding("Ctrl+C", "quit", "ctrl+c")},
	{"back", keyGlobal, "", binding("Esc", "back", "esc")},
	{"send-draft", keyDiff, "", binding("s", "send edited / review URL", "s", "enter")},
	{"send-remote", keyDiff | keyReplayConfirm, "", binding("Y", "confirm remote", "Y")},
	{"confirm", keyDialogs, "", binding("y", "confirm", "y", "Y", "enter")},
	{"decline", keyDialogs | keyReplayConfirm, "", binding("n", "cancel", "n", "N")},
	{"submit", keyPrompts | keySettings | keyMethodPicker, "", binding("Enter", "apply filter", "enter")},
	{"clear-input", keyPrompts, "", binding("Ctrl+U", "clear input", "ctrl+u")},
	{"review-body", keyBodyEditor, "", binding("Ctrl+S", "review diff", "ctrl+s")},
	{"review-fixture", keyFixturePath, "", binding("Ctrl+E", "review again", "ctrl+e")},
}

func inspectorTabBinding() key.Binding {
	keys := make([]string, len(detailTabs))
	for i := range keys {
		keys[i] = strconv.Itoa(i + 1)
	}
	return binding(keys[0]+"–"+keys[len(keys)-1], "inspect", keys...)
}

type matchedKey struct {
	id    string
	index int
}

// Directional bindings list forward/backward pairs in order.
func (k matchedKey) direction() int {
	if k.index%2 == 0 {
		return 1
	}
	return -1
}

func (k matchedKey) scrollDelta(pageHeight int) int {
	if k.id == "page" {
		return k.direction() * max(1, pageHeight)
	}
	return k.direction()
}

func matchKey(scope keyScope, name string) matchedKey {
	for _, action := range keyActions {
		if action.scope&scope == 0 || !action.binding.Enabled() {
			continue
		}
		for i, alias := range action.binding.Keys() {
			if alias == name {
				return matchedKey{action.id, i}
			}
		}
	}
	return matchedKey{}
}

func (m *Model) keyScope() keyScope {
	return m.activeScreen().scope
}

type keyHint struct{ key, action string }

type helpSection struct {
	title string
	hints []keyHint
}

var helpSections = workspaceHelpSections()

func workspaceHelpSections() []helpSection {
	var sections []helpSection
	for _, title := range []string{helpNavigate, helpFind, helpExport, helpSession} {
		section := helpSection{title: title}
		for _, action := range keyActions {
			if action.section == title && action.binding.Enabled() {
				hint := action.binding.Help()
				section.hints = append(section.hints, keyHint{hint.Key, hint.Desc})
			}
		}
		sections = append(sections, section)
	}
	return sections
}

func scopedBinding(scope keyScope, id string) key.Binding {
	for _, action := range keyActions {
		if action.id == id && action.scope&scope != 0 {
			return action.binding
		}
	}
	return key.Binding{}
}

type screenHints struct {
	scope    keyScope
	bindings []key.Binding
	text     string
}

func (h *screenHints) add(ids ...string) {
	for _, id := range ids {
		h.bindings = append(h.bindings, scopedBinding(h.scope, id))
	}
}

func (h *screenHints) describe(id, description string) {
	b := scopedBinding(h.scope, id)
	b.SetHelp(b.Help().Key, description)
	h.bindings = append(h.bindings, b)
}

func showHints(ids ...string) func(*Model, *screenHints) {
	return func(_ *Model, h *screenHints) { h.add(ids...) }
}

func describedHint(id, description string, additional ...string) func(*Model, *screenHints) {
	return func(_ *Model, h *screenHints) {
		h.describe(id, description)
		h.add(additional...)
	}
}

func (m *Model) workspaceHints(h *screenHints) {
	if m.replayCancel != nil {
		h.describe("back", "cancel replay")
	}
	if m.focus == focusDetail {
		h.add("help", "focus", "cycle", "move", "settings", "replay")
		h.describe("replay-batch", "batch replay")
		h.add("edit", "edit-headers", "external", "tabs", "fixture", "search")
	} else {
		h.add("help", "focus", "tabs", "search", "settings", "replay")
		h.describe("replay-batch", "batch replay")
		h.add("edit", "edit-headers", "external", "fixture", "curl", "filter", "quit")
	}
	if m.cfg.OlderHistory != nil {
		h.add("older")
	}
}

func (m *Model) hints() string {
	screen := m.activeScreen()
	hints := screenHints{scope: screen.scope}
	screen.hints(m, &hints)
	if hints.text != "" {
		return hints.text
	}
	h := help.New()
	h.Width = m.width
	h.Styles.ShortKey = m.st.StatusKey
	h.Styles.ShortDesc = m.st.Status
	h.Styles.ShortSeparator = m.st.Status
	return h.ShortHelpView(hints.bindings)
}
