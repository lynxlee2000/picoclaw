package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (c *GatewayClient) AudioStatus(ctx context.Context) (protocol.AudioStatus, error) {
	return request[protocol.AudioStatus](c, ctx, http.MethodGet, protocol.AudioStatusRoute, nil, "")
}

func (c *GatewayClient) AudioModels(ctx context.Context) ([]protocol.AudioModelEntry, error) {
	return request[[]protocol.AudioModelEntry](c, ctx, http.MethodGet, protocol.AudioModelsRoute, nil, "")
}

func (c *GatewayClient) AudioAction(ctx context.Context, id, action string) (protocol.AudioModel, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return protocol.AudioModel{}, errors.New("invalid audio model")
	}
	method, route := http.MethodPost, protocol.AudioModelsRoute+"/"+url.PathEscape(id)
	switch action {
	case "download", "load", "unload", "cancel":
		route += "/" + action
	case "delete":
		method = http.MethodDelete
	default:
		return protocol.AudioModel{}, errors.New("invalid audio action")
	}
	return request[protocol.AudioModel](c, ctx, method, route, nil, "")
}

// Patch only fields edited here. In particular, preserve the configured
// cloud model, TTS, credentials and server-managed download source.
func (c *GatewayClient) UpdateAudioSettings(ctx context.Context, before, after protocol.AudioSettings, etag string) error {
	if before == after {
		return nil
	}
	_, err := c.Request(ctx, http.MethodPatch, "/v1/config", after.PatchFrom(before), nil, etag)
	return err
}
