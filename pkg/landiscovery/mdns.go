// Package landiscovery provides zero-dependency RFC 6762/6763 mDNS discovery
// for PicoClaw Gateways on the local network (_picoclaw._tcp.local.).
package landiscovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

const (
	// ServiceType is the DNS-SD service name advertised by PicoClaw Gateways.
	ServiceType = "_picoclaw._tcp.local."
	// DefaultMulticastAddr is the standard IPv4 mDNS multicast group and port.
	DefaultMulticastAddr = "224.0.0.251:5353"

	unicastResponseBit = dnsmessage.Class(0x8000)
	cacheFlushBit      = dnsmessage.Class(0x8000)
)

// Announcement describes a Gateway advertised on the local network.
type Announcement struct {
	GatewayID string
	HostName  string
	Platform  string
	Port      int
	// Addrs optionally pins the advertised IPv4 addresses (primarily for tests).
	// When nil, the responder dynamically resolves active LAN IPv4 addresses on each query.
	Addrs func() []netip.Addr
}

// DiscoveredGateway is one Gateway discovered via mDNS on the local network.
type DiscoveredGateway struct {
	GatewayID string
	HostName  string
	Platform  string
	Port      int
	Addresses []string // IPv4/IPv6 strings
}

// URLs returns canonical HTTP endpoint URLs for every discovered address.
func (d DiscoveredGateway) URLs() []string {
	out := make([]string, 0, len(d.Addresses))
	port := strconv.Itoa(d.Port)
	for _, addr := range d.Addresses {
		u := "http://" + net.JoinHostPort(addr, port)
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// Responder answers mDNS queries for a running Gateway.
type Responder struct {
	info      Announcement
	conn      *net.UDPConn
	mcastAddr *net.UDPAddr
	cancel    context.CancelFunc
	done      chan struct{}
	closeOnce sync.Once
}

// StartResponder starts an IPv4 mDNS responder on the standard 224.0.0.251:5353 group.
func StartResponder(ctx context.Context, info Announcement) (*Responder, error) {
	mcastAddr, err := net.ResolveUDPAddr("udp4", DefaultMulticastAddr)
	if err != nil {
		return nil, err
	}
	conn, err := listenMulticast(mcastAddr)
	if err != nil {
		return nil, err
	}
	return startResponderOnConn(ctx, info, conn, mcastAddr), nil
}

// startResponderOnConn starts a responder on a caller-supplied UDP socket (used by tests).
func startResponderOnConn(ctx context.Context, info Announcement, conn *net.UDPConn, replyMulticast *net.UDPAddr) *Responder {
	runCtx, cancel := context.WithCancel(ctx)
	r := &Responder{
		info:      info,
		conn:      conn,
		mcastAddr: replyMulticast,
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	go r.serve(runCtx)
	return r
}

func listenMulticast(addr *net.UDPAddr) (*net.UDPConn, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return net.ListenMulticastUDP("udp4", nil, addr)
	}
	var candidates []*net.Interface
	for i := range ifaces {
		iface := &ifaces[i]
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 ||
			iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 ||
			IsVirtualInterface(iface.Name) {
			continue
		}
		candidates = append(candidates, iface)
	}

	var conn *net.UDPConn
	joinedIdx := -1
	var lastErr error
	for i, iface := range candidates {
		c, listenErr := net.ListenMulticastUDP("udp4", iface, addr)
		if listenErr == nil {
			conn = c
			joinedIdx = i
			break
		}
		lastErr = listenErr
	}
	if conn == nil {
		c, listenErr := net.ListenMulticastUDP("udp4", nil, addr)
		if listenErr != nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, listenErr
		}
		conn = c
	}

	// Join the multicast group on every remaining active physical interface so
	// multi-homed hosts (e.g. Ethernet + Wi-Fi) answer mDNS queries on all LANs.
	pconn := ipv4.NewPacketConn(conn)
	group := &net.UDPAddr{IP: addr.IP}
	for i, iface := range candidates {
		if i == joinedIdx {
			continue
		}
		_ = pconn.JoinGroup(iface, group)
	}
	return conn, nil
}

// Close stops the responder and releases its UDP socket.
func (r *Responder) Close() {
	if r == nil {
		return
	}
	r.closeOnce.Do(func() {
		r.cancel()
		_ = r.conn.Close()
		<-r.done
	})
}

func (r *Responder) serve(ctx context.Context) {
	defer close(r.done)
	stop := context.AfterFunc(ctx, func() { _ = r.conn.Close() })
	defer stop()

	// Send an initial unsolicited announcement so already-listening clients discover us immediately.
	if packet, err := buildResponsePacket(r.info, 0, r.resolveAddrs()); err == nil && r.mcastAddr != nil {
		_, _ = r.conn.WriteToUDP(packet, r.mcastAddr)
	}

	buf := make([]byte, 4096)
	for ctx.Err() == nil {
		n, src, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		id, matched, unicast := matchQuery(buf[:n], r.info.GatewayID)
		if !matched {
			continue
		}
		addrs := r.resolveAddrs()
		if len(addrs) == 0 {
			continue
		}
		respID := uint16(0)
		// RFC 6762 §6.7: legacy unicast queries (source port != 5353) expect the query ID echoed back.
		if src != nil && src.Port != 5353 {
			respID = id
			unicast = true
		}
		packet, err := buildResponsePacket(r.info, respID, addrs)
		if err != nil {
			continue
		}
		target := r.mcastAddr
		if unicast && src != nil {
			target = src
		}
		if target != nil {
			_, _ = r.conn.WriteToUDP(packet, target)
		}
	}
}

func (r *Responder) resolveAddrs() []netip.Addr {
	if r.info.Addrs != nil {
		return r.info.Addrs()
	}
	return LocalLANIPv4Addrs()
}

// IsLANIPv4 reports whether ip is a private RFC1918 unicast IPv4 address
// suitable for LAN mDNS advertisement.
func IsLANIPv4(ip netip.Addr) bool {
	ip = ip.WithZone("").Unmap()
	return ip.Is4() && ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()
}

// LocalLANIPv4Addrs returns active RFC1918 IPv4 host addresses on non-virtual
// local network interfaces.
func LocalLANIPv4Addrs() []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	seen := make(map[netip.Addr]bool)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		if IsVirtualInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			prefix, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			ip := prefix.Addr().WithZone("").Unmap()
			// Only advertise real RFC1918 private LAN host IPv4 addresses over mDNS.
			if !IsLANIPv4(ip) || IsNetworkOrBroadcastIPv4(prefix) || seen[ip] {
				continue
			}
			seen[ip] = true
			out = append(out, ip)
		}
	}
	return out
}

// IsVirtualInterface reports whether name looks like a local virtual, bridge,
// container, or tunnel network interface that should not be advertised on LAN.
func IsVirtualInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, prefix := range []string{
		"bridge", "vmenet", "awdl", "llw", "anpi", "ap", "gif", "stf", "feth",
		"docker", "br-", "veth", "virbr", "vmnet", "vboxnet", "cni", "flannel", "cali", "kube", "podman",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	for _, sub := range []string{"vethernet", "wsl", "vmware", "virtualbox", "hyper-v", "orbstack"} {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

// IsNetworkOrBroadcastIPv4 reports whether prefix's address is the subnet's
// network or broadcast address (for IPv4 subnets with prefix length < 31).
func IsNetworkOrBroadcastIPv4(prefix netip.Prefix) bool {
	ip := prefix.Addr().WithZone("").Unmap()
	bits := prefix.Bits()
	if !ip.Is4() || bits >= 31 || bits <= 0 {
		return false
	}
	if prefix.Masked().Addr() == ip {
		return true
	}
	raw := ip.As4()
	hostMask := uint32((1 << (32 - bits)) - 1)
	val := uint32(raw[0])<<24 | uint32(raw[1])<<16 | uint32(raw[2])<<8 | uint32(raw[3])
	return (val & hostMask) == hostMask
}

// Discover browses the local network for PicoClaw Gateways over mDNS.
func Discover(ctx context.Context, timeout time.Duration) ([]DiscoveredGateway, error) {
	mcastAddr, err := net.ResolveUDPAddr("udp4", DefaultMulticastAddr)
	if err != nil {
		return nil, err
	}
	return discoverAt(ctx, mcastAddr, timeout)
}

func discoverAt(ctx context.Context, target *net.UDPAddr, timeout time.Duration) ([]DiscoveredGateway, error) {
	if timeout <= 0 {
		timeout = 800 * time.Millisecond
	}
	// Use an ephemeral unicast UDP socket with the mDNS QU bit set so discovery
	// works cleanly alongside OS mDNS daemons on macOS, iOS, Android, and Linux.
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	done := make(chan struct{})
	defer func() {
		close(done)
		wg.Wait()
		_ = conn.Close()
	}()

	query, err := buildQueryPacket(ServiceType, true)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetReadDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	if _, err := conn.WriteToUDP(query, target); err != nil {
		return nil, err
	}
	// Send a second query halfway through in case the first UDP packet was dropped on Wi-Fi.
	wg.Add(1)
	go func() {
		defer wg.Done()
		wait := timeout / 3
		if wait < 80*time.Millisecond {
			return
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-done:
		case <-ctx.Done():
		case <-timer.C:
			_, _ = conn.WriteToUDP(query, target)
		}
	}()

	found := make(map[string]*DiscoveredGateway)
	buf := make([]byte, 4096)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			var netErr net.Error
			if (errors.As(err, &netErr) && netErr.Timeout()) || ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			timer := time.NewTimer(50 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				continue
			case <-timer.C:
			}
			continue
		}
		for _, item := range parseResponsePackets(buf[:n], src) {
			existing, exists := found[item.GatewayID]
			if !exists {
				copyItem := item
				found[item.GatewayID] = &copyItem
				continue
			}
			if existing.HostName == "" {
				existing.HostName = item.HostName
			}
			if existing.Platform == "" {
				existing.Platform = item.Platform
			}
			if existing.Port == 0 {
				existing.Port = item.Port
			}
			for _, addr := range item.Addresses {
				if !slices.Contains(existing.Addresses, addr) {
					existing.Addresses = append(existing.Addresses, addr)
				}
			}
		}
	}

	out := make([]DiscoveredGateway, 0, len(found))
	for _, item := range found {
		slices.Sort(item.Addresses)
		out = append(out, *item)
	}
	slices.SortFunc(out, func(a, b DiscoveredGateway) int {
		return strings.Compare(a.GatewayID, b.GatewayID)
	})
	return out, nil
}

func instanceFullName(gatewayID string) string {
	clean := sanitizeLabel(gatewayID)
	if clean == "" {
		clean = "gateway"
	}
	return clean + "." + ServiceType
}

func hostFullName(gatewayID string) string {
	clean := sanitizeLabel(gatewayID)
	if clean == "" {
		clean = "gateway"
	}
	return clean + ".local."
}

func sanitizeLabel(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
		if b.Len() >= 60 {
			break
		}
	}
	return b.String()
}

func buildQueryPacket(name string, unicast bool) ([]byte, error) {
	dnsName, err := dnsmessage.NewName(name)
	if err != nil {
		return nil, err
	}
	class := dnsmessage.ClassINET
	if unicast {
		class |= unicastResponseBit
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: 0, Response: false})
	b.EnableCompression()
	if err := b.StartQuestions(); err != nil {
		return nil, err
	}
	if err := b.Question(dnsmessage.Question{
		Name:  dnsName,
		Type:  dnsmessage.TypePTR,
		Class: class,
	}); err != nil {
		return nil, err
	}
	return b.Finish()
}

func matchQuery(packet []byte, gatewayID string) (uint16, bool, bool) {
	var p dnsmessage.Parser
	hdr, err := p.Start(packet)
	if err != nil || hdr.Response {
		return 0, false, false
	}
	wantInstance := strings.ToLower(instanceFullName(gatewayID))
	wantHost := strings.ToLower(hostFullName(gatewayID))
	for {
		q, err := p.Question()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return 0, false, false
		}
		name := strings.ToLower(q.Name.String())
		unicast := (q.Class & unicastResponseBit) != 0
		if name == ServiceType || name == wantInstance || name == wantHost {
			return hdr.ID, true, unicast
		}
	}
	return 0, false, false
}

func truncateTXTEntry(entry string) string {
	if len(entry) <= 255 {
		return entry
	}
	end := 255
	for end > 0 && !utf8.RuneStart(entry[end]) {
		end--
	}
	return entry[:end]
}

func buildResponsePacket(info Announcement, id uint16, addrs []netip.Addr) ([]byte, error) {
	if info.GatewayID == "" || info.Port <= 0 || info.Port > 65535 || len(addrs) == 0 {
		return nil, errors.New("incomplete mDNS announcement")
	}
	svcName, err := dnsmessage.NewName(ServiceType)
	if err != nil {
		return nil, err
	}
	instName, err := dnsmessage.NewName(instanceFullName(info.GatewayID))
	if err != nil {
		return nil, err
	}
	hostName, err := dnsmessage.NewName(hostFullName(info.GatewayID))
	if err != nil {
		return nil, err
	}

	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{
		ID:            id,
		Response:      true,
		Authoritative: true,
	})
	b.EnableCompression()
	if err := b.StartAnswers(); err != nil {
		return nil, err
	}
	if err := b.PTRResource(
		dnsmessage.ResourceHeader{Name: svcName, Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET, TTL: 120},
		dnsmessage.PTRResource{PTR: instName},
	); err != nil {
		return nil, err
	}
	if err := b.SRVResource(
		dnsmessage.ResourceHeader{Name: instName, Type: dnsmessage.TypeSRV, Class: dnsmessage.ClassINET | cacheFlushBit, TTL: 120},
		dnsmessage.SRVResource{Port: uint16(info.Port), Target: hostName},
	); err != nil {
		return nil, err
	}
	txt := []string{"v=1", truncateTXTEntry("id=" + info.GatewayID)}
	if h := strings.TrimSpace(info.HostName); h != "" {
		txt = append(txt, truncateTXTEntry("name="+h))
	}
	if p := strings.TrimSpace(info.Platform); p != "" {
		txt = append(txt, truncateTXTEntry("platform="+p))
	}
	if err := b.TXTResource(
		dnsmessage.ResourceHeader{Name: instName, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET | cacheFlushBit, TTL: 120},
		dnsmessage.TXTResource{TXT: txt},
	); err != nil {
		return nil, err
	}
	for _, ip := range addrs {
		ip = ip.Unmap()
		if !ip.Is4() {
			continue
		}
		if err := b.AResource(
			dnsmessage.ResourceHeader{Name: hostName, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET | cacheFlushBit, TTL: 120},
			dnsmessage.AResource{A: ip.As4()},
		); err != nil {
			return nil, err
		}
	}
	return b.Finish()
}

func parseResponsePacket(packet []byte, src *net.UDPAddr) (DiscoveredGateway, bool) {
	items := parseResponsePackets(packet, src)
	if len(items) == 0 {
		return DiscoveredGateway{}, false
	}
	return items[0], true
}

func parseResponsePackets(packet []byte, src *net.UDPAddr) []DiscoveredGateway {
	var p dnsmessage.Parser
	hdr, err := p.Start(packet)
	if err != nil || !hdr.Response {
		return nil
	}
	_ = p.SkipAllQuestions()

	type instanceRecord struct {
		gateway   DiscoveredGateway
		srvTarget string
	}
	instances := make(map[string]*instanceRecord)
	getInstance := func(name string) *instanceRecord {
		rec, ok := instances[name]
		if !ok {
			rec = &instanceRecord{}
			instances[name] = rec
		}
		return rec
	}

	type aRecord struct {
		name string
		ip   netip.Addr
	}
	var aRecords []aRecord

	readSection := func(next func() (dnsmessage.ResourceHeader, error), skip func() error) {
		for {
			rh, err := next()
			if errors.Is(err, dnsmessage.ErrSectionDone) || err != nil {
				return
			}
			switch rh.Type {
			case dnsmessage.TypePTR:
				r, err := p.PTRResource()
				if err == nil && strings.EqualFold(rh.Name.String(), ServiceType) {
					target := strings.ToLower(r.PTR.String())
					if strings.HasSuffix(target, "."+ServiceType) {
						getInstance(target)
					}
				}
			case dnsmessage.TypeSRV:
				r, err := p.SRVResource()
				if err == nil {
					inst := strings.ToLower(rh.Name.String())
					if strings.HasSuffix(inst, "."+ServiceType) {
						rec := getInstance(inst)
						rec.gateway.Port = int(r.Port)
						rec.srvTarget = strings.ToLower(r.Target.String())
					}
				}
			case dnsmessage.TypeTXT:
				r, err := p.TXTResource()
				if err == nil {
					inst := strings.ToLower(rh.Name.String())
					if strings.HasSuffix(inst, "."+ServiceType) {
						rec := getInstance(inst)
						for _, entry := range r.TXT {
							k, v, ok := strings.Cut(entry, "=")
							if !ok {
								continue
							}
							switch k {
							case "id":
								rec.gateway.GatewayID = strings.TrimSpace(v)
							case "name":
								rec.gateway.HostName = strings.TrimSpace(v)
							case "platform":
								rec.gateway.Platform = strings.TrimSpace(v)
							}
						}
					}
				}
			case dnsmessage.TypeA:
				r, err := p.AResource()
				if err == nil {
					aRecords = append(aRecords, aRecord{
						name: strings.ToLower(rh.Name.String()),
						ip:   netip.AddrFrom4(r.A),
					})
				}
			default:
				_ = skip()
			}
		}
	}

	readSection(p.AnswerHeader, p.SkipAnswer)
	readSection(p.AuthorityHeader, p.SkipAuthority)
	readSection(p.AdditionalHeader, p.SkipAdditional)

	var out []DiscoveredGateway
	for _, rec := range instances {
		gw := rec.gateway
		if gw.GatewayID == "" || gw.Port <= 0 || gw.Port > 65535 {
			continue
		}
		for _, a := range aRecords {
			if rec.srvTarget != "" && a.name != rec.srvTarget {
				continue
			}
			if a.ip.IsLoopback() || a.ip.IsLinkLocalUnicast() || a.ip.IsMulticast() || a.ip.IsUnspecified() {
				continue
			}
			ipStr := a.ip.String()
			if !slices.Contains(gw.Addresses, ipStr) {
				gw.Addresses = append(gw.Addresses, ipStr)
			}
		}
		if len(gw.Addresses) == 0 && src != nil && src.IP != nil {
			if ip, ok := netip.AddrFromSlice(src.IP); ok {
				gw.Addresses = append(gw.Addresses, ip.Unmap().String())
			}
		}
		if len(gw.Addresses) == 0 {
			continue
		}
		slices.Sort(gw.Addresses)
		out = append(out, gw)
	}
	slices.SortFunc(out, func(a, b DiscoveredGateway) int {
		return strings.Compare(a.GatewayID, b.GatewayID)
	})
	return out
}
