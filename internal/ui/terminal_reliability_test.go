package ui

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/style"
	tea "github.com/charmbracelet/bubbletea"
)

func TestLargeHeaderPreviewDefersAndRejectsOldTheme(t *testing.T) {
	d := testDelivery("POST", "/headers", "small")
	d.Headers["X-Large"] = []string{strings.Repeat("header", 12000)}
	m := newTestApp(t, []delivery.Delivery{d})
	cmd := sendKey(t, m, "2")
	if cmd == nil || !m.preview.running || !strings.Contains(m.View(), "Preparing preview") {
		t.Fatal("headers should prepare in a command even with a small body")
	}
	msg := cmd().(previewReadyMsg)
	m.applySettingsTheme(mustUITheme(t, "light"))
	_, next := m.Update(msg)
	if !m.preview.running || next == nil || !strings.Contains(m.View(), "Preparing preview") {
		t.Fatal("old theme must not populate current preview")
	}
	m.Update(next())
	if m.preview.running || strings.Contains(m.View(), "Preparing preview") {
		t.Fatal("current theme preview did not settle")
	}
}

func TestResponsePreviewUsesStableOutcomeKey(t *testing.T) {
	d := testDelivery("POST", "/response", "small")
	m := newTestApp(t, []delivery.Delivery{d})
	m.rememberReplayOutcome(d.ID, replayInfo{res: replay.Result{StatusCode: 200, Body: []byte(strings.Repeat("response", 10000))}})
	cmd := sendKey(t, m, "4")
	if cmd == nil || !m.preview.running {
		t.Fatal("large responses need asynchronous preparation")
	}
	m.Update(cmd())
	if m.preview.running || strings.Contains(m.View(), "Preparing preview") {
		t.Fatal("response result key must remain stable across replayFor copies")
	}
	m.rememberReplayOutcome(d.ID, replayInfo{res: replay.Result{StatusCode: 201, Body: []byte("replacement")}})
	m.Update(tea.KeyMsg{})
	if !strings.Contains(m.View(), "replacement") {
		t.Fatal("a newer outcome reused the old rendered response")
	}
}

func TestRenderedDiffWorkerIsBoundedAndRejectsResize(t *testing.T) {
	d := testDelivery("POST", "/diff", strings.Repeat("a", 40000))
	next := d
	next.Body = []byte(strings.Repeat("b", 40000))
	m := newTestApp(t, []delivery.Delivery{d})
	m.pending = &pendingEdit{orig: d, next: next}
	m.mode = modeDiff
	cmd := m.queueLargeDiff()
	if cmd == nil || m.queueLargeDiff() != nil {
		t.Fatal("only one rendered diff worker may run")
	}
	m.View()
	if m.pending.reviewLines != nil || m.pending.calculation != nil {
		t.Fatal("View populated the draft cache")
	}
	msg := cmd().(diffRenderedMsg)
	m.width += 10
	m.applyRenderedDiff(msg)
	if m.pending.reviewLines != nil {
		t.Fatal("old width diff was accepted")
	}
	cmd = m.queueLargeDiff()
	if cmd == nil {
		t.Fatal("latest width was not queued")
	}
	m.applyRenderedDiff(cmd().(diffRenderedMsg))
	if !m.pending.reviewable || len(m.pending.reviewLines) == 0 {
		t.Fatal("rendered diff did not settle")
	}
	old := m.pending
	m.pending = &pendingEdit{orig: d, next: next}
	cmd = m.queueLargeDiff()
	if cmd == nil {
		t.Fatal("new draft not queued")
	}
	m.pending = old
	m.applyRenderedDiff(cmd().(diffRenderedMsg))
	if m.pending != old {
		t.Fatal("obsolete draft replaced current draft")
	}
}

func TestExportWorkIsDeferredBoundedAndRejectsLostIntent(t *testing.T) {
	for _, kind := range []string{"fixture", "cURL", "body"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv(clipSeqEnv, "")
			d := testDelivery("POST", "/export", `{"hello":"world"}`)
			m := newTestApp(t, []delivery.Delivery{d})
			cmd := m.startExport(d, kind, m.cfg.ListenURL)
			if cmd == nil || !m.exportRunning || m.startExport(d, kind, m.cfg.ListenURL) == nil {
				t.Fatal("missing export worker / busy feedback")
			}
			msg := cmd().(exportReadyMsg)
			if msg.err != nil {
				t.Fatal(msg.err)
			}
			m.mode = modeSettings
			_, follow := m.finishExport(msg)
			if follow != nil || m.exportRunning {
				t.Fatal("export completion stole a newer overlay")
			}
			m.mode = modeNormal
			cmd = m.startExport(d, kind, m.cfg.ListenURL)
			msg = cmd().(exportReadyMsg)
			m.resetHistory(m.historyGeneration + 1)
			_, follow = m.finishExport(msg)
			if follow != nil {
				t.Fatal("cleared capture export was accepted")
			}
		})
	}
}

func TestExternalEditorReadRejectsOversizeWithoutReplacingDraft(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edited.txt")
	if err := os.WriteFile(path, bytes.Repeat([]byte{'a'}, maxDiffBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	body, err := readEditedFile(path, maxDiffBytes)
	if err == nil || body != nil {
		t.Fatal("oversized editor result was retained")
	}
	m := newTestApp(t, nil)
	d := testDelivery("POST", "/draft", "old")
	m.pending = &pendingEdit{orig: d, next: d}
	prior := m.pending
	m.applyEditorDone(editorDoneMsg{d: d, err: err, revision: m.editorRevision})
	if m.pending != prior {
		t.Fatal("rejected editor result discarded previous draft")
	}
}

func TestClipboardQuotedExecutable(t *testing.T) {
	if os.Getenv("HOOKLINE_TEST_CLIP_HELPER") == "1" {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(2)
		}
		if err := os.WriteFile(os.Getenv("HOOKLINE_TEST_CLIP_OUTPUT"), b, 0600); err != nil { // #nosec G703 -- The test subprocess receives a path in the parent test temporary directory.
			os.Exit(3)
		}
		os.Exit(0)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "clipboard with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, filepath.Base(exe))
	if err := os.WriteFile(target, raw, 0700); err != nil { // #nosec G306 G703 -- The executable is created in the test's temporary directory and needs the owner execute bit.
		t.Fatal(err)
	}
	output := filepath.Join(dir, "copied.txt")
	t.Setenv("HOOKLINE_TEST_CLIP_HELPER", "1")
	t.Setenv("HOOKLINE_TEST_CLIP_OUTPUT", output)
	msg := runExternalClip(`"`+target+`" -test.run=^TestClipboardQuotedExecutable$`, "copied body", "body")().(clipDoneMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	got, err := os.ReadFile(output)
	if err != nil || string(got) != "copied body" {
		t.Fatalf("clipboard received %q: %v", got, err)
	}
	if msg := runExternalClip(`"unterminated`, "body", "body")().(clipDoneMsg); msg.err == nil {
		t.Fatal("malformed clipboard command accepted")
	}
}

func mustUITheme(t *testing.T, id string) style.Theme {
	t.Helper()
	theme, err := style.Lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	return theme
}

func TestExternalClipboardWaitsForExportValidation(t *testing.T) {
	t.Setenv(clipSeqEnv, `"missing clipboard executable"`)
	d := testDelivery("POST", "/export", "body")
	m := newTestApp(t, []delivery.Delivery{d})
	msg := m.startExport(d, "body", "")().(exportReadyMsg)
	if msg.err != nil || msg.clipboard != nil || msg.text != "body" {
		t.Fatal("export preparation executed the external clipboard command")
	}
	m.resetHistory(m.historyGeneration + 1)
	if _, cmd := m.finishExport(msg); cmd != nil {
		t.Fatal("cleared export launched external clipboard")
	}
}

func TestDiffReviewExportsRetainTheirOrigin(t *testing.T) {
	t.Setenv(clipSeqEnv, "")
	d := testDelivery("POST", "/export", "body")
	m := newTestApp(t, []delivery.Delivery{d})
	m.pending = &pendingEdit{orig: d, next: d}
	m.mode = modeDiff
	msg := m.startExport(d, "body", "")().(exportReadyMsg)
	m.finishExport(msg)
	if !strings.Contains(m.pendingOSC, "\x1b]52;c;") {
		t.Fatal("diff review export was rejected")
	}
}
