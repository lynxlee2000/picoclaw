package agent

import (
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
	"github.com/sipeed/picoclaw/pkg/routing"
	"github.com/sipeed/picoclaw/pkg/session"
)

// DispatchRequest is the normalized runtime input passed into the agent loop
// after routing and session allocation have completed.
type DispatchRequest struct {
	SessionKey     string
	SessionAliases []string
	InboundContext *bus.InboundContext
	RouteResult    *routing.ResolvedRoute
	SessionScope   *session.SessionScope
	UserMessage    string
	Media          []string
	Attachments    []protocoltypes.Attachment
}

func (r DispatchRequest) Interaction() *bus.Interaction {
	if r.InboundContext == nil {
		return nil
	}
	return r.InboundContext.Interaction
}

func (r DispatchRequest) HasMedia() bool {
	return len(r.Media) > 0 || len(r.Attachments) > 0
}

func (r DispatchRequest) Channel() string {
	if r.InboundContext == nil {
		return ""
	}
	return r.InboundContext.Channel
}

func (r DispatchRequest) ChatID() string {
	if r.InboundContext == nil {
		return ""
	}
	return r.InboundContext.ChatID
}

func (r DispatchRequest) MessageID() string {
	if r.InboundContext == nil {
		return ""
	}
	return r.InboundContext.MessageID
}

func (r DispatchRequest) UserRecordID() string {
	if r.InboundContext == nil {
		return ""
	}
	return r.InboundContext.UserRecordID
}

func (r DispatchRequest) ReplyRecordID() string {
	if r.InboundContext == nil {
		return ""
	}
	return r.InboundContext.ReplyRecordID
}

func (r DispatchRequest) ReplyToMessageID() string {
	if r.InboundContext == nil {
		return ""
	}
	return r.InboundContext.ReplyToMessageID
}

func (r DispatchRequest) SenderID() string {
	if r.InboundContext == nil {
		return ""
	}
	return r.InboundContext.SenderID
}

func inferChatTypeFromSessionScope(scope *session.SessionScope) string {
	if scope == nil || len(scope.Values) == 0 {
		return ""
	}
	chatValue := strings.TrimSpace(scope.Values["chat"])
	if chatValue == "" {
		return ""
	}
	chatType, _, ok := strings.Cut(chatValue, ":")
	if !ok {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(chatType))
}
