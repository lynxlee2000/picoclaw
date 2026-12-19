package genui

import (
	"encoding/json"
	"slices"
	"strings"
)

// CompileCardPreview extracts a best-effort renderable CardDoc from partially
// streamed render_card JSON arguments, pruning incomplete trailing nodes rather
// than discarding the entire card while tokens are still arriving.
func CompileCardPreview(raw string) (*CardDoc, bool) {
	args, ok := ParsePartialObject(raw)
	if !ok {
		return nil, false
	}
	rawCard := args["card"]
	if rawCard == nil {
		return nil, false
	}
	b, err := json.Marshal(rawCard)
	if err != nil {
		return nil, false
	}
	var c CardDoc
	if json.Unmarshal(b, &c) != nil {
		return nil, false
	}
	if !slices.Contains(commonFields["surface"].Enum, c.Surface) {
		c.Surface = ""
	}
	if !slices.Contains(commonFields["accent"].Enum, c.Accent) {
		c.Accent = ""
	}
	if dataBytes, err := json.Marshal(c.Data); err != nil || len(dataBytes) > MaxCardDataBytes {
		c.Data = nil
	}
	count := 0
	ids := map[string]bool{}
	root, ok := prunePreviewNode(c.Root, 0, &count, ids)
	if !ok {
		return nil, false
	}
	c.Root = root
	if c.Validate() != nil {
		return nil, false
	}
	return &c, true
}

func prunePreviewNode(n Node, depth int, count *int, ids map[string]bool) (Node, bool) {
	if depth > MaxCardDepth || *count >= MaxCardNodes {
		return Node{}, false
	}
	allowed, ok := catalog[n.Type]
	if !ok {
		return Node{}, false
	}
	if n.Weight < 0 {
		n.Weight = 0
	}
	if n.ID != "" {
		if ids[n.ID] {
			n.ID = ""
		} else {
			ids[n.ID] = true
		}
	}
	if n.Each != "" {
		if bindings(n.Each, 0) != nil || !validEach(n.Each) {
			n.Each = ""
			n.Filter = nil
		}
	}
	if n.Visible != nil && (bindings(n.Visible, 0) != nil || !booleanBinding(n.Visible)) {
		n.Visible = nil
	}
	if n.Filter != nil && (n.Each == "" || bindings(n.Filter, 0) != nil || !booleanBinding(n.Filter)) {
		n.Filter = nil
	}
	if n.Checks != nil && bindings(n.Checks, 0) != nil {
		n.Checks = nil
	}
	if n.Accessibility != nil && bindings(n.Accessibility, 0) != nil {
		n.Accessibility = nil
	}
	if n.Action != nil && !n.Action.valid(0) {
		n.Action = nil
	}
	if n.Type == "Button" && n.Action == nil {
		// Streaming previews disable buttons anyway; attach a safe valid action so
		// partially streamed buttons can still appear progressively before their
		// action block finishes.
		n.Action = &Action{Type: "openStage"}
	}

	cleanProps := make(map[string]any, len(n.Props))
	for k, v := range n.Props {
		field, known := allowed.fields[k]
		if !known || bindings(v, 0) != nil {
			continue
		}
		if s, ok := v.(string); ok {
			if len(field.Enum) > 0 && !slices.Contains(field.Enum, s) {
				continue
			}
		}
		cleanProps[k] = v
	}
	n.Props = cleanProps

	if allowed.AllowsChild {
		*count++
		var kept []Node
		for _, ch := range n.Children {
			if p, ok := prunePreviewNode(ch, depth+1, count, ids); ok {
				kept = append(kept, p)
			}
		}
		n.Children = kept
	} else {
		n.Children = nil
		*count++
	}

	// Children were checked as they were retained. CompileCardPreview checks
	// whole-tree limits once after pruning.
	probe := CardDoc{Root: n}
	probe.Root.Children = nil
	if probe.Validate() != nil {
		return Node{}, false
	}
	// Avoid emitting an empty container before any child or visible heading arrives.
	if one(n.Type, "Stack Grid ScrollRow") && len(n.Children) == 0 {
		return Node{}, false
	}
	return n, true
}

func validEach(p string) bool {
	probe := CardDoc{Root: Node{Type: "Stack", Each: p}}
	return probe.Validate() == nil
}

func ExtractCanvasPreview(raw string) (title string, kind CanvasKind, chunk string, ok bool) {
	args, _ := ParsePartialObject(raw)
	title, _ = args["title"].(string)
	k, _ := args["kind"].(string)
	chunk, _ = args["source"].(string)
	if !one(k, "html svg mermaid") || len(chunk) > MaxCanvasBytes {
		return "", "", "", false
	}
	title = strings.TrimSpace(title)
	if title == "" && strings.TrimSpace(chunk) == "" {
		return "", "", "", false
	}
	if title == "" {
		title = "Canvas"
	}
	return title, CanvasKind(k), chunk, true
}
