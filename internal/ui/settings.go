package ui

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/DJJW26/hookline/internal/config"
	"github.com/DJJW26/hookline/internal/sign"
	"github.com/DJJW26/hookline/internal/style"
)

// RuntimeSettings describes the initial listener and palette.
type RuntimeSettings struct {
	Theme      string
	AutoTheme  style.Theme
	Bind       string
	Port       int
	Status     int
	Forwarding bool
}

type settingsValues struct {
	Theme, SignProvider, SignSecret string
	Status                          int
	ReduceMotion                    bool
}

type settingsScreen int

const (
	settingsMenu settingsScreen = iota
	settingsChoice
	settingsText
	settingsSecret
)

type settingsModel struct {
	screen        settingsScreen
	entry         *setting
	selected      int
	menuOffset    int
	choices       []string
	originalTheme style.Theme
	input         textinput.Model
	errorText     string
	saving        func() tea.Cmd
}

type setting struct {
	binding key.Binding
	label   string
	value   func(*Model) string
	action  func(*Model) tea.Cmd
	choice  *settingsChoiceEditor
	text    *settingsTextEditor
}

type settingsChoiceEditor struct {
	title   string
	choices func() []string
	current func(*Model) string
	preview func(*Model, string) error
	apply   func(*Model, string) tea.Cmd
}

type settingsTextEditor struct {
	hint, prompt string
	limit        int
	current      func(*Model) string
	available    func(*Model) bool
	apply        func(*Model, string) tea.Cmd
}

var settingsEntries = []setting{
	{
		binding: scopedBinding(keySettings, "target"),
		label:   "Replay target",
		value: func(m *Model) string {
			if m.target == "" {
				return "unset"
			}
			return style.EscapeInline(m.target)
		},
		action: func(m *Model) tea.Cmd {
			m.settings = nil
			m.mode = m.returnMode()
			m.openTarget()
			return nil
		},
	},
	{
		binding: key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "theme")),
		label:   "Theme",
		value:   (*Model).settingsThemeID,
		choice: &settingsChoiceEditor{
			title:   "Theme preview",
			choices: func() []string { return append([]string{"auto"}, style.IDs()...) },
			current: (*Model).settingsThemeID,
			preview: (*Model).previewSettingsTheme,
			apply: func(m *Model, theme string) tea.Cmd {
				return m.saveSetting(config.Preferences{Theme: &theme}, func() tea.Cmd {
					m.runtime.Theme = theme
					return m.showToast(toastGood, "", "theme set to "+theme)
				})
			},
		},
	},
	{
		binding: key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "status")),
		label:   "Capture response",
		value: func(m *Model) string {
			if m.cfg.Runtime.Forwarding {
				return "from forwarding target"
			}
			code := m.runtime.Status
			if code <= 0 {
				return "unavailable"
			}
			return strings.TrimSpace(fmt.Sprintf("%d %s", code, http.StatusText(code)))
		},
		text: &settingsTextEditor{
			hint: "Applied to new requests.", prompt: "Status ", limit: 3,
			current: func(m *Model) string { return strconv.Itoa(m.runtime.Status) },
			available: func(m *Model) bool {
				return !m.cfg.Runtime.Forwarding && (m.cfg.SetStatus != nil || m.cfg.SaveSettings != nil)
			},
			apply: (*Model).applyCaptureStatus,
		},
	},
	{
		binding: key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "signer")),
		label:   "Re-sign replay",
		value:   (*Model).settingsSigner,
		choice: &settingsChoiceEditor{
			title:   "Replay signer",
			choices: func() []string { return append([]string{""}, sign.Supported()...) },
			current: func(m *Model) string { return m.runtime.SignProvider },
			apply:   (*Model).chooseSettingsSigner,
		},
	},
	{
		binding: key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "motion")),
		label:   "Reduced motion",
		value: func(m *Model) string {
			if m.runtime.ReduceMotion {
				return "on"
			}
			return "off"
		},
		action: func(m *Model) tea.Cmd {
			reduce := !m.runtime.ReduceMotion
			return m.saveSetting(config.Preferences{ReduceMotion: &reduce}, func() tea.Cmd {
				m.runtime.ReduceMotion = reduce
				return nil
			})
		},
	},
}

var (
	settingsNumberKey = key.NewBinding(key.WithKeys("0", "1", "2", "3", "4", "5"), key.WithHelp("number", "pick"))
	settingsEnterKey  = settingsKeyHint("submit", "apply")
	settingsCloseKey  = settingsKeyHint("back", "close")
	settingsBackKey   = scopedBinding(keySettings, "back")
)

func (m *Model) openSettings() {
	m.settings = &settingsModel{}
	m.mode = modeSettings
}

func (m *Model) updateSettings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := m.settings
	shortcut := matchKey(keySettings, msg.String())
	if shortcut.id == "abort" {
		return m, tea.Quit
	}
	if s.saving != nil {
		return m, nil
	}
	switch shortcut.id {
	case "back":
		switch s.screen {
		case settingsMenu:
			m.settings = nil
			m.mode = m.returnMode()
		case settingsSecret:
			s.input = textinput.Model{}
			s.screen = settingsChoice
			s.errorText = ""
		default:
			m.restoreSettingsPreview()
			s.showMenu()
		}
		return m, nil
	}
	switch s.screen {
	case settingsMenu:
		switch shortcut.id {
		case "move":
			end := m.settingsMenuEnd()
			s.menuOffset = min(end, max(0, min(s.menuOffset, end)+shortcut.direction()))
		case "settings":
			m.settings = nil
			m.mode = m.returnMode()
		default:
			for i := range settingsEntries {
				entry := &settingsEntries[i]
				if key.Matches(msg, entry.binding) {
					return m, m.openSetting(entry)
				}
			}
		}
	case settingsChoice:
		return m, m.updateSettingsChoice(msg, shortcut)
	case settingsText, settingsSecret:
		s.errorText = ""
		if shortcut.id == "submit" {
			return m, m.commitSettingsInput()
		}
		var cmd tea.Cmd
		s.input.Width = settingsInputWidth(min(m.width-2, 64), s.input.Prompt)
		s.input, cmd = s.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) openSetting(entry *setting) tea.Cmd {
	s := m.settings
	s.errorText = ""
	if entry.action != nil {
		return entry.action(m)
	}
	if entry.choice != nil {
		s.entry, s.screen = entry, settingsChoice
		s.choices = entry.choice.choices()
		s.selected = settingIndex(s.choices, entry.choice.current(m))
		s.originalTheme = m.theme
		return nil
	}
	editor := entry.text
	if !editor.available(m) {
		return m.showToast(toastWarn, "", "capture response status is unavailable in this session")
	}
	s.entry, s.screen = entry, settingsText
	s.input = settingsInput(editor.prompt, editor.current(m))
	s.input.CharLimit = editor.limit
	return nil
}

func (m *Model) updateSettingsChoice(msg tea.KeyMsg, shortcut matchedKey) tea.Cmd {
	s := m.settings
	s.errorText = ""
	commit := shortcut.id == "submit"
	switch shortcut.id {
	case "move":
		s.selected = min(len(s.choices)-1, max(0, s.selected+shortcut.direction()))
	default:
		if n, err := strconv.Atoi(msg.String()); err == nil && n >= 0 && n < len(s.choices) {
			s.selected, commit = n, true
		}
	}
	choice := s.choices[s.selected]
	if preview := s.entry.choice.preview; preview != nil && (commit || shortcut.id == "move") {
		if err := preview(m, choice); err != nil {
			s.errorText = err.Error()
			return nil
		}
	}
	if commit {
		return s.entry.choice.apply(m, choice)
	}
	return nil
}

func (m *Model) restoreSettingsPreview() {
	s := m.settings
	if s.screen == settingsChoice && s.entry.choice.preview != nil {
		m.applySettingsTheme(s.originalTheme)
	}
}

func (m *Model) chooseSettingsSigner(provider string) tea.Cmd {
	s := m.settings
	if provider == "" {
		return m.applySettingsSigner("", "")
	}
	s.screen = settingsSecret
	s.input = settingsInput("Test secret ", "")
	s.input.EchoMode = textinput.EchoPassword
	s.input.EchoCharacter = '*'
	s.input.CharLimit = 4096
	return nil
}

func (m *Model) commitSettingsInput() tea.Cmd {
	s := m.settings
	value := s.input.Value()
	if s.screen == settingsSecret {
		if value == "" {
			s.errorText = "Enter a test signing secret."
			return nil
		}
		return m.applySettingsSigner(s.choices[s.selected], value)
	}
	return s.entry.text.apply(m, value)
}

func (m *Model) applySettingsSigner(provider, secret string) tea.Cmd {
	return m.saveSetting(config.Preferences{Sign: &provider}, func() tea.Cmd {
		m.runtime.SignProvider, m.runtime.SignSecret = provider, secret
		m.pendingReplay = nil
		if provider == "" {
			return m.showToast(toastNeutral, "", "re-signing off")
		}
		return m.showToast(toastGood, "", "re-signing with "+provider)
	})
}

func (m *Model) applyCaptureStatus(value string) tea.Cmd {
	s := m.settings
	code, err := strconv.Atoi(value)
	if err != nil || code < 200 || code > 599 {
		s.errorText = "Enter an HTTP status from 200 to 599."
		return nil
	}
	if m.cfg.SaveSettings == nil {
		if err := m.cfg.SetStatus(code); err != nil {
			s.errorText = "Capture response update failed."
			return nil
		}
	}
	return m.saveSetting(config.Preferences{Status: &code}, func() tea.Cmd {
		m.runtime.Status = code
		return m.showToast(toastGood, "", fmt.Sprintf("capture response set to %d", code))
	})
}

type settingsSavedMsg struct{ err error }

func (m *Model) saveSetting(change config.Preferences, apply func() tea.Cmd) tea.Cmd {
	s := m.settings
	s.saving = apply
	save := m.cfg.SaveSettings
	if save == nil {
		return m.finishSettingsSave(settingsSavedMsg{})
	}
	m.toast = nil
	return func() tea.Msg { return settingsSavedMsg{err: save(change)} }
}

func (m *Model) finishSettingsSave(msg settingsSavedMsg) tea.Cmd {
	s := m.settings
	if s == nil || s.saving == nil {
		return nil
	}
	apply := s.saving
	s.saving = nil
	if msg.err != nil {
		m.restoreSettingsPreview()
		s.errorText = "Could not save setting: " + style.EscapeInline(msg.err.Error())
		return m.showToast(toastBad, "settings save failed", msg.err.Error())
	}
	s.showMenu()
	return apply()
}

func (m *Model) settingsSigner() string {
	if m.runtime.SignProvider == "" {
		return "off"
	}
	secret := "secret missing"
	if m.runtime.SignSecret != "" {
		secret = "secret set"
	}
	return m.runtime.SignProvider + " · " + secret
}

func (m *Model) settingsThemeID() string {
	if id := m.runtime.Theme; id != "" {
		return id
	}
	return "auto"
}

func (m *Model) previewSettingsTheme(id string) error {
	theme := m.cfg.Runtime.AutoTheme
	if id != "auto" {
		var err error
		theme, err = style.Lookup(id)
		if err != nil {
			return err
		}
	} else if theme.ID == "" {
		// Reuse the initial palette when no Auto palette was supplied.
		theme = m.settings.originalTheme
	}
	m.applySettingsTheme(theme)
	return nil
}

func (m *Model) applySettingsTheme(theme style.Theme) {
	m.theme = theme
	m.st = style.New(theme)
	m.detail.cacheKey = ""
	if m.pending != nil {
		m.pending.reviewLines = nil
	}
}

func (s *settingsModel) showMenu() {
	*s = settingsModel{}
}

func settingIndex(choices []string, current string) int {
	for i, choice := range choices {
		if choice == current {
			return i
		}
	}
	return 0
}

func settingsInput(prompt, value string) textinput.Model {
	input := textinput.New()
	input.Prompt = prompt
	input.Cursor.SetMode(cursor.CursorStatic)
	input.KeyMap.Paste.SetEnabled(false)
	input.SetValue(value)
	input.CursorEnd()
	input.Focus()
	return input
}

func (m *Model) settingsView(width, height int) string {
	if width < 6 || height < 3 {
		return m.st.TruncateEnd("Settings · Esc closes", width)
	}
	s := m.settings
	inner := min(width-2, 64)
	title, lines := m.settingsContent(inner)
	visible := settingsVisibleRows(height)
	if end := max(0, len(lines)-visible); end > 0 {
		switch s.screen {
		case settingsMenu:
			lines = lines[min(s.menuOffset, end):]
		case settingsChoice:
			lines = lines[min(max(0, s.selected-visible+1), end):]
		}
	}
	lines = append([]string{m.st.PanelTitle.Render(title)}, lines[:min(visible, len(lines))]...)
	for i, line := range lines {
		line = m.st.TruncateEnd(line, inner)
		lines[i] = line + strings.Repeat(" ", max(0, inner-lipgloss.Width(line)))
	}
	panel := m.st.PanelFocus.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panel)
}

func settingsVisibleRows(height int) int { return max(1, min(height-2, 12)-1) }

func (m *Model) settingsMenuEnd() int {
	_, lines := m.settingsContent(m.width)
	return max(0, len(lines)-settingsVisibleRows(m.bodyHeight()))
}

func (m *Model) settingsContent(width int) (string, []string) {
	s := m.settings
	switch s.screen {
	case settingsMenu:
		lines := make([]string, 0, len(settingsEntries)+1)
		for _, entry := range settingsEntries {
			lines = append(lines, fmt.Sprintf("%s  %-17s %s", entry.binding.Help().Key, entry.label, entry.value(m)))
		}
		lines = append(lines, m.st.StatusDim.Render(fmt.Sprintf("Listen address %s  ·  Port %d  (read-only)", style.EscapeInline(m.cfg.Runtime.Bind), m.cfg.Runtime.Port)))
		return "Runtime settings", lines
	case settingsChoice:
		lines := make([]string, 0, len(s.choices)+1)
		for i, name := range s.choices {
			if name == "" {
				name = "off · keep captured signatures"
			}
			line := fmt.Sprintf("  %d  %s", i, name)
			if i == s.selected {
				line = m.st.TabActive.Render("> " + line[2:])
			}
			lines = append(lines, line)
		}
		if s.errorText != "" {
			lines = append(lines, m.st.ToastBad.Render(s.errorText))
		}
		return s.entry.choice.title, lines
	default:
		input := s.input
		input.Width = settingsInputWidth(width, input.Prompt)
		input.SetCursor(input.Position())
		input.PromptStyle = m.st.InputLabel
		input.TextStyle = m.st.InputText
		input.Cursor.Style = m.st.InputCursor
		var title, hint string
		if s.screen == settingsSecret {
			title = "Test secret · " + s.choices[s.selected]
			hint = "Secret stays in memory for this session."
		} else {
			title, hint = s.entry.label, s.entry.text.hint
		}
		info := m.st.StatusDim.Render(hint)
		if s.errorText != "" {
			info = m.st.ToastBad.Render(s.errorText)
		}
		return title, []string{input.View(), info}
	}
}

func settingsInputWidth(width int, prompt string) int {
	return max(1, width-lipgloss.Width(prompt)-1)
}

func settingsKeyHint(id, description string) key.Binding {
	b := scopedBinding(keySettings, id)
	b.SetHelp(b.Help().Key, description)
	return b
}

func (m *Model) settingsHints(hints *screenHints) {
	if m.settings == nil {
		return
	}
	if m.settings.saving != nil {
		hints.text = m.st.Status.Render("Saving settings…")
		return
	}
	var bindings []key.Binding
	switch m.settings.screen {
	case settingsMenu:
		bindings = []key.Binding{settingsCloseKey}
		if m.settingsMenuEnd() > 0 {
			bindings = append(bindings, settingsKeyHint("move", "scroll"))
		}
		for _, entry := range settingsEntries {
			bindings = append(bindings, entry.binding)
		}
	case settingsChoice:
		bindings = []key.Binding{settingsBackKey, settingsKeyHint("move", "choose"), settingsEnterKey, settingsNumberKey}
	default:
		bindings = []key.Binding{settingsEnterKey, settingsBackKey}
	}
	hints.bindings = bindings
}
