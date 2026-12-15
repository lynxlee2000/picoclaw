package store

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (chat *conversation) applyMedia(m *ChatMessage, p protocol.ChatPayload, mediaFrame bool) {
	attachments := p.Attachments
	if mediaFrame && p.URL != "" {
		attachments = append(attachments, protocol.Attachment{Type: p.MediaType, Filename: p.Filename, URL: p.URL, ContentType: p.ContentType})
	}
	for _, item := range attachments {
		if item.URL == "" || slices.ContainsFunc(m.Media, func(existing protocol.Attachment) bool { return existing.URL == item.URL }) {
			continue
		}
		m.Media = append(m.Media, item)
	}
	if len(attachments) > 0 && mediaFrame {
		m.Done = true
	}
	classifyMediaMessage(m, p.Title, p.FilePath, p.URL, p.ContentType)
}

func classifyMediaMessage(m *ChatMessage, title, filePath, url, mimeType string) {
	if strings.TrimSpace(m.Text) == "" && m.Kind == "assistant" {
		for _, item := range m.Media {
			switch item.Type {
			case "audio", "voice":
				m.Kind, m.Done = "voice", true
			case "file", "artifact":
				m.Kind, m.Done = "artifact", true
			}
			if m.Kind != "assistant" {
				break
			}
		}
	}
	if m.Kind == "artifact" {
		artifact := &ArtifactCard{
			Title:    title,
			FilePath: filePath,
			URL:      url,
			MIMEType: mimeType,
		}
		if len(m.Media) > 0 {
			artifact.Title = firstText(artifact.Title, m.Media[0].Filename)
			artifact.URL = firstText(artifact.URL, m.Media[0].URL)
			artifact.MIMEType = firstText(artifact.MIMEType, m.Media[0].ContentType)
		}
		if artifact.Title != "" || artifact.URL != "" || artifact.FilePath != "" {
			m.ArtifactCard = artifact
		}
	}
}

func (chat *conversation) applyUsage(p protocol.ChatPayload) {
	u := &chat.usage
	if data := p.ContextUsage; data != nil {
		u.Percent, u.UsedTokens, u.TotalTokens = data.Percent, data.UsedTokens, data.TotalTokens
	}
	u.Model = firstText(p.ModelName, u.Model)
	if usage := p.Usage; usage != nil {
		usage.Model = firstText(p.ModelName, usage.Model)
		u.InputTokens, u.OutputTokens, u.CostUSD = usage.InputTokens, usage.OutputTokens, usage.CostUSD
		if usage.InputTokens > 0 {
			u.CacheHitPct = 100 * float64(usage.CacheReadTokens) / float64(usage.InputTokens)
		}
		if usage.DurationMS > 0 && usage.OutputTokens > 0 {
			u.TokensPerSec = 1000 * float64(usage.OutputTokens) / float64(usage.DurationMS)
		}
		u.Model = firstText(usage.Model, u.Model)
	}
}

// Update argument-derived fields once, when the tool input arrives. A
// streamed result usually contains only the call ID and the latest output.
func (card *ToolCard) setInput(args, path string) {
	if args != "" && args != card.Args {
		card.Args = args
		var fields struct {
			Path     string `json:"path"`
			FilePath string `json:"file_path"`
			Command  string `json:"command"`
			Query    string `json:"query"`
			URL      string `json:"url"`
			Pattern  string `json:"pattern"`
			Task     string `json:"task"`
			Name     string `json:"name"`
		}
		if json.Unmarshal([]byte(args), &fields) == nil {
			card.FilePath = firstText(fields.Path, fields.FilePath)
			card.Summary = firstText(fields.Command, fields.Query, fields.URL, fields.Pattern, fields.Task, fields.Name)
		} else {
			card.FilePath, card.Summary = "", ""
		}
	}
	if path != "" {
		card.FilePath = path
	}
}

func (card ToolCard) Description() string {
	return firstText(card.FilePath, card.Summary, card.Explanation)
}
