package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Expose only the registry routes. There is no in-process fallback to the
// retired index API and no proxy to unrestricted Gateway paths.
func (h *Handler) registerModelRoutes(mux *http.ServeMux) {
	for _, route := range []string{
		"GET /models", "GET /models/eligible", "GET /models/catalog", "GET /models/default-chain",
		"PUT /models/default-chain", "POST /models/default", "PATCH /models/params",
		"PATCH /models/by-id/{mid}", "DELETE /models/by-id/{mid}", "POST /models/by-id/{mid}/test", "POST /models/by-id/{mid}/release",
		"GET /models/by-id/{mid}/impact", "POST /models/by-id/{mid}/discover",
		"GET /providers", "POST /providers", "GET /providers/{pid}", "PATCH /providers/{pid}", "DELETE /providers/{pid}",
		"POST /providers/{pid}/test", "POST /providers/{pid}/refresh", "GET /providers/{pid}/impact", "POST /providers/{pid}/models",
		"GET /model-protocols", "GET /config/operations/{id}", "GET /oauth/providers", "POST /oauth/login",
		"GET /oauth/flows/{id}", "POST /oauth/flows/{id}/poll", "POST /oauth/logout",
	} {
		method, path, _ := strings.Cut(route, " ")
		mux.HandleFunc(method+" /api"+path, h.serveManagement)
	}
	mux.HandleFunc("GET /oauth/callback", h.serveManagement)
	mux.HandleFunc("GET /api/settings/config", h.serveManagement)
	mux.HandleFunc("PATCH /api/settings/config", h.serveManagement)
}

type bufferedResponseWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func newBufferedResponseWriter() *bufferedResponseWriter {
	return &bufferedResponseWriter{
		header: make(http.Header),
		status: http.StatusOK,
	}
}

func (b *bufferedResponseWriter) Header() http.Header { return b.header }

func (b *bufferedResponseWriter) WriteHeader(code int) { b.status = code }

func (b *bufferedResponseWriter) Write(p []byte) (int, error) { return b.body.Write(p) }

func copyResponseHeaders(dst, src http.Header) {
	for k, vals := range src {
		dst.Del(k)
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func (h *Handler) rewriteManagementRequest(r *http.Request, overridePath string) *http.Request {
	req := r.Clone(r.Context())
	if overridePath != "" {
		req.URL.Path = overridePath
		req.URL.RawPath = ""
	} else if strings.HasPrefix(req.URL.Path, "/api/") {
		req.URL.Path = "/v1/" + strings.TrimPrefix(strings.TrimPrefix(req.URL.Path, "/api/"), "settings/")
		req.URL.RawPath = ""
	}
	return req
}

func (h *Handler) serveManagementRecorded(r *http.Request, overridePath string) *bufferedResponseWriter {
	req := h.rewriteManagementRequest(r, overridePath)
	rec := newBufferedResponseWriter()
	h.management.ServeHTTP(rec, req)
	h.syncAppliedGatewaySignature(req, rec)
	return rec
}

func (h *Handler) serveManagement(w http.ResponseWriter, r *http.Request) {
	rec := h.serveManagementRecorded(r, "")
	copyResponseHeaders(w.Header(), rec.header)
	w.WriteHeader(rec.status)
	_, _ = w.Write(rec.body.Bytes())
}

// syncAppliedGatewaySignature refreshes gateway.bootConfigSignature once
// controlapi reports that a live hot reload has applied a configuration
// revision, preventing stale "restart required" banners after online saves.
func (h *Handler) syncAppliedGatewaySignature(req *http.Request, rec *bufferedResponseWriter) {
	if rec.status != http.StatusOK || rec.body.Len() == 0 {
		return
	}
	var appliedRev uint64
	switch {
	case req.Method == http.MethodGet && strings.HasPrefix(req.URL.Path, "/v1/config/operations/"):
		var op protocol.ApplyStatus
		if json.Unmarshal(rec.body.Bytes(), &op) != nil || op.Status != "applied" {
			return
		}
		appliedRev = op.Applied
	case req.Method == http.MethodPost || req.Method == http.MethodPut ||
		req.Method == http.MethodPatch || req.Method == http.MethodDelete:
		var env protocol.ConfigEnvelope
		if json.Unmarshal(rec.body.Bytes(), &env) != nil || env.Operation == nil || env.Operation.Status != "applied" {
			return
		}
		appliedRev = env.Operation.Applied
	default:
		return
	}
	cfg, err := config.LoadConfig(h.configPath)
	if err != nil || cfg == nil {
		return
	}
	if appliedRev != 0 && cfg.Revision != appliedRev {
		return
	}
	h.markGatewayConfigApplied(cfg)
}
