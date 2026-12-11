package ui

import (
	"strings"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
)

func TestInspectorPreviewCostUsesActiveContent(t *testing.T) {
	small := testDelivery("POST", "/hook", "x")
	largeBody := small
	largeBody.Body = make([]byte, asyncPreviewBytes)
	largeHeaders := small
	largeHeaders.Headers = map[string][]string{"X-Large": {strings.Repeat("x", asyncPreviewBytes)}}
	largeReplay := &replayInfo{res: replay.Result{Body: make([]byte, asyncPreviewBytes)}}
	for i, tab := range detailTabs {
		for _, tc := range []struct {
			name string
			d    *delivery.Delivery
			r    *replayInfo
			want bool
		}{
			{"small", &small, nil, false},
			{"capture", &largeBody, nil, tab.id == "body" || tab.id == "raw"},
			{"headers", &largeHeaders, nil, tab.id == "headers"},
			{"replay", &small, largeReplay, tab.id == "response"},
		} {
			t.Run(tab.id+"/"+tc.name, func(t *testing.T) {
				if got := expensivePreview(tc.d, tc.r, i); got != tc.want {
					t.Errorf("expensivePreview = %v, want %v", got, tc.want)
				}
			})
		}
	}
}

func TestBodyPresentationDescriptors(t *testing.T) {
	m := newTestApp(t, nil)
	for _, tc := range []struct {
		name, contentType, body string
		kind                    delivery.Kind
		label, ext, preview     string
	}{
		{"empty", "application/json", "", delivery.KindEmpty, "", ".txt", "(empty body)"},
		{"json", "application/json", `{"value":1}`, delivery.KindJSON, "json", ".json", `"value"`},
		{"form precedes sniff", "application/x-www-form-urlencoded", "{name=value", delivery.KindForm, "form", ".txt", "value"},
		{"binary precedes declared json", "application/json", "\x00test", delivery.KindBinary, "bin", ".txt", "00000000"},
		{"text", "text/plain", "plain payload", delivery.KindText, "text", ".txt", "plain payload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := testDelivery("POST", "/hook", tc.body)
			d.Headers["Content-Type"] = []string{tc.contentType}
			if d.Kind() != tc.kind {
				t.Fatalf("kind = %q, want %q", d.Kind(), tc.kind)
			}
			renderer, ok := bodyRenderers[d.Kind()]
			if !ok || renderer.label != tc.label || renderer.ext != tc.ext {
				t.Fatalf("descriptor = %+v, exists %v", renderer, ok)
			}
			model := newDetailModel()
			if got := model.renderBodyTab(m.st, &d, 80); !strings.Contains(got, tc.preview) {
				t.Fatalf("preview %q does not contain %q", got, tc.preview)
			}
		})
	}
}
