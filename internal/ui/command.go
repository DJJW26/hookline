package ui

import tea "github.com/charmbracelet/bubbletea"

type commandFailedMsg struct{}

// Guard command workers, including each child of a Bubble Tea batch.
// Panic values can contain captured data, so only record the event class.
func guardCommand(cmd tea.Cmd, diagnostic func(string)) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() (msg tea.Msg) {
		defer func() {
			if recover() != nil {
				if diagnostic != nil {
					diagnostic("ui_command_panicked")
				}
				msg = commandFailedMsg{}
			}
		}()
		msg = cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for i, child := range batch {
				batch[i] = guardCommand(child, diagnostic)
			}
		}
		return msg
	}
}
