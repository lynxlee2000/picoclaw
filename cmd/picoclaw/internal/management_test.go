package internal

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/controlapi"
)

func TestManagementDoNilBodyAndRichErrorFormatting(t *testing.T) {
	var observedBody string
	var observedContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		observedBody = string(raw)
		observedContentType = r.Header.Get("Content-Type")
		if r.URL.Path == "/v1/config" {
			w.Header().Set("ETag", `"etag-1"`)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"config":{},"etag":"etag-1","version":1}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"model_in_use","field":"model_id","message":"Model is still referenced.","references":[{"model_id":"m1","purpose":"chat","path":"agents.defaults.model_name"}]}`))
	}))
	defer srv.Close()

	m := &Management{
		handler: controlapi.NewManagement(filepath.Join(t.TempDir(), "config.json"), func() (string, string, bool) {
			return srv.URL, "pid-token", true
		}),
	}
	defer m.Close()

	if _, err := m.Do(context.Background(), "GET", "config", nil, nil); err != nil {
		t.Fatalf("GET config failed: %v", err)
	}
	if observedBody != "" {
		t.Fatalf("expected empty body for nil payload, got %q", observedBody)
	}
	if observedContentType != "" {
		t.Fatalf("expected empty Content-Type for nil payload, got %q", observedContentType)
	}

	_, err := m.Do(context.Background(), "POST", "providers/p1/refresh", nil, nil)
	if err == nil {
		t.Fatal("expected error for 409 response")
	}
	if observedBody != "" {
		t.Fatalf("expected empty body on POST with nil payload, got %q", observedBody)
	}
	for _, want := range []string{"model_in_use", "model_id", "Model is still referenced.", "agents.defaults.model_name (chat)"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err.Error(), want)
		}
	}
}
