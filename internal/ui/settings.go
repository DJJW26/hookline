package ui

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/DJJW26/hookline/internal/sign"
	"github.com/DJJW26/hookline/internal/style"
)

// RuntimeSettings describes the active listener and the startup theme.
// SetStatus changes only the running listener.
type RuntimeSettings struct {
	Theme     string
	AutoTheme style.Theme
	Bind      string
	Port      int
	Status    int
	SetStatus func(int) error
}

type settingsScreen int

const (
	settingsMenu settingsScreen = iota
	settingsTheme
	settingsStatus
	settingsProvider
	settingsSecret
)

type settingsModel struct {
	screen        settingsScreen
	selected      int
	menuOffset    int
	choices       []string
	originalTheme style.Theme
	input         textinput.Model
	errorText     string
}

var (
	settingsTargetKey = key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "target"))
	settingsThemeKey  = key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "theme"))
	settingsStatusKey = key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "status"))
	settingsSignerKey = key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "signer"))
	settingsMotionKey = key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "motion"))
	settingsPrevKey   = key.NewBinding(key.WithKeys("up", "k"))
	settingsNextKey   = key.NewBinding(key.WithKeys("down", "j"))
	settingsChooseKey = key.NewBinding(key.WithKeys("up", "down", "j", "k"), key.WithHelp("↑/↓", "choose"))
	settingsNumberKey = key.NewBinding(key.WithKeys("0", "1", "2", "3", "4", "5"), key.WithHelp("number", "pick"))
	settingsEnterKey  = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "apply"))
	settingsCloseKey  = key.NewBinding(key.WithKeys("esc", ","), key.WithHelp("esc", "close"))
	settingsBackKey   = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back"))
)

func (m *Model) openSettings() {
	m.settings = &settingsModel{}
	m.mode = modeSettings
}

func (m *Model) updateSettings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := m.settings
	if msg.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if msg.Type == tea.KeyEsc {
		switch s.screen {
		case settingsMenu:
			m.settings = nil
			m.mode = m.returnMode()
		case settingsTheme:
			m.applySettingsTheme(s.originalTheme)
			s.showMenu()
		case settingsSecret:
			s.input = textinput.Model{}
			s.screen = settingsProvider
			s.errorText = ""
		default:
			s.showMenu()
		}
		return m, nil
	}
	switch s.screen {
	case settingsMenu:
		switch {
		case key.Matches(msg, settingsPrevKey):
			s.menuOffset = max(0, min(s.menuOffset, m.settingsMenuEnd())-1)
		case key.Matches(msg, settingsNextKey):
			s.menuOffset = min(s.menuOffset+1, m.settingsMenuEnd())
		case key.Matches(msg, settingsCloseKey):
			m.settings = nil
			m.mode = m.returnMode()
		case key.Matches(msg, settingsTargetKey):
			m.settings = nil
			m.mode = m.returnMode()
			return m.updateNormal(msg)
		case key.Matches(msg, settingsThemeKey):
			s.screen = settingsTheme
			s.choices = append([]string{"auto"}, style.IDs()...)
			s.selected = settingIndex(s.choices, m.settingsThemeID())
			s.originalTheme = m.theme
		case key.Matches(msg, settingsStatusKey):
			if m.cfg.Runtime.SetStatus == nil {
				return m, m.showToast(toastWarn, "", "capture listener is unavailable")
			}
			s.screen = settingsStatus
			s.input = settingsInput("Status ", strconv.Itoa(m.cfg.Runtime.Status))
			s.input.CharLimit = 3
		case key.Matches(msg, settingsSignerKey):
			s.screen = settingsProvider
			s.choices = append([]string{""}, sign.Supported()...)
			s.selected = settingIndex(s.choices, m.cfg.SignProvider)
		case key.Matches(msg, settingsMotionKey):
			m.cfg.ReduceMotion = !m.cfg.ReduceMotion
		}
	case settingsTheme, settingsProvider:
		return m.updateSettingsChoice(msg)
	case settingsStatus, settingsSecret:
		if key.Matches(msg, settingsEnterKey) {
			return m.commitSettingsInput()
		}
		s.errorText = ""
		var cmd tea.Cmd
		s.input.Width = settingsInputWidth(min(m.width-2, 64), s.input.Prompt)
		s.input, cmd = s.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) updateSettingsChoice(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := m.settings
	old := s.selected
	switch {
	case key.Matches(msg, settingsPrevKey):
		s.selected = max(0, old-1)
	case key.Matches(msg, settingsNextKey):
		s.selected = min(len(s.choices)-1, old+1)
	case key.Matches(msg, settingsEnterKey):
		return m.commitSettingsChoice()
	default:
		if n, err := strconv.Atoi(msg.String()); err == nil && n >= 0 && n < len(s.choices) {
			s.selected = n
			return m.commitSettingsChoice()
		}
	}
	if s.screen == settingsTheme && s.selected != old {
		if err := m.previewSettingsTheme(s.choices[s.selected]); err != nil {
			s.errorText = err.Error()
		}
	}
	return m, nil
}

func (m *Model) commitSettingsChoice() (tea.Model, tea.Cmd) {
	s := m.settings
	choice := s.choices[s.selected]
	if s.screen == settingsTheme {
		if err := m.previewSettingsTheme(choice); err != nil {
			s.errorText = err.Error()
			return m, nil
		}
		m.cfg.Runtime.Theme = choice
		s.showMenu()
		return m, m.showToast(toastGood, "", "theme set to "+choice)
	}
	if choice == "" {
		m.cfg.SignProvider, m.cfg.SignSecret = "", ""
		m.pendingReplay = nil
		s.showMenu()
		return m, m.showToast(toastNeutral, "", "re-signing off")
	}
	s.screen = settingsSecret
	s.input = settingsInput("Test secret ", "")
	s.input.EchoMode = textinput.EchoPassword
	s.input.EchoCharacter = '*'
	s.input.CharLimit = 4096
	return m, nil
}

func (m *Model) commitSettingsInput() (tea.Model, tea.Cmd) {
	s := m.settings
	if s.screen == settingsSecret {
		secret := s.input.Value()
		if secret == "" {
			s.errorText = "Enter a test signing secret."
			return m, nil
		}
		provider := s.choices[s.selected]
		m.cfg.SignProvider, m.cfg.SignSecret = provider, secret
		m.pendingReplay = nil
		s.showMenu()
		return m, m.showToast(toastGood, "", "re-signing with "+provider)
	}
	code, err := strconv.Atoi(s.input.Value())
	if err != nil || code < 200 || code > 599 {
		s.errorText = "Enter an HTTP status from 200 to 599."
		return m, nil
	}
	if err := m.cfg.Runtime.SetStatus(code); err != nil {
		s.errorText = "Capture response update failed."
		return m, nil
	}
	m.cfg.Runtime.Status = code
	s.showMenu()
	return m, m.showToast(toastGood, "", fmt.Sprintf("capture response set to %d", code))
}

func (m *Model) settingsThemeID() string {
	if id := m.cfg.Runtime.Theme; id != "" {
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
		case settingsTheme, settingsProvider:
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
		target := "unset"
		if m.target != "" {
			target = style.EscapeInline(m.target)
		}
		provider := "off"
		if m.cfg.SignProvider != "" {
			secret := "secret missing"
			if m.cfg.SignSecret != "" {
				secret = "secret set"
			}
			provider = m.cfg.SignProvider + " · " + secret
		}
		status := "unavailable"
		if code := m.cfg.Runtime.Status; code > 0 {
			status = strings.TrimSpace(fmt.Sprintf("%d %s", code, http.StatusText(code)))
		}
		motion := "off"
		if m.cfg.ReduceMotion {
			motion = "on"
		}
		return "Runtime settings", []string{
			"t  Replay target     " + target,
			"h  Theme             " + m.settingsThemeID(),
			"s  Capture response  " + status,
			"g  Re-sign replay    " + provider,
			"m  Reduced motion    " + motion,
			m.st.StatusDim.Render(fmt.Sprintf("Listen address %s  ·  Port %d  (read-only)", style.EscapeInline(m.cfg.Runtime.Bind), m.cfg.Runtime.Port)),
		}
	case settingsTheme, settingsProvider:
		title := "Theme preview"
		if s.screen == settingsProvider {
			title = "Replay signer"
		}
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
		return title, lines
	default:
		input := s.input
		input.Width = settingsInputWidth(width, input.Prompt)
		input.SetCursor(input.Position())
		input.PromptStyle = m.st.InputLabel
		input.TextStyle = m.st.InputText
		input.Cursor.Style = m.st.InputCursor
		title, hint := "Capture response", "Applied to new requests in this session."
		if s.screen == settingsSecret {
			title = "Test secret · " + s.choices[s.selected]
			hint = "Secret stays in memory for this session."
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

func (m *Model) settingsHints() string {
	var bindings []key.Binding
	switch m.settings.screen {
	case settingsMenu:
		bindings = []key.Binding{settingsCloseKey, settingsTargetKey, settingsThemeKey, settingsStatusKey, settingsSignerKey, settingsMotionKey}
		if m.settingsMenuEnd() > 0 {
			bindings = append([]key.Binding{settingsCloseKey, binding("↑/↓", "scroll", "up", "down")}, bindings[1:]...)
		}
	case settingsTheme, settingsProvider:
		bindings = []key.Binding{settingsBackKey, settingsChooseKey, settingsEnterKey, settingsNumberKey}
	default:
		bindings = []key.Binding{settingsEnterKey, settingsBackKey}
	}
	h := help.New()
	h.Width = m.width
	h.Styles.ShortKey = m.st.StatusKey
	h.Styles.ShortDesc = m.st.Status
	return h.ShortHelpView(bindings)
}
