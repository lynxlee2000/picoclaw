package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type GatewayClient struct {
	base  *url.URL
	token string
}

type APIError struct {
	Field      string
	References []protocol.ModelReference
	Status     int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	detail := e.Message
	if detail == "" {
		detail = e.Code
	}
	if detail == "" {
		detail = http.StatusText(e.Status)
	}
	return fmt.Sprintf("Gateway HTTP %d: %s", e.Status, detail)
}

func readAPIError(res *http.Response) error {
	var body struct {
		protocol.APIErrorBody
		Field      string                    `json:"field"`
		References []protocol.ModelReference `json:"references"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body)
	return &APIError{Status: res.StatusCode, Code: body.Error, Message: body.Message, Field: body.Field, References: body.References}
}

func authority(u *url.URL) string {
	port := u.Port()
	if port == "" && u.Scheme == "http" {
		port = "80"
	}
	if port == "" && u.Scheme == "https" {
		port = "443"
	}
	return strings.ToLower(u.Hostname()) + ":" + port
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && authority(a) == authority(b)
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 3 {
		return errors.New("too many Gateway redirects")
	}
	if req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return errors.New("invalid Gateway redirect")
	}
	if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http" {
		return errors.New("Gateway redirect would downgrade HTTPS to HTTP")
	}
	for _, prev := range via {
		if authority(prev.URL) != authority(req.URL) {
			req.Header.Del("Authorization")
			if req.Body != nil && req.Body != http.NoBody {
				return errors.New("Gateway redirect would send a request body to a different host")
			}
			break
		}
	}
	return nil
}

var maxControlResponseBytes int64 = 32 << 20

var httpClient = &http.Client{Timeout: 60 * time.Second, CheckRedirect: checkRedirect}

var mediaClient = &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if err := checkRedirect(req, via); err != nil {
		return err
	}
	if !sameOrigin(req.URL, via[0].URL) {
		return errors.New("Gateway media redirected outside its origin")
	}
	return nil
}}

func New(endpoint, token string) (*GatewayClient, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("enter a valid HTTP or HTTPS Gateway address")
	}
	return &GatewayClient{base: u, token: strings.TrimSpace(token)}, nil
}

func (c *GatewayClient) URL() string { return c.base.String() }

// WithEndpoint clones the client's credentials onto another candidate route URL.
func (c *GatewayClient) WithEndpoint(endpoint string) (*GatewayClient, error) {
	return New(endpoint, c.token)
}

func (c *GatewayClient) endpoint(route string) string {
	return strings.TrimRight(c.base.String(), "/") + route
}

func (c *GatewayClient) authorize(r *http.Request) {
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
}

func (c *GatewayClient) Request(ctx context.Context, method, route string, in, out any, etag string) (string, error) {
	var payload []byte
	if in != nil {
		var err error
		payload, err = json.Marshal(in)
		if err != nil {
			return "", err
		}
	}
	if !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") {
		return "", errors.New("invalid Gateway route")
	}
	r, err := http.NewRequestWithContext(ctx, method, c.endpoint(route), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	c.authorize(r)
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		r.Header.Set("If-Match", etag)
	}
	res, err := httpClient.Do(r)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.Header.Get("ETag"), readAPIError(res)
	}
	if out != nil && res.StatusCode != http.StatusNoContent {
		err = decodeBoundedJSON(res.Body, out, maxControlResponseBytes)
	}
	return res.Header.Get("ETag"), err
}

func decodeBoundedJSON(r io.Reader, out any, limit int64) error {
	lr := &io.LimitedReader{R: r, N: limit + 1}
	err := json.NewDecoder(lr).Decode(out)
	if lr.N == 0 {
		return errors.New("Gateway response exceeds the size limit")
	}
	return err
}

func (c *GatewayClient) dial(ctx context.Context, route string) (*websocket.Conn, error) {
	h := http.Header{}
	if c.token != "" {
		h.Set("Authorization", "Bearer "+c.token)
	}
	wsURL := "ws" + strings.TrimPrefix(c.endpoint(route), "http")
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 10 * time.Second
	var stop func() bool
	dialer.NetDialContext = func(dialCtx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(dialCtx, network, address)
		if err == nil {
			stop = context.AfterFunc(ctx, func() { _ = conn.Close() })
		}
		return conn, err
	}
	conn, res, err := dialer.DialContext(ctx, wsURL, h)
	if stop != nil {
		stop()
	}
	if res != nil {
		defer res.Body.Close()
		if err != nil && res.StatusCode >= 400 {
			err = readAPIError(res)
		}
	}
	return conn, err
}

func (c *GatewayClient) Media(ctx context.Context, route string) ([]byte, error) {
	u, err := url.Parse(route)
	if err != nil || u.Opaque != "" || u.User != nil || u.Fragment != "" ||
		(u.IsAbs() && !sameOrigin(c.base, u)) || (!u.IsAbs() && u.Host != "") {
		return nil, errors.New("invalid Gateway media URL")
	}
	limit := 64 << 20
	if upload, ok := strings.CutPrefix(u.Path, protocol.PicoUploadsRoute); ok {
		id, name, found := strings.Cut(upload, "/")
		if _, valid := protocol.PicoUploadPath(id, name); !found || !valid || u.RawQuery != "" || u.ForceQuery {
			return nil, errors.New("invalid Gateway upload URL")
		}
		limit = protocol.MaxStreamFrameBytes
	} else {
		id, ok := strings.CutPrefix(u.Path, "/pico/media/")
		if !ok || id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
			return nil, errors.New("invalid Gateway media ID")
		}
	}
	target := u.String()
	if !u.IsAbs() {
		target = c.endpoint(u.RequestURI())
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	c.authorize(r)
	res, err := mediaClient.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, readAPIError(res)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err == nil && len(data) > limit {
		return nil, errors.New("Gateway media exceeds the size limit")
	}
	return data, err
}

func request[T any](c *GatewayClient, ctx context.Context, method, route string, in any, etag string) (T, error) {
	var out T
	_, err := c.Request(ctx, method, route, in, &out, etag)
	return out, err
}

func (c *GatewayClient) action(ctx context.Context, method, route string, in any) error {
	_, err := c.Request(ctx, method, route, in, nil, "")
	return err
}

func withQuery(route string, query url.Values) string {
	if len(query) > 0 {
		return route + "?" + query.Encode()
	}
	return route
}

func limitQuery(limit int) url.Values {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return q
}

func (c *GatewayClient) Info(ctx context.Context) (protocol.GatewayInfo, error) {
	return request[protocol.GatewayInfo](c, ctx, http.MethodGet, "/v1/info", nil, "")
}

func (c *GatewayClient) Me(ctx context.Context) (protocol.Device, error) {
	return request[protocol.Device](c, ctx, http.MethodGet, "/v1/auth/me", nil, "")
}

func (c *GatewayClient) Pair(ctx context.Context, req protocol.PairingRequest) (protocol.PairingResult, error) {
	return request[protocol.PairingResult](c, ctx, http.MethodPost, "/v1/pairing/exchange", req, "")
}

func (c *GatewayClient) CreatePairingTicket(ctx context.Context) (protocol.PairingTicket, error) {
	return request[protocol.PairingTicket](c, ctx, http.MethodPost, "/v1/pairing/tickets", nil, "")
}

func (c *GatewayClient) ListDevices(ctx context.Context) ([]protocol.Device, error) {
	return request[[]protocol.Device](c, ctx, http.MethodGet, "/v1/auth/devices", nil, "")
}

func (c *GatewayClient) RevokeDevice(ctx context.Context, id string) error {
	return c.action(ctx, http.MethodDelete, "/v1/auth/devices/"+url.PathEscape(id), nil)
}

func (c *GatewayClient) RegisterPushToken(ctx context.Context, id, provider, token string) error {
	return c.action(ctx, http.MethodPost, "/v1/auth/devices/"+url.PathEscape(id)+"/push-token", map[string]string{"provider": provider, "token": token})
}

func sessionRoute(key string) string { return "/v1/sessions/" + url.PathEscape(key) }

func (c *GatewayClient) ListSessions(ctx context.Context, limit int) ([]protocol.SessionSummary, error) {
	return request[[]protocol.SessionSummary](c, ctx, http.MethodGet, withQuery("/v1/sessions", limitQuery(limit)), nil, "")
}

// PicoSession resolves a chat ID to the Gateway's storage key without creating
// a conversation. Validate the response identity before attaching a socket.
func (c *GatewayClient) PicoSession(ctx context.Context, chatID string) (protocol.SessionSummary, error) {
	q := url.Values{protocol.ChatIDQuery: {chatID}}
	items, err := request[[]protocol.SessionSummary](c, ctx, http.MethodGet, withQuery("/v1/sessions", q), nil, "")
	if err != nil {
		return protocol.SessionSummary{}, err
	}
	for _, item := range items {
		if item.IsPico() && strings.TrimPrefix(item.ChatID, "pico:") == chatID && item.Key != "" {
			item.ChatID = chatID
			return item, nil
		}
	}
	return protocol.SessionSummary{Channel: "pico", ChatID: chatID}, nil
}

func (c *GatewayClient) SearchSessions(ctx context.Context, query string, limit int) ([]protocol.SessionSummary, error) {
	q := limitQuery(limit)
	q.Set("q", query)
	return request[[]protocol.SessionSummary](c, ctx, http.MethodGet, withQuery("/v1/sessions/search", q), nil, "")
}

func (c *GatewayClient) GetSession(ctx context.Context, key string, limit int, before *int) (protocol.SessionDetail, error) {
	q := limitQuery(limit)
	q.Set("include_thoughts", "1")
	q.Set("include_tools", "1")
	q.Set("include_usage", "1")
	if before != nil {
		q.Set("before", strconv.Itoa(*before))
	}
	return request[protocol.SessionDetail](c, ctx, http.MethodGet, withQuery(sessionRoute(key), q), nil, "")
}

func (c *GatewayClient) GetSessionUsage(ctx context.Context, key string) (protocol.SessionUsage, error) {
	return request[protocol.SessionUsage](c, ctx, http.MethodGet, sessionRoute(key)+"/usage", nil, "")
}

func (c *GatewayClient) ForkSession(ctx context.Context, key string, atIndex *int, title string) (protocol.SessionSummary, error) {
	input := struct {
		AtIndex *int   `json:"at_index,omitempty"`
		Title   string `json:"title,omitempty"`
	}{AtIndex: atIndex, Title: title}
	return request[protocol.SessionSummary](c, ctx, http.MethodPost, sessionRoute(key)+"/fork", input, "")
}

func (c *GatewayClient) StopTurn(ctx context.Context, session protocol.SessionSummary, turnID string) error {
	route, query := protocol.StopChatRoute, url.Values{}
	if session.Key != "" {
		route = sessionRoute(session.Key) + "/stop"
	} else {
		query.Set(protocol.ChatIDQuery, session.ChatID)
	}
	if turnID == "" {
		return errors.New("missing active turn ID")
	}
	query.Set(protocol.TurnIDQuery, turnID)
	return c.action(ctx, http.MethodPost, withQuery(route, query), nil)
}

func (c *GatewayClient) DeleteSession(ctx context.Context, key string) error {
	return c.action(ctx, http.MethodDelete, sessionRoute(key), nil)
}

func (c *GatewayClient) ListFeed(ctx context.Context, limit int, before string) ([]protocol.ControlEvent, error) {
	q := limitQuery(limit)
	if before != "" {
		q.Set("before", before)
	}
	return request[[]protocol.ControlEvent](c, ctx, http.MethodGet, withQuery("/v1/feed", q), nil, "")
}

func (c *GatewayClient) ListApprovals(ctx context.Context) ([]protocol.Approval, error) {
	return request[[]protocol.Approval](c, ctx, http.MethodGet, "/v1/approvals", nil, "")
}

func (c *GatewayClient) ResolveApproval(ctx context.Context, token string, approve bool) error {
	return c.action(ctx, http.MethodPost, "/v1/approvals/"+url.PathEscape(token)+"/resolve", map[string]bool{"approve": approve})
}

func (c *GatewayClient) ListCommands(ctx context.Context) ([]protocol.SlashCommand, error) {
	return request[[]protocol.SlashCommand](c, ctx, http.MethodGet, "/v1/commands", nil, "")
}

// Transcribe pins the provider selected before capture, including on retries.
func (c *GatewayClient) Transcribe(ctx context.Context, wav []byte, provider, selection string) (string, error) {
	if provider != "local" && provider != "cloud" {
		return "", errors.New("invalid dictation provider")
	}
	ctx, cancel := context.WithTimeout(ctx, 160*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(protocol.TranscriptionRoute), bytes.NewReader(wav))
	if err != nil {
		return "", err
	}
	c.authorize(req)
	req.Header.Set("Content-Type", "audio/wav")
	req.Header.Set(protocol.AudioProviderHeader, provider)
	req.Header.Set(protocol.AudioSelectionHeader, selection)
	transport := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := transport.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", readAPIError(res)
	}
	var result struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result); err != nil {
		return "", err
	}
	text := strings.TrimSpace(result.Text)
	if text == "" {
		return "", errors.New("empty transcription")
	}
	return text, nil
}
