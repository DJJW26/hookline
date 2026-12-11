package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/style"
)

// inspectorTab describes rendering, labels and asynchronous work in one place.
// The order also determines numeric shortcuts and h/l navigation.
type inspectorTab struct {
	id, label, short string
	render           func(*detailModel, style.Styles, *delivery.Delivery, *replayInfo, int) string
	expensive        func(*delivery.Delivery, *replayInfo) bool
}

var detailTabs = []inspectorTab{
	{"body", "Body", "Body", func(d *detailModel, st style.Styles, sel *delivery.Delivery, _ *replayInfo, width int) string {
		return d.renderBodyTab(st, sel, width)
	}, capturedBodyExpensive},
	{"headers", "Headers", "Headers", func(_ *detailModel, st style.Styles, sel *delivery.Delivery, _ *replayInfo, width int) string {
		return renderHeadersTab(st, sel, width)
	}, headersExpensive},
	{"raw", "Raw", "Raw", func(_ *detailModel, st style.Styles, sel *delivery.Delivery, _ *replayInfo, width int) string {
		return boundedText(st, sel.Body, width)
	}, capturedBodyExpensive},
	{"response", "Response", "Reply", func(_ *detailModel, st style.Styles, sel *delivery.Delivery, replayed *replayInfo, width int) string {
		return renderResponseTab(st, sel, replayed, width)
	}, replayBodyExpensive},
}

// maxRenderBytes caps how much of a body is rendered per frame; larger
// bodies render their head plus a notice. Keeps 5 MB payloads from ever
// freezing the render loop.
const maxRenderBytes = 100 << 10
const asyncPreviewBytes = 64 << 10

type detailModel struct {
	tab    int
	scroll int
	// cache avoids re-tokenising rendered content on every frame; keyed by
	// delivery ID + tab + width, exactly the inputs that change the output.
	cacheKey    string
	cache       string
	prettyCache map[string]jsonPreview
	viewport    viewport.Model
	viewportKey string
}

// prettyCacheMax bounds the pretty-JSON cache.
const prettyCacheMax = 32

func newDetailModel() detailModel {
	return detailModel{prettyCache: map[string]jsonPreview{}, viewport: viewport.New(0, 0)}
}

// setTab clamps and resets scroll.
func (d *detailModel) setTab(i int) {
	if i < 0 {
		i = 0
	}
	if i >= len(detailTabs) {
		i = len(detailTabs) - 1
	}
	if i != d.tab {
		d.tab = i
		d.scroll = 0
	}
}

// nextTab / prevTab cycle with wraparound.
func (d *detailModel) nextTab(dir int) { d.setTab((d.tab + dir + len(detailTabs)) % len(detailTabs)) }

// Selected returns the delivery the list currently points at, or nil.
func selectedDelivery(items []*delivery.Delivery, l *listModel) *delivery.Delivery {
	idx := l.selectedIndex(items)
	if idx < 0 {
		return nil
	}
	return items[idx]
}

func detailChrome(height int) int {
	if height >= 8 {
		return 5 // borders, title, tabs, metadata
	}
	return 4 // borders, title, compact tabs
}

func (d *detailModel) prepare(st style.Styles, sel *delivery.Delivery, replayed *replayInfo, w, h int, keepScroll bool) {
	if w < 3 || h < 4 {
		return
	}
	d.viewport.Width = w - 2
	d.viewport.Height = max(0, h-detailChrome(h))
	body := st.Empty.Render("Use ↑/↓ in deliveries to inspect a request")
	if sel != nil {
		body = d.renderBody(st, sel, replayed, d.viewport.Width)
	}
	if d.viewportKey != body {
		d.viewport.SetContent(body)
		d.viewportKey = body
	}
	d.viewport.SetYOffset(d.scroll)
	if !keepScroll {
		d.scroll = d.viewport.YOffset
	}
}

// View keeps the identity and tabs fixed while the native viewport scrolls.
func (d detailModel) View(st style.Styles, sel *delivery.Delivery, replayed *replayInfo, w, h int, focused bool, marker func(float64) string) string {
	panel := st.Panel
	if focused {
		panel = st.PanelFocus
	}
	inner := w - 2
	title := st.PanelTitle.Render(" INSPECTOR")
	if sel != nil {
		key := d.renderKey(sel, replayed, inner)
		if d.cacheKey != key {
			if expensivePreview(sel, replayed, d.tab) {
				d.cacheKey, d.cache = key, st.Note.Render("Preparing preview…")
			} else {
				// Prepare manually assembled state locally so a preview never
				// writes through a shared map.
				d.prettyCache = maps.Clone(d.prettyCache)
			}
		}
	}
	d.prepare(st, sel, replayed, w, h, false)
	if sel != nil {
		title = paneTitle(st, title, detailNote(st, sel), inner)
	}
	var tabs []string
	for i, tab := range detailTabs {
		label := tab.label
		if inner < 44 {
			label = tab.short
		}
		name := fmt.Sprintf("%d %s", i+1, label)
		if i == d.tab {
			tabs = append(tabs, st.TabActive.Render("["+name+"]"))
		} else {
			tabs = append(tabs, st.Tab.Render(name))
		}
	}
	rows := []string{title, " " + strings.Join(tabs, " ")}
	if h >= 8 {
		rows = append(rows, detailStatus(st, sel, replayed))
	}
	if progress, ok := d.scrollFraction(); ok && marker != nil {
		rows[1] = paneTitle(st, rows[1], st.PanelNote.Render(marker(progress)), inner)
	}
	if d.viewport.Height > 0 {
		rows = append(rows, strings.Split(d.viewport.View(), "\n")...)
	}
	return renderPanelRows(st, panel, rows, inner, h-2)
}

func (d *detailModel) scrollMax() int {
	return max(0, d.viewport.TotalLineCount()-d.viewport.Height)
}

func (d *detailModel) scrollFraction() (float64, bool) {
	last := d.scrollMax()
	if last <= 0 || d.viewport.Height <= 0 {
		return 0, false
	}
	return float64(min(last, d.scroll)) / float64(last), true
}

// detailNote is the right-aligned context on the title row: method, path,
// and query identify the request when the list is hidden.
func detailNote(st style.Styles, sel *delivery.Delivery) string {
	method := st.Method(sel.Method).Render(style.EscapeInline(sel.Method))
	path := style.EscapeInline(sel.URL())
	return method + " " + st.PanelNote.Render(path)
}

func detailStatus(st style.Styles, sel *delivery.Delivery, replayed *replayInfo) string {
	if sel == nil {
		return ""
	}
	capture := st.RowDim.Render("Capture ") + st.StatusStyle(sel.ResponseStatus).Render(fmt.Sprintf("[%d]", sel.ResponseStatus))
	if sel.Forwarding {
		capture = st.RowDim.Render("Forwarding")
	}
	size := st.RowDim.Render(strings.TrimSpace(strings.ToUpper(kindLabel(*sel)) + " " + humanSize(sel.Size())))
	result := " " + size + "  " + capture
	if replayed != nil && replayed.res.StatusCode != 0 {
		code := replayed.res.StatusCode
		badge := st.StatusStyle(code).Render(fmt.Sprintf("[%d]", code))
		duration := st.RowDim.Render(replayed.res.Duration.Round(time.Millisecond).String())
		result += "  " + st.RowDim.Render("Replay ") + badge + " " + duration
	}
	return result
}

func renderPanelRows(st style.Styles, panel lipgloss.Style, rows []string, width, height int) string {
	frame := make([]string, height)
	for i := range frame {
		if i < len(rows) {
			frame[i] = st.TruncateEnd(rows[i], width)
		}
		frame[i] += strings.Repeat(" ", max(0, width-lipgloss.Width(frame[i])))
	}
	return panel.Render(strings.Join(frame, "\n"))
}

// renderBody renders the active tab's content, memoised per
// (id, tab, width, replayed). The replay outcome participates in the cache
// key because the response tab changes when one lands.
func (d *detailModel) renderBody(st style.Styles, sel *delivery.Delivery, replayed *replayInfo, width int) string {
	key := d.renderKey(sel, replayed, width)
	if key == d.cacheKey {
		return d.cache
	}
	content := detailTabs[d.tab].render(d, st, sel, replayed, width)
	d.cacheKey = key
	d.cache = content
	return content
}

func (d *detailModel) renderKey(sel *delivery.Delivery, replayed *replayInfo, width int) string {
	key := fmt.Sprintf("%s|%d|%d", sel.ID, d.tab, width)
	if replayed != nil {
		key += fmt.Sprintf("|%p|%d|%d|%s|%s", replayed.res.Body, len(replayed.res.Body), replayed.res.StatusCode, replayed.res.Duration, replayed.target)
		key += fmt.Sprintf("|%p|%d|%s", replayed.attempts, len(replayed.attempts), replayed.batchFailure)
	}
	return key
}

// renderBodyTab renders the body tab with a bounded JSON preview.
func (d *detailModel) renderBodyTab(st style.Styles, sel *delivery.Delivery, width int) string {
	var b strings.Builder
	if sel.Truncated {
		b.WriteString(st.Note.Render("body was truncated") + "\n")
	}
	b.WriteString(rendererFor(sel.Kind()).render(d, st, sel, width))
	return b.String()
}

// Cap text and form rendering as well as JSON to keep large payloads cheap
// to inspect across resizes. Copy still reads the original captured body.
func previewHead(src []byte) []byte {
	if len(src) <= maxRenderBytes {
		return src
	}
	end := maxRenderBytes
	for end > maxRenderBytes-utf8.UTFMax+1 && !utf8.RuneStart(src[end]) {
		end--
	}
	return src[:end]
}

func boundedText(st style.Styles, body []byte, width int) string {
	text := st.Plain(previewHead(body), width)
	if len(body) > maxRenderBytes {
		text += "\n" + st.Note.Render("… showing the start — y copies the full body")
	}
	return text
}

type jsonPreview struct {
	text    string
	valid   bool
	compact bool
}

func (d *detailModel) prettyJSON(sel *delivery.Delivery) jsonPreview {
	if p, ok := d.prettyCache[sel.ID]; ok {
		return p
	}
	if len(d.prettyCache) >= prettyCacheMax {
		d.prettyCache = map[string]jsonPreview{}
	}
	p := previewJSON(sel.Body)
	d.prettyCache[sel.ID] = p
	return p
}

func previewJSON(src []byte) jsonPreview {
	if len(src) > maxRenderBytes {
		end := maxRenderBytes
		for end > maxRenderBytes-utf8.UTFMax+1 && !utf8.RuneStart(src[end]) {
			end--
		}
		return jsonPreview{text: string(src[:end]), valid: json.Valid(src), compact: true}
	}
	if !indentFits(src) {
		return jsonPreview{text: string(src), valid: json.Valid(src), compact: true}
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, src, "", "  "); err != nil {
		return jsonPreview{text: string(src)}
	}
	return jsonPreview{text: buf.String(), valid: true}
}

// indentFits bounds the formatted size before json.Indent allocates it.
// The estimate counts original whitespace and treats empty containers as
// nonempty so it can conservatively choose the compact preview.
func indentFits(src []byte) bool {
	size, depth := len(src), 0
	inString, escaped := false, false
	for _, b := range src {
		if inString {
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '[', '{':
			depth++
			size += 1 + 2*depth
		case ']', '}':
			depth = max(0, depth-1)
			size += 1 + 2*depth
		case ',':
			size += 1 + 2*depth
		case ':':
			size++
		}
		if size > maxRenderBytes {
			return false
		}
	}
	return true
}

func renderHeadersTab(st style.Styles, sel *delivery.Delivery, width int) string {
	keys := make([]string, 0, len(sel.Headers))
	for k := range sel.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return st.Empty.Render("(no headers)")
	}
	var b strings.Builder
	for _, k := range keys {
		vals := style.EscapeInline(strings.Join(sel.Headers[k], ", "))
		line := st.Key(style.EscapeInline(k)) + ": " + vals
		b.WriteString(st.TruncateEnd(line, width))
		b.WriteString("\n")
	}
	return b.String()
}

// renderResponseTab shows the last replay outcome when one exists (status,
// latency, target, and the head of the target's response body — the stack
// trace or error JSON a developer actually needs), otherwise the
// listener's auto-response.
func renderResponseTab(st style.Styles, sel *delivery.Delivery, replayed *replayInfo, width int) string {
	auto := "hookline replied " +
		st.StatusStyle(sel.ResponseStatus).Render(fmt.Sprintf("%d", sel.ResponseStatus)) +
		st.PanelNote.Render("  (auto-response; configure with --status)")
	captureNote := fmt.Sprintf("(auto-response was %d)", sel.ResponseStatus)
	if sel.Forwarding {
		captureNote = "Forwarding mode · check the caller for the response"
		auto = st.PanelNote.Render(captureNote)
	}
	if replayed == nil {
		return auto + "\n" + st.Empty.Render("press r to replay — the target's answer lands here")
	}
	attempts := renderReplayAttempts(st, replayed.attempts, width)
	if replayed.res.StatusCode == 0 {
		if replayed.batchFailure != "" {
			auto += "\n" + st.Note.Render("Batch replay: "+replayed.batchFailure)
		}
		return auto + attempts
	}

	head := previewJSON(replayed.res.Body)
	var bodyText string
	if head.valid {
		bodyText = st.JSONPretty(head.text, width)
	} else {
		bodyText = st.Plain([]byte(head.text), width)
	}
	code := st.StatusStyle(replayed.res.StatusCode).Render(fmt.Sprintf("%d", replayed.res.StatusCode))
	target := style.EscapeInline(strings.TrimPrefix(replayed.target, "http://"))
	timing := strings.TrimSpace(target + " in " + replayed.res.Duration.Round(time.Millisecond).String())
	summary := "replay → " + code + st.PanelNote.Render("  "+timing)
	return summary + "\n" + bodyText + "\n" +
		st.PanelNote.Render(captureNote) + attempts
}
