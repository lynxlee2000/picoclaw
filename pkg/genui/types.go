package genui

import (
	"time"
)

type Kind string

const (
	KindCard   Kind = "card"
	KindCanvas Kind = "canvas"
)

type Item struct {
	InstanceID string    `json:"instanceId"`
	ID         string    `json:"id"`
	Kind       Kind      `json:"kind"`
	Title      string    `json:"title,omitempty"`
	Revision   uint64    `json:"revision"`
	Fallback   string    `json:"fallback"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`

	Card    *CardDoc         `json:"card,omitempty"`
	History []CanvasRevision `json:"history,omitempty"`
	Canvas  *CanvasDoc       `json:"canvas,omitempty"`
}

type OpKind string

const (
	OpUpsertCard   OpKind = "upsert_card"
	OpPatchCard    OpKind = "patch_card"
	OpUpsertCanvas OpKind = "upsert_canvas"
	OpPatchCanvas  OpKind = "patch_canvas"
	OpDelete       OpKind = "delete"
)

type CardDoc struct {
	Surface string         `json:"surface,omitempty"`
	Accent  string         `json:"accent,omitempty"`
	Compact bool           `json:"compact,omitempty"`
	Stage   bool           `json:"stage,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
	Root    Node           `json:"root"`
}

type CanvasKind string

const (
	CanvasHTML    CanvasKind = "html"
	CanvasSVG     CanvasKind = "svg"
	CanvasMermaid CanvasKind = "mermaid"
)

type CanvasDoc struct {
	Kind        CanvasKind `json:"kind"`
	Source      string     `json:"source"`
	Summary     string     `json:"summary,omitempty"`
	Interactive bool       `json:"interactive,omitempty"`
	AspectHint  string     `json:"aspectHint,omitempty"`
}

type CanvasRevision struct {
	Revision uint64    `json:"revision"`
	Canvas   CanvasDoc `json:"canvas"`
}

type Edit struct {
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
}

type Patch struct {
	Path   string `json:"path,omitempty"`
	Value  any    `json:"value,omitempty"`
	NodeID string `json:"nodeId,omitempty"`
	Node   *Node  `json:"node,omitempty"`
}

type Op struct {
	Revision   uint64     `json:"revision,omitempty"`
	Kind       OpKind     `json:"kind"`
	ID         string     `json:"id"`
	InstanceID string     `json:"instanceId,omitempty"`
	Title      string     `json:"title,omitempty"`
	Card       *CardDoc   `json:"card,omitempty"`
	Canvas     *CanvasDoc `json:"canvas,omitempty"`
	Patches    []Patch    `json:"patches,omitempty"`
	Edits      []Edit     `json:"edits,omitempty"`
}

type Batch struct {
	Operations []Op
	PreviewID  string
}

const PresentationType = "genui"

func (*Batch) PresentationType() string { return PresentationType }

type ClientEvent struct {
	InstanceID  string         `json:"instanceId"`
	ID          string         `json:"id"`
	Kind        Kind           `json:"kind"`
	Revision    uint64         `json:"revision"`
	Name        string         `json:"name"`
	Payload     map[string]any `json:"payload,omitempty"`
	UserMessage string         `json:"userMessage,omitempty"`
}

type Action struct {
	Type        string         `json:"type"`
	Path        string         `json:"path,omitempty"`
	Value       any            `json:"value,omitempty"`
	By          float64        `json:"by,omitempty"`
	Min         *float64       `json:"min,omitempty"`
	Max         *float64       `json:"max,omitempty"`
	Actions     []Action       `json:"actions,omitempty"`
	Event       string         `json:"event,omitempty"`
	Validate    bool           `json:"validate,omitempty"`
	Payload     map[string]any `json:"payload,omitempty"`
	UserMessage string         `json:"userMessage,omitempty"`
	URL         string         `json:"url,omitempty"`
}

type Node struct {
	Type          string         `json:"type"`
	ID            string         `json:"id,omitempty"`
	Weight        float64        `json:"weight,omitempty"`
	Visible       any            `json:"visible,omitempty"`
	Each          string         `json:"each,omitempty"`
	Filter        any            `json:"filter,omitempty"`
	Checks        []any          `json:"checks,omitempty"`
	Accessibility map[string]any `json:"accessibility,omitempty"`
	Action        *Action        `json:"action,omitempty"`
	Props         map[string]any `json:"props,omitempty"`
	Children      []Node         `json:"children,omitempty"`
}
