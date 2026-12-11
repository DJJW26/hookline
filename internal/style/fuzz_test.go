package style

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
)

func FuzzTerminalText(f *testing.F) {
	f.Add("{\"body\":\"café\"}", uint8(20))
	f.Add("line\n\x1b\x00\u202e\xff", uint8(2))
	f.Add("こんにちは👩‍💻 abcdefghijklmnopqrstuvwxyz", uint8(7))
	f.Add("界", uint8(0))
	f.Fuzz(func(t *testing.T, input string, columns uint8) {
		if len(input) > 16<<10 {
			t.Skip()
		}
		clean := escapeControls(input, true)
		inline := EscapeInline(input)
		for _, text := range []string{clean, inline} {
			if !utf8.ValidString(text) || strings.IndexFunc(text, func(r rune) bool {
				return unicode.Is(unicode.Bidi_Control, r) || unicode.IsControl(r) && r != '\n'
			}) >= 0 {
				t.Fatal("unsafe terminal text")
			}
		}
		if strings.ContainsRune(inline, '\n') {
			t.Fatal("inline text contains a line break")
		}
		var joined strings.Builder
		for _, token := range tokenizeJSON(clean) {
			joined.WriteString(token.text)
		}
		if joined.String() != clean {
			t.Fatal("tokens changed sanitized input")
		}
		width := int(columns)%96 + 2
		if columns == 0 {
			width = 1
		}
		for _, line := range strings.Split(wrap(clean, width), "\n") {
			if lipgloss.Width(line) > width {
				t.Fatalf("wrapped line wider than %d", width)
			}
		}
		if lipgloss.Width((Styles{}).TruncateEnd(inline, width)) > width {
			t.Fatal("truncated text exceeds width")
		}
	})
}
