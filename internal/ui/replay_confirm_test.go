package ui

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
)

func TestEscCancelsRunningReplay(t *testing.T) {
	d := testDelivery(http.MethodPost, "/waiting", "{}")
	m := newTestApp(t, []delivery.Delivery{d})
	m.target = "http://127.0.0.1:4040"
	started := make(chan struct{})
	m.cfg.Replay = func(ctx context.Context, _ uint64, _ replay.Job) replay.Outcome {
		close(started)
		select {
		case <-ctx.Done():
			return replay.Outcome{Err: ctx.Err(), At: time.Now()}
		case <-t.Context().Done():
			return replay.Outcome{}
		}
	}
	done := make(chan tea.Msg, 1)
	cmd := sendKey(t, m, "r")
	if cmd == nil {
		t.Fatal("replay was not scheduled")
	}
	go func() { done <- cmd() }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("replay did not start")
	}
	if !strings.Contains(m.hints(), "cancel replay") {
		t.Fatal("workspace footer is missing the cancel action")
	}
	sendKey(t, m, "esc")
	select {
	case got := <-done:
		msg := got.(replayResultMsg)
		if !errors.Is(msg.err, context.Canceled) {
			t.Fatalf("replay returned %v", msg.err)
		}
		m.Update(msg)
	case <-time.After(time.Second):
		t.Fatal("replay did not cancel")
	}
	if m.replayPending || m.replayCancel != nil || len(m.replayAttempts[d.ID]) != 1 {
		t.Fatal("cancel did not settle the replay and record the attempt")
	}
	sendKey(t, m, "4")
	if view := m.View(); !strings.Contains(view, "Recent replay attempts") || !strings.Contains(view, "canceled") {
		t.Fatalf("response tab is missing the canceled attempt:\n%s", view)
	}
}

func TestDiffReviewBlocksOriginalReplayShortcuts(t *testing.T) {
	original := testDelivery(http.MethodPost, "/hooks/source", "original")
	latest := testDelivery(http.MethodPost, "/hooks/latest", "latest")
	m := newTestApp(t, []delivery.Delivery{latest, original})
	m.target = "http://127.0.0.1:3000"
	const edited = "edited"
	m.cfg.Replay = func(_ context.Context, _ uint64, job replay.Job) replay.Outcome {
		got := job.Delivery
		if got.ID != original.ID || string(got.Body) != edited {
			t.Fatalf("replay sent delivery %q with body %q", got.ID, got.Body)
		}
		return replay.Outcome{Result: replay.Result{StatusCode: http.StatusAccepted}}
	}
	m.Update(editorDoneMsg{d: original, body: []byte(edited)})
	draft := m.pending
	for _, shortcut := range []string{"r", "R"} {
		sendKey(t, m, shortcut)
		if m.replayPending || m.pendingReplay != nil || m.mode != modeDiff || m.pending != draft {
			t.Fatalf("%s should leave the draft open without starting a replay", shortcut)
		}
		if !strings.Contains(m.View(), "press s to send the edited draft") {
			t.Fatalf("%s should show the edited replay shortcut", shortcut)
		}
	}
	cmd := sendKey(t, m, "s")
	if cmd == nil || !m.replayPending {
		t.Fatal("s should schedule the edited replay")
	}
	if msg, ok := cmd().(replayResultMsg); !ok || msg.res.StatusCode != http.StatusAccepted {
		t.Fatal("edited replay did not complete")
	}
}

func TestReplayOutcomesEvictOnlyOldestCompletedOutcome(t *testing.T) {
	m := newTestApp(t, nil)
	var ids []string
	for range replayMaxEntries {
		d := testDelivery("POST", "/hook", "")
		ids = append(ids, d.ID)
		m.Update(replayResultMsg{d: d, res: replay.Result{StatusCode: http.StatusOK}})
	}

	refreshed := delivery.Delivery{ID: ids[0], Method: "POST", Path: "/hook"}
	m.Update(replayResultMsg{d: refreshed, res: replay.Result{StatusCode: http.StatusAccepted}})
	if len(m.replayByID) != replayMaxEntries || m.replayByID[refreshed.ID].res.StatusCode != http.StatusAccepted {
		t.Fatal("updating an existing replay outcome changed the cache size or kept the old status")
	}

	newest := testDelivery("POST", "/hook", "")
	m.Update(replayResultMsg{d: newest, res: replay.Result{StatusCode: http.StatusNoContent}})
	if len(m.replayByID) != replayMaxEntries || m.replayByID[newest.ID].res.StatusCode != http.StatusNoContent {
		t.Fatal("inserting a new outcome failed to preserve the cache capacity or store the result")
	}
	if _, exists := m.replayByID[ids[1]]; exists {
		t.Fatal("the least recently completed result was not evicted")
	}
	for i, id := range ids {
		if i == 1 {
			continue
		}
		if _, exists := m.replayByID[id]; !exists {
			t.Errorf("lost retained outcome for %s", id)
		}
	}
}

func TestRemoteReplayConfirmationSendsReviewedEditOnce(t *testing.T) {
	in := testDelivery(http.MethodPost, "/hooks/source", `{"count":1}`)
	in.Query = "source=demo"
	m := newTestApp(t, []delivery.Delivery{in})
	const target = "https://staging.example.test/base/"
	m.target = target
	const edited = `{"count":2}`
	var calls int
	m.cfg.Replay = func(_ context.Context, _ uint64, job replay.Job) replay.Outcome {
		gotTarget, got := job.Target, job.Delivery
		calls++
		if gotTarget != target || got.Method != in.Method || got.URL() != in.URL() || string(got.Body) != edited {
			t.Fatalf("replay sent target %q, method %q, path %q and body %q", gotTarget, got.Method, got.URL(), got.Body)
		}
		return replay.Outcome{Result: replay.Result{StatusCode: http.StatusAccepted}}
	}
	m.Update(editorDoneMsg{d: in, body: []byte(edited)})
	if cmd := sendKey(t, m, "s"); cmd != nil || m.mode != modeReplayConfirm {
		t.Fatal("edited replay should prompt before creating a send command")
	}
	if view := m.View(); !strings.Contains(view, "edited") || !strings.Contains(view, in.ID) ||
		!strings.Contains(view, "https://staging.example.test/base/hooks/source?source=demo") {
		t.Fatalf("confirmation lacks the edited request or exact URL:\n%s", view)
	}
	m.Update(CaptureEvent{Delivery: testDelivery(http.MethodPost, "/hooks/newer", "new")})
	if cmd := sendKey(t, m, "R"); cmd != nil {
		t.Fatal("latest delivery key should leave the reviewed request untouched")
	}
	if cmd := sendKey(t, m, "esc"); cmd != nil || m.mode != modeDiff || m.pending == nil || calls != 0 {
		t.Fatal("cancel should make no send and return to the edited draft")
	}
	sendKey(t, m, "s")
	cmd := sendKey(t, m, "Y")
	if cmd == nil || m.pendingReplay != nil || m.mode != modeNormal {
		t.Fatal("confirmation should consume the pending request and schedule a single send")
	}
	if repeated := sendKey(t, m, "Y"); repeated != nil {
		t.Fatal("repeating confirmation should have no effect")
	}
	result := cmd()
	m.target = "https://another.example.test"
	m.Update(result)
	rmsg, ok := result.(replayResultMsg)
	if !ok || calls != 1 || rmsg.d.ID != in.ID || m.replayByID[in.ID].target != target {
		t.Fatal("replay should send once and report the actual target on the original delivery")
	}
	if cmd := sendKey(t, m, "r"); cmd != nil || m.mode != modeReplayConfirm {
		t.Fatal("each new remote replay needs fresh confirmation")
	}
}

func TestRemoteReplayConfirmationInvalidatesAfterTargetChange(t *testing.T) {
	in := testDelivery(http.MethodPost, "/hooks/source", "payload")
	m := newTestApp(t, []delivery.Delivery{in})
	m.target = "https://original.example.test"
	sendKey(t, m, "r")
	if cmd := sendKey(t, m, "t"); cmd != nil || m.mode != modeTarget || m.pendingReplay != nil {
		t.Fatal("opening the target input should invalidate the pending replay")
	}
	m.input = newInput("target", "https://new.example.test")
	sendKey(t, m, "enter")
	m.toast = nil
	if cmd := sendKey(t, m, "r"); cmd != nil || m.mode != modeReplayConfirm || m.pendingReplay.target != m.target {
		t.Fatal("new target needs its own confirmation")
	}
}

func TestDraftRequiresExactPreparedDestinationReview(t *testing.T) {
	d := testDelivery(http.MethodPost, "/with a space", `{"count":1}`)
	m := newTestApp(t, []delivery.Delivery{d})
	m.target = "https://staging.example.test"
	m.Update(editorDoneMsg{d: d, body: []byte(`{"count":2}`)})
	if cmd := sendKey(t, m, "Y"); cmd != nil || m.mode != modeReplayConfirm {
		t.Fatal("normalizing the displayed destination must require a new review")
	}
	if !strings.Contains(m.View(), "/with%20a%20space") {
		t.Fatal("review did not show the prepared URL")
	}
	p := m.pendingReplay.prepared
	var calls int
	m.cfg.Replay = func(_ context.Context, _ uint64, job replay.Job) replay.Outcome {
		calls++
		if job.Prepared != p || string(job.Delivery.Body) != `{"count":2}` {
			t.Fatal("the send did not reuse the reviewed request")
		}
		return replay.Outcome{Result: replay.Result{StatusCode: http.StatusAccepted}}
	}
	cmd := sendKey(t, m, "Y")
	if cmd == nil || m.pendingReplay != nil {
		t.Fatal("approval did not consume the prepared review")
	}
	m.Update(cmd())
	sendKey(t, m, "Y")
	if calls != 1 {
		t.Fatalf("approved request sent %d times", calls)
	}
}

func TestRemoteReplayConfirmationRequiresVisibleDestination(t *testing.T) {
	in := testDelivery(http.MethodPost, "/hooks/source", "payload")
	m := newTestApp(t, []delivery.Delivery{in})
	m.target = "https://staging.example.test/" + strings.Repeat("path", 20)
	sendKey(t, m, "r")
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 6})
	if cmd := sendKey(t, m, "Y"); cmd != nil || m.mode != modeReplayConfirm {
		t.Fatal("confirmation should wait until the destination can be shown in full")
	}
	if body := m.bodyView(); !strings.Contains(body, "Resize to review") {
		t.Fatalf("expected resize hint, got %q", body)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if cmd := sendKey(t, m, "Y"); cmd == nil {
		t.Fatal("confirmation should be available after resizing")
	}
}
