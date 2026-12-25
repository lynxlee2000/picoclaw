package landiscovery

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/net/dns/dnsmessage"
)

func TestResponderAndDiscoverDynamicIP(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	target := conn.LocalAddr().(*net.UDPAddr)

	var mu sync.Mutex
	currentIP := netip.MustParseAddr("192.168.1.25")
	resp := startResponderOnConn(t.Context(), Announcement{
		GatewayID: "gw_mdns_test",
		HostName:  "Lee-MacBook-Pro",
		Platform:  "macos",
		Port:      18790,
		Addrs: func() []netip.Addr {
			mu.Lock()
			defer mu.Unlock()
			return []netip.Addr{currentIP}
		},
	}, conn, nil)
	defer resp.Close()

	found, err := discoverAt(context.Background(), target, 350*time.Millisecond)
	if err != nil {
		t.Fatalf("discoverAt: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("got %d gateways, want 1: %+v", len(found), found)
	}
	if found[0].GatewayID != "gw_mdns_test" || found[0].HostName != "Lee-MacBook-Pro" || found[0].Platform != "macos" || found[0].Port != 18790 {
		t.Fatalf("unexpected gateway: %+v", found[0])
	}
	if urls := found[0].URLs(); len(urls) != 1 || urls[0] != "http://192.168.1.25:18790" {
		t.Fatalf("unexpected URLs: %+v", urls)
	}

	// Simulate DHCP renewing the host's LAN IP without restarting the Gateway.
	mu.Lock()
	currentIP = netip.MustParseAddr("192.168.1.88")
	mu.Unlock()

	found2, err := discoverAt(context.Background(), target, 350*time.Millisecond)
	if err != nil {
		t.Fatalf("discoverAt after IP change: %v", err)
	}
	if len(found2) != 1 || len(found2[0].URLs()) != 1 || found2[0].URLs()[0] != "http://192.168.1.88:18790" {
		t.Fatalf("expected updated LAN IP after DHCP change, got %+v", found2)
	}
}

func TestParseResponsePacketsSeparatesMultipleInstances(t *testing.T) {
	svcName := dnsmessage.MustNewName(ServiceType)
	inst1 := dnsmessage.MustNewName("gw1." + ServiceType)
	host1 := dnsmessage.MustNewName("gw1.local.")
	inst2 := dnsmessage.MustNewName("gw2." + ServiceType)
	host2 := dnsmessage.MustNewName("gw2.local.")

	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{Response: true, Authoritative: true})
	b.EnableCompression()
	if err := b.StartAnswers(); err != nil {
		t.Fatal(err)
	}
	for _, ptr := range []dnsmessage.Name{inst1, inst2} {
		if err := b.PTRResource(
			dnsmessage.ResourceHeader{Name: svcName, Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET, TTL: 120},
			dnsmessage.PTRResource{PTR: ptr},
		); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.SRVResource(
		dnsmessage.ResourceHeader{Name: inst1, Type: dnsmessage.TypeSRV, Class: dnsmessage.ClassINET, TTL: 120},
		dnsmessage.SRVResource{Port: 18790, Target: host1},
	); err != nil {
		t.Fatal(err)
	}
	if err := b.TXTResource(
		dnsmessage.ResourceHeader{Name: inst1, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET, TTL: 120},
		dnsmessage.TXTResource{TXT: []string{"v=1", "id=gw-alpha", "name=Alpha", "platform=macos"}},
	); err != nil {
		t.Fatal(err)
	}
	if err := b.SRVResource(
		dnsmessage.ResourceHeader{Name: inst2, Type: dnsmessage.TypeSRV, Class: dnsmessage.ClassINET, TTL: 120},
		dnsmessage.SRVResource{Port: 19999, Target: host2},
	); err != nil {
		t.Fatal(err)
	}
	if err := b.TXTResource(
		dnsmessage.ResourceHeader{Name: inst2, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET, TTL: 120},
		dnsmessage.TXTResource{TXT: []string{"v=1", "id=gw-beta", "name=Beta", "platform=linux"}},
	); err != nil {
		t.Fatal(err)
	}
	if err := b.AResource(
		dnsmessage.ResourceHeader{Name: host1, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 120},
		dnsmessage.AResource{A: [4]byte{192, 168, 1, 10}},
	); err != nil {
		t.Fatal(err)
	}
	if err := b.AResource(
		dnsmessage.ResourceHeader{Name: host2, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 120},
		dnsmessage.AResource{A: [4]byte{192, 168, 1, 20}},
	); err != nil {
		t.Fatal(err)
	}
	packet, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}

	got := parseResponsePackets(packet, nil)
	if len(got) != 2 {
		t.Fatalf("got %d gateways, want 2: %+v", len(got), got)
	}
	if got[0].GatewayID != "gw-alpha" || got[0].HostName != "Alpha" || got[0].Port != 18790 || len(got[0].Addresses) != 1 || got[0].Addresses[0] != "192.168.1.10" {
		t.Fatalf("first gateway corrupted: %+v", got[0])
	}
	if got[1].GatewayID != "gw-beta" || got[1].HostName != "Beta" || got[1].Port != 19999 || len(got[1].Addresses) != 1 || got[1].Addresses[0] != "192.168.1.20" {
		t.Fatalf("second gateway corrupted: %+v", got[1])
	}
}

func TestTruncateTXTEntryPreservesUTF8Boundary(t *testing.T) {
	// 3-byte UTF-8 runes: 85 * 3 = 255, plus prefix "name=" (5 bytes) so byte 255 lands mid-rune.
	raw := "name=" + strings.Repeat("中", 90)
	got := truncateTXTEntry(raw)
	if len(got) > 255 {
		t.Fatalf("truncated length %d > 255", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatalf("truncated TXT entry is invalid UTF-8: %q", got)
	}
	if !strings.HasPrefix(got, "name=中") {
		t.Fatalf("unexpected truncated prefix: %q", got)
	}
}
