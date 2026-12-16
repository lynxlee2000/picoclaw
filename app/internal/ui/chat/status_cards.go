package chat

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
)

type compactingRow struct{}

func (p *Pane) failoverCard(c *ui.Context, key any, m store.ChatMessage, l locales.Messages) {
	t := c.Theme()
	info := m.FailoverInfo
	if info == nil {
		if text := strings.TrimSpace(m.Text); text != "" {
			ui.Text(c, text).FontSize(t.Rem(.86)).TextColor(t.TextMuted).FillWidth().Selectable()
		}
		return
	}
	iconColor := t.Warning
	headline := strings.TrimSpace(m.Text)
	if info.Exhausted {
		iconColor = t.Danger
		if headline == "" {
			headline = l.MessageFailoverExhausted()
		}
	} else {
		fallback := firstNonEmpty(info.FallbackDisplayName, info.FallbackModel)
		if fallback != "" {
			headline = l.MessageFailoverSwitched(fallback)
		} else if headline == "" {
			headline = l.MessageFailoverExhausted()
		}
	}
	if len(info.Failures) == 0 {
		message.NoticeRow(c, "warning", iconColor, headline)
		return
	}
	if p.ui.failovers == nil {
		p.ui.failovers = make(map[any]bool)
	}
	open := p.ui.failovers[key]
	message.Disclosure(c.Key("failover"), &open, func(progress float32) {
		icons.Draw(c, "warning", t.Rem(.95), iconColor).Shrink(0)
		ui.Text(c, headline).FontSize(t.Rem(.86)).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
		ui.Text(c, "· "+l.MessageFailoverAttempts(strconv.Itoa(len(info.Failures)))).
			FontSize(t.Rem(.82)).TextColor(t.TextMuted).SingleLine().Shrink(0)
		icons.Draw(c, "chev-r", t.Rem(.88), t.TextMuted).Shrink(0).Rotate(90 * progress)
	}, func() {
		for i, failure := range info.Failures {
			line := formatFailoverAttempt(failure, l)
			ui.Column(c.Key(i)).FillWidth().Gap(t.Space(.25)).Children(func() {
				ui.Text(c, line).FontSize(t.Rem(.82)).TextColor(t.TextMuted).FillWidth().Selectable()
				if msg := strings.TrimSpace(failure.Message); msg != "" {
					ui.Text(c, msg).FontSize(t.Rem(.8)).TextColor(t.TextMuted).FillWidth().Selectable()
				}
			})
		}
	})
	p.ui.failovers[key] = open
}

func formatFailoverAttempt(f store.FailoverFailure, l locales.Messages) string {
	name := firstNonEmpty(f.DisplayName, f.Model, f.Provider)
	var meta []string
	if f.Status > 0 {
		meta = append(meta, fmt.Sprintf("HTTP %d", f.Status))
	}
	if f.Reason != "" {
		meta = append(meta, f.Reason)
	}
	if f.Skipped {
		meta = append(meta, l.MessageFailoverSkipped())
	}
	if f.DurationMS > 0 {
		meta = append(meta, formatMillis(f.DurationMS))
	}
	if len(meta) == 0 {
		return name
	}
	return name + " · " + strings.Join(meta, " · ")
}

func (p *Pane) approvalNoticeRow(c *ui.Context, m store.ChatMessage) {
	if text := strings.TrimSpace(m.Text); text != "" {
		message.NoticeRow(c, "shield-clock", c.Theme().TextMuted, text)
	}
}

func hasUsageMeta(meta *store.UsageMeta) bool {
	if meta == nil {
		return false
	}
	return strings.TrimSpace(meta.Model) != "" ||
		meta.InputTokens > 0 || meta.OutputTokens > 0 || meta.TotalTokens > 0 ||
		meta.ElapsedMS > 0 || meta.DurationMS > 0 || meta.CostUSD > 0
}

func (p *Pane) turnStatsButton(c *ui.Context, key any, meta *store.UsageMeta, l locales.Messages) {
	if !hasUsageMeta(meta) {
		return
	}
	t := c.Theme()
	open := p.ui.openStatsKey != nil && p.ui.openStatsKey == key
	label := l.MessageTurnStats()
	btn := message.ActionButton(c.Key("turn-stats"), "chart-bar", label, message.ActionOptions{Active: open, Inline: true})
	if btn.Clicked() {
		if open {
			p.ui.openStatsKey = nil
		} else {
			p.ui.openStatsKey = key
		}
		open = !open
	}
	message.MetricPopover(c.Key("turn-stats-popover"), btn, &open, message.MetricPopoverOptions{
		Title:  label,
		Anchor: ui.AnchorTopStart,
		Attach: ui.AnchorBottomStart,
		Items:  turnMetricItems(t, meta, l),
	})
	if !open && p.ui.openStatsKey == key {
		p.ui.openStatsKey = nil
	}
}

func turnMetricItems(t *ui.Theme, meta *store.UsageMeta, l locales.Messages) []message.MetricItem {
	var items []message.MetricItem
	if model := strings.TrimSpace(meta.Model); model != "" {
		items = append(items, message.MetricItem{Label: l.ChatContextModel(), Value: model})
	}
	if meta.ElapsedMS > 0 {
		items = append(items, message.MetricItem{Label: l.ChatTurnElapsed(), Value: formatMillis(meta.ElapsedMS)})
	}
	if meta.DurationMS > 0 {
		items = append(items, message.MetricItem{Label: l.ChatTurnModelTime(), Value: formatMillis(meta.DurationMS)})
	}
	if meta.ToolDurationMS > 0 {
		items = append(items, message.MetricItem{Label: l.ChatTurnToolTime(), Value: formatMillis(meta.ToolDurationMS)})
	}
	if meta.ToolCalls > 0 {
		items = append(items, message.MetricItem{Label: l.ChatTurnToolCalls(), Value: strconv.Itoa(meta.ToolCalls)})
	}
	if meta.AverageTTFTMS > 0 {
		items = append(items, message.MetricItem{Label: l.ChatTurnTTFT(), Value: formatMillis(int64(meta.AverageTTFTMS))})
	}
	if meta.InputTokens > 0 || meta.OutputTokens > 0 {
		items = append(items, message.MetricItem{
			Label: l.ChatContextTokens(),
			Value: fmt.Sprintf("%s ↑ · %s ↓", formatTokenCount(meta.InputTokens), formatTokenCount(meta.OutputTokens)),
		})
	} else if meta.TotalTokens > 0 {
		items = append(items, message.MetricItem{Label: l.ChatContextTokens(), Value: formatTokenCount(meta.TotalTokens)})
	}
	if meta.InputTokens > 0 && meta.CacheReadTokens > 0 {
		pct := min(100, meta.CacheReadTokens*100/meta.InputTokens)
		items = append(items, message.MetricItem{Label: l.ChatContextCache(), Value: fmt.Sprintf("%d%%", pct), Color: t.Success})
	}
	if meta.CostUSD > 0 {
		items = append(items, message.MetricItem{Label: l.ChatContextCost(), Value: fmt.Sprintf("$%.4f", meta.CostUSD)})
	}
	return items
}

func (p *Pane) contextUsageRing(c *ui.Context, usage store.ContextUsage, size float32, l locales.Messages) {
	percent := usage.Percent
	if percent <= 0 && usage.TotalTokens > 0 && usage.UsedTokens > 0 {
		percent = usage.UsedTokens * 100 / usage.TotalTokens
	}
	if percent <= 0 {
		return
	}
	clamped := min(max(percent, 0), 100)
	var summary string
	if usage.TotalTokens > 0 {
		summary = fmt.Sprintf("%s / %s tokens", formatTokenCount(usage.UsedTokens), formatTokenCount(usage.TotalTokens))
	}
	composer.ContextRing(c, &p.ui.contextPopoverOpen, composer.ContextRingProps{
		Percent: clamped,
		Size:    size,
		Label:   l.ChatContextUsage(strconv.Itoa(clamped)),
		Title:   l.ChatContextWindow(),
		Summary: summary,
		Items:   contextMetricItems(c.Theme(), usage, l),
	})
}

func contextMetricItems(t *ui.Theme, usage store.ContextUsage, l locales.Messages) []message.MetricItem {
	var items []message.MetricItem
	if usage.Model != "" {
		items = append(items, message.MetricItem{Label: l.ChatContextModel(), Value: usage.Model})
	}
	if usage.InputTokens > 0 || usage.OutputTokens > 0 {
		items = append(items, message.MetricItem{
			Label: l.ChatContextTokens(),
			Value: fmt.Sprintf("%s ↑ · %s ↓", formatTokenCount(usage.InputTokens), formatTokenCount(usage.OutputTokens)),
		})
	}
	if usage.CacheHitPct > 0 {
		items = append(items, message.MetricItem{Label: l.ChatContextCache(), Value: fmt.Sprintf("%.0f%%", usage.CacheHitPct), Color: t.Success})
	}
	if usage.CostUSD > 0 {
		items = append(items, message.MetricItem{Label: l.ChatContextCost(), Value: fmt.Sprintf("$%.4f", usage.CostUSD)})
	}
	return items
}

func formatTokenCount(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return strconv.Itoa(n)
}

func formatMillis(ms int64) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	}
	return fmt.Sprintf("%dms", ms)
}
