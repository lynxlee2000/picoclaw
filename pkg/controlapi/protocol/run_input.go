package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// RunAgentInput is the unwrapped request sent on the negotiated WebSocket.
// The Gateway owns the thread journal. Only the last user message is new;
// earlier messages never overwrite server history or authorize tool calls.
type RunAgentInput struct {
	ThreadID        string            `json:"threadId"`
	RunID           string            `json:"runId"`
	ProtocolVersion string            `json:"protocolVersion,omitempty"`
	Messages        []InputMessage    `json:"messages"`
	ForwardedProps  json.RawMessage   `json:"forwardedProps,omitempty"`
	Tools           []json.RawMessage `json:"tools,omitempty"`
	Context         []json.RawMessage `json:"context,omitempty"`
	Resume          []json.RawMessage `json:"resume,omitempty"`
}

type InputMessage struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type ContentPart struct {
	Type     string       `json:"type"`
	Text     string       `json:"text,omitempty"`
	Source   *PartSource  `json:"source,omitempty"`
	Metadata PartMetadata `json:"metadata,omitzero"`
}

type PartSource struct {
	Type     string `json:"type"`
	Value    string `json:"value"`
	MIMEType string `json:"mimeType,omitempty"`
}

type PartMetadata struct {
	Filename string `json:"filename,omitempty"`
}

type RunOptions struct {
	Stream        *bool  `json:"stream,omitempty"`
	ModelID       string `json:"model_id,omitempty"`
	ThinkingLevel string `json:"thinking_level,omitempty"`
}

// UserInput is an internal normalized request, not a second wire format.
type UserInput struct {
	ClientMessageID string
	Content         string
	Attachments     []Attachment
	Stream          *bool
	ModelID         string
	ThinkingLevel   string
}

func NewRunInput(threadID, runID string, input UserInput) (RunAgentInput, error) {
	if threadID == "" || runID == "" || input.ClientMessageID == "" {
		return RunAgentInput{}, errors.New("thread, run and message IDs are required")
	}
	m := InputMessage{ID: input.ClientMessageID, Role: "user"}
	var body any = input.Content
	if len(input.Attachments) > 0 {
		parts := make([]ContentPart, 0, 1+len(input.Attachments))
		if input.Content != "" {
			parts = append(parts, ContentPart{Type: "text", Text: input.Content})
		}
		for _, a := range input.Attachments {
			kind := a.Type
			if kind == "" || kind == "file" {
				kind = "document"
			}
			src := PartSource{Type: "url", Value: a.URL, MIMEType: a.ContentType}
			if data, ok := strings.CutPrefix(a.URL, "data:"); ok {
				if mime, value, ok := strings.Cut(data, ";base64,"); ok {
					src = PartSource{Type: "data", Value: value, MIMEType: mime}
				}
			}
			parts = append(parts, ContentPart{Type: kind, Source: &src, Metadata: PartMetadata{Filename: a.Filename}})
		}
		body = parts
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return RunAgentInput{}, err
	}
	m.Content = raw
	r := RunAgentInput{
		ThreadID:        threadID,
		RunID:           runID,
		ProtocolVersion: AGUIProtocolVersion,
		Messages:        []InputMessage{m},
	}
	if input.Stream != nil || strings.TrimSpace(input.ModelID) != "" || strings.TrimSpace(input.ThinkingLevel) != "" {
		r.ForwardedProps, err = json.Marshal(RunOptions{
			Stream:        input.Stream,
			ModelID:       strings.TrimSpace(input.ModelID),
			ThinkingLevel: strings.TrimSpace(input.ThinkingLevel),
		})
	}
	return r, err
}

func (r RunAgentInput) Frame() StreamFrame {
	var id string
	if n := len(r.Messages); n > 0 {
		id = r.Messages[n-1].ID
	}
	return StreamFrame{Type: FrameRun, SessionID: r.ThreadID, ID: id, Run: &r}
}

// Input validates application capabilities after receipt lookup, before
// accepting media or passing any instructions to the agent.
func (r RunAgentInput) Input() (UserInput, error) {
	if len(r.Messages) == 0 || r.RunID == "" || r.ThreadID == "" || len(r.RunID) > 256 || len(r.ThreadID) > 256 {
		return UserInput{}, errors.New("missing or invalid thread, run, or message")
	}
	if r.ProtocolVersion != "" && r.ProtocolVersion != AGUIProtocolVersion {
		return UserInput{}, errors.New("unsupported AG-UI protocol version")
	}
	if len(r.Tools) > 0 || len(r.Resume) > 0 || len(r.Context) > 0 {
		return UserInput{}, errors.New("client tools, ambient context and interrupt resume are not supported")
	}
	msg := r.Messages[len(r.Messages)-1]
	if msg.Role != "user" || msg.ID == "" || len(msg.ID) > 256 {
		return UserInput{}, errors.New("a user message with an ID is required")
	}
	var options RunOptions
	if len(r.ForwardedProps) > 0 {
		if err := json.Unmarshal(r.ForwardedProps, &options); err != nil {
			return UserInput{}, err
		}
	}
	input := UserInput{
		ClientMessageID: msg.ID,
		Stream:          options.Stream,
		ModelID:         strings.TrimSpace(options.ModelID),
		ThinkingLevel:   strings.TrimSpace(options.ThinkingLevel),
	}
	raw := bytes.TrimSpace(msg.Content)
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &input.Content); err != nil {
			return UserInput{}, err
		}
		return input, nil
	}
	var parts []ContentPart
	if err := json.Unmarshal(raw, &parts); err != nil || parts == nil {
		return UserInput{}, errors.New("invalid message content")
	}
	var text strings.Builder
	for _, part := range parts {
		kind := part.Type
		switch kind {
		case "text":
			text.WriteString(part.Text)
			continue
		case "document":
			kind = "file"
		case "image", "audio":
		default:
			return UserInput{}, errors.New("unsupported message part")
		}
		// Never dereference a remote URL or an arbitrary filesystem path.
		src := part.Source
		if src == nil || src.Type != "data" || src.MIMEType == "" || strings.ContainsAny(src.MIMEType, ",;\r\n") {
			return UserInput{}, errors.New("expected an inline data source")
		}
		input.Attachments = append(input.Attachments, Attachment{
			Type: kind, Filename: part.Metadata.Filename, URL: "data:" + src.MIMEType + ";base64," + src.Value,
		})
	}
	input.Content = text.String()
	return input, nil
}
