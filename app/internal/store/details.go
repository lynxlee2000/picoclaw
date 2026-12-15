package store

import (
	"context"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (s *AppStore) PushDetail(route DetailRoute) error {
	s.mu.Lock()
	if route.GatewayID == "" {
		route.GatewayID = s.activeID
	}
	node := s.nodeLocked(route.GatewayID)
	if node == nil || node.ctx.Err() != nil {
		s.mu.Unlock()
		return errGatewayDisconnected
	}
	route.Loading, route.Error = route.Kind != "", nil
	var (
		ctx    context.Context
		cancel context.CancelFunc = func() {}
	)
	if route.Loading {
		ctx, cancel = context.WithCancel(node.ctx)
	}
	state := &detailState{DetailRoute: cloneDetail(route), cancel: cancel}
	s.details = append(s.details, state)
	s.mu.Unlock()
	s.notify()
	if route.Loading {
		go func() {
			defer cancel()
			s.loadDetail(ctx, node.client, state, route)
		}()
	}
	return nil
}

func (s *AppStore) PopDetail() {
	s.mu.Lock()
	if last := len(s.details) - 1; last >= 0 {
		s.details[last].cancel()
		s.details[last] = nil
		s.details = s.details[:last]
	}
	s.mu.Unlock()
	s.notify()
}

func (s *AppStore) loadDetail(ctx context.Context, c *client.GatewayClient, state *detailState, route DetailRoute) {
	switch route.Kind {
	case "file":
		file, etag, err := c.GetWorkspaceFile(ctx, route.Target)
		route.ETag, route.Error = etag, err
		if err == nil {
			route.File = &file
		}
	case "attachment":
		data, err := c.Media(ctx, route.Target)
		route.Error = err
		if err == nil && utf8.Valid(data) && !slices.Contains(data, 0) {
			const previewLimit = 384 << 10
			text := data
			if len(text) > previewLimit {
				end := previewLimit
				for !utf8.RuneStart(text[end]) {
					end--
				}
				text = text[:end]
			}
			route.File = &protocol.WorkspaceFileContent{Path: route.Title, Content: string(text), Truncated: len(text) < len(data)}
		}
	case "skill":
		skill, err := c.GetSkill(ctx, route.Target)
		route.Error = err
		if err == nil {
			route.Skill = &skill
		}
	case "cron":
		jobs, err := c.ListCronJobs(ctx)
		route.Error = err
		if i := slices.IndexFunc(jobs, func(job client.CronJob) bool { return job.ID == route.Target }); i >= 0 {
			route.Cron = &jobs[i]
		} else if err == nil {
			route.Error = errors.New("cron job not found")
		}
	case "channel":
		channels, err := c.GetChannelsStatus(ctx)
		route.Error = err
		if channel, ok := channels[route.Target]; ok {
			route.Channel = &channel
		} else if err == nil && route.Channel == nil {
			route.Error = errors.New("channel not found")
		}
	default:
		route.Error = errors.New("unknown detail route")
	}
	route.Loading = false
	s.mu.Lock()
	active := ctx.Err() == nil
	if active {
		state.DetailRoute = route
	}
	s.mu.Unlock()
	if active {
		s.notify()
	}
}
