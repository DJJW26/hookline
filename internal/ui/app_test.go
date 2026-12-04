package ui

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/style"
)

// UI tests run at the model level: feed messages into Update, assert on
// View. This is deterministic, terminal-free, and covers the same reducer
// and renderer the real program runs.

func TestMain(m *testing.M) {
	// Plain profile: View output is plain text, assertions never see ANSI.
	lipgloss.SetColorProfile(termenv.Ascii)
	os.Exit(m.Run())
}

func testDelivery(method, path string, body string) delivery.Delivery {
	return delivery.Delivery{
		ID:             delivery.NewID(),
		TS:             time.Date(2026, 10, 24, 14, 2, 11, 0, time.UTC),
		Method:         method,
		Path:           path,
		Headers:        map[string][]string{"Content-Type": {"application/json"}},
		Body:           []byte(body),
		ResponseStatus: 200,
	}
}

// clearedFlag records whether OnClear fired (asserted in TestConfirmClear).
var clearedFlag bool

func newTestApp(t *testing.T, initial []delivery.Delivery) *Model {
	t.Helper()
	theme, err := style.Lookup("dark")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan CaptureEvent, 8)
	clearedFlag = false
	m := New(Config{
		Version:      "test",
		ListenURL:    "http://127.0.0.1:4040",
		Events:       events,
		Initial:      initial,
		OnClear:      func() (uint64, error) { clearedFlag = true; return 0, nil },
		ReduceMotion: true,
	}, style.New(theme), theme)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m
}

func TestListenHeaderShowsBoundAddressAndExposure(t *testing.T) {
	for _, tc := range []struct {
		bind, badge, address string
	}{
		{"0.0.0.0", "[LIVE · ALL INTERFACES]", "0.0.0.0:4040"},
		{"::", "[LIVE · ALL INTERFACES]", "[::]:4040"},
		{"192.0.2.1", "[LIVE · NETWORK]", "192.0.2.1:4040"},
		{"fe80::1%eth0", "[LIVE · NETWORK]", "[fe80::1%eth0]:4040"},
		{"127.0.0.1", "[LIVE]", "127.0.0.1:4040"},
		{"::1", "[LIVE]", "[::1]:4040"},
	} {
		t.Run(tc.bind, func(t *testing.T) {
			m := newTestApp(t, nil)
			m.cfg.ListenURL = "http://localhost:4040"
			m.cfg.Runtime.Bind, m.cfg.Runtime.Port = tc.bind, 4040
			got := m.headerLine()
			if want := tc.badge + " listening " + tc.address; !strings.Contains(got, want) {
				t.Errorf("header = %q, want %q", got, want)
			}
		})
	}
}

// sendKey drives one keypress through Update.
func sendKey(t *testing.T, m *Model, s string) tea.Cmd {
	t.Helper()
	var key tea.KeyMsg
	switch s {
	case "enter":
		key = tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		key = tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		key = tea.KeyMsg{Type: tea.KeyTab}
	default:
		key = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
	model, cmd := m.Update(key)
	*m = *model.(*Model)
	// Run submitted filesystem operations to completion for tests that
	// exercise the settled state of a prompt.
	if cmd != nil && (m.targetSaving || m.clearing || m.fixtureSaving) {
		_, cmd = m.Update(cmd())
	}
	return cmd
}

func TestCopyCurlWarnsForBinaryBody(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/hooks/binary", "a\x00b")})
	sendKey(t, m, "c")
	if m.toast == nil || m.toast.kind != toastWarn || !strings.Contains(m.toast.text, "binary body (3 bytes)") {
		t.Fatalf("expected a binary body warning, got %+v", m.toast)
	}
}

func TestBootRendersFrame(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/hooks/github", `{"a":1}`)})
	view := m.View()

	for _, want := range []string{"hookline", "listening", "/hooks/github"} {
		if !strings.Contains(view, want) {
			t.Errorf("boot view missing %q", want)
		}
	}
	assertFrameFits(t, view, m.width, m.height)
}

func TestEmptyStateShowsCurl(t *testing.T) {
	m := newTestApp(t, nil)
	view := m.View()
	if !strings.Contains(view, "waiting for webhooks") {
		t.Error("empty state missing waiting copy")
	}
	if !strings.Contains(view, "curl -X POST http://127.0.0.1:4040/test") {
		t.Error("empty state missing curl example")
	}
}

func TestLiveDeliveryAppears(t *testing.T) {
	m := newTestApp(t, nil)
	d := testDelivery("POST", "/stripe/events", `{"type":"payment"}`)
	model, _ := m.Update(CaptureEvent{Delivery: d})
	*m = *model.(*Model)
	if len(m.items) != 1 {
		t.Fatalf("items = %d, want 1", len(m.items))
	}
	if !m.list.unread[d.ID] {
		t.Error("new delivery should be marked unread")
	}
	if !strings.Contains(m.View(), "/stripe/events") {
		t.Error("new delivery path missing from view")
	}
}

func TestNavigationMovesSelection(t *testing.T) {
	a := testDelivery("POST", "/a", `{}`)
	b := testDelivery("GET", "/b", `{}`)
	m := newTestApp(t, []delivery.Delivery{a, b}) // newest first: b, a

	if m.list.selectedID != b.ID {
		t.Fatalf("initial selection = %s, want newest", m.list.selectedID)
	}
	sendKey(t, m, "j")
	if m.list.selectedID != a.ID {
		t.Errorf("after j, selection = %s, want older item", m.list.selectedID)
	}
	sendKey(t, m, "k")
	if m.list.selectedID != b.ID {
		t.Errorf("after k, selection = %s, want newest again", m.list.selectedID)
	}
	// Selecting an item clears its unread flag.
	if m.list.unread[b.ID] {
		t.Error("unread flag should clear on selection")
	}
}

func TestSearchFilters(t *testing.T) {
	a := testDelivery("POST", "/github", `{"x":"github hook"}`)
	b := testDelivery("GET", "/health", `{}`)
	m := newTestApp(t, []delivery.Delivery{a, b})

	sendKey(t, m, "/")
	if m.mode != modeSearch {
		t.Fatal("slash should open search")
	}
	for _, r := range "github" {
		sendKey(t, m, string(r))
	}
	if got := len(m.visible()); got != 1 {
		t.Errorf("visible after filter = %d, want 1", got)
	}
	sendKey(t, m, "enter")
	if m.mode != modeNormal || m.search != "github" {
		t.Error("enter should commit search and return to normal mode")
	}
	sendKey(t, m, "esc") // esc in normal mode clears filters
	if got := len(m.visible()); got != 2 {
		t.Errorf("esc should clear filter, visible = %d", got)
	}
}

func TestMethodFilterCycles(t *testing.T) {
	a := testDelivery("POST", "/github", `{}`)
	b := testDelivery("GET", "/health", `{}`)
	m := newTestApp(t, []delivery.Delivery{a, b})

	sendKey(t, m, "f") // GET first in cycle
	if got := len(m.visible()); got != 1 {
		t.Errorf("visible = %d, want 1 (GET only)", got)
	}
	if m.visible()[0].Method != "GET" {
		t.Errorf("filtered item = %s, want GET", m.visible()[0].Method)
	}
	sendKey(t, m, "esc")
	if got := len(m.visible()); got != 2 {
		t.Errorf("esc should clear filter, visible = %d", got)
	}
}

func TestTabSwitchesFocusAndDetailHints(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/p", `{"k":1}`)})
	sendKey(t, m, "tab")
	if m.focus != focusDetail {
		t.Fatal("tab should focus detail")
	}
	if !strings.Contains(m.View(), "tabs") {
		t.Error("detail hints missing after tab")
	}
	sendKey(t, m, "tab")
	if m.focus != focusList {
		t.Error("second tab should return to list")
	}
}

func TestHelpOverlayToggles(t *testing.T) {
	m := newTestApp(t, nil)
	sendKey(t, m, "?")
	if m.mode != modeHelp {
		t.Fatal("? should open help")
	}
	view := m.View()
	for _, want := range []string{"navigate", "replay and export", "replay selected", "quit"} {
		if !strings.Contains(view, want) {
			t.Errorf("help overlay missing %q", want)
		}
	}
	assertFrameFits(t, view, m.width, m.height)
	sendKey(t, m, "esc")
	if m.mode != modeNormal {
		t.Error("esc should close help")
	}
}

func TestConfirmClear(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/x", `{}`)})
	sendKey(t, m, "x")
	if m.mode != modeConfirm {
		t.Fatal("x should ask for confirmation")
	}
	sendKey(t, m, "n")
	if len(m.items) != 1 {
		t.Error("n should cancel the clear")
	}
	sendKey(t, m, "x")
	sendKey(t, m, "y")
	if len(m.items) != 0 {
		t.Error("y should clear items")
	}
}

func TestReplayWithoutTargetWarns(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/p", `{}`)})
	cmd := sendKey(t, m, "r")
	if cmd == nil {
		t.Fatal("r should produce a toast command")
	}
	if m.toast == nil || !strings.Contains(m.toast.text, "replay target") {
		t.Errorf("expected no-target warning toast, got %+v", m.toast)
	}
}

func TestTargetPromptRejectsQueryAndKeepsPreviousTarget(t *testing.T) {
	m := newTestApp(t, nil)
	m.target = "http://localhost:3000/api"
	var saved bool
	m.cfg.TargetSave = func(string) error { saved = true; return nil }
	sendKey(t, m, "t")
	m.input = newInput("target", "http://localhost:3000/api?tenant=demo")
	sendKey(t, m, "enter")
	if m.mode != modeTarget || m.target != "http://localhost:3000/api" || saved {
		t.Fatal("invalid input should stay editable without replacing the saved target")
	}
	if m.toast == nil || !strings.Contains(m.toast.text, "without a query or fragment") {
		t.Fatal("target prompt should explain why the URL was rejected")
	}
}

func TestClearingReplayTargetPersistsEmptyValue(t *testing.T) {
	m := newTestApp(t, nil)
	m.target = "https://example.test"
	saved := m.target
	m.cfg.TargetSave = func(target string) error { saved = target; return nil }
	sendKey(t, m, "t")
	m.input = newInput("target", "")
	sendKey(t, m, "enter")
	if m.target != "" || saved != "" || m.mode != modeNormal {
		t.Fatalf("clear left target %q, saved target %q and mode %v", m.target, saved, m.mode)
	}
}

func TestFailedTargetSaveKeepsActiveTargetAndInput(t *testing.T) {
	m := newTestApp(t, nil)
	m.target = "http://localhost:3000"
	sendKey(t, m, "t")
	const nextTarget = "http://localhost:3001"
	m.input = newInput("target", nextTarget)
	m.cfg.TargetSave = func(string) error { return errors.New("disk full") }
	sendKey(t, m, "enter")
	if m.mode != modeTarget || m.target != "http://localhost:3000" || m.input.Value() != nextTarget {
		t.Fatal("failed save should preserve both the active target and the editable input")
	}
	if m.toast == nil || m.toast.kind != toastBad || m.toast.text != "disk full" {
		t.Fatal("failed save should display the underlying error")
	}
	m.cfg.TargetSave = func(string) error { return nil }
	sendKey(t, m, "enter")
	if m.target != nextTarget || m.mode != modeNormal {
		t.Fatal("retry should apply the target after a successful save")
	}
}

func TestReplayRoundTrip(t *testing.T) {
	var gotReq *http.Request
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReq = r
		gotBody = make([]byte, r.ContentLength)
		_, _ = r.Body.Read(gotBody)
		w.WriteHeader(201)
	}))
	defer srv.Close()

	in := testDelivery("POST", "/hooks/github", `{"z":9}`)
	in.Headers["X-Test"] = []string{"yes"}
	m := newTestApp(t, []delivery.Delivery{in})
	sendKey(t, m, "t")
	for _, r := range srv.URL {
		sendKey(t, m, string(r))
	}
	sendKey(t, m, "enter")

	cmd := sendKey(t, m, "r")
	msg := cmd() // perform the HTTP call synchronously
	model, _ := m.Update(msg)
	*m = *model.(*Model)

	if gotReq == nil {
		t.Fatal("replay never reached the target")
	}
	if gotReq.URL.Path != "/hooks/github" {
		t.Errorf("replay path = %s", gotReq.URL.Path)
	}
	if gotReq.Header.Get("X-Test") != "yes" {
		t.Error("custom header not forwarded")
	}
	if string(gotBody) != `{"z":9}` {
		t.Errorf("replay body = %q", string(gotBody))
	}
	if m.toast == nil || !strings.Contains(m.toast.text, "201") {
		t.Errorf("toast should report 201, got %+v", m.toast)
	}
}

func TestEditorDoneEntersDiffAndCanReturnToDraft(t *testing.T) {
	in := testDelivery("POST", "/hooks/x", `{"count":1}`)
	m := newTestApp(t, []delivery.Delivery{in})

	msg := editorDoneMsg{d: in, body: []byte(`{"count":2}`)}
	model, _ := m.Update(msg)
	*m = *model.(*Model)

	if m.mode != modeDiff || m.pending == nil {
		t.Fatal("edited body should enter diff review")
	}
	view := m.View()
	if !strings.Contains(view, "diff review") {
		t.Error("diff view not rendered")
	}
	assertFrameFits(t, view, m.width, m.height)

	sendKey(t, m, "esc")
	if m.mode != modeNormal || m.pending == nil {
		t.Fatal("esc should leave the diff with the edit intact")
	}
	sendKey(t, m, "d")
	if m.mode != modeDiff {
		t.Fatal("d should reopen the draft")
	}
	sendKey(t, m, "D")
	sendKey(t, m, "y")
	if m.mode != modeNormal || m.pending != nil {
		t.Fatal("discard confirmation should remove the draft")
	}
}

func TestDiffReviewScrollsToEditsBelowFirstPage(t *testing.T) {
	before := strings.Repeat("unchanged\n", 50)
	in := testDelivery("POST", "/hook", before+"old value")
	m := newTestApp(t, []delivery.Delivery{in})
	m.Update(editorDoneMsg{d: in, body: []byte(before + "new value")})
	if strings.Contains(m.bodyView(), "+new value") {
		t.Fatal("test edit should start below the first page")
	}
	for range 3 {
		sendKey(t, m, "pgdown")
		m.bodyView()
	}
	if view := m.bodyView(); !strings.Contains(view, "+new value") || !strings.Contains(view, "diff review") {
		t.Fatal("paging should reveal the edit and keep the title visible")
	}
	for range 3 {
		sendKey(t, m, "pgup")
	}
	if !strings.Contains(m.bodyView(), "--- received") {
		t.Fatal("paging up should return to the start of the review")
	}
}

func TestDiffReviewBlocksAnOversizedDiff(t *testing.T) {
	in := testDelivery("POST", "/hook", "before")
	m := newTestApp(t, []delivery.Delivery{in})
	m.target = "http://localhost:3000"
	m.Update(editorDoneMsg{d: in, body: []byte(strings.Repeat("after\n", maxDiffLines+1))})
	if !strings.Contains(m.bodyView(), "Replay unavailable") || strings.Contains(m.hints(), "send edited") {
		t.Fatal("oversized reviews should explain that replay is unavailable")
	}
	sendKey(t, m, "s")
	if m.mode != modeDiff || m.pending == nil || m.toast == nil || !strings.Contains(m.toast.text, "diff too large") {
		t.Fatal("send should leave an oversized draft in review with an explanation")
	}
}

func TestDiffReviewShowsTrailingNewlineChanges(t *testing.T) {
	in := testDelivery("POST", "/hook", "value")
	m := newTestApp(t, []delivery.Delivery{in})
	m.Update(editorDoneMsg{d: in, body: []byte("value\n")})
	if !strings.Contains(m.diffView(), "\n│+") {
		t.Fatal("adding a trailing newline should appear as an added line")
	}
}

func TestDiffReviewEscapesControlsInEveryLineType(t *testing.T) {
	m := newTestApp(t, nil)
	view, _ := renderDiff(m.st, []byte("context\a\nold\u009b"), []byte("context\a\nnew\xff"), 72)
	if !strings.Contains(view, ` context\x07`) || !strings.Contains(view, `-old\x9b`) || !strings.Contains(view, `+new\xff`) {
		t.Fatalf("diff should show printable escapes: %q", view)
	}
	if strings.ContainsAny(view, "\a\u009b") || strings.Contains(view, "\xff") {
		t.Fatalf("diff emitted raw control or invalid UTF-8: %q", view)
	}
}

func TestDiffValidationPreservesDraftWhileSettingTarget(t *testing.T) {
	in := testDelivery("POST", "/hook", `{"before":true}`)
	m := newTestApp(t, []delivery.Delivery{in})
	m.Update(editorDoneMsg{d: in, body: []byte(`{"after":true}`)})
	draft := m.pending
	sendKey(t, m, "s")
	if m.mode != modeDiff || m.pending != draft || m.toast == nil || !strings.Contains(m.toast.text, "no replay target") {
		t.Fatal("missing target should preserve the draft and explain the problem")
	}
	sendKey(t, m, "t")
	sendKey(t, m, "esc")
	if m.mode != modeDiff || m.pending != draft {
		t.Fatal("canceling target entry should return to the same draft")
	}
	sendKey(t, m, "t")
	m.input = newInput("target", "http://localhost:3000")
	sendKey(t, m, "enter")
	if m.mode != modeDiff || m.pending != draft {
		t.Fatal("saving a target should return to the same draft")
	}
	m.cfg.SignProvider = "stripe"
	sendKey(t, m, "s")
	if m.mode != modeDiff || m.pending != draft || m.toast == nil || !strings.Contains(m.toast.text, "HOOKLINE_SIGN_SECRET") {
		t.Fatal("missing secret should preserve the draft and explain the problem")
	}
	m.cfg.SignSecret = "test-secret"
	if cmd := sendKey(t, m, "s"); cmd == nil || m.mode != modeNormal || m.pending != nil {
		t.Fatal("valid submission should schedule replay and consume the draft")
	}
}

func TestTruncatedCaptureCannotReplayOrExportAfterEditing(t *testing.T) {
	in := testDelivery("POST", "/hooks/x", `{"count":`)
	in.Truncated = true
	m := newTestApp(t, []delivery.Delivery{in})
	m.target = "http://localhost:3000"

	sendKey(t, m, "c")
	if m.toast == nil || !strings.Contains(m.toast.text, "before exporting cURL") {
		t.Fatal("copy should explain why export is unavailable")
	}
	m.toast = nil
	m.Update(editorDoneMsg{d: in, body: []byte(`{"count":2}`)})
	if m.pending == nil || !m.pending.next.Truncated {
		t.Fatal("edit should retain the truncation flag")
	}
	if view := m.View(); !strings.Contains(view, "Replay unavailable") || strings.Contains(view, "send edited") {
		t.Fatal("diff should warn about truncation and hide the send hint")
	}
	sendKey(t, m, "s")
	if m.toast == nil || !strings.Contains(m.toast.text, "before replaying") {
		t.Fatal("send should explain why replay is unavailable")
	}
}

func TestNarrowLayoutStacks(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/p", `{"k":"v"}`)})
	model, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	*m = *model.(*Model)
	if m.splitPanes() {
		t.Fatal("80 columns should stack panes")
	}
	view := m.View()
	if !strings.Contains(view, "/p") {
		t.Error("list rows missing in stacked layout")
	}
	assertFrameFits(t, view, 80, 24)
}

// assertFrameFits is the layout invariant: every rendered line fits the
// terminal width, and the frame is exactly height lines tall — no scroll
// jitter, no overflow, at any theme.
func assertFrameFits(t *testing.T, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) != height {
		t.Errorf("frame height = %d lines, want %d", len(lines), height)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w > width {
			t.Errorf("line %d width %d exceeds terminal width %d: %q", i, w, width, truncateForLog(line))
		}
	}
}

func truncateForLog(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

func TestHumanSize(t *testing.T) {
	cases := []struct {
		n    int
		want string
	}{
		{0, "0B"}, {512, "512B"}, {2048, "2.0K"}, {3 * 1024 * 1024, "3.0M"},
	}
	for _, c := range cases {
		if got := humanSize(c.n); got != c.want {
			t.Errorf("humanSize(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestFormPairsPreservesOrderAndRepeats(t *testing.T) {
	pairs := formPairs([]byte("a=1&b=two+words&a=3&k="))
	want := [][2]string{{"a", "1"}, {"b", "two words"}, {"a", "3"}, {"k", ""}}
	if len(pairs) != len(want) {
		t.Fatalf("pairs = %v, want %v", pairs, want)
	}
	for i := range want {
		if pairs[i] != want[i] {
			t.Errorf("pair %d = %v, want %v", i, pairs[i], want[i])
		}
	}
}

func TestLineDiff(t *testing.T) {
	old := "same\nremoved\nkept"
	newS := "same\nkept\nadded"
	diff := lineDiff(strings.Split(old, "\n"), strings.Split(newS, "\n"))
	var adds, dels int
	for _, l := range diff {
		switch l.kind {
		case '+':
			adds++
		case '-':
			dels++
		}
	}
	if adds != 1 || dels != 1 {
		t.Errorf("diff adds=%d dels=%d, want 1/1 (diff: %v)", adds, dels, diff)
	}
}

func TestInputUpdate(t *testing.T) {
	in := newInput("find", "")
	in.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ab")})
	in.Update(tea.KeyMsg{Type: tea.KeySpace})
	in.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if in.Value() != "ab c" {
		t.Errorf("value = %q, want %q", in.Value(), "ab c")
	}
	in.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if in.Value() != "ab " {
		t.Errorf("after backspace = %q", in.Value())
	}
	submit, _ := in.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !submit {
		t.Error("enter should submit")
	}
}

func TestTabNumber(t *testing.T) {
	for s, want := range map[string]int{"1": 1, "4": 4} {
		if got, ok := tabNumber(s); !ok || got != want {
			t.Errorf("tabNumber(%q) = %d,%v", s, got, ok)
		}
	}
	if _, ok := tabNumber("9"); ok {
		t.Error("tabNumber(9) should not match")
	}
}

func TestDetailTabSwitching(t *testing.T) {
	in := testDelivery("POST", "/p", `{"a":1}`)
	in.Headers["X-Tag"] = []string{"secret"}
	m := newTestApp(t, []delivery.Delivery{in})
	sendKey(t, m, "tab")
	view := m.View()
	if !strings.Contains(view, `"a"`) {
		t.Error("body tab should show JSON")
	}
	sendKey(t, m, "2")
	view = m.View()
	if !strings.Contains(view, "X-Tag") {
		t.Error("headers tab should show headers")
	}
	sendKey(t, m, "l") // wrap around eventually reaches body again
	if m.detail.tab < 0 || m.detail.tab > 3 {
		t.Errorf("tab index out of range: %d", m.detail.tab)
	}
}

// --- regression tests from the independent review ---

func TestFilterAfterDeepScrollDoesNotBlankList(t *testing.T) {
	// 40 deliveries, scrolled to the bottom, then filter: the list pane
	// must still render rows (stale-offset clamp).
	var initial []delivery.Delivery
	for i := 0; i < 40; i++ {
		initial = append(initial, testDelivery("POST", fmt.Sprintf("/item/%02d", i), `{}`))
	}
	m := newTestApp(t, initial)
	sendKey(t, m, "G") // jump to bottom
	sendKey(t, m, "f") // GET filter → zero matches in a POST-only list
	view := m.View()
	if !strings.Contains(view, "no deliveries match") {
		t.Error("empty filtered list should render the no-match state, not a blank pane")
	}
	sendKey(t, m, "esc")
	sendKey(t, m, "G")
	sendKey(t, m, "/")
	for _, r := range "item/39" {
		sendKey(t, m, string(r))
	}
	view = m.View()
	if !strings.Contains(view, "/item/39") {
		t.Error("deep-scroll + search should still show the matching row")
	}
}

func TestSearchEscClearsFilter(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/keep", `{}`)})
	sendKey(t, m, "/")
	for _, r := range "nomatch" {
		sendKey(t, m, string(r))
	}
	sendKey(t, m, "esc") // hint promises esc clears
	if m.search != "" {
		t.Errorf("search = %q after esc, want cleared", m.search)
	}
	if got := len(m.visible()); got != 1 {
		t.Errorf("visible after esc = %d, want 1", got)
	}
}

func TestMouseIgnoredInOverlayModes(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/p", `{}`)})
	before := m.list.selectedID
	sendKey(t, m, "?")
	m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, X: 2, Y: 4})
	if m.list.selectedID != before {
		t.Error("click in help overlay must not move the list selection")
	}
}

func TestClickSelectsRowInListPaneOnly(t *testing.T) {
	a := testDelivery("POST", "/first", `{}`)
	b := testDelivery("GET", "/second", `{}`)
	m := newTestApp(t, []delivery.Delivery{a, b})
	y := m.listFirstY()
	m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, X: 5, Y: y + 1})
	if m.list.selectedID != a.ID {
		t.Fatalf("click on the second list row selected %q instead of %q", m.list.selectedID, a.ID)
	}
	// Click far right (detail pane) — must be ignored.
	detailSide := m.listWidth() + 10
	m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, X: detailSide, Y: y})
	if m.list.selectedID != a.ID {
		t.Error("inspector click changed the selected delivery")
	}
}

func TestCopyEmitsOSC52ViaView(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/p", `{"x":1}`)})
	cmd := sendKey(t, m, "c")
	msg := cmd() // produces oscMsg
	model, _ := m.Update(msg)
	m2 := model.(*Model)
	view := m2.View()
	if !strings.Contains(view, "\x1b]52;c;") {
		t.Error("view should carry the OSC52 sequence once issued")
	}
}

func TestSearchMatchesBodyWithinCap(t *testing.T) {
	in := testDelivery("POST", "/big", `{"needle":"here"}`)
	m := newTestApp(t, []delivery.Delivery{in})
	m.search = "needle"
	m.visibleDirty = true
	if got := len(m.visible()); got != 1 {
		t.Errorf("body search failed, visible=%d", got)
	}
	// Haystack built once and reused.
	if h := m.haystack(m.items[0]); !strings.Contains(h, "needle") {
		t.Error("haystack missing body text")
	}
}

// --- running byte counter + cache eviction (leak fixes) ---

func TestNewSeedsSessionBytes(t *testing.T) {
	// The counter must start consistent with the initial history, or the
	// cap enforcement drifts from the first delivery on.
	initial := []delivery.Delivery{
		testDelivery("POST", "/a", strings.Repeat("x", 100)),
		testDelivery("GET", "/b", strings.Repeat("y", 50)),
	}
	m := newTestApp(t, initial)
	if m.sessionBytes != 150 {
		t.Errorf("New seeded counter = %d, want 150", m.sessionBytes)
	}
	if m.sessionBytes != sessionBytes(m.items) {
		t.Errorf("counter %d diverges from body sum %d", m.sessionBytes, sessionBytes(m.items))
	}
}

func TestClearReleasesStartupHistoryReferences(t *testing.T) {
	d := testDelivery("POST", "/startup", strings.Repeat("x", 1<<20))
	m := newTestApp(t, []delivery.Delivery{d})
	if len(m.visible()) != 1 || m.cfg.Initial != nil {
		t.Fatal("startup payload should only be retained in active history and its view cache")
	}
	sendKey(t, m, "x")
	sendKey(t, m, "y")
	if m.items != nil || m.visibleItems != nil || m.cfg.Initial != nil || m.sessionBytes != 0 {
		t.Fatal("clearing should release all retained startup delivery references")
	}
}

func TestEmptyDeliveryBurstKeepsBoundedNewestHistory(t *testing.T) {
	m := newTestApp(t, nil)
	const total = 10000
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("empty-%d", i)
		m.Update(CaptureEvent{Delivery: delivery.Delivery{ID: id}})
	}
	if len(m.items) != maxSessionItems || m.sessionBytes != 0 || len(m.list.unread) != maxSessionItems {
		t.Fatalf("retained %d items, %d bytes and %d unread markers", len(m.items), m.sessionBytes, len(m.list.unread))
	}
	for i, d := range m.items {
		if want := fmt.Sprintf("empty-%d", total-1-i); d.ID != want {
			t.Fatalf("item %d = %q, want %q", i, d.ID, want)
		}
	}
}

func TestFrameFitsLongFieldsAndTinyTerminal(t *testing.T) {
	query := strings.Repeat("q", 150)
	d := testDelivery("POST", "/"+strings.Repeat("path", 40), query)
	m := newTestApp(t, []delivery.Delivery{d})
	m.search = query
	for _, size := range [][2]int{{120, 30}, {50, 22}, {24, 8}, {2, 1}, {1, 4}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		assertFrameFits(t, m.View(), size[0], size[1])
	}
	m.Update(editorDoneMsg{d: d, body: []byte("edited")})
	for _, size := range [][2]int{{24, 8}, {30, 10}, {2, 1}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		assertFrameFits(t, m.View(), size[0], size[1])
	}
}

func TestStatusLineDisplaysSingleVersionPrefix(t *testing.T) {
	m := newTestApp(t, nil)
	m.cfg.Version = "v0.1.4"
	if line := m.statusLine(); !strings.Contains(line, "v0.1.4") || strings.Contains(line, "vv0.1.4") {
		t.Fatalf("status line has an incorrect version label: %q", line)
	}
}

func TestSessionBytesTracksRunningCounter(t *testing.T) {
	m := newTestApp(t, nil)
	bodies := []string{`{"i":1}`, strings.Repeat("x", 512), `{"pad":"` + strings.Repeat("y", 100) + `"}`}
	var want int
	for i, b := range bodies {
		d := testDelivery("POST", fmt.Sprintf("/c/%d", i), b)
		model, _ := m.Update(CaptureEvent{Delivery: d})
		*m = *model.(*Model)
		want += len(d.Body)
		if m.sessionBytes != want {
			t.Fatalf("counter after delivery %d = %d, want %d", i, m.sessionBytes, want)
		}
		// The running counter must never diverge from the actual sum.
		if m.sessionBytes != sessionBytes(m.items) {
			t.Errorf("counter %d diverges from body sum %d", m.sessionBytes, sessionBytes(m.items))
		}
	}
}

func TestEditorDoneDoesNotTouchSessionBytes(t *testing.T) {
	// Edited copies go to the diff review, never into items: no accounting.
	in := testDelivery("POST", "/p", `{"a":1}`)
	m := newTestApp(t, []delivery.Delivery{in})
	before := m.sessionBytes
	msg := editorDoneMsg{d: in, body: []byte(`{"a":2}`)}
	model, _ := m.Update(msg)
	*m = *model.(*Model)
	if len(m.items) != 1 {
		t.Fatalf("items = %d, want 1 (edited copy must not enter items)", len(m.items))
	}
	if m.sessionBytes != before {
		t.Errorf("counter = %d, want unchanged %d", m.sessionBytes, before)
	}
}

func TestEvictOldDropsCachesWithOldest(t *testing.T) {
	m := newTestApp(t, nil)
	var ids []string // newest first, matching items order
	for i := 0; i < 3; i++ {
		d := testDelivery("POST", fmt.Sprintf("/e/%d", i), fmt.Sprintf(`{"i":%d}`, i))
		model, _ := m.Update(CaptureEvent{Delivery: d})
		*m = *model.(*Model)
		ids = append([]string{d.ID}, ids...)
	}
	// Warm every per-delivery cache for all three.
	for _, it := range m.items {
		m.haystack(it)
		if !m.detail.prettyJSON(it).valid {
			t.Fatalf("body %q should parse as JSON", it.Body)
		}
		m.list.markUnread(it.ID)
	}
	m.rememberReplayOutcome(ids[2], replayInfo{target: "http://127.0.0.1:9999"})
	if len(m.searchCache) != 3 || len(m.detail.prettyCache) != 3 || len(m.list.unread) != 3 || len(m.replayByID) != 1 {
		t.Fatalf("cache setup incomplete: search=%d pretty=%d unread=%d replay=%d",
			len(m.searchCache), len(m.detail.prettyCache), len(m.list.unread), len(m.replayByID))
	}

	// maxSessionBytes is 256 MiB — driving it with real bodies would
	// allocate a quarter gigabyte in a unit test, so (like
	// TestProbeEvictionKeepsAtLeastOne) fabricate an over-cap counter
	// sized to evict exactly the oldest delivery (ids[2], items tail).
	oldest := m.items[len(m.items)-1]
	if oldest.ID != ids[2] {
		t.Fatalf("items order changed: oldest = %s, want %s", oldest.ID, ids[2])
	}
	m.sessionBytes = maxSessionBytes + len(oldest.Body)
	m.evictOld()

	if len(m.items) != 2 || m.items[0].ID != ids[0] || m.items[1].ID != ids[1] {
		t.Fatalf("after eviction items = [%s %s], want [%s %s]",
			m.items[0].ID, m.items[1].ID, ids[0], ids[1])
	}
	if m.sessionBytes != maxSessionBytes {
		t.Errorf("counter after eviction = %d, want %d (exactly one body subtracted)",
			m.sessionBytes, maxSessionBytes)
	}
	if _, ok := m.searchCache[ids[2]]; ok {
		t.Error("searchCache kept the evicted delivery's haystack")
	}
	if m.list.unread[ids[2]] {
		t.Error("list.unread kept the evicted delivery's mark")
	}
	if _, ok := m.detail.prettyCache[ids[2]]; ok {
		t.Error("prettyCache kept the evicted delivery's entry")
	}
	if _, ok := m.replayByID[ids[2]]; ok {
		t.Error("replayByID kept the evicted delivery's outcome")
	}
	if len(m.replayOrder) != 0 {
		t.Errorf("replayOrder kept the evicted delivery: %v", m.replayOrder)
	}
	// Surviving deliveries keep their entries.
	if _, ok := m.searchCache[ids[1]]; !ok {
		t.Error("searchCache lost the surviving delivery's haystack")
	}
	if _, ok := m.detail.prettyCache[ids[1]]; !ok {
		t.Error("prettyCache lost the surviving delivery's entry")
	}
}

func TestEvictOldKeepsLastItemOverCap(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/only", `{"a":1}`)})
	m.sessionBytes = maxSessionBytes + 1 // fabricated: over cap with one item
	m.evictOld()
	if len(m.items) != 1 {
		t.Errorf("evictOld left %d items, want 1 (loop guard)", len(m.items))
	}
}

func TestConfirmClearResetsCounterAndCaches(t *testing.T) {
	in := testDelivery("POST", "/p", `{"a":1}`)
	m := newTestApp(t, []delivery.Delivery{in})
	d := testDelivery("POST", "/q", strings.Repeat("x", 32))
	model, _ := m.Update(CaptureEvent{Delivery: d})
	*m = *model.(*Model)
	m.haystack(m.items[0])
	m.rememberReplayOutcome(in.ID, replayInfo{target: "http://127.0.0.1:9999"})
	if m.sessionBytes == 0 {
		t.Fatal("counter should be positive before the clear")
	}

	sendKey(t, m, "x")
	sendKey(t, m, "y") // confirm
	if len(m.items) != 0 {
		t.Fatalf("items after clear = %d, want 0", len(m.items))
	}
	if m.sessionBytes != 0 {
		t.Errorf("counter after clear = %d, want 0", m.sessionBytes)
	}
	if len(m.list.unread) != 0 {
		t.Errorf("unread after clear = %d entries, want 0", len(m.list.unread))
	}
	if len(m.searchCache) != 0 || len(m.detail.prettyCache) != 0 || len(m.replayByID) != 0 {
		t.Errorf("caches not emptied on clear: search=%d pretty=%d replay=%d",
			len(m.searchCache), len(m.detail.prettyCache), len(m.replayByID))
	}
	if len(m.replayOrder) != 0 {
		t.Errorf("replayOrder retained history after clear: %v", m.replayOrder)
	}
}

// --- dropped-counter observability ---

func TestDroppedCounterShowsInStatusLine(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/p", `{}`)})
	if strings.Contains(m.View(), "dropped") {
		t.Error("nil counter must not render a dropped notice")
	}
	var dropped atomic.Int64
	m.cfg.Dropped = &dropped
	if strings.Contains(m.View(), "dropped") {
		t.Error("zero drops must not render a dropped notice")
	}
	dropped.Store(2)
	view := m.View()
	if !strings.Contains(view, "2 dropped") {
		t.Error("status line should show the live drop count")
	}
	assertFrameFits(t, view, m.width, m.height)
	dropped.Store(0)
	if strings.Contains(m.View(), "dropped") {
		t.Error("counter must be re-read every frame, not cached")
	}
}
