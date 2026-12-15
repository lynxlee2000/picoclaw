package pico

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	mediastore "github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

const (
	allowedInlinePDFMIMEType = "application/pdf"
	maxInlineAttachments     = 32
)

type picoInlineAudioAttachment struct {
	DataURL     string
	Data        []byte
	Filename    string
	ContentType string
}

func picoAttachmentsToStore(raw any, mediaURLs []string) ([]any, error) {
	attachments := make([]any, 0, len(mediaURLs))
	seenURLs := make(map[string]struct{}, len(mediaURLs))
	if values, ok := raw.([]any); ok {
		for _, value := range values {
			attachment, ok := value.(map[string]any)
			if !ok {
				continue
			}
			kind, _ := attachment["type"].(string)
			kind = strings.ToLower(strings.TrimSpace(kind))
			if kind != "image" && kind != "file" {
				continue
			}
			dataURL, err := inlineImageValue(attachment)
			if err != nil {
				return nil, err
			}
			seenURLs[dataURL] = struct{}{}
			attachments = append(attachments, attachment)
		}
	}

	for i, dataURL := range mediaURLs {
		if _, exists := seenURLs[dataURL]; exists {
			continue
		}
		header, _, _ := strings.Cut(dataURL, ",")
		mediaType, _, _ := strings.Cut(strings.TrimPrefix(header, "data:"), ";")
		kind := "file"
		if protocol.PicoAttachmentType(mediaType) == "image" {
			kind = "image"
		}
		filename := fmt.Sprintf("attachment-%d", i+1)
		if extensions, _ := mime.ExtensionsByType(mediaType); len(extensions) > 0 {
			filename += extensions[0]
		}
		attachments = append(attachments, map[string]any{
			"type":     kind,
			"filename": filename,
			"url":      dataURL,
		})
	}
	return attachments, nil
}

// parseInlineAudioAttachments extracts voice-note attachments carried as
// base64 data URLs. Audio is registered with the media store instead of the
// workspace so the agent can transcribe it before running the turn.
func parseInlineAudioAttachments(raw any) ([]picoInlineAudioAttachment, error) {
	if raw == nil {
		return nil, nil
	}

	values, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("attachments must be an array")
	}
	if len(values) > maxInlineAttachments {
		return nil, fmt.Errorf("too many attachments: maximum %d allowed", maxInlineAttachments)
	}

	attachments := make([]picoInlineAudioAttachment, 0, len(values))
	for i, item := range values {
		attachment, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("attachments[%d]: attachment must be an object", i)
		}

		attachmentType, _ := attachment["type"].(string)
		attachmentType = strings.ToLower(strings.TrimSpace(attachmentType))
		if attachmentType != "audio" {
			continue
		}

		dataURL, err := inlineImageValue(attachment)
		if err != nil {
			return nil, fmt.Errorf("attachments[%d]: %w", i, err)
		}
		contentType, decoded, err := decodeInlineAttachmentDataURL(dataURL)
		if err != nil {
			return nil, fmt.Errorf("attachments[%d]: %w", i, err)
		}
		if protocol.PicoAttachmentType(contentType) != "audio" {
			return nil, fmt.Errorf("attachments[%d]: unsupported audio format: %s", i, contentType)
		}

		filename, _ := attachment["filename"].(string)
		attachments = append(attachments, picoInlineAudioAttachment{
			DataURL:     dataURL,
			Data:        decoded,
			Filename:    picoAudioFilename(filename, contentType),
			ContentType: contentType,
		})
	}

	return attachments, nil
}

func appendAudioAnnotations(content string, attachments []picoInlineAudioAttachment) string {
	if len(attachments) == 0 {
		return content
	}

	tags := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		tags = append(tags, fmt.Sprintf("[audio: %s]", attachment.Filename))
	}
	tagLine := strings.Join(tags, " ")

	if strings.TrimSpace(content) == "" {
		return tagLine
	}
	return strings.TrimRight(content, " \t\r\n") + "\n" + tagLine
}

func picoAudioFilename(raw, contentType string) string {
	name := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"))
	// Keep the name from breaking the [audio: ...] annotation that the agent
	// scans for when replacing voice notes with transcriptions.
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '[' || r == ']' {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
		name = "voice"
	}
	name = strings.TrimSuffix(name, filepath.Ext(name))
	if name == "" {
		name = "voice"
	}
	return name + picoAudioExtension(contentType)
}

func picoAudioExtension(contentType string) string {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "audio/webm":
		return ".webm"
	case "audio/ogg":
		return ".ogg"
	case "audio/mp4", "audio/x-m4a":
		return ".m4a"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "audio/flac":
		return ".flac"
	case "audio/aac":
		return ".aac"
	}
	if extensions, err := mime.ExtensionsByType(contentType); err == nil && len(extensions) > 0 {
		return extensions[0]
	}
	return ".bin"
}

func (c *PicoChannel) storeInlineAudioAttachments(
	scope string,
	attachments []picoInlineAudioAttachment,
) ([]string, error) {
	if len(attachments) == 0 {
		return nil, nil
	}

	store := c.GetMediaStore()
	if store == nil {
		// Without a media store there is no transcription pipeline; forward the
		// inline audio payload as-is rather than dropping the user's message.
		refs := make([]string, 0, len(attachments))
		for _, attachment := range attachments {
			refs = append(refs, attachment.DataURL)
		}
		return refs, nil
	}

	refs := make([]string, 0, len(attachments))
	for i, attachment := range attachments {
		data := attachment.Data
		if len(data) == 0 {
			var err error
			_, data, err = decodeInlineAttachmentDataURL(attachment.DataURL)
			if err != nil {
				return nil, fmt.Errorf("attachments[%d]: %w", i, err)
			}
		}
		f, err := mediastore.CreateGeneratedFile(store, "audio-*"+picoAudioExtension(attachment.ContentType))
		if err != nil {
			return nil, fmt.Errorf("create audio attachment: %w", err)
		}
		localPath := f.Name()
		_, writeErr := f.Write(data)
		if closeErr := f.Close(); writeErr == nil {
			writeErr = closeErr
		}
		if writeErr != nil {
			_ = os.Remove(localPath)
			return nil, fmt.Errorf("save audio attachment: %w", writeErr)
		}
		ref, err := store.Store(localPath, mediastore.MediaMeta{
			Filename:      attachment.Filename,
			ContentType:   attachment.ContentType,
			Source:        "pico",
			CleanupPolicy: mediastore.CleanupPolicyDeleteOnCleanup,
		}, scope)
		if err != nil {
			_ = os.Remove(localPath)
			return nil, fmt.Errorf("store audio attachment: %w", err)
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func (c *PicoChannel) storeInlineAttachments(raw any) (files []protocoltypes.Attachment, err error) {
	if raw == nil {
		return nil, nil
	}
	values, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("attachments must be an array")
	}
	if len(values) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(c.workspace) == "" {
		return nil, fmt.Errorf("workspace is unavailable for saving uploaded files")
	}

	// ponytail: uploads persist so their workspace paths stay readable in later turns; add retention if storage growth becomes a concern.
	createdDirs := make([]string, 0, len(values))
	defer func() {
		if err != nil {
			for _, dir := range createdDirs {
				_ = os.RemoveAll(dir)
			}
		}
	}()

	workspace, err := filepath.Abs(c.workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace: %w", err)
	}
	workspace, err = filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace: %w", err)
	}
	artifactDir := filepath.Join(workspace, ".artifacts")
	if err = os.Mkdir(artifactDir, 0o700); err != nil && !os.IsExist(err) {
		return nil, fmt.Errorf("create artifact directory: %w", err)
	}
	artifactDir, err = filepath.EvalSymlinks(artifactDir)
	if err != nil {
		return nil, fmt.Errorf("resolve artifact directory: %w", err)
	}
	if relative, relErr := filepath.Rel(workspace, artifactDir); relErr != nil || !filepath.IsLocal(relative) {
		return nil, fmt.Errorf("artifact directory is outside the workspace")
	}
	uploadDir := filepath.Join(artifactDir, "uploads")
	if err = os.Mkdir(uploadDir, 0o700); err != nil && !os.IsExist(err) {
		return nil, fmt.Errorf("create upload directory: %w", err)
	}
	uploadDir, err = filepath.EvalSymlinks(uploadDir)
	if err != nil {
		return nil, fmt.Errorf("resolve upload directory: %w", err)
	}
	if relative, relErr := filepath.Rel(workspace, uploadDir); relErr != nil || !filepath.IsLocal(relative) {
		return nil, fmt.Errorf("upload directory is outside the workspace")
	}

	for i, value := range values {
		attachment, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("attachments[%d]: attachment must be an object", i)
		}
		kind, _ := attachment["type"].(string)
		kind = strings.ToLower(strings.TrimSpace(kind))
		if kind != "image" && kind != "file" {
			continue
		}
		dataURL, valueErr := inlineImageValue(attachment)
		if valueErr != nil {
			return nil, fmt.Errorf("attachments[%d]: %w", i, valueErr)
		}
		_, data, decodeErr := decodeInlineAttachmentDataURL(dataURL)
		if decodeErr != nil {
			return nil, fmt.Errorf("attachments[%d]: %w", i, decodeErr)
		}

		filename, _ := attachment["filename"].(string)
		filename = filepath.Base(strings.ReplaceAll(strings.TrimSpace(filename), `\`, "/"))
		if filename == "" || filename == "." || filename == ".." || filename == string(filepath.Separator) {
			filename = fmt.Sprintf("attachment-%d", i+1)
		}
		id := uuid.NewString()
		if _, ok := protocol.PicoUploadPath(id, filename); !ok {
			return nil, fmt.Errorf("attachments[%d]: invalid upload filename", i)
		}
		dir := filepath.Join(uploadDir, id)
		if err = os.Mkdir(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create upload directory: %w", err)
		}
		createdDirs = append(createdDirs, dir)
		path := filepath.Join(dir, filename)
		if err = os.WriteFile(path, data, 0o600); err != nil {
			return nil, fmt.Errorf("save uploaded file: %w", err)
		}
		files = append(files, protocoltypes.Attachment{
			Filename: filename,
			Ref:      path,
			Type:     kind,
		})
	}
	return files, nil
}

func parseInlineImageMedia(payload map[string]any) ([]string, error) {
	if len(payload) == 0 {
		return nil, nil
	}

	media, err := parseInlineImageValues(payload["media"])
	if err != nil {
		return nil, err
	}

	attachments, err := parseInlineImageAttachments(payload["attachments"])
	if err != nil {
		return nil, err
	}
	media = append(media, attachments...)

	return media, nil
}

func parseInlineImageValues(raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	switch values := raw.(type) {
	case []any:
		media := make([]string, 0, len(values))
		for i, item := range values {
			value, err := inlineImageValue(item)
			if err != nil {
				return nil, fmt.Errorf("media[%d]: %w", i, err)
			}
			if err := validateInlineImageDataURL(value); err != nil {
				return nil, fmt.Errorf("media[%d]: %w", i, err)
			}
			media = append(media, value)
		}
		return media, nil
	case []string:
		media := make([]string, 0, len(values))
		for i, value := range values {
			value = strings.TrimSpace(value)
			if err := validateInlineImageDataURL(value); err != nil {
				return nil, fmt.Errorf("media[%d]: %w", i, err)
			}
			media = append(media, value)
		}
		return media, nil
	case string:
		value := strings.TrimSpace(values)
		if err := validateInlineImageDataURL(value); err != nil {
			return nil, err
		}
		return []string{value}, nil
	default:
		return nil, fmt.Errorf("media must be a string or array of strings")
	}
}

func parseInlineImageAttachments(raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}

	values, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("attachments must be an array")
	}
	if len(values) > maxInlineAttachments {
		return nil, fmt.Errorf("too many attachments: maximum %d allowed", maxInlineAttachments)
	}

	media := make([]string, 0, len(values))
	for i, item := range values {
		attachment, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("attachments[%d]: attachment must be an object", i)
		}

		attachmentType, _ := attachment["type"].(string)
		attachmentType = strings.ToLower(strings.TrimSpace(attachmentType))
		if attachmentType != "" && attachmentType != "image" && attachmentType != "file" {
			continue
		}

		value, err := inlineImageValue(attachment)
		if err != nil {
			if attachmentType == "image" || attachmentType == "file" {
				return nil, fmt.Errorf("attachments[%d]: %w", i, err)
			}
			continue
		}
		if !strings.HasPrefix(value, "data:") {
			continue
		}
		mimeType, _, err := decodeInlineAttachmentDataURL(value)
		if err != nil {
			return nil, fmt.Errorf("attachments[%d]: %w", i, err)
		}
		if attachmentType == "image" && protocol.PicoAttachmentType(mimeType) != "image" {
			return nil, fmt.Errorf("attachments[%d]: unsupported image format: %s", i, mimeType)
		}
		if attachmentType == "file" && protocol.PicoAttachmentType(mimeType) == "audio" {
			return nil, fmt.Errorf("attachments[%d]: unsupported file format: %s", i, mimeType)
		}
		media = append(media, value)
	}
	return media, nil
}

func inlineImageValue(item any) (string, error) {
	switch value := item.(type) {
	case string:
		value = strings.TrimSpace(value)
		if value == "" {
			return "", fmt.Errorf("image payload is empty")
		}
		return value, nil
	case map[string]any:
		for _, key := range []string{"url", "data_url"} {
			if raw, ok := value[key].(string); ok && strings.TrimSpace(raw) != "" {
				return strings.TrimSpace(raw), nil
			}
		}
		return "", fmt.Errorf("image payload must include url or data_url")
	default:
		return "", fmt.Errorf("image payload must be a string or object")
	}
}

func validateInlineImageDataURL(mediaURL string) error {
	_, _, err := decodeInlineAttachmentDataURL(mediaURL)
	return err
}

func decodeInlineAttachmentDataURL(mediaURL string) (string, []byte, error) {
	if mediaURL == "" {
		return "", nil, fmt.Errorf("attachment payload is empty")
	}
	if !strings.HasPrefix(strings.ToLower(mediaURL), "data:") {
		return "", nil, fmt.Errorf("attachment data URL must start with data:")
	}

	header, data, found := strings.Cut(mediaURL, ",")
	if !found || strings.TrimSpace(data) == "" {
		return "", nil, fmt.Errorf("attachment data URL is malformed")
	}
	lowerHeader := strings.ToLower(header)
	if !strings.Contains(lowerHeader, ";base64") {
		return "", nil, fmt.Errorf("attachment data URL must be base64 encoded")
	}
	mimeType, _, _ := strings.Cut(strings.TrimPrefix(lowerHeader, "data:"), ";")
	mimeType = strings.TrimSpace(mimeType)
	if protocol.PicoAttachmentType(mimeType) == "" {
		return "", nil, fmt.Errorf("unsupported attachment format: %s", mimeType)
	}

	data = strings.TrimSpace(data)
	if base64.StdEncoding.DecodedLen(len(data)) > config.DefaultMaxMediaSize {
		return "", nil, fmt.Errorf("attachment exceeds %d byte limit", config.DefaultMaxMediaSize)
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", nil, fmt.Errorf("invalid base64 attachment data")
	}
	if mimeType == allowedInlinePDFMIMEType && !bytes.HasPrefix(decoded, []byte("%PDF-")) {
		return "", nil, fmt.Errorf("invalid PDF signature")
	}

	return mimeType, decoded, nil
}
