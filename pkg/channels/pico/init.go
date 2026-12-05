package pico

import (
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
)

func init() {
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
