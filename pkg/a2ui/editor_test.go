package a2ui

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestDataEditorMatchesSurfaceAndEnforcesSize(t *testing.T) {
	s := NewSurface("form", BasicCatalogID)
	s.Components["root"] = Component{ID: "root", Component: "TextField"}
	s.Data = map[string]any{"nested": []any{"one"}, "value": "", "pad": ""}
	model := s.Clone()
	editor := NewDataEditor(s)
	if !editor.fixedTree {
		t.Fatal("ordinary form walked per edit")
	}
	for _, tc := range []struct {
		path  string
		value any
	}{
		{"/value", "<script> & 中文"},
		{"/nested/0", "\\\"\n"},
		{"/nested/3", true},
		{"/field~1name", "Hello"},
		{"/field~1name", []any{1, 2}},
		{"/nested/bad", 123},
		{"/pad", strings.Repeat("x", MaxDataBytes)},
		{"/value", "corrected"},
	} {
		want := model.SetData(tc.path, tc.value)
		got := editor.SetData(tc.path, tc.value)
		if (want == nil) != (got == nil) || errors.Is(want, ErrLimit) != errors.Is(got, ErrLimit) ||
			!reflect.DeepEqual(s.Data, model.Data) {
			t.Fatalf("edit %s: got %v, want %v", tc.path, got, want)
		}
		data, _ := json.Marshal(s.Data)
		if editor.dataBytes != 0 && editor.dataBytes != len(data) {
			t.Fatalf("size drift: %d vs %d", editor.dataBytes, len(data))
		}
	}
}

func TestDataEditorChecksDynamicRenderCost(t *testing.T) {
	s := NewSurface("dynamic", BasicCatalogID)
	s.Components["root"] = Component{
		ID:        "root",
		Component: "List",
		Props:     map[string]any{"children": map[string]any{"componentId": "entry", "path": "/items"}},
	}
	s.Components["entry"] = Component{ID: "entry", Component: "Text"}
	e := NewDataEditor(s)
	if err := e.SetData("/items", make([]any, MaxRenderNodes)); !errors.Is(err, ErrLimit) {
		t.Fatalf("unbounded template: %v", err)
	}
	if _, ok := GetPointer(s.Data, "/items"); ok {
		t.Fatal("failed edit replaced data")
	}
}

func TestLinkDestinations(t *testing.T) {
	for _, raw := range []string{"http://example.com/", "https://example.org/page?x=2", "mailto:user@example.org", "tel:+1-555-0100"} {
		if LinkURL(raw) != raw {
			t.Errorf("missing link %q", raw)
		}
	}
	for _, raw := range []string{"file:///tmp/doc", "javascript:alert(1)", "https://user:pass@example.org", "https://", "mailto:foo@example.com%0d%0aBcc:bad", "tel:*21#", "tel:12,3", "https://example.org/\\foo"} {
		if LinkURL(raw) != "" {
			t.Errorf("accepted %q", raw)
		}
	}
}
