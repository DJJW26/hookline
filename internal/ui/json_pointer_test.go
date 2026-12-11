package ui

import (
	"strings"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
	tea "github.com/charmbracelet/bubbletea"
)

func TestJSONPointerValue(t *testing.T) {
	for _, tc := range []struct{ name, body, pointer, want string }{
		{"root bytes", " \n{\"x\":1} \t", "", " \n{\"x\":1} \t"},
		{"nested", `{"Data":{"items":[{"ID":1.2300e+02}]}}`, "/Data/items/0/ID", "1.2300e+02"},
		{"string bytes", `{"x":"MiXeD\u0041\n\u001b"}`, "/x", `"MiXeD\u0041\n\u001b"`},
		{"object whitespace", `{"x": { "z" : [1, 2] }}`, "/x", `{ "z" : [1, 2] }`},
		{"escapes", `{"a/b":{"~key":{"":true}}}`, "/a~1b/~0key/", "true"},
		{"escaped key", `{"\u0049D":null}`, "/ID", "null"},
		{"numeric object key", `{"01":false}`, "/01", "false"},
		{"literal tilde escape", `{"~1":0}`, "/~01", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := jsonPointerValue([]byte(tc.body), tc.pointer)
			if err != nil || got != tc.want {
				t.Fatalf("value = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	for _, tc := range []struct{ body, pointer string }{
		{`{"x":`, "/x"}, {`{} {}`, ""}, {"{\"x\":\"\xff\"}", "/x"},
		{`{"x":1}`, "x"}, {`{"x":1}`, "#/x"}, {`{"x":1}`, "/x~"}, {`{"x":1}`, "/x~2"},
		{`{"x":1}`, "/X"}, {`{"x":1}`, "/x/a"}, {`null`, "/a"},
		{`[0]`, "/1"}, {`[0]`, "/01"}, {`[0]`, "/-"}, {`[0]`, "/+0"}, {`[0]`, "/"},
		{`[0]`, "/99999999999999999999999999"}, {`{"x":1,"x":2}`, "/x"},
		{`{"x":1,"\u0078":2}`, "/x"}, {`{"x":{},"other":1,"other":2}`, "/x"},
		{`{}`, strings.Repeat("/a", 129)}, {`{}`, "/" + strings.Repeat("a", 4096)},
	} {
		if got, err := jsonPointerValue([]byte(tc.body), tc.pointer); err == nil || got != "" {
			t.Errorf("accepted body %q pointer %q: %q, %v", tc.body, tc.pointer, got, err)
		}
	}
}

func TestJSONPointerCopyFlow(t *testing.T) {
	t.Setenv(clipSeqEnv, "")
	d := testDelivery("POST", "/pointer", `{"Data":[{"ID":"MiXeD\u0041"}]}`)
	m := newTestApp(t, []delivery.Delivery{d})
	sendKey(t, m, "J")
	if m.mode != modeJSONPointer || !strings.Contains(m.View(), "JSON Pointer") {
		t.Fatal("JSON Pointer shortcut did not open a discoverable prompt")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/Data/0/ID")})
	if m.input.Value() != "/Data/0/ID" || m.search != "" {
		t.Fatal("pointer typing dispatched workspace shortcuts or changed search")
	}
	cmd := sendKey(t, m, "enter")
	if cmd == nil || !m.exportRunning || m.pendingOSC != "" {
		t.Fatal("copy was not deferred")
	}
	msg := cmd().(exportReadyMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	m.Update(msg)
	if m.pendingOSC != string(osc52(`"MiXeD\u0041"`)) {
		t.Fatalf("clipboard = %q", m.pendingOSC)
	}
	if string(m.selection().Body) != string(d.Body) {
		t.Fatal("copy changed captured bytes")
	}
	for _, size := range [][2]int{{120, 30}, {40, 10}, {20, 6}, {2, 1}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.mode = modeJSONPointer
		assertFrameFits(t, m.View(), size[0], size[1])
	}
}

func TestJSONPointerCopyRejectsInvalidOrLostIntent(t *testing.T) {
	t.Setenv(clipSeqEnv, "missing clipboard executable")
	for _, tc := range []struct {
		body, pointer string
		truncated     bool
	}{
		{`{"x":1}`, "/missing", false}, {`{"x":1,"x":2}`, "/x", false},
		{`{"x":`, "/x", false}, {`{"x":1}`, "/x", true},
	} {
		d := testDelivery("POST", "/pointer", tc.body)
		d.Truncated = tc.truncated
		m := newTestApp(t, []delivery.Delivery{d})
		sendKey(t, m, "J")
		m.input.field.SetValue(tc.pointer)
		msg := sendKey(t, m, "enter")().(exportReadyMsg)
		if msg.err == nil || msg.clipboard != nil {
			t.Fatal("invalid selection prepared clipboard")
		}
		m.Update(msg)
		if m.toast == nil || m.pendingOSC != "" {
			t.Fatal("invalid selection did not report a safe error")
		}
	}
	d := testDelivery("POST", "/pointer", `{"x":1}`)
	for _, lose := range []string{"clear", "mode", "selection", "cancel"} {
		t.Run(lose, func(t *testing.T) {
			other := testDelivery("POST", "/other", `{}`)
			m := newTestApp(t, []delivery.Delivery{d, other})
			m.list.selectedID = d.ID
			sendKey(t, m, "J")
			m.input.field.SetValue("/x")
			if lose == "cancel" {
				if cmd := sendKey(t, m, "esc"); cmd != nil || m.mode != modeNormal || m.exportRunning {
					t.Fatal("cancel triggered export")
				}
				return
			}
			msg := sendKey(t, m, "enter")().(exportReadyMsg)
			if msg.err != nil || msg.clipboard != nil {
				t.Fatal("preparation executed external clipboard")
			}
			switch lose {
			case "clear":
				m.resetHistory(m.historyGeneration + 1)
			case "mode":
				m.mode = modeHelp
			case "selection":
				m.list.selectedID = other.ID
			}
			if _, cmd := m.Update(msg); cmd != nil || m.exportRunning || m.pendingOSC != "" {
				t.Fatal("lost intent launched clipboard")
			}
		})
	}
}
