package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/voice"
	"github.com/sipeed/picoclaw/app/locales"
)

func actionButtonWithTooltip(c *ui.Context, icon, label, tooltip string, size float32, danger, disabled bool) ui.Element {
	t := c.Theme()
	b := message.ActionFocus(ui.ButtonBase(c.Key(icon)).Label(label).Tooltip(tooltip)).Disabled(disabled).
		Size(size, size).Radius(size / 2).Center().Background(ui.Transparent).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	color := t.TextMuted
	if !disabled && (b.Hovered() || b.Focused()) {
		b.Background(t.SurfacePressed)
		color = t.Text
	}
	if danger && !disabled {
		color = t.Danger
	}
	b.Children(func() {
		glyph := icons.Draw(c, icon, t.Space(5), color)
		if !disabled {
			motion.PressScale(b, glyph, 0.86)
		}
	})
	return b
}

func actionButton(c *ui.Context, icon, label string, size float32, danger, disabled bool) ui.Element {
	return actionButtonWithTooltip(c, icon, label, label, size, danger, disabled)
}

func spinnerButton(c *ui.Context, label string, size float32) ui.Element {
	t := c.Theme()
	b := message.ActionFocus(ui.ButtonBase(c.Key("voice-busy")).Label(label).Tooltip(label)).Disabled(true).Size(size, size).Radius(size / 2).Center()
	b.Children(func() { loading.Wave(c, loading.Options{Size: t.Space(4.5), Color: t.TextMuted}) })
	return b
}

func (p *Pane) stopButton(c *ui.Context, l locales.Messages, size float32) {
	input := p.input
	if !actionButton(c, "stop", l.ChatStop(), size, true, input.stopping).Clicked() {
		return
	}
	input.stopping = true
	result := p.store.StopTurn(p.snapshot.CurrentTurnID)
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

type recordFunc func(context.Context, <-chan struct{}, func(), func(float32)) ([]byte, error)

func defaultRecorder() recordFunc {
	if voice.Available {
		return voice.Record
	}
	return nil
}

type recording struct {
	provider, selection string
	ctx                 context.Context
	audio               []byte
	cancel              context.CancelFunc
	finish              chan struct{}
	active              bool
	started             time.Time
	wave                *composer.Waveform
}

// CancelRecording runs on the UI thread. Ignore late callbacks from an old
// permission prompt or device, even after returning to the same conversation.
func (p *Pane) CancelRecording() {
	if r := p.recording; r != nil {
		p.recording = nil
		r.cancel()
	}
}

func (p *Pane) startRecording(l locales.Messages, provider, selection string) {
	ctx, cancel := context.WithCancel(p.ctx)
	finish := make(chan struct{})
	r := &recording{ctx: ctx, cancel: cancel, finish: finish, provider: provider, selection: selection, wave: composer.NewWaveform()}
	p.recording = r
	record := p.record
	go func() {
		data, err := record(ctx, finish, func() {
			p.dispatch(func() {
				if p.recording == r {
					r.active = true
				}
			})
		}, r.wave.Push)
		p.dispatch(func() {
			if p.recording != r || p.ctx.Err() != nil {
				return
			}
			if err == nil && len(data) > 0 {
				r.audio = data
				p.transcribe(r, l)
				return
			}
			p.CancelRecording()
			problem := l.ChatRecordFailed()
			if errors.Is(err, voice.ErrPermission) {
				problem = l.ChatMicDenied()
			}
			p.notify(problem)
		})
	}()
}

// A cancelled or replaced recording must never insert its result into the
// current draft. Failures dismiss recording and surface a brief toast.
func (p *Pane) transcribe(r *recording, l locales.Messages) {
	p.store.Transcribe(r.ctx, p.gateway, r.audio, r.provider, r.selection, func(text string, problem store.SpeechProblem) {
		if p.recording != r {
			return
		}
		p.CancelRecording()
		if problem == store.SpeechEmpty {
			p.setVoiceHint(l.ChatNoSpeech())
			return
		}
		if problem != store.SpeechOK {
			p.notify(speechError(l, problem, l.ChatTranscriptionFailed()))
			return
		}
		p.input.InsertDictation(text)
	})
}

func (p *Pane) recordingWaveform(c *ui.Context, l locales.Messages, height float32) {
	r := p.recording
	mode := composer.WaveformConnecting
	label := l.ChatMicStarting()
	switch {
	case r.audio != nil:
		mode = composer.WaveformProcessing
		label = l.ChatTranscribing()
	case r.active:
		mode = composer.WaveformRecording
		if r.started.IsZero() {
			r.started = c.Now()
		}
		elapsed := max(0, int(c.Now().Sub(r.started)/time.Second))
		label = l.ChatRecording(fmt.Sprintf("%02d:%02d", elapsed/60, elapsed%60))
		c.After(time.Second)
	}
	composer.WaveformView(c, r.wave, mode, height, label)
}

func (p *Pane) recordingControls(c *ui.Context, l locales.Messages, size float32) {
	r := p.recording
	if c.Shortcut(0, ui.KeyEscape) {
		p.CancelRecording()
		return
	}
	if actionButton(c, "x", l.ChatCancelRecording(), size, false, false).Clicked() {
		p.CancelRecording()
		return
	}
	switch {
	case r.audio != nil:
		spinnerButton(c, l.ChatTranscribing(), size)
	case !r.active:
		spinnerButton(c, l.ChatMicStarting(), size)
	case actionButton(c, "stop", l.ChatFinishRecording(), size, true, r.finish == nil).Clicked():
		close(r.finish)
		r.finish = nil
	}
}
