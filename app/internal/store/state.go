package store

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type NavTab uint8

const (
	TabChat NavTab = iota
	TabFeed
	TabExplore
)

type ExploreTab uint8

const (
	ExploreTasks ExploreTab = iota
	ExploreSkills
	ExploreChannels
)

type StatusSegment uint8

const (
	SegActivity StatusSegment = iota
	SegPermissions
	SegUsage
	SegPersona
)

type ChatMessage struct {
	ID, Kind, Text, Tag            string
	ToolCard                       *ToolCard
	FailoverInfo                   *FailoverInfo
	ApprovalCard                   *ApprovalCard
	ArtifactCard                   *ArtifactCard
	UsageMeta                      *UsageMeta
	Media                          []protocol.Attachment
	Queued, Steered, Done, Stopped bool
	CreatedAt                      time.Time
}

type ToolCard struct {
	CallID, MessageID  string
	Name, Args, Output string
	FilePath, State    string
}

type FailoverInfo struct {
	Failures            []FailoverFailure `json:"failures"`
	FallbackProvider    string            `json:"fallback_provider"`
	FallbackModel       string            `json:"fallback_model"`
	FallbackDisplayName string            `json:"fallback_display_name"`
	Exhausted           bool              `json:"exhausted"`
}

type FailoverFailure struct {
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	DisplayName string `json:"display_name"`
	Reason      string `json:"reason"`
	Status      int    `json:"status"`
	Message     string `json:"message"`
	Skipped     bool   `json:"skipped"`
	DurationMS  int64  `json:"duration_ms"`
}

type ApprovalCard struct {
	protocol.Approval
	Status string
}

type ArtifactCard struct {
	Title, FilePath, URL, MIMEType string
}

type UsageMeta struct {
	protocol.UsageTotals
	Model          string  `json:"model"`
	ContextTokens  int     `json:"context_tokens"`
	DurationMS     int64   `json:"duration_ms"`
	ElapsedMS      int64   `json:"elapsed_ms"`
	ToolDurationMS int64   `json:"tool_duration_ms"`
	ToolCalls      int     `json:"tool_calls"`
	AverageTTFTMS  float64 `json:"average_ttft_ms"`
}

type ActivityStep struct {
	ID, Kind, Title string
	Time            time.Time
	State           string
	Args, Output    string
	FilePath        string
}

type ContextUsage struct {
	Percent, UsedTokens, TotalTokens   int
	InputTokens, OutputTokens          int
	CostUSD, CacheHitPct, TokensPerSec float64
	Model                              string
	Compacting                         bool
}

type DetailRoute struct {
	Kind, GatewayID, Title, Target string
	Editable                       bool
	File                           *protocol.WorkspaceFileContent
	ETag                           string
	Skill                          *client.SkillDetail
	Cron                           *client.CronJob
	Channel                        *client.ChannelStatus
	Loading                        bool
	Error                          error
}

type FeedEntry struct {
	ID, Kind, Title, Description, Icon, Tone string
	Time                                     time.Time
	GatewayID, GatewayName, SessionKey       string
	Attention                                bool
}

type FeedGroup struct {
	Title   string
	Entries []FeedEntry
}

type SessionNode struct {
	Session protocol.SessionSummary
	Forks   []protocol.SessionSummary
}

type GatewayNode struct {
	SavedGateway
	Info      protocol.GatewayInfo
	Sessions  []protocol.SessionSummary
	Feed      []FeedEntry
	Approvals []protocol.Approval
	Connected bool
	Error     error
}

func (n GatewayNode) SessionTree() []SessionNode { return GroupSessions(n.Sessions) }

// GroupSessions places descendants below their available parent. Orphans
// remain accessible as root sessions, including when lists are paginated.
func GroupSessions(items []protocol.SessionSummary) []SessionNode {
	byKey := make(map[string]protocol.SessionSummary, len(items))
	byParent := make(map[string][]protocol.SessionSummary)
	for _, item := range items {
		byKey[item.Key] = item
		if item.ForkedFrom != "" && item.ForkedFrom != item.Key {
			byParent[item.ForkedFrom] = append(byParent[item.ForkedFrom], item)
		}
	}
	seen := make(map[string]bool, len(items))
	var groups []SessionNode
	var visit func(*SessionNode, string)
	visit = func(group *SessionNode, parent string) {
		for _, fork := range byParent[parent] {
			if seen[fork.Key] {
				continue
			}
			seen[fork.Key] = true
			group.Forks = append(group.Forks, fork)
			visit(group, fork.Key)
		}
	}
	add := func(item protocol.SessionSummary) {
		if !seen[item.Key] {
			seen[item.Key] = true
			group := SessionNode{Session: item}
			visit(&group, item.Key)
			groups = append(groups, group)
		}
	}
	for _, item := range items {
		if _, present := byKey[item.ForkedFrom]; !present || item.ForkedFrom == "" || item.ForkedFrom == item.Key {
			add(item)
		}
	}
	for _, item := range items {
		add(item)
	}
	return groups
}

type eventScope struct {
	SessionKey string `json:"session_key"`
	Channel    string `json:"channel"`
	ChatID     string `json:"chat_id"`
}

type activityPayload struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	JobName     string `json:"job_name"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Command     string `json:"command"`
	Path        string `json:"path"`
	Message     string `json:"message"`
	Error       string `json:"error"`
	Model       string `json:"model"`
	Description string `json:"description"`
}

func FormatFeedEntry(gateway SavedGateway, event protocol.ControlEvent) FeedEntry {
	var data activityPayload
	var scope eventScope
	var source struct {
		Component string `json:"component"`
		Name      string `json:"name"`
	}
	_ = json.Unmarshal(event.Payload, &data)
	_ = json.Unmarshal(event.Scope, &scope)
	_ = json.Unmarshal(event.Source, &source)

	entry := FeedEntry{
		ID: event.ID, Kind: event.Kind, Title: readableKind(event.Kind), Icon: "activity", Tone: "neutral",
		Time: event.Time, GatewayID: gateway.ID, GatewayName: gateway.Name,
		SessionKey:  firstText(scope.SessionKey, data.Key),
		Description: firstText(data.Description, data.Error, data.Message, data.Title, data.Path, data.Name, source.Name, scope.Channel, source.Component),
	}
	switch {
	case event.Kind == "agent.approval.requested":
		entry.Title, entry.Icon, entry.Tone, entry.Attention = "Approval requested", "shield", "warning", true
		entry.Description = firstText(data.Command, entry.Description)
	case event.Kind == "agent.approval.resolved":
		entry.Title, entry.Icon = "Approval resolved", "shield"
		if data.Status != "" {
			entry.Title = "Approval " + data.Status
		}
	case strings.HasPrefix(event.Kind, "cron."):
		entry.Icon, entry.Tone = "clock", "blue"
		entry.Description = firstText(data.JobName, data.Name, entry.Description)
	case strings.HasPrefix(event.Kind, "heartbeat."):
		entry.Icon, entry.Tone = "heart", "coral"
	case event.Kind == "agent.subturn.end":
		entry.Title, entry.Icon, entry.Tone = "Subagent finished", "branch", "violet"
	case event.Kind == "channel.message.outbound_sent":
		entry.Title, entry.Icon, entry.Tone = "Message sent", "send", "blue"
		entry.Description = firstText(data.Message, scope.Channel, entry.Description)
	case event.Kind == "bus.inbound.published":
		entry.Title, entry.Icon = "Message received", "message"
	case strings.HasPrefix(event.Kind, "control."):
		entry.Title, entry.Icon = readableKind(strings.TrimPrefix(event.Kind, "control.")), "settings"
	}
	switch {
	case event.Severity == "error", event.Severity == "fatal", strings.HasSuffix(event.Kind, ".failed"), data.Error != "":
		entry.Tone, entry.Attention = "error", true
	case event.Severity == "warn", event.Severity == "warning":
		entry.Tone, entry.Attention = "warning", true
	}
	if runes := []rune(entry.Description); len(runes) > 220 {
		entry.Description = string(runes[:219]) + "…"
	}
	return entry
}

func GroupFeed(now time.Time, entries []FeedEntry) []FeedGroup {
	items := slices.Clone(entries)
	slices.SortStableFunc(items, func(a, b FeedEntry) int {
		return cmp.Or(b.Time.Compare(a.Time), cmp.Compare(a.GatewayID, b.GatewayID), cmp.Compare(a.ID, b.ID))
	})
	yesterday := now.AddDate(0, 0, -1)
	buckets := []FeedGroup{{Title: "Today"}, {Title: "Yesterday"}, {Title: "Earlier"}}
	for _, item := range items {
		day := item.Time.In(now.Location()).Format(time.DateOnly)
		switch {
		case day >= now.Format(time.DateOnly):
			buckets[0].Entries = append(buckets[0].Entries, item)
		case day == yesterday.Format(time.DateOnly):
			buckets[1].Entries = append(buckets[1].Entries, item)
		default:
			buckets[2].Entries = append(buckets[2].Entries, item)
		}
	}
	return slices.DeleteFunc(buckets, func(group FeedGroup) bool { return len(group.Entries) == 0 })
}

func readableKind(kind string) string {
	s := []rune(strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(kind))
	if len(s) > 0 {
		s[0] = unicode.ToUpper(s[0])
	}
	return string(s)
}

func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
