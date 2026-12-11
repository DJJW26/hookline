package ui

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
)

const (
	maxHeaderEditBytes = 64 << 10
	maxHeaderEditLines = 512
	headerEditorGuide  = "# Edit one Header-Name: \"value\" line per value. Delete a line to remove that value.\n" +
		"# Use Go string escapes for quotes, backslashes and tabs. Save and exit to review.\n" +
		"# Replay supplies its own transport headers. Re-signing may replace signature headers.\n"
)

var errHeaderEditLimit = errors.New("header editor supports up to 64 KiB and 512 header values")

func (m *Model) openHeaderEditor(d delivery.Delivery) tea.Cmd {
	contents, err := formatHeaderEdit(replay.FilterHeaders(d.Headers))
	if err != nil {
		return m.showToast(toastBad, "", "header editor: "+err.Error())
	}
	m.editorRevision++
	revision := m.editorRevision
	return editFile([]byte(contents), ".headers.txt", maxHeaderEditBytes, func(edited []byte, err error) tea.Msg {
		msg := editorDoneMsg{d: d, revision: revision, err: err}
		if err == nil {
			msg.headers, msg.err = parseHeaderEdit(string(edited))
		}
		return msg
	})
}

func formatHeaderEdit(headers http.Header) (string, error) {
	var b strings.Builder
	b.WriteString(headerEditorGuide)
	count := 0
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		for _, value := range headers[name] {
			count++
			if count > maxHeaderEditLines || b.Len()+len(name)+len(value) > maxHeaderEditBytes {
				return "", errHeaderEditLimit
			}
			b.WriteString(headerEditLine(name, value))
			b.WriteByte('\n')
			if b.Len() > maxHeaderEditBytes {
				return "", errHeaderEditLimit
			}
		}
	}
	return b.String(), nil
}

func parseHeaderEdit(contents string) (http.Header, error) {
	if len(contents) > maxHeaderEditBytes {
		return nil, errHeaderEditLimit
	}
	headers := make(http.Header)
	count, lineNumber := 0, 0
	for line := range strings.SplitSeq(strings.TrimPrefix(contents, "\ufeff"), "\n") {
		lineNumber++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "# ") {
			continue
		}
		count++
		if count > maxHeaderEditLines {
			return nil, errHeaderEditLimit
		}
		name, quoted, found := strings.Cut(line, ":")
		if !found || name == "" || strings.IndexFunc(name, invalidHeaderNameRune) >= 0 {
			return nil, fmt.Errorf("line %d: expected a valid HTTP header name followed by a colon", lineNumber)
		}
		quoted = strings.TrimSpace(quoted)
		if !strings.HasPrefix(quoted, `"`) {
			return nil, fmt.Errorf("line %d: put the header value in double quotes", lineNumber)
		}
		value, err := strconv.Unquote(quoted)
		if err != nil || strings.IndexFunc(value, invalidHeaderValueRune) >= 0 {
			return nil, fmt.Errorf("line %d: invalid quoted HTTP header value", lineNumber)
		}
		headers.Add(name, strings.Trim(value, " \t"))
	}
	allowed := replay.FilterHeaders(headers)
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if _, ok := allowed[name]; !ok {
			return nil, fmt.Errorf("replay filters the %q header. Remove it from the edit", name)
		}
	}
	return headers, nil
}

func invalidHeaderNameRune(r rune) bool {
	return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') &&
		!strings.ContainsRune("!#$%&'*+-.^`_|~", r)
}

func invalidHeaderValueRune(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }

func headerEditLine(name, value string) string { return name + ": " + strconv.QuoteToASCII(value) }

func diffHeaders(before, after http.Header) []diffLine {
	names := make(map[string]struct{}, len(before)+len(after))
	for name := range before {
		names[name] = struct{}{}
	}
	for name := range after {
		names[name] = struct{}{}
	}
	var diff []diffLine
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if slices.Equal(before[name], after[name]) {
			continue
		}
		for _, value := range before[name] {
			diff = append(diff, diffLine{'-', headerEditLine(name, value)})
		}
		for _, value := range after[name] {
			diff = append(diff, diffLine{'+', headerEditLine(name, value)})
		}
	}
	return diff
}
