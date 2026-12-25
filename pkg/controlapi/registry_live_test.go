package controlapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/pid"
)

// A real loopback Gateway, persistence and model adapter. Only the external
// provider is local to the test. No third-party credentials or billing.
func TestRegistryGatewayReloadAndRestart(t *testing.T) {
	previousLevel := logger.GetLevel()
	t.Cleanup(func() { logger.SetLevel(previousLevel) })
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, path)
	t.Setenv("PICOCLAW_GATEWAY_HOST", "127.0.0.1")
	if testing.Short() {
		t.Skip("starts a local Gateway")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = filepath.Join(home, "workspace")
	cfg.Gateway.Port = port
	cfg.Gateway.Host = "127.0.0.1"
	cfg.Heartbeat.Enabled = false
	cfg.Agents.Defaults.ContextManager = "legacy"
	if err = config.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[{"id":"Catalog/Case","context_length":65536,"max_input_tokens":60000,"top_provider":{"max_completion_tokens":2048},"input_modalities":["text"],"output_modalities":["text"],"reasoning":false,"temperature":false,"tool_call":false,"structured_output":true}]}`)
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "incorrect path", 400)
			return
		}
		var input struct {
			Model       string
			MaxTokens   int               `json:"max_tokens"`
			Temperature *float64          `json:"temperature"`
			Tools       []json.RawMessage `json:"tools"`
			Reasoning   string            `json:"reasoning_effort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Model != "Catalog/Case" {
			t.Error("wrong upstream identity")
		}
		if input.MaxTokens != 2048 || input.Temperature != nil || len(input.Tools) > 0 || input.Reasoning != "" {
			t.Errorf("request ignored model metadata: %+v", input)
		}
		requests.Add(1)
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"gateway-ok"},"finish_reason":"stop"}]}`)
	}))
	defer remote.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	start := func() *gateway.Runtime {
		r := &gateway.Runtime{Home: home, ConfigPath: path, EnablePico: true, Embedded: true, SuppressBootstrapToken: true, RegisterControlPlane: Register}
		if err := r.Start(ctx); err != nil {
			t.Fatal(err)
		}
		return r
	}
	rt := start()
	defer func() { _ = rt.Stop(context.Background()) }()
	var etag string
	request := func(method, route string, body any, out any) {
		t.Helper()
		data := pid.ReadPidFileWithCheck(home)
		if data == nil {
			t.Fatal("gateway did not publish its PID")
		}
		raw, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d/v1/%s", data.Port, route), bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+data.Token)
		req.Header.Set("Content-Type", "application/json")
		if method != "GET" {
			req.Header.Set("If-Match", etag)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 {
			var result protocol.APIErrorBody
			_ = json.NewDecoder(res.Body).Decode(&result)
			t.Fatalf("%s %s: %d %s", method, route, res.StatusCode, result.Error)
		}
		if tag := res.Header.Get("ETag"); tag != "" {
			etag = tag
		}
		if err = json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(method, path string, body any) {
		t.Helper()
		var env protocol.ConfigEnvelope
		request(method, path, body, &env)
		if env.Operation == nil {
			t.Fatal("no operation result")
		}
		op := env.Operation
		for op.Status == "applying" || op.Status == "restoring" {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(30 * time.Millisecond):
			}
			request("GET", "config/operations/"+op.ID, nil, op)
		}
		if op.Status != "applied" || op.Applied != env.Version {
			t.Fatalf("apply failed: %+v", op)
		}
	}
	var accounts []protocol.AccountView
	request("GET", "providers", nil, &accounts)
	if len(accounts) != 0 {
		t.Fatal("nonempty first launch")
	}
	edit("POST", "providers", map[string]string{"name": "Endpoint", "protocol": "openai", "api_base": remote.URL + "/v1", "auth_type": "none"})
	request("GET", "providers", nil, &accounts)
	if len(accounts) != 1 || accounts[0].ModelCount != 0 {
		t.Fatal("empty account not persisted")
	}
	edit("POST", "providers/"+accounts[0].ID+"/refresh", nil)
	var models []protocol.ModelView
	request("GET", "models", nil, &models)
	if len(models) != 1 || models[0].Enabled {
		t.Fatal("unexpected model")
	}
	mid := models[0].ID
	checkMetadata := func(v protocol.ModelView) {
		t.Helper()
		md := v.Metadata
		if md.Limits != (config.TokenLimits{Context: 65536, Input: 60000, Output: 2048}) || md.Reasoning == nil || *md.Reasoning || md.StructuredOutput == nil || !*md.StructuredOutput || !v.Capabilities["chat"] || v.Capabilities["vision"] {
			t.Fatalf("invalid discovered metadata: %+v", md)
		}
	}
	checkMetadata(models[0])
	edit("PATCH", "models/by-id/"+mid, map[string]any{"enabled": true})
	if rt.ConfigSnapshot().Agents.Defaults.ModelName != "" {
		t.Fatal("enabled without consent")
	}
	edit("PUT", "models/default-chain", map[string]any{"default_model": mid, "fallback_chain": []string{}})
	chat := func() {
		t.Helper()
		mc, err := rt.ConfigSnapshot().GetModelConfig(mid)
		if err != nil || mc.MaxTokens != 2048 || mc.ContextWindow != 65536 || mc.Metadata.Limits.Input != 60000 {
			t.Fatalf("invalid runtime metadata after apply: %v", err)
		}
		reply, err := rt.AgentLoop().ProcessDirect(ctx, "Reply with gateway-ok", "pb1-chat")
		if err != nil || reply != "gateway-ok" {
			t.Fatalf("chat failed %q: %v", reply, err)
		}
	}
	chat()
	if err = rt.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	rt = start()
	if rt.ConfigSnapshot().Agents.Defaults.ModelName != mid {
		t.Fatal("lost default")
	}
	chat()
	if requests.Load() != 2 {
		t.Fatalf("expected two requests, got %d", requests.Load())
	}
	models = nil
	request("GET", "models", nil, &models)
	if len(models) != 1 || models[0].ID != mid {
		t.Fatal("lost model on restart")
	}
	checkMetadata(models[0])
	edit("PUT", "models/default-chain", map[string]any{"default_model": "", "fallback_chain": []string{}})
	var impact protocol.ModelImpact
	request("GET", "providers/"+accounts[0].ID+"/impact", nil, &impact)
	edit("DELETE", "providers/"+accounts[0].ID+"?preview_id="+impact.PreviewID, nil)
	if len(rt.ConfigSnapshot().ModelRegistry.Providers) > 0 {
		t.Fatal("last account not removed")
	}
}
