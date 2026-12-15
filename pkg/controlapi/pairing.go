package controlapi

import (
	"crypto/rand"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
)

type pairingManager struct {
	limit    int
	mu       sync.Mutex
	tickets  map[string]time.Time
	attempts map[string][]time.Time
}

func (p *pairingManager) create(now time.Time) (string, time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tickets == nil {
		p.tickets = make(map[string]time.Time)
	}
	for code, expiry := range p.tickets {
		if !now.Before(expiry) {
			delete(p.tickets, code)
		}
	}
	if len(p.tickets) >= 64 {
		return "", time.Time{}
	}
	code, expiry := rand.Text(), now.Add(5*time.Minute)
	p.tickets[tokenHash(code)] = expiry
	return code, expiry
}

func (p *pairingManager) exchange(ip, code string, now time.Time, issue func() error) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.attempts == nil {
		p.attempts = make(map[string][]time.Time)
	}
	if len(p.attempts) >= 1024 {
		for address, attempts := range p.attempts {
			if len(attempts) == 0 || !attempts[len(attempts)-1].After(now.Add(-time.Minute)) {
				delete(p.attempts, address)
			}
		}
		if _, found := p.attempts[ip]; !found && len(p.attempts) >= 1024 {
			return http.StatusTooManyRequests, nil
		}
	}
	attempts := slices.DeleteFunc(p.attempts[ip], func(at time.Time) bool { return !at.After(now.Add(-time.Minute)) })
	limit := p.limit
	if limit <= 0 {
		limit = 10
	}
	if len(attempts) >= limit {
		return http.StatusTooManyRequests, nil
	}
	p.attempts[ip] = append(attempts, now)
	hash := tokenHash(strings.ToUpper(strings.TrimSpace(code)))
	if !now.Before(p.tickets[hash]) {
		return http.StatusUnauthorized, nil
	}
	if err := issue(); err != nil {
		return http.StatusInternalServerError, err
	}
	delete(p.tickets, hash)
	return http.StatusCreated, nil
}

func (s *server) pairingEndpoints() []string {
	var endpoints []string
	port := strconv.Itoa(s.options.Agent.GetConfig().Gateway.Port)
	add := func(host string) {
		endpoint := "http://" + net.JoinHostPort(host, port)
		if !slices.Contains(endpoints, endpoint) {
			endpoints = append(endpoints, endpoint)
		}
	}
	for _, host := range s.options.BindHosts {
		if ip := net.ParseIP(host); ip.IsUnspecified() {
			addrs, _ := net.InterfaceAddrs()
			for _, addr := range addrs {
				ip, _, _ := net.ParseCIDR(addr.String())
				if ip != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && ip.IsGlobalUnicast() {
					add(ip.String())
				}
			}
		} else {
			add(host)
		}
	}
	return endpoints
}

func (s *server) createTicket(w http.ResponseWriter, r *http.Request) {
	code, expires := s.pairing.create(time.Now())
	if code == "" {
		problem(w, http.StatusTooManyRequests, "too_many_tickets")
		return
	}
	respond(w, http.StatusCreated, protocol.PairingTicket{
		ID: rand.Text(), Code: code, ExpiresAt: expires,
		Endpoints: s.pairingEndpoints(), Fingerprint: s.id,
	})
}

func (s *server) exchangeTicket(w http.ResponseWriter, r *http.Request) {
	var req protocol.PairingRequest
	if !readJSON(w, r, &req) {
		return
	}
	req.DeviceName = strings.TrimSpace(req.DeviceName)
	if len(req.DeviceName) == 0 || len(req.DeviceName) > 128 || len(req.Code) > 128 ||
		!slices.Contains([]string{"macos", "windows", "ios", "android", "linux", "cli"}, req.Platform) {
		problem(w, http.StatusBadRequest, "invalid_device")
		return
	}
	var device protocol.Device
	var token string
	status, err := s.pairing.exchange(remoteIP(r), req.Code, time.Now(), func() error {
		var err error
		device, token, err = s.devices.issue(req.DeviceName, req.Platform)
		return err
	})
	if err != nil {
		problem(w, status, "credential_write_failed")
		return
	}
	if status == http.StatusTooManyRequests {
		problem(w, status, "pairing_rate_limited")
		return
	}
	if status != http.StatusCreated {
		problem(w, status, "invalid_or_expired_code")
		return
	}
	s.publish(events.KindControlDevicePaired, device)
	respond(w, status, protocol.PairingResult{DeviceID: device.ID, Token: token, GatewayInfo: s.info()})
}

func (s *server) revokeDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok, err := s.devices.revoke(id)
	if err != nil {
		problem(w, http.StatusInternalServerError, "credential_write_failed")
		return
	}
	if !ok {
		problem(w, http.StatusNotFound, "unknown_device")
		return
	}
	s.publish(events.KindControlDeviceRevoked, map[string]string{"device_id": id})
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) publish(kind events.Kind, payload any) {
	s.options.Agent.RuntimeEventBus().PublishNonBlocking(events.Event{
		Kind: kind, Source: events.Source{Component: "control"}, Severity: events.SeverityInfo, Payload: payload,
	})
}
