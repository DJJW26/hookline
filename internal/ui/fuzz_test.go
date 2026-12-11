package ui

import (
	"strings"
	"testing"
)

func FuzzInputParsers(f *testing.F) {
	f.Add(`"C:\Program Files\Editor\edit.exe" --wait`)
	f.Add("name=a%2Bb&space=one+two&name=other")
	f.Add(strings.Repeat("[", 1200) + "0" + strings.Repeat("]", 1200))
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 2*maxRenderBytes {
			t.Skip()
		}
		if args, err := editorArgs(input); err == nil && (len(args) == 0 || args[0] == "") {
			t.Fatal("valid command has no executable")
		}
		src := []byte(input)
		if len(previewJSON(src).text) > maxRenderBytes {
			t.Fatal("preview exceeds size limit")
		}
		_ = formPairs(src)
	})
}
