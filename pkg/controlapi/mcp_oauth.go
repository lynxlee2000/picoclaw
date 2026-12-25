package controlapi

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/mcp"
)

// One interactive authorization per server. Only the initiating device may
// read the authorization URL or submit a redirect from a remote browser.
type mcpLogin struct {
	mu                     sync.Mutex
	actor, id, status, url string
	callback               chan string
	cancel                 context.CancelFunc
	done                   chan struct{}
}

func (f *mcpLogin) waitStopped(timeout time.Duration) {
	if f == nil || f.done == nil {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-f.done:
	case <-timer.C:
	}
}

func (s *server) closeMCPFlows(timeout time.Duration) {
	var active []*mcpLogin
	s.mcpFlows.Range(func(key, value any) bool {
		f := value.(*mcpLogin)
		f.cancel()
		s.mcpFlows.CompareAndDelete(key, f)
		active = append(active, f)
		return true
	})
	if len(active) == 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for _, f := range active {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return
		}
		f.waitStopped(remaining)
	}
}

func (s *server) cancelMCPFlowsForActor(actor string) {
	if actor == "" {
		return
	}
	s.mcpFlows.Range(func(key, value any) bool {
		f := value.(*mcpLogin)
		f.mu.Lock()
		match := f.actor == actor
		f.mu.Unlock()
		if match {
			f.cancel()
			s.mcpFlows.CompareAndDelete(key, f)
		}
		return true
	})
}

func validManualOAuthCallback(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Scheme != "http" || u.Path != "/callback" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	if host != "127.0.0.1" && !strings.EqualFold(host, "localhost") {
		return false
	}
	if u.Port() == "" {
		return false
	}
	q := u.Query()
	return q.Get("state") != "" && q.Get("code") != "" && q.Get("error") == ""
}

func (s *server) mcpOAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Server   string `json:"server"`
		Client   string `json:"client"`
		ID       string `json:"flow_id"`
		Callback string `json:"callback"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	actor := principalFrom(r).Device.ID
	action := r.PathValue("action")
	if action == "poll" || action == "cancel" {
		value, ok := s.mcpFlows.Load(in.Server)
		if !ok {
			problem(w, 404, "flow_expired")
			return
		}
		f := value.(*mcpLogin)
		f.mu.Lock()
		if f.actor != actor || f.id != in.ID {
			f.mu.Unlock()
			problem(w, 404, "flow_expired")
			return
		}
		if action == "cancel" {
			f.cancel()
			f.mu.Unlock()
			s.mcpFlows.CompareAndDelete(in.Server, f)
			f.waitStopped(2 * time.Second)
			respond(w, 200, map[string]string{"status": "cancelled"})
			return
		}
		if in.Callback != "" && f.status == "pending" && f.url != "" {
			trimmed := strings.TrimSpace(in.Callback)
			if !validManualOAuthCallback(trimmed) {
				f.mu.Unlock()
				problem(w, 400, "invalid_callback_url")
				return
			}
			select {
			case f.callback <- trimmed:
			default:
			}
		}
		resp := map[string]string{"flow_id": f.id, "status": f.status, "auth_url": f.url}
		f.mu.Unlock()
		respond(w, 200, resp)
		return
	}
	if action != "login" && action != "logout" {
		problem(w, 404, "invalid_action")
		return
	}
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	server, ok := cfg.Tools.MCP.Servers[in.Server]
	if !ok || mcp.ValidateOAuthConfig(server) != nil {
		problem(w, 400, "invalid_mcp_oauth")
		return
	}
	if action == "logout" {
		if value, ok := s.mcpFlows.LoadAndDelete(in.Server); ok {
			prev := value.(*mcpLogin)
			prev.cancel()
			prev.waitStopped(2 * time.Second)
		}
		if err := mcp.LogoutOAuthInHome(s.options.Home, in.Server, server); err != nil {
			problem(w, 500, "logout_failed")
			return
		}
		if s.options.Agent != nil && server.Enabled && cfg.Tools.MCP.Enabled {
			reconnect, stop := context.WithTimeout(r.Context(), 10*time.Second)
			if reconErr := s.options.Agent.ReconnectMCPServer(reconnect, in.Server); reconErr != nil {
				logger.WarnCF("controlapi", "MCP OAuth logout reconnect failed", map[string]any{
					"server": in.Server,
					"error":  reconErr.Error(),
				})
			}
			stop()
		}
		respond(w, 200, map[string]string{"status": "success"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	f := &mcpLogin{
		actor:    actor,
		id:       rand.Text(),
		status:   "pending",
		callback: make(chan string, 1),
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	var replaced *mcpLogin
	for {
		old, loaded := s.mcpFlows.LoadOrStore(in.Server, f)
		if !loaded {
			break
		}
		previous := old.(*mcpLogin)
		previous.mu.Lock()
		busy := previous.status == "pending" && previous.actor != actor
		previous.mu.Unlock()
		if busy {
			cancel()
			problem(w, 409, "login_in_progress")
			return
		}
		if s.mcpFlows.CompareAndSwap(in.Server, previous, f) {
			previous.cancel()
			replaced = previous
			break
		}
	}
	go func() {
		defer close(f.done)
		defer cancel()
		if replaced != nil {
			// Ensure any previous fixed callback_port listener finishes closing
			// before attempting to bind the same port again.
			replaced.waitStopped(3 * time.Second)
		}
		checkStillAllowed := func() (bool, error) {
			if s.devices != nil && strings.HasPrefix(actor, "dev_") {
				found := false
				for _, d := range s.devices.list() {
					if d.ID == actor {
						found = true
						if d.RevokedAt != nil || !hasScope(d, "admin") {
							return false, context.Canceled
						}
						break
					}
				}
				if !found {
					return false, context.Canceled
				}
			}
			latest := s.loadLatestConfig()
			if latest == nil {
				return false, context.Canceled
			}
			cur, exists := latest.Tools.MCP.Servers[in.Server]
			if !exists || cur.URL != server.URL || !reflect.DeepEqual(cur.OAuth, server.OAuth) {
				return false, context.Canceled
			}
			return cur.Enabled && latest.Tools.MCP.Enabled, nil
		}
		err := mcp.LoginOAuth(ctx, in.Server, server, mcp.OAuthLoginOptions{
			Home:          s.options.Home,
			Callback:      f.callback,
			BrowserClient: in.Client,
			BeforeSave: func(context.Context) error {
				_, checkErr := checkStillAllowed()
				return checkErr
			},
			OpenBrowser: func(raw string) error {
				f.mu.Lock()
				f.url = raw
				f.mu.Unlock()
				return nil
			},
		})
		if err == nil {
			// Re-verify after completion in case revocation or drift raced with persistence.
			currentEnabled, checkErr := checkStillAllowed()
			if checkErr != nil {
				_ = mcp.LogoutOAuthInHome(s.options.Home, in.Server, server)
				err = checkErr
			} else if s.options.Agent != nil && currentEnabled {
				reconnect, stop := context.WithTimeout(ctx, 15*time.Second)
				if reconErr := s.options.Agent.ReconnectMCPServer(reconnect, in.Server); reconErr != nil {
					logger.WarnCF("controlapi", "MCP OAuth reconnect failed", map[string]any{
						"server": in.Server,
						"error":  reconErr.Error(),
					})
				}
				stop()
			}
		}
		f.mu.Lock()
		f.url = ""
		f.status = "success"
		if err != nil {
			f.status = "error"
		}
		f.mu.Unlock()
		time.AfterFunc(time.Minute, func() { s.mcpFlows.CompareAndDelete(in.Server, f) })
	}()
	respond(w, 200, map[string]string{"flow_id": f.id, "status": "pending"})
}

func (s *server) loadLatestConfig() *config.Config {
	s.config.mu.Lock()
	data, sec, err := s.config.snapshot()
	s.config.mu.Unlock()
	if err != nil {
		return nil
	}
	latest, err := config.ParseControlConfigSnapshot(s.config.path, data, sec)
	if err != nil {
		return nil
	}
	return latest
}
