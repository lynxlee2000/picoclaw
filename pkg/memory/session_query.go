package memory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/providers"
)

var ErrInvalidFork = errors.New("invalid fork position or destination")

func (s *JSONLStore) ListSessionMetas(ctx context.Context) ([]SessionMeta, error) {
	items := make([]SessionMeta, 0)
	for _, key := range s.ListSessions() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		meta, err := s.GetSessionMeta(ctx, key)
		if err != nil {
			return nil, err
		}
		if !meta.UpdatedAt.IsZero() {
			items = append(items, meta)
		}
	}
	slices.SortStableFunc(items, func(a, b SessionMeta) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return items, nil
}

func (s *JSONLStore) GetSessionPage(ctx context.Context, key string, before, limit int) (SessionMeta, []providers.Message, int, error) {
	key, found, err := s.ResolveSessionKey(ctx, key)
	if err != nil {
		return SessionMeta{}, nil, 0, err
	}
	if !found {
		return SessionMeta{}, nil, 0, os.ErrNotExist
	}
	lock := s.sessionLock(key)
	lock.Lock()
	defer lock.Unlock()
	if !s.sessionExists(key) {
		return SessionMeta{}, nil, 0, os.ErrNotExist
	}
	meta, err := s.readMeta(key)
	if err != nil {
		return meta, nil, 0, err
	}
	history, err := readMessages(s.jsonlPath(key), meta.Skip)
	if err != nil {
		return meta, nil, 0, err
	}
	end := len(history)
	if before >= 0 {
		end = min(before, end)
	}
	start := max(0, end-max(1, limit))
	return meta, history[start:end], start, nil
}

func (s *JSONLStore) SearchSessions(ctx context.Context, query string, limit int) ([]SessionMeta, error) {
	list, err := s.ListSessionMetas(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]SessionMeta, 0)
	query = strings.ToLower(strings.TrimSpace(query))
	for _, meta := range list {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_, messages, _, err := s.GetSessionPage(ctx, meta.Key, -1, max(1, meta.Count))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if strings.Contains(strings.ToLower(meta.Key+" "+meta.ForkTitle), query) || slices.ContainsFunc(messages, func(msg providers.Message) bool {
			return strings.Contains(strings.ToLower(msg.Content), query)
		}) {
			items = append(items, meta)
		}
		if len(items) >= limit {
			break
		}
	}
	return items, nil
}

func (s *JSONLStore) ForkSession(ctx context.Context, source string, at int, key, title string, scope json.RawMessage) error {
	canonical, found, err := s.ResolveSessionKey(ctx, source)
	if err != nil {
		return err
	}
	if !found {
		return os.ErrNotExist
	}
	unlock := s.lockSessionPair(canonical, key)
	defer unlock()
	if !s.sessionExists(canonical) {
		return os.ErrNotExist
	}
	if key == "" || s.sessionExists(key) {
		return ErrInvalidFork
	}
	meta, err := s.readMeta(canonical)
	if err != nil {
		return err
	}
	history, err := readMessages(s.jsonlPath(canonical), meta.Skip)
	if err != nil {
		return err
	}
	if at == -1 {
		at = len(history)
	}
	if at < 0 || at > len(history) {
		return ErrInvalidFork
	}
	now := time.Now()
	fork := SessionMeta{Key: key, ForkedFrom: canonical, ForkTitle: title, ForkIndex: at,
		ForkDepth: meta.ForkDepth + 1, CreatedAt: now, UpdatedAt: now, Count: at, Scope: scope, UsageTracked: true}
	if err := s.rewriteJSONL(key, history[:at]); err != nil {
		return err
	}
	if err := s.writeMeta(key, fork); err != nil {
		return errors.Join(err, os.Remove(s.jsonlPath(key)))
	}
	s.index.store(key, nil)
	return nil
}
