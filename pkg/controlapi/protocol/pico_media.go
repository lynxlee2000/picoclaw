package protocol

import (
	"net/url"
	"path/filepath"
	"strings"

	"github.com/sipeed/picoclaw/pkg/media/upload"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

const (
	PicoUploadsDirectory = upload.Directory
	PicoUploadsRoute     = "/v1/workspace/uploads/"
	PicoMediaRoute       = "/pico/media/"
)

// PicoMediaURL converts a persisted media:// reference into a Gateway-relative URL.
func PicoMediaURL(ref string) string {
	id := transcript.MediaID(ref)
	if id == "" {
		return ""
	}
	return PicoMediaRoute + url.PathEscape(id)
}

func PicoUploadPath(id, name string) (string, bool) {
	return upload.Path(id, name)
}

func PicoUploadURL(path string) string {
	id, name, ok := upload.Parts(path)
	if !ok {
		return ""
	}
	return PicoUploadsRoute + id + "/" + url.PathEscape(name)
}

// NormalizeUploads upgrades the legacy history footer exactly once. An
// explicit empty attachment list marks literal text and must survive a round trip.
func (m *Message) NormalizeUploads() {
	if m.Role != "user" || m.Attachments != nil {
		return
	}
	body, files := upload.Legacy(m.Content)
	m.Content = body
	m.Attachments = make([]Attachment, 0, len(files))
	for _, file := range files {
		m.Attachments = append(
			m.Attachments,
			Attachment{Type: file.Type, Filename: file.Filename, URL: PicoUploadURL(file.Path)},
		)
	}
}

// AttachmentKind classifies stored and live media for display. Uploads
// are separately restricted to the MIME types accepted by the Gateway.
func AttachmentKind(filename, contentType string) string {
	contentType = strings.ToLower(strings.TrimSpace(contentType))
	filename = strings.ToLower(strings.TrimSpace(filename))

	switch {
	case strings.HasPrefix(contentType, "image/"):
		return "image"
	case strings.HasPrefix(contentType, "audio/"):
		return "audio"
	case strings.HasPrefix(contentType, "video/"):
		return "video"
	}

	switch ext := filepath.Ext(filename); ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg":
		return "image"
	case ".mp3", ".wav", ".ogg", ".m4a", ".flac", ".aac", ".wma", ".opus":
		return "audio"
	case ".mp4", ".avi", ".mov", ".webm", ".mkv":
		return "video"
	default:
		return "file"
	}
}

// PicoAttachmentType returns the message.send attachment type for an accepted MIME type.
func PicoAttachmentType(mimeType string) string {
	switch mimeType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
		return "image"
	case "audio/webm", "audio/ogg", "audio/mp4", "audio/mpeg", "audio/wav", "audio/x-wav",
		"audio/flac", "audio/aac", "audio/x-m4a":
		return "audio"
	case "application/pdf",
		"application/yaml",
		"application/json",
		"application/xml",
		"application/toml",
		"application/sql":
		return "file"
	}
	if strings.HasPrefix(mimeType, "text/") {
		return "file"
	}
	return ""
}
