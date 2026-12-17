package genui

import (
	"net/url"
	"strings"
	"unicode"
)

// LinkURL accepts destinations for an explicit user click. Network assets
// still use HTTP(S) only. Local files, app schemes and dial commands are not links.
func LinkURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.ContainsRune(raw, '\\') || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return ""
	}
	switch u.Scheme {
	case "http", "https":
		if u.Hostname() != "" {
			return raw
		}
	case "mailto":
		s, err := url.PathUnescape(raw)
		if err == nil && u.Opaque != "" && strings.Contains(u.Opaque, "@") &&
			strings.IndexFunc(s, unicode.IsControl) < 0 {
			return raw
		}
	case "tel":
		number := strings.TrimPrefix(u.Opaque, "+")
		if u.RawQuery != "" || u.Fragment != "" || !strings.ContainsAny(number, "0123456789") {
			return ""
		}
		for _, r := range number {
			if (r < '0' || r > '9') && !strings.ContainsRune(" -().", r) {
				return ""
			}
		}
		return raw
	}
	return ""
}
