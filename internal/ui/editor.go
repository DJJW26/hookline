package ui

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
)

// The edit-and-resend flow: the payload round-trips through the user's real
// editor ($EDITOR / $VISUAL, notepad on Windows, vi elsewhere), then comes
// back as an editorDoneMsg and enters diff review.

// openEditor writes d's body to a temp file, suspends the TUI, and runs the
// user's editor on it. The command it returns completes when the editor
// exits, carrying the (possibly edited) file contents.
func openEditor(d delivery.Delivery) tea.Cmd {
	fields, err := editorArgs(resolveEditor())
	if err != nil {
		return func() tea.Msg { return editorDoneMsg{d: d, err: err} }
	}
	ext := ".txt"
	if d.Kind() == delivery.KindJSON {
		ext = ".json"
	}
	tmp, err := os.CreateTemp("", "hookline-*"+ext)
	if err != nil {
		return func() tea.Msg {
			return editorDoneMsg{d: d, err: err}
		}
	}
	if _, err := tmp.Write(d.Body); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return func() tea.Msg {
			return editorDoneMsg{d: d, err: err}
		}
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return func() tea.Msg {
			return editorDoneMsg{d: d, err: err}
		}
	}

	name := tmp.Name()
	cmd := exec.Command(fields[0], append(fields[1:], name)...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		body, readErr := os.ReadFile(name)
		if removeErr := os.Remove(name); err == nil {
			err = removeErr
		}
		if err == nil {
			err = readErr
		}
		return editorDoneMsg{d: d, body: body, err: err}
	})
}

// resolveEditor picks an editor: $EDITOR, then $VISUAL, then the platform
// default. The value may include arguments ("code --wait").
func resolveEditor() string {
	if e := strings.TrimSpace(os.Getenv("EDITOR")); e != "" {
		return e
	}
	if e := strings.TrimSpace(os.Getenv("VISUAL")); e != "" {
		return e
	}
	if runtime.GOOS == "windows" {
		return "notepad"
	}
	return "vi"
}

// editorArgs groups quoted arguments without invoking a shell. Backslashes
// remain literal so Windows paths work inside quoted arguments.
func editorArgs(command string) ([]string, error) {
	var args []string
	var word strings.Builder
	var quote rune
	started := false
	for _, r := range command {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			started = true
		case unicode.IsSpace(r):
			if started {
				args = append(args, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote in editor command")
	}
	if started {
		args = append(args, word.String())
	}
	if len(args) == 0 || args[0] == "" {
		return nil, errors.New("editor command has no executable")
	}
	return args, nil
}
