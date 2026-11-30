package ui

import (
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/sign"
	"github.com/DJJW26/hookline/internal/style"
)

func TestThemeSwitchPaintsWholeFrame(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
	d := testDelivery("POST", "/payments", `{"status":"accepted"}`)
	m := newTestApp(t, []delivery.Delivery{d})
	for _, name := range []string{"light", "dark", "mono"} {
		theme, err := style.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		m.applySettingsTheme(theme)
		rows := strings.Split(m.View(), "\n")
		for i, row := range rows {
			if name == "mono" {
				if strings.Contains(row, "\x1b[48;") {
					t.Fatalf("mono row %d contains a color background", i)
				}
				continue
			}
			prefix, _, _ := strings.Cut(m.st.Canvas.Render("x"), "x")
			if !strings.Contains(prefix, "\x1b[48;") && !strings.Contains(prefix, ";48;") {
				t.Fatalf("%s canvas is missing a background", name)
			}
			if lipgloss.Width(row) != m.width || !strings.HasPrefix(row, prefix) {
				t.Fatalf("%s row %d does not paint the full canvas", name, i)
			}
		}
		if name != "mono" {
			token := m.st.Method("POST").Render("POST")
			canvas := m.st.FillCanvas(token+" gap", 20)
			prefix, _, _ := strings.Cut(m.st.Canvas.Render("x"), "x")
			if !strings.Contains(canvas, token+prefix+" gap") {
				t.Fatalf("%s canvas was reset by a styled token", name)
			}
		}
	}
}

func TestSettingsStatusRequiresFinalResponse(t *testing.T) {
	m := newTestApp(t, nil)
	var updated int
	m.cfg.Runtime.Status = 200
	m.cfg.Runtime.SetStatus = func(code int) error { updated = code; return nil }
	m.openSettings()
	sendKey(t, m, "s")
	m.settings.input.SetValue("103")
	sendKey(t, m, "enter")
	if updated != 0 || m.cfg.Runtime.Status != 200 || m.settings.errorText == "" {
		t.Fatalf("interim response was applied: %d", updated)
	}
	m.settings.input.SetValue("204")
	sendKey(t, m, "enter")
	if updated != 204 || m.cfg.Runtime.Status != 204 || m.settings.screen != settingsMenu {
		t.Fatalf("valid response was not applied: %d", updated)
	}
	if !strings.Contains(m.settingsView(80, 12), "204 No Content") {
		t.Fatal("settings did not show the active HTTP response status")
	}
}

func TestSettingsMasksSecretAndUpdatesSigningTogether(t *testing.T) {
	m := newTestApp(t, nil)
	m.cfg.SignProvider = "github"
	m.cfg.SignSecret = "original-test-secret"
	pending := &pendingReplay{}
	m.pendingReplay = pending
	m.openSettings()
	sendKey(t, m, "g")
	cashfree := 1 + settingIndex(sign.Supported(), "cashfree")
	sendKey(t, m, strconv.Itoa(cashfree))
	if m.settings.screen != settingsSecret || m.settings.input.Value() != "" || m.pendingReplay != pending {
		t.Fatal("provider choice reused the original secret or applied before approval")
	}
	secret := "different-test-secret"
	m.updateSettings(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(secret), Paste: true})
	screen := m.settingsView(80, 10)
	if strings.Contains(screen, secret) || strings.Contains(screen, m.cfg.SignSecret) || !strings.Contains(screen, "***") {
		t.Fatal("secret was not masked")
	}
	sendKey(t, m, "enter")
	if m.cfg.SignProvider != "cashfree" || m.cfg.SignSecret != secret || m.pendingReplay != nil ||
		m.settings.input.Value() != "" || !strings.Contains(m.settingsView(80, 10), "secret set") {
		t.Fatal("signing did not commit atomically or retained the input")
	}
	sendKey(t, m, "g")
	sendKey(t, m, "0")
	if m.cfg.SignProvider != "" || m.cfg.SignSecret != "" {
		t.Fatal("disabling signing kept the secret")
	}
}

func TestSettingsThemePreviewRestoresWithoutRecreatingWorkspace(t *testing.T) {
	m := newTestApp(t, nil)
	dark, err := style.Lookup("dark")
	if err != nil {
		t.Fatal(err)
	}
	m.cfg.Runtime.Theme = "dark"
	m.applySettingsTheme(dark)
	m.detail.scroll = 17
	m.list.selectedID = "selected"
	m.openSettings()
	sendKey(t, m, "h")
	m.updateSettings(tea.KeyMsg{Type: tea.KeyDown})
	if m.theme.ID != "light" || m.cfg.Runtime.Theme != "dark" {
		t.Fatal("theme selection did not preview")
	}
	sendKey(t, m, "esc")
	if m.theme.ID != "dark" || m.list.selectedID != "selected" || m.detail.scroll != 17 {
		t.Fatal("canceling the preview lost the prior workspace")
	}
}

func TestSettingsMenuScrollsInCompactWorkspace(t *testing.T) {
	m := newTestApp(t, nil)
	m.cfg.Runtime.Bind = "127.0.0.1"
	m.cfg.Runtime.Port = 4040
	m.Update(tea.WindowSizeMsg{Width: 46, Height: 9})
	sendKey(t, m, ",")
	if view := m.View(); !strings.Contains(view, "Replay target") || strings.Contains(view, "Listen address") {
		t.Fatalf("unexpected settings at start of compact view:\n%s", view)
	}
	for range 10 {
		sendKey(t, m, "j")
	}
	view := m.View()
	if !strings.Contains(view, "Listen address") || !strings.Contains(view, "Reduced motion") {
		t.Fatalf("settings scrolling did not reach the final rows:\n%s", view)
	}
	before := m.cfg.ReduceMotion
	sendKey(t, m, "m")
	if m.cfg.ReduceMotion == before {
		t.Fatal("settings shortcut should remain active at a nonzero scroll offset")
	}
}
