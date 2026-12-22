package mcpapp

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func Domains(hints, allowed []string) []string {
	var out []string
	for _, s := range hints {
		if ValidAppOrigin(s) && slices.Contains(allowed, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
func ValidURI(s string) bool {
	u, e := url.Parse(s)
	return len(s) <= 2048 && strings.HasPrefix(s, "ui://") && e == nil && u.Hostname() != "" && u.User == nil && u.Fragment == "" && !strings.ContainsAny(s, " \t\r\n\\")
}

var hostLabel = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func ValidAppOrigin(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "wss") || s != u.Scheme+"://"+u.Host || strings.HasSuffix(s, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6() && ip.Zone() == ""
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}
