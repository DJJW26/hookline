package ui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
)

func TestBatchReplayFreezesFilteredCapturesAndDisplaysEachResult(t *testing.T) {
	first := testDelivery("POST", "/matched/first", "first")
	second := testDelivery("POST", "/matched/second", "second")
	skip := testDelivery("POST", "/matched/truncated", "partial")
	skip.Truncated = true
	m := newTestApp(t, []delivery.Delivery{first, second, skip, testDelivery("POST", "/other", "other"), testDelivery("GET", "/matched/other", "other")})
	sendKey(t, m, "F") // GET
	sendKey(t, m, "F") // POST
	sendKey(t, m, "/")
	sendKey(t, m, "/matched/")
	sendKey(t, m, "enter")
	received := make(chan string, 2)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		received <- r.URL.RequestURI() + " " + string(body)
		if r.URL.Path == second.Path {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer receiver.Close()
	m.target = receiver.URL
	if cmd := sendKey(t, m, "ctrl+r"); cmd != nil || m.mode != modeReplayConfirm {
		t.Fatal("batch replay did not open a confirmation review")
	}
	if view := m.View(); !strings.Contains(view, "2 deliveries") || !strings.Contains(view, "1 truncated skipped") {
		t.Fatalf("missing reviewed or skipped count:\n%s", view)
	}
	if cmd := sendKey(t, m, "enter"); cmd != nil {
		t.Fatal("Enter scheduled replay without explicit confirmation")
	}
	m.Update(CaptureEvent{Delivery: testDelivery("POST", "/matched/new", "new")})
	copy(second.Body, "xxxxx") // The frozen second request still contains its reviewed bytes.
	cmd := sendKey(t, m, "Y")
	for i := 0; i < 2; i++ {
		if cmd == nil {
			t.Fatalf("batch stopped after %d requests", i)
		}
		_, cmd = m.Update(cmd())
	}
	close(received)
	var got []string
	for request := range received {
		got = append(got, request)
	}
	if want := []string{"/matched/second second", "/matched/first first"}; !slices.Equal(got, want) {
		t.Fatalf("replayed %q, want %q", got, want)
	}
	if m.replayPending || m.replayStatuses()[second.ID] != 422 || m.replayStatuses()[first.ID] != 202 || len(m.replayAttempts) != 2 {
		t.Fatalf("batch did not retain per-row HTTP outcomes: %v", m.replayStatuses())
	}
}

func TestBatchReplayRequiresFullReviewAndRejectsChangedSettings(t *testing.T) {
	d := testDelivery("POST", "/"+strings.Repeat("segment/", 30), "")
	m := newTestApp(t, []delivery.Delivery{d})
	m.target = "http://review.example"
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	sendKey(t, m, "ctrl+r")
	if cmd := sendKey(t, m, "Y"); cmd != nil || m.mode != modeReplayConfirm {
		t.Fatal("confirmation was accepted with unread destinations")
	}
	for range 40 {
		sendKey(t, m, "j")
	}
	if _, ready := m.replayConfirmLines(m.pendingReplay); !ready {
		t.Fatal("review did not become ready after scrolling")
	}
	m.target = "http://replacement.example"
	if cmd := sendKey(t, m, "Y"); cmd != nil || m.pendingReplay != nil || m.replayPending {
		t.Fatal("batch confirmation survived a target change")
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.runtime.SignProvider, m.runtime.SignSecret = "github", "original"
	sendKey(t, m, "ctrl+r")
	if m.pendingReplay == nil {
		t.Fatal("changed target did not permit a fresh review")
	}
	m.runtime.SignSecret = "replacement"
	if cmd := sendKey(t, m, "Y"); cmd != nil || m.pendingReplay != nil || m.replayPending {
		t.Fatal("batch confirmation survived a signing secret change")
	}
}

func TestBatchReplayCancellationAndClearStopRemainingRequests(t *testing.T) {
	for _, action := range []string{"cancel", "clear"} {
		t.Run(action, func(t *testing.T) {
			older := testDelivery("POST", "/older", "")
			newer := testDelivery("POST", "/newer", "")
			m := newTestApp(t, []delivery.Delivery{older, newer})
			m.target = "http://127.0.0.1:4040"
			calls := 0
			m.cfg.Replay = func(_ context.Context, _ uint64, job replay.Job) replay.Outcome {
				calls++
				if job.Delivery.ID != newer.ID {
					t.Fatal("a request after cancellation reached the engine")
				}
				return replay.Outcome{Err: context.DeadlineExceeded, At: time.Now()}
			}
			sendKey(t, m, "ctrl+r")
			first := sendKey(t, m, "Y")
			_, next := m.Update(first())
			if !strings.Contains(m.View(), "[TIME]") {
				t.Fatal("replay timeout did not display a per-row badge")
			}
			if action == "clear" {
				m.cfg.OnClear = nil
				sendKey(t, m, "x")
				sendKey(t, m, "y")
			} else {
				sendKey(t, m, "esc")
			}
			m.Update(next())
			if calls != 1 || m.replayPending || m.replayCancel != nil {
				t.Fatalf("batch still active or sent extra requests after %s", action)
			}
			if action == "clear" && (len(m.replayByID) != 0 || len(m.replayAttempts) != 0) {
				t.Fatal("a stale result repopulated cleared history")
			}
			if action == "cancel" && (!strings.Contains(m.View(), "[SKIP]") || len(m.replayAttempts[older.ID]) != 0) {
				t.Fatal("canceled batch did not show the unsent row without recording an attempt")
			}
		})
	}
}
