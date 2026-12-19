package chat

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/attachment"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func videoControlsLabels(l locales.Messages) attachment.VideoControlsLabels {
	return attachment.VideoControlsLabels{
		Play:        l.ChatVideoPlay(),
		Pause:       l.ChatVideoPause(),
		Mute:        l.ChatVideoMute(),
		Unmute:      l.ChatVideoUnmute(),
		Seek:        l.ChatVideoSeek(),
		Loading:     l.ChatVideoLoading(),
		Unavailable: l.ChatVideoUnavailable(),
		Retry:       l.ChatRetry(),
	}
}

func (p *Pane) previewForAttachment(file protocol.Attachment, l locales.Messages) attachment.Preview {
	preview := attachmentPlaceholder(file, l)
	preview.Load = attachmentLoader(file, p.store.AttachmentReader(p.gateway), p.media.videoOpener())
	if p.SaveFile != nil && file.URL != "" {
		preview.Save = func() { p.media.save(p, file, l) }
	}
	return preview
}

func messageAttachments(m store.ChatMessage) []protocol.Attachment {
	if len(m.Media) > 0 {
		return m.Media
	}
	if m.ArtifactCard != nil {
		return []protocol.Attachment{{
			Type:        "file",
			Filename:    firstNonEmpty(m.ArtifactCard.Title, filepath.Base(m.ArtifactCard.FilePath)),
			URL:         m.ArtifactCard.URL,
			ContentType: m.ArtifactCard.MIMEType,
		}}
	}
	return nil
}

func (p *Pane) assistantMedia(c *ui.Context, m store.ChatMessage, l locales.Messages) {
	files := messageAttachments(m)
	if len(files) == 0 {
		return
	}
	t := c.Theme()
	ui.Column(c.Key("media")).FillWidth().Gap(t.Space(2)).Children(func() {
		for i, file := range files {
			key := file.URL
			if key == "" {
				key = fmt.Sprintf("%s:%d", m.ID, i)
			}
			var onSave func()
			if p.SaveFile != nil && file.URL != "" {
				f := file
				onSave = func() { p.media.save(p, f, l) }
			}
			switch file.Type {
			case "image":
				entry := p.media.image(file.URL)
				// An unusually large album can exceed the inline cache by
				// itself. Keep every remaining file openable on demand.
				if entry == nil && len(p.media.images) >= maxCachedImages {
					p.renderFileCard(c.Key(key), file, nil, onSave, l)
					continue
				}
				preview := p.previewForAttachment(file, l)
				var picture attachment.Picture
				var failed bool
				if entry != nil {
					picture, failed = entry.picture, entry.failed
				}
				f := file
				attachment.ImageCard(c.Key(key), attachment.ImageCardProps{
					Label:      firstNonEmpty(file.Filename, l.ChatPreviewTitle()),
					Picture:    picture,
					Failed:     failed,
					AlwaysShow: p.phone,
					SaveLabel:  l.ChatSaveFile(),
					LoadLabel:  l.ChatImageLoading(),
					ErrorLabel: l.ChatImageUnavailable(),
					RetryLabel: l.ChatRetry(),
					OnOpen:     func() { p.openAttachment(preview) },
					OnSave:     onSave,
					OnRetry:    func() { p.media.fetchImage(p, f.URL) },
				})
			case "audio", "voice":
				state := p.media.audioState(file.URL)
				f := file
				attachment.AudioCard(c.Key(key), attachment.AudioCardProps{
					Title:      firstNonEmpty(file.Filename, l.ChatVoiceMessage()),
					Loading:    state.loading,
					Failed:     state.failed,
					Playing:    state.playing,
					Position:   state.pos,
					Duration:   state.dur,
					PlayLabel:  l.ChatAudioPlay(),
					PauseLabel: l.ChatAudioPause(),
					LoadLabel:  l.ChatAudioLoading(),
					ErrorLabel: l.ChatAudioUnavailable(),
					SaveLabel:  l.ChatSaveFile(),
					OnToggle:   func() { p.media.toggleAudio(p, f.URL) },
					OnSave:     onSave,
				})
			default:
				if isVideoAttachment(file) {
					p.renderVideoCard(c.Key(key), file, m.ArtifactCard, onSave, l)
					continue
				}
				p.renderFileCard(c.Key(key), file, m.ArtifactCard, onSave, l)
			}
		}
	})
}

func (p *Pane) renderVideoCard(c *ui.Context, file protocol.Attachment, card *store.ArtifactCard, onSave func(), l locales.Messages) {
	title := firstNonEmpty(file.Filename, l.ChatVideoAttachment())
	var filePath, mimeType string
	if card != nil {
		title = firstNonEmpty(card.Title, title)
		filePath = strings.TrimSpace(card.FilePath)
		mimeType = strings.TrimSpace(card.MIMEType)
	}
	if mimeType == "" {
		mimeType = strings.TrimSpace(file.ContentType)
	}
	preview := p.previewForAttachment(file, l)
	var onPlay, onPreview func()
	if file.URL != "" {
		f := file
		onPlay = func() { p.media.playVideo(p, f.URL) }
	}
	if preview.Load != nil {
		onPreview = func() {
			p.media.stopAudio()
			p.openAttachment(preview)
		}
	}
	state := p.media.videoState(file.URL)
	attachment.VideoCard(c, attachment.VideoCardProps{
		Title:        title,
		Subtitle:     formatFileSubtitle(title, filePath, mimeType),
		Loading:      state.loading,
		Failed:       state.failed,
		Active:       state.active,
		AlwaysShow:   p.phone,
		Player:       state.player,
		PreviewLabel: l.ChatPreviewOpen(),
		SaveLabel:    l.ChatSaveFile(),
		Controls:     videoControlsLabels(l),
		OnPlay:       onPlay,
		OnPreview:    onPreview,
		OnSave:       onSave,
	})
}

func (p *Pane) renderFileCard(c *ui.Context, file protocol.Attachment, card *store.ArtifactCard, onSave func(), l locales.Messages) {
	title := firstNonEmpty(file.Filename, l.ChatFileAttachment())
	var filePath, mimeType string
	if card != nil {
		title = firstNonEmpty(card.Title, title)
		filePath = strings.TrimSpace(card.FilePath)
		mimeType = strings.TrimSpace(card.MIMEType)
	}
	if mimeType == "" {
		mimeType = strings.TrimSpace(file.ContentType)
	}
	preview := p.previewForAttachment(file, l)
	var onPreview func()
	if preview.Load != nil {
		onPreview = func() { p.openAttachment(preview) }
	}
	attachment.FileCard(c, attachment.FileCardProps{
		Title:        title,
		Subtitle:     formatFileSubtitle(title, filePath, mimeType),
		PreviewLabel: l.ChatPreviewOpen(),
		SaveLabel:    l.ChatSaveFile(),
		OnPreview:    onPreview,
		OnSave:       onSave,
	})
}

func formatFileSubtitle(filename, filePath, mimeType string) string {
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(filename), "."))
	var parts []string
	if ext != "" && len(ext) <= 8 {
		parts = append(parts, ext)
	} else if mimeType != "" {
		parts = append(parts, mimeType)
	}
	if filePath != "" && filePath != filename {
		parts = append(parts, filePath)
	}
	return strings.Join(parts, " · ")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
