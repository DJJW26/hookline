package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type inputBand uint8

const (
	noInputBand inputBand = iota
	targetInputBand
	filterInputBand
)

// Each screen owns how keys, mouse input, and the terminal frame are routed.
// A screen without a mouse handler consumes the event. The workspace may
// still be visible behind a prompt, but it receives keys and mouse only when
// the screen explicitly delegates them.
type screen struct {
	scope keyScope
	key   func(*Model, tea.KeyMsg, matchedKey) (tea.Model, tea.Cmd)
	mouse func(*Model, tea.MouseMsg, workspaceLayout) (tea.Model, tea.Cmd)
	body  func(*Model, workspaceLayout) string
	hints func(*Model, *screenHints)

	input     inputBand
	resize    func(*Model)
	update    func(*Model, tea.Msg) tea.Cmd
	onClear   func(*Model)
	detail    func(*Model) string
	inspector func(*Model, paneRect)
	preview   bool
}

func (m *Model) activeScreen() screen {
	switch m.mode {
	case modeHelp:
		return screen{
			scope: keyHelp, key: shortcutKey((*Model).updateHelp),
			body: func(m *Model, l workspaceLayout) string {
				return m.help.View(m.st, m.width, l.bodyH)
			},
			hints: showHints("back", "page", "move"), resize: (*Model).clampHelpOffset,
		}
	case modeConfirm:
		return screen{
			scope: keyConfirm, key: actionKey((*Model).updateConfirm),
			body:  decisionBody("Clear capture history?", "This removes saved captures and clears the delivery stream."),
			hints: showHints("confirm", "back"),
		}
	case modeDiscardDraft:
		return screen{
			scope: keyDiscardDraft, key: actionKey((*Model).updateDiscardDraft),
			body:  decisionBody("Discard edited draft?", "The original captured delivery stays available."),
			hints: showHints("confirm", "back"), onClear: (*Model).dismissScreen,
		}
	case modeSettings:
		return screen{
			scope: keySettings, key: func(m *Model, msg tea.KeyMsg, _ matchedKey) (tea.Model, tea.Cmd) {
				return m.updateSettings(msg)
			},
			body: func(m *Model, l workspaceLayout) string {
				if m.settings != nil {
					return m.settingsView(m.width, l.bodyH)
				}
				return m.workspaceView(l)
			},
			hints: (*Model).settingsHints,
		}
	case modeSearch:
		return screen{
			scope: keySearch, key: promptKey((*Model).updateSearch), input: filterInputBand, preview: true,
			hints: func(_ *Model, h *screenHints) {
				h.add("submit")
				h.describe("back", "clear")
			},
		}
	case modeTarget:
		return screen{
			scope: keyTarget, key: promptKey((*Model).updateTarget), input: targetInputBand, preview: true,
			hints: describedHint("submit", "save target", "back"),
		}
	case modeJSONPointer:
		return screen{
			scope: keyJSONPointer, key: promptKey((*Model).updateJSONPointer), input: filterInputBand, preview: true,
			hints: describedHint("submit", "copy JSON value", "back"),
		}
	case modeFixturePath:
		return screen{
			scope: keyFixturePath, key: func(m *Model, msg tea.KeyMsg, k matchedKey) (tea.Model, tea.Cmd) {
				return m.updateFixturePath(msg, k.id)
			},
			input: filterInputBand, hints: describedHint("submit", "save reviewed fixture", "review-fixture", "back"), preview: true,
		}
	case modeMethodPicker:
		return screen{
			scope: keyMethodPicker, key: func(m *Model, _ tea.KeyMsg, k matchedKey) (tea.Model, tea.Cmd) {
				m.updateMethodPicker(k)
				return m, nil
			},
			body: func(m *Model, l workspaceLayout) string {
				if m.methodPicker != nil {
					return m.methodPickerView(m.width, l.bodyH)
				}
				return m.workspaceView(l)
			},
			hints: func(_ *Model, h *screenHints) {
				h.describe("submit", "apply method")
				h.describe("back", "cancel")
				h.add("move", "page")
			},
		}
	case modeReplayConfirm:
		return screen{
			scope: keyReplayConfirm, key: shortcutKey((*Model).updateReplayConfirm), mouse: (*Model).mouseReplayConfirm,
			body: func(m *Model, l workspaceLayout) string {
				if m.pendingReplay != nil {
					lines, _ := m.replayConfirmLines(m.pendingReplay)
					return strings.Join(lines, "\n")
				}
				return m.workspaceView(l)
			},
			hints: (*Model).replayConfirmHints, resize: (*Model).resetRemoteReview, onClear: (*Model).dismissScreen,
		}
	case modeBodyEditor:
		return screen{
			scope: keyBodyEditor, key: func(m *Model, msg tea.KeyMsg, k matchedKey) (tea.Model, tea.Cmd) {
				return m.updateBodyEditor(msg, k.id)
			},
			mouse: (*Model).mouseBodyEditor,
			body: func(m *Model, l workspaceLayout) string {
				if m.inlineEditor != nil && l.bodyH >= 4 {
					return m.bodyEditorView()
				}
				return m.workspaceView(l)
			},
			hints: func(_ *Model, h *screenHints) {
				h.add("review-body")
				h.describe("back", "cancel edit")
			},
			resize: (*Model).resizeBodyEditor, update: (*Model).updateBodyEditorField,
		}
	case modeDiff:
		return screen{
			scope: keyDiff, key: shortcutKey((*Model).updateDiff), mouse: (*Model).mouseDiff,
			hints: (*Model).diffHints, onClear: (*Model).dismissScreen,
			detail: (*Model).diffView, inspector: (*Model).syncDiffInspector,
		}
	default:
		scope := keyList
		if m.focus == focusDetail {
			scope = keyInspector
		}
		return screen{
			scope: scope, key: shortcutKey((*Model).updateNormal), mouse: (*Model).mouseWorkspace,
			hints: (*Model).workspaceHints, preview: true,
		}
	}
}

func actionKey(update func(*Model, string) (tea.Model, tea.Cmd)) func(*Model, tea.KeyMsg, matchedKey) (tea.Model, tea.Cmd) {
	return func(m *Model, _ tea.KeyMsg, k matchedKey) (tea.Model, tea.Cmd) { return update(m, k.id) }
}

func shortcutKey(update func(*Model, matchedKey) (tea.Model, tea.Cmd)) func(*Model, tea.KeyMsg, matchedKey) (tea.Model, tea.Cmd) {
	return func(m *Model, _ tea.KeyMsg, k matchedKey) (tea.Model, tea.Cmd) { return update(m, k) }
}

func promptKey(update func(*Model, tea.KeyMsg) (tea.Model, tea.Cmd)) func(*Model, tea.KeyMsg, matchedKey) (tea.Model, tea.Cmd) {
	return func(m *Model, msg tea.KeyMsg, _ matchedKey) (tea.Model, tea.Cmd) { return update(m, msg) }
}

func decisionBody(title, description string) func(*Model, workspaceLayout) string {
	return func(m *Model, _ workspaceLayout) string { return m.decisionCard(title, description) }
}

func (m *Model) dismissScreen() { m.mode = modeNormal }
