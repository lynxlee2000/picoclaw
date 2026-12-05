package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Resource types mirror the control API without importing gateway packages.
type Model struct {
	ModelName           string                `json:"model_name"`
	Model               string                `json:"model"`
	Provider            string                `json:"provider,omitempty"`
	APIBase             string                `json:"api_base,omitempty"`
	APIKey              string                `json:"api_key,omitempty"`
	APIKeys             []string              `json:"api_keys,omitempty"`
	Proxy               string                `json:"proxy,omitempty"`
	Fallbacks           []string              `json:"fallbacks,omitempty"`
	AuthMethod          string                `json:"auth_method,omitempty"`
	ConnectMode         string                `json:"connect_mode,omitempty"`
	Workspace           string                `json:"workspace,omitempty"`
	RPM                 int                   `json:"rpm,omitempty"`
	MaxTokensField      string                `json:"max_tokens_field,omitempty"`
	RequestTimeout      int                   `json:"request_timeout,omitempty"`
	ProviderSort        string                `json:"provider_sort,omitempty"`
	ThinkingLevel       string                `json:"thinking_level,omitempty"`
	ToolSchemaTransform string                `json:"tool_schema_transform,omitempty"`
	Streaming           *ModelStreamingConfig `json:"streaming,omitempty"`
	ExtraBody           map[string]any        `json:"extra_body,omitempty"`
	CustomHeaders       map[string]string     `json:"custom_headers,omitempty"`
	MaxTokens           int                   `json:"max_tokens,omitempty"`
	Temperature         *float64              `json:"temperature,omitempty"`
	ContextWindow       int                   `json:"context_window,omitempty"`
	Enabled             *bool                 `json:"enabled,omitempty"`
	UserAgent           string                `json:"user_agent,omitempty"`
	SessionHeader       string                `json:"session_header,omitempty"`
}

type ModelStreamingConfig struct {
	Enabled bool `json:"enabled"`
}

func (m *Model) UnmarshalJSON(data []byte) error {
	type wireModel Model
	var wire struct {
		*wireModel
		APIKeys json.RawMessage `json:"api_keys"`
	}
	var decoded wireModel
	wire.wireModel = &decoded
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	// Control API model lists redact configured credentials with a sentinel.
	if len(wire.APIKeys) != 0 && string(wire.APIKeys) != `"[NOT_HERE]"` {
		if err := json.Unmarshal(wire.APIKeys, &decoded.APIKeys); err != nil {
			return err
		}
	}
	*m = Model(decoded)
	return nil
}

type DefaultChain struct {
	DefaultModel  string   `json:"default_model"`
	FallbackChain []string `json:"fallback_chain"`
}

type CronSchedule struct {
	Kind    string `json:"kind"`
	AtMS    *int64 `json:"atMs,omitempty"`
	EveryMS *int64 `json:"everyMs,omitempty"`
	Expr    string `json:"expr,omitempty"`
	TZ      string `json:"tz,omitempty"`
}

type CronPayload struct {
	Message string `json:"message"`
	Command string `json:"command,omitempty"`
	Channel string `json:"channel,omitempty"`
	To      string `json:"to,omitempty"`
}

type CronRun struct {
	RunAtMS    int64  `json:"runAtMs"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"durationMs"`
}

type CronState struct {
	NextRunAtMS *int64    `json:"nextRunAtMs,omitempty"`
	LastRunAtMS *int64    `json:"lastRunAtMs,omitempty"`
	LastStatus  string    `json:"lastStatus,omitempty"`
	LastError   string    `json:"lastError,omitempty"`
	RunHistory  []CronRun `json:"runHistory,omitempty"`
}

type CronJob struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	Enabled        bool         `json:"enabled"`
	Schedule       CronSchedule `json:"schedule"`
	Payload        CronPayload  `json:"payload"`
	State          CronState    `json:"state"`
	CreatedAtMS    int64        `json:"createdAtMs"`
	UpdatedAtMS    int64        `json:"updatedAtMs"`
	DeleteAfterRun bool         `json:"deleteAfterRun"`
}

type HeartbeatConfig struct {
	Enabled  bool `json:"enabled"`
	Interval int  `json:"interval"`
}

type Heartbeat struct {
	Config  HeartbeatConfig `json:"config"`
	Running bool            `json:"running"`
}

type Skill struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Source       string `json:"source"`
	Description  string `json:"description"`
	PluginID     string `json:"plugin_id,omitempty"`
	ResourceTool string `json:"resource_tool,omitempty"`
}

type SkillDetail struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type EvolutionDraft struct {
	ID                 string     `json:"id"`
	WorkspaceID        string     `json:"workspace_id"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          *time.Time `json:"updated_at,omitempty"`
	SourceRecordID     string     `json:"source_record_id"`
	TargetSkillName    string     `json:"target_skill_name"`
	MatchedSkillRefs   []string   `json:"matched_skill_refs,omitempty"`
	DraftType          string     `json:"draft_type"`
	ChangeKind         string     `json:"change_kind"`
	HumanSummary       string     `json:"human_summary"`
	IntendedUseCases   []string   `json:"intended_use_cases,omitempty"`
	PreferredEntryPath []string   `json:"preferred_entry_path,omitempty"`
	AvoidPatterns      []string   `json:"avoid_patterns,omitempty"`
	BodyOrPatch        string     `json:"body_or_patch"`
	Status             string     `json:"status"`
	ReviewNotes        []string   `json:"review_notes,omitempty"`
	ScanFindings       []string   `json:"scan_findings,omitempty"`
}

type ChannelStatus struct {
	State     string    `json:"state"`
	LastError string    `json:"last_error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ChannelQR struct {
	FlowID    string    `json:"flow_id"`
	Provider  string    `json:"provider"`
	Method    string    `json:"method"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
	QRDataURI string    `json:"qr_data_uri,omitempty"`
}

func (c *GatewayClient) ListModels(ctx context.Context) ([]Model, error) {
	return request[[]Model](c, ctx, http.MethodGet, "/v1/models", nil, "")
}

func (c *GatewayClient) AddModel(ctx context.Context, model Model, etag string) (protocol.ConfigEnvelope, error) {
	return request[protocol.ConfigEnvelope](c, ctx, http.MethodPost, "/v1/models", model, etag)
}

func (c *GatewayClient) SetDefaultModel(ctx context.Context, name, etag string) (protocol.ConfigEnvelope, error) {
	return request[protocol.ConfigEnvelope](c, ctx, http.MethodPost, "/v1/models/default", map[string]string{"model_name": name}, etag)
}

func (c *GatewayClient) GetDefaultChain(ctx context.Context) (DefaultChain, error) {
	return request[DefaultChain](c, ctx, http.MethodGet, "/v1/models/default-chain", nil, "")
}

func (c *GatewayClient) TestModel(ctx context.Context, index int) (protocol.ModelTestResult, error) {
	return request[protocol.ModelTestResult](c, ctx, http.MethodPost, "/v1/models/"+strconv.Itoa(index)+"/test", nil, "")
}

func (c *GatewayClient) ReloadConfig(ctx context.Context) error {
	return c.action(ctx, http.MethodPost, "/v1/config/reload", nil)
}

func (c *GatewayClient) ListCronJobs(ctx context.Context) ([]CronJob, error) {
	return request[[]CronJob](c, ctx, http.MethodGet, "/v1/cron/jobs", nil, "")
}

func cronRoute(id string) string { return "/v1/cron/jobs/" + url.PathEscape(id) }

func (c *GatewayClient) RunCronJob(ctx context.Context, id string) error {
	return c.action(ctx, http.MethodPost, cronRoute(id)+"/run", nil)
}

func (c *GatewayClient) SetCronJobEnabled(ctx context.Context, id string, enabled bool) (CronJob, error) {
	return request[CronJob](c, ctx, http.MethodPatch, cronRoute(id), map[string]bool{"enabled": enabled}, "")
}

func (c *GatewayClient) DeleteCronJob(ctx context.Context, id string) error {
	return c.action(ctx, http.MethodDelete, cronRoute(id), nil)
}

func (c *GatewayClient) GetHeartbeat(ctx context.Context) (Heartbeat, error) {
	return request[Heartbeat](c, ctx, http.MethodGet, "/v1/heartbeat", nil, "")
}

func (c *GatewayClient) SetHeartbeat(ctx context.Context, config HeartbeatConfig, etag string) (protocol.ConfigEnvelope, error) {
	return request[protocol.ConfigEnvelope](c, ctx, http.MethodPut, "/v1/heartbeat", config, etag)
}

func (c *GatewayClient) ListSkills(ctx context.Context) ([]Skill, error) {
	return request[[]Skill](c, ctx, http.MethodGet, "/v1/skills", nil, "")
}

func (c *GatewayClient) GetSkill(ctx context.Context, name string) (SkillDetail, error) {
	return request[SkillDetail](c, ctx, http.MethodGet, "/v1/skills/"+url.PathEscape(name), nil, "")
}

func (c *GatewayClient) ListEvolutionDrafts(ctx context.Context) ([]EvolutionDraft, error) {
	return request[[]EvolutionDraft](c, ctx, http.MethodGet, "/v1/evolution/drafts", nil, "")
}

func (c *GatewayClient) ApplyEvolutionDraft(ctx context.Context, id string) (EvolutionDraft, error) {
	return request[EvolutionDraft](c, ctx, http.MethodPost, "/v1/evolution/drafts/"+url.PathEscape(id)+"/apply", nil, "")
}

func (c *GatewayClient) DismissEvolutionDraft(ctx context.Context, id string) (EvolutionDraft, error) {
	return request[EvolutionDraft](c, ctx, http.MethodPost, "/v1/evolution/drafts/"+url.PathEscape(id)+"/dismiss", nil, "")
}

func (c *GatewayClient) GetChannelsStatus(ctx context.Context) (map[string]ChannelStatus, error) {
	return request[map[string]ChannelStatus](c, ctx, http.MethodGet, "/v1/channels/status", nil, "")
}

func channelFlowRoute(channel string) string {
	return "/v1/channels/" + url.PathEscape(channel) + "/flows"
}

func (c *GatewayClient) StartChannelQR(ctx context.Context, channel string) (ChannelQR, error) {
	return request[ChannelQR](c, ctx, http.MethodPost, channelFlowRoute(channel), nil, "")
}

func (c *GatewayClient) PollChannelQR(ctx context.Context, channel, id string) (ChannelQR, error) {
	return request[ChannelQR](c, ctx, http.MethodGet, channelFlowRoute(channel)+"/"+url.PathEscape(id), nil, "")
}

func (c *GatewayClient) ListWorkspaceFiles(ctx context.Context) ([]string, error) {
	return request[[]string](c, ctx, http.MethodGet, "/v1/workspace/files", nil, "")
}

func workspaceFileRoute(path string) string {
	return withQuery("/v1/workspace/files/content", url.Values{"path": {path}})
}

func (c *GatewayClient) GetWorkspaceFile(ctx context.Context, path string) (file protocol.WorkspaceFileContent, etag string, err error) {
	etag, err = c.Request(ctx, http.MethodGet, workspaceFileRoute(path), nil, &file, "")
	return
}

func (c *GatewayClient) PutWorkspaceFile(ctx context.Context, path, content, etag string) (string, error) {
	return c.Request(ctx, http.MethodPut, workspaceFileRoute(path), map[string]string{"content": content}, nil, etag)
}

func (c *GatewayClient) GetLogs(ctx context.Context, limit int) ([]string, error) {
	return request[[]string](c, ctx, http.MethodGet, withQuery("/v1/logs", limitQuery(limit)), nil, "")
}

// ApprovalPolicy projects the execution settings used by the Permissions view.
type ApprovalPolicy struct {
	Enabled                bool   `json:"enabled"`
	EnableDenyPatterns     bool   `json:"enable_deny_patterns"`
	RiskClassifierEnabled  *bool  `json:"risk_classifier_enabled"`
	UnknownCommandPolicy   string `json:"unknown_command_policy"`
	ApprovalTimeoutSeconds int    `json:"approval_timeout_seconds"`
}

func (c *GatewayClient) GetApprovalPolicy(ctx context.Context) (ApprovalPolicy, error) {
	type toolSettings struct {
		Exec ApprovalPolicy `json:"exec"`
	}
	settings, err := request[toolSettings](c, ctx, http.MethodGet, "/v1/tools", nil, "")
	return settings.Exec, err
}
