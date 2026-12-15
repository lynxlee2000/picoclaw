//go:build !ios && !android && (darwin || (linux && (cgo || asr_native))) && (arm64 || amd64)

package local

import "github.com/ebitengine/purego"

func loadLibrary(path string, _ *storage) (uintptr, error) {
	return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
}

func symbol(handle uintptr, name string) (uintptr, error) {
	return purego.Dlsym(handle, name)
}

func closeLibrary(handle uintptr) {
	if handle != 0 {
		_ = purego.Dlclose(handle)
	}
}
