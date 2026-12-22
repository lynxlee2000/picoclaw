package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestUnknownAPIPathStays404(t *testing.T) {
	mux := http.NewServeMux()
	registerEmbedRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/not-found", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusNotFound)
	}
}

func TestMissingAssetStays404(t *testing.T) {
	mux := http.NewServeMux()
	registerEmbedRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/assets/not-found.js", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusNotFound)
	}
}

func TestSandboxOnlyFramesBundledProxy(t *testing.T) {
	mux := http.NewServeMux()
	registerFrontendFiles(mux, fstest.MapFS{
		"a2ui-sandbox/sandbox.html": {Data: []byte("<html>proxy</html>")},
		"a2ui-sandbox/sandbox.js":   {Data: []byte("export {}")},
		"index.html":                {Data: []byte("index")},
	})
	for _, tc := range []struct {
		path        string
		code        int
		frame, mime string
	}{
		{"/a2ui-sandbox/sandbox.html?disable_security_self_test=true", 200, "SAMEORIGIN", "text/html"},
		{"/a2ui-sandbox/sandbox.js", 200, "DENY", "javascript"},
		{"/a2ui-sandbox/unknown", 404, "DENY", ""},
		{"/a2ui-sandbox/sandbox-url.html", 404, "DENY", ""},
		{"/", 200, "DENY", "text/html"},
	} {
		rec := httptest.NewRecorder()
		rec.Header().Set("X-Frame-Options", "DENY")
		mux.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		if rec.Code != tc.code || rec.Header().Get("X-Frame-Options") != tc.frame || !strings.Contains(rec.Header().Get("Content-Type"), tc.mime) {
			t.Errorf("%s: %d %+v", tc.path, rec.Code, rec.Header())
		}
		if tc.frame == "SAMEORIGIN" && !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'self'") {
			t.Error("proxy must restrict ancestors")
		}
	}
}
