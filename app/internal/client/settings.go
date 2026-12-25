package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// SettingsSnapshot keeps only display information. Never retain the raw config,
// account credentials, channel tokens, MCP environment variables or headers.
type SettingsSnapshot struct {
	Admin, CanRead, SecureStorage bool
	ETag                          string
	Accounts                      []protocol.AccountView
	Models                        []protocol.ModelView
	Protocols                     []ProtocolChoice
	Global                        protocol.ModelParams
	Default, Vision, Image        string
	Chain                         []string
	Generate                      bool
	Audio                         protocol.AudioStatus
	MCP                           MCPStatus
	Tools                         []BuiltinTool
	ToolSecurity                  ToolSecurityConfig
	Exec                          ExecSettings
	WebSearch                     WebSearchConfig
	Skills                        []Skill
	FindSkills, InstallSkills     bool
}

type BuiltinTool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Category     string         `json:"category"`
	ConfigKey    string         `json:"config_key"`
	Status       string         `json:"status"`
	ReasonCode   string         `json:"reason_code,omitempty"`
	ReadOnly     bool           `json:"read_only,omitempty"`
	WriteEnabled *bool          `json:"write_enabled,omitempty"`
	Parameters   []MCPParameter `json:"parameters,omitempty"`
}

type ToolSecurityConfig struct {
	FilterSensitiveData bool     `json:"filter_sensitive_data"`
	FilterMinLength     int      `json:"filter_min_length"`
	AllowReadPaths      []string `json:"allow_read_paths"`
	AllowWritePaths     []string `json:"allow_write_paths"`
}

type ExecSettings struct {
	Enabled                bool   `json:"enabled"`
	EnableDenyPatterns     bool   `json:"enable_deny_patterns"`
	DefaultDenyEnabled     *bool  `json:"default_deny_enabled,omitempty"`
	RiskClassifierEnabled  *bool  `json:"risk_classifier_enabled,omitempty"`
	TimeoutSeconds         int    `json:"timeout_seconds"`
	MaxOutputChars         int    `json:"max_output_chars"`
	RiskThreshold          string `json:"risk_threshold,omitempty"`
	UnknownCommandPolicy   string `json:"unknown_command_policy,omitempty"`
	ApprovalTimeoutSeconds int    `json:"approval_timeout_seconds,omitempty"`
}

func (e ExecSettings) EffectiveDefaultDeny() bool {
	if e.DefaultDenyEnabled != nil {
		return *e.DefaultDenyEnabled
	}
	return e.EnableDenyPatterns
}

func (e ExecSettings) EffectiveRiskClassifier() bool {
	if e.RiskClassifierEnabled != nil {
		return *e.RiskClassifierEnabled
	}
	return e.EnableDenyPatterns
}

type WebSearchProviderOption struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Configured   bool   `json:"configured"`
	Current      bool   `json:"current"`
	RequiresAuth bool   `json:"requires_auth"`
}

type WebSearchConfig struct {
	Provider         string                                        `json:"provider"`
	CurrentService   string                                        `json:"current_service"`
	MultiConcurrency int                                           `json:"multi_concurrency"`
	PreferNative     bool                                          `json:"prefer_native"`
	Proxy            string                                        `json:"proxy,omitempty"`
	Providers        []WebSearchProviderOption                     `json:"providers"`
	Settings         map[string]protocol.WebSearchProviderSettings `json:"settings"`
}

type CommandAssessment struct {
	Active     bool `json:"active"`
	Assessment struct {
		Unknown bool   `json:"Unknown"`
		Reject  bool   `json:"Reject"`
		Denied  bool   `json:"Denied"`
		Reason  string `json:"Reason"`
	} `json:"assessment"`
}
type ProtocolChoice struct {
	ID            string `json:"id"`
	Name          string `json:"display_name"`
	Base          string `json:"default_api_base"`
	SupportsFetch bool   `json:"supports_fetch,omitempty"`
}
type MCPStatus struct {
	Enabled   bool        `json:"enabled"`
	Discovery bool        `json:"discovery"`
	Servers   []MCPServer `json:"servers"`
}
type MCPServer struct {
	OAuth      *protocol.MCPOAuthConfig `json:"oauth"`
	OAuthSaved bool                     `json:"oauth_saved"`
	Name       string                   `json:"name"`
	Transport  string                   `json:"transport"`
	Command    string                   `json:"launch_command"`
	URL        string                   `json:"url"`
	Args       []string                 `json:"args"`
	Status     string                   `json:"status"`
	Error      string                   `json:"error"`
	Enabled    bool                     `json:"configured_enabled"`
	Lazy       bool                     `json:"lazy"`
	Deferred   *bool                    `json:"deferred_override"`
	Tools      []MCPTool                `json:"tools"`
}

// The control API returns a redacted parameter list, not a raw MCP schema.
type MCPTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  []MCPParameter `json:"parameters"`
}

type MCPParameter struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Description string `json:"description"`
}

type OAuthFlow struct {
	ID        string `json:"flow_id"`
	Status    string `json:"status"`
	AuthURL   string `json:"auth_url"`
	VerifyURL string `json:"verify_url"`
	UserCode  string `json:"user_code"`
	Interval  int    `json:"interval"`
}
type SkillMatch struct {
	URL         string `json:"url,omitempty"`
	Downloads   int64  `json:"downloads,omitempty"`
	UpdatedAt   int64  `json:"updated_at,omitempty"`
	Owner       string `json:"owner"`
	Version     string `json:"version"`
	Name        string `json:"display_name"`
	Description string `json:"summary"`
	Registry    string `json:"registry_name"`
	Slug        string `json:"slug"`
}

func (c *GatewayClient) Settings(ctx context.Context, section string) (SettingsSnapshot, error) {
	var s SettingsSnapshot
	me, err := c.Me(ctx)
	if err != nil {
		return s, err
	}
	s.Admin = slices.Contains(me.Scopes, "*") || slices.Contains(me.Scopes, "admin")
	s.CanRead = s.Admin || slices.Contains(me.Scopes, "read")
	if !s.CanRead {
		if section == "voice" {
			s.Audio, err = c.AudioStatus(ctx)
			return s, err
		}
		return s, &APIError{Code: "unauthorized", Status: 403}
	}
	// Scope is checked first. The remaining reads are independent, but all
	// versioned responses must agree before the UI receives the snapshot.
	var envelope protocol.ConfigEnvelope
	var info struct {
		Protocols []ProtocolChoice `json:"protocols"`
		Secure    bool             `json:"secure_storage"`
	}
	var toolCatalog struct {
		Tools []BuiltinTool `json:"tools"`
	}
	type resource struct {
		path string
		out  any
		tag  string
	}
	var reads []resource
	add := func(path string, out any) { reads = append(reads, resource{path: path, out: out}) }
	add("/v1/config", &envelope)
	switch section {
	case "accounts", "models":
		add("/v1/models", &s.Models)
		add("/v1/providers", &s.Accounts)
		add("/v1/model-protocols", &info)
	case "voice":
		add("/v1/models/eligible?purpose="+protocol.PurposeASR, &s.Models)
		add("/v1/providers", &s.Accounts)
		add(protocol.AudioStatusRoute, &s.Audio)
	case "tools":
		add("/v1/tools/catalog", &toolCatalog)
		add("/v1/tools/web-search", &s.WebSearch)
		add("/v1/mcp/status", &s.MCP)
	case "mcp":
		add("/v1/mcp/status", &s.MCP)
	case "skills":
		add("/v1/skills", &s.Skills)
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var group sync.WaitGroup
	for i := range reads {
		group.Go(func() {
			read := &reads[i]
			tag, err := c.Request(ctx, http.MethodGet, read.path, nil, read.out, "")
			if err != nil {
				cancel(err)
				return
			}
			read.tag = tag
		})
	}
	group.Wait()
	if err := context.Cause(ctx); err != nil {
		return SettingsSnapshot{}, err
	}
	s.ETag = reads[0].tag
	if s.ETag == "" {
		return SettingsSnapshot{}, errors.New("missing config revision")
	}
	for _, read := range reads[1:] {
		if read.tag != "" && read.tag != s.ETag {
			return SettingsSnapshot{}, &APIError{Status: 412, Code: "config_changed"}
		}
	}
	s.SecureStorage, s.Protocols = info.Secure, info.Protocols
	type toggle struct {
		Enabled bool `json:"enabled"`
	}
	var doc struct {
		Registry *struct {
			Global protocol.ModelParams `json:"global_params"`
		} `json:"model_registry"`
		Agents struct {
			Defaults struct {
				Default   string   `json:"model_name"`
				Chain     []string `json:"model_fallbacks"`
				Auxiliary struct {
					Vision string `json:"vision"`
				} `json:"auxiliary"`
			} `json:"defaults"`
		} `json:"agents"`
		Tools struct {
			AllowReadPaths      []string     `json:"allow_read_paths"`
			AllowWritePaths     []string     `json:"allow_write_paths"`
			FilterSensitiveData bool         `json:"filter_sensitive_data"`
			FilterMinLength     int          `json:"filter_min_length"`
			Exec                ExecSettings `json:"exec"`
			Image               struct {
				Enabled bool   `json:"enabled"`
				ID      string `json:"model_name"`
			} `json:"image_generate"`
			Find    toggle `json:"find_skills"`
			Install toggle `json:"install_skill"`
			MCP     struct {
				Discovery toggle `json:"discovery"`
			} `json:"mcp"`
		} `json:"tools"`
	}
	if err = json.Unmarshal(envelope.Config, &doc); err != nil {
		return SettingsSnapshot{}, err
	}
	if doc.Registry == nil {
		return SettingsSnapshot{}, &APIError{Code: "registry_required", Status: 409}
	}
	s.Global = doc.Registry.Global
	s.Default, s.Chain, s.Vision = doc.Agents.Defaults.Default, doc.Agents.Defaults.Chain, doc.Agents.Defaults.Auxiliary.Vision
	s.Image, s.Generate = doc.Tools.Image.ID, doc.Tools.Image.Enabled
	s.FindSkills, s.InstallSkills = doc.Tools.Find.Enabled, doc.Tools.Install.Enabled
	s.MCP.Discovery = doc.Tools.MCP.Discovery.Enabled
	s.Tools = toolCatalog.Tools
	s.ToolSecurity = ToolSecurityConfig{
		FilterSensitiveData: doc.Tools.FilterSensitiveData,
		FilterMinLength:     doc.Tools.FilterMinLength,
		AllowReadPaths:      doc.Tools.AllowReadPaths,
		AllowWritePaths:     doc.Tools.AllowWritePaths,
	}
	s.Exec = doc.Tools.Exec
	return s, nil
}

func (c *GatewayClient) TestCommandPattern(ctx context.Context, command string) (CommandAssessment, error) {
	var out CommandAssessment
	_, err := c.Request(ctx, http.MethodPost, "/v1/config/test-command-patterns", map[string]string{"command": command}, &out, "")
	return out, err
}

func (c *GatewayClient) ApplySettings(ctx context.Context, method, route string, body any, etag string) error {
	var response protocol.ConfigEnvelope
	_, err := c.Request(ctx, method, "/v1/"+route, body, &response, etag)
	if err != nil || response.Operation == nil {
		return err
	}
	op := *response.Operation
	ticker := time.NewTicker(180 * time.Millisecond)
	defer ticker.Stop()
	for op.Status == "applying" || op.Status == "restoring" {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		if _, err = c.Request(ctx, http.MethodGet, "/v1/config/operations/"+url.PathEscape(op.ID), nil, &op, ""); err != nil {
			return err
		}
	}
	if op.Status != "applied" {
		return &APIError{Status: 409, Code: op.Status}
	}
	return nil
}

func (c *GatewayClient) ImportSkill(ctx context.Context, name, filename string, content []byte, etag string) error {
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	if err := form.WriteField("name", name); err != nil {
		return err
	}
	field, err := form.CreateFormFile("file", filename)
	if err != nil {
		return err
	}
	if _, err = field.Write(content); err != nil {
		return err
	}
	if err = form.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("/v1/skills/import"), &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("If-Match", etag)
	c.authorize(req)
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 201 {
		return readAPIError(res)
	}
	return nil
}
