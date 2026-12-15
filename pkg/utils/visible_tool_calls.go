package utils

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type VisibleToolCall struct {
	ID           string                       `json:"id,omitempty"`
	Type         string                       `json:"type,omitempty"`
	Function     *VisibleToolCallFunction     `json:"function,omitempty"`
	ExtraContent *VisibleToolCallExtraContent `json:"extra_content,omitempty"`
	Input        string                       `json:"input,omitempty"`
	Output       string                       `json:"output,omitempty"`
	State        string                       `json:"state,omitempty"`
}

type VisibleToolCallFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type VisibleToolCallExtraContent struct {
	ToolFeedbackExplanation string `json:"tool_feedback_explanation,omitempty"`
}

func BuildVisibleToolCalls(
	toolCalls []providers.ToolCall,
	maxArgsLen int,
) []VisibleToolCall {
	if len(toolCalls) == 0 {
		return nil
	}

	visible := make([]VisibleToolCall, 0, len(toolCalls))
	for _, tc := range toolCalls {
		name, args := transcript.VisibleToolCallNameAndArguments(tc)
		if !transcript.ToolVisible(name) {
			continue
		}
		explanation := ""
		if tc.ExtraContent != nil {
			explanation = strings.TrimSpace(tc.ExtraContent.ToolFeedbackExplanation)
		}
		if name == "" && explanation == "" && args == "" {
			continue
		}

		visible = append(visible, FormatToolCall(tc.ID, tc.Type, name, args, explanation, maxArgsLen))
	}

	if len(visible) == 0 {
		return nil
	}
	return visible
}

// FormatToolCall uses the same input and preview formatting for live and
// recorded tool calls. Format the full input only once.
func FormatToolCall(id, kind, name, args, explanation string, maxLen int) VisibleToolCall {
	call := VisibleToolCall{ID: strings.TrimSpace(id), Type: strings.TrimSpace(kind), Input: formatToolInput(args)}
	if call.Type == "" {
		call.Type = "function"
	}
	if name != "" || call.Input != "" {
		preview := call.Input
		if maxLen > 0 {
			preview = Truncate(preview, maxLen)
		}
		call.Function = &VisibleToolCallFunction{Name: name, Arguments: preview}
	}
	if explanation != "" {
		call.ExtraContent = &VisibleToolCallExtraContent{ToolFeedbackExplanation: explanation}
	}
	return call
}

func VisibleToolCallArgumentsPreview(tc providers.ToolCall, maxLen int) string {
	_, argsJSON := transcript.VisibleToolCallNameAndArguments(tc)
	input := formatToolInput(argsJSON)
	if maxLen > 0 {
		return Truncate(input, maxLen)
	}
	return input
}

func formatToolInput(argsJSON string) string {
	if argsJSON == "" {
		return ""
	}

	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(argsJSON), "", "  "); err == nil {
		argsJSON = pretty.String()
	}
	return argsJSON
}
