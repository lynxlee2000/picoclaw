package store

import (
	"context"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// SettingsState is the part of a store update that affects the settings
// workspace. Reading it does not clone the timeline, feed or session lists.
type SettingsState struct {
	Connection                           GatewayRef
	GatewayName                          string
	Connected                            bool
	Epoch                                uint64
	PermissionsKnown, CanRead, CanManage bool
	Audio                                *protocol.AudioModel
}

func (s *AppStore) SettingsState() SettingsState {
	s.mu.Lock()
	defer s.mu.Unlock()
	node := s.nodeLocked(s.activeID)
	if node == nil {
		return SettingsState{}
	}
	name := firstText(node.Name, node.Info.HostName, node.Info.OwnerName)
	return SettingsState{
		Connection: node.connection, GatewayName: name, Connected: node.Connected, Epoch: node.SettingsEpoch,
		PermissionsKnown: node.Info.GatewayID != "", CanRead: node.Info.CanReadSettings, CanManage: node.Info.CanManageSettings,
		Audio: node.Audio,
	}
}

// SettingsWork keeps all I/O outside the render pass, scoped to a single
// connection generation. The returned completion runs only on the UI thread.
func (s *AppStore) SettingsWork(parent context.Context, ref GatewayRef, work func(context.Context, *client.GatewayClient) (func(), error), finish func(error)) {
	go func() {
		g, ctx, release, err := s.connection(parent, ref)
		if err != nil {
			if finish != nil {
				s.dispatchUI(parent, func() { finish(err) })
			}
			return
		}
		defer release()
		workCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		apply, workErr := work(workCtx, g)
		if ctx.Err() != nil && parent.Err() == nil {
			if finish != nil {
				s.dispatchUI(parent, func() { finish(errGatewayDisconnected) })
			}
			return
		}
		s.dispatchResult(parent, ref, func() {
			if apply != nil {
				apply()
			}
			if finish != nil {
				finish(workErr)
			}
		}, func() {
			if finish != nil {
				finish(errGatewayDisconnected)
			}
		})
	}()
}
