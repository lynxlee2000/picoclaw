package controlapi

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/channels/wecom"
	"github.com/sipeed/picoclaw/pkg/channels/weixin"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/fileutil"
)

const weixinQRHost = "https://ilinkai.weixin.qq.com/"

var qrHTTP = &http.Client{Timeout: wecom.QRHTTPTimeout}

func (s *server) mountChannelQR(mux *http.ServeMux) {
	for _, channel := range []string{config.ChannelWeixin, config.ChannelWeCom} {
		path := "/v1/channels/" + channel + "/flows"
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) { s.startChannelFlow(w, r, channel) })
		mux.HandleFunc(
			"GET "+path+"/{id}",
			func(w http.ResponseWriter, r *http.Request) { s.pollChannelFlow(w, r, channel) },
		)
	}
}

func (s *server) startChannelFlow(w http.ResponseWriter, r *http.Request, channel string) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	flow := &externalFlow{
		FlowID: rand.Text(), Provider: channel, Method: "qr", Status: "wait",
		ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	var qrURL string
	if channel == config.ChannelWeixin {
		api, err := weixin.NewApiClient(weixinQRHost, "", "")
		if err != nil {
			problem(w, http.StatusBadGateway, "qr_client_unavailable")
			return
		}
		qr, err := api.GetQRCode(ctx, "3")
		if err != nil {
			problem(w, http.StatusBadGateway, "qr_unavailable")
			return
		}
		qrURL, flow.remoteID = qr.QrcodeImgContent, qr.Qrcode
	} else {
		qr, err := wecom.FetchQRCode(ctx, qrHTTP, wecom.QRGenerateEndpoint, wecom.QRSourceID, wecom.PlatformCode())
		if err != nil {
			problem(w, http.StatusBadGateway, "qr_unavailable")
			return
		}
		qrURL, flow.remoteID = qr.AuthURL, qr.SCode
	}
	data, err := fileutil.QRCodeDataURI(qrURL)
	if err != nil || flow.remoteID == "" || qrURL == "" {
		problem(w, http.StatusBadGateway, "invalid_qr")
		return
	}
	flow.QRDataURI = data
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if !s.flows.add(flow) {
		problem(w, http.StatusTooManyRequests, "too_many_login_flows")
		return
	}
	respond(w, http.StatusCreated, flow)
}

func (s *server) pollChannelFlow(w http.ResponseWriter, r *http.Request, channel string) {
	flow := s.flows.find(r.PathValue("id"))
	if flow == nil || flow.Method != "qr" || flow.Provider != channel {
		problem(w, http.StatusNotFound, "flow_not_found")
		return
	}
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if flow.Status == "wait" || flow.Status == "scanned" {
		if time.Now().After(flow.ExpiresAt) {
			flow.Status = "expired"
		} else if !time.Now().Before(flow.nextPoll) {
			flow.nextPoll = time.Now().Add(2 * time.Second)
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			s.pollChannelCredentials(ctx, flow)
			cancel()
		}
	}
	if flow.Status != "wait" && flow.Status != "scanned" {
		flow.QRDataURI, flow.remoteID = "", ""
	}
	respond(w, http.StatusOK, flow)
}

func (s *server) pollChannelCredentials(ctx context.Context, flow *externalFlow) {
	var status, account, token string
	if flow.Provider == config.ChannelWeixin {
		api, err := weixin.NewApiClient(weixinQRHost, "", "")
		if err != nil {
			return
		}
		response, err := api.GetQRCodeStatus(ctx, flow.remoteID)
		if err != nil {
			return
		}
		status, account, token = response.Status, response.IlinkBotID, response.BotToken
	} else {
		response, err := wecom.QueryQRCodeStatus(ctx, qrHTTP, wecom.QRQueryEndpoint, flow.remoteID)
		if err != nil {
			return
		}
		status, account, token = response.Data.Status, response.Data.BotInfo.BotID, response.Data.BotInfo.Secret
	}
	switch strings.ToLower(status) {
	case "scanned", "scaned":
		flow.Status = "scanned"
	case "expired":
		flow.Status = "expired"
	case "confirmed", "success":
		if token == "" || (flow.Provider == config.ChannelWeCom && account == "") {
			flow.Status = "error"
			return
		}
		if err := s.bindChannel(flow.Provider, account, token); err != nil {
			flow.Status = "error"
			return
		}
		flow.Status = "confirmed"
	}
}

func (s *server) bindChannel(name, account, token string) error {
	c := &s.config
	c.mu.Lock()
	defer c.mu.Unlock()
	data, security, err := c.snapshot()
	if err != nil {
		return err
	}
	cfg, err := config.ParseControlConfigSnapshot(data, security)
	if err != nil {
		return err
	}
	channel := cfg.Channels.Get(name)
	if channel == nil {
		channel = &config.Channel{Type: name}
		channel.SetName(name)
		cfg.Channels[name] = channel
	}
	settings, err := channel.GetDecoded()
	if err != nil {
		return err
	}
	switch options := settings.(type) {
	case *config.WeixinSettings:
		options.Token, options.AccountID = *config.NewSecureString(token), account
	case *config.WeComSettings:
		options.BotID, options.Secret = account, *config.NewSecureString(token)
		if options.WebSocketURL == "" {
			options.WebSocketURL = wecom.DefaultWebSocketURL
		}
	default:
		return errors.New("invalid channel type")
	}
	channel.Enabled = true
	if err := config.SaveConfig(c.path, cfg); err != nil {
		return err
	}
	_ = s.queueReload()
	s.publish(events.KindControlConfigUpdated, map[string]string{"channel": name})
	return nil
}
