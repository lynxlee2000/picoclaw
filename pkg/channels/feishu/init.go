package feishu

import (
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
)

func init() {
	channels.RegisterSessionCapabilities(config.ChannelFeishu, channels.SessionCapabilities{Capabilities: bus.ClientCapabilities{
		Approvals: bus.ApprovalText, Multimodal: bus.MultimodalClientCap{Image: true, Audio: true, File: true},
	}})
	channels.RegisterSafeFactory(config.ChannelFeishu, NewFeishuChannel)
}
