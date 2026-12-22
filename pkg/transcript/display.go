package transcript

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/sipeed/picoclaw/pkg/media/upload"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

// Call is the public part of a recorded tool invocation. Provider-specific
// metadata stays in the model record.
type Call struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Arguments   string `json:"arguments,omitempty"`
	Type        string `json:"type,omitempty"`
	Explanation string `json:"explanation,omitempty"`
}

func (call Call) Feedback() string {
	if call.Name != "message" {
		return ""
	}
	var args struct {
		Content string `json:"content"`
	}
	if json.Unmarshal([]byte(call.Arguments), &args) != nil || strings.TrimSpace(args.Content) == "" {
		return ""
	}
	return args.Content
}

// PublicCall keeps the AG-UI call boundary on a presentation-only step
// without publishing its document, private arguments or explanation.
func PublicCall(call protocoltypes.ToolCall, explanations bool) Call {
	name, args := VisibleToolCallNameAndArguments(call)
	c := Call{ID: strings.TrimSpace(call.ID), Name: name, Arguments: args, Type: call.Type}
	if !ToolDetailsVisible(name) {
		c.Arguments = "{}"
	} else if explanations && call.ExtraContent != nil {
		c.Explanation = strings.TrimSpace(call.ExtraContent.ToolFeedbackExplanation)
	}
	return c
}

func (row Row) VisibleCalls(explanations bool) []Call {
	var calls []Call
	for _, tc := range row.ToolCalls {
		if c := PublicCall(tc, explanations); c.Name != "" {
			calls = append(calls, c)
		}
	}
	return calls
}

func Reasoning(content, thought string) string {
	thought = strings.TrimSpace(thought)
	if thought == "" || thought == strings.TrimSpace(content) {
		return ""
	}
	return thought
}

func MediaID(ref string) string {
	id, ok := strings.CutPrefix(strings.TrimSpace(ref), "media://")
	if !ok || id == "." || id == ".." || strings.ContainsAny(id, "/\\:\x00") {
		return ""
	}
	return id
}

func PublicURL(file protocoltypes.Attachment) string {
	raw := strings.TrimSpace(file.URL)
	if raw == "" {
		raw = strings.TrimSpace(file.Ref)
	}
	if strings.HasPrefix(raw, "data:image/") {
		return raw
	}
	if u, err := url.Parse(
		raw,
	); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" &&
		u.User == nil {
		return raw
	}
	return ""
}

func (row Row) hasMedia() bool {
	if len(row.Media) > 0 {
		return true
	}
	for _, file := range row.Attachments {
		if MediaID(file.Ref) != "" {
			return true
		}
		if _, _, ok := upload.Parts(file.Ref); ok || PublicURL(file) != "" {
			return true
		}
	}
	return false
}

// DisplaySize counts the same body, tool batch, feedback and optional
// reasoning rows that the chat clients display, without retaining their text.
func (row Row) DisplaySize() (messages, withThoughts int) {
	messages, withThoughts, _ = row.DisplayCounts()
	return messages, withThoughts
}

// DisplayCounts also returns the number of selectable body rows. They
// follow optional reasoning and precede any tool activity for this record.
func (row Row) DisplayCounts() (messages, withThoughts, bodies int) {
	if row.Role != "user" && row.Role != "assistant" {
		return 0, 0, 0
	}
	content := row.Content
	if row.Role == "assistant" {
		calls := row.VisibleCalls(false)
		if len(calls) > 0 {
			messages++
			for _, c := range calls {
				if c.Feedback() != "" {
					messages++
				}
			}
		}
	}
	if row.Split && strings.TrimSpace(content) != "" {
		bodies = len(SplitByMarker(content))
	} else if row.SurfaceID != "" || strings.TrimSpace(content) != "" || row.hasMedia() {
		bodies = 1
	}
	messages += bodies
	withThoughts = messages
	if row.Role == "assistant" && Reasoning(row.Content, row.ReasoningContent) != "" {
		withThoughts++
	}
	return messages, withThoughts, bodies
}

// VisibleDelta updates the retained chat count without replaying earlier
// entries. Card updates keep their position, and evictions retain a caption.
func (r Record) VisibleDelta() int {
	if d := r.Presentation; d != nil && d.Epoch != "" {
		n := -len(d.Deleted)
		for _, v := range d.Surfaces {
			if v.Created {
				n++
			}
		}
		return n
	}
	if row, ok := r.ForTranscript(0); ok {
		n, _ := row.DisplaySize()
		return n
	}
	return 0
}

func VisibleToolCallNameAndArguments(tc protocoltypes.ToolCall) (string, string) {
	name := strings.TrimSpace(tc.Name)
	argsJSON := ""
	if tc.Function != nil {
		if name == "" {
			name = strings.TrimSpace(tc.Function.Name)
		}
		argsJSON = strings.TrimSpace(tc.Function.Arguments)
	}
	if argsJSON == "" && len(tc.Arguments) > 0 {
		if encodedArgs, err := json.Marshal(tc.Arguments); err == nil {
			argsJSON = string(encodedArgs)
		}
	}
	return name, strings.TrimSpace(argsJSON)
}

// ContinuationHint is for text-only channels. Structured tool rows already
// follow the request and must not repeat it as an explanation.
const ContinuationHint = "Continuing the current task."

// DistinctToolExplanation keeps the assistant body authoritative even when
// a tool card uses a path or command instead of showing its explanation.
func DistinctToolExplanation(content, explanation string) string {
	if explanation == "" || strings.HasPrefix(strings.TrimSpace(explanation), ContinuationHint+": ") ||
		strings.Join(strings.Fields(content), " ") == strings.Join(strings.Fields(explanation), " ") {
		return ""
	}
	return explanation
}
