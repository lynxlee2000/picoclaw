//go:build cgo

// Package voice records a bounded voice note from the default input device.
package voice

import (
	"context"

	"errors"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/gen2brain/malgo"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
)

const Available = true
const rate = wav.Rate
const limit = wav.Limit

// Record runs on a worker. Finish keeps the note, cancellation discards it.
// When onLevel is non-nil, normalized microphone amplitudes in [0, 1] are
// emitted at ~30 Hz as audio arrives.
func Record(ctx context.Context, finish <-chan struct{}, started func(), onLevel func(float32)) ([]byte, error) {
	status, err := permissionflow.Request(ctx, permissionflow.Microphone)
	if !errors.Is(err, errors.ErrUnsupported) && (err != nil || status != permissionflow.Granted) {
		return nil, ErrPermission
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	audio, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, err
	}
	defer audio.Free()
	defer audio.Uninit()
	cfg := malgo.DefaultDeviceConfig(malgo.Capture)
	cfg.Capture.Format = malgo.FormatS16
	cfg.Capture.Channels = 1
	cfg.SampleRate = rate
	cfg.Alsa.NoMMap = 1
	var mu sync.Mutex
	pcm := make([]byte, 0, rate*2*int(limit/time.Second))
	stopped := make(chan struct{}, 1)
	levels := levelTracker{emit: onLevel}
	device, err := malgo.InitDevice(audio.Context, cfg, malgo.DeviceCallbacks{
		Data: func(_, input []byte, _ uint32) {
			mu.Lock()
			pcm = append(pcm, input[:min(len(input), cap(pcm)-len(pcm))]...)
			mu.Unlock()
			if onLevel != nil {
				levels.write(input)
			}
		},
		Stop: func() {
			select {
			case stopped <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		return nil, err
	}
	defer device.Uninit()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := device.Start(); err != nil {
		return nil, err
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	started()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-stopped:
		return nil, errors.New("microphone disconnected")
	case <-finish:
	case <-timer.C:
	}
	if err := device.Stop(); err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pcm) == 0 {
		return nil, errors.New("empty recording")
	}
	return wav.Encode(pcm), nil
}
