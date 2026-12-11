package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/fixture"
)

type fixtureEditedMsg struct {
	draft      []byte
	err        error
	serial     uint64
	generation uint64
}

func (m *Model) startFixtureExport(d delivery.Delivery) tea.Cmd {
	return m.startExport(d, "fixture", "")
}

func (m *Model) reviewFixture(draft []byte) tea.Cmd {
	serial, generation := m.exportSerial, m.historyGeneration
	return editFile(draft, ".json", fixture.MaxFileBytes, func(edited []byte, err error) tea.Msg {
		return fixtureEditedMsg{draft: edited, err: err, serial: serial, generation: generation}
	})
}

func (m *Model) updateFixturePath(msg tea.KeyMsg, action string) (tea.Model, tea.Cmd) {
	if m.fixtureSaving {
		return m, nil
	}
	if action == "review-fixture" {
		return m, m.reviewFixture(m.fixtureDraft)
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
