package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
)

// UpstreamModelEntry is a single item from an OpenAI-compatible /models endpoint,
// supporting both the {"data":[...]} envelope and bare-array response shapes.
type UpstreamModelEntry struct {
	config.Modalities
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	OwnedBy     string `json:"owned_by"`
}

// ListUpstreamModels GETs fetchURL using client (nil = http.DefaultClient), adding
// headers, and decodes both the {"data":[...]} envelope and bare-array shapes used
// by OpenAI-compatible servers. Auth and timeout are the caller's responsibility:
// set them via headers and client respectively.
func ListUpstreamModels(
	ctx context.Context,
	fetchURL string,
	client *http.Client,
	headers http.Header,
) ([]UpstreamModelEntry, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	for k, vs := range headers {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		if readErr != nil {
			return nil, fmt.Errorf("read error response: %w", readErr)
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	const maxResponse = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("model listing exceeds %d bytes", maxResponse)
	}

	// {"data": [...]} envelope. Distinguish "envelope shape with empty list"
	// from "object without a data key" via Data being non-nil after unmarshal:
	// json.Unmarshal sets Data to []UpstreamModelEntry{} for `{"data":[]}` but leaves
	// it as nil when "data" is absent or null.
	var envelope struct {
		Data          []UpstreamModelEntry `json:"data"`
		HasMore       bool                 `json:"has_more"`
		Next          string               `json:"next"`
		NextPageToken string               `json:"next_page_token"`
		NextPage      string               `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil && envelope.Data != nil {
		if envelope.HasMore || envelope.Next != "" || envelope.NextPageToken != "" || envelope.NextPage != "" {
			// Never mark previous models missing on an incomplete response.
			return nil, fmt.Errorf("incomplete model listing")
		}
		return envelope.Data, nil
	}

	// Bare-array shape, including [].
	var arr []UpstreamModelEntry
	if err := json.Unmarshal(body, &arr); err == nil && arr != nil {
		return arr, nil
	}

	return nil, fmt.Errorf("decode response: unrecognized shape")
}

// UnmarshalJSON accepts both OpenAI-style modality fields and the nested
// architecture shape. Keep explicit false values from boolean capabilities.
func (m *UpstreamModelEntry) UnmarshalJSON(b []byte) error {
	type entry UpstreamModelEntry
	var raw struct {
		*entry
		Architecture config.Modalities `json:"architecture"`
		Modalities   struct {
			Input  []string `json:"input"`
			Output []string `json:"output"`
		} `json:"modalities"`
		Capabilities json.RawMessage `json:"capabilities"`
	}
	raw.entry = (*entry)(m)
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	// Preserve independently authoritative negative statements in nested
	// metadata even when another provider field reports a positive value.
	nested := raw.Architecture.Evidence().Merge(config.Modalities{Input: raw.Modalities.Input, Output: raw.Modalities.Output, InputComplete: m.InputComplete, OutputComplete: m.OutputComplete}.Evidence())
	if len(m.Input) == 0 {
		m.Input = raw.Architecture.Input
		if m.InputComplete == nil {
			m.InputComplete = raw.Architecture.InputComplete
		}
	}
	if len(m.Output) == 0 {
		m.Output = raw.Architecture.Output
		if m.OutputComplete == nil {
			m.OutputComplete = raw.Architecture.OutputComplete
		}
	}
	if len(m.Input) == 0 {
		m.Input = raw.Modalities.Input
	}
	if len(m.Output) == 0 {
		m.Output = raw.Modalities.Output
	}
	var flags map[string]json.RawMessage
	caps := make(map[string]bool)
	if json.Unmarshal(raw.Capabilities, &flags) == nil {
		for k, v := range flags {
			if string(v) == "true" || string(v) == "false" {
				caps[strings.ToLower(k)] = string(v) == "true"
			}
		}
	} else {
		var names []string
		if json.Unmarshal(raw.Capabilities, &names) == nil {
			for _, s := range names {
				caps[strings.ToLower(s)] = true
			}
		}
	}
	if len(caps) > 0 || len(nested) > 0 {
		m.Capabilities = nested.Merge(caps)
	}
	return nil
}
