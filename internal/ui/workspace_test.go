package ui

import (
	"context"
	"net/http"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
)

func TestWorkspacePairsDirectTabsWithStableDraft(t *testing.T) {
	d := testDelivery(http.MethodPost, "/draft", "before")
	m := newTestApp(t, []delivery.Delivery{d})
	sendKey(t, m, "4")
	if m.detail.tab != 3 || m.focus != focusDetail {
		t.Fatal("response tab should be reachable without a separate focus key")
	}
	m.Update(editorDoneMsg{d: d, body: []byte("after")})
	draft := m.pending
	sendKey(t, m, "2")
	if m.mode != modeNormal || m.pending != draft || m.detail.tab != 1 {
		t.Fatal("inspection displaced the edited draft")
	}
	sendKey(t, m, "d")
	if m.mode != modeDiff || m.pending != draft {
		t.Fatal("draft shortcut should return to the same draft")
	}
}

func TestWorkspaceClearResultKeepsNewGenerationCapture(t *testing.T) {
	d := testDelivery(http.MethodPost, "/old", "")
	m := newTestApp(t, []delivery.Delivery{d})
	m.cfg.OnClear = func() (uint64, error) { return 1, nil }
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if cmd == nil || !m.clearing || len(m.items) != 1 {
		t.Fatal("clear must wait on a result without dropping the old history early")
	}
	fresh := testDelivery(http.MethodPost, "/fresh", "")
	m.Update(CaptureEvent{Delivery: fresh, HistoryGeneration: 1})
	m.Update(cmd())
	m.Update(CaptureEvent{Delivery: d, HistoryGeneration: 0})
	if m.clearing || len(m.items) != 1 || m.items[0].ID != fresh.ID {
		t.Fatal("clear result or stale queue message changed the new generation")
	}
}

func TestWorkspaceLongRemoteDestinationRequiresCompleteReview(t *testing.T) {
	d := testDelivery(http.MethodPost, "/event", "{}")
	m := newTestApp(t, []delivery.Delivery{d})
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 11})
	m.target = "https://fixture.example.test/" + strings.Repeat("long/", 150)
	m.cfg.replayDo = func(_ context.Context, _ string, _ delivery.Delivery, _ ...replay.Option) (replay.Result, error) {
		return replay.Result{StatusCode: 204}, nil
	}
	sendKey(t, m, "r")
	if m.mode != modeReplayConfirm || sendKey(t, m, "Y") != nil {
		t.Fatal("destination should require scrolling before approval")
	}
	for range 20 {
		sendKey(t, m, "pgdown")
	}
	if _, ready := m.replayConfirmLines(m.pendingReplay); !ready {
		t.Fatal("destination should be reviewable at compact size")
	}
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 11})
	if sendKey(t, m, "Y") != nil {
		t.Fatal("a resize must reset the review")
	}
	for range 20 {
		sendKey(t, m, "pgdown")
	}
	if cmd := sendKey(t, m, "Y"); cmd == nil || cmd().(replayResultMsg).res.StatusCode != 204 {
		t.Fatal("completed review should send the frozen request")
	}
}

func TestWorkspaceMotionStopsAtIdleAndCanBeDisabled(t *testing.T) {
	m := newTestApp(t, nil)
	m.cfg.ReduceMotion = false
	m.replayPending = true
	first := m.scheduleMotion()
	if first == nil || m.scheduleMotion() != nil {
		t.Fatal("exactly one tick should be scheduled while working")
	}
	if _, next := m.Update(motionTick{}); next == nil || m.motionLabel() == "Replaying" {
		t.Fatal("active motion should advance the spinner")
	}
	m.replayPending = false
	if _, next := m.Update(motionTick{}); next != nil || m.motion.scheduled {
		t.Fatal("idle workspace should stop scheduling animation")
	}
	m.cfg.ReduceMotion = true
	m.replayPending = true
	if m.scheduleMotion() != nil || m.motionLabel() != "Replaying" {
		t.Fatal("reduced motion should give static feedback")
	}
}

func TestWorkspaceLargePreviewKeepsInputFreeAndDiscardsStaleResult(t *testing.T) {
	d := testDelivery(http.MethodPost, "/large", strings.Repeat("hello\n", 15_000))
	m := newTestApp(t, nil)
	m.items = []*delivery.Delivery{&d}
	m.visibleDirty = true
	cmd := sendKey(t, m, "1")
	if cmd == nil || !strings.Contains(m.View(), "Preparing preview") {
		t.Fatal("large preview should render a placeholder while the command is pending")
	}
	sendKey(t, m, "2")
	m.Update(cmd())
	if m.detail.tab != 1 || strings.Contains(m.View(), "Preparing preview") {
		t.Fatal("stale body preview replaced the current headers tab")
	}
	cmd = sendKey(t, m, "3")
	if cmd == nil {
		t.Fatal("raw preview should have its own preparation command")
	}
	m.Update(cmd())
	if m.preview.running || !strings.Contains(m.View(), "hello") {
		t.Fatal("raw preview should become visible when the command finishes")
	}
}

func TestWorkspaceResizeOnlyBlocksHiddenActions(t *testing.T) {
	d := testDelivery(http.MethodPost, "/example", "{}")
	m := newTestApp(t, []delivery.Delivery{d})
	m.target = "http://127.0.0.1:12345"
	sendKey(t, m, "x")
	m.Update(tea.WindowSizeMsg{Width: 28, Height: 7})
	if cmd := sendKey(t, m, "y"); cmd != nil || clearedFlag {
		t.Fatal("a hidden confirmation must not clear history")
	}
	sendKey(t, m, "esc")
	if m.mode != modeNormal {
		t.Fatal("escape should dismiss a hidden confirmation")
	}
	for _, k := range []string{"r", "R", "x", "y"} {
		if cmd := sendKey(t, m, k); cmd != nil || m.mode != modeNormal || m.replayPending || clearedFlag {
			t.Fatalf("resize-only screen accepted hidden action %q", k)
		}
	}
}

func TestWorkspaceReopensSearchWithActiveQuery(t *testing.T) {
	d := testDelivery(http.MethodPost, "/payments", "{}")
	m := newTestApp(t, []delivery.Delivery{d})
	sendKey(t, m, "/")
	sendKey(t, m, "payments")
	sendKey(t, m, "enter")
	sendKey(t, m, "/")
	if m.input.Value() != "payments" || m.search != "payments" {
		t.Fatal("search prompt must reflect the active filter")
	}
}

func TestWorkspaceKeepsLongTargetCaretVisibleOnResize(t *testing.T) {
	m := newTestApp(t, nil)
	m.target = "http://127.0.0.1:3000/" + strings.Repeat("longpath/", 12) + "tail"
	sendKey(t, m, "t")
	m.Update(tea.WindowSizeMsg{Width: 46, Height: 12})
	sendKey(t, m, "-end")
	if !strings.Contains(m.inputLine(), "tail-end") {
		t.Fatalf("prompt hides recently typed text: %q", m.inputLine())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyHome})
	if !strings.Contains(m.inputLine(), "http://127.0.0.1") {
		t.Fatalf("prompt did not scroll back to the start: %q", m.inputLine())
	}
}

func TestWorkspaceWheelUsesHoveredPane(t *testing.T) {
	d := testDelivery(http.MethodPost, "/body", strings.Repeat("line\n", 70))
	m := newTestApp(t, []delivery.Delivery{d})
	detail := m.workspace().detail
	probeWheel(t, m, false, detail.x+3, detail.y+4)
	if m.detail.scroll != 1 || m.focus != focusList {
		t.Fatal("wheel should scroll the hovered inspector and preserve keyboard focus")
	}
	probeWheel(t, m, false, detail.x-1, detail.y+4)
	if m.detail.scroll != 1 {
		t.Fatal("wheel over pane gutter should be ignored")
	}
}

func TestInlineBodyEditorPreservesNewlinesAndOpensReview(t *testing.T) {
	d := testDelivery(http.MethodPost, "/body", "first\r\nsecond\r\n")
	m := newTestApp(t, []delivery.Delivery{d})
	sendKey(t, m, "e")
	if m.mode != modeBodyEditor || !strings.Contains(m.View(), "Edit body") {
		t.Fatal("expected the inline editor")
	}
	sendKey(t, m, "new ")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.mode != modeDiff || m.replayPending || string(m.pending.next.Body) != "new first\r\nsecond\r\n" ||
		string(m.items[0].Body) != "first\r\nsecond\r\n" {
		t.Fatal("editor should review changed bytes, preserve CRLF, and leave capture history untouched")
	}
}

func TestDiffReviewReopensCurrentDraft(t *testing.T) {
	original := testDelivery(http.MethodPost, "/body", "original")
	latest := testDelivery(http.MethodPost, "/other", "other")
	m := newTestApp(t, []delivery.Delivery{latest, original})
	m.Update(editorDoneMsg{d: original, body: []byte("draft")})
	first := m.pending
	sendKey(t, m, "e")
	if m.inlineEditor == nil || m.inlineEditor.field.Value() != "draft" {
		t.Fatal("expected the inline editor to load the draft body")
	}
	sendKey(t, m, "unsaved ")
	sendKey(t, m, "esc")
	if m.mode != modeDiff || m.pending != first {
		t.Fatal("cancel should restore the previous draft")
	}
	sendKey(t, m, "e")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.mode != modeDiff || m.pending != first {
		t.Fatal("saving unchanged text should keep the previous draft")
	}

	sendKey(t, m, "e")
	sendKey(t, m, "updated ")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.pending == nil || m.pending.orig.ID != original.ID || string(m.pending.orig.Body) != "original" ||
		string(m.pending.next.Body) != "updated draft" {
		t.Fatal("review should compare the latest edit with the original capture")
	}

	sendKey(t, m, "e")
	m.inlineEditor.field.SetValue("original")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.mode != modeNormal || m.pending != nil || m.draftVisible {
		t.Fatal("restoring the captured bytes should close the draft")
	}
}

func TestInlineBodyEditorScrollsWithMouseWheel(t *testing.T) {
	d := testDelivery(http.MethodPost, "/body", "first line\n"+strings.Repeat("another line\n", 40))
	m := newTestApp(t, []delivery.Delivery{d})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	sendKey(t, m, "e")
	top := m.bodyEditorView()
	textY := m.workspace().bodyY + 2
	for range 6 {
		probeWheel(t, m, false, 10, textY-1)
	}
	if m.bodyEditorView() != top {
		t.Fatal("wheel outside editor text should have no effect")
	}
	for range 6 {
		probeWheel(t, m, false, 10, textY)
	}
	if strings.Contains(m.bodyEditorView(), "first line") {
		t.Fatal("wheel down should scroll the first line out of view")
	}
	for range 6 {
		probeWheel(t, m, true, 10, textY)
	}
	if !strings.Contains(m.bodyEditorView(), "first line") || m.inlineEditor.field.Value() != string(d.Body) {
		t.Fatal("wheel up should return to the top without changing the body")
	}
}
