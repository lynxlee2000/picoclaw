package mcp

import (
	_ "embed"
	"html/template"
	"net/http"
	"strings"
)

//go:embed oauth_page.html
var oauthHTML string
var oauthPage = template.Must(template.New("oauth").Parse(oauthHTML))

func renderOAuthPage(w http.ResponseWriter, r *http.Request, name, client, state string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	zh := strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "zh")
	_ = oauthPage.Execute(w, struct {
		Name                                            string
		Chinese, Success, Received, Denied, Native, Web bool
	}{name, zh, state == "success", state == "received", state == "denied", client == "picobot", client == "web"})
}
