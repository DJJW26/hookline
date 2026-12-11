package ui

import (
	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/style"
)

// Body presentation belongs to the UI; classification remains pure in delivery.
// Each kind has one descriptor for its list label, editor suffix and preview.
type bodyRenderer struct {
	label, ext string
	render     func(*detailModel, style.Styles, *delivery.Delivery, int) string
}

var bodyRenderers = map[delivery.Kind]bodyRenderer{
	delivery.KindEmpty: {"", ".txt", func(_ *detailModel, st style.Styles, _ *delivery.Delivery, _ int) string {
		return st.Empty.Render("(empty body)")
	}},
	delivery.KindJSON: {"json", ".json", renderJSONBody},
	delivery.KindForm: {"form", ".txt", func(_ *detailModel, st style.Styles, sel *delivery.Delivery, width int) string {
		text := st.Form(formPairs(previewHead(sel.Body)), width)
		if len(sel.Body) > maxRenderBytes {
			text += "\n" + st.Note.Render("… showing the start — y copies the full body")
		}
		return text
	}},
	delivery.KindBinary: {"bin", ".txt", func(_ *detailModel, st style.Styles, sel *delivery.Delivery, width int) string {
		return st.HexDump(sel.Body, width)
	}},
	delivery.KindText: {"text", ".txt", func(_ *detailModel, st style.Styles, sel *delivery.Delivery, width int) string {
		return boundedText(st, sel.Body, width)
	}},
}

func rendererFor(kind delivery.Kind) bodyRenderer {
	if renderer, ok := bodyRenderers[kind]; ok {
		return renderer
	}
	return bodyRenderers[delivery.KindText]
}

func renderJSONBody(d *detailModel, st style.Styles, sel *delivery.Delivery, width int) string {
	preview := d.prettyJSON(sel)
	var text string
	if preview.valid {
		text = st.JSONPretty(preview.text, width)
	} else {
		text = st.Plain([]byte(preview.text), width)
	}
	if len(sel.Body) > maxRenderBytes {
		text += "\n" + st.Note.Render("… showing the start — y copies the full body")
	} else if preview.valid && preview.compact {
		text += "\n" + st.Note.Render("indentation exceeds the preview limit")
	}
	return text
}
