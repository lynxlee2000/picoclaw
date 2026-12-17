package a2ui

import "strings"

// PreviewResult holds an ephemeral, best-effort A2UI surface compiled from a
// partially streamed render_ui tool call.
type PreviewResult struct {
	Surface         *Surface
	TargetSurfaceID string
}

// CompilePreview parses a potentially truncated render_ui JSON arguments string
// and builds a safe, deterministic-ID preview Surface suitable for progressive
// rendering before the tool call finishes.
func CompilePreview(rawArgs, previewID, defaultTarget string, revision uint64) (*PreviewResult, bool) {
	if previewID == "" || len(rawArgs) == 0 || len(rawArgs) > MaxBatchBytes {
		return nil, false
	}
	if revision == 0 {
		revision = 1
	}
	args, ok := ParsePartialObject(rawArgs)
	if !ok {
		return nil, false
	}

	var target string
	if rawTarget, ok := args["surface_id"].(string); ok {
		rawTarget = strings.TrimSpace(rawTarget)
		if rawTarget != "" && len(rawTarget) <= MaxIDBytes {
			target = rawTarget
		}
	}
	newCard, _ := args["new_card"].(bool)
	if target == "" && !newCard {
		target = strings.TrimSpace(defaultTarget)
	}

	if layout, ok := args["layout"].([]any); ok && len(layout) > 0 {
		return compileLayoutPreview(layout, previewID, target, revision)
	}
	if messages, ok := args["messages"].([]any); ok && len(messages) > 0 {
		return compileMessagesPreview(messages, previewID, revision)
	}
	return nil, false
}

func sanitizePreviewPrefix(previewID string) string {
	var b strings.Builder
	b.WriteString("pv")
	for i := 0; i < len(previewID) && b.Len() < 32; i++ {
		ch := previewID[i]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func compileLayoutPreview(raw []any, previewID, target string, revision uint64) (*PreviewResult, bool) {
	b := layoutBuilder{
		prefix:  sanitizePreviewPrefix(previewID),
		preview: true,
		byID:    make(map[string]Component, 16),
		fields:  make(map[string]any),
	}
	if b.node(layoutRoot(raw), "r", 0) == "" || len(b.nodes) == 0 {
		return nil, false
	}
	surfaceID := target
	if surfaceID == "" {
		surfaceID = "preview-" + previewID
	}
	surf := &Surface{
		Version:    Version,
		ID:         surfaceID,
		InstanceID: "preview-" + previewID,
		CatalogID:  PicoClawCatalogID,
		Components: make(map[string]Component, len(b.nodes)),
		Data:       map[string]any{"_layout": map[string]any{b.prefix: b.fields}},
		Revision:   revision,
	}
	surf.putComponents(b.nodes)
	if surf.RootID() == "" || surf.prepare() != nil || checkSize("surface", surf, MaxBatchBytes) != nil {
		return nil, false
	}
	return &PreviewResult{Surface: surf, TargetSurfaceID: target}, true
}

func compileMessagesPreview(raw []any, previewID string, revision uint64) (*PreviewResult, bool) {
	surf := &Surface{
		Version:    Version,
		InstanceID: "preview-" + previewID,
		CatalogID:  PicoClawCatalogID,
		Components: make(map[string]Component),
		Data:       map[string]any{},
		Revision:   revision,
	}
	var targetSurfaceID string
	created := false

	for _, item := range raw {
		ops, err := ParseValue([]any{item})
		if err == nil && len(ops) == 1 && ValidateMessages(ops) == nil {
			op := ops[0]
			if op.CreateSurface != nil {
				if created && op.CreateSurface.SurfaceID != surf.ID {
					continue
				}
				op.CreateSurface.InstanceID = "preview-" + previewID
				if surf.applyValidated(op) == nil {
					created = true
					targetSurfaceID = ""
				}
				continue
			}
			if op.DeleteSurface != nil {
				continue
			}
			id := op.SurfaceID()
			if id == "" || (surf.ID != "" && surf.ID != id) {
				continue
			}
			if surf.ID == "" {
				surf.ID = id
				targetSurfaceID = id
			}
			_ = surf.applyValidated(op)
			continue
		}

		// Best-effort partial extraction for an in-progress updateComponents or
		// createSurface message whose trailing component is not yet complete.
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if rawUC, ok := m["updateComponents"].(map[string]any); ok {
			applyPartialComponents(surf, rawUC, &targetSurfaceID, created)
		} else if rawCS, ok := m["createSurface"].(map[string]any); ok && !created {
			if id, _ := rawCS["surfaceId"].(string); id != "" && len(id) <= MaxIDBytes {
				surf.ID = id
				if cat, _ := rawCS["catalogId"].(string); knownCatalog(cat) {
					surf.CatalogID = cat
				}
				if dm, ok := rawCS["dataModel"].(map[string]any); ok {
					surf.Data = deepCloneMap(dm)
				}
				created = true
				targetSurfaceID = ""
				applyPartialComponents(surf, rawCS, &targetSurfaceID, created)
			}
		}
	}

	surf.InstanceID = "preview-" + previewID
	surf.Revision = revision
	if surf.RootID() == "" || surf.prepare() != nil || checkSize("surface", surf, MaxBatchBytes) != nil {
		return nil, false
	}
	return &PreviewResult{Surface: surf, TargetSurfaceID: targetSurfaceID}, true
}

func applyPartialComponents(surf *Surface, container map[string]any, targetSurfaceID *string, created bool) {
	if id, _ := container["surfaceId"].(string); id != "" && len(id) <= MaxIDBytes {
		if surf.ID == "" {
			surf.ID = id
			if !created {
				*targetSurfaceID = id
			}
		} else if surf.ID != id {
			return
		}
	}
	rawComps, ok := container["components"].([]any)
	if !ok {
		return
	}
	for _, rawComp := range rawComps {
		if len(surf.Components) >= MaxComponents {
			break
		}
		cm, ok := rawComp.(map[string]any)
		if !ok {
			continue
		}
		comp, err := ParseComponent(cm)
		if err != nil || validateCatalogs([]Component{comp}, surf.CatalogID) != nil {
			continue
		}
		if spec := catalog[comp.Component]; spec.inspect != nil {
			if _, err := spec.inspect(surf, comp, "/", false); err != nil {
				continue
			}
		}
		surf.putComponents([]Component{comp})
	}
}
