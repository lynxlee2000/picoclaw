//go:build (!ios && !android && (darwin || (linux && (cgo || asr_native))) && (arm64 || amd64)) || (windows && amd64)

package local

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
)

const (
	nativeEnabled = true
	cpu           = 1
	metal         = 2
	vulkan        = 3
	backendError  = 8
)

type native struct {
	api                           *api
	path                          string
	model, session, detector, vad uintptr
}

func openNative(ctx context.Context, s *storage, o Options) (engine, error) {
	a, err := nativeAPI(s)
	if err != nil {
		return nil, err
	}
	e := &native{api: a, path: s.path(qwen)}
	if o.VAD {
		if err = e.load(ctx, s.path(silero), cpu, &e.detector); err == nil {
			err = e.check(a.vadSession(e.detector, 0, &e.vad))
		}
		if err != nil {
			e.Close()
			return nil, err
		}
	}
	backend := int32(cpu)
	if o.Device != "cpu" {
		switch runtime.GOOS {
		case "darwin":
			if runtime.GOARCH == "arm64" {
				backend = metal
			}
		case "windows", "linux":
			backend = vulkan
		}
	}
	err = e.start(ctx, backend)
	if err != nil && backend != cpu && ctx.Err() == nil {
		err = e.start(ctx, cpu)
	}
	if err != nil {
		e.Close()
		return nil, err
	}
	return e, nil
}

func (e *native) check(code int32) error {
	if code != 0 {
		return errors.New(e.api.status(code))
	}
	return nil
}

func (e *native) load(ctx context.Context, path string, backend int32, out *uintptr) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var p loadParams
	e.api.params(&p)
	p.Backend = backend
	if err := e.check(e.api.load(path, &p, out)); err != nil {
		return err
	}
	return ctx.Err()
}

func (e *native) start(ctx context.Context, backend int32) error {
	e.end()
	if err := e.load(ctx, e.path, backend, &e.model); err != nil {
		return err
	}
	var p sessionParams
	e.api.sessionParams(&p)
	// All PicoBot recordings are bounded to 5 minutes (3,750 audio
	// tokens). Leave room for the prompt and decoded text.
	p.Context = 8192
	return e.check(e.api.session(e.model, &p, &e.session))
}

func (e *native) Device() string {
	name := strings.ToLower(e.api.backend(e.model))
	switch {
	case strings.HasPrefix(name, "mtl"), strings.HasPrefix(name, "metal"):
		return "metal"
	case strings.HasPrefix(name, "vulkan"):
		return "vulkan"
	case strings.HasPrefix(name, "cpu"):
		return "cpu"
	}
	return name
}

func (e *native) end() {
	if e.session != 0 {
		e.api.end(e.session)
		e.session = 0
	}
	if e.model != 0 {
		e.api.free(e.model)
		e.model = 0
	}
}

func (e *native) Close() {
	e.end()
	if e.vad != 0 {
		e.api.vadEnd(e.vad)
		e.vad = 0
	}
	if e.detector != 0 {
		e.api.free(e.detector)
		e.detector = 0
	}
}

// transcribe.cpp may poll the callback throughout the synchronous call.
// Clear the native callback before releasing its pinned flag.
func (e *native) run(ctx context.Context, pcm []float32, vad bool) int32 {
	flag := new(atomic.Bool)
	var pin runtime.Pinner
	pin.Pin(flag)
	defer pin.Unpin()
	stop := context.AfterFunc(ctx, func() { flag.Store(true) })
	defer stop()
	session, run, abort := e.session, e.api.run, e.api.abort
	if vad {
		session, run, abort = e.vad, e.api.vadRun, e.api.vadAbort
	}
	abort(session, e.api.callback, flag)
	defer abort(session, 0, nil)
	return run(session, &pcm[0], int32(len(pcm)), 0)
}

func (e *native) Recognize(ctx context.Context, pcm []float32) (string, string, error) {
	if e.vad != 0 {
		if err := e.check(e.run(ctx, pcm, true)); err != nil {
			return "", "", err
		}
		var result vadResult
		e.api.vadInit(&result)
		if err := e.check(e.api.vadGet(e.vad, &result)); err != nil {
			return "", "", err
		}
		if result.Segments == 0 {
			return "", "", nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	code := e.run(ctx, pcm, false)
	if code == backendError && ctx.Err() == nil && e.Device() != "cpu" {
		if err := e.start(ctx, cpu); err != nil {
			// The old GPU session has already been closed. Do not reuse
			// this instance even when the CPU reload was canceled.
			return "", "", errors.Join(ErrLoad, err)
		}
		code = e.run(ctx, pcm, false)
	}
	if err := e.check(code); err != nil {
		return "", "", err
	}
	if e.api.truncated(e.session) {
		return "", "", errors.New("transcript truncated")
	}
	return strings.TrimSpace(e.api.text(e.session)), e.api.language(e.session), nil
}
