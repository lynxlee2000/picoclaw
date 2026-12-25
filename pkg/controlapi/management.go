package controlapi

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/pid"
)

// Management is for the authenticated launcher owner and local CLI only.
// If a device bearer was supplied, it is forwarded as-is, never upgraded to
// the Gateway's process credential. A live but unreachable Gateway is an error.
type Management struct {
	offline http.Handler
	close   func()
	target  func() (string, string, bool)
}

func NewManagement(path string, target func() (string, string, bool)) *Management {
	s := &server{discovery: defaultDiscovery(), options: gateway.ControlPlaneOptions{ConfigPath: path, Home: filepath.Dir(path)}, config: configStore{path: path, offline: true}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/config", s.getConfig)
	mux.HandleFunc("GET /v1/config/operations/{id}", s.operationStatus)
	mux.HandleFunc("PATCH /v1/config", s.writeConfig)
	mux.HandleFunc("PUT /v1/config", s.writeConfig)
	mux.HandleFunc("POST /v1/config/reset", s.writeConfig)
	s.mountModels(mux)
	s.mountModelCatalog(mux)
	s.mountOAuth(mux)
	s.mountTools(mux)
	return &Management{
		offline: mux,
		close:   func() { s.closeMCPFlows(2 * time.Second) },
		target:  target,
	}
}

// Close releases offline management resources such as active MCP OAuth flows.
func (m *Management) Close() {
	if m != nil && m.close != nil {
		m.close()
	}
}

// LocalTarget returns the process selected by the operator's own home.
// Management always connects over loopback; a pid file cannot redirect
// the process credential to another machine.
func LocalTarget(home string) func() (string, string, bool) {
	return func() (string, string, bool) {
		p := pid.ReadPidFileWithCheck(home)
		if p == nil {
			return "", "", false
		}
		host := "127.0.0.1"
		if addr := net.ParseIP(strings.Trim(p.Host, "[]")); addr != nil && addr.To4() == nil {
			host = "::1"
		}
		return "http://" + net.JoinHostPort(host, strconv.Itoa(p.Port)), p.Token, true
	}
}

func (m *Management) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	base, token, running := m.target()
	if !running {
		if r.Header.Get("Authorization") != "" {
			problem(w, 403, "offline_device_access_denied")
			return
		}
		owner := authPrincipal{Device: ownerDevice("local-operator", remoteIP(r))}
		m.offline.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authPrincipalKey{}, owner)))
		return
	}
	dest, err := url.Parse(base)
	if err != nil || dest.Scheme != "http" || dest.User != nil || token == "" {
		problem(w, 503, "gateway_unavailable")
		return
	}
	ip := net.ParseIP(dest.Hostname())
	if ip == nil || !ip.IsLoopback() {
		problem(w, 503, "local_gateway_required")
		return
	}
	dest.Path = r.URL.Path
	dest.RawQuery = r.URL.RawQuery
	req, err := http.NewRequestWithContext(r.Context(), r.Method, dest.String(), r.Body)
	if err != nil {
		problem(w, 400, "invalid_management_request")
		return
	}
	for _, name := range []string{"Content-Type", "If-Match", "Authorization"} {
		if v := r.Header.Get(name); v != "" {
			req.Header.Set(name, v)
		}
	}
	if req.Header.Get("Authorization") == "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if req.URL.Path == "/v1/oauth/login" {
		req.Host = r.Host
		if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			req.Header.Set("X-Forwarded-Proto", "https")
		}
	}
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		problem(w, 503, "gateway_unavailable")
		return
	}
	defer res.Body.Close()
	for _, name := range []string{"ETag", "Content-Type", "X-PicoClaw-Resource-ID", "Referrer-Policy"} {
		if v := res.Header.Get(name); v != "" {
			w.Header().Set(name, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}
