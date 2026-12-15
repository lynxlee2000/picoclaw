package pico

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/logger"
)

// allSessionsSessionID identifies observer connections that receive
// lightweight activity events for every session.
const allSessionsSessionID = "*"

// PicoChannel implements the native Pico Protocol WebSocket channel.
// It serves as the reference implementation for all optional capability interfaces.
type PicoChannel struct {
	*channels.BaseChannel
	channels.ToolFeedbackTracker
	bc                 *config.Channel
	config             *config.PicoSettings
	workspace          string
	upgrader           websocket.Upgrader
	access             channels.PicoAccess
	controlLimits      config.ControlPlaneConfig
	connections        map[string]*picoConn            // connID -> *picoConn
	sessionConnections map[string]map[string]*picoConn // sessionID -> connID -> *picoConn
	connsMu            sync.RWMutex
	ctx                context.Context
	cancel             context.CancelFunc
	deleteMessageFn    func(context.Context, string, string) error
	// typingStartedAt tracks active turns per session so a refreshed Web UI can
	// restore the "Working for…" indicator instead of losing it.
	typingMu        sync.Mutex
	typingStartedAt map[string]int64
	messageIDs      messageIDs
	requestLookup   channels.RequestLookup
	views           sessionViews
	// broadcastFn lets tests intercept outbound broadcasts. nil → broadcastToSession.
	broadcastFn func(chatID string, msg PicoMessage) error
}

// NewPicoChannel creates a new Pico Protocol channel.
func NewPicoChannel(
	bc *config.Channel,
	cfg *config.PicoSettings,
	messageBus *bus.MessageBus,
) (*PicoChannel, error) {
	if cfg.Token.String() == "" {
		return nil, fmt.Errorf("pico token is required")
	}
	return newPicoChannel(bc, cfg, messageBus), nil
}

func newPicoChannel(bc *config.Channel, cfg *config.PicoSettings, messageBus *bus.MessageBus) *PicoChannel {
	base := channels.NewBaseChannel("pico", cfg, messageBus, bc.AllowFrom)

	allowOrigins := cfg.AllowOrigins
	checkOrigin := func(r *http.Request) bool {
		if len(allowOrigins) == 0 {
			return true // allow all if not configured
		}
		origin := r.Header.Get("Origin")
		for _, allowed := range allowOrigins {
			if allowed == "*" || allowed == origin {
				return true
			}
		}
		return false
	}

	ch := &PicoChannel{
		BaseChannel: base,
		bc:          bc,
		config:      cfg,
		upgrader: websocket.Upgrader{
			CheckOrigin:     checkOrigin,
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
		},
		connections:        make(map[string]*picoConn),
		sessionConnections: make(map[string]map[string]*picoConn),
		typingStartedAt:    make(map[string]int64),
	}
	ch.deleteMessageFn = ch.DeleteMessage
	ch.ToolFeedbackTracker = channels.NewToolFeedbackTracker(
		channels.NewToolFeedbackAnimator(ch.EditMessage),
		nil, // dismiss path is handled by the per-channel DismissToolFeedbackMessage override
	)
	return ch
}

// Start implements Channel.
func (c *PicoChannel) Start(ctx context.Context) error {
	logger.InfoC("pico", "Starting Pico Protocol channel")
	c.ctx, c.cancel = context.WithCancel(ctx)
	c.SetRunning(true)
	logger.InfoC("pico", "Pico Protocol channel started")
	return nil
}

// Stop implements Channel.
func (c *PicoChannel) Stop(ctx context.Context) error {
	logger.InfoC("pico", "Stopping Pico Protocol channel")
	c.SetRunning(false)

	// Close all connections
	for _, pc := range c.takeAllConnections() {
		pc.close()
	}

	c.typingMu.Lock()
	clear(c.typingStartedAt)
	c.typingMu.Unlock()

	if c.cancel != nil {
		c.cancel()
	}
	c.messageIDs.reset()
	if c.Progress != nil {
		c.Progress.StopAll()
	}

	logger.InfoC("pico", "Pico Protocol channel stopped")
	return nil
}

// WebhookPath implements channels.WebhookHandler.
func (c *PicoChannel) WebhookPath() string { return "/pico/" }

func (c *PicoChannel) SetPicoAccess(access channels.PicoAccess) { c.access = access }

func (c *PicoChannel) ApprovalResolved(chatID, token, status string) {
	_ = c.broadcastToSession(chatID, newMessage(TypeApprovalResolved, map[string]any{"token": token, "status": status}))
}

// ServeHTTP implements http.Handler for the shared HTTP server.
func (c *PicoChannel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/pico")

	switch path {
	case "/ws", "/ws/":
		c.handleWebSocket(w, r)
	default:
		if strings.HasPrefix(path, "/media/") {
			c.handleMediaDownload(w, r)
			return
		}
		http.NotFound(w, r)
	}
}
