package session

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// SessionReader reads conversation state for a session.
type SessionReader interface {
	// GetHistory returns the message history for the session.
	GetHistory(ctx context.Context, key string) ([]providers.Message, error)
	// GetSummary returns the conversation summary, or "" when none is stored.
	GetSummary(ctx context.Context, key string) (string, error)
}

// SessionWriter mutates conversation state. Implementations must be safe for
// concurrent use. A returned error means the change was not persisted and the
// caller decides whether to surface, retry or drop it.
type SessionWriter interface {
	// AddMessage appends a simple role/content message to the session.
	AddMessage(ctx context.Context, sessionKey, role, content string) error
	// AddFullMessage appends a complete message including tool calls.
	AddFullMessage(ctx context.Context, sessionKey string, msg providers.Message) error
	// AppendEntry stores both model content and journal metadata. A ModelOnly
	// entry never exposes its text in the user-facing transcript.
	AppendEntry(ctx context.Context, sessionKey string, entry transcript.Entry) error
	// SetSummary replaces the conversation summary.
	SetSummary(ctx context.Context, key, summary string) error
	// EditHistory applies a model-history cut while preserving transcript metadata.
	EditHistory(ctx context.Context, key string, edit transcript.HistoryEdit) error
	// SetHistory replaces the full message history.
	SetHistory(ctx context.Context, key string, history []providers.Message) error
	// TruncateHistory keeps only the last keepLast messages.
	TruncateHistory(ctx context.Context, key string, keepLast int) error
}

// SessionStore is the persistence surface used by the agent loop: reads,
// writes and lifecycle operations.
//
// DeleteSession and LastActivity are intentionally not part of this
// interface: only the session pruner needs them, and it declares its own
// minimal interfaces (pkg/session/pruner). JSONLBackend still exposes them as
// concrete methods.
type SessionStore interface {
	SessionReader
	SessionWriter
	// Save flushes pending state and compacts storage for the session.
	Save(ctx context.Context, key string) error
	// ListSessions returns all known session keys.
	ListSessions() []string
	// Close releases resources held by the store.
	Close() error
}

// RequestStore is the optional durable admission boundary for transports
// that retry sends after reconnecting. The ID is scoped to one session.
type RequestStore interface {
	RequestSeen(ctx context.Context, key, id string) (bool, error)
	ClaimRequest(ctx context.Context, key, id string) (bool, error)
}

// PresentationStore is the optional delivery capability of a session
// backend. A nil output reads the current view without creating a chat.
type PresentationStore interface {
	Present(ctx context.Context, key string, scope json.RawMessage, out *transcript.Output) (transcript.Commit, error)
}

// CommitHistory publishes history and its summary together when the backend
// supports it. Older stores keep the summary-first contract for compaction.
// On failure their previous summary is restored before returning.
func CommitHistory(
	ctx context.Context,
	store SessionStore,
	key, previous, summary string,
	edit transcript.HistoryEdit,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store, ok := store.(interface {
		CommitHistory(ctx context.Context, key string, edit transcript.HistoryEdit) error
	}); ok {
		edit.Summary = &summary
		return store.CommitHistory(ctx, key, edit)
	}
	if edit.Replace {
		if err := store.SetHistory(ctx, key, edit.Messages); err != nil {
			return err
		}
		return store.SetSummary(ctx, key, summary)
	}
	if err := store.SetSummary(ctx, key, summary); err != nil {
		return err
	}
	err := ctx.Err()
	if err == nil {
		err = store.EditHistory(ctx, key, edit)
	}
	if err != nil {
		return errors.Join(err, store.SetSummary(context.WithoutCancel(ctx), key, previous))
	}
	return nil
}
