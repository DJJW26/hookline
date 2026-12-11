package ui

import (
	"errors"
	"os"
	"strings"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/fixture"
	"github.com/DJJW26/hookline/internal/replay"
	tea "github.com/charmbracelet/bubbletea"
)

// Bound both concurrent export work and the resulting terminal payload.
const maxExportBytes = 16 << 20

type exportReadyMsg struct {
	serial, generation uint64
	id, kind, text     string
	draft              []byte
	err                error
	clipboard          tea.Msg
	external           string
	mode               mode
	owner              *pendingEdit
}

func (m *Model) startExport(d delivery.Delivery, kind, target string) tea.Cmd {
	if m.exportRunning {
		return m.showToast(toastWarn, "", "an export is already preparing")
	}
	size := len(d.Body) + len(d.Path) + len(d.Query) + len(d.Method)
	for k, vs := range d.Headers {
		size += len(k)
		for _, v := range vs {
			size += len(v)
		}
	}
	if size > maxExportBytes {
		return m.showToast(toastWarn, "", "export exceeds the 16 MiB limit")
	}
	m.exportRunning = true
	m.exportSerial++
	serial, generation := m.exportSerial, m.historyGeneration
	originMode, owner := m.mode, m.pending
	external := strings.TrimSpace(os.Getenv(clipSeqEnv))
	return func() tea.Msg {
		msg := exportReadyMsg{serial: serial, generation: generation, id: d.ID, kind: kind, external: external, mode: originMode, owner: owner}
		switch kind {
		case "fixture":
			var f fixture.Fixture
			f, msg.err = fixture.FromDelivery(d)
			if msg.err == nil {
				msg.draft, msg.err = f.Encode()
			}
		case "cURL":
			msg.text, msg.err = replay.ExportCurl(target, d)
		case "JSON value":
			if d.Truncated {
				msg.err = errors.New("body was truncated — capture the complete JSON request before copying a value")
			} else {
				msg.text, msg.err = jsonPointerValue(d.Body, target)
			}
		default:
			msg.text = string(d.Body)
		}
		if len(msg.text) > maxExportBytes || len(msg.draft) > maxExportBytes {
			msg.text, msg.draft = "", nil
			msg.err = errors.New("export exceeds the 16 MiB limit")
		}
		if msg.err == nil && kind != "fixture" && external == "" {
			msg.clipboard = osc52(msg.text)
			msg.text = ""
		}
		return msg
	}
}

func (m *Model) finishExport(msg exportReadyMsg) (tea.Model, tea.Cmd) {
	if msg.serial != m.exportSerial {
		return m, nil
	}
	m.exportRunning = false
	sel := m.selection()
	if msg.generation != m.historyGeneration || sel == nil || sel.ID != msg.id || m.mode != msg.mode || msg.mode == modeDiff && m.pending != msg.owner {
		return m, nil
	}
	if msg.err != nil {
		return m, m.showToast(toastWarn, "export", msg.err.Error())
	}
	if msg.external != "" && msg.kind != "fixture" {
		m.exportRunning = true
		return m, func() tea.Msg {
			msg.clipboard = runExternalClip(msg.external, msg.text, msg.kind)()
			msg.external, msg.text = "", ""
			return msg
		}
	}
	if msg.kind == "fixture" {
		m.input = newInput("save fixture", "")
		return m, m.reviewFixture(msg.draft)
	}
	// Apply the prepared clipboard message while its operation token is valid.
	return m.Update(msg.clipboard)
}
