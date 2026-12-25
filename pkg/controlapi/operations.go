package controlapi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/cron"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/mcp"
)

func (s *server) mountOperations(mux *http.ServeMux) {
	for _, pattern := range []string{"GET /v1/cron/jobs", "POST /v1/cron/jobs/{id}/run", "PATCH /v1/cron/jobs/{id}", "DELETE /v1/cron/jobs/{id}"} {
		mux.HandleFunc(pattern, s.cronJobs)
	}
	mux.HandleFunc("GET /v1/mcp/status", func(w http.ResponseWriter, r *http.Request) {
		cfg := s.options.Agent.GetConfig().Tools.MCP
		dashboard := mcp.BuildDashboardResponse(cfg.Enabled, cfg.Discovery.Enabled, true, s.options.Agent.MCPServerStatuses())
		isAdmin := hasScope(principalFrom(r).Device, "admin")
		for i := range dashboard.Servers {
			item := &dashboard.Servers[i]
			if serverCfg, ok := cfg.Servers[item.Name]; ok {
				item.OAuthSaved = mcp.HasOAuthSessionInHome(s.options.Home, item.Name, serverCfg)
				if isAdmin {
					item.OAuth = serverCfg.OAuth
				}
			}
		}
		respond(w, http.StatusOK, dashboard)
	})
	mux.HandleFunc("GET /v1/subagents", func(w http.ResponseWriter, r *http.Request) {
		if cfg := s.readConfig(w); cfg != nil {
			respond(w, http.StatusOK, cfg.Agents.Defaults.SubTurn)
		}
	})
	mux.HandleFunc("PUT /v1/subagents", func(w http.ResponseWriter, r *http.Request) {
		var settings config.SubTurnConfig
		if !readJSON(w, r, &settings) {
			return
		}
		if settings.MaxDepth < 0 || settings.MaxConcurrent < 0 || settings.DefaultTimeoutMinutes < 0 ||
			settings.DefaultTokenBudget < 0 ||
			settings.ConcurrencyTimeoutSec < 0 {
			problem(w, http.StatusBadRequest, "invalid_subagent_limits")
			return
		}
		s.applyConfig(w, r, func(cfg *config.Config) error { cfg.Agents.Defaults.SubTurn = settings; return nil })
	})
	mux.HandleFunc("GET /v1/subagents/active", func(w http.ResponseWriter, r *http.Request) {
		turns := make([]agent.ActiveTurnInfo, 0)
		for _, turn := range s.options.Agent.ListActiveTurns() {
			if turn.Depth > 0 {
				turns = append(turns, turn)
			}
		}
		respond(w, http.StatusOK, turns)
	})
	mux.HandleFunc("GET /v1/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		cfg := s.readConfig(w)
		if cfg == nil {
			return
		}
		running := false
		if s.options.Heartbeat != nil {
			if service := s.options.Heartbeat(); service != nil {
				running = service.IsRunning()
			}
		}
		respond(w, http.StatusOK, map[string]any{"config": cfg.Heartbeat, "running": running})
	})
	mux.HandleFunc("PUT /v1/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		var settings config.HeartbeatConfig
		if !readJSON(w, r, &settings) {
			return
		}
		if settings.Interval < 5 {
			problem(w, http.StatusBadRequest, "heartbeat_interval_too_short")
			return
		}
		s.applyConfig(w, r, func(cfg *config.Config) error { cfg.Heartbeat = settings; return nil })
	})
	mux.HandleFunc("GET /v1/logs", s.logs)
}

func (s *server) cronJobs(w http.ResponseWriter, r *http.Request) {
	if s.options.Cron == nil {
		problem(w, http.StatusServiceUnavailable, "cron_unavailable")
		return
	}
	service := s.options.Cron()
	if service == nil {
		problem(w, http.StatusServiceUnavailable, "cron_unavailable")
		return
	}
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		jobs := service.ListJobs(true)
		if jobs == nil {
			jobs = []cron.CronJob{}
		}
		respond(w, http.StatusOK, jobs)
	case http.MethodPost:
		switch err := service.RunJob(id); {
		case err == nil:
			w.WriteHeader(http.StatusAccepted)
		case errors.Is(err, cron.ErrJobRunning):
			problem(w, http.StatusConflict, "cron_job_running")
		case errors.Is(err, cron.ErrJobNotFound):
			problem(w, http.StatusNotFound, "cron_job_not_found")
		default:
			problem(w, http.StatusServiceUnavailable, "cron_unavailable")
		}
	case http.MethodPatch:
		var request struct {
			Enabled *bool `json:"enabled"`
		}
		if !readJSON(w, r, &request) {
			return
		}
		if request.Enabled == nil {
			problem(w, http.StatusBadRequest, "enabled_required")
			return
		}
		job := service.EnableJob(id, *request.Enabled)
		if job == nil {
			problem(w, http.StatusNotFound, "cron_job_not_found")
			return
		}
		respond(w, http.StatusOK, job)
	case http.MethodDelete:
		if !service.RemoveJob(id) {
			problem(w, http.StatusNotFound, "cron_job_not_found")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *server) logs(w http.ResponseWriter, r *http.Request) {
	limit := pageSize(r, 100, 500)
	if lines := logger.RecentLogs(limit); len(lines) > 0 {
		respond(w, http.StatusOK, lines)
		return
	}
	f, err := os.Open(filepath.Join(s.options.Home, "logs", "gateway.log"))
	if err != nil {
		problem(w, http.StatusNotFound, "gateway_log_unavailable")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		problem(w, http.StatusInternalServerError, "gateway_log_unreadable")
		return
	}
	start := max(0, info.Size()-(64<<10))
	data, err := io.ReadAll(io.NewSectionReader(f, start, 64<<10))
	if err != nil {
		problem(w, http.StatusInternalServerError, "gateway_log_unreadable")
		return
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if start > 0 {
		lines = lines[1:]
	}
	respond(w, http.StatusOK, lines[max(0, len(lines)-limit):])
}
