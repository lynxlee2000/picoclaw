// Package testgateway starts a loopback Gateway for app integration tests.
package testgateway

import (
	"bufio"
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func Start(t *testing.T, provider providers.LLMProvider, configure func(*config.Config), wrap func(http.Handler) http.Handler) (Local, *agent.AgentLoop) {
	t.Helper()
	return start(t, provider, configure, wrap, nil)
}

// StartWithModel supplies the same resolved credentials as the injected
// transport for eligibility checks. The fixture on disk remains keyless.
func StartWithModel(t *testing.T, provider providers.LLMProvider, model *config.ModelConfig, configure func(*config.Config)) (Local, *agent.AgentLoop) {
	t.Helper()
	return start(t, provider, configure, nil, model)
}

func start(t *testing.T, provider providers.LLMProvider, configure func(*config.Config), wrap func(http.Handler) http.Handler, model *config.ModelConfig) (Local, *agent.AgentLoop) {
	t.Helper()
	homeDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = filepath.Join(homeDir, "workspace")
	cfg.Agents.Defaults.ContextManager = "legacy"
	cfg.Agents.Defaults.ModelName = provider.GetDefaultModel()
	// Injected transports still need a real registered candidate for the
	// stream dispatcher, per-model limits and stable session selection.
	id := cfg.Agents.Defaults.ModelName
	if id != "" {
		cfg.ModelRegistry.Providers = []config.ProviderAccount{{ID: "test-gateway", Name: "Test", Protocol: "ollama", APIBase: "http://127.0.0.1:11434/v1", AuthType: "none"}}
		cfg.ModelRegistry.Models = []config.RegisteredModel{{ID: id, Name: id, ProviderID: "test-gateway", UpstreamID: id, Enabled: true, Upstream: config.PurposeEvidence{"chat": true, "vision": true}}}
	}
	if configure != nil {
		configure(cfg)
	}
	cfgPath := filepath.Join(homeDir, "config.json")
	if err := cfg.BindRegistry(cfgPath); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	if model != nil {
		current, err := cfg.GetModelConfig(model.ModelName)
		if err != nil || current.Account == nil || model.Account == nil || current.Account.ID != model.Account.ID || current.Model != model.Model || current.APIBase != model.APIBase || current.Provider != model.Provider || current.AuthMethod != model.AuthMethod {
			t.Fatal("live provider does not match the test registry")
		}
		current.APIKeys = model.APIKeys
		current.Account.OAuth = model.Account.OAuth
		if reason := providers.UseProblem(current, config.PurposeChat); reason != "" {
			t.Fatalf("live model unavailable: %s", reason)
		}
	}
	msgBus := bus.NewMessageBus()
	al := agent.NewAgentLoop(cfg, msgBus, provider)
	t.Cleanup(al.Close)

	const localToken = "e2e-local-token"
	cp, err := controlapi.Register(t.Context(), gateway.ControlPlaneOptions{
		Home:                   homeDir,
		ConfigPath:             cfgPath,
		PIDToken:               localToken,
		Agent:                  al,
		BindHosts:              []string{"127.0.0.1"},
		StartedAt:              time.Now(),
		SuppressBootstrapToken: true,
		TriggerReload:          func() error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cp.Close)

	picoSettings := &config.PicoSettings{}
	// Enable the same streaming transport as the Gateway. Providers without
	// streaming support still use complete responses.
	if err := cfg.Channels["pico"].Settings.Decode(picoSettings); err != nil {
		t.Fatal(err)
	}
	picoSettings.SetToken("e2e-pico-token")
	picoCh, err := pico.NewPicoChannel(&config.Channel{Enabled: true, Type: config.ChannelPico}, picoSettings, msgBus)
	if err != nil {
		t.Fatal(err)
	}
	picoCh.SetPicoAccess(cp.PicoAccess)

	cm, err := channels.NewManager(cfg, msgBus, nil, channels.WithPicoAccess(cp.PicoAccess), channels.WithSessionView(al.PresentSession))
	if err != nil {
		t.Fatal(err)
	}
	cm.RegisterChannel("pico", picoCh)
	files := media.NewFileMediaStore()
	al.SetMediaStore(files)
	cm.SetMediaStore(files)
	// Match the configured Gateway channel. RegisterChannel alone skips
	// the typing lifecycle connected by the production channel factory.
	picoCh.SetOwner(picoCh)
	picoCh.SetPlaceholderRecorder(cm)
	if err := cm.StartAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cm.StopAll(context.Background()) })

	al.SetChannelManager(cm)
	runCtx, cancelRun := context.WithCancel(t.Context())
	t.Cleanup(cancelRun)
	go func() { _ = al.Run(runCtx) }()

	mux := http.NewServeMux()
	var control http.Handler = cp.Handler
	if wrap != nil {
		control = wrap(control)
	}
	mux.Handle("/v1/", control)
	received := new(atomic.Int64)
	mux.HandleFunc("/pico/", func(w http.ResponseWriter, r *http.Request) {
		picoCh.ServeHTTP(observedWriter{w, received}, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return Local{URL: srv.URL, Token: localToken, Received: received}, al
}

type Local struct {
	URL      string
	Token    string
	Received *atomic.Int64
}

func (Local) LocalAvailable() bool { return true }
func (l Local) ConnectLocal(context.Context, string) (*client.GatewayClient, error) {
	return client.New(l.URL, l.Token)
}

// Count application messages after the WebSocket upgrade. Ignore control
// frames so that a ping or pong during a slow race run cannot affect assertions.
type observedWriter struct {
	http.ResponseWriter
	received *atomic.Int64
}

func (w observedWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := w.ResponseWriter.(http.Hijacker).Hijack()
	if err != nil {
		return nil, nil, err
	}
	return &observedConn{Conn: c, received: w.received, reader: rw.Reader}, rw, nil
}

type observedConn struct {
	net.Conn
	received  *atomic.Int64
	reader    *bufio.Reader
	remaining uint64
}

// Inspect the RFC 6455 header without consuming or decoding client payloads.
// Limit each read to one frame, including when several arrive in one TCP read.
func (c *observedConn) Read(p []byte) (int, error) {
	if c.remaining == 0 {
		h, err := c.reader.Peek(2)
		if err != nil {
			return 0, err
		}
		opcode := h[0] & 15
		size := uint64(h[1] & 127)
		header := uint64(2)
		if h[1]&128 != 0 {
			header += 4
		}
		switch size {
		case 126:
			b, err := c.reader.Peek(4)
			if err != nil {
				return 0, err
			}
			size = uint64(binary.BigEndian.Uint16(b[2:]))
			header += 2
		case 127:
			b, err := c.reader.Peek(10)
			if err != nil {
				return 0, err
			}
			size = binary.BigEndian.Uint64(b[2:])
			header += 8
		}
		c.remaining = header + size
		if opcode == 1 || opcode == 2 {
			c.received.Add(1)
		}
	}
	n, err := c.reader.Read(p[:min(uint64(len(p)), c.remaining)])
	c.remaining -= uint64(n)
	return n, err
}
