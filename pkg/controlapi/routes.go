package controlapi

import (
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/landiscovery"
)

func hostPlatform() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	default:
		return runtime.GOOS
	}
}

func hostDisplayName() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, ".local")
	return name
}

var (
	benchmarkV4 = netip.MustParsePrefix("198.18.0.0/15") // RFC 2544 (commonly used by Clash/Surge TUN Fake-IP)
	docNet1V4   = netip.MustParsePrefix("192.0.2.0/24")
	docNet2V4   = netip.MustParsePrefix("198.51.100.0/24")
	docNet3V4   = netip.MustParsePrefix("203.0.113.0/24")
)

func (s *server) listenPort() int {
	if s.boundPort > 0 {
		return s.boundPort
	}
	if s.options.Agent != nil {
		return s.options.Agent.GetConfig().Gateway.Port
	}
	return 0
}

func (s *server) advertisedRoutes() []protocol.EndpointRoute {
	listenPort := s.listenPort()
	if listenPort <= 0 || listenPort > 65535 {
		return nil
	}
	port := strconv.Itoa(listenPort)
	var routes []protocol.EndpointRoute
	addHost := func(host string, allowLocal bool) {
		host = strings.TrimSpace(strings.Trim(host, "[]"))
		if host == "" {
			return
		}
		kind := protocol.ClassifyHostRoute(host)
		if !allowLocal && kind == protocol.RouteLocal {
			return
		}
		endpoint := "http://" + net.JoinHostPort(host, port)
		routes = append(routes, protocol.EndpointRoute{
			Kind:     kind,
			URL:      endpoint,
			Priority: protocol.RoutePriority(kind),
		})
	}

	sawUnspecifiedV4 := false
	sawUnspecifiedV6 := false
	for _, bindHost := range s.options.BindHosts {
		ip, err := netip.ParseAddr(strings.Trim(bindHost, "[]"))
		if err == nil && ip.IsUnspecified() {
			if ip.Is4() {
				sawUnspecifiedV4 = true
			} else {
				sawUnspecifiedV6 = true
			}
			ifaces, ifaceErr := net.Interfaces()
			if ifaceErr != nil {
				addrs, _ := net.InterfaceAddrs()
				for _, addr := range addrs {
					appendInterfaceAddr("", 0, addr, ip, func(h string) { addHost(h, false) })
				}
				continue
			}
			for _, iface := range ifaces {
				if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
					continue
				}
				addrs, err := iface.Addrs()
				if err != nil {
					continue
				}
				for _, addr := range addrs {
					appendInterfaceAddr(iface.Name, iface.Flags, addr, ip, func(h string) { addHost(h, false) })
				}
			}
			continue
		}
		addHost(bindHost, true)
	}
	if len(routes) == 0 {
		if sawUnspecifiedV4 {
			addHost("127.0.0.1", true)
		} else if sawUnspecifiedV6 {
			addHost("::1", true)
		}
	}
	return protocol.NormalizeRoutes(routes)
}

func isNonRoutableSpecialIP(ip netip.Addr) bool {
	return benchmarkV4.Contains(ip) || docNet1V4.Contains(ip) || docNet2V4.Contains(ip) || docNet3V4.Contains(ip)
}

func shouldAdvertiseInterfaceAddr(ifaceName string, flags net.Flags, prefix netip.Prefix, bindAddr netip.Addr) bool {
	candidate := prefix.Addr().WithZone("").Unmap()
	if !candidate.IsValid() || candidate.IsLoopback() || candidate.IsLinkLocalUnicast() ||
		candidate.IsLinkLocalMulticast() || candidate.IsMulticast() || candidate.IsUnspecified() {
		return false
	}
	if bindAddr.IsValid() && bindAddr.Is4() && !candidate.Is4() {
		return false
	}
	if isNonRoutableSpecialIP(candidate) || landiscovery.IsNetworkOrBroadcastIPv4(prefix) {
		return false
	}
	// Tailscale overlay addresses live on utun/tailscale point-to-point interfaces and should always be advertised.
	if protocol.ClassifyHostRoute(candidate.String()) == protocol.RouteTailscale {
		return true
	}
	// Exclude local virtual/container bridges and point-to-point VPN/proxy TUN interfaces (e.g. Clash, OrbStack, Docker).
	if flags&net.FlagPointToPoint != 0 || landiscovery.IsVirtualInterface(ifaceName) {
		return false
	}
	return true
}

func appendInterfaceAddr(ifaceName string, flags net.Flags, addr net.Addr, bindAddr netip.Addr, add func(string)) {
	prefix, err := netip.ParsePrefix(addr.String())
	if err != nil {
		return
	}
	if !shouldAdvertiseInterfaceAddr(ifaceName, flags, prefix, bindAddr) {
		return
	}
	add(prefix.Addr().WithZone("").Unmap().String())
}

func (s *server) shouldAdvertiseMDNS() bool {
	if s.options.Agent == nil || s.listenPort() <= 0 {
		return false
	}
	for _, bindHost := range s.options.BindHosts {
		host := strings.TrimSpace(strings.Trim(bindHost, "[]"))
		if host == "" {
			continue
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			ip = ip.WithZone("").Unmap()
			if ip.IsUnspecified() || landiscovery.IsLANIPv4(ip) {
				return true
			}
		}
	}
	return false
}

func (s *server) mdnsAdvertisedAddrs() []netip.Addr {
	var out []netip.Addr
	seen := make(map[netip.Addr]bool)
	addIP := func(ip netip.Addr) {
		ip = ip.WithZone("").Unmap()
		if !landiscovery.IsLANIPv4(ip) || seen[ip] {
			return
		}
		seen[ip] = true
		out = append(out, ip)
	}
	for _, bindHost := range s.options.BindHosts {
		host := strings.TrimSpace(strings.Trim(bindHost, "[]"))
		ip, err := netip.ParseAddr(host)
		if err != nil {
			continue
		}
		ip = ip.WithZone("").Unmap()
		if ip.IsUnspecified() {
			for _, localIP := range landiscovery.LocalLANIPv4Addrs() {
				addIP(localIP)
			}
			continue
		}
		addIP(ip)
	}
	return out
}

func routeURLs(routes []protocol.EndpointRoute) []string {
	out := make([]string, 0, len(routes))
	for _, r := range routes {
		out = append(out, r.URL)
	}
	return out
}
