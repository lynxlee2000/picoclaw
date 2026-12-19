package mcpapp

import (
	"net/url"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui"
)

func Domains(hints, allowed []string) []string {
	var out []string
	for _, s := range hints {
		if genui.ValidAppOrigin(s) && slices.Contains(allowed, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
func ValidURI(s string) bool {
	u, e := url.Parse(s)
	return len(s) <= 2048 && strings.HasPrefix(s, "ui://") && e == nil && u.Hostname() != "" && u.User == nil && u.Fragment == "" && !strings.ContainsAny(s, " \t\r\n\\")
}
