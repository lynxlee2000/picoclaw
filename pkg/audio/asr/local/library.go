//go:build (!ios && !android && (darwin || (linux && (cgo || asr_native))) && (arm64 || amd64)) || (windows && amd64)

package local

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Layouts from v0.6.0 include/transcribe.h and include/transcribe/vad.h.
// The official releases all use a 64-bit ABI. Check sizes before C writes
// into these structs and let the library initialize all default fields.
type loadParams struct {
	Size                 uint64
	Backend              int32
	Device               uintptr
	NoMmap, MetadataOnly bool
}
type sessionParams struct {
	Size                     uint64
	Threads, KVType, Context int32
}
type vadResult struct {
	Size          uint64
	Probabilities int32
	FirstFrame    int64
	Segments      int32
}

type api struct {
	version       func() string
	logSet        func(uintptr, uintptr)
	size          func(int32) uintptr
	initBackends  func(string) int32
	status        func(int32) string
	params        func(*loadParams)
	load          func(string, *loadParams, *uintptr) int32
	free          func(uintptr)
	backend       func(uintptr) string
	sessionParams func(*sessionParams)
	session       func(uintptr, *sessionParams, *uintptr) int32
	end           func(uintptr)
	abort         func(uintptr, uintptr, *atomic.Bool)
	run           func(uintptr, *float32, int32, uintptr) int32
	text          func(uintptr) string
	language      func(uintptr) string
	truncated     func(uintptr) bool
	vadSession    func(uintptr, uintptr, *uintptr) int32
	vadEnd        func(uintptr)
	vadAbort      func(uintptr, uintptr, *atomic.Bool)
	vadRun        func(uintptr, *float32, int32, uintptr) int32
	vadInit       func(*vadResult)
	vadGet        func(uintptr, *vadResult) int32
	callback      uintptr
}

func (a *api) bind(h uintptr) error {
	for name, fn := range map[string]any{
		"version": &a.version, "log_set": &a.logSet, "abi_struct_size": &a.size, "init_backends": &a.initBackends,
		"status_string": &a.status, "model_load_params_init": &a.params, "model_load_file": &a.load,
		"model_free": &a.free, "model_backend": &a.backend, "session_params_init": &a.sessionParams,
		"session_init": &a.session, "session_free": &a.end, "set_abort_callback": &a.abort,
		"run": &a.run, "full_text": &a.text, "detected_language": &a.language, "was_truncated": &a.truncated,
		"vad_session_init": &a.vadSession, "vad_session_free": &a.vadEnd,
		"vad_set_abort_callback": &a.vadAbort, "vad_run": &a.vadRun,
		"vad_result_init": &a.vadInit, "vad_get_result": &a.vadGet,
	} {
		p, err := symbol(h, "transcribe_"+name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(fn, p)
	}
	if a.version() != engineVersion || a.size(0) != unsafe.Sizeof(loadParams{}) ||
		a.size(1) != unsafe.Sizeof(sessionParams{}) || a.size(27) != unsafe.Sizeof(vadResult{}) {
		return errors.New("unexpected transcribe.cpp ABI")
	}
	a.callback = purego.NewCallback(func(flag *atomic.Bool) uintptr {
		if flag != nil && flag.Load() {
			return 1
		}
		return 0
	})
	return nil
}

// ggml registers backend modules process-wide. Keep only that registration
// alive across idle periods, never a session or model. Serializing first use
// prevents mutation of the registry under an active session.
var library struct {
	sync.Mutex
	api *api
}

func nativeAPI(store *storage) (*api, error) {
	library.Lock()
	defer library.Unlock()
	if library.api != nil {
		return library.api, nil
	}
	if os.Getenv("GGML_BACKEND_PATH") != "" {
		return nil, errors.New("external ggml backends are disabled for local dictation")
	}
	archive, ok := nativeArchive(runtime.GOOS + "/" + runtime.GOARCH)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	dir, err := runtimeDirectory(store, archive)
	if err != nil {
		return nil, err
	}
	if !bundled {
		defer os.RemoveAll(dir)
	}
	filename := map[string]string{"darwin": "libtranscribe.dylib", "linux": "libtranscribe.so", "windows": "transcribe.dll"}[runtime.GOOS]
	h, err := loadLibrary(filepath.Join(dir, filename), store)
	if err != nil {
		return nil, err
	}
	a := new(api)
	if err = a.bind(h); err != nil {
		closeLibrary(h)
		return nil, err
	}
	// Keep native diagnostics, model paths and driver logs out of chat logs.
	a.logSet(0, 0)
	if code := a.initBackends(dir); code != 0 {
		closeLibrary(h)
		return nil, errors.New(a.status(code))
	}
	library.api = a
	return a, nil
}

func runtimeDirectory(store *storage, archive artifact) (string, error) {
	if bundled {
		// Signed MyGo resources are relative to our executable and are never
		// taken from configuration, working directory or a library search path.
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		dir := filepath.Dir(exe)
		if runtime.GOOS == "darwin" {
			dir = filepath.Join(dir, "..", "Resources")
		}
		return filepath.Join(dir, BundleDirectory), nil
	}
	dir, err := filepath.Abs(filepath.Dir(store.path(archive)))
	if err != nil {
		return "", err
	}
	// Windows locks loaded DLLs until process exit. Reclaim previous staging
	// directories on the next start, never load a previously unpacked DLL.
	if runtime.GOOS == "windows" {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.IsDir() && strings.HasPrefix(entry.Name(), ".native-") {
				_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
			}
		}
	}
	dir, err = os.MkdirTemp(dir, ".native-")
	if err != nil {
		return "", err
	}

	if err = unpack(store.path(archive), dir, archive); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}

	return dir, nil
}
