package ui

import (
	"errors"
	"io"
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
func (m *Model) openEditor(d delivery.Delivery) tea.Cmd {
	m.editorRevision++
	revision := m.editorRevision
	ext := rendererFor(d.Kind()).ext
	return editFile(d.Body, ext, maxDiffBytes, func(body []byte, err error) tea.Msg {
		return editorDoneMsg{d: d, body: body, err: err, revision: revision}
	})
}

func editFile(body []byte, ext string, limit int64, done func([]byte, error) tea.Msg) tea.Cmd {
	failure := func(err error) tea.Cmd {
		return func() tea.Msg { return done(nil, err) }
	}
	fields, err := editorArgs(resolveEditor())
	if err != nil {
		return failure(err)
	}
	process := &editorProcess{Cmd: exec.Command(fields[0], fields[1:]...), body: body, extension: ext} // #nosec G204 -- The editor command comes from local configuration and runs without a shell.
	// Prepare the input once Bubble Tea has handed off the terminal. No
	// temp file is left waiting if the command never gets to run.
	return tea.Exec(process, func(err error) tea.Msg {
		if process.path == "" {
			return done(nil, err)
		}
		var edited []byte
		if err == nil {
			edited, err = readEditedFile(process.path, limit)
		}
		return done(edited, errors.Join(err, os.Remove(process.path)))
	})
}

type editorProcess struct {
	*exec.Cmd
	body      []byte
	extension string
	path      string
}

func (p *editorProcess) SetStdin(r io.Reader)  { p.Stdin = r }
func (p *editorProcess) SetStdout(w io.Writer) { p.Stdout = w }
func (p *editorProcess) SetStderr(w io.Writer) { p.Stderr = w }

func (p *editorProcess) Run() error {
	file, err := os.CreateTemp("", "hookline-*"+p.extension)
	if err != nil {
		return err
	}
	p.path = file.Name()
	_, writeErr := file.Write(p.body)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	p.Args = append(p.Args, p.path)
	return p.Cmd.Run()
}

func readEditedFile(path string, limit int64) ([]byte, error) {
	if limit == 0 {
		return os.ReadFile(path) // #nosec G304 -- The editor reads back its own temporary file.
	}
	file, err := os.Open(path) // #nosec G304 -- The editor reads back its own temporary file.
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }() // Read-only input.
	edited, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(edited)) > limit {
		return nil, errors.New("edited file exceeds the file size limit")
	}
	return edited, err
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
