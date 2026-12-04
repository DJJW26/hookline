// Package ui implements the Bubble Tea interface: one app model owning a
// list pane, a detail pane, an inline input, a help overlay and a status
// line. All colours and shapes come from internal/style; all capture,
// persistence and replay logic lives in the core packages and reaches this
// layer only as messages.
package ui

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/sign"
	"github.com/DJJW26/hookline/internal/style"
)

// CaptureEvent carries a live delivery and the outcome of saving it to history.
// HistoryGeneration advances after each successful clear.
type CaptureEvent struct {
	Delivery          delivery.Delivery
	HistoryError      error
	HistoryGeneration uint64
}

// Config wires the app to its environment. Everything here is injectable,
// which is what keeps the UI testable without a terminal or a network.
type Config struct {
	Version   string
	ListenURL string // "" when not listening (offline viewing mode)
	Events    <-chan CaptureEvent
	// OnCaptureDequeued releases the producer's queue budget as the event
	// pump reads each event. It runs on the command goroutine.
	OnCaptureDequeued func(CaptureEvent)
	Initial           []delivery.Delivery
	Target            string                    // default replay target ("" = unset)
	OnClear           func() (uint64, error)    // clears history and returns the new generation
	TargetSave        func(target string) error // persists a new replay target (wired to config.json)
	replayDo          func(context.Context, string, delivery.Delivery, ...replay.Option) (replay.Result, error)
	// SignProvider enables signature re-signing on replay (from --sign):
	// "" disables it; otherwise one of the internal/sign providers. When
	// set, SignSecret (from HOOKLINE_SIGN_SECRET) must be too — a replay
	// asked for signing but missing the secret is never sent.
	SignProvider string
	SignSecret   string
	// Dropped, when non-nil, points at the live count of deliveries the
	// capture callback dropped because the live queue reached a limit. The
	// status line shows the count whenever it is non-zero — drops are
	// surfaced, never silent.
	Dropped *atomic.Int64
	// HistoryWriteFailures counts all failed saves, even if the UI queue was full.
	HistoryWriteFailures *atomic.Int64
	Runtime              RuntimeSettings
	ReduceMotion         bool
}

// Model is the root Bubble Tea model.
type Model struct {
	cfg   Config
	st    style.Styles
	theme style.Theme

	items             []*delivery.Delivery // newest first
	list              listModel
	detail            detailModel
	help              helpModel
	unsaved           map[string]bool
	historyGeneration uint64

	// sessionBytes is the running total of body bytes held in items,
	// maintained incrementally by the delivery path and evictOld so the
	// maxSessionBytes cap is enforced without re-summing every body on
	// each capture.
	sessionBytes int
	itemBuffer   []*delivery.Delivery
	itemHead     int

	focus focus
	mode  mode

	input       inputModel
	methodCycle []string // filter cycle order for 'f'
	methodIdx   int      // 0 = no filter
	search      string

	// visibleItems caches the filtered view; recompute only when items or
	// filters change (search runs over cached haystacks, never per frame).
	visibleItems     []*delivery.Delivery
	visibleDirty     bool
	searchCache      map[string]string // delivery ID → lowercased haystack
	searchCacheBytes int

	// replayByID remembers the most recent replay outcome per delivery
	// (row badges + the response tab); bounded by replayMaxEntries.
	replayByID  map[string]replayInfo
	replayOrder []string // least to most recently replayed

	target         string
	pending        *pendingEdit
	pendingReplay  *pendingReplay
	sendingEdit    *pendingEdit
	fixtureDraft   []byte
	toast          *toast
	pendingOSC     string
	oscVersion     uint64
	settings       *settingsModel
	inlineEditor   *bodyEditor
	editorRevision uint64
	draftVisible   bool
	replayPending  bool
	replaySerial   uint64
	clearing       bool
	targetSaving   bool
	fixtureSaving  bool
	helpOffset     int
	motion         motionState
	preview        previewWork

	width, height int
}

// replayInfo is one replay outcome, kept for badges and the response tab.
type replayInfo struct {
	target string
	res    replay.Result
}

// replayMaxEntries bounds replay memory; older outcomes are dropped.
const replayMaxEntries = 64

// maxSessionBytes bounds the bodies held in memory during a session so a
// burst of multi-megabyte captures cannot grow the heap without limit.
// Older deliveries are evicted (they remain on disk in the store).
const maxSessionBytes = 256 << 20

// Bound per-delivery overhead independently of payload size.
const maxSessionItems = 2048

// searchBodyCap limits how much of a body participates in substring
// search; beyond this, matches in the visible head are what matter.
const searchBodyCap = 64 << 10
const searchCacheLimit = 32 << 20

// New constructs the app model.
func New(cfg Config, st style.Styles, theme style.Theme) *Model {
	if cfg.replayDo == nil {
		cfg.replayDo = replay.Do
	}
	items := make([]*delivery.Delivery, 0, len(cfg.Initial)+16)
	// Newest first: reverse the chronological initial load.
	var seeded int
	for i := len(cfg.Initial) - 1; i >= 0; i-- {
		d := cfg.Initial[i]
		seeded += len(d.Body)
		items = append(items, &d)
	}
	cfg.Initial = nil // the model owns the seeded items from here
	m := &Model{
		cfg:          cfg,
		st:           st,
		theme:        theme,
		items:        items,
		sessionBytes: seeded,
		list:         newListModel(),
		detail:       newDetailModel(),
		methodCycle:  []string{"", "GET", "POST", "PUT", "PATCH", "DELETE"},
		target:       cfg.Target,
		searchCache:  map[string]string{},
		replayByID:   map[string]replayInfo{},
		visibleDirty: true,
		unsaved:      map[string]bool{},
	}
	if len(items) > 0 {
		m.list.selectedID = items[0].ID // reset selection to the newest delivery
	}
	m.evictOld()
	return m
}

// sessionBytes sums the bodies currently held in items. evictOld tracks
// this total incrementally on Model.sessionBytes; the explicit sum remains
// as the reference the tests cross-check the running counter against.
func sessionBytes(items []*delivery.Delivery) int {
	var n int
	for _, d := range items {
		n += len(d.Body)
	}
	return n
}

// prependDelivery reserves space ahead of the newest-first slice so a
// burst does not copy the entire live list for every delivery.
func (m *Model) prependDelivery(d *delivery.Delivery) {
	if m.itemHead == 0 {
		if m.itemBuffer == nil {
			m.itemBuffer = make([]*delivery.Delivery, 2*maxSessionItems)
		}
		m.itemHead = maxSessionItems
		copy(m.itemBuffer[m.itemHead:], m.items)
		clear(m.itemBuffer[:m.itemHead])
	}
	m.itemHead--
	m.itemBuffer[m.itemHead] = d
	m.items = m.itemBuffer[m.itemHead : m.itemHead+len(m.items)+1]
}

// evictOld applies both session limits and removes the corresponding
// entries from the per-delivery caches. The newest delivery is kept.
func (m *Model) evictOld() {
	for len(m.items) > maxSessionItems || (m.sessionBytes > maxSessionBytes && len(m.items) > 1) {
		old := m.items[len(m.items)-1]
		m.sessionBytes -= len(old.Body)
		m.items[len(m.items)-1] = nil
		m.items = m.items[:len(m.items)-1]
		m.searchCacheBytes = max(0, m.searchCacheBytes-len(m.searchCache[old.ID]))
		delete(m.searchCache, old.ID)
		m.list.forget(old.ID)
		delete(m.detail.prettyCache, old.ID)
		m.forgetReplayOutcome(old.ID)
		delete(m.unsaved, old.ID)
	}
	m.visibleItems = nil
	m.visibleDirty = true
}

// waitForDelivery turns channel reads into messages; re-armed after every
// delivery so the pump never stalls.
func waitForDelivery(ch <-chan CaptureEvent, dequeued func(CaptureEvent)) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		d, ok := <-ch
		if !ok {
			return deliveriesDoneMsg{}
		}
		if dequeued != nil {
			dequeued(d)
		}
		batch := captureBatch{events: []CaptureEvent{d}}
		for len(batch.events) < 32 {
			select {
			case next, ok := <-ch:
				if !ok {
					batch.closed = true
					return batch
				}
				if dequeued != nil {
					dequeued(next)
				}
				batch.events = append(batch.events, next)
			default:
				return batch
			}
		}
		return batch
	}
}

// Init starts the event pump and sets the terminal window title.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{waitForDelivery(m.cfg.Events, m.cfg.OnCaptureDequeued)}
	title := "hookline"
	if m.cfg.ListenURL != "" {
		title += " — " + strings.TrimPrefix(m.cfg.ListenURL, "http://")
	}
	cmds = append(cmds, tea.SetWindowTitle(title))
	return tea.Batch(cmds...)
}

// Update reduces one message into the next state. Layout recalculations and
// every side effect are collected here, keeping View a pure renderer.
func (m *Model) Update(msg tea.Msg) (model tea.Model, cmd tea.Cmd) {
	defer func() {
		if m.hasInlineInput() {
			m.input.resize(m.width)
		}
		if preview := m.queueLargePreview(); preview != nil {
			cmd = tea.Batch(cmd, preview)
		}
		m.syncInspector()
	}()
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resizeBodyEditor()
		m.clampHelpOffset()
		m.resetRemoteReview()
		m.syncSelection(false)
		return m, nil

	case CaptureEvent:
		return m, m.ingest([]CaptureEvent{msg}, false)
	case captureBatch:
		return m, m.ingest(msg.events, msg.closed)

	case deliveriesDoneMsg:
		return m, nil

	case replayResultMsg:
		return m.applyReplayResult(msg)
	case motionTick:
		return m, m.advanceMotion()
	case previewReadyMsg:
		m.applyPreview(msg)
		return m, nil
	case targetSavedMsg:
		return m.finishTargetSave(msg)
	case historyClearedMsg:
		return m.finishClear(msg)
	case fixtureSavedMsg:
		return m.finishFixtureSave(msg)

	case editorDoneMsg:
		return m.applyEditorDone(msg)
	case diffPreparedMsg:
		if m.pending == msg.draft {
			m.pending.calculating = false
			m.pending.calculation = &msg.diff
			m.pending.reviewLines = nil
		}
		return m, nil

	case fixtureEditedMsg:
		if msg.err != nil {
			return m, m.showToast(toastBad, "fixture editor", msg.err.Error())
		}
		m.fixtureDraft = msg.draft
		m.mode = modeFixturePath
		return m, nil

	case toastExpiredMsg:
		if m.toast == msg.toast {
			m.toast = nil
		}
		return m, nil

	case clipDoneMsg:
		if msg.err != nil {
			return m, m.showToast(toastBad, "", msg.err.Error())
		}
		return m, m.showToast(toastGood, "", "copied "+msg.what)

	case oscMsg:
		// The sequence rides along in View output; the flush must wait
		// until the renderer has painted at least one frame (~60fps
		// ticker), so clear on a tick comfortably past that, not on the
		// next message.
		m.pendingOSC = string(msg)
		m.oscVersion++
		version := m.oscVersion
		return m, tea.Tick(oscFlushDelay, func(time.Time) tea.Msg { return oscFlushMsg{version} })

	case oscFlushMsg:
		if m.oscVersion == msg.version {
			m.pendingOSC = ""
		}
		return m, nil

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		before := m.list.selectedID
		isPageKey := keyPage(msg.String())
		progress, scrollable := 0.0, false
		if isPageKey && !m.cfg.ReduceMotion {
			progress, scrollable = m.detailProgress()
		}
		_, cmd := m.handleKey(msg)
		m.syncSelection(before != m.list.selectedID)
		if isPageKey && scrollable && (m.mode == modeDiff || m.mode == modeNormal && m.focus == focusDetail) {
			m.startPositionMotion(progress)
		}
		if tick := m.scheduleMotion(); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		return m, cmd
	}
	if m.mode == modeBodyEditor && m.inlineEditor != nil {
		var cmd tea.Cmd
		m.inlineEditor.field, cmd = m.inlineEditor.field.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	keys := msg.String()
	if keys == "ctrl+c" {
		return m, tea.Quit
	}
	if m.bodyHeight() == 0 {
		switch keys {
		case "q":
			return m, tea.Quit
		case "esc":
			// Allow cancellation of an overlay opened before the resize.
		default:
			return m, nil
		}
	}
	// Input modes swallow keys first.
	switch m.mode {
	case modeSearch, modeTarget:
		return m.updateInput(msg)
	case modeFixturePath:
		return m.updateFixturePath(msg)
	case modeDiff:
		return m.updateDiff(msg)
	case modeBodyEditor:
		return m.updateBodyEditor(msg)
	case modeConfirm:
		return m.updateConfirm(msg)
	case modeReplayConfirm:
		return m.updateReplayConfirm(msg)
	case modeHelp:
		return m.updateHelp(msg)
	case modeSettings:
		return m.updateSettings(msg)
	case modeDiscardDraft:
		switch msg.String() {
		case "y", "Y", "enter":
			m.pending = nil
			m.draftVisible = false
			m.mode = modeNormal
		case "n", "N", "esc":
			m.mode = m.returnMode()
		}
		return m, nil
	}
	return m.updateNormal(msg)
}

func (m *Model) updateNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if n, ok := tabNumber(msg.String()); ok {
		m.draftVisible = false
		m.mode = modeNormal
		m.focus = focusDetail
		m.detail.setTab(n - 1)
		m.motion.positionFrames = 0
		return m, nil
	}
	command := workspaceKey(msg)
	if command != "" {
		switch command {
		case "settings":
			m.openSettings()
			return m, nil
		case "draft":
			if m.pending != nil {
				m.showDraft()
			}
			return m, nil
		case "discard":
			if m.pending != nil {
				m.mode = modeDiscardDraft
			}
			return m, nil
		}
	}
	// Pane-scoped navigation first.
	if m.focus == focusDetail {
		switch msg.String() {
		case "tab", "shift+tab":
			m.focus = focusList
			return m, nil
		case "h", "left":
			m.detail.nextTab(-1)
			m.motion.positionFrames = 0
			return m, nil
		case "l", "right":
			m.detail.nextTab(1)
			m.motion.positionFrames = 0
			return m, nil
		case "j", "down":
			m.detail.scroll++
			return m, nil
		case "k", "up":
			if m.detail.scroll > 0 {
				m.detail.scroll--
			}
			return m, nil
		case "pgdown", "ctrl+d":
			m.detail.scroll += max(1, m.detailContentH())
			return m, nil
		case "pgup", "ctrl+u":
			m.detail.scroll -= max(1, m.detailContentH())
			if m.detail.scroll < 0 {
				m.detail.scroll = 0
			}
			return m, nil
		case "esc":
			m.focus = focusList
			return m, nil
		}
	}

	switch command {
	case "abort":
		return m, tea.Quit
	case "quit":
		return m, tea.Quit
	case "help":
		m.helpOffset = 0
		m.mode = modeHelp
		return m, nil
	case "focus":
		m.focus = focusDetail
		if msg.String() == "shift+tab" {
			m.focus = focusList
		}
		return m, nil
	}

	// List-focused actions.
	switch msg.String() {
	case "j", "down":
		m.list.move(m.visible(), 1, m.listContentH())
	case "k", "up":
		m.list.move(m.visible(), -1, m.listContentH())
	case "pgdown", "ctrl+d":
		m.list.move(m.visible(), max(1, m.listContentH()), m.listContentH())
	case "pgup", "ctrl+u":
		m.list.move(m.visible(), -max(1, m.listContentH()), m.listContentH())
	case "g":
		m.list.jumpTo(m.visible(), false, m.listContentH())
	case "G":
		m.list.jumpTo(m.visible(), true, m.listContentH())
	case "n":
		m.jumpUnread()
	case "enter":
		if len(m.visible()) > 0 {
			m.focus = focusDetail
		}
	case "r":
		if sel := m.selection(); sel != nil {
			return m, m.replaySelected(*sel)
		}
	case "R":
		if len(m.items) > 0 {
			return m, m.replaySelected(*m.items[0])
		}
	case "e", "E":
		if sel := m.selection(); sel != nil {
			if m.pending != nil || m.sendingEdit != nil {
				return m, m.showToast(toastWarn, "", "d opens the current draft · D discards it")
			}
			if msg.String() == "E" {
				return m, m.openEditor(*sel)
			}
			return m, m.openInlineEditor(*sel)
		}
	case "c":
		if sel := m.selection(); sel != nil {
			return m, m.copyCurl(*sel)
		}
	case "w":
		if sel := m.selection(); sel != nil {
			return m, m.startFixtureExport(*sel)
		}
	case "y":
		if sel := m.selection(); sel != nil {
			return m, copyText(string(sel.Body), "body")
		}
	case "t":
		m.mode = modeTarget
		m.input = newInput("target", m.target)
		return m, nil
	case "/":
		m.mode = modeSearch
		m.input = newInput("find", m.search)
		return m, nil
	case "f":
		m.methodIdx = (m.methodIdx + 1) % len(m.methodCycle)
		m.visibleDirty = true
	case "x":
		if len(m.items) > 0 {
			m.mode = modeConfirm
		}
	case "esc":
		m.methodIdx = 0
		m.search = ""
		m.visibleDirty = true
	}
	return m, nil
}

func (m *Model) updateInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.mode == modeTarget && m.targetSaving {
		return m, nil
	}
	submit, cancel := m.input.Update(msg)
	if cancel {
		// Esc in the find prompt also clears the filter, as the on-screen
		// hint promises.
		if m.mode == modeSearch {
			m.search = ""
			m.visibleDirty = true
		}
		m.input = newInput(m.input.label, "") // never leak prompt text
		m.mode = m.returnMode()
		return m, nil
	}
	if !submit {
		if m.mode == modeSearch {
			m.search = m.input.Value() // live filtering while typing
			m.visibleDirty = true
		}
		return m, nil
	}
	// Enter submitted the prompt.
	if m.mode == modeTarget {
		target := normalizeTarget(strings.TrimSpace(m.input.Value()))
		if err := replay.ValidateTarget(target); err != nil {
			return m, m.showToast(toastBad, "", err.Error())
		}
		return m.submitTarget(target)
	}
	m.mode = m.returnMode()
	return m, nil
}

// normalizeTarget adds the http:// scheme when the user omitted it, so
// "localhost:3000" works instead of failing at replay time.
func normalizeTarget(t string) string {
	if t != "" && !strings.Contains(t, "://") {
		return "http://" + t
	}
	return t
}

func (m *Model) updateDiff(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.pending
	if p == nil {
		m.mode = modeNormal
		return m, nil
	}
	switch msg.String() {
	case "s", "enter", "Y":
		if p.calculating {
			return m, m.showToast(toastWarn, "", "diff is still preparing")
		}
		w, _ := m.diffSize()
		if w < 3 || m.diffContentH() < 1 {
			return m, m.showToast(toastWarn, "", "resize the terminal to review the edit")
		}
		if _, reviewable := p.review(m.st, w-2); !reviewable {
			return m, m.showToast(toastWarn, "", "diff too large to review — replay unavailable")
		}
		if msg.String() == "Y" && m.target != "" && !isLocalTarget(replay.RequestURL(m.target, p.next)) &&
			m.draftDestinationFits(w-2) {
			if err := m.validateReplay(p.next); err != "" {
				return m, m.showToast(toastWarn, "", err)
			}
			m.pending, m.draftVisible, m.mode = nil, false, modeNormal
			return m, m.sendReplay(p.next, m.target, p)
		}
		if msg.String() != "Y" || m.target != "" && !isLocalTarget(replay.RequestURL(m.target, p.next)) {
			return m, m.prepareReplay(p.next, p)
		}
	case "r", "R":
		return m, m.showToast(toastWarn, "", "press s to send the edited draft")
	case "e":
		return m, m.openInlineEditor(p.next)
	case "E":
		return m, m.openEditor(p.next)
	case "j", "down":
		p.scroll++
	case "k", "up":
		p.scroll = max(0, p.scroll-1)
	case "pgdown", "ctrl+d":
		p.scroll += max(1, m.diffContentH())
	case "pgup", "ctrl+u":
		p.scroll = max(0, p.scroll-max(1, m.diffContentH()))
	case "t", ",", "?", "D":
		return m.updateNormal(msg)
	case "esc", "tab", "shift+tab", "h", "l", "1", "2", "3", "4":
		m.draftVisible = false
		m.mode = modeNormal
		if msg.String() != "esc" {
			return m.updateNormal(msg)
		}
	default:
		return m.updateNormal(msg)
	}
	return m, nil
}

func (m *Model) updateReplayConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.pendingReplay
	if p == nil {
		m.mode = modeNormal
		return m, nil
	}
	if p.target != m.target || p.provider != m.cfg.SignProvider || p.secret != m.cfg.SignSecret {
		m.cancelReplay(p)
		return m, nil
	}
	switch msg.String() {
	case "Y":
		if _, fits := m.replayConfirmLines(p); fits {
			m.pendingReplay = nil
			m.mode = modeNormal
			if p.edit != nil {
				m.pending, m.draftVisible = nil, false
			}
			return m, m.sendReplay(p.delivery, p.target, p.edit)
		}
	case "n", "N", "esc":
		m.cancelReplay(p)
	case "q", "ctrl+c":
		m.cancelReplay(p)
		return m, tea.Quit
	case "t", ",":
		m.cancelReplay(p)
		return m.updateNormal(msg)
	case "down", "j":
		m.scrollRemote(1)
	case "up", "k":
		m.scrollRemote(-1)
	case "pgdown", "ctrl+d":
		m.scrollRemote(max(1, m.bodyHeight()-1))
	case "pgup", "ctrl+u":
		m.scrollRemote(-max(1, m.bodyHeight()-1))
	}
	return m, nil
}

func (m *Model) cancelReplay(p *pendingReplay) {
	m.pendingReplay = nil
	if p.edit != nil {
		m.pending = p.edit
		m.draftVisible = true
	}
	m.mode = m.returnMode()
}

func (m *Model) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		m.mode = m.returnMode()
		if m.clearing {
			return m, nil
		}
		m.clearing = true
		clearHistory := m.cfg.OnClear
		if clearHistory == nil {
			return m.finishClear(historyClearedMsg{generation: m.historyGeneration})
		}
		return m, func() tea.Msg {
			gen, err := clearHistory()
			return historyClearedMsg{generation: gen, err: err}
		}
	case "n", "N", "esc":
		m.mode = m.returnMode()
	}
	return m, nil
}

func (m *Model) updateHelp(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "?", "q", "esc":
		m.mode = m.returnMode()
	case "up", "k":
		m.helpOffset = max(0, m.helpOffset-1)
	case "down", "j":
		m.helpOffset++
	case "pgup":
		m.helpOffset = max(0, m.helpOffset-max(1, m.bodyHeight()-4))
	case "pgdown":
		m.helpOffset += max(1, m.bodyHeight()-4)
	}
	m.clampHelpOffset()
	return m, nil
}

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	layout := m.workspace()
	if layout.bodyH == 0 {
		return m, nil
	}
	if m.mode == modeBodyEditor && m.inlineEditor != nil {
		// The full-width editor has a top border, a title, and a bottom border.
		text := paneRect{x: 1, y: layout.bodyY + 2, w: m.width - 2, h: layout.bodyH - 3}
		if text.contains(msg.X, msg.Y) {
			return m, m.inlineEditor.scroll(msg.Button)
		}
		return m, nil
	}
	// Overlays capture the screen; clicks and wheels there must not move
	// the hidden list behind them.
	if m.mode == modeReplayConfirm {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.scrollRemote(-3)
		case tea.MouseButtonWheelDown:
			m.scrollRemote(3)
		}
		return m, nil
	}
	if m.mode == modeDiff && m.pending != nil && layout.detail.contains(msg.X, msg.Y) {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.pending.scroll = max(0, m.pending.scroll-1)
		case tea.MouseButtonWheelDown:
			m.pending.scroll++
		}
	}
	if m.mode != modeNormal {
		return m, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		up := msg.Button == tea.MouseButtonWheelUp
		if layout.detail.contains(msg.X, msg.Y) {
			if up && m.detail.scroll > 0 {
				m.detail.scroll--
			} else if !up {
				m.detail.scroll++
			}
		} else if layout.list.contains(msg.X, msg.Y) {
			before := m.list.selectedID
			m.list.wheel(m.visible(), up, m.listContentH())
			if m.list.selectedID != before {
				m.syncSelection(true)
			}
		}
	case tea.MouseButtonLeft:
		if idx, ok := m.listRowAt(msg.X, msg.Y); ok {
			vis := m.visible()
			if idx >= 0 && idx < len(vis) {
				m.list.selectedID = vis[idx].ID
				m.focus = focusList
				m.syncSelection(true)
			}
		} else if layout.detail.contains(msg.X, msg.Y) {
			m.focus = focusDetail
		}
	}
	return m, nil
}

// listRowAt maps a click at (x, y) to a visible row index, accounting for
// the header line, the panel border, the title row, and the pane the
// click actually landed in. Row content spans screen lines [3, 3+contentH).
func (m *Model) listRowAt(x, y int) (int, bool) {
	topOffset := m.listFirstY()
	list := m.workspace().list
	if list.h <= 0 || x < list.x || x >= list.x+list.w {
		return 0, false
	}
	if y < topOffset || y >= topOffset+m.listContentH() {
		return 0, false
	}
	return m.list.offset + (y - topOffset), true
}

func (m *Model) applyReplayResult(msg replayResultMsg) (tea.Model, tea.Cmd) {
	if msg.job != 0 {
		if msg.job != m.replaySerial {
			return m, nil
		}
		m.replayPending = false
		if msg.generation != m.historyGeneration {
			m.sendingEdit = nil
			return m, nil
		}
	}
	subject := msg.d.Method + " " + msg.d.URL()
	if msg.edit != nil {
		m.sendingEdit = nil
		if msg.err != nil {
			m.pending = msg.edit
			if m.mode == modeNormal {
				m.showDraft()
			}
		}
	}
	if msg.err != nil {
		return m, m.showToast(toastBad, subject, msg.err.Error())
	}
	// Remember the outcome: it becomes the row badge and the response tab.
	m.rememberReplayOutcome(msg.d.ID, replayInfo{target: msg.target, res: msg.res})
	m.detail.cacheKey = "" // response tab content changed

	kind := toastGood
	switch {
	case msg.res.StatusCode >= 400:
		kind = toastBad
	case msg.res.StatusCode >= 300:
		kind = toastWarn
	}
	text := fmt.Sprintf("%d in %s — response tab for body", msg.res.StatusCode, msg.res.Duration.Round(time.Millisecond))
	if msg.resigned != "" {
		// The send completed (any status class): the request went out
		// freshly signed, which is what the toast should say.
		text += fmt.Sprintf(" · re-signed (%s)", msg.resigned)
	}
	return m, m.showToast(kind, subject, text)
}

func (m *Model) rememberReplayOutcome(id string, outcome replayInfo) {
	if _, exists := m.replayByID[id]; exists {
		m.forgetReplayOutcome(id)
	} else if len(m.replayOrder) == replayMaxEntries {
		m.forgetReplayOutcome(m.replayOrder[0])
	}
	m.replayByID[id] = outcome
	m.replayOrder = append(m.replayOrder, id)
}

func (m *Model) forgetReplayOutcome(id string) {
	if _, exists := m.replayByID[id]; !exists {
		return
	}
	delete(m.replayByID, id)
	if pos := slices.Index(m.replayOrder, id); pos >= 0 {
		m.replayOrder = slices.Delete(m.replayOrder, pos, pos+1)
	}
}

func (m *Model) applyEditorDone(msg editorDoneMsg) (tea.Model, tea.Cmd) {
	if msg.revision != m.editorRevision {
		return m, nil
	}
	if msg.err != nil {
		return m, m.showToast(toastBad, "", "editor: "+msg.err.Error())
	}
	if bytes.Equal(msg.body, msg.d.Body) {
		return m, m.showToast(toastNeutral, "", "no changes")
	}
	original := msg.d
	if draft := m.pending; draft != nil && draft.orig.ID == msg.d.ID {
		original = draft.orig
		if bytes.Equal(msg.body, original.Body) {
			m.pending, m.pendingReplay = nil, nil
			m.draftVisible, m.mode = false, modeNormal
			return m, m.showToast(toastNeutral, "", "body matches the captured webhook")
		}
	}
	next := original // keep the original ID so its row shows the replay response
	next.Body = msg.body
	m.pendingReplay = nil
	m.pending = &pendingEdit{orig: original, next: next}
	m.showDraft()
	oldLines, newLines := bytes.Count(original.Body, []byte{'\n'})+1, bytes.Count(msg.body, []byte{'\n'})+1
	if oldLines <= maxDiffLines && newLines <= maxDiffLines && len(original.Body)+len(msg.body) <= maxDiffBytes &&
		(oldLines*newLines > 16_384 || len(original.Body)+len(msg.body) > 64<<10) {
		draft := m.pending
		draft.calculating = true
		m.toast = nil
		return m, tea.Batch(func() tea.Msg {
			return diffPreparedMsg{draft: draft, diff: calculateDiff(original.Body, msg.body)}
		}, m.scheduleMotion())
	}
	return m, nil
}

func (m *Model) replaySelected(d delivery.Delivery) tea.Cmd {
	return m.prepareReplay(d, nil)
}

// prepareReplay checks the request and prompts before sending to a remote host.
func (m *Model) prepareReplay(d delivery.Delivery, edit *pendingEdit) tea.Cmd {
	if err := m.validateReplay(d); err != "" {
		return m.showToast(toastWarn, "", err)
	}
	if !isLocalTarget(replay.RequestURL(m.target, d)) {
		m.pendingReplay = &pendingReplay{delivery: d, target: m.target, edit: edit,
			provider: m.cfg.SignProvider, secret: m.cfg.SignSecret}
		m.mode = modeReplayConfirm
		m.toast = nil
		m.resetRemoteReview()
		return nil
	}
	if edit != nil {
		m.pending, m.draftVisible, m.mode = nil, false, modeNormal
	}
	return m.sendReplay(d, m.target, edit)
}

func (m *Model) validateReplay(d delivery.Delivery) string {
	if m.replayPending {
		return "a replay is already in flight"
	}
	if d.Truncated {
		return replay.ErrTruncatedBody.Error()
	}
	if m.target == "" {
		return "no replay target — press t to set one"
	}
	if err := replay.ValidateTarget(m.target); err != nil {
		return err.Error()
	}
	if m.cfg.SignProvider != "" && m.cfg.SignSecret == "" {
		return "--sign " + m.cfg.SignProvider + " is set but HOOKLINE_SIGN_SECRET is empty — replay not sent"
	}
	return ""
}

func (m *Model) sendReplay(d delivery.Delivery, target string, edit *pendingEdit) tea.Cmd {
	m.replaySerial++
	m.replayPending = true
	m.toast = nil
	job, generation := m.replaySerial, m.historyGeneration
	if edit != nil {
		m.sendingEdit = edit
	}
	provider, secret := m.cfg.SignProvider, m.cfg.SignSecret
	do := m.cfg.replayDo
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var opts []replay.Option
		if provider != "" {
			opts = append(opts, replay.WithSigning(sign.Params{
				Provider: provider,
				Secret:   secret,
				Time:     time.Now(),
			}))
		}
		res, err := do(ctx, target, d, opts...)
		return replayResultMsg{d: d, target: target, res: res, err: err, resigned: provider, edit: edit, job: job, generation: generation}
	}
}

// isLocalTarget reports whether the target points at this machine.
func isLocalTarget(target string) bool {
	u, err := url.Parse(target)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (m *Model) copyCurl(d delivery.Delivery) tea.Cmd {
	if d.Truncated {
		return m.showToast(toastWarn, "", "body was truncated — capture the complete request before exporting cURL")
	}
	base := m.cfg.ListenURL
	if m.target != "" {
		base = m.target
	}
	if err := replay.ValidateTarget(base); err != nil {
		return m.showToast(toastBad, "", err.Error())
	}
	cmdText := replay.ToCurl(base, d)
	if notice, blocked := strings.CutPrefix(cmdText, "# "); blocked {
		return m.showToast(toastWarn, "", notice)
	}
	return copyText(cmdText, "cURL")
}

func (m *Model) showToast(kind toastKind, subject, text string) tea.Cmd {
	message := &toast{kind: kind, subject: subject, text: text}
	m.toast = message
	return tea.Tick(toastTTL, func(time.Time) tea.Msg { return toastExpiredMsg{toast: message} })
}

// visible returns the filtered deliveries, newest first. The result is
// cached and recomputed only when items or filters change — search runs
// over per-delivery haystacks built once (and body-capped), never by
// lowercasing whole bodies every frame.
func (m *Model) visible() []*delivery.Delivery {
	if !m.visibleDirty {
		return m.visibleItems
	}
	method := ""
	if m.methodIdx > 0 && m.methodIdx < len(m.methodCycle) {
		method = m.methodCycle[m.methodIdx]
	}
	needle := strings.ToLower(m.search)
	if method == "" && needle == "" {
		m.visibleItems = m.items
		m.visibleDirty = false
		return m.visibleItems
	}
	out := make([]*delivery.Delivery, 0, len(m.items))
	for _, d := range m.items {
		if method != "" && !strings.EqualFold(d.Method, method) {
			continue
		}
		if needle != "" && !strings.Contains(m.haystack(d), needle) {
			continue
		}
		out = append(out, d)
	}
	m.visibleItems = out
	m.visibleDirty = false
	return m.visibleItems
}

// haystack builds (once per delivery) the lowercase text searched by "/":
// method, URL, headers and the first searchBodyCap bytes of body — finding
// "the delivery with the weird X-Shopify-Hmac header" is a real workflow.
func (m *Model) haystack(d *delivery.Delivery) string {
	if h, ok := m.searchCache[d.ID]; ok {
		return h
	}
	var hb strings.Builder
	const headerSearchCap = 16 << 10
	for k, vs := range d.Headers {
		if hb.Len() >= headerSearchCap {
			break
		}
		hb.WriteString(k[:min(len(k), headerSearchCap-hb.Len())])
		for _, v := range vs {
			if hb.Len() >= headerSearchCap {
				break
			}
			hb.WriteByte(' ')
			hb.WriteString(v[:min(len(v), headerSearchCap-hb.Len())])
		}
		if hb.Len() < headerSearchCap {
			hb.WriteByte(' ')
		}
	}
	body := d.Body
	if len(body) > searchBodyCap {
		body = body[:searchBodyCap]
	}
	h := strings.ToLower(d.Method + " " + d.URL() + " " + hb.String() + " " + string(body))
	if len(h) <= searchCacheLimit-m.searchCacheBytes {
		m.searchCache[d.ID] = h
		m.searchCacheBytes += len(h)
	}
	return h
}

// jumpUnread selects the next delivery marked unread, wrapping past the
// end — the "what did I miss" key after a burst.
func (m *Model) jumpUnread() {
	vis := m.visible()
	if len(vis) == 0 {
		return
	}
	cur := m.list.selectedIndex(vis)
	for step := 1; step <= len(vis); step++ {
		idx := (cur + step) % len(vis)
		if m.list.unread[vis[idx].ID] {
			m.list.selectedID = vis[idx].ID
			delete(m.list.unread, vis[idx].ID)
			m.list.scrollTo(idx, len(vis), m.listContentH())
			return
		}
	}
}

// filterLabel describes the active filter for the list note.
func (m *Model) filterLabel() string {
	var parts []string
	if m.methodIdx > 0 && m.methodIdx < len(m.methodCycle) {
		parts = append(parts, m.methodCycle[m.methodIdx])
	}
	if m.search != "" {
		parts = append(parts, "/"+m.search)
	}
	return strings.Join(parts, " · ")
}

func (m *Model) selection() *delivery.Delivery {
	return selectedDelivery(m.visible(), &m.list)
}

func tabNumber(s string) (int, bool) {
	if len(s) == 1 && s[0] >= '1' && s[0] <= '4' {
		return int(s[0] - '0'), true
	}
	return 0, false
}
