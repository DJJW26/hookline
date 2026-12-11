package ui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
)

func TestEditorSettingsAndQuotedArguments(t *testing.T) {
	t.Setenv("EDITOR", "    ")
	t.Setenv("VISUAL", "code --wait")
	if command := resolveEditor(); command != "code --wait" {
		t.Fatalf("ignored VISUAL fallback: %q", command)
	}
	args, err := editorArgs(`"C:\Program Files\Editor\editor.exe" --wait 'two words' ""`)
	want := []string{`C:\Program Files\Editor\editor.exe`, "--wait", "two words", ""}
	if err != nil || !reflect.DeepEqual(args, want) {
		t.Fatalf("parsed editor command = %q, %v, want %q", args, err, want)
	}
	t.Setenv("EDITOR", `"unterminated`)
	m := newTestApp(t, nil)
	msg, ok := m.openEditor(testDelivery("POST", "/hook", "body"))().(editorDoneMsg)
	if !ok || msg.err == nil {
		t.Fatal("malformed editor command should report an error")
	}
}

func TestDeepJSONUsesBoundedPreview(t *testing.T) {
	raw := strings.Repeat("[", 1200) + "0" + strings.Repeat("]", 1200)
	d := testDelivery("POST", "/hook", raw)
	m := newTestApp(t, nil)
	view := m.detail.renderBodyTab(m.st, &d, 80)
	p := m.detail.prettyCache[d.ID]
	if !p.valid || !p.compact || len(p.text) > maxRenderBytes || !strings.Contains(view, "indentation exceeds") {
		t.Fatalf("unexpected preview: valid=%v compact=%v bytes=%d", p.valid, p.compact, len(p.text))
	}
	oversized := append([]byte{'"'}, []byte(strings.Repeat("é", maxRenderBytes))...)
	oversized = append(oversized, '"')
	p = previewJSON(oversized)
	if !p.valid || len(p.text) != maxRenderBytes-1 || strings.ToValidUTF8(p.text, "") != p.text {
		t.Fatalf("oversized preview split a rune or exceeded the limit: %d bytes", len(p.text))
	}
}

func TestEditedReplayCanBeRetriedAfterNetworkError(t *testing.T) {
	d := testDelivery("POST", "/hook", "original")
	m := newTestApp(t, []delivery.Delivery{d})
	m.target = "http://127.0.0.1:1234"
	attempts := 0
	m.cfg.Replay = func(_ context.Context, _ uint64, job replay.Job) replay.Outcome {
		d := job.Delivery
		attempts++
		if string(d.Body) != "edited" {
			t.Fatalf("unexpected replay body %q", d.Body)
		}
		if attempts == 1 {
			return replay.Outcome{Err: errors.New("connection refused")}
		}
		return replay.Outcome{Result: replay.Result{StatusCode: 202}}
	}
	m.Update(editorDoneMsg{d: d, body: []byte("edited")})
	cmd := sendKey(t, m, "s")
	if cmd == nil {
		t.Fatal("expected an edited send")
	}
	dup := sendKey(t, m, "r")
	if dup == nil || m.toast == nil || !strings.Contains(m.toast.text, "already in flight") {
		t.Fatal("edited replay should schedule exactly one send at a time")
	}
	m.Update(cmd())
	if m.mode != modeDiff || m.pending == nil || m.sendingEdit != nil {
		t.Fatal("failed replay should restore the edited draft")
	}
	cmd = sendKey(t, m, "s")
	if cmd == nil {
		t.Fatal("restored draft should be eligible for retry")
	}
	m.Update(cmd())
	if attempts != 2 || m.pending != nil || m.sendingEdit != nil || m.mode != modeNormal {
		t.Fatal("successful retry should close the draft")
	}
}

func TestReplayErrorStatusTakesPriorityOverLongTarget(t *testing.T) {
	m := newTestApp(t, nil)
	m.target = "http://127.0.0.1:1234/" + strings.Repeat("a", 80)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	m.Update(replayResultMsg{err: errors.New("connection refused")})
	if got := m.statusLine(); !strings.Contains(got, "connection refused") {
		t.Fatalf("target displaced error detail: %q", got)
	}
}

func TestInvalidTargetStaysInPromptWithoutSaving(t *testing.T) {
	m := newTestApp(t, nil)
	m.cfg.TargetSave = func(string) error {
		t.Fatal("invalid target reached persistence")
		return nil
	}
	sendKey(t, m, "t")
	sendKey(t, m, "https://")
	sendKey(t, m, "enter")
	if m.target != "" || m.mode != modeTarget || m.toast == nil || m.toast.kind != toastBad {
		t.Fatal("invalid target should leave the target prompt open with an error")
	}
}

func TestPageDownUsesShortLayoutVisibleRows(t *testing.T) {
	var initial []delivery.Delivery
	for range 12 {
		initial = append(initial, testDelivery("POST", "/hook", ""))
	}
	m := newTestApp(t, initial)
	m.Update(tea.WindowSizeMsg{Width: 46, Height: 9})
	if rows := m.listContentH(); rows != 3 {
		t.Fatalf("short list has %d navigable rows, want 3", rows)
	}
	sendKey(t, m, "pgdown")
	if m.selection().ID != m.visible()[3].ID {
		t.Fatal("Page Down did not move by the three visible rows")
	}
}
