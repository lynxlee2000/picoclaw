package a2ui

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Checkpoints are standard createSurface messages with inline components and
// dataModel. An update edits only the addressed surface, never the input state.
func (s Surface) body() Component {
	var wire struct {
		Create Component `json:"createSurface"`
	}
	if len(s.Messages) > 0 {
		_ = json.Unmarshal(s.Messages[0], &wire)
	}
	return wire.Create
}
func (s Surface) Components() []Component {
	var out []Component
	list, _ := s.body()["components"].([]any)
	for _, v := range list {
		out = append(out, obj(v))
	}
	return out
}
func (s Surface) DataModel() map[string]any { return obj(s.body()["dataModel"]) }
func (s Surface) CatalogIDs() []string {
	ids := []string{s.CatalogID}
	walk(s.body()["components"], func(c Component) error {
		for _, k := range []string{"@catalogId", "catalogId"} {
			if k == "catalogId" && c["@call"] == nil {
				continue
			}
			if id := str(c[k]); id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		return nil
	})
	return ids
}
func walk(value any, fn func(Component) error) error {
	switch v := value.(type) {
	case Component:
		if e := fn(v); e != nil {
			return e
		}
		for _, x := range v {
			if e := walk(x, fn); e != nil {
				return e
			}
		}
	case []any:
		for _, x := range v {
			if e := walk(x, fn); e != nil {
				return e
			}
		}
	}
	return nil
}
func DecodeSurface(messages []Message) (Surface, error) {
	s, e := (State{}).apply(messages, "", nil, true)
	if e != nil {
		return Surface{}, e
	}
	if len(s.Surfaces) != 1 {
		return Surface{}, errors.New("expected one surface")
	}
	return s.Surfaces[0], nil
}
func (s State) Apply(messages []Message, fallback string, mcp *MCPResource) (State, error) {
	return s.apply(messages, fallback, mcp, false)
}
func (s State) apply(messages []Message, fallback string, mcp *MCPResource, renderer bool) (State, error) {
	ops, e := decode(messages)
	if e != nil {
		return s, e
	}
	next := s
	next.Surfaces = slices.Clone(s.Surfaces)
	bodies := map[string]Component{}
	for _, op := range ops {
		id := str(op.body["surfaceId"])
		i := slices.IndexFunc(next.Surfaces, func(v Surface) bool { return v.SurfaceID == id })
		if op.kind == "createSurface" {
			if i >= 0 || len(next.Surfaces) >= MaxSurfaces {
				return s, errors.New("surface exists or session full")
			}
			catalog := str(op.body["catalogId"])
			if catalog == "" {
				catalog = BasicCatalog
				op.body["catalogId"] = catalog
			}
			next.Surfaces = append(next.Surfaces, Surface{SurfaceID: id, CatalogID: catalog, MCP: mcp})
			bodies[id] = op.body
			continue
		}
		if i < 0 {
			return s, fmt.Errorf("missing surface %q", id)
		}
		if op.kind == "deleteSurface" {
			next.Surfaces = slices.Delete(next.Surfaces, i, i+1)
			delete(bodies, id)
			continue
		}
		body := bodies[id]
		if body == nil {
			body = next.Surfaces[i].body()
			bodies[id] = body
		}
		if body == nil {
			return s, errors.New("invalid stored surface")
		}
		switch op.kind {
		case "updateComponents":
			list, _ := body["components"].([]any)
			indices := map[string]int{}
			for j, v := range list {
				indices[str(obj(v)["id"])] = j
			}
			for _, v := range op.body["components"].([]any) {
				if !renderer && next.Surfaces[i].MCP != nil && mcp == nil {
					if obj(v)["component"] == "McpApp" {
						return s, errors.New("only the resource owner may install MCP content")
					}
					if index, ok := indices[str(obj(v)["id"])]; ok && obj(list[index])["component"] == "McpApp" {
						return s, errors.New("MCP component is immutable")
					}
				}
				key := str(obj(v)["id"])
				if j, ok := indices[key]; ok {
					list[j] = v
				} else {
					list = append(list, v)
				}
			}
			body["components"] = list
		case "updateDataModel":
			path := str(op.body["path"])
			if !renderer && next.Surfaces[i].MCP != nil && mcp == nil && path != "/shared" && !strings.HasPrefix(path, "/shared/") {
				return s, errors.New("reserved app binding")
			}
			data, err := SetData(obj(body["dataModel"]), path, op.body["value"])
			if err != nil {
				return s, err
			}
			body["dataModel"] = data
		}
	}
	total := 0
	for i := range next.Surfaces {
		surface := &next.Surfaces[i]
		if body := bodies[surface.SurfaceID]; body != nil {
			if e := checkDepth(body, 0); e != nil {
				return s, e
			}
			if e := checkComponents(body, surface.CatalogID, surface.MCP, renderer); e != nil {
				return s, e
			}
			raw, e := json.Marshal(Component{"version": "1.0", "createSurface": body})
			if e != nil || len(raw) > MaxMessageBytes {
				return s, errors.New("surface too large")
			}
			surface.Remember(*surface)
			surface.Messages = []Message{raw}
			surface.Revision = rand.Text()
			if fallback != "" {
				surface.Fallback = fallback
			}
		}
		for _, b := range surface.Messages {
			total += len(b)
		}
		total += len(surface.Fallback)
	}
	if total > 8<<20 {
		return s, errors.New("surface budget exceeded")
	}
	return next, nil
}
func checkComponents(body Component, catalog string, resource *MCPResource, renderer bool) error {
	v, e := schemas()
	if e != nil {
		return e
	}
	list, _ := body["components"].([]any)
	if len(list) > MaxComponents {
		return errors.New("component limit exceeded")
	}
	edges := map[string][]string{}
	components := map[string]Component{}
	// Validate existing absolute bindings against the same field schemas as
	// literals. Relative list scopes and function results belong to renderers.
	checked := map[[3]string]bool{}
	data := obj(body["dataModel"])
	for _, raw := range list {
		c := obj(raw)
		id, kind := str(c["id"]), str(c["component"])
		if _, ok := edges[id]; ok {
			return fmt.Errorf("duplicate component %s", id)
		}
		cat := str(c["@catalogId"])
		if cat == "" {
			cat = catalog
		}
		schema := v.components[cat+"#"+kind]
		if schema == nil {
			return fmt.Errorf("unsupported component %q", kind)
		}
		if e := schema.Validate(c); e != nil {
			return fmt.Errorf("%s %q: %w", kind, id, e)
		}
		if cat == CustomCatalog {
			for field, raw := range c {
				path := str(obj(raw)["@path"])
				rule := v.customFields[kind][field]
				key := [3]string{kind, field, path}
				if rule == nil || !strings.HasPrefix(path, "/") || checked[key] {
					continue
				}
				checked[key] = true
				if value, exists := lookup(data, path); exists && value != nil {
					if err := rule.Validate(value); err != nil {
						return fmt.Errorf("%s %q field %s bound to %q: %w", kind, id, field, path, err)
					}
				}
			}
		}
		if kind == "McpApp" && !renderer {
			if resource == nil || str(c["htmlContent"]) == "" || c["permissions"] != nil || c["allowedFunctions"] != nil {
				return errors.New("untrusted MCP resource")
			}
			tools, _ := c["allowedTools"].([]any)
			for _, tool := range tools {
				if !slices.Contains(resource.AllowedTools, str(tool)) {
					return errors.New("unapproved app tool")
				}
			}
		}
		edges[id] = nil
		components[id] = c
		if e := walk(c, func(m Component) error {
			if name := str(m["@call"]); name != "" && name != "@index" {
				fc := str(m["catalogId"])
				if fc == "" {
					fc = catalog
				}
				f := v.functions[fc+"#"+name]
				if f == nil || fc == MCPCatalog {
					return fmt.Errorf("unsupported function %q", name)
				}
				if e := f.Validate(m); e != nil {
					return e
				}
			}
			if p := str(m["@path"]); p != "" {
				if !strings.HasPrefix(p, "/") {
					p = "/" + p
				}
				if _, err := tokens(p); err != nil {
					return err
				}
			}
			return nil
		}); e != nil {
			return e
		}
		for _, k := range []string{"child", "trigger", "content"} {
			if k == "trigger" && kind != "Modal" {
				continue
			} // Custom trigger fields are captions.
			if child := str(c[k]); child != "" {
				edges[id] = append(edges[id], child)
			}
		}
		if children, ok := c["children"].([]any); ok {
			for _, child := range children {
				edges[id] = append(edges[id], str(child))
			}
		}
		if tmpl := obj(c["children"]); tmpl != nil {
			edges[id] = append(edges[id], str(tmpl["componentId"]))
		}
		tabs, _ := c["tabs"].([]any)
		for _, tab := range tabs {
			edges[id] = append(edges[id], str(obj(tab)["child"]))
		}
	}
	heights := map[string]int{}
	sizes := map[string]int{}
	// Repeated references can expand a small acyclic graph exponentially.
	// Count rendered instances as well as component definitions.

	var visit func(string, int) (int, error)
	visit = func(id string, depth int) (int, error) {
		if depth > 32 || heights[id] < 0 {
			return 0, errors.New("component cycle or depth exceeded")
		}
		if heights[id] > 0 {
			return heights[id], nil
		}
		heights[id] = -1
		h := 1
		sizes[id] = 1
		for _, child := range edges[id] {
			d, e := visit(child, depth+1)
			if e != nil {
				return 0, e
			}
			sizes[id] += sizes[child]
			if sizes[id] > MaxComponents {
				return 0, errors.New("component expansion exceeds limit")
			}
			h = max(h, d+1)
		}
		if h > 32 {
			return 0, errors.New("component tree too deep")
		}
		heights[id] = h
		return h, nil
	}
	for id := range edges {
		if _, e := visit(id, 1); e != nil {
			return e
		}
	}
	return validateResources(components, edges, data)
}

// A template and its descendants can appear under several list paths.
// Check every distinct instance, including components shared with a static
// subtree. The graph above is already acyclic and depth bounded.
func validateResources(components map[string]Component, edges map[string][]string, data Component) error {
	children := map[string]bool{}
	for _, ids := range edges {
		for _, id := range ids {
			children[id] = true
		}
	}
	seen := map[[2]string]bool{}
	var visit func(string, string) error
	visit = func(id, prefix string) error {
		key := [2]string{id, prefix}
		if seen[key] {
			return nil
		}
		if len(seen) >= 2048 {
			return errors.New("component expansion exceeds limit")
		}
		seen[key] = true
		c := components[id]
		scope := resourceScope{data, prefix}
		if err := scope.checkResources(c); err != nil {
			return fmt.Errorf("%s %q: %w", str(c["component"]), id, err)
		}
		tmpl := obj(c["children"])
		for _, child := range edges[id] {
			if tmpl == nil || child != str(tmpl["componentId"]) {
				if err := visit(child, prefix); err != nil {
					return err
				}
				continue
			}
			path := scope.pointer(str(tmpl["path"]))
			if parts, err := tokens(path); err != nil || len(parts) == 0 {
				return ErrPath
			}
			rows, _ := Resolve(data, path).([]any)
			// Check literals even before a list receives its first row.
			for i := range max(1, len(rows)) {
				if err := visit(child, fmt.Sprintf("%s/%d", path, i)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for id := range components {
		if id == "root" || !children[id] {
			if err := visit(id, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

type resourceScope struct {
	data   Component
	prefix string
}

func (s resourceScope) pointer(path string) string {
	if strings.HasPrefix(path, "/") {
		return path
	}
	if path == "" || path == "." {
		return s.prefix
	}
	return s.prefix + "/" + path
}
func (s resourceScope) checkURL(value any, link bool) error {
	if binding := obj(value); binding != nil {
		path, ok := binding["@path"].(string)
		if !ok || s.prefix == "" && !strings.HasPrefix(path, "/") {
			return errors.New("resource URL requires a literal or a binding in scope")
		}
		path = s.pointer(path)
		if _, err := tokens(path); err != nil {
			return err
		}
		value = Resolve(s.data, path)
		if value == nil {
			return nil
		}
	}
	raw, ok := value.(string)
	if !ok {
		return errors.New("resource URL must resolve to a string")
	}
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") {
		return nil
	}
	if err == nil && link && (u.Scheme == "mailto" || u.Scheme == "tel") {
		return nil
	}
	if !link && strings.HasPrefix(raw, "/pico/media/") {
		id, err := url.PathUnescape(strings.TrimPrefix(raw, "/pico/media/"))
		if err == nil && id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\:?#%\x00\r\n") {
			return nil
		}
	}
	return errors.New("unsupported A2UI resource URL")
}

// Check resource-bearing fields after resolving server-owned data. Client
// renderers must apply the same policy after local input changes.
func (s resourceScope) checkResources(c Component) error {
	checkLink := func(m Component) error {
		if m["@call"] == "openUrl" {
			return s.checkURL(obj(m["args"])["url"], true)
		}
		return nil
	}
	if err := walk(c, checkLink); err != nil {
		return err
	}
	resolve := func(x any) any {
		if path, ok := obj(x)["@path"].(string); ok {
			return Resolve(s.data, s.pointer(path))
		}
		return x
	}
	for _, field := range []string{"url", "posterUrl", "background", "image"} {
		if raw, ok := c[field]; ok {
			if e := s.checkURL(raw, false); e != nil {
				return e
			}
		}
	}
	switch c["component"] {
	case "Graphic":
		shapes, _ := resolve(c["elements"]).([]any)
		if raw, _ := GraphicSVG(str(resolve(c["viewBox"])), shapes); raw == nil || shapes == nil {
			return errors.New("invalid graphic geometry")
		}
	case "McpApp":
		paths := obj(obj(c["data"])["paths"])
		seen := map[string]bool{}
		for _, raw := range paths {
			path := str(raw)
			if parts, e := tokens(path); e != nil || len(parts) == 0 || seen[path] {
				return ErrPath
			}
			seen[path] = true
		}
	case "MediaList", "Timeline", "Comparison", "Hero", "Table":
		for _, key := range []string{"items", "columns"} {
			entries, _ := resolve(c[key]).([]any)
			for _, entry := range entries {
				item := obj(entry)
				for _, field := range []string{"image", "url"} {
					if raw, ok := item[field]; ok {
						if e := s.checkURL(raw, false); e != nil {
							return e
						}
					}
				}
				if e := walk(item["action"], checkLink); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
