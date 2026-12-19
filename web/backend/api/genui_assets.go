package api

import (
	"net/http"
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui/assets"
)

func (h *Handler) registerGenUIAssetRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/genui/assets/{name}", handleGenUIAsset)
}

func handleGenUIAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") {
		http.NotFound(w, r)
		return
	}
	var mimeType string
	for _, f := range assets.Manifest() {
		if f.Name == name {
			mimeType = f.MIME
			break
		}
	}
	if mimeType == "" {
		http.NotFound(w, r)
		return
	}
	data, ok := assets.Lookup(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}
