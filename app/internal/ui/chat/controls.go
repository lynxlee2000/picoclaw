package chat

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/voice"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
)

func actionButton(c *ui.Context, icon, label string, size float32, danger, disabled bool) bool {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(icon)).Label(label).Tooltip(label).KeepFocus().Disabled(disabled).Size(size, size).Radius(size / 2).Center()
	color := t.TextMuted
	if !disabled && (b.Hovered() || b.Focused()) {
		b.Background(t.SurfacePressed)
		color = t.Text
	}
	if danger && !disabled {
		color = t.Danger
	}
	b.Children(func() { icons.Draw(c, icon, t.Space(5), color) })
	return b.Clicked()
}

func (p *Pane) stopButton(c *ui.Context, l locales.Messages, size float32) {
	input := p.input
	if !actionButton(c, "stop", l.ChatStop(), size, true, input.stopping) {
		return
	}
	input.stopping = true
	result := p.store.StopActiveSession()
	go func() {
		r := <-result
		p.dispatch(func() {
			input.stopping = false
			if p.ctx.Err() == nil && p.input == input && r.Err != nil {
				input.setProblem(l.ChatStopFailed())
			}
		})
	}()
}

type recordFunc func(context.Context, <-chan struct{}, func()) ([]byte, error)

func defaultRecorder() recordFunc {
	if voice.Available {
		return voice.Record
	}
	return nil
}

type recording struct {
	provider, test string
	ctx            context.Context
	audio          []byte
	problem        string
	cancel         context.CancelFunc
	finish         chan struct{}
	active         bool
	started        time.Time
}

// CancelRecording runs on the UI thread. Ignore late callbacks from an old
// permission prompt or device, even after returning to the same conversation.
func (p *Pane) CancelRecording() {
	if r := p.recording; r != nil {
		p.recording = nil
		r.cancel()
	}
}

func (p *Pane) startRecording(l locales.Messages, provider, test string) {
	ctx, cancel := context.WithCancel(p.ctx)
	finish := make(chan struct{})
	r := &recording{ctx: ctx, cancel: cancel, finish: finish, provider: provider, test: test}
	p.recording = r
	if test == "" {
		p.input.setProblem("")
	}
	record := p.record
	go func() {
		data, err := record(ctx, finish, func() {
			p.dispatch(func() {
				if p.recording == r {
					r.active = true
					if !p.frameNow.IsZero() {
						r.started = p.frameNow
					}
				}
			})
		})
		micOK := test == "mic" && microphoneSignal(data)
		p.dispatch(func() {
			if p.recording != r || p.ctx.Err() != nil {
				return
			}
			if err == nil && len(data) > 0 {
				if test == "mic" {
					p.CancelRecording()
					if p.speech != nil {
						p.speech.result = l.SpeechMicQuiet()
						if micOK {
							p.speech.result = l.SpeechMicOK()
						}
					}
					return
				}
				r.audio = data
				p.transcribe(r, l)
				return
			}
			p.CancelRecording()
			problem := l.ChatRecordFailed()
			if errors.Is(err, voice.ErrPermission) {
				problem = l.ChatMicDenied()
			}
			if test != "" {
				if p.speech != nil {
					p.speech.problem = problem
				}
			} else {
				p.input.setProblem(problem)
			}
		})
	}()
}

// The microphone test never uploads the recording. Look for a signal
// above the noise floor, independently of speech recognition.
func microphoneSignal(recording []byte) bool {
	pcm := wav.PCM16(recording)
	for i := 0; i < len(pcm); i += 2 {
		if v := int16(binary.LittleEndian.Uint16(pcm[i:])); v > 128 || v < -128 {
			return true
		}
	}
	return false
}

// Keep the recording in memory for explicit retries. A cancelled or replaced
// recording must never insert its result into the current draft.
func (p *Pane) transcribe(r *recording, l locales.Messages) {
	r.problem = ""
	p.store.Transcribe(r.ctx, p.gateway, r.audio, r.provider, func(text string, problem store.SpeechProblem) {
		if p.recording != r {
			return
		}
		if problem != store.SpeechOK {
			r.problem = speechError(l, problem, l.ChatTranscriptionFailed())
			return
		}
		p.CancelRecording()
		if r.test != "" {
			if p.speech != nil {
				p.speech.result = text
			}
		} else {
			p.input.InsertDictation(text)
		}
	})
}

func (p *Pane) recordingControls(c *ui.Context, l locales.Messages, size float32) {
	r := p.recording
	if actionButton(c, "x", l.ChatCancelRecording(), size, false, false) {
		p.CancelRecording()
		return
	}
	if r.audio != nil {
		if r.problem != "" {
			if ui.Button(c, l.ChatRetry()).KeepFocus().Clicked() {
				p.transcribe(r, l)
			}
		} else {
			ui.Text(c, l.ChatTranscribing()).TextColor(c.Theme().TextMuted).Role(ui.RoleStatus)
		}
		return
	}
	status := l.ChatMicStarting()
	if r.active {
		if r.started.IsZero() {
			r.started = c.Now()
		}
		elapsed := max(0, int(c.Now().Sub(r.started)/time.Second))
		status = l.ChatRecording(fmt.Sprintf("%02d:%02d", elapsed/60, elapsed%60))
		c.After(time.Second)
	}
	ui.Text(c, status).TextColor(c.Theme().Danger).SingleLine().Ellipsis("…").MinWidth(0)
	label := l.ChatFinishRecording()
	if r.test == "mic" {
		label = l.SpeechTestDone()
	}
	if r.active && actionButton(c, "check", label, size, false, r.finish == nil) {
		close(r.finish)
		r.finish = nil
	}
}
