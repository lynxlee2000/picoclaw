package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

const maxSkillLogoBytes = 512 << 10

// Resource types mirror the control API without importing gateway packages.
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
	OriginKind   string `json:"origin_kind,omitempty"`
	Registry     string `json:"registry_name,omitempty"`
	Slug         string `json:"slug,omitempty"`
	Version      string `json:"installed_version,omitempty"`
	ID           string `json:"id"`
	Revision     string `json:"revision"`
	Enabled      bool   `json:"enabled"`
	CanDelete    bool   `json:"can_delete"`
	HasLogo      bool   `json:"has_logo,omitempty"`
	Name         string `json:"name"`
	Path         string `json:"path"`
	Source       string `json:"source"`
	Description  string `json:"description"`
	PluginID     string `json:"plugin_id,omitempty"`
	ResourceTool string `json:"resource_tool,omitempty"`
}

type SkillDetail struct {
	Body    string `json:"body"`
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

func (c *GatewayClient) ListModels(ctx context.Context) ([]protocol.ModelView, error) {
	return request[[]protocol.ModelView](c, ctx, http.MethodGet, "/v1/models", nil, "")
}

func (c *GatewayClient) GetDefaultChain(ctx context.Context) (DefaultChain, error) {
	return request[DefaultChain](c, ctx, http.MethodGet, "/v1/models/default-chain", nil, "")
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

func (c *GatewayClient) SkillLogo(ctx context.Context, item Skill) ([]byte, error) {
	q := url.Values{}
	if item.ID != "" {
		q.Set("id", item.ID)
	}
	if item.Source != "" {
		q.Set("source", item.Source)
	}
	if item.Revision != "" {
		q.Set("revision", item.Revision)
	}
	route := withQuery("/v1/skills/"+url.PathEscape(item.Name)+"/logo", q)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(route), nil)
	if err != nil {
		return nil, err
	}
	c.authorize(req)
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, readAPIError(res)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxSkillLogoBytes+1))
	if err == nil && len(data) > maxSkillLogoBytes {
		return nil, errors.New("skill logo exceeds size limit")
	}
	return data, err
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
