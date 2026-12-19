package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGenUIAssetsRoute(t *testing.T) {
	mux := http.NewServeMux()
	h := NewHandler("")
	h.registerGenUIAssetRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/genui/assets/ui.css", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for ui.css, got %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("unexpected content-type: %q", rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable cache header, got %q", rec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(rec.Body.String(), ".pico-shell") {
		t.Fatalf("unexpected ui.css body")
	}

	// Unknown or path traversal attempts must return 404.
	for _, bad := range []string{"/api/genui/assets/missing.js", "/api/genui/assets/..%2Fembed.go"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, bad, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s, got %d", bad, rec.Code)
		}
	}
}
