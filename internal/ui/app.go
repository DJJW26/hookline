// Package ui implements the Bubble Tea interface: one app model owning a
// list pane, a detail pane, an inline input, a help overlay and a status
// line. All colours and shapes come from internal/style; all capture,
// persistence and replay logic lives in the core packages and reaches this
// layer only as messages.
package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/capture"
	"github.com/DJJW26/hookline/internal/config"
	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/sign"
	"github.com/DJJW26/hookline/internal/style"
)

// CaptureEvent carries a live delivery and the outcome of saving it to history.
// HistoryGeneration advances after each successful clear.
type CaptureEvent = capture.Event

// Config wires the app to its environment. Everything here is injectable,
// which is what keeps the UI testable without a terminal or a network.
type Config struct {
	Version            string
	ListenURL          string // "" when not listening (offline viewing mode)
	ListenerErrors     <-chan error
	ListenerLogEntries *atomic.Int64
	StartupWarning     string
	Diagnostic         func(string)
	OlderHistory       HistoryPage
	Events             <-chan CaptureEvent
	// OnCaptureDequeued releases the producer's queue budget as the event
	// pump reads each event. It runs on the command goroutine.
	OnCaptureDequeued     func(CaptureEvent)
	Initial               []delivery.Delivery
	InitialReplayAttempts []delivery.ReplayAttempt
	Target                string                    // default replay target ("" = unset)
	OnClear               func() (uint64, error)    // clears history and returns the new generation
	TargetSave            func(target string) error // persists a new replay target (wired to config.json)
	SaveSettings          func(config.Preferences) error
	SetStatus             func(int) error // applies a response status when no persistence hook is provided
	Replay                func(context.Context, uint64, replay.Job) replay.Outcome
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
	cfg     Config
	st      style.Styles
	theme   style.Theme
	runtime settingsValues

	items             []*delivery.Delivery // newest first
	list              listModel
	detail            detailModel
	help              helpModel
	unsaved           map[string]bool
	historyGeneration uint64
	listenerFailed    bool
	historyLoading    bool

	// sessionBytes is the running total of body bytes held in items,
	// maintained incrementally by the delivery path and evictOld so the
	// maxSessionBytes cap is enforced without re-summing every body on
	// each capture.
	sessionBytes int
	itemBuffer   []*delivery.Delivery
	itemHead     int

	focus focus
	mode  mode

	input         inputModel
	jsonPointerID string
	methodCycle   []string // stable active filter choices; refreshed when picking
	methodIdx     int      // 0 = no filter
	methodPicker  *methodPicker
	search        string

	// visibleItems caches the filtered view; recompute only when items or
	// filters change (search runs over cached haystacks, never per frame).
	visibleItems     []*delivery.Delivery
	visibleDirty     bool
	searchCache      map[string]string // delivery ID → lowercased haystack
	searchCacheBytes int

	// replayByID remembers the most recent replay outcome per delivery
	// (row badges + the response tab); bounded by replayMaxEntries.
	replayByID     map[string]replayInfo
	replayAttempts map[string][]delivery.ReplayAttempt
	replayOrder    []string // least to most recently replayed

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
	replayCancel   context.CancelFunc
	batchReplay    *replayBatch
	clearing       bool
	targetSaving   bool
	fixtureSaving  bool
	motion         motionState
	preview        previewWork
	diffRunning    bool
	exportRunning  bool
	exportSerial   uint64

	width, height int
}

// replayInfo is one replay outcome, kept for badges and the response tab.
type replayInfo struct {
	target       string
	res          replay.Result
	attempts     []delivery.ReplayAttempt
	batchFailure string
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
	items := make([]*delivery.Delivery, 0, len(cfg.Initial)+16)
	// Newest first: reverse the chronological initial load.
	var seeded int
	for i := len(cfg.Initial) - 1; i >= 0; i-- {
		d := cfg.Initial[i]
		seeded += len(d.Body)
		items = append(items, &d)
	}
	cfg.Initial = nil // the model owns the seeded items from here
	runtime := settingsValues{
		Theme: cfg.Runtime.Theme, Status: cfg.Runtime.Status,
		SignProvider: cfg.SignProvider, SignSecret: cfg.SignSecret, ReduceMotion: cfg.ReduceMotion,
	}
	cfg.SignSecret = ""
	m := &Model{
		cfg:            cfg,
		runtime:        runtime,
		st:             st,
		theme:          theme,
		items:          items,
		sessionBytes:   seeded,
		list:           newListModel(),
		detail:         newDetailModel(),
		methodCycle:    []string{"", "GET", "POST", "PUT", "PATCH", "DELETE"},
		target:         cfg.Target,
		searchCache:    map[string]string{},
		replayByID:     map[string]replayInfo{},
		replayAttempts: map[string][]delivery.ReplayAttempt{},
		visibleDirty:   true,
		unsaved:        map[string]bool{},
	}
	for _, attempt := range cfg.InitialReplayAttempts {
		m.rememberReplayAttempt(attempt, false)
	}
	m.cfg.InitialReplayAttempts = nil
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
	if failures := m.cfg.ListenerErrors; failures != nil {
		cmds = append(cmds, func() tea.Msg {
			return listenerStoppedMsg{err: <-failures}
		})
	}
	title := "hookline"
	if m.cfg.ListenURL != "" {
		title += " — " + strings.TrimPrefix(m.cfg.ListenURL, "http://")
	}
	cmds = append(cmds, tea.SetWindowTitle(title))
	return guardCommand(tea.Batch(cmds...), m.cfg.Diagnostic)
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
		if diff := m.queueLargeDiff(); diff != nil {
			cmd = tea.Batch(cmd, diff)
		}
		m.syncInspector()
		cmd = guardCommand(cmd, m.cfg.Diagnostic)
	}()
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if resize := m.activeScreen().resize; resize != nil {
			resize(m)
		}
		m.syncSelection(false)
		return m, nil

	case CaptureEvent:
		return m, m.ingest([]CaptureEvent{msg}, false)
	case captureBatch:
		return m, m.ingest(msg.events, msg.closed)

	case deliveriesDoneMsg:
		return m, nil
	case commandFailedMsg:
		return m, m.showToast(toastBad, "", "background operation failed")

	case listenerStoppedMsg:
		if msg.err == nil {
			return m, nil
		}
		m.listenerFailed = true
		return m, m.showToast(toastBad, "listener stopped", msg.err.Error())

	case replayResultMsg:
		return m.applyReplayResult(msg)
	case batchReplayResultMsg:
		return m, m.applyBatchReplayResult(msg)
	case motionTick:
		return m, m.advanceMotion()
	case diffRenderedMsg:
		m.applyRenderedDiff(msg)
		return m, nil
	case exportReadyMsg:
		return m.finishExport(msg)
	case previewReadyMsg:
		m.applyPreview(msg)
		return m, nil
	case targetSavedMsg:
		return m.finishTargetSave(msg)
	case settingsSavedMsg:
		return m, m.finishSettingsSave(msg)
	case historyClearedMsg:
		return m.finishClear(msg)
	case olderHistoryMsg:
		return m.finishOlderHistory(msg)
	case fixtureSavedMsg:
		return m.finishFixtureSave(msg)

	case editorDoneMsg:
		return m.applyEditorDone(msg)

	case fixtureEditedMsg:
		if msg.serial != m.exportSerial || msg.generation != m.historyGeneration {
			return m, nil
		}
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
		shortcut := matchKey(m.keyScope(), msg.String())
		isPageKey := shortcut.id == "page"
		progress, scrollable := 0.0, false
		if isPageKey && !m.runtime.ReduceMotion {
			progress, scrollable = m.detailProgress()
		}
		_, cmd := m.handleKey(msg, shortcut)
		m.syncSelection(before != m.list.selectedID)
		if isPageKey && scrollable && (m.mode == modeDiff || m.mode == modeNormal && m.focus == focusDetail) {
			m.startPositionMotion(progress)
		}
		if tick := m.scheduleMotion(); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		return m, cmd
	}
	if update := m.activeScreen().update; update != nil {
		return m, update(m, msg)
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg, shortcut matchedKey) (tea.Model, tea.Cmd) {
	if shortcut.id == "abort" {
		if m.batchReplay != nil {
			m.replayCancel()
		}
		return m, tea.Quit
	}
	if m.settings != nil && m.settings.saving != nil {
		return m, nil
	}
	if m.bodyHeight() == 0 {
		if matchKey(keyList, msg.String()).id == "quit" {
			return m, tea.Quit
		}
		// Allow cancellation of an overlay opened before the resize.
		if shortcut.id != "back" {
			return m, nil
		}
	}
	return m.activeScreen().key(m, msg, shortcut)
}

func (m *Model) updateNormal(shortcut matchedKey) (tea.Model, tea.Cmd) {
	switch shortcut.id {
	case "tabs":
		m.draftVisible = false
		m.mode = modeNormal
		m.focus = focusDetail
		m.detail.setTab(shortcut.index)
		m.motion.positionFrames = 0
	case "settings":
		m.openSettings()
	case "draft":
		if m.pending != nil {
			m.showDraft()
		}
	case "discard":
		if m.pending != nil {
			m.mode = modeDiscardDraft
		}
	case "cycle":
		if m.focus == focusDetail {
			m.detail.nextTab(shortcut.direction())
			m.motion.positionFrames = 0
		}
	case "quit":
		if m.batchReplay != nil {
			m.replayCancel()
		}
		return m, tea.Quit
	case "help":
		m.help.offset = 0
		m.mode = modeHelp
	case "focus":
		if m.focus == focusDetail || shortcut.index == 1 {
			m.focus = focusList
		} else {
			m.focus = focusDetail
		}
	case "move", "page":
		m.navigateWorkspace(shortcut)
	case "ends":
		m.list.jumpTo(m.visible(), shortcut.index == 1, m.listContentH())
	case "unread":
		m.jumpUnread()
	case "inspect":
		if len(m.visible()) > 0 {
			m.focus = focusDetail
		}
	case "replay":
		if sel := m.selection(); sel != nil {
			return m, m.replaySelected(*sel)
		}
	case "latest":
		if len(m.items) > 0 {
			return m, m.replaySelected(*m.items[0])
		}
	case "replay-batch":
		return m, m.reviewReplayBatch()
	case "edit", "external", "edit-headers":
		if sel := m.selection(); sel != nil {
			if m.pending != nil || m.sendingEdit != nil {
				return m, m.showToast(toastWarn, "", "d opens the current draft · D discards it")
			}
			switch shortcut.id {
			case "edit-headers":
				return m, m.openHeaderEditor(*sel)
			case "external":
				return m, m.openEditor(*sel)
			default:
				return m, m.openInlineEditor(*sel)
			}
		}
	case "curl":
		if sel := m.selection(); sel != nil {
			return m, m.copyCurl(*sel)
		}
	case "fixture":
		if sel := m.selection(); sel != nil {
			return m, m.startFixtureExport(*sel)
		}
	case "body":
		if sel := m.selection(); sel != nil {
			return m, m.startExport(*sel, "body", "")
		}
	case "json-pointer":
		if sel := m.selection(); sel != nil {
			m.jsonPointerID = sel.ID
			m.mode = modeJSONPointer
			m.input = newInput("JSON Pointer (/key/0; empty = body)", "")
		}
	case "target":
		m.openTarget()
	case "older":
		return m, m.loadOlderHistory()
	case "search":
		m.mode = modeSearch
		m.input = newInput("find", m.search)
	case "filter":
		m.openMethodPicker()
	case "filter-next":
		m.refreshMethods()
		m.methodIdx = (m.methodIdx + 1) % len(m.methodCycle)
		m.visibleDirty = true
	case "clear":
		if len(m.items) > 0 {
			m.mode = modeConfirm
		}
	case "back":
		if m.replayCancel != nil {
			m.replayCancel()
			return m, m.showToast(toastNeutral, "", "canceling replay")
		}
		if m.focus == focusDetail {
			m.focus = focusList
			break
		}
		m.methodIdx = 0
		m.search = ""
		m.visibleDirty = true
	}
	return m, nil
}

func (m *Model) navigateWorkspace(shortcut matchedKey) {
	if m.focus == focusDetail {
		m.detail.scroll = max(0, m.detail.scroll+shortcut.scrollDelta(m.detailContentH()))
		return
	}
	height := m.listContentH()
	m.list.move(m.visible(), shortcut.scrollDelta(height), height)
}

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	layout := m.workspace()
	if layout.bodyH == 0 {
		return m, nil
	}
	if mouse := m.activeScreen().mouse; mouse != nil {
		return mouse(m, msg, layout)
	}
	return m, nil
}

func (m *Model) mouseWorkspace(msg tea.MouseMsg, layout workspaceLayout) (tea.Model, tea.Cmd) {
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
		m.replayCancel = nil
		if msg.generation != m.historyGeneration {
			m.sendingEdit = nil
			return m, nil
		}
	}
	subject := msg.d.Method + " " + msg.d.URL()
	if !msg.at.IsZero() && !errors.Is(msg.err, replay.ErrQueueFull) && !errors.Is(msg.err, replay.ErrEngineClosed) {
		m.rememberReplayAttempt(replay.Summarize(msg.d.ID, msg.at, msg.res, msg.err), true)
		m.detail.cacheKey = ""
	}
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
		if errors.Is(msg.err, context.Canceled) {
			return m, m.showToast(toastNeutral, subject, "replay canceled")
		}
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
	original := msg.d
	next := msg.d // keep the original ID so its row shows the replay response
	var headerDiff []diffLine
	if draft := m.pending; draft != nil && draft.orig.ID == msg.d.ID {
		original = draft.orig
		headerDiff = draft.headerDiff
	}
	if msg.headers != nil {
		current := replay.FilterHeaders(msg.d.Headers)
		if maps.EqualFunc(current, msg.headers, slices.Equal[[]string]) {
			return m, m.showToast(toastNeutral, "", "no changes")
		}
		headerDiff = diffHeaders(replay.FilterHeaders(original.Headers), msg.headers)
		next.Headers = msg.headers
		if len(headerDiff) == 0 {
			next.Headers = original.Headers
		}
	} else {
		if bytes.Equal(msg.body, msg.d.Body) {
			return m, m.showToast(toastNeutral, "", "no changes")
		}
		next.Body = msg.body
	}
	if bytes.Equal(next.Body, original.Body) && len(headerDiff) == 0 {
		m.pending, m.pendingReplay = nil, nil
		m.draftVisible, m.mode = false, modeNormal
		return m, m.showToast(toastNeutral, "", "draft matches the captured webhook")
	}
	m.pendingReplay = nil
	m.pending = &pendingEdit{orig: original, next: next, headerDiff: headerDiff}
	m.showDraft()
	return m, nil
}

func (m *Model) replaySelected(d delivery.Delivery) tea.Cmd {
	return m.prepareReplay(d, nil)
}

// prepareReplay checks the request and prompts before sending to a remote host.
func (m *Model) prepareReplay(d delivery.Delivery, edit *pendingEdit) tea.Cmd {
	p, notice := m.newReplayReview(d, edit)
	if notice != "" {
		return m.showToast(toastWarn, "", notice)
	}
	return m.routeReplay(p, false)
}

func (m *Model) newReplayReview(d delivery.Delivery, edit *pendingEdit) (*pendingReplay, string) {
	if err := m.validateReplay(d); err != "" {
		return nil, err
	}
	provider, secret := m.runtime.SignProvider, m.runtime.SignSecret
	p := &pendingReplay{delivery: d, target: m.target, edit: edit, provider: provider, secret: secret}
	var opts []replay.Option
	if provider != "" {
		opts = append(opts, replay.WithSigning(sign.Params{Provider: provider, Secret: secret}))
	}
	prepared, err := replay.Prepare(p.target, d, opts...)
	if err != nil {
		return nil, err.Error()
	}
	p.prepared = prepared
	return p, ""
}

func (m *Model) routeReplay(p *pendingReplay, remoteApproved bool) tea.Cmd {
	if !remoteApproved && !isLocalTarget(p.prepared.URL()) {
		m.pendingReplay = p
		m.mode = modeReplayConfirm
		m.toast = nil
		m.resetRemoteReview()
		return nil
	}
	return m.sendReplay(p)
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
	if m.runtime.SignProvider != "" && m.runtime.SignSecret == "" {
		return "--sign " + m.runtime.SignProvider + " is set but HOOKLINE_SIGN_SECRET is empty — replay not sent"
	}
	if m.cfg.Replay == nil {
		return "replay is unavailable in this session"
	}
	return ""
}

func (m *Model) sendReplay(p *pendingReplay) tea.Cmd {
	m.pendingReplay = nil
	m.mode = modeNormal
	d, target, edit := p.delivery, p.target, p.edit
	if edit != nil {
		m.pending, m.draftVisible = nil, false
	}
	m.replaySerial++
	m.replayPending = true
	m.toast = nil
	job, generation := m.replaySerial, m.historyGeneration
	if edit != nil {
		m.sendingEdit = edit
	}
	do := m.cfg.Replay
	ctx, cancel := context.WithCancel(context.Background())
	m.replayCancel = cancel
	request := replay.Job{ID: job, Delivery: d, Target: target, Prepared: p.prepared, Timeout: 15 * time.Second}
	if p.provider != "" {
		request.Signer = &sign.Params{Provider: p.provider, Secret: p.secret}
	}
	return func() tea.Msg {
		defer cancel()
		outcome := do(ctx, generation, request)
		return replayResultMsg{d: d, target: target, res: outcome.Result, err: outcome.Err, at: outcome.At,
			resigned: p.provider, edit: edit, job: job, generation: generation}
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
	return m.startExport(d, "cURL", base)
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
