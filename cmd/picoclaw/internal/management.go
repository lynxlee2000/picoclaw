package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Management uses the same versioned requests as the native client. A
// command keeps one revision from selection through commit.
type Management struct {
	handler *controlapi.Management
	ETag    string
}
type managementReply struct {
	bytes.Buffer
	header http.Header
	status int
}

func (r *managementReply) Header() http.Header    { return r.header }
func (r *managementReply) WriteHeader(status int) { r.status = status }

func OpenManagement(ctx context.Context, path string) (*Management, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m := &Management{handler: controlapi.NewManagement(path, controlapi.LocalTarget(GetPicoclawHome()))}
	var env protocol.ConfigEnvelope
	if _, err := m.Do(ctx, "GET", "config", nil, &env); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

func (m *Management) Close() {
	if m != nil && m.handler != nil {
		m.handler.Close()
	}
}

func (m *Management) Do(ctx context.Context, method, route string, body, out any) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var reqBody io.Reader = http.NoBody
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return "", err
		}
		reqBody = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost/v1/"+route, reqBody)
	if err != nil {
		return "", err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != "GET" {
		req.Header.Set("If-Match", m.ETag)
	}
	res := &managementReply{header: http.Header{}, status: 200}
	m.handler.ServeHTTP(res, req)
	if res.status >= 300 {
		return "", formatManagementError(res.status, res.Bytes())
	}
	if tag := res.header.Get("ETag"); tag != "" {
		m.ETag = tag
	}
	if out != nil && res.Len() != 0 {
		if err := json.Unmarshal(res.Bytes(), out); err != nil {
			return "", err
		}
	}
	if res.status == http.StatusAccepted {
		var env protocol.ConfigEnvelope
		if err = json.Unmarshal(res.Bytes(), &env); err != nil || env.Operation == nil {
			return "", errors.New("missing application result")
		}
		timeout, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		op := env.Operation
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for op.Status == "applying" || op.Status == "restoring" {
			select {
			case <-timeout.Done():
				return "", timeout.Err()
			case <-ticker.C:
			}
			if _, err = m.Do(timeout, "GET", "config/operations/"+url.PathEscape(op.ID), nil, op); err != nil {
				return "", err
			}
		}
		if op.Status != "applied" {
			return "", errors.New("configuration could not be applied: " + op.Status)
		}
	}
	return res.header.Get("X-PicoClaw-Resource-ID"), nil
}

func formatManagementError(status int, raw []byte) error {
	var issue struct {
		Error      string                  `json:"error"`
		Field      string                  `json:"field"`
		Message    string                  `json:"message"`
		References []config.ModelReference `json:"references"`
	}
	_ = json.Unmarshal(raw, &issue)
	parts := make([]string, 0, 4)
	if issue.Error != "" {
		parts = append(parts, issue.Error)
	}
	if issue.Field != "" {
		parts = append(parts, issue.Field)
	}
	if issue.Message != "" {
		parts = append(parts, issue.Message)
	}
	if len(issue.References) > 0 {
		refs := make([]string, 0, len(issue.References))
		for _, ref := range issue.References {
			label := ref.Path
			if ref.Purpose != "" {
				label += " (" + ref.Purpose + ")"
			}
			refs = append(refs, label)
		}
		parts = append(parts, "references: "+strings.Join(refs, ", "))
	}
	detail := strings.TrimSpace(strings.Join(parts, ": "))
	if detail == "" {
		detail = strings.TrimSpace(string(raw))
	}
	return fmt.Errorf("settings request failed (%d): %s", status, detail)
}
