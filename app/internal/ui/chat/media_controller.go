package chat

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/mp3"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/attachment"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

const (
	maxImageLoads   = 2
	maxCachedImages = 12
	maxVideoLoads   = 1
	maxCachedVideos = 4
	maxSentDrafts   = 64
)

type mediaImageEntry struct {
	retained bool
	lastUsed uint64
	loading  bool
	failed   bool
	picture  attachment.Picture
	cancel   context.CancelFunc
}

type audioPlayer interface {
	Play()
	Pause()
	Close()
	Playing() bool
	Position() time.Duration
	Duration() time.Duration
	OnEnd(func()) func()
}

type activeAudio struct {
	url     string
	loading bool
	failed  bool
	player  audioPlayer
	cancel  context.CancelFunc
}

type audioSnapshot struct {
	loading, failed, playing bool
	pos, dur                 time.Duration
}

type mediaVideoEntry struct {
	retained       bool
	lastUsed       uint64
	loading        bool
	failed         bool
	active         bool
	holdFirstFrame bool
	atPoster       bool
	player         *ui.VideoPlayer
	cancel         context.CancelFunc
}

type videoSnapshot struct {
	loading, failed, active bool
	player                  *ui.VideoPlayer
}

// mediaController encapsulates off-thread image/video poster decoding, active
// audio/video playback, and file saving for a single Pane.
type mediaController struct {
	images        map[string]*mediaImageEntry
	visible       []string
	loading       int
	frame         uint64
	videos        map[string]*mediaVideoEntry
	visibleVideos []string
	videoLoading  int
	videoFrame    uint64
	audio         *activeAudio
	openAudio     func([]byte) (audioPlayer, error)
	openVideo     func([]byte) (*ui.VideoPlayer, error)
}

func defaultOpenAudio(data []byte) (audioPlayer, error) {
	return audio.OpenStream(bytes.NewReader(data))
}

func (m *mediaController) image(url string) *mediaImageEntry {
	return m.images[url]
}

func (m *mediaController) audioState(url string) audioSnapshot {
	if m.audio == nil || m.audio.url != url {
		return audioSnapshot{}
	}
	snap := audioSnapshot{loading: m.audio.loading, failed: m.audio.failed}
	if m.audio.player != nil {
		snap.playing = m.audio.player.Playing()
		snap.pos = m.audio.player.Position()
		snap.dur = m.audio.player.Duration()
	}
	return snap
}

func (m *mediaController) videoOpener() func([]byte) (*ui.VideoPlayer, error) {
	if m.openVideo != nil {
		return m.openVideo
	}
	return attachment.OpenVideo
}

func (m *mediaController) videoState(url string) videoSnapshot {
	v := m.videos[url]
	if v == nil {
		return videoSnapshot{}
	}
	return videoSnapshot{
		loading: v.loading,
		failed:  v.failed,
		active:  v.active,
		player:  v.player,
	}
}

func (m *mediaController) clear() {
	for _, entry := range m.images {
		if entry != nil {
			if entry.cancel != nil {
				entry.cancel()
			}
			entry.picture.Close()
		}
	}
	clear(m.images)
	m.stopAudio()
	m.clearVideos()
}

func (m *mediaController) stopAudio() {
	if a := m.audio; a != nil {
		m.audio = nil
		if a.cancel != nil {
			a.cancel()
		}
		if a.player != nil {
			a.player.Close()
		}
	}
}

func (m *mediaController) clearVideos() {
	for _, entry := range m.videos {
		if entry != nil {
			if entry.cancel != nil {
				entry.cancel()
			}
			if entry.player != nil {
				entry.player.Close()
			}
		}
	}
	clear(m.videos)
	m.visibleVideos = m.visibleVideos[:0]
}

func (m *mediaController) dropVideo(address string) {
	if e := m.videos[address]; e != nil {
		if e.cancel != nil {
			e.cancel()
		}
		if e.player != nil {
			e.player.Close()
		}
	}
	delete(m.videos, address)
}

func (m *mediaController) pauseVideos() {
	m.pauseOtherVideos("")
}

func (m *mediaController) pauseAll() {
	m.pauseVideos()
	if a := m.audio; a != nil {
		if a.loading {
			m.stopAudio()
		} else if a.player != nil && a.player.Playing() {
			a.player.Pause()
		}
	}
}

func (m *mediaController) pauseOtherVideos(keep string) {
	for address, entry := range m.videos {
		if entry == nil || address == keep {
			continue
		}
		if entry.player != nil && entry.player.Playing() {
			entry.player.Pause()
		}
		if entry.loading && entry.active {
			entry.active = false
		}
	}
}

// settleVideoPosters pauses preloaded poster videos as soon as their first frame
// has been decoded and displayed by ui.Video, holding frame 0 as a cover.
func (m *mediaController) settleVideoPosters() {
	for _, entry := range m.videos {
		if entry == nil || !entry.holdFirstFrame || entry.active || entry.player == nil {
			continue
		}
		if entry.player.Ready() {
			entry.holdFirstFrame = false
			entry.atPoster = true
			entry.player.Pause()
		}
	}
}

// Retain only assets still referenced by the current snapshot. In particular,
// a /clear changes neither the conversation nor its Gateway identity.
func (m *mediaController) sync(p *Pane, snapshot store.Snapshot) {
	if len(m.images) == 0 && len(m.videos) == 0 && m.audio == nil && len(p.ui.sent) == 0 {
		return
	}
	for _, entry := range m.images {
		entry.retained = false
	}
	for _, entry := range m.videos {
		entry.retained = false
	}
	audioPresent := false
	kept := 0
	for i := len(snapshot.Messages) - 1; i >= 0; i-- {
		row := snapshot.Messages[i]
		if row.Kind == "user" {
			if cached, ok := p.ui.sent[row.ID]; ok && kept < maxSentDrafts {
				cached.retained = true
				p.ui.sent[row.ID] = cached
				kept++
			}
			continue
		}
		for _, file := range messageAttachments(*row) {
			if entry := m.images[file.URL]; entry != nil {
				entry.retained = true
			}
			if entry := m.videos[file.URL]; entry != nil {
				entry.retained = true
			}
			if m.audio != nil && m.audio.url == file.URL {
				audioPresent = true
			}
		}
	}
	for id, cached := range p.ui.sent {
		if !cached.retained {
			closePreviews(cached.previews)
			delete(p.ui.sent, id)
			continue
		}
		cached.retained = false
		p.ui.sent[id] = cached
	}
	for address, entry := range m.images {
		if !entry.retained {
			m.dropImage(address)
		}
	}
	for address, entry := range m.videos {
		if !entry.retained {
			m.dropVideo(address)
		}
	}
	if m.audio != nil && !audioPresent {
		m.stopAudio()
	}
}

// ui.ListState.Visible uses the last committed layout. The next pass picks
// up any scroll or reflow. The authenticated Gateway reader also handles
// inline images and keeps credentials scoped to this connection.
func (m *mediaController) showImages(p *Pane, rows []timelineRow, first, last int) {
	m.frame++
	var pending [maxCachedImages]string
	n := 0
	for i := max(first, 0); i <= last && i < len(rows) && n < len(pending); i++ {
		if rows[i].message == nil || rows[i].message.Kind == "user" {
			continue
		}
		for _, file := range rows[i].message.Media {
			if file.Type != "image" || file.URL == "" {
				continue
			}
			if entry := m.images[file.URL]; entry != nil {
				entry.lastUsed = m.frame
			} else if !slices.Contains(pending[:n], file.URL) {
				pending[n] = file.URL
				n++
				if n == len(pending) {
					break
				}
			}
		}
	}
	for url, entry := range m.images {
		if entry.loading && entry.lastUsed != m.frame {
			m.dropImage(url)
		}
	}
	m.visible = append(m.visible[:0], pending[:n]...)
	m.pumpImages(p)
}

func (m *mediaController) pumpImages(p *Pane) {
	for _, address := range m.visible {
		if m.loading >= maxImageLoads {
			break
		}
		if entry := m.images[address]; entry == nil {
			m.fetchImage(p, address)
		}
	}
}

func (m *mediaController) dropImage(address string) {
	if e := m.images[address]; e != nil {
		if e.cancel != nil {
			e.cancel()
		}
		e.picture.Close()
	}
	delete(m.images, address)
}

func (m *mediaController) fetchImage(p *Pane, address string) {
	if address == "" || p.ctx.Err() != nil {
		return
	}
	if m.images == nil {
		m.images = make(map[string]*mediaImageEntry)
	}
	m.dropImage(address)
	if m.loading >= maxImageLoads {
		return
	}
	if len(m.images) >= maxCachedImages {
		var victim string
		oldest := m.frame
		for url, entry := range m.images {
			if entry.lastUsed < oldest {
				victim, oldest = url, entry.lastUsed
			}
		}
		if victim == "" {
			return
		}
		m.dropImage(victim)
	}
	ctx, cancel := context.WithCancel(p.ctx)
	entry := &mediaImageEntry{loading: true, cancel: cancel, lastUsed: m.frame}
	m.images[address] = entry
	m.loading++
	read := p.store.AttachmentReader(p.gateway)
	edge := 1024
	if p.phone {
		edge = 768
	}
	go func() {
		data, err := read(ctx, address)
		var picture attachment.Picture
		if err == nil && ctx.Err() == nil {
			picture, err = attachment.DecodePicture(data, edge)
		}
		p.dispatch(func() {
			// A canceled decode still occupies its slot until the worker returns.
			m.loading--
			defer cancel()
			if ctx.Err() == nil && m.images[address] == entry {
				entry.loading, entry.failed = false, err != nil
				entry.picture, entry.cancel = picture, nil
			} else {
				picture.Close()
			}
			m.pumpImages(p)
		})
	}()
}

func (m *mediaController) toggleAudio(p *Pane, address string) {
	if address == "" {
		return
	}
	if a := m.audio; a != nil && a.url == address && !a.failed {
		if a.loading {
			return
		}
		if a.player != nil {
			if a.player.Playing() {
				a.player.Pause()
			} else {
				a.player.Play()
			}
			return
		}
	}
	m.stopAudio()
	m.pauseVideos()
	ctx, cancel := context.WithCancel(p.ctx)
	state := &activeAudio{url: address, loading: true, cancel: cancel}
	m.audio = state
	read := p.store.AttachmentReader(p.gateway)
	conv := p.current
	open := m.openAudio
	if open == nil {
		open = defaultOpenAudio
	}
	go func() {
		data, err := read(ctx, address)
		var player audioPlayer
		if err == nil {
			player, err = open(data)
		}
		p.dispatch(func() {
			defer cancel()
			if ctx.Err() != nil || p.ctx.Err() != nil || p.current != conv || m.audio != state {
				if player != nil {
					player.Close()
				}
				return
			}
			state.loading = false
			state.cancel = nil
			if err != nil {
				state.failed = true
				return
			}
			state.player = player
			player.OnEnd(func() {
				p.dispatch(func() {})
			})
			player.Play()
		})
	}()
}

func (m *mediaController) showVideos(p *Pane, rows []timelineRow, first, last int) {
	m.videoFrame++
	var pending [maxCachedVideos]string
	n := 0
	for i := max(first, 0); i <= last && i < len(rows) && n < len(pending); i++ {
		if rows[i].message == nil || rows[i].message.Kind == "user" {
			continue
		}
		for _, file := range messageAttachments(*rows[i].message) {
			if !isVideoAttachment(file) || file.URL == "" {
				continue
			}
			if entry := m.videos[file.URL]; entry != nil {
				entry.lastUsed = m.videoFrame
			} else if !slices.Contains(pending[:n], file.URL) {
				pending[n] = file.URL
				n++
				if n == len(pending) {
					break
				}
			}
		}
	}
	for url, entry := range m.videos {
		if entry.lastUsed == m.videoFrame {
			continue
		}
		if entry.loading && !entry.active {
			m.dropVideo(url)
		} else if !entry.active && entry.player != nil && entry.player.Playing() {
			entry.player.Pause()
		}
	}
	m.visibleVideos = append(m.visibleVideos[:0], pending[:n]...)
	m.pumpVideos(p)
}

func (m *mediaController) pumpVideos(p *Pane) {
	for _, address := range m.visibleVideos {
		if m.videoLoading >= maxVideoLoads {
			break
		}
		if entry := m.videos[address]; entry == nil {
			m.fetchVideo(p, address, false)
		}
	}
}

func (m *mediaController) fetchVideo(p *Pane, address string, active bool) {
	if address == "" || p.ctx.Err() != nil {
		return
	}
	if m.videos == nil {
		m.videos = make(map[string]*mediaVideoEntry)
	}
	m.dropVideo(address)
	if !active && m.videoLoading >= maxVideoLoads {
		return
	}
	if len(m.videos) >= maxCachedVideos {
		var victim string
		oldest := m.videoFrame
		for url, entry := range m.videos {
			if entry.active && entry.player != nil && entry.player.Playing() {
				continue
			}
			if entry.lastUsed <= oldest {
				victim, oldest = url, entry.lastUsed
			}
		}
		if victim == "" {
			return
		}
		m.dropVideo(victim)
	}
	ctx, cancel := context.WithCancel(p.ctx)
	entry := &mediaVideoEntry{
		loading:  true,
		active:   active,
		cancel:   cancel,
		lastUsed: m.videoFrame,
	}
	m.videos[address] = entry
	m.videoLoading++
	read := p.store.AttachmentReader(p.gateway)
	conv := p.current
	open := m.videoOpener()
	go func() {
		data, err := read(ctx, address)
		var player *ui.VideoPlayer
		if err == nil && ctx.Err() == nil {
			player, err = open(data)
		}
		p.dispatch(func() {
			m.videoLoading--
			defer cancel()
			if ctx.Err() != nil || p.ctx.Err() != nil || p.current != conv || m.videos[address] != entry {
				if player != nil {
					player.Close()
				}
				m.pumpVideos(p)
				return
			}
			entry.loading = false
			entry.cancel = nil
			if err != nil {
				if player != nil {
					player.Close()
				}
				entry.failed = true
				m.pumpVideos(p)
				return
			}
			entry.player = player
			if !entry.active {
				player.SetMuted(true)
				if player.Ready() {
					player.Pause()
					entry.atPoster = true
				} else {
					entry.holdFirstFrame = true
				}
			}
			m.pumpVideos(p)
		})
	}()
}

func (m *mediaController) playVideo(p *Pane, address string) {
	if address == "" || p.ctx.Err() != nil {
		return
	}
	m.stopAudio()
	m.pauseOtherVideos(address)
	if entry := m.videos[address]; entry != nil && !entry.failed {
		entry.lastUsed = m.videoFrame
		if entry.loading {
			entry.active = true
			entry.holdFirstFrame = false
			return
		}
		if entry.player != nil && entry.player.Err() == nil {
			if !entry.active {
				entry.active = true
				entry.holdFirstFrame = false
				if entry.atPoster {
					entry.atPoster = false
					entry.player.Seek(0)
				}
				entry.player.SetMuted(false)
				entry.player.Play()
				return
			}
			if entry.player.Playing() {
				entry.player.Pause()
			} else {
				entry.player.Play()
			}
			return
		}
	}
	m.fetchVideo(p, address, true)
}

func (m *mediaController) save(p *Pane, file protocol.Attachment, l locales.Messages) {
	if p.SaveFile == nil || file.URL == "" {
		return
	}
	name := strings.TrimSpace(file.Filename)
	if name == "" {
		name = filepath.Base(file.URL)
	}
	if name == "" || name == "." || name == "/" {
		name = "download"
	}
	saveFn := p.SaveFile
	read := p.store.AttachmentReader(p.gateway)
	title := l.ChatSaveFileTitle()
	ctx := p.ctx
	go func() {
		target, err := saveFn(title, name)
		if err != nil {
			p.dispatch(func() {
				if ctx.Err() == nil {
					p.notify(l.ChatSaveFailed(name))
				}
			})
			return
		}
		if strings.TrimSpace(target) == "" {
			return
		}
		data, err := read(ctx, file.URL)
		if err == nil {
			err = os.WriteFile(target, data, 0o644)
		}
		p.dispatch(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				p.notify(l.ChatSaveFailed(name))
			} else {
				p.notify(l.ChatSavedFile(filepath.Base(target)))
			}
		})
	}()
}

func (m *mediaController) share(p *Pane, file protocol.Attachment, text string, l locales.Messages) {
	ctx := p.ctx
	if file.URL == "" {
		if text != "" {
			go func() {
				if err := mygo.Share(mygo.ShareOptions{Text: text}); err != nil {
					p.dispatch(func() {
						if ctx.Err() == nil {
							p.notify(l.ChatPreviewUnavailable())
						}
					})
				}
			}()
		}
		return
	}
	name := strings.TrimSpace(file.Filename)
	if name == "" {
		name = filepath.Base(file.URL)
	}
	if name == "" || name == "." || name == "/" {
		name = "attachment"
	}
	read := p.store.AttachmentReader(p.gateway)
	go func() {
		data, err := read(ctx, file.URL)
		if err != nil {
			p.dispatch(func() {
				if ctx.Err() == nil {
					p.notify(l.ChatPreviewUnavailable())
				}
			})
			return
		}
		dir, err := os.MkdirTemp("", "picobot-share-*")
		if err != nil {
			p.dispatch(func() {
				if ctx.Err() == nil {
					p.notify(l.ChatSaveFailed(name))
				}
			})
			return
		}
		path := filepath.Join(dir, filepath.Base(name))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			_ = os.RemoveAll(dir)
			p.dispatch(func() {
				if ctx.Err() == nil {
					p.notify(l.ChatSaveFailed(name))
				}
			})
			return
		}
		if err := mygo.Share(mygo.ShareOptions{Text: text, Files: []string{path}}); err != nil {
			_ = os.RemoveAll(dir)
			p.dispatch(func() {
				if ctx.Err() == nil {
					p.notify(l.ChatSaveFailed(name))
				}
			})
			return
		}
		time.AfterFunc(2*time.Minute, func() { _ = os.RemoveAll(dir) })
	}()
}
