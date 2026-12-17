package telegram

import (
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/commands"
	"github.com/sipeed/picoclaw/pkg/config"
)

func init() {
	channels.RegisterSessionCapabilities(config.ChannelTelegram, channels.SessionCapabilities{Capabilities: bus.ClientCapabilities{
		Approvals: bus.ApprovalText, Multimodal: bus.MultimodalClientCap{Image: true, Audio: true, File: true},
	}})
	channels.RegisterSafeFactoryFull(
		config.ChannelTelegram,
		func(cfg *config.Config, bc *config.Channel, c *config.TelegramSettings, b *bus.MessageBus) (*TelegramChannel, error) {
			return NewTelegramChannel(bc, c, b, WithCommandDefinitionsProvider(func() []commands.Definition {
				return commands.MergeCustomCommandDefinitions(
					commands.BuiltinDefinitions(),
					commands.LoadCustomCommands(cfg.WorkspacePath()),
				)
			}))
		},
	)
}
