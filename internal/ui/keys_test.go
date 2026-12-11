package ui

import (
	"strconv"
	"testing"

	"github.com/DJJW26/hookline/internal/delivery"
)

func TestScopedKeyActionsDoNotCollide(t *testing.T) {
	for scope := keyList; scope <= keyJSONPointer; scope <<= 1 {
		seen := make(map[string]string)
		for _, action := range keyActions {
			if action.scope&scope == 0 || !action.binding.Enabled() {
				continue
			}
			for _, alias := range action.binding.Keys() {
				if previous, ok := seen[alias]; ok {
					t.Errorf("scope %#x binds %q to both %q and %q", scope, alias, previous, action.id)
				}
				seen[alias] = action.id
			}
		}
	}
}

func TestInspectorTabBindings(t *testing.T) {
	for _, scope := range []keyScope{keyList, keyInspector, keyDiff} {
		for i, tab := range detailTabs {
			name := strconv.Itoa(i + 1)
			want := matchedKey{id: "tabs", index: i}
			if got := matchKey(scope, name); got != want {
				t.Errorf("scope %#x key %q for %s tab = %+v, want %+v", scope, name, tab.id, got, want)
			}
		}
		if got := matchKey(scope, strconv.Itoa(len(detailTabs)+1)); got.id == "tabs" {
			t.Errorf("scope %#x has a binding for a nonexistent tab", scope)
		}
	}
}

func TestLastInspectorTabShortcut(t *testing.T) {
	m := newTestApp(t, []delivery.Delivery{testDelivery("POST", "/hook", `{}`)})
	sendKey(t, m, strconv.Itoa(len(detailTabs)))
	if m.detail.tab != len(detailTabs)-1 {
		t.Fatalf("last shortcut selected tab %d, want %d", m.detail.tab, len(detailTabs)-1)
	}
	if m.focus != focusDetail {
		t.Fatal("tab shortcut did not focus the inspector")
	}
}
