package protocol

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// RouteKind classifies how a client reaches a Gateway.
// RouteRelay is reserved for a future cloud-managed relay channel.
type RouteKind string

const (
	RouteLocal     RouteKind = "local"
	RouteLAN       RouteKind = "lan"
	RouteTailscale RouteKind = "tailscale"
	RouteDirect    RouteKind = "direct"
	RouteRelay     RouteKind = "relay"
)

// EndpointRoute describes one network path to a Gateway.
type EndpointRoute struct {
	Kind     RouteKind `json:"kind"`
	URL      string    `json:"url"`
	Label    string    `json:"label,omitempty"`
	Priority int       `json:"priority,omitempty"`
	Manual   bool      `json:"manual,omitempty"`
}

// PairingLink is the decoded payload of a picobot://pair QR code or link.
type PairingLink struct {
	GatewayID string          `json:"gateway_id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Code      string          `json:"code"`
	ExpiresAt time.Time       `json:"expires_at,omitempty"`
	Routes    []EndpointRoute `json:"routes,omitempty"`
}

var (
	tailscaleV4 = netip.MustParsePrefix("100.64.0.0/10")
	tailscaleV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func RoutePriority(kind RouteKind) int {
	switch kind {
	case RouteLocal:
		return 10
	case RouteLAN:
		return 20
	case RouteTailscale:
		return 30
	case RouteDirect:
		return 40
	case RouteRelay:
		return 50
	default:
		return 60
	}
}

// ClassifyHostRoute classifies an IP address or hostname into a route kind.
func ClassifyHostRoute(host string) RouteKind {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" {
		return RouteDirect
	}
	lower := strings.ToLower(host)
	if lower == "localhost" {
		return RouteLocal
	}
	if strings.HasSuffix(lower, ".ts.net") {
		return RouteTailscale
	}
	if strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".lan") || strings.HasSuffix(lower, ".home.arpa") {
		return RouteLAN
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.WithZone("").Unmap()
		if addr.IsLoopback() {
			return RouteLocal
		}
		if tailscaleV4.Contains(addr) || tailscaleV6.Contains(addr) {
			return RouteTailscale
		}
		if addr.IsPrivate() || addr.IsLinkLocalUnicast() {
			return RouteLAN
		}
		return RouteDirect
	}
	return RouteDirect
}

// ClassifyURLRoute classifies an HTTP(S) endpoint URL into a route kind.
func ClassifyURLRoute(rawURL string) RouteKind {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return RouteDirect
	}
	return ClassifyHostRoute(u.Hostname())
}

// NormalizeRouteURL canonicalizes an HTTP/HTTPS Gateway endpoint URL.
func NormalizeRouteURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("invalid endpoint URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("invalid endpoint URL")
	}
	if host, port, splitErr := net.SplitHostPort(u.Host); splitErr == nil {
		if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
			if strings.Contains(host, ":") {
				u.Host = "[" + host + "]"
			} else {
				u.Host = host
			}
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// NormalizeRoutes validates, deduplicates, fills defaults, and sorts routes by priority.
func NormalizeRoutes(routes []EndpointRoute) []EndpointRoute {
	seen := make(map[string]int, len(routes))
	out := make([]EndpointRoute, 0, len(routes))
	for _, route := range routes {
		cleanURL, err := NormalizeRouteURL(route.URL)
		if err != nil {
			continue
		}
		route.URL = cleanURL
		if route.Kind == "" {
			route.Kind = ClassifyURLRoute(cleanURL)
		}
		if route.Priority <= 0 {
			route.Priority = RoutePriority(route.Kind)
		}
		if idx, exists := seen[cleanURL]; exists {
			// Preserve manual flag and prefer a more specific kind or lower priority.
			if route.Manual {
				out[idx].Manual = true
			}
			if route.Label != "" && out[idx].Label == "" {
				out[idx].Label = route.Label
			}
			if route.Priority < out[idx].Priority {
				out[idx].Priority = route.Priority
				out[idx].Kind = route.Kind
			}
			continue
		}
		seen[cleanURL] = len(out)
		out = append(out, route)
	}
	slices.SortStableFunc(out, compareRoutes)
	return out
}

func compareRoutes(a, b EndpointRoute) int {
	return cmp.Or(
		cmp.Compare(a.Priority, b.Priority),
		cmp.Compare(routeAddressRank(a.URL), routeAddressRank(b.URL)),
		cmp.Compare(a.URL, b.URL),
	)
}

// Prefer IPv4 addresses over IPv6 addresses within the same route kind.
func routeAddressRank(rawURL string) int {
	u, err := url.Parse(rawURL)
	if err != nil {
		return 2
	}
	host := u.Hostname()
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Unmap().Is4() {
			return 0
		}
		return 1
	}
	return 0
}

// MergeRoutes updates auto-discovered routes from a Gateway while preserving manual routes.
// If incoming is empty, existing routes are retained unchanged.
func MergeRoutes(existing, incoming []EndpointRoute) []EndpointRoute {
	if len(incoming) == 0 {
		return NormalizeRoutes(existing)
	}
	combined := make([]EndpointRoute, 0, len(existing)+len(incoming))
	for _, r := range existing {
		if r.Manual || r.Kind == RouteLocal || r.Kind == RouteRelay {
			combined = append(combined, r)
		}
	}
	for _, r := range incoming {
		r.Manual = false
		combined = append(combined, r)
	}
	return NormalizeRoutes(combined)
}

type pairLinkWire struct {
	GatewayID string          `json:"id,omitempty"`
	Name      string          `json:"n,omitempty"`
	Code      string          `json:"c"`
	Expires   int64           `json:"e,omitempty"`
	Routes    []pairLinkRoute `json:"r,omitempty"`
}

type pairLinkRoute struct {
	Kind RouteKind `json:"k,omitempty"`
	URL  string    `json:"u"`
}

// EncodePairLink produces a compact picobot://pair URI suitable for QR codes.
func EncodePairLink(ticket PairingTicket) string {
	routes := ticket.Routes
	if len(routes) == 0 && len(ticket.Endpoints) > 0 {
		for _, ep := range ticket.Endpoints {
			routes = append(routes, EndpointRoute{Kind: ClassifyURLRoute(ep), URL: ep})
		}
	}
	routes = NormalizeRoutes(routes)
	wire := pairLinkWire{
		GatewayID: ticket.Fingerprint,
		Name:      ticket.HostName,
		Code:      strings.TrimSpace(ticket.Code),
	}
	if !ticket.ExpiresAt.IsZero() {
		wire.Expires = ticket.ExpiresAt.Unix()
	}
	hasNonLocal := false
	for _, r := range routes {
		if r.Kind != RouteLocal {
			hasNonLocal = true
			break
		}
	}
	for _, r := range routes {
		if hasNonLocal && r.Kind == RouteLocal {
			continue
		}
		wire.Routes = append(wire.Routes, pairLinkRoute{Kind: r.Kind, URL: r.URL})
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		return ""
	}
	q := url.Values{}
	q.Set("v", "1")
	q.Set("d", base64.RawURLEncoding.EncodeToString(raw))
	return "picobot://pair?" + q.Encode()
}

// DecodePairLink parses a picobot://pair URI (compact base64url payload or query params).
func DecodePairLink(raw string) (PairingLink, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > 8192 {
		return PairingLink{}, errors.New("pairing link too large")
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "picobot") || !strings.EqualFold(u.Host, "pair") {
		return PairingLink{}, errors.New("invalid PicoBot pairing link")
	}
	q := u.Query()
	if encoded := q.Get("d"); encoded != "" {
		data, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			return PairingLink{}, errors.New("invalid pairing payload encoding")
		}
		var wire pairLinkWire
		if err := json.Unmarshal(data, &wire); err != nil {
			return PairingLink{}, errors.New("invalid pairing payload")
		}
		code := strings.TrimSpace(wire.Code)
		if code == "" {
			return PairingLink{}, errors.New("pairing link is missing code")
		}
		routes := make([]EndpointRoute, 0, len(wire.Routes))
		for _, r := range wire.Routes {
			// Always re-derive route kind from the URL rather than trusting external claims.
			routes = append(routes, EndpointRoute{URL: r.URL})
		}
		routes = NormalizeRoutes(routes)
		if len(routes) == 0 {
			return PairingLink{}, errors.New("pairing link has no reachable routes")
		}
		link := PairingLink{
			GatewayID: strings.TrimSpace(wire.GatewayID),
			Name:      strings.TrimSpace(wire.Name),
			Code:      code,
			Routes:    routes,
		}
		if wire.Expires > 0 {
			link.ExpiresAt = time.Unix(wire.Expires, 0).UTC()
		}
		return link, nil
	}

	code := ""
	for _, key := range []string{"code", "c", "token"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			code = v
			break
		}
	}
	if code == "" {
		return PairingLink{}, errors.New("pairing link is missing code")
	}
	var routes []EndpointRoute
	addRawEndpoint := func(ep string) {
		ep = strings.TrimSpace(ep)
		if ep == "" {
			return
		}
		if !strings.Contains(ep, "://") {
			ep = "http://" + ep
		}
		routes = append(routes, EndpointRoute{Kind: ClassifyURLRoute(ep), URL: ep})
	}
	for _, ep := range q["endpoint"] {
		addRawEndpoint(ep)
	}
	for _, key := range []string{"url", "e", "host"} {
		addRawEndpoint(q.Get(key))
	}
	routes = NormalizeRoutes(routes)
	if len(routes) == 0 {
		return PairingLink{}, errors.New("pairing link has no reachable routes")
	}
	return PairingLink{
		GatewayID: strings.TrimSpace(q.Get("gateway_id")),
		Name:      strings.TrimSpace(q.Get("name")),
		Code:      code,
		Routes:    routes,
	}, nil
}

// HostPort extracts a clean host:port or host string for display.
func HostPort(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return strings.TrimSpace(rawURL)
	}
	if h, p, err := net.SplitHostPort(u.Host); err == nil {
		if (u.Scheme == "http" && p == "80") || (u.Scheme == "https" && p == "443") {
			return h
		}
		return u.Host
	}
	return u.Host
}
