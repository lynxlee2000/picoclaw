package a2ui

import (
	"maps"
	"reflect"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

const maxCachedCustomSVGs = 64

// State belongs to one card instance. The store publishes read-only snapshots.
// Widgets edit a local copy of the data, never the server's component graph.
type State struct {
	live            *proto.Surface
	markdown        *markdown.Options
	serverData      any
	editor          *proto.DataEditor
	draft           Draft
	failed          map[string]bool
	widgets         map[widgetKey]any
	svgCache        map[string]*ui.SVG
	dataEpoch       uint64
	validationScope string
}

func (st *State) cachedSVG(path string) *ui.SVG {
	if st == nil || path == "" {
		return nil
	}
	if svg, ok := st.svgCache[path]; ok {
		return svg
	}
	parsed, err := ui.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="` + path + `"/></svg>`))
	if err != nil {
		return nil
	}
	if st.svgCache == nil {
		st.svgCache = make(map[string]*ui.SVG, 8)
	}
	if len(st.svgCache) >= maxCachedCustomSVGs {
		clear(st.svgCache)
	}
	st.svgCache[path] = parsed
	return parsed
}

type widgetKey struct{ id, scope, kind string }

// Draft holds only edited bindings and the values they were based on.
// It can outlive a chat view without retaining the component tree or widgets.
type Draft struct {
	instance string
	fields   map[string]draftField
}
type draftField struct {
	base, value any
	existed     bool
}

func NewState() *State {
	return &State{widgets: make(map[widgetKey]any), failed: make(map[string]bool)}
}

func (st *State) Draft() (Draft, bool) {
	return st.draft, len(st.draft.fields) > 0
}

func (d Draft) NewState() *State {
	st := NewState()
	st.draft = d
	return st
}

func (st *State) edit(path string, value any) {
	base, existed := proto.GetPointer(st.serverData, path)
	if err := st.editor.SetData(path, value); err != nil {
		// Keep the typed value visible for correction. Never submit the last
		// accepted value while a widget shows something else.
		st.failed[path] = true
	} else {
		delete(st.failed, path)
		if existed && reflect.DeepEqual(base, value) {
			delete(st.draft.fields, path)
			return
		}
	}
	if st.draft.fields == nil {
		st.draft.fields = make(map[string]draftField)
	}
	st.draft.fields[path] = draftField{base: base, existed: existed, value: value}
}

func (st *State) restoreFailed() {
	for path := range st.failed {
		current, ok := proto.GetPointer(st.live.Data, path)
		if field := st.draft.fields[path]; ok && (!field.existed || !reflect.DeepEqual(current, field.base)) {
			field.value = current
			st.draft.fields[path] = field
		} else {
			delete(st.draft.fields, path)
		}
	}
	clear(st.failed)
	st.dataEpoch++
}

// Update binds an immutable server revision outside the view's build pass.
func (st *State) Update(incoming *proto.Surface) {
	if incoming == nil || incoming.Deleted {
		*st = *NewState()
		return
	}
	if st.draft.instance != incoming.InstanceID {
		*st = *NewState()
		st.draft.instance = incoming.InstanceID
	} else if st.live != nil && st.live.Revision == incoming.Revision {
		return
	}

	// Keep state for hidden tabs and collapsed groups, releasing controls and
	// template scopes removed by this revision.
	active := make(map[widgetKey]bool)
	bindings := make(map[string]bool)
	err := incoming.Walk(func(c proto.Component, scope string) {
		active[widgetKey{c.ID, scope, c.Component}] = true
		if c.Component == proto.DataDashboard {
			// Retain per-tab synthetic chart selection keys across revisions.
			for i := range 6 {
				active[widgetKey{dashboardChartID(c.ID, i), scope, "Chart"}] = true
			}
		}
		property := "value"
		if c.Component == "Collapsible" {
			property = "open"
		}
		if path, ok := incoming.BindingPath(c.Props[property], scope); ok {
			bindings[path] = true
		}
	})
	if err != nil {
		return
	}
	maps.DeleteFunc(st.widgets, func(k widgetKey, _ any) bool { return !active[k] })

	// Pointer writes copy only the changed path. A server change to a field
	// wins over a local draft, while an unrelated update keeps the user's edit.
	next := *incoming
	st.serverData = incoming.Data
	st.live = &next
	st.editor = proto.NewDataEditor(&next)
	clear(st.failed)
	for path, field := range st.draft.fields {
		current, has := proto.GetPointer(incoming.Data, path)
		if !bindings[path] || field.existed != has || !reflect.DeepEqual(field.base, current) {
			delete(st.draft.fields, path)
			continue
		}
		if st.editor.SetData(path, field.value) != nil {
			st.failed[path] = true
		}
	}
	st.dataEpoch++
}
