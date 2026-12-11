package ui

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
)

func TestHeaderEditorRoundTrip(t *testing.T) {
	captured := http.Header{
		"X-Beacon":   {"first", "quote\"\\\t\x80", ""},
		"Connection": {"X-Hop"}, "X-Hop": {"forward nowhere"},
		"Content-Length": {"5"}, "X-Forwarded-For": {"127.0.0.1"},
	}
	want := http.Header{"X-Beacon": captured["X-Beacon"]}
	file, err := formatHeaderEdit(replay.FilterHeaders(captured))
	if err != nil {
		t.Fatal(err)
	}
	file = "\ufeff" + strings.ReplaceAll(file, "\n", "\r\n")
	got, err := parseHeaderEdit(file)
	if err != nil || !maps.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Fatalf("header editor round trip = %#v, %v", got, err)
	}
}

func TestHeaderEditorRejectsInvalidFields(t *testing.T) {
	for _, invalid := range []string{
		`Content-Length: "4"`, `Host: "localhost"`, `Connection: "X-Hop"`,
		`x-forwarded-for: "127.0.0.1"`, `bad header: "x"`, `X-Example: unquoted`,
		`X-Example: "value\r\nInjected: yes"`, `X-Example: "value\x7f"`,
		strings.Repeat("X-Many: \"v\"\n", maxHeaderEditLines+1),
		strings.Repeat(" ", maxHeaderEditBytes+1),
	} {
		if _, err := parseHeaderEdit(invalid); err == nil {
			t.Errorf("accepted invalid header edit %.80q", invalid)
		}
	}
}

func TestHeaderAndBodyDraftComposeAndRevert(t *testing.T) {
	const oldBody = "original body"
	d := testDelivery(http.MethodPost, "/hooks/example", oldBody)
	d.Headers = http.Header{"X-Example": {"original\tvalue"}, "X-Remove": {"gone"}}
	m := newTestApp(t, []delivery.Delivery{d})
	t.Setenv("EDITOR", "not-used-by-this-test")
	if sendKey(t, m, "H") == nil || m.editorRevision != 1 {
		t.Fatal("H should open the header editor for the selected capture")
	}
	updated := http.Header{"X-Example": {"first", "second"}, "X-Added": {""}}
	m.Update(editorDoneMsg{d: d, headers: updated, revision: m.editorRevision})
	if m.mode != modeDiff || m.pending == nil {
		t.Fatal("header-only edit should open Diff Review")
	}
	view := m.View()
	for _, want := range []string{`-X-Example: "original\tvalue"`, `+X-Example: "second"`, `-X-Remove: "gone"`, `+X-Added: ""`, "Body unchanged."} {
		if !strings.Contains(view, want) {
			t.Errorf("header review is missing %q", want)
		}
	}
	if sendKey(t, m, "H") == nil || m.editorRevision != 2 {
		t.Fatal("H should reopen headers from Diff Review")
	}
	m.Update(editorDoneMsg{d: m.pending.next, body: []byte("body edit"), revision: m.editorRevision})
	if view = m.View(); !strings.Contains(view, "+body edit") || !strings.Contains(view, "Replay header changes") {
		t.Fatalf("combined review should contain both changes:\n%s", view)
	}
	m.Update(editorDoneMsg{d: m.pending.next, body: []byte(oldBody), revision: m.editorRevision})
	if m.pending == nil || len(m.pending.headerDiff) == 0 || string(m.pending.next.Body) != oldBody {
		t.Fatal("reverting the body dropped header changes")
	}
	m.Update(editorDoneMsg{d: m.pending.next, headers: replay.FilterHeaders(d.Headers), revision: m.editorRevision})
	if m.pending != nil || m.mode != modeNormal {
		t.Fatal("reverting the final edit should close the draft")
	}
	captured := m.selection().Headers
	if !slices.Equal(captured["X-Example"], []string{"original\tvalue"}) ||
		!slices.Equal(captured["X-Remove"], []string{"gone"}) || len(captured) != 2 {
		t.Fatal("editing a draft changed the captured headers")
	}
}

func TestHeaderOnlyDraftReplaysLargeUnchangedBody(t *testing.T) {
	body := strings.Repeat("original\n", maxDiffLines+1)
	d := testDelivery(http.MethodPost, "/hooks/example", body)
	d.Headers = http.Header{"X-Original": {"capture"}}
	m := newTestApp(t, []delivery.Delivery{d})
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, err := io.ReadAll(r.Body)
		if err != nil || string(got) != body || r.Header.Get("X-Original") != "" ||
			!slices.Equal(r.Header.Values("X-New"), []string{"one", "two"}) {
			t.Errorf("unexpected replay headers or body: %v, %d bytes, %v", r.Header, len(got), err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer receiver.Close()
	m.target = receiver.URL
	m.Update(editorDoneMsg{d: d, headers: http.Header{"X-New": {"one", "two"}}})
	cmd := sendKey(t, m, "s")
	if cmd == nil || !m.replayPending {
		t.Fatal("header-only draft should be reviewable with a large unmodified body")
	}
	result := cmd().(replayResultMsg)
	if result.err != nil || result.res.StatusCode != http.StatusAccepted {
		t.Fatalf("replay returned status %d, error %v", result.res.StatusCode, result.err)
	}
}

func TestLargeHeaderOnlyDraftRendersOutsideUpdate(t *testing.T) {
	d := testDelivery(http.MethodPost, "/hooks/example", "body unchanged")
	d.Headers = http.Header{"X-Large": {strings.Repeat("a", 40<<10)}}
	m := newTestApp(t, []delivery.Delivery{d})
	_, cmd := m.Update(editorDoneMsg{d: d, headers: http.Header{"X-Large": {strings.Repeat("b", 40<<10)}}})
	if cmd == nil || m.pending == nil || m.pending.reviewLines != nil {
		t.Fatal("the header review should queue a worker without preparing lines in Update")
	}
	if !strings.Contains(m.View(), "Preparing diff") {
		t.Fatal("the diff should show a placeholder while preparing")
	}
	if sendKey(t, m, "s") == nil || m.replayPending {
		t.Fatal("replay should wait for the prepared diff")
	}
	if _, next := m.Update(tea.WindowSizeMsg{Width: 130, Height: 30}); next != nil {
		t.Fatal("resize should wait for the existing worker")
	}
	_, next := m.Update(cmd())
	if next == nil || m.pending.reviewLines != nil {
		t.Fatal("a result for the earlier width should be discarded and rescheduled")
	}
	m.Update(next())
	if !m.pending.reviewable || !strings.Contains(m.View(), "Replay header changes") ||
		!strings.Contains(strings.Join(m.pending.reviewLines, "\n"), "Body unchanged.") {
		t.Fatal("the width-specific header diff should be reviewable and show the unchanged body status")
	}
}
