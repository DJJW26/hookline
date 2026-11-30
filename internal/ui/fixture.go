package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/fixture"
)

type fixtureEditedMsg struct {
	draft []byte
	err   error
}

func (m *Model) startFixtureExport(d delivery.Delivery) tea.Cmd {
	f, err := fixture.FromDelivery(d)
	if err != nil {
		return m.showToast(toastWarn, "", err.Error())
	}
	draft, err := f.Encode()
	if err != nil {
		return m.showToast(toastBad, "", err.Error())
	}
	m.input = newInput("save fixture", "")
	return reviewFixture(draft)
}

func reviewFixture(draft []byte) tea.Cmd {
	return editFile(draft, ".json", fixture.MaxFileBytes, func(edited []byte, err error) tea.Msg {
		return fixtureEditedMsg{draft: edited, err: err}
	})
}

func (m *Model) updateFixturePath(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.fixtureSaving {
		return m, nil
	}
	if msg.Type == tea.KeyCtrlE {
		return m, reviewFixture(m.fixtureDraft)
	}
	submit, cancel := m.input.Update(msg)
	if cancel {
		m.fixtureDraft = nil
		m.mode = m.returnMode()
		return m, nil
	}
	if !submit {
		return m, nil
	}
	path := strings.TrimSpace(m.input.Value())
	if path == "" {
		return m, m.showToast(toastWarn, "", "enter a new fixture file path")
	}
	m.fixtureSaving = true
	m.toast = nil
	return m, saveFixture(m.fixtureDraft, path)
}
