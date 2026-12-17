package pico

import (
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
)

func init() {
	channels.RegisterSessionCapabilities(config.ChannelPico, channels.SessionCapabilities{
		Capabilities: bus.NativeClientCapabilities(), PublicChatID: SessionID, ResumeKey: resumeSessionKey,
	})
	channels.RegisterSafeFactoryFull(
		config.ChannelPico,
		func(cfg *config.Config, bc *config.Channel, c *config.PicoSettings, b *bus.MessageBus) (*PicoChannel, error) {
			ch := newPicoChannel(bc, c, b)
			ch.workspace = cfg.WorkspacePath()
			if cfg.Gateway.ControlPlane.Enabled {
				ch.controlLimits = cfg.Gateway.ControlPlane
			}
			return ch, nil
		},
	)
	channels.RegisterSafeFactory(config.ChannelPicoClient, NewPicoClientChannel)
}

// Web exposes a cron run under its sanitized key. Continue in the original
// session instead of creating a second chat with the same public ID.
func resumeSessionKey(chatID string) string {
	if id, ok := strings.CutPrefix(chatID, "pico:agent_cron-"); ok && id != "" {
		return "agent:cron-" + id
	}
	return ""
}
