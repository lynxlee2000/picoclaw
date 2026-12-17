package pico

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/identity"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/wsutil"
)

// PicoClientChannel connects to a remote Pico Protocol WebSocket server.
type PicoClientChannel struct {
	*channels.BaseChannel
	config *config.PicoClientSettings
	conn   *picoConn
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

// NewPicoClientChannel creates a new Pico Protocol client channel.
func NewPicoClientChannel(
	bc *config.Channel,
	cfg *config.PicoClientSettings,
	messageBus *bus.MessageBus,
) (*PicoClientChannel, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("pico_client url is required")
	}

	base := channels.NewBaseChannel("pico_client", cfg, messageBus, bc.AllowFrom)

	return &PicoClientChannel{
		BaseChannel: base,
		config:      cfg,
	}, nil
}

// Start dials the remote server and begins reading.
func (c *PicoClientChannel) Start(ctx context.Context) error {
	logger.InfoC("pico_client", "Starting Pico Client channel")
	c.ctx, c.cancel = context.WithCancel(ctx)

	if err := c.dial(); err != nil {
		c.cancel()
		return fmt.Errorf("pico_client initial connect: %w", err)
	}

	c.SetRunning(true)
	go c.reconnectLoop()

	logger.InfoCF("pico_client", "Connected", map[string]any{"url": c.config.URL})
	return nil
}

// Stop closes the connection.
func (c *PicoClientChannel) Stop(ctx context.Context) error {
	logger.InfoC("pico_client", "Stopping Pico Client channel")
	c.SetRunning(false)
	if c.cancel != nil {
		c.cancel()
	}
	c.mu.Lock()
	if c.conn != nil {
		c.conn.close()
	}
	c.mu.Unlock()
	logger.InfoC("pico_client", "Pico Client channel stopped")
	return nil
}

func (c *PicoClientChannel) dial() error {
	header := http.Header{}
	if c.config.Token.String() != "" {
		header.Set("Authorization", "Bearer "+c.config.Token.String())
	}

	endpoint, err := url.Parse(c.config.URL)
	if err != nil {
		return err
	}
	if c.config.SessionID != "" {
		q := endpoint.Query()
		q.Set("session_id", c.config.SessionID)
		endpoint.RawQuery = q.Encode()
	}
	ws, err := wsutil.Dial(c.ctx, endpoint.String(), header, 0)
	if err != nil {
		return err
	}
	ws.SetReadLimit(protocol.MaxStreamFrameBytes)
	ws.SetWriteTimeout(10 * time.Second)
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	hello := protocol.MustStreamFrame(protocol.FrameClientHello, "", "", protocol.ClientHelloPayload{
		ProtocolVersion: protocol.StreamProtocolVersion,
		Capabilities:    bus.TextOnlyCapabilities(),
	})
	var reply protocol.StreamFrame
	if ws.WriteJSON(hello) != nil || ws.ReadJSON(&reply) != nil || reply.Type != protocol.FrameServerHello {
		ws.Close()
		return fmt.Errorf("gateway handshake failed")
	}
	welcome, e := protocol.DecodePayload[protocol.ServerHelloPayload](reply)
	if e != nil || welcome.ProtocolVersion != protocol.StreamProtocolVersion {
		ws.Close()
		return fmt.Errorf("unexpected gateway protocol version")
	}
	ws.SetWriteTimeout(0)

	pingInterval := time.Duration(c.config.PingInterval) * time.Second
	if pingInterval <= 0 {
		pingInterval = 15 * time.Second
	}
	readTimeout := time.Duration(c.config.ReadTimeout) * time.Second
	if readTimeout <= 0 {
		readTimeout = pingInterval + 10*time.Second
	}
	_ = ws.SetReadDeadline(time.Now().Add(readTimeout))

	pc := &picoConn{
		id:        uuid.New().String(),
		conn:      ws,
		sessionID: c.config.SessionID,
		writer:    wsutil.NewAsync(ws, 128, pingInterval, readTimeout),
	}
	if pc.sessionID == "" {
		pc.sessionID = reply.SessionID
	}

	c.mu.Lock()
	c.conn = pc
	c.mu.Unlock()

	go c.readLoop(pc, readTimeout)
	return nil
}

// reconnectLoop re-dials when the connection drops.
func (c *PicoClientChannel) reconnectLoop() {
	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}

		c.mu.Lock()
		pc := c.conn
		c.mu.Unlock()

		if pc == nil || pc.closed.Load() {
			backoff := 5 * time.Second
			logger.InfoC("pico_client", "Reconnecting...")
			if err := c.dial(); err != nil {
				logger.WarnCF("pico_client", "Reconnect failed", map[string]any{
					"error": err.Error(),
				})
				select {
				case <-c.ctx.Done():
					return
				case <-time.After(backoff):
				}
				continue
			}
			logger.InfoC("pico_client", "Reconnected")
		}

		select {
		case <-c.ctx.Done():
			return
		case <-time.After(1 * time.Second):
		}
	}
}

func (c *PicoClientChannel) readLoop(pc *picoConn, readTimeout time.Duration) {
	defer pc.close()
	messages := make(map[string]string)

	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}

		_, raw, err := pc.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(
				err,
				websocket.CloseGoingAway,
				websocket.CloseNormalClosure,
			) {
				logger.DebugCF("pico_client", "Read error", map[string]any{
					"error": err.Error(),
				})
			}
			return
		}

		_ = pc.conn.SetReadDeadline(time.Now().Add(readTimeout))

		var msg protocol.StreamFrame
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}

		c.handleInbound(pc, messages, msg)
	}
}

// handleInbound processes messages from the remote server.
// In client mode the server sends text events (responses) and the client
// sends input.send (user input). We treat text events from the server
// as inbound user messages to feed into the agent loop.
func (c *PicoClientChannel) handleInbound(pc *picoConn, messages map[string]string, msg protocol.StreamFrame) {
	switch msg.Type {
	case protocol.EventTextMessageStart:
		v, e := protocol.DecodePayload[protocol.TextMessageStartPayload](msg)
		if e == nil && v.Role == "assistant" && !v.Placeholder {
			messages[v.MessageID] = ""
		}
	case protocol.EventTextMessageContent:
		v, e := protocol.DecodePayload[protocol.TextMessageContentPayload](msg)
		if prev, ok := messages[v.MessageID]; ok && e == nil {
			if v.Snapshot {
				prev = ""
			}
			messages[v.MessageID] = prev + v.Delta
		}
	case protocol.EventTextMessageEnd:
		v, e := protocol.DecodePayload[protocol.TextMessageEndPayload](msg)
		if e != nil {
			return
		}
		content := messages[v.MessageID]
		delete(messages, v.MessageID)
		if strings.TrimSpace(content) != "" {
			msg.ID = v.MessageID
			c.handleServerMessage(pc, msg, content)
		}
	case protocol.EventRunError, protocol.EventRunFinished, protocol.FrameSessionCleared:
		clear(messages)
	}
}

func (c *PicoClientChannel) handleServerMessage(pc *picoConn, msg protocol.StreamFrame, content string) {
	sessionID := msg.SessionID
	if sessionID == "" {
		sessionID = pc.sessionID
	}

	chatID := "pico_client:" + sessionID
	senderID := "pico-remote"
	sender := bus.SenderInfo{
		Platform:    "pico_client",
		PlatformID:  senderID,
		CanonicalID: identity.BuildCanonicalID("pico_client", senderID),
	}

	if !c.IsAllowedSender(sender) {
		return
	}

	inboundCtx := bus.InboundContext{
		Channel:   "pico_client",
		ChatID:    chatID,
		ChatType:  "direct",
		SenderID:  senderID,
		MessageID: msg.ID,
		Raw: map[string]string{
			"platform":   "pico_client",
			"session_id": sessionID,
		},
	}

	c.HandleInboundContext(c.ctx, chatID, content, nil, inboundCtx, sender)
}

// Send sends a message to the remote server.
func (c *PicoClientChannel) Send(ctx context.Context, msg bus.OutboundMessage) ([]string, error) {
	if !c.IsRunning() {
		return nil, channels.ErrNotRunning
	}
	// input.send starts a peer turn. Apply the same presentation boundary
	// in both directions, before dropping the original kind from the frame.
	if kind := msg.Kind(); kind.UIOnly() || kind == MessageKindGenUI {
		return nil, nil
	}
	c.mu.Lock()
	pc := c.conn
	c.mu.Unlock()
	if pc == nil || pc.closed.Load() {
		return nil, channels.ErrSendFailed
	}

	session := strings.TrimPrefix(msg.ChatID, "pico_client:")
	if session == "" {
		session = pc.sessionID
	}
	outMsg := protocol.MustStreamFrame(protocol.FrameInputSend, session, "", protocol.InputSendPayload{Content: msg.Content, ClientMessageID: uuid.NewString()})
	return nil, pc.writeJSON(outMsg)
}
