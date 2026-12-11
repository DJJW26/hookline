package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestMethodPickerCapturedChoicesAndAll(t *testing.T) {
	var initial []delivery.Delivery
	for _, method := range []string{"GET", "HEAD", "OPTIONS", "CONNECT", "TRACE", "PROPFIND", "post"} {
		initial = append(initial, testDelivery(method, "/match", "{}"))
	}
	m := newTestApp(t, initial)
	m.search = "match"
	m.visibleDirty = true
	sendKey(t, m, "f")
	if m.mode != modeMethodPicker || !strings.Contains(m.View(), "Method filter") || !strings.Contains(m.hints(), "apply method") {
		t.Fatal("f did not open a discoverable picker")
	}
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "CONNECT", "TRACE", "PROPFIND"} {
		if !slices.Contains(m.methodCycle, method) {
			t.Errorf("picker missing %s", method)
		}
	}
	for range slices.Index(m.methodCycle, "PROPFIND") {
		sendKey(t, m, "down")
	}
	if len(m.visible()) != len(initial) {
		t.Fatal("highlighting a method changed the live filter")
	}
	sendKey(t, m, "enter")
	if got := m.visible(); len(got) != 1 || got[0].Method != "PROPFIND" || m.search != "match" {
		t.Fatal("custom method choice did not combine with existing search")
	}
	sendKey(t, m, "f")
	if m.methodPicker.selected != m.methodIdx {
		t.Fatal("reopened picker did not highlight the active method")
	}
	sendKey(t, m, "g")
	sendKey(t, m, "enter")
	if m.methodIdx != 0 || m.search != "match" || len(m.visible()) != len(initial) {
		t.Fatal("All should reset only the method filter")
	}
}

func TestMethodPickerCancelPreservesWorkspaceAndDraft(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/selected", "{}")})
	m.search = "selected"
	m.visibleDirty = true
	d := *m.selection()
	p := &pendingEdit{orig: d, next: d}
	m.pending = p
	m.showDraft()
	id, focus := m.list.selectedID, m.focus
	sendKey(t, m, "f")
	sendKey(t, m, "j")
	sendKey(t, m, "G")
	sendKey(t, m, "r") // unrelated workspace actions are swallowed
	sendKey(t, m, "esc")
	if m.mode != modeDiff || m.pending != p || !m.draftVisible || m.focus != focus || m.list.selectedID != id || m.methodIdx != 0 || m.search != "selected" {
		t.Fatal("cancel changed draft, selection, focus, or active filters")
	}
}

func TestMethodPickerLiveCaptureChoicesAreStable(t *testing.T) {
	m := newTestApp(t, nil)
	sendKey(t, m, "f")
	sendKey(t, m, "down")
	choices := slices.Clone(m.methodCycle)
	m.Update(CaptureEvent{Delivery: testDelivery("PROPFIND", "/live", "{}")})
	if !slices.Equal(choices, m.methodCycle) || m.methodPicker.selected != 1 {
		t.Fatal("live capture moved picker choices")
	}
	sendKey(t, m, "esc")
	sendKey(t, m, "f")
	if !slices.Contains(m.methodCycle, "PROPFIND") {
		t.Fatal("reopening did not include live method")
	}
}

func TestMethodPickerCompactPagingAndSafeDisplay(t *testing.T) {
	var initial []delivery.Delivery
	for i := range 40 {
		initial = append(initial, testDelivery(fmt.Sprintf("X-%02d", i), "/", "{}"))
	}
	unsafe := "ZZ\x1b[31m\a\n\xff" + strings.Repeat("long", 80)
	initial = append(initial, testDelivery(unsafe, "/", "{}"))
	m := newTestApp(t, initial)
	sendKey(t, m, "f")
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 8})
	sendKey(t, m, "pgdown")
	if m.methodPicker.selected != m.methodPickerRows() {
		t.Fatal("Page Down did not move a visible page")
	}
	sendKey(t, m, "G")
	if m.methodPicker.selected != len(m.methodCycle)-1 {
		t.Fatal("last choice is unreachable")
	}
	for _, size := range [][2]int{{120, 30}, {40, 8}, {32, 8}, {2, 1}, {80, 24}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View()
		assertFrameFits(t, view, size[0], size[1])
		if strings.ContainsAny(view, "\x1b\a") || strings.Contains(view, "\xff") {
			t.Fatal("untrusted method reached terminal unescaped")
		}
	}
	sendKey(t, m, "esc")
	if m.mode != modeNormal {
		t.Fatal("could not close picker after resizing")
	}
}

func TestMethodPickerEscapeAfterTinyResize(t *testing.T) {
	m := newTestApp(t, nil)
	sendKey(t, m, "f")
	m.Update(tea.WindowSizeMsg{Width: 2, Height: 1})
	sendKey(t, m, "esc")
	if m.mode != modeNormal || m.methodPicker != nil {
		t.Fatal("Escape should close picker even without body space")
	}
}
