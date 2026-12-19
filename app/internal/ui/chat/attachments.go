package chat

import (
	"bytes"
	"context"
	"errors"
	"image"
	"math"
	"mime"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/attachment"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type draftAttachment struct {
	protocol.Attachment
	preview attachment.Preview
}

type attachmentSource struct {
	path, name string
	clipboard  func() ([]byte, error)
}

func fileSource(path string) attachmentSource {
	return attachmentSource{path: path, name: filepath.Base(path)}
}

func (s attachmentSource) read() (protocol.Attachment, []byte, error) {
	if s.clipboard == nil {
		return store.ReadAttachment(s.path)
	}
	data, err := s.clipboard()
	if err != nil {
		return protocol.Attachment{}, nil, err
	}
	file, err := store.EncodeAttachment(s.name, data)
	return file, data, err
}

type attachmentLoad func(budget int) ([]draftAttachment, string)

const maxInlinePasteRunes = 4000
const pastedTextFilename = "pasted-text.txt"

func (p *Pane) attachmentButton(c *ui.Context, l locales.Messages, size float32, disabled bool) {
	if actionButton(c, "paperclip", l.ChatAttachFiles(), size, false, disabled || p.PickFiles == nil).Clicked() {
		pick := p.PickFiles
		p.queueAttachments(p.input, func(budget int) ([]draftAttachment, string) {
			paths, err := pick(l.ChatAttachFiles())
			if err != nil {
				return nil, l.ChatFilePickerFailed()
			}
			sources := make([]attachmentSource, 0, len(paths))
			for _, path := range paths {
				sources = append(sources, fileSource(path))
			}
			return readAttachments(sources, budget, l)
		})
	}
}

func (p *Pane) pasteAttachments(svc ui.Services, input *draft, l locales.Messages) bool {
	var sources []attachmentSource
	data := svc.ReadClipboardData(transfer.FileList, transfer.URIList, transfer.PNG, transfer.Text)
	for _, item := range data.Items() {
		paths, _ := transfer.New(item).Files()
		for _, path := range paths {
			sources = append(sources, fileSource(path))
		}
		if len(paths) == 0 && slices.Contains(item.Formats(), transfer.PNG) {
			sources = append(sources, attachmentSource{
				name:      l.ChatPastedImage(),
				clipboard: func() ([]byte, error) { return item.Read(transfer.PNG) },
			})
		}
	}
	if len(sources) == 0 {
		pasted, err := data.Read(transfer.Text)
		if err != nil || len(pasted) <= maxInlinePasteRunes || utf8.RuneCount(pasted) <= maxInlinePasteRunes {
			return false
		}
		sources = append(sources, attachmentSource{
			name:      pastedTextFilename,
			clipboard: func() ([]byte, error) { return pasted, nil },
		})
	}
	p.queueAttachments(input, func(budget int) ([]draftAttachment, string) {
		return readAttachments(sources, budget, l)
	})
	return true
}

func (p *Pane) queueAttachments(input *draft, load attachmentLoad) {
	input.setProblem("")
	input.attachmentLoads = append(input.attachmentLoads, load)
	if len(input.attachmentLoads) == 1 {
		p.loadAttachments(input)
	}
}

// Process pastes in order and keep picker results with the draft that requested them.
func (p *Pane) loadAttachments(input *draft) {
	load := input.attachmentLoads[0]
	budget := protocol.MaxStreamFrameBytes
	for _, file := range input.attachments {
		budget -= len(file.URL) + len(file.Filename)
	}
	go func() {
		files, problem := load(budget)
		p.dispatch(func() {
			if p.ctx.Err() != nil {
				closeDraftAttachments(files)
				return
			}
			input.attachmentLoads = slices.Delete(input.attachmentLoads, 0, 1)
			if len(files) > 0 {
				for i := range files {
					input.attachmentSerial++
					files[i].preview.Key = input.attachmentSerial
				}
				input.attachments = append(input.attachments, files...)
				input.attachmentScroll.X = math.MaxFloat32
			}
			if problem != "" {
				input.setProblem(problem)
			}
			if len(input.attachmentLoads) != 0 {
				p.loadAttachments(input)
			}
		})
	}()
}

func readAttachments(sources []attachmentSource, budget int, l locales.Messages) ([]draftAttachment, string) {
	var files []draftAttachment
	var problem string
	for _, source := range sources {
		file, data, err := source.read()
		name := source.name
		size := len(file.URL) + len(file.Filename)
		switch {
		case errors.Is(err, store.ErrAttachmentTooLarge):
			problem = l.ChatAttachmentTooLarge(name)
		case errors.Is(err, store.ErrUnsupportedAttachment):
			problem = l.ChatAttachmentUnsupported(name)
		case err != nil:
			problem = l.ChatAttachmentUnreadable(name)
		case size >= budget:
			problem = l.ChatAttachmentsTooLarge()
		default:
			preview := attachmentPlaceholder(file, l)
			if file.Type == "image" {
				if source.path == "" {
					if _, format, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || format != "png" {
						problem = l.ChatAttachmentUnreadable(name)
						continue
					}
				}
				// Keep thumbnails cheap even if a compressed image expands dramatically.
				if picture, err := attachment.DecodePicture(data, 128); err == nil {
					preview = attachment.Thumbnail(file.Filename, picture)
				}
			}
			preview.Load = attachmentLoader(file, store.InlineAttachment, attachment.OpenVideo)
			budget -= size
			files = append(files, draftAttachment{Attachment: file, preview: preview})
		}
	}
	return files, problem
}

func (d *draft) attachmentPreviews(c *ui.Context, l locales.Messages, open func(attachment.Preview)) {
	if remove := attachment.Strip(c, d.previews(), attachment.Options{
		Scroll: &d.attachmentScroll, RemoveLabel: l.ChatRemoveAttachment, RemovalDisabled: d.sending,
		OnOpen: open,
	}); remove >= 0 {
		d.attachments[remove].preview.Close()
		d.attachments = slices.Delete(d.attachments, remove, remove+1)
		d.setProblem("")
	}
}

func closeDraftAttachments(files []draftAttachment) {
	for _, f := range files {
		f.preview.Close()
	}
}

func closePreviews(previews []attachment.Preview) {
	for _, p := range previews {
		p.Close()
	}
}

func (d *draft) previews() []attachment.Preview {
	items := make([]attachment.Preview, len(d.attachments))
	for i, file := range d.attachments {
		items[i] = file.preview
	}
	return items
}

func isVideoAttachment(file protocol.Attachment) bool {
	if strings.EqualFold(strings.TrimSpace(file.Type), "video") {
		return true
	}
	return file.Type == "file" && protocol.AttachmentKind(file.Filename, file.ContentType) == "video"
}

func attachmentPlaceholder(file protocol.Attachment, l locales.Messages) attachment.Preview {
	switch {
	case file.Type == "image":
		return attachment.Placeholder(file.Filename, "image", "")
	case isVideoAttachment(file):
		return attachment.Placeholder(firstNonEmpty(file.Filename, l.ChatVideoAttachment()), "video", "")
	case file.Filename == pastedTextFilename:
		return attachment.Placeholder(l.ChatLongText(), "file", l.ChatLongText())
	default:
		return attachment.Placeholder(file.Filename, "file", "")
	}
}

func attachmentLoader(file protocol.Attachment, read func(context.Context, string) ([]byte, error), openVideo func([]byte) (*ui.VideoPlayer, error)) func(context.Context) (attachment.Content, error) {
	isVideo := isVideoAttachment(file)
	if file.Type != "image" && !isVideo {
		contentType, _, _ := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(file.Filename)))
		if contentType == "" && file.ContentType != "" {
			contentType, _, _ = mime.ParseMediaType(file.ContentType)
		}
		if inline, ok := strings.CutPrefix(file.URL, "data:"); ok {
			header, _, _ := strings.Cut(inline, ",")
			contentType, _, _ = strings.Cut(header, ";")
		}
		if file.Type != "file" || protocol.PicoAttachmentType(contentType) != "file" || contentType == "application/pdf" {
			return nil
		}
	}
	if isVideo && file.URL == "" {
		return nil
	}
	return func(ctx context.Context) (attachment.Content, error) {
		data, err := read(ctx, file.URL)
		if err != nil {
			return attachment.Content{}, err
		}
		if file.Type == "image" {
			picture, err := attachment.DecodePicture(data, 2560)
			return attachment.Content{Picture: picture}, err
		}
		if isVideo {
			if openVideo == nil {
				openVideo = attachment.OpenVideo
			}
			player, err := openVideo(data)
			if err != nil {
				return attachment.Content{}, err
			}
			if ctx.Err() != nil {
				player.Close()
				return attachment.Content{}, ctx.Err()
			}
			return attachment.Content{Video: player}, nil
		}
		if !utf8.Valid(data) {
			return attachment.Content{}, errors.New("attachment is not UTF-8 text")
		}
		return attachment.Content{Text: string(data)}, nil
	}
}
