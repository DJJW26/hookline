package ui

import (
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/harmonica"
)

const motionFPS = 12

var positionSpring = harmonica.NewSpring(harmonica.FPS(motionFPS), 24, 1)

type motionTick struct{}

type motionState struct {
	scheduled      bool
	spinner        spinner.Model
	position       float64
	velocity       float64
	positionFrames int
}

func (m *Model) busyLabel() string {
	switch {
	case m.replayPending:
		return "Replaying"
	case m.fixtureSaving:
		return "Saving fixture"
	case m.targetSaving:
		return "Saving target"
	case m.clearing:
		return "Clearing history"
	case m.pending != nil && m.pending.calculating:
		return "Preparing diff"
	default:
		return ""
	}
}

func (m *Model) scheduleMotion() tea.Cmd {
	if m.runtime.ReduceMotion || m.motion.scheduled || m.busyLabel() == "" && m.motion.positionFrames == 0 {
		return nil
	}
	m.motion.scheduled = true
	if m.motion.spinner.ID() == 0 {
		m.motion.spinner = spinner.New(spinner.WithSpinner(spinner.Line))
	}
	return tea.Tick(time.Second/motionFPS, func(time.Time) tea.Msg { return motionTick{} })
}

func (m *Model) advanceMotion() tea.Cmd {
	m.motion.scheduled = false
	if m.runtime.ReduceMotion {
		return nil
	}
	if m.busyLabel() != "" {
		// The parent owns the clock. Advance the component without starting
		// its own recurring tick alongside the spring.
		m.motion.spinner, _ = m.motion.spinner.Update(m.motion.spinner.Tick())
	}
	if m.motion.positionFrames > 0 {
		if target, ok := m.detailProgress(); ok {
			m.motion.position, m.motion.velocity = positionSpring.Update(m.motion.position, m.motion.velocity, target)
			m.motion.positionFrames--
		} else {
			m.motion.positionFrames = 0
		}
	}
	return m.scheduleMotion()
}

func (m *Model) motionLabel() string {
	label := m.busyLabel()
	if label == "" || m.runtime.ReduceMotion || m.motion.spinner.ID() == 0 {
		return label
	}
	return m.motion.spinner.View() + " " + label
}

func (m *Model) startPositionMotion(from float64) {
	if !m.runtime.ReduceMotion {
		m.motion.position, m.motion.velocity, m.motion.positionFrames = from, 0, 3
	}
}

func (m *Model) positionMarker(progress float64) string {
	if m.motion.positionFrames > 0 && !m.runtime.ReduceMotion {
		progress = m.motion.position
	}
	const width = 7
	index := int(math.Round(min(1, max(0, progress)) * (width - 1)))
	return "[" + strings.Repeat("-", index) + "|" + strings.Repeat("-", width-index-1) + "]"
}
