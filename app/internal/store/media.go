package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

var (
	ErrAttachmentTooLarge    = errors.New("attachment exceeds 16 MiB")
	ErrUnsupportedAttachment = errors.New("unsupported attachment format")
)

const maxAttachmentBytes = 16 << 20

func ReadAttachment(path string) (protocol.Attachment, []byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return protocol.Attachment{}, nil, err
	}
	if !info.Mode().IsRegular() {
		return protocol.Attachment{}, nil, errors.New("choose a regular file")
	}
	if info.Size() > maxAttachmentBytes {
		return protocol.Attachment{}, nil, ErrAttachmentTooLarge
	}
	file, err := os.Open(path)
	if err != nil {
		return protocol.Attachment{}, nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxAttachmentBytes+1))
	if err != nil {
		return protocol.Attachment{}, nil, err
	}
	attachment, err := EncodeAttachment(filepath.Base(path), data)
	return attachment, data, err
}

func EncodeAttachment(name string, data []byte) (protocol.Attachment, error) {
	if len(data) > maxAttachmentBytes {
		return protocol.Attachment{}, ErrAttachmentTooLarge
	}
	if len(data) == 0 {
		return protocol.Attachment{}, errors.New("attachment is empty")
	}
	contentType, _, _ := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(name)))
	kind := protocol.PicoAttachmentType(contentType)
	if kind == "" {
		contentType, _, _ = mime.ParseMediaType(http.DetectContentType(data))
		kind = protocol.PicoAttachmentType(contentType)
	}
	if kind == "" || (contentType == "application/pdf" && !bytes.HasPrefix(data, []byte("%PDF-"))) {
		return protocol.Attachment{}, ErrUnsupportedAttachment
	}
	return protocol.Attachment{Type: kind, Filename: name,
		URL: "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data)}, nil
}

// InlineAttachment is also used to preview unsent clipboard and file data.
func InlineAttachment(_ context.Context, address string) ([]byte, error) {
	inline, ok := strings.CutPrefix(address, "data:")
	header, encoded, found := strings.Cut(inline, ",")
	if !ok || !found || !strings.HasSuffix(header, ";base64") || base64.StdEncoding.DecodedLen(len(encoded)) > protocol.MaxStreamFrameBytes {
		return nil, errors.New("invalid inline attachment")
	}
	return base64.StdEncoding.DecodeString(encoded)
}

// AttachmentReader fixes the Gateway at selection time. Call the returned
// reader from a worker so a slow download never stalls a view.
func (s *AppStore) AttachmentReader(ref GatewayRef) func(context.Context, string) ([]byte, error) {
	return func(ctx context.Context, address string) ([]byte, error) {
		if strings.HasPrefix(address, "data:") {
			return InlineAttachment(ctx, address)
		}
		if address == "" {
			return nil, errors.New("attachment data is unavailable")
		}
		g, work, release, err := s.connection(ctx, ref)
		if err != nil {
			return nil, err
		}
		defer release()
		return g.Media(work, address)
	}
}
